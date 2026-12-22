package utility

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// KindGuest is the guest-ledger utility (phase 16d).
const KindGuest = "guest-ledger"

// GuestColumns are the columns of the V5 guest-ledger export the utility needs; RESV_NAME_ID is
// read when the export has it (decisions.md 2026-10-26). Guest names are never read.
var GuestColumns = []string{"CONFIRMATION_NO", "CURRENCY", "GUEST_BALANCE", "FOLIO_VIEW", "ROOM"}

// guestRef is the prefix of the posting reference that finds a guest-ledger posting again.
const guestRef = "MIG-GL "

// GuestRow is a checked line of the export: one folio window's balance and what OPERA Cloud gets.
type GuestRow struct {
	Result
	Reservation string // the cloud reservation ID
	Window      int    // folio window 1-8
	Cents       int64  // the V5 balance in cents: > 0 a charge, < 0 a credit
	Currency    string
	Reference   string // MIG-GL <confirmation>/<window>
	// CloudCents is the line's MIG-GL posting in OPERA Cloud, signed as the V5 balance (nil: none read).
	CloudCents *int64
}

// amount is the posted amount with the V5 sign: every line is a charge on the balance-forward
// code, a credit a negative one (decisions.md 2026-12-01), as AR old balances keep their sign.
func (r GuestRow) amount() float64 { return float64(r.Cents) / 100 }

// GuestCloud is what the guest ledger needs from OPERA Cloud (*ohip.Client).
type GuestCloud interface {
	FindReservations(ctx context.Context, extSystem, id string) ([]string, error)
	InHouseInRoom(ctx context.Context, room string) ([]string, error)
	GetReservationStay(ctx context.Context, reservationID string) (ohip.ReservationStay, error)
	DepositState(ctx context.Context, reservationID string) (ohip.Deposit, error)
	GuestPostings(ctx context.Context, reservationID, prefix string) ([]ohip.Posting, error)
	PostCharge(ctx context.Context, reservationID string, body []byte) error
}

// GuestInput is what the guest-ledger check needs besides the cloud calls.
type GuestInput struct {
	PostingSetup                 // cashier and transaction code (balance forward, every line)
	Rooms        *mapping.File   // RoomsMapping (nil: same room only), for the room match
	CloudRooms   map[string]bool // the hotel's rooms
	HotelID      string
	Store        *store.Store
	Log          func(format string, a ...any)
	// Verify is the comparison with a V5 report (phase 16f): lines posted by an earlier run are
	// read in OPERA Cloud too, and the posting settings are not checked (nothing is posted).
	Verify bool
	// KeyColumn is the setting extractIdColumn (phase 37h): "" = Auto = CONFIRMATION_NO (the
	// PMSID), RESV_NAME_ID only when set.
	KeyColumn string
	Workers   int // reservations read at once (settings workers; < 1 = one)
}

// guestReservation is one looked-up reservation, shared by the lines of one confirmation.
type guestReservation struct {
	id       string
	problem  string // set: every line of the reservation is in error
	waiting  string // set: not in OPERA Cloud yet
	currency string
	postings map[string]int64 // MIG-GL references already posted, their amounts in cents (unsigned)
}

// CheckGuestLedger decides each line (docs/utilities-design.md §5, decisions.md 2026-10-26): bad
// window, amount or currency and a window twice are errors; balance 0 is Ignore. A line posted
// by an earlier run is compared with its MIG-GL posting (phase 62a, also when its balance is 0
// now, or the guest has left): the same amount = Done, another or no posting = error, never
// Ready. For the others the reservation is the job store's or the one with PMSID = the
// line's ID in the key column (RESV_NAME_ID or CONFIRMATION_NO, phase 37h) when it has one,
// else the one in house in ROOM (through RoomsMapping);
// none = Waiting; it must be in house in OPERA Cloud and in the line's currency; a posting with
// the line's MIG-GL reference already there = Done, or an error when its amount differs. A line
// that would be posted is an error while the settings lack the cashier or the transaction code:
// charges and credits alike are posted on the balance-forward code (decisions.md 2026-12-01),
// never with a payment method.
func CheckGuestLedger(ctx context.Context, rows []csvin.Row, in GuestInput, cloud GuestCloud) ([]GuestRow, error) {
	if in.Rooms == nil {
		in.Rooms = &mapping.File{Name: "RoomsMapping.json"}
	}
	if in.Log == nil {
		in.Log = func(string, ...any) {}
	}
	key, err := chooseKey(ctx, rows, in.Store, in.KeyColumn, false)
	if err != nil {
		return nil, err
	}
	in.Log("guest ledger: %s", key.Describe())
	if key.Warning != "" {
		in.Log("guest ledger: %s", key.Warning)
	}
	seen := map[string]int{}
	out := make([]GuestRow, len(rows))
	todo := make([]next, len(rows))
	var need []int
	for i, row := range rows {
		out[i] = GuestRow{Result: Result{Line: row.Line, Status: Ready}}
		if todo[i] = checkGuestLine(&out[i], row, in, seen); todo[i] != settled {
			need = append(need, i)
		}
	}
	v5Of := func(i int) string { return key.Of(rows[i].Get("RESV_NAME_ID"), rows[i].Get("CONFIRMATION_NO")) }
	// The lines of one reservation (by the key column's ID, or room) share one read: its
	// MIG-GL postings are the duplicate guard. The reservations are read in.Workers at once; one
	// that cannot be read makes its lines errors and the others go on (phase 55b).
	groups := groupBy(need, func(i int) string {
		if todo[i] == compareAmount {
			return "posted:" + out[i].Reservation
		}
		if v5 := v5Of(i); v5 != "" {
			return "id:" + v5
		}
		return "room:" + rows[i].Get("ROOM")
	})
	var read counter
	forEach(ctx, in.Workers, len(groups), func(n int) {
		lines := groups[n]
		if todo[lines[0]] == compareAmount {
			checkPostedGuest(ctx, out, lines, cloud)
		} else {
			g, err := lookupGuest(ctx, rows[lines[0]], v5Of(lines[0]), in, cloud)
			for _, i := range lines {
				if err != nil {
					readError(&out[i].Result, err)
					continue
				}
				applyGuest(&out[i], g, in)
			}
		}
		read.add(func(n int) { in.Log("guest ledger: %d reservations read", n) })
	})
	if err := ctx.Err(); err != nil {
		return nil, err // lines left unread must not be posted
	}
	return out, nil
}

// checkGuestLine runs the offline rules and tells what the line still needs.
func checkGuestLine(r *GuestRow, row csvin.Row, in GuestInput, seen map[string]int) next {
	conf := row.Get("CONFIRMATION_NO")
	win, errW := strconv.Atoi(row.Get("FOLIO_VIEW"))
	cents, errC := parseSignedCents(row.Get("GUEST_BALANCE"))
	r.Window, r.Cents, r.Currency = win, cents, strings.ToUpper(row.Get("CURRENCY"))
	r.Key = conf + "/" + row.Get("FOLIO_VIEW")
	switch {
	case conf == "":
		errorf(&r.Result, "", "CONFIRMATION_NO is empty")
	case errW != nil || win < 1 || win > 8:
		errorf(&r.Result, row.Get("FOLIO_VIEW"), "FOLIO_VIEW %q is not a folio window 1-8", row.Get("FOLIO_VIEW"))
	case errC != nil:
		errorf(&r.Result, "", "GUEST_BALANCE: %v", errC)
	case r.Currency == "":
		errorf(&r.Result, "", "CURRENCY is empty")
	}
	if r.Status == Error {
		return settled
	}
	if line, dup := seen[r.Key]; dup {
		errorf(&r.Result, conf, "confirmation %s window %d is also on line %d", conf, win, line)
		return settled
	}
	seen[r.Key] = r.Line
	r.Reference = guestRef + r.Key
	r.Target = fmt.Sprintf("charge %s %s on window %d", strconv.FormatFloat(r.amount(), 'f', 2, 64), r.Currency, win)
	j, posted := earlierDone(context.Background(), in.Store, store.EntityGuestLedger, r.Key, store.StepPosting)
	need := afterEarlier(&r.Result, posted, in.Verify, r.Cents, "balance 0: nothing to post")
	if posted && need != settled {
		r.Reservation = j.DstID
	}
	return need
}

// checkPostedGuest compares the lines an earlier run posted on one reservation with its MIG-GL
// postings (comparePosted). Not through lookupGuest: the guest may have left since.
func checkPostedGuest(ctx context.Context, out []GuestRow, lines []int, cloud GuestCloud) {
	postings, err := guestPostings(ctx, out[lines[0]].Reservation, cloud)
	for _, i := range lines {
		r := &out[i]
		if err != nil {
			readError(&r.Result, err)
			continue
		}
		r.CloudCents = r.posting(postings)
		comparePosted(&r.Result, postedEarlier, r.Reference, r.Cents, r.CloudCents)
	}
}

// guestPostings are the MIG-GL references of a reservation and their amounts in cents, unsigned:
// postings come back with OPERA's own sign (a credit an earlier version posted as a payment too);
// the line's sign says which way it goes.
func guestPostings(ctx context.Context, reservationID string, cloud GuestCloud) (map[string]int64, error) {
	ps, err := cloud.GuestPostings(ctx, reservationID, guestRef)
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for _, p := range ps {
		out[p.Reference] += int64(math.Round(math.Abs(p.Amount) * 100))
	}
	return out, nil
}

// posting is the amount of the line's own posting, signed as the V5 balance; nil when there is none.
func (r *GuestRow) posting(postings map[string]int64) *int64 {
	c, ok := postings[r.Reference]
	if !ok {
		return nil
	}
	if r.Cents < 0 {
		c = -c
	}
	return &c
}

// lookupGuest finds the reservation of a line by v5, its ID in the key column (phase 37h), else
// as the one in house in its room, and reads what the lines of it need.
func lookupGuest(ctx context.Context, row csvin.Row, v5 string, in GuestInput, cloud GuestCloud) (*guestReservation, error) {
	g := &guestReservation{}
	if v5 != "" {
		id, err := findReservation(ctx, v5, in.Store, cloud)
		var amb ambiguous
		switch {
		case errors.As(err, &amb):
			g.problem = err.Error()
			return g, nil
		case err != nil:
			return nil, err
		case id == "":
			g.waiting = "reservation " + v5 + " not in OPERA Cloud yet: posted on a later run"
			return g, nil
		}
		g.id = id
	} else {
		v5room := row.Get("ROOM")
		room, err := in.Rooms.Resolve(v5room, func(c string) bool { return in.CloudRooms[c] }, false)
		switch {
		case err != nil:
			g.problem = fmt.Sprintf("room %q is not in OPERA Cloud and not in RoomsMapping.json (the export has no RESV_NAME_ID)", v5room)
			return g, nil
		case !in.CloudRooms[room.Code]:
			g.problem = fmt.Sprintf("room %q is mapped to %q, which is not in OPERA Cloud", v5room, room.Code)
			return g, nil
		}
		ids, err := cloud.InHouseInRoom(ctx, room.Code)
		switch {
		case err != nil:
			return nil, err
		case len(ids) == 0:
			g.waiting = "no reservation in house in room " + room.Code + " yet: posted on a later run"
			return g, nil
		case len(ids) > 1:
			g.problem = fmt.Sprintf("room %s has %d reservations in house (%s): add RESV_NAME_ID to the export", room.Code, len(ids), strings.Join(ids, ", "))
			return g, nil
		}
		g.id = ids[0]
	}
	stay, err := cloud.GetReservationStay(ctx, g.id)
	if err != nil {
		return nil, err
	}
	if stay.Status != "InHouse" {
		g.problem = fmt.Sprintf("reservation %s is %s in OPERA Cloud, not in house: no folio to post on", g.id, stay.Status)
		return g, nil
	}
	d, err := cloud.DepositState(ctx, g.id)
	if err != nil {
		return nil, err
	}
	g.currency = d.Currency
	if g.postings, err = guestPostings(ctx, g.id, cloud); err != nil {
		return nil, err
	}
	return g, nil
}

// applyGuest gives a line the outcome of its reservation.
func applyGuest(r *GuestRow, g *guestReservation, in GuestInput) {
	r.Reservation = g.id
	switch {
	case g.problem != "":
		errorf(&r.Result, "", "%s", g.problem)
	case g.waiting != "":
		r.Status, r.Severity, r.Problem = Waiting, transform.SeverityPending, g.waiting
	case g.currency != "" && !strings.EqualFold(g.currency, r.Currency):
		errorf(&r.Result, r.Currency, "currency %s, the reservation is in %s", r.Currency, g.currency)
	default:
		r.CloudCents = r.posting(g.postings)
		switch {
		case r.CloudCents != nil:
			r.Status, r.Problem = Done, "OPERA Cloud already has "+r.Reference
			if !in.Verify { // the comparison with the report decides a difference itself
				comparePosted(&r.Result, "already posted ("+r.Reference+")", r.Reference, r.Cents, r.CloudCents)
			}
		case !in.Verify:
			in.check(&r.Result, false, true)
		}
	}
}

// parseSignedCents reads a balance ("-1024773.75", "211711.5") into cents.
func parseSignedCents(s string) (int64, error) {
	s = strings.TrimSpace(s)
	f, err := strconv.ParseFloat(s, 64)
	if s == "" || err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, fmt.Errorf("%q is not an amount", s)
	}
	return int64(math.Round(f * 100)), nil
}

// GuestResults are the plain results of the lines, for printing.
func GuestResults(rows []GuestRow) []Result {
	out := make([]Result, len(rows))
	for i, r := range rows {
		out[i] = r.Result
		out[i].Reservation = r.Reservation
	}
	return out
}

// GuestSummary counts the outcomes; with planned the Ready lines count as changed (a dry run).
func GuestSummary(rows []GuestRow, planned bool) Summary {
	s := countWaiting(GuestResults(rows))
	if planned {
		for _, r := range rows {
			if r.Status == Ready {
				s.Changed++
			}
		}
	}
	return s
}

// GuestBody is the postBillingCharges request of a Ready line: one charge on the balance-forward
// code (settings migrationTransactionCode) with the V5 balance's sign, so a credit is a negative
// charge and never a payment (decisions.md 2026-12-01).
func GuestBody(r GuestRow, hotelID string, p PostingSetup) ([]byte, error) {
	lp := ohip.LedgerPosting{HotelID: hotelID, ReservationID: r.Reservation, CashierID: p.CashierID, Window: r.Window,
		Amount: r.amount(), Currency: r.Currency, Reference: r.Reference, Remark: "V5 guest balance"}
	return ohip.ChargeBody(lp, p.TransactionCode)
}

// PostGuestLedger posts the Ready lines, one charge each, without reading them back (phase 55b:
// the check's read of the reservation's MIG-GL postings is the duplicate guard); the windows of
// one reservation go one after another, the reservations with workers at once. Each line has a
// job (store.EntityGuestLedger), committed inflight before its call leaves; OHIP's 2xx =
// Changed; a refused call fails the line and the next goes on; a lost answer leaves the job
// inflight and the next check reads OPERA Cloud first (the reference found there closes it),
// never a blind second POST. A locked answer is sent again after 5 s and 20 s.
func PostGuestLedger(ctx context.Context, cloud GuestCloud, st *store.Store, hotelID string, p PostingSetup, workers int, file, hash string, rows []GuestRow) (Summary, error) {
	var ready []int
	for i := range rows {
		r := &rows[i]
		if r.Status == Done && r.Reservation != "" {
			if err := closeJob(ctx, st, store.EntityGuestLedger, r.Key, store.StepPosting, r.Reservation); err != nil {
				return GuestSummary(rows, false), err
			}
		}
		if r.Status == Ready {
			ready = append(ready, i)
		}
	}
	groups := groupBy(ready, func(i int) string { return rows[i].Reservation })
	err := runGroups(ctx, workers, groups, func(i int) error {
		r := &rows[i]
		j, err := startJob(ctx, st, store.EntityGuestLedger, r.Key, store.StepPosting, file, hash)
		if err != nil {
			return err
		}
		body, err := GuestBody(*r, hotelID, p)
		if err == nil {
			jctx := store.WithJob(ctx, store.EntityGuestLedger, r.Key, store.StepPosting)
			err = send(ctx, func() error { return cloud.PostCharge(jctx, r.Reservation, body) })
		}
		if err != nil {
			return failLine(ctx, st, j, &r.Result, err)
		}
		if _, err := st.Done(ctx, j, r.Reservation); err != nil {
			return err
		}
		r.Status = Changed
		return nil
	})
	sum := GuestSummary(rows, false)
	countPosted(&sum, GuestResults(rows))
	return sum, err
}
