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

// TestSameProfile: every identity field must match (trimmed, case-insensitive, phone by
// digits); a field empty in V5 is not compared; any difference is another profile.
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

// TestSameProfileEmptyV5: fields empty in V5 are not compared, so a thin V5 profile matches
// a richer cloud one.
func TestSameProfileEmptyV5(t *testing.T) {
	thin := &transform.ProfileDetails{ProfileType: "Guest", Customer: &transform.Customer{
		PersonName: []transform.PersonName{{Surname: "Doe", GivenName: "Jane"}},
	}}
	if same, _ := sameProfile(identityOf(thin, config.AllMatchFields), cloudJSON(t, guestDetails())); !same {
		t.Error("thin V5 profile does not match")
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
	if same, _ := sameProfile(id, cloudJSON(t, cloud)); !same {
		t.Error("left-out fields were compared")
	}

	// Street, phone and membership are compared, not searched (see identity.query).
	full := identityOf(guestDetails(), config.AllMatchFields).query()
	want := ohip.ProfileQuery{
		ProfileType: "Guest", Name: "Doe", GivenName: "Jane", Email: "jane@x.com", BirthDate: "1980-02-03",
		IDNumber: "P123", City: "Bangkok", PostalCode: "10110", Country: "TH",
	}
	if full != want {
		t.Errorf("full query %+v", full)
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
