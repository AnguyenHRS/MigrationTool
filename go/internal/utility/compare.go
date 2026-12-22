package utility

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"oxi2ohip/internal/v5report"
)

// Outcomes of a comparison with a V5 report (phase 16f). Error is the check's own Error.
const (
	Match        = "Match"               // the report, the CSV and OPERA Cloud agree
	CSVDiffers   = "CSV differs"         // the export has another amount than the report
	MissingInCSV = "Missing in CSV"      // on the report, not in the export
	OnlyInCSV    = "Only in CSV"         // in the export, not on the report
	NotInCloud   = "Not in OPERA Cloud"  // not posted yet (Ready) or its record is not migrated (Waiting)
	CloudDiffers = "Cloud differs"       // OPERA Cloud holds another amount
	OnlyInCloud  = "Only in OPERA Cloud" // posted by an earlier run, V5 no longer has it (phase 62b)
	Ignored      = "Ignored"             // the utility leaves the line out on purpose (warning says why)
)

// CompareRow is one report line (or a CSV line, or money an earlier run posted, that is not on the
// report) and what the export and OPERA Cloud hold for it. Amounts are signed as the report prints them. Fields are in sorted key order.
type CompareRow struct {
	Account string `json:"account,omitempty"` // AR account number
	Cloud   string `json:"cloud,omitempty"`
	CloudID string `json:"cloudId,omitempty"` // the cloud reservation or AR account
	CSV     string `json:"csv,omitempty"`
	Date    string `json:"date,omitempty"` // AR post date as printed (a line without an invoice number)
	Key     string `json:"key"`            // invoice or confirmation number
	Lines   []int  `json:"lines,omitempty"`
	Page    int    `json:"page,omitempty"`
	Problem string `json:"problem,omitempty"`
	Report  string `json:"report,omitempty"`
	Status  string `json:"status"`
}

// CompareTotal is the sum of one AR account, or of the whole report (Account ""): as printed,
// as read from the report lines, in the export and in OPERA Cloud. For room status and OO/OS it
// is the number of rooms with one status (Label). Fields are in sorted key order.
type CompareTotal struct {
	Account string `json:"account,omitempty"`
	Cloud   string `json:"cloud"`
	CSV     string `json:"csv"`
	Label   string `json:"label,omitempty"` // room kinds: the status counted (CL, DI, IP, PU, OO, OS)
	Printed string `json:"printed,omitempty"`
	Report  string `json:"report"`
}

// Comparison is the outcome of comparing an export and OPERA Cloud with a V5 report.
type Comparison struct {
	Currencies []string       `json:"currencies,omitempty"` // of the export (the reports print none)
	Rows       []CompareRow   `json:"rows"`
	Summary    map[string]int `json:"summary"` // rows per outcome
	Totals     []CompareTotal `json:"totals"`
}

// HasDifferences tells whether a row is anything but a match or a line left out on purpose.
func (c Comparison) HasDifferences() bool {
	for _, r := range c.Rows {
		if r.Status != Match && r.Status != Ignored {
			return true
		}
	}
	return false
}

// Fingerprint names the differences of a comparison, whatever the order of its rows: the SHA-256 of
// the rows that do not match (account, key, status, the three amounts). Verify keeps it with an
// acceptance (phase 62c), so a new comparison with the same differences does not ask again and any
// other difference does.
func Fingerprint(rows []CompareRow) string {
	var lines []string
	for _, r := range rows {
		if r.Status != Match {
			lines = append(lines, strings.Join([]string{r.Account, r.Key, r.Status, r.Report, r.CSV, r.Cloud}, "\x00"))
		}
	}
	sort.Strings(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:])
}

// unit is what the export and the check say about one report key: one AR invoice, one deposit,
// or all folio windows of one guest reservation. Amounts are in the export's sign. A unit made
// of leftovers only is not in the export: its cents are what OPERA Cloud holds.
type unit struct {
	account, key, date string // date ISO (AR)
	cents              int64
	cloud              *int64
	cloudID            string
	status, problem    string
	lines              []int
	currency           string
	used               bool
	left               []Leftover // lines of it an earlier run posted that V5 no longer has
}

// rank orders the check outcomes when the lines of one unit differ: the worst one speaks.
var rank = map[string]int{Ignore: 1, Done: 2, Ready: 3, Waiting: 4, Error: 5}

func (u *unit) merge(r Result, cents int64, cloud *int64) {
	u.cents += cents
	u.lines = append(u.lines, r.Line)
	if cloud != nil {
		c := *cloud
		if u.cloud != nil {
			c += *u.cloud
		}
		u.cloud = &c
	}
	if u.status == "" || rank[r.Status] > rank[u.status] {
		u.status, u.problem = r.Status, r.Problem
	}
}

// addLeft adds a line an earlier run posted that V5 no longer has: what OPERA Cloud holds of it
// counts, as the report's amount stands for all of the unit.
func (u *unit) addLeft(l Leftover) {
	u.left = append(u.left, l)
	if u.cloudID == "" {
		u.cloudID = l.CloudID
	}
	if l.Err != nil {
		return
	}
	c := l.Cents
	if u.cloud != nil {
		c += *u.cloud
	}
	u.cloud = &c
}

// unread tells whether OPERA Cloud could not be read for one of the leftovers.
func (u *unit) unread() bool {
	for _, l := range u.left {
		if l.Err != nil {
			return true
		}
	}
	return false
}

// leftOnly is the outcome of a unit V5 has nothing of any more: money in OPERA Cloud is a
// difference; postings that cancel each other out are not, the balance is 0 on both sides.
func (u *unit) leftOnly() string {
	switch {
	case u.unread():
		return Error
	case u.cloud != nil && *u.cloud != 0:
		return OnlyInCloud
	}
	return Match
}

// explain adds the leftovers to the problem of a row, so none of them is counted without a word.
func (u *unit) explain(row *CompareRow) {
	var texts []string
	if row.Problem != "" {
		texts = append(texts, row.Problem)
	}
	for _, l := range u.left {
		what := "posted by an earlier run"
		if l.Window != "" {
			what = "window " + l.Window + " " + what
			if l.Err == nil {
				what = fmt.Sprintf("window %s (%s) posted by an earlier run", l.Window, v5report.FormatCents(l.Cents))
			}
		}
		if l.NoKey {
			what = "RESV_NAME_ID " + l.Key + " (confirmation number not known) " + what
		}
		switch {
		case l.Line > 0:
			what += ", 0 in the V5 export now"
		case row.Status != MissingInCSV: // that row says so already
			what += ", no longer in the V5 export"
		}
		if l.Err != nil {
			what += fmt.Sprintf(", but OPERA Cloud could not be read: %v", l.Err)
		}
		texts = append(texts, what)
	}
	row.Problem = strings.Join(texts, "; ")
	if row.Status == OnlyInCloud {
		row.Problem += ": correct it in OPERA Cloud by hand"
	}
}

// CompareAR compares the AR-ledger export, as checked, with the AR Detailed Aging report: an
// invoice by account and invoice number; a line without an invoice number (an unapplied payment)
// by account and open balance, the post date breaking a tie. left are the invoices an earlier run
// posted that the export no longer has (LeftoverAR).
func CompareAR(rep *v5report.Report, rows []ARRow, left ...Leftover) (Comparison, error) {
	if err := kindIs(rep, v5report.KindAR); err != nil {
		return Comparison{}, err
	}
	var us []*unit
	for _, r := range rows {
		acc, inv, _ := strings.Cut(r.Key, "/")
		u := &unit{account: acc, key: inv, date: r.Date, cloudID: r.Account.ID, currency: r.Currency}
		u.merge(r.Result, r.Cents, r.CloudCents)
		us = append(us, u)
	}
	return compare(rep, us, left, 1), nil
}

// CompareDeposits compares the deposit-ledger export, as checked, with the Deposit Ledger report
// by confirmation number. The report prints the deposit paid as a credit (negative). left are the
// deposits an earlier run posted that the export no longer has (LeftoverDeposits).
func CompareDeposits(rep *v5report.Report, rows []DepositRow, left ...Leftover) (Comparison, error) {
	if err := kindIs(rep, v5report.KindDeposit); err != nil {
		return Comparison{}, err
	}
	var us []*unit
	for _, r := range rows {
		u := &unit{key: r.Confirmation, cloudID: r.Reservation, currency: r.Currency}
		u.merge(r.Result, r.Cents, r.CloudCents)
		us = append(us, u)
	}
	return compare(rep, us, left, -1), nil
}

// CompareGuest compares the guest-ledger export, as checked, with the Guest Ledger report by
// confirmation number: the report prints one balance per reservation, the export one per window.
// left are the windows an earlier run posted that the export no longer has (LeftoverGuest); they
// count in the reservation's amount in OPERA Cloud.
func CompareGuest(rep *v5report.Report, rows []GuestRow, left ...Leftover) (Comparison, error) {
	if err := kindIs(rep, v5report.KindGuest); err != nil {
		return Comparison{}, err
	}
	byConf := map[string]*unit{}
	var us []*unit
	for _, r := range rows {
		conf, _, _ := strings.Cut(r.Key, "/")
		u, ok := byConf[conf]
		if !ok {
			u = &unit{key: conf, currency: r.Currency}
			byConf[conf] = u
			us = append(us, u)
		}
		if u.cloudID == "" {
			u.cloudID = r.Reservation
		}
		u.merge(r.Result, r.Cents, r.CloudCents)
	}
	return compare(rep, us, left, 1), nil
}

func kindIs(rep *v5report.Report, kind string) error {
	if rep == nil || rep.Kind != kind {
		return fmt.Errorf("the report is not the %s report", kind)
	}
	return nil
}

// addLeftovers gives each leftover to the export's unit of its key, or to a unit of its own; it
// returns those units, in order and by key.
func addLeftovers(idx map[string]*unit, left []Leftover) ([]*unit, map[string]*unit) {
	var us []*unit
	own := map[string]*unit{}
	for _, l := range left {
		k := l.Account + "|" + l.Key
		u := idx[k]
		if u == nil {
			u = own[k]
		}
		if u == nil || l.NoKey {
			u = &unit{account: l.Account, key: l.Key, date: l.Date, status: Done}
			us = append(us, u)
			if !l.NoKey {
				own[k] = u
			}
		}
		u.addLeft(l)
	}
	for _, u := range us {
		if u.cloud != nil {
			u.cents = *u.cloud // a report line without an invoice number is found by amount
		}
		if u.unread() {
			u.status = Error
		}
	}
	return us, own
}

// compare matches the report lines with the units, then with the leftovers the export has no line
// of; sign turns the export's amounts into the report's.
func compare(rep *v5report.Report, us []*unit, left []Leftover, sign int64) Comparison {
	idx := map[string]*unit{}
	for _, u := range us {
		if k := u.account + "|" + u.key; u.key != "" && idx[k] == nil {
			idx[k] = u
		}
	}
	gone, goneIdx := addLeftovers(idx, left)
	// The same key printed twice (a reservation on two pages) is one line.
	type line struct {
		v5report.Entry
	}
	var lines []*line
	seen := map[string]*line{}
	for _, e := range rep.Entries {
		k := e.Account + "|" + e.Key
		if l, ok := seen[k]; ok && e.Key != "" {
			l.Cents += e.Cents
			continue
		}
		l := &line{e}
		lines = append(lines, l)
		if e.Key != "" {
			seen[k] = l
		}
	}
	c := Comparison{Summary: map[string]int{}}
	for _, l := range lines {
		u := idx[l.Account+"|"+l.Key]
		if l.Key == "" {
			u = byAmount(us, l.Entry, sign)
		}
		if u != nil && u.used {
			u = nil // a CSV line matches one report line only
		}
		if u != nil {
			c.Rows = append(c.Rows, compareLine(l.Entry, u, sign))
			continue
		}
		g := goneIdx[l.Account+"|"+l.Key]
		if l.Key == "" {
			g = byAmount(gone, l.Entry, sign)
		}
		c.Rows = append(c.Rows, notInCSV(l.Entry, g, sign))
	}
	for _, u := range us {
		if u.used || (u.cents == 0 && u.status != Error && len(u.left) == 0) {
			continue
		}
		row := CompareRow{Account: u.account, Key: u.key, Lines: u.lines, CloudID: u.cloudID, CSV: v5report.FormatCents(sign * u.cents),
			Status: OnlyInCSV, Problem: "in the export, not on the V5 report"}
		if u.cloud != nil {
			row.Cloud = v5report.FormatCents(sign * *u.cloud)
		}
		if u.cents == 0 && u.status != Error { // 0 in V5, posted by an earlier run
			row.Status, row.Problem = u.leftOnly(), ""
		}
		u.explain(&row)
		c.Rows = append(c.Rows, row)
	}
	for _, u := range gone {
		if u.used {
			continue
		}
		row := CompareRow{Account: u.account, Key: u.key, CloudID: u.cloudID, Status: u.leftOnly()}
		if u.cloud != nil {
			row.Cloud = v5report.FormatCents(sign * *u.cloud)
		}
		u.explain(&row)
		c.Rows = append(c.Rows, row)
	}
	for _, r := range c.Rows {
		c.Summary[r.Status]++
	}
	c.Totals = totals(rep, us, gone, sign)
	cur := map[string]bool{}
	for _, u := range us {
		if u.currency != "" && !cur[u.currency] {
			cur[u.currency] = true
			c.Currencies = append(c.Currencies, u.currency)
		}
	}
	sort.Strings(c.Currencies)
	return c
}

// reportRow starts the row of a report line.
func reportRow(e v5report.Entry) CompareRow {
	row := CompareRow{Account: e.Account, Key: e.Key, Page: e.Page, Report: v5report.FormatCents(e.Cents)}
	if e.Key == "" {
		row.Date = e.Date
	}
	return row
}

// notInCSV decides a report line the export does not have; u is what an earlier run posted of it
// (nil: nothing).
func notInCSV(e v5report.Entry, u *unit, sign int64) CompareRow {
	row := reportRow(e)
	switch {
	case e.Cents != 0:
		row.Status, row.Problem = MissingInCSV, "on the V5 report, not in the export"
	case u == nil:
		row.Status, row.Problem = Match, "balance 0: nothing to migrate"
	default:
		row.Status = u.leftOnly()
	}
	if u == nil {
		return row
	}
	u.used = true
	if row.Key == "" {
		row.Key = u.key
	}
	row.CloudID = u.cloudID
	if u.cloud != nil {
		row.Cloud = v5report.FormatCents(sign * *u.cloud)
	}
	u.explain(&row)
	return row
}

// compareLine decides one report line against its unit of the export.
func compareLine(e v5report.Entry, u *unit, sign int64) CompareRow {
	row := reportRow(e)
	u.used = true
	if row.Key == "" {
		row.Key = u.key
	}
	csv := sign * u.cents
	row.CSV, row.Lines, row.CloudID = v5report.FormatCents(csv), u.lines, u.cloudID
	if u.cloud != nil {
		row.Cloud = v5report.FormatCents(sign * *u.cloud)
	}
	switch {
	case u.status == Error:
		row.Status, row.Problem = Error, u.problem
	case csv != e.Cents:
		row.Status, row.Problem = CSVDiffers, fmt.Sprintf("the export has %s, the report %s", row.CSV, row.Report)
	case u.unread():
		row.Status = Error
	case u.status == Ignore && csv == 0:
		row.Status = u.leftOnly()
	case u.status == Ignore:
		row.Status, row.Problem = Ignored, u.problem
	case u.status == Ready:
		row.Status, row.Problem = NotInCloud, "not posted yet"
	case u.status == Waiting:
		row.Status, row.Problem = NotInCloud, u.problem
	case u.cloud != nil && sign**u.cloud != e.Cents:
		row.Status, row.Problem = CloudDiffers, fmt.Sprintf("OPERA Cloud has %s, the report %s", row.Cloud, row.Report)
	default:
		row.Status = Match
	}
	u.explain(&row)
	return row
}

// byAmount is the export line of a report line without an invoice number: same account and
// amount, not matched yet; of several, the one with the report's post date.
func byAmount(us []*unit, e v5report.Entry, sign int64) *unit {
	var hits []*unit
	for _, u := range us {
		if !u.used && u.account == e.Account && sign*u.cents == e.Cents && u.status != Error {
			hits = append(hits, u)
		}
	}
	for _, u := range hits {
		if u.date == isoDate(e.Date) {
			return u
		}
	}
	if len(hits) > 0 {
		return hits[0]
	}
	return nil
}

// isoDate turns a report date (dd/mm/yy, as the samples print) into 20yy-mm-dd.
func isoDate(d string) string {
	p := strings.Split(d, "/")
	if len(p) != 3 {
		return ""
	}
	return "20" + p[2] + "-" + p[1] + "-" + p[0]
}

// totals sums the report, the export and OPERA Cloud: per AR account (report order, then accounts
// only in the export, then only in OPERA Cloud), and for the whole report. gone are the units the
// export has no line of: they count for OPERA Cloud only.
func totals(rep *v5report.Report, us, gone []*unit, sign int64) []CompareTotal {
	type sums struct {
		report, csv, cloud, printed int64
		hasPrinted                  bool
	}
	all := &sums{}
	per := map[string]*sums{}
	var order []string
	get := func(acc string) *sums {
		s, ok := per[acc]
		if !ok {
			s = &sums{}
			per[acc] = s
			order = append(order, acc)
		}
		return s
	}
	ar := rep.Kind == v5report.KindAR
	for _, e := range rep.Entries {
		all.report += e.Cents
		if ar {
			get(e.Account).report += e.Cents
		}
	}
	for _, t := range rep.Totals {
		switch {
		case ar && t.Account != "":
			s := get(t.Account)
			s.printed += t.Cents
			s.hasPrinted = true
		case strings.EqualFold(strings.ReplaceAll(t.Label, " ", ""), "grandtotal"):
			all.printed, all.hasPrinted = t.Cents, true
		}
	}
	for _, u := range us {
		cloud := int64(0)
		if u.cloud != nil {
			cloud = sign * *u.cloud
		}
		all.csv += sign * u.cents
		all.cloud += cloud
		if ar {
			s := get(u.account)
			s.csv += sign * u.cents
			s.cloud += cloud
		}
	}
	for _, u := range gone {
		if u.cloud == nil {
			continue
		}
		all.cloud += sign * *u.cloud
		if ar {
			get(u.account).cloud += sign * *u.cloud
		}
	}
	out := func(acc string, s *sums) CompareTotal {
		t := CompareTotal{Account: acc, Report: v5report.FormatCents(s.report), CSV: v5report.FormatCents(s.csv), Cloud: v5report.FormatCents(s.cloud)}
		if s.hasPrinted {
			t.Printed = v5report.FormatCents(s.printed)
		}
		return t
	}
	var ts []CompareTotal
	for _, acc := range order {
		ts = append(ts, out(acc, per[acc]))
	}
	return append(ts, out("", all))
}
