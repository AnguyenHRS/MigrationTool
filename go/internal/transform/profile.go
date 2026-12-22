package transform

import (
	"errors"
	"fmt"
	"net/mail"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/emailcheck"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/oxi"
)

// ProfileOptions are the inputs of Profile besides the XML.
type ProfileOptions struct {
	Resolver            Resolver
	HotelID             string         // target hotel: requestForHotel / registeredProperty
	Location            *time.Location // hotel time zone for createDateTime; nil = UTC
	LastNameAllCapitals bool
	// ARAddressType, when set, adds a copy of the primary address with this cloud address
	// type to profiles with an AR number: OPERA creates an AR account only on an address of
	// its AR type (FOF00291), and V5 has none. "" = AR accounts off.
	ARAddressType string
	// BusinessDate (YYYY-MM-DD) is the hotel's cloud business date, "" offline. A membership
	// that expires more than a year after it is an error: OPERA Cloud refuses it (CRM01371).
	BusinessDate string
	// CommissionBankAccount is the hotel's cloud bank account ID sent with every commission
	// account (setting commissionBankAccount, phase 17m); "" = commissions are not sent.
	CommissionBankAccount string
	// V5IDKeywordType, when set, adds the keyword {type, mfResortProfileID} to the profile's
	// keywords (setting v5IdKeywordType, phase 22b): the V5 ID stamp the duplicate search finds
	// first. "" = no stamp.
	V5IDKeywordType string
	// DefaultLanguage (cloud code, setting defaultLanguage, phase 23i) is sent for a person's
	// or an address's language that is empty in V5: OPERA Cloud refuses a profile without one
	// (known bug 1). "" = such a language is an error. A V5 language is never replaced.
	DefaultLanguage string
}

// Mapping file names (without .json) used by the profile transformer.
const (
	mapLanguage      = "LanguageMappings"
	mapVIP           = "VipStatusesMapping"
	mapAddressType   = "AddressTypesMapping"
	mapPhone         = "PhoneMappings"
	mapEmail         = "EmailTypesMapping"
	mapIDType        = "IdentificationTypesMapping"
	mapMemberType    = "MembershipTypesMapping"
	mapMemberLevel   = "MembershipLevelsMapping"
	mapPreference    = "HotelPreferencesMapping"
	mapPrefGroup     = "HotelPreferencesGroupMapping"   // V5 type -> group (decisions.md 2026-10-23)
	mapPrefToGroup   = "HotelPreferencesToGroupMapping" // V5 code -> group, for a code that changes group
	mapCommission    = "ComissionCodesMapping"          // sic: the original file name
	mapKeywordType   = "KeywordTypesMapping"            // optional (decisions.md 2026-10-27)
	mapCommentProf   = "CommentTypeProfileMapping"      // profile note types (phase 17f)
	mapRestrictionRs = "ProfileRestrictionReasonsMapping"
)

// companyNameMax is the maxLength of companyName, companyName2 and companyName3 in crm.json.
const companyNameMax = 40

// personNameMax is the maxLength of surname, givenName, middleName and namePrefix in
// crm.json personNameType (nameTitle allows 80, so a prefix used as title always fits).
const personNameMax = 40

// CONTACT and WHOLESALER: decisions.md 2026-10-16. A contact is a person (postProfile), a
// wholesaler a sales account (postCompanyProfile, companyProfileType Source).
var profileTypes = map[string]string{
	"GUEST": "Guest", "CORPORATE": "Company", "TRAVEL": "Agent", "GROUP": "Group",
	"CONTACT": "Contact", "WHOLESALER": "Source",
}

// IndividualProfile reports whether a V5 profile type is a person (guest or contact), whose
// name is a person name, rather than a sales account.
func IndividualProfile(v5Type string) bool {
	switch strings.ToUpper(trim(v5Type)) {
	case "GUEST", "CONTACT":
		return true
	}
	return false
}

// Profile builds the create body for one V5 profile. Guests become a postProfile body,
// companies, agents and groups a postCompanyProfile body (companyDetails), as the original
// tool posted them. Problems list every value that could not be converted; such values are
// left out of the body, never sent empty. The body is nil only when the profile type is
// unknown.
func Profile(p *oxi.Profile, opt ProfileOptions) (*ProfileBody, []Problem) {
	b := &builder{res: opt.Resolver, loc: opt.Location, lastNameCaps: opt.LastNameAllCapitals, defaultLanguage: trim(opt.DefaultLanguage)}
	pt, ok := profileTypes[strings.ToUpper(trim(p.ProfileType))]
	if !ok {
		b.ps.add(SeverityError, "Profile/@profileType", trim(p.ProfileType), "unknown profile type")
		return nil, b.ps
	}
	d := &ProfileDetails{ProfileType: pt, StatusCode: "Active"}
	person := IndividualProfile(p.ProfileType) // guest or contact: a customer with a person name
	var commission *CommissionAccount          // accounts only (phase 17m)

	name := p.IndividualName
	if name == nil {
		name = &oxi.IndividualName{} // known bug 3: a missing section is reported, not a crash
	}
	if person {
		d.Customer = b.customer(p, name)
		if dept := b.textField("department", p.Department, 20); dept != "" {
			d.Customer.CompanyInfo = &CompanyInfo{Department: dept} // phase 17q
		}
		d.RequestForHotel = opt.HotelID
		d.MarkAsRecentlyAccessed = ptr(true)
		b.privacy(p, d)
	} else {
		d.Company = b.company(name)
		d.Company.BusinessTitle = b.textField("corporatePosition", p.CorporatePosition, 80)
		if p.NationalName != nil {
			d.Company.AlternateName = b.nameLine("mfNationalName/companyName", p.NationalName.CompanyName, SeverityWarning)
		}
		// An unmapped alternate language is left out with a warning: it must not block the account.
		d.Company.AlternateLanguage = b.code(mapLanguage, "alternateLanguageIDs", p.AlternateLanguage, SeverityWarning)
		if n := max(len(p.Documents), len(p.AllDocuments)); n > 0 { // the two lists repeat each other
			// V5 keeps guests' passports on agents (up to 309 on one); they are not the account's (user decision).
			b.ps.add(SeverityWarning, "Documents/Document", "", fmt.Sprintf("%d identity document(s) on an account profile are not migrated (guests' documents)", n))
		}
		d.RegisteredProperty = opt.HotelID
		d.CommissionInfoList = b.commissions(p)
		commission = b.commissionAccount(d.CommissionInfoList, opt)
	}

	b.notMigrated(p, person)

	d.CreatorID = trim(p.CreatorCode)
	d.CreateDateTime = b.dateTime("createdDate", p.CreatedDate)
	d.Addresses = b.addresses(p.PostalAddresses)
	if opt.ARAddressType != "" && ARNumber(p) != "" {
		d.Addresses = b.arAddress(d.Addresses, opt.ARAddressType, opt.Resolver)
	}
	d.Telephones, d.URLs = b.phones(p.PhoneNumbers)
	d.Emails = b.emails(p.ElectronicAddresses, p.PhoneNumbers)
	d.ProfileMemberships = b.memberships(p.Memberships, opt.BusinessDate)
	d.ProfileRestrictions = b.restriction(p.Blacklist)
	d.UserDefinedFields = b.udfs(p.Udfs)
	keywords := b.keywords(p.Keywords)
	if opt.V5IDKeywordType != "" {
		keywords = b.stamp(keywords, opt.V5IDKeywordType, trim(p.ResortProfileID), opt.Resolver)
	}
	prefs := b.preferences(p)
	negotiated := b.negotiatedRates(p, opt.BusinessDate, nil)
	links := b.relationships(p)
	routing := b.profileRouting(p.ProfRouting, p.Resort)
	d.Comments = b.profileComments(p, opt.HotelID)

	if person {
		return &ProfileBody{ProfileDetails: d, Keywords: keywords, NegotiatedRates: negotiated, Preferences: prefs, Relationships: links, Routing: routing}, b.ps
	}
	return &ProfileBody{CompanyDetails: d, Keywords: keywords, NegotiatedRates: negotiated, Preferences: prefs, Relationships: links, CommissionAccount: commission, Routing: routing}, b.ps
}

// builder holds what the conversion helpers need and collects problems while one body is
// built. The profile and reservation transformers share it.
type builder struct {
	res          Resolver
	loc          *time.Location // hotel time zone; nil = UTC
	lastNameCaps bool
	// defaultLanguage is ProfileOptions.DefaultLanguage (phase 23i).
	defaultLanguage string
	ps              problems
}

// code resolves a V5 code; an empty V5 value gives "" without a problem (nothing to send),
// any other failure gives "" and a problem of the given severity.
func (b *builder) code(file, field, v5, severity string) string {
	v5 = trim(v5)
	if v5 == "" {
		return ""
	}
	c, err := b.res.Code(file, v5)
	if err != nil {
		return b.codeProblem(file, field, v5, severity, err)
	}
	return c
}

// codeProblem reports a code that did not resolve and returns "": nothing is sent.
func (b *builder) codeProblem(file, field, v5, severity string, err error) string {
	// An excluded code (mapping.Excluded, phase 29f) is left out on purpose: nothing sent,
	// nothing reported. A mapping row to a real cloud code still wins (resolved before).
	if !errors.Is(err, mapping.ErrUnmapped) || !mapping.IsExcluded(file, v5) {
		b.ps.add(severity, field, v5, err.Error())
	}
	return ""
}

// language resolves a person's or an address's language. A V5 language goes through
// LanguageMappings (unmapped = error) and is never replaced; an empty one gets the setting
// defaultLanguage with a warning, and is an error while the setting is not set or not in the
// cloud catalogue: never an empty value sent (known bug 1).
func (b *builder) language(field, v5 string) string {
	if trim(v5) != "" {
		return b.code(mapLanguage, field, v5, SeverityError)
	}
	code := b.defaultLanguage
	if code == "" {
		b.ps.add(SeverityError, field, "", "no language in V5 and the setting defaultLanguage is not set")
		return ""
	}
	if inCloud := b.inCloud(mapLanguage); inCloud != nil && !inCloud(code) {
		b.ps.add(SeverityError, field, code, "defaultLanguage is not in the cloud catalogue")
		return ""
	}
	b.ps.add(SeverityWarning, field, code, "no language in V5: defaultLanguage "+code+" is sent")
	return code
}

func (b *builder) customer(p *oxi.Profile, n *oxi.IndividualName) *Customer {
	surname := trim(n.NameSur)
	if surname == "" {
		b.ps.add(SeverityError, "IndividualName/nameSur", "", "guest has no surname")
	}
	if b.lastNameCaps {
		surname = strings.ToUpper(surname)
	}
	prefix := trim(n.NamePrefix)
	title := trim(n.NameTitle)
	if title == "" {
		title = prefix // the original tool sent the prefix as title too
	}
	if trim(n.Name2) != "" || trim(n.Name3) != "" {
		// NAME2/NAME3 belong to sales accounts; a guest profile has no such field.
		b.ps.add(SeverityWarning, "IndividualName/name2", "", "name2/name3 on a guest profile are not migrated")
	}
	c := &Customer{
		BirthDate: b.date("dateOfBirth", p.DateOfBirth),
		Gender:    b.gender(p.Gender),
		Language:  b.language("primaryLanguageID", p.PrimaryLanguageID),
		// Nationality is an ISO country code in both systems; no mapping file exists for it.
		Nationality: trim(p.Nationality),
		PersonName: []PersonName{{
			// OHIP rejects an over-long name part (report, error 9); the guest cannot be
			// created without it, so all but the prefix are errors.
			GivenName:  b.personName("IndividualName/nameFirst", n.NameFirst, SeverityError),
			MiddleName: b.personName("IndividualName/nameMiddle", n.NameMiddle, SeverityError),
			NamePrefix: b.personName("IndividualName/namePrefix", prefix, SeverityWarning),
			NameTitle:  title,
			NameType:   "Primary",
			Surname:    b.personName("IndividualName/nameSur", surname, SeverityError),
		}},
		VipStatus: b.code(mapVIP, "mfVipStatus", p.VipStatus, SeverityError),
	}
	// OPERA Cloud stores neither of these on a guest create (UAT 2026-10-27: businessTitle not
	// returned, nameSuffix "2" stored empty), so they are reported, not sent (user decision).
	if v := trim(n.NameSuffix); v != "" {
		b.ps.add(SeverityWarning, "IndividualName/nameSuffix", v, "name suffix code not migrated (OPERA Cloud does not store the V5 code): set the suffix by hand")
	}
	if trim(p.CorporatePosition) != "" {
		b.ps.add(SeverityWarning, "corporatePosition", "", "business title not migrated (OPERA Cloud does not store it on a guest through OHIP): add it by hand")
	}
	c.Profession = b.textField("mfOccupation", p.Occupation, 80)
	c.BirthPlace = b.textField("mfPlaceOfBirth", birthPlace(p), 80)
	if alt := b.alternateName(p.NationalName); alt != nil {
		c.PersonName = append(c.PersonName, *alt)
	}
	c.Identifications = b.identifications(p)
	return c
}

// birthPlace is the profile's V5 place of birth, else the one on its primary document, else
// on its first document that has one.
func birthPlace(p *oxi.Profile) string {
	if v := trim(p.PlaceOfBirth); v != "" {
		return v
	}
	docs := append(append([]oxi.Document{}, p.Documents...), p.AllDocuments...)
	for _, d := range docs {
		if yes(d.PrimaryYN) && trim(d.PlaceOfBirth) != "" {
			return trim(d.PlaceOfBirth)
		}
	}
	for _, d := range docs {
		if trim(d.PlaceOfBirth) != "" {
			return trim(d.PlaceOfBirth)
		}
	}
	return ""
}

// alternateName is the V5 national name as a second personName (nameType Alternate), nil
// when it has no surname and no given name.
func (b *builder) alternateName(nn *oxi.NationalName) *PersonName {
	if nn == nil || (trim(nn.NameLast) == "" && trim(nn.NameFirst) == "") {
		return nil
	}
	return &PersonName{
		EnvelopeGreeting: b.textField("mfNationalName/greeting", nn.Greeting, 80),
		GivenName:        b.personName("mfNationalName/nameFirst", nn.NameFirst, SeverityWarning),
		NameTitle:        b.personName("mfNationalName/nameTitle", nn.NameTitle, SeverityWarning),
		NameType:         "Alternate",
		Surname:          b.personName("mfNationalName/nameLast", nn.NameLast, SeverityWarning),
	}
}

// textField returns a free-text value, or "" with a warning when it is longer than OHIP takes.
func (b *builder) textField(field, v string, max int) string {
	v = trim(v)
	if utf8.RuneCountInString(v) > max {
		b.ps.add(SeverityWarning, field, "", fmt.Sprintf("over %d characters, left out", max))
		return ""
	}
	return v
}

func (b *builder) gender(v string) string {
	switch strings.ToUpper(trim(v)) {
	case "":
		return ""
	case "M":
		return "Male"
	case "F":
		return "Female"
	case "U", "UNKNOWN":
		return "Unknown"
	}
	b.ps.add(SeverityWarning, "Profile/@gender", trim(v), "unknown gender, left out")
	return ""
}

// company maps the V5 account name lines NAME, NAME2, NAME3 straight to companyName,
// companyName2, companyName3 (Name1-3 of a sales account in OPERA Cloud). They are overflow
// lines in the same character set, not alternateName, which is for non-western scripts.
func (b *builder) company(n *oxi.IndividualName) *Company {
	c := &Company{
		CompanyName:  b.nameLine("IndividualName/nameSur", n.NameSur, SeverityError),
		CompanyName2: b.nameLine("IndividualName/name2", n.Name2, SeverityWarning),
		CompanyName3: b.nameLine("IndividualName/name3", n.Name3, SeverityWarning),
	}
	if trim(n.NameSur) == "" {
		b.ps.add(SeverityError, "IndividualName/nameSur", "", "company has no name")
	}
	return c
}

// personName returns one part of a guest name, or "" with a problem when it is too long.
func (b *builder) personName(field, v, severity string) string {
	v = trim(v)
	if utf8.RuneCountInString(v) > personNameMax {
		b.ps.add(severity, field, "", fmt.Sprintf("over %d characters, left out", personNameMax))
		return ""
	}
	return v
}

// nameLine returns one account name line, or "" with a problem when OHIP would reject it.
func (b *builder) nameLine(field, v, severity string) string {
	v = trim(v)
	if utf8.RuneCountInString(v) > companyNameMax {
		b.ps.add(severity, field, "", fmt.Sprintf("over %d characters, left out", companyNameMax))
		return ""
	}
	return v
}

// identifications takes Documents, or AllDocuments when the export has only those.
func (b *builder) identifications(p *oxi.Profile) *Identifications {
	docs, path := p.Documents, "Documents/Document"
	if len(docs) == 0 {
		docs, path = p.AllDocuments, "AllDocuments/Document"
	}
	var out []IdentificationInfo
	for i, d := range docs {
		num := trim(d.DocNumber)
		if num == "" {
			continue
		}
		out = append(out, IdentificationInfo{Identification{
			IDNumber:    num,
			IDType:      b.code(mapIDType, fmt.Sprintf("%s[%d]/documentCode", path, i+1), d.DocumentCode, SeverityError),
			IssuedPlace: b.textField(fmt.Sprintf("%s[%d]/placeOfIssue", path, i+1), d.PlaceOfIssue, 80),
		}})
	}
	if len(out) == 0 {
		return nil
	}
	return &Identifications{IdentificationInfo: out}
}

// privacy fills privacyInfo, mailingActions and markForHistory from PrivacyOption, falling
// back to the top-level mfAllow* flags when the export has no PrivacyOption.
func (b *builder) privacy(p *oxi.Profile, d *ProfileDetails) {
	po := p.PrivacyOption
	if po == nil {
		po = &oxi.PrivacyOption{AllowMail: p.AllowMail, AllowEMail: p.AllowEMail, AllowPhone: p.AllowPhone, AllowSMS: p.AllowSMS}
	}
	d.PrivacyInfo = &PrivacyInfo{
		AllowEmail:         b.flag("PrivacyOption/mfAllowEMail", po.AllowEMail),
		AllowPhone:         b.flag("PrivacyOption/mfAllowPhone", po.AllowPhone),
		AllowSMS:           b.flag("PrivacyOption/mfAllowSMS", po.AllowSMS),
		InfoFromThirdParty: b.flag("PrivacyOption/mfAllowThirdParty", po.AllowThirdParty),
	}
	if trim(po.AllowMarketResearch) != "" {
		d.PrivacyInfo.OptInMarketResearch = ptr(b.flag("PrivacyOption/mfAllowMarketResearch", po.AllowMarketResearch))
	}
	d.MailingActions = &MailingActions{Active: b.flag("PrivacyOption/mfAllowMail", po.AllowMail)}
	d.MarkForHistory = ptr(b.flag("PrivacyOption/mfAllowHistory", po.AllowHistory))
}

// notMigrated reports the V5 profile data OPERA Cloud has no place for (user decisions,
// decisions.md 2026-10-27), so it is visibly left out instead of silently. Profile routing is
// migrated since phase 31a (profileRouting).
func (b *builder) notMigrated(p *oxi.Profile, person bool) {
	if trim(p.ContactFirst) != "" || trim(p.ContactLast) != "" {
		// The name itself stays out of the report (a person's name).
		b.ps.add(SeverityWarning, "mfContactFirst", "", "contact name not migrated (no field on the profile); add a contact profile in OPERA Cloud if needed")
	}
	if !person && trim(p.Department) != "" {
		b.ps.add(SeverityWarning, "department", trim(p.Department), "department on an account profile not migrated (no field)")
	}
	if n := len(p.Certifications); n > 0 {
		b.ps.add(SeverityWarning, "ProfileCertifications/ProfileCertification", "", fmt.Sprintf("%d certification(s) not migrated (no matching OPERA Cloud field)", n))
	}
	for i, r := range p.ResortData {
		if pm := trim(r.PaymentMethod); pm != "" {
			b.ps.add(SeverityWarning, fmt.Sprintf("ResortData/ResortDatum[%d]/paymentMethod", i+1), pm, "default payment method of the account not migrated (no verified field)")
		}
	}
}

// postalCode is the V5 postal code with its extension appended as <code>-<ext> (ZIP+4 style;
// OHIP has no extension field, decisions.md 2026-10-27). An extension without a code, or a
// result longer than OHIP's 15 characters, keeps the code alone with a warning.
func (b *builder) postalCode(f string, a oxi.PostalAddress) string {
	code, ext := trim(a.PostalCode), trim(a.PostalCodeExt)
	switch {
	case ext == "":
		return code
	case code == "":
		b.ps.add(SeverityWarning, f+"/postalCodeExt", ext, "postal code extension without a postal code: not migrated")
		return code
	case len(code)+1+len(ext) > 15:
		b.ps.add(SeverityWarning, f+"/postalCodeExt", ext, "postal code with its extension is longer than 15 characters: the extension is not migrated")
		return code
	}
	return code + "-" + ext
}

func (b *builder) addresses(in []oxi.PostalAddress) *Addresses {
	var out []AddressInfo
	for i, a := range in {
		f := fmt.Sprintf("PostalAddresses/PostalAddress[%d]", i+1)
		addr := Address{
			CityName:   trim(a.City),
			Language:   b.language(f+"/mfAddressLanguage", a.AddressLanguage),
			PostalCode: b.postalCode(f, a),
			PrimaryInd: yes(a.PrimaryYN),
			State:      trim(a.StateCode),
			Type:       b.code(mapAddressType, f+"/@addressType", a.AddressType, SeverityError),
		}
		// Empty lines are dropped, never sent as null (the original kept nulls in the array).
		for _, l := range []string{a.Address1, a.Address2, a.Address3, a.Address4} {
			if l = trim(l); l != "" {
				addr.AddressLine = append(addr.AddressLine, l)
			}
		}
		if cc := trim(a.CountryCode); cc != "" {
			addr.Country = &Country{Code: cc, Value: cc}
		}
		out = append(out, AddressInfo{addr})
	}
	if len(out) == 0 {
		return nil
	}
	return &Addresses{AddressInfo: out}
}

// arAddress appends a copy of the primary address with the AR address type (not primary),
// for the AR account to point at.
func (b *builder) arAddress(in *Addresses, arType string, r Resolver) *Addresses {
	const field = "mfARNumber"
	if r.Catalogue != nil && r.Catalogue.Len(catalogue.ListAddressTypes) > 0 && !r.Catalogue.Has(catalogue.ListAddressTypes, arType) {
		b.ps.add(SeverityError, field, arType, "setting arAddressType: address type not in the cloud catalogue")
		return in
	}
	if in == nil {
		b.ps.add(SeverityWarning, field, "", "profile has an AR number but no address; the post adds a placeholder AR address for its AR account (setting missingARAddressText), to complete in OPERA Cloud")
		return in
	}
	for _, ai := range in.AddressInfo {
		if ai.Address.Type == arType {
			return in // V5 already has one
		}
	}
	i := PrimaryIndex(len(in.AddressInfo), func(i int) bool { return in.AddressInfo[i].Address.PrimaryInd })
	ar := in.AddressInfo[i].Address
	ar.AddressLine = append([]string(nil), ar.AddressLine...)
	ar.Type, ar.PrimaryInd = arType, false
	return &Addresses{AddressInfo: append(append([]AddressInfo(nil), in.AddressInfo...), AddressInfo{ar})}
}

// phones splits PhoneNumbers into telephones and, for the WEB type, web addresses: V5 keeps
// the home page among the phone numbers, OPERA Cloud has a URL list for it.
func (b *builder) phones(in []oxi.PhoneNumber) (*Telephones, *URLs) {
	var tel []TelephoneInfo
	var urls []URLInfo
	for i, ph := range in {
		num := trim(ph.PhoneNumber)
		if num == "" || emailPhone(ph) {
			continue // email-type entries go to emails
		}
		use := b.code(mapPhone, fmt.Sprintf("PhoneNumbers/PhoneNumber[%d]/@phoneNumberType", i+1), ph.PhoneNumberType, SeverityError)
		if use == "WEB" {
			urls = append(urls, URLInfo{URL{Type: "WEB", TypeDescription: "Web Page", Value: num}})
			continue
		}
		tech := "PHONE"
		if strings.Contains(use, "FAX") {
			tech = "FAX"
		}
		tel = append(tel, TelephoneInfo{Telephone{PhoneNumber: num, PhoneTechType: tech, PhoneUseType: use, PrimaryInd: yes(ph.PrimaryYN)}})
	}
	var t *Telephones
	var u *URLs
	if len(tel) > 0 {
		t = &Telephones{TelephoneInfo: tel}
	}
	if len(urls) > 0 {
		u = &URLs{URLInfo: urls}
	}
	return t, u
}

// emailPhone reports a V5 phone entry that holds an email address (type ALT_EMAIL in the
// test extract). OPERA Cloud refuses it as a phone (OPERAWS-CRM01461 on UAT), so it is sent
// as an email (decisions.md 2026-10-16).
func emailPhone(ph oxi.PhoneNumber) bool {
	return strings.Contains(strings.ToUpper(trim(ph.PhoneNumberType)), "EMAIL")
}

// emails takes the electronic addresses and the email-type phone entries. The email type of a
// phone entry is its V5 phone type, resolved through EmailTypesMapping like any email type.
func (b *builder) emails(in []oxi.EAddress, phones []oxi.PhoneNumber) *Emails {
	type entry struct {
		f, field string // field prefix for problems, field of the type
		e        oxi.EAddress
	}
	var all []entry
	for i, e := range in {
		f := fmt.Sprintf("ElectronicAddresses/ElectronicAddress[%d]", i+1)
		all = append(all, entry{f + "/eAddress", f + "/@electronicAddressType", e})
	}
	for i, ph := range phones {
		if emailPhone(ph) {
			f := fmt.Sprintf("PhoneNumbers/PhoneNumber[%d]", i+1)
			all = append(all, entry{f + "/phoneNumber", f + "/@phoneNumberType",
				oxi.EAddress{ElectronicAddressType: ph.PhoneNumberType, EAddress: ph.PhoneNumber, PrimaryYN: ph.PrimaryYN}})
		}
	}
	var out []EmailInfo
	for _, en := range all {
		e := en.e
		addr := trim(e.EAddress)
		if addr == "" {
			continue
		}
		// ParseAddress also accepts "Name <a@b>"; OHIP wants the bare address only.
		if parsed, err := mail.ParseAddress(addr); err != nil || parsed.Address != addr {
			// OHIP rejects it (report, error 9); the address itself is PII, so not in Code.
			b.ps.add(SeverityWarning, en.f, "", "invalid email address, left out"+emailAdvice(addr))
			continue
		}
		// Accepted by the parser but not by RFC 5321/5322 (phase 37g): still sent, the user
		// may fix the export (e-mail check, AI assistant).
		if p := emailcheck.Check(addr); p != nil {
			b.ps.add(SeverityWarning, en.f, "", "e-mail not valid (RFC 5321/5322), sent as it is"+emailAdvice(addr))
		} else if r := emailcheck.Fix(addr); r.Hint != "" {
			b.ps.add(SeverityWarning, en.f, "", "e-mail domain may be misspelt, sent as it is: "+r.Hint)
		}
		out = append(out, EmailInfo{Email{
			EmailAddress: addr,
			PrimaryInd:   yes(e.PrimaryYN),
			Type:         b.code(mapEmail, en.field, e.ElectronicAddressType, SeverityError),
		}})
	}
	if len(out) == 0 {
		return nil
	}
	return &Emails{EmailInfo: out}
}

// emailAdvice says why an address is not valid and, when it can be repaired safely, the
// repaired address partly shown (first character and domain): the full address is PII.
func emailAdvice(addr string) string {
	r := emailcheck.Fix(addr)
	if r.Problems == nil {
		return ""
	}
	out := ": " + strings.Join(r.Problems, "; ")
	if r.Fixed != "" {
		out += "; fix: " + emailcheck.Partly(r.Fixed)
	}
	if len(r.Others) > 0 {
		out += fmt.Sprintf(" (%d more address(es) in the field)", len(r.Others))
	}
	if r.Hint != "" {
		out += "; " + r.Hint
	}
	return out
}

// memberships go into the create body, so nothing is re-posted later (known bug 4).
func (b *builder) memberships(in []oxi.Membership, businessDate string) *ProfileMemberships {
	var out []Membership
	for i, m := range in {
		f := fmt.Sprintf("Memberships/Membership[%d]", i+1)
		if trim(m.ProgramCode) == "" {
			b.ps.add(SeverityError, f+"/programCode", "", "membership has no program code, left out")
			continue
		}
		typ := b.code(mapMemberType, f+"/programCode", m.ProgramCode, SeverityError)
		// The level is looked up even when the type does not resolve, so an unmapped level is
		// reported (and listed by mapping codes) at once, not only after the type is fixed.
		level := b.code(mapMemberLevel, f+"/levelCode", m.LevelCode, SeverityError)
		if typ == "" {
			continue
		}
		if trim(m.LevelCode) == "" {
			// OHIP answers "Membership Level must be specified" (report, error 6).
			b.ps.add(SeverityError, f+"/levelCode", "", "membership has no level")
		} else if levels, known := b.res.MembershipLevels(typ); known && level != "" && !slices.Contains(levels, level) {
			// Levels belong to a membership type; one of another type passes the plain list
			// but OPERA Cloud refuses it (CRM00076, UAT profile 1652218, 2026-10-23).
			allowed := "it has no levels"
			if len(levels) > 0 {
				allowed = "use one of " + strings.Join(levels, ", ")
			}
			b.ps.add(SeverityError, f+"/levelCode", m.LevelCode, "level "+level+" does not exist for membership type "+typ+
				" in OPERA Cloud (CRM00076); map the V5 level in MembershipLevelsMapping: "+allowed)
		}
		expire := b.date(f+"/expireDate", m.ExpireDate)
		if bd, err := time.Parse(time.DateOnly, businessDate); err == nil && expire != "" && expire > bd.AddDate(1, 0, 0).Format(time.DateOnly) {
			// V5 writes 9999-12-31 for "never expires"; OPERA Cloud answers "Expiration Date should
			// not exceed 1 year(s)" (CRM01371, UAT 2026-10-23). User decision: an error, not sent.
			b.ps.add(SeverityError, f+"/expireDate", expire, "OPERA Cloud refuses a membership expiry more than 1 year after the business date "+businessDate+
				" (CRM01371); fix the membership in V5 or the export")
		}
		inactive := false
		if d := b.date(f+"/@mfInactiveDate", firstN(trim(m.InactiveDate), 10)); d != "" && (businessDate == "" || d <= businessDate) {
			inactive = true // inactive in V5 since d (user decision)
		}
		out = append(out, Membership{
			ExpireDate:      expire,
			Inactive:        inactive,
			MembershipID:    trim(m.AccountID),
			MembershipLevel: level,
			MembershipType:  typ,
			NameOnCard:      trim(m.NameOnCard),
			SignupDate:      b.date(f+"/startDate", m.StartDate),
		})
	}
	if len(out) == 0 {
		return nil
	}
	return &ProfileMemberships{ProfileMembership: out}
}

// preferences resolves the group from the V5 request type and the code from the request
// code. A code the catalogue lists in other groups only is an error: picking a group by the
// code alone is how the original sent preferences to the wrong group (known bug 5).
func (b *builder) preferences(p *oxi.Profile) []PreferenceGroup {
	type src struct {
		path string
		reqs []oxi.ProfileRequest
	}
	var groups []PreferenceGroup
	index := map[string]int{}    // group -> position in groups
	seen := map[[2]string]bool{} // group+code, to drop requests listed twice
	for _, s := range []src{{"SpecialRequests", p.SpecialRequests}, {"ResortSpecialRequests", p.ResortSpecialRequests}} {
		for i, r := range s.reqs {
			f := fmt.Sprintf("%s/SpecialRequest[%d]", s.path, i+1)
			if trim(r.RequestCode) == "" {
				continue
			}
			if trim(r.Type) == "" {
				b.ps.add(SeverityError, f+"/@mfSpecialRequestType", trim(r.RequestCode), "preference has no type, so no group")
				continue
			}
			group, code, ok := b.preference(f, r.Type, r.RequestCode)
			if !ok {
				continue
			}
			if seen[[2]string{group, code}] {
				// The second list repeats the first; keep a comment only the repeat has.
				for j, pr := range groups[index[group]].Preference {
					if pr.PreferenceValue == code && pr.Description == "" {
						groups[index[group]].Preference[j].Description = b.textField(f+"/requestComments", r.Comments, 2000)
					}
				}
				continue
			}
			seen[[2]string{group, code}] = true
			global, _ := b.preferenceGlobal(f+"/requestCode", group, code)
			at, ok := index[group]
			if !ok {
				at = len(groups)
				index[group] = at
				groups = append(groups, PreferenceGroup{PreferenceType: group})
			}
			groups[at].Preference = append(groups[at].Preference, Preference{Description: b.textField(f+"/requestComments", r.Comments, 2000),
				Global: global, PreferenceValue: code})
		}
	}
	if len(groups) == 0 {
		return nil // never an empty preference list (known bug 7)
	}
	return groups
}

// commissions reads ResortCommissions, or the top-level commission plan when there are none.
// An unmapped code (V5 "18%" with the empty ComissionCodesMapping) is left out with a
// warning, never sent as "" (known bug 1): the user chose to migrate agent profiles without
// commission until codes are mapped (decisions.md, 2026-10-09).
func (b *builder) commissions(p *oxi.Profile) []CommissionInfo {
	type comm struct{ field, plan, currency string }
	var in []comm
	for i, c := range p.ResortCommissions {
		in = append(in, comm{fmt.Sprintf("ResortCommissions/ResortCommission[%d]/commissionPlanCode", i+1), c.PlanCode, c.CurrencyCode})
	}
	if len(in) == 0 && trim(p.CommissionPlanCode) != "" {
		in = append(in, comm{"commissionPlanCode", p.CommissionPlanCode, p.CommissionCurrencyCode})
	}
	var out []CommissionInfo
	for _, c := range in {
		if code := b.code(mapCommission, c.field, c.plan, SeverityWarning); code != "" {
			out = append(out, CommissionInfo{CommissionCode: code, CurrencyCode: trim(c.currency)})
		}
	}
	return out
}

// restriction maps mfBlacklist to a restriction reason. An unmapped reason leaves the whole
// restriction out with a warning (user decision, phase 4a).
func (b *builder) restriction(v string) *ProfileRestrictions {
	if trim(v) == "" {
		return nil
	}
	reason, err := b.res.Code(mapRestrictionRs, trim(v))
	if err != nil {
		b.ps.add(SeverityWarning, "mfBlacklist", trim(v), "restriction not migrated: "+err.Error())
		return nil
	}
	return &ProfileRestrictions{Reason: reason, Restricted: true}
}

// profileComments sends the V5 profile notes (phase 17f; scope phase 48, user 2026-11-29): a
// Comment (no resort) is a global note, sent without hotelId; a ResortComment of the profile's
// own V5 resort (mfResort, the hotel the export was made for) is a local note with hotelId =
// the run's OPERA Cloud hotel. The V5 resort code is only compared with the export's own one,
// never with the cloud hotel ID (there is no V5 → OPERA Cloud hotel mapping). A ResortComment
// of another resort is left out with a warning; a profile without mfResort takes every
// ResortComment as its own, as profile routing does. A note in both lists (single-hotel
// exports repeat every note) is sent once, local, at the place of its Comment. The note type
// goes through CommentTypeProfileMapping; an unmapped type is an error, as for reservation
// comments (hard rule 1).
func (b *builder) profileComments(p *oxi.Profile, hotelID string) *ProfileComments {
	type src struct {
		field string
		c     oxi.ProfileComment
		local bool
	}
	key := func(c oxi.ProfileComment) [3]string {
		return [3]string{strings.ToUpper(trim(c.Type)), trim(c.Title), trim(c.Text)}
	}
	own := trim(p.Resort)
	var resort []src
	localKeys := map[[3]string]int{} // note -> index in resort
	for i, r := range p.ResortComments {
		field := fmt.Sprintf("ResortComments/ResortComment[%d]/Comment", i+1)
		if rr := trim(r.Resort); rr != "" && own != "" && !strings.EqualFold(rr, own) {
			if trim(r.Comment.Text) != "" {
				b.ps.add(SeverityWarning, field, trim(r.Comment.Type), "note of V5 resort "+rr+" not sent (the profile's resort is "+own+"); notes of another hotel go with that hotel's export")
			}
			continue
		}
		if _, ok := localKeys[key(r.Comment)]; !ok {
			localKeys[key(r.Comment)] = len(resort)
		}
		resort = append(resort, src{field, r.Comment, true})
	}
	// The order: Comments as in V5, each one replaced by its local copy when the resort has it;
	// then the resort notes no Comment has.
	var in []src
	used := map[int]bool{}
	for i, c := range p.Comments {
		if j, ok := localKeys[key(c)]; ok {
			in, used[j] = append(in, resort[j]), true
			continue
		}
		in = append(in, src{fmt.Sprintf("Comments/Comment[%d]", i+1), c, false})
	}
	for j, r := range resort {
		if !used[j] {
			in = append(in, r)
		}
	}
	var out []ProfileCommentInfo
	seen := map[[3]string]bool{}
	for _, s := range in {
		text, title, typ := trim(s.c.Text), trim(s.c.Title), trim(s.c.Type)
		k := key(s.c)
		if text == "" || seen[k] {
			continue
		}
		seen[k] = true
		code := b.code(mapCommentProf, s.field+"/commentType", typ, SeverityError)
		if code == "" {
			continue
		}
		n := NewProfileNote(code, title, text, "")
		if s.local {
			n.HotelID = hotelID
		}
		n.CreateDateTime = b.dateTime(s.field+"/lastUpdated", s.c.LastUpdated)
		n.CreatorID = trim(s.c.OriginatorCode)
		out = append(out, ProfileCommentInfo{Comment: n})
	}
	if len(out) == 0 {
		return nil
	}
	return &ProfileComments{CommentInfo: out}
}

// keywords resolves the V5 profile keywords for the putProfile sent after the create (OPERA
// Cloud drops keywords in the create body; phase 17e). The type goes through
// KeywordTypesMapping or the same code; an unmapped type leaves that keyword out with a warning
// and the profile is still posted, as for commission codes (decisions.md 2026-10-27).
func (b *builder) keywords(in []oxi.Keyword) []ProfileKeyword {
	var out []ProfileKeyword
	seen := map[ProfileKeyword]bool{}
	for i, k := range in {
		value := trim(k.Value)
		if value == "" {
			continue
		}
		typ := b.code(mapKeywordType, fmt.Sprintf("Keywords/Keyword[%d]/@type", i+1), k.Type, SeverityWarning)
		if kw := (ProfileKeyword{Type: typ, Value: value}); typ != "" && !seen[kw] {
			seen[kw] = true
			out = append(out, kw)
		}
	}
	return out
}

// stamp adds the V5 ID stamp (phase 22b) to the keywords, once. A type the cloud catalogue does
// not list is an error: the profile is not posted, so no profile is created without its stamp.
func (b *builder) stamp(in []ProfileKeyword, typ, v5ID string, r Resolver) []ProfileKeyword {
	const field = "mfResortProfileID"
	if v5ID == "" {
		return in
	}
	if r.Catalogue != nil && r.Catalogue.Len(catalogue.ListKeywordTypes) > 0 && !r.Catalogue.Has(catalogue.ListKeywordTypes, typ) {
		b.ps.add(SeverityError, field, typ, "setting v5IdKeywordType: keyword type "+typ+" is not in OPERA Cloud (create it, then Load OC Codes)")
		return in
	}
	kw := ProfileKeyword{Type: typ, Value: v5ID}
	for _, k := range in {
		if k == kw {
			return in
		}
	}
	return append(in, kw)
}

// udfs sends the character UDFs (UDFCnn). Numeric and date UDFs have not been seen in an
// export yet; they are reported instead of guessed.
func (b *builder) udfs(in []oxi.Udf) *UserDefinedFields {
	var out []UDF
	for i, u := range in {
		col, val := trim(u.Definition.PmsColumnName), trim(u.Value)
		if col == "" || val == "" {
			continue
		}
		if !strings.HasPrefix(strings.ToUpper(col), "UDFC") {
			b.ps.add(SeverityWarning, fmt.Sprintf("Udfs/Udf[%d]", i+1), col, "only character UDFs (UDFC) are migrated")
			continue
		}
		out = append(out, UDF{Name: col, Value: val})
	}
	if len(out) == 0 {
		return nil
	}
	return &UserDefinedFields{CharacterUDFs: out}
}

// V5 timestamps have no offset ("2017-05-05T17:29:34.000"); they are hotel local time.
var v5DateTimeLayouts = []string{"2006-01-02T15:04:05.000", "2006-01-02T15:04:05"}

func (b *builder) dateTime(field, v string) string {
	v = trim(v)
	if v == "" {
		return ""
	}
	loc := b.loc
	if loc == nil {
		loc = time.UTC
	}
	for _, layout := range v5DateTimeLayouts {
		if t, err := time.ParseInLocation(layout, v, loc); err == nil {
			return t.Format(time.RFC3339)
		}
	}
	b.ps.add(SeverityWarning, field, v, "not a date-time, left out")
	return ""
}

func (b *builder) date(field, v string) string {
	v = trim(v)
	if v == "" {
		return ""
	}
	if _, err := time.Parse(time.DateOnly, v); err != nil {
		b.ps.add(SeverityWarning, field, v, "not a date (YYYY-MM-DD), left out")
		return ""
	}
	return v
}

// flag reads a V5 yes/no value; anything else is reported and taken as false.
func (b *builder) flag(field, v string) bool {
	switch strings.ToUpper(trim(v)) {
	case "Y", "YES", "1", "TRUE":
		return true
	case "", "N", "NO", "0", "FALSE":
		return false
	}
	b.ps.add(SeverityWarning, field, trim(v), "not a yes/no value, taken as no")
	return false
}

func yes(v string) bool {
	switch strings.ToUpper(trim(v)) {
	case "Y", "YES", "1", "TRUE":
		return true
	}
	return false
}

func trim(s string) string { return strings.TrimSpace(s) }

func ptr[T any](v T) *T { return &v }

// preference resolves one V5 preference to its cloud group and code: an explicit pair in
// HotelPreferencesPairMapping first (a V5 code sent to another group than its type gives,
// decisions.md 2026-10-23), else the group from the V5 type and the code from its own file,
// checked against the cloud groups of the code. ok is false when it cannot be sent.
func (b *builder) preference(f, typ, v5 string) (group, code string, ok bool) {
	if group, code, found := b.preferencePair(f+"/requestCode", typ, v5); found {
		return group, code, group != ""
	}
	code = b.code(mapPreference, f+"/requestCode", v5, SeverityError)
	// A code that changes group says so in HotelPreferencesToGroupMapping; else the V5 type decides.
	group, moved := b.explicitCode(mapPrefToGroup, f+"/requestCode", trim(v5))
	if moved && group == "" {
		return "", "", false
	}
	if !moved {
		group = b.code(mapPrefGroup, f+"/@mfSpecialRequestType", typ, SeverityError)
	}
	if group == "" || code == "" || !b.preferenceGroupOK(f+"/requestCode", typ, v5, code, group) {
		return "", "", false
	}
	return group, code, true
}

// explicitCode resolves v5 with a file that holds exceptions only (the preference pair and
// ToGroup files): only an explicit entry counts, never the same code, as is or the default.
// found is false without one or without the file. An entry that cannot be sent (its cloud code
// is missing, or the V5 code is under two keys) is an error, returned as found with code "".
func (b *builder) explicitCode(file, field, v5 string) (code string, found bool) {
	res, err := b.res.Resolve(file, v5) // also lists the code for mapping codes
	f := b.res.Mapping.File(file)
	if f == nil {
		return "", false
	}
	if err != nil {
		listed, lerr := f.Resolve(v5, nil, false)
		if errors.Is(lerr, mapping.ErrAmbiguous) || (lerr == nil && listed.Rule == mapping.RuleExplicit) {
			b.ps.add(SeverityError, field, v5, err.Error())
			return "", true
		}
		return "", false
	}
	if res.Rule != mapping.RuleExplicit {
		return "", false
	}
	return res.Code, true
}

// preferencePair looks "TYPE|CODE" up in HotelPreferencesPairMapping (explicit pairs only);
// found with group "" is a pair that cannot be sent (an error).
func (b *builder) preferencePair(field, typ, v5 string) (group, code string, found bool) {
	key := catalogue.PreferencePair(trim(typ), trim(v5))
	pair, found := b.explicitCode(mapping.PreferencePairFile, field, key)
	if !found || pair == "" {
		return "", "", found
	}
	group, code, ok := strings.Cut(pair, "|")
	if !ok || group == "" || code == "" {
		b.ps.add(SeverityError, field, key, mapping.PreferencePairFile+".json: "+key+" is mapped to "+pair+", not GROUP|CODE")
		return "", "", true
	}
	return group, code, true
}

// preferenceGlobal is the global flag a preference is posted with: OPERA Cloud shows a profile
// preference only when it matches the code's configuration (user, 2026-11-23). An entry in
// HotelPreferencesGlobalMapping (Y or N over GROUP|CODE) wins; else the Global flag of the
// code's template preference in the catalogue. Not known = false (as before) with a warning,
// unless the catalogue holds no flags at all (an older snapshot): validate then says once to
// reload the cloud lists. known is false when neither gave the flag.
func (b *builder) preferenceGlobal(field, group, code string) (global, known bool) {
	key := catalogue.PreferencePair(group, code)
	if v, found := b.explicitCode(mapping.PreferenceGlobalFile, field, key); found {
		switch v {
		case "Y":
			return true, true
		case "N":
			return false, true
		case "": // the entry cannot be used, already reported as an error
			return false, false
		}
		b.ps.add(SeverityError, field, key, mapping.PreferenceGlobalFile+".json: "+key+" is under "+v+", want Y or N")
		return false, false
	}
	cat := b.res.Catalogue
	if cat == nil || !cat.PreferenceGlobalsLoaded() {
		return false, false
	}
	if global, known = cat.PreferenceGlobal(group, code); known {
		return global, true
	}
	b.ps.add(SeverityWarning, field, key, "OPERA Cloud's Global flag of preference "+key+" is not known (no template preference); sent as not global. To choose, list it under Y or N in "+mapping.PreferenceGlobalFile+".json")
	return false, false
}

// PreferenceGlobal is preferenceGlobal for Update missing data (profile-preference).
func PreferenceGlobal(res Resolver, group, code string) (global, known bool, ps []Problem) {
	b := &builder{res: res}
	global, known = b.preferenceGlobal("PREFERENCE", group, code)
	return global, known, b.ps
}

// preferenceGroupOK checks the group taken from the V5 request type against the cloud
// catalogue (known bug 5: a code in several groups landed in the wrong one, CRM11012).
// A code in another group is an error; a code in several groups, ours among them, is sent
// in ours with a warning so the hotel can confirm it. Without group data it passes.
func (b *builder) preferenceGroupOK(field, typ, v5, code, group string) bool {
	known := b.res.PreferenceGroups(code)
	switch {
	case len(known) == 0:
		return true
	case !contains(known, group):
		b.ps.add(SeverityError, field, trim(v5),
			fmt.Sprintf("preference %s is not in group %s (cloud groups: %s); to send it in another group, map %s in %s",
				code, group, strings.Join(known, ", "), catalogue.PreferencePair(trim(typ), trim(v5)), mapping.PreferencePairFile))
		return false
	case len(known) > 1:
		b.ps.add(SeverityWarning, field, trim(v5),
			fmt.Sprintf("preference %s is in several cloud groups (%s); sent in %s, from the V5 type", code, strings.Join(known, ", "), group))
	}
	return true
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
