package transform

import (
	"encoding/json"
	"strings"
	"testing"

	"oxi2ohip/internal/oxi"
)

// hostReservation is an in-house share message as V5 sends it (phase 18f): main guest 100,
// an accompanying guest on the room stay, and sharer 200 with its own profiles, not on it.
func hostReservation() *oxi.Reservation {
	x := minimalReservation()
	x.Label = 77
	rs := &x.RoomStays[0]
	rs.ReservationStatusType, rs.ResGuestRPHs, rs.ShareCode, rs.RoomID = "INHOUSE", "0,1", "29564511", "1209"
	rs.Traces = []oxi.Trace{{}}
	x.ResComments = []oxi.ResComment{{}}
	x.ResGuests = []oxi.ResGuest{
		{ResGuestRPH: "0", ProfileRPHs: "0, 1", ReservationID: "100"},
		{ResGuestRPH: "1", ProfileRPHs: "2", ReservationID: "100"},
		{ResGuestRPH: "2", ProfileRPHs: "3, 4", ReservationID: "200",
			InHouseTimeSpan: &oxi.TimeSpan{StartTime: "2026-06-30T14:03:00.000", NumberOfTimeUnits: "1"},
			References:      []oxi.Reference{{Type: "PMSID", ReferenceNumber: "200"}}},
	}
	x.ResProfiles = []oxi.ResProfile{
		{ResProfileRPH: "0", Profile: &oxi.Profile{ProfileType: "GUEST", ResortProfileID: "500"}},
		{ResProfileRPH: "1", Profile: &oxi.Profile{ProfileType: "TRAVEL", ResortProfileID: "600"}},
		{ResProfileRPH: "2", Profile: &oxi.Profile{ProfileType: "GUEST", ResortProfileID: "501"}},
		{ResProfileRPH: "3", Profile: &oxi.Profile{ProfileType: "GUEST", ResortProfileID: "700"}},
		{ResProfileRPH: "4", Profile: &oxi.Profile{ProfileType: "WHOLESALER", ResortProfileID: "800"}},
	}
	return x
}

// TestEmbeddedSharers: the sharer becomes a reservation of its own (its guest and profiles,
// its dates, 0 adults, SHARE at 0, the main's room, mfshareCode naming the main leg, no
// comments or traces); the host keeps its guests and accompanying guest, without the sharer.
func TestEmbeddedSharers(t *testing.T) {
	x := hostReservation()
	host, sharers, ps, _ := EmbeddedSharers(x, true)
	if len(ps) != 0 || len(sharers) != 1 {
		t.Fatalf("%d sharers, problems %v", len(sharers), ps)
	}
	if len(host.ResGuests) != 2 || len(host.ResProfiles) != 3 || host.ResProfiles[2].Profile.ResortProfileID != "501" || host.ResGuests[1].ProfileRPHs != "2" {
		t.Errorf("host guests %+v profiles %d", host.ResGuests, len(host.ResProfiles))
	}
	if len(x.ResGuests) != 3 || len(x.ResProfiles) != 5 {
		t.Error("the input was changed")
	}
	s := sharers[0]
	rs := s.RoomStays[0]
	switch {
	case s.ReservationID != "200" || s.Label != 77:
		t.Errorf("id %s label %d", s.ReservationID, s.Label)
	case len(s.ResGuests) != 1 || s.ResGuests[0].ResGuestRPH != "0" || s.ResGuests[0].ProfileRPHs != "0, 1" || s.ResGuests[0].References[0].ReferenceNumber != "200":
		t.Errorf("guest %+v", s.ResGuests)
	case len(s.ResProfiles) != 2 || s.ResProfiles[0].Profile.ResortProfileID != "700" || s.ResProfiles[1].ResProfileRPH != "1":
		t.Errorf("profiles %+v", s.ResProfiles)
	case rs.TimeSpan.NumberOfTimeUnits != "1" || rs.ReservationStatusType != "INHOUSE" || rs.RoomID != "1209" || rs.RoomInventoryCode != "SUAT":
		t.Errorf("room stay %+v", rs)
	case rs.ShareCode != "100.1" || rs.ResGuestRPHs != "0" || rs.GuestCounts[0].Count != "0":
		t.Errorf("share code %q guests %q counts %+v", rs.ShareCode, rs.ResGuestRPHs, rs.GuestCounts)
	case len(rs.RatePlans) != 1 || rs.RatePlans[0].RatePlanCode != ShareRatePlanCode || rs.RatePlans[0].Rates[0].Amount.ValueNum != "0" || rs.RatePlans[0].Rates[0].Amount.CurrencyCode != "MYR":
		t.Errorf("rates %+v", rs.RatePlans)
	case len(rs.Traces) != 0 || len(s.ResComments) != 0:
		t.Error("comments or traces copied to the sharer")
	}
	if sh, ok := Share(s); !ok || sh.Partner != "100" || sh.Rated || sh.Room != "1209" {
		t.Errorf("share leg %+v", sh)
	}
}

// TestEmbeddedSharersMainNotFirst: V5 may list a sharer before the main guest (PDXSIN 6249280:
// sharer 6249288 first, resGuestRPHs naming the main guest). The main guest leads the host, so
// its GUEST profile is the reservation's guest, and the first guest becomes a sharer with its
// own dates; a guest without an ID in first position stays an accompanying guest.
func TestEmbeddedSharersMainNotFirst(t *testing.T) {
	x := hostReservation()
	x.RoomStays[0].ResGuestRPHs = "1"
	x.ResGuests = []oxi.ResGuest{
		{ResGuestRPH: "0", ProfileRPHs: "0", ReservationID: "300",
			InHouseTimeSpan: &oxi.TimeSpan{StartTime: "2026-07-01T00:00:00.000", NumberOfTimeUnits: "1"}},
		{ResGuestRPH: "1", ProfileRPHs: "1", ReservationID: "100",
			References: []oxi.Reference{{Type: "GUESTID", ReferenceNumber: "100"}}},
		{ResGuestRPH: "2", ProfileRPHs: "2", ReservationID: "200"},
	}
	x.ResProfiles = []oxi.ResProfile{
		{ResProfileRPH: "0", Profile: &oxi.Profile{ProfileType: "GUEST", ResortProfileID: "503"}},
		{ResProfileRPH: "1", Profile: &oxi.Profile{ProfileType: "GUEST", ResortProfileID: "500"}},
		{ResProfileRPH: "2", Profile: &oxi.Profile{ProfileType: "GUEST", ResortProfileID: "700"}},
	}
	host, sharers, ps, _ := EmbeddedSharers(x, true)
	if len(ps) != 0 || len(sharers) != 2 || sharers[0].ReservationID != "300" || sharers[1].ReservationID != "200" {
		t.Fatalf("sharers %d, problems %v", len(sharers), ps)
	}
	if len(host.ResGuests) != 1 || host.ResGuests[0].ReservationID != "100" || host.ResGuests[0].References[0].ReferenceNumber != "100" ||
		len(host.ResProfiles) != 1 || host.ResProfiles[0].Profile.ResortProfileID != "500" {
		t.Errorf("host guests %+v profiles %+v", host.ResGuests, host.ResProfiles)
	}
	if s := sharers[0]; s.ResProfiles[0].Profile.ResortProfileID != "503" || s.RoomStays[0].TimeSpan.StartTime != "2026-07-01T00:00:00.000" || s.RoomStays[0].ShareCode != "100.1" {
		t.Errorf("first guest's sharer %+v", s.RoomStays[0])
	}
	body, _ := Reservation(host, goldenReservationOptions(t))
	raw, _ := json.Marshal(body.Reservations.Reservation[0].ReservationGuests)
	if want := `[{"primary":true,"profileInfo":{"profileIdList":[{"id":"{{profile:500}}","type":"Profile"}]}}]`; string(raw) != want {
		t.Errorf("host guests\n got %s\nwant %s", raw, want)
	}

	// A guest without a reservation ID ahead of the main guest stays, after the main guest.
	x.ResGuests[0].ReservationID = ""
	host, sharers, _, _ = EmbeddedSharers(x, true)
	if len(sharers) != 1 || sharers[0].ReservationID != "200" || len(host.ResGuests) != 2 ||
		host.ResGuests[0].ReservationID != "100" || host.ResProfiles[0].Profile.ResortProfileID != "500" || host.ResProfiles[1].Profile.ResortProfileID != "503" {
		t.Errorf("accompanying first: %d sharers, host guests %+v", len(sharers), host.ResGuests)
	}
}

// TestEmbeddedSharersNone: a message without a sharer is returned as it is; a guest with its
// own ID that sits on the room stay is a warning and stays.
func TestEmbeddedSharersNone(t *testing.T) {
	x := minimalReservation()
	if host, sharers, ps, _ := EmbeddedSharers(x, true); host != x || sharers != nil || ps != nil {
		t.Errorf("single guest: %v %v", sharers, ps)
	}
	x = hostReservation()
	x.RoomStays[0].ResGuestRPHs = "0,1,2"
	host, sharers, ps, _ := EmbeddedSharers(x, true)
	if host != x || len(sharers) != 0 || len(ps) != 1 || ps[0].Severity != SeverityWarning {
		t.Errorf("on the room stay: %d sharers %v", len(sharers), ps)
	}
}

// TestAccompanyingGuests: after the sharers are taken out, a further GUEST profile of the
// main leg is sent as an accompanying guest, a reservationGuests entry with primary false
// (Oracle's "with Accompanying Guest" sample; phase 18h); the same profile twice is sent once.
func TestAccompanyingGuests(t *testing.T) {
	x := minimalReservation()
	x.ResProfiles = append(x.ResProfiles,
		oxi.ResProfile{Profile: &oxi.Profile{ProfileType: "GUEST", ResortProfileID: "501"}},
		oxi.ResProfile{Profile: &oxi.Profile{ProfileType: "GUEST", ResortProfileID: "501"}})
	body, ps := Reservation(x, goldenReservationOptions(t))
	if body == nil || HasErrors(ps) {
		t.Fatalf("problems %+v", ps)
	}
	raw, _ := json.Marshal(body.Reservations.Reservation[0].ReservationGuests)
	want := `[{"primary":true,"profileInfo":{"profileIdList":[{"id":"{{profile:500}}","type":"Profile"}]}},` +
		`{"primary":false,"profileInfo":{"profileIdList":[{"id":"{{profile:501}}","type":"Profile"}]}}]`
	if string(raw) != want {
		t.Errorf("guests\n got %s\nwant %s", raw, want)
	}

	host, sharers, _, _ := EmbeddedSharers(hostReservation(), true)
	if body, _ := Reservation(host, goldenReservationOptions(t)); body == nil || len(body.Reservations.Reservation[0].ReservationGuests) != 2 {
		t.Errorf("host: main guest and accompanying guest expected")
	}
	if body, _ := Reservation(sharers[0], goldenReservationOptions(t)); body == nil || len(body.Reservations.Reservation[0].ReservationGuests) != 1 {
		t.Errorf("sharer: only its own guest expected")
	}
}

// Phase 35d: an embedded sharer carrying the main leg's PMSID (as the PDXSIN export does) gets
// its own reservation ID as PMSID, leg number kept, counted for the run's one warning and never
// warned per sharer; the message it came from is not changed. An own PMSID counts nothing.
func TestEmbeddedSharersOwnPMSID(t *testing.T) {
	x := hostReservation()
	x.ResGuests[0].References = []oxi.Reference{{Type: "PMSID", ReferenceNumber: "100", LegNumber: "1"}}
	x.ResGuests[2].References = []oxi.Reference{{Type: "GUESTID", ReferenceNumber: "200", LegNumber: "1"}, {Type: "PMSID", ReferenceNumber: "100", LegNumber: "1"}}
	host, sharers, ps, fixed := EmbeddedSharers(x, true)
	if len(fixed) != 1 || fixed[0] != "200" || len(ps) != 0 || len(sharers) != 1 {
		t.Fatalf("fixed %v, %d sharers, problems %v", fixed, len(sharers), ps)
	}
	refs := sharers[0].ResGuests[0].References
	if len(refs) != 2 || refs[0] != (oxi.Reference{Type: "GUESTID", ReferenceNumber: "200", LegNumber: "1"}) || refs[1] != (oxi.Reference{Type: "PMSID", ReferenceNumber: "200", LegNumber: "1"}) {
		t.Errorf("sharer references %+v", refs)
	}
	if host.ResGuests[0].References[0].ReferenceNumber != "100" {
		t.Errorf("host references %+v", host.ResGuests[0].References)
	}
	if x.ResGuests[2].References[1].ReferenceNumber != "100" {
		t.Error("the input's sharer references were changed")
	}
	// The sharer's body then carries its own PMSID without a per-record warning.
	ropt := goldenReservationOptions(t)
	ropt.SharerOwnPMSID = true
	_, rps := Reservation(sharers[0], ropt)
	for _, p := range rps {
		if strings.Contains(p.Problem, "PMSID") {
			t.Errorf("sharer body problem: %+v", p)
		}
	}

	if _, _, _, fixed := EmbeddedSharers(hostReservation(), true); len(fixed) != 0 {
		t.Errorf("own PMSID counted: %v", fixed)
	}
}

// Phase 35e: with sharerOwnPMSID off the embedded sharer keeps the main leg's PMSID, nothing is
// counted, and its body is an error naming the switch.
func TestEmbeddedSharersOwnPMSIDOff(t *testing.T) {
	x := hostReservation()
	x.ResGuests[2].References = []oxi.Reference{{Type: "PMSID", ReferenceNumber: "100", LegNumber: "1"}}
	_, sharers, _, fixed := EmbeddedSharers(x, false)
	if len(fixed) != 0 || len(sharers) != 1 || sharers[0].ResGuests[0].References[0].ReferenceNumber != "100" {
		t.Fatalf("fixed %v, sharers %+v", fixed, sharers)
	}
	_, ps := Reservation(sharers[0], goldenReservationOptions(t))
	found := false
	for _, p := range ps {
		if p.Severity == SeverityError && p.Problem == PMSIDNotOwnProblem("100", "200") {
			found = true
		}
	}
	if !found {
		t.Errorf("no PMSID error with the hint: %+v", ps)
	}
}
