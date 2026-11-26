package transform

import (
	"encoding/json"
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
	x.CalculationRule, x.PostingRhythm = "X", "Z"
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

// TestPackageAllDetails: every V5 detail is sent with its own dates, past ones included, with
// no date warning (decisions.md 2026-11-24); a package without any detail is not migrated.
func TestPackageAllDetails(t *testing.T) {
	x := testPackage()
	x.Details = []oxi.PackageDetail{
		{Start: "2019-09-13T00:00:00.000", End: "2020-07-31T00:00:00.000", Price: "92520"},
		{Start: "2020-08-01T00:00:00.000", End: "2029-09-13T19:34:49.000", Price: "0"},
	}
	b, ps := Package(x, packageGoldenOptions(t))
	if HasErrors(ps) || b == nil || len(b.PackageCode.Schedules) != 2 {
		t.Fatalf("got %+v %+v", b, ps)
	}
	want := []PackageTimeSpan{{StartDate: "2019-09-13", EndDate: "2020-07-31"}, {StartDate: "2020-08-01", EndDate: "2029-09-13"}}
	for i, s := range b.PackageCode.Schedules {
		if s.NewTimeSpan != want[i] {
			t.Errorf("schedule %d %+v, want %+v", i+1, s.NewTimeSpan, want[i])
		}
	}
	for _, p := range ps {
		if strings.Contains(p.Field, "Date") {
			t.Errorf("date problem: %+v", p)
		}
	}
	x.Details = nil
	if b, ps = Package(x, packageGoldenOptions(t)); b != nil || HasErrors(ps) || !hasProblem(ps, SeverityWarning, "PackageDetails") {
		t.Errorf("no detail: %+v %+v", b, ps)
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

// TestPackageBuckets (phase 38d, user 2026-11-24): the V5 price is the base entry (Bucket1),
// sent even at 0; bucket2Price and bucket3Price add one entry each, only when present.
func TestPackageBuckets(t *testing.T) {
	for _, tc := range []struct {
		name, b2, b3, want string
		wantErr            bool
	}{
		{"base and bucket 2", "30.8", "", `[{"unitPrice":0},{"bucket":"Bucket2","unitPrice":30.8}]`, false},
		{"base, bucket 2 and 3", "7.5", "4", `[{"unitPrice":0},{"bucket":"Bucket2","unitPrice":7.5},{"bucket":"Bucket3","unitPrice":4}]`, false},
		{"no bucket prices", "", "", `[{"unitPrice":0}]`, false},
		{"bad bucket price", "x", "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := testPackage()
			x.Details = []oxi.PackageDetail{{Start: "2020-08-01T00:00:00.000", End: "2029-09-13T00:00:00.000", Price: "0", Bucket2Price: tc.b2, Bucket3Price: tc.b3}}
			b, ps := Package(x, packageGoldenOptions(t))
			if tc.wantErr {
				if !hasProblem(ps, SeverityError, "PackageDetails/PackageDetail[1]/bucket2Price") {
					t.Errorf("problems %+v", ps)
				}
				return
			}
			if HasErrors(ps) || b == nil {
				t.Fatalf("%+v %+v", b, ps)
			}
			got, _ := json.Marshal(b.PackageCode.Schedules[0].SchedulePrices)
			if string(got) != tc.want {
				t.Errorf("prices %s, want %s", got, tc.want)
			}
		})
	}
}

// TestPackageInactiveOnly (phase 39d): a package whose details came from its inactive rows is
// created from them, each with its bucket prices, and says so in a warning.
func TestPackageInactiveOnly(t *testing.T) {
	x := testPackage()
	x.Details = []oxi.PackageDetail{
		{Start: "2021-12-24T00:00:00.000", End: "2021-12-24T00:00:00.000", Price: "0", Bucket2Price: "42.68"},
		{Start: "2021-12-25T00:00:00.000", End: "2030-09-21T00:00:00.000", Price: "0"},
	}
	x.FromInactive = true
	b, ps := Package(x, packageGoldenOptions(t))
	if HasErrors(ps) || b == nil || len(b.PackageCode.Schedules) != 2 || len(b.PackageCode.Schedules[0].SchedulePrices) != 2 {
		t.Fatalf("got %+v %+v", b, ps)
	}
	if !hasProblem(ps, SeverityWarning, "InactivePackageDetails") {
		t.Errorf("no warning: %+v", ps)
	}
	x.FromInactive = false
	if _, ps = Package(x, packageGoldenOptions(t)); hasProblem(ps, SeverityWarning, "InactivePackageDetails") {
		t.Errorf("warning without inactive rows: %+v", ps)
	}
}
