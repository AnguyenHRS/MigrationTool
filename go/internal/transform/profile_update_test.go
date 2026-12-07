package transform

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// cloudOf builds a cloud profile the way getProfile answers: fullBody's records with ids,
// plus extras that V5 no longer has.
func cloudOf(t *testing.T, raw string) CloudProfile {
	t.Helper()
	c, err := ParseCloudProfile(json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

const cloudGuest = `{
 "addresses":{"addressInfo":[{"address":{"addressLine":["old street"],"cityName":"c","postalCode":"1","type":"HOME"},"id":"A1","type":"Address"},
                             {"address":{"addressLine":["x"],"type":"BUSINESS"},"id":"A2","type":"Address"}]},
 "telephones":{"telephoneInfo":[{"id":"T1","telephone":{"phoneNumber":"1","phoneTechType":"PHONE","phoneUseType":"HOME"},"type":"Telephone"}]},
 "uRLs":{"uRLInfo":[{"id":"U1","type":"URL","url":{"type":"WEB","value":"x"}}]},
 "customer":{"identifications":{"identificationInfo":[{"id":"I1","identification":{"idNumber":"XXXX1","idType":"PASSPORT"},"type":"Identification"}]},
             "personName":[{"nameType":"Primary","surname":"s","givenName":"g"}]},
 "profileMemberships":{"profileMembership":[{"membershipId":"1","membershipLevel":"GOLD","membershipType":"ONYXRWD"}]},
 "comments":{"commentInfo":[{"comment":{"commentTitle":"t","text":{"value":"v"},"type":"GEN"},"id":"N1","type":"Comment"}]}
}`

// TestProfileUpdateBody: every V5 sub-record carries the id of the cloud record it replaces,
// one with no counterpart is added without an id, a cloud extra is left with a warning and
// never sent id-only; keywords, preferences, commission and the create stamps are not sent.
func TestProfileUpdateBody(t *testing.T) {
	b := fullBody(false)
	removals, u, want, ps := ProfileUpdate(b, cloudOf(t, cloudGuest), "900", "HRSSG")
	if removals != nil {
		t.Errorf("no note changed, removals %+v", removals)
	}
	got := compact(t, u)
	for _, s := range []string{
		`"address":{"addressLine":["l1"]`, `"id":"A1","type":"Address"`, // HOME updated in place
		`"id":"T1"`, `"id":"U1"`, `"id":"I1"`,
		`"emailInfo":[{"email":{"emailAddress":"a@b.c","primaryInd":true,"type":"EMAIL"}}]`, // new: no id
		`"profileIdList":[{"id":"900","type":"Profile"}]`,
	} {
		if !strings.Contains(got, s) {
			t.Errorf("body lacks %s\n%s", s, got)
		}
	}
	for _, s := range []string{`"A2"`, "N1", "profileMemberships", "comments", "createDateTime", "creatorId", "commissionInfoList", "keywords"} {
		if strings.Contains(got, s) {
			t.Errorf("body holds %s\n%s", s, got)
		}
	}
	warned := func(sub string) bool {
		for _, p := range ps {
			if p.Severity == SeverityWarning && strings.Contains(p.Problem, sub) {
				return true
			}
		}
		return false
	}
	if !warned("address (type business, cloud id A2)") || HasErrors(ps) {
		t.Errorf("problems %+v", ps)
	}
	if want.Counts[KindAddress] != 2 || want.Counts[KindEmail] != 1 || want.Counts[KindTelephone] != 1 || want.Counts[KindComment] != 1 {
		t.Errorf("expected counts %v", want.Counts)
	}

	company := fullBody(true)
	_, cu, _, _ := ProfileUpdate(company, CloudProfile{}, "901", "HRSSG")
	cg := compact(t, cu)
	if !strings.HasPrefix(cg, `{"profileDetails":{`) || !strings.Contains(cg, `"companyName":"c"`) || strings.Contains(cg, "commissionInfoList") {
		t.Errorf("company body %s", cg)
	}
}

// TestProfileUpdateComments: same type + title and new text = removed (id only, own PUT) and
// added again; the same text is not sent; a new title is added; a cloud-only note stays.
func TestProfileUpdateComments(t *testing.T) {
	note := func(title, text string) ProfileCommentInfo {
		return ProfileCommentInfo{Comment: ProfileNote{CommentTitle: title, Text: CommentText{Value: text}, Type: "GEN"}}
	}
	cloud := cloudOf(t, `{"comments":{"commentInfo":[
		{"comment":{"commentTitle":"a","text":{"value":"same"},"type":"GEN"},"id":"N1","type":"Comment"},
		{"comment":{"commentTitle":"b","text":{"value":"old"},"type":"GEN"},"id":"N2","type":"Comment"},
		{"comment":{"commentTitle":"z","text":{"value":"cloud only"},"type":"GEN"},"id":"N3","type":"Comment"}]}}`)
	b := &ProfileBody{ProfileDetails: &ProfileDetails{ProfileType: "Guest", Comments: &ProfileComments{CommentInfo: []ProfileCommentInfo{
		note("a", "same"), note("b", "new"), note("c", "added"),
	}}}}
	removals, u, want, ps := ProfileUpdate(b, cloud, "900", "HRSSG")
	if removals == nil || compact(t, removals) != `{"profileDetails":{"comments":{"commentInfo":[{"id":"N2","type":"Comment"}]}},"profileIdList":[{"id":"900","type":"Profile"}]}` {
		t.Fatalf("removals %s", encode(t, removals))
	}
	got := compact(t, u.ProfileDetails.Comments)
	if strings.Contains(got, `"same"`) || !strings.Contains(got, `"new"`) || !strings.Contains(got, `"added"`) || strings.Contains(got, `"id"`) {
		t.Errorf("notes sent %s", got)
	}
	if want.Counts[KindComment] != 4 || len(want.Removed[KindComment]) != 1 || len(ps) != 1 || !strings.Contains(ps[0].Problem, "cloud id N3") {
		t.Errorf("want %+v, problems %+v", want, ps)
	}

	// The read-back: the removed note gone, the new ones there.
	after := cloudOf(t, `{"comments":{"commentInfo":[
		{"comment":{"commentTitle":"a","text":{"value":"same"},"type":"GEN"},"id":"N1"},
		{"comment":{"commentTitle":"z","text":{"value":"cloud only"},"type":"GEN"},"id":"N3"},
		{"comment":{"commentTitle":"b","text":{"value":"New"},"type":"GEN"},"id":"N4"},
		{"comment":{"commentTitle":"c","text":{"value":"added"},"type":"GEN"},"id":"N5"}]}}`)
	if diff := CheckUpdate(want, after); len(diff) != 0 {
		t.Errorf("read-back %v", diff)
	}
	if diff := RemovedGone(want, cloud); len(diff) != 1 {
		t.Errorf("N2 still there must be reported: %v", diff)
	}
}

// TestProfileUpdateNoteScope (phase 48): a local note pairs only with this hotel's notes and
// counts as there when a global note (posted before 48) has its text; a global note pairs only
// with global ones; another hotel's notes are never paired, removed or reported; the read-back
// needs the hotelId the note was sent with.
func TestProfileUpdateNoteScope(t *testing.T) {
	cloud := cloudOf(t, `{"comments":{"commentInfo":[
		{"comment":{"commentTitle":"a","text":{"value":"Quiet room"},"type":"GEN"},"id":"N1","type":"Comment"},
		{"comment":{"commentTitle":"b","hotelId":"OTHER","text":{"value":"theirs"},"type":"GEN"},"id":"N2","type":"Comment"},
		{"comment":{"commentTitle":"s","hotelId":"HRSSG","text":{"value":"stale"},"type":"GEN"},"id":"N3","type":"Comment"}]}}`)
	local := NewProfileNote("GEN", "a", "Quiet room", "HRSSG") // the same text as global N1
	global := NewProfileNote("GEN", "b", "ours", "")           // N2 is another hotel's: not paired
	b := &ProfileBody{ProfileDetails: &ProfileDetails{ProfileType: "Guest", Comments: &ProfileComments{CommentInfo: []ProfileCommentInfo{
		{Comment: local}, {Comment: global},
	}}}}
	removals, u, want, ps := ProfileUpdate(b, cloud, "900", "HRSSG")
	if removals != nil {
		t.Errorf("nothing to remove (N2 is another hotel's): %s", encode(t, removals))
	}
	got := compact(t, u.ProfileDetails.Comments)
	if !strings.Contains(got, `"ours"`) || strings.Contains(got, "Quiet room") || strings.Contains(got, `"hotelId"`) {
		t.Errorf("notes sent %s", got)
	}
	if len(ps) != 1 || !strings.Contains(ps[0].Problem, "cloud id N3") {
		t.Errorf("only this hotel's stale note is reported: %+v", ps)
	}
	stored := func(hotel string) CloudProfile {
		return cloudOf(t, `{"comments":{"commentInfo":[
			{"comment":{"commentTitle":"a","text":{"value":"Quiet room"},"type":"GEN"},"id":"N1"},
			{"comment":{"commentTitle":"b","hotelId":"OTHER","text":{"value":"theirs"},"type":"GEN"},"id":"N2"},
			{"comment":{"commentTitle":"s","hotelId":"HRSSG","text":{"value":"stale"},"type":"GEN"},"id":"N3"},
			{"comment":{"commentTitle":"b",`+hotel+`"text":{"value":"ours"},"type":"GEN"},"id":"N4"}]}}`)
	}
	if diff := CheckUpdate(want, stored("")); len(diff) != 0 {
		t.Errorf("read-back %v", diff)
	}
	if diff := CheckUpdate(want, stored(`"hotelId":"HRSSG",`)); len(diff) != 1 || !strings.Contains(diff[0], "not stored as sent") {
		t.Errorf("a global note stored as local must be reported: %v", diff)
	}
}

// TestProfileUpdateMemberships: an existing membership is never sent again (a changed level
// only warns), another number of the same type is not sent (CRM00052), a new type is added.
func TestProfileUpdateMemberships(t *testing.T) {
	cloud := cloudOf(t, `{"profileMemberships":{"profileMembership":[
		{"membershipId":"1","membershipLevel":"GOLD","membershipType":"ONYXRWD"},
		{"membershipId":"7","membershipType":"AIR"}]}}`)
	b := &ProfileBody{ProfileDetails: &ProfileDetails{ProfileType: "Guest", ProfileMemberships: &ProfileMemberships{ProfileMembership: []Membership{
		{MembershipID: "1", MembershipLevel: "SILVER", MembershipType: "ONYXRWD"},
		{MembershipID: "8", MembershipType: "AIR"},
		{MembershipID: "5", MembershipType: "NEW"},
	}}}}
	_, u, want, ps := ProfileUpdate(b, cloud, "900", "HRSSG")
	got := compact(t, u.ProfileDetails.ProfileMemberships)
	if got != `{"profileMembership":[{"centralSetup":false,"inactive":false,"membershipId":"5","membershipType":"NEW"}]}` {
		t.Errorf("memberships sent %s", got)
	}
	if want.Counts[KindMembership] != 3 || len(ps) != 2 || !strings.Contains(ps[0].Problem, "level or expiry") || !strings.Contains(ps[1].Problem, "CRM00052") {
		t.Errorf("want %v, problems %+v", want.Counts, ps)
	}
}

// TestProfileUpdateReadBack: a duplicate (one record more than expected) or a value not stored
// is reported.
func TestProfileUpdateReadBack(t *testing.T) {
	b := &ProfileBody{ProfileDetails: &ProfileDetails{ProfileType: "Guest",
		Telephones: &Telephones{TelephoneInfo: []TelephoneInfo{{Telephone{PhoneNumber: "2", PhoneTechType: "PHONE", PhoneUseType: "HOME"}}}}}}
	cloud := cloudOf(t, `{"telephones":{"telephoneInfo":[{"id":"T1","telephone":{"phoneNumber":"1","phoneTechType":"PHONE","phoneUseType":"HOME"}}]}}`)
	_, _, want, _ := ProfileUpdate(b, cloud, "900", "HRSSG")
	dup := cloudOf(t, `{"telephones":{"telephoneInfo":[{"id":"T1","telephone":{"phoneNumber":"1","phoneTechType":"PHONE","phoneUseType":"HOME"}},
		{"id":"T2","telephone":{"phoneNumber":"2","phoneTechType":"PHONE","phoneUseType":"HOME"}}]}}`)
	if diff := CheckUpdate(want, dup); len(diff) != 1 || !strings.Contains(diff[0], "2 phone records in the cloud, 1 expected") {
		t.Errorf("duplicate: %v", diff)
	}
	if diff := CheckUpdate(want, cloud); len(diff) != 1 || !strings.Contains(diff[0], "not stored as sent") {
		t.Errorf("old value: %v", diff)
	}
}

// TestPutProfileBodyInSpec: the update and removal bodies use only keys of crm.json's profile
// definition, in sorted order.
func TestPutProfileBodyInSpec(t *testing.T) {
	spec := loadSpec(t, "crm")
	note := &ProfileComments{CommentInfo: []ProfileCommentInfo{{Comment: ProfileNote{CommentTitle: "t", Text: CommentText{Value: "new"}, Type: "GEN"}}}}
	for _, company := range []bool{false, true} {
		b := fullBody(company)
		d := b.ProfileDetails
		if company {
			d = b.CompanyDetails
		}
		d.Comments = note
		removals, u, _, _ := ProfileUpdate(b, cloudOf(t, cloudGuest), "900", "HRSSG")
		bodies := []any{u}
		if removals != nil {
			bodies = append(bodies, removals)
		}
		for _, body := range bodies {
			got := encode(t, body)
			var v any
			if err := json.Unmarshal(got, &v); err != nil {
				t.Fatal(err)
			}
			if bad := spec.unknownKeys("profile", v, &schema{Ref: "#/definitions/profile"}); len(bad) > 0 {
				t.Errorf("company=%v: keys not in the spec: %v", company, bad)
			}
			if sorted := encode(t, v); string(sorted) != string(got) {
				t.Errorf("company=%v: struct field order is not sorted:\n%s", company, got)
			}
		}
	}
}

// compact is v as one-line JSON, for substring checks.
func compact(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestProfileUpdateIDType: getProfile answered an e-mail's id entry with an empty type and
// putProfile refused the id without one (UAT 2026-11-02); the record's own type is sent then.
func TestProfileUpdateIDType(t *testing.T) {
	cloud := cloudOf(t, `{"emails":{"emailInfo":[{"email":{"emailAddress":"old@x.y","type":"EMAIL"},"id":"12025173","type":""}]},
		"telephones":{"telephoneInfo":[{"id":"12025171","telephone":{"phoneNumber":"1","phoneTechType":"PHONE","phoneUseType":"MOBILE"},"type":"MOBILE"}]}}`)
	b := &ProfileBody{ProfileDetails: &ProfileDetails{ProfileType: "Guest",
		Emails:     &Emails{EmailInfo: []EmailInfo{{Email{EmailAddress: "new@x.y", PrimaryInd: true, Type: "EMAIL"}}}},
		Telephones: &Telephones{TelephoneInfo: []TelephoneInfo{{Telephone{PhoneNumber: "2", PhoneTechType: "PHONE", PhoneUseType: "MOBILE"}}}}}}
	_, u, _, _ := ProfileUpdate(b, cloud, "7833322", "HRSSG")
	got := compact(t, u)
	for _, want := range []string{`"id":"12025173","type":"EMAIL"`, `"id":"12025171","telephone":{"phoneNumber":"2","phoneTechType":"PHONE","phoneUseType":"MOBILE","primaryInd":false},"type":"MOBILE"`} {
		if !strings.Contains(got, want) {
			t.Errorf("body lacks %s\n%s", want, got)
		}
	}
}

// TestProfileUpdateIDDocuments: UAT 2026-11-02 (profile 7833322). The V5 passports came in
// another order than the cloud's; paired by type alone, the update swapped two numbers and
// OPERA dropped a passport. Paired by type and number, every document keeps its own cloud id
// and the missing one is added.
func TestProfileUpdateIDDocuments(t *testing.T) {
	doc := func(typ, no string) IdentificationInfo {
		return IdentificationInfo{Identification{IDNumber: no, IDType: typ}}
	}
	b := &ProfileBody{ProfileDetails: &ProfileDetails{ProfileType: "Guest", Customer: &Customer{
		PersonName: []PersonName{{NameType: "Primary", Surname: "s"}},
		Identifications: &Identifications{IdentificationInfo: []IdentificationInfo{
			doc("ID", "U00750999"), doc("ID", "A32R81846"), doc("PASSPORT", "12115613563"), doc("PASSPORT", "U00750999"), doc("PASSPORT", "J10754237"),
		}}}}}
	cloud := cloudOf(t, `{"customer":{"personName":[{"nameType":"Primary","surname":"s"}],"identifications":{"identificationInfo":[
		{"id":"84956","identification":{"idNumber":"U00750999","idNumberMasked":"XXXXXXX99","idType":"ID"},"type":"DocumentId"},
		{"id":"84957","identification":{"idNumber":"A32R81846","idType":"ID"},"type":"DocumentId"},
		{"id":"86315","identification":{"idNumber":"U00750999","idType":"PASSPORT"},"type":"DocumentId"},
		{"id":"85000","identification":{"idNumber":"J10754237","idType":"PASSPORT"},"type":"DocumentId"}]}}}`)
	_, u, want, ps := ProfileUpdate(b, cloud, "7833322", "HRSSG")
	var got []string
	for _, e := range u.ProfileDetails.Customer.Identifications.IdentificationInfo {
		got = append(got, e.ID+"="+e.Identification.IDNumber)
	}
	if strings.Join(got, " ") != "84956=U00750999 84957=A32R81846 =12115613563 86315=U00750999 85000=J10754237" {
		t.Errorf("documents %v", got)
	}
	if want.Counts[KindIdentification] != 5 || len(ps) != 0 {
		t.Errorf("want %v, problems %+v", want.Counts, ps)
	}
	// The state OPERA left after the swap is reported by the read-back.
	if diff := CheckUpdate(want, cloud); len(diff) != 2 {
		t.Errorf("read-back of the 4 documents: %v", diff)
	}
}

// TestProfileUpdateMaskedIDNumber: UAT PDXSIN 2026-11-23. getProfile answered idNumber masked
// ("XXXXXXX0H", the same as idNumberMasked); the update matched the document and stored it,
// but the read-back compared the masked number with V5's and failed every time.
func TestProfileUpdateMaskedIDNumber(t *testing.T) {
	doc := func(typ, no string) IdentificationInfo {
		return IdentificationInfo{Identification{IDNumber: no, IDType: typ}}
	}
	b := &ProfileBody{ProfileDetails: &ProfileDetails{ProfileType: "Guest", Customer: &Customer{
		PersonName:      []PersonName{{NameType: "Primary", Surname: "s"}},
		Identifications: &Identifications{IdentificationInfo: []IdentificationInfo{doc("PASSPORT", "B7QK41D2M"), doc("PASSPORT", "Z1234567")}},
	}}}
	cloud := cloudOf(t, `{"customer":{"personName":[{"nameType":"Primary","surname":"s"}],"identifications":{"identificationInfo":[
		{"id":"7","identification":{"idNumber":"XXXXXX67","idNumberMasked":"XXXXXX67","idType":"PASSPORT"},"type":"DocumentId"},
		{"id":"6","identification":{"idNumber":"XXXXXXX2M","idNumberMasked":"XXXXXXX2M","idType":"PASSPORT"},"type":"DocumentId"}]}}}`)
	_, u, want, ps := ProfileUpdate(b, cloud, "72778423", "HRSSG")
	var got []string
	for _, e := range u.ProfileDetails.Customer.Identifications.IdentificationInfo {
		got = append(got, e.ID+"="+e.Identification.IDNumber)
	}
	// Each V5 passport keeps the cloud id of its own masked number, whatever the cloud order.
	if strings.Join(got, " ") != "6=B7QK41D2M 7=Z1234567" || want.Counts[KindIdentification] != 2 || len(ps) != 0 {
		t.Errorf("documents %v, want %v, problems %+v", got, want.Counts, ps)
	}
	if diff := CheckUpdate(want, cloud); len(diff) != 0 {
		t.Errorf("masked read-back: %v", diff)
	}
	// Another number (other visible end or length) is still a difference.
	other := cloudOf(t, `{"customer":{"personName":[{"nameType":"Primary","surname":"s"}],"identifications":{"identificationInfo":[
		{"id":"6","identification":{"idNumber":"XXXXXXX9M","idType":"PASSPORT"},"type":"DocumentId"},
		{"id":"7","identification":{"idNumber":"XXXXX67","idType":"PASSPORT"},"type":"DocumentId"}]}}}`)
	if diff := CheckUpdate(want, other); len(diff) != 2 {
		t.Errorf("other numbers: %v", diff)
	}
	for _, c := range []struct {
		cloud, sent string
		same        bool
	}{
		{"b7qk41d2m", "b7qk41d2m", true}, {"xxxxxxx2m", "b7qk41d2m", true}, {"*******2m", "b7qk41d2m", true},
		{"xxxxxxxxx", "b7qk41d2m", true}, {"xxxxxxx2n", "b7qk41d2m", false}, {"xxxxxx2m", "b7qk41d2m", false},
		{"a7qk41d2m", "b7qk41d2m", false},
	} {
		if got := sameIDNumber(c.cloud, c.sent); got != c.same {
			t.Errorf("sameIDNumber(%q, %q) = %v", c.cloud, c.sent, got)
		}
	}
}

// TestProfileUpdateDuplicateAddress: UAT PDXSIN 2026-11-23, V5 profile 2610047. Two V5 HOME
// addresses held only the country; OPERA Cloud keeps one, so the update sends one and expects
// 2 records, not 3. A copy that is the primary passes the flag to the one kept.
func TestProfileUpdateDuplicateAddress(t *testing.T) {
	addr := func(typ string, primary bool, lines ...string) AddressInfo {
		return AddressInfo{Address{AddressLine: lines, Country: &Country{Code: "AD", Value: "AD"}, Language: "E", PrimaryInd: primary, Type: typ}}
	}
	b := &ProfileBody{ProfileDetails: &ProfileDetails{ProfileType: "Guest", Addresses: &Addresses{AddressInfo: []AddressInfo{
		addr("BUSINESS", false), addr("HOME", false), addr("HOME", true), addr("HOME", false, "1 street"),
	}}}}
	cloud := cloudOf(t, `{"addresses":{"addressInfo":[
		{"address":{"country":{"code":"AD","value":"Andorra"},"primaryInd":true,"type":"BUSINESS"},"id":"59419233","type":"BUSINESS"},
		{"address":{"country":{"code":"AD","value":"Andorra"},"type":"HOME"},"id":"59419235","type":"HOME"}]}}`)
	_, u, want, ps := ProfileUpdate(b, cloud, "72778423", "HRSSG")
	var got []string
	for _, e := range u.ProfileDetails.Addresses.AddressInfo {
		got = append(got, fmt.Sprintf("%s:%s:%v:%d", e.ID, e.Address.Type, e.Address.PrimaryInd, len(e.Address.AddressLine)))
	}
	if strings.Join(got, " ") != "59419233:BUSINESS:false:0 59419235:HOME:true:0 :HOME:false:1" || len(ps) != 0 {
		t.Errorf("addresses %v, problems %+v", got, ps)
	}
	if want.Counts[KindAddress] != 3 {
		t.Errorf("expected %d addresses, want 3", want.Counts[KindAddress])
	}
	// Without the street one, the read-back of the two cloud addresses passes.
	b.ProfileDetails.Addresses.AddressInfo = b.ProfileDetails.Addresses.AddressInfo[:3]
	_, _, want, _ = ProfileUpdate(b, cloud, "72778423", "HRSSG")
	if diff := CheckUpdate(want, cloud); len(diff) != 0 {
		t.Errorf("read-back: %v", diff)
	}
}

// TestProfileUpdateDuplicates (phase 59d, decisions.md 2026-12-07 (4)): a cloud phone, e-mail or
// note with the same type and value as the record paired with V5 is removed id-only, case and
// spacing ignored; of two unpaired copies the primary is kept; a record V5 no longer has that is
// not a duplicate stays with a warning; another hotel's note is never touched.
func TestProfileUpdateDuplicates(t *testing.T) {
	cloud := cloudOf(t, `{
 "telephones":{"telephoneInfo":[
   {"id":"T1","telephone":{"phoneNumber":"1","phoneTechType":"PHONE","phoneUseType":"HOME"},"type":"Telephone"},
   {"id":"T2","telephone":{"phoneNumber":" 1 ","phoneTechType":"PHONE","phoneUseType":"HOME"},"type":"Telephone"},
   {"id":"T3","telephone":{"phoneNumber":"9","phoneTechType":"PHONE","phoneUseType":"BUSINESS"},"type":"Telephone"},
   {"id":"T4","telephone":{"phoneNumber":"9","phoneTechType":"PHONE","phoneUseType":"BUSINESS","primaryInd":true},"type":"Telephone"}]},
 "emails":{"emailInfo":[
   {"id":"E1","email":{"emailAddress":"a@b.c","type":"EMAIL"},"type":"Email"},
   {"id":"E2","email":{"emailAddress":"A@B.C","type":"EMAIL"},"type":"Email"}]},
 "addresses":{"addressInfo":[{"address":{"addressLine":["x"],"type":"BUSINESS"},"id":"A9","type":"Address"}]},
 "comments":{"commentInfo":[
   {"comment":{"commentTitle":"t","text":{"value":"v"},"type":"GEN"},"id":"N1","type":"Comment"},
   {"comment":{"commentTitle":"t","text":{"value":"V"},"type":"GEN"},"id":"N2","type":"Comment"},
   {"comment":{"commentTitle":"t","hotelId":"OTHER","text":{"value":"v"},"type":"GEN"},"id":"N3","type":"Comment"}]}
}`)
	removals, _, want, ps := ProfileUpdate(fullBody(false), cloud, "900", "HRSSG")
	if removals == nil {
		t.Fatal("no removals")
	}
	got := compact(t, removals)
	for _, s := range []string{`{"id":"T2","type":"Telephone"}`, `{"id":"T3","type":"Telephone"}`, `{"id":"E2","type":"Email"}`, `{"id":"N2","type":"Comment"}`} {
		if !strings.Contains(got, s) {
			t.Errorf("removals lack %s\n%s", s, got)
		}
	}
	for _, s := range []string{`"T1"`, `"T4"`, `"E1"`, `"A9"`, `"N1"`, `"N3"`} {
		if strings.Contains(got, s) {
			t.Errorf("removals hold %s\n%s", s, got)
		}
	}
	if want.Counts[KindTelephone] != 2 || want.Counts[KindEmail] != 1 || len(want.Removed[KindTelephone]) != 2 {
		t.Errorf("want %+v", want)
	}
	var kept bool
	for _, p := range ps {
		kept = kept || strings.Contains(p.Problem, "cloud id A9") && strings.Contains(p.Problem, "left as it is")
	}
	if !kept || HasErrors(ps) {
		t.Errorf("problems %+v", ps)
	}
	// The read-back after the removal PUT: T3 still there is reported.
	after := cloudOf(t, `{"telephones":{"telephoneInfo":[{"id":"T3","telephone":{"phoneNumber":"9","phoneTechType":"PHONE","phoneUseType":"BUSINESS"}}]}}`)
	if diff := RemovedGone(want, after); len(diff) != 1 || !strings.Contains(diff[0], "T3") {
		t.Errorf("read-back %v", diff)
	}

}
