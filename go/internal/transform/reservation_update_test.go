package transform

import (
	"encoding/json"
	"strings"
	"testing"
)

// cloudRes is a getReservation reservation in the shape UAT answered (2026-11-02, 915949 and
// 915989), with made-up values.
const cloudRes = `{
  "reservationStatus": "Reserved",
  "reservationIdList": [{"id": "900", "type": "Reservation"}],
  "comments": [
    {"comment": {"text": {"value": "old text"}, "commentTitle": "Reservation Notes", "notificationLocation": "RESERVATION", "type": "RESERVATION"}, "id": "61", "type": "Comment"},
    {"comment": {"text": {"value": "cashier"}, "commentTitle": "Reservation Notes", "notificationLocation": "CASHIER", "type": "CAS"}, "id": "62", "type": "Comment"},
    {"comment": {"text": {"value": "cloud only"}, "commentTitle": "Other", "type": "GEN"}, "id": "63", "type": "Comment"}
  ],
  "traces": [
    {"timeInfo": {"traceOn": "2025-12-30 10:00:00.0", "traceTime": "10:00"}, "departmentId": "HSK", "traceText": "Extra bed ready", "resolveInfo": {}, "type": "ResvTraceId", "idContext": "OPERA", "id": "71"}
  ],
  "alerts": [
    {"code": "ALERT", "area": "Reservation", "description": "Paid online", "screenNotification": true, "printerNotification": false, "type": "Alert", "idContext": "OPERA", "id": "81"}
  ],
  "reservationPackages": [
    {"consumptionDetails": {"defaultQuantity": 1, "totalQuantity": 2}, "packageCode": "BFADV", "internalId": 576792, "startDate": "2025-12-30", "endDate": "2025-12-31"}
  ],
  "preferenceCollection": [{"preference": [{"preferenceValue": "NS", "preferenceId": "1"}], "preferenceType": "SPECIALS"}],
  "reservationPaymentMethods": [{"paymentMethod": "CA", "folioView": 1}],
  "inventoryItems": {},
  "reservationGuests": [{"profileInfo": {"profileIdList": [{"id": "7001", "type": "Profile"}]}}],
  "roomStay": {
    "arrivalDate": "2025-12-30", "departureDate": "2026-01-01", "bookingMedium": "WEB", "bookingMediumDescription": "Web",
    "printRate": false, "roomNumberLocked": false, "registrationNumber": "1", "total": {"amountBeforeTax": 200},
    "currentRoomInfo": {"roomId": "0121"}, "guarantee": {"guaranteeCode": "6PM"},
    "roomRates": [{"start": "2025-12-30", "end": "2025-12-31", "ratePlanCode": "RACK", "roomType": "SK", "roomId": "0121",
      "guestCounts": {"adults": 2, "children": 0}, "rates": {"rate": [{"base": {"amountBeforeTax": 100}, "start": "2025-12-30", "end": "2025-12-31"}]}}]
  }
}`

func parsedCloud(t *testing.T, raw string) CloudReservation {
	t.Helper()
	c, err := ParseCloudReservation(json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// updBody is the V5 version: departure +1, a new amount, the note text changed, a new trace,
// the same alert, the package unchanged, a new preference, the same payment method.
func updBody() *ReservationBody {
	return &ReservationBody{Reservations: ReservationList{Reservation: []ReservationItem{{
		HotelID:             "HRSSG",
		RoomStayReservation: true,
		ReservationStatus:   "Reserved",
		ExternalReferences:  []ExternalReference{{ID: "123", IDContext: "PMSID"}},
		Comments: []ResCommentInfo{
			{Comment: ResComment{CommentTitle: "Reservation Notes", NotificationLocation: "RESERVATION", Text: CommentText{Value: "new text"}, Type: "RESERVATION"}},
			{Comment: ResComment{CommentTitle: "Reservation Notes", NotificationLocation: "CASHIER", Text: CommentText{Value: "cashier"}, Type: "CAS"}},
		},
		Traces: []ResTrace{
			{DepartmentID: "HSK", TimeInfo: TraceTimeInfo{TraceOn: "2025-12-30 10:00:00.0"}, TraceText: "Extra bed ready"},
			{DepartmentID: "FO", TimeInfo: TraceTimeInfo{TraceOn: "2025-12-31 09:00:00.0"}, TraceText: "Late checkout"},
		},
		Alerts:                    []ResAlert{{Area: "Reservation", Code: "ALERT", Description: "Paid online", ScreenNotification: true}},
		ReservationPackages:       []ResPackage{{PackageCode: "BFADV", StartDate: "2025-12-30", EndDate: "2025-12-31", ConsumptionDetails: PackageConsumption{DefaultQuantity: 1}}},
		PreferenceCollection:      []ResPreferenceGroup{{PreferenceType: "SPECIALS", Preference: []ResPreference{{PreferenceValue: "NS"}, {PreferenceValue: "EAR"}}}},
		ReservationPaymentMethods: []ResPaymentMethod{{FolioView: 1, PaymentMethod: "CA"}},
		ReservationGuests:         []ResGuestInfo{{Primary: true, ProfileInfo: ProfileInfo{ProfileIDList: []IDRef{{ID: "7001", Type: "Profile"}}}}},
		RoomStay: &ResRoomStay{
			ArrivalDate: "2025-12-30", DepartureDate: "2026-01-02", Guarantee: &ResGuarantee{GuaranteeCode: "6PM"},
			RoomRates: []ResRoomRate{{Start: "2025-12-30", End: "2026-01-01", RatePlanCode: "RACK", RoomType: "SK", NumberOfUnits: 1,
				GuestCounts: ResGuestCounts{Adults: 2},
				Rates:       ResRates{Rate: []ResRate{{Base: RateBase{AmountBeforeTax: 120}, Start: "2025-12-30", End: "2026-01-01"}}}}},
		},
	}}}}
}

func updated(t *testing.T, b *ReservationBody, cloud string) (map[string]any, ReservationUpdateExpect, []Problem) {
	t.Helper()
	u, want, ps := ReservationUpdate(b, parsedCloud(t, cloud), "900")
	if len(u.Reservations) != 1 {
		t.Fatalf("reservations = %d", len(u.Reservations))
	}
	var r map[string]any
	if err := json.Unmarshal(encode(t, u.Reservations[0]), &r); err != nil {
		t.Fatal(err)
	}
	return r, want, ps
}

func TestReservationUpdateBody(t *testing.T) {
	body := updBody()
	body.Reservations.Reservation[0].OverrideInventoryCheck = true // phase 25a: create only
	r, _, ps := updated(t, body, cloudRes)
	for _, k := range []string{"externalReferences", "reservationStatus", "computedReservationStatus", "inventoryItems", "overrideRoomOwnership", "overrideInventoryCheck"} {
		if _, ok := r[k]; ok {
			t.Errorf("%s sent in the update", k)
		}
	}
	if got := compact(t, r["reservationIdList"]); got != `[{"id":"900","type":"Reservation"}]` {
		t.Errorf("reservationIdList = %s", got)
	}
	stay := r["roomStay"].(map[string]any)
	if stay["bookingMedium"] != "WEB" || stay["printRate"] != false || stay["departureDate"] != "2026-01-02" {
		t.Errorf("room stay = %s", compact(t, stay))
	}
	for _, k := range []string{"total", "registrationNumber", "currentRoomInfo", "bookingMediumDescription"} {
		if _, ok := stay[k]; ok {
			t.Errorf("read-only room stay field %s sent back", k)
		}
	}
	night := stay["roomRates"].([]any)[0].(map[string]any)
	if night["roomId"] != "0121" {
		t.Errorf("night without a V5 room lost the cloud room: %v", night["roomId"])
	}
	if _, ok := r["reservationPaymentMethods"]; ok {
		t.Error("unchanged payment method sent")
	}
	if _, ok := r["alerts"]; ok {
		t.Error("unchanged alert sent")
	}
	if _, ok := r["reservationPackages"]; ok {
		t.Error("unchanged package sent")
	}
	if got := compact(t, r["preferenceCollection"]); got != `[{"preference":[{"preferenceValue":"EAR"}],"preferenceType":"SPECIALS"}]` {
		t.Errorf("preferences = %s", got)
	}
	if got := compact(t, r["reservationGuests"]); !strings.Contains(got, `"profile":{},"profileIdList":[{"id":"7001"`) {
		t.Errorf("guests = %s", got)
	}
	if got := compact(t, r["traces"]); got != `[{"departmentId":"FO","timeInfo":{"traceOn":"2025-12-31 09:00:00.0","traceTime":"09:00"},"traceText":"Late checkout"}]` {
		t.Errorf("traces = %s", got)
	}
	if !problemSays(ps, "note in OPERA Cloud (id 63)") {
		t.Errorf("cloud-only note not warned: %v", ps)
	}
	if HasErrors(ps) {
		t.Errorf("errors: %v", ps)
	}
}

func TestReservationUpdateComments(t *testing.T) {
	b := updBody()
	b.Reservations.Reservation[0].Comments = append(b.Reservations.Reservation[0].Comments,
		ResCommentInfo{Comment: ResComment{CommentTitle: "Arrival", Text: CommentText{Value: "late"}, Type: "RESERVATION"}})
	r, want, _ := updated(t, b, cloudRes)
	got := compact(t, r["comments"])
	const changed = `{"comment":{"commentTitle":"Reservation Notes","notificationLocation":"RESERVATION","text":{"value":"new text"},"type":"RESERVATION"},"id":"61","type":"Comment"}`
	const added = `{"comment":{"commentTitle":"Arrival","text":{"value":"late"},"type":"RESERVATION"}}`
	if got != "["+changed+","+added+"]" {
		t.Errorf("comments = %s", got)
	}
	if want.Counts[KindResNote] != 4 {
		t.Errorf("notes expected after = %d, want 4 (3 + 1 added, the changed one in place)", want.Counts[KindResNote])
	}
}

func TestReservationUpdateTracesAlerts(t *testing.T) {
	b := updBody()
	it := &b.Reservations.Reservation[0]
	it.Traces[0].TraceText = "Extra bed ready, checked"
	it.Alerts[0].Description = "Paid online, receipt sent"
	r, _, _ := updated(t, b, cloudRes)
	if got := compact(t, r["traces"]); !strings.Contains(got, `"id":"71"`) || !strings.Contains(got, `"type":"ResvTraceId"`) || !strings.Contains(got, "checked") {
		t.Errorf("changed trace = %s", got)
	}
	if got := compact(t, r["alerts"]); !strings.Contains(got, `"id":"81"`) || !strings.Contains(got, `"type":"Alert"`) {
		t.Errorf("changed alert = %s", got)
	}
}

func TestReservationUpdatePackages(t *testing.T) {
	b := updBody()
	it := &b.Reservations.Reservation[0]
	it.ReservationPackages[0].EndDate = "2026-01-01"
	it.ReservationPackages = append(it.ReservationPackages, ResPackage{PackageCode: "PARK", StartDate: "2025-12-30", EndDate: "2026-01-01", ConsumptionDetails: PackageConsumption{DefaultQuantity: 1}})
	r, want, ps := updated(t, b, cloudRes)
	got := compact(t, r["reservationPackages"])
	if !strings.Contains(got, `"internalId":576792`) || !strings.Contains(got, `"endDate":"2026-01-01","internalId"`) || !strings.Contains(got, `"packageCode":"PARK"`) {
		t.Errorf("packages = %s", got)
	}
	if strings.Count(got, "internalId") != 1 {
		t.Errorf("new package sent with an id: %s", got)
	}
	if want.Counts["package"] != 2 || HasErrors(ps) {
		t.Errorf("packages after = %d, problems %v", want.Counts["package"], ps)
	}
	noID := strings.Replace(cloudRes, `"internalId": 576792,`, "", 1)
	_, _, ps = updated(t, b, noID)
	if !HasErrors(ps) {
		t.Error("changed package without a cloud id is not an error")
	}
}

func TestReservationUpdatePayment(t *testing.T) {
	b := updBody()
	b.Reservations.Reservation[0].ReservationPaymentMethods = []ResPaymentMethod{{FolioView: 1, PaymentMethod: "MC",
		PaymentCard: &ResPaymentCard{CardNumber: "{{token:123:4444}}", CardOrToken: "Token"}}}
	r, want, _ := updated(t, b, cloudRes)
	if got := compact(t, r["reservationPaymentMethods"]); !strings.Contains(got, `"paymentMethod":"MC"`) || !strings.Contains(got, "{{token:123:4444}}") {
		t.Errorf("payment = %s", got)
	}
	if want.Payments[1] != "MC" {
		t.Errorf("payments expected = %v", want.Payments)
	}
}

func TestReservationUpdateInventoryItems(t *testing.T) {
	b := updBody()
	b.Reservations.Reservation[0].InventoryItems = &ResInventoryItems{Item: []ResInventoryItem{{Item: InventoryItemCode{Code: "CRIB"}, Quantity: 1}}}
	r, _, ps := updated(t, b, cloudRes)
	if _, ok := r["inventoryItems"]; ok {
		t.Error("inventory items sent")
	}
	if !problemSays(ps, "inventory items differ") {
		t.Errorf("changed items not reported: %v", ps)
	}
}

func TestReservationUpdateReadBack(t *testing.T) {
	_, want, _ := updated(t, updBody(), cloudRes)
	before := parsedCloud(t, cloudRes)
	if d := CheckReservationUpdate(want, before); len(d) == 0 {
		t.Fatal("read-back of the old version passes")
	}
	after := cloudAfterUpdate()
	if d := CheckReservationUpdate(want, parsedCloud(t, after)); len(d) > 0 {
		t.Errorf("read-back differs: %v", d)
	}
	doubled := strings.Replace(after, `"id": "72"}`, `"id": "72"}, {"timeInfo": {"traceOn": "2025-12-31 09:00:00.0"}, "departmentId": "FO", "traceText": "Late checkout", "id": "73"}`, 1)
	if d := CheckReservationUpdate(want, parsedCloud(t, doubled)); len(d) == 0 {
		t.Error("a doubled trace passes the read-back")
	}
}

// cloudAfterUpdate is cloudRes as OPERA Cloud holds it after updBody was put: new stay, note
// text in place, the trace added.
func cloudAfterUpdate() string {
	return strings.NewReplacer(
		`"departureDate": "2026-01-01"`, `"departureDate": "2026-01-02"`,
		`"end": "2025-12-31", "ratePlanCode"`, `"end": "2026-01-01", "ratePlanCode"`,
		`"amountBeforeTax": 100}, "start": "2025-12-30", "end": "2025-12-31"`, `"amountBeforeTax": 120}, "start": "2025-12-30", "end": "2026-01-01"`,
		`"old text"`, `"new text"`,
		`"preferenceValue": "NS", "preferenceId": "1"}`, `"preferenceValue": "NS"}, {"preferenceValue": "EAR"}`,
		`"id": "71"}`, `"id": "71"}, {"timeInfo": {"traceOn": "2025-12-31 09:00:00.0"}, "departmentId": "FO", "traceText": "Late checkout", "id": "72"}`,
	).Replace(cloudRes)
}

// TestReservationUpdateRoomTypeCharged (phase 42a): the update body carries the room type to
// charge; the read-back flags a night charged on another room type, and leaves it alone when
// the body did not send one.
func TestReservationUpdateRoomTypeCharged(t *testing.T) {
	body := updBody()
	body.Reservations.Reservation[0].RoomStay.RoomRates[0].RoomTypeCharged = "DK"
	r, want, _ := updated(t, body, cloudRes)
	rates := r["roomStay"].(map[string]any)["roomRates"].([]any)
	if got := rates[0].(map[string]any)["roomTypeCharged"]; got != "DK" {
		t.Errorf("update body roomTypeCharged = %v", got)
	}
	charged := func(code string) CloudReservation {
		return parsedCloud(t, strings.Replace(cloudAfterUpdate(), `"roomType": "SK"`, `"roomType": "SK", "roomTypeCharged": "`+code+`"`, 1))
	}
	if d := CheckReservationUpdate(want, charged("dk")); len(d) > 0 {
		t.Errorf("same charged type differs: %v", d)
	}
	d := CheckReservationUpdate(want, charged("SK"))
	if len(d) != 3 || !strings.Contains(d[0], "room type to charge SK in the cloud, DK sent") {
		t.Errorf("wrong charged type: %v", d)
	}
	if c := charged("SK"); c.Nights["2025-12-30"].RoomTypeCharged != "SK" {
		t.Errorf("parsed night %+v", c.Nights["2025-12-30"])
	}
	_, plain, _ := updated(t, updBody(), cloudRes)
	if d := CheckReservationUpdate(plain, charged("SK")); len(d) > 0 {
		t.Errorf("charged type compared though not sent: %v", d)
	}
}

func TestReservationUpdatable(t *testing.T) {
	for status, want := range map[string]bool{"Reserved": true, "Requested": true, "InHouse": false, "CheckedOut": false, "Cancelled": false, "NoShow": false} {
		if got := (CloudReservation{Status: status}).Updatable(); got != want {
			t.Errorf("%s: updatable = %v", status, got)
		}
	}
}

func TestPutReservationBodyInSpec(t *testing.T) {
	spec := loadSpec(t, "rsv")
	b := updBody()
	it := &b.Reservations.Reservation[0]
	it.Traces[0].TraceText = "changed"
	it.Alerts[0].Description = "changed"
	it.ReservationPackages[0].EndDate = "2026-01-01"
	it.ReservationPaymentMethods[0].PaymentMethod = "VA"
	r, _, _ := updated(t, b, cloudRes)
	var v any
	if err := json.Unmarshal(encode(t, PutReservationBody{Reservations: []map[string]any{r}}), &v); err != nil {
		t.Fatal(err)
	}
	if bad := spec.unknownKeys("putReservation", v, &schema{Ref: "#/definitions/changeReservation"}); len(bad) > 0 {
		t.Errorf("keys not in the spec: %v", bad)
	}
}

func problemSays(ps []Problem, text string) bool {
	for _, p := range ps {
		if strings.Contains(p.Problem, text) {
			return true
		}
	}
	return false
}

// TestReservationUpdateTraceLostTime: UAT 919310 (2026-11-02) kept only the date of a trace
// changed without traceTime, next to another trace of the same department and day. The next
// update pairs the V5 trace with it by its text (not by order or time), sends it with its id and
// the time again, and adds nothing.
func TestReservationUpdateTraceLostTime(t *testing.T) {
	cloud := strings.Replace(cloudRes, `{"timeInfo": {"traceOn": "2025-12-30 10:00:00.0", "traceTime": "10:00"}, "departmentId": "HSK", "traceText": "Extra bed ready", "resolveInfo": {}, "type": "ResvTraceId", "idContext": "OPERA", "id": "71"}`,
		`{"timeInfo": {"traceOn": "2025-12-30 14:00:00.0", "traceTime": "14:00"}, "departmentId": "HSK", "traceText": "Rollaway Request", "resolveInfo": {}, "type": "ResvTraceId", "idContext": "OPERA", "id": "70"},
		 {"timeInfo": {"traceOn": "2025-12-30"}, "departmentId": "HSK", "traceText": "Extra bed ready, checked", "resolveInfo": {}, "type": "ResvTraceId", "idContext": "OPERA", "id": "71"}`, 1)
	b := updBody()
	b.Reservations.Reservation[0].Traces[0].TraceText = "Extra bed ready, checked"
	r, want, ps := updated(t, b, cloud)
	got := compact(t, r["traces"])
	if !strings.Contains(got, `"id":"71","timeInfo":{"traceOn":"2025-12-30 10:00:00.0","traceTime":"10:00"}`) || strings.Contains(got, `"id":"70"`) {
		t.Errorf("traces = %s", got)
	}
	if want.Counts[KindResTrace] != 3 || !problemSays(ps, "trace in OPERA Cloud (id 70)") {
		t.Errorf("traces after = %d (want 2 + the new FO one), problems %v", want.Counts[KindResTrace], ps)
	}
}

// TestReservationUpdateMarketSource (phase 43a): the read-back flags a night on another market or
// source, compared only when the body sent one.
func TestReservationUpdateMarketSource(t *testing.T) {
	body := updBody()
	body.Reservations.Reservation[0].RoomStay.RoomRates[0].MarketCode = "CLS"
	body.Reservations.Reservation[0].RoomStay.RoomRates[0].SourceCode = "WEB"
	_, want, _ := updated(t, body, cloudRes)
	cloud := func(mkt, src string) CloudReservation {
		return parsedCloud(t, strings.Replace(cloudAfterUpdate(), `"roomType": "SK"`, `"roomType": "SK", "marketCode": "`+mkt+`", "sourceCode": "`+src+`"`, 1))
	}
	if d := CheckReservationUpdate(want, cloud("cls", "WEB")); len(d) > 0 {
		t.Errorf("same market and source differ: %v", d)
	}
	d := CheckReservationUpdate(want, cloud("CIV", "WEB"))
	if len(d) != 3 || !strings.Contains(d[0], "market CIV in the cloud, CLS sent") {
		t.Errorf("wrong market: %v", d)
	}
	if d := CheckReservationUpdate(want, cloud("CLS", "GDS")); len(d) != 3 || !strings.Contains(d[0], "source GDS in the cloud, WEB sent") {
		t.Errorf("wrong source: %v", d)
	}
	if c := cloud("CIV", "GDS"); c.Nights["2025-12-30"].Market != "CIV" || c.Nights["2025-12-30"].Source != "GDS" {
		t.Errorf("parsed night %+v", c.Nights["2025-12-30"])
	}
	_, plain, _ := updated(t, updBody(), cloudRes)
	if d := CheckReservationUpdate(plain, cloud("CIV", "GDS")); len(d) > 0 {
		t.Errorf("market compared though not sent: %v", d)
	}
}
