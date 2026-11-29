package orchestrator

import (
	"encoding/json"
	"testing"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/transform"
)

func guestDetails() *transform.ProfileDetails {
	return &transform.ProfileDetails{
		ProfileType: "Guest",
		Customer: &transform.Customer{
			PersonName: []transform.PersonName{{Surname: "Doe", GivenName: "Jane", NameType: "Primary"}},
			BirthDate:  "1980-02-03",
			Identifications: &transform.Identifications{IdentificationInfo: []transform.IdentificationInfo{
				{Identification: transform.Identification{IDNumber: "P123", IDType: "PASS"}},
			}},
		},
		Emails: &transform.Emails{EmailInfo: []transform.EmailInfo{
			{Email: transform.Email{EmailAddress: "old@x.com"}},
			{Email: transform.Email{EmailAddress: "jane@x.com", PrimaryInd: true}},
		}},
		Telephones: &transform.Telephones{TelephoneInfo: []transform.TelephoneInfo{
			{Telephone: transform.Telephone{PhoneNumber: "+66 (2) 123-4567", PrimaryInd: true}},
		}},
		Addresses: &transform.Addresses{AddressInfo: []transform.AddressInfo{{Address: transform.Address{
			AddressLine: []string{"1  Main St", "Floor 2"}, CityName: "Bangkok", PostalCode: "10110",
			Country: &transform.Country{Code: "TH"}, PrimaryInd: true,
		}}}},
		ProfileMemberships: &transform.ProfileMemberships{ProfileMembership: []transform.Membership{
			{MembershipID: "M-9", MembershipType: "ONYXRWD"},
		}},
		UserDefinedFields: &transform.UserDefinedFields{CharacterUDFs: []transform.UDF{
			{Name: "UDFC01", Value: "VIP Gold"}, {Name: "UDFC05", Value: "Corp A"},
		}},
	}
}

func cloudJSON(t *testing.T, d *transform.ProfileDetails) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestSameProfile: every identity field must say the same on both sides (trimmed,
// case-insensitive, phone by digits); any difference is another profile, also a value that
// only the cloud holds (phase 22a).
func TestSameProfile(t *testing.T) {
	v5 := identityOf(guestDetails(), config.AllMatchFields)
	tests := []struct {
		name   string
		change func(d *transform.ProfileDetails)
		same   bool
	}{
		{"identical", func(*transform.ProfileDetails) {}, true},
		{"case, spaces, phone format", func(d *transform.ProfileDetails) {
			d.Customer.PersonName[0].Surname = " DOE "
			d.Emails.EmailInfo[1].Email.EmailAddress = "JANE@X.COM"
			d.Telephones.TelephoneInfo[0].Telephone.PhoneNumber = "66-2-1234567"
			d.Addresses.AddressInfo[0].Address.AddressLine = []string{"1 main st floor", "2"}
		}, true},
		{"email not primary in cloud", func(d *transform.ProfileDetails) {
			d.Emails.EmailInfo[0].Email.PrimaryInd, d.Emails.EmailInfo[1].Email.PrimaryInd = true, false
		}, true},
		{"extra cloud phone", func(d *transform.ProfileDetails) {
			d.Telephones.TelephoneInfo = append(d.Telephones.TelephoneInfo, transform.TelephoneInfo{Telephone: transform.Telephone{PhoneNumber: "999"}})
		}, false},
		{"cloud phone repeated", func(d *transform.ProfileDetails) {
			d.Telephones.TelephoneInfo = append(d.Telephones.TelephoneInfo, transform.TelephoneInfo{Telephone: transform.Telephone{PhoneNumber: "6621234567"}})
		}, true},
		{"one cloud email missing", func(d *transform.ProfileDetails) { d.Emails.EmailInfo = d.Emails.EmailInfo[1:] }, false},
		{"extra cloud address", func(d *transform.ProfileDetails) {
			d.Addresses.AddressInfo = append(d.Addresses.AddressInfo, transform.AddressInfo{Address: transform.Address{CityName: "Phuket"}})
		}, false},
		{"extra cloud membership", func(d *transform.ProfileDetails) {
			d.ProfileMemberships.ProfileMembership = append(d.ProfileMemberships.ProfileMembership, transform.Membership{MembershipID: "M-10"})
		}, false},
		{"alternate name in cloud", func(d *transform.ProfileDetails) {
			d.Customer.PersonName = append(d.Customer.PersonName, transform.PersonName{Surname: "Dou", NameType: "Alternate"})
		}, true},
		{"other type", func(d *transform.ProfileDetails) { d.ProfileType = "Agent" }, false},
		{"other surname", func(d *transform.ProfileDetails) { d.Customer.PersonName[0].Surname = "Doe-Smith" }, false},
		{"other given name", func(d *transform.ProfileDetails) { d.Customer.PersonName[0].GivenName = "John" }, false},
		{"other birth date", func(d *transform.ProfileDetails) { d.Customer.BirthDate = "1980-02-04" }, false},
		{"no birth date in cloud", func(d *transform.ProfileDetails) { d.Customer.BirthDate = "" }, false},
		{"other email", func(d *transform.ProfileDetails) { d.Emails.EmailInfo[1].Email.EmailAddress = "j@x.com" }, false},
		{"other phone", func(d *transform.ProfileDetails) {
			d.Telephones.TelephoneInfo[0].Telephone.PhoneNumber = "+66 2 123 4568"
		}, false},
		{"other city", func(d *transform.ProfileDetails) { d.Addresses.AddressInfo[0].Address.CityName = "Phuket" }, false},
		{"other country", func(d *transform.ProfileDetails) { d.Addresses.AddressInfo[0].Address.Country.Code = "MY" }, false},
		{"no address in cloud", func(d *transform.ProfileDetails) { d.Addresses = nil }, false},
		{"other membership", func(d *transform.ProfileDetails) { d.ProfileMemberships.ProfileMembership[0].MembershipID = "M-8" }, false},
		{"other ID document", func(d *transform.ProfileDetails) {
			d.Customer.Identifications.IdentificationInfo[0].Identification.IDNumber = "P124"
		}, false},
		// Phase 49: the character UDFs as a set, strict both ways.
		{"UDF name case and spaces, other order", func(d *transform.ProfileDetails) {
			d.UserDefinedFields.CharacterUDFs = []transform.UDF{{Name: "udfc05 ", Value: " Corp A"}, {Name: "UDFC01", Value: "VIP Gold "}}
		}, true},
		{"other UDF value", func(d *transform.ProfileDetails) { d.UserDefinedFields.CharacterUDFs[0].Value = "VIP Silver" }, false},
		{"UDF value in other case", func(d *transform.ProfileDetails) { d.UserDefinedFields.CharacterUDFs[0].Value = "VIP GOLD" }, false},
		{"UDF only in the cloud", func(d *transform.ProfileDetails) {
			d.UserDefinedFields.CharacterUDFs = append(d.UserDefinedFields.CharacterUDFs, transform.UDF{Name: "UDFC09", Value: "x"})
		}, false},
		{"UDF only in V5", func(d *transform.ProfileDetails) {
			d.UserDefinedFields.CharacterUDFs = d.UserDefinedFields.CharacterUDFs[:1]
		}, false},
		{"no UDFs in the cloud", func(d *transform.ProfileDetails) { d.UserDefinedFields = nil }, false},
		{"empty cloud UDF", func(d *transform.ProfileDetails) {
			d.UserDefinedFields.CharacterUDFs = append(d.UserDefinedFields.CharacterUDFs, transform.UDF{Name: "UDFC09", Value: " "})
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cloud := guestDetails()
			tt.change(cloud)
			got, err := sameProfile(v5, cloudJSON(t, cloud))
			if err != nil || got != tt.same {
				t.Errorf("same = %v (err %v), want %v", got, err, tt.same)
			}
		})
	}
}

// TestSameProfileStrict: the six cases of audit finding B1 (docs/consistency-audit-findings.md).
// A field empty in V5 must be empty in the cloud; a value only in the cloud is another person.
func TestSameProfileStrict(t *testing.T) {
	guest := func(email, phone, city string) *transform.ProfileDetails {
		d := &transform.ProfileDetails{ProfileType: "Guest", Customer: &transform.Customer{
			PersonName: []transform.PersonName{{Surname: "Doe", GivenName: "Jane", NameType: "Primary"}},
		}}
		if email != "" {
			d.Emails = &transform.Emails{EmailInfo: []transform.EmailInfo{{Email: transform.Email{EmailAddress: email, PrimaryInd: true}}}}
		}
		if phone != "" {
			d.Telephones = &transform.Telephones{TelephoneInfo: []transform.TelephoneInfo{{Telephone: transform.Telephone{PhoneNumber: phone, PrimaryInd: true}}}}
		}
		if city != "" {
			d.Addresses = &transform.Addresses{AddressInfo: []transform.AddressInfo{{Address: transform.Address{CityName: city, PrimaryInd: true}}}}
		}
		return d
	}
	tests := []struct {
		name      string
		v5, cloud *transform.ProfileDetails
		same      bool
	}{
		{"name only, cloud with e-mail and city", guest("", "", ""), guest("anh@a.com", "", "Hanoi"), false},
		{"name only, cloud name only", guest("", "", ""), guest("", "", ""), true},
		{"name and e-mail, cloud the same", guest("jane@x.com", "", ""), guest("JANE@x.com", "", ""), true},
		{"name and e-mail, cloud with one more phone", guest("jane@x.com", "", ""), guest("jane@x.com", "123", ""), false},
		{"name and e-mail, cloud name only", guest("jane@x.com", "", ""), guest("", "", ""), false},
		{"name only, cloud with a phone", guest("", "", ""), guest("", "123", ""), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := sameProfile(identityOf(tt.v5, config.AllMatchFields), cloudJSON(t, tt.cloud))
			if err != nil || got != tt.same {
				t.Errorf("same = %v (err %v), want %v", got, err, tt.same)
			}
		})
	}
}

// TestRankTieBreak: rank counts title, language and nationality that say the same as V5.
func TestRankTieBreak(t *testing.T) {
	v5 := guestDetails()
	v5.Customer.PersonName[0].NameTitle, v5.Customer.Language, v5.Customer.Nationality = "Ms", "E", "TH"
	id := identityOf(v5, config.AllMatchFields)
	tests := []struct {
		name   string
		change func(c *transform.Customer)
		want   int
	}{
		{"all three", func(*transform.Customer) {}, 3},
		{"other title", func(c *transform.Customer) { c.PersonName[0].NameTitle = "Mrs" }, 2},
		{"no language, other nationality", func(c *transform.Customer) { c.Language, c.Nationality = "", "MY" }, 1},
		{"none", func(c *transform.Customer) {
			c.PersonName[0].NameTitle, c.Language, c.Nationality = "", "F", ""
		}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cloud := guestDetails()
			cloud.Customer.PersonName[0].NameTitle, cloud.Customer.Language, cloud.Customer.Nationality = "MS", "e", "th"
			tt.change(cloud.Customer)
			if got := rank(id, cloudJSON(t, cloud)); got != tt.want {
				t.Errorf("rank = %d, want %d", got, tt.want)
			}
		})
	}
}

// TestMatchFieldsSetting: a field left out of profileMatchFields is neither searched nor
// compared.
func TestMatchFieldsSetting(t *testing.T) {
	id := identityOf(guestDetails(), []string{config.MatchProfileType, config.MatchName, config.MatchGivenName})
	q := id.query()
	if q.Email != "" || q.Phone != "" || q.BirthDate != "" || q.City != "" || q.IDNumber != "" || q.Membership != "" || q.Name != "Doe" || q.GivenName != "Jane" || q.ProfileType != "Guest" {
		t.Errorf("query %+v", q)
	}
	cloud := guestDetails()
	cloud.Customer.BirthDate = "2000-01-01"
	cloud.Emails = nil
	cloud.UserDefinedFields = &transform.UserDefinedFields{CharacterUDFs: []transform.UDF{{Name: "UDFC02", Value: "other"}}}
	if same, _ := sameProfile(id, cloudJSON(t, cloud)); !same {
		t.Error("left-out fields were compared")
	}

	// Street, city (phase 37e), phone and membership are compared, not searched (see identity.query).
	all := identityOf(guestDetails(), config.AllMatchFields)
	full := all.query()
	want := ohip.ProfileQuery{
		ProfileType: "Guest", Name: "Doe", GivenName: "Jane", Email: "jane@x.com", BirthDate: "1980-02-03",
		IDNumber: "P123", PostalCode: "10110", Country: "TH",
	}
	if full != want {
		t.Errorf("full query %+v", full)
	}
	// The city left the search, not the comparison: same postal code and country, another city.
	moved := guestDetails()
	moved.Addresses.AddressInfo[0].Address.CityName = "Nonthaburi"
	if same, _ := sameProfile(all, cloudJSON(t, moved)); same {
		t.Error("a cloud profile in another city matched: the city is no longer compared")
	}
	// udf dropped from profileMatchFields: UDFs are not compared (phase 49).
	noUDF := identityOf(guestDetails(), config.AllMatchFields[:len(config.AllMatchFields)-1])
	if noUDF.use[config.MatchUDF] {
		t.Fatal("AllMatchFields no longer ends with udf")
	}
	if noUDF.query() != want {
		t.Errorf("query changed with udf: %+v", noUDF.query())
	}
	otherUDF := guestDetails()
	otherUDF.UserDefinedFields.CharacterUDFs[0].Value = "VIP Silver"
	if same, _ := sameProfile(noUDF, cloudJSON(t, otherUDF)); !same {
		t.Error("UDFs compared with udf left out of profileMatchFields")
	}
}

func TestSameCompany(t *testing.T) {
	co := &transform.ProfileDetails{ProfileType: "Company", Company: &transform.Company{CompanyName: "Acme Ltd"}}
	id := identityOf(co, config.AllMatchFields)
	other := &transform.ProfileDetails{ProfileType: "Company", Company: &transform.Company{CompanyName: "Acme Ltd."}}
	if same, _ := sameProfile(id, cloudJSON(t, co)); !same {
		t.Error("identical company does not match")
	}
	if same, _ := sameProfile(id, cloudJSON(t, other)); same {
		t.Error("prefix match on company name accepted")
	}
}
