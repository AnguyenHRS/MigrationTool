package transform

import (
	"encoding/json"
	"strings"
	"testing"

	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/oxi"
)

// cancelledReservation is the minimal booking, cancelled in V5 with code 03.
func cancelledReservation() *oxi.Reservation {
	x := minimalReservation()
	x.RoomStays[0].ReservationStatusType = "CANCELED"
	x.CancellationID, x.CancellationCode, x.CancellationComment = "9001", "03", "Weather"
	return x
}

// cancelOptions map V5 cancellation code 03 to CXL and turn cancellationSync on.
func cancelOptions(t *testing.T) ReservationOptions {
	t.Helper()
	opt := goldenReservationOptions(t)
	p := withFile(t, ProfileOptions{Resolver: opt.Resolver}, mapping.CancellationReasonFile, "", `{"CXL": ["03"]}`)
	opt.Resolver, opt.CancellationSync = p.Resolver, true
	return opt
}

// TestCancelledReservation (decisions.md 2026-10-24): off, a cancelled reservation is an error;
// on, it is created as Reserved and its cancellation carries the mapped reason, the comment
// and the V5 cancellation number.
func TestCancelledReservation(t *testing.T) {
	off := goldenReservationOptions(t)
	if _, ps := Reservation(cancelledReservation(), off); !HasErrors(ps) || !strings.Contains(ps[0].Problem, "cancellationSync") {
		t.Errorf("off: %+v", ps)
	}
	if _, _, ok := Cancel(cancelledReservation(), off); ok {
		t.Error("off: Cancel ok")
	}

	opt := cancelOptions(t)
	b, ps := Reservation(cancelledReservation(), opt)
	if len(ps) > 0 || resItem(t, b).ReservationStatus != "Reserved" {
		t.Fatalf("%+v %+v", resItem(t, b).ReservationStatus, ps)
	}
	c, ps, ok := Cancel(cancelledReservation(), opt)
	if !ok || len(ps) > 0 || c != (Cancellation{Arrival: "2026-06-30", Description: "Weather", Number: "9001", Reason: "CXL"}) {
		t.Fatalf("%v %+v %+v", ok, c, ps)
	}
	raw, _ := json.Marshal(CancelBody("AJM", "77", c))
	want := `{"reason":{"code":"CXL","description":"Weather"},"reservations":[{"externalCancellationId":"9001","hotelId":"AJM","reservationIdList":[{"id":"77","type":"Reservation"}]}]}`
	if string(raw) != want {
		t.Errorf("body\n%s\nwant\n%s", raw, want)
	}
	if _, _, ok := Cancel(minimalReservation(), opt); ok {
		t.Error("a reserved reservation is not cancelled")
	}
}

// TestCancelledReason: no code and an unmapped code are errors, never an empty reason (hard
// rule 1).
func TestCancelledReason(t *testing.T) {
	opt := cancelOptions(t)
	for _, code := range []string{"", "99"} {
		x := cancelledReservation()
		x.CancellationCode = code
		if c, ps, _ := Cancel(x, opt); !HasErrors(ps) || c.Reason != "" || ps[0].Field != cancelField {
			t.Errorf("code %q: %+v %+v", code, c, ps)
		}
	}
}

// TestCancelledArrivedEarlier: a cancelled reservation arriving before the business date, with
// a night left, is a warning (not created, cancelled only if in the cloud), not the BLK00093
// error. (One whose stay is over is Ignore: TestReservationPast.)
func TestCancelledArrivedEarlier(t *testing.T) {
	opt := cancelOptions(t)
	opt.BusinessDate = "2026-07-01" // arrives 2026-06-30, departs 2026-07-02
	_, ps := Reservation(cancelledReservation(), opt)
	if HasErrors(ps) || len(ps) != 1 || !strings.Contains(ps[0].Problem, "not created") {
		t.Errorf("%+v", ps)
	}
	c, _, _ := Cancel(cancelledReservation(), opt)
	if !c.NotCreated(opt.BusinessDate) || c.NotCreated("2026-06-30") || c.NotCreated("") {
		t.Error("NotCreated")
	}
}
