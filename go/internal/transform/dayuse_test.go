package transform

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"oxi2ohip/internal/oxi"
)

// Phase 27a: a V5 reservation of zero nights is posted as a day use (arrival = departure, one
// rate row on that day, its own rate). The files in testdata/dayuse are simulated V5 messages
// with the structure of the PSMCQ export and codes that exist in HRSSG UAT
// (testdata/dayuse-catalogue).

const dayUseDir = "testdata/dayuse"

func dayUseOptions(t *testing.T) ReservationOptions {
	t.Helper()
	opt := goldenReservationOptions(t)
	opt.Resolver = goldenResolver(t, "testdata/dayuse-catalogue")
	opt.HotelID = "HRSSG"
	opt.BusinessDate = "2026-12-01"
	opt.PseudoRoomTypes = []string{"PM"}
	opt.DefaultRatePlanCode = "NORATE"
	return opt
}

func dayUseFile(t *testing.T, name string) *oxi.Reservation {
	t.Helper()
	f, err := os.Open(filepath.Join(dayUseDir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	x, err := oxi.ParseReservation(f)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func dayUseProblem(ps []Problem, severity, sub string) bool {
	for _, p := range ps {
		if p.Severity == severity && strings.Contains(p.Problem, sub) {
			return true
		}
	}
	return false
}

// checkDayUse: the stay, the room rate and its one rate row all fall on day.
func checkDayUse(t *testing.T, b *ReservationBody, day string, amount Money) ResRoomRate {
	t.Helper()
	rs := resItem(t, b).RoomStay
	rr := rs.RoomRates[0]
	switch {
	case rs.ArrivalDate != day || rs.DepartureDate != day:
		t.Errorf("stay %s..%s, want %s", rs.ArrivalDate, rs.DepartureDate, day)
	case rr.Start != day || rr.End != day:
		t.Errorf("room rate %s..%s, want %s", rr.Start, rr.End, day)
	case len(rr.Rates.Rate) != 1:
		t.Errorf("rates %+v, want one row", rr.Rates.Rate)
	case rr.Rates.Rate[0].Start != day || rr.Rates.Rate[0].End != day || rr.Rates.Rate[0].Base.AmountBeforeTax != amount:
		t.Errorf("rate row %+v, want %s at %v", rr.Rates.Rate[0], day, amount)
	}
	return rr
}

func TestDayUseRoom(t *testing.T) {
	x := dayUseFile(t, "dayuse-room.xml")
	opt := dayUseOptions(t)
	if !DayUse(x) || DueOut(x, opt) {
		t.Fatal("not read as a day use")
	}
	b, ps := Reservation(x, opt)
	if HasErrors(ps) {
		t.Fatalf("problems %+v", ps)
	}
	if !dayUseProblem(ps, SeverityWarning, "zero nights in V5: posted as a day use on 2026-12-10") {
		t.Errorf("no day-use warning: %+v", ps)
	}
	rr := checkDayUse(t, b, "2026-12-10", 150)
	if rr.RatePlanCode != "RACK" || rr.RoomType != "DXKB" || rr.RoomID != "0103" || rr.PseudoRoom || rr.GuestCounts.Adults != 1 {
		t.Errorf("room rate %+v", rr)
	}
	if et := resItem(t, b).RoomStay.ExpectedTimes; et == nil || et.ArrivalTime == "" || et.DepartureTime == "" {
		t.Errorf("expected times %+v", et)
	}
}

// TestDayUsePM: a posting master with only its GROUP profile and no rate code.
func TestDayUsePM(t *testing.T) {
	x := dayUseFile(t, "dayuse-pm.xml")
	opt := dayUseOptions(t)
	b, ps := Reservation(x, opt)
	if HasErrors(ps) {
		t.Fatalf("problems %+v", ps)
	}
	rr := checkDayUse(t, b, "2026-12-10", 0)
	if rr.RatePlanCode != "NORATE" || rr.RoomType != "PM" || rr.RoomID != "9001" || !rr.PseudoRoom {
		t.Errorf("room rate %+v", rr)
	}
	g := resItem(t, b).ReservationGuests
	if len(g) != 1 || !g[0].Primary || g[0].ProfileInfo.ProfileIDList[0].ID != "{{profile:9480001}}" {
		t.Errorf("guest %+v, want the group profile 9480001", g)
	}
	if len(rr.StayProfiles) != 1 || rr.StayProfiles[0].ReservationProfileType != "Group" {
		t.Errorf("stay profiles %+v, want the group linked", rr.StayProfiles)
	}
	if !dayUseProblem(ps, SeverityWarning, "the group profile 9480001 is the guest") {
		t.Errorf("no group-as-guest warning: %+v", ps)
	}

	// on a pseudo room the group stays the guest when a contact is attached too (phase 37k)
	withContact := *x
	withContact.ResProfiles = append(slices.Clone(x.ResProfiles), oxi.ResProfile{Profile: &oxi.Profile{ProfileType: "CONTACT", ResortProfileID: "800"}})
	if b3, _ := Reservation(&withContact, opt); resItem(t, b3).ReservationGuests[0].ProfileInfo.ProfileIDList[0].ID != "{{profile:9480001}}" {
		t.Errorf("group + contact: guest %+v, want the group", resItem(t, b3).ReservationGuests)
	}

	// phase 51: a posting master with only its company (PDXSIN 6417465): the company is the
	// guest and stays linked as Company; with a group or a contact those stay the guest
	company := oxi.ResProfile{Profile: &oxi.Profile{ProfileType: "CORPORATE", ResortProfileID: "900"}}
	contact := oxi.ResProfile{Profile: &oxi.Profile{ProfileType: "CONTACT", ResortProfileID: "800"}}
	for _, tt := range []struct {
		name     string
		profiles []oxi.ResProfile
		guest    string
	}{
		{"company only", []oxi.ResProfile{company}, "{{profile:900}}"},
		{"group + company", append(slices.Clone(x.ResProfiles), company), "{{profile:9480001}}"},
		{"contact + company", []oxi.ResProfile{contact, company}, "{{profile:800}}"},
	} {
		y := *x
		y.ResProfiles = tt.profiles
		b4, ps4 := Reservation(&y, opt)
		if HasErrors(ps4) {
			t.Errorf("%s: problems %+v", tt.name, ps4)
			continue
		}
		g := resItem(t, b4).ReservationGuests
		if len(g) != 1 || !g[0].Primary || g[0].ProfileInfo.ProfileIDList[0].ID != tt.guest {
			t.Errorf("%s: guest %+v, want %s", tt.name, g, tt.guest)
		}
		linked := false
		for _, s := range resItem(t, b4).RoomStay.RoomRates[0].StayProfiles {
			linked = linked || (s.ProfileIDList[0].ID == "{{profile:900}}" && s.ReservationProfileType == "Company")
		}
		if !linked {
			t.Errorf("%s: company not linked as Company: %+v", tt.name, resItem(t, b4).RoomStay.RoomRates[0].StayProfiles)
		}
		if got := dayUseProblem(ps4, SeverityWarning, "the company profile 900 is the guest"); got != (tt.name == "company only") {
			t.Errorf("%s: company-as-guest warning %v: %+v", tt.name, got, ps4)
		}
	}

	// phase 54: a posting master with only its travel agent (PDXSIN 6859289, the agent attached
	// twice): the agent is the guest, linked once as TravelAgent; a group, contact or company
	// attached too stays the guest
	agent := oxi.ResProfile{Profile: &oxi.Profile{ProfileType: "TRAVEL", ResortProfileID: "700"}}
	for _, tt := range []struct {
		name     string
		profiles []oxi.ResProfile
		guest    string
	}{
		{"travel only", []oxi.ResProfile{agent}, "{{profile:700}}"},
		{"travel twice", []oxi.ResProfile{agent, agent}, "{{profile:700}}"},
		{"group + travel", append(slices.Clone(x.ResProfiles), agent), "{{profile:9480001}}"},
		{"contact + travel", []oxi.ResProfile{contact, agent}, "{{profile:800}}"},
		{"company + travel", []oxi.ResProfile{company, agent}, "{{profile:900}}"},
	} {
		y := *x
		y.ResProfiles = tt.profiles
		b5, ps5 := Reservation(&y, opt)
		if HasErrors(ps5) {
			t.Errorf("%s: problems %+v", tt.name, ps5)
			continue
		}
		g := resItem(t, b5).ReservationGuests
		if len(g) != 1 || !g[0].Primary || g[0].ProfileInfo.ProfileIDList[0].ID != tt.guest {
			t.Errorf("%s: guest %+v, want %s", tt.name, g, tt.guest)
		}
		agents := 0
		for _, s := range resItem(t, b5).RoomStay.RoomRates[0].StayProfiles {
			if s.ProfileIDList[0].ID == "{{profile:700}}" && s.ReservationProfileType == "TravelAgent" {
				agents++
			}
		}
		if agents != 1 {
			t.Errorf("%s: agent linked %d times as TravelAgent, want 1: %+v", tt.name, agents, resItem(t, b5).RoomStay.RoomRates[0].StayProfiles)
		}
		travelOnly := tt.name == "travel only" || tt.name == "travel twice"
		if got := dayUseProblem(ps5, SeverityWarning, "the travel agent profile 700 is the guest"); got != travelOnly {
			t.Errorf("%s: agent-as-guest warning %v: %+v", tt.name, got, ps5)
		}
	}

	// no rate code and no defaultRatePlanCode: posted without one (phase 37k), the key left out,
	// never "" (hard rule 1)
	opt.DefaultRatePlanCode = ""
	b2, ps := Reservation(x, opt)
	if HasErrors(ps) || !dayUseProblem(ps, SeverityWarning, "posted without a rate code") {
		t.Errorf("unset default rate: %+v", ps)
	}
	if raw, _ := json.Marshal(b2); strings.Contains(string(raw), `"ratePlanCode"`) {
		t.Errorf("ratePlanCode sent without a code: %s", raw)
	}
	// the group stands in for the guest on a pseudo room only
	opt = dayUseOptions(t)
	opt.PseudoRoomTypes = nil
	if _, ps := Reservation(x, opt); !dayUseProblem(ps, SeverityError, "reservation has no guest profile") {
		t.Errorf("not a pseudo room: %+v", ps)
	}
	// ... and so does the company (phase 51)
	y := *x
	y.ResProfiles = []oxi.ResProfile{company}
	if _, ps := Reservation(&y, opt); !dayUseProblem(ps, SeverityError, "reservation has no guest profile") {
		t.Errorf("company on a real room: %+v", ps)
	}
	// ... and so does the travel agent (phase 54)
	y.ResProfiles = []oxi.ResProfile{agent}
	if _, ps := Reservation(&y, opt); !dayUseProblem(ps, SeverityError, "reservation has no guest profile") {
		t.Errorf("travel agent on a real room: %+v", ps)
	}
}

// TestDayUseShare: each leg of a day-use share is a day use (the sharer as split by 18e).
func TestDayUseShare(t *testing.T) {
	host, sharers, ps, _ := EmbeddedSharers(dayUseFile(t, "dayuse-share.xml"), true)
	if HasErrors(ps) || len(sharers) != 1 || trim(sharers[0].ReservationID) != "8480004" {
		t.Fatalf("split: %d sharers, %+v", len(sharers), ps)
	}
	opt := dayUseOptions(t)
	b, ps := Reservation(host, opt)
	if HasErrors(ps) {
		t.Fatalf("host problems %+v", ps)
	}
	checkDayUse(t, b, "2026-12-10", 150)
	b, ps = Reservation(sharers[0], opt)
	for _, p := range ps {
		// the share rate code is the hotel's mapping; the dates must hold
		if p.Severity == SeverityError && !strings.Contains(p.Field, "ratePlanCode") {
			t.Errorf("sharer problem %+v", p)
		}
	}
	checkDayUse(t, b, "2026-12-10", 0)
}

// TestDayUsePast: a day use on the business date still takes place; one before it is over.
func TestDayUsePast(t *testing.T) {
	x := dayUseFile(t, "dayuse-room.xml")
	opt := dayUseOptions(t)
	for _, c := range []struct {
		date string
		past bool
	}{{"2026-12-09", false}, {"2026-12-10", false}, {"2026-12-11", true}} {
		opt.BusinessDate = c.date
		if dep, past := ReservationPast(x, opt); past != c.past || dep != "2026-12-10" {
			t.Errorf("business date %s: past %v (%s), want %v", c.date, past, dep, c.past)
		}
	}
	// an in-house day use with dueOutRatePlanCode set keeps its own rate: not a due-out
	x.RoomStays[0].ReservationStatusType = "INHOUSE"
	opt.BusinessDate, opt.DueOutRatePlanCode = "2026-12-10", "NORATE"
	if DueOut(x, opt) {
		t.Error("V5 day use taken as a due-out")
	}
	b, ps := Reservation(x, opt)
	if HasErrors(ps) {
		t.Fatalf("problems %+v", ps)
	}
	if rr := checkDayUse(t, b, "2026-12-10", 150); rr.RatePlanCode != "RACK" {
		t.Errorf("rate %s, want RACK", rr.RatePlanCode)
	}
}

// TestDayUseCancel: a cancelled day use reads its arrival without a date error.
func TestDayUseCancel(t *testing.T) {
	x := dayUseFile(t, "dayuse-room.xml")
	x.RoomStays[0].ReservationStatusType = "CANCELED"
	x.CancellationCode = "CANCL"
	opt := dayUseOptions(t)
	opt.CancellationSync = true
	c, ps, ok := Cancel(x, opt)
	if !ok || c.Arrival != "2026-12-10" {
		t.Fatalf("cancel %+v %v", c, ok)
	}
	for _, p := range ps {
		if strings.Contains(p.Field, "TimeSpan") {
			t.Errorf("date problem %+v", p)
		}
	}
}

// TestOvernightControl: one night is unchanged: the room rate ends on the last night.
func TestOvernightControl(t *testing.T) {
	x := dayUseFile(t, "overnight-control.xml")
	if DayUse(x) {
		t.Fatal("one night read as a day use")
	}
	b, ps := Reservation(x, dayUseOptions(t))
	if HasErrors(ps) || dayUseProblem(ps, SeverityWarning, "day use") {
		t.Fatalf("problems %+v", ps)
	}
	rs := resItem(t, b).RoomStay
	rr := rs.RoomRates[0]
	if rs.ArrivalDate != "2026-12-10" || rs.DepartureDate != "2026-12-11" || rr.Start != "2026-12-10" || rr.End != "2026-12-10" ||
		len(rr.Rates.Rate) != 1 || rr.Rates.Rate[0].End != "2026-12-10" {
		t.Errorf("stay %s..%s, room rate %s..%s, rates %+v", rs.ArrivalDate, rs.DepartureDate, rr.Start, rr.End, rr.Rates.Rate)
	}
}

// TestDayUseZeroRateOnOvernight: a 0-day rate row on a stay of nights stays an error.
func TestDayUseZeroRateOnOvernight(t *testing.T) {
	x := minimalReservation()
	x.RoomStays[0].RatePlans[0].Rates[0].TimeSpan.NumberOfTimeUnits = "0"
	if _, ps := Reservation(x, goldenReservationOptions(t)); !dayUseProblem(ps, SeverityError, "not a positive number of days") {
		t.Errorf("problems %+v", ps)
	}
}

// TestItemNeedsDayUse: an inventory item of a day use is needed on its one day.
func TestItemNeedsDayUse(t *testing.T) {
	body := &ReservationBody{}
	body.Reservations.Reservation = []ReservationItem{{
		RoomStay:       &ResRoomStay{ArrivalDate: "2026-12-10", DepartureDate: "2026-12-10"},
		InventoryItems: &ResInventoryItems{Item: []ResInventoryItem{{Item: InventoryItemCode{Code: "COT"}, Quantity: 1}}},
	}}
	needs, _, _ := ItemNeeds(body)
	if len(needs) != 1 || needs[0].Date != "2026-12-10" {
		t.Errorf("needs %+v", needs)
	}
}
