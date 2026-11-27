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
)

// fakeAR is an OPERA Cloud with AR accounts by number and their old balances by reference;
// refuse fails a POST, lose loses its answer after storing it, miss hides postings from reads.
type fakeAR struct {
	accounts     map[string][]ohip.ARAccount
	postings     map[string][]ohip.ARPosting // account ID -> postings
	posts        []string
	reads        int
	invoiceReads int
	refuse       error
	lose         bool
	miss         bool
}

func (f *fakeAR) FindARAccounts(_ context.Context, no string) ([]ohip.ARAccount, error) {
	f.reads++
	return f.accounts[no], nil
}

func (f *fakeAR) ARPostings(_ context.Context, id string) ([]ohip.ARPosting, error) {
	f.invoiceReads++
	if f.miss {
		return nil, nil
	}
	return f.postings[id], nil
}

func (f *fakeAR) PostOldBalance(_ context.Context, body []byte) error {
	var b struct {
		OldBalances []struct {
			AccountID struct {
				AccountID struct{ ID string }
			}
			Posting struct {
				PostingReference string
				Amount           struct{ Amount float64 }
			}
		}
	}
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	ob := b.OldBalances[0]
	id := ob.AccountID.AccountID.ID
	f.posts = append(f.posts, fmt.Sprintf("%s:%s:%.2f", id, ob.Posting.PostingReference, ob.Posting.Amount.Amount))
	if f.refuse != nil {
		return f.refuse
	}
	f.postings[id] = append(f.postings[id], ohip.ARPosting{Reference: ob.Posting.PostingReference, Amount: ob.Posting.Amount.Amount})
	if f.lose {
		return errors.New("timeout")
	}
	return nil
}

func arInput(st *store.Store) ARInput {
	return ARInput{PostingSetup: PostingSetup{CashierID: 24, Cashiers: map[int]string{24: "DEMO"}}, HotelID: "H", Store: st}
}

const arHeader = "RESORT,ACCOUNT_NO,ACCOUNT_NAME,TRX_DATE,INVOICE_NO,FOLIO_NO,AMOUNT,CURRENCY,OPEN"

func arRows(t *testing.T, lines ...string) []csvin.Row {
	t.Helper()
	rs, err := csvin.Read(strings.NewReader(arHeader+"\n"+strings.Join(lines, "\n")+"\n"), ARColumns)
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

func arAcc(id, no string) ohip.ARAccount {
	return ohip.ARAccount{ID: id, AccountNo: no, ProfileID: "P" + id, Name: "Cloud " + no}
}

// TestARSample: the V5 sample parses (28 invoices, 6 accounts, quoted names with a comma); with
// every account in OPERA Cloud each line is Ready, one account read each; the partly paid invoice
// posts its open part.
func TestARSample(t *testing.T) {
	rows, err := csvin.Load(filepath.Join("..", "..", "..", "Newsamples", "Utilities", "AR_Ledger.csv"), ARColumns)
	if err != nil || len(rows) != 28 {
		t.Fatalf("%d rows, %v", len(rows), err)
	}
	if got := rows[18].Get("ACCOUNT_NAME"); got != "Villa#33,Gurdist Chansrichawla" {
		t.Errorf("quoted name %q", got)
	}
	cloud := &fakeAR{accounts: map[string][]ohip.ARAccount{}, postings: map[string][]ohip.ARPosting{}}
	for _, r := range rows {
		no := r.Get("ACCOUNT_NO")
		cloud.accounts[no] = []ohip.ARAccount{arAcc("A-"+no, no)}
	}
	got, err := CheckARLedger(context.Background(), rows, arInput(nil), cloud)
	if err != nil {
		t.Fatal(err)
	}
	if len(cloud.accounts) != 6 || cloud.reads != 6 || cloud.invoiceReads != 6 {
		t.Errorf("accounts %d, reads %d, invoice reads %d (one each per account)", len(cloud.accounts), cloud.reads, cloud.invoiceReads)
	}
	partly := 0
	for i, r := range got {
		if r.Status != Ready {
			t.Errorf("line %d: %+v", r.Line, r.Result)
		}
		if rows[i].Get("AMOUNT") != rows[i].Get("OPEN") {
			partly++
			if r.Key != "TI267/41100" || r.Cents != 15227154 {
				t.Errorf("partly paid %s %d", r.Key, r.Cents)
			}
		}
	}
	if partly != 1 {
		t.Errorf("%d partly paid lines, want 1", partly)
	}
}

func TestCheckARLedger(t *testing.T) {
	ok := `X,CO1,N,2026-08-12,100,500,20,SGD,10`
	acc := []ohip.ARAccount{arAcc("1", "CO1")}
	cases := []struct {
		name, line, status, problem string
		accounts                    []ohip.ARAccount
		postings                    []ohip.ARPosting
		setup                       *PostingSetup
	}{
		{"ready", ok, Ready, "", acc, nil, nil},
		{"V5 date", `X,CO1,N,12-AUG-26,100,500,20,SGD,10`, Ready, "", acc, nil, nil},
		{"no account", ok, Waiting, "not in OPERA Cloud yet", nil, nil, nil},
		{"two accounts", ok, Error, "on 2 AR accounts", []ohip.ARAccount{arAcc("1", "CO1"), arAcc("2", "CO1")}, nil, nil},
		{"no profile", ok, Error, "has no profile", []ohip.ARAccount{{ID: "1", AccountNo: "CO1"}}, nil, nil},
		{"posted", ok, Done, "already has MIG-AR 100", acc, []ohip.ARPosting{{Reference: "MIG-AR 10"}, {Reference: "MIG-AR 100"}}, nil},
		{"other invoice posted", ok, Ready, "", acc, []ohip.ARPosting{{Reference: "MIG-AR 10"}, {Reference: "MIG-AR 1000"}}, nil},
		{"open 0", `X,CO1,N,2026-08-12,100,500,20,SGD,0`, Ignore, "open balance 0", nil, nil, nil},
		// A credit invoice (refund, card adjustment) is posted as a negative old balance (phase 45a).
		{"open negative", `X,CO1,N,2026-08-12,100,500,-20,SGD,-5`, Ready, "", acc, nil, nil},
		{"bad open", `X,CO1,N,2026-08-12,100,500,20,SGD,abc`, Error, "OPEN", nil, nil, nil},
		{"bad date", `X,CO1,N,2026-13-40,100,500,20,SGD,10`, Error, "TRX_DATE", nil, nil, nil},
		{"bad folio", `X,CO1,N,2026-08-12,100,F1,20,SGD,10`, Error, "FOLIO_NO", nil, nil, nil},
		{"no currency", `X,CO1,N,2026-08-12,100,500,20,,10`, Error, "CURRENCY is empty", nil, nil, nil},
		{"no invoice", `X,CO1,N,2026-08-12,,500,20,SGD,10`, Ready, "", acc, nil, nil},
		{"no cashier", ok, Error, "cashierId is not set", acc, nil, &PostingSetup{Cashiers: map[int]string{24: "DEMO"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cloud := &fakeAR{accounts: map[string][]ohip.ARAccount{"CO1": c.accounts}, postings: map[string][]ohip.ARPosting{"1": c.postings}}
			in := arInput(nil)
			if c.setup != nil {
				in.PostingSetup = *c.setup
			}
			got, err := CheckARLedger(context.Background(), arRows(t, c.line), in, cloud)
			if err != nil {
				t.Fatal(err)
			}
			if r := got[0]; r.Status != c.status || !strings.Contains(r.Problem, c.problem) {
				t.Errorf("got %s %q, want %s %q", r.Status, r.Problem, c.status, c.problem)
			}
		})
	}
	// The same invoice twice is an error on the second line.
	cloud := &fakeAR{accounts: map[string][]ohip.ARAccount{"CO1": acc}, postings: map[string][]ohip.ARPosting{}}
	got, err := CheckARLedger(context.Background(), arRows(t, ok, ok), arInput(nil), cloud)
	if err != nil || got[0].Status != Ready || got[1].Status != Error || !strings.Contains(got[1].Problem, "also on line 2") {
		t.Errorf("duplicate %+v %v", got, err)
	}
	// The hotel's export query has no RESORT column (phase 45b): read all the same.
	noResort, err := csvin.Read(strings.NewReader("ACCOUNT_NO,ACCOUNT_NAME,TRX_DATE,INVOICE_NO,FOLIO_NO,AMOUNT,CURRENCY,OPEN\nCO1,N,2026-08-12,100,500,20,SGD,10\n"), ARColumns)
	if err != nil {
		t.Fatalf("export without RESORT: %v", err)
	}
	if got, err = CheckARLedger(context.Background(), noResort, arInput(nil), cloud); err != nil || got[0].Status != Ready {
		t.Errorf("export without RESORT %+v %v", got, err)
	}
	// A credit goes out with its sign: the amount is the negative open balance.
	got, err = CheckARLedger(context.Background(), arRows(t, `X,CO1,N,2026-08-12,100,500,-20,SGD,-5.25`), arInput(nil), cloud)
	if err != nil || got[0].Status != Ready {
		t.Fatalf("credit %+v %v", got, err)
	}
	body, err := ARBody(got[0], "X", 24)
	if err != nil || !strings.Contains(string(body), `"amount":{"amount":-5.25,"currencyCode":"SGD"}`) {
		t.Errorf("credit body %s %v", body, err)
	}
	// FOLIO_NO 0 is sent as 0, and so is an empty one (OPERA refuses an old balance without folioNo).
	for _, c := range []struct{ folio, want string }{{"0", `"folioNo":0,`}, {"", `"folioNo":0,`}} {
		got, err = CheckARLedger(context.Background(), arRows(t, `X,CO1,N,2026-08-12,101,`+c.folio+`,-20,SGD,-5`), arInput(nil), cloud)
		if err != nil || got[0].Status != Ready {
			t.Fatalf("folio %q: %+v %v", c.folio, got, err)
		}
		body, err := ARBody(got[0], "X", 24)
		if err != nil || !strings.Contains(string(body), c.want) {
			t.Errorf("folio %q body %s %v", c.folio, body, err)
		}
	}
}

// TestPostARLedger: one old balance per line with the open amount, read back by reference; a
// re-run sends nothing; a refused call fails the line; a lost answer is not re-sent (the next
// check finds the posting and closes the job); a missed read-back is closed the same way.
func TestPostARLedger(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	cloud := &fakeAR{accounts: map[string][]ohip.ARAccount{"CO1": {arAcc("1", "CO1")}}, postings: map[string][]ohip.ARPosting{}}
	lines := []string{`X,CO1,N,2026-08-12,100,500,20,SGD,10`, `X,CO1,N,2026-08-13,101,501,5,SGD,5`}
	run := func() ([]ARRow, Summary) {
		rows, err := CheckARLedger(ctx, arRows(t, lines...), arInput(st), cloud)
		if err != nil {
			t.Fatal(err)
		}
		sum, err := PostARLedger(ctx, cloud, st, "H", 24, "AR_Ledger.csv", "h1", rows)
		if err != nil {
			t.Fatal(err)
		}
		return rows, sum
	}
	_, sum := run()
	if fmt.Sprint(cloud.posts) != "[1:MIG-AR 100:10.00 1:MIG-AR 101:5.00]" || sum != (Summary{Changed: 2}) {
		t.Fatalf("posts %v summary %+v", cloud.posts, sum)
	}
	if j, _, _ := st.Get(ctx, store.EntityARLedger, "CO1/100", store.StepPosting); j.Status != store.Done || j.DstID != "1" {
		t.Errorf("job %+v", j)
	}
	cloud.posts = nil
	if _, sum = run(); len(cloud.posts) != 0 || sum != (Summary{Done: 2}) {
		t.Errorf("re-run posts %v summary %+v", cloud.posts, sum)
	}

	lines = []string{`X,CO1,N,2026-08-12,102,502,7,SGD,7`}
	cloud.refuse, cloud.posts = &ohip.HTTPError{Op: "postAROldBalances", Status: 400, Detail: "bad folio"}, nil
	if rows, sum := run(); sum != (Summary{Failed: 1}) || !strings.Contains(rows[0].Problem, "bad folio") {
		t.Errorf("refused %+v %+v", sum, rows[0])
	}
	cloud.refuse, cloud.lose, cloud.posts = nil, true, nil
	if rows, sum := run(); sum != (Summary{Failed: 1}) || !strings.Contains(rows[0].Problem, "answer lost") {
		t.Errorf("lost %+v %+v", sum, rows[0])
	}
	cloud.lose, cloud.posts = false, nil
	if _, sum = run(); len(cloud.posts) != 0 || sum != (Summary{Done: 1}) {
		t.Errorf("after lost answer posts %v summary %+v", cloud.posts, sum)
	}
	if j, _, _ := st.Get(ctx, store.EntityARLedger, "CO1/102", store.StepPosting); j.Status != store.Done {
		t.Errorf("lost job not closed %+v", j)
	}

	lines = []string{`X,CO1,N,2026-08-12,103,503,4,SGD,4`}
	cloud.miss, cloud.posts = true, nil
	if rows, sum := run(); sum != (Summary{Failed: 1}) || !strings.Contains(rows[0].Problem, "read back: no old balance") {
		t.Errorf("missed %+v %+v", sum, rows[0])
	}
	cloud.miss, cloud.posts = false, nil
	if _, sum = run(); len(cloud.posts) != 0 || sum != (Summary{Done: 1}) {
		t.Errorf("after missed read-back posts %v summary %+v", cloud.posts, sum)
	}
	if j, _, _ := st.Get(ctx, store.EntityARLedger, "CO1/103", store.StepPosting); j.Status != store.Done {
		t.Errorf("missed job not closed %+v", j)
	}
}

// TestARNoInvoiceKey: a line without an invoice number (V5 "*Bank Transfers", an unapplied
// payment) gets a key from its date and amount, the same whatever the line order; a second line
// of the account with the same date and amount gets "-2"; the key is the MIG-AR reference.
func TestARNoInvoiceKey(t *testing.T) {
	acc := []ohip.ARAccount{arAcc("1", "CO1")}
	cloud := &fakeAR{accounts: map[string][]ohip.ARAccount{"CO1": acc}, postings: map[string][]ohip.ARPosting{}}
	lines := []string{
		`X,CO1,N,2026-11-25,,,-370978.19,SGD,-370978.19`,
		`X,CO1,N,25-NOV-26,,,-15.00,SGD,-15`,
		`X,CO1,N,2026-11-25,,,-15.00,SGD,-15.00`,
		`X,CO1,N,2026-11-24,,,20,SGD,20`,
	}
	keys := func(ls ...string) []string {
		got, err := CheckARLedger(context.Background(), arRows(t, ls...), arInput(nil), cloud)
		if err != nil {
			t.Fatal(err)
		}
		var ks []string
		for _, r := range got {
			if r.Status != Ready || r.Reference != "MIG-AR "+strings.TrimPrefix(r.Key, "CO1/") {
				t.Errorf("%+v", r)
			}
			ks = append(ks, r.Key)
		}
		return ks
	}
	want := "CO1/NOINV-20261125-370978.19CR CO1/NOINV-20261125-15.00CR CO1/NOINV-20261125-15.00CR-2 CO1/NOINV-20261124-20.00"
	if got := strings.Join(keys(lines...), " "); got != want {
		t.Errorf("keys\n%s\nwant\n%s", got, want)
	}
	// Another export with the lines in another order: the same keys for the distinct lines.
	got := keys(lines[3], lines[0])
	if got[0] != "CO1/NOINV-20261124-20.00" || got[1] != "CO1/NOINV-20261125-370978.19CR" {
		t.Errorf("reordered %v", got)
	}
}
