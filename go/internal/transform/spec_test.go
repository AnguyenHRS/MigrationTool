package transform

import (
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

func loadCRMSpec(t *testing.T) *swagger {
	t.Helper()
	data, err := os.ReadFile("../../../docs/ohip-specs/property/v1/crm.json")
	if err != nil {
		t.Skipf("CRM spec not available: %v", err)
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
	spec := loadCRMSpec(t)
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
		CreateDateTime:       "2020-01-01T00:00:00+07:00",
		CreatorID:            "u",
		Emails:               &Emails{EmailInfo: []EmailInfo{{Email{EmailAddress: "a@b.c", PrimaryInd: true, Type: "EMAIL"}}}},
		PreferenceCollection: &PreferenceCollection{PreferenceType: []PreferenceGroup{{Preference: []Preference{{PreferenceValue: "NS"}}, PreferenceType: "SMOKING"}}},
		ProfileMemberships: &ProfileMemberships{ProfileMembership: []Membership{{
			ExpireDate: "2030-01-01", MembershipID: "1", MembershipLevel: "SILVER", MembershipType: "ONYXRWD", NameOnCard: "n", SignupDate: "2020-01-01",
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
		d.Company = &Company{CompanyName: "c", CompanyName2: "c2", CompanyName3: "c3"}
		d.CommissionInfoList = []CommissionInfo{{CommissionCode: "C", CurrencyCode: "THB"}}
		d.RegisteredProperty = "AJM"
		return &ProfileBody{CompanyDetails: d}
	}
	d.Customer = &Customer{
		BirthDate: "1980-01-01", Gender: "Female", Language: "E", Nationality: "SG", VipStatus: "VIP1",
		Identifications: &Identifications{IdentificationInfo: []IdentificationInfo{{Identification{IDNumber: "1", IDType: "PASSPORT"}}}},
		PersonName:      []PersonName{{GivenName: "g", MiddleName: "m", NamePrefix: "Ms", NameTitle: "Ms", NameType: "Primary", Surname: "s"}},
	}
	d.MailingActions = &MailingActions{Active: true}
	d.MarkAsRecentlyAccessed = ptr(true)
	d.MarkForHistory = ptr(true)
	d.PrivacyInfo = &PrivacyInfo{AllowEmail: true}
	d.RequestForHotel = "AJM"
	return &ProfileBody{ProfileDetails: d}
}
