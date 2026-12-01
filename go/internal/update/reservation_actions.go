package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
	"oxi2ohip/internal/utility"
)

// Reservation utilities (phase 41a): check in or cancel OPERA Cloud reservations from a CSV list
// of V5 confirmation numbers, after the migration. The post-phases checkIn and cancellationSync
// do the same from the V5 export's status; these work from the hotel's list. Both use the same
// job store steps (StepCheckIn, StepCancel, keyed by the V5 confirmation number), so a
// reservation the post-phase already checked in or cancelled is Done here, and the other way
// round. The cloud reservation is the job store's, else the one with that PMSID
// (utility.FindReservation). OPERA Cloud is read before each call and read back after it.

// ReservationScreen is the app screen the reservation utilities show on (Screened).
const ReservationScreen = "reservation"

// Screened is an action shown on an app screen of its own, not as a tab of Update OPERA Cloud.
type Screened interface{ Screen() string }

// ResStatusCloud is what both utilities read from OPERA Cloud (*ohip.Client).
type ResStatusCloud interface {
	FindReservations(ctx context.Context, extSystem, id string) ([]string, error)
	GetReservationStay(ctx context.Context, reservationID string) (ohip.ReservationStay, error)
}

// CheckInCloud is what ReservationCheckIn needs from OPERA Cloud.
type CheckInCloud interface {
	ResStatusCloud
	GetBusinessDate(ctx context.Context) (string, error)
	AssignRoom(ctx context.Context, reservationID string, body []byte) error
	CheckIn(ctx context.Context, reservationID string, body []byte) error
}

// CancelCloud is what ReservationCancel needs from OPERA Cloud.
type CancelCloud interface {
	ResStatusCloud
	CancelReservation(ctx context.Context, reservationID string, body []byte) (string, error)
}

// Cloud reservation statuses (rsv.json pMSResStatusType), compared lower case.
const (
	cloudInHouse   = "inhouse"
	cloudCancelled = "cancelled"
)

// checkInFrom are the statuses a reservation is checked in from.
var checkInFrom = map[string]bool{"reserved": true, "duein": true}

// notCancellable are the statuses a cancel cannot apply to: the guest is or was in house (as the
// post-phase, orchestrator/cancel.go).
var notCancellable = map[string]bool{cloudInHouse: true, "checkedout": true, "dueout": true, "pendingcheckout": true}

const (
	ciRoomColumn    = "ROOM"
	cxReasonColumn  = "CANCELLATION_REASON"
	cxCommentColumn = "CANCELLATION_COMMENT"
	cxNumberColumn  = "CANCELLATION_NO"
)

var checkInColumns = []Column{
	resIDColumn,
	{Name: ciRoomColumn, Mapping: "RoomsMapping.json", Example: "101",
		Help: "V5 room number, mapped to the OPERA Cloud room; empty = the room the reservation holds in OPERA Cloud"},
}

var cancelColumns = []Column{
	resIDColumn,
	{Name: cxReasonColumn, Aliases: []string{"CANCELLATION_CODE"}, Required: true, Mapping: mapping.CancellationReasonFile + ".json", Example: "CXL",
		Help: "V5 cancellation reason code, mapped to the OPERA Cloud cancellation reason"},
	{Name: cxCommentColumn, Example: "Guest cancelled by phone", Help: "the cancellation comment; may be empty"},
	{Name: cxNumberColumn, Example: "512140", Help: "the V5 cancellation number, kept as the external cancellation ID; may be empty"},
}

// inputOf is the Input of a template: every column, its aliases, the required ones.
func inputOf(cols []Column) Input {
	in := Input{File: true, Aliases: map[string]string{}}
	for _, c := range cols {
		in.Columns = append(in.Columns, c.Name)
		if c.Required {
			in.Required = append(in.Required, c.Name)
		}
		in.Aliases[c.Name] = c.Name
		for _, al := range c.Aliases {
			in.Aliases[al] = c.Name
		}
	}
	return in
}

// resActionEnv checks what both utilities need before any call.
func resActionEnv(name string, env Env) error {
	switch {
	case env.Rows == nil:
		return errors.New(name + " reads a CSV file")
	case strings.TrimSpace(env.HotelID) == "":
		return errors.New("hotel ID unknown")
	case env.Resolver.Mapping == nil:
		return errors.New(name + ": the mapping files are not loaded")
	}
	return nil
}

// resOffline decides each line without OPERA Cloud: an empty confirmation number is an Error, a
// number given again is Ignore; parse resolves the line's codes (an error is the line's). The
// other lines are left with no status.
func resOffline(env Env, parse func(row csvin.Row) (code string, err error)) []utility.Result {
	rows := make([]utility.Result, len(env.Rows))
	first := map[string]int{}
	for i, row := range env.Rows {
		r := &rows[i]
		r.Line, r.Key = row.Line, row.Get(resIDColumn.Name)
		if r.Key == "" {
			r.Status, r.Severity, r.Problem = utility.Error, "error", resIDColumn.Name+" is empty"
			continue
		}
		if n, dup := first[r.Key]; dup {
			r.Status, r.Severity, r.Problem = utility.Ignore, "warning", fmt.Sprintf("confirmation %s is on line %d too", r.Key, n)
			continue
		}
		first[r.Key] = row.Line
		if code, err := parse(row); err != nil {
			r.Status, r.Severity, r.Code, r.Problem = utility.Error, "error", code, err.Error()
		}
	}
	return rows
}

// resLookup finds the line's cloud reservation and reads its status; false with the line an
// Error when it cannot.
func resLookup(ctx context.Context, env Env, cloud ResStatusCloud, r *utility.Result) (ohip.ReservationStay, bool) {
	bad := func(format string, a ...any) (ohip.ReservationStay, bool) {
		r.Status, r.Severity, r.Problem = utility.Error, "error", fmt.Sprintf(format, a...)
		return ohip.ReservationStay{}, false
	}
	id, err := utility.FindReservation(ctx, r.Key, env.Store, cloud)
	switch {
	case err != nil:
		return bad("find reservation %s: %v", r.Key, err)
	case id == "":
		return bad("V5 confirmation %s is not in OPERA Cloud (no migrated reservation, no PMSID)", r.Key)
	}
	r.Reservation = id
	stay, err := cloud.GetReservationStay(ctx, id)
	if err != nil {
		return bad("read reservation %s: %v", id, err)
	}
	return stay, true
}

// rowsByLine maps each CSV line number to its row.
func rowsByLine(env Env) map[int]csvin.Row {
	out := make(map[int]csvin.Row, len(env.Rows))
	for _, row := range env.Rows {
		out[row.Line] = row
	}
	return out
}

// resJob opens the line's job for a call: a job done before (the reservation was moved back
// since) or parked by the post-phase is made pending again first.
func resJob(ctx context.Context, env Env, key, step string) (store.Job, error) {
	st := env.Store
	j, err := st.Enqueue(ctx, store.EntityReservation, key, step, filepath.Base(env.File), "")
	switch {
	case err != nil:
		return j, err
	case j.Status == store.Done:
		j, err = st.Reopen(ctx, j, "not so in OPERA Cloud any more")
	case j.Status == store.Waiting:
		j, err = st.Release(ctx, j)
	}
	if err != nil {
		return j, err
	}
	return st.Begin(ctx, j)
}

// resJobDone records a line OPERA Cloud already shows as done (an answer lost earlier, or done
// by hand), when its job is open.
func resJobDone(ctx context.Context, env Env, key, step, dst string) error {
	if env.Store == nil {
		return nil
	}
	return closeJob(ctx, env.Store, store.EntityReservation, key, step, dst)
}

// resOutcome closes a line's job after a call: err nil = Changed; a definite answer Failed; else
// Failed with the job left inflight (Unknown), so the next check reads OPERA Cloud first.
// The store writes are the result of a call already sent, so they are made even when the run is
// cancelled (WithoutCancel).
type resOutcome struct {
	ctx context.Context
	env Env
	j   store.Job
	r   *utility.Result
}

func (o resOutcome) fail(definite bool, cause string) error {
	o.r.Status, o.r.Severity, o.r.Problem = utility.Failed, "error", cause
	var err error
	if definite {
		_, err = o.env.Store.Fail(context.WithoutCancel(o.ctx), o.j, cause)
	} else {
		_, err = o.env.Store.Unknown(context.WithoutCancel(o.ctx), o.j, cause)
	}
	return err
}

func (o resOutcome) sent(err error) (bool, error) {
	if err == nil {
		return true, nil
	}
	if ohip.Definite(err) {
		return false, o.fail(true, err.Error())
	}
	return false, o.fail(false, "answer lost ("+err.Error()+"); the next check reads OPERA Cloud first")
}

func (o resOutcome) done(dst string) error {
	if _, err := o.env.Store.Done(context.WithoutCancel(o.ctx), o.j, dst); err != nil {
		return err
	}
	o.r.Status, o.r.Severity, o.r.Problem = utility.Changed, "", ""
	return nil
}

// resPost runs line for each Ready line and records each Done line's open job. Only store errors
// are returned.
func resPost(ctx context.Context, env Env, name, step string, rows []utility.Result, line func(r *utility.Result) error) (utility.Summary, error) {
	if env.Store == nil {
		return summarize(rows), errors.New(name + ": no job store")
	}
	errs := make([]error, len(rows))
	forEach(ctx, env.Workers(), len(rows), func(i int) {
		r := &rows[i]
		switch r.Status {
		case utility.Done:
			errs[i] = resJobDone(ctx, env, r.Key, step, r.Reservation)
		case utility.Ready:
			errs[i] = line(r)
		}
	})
	return summarize(rows), errors.Join(errs...)
}

// --- Check in ---

// ReservationCheckIn checks in the reservations of a CSV list (phase 41a). A line is Ready when
// its cloud reservation is Reserved or Due in, arrives on the business date (OPERA Cloud checks
// in only today's arrivals) and has a room: the CSV's (V5 room, RoomsMapping) or the one it holds
// in OPERA Cloud; the two must agree. The room is assigned first when the reservation has none.
// Setting checkInIgnoreWarnings applies as in the post-phase.
type ReservationCheckIn struct{}

func (ReservationCheckIn) Name() string       { return "reservation-checkin" }
func (ReservationCheckIn) Title() string      { return "Check in" }
func (ReservationCheckIn) Group() string      { return "" }
func (ReservationCheckIn) Screen() string     { return ReservationScreen }
func (ReservationCheckIn) Template() []Column { return checkInColumns }
func (ReservationCheckIn) Input() Input       { return inputOf(checkInColumns) }

func (a ReservationCheckIn) Validate(env Env) error { return resActionEnv(a.Name(), env) }

func (a ReservationCheckIn) setup(env Env) (CheckInCloud, error) {
	if err := a.Validate(env); err != nil {
		return nil, err
	}
	c, ok := env.Cloud.(CheckInCloud)
	if !ok {
		return nil, errors.New(a.Name() + ": the client cannot check reservations in")
	}
	return c, nil
}

// checkInRoom is the cloud room of a line's ROOM ("" when empty).
func checkInRoom(env Env, row csvin.Row) (room, code string, err error) {
	v5 := row.Get(ciRoomColumn)
	if v5 == "" {
		return "", "", nil
	}
	room, err = env.Resolver.Code("RoomsMapping", v5)
	if err != nil {
		return "", v5, fmt.Errorf("%s: %w", ciRoomColumn, err)
	}
	return room, "", nil
}

func (a ReservationCheckIn) Check(ctx context.Context, env Env) ([]utility.Result, error) {
	cloud, err := a.setup(env)
	if err != nil {
		return nil, err
	}
	rooms := map[int]string{}
	rows := resOffline(env, func(row csvin.Row) (string, error) {
		room, code, err := checkInRoom(env, row)
		rooms[row.Line] = room
		return code, err
	})
	today, err := cloud.GetBusinessDate(ctx)
	if err != nil {
		return nil, err
	}
	forEach(ctx, env.Workers(), len(rows), func(i int) {
		if r := &rows[i]; r.Status == "" {
			checkInLine(ctx, env, cloud, r, rooms[r.Line], today)
		}
	})
	notRead(ctx, rows)
	return rows, nil
}

func checkInLine(ctx context.Context, env Env, cloud CheckInCloud, r *utility.Result, room, today string) {
	bad := func(format string, a ...any) {
		r.Status, r.Severity, r.Problem = utility.Error, "error", fmt.Sprintf(format, a...)
	}
	stay, ok := resLookup(ctx, env, cloud, r)
	if !ok {
		return
	}
	status := strings.ToLower(stay.Status)
	r.Room = stay.Room
	switch {
	case status == cloudInHouse:
		r.Status, r.Problem = utility.Done, "in house in OPERA Cloud"
		return
	case !checkInFrom[status]:
		bad("reservation %s is %s: not checked in", r.Reservation, stay.Status)
		return
	case stay.Arrival != "" && stay.Arrival != today:
		bad("reservation %s arrives on %s, the business date is %s: OPERA Cloud checks in only today's arrivals", r.Reservation, stay.Arrival, today)
		return
	case room == "" && stay.Room == "":
		bad("reservation %s has no room in OPERA Cloud: give the room in %s", r.Reservation, ciRoomColumn)
		return
	case room != "" && stay.Room != "" && !strings.EqualFold(room, stay.Room):
		bad("reservation %s holds room %s, the CSV gives room %s: not checked in", r.Reservation, stay.Room, room)
		return
	}
	if room == "" {
		room = stay.Room
	}
	r.Status, r.Room, r.Target = utility.Ready, room, "check in to room "+room
	if stay.Room == "" {
		r.Target = "assign room " + room + ", check in"
		if env.Settings.ForceAssignRoom {
			r.Target = "force-assign room " + room + ", check in"
		}
	}
}

// notRead marks the lines a cancelled check never reached.
func notRead(ctx context.Context, rows []utility.Result) {
	for i := range rows {
		if rows[i].Status == "" {
			rows[i].Status, rows[i].Severity, rows[i].Problem = utility.Error, "error", fmt.Sprintf("not read: %v", ctx.Err())
		}
	}
}

func (a ReservationCheckIn) Plan(env Env, rows []utility.Result) ([]Request, error) {
	cloud, err := a.setup(env)
	if err != nil {
		return nil, err
	}
	var out []Request
	for _, r := range rows {
		if r.Status != utility.Ready {
			continue
		}
		stay, err := cloud.GetReservationStay(context.Background(), r.Reservation)
		if err != nil {
			return nil, err
		}
		base := "/fof/v1/hotels/" + env.HotelID + "/reservations/" + r.Reservation
		if stay.Room == "" {
			body, err := json.Marshal(transform.AssignRoomBody(env.HotelID, r.Reservation, r.Room, false, env.Settings.ForceAssignRoom))
			if err != nil {
				return nil, err
			}
			out = append(out, Request{Name: r.Key + "-room", Method: "POST", Operation: "postRoomAssignment", Path: base + "/roomAssignments", Body: body})
		}
		body, err := json.Marshal(transform.CheckInBody(r.Room, env.Settings.CheckInIgnoreWarnings))
		if err != nil {
			return nil, err
		}
		out = append(out, Request{Name: r.Key, Method: "POST", Operation: "postCheckIn", Path: base + "/checkIns", Body: body})
	}
	return out, nil
}

func (a ReservationCheckIn) Post(ctx context.Context, env Env, rows []utility.Result) (utility.Summary, error) {
	cloud, err := a.setup(env)
	if err != nil {
		return utility.Summary{}, err
	}
	return resPost(ctx, env, a.Name(), store.StepCheckIn, rows, func(r *utility.Result) error {
		return checkInPost(ctx, env, cloud, r)
	})
}

// checkInPost checks one reservation in: read first (a lost answer is never sent twice), assign
// the room when it has none, check in, read back In house.
func checkInPost(ctx context.Context, env Env, cloud CheckInCloud, r *utility.Result) error {
	j, err := resJob(ctx, env, r.Key, store.StepCheckIn)
	if err != nil {
		return err
	}
	o := resOutcome{ctx: ctx, env: env, j: j, r: r}
	ctx = store.WithJob(ctx, store.EntityReservation, r.Key, store.StepCheckIn)
	stay, err := cloud.GetReservationStay(ctx, r.Reservation)
	if err != nil {
		return o.fail(false, fmt.Sprintf("read reservation %s: %v; the next check reads OPERA Cloud first", r.Reservation, err))
	}
	switch status := strings.ToLower(stay.Status); {
	case status == cloudInHouse:
		return o.done(r.Reservation)
	case !checkInFrom[status]:
		return o.fail(true, "reservation "+r.Reservation+" is "+stay.Status+": not checked in")
	case stay.Room != "" && !strings.EqualFold(stay.Room, r.Room):
		return o.fail(true, "reservation "+r.Reservation+" holds room "+stay.Room+" since the check, not "+r.Room)
	}
	// A POST is never repeated by the retry: the next check reads OPERA Cloud first.
	jctx := ohip.NoRepeat(ctx)
	forced := stay.Room == "" && env.Settings.ForceAssignRoom
	if stay.Room == "" {
		body, err := json.Marshal(transform.AssignRoomBody(env.HotelID, r.Reservation, r.Room, false, env.Settings.ForceAssignRoom))
		if err != nil {
			return o.fail(true, err.Error())
		}
		if ok, err := o.sent(sendUnlocked(ctx, func() error { return cloud.AssignRoom(jctx, r.Reservation, body) })); !ok {
			return err
		}
	}
	body, err := json.Marshal(transform.CheckInBody(r.Room, env.Settings.CheckInIgnoreWarnings))
	if err != nil {
		return o.fail(true, err.Error())
	}
	if ok, err := o.sent(sendUnlocked(ctx, func() error { return cloud.CheckIn(jctx, r.Reservation, body) })); !ok {
		return err
	}
	// A 2xx is not proof (UAT answered success to routing it did not store): read it back.
	if stay, err = cloud.GetReservationStay(ctx, r.Reservation); err != nil {
		return o.fail(false, fmt.Sprintf("read back failed (%v); the next check reads OPERA Cloud first", err))
	}
	if !strings.EqualFold(stay.Status, cloudInHouse) {
		return o.fail(true, "check-in accepted by OHIP but reservation "+r.Reservation+" is "+stay.Status)
	}
	if err := o.done(r.Reservation); err != nil {
		return err
	}
	var warn []string
	if forced {
		warn = append(warn, transform.ForceAssignWarning(r.Room))
	}
	if env.Settings.CheckInIgnoreWarnings {
		warn = append(warn, "checked in with checkInIgnoreWarnings on: OPERA Cloud warnings (room status, payment) were not checked; review the reservation")
	}
	if len(warn) > 0 {
		r.Severity, r.Problem = "warning", strings.Join(warn, "; ")
	}
	return nil
}

// --- Cancel ---

// ReservationCancel cancels the reservations of a CSV list (phase 41a), each with its V5
// cancellation reason (CancellationReasonCodesMapping; unmapped = Error, hard rule 1), comment and
// V5 cancellation number. A reservation in house, checked out or due out is never cancelled.
type ReservationCancel struct{}

func (ReservationCancel) Name() string       { return "reservation-cancel" }
func (ReservationCancel) Title() string      { return "Cancel" }
func (ReservationCancel) Group() string      { return "" }
func (ReservationCancel) Screen() string     { return ReservationScreen }
func (ReservationCancel) Template() []Column { return cancelColumns }
func (ReservationCancel) Input() Input       { return inputOf(cancelColumns) }

func (a ReservationCancel) Validate(env Env) error { return resActionEnv(a.Name(), env) }

func (a ReservationCancel) setup(env Env) (CancelCloud, error) {
	if err := a.Validate(env); err != nil {
		return nil, err
	}
	c, ok := env.Cloud.(CancelCloud)
	if !ok {
		return nil, errors.New(a.Name() + ": the client cannot cancel reservations")
	}
	return c, nil
}

// cancellationOf reads a line's cancellation, its reason mapped.
func cancellationOf(env Env, row csvin.Row) (transform.Cancellation, string, error) {
	c := transform.Cancellation{Description: row.Get(cxCommentColumn), Number: row.Get(cxNumberColumn)}
	v5 := row.Get(cxReasonColumn)
	if v5 == "" {
		return c, "", errors.New(cxReasonColumn + " is empty: OPERA Cloud needs a reason")
	}
	reason, err := env.Resolver.Code(mapping.CancellationReasonFile, v5)
	if err != nil {
		return c, v5, fmt.Errorf("%s: %w", cxReasonColumn, err)
	}
	c.Reason = reason
	return c, "", nil
}

func (a ReservationCancel) Check(ctx context.Context, env Env) ([]utility.Result, error) {
	cloud, err := a.setup(env)
	if err != nil {
		return nil, err
	}
	reasons := map[int]string{}
	rows := resOffline(env, func(row csvin.Row) (string, error) {
		c, code, err := cancellationOf(env, row)
		reasons[row.Line] = c.Reason
		return code, err
	})
	forEach(ctx, env.Workers(), len(rows), func(i int) {
		r := &rows[i]
		if r.Status != "" {
			return
		}
		stay, ok := resLookup(ctx, env, cloud, r)
		if !ok {
			return
		}
		switch status := strings.ToLower(stay.Status); {
		case status == cloudCancelled:
			r.Status, r.Problem = utility.Done, "cancelled in OPERA Cloud"
		case notCancellable[status]:
			r.Status, r.Severity, r.Problem = utility.Error, "error", "reservation "+r.Reservation+" is "+stay.Status+": not cancelled"
		default:
			r.Status, r.Target = utility.Ready, "cancel, reason "+reasons[r.Line]
		}
	})
	notRead(ctx, rows)
	return rows, nil
}

func (a ReservationCancel) Plan(env Env, rows []utility.Result) ([]Request, error) {
	if err := a.Validate(env); err != nil {
		return nil, err
	}
	lines := rowsByLine(env)
	var out []Request
	for _, r := range rows {
		if r.Status != utility.Ready {
			continue
		}
		c, _, err := cancellationOf(env, lines[r.Line])
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", r.Line, err)
		}
		body, err := json.Marshal(transform.CancelBody(env.HotelID, r.Reservation, c))
		if err != nil {
			return nil, err
		}
		out = append(out, Request{Name: r.Key, Method: "POST", Operation: "postCancelReservation",
			Path: "/rsv/v1/hotels/" + env.HotelID + "/reservations/" + r.Reservation + "/cancellations", Body: body})
	}
	return out, nil
}

func (a ReservationCancel) Post(ctx context.Context, env Env, rows []utility.Result) (utility.Summary, error) {
	cloud, err := a.setup(env)
	if err != nil {
		return utility.Summary{}, err
	}
	lines := rowsByLine(env)
	return resPost(ctx, env, a.Name(), store.StepCancel, rows, func(r *utility.Result) error {
		return cancelPost(ctx, env, cloud, r, lines[r.Line])
	})
}

// cancelPost cancels one reservation: read first (a lost answer is never sent twice), cancel,
// read back Cancelled. The job's cloud ID is the cancellation number (as the post-phase's).
func cancelPost(ctx context.Context, env Env, cloud CancelCloud, r *utility.Result, row csvin.Row) error {
	c, _, err := cancellationOf(env, row)
	if err != nil {
		r.Status, r.Severity, r.Problem = utility.Failed, "error", err.Error()
		return nil
	}
	j, err := resJob(ctx, env, r.Key, store.StepCancel)
	if err != nil {
		return err
	}
	o := resOutcome{ctx: ctx, env: env, j: j, r: r}
	ctx = store.WithJob(ctx, store.EntityReservation, r.Key, store.StepCancel)
	stay, err := cloud.GetReservationStay(ctx, r.Reservation)
	if err != nil {
		return o.fail(false, fmt.Sprintf("read reservation %s: %v; the next check reads OPERA Cloud first", r.Reservation, err))
	}
	switch status := strings.ToLower(stay.Status); {
	case status == cloudCancelled:
		return o.done(r.Reservation)
	case notCancellable[status]:
		return o.fail(true, "reservation "+r.Reservation+" is "+stay.Status+": not cancelled")
	}
	body, err := json.Marshal(transform.CancelBody(env.HotelID, r.Reservation, c))
	if err != nil {
		return o.fail(true, err.Error())
	}
	var number string
	err = sendUnlocked(ctx, func() (err error) {
		number, err = cloud.CancelReservation(ohip.NoRepeat(ctx), r.Reservation, body)
		return err
	})
	if ok, err := o.sent(err); !ok {
		return err
	}
	if stay, err = cloud.GetReservationStay(ctx, r.Reservation); err != nil {
		return o.fail(false, fmt.Sprintf("read back failed (%v); the next check reads OPERA Cloud first", err))
	}
	if !strings.EqualFold(stay.Status, cloudCancelled) {
		return o.fail(true, "cancel accepted by OHIP but reservation "+r.Reservation+" is "+stay.Status)
	}
	if number == "" {
		number = r.Reservation
	}
	r.Target = "cancelled, number " + number
	return o.done(number)
}
