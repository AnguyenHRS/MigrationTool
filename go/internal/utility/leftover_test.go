package utility

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/v5key"
	"oxi2ohip/internal/v5report"
)

// Phase 62b: `utility compare` lists money an earlier run posted that V5 no longer has.

// onlyInCloud is one comparison: the report's and the export's lines, what an earlier run posted
// and what OPERA Cloud holds now, and the rows and the cloud total it must give.
type onlyInCloud struct {
	name    string
	entries []v5report.Entry
	csv     []string
	jobs    [][2]string // job key, cloud ID
	failed  [][2]string
	cloud   map[string]map[string]float64 // cloud ID -> reference (deposit: "") -> amount
	types   map[string]string             // reference -> posting type (guest)
	resv    [][2]string                   // reservation create jobs: V5 ID, cloud ID
	column  string                        // setting extractIdColumn
	readErr bool
	want    []string // "key|status|report|csv|cloud|problem", in order
	total   string   // the whole report's OPERA Cloud total
	differs bool
}

func (c onlyInCloud) store(t *testing.T, entity, step string) *store.Store {
	t.Helper()
	ctx := context.Background()
	st := openStore(t)
	for _, j := range c.jobs {
		doneLedgerJob(t, st, entity, j[0], step, j[1])
	}
	for _, j := range c.resv {
		doneLedgerJob(t, st, store.EntityReservation, j[0], store.StepCreate, j[1])
	}
	for _, f := range c.failed {
		j, err := startJob(ctx, st, entity, f[0], step, "earlier.csv", "h0")
		if err == nil {
			_, err = st.Fail(ctx, j, "refused")
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return st
}

func (c onlyInCloud) check(t *testing.T, got Comparison) {
	t.Helper()
	var rows []string
	sum := map[string]int{}
	for _, r := range got.Rows {
		key := r.Key
		if r.Account != "" {
			key = r.Account + "/" + r.Key
		}
		rows = append(rows, strings.Join([]string{key, r.Status, r.Report, r.CSV, r.Cloud, r.Problem}, "|"))
		sum[r.Status]++
	}
	if g, w := strings.Join(rows, "\n"), strings.Join(c.want, "\n"); g != w {
		t.Errorf("rows\n%s\nwant\n%s", g, w)
	}
	if last := got.Totals[len(got.Totals)-1]; last.Cloud != c.total {
		t.Errorf("OPERA Cloud total %s, want %s", last.Cloud, c.total)
	}
	if fmt.Sprint(got.Summary) != fmt.Sprint(sum) || got.HasDifferences() != c.differs {
		t.Errorf("summary %v (rows %v), differences %v, want %v", got.Summary, sum, got.HasDifferences(), c.differs)
	}
}

const (
	gone    = "posted by an earlier run, no longer in the V5 export"
	zeroNow = "posted by an earlier run, 0 in the V5 export now"
	byHand  = ": correct it in OPERA Cloud by hand"
	missing = "on the V5 report, not in the export"
	unread  = ", but OPERA Cloud could not be read: HTTP 503"
)

func arEntry(key string, cents int64) v5report.Entry {
	return v5report.Entry{Account: "CO1", Key: key, Cents: cents, Page: 1}
}

var onlyInCloudAR = []onlyInCloud{
	{name: "paid in V5 since", entries: []v5report.Entry{arEntry("100", 1000)}, csv: []string{"X,CO1,N,2026-08-12,100,1,20,SGD,10"},
		jobs: [][2]string{{"CO1/100", "7"}, {"CO1/101", "7"}}, cloud: map[string]map[string]float64{"7": {"MIG-AR 100": 10, "MIG-AR 101": 5}},
		want: []string{"CO1/100|Match|10.00|10.00|10.00|", "CO1/101|Only in OPERA Cloud|||5.00|" + gone + byHand}, total: "15.00", differs: true},
	{name: "0 in the export, not on the report", entries: []v5report.Entry{arEntry("100", 1000)}, csv: []string{"X,CO1,N,2026-08-12,100,1,20,SGD,10", "X,CO1,N,2026-08-12,101,2,20,SGD,0"},
		jobs: [][2]string{{"CO1/100", "7"}, {"CO1/101", "7"}}, cloud: map[string]map[string]float64{"7": {"MIG-AR 100": 10, "MIG-AR 101": 5}},
		want: []string{"CO1/100|Match|10.00|10.00|10.00|", "CO1/101|Only in OPERA Cloud||0.00|5.00|" + zeroNow + byHand}, total: "15.00", differs: true},
	{name: "0 in the export and on the report", entries: []v5report.Entry{arEntry("101", 0)}, csv: []string{"X,CO1,N,2026-08-12,101,2,20,SGD,0"},
		jobs: [][2]string{{"CO1/101", "7"}}, cloud: map[string]map[string]float64{"7": {"MIG-AR 101": 5}},
		want: []string{"CO1/101|Only in OPERA Cloud|0.00|0.00|5.00|" + zeroNow + byHand}, total: "5.00", differs: true},
	{name: "0 on the report, not in the export", entries: []v5report.Entry{arEntry("101", 0)},
		jobs: [][2]string{{"CO1/101", "7"}}, cloud: map[string]map[string]float64{"7": {"MIG-AR 101": 5}},
		want: []string{"CO1/101|Only in OPERA Cloud|0.00||5.00|" + gone + byHand}, total: "5.00", differs: true},
	{name: "0 in the export, an amount on the report", entries: []v5report.Entry{arEntry("101", 500)}, csv: []string{"X,CO1,N,2026-08-12,101,2,20,SGD,0"},
		jobs: [][2]string{{"CO1/101", "7"}}, cloud: map[string]map[string]float64{"7": {"MIG-AR 101": 5}},
		want: []string{"CO1/101|CSV differs|5.00|0.00|5.00|the export has 0.00, the report 5.00; " + zeroNow}, total: "5.00", differs: true},
	{name: "on the report, not in the export", entries: []v5report.Entry{arEntry("101", 500)},
		jobs: [][2]string{{"CO1/101", "7"}}, cloud: map[string]map[string]float64{"7": {"MIG-AR 101": 5}},
		want: []string{"CO1/101|Missing in CSV|5.00||5.00|" + missing + "; posted by an earlier run"}, total: "5.00", differs: true},
	{name: "nothing or 0 in OPERA Cloud", entries: []v5report.Entry{arEntry("100", 1000)}, csv: []string{"X,CO1,N,2026-08-12,100,1,20,SGD,10", "X,CO1,N,2026-08-12,102,3,20,SGD,0"},
		jobs: [][2]string{{"CO1/100", "7"}, {"CO1/101", "7"}, {"CO1/102", "7"}}, cloud: map[string]map[string]float64{"7": {"MIG-AR 100": 10, "MIG-AR 101": 0}},
		want: []string{"CO1/100|Match|10.00|10.00|10.00|"}, total: "10.00"},
	{name: "read refused", entries: []v5report.Entry{arEntry("102", 200), arEntry("103", 0)}, csv: []string{"X,CO1,N,2026-08-12,103,3,20,SGD,0"}, readErr: true,
		jobs:  [][2]string{{"CO1/101", "7"}, {"CO1/102", "7"}, {"CO1/103", "7"}},
		want:  []string{"CO1/102|Missing in CSV|2.00|||" + missing + "; posted by an earlier run" + unread, "CO1/103|Error|0.00|0.00||" + zeroNow + unread, "CO1/101|Error||||" + gone + unread},
		total: "0.00", differs: true},
	{name: "never posted", entries: []v5report.Entry{arEntry("100", 0)}, failed: [][2]string{{"CO1/101", "7"}}, cloud: map[string]map[string]float64{"7": {"MIG-AR 101": 5}},
		want: []string{"CO1/100|Match|0.00|||balance 0: nothing to migrate"}, total: "0.00"},
	{name: "credits, an account only in OPERA Cloud", entries: []v5report.Entry{arEntry("100", 0)},
		jobs: [][2]string{{"CO2/200", "8"}, {"CO2/NOINV-20260812-2.50CR", "8"}}, cloud: map[string]map[string]float64{"8": {"MIG-AR 200": -12.34, "MIG-AR NOINV-20260812-2.50CR": -2.5}},
		want:  []string{"CO1/100|Match|0.00|||balance 0: nothing to migrate", "CO2/200|Only in OPERA Cloud|||-12.34|" + gone + byHand, "CO2/NOINV-20260812-2.50CR|Only in OPERA Cloud|||-2.50|" + gone + byHand},
		total: "-14.84", differs: true},
	{name: "payment without an invoice number on the report", entries: []v5report.Entry{{Account: "CO1", Date: "12/08/26", Cents: -250}},
		jobs: [][2]string{{"CO1/NOINV-20260811-2.50CR", "7"}, {"CO1/NOINV-20260812-2.50CR", "7"}}, cloud: map[string]map[string]float64{"7": {"MIG-AR NOINV-20260811-2.50CR": -2.5, "MIG-AR NOINV-20260812-2.50CR": -2.5}},
		want:  []string{"CO1/NOINV-20260812-2.50CR|Missing in CSV|-2.50||-2.50|" + missing + "; posted by an earlier run", "CO1/NOINV-20260811-2.50CR|Only in OPERA Cloud|||-2.50|" + gone + byHand},
		total: "-5.00", differs: true},
}

func guestEntry(key string, cents int64) v5report.Entry {
	return v5report.Entry{Key: key, Cents: cents, Page: 1}
}

var onlyInCloudGuest = []onlyInCloud{
	{name: "settled in V5 since", entries: []v5report.Entry{guestEntry("C1", 0)},
		jobs: [][2]string{{"C2/1", "902"}, {"C2/3", "902"}}, cloud: map[string]map[string]float64{"902": {"MIG-GL C2/1": 10, "MIG-GL C2/3": -4}},
		want: []string{"C1|Match|0.00|||balance 0: nothing to migrate",
			"C2|Only in OPERA Cloud|||6.00|window 1 (10.00) " + gone + "; window 3 (-4.00) " + gone + byHand}, total: "6.00", differs: true},
	{name: "0 in the export, also when the report has the line", entries: []v5report.Entry{guestEntry("C1", 0)}, csv: []string{"C1,SGD,0,1,0101", "C2,SGD,0,1,0102"},
		jobs: [][2]string{{"C1/1", "901"}, {"C2/1", "902"}}, cloud: map[string]map[string]float64{"901": {"MIG-GL C1/1": -5.25}, "902": {"MIG-GL C2/1": 3}},
		want: []string{"C1|Only in OPERA Cloud|0.00|0.00|-5.25|window 1 (-5.25) " + zeroNow + byHand, "C2|Only in OPERA Cloud||0.00|3.00|window 1 (3.00) " + zeroNow + byHand}, total: "-2.25", differs: true},
	{name: "an old window beside a current one", entries: []v5report.Entry{guestEntry("C1", 1000)}, csv: []string{"C1,SGD,10,1,0101"},
		jobs: [][2]string{{"C1/1", "901"}, {"C1/2", "901"}}, cloud: map[string]map[string]float64{"901": {"MIG-GL C1/1": 10, "MIG-GL C1/2": 5}},
		want: []string{"C1|Cloud differs|10.00|10.00|15.00|OPERA Cloud has 15.00, the report 10.00; window 2 (5.00) " + gone}, total: "15.00", differs: true},
	{name: "a balance moved to another window", entries: []v5report.Entry{guestEntry("C1", 1500)}, csv: []string{"C1,SGD,15,1,0101", "C1,SGD,0,2,0101"},
		jobs: [][2]string{{"C1/1", "901"}, {"C1/2", "901"}}, cloud: map[string]map[string]float64{"901": {"MIG-GL C1/1": 10, "MIG-GL C1/2": 5}},
		want: []string{"C1|Match|15.00|15.00|15.00|window 2 (5.00) " + zeroNow}, total: "15.00"},
	{name: "a charge and an old payment that cancel out", entries: []v5report.Entry{guestEntry("C1", 0)}, types: map[string]string{"MIG-GL C2/2": "Payment"},
		jobs: [][2]string{{"C2/1", "902"}, {"C2/2", "902"}}, cloud: map[string]map[string]float64{"902": {"MIG-GL C2/1": 10, "MIG-GL C2/2": 10}},
		want: []string{"C1|Match|0.00|||balance 0: nothing to migrate", "C2|Match|||0.00|window 1 (10.00) " + gone + "; window 2 (-10.00) " + gone}, total: "0.00"},
	{name: "on the report, not in the export", entries: []v5report.Entry{guestEntry("C2", 700)},
		jobs: [][2]string{{"C2/1", "902"}}, cloud: map[string]map[string]float64{"902": {"MIG-GL C2/1": 7}},
		want: []string{"C2|Missing in CSV|7.00||7.00|" + missing + "; window 1 (7.00) posted by an earlier run"}, total: "7.00", differs: true},
	{name: "nothing in OPERA Cloud", entries: []v5report.Entry{guestEntry("C1", 0)}, jobs: [][2]string{{"C2/1", "902"}},
		want: []string{"C1|Match|0.00|||balance 0: nothing to migrate"}, total: "0.00"},
	{name: "read refused", entries: []v5report.Entry{guestEntry("C1", 0)}, jobs: [][2]string{{"C2/1", "902"}}, readErr: true,
		want: []string{"C1|Match|0.00|||balance 0: nothing to migrate", "C2|Error||||window 1 " + gone + unread}, total: "0.00", differs: true},
	{name: "never posted", entries: []v5report.Entry{guestEntry("C1", 0)}, failed: [][2]string{{"C2/1", "902"}}, cloud: map[string]map[string]float64{"902": {"MIG-GL C2/1": 7}},
		want: []string{"C1|Match|0.00|||balance 0: nothing to migrate"}, total: "0.00"},
}

var onlyInCloudDeposits = []onlyInCloud{
	{name: "refunded in V5 since", entries: []v5report.Entry{{Key: "C1", Cents: -1000}}, csv: []string{"H,1,01-DEC-25,C1,BTN,10,,CS"},
		jobs: [][2]string{{"1", "901"}, {"2", "902"}}, resv: [][2]string{{"C1", "901"}, {"C2", "902"}}, cloud: map[string]map[string]float64{"901": {"": 10}, "902": {"": 5}},
		want: []string{"C1|Match|-10.00|-10.00|-10.00|", "C2|Only in OPERA Cloud|||-5.00|" + gone + byHand}, total: "-15.00", differs: true},
	{name: "0 in the export", entries: []v5report.Entry{{Key: "C1", Cents: 0}}, csv: []string{"H,1,01-DEC-25,C1,BTN,0,,CS", "H,2,01-DEC-25,C2,BTN,0,,CS"},
		jobs: [][2]string{{"1", "901"}, {"2", "902"}}, cloud: map[string]map[string]float64{"901": {"": 10}, "902": {"": 5}},
		want: []string{"C1|Only in OPERA Cloud|0.00|0.00|-10.00|" + zeroNow + byHand, "C2|Only in OPERA Cloud||0.00|-5.00|" + zeroNow + byHand}, total: "-15.00", differs: true},
	{name: "on the report, not in the export", entries: []v5report.Entry{{Key: "C2", Cents: -500}},
		jobs: [][2]string{{"2", "902"}}, resv: [][2]string{{"C2", "902"}}, cloud: map[string]map[string]float64{"902": {"": 5}},
		want: []string{"C2|Missing in CSV|-5.00||-5.00|" + missing + "; posted by an earlier run"}, total: "-5.00", differs: true},
	// The report's confirmation 2 is another guest's: the RESV_NAME_ID 2 must not take its line.
	{name: "confirmation number not known", entries: []v5report.Entry{{Key: "2", Cents: -700}},
		jobs: [][2]string{{"2", "902"}}, cloud: map[string]map[string]float64{"902": {"": 5}},
		want: []string{"2|Missing in CSV|-7.00|||" + missing, "2|Only in OPERA Cloud|||-5.00|RESV_NAME_ID 2 (confirmation number not known) " + gone + byHand}, total: "-5.00", differs: true},
	{name: "reservations linked by RESV_NAME_ID", entries: []v5report.Entry{{Key: "2", Cents: -700}}, column: v5key.ResvNameID,
		jobs: [][2]string{{"2", "902"}}, resv: [][2]string{{"2", "902"}}, cloud: map[string]map[string]float64{"902": {"": 5}},
		want: []string{"2|Missing in CSV|-7.00|||" + missing, "2|Only in OPERA Cloud|||-5.00|RESV_NAME_ID 2 (confirmation number not known) " + gone + byHand}, total: "-5.00", differs: true},
	{name: "the same reservation on another line", entries: []v5report.Entry{{Key: "C1", Cents: -1000}}, csv: []string{"H,1,01-DEC-25,C1,BTN,10,,CS"},
		jobs: [][2]string{{"9", "901"}}, resv: [][2]string{{"C1", "901"}}, cloud: map[string]map[string]float64{"901": {"": 10}},
		want: []string{"C1|Match|-10.00|-10.00|-10.00|"}, total: "-10.00"},
	{name: "refunded in OPERA Cloud too", entries: []v5report.Entry{{Key: "C1", Cents: 0}}, jobs: [][2]string{{"2", "902"}},
		want: []string{"C1|Match|0.00|||balance 0: nothing to migrate"}, total: "0.00"},
	{name: "read refused", entries: []v5report.Entry{{Key: "C1", Cents: 0}}, jobs: [][2]string{{"2", "902"}}, resv: [][2]string{{"C2", "902"}}, readErr: true,
		want: []string{"C1|Match|0.00|||balance 0: nothing to migrate", "C2|Error||||" + gone + unread}, total: "0.00", differs: true},
	{name: "never posted", entries: []v5report.Entry{{Key: "C1", Cents: 0}}, failed: [][2]string{{"2", "902"}}, cloud: map[string]map[string]float64{"902": {"": 5}},
		want: []string{"C1|Match|0.00|||balance 0: nothing to migrate"}, total: "0.00"},
}

// TestCompareOnlyInCloud: money an earlier run posted that V5 no longer has, or has with 0, is
// listed with what OPERA Cloud holds and counts in its totals; what the report still has keeps its
// row and gets the cloud amount; a line that cannot be read is an error, never left out; nothing
// in OPERA Cloud, or a posting that failed, gives no row.
func TestCompareOnlyInCloud(t *testing.T) {
	ctx := context.Background()
	for _, c := range onlyInCloudAR {
		t.Run("AR "+c.name, func(t *testing.T) {
			st := c.store(t, store.EntityARLedger, store.StepPosting)
			f := &fakeAR{accounts: map[string][]ohip.ARAccount{"CO1": {arAcc("7", "CO1")}}, postings: map[string][]ohip.ARPosting{}}
			for id, refs := range c.cloud {
				for ref, a := range refs {
					f.postings[id] = append(f.postings[id], ohip.ARPosting{Reference: ref, Amount: a})
				}
			}
			var cloud ARCloud = f
			if c.readErr {
				cloud = refusedAR{f}
			}
			rows, err := CheckARLedger(ctx, arRows(t, c.csv...), ARInput{HotelID: "H", Store: st, Verify: true}, cloud)
			if err != nil {
				t.Fatal(err)
			}
			f.invoiceReads = 0
			left, err := LeftoverAR(ctx, rows, LeftoverInput{Store: st, Workers: 4}, cloud)
			if err != nil {
				t.Fatal(err)
			}
			if f.invoiceReads > 1 { // the lines of one account share one read
				t.Errorf("%d reads", f.invoiceReads)
			}
			got, err := CompareAR(&v5report.Report{Kind: v5report.KindAR, Entries: c.entries}, rows, left...)
			if err != nil {
				t.Fatal(err)
			}
			c.check(t, got)
		})
	}
	for _, c := range onlyInCloudGuest {
		t.Run("guest "+c.name, func(t *testing.T) {
			st := c.store(t, store.EntityGuestLedger, store.StepPosting)
			// 902 has checked out: its postings are read all the same.
			f := &fakeGuest{byRoom: map[string][]string{"0101": {"901"}}, status: map[string]string{"901": "InHouse", "902": "CheckedOut"}, postings: map[string][]ohip.Posting{}}
			for id, refs := range c.cloud {
				for ref, a := range refs {
					f.postings[id] = append(f.postings[id], ohip.Posting{Reference: ref, Amount: a, Type: c.types[ref]})
				}
			}
			var cloud GuestCloud = f
			if c.readErr {
				cloud = refusedGuest{f}
			}
			in := guestInput(st)
			in.PostingSetup, in.Verify = PostingSetup{}, true
			rows, err := CheckGuestLedger(ctx, guestRows(t, "CONFIRMATION_NO,CURRENCY,GUEST_BALANCE,FOLIO_VIEW,ROOM", c.csv...), in, cloud)
			if err != nil {
				t.Fatal(err)
			}
			left, err := LeftoverGuest(ctx, rows, LeftoverInput{Store: st, Workers: 4}, cloud)
			if err != nil {
				t.Fatal(err)
			}
			got, err := CompareGuest(&v5report.Report{Kind: v5report.KindGuest, Entries: c.entries}, rows, left...)
			if err != nil {
				t.Fatal(err)
			}
			c.check(t, got)
		})
	}
	for _, c := range onlyInCloudDeposits {
		t.Run("deposit "+c.name, func(t *testing.T) {
			st := c.store(t, store.EntityDeposit, store.StepDeposit)
			f := &fakeDeposits{byPMS: map[string][]string{}, paid: map[string]float64{}, currency: map[string]string{}}
			for id, refs := range c.cloud {
				f.paid[id] = refs[""]
			}
			var cloud DepositCloud = f
			if c.readErr {
				cloud = refusedDeposits{f}
			}
			rows, err := CheckDeposits(ctx, depositRows(t, c.csv...), DepositInput{BusinessDate: "2025-11-20", HotelID: "H", Store: st, Verify: true, KeyColumn: c.column}, cloud)
			if err != nil {
				t.Fatal(err)
			}
			left, err := LeftoverDeposits(ctx, rows, LeftoverInput{Store: st, Workers: 4, KeyColumn: c.column}, cloud)
			if err != nil {
				t.Fatal(err)
			}
			got, err := CompareDeposits(&v5report.Report{Kind: v5report.KindDeposit, Entries: c.entries}, rows, left...)
			if err != nil {
				t.Fatal(err)
			}
			c.check(t, got)
		})
	}
}

// TestLeftoverStopped: a cancelled lookup is an error, never an empty answer that would pass for
// "nothing left"; without a job store there is nothing to look up.
func TestLeftoverStopped(t *testing.T) {
	st := openStore(t)
	doneLedgerJob(t, st, store.EntityARLedger, "CO1/100", store.StepPosting, "7")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if left, err := LeftoverAR(ctx, nil, LeftoverInput{Store: st}, &fakeAR{}); err == nil {
		t.Errorf("cancelled: %v", left)
	}
	if left, err := LeftoverAR(context.Background(), nil, LeftoverInput{}, &fakeAR{}); err != nil || len(left) != 0 {
		t.Errorf("no store: %v %v", left, err)
	}
}
