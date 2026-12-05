package transform

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"oxi2ohip/internal/oxi"
)

// minimalReservation is a valid one-night booking with a guest, an agent and a card.
func minimalReservation() *oxi.Reservation {
	return &oxi.Reservation{
		ReservationID: "100",
		RoomStays: []oxi.RoomStay{{
			ReservationStatusType: "RESERVED",
			TimeSpan:              &oxi.TimeSpan{StartTime: "2026-06-30T00:00:00.000", NumberOfTimeUnits: "2"},
			RoomInventoryCode:     "SUAT",
			ChannelCode:           "SM",
			MarketSegmentCode:     "OAPR",
			SourceCode:            "OTA",
			GuaranteeInfo:         &oxi.GuaranteeInfo{MfGuaranteeType: "DPPD"},
			PaymentInstructions:   []oxi.PaymentInstr{{PaymentMethod: "MC", ResCreditCardRPH: "0"}},
			RatePlans: []oxi.RatePlan{{
				RatePlanCode: "O15A4",
				Rates: []oxi.Rate{{
					Amount:   &oxi.Amount{CurrencyCode: "MYR", ValueNum: "382.5"},
					Discount: &oxi.Discount{ValueNum: "0"},
					TimeSpan: &oxi.TimeSpan{StartTime: "2026-06-30T00:00:00.000", NumberOfTimeUnits: "2"},
					Adults:   "2", Children: "0", RateRoomType: "SUAT",
				}},
			}},
		}},
		ResGuests: []oxi.ResGuest{{ArrivalTime: "2026-06-30T00:00:00.000", DepartureTime: "2026-07-02T00:00:00.000"}},
		ResProfiles: []oxi.ResProfile{
			{Profile: &oxi.Profile{ProfileType: "GUEST", ResortProfileID: "500"}},
			{Profile: &oxi.Profile{ProfileType: "TRAVEL", ResortProfileID: "600"}},
		},
		ResCreditCards: []oxi.ResCreditCard{{ResCreditCardRPH: "0", CreditCard: &oxi.CreditCard{
			Number: "XXXXXXXXXXXX2087", Expire: "2026-08-31", HolderName: "Agoda Services",
		}}},
	}
}

func resItem(t *testing.T, b *ReservationBody) ReservationItem {
	t.Helper()
	if b == nil || len(b.Reservations.Reservation) != 1 {
		t.Fatalf("body = %+v", b)
	}
	return b.Reservations.Reservation[0]
}

func TestReservationMinimal(t *testing.T) {
	b, ps := Reservation(minimalReservation(), goldenReservationOptions(t))
	if len(ps) > 0 {
		t.Fatalf("problems: %+v", ps)
	}
	r := resItem(t, b)
	rs := r.RoomStay
	rr := rs.RoomRates[0]
	if rs.ArrivalDate != "2026-06-30" || rs.DepartureDate != "2026-07-02" || rr.Start != "2026-06-30" || rr.End != "2026-07-01" {
		t.Errorf("dates: %+v / %s..%s", rs, rr.Start, rr.End)
	}
	if rate := rr.Rates.Rate[0]; rate.End != "2026-07-01" || rate.Base.AmountBeforeTax != 382.5 {
		t.Errorf("rate: %+v", rate)
	}
	if rs.ExpectedTimes != nil {
		t.Errorf("00:00 times must be left out: %+v", rs.ExpectedTimes)
	}
	if r.ReservationGuests[0].ProfileInfo.ProfileIDList[0].ID != "{{profile:500}}" || rr.StayProfiles[0].ProfileIDList[0].ID != "{{profile:600}}" || rr.StayProfiles[0].ReservationProfileType != "TravelAgent" {
		t.Errorf("profiles: %+v %+v", r.ReservationGuests, rr.StayProfiles)
	}
	u := r.UserDefinedFields.CharacterUDFs
	if !r.ReservationGuests[0].Primary {
		t.Error("guest not primary")
	}
	if len(u) != 2 || u[0].Value != "AJM-100" || u[1].Value != "AJM-500" {
		t.Errorf("UDF stamps: %+v", u)
	}
}

// Hard rule 2: the body carries the placeholder only, with or without a token file.
func TestReservationCardIsPlaceholderOnly(t *testing.T) {
	opt := goldenReservationOptions(t)
	for _, tc := range []struct {
		name     string
		hasToken func(string, string) bool
		wantCard bool
	}{
		{"no token file", nil, true},
		{"token found", func(r, l string) bool { return r == "100" && l == "2087" }, true},
		{"no token for the card", func(string, string) bool { return false }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opt.HasToken = tc.hasToken
			b, ps := Reservation(minimalReservation(), opt)
			pm := resItem(t, b).ReservationPaymentMethods[0]
			if !tc.wantCard {
				if pm.PaymentCard != nil || findProblem(ps, "ResCreditCard/CreditCard") == nil {
					t.Errorf("card without token must be dropped with a warning: %+v %+v", pm, ps)
				}
				return
			}
			c := pm.PaymentCard
			if c == nil || c.CardNumber != "{{token:100:2087}}" || c.CardOrToken != "Token" || c.CardNumberLast4Digits != "2087" || c.ExpirationDate != "2026-08-31" {
				t.Errorf("card: %+v", c)
			}
			out := string(encode(t, b))
			if regexp.MustCompile(`\d{13,19}`).MatchString(out) || strings.Contains(out, "XXXX") {
				t.Errorf("card number in output:\n%s", out)
			}
			if !TokenPlaceholderPattern.MatchString(out) {
				t.Error("placeholder pattern does not match the output")
			}
		})
	}
}

func TestReservationUDFs(t *testing.T) {
	udf := func(col, val string) oxi.Udf {
		return oxi.Udf{Definition: oxi.UdfDefinition{PmsTableName: "RESERVATION_NAME", PmsColumnName: col}, Value: val}
	}
	for _, tc := range []struct {
		name     string
		in       []oxi.Udf
		want     []UDF
		problems []string // field codes of the expected warnings
	}{
		{"none: stamps only", nil, []UDF{{"UDFC14", "AJM-100"}, {"UDFC15", "AJM-500"}}, nil},
		{"values before the stamps, empty ones skipped",
			[]oxi.Udf{udf("UDFC23", "OTA"), udf("UDFC05", ""), udf("udfc04", "X")},
			[]UDF{{"UDFC23", "OTA"}, {"UDFC04", "X"}, {"UDFC14", "AJM-100"}, {"UDFC15", "AJM-500"}}, nil},
		{"stamp column wins",
			[]oxi.Udf{udf("UDFC14", "V5"), udf("UDFC23", "OTA")},
			[]UDF{{"UDFC23", "OTA"}, {"UDFC14", "AJM-100"}, {"UDFC15", "AJM-500"}}, []string{"UDFC14"}},
		{"column twice keeps the first",
			[]oxi.Udf{udf("UDFC23", "A"), udf("UDFC23", "B")},
			[]UDF{{"UDFC23", "A"}, {"UDFC14", "AJM-100"}, {"UDFC15", "AJM-500"}}, []string{"UDFC23"}},
		{"numeric UDF reported",
			[]oxi.Udf{udf("UDFN01", "5")},
			[]UDF{{"UDFC14", "AJM-100"}, {"UDFC15", "AJM-500"}}, []string{"UDFN01"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := minimalReservation()
			x.Udfs = tc.in
			b, ps := Reservation(x, goldenReservationOptions(t))
			if got := resItem(t, b).UserDefinedFields.CharacterUDFs; !reflect.DeepEqual(got, tc.want) {
				t.Errorf("UDFs = %+v, want %+v", got, tc.want)
			}
			var codes []string
			for _, p := range ps {
				if p.Severity != SeverityWarning || !strings.HasPrefix(p.Field, "Udfs/Udf") {
					t.Errorf("unexpected problem: %+v", p)
				}
				codes = append(codes, p.Code)
			}
			if !reflect.DeepEqual(codes, tc.problems) {
				t.Errorf("warnings for %v, want %v (%+v)", codes, tc.problems, ps)
			}
		})
	}
}

// The minimal stay is 2026-06-30..2026-07-02. BEV-1A maps to TAX-IAN (mapping/); TAX-AAN is in
// the catalogue under its own code.
func TestReservationPackages(t *testing.T) {
	svc := func(code, begin, end, qty string) oxi.Service {
		return oxi.Service{ServiceInventoryCode: code, Quantity: qty,
			ServicePrices: []oxi.ServicePrice{{BeginDate: begin, EndDate: end, UnitPrice: "10"}}}
	}
	pkg := func(code, start, end string, q int) ResPackage {
		return ResPackage{PackageCode: code, StartDate: start, EndDate: end, ConsumptionDetails: PackageConsumption{DefaultQuantity: q}}
	}
	for _, tc := range []struct {
		name    string
		in      []oxi.Service
		created func(string) string
		want    []ResPackage
		problem string // field of the expected problem, "" = none
		isError bool
	}{
		{"none", nil, nil, nil, "", false},
		{"mapped, every night", []oxi.Service{svc("BEV-1A", "2026-06-30", "2026-07-01", "1")}, nil,
			[]ResPackage{pkg("TAX-IAN", "2026-06-30", "2026-07-01", 1)}, "", false},
		{"same code, quantity 2, departure day kept", []oxi.Service{svc("TAX-AAN", "2026-06-30", "2026-07-02", "2")}, nil,
			[]ResPackage{pkg("TAX-AAN", "2026-06-30", "2026-07-02", 2)}, "", false},
		{"made by the tool", []oxi.Service{svc("NEWPKG", "2026-06-30", "2026-07-01", "1")}, func(v string) string { return map[string]string{"NEWPKG": "NEWPKG"}[v] },
			[]ResPackage{pkg("NEWPKG", "2026-06-30", "2026-07-01", 1)}, "", false},
		{"unknown code", []oxi.Service{svc("ZZZ", "2026-06-30", "2026-07-01", "1")}, nil,
			nil, "Services/Service[1]/serviceInventoryCode", true},
		{"after the departure: cut", []oxi.Service{svc("TAX-AAN", "2026-06-30", "2026-07-05", "1")}, nil,
			[]ResPackage{pkg("TAX-AAN", "2026-06-30", "2026-07-02", 1)}, "Services/Service[1]/ServicePrices", false},
		{"outside the stay: left out", []oxi.Service{svc("TAX-AAN", "2026-07-03", "2026-07-04", "1")}, nil,
			nil, "Services/Service[1]/ServicePrices", false},
		{"dates from the time span", []oxi.Service{{ServiceInventoryCode: "TAX-AAN", Quantity: "1",
			TimeSpan: &oxi.TimeSpan{StartTime: "2026-06-30T00:00:00.000", NumberOfTimeUnits: "1"}}}, nil,
			[]ResPackage{pkg("TAX-AAN", "2026-06-30", "2026-07-01", 1)}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := minimalReservation()
			x.Services = tc.in
			opt := goldenReservationOptions(t)
			opt.Package = tc.created
			b, ps := Reservation(x, opt)
			if got := resItem(t, b).ReservationPackages; !reflect.DeepEqual(got, tc.want) {
				t.Errorf("packages = %+v, want %+v", got, tc.want)
			}
			if tc.problem == "" {
				if len(ps) > 0 {
					t.Errorf("problems: %+v", ps)
				}
				return
			}
			if pr := findProblem(ps, tc.problem); pr == nil || (pr.Severity == SeverityError) != tc.isError {
				t.Errorf("want problem on %s (error %v): %+v", tc.problem, tc.isError, ps)
			}
		})
	}
}

// The end sent for a V5 charge without one, by frequency (user, 2026-11-28).
func TestOpenEnd(t *testing.T) {
	for _, tc := range []struct{ freq, start, last, want string }{
		{"O", "2026-06-30", "2026-07-01", "2026-06-30"}, // once: its begin date
		{"O", "2026-06-30", "", "2026-06-30"},
		{"D", "2026-06-30", "2026-07-01", "2026-07-01"}, // daily: the last night
		{"D", "2026-06-30", "", ""},                     // no departure: no end
	} {
		if got := openEnd(tc.freq, tc.start, tc.last); got != tc.want {
			t.Errorf("openEnd(%q, %q, %q) = %q, want %q", tc.freq, tc.start, tc.last, got, tc.want)
		}
	}
}

func TestLastNight(t *testing.T) {
	for _, tc := range []struct{ arr, dep, want string }{
		{"2026-06-30", "2026-07-02", "2026-07-01"},
		{"2026-12-10", "2026-12-10", "2026-12-10"}, // day use: its one day
		{"2026-06-30", "", ""},
	} {
		if got := lastNight(tc.arr, tc.dep); got != tc.want {
			t.Errorf("lastNight(%q, %q) = %q, want %q", tc.arr, tc.dep, got, tc.want)
		}
	}
}

// The minimal stay is 2026-06-30..2026-07-02; 1034 is a transaction code in mapping/ and the
// catalogue.
func TestReservationFixedCharges(t *testing.T) {
	fc := func(code, price, freq, begin, end, qty string) oxi.FixedCharge {
		return oxi.FixedCharge{TransactionCode: code, Price: price, Frequency: freq, BeginDate: begin, EndDate: end, Quantity: qty}
	}
	req := func(start, end string, amount Money, q int) FixedChargeRequest {
		return FixedChargeRequest{FixedCharges: FixedCharge{
			Charge:   FixedChargeDetail{ChargeAmount: FixedChargeAmount{Amount: amount}, Quantity: q, Transaction: CodeOnly{Code: "1034"}},
			Schedule: FixedChargeSchedule{Start: start, End: end, Frequency: "D"},
		}}
	}
	once := func(start, end string, amount Money, q int) FixedChargeRequest {
		r := req(start, end, amount, q)
		r.FixedCharges.Schedule.Frequency = "O"
		return r
	}
	const f1 = "RoomStay/ReservationFixedCharges/ReservationFixedCharge[1]"
	for _, tc := range []struct {
		name    string
		in      []oxi.FixedCharge
		want    []FixedChargeRequest
		problem string // field of the expected problem, "" = none
		isError bool
	}{
		{"none", nil, nil, "", false},
		{"daily in the stay", []oxi.FixedCharge{fc("1034", "100", "D", "2026-06-30", "2026-07-01", "1")},
			[]FixedChargeRequest{req("2026-06-30", "2026-07-01", 100, 1)}, "", false},
		{"quantity and cents", []oxi.FixedCharge{fc("1034", "74.07", "D", "2026-06-30", "2026-06-30", "2")},
			[]FixedChargeRequest{req("2026-06-30", "2026-06-30", 74.07, 2)}, "", false},
		{"after the departure: cut", []oxi.FixedCharge{fc("1034", "100", "D", "2026-06-29", "2026-07-09", "1")},
			[]FixedChargeRequest{req("2026-06-30", "2026-07-01", 100, 1)}, f1 + "/endDate", false},
		{"ends on the departure: last night", []oxi.FixedCharge{fc("1034", "100", "D", "2026-06-30", "2026-07-02", "1")},
			[]FixedChargeRequest{req("2026-06-30", "2026-07-01", 100, 1)}, f1 + "/endDate", false},
		{"daily, no end date: last night", []oxi.FixedCharge{fc("1034", "100", "D", "2026-06-30", "", "1")},
			[]FixedChargeRequest{req("2026-06-30", "2026-07-01", 100, 1)}, f1 + "/endDate", false},
		{"daily, no end date, begins before the arrival", []oxi.FixedCharge{fc("1034", "100", "D", "2026-06-01", "", "1")},
			[]FixedChargeRequest{req("2026-06-30", "2026-07-01", 100, 1)}, f1 + "/endDate", false},
		{"once, no end date: its begin date", []oxi.FixedCharge{fc("1034", "100", "O", "2026-07-01", "", "1")},
			[]FixedChargeRequest{once("2026-07-01", "2026-07-01", 100, 1)}, f1 + "/endDate", false},
		{"once with an end date: kept", []oxi.FixedCharge{fc("1034", "100", "O", "2026-06-30", "2026-07-01", "1")},
			[]FixedChargeRequest{once("2026-06-30", "2026-07-01", 100, 1)}, "", false},
		{"weekly, no end date: not supported", []oxi.FixedCharge{fc("1034", "100", "W", "2026-06-30", "", "1")},
			nil, f1 + "/frequency", true},
		{"end date not a date", []oxi.FixedCharge{fc("1034", "100", "D", "2026-06-30", "07/01/2026", "1")},
			nil, f1 + "/endDate", true},
		{"no end date, begins after the stay: left out", []oxi.FixedCharge{fc("1034", "100", "D", "2026-07-02", "", "1")},
			nil, f1, false},
		{"outside the stay: left out", []oxi.FixedCharge{fc("1034", "100", "D", "2026-07-05", "2026-07-06", "1")},
			nil, f1, false},
		{"unknown transaction code", []oxi.FixedCharge{fc("ZZZ9", "100", "D", "2026-06-30", "2026-07-01", "1")},
			nil, f1 + "/transactionCode", true},
		{"weekly not supported", []oxi.FixedCharge{fc("1034", "100", "W", "2026-06-30", "2026-07-01", "1")},
			nil, f1 + "/frequency", true},
		{"price not a number", []oxi.FixedCharge{fc("1034", "abc", "D", "2026-06-30", "2026-07-01", "1")},
			nil, f1 + "/price", true},
		{"no dates", []oxi.FixedCharge{fc("1034", "100", "D", "", "", "1")},
			nil, f1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := minimalReservation()
			x.RoomStays[0].FixedCharges = tc.in
			b, ps := Reservation(x, goldenReservationOptions(t))
			if !reflect.DeepEqual(b.FixedCharges, tc.want) {
				t.Errorf("fixed charges = %+v, want %+v", b.FixedCharges, tc.want)
			}
			if bytes := encode(t, b); strings.Contains(string(bytes), "fixedCharge") {
				t.Error("fixed charges must not be in the create body")
			}
			if tc.problem == "" {
				if len(ps) > 0 {
					t.Errorf("problems: %+v", ps)
				}
				return
			}
			if pr := findProblem(ps, tc.problem); pr == nil || (pr.Severity == SeverityError) != tc.isError {
				t.Errorf("want problem on %s (error %v): %+v", tc.problem, tc.isError, ps)
			}
		})
	}
}

// TestReservationCancelPenalties: no V5 rule is sent (phase 17d). A rule from the rate code
// changes nothing and is not reported; a manual one is a warning and the reservation still posts.
func TestReservationCancelPenalties(t *testing.T) {
	plain, _ := Reservation(minimalReservation(), goldenReservationOptions(t))
	rule := func(typ, manual string) oxi.CancelPenalty {
		return oxi.CancelPenalty{RuleType: typ, ManualRule: manual, RuleCode: "#1D1N+", CancelByDate: "2026-06-29T23:59:00.000",
			Amount: &oxi.Amount{CurrencyCode: "MYR", ValueNum: "382.5"}}
	}
	for _, tc := range []struct {
		name string
		in   []oxi.CancelPenalty
		want string // warning text, "" = no problem
	}{
		{"from the rate code", []oxi.CancelPenalty{rule("CANCEL", "0"), rule("DEPOSIT", "0")}, ""},
		{"manual cancel", []oxi.CancelPenalty{rule("CANCEL", "1")}, "manual cancel rule not migrated (deadline 2026-06-29, amount 382.5 MYR): add it in OPERA Cloud"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := minimalReservation()
			x.RoomStays[0].CancelPenalties = tc.in
			b, ps := Reservation(x, goldenReservationOptions(t))
			if !bytes.Equal(encode(t, b), encode(t, plain)) {
				t.Errorf("the body changed:\n%s", encode(t, b))
			}
			if tc.want == "" {
				if len(ps) > 0 {
					t.Errorf("problems: %+v", ps)
				}
				return
			}
			pr := findProblem(ps, "RoomStay/CancelPenalties/CancelPenalty[1]")
			if len(ps) != 1 || pr == nil || pr.Severity != SeverityWarning || pr.Code != "#1D1N+" || pr.Problem != tc.want {
				t.Errorf("want one warning %q: %+v", tc.want, ps)
			}
		})
	}
}

// TestPaymentWindows (phase 17i): a V5 payment window 2 becomes a second payment method with
// folioView 2; its card goes as the token placeholder (left out with a warning without a
// token); a window numbered 1 or repeated is reported, not sent; an unmapped method is an error.
func TestPaymentWindows(t *testing.T) {
	opt := goldenReservationOptions(t)
	run := func(w []oxi.PaymentWindow, hasToken func(string, string) bool) ([]ResPaymentMethod, []Problem) {
		x := minimalReservation()
		x.ResGuests[0].PaymentWindows = w
		o := opt
		o.HasToken = hasToken
		b, ps := Reservation(x, o)
		return resItem(t, b).ReservationPaymentMethods, ps
	}
	card := &oxi.CreditCard{Code: "VA", Number: "XXXXXXXXXXXX1881", Expire: "2030-07-31"}
	pms, ps := run([]oxi.PaymentWindow{{Folio: "2", PaymentMethod: "VA", CreditCard: card}}, nil)
	if len(pms) != 2 || pms[0].FolioView != 1 || pms[1].FolioView != 2 || pms[1].PaymentMethod != "VA" || pms[1].PaymentCard == nil ||
		pms[1].PaymentCard.CardNumber != "{{token:100:1881}}" || HasErrors(ps) {
		t.Fatalf("window 2 with a card: %+v %+v", pms, ps)
	}
	pms, ps = run([]oxi.PaymentWindow{{Folio: "2", PaymentMethod: "VA", CreditCard: card}}, func(r, l string) bool { return l == "2087" })
	if len(pms) != 2 || pms[1].PaymentCard != nil || findProblem(ps, "ResCreditCard/CreditCard") == nil {
		t.Errorf("no token for the window-2 card: the method is sent without it, with a warning: %+v %+v", pms, ps)
	}
	pms, _ = run([]oxi.PaymentWindow{{Folio: "2", PaymentMethod: "CA"}}, nil)
	if len(pms) != 2 || pms[1].PaymentMethod != "CA" || pms[1].PaymentCard != nil {
		t.Errorf("cash on window 2: %+v", pms)
	}
	pms, ps = run([]oxi.PaymentWindow{{Folio: "1", PaymentMethod: "CA"}, {Folio: "2", PaymentMethod: "CA"}, {Folio: "2", PaymentMethod: "VA"}}, nil)
	if len(pms) != 2 || findProblem(ps, "ResGuest/PaymentWindows/PaymentWindow[1]/@folio") == nil || findProblem(ps, "ResGuest/PaymentWindows/PaymentWindow[3]/@folio") == nil {
		t.Errorf("window 1 and a repeated window 2 must be reported: %+v %+v", pms, ps)
	}
	_, ps = run([]oxi.PaymentWindow{{Folio: "2", PaymentMethod: "NOSUCH"}}, nil)
	if pr := findProblem(ps, "ResGuest/PaymentWindows/PaymentWindow[1]/mfPaymentMethod"); pr == nil || pr.Severity != SeverityError {
		t.Errorf("an unmapped window method must be an error: %+v", ps)
	}
}

func TestChildAges(t *testing.T) {
	opt := goldenReservationOptions(t)
	x := minimalReservation()
	rate := &x.RoomStays[0].RatePlans[0].Rates[0]
	rate.Children, rate.Children1, rate.Children2 = "3", "2", "1"
	b, ps := Reservation(x, opt)
	gc := resItem(t, b).RoomStay.RoomRates[0].GuestCounts
	if gc.Children != 3 || len(gc.ChildAges) != 3 || gc.ChildAges[0].Age != 9 || gc.ChildAges[2].Age != 12 || HasErrors(ps) || len(childAgeNotes(ps)) != 2 {
		t.Errorf("default bucket ages (one marked warning per V5 bucket): %+v %+v", gc, ps)
	}

	opt.BucketAges = []int{5, 11, 14} // setting childBucketAges
	b, _ = Reservation(x, opt)
	if gc := resItem(t, b).RoomStay.RoomRates[0].GuestCounts; gc.ChildAges[0].Age != 5 || gc.ChildAges[2].Age != 11 {
		t.Errorf("configured ages: %+v", gc)
	}

	rate.Children, rate.Children1, rate.Children2, rate.Children4 = "1", "0", "0", "1"
	_, ps = Reservation(x, opt)
	if pr := findProblem(ps, "Rate/mfChildren4"); pr == nil || pr.Severity != SeverityError {
		t.Errorf("child outside the buckets must be an error: %+v", ps)
	}
}

// childAgeNotes are the marked warnings (docs/child-ages.md rule 5).
func childAgeNotes(ps []Problem) []string {
	var out []string
	for _, p := range ps {
		if p.Severity == SeverityWarning && strings.HasPrefix(p.Problem, ChildAgeMark) {
			out = append(out, p.Problem)
		}
	}
	return out
}

// TestFitChildAge: docs/child-ages.md rule 4.
func TestFitChildAge(t *testing.T) {
	b := [][]int{{2, 5}, {8, 11}}
	tests := []struct {
		name    string
		age     int
		buckets [][]int
		want    int
		fitted  bool
	}{
		{"inside", 4, b, 4, false},
		{"lower edge", 2, b, 2, false},
		{"upper edge", 11, b, 11, false},
		{"below", 0, b, 2, true},
		{"above", 15, b, 11, true},
		{"gap nearer lower", 6, b, 5, true},
		{"gap nearer upper", 7, b, 8, true},
		{"gap tie", 6, [][]int{{0, 5}, {7, 11}}, 5, true},
		{"no buckets", 12, nil, 12, false},
		{"buckets off", 12, [][]int{}, 12, false},
	}
	for _, tt := range tests {
		if got, fitted := FitChildAge(tt.age, tt.buckets); got != tt.want || fitted != tt.fitted {
			t.Errorf("%s: FitChildAge(%d) = %d, %v; want %d, %v", tt.name, tt.age, got, fitted, tt.want, tt.fitted)
		}
	}
}

// TestGuestCountsShapes: the worked examples of docs/child-ages.md (KIBKK1, OPERA Cloud buckets
// 0-5 and 6-11, childBucketAges [5, 12]), with amendChildAges on and off, plus partial bucket
// counts and unknown buckets.
func TestGuestCountsShapes(t *testing.T) {
	eight := 8
	type in struct {
		children, b1, b2 string
		ages             []string
		noBucket         *int
	}
	tests := []struct {
		name    string
		in      in
		amend   bool
		buckets [][]int
		want    []int
		err     string // a substring of the error, "" = none
		notes   []string
	}{
		{"shape 1 inside, on", in{children: "1", b1: "1", ages: []string{"4"}}, true, nil, []int{4}, "", nil},
		{"shape 1 outside, on", in{children: "1", b2: "1", ages: []string{"12"}}, true, nil, []int{11}, "",
			[]string{"child age 12 is outside the OPERA Cloud child buckets (0–5, 6–11): sent as 11"}},
		{"shape 2, on", in{children: "1", b2: "1"}, true, nil, []int{11}, "",
			[]string{"1 child in V5 bucket 2 without an age: age 12 assumed", "assumed age 12 for V5 bucket 2 is outside the OPERA Cloud child buckets (0–5, 6–11): sent as 11"}},
		{"shape 3 with childAgeNoBucket, on", in{children: "2", noBucket: &eight}, true, nil, []int{8, 8}, "",
			[]string{"2 children in no V5 bucket: age 8 assumed"}},
		// Phase 26c: OPERA Cloud refuses a child without an age while its buckets are on.
		{"shape 3 without childAgeNoBucket, on", in{children: "2"}, true, nil, nil,
			"2 children in no V5 bucket and without an age (childAgeNoBucket is not set): OPERA Cloud refuses", nil},
		{"shape 3 without childAgeNoBucket, buckets off", in{children: "2"}, true, [][]int{}, nil, "",
			[]string{"2 children in no V5 bucket: sent without an age (childAgeNoBucket is not set)"}},
		{"shape 1 inside, off", in{children: "1", b1: "1", ages: []string{"4"}}, false, nil, []int{4}, "", nil},
		{"shape 1 outside, off", in{children: "1", b2: "1", ages: []string{"12"}}, false, nil, []int{12},
			"child age 12 is outside the OPERA Cloud child buckets (0–5, 6–11): not posted", nil},
		{"shape 2 outside, off", in{children: "1", b2: "1"}, false, nil, []int{12},
			"assumed age 12 for V5 bucket 2 is outside the OPERA Cloud child buckets (0–5, 6–11): not posted",
			[]string{"1 child in V5 bucket 2 without an age: age 12 assumed"}},
		{"shape 3, off: childAgeNoBucket not used", in{children: "2", noBucket: &eight}, false, nil, nil,
			"2 children in no V5 bucket and without an age (Allow amending child ages is off): OPERA Cloud refuses", nil},
		{"shape 3, off, buckets off", in{children: "2", noBucket: &eight}, false, [][]int{}, nil, "",
			[]string{"2 children in no V5 bucket: sent without an age (Allow amending child ages is off)"}},
		{"partial counts, on", in{children: "3", b1: "1", noBucket: &eight}, true, nil, []int{5, 8, 8}, "",
			[]string{"1 child in V5 bucket 1 without an age: age 5 assumed", "2 children in no V5 bucket: age 8 assumed"}},
		{"partial counts, off", in{children: "3", b1: "1"}, false, nil, nil,
			"2 children in no V5 bucket and without an age", nil},
		{"partial counts, off, buckets off", in{children: "3", b1: "1"}, false, [][]int{}, []int{5}, "",
			[]string{"1 child in V5 bucket 1 without an age: age 5 assumed", "2 children in no V5 bucket: sent without an age"}},
		{"buckets unknown: ages unchanged, off", in{children: "1", b2: "1", ages: []string{"12"}}, false, [][]int{}, []int{12}, "", nil},
		{"buckets unknown: ages unchanged, on", in{children: "1", b2: "1"}, true, [][]int{}, []int{12}, "",
			[]string{"1 child in V5 bucket 2 without an age: age 12 assumed"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opt := goldenReservationOptions(t)
			opt.BucketAges = []int{5, 12}
			opt.ChildBuckets = [][]int{{0, 5}, {6, 11}}
			if tt.buckets != nil {
				opt.ChildBuckets = tt.buckets
			}
			opt.AmendChildAges, opt.ChildAgeNoBucket = tt.amend, tt.in.noBucket
			x := minimalReservation()
			rate := &x.RoomStays[0].RatePlans[0].Rates[0]
			rate.Children, rate.Children1, rate.Children2 = tt.in.children, tt.in.b1, tt.in.b2
			for _, a := range tt.in.ages {
				rate.ChildAges = append(rate.ChildAges, oxi.ChildAge{Age: a})
			}
			b, ps := Reservation(x, opt)
			if tt.err != "" {
				var found bool
				for _, p := range ps {
					found = found || (p.Severity == SeverityError && strings.Contains(p.Problem, tt.err))
				}
				if !found {
					t.Errorf("want error %q: %+v", tt.err, ps)
				}
				return
			}
			if HasErrors(ps) {
				t.Fatalf("errors: %+v", ps)
			}
			var got []int
			for _, a := range resItem(t, b).RoomStay.RoomRates[0].GuestCounts.ChildAges {
				got = append(got, a.Age)
			}
			if fmt.Sprint(got) != fmt.Sprint(tt.want) {
				t.Errorf("ages %v, want %v", got, tt.want)
			}
			notes := childAgeNotes(ps)
			if len(notes) != len(tt.notes) {
				t.Fatalf("notes %q, want %q", notes, tt.notes)
			}
			for i, n := range tt.notes {
				if !strings.Contains(notes[i], n) {
					t.Errorf("note %d = %q, want %q", i, notes[i], n)
				}
			}
		})
	}
}

// TestRealChildAges (phase 17j): the V5 child ages of the rate, else of the guest, replace the
// ages assumed from the buckets when their number matches the children; otherwise, or with
// an age that is not 0-17, the bucket ages stay and a warning says why.
func TestRealChildAges(t *testing.T) {
	opt := goldenReservationOptions(t)
	tests := []struct {
		name       string
		rate, gst  []oxi.ChildAge
		want       []int
		warnPrefix string
	}{
		{"rate ages", []oxi.ChildAge{{Age: "4"}, {Age: "7"}}, nil, []int{4, 7}, ""},
		{"guest ages", nil, []oxi.ChildAge{{Age: "6"}, {Age: "9"}}, []int{6, 9}, ""},
		{"rate wins", []oxi.ChildAge{{Age: "4"}, {Age: "7"}}, []oxi.ChildAge{{Age: "1"}, {Age: "2"}}, []int{4, 7}, ""},
		{"count differs", []oxi.ChildAge{{Age: "4"}}, nil, []int{9, 9}, "Rate/ReservationChildAges"},
		{"not an age", []oxi.ChildAge{{Age: "4"}, {Age: "x"}}, nil, []int{9, 9}, "Rate/ReservationChildAges/ReservationChildAge[2]/@childAge"},
	}
	for _, tt := range tests {
		x := minimalReservation()
		rate := &x.RoomStays[0].RatePlans[0].Rates[0]
		rate.Children, rate.Children1, rate.ChildAges = "2", "2", tt.rate
		x.ResGuests[0].ChildAges = tt.gst
		b, ps := Reservation(x, opt)
		var got []int
		for _, a := range resItem(t, b).RoomStay.RoomRates[0].GuestCounts.ChildAges {
			got = append(got, a.Age)
		}
		if fmt.Sprint(got) != fmt.Sprint(tt.want) {
			t.Errorf("%s: ages %v, want %v", tt.name, got, tt.want)
		}
		if pr := findProblem(ps, tt.warnPrefix); tt.warnPrefix != "" && (pr == nil || pr.Severity != SeverityWarning) {
			t.Errorf("%s: want a warning on %s: %+v", tt.name, tt.warnPrefix, ps)
		}
		if tt.warnPrefix == "" && len(ps) > 0 {
			t.Errorf("%s: unexpected problems %+v", tt.name, ps)
		}
	}
}

// TestTransport (phase 17j): a transport holding only the bare stay date is left out; a
// flight, the required flag, a real time and the pickup location are sent; an unmapped
// transport type is an error.
func TestTransport(t *testing.T) {
	opt := goldenReservationOptions(t)
	run := func(arr, dep *oxi.Transport) (*ResGuestInfo, []Problem) {
		x := minimalReservation()
		x.ResGuests[0].ArrivalTransport, x.ResGuests[0].DepartureTransport = arr, dep
		b, ps := Reservation(x, opt)
		return &resItem(t, b).ReservationGuests[0], ps
	}
	g, ps := run(&oxi.Transport{Time: "2026-06-30T00:00:00.000", Required: ""}, &oxi.Transport{Time: "2026-07-02T00:00:00.000"})
	if g.ArrivalTransport != nil || g.DepartureTransport != nil || len(ps) > 0 {
		t.Errorf("bare dates must be left out: %+v %+v %+v", g.ArrivalTransport, g.DepartureTransport, ps)
	}
	g, ps = run(&oxi.Transport{Time: "2026-06-30T18:20:00.000", ID: "FD/321", Required: "1", Location: "1Van/3P+car"}, &oxi.Transport{Time: "2026-07-02T00:00:00.000", Required: "0"})
	a, d := g.ArrivalTransport, g.DepartureTransport
	if a == nil || a.TransportCode != "FD/321" || a.TransportationReqd == nil || !*a.TransportationReqd || a.Comments != "1Van/3P+car" ||
		!strings.HasPrefix(a.DateTime, "2026-06-30T18:20:00") || HasErrors(ps) {
		t.Errorf("arrival transport: %+v %+v", a, ps)
	}
	if d == nil || d.TransportationReqd == nil || *d.TransportationReqd || d.DateTime != "" {
		t.Errorf("departure with only 'not required': %+v", d)
	}
	// The V5 location is the station: also sent as stationCode (2026-11-30). transportID goes
	// as V5 has it, slash included, to the transport number and the carrier; a location over
	// 20 characters stays in the comment only.
	g, ps = run(&oxi.Transport{ID: "SQ121/", Location: " Changi "}, &oxi.Transport{ID: "TK23/", Location: strings.Repeat("x", 21)})
	a, d = g.ArrivalTransport, g.DepartureTransport
	if a == nil || a.TransportCode != "SQ121/" || a.CarrierCode != "SQ121/" || a.StationCode != "Changi" || a.Comments != "Changi" || findProblem(ps, "ResGuest/ArrivalTransport/locationCode") != nil {
		t.Errorf("arrival station: %+v %+v", a, ps)
	}
	// A transportID over 20 characters: the transport number is left out, the carrier gets
	// the first 20 (user, 2026-11-30).
	long, _ := run(&oxi.Transport{ID: "SQ121/" + strings.Repeat("y", 20)}, nil)
	if la := long.ArrivalTransport; la == nil || la.TransportCode != "" || la.CarrierCode != "SQ121/"+strings.Repeat("y", 14) {
		t.Errorf("long transportID: %+v", la)
	}
	pr := findProblem(ps, "ResGuest/DepartureTransport/locationCode")
	if d == nil || d.StationCode != "" || d.Comments != strings.Repeat("x", 21) || pr == nil || pr.Severity != SeverityWarning {
		t.Errorf("a long location must stay in the comment only, with a warning: %+v %+v", d, ps)
	}
	_, ps = run(&oxi.Transport{Type: "NOSUCH", ID: "TG207"}, nil)
	if pr := findProblem(ps, "ResGuest/ArrivalTransport/@transportType"); pr == nil || pr.Severity != SeverityError {
		t.Errorf("an unmapped transport type must be an error: %+v", ps)
	}
}

// TestResMemberships (phase 17k): selected memberships are not sent (OPERA Cloud drops them);
// one that is not on the guest profile gives a warning, a linked one on the profile nothing.
func TestResMemberships(t *testing.T) {
	opt := goldenReservationOptions(t)
	run := func(rphs string, onGuest []oxi.Membership) []Problem {
		x := minimalReservation()
		x.SelectedMemberships = []oxi.SelectedMembership{{RPH: "0", ProgramCode: "ONYXREWARDS", AccountID: "100200300400500", Level: "SILVER"}}
		x.RoomStays[0].SelectedMembershipRPHs = rphs
		x.ResProfiles[0].Profile.Memberships = onGuest
		b, ps := Reservation(x, opt)
		if body := string(encode(t, b)); strings.Contains(body, "embership") {
			t.Errorf("memberships must not be in the create body: %s", body)
		}
		return ps
	}
	const field = "SelectedMemberships/SelectedMembership[1]"
	guest := []oxi.Membership{{ProgramCode: "ONYXREWARDS", AccountID: "100200300400500", LevelCode: "SILVER"}}
	if ps := run("0", guest); findProblem(ps, field) != nil {
		t.Errorf("a membership on the guest profile needs no warning: %+v", ps)
	}
	if pr := findProblem(run("0", nil), field); pr == nil || pr.Severity != SeverityWarning {
		t.Error("a membership missing from the guest profile must give a warning")
	}
	if ps := run("1", nil); findProblem(ps, field) != nil {
		t.Errorf("a membership the room stay does not link is not checked: %+v", ps)
	}
}

// TestConfidentialRate (phase 17p): suppressRate follows V5 mfconfidentialRate.
func TestConfidentialRate(t *testing.T) {
	opt := goldenReservationOptions(t)
	for v, want := range map[string]bool{"1": true, "0": false, "": false} {
		x := minimalReservation()
		x.RoomStays[0].ConfidentialRate = v
		b, _ := Reservation(x, opt)
		if got := resItem(t, b).RoomStay.RoomRates[0].SuppressRate; got != want {
			t.Errorf("mfconfidentialRate %q: suppressRate %v", v, got)
		}
	}
}

// TestTraceResolved (phase 17p): a trace resolved in V5 carries resolveInfo with the date only
// and the V5 user; an open trace has none; a bad date leaves it out with a warning.
func TestTraceResolved(t *testing.T) {
	opt := goldenReservationOptions(t)
	run := func(tr oxi.Trace) (*TraceResolve, []Problem) {
		x := minimalReservation()
		tr.TraceDate, tr.TraceDepartment, tr.TraceText = "2026-06-30T10:00:00.000", "HK", "Setup Rollaway"
		x.RoomStays[0].Traces = []oxi.Trace{tr}
		b, ps := Reservation(x, opt)
		traces := resItem(t, b).Traces
		if len(traces) != 1 {
			t.Fatalf("traces %+v %+v", traces, ps)
		}
		return traces[0].ResolveInfo, ps
	}
	if ri, ps := run(oxi.Trace{Resolved: "2026-06-30T17:55:00.000", ResolvedUser: "NALERD01"}); ri == nil || *ri != (TraceResolve{ResolvedBy: "NALERD01", ResolvedOn: "2026-06-30"}) || len(ps) > 0 {
		t.Errorf("resolved: %+v %+v", ri, ps)
	}
	if ri, _ := run(oxi.Trace{}); ri != nil {
		t.Errorf("open trace has resolveInfo %+v", ri)
	}
	if ri, ps := run(oxi.Trace{Resolved: "soon"}); ri != nil || findProblem(ps, "ReservationTraces/ReservationTrace[1]/resolved") == nil {
		t.Errorf("bad date: %+v %+v", ri, ps)
	}
}

// TestComplimentary (phase 17j): V5 mfcomplementary=1 marks the room rate complimentary.
func TestComplimentary(t *testing.T) {
	opt := goldenReservationOptions(t)
	for v, want := range map[string]bool{"1": true, "0": false, "": false} {
		x := minimalReservation()
		x.Complementary = v
		b, _ := Reservation(x, opt)
		if got := resItem(t, b).RoomStay.RoomRates[0].Complimentary; got != want {
			t.Errorf("mfcomplementary %q: complimentary %v", v, got)
		}
	}
}

func TestDefaultRatePlan(t *testing.T) {
	opt := goldenReservationOptions(t)
	x := minimalReservation()
	x.RoomStays[0].RatePlans[0].RatePlanCode = ""
	// phase 37k: no rate and no default is posted without a rate code (warning), never ""
	b0, ps := Reservation(x, opt)
	if pr := findProblem(ps, "RatePlan/ratePlanCode"); pr == nil || pr.Severity != SeverityWarning || HasErrors(ps) {
		t.Errorf("no rate and no default must be a warning: %+v", ps)
	}
	if raw, _ := json.Marshal(b0); strings.Contains(string(raw), `"ratePlanCode"`) {
		t.Errorf("ratePlanCode sent without a code: %s", raw)
	}
	opt.DefaultRatePlanCode = "NORATE"
	b, ps := Reservation(x, opt)
	if resItem(t, b).RoomStay.RoomRates[0].RatePlanCode != "NORATE" || HasErrors(ps) {
		t.Errorf("default rate: %+v", ps)
	}
}

// Known bug 1: unmapped codes are errors and never sent as "".
func TestReservationUnmappedCodes(t *testing.T) {
	x := minimalReservation()
	x.RoomStays[0].MarketSegmentCode = "NOPE"
	x.RoomStays[0].GuaranteeInfo.MfGuaranteeType = "NOPE"
	b, ps := Reservation(x, goldenReservationOptions(t))
	r := resItem(t, b)
	if r.RoomStay.RoomRates[0].MarketCode != "" || r.RoomStay.Guarantee != nil {
		t.Errorf("unmapped codes sent: %+v", r.RoomStay)
	}
	for _, f := range []string{"RoomStay/marketSegmentCode", "RoomStay/GuaranteeInfo/mfGuaranteeType"} {
		if pr := findProblem(ps, f); pr == nil || pr.Severity != SeverityError || pr.Code != "NOPE" {
			t.Errorf("%s: %+v", f, ps)
		}
	}
}

// Known bug 3: missing sections are reported, not a crash.
func TestReservationMissingSections(t *testing.T) {
	opt := goldenReservationOptions(t)
	if b, ps := Reservation(&oxi.Reservation{}, opt); b != nil || !HasErrors(ps) {
		t.Errorf("empty reservation: %v %+v", b, ps)
	}
	x := minimalReservation()
	x.ResProfiles = []oxi.ResProfile{{}, {Profile: &oxi.Profile{ProfileType: "CORPORATE"}}}
	x.ResGuests = nil
	x.RoomStays[0].GuaranteeInfo = nil
	x.RoomStays[0].RatePlans[0].Rates[0].Amount = nil
	b, ps := Reservation(x, opt)
	if b == nil || findProblem(ps, "ResProfiles") == nil || findProblem(ps, "ResProfiles/ResProfile[1]/Profile") == nil ||
		findProblem(ps, "ResProfiles/ResProfile[2]/Profile/mfResortProfileID") == nil || findProblem(ps, "RatePlan/Rates/Rate[1]") == nil {
		t.Errorf("problems: %+v", ps)
	}
}

func TestExpectedTimesAndComments(t *testing.T) {
	opt := goldenReservationOptions(t)
	x := minimalReservation()
	x.ResGuests[0].ArrivalTime = "2026-06-30T15:00:00.000"
	x.ResComments = []oxi.ResComment{
		{Comment: "RATE_FIXED=YES", CommentType: "SYSTEM"},
		{Comment: "Late arrival", CommentType: "RESERVATION", OriginatorCode: "*SYNXIS2*", CommentDate: "2026-03-26T10:16:30.000"},
	}
	opt.SkipSystemComments = true
	b, ps := Reservation(x, opt)
	r := resItem(t, b)
	if et := r.RoomStay.ExpectedTimes; et == nil || et.ArrivalTime != "2026-06-30T15:00:00" || et.DepartureTime != "" {
		t.Errorf("times: %+v", et)
	}
	if len(r.Comments) != 1 {
		t.Fatalf("SYSTEM comment not skipped: %+v", r.Comments)
	}
	c := r.Comments[0].Comment
	if c.Type != "GEN" || c.NotificationLocation != "RESERVATION" || c.CreateDateTime != "2026-03-26T10:16:30+07:00" || c.CreatorID != "*SYNXIS2*" || len(ps) > 0 {
		t.Errorf("comment: %+v %+v", c, ps)
	}
}

func TestProfileIDLookupAndStampPrefix(t *testing.T) {
	opt := goldenReservationOptions(t)
	opt.ProfileID = func(v5 string) string { return "cloud-" + v5 }
	opt.UDFStampPrefix = "OLD"
	b, _ := Reservation(minimalReservation(), opt)
	r := resItem(t, b)
	if r.ReservationGuests[0].ProfileInfo.ProfileIDList[0].ID != "cloud-500" || r.UserDefinedFields.CharacterUDFs[0].Value != "OLD-100" {
		t.Errorf("lookup/prefix: %+v %+v", r.ReservationGuests, r.UserDefinedFields)
	}
}

func TestMoneyJSON(t *testing.T) {
	for v, want := range map[Money]string{0: "0.0", 474.3: "474.3", 440.32: "440.32", 1000: "1000.0"} {
		if got, _ := v.MarshalJSON(); string(got) != want {
			t.Errorf("%v: got %s, want %s", float64(v), got, want)
		}
	}
}

// routeRow is a V5 routing row for all weekdays without limits.
func routeRow(code, folio, payee, begin, end string) oxi.RouteToProfile {
	return oxi.RouteToProfile{Code: code, Folio: folio, ResortProfileID: payee, BeginDate: begin, EndDate: end,
		Day1: "1", Day2: "1", Day3: "1", Day4: "1", Day5: "1", Day6: "1", Day7: "1",
		CreditLimit: "0", CompCovers: "0", RoutingPercent: "0"}
}

// Known bug 2: one folio entry per payee + window, billing codes only, dates within the stay.
func TestRouting(t *testing.T) {
	opt := goldenReservationOptions(t)
	type span struct{ code, start, end string }
	tests := []struct {
		name     string
		rows     []oxi.RouteToProfile
		want     map[string][]span // "payee/window" -> instructions
		problems []string          // fields expected in the problems
	}{
		{
			name: "daily rows merge, undated row covers the stay",
			rows: []oxi.RouteToProfile{
				routeRow("RO", "2", "600", "2026-06-30", "2026-06-30"),
				routeRow("RO", "2", "600", "2026-07-01", "2026-07-01"),
				routeRow("RO", "2", "600", "2026-07-02", "2026-07-02"),
				routeRow("RB", "2", "600", "", ""),
			},
			want: map[string][]span{"{{profile:600}}/2": {{"RO", "2026-06-30", "2026-07-02"}, {"RB", "2026-06-30", "2026-07-02"}}},
		},
		{
			name: "stale rows before the stay are dropped, gaps split ranges",
			rows: []oxi.RouteToProfile{
				routeRow("RO", "2", "600", "2026-03-18", "2026-03-18"),
				routeRow("RO", "2", "600", "2026-06-30", "2026-06-30"),
				routeRow("RO", "2", "600", "2026-07-02", "2026-07-02"),
			},
			want:     map[string][]span{"{{profile:600}}/2": {{"RO", "2026-06-30", "2026-06-30"}, {"RO", "2026-07-02", "2026-07-02"}}},
			problems: []string{"RouteToProfiles/RouteToProfile"},
		},
		{
			name: "two payees and two windows stay separate",
			rows: []oxi.RouteToProfile{routeRow("RB", "2", "600", "", ""), routeRow("RB", "3", "600", "", ""), routeRow("RO", "2", "700", "", "")},
			want: map[string][]span{
				"{{profile:600}}/2": {{"RB", "2026-06-30", "2026-07-02"}},
				"{{profile:600}}/3": {{"RB", "2026-06-30", "2026-07-02"}},
				"{{profile:700}}/2": {{"RO", "2026-06-30", "2026-07-02"}},
			},
		},
		{
			name:     "unmapped code, weekday limits and credit limits are errors, not guessed",
			rows:     []oxi.RouteToProfile{routeRow("XX", "2", "600", "", ""), func() oxi.RouteToProfile { r := routeRow("RB", "2", "600", "", ""); r.Day3 = "0"; return r }(), func() oxi.RouteToProfile { r := routeRow("RB", "2", "600", "", ""); r.CreditLimit = "500"; return r }()},
			want:     map[string][]span{},
			problems: []string{"RouteToProfiles/RouteToProfile[1]/@code", "RouteToProfiles/RouteToProfile[2]/day3", "RouteToProfiles/RouteToProfile[3]/creditLimit"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			x := minimalReservation()
			x.RoomStays[0].RouteToProfiles = tt.rows
			b, ps := Reservation(x, opt)
			got := map[string][]span{}
			if raw, _ := json.Marshal(b); strings.Contains(string(raw), "outing") {
				t.Error("the create body carries routing")
			}
			for _, rq := range b.Routing {
				ri := rq.Criteria
				if ri.ReservationID.ID != ReservationPlaceholder(x.ReservationID) || ri.HotelID != opt.HotelID || !ri.RefreshFolio || len(ri.Folio.GuestInfo.ProfileIDList) != 1 {
					t.Errorf("criteria %+v", ri)
				}
				key := ri.Folio.PayeeInfo.PayeeID.ID + "/" + strconv.Itoa(ri.Folio.FolioWindowNo)
				if _, dup := got[key]; dup {
					t.Errorf("payee + window %s appears twice", key)
				}
				got[key] = []span{}
				for _, in := range ri.Folio.Instructions {
					if d := in.Duration; len(in.BillingInstructions) != 1 || d.Daily || !(d.Sunday && d.Monday && d.Tuesday && d.Wednesday && d.Thursday && d.Friday && d.Saturday) {
						t.Errorf("instruction %+v", in)
					}
					got[key] = append(got[key], span{in.BillingInstructions[0].BillingCode, in.Duration.TimeSpan.StartDate, in.Duration.TimeSpan.EndDate})
				}
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("routing = %+v, want %+v", got, tt.want)
			}
			for _, f := range tt.problems {
				if findProblem(ps, f) == nil {
					t.Errorf("no problem on %s: %+v", f, ps)
				}
			}
			if len(tt.problems) == 0 && len(ps) > 0 {
				t.Errorf("unexpected problems: %+v", ps)
			}
		})
	}
}

// TestReservationBlockLink: a reservation in a block carries roomRates[].reservationBlock with
// the cloud block ID, or {{block:<code>}} without a job store (decisions.md 2026-10-20).
func TestReservationBlockLink(t *testing.T) {
	x := minimalReservation()
	x.RoomStays[0].InventoryBlockCode = " KAY060626X "
	opt := goldenReservationOptions(t)
	for want, blockID := range map[string]func(string) string{
		"{{block:KAY060626X}}": nil,
		"4711":                 func(code string) string { return map[string]string{"KAY060626X": "4711"}[code] },
	} {
		opt.BlockID = blockID
		b, ps := Reservation(x, opt)
		if HasErrors(ps) {
			t.Fatalf("problems: %+v", ps)
		}
		rb := resItem(t, b).RoomStay.RoomRates[0].ReservationBlock
		if rb == nil || len(rb.BlockIDList) != 1 || rb.BlockIDList[0] != (IDRef{ID: want, Type: "Block"}) {
			t.Errorf("reservationBlock %+v, want id %s", rb, want)
		}
	}
	if b, _ := Reservation(minimalReservation(), opt); resItem(t, b).RoomStay.RoomRates[0].ReservationBlock != nil {
		t.Error("a reservation without a block code got a block")
	}
}

// Known bug 5 on reservations: same group check as on profiles.
func TestReservationPreferenceGroups(t *testing.T) {
	opt := goldenReservationOptions(t)
	opt.Resolver = preferenceOptions(t).Resolver
	r := minimalReservation()
	r.SpecialRequests = []oxi.SpecialRequest{
		{Type: "PRS", RequestCode: "NS"},  // one group: fine
		{Type: "SPE", RequestCode: "EXB"}, // two groups, SPECIALS among them: warning
		{Type: "SPE", RequestCode: "NS"},  // not in SPECIALS: error
	}
	_, ps := Reservation(r, opt)
	if findProblem(ps, "SpecialRequests/SpecialRequest[1]/requestCode") != nil {
		t.Errorf("NS in SMOKING is fine: %+v", ps)
	}
	if pr := findProblem(ps, "SpecialRequests/SpecialRequest[2]/requestCode"); pr == nil || pr.Severity != SeverityWarning {
		t.Errorf("EXB in two groups: want a warning, got %+v", ps)
	}
	if pr := findProblem(ps, "SpecialRequests/SpecialRequest[3]/requestCode"); pr == nil || pr.Severity != SeverityError {
		t.Errorf("NS in SPECIALS: want an error, got %+v", ps)
	}
}

// TestReservationPreferencePairs: a reservation preference uses the pair file too.
func TestReservationPreferencePairs(t *testing.T) {
	opt := goldenReservationOptions(t)
	opt.Resolver = withPairs(t, preferenceOptions(t), `{"SMOKING|NS": ["SPE|NS"]}`).Resolver
	r := minimalReservation()
	r.SpecialRequests = []oxi.SpecialRequest{{Type: "SPE", RequestCode: "NS", RequestComments: "away from lift"}}
	b, ps := Reservation(r, opt)
	got := resItem(t, b).PreferenceCollection
	if HasErrors(ps) || len(got) != 1 || got[0].PreferenceType != "SMOKING" || got[0].Preference[0].PreferenceValue != "NS" || got[0].Preference[0].Description != "away from lift" {
		t.Errorf("preferences %+v; %+v", got, ps)
	}
}

// TestRoutingRequestJSON: the cashiering routing body UAT stores (2026-10-10): the guest,
// every weekday flag with daily false, the dates, and the empty comp/request objects.
func TestRoutingRequestJSON(t *testing.T) {
	x := minimalReservation()
	x.RoomStays[0].RouteToProfiles = []oxi.RouteToProfile{routeRow("RB", "2", "600", "", "")}
	b, ps := Reservation(x, goldenReservationOptions(t))
	if len(ps) > 0 || len(b.Routing) != 1 {
		t.Fatalf("problems %+v, routing %+v", ps, b.Routing)
	}
	got, err := json.Marshal(b.Routing[0])
	if err != nil {
		t.Fatal(err)
	}
	c := b.Routing[0].Criteria
	span := c.Folio.Instructions[0].Duration.TimeSpan
	want := `{"criteria":{"comp":{},"folio":{"folioWindowNo":2,"guestInfo":{"profileIdList":[{"id":"` + c.Folio.GuestInfo.ProfileIDList[0].ID + `","type":"Profile"}]},` +
		`"instructions":[{"billingInstructions":[{"billingCode":"RB"}],"duration":{"daily":false,"friday":true,"monday":true,"saturday":true,"sunday":true,"thursday":true,` +
		`"timeSpan":{"endDate":"` + span.EndDate + `","startDate":"` + span.StartDate + `"},"tuesday":true,"wednesday":true}}],"payeeInfo":{"payeeId":{"id":"{{profile:600}}","type":"Profile"}}},` +
		`"hotelId":"AJM","refreshFolio":true,"request":{},"reservationId":{"id":"{{reservation:` + x.ReservationID + `}}","type":"Reservation"},"retrievePostingsForRoomRouting":false}}`
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// roomRow is a V5 routing row to another reservation, all weekdays, no limits.
func roomRow(code, target, begin, end string) oxi.RouteToReservation {
	r := oxi.RouteToReservation{ReservationID: target, ConfirmationLegNo: "1"}
	r.RouteToProfile = routeRow(code, "", "", begin, end)
	return r
}

// TestRoomRoutingJSON (phase 17l): routing to another reservation is one request per target in
// the shape of the user's working request: room with the target's guest and reservation as
// placeholders, the codes over the stay, and the same criteria as folio routing.
func TestRoomRoutingJSON(t *testing.T) {
	x := minimalReservation()
	x.RoomStays[0].RouteToReservations = []oxi.RouteToReservation{roomRow("RB", "1664185", "", "")}
	b, ps := Reservation(x, goldenReservationOptions(t))
	if len(ps) > 0 || len(b.RoomRouting) != 1 || len(b.Routing) != 0 {
		t.Fatalf("problems %+v, room routing %+v, folio routing %+v", ps, b.RoomRouting, b.Routing)
	}
	if b.RoomRouting[0].Target != "1664185" {
		t.Errorf("target %q", b.RoomRouting[0].Target)
	}
	got, err := json.Marshal(b.RoomRouting[0])
	if err != nil {
		t.Fatal(err)
	}
	want := `{"criteria":{"comp":{},"hotelId":"AJM","refreshFolio":true,"request":{},"reservationId":{"id":"{{reservation:100}}","type":"Reservation"},` +
		`"retrievePostingsForRoomRouting":false,"room":{"guestNameId":{"id":"{{reservationGuest:1664185}}","type":"Profile"},` +
		`"instructions":[{"billingInstructions":[{"billingCode":"RB"}],"duration":{"daily":false,"friday":true,"monday":true,"saturday":true,"sunday":true,"thursday":true,` +
		`"timeSpan":{"endDate":"2026-07-02","startDate":"2026-06-30"},"tuesday":true,"wednesday":true}}],` +
		`"reservationNameId":{"id":"{{reservation:1664185}}","type":"Reservation"}}}}`
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// TestRoomRoutingRows (phase 17l): rows to one target merge into one request; dated rows are
// clipped to the stay; a self-route, a missing target, weekday limits and an unmapped code are
// errors.
func TestRoomRoutingRows(t *testing.T) {
	opt := goldenReservationOptions(t)
	run := func(rows ...oxi.RouteToReservation) ([]RoomRoutingRequest, []Problem) {
		x := minimalReservation()
		x.RoomStays[0].RouteToReservations = rows
		b, ps := Reservation(x, opt)
		return b.RoomRouting, ps
	}
	got, ps := run(roomRow("RB", "7", "", ""), roomRow("RO", "7", "2026-07-01", "2026-07-09"), roomRow("RB", "8", "", ""))
	if len(got) != 2 || HasErrors(ps) || got[0].Target != "7" || got[1].Target != "8" || len(got[0].Criteria.Room.Instructions) != 2 {
		t.Fatalf("two targets: %+v %+v", got, ps)
	}
	if span := got[0].Criteria.Room.Instructions[1].Duration.TimeSpan; span.StartDate != "2026-07-01" || span.EndDate != "2026-07-02" {
		t.Errorf("dated row not clipped to the stay: %+v", span)
	}
	limited := roomRow("RB", "7", "", "")
	limited.Day3 = "0"
	for name, tc := range map[string]struct {
		row   oxi.RouteToReservation
		field string
	}{
		"self":      {roomRow("RB", "100", "", ""), "RouteToReservations/RouteToReservation[1]/reservationID"},
		"no target": {roomRow("RB", "", "", ""), "RouteToReservations/RouteToReservation[1]/reservationID"},
		"weekdays":  {limited, "RouteToReservations/RouteToReservation[1]/day3"},
		"unmapped":  {roomRow("NOSUCH", "7", "", ""), "RouteToReservations/RouteToReservation[1]/@code"},
	} {
		got, ps := run(tc.row)
		if pr := findProblem(ps, tc.field); len(got) != 0 || pr == nil || pr.Severity != SeverityError {
			t.Errorf("%s: want an error on %s, nothing sent: %+v %+v", name, tc.field, got, ps)
		}
	}
}

// TestReservationAttachedTypes: V5 WHOLESALER and CONTACT are attached as Source and
// ReservationContact (decisions.md 2026-10-16).
func TestReservationAttachedTypes(t *testing.T) {
	x := minimalReservation()
	x.ResProfiles = append(x.ResProfiles,
		oxi.ResProfile{Profile: &oxi.Profile{ProfileType: "WHOLESALER", ResortProfileID: "700"}},
		oxi.ResProfile{Profile: &oxi.Profile{ProfileType: "CONTACT", ResortProfileID: "800"}})
	b, ps := Reservation(x, goldenReservationOptions(t))
	if HasErrors(ps) {
		t.Fatalf("problems: %+v", ps)
	}
	got := map[string]string{}
	for _, s := range resItem(t, b).RoomStay.RoomRates[0].StayProfiles {
		got[s.ProfileIDList[0].ID] = s.ReservationProfileType
	}
	want := map[string]string{"{{profile:600}}": "TravelAgent", "{{profile:700}}": "Source", "{{profile:800}}": "ReservationContact"}
	if !maps.Equal(got, want) {
		t.Errorf("stay profiles %v, want %v", got, want)
	}
}

// TestReservationContactAsGuest: with no GUEST the first CONTACT is the primary guest and stays
// linked as ReservationContact (phase 37k); a GUEST always wins; other types never stand in.
func TestReservationContactAsGuest(t *testing.T) {
	contact := oxi.ResProfile{Profile: &oxi.Profile{ProfileType: "CONTACT", ResortProfileID: "800"}}
	company := oxi.ResProfile{Profile: &oxi.Profile{ProfileType: "CORPORATE", ResortProfileID: "900"}}
	guestOf := func(b *ReservationBody) string {
		g := resItem(t, b).ReservationGuests
		if len(g) != 1 || !g[0].Primary {
			t.Fatalf("guests %+v, want one primary", g)
		}
		return g[0].ProfileInfo.ProfileIDList[0].ID
	}
	stayOf := func(b *ReservationBody) map[string]string {
		got := map[string]string{}
		for _, s := range resItem(t, b).RoomStay.RoomRates[0].StayProfiles {
			got[s.ProfileIDList[0].ID] = s.ReservationProfileType
		}
		return got
	}

	// CONTACT + CORPORATE (V5 6459535): the contact is the guest, the company stays attached
	x := minimalReservation()
	x.ResProfiles = []oxi.ResProfile{contact, company}
	b, ps := Reservation(x, goldenReservationOptions(t))
	if HasErrors(ps) {
		t.Fatalf("problems: %+v", ps)
	}
	if g := guestOf(b); g != "{{profile:800}}" {
		t.Errorf("guest %s, want the contact 800", g)
	}
	if want := map[string]string{"{{profile:800}}": "ReservationContact", "{{profile:900}}": "Company"}; !maps.Equal(stayOf(b), want) {
		t.Errorf("stay profiles %v, want %v", stayOf(b), want)
	}
	if !dayUseProblem(ps, SeverityWarning, "the contact profile 800 is the guest") {
		t.Errorf("no contact-as-guest warning: %+v", ps)
	}

	// a GUEST stays the guest; the contact is only attached
	x = minimalReservation()
	x.ResProfiles = append(x.ResProfiles, contact)
	b, ps = Reservation(x, goldenReservationOptions(t))
	if g := guestOf(b); g != "{{profile:500}}" || dayUseProblem(ps, SeverityWarning, "contact profile") {
		t.Errorf("guest %s, want the GUEST 500 and no warning: %+v", g, ps)
	}

	// a company alone never stands in for the guest on a real room
	x = minimalReservation()
	x.ResProfiles = []oxi.ResProfile{company}
	if _, ps := Reservation(x, goldenReservationOptions(t)); !dayUseProblem(ps, SeverityError, "reservation has no guest profile") {
		t.Errorf("company only: %+v", ps)
	}
}

// TestReservationRatePlans (phase 37l): each V5 RatePlan of the stay is a roomRates entry on its
// own nights; the plans must cover the stay night by night.
func TestReservationRatePlans(t *testing.T) {
	plan := func(start string, nights, amount string) oxi.RatePlan {
		return oxi.RatePlan{
			RatePlanCode: "O15A4",
			TimeSpan:     &oxi.TimeSpan{StartTime: start + "T00:00:00.000", NumberOfTimeUnits: nights},
			Rates: []oxi.Rate{{
				Amount:   &oxi.Amount{CurrencyCode: "MYR", ValueNum: amount},
				TimeSpan: &oxi.TimeSpan{StartTime: start + "T00:00:00.000", NumberOfTimeUnits: nights},
				Adults:   "2", Children: "0", RateRoomType: "SUAT",
			}},
		}
	}
	// listed out of order on purpose: the entries follow the dates
	x := minimalReservation()
	x.RoomStays[0].RatePlans = []oxi.RatePlan{plan("2026-07-01", "1", "400"), plan("2026-06-30", "1", "382.5")}
	b, ps := Reservation(x, goldenReservationOptions(t))
	if HasErrors(ps) {
		t.Fatalf("problems: %+v", ps)
	}
	rrs := resItem(t, b).RoomStay.RoomRates
	if len(rrs) != 2 {
		t.Fatalf("roomRates %+v, want 2", rrs)
	}
	for i, want := range [][3]string{{"2026-06-30", "2026-06-30", "382.5"}, {"2026-07-01", "2026-07-01", "400"}} {
		rr := rrs[i]
		got := [3]string{rr.Start, rr.End, strconv.FormatFloat(float64(rr.Rates.Rate[0].Base.AmountBeforeTax), 'f', -1, 64)}
		if got != want || rr.RatePlanCode == "" || rr.RoomType != rrs[0].RoomType || len(rr.StayProfiles) != len(rrs[0].StayProfiles) {
			t.Errorf("entry %d = %v %+v, want %v", i, got, rr, want)
		}
	}

	// a gap (or an overlap) is an error: OPERA Cloud needs a rate on every night
	x.RoomStays[0].RatePlans = []oxi.RatePlan{plan("2026-06-30", "1", "382.5"), plan("2026-07-02", "1", "400")}
	if _, ps := Reservation(x, goldenReservationOptions(t)); !dayUseProblem(ps, SeverityError, "do not cover the stay night by night") {
		t.Errorf("gap: %+v", ps)
	}
	x.RoomStays[0].RatePlans = []oxi.RatePlan{plan("2026-06-30", "2", "382.5"), plan("2026-07-01", "1", "400")}
	if _, ps := Reservation(x, goldenReservationOptions(t)); !dayUseProblem(ps, SeverityError, "do not cover the stay night by night") {
		t.Errorf("overlap: %+v", ps)
	}
}

// TestReservationShare: mfshareCode names the partner; the leg with a rate is the main one.
// With ShareRoomless the joining leg is sent without its room, the main leg keeps it.
func TestReservationShare(t *testing.T) {
	if _, ok := Share(minimalReservation()); ok {
		t.Error("a reservation without mfshareCode is shared")
	}
	main, join := minimalReservation(), minimalReservation()
	main.RoomStays[0].ShareCode, join.RoomStays[0].ShareCode = "7433003.1", " 7413747.1 "
	join.RoomStays[0].RatePlans[0].Rates[0].Amount.ValueNum = "0"
	main.RoomStays[0].RoomID, join.RoomStays[0].RoomID = "1209", "1209"
	if sh, ok := Share(main); !ok || !reflect.DeepEqual(sh, ShareLeg{Partner: "7433003", Leg: "1", Partners: []string{"7433003"}, Rated: true, Room: "1209"}) {
		t.Errorf("main %+v %v", sh, ok)
	}
	if sh, ok := Share(join); !ok || !reflect.DeepEqual(sh, ShareLeg{Partner: "7413747", Leg: "1", Partners: []string{"7413747"}, Room: "1209"}) {
		t.Errorf("join %+v %v", sh, ok)
	}
	opt := goldenReservationOptions(t)
	for name, tc := range map[string]struct {
		x        *oxi.Reservation
		roomless bool
		want     string
	}{
		"joining, flag on":  {join, true, ""},
		"joining, flag off": {join, false, "1209"},
		"main, flag on":     {main, true, "1209"},
	} {
		opt.ShareRoomless = tc.roomless
		b, ps := Reservation(tc.x, opt)
		if HasErrors(ps) {
			t.Fatalf("%s: %+v", name, ps)
		}
		if got := resItem(t, b).RoomStay.RoomRates[0].RoomID; got != tc.want {
			t.Errorf("%s: room %q, want %q", name, got, tc.want)
		}
	}
	if got := CombineShare("AJM", "870949"); got.Criteria.ExistingReservationID != (IDRef{ID: "870949", Type: "Reservation"}) || got.Criteria.CombineShareInstruction.DistributionType != "Entire" || got.Criteria.HotelID != "AJM" {
		t.Errorf("combine request %+v", got)
	}
}

// TestReservationShareOverrideInventory (phase 25a): overrideInventoryCheck is on the joining leg
// of a share that will be combined, and only there; off, no body has the key.
func TestReservationShareOverrideInventory(t *testing.T) {
	main, join, plain := minimalReservation(), minimalReservation(), minimalReservation()
	main.RoomStays[0].ShareCode, join.RoomStays[0].ShareCode = "7433003.1", "7413747.1"
	join.RoomStays[0].RatePlans[0].Rates[0].Amount.ValueNum = "0"
	join.ReservationID = "J1"
	opt := goldenReservationOptions(t)
	opt.ShareRoomless = true
	for name, tc := range map[string]struct {
		x        *oxi.Reservation
		on       bool
		roomless bool
		keeps    bool
		want     bool
	}{
		"joining, setting on":           {join, true, true, false, true},
		"joining, setting off":          {join, false, true, false, false},
		"main leg, setting on":          {main, true, true, false, false},
		"plain reservation, setting on": {plain, true, true, false, false},
		"joining, not combined":         {join, true, true, true, false},
		"joining, combine shares off":   {join, true, false, false, false},
	} {
		o := opt
		o.ShareOverrideInventory, o.ShareRoomless = tc.on, tc.roomless
		if tc.keeps {
			o.ShareKeepsRoom = func(rid string) bool { return rid == "J1" }
		}
		b, ps := Reservation(tc.x, o)
		if HasErrors(ps) {
			t.Fatalf("%s: %+v", name, ps)
		}
		if got := resItem(t, b).OverrideInventoryCheck; got != tc.want {
			t.Errorf("%s: overrideInventoryCheck %v, want %v", name, got, tc.want)
		}
		raw, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		if has := strings.Contains(string(raw), "overrideInventoryCheck"); has != tc.want {
			t.Errorf("%s: key in the body %v, want %v", name, has, tc.want)
		}
	}
}

// TestReservationShareBlockSettings (phase 38a tests B5 b and B6): shareAutoBorrow puts
// autoBorrowFromHouse on a joining leg that carries its block, and only there;
// shareWithoutBlock leaves the block out of that leg with a warning (no autoBorrowFromHouse
// then: the leg has no block). Main legs, legs not combined and reservations without a block
// keep their block and get no flag; both off, no body has the key.
func TestReservationShareBlockSettings(t *testing.T) {
	main, join, plain, noBlock := minimalReservation(), minimalReservation(), minimalReservation(), minimalReservation()
	main.RoomStays[0].ShareCode, join.RoomStays[0].ShareCode = "J1", "M1"
	noBlock.RoomStays[0].ShareCode = "M1"
	for _, x := range []*oxi.Reservation{join, noBlock} {
		x.RoomStays[0].RatePlans[0].Rates[0].Amount.ValueNum = "0"
		x.ReservationID = "J1"
	}
	main.ReservationID = "M1"
	for _, x := range []*oxi.Reservation{main, join, plain} {
		x.RoomStays[0].InventoryBlockCode = "SHB140427X"
	}
	opt := goldenReservationOptions(t)
	opt.ShareRoomless = true
	opt.BlockID = func(string) string { return "165546" }
	for name, tc := range map[string]struct {
		x                     *oxi.Reservation
		borrow, without, keep bool
		wantBorrow, wantBlock bool
		wantWarn              bool
	}{
		"joining, borrow":             {join, true, false, false, true, true, false},
		"joining, both off":           {join, false, false, false, false, true, false},
		"joining, without block":      {join, false, true, false, false, false, true},
		"joining, both on":            {join, true, true, false, false, false, true},
		"joining, not combined":       {join, true, true, true, false, true, false},
		"main leg, both on":           {main, true, true, false, false, true, false},
		"plain reservation, both on":  {plain, true, true, false, false, true, false},
		"joining without block in V5": {noBlock, true, true, false, false, false, false},
	} {
		o := opt
		o.ShareAutoBorrow, o.ShareWithoutBlock = tc.borrow, tc.without
		if tc.keep {
			o.ShareKeepsRoom = func(rid string) bool { return rid == "J1" }
		}
		b, ps := Reservation(tc.x, o)
		if HasErrors(ps) {
			t.Fatalf("%s: %+v", name, ps)
		}
		item := resItem(t, b)
		if item.AutoBorrowFromHouse != tc.wantBorrow {
			t.Errorf("%s: autoBorrowFromHouse %v, want %v", name, item.AutoBorrowFromHouse, tc.wantBorrow)
		}
		if got := item.RoomStay.RoomRates[0].ReservationBlock != nil; got != tc.wantBlock {
			t.Errorf("%s: block on the room rate %v, want %v", name, got, tc.wantBlock)
		}
		if got := findProblem(ps, "RoomStays/RoomStay/inventoryBlockCode") != nil; got != tc.wantWarn {
			t.Errorf("%s: warning %v, want %v (%+v)", name, got, tc.wantWarn, ps)
		}
		if want := map[bool]string{true: "SHB140427X", false: ""}[tc.wantWarn]; ShareLeavesBlock(tc.x, o) != want {
			t.Errorf("%s: ShareLeavesBlock %q, want %q", name, ShareLeavesBlock(tc.x, o), want)
		}
		raw, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		if has := strings.Contains(string(raw), "autoBorrowFromHouse"); has != tc.wantBorrow {
			t.Errorf("%s: key in the body %v, want %v", name, has, tc.wantBorrow)
		}
	}
}

// TestReservationOldTraces: with the business date known, a trace dated before it is left out
// with a warning (UAT answers HTTP 500 to it); without it (offline) every trace is sent.
func TestReservationOldTraces(t *testing.T) {
	x := minimalReservation()
	x.RoomStays[0].Traces = []oxi.Trace{
		{TraceDepartment: "FO", TraceDate: "2025-08-25T16:00:00.000", TraceText: "old"},
		{TraceDepartment: "FO", TraceDate: "2025-11-19T07:00:00.000", TraceText: "on the business date"},
	}
	opt := goldenReservationOptions(t)
	for date, want := range map[string]int{"": 2, "2025-11-19": 1} {
		opt.BusinessDate = date
		b, ps := Reservation(x, opt)
		if HasErrors(ps) {
			t.Fatalf("%q: %+v", date, ps)
		}
		tr := resItem(t, b).Traces
		warned := findProblem(ps, "ReservationTraces/ReservationTrace[1]/traceDate") != nil
		if len(tr) != want || warned != (want == 1) || (want == 1 && tr[0].TraceText != "on the business date") {
			t.Errorf("business date %q: traces %+v, warned %v", date, tr, warned)
		}
	}
}

// TestReservationArrivalBeforeBusinessDate: with the business date known (decisions.md
// 2026-10-23), a reservation that is not in-house arriving before it is an error (BLK00093); an
// in-house one starts on the business date, its earlier rate nights left out; one with no night
// left is an error. Offline, the V5 dates are kept. The sample stays 2026-06-30..2026-07-02.
func TestReservationArrivalBeforeBusinessDate(t *testing.T) {
	tests := []struct {
		name, status, business, wantArrival, wantRateStart string
		wantErr, wantWarn                                  bool
	}{
		{"offline", "RESERVED", "", "2026-06-30", "2026-06-30", false, false},
		{"future", "RESERVED", "2026-06-30", "2026-06-30", "2026-06-30", false, false},
		{"reserved, arrival passed", "RESERVED", "2026-07-01", "2026-06-30", "2026-06-30", true, false},
		{"in-house, arrived earlier", "INHOUSE", "2026-07-01", "2026-07-01", "2026-07-01", false, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			x := minimalReservation()
			x.RoomStays[0].ReservationStatusType = tc.status
			opt := goldenReservationOptions(t)
			opt.BusinessDate = tc.business
			b, ps := Reservation(x, opt)
			pr := findProblem(ps, "RoomStay/TimeSpan/startTime")
			if HasErrors(ps) != tc.wantErr || (pr != nil && pr.Severity == SeverityWarning) != tc.wantWarn {
				t.Fatalf("problems %+v", ps)
			}
			rs := resItem(t, b).RoomStay
			rate := rs.RoomRates[0]
			if rs.ArrivalDate != tc.wantArrival || rs.DepartureDate != "2026-07-02" || rate.Start != tc.wantArrival || rate.Rates.Rate[0].Start != tc.wantRateStart {
				t.Errorf("stay %s..%s, room rate from %s, rate from %s", rs.ArrivalDate, rs.DepartureDate, rate.Start, rate.Rates.Rate[0].Start)
			}
		})
	}
}

// TestReservationPast: a reservation that departs on or before the business date is over,
// whatever its status: no body, one warning and no other problem, so its file goes to Ignore
// (decisions.md 2026-10-25). minimalReservation stays 2026-06-30..2026-07-02.
func TestReservationPast(t *testing.T) {
	tests := []struct {
		name, status, business string
		past                   bool
	}{
		{"offline", "INHOUSE", "", false},
		{"in-house, departs after the business date", "INHOUSE", "2026-07-01", false},
		{"in-house, departs on the business date", "INHOUSE", "2026-07-02", true},
		{"in-house, departed before the business date", "inhouse", "2026-08-15", true},
		{"reserved, departs after the business date", "RESERVED", "2026-07-01", false},
		{"reserved, departed before the business date", "RESERVED", "2026-08-15", true},
		{"cancelled, departed before the business date", "CANCELED", "2026-08-15", true},
		{"checked out, departs on the business date", "CHECKEDOUT", "2026-07-02", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			x := minimalReservation()
			x.RoomStays[0].ReservationStatusType = tc.status
			x.ResProfiles = nil // a problem of its own, never reported for a past stay
			dep, past := ReservationPast(x, ReservationOptions{BusinessDate: tc.business})
			if past != tc.past || (past && dep != "2026-07-02") {
				t.Fatalf("ReservationPast = %s, %v", dep, past)
			}
			if !past {
				return
			}
			opt := goldenReservationOptions(t)
			opt.BusinessDate = tc.business
			b, ps := Reservation(x, opt)
			if b != nil || len(ps) != 1 || ps[0].Severity != SeverityWarning || !strings.Contains(ps[0].Problem, "the stay is over") {
				t.Errorf("body %v, problems %+v", b != nil, ps)
			}
		})
	}
	if _, past := ReservationPast(&oxi.Reservation{}, ReservationOptions{BusinessDate: "2026-08-15"}); past {
		t.Error("a reservation without a room stay is past")
	}
}

// TestReservationDefaultPaymentMethod: OPERA Cloud refuses a reservation without a payment
// method on window 1 (RSV01314); without one in V5 the setting is sent with a warning, and
// without the setting it is an error before posting (decisions.md 2026-10-20).
func TestReservationDefaultPaymentMethod(t *testing.T) {
	x := minimalReservation()
	x.RoomStays[0].PaymentInstructions = nil
	opt := goldenReservationOptions(t)
	_, ps := Reservation(x, opt)
	if pr := findProblem(ps, "PaymentInstruction/mfPaymentMethod"); pr == nil || pr.Severity != SeverityError {
		t.Errorf("no setting: %+v", ps)
	}
	opt.DefaultPaymentMethod = "CA"
	b, ps := Reservation(x, opt)
	pm := resItem(t, b).ReservationPaymentMethods
	if pr := findProblem(ps, "PaymentInstruction/mfPaymentMethod"); pr == nil || pr.Severity != SeverityWarning || len(pm) != 1 || pm[0].PaymentMethod != "CA" || pm[0].FolioView != 1 || pm[0].PaymentCard != nil {
		t.Errorf("with the setting: %+v %+v", pm, ps)
	}
	opt.DefaultPaymentMethod = "NOPE"
	if _, ps := Reservation(x, opt); !HasErrors(ps) {
		t.Errorf("a default not in the cloud catalogue: %+v", ps)
	}
	// A V5 payment method wins over the setting.
	opt.DefaultPaymentMethod = "CA"
	if b, _ := Reservation(minimalReservation(), opt); resItem(t, b).ReservationPaymentMethods[0].PaymentMethod == "CA" && minimalReservation().RoomStays[0].PaymentInstructions[0].PaymentMethod != "CA" {
		t.Error("the setting replaced the V5 payment method")
	}
}

// TestGuestCountsDisagree: a GuestCounts block (reservation or room stay) that differs from the
// first rate is a warning naming both, once; the rate's counts are still sent. Blocks that agree,
// or none, give nothing (sample 197807137: GuestCounts 4 adults 1 child, rate 2 children).
func TestGuestCountsDisagree(t *testing.T) {
	opt := goldenReservationOptions(t)
	gc := func(a, c string, buckets ...string) []oxi.GuestCount {
		out := []oxi.GuestCount{{AgeQualifyingCode: "ADULT", Count: a}, {AgeQualifyingCode: "CHILD", Count: c}}
		for i, n := range buckets {
			out = append(out, oxi.GuestCount{AgeQualifyingCode: fmt.Sprintf("CHILDREN%d", i+1), Count: n})
		}
		return out
	}
	tests := []struct {
		name      string
		res, stay []oxi.GuestCount
		want      []string // warning fields, in order
		msg       string
	}{
		{"none", nil, nil, nil, ""},
		{"agree, bucket codes missing = 0", gc("4", "2"), gc("4", "2", "0", "0", "0", "0", "0"), nil, ""},
		{"both differ: one warning", gc("4", "1"), gc("4", "1"), []string{"GuestCounts"},
			"guest counts (4 adults, 1 child) differ from the first rate (4 adults, 2 children): the rate's counts are sent"},
		{"only the room stay differs", gc("4", "2"), gc("3", "2"), []string{"RoomStay/GuestCounts"}, "(3 adults, 2 children)"},
		{"a bucket differs", gc("4", "2", "1"), nil, []string{"GuestCounts"}, "(4 adults, 2 children, V5 bucket 1: 1)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			x := minimalReservation()
			rate := &x.RoomStays[0].RatePlans[0].Rates[0]
			rate.Adults, rate.Children = "4", "2"
			x.GuestCounts, x.RoomStays[0].GuestCounts = tt.res, tt.stay
			b, ps := Reservation(x, opt)
			var got []string
			for _, p := range ps {
				if strings.HasSuffix(p.Field, "GuestCounts") {
					got = append(got, p.Field)
					if p.Severity != SeverityWarning || !strings.Contains(p.Problem, tt.msg) {
						t.Errorf("problem %+v, want a warning with %q", p, tt.msg)
					}
				}
			}
			if fmt.Sprint(got) != fmt.Sprint(tt.want) {
				t.Errorf("warnings on %v, want %v", got, tt.want)
			}
			if g := resItem(t, b).RoomStay.RoomRates[0].GuestCounts; g.Adults != 4 || g.Children != 2 {
				t.Errorf("sent %+v, want the rate's counts", g)
			}
		})
	}
}

// Phase 35d: with sharerOwnPMSID on (35e), a PMSID that is another reservation's (a V5 export
// copies the main leg's PMSID onto each sharer) is sent as the reservation's own ID, with a
// warning; an own PMSID is left alone.
func TestReservationPMSIDOwn(t *testing.T) {
	guest := oxi.Reference{Type: "GUESTID", ReferenceNumber: "100", LegNumber: "1"}
	pms := func(n string) oxi.Reference { return oxi.Reference{Type: "PMSID", ReferenceNumber: n, LegNumber: "1"} }
	cases := []struct {
		name  string
		rid   string
		in    []oxi.Reference
		want  []string // the IDs sent, in order
		warns []string // the PMSID warnings expected
	}{
		{"own", "100", []oxi.Reference{guest, pms("100")}, []string{"100", "100"}, nil},
		{"main leg's", "100", []oxi.Reference{guest, pms("99")}, []string{"100", "100"}, []string{"PMSID is not the reservation's own ID"}},
		{"no PMSID", "100", []oxi.Reference{guest}, []string{"100"}, nil},
		{"two, none own", "100", []oxi.Reference{guest, pms("98"), pms("99")}, []string{"100", "100"},
			[]string{"PMSID is not the reservation's own ID", "2 PMSID references: one kept"}},
		{"two, second own", "100", []oxi.Reference{guest, pms("99"), pms("100")}, []string{"100", "100"}, []string{"2 PMSID references: one kept"}},
		// A reference left out before the PMSID must not shift the field named in the warning.
		{"empty reference first", "100", []oxi.Reference{{Type: "LIBRA"}, guest, pms("99")}, []string{"100", "100"}, []string{"PMSID is not the reservation's own ID"}},
		{"no reservation ID", "", []oxi.Reference{guest, pms("99")}, []string{"100", "99"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x := minimalReservation()
			x.ReservationID = c.rid
			x.ResGuests[0].References = c.in
			opt := goldenReservationOptions(t)
			opt.SharerOwnPMSID = true
			b, ps := Reservation(x, opt)
			refs := resItem(t, b).ExternalReferences
			var ids []string
			for _, r := range refs {
				ids = append(ids, r.ID)
				if r.IDContext == "PMSID" && (r.IDExtension == nil || *r.IDExtension != 1) {
					t.Errorf("leg number lost: %+v", r)
				}
			}
			if strings.Join(ids, ",") != strings.Join(c.want, ",") {
				t.Fatalf("references %v, want %v", ids, c.want)
			}
			var got []string
			for _, p := range ps {
				if !strings.Contains(p.Problem, "PMSID") {
					continue
				}
				if p.Severity != SeverityWarning || strings.ContainsAny(p.Field, "0123456789") {
					t.Errorf("PMSID problem: %+v", p)
				}
				got = append(got, p.Problem)
			}
			if len(got) != len(c.warns) {
				t.Fatalf("warnings %q, want %q", got, c.warns)
			}
			for i, w := range c.warns {
				if !strings.HasPrefix(got[i], w) {
					t.Errorf("warning %q, want %q…", got[i], w)
				}
			}
		})
	}
}

// Phase 57a: a V5 TA_RECORD_LOCATOR is sent as reservationIdList TaRecordLocator only, not in
// externalReferences (the other references stay); only the first is sent, a different second
// one is a warning.
func TestReservationTARecordLocator(t *testing.T) {
	ta := func(n string) oxi.Reference { return oxi.Reference{Type: "TA_RECORD_LOCATOR", ReferenceNumber: n} }
	pms := oxi.Reference{Type: "PMSID", ReferenceNumber: "100", LegNumber: "1"}
	cases := []struct {
		name  string
		in    []oxi.Reference
		want  string // the TaRecordLocator sent, "" for none
		warns int
	}{
		{"none", []oxi.Reference{pms}, "", 0},
		{"one", []oxi.Reference{pms, ta("2363379250")}, "2363379250", 0},
		{"lower-case type, spaces", []oxi.Reference{{Type: "ta_record_locator", ReferenceNumber: " YAC/24907493 "}}, "YAC/24907493", 0},
		{"empty number", []oxi.Reference{ta("")}, "", 0},
		{"same twice", []oxi.Reference{ta("A1"), ta("A1")}, "A1", 0},
		{"two different", []oxi.Reference{ta("A1"), ta("B2")}, "A1", 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x := minimalReservation()
			x.ReservationID = "100"
			x.ResGuests[0].References = c.in
			b, ps := Reservation(x, goldenReservationOptions(t))
			item := resItem(t, b)
			got := ""
			if len(item.ReservationIDList) > 1 {
				t.Fatalf("reservationIdList %+v, want at most one entry", item.ReservationIDList)
			}
			if len(item.ReservationIDList) == 1 {
				if item.ReservationIDList[0].Type != "TaRecordLocator" {
					t.Fatalf("type %q, want TaRecordLocator", item.ReservationIDList[0].Type)
				}
				got = item.ReservationIDList[0].ID
			}
			if got != c.want {
				t.Fatalf("TaRecordLocator %q, want %q", got, c.want)
			}
			// Not in externalReferences; every other reference is (decisions.md 2026-12-04).
			for _, r := range c.in {
				if strings.TrimSpace(r.ReferenceNumber) == "" {
					continue
				}
				isTA := strings.EqualFold(strings.TrimSpace(r.Type), "TA_RECORD_LOCATOR")
				has := slices.ContainsFunc(item.ExternalReferences, func(e ExternalReference) bool {
					return strings.EqualFold(e.IDContext, strings.TrimSpace(r.Type)) && e.ID == strings.TrimSpace(r.ReferenceNumber)
				})
				if has == isTA {
					t.Errorf("reference %+v: in externalReferences = %v, want %v (%+v)", r, has, !isTA, item.ExternalReferences)
				}
			}
			n := 0
			for _, p := range ps {
				if strings.Contains(p.Field, "TA_RECORD_LOCATOR") {
					if p.Severity != SeverityWarning {
						t.Errorf("problem %+v, want a warning", p)
					}
					n++
				}
			}
			if n != c.warns {
				t.Fatalf("%d TA record locator warnings, want %d", n, c.warns)
			}
		})
	}
}

// Phase 35e: with sharerOwnPMSID off (the default) a PMSID that is another reservation's is an
// error naming the switch, and the references are sent as exported; an own PMSID among several
// is still the one kept (no ID is changed).
func TestReservationPMSIDOwnOff(t *testing.T) {
	guest := oxi.Reference{Type: "GUESTID", ReferenceNumber: "100", LegNumber: "1"}
	pms := func(n string) oxi.Reference { return oxi.Reference{Type: "PMSID", ReferenceNumber: n, LegNumber: "1"} }
	cases := []struct {
		name    string
		in      []oxi.Reference
		want    []string
		wantErr bool
	}{
		{"own", []oxi.Reference{guest, pms("100")}, []string{"100", "100"}, false},
		{"main leg's", []oxi.Reference{guest, pms("99")}, []string{"100", "99"}, true},
		{"two, none own", []oxi.Reference{guest, pms("98"), pms("99")}, []string{"100", "98", "99"}, true},
		{"two, second own", []oxi.Reference{guest, pms("99"), pms("100")}, []string{"100", "100"}, false},
		{"no PMSID", []oxi.Reference{guest}, []string{"100"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x := minimalReservation()
			x.ResGuests[0].References = c.in
			b, ps := Reservation(x, goldenReservationOptions(t)) // sharerOwnPMSID off
			var ids []string
			for _, r := range resItem(t, b).ExternalReferences {
				ids = append(ids, r.ID)
			}
			if strings.Join(ids, ",") != strings.Join(c.want, ",") {
				t.Errorf("references %v, want %v", ids, c.want)
			}
			gotErr := false
			for _, p := range ps {
				if p.Severity == SeverityError && strings.Contains(p.Problem, "PMSID") {
					gotErr = true
					if !strings.Contains(p.Problem, "sharerOwnPMSID") || !strings.Contains(p.Problem, "own ID 100") {
						t.Errorf("error without the hint: %q", p.Problem)
					}
				}
			}
			if gotErr != c.wantErr {
				t.Errorf("PMSID error = %v, want %v: %+v", gotErr, c.wantErr, ps)
			}
		})
	}
}
