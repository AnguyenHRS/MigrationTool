package utility

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
	"oxi2ohip/internal/v5key"
)

// KindDeposit is the deposit-ledger utility (phase 16c).
const KindDeposit = "deposit-ledger"

// Waiting: the line's reservation is not in OPERA Cloud yet; a later run posts it.
const Waiting = "Waiting"

// DepositColumns are the columns of the V5 deposit-ledger export the utility reads (the guest
// name columns are never read).
var DepositColumns = []string{"RESORT", "RESV_NAME_ID", "ARRIVAL", "CONFIRMATION_NO", "CURRENCY", "TOTAL_PAID_AMT", "LAST_PAID_DATE", "PAYMENT_METHOD"}

// pmsID is the external reference migrated reservations carry: the V5 reservation ID.
const pmsID = "PMSID"

// DepositRow is a checked line of the export and what OPERA Cloud gets.
type DepositRow struct {
	Result
	Reservation string // the cloud reservation ID ("" when not found)
	Method      string // the cloud payment method
	Cents       int64  // TOTAL_PAID_AMT in cents
	Currency    string
	Reference   string // MIG-DEP <V5 confirmation>
	Remark      string
	// Confirmation is the V5 confirmation number, the key of the V5 Deposit Ledger report.
	Confirmation string
	// CloudCents is the deposit paid on the cloud reservation (nil: reservation not read).
	CloudCents *int64
}

// amount is the posted amount (cents to units).
func (r DepositRow) amount() float64 { return float64(r.Cents) / 100 }

// DepositCloud is what the deposit ledger needs from OPERA Cloud (*ohip.Client).
type DepositCloud interface {
	FindReservations(ctx context.Context, extSystem, id string) ([]string, error)
	DepositState(ctx context.Context, reservationID string) (ohip.Deposit, error)
	PostDeposit(ctx context.Context, reservationID string, body []byte) error
}

// DepositInput is what the deposit check needs besides the cloud calls.
type DepositInput struct {
	PostingSetup // the cashier and the payment method every deposit uses
	BusinessDate string
	HotelID      string
	Store        *store.Store // nil: no job store yet (no earlier run, no migrated reservation)
	Log          func(format string, a ...any)
	// Verify is the comparison with a V5 report (phase 16f): lines posted by an earlier run are
	// read in OPERA Cloud too, a partial deposit is read rather than refused, and the posting
	// settings are not checked (nothing is posted).
	Verify bool
	// KeyColumn is the setting extractIdColumn (phase 37h): the column whose ID finds the
	// reservation; "" = Auto = CONFIRMATION_NO (the PMSID), RESV_NAME_ID only when set.
	KeyColumn string
	Workers   int // reservations read at once (settings workers; < 1 = one)
}

// CheckDeposits decides each line (docs/utilities-design.md §4, decisions.md 2026-10-26).
// Offline first: missing V5 reservation ID, bad dates or amount and a reservation twice are
// errors; an arrival before the business date or nothing paid is Ignore. A line posted by an
// earlier run is compared with the deposit on its reservation (phase 62a, also when nothing is
// paid in V5 any more): the same amount = Done, another = error, never Ready. The others are
// looked up by the ID in the key column (RESV_NAME_ID or CONFIRMATION_NO, phase 37h; job store,
// else OPERA Cloud by PMSID): not found = Waiting; then compared with the deposit already paid:
// covered = Done, partly paid = error (checked by hand), other currency = error, else Ready. A
// line that would be posted is an error while the settings name no cashier or payment method of
// the hotel.
func CheckDeposits(ctx context.Context, rows []csvin.Row, in DepositInput, cloud DepositCloud) ([]DepositRow, error) {
	if err := oneResort(rows); err != nil {
		return nil, err
	}
	if in.Log == nil {
		in.Log = func(string, ...any) {}
	}
	key, err := chooseKey(ctx, rows, in.Store, in.KeyColumn, true)
	if err != nil {
		return nil, err
	}
	in.Log("deposit ledger: %s", key.Describe())
	if key.Warning != "" {
		in.Log("deposit ledger: %s", key.Warning)
	}
	seen := map[string]int{}
	out := make([]DepositRow, len(rows))
	todo := make([]next, len(rows))
	var need []int
	for i, row := range rows {
		r := &out[i]
		*r = DepositRow{Result: Result{Key: row.Get("RESV_NAME_ID"), Line: row.Line, Status: Ready}}
		if todo[i] = checkDepositLine(r, row, in, seen); todo[i] == settled {
			continue
		}
		if todo[i] == lookUp && key.Of(r.Key, r.Confirmation) == "" {
			errorf(&r.Result, "", "%s is empty: the reservations are linked by it at this hotel", key.Column)
			continue
		}
		need = append(need, i)
	}
	// Each reservation is read once (its deposit: the duplicate guard), in.Workers at once; one
	// that cannot be read makes its line an error and the others go on (phase 55b).
	var looked counter
	forEach(ctx, in.Workers, len(need), func(n int) {
		r := &out[need[n]]
		var err error
		if todo[need[n]] == compareAmount {
			err = checkPostedDeposit(ctx, r, cloud)
		} else {
			err = checkDepositCloud(ctx, r, key.Of(r.Key, r.Confirmation), in, cloud)
		}
		if err != nil {
			readError(&r.Result, err)
		} else if r.Status == Ready && !in.Verify {
			in.check(&r.Result, true, false)
		}
		looked.add(func(n int) {
			if n%50 == 0 {
				in.Log("deposit ledger: %d reservations read", n)
			}
		})
	})
	if err := ctx.Err(); err != nil {
		return nil, err // lines left unread must not be posted
	}
	return out, nil
}

// checkDepositLine runs the offline rules and tells what the line still needs.
func checkDepositLine(r *DepositRow, row csvin.Row, in DepositInput, seen map[string]int) next {
	arrival, errA := parseDate(row.Get("ARRIVAL"))
	cents, errC := parseCents(row.Get("TOTAL_PAID_AMT"))
	r.Cents, r.Currency = cents, strings.ToUpper(row.Get("CURRENCY"))
	r.Confirmation = row.Get("CONFIRMATION_NO")
	switch {
	case r.Key == "":
		errorf(&r.Result, "", "RESV_NAME_ID is empty")
	case errA != nil:
		errorf(&r.Result, row.Get("ARRIVAL"), "ARRIVAL: %v", errA)
	case errC != nil:
		errorf(&r.Result, "", "TOTAL_PAID_AMT: %v", errC)
	case r.Currency == "":
		errorf(&r.Result, "", "CURRENCY is empty")
	}
	if r.Status == Error {
		return settled
	}
	r.Method = in.PaymentMethod
	if line, dup := seen[r.Key]; dup {
		errorf(&r.Result, r.Key, "reservation %s is also on line %d", r.Key, line)
		return settled
	}
	seen[r.Key] = r.Line
	r.Target = fmt.Sprintf("%s %s %s", r.Method, strconv.FormatFloat(r.amount(), 'f', 2, 64), r.Currency)
	r.Reference = "MIG-DEP " + row.Get("CONFIRMATION_NO")
	var remark []string
	if paid, err := parseDate(row.Get("LAST_PAID_DATE")); err == nil {
		remark = append(remark, "V5 deposit paid "+paid)
	}
	if v5 := row.Get("PAYMENT_METHOD"); v5 != "" {
		remark = append(remark, "V5 payment "+v5)
	}
	r.Remark = strings.Join(remark, ", ")
	if arrival < in.BusinessDate {
		r.Status, r.Severity, r.Problem = Ignore, "warning", "arrived before the business date "+in.BusinessDate
		return settled
	}
	j, posted := earlierDone(context.Background(), in.Store, store.EntityDeposit, r.Key, store.StepDeposit)
	need := afterEarlier(&r.Result, posted, in.Verify, r.Cents, "nothing paid in V5")
	if posted && need != settled {
		r.Reservation = j.DstID
	}
	return need
}

// checkPostedDeposit compares a line an earlier run posted with the deposit its reservation has
// now (comparePosted).
func checkPostedDeposit(ctx context.Context, r *DepositRow, cloud DepositCloud) error {
	d, err := cloud.DepositState(ctx, r.Reservation)
	if err != nil {
		return err
	}
	paid := int64(math.Round(d.Paid * 100))
	r.CloudCents = &paid
	if r.Cents != 0 && d.Currency != "" && !strings.EqualFold(d.Currency, r.Currency) {
		errorf(&r.Result, r.Currency, "currency %s, the reservation is in %s", r.Currency, d.Currency)
		return nil
	}
	comparePosted(&r.Result, postedEarlier, r.Reference, r.Cents, &paid)
	return nil
}

// checkDepositCloud finds the line's reservation by v5 (its ID in the key column) and compares
// it with the deposit already paid.
func checkDepositCloud(ctx context.Context, r *DepositRow, v5 string, in DepositInput, cloud DepositCloud) error {
	id, err := findReservation(ctx, v5, in.Store, cloud)
	if err != nil {
		var amb ambiguous
		if errors.As(err, &amb) {
			errorf(&r.Result, v5, "%v", err)
			return nil
		}
		return err
	}
	if id == "" {
		r.Status, r.Severity, r.Problem = Waiting, transform.SeverityPending, "reservation not in OPERA Cloud yet: posted on a later run"
		return nil
	}
	r.Reservation = id
	d, err := cloud.DepositState(ctx, id)
	if err != nil {
		return err
	}
	paid := int64(math.Round(d.Paid * 100))
	r.CloudCents = &paid
	switch {
	case d.Currency != "" && !strings.EqualFold(d.Currency, r.Currency):
		errorf(&r.Result, r.Currency, "currency %s, the reservation is in %s", r.Currency, d.Currency)
	case in.Verify && paid > 0:
		r.Status, r.Problem = Done, fmt.Sprintf("OPERA Cloud has a deposit of %.2f", d.Paid)
	case paid >= r.Cents:
		r.Status, r.Problem = Done, fmt.Sprintf("OPERA Cloud already has a deposit of %.2f", d.Paid)
	case paid > 0:
		errorf(&r.Result, "", "OPERA Cloud has a deposit of %.2f, V5 %.2f: check it by hand", d.Paid, r.amount())
	}
	return nil
}

// reservationFinder finds cloud reservations by an external reference (*ohip.Client).
type reservationFinder interface {
	FindReservations(ctx context.Context, extSystem, id string) ([]string, error)
}

// ambiguous is a V5 reservation ID found on several cloud reservations.
type ambiguous struct{ id string }

func (a ambiguous) Error() string {
	return "reservation " + a.id + " is on several OPERA Cloud reservations (PMSID)"
}

// findReservation is the cloud reservation of a V5 reservation: the job store's, else the one
// with that PMSID; "" when neither has it.
func findReservation(ctx context.Context, v5 string, st *store.Store, cloud reservationFinder) (string, error) {
	if st != nil {
		if id, ok, err := st.DstID(ctx, store.EntityReservation, v5); err != nil {
			return "", err
		} else if ok {
			return id, nil
		}
	}
	ids, err := cloud.FindReservations(ctx, pmsID, v5)
	switch {
	case err != nil:
		return "", err
	case len(ids) > 1:
		return "", ambiguous{v5}
	case len(ids) == 1:
		return ids[0], nil
	}
	return "", nil
}

// FindReservation is findReservation for the Update OPERA Cloud actions (phase 41a): the cloud
// reservation of a V5 confirmation number, "" when OPERA Cloud has none.
func FindReservation(ctx context.Context, v5 string, st *store.Store, cloud interface {
	FindReservations(ctx context.Context, extSystem, id string) ([]string, error)
}) (string, error) {
	return findReservation(ctx, v5, st, cloud)
}

// parseCents reads an amount ("147601.24", "0") into cents; negative amounts are refused.
func parseCents(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, errors.New("empty")
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f < 0 || math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, fmt.Errorf("%q is not an amount", s)
	}
	return int64(math.Round(f * 100)), nil
}

// DepositResults are the plain results of the lines, for printing; the cloud reservation goes
// in Room's place ("reservation" column).
func DepositResults(rows []DepositRow) []Result {
	out := make([]Result, len(rows))
	for i, r := range rows {
		out[i] = r.Result
		out[i].Reservation = r.Reservation
	}
	return out
}

// DepositSummary counts the outcomes; Ready lines count as changed (a dry run's plan).
func DepositSummary(rows []DepositRow, planned bool) Summary {
	s := countWaiting(DepositResults(rows))
	if planned {
		for _, r := range rows {
			if r.Status == Ready {
				s.Changed++
			}
		}
	}
	return s
}

func countWaiting(rs []Result) Summary {
	var s Summary
	s.count(rs)
	for _, r := range rs {
		if r.Status == Waiting {
			s.Waiting++
		}
	}
	return s
}

// PostDeposits posts the Ready lines, one postDepositPayment each, without reading them back
// (phase 55b: the check's read of the deposit is the duplicate guard); the lines of one
// reservation go one after another, the reservations with workers at once. Each line has a job
// (store.EntityDeposit, step deposit), committed inflight before its call leaves; OHIP's 2xx =
// Changed; a refused call fails the line and the next goes on; a lost answer leaves the job
// inflight and the next check reads OPERA Cloud first (a deposit found there closes it), never a
// blind second POST. A locked answer is sent again after 5 s and 20 s.
func PostDeposits(ctx context.Context, cloud DepositCloud, st *store.Store, hotelID string, cashierID, workers int, file, hash string, rows []DepositRow) (Summary, error) {
	var ready []int
	for i := range rows {
		r := &rows[i]
		if r.Status == Done && r.Reservation != "" {
			if err := closeJob(ctx, st, store.EntityDeposit, r.Key, store.StepDeposit, r.Reservation); err != nil {
				return DepositSummary(rows, false), err
			}
		}
		if r.Status == Ready {
			ready = append(ready, i)
		}
	}
	groups := groupBy(ready, func(i int) string { return rows[i].Reservation })
	err := runGroups(ctx, workers, groups, func(i int) error {
		r := &rows[i]
		j, err := startJob(ctx, st, store.EntityDeposit, r.Key, store.StepDeposit, file, hash)
		if err != nil {
			return err
		}
		body, err := ohip.DepositBody(hotelID, r.Reservation, cashierID, r.Method, r.amount(), r.Currency, r.Reference, r.Remark)
		if err == nil {
			jctx := store.WithJob(ctx, store.EntityDeposit, r.Key, store.StepDeposit)
			err = send(ctx, func() error { return cloud.PostDeposit(jctx, r.Reservation, body) })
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
	sum := DepositSummary(rows, false)
	countPosted(&sum, DepositResults(rows))
	return sum, err
}

// chooseKey picks the column whose ID finds a line's reservation (phase 37h, package v5key):
// the setting, else CONFIRMATION_NO, with a warning when the file's posted reservations are
// clearly under RESV_NAME_ID. withArrival: the file's ARRIVAL takes part (the guest ledger has none).
func chooseKey(ctx context.Context, rows []csvin.Row, st *store.Store, setting string, withArrival bool) (v5key.Choice, error) {
	posted, err := v5key.PostedFromStore(ctx, st)
	if err != nil {
		return v5key.Choice{}, err
	}
	lines := make([]v5key.Line, 0, len(rows))
	for _, row := range rows {
		l := v5key.Line{ResvNameID: row.Get("RESV_NAME_ID"), Confirmation: row.Get("CONFIRMATION_NO")}
		if withArrival {
			l.Arrival, _ = parseDate(row.Get("ARRIVAL")) // "" when unreadable: the line's own error
		}
		lines = append(lines, l)
	}
	return v5key.Choose(lines, posted, setting), nil
}
