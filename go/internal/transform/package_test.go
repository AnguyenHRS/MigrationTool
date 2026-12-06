package transform

import (
	"strings"
	"testing"

	"oxi2ohip/internal/oxi"
)

// testPackage is a flat-rate package with one detail and codes the golden catalogue knows.
func testPackage() *oxi.Package {
	return &oxi.Package{
		Code: "BF", HotelCode: "EH", Element: "ELEMENT", CalculationRule: "F", PostingRhythm: "D",
		AddToRateMode: "INCLUDE", AddToRate: "0", PrintSeparately: "0", TransactionCode: "2006",
		TaxIncluded: "0", CurrencyCode: "VND", Description: "Breakfast",
		Details: []oxi.PackageDetail{{Start: "2023-01-01T00:00:00.000", End: "2033-01-01T00:00:00.000", Price: "100"}},
	}
}

func hasProblem(ps []Problem, severity, field string) bool {
	for _, p := range ps {
		if p.Severity == severity && p.Field == field {
			return true
		}
	}
	return false
}

func TestPackageEnums(t *testing.T) {
	opt := packageGoldenOptions(t)
	for _, tc := range []struct{ rule, rhythm, wantRule, wantRhythm string }{
		{"F", "D", "FlatRate", "EveryNight"},
		{"P", "A", "PerPerson", "ArrivalNight"},
		{"A", "D", "PerAdult", "EveryNight"},
		{"C", "D", "PerChild", "EveryNight"},
		{"R", "A", "PerRoom", "ArrivalNight"},
	} {
		x := testPackage()
		x.CalculationRule, x.PostingRhythm = tc.rule, tc.rhythm
		b, ps := Package(x, opt)
		if HasErrors(ps) || b == nil {
			t.Fatalf("%s/%s: %+v", tc.rule, tc.rhythm, ps)
		}
		a := b.PackageCode.Header.PostingAttributes
		if a.PriceCalculationRule != tc.wantRule || a.PostingRhythm.Type != tc.wantRhythm {
			t.Errorf("%s/%s: got %s/%s", tc.rule, tc.rhythm, a.PriceCalculationRule, a.PostingRhythm.Type)
		}
	}
	// A letter no sample has shown is an error, never a guess.
	x := testPackage()
	x.CalculationRule, x.PostingRhythm = "X", "L"
	b, ps := Package(x, opt)
	if !hasProblem(ps, SeverityError, "@calculationRule") || !hasProblem(ps, SeverityError, "@postingRhythm") {
		t.Errorf("problems: %+v", ps)
	}
	if a := b.PackageCode.Header.PostingAttributes; a.PriceCalculationRule != "" || a.PostingRhythm != nil {
		t.Errorf("unknown letters sent: %+v", a)
	}
}

// TestPackageUnmappedCode: known bug 1. An unmapped transaction code is an error and the code
// is left out, never sent as "".
func TestPackageUnmappedCode(t *testing.T) {
	x := testPackage()
	x.TransactionCode, x.AlternateCodes = "NOPE", []string{"2000", "NOPE2", "2000"}
	b, ps := Package(x, packageGoldenOptions(t))
	if !hasProblem(ps, SeverityError, "departmentCode") || !hasProblem(ps, SeverityError, "alternateDepartmentCodes[2]") {
		t.Errorf("problems: %+v", ps)
	}
	r := b.PackageCode.Header.TransactionDetails.PackagePostingRules
	if r.TransactionCode != nil || len(r.AlternateCodesList) != 1 || r.AlternateCodesList[0].Code != "2000" {
		t.Errorf("rules: %+v", r)
	}
	assertNoEmptyValues(t, encode(t, b))
}

// TestPackageAddToRateMode: the V5 flags are sent as they are, which is the encoding OPERA
// Cloud stores for each mode (decisions.md 2026-11-30); addToRateMode itself is never sent and
// only warns when it disagrees with the flags.
func TestPackageAddToRateMode(t *testing.T) {
	opt := packageGoldenOptions(t)
	for _, tc := range []struct {
		mode, add, sep   string
		wantAdd, wantSep bool
		warn             bool
	}{
		{"INCLUDE", "0", "0", false, false, false},
		{"COMBINED", "1", "0", true, false, false},
		{"SEPARATE", "0", "1", false, true, false},
		{"separate", "0", "1", false, true, false},
		// The flags win over a mode that disagrees, or one no sample has shown.
		{"SEPARATE", "1", "1", true, true, true},
		{"INCLUDE", "1", "0", true, false, true},
		{"OTHER", "0", "1", false, true, true},
		{"", "1", "0", true, false, false},
	} {
		x := testPackage()
		x.AddToRateMode, x.AddToRate, x.PrintSeparately = tc.mode, tc.add, tc.sep
		b, ps := Package(x, opt)
		if HasErrors(ps) || b == nil {
			t.Fatalf("%s %s/%s: %+v", tc.mode, tc.add, tc.sep, ps)
		}
		a := b.PackageCode.Header.PostingAttributes
		if a.AddToRate == nil || *a.AddToRate != tc.wantAdd || a.PrintSeparateLine == nil || *a.PrintSeparateLine != tc.wantSep {
			t.Errorf("%s %s/%s: addToRate %v, printSeparateLine %v", tc.mode, tc.add, tc.sep, a.AddToRate, a.PrintSeparateLine)
		}
		if got := hasProblem(ps, SeverityWarning, "@addToRateMode"); got != tc.warn {
			t.Errorf("%s %s/%s: warning %v, want %v (%+v)", tc.mode, tc.add, tc.sep, got, tc.warn, ps)
		}
		if body := string(encode(t, b)); strings.Contains(body, "addToRateMode") {
			t.Errorf("%s: addToRateMode sent: %s", tc.mode, body)
		}
	}
}

func TestPackageTaxType(t *testing.T) {
	x := testPackage()
	x.TaxIncluded, x.OverageCode, x.OverageTaxIncluded, x.ProfitCode = "1", "9029", "0", "7701"
	b, ps := Package(x, packageGoldenOptions(t))
	if HasErrors(ps) {
		t.Fatalf("problems: %+v", ps)
	}
	r := b.PackageCode.Header.TransactionDetails.PackagePostingRules
	if r.TransactionCode.Type != "Inclusive" || r.OverageCode.Type != "Exclusive" || r.ProfitCode.Type != "" {
		t.Errorf("rules: %+v %+v %+v", r.TransactionCode, r.OverageCode, r.ProfitCode)
	}
}

// TestPackageBusinessDate: details ending before the business date are left out, earlier
// starts move to it, both with warnings (decisions.md 2026-10-25); offline the dates stay.
func TestPackageBusinessDate(t *testing.T) {
	x := testPackage()
	x.Details = []oxi.PackageDetail{
		{Start: "2020-11-03T00:00:00.000", End: "2020-11-30T00:00:00.000", Price: "92520"},
		{Start: "2020-12-01T00:00:00.000", End: "2030-11-03T00:00:00.000", Price: "0"},
	}
	opt := packageGoldenOptions(t)
	b, ps := Package(x, opt)
	if HasErrors(ps) || len(b.PackageCode.Schedules) != 2 || b.PackageCode.Schedules[0].NewTimeSpan.StartDate != "2020-11-03" {
		t.Fatalf("offline: %+v %+v", b, ps)
	}
	opt.BusinessDate = "2025-11-20"
	b, ps = Package(x, opt)
	if HasErrors(ps) || len(b.PackageCode.Schedules) != 1 {
		t.Fatalf("with business date: %+v %+v", b, ps)
	}
	if s := b.PackageCode.Schedules[0].NewTimeSpan; s.StartDate != "2025-11-20" || s.EndDate != "2030-11-03" {
		t.Errorf("schedule %+v", s)
	}
	if !hasProblem(ps, SeverityWarning, "PackageDetails/PackageDetail[1]/endDate") || !hasProblem(ps, SeverityWarning, "PackageDetails/PackageDetail[2]/startDate") {
		t.Errorf("problems: %+v", ps)
	}
	// Nothing left: no body, one warning.
	opt.BusinessDate = "2031-01-01"
	if b, ps = Package(x, opt); b != nil || HasErrors(ps) || !hasProblem(ps, SeverityWarning, "PackageDetails") {
		t.Errorf("all past: %+v %+v", b, ps)
	}
}

func TestPackageChecks(t *testing.T) {
	opt := packageGoldenOptions(t)
	for _, tc := range []struct {
		name, severity, field string
		edit                  func(*oxi.Package)
	}{
		{"group", SeverityError, "@packageElement", func(x *oxi.Package) { x.Element = "GROUP" }},
		{"inventory", SeverityError, "hasInvItems", func(x *oxi.Package) { x.HasInventoryItems = "1" }},
		{"short text", SeverityError, "shortDescription", func(x *oxi.Package) { x.ShortDescription = strings.Repeat("x", 41) }},
		{"no price", SeverityError, "PackageDetails/PackageDetail[1]/price", func(x *oxi.Package) { x.Details[0].Price = "" }},
		{"reversed", SeverityError, "PackageDetails/PackageDetail[1]/endDate", func(x *oxi.Package) { x.Details[0].End = "2022-01-01" }},
		{"mode", SeverityWarning, "@addToRateMode", func(x *oxi.Package) { x.AddToRateMode = "COMBINED" }},
		{"forecast", SeverityError, "forecastGroup", func(x *oxi.Package) { x.ForecastGroup = "BKF" }},
	} {
		x := testPackage()
		tc.edit(x)
		o := opt
		o.ForecastGroups = map[string]bool{"DIN": true}
		if _, ps := Package(x, o); !hasProblem(ps, tc.severity, tc.field) {
			t.Errorf("%s: problems %+v", tc.name, ps)
		}
	}
	// Offline (no forecast group list) the group is sent unchanged.
	x := testPackage()
	x.ForecastGroup = "BKF"
	if b, ps := Package(x, opt); HasErrors(ps) || b.PackageCode.Header.PrimaryDetails.ForecastGroup != "BKF" {
		t.Errorf("offline forecast group: %+v", ps)
	}
}

// TestPackageTargetCode: a PackageProductMapping entry wins, else the V5 code itself (never a
// default value).
func TestPackageTargetCode(t *testing.T) {
	res := packageGoldenOptions(t).Resolver
	for v5, want := range map[string]string{"BEV-1A": "TAX-IAN", "MP": "MP"} {
		if got, err := PackageTargetCode(res, v5); err != nil || got != want {
			t.Errorf("%s: got %q, %v, want %q", v5, got, err, want)
		}
	}
}
