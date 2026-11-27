package transform

import (
	"strings"
	"testing"

	"oxi2ohip/internal/oxi"
)

// segRate is one V5 rate period of one night from start, set as the test needs.
func segRate(start, amount string, set func(*oxi.Rate)) oxi.Rate {
	r := oxi.Rate{
		Amount:   &oxi.Amount{CurrencyCode: "MYR", ValueNum: amount},
		TimeSpan: &oxi.TimeSpan{StartTime: start + "T00:00:00.000", NumberOfTimeUnits: "1"},
		Adults:   "2", Children: "0", RateRoomType: "SUAT",
	}
	if set != nil {
		set(&r)
	}
	return r
}

// segStay is minimalReservation on 2026-06-30 for len(rates) nights, one plan with these rates.
func segStay(rates ...oxi.Rate) *oxi.Reservation {
	x := minimalReservation()
	rs := &x.RoomStays[0]
	rs.TimeSpan.NumberOfTimeUnits = itoa(len(rates))
	rs.RatePlans[0].Rates = rates
	return x
}

func itoa(n int) string { return string(rune('0' + n)) }

func market(c string) func(*oxi.Rate) { return func(r *oxi.Rate) { r.MarketCode = c } }

// resolvedCodes gives the cloud market and source of plain reservations on these V5 codes.
func resolvedCodes(t *testing.T, opt ReservationOptions, mkt, src string) (string, string) {
	t.Helper()
	x := minimalReservation()
	x.RoomStays[0].MarketSegmentCode, x.RoomStays[0].SourceCode = mkt, src
	b, ps := Reservation(x, opt)
	if HasErrors(ps) {
		t.Fatalf("%s/%s: %+v", mkt, src, ps)
	}
	rr := resItem(t, b).RoomStay.RoomRates[0]
	return rr.MarketCode, rr.SourceCode
}

type wantEntry struct {
	start, end     string
	rows           int
	market, source string
	adults         int
}

// TestRoomRateSegments (phase 43a): a plan is split at every rate period whose segment key
// changes; neighbouring periods with the same key stay one entry, their amounts its rows.
func TestRoomRateSegments(t *testing.T) {
	opt := goldenReservationOptions(t)
	oapr, ota := resolvedCodes(t, opt, "OAPR", "OTA")
	opro, dir := resolvedCodes(t, opt, "OPRO", "DIR")
	if oapr == opro || ota == dir {
		t.Fatalf("codes resolve alike: %s %s %s %s", oapr, opro, ota, dir)
	}
	adults := func(n string) func(*oxi.Rate) { return func(r *oxi.Rate) { r.Adults = n } }
	source := func(c string) func(*oxi.Rate) { return func(r *oxi.Rate) { r.SourceCode = c } }
	for name, tc := range map[string]struct {
		x    *oxi.Reservation
		want []wantEntry
	}{
		"market only": {segStay(segRate("2026-06-30", "100", market("OAPR")), segRate("2026-07-01", "100", market("OPRO")), segRate("2026-07-02", "100", market("OPRO"))),
			[]wantEntry{{"2026-06-30", "2026-06-30", 1, oapr, ota, 2}, {"2026-07-01", "2026-07-02", 2, opro, ota, 2}}},
		"source only": {segStay(segRate("2026-06-30", "100", source("OTA")), segRate("2026-07-01", "100", source("DIR"))),
			[]wantEntry{{"2026-06-30", "2026-06-30", 1, oapr, ota, 2}, {"2026-07-01", "2026-07-01", 1, oapr, dir, 2}}},
		"adults": {segStay(segRate("2026-06-30", "100", adults("2")), segRate("2026-07-01", "100", adults("3"))),
			[]wantEntry{{"2026-06-30", "2026-06-30", 1, oapr, ota, 2}, {"2026-07-01", "2026-07-01", 1, oapr, ota, 3}}},
		"same key, other amounts: one entry": {segStay(segRate("2026-07-01", "200", nil), segRate("2026-06-30", "100", nil)),
			[]wantEntry{{"2026-06-30", "2026-07-01", 2, oapr, ota, 2}}},
		"rate-period market wins, no change": {roomStayMarket(segStay(segRate("2026-06-30", "100", market("OPRO")), segRate("2026-07-01", "100", market("OPRO"))), "NOPE"),
			[]wantEntry{{"2026-06-30", "2026-07-01", 2, opro, ota, 2}}},
		"plan market before the room stay's": {planMarket(segStay(segRate("2026-06-30", "100", nil), segRate("2026-07-01", "100", market("OAPR"))), "OPRO"),
			[]wantEntry{{"2026-06-30", "2026-06-30", 1, opro, ota, 2}, {"2026-07-01", "2026-07-01", 1, oapr, ota, 2}}},
		"rate periods with a gap: one entry as before": {segStay(segRate("2026-06-30", "100", market("OAPR")), segRate("2026-07-02", "100", market("OPRO")), segRate("2026-07-02", "100", market("OPRO"))),
			[]wantEntry{{"2026-06-30", "2026-07-02", 3, oapr, ota, 2}}},
	} {
		b, ps := Reservation(tc.x, opt)
		if HasErrors(ps) {
			t.Fatalf("%s: %+v", name, ps)
		}
		checkEntries(t, name, resItem(t, b).RoomStay.RoomRates, tc.want)
	}
}

func roomStayMarket(x *oxi.Reservation, c string) *oxi.Reservation {
	x.RoomStays[0].MarketSegmentCode = c
	return x
}

func planMarket(x *oxi.Reservation, c string) *oxi.Reservation {
	x.RoomStays[0].RatePlans[0].MarketCode = c
	return x
}

func checkEntries(t *testing.T, name string, rrs []ResRoomRate, want []wantEntry) {
	t.Helper()
	if len(rrs) != len(want) {
		t.Errorf("%s: %d entries %+v, want %d", name, len(rrs), rrs, len(want))
		return
	}
	for i, w := range want {
		rr := rrs[i]
		got := wantEntry{rr.Start, rr.End, len(rr.Rates.Rate), rr.MarketCode, rr.SourceCode, rr.GuestCounts.Adults}
		if got != w {
			t.Errorf("%s: entry %d = %+v, want %+v", name, i, got, w)
		}
		if rr.RoomType != rrs[0].RoomType || rr.RoomID != rrs[0].RoomID || rr.NumberOfUnits != rrs[0].NumberOfUnits || len(rr.StayProfiles) != len(rrs[0].StayProfiles) {
			t.Errorf("%s: entry %d room/profiles differ from the first: %+v", name, i, rr)
		}
	}
}

// TestRoomRateSegmentsChildAges: child ages are part of the key, each entry sends its own.
func TestRoomRateSegmentsChildAges(t *testing.T) {
	opt := goldenReservationOptions(t)
	child := func(age string) func(*oxi.Rate) {
		return func(r *oxi.Rate) { r.Children, r.ChildAges = "1", []oxi.ChildAge{{Age: age}} }
	}
	x := segStay(segRate("2026-06-30", "100", child("5")), segRate("2026-07-01", "100", child("8")))
	b, ps := Reservation(x, opt)
	if HasErrors(ps) {
		t.Fatalf("problems: %+v", ps)
	}
	rrs := resItem(t, b).RoomStay.RoomRates
	if len(rrs) != 2 || len(rrs[0].GuestCounts.ChildAges) != 1 || len(rrs[1].GuestCounts.ChildAges) != 1 ||
		rrs[0].GuestCounts.ChildAges[0].Age != 5 || rrs[1].GuestCounts.ChildAges[0].Age != 8 {
		t.Errorf("child ages: %+v", rrs)
	}
}

// TestRoomRateSegmentsPlans: a key change inside one plan and at a plan change, together.
func TestRoomRateSegmentsPlans(t *testing.T) {
	opt := goldenReservationOptions(t)
	oapr, ota := resolvedCodes(t, opt, "OAPR", "OTA")
	opro, _ := resolvedCodes(t, opt, "OPRO", "OTA")
	plan := func(start, nights string, rates ...oxi.Rate) oxi.RatePlan {
		return oxi.RatePlan{RatePlanCode: "O15A4", TimeSpan: &oxi.TimeSpan{StartTime: start + "T00:00:00.000", NumberOfTimeUnits: nights}, Rates: rates}
	}
	x := minimalReservation()
	x.RoomStays[0].TimeSpan.NumberOfTimeUnits = "4"
	x.RoomStays[0].RatePlans = []oxi.RatePlan{
		plan("2026-06-30", "2", segRate("2026-06-30", "100", market("OAPR")), segRate("2026-07-01", "100", market("OPRO"))),
		plan("2026-07-02", "2", segRate("2026-07-02", "100", market("OPRO")), segRate("2026-07-03", "100", market("OPRO"))),
	}
	b, ps := Reservation(x, opt)
	if HasErrors(ps) {
		t.Fatalf("problems: %+v", ps)
	}
	// the plan change splits even with the same key: each plan keeps its own entries (37l)
	checkEntries(t, "plans", resItem(t, b).RoomStay.RoomRates, []wantEntry{
		{"2026-06-30", "2026-06-30", 1, oapr, ota, 2}, {"2026-07-01", "2026-07-01", 1, opro, ota, 2}, {"2026-07-02", "2026-07-03", 2, opro, ota, 2},
	})
}

// TestRoomRateSegmentsOneEntry: an in-house stay clipped to the business date drops the
// segments before it; a due-out and a day use stay one entry, the due-out on the key of its last
// night.
func TestRoomRateSegmentsOneEntry(t *testing.T) {
	opt := goldenReservationOptions(t)
	oapr, ota := resolvedCodes(t, opt, "OAPR", "OTA")
	opro, _ := resolvedCodes(t, opt, "OPRO", "OTA")

	x := segStay(segRate("2026-06-30", "100", market("OAPR")), segRate("2026-07-01", "100", market("OPRO")), segRate("2026-07-02", "100", market("OPRO")))
	x.RoomStays[0].ReservationStatusType = "INHOUSE"
	o := opt
	o.BusinessDate = "2026-07-01"
	b, ps := Reservation(x, o)
	if HasErrors(ps) {
		t.Fatalf("in-house: %+v", ps)
	}
	checkEntries(t, "in-house", resItem(t, b).RoomStay.RoomRates, []wantEntry{{"2026-07-01", "2026-07-02", 2, opro, ota, 2}})

	x = segStay(segRate("2026-06-30", "100", market("OAPR")), segRate("2026-07-01", "150", market("OPRO")))
	x.RoomStays[0].ReservationStatusType = "INHOUSE"
	o.BusinessDate, o.DueOutRatePlanCode = "2026-07-02", "NORATE"
	b, ps = Reservation(x, o)
	if HasErrors(ps) {
		t.Fatalf("due-out: %+v", ps)
	}
	checkEntries(t, "due-out", resItem(t, b).RoomStay.RoomRates, []wantEntry{{"2026-07-02", "2026-07-02", 1, opro, ota, 0}})

	x = minimalReservation()
	x.RoomStays[0].TimeSpan.NumberOfTimeUnits = "0"
	r := segRate("2026-06-30", "100", market("OAPR"))
	r.TimeSpan.NumberOfTimeUnits = "0"
	x.RoomStays[0].RatePlans[0].Rates = []oxi.Rate{r}
	b, ps = Reservation(x, opt)
	if HasErrors(ps) {
		t.Fatalf("day use: %+v", ps)
	}
	checkEntries(t, "day use", resItem(t, b).RoomStay.RoomRates, []wantEntry{{"2026-06-30", "2026-06-30", 1, oapr, ota, 2}})
}

// TestRoomRateSegmentsShareAndExtras: a joining share leg is split too, its room left out of
// every entry; extra beds changing during the stay only warn.
func TestRoomRateSegmentsShareAndExtras(t *testing.T) {
	opt := goldenReservationOptions(t)
	opt.ShareRoomless = true
	join := segStay(segRate("2026-06-30", "0", market("OAPR")), segRate("2026-07-01", "0", market("OPRO")))
	join.RoomStays[0].ShareCode, join.RoomStays[0].RoomID = "7413747.1", "1209"
	b, ps := Reservation(join, opt)
	if HasErrors(ps) {
		t.Fatalf("share: %+v", ps)
	}
	rrs := resItem(t, b).RoomStay.RoomRates
	if len(rrs) != 2 || rrs[0].RoomID != "" || rrs[1].RoomID != "" {
		t.Errorf("joining leg entries %+v", rrs)
	}

	beds := func(n string) func(*oxi.Rate) { return func(r *oxi.Rate) { r.ExtraBeds = n } }
	x := segStay(segRate("2026-06-30", "100", beds("0")), segRate("2026-07-01", "100", beds("1")))
	b, ps = Reservation(x, goldenReservationOptions(t))
	if HasErrors(ps) {
		t.Fatalf("extra beds: %+v", ps)
	}
	if n := len(resItem(t, b).RoomStay.RoomRates); n != 1 {
		t.Errorf("extra beds split the stay into %d entries", n)
	}
	if pr := findProblem(ps, "Rate/mfExtraBeds"); pr == nil || pr.Severity != SeverityWarning || !strings.Contains(pr.Problem, "changes during the stay") {
		t.Errorf("no extra-bed warning: %+v", ps)
	}
	// unchanged extra beds: no warning
	x = segStay(segRate("2026-06-30", "100", beds("1")), segRate("2026-07-01", "100", beds("1")))
	if _, ps := Reservation(x, goldenReservationOptions(t)); findProblem(ps, "Rate/mfExtraBeds") != nil {
		t.Errorf("warning without a change: %+v", ps)
	}
}
