package utility

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/v5key"
	"oxi2ohip/internal/v5report"
)

func cents(c int64) *int64 { return &c }

// byKey is the rows of a comparison by key, as "status|report|csv|cloud".
func byKey(c Comparison) map[string]string {
	m := map[string]string{}
	for _, r := range c.Rows {
		m[r.Key] = strings.Join([]string{r.Status, r.Report, r.CSV, r.Cloud}, "|")
	}
	return m
}

func TestCompareAR(t *testing.T) {
	rep := &v5report.Report{Kind: v5report.KindAR,
		Entries: []v5report.Entry{
			{Account: "TI267", Date: "01/05/25", Cents: 15227154, Page: 1}, // an unapplied payment: no invoice number
			{Account: "CO001", Key: "41192", Cents: 100000, Page: 1},
			{Account: "CO001", Key: "41193", Cents: 50000, Page: 1},
			{Account: "CO001", Key: "41194", Cents: 70000, Page: 1},
			{Account: "CO001", Key: "41195", Cents: 30000, Page: 2},
			{Account: "CO001", Key: "41196", Cents: 20000, Page: 2},
			{Account: "CO001", Key: "41197", Cents: 0, Page: 2},
		},
		Totals: []v5report.Total{{Account: "TI267", Label: "Total", Cents: 15227154}, {Account: "CO001", Label: "Total", Cents: 270000},
			{Label: "Grand Total", Cents: 15497154}},
	}
	ar := func(line int, key, date string, c int64, status string, cloud *int64) ARRow {
		return ARRow{Result: Result{Line: line, Key: key, Status: status}, Date: date, Cents: c, Currency: "THB", CloudCents: cloud,
			Account: ohip.ARAccount{ID: "4021"}}
	}
	rows := []ARRow{
		ar(2, "TI267/41100", "2025-05-01", 15227154, Done, cents(15227154)),
		ar(3, "CO001/41192", "2026-08-12", 100000, Done, cents(100000)), // all three agree
		ar(4, "CO001/41193", "2026-08-12", 40000, Ready, nil),           // the export has another amount
		ar(5, "CO001/41194", "2026-08-12", 70000, Waiting, nil),
		ar(6, "CO001/41195", "2026-08-12", 30000, Done, cents(25000)), // OPERA Cloud has another amount
		ar(7, "CO001/41199", "2026-08-12", 9900, Ready, nil),          // not on the report
	}
	rows[3].Problem = "AR account CO001 not in OPERA Cloud yet"
	c, err := CompareAR(rep, rows)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"41100": "Match|152271.54|152271.54|152271.54",
		"41192": "Match|1000.00|1000.00|1000.00",
		"41193": "CSV differs|500.00|400.00|",
		"41194": "Not in OPERA Cloud|700.00|700.00|",
		"41195": "Cloud differs|300.00|300.00|250.00",
		"41196": "Missing in CSV|200.00||",
		"41197": "Match|0.00||",
		"41199": "Only in CSV||99.00|",
	}
	if got := byKey(c); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("rows\n%v\nwant\n%v", got, want)
	}
	if c.Rows[0].Date != "01/05/25" || c.Rows[0].Account != "TI267" || fmt.Sprint(c.Rows[0].Lines) != "[2]" {
		t.Errorf("payment row %+v", c.Rows[0])
	}
	if !c.HasDifferences() || c.Summary[Match] != 3 || c.Summary[OnlyInCSV] != 1 || fmt.Sprint(c.Currencies) != "[THB]" {
		t.Errorf("summary %v %v", c.Summary, c.Currencies)
	}
	// Fields: account, cloud, CSV, label (empty for the ledgers), printed, report.
	wantTotals := "[{TI267 152271.54 152271.54  152271.54 152271.54} {CO001 1250.00 2499.00  2700.00 2700.00} { 153521.54 154770.54  154971.54 154971.54}]"
	if got := fmt.Sprint(c.Totals); got != wantTotals {
		t.Errorf("totals\n%s\nwant\n%s", got, wantTotals)
	}
	if _, err := CompareDeposits(rep, nil); err == nil {
		t.Error("an AR report compared as a deposit ledger")
	}
}

// TestCompareARPaymentByDate: of two unapplied payments with the same amount, the post date picks
// the export line.
func TestCompareARPaymentByDate(t *testing.T) {
	rep := &v5report.Report{Kind: v5report.KindAR, Entries: []v5report.Entry{
		{Account: "TI267", Date: "21/05/25", Cents: 500}, {Account: "TI267", Date: "01/05/25", Cents: 500}}}
	rows := []ARRow{
		{Result: Result{Line: 2, Key: "TI267/41100", Status: Ready}, Date: "2025-05-01", Cents: 500},
		{Result: Result{Line: 3, Key: "TI267/41101", Status: Ready}, Date: "2025-05-21", Cents: 500},
	}
	c, _ := CompareAR(rep, rows)
	if c.Rows[0].Key != "41101" || c.Rows[1].Key != "41100" || len(c.Rows) != 2 {
		t.Errorf("rows %+v", c.Rows)
	}
}

func TestCompareDeposits(t *testing.T) {
	rep := &v5report.Report{Kind: v5report.KindDeposit, Entries: []v5report.Entry{
		{Key: "8340508", Cents: -189257353}, {Key: "9599258", Cents: -5935000}, {Key: "9599259", Cents: -100}, {Key: "9599260", Cents: -200}},
		Totals: []v5report.Total{{Label: "Grand Total", Cents: -189193453}}}
	rows := []DepositRow{
		{Result: Result{Line: 2, Key: "338939", Status: Done}, Confirmation: "8340508", Cents: 189257353, Currency: "THB", CloudCents: cents(189257353), Reservation: "910907"},
		{Result: Result{Line: 3, Key: "338940", Status: Error, Problem: "currency BTN, the reservation is in THB"}, Confirmation: "9599258", Cents: 5935000},
		{Result: Result{Line: 4, Key: "338941", Status: Ignore, Problem: "arrived before the business date 2026-08-13"}, Confirmation: "9599259", Cents: 100},
		{Result: Result{Line: 5, Key: "338942", Status: Ignore, Problem: "nothing paid in V5"}, Confirmation: "9599260", Cents: 0},
	}
	c, err := CompareDeposits(rep, rows)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"8340508": "Match|-1892573.53|-1892573.53|-1892573.53", // paid shown as the report's credit
		"9599258": "Error|-59350.00|-59350.00|",
		"9599259": "Ignored|-1.00|-1.00|",
		"9599260": "CSV differs|-2.00|0.00|",
	}
	if got := byKey(c); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("rows\n%v\nwant\n%v", got, want)
	}
	if c.Rows[0].CloudID != "910907" || c.Totals[0].Printed != "-1891934.53" || c.Totals[0].CSV != "-1951924.53" {
		t.Errorf("row %+v totals %+v", c.Rows[0], c.Totals)
	}
}

// TestCompareGuest: the report's one balance per reservation is the sum of the export's windows
// and of their postings; a window not posted yet makes the reservation not in OPERA Cloud.
func TestCompareGuest(t *testing.T) {
	rep := &v5report.Report{Kind: v5report.KindGuest, Entries: []v5report.Entry{
		{Key: "293489", Cents: -81306225}, {Key: "301727", Cents: 1000}, {Key: "301728", Cents: 0}}}
	rows := []GuestRow{
		{Result: Result{Line: 2, Key: "293489/2", Status: Done}, Cents: -102477375, CloudCents: cents(-102477375), Reservation: "905"},
		{Result: Result{Line: 3, Key: "293489/1", Status: Done}, Cents: 21171150, CloudCents: cents(21171150), Reservation: "905"},
		{Result: Result{Line: 4, Key: "301727/1", Status: Done}, Cents: 1500, CloudCents: cents(1500)},
		{Result: Result{Line: 5, Key: "301727/2", Status: Ready}, Cents: -500},
		{Result: Result{Line: 6, Key: "301728/1", Status: Ignore}, Cents: 0},
	}
	c, _ := CompareGuest(rep, rows)
	want := map[string]string{
		"293489": "Match|-813062.25|-813062.25|-813062.25",
		"301727": "Not in OPERA Cloud|10.00|10.00|15.00",
		"301728": "Match|0.00|0.00|",
	}
	if got := byKey(c); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("rows\n%v\nwant\n%v", got, want)
	}
	if fmt.Sprint(c.Rows[0].Lines) != "[2 3]" || c.HasDifferences() != true {
		t.Errorf("row %+v", c.Rows[0])
	}
}

// TestVerifyChecks: in verify mode the checks keep the amount OPERA Cloud holds, read a partial
// deposit instead of refusing it, and do not ask for the posting settings (nothing is posted).
func TestVerifyChecks(t *testing.T) {
	ctx := context.Background()
	far := &fakeAR{accounts: map[string][]ohip.ARAccount{"CO001": {{ID: "4021", AccountNo: "CO001", ProfileID: "77"}}},
		postings: map[string][]ohip.ARPosting{"4021": {{Reference: "MIG-AR 41100", Amount: 10}}}}
	ar, err := CheckARLedger(ctx, arRows(t, "H,CO001,N,2026-08-12,41100,1,20,THB,10", "H,CO001,N,2026-08-12,41101,2,5,THB,5"),
		ARInput{HotelID: "H", Verify: true}, far)
	if err != nil {
		t.Fatal(err)
	}
	if ar[0].Status != Done || ar[0].CloudCents == nil || *ar[0].CloudCents != 1000 || ar[1].Status != Ready || ar[1].CloudCents != nil {
		t.Errorf("AR %+v", ar)
	}
	fd := &fakeDeposits{byPMS: map[string][]string{"1": {"R1"}, "2": {"R2"}}, paid: map[string]float64{"R1": 50}, currency: map[string]string{}}
	dep, err := CheckDeposits(ctx, depositRows(t, `H,1,01-DEC-25,C1,BTN,100.50,,CS`, `H,2,01-DEC-25,C2,BTN,7,,CS`),
		DepositInput{BusinessDate: "2025-11-20", HotelID: "H", Verify: true, KeyColumn: v5key.ResvNameID}, fd)
	if err != nil {
		t.Fatal(err)
	}
	if dep[0].Status != Done || *dep[0].CloudCents != 5000 || dep[0].Confirmation != "C1" || dep[1].Status != Ready || *dep[1].CloudCents != 0 {
		t.Errorf("deposits %+v", dep)
	}
	fg := &fakeGuest{byPMS: map[string][]string{"5": {"905"}}, status: map[string]string{"905": "InHouse"},
		postings: map[string][]ohip.Posting{"905": {{Reference: "MIG-GL 293489/2", Amount: 1024773.75}}}}
	in := guestInput(nil)
	in.PostingSetup, in.Verify = PostingSetup{}, true
	gl, err := CheckGuestLedger(ctx, guestRows(t, "CONFIRMATION_NO,CURRENCY,GUEST_BALANCE,FOLIO_VIEW,ROOM,RESV_NAME_ID",
		"293489,BTN,-1024773.75,2,0101,5", "293489,BTN,211711.5,1,0101,5"), in, fg)
	if err != nil {
		t.Fatal(err)
	}
	if gl[0].Status != Done || *gl[0].CloudCents != -102477375 || gl[1].Status != Ready || gl[1].Problem != "" {
		t.Errorf("guest %+v", gl)
	}
}

// TestCompareFingerprint (phase 62c): the same differences have the same fingerprint in any order
// and with any text; another amount, status or line does not; a match does not count.
func TestCompareFingerprint(t *testing.T) {
	a := CompareRow{Account: "AR1", Key: "INV1", Status: CloudDiffers, Report: "2.00", CSV: "2.00", Cloud: "1.00"}
	b := CompareRow{Account: "AR1", Key: "INV2", Status: MissingInCSV, Report: "3.00"}
	m := CompareRow{Account: "AR1", Key: "INV3", Status: Match, Report: "4.00", CSV: "4.00", Cloud: "4.00"}
	want := Fingerprint([]CompareRow{a, b})
	text := a
	text.Problem, text.Page, text.Lines = "other words", 7, []int{9}
	for name, rows := range map[string][]CompareRow{"order": {b, a}, "a match": {m, a, b}, "text and page": {text, b}} {
		if got := Fingerprint(rows); got != want {
			t.Errorf("%s changes the fingerprint", name)
		}
	}
	amount, status, account := a, a, a
	amount.Cloud, status.Status, account.Account = "1.50", CSVDiffers, "AR2"
	for name, rows := range map[string][]CompareRow{"amount": {amount, b}, "status": {status, b}, "account": {account, b},
		"one less": {a}, "twice": {a, b, b}, "none": nil} {
		if Fingerprint(rows) == want {
			t.Errorf("%s: same fingerprint", name)
		}
	}
}
