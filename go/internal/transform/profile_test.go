package transform

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/oxi"
)

func guest() *oxi.Profile {
	return &oxi.Profile{
		ProfileType:       "GUEST",
		IndividualName:    &oxi.IndividualName{NameSur: "Phua", NameFirst: "Yvonne"},
		PrimaryLanguageID: "E",
	}
}

func company(typ string) *oxi.Profile {
	// A person needs a language since phase 23i; accounts do not send this one.
	return &oxi.Profile{ProfileType: typ, IndividualName: &oxi.IndividualName{NameSur: "ACME"}, PrimaryLanguageID: "E"}
}

// findProblem returns the first problem on field, or nil.
func findProblem(ps []Problem, field string) *Problem {
	for i := range ps {
		if ps[i].Field == field {
			return &ps[i]
		}
	}
	return nil
}

func TestProfileTypes(t *testing.T) {
	opt := goldenOptions(t)
	for v5, want := range map[string]string{"GUEST": "Guest", "CORPORATE": "Company", "TRAVEL": "Agent", "GROUP": "Group",
		"CONTACT": "Contact", "WHOLESALER": "Source"} {
		p := company(v5)
		b, ps := Profile(p, opt)
		if HasErrors(ps) {
			t.Fatalf("%s: %+v", v5, ps)
		}
		d, op := b.ProfileDetails, "postProfile"
		person := v5 == "GUEST" || v5 == "CONTACT" // a person name, not an account name
		if !person {
			d, op = b.CompanyDetails, "postCompanyProfile"
		}
		if d == nil || d.ProfileType != want || b.Operation() != op || (d.Customer != nil) != person || (d.Company != nil) == person {
			t.Errorf("%s: got %+v op %s, want %s via %s", v5, d, b.Operation(), want, op)
		}
	}
	b, ps := Profile(company("SOURCE"), opt)
	if b != nil || findProblem(ps, "Profile/@profileType") == nil {
		t.Errorf("unknown type: body %v, problems %+v", b, ps)
	}
}

func TestGenderAndFlags(t *testing.T) {
	opt := goldenOptions(t)
	for v5, want := range map[string]string{"M": "Male", "F": "Female", "U": "Unknown", "UNKNOWN": "Unknown", "": "", "X": ""} {
		p := guest()
		p.Gender = v5
		b, ps := Profile(p, opt)
		if got := b.ProfileDetails.Customer.Gender; got != want {
			t.Errorf("gender %q: got %q, want %q", v5, got, want)
		}
		if (v5 == "X") != (findProblem(ps, "Profile/@gender") != nil) {
			t.Errorf("gender %q: problems %+v", v5, ps)
		}
	}
	p := guest()
	p.PrivacyOption = &oxi.PrivacyOption{AllowMail: "Y", AllowEMail: "YES", AllowPhone: "1", AllowSMS: "N", AllowHistory: "0", AllowThirdParty: "maybe"}
	b, ps := Profile(p, opt)
	d := b.ProfileDetails
	pi := *d.PrivacyInfo
	if !d.MailingActions.Active || !pi.AllowEmail || !pi.AllowPhone || pi.AllowSMS || *d.MarkForHistory || pi.InfoFromThirdParty {
		t.Errorf("flags: %+v %+v history %v", pi, d.MailingActions, *d.MarkForHistory)
	}
	if findProblem(ps, "PrivacyOption/mfAllowThirdParty") == nil {
		t.Errorf("odd flag value not reported: %+v", ps)
	}
	// No PrivacyOption: the top-level mfAllow* flags are used.
	p = guest()
	p.AllowMail, p.AllowEMail = "YES", "NO"
	b, _ = Profile(p, opt)
	if !b.ProfileDetails.MailingActions.Active || b.ProfileDetails.PrivacyInfo.AllowEmail {
		t.Errorf("top-level flags: %+v", b.ProfileDetails)
	}
}

// Known bug 3: a profile with missing sections is reported, not a crash.
func TestMissingSectionsDoNotPanic(t *testing.T) {
	opt := goldenOptions(t)
	for _, typ := range []string{"GUEST", "CORPORATE"} {
		b, ps := Profile(&oxi.Profile{ProfileType: typ}, opt)
		if b == nil || !HasErrors(ps) || findProblem(ps, "IndividualName/nameSur") == nil {
			t.Errorf("%s: body %v problems %+v", typ, b, ps)
		}
	}
}

func TestNames(t *testing.T) {
	opt := goldenOptions(t)
	opt.LastNameAllCapitals = true
	p := guest()
	p.IndividualName.NamePrefix = "Ms"
	p.IndividualName.Name2 = "x"
	b, ps := Profile(p, opt)
	n := b.ProfileDetails.Customer.PersonName[0]
	if n.Surname != "PHUA" || n.NameTitle != "Ms" || n.NamePrefix != "Ms" || n.NameType != "Primary" {
		t.Errorf("person name: %+v", n)
	}
	if pr := findProblem(ps, "IndividualName/name2"); pr == nil || pr.Severity != SeverityWarning {
		t.Errorf("guest name2 not reported: %+v", ps)
	}
}

// V5 NAME2/NAME3 are the account name overflow lines: companyName2/3, not alternateName.
func TestGuestNameLengths(t *testing.T) {
	opt := goldenOptions(t)
	long := strings.Repeat("ก", 41) // runes, not bytes, count
	tests := []struct {
		name     string
		set      func(n *oxi.IndividualName)
		field    string
		severity string
	}{
		{"surname", func(n *oxi.IndividualName) { n.NameSur = long }, "IndividualName/nameSur", SeverityError},
		{"given name", func(n *oxi.IndividualName) { n.NameFirst = long }, "IndividualName/nameFirst", SeverityError},
		{"middle name", func(n *oxi.IndividualName) { n.NameMiddle = long }, "IndividualName/nameMiddle", SeverityError},
		{"prefix", func(n *oxi.IndividualName) { n.NamePrefix = long }, "IndividualName/namePrefix", SeverityWarning},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := guest()
			tt.set(p.IndividualName)
			_, ps := Profile(p, opt)
			if pr := findProblem(ps, tt.field); pr == nil || pr.Severity != tt.severity || pr.Code != "" {
				t.Errorf("want a %s on %s without the name: %+v", tt.severity, tt.field, ps)
			}
		})
	}
	p := guest()
	p.IndividualName.NameFirst = strings.Repeat("a", 40)
	if _, ps := Profile(p, opt); HasErrors(ps) {
		t.Errorf("40 characters must pass: %+v", ps)
	}
}

func TestCompanyNameLines(t *testing.T) {
	opt := goldenOptions(t)
	max := strings.Repeat("x", companyNameMax)
	tests := []struct {
		name              string
		in                oxi.IndividualName
		want              Company
		problemField      string
		problemIsBlocking bool
	}{
		{"three lines", oxi.IndividualName{NameSur: "Shama Property Management Shan", Name2: "Company Limited", Name3: "Shanghai"},
			Company{CompanyName: "Shama Property Management Shan", CompanyName2: "Company Limited", CompanyName3: "Shanghai"}, "", false},
		{"40 characters fit", oxi.IndividualName{NameSur: max, Name2: max, Name3: max},
			Company{CompanyName: max, CompanyName2: max, CompanyName3: max}, "", false},
		{"long name2", oxi.IndividualName{NameSur: "A", Name2: max + "y"}, Company{CompanyName: "A"}, "IndividualName/name2", false},
		{"long name3", oxi.IndividualName{NameSur: "A", Name3: max + "y"}, Company{CompanyName: "A"}, "IndividualName/name3", false},
		{"long name", oxi.IndividualName{NameSur: max + "y"}, Company{}, "IndividualName/nameSur", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := company("TRAVEL")
			c.IndividualName = &tt.in
			b, ps := Profile(c, opt)
			if *b.CompanyDetails.Company != tt.want {
				t.Errorf("company = %+v, want %+v", *b.CompanyDetails.Company, tt.want)
			}
			if tt.problemField == "" {
				if len(ps) > 0 {
					t.Errorf("unexpected problems %+v", ps)
				}
				return
			}
			if pr := findProblem(ps, tt.problemField); pr == nil || (pr.Severity == SeverityError) != tt.problemIsBlocking {
				t.Errorf("problem on %s: %+v", tt.problemField, ps)
			}
		})
	}
}

// Known bug 1: unmapped codes are problems and never sent as "".
func TestUnmappedCodesAreReported(t *testing.T) {
	opt := goldenOptions(t)
	p := guest()
	p.PrimaryLanguageID = "XX"
	p.VipStatus = "NOPE"
	b, ps := Profile(p, opt)
	c := b.ProfileDetails.Customer
	if c.Language != "" || c.VipStatus != "" {
		t.Errorf("unmapped codes sent: %+v", c)
	}
	for _, f := range []string{"primaryLanguageID", "mfVipStatus"} {
		if pr := findProblem(ps, f); pr == nil || pr.Severity != SeverityError {
			t.Errorf("%s not reported as error: %+v", f, ps)
		}
	}

	// The original posted commissionCode "" for V5 "18%" (ComissionCodesMapping is empty).
	// Now it is left out with a warning, so the agent profile is still created.
	ta := company("TRAVEL")
	ta.CommissionPlanCode, ta.CommissionCurrencyCode = "18%", "THB"
	b, ps = Profile(ta, opt)
	if len(b.CompanyDetails.CommissionInfoList) != 0 {
		t.Errorf("unmapped commission sent: %+v", b.CompanyDetails.CommissionInfoList)
	}
	pr := findProblem(ps, "commissionPlanCode")
	if pr == nil || pr.Code != "18%" || pr.Severity != SeverityWarning || !strings.Contains(pr.Problem, mapping.ErrUnmapped.Error()) || HasErrors(ps) {
		t.Errorf("commission problem: %+v", ps)
	}
}

// A commission code that is mapped is still sent.
func TestMappedCommissionIsSent(t *testing.T) {
	opt := goldenOptions(t)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "ComissionCodesMapping.json"), []byte(`{"defaultValue": "DEFAULT", "migrateAsIs": false, "collection": {"TA18": ["18%"]}}`), 0o644)
	set, err := mapping.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	opt.Resolver.Mapping = set
	ta := company("TRAVEL")
	ta.CommissionPlanCode, ta.CommissionCurrencyCode = "18%", "THB"
	b, _ := Profile(ta, opt)
	if c := b.CompanyDetails.CommissionInfoList; len(c) != 1 || c[0].CommissionCode != "TA18" || c[0].CurrencyCode != "THB" {
		t.Errorf("commission = %+v", c)
	}
}

func TestRestriction(t *testing.T) {
	opt := goldenOptions(t)
	c := company("CORPORATE")
	c.Blacklist = "BL_HOT" // same code exists in the cloud
	b, _ := Profile(c, opt)
	if r := b.CompanyDetails.ProfileRestrictions; r == nil || r.Reason != "BL_HOT" || !r.Restricted {
		t.Errorf("mapped restriction: %+v", r)
	}
	c.Blacklist = "R" // sample 11214: unmapped, so left out with a warning (user decision)
	b, ps := Profile(c, opt)
	pr := findProblem(ps, "mfBlacklist")
	if b.CompanyDetails.ProfileRestrictions != nil || pr == nil || pr.Severity != SeverityWarning {
		t.Errorf("unmapped restriction: %+v %+v", b.CompanyDetails.ProfileRestrictions, ps)
	}
}

// Known bug 6: a membership without level is an error, and memberships are in the create body.
func TestMemberships(t *testing.T) {
	opt := goldenOptions(t)
	p := guest()
	p.Memberships = []oxi.Membership{
		{ProgramCode: "ONYXREWARDS", AccountID: "1", LevelCode: "SILVER", StartDate: "2017-10-14", ExpireDate: "2030-01-01"},
		{ProgramCode: "ONYXREWARDS", AccountID: "2"},
		{ProgramCode: "NOPE", AccountID: "3", LevelCode: "SILVER"},
		{ProgramCode: "NOPE", AccountID: "4", LevelCode: "NOLEVEL"}, // both unmapped: both reported at once
	}
	b, ps := Profile(p, opt)
	ms := b.ProfileDetails.ProfileMemberships.ProfileMembership
	if len(ms) != 2 || ms[0].MembershipType != "ONYXRWD" || ms[0].MembershipLevel != "SILVER" || ms[0].SignupDate != "2017-10-14" || ms[0].ExpireDate != "2030-01-01" {
		t.Errorf("memberships: %+v", ms)
	}
	if findProblem(ps, "Memberships/Membership[2]/levelCode") == nil || findProblem(ps, "Memberships/Membership[3]/programCode") == nil ||
		findProblem(ps, "Memberships/Membership[4]/programCode") == nil || findProblem(ps, "Memberships/Membership[4]/levelCode") == nil {
		t.Errorf("membership problems: %+v", ps)
	}
}

// TestMembershipInactive (phase 17h): a V5 membership with an mfInactiveDate on or before the
// business date (or any, offline) is posted inactive; one dated later stays active.
func TestMembershipInactive(t *testing.T) {
	p := guest()
	m := func(id, inactive string) oxi.Membership {
		return oxi.Membership{ProgramCode: "ONYXREWARDS", AccountID: id, LevelCode: "SILVER", InactiveDate: inactive}
	}
	p.Memberships = []oxi.Membership{m("1", "2023-04-27T19:56:59.000"), m("2", "2025-11-20T00:00:00.000"), m("3", "2026-01-01T00:00:00.000"), m("4", "")}
	for _, tc := range []struct {
		business string
		want     []bool
	}{
		{"2025-11-20", []bool{true, true, false, false}},
		{"", []bool{true, true, true, false}},
	} {
		opt := goldenOptions(t)
		opt.BusinessDate = tc.business
		b, _ := Profile(p, opt)
		var got []bool
		for _, x := range b.ProfileDetails.ProfileMemberships.ProfileMembership {
			got = append(got, x.Inactive)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("business date %q: inactive %v, want %v", tc.business, got, tc.want)
		}
	}
}

// TestMembershipExpiry: with a business date, an expiry more than a year after it (V5 writes
// 9999-12-31 for "never") is an error (CRM01371); within a year it is sent; offline (no business
// date) it is not checked.
func TestMembershipExpiry(t *testing.T) {
	tests := []struct {
		name, business, expire string
		wantErr                bool
	}{
		{"never expires", "2025-11-20", "9999-12-31", true},
		{"a year and a day", "2025-11-20", "2026-11-21", true},
		{"exactly a year", "2025-11-20", "2026-11-20", false},
		{"within a year", "2025-11-20", "2026-03-01", false},
		{"offline", "", "9999-12-31", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opt := goldenOptions(t)
			opt.BusinessDate = tc.business
			p := guest()
			p.Memberships = []oxi.Membership{{ProgramCode: "ONYXREWARDS", AccountID: "1", LevelCode: "SILVER", ExpireDate: tc.expire}}
			_, ps := Profile(p, opt)
			pr := findProblem(ps, "Memberships/Membership[1]/expireDate")
			if (pr != nil && pr.Severity == SeverityError) != tc.wantErr || HasErrors(ps) != tc.wantErr {
				t.Errorf("problems %+v", ps)
			}
		})
	}
}

// TestMembershipLevelOfType: with levels per membership type in the catalogue, a level the
// type does not have is an error naming the type's levels (CRM00076); one it has is sent.
func TestMembershipLevelOfType(t *testing.T) {
	tests := []struct {
		name, levels string
		wantErr      bool
	}{
		{"level of another type", `{"code": "GOLD", "description": "", "group": "ONYXRWD"}, {"code": "SILVER", "description": "", "group": "HRSRWD"}`, true},
		{"level of its type", `{"code": "SILVER", "description": "", "group": "ONYXRWD"}`, false},
		{"type without levels", `{"code": "SILVER", "description": "", "group": "HRSRWD"}`, true},
		{"no types in the catalogue", `{"code": "SILVER", "description": ""}`, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opt := catalogueOptions(t, "membershipLevels", `{"items": [`+tc.levels+`], "list": "membershipLevels", "source": "cloud"}`)
			p := guest()
			p.Memberships = []oxi.Membership{{ProgramCode: "ONYXREWARDS", AccountID: "1", LevelCode: "SILVER"}}
			_, ps := Profile(p, opt)
			pr := findProblem(ps, "Memberships/Membership[1]/levelCode")
			if (pr != nil) != tc.wantErr || HasErrors(ps) != tc.wantErr {
				t.Fatalf("problems %+v", ps)
			}
			if pr != nil && !strings.Contains(pr.Problem, "membership type ONYXRWD") {
				t.Errorf("problem %q", pr.Problem)
			}
		})
	}
}

// catalogueOptions: the reference catalogue with one list replaced by a snapshot file's content.
func catalogueOptions(t *testing.T, list, content string) ProfileOptions {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(testdataDir, "catalogue")
	files, err := filepath.Glob(filepath.Join(src, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(f)), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, list+".json"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cat, err := catalogue.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	opt := goldenOptions(t)
	opt.Resolver.Catalogue = cat
	return opt
}

// preferenceOptions: the reference catalogue with a cloud-style preference list, where NS
// is in SMOKING only and EXB in both ROOM FEATURES and SPECIALS.
func preferenceOptions(t *testing.T) ProfileOptions {
	t.Helper()
	return catalogueOptions(t, "preferences", `{"items": [
	  {"code": "EXB", "description": "", "group": "ROOM FEATURES"},
	  {"code": "EXB", "description": "", "group": "SPECIALS"},
	  {"code": "NS", "description": "", "group": "SMOKING"}
	], "list": "preferences", "source": "cloud"}`)
}

// TestPreferenceComments (phase 17q): a V5 requestComments goes as the preference description;
// the repeat in ResortSpecialRequests fills it when only the repeat has one.
func TestPreferenceComments(t *testing.T) {
	opt := preferenceOptions(t)
	p := guest()
	p.SpecialRequests = []oxi.ProfileRequest{{Type: "PRS", RequestCode: "NS", Comments: "Non smoking floor"}, {Type: "SPE", RequestCode: "EXB"}}
	p.ResortSpecialRequests = []oxi.ProfileRequest{{Type: "PRS", RequestCode: "NS", Comments: "other"}, {Type: "SPE", RequestCode: "EXB", Comments: "Extra bed"}}
	b, _ := Profile(p, opt)
	got := string(encode(t, b.Preferences))
	want := string(encode(t, []PreferenceGroup{
		{PreferenceType: "SMOKING", Preference: []Preference{{Description: "Non smoking floor", PreferenceValue: "NS"}}},
		{PreferenceType: "SPECIALS", Preference: []Preference{{Description: "Extra bed", PreferenceValue: "EXB"}}},
	}))
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// TestPostalCodeExtension (phase 17q): the extension is appended as <code>-<ext>; without a
// code, or past 15 characters, the code alone is sent with a warning.
func TestPostalCodeExtension(t *testing.T) {
	opt := goldenOptions(t)
	for _, tc := range []struct{ code, ext, want string }{
		{"10115", "5867", "10115-5867"},
		{"10115", "", "10115"},
		{"", "5867", ""},
		{"1234567890", "123456", "1234567890"},
	} {
		p := guest()
		p.PostalAddresses = []oxi.PostalAddress{{AddressType: "HOME", City: "Berlin", PostalCode: tc.code, PostalCodeExt: tc.ext, CountryCode: "DE", AddressLanguage: "E"}}
		b, ps := Profile(p, opt)
		got := b.ProfileDetails.Addresses.AddressInfo[0].Address.PostalCode
		warned := findProblem(ps, "PostalAddresses/PostalAddress[1]/postalCodeExt") != nil
		if got != tc.want || warned != (tc.ext != "" && tc.want != tc.code+"-"+tc.ext) {
			t.Errorf("%q+%q: got %q (warned %v), want %q", tc.code, tc.ext, got, warned, tc.want)
		}
	}
}

// TestDepartmentAndNotMigrated (phase 17q): a contact's department goes to companyInfo; the
// contact name, certifications and an account's default payment method are reported, not sent.
// Profile routing is migrated since phase 31a (TestProfileRouting).
func TestDepartmentAndNotMigrated(t *testing.T) {
	opt := goldenOptions(t)
	p := company("CONTACT")
	p.Department = "Hotelwesen/Hotelier"
	b, ps := Profile(p, opt)
	if ci := b.ProfileDetails.Customer.CompanyInfo; ci == nil || ci.Department != "Hotelwesen/Hotelier" || HasErrors(ps) {
		t.Errorf("contact department: %+v %+v", ci, ps)
	}
	a := company("TRAVEL")
	a.Department, a.ContactFirst, a.ContactLast = "Sales", "Ann", "Roberts"
	a.Certifications = []oxi.Certification{{Type: "OTHER", ID: "814160240"}}
	a.ResortData = []oxi.ResortDatum{{Resort: "KIBKK1", PaymentMethod: "CL"}}
	b, ps = Profile(a, opt)
	if body := string(encode(t, b)); strings.Contains(body, "Roberts") || strings.Contains(body, "814160240") || strings.Contains(body, "Sales") {
		t.Errorf("left-out data in the body: %s", body)
	}
	for _, f := range []string{"mfContactFirst", "department", "ProfileCertifications/ProfileCertification",
		"ResortData/ResortDatum[1]/paymentMethod"} {
		if pr := findProblem(ps, f); pr == nil || pr.Severity != SeverityWarning {
			t.Errorf("want a warning on %s: %+v", f, ps)
		}
	}
}

// TestProfileRouting (phase 31a): V5 routing codes of the profile's resort become cloud billing
// codes through RoutingCodesMapping, each once; an inactive row is sent with a warning (user,
// 2026-11-21); a row of another resort is left out with a warning; an unmapped code is an error.
func TestProfileRouting(t *testing.T) {
	opt := goldenOptions(t)
	for _, tc := range []struct {
		name   string
		rows   []oxi.ProfRouting
		want   []string
		errors bool
		warn   string
	}{
		{"mapped", []oxi.ProfRouting{{RoutingCode: "RB", Resort: "AJM"}, {RoutingCode: "RO"}}, []string{"RB", "RO"}, false, ""},
		{"once", []oxi.ProfRouting{{RoutingCode: "RB", Resort: "AJM"}, {RoutingCode: "RB", Resort: "AJM"}}, []string{"RB"}, false, ""},
		{"inactive", []oxi.ProfRouting{{RoutingCode: "RO", Resort: "AJM", InactiveDate: "2023-09-19T00:00:00.000"}}, []string{"RO"}, false, "inactive in V5 since 2023-09-19: sent active"},
		{"other resort", []oxi.ProfRouting{{RoutingCode: "RB", Resort: "KIBKK1"}, {RoutingCode: "RO", Resort: "AJM"}}, []string{"RO"}, false, "of V5 resort KIBKK1 not sent"},
		{"unmapped", []oxi.ProfRouting{{RoutingCode: "BB", Resort: "AJM"}}, nil, true, ""},
	} {
		p := company("TRAVEL")
		p.Resort = "AJM"
		p.ProfRouting = tc.rows
		b, ps := Profile(p, opt)
		if HasErrors(ps) != tc.errors {
			t.Errorf("%s: errors %v: %+v", tc.name, HasErrors(ps), ps)
		}
		if !slices.Equal(b.Routing, tc.want) {
			t.Errorf("%s: routing %v, want %v", tc.name, b.Routing, tc.want)
		}
		if tc.warn != "" && !slices.ContainsFunc(ps, func(pr Problem) bool {
			return pr.Severity == SeverityWarning && strings.Contains(pr.Problem, tc.warn)
		}) {
			t.Errorf("%s: no warning %q: %+v", tc.name, tc.warn, ps)
		}
		if strings.Contains(string(encode(t, b)), "billingCode") {
			t.Errorf("%s: routing in the create body", tc.name)
		}
	}
}

// Known bugs 5 and 7: the group comes from the V5 type and must hold the code; no empty list.
func TestPreferences(t *testing.T) {
	opt := preferenceOptions(t)
	p := guest()
	p.SpecialRequests = []oxi.ProfileRequest{
		{Type: "PRS", RequestCode: "NS"},  // SMOKING/NS: fine
		{Type: "SPE", RequestCode: "EXB"}, // EXB is in two groups; SPE picks SPECIALS
		{Type: "SPE", RequestCode: "NS"},  // NS is not in SPECIALS: error, not guessed
		{RequestCode: "EXB"},              // no type: no group
	}
	p.ResortSpecialRequests = []oxi.ProfileRequest{{Type: "PRS", RequestCode: "NS"}} // duplicate
	b, ps := Profile(p, opt)
	got := b.Preferences
	want := []PreferenceGroup{
		{PreferenceType: "SMOKING", Preference: []Preference{{PreferenceValue: "NS"}}},
		{PreferenceType: "SPECIALS", Preference: []Preference{{PreferenceValue: "EXB"}}},
	}
	if string(encode(t, got)) != string(encode(t, want)) {
		t.Errorf("preferences: %s", encode(t, got))
	}
	if pr := findProblem(ps, "SpecialRequests/SpecialRequest[2]/requestCode"); pr == nil || pr.Severity != SeverityWarning || pr.Code != "EXB" {
		t.Errorf("a code in several cloud groups must be a warning (phase 7a): %+v", ps)
	}
	if pr := findProblem(ps, "SpecialRequests/SpecialRequest[1]/requestCode"); pr != nil {
		t.Errorf("a code in one group is fine: %+v", pr)
	}
	if findProblem(ps, "SpecialRequests/SpecialRequest[3]/requestCode") == nil || findProblem(ps, "SpecialRequests/SpecialRequest[4]/@mfSpecialRequestType") == nil {
		t.Errorf("preference problems: %+v", ps)
	}

	if b, _ := Profile(guest(), opt); b.Preferences != nil {
		t.Error("empty preference collection sent")
	}
}

// withPairs adds a HotelPreferencesPairMapping file with this collection to the options' set.
func withPairs(t *testing.T, opt ProfileOptions, collection string) ProfileOptions {
	t.Helper()
	return withFile(t, opt, mapping.PreferencePairFile, "", collection)
}

// withFile replaces (or adds) one mapping file of the options' set.
func withFile(t *testing.T, opt ProfileOptions, name, defaultValue, collection string) ProfileOptions {
	t.Helper()
	dir := t.TempDir()
	body := `{"defaultValue": "` + defaultValue + `", "migrateAsIs": false, "collection": ` + collection + `}`
	if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := mapping.Load(dir)
	if err != nil || len(loaded.Problems) > 0 {
		t.Fatal(err, loaded.Problems)
	}
	set := &mapping.Set{Files: map[string]*mapping.File{}}
	for k, v := range opt.Resolver.Mapping.Files {
		set.Files[k] = v
	}
	set.Files[name] = loaded.Files[name]
	opt.Resolver.Mapping = set
	return opt
}

// TestProfileKeywords (phase 17e): keywords are not in the create body but listed for the
// putProfile after it; the type goes through KeywordTypesMapping; an unmapped type leaves that
// keyword out with a warning and the profile is still posted; empties and repeats are dropped.
func TestProfileKeywords(t *testing.T) {
	p := guest()
	opt := withFile(t, goldenOptions(t), "KeywordTypesMapping", "DEFAULT", `{"V5MIG": ["KEY"], "MASTER_ACCOUNT": ["MASTER_ACCOUNT"]}`)
	plain, _ := Profile(p, opt)
	p.Keywords = []oxi.Keyword{
		{Type: "KEY", Value: "BOO", Action: "UPDATE"},
		{Type: "MASTER_ACCOUNT", Value: "VCHR", Action: "UPDATE", AllowUserUpdate: "0"},
		{Type: "KEY", Value: "BOO"}, // repeat
		{Type: "KEY", Value: " "},   // empty
		{Type: "OTHER", Value: "X"}, // unmapped
	}
	b, ps := Profile(p, opt)
	if string(encode(t, b)) != string(encode(t, plain)) {
		t.Errorf("keywords must not be in the create body:\n%s", encode(t, b))
	}
	want := []ProfileKeyword{{Type: "V5MIG", Value: "BOO"}, {Type: "MASTER_ACCOUNT", Value: "VCHR"}}
	if !reflect.DeepEqual(b.Keywords, want) {
		t.Errorf("keywords = %+v, want %+v", b.Keywords, want)
	}
	if HasErrors(ps) {
		t.Errorf("an unmapped keyword type must not block the profile: %+v", ps)
	}
	if pr := findProblem(ps, "Keywords/Keyword[5]/@type"); len(ps) != 1 || pr == nil || pr.Severity != SeverityWarning || pr.Code != "OTHER" {
		t.Errorf("want one warning for OTHER: %+v", ps)
	}
	got := string(encode(t, NewKeywordsBody("7832567", want)))
	if !strings.Contains(got, `"newKeyword": "VCHR"`) || strings.Contains(got, `"keyword": "`) || !strings.Contains(got, `"statusCode": "ACTIVE"`) || !strings.Contains(got, `"id": "7832567"`) {
		t.Errorf("putProfile body not in the hotel's shape:\n%s", got)
	}
}

// TestProfileComments (phase 17f, scope phase 48): a Comment is a global note (no hotelId), a
// ResortComment of the profile's own V5 resort a local one with the run's OPERA Cloud hotel
// (never the V5 code); a note in both is sent once, local, at its Comment's place; a
// ResortComment of another V5 resort is left out with a warning. Every note carries the flags
// of the user's request. The type goes through CommentTypeProfileMapping (PROPERTY -> ALL);
// empty texts are dropped; an unmapped type is an error.
func TestProfileComments(t *testing.T) {
	p := guest()
	p.Resort = "AJM" // the V5 resort of the export
	opt := goldenOptions(t)
	opt.HotelID = "HRSSG" // the hotel folder's OPERA Cloud hotel
	note := oxi.ProfileComment{OriginatorCode: "*ORS*", GuestViewable: "1", LastUpdated: "2023-05-25T21:02:13.000", Text: "Prefers quiet room", Type: "PROPERTY", Title: "Contact"}
	gen := oxi.ProfileComment{Text: "IATA 123", Type: "GEN", Title: "IATA"}
	p.Comments = []oxi.ProfileComment{note, gen, {Text: " ", Type: "GEN"}}
	p.ResortComments = []oxi.ResortComment{
		{Resort: "AJM", Comment: note},
		{Resort: "AJM", Comment: oxi.ProfileComment{Text: "Only per resort", Type: "RES"}},
		{Resort: "OGP", Comment: oxi.ProfileComment{Text: "Other hotel", Type: "RES"}},
	}
	b, ps := Profile(p, opt)
	if len(ps) != 1 || ps[0].Severity != SeverityWarning || !strings.Contains(ps[0].Problem, "V5 resort OGP not sent") {
		t.Fatalf("want one warning for the OGP note: %+v", ps)
	}
	got := b.ProfileDetails.Comments
	if got == nil || len(got.CommentInfo) != 3 {
		t.Fatalf("want 3 notes (the repeat sent once, the OGP one left out): %+v", got)
	}
	first := got.CommentInfo[0].Comment
	if first.Type != "ALL" || first.Text.Value != "Prefers quiet room" || first.CommentTitle != "Contact" || first.CreatorID != "*ORS*" ||
		!strings.HasPrefix(first.CreateDateTime, "2023-05-25T21:02:13") || first.HotelID != "HRSSG" {
		t.Errorf("first note (in both lists: local) %+v", first)
	}
	if n := got.CommentInfo[1].Comment; n.Type != "GEN" || n.HotelID != "" {
		t.Errorf("a Comment only = global, no hotelId: %+v", n)
	}
	if n := got.CommentInfo[2].Comment; n.Type != "RES" || n.Text.Value != "Only per resort" || n.HotelID != "HRSSG" {
		t.Errorf("a resort note = local: %+v", n)
	}
	for _, ci := range got.CommentInfo {
		n := ci.Comment
		if n.Internal == nil || !*n.Internal || n.Confidential == nil || *n.Confidential || n.OverrideInternal == nil || *n.OverrideInternal || n.Text.Language != "en" {
			t.Errorf("note not in the shape of the user's request: %+v", n)
		}
	}
	raw := encode(t, b)
	if strings.Contains(string(raw), `"AJM"`) {
		t.Errorf("the V5 resort code went into the body:\n%s", raw)
	}

	// A profile without mfResort takes every ResortComment as its own.
	p.Resort = ""
	b, ps = Profile(p, opt)
	if len(ps) != 0 || len(b.ProfileDetails.Comments.CommentInfo) != 4 {
		t.Errorf("no mfResort: want 4 notes, no warning: %+v %+v", ps, b.ProfileDetails.Comments)
	}

	p.Comments = []oxi.ProfileComment{{Text: "x", Type: "NOSUCH"}}
	p.ResortComments = nil
	_, ps = Profile(p, goldenOptions(t))
	if pr := findProblem(ps, "Comments/Comment[1]/commentType"); pr == nil || pr.Severity != SeverityError {
		t.Errorf("an unmapped note type must be an error: %+v", ps)
	}
}

// TestProfileDetailFields (phase 17h): profession, birthplace (from the primary document when
// the profile has none), business title and name suffix reported not sent, the national name as an
// Alternate personName, place of issue, market-research opt-in, an inactive membership; on an
// account: business title, alternate name and language, and a warning for guests' documents.
func TestProfileDetailFields(t *testing.T) {
	p := guest()
	p.CorporatePosition, p.Occupation = "Director", "Engineer"
	p.IndividualName.NameSuffix = "2"
	p.NationalName = &oxi.NationalName{NameLast: "Nakamura", NameFirst: "Ken", NameTitle: "Mr", Greeting: "Dear Ken"}
	p.Documents = []oxi.Document{{DocNumber: "XX1234", DocumentCode: "PASSPORT", PlaceOfIssue: "Tokyo", PlaceOfBirth: "Osaka", PrimaryYN: "Y"}}
	p.PrivacyOption = &oxi.PrivacyOption{AllowMarketResearch: "0"}
	opt := goldenOptions(t)
	opt.BusinessDate = "2025-11-20"
	b, ps := Profile(p, opt)
	if HasErrors(ps) {
		t.Fatalf("problems: %+v", ps)
	}
	c := b.ProfileDetails.Customer
	if c.Profession != "Engineer" || c.BirthPlace != "Osaka" {
		t.Errorf("customer %+v", c)
	}
	for _, field := range []string{"IndividualName/nameSuffix", "corporatePosition"} {
		if pr := findProblem(ps, field); pr == nil || pr.Severity != SeverityWarning {
			t.Errorf("want a not-migrated warning on %s: %+v", field, ps)
		}
	}
	if len(c.PersonName) != 2 || c.PersonName[1] != (PersonName{EnvelopeGreeting: "Dear Ken", GivenName: "Ken", NameTitle: "Mr", NameType: "Alternate", Surname: "Nakamura"}) {
		t.Errorf("alternate name %+v", c.PersonName)
	}
	if c.Identifications == nil || c.Identifications.IdentificationInfo[0].Identification.IssuedPlace != "Tokyo" {
		t.Errorf("identification %+v", c.Identifications)
	}
	if pi := b.ProfileDetails.PrivacyInfo; pi.OptInMarketResearch == nil || *pi.OptInMarketResearch {
		t.Errorf("market research must be sent as false: %+v", pi)
	}
	p.PlaceOfBirth = "Kyoto" // the profile's own place of birth wins over the document's
	if b, _ := Profile(p, opt); b.ProfileDetails.Customer.BirthPlace != "Kyoto" {
		t.Errorf("birthPlace %q", b.ProfileDetails.Customer.BirthPlace)
	}
	p.PrivacyOption = nil
	if b, _ := Profile(p, opt); b.ProfileDetails.PrivacyInfo.OptInMarketResearch != nil {
		t.Error("no V5 flag must send no optInMarketResearch")
	}

	a := guest()
	a.ProfileType = "TRAVEL"
	a.IndividualName = &oxi.IndividualName{NameSur: "Sun Series"}
	a.CorporatePosition, a.AlternateLanguage = "Manager", "E"
	a.NationalName = &oxi.NationalName{CompanyName: "Sun Series Travel"}
	a.Documents = []oxi.Document{{DocNumber: "XX1", DocumentCode: "P"}, {DocNumber: "XX2", DocumentCode: "P"}}
	a.AllDocuments = a.Documents
	b, ps = Profile(a, opt)
	co := b.CompanyDetails.Company
	if co.BusinessTitle != "Manager" || co.AlternateName != "Sun Series Travel" || co.AlternateLanguage == "" {
		t.Errorf("company %+v", co)
	}
	if pr := findProblem(ps, "Documents/Document"); pr == nil || pr.Severity != SeverityWarning || !strings.HasPrefix(pr.Problem, "2 identity document(s)") {
		t.Errorf("want one warning for 2 guests' documents: %+v", ps)
	}
}

// TestPreferenceToGroup (decisions.md 2026-10-23): an explicit entry for the V5 code in
// HotelPreferencesToGroupMapping moves it to another group than its type gives; the file's
// default and same code never apply; a pair still wins over it.
func TestPreferenceToGroup(t *testing.T) {
	p := guest()
	p.SpecialRequests = []oxi.ProfileRequest{
		{Type: "SPE", RequestCode: "NS"},  // ToGroup NS -> SMOKING, though SPE gives SPECIALS
		{Type: "SPE", RequestCode: "EXB"}, // no entry: SPECIALS from the type, even with a default
	}
	opt := withFile(t, preferenceOptions(t), "HotelPreferencesToGroupMapping", "ROOM FEATURES", `{"SMOKING": ["NS"]}`)
	opt.Resolver.UseDefault = true
	b, ps := Profile(p, opt)
	want := []PreferenceGroup{
		{PreferenceType: "SMOKING", Preference: []Preference{{PreferenceValue: "NS"}}},
		{PreferenceType: "SPECIALS", Preference: []Preference{{PreferenceValue: "EXB"}}},
	}
	if got := b.Preferences; HasErrors(ps) || string(encode(t, got)) != string(encode(t, want)) {
		t.Errorf("preferences %s; %+v", encode(t, got), ps)
	}

	// A pair wins: SPE|NS -> SMOKING|NS although ToGroup says SPECIALS (which lacks NS).
	b, ps = Profile(p, withFile(t, withPairs(t, preferenceOptions(t), `{"SMOKING|NS": ["SPE|NS"]}`), "HotelPreferencesToGroupMapping", "", `{"SPECIALS": ["NS"]}`))
	if got := b.Preferences; len(got) == 0 || got[0].PreferenceType != "SMOKING" || HasErrors(ps) {
		t.Errorf("pair over ToGroup: %s; %+v", encode(t, got), ps)
	}
}

// TestPreferencePairs (decisions.md 2026-10-23): an explicit pair sends a V5 type and code to
// its cloud group and code, whatever the type's group; a pair to a cloud preference that does
// not exist is an error; without a pair the type's group must hold the code, and the error
// says which pair to map.
func TestPreferencePairs(t *testing.T) {
	p := guest()
	p.SpecialRequests = []oxi.ProfileRequest{
		{Type: "SPE", RequestCode: "NS"},  // pair -> SMOKING|NS, though SPE gives SPECIALS
		{Type: "SPE", RequestCode: "EXB"}, // no pair: SPECIALS from the type
		{Type: "FEA", RequestCode: "XX"},  // pair -> SPECIALS|XX, which the cloud lacks
	}
	without := preferenceOptions(t)
	_, ps := Profile(p, without)
	if pr := findProblem(ps, "SpecialRequests/SpecialRequest[1]/requestCode"); pr == nil || pr.Severity != SeverityError || !strings.Contains(pr.Problem, "map SPE|NS in HotelPreferencesPairMapping") {
		t.Errorf("without pairs: %+v", ps)
	}

	opt := withPairs(t, without, `{"SMOKING|NS": ["SPE|NS"], "SPECIALS|XX": ["FEA|XX"]}`)
	b, ps := Profile(p, opt)
	got := b.Preferences
	want := []PreferenceGroup{
		{PreferenceType: "SMOKING", Preference: []Preference{{PreferenceValue: "NS"}}},
		{PreferenceType: "SPECIALS", Preference: []Preference{{PreferenceValue: "EXB"}}},
	}
	if string(encode(t, got)) != string(encode(t, want)) {
		t.Errorf("preferences: %s", encode(t, got))
	}
	if findProblem(ps, "SpecialRequests/SpecialRequest[1]/requestCode") != nil {
		t.Errorf("a pair is exact, no group check: %+v", ps)
	}
	if pr := findProblem(ps, "SpecialRequests/SpecialRequest[3]/requestCode"); pr == nil || pr.Severity != SeverityError || pr.Code != "FEA|XX" {
		t.Errorf("pair to a missing cloud preference: %+v", ps)
	}

	// The pair file's defaultValue and same code never apply: only explicit pairs.
	opt = withPairs(t, without, `{"SMOKING|NS": ["PRS|NS"]}`)
	opt.Resolver.UseDefault = true
	if _, ps := Profile(p, opt); findProblem(ps, "SpecialRequests/SpecialRequest[1]/requestCode") == nil {
		t.Errorf("SPE|NS has no pair, so SPECIALS must still be refused: %+v", ps)
	}
}

func TestContactDetails(t *testing.T) {
	opt := goldenOptions(t)
	c := company("CORPORATE")
	c.PhoneNumbers = []oxi.PhoneNumber{
		{PhoneNumberType: "WEB", PhoneNumber: "www.example.com", PrimaryYN: "Y"},
		{PhoneNumberType: "FAX", PhoneNumber: "1"},
		{PhoneNumberType: "BUSINESS", PhoneNumber: "2", PrimaryYN: "Y"},
		{PhoneNumberType: "MOBILE"}, // no number: skipped
	}
	c.ElectronicAddresses = []oxi.EAddress{
		{ElectronicAddressType: "EMAIL", EAddress: "a@example.com", PrimaryYN: "Y"},
		{ElectronicAddressType: "EMAIL", EAddress: "not an email"},
		{ElectronicAddressType: "EMAIL", EAddress: "Ann <ann@example.com>"}, // display-name form
	}
	c.PostalAddresses = []oxi.PostalAddress{{AddressType: "BUSINESS", Address2: " line 2 ", CountryCode: "TH", AddressLanguage: "E"}}
	b, ps := Profile(c, opt)
	d := b.CompanyDetails
	if u := d.URLs.URLInfo; len(u) != 1 || u[0].URL.Value != "www.example.com" {
		t.Errorf("urls: %+v", d.URLs)
	}
	tel := d.Telephones.TelephoneInfo
	if len(tel) != 2 || tel[0].Telephone.PhoneTechType != "FAX" || tel[1].Telephone.PhoneTechType != "PHONE" || !tel[1].Telephone.PrimaryInd {
		t.Errorf("telephones: %+v", tel)
	}
	if e := d.Emails.EmailInfo; len(e) != 1 || e[0].Email.Type != "EMAIL" {
		t.Errorf("emails: %+v", d.Emails)
	}
	if pr := findProblem(ps, "ElectronicAddresses/ElectronicAddress[2]/eAddress"); pr == nil || pr.Code != "" {
		t.Errorf("invalid email must be reported without the address: %+v", ps)
	}
	if findProblem(ps, "ElectronicAddresses/ElectronicAddress[3]/eAddress") == nil {
		t.Errorf("an address with a display name must be reported: %+v", ps)
	}
	if a := d.Addresses.AddressInfo[0].Address; len(a.AddressLine) != 1 || a.AddressLine[0] != "line 2" || a.Country.Code != "TH" {
		t.Errorf("address: %+v", a)
	}
}

func TestCreateDateTime(t *testing.T) {
	opt := goldenOptions(t)
	p := guest()
	p.CreatedDate = "2017-05-05T17:29:34.000"
	b, _ := Profile(p, opt)
	if got := b.ProfileDetails.CreateDateTime; got != "2017-05-05T17:29:34+07:00" {
		t.Errorf("Bangkok: %s", got)
	}
	opt.Location = nil
	b, _ = Profile(p, opt)
	if got := b.ProfileDetails.CreateDateTime; got != "2017-05-05T17:29:34Z" {
		t.Errorf("no location: %s", got)
	}
	p.CreatedDate = "yesterday"
	b, ps := Profile(p, opt)
	if b.ProfileDetails.CreateDateTime != "" || findProblem(ps, "createdDate") == nil {
		t.Errorf("bad date: %+v", ps)
	}
}

// The spec walker must catch a key the schema does not declare, or TestProfileKeysInSpec
// proves nothing.
func TestSpecWalkerCatchesUnknownKey(t *testing.T) {
	spec := loadSpec(t, "crm")
	v := map[string]any{"customer": map[string]any{"personName": []any{map[string]any{"surName": "x"}}}}
	bad := spec.unknownKeys("profileType", v, &schema{Ref: "#/definitions/profileType"})
	if len(bad) != 1 || bad[0] != "profileType.customer.personName[0].surName" {
		t.Errorf("got %v", bad)
	}
}

// TestEmailTypePhones: a V5 phone entry holding an email (type ALT_EMAIL in the test extract)
// is sent as an email, typed through EmailTypesMapping, never as a phone (UAT refuses it).
func TestEmailTypePhones(t *testing.T) {
	opt := goldenOptions(t)
	p := guest()
	p.ElectronicAddresses = []oxi.EAddress{{ElectronicAddressType: "EMAIL", EAddress: "main@example.com", PrimaryYN: "Y"}}
	p.PhoneNumbers = []oxi.PhoneNumber{
		{PhoneNumberType: "MOBILE", PhoneNumber: "+62 815 0000 0000", PrimaryYN: "Y"},
		{PhoneNumberType: "EMAIL", PhoneNumber: "second@example.com"}, // mapped like any email type
		{PhoneNumberType: "ALT_EMAIL", PhoneNumber: "alt@example.com"},
		{PhoneNumberType: "WORK_EMAIL", PhoneNumber: "work@example.com"}, // not mapped
	}
	b, ps := Profile(p, opt)
	d := b.ProfileDetails
	if d.Telephones == nil || len(d.Telephones.TelephoneInfo) != 1 || d.Telephones.TelephoneInfo[0].Telephone.PhoneUseType != "MOBILE" {
		t.Errorf("telephones %+v", d.Telephones)
	}
	var got []string
	for _, e := range d.Emails.EmailInfo {
		got = append(got, e.Email.EmailAddress+"/"+e.Email.Type)
	}
	if want := []string{"main@example.com/EMAIL", "second@example.com/EMAIL", "alt@example.com/EMAIL", "work@example.com/"}; !slices.Equal(got, want) {
		t.Errorf("emails %v, want %v", got, want)
	}
	// An unmapped email type is an error before posting, never "".
	if pr := findProblem(ps, "PhoneNumbers/PhoneNumber[4]/@phoneNumberType"); pr == nil || pr.Severity != SeverityError || pr.Code != "WORK_EMAIL" || len(ps) != 1 {
		t.Errorf("problem %+v in %+v", pr, ps)
	}
}

// TestPreferenceGlobal (decisions.md 2026-11-23): a preference is sent with its code's OPERA
// Cloud Global flag; HotelPreferencesGlobalMapping (Y/N over GROUP|CODE) overrides it; a code
// without a flag is sent as not global with a warning, and a catalogue with no flags at all (an
// older snapshot) gives no warning per preference.
func TestPreferenceGlobal(t *testing.T) {
	p := guest()
	p.SpecialRequests = []oxi.ProfileRequest{
		{Type: "PRS", RequestCode: "NS"},  // SMOKING|NS: global in the cloud
		{Type: "SPE", RequestCode: "EXB"}, // SPECIALS|EXB: not global
		{Type: "FEA", RequestCode: "EXB"}, // ROOM FEATURES|EXB: no flag
	}
	opt := catalogueOptions(t, "preferences", `{"items": [
	  {"code": "EXB", "description": "", "group": "ROOM FEATURES"},
	  {"code": "EXB", "description": "", "global": false, "group": "SPECIALS"},
	  {"code": "NS", "description": "", "global": true, "group": "SMOKING"}
	], "list": "preferences", "source": "cloud"}`)
	opt = withFile(t, opt, "HotelPreferencesGroupMapping", "", `{"SMOKING": ["PRS"], "SPECIALS": ["SPE"], "ROOM FEATURES": ["FEA"]}`)
	flags := func(b *ProfileBody) string {
		var out []string
		for _, g := range b.Preferences {
			for _, pr := range g.Preference {
				out = append(out, fmt.Sprintf("%s|%s=%v", g.PreferenceType, pr.PreferenceValue, pr.Global))
			}
		}
		return strings.Join(out, " ")
	}
	// globalProblems keeps the problems about the flag (EXB in two groups adds its own warning).
	globalProblems := func(ps []Problem) []Problem {
		var out []Problem
		for _, pr := range ps {
			if strings.Contains(pr.Problem, "Global") || strings.Contains(pr.Problem, mapping.PreferenceGlobalFile) {
				out = append(out, pr)
			}
		}
		return out
	}
	b, ps := Profile(p, opt)
	if got, want := flags(b), "SMOKING|NS=true SPECIALS|EXB=false ROOM FEATURES|EXB=false"; got != want || HasErrors(ps) {
		t.Errorf("flags %s, want %s; %+v", got, want, ps)
	}
	if g := globalProblems(ps); len(g) != 1 || g[0].Severity != SeverityWarning || g[0].Code != "ROOM FEATURES|EXB" {
		t.Errorf("no flag: want one warning, got %+v", g)
	}

	// The override file wins over the cloud and silences the unknown flag.
	over := withFile(t, opt, mapping.PreferenceGlobalFile, "", `{"N": ["SMOKING|NS"], "Y": ["ROOM FEATURES|EXB"]}`)
	b, ps = Profile(p, over)
	if got, want := flags(b), "SMOKING|NS=false SPECIALS|EXB=false ROOM FEATURES|EXB=true"; got != want || len(globalProblems(ps)) > 0 {
		t.Errorf("override: flags %s, want %s; %+v", got, want, ps)
	}
	// A key under a value other than Y or N is an error.
	_, ps = Profile(p, withFile(t, opt, mapping.PreferenceGlobalFile, "", `{"YES": ["SMOKING|NS"]}`))
	if g := globalProblems(ps); len(g) != 2 || g[0].Severity != SeverityError || g[0].Code != "SMOKING|NS" {
		t.Errorf("bad override value: %+v", g)
	}

	// No flags in the catalogue (older snapshot): all false, no warning per preference.
	b, ps = Profile(p, withFile(t, preferenceOptions(t), "HotelPreferencesGroupMapping", "", `{"SMOKING": ["PRS"], "SPECIALS": ["SPE"], "ROOM FEATURES": ["FEA"]}`))
	if got, want := flags(b), "SMOKING|NS=false SPECIALS|EXB=false ROOM FEATURES|EXB=false"; got != want || len(globalProblems(ps)) > 0 {
		t.Errorf("no flags: %s; %+v", got, ps)
	}

	// The body carries the flag.
	body := encode(t, NewPreferencesBody("1", "HRSSG", []PreferenceGroup{{PreferenceType: "SMOKING", Preference: []Preference{{Global: true, PreferenceValue: "NS"}}}}))
	if !strings.Contains(string(body), `"global": true`) {
		t.Errorf("body %s", body)
	}
}

// TestProfileEmailWarning (phase 37g): offline Validate says why an address is not valid and
// shows the safe fix partly (first character and domain), never the full address; an address
// the parser accepts but RFC 5321/5322 refuses is still sent, with a warning; a likely typo is
// hinted.
func TestProfileEmailWarning(t *testing.T) {
	opt := goldenOptions(t)
	c := company("CORPORATE")
	c.ElectronicAddresses = []oxi.EAddress{
		{ElectronicAddressType: "EMAIL", EAddress: "ann.lee@example,com"},
		{ElectronicAddressType: "EMAIL", EAddress: "bob@localhost"},
		{ElectronicAddressType: "EMAIL", EAddress: "cat@gmial.com"},
		{ElectronicAddressType: "EMAIL", EAddress: "dan@example.com", PrimaryYN: "Y"},
	}
	b, ps := Profile(c, opt)
	if e := b.CompanyDetails.Emails.EmailInfo; len(e) != 3 {
		t.Errorf("only the address the parser refuses is left out: %+v", e)
	}
	pr := findProblem(ps, "ElectronicAddresses/ElectronicAddress[1]/eAddress")
	if pr == nil || !strings.Contains(pr.Problem, "left out") || !strings.Contains(pr.Problem, "fix: a***@example.com") || strings.Contains(pr.Problem, "ann.lee") {
		t.Errorf("left out with the fix partly shown: %+v", pr)
	}
	pr = findProblem(ps, "ElectronicAddresses/ElectronicAddress[2]/eAddress")
	if pr == nil || pr.Severity != SeverityWarning || !strings.Contains(pr.Problem, "sent as it is") || !strings.Contains(pr.Problem, "domain has no dot") || pr.Code != "" {
		t.Errorf("RFC warning: %+v", pr)
	}
	if pr = findProblem(ps, "ElectronicAddresses/ElectronicAddress[3]/eAddress"); pr == nil || !strings.Contains(pr.Problem, "did you mean gmail.com?") {
		t.Errorf("typo hint: %+v", pr)
	}
	if pr = findProblem(ps, "ElectronicAddresses/ElectronicAddress[4]/eAddress"); pr != nil {
		t.Errorf("a valid address: %+v", pr)
	}
}
