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

func (r GuestRow) amount() float64 { return math.Abs(float64(r.Cents)) / 100 }

// GuestCloud is what the guest ledger needs from OPERA Cloud (*ohip.Client).
type GuestCloud interface {
	FindReservations(ctx context.Context, extSystem, id string) ([]string, error)
	InHouseInRoom(ctx context.Context, room string) ([]string, error)
	GetReservationStay(ctx context.Context, reservationID string) (ohip.ReservationStay, error)
	DepositState(ctx context.Context, reservationID string) (ohip.Deposit, error)
	GuestPostings(ctx context.Context, reservationID, prefix string) ([]ohip.Posting, error)
	PostCharge(ctx context.Context, reservationID string, body []byte) error
	PostPayment(ctx context.Context, reservationID string, body []byte) error
}

// GuestInput is what the guest-ledger check needs besides the cloud calls.
type GuestInput struct {
	PostingSetup                 // cashier, payment method (credits), transaction code (charges)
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
// window, amount or currency and a window twice are errors; balance 0 is Ignore; a line posted
// by an earlier run is Done. The reservation is the job store's or the one with PMSID = the
// line's ID in the key column (RESV_NAME_ID or CONFIRMATION_NO, phase 37h) when it has one,
// else the one in house in ROOM (through RoomsMapping);
// none = Waiting; it must be in house in OPERA Cloud and in the line's currency; a posting with
// the line's MIG-GL reference already there = Done. A line that would be posted is an error while
// the settings lack the cashier, or the transaction code (charge) or payment method (credit).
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
	cache := map[string]*guestReservation{} // by the key column's ID, or room
	out := make([]GuestRow, 0, len(rows))
	for _, row := range rows {
		r := GuestRow{Result: Result{Line: row.Line, Status: Ready}}
		if checkGuestLine(&r, row, in, seen) {
			v5 := key.Of(row.Get("RESV_NAME_ID"), row.Get("CONFIRMATION_NO"))
			ck := "id:" + v5
			if v5 == "" {
				ck = "room:" + row.Get("ROOM")
			}
			g, ok := cache[ck]
			if !ok {
				var err error
				if g, err = lookupGuest(ctx, row, v5, in, cloud); err != nil {
					return nil, err
				}
				cache[ck] = g
				in.Log("guest ledger: %d reservations read", len(cache))
			}
			applyGuest(&r, g, in)
		}
		out = append(out, r)
	}
	return out, nil
}

// checkGuestLine runs the offline rules; true when the line still needs the cloud.
func checkGuestLine(r *GuestRow, row csvin.Row, in GuestInput, seen map[string]int) bool {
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
		return false
	}
	if line, dup := seen[r.Key]; dup {
		errorf(&r.Result, conf, "confirmation %s window %d is also on line %d", conf, win, line)
		return false
	}
	seen[r.Key] = r.Line
	r.Reference = guestRef + r.Key
	kind := "charge"
	if r.Cents < 0 {
		kind = "credit"
	}
	r.Target = fmt.Sprintf("%s %s %s on window %d", kind, strconv.FormatFloat(r.amount(), 'f', 2, 64), r.Currency, win)
	if r.Cents == 0 {
		r.Status, r.Severity, r.Problem = Ignore, "warning", "balance 0: nothing to post"
		return false
	}
	if j, ok := earlierDone(context.Background(), in.Store, store.EntityGuestLedger, r.Key, store.StepPosting); ok {
		r.Status, r.Reservation, r.Problem = Done, j.DstID, "posted by an earlier run"
		if in.Verify {
			r.Status, r.Problem = Ready, "" // decided by what OPERA Cloud holds
		}
		return in.Verify
	}
	return true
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
	ps, err := cloud.GuestPostings(ctx, g.id, guestRef)
	if err != nil {
		return nil, err
	}
	g.postings = map[string]int64{}
	for _, p := range ps {
		// Charges and payments come back with OPERA's own sign; the line's sign says which it is.
		g.postings[p.Reference] += int64(math.Round(math.Abs(p.Amount) * 100))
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
		c, posted := g.postings[r.Reference]
		switch {
		case posted:
			if r.Cents < 0 {
				c = -c
			}
			r.Status, r.Problem, r.CloudCents = Done, "OPERA Cloud already has "+r.Reference, &c
		case !in.Verify:
			in.check(&r.Result, r.Cents < 0, r.Cents > 0)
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

// GuestBody is the request of a Ready line: a charge (postBillingCharges) or a payment
// (postBillingPayment); op names the operation.
func GuestBody(r GuestRow, hotelID string, p PostingSetup) (op string, body []byte, err error) {
	lp := ohip.LedgerPosting{HotelID: hotelID, ReservationID: r.Reservation, CashierID: p.CashierID, Window: r.Window,
		Amount: r.amount(), Currency: r.Currency, Reference: r.Reference, Remark: "V5 guest balance"}
	if r.Cents > 0 {
		body, err = ohip.ChargeBody(lp, p.TransactionCode)
		return "postBillingCharges", body, err
	}
	body, err = ohip.PaymentBody(lp, p.PaymentMethod)
	return "postBillingPayment", body, err
}

// PostGuestLedger posts the Ready lines, one charge or payment each, and reads each reservation's
// MIG-GL postings back. Each line has a job (store.EntityGuestLedger), committed inflight before
// its call leaves; a refused call fails the line; a lost answer leaves the job inflight and the
// next check reads OPERA Cloud first (the reference found there closes it), never a blind second
// POST.
func PostGuestLedger(ctx context.Context, cloud GuestCloud, st *store.Store, hotelID string, p PostingSetup, file, hash string, rows []GuestRow) (Summary, error) {
	sum := GuestSummary(rows, false)
	for i := range rows {
		r := &rows[i]
		if r.Status == Done && r.Reservation != "" {
			if err := closeJob(ctx, st, store.EntityGuestLedger, r.Key, store.StepPosting, r.Reservation); err != nil {
				return sum, err
			}
		}
		if r.Status != Ready {
			continue
		}
		j, err := st.Enqueue(ctx, store.EntityGuestLedger, r.Key, store.StepPosting, file, hash)
		if err == nil {
			j, err = st.Begin(ctx, j)
		}
		if err != nil {
			return sum, err
		}
		op, body, err := GuestBody(*r, hotelID, p)
		if err == nil {
			jctx := store.WithJob(ctx, store.EntityGuestLedger, r.Key, store.StepPosting)
			if op == "postBillingCharges" {
				err = cloud.PostCharge(jctx, r.Reservation, body)
			} else {
				err = cloud.PostPayment(jctx, r.Reservation, body)
			}
		}
		if err != nil {
			var serr error
			if ohip.Definite(err) {
				_, serr = st.Fail(ctx, j, err.Error())
				r.Problem = err.Error()
			} else {
				_, serr = st.Unknown(ctx, j, err.Error())
				r.Problem = "answer lost (" + err.Error() + "); the next run reads OPERA Cloud first"
			}
			if serr != nil {
				return sum, serr
			}
			r.Status, r.Severity = Failed, "error"
			sum.Failed++
			continue
		}
		back, err := cloud.GuestPostings(ctx, r.Reservation, guestRef)
		if err != nil {
			return sum, fmt.Errorf("read back %s: %w", r.Reservation, err) // job stays inflight
		}
		found := false
		for _, ps := range back {
			found = found || ps.Reference == r.Reference
		}
		if !found {
			cause := "read back: no posting " + r.Reference + " on reservation " + r.Reservation
			if _, err := st.Fail(ctx, j, cause); err != nil {
				return sum, err
			}
			r.Status, r.Severity, r.Problem = Failed, "error", cause
			sum.Failed++
			continue
		}
		if _, err := st.Done(ctx, j, r.Reservation); err != nil {
			return sum, err
		}
		r.Status = Changed
		sum.Changed++
	}
	return sum, nil
}
