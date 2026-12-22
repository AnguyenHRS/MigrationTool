package utility

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// KindAR is the AR-ledger utility (phase 16e).
const KindAR = "ar-ledger"

// ARColumns are the columns of the V5 AR-ledger export the utility needs. ACCOUNT_NAME and AMOUNT
// are not needed: the name sent is OPERA Cloud's, and only the open balance is posted. RESORT is
// optional (phase 45b): the hotel's query filters on its resort; when present, one hotel per file.
var ARColumns = []string{"ACCOUNT_NO", "TRX_DATE", "INVOICE_NO", "FOLIO_NO", "CURRENCY", "OPEN"}

// arRef is the prefix of the reference that finds an AR old balance again.
const arRef = "MIG-AR "

// ARRow is a checked line of the export: one open invoice and what OPERA Cloud gets.
type ARRow struct {
	Result
	Account   ohip.ARAccount
	Date      string
	FolioNo   int64 // FOLIO_NO; 0 when empty (an unapplied payment has none)
	Cents     int64 // OPEN in cents
	Currency  string
	Reference string // MIG-AR <invoice number>
	// CloudCents is the amount of the line's MIG-AR old balance in OPERA Cloud (nil: none read).
	CloudCents *int64
}

func (r ARRow) amount() float64 { return float64(r.Cents) / 100 }

// ARCloud is what the AR ledger needs from OPERA Cloud (*ohip.Client).
type ARCloud interface {
	FindARAccounts(ctx context.Context, accountNo string) ([]ohip.ARAccount, error)
	ARPostings(ctx context.Context, accountID string) ([]ohip.ARPosting, error)
	PostOldBalance(ctx context.Context, body []byte) error
}

// ARInput is what the AR-ledger check needs besides the cloud calls.
type ARInput struct {
	PostingSetup // the cashier every old balance goes under
	HotelID      string
	Store        *store.Store
	Log          func(format string, a ...any)
	// Verify is the comparison with a V5 report (phase 16f): lines posted by an earlier run are
	// read in OPERA Cloud too, and the posting settings are not checked (nothing is posted).
	Verify bool
	// ListedOnly: the profile post creates no AR accounts (setting arAccounts off); the hotel's
	// list creates the ones it migrates (Update OPERA Cloud, Create AR accounts, phase 22d). An
	// account neither in OPERA Cloud nor created from the list is then not migrated: Ignore.
	ListedOnly bool
	Workers    int // accounts read at once (settings workers; < 1 = one)
}

// arAccount is one looked-up account, shared by the lines of one account number.
type arAccount struct {
	account ohip.ARAccount
	problem string
	waiting string
	ignored string           // not migrated (ListedOnly)
	refs    map[string]int64 // references of the account's invoices and their amounts in cents, read once (nil = not read yet)
}

// CheckARLedger decides each line (docs/utilities-design.md §6, decisions.md 2026-10-26): bad
// date, folio number or open balance, empty currency or account/invoice number and an invoice
// twice are errors; an open balance of 0 is Ignore. A line posted by an earlier run is compared
// with its MIG-AR old balance (phase 62a, also when its open balance is 0 now): the same amount =
// Done, another or no old balance = error, never Ready. For the others the account is looked up
// by number (getAccounts): none = Waiting (AR accounts come with the profile migration), several
// or one without a profile = error; an old balance with the line's MIG-AR reference already on it
// = Done, or an error when its amount differs. A line that would be posted is an error while the
// settings lack the cashier. Each account is read once for its new lines (its old balances: the
// duplicate guard) and once for its posted ones, the accounts with in.Workers at once; an account
// that cannot be read makes its lines errors and the others go on (phase 55b).
func CheckARLedger(ctx context.Context, rows []csvin.Row, in ARInput, cloud ARCloud) ([]ARRow, error) {
	if err := oneResort(rows); err != nil {
		return nil, err
	}
	if in.Log == nil {
		in.Log = func(string, ...any) {}
	}
	seen := map[string]int{}
	out := make([]ARRow, len(rows))
	todo := make([]next, len(rows))
	var need []int
	for i, row := range rows {
		out[i] = ARRow{Result: Result{Line: row.Line, Status: Ready}}
		if todo[i] = checkARLine(&out[i], row, in, seen); todo[i] != settled {
			need = append(need, i)
		}
	}
	groups := groupBy(need, func(i int) string {
		if todo[i] == compareAmount {
			return "posted:" + out[i].Account.ID
		}
		return "no:" + rows[i].Get("ACCOUNT_NO")
	})
	var read counter
	forEach(ctx, in.Workers, len(groups), func(g int) {
		lines := groups[g]
		if todo[lines[0]] == compareAmount {
			checkPostedAR(ctx, out, lines, cloud)
		} else {
			a, err := lookupAR(ctx, rows[lines[0]].Get("ACCOUNT_NO"), cloud, in.Store, in.ListedOnly)
			if err == nil {
				err = readARPostings(ctx, a, cloud)
			}
			for _, i := range lines {
				if err != nil {
					readError(&out[i].Result, err)
					continue
				}
				applyAR(&out[i], a, in)
			}
		}
		read.add(func(n int) { in.Log("AR ledger: %d accounts read", n) })
	})
	if err := ctx.Err(); err != nil {
		return nil, err // lines left unread must not be posted
	}
	return out, nil
}

// checkARLine runs the offline rules and tells what the line still needs.
func checkARLine(r *ARRow, row csvin.Row, in ARInput, seen map[string]int) next {
	no, inv := row.Get("ACCOUNT_NO"), row.Get("INVOICE_NO")
	r.Key = no + "/" + inv
	date, errD := parseARDate(row.Get("TRX_DATE"))
	// An empty FOLIO_NO is sent as 0: OPERA refuses an old balance without folioNo
	// (OPERAWS-FOF01127 "Folio Number cannot be empty") and takes 0 (HRSSG-UAT 2026-11-27).
	var folio int64
	var errF error
	if f := row.Get("FOLIO_NO"); f != "" {
		folio, errF = strconv.ParseInt(f, 10, 64)
	}
	open := row.Get("OPEN")
	cents, errO := parseSignedCents(open)
	r.Date, r.FolioNo, r.Cents, r.Currency = date, folio, cents, strings.ToUpper(row.Get("CURRENCY"))
	switch {
	case no == "":
		errorf(&r.Result, "", "ACCOUNT_NO is empty")
	case errD != nil:
		errorf(&r.Result, row.Get("TRX_DATE"), "TRX_DATE: %v", errD)
	case errF != nil:
		errorf(&r.Result, row.Get("FOLIO_NO"), "FOLIO_NO %q is not a number", row.Get("FOLIO_NO"))
	case errO != nil:
		errorf(&r.Result, "", "OPEN: %v", errO)
	case r.Currency == "":
		errorf(&r.Result, "", "CURRENCY is empty")
	}
	if r.Status == Error {
		return settled
	}
	if inv == "" {
		inv = noInvoiceKey(no, date, cents, seen)
		r.Key = no + "/" + inv
	}
	if line, dup := seen[r.Key]; dup {
		errorf(&r.Result, inv, "account %s invoice %s is also on line %d", no, inv, line)
		return settled
	}
	seen[r.Key] = r.Line
	r.Reference = arRef + inv
	r.Target = fmt.Sprintf("%s %s on %s (invoice %s, %s)", strconv.FormatFloat(r.amount(), 'f', 2, 64), r.Currency, no, inv, date)
	j, posted := earlierDone(context.Background(), in.Store, store.EntityARLedger, r.Key, store.StepPosting)
	need := afterEarlier(&r.Result, posted, in.Verify, r.Cents, "open balance 0: nothing to post")
	if posted && need != settled {
		r.Account.ID = j.DstID
	}
	return need
}

// checkPostedAR compares the lines an earlier run posted on one AR account with its MIG-AR old
// balances, signs included (comparePosted).
func checkPostedAR(ctx context.Context, out []ARRow, lines []int, cloud ARCloud) {
	a := &arAccount{account: out[lines[0]].Account}
	err := readARPostings(ctx, a, cloud)
	for _, i := range lines {
		r := &out[i]
		if err != nil {
			readError(&r.Result, err)
			continue
		}
		if c, ok := a.refs[r.Reference]; ok {
			r.CloudCents = &c
		}
		comparePosted(&r.Result, postedEarlier, r.Reference, r.Cents, r.CloudCents)
	}
}

// noInvoiceKey is the invoice number of a line without one: an unapplied payment (V5 prints
// "*Bank Transfers" with no invoice number; the export query keeps INVOICE_NO null). It is built
// from the line itself, "NOINV-<yyyymmdd>-<amount>" with CR for a credit, so a later export of the
// same line gets the same key (the job and the MIG-AR reference find it again) whatever the line
// order; another line of the account with the same date and amount gets "-2", "-3".
func noInvoiceKey(account, date string, cents int64, seen map[string]int) string {
	amount := strconv.FormatFloat(math.Abs(float64(cents))/100, 'f', 2, 64)
	if cents < 0 {
		amount += "CR"
	}
	base := "NOINV-" + strings.ReplaceAll(date, "-", "") + "-" + amount
	key := base
	for n := 2; ; n++ {
		if _, used := seen[account+"/"+key]; !used {
			return key
		}
		key = fmt.Sprintf("%s-%d", base, n)
	}
}

// lookupAR finds the AR account of a V5 account number: the one resolved by hand when the job
// store holds one (phase 23c: it may carry another number in OPERA Cloud), else by the number.
func lookupAR(ctx context.Context, no string, cloud ARCloud, st *store.Store, listedOnly bool) (*arAccount, error) {
	cloudNo, resolved := no, false
	if st != nil {
		if n, _, ok, err := st.ResolvedAR(ctx, no); err != nil {
			return nil, err
		} else if ok {
			cloudNo, resolved = n, true
		}
	}
	accs, err := cloud.FindARAccounts(ctx, cloudNo)
	if err != nil {
		return nil, err
	}
	a := &arAccount{}
	switch {
	case len(accs) == 0 && listedOnly && !resolved:
		a.ignored = "AR account " + no + " not migrated: not in OPERA Cloud and not created from the AR account list (arAccounts off)"
	case len(accs) == 0:
		a.waiting = "AR account " + no + " not in OPERA Cloud yet (it comes with its profile): posted on a later run"
	case len(accs) > 1:
		a.problem = fmt.Sprintf("account number %s is on %d AR accounts in OPERA Cloud", no, len(accs))
	case accs[0].ProfileID == "":
		a.problem = "AR account " + no + " has no profile in OPERA Cloud"
	default:
		a.account = accs[0]
	}
	return a, nil
}

// readARPostings reads the old balances of a usable account once: the references of its
// invoices and their amounts.
func readARPostings(ctx context.Context, a *arAccount, cloud ARCloud) error {
	if a.problem != "" || a.waiting != "" || a.ignored != "" {
		return nil
	}
	ps, err := cloud.ARPostings(ctx, a.account.ID)
	if err != nil {
		return err
	}
	a.refs = map[string]int64{}
	for _, p := range ps {
		a.refs[p.Reference] += int64(math.Round(p.Amount * 100))
	}
	return nil
}

// applyAR gives a line the outcome of its account.
func applyAR(r *ARRow, a *arAccount, in ARInput) {
	r.Account = a.account
	switch {
	case a.problem != "":
		errorf(&r.Result, "", "%s", a.problem)
		return
	case a.waiting != "":
		r.Status, r.Severity, r.Problem = Waiting, transform.SeverityPending, a.waiting
		return
	case a.ignored != "":
		r.Status, r.Severity, r.Problem = Ignore, "warning", a.ignored
		return
	}
	if c, ok := a.refs[r.Reference]; ok {
		r.Status, r.Problem = Done, "OPERA Cloud already has "+r.Reference
		r.CloudCents = &c
		if !in.Verify { // the comparison with the report decides a difference itself
			comparePosted(&r.Result, "already posted ("+r.Reference+")", r.Reference, r.Cents, &c)
		}
		return
	}
	if in.Verify {
		r.Status, r.Problem = Ready, "" // a job may say posted, but OPERA Cloud does not have it
		return
	}
	in.check(&r.Result, false, false)
}

// ARResults are the plain results of the lines, for printing; the cloud AR account goes in the
// "reservation" column.
func ARResults(rows []ARRow) []Result {
	out := make([]Result, len(rows))
	for i, r := range rows {
		out[i] = r.Result
		out[i].Reservation = r.Account.ID
	}
	return out
}

// ARSummary counts the outcomes; with planned the Ready lines count as changed (a dry run).
func ARSummary(rows []ARRow, planned bool) Summary {
	s := countWaiting(ARResults(rows))
	if planned {
		for _, r := range rows {
			if r.Status == Ready {
				s.Changed++
			}
		}
	}
	return s
}

// ARBody is the postAROldBalances body of a Ready line.
func ARBody(r ARRow, hotelID string, cashierID int) ([]byte, error) {
	return ohip.OldBalanceBody(ohip.OldBalance{HotelID: hotelID, Account: r.Account, Reference: r.Reference, Date: r.Date,
		FolioNo: r.FolioNo, Amount: math.Round(r.amount()*100) / 100, Currency: r.Currency, CashierID: cashierID})
}

// PostARLedger posts the Ready lines, one old balance each, without reading them back (phase
// 55b: the check's read of the account is the duplicate guard). The lines of one account go one
// after another, the accounts with workers at once. Each line has a job (store.EntityARLedger),
// committed inflight before its call leaves; OHIP's 2xx = Changed; a refused call fails the line
// and the next line goes on; a lost answer leaves the job inflight and the next check reads
// OPERA Cloud first (the reference found there closes it), never a blind second POST. A locked
// answer is sent again after 5 s and 20 s.
func PostARLedger(ctx context.Context, cloud ARCloud, st *store.Store, hotelID string, cashierID, workers int, file, hash string, rows []ARRow) (Summary, error) {
	var ready []int
	for i := range rows {
		r := &rows[i]
		if r.Status == Done && r.Account.ID != "" {
			if err := closeJob(ctx, st, store.EntityARLedger, r.Key, store.StepPosting, r.Account.ID); err != nil {
				return ARSummary(rows, false), err
			}
		}
		if r.Status == Ready {
			ready = append(ready, i)
		}
	}
	groups := groupBy(ready, func(i int) string { return rows[i].Account.ID })
	err := runGroups(ctx, workers, groups, func(i int) error {
		r := &rows[i]
		j, err := startJob(ctx, st, store.EntityARLedger, r.Key, store.StepPosting, file, hash)
		if err != nil {
			return err
		}
		body, err := ARBody(*r, hotelID, cashierID)
		if err == nil {
			jctx := store.WithJob(ctx, store.EntityARLedger, r.Key, store.StepPosting)
			err = send(ctx, func() error { return cloud.PostOldBalance(jctx, body) })
		}
		if err != nil {
			return failLine(ctx, st, j, &r.Result, err)
		}
		if _, err := st.Done(ctx, j, r.Account.ID); err != nil {
			return err
		}
		r.Status = Changed
		return nil
	})
	sum := ARSummary(rows, false)
	countPosted(&sum, ARResults(rows))
	return sum, err
}

// parseARDate reads TRX_DATE as parseDate does, and also as M/D/YYYY (7/22/2026): the AR export
// saved again from Excel writes its dates so (user, 2026-11-08). The year has four digits, so the
// form never mixes with DD-MON-YY.
func parseARDate(s string) (string, error) {
	if d, err := parseDate(s); err == nil {
		return d, nil
	}
	if t, err := time.Parse("1/2/2006", strings.TrimSpace(s)); err == nil {
		return t.Format(time.DateOnly), nil
	}
	return "", fmt.Errorf("%q is not a date (YYYY-MM-DD, DD-MON-YY or M/D/YYYY)", strings.TrimSpace(s))
}
