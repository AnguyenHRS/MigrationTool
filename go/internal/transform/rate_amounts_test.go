package transform

import (
	"encoding/json"
	"strings"
	"testing"
)

func f64(v float64) *float64 { return &v }

// TestRateScheduleAmounts: phase 40a. A V5 detail's own prices go to rateAmounts
// (decisions.md 2026-11-26); 0 is a price; a detail without prices sends none.
func TestRateScheduleAmounts(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		r1, r2, r3, r4, r5, extra, fc string
		want                          string // rateAmounts JSON, "" = none
	}{
		{name: "none", want: ""},
		{name: "two persons and extra", r1: "999", r2: "999", extra: "80",
			want: `{"extraPersonRate":80,"onePersonRate":999,"twoPersonRate":999}`},
		{name: "zero is a price", r1: "0", r2: "0", want: `{"onePersonRate":0,"twoPersonRate":0}`},
		{name: "five persons, free child", r1: "100", r2: "110.5", r3: "120", r4: "130", r5: "140", extra: "110", fc: "1",
			want: `{"extraPersonRate":110,"fivePersonRate":140,"fourPersonRate":130,"minimumChildrenForFreeStay":1,"onePersonRate":100,"threePersonRate":120,"twoPersonRate":110.5}`},
		{name: "free child only", fc: "2", want: `{"minimumChildrenForFreeStay":2}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := rateSample(t, "197379736")
			d := &x.Details[0]
			d.Rate1, d.Rate2, d.Rate3, d.Rate4, d.Rate5, d.ExtraBed, d.FreeChildren = tc.r1, tc.r2, tc.r3, tc.r4, tc.r5, tc.extra, tc.fc
			body, ps := RateSchedules(x, rateGoldenOptions(t))
			if HasErrors(ps) || body == nil {
				t.Fatalf("problems %+v", ps)
			}
			got := ""
			if a := body.RatePlanScheduleList[0].RateAmounts; a != nil {
				b, _ := json.Marshal(a)
				got = string(b)
			}
			if got != tc.want {
				t.Errorf("rateAmounts %s, want %s", got, tc.want)
			}
		})
	}
}

func TestRateScheduleAmountBad(t *testing.T) {
	x := rateSample(t, "197379736")
	x.Details[0].Rate1, x.Details[0].ExtraBed = "abc", "80"
	body, ps := RateSchedules(x, rateGoldenOptions(t))
	var found bool
	for _, p := range ps {
		if p.Severity == SeverityError && p.Field == "RateDetails/RateDetail[1]/rate1" {
			found = true
		}
	}
	if !found {
		t.Errorf("no error for a bad rate1: %+v", ps)
	}
	if body != nil {
		if a := body.RatePlanScheduleList[0].RateAmounts; a == nil || a.OnePersonRate != nil || *a.ExtraPersonRate != 80 {
			t.Errorf("amounts %+v", a)
		}
	}
}

// TestRateScheduleAmountsWithBase: a detail on an advanced base sends both its prices and its
// offset (user, 2026-11-26).
func TestRateScheduleAmountsWithBase(t *testing.T) {
	x := rateSample(t, "197379736") // on DAILY, offset 0 F
	x.Details[0].Rate1 = "500"
	body, ps := RateSchedules(x, rateGoldenOptions(t))
	if HasErrors(ps) || body == nil {
		t.Fatalf("problems %+v", ps)
	}
	s := body.RatePlanScheduleList[0]
	if s.AdvancedDailyBaseRatePlanCode != "DAILY" || s.AdvancedBaseRateOffset == nil || s.RateAmounts == nil || *s.RateAmounts.OnePersonRate != 500 {
		t.Errorf("schedule %+v amounts %+v", s, s.RateAmounts)
	}
}

// TestRateHeaderOccupancySource: minOccupancy/maxOccupancy go to controls.sell, sourceCode
// through SourceCodesMapping to classifications; an unmapped source is an error, never "".
func TestRateHeaderOccupancySource(t *testing.T) {
	x := rateSample(t, "197379736")
	x.MinOccupancy, x.MaxOccupancy, x.SourceCode = "1", "3", "VOI"
	plan, ps := RatePlanCreate(x, rateGoldenOptions(t))
	if HasErrors(ps) || plan == nil {
		t.Fatalf("problems %+v", ps)
	}
	p := plan.RatePlan
	if *p.Controls.Sell.MinimumOccupancy != 1 || *p.Controls.Sell.MaximumOccupancy != 3 || p.Classifications.SourceCode != "VOI" {
		t.Errorf("sell %+v classifications %+v", p.Controls.Sell, p.Classifications)
	}
	// Without length of stay the occupancy alone still makes controls.sell.
	x.MinLOS, x.MaxLOS = "", ""
	plan, _ = RatePlanCreate(x, rateGoldenOptions(t))
	if s := plan.RatePlan.Controls.Sell; s == nil || s.MinimumLengthOfStay != nil || *s.MaximumOccupancy != 3 {
		t.Errorf("sell %+v", s)
	}

	x.SourceCode = "NOSUCHSRC"
	plan, ps = RatePlanCreate(x, rateGoldenOptions(t))
	var found bool
	for _, p := range ps {
		if p.Severity == SeverityError && p.Field == "sourceCode" {
			found = true
		}
	}
	if !found {
		t.Errorf("no error for an unmapped source code: %+v", ps)
	}
	assertNoEmptyValues(t, encode(t, plan))
}

func TestRateNotMigratedNamesBaseOffsets(t *testing.T) {
	var all string
	for k := range RateNotMigrated {
		all += k + ","
	}
	for _, f := range []string{"bbarBaseAmount", "bbarBaseFltPct", "bbarBaseRounding", "rodBaseFltPct", "rodBaseRounding", "dbaseFltPct", "dbaseRounding"} {
		if !strings.Contains(all, f) {
			t.Errorf("RateNotMigrated does not name %s", f)
		}
	}
}

// TestScheduleDiffAmounts: the read-back names a sent amount the cloud does not hold; an
// amount not sent is not compared.
func TestScheduleDiffAmounts(t *testing.T) {
	want := RateSchedule{Start: "2026-01-01", End: "2026-12-31",
		RateAmounts: &RateAmounts{OnePersonRate: f64(999), TwoPersonRate: f64(0), ExtraPersonRate: f64(80)}}
	got := CloudSchedule{Start: "2026-01-01", End: "2026-12-31",
		Amounts: map[string]float64{"onePersonRate": 900, "extraPersonRate": 80, "threePersonRate": 5}}
	diff := strings.Join(scheduleDiff("schedule 1", want, got), "; ")
	if diff != "schedule 1 onePersonRate 900, sent 999; schedule 1 twoPersonRate none, sent 0" {
		t.Errorf("diff %q", diff)
	}
	got.Amounts = map[string]float64{"onePersonRate": 999, "twoPersonRate": 0, "extraPersonRate": 80}
	if d := scheduleDiff("schedule 1", want, got); len(d) != 0 {
		t.Errorf("same amounts differ: %q", d)
	}
}

// TestRateUpdatePutCarriesAmounts: a paired schedule's update body sends the V5 amounts.
func TestRateUpdatePutCarriesAmounts(t *testing.T) {
	v5 := &RateSchedulesBody{HotelID: "H", RatePlanCode: "TCB40", RatePlanScheduleList: []RateSchedule{{
		Start: "2026-01-01", End: "2026-12-31", RoomTypeList: []string{"DXKB"},
		RateAmounts: &RateAmounts{OnePersonRate: f64(999)}}}}
	cloud := []CloudSchedule{{ID: "77", Start: "2026-01-01", End: "2026-12-31", RoomTypes: []string{"DXKB"},
		Amounts: map[string]float64{"onePersonRate": 900}}}
	put, _, _ := RateScheduleUpdate(v5, cloud, "")
	if put == nil || len(put.RatePlanScheduleList) != 1 {
		t.Fatalf("put %+v", put)
	}
	b, _ := json.Marshal(put)
	if !strings.Contains(string(b), `"rateAmounts":{"onePersonRate":999}`) || !strings.Contains(string(b), `"id":"77"`) {
		t.Errorf("put body %s", b)
	}
}
