// Package oxi holds the OPERA V5 OXI XML structs and their parser.
//
// Values are kept as the raw strings of the export: converting dates, numbers and flags is
// the transformers' job (and validation reports what does not convert), so parsing never
// loses data. Tags use local names only; the parser checks the root namespace. Elements
// marked "not in samples" come from docs/reverse-engineering-report.md and have no sample in
// testdata/ yet.
//
// Field tags `mask:"card"` and `mask:"id"` drive masking (see mask.go).
package oxi

import "encoding/xml"

// Namespaces of the two root elements.
const (
	ProfileNS     = "profile.fidelio.5.0"
	ReservationNS = "reservation.fidelio.5.0"
)

// Profile is a V5 profile: the root of a profile file, and also embedded in reservations.
type Profile struct {
	XMLName             xml.Name `xml:"Profile"`
	ProfileType         string   `xml:"profileType,attr,omitempty"`
	Gender              string   `xml:"gender,attr,omitempty"`
	MultiProperty       string   `xml:"multiProperty,attr,omitempty"`
	MiniProfile         string   `xml:"miniProfile,attr,omitempty"`
	PseudoProfile       string   `xml:"pseudoProfile,attr,omitempty"`
	AnonymizationStatus string   `xml:"anonymizationStatus,attr,omitempty"`
	ReplaceAddress      string   `xml:"replaceAddress,attr,omitempty"`
	ProtectedBy         string   `xml:"protectedBy,attr,omitempty"` // CENTRAL in one export: read, not sent
	// Label is the OXI message number from <?Label hotel|PROFILE|<n>|...?> of a profile file; 0
	// when absent and for a copy inside a reservation or block. A run can hold several files of
	// one profile; the newest is posted (phase 59a).
	Label int64 `xml:"-"`

	CreatorCode            string           `xml:"creatorCode,omitempty"`
	CreatedDate            string           `xml:"createdDate,omitempty"`
	LastUpdaterCode        string           `xml:"lastUpdaterCode,omitempty"`
	LastUpdated            string           `xml:"lastUpdated,omitempty"`
	GenericName            string           `xml:"genericName,omitempty"`
	IndividualName         *IndividualName  `xml:"IndividualName"`
	DateOfBirth            string           `xml:"dateOfBirth,omitempty"`
	Nationality            string           `xml:"nationality,omitempty"`
	PrimaryLanguageID      string           `xml:"primaryLanguageID,omitempty"`
	VipStatus              string           `xml:"mfVipStatus,omitempty"`
	NameCode               string           `xml:"mfNameCode,omitempty"`
	CommissionPlanCode     string           `xml:"commissionPlanCode,omitempty"`
	CommissionCurrencyCode string           `xml:"mfCommissionCurrencyCode,omitempty"`
	PostalAddresses        []PostalAddress  `xml:"PostalAddresses>PostalAddress"`
	PhoneNumbers           []PhoneNumber    `xml:"PhoneNumbers>PhoneNumber"`
	ElectronicAddresses    []EAddress       `xml:"ElectronicAddresses>ElectronicAddress"`
	Documents              []Document       `xml:"Documents>Document"`
	AllDocuments           []Document       `xml:"AllDocuments>Document"`
	Memberships            []Membership     `xml:"Memberships>Membership"`
	CreditCards            []CreditCard     `xml:"CreditCards>CreditCard"`
	SpecialRequests        []ProfileRequest `xml:"SpecialRequests>SpecialRequest"`
	ResortSpecialRequests  []ProfileRequest `xml:"ResortSpecialRequests>SpecialRequest"`
	ResortCommissions      []Commission     `xml:"ResortCommissions>ResortCommission"`
	Keywords               []Keyword        `xml:"Keywords>Keyword"`
	Relationships          []Relationship   `xml:"Relationships>Relationship"`     // phase 17s: links to other profiles
	CorporatePosition      string           `xml:"corporatePosition,omitempty"`    // phase 17h: business title
	Occupation             string           `xml:"mfOccupation,omitempty"`         // phase 17h: profession
	PlaceOfBirth           string           `xml:"mfPlaceOfBirth,omitempty"`       // phase 17h
	NationalName           *NationalName    `xml:"mfNationalName"`                 // phase 17h: alternate name
	AlternateLanguage      string           `xml:"alternateLanguageIDs,omitempty"` // phase 17h
	BlacklistMessage       string           `xml:"mfBlacklistMessage,omitempty"`   // always R in the exports: not sent
	Comments               []ProfileComment `xml:"Comments>Comment"`
	NegotiatedRates        []NegotiatedRate `xml:"ResortNegotiatedRates>NegotiatedRate"` // phase 17g
	MfNegotiatedRates      []NegotiatedRate `xml:"mfNegotiatedRates>NegotiatedRate"`     // the same links again in every export
	PreferredRatePlanCodes []string         `xml:"preferredRatePlanCode"`                // the same rate codes again
	ResortComments         []ResortComment  `xml:"ResortComments>ResortComment"`         // the same comments per resort (phase 17f)
	Udfs                   []Udf            `xml:"Udfs>Udf"`
	Resort                 string           `xml:"mfResort,omitempty"`
	ResortProfileID        string           `xml:"mfResortProfileID,omitempty" mask:"id"`
	ARNumber               string           `xml:"mfARNumber,omitempty"`
	Blacklist              string           `xml:"mfBlacklist,omitempty"`
	AllowMail              string           `xml:"mfAllowMail,omitempty"`
	AllowEMail             string           `xml:"mfAllowEMail,omitempty"`
	GuestPriv              string           `xml:"mfGuestPriv,omitempty"`
	AllowPhone             string           `xml:"mfAllowPhone,omitempty"`
	AllowSMS               string           `xml:"mfAllowSMS,omitempty"`
	PrivacyOption          *PrivacyOption   `xml:"PrivacyOption"`
	ResortData             []ResortDatum    `xml:"ResortData>ResortDatum"`
	SfaAttachments         string           `xml:"sfaAttachments,omitempty"`
	ResortList             string           `xml:"ResortList,omitempty"`
	MultiResortEntities    []MultiResortEnt `xml:"MultiResortEntities>MultiResortEntity"`
	ResortARs              []ResortAR       `xml:"ResortARs>ResortAR"`
	// Phase 17q: department is sent (CONTACT profiles); the rest has no OHIP field and is
	// reported (decisions.md 2026-10-27).
	Department     string          `xml:"department,omitempty"`
	ContactFirst   string          `xml:"mfContactFirst,omitempty"`
	ContactLast    string          `xml:"mfContactLast,omitempty"`
	Certifications []Certification `xml:"ProfileCertifications>ProfileCertification"`
	ProfRouting    []ProfRouting   `xml:"ProfRoutingInstructions>ProfRoutingInstruction"`
}

// Certification is a V5 profile certification (type and number); not migrated.
type Certification struct {
	Type string `xml:"certificationType,attr,omitempty"`
	ID   string `xml:"certificationID,omitempty" mask:"id"`
}

// ProfRouting is a V5 profile routing instruction (a billing code per resort); migrated as a
// billing code of the profile (phase 31a).
type ProfRouting struct {
	RoutingCode  string `xml:"routingCode,attr,omitempty"`
	InactiveDate string `xml:"mfInactiveDate,attr,omitempty"`
	Resort       string `xml:"mfResort,omitempty"`
}

// IndividualName holds the person or company name. nameSur is the company name for
// CORPORATE, TRAVEL and GROUP profiles.
// NationalName is the V5 alternate (national) name: person parts and, on accounts, the
// company name.
type NationalName struct {
	NameLast    string `xml:"nameLast,omitempty"`
	NameFirst   string `xml:"nameFirst,omitempty"`
	NameTitle   string `xml:"nameTitle,omitempty"`
	Greeting    string `xml:"greeting,omitempty"`
	CompanyName string `xml:"companyName,omitempty"`
}

type IndividualName struct {
	NameSur     string `xml:"nameSur,omitempty"`
	NameFirst   string `xml:"nameFirst,omitempty"`
	NameMiddle  string `xml:"nameMiddle,omitempty"` // not in samples
	NamePrefix  string `xml:"namePrefix,omitempty"`
	NameTitle   string `xml:"nameTitle,omitempty"` // not in samples
	Name2       string `xml:"name2,omitempty"`
	Name3       string `xml:"name3,omitempty"` // not in samples; V5 NAME3, the third account name line
	NameOrdered string `xml:"nameOrdered,omitempty"`
	NameSuffix  string `xml:"nameSuffix,omitempty"` // 1, 2 or 3 in the exports: reported, not sent (OPERA drops it)
}

type PostalAddress struct {
	AddressType     string `xml:"addressType,attr,omitempty"`
	Address1        string `xml:"address1,omitempty"`
	Address2        string `xml:"address2,omitempty"`
	Address3        string `xml:"address3,omitempty"`
	Address4        string `xml:"address4,omitempty"` // not in samples
	City            string `xml:"city,omitempty"`
	PostalCode      string `xml:"postalCode,omitempty"`
	PostalCodeExt   string `xml:"postalCodeExt,omitempty"` // appended to postalCode (phase 17q)
	StateCode       string `xml:"stateCode,omitempty"`     // not in samples
	CountryCode     string `xml:"countryCode,omitempty"`
	PrimaryYN       string `xml:"mfPrimaryYN,omitempty"`
	AddressLanguage string `xml:"mfAddressLanguage,omitempty"`
	Cleansed        string `xml:"cleansed,omitempty"`
}

type PhoneNumber struct {
	PhoneNumberType string `xml:"phoneNumberType,attr,omitempty"`
	PhoneNumber     string `xml:"phoneNumber,omitempty" mask:"id"`
	PrimaryYN       string `xml:"mfPrimaryYN,omitempty"`
	Confirmation    string `xml:"confirmation,omitempty"`
}

type EAddress struct {
	ElectronicAddressType string `xml:"electronicAddressType,attr,omitempty"`
	EAddress              string `xml:"eAddress,omitempty"`
	PrimaryYN             string `xml:"mfPrimaryYN,omitempty"`
	Confirmation          string `xml:"confirmation,omitempty"`
}

type Document struct {
	DocNumber    string `xml:"docNumber,omitempty" mask:"id"`
	DocumentCode string `xml:"documentCode,omitempty"`
	PrimaryYN    string `xml:"mfPrimaryYN,omitempty"`
	Nationality  string `xml:"nationality,omitempty"`
	PlaceOfIssue string `xml:"placeOfIssue,omitempty"`
	CountryCode  string `xml:"countryCode,omitempty"`   // only on agents' guest documents: not sent
	Effective    string `xml:"effectiveDate,omitempty"` // likewise
	PlaceOfBirth string `xml:"mfPlaceOfBirth,omitempty"`
}

type Membership struct {
	ProgramCode      string `xml:"programCode,omitempty"`
	AccountID        string `xml:"accountID,omitempty" mask:"id"`
	LevelCode        string `xml:"levelCode,omitempty"`
	NameOnCard       string `xml:"nameOnCard,omitempty"`
	StartDate        string `xml:"startDate,omitempty"`
	ExpireDate       string `xml:"expireDate,omitempty"` // not in samples
	DisplaySequence  string `xml:"displaySequence,omitempty"`
	EnrolledAt       string `xml:"enrolledAt,omitempty"`
	EnrollmentSource string `xml:"enrollmentSource,omitempty"`
	PointIndicator   string `xml:"pointIndicator,omitempty"`
	InactiveDate     string `xml:"mfInactiveDate,attr,omitempty"` // inactive since (phase 17h)
	EnrollmentCode   string `xml:"enrollmentCode,omitempty"`      // no OPERA list to check: not sent
	MembershipStatus string `xml:"membershipStatus,omitempty"`    // MIGRATED in the exports: not sent
}

// CreditCard appears on profiles (CreditCards) and reservations (ResCreditCard).
// Number is always masked by the parser: X for every digit but the last 4.
type CreditCard struct {
	Code       string `xml:"creditCardCode,omitempty"`
	Number     string `xml:"creditCardNumber,omitempty" mask:"card"`
	Expire     string `xml:"creditCardExpire,omitempty"`
	HolderName string `xml:"creditCardHolderName,omitempty"`
	PrimaryYN  string `xml:"mfPrimaryYN,omitempty"`
}

// Last4 returns the last four digits of the (masked) number, or "" if it has fewer.
func (c CreditCard) Last4() string { return last4(c.Number) }

// ProfileRequest is a profile preference (SpecialRequests or ResortSpecialRequests).
type ProfileRequest struct {
	Type        string `xml:"mfSpecialRequestType,attr,omitempty"`
	Resort      string `xml:"mfResort,omitempty"`
	RequestCode string `xml:"requestCode,omitempty"`
	Comments    string `xml:"requestComments,omitempty"` // sent as the preference description (phase 17q)
}

type Commission struct {
	Resort       string `xml:"mfResort,omitempty"`
	PlanCode     string `xml:"commissionPlanCode,omitempty"`
	CurrencyCode string `xml:"mfCommissionCurrencyCode,omitempty"`
}

// NegotiatedRate links the profile to a rate code it may book (phase 17g); dates inclusive,
// an empty end is open.
type NegotiatedRate struct {
	Resort             string `xml:"mfResort,omitempty"`
	RateCode           string `xml:"rateCode,omitempty"`
	BeginDate          string `xml:"rateBeginDate,omitempty"`
	EndDate            string `xml:"rateEndDate,omitempty"`
	CommissionPlanCode string `xml:"commissionPlanCode,omitempty"`
}

// ProfileComment is a V5 profile note (phase 17f).
type ProfileComment struct {
	OriginatorCode string `xml:"commentOriginatorCode,omitempty"`
	GuestViewable  string `xml:"guestViewable,omitempty"`
	LastUpdated    string `xml:"lastUpdated,omitempty"`
	Text           string `xml:"commentStr,omitempty"`
	Type           string `xml:"commentType,omitempty"`
	Title          string `xml:"commentTitle,omitempty"`
}

type ResortComment struct {
	Resort  string         `xml:"mfResort,omitempty"` // V5 resort: only the profile's own resort's notes are sent (phase 48)
	Comment ProfileComment `xml:"Comment"`
}

type Keyword struct {
	Type            string `xml:"type,attr,omitempty"`
	Value           string `xml:"value,attr,omitempty"`
	Action          string `xml:"action,attr,omitempty"`
	AllowUserUpdate string `xml:"allowUserUpdate,attr,omitempty"` // V5 sync flag, not sent
}

// Udf is a user-defined field; its elements live in the udf.fidelio.2.0 and
// udfdefinition.fidelio.2.0 namespaces.
type Udf struct {
	Definition UdfDefinition `xml:"UdfDefinition"`
	Value      string        `xml:"udfValue,omitempty"`
}

// UdfDefinition names the V5 column. Reservation UDFs also carry module="RESERVATION",
// read only so that validate does not report it as data left behind.
type UdfDefinition struct {
	Module        string `xml:"module,attr,omitempty"`
	PmsTableName  string `xml:"pmsTableName,omitempty"`
	PmsColumnName string `xml:"pmsColumnName,omitempty"`
}

type PrivacyOption struct {
	AllowMail           string `xml:"mfAllowMail,omitempty"`
	AllowEMail          string `xml:"mfAllowEMail,omitempty"`
	AllowPhone          string `xml:"mfAllowPhone,omitempty"`
	AllowSMS            string `xml:"mfAllowSMS,omitempty"`
	AllowHistory        string `xml:"mfAllowHistory,omitempty"`
	AllowMarketResearch string `xml:"mfAllowMarketResearch,omitempty"`
	AllowThirdParty     string `xml:"mfAllowThirdParty,omitempty"`
}

type ResortDatum struct {
	Resort         string `xml:"mfResort,omitempty"`
	ARNumber       string `xml:"mfARNumber,omitempty"`
	SfaAttachments string `xml:"sfaAttachments,omitempty"`
	PaymentMethod  string `xml:"paymentMethod,omitempty"` // AR agents' default: not migrated (phase 17q)
}

type MultiResortEnt struct {
	Included string `xml:"included,attr,omitempty"`
	Entity   string `xml:"entity,omitempty"`
}

type ResortAR struct {
	Resort   string `xml:"mfResort,omitempty"`
	ARNumber string `xml:"mfARNumber,omitempty"`
}
