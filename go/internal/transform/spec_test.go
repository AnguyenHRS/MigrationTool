package transform

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// swagger is the part of a Swagger 2.0 file needed to walk a body against its schema.
type swagger struct {
	Definitions map[string]*schema `json:"definitions"`
}

type schema struct {
	Ref        string             `json:"$ref"`
	Type       string             `json:"type"`
	Properties map[string]*schema `json:"properties"`
	Items      *schema            `json:"items"`
	AllOf      []*schema          `json:"allOf"`
}

// loadSpec reads docs/ohip-specs/property/v1/<name>.json ("crm", "rsv").
func loadSpec(t *testing.T, name string) *swagger {
	t.Helper()
	data, err := os.ReadFile("../../../docs/ohip-specs/property/v1/" + name + ".json")
	if err != nil {
		t.Skipf("%s spec not available: %v", name, err)
	}
	var s swagger
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	return &s
}

// resolve follows $ref and merges allOf into one property set.
func (s *swagger) resolve(sc *schema) *schema {
	for sc != nil && sc.Ref != "" {
		sc = s.Definitions[sc.Ref[strings.LastIndex(sc.Ref, "/")+1:]]
	}
	if sc == nil || len(sc.AllOf) == 0 {
		return sc
	}
	merged := &schema{Type: sc.Type, Properties: map[string]*schema{}, Items: sc.Items}
	for k, v := range sc.Properties {
		merged.Properties[k] = v
	}
	for _, part := range sc.AllOf {
		for k, v := range s.resolve(part).Properties {
			merged.Properties[k] = v
		}
	}
	return merged
}

// unknownKeys lists every key of v that the schema does not declare.
func (s *swagger) unknownKeys(path string, v any, sc *schema) []string {
	sc = s.resolve(sc)
	if sc == nil {
		return []string{path + ": no schema"}
	}
	var out []string
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			prop, ok := sc.Properties[k]
			if !ok {
				out = append(out, path+"."+k)
				continue
			}
			out = append(out, s.unknownKeys(path+"."+k, e, prop)...)
		}
	case []any:
		for i, e := range x {
			out = append(out, s.unknownKeys(fmt.Sprintf("%s[%d]", path, i), e, sc.Items)...)
		}
	}
	return out
}

// TestProfileKeysInSpec: every key the transformer emits exists in the CRM spec, on
// profileType for guests (postProfile) and companyProfileType for companies
// (postCompanyProfile). Uses the full fixture so fields absent from the samples are covered.
func TestProfileKeysInSpec(t *testing.T) {
	spec := loadSpec(t, "crm")
	bodies := map[string]*ProfileBody{}
	opt := goldenOptions(t)
	samples, _ := filepath.Glob(filepath.Join(testdataDir, "samples", "profile", "*.xml"))
	for _, path := range samples {
		bodies[filepath.Base(path)], _ = transformFile(t, path, opt)
	}
	bodies["full guest"] = fullBody(false)
	bodies["full company"] = fullBody(true)

	for name, b := range bodies {
		var v map[string]any
		if err := json.Unmarshal(encode(t, b), &v); err != nil {
			t.Fatal(err)
		}
		var details any
		var root string
		if b.CompanyDetails != nil {
			details, root = v["companyDetails"], "companyProfileType"
		} else {
			details, root = v["profileDetails"], "profileType"
		}
		if bad := spec.unknownKeys(root, details, &schema{Ref: "#/definitions/" + root}); len(bad) > 0 {
			t.Errorf("%s: keys not in the spec: %v", name, bad)
		}
	}
}

// TestProfileStructKeysSorted: struct fields must be declared in sorted key order, or the
// CLI output would not have sorted keys. Re-encoding through a map sorts them; the bytes
// must not change.
func TestProfileStructKeysSorted(t *testing.T) {
	for _, company := range []bool{false, true} {
		got := encode(t, fullBody(company))
		var v any
		if err := json.Unmarshal(got, &v); err != nil {
			t.Fatal(err)
		}
		if sorted := encode(t, v); string(sorted) != string(got) {
			t.Errorf("company=%v: struct field order is not sorted:\n%s", company, got)
		}
	}
}

// fullBody sets every field the transformer can emit, with dummy values.
func fullBody(company bool) *ProfileBody {
	d := &ProfileDetails{
		Addresses: &Addresses{AddressInfo: []AddressInfo{{Address{
			AddressLine: []string{"l1"}, CityName: "c", Country: &Country{Code: "TH", Value: "TH"},
			Language: "E", PostalCode: "1", PrimaryInd: true, State: "s", Type: "HOME",
		}}}},
		Comments:       &ProfileComments{CommentInfo: []ProfileCommentInfo{{Comment: ProfileNote{CommentTitle: "t", CreateDateTime: "2026-01-01T00:00:00+07:00", CreatorID: "u", Text: CommentText{Value: "v"}, Type: "GEN"}}}},
		CreateDateTime: "2020-01-01T00:00:00+07:00",
		CreatorID:      "u",
		Emails:         &Emails{EmailInfo: []EmailInfo{{Email{EmailAddress: "a@b.c", PrimaryInd: true, Type: "EMAIL"}}}},
		ProfileMemberships: &ProfileMemberships{ProfileMembership: []Membership{{
			ExpireDate: "2030-01-01", Inactive: true, MembershipID: "1", MembershipLevel: "SILVER", MembershipType: "ONYXRWD", NameOnCard: "n", SignupDate: "2020-01-01",
		}}},
		ProfileRestrictions: &ProfileRestrictions{Reason: "CASH", Restricted: true},
		ProfileType:         "Guest",
		StatusCode:          "Active",
		Telephones:          &Telephones{TelephoneInfo: []TelephoneInfo{{Telephone{PhoneNumber: "1", PhoneTechType: "PHONE", PhoneUseType: "HOME", PrimaryInd: true}}}},
		URLs:                &URLs{URLInfo: []URLInfo{{URL{Type: "WEB", TypeDescription: "Web Page", Value: "x"}}}},
		UserDefinedFields:   &UserDefinedFields{CharacterUDFs: []UDF{{Name: "UDFC10", Value: "1"}}},
	}
	if company {
		d.ProfileType = "Company"
		d.Company = &Company{AlternateLanguage: "E", AlternateName: "a", BusinessTitle: "b", CompanyName: "c", CompanyName2: "c2", CompanyName3: "c3"}
		d.CommissionInfoList = []CommissionInfo{{CommissionCode: "C", CurrencyCode: "THB"}}
		d.RegisteredProperty = "AJM"
		return &ProfileBody{CompanyDetails: d}
	}
	d.Customer = &Customer{
		BirthDate: "1980-01-01", BirthPlace: "Bangkok", Gender: "Female", Language: "E", Nationality: "SG", Profession: "p", VipStatus: "VIP1",
		Identifications: &Identifications{IdentificationInfo: []IdentificationInfo{{Identification{IDNumber: "1", IDType: "PASSPORT", IssuedPlace: "Bangkok"}}}},
		PersonName: []PersonName{{GivenName: "g", MiddleName: "m", NamePrefix: "Ms", NameTitle: "Ms", NameType: "Primary", Surname: "s"},
			{EnvelopeGreeting: "Dear", GivenName: "g2", NameTitle: "t", NameType: "Alternate", Surname: "s2"}},
	}
	d.MailingActions = &MailingActions{Active: true}
	d.MarkAsRecentlyAccessed = ptr(true)
	d.MarkForHistory = ptr(true)
	d.PrivacyInfo = &PrivacyInfo{AllowEmail: true, OptInMarketResearch: ptr(true)}
	d.RequestForHotel = "AJM"
	return &ProfileBody{ProfileDetails: d}
}

// TestReservationKeysInSpec: every key of every reservation body exists in rsv.json's
// postReservation body (createReservation), including fields the samples lack.
func TestReservationKeysInSpec(t *testing.T) {
	spec := loadSpec(t, "rsv")
	opt := goldenReservationOptions(t)
	bodies := map[string]*ReservationBody{"full": fullReservationBody()}
	samples, _ := filepath.Glob(filepath.Join(testdataDir, "samples", "reservation", "*.xml"))
	for _, path := range samples {
		bodies[filepath.Base(path)], _ = transformReservationFile(t, path, opt)
	}
	for name, b := range bodies {
		var v any
		if err := json.Unmarshal(encode(t, b), &v); err != nil {
			t.Fatal(err)
		}
		if bad := spec.unknownKeys("createReservation", v, &schema{Ref: "#/definitions/createReservation"}); len(bad) > 0 {
			t.Errorf("%s: keys not in the spec: %v", name, bad)
		}
	}
}

// TestFixedChargeKeysInSpec: the postFixedCharges body follows Oracle's Postman sample, which
// sends `fixedCharges` as one object where csh.json declares an array; the object itself is
// checked against fixedChargeType, and its keys must be in sorted order.
func TestFixedChargeKeysInSpec(t *testing.T) {
	spec := loadSpec(t, "csh")
	full := FixedChargeRequest{FixedCharges: FixedCharge{
		Charge:   FixedChargeDetail{ChargeAmount: FixedChargeAmount{Amount: 74.07}, Quantity: 1, Supplement: "s", Transaction: CodeOnly{Code: "1034"}},
		Schedule: FixedChargeSchedule{End: "2026-01-02", Frequency: "D", Start: "2026-01-01"},
	}}
	got := encode(t, full)
	var v map[string]any
	if err := json.Unmarshal(got, &v); err != nil {
		t.Fatal(err)
	}
	if bad := spec.unknownKeys("fixedCharges", v["fixedCharges"], &schema{Ref: "#/definitions/fixedChargeType"}); len(bad) > 0 {
		t.Errorf("keys not in the spec: %v", bad)
	}
	if sorted := encode(t, v); string(sorted) != string(got) {
		t.Errorf("struct field order is not sorted:\n%s", got)
	}
}

// TestKeywordsBodyInSpec: the putProfile keyword body (phase 17e) uses only keys of crm.json's
// profile definition, in sorted order.
func TestKeywordsBodyInSpec(t *testing.T) {
	spec := loadSpec(t, "crm")
	got := encode(t, NewKeywordsBody("1", []ProfileKeyword{{Type: "MASTER_ACCOUNT", Value: "VCHR"}}))
	var v any
	if err := json.Unmarshal(got, &v); err != nil {
		t.Fatal(err)
	}
	if bad := spec.unknownKeys("profile", v, &schema{Ref: "#/definitions/profile"}); len(bad) > 0 {
		t.Errorf("keys not in the spec: %v", bad)
	}
	if sorted := encode(t, v); string(sorted) != string(got) {
		t.Errorf("struct field order is not sorted:\n%s", got)
	}
}

// TestPreferencesBodyInSpec: the postPreference body (phase 17r) uses only keys of crm.json's
// preference definition, in sorted order. Its exact bytes follow Oracle's sample.
func TestPreferencesBodyInSpec(t *testing.T) {
	spec := loadSpec(t, "crm")
	got := encode(t, NewPreferencesBody("7835060", "HRSSG", []PreferenceGroup{{PreferenceType: "SPECIALS",
		Preference: []Preference{{Description: "Extra bed for child", PreferenceValue: "RWL"}, {PreferenceValue: "NS"}}}}))
	var v map[string]any
	if err := json.Unmarshal(got, &v); err != nil {
		t.Fatal(err)
	}
	// profileIdList is one object, as Oracle's sample sends it (the spec says array); the rest
	// is checked against the spec.
	coll := map[string]any{"preferenceCollections": v["preferenceCollections"]}
	if bad := spec.unknownKeys("preference", coll, &schema{Ref: "#/definitions/preference"}); len(bad) > 0 {
		t.Errorf("keys not in the spec: %v", bad)
	}
	if sorted := encode(t, v); string(sorted) != string(got) {
		t.Errorf("struct field order is not sorted:\n%s", got)
	}
	want := `{"preferenceCollections":[{"preference":[{"description":"Extra bed for child","global":false,"hotels":"HRSSG","preferenceValue":"RWL"},` +
		`{"global":false,"hotels":"HRSSG","preferenceValue":"NS"}],"preferenceType":"SPECIALS"}],"profileIdList":{"id":"7835060","type":"Profile"}}`
	var compact bytes.Buffer
	if err := json.Compact(&compact, got); err != nil || compact.String() != want {
		t.Errorf("got  %s\nwant %s", compact.String(), want)
	}
}

func TestReservationStructKeysSorted(t *testing.T) {
	got := encode(t, fullReservationBody())
	var v any
	if err := json.Unmarshal(got, &v); err != nil {
		t.Fatal(err)
	}
	if sorted := encode(t, v); string(sorted) != string(got) {
		t.Errorf("struct field order is not sorted:\n%s", got)
	}
}

// fullReservationBody sets every field the reservation transformer can emit. Amounts are
// not whole numbers: Money prints 1 as 1.0, a plain map re-encode would print 1.
func fullReservationBody() *ReservationBody {
	one := 1
	ref := []IDRef{{ID: "{{profile:1}}", Type: "Profile"}}
	r := ReservationItem{
		Alerts:                    []ResAlert{{Area: "Reservation", Code: "OTH", Description: "d", ScreenNotification: true}},
		Comments:                  []ResCommentInfo{{Comment: ResComment{CommentTitle: "t", CreateDateTime: "2026-01-01T00:00:00+07:00", CreatorID: "u", NotificationLocation: "RESERVATION", Text: CommentText{Value: "v"}, Type: "GEN"}}},
		ComputedReservationStatus: "Reserved",
		ExternalReferences:        []ExternalReference{{ID: "1", IDContext: "PMSID", IDExtension: &one}},
		HotelID:                   "AJM",
		InventoryItems:            &ResInventoryItems{Item: []ResInventoryItem{{Item: InventoryItemCode{Code: "BBC"}, Quantity: 1, TimeSpan: &DateRange{End: "2026-01-02", Start: "2026-01-01"}}}},
		PreferenceCollection:      []ResPreferenceGroup{{Preference: []ResPreference{{Description: "d", PreferenceValue: "NS"}}, PreferenceType: "SPECIALS"}},
		ReservationGuests:         []ResGuestInfo{{Primary: true, ProfileInfo: ProfileInfo{ProfileIDList: ref}}},
		ReservationPackages:       []ResPackage{{ConsumptionDetails: PackageConsumption{DefaultQuantity: 1}, EndDate: "2026-01-01", PackageCode: "TAX-AAN", StartDate: "2026-01-01"}},
		ReservationPaymentMethods: []ResPaymentMethod{{FolioView: 1, PaymentCard: &ResPaymentCard{CardHolderName: "h", CardNumber: TokenPlaceholder("1", "1111"), CardNumberLast4Digits: "1111", CardOrToken: "Token", ExpirationDate: "2030-01-31"}, PaymentMethod: "MC"}},
		ReservationStatus:         "Reserved",
		RoomStay: &ResRoomStay{
			ArrivalDate: "2026-01-01", BookingMedium: "SM", DepartureDate: "2026-01-02",
			ExpectedTimes: &ResExpectedTimes{ArrivalTime: "2026-01-01T15:00:00", DepartureTime: "2026-01-02T11:00:00"},
			Guarantee:     &ResGuarantee{GuaranteeCode: "DPPD"},
			RoomRates: []ResRoomRate{{
				End: "2026-01-01", GuestCounts: ResGuestCounts{Adults: 2, ChildAges: []ChildAge{{Age: 9}}, Children: 1},
				MarketCode: "M", NumberOfUnits: 1, RatePlanCode: "R",
				Rates:  ResRates{Rate: []ResRate{{Base: RateBase{AmountBeforeTax: 1.5, CurrencyCode: "MYR"}, Discount: RateDiscount{Amount: moneyPtr(0.5), CurrencyCode: "MYR", DiscountReason: "HS"}, End: "2026-01-01", Start: "2026-01-01"}}},
				RoomID: "101", RoomType: "SUAT", RoomTypeCharged: "SUAT", SourceCode: "OTA", Start: "2026-01-01",
				StayProfiles: []StayProfile{{ProfileIDList: ref, ReservationProfileType: "TravelAgent"}},
			}},
		},
		SourceOfSale:      &SourceOfSale{SourceCode: "AJM", SourceType: "PMS"},
		Traces:            []ResTrace{{DepartmentID: "FO", TimeInfo: TraceTimeInfo{TraceOn: "2026-01-01T10:00:00"}, TraceText: "t"}},
		UserDefinedFields: &UserDefinedFields{CharacterUDFs: []UDF{{Name: "UDFC14", Value: "AJM-1"}}},
	}
	return &ReservationBody{Reservations: ReservationList{Reservation: []ReservationItem{r}}}
}
