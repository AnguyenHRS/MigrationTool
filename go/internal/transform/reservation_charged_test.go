package transform

import (
	"testing"

	"oxi2ohip/internal/oxi"
)

// TestReservationRoomTypeCharged (phase 42a): roomTypeCharged = Rate/rateRoomType →
// RoomStay/mfcomplementaryCode → roomInventoryCode, through RoomTypesMapping; an unmapped code is
// an error on the field it came from and is never sent.
func TestReservationRoomTypeCharged(t *testing.T) {
	opt := goldenReservationOptions(t)
	// the codes as the mapping resolves them, read from plain bookings held on each type
	resolved := func(v5 string) string {
		x := minimalReservation()
		x.RoomStays[0].RoomInventoryCode = v5
		b, ps := Reservation(x, opt)
		if HasErrors(ps) {
			t.Fatalf("%s: %+v", v5, ps)
		}
		return resItem(t, b).RoomStay.RoomRates[0].RoomType
	}
	held, upgrade := resolved("DXAT"), resolved("SUAT")
	if held == upgrade {
		t.Fatalf("DXAT and SUAT resolve to the same code %s", held)
	}
	for name, tc := range map[string]struct {
		rateRoomType, complementary string
		want, errField, errCode     string
	}{
		"upgrade: charged from mfcomplementaryCode": {"", "SUAT", upgrade, "", ""},
		"element missing: the room type held":       {"", "", held, "", ""},
		"element as the room type held":             {"", "DXAT", held, "", ""},
		"rateRoomType still first":                  {"DXAT", "SUAT", held, "", ""},
		"unmapped complementary code":               {"", "NOPE", "", "RoomStay/mfcomplementaryCode", "NOPE"},
		"unmapped rateRoomType":                     {"NOPE", "SUAT", "", "Rate/rateRoomType", "NOPE"},
	} {
		x := minimalReservation()
		rs := &x.RoomStays[0]
		rs.RoomInventoryCode, rs.ComplementaryCode = "DXAT", tc.complementary
		rs.RatePlans[0].Rates[0].RateRoomType = tc.rateRoomType
		b, ps := Reservation(x, opt)
		if tc.errField != "" {
			if pr := findProblem(ps, tc.errField); pr == nil || pr.Severity != SeverityError || pr.Code != tc.errCode {
				t.Errorf("%s: no error on %s: %+v", name, tc.errField, ps)
			}
			if b != nil && len(b.Reservations.Reservation) == 1 && b.Reservations.Reservation[0].RoomStay.RoomRates[0].RoomTypeCharged != "" {
				t.Errorf("%s: unmapped code sent", name)
			}
			continue
		}
		if HasErrors(ps) {
			t.Fatalf("%s: %+v", name, ps)
		}
		rr := resItem(t, b).RoomStay.RoomRates[0]
		if rr.RoomType != held || rr.RoomTypeCharged != tc.want {
			t.Errorf("%s: roomType %s, roomTypeCharged %s; want %s, %s", name, rr.RoomType, rr.RoomTypeCharged, held, tc.want)
		}
	}
}

// TestRoomTypeChargedShareAndDueOut: each share leg is charged on its own mfcomplementaryCode,
// and a due-out posted as a day use keeps the room type to charge.
func TestRoomTypeChargedShareAndDueOut(t *testing.T) {
	opt := goldenReservationOptions(t)
	upgraded := func(x *oxi.Reservation) *oxi.Reservation {
		rs := &x.RoomStays[0]
		rs.RoomInventoryCode, rs.ComplementaryCode = "DXAT", "SUAT"
		rs.RatePlans[0].Rates[0].RateRoomType = ""
		return x
	}
	main, join := upgraded(minimalReservation()), minimalReservation()
	main.RoomStays[0].ShareCode, join.RoomStays[0].ShareCode = "7433003.1", "7413747.1"
	join.RoomStays[0].RoomInventoryCode, join.RoomStays[0].RatePlans[0].Rates[0].RateRoomType = "DXAT", ""
	bm, ps := Reservation(main, opt)
	if HasErrors(ps) {
		t.Fatalf("main leg: %+v", ps)
	}
	bj, ps := Reservation(join, opt)
	if HasErrors(ps) {
		t.Fatalf("joining leg: %+v", ps)
	}
	m, j := resItem(t, bm).RoomStay.RoomRates[0], resItem(t, bj).RoomStay.RoomRates[0]
	if m.RoomTypeCharged == m.RoomType || j.RoomTypeCharged != j.RoomType {
		t.Errorf("share legs: main %s/%s, joining %s/%s", m.RoomType, m.RoomTypeCharged, j.RoomType, j.RoomTypeCharged)
	}

	x := upgraded(minimalReservation())
	x.RoomStays[0].ReservationStatusType = "INHOUSE"
	opt.BusinessDate, opt.DueOutRatePlanCode = "2026-07-02", "NORATE"
	b, ps := Reservation(x, opt)
	if b == nil || HasErrors(ps) {
		t.Fatalf("due-out: %+v", ps)
	}
	if rr := resItem(t, b).RoomStay.RoomRates[0]; rr.RoomTypeCharged != m.RoomTypeCharged || rr.Start != rr.End {
		t.Errorf("due-out day use %+v", rr)
	}
}
