package transform

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestProfileAddOnly (phase 48): only what the cloud lacks is sent: an empty given name and
// birth date are filled (the whole primary name, the cloud surname kept), a new phone is added
// as not primary, a new local note is added; a differing title, nationality, UDF, a note of the
// same type and title with other text and a differing address are kept with a warning; nothing
// is removed; the home hotel is not sent.
func TestProfileAddOnly(t *testing.T) {
	cloud := cloudOf(t, `{
	 "customer":{"personName":[{"nameType":"Primary","surname":"Lee","nameTitle":"Dr"}],"nationality":"SG","gender":"Unknown"},
	 "addresses":{"addressInfo":[{"address":{"addressLine":["cloud street"],"type":"HOME"},"id":"A1","type":"Address"}]},
	 "telephones":{"telephoneInfo":[{"id":"T1","telephone":{"phoneNumber":"111","phoneTechType":"PHONE","phoneUseType":"HOME","primaryInd":true},"type":"Telephone"}]},
	 "userDefinedFields":{"characterUDFs":[{"name":"UDFC01","value":"UDF01 TEST"}]},
	 "comments":{"commentInfo":[{"comment":{"commentTitle":"t","hotelId":"HRSSG","text":{"value":"old"},"type":"GEN"},"id":"N1","type":"Comment"}]}
	}`)
	b := &ProfileBody{ProfileDetails: &ProfileDetails{
		ProfileType: "Guest", StatusCode: "Active", RequestForHotel: "HRSSG", RegisteredProperty: "HRSSG",
		Customer: &Customer{
			PersonName: []PersonName{{NameType: "Primary", Surname: "Lee", GivenName: "Ann", NameTitle: "Mrs"}},
			BirthDate:  "1980-01-02", Nationality: "MY", Gender: "Female",
		},
		Addresses:         &Addresses{AddressInfo: []AddressInfo{{Address: Address{AddressLine: []string{"v5 street"}, Type: "HOME", PrimaryInd: true}}}},
		Telephones:        &Telephones{TelephoneInfo: []TelephoneInfo{{Telephone{PhoneNumber: "111", PhoneTechType: "PHONE", PhoneUseType: "HOME", PrimaryInd: true}}, {Telephone{PhoneNumber: "222", PhoneTechType: "MOBILE", PhoneUseType: "MOBILE", PrimaryInd: true}}}},
		UserDefinedFields: &UserDefinedFields{CharacterUDFs: []UDF{{Name: "UDFC01", Value: "changed"}, {Name: "UDFC05", Value: "new"}}},
		Comments: &ProfileComments{CommentInfo: []ProfileCommentInfo{
			{Comment: NewProfileNote("GEN", "t", "new text", "HRSSG")},
			{Comment: NewProfileNote("GEN", "u", "added", "HRSSG")},
		}},
	}}
	u, want, ps := ProfileAddOnly(b, cloud, "8165748", "HRSSG")
	if u == nil {
		t.Fatal("want an add-only body")
	}
	got := compact(t, u)
	for _, s := range []string{
		`"personName":[{"givenName":"Ann","nameTitle":"Dr","nameType":"Primary","surname":"Lee"}]`,
		`"birthDate":"1980-01-02"`, `"gender":"Female"`,
		`{"telephone":{"phoneNumber":"222","phoneTechType":"MOBILE","phoneUseType":"MOBILE","primaryInd":false}}`,
		`"characterUDFs":[{"name":"UDFC05","value":"new"}]`,
		`"commentTitle":"u"`, `"hotelId":"HRSSG"`,
		`"profileIdList":[{"id":"8165748","type":"Profile"}]`,
	} {
		if !strings.Contains(got, s) {
			t.Errorf("body lacks %s\n%s", s, got)
		}
	}
	for _, s := range []string{"registeredProperty", "requestForHotel", "statusCode", "profileType", "addresses", `"111"`, "UDFC01", "new text", "nationality", `"N1"`} {
		if strings.Contains(got, s) {
			t.Errorf("body holds %s\n%s", s, got)
		}
	}
	for _, w := range []string{`nameTitle differs in OPERA Cloud ("Dr", V5 "Mrs")`, `nationality differs`, `UDF UDFC01 differs in OPERA Cloud ("UDF01 TEST", V5 "changed")`, `note GEN t differs`, `address HOME differs`} {
		found := false
		for _, p := range ps {
			found = found || (p.Severity == SeverityWarning && strings.Contains(p.Problem, w))
		}
		if !found {
			t.Errorf("no warning %q: %+v", w, ps)
		}
	}
	if want.Counts[KindTelephone] != 2 || want.Counts[KindComment] != 2 || want.Fields["udf:UDFC05"] != "new" || want.Fields["name:givenName"] != "Ann" || want.Fields["birthDate"] != "1980-01-02" {
		t.Errorf("want %+v", want)
	}

	// The read-back: stored as sent, then a UDF lost.
	after := cloudOf(t, `{
	 "customer":{"personName":[{"nameType":"Primary","surname":"Lee","givenName":"Ann","nameTitle":"Dr"}],"nationality":"SG","gender":"Female","birthDate":"1980-01-02"},
	 "addresses":{"addressInfo":[{"address":{"addressLine":["cloud street"],"type":"HOME"},"id":"A1"}]},
	 "telephones":{"telephoneInfo":[{"id":"T1","telephone":{"phoneNumber":"111","phoneTechType":"PHONE","phoneUseType":"HOME"}},{"id":"T2","telephone":{"phoneNumber":"222","phoneTechType":"MOBILE","phoneUseType":"MOBILE"}}]},
	 "userDefinedFields":{"characterUDFs":[{"name":"UDFC01","value":"UDF01 TEST"},{"name":"UDFC05","value":"new"}]},
	 "comments":{"commentInfo":[{"comment":{"commentTitle":"t","hotelId":"HRSSG","text":{"value":"old"},"type":"GEN"},"id":"N1"},{"comment":{"commentTitle":"u","hotelId":"HRSSG","text":{"value":"added"},"type":"GEN"},"id":"N2"}]}
	}`)
	if diff := CheckUpdate(want, after); len(diff) != 0 {
		t.Errorf("read-back %v", diff)
	}
	after.UDFs = map[string]string{"UDFC01": "UDF01 TEST"}
	if diff := CheckUpdate(want, after); len(diff) != 1 || !strings.Contains(diff[0], "udf:UDFC05 not stored as sent") {
		t.Errorf("a lost UDF must be reported: %v", diff)
	}

	// Gender: OPERA's "U" counts as empty, V5's "Unknown" is never sent or reported.
	for _, tt := range []struct{ cloud, v5, want string }{{"U", "Male", `"gender":"Male"`}, {"U", "Unknown", ""}, {"Female", "Unknown", ""}} {
		c := cloudOf(t, `{"customer":{"personName":[{"nameType":"Primary","surname":"Lee"}],"gender":"`+tt.cloud+`"}}`)
		g := &ProfileBody{ProfileDetails: &ProfileDetails{ProfileType: "Guest", Customer: &Customer{PersonName: []PersonName{{NameType: "Primary", Surname: "Lee"}}, Gender: tt.v5}}}
		u, _, ps := ProfileAddOnly(g, c, "1", "HRSSG")
		got := ""
		if u != nil {
			got = compact(t, u)
		}
		if (tt.want == "") != (u == nil) || !strings.Contains(got, tt.want) || len(ps) != 0 {
			t.Errorf("cloud %s, V5 %s: %s %+v", tt.cloud, tt.v5, got, ps)
		}
	}

	// Everything there: no body.
	if u, _, _ := ProfileAddOnly(&ProfileBody{ProfileDetails: &ProfileDetails{ProfileType: "Guest",
		Telephones: &Telephones{TelephoneInfo: []TelephoneInfo{{Telephone{PhoneNumber: "111", PhoneTechType: "PHONE", PhoneUseType: "HOME"}}}}}}, cloud, "8165748", "HRSSG"); u != nil {
		t.Errorf("nothing to add, got %s", compact(t, u))
	}
}

// TestPutAddOnlyBodyInSpec: the add-only body uses only keys of crm.json's profile definition.
func TestPutAddOnlyBodyInSpec(t *testing.T) {
	spec := loadSpec(t, "crm")
	cloud := cloudOf(t, `{"customer":{"personName":[{"nameType":"Primary","surname":"s"}]}}`)
	b := fullBody(false)
	b.ProfileDetails.Comments = &ProfileComments{CommentInfo: []ProfileCommentInfo{{Comment: NewProfileNote("GEN", "t", "new", "HRSSG")}}}
	u, _, _ := ProfileAddOnly(b, cloud, "900", "HRSSG")
	if u == nil {
		t.Fatal("want a body")
	}
	got := encode(t, u)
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
