package utility

import (
	"fmt"
	"sort"
	"strings"

	"oxi2ohip/internal/v5report"
)

// Outcomes of a comparison with a V5 report (phase 16f). Error is the check's own Error.
const (
	Match        = "Match"              // the report, the CSV and OPERA Cloud agree
	CSVDiffers   = "CSV differs"        // the export has another amount than the report
	MissingInCSV = "Missing in CSV"     // on the report, not in the export
	OnlyInCSV    = "Only in CSV"        // in the export, not on the report
	NotInCloud   = "Not in OPERA Cloud" // not posted yet (Ready) or its record is not migrated (Waiting)
	CloudDiffers = "Cloud differs"      // OPERA Cloud holds another amount
	Ignored      = "Ignored"            // the utility leaves the line out on purpose (warning says why)
)

// CompareRow is one report line (or one CSV line not on the report) and what the export and
// OPERA Cloud hold for it. Amounts are signed as the report prints them. Fields are in sorted key order.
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

// unit is what the export and the check say about one report key: one AR invoice, one deposit,
// or all folio windows of one guest reservation. Amounts are in the export's sign.
type unit struct {
	account, key, date string // date ISO (AR)
	cents              int64
	cloud              *int64
	cloudID            string
	status, problem    string
	lines              []int
	currency           string
	used               bool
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

// CompareAR compares the AR-ledger export, as checked, with the AR Detailed Aging report: an
// invoice by account and invoice number; a line without an invoice number (an unapplied payment)
// by account and open balance, the post date breaking a tie.
func CompareAR(rep *v5report.Report, rows []ARRow) (Comparison, error) {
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
	return compare(rep, us, 1), nil
}

// CompareDeposits compares the deposit-ledger export, as checked, with the Deposit Ledger report
// by confirmation number. The report prints the deposit paid as a credit (negative).
func CompareDeposits(rep *v5report.Report, rows []DepositRow) (Comparison, error) {
	if err := kindIs(rep, v5report.KindDeposit); err != nil {
		return Comparison{}, err
	}
	var us []*unit
	for _, r := range rows {
		u := &unit{key: r.Confirmation, cloudID: r.Reservation, currency: r.Currency}
		u.merge(r.Result, r.Cents, r.CloudCents)
		us = append(us, u)
	}
	return compare(rep, us, -1), nil
}

// CompareGuest compares the guest-ledger export, as checked, with the Guest Ledger report by
// confirmation number: the report prints one balance per reservation, the export one per window.
func CompareGuest(rep *v5report.Report, rows []GuestRow) (Comparison, error) {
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
	return compare(rep, us, 1), nil
}

func kindIs(rep *v5report.Report, kind string) error {
	if rep == nil || rep.Kind != kind {
		return fmt.Errorf("the report is not the %s report", kind)
	}
	return nil
}

// compare matches the report lines with the units; sign turns the export's amounts into the
// report's.
func compare(rep *v5report.Report, us []*unit, sign int64) Comparison {
	idx := map[string]*unit{}
	for _, u := range us {
		if k := u.account + "|" + u.key; u.key != "" && idx[k] == nil {
			idx[k] = u
		}
	}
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
		c.Rows = append(c.Rows, compareLine(l.Entry, u, sign))
	}
	for _, u := range us {
		if !u.used && (u.cents != 0 || u.status == Error) {
			row := CompareRow{Account: u.account, Key: u.key, Lines: u.lines, CloudID: u.cloudID, CSV: v5report.FormatCents(sign * u.cents),
				Status: OnlyInCSV, Problem: "in the export, not on the V5 report"}
			if u.cloud != nil {
				row.Cloud = v5report.FormatCents(sign * *u.cloud)
			}
			c.Rows = append(c.Rows, row)
		}
	}
	for _, r := range c.Rows {
		c.Summary[r.Status]++
	}
	c.Totals = totals(rep, us, sign)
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

// compareLine decides one report line against its unit (nil: not in the export).
func compareLine(e v5report.Entry, u *unit, sign int64) CompareRow {
	row := CompareRow{Account: e.Account, Key: e.Key, Page: e.Page, Report: v5report.FormatCents(e.Cents)}
	if e.Key == "" {
		row.Date = e.Date
	}
	if u == nil {
		if e.Cents == 0 {
			row.Status, row.Problem = Match, "balance 0: nothing to migrate"
		} else {
			row.Status, row.Problem = MissingInCSV, "on the V5 report, not in the export"
		}
		return row
	}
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
	case u.status == Ignore && csv == 0:
		row.Status = Match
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

// totals sums the report, the export and OPERA Cloud: per AR account (report order, then
// accounts only in the export), and for the whole report.
func totals(rep *v5report.Report, us []*unit, sign int64) []CompareTotal {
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
