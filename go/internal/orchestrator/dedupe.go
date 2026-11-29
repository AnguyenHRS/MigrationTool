package orchestrator

import (
	"encoding/json"
	"strings"
	"unicode"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/transform"
)

// Duplicate match (decisions.md 2026-10-09, amended 2026-11-13, phase 22a): a cloud profile is
// the same profile only when every identity field says the same on both sides. Values are
// taken from the create body, so they are the cloud codes and the cleaned values we would
// send. The comparison is strict in both directions: a field empty in V5 must be empty in the
// cloud, and the lists (e-mails, phones, addresses, memberships, ID documents) must hold the
// same values on both sides; so must the character UDFs (phase 49: name and value, the set of
// the create body against the cloud's). A value only in the cloud means another person: a wrong link
// cannot be undone (profiles are permanent), a duplicate can be merged by the hotel.

// identity is the comparable part of one profile. use says which fields take part (settings
// profileMatchFields); a field left out is neither searched nor compared.
type identity struct {
	use                                     map[string]bool
	profileType, name, givenName, birthDate string
	// The primary entry (or the first), for the search filters only.
	email, postalCode, country, idNumber string
	// Every entry of the create body, normalized (see the key functions), for the comparison.
	emails, phones, addresses, memberships, idNumbers []string
	udfs                                              []string // udfKey of each character UDF
	// Tie-break values (rank): not part of the match.
	title, language, nationality string
}

// identityOf extracts the fields listed in fields (settings profileMatchFields).
func identityOf(d *transform.ProfileDetails, fields []string) identity {
	id := identity{use: map[string]bool{}}
	for _, f := range fields {
		id.use[f] = true
	}
	pick := func(field string, v string) string {
		if id.use[field] {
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
			id.title = c.PersonName[0].NameTitle
		}
		id.language, id.nationality = c.Language, c.Nationality
		id.birthDate = pick(config.MatchBirthDate, c.BirthDate)
		if c.Identifications != nil && id.use[config.MatchIDNumber] {
			for i, info := range c.Identifications.IdentificationInfo {
				if i == 0 {
					id.idNumber = info.Identification.IDNumber
				}
				id.idNumbers = append(id.idNumbers, textKey(info.Identification.IDNumber))
			}
		}
	}
	if d.Emails != nil && id.use[config.MatchEmail] {
		if i := transform.PrimaryIndex(len(d.Emails.EmailInfo), func(i int) bool { return d.Emails.EmailInfo[i].Email.PrimaryInd }); i >= 0 {
			id.email = d.Emails.EmailInfo[i].Email.EmailAddress
		}
		for _, e := range d.Emails.EmailInfo {
			id.emails = append(id.emails, textKey(e.Email.EmailAddress))
		}
	}
	if d.Telephones != nil && id.use[config.MatchPhone] {
		for _, t := range d.Telephones.TelephoneInfo {
			id.phones = append(id.phones, digits(t.Telephone.PhoneNumber))
		}
	}
	if d.Addresses != nil && id.use[config.MatchAddress] {
		if i := transform.PrimaryIndex(len(d.Addresses.AddressInfo), func(i int) bool { return d.Addresses.AddressInfo[i].Address.PrimaryInd }); i >= 0 {
			a := d.Addresses.AddressInfo[i].Address
			id.postalCode = a.PostalCode
			if a.Country != nil {
				id.country = a.Country.Code
			}
		}
		for _, ai := range d.Addresses.AddressInfo {
			a, country := ai.Address, ""
			if a.Country != nil {
				country = a.Country.Code
			}
			id.addresses = append(id.addresses, addressKey(a.AddressLine, a.CityName, a.PostalCode, country))
		}
	}
	if d.ProfileMemberships != nil && id.use[config.MatchMembership] {
		for _, m := range d.ProfileMemberships.ProfileMembership {
			id.memberships = append(id.memberships, textKey(m.MembershipID))
		}
	}
	if d.UserDefinedFields != nil && id.use[config.MatchUDF] {
		for _, u := range d.UserDefinedFields.CharacterUDFs {
			id.udfs = append(id.udfs, udfKey(u.Name, u.Value))
		}
	}
	return id
}

// DuplicateQuery is the getProfiles search a post sends for a profile's create body b with the
// match fields of settings (profileMatchFields); false when b has no details. `probe search`
// times it with the post's own query, so the probe and the post cannot drift apart.
func DuplicateQuery(b *transform.ProfileBody, fields []string) (ohip.ProfileQuery, bool) {
	d := profileDetails(b)
	if d == nil {
		return ohip.ProfileQuery{}, false
	}
	return identityOf(d, fields).query(), true
}

// query is the getProfiles search for an identity. It sends only the filters whose server
// matching is at least as loose as sameProfile, so the search can never drop the profile the
// comparison would accept. Checked on UAT 2026-10-09: email (any case), birth date, ID
// number, city, postal code and country find the stored profile. Left to the comparison:
// street (the streetAddress filter found nothing for the joined address lines, which made a
// duplicate company), city (phase 37e: city with country made the search 5 to 20 times
// slower on PDXSIN-UAT, and one search timed out 4 times during a post; the address
// comparison still holds the city), phone (compared by digits, so another format must still
// match) and membership (not verified on UAT).
func (id identity) query() ohip.ProfileQuery {
	return ohip.ProfileQuery{
		ProfileType: id.profileType, Name: id.name, GivenName: id.givenName,
		Email: id.email, BirthDate: id.birthDate, IDNumber: id.idNumber,
		PostalCode: id.postalCode, Country: id.country,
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
			NameTitle string `json:"nameTitle"`
		} `json:"personName"`
		BirthDate       string `json:"birthDate"`
		Language        string `json:"language"`
		Nationality     string `json:"nationality"`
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
	UserDefinedFields *struct {
		CharacterUDFs []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"characterUDFs"`
	} `json:"userDefinedFields"`
}

// sameProfile compares a V5 identity with a cloud profile (raw profileDetails), strictly: see
// the rule at the top of the file.
func sameProfile(id identity, raw json.RawMessage) (bool, error) {
	var c cloudProfile
	if err := json.Unmarshal(raw, &c); err != nil {
		return false, err
	}
	if id.use[config.MatchProfileType] && !eq(id.profileType, c.ProfileType) {
		return false, nil
	}
	var names [][2]string // surname/company, given name
	if c.Company != nil {
		names = append(names, [2]string{c.Company.CompanyName, ""})
	}
	var birth string
	var idNumbers, emails, phones, addresses, members, udfs []string
	if c.Customer != nil {
		// Alternate names are not identity: only the primary name is compared.
		for _, n := range c.Customer.PersonName {
			if n.NameType == "" || strings.EqualFold(n.NameType, "Primary") {
				names = append(names, [2]string{n.Surname, n.GivenName})
			}
		}
		birth = c.Customer.BirthDate
		if c.Customer.Identifications != nil {
			for _, i := range c.Customer.Identifications.IdentificationInfo {
				idNumbers = append(idNumbers, textKey(i.Identification.IDNumber))
			}
		}
	}
	if id.use[config.MatchName] && !anyOf(names, func(n [2]string) bool {
		return eq(id.name, n[0]) && (!id.use[config.MatchGivenName] || eq(id.givenName, n[1]))
	}) {
		return false, nil
	}
	if id.use[config.MatchBirthDate] && !eq(id.birthDate, birth) {
		return false, nil
	}
	if c.Emails != nil {
		for _, e := range c.Emails.EmailInfo {
			emails = append(emails, textKey(e.Email.EmailAddress))
		}
	}
	if c.Telephones != nil {
		for _, t := range c.Telephones.TelephoneInfo {
			phones = append(phones, digits(t.Telephone.PhoneNumber))
		}
	}
	if c.ProfileMemberships != nil {
		for _, m := range c.ProfileMemberships.ProfileMembership {
			members = append(members, textKey(m.MembershipID))
		}
	}
	if c.Addresses != nil {
		for _, ai := range c.Addresses.AddressInfo {
			a, country := ai.Address, ""
			if a.Country != nil {
				country = a.Country.Code
			}
			addresses = append(addresses, addressKey(a.AddressLine, a.CityName, a.PostalCode, country))
		}
	}
	if c.UserDefinedFields != nil {
		for _, u := range c.UserDefinedFields.CharacterUDFs {
			udfs = append(udfs, udfKey(u.Name, u.Value))
		}
	}
	lists := []struct {
		field     string
		v5, cloud []string
	}{
		{config.MatchIDNumber, id.idNumbers, idNumbers},
		{config.MatchEmail, id.emails, emails},
		{config.MatchPhone, id.phones, phones},
		{config.MatchMembership, id.memberships, members},
		{config.MatchAddress, id.addresses, addresses},
		{config.MatchUDF, id.udfs, udfs},
	}
	for _, l := range lists {
		if id.use[l.field] && !sameSet(l.v5, l.cloud) {
			return false, nil
		}
	}
	return true, nil
}

// rank is the tie-break between cloud profiles that all match (decisions.md 2026-11-13): how
// many of title, language and nationality say the same as V5. Higher is closer.
func rank(id identity, raw json.RawMessage) int {
	var c cloudProfile
	if json.Unmarshal(raw, &c) != nil || c.Customer == nil {
		return 0
	}
	title := ""
	for _, n := range c.Customer.PersonName {
		if n.NameType == "" || strings.EqualFold(n.NameType, "Primary") {
			title = n.NameTitle
			break
		}
	}
	n := 0
	for _, pair := range [][2]string{{id.title, title}, {id.language, c.Customer.Language}, {id.nationality, c.Customer.Nationality}} {
		if eq(pair[0], pair[1]) {
			n++
		}
	}
	return n
}

// eq: trimmed, spaces collapsed, case-insensitive. Empty equals only empty.
func eq(v5, cloud string) bool {
	return strings.EqualFold(norm(v5), norm(cloud))
}

// textKey is the comparable form of an e-mail address, membership number or ID number.
func textKey(s string) string { return strings.ToLower(norm(s)) }

// udfKey is the comparable form of one character UDF: the name in capitals, the value trimmed
// with its case kept (as transform.ParseCloudProfile reads it for the update read-back). A UDF
// without a value gives "", which sameSet ignores.
func udfKey(name, value string) string {
	v := strings.TrimSpace(value)
	if v == "" {
		return ""
	}
	return strings.ToUpper(strings.TrimSpace(name)) + "=" + v
}

// addressKey is the comparable form of one address: the lines joined, city, postal code and
// country. An address with no value at all gives "".
func addressKey(lines []string, city, postalCode, country string) string {
	k := strings.ToLower(strings.Join([]string{street(lines), norm(city), norm(postalCode), norm(country)}, "|"))
	if k == "|||" {
		return ""
	}
	return k
}

// sameSet: both lists hold the same values; empty values and repeats do not count.
func sameSet(a, b []string) bool {
	set := func(xs []string) map[string]bool {
		m := map[string]bool{}
		for _, x := range xs {
			if x != "" {
				m[x] = true
			}
		}
		return m
	}
	x, y := set(a), set(b)
	if len(x) != len(y) {
		return false
	}
	for k := range x {
		if !y[k] {
			return false
		}
	}
	return true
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
