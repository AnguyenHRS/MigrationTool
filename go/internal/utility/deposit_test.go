package utility

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/v5key"
)

// fakeDeposits is an OPERA Cloud with reservations by PMSID and their deposits; refuse fails a
// POST, lose loses its answer after storing it, drop accepts it and stores nothing.
type fakeDeposits struct {
	byPMS    map[string][]string
	paid     map[string]float64
	currency map[string]string
	posts    []string
	reads    int
	refuse   error
	lose     bool
	drop     bool
}

func (f *fakeDeposits) FindReservations(_ context.Context, sys, id string) ([]string, error) {
	if sys != "PMSID" {
		return nil, errors.New("unexpected system " + sys)
	}
	return f.byPMS[id], nil
}

func (f *fakeDeposits) DepositState(_ context.Context, id string) (ohip.Deposit, error) {
	f.reads++
	return ohip.Deposit{Paid: f.paid[id], Currency: f.currency[id]}, nil
}

func (f *fakeDeposits) PostDeposit(_ context.Context, id string, body []byte) error {
	f.posts = append(f.posts, id)
	if f.refuse != nil {
		return f.refuse
	}
	var b struct {
		Criteria struct {
			PostingAmount struct{ Amount float64 }
		}
	}
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	if !f.drop {
		f.paid[id] += b.Criteria.PostingAmount.Amount
	}
	if f.lose {
		return errors.New("postDepositPayment: timeout")
	}
	return nil
}

func depositInput(t *testing.T, st *store.Store) DepositInput {
	return DepositInput{PostingSetup: PostingSetup{PaymentMethod: "CA", CloudMethods: map[string]bool{"CA": true, "BK": true}, CashierID: 7, Cashiers: map[int]string{7: "MIGRATION", 2: "FRONT"}},
		BusinessDate: "2025-11-20", HotelID: "H", Store: st,
		KeyColumn: v5key.ResvNameID} // the fixtures' PMSIDs are RESV_NAME_IDs (Match by, phase 37h)
}

func depositRows(t *testing.T, lines ...string) []csvin.Row {
	t.Helper()
	csv := strings.Join(DepositColumns, ",") + "\n" + strings.Join(lines, "\n") + "\n"
	rs, err := csvin.Read(strings.NewReader(csv), DepositColumns)
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

// TestDepositSample: the V5 sample parses (758 lines, DD-MON-YY dates, quoted fields); none being
// migrated, every line waits; the V5 method only goes into the remark.
func TestDepositSample(t *testing.T) {
	rs, err := csvin.Load(filepath.Join("..", "..", "..", "Newsamples", "Utilities", "Deposit_Ledger.csv"), DepositColumns)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 758 {
		t.Fatalf("%d rows", len(rs))
	}
	cloud := &fakeDeposits{byPMS: map[string][]string{}, paid: map[string]float64{}}
	in := depositInput(t, nil)
	got, err := CheckDeposits(context.Background(), rs, in, cloud)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range got {
		if r.Status != Waiting {
			t.Fatalf("line %+v", r)
		}
	}
	if got[0].Target != "CA 147601.24 BTN" || got[0].Reference != "MIG-DEP 323443" || got[0].Remark != "V5 deposit paid 2026-07-30, V5 payment CS" {
		t.Errorf("first line %+v", got[0])
	}
}

func TestCheckDeposits(t *testing.T) {
	cloud := &fakeDeposits{
		byPMS:    map[string][]string{"1": {"901"}, "2": {"902"}, "3": {"903"}, "4": {"904"}, "9": {"991", "992"}},
		paid:     map[string]float64{"902": 50, "903": 10},
		currency: map[string]string{"904": "SGD"},
	}
	rows := depositRows(t,
		`H,1,01-DEC-25,C1,BTN,100.50,30-JUL-26,CS`, // Ready
		`H,2,01-DEC-25,C2,BTN,50,,CS`,              // already paid: Done
		`H,3,01-DEC-25,C3,BTN,25,,BOBLU`,           // partly paid: Error
		`H,4,01-DEC-25,C4,BTN,25,,CS`,              // other currency: Error
		`H,5,01-DEC-25,C5,BTN,25,,CS`,              // not migrated: Waiting
		`H,6,01-NOV-25,C6,BTN,25,,CS`,              // arrived: Ignore
		`H,7,01-DEC-25,C7,BTN,0,,CS`,               // nothing paid: Ignore
		`H,1,01-DEC-25,C1,BTN,1,,CS`,               // twice
		`H,8,01-DEC-25,C8,BTN,1,,ZZ`,               // any V5 method: the setting\'s is posted
		`H,9,01-DEC-25,C9,BTN,1,,CS`,               // several cloud reservations
		`H,10,2025-13-01,C10,BTN,1,,CS`,            // bad date
		`H,11,01-DEC-25,C11,BTN,-5,,CS`,            // negative
		`H,,01-DEC-25,C12,BTN,1,,CS`,               // no reservation ID
	)
	got, err := CheckDeposits(context.Background(), rows, depositInput(t, nil), cloud)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ status, reservation, problem string }{
		{Ready, "901", ""},
		{Done, "902", "already has a deposit of 50.00"},
		{Error, "903", "deposit of 10.00, V5 25.00: check it by hand"},
		{Error, "904", "currency BTN, the reservation is in SGD"},
		{Waiting, "", "not in OPERA Cloud yet"},
		{Ignore, "", "arrived before the business date"},
		{Ignore, "", "nothing paid in V5"},
		{Error, "", "also on line 2"},
		{Waiting, "", "not in OPERA Cloud yet"},
		{Error, "", "on several OPERA Cloud reservations"},
		{Error, "", "ARRIVAL"},
		{Error, "", `"-5" is not an amount`},
		{Error, "", "RESV_NAME_ID is empty"},
	}
	for i, w := range want {
		r := got[i]
		if r.Status != w.status || r.Reservation != w.reservation || !strings.Contains(r.Problem, w.problem) {
			t.Errorf("line %d: %+v, want %+v", r.Line, r, w)
		}
	}
	if got[0].Target != "CA 100.50 BTN" || got[2].Method != "CA" || got[8].Remark != "V5 payment ZZ" {
		t.Errorf("details %+v %+v", got[0], got[2])
	}
	if s := DepositSummary(got, true); s != (Summary{Changed: 1, Done: 1, Ignored: 2, Invalid: 7, Waiting: 2}) {
		t.Errorf("summary %+v", s)
	}
	if cloud.reads != 4 { // line 9 waits: no cloud reservation to read
		t.Errorf("%d deposit reads, want 4 (errors and ignored lines read nothing)", cloud.reads)
	}

	// No payment method, or one the hotel lacks: the line that would be posted is an error naming them.
	for _, m := range []string{"", "ZZ"} {
		in := depositInput(t, nil)
		in.PaymentMethod = m
		got, _ := CheckDeposits(context.Background(), depositRows(t, `H,1,01-DEC-25,C1,BTN,100.50,,CS`), in, cloud)
		want := "migrationPaymentMethod is not set; payment methods: BK, CA"
		if m == "ZZ" {
			want = `migrationPaymentMethod "ZZ" is not a payment method of the hotel; payment methods: BK, CA`
		}
		if got[0].Status != Error || !strings.Contains(got[0].Problem, want) {
			t.Errorf("method %q: %+v", m, got[0])
		}
	}
	// No cashier, or one the hotel lacks: the line that would be posted is an error naming them.
	for _, id := range []int{0, 9} {
		in := depositInput(t, nil)
		in.CashierID = id
		got, _ := CheckDeposits(context.Background(), depositRows(t, `H,1,01-DEC-25,C1,BTN,100.50,,CS`), in, cloud)
		want := "cashierId is not set; cashiers: 2 FRONT, 7 MIGRATION"
		if id == 9 {
			want = "cashierId 9 is not a cashier of the hotel; cashiers: 2 FRONT, 7 MIGRATION"
		}
		if got[0].Status != Error || !strings.Contains(got[0].Problem, want) {
			t.Errorf("cashier %d: %+v", id, got[0])
		}
	}
}

// TestPostDeposits: one POST per line, read back and done; a re-run sends nothing; a deposit
// missing when read back fails; a refused POST fails and a later run tries again; a lost answer
// leaves the job inflight and the next run finds the deposit (no second POST) and closes it.
func TestPostDeposits(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	cloud := &fakeDeposits{byPMS: map[string][]string{"1": {"901"}, "2": {"902"}, "3": {"903"}}, paid: map[string]float64{}}
	lines := []string{`H,1,01-DEC-25,C1,BTN,10,,CS`, `H,2,01-DEC-25,C2,BTN,20,,BOBLU`}
	run := func() ([]DepositRow, Summary) {
		rows, err := CheckDeposits(ctx, depositRows(t, lines...), depositInput(t, st), cloud)
		if err != nil {
			t.Fatal(err)
		}
		sum, err := PostDeposits(ctx, cloud, st, "H", 7, "Deposit_Ledger.csv", "h1", rows)
		if err != nil {
			t.Fatal(err)
		}
		return rows, sum
	}
	_, sum := run()
	if fmt.Sprint(cloud.posts) != "[901 902]" || sum != (Summary{Changed: 2}) || cloud.paid["902"] != 20 {
		t.Fatalf("posts %v summary %+v paid %v", cloud.posts, sum, cloud.paid)
	}
	if j, _, _ := st.Get(ctx, store.EntityDeposit, "1", store.StepDeposit); j.Status != store.Done || j.DstID != "901" {
		t.Errorf("job %+v", j)
	}
	cloud.posts = nil
	if _, sum = run(); len(cloud.posts) != 0 || sum != (Summary{Done: 2}) {
		t.Errorf("re-run posts %v summary %+v", cloud.posts, sum)
	}

	lines = []string{`H,3,01-DEC-25,C3,BTN,30,,CS`}
	cloud.drop, cloud.posts = true, nil
	if rows, sum := run(); sum != (Summary{Failed: 1}) || !strings.Contains(rows[0].Problem, "read back: deposit paid 0.00, want 30.00") {
		t.Errorf("dropped %+v %+v", sum, rows[0])
	}
	cloud.drop, cloud.refuse = false, &ohip.HTTPError{Op: "postDepositPayment", Status: 400, Detail: "method not allowed"}
	if rows, sum := run(); sum != (Summary{Failed: 1}) || !strings.Contains(rows[0].Problem, "method not allowed") {
		t.Errorf("refused %+v %+v", sum, rows[0])
	}
	cloud.refuse, cloud.lose, cloud.posts = nil, true, nil
	if rows, sum := run(); sum != (Summary{Failed: 1}) || !strings.Contains(rows[0].Problem, "answer lost") {
		t.Errorf("lost %+v %+v", sum, rows[0])
	}
	if j, _, _ := st.Get(ctx, store.EntityDeposit, "3", store.StepDeposit); j.Status != store.Inflight {
		t.Errorf("lost job %+v", j)
	}
	cloud.lose, cloud.posts = false, nil
	if _, sum = run(); len(cloud.posts) != 0 || sum != (Summary{Done: 1}) {
		t.Errorf("after lost answer posts %v summary %+v", cloud.posts, sum)
	}
	if j, _, _ := st.Get(ctx, store.EntityDeposit, "3", store.StepDeposit); j.Status != store.Done {
		t.Errorf("lost job not closed %+v", j)
	}
}
