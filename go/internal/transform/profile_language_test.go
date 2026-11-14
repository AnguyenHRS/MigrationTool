package transform

import (
	"strings"
	"testing"

	"oxi2ohip/internal/oxi"
)

// guestNoLanguage is a guest whose own language and address language are empty in V5.
func guestNoLanguage() *oxi.Profile {
	return &oxi.Profile{
		ProfileType:    "GUEST",
		IndividualName: &oxi.IndividualName{NameSur: "SMITH", NameFirst: "Ann"},
		PostalAddresses: []oxi.PostalAddress{
			{AddressType: "HOME", Address1: "1 Main Road", City: "Bangkok", PrimaryYN: "Y"},
		},
	}
}

const addrLang = "PostalAddresses/PostalAddress[1]/mfAddressLanguage"

// TestDefaultLanguage (phase 23i): an empty language gets defaultLanguage with a warning, on the
// person and on each address; a V5 language is mapped and the default is not used.
func TestDefaultLanguage(t *testing.T) {
	opt := goldenOptions(t)
	opt.DefaultLanguage = " EN "

	b, ps := Profile(guestNoLanguage(), opt)
	if HasErrors(ps) {
		t.Fatalf("problems %+v", ps)
	}
	if got := b.ProfileDetails.Customer.Language; got != "EN" {
		t.Errorf("customer language %q, want EN", got)
	}
	if got := b.ProfileDetails.Addresses.AddressInfo[0].Address.Language; got != "EN" {
		t.Errorf("address language %q, want EN", got)
	}
	for _, f := range []string{"primaryLanguageID", addrLang} {
		p := findProblem(ps, f)
		if p == nil || p.Severity != SeverityWarning || p.Problem != "no language in V5: defaultLanguage EN is sent" || p.Code != "EN" {
			t.Errorf("%s: %+v", f, p)
		}
	}

	// A V5 language is never replaced: it goes through LanguageMappings as before.
	set := guestNoLanguage()
	set.PrimaryLanguageID, set.PostalAddresses[0].AddressLanguage = "E", "E"
	want, err := opt.Resolver.Code(mapLanguage, "E")
	if err != nil {
		t.Fatal(err)
	}
	b, ps = Profile(set, opt)
	if HasErrors(ps) || b.ProfileDetails.Customer.Language != want || b.ProfileDetails.Addresses.AddressInfo[0].Address.Language != want {
		t.Errorf("set language: %+v %+v", b.ProfileDetails.Customer, ps)
	}
	for _, p := range ps {
		if strings.Contains(p.Problem, "defaultLanguage") {
			t.Errorf("default used for a V5 language: %+v", p)
		}
	}

	// An unmapped V5 language stays an error; the default does not stand in for it.
	set.PrimaryLanguageID = "ZZ"
	b, ps = Profile(set, opt)
	if p := findProblem(ps, "primaryLanguageID"); p == nil || p.Severity != SeverityError || b.ProfileDetails.Customer.Language != "" {
		t.Errorf("unmapped: %+v", p)
	}

	// The alternate language of an account is optional and stays empty.
	acc := company("CORPORATE")
	b, ps = Profile(acc, opt)
	if HasErrors(ps) || b.CompanyDetails.Company.AlternateLanguage != "" || findProblem(ps, "alternateLanguageIDs") != nil {
		t.Errorf("account: %+v %+v", b.CompanyDetails.Company, ps)
	}
}

// TestDefaultLanguageNotInCatalogue: a default the cloud catalogue does not have is an error,
// and nothing is sent in its place.
func TestDefaultLanguageNotInCatalogue(t *testing.T) {
	opt := goldenOptions(t)
	opt.DefaultLanguage = "XX"
	b, ps := Profile(guestNoLanguage(), opt)
	for _, f := range []string{"primaryLanguageID", addrLang} {
		p := findProblem(ps, f)
		if p == nil || p.Severity != SeverityError || p.Problem != "defaultLanguage is not in the cloud catalogue" || p.Code != "XX" {
			t.Errorf("%s: %+v", f, p)
		}
	}
	if b.ProfileDetails.Customer.Language != "" || b.ProfileDetails.Addresses.AddressInfo[0].Address.Language != "" {
		t.Error("a language not in the catalogue was sent")
	}
}

// TestNoLanguageNoDefaultIsError: an empty language with the setting unset is an error before
// posting, on the person and on the address; the body never carries an empty language
// (known bug 1).
func TestNoLanguageNoDefaultIsError(t *testing.T) {
	opt := goldenOptions(t)
	b, ps := Profile(guestNoLanguage(), opt)
	for _, f := range []string{"primaryLanguageID", addrLang} {
		p := findProblem(ps, f)
		if p == nil || p.Severity != SeverityError || p.Problem != "no language in V5 and the setting defaultLanguage is not set" {
			t.Errorf("%s: %+v", f, p)
		}
	}
	got := string(encode(t, b))
	if strings.Contains(got, `"language"`) {
		t.Errorf("body carries a language: %s", got)
	}
	assertNoEmptyValues(t, encode(t, b))
}
