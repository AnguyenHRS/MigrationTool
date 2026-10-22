package transform

import (
	"encoding/json"
	"strings"
	"testing"
)

// stay904252 is the room stay of UAT reservation 904252 after its block was removed (trimmed).
const stay904252 = `{"arrivalDate":"2025-11-21","departureDate":"2025-11-24","bookingMedium":"SM",
	"guarantee":{"guaranteeCode":"GDEF","shortDescription":"Group Definite"},"guestCounts":{"adults":1,"children":0},
	"registrationNumber":"7","total":{"amountBeforeTax":660},"totalPoints":{"points":0},
	"roomRates":[
	{"start":"2025-11-21","end":"2025-11-21","ratePlanCode":"RACK","roomType":"S1TB","bookingMedium":"SM","marketCode":"GCO","marketCodeDescription":"Group - Corporate","rates":{"rate":[{"base":{"amountBeforeTax":220}}]}},
	{"start":"2025-11-22","end":"2025-11-22","ratePlanCode":"RACK","roomType":"S1TB","bookingMedium":"SM","marketCode":"GCO","marketCodeDescription":"Group - Corporate","rates":{"rate":[{"base":{"amountBeforeTax":220}}]}}]}`

// TestBlockLinkBody: the room stay goes back in full (booking medium included) without the
// computed and description fields, and every night gets the block.
func TestBlockLinkBody(t *testing.T) {
	raw, err := BlockLinkBody("HRSSG", "904252", json.RawMessage(stay904252), "159564")
	if err != nil {
		t.Fatal(err)
	}
	var b struct {
		Reservations []struct {
			HotelID           string          `json:"hotelId"`
			ReservationIDList []IDRef         `json:"reservationIdList"`
			RoomStay          json.RawMessage `json:"roomStay"`
		} `json:"reservations"`
	}
	if err := json.Unmarshal(raw, &b); err != nil || len(b.Reservations) != 1 {
		t.Fatalf("%s %v", raw, err)
	}
	r := b.Reservations[0]
	stay := string(r.RoomStay)
	if r.HotelID != "HRSSG" || r.ReservationIDList[0] != (IDRef{ID: "904252", Type: "Reservation"}) ||
		!strings.Contains(stay, `"bookingMedium":"SM"`) || !strings.Contains(stay, `"guaranteeCode":"GDEF"`) ||
		strings.Contains(stay, "marketCodeDescription") || strings.Contains(stay, "registrationNumber") || strings.Contains(stay, "totalPoints") {
		t.Errorf("body %s", raw)
	}
	if !RoomStayInBlock(r.RoomStay, "159564") || RoomStayInBlock(r.RoomStay, "1") || RoomStayInBlock(json.RawMessage(stay904252), "159564") {
		t.Error("RoomStayInBlock")
	}
	if _, err := BlockLinkBody("HRSSG", "904252", json.RawMessage(stay904252), ""); err == nil {
		t.Error("empty block ID accepted")
	}
	if _, err := BlockLinkBody("HRSSG", "904252", json.RawMessage(`{"roomRates":[]}`), "1"); err == nil {
		t.Error("no room rates accepted")
	}
}

// TestReservationBlockLater: an empty block ID leaves reservationBlock out of the create.
func TestReservationBlockLater(t *testing.T) {
	x := minimalReservation()
	x.RoomStays[0].InventoryBlockCode = "TST130626X"
	opt := goldenReservationOptions(t)
	opt.BlockID = func(string) string { return "" }
	b, ps := Reservation(x, opt)
	if HasErrors(ps) {
		t.Fatal(ps)
	}
	raw, _ := json.Marshal(b)
	if strings.Contains(string(raw), "reservationBlock") {
		t.Errorf("block sent: %s", raw)
	}
	opt.BlockID = func(string) string { return "159564" }
	b, _ = Reservation(x, opt)
	raw, _ = json.Marshal(b)
	if !strings.Contains(string(raw), `"reservationBlock":{"blockIdList":[{"id":"159564","type":"Block"}]}`) {
		t.Errorf("block missing: %s", raw)
	}
}
