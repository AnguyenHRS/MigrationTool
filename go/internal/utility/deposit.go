package utility

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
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
	// PaymentMethod is settings migrationPaymentMethod: every deposit is posted with it (the
	// V5 method only goes into the remark), so migrated money can be traced.
	PaymentMethod string
	CloudMethods  map[string]bool // the hotel's payment methods
	BusinessDate  string
	HotelID       string
	CashierID     int            // settings cashierId (0 = not set)
	Cashiers      map[int]string // the hotel's cashiers (getListOfValues Cashiers): ID -> name
	Store         *store.Store   // nil: no job store yet (no earlier run, no migrated reservation)
	Log           func(format string, a ...any)
}

// CheckDeposits decides each line (docs/utilities-design.md §4, decisions.md 2026-10-26).
// Offline first: missing V5 reservation ID, bad dates or amount and a reservation twice are
// errors; an arrival before the business date or nothing paid is Ignore;
// a line posted by an earlier run is Done. The others are looked up (job store, else OPERA Cloud
// by PMSID): not found = Waiting; then compared with the deposit already paid: covered = Done,
// partly paid = error (checked by hand), other currency = error, else Ready. A line that would be
// posted is an error while the settings name no cashier or payment method of the hotel.
func CheckDeposits(ctx context.Context, rows []csvin.Row, in DepositInput, cloud DepositCloud) ([]DepositRow, error) {
	if err := oneResort(rows); err != nil {
		return nil, err
	}
	if in.Log == nil {
		in.Log = func(string, ...any) {}
	}
	seen := map[string]int{}
	out := make([]DepositRow, 0, len(rows))
	looked := 0
	for _, row := range rows {
		r := DepositRow{Result: Result{Key: row.Get("RESV_NAME_ID"), Line: row.Line, Status: Ready}}
		if !checkDepositLine(&r, row, in, seen) {
			out = append(out, r)
			continue
		}
		if err := checkDepositCloud(ctx, &r, in, cloud); err != nil {
			return nil, err
		}
		if r.Status == Ready {
			checkPostingSettings(&r.Result, in)
		}
		if looked++; looked%50 == 0 {
			in.Log("deposit ledger: %d reservations read", looked)
		}
		out = append(out, r)
	}
	return out, nil
}

// checkDepositLine runs the offline rules; true when the line still needs the cloud.
func checkDepositLine(r *DepositRow, row csvin.Row, in DepositInput, seen map[string]int) bool {
	arrival, errA := parseDate(row.Get("ARRIVAL"))
	cents, errC := parseCents(row.Get("TOTAL_PAID_AMT"))
	r.Cents, r.Currency = cents, strings.ToUpper(row.Get("CURRENCY"))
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
		return false
	}
	r.Method = in.PaymentMethod
	if line, dup := seen[r.Key]; dup {
		errorf(&r.Result, r.Key, "reservation %s is also on line %d", r.Key, line)
		return false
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
	switch {
	case arrival < in.BusinessDate:
		r.Status, r.Severity, r.Problem = Ignore, "warning", "arrived before the business date "+in.BusinessDate
		return false
	case r.Cents == 0:
		r.Status, r.Severity, r.Problem = Ignore, "warning", "nothing paid in V5"
		return false
	}
	if in.Store != nil {
		j, ok, err := in.Store.Get(context.Background(), store.EntityDeposit, r.Key, store.StepDeposit)
		if err == nil && ok && j.Status == store.Done {
			r.Status, r.Reservation, r.Problem = Done, j.DstID, "posted by an earlier run"
			return false
		}
	}
	return true
}

// checkDepositCloud finds the line's reservation and compares it with the deposit already paid.
func checkDepositCloud(ctx context.Context, r *DepositRow, in DepositInput, cloud DepositCloud) error {
	id, err := findReservation(ctx, r.Key, in.Store, cloud)
	if err != nil {
		var amb ambiguous
		if errors.As(err, &amb) {
			errorf(&r.Result, r.Key, "%v", err)
			return nil
		}
		return err
	}
	if id == "" {
		r.Status, r.Severity, r.Problem = Waiting, "warning", "reservation not in OPERA Cloud yet: posted on a later run"
		return nil
	}
	r.Reservation = id
	d, err := cloud.DepositState(ctx, id)
	if err != nil {
		return err
	}
	paid := int64(math.Round(d.Paid * 100))
	switch {
	case d.Currency != "" && !strings.EqualFold(d.Currency, r.Currency):
		errorf(&r.Result, r.Currency, "currency %s, the reservation is in %s", r.Currency, d.Currency)
	case paid >= r.Cents:
		r.Status, r.Problem = Done, fmt.Sprintf("OPERA Cloud already has a deposit of %.2f", d.Paid)
	case paid > 0:
		errorf(&r.Result, "", "OPERA Cloud has a deposit of %.2f, V5 %.2f: check it by hand", d.Paid, r.amount())
	}
	return nil
}

// checkPostingSettings makes a line that would be posted an error when the settings name no
// cashier (OPERA refuses the payment: FOF00094 Invalid Cashier) or no payment method of the hotel;
// the message lists the hotel's.
func checkPostingSettings(r *Result, in DepositInput) {
	if _, ok := in.Cashiers[in.CashierID]; !ok || in.CashierID == 0 {
		cashierError(r, in)
		return
	}
	if !in.CloudMethods[in.PaymentMethod] {
		what := "settings migrationPaymentMethod is not set"
		if in.PaymentMethod != "" {
			what = fmt.Sprintf("settings migrationPaymentMethod %q is not a payment method of the hotel", in.PaymentMethod)
		}
		errorf(r, in.PaymentMethod, "%s; payment methods: %s", what, strings.Join(sortedKeys(in.CloudMethods), ", "))
	}
}

func cashierError(r *Result, in DepositInput) {
	ids := make([]int, 0, len(in.Cashiers))
	for id := range in.Cashiers {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	var list []string
	for _, id := range ids {
		list = append(list, fmt.Sprintf("%d %s", id, in.Cashiers[id]))
	}
	what := "settings cashierId is not set"
	if in.CashierID != 0 {
		what = fmt.Sprintf("settings cashierId %d is not a cashier of the hotel", in.CashierID)
	}
	errorf(r, "", "%s; cashiers: %s", what, strings.Join(list, ", "))
}

// ambiguous is a V5 reservation ID found on several cloud reservations.
type ambiguous struct{ id string }

func (a ambiguous) Error() string {
	return "reservation " + a.id + " is on several OPERA Cloud reservations (PMSID)"
}

// findReservation is the cloud reservation of a V5 reservation: the job store's, else the one
// with that PMSID; "" when neither has it.
func findReservation(ctx context.Context, v5 string, st *store.Store, cloud DepositCloud) (string, error) {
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

// PostDeposits posts the Ready lines, one postDepositPayment each, and reads each reservation
// back. Each line has a job (store.EntityDeposit, step deposit), committed inflight before its
// call leaves; a refused call fails the line; a lost answer leaves the job inflight and the next
// check reads OPERA Cloud first (a deposit found there closes it), never a blind second POST.
func PostDeposits(ctx context.Context, cloud DepositCloud, st *store.Store, hotelID string, cashierID int, file, hash string, rows []DepositRow) (Summary, error) {
	sum := DepositSummary(rows, false)
	for i := range rows {
		r := &rows[i]
		if r.Status == Done && r.Reservation != "" {
			if err := closeInflight(ctx, st, r.Key, r.Reservation); err != nil {
				return sum, err
			}
		}
		if r.Status != Ready {
			continue
		}
		j, err := st.Enqueue(ctx, store.EntityDeposit, r.Key, store.StepDeposit, file, hash)
		if err == nil {
			j, err = st.Begin(ctx, j)
		}
		if err != nil {
			return sum, err
		}
		body, err := ohip.DepositBody(hotelID, r.Reservation, cashierID, r.Method, r.amount(), r.Currency, r.Reference, r.Remark)
		if err == nil {
			err = cloud.PostDeposit(store.WithJob(ctx, store.EntityDeposit, r.Key, store.StepDeposit), r.Reservation, body)
		}
		if err != nil {
			if ohip.Definite(err) {
				_, err2 := st.Fail(ctx, j, err.Error())
				r.Problem = err.Error()
				err = err2
			} else {
				_, err2 := st.Unknown(ctx, j, err.Error())
				r.Problem = "answer lost (" + err.Error() + "); the next run reads OPERA Cloud first"
				err = err2
			}
			if err != nil {
				return sum, err
			}
			r.Status, r.Severity = Failed, "error"
			sum.Failed++
			continue
		}
		d, err := cloud.DepositState(ctx, r.Reservation)
		if err != nil {
			return sum, fmt.Errorf("read back %s: %w", r.Reservation, err) // job stays inflight
		}
		if int64(math.Round(d.Paid*100)) < r.Cents {
			cause := fmt.Sprintf("read back: deposit paid %.2f, want %.2f", d.Paid, r.amount())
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

// closeInflight marks done the inflight job of a line whose deposit the check found (an earlier
// answer was lost).
func closeInflight(ctx context.Context, st *store.Store, key, reservation string) error {
	j, ok, err := st.Get(ctx, store.EntityDeposit, key, store.StepDeposit)
	if err != nil || !ok || j.Status != store.Inflight {
		return err
	}
	_, err = st.Done(ctx, j, reservation)
	return err
}
