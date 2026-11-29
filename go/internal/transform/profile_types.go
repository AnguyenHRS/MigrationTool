package transform

// OHIP CRM profile bodies. Only the fields we send are declared; their names were checked
// against docs/ohip-specs/property/v1/crm.json (profileType, companyProfileType) and
// TestProfileKeysInSpec keeps them honest.
//
// Fields are declared in sorted JSON-key order so encoding/json prints sorted keys
// (docs/cli-contract.md). Code and text fields use omitempty, so an unresolved code is left
// out rather than sent as "" (hard rule 1). Booleans that may legitimately be false have no
// omitempty.

// ProfileBody is the create body. Exactly one field is set: CompanyDetails for
// postCompanyProfile (company, agent, group), ProfileDetails for postProfile (guest).
type ProfileBody struct {
	CompanyDetails *ProfileDetails `json:"companyDetails,omitempty"`
	ProfileDetails *ProfileDetails `json:"profileDetails,omitempty"`
	// Keywords are added after the create with one putProfile (phase 17e): OPERA Cloud drops
	// keywords in the create body. Not part of the create body.
	Keywords []ProfileKeyword `json:"-"`
	// NegotiatedRates link the profile to rate plans with postNegotiatedRates after the rates
	// (phase 17g). Not part of the create body.
	NegotiatedRates []NegotiatedLink `json:"-"`
	// Preferences are added after the create with postPreference (phase 17r): OPERA Cloud drops
	// preferenceCollection in the create body (UAT 2026-10-27). Not part of the create body.
	Preferences []PreferenceGroup `json:"-"`
	// Relationships link the profile to other profiles with postProfileRelationship after all
	// profiles (phase 17s). Not part of the create body.
	Relationships []ProfileLink `json:"-"`
	// CommissionAccount is set on the account with setProfileCommissionAccount after the create
	// (phase 17m): OPERA Cloud drops commissionInfoList in the create body. Not part of it.
	CommissionAccount *CommissionAccount `json:"-"`
	// Routing is the profile's cloud billing codes, set with changeProfileCashieringDetails
	// after the create (phase 31a). Not part of the create body.
	Routing []string `json:"-"`
}

// ProfileKeyword is one resolved profile keyword: cloud keyword type and V5 value.
type ProfileKeyword struct {
	Type  string
	Value string
}

// KeywordsBody is the putProfile body that adds keywords, in the hotel's working shape
// (docs/ohip-templates/putProfile.jsonc): each keyword as keywordDetail.newKeyword with no
// "keyword" field, which would ask OPERA to change an existing keyword instead (UAT
// 2026-10-27). Nothing else of the profile is sent, and a partial PUT changed nothing else.
type KeywordsBody struct {
	ProfileDetails KeywordsDetails `json:"profileDetails"`
	ProfileIDList  []IDRef         `json:"profileIdList"`
}

type KeywordsDetails struct {
	Keywords   KeywordList `json:"keywords"`
	StatusCode string      `json:"statusCode"`
}

type KeywordList struct {
	Keyword []NewKeyword `json:"keyword"`
}

type NewKeyword struct {
	KeywordDetail NewKeywordDetail `json:"keywordDetail"`
	Type          string           `json:"type"`
}

type NewKeywordDetail struct {
	NewKeyword string `json:"newKeyword"`
}

// RemoveKeywordsBody is the putProfile body that removes keywords (phase 22c, UAT HRSSG
// 2026-11-13, docs/ohip-templates/putProfile.jsonc): each keyword as its type and current value
// with no keywordDetail. A body with keywordDetail.newKeyword "" answers 2xx and removes nothing.
type RemoveKeywordsBody struct {
	ProfileDetails RemoveKeywordsDetails `json:"profileDetails"`
	ProfileIDList  []IDRef               `json:"profileIdList"`
}

type RemoveKeywordsDetails struct {
	Keywords   RemoveKeywordList `json:"keywords"`
	StatusCode string            `json:"statusCode"`
}

type RemoveKeywordList struct {
	Keyword []OldKeyword `json:"keyword"`
}

type OldKeyword struct {
	Keyword string `json:"keyword"`
	Type    string `json:"type"`
}

// NewRemoveKeywordsBody builds the putProfile body removing ks from cloud profile profileID.
func NewRemoveKeywordsBody(profileID string, ks []ProfileKeyword) RemoveKeywordsBody {
	b := RemoveKeywordsBody{ProfileDetails: RemoveKeywordsDetails{StatusCode: "ACTIVE"}, ProfileIDList: []IDRef{{ID: profileID, Type: "Profile"}}}
	for _, k := range ks {
		b.ProfileDetails.Keywords.Keyword = append(b.ProfileDetails.Keywords.Keyword, OldKeyword{Keyword: k.Value, Type: k.Type})
	}
	return b
}

// NewKeywordsBody builds the putProfile body adding ks to cloud profile profileID.
func NewKeywordsBody(profileID string, ks []ProfileKeyword) KeywordsBody {
	b := KeywordsBody{ProfileDetails: KeywordsDetails{StatusCode: "ACTIVE"}, ProfileIDList: []IDRef{{ID: profileID, Type: "Profile"}}}
	for _, k := range ks {
		b.ProfileDetails.Keywords.Keyword = append(b.ProfileDetails.Keywords.Keyword, NewKeyword{KeywordDetail: NewKeywordDetail{NewKeyword: k.Value}, Type: k.Type})
	}
	return b
}

// Operation names the OHIP operation that takes this body.
func (b ProfileBody) Operation() string {
	if b.CompanyDetails != nil {
		return "postCompanyProfile"
	}
	return "postProfile"
}

// ProfileComments is profileType.comments (commentInfo with one comment each; phase 17f).
type ProfileComments struct {
	CommentInfo []ProfileCommentInfo `json:"commentInfo"`
}

type ProfileCommentInfo struct {
	Comment ProfileNote `json:"comment"`
}

// ProfileNote is crm.json commentType. On UAT every profile note type is internal and not
// overridable (InternalYn Y, OverrideInternal N), so internal true matches the type.
// The flags and hotelId (phase 48) are sent as the user's working request "Add Internal Notes"
// (docs/ohip-templates/putProfile.jsonc): internal true, confidential and overrideInternal
// false, text language "en". hotelId set = a local note of that hotel (a V5 ResortComment);
// left out = a global note (a V5 Comment). Pointers, so a note read from getProfile without
// them is sent back as it came.
type ProfileNote struct {
	CommentTitle     string      `json:"commentTitle,omitempty"`
	Confidential     *bool       `json:"confidential,omitempty"`
	CreateDateTime   string      `json:"createDateTime,omitempty"`
	CreatorID        string      `json:"creatorId,omitempty"`
	HotelID          string      `json:"hotelId,omitempty"`
	Internal         *bool       `json:"internal,omitempty"`
	OverrideInternal *bool       `json:"overrideInternal,omitempty"`
	Text             CommentText `json:"text"`
	Type             string      `json:"type"`
}

// ProfileDetails serves both profileType (guest) and companyProfileType (company); the
// transformer fills only the fields the type allows.
type ProfileDetails struct {
	Addresses              *Addresses           `json:"addresses,omitempty"`
	Comments               *ProfileComments     `json:"comments,omitempty"`
	CommissionInfoList     []CommissionInfo     `json:"commissionInfoList,omitempty"`
	Company                *Company             `json:"company,omitempty"`
	CreateDateTime         string               `json:"createDateTime,omitempty"`
	CreatorID              string               `json:"creatorId,omitempty"`
	Customer               *Customer            `json:"customer,omitempty"`
	Emails                 *Emails              `json:"emails,omitempty"`
	MailingActions         *MailingActions      `json:"mailingActions,omitempty"`
	MarkAsRecentlyAccessed *bool                `json:"markAsRecentlyAccessed,omitempty"`
	MarkForHistory         *bool                `json:"markForHistory,omitempty"`
	PrivacyInfo            *PrivacyInfo         `json:"privacyInfo,omitempty"`
	ProfileMemberships     *ProfileMemberships  `json:"profileMemberships,omitempty"`
	ProfileRestrictions    *ProfileRestrictions `json:"profileRestrictions,omitempty"`
	ProfileType            string               `json:"profileType"`
	RegisteredProperty     string               `json:"registeredProperty,omitempty"`
	RequestForHotel        string               `json:"requestForHotel,omitempty"`
	StatusCode             string               `json:"statusCode"`
	Telephones             *Telephones          `json:"telephones,omitempty"`
	URLs                   *URLs                `json:"uRLs,omitempty"`
	UserDefinedFields      *UserDefinedFields   `json:"userDefinedFields,omitempty"`
}

type Addresses struct {
	AddressInfo []AddressInfo `json:"addressInfo"`
}

type AddressInfo struct {
	Address Address `json:"address"`
}

type Address struct {
	AddressLine []string `json:"addressLine,omitempty"`
	CityName    string   `json:"cityName,omitempty"`
	Country     *Country `json:"country,omitempty"`
	Language    string   `json:"language,omitempty"`
	PostalCode  string   `json:"postalCode,omitempty"`
	PrimaryInd  bool     `json:"primaryInd"`
	State       string   `json:"state,omitempty"`
	Type        string   `json:"type,omitempty"`
}

type Country struct {
	Code  string `json:"code"`
	Value string `json:"value"`
}

type CommissionInfo struct {
	CommissionCode string `json:"commissionCode"`
	CurrencyCode   string `json:"currencyCode,omitempty"`
}

type Company struct {
	AlternateLanguage string `json:"alternateLanguage,omitempty"`
	AlternateName     string `json:"alternateName,omitempty"`
	BusinessTitle     string `json:"businessTitle,omitempty"`
	CompanyName       string `json:"companyName,omitempty"`
	CompanyName2      string `json:"companyName2,omitempty"`
	CompanyName3      string `json:"companyName3,omitempty"`
}

type Customer struct {
	BirthDate       string           `json:"birthDate,omitempty"`
	BirthPlace      string           `json:"birthPlace,omitempty"`
	CompanyInfo     *CompanyInfo     `json:"companyInfo,omitempty"`
	Gender          string           `json:"gender,omitempty"`
	Identifications *Identifications `json:"identifications,omitempty"`
	Language        string           `json:"language,omitempty"`
	Nationality     string           `json:"nationality,omitempty"`
	PersonName      []PersonName     `json:"personName"`
	Profession      string           `json:"profession,omitempty"`
	VipStatus       string           `json:"vipStatus,omitempty"`
}

// CompanyInfo is crm.json companyInfoType: a contact's department (phase 17q).
type CompanyInfo struct {
	Department string `json:"department,omitempty"`
}

type Identifications struct {
	IdentificationInfo []IdentificationInfo `json:"identificationInfo"`
}

type IdentificationInfo struct {
	Identification Identification `json:"identification"`
}

type Identification struct {
	IDNumber    string `json:"idNumber"`
	IDType      string `json:"idType,omitempty"`
	IssuedPlace string `json:"issuedPlace,omitempty"`
}

type PersonName struct {
	EnvelopeGreeting string `json:"envelopeGreeting,omitempty"`
	GivenName        string `json:"givenName,omitempty"`
	MiddleName       string `json:"middleName,omitempty"`
	NamePrefix       string `json:"namePrefix,omitempty"`
	NameTitle        string `json:"nameTitle,omitempty"`
	NameType         string `json:"nameType"`
	Surname          string `json:"surname,omitempty"`
}

type Emails struct {
	EmailInfo []EmailInfo `json:"emailInfo"`
}

type EmailInfo struct {
	Email Email `json:"email"`
}

type Email struct {
	EmailAddress string `json:"emailAddress"`
	PrimaryInd   bool   `json:"primaryInd"`
	Type         string `json:"type,omitempty"`
}

type MailingActions struct {
	Active bool `json:"active"`
}

// PreferencesBody is the postPreference body in Oracle's sample shape (Postman "post Preference
// (v0)"): one entry per cloud group, each preference with its value, description, global (the
// code's OPERA Cloud flag, decisions.md 2026-11-23) and the hotel; profileIdList and hotels as
// the sample sends them, an object and a string.
type PreferencesBody struct {
	PreferenceCollections []PreferenceCollectionEntry `json:"preferenceCollections"`
	ProfileIDList         IDRef                       `json:"profileIdList"`
}

type PreferenceCollectionEntry struct {
	Preference     []PreferenceItem `json:"preference"`
	PreferenceType string           `json:"preferenceType"`
}

type PreferenceItem struct {
	Description     string `json:"description,omitempty"`
	Global          bool   `json:"global"`
	Hotels          string `json:"hotels"`
	PreferenceValue string `json:"preferenceValue"`
}

// NewPreferencesBody is the postPreference body for groups (only the preferences to add).
func NewPreferencesBody(profileID, hotelID string, groups []PreferenceGroup) PreferencesBody {
	out := PreferencesBody{ProfileIDList: IDRef{ID: profileID, Type: "Profile"}}
	for _, g := range groups {
		e := PreferenceCollectionEntry{PreferenceType: g.PreferenceType}
		for _, p := range g.Preference {
			e.Preference = append(e.Preference, PreferenceItem{Description: p.Description, Global: p.Global, Hotels: hotelID, PreferenceValue: p.PreferenceValue})
		}
		out.PreferenceCollections = append(out.PreferenceCollections, e)
	}
	return out
}

// PreferenceGroup is one preferenceType entry: a cloud group and its preferences.
type PreferenceGroup struct {
	Preference     []Preference `json:"preference"`
	PreferenceType string       `json:"preferenceType"`
}

type Preference struct {
	Description string `json:"description,omitempty"` // V5 requestComments (phase 17q)
	// Global is the flag postPreference sends: OPERA Cloud's for the code, or the hotel's
	// override (decisions.md 2026-11-23). Not part of any golden body.
	Global          bool   `json:"-"`
	PreferenceValue string `json:"preferenceValue"`
}

type PrivacyInfo struct {
	AllowEmail               bool `json:"allowEmail"`
	AllowPhone               bool `json:"allowPhone"`
	AllowSMS                 bool `json:"allowSMS"`
	AutoEnrollLoyaltyProgram bool `json:"autoEnrollLoyaltyProgram"`
	InfoFromThirdParty       bool `json:"infoFromThirdParty"`
	// OptInMarketResearch is sent only when V5 has mfAllowMarketResearch (phase 17h).
	OptInMarketResearch *bool `json:"optInMarketResearch,omitempty"`
}

type ProfileMemberships struct {
	ProfileMembership []Membership `json:"profileMembership"`
}

type Membership struct {
	CentralSetup    bool   `json:"centralSetup"`
	ExpireDate      string `json:"expireDate,omitempty"`
	Inactive        bool   `json:"inactive"`
	MembershipID    string `json:"membershipId,omitempty"`
	MembershipLevel string `json:"membershipLevel,omitempty"`
	MembershipType  string `json:"membershipType"`
	NameOnCard      string `json:"nameOnCard,omitempty"`
	SignupDate      string `json:"signupDate,omitempty"`
}

type ProfileRestrictions struct {
	Reason     string `json:"reason,omitempty"`
	Restricted bool   `json:"restricted"`
}

type Telephones struct {
	TelephoneInfo []TelephoneInfo `json:"telephoneInfo"`
}

type TelephoneInfo struct {
	Telephone Telephone `json:"telephone"`
}

type Telephone struct {
	PhoneNumber   string `json:"phoneNumber"`
	PhoneTechType string `json:"phoneTechType"`
	PhoneUseType  string `json:"phoneUseType,omitempty"`
	PrimaryInd    bool   `json:"primaryInd"`
}

type URLs struct {
	URLInfo []URLInfo `json:"uRLInfo"`
}

type URLInfo struct {
	URL URL `json:"url"`
}

type URL struct {
	Type            string `json:"type"`
	TypeDescription string `json:"typeDescription,omitempty"`
	Value           string `json:"value"`
}

type UserDefinedFields struct {
	CharacterUDFs []UDF `json:"characterUDFs"`
}

type UDF struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}
