package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
	"oxi2ohip/internal/utility"
)

// Combine share (phase 52): share OPERA Cloud reservations from a CSV list of pairs of V5
// confirmation numbers, after the migration. The post-phase combineShares joins only the pairs
// the V5 export names; this joins the pairs the hotel lists (a share the export missed, a join
// fixed by hand, a share made after go-live). It is the same job as the post-phase's
// (StepCombineShare, keyed by the joining leg, the main leg's cloud ID as its result), so neither
// sends a join twice, Share tracking counts it and a join broken since (MarkShareBroken) is made
// again. The body is the post-phase's (transform.CombineShare, distribution Entire: the main leg
// keeps the whole rate). A share is never broken here: a leg already shared with another
// reservation is an Error.

const shWithColumn = "SHARE_WITH"

var shareColumns = []Column{
	{Name: resIDColumn.Name, Required: true, Aliases: resIDColumn.Aliases, Example: "5288794",
		Help: "V5 confirmation number of the leg that joins the share (the PMSID); not RESV_NAME_ID"},
	{Name: shWithColumn, Required: true, Aliases: []string{"MAIN_CONFIRMATION_NO"}, Example: "5288793",
		Help: "V5 confirmation number of the main leg, the one that keeps the rate; several lines may name the same main leg (a share of 3 or more)"},
}

// shareFrom are the statuses both legs of a share to combine may have (user default, phase 52).
var shareFrom = map[string]bool{"reserved": true, "duein": true}

// ShareCloud is what ReservationShare needs from OPERA Cloud (*ohip.Client).
type ShareCloud interface {
	ResStatusCloud
	ReservationShares(ctx context.Context, reservationID string) ([]string, error)
	CombineShares(ctx context.Context, mainID string, body []byte) error
	AssignRoom(ctx context.Context, reservationID string, body []byte) error
}

// ReservationShare joins each line's reservation to the main leg the line names (phase 52). A
// line is Ready when both reservations are Reserved or Due in, the joining one shares with no
// other reservation and they hold no two different rooms; the share's room is the main leg's,
// else the joining leg's, and a leg without it gets it after the join. Result.Cloud carries the
// main leg's cloud reservation.
type ReservationShare struct{}

func (ReservationShare) Name() string       { return "reservation-share" }
func (ReservationShare) Title() string      { return "Combine share" }
func (ReservationShare) Group() string      { return "" }
func (ReservationShare) Screen() string     { return ReservationScreen }
func (ReservationShare) Template() []Column { return shareColumns }
func (ReservationShare) Input() Input       { return inputOf(shareColumns) }

func (a ReservationShare) Validate(env Env) error { return resActionEnv(a.Name(), env) }

func (a ReservationShare) setup(env Env) (ShareCloud, error) {
	if err := a.Validate(env); err != nil {
		return nil, err
	}
	c, ok := env.Cloud.(ShareCloud)
	if !ok {
		return nil, errors.New(a.Name() + ": the client cannot combine shares")
	}
	return c, nil
}

func (a ReservationShare) Check(ctx context.Context, env Env) ([]utility.Result, error) {
	cloud, err := a.setup(env)
	if err != nil {
		return nil, err
	}
	mains := map[int]string{}
	rows := resOffline(env, func(row csvin.Row) (string, error) {
		main := row.Get(shWithColumn)
		mains[row.Line] = main
		switch {
		case main == "":
			return "", errors.New(shWithColumn + " is empty: give the main leg's V5 confirmation number")
		case main == row.Get(resIDColumn.Name):
			return main, errors.New(shWithColumn + " names the reservation itself")
		}
		return "", nil
	})
	shareChains(rows, mains)
	legs := map[string][]string{} // V5 share records, for the warning
	if env.Store != nil {
		if legs, err = env.Store.ShareLegs(ctx); err != nil {
			return nil, err
		}
	}
	forEach(ctx, env.Workers(), len(rows), func(i int) {
		if r := &rows[i]; r.Status == "" {
			shareLine(ctx, env, cloud, r, mains[r.Line], legs)
		}
	})
	notRead(ctx, rows)
	return rows, nil
}

// shareChains makes an Error of a line whose joining leg is the main leg of another line, and of
// that other line: the main leg of a share is the one the others join, so a chain has no main.
func shareChains(rows []utility.Result, mains map[int]string) {
	joinsOn := map[string]int{}
	for _, r := range rows {
		if r.Status == "" {
			joinsOn[r.Key] = r.Line
		}
	}
	mainOf := map[string]int{} // a joining leg named as a main leg -> the line naming it
	for i := range rows {
		r := &rows[i]
		if r.Status != "" {
			continue
		}
		if n, ok := joinsOn[mains[r.Line]]; ok {
			r.Status, r.Severity, r.Code = utility.Error, "error", mains[r.Line]
			r.Problem = fmt.Sprintf("main leg %s joins another share on line %d: list every leg with the same main leg", mains[r.Line], n)
			mainOf[mains[r.Line]] = r.Line
		}
	}
	for i := range rows {
		r := &rows[i]
		if n, ok := mainOf[r.Key]; ok && r.Status == "" {
			r.Status, r.Severity = utility.Error, "error"
			r.Problem = fmt.Sprintf("confirmation %s is the main leg of line %d: list every leg with the same main leg", r.Key, n)
		}
	}
}

// shareLeg is one leg read from OPERA Cloud.
type shareLeg struct {
	v5, id string
	stay   ohip.ReservationStay
}

// readShareLegs reads both legs' stays; a status other than Reserved / Due in is the error.
func readShareLegs(ctx context.Context, cloud ShareCloud, legs ...*shareLeg) error {
	for _, l := range legs {
		stay, err := cloud.GetReservationStay(ctx, l.id)
		if err != nil {
			return fmt.Errorf("read reservation %s: %w", l.id, err)
		}
		l.stay = stay
		if !shareFrom[strings.ToLower(stay.Status)] {
			return fmt.Errorf("reservation %s (V5 %s) is %s: only Reserved or Due in reservations are shared", l.id, l.v5, stay.Status)
		}
	}
	return nil
}

// shareRoom is the room the two legs share: the main leg's, else the joining leg's; two different
// rooms are an error.
func shareRoom(main, join shareLeg) (string, error) {
	switch {
	case main.stay.Room != "" && join.stay.Room != "" && !strings.EqualFold(main.stay.Room, join.stay.Room):
		return "", fmt.Errorf("reservation %s holds room %s, the main leg %s holds room %s: not shared", join.id, join.stay.Room, main.id, main.stay.Room)
	case main.stay.Room != "":
		return main.stay.Room, nil
	}
	return join.stay.Room, nil
}

// roomless lists the legs that do not hold the share's room yet.
func roomless(room string, legs ...shareLeg) []string {
	var out []string
	for _, l := range legs {
		if room != "" && !strings.EqualFold(l.stay.Room, room) {
			out = append(out, l.id)
		}
	}
	return out
}

func shareLine(ctx context.Context, env Env, cloud ShareCloud, r *utility.Result, mainV5 string, records map[string][]string) {
	bad := func(format string, a ...any) {
		r.Status, r.Severity, r.Problem = utility.Error, "error", fmt.Sprintf(format, a...)
	}
	if _, ok := resLookup(ctx, env, cloud, r); !ok {
		return
	}
	mainID, err := utility.FindReservation(ctx, mainV5, env.Store, cloud)
	switch {
	case err != nil:
		bad("find main leg %s: %v", mainV5, err)
		return
	case mainID == "":
		bad("main leg %s is not in OPERA Cloud (no migrated reservation, no PMSID)", mainV5)
		return
	case mainID == r.Reservation:
		bad("%s and %s are the same OPERA Cloud reservation %s", r.Key, mainV5, mainID)
		return
	}
	r.Cloud = mainID
	main, join := shareLeg{v5: mainV5, id: mainID}, shareLeg{v5: r.Key, id: r.Reservation}
	if err := readShareLegs(ctx, cloud, &main, &join); err != nil {
		bad("%v", err)
		return
	}
	room, err := shareRoom(main, join)
	if err != nil {
		bad("%v", err)
		return
	}
	r.Room = room
	have, err := cloud.ReservationShares(ctx, mainID)
	if err != nil {
		bad("shares: read reservation %s: %v", mainID, err)
		return
	}
	shared := slices.Contains(have, join.id)
	if !shared {
		other, err := cloud.ReservationShares(ctx, join.id)
		if err != nil {
			bad("shares: read reservation %s: %v", join.id, err)
			return
		}
		if len(other) > 0 {
			bad("reservation %s shares with %s already: break that share in OPERA Cloud first", join.id, strings.Join(other, ", "))
			return
		}
	}
	need := roomless(room, main, join)
	switch {
	case shared && len(need) == 0:
		r.Status, r.Problem = utility.Done, "shared in OPERA Cloud"
		return
	case shared:
		r.Status, r.Target = utility.Ready, "shared; assign room "+room+" to "+strings.Join(need, ", ")
	default:
		r.Status, r.Target = utility.Ready, "join "+join.id+" to "+mainID
		if room != "" {
			r.Target += ", room " + room
		}
	}
	// breakChangedShare (decision 2026-11-02) breaks a cloud share V5 does not name when either
	// leg is updated again by the migration.
	if !slices.Contains(records[r.Key], mainV5) {
		r.Severity = "warning"
		r.Problem = "V5 does not share " + r.Key + " with " + mainV5 + ": a later migration update of either reservation breaks this share again"
	}
}

func (a ReservationShare) Plan(env Env, rows []utility.Result) ([]Request, error) {
	cloud, err := a.setup(env)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	var out []Request
	for _, r := range rows {
		if r.Status != utility.Ready {
			continue
		}
		have, err := cloud.ReservationShares(ctx, r.Cloud)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(have, r.Reservation) {
			body, err := json.Marshal(transform.CombineShare(env.HotelID, r.Reservation))
			if err != nil {
				return nil, err
			}
			out = append(out, Request{Name: r.Key, Method: "POST", Operation: "postCombineShareReservations",
				Path: "/rsv/v1/hotels/" + env.HotelID + "/reservations/" + r.Cloud + "/shares", Body: body})
		}
		if r.Room == "" {
			continue
		}
		for _, id := range []string{r.Cloud, r.Reservation} {
			stay, err := cloud.GetReservationStay(ctx, id)
			if err != nil {
				return nil, err
			}
			if strings.EqualFold(stay.Room, r.Room) {
				continue
			}
			body, err := json.Marshal(transform.AssignRoomBody(env.HotelID, id, r.Room, false, env.Settings.ForceAssignRoom))
			if err != nil {
				return nil, err
			}
			out = append(out, Request{Name: r.Key + "-room-" + id, Method: "POST", Operation: "postRoomAssignment",
				Path: "/fof/v1/hotels/" + env.HotelID + "/reservations/" + id + "/roomAssignments", Body: body})
		}
	}
	return out, nil
}

// Post joins the Ready lines one main leg at a time: the legs of one share join one after the
// other (phase 18j: two combines on one main leg at once collide); different main legs run in
// parallel. Only store errors are returned.
func (a ReservationShare) Post(ctx context.Context, env Env, rows []utility.Result) (utility.Summary, error) {
	cloud, err := a.setup(env)
	if err != nil {
		return utility.Summary{}, err
	}
	if env.Store == nil {
		return summarize(rows), errors.New(a.Name() + ": no job store")
	}
	var groups [][]int
	byMain := map[string]int{}
	var errs []error
	for i := range rows {
		r := &rows[i]
		switch r.Status {
		case utility.Done:
			errs = append(errs, shareJobDone(ctx, env, r))
		case utility.Ready:
			g, ok := byMain[r.Cloud]
			if !ok {
				g = len(groups)
				byMain[r.Cloud] = g
				groups = append(groups, nil)
			}
			groups[g] = append(groups[g], i)
		}
	}
	gerrs := make([]error, len(groups))
	forEach(ctx, env.Workers(), len(groups), func(g int) {
		for _, i := range groups[g] {
			if ctx.Err() != nil {
				return
			}
			gerrs[g] = errors.Join(gerrs[g], sharePost(ctx, env, cloud, &rows[i]))
		}
	})
	return summarize(rows), errors.Join(append(errs, gerrs...)...)
}

// shareJobDone records a line OPERA Cloud already shows shared: an open job is closed, and a job
// marked MarkShareBroken is opened and closed again, which clears the mark.
func shareJobDone(ctx context.Context, env Env, r *utility.Result) error {
	st := env.Store
	j, ok, err := st.Get(ctx, store.EntityReservation, r.Key, store.StepCombineShare)
	if err != nil || !ok {
		return err
	}
	if j.ShareBroken() {
		if j, err = st.Reopen(ctx, j, "shared again in OPERA Cloud"); err == nil {
			if j, err = st.Begin(ctx, j); err == nil {
				_, err = st.Done(ctx, j, r.Cloud)
			}
		}
		return err
	}
	return resJobDone(ctx, env, r.Key, store.StepCombineShare, r.Cloud)
}

// sharePost joins one reservation to its main leg: both read first (a lost answer is never sent
// twice), the join, the shares read back, then each leg put in the share's room. The job is done
// only once both legs hold the room.
func sharePost(ctx context.Context, env Env, cloud ShareCloud, r *utility.Result) error {
	j, err := resJob(ctx, env, r.Key, store.StepCombineShare)
	if err != nil {
		return err
	}
	o := resOutcome{ctx: ctx, env: env, j: j, r: r}
	ctx = store.WithJob(ctx, store.EntityReservation, r.Key, store.StepCombineShare)
	main, join := shareLeg{id: r.Cloud}, shareLeg{v5: r.Key, id: r.Reservation}
	for _, l := range []*shareLeg{&main, &join} {
		if l.stay, err = cloud.GetReservationStay(ctx, l.id); err != nil {
			return o.fail(false, fmt.Sprintf("read reservation %s: %v; the next check reads OPERA Cloud first", l.id, err))
		}
		if !shareFrom[strings.ToLower(l.stay.Status)] {
			return o.fail(true, "reservation "+l.id+" is "+l.stay.Status+" since the check: not shared")
		}
	}
	room, err := shareRoom(main, join)
	if err != nil {
		return o.fail(true, err.Error())
	}
	have, err := cloud.ReservationShares(ctx, main.id)
	if err != nil {
		return o.fail(false, fmt.Sprintf("shares: read reservation %s: %v; the next check reads OPERA Cloud first", main.id, err))
	}
	// A POST is never repeated by the retry: the next check reads OPERA Cloud first.
	jctx := ohip.NoRepeat(ctx)
	if !slices.Contains(have, join.id) {
		body, err := json.Marshal(transform.CombineShare(env.HotelID, join.id))
		if err != nil {
			return o.fail(true, err.Error())
		}
		if ok, err := o.sent(cloud.CombineShares(jctx, main.id, body)); !ok {
			return err
		}
		// A 2xx is not proof (UAT answered success to routing it did not store): read it back.
		if have, err = cloud.ReservationShares(ctx, main.id); err != nil {
			return o.fail(false, fmt.Sprintf("read back failed (%v); the next check reads OPERA Cloud first", err))
		}
		if !slices.Contains(have, join.id) {
			return o.fail(true, "share accepted by OHIP but reservation "+join.id+" is not a sharer of "+main.id)
		}
	}
	var warn []string
	if room != "" {
		r.Room = room
		for _, id := range []string{main.id, join.id} {
			assigned, err := shareInRoom(ctx, jctx, env, cloud, o, id, room)
			if err != nil || !assigned.ok {
				return err
			}
			if assigned.forced {
				warn = append(warn, transform.ForceAssignWarning(room)+" (cloud reservation "+id+")")
			}
		}
	}
	keep := r.Problem // the V5 warning of the check
	if err := o.done(main.id); err != nil {
		return err
	}
	if keep != "" {
		warn = append([]string{keep}, warn...)
	}
	if len(warn) > 0 {
		r.Severity, r.Problem = "warning", strings.Join(warn, "; ")
	}
	return nil
}

type roomResult struct{ ok, forced bool }

// shareInRoom puts a leg in the share's room unless it holds it already (OPERA Cloud may move the
// joining leg with the join): read first, assign, read back. ok false = the line failed (o).
func shareInRoom(ctx, jctx context.Context, env Env, cloud ShareCloud, o resOutcome, id, room string) (roomResult, error) {
	stay, err := cloud.GetReservationStay(ctx, id)
	if err != nil {
		return roomResult{}, o.fail(false, fmt.Sprintf("share room: read reservation %s: %v; the next check reads OPERA Cloud first", id, err))
	}
	switch {
	case strings.EqualFold(stay.Room, room):
		return roomResult{ok: true}, nil
	case stay.Room != "":
		return roomResult{}, o.fail(true, "reservation "+id+" holds room "+stay.Room+", the share room is "+room)
	}
	body, err := json.Marshal(transform.AssignRoomBody(env.HotelID, id, room, false, env.Settings.ForceAssignRoom))
	if err != nil {
		return roomResult{}, o.fail(true, err.Error())
	}
	if ok, err := o.sent(cloud.AssignRoom(jctx, id, body)); !ok {
		return roomResult{}, err
	}
	if stay, err = cloud.GetReservationStay(ctx, id); err != nil {
		return roomResult{}, o.fail(false, fmt.Sprintf("share room: read back failed (%v); the next check reads OPERA Cloud first", err))
	}
	if !strings.EqualFold(stay.Room, room) {
		return roomResult{}, o.fail(true, "room assignment accepted by OHIP but reservation "+id+" holds room "+stay.Room)
	}
	return roomResult{ok: true, forced: env.Settings.ForceAssignRoom}, nil
}
