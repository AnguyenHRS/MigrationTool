package transform

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"oxi2ohip/internal/oxi"
)

// TestNegotiatedRates (phase 17g): both V5 lists are read once; the rate code goes through
// RatePlanMapping or a rate plan the tool made; an unmapped code or a link that ended before
// the business date is a warning and the link is left out; an unmapped commission is left
// out of its link.
func TestNegotiatedRates(t *testing.T) {
	p := guest()
	gcore := oxi.NegotiatedRate{Resort: "OGP", RateCode: "GCORE", BeginDate: "2022-10-19", EndDate: "2026-12-31", CommissionPlanCode: "ZZ%"}
	p.NegotiatedRates = []oxi.NegotiatedRate{
		gcore,
		{Resort: "OGP", RateCode: "NEWNEG", BeginDate: "2025-01-01"},                        // open end, made by the tool
		{Resort: "OGP", RateCode: "NOSUCH", BeginDate: "2025-01-01", EndDate: "2026-12-31"}, // unmapped
		{Resort: "OGP", RateCode: "GCORE", BeginDate: "2020-01-01", EndDate: "2024-12-31"},  // ended
	}
	p.MfNegotiatedRates = []oxi.NegotiatedRate{gcore} // the same link again
	opt := withFile(t, goldenOptions(t), "RatePlanMapping", "DEFAULT", `{"AACB": ["GCORE"]}`)
	opt.BusinessDate = "2025-11-20"
	created := func(v5 string) string { return map[string]string{"NEWNEG": "NEWNEG"}[v5] }
	links, ps := NegotiatedRates(p, opt, created)
	want := []NegotiatedLink{
		{RatePlan: "AACB", Start: "2022-10-19", End: "2026-12-31"},
		{RatePlan: "NEWNEG", Start: "2025-01-01"},
	}
	if !reflect.DeepEqual(links, want) {
		t.Errorf("links = %+v, want %+v", links, want)
	}
	if HasErrors(ps) {
		t.Errorf("no negotiated-rate problem may block the profile: %+v", ps)
	}
	for _, field := range []string{
		"ResortNegotiatedRates/NegotiatedRate[1]/commissionPlanCode",
		"ResortNegotiatedRates/NegotiatedRate[3]/rateCode",
		"ResortNegotiatedRates/NegotiatedRate[4]/rateEndDate",
	} {
		if pr := findProblem(ps, field); pr == nil || pr.Severity != SeverityWarning {
			t.Errorf("want a warning on %s: %+v", field, ps)
		}
	}

	got := string(encode(t, NewNegotiatedRatesBody("7832585", append(want, NegotiatedLink{RatePlan: "AACB", Start: "2027-01-01", End: "2027-12-31", Commission: "10"}))))
	if strings.Count(got, `"ratePlanCode"`) != 2 || strings.Count(got, `"newTimeSpan"`) != 3 || !strings.Contains(got, `"commissionCode": "10"`) || !strings.Contains(got, `"id": "7832585"`) {
		t.Errorf("one entry per rate plan, one period per link:\n%s", got)
	}
}

// TestNegotiatedRatesBodyInSpec: the postNegotiatedRates body uses only keys of rtp.json's
// negotiatedRates definition, in sorted order.
func TestNegotiatedRatesBodyInSpec(t *testing.T) {
	spec := loadSpec(t, "rtp")
	got := encode(t, NewNegotiatedRatesBody("1", []NegotiatedLink{{RatePlan: "R", Start: "2026-01-01", End: "2026-12-31", Commission: "10"}}))
	var v any
	if err := json.Unmarshal(got, &v); err != nil {
		t.Fatal(err)
	}
	if bad := spec.unknownKeys("negotiatedRates", v, &schema{Ref: "#/definitions/negotiatedRates"}); len(bad) > 0 {
		t.Errorf("keys not in the spec: %v", bad)
	}
	if sorted := encode(t, v); string(sorted) != string(got) {
		t.Errorf("struct field order is not sorted:\n%s", got)
	}
}
