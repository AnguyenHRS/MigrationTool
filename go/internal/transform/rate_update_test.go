package transform

import (
	"encoding/json"
	"strings"
	"testing"
)

func sched(start, end string) RateSchedule {
	return RateSchedule{Start: start, End: end, Monday: true, Sunday: true, RoomTypeList: []string{"PM"}}
}

func v5Body(list ...RateSchedule) *RateSchedulesBody {
	return &RateSchedulesBody{HotelID: "H", RatePlanCode: "BNB", RatePlanScheduleList: list}
}

// TestRateScheduleUpdatePairing: same dates first, then start order; an extra V5 detail is
// added, a cloud schedule V5 no longer has is left with a warning, a past one is never touched,
// and a start moved to the business date keeps the cloud start.
func TestRateScheduleUpdatePairing(t *testing.T) {
	tests := []struct {
		name     string
		v5       []RateSchedule
		cloud    []CloudSchedule
		business string
		put      map[string]string // cloud id -> start..end sent
		post     []string          // start..end added
		warn     int
		err      bool
	}{
		{name: "same dates",
			v5:    []RateSchedule{sched("2027-01-01", "2027-12-31"), sched("2026-01-01", "2026-12-31")},
			cloud: []CloudSchedule{{ID: "1", Start: "2026-01-01", End: "2026-12-31"}, {ID: "2", Start: "2027-01-01", End: "2027-12-31"}},
			put:   map[string]string{"1": "2026-01-01..2026-12-31", "2": "2027-01-01..2027-12-31"}},
		{name: "moved dates paired by order",
			v5:    []RateSchedule{sched("2026-02-01", "2026-12-31"), sched("2027-01-01", "2027-06-30")},
			cloud: []CloudSchedule{{ID: "2", Start: "2027-01-01", End: "2027-12-31"}, {ID: "1", Start: "2026-01-01", End: "2026-12-31"}},
			put:   map[string]string{"1": "2026-02-01..2026-12-31", "2": "2027-01-01..2027-06-30"}},
		{name: "exact first, then order",
			v5:    []RateSchedule{sched("2026-01-01", "2026-06-30"), sched("2026-07-01", "2026-12-31")},
			cloud: []CloudSchedule{{ID: "1", Start: "2026-01-01", End: "2026-05-31"}, {ID: "2", Start: "2026-07-01", End: "2026-12-31"}},
			put:   map[string]string{"1": "2026-01-01..2026-06-30", "2": "2026-07-01..2026-12-31"}},
		{name: "extra V5 detail added",
			v5:    []RateSchedule{sched("2026-01-01", "2026-12-31"), sched("2027-01-01", "2027-12-31")},
			cloud: []CloudSchedule{{ID: "1", Start: "2026-01-01", End: "2026-12-31"}},
			put:   map[string]string{"1": "2026-01-01..2026-12-31"}, post: []string{"2027-01-01..2027-12-31"}},
		{name: "cloud leftover warned",
			v5:    []RateSchedule{sched("2026-01-01", "2026-12-31")},
			cloud: []CloudSchedule{{ID: "1", Start: "2026-01-01", End: "2026-12-31"}, {ID: "2", Start: "2027-01-01", End: "2027-12-31"}},
			put:   map[string]string{"1": "2026-01-01..2026-12-31"}, warn: 1},
		{name: "past cloud schedule untouched, clipped start kept",
			business: "2025-11-20",
			v5:       []RateSchedule{sched("2025-11-20", "2026-12-31")},
			cloud:    []CloudSchedule{{ID: "9", Start: "2024-01-01", End: "2024-12-31"}, {ID: "1", Start: "2025-11-01", End: "2026-12-31"}},
			put:      map[string]string{"1": "2025-11-01..2026-12-31"}},
		{name: "schedule without id",
			v5:    []RateSchedule{sched("2026-01-01", "2026-12-31")},
			cloud: []CloudSchedule{{Start: "2026-01-01", End: "2026-12-31"}},
			post:  []string{"2026-01-01..2026-12-31"}, err: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			put, post, ps := RateScheduleUpdate(v5Body(tc.v5...), tc.cloud, tc.business)
			got := map[string]string{}
			if put != nil {
				if put.RatePlanCode != "BNB" || put.HotelID != "H" {
					t.Errorf("put header %+v", put)
				}
				for _, c := range put.RatePlanScheduleList {
					if c.RatePlanScheduleID.Type != "RateSetId" {
						t.Errorf("id type %q", c.RatePlanScheduleID.Type)
					}
					got[c.RatePlanScheduleID.ID] = c.RatePlanScheduleDetail.Start + ".." + c.RatePlanScheduleDetail.End
				}
			}
			if len(got) != len(tc.put) {
				t.Errorf("put %v, want %v", got, tc.put)
			}
			for id, want := range tc.put {
				if got[id] != want {
					t.Errorf("put %s = %q, want %q", id, got[id], want)
				}
			}
			var added []string
			if post != nil {
				for _, s := range post.RatePlanScheduleList {
					added = append(added, s.Start+".."+s.End)
				}
			}
			if strings.Join(added, ",") != strings.Join(tc.post, ",") {
				t.Errorf("post %v, want %v", added, tc.post)
			}
			warn := 0
			for _, p := range ps {
				if p.Severity == SeverityWarning {
					warn++
				}
			}
			if warn != tc.warn || HasErrors(ps) != tc.err {
				t.Errorf("problems %+v", ps)
			}
		})
	}
}

// TestRateUpdateBodyInSpec: the putRatePlanSchedules body (definition ratePlanSchedules) has only spec keys, in sorted order.
func TestRateUpdateBodyInSpec(t *testing.T) {
	spec := loadSpec(t, "rtp")
	off := 150.0
	s := sched("2026-01-01", "2026-12-31")
	s.AdvancedDailyBaseRatePlanCode = "DAILY"
	s.AdvancedBaseRateOffset = &RateOffset{FlatOrPercentage: "Flat", Offset: &off}
	s.RateSchedulePackages = &RatePackages{Packages: []RatePackageCode{{Code: "BF"}}}
	n := 1
	s.RateAmounts = &RateAmounts{MinimumChildrenForFreeStay: &n}
	zero := 0.0
	put, _, _ := RateScheduleUpdate(v5Body(s), []CloudSchedule{{ID: "1", Start: "2026-01-01", End: "2026-12-31", Base: "DAILY",
		RoomTypes: []string{"PM"}, Offset: &zero, FlatOrPct: "F", Packages: []string{"BF"}, Weekdays: map[string]bool{"monday": true}}}, "")
	if d := put.RatePlanScheduleList[0].RatePlanScheduleDetail; d.RateSchedulePackages != nil || d.AdvancedBaseRateOffset == nil {
		t.Errorf("put detail %+v", d)
	}
	got := encode(t, put)
	var v any
	if err := json.Unmarshal(got, &v); err != nil {
		t.Fatal(err)
	}
	if bad := spec.unknownKeys("ratePlanSchedules", v, &schema{Ref: "#/definitions/ratePlanSchedules"}); len(bad) > 0 {
		t.Errorf("keys not in the spec: %v", bad)
	}
	if sorted := encode(t, v); string(sorted) != string(got) {
		t.Errorf("struct field order is not sorted:\n%s", got)
	}
}

// TestCheckRateUpdate: the read-back names a header field, a changed schedule and an added one
// that OPERA did not keep.
func TestCheckRateUpdate(t *testing.T) {
	plan := &RatePlanBody{RatePlan: RatePlan{RatePlanCode: "BNB", PrimaryDetails: RatePrimaryDetails{StartSellDate: "2025-01-01"},
		TransactionDetails: &RateTransaction{CurrencyCode: "THB"}}}
	s := sched("2026-01-01", "2026-12-31")
	s.AdvancedDailyBaseRatePlanCode = "DAILY"
	put := &PutRateSchedulesBody{RatePlanScheduleList: []RateScheduleChange{{RatePlanScheduleDetail: s, RatePlanScheduleID: RateScheduleID{ID: "1", Type: "RateSetId"}}}}
	post := v5Body(sched("2027-01-01", "2027-12-31"))
	days := map[string]bool{"monday": true, "sunday": true}
	good := CloudRatePlan{StartSell: "2025-01-01", CurrencyCode: "THB", Schedules: []CloudSchedule{
		{ID: "1", Start: "2026-01-01", End: "2026-12-31", RoomTypes: []string{"PM"}, Base: "DAILY", Weekdays: days},
		{ID: "2", Start: "2027-01-01", End: "2027-12-31", RoomTypes: []string{"PM"}, Weekdays: days}}}
	if diff := CheckRateUpdate(plan, put, post, good); len(diff) != 0 {
		t.Errorf("good read-back: %v", diff)
	}
	bad := good
	bad.CurrencyCode = "USD"
	bad.Schedules = []CloudSchedule{{ID: "1", Start: "2026-01-01", End: "2026-12-31", RoomTypes: []string{"PM"}, Base: "DAILY",
		Weekdays: map[string]bool{"monday": true}}}
	diff := strings.Join(CheckRateUpdate(plan, put, post, bad), "; ")
	for _, want := range []string{"currencyCode USD, sent THB", "schedule 1 sunday differs", "added schedule 2027-01-01 to 2027-12-31 not found"} {
		if !strings.Contains(diff, want) {
			t.Errorf("diff %q lacks %q", diff, want)
		}
	}
}

// TestRateScheduleUpdatePackages: a changed schedule is sent without packages (OPERA Cloud
// drops them on putRatePlanSchedules, UAT 2026-11-03); a difference between V5 and the cloud
// is a warning, and an added schedule keeps its packages, which the read-back compares.
func TestRateScheduleUpdatePackages(t *testing.T) {
	withBF := sched("2026-01-01", "2026-12-31")
	withBF.RateSchedulePackages = &RatePackages{Packages: []RatePackageCode{{Code: "BF"}}}
	added := sched("2027-01-01", "2027-12-31")
	added.RateSchedulePackages = &RatePackages{Packages: []RatePackageCode{{Code: "BF"}}}
	for _, tc := range []struct {
		cloud []string
		warn  bool
	}{{cloud: []string{"BF"}}, {cloud: nil, warn: true}, {cloud: []string{"BF", "LUNCH"}, warn: true}} {
		put, post, ps := RateScheduleUpdate(v5Body(withBF, added), []CloudSchedule{{ID: "1", Start: "2026-01-01", End: "2026-12-31", Packages: tc.cloud}}, "")
		if put.RatePlanScheduleList[0].RatePlanScheduleDetail.RateSchedulePackages != nil {
			t.Errorf("cloud %v: packages sent in the PUT", tc.cloud)
		}
		if post == nil || post.RatePlanScheduleList[0].RateSchedulePackages == nil {
			t.Errorf("cloud %v: added schedule lost its packages", tc.cloud)
		}
		warned := false
		for _, p := range ps {
			warned = warned || (p.Severity == SeverityWarning && strings.Contains(p.Problem, "does not send schedule packages"))
		}
		if warned != tc.warn {
			t.Errorf("cloud %v: warning %v, want %v (%+v)", tc.cloud, warned, tc.warn, ps)
		}
		// Read-back: the changed schedule's packages are not compared, the added one's are.
		got := CloudRatePlan{Schedules: []CloudSchedule{{ID: "1", Start: "2026-01-01", End: "2026-12-31", RoomTypes: []string{"PM"}},
			{ID: "2", Start: "2027-01-01", End: "2027-12-31", RoomTypes: []string{"PM"}}}}
		if diff := strings.Join(CheckRateUpdate(nil, put, post, got), ";"); diff != "added schedule 2027-01-01 packages none, sent BF" {
			t.Errorf("cloud %v: diff %q", tc.cloud, diff)
		}
	}
}
