package v5report

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Report kinds, named as the utilities that compare with them.
const (
	KindAR      = "ar-ledger"      // AR Detailed Aging
	KindDeposit = "deposit-ledger" // Deposit Ledger
	KindGuest   = "guest-ledger"   // Guest Ledger
)

// Entry is one report line: an AR invoice, or a reservation's deposit or guest balance.
type Entry struct {
	Account string // AR account number ("" for the other reports)
	Key     string // AR invoice number ("" when the line has none, e.g. an unapplied payment), else the confirmation number
	Date    string // AR post date as printed (dd/mm/yy)
	Cents   int64  // AR open balance (Total column), deposit balance or guest balance, signed as printed
	Page    int
}

// Total is a total printed on the report.
type Total struct {
	Account string // AR account total; "" for a section or grand total
	Cents   int64
	Label   string
	Page    int
}

// Report is what a V5 report holds, names left out.
type Report struct {
	Entries []Entry
	Kind    string
	Totals  []Total
}

// layout is what tells one report apart: its title and the header cell of its key column.
type layout struct {
	title, keyHeader, dateHeader string
}

var layouts = map[string]layout{
	KindAR:      {title: "ardetailedaging", keyHeader: "invoiceno.", dateHeader: "postdate"},
	KindDeposit: {title: "depositledger", keyHeader: "conf.no."},
	KindGuest:   {title: "guestledger", keyHeader: "conf.no."},
}

// column is how far a left-aligned cell may sit from its header (headers move a point or two
// between pages).
const column = 4

var (
	amountRe = regexp.MustCompile(`^\(?-?\s*[\d,]*\d\.\d{2}\s*-?\)?$`)
	dateRe   = regexp.MustCompile(`^\d{2}/\d{2}/\d{2}$`)
	// keyRe is an invoice or confirmation number: V5 prints digits; letters and "-" are taken too
	// (test data such as UAT16E1), spaces are not (the footer's "1 of 2" sits under the key column).
	keyRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*$`)
)

// norm is a cell's text for matching headers and labels: lower case, no spaces.
func norm(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), "")) }

// ParseAmount reads a printed amount ("1,120,854.95", "- 59,350.00", "(5.00)", "5.00-") into cents.
func ParseAmount(s string) (int64, bool) {
	t := strings.ReplaceAll(strings.TrimSpace(s), " ", "")
	if !amountRe.MatchString(t) {
		return 0, false
	}
	neg := strings.Contains(t, "-") || strings.HasPrefix(t, "(")
	t = strings.Trim(t, "()-")
	t = strings.ReplaceAll(t, ",", "")
	whole, frac, _ := strings.Cut(t, ".")
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil && whole != "" {
		return 0, false
	}
	f, err := strconv.ParseInt(frac, 10, 64)
	if err != nil || w > math.MaxInt64/100-1 {
		return 0, false
	}
	c := w*100 + f
	if neg {
		c = -c
	}
	return c, true
}

// FormatCents prints cents as a plain amount ("-1892573.53").
func FormatCents(c int64) string {
	sign := ""
	if c < 0 {
		sign, c = "-", -c
	}
	return fmt.Sprintf("%s%d.%02d", sign, c/100, c%100)
}

// Load reads a report PDF and parses it as kind.
func Load(kind, path string) (*Report, error) {
	lines, err := Read(path)
	if err != nil {
		return nil, err
	}
	return Parse(kind, lines)
}

// page is one page's header: where the key and date columns are.
type page struct {
	keyX, dateX float64
	hasDate     bool
}

// Parse turns a report's lines into entries and printed totals, then checks that the entries add
// up to every printed total: a line read wrongly or missed shows there, so a report that does not
// add up is refused rather than compared.
func Parse(kind string, lines []Line) (*Report, error) {
	lay, ok := layouts[kind]
	if !ok {
		return nil, fmt.Errorf("no V5 report for %q (reports: %s, %s, %s)", kind, KindAR, KindDeposit, KindGuest)
	}
	titled := false
	for _, l := range lines {
		for _, c := range l.Cells {
			if norm(c.Text) == lay.title {
				titled = true
			}
		}
	}
	if !titled {
		return nil, fmt.Errorf("not a V5 %s report: its title is missing", titleOf(kind))
	}
	rep := &Report{Kind: kind}
	p := &parser{rep: rep, kind: kind}
	var hdr *page
	for i, l := range lines {
		if i > 0 && l.Page != lines[i-1].Page {
			hdr = nil // each page has its own header
		}
		if h, ok := header(l, lay); ok {
			hdr = &h
			continue
		}
		if hdr == nil {
			continue // the title block above the header
		}
		if err := p.line(splitKey(l, *hdr), *hdr); err != nil {
			return nil, err
		}
	}
	if len(rep.Entries) == 0 {
		return nil, fmt.Errorf("the %s report has no lines", titleOf(kind))
	}
	if p.pending != "" {
		return nil, fmt.Errorf("page %d: total %q has no amount", p.pendingPage, p.pending)
	}
	if !p.grand {
		return nil, fmt.Errorf("the %s report has no Grand Total: print the whole report", titleOf(kind))
	}
	if len(p.problems) > 0 {
		return nil, fmt.Errorf("report not read completely: %s", strings.Join(p.problems, "; "))
	}
	return rep, nil
}

func titleOf(kind string) string {
	switch kind {
	case KindAR:
		return "AR Detailed Aging"
	case KindDeposit:
		return "Deposit Ledger"
	}
	return "Guest Ledger"
}

// header finds the column header line of a page: the one with the key column's header.
func header(l Line, lay layout) (page, bool) {
	var h page
	found := false
	for _, c := range l.Cells {
		switch norm(c.Text) {
		case lay.keyHeader:
			h.keyX, found = c.X, true
		case lay.dateHeader:
			h.dateX, h.hasDate = c.X, true
		}
	}
	return h, found
}

// parser walks the lines and keeps the running sums the printed totals are checked against.
type parser struct {
	rep        *Report
	kind       string
	account    string // AR: the account of the lines that follow
	sumAccount int64  // AR: since the last account total
	sumSection int64  // since the last section total (or subtotal)
	sumAll     int64
	grand      bool
	// pending is a total whose amount is printed on the line below (AR "Total Accruals").
	pending     string
	pendingPage int
	problems    []string
}

func (p *parser) line(l Line, h page) error {
	last := l.Cells[len(l.Cells)-1]
	cents, hasAmount := ParseAmount(last.Text)
	if label := totalLabel(l, h); label != "" {
		if !hasAmount {
			p.pending, p.pendingPage = label, l.Page
			return nil
		}
		p.total(label, cents, l.Page)
		return nil
	}
	if p.pending != "" && hasAmount && l.Cells[0].X > h.keyX {
		p.total(p.pending, cents, l.Page)
		p.pending = ""
		return nil
	}
	key, keyOK := cellAt(l, h.keyX)
	if p.kind == KindAR {
		return p.arLine(l, h, key, keyOK, cents, hasAmount)
	}
	if !keyOK {
		if hasAmount {
			return fmt.Errorf("page %d: a line with amount %s has no confirmation number", l.Page, last.Text)
		}
		return nil // a section name ("Checked-In") or the page footer
	}
	if !hasAmount {
		if keyRe.MatchString(key) {
			return fmt.Errorf("page %d: confirmation %s has no balance", l.Page, key)
		}
		return nil // the footer's "1 of 2" sits under the key column
	}
	if !keyRe.MatchString(key) {
		return fmt.Errorf("page %d: confirmation number %q is not a confirmation number", l.Page, key)
	}
	p.add(Entry{Key: key, Cents: cents, Page: l.Page})
	return nil
}

// arLine is an account header (name and account number, no amount) or an invoice line.
func (p *parser) arLine(l Line, h page, key string, keyOK bool, cents int64, hasAmount bool) error {
	if !hasAmount {
		if keyOK && l.Cells[0].X < h.keyX-column {
			p.account = key // "AR Others | CO001"
		}
		return nil // section names ("A/R Ledger", "Accruals") and the page footer
	}
	if p.account == "" {
		return fmt.Errorf("page %d: an invoice line before any account", l.Page)
	}
	e := Entry{Account: p.account, Cents: cents, Page: l.Page}
	if keyOK {
		if !keyRe.MatchString(key) {
			return fmt.Errorf("page %d: invoice number %q on account %s is not an invoice number", l.Page, key, p.account)
		}
		e.Key = key
	}
	if d, ok := cellAt(l, h.dateX); ok && h.hasDate && dateRe.MatchString(d) {
		e.Date = d
	}
	p.add(e)
	return nil
}

func (p *parser) add(e Entry) {
	p.rep.Entries = append(p.rep.Entries, e)
	p.sumAccount += e.Cents
	p.sumSection += e.Cents
	p.sumAll += e.Cents
}

// total records a printed total and checks it against the lines read: "Total" (AR) closes an
// account, "Grand Total" closes the report, any other total or subtotal a section.
func (p *parser) total(label string, cents int64, pg int) {
	t := Total{Label: label, Cents: cents, Page: pg}
	var want int64
	switch n := norm(label); {
	case n == "grandtotal":
		want, p.grand = p.sumAll, true
	case n == "total" && p.kind == KindAR:
		t.Account, want = p.account, p.sumAccount
		p.sumAccount = 0
	default:
		want = p.sumSection
		p.sumSection = 0
	}
	if want != cents {
		what := label
		if t.Account != "" {
			what = "total of account " + t.Account
		}
		p.problems = append(p.problems, fmt.Sprintf("page %d: %s is %s, the lines read add up to %s", pg, what, FormatCents(cents), FormatCents(want)))
	}
	p.rep.Totals = append(p.rep.Totals, t)
}

// totalLabel is the text of a total's label cell ("Total", "Subtotal", "Grand Total", "Total
// A/R Ledger"). Labels sit right of the key column; a name left of it ("Total Energies") is not one.
func totalLabel(l Line, h page) string {
	for _, c := range l.Cells {
		n := norm(c.Text)
		if c.X > h.keyX+10 && (strings.HasPrefix(n, "total") || strings.HasPrefix(n, "subtotal") || n == "grandtotal") {
			return strings.Join(strings.Fields(c.Text), " ")
		}
	}
	return ""
}

// splitKey separates a key glued to the text before it: V5 cuts a long name at its column's width
// and prints the next column right after it with no gap ("Air New Zealand Ltd (SingapAIRN008",
// "DBS Bank Ltd - Room Rental - 6674047"), so the PDF draws one run of glyphs across the key
// column. The cell is cut at the glyph that starts under the key header when what follows is a
// key with a digit (an account, invoice or confirmation number); else the line is left as read.
func splitKey(l Line, h page) Line {
	if _, ok := cellAt(l, h.keyX); ok {
		return l
	}
	for i, c := range l.Cells {
		if c.X >= h.keyX-column || c.End <= h.keyX {
			continue
		}
		left, right, ok := c.splitAt(h.keyX)
		if !ok || !keyRe.MatchString(right.Text) || !strings.ContainsAny(right.Text, "0123456789") {
			return l
		}
		cells := append([]Cell{}, l.Cells[:i]...)
		cells = append(cells, left, right)
		l.Cells = append(cells, l.Cells[i+1:]...)
		return l
	}
	return l
}

// cellAt is the left-aligned cell under a header.
func cellAt(l Line, x float64) (string, bool) {
	for _, c := range l.Cells {
		if math.Abs(c.X-x) <= column {
			return c.Text, true
		}
	}
	return "", false
}
