package transform

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/oxi"
)

var arOpt = ARAccountOptions{HotelID: "AJM", Type: "DFT", ProfileID: "901"}

// TestARAccountFromSamples: the five samples with mfARNumber build an account from their
// own name and primary address; the keys exist in ars.json (accountCriteria).
func TestARAccountFromSamples(t *testing.T) {
	spec := loadSpec(t, "ars")
	opt := goldenOptions(t)
	samples, _ := filepath.Glob(filepath.Join(testdataDir, "samples", "profile", "*.xml"))
	n := 0
	for _, path := range samples {
		f, err := oxi.ParseFile(path)
		if err != nil {
			t.Fatal(err)
		}
		no := ARNumber(f.Profile)
		if no == "" {
			continue
		}
		n++
		body, _ := transformFile(t, path, opt)
		d := body.CompanyDetails
		if d == nil {
			d = body.ProfileDetails
		}
		o := arOpt
		o.AddressID = "1"
		ar, ps := ARAccountFromProfile(no, d, o)
		if ar == nil || HasErrors(ps) {
			t.Fatalf("%s: %v", path, ps)
		}
		c := ar.Criteria
		if c.AccountNo != no || c.AccountName != d.Company.CompanyName || c.Type != "DFT" || c.ProfileID.ID != "901" || c.HotelID != "AJM" || !c.Primary {
			t.Errorf("%s: %+v", filepath.Base(path), c)
		}
		var v map[string]any
		if err := json.Unmarshal(encode(t, ar), &v); err != nil {
			t.Fatal(err)
		}
		if bad := spec.unknownKeys("accountCriteria", v, &schema{Ref: "#/definitions/accountCriteria"}); len(bad) > 0 {
			t.Errorf("%s: keys not in ars.json: %v", filepath.Base(path), bad)
		}
		if sorted := encode(t, v); string(sorted) != string(encode(t, ar)) {
			t.Errorf("AR account struct fields are not in sorted key order")
		}
	}
	if n != 5 {
		t.Errorf("%d samples with an AR number, want 5", n)
	}
}

func TestARAccountFromProfile(t *testing.T) {
	guest := &ProfileDetails{
		Customer:   &Customer{PersonName: []PersonName{{Surname: "Doe", GivenName: "Jane", NameType: "Primary"}}},
		Emails:     &Emails{EmailInfo: []EmailInfo{{Email{EmailAddress: "a@b.c"}}}},
		Telephones: &Telephones{TelephoneInfo: []TelephoneInfo{{Telephone{PhoneNumber: "1", PhoneTechType: "PHONE"}}}},
	}
	withAddr := arOpt
	withAddr.AddressID = "10137266"
	ar, ps := ARAccountFromProfile(" G1 ", guest, withAddr)
	if ar == nil || len(ps) != 0 {
		t.Fatalf("problems %v", ps)
	}
	c := ar.Criteria
	if c.AccountName != "Doe, Jane" || c.AccountNo != "G1" || *c.Address != (ARAddress{ID: "10137266", Type: "Address"}) || c.ProfileID != (ARProfileID{ID: "901", IDContext: "OPERA", Type: "Profile"}) || c.Email.Email.EmailAddress != "a@b.c" || len(c.Telephones) != 1 {
		t.Errorf("account %+v", c)
	}

	tests := []struct {
		name, no string
		d        *ProfileDetails
		opt      ARAccountOptions
		want     string
	}{
		{"no number", "", guest, arOpt, "no AR account number"},
		{"too long", strings.Repeat("9", 21), guest, arOpt, "longer than 20"},
		{"no name", "A1", &ProfileDetails{Company: &Company{}}, arOpt, "name"},
		{"no type", "A1", guest, ARAccountOptions{HotelID: "AJM", ProfileID: "1"}, "type"},
		{"no profile", "A1", guest, ARAccountOptions{HotelID: "AJM", Type: "DFT"}, "cloud profile ID"},
	}
	for _, tt := range tests {
		ar, ps := ARAccountFromProfile(tt.no, tt.d, tt.opt)
		if ar != nil || len(ps) != 1 || !strings.Contains(ps[0].Problem, tt.want) || ps[0].Severity != SeverityError {
			t.Errorf("%s: body %v problems %v", tt.name, ar, ps)
		}
	}
}

func TestARNumber(t *testing.T) {
	tests := []struct {
		p    oxi.Profile
		want string
	}{
		{oxi.Profile{ARNumber: " CC1 "}, "CC1"},
		{oxi.Profile{Resort: "AJM", ResortARs: []oxi.ResortAR{{Resort: "XYZ", ARNumber: "X1"}, {Resort: "AJM", ARNumber: "A1"}}}, "A1"},
		{oxi.Profile{Resort: "AJM", ResortARs: []oxi.ResortAR{{Resort: "XYZ", ARNumber: "X1"}}}, ""},
		{oxi.Profile{}, ""},
	}
	for i, tt := range tests {
		if got := ARNumber(&tt.p); got != tt.want {
			t.Errorf("%d: %q, want %q", i, got, tt.want)
		}
	}
}

// TestARAddressCopy: with ARAddressType set, a profile with an AR number gets a copy of its
// primary address with that type (not primary); profiles without an AR number do not.
func TestARAddressCopy(t *testing.T) {
	opt := goldenOptions(t)
	opt.ARAddressType = "AR ADDRESS"
	read := func(id string) *oxi.Profile {
		f, err := oxi.ParseFile(filepath.Join(testdataDir, "samples", "profile", id+".xml"))
		if err != nil {
			t.Fatal(err)
		}
		return f.Profile
	}

	body, ps := Profile(read("11214"), opt)
	if HasErrors(ps) {
		t.Fatal(ps)
	}
	addrs := body.CompanyDetails.Addresses.AddressInfo
	if len(addrs) != 2 {
		t.Fatalf("addresses %+v", addrs)
	}
	primary, ar := addrs[0].Address, addrs[1].Address
	if ar.Type != "AR ADDRESS" || ar.PrimaryInd || !primary.PrimaryInd || ar.CityName != primary.CityName ||
		strings.Join(ar.AddressLine, "|") != strings.Join(primary.AddressLine, "|") || primary.Type != "BUSINESS" {
		t.Errorf("primary %+v, AR copy %+v", primary, ar)
	}

	if b, _ := Profile(read("15464"), opt); b.CompanyDetails.Addresses != nil && len(b.CompanyDetails.Addresses.AddressInfo) != 1 {
		t.Errorf("profile without AR number got an AR address")
	}

	noAddr := read("11214")
	noAddr.PostalAddresses = nil
	if _, ps := Profile(noAddr, opt); !hasProblemText(ps, "no address") {
		t.Errorf("no warning for an AR number without address: %v", ps)
	}

	bad := opt
	bad.ARAddressType = "NOPE"
	if _, ps := Profile(read("11214"), bad); !HasErrors(ps) || !hasProblemText(ps, "arAddressType") {
		t.Errorf("unknown AR address type accepted: %v", ps)
	}
}

func hasProblemText(ps []Problem, sub string) bool {
	for _, p := range ps {
		if strings.Contains(p.Problem, sub) {
			return true
		}
	}
	return false
}
