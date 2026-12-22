package utility

import (
	"context"
	"errors"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
)

// Phase 62a (R-02): a ledger line an earlier run posted is compared with what OPERA Cloud has now.

// doneLedgerJob records a ledger line as posted by an earlier run, to the cloud record dst.
func doneLedgerJob(t *testing.T, st *store.Store, entity, key, step, dst string) {
	t.Helper()
	ctx := context.Background()
	j, err := startJob(ctx, st, entity, key, step, "earlier.csv", "h0")
	if err == nil {
		_, err = st.Done(ctx, j, dst)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// postedCase is one line of a ledger an earlier run posted (or, with noJob, one whose reference
// is in OPERA Cloud without a done job) and what the check must say. cloud nil: OPERA Cloud has
// no posting with the line's reference (deposit: nothing paid).
type postedCase struct {
	name     string
	v5       string
	cloud    *float64
	currency string // the cloud reservation's (deposit)
	readErr  bool
	noJob    bool
	left     bool // the guest has checked out
	credit   bool // AR: a line without an invoice number, a credit
	status   string
	problem  string // the whole text, or its start when it ends in "..."
}

func amt(f float64) *float64 { return &f }

func (c postedCase) check(t *testing.T, r Result) {
	t.Helper()
	ok := r.Problem == c.problem
	if start, cut := strings.CutSuffix(c.problem, "..."); cut {
		ok = strings.HasPrefix(r.Problem, start)
	}
	if r.Status != c.status || !ok {
		t.Errorf("got %s %q, want %s %q", r.Status, r.Problem, c.status, c.problem)
	}
	if want := map[string]string{Error: "error", Ignore: "warning"}[c.status]; r.Severity != want {
		t.Errorf("severity %q, want %q", r.Severity, want)
	}
}

var postedDeposits = []postedCase{
	{name: "same", v5: "10.00", cloud: amt(10), status: Done, problem: "posted by an earlier run"},
	{name: "higher in V5", v5: "25.00", cloud: amt(10), status: Error, problem: "posted by an earlier run, but OPERA Cloud has 10.00 and V5 has 25.00: correct it in OPERA Cloud by hand"},
	{name: "lower in V5", v5: "4.00", cloud: amt(10), status: Error, problem: "posted by an earlier run, but OPERA Cloud has 10.00 and V5 has 4.00: correct it in OPERA Cloud by hand"},
	{name: "gone in OPERA Cloud", v5: "10.00", status: Error, problem: "posted by an earlier run, but OPERA Cloud has 0.00 and V5 has 10.00: correct it in OPERA Cloud by hand"},
	{name: "refunded in V5", v5: "0", cloud: amt(10), status: Error, problem: "posted by an earlier run, but OPERA Cloud has 10.00 and V5 has 0.00: correct it in OPERA Cloud by hand"},
	{name: "refunded in both", v5: "0", status: Ignore, problem: "nothing paid in V5"},
	{name: "other currency", v5: "10.00", cloud: amt(10), currency: "SGD", status: Error, problem: "currency BTN, the reservation is in SGD"},
	{name: "read refused", v5: "10.00", readErr: true, status: Error, problem: "could not read OPERA Cloud: ..."},
}

var postedGuests = []postedCase{
	{name: "same", v5: "10.00", cloud: amt(10), status: Done, problem: "posted by an earlier run"},
	{name: "higher in V5", v5: "25.00", cloud: amt(10), status: Error, problem: "posted by an earlier run, but OPERA Cloud has 10.00 and V5 has 25.00: correct it in OPERA Cloud by hand"},
	{name: "lower in V5", v5: "4.00", cloud: amt(10), status: Error, problem: "posted by an earlier run, but OPERA Cloud has 10.00 and V5 has 4.00: correct it in OPERA Cloud by hand"},
	{name: "same credit", v5: "-10.00", cloud: amt(-10), status: Done, problem: "posted by an earlier run"},
	{name: "same credit, OPERA's sign", v5: "-10.00", cloud: amt(10), status: Done, problem: "posted by an earlier run"},
	{name: "other credit", v5: "-12.50", cloud: amt(-10), status: Error, problem: "posted by an earlier run, but OPERA Cloud has -10.00 and V5 has -12.50: correct it in OPERA Cloud by hand"},
	{name: "missing", v5: "10.00", status: Error, problem: "posted by an earlier run, but OPERA Cloud does not have MIG-GL C1/1: check it by hand"},
	{name: "0 in V5", v5: "0", cloud: amt(10), status: Error, problem: "posted by an earlier run, but OPERA Cloud has 10.00 and V5 has 0.00: correct it in OPERA Cloud by hand"},
	{name: "0 in both", v5: "0", status: Ignore, problem: "balance 0: nothing to post"},
	{name: "checked out", v5: "10.00", cloud: amt(10), left: true, status: Done, problem: "posted by an earlier run"},
	{name: "read refused", v5: "10.00", readErr: true, status: Error, problem: "could not read OPERA Cloud: ..."},
	{name: "no job, same", v5: "10.00", cloud: amt(10), noJob: true, status: Done, problem: "OPERA Cloud already has MIG-GL C1/1"},
	{name: "no job, other amount", v5: "25.00", cloud: amt(10), noJob: true, status: Error, problem: "already posted (MIG-GL C1/1), but OPERA Cloud has 10.00 and V5 has 25.00: correct it in OPERA Cloud by hand"},
}

var postedAR = []postedCase{
	{name: "same", v5: "10.00", cloud: amt(10), status: Done, problem: "posted by an earlier run"},
	{name: "higher in V5", v5: "25.00", cloud: amt(10), status: Error, problem: "posted by an earlier run, but OPERA Cloud has 10.00 and V5 has 25.00: correct it in OPERA Cloud by hand"},
	{name: "lower in V5", v5: "4.00", cloud: amt(10), status: Error, problem: "posted by an earlier run, but OPERA Cloud has 10.00 and V5 has 4.00: correct it in OPERA Cloud by hand"},
	{name: "same credit", v5: "-12.34", cloud: amt(-12.34), status: Done, problem: "posted by an earlier run"},
	{name: "credit posted as a debit", v5: "-10.00", cloud: amt(10), status: Error, problem: "posted by an earlier run, but OPERA Cloud has 10.00 and V5 has -10.00: correct it in OPERA Cloud by hand"},
	{name: "no invoice number, credit", v5: "-2.50", cloud: amt(-2.5), credit: true, status: Done, problem: "posted by an earlier run"},
	{name: "missing", v5: "10.00", status: Error, problem: "posted by an earlier run, but OPERA Cloud does not have MIG-AR 100: check it by hand"},
	{name: "0 in V5", v5: "0", cloud: amt(10), status: Error, problem: "posted by an earlier run, but OPERA Cloud has 10.00 and V5 has 0.00: correct it in OPERA Cloud by hand"},
	{name: "0 in both", v5: "0", status: Ignore, problem: "open balance 0: nothing to post"},
	{name: "read refused", v5: "10.00", readErr: true, status: Error, problem: "could not read OPERA Cloud: ..."},
	{name: "no job, same", v5: "10.00", cloud: amt(10), noJob: true, status: Done, problem: "OPERA Cloud already has MIG-AR 100"},
	{name: "no job, other amount", v5: "25.00", cloud: amt(10), noJob: true, status: Error, problem: "already posted (MIG-AR 100), but OPERA Cloud has 10.00 and V5 has 25.00: correct it in OPERA Cloud by hand"},
}

var errRead = errors.New("HTTP 503")

// refusedDeposits, refusedGuest and refusedAR refuse the read the comparison needs.
type refusedDeposits struct{ *fakeDeposits }

func (refusedDeposits) DepositState(context.Context, string) (ohip.Deposit, error) {
	return ohip.Deposit{}, errRead
}

type refusedGuest struct{ *fakeGuest }

func (refusedGuest) GuestPostings(context.Context, string, string) ([]ohip.Posting, error) {
	return nil, errRead
}

type refusedAR struct{ *fakeAR }

func (refusedAR) ARPostings(context.Context, string) ([]ohip.ARPosting, error) {
	return nil, errRead
}

// deposit checks the case's line; the reservation cannot be found by its V5 ID, so only the
// job's cloud ID leads to it. It returns the fake to look at its POSTs.
func (c postedCase) deposit(t *testing.T) (*store.Store, DepositCloud, *fakeDeposits, []DepositRow) {
	t.Helper()
	st := openStore(t)
	doneLedgerJob(t, st, store.EntityDeposit, "1", store.StepDeposit, "901")
	f := &fakeDeposits{byPMS: map[string][]string{}, paid: map[string]float64{}, currency: map[string]string{"901": c.currency}}
	if c.cloud != nil {
		f.paid["901"] = *c.cloud
	}
	var cloud DepositCloud = f
	if c.readErr {
		cloud = refusedDeposits{f}
	}
	rows, err := CheckDeposits(context.Background(), depositRows(t, `H,1,01-DEC-25,C1,BTN,`+c.v5+`,,CS`), depositInput(t, st), cloud)
	if err != nil {
		t.Fatal(err)
	}
	return st, cloud, f, rows
}

func (c postedCase) guest(t *testing.T) (*store.Store, GuestCloud, *fakeGuest, []GuestRow) {
	t.Helper()
	st := openStore(t)
	f := &fakeGuest{byRoom: map[string][]string{}, status: map[string]string{"901": "InHouse"}, postings: map[string][]ohip.Posting{}}
	if c.noJob {
		f.byRoom["0101"] = []string{"901"}
	} else {
		doneLedgerJob(t, st, store.EntityGuestLedger, "C1/1", store.StepPosting, "901")
	}
	if c.left {
		f.status["901"] = "CheckedOut"
	}
	f.postings["901"] = []ohip.Posting{{Window: 1, Reference: "MIG-GL C1/11", Amount: 99}}
	if c.cloud != nil {
		f.postings["901"] = append(f.postings["901"], ohip.Posting{Window: 1, Reference: "MIG-GL C1/1", Amount: *c.cloud})
	}
	var cloud GuestCloud = f
	if c.readErr {
		cloud = refusedGuest{f}
	}
	rows, err := CheckGuestLedger(context.Background(), guestRows(t, "CONFIRMATION_NO,CURRENCY,GUEST_BALANCE,FOLIO_VIEW,ROOM", `C1,BTN,`+c.v5+`,1,0101`), guestInput(st), cloud)
	if err != nil {
		t.Fatal(err)
	}
	return st, cloud, f, rows
}

func (c postedCase) ar(t *testing.T) (*store.Store, ARCloud, *fakeAR, []ARRow) {
	t.Helper()
	st := openStore(t)
	inv, key := "100", "100"
	if c.credit {
		inv, key = "", "NOINV-20260812-2.50CR"
	}
	f := &fakeAR{accounts: map[string][]ohip.ARAccount{}, postings: map[string][]ohip.ARPosting{"7": {{Reference: "MIG-AR 1000", Amount: 99}}}}
	if c.noJob {
		f.accounts["CO1"] = []ohip.ARAccount{arAcc("7", "CO1")}
	} else {
		doneLedgerJob(t, st, store.EntityARLedger, "CO1/"+key, store.StepPosting, "7")
	}
	if c.cloud != nil {
		f.postings["7"] = append(f.postings["7"], ohip.ARPosting{Reference: "MIG-AR " + key, Amount: *c.cloud})
	}
	var cloud ARCloud = f
	if c.readErr {
		cloud = refusedAR{f}
	}
	rows, err := CheckARLedger(context.Background(), arRows(t, `X,CO1,N,2026-08-12,`+inv+`,500,20,SGD,`+c.v5), arInput(st), cloud)
	if err != nil {
		t.Fatal(err)
	}
	return st, cloud, f, rows
}

// TestPostedDepositAmountChanged: a deposit an earlier run posted is read on the job's
// reservation: the same amount is Done, any other one an error that names both.
func TestPostedDepositAmountChanged(t *testing.T) {
	for _, c := range postedDeposits {
		t.Run(c.name, func(t *testing.T) {
			_, _, _, rows := c.deposit(t)
			c.check(t, rows[0].Result)
		})
	}
}

// TestPostedGuestAmountChanged: the same for a folio window, found by its MIG-GL reference, also
// when the guest is no longer in house; amounts are compared without OPERA's sign.
func TestPostedGuestAmountChanged(t *testing.T) {
	for _, c := range postedGuests {
		t.Run(c.name, func(t *testing.T) {
			_, _, _, rows := c.guest(t)
			c.check(t, rows[0].Result)
		})
	}
}

// TestPostedARAmountChanged: the same for an AR invoice, found by its MIG-AR reference on the
// job's account, with its sign.
func TestPostedARAmountChanged(t *testing.T) {
	for _, c := range postedAR {
		t.Run(c.name, func(t *testing.T) {
			_, _, _, rows := c.ar(t)
			c.check(t, rows[0].Result)
		})
	}
}

// TestPostedLineNeverReady: whatever OPERA Cloud holds, a posted line is never Ready, a post
// sends nothing for it, and an open job is not closed while the amounts differ.
func TestPostedLineNeverReady(t *testing.T) {
	ctx := context.Background()
	never := func(t *testing.T, c postedCase, st *store.Store, entity, key, step string, r Result, sum Summary, posts []string) {
		t.Helper()
		if r.Status == Ready || r.Status == Changed || sum.Changed != 0 || sum.Failed != 0 || len(posts) != 0 {
			t.Errorf("line %+v summary %+v posts %v", r, sum, posts)
		}
		if j, ok, err := st.Get(ctx, entity, key, step); err != nil || (ok == c.noJob) || (ok && j.Status != store.Done) {
			t.Errorf("job %+v %v %v", j, ok, err)
		}
	}
	for _, c := range postedDeposits {
		t.Run("deposit "+c.name, func(t *testing.T) {
			st, cloud, f, rows := c.deposit(t)
			sum, err := PostDeposits(ctx, cloud, st, "H", 7, 1, "new.csv", "h1", rows)
			if err != nil {
				t.Fatal(err)
			}
			never(t, c, st, store.EntityDeposit, "1", store.StepDeposit, rows[0].Result, sum, f.posts)
		})
	}
	for _, c := range postedGuests {
		t.Run("guest "+c.name, func(t *testing.T) {
			st, cloud, f, rows := c.guest(t)
			sum, err := PostGuestLedger(ctx, cloud, st, "H", guestInput(st).PostingSetup, 1, "new.csv", "h1", rows)
			if err != nil {
				t.Fatal(err)
			}
			never(t, c, st, store.EntityGuestLedger, "C1/1", store.StepPosting, rows[0].Result, sum, f.posts)
		})
	}
	for _, c := range postedAR {
		t.Run("AR "+c.name, func(t *testing.T) {
			st, cloud, f, rows := c.ar(t)
			sum, err := PostARLedger(ctx, cloud, st, "H", 24, 1, "new.csv", "h1", rows)
			if err != nil {
				t.Fatal(err)
			}
			never(t, c, st, store.EntityARLedger, rows[0].Key, store.StepPosting, rows[0].Result, sum, f.posts)
		})
	}
}

// TestPostedReadsOnce: the posted lines of one reservation or AR account share one read, apart
// from the read of its new lines, and a new line beside a posted one is still Ready.
func TestPostedReadsOnce(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	for _, inv := range []string{"100", "101"} {
		doneLedgerJob(t, st, store.EntityARLedger, "CO1/"+inv, store.StepPosting, "1")
	}
	ar := newRecAR("CO1")
	ar.postings["1"] = []ohip.ARPosting{{Reference: "MIG-AR 100", Amount: 10}, {Reference: "MIG-AR 101", Amount: 5}}
	arGot, err := CheckARLedger(ctx, arRows(t, `X,CO1,N,2026-08-12,100,500,20,SGD,10`, `X,CO1,N,2026-08-12,101,501,20,SGD,6`,
		`X,CO1,N,2026-08-12,102,502,20,SGD,7`), arInput(st), ar)
	if err != nil {
		t.Fatal(err)
	}
	if arGot[0].Status != Done || arGot[1].Status != Error || arGot[2].Status != Ready {
		t.Errorf("AR %s / %s / %s", arGot[0].Status, arGot[1].Status, arGot[2].Status)
	}
	if a, p := ar.rec.count("R getAccounts"), ar.rec.count("R ARPostings"); a != 1 || p != 2 {
		t.Errorf("AR: %d account lookups, %d posting reads, want 1 and 2 (posted lines, new line)", a, p)
	}

	for _, win := range []string{"1", "2"} {
		doneLedgerJob(t, st, store.EntityGuestLedger, "C1/"+win, store.StepPosting, "901")
	}
	gl := &recGuest{fakeGuest: &fakeGuest{status: map[string]string{"901": "CheckedOut"}, postings: map[string][]ohip.Posting{
		"901": {{Reference: "MIG-GL C1/1", Amount: 10}, {Reference: "MIG-GL C1/2", Amount: -3}}}}}
	glGot, err := CheckGuestLedger(ctx, guestRows(t, "CONFIRMATION_NO,CURRENCY,GUEST_BALANCE,FOLIO_VIEW,ROOM", `C1,SGD,10,1,0101`, `C1,SGD,-3,2,0101`), guestInput(st), gl)
	if err != nil {
		t.Fatal(err)
	}
	if glGot[0].Status != Done || glGot[1].Status != Done || gl.rec.count("R ") != 1 {
		t.Errorf("guest %+v / %+v, calls %v", glGot[0].Result, glGot[1].Result, gl.rec.log)
	}
}

// TestLostAnswerOtherAmount: a job left open by a lost answer is not closed while OPERA Cloud
// has another amount than V5; once the amounts agree the next run closes it.
func TestLostAnswerOtherAmount(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	if _, err := startJob(ctx, st, store.EntityARLedger, "CO1/100", store.StepPosting, "a.csv", "h0"); err != nil {
		t.Fatal(err)
	}
	cloud := &fakeAR{accounts: map[string][]ohip.ARAccount{"CO1": {arAcc("1", "CO1")}}, postings: map[string][]ohip.ARPosting{"1": {{Reference: "MIG-AR 100", Amount: 10}}}}
	for _, c := range []struct {
		open, status string
		job          store.Status
	}{{"12", Error, store.Inflight}, {"10", Done, store.Done}} {
		rows, err := CheckARLedger(ctx, arRows(t, `X,CO1,N,2026-08-12,100,500,20,SGD,`+c.open), arInput(st), cloud)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := PostARLedger(ctx, cloud, st, "H", 24, 1, "a.csv", "h1", rows); err != nil {
			t.Fatal(err)
		}
		if j, _, _ := st.Get(ctx, store.EntityARLedger, "CO1/100", store.StepPosting); rows[0].Status != c.status || j.Status != c.job || len(cloud.posts) != 0 {
			t.Errorf("open %s: %+v job %s posts %v", c.open, rows[0].Result, j.Status, cloud.posts)
		}
	}
}
