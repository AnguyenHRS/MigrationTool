package transform

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/oxi"
)

// rateSample parses one rate sample by its OXI label.
func rateSample(t *testing.T, label string) *oxi.RateHeader {
	t.Helper()
	f, err := oxi.ParseFile(filepath.Join(testdataDir, "samples", "rate", "kibkk1.rate."+label+".xml"))
	if err != nil {
		t.Fatal(err)
	}
	return f.Rate
}

func TestRatePlanCreateFields(t *testing.T) {
	plan, ps := RatePlanCreate(rateSample(t, "197379736"), rateGoldenOptions(t))
	if HasErrors(ps) || plan == nil {
		t.Fatalf("problems: %+v", ps)
	}
	p := plan.RatePlan
	checks := []struct {
		name string
		got  any
		want any
	}{
		{"code", p.RatePlanCode, "BNB"},
		{"hotel", p.HotelID, "KIBKK1"},
		{"category", p.Classifications.RateCategory, "PKG"},
		{"market", p.Classifications.MarketCode, "PAC"},
		{"commission", p.RateCommission.CommissionCode, "10-"},
		{"commission %", *p.RateCommission.CommissionPercentage, 10.0},
		{"trx", p.TransactionDetails.TransactionCode, "1000"},
		{"package trx", p.TransactionDetails.PackageTransactionCode, "1900"},
		{"currency", p.TransactionDetails.CurrencyCode, "THB"},
		{"tax included", *p.TransactionDetails.RateIncludesTax, false},
		{"folio", p.TransactionDetails.FolioText.DefaultText, "Accommodation"},
		{"start sell", p.PrimaryDetails.StartSellDate, "2010-02-17"},
		{"end sell", p.PrimaryDetails.EndSellDate, "2026-12-31"},
		{"sell sequence", *p.PrimaryDetails.SellSequence, 4.0},
		{"base type", p.PrimaryDetails.BaseType, "Differential"},
		{"based on", p.RatePlanBasedOnRates[0].AdvancedDynamicBaseRate.BasedOnRatePlan, "DAILY"},
		{"based on type", p.RatePlanBasedOnRates[0].BasedOnRatePlanType, "AdvancedDynamicBaseRate"},
		{"rounding", p.RatePlanBasedOnRates[0].AdvancedDynamicBaseRate.Rounding, "U"},
		{"room types", len(p.RoomTypeList), 10},
		{"packages", p.RatePackages.Packages[0].Code, "ITSBE"},
		{"yieldable", p.Controls.Yield.Yieldable, "Yieldable"},
		{"min LOS", *p.Controls.Sell.MinimumLengthOfStay, 1},
		{"max LOS", *p.Controls.Sell.MaximumLengthOfStay, 99},
		{"floor", *p.FloorAmount, 7000.0},
		{"print", *p.PrintRate, true},
		{"discount", *p.DiscountAllowed, true},
		{"negotiated", *p.Negotiated, false},
		{"channel", *p.Distribution.ChannelAllowed, true},
		{"rate update", *p.Distribution.RateUpdate, false},
		{"suppress (confidential N)", *p.SupressRate, false},
		{"exchange posting (P)", p.TransactionDetails.ExchangePosting, "CurrentDate"},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
		}
	}
	if !strings.HasPrefix(p.Descriptions.LongInfo.DefaultText, "Rate includes Breakfast\n") {
		t.Errorf("long info lost its lines: %q", p.Descriptions.LongInfo.DefaultText)
	}
}

func TestRateSchedulesBusinessDate(t *testing.T) {
	x := rateSample(t, "197379736") // details 2022-11-01..2025-11-14 and 2025-11-15..2027-12-31
	opt := rateGoldenOptions(t)
	for _, tc := range []struct {
		businessDate string
		starts       []string
		warnings     int
	}{
		{"", []string{"2022-11-01", "2025-11-15"}, 0},
		{"2025-11-14", []string{"2025-11-14", "2025-11-15"}, 1}, // ends on the business date: kept, its start moved to it
		{"2025-11-20", []string{"2025-11-20"}, 2},               // first dropped, second starts at the business date
		{"2028-01-01", nil, 2},
	} {
		opt.BusinessDate = tc.businessDate
		body, ps := RateSchedules(x, opt)
		if HasErrors(ps) {
			t.Fatalf("%s: problems %+v", tc.businessDate, ps)
		}
		var starts []string
		if body != nil {
			for _, s := range body.RatePlanScheduleList {
				starts = append(starts, s.Start)
			}
		}
		if strings.Join(starts, ",") != strings.Join(tc.starts, ",") || len(ps) != tc.warnings {
			t.Errorf("business date %q: starts %v problems %+v", tc.businessDate, starts, ps)
		}
	}
}

func TestRateScheduleFields(t *testing.T) {
	body, ps := RateSchedules(rateSample(t, "197379736"), rateGoldenOptions(t))
	if HasErrors(ps) || body == nil {
		t.Fatalf("problems: %+v", ps)
	}
	s := body.RatePlanScheduleList[0]
	if body.RatePlanCode != "BNB" || body.HotelID != "KIBKK1" || s.End != "2025-11-14" ||
		!(s.Monday && s.Tuesday && s.Wednesday && s.Thursday && s.Friday && s.Saturday && s.Sunday) ||
		len(s.RoomTypeList) != 10 || len(s.RateSchedulePackages.Packages) != 3 ||
		s.AdvancedDailyBaseRatePlanCode != "DAILY" || s.RateAmounts == nil || *s.RateAmounts.MinimumChildrenForFreeStay != 1 {
		t.Errorf("schedule %+v", s)
	}
	o := s.AdvancedBaseRateOffset
	if o == nil || *o.Offset != 0 || o.FlatOrPercentage != "F" || o.ApplyBar || o.BarRounding != "" || o.BarFlatOrPercentage != "" {
		t.Errorf("offset %+v", o)
	}
	// A schedule following BAR carries the BAR fields.
	x := rateSample(t, "197379736")
	x.Details[0].BAR, x.Details[0].BARFltPct, x.Details[0].BARRounding = "1", "PCT", "D"
	body, _ = RateSchedules(x, rateGoldenOptions(t))
	if o := body.RatePlanScheduleList[0].AdvancedBaseRateOffset; !o.ApplyBar || o.BarFlatOrPercentage != "P" || o.BarRounding != "D" {
		t.Errorf("BAR offset %+v", o)
	}
}

// TestRateUnmappedCodes: hard rule 1. Without the KIBKK1 catalogue every unknown code is an
// error and nothing is sent empty.
func TestRateUnmappedCodes(t *testing.T) {
	opt := rateGoldenOptions(t)
	opt.Resolver.Catalogue = nil // no same-code rule: only explicit mappings resolve
	x := rateSample(t, "197379736")
	plan, ps := RatePlanCreate(x, opt)
	fields := map[string]bool{}
	for _, p := range ps {
		if p.Severity == SeverityError {
			fields[p.Field] = true
		}
	}
	for _, f := range []string{"RateCategory/category", "marketCode", "commissionCode", "roomTypeList", "packages", "advBaseRateCode"} {
		if !fields[f] {
			t.Errorf("no error for %s (problems %+v)", f, ps)
		}
	}
	assertNoEmptyValues(t, encode(t, plan))
	sched, ps := RateSchedules(x, opt)
	if !HasErrors(ps) {
		t.Error("schedules with unmapped room types and packages have no error")
	}
	assertNoEmptyValues(t, encode(t, sched))
}

func TestRateInvalidValues(t *testing.T) {
	opt := rateGoldenOptions(t)
	for _, tc := range []struct {
		name  string
		edit  func(x *oxi.RateHeader)
		field string
	}{
		{"inactive", func(x *oxi.RateHeader) { x.Status = "INACTIVE" }, "@rateStatus"},
		{"no code", func(x *oxi.RateHeader) { x.Code = " " }, "rateCode"},
		{"bad date", func(x *oxi.RateHeader) { x.StartSell = "17.02.2010" }, "startSell"},
		{"bad rounding", func(x *oxi.RateHeader) { x.AdvBaseRounding = "X" }, "advBaseRounding"},
		{"long text", func(x *oxi.RateHeader) { x.LongInfo = strings.Repeat("a", 2001) }, "longInfo"},
	} {
		x := rateSample(t, "197379563")
		tc.edit(x)
		_, ps := RatePlanCreate(x, opt)
		found := false
		for _, p := range ps {
			found = found || (p.Field == tc.field && p.Severity == SeverityError)
		}
		if !found {
			t.Errorf("%s: no error on %s (%+v)", tc.name, tc.field, ps)
		}
	}
	for _, tc := range []struct {
		name  string
		edit  func(d *oxi.RateDetail)
		field string
	}{
		{"other rate", func(d *oxi.RateDetail) { d.RateCode = "DAILY" }, "RateDetails/RateDetail[1]/rateCode"},
		{"bad offset type", func(d *oxi.RateDetail) { d.AdvBaseFltPct = "XYZ" }, "RateDetails/RateDetail[1]/advBaseFltPct"},
		{"bad amount", func(d *oxi.RateDetail) { d.AdvBaseAmount = "ten" }, "RateDetails/RateDetail[1]/advBaseAmount"},
	} {
		x := rateSample(t, "197379563")
		tc.edit(&x.Details[0])
		_, ps := RateSchedules(x, opt)
		found := false
		for _, p := range ps {
			found = found || (p.Field == tc.field && p.Severity == SeverityError)
		}
		if !found {
			t.Errorf("%s: no error on %s (%+v)", tc.name, tc.field, ps)
		}
	}
	// confidential Y suppresses the rate; an unknown exchange letter is left out with a warning.
	x0 := rateSample(t, "197379563")
	x0.Confidential, x0.ExchangePosting = "Y", "Q"
	plan0, ps0 := RatePlanCreate(x0, opt)
	if !*plan0.RatePlan.SupressRate || plan0.RatePlan.TransactionDetails.ExchangePosting != "" || HasErrors(ps0) || len(ps0) != 1 || ps0[0].Field != "exchangePostingType" {
		t.Errorf("suppress %v exchange %q problems %+v", *plan0.RatePlan.SupressRate, plan0.RatePlan.TransactionDetails.ExchangePosting, ps0)
	}
	// An unknown yield status is left out with a warning, not guessed.
	x := rateSample(t, "197379563")
	x.YieldStatus = "PARTLY"
	plan, ps := RatePlanCreate(x, opt)
	if HasErrors(ps) || plan.RatePlan.Controls.Yield != nil || len(ps) != 1 || ps[0].Severity != SeverityWarning {
		t.Errorf("yield %+v problems %+v", plan.RatePlan.Controls, ps)
	}
}

// TestRateTargetCode: RatePlanMapping entry, else the V5 code; never a default value, and a
// V5 code under two cloud codes is an error.
func TestRateTargetCode(t *testing.T) {
	dir := t.TempDir()
	files, err := filepath.Glob(filepath.Join(mappingDir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Base(f) == "RatePlanMapping.json" {
			b = []byte(strings.Replace(string(b), `"collection": {`, `"collection": {"BNB-OC": ["BNB"], "TWO-A": ["TWICE"], "TWO-B": ["TWICE"],`, 1))
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(f)), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	set, err := mapping.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	res := Resolver{Mapping: set, UseDefault: true}
	var seen []string
	res.Seen = func(file, v5 string) { seen = append(seen, file+":"+v5) }
	for v5, want := range map[string]string{"BNB": "BNB-OC", "NEWRATE": "NEWRATE"} {
		if got, err := RateTargetCode(res, v5); err != nil || got != want {
			t.Errorf("%s: %q %v, want %q", v5, got, err, want)
		}
	}
	if _, err := RateTargetCode(res, "TWICE"); !errors.Is(err, mapping.ErrAmbiguous) {
		t.Errorf("ambiguous: %v", err)
	}
	if len(seen) != 3 || !strings.HasPrefix(strings.Join(seen, ","), "RatePlanMapping:") || strings.Count(strings.Join(seen, ","), "RatePlanMapping:") != 3 {
		t.Errorf("seen %v", seen)
	}
	// The orchestrator's base rate wins over the catalogue (base posted in the same run).
	opt := rateGoldenOptions(t)
	opt.Resolver.Catalogue = nil
	opt.BaseRate = func(v5 string) string {
		if v5 == "DAILY" {
			return "DAILY-OC"
		}
		return ""
	}
	plan, ps := RatePlanCreate(rateSample(t, "197379563"), opt)
	if plan.RatePlan.RatePlanBasedOnRates[0].AdvancedDynamicBaseRate.BasedOnRatePlan != "DAILY-OC" {
		t.Errorf("base %+v", plan.RatePlan.RatePlanBasedOnRates)
	}
	for _, p := range ps {
		if p.Field == "advBaseRateCode" {
			t.Errorf("base rate reported: %+v", p)
		}
	}
}

// TestRateStartSellBusinessDate: a start sell date before the business date becomes the
// business date; offline (no business date) the V5 date is kept.
func TestRateStartSellBusinessDate(t *testing.T) {
	opt := rateGoldenOptions(t)
	x := rateSample(t, "197384125")
	plan, ps := RatePlanCreate(x, opt)
	if plan.RatePlan.PrimaryDetails.StartSellDate != "2010-02-17" || len(ps) != 0 {
		t.Errorf("offline: %q %+v", plan.RatePlan.PrimaryDetails.StartSellDate, ps)
	}
	// Phase 40j (user, 2026-11-26): the sell dates are sent as the export has them, also when the
	// start is before the business date, and even when the sale ended before it.
	opt.BusinessDate = "2025-11-20"
	plan, ps = RatePlanCreate(x, opt)
	if d := plan.RatePlan.PrimaryDetails; d.StartSellDate != "2010-02-17" || d.EndSellDate != "2026-12-31" || len(ps) != 0 {
		t.Errorf("business date: %+v %+v", d, ps)
	}
	opt.BusinessDate = "2027-06-01"
	if d := mustPlan(t, x, opt).PrimaryDetails; d.StartSellDate != "2010-02-17" || d.EndSellDate != "2026-12-31" {
		t.Errorf("sale over: %+v", d)
	}
}

func mustPlan(t *testing.T, x *oxi.RateHeader, opt RateOptions) RatePlan {
	t.Helper()
	plan, ps := RatePlanCreate(x, opt)
	if plan == nil || HasErrors(ps) {
		t.Fatalf("plan %+v problems %+v", plan, ps)
	}
	return plan.RatePlan
}

// TestRateRoomTransactionCodes (phase 40c, user 2026-11-26): each room type of the rate plan
// gets its V5 RateTransactionCode (ROOM_TYPE, both codes mapped), else the header's
// transaction code; a retired room type is left out; a room class code is an error. A header
// without room types takes the room types of its details (VPIRH BAR-AI).
func TestRateRoomTransactionCodes(t *testing.T) {
	opt := rateGoldenOptions(t)
	x := rateSample(t, "197384125")
	rooms := mustPlan(t, x, opt).RoomTypeList
	if len(rooms) < 3 {
		t.Fatalf("sample has %d room types", len(rooms))
	}
	header := mustPlan(t, x, opt).TransactionDetails.TransactionCode
	// The second room type posts to its own code (the header's code doubles as a valid one).
	x.TransactionCodes = []oxi.RateTransactionCode{
		{TransactionCode: header, EntityType: "ROOM_TYPE", EntityValue: rooms[1].Code},
		{TransactionCode: header, EntityType: "ROOM_TYPE", EntityValue: "FBV"}, // retired
	}
	opt.RetiredRoomTypes = []string{"FBV"}
	p := mustPlan(t, x, opt)
	got := p.TransactionDetails.RoomTransactionCodes
	if len(got) != len(rooms) {
		t.Fatalf("room transaction codes %+v for %d room types", got, len(rooms))
	}
	for i, r := range rooms {
		if got[i].RoomType != r.Code || got[i].TransactionCode != header {
			t.Errorf("entry %d %+v, want %s -> %s", i, got[i], r.Code, header)
		}
	}
	// A room class code is not migrated yet: an error, never a guess.
	x.TransactionCodes = []oxi.RateTransactionCode{{TransactionCode: header, EntityType: "ROOM_CLASS", EntityValue: "STD"}}
	if _, ps := RatePlanCreate(x, opt); !HasErrors(ps) {
		t.Error("room class transaction code accepted")
	}
	// No header room types: the details' room types are used (with a warning).
	x.TransactionCodes = nil
	x.RoomTypes = nil
	plan, ps := RatePlanCreate(x, opt)
	if plan == nil || HasErrors(ps) || len(plan.RatePlan.RoomTypeList) == 0 || len(plan.RatePlan.TransactionDetails.RoomTransactionCodes) != len(plan.RatePlan.RoomTypeList) ||
		!hasProblem(ps, SeverityWarning, "roomTypeList") {
		t.Errorf("header without room types: %+v %+v", plan, ps)
	}
}

// TestRateAmounts (phases 40a, 40e; decisions.md 2026-11-26): a VPIRH-shaped detail sends
// rate1-5 and extraBed (extraPersonRate) as exported, 0 included, and child1RateOwnRoom as
// oneChildRate; the child bucket prices go to the hotel's cloud buckets with their ages, and
// on a hotel with buckets V5 `child` fills the buckets the detail gives no price for (no
// extraChildRate, which OPERA drops there). V5 fields with no cloud field are left out at 0
// and an error otherwise.
func TestRateAmounts(t *testing.T) {
	two := [][]int{{0, 1}, {2, 12}}
	detail := func() *oxi.RateHeader {
		x := rateSample(t, "197379736")
		d := &x.Details[0]
		d.Rate1, d.Rate2, d.Rate3, d.Rate4, d.Rate5 = "3125.6", "3213.2", "3300.8", "3388.4", "0"
		d.ExtraBed, d.Child = "507.6", "214.1"
		d.Child1ParentRoom, d.Child2ParentRoom, d.Child1OwnRoom = "0", "167", "0"
		d.ChildExc1, d.ChildExc2, d.ChildExc3 = "0", "0", "0"
		return x
	}
	amounts := func(x *oxi.RateHeader, buckets [][]int) (*RateAmounts, []Problem) {
		opt := rateGoldenOptions(t)
		opt.ChildBuckets = buckets
		body, ps := RateSchedules(x, opt)
		if body == nil {
			return nil, ps
		}
		return body.RatePlanScheduleList[0].RateAmounts, ps
	}
	a, ps := amounts(detail(), two)
	if HasErrors(ps) || a == nil {
		t.Fatalf("%+v %+v", a, ps)
	}
	got, _ := json.Marshal(a)
	want := `{"extraPersonRate":507.6,"fivePersonRate":0,"fourPersonRate":3388.4,"minimumChildrenForFreeStay":1,"oneChildRate":0,` +
		`"onePersonRate":3125.6,"rateByAgeBuckets":[{"maximumAge":1,"minimumAge":0,"rateAmount":0},{"maximumAge":12,"minimumAge":2,"rateAmount":167}],` +
		`"threePersonRate":3300.8,"twoPersonRate":3213.2}`
	if string(got) != want {
		t.Errorf("amounts\n got %s\nwant %s", got, want)
	}

	// V5 `child` by the hotel's buckets: it fills the cloud buckets the detail gives no price
	// for; a hotel without buckets (or not loaded) gets it as extraChildRate.
	childOnly := func() *oxi.RateHeader {
		x := detail()
		x.Details[0].Child1ParentRoom, x.Details[0].Child2ParentRoom = "", ""
		return x
	}
	withBucket2 := childOnly()
	withBucket2.Details[0].Child2ParentRoom = "167"
	three := [][]int{{0, 6}, {7, 12}, {13, 18}}
	for _, tc := range []struct {
		name    string
		x       *oxi.RateHeader
		buckets [][]int
		want    string
	}{
		{"child only, 3 buckets", childOnly(), three,
			`"rateByAgeBuckets":[{"maximumAge":6,"minimumAge":0,"rateAmount":214.1},{"maximumAge":12,"minimumAge":7,"rateAmount":214.1},{"maximumAge":18,"minimumAge":13,"rateAmount":214.1}]`},
		{"child and bucket 2, 3 buckets", withBucket2, three,
			`"rateByAgeBuckets":[{"maximumAge":6,"minimumAge":0,"rateAmount":214.1},{"maximumAge":12,"minimumAge":7,"rateAmount":167},{"maximumAge":18,"minimumAge":13,"rateAmount":214.1}]`},
		{"no buckets in the cloud", childOnly(), [][]int{}, `"extraChildRate":214.1`},
		{"buckets not loaded", childOnly(), nil, `"extraChildRate":214.1`},
	} {
		a, ps := amounts(tc.x, tc.buckets)
		got, _ := json.Marshal(a)
		if HasErrors(ps) || !strings.Contains(string(got), tc.want) {
			t.Errorf("%s: %s, want %s; %+v", tc.name, got, tc.want, ps)
		}
		if len(tc.buckets) > 0 && strings.Contains(string(got), "extraChildRate") {
			t.Errorf("%s: extraChildRate sent on a hotel with buckets: %s", tc.name, got)
		}
	}
	ownRoom := detail()
	ownRoom.Details[0].Child1OwnRoom = "20"
	if a, _ := amounts(ownRoom, two); a.OneChildRate == nil || *a.OneChildRate != 20 {
		t.Errorf("own room price: %+v", a)
	}

	// Phase 40i (user, 2026-11-26): every V5 child bucket price is sent, not checked against
	// the cloud's buckets: with the cloud bucket's ages where OPERA has the bucket, without ages
	// where it does not. No error, no warning.
	for _, tc := range []struct {
		name    string
		edit    func(d *oxi.RateDetail)
		buckets [][]int
		want    string
	}{
		{"bucket 3 not in the cloud", func(d *oxi.RateDetail) { d.Child3ParentRoom = "56.35" }, two,
			`[{"maximumAge":1,"minimumAge":0,"rateAmount":0},{"maximumAge":12,"minimumAge":2,"rateAmount":167},{"rateAmount":56.35}]`},
		{"buckets not loaded", func(d *oxi.RateDetail) {}, nil, `[{"rateAmount":0},{"rateAmount":167}]`},
		{"no cloud buckets", func(d *oxi.RateDetail) {}, [][]int{}, `[{"rateAmount":0},{"rateAmount":167}]`},
	} {
		x := detail()
		tc.edit(&x.Details[0])
		a, ps := amounts(x, tc.buckets)
		if a == nil {
			t.Fatalf("%s: no amounts: %+v", tc.name, ps)
		}
		got, _ := json.Marshal(a.RateByAgeBuckets)
		for _, p := range ps {
			if strings.Contains(p.Field, "RateParentRoom") {
				t.Errorf("%s: a problem on a bucket price: %+v", tc.name, p)
			}
		}
		if HasErrors(ps) || string(got) != tc.want || a.OnePersonRate == nil || *a.OnePersonRate != 3125.6 {
			t.Errorf("%s: buckets %s, want %s; %+v", tc.name, got, tc.want, ps)
		}
	}

	for _, tc := range []struct {
		name    string
		edit    func(d *oxi.RateDetail)
		buckets [][]int
		field   string
	}{
		{"threshold", func(d *oxi.RateDetail) { d.ChildExc2 = "1" }, two, "childExcThreshold2"},
		{"not a number", func(d *oxi.RateDetail) { d.Rate2 = "abc" }, two, "rate2"},
	} {
		x := detail()
		tc.edit(&x.Details[0])
		_, ps := amounts(x, tc.buckets)
		found := false
		for _, p := range ps {
			if p.Severity == SeverityError && strings.HasSuffix(p.Field, "/"+tc.field) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: no error on %s: %+v", tc.name, tc.field, ps)
		}
	}

	// The KIBKK1 detail (advanced base offset, no prices) keeps its free-children count only.
	a, _ = amounts(rateSample(t, "197379736"), nil)
	if got, _ := json.Marshal(a); string(got) != `{"minimumChildrenForFreeStay":1}` {
		t.Errorf("KIBKK1 amounts %s", got)
	}
}

// TestRateBasedOnAmounts (phase 40a): a rate based on another V5 rate is posted with its own
// amounts and a warning that the link is not migrated.
func TestRateBasedOnAmounts(t *testing.T) {
	x := rateSample(t, "197379736")
	x.BaseRateCode = "MVEBO25K-AI"
	_, ps := RatePlanCreate(x, rateGoldenOptions(t))
	if HasErrors(ps) || !hasProblem(ps, SeverityWarning, "baseRateCode") {
		t.Errorf("problems %+v", ps)
	}
}

// TestRateAmountsReadBack (phase 40a): the rate read-back reports a price OPERA Cloud does not
// hold as sent, whatever the order of the age buckets; prices not sent are not compared.
func TestRateAmountsReadBack(t *testing.T) {
	one, two, three := 100.0, 167.0, 56.35
	lo, hi := 2, 12
	// The bucket without ages (no cloud bucket, phase 40i) cannot be matched: not compared.
	want := RateSchedule{Start: "2026-11-01", End: "2026-12-23", RateAmounts: &RateAmounts{OnePersonRate: &one,
		RateByAgeBuckets: []RateAgeBucket{{MinimumAge: &lo, MaximumAge: &hi, RateAmount: &two}, {RateAmount: &three}}}}
	got := CloudSchedule{Start: "2026-11-01", End: "2026-12-23", Amounts: map[string]float64{"onePersonRate": 100, "bucket 2-12": 167, "twoPersonRate": 5}}
	if d := scheduleDiff("s", want, got); len(d) != 0 {
		t.Errorf("same amounts: %v", d)
	}
	got.Amounts = map[string]float64{"onePersonRate": 90}
	d := scheduleDiff("s", want, got)
	if len(d) != 2 || d[0] != "s bucket 2-12 none, sent 167" || d[1] != "s onePersonRate 90, sent 100" {
		t.Errorf("diff %v", d)
	}
}

// TestRateGroupReadBack (phase 40f): a package group sent on a schedule must be read back; one
// OPERA did not keep is reported.
func TestRateGroupReadBack(t *testing.T) {
	want := RateSchedule{Start: "2026-12-01", End: "2026-12-23", RateSchedulePackages: &RatePackages{
		Packages: []RatePackageCode{}, PackageGroups: []RatePackageCode{{Code: "MIG39G"}}}}
	got := CloudSchedule{Start: "2026-12-01", End: "2026-12-23", Groups: []string{"MIG39G"}}
	if d := scheduleDiff("s", want, got); len(d) != 0 {
		t.Errorf("same groups: %v", d)
	}
	got.Groups = nil
	if d := scheduleDiff("s", want, got); len(d) != 1 || d[0] != "s package groups none, sent MIG39G" {
		t.Errorf("diff %v", d)
	}
}

// TestRateOverlaps (phase 40m, user 2026-11-27): a room type with its own line and a shared
// line for the same nights takes the shared line's price; a line that only repeats another
// (that one adds a child price) is left out; any other overlap is an error before posting.
func TestRateOverlaps(t *testing.T) {
	x := rateSample(t, "197379736")
	opt := rateGoldenOptions(t)
	opt.BusinessDate = ""
	if len(x.RoomTypes) < 2 || len(x.Details) == 0 {
		t.Fatalf("sample: %d room types, %d details", len(x.RoomTypes), len(x.Details))
	}
	a, c := x.RoomTypes[0], x.RoomTypes[1]
	line := func(rate1, child2 string, start, end string, rooms ...string) oxi.RateDetail {
		d := x.Details[0]
		d.RoomTypes, d.Rate1, d.Child2ParentRoom, d.Start, d.End = rooms, rate1, child2, start, end
		return d
	}
	run := func(details ...oxi.RateDetail) ([]RateSchedule, []Problem) {
		x.Details = details
		body, ps := RateSchedules(x, opt)
		if body == nil {
			return nil, ps
		}
		return body.RatePlanScheduleList, ps
	}
	warned := func(ps []Problem, text string) bool {
		for _, p := range ps {
			if p.Severity == SeverityWarning && strings.Contains(p.Problem, text) {
				return true
			}
		}
		return false
	}

	// Rule 1: VRIRH M3EBO25K-AI, "SBV, BV" 406.80 and "BV" 383.76 on the same nights.
	got, ps := run(line("406.8", "", "2027-11-01", "2027-12-23", c, a), line("383.76", "", "2027-11-01", "2027-12-23", a))
	if HasErrors(ps) || len(got) != 1 || *got[0].RateAmounts.OnePersonRate != 406.8 || !warned(ps, "sent with that line's price") {
		t.Errorf("shared line: %+v %+v", got, ps)
	}
	// Rule 2: VRIRH M2EBO15K-FB, the same line twice, the second with a child price.
	got, ps = run(line("390.1", "", "2027-11-01", "2027-12-23", a), line("390.1", "83", "2027-11-01", "2027-12-23", a))
	if HasErrors(ps) || len(got) != 1 || len(got[0].RateAmounts.RateByAgeBuckets) == 0 || !warned(ps, "repeats") {
		t.Errorf("repeated line: %+v %+v", got, ps)
	}
	// Different prices for the same room type and nights, no shared line: the hotel decides.
	if _, ps = run(line("390.1", "", "2027-11-01", "2027-12-23", a), line("363.54", "", "2027-11-01", "2027-12-23", a)); !HasErrors(ps) {
		t.Errorf("two prices: no error %+v", ps)
	}
	// Dates that only cross are an error too; following dates and other room types are not.
	if _, ps = run(line("1", "", "2027-11-01", "2027-12-23", a), line("2", "", "2027-12-01", "2028-01-10", a)); !HasErrors(ps) {
		t.Errorf("crossing dates: no error %+v", ps)
	}
	if got, ps = run(line("1", "", "2027-11-01", "2027-12-23", a), line("2", "", "2027-12-24", "2028-01-10", a), line("3", "", "2027-11-01", "2027-12-23", c)); HasErrors(ps) || len(got) != 3 {
		t.Errorf("no overlap: %d schedules %+v", len(got), ps)
	}
	// Other days of the week do not overlap.
	wk, we := line("1", "", "2027-11-01", "2027-12-23", a), line("2", "", "2027-11-01", "2027-12-23", a)
	wk.Saturday, wk.Sunday, we.Monday, we.Tuesday, we.Wednesday, we.Thursday, we.Friday = "0", "0", "0", "0", "0", "0", "0"
	wk.Monday, wk.Tuesday, wk.Wednesday, wk.Thursday, wk.Friday, we.Saturday, we.Sunday = "1", "1", "1", "1", "1", "1", "1"
	if got, ps = run(wk, we); HasErrors(ps) || len(got) != 2 {
		t.Errorf("weekdays and weekend: %d schedules %+v", len(got), ps)
	}
}

// TestRateCodeLength (phase 40m): OPERA Cloud takes at most 12 characters (OPERAWS-PAR01288);
// a longer cloud code is an error before posting, a mapping to a shorter one clears it.
func TestRateCodeLength(t *testing.T) {
	x := rateSample(t, "197379736")
	opt := rateGoldenOptions(t)
	x.Code = "DER3EBO25K-AI"
	if _, ps := RatePlanCreate(x, opt); !hasProblem(ps, SeverityError, "rateCode") {
		t.Errorf("13 characters: %+v", ps)
	}
	x.Code = "DER3EBO25KAI"
	if _, ps := RatePlanCreate(x, opt); hasProblem(ps, SeverityError, "rateCode") {
		t.Errorf("12 characters: %+v", ps)
	}
}

// TestRateRetiredRoomTypes (phase 40h, user 2026-11-26): room types in setting
// retiredRoomTypes are left out of the header (one warning) and of each detail; a detail with
// only retired room types is left out whole (never sent without room types); a retired code
// that OPERA Cloud has is an error; nothing retired is listed for mapping.
func TestRateRetiredRoomTypes(t *testing.T) {
	x := rateSample(t, "197379736")
	opt := rateGoldenOptions(t)
	plan, _ := RatePlanCreate(x, opt)
	sched, _ := RateSchedules(x, opt)
	if plan == nil || sched == nil || len(x.RoomTypes) < 2 || len(x.Details) == 0 {
		t.Fatalf("sample: %d room types, %d details", len(x.RoomTypes), len(x.Details))
	}
	// Two V5 room types the cloud does not have: FBV (header and detail 1 with another room
	// type) and GDN (alone in a new detail).
	x.RoomTypes = append(x.RoomTypes, "FBV")
	x.Details[0].RoomTypes = append(x.Details[0].RoomTypes, "FBV")
	only := x.Details[0]
	only.RoomTypes = []string{"gdn"}
	x.Details = append(x.Details, only)
	opt.RetiredRoomTypes = []string{"FBV", "GDN"}
	seen := map[string]bool{}
	opt.Resolver.Seen = func(file, v5 string) {
		if file == "RoomTypesMapping" {
			seen[v5] = true
		}
	}
	plan2, ps := RatePlanCreate(x, opt)
	sched2, sps := RateSchedules(x, opt)
	ps = append(ps, sps...)
	if HasErrors(ps) || plan2 == nil || sched2 == nil {
		t.Fatalf("problems %+v", ps)
	}
	if len(plan2.RatePlan.RoomTypeList) != len(plan.RatePlan.RoomTypeList) || len(sched2.RatePlanScheduleList) != len(sched.RatePlanScheduleList) {
		t.Errorf("header %d room types (want %d), %d schedules (want %d)", len(plan2.RatePlan.RoomTypeList), len(plan.RatePlan.RoomTypeList),
			len(sched2.RatePlanScheduleList), len(sched.RatePlanScheduleList))
	}
	if got, want := strings.Join(sched2.RatePlanScheduleList[0].RoomTypeList, ","), strings.Join(sched.RatePlanScheduleList[0].RoomTypeList, ","); got != want {
		t.Errorf("detail 1 room types %s, want %s", got, want)
	}
	if !hasProblem(ps, SeverityWarning, "roomTypeList") || seen["FBV"] || seen["GDN"] || seen["gdn"] {
		t.Errorf("warnings %+v; listed for mapping %v", ps, seen)
	}
	found := false
	for _, p := range ps {
		if strings.Contains(p.Problem, "only for retired room types gdn") {
			found = true
		}
	}
	if !found {
		t.Errorf("no warning for the left-out detail: %+v", ps)
	}
	// A retired code the cloud has is an error: the setting must not drop a sold room type.
	opt.RetiredRoomTypes = []string{x.Details[0].RoomTypes[0]}
	if _, ps = RateSchedules(x, opt); !HasErrors(ps) {
		t.Errorf("a live room type was retired without an error: %+v", ps)
	}
}
