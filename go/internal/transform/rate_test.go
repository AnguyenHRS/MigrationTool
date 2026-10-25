package transform

import (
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
	opt.BusinessDate = "2025-11-20"
	plan, ps = RatePlanCreate(x, opt)
	if d := plan.RatePlan.PrimaryDetails; d.StartSellDate != "2025-11-20" || d.EndSellDate != "2026-12-31" ||
		len(ps) != 1 || ps[0].Field != "startSell" || ps[0].Severity != SeverityWarning {
		t.Errorf("business date: %+v %+v", d, ps)
	}
}
