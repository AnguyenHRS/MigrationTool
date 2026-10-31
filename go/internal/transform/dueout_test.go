package transform

import (
	"strings"
	"testing"

	"oxi2ohip/internal/oxi"
)

// TestDueOutDayUse: an in-house stay departing on the business date is posted as a day use
// on it, with dueOutRatePlanCode and the V5 amount of the last night (phase 18g).
func TestDueOutDayUse(t *testing.T) {
	x := minimalReservation() // 2026-06-30, 2 nights: departs 2026-07-02
	x.RoomStays[0].ReservationStatusType = "INHOUSE"
	night := func(start, amount string) oxi.Rate {
		return oxi.Rate{Amount: &oxi.Amount{CurrencyCode: "MYR", ValueNum: amount}, Discount: &oxi.Discount{ValueNum: "0"},
			TimeSpan: &oxi.TimeSpan{StartTime: start + "T00:00:00.000", NumberOfTimeUnits: "1"}, Adults: "2", Children: "0", RateRoomType: "SUAT"}
	}
	// the last night (2026-07-01) is listed first: the row that starts last gives the amount
	x.RoomStays[0].RatePlans[0].Rates = []oxi.Rate{night("2026-07-01", "400"), night("2026-06-30", "382.5")}

	opt := goldenReservationOptions(t)
	opt.BusinessDate, opt.DueOutRatePlanCode = "2026-07-02", "NORATE" // a rate plan of the test catalogue
	if _, past := ReservationPast(x, opt); past || !DueOut(x, opt) {
		t.Fatal("due-out is past")
	}
	body, ps := Reservation(x, opt)
	if body == nil || HasErrors(ps) {
		t.Fatalf("problems %+v", ps)
	}
	rs := body.Reservations.Reservation[0].RoomStay
	rr := rs.RoomRates[0]
	switch {
	case rs.ArrivalDate != "2026-07-02" || rs.DepartureDate != "2026-07-02":
		t.Errorf("stay %s..%s", rs.ArrivalDate, rs.DepartureDate)
	case rr.Start != "2026-07-02" || rr.End != "2026-07-02" || rr.RatePlanCode != "NORATE" || !rr.FixedRate:
		t.Errorf("room rate %+v", rr)
	case len(rr.Rates.Rate) != 1 || rr.Rates.Rate[0].Base.AmountBeforeTax != 400 || rr.Rates.Rate[0].Start != "2026-07-02" || rr.Rates.Rate[0].End != "2026-07-02":
		t.Errorf("rates %+v", rr.Rates.Rate)
	}
	found := false
	for _, p := range ps {
		found = found || strings.Contains(p.Problem, "posted as a day use with rate NORATE")
	}
	if !found {
		t.Errorf("no day-use warning: %+v", ps)
	}
	if st, _, ok := CheckIn(x, opt); !ok || st.Arrival != "2026-07-02" {
		t.Errorf("check-in arrival %+v", st)
	}
}

// TestDueOutRules: without the setting a due-out stays Ignore (with a hint); a code missing in
// the catalogue is an error; a reserved stay departing on the business date stays Ignore.
func TestDueOutRules(t *testing.T) {
	x := minimalReservation()
	x.RoomStays[0].ReservationStatusType = "INHOUSE"
	opt := goldenReservationOptions(t)
	opt.BusinessDate = "2026-07-02"
	body, ps := Reservation(x, opt)
	if body != nil || len(ps) != 1 || !strings.Contains(ps[0].Problem, "set dueOutRatePlanCode") {
		t.Errorf("unset: body %v, %+v", body != nil, ps)
	}

	opt.DueOutRatePlanCode = "CUTOFF" // not a rate plan of the test catalogue
	if _, ps := Reservation(x, opt); !hasField(ps, "dueOutRatePlanCode CUTOFF is not a rate plan") {
		t.Errorf("unknown code: %+v", ps)
	}

	x.RoomStays[0].ReservationStatusType = "RESERVED"
	if _, past := ReservationPast(x, opt); !past {
		t.Error("a reserved stay departing on the business date is not past")
	}
	opt.BusinessDate = "2026-07-03"
	x.RoomStays[0].ReservationStatusType = "INHOUSE"
	if _, past := ReservationPast(x, opt); !past {
		t.Error("an in-house stay that departed before the business date is not past")
	}
}

func hasField(ps []Problem, sub string) bool {
	for _, p := range ps {
		if strings.Contains(p.Problem, sub) && p.Severity == SeverityError {
			return true
		}
	}
	return false
}
