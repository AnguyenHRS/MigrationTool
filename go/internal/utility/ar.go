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
}

// arAccount is one looked-up account, shared by the lines of one account number.
type arAccount struct {
	account ohip.ARAccount
	problem string
	waiting string
	ignored string           // not migrated (ListedOnly)
	refs    map[string]int64 // references of the account's invoices and their amounts in cents, read once (nil = not read yet)
}

// hasARPosting tells whether an AR account has an invoice with this reference (as sent).
func hasARPosting(ps []ohip.ARPosting, ref string) bool {
	for _, p := range ps {
		if p.Reference == ref {
			return true
		}
	}
	return false
}

// CheckARLedger decides each line (docs/utilities-design.md §6, decisions.md 2026-10-26): bad
// date, folio number or open balance, empty currency or account/invoice number and an invoice
// twice are errors; an open balance of 0 is Ignore; a line posted by an earlier run is Done. The
// account is looked up by number (getAccounts): none = Waiting (AR accounts come with the profile
// migration), several or one without a profile = error; an old balance with the line's MIG-AR
// reference already on it = Done. A line that would be posted is an error while the settings
// lack the cashier.
func CheckARLedger(ctx context.Context, rows []csvin.Row, in ARInput, cloud ARCloud) ([]ARRow, error) {
	if err := oneResort(rows); err != nil {
		return nil, err
	}
	if in.Log == nil {
		in.Log = func(string, ...any) {}
	}
	seen := map[string]int{}
	accounts := map[string]*arAccount{}
	out := make([]ARRow, 0, len(rows))
	for _, row := range rows {
		r := ARRow{Result: Result{Line: row.Line, Status: Ready}}
		if checkARLine(&r, row, in, seen) {
			no := row.Get("ACCOUNT_NO")
			a, ok := accounts[no]
			if !ok {
				var err error
				if a, err = lookupAR(ctx, no, cloud, in.Store, in.ListedOnly); err != nil {
					return nil, err
				}
				accounts[no] = a
				in.Log("AR ledger: %d accounts read", len(accounts))
			}
			if err := applyAR(ctx, &r, a, in, cloud); err != nil {
				return nil, err
			}
		}
		out = append(out, r)
	}
	return out, nil
}

// checkARLine runs the offline rules; true when the line still needs the cloud.
func checkARLine(r *ARRow, row csvin.Row, in ARInput, seen map[string]int) bool {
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
		return false
	}
	if inv == "" {
		inv = noInvoiceKey(no, date, cents, seen)
		r.Key = no + "/" + inv
	}
	if line, dup := seen[r.Key]; dup {
		errorf(&r.Result, inv, "account %s invoice %s is also on line %d", no, inv, line)
		return false
	}
	seen[r.Key] = r.Line
	r.Reference = arRef + inv
	r.Target = fmt.Sprintf("%s %s on %s (invoice %s, %s)", strconv.FormatFloat(r.amount(), 'f', 2, 64), r.Currency, no, inv, date)
	if r.Cents == 0 {
		r.Status, r.Severity, r.Problem = Ignore, "warning", "open balance 0: nothing to post"
		return false
	}
	if j, ok := earlierDone(context.Background(), in.Store, store.EntityARLedger, r.Key, store.StepPosting); ok {
		r.Status, r.Problem = Done, "posted by an earlier run"
		r.Account.ID = j.DstID
		return in.Verify
	}
	return true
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

func applyAR(ctx context.Context, r *ARRow, a *arAccount, in ARInput, cloud ARCloud) error {
	r.Account = a.account
	switch {
	case a.problem != "":
		errorf(&r.Result, "", "%s", a.problem)
		return nil
	case a.waiting != "":
		r.Status, r.Severity, r.Problem = Waiting, transform.SeverityPending, a.waiting
		return nil
	case a.ignored != "":
		r.Status, r.Severity, r.Problem = Ignore, "warning", a.ignored
		return nil
	}
	if a.refs == nil {
		ps, err := cloud.ARPostings(ctx, a.account.ID)
		if err != nil {
			return err
		}
		a.refs = map[string]int64{}
		for _, p := range ps {
			a.refs[p.Reference] += int64(math.Round(p.Amount * 100))
		}
	}
	if c, ok := a.refs[r.Reference]; ok {
		r.Status, r.Problem = Done, "OPERA Cloud already has "+r.Reference
		r.CloudCents = &c
		return nil
	}
	if in.Verify {
		r.Status, r.Problem = Ready, "" // a job may say posted, but OPERA Cloud does not have it
		return nil
	}
	in.check(&r.Result, false, false)
	return nil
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

// PostARLedger posts the Ready lines, one old balance each, and reads each one back by reference.
// Each line has a job (store.EntityARLedger), committed inflight before its call leaves; a refused
// call fails the line; a lost answer leaves the job inflight and the next check reads OPERA Cloud
// first (the reference found there closes it), never a blind second POST.
func PostARLedger(ctx context.Context, cloud ARCloud, st *store.Store, hotelID string, cashierID int, file, hash string, rows []ARRow) (Summary, error) {
	sum := ARSummary(rows, false)
	for i := range rows {
		r := &rows[i]
		if r.Status == Done && r.Account.ID != "" {
			if err := closeJob(ctx, st, store.EntityARLedger, r.Key, store.StepPosting, r.Account.ID); err != nil {
				return sum, err
			}
		}
		if r.Status != Ready {
			continue
		}
		j, err := st.Enqueue(ctx, store.EntityARLedger, r.Key, store.StepPosting, file, hash)
		if err == nil {
			j, err = st.Begin(ctx, j)
		}
		if err != nil {
			return sum, err
		}
		body, err := ARBody(*r, hotelID, cashierID)
		if err == nil {
			err = cloud.PostOldBalance(store.WithJob(ctx, store.EntityARLedger, r.Key, store.StepPosting), body)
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
		back, err := cloud.ARPostings(ctx, r.Account.ID)
		if err != nil {
			return sum, fmt.Errorf("read back %s: %w", r.Key, err) // job stays inflight
		}
		if !hasARPosting(back, r.Reference) {
			cause := "read back: no old balance " + r.Reference + " on AR account " + r.Account.ID
			if _, err := st.Fail(ctx, j, cause); err != nil {
				return sum, err
			}
			r.Status, r.Severity, r.Problem = Failed, "error", cause
			sum.Failed++
			continue
		}
		if _, err := st.Done(ctx, j, r.Account.ID); err != nil {
			return sum, err
		}
		r.Status = Changed
		sum.Changed++
	}
	return sum, nil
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
