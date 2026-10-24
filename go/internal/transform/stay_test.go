package transform

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/oxi"
)

// stayResolver maps the codes of minimalStay explicitly (no catalogue).
func stayResolver(t *testing.T) Resolver {
	t.Helper()
	dir := t.TempDir()
	for name, collection := range map[string]string{
		"RoomTypesMapping": `{"KING":["A1K"]}`, "RoomsMapping": `{"101":["0501"]}`, "RatePlanMapping": `{"BAR":["CR5AB"]}`,
		"MarketCodesMapping": `{"LEI":["CCR"]}`, "SourceCodesMapping": `{"WEB":["DIR"]}`, "BookingMediumMapping": `{"WWW":["WWW"]}`,
		"PaymentTypesMapping": `{"CA":["CA"]}`, "MembershipTypesMapping": `{"GHA":["GHA"]}`, "RevenueBucketCodesMapping": `{"RM":["001"]}`,
	} {
		os.WriteFile(filepath.Join(dir, name+".json"), []byte(`{"defaultValue":"","migrateAsIs":false,"collection":`+collection+`}`), 0o644)
	}
	set, err := mapping.Load(dir)
	if err != nil || len(set.Problems) > 0 {
		t.Fatal(err, set.Problems)
	}
	return Resolver{Mapping: set}
}

// minimalStay is a two-night checked-out stay with a company, a reservation contact, a
// membership and room revenue on the first night.
func minimalStay() *oxi.Stay {
	return &oxi.Stay{
		ReservationID: "2104493", ResortLegNo: "1", ConfirmationLegNo: "1", ReservationStatus: "CHECKED OUT",
		BookDate: "2020-01-17T00:00:00.000", ActualArrival: "2020-02-09T00:00:00.000", ActualDeparture: "2020-02-11T00:00:00.000",
		Adults: "2", Children: "0", Complimentary: "N", RoomCategory: "A1K", RoomNumber: "0501", RateCode: "CR5AB",
		Rate: &oxi.Amount{CurrencyCode: "IDR", ValueNum: "1363636"}, CurrencyCode: "IDR", SourceCode: "DIR", MarketCode: "CCR",
		Channel: "WWW", PaymentMethod: "CA", TotalRevenue: "2527272", RoomRevenue: "2527272",
		GuestID: "1091756", CompanyID: "1262701", ResvContactID: "1695858",
		DailyRates: []oxi.StayDailyRate{
			{TrxDate: "2020-02-09", RateCode: "CR5AB", MarketCode: "CCR", Rate: &oxi.Amount{CurrencyCode: "IDR", ValueNum: "1363636"}, RoomNumber: "0501", PseudoRoom: "0", RoomCategory: "A1K"},
			{TrxDate: "2020-02-10", RateCode: "CR5AB", MarketCode: "CCR", Rate: &oxi.Amount{CurrencyCode: "IDR", ValueNum: "1363636"}, RoomNumber: "0501", PseudoRoom: "0", RoomCategory: "A1K"},
		},
		DailyRevenues: []oxi.StayRevenue{
			{TrxDate: "2020-02-09", FolioWindow: "1", RevenueType: "001", Amount: &oxi.Amount{CurrencyCode: "IDR", ValueNum: "2527272"}},
			{TrxDate: "2020-02-10", FolioWindow: "1", RevenueType: "001", Amount: &oxi.Amount{CurrencyCode: "IDR", ValueNum: "0"}},
		},
		Memberships: []oxi.StayMembership{{Type: "GHA", Number: "8014728325"}},
	}
}

// TestStay (phase 12): every field of the V5 stay lands in the stay record, codes mapped, the
// profiles as cloud IDs (placeholders offline), the dates as YYYY-MM-DD, a zero revenue left out.
func TestStay(t *testing.T) {
	ids := map[string]string{"1091756": "7001", "1262701": "7002", "1695858": "7003"}
	b, ps := Stay(minimalStay(), StayOptions{Resolver: stayResolver(t), HotelID: "AJM", ProfileID: func(v string) string { return ids[v] }})
	if len(ps) > 0 {
		t.Fatalf("problems %+v", ps)
	}
	raw, _ := json.Marshal(b)
	for _, want := range []string{
		`"hotelId":"AJM"`, `"arrivalDate":"2020-02-09"`, `"departureDate":"2020-02-11"`, `"bookingDate":"2020-01-17"`,
		`"confirmationNumber":"2104493"`, `"externalReservationId":"2104493"`, `"reservationStatus":"CHECKED OUT"`,
		`"guestNameId":"7001"`, `"companyId":"7002"`, `"roomType":"KING"`, `"roomId":"101"`, `"baseRateCode":"BAR"`,
		`"sourceCode":"WEB"`, `"channel":"WWW"`, `"paymentMethod":"CA"`, `"marketCode":"LEI"`, `"rateCode":"BAR"`,
		`"transactionDate":"2020-02-10"`, `{"nameId":"7003","profileRole":"CONTACT_RESV"}`, `"membershipType":"GHA"`,
		`"stayRevenues":[{"revenueAmount":2527272,"revenueBucketCode":"RM","transactionDate":"2020-02-09"}]`,
	} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("body lacks %s\n%s", want, raw)
		}
	}
	if strings.Contains(string(raw), `""`) {
		t.Errorf("empty value sent: %s", raw)
	}
	if b, _ := Stay(minimalStay(), StayOptions{Resolver: stayResolver(t)}); b.StayRecord.StayRecordsList[0].GuestNameID != "{{profile:1091756}}" {
		t.Error("offline guest not a placeholder")
	}
	if got := StayProfileIDs(minimalStay()); strings.Join(got, ",") != "1091756,1262701,1695858" || StayID(minimalStay()) != "2104493.1" {
		t.Errorf("profiles %v id %s", got, StayID(minimalStay()))
	}
}

// TestStayProblems: unmapped codes, a status OPERA Cloud does not take, a cancelled stay without
// its date and a stay without source or market are errors (hard rule 1).
func TestStayProblems(t *testing.T) {
	opt := StayOptions{Resolver: stayResolver(t), HotelID: "AJM"}
	for _, c := range []struct {
		edit  func(*oxi.Stay)
		field string
	}{
		{func(x *oxi.Stay) { x.RoomCategory = "ZZZ" }, "pmsRoomCategory"},
		{func(x *oxi.Stay) { x.DailyRevenues[0].RevenueType = "018" }, "DailyRevenues/DailyRevenue[1]/revenueType"},
		{func(x *oxi.Stay) { x.ReservationStatus = "RESERVED" }, "reservationStatus"},
		{func(x *oxi.Stay) { x.ReservationStatus = "CANCELLED" }, "cancellationDate"},
		{func(x *oxi.Stay) { x.SourceCode = "" }, "sourceCode"},
		{func(x *oxi.Stay) { x.MarketCode = ""; x.DailyRates = nil }, "marketCode"},
		{func(x *oxi.Stay) { x.GuestID = "" }, "pmsGuestId"},
	} {
		x := minimalStay()
		c.edit(x)
		_, ps := Stay(x, opt)
		if findProblem(ps, c.field) == nil || !HasErrors(ps) {
			t.Errorf("%s: %+v", c.field, ps)
		}
	}
}
