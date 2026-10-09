package orchestrator

import (
	"encoding/json"
	"strings"
	"unicode"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/transform"
)

// Duplicate match (decisions.md 2026-10-09): a cloud profile is the same profile only when
// every identity field matches. Values are taken from the create body, so they are the cloud
// codes and the cleaned values we would send. Empty values are neither searched nor
// compared. For lists (emails, phones, addresses, memberships, ID documents) the V5 primary
// entry, or the first one, must be present among the cloud profile's entries.

// identity is the comparable part of one profile; "" = not compared.
type identity struct {
	profileType, name, givenName, email, phone, birthDate string
	street, city, postalCode, country                     string
	membership, idNumber                                  string
}

// identityOf extracts the fields listed in fields (settings profileMatchFields).
func identityOf(d *transform.ProfileDetails, fields []string) identity {
	use := map[string]bool{}
	for _, f := range fields {
		use[f] = true
	}
	var id identity
	pick := func(field string, v string) string {
		if use[field] {
			return v
		}
		return ""
	}
	id.profileType = pick(config.MatchProfileType, d.ProfileType)
	if d.Company != nil {
		id.name = pick(config.MatchName, d.Company.CompanyName)
	}
	if c := d.Customer; c != nil {
		if len(c.PersonName) > 0 {
			id.name = pick(config.MatchName, c.PersonName[0].Surname)
			id.givenName = pick(config.MatchGivenName, c.PersonName[0].GivenName)
		}
		id.birthDate = pick(config.MatchBirthDate, c.BirthDate)
		if c.Identifications != nil && len(c.Identifications.IdentificationInfo) > 0 {
			id.idNumber = pick(config.MatchIDNumber, c.Identifications.IdentificationInfo[0].Identification.IDNumber)
		}
	}
	if d.Emails != nil {
		if i := transform.PrimaryIndex(len(d.Emails.EmailInfo), func(i int) bool { return d.Emails.EmailInfo[i].Email.PrimaryInd }); i >= 0 {
			id.email = pick(config.MatchEmail, d.Emails.EmailInfo[i].Email.EmailAddress)
		}
	}
	if d.Telephones != nil {
		if i := transform.PrimaryIndex(len(d.Telephones.TelephoneInfo), func(i int) bool { return d.Telephones.TelephoneInfo[i].Telephone.PrimaryInd }); i >= 0 {
			id.phone = pick(config.MatchPhone, d.Telephones.TelephoneInfo[i].Telephone.PhoneNumber)
		}
	}
	if d.Addresses != nil && use[config.MatchAddress] {
		if i := transform.PrimaryIndex(len(d.Addresses.AddressInfo), func(i int) bool { return d.Addresses.AddressInfo[i].Address.PrimaryInd }); i >= 0 {
			a := d.Addresses.AddressInfo[i].Address
			id.street, id.city, id.postalCode = street(a.AddressLine), a.CityName, a.PostalCode
			if a.Country != nil {
				id.country = a.Country.Code
			}
		}
	}
	if d.ProfileMemberships != nil && len(d.ProfileMemberships.ProfileMembership) > 0 {
		id.membership = pick(config.MatchMembership, d.ProfileMemberships.ProfileMembership[0].MembershipID)
	}
	return id
}

// query is the getProfiles search for an identity. It sends only the filters whose server
// matching is at least as loose as sameProfile, so the search can never drop the profile the
// comparison would accept. Checked on UAT 2026-10-09: email (any case), birth date, ID
// number, city, postal code and country find the stored profile. Left to the comparison:
// street (the streetAddress filter found nothing for the joined address lines, which made a
// duplicate company), phone (compared by digits, so another format must still match) and
// membership (not verified on UAT).
func (id identity) query() ohip.ProfileQuery {
	return ohip.ProfileQuery{
		ProfileType: id.profileType, Name: id.name, GivenName: id.givenName,
		Email: id.email, BirthDate: id.birthDate, IDNumber: id.idNumber,
		City: id.city, PostalCode: id.postalCode, Country: id.country,
	}
}

// cloudProfile is the part of getProfile's profileDetails the comparison reads. Only these
// fields are decoded, so other response fields can never break the match.
type cloudProfile struct {
	ProfileType string `json:"profileType"`
	Company     *struct {
		CompanyName string `json:"companyName"`
	} `json:"company"`
	Customer *struct {
		PersonName []struct {
			Surname   string `json:"surname"`
			GivenName string `json:"givenName"`
			NameType  string `json:"nameType"`
		} `json:"personName"`
		BirthDate       string `json:"birthDate"`
		Identifications *struct {
			IdentificationInfo []struct {
				Identification struct {
					IDNumber string `json:"idNumber"`
				} `json:"identification"`
			} `json:"identificationInfo"`
		} `json:"identifications"`
	} `json:"customer"`
	Emails *struct {
		EmailInfo []struct {
			Email struct {
				EmailAddress string `json:"emailAddress"`
			} `json:"email"`
		} `json:"emailInfo"`
	} `json:"emails"`
	Telephones *struct {
		TelephoneInfo []struct {
			Telephone struct {
				PhoneNumber string `json:"phoneNumber"`
			} `json:"telephone"`
		} `json:"telephoneInfo"`
	} `json:"telephones"`
	Addresses *struct {
		AddressInfo []struct {
			Address struct {
				AddressLine []string `json:"addressLine"`
				CityName    string   `json:"cityName"`
				PostalCode  string   `json:"postalCode"`
				Country     *struct {
					Code string `json:"code"`
				} `json:"country"`
			} `json:"address"`
		} `json:"addressInfo"`
	} `json:"addresses"`
	ProfileMemberships *struct {
		ProfileMembership []struct {
			MembershipID string `json:"membershipId"`
		} `json:"profileMembership"`
	} `json:"profileMemberships"`
}

// sameProfile compares a V5 identity with a cloud profile (raw profileDetails).
func sameProfile(id identity, raw json.RawMessage) (bool, error) {
	var c cloudProfile
	if err := json.Unmarshal(raw, &c); err != nil {
		return false, err
	}
	if !eq(id.profileType, c.ProfileType) {
		return false, nil
	}
	var names [][2]string // surname/company, given name
	if c.Company != nil {
		names = append(names, [2]string{c.Company.CompanyName, ""})
	}
	var birth string
	var idNumbers []string
	if c.Customer != nil {
		for _, n := range c.Customer.PersonName {
			if n.NameType == "" || strings.EqualFold(n.NameType, "Primary") {
				names = append(names, [2]string{n.Surname, n.GivenName})
			}
		}
		birth = c.Customer.BirthDate
		if c.Customer.Identifications != nil {
			for _, i := range c.Customer.Identifications.IdentificationInfo {
				idNumbers = append(idNumbers, i.Identification.IDNumber)
			}
		}
	}
	if !anyOf(names, func(n [2]string) bool { return eq(id.name, n[0]) && eq(id.givenName, n[1]) }) {
		return false, nil
	}
	if !eq(id.birthDate, birth) || !contains(id.idNumber, idNumbers, eq) {
		return false, nil
	}
	var emails, phones, members []string
	if c.Emails != nil {
		for _, e := range c.Emails.EmailInfo {
			emails = append(emails, e.Email.EmailAddress)
		}
	}
	if c.Telephones != nil {
		for _, t := range c.Telephones.TelephoneInfo {
			phones = append(phones, t.Telephone.PhoneNumber)
		}
	}
	if c.ProfileMemberships != nil {
		for _, m := range c.ProfileMemberships.ProfileMembership {
			members = append(members, m.MembershipID)
		}
	}
	if !contains(id.email, emails, eq) || !contains(id.phone, phones, eqDigits) || !contains(id.membership, members, eq) {
		return false, nil
	}
	if id.street == "" && id.city == "" && id.postalCode == "" && id.country == "" {
		return true, nil
	}
	if c.Addresses == nil {
		return false, nil
	}
	for _, ai := range c.Addresses.AddressInfo {
		a := ai.Address
		country := ""
		if a.Country != nil {
			country = a.Country.Code
		}
		if eq(id.street, street(a.AddressLine)) && eq(id.city, a.CityName) && eq(id.postalCode, a.PostalCode) && eq(id.country, country) {
			return true, nil
		}
	}
	return false, nil
}

// eq: an empty V5 value is not compared; otherwise trimmed, spaces collapsed, case-insensitive.
func eq(v5, cloud string) bool {
	return v5 == "" || strings.EqualFold(norm(v5), norm(cloud))
}

// eqDigits compares phone numbers by their digits only.
func eqDigits(v5, cloud string) bool {
	return v5 == "" || digits(v5) == digits(cloud)
}

// contains: the V5 value is empty, or one cloud value equals it.
func contains(v5 string, cloud []string, same func(a, b string) bool) bool {
	return v5 == "" || anyOf(cloud, func(c string) bool { return same(v5, c) })
}

func anyOf[T any](xs []T, f func(T) bool) bool {
	for _, x := range xs {
		if f(x) {
			return true
		}
	}
	return false
}

func norm(s string) string { return strings.Join(strings.Fields(s), " ") }

func digits(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsDigit(r) {
			return r
		}
		return -1
	}, s)
}

// street joins the address lines into one comparable value.
func street(lines []string) string { return norm(strings.Join(lines, " ")) }
