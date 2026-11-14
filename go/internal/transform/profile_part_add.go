package transform

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Adding one address, phone or preference to a profile already in OPERA Cloud (phase 24e,
// Update missing data). The address body is the collection's "Profile | Add AR Address"; the
// phone is added with putProfile telephones as Oracle's sample "Put Profile -> add phone and
// email" (user, 2026-11-14: the collection's POST /profiles/{id}/telephones is in no OHIP spec);
// a preference is the migration's postPreference (NewPreferencesBody, phase 17r).

// ResolvePreference resolves a V5 preference (special request type + code) to its cloud group
// and code exactly as the migration does (pair file, ToGroup file, group from the type, checked
// against the catalogue's groups: known bug 5). ok is false when it cannot be sent; ps says why.
func ResolvePreference(res Resolver, typ, v5 string) (group, code string, ok bool, ps []Problem) {
	b := &builder{res: res}
	group, code, ok = b.preference("PREFERENCE", typ, v5)
	return group, code, ok, b.ps
}

// ResolveLanguage resolves an address language as the migration does (phase 23i): a V5 language
// through LanguageMappings, an empty one = defaultLanguage (a warning), never "".
func ResolveLanguage(res Resolver, defaultLanguage, v5 string) (string, []Problem) {
	b := &builder{res: res, defaultLanguage: defaultLanguage}
	code := b.language("LANGUAGE", v5)
	return code, b.ps
}

// ProfilePartAddBody is the putProfile body that adds one address or one phone, nothing else of
// the profile (putProfile is a delta). Fields in sorted key order.
type ProfilePartAddBody struct {
	ProfileDetails ProfilePartAddDetails `json:"profileDetails"`
	ProfileIDList  []TypedID             `json:"profileIdList"`
}

type ProfilePartAddDetails struct {
	Addresses          *AddressAddList `json:"addresses,omitempty"`
	RegisteredProperty string          `json:"registeredProperty,omitempty"`
	Telephones         *PhoneAddList   `json:"telephones,omitempty"`
}

type AddressAddList struct {
	AddressInfo []AddressAddInfo `json:"addressInfo"`
}

type AddressAddInfo struct {
	Address AddressAdd `json:"address"`
}

// AddressAdd is an address as the collection sends it: country as {value}, empty lines and
// fields left out (never "").
type AddressAdd struct {
	AddressLine []string    `json:"addressLine,omitempty"`
	CityName    string      `json:"cityName,omitempty"`
	Country     *CountryAdd `json:"country,omitempty"`
	Language    string      `json:"language,omitempty"`
	PostalCode  string      `json:"postalCode,omitempty"`
	PrimaryInd  bool        `json:"primaryInd"`
	State       string      `json:"state,omitempty"`
	Type        string      `json:"type"`
}

type CountryAdd struct {
	Value string `json:"value"`
}

type PhoneAddList struct {
	TelephoneInfo []PhoneAddInfo `json:"telephoneInfo"`
}

type PhoneAddInfo struct {
	Telephone PhoneAdd `json:"telephone"`
}

// PhoneAdd is crm.json telephoneType as Oracle's sample sends it (no id = a new phone).
type PhoneAdd struct {
	Extension     string `json:"extension,omitempty"`
	PhoneNumber   string `json:"phoneNumber"`
	PhoneTechType string `json:"phoneTechType"`
	PhoneUseType  string `json:"phoneUseType"`
	PrimaryInd    bool   `json:"primaryInd"`
}

func profilePart(profileID string, d ProfilePartAddDetails) ProfilePartAddBody {
	return ProfilePartAddBody{ProfileDetails: d, ProfileIDList: []TypedID{{ID: profileID, Type: "Profile"}}}
}

// NewAddressAddBody adds one address; registeredProperty is the hotel, as the collection sends.
func NewAddressAddBody(profileID, hotelID string, a AddressAdd) ProfilePartAddBody {
	var lines []string
	for _, l := range a.AddressLine {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	a.AddressLine = lines
	return profilePart(profileID, ProfilePartAddDetails{Addresses: &AddressAddList{AddressInfo: []AddressAddInfo{{Address: a}}}, RegisteredProperty: hotelID})
}

// NewPhoneAddBody adds one phone.
func NewPhoneAddBody(profileID string, p PhoneAdd) ProfilePartAddBody {
	return profilePart(profileID, ProfilePartAddDetails{Telephones: &PhoneAddList{TelephoneInfo: []PhoneAddInfo{{Telephone: p}}}})
}

// AddressAddKey is the content key of an address: type, lines, city and postal code as the
// profile update compares them (19b; the country is left out, the cloud may answer a name).
func AddressAddKey(a AddressAdd) string {
	return addressKey(Address{Type: a.Type}) + "|" + addressContent(Address{AddressLine: a.AddressLine, CityName: a.CityName, PostalCode: a.PostalCode})
}

// PhoneAddKey is the content key of a phone: tech and use type, and the digits.
func PhoneAddKey(p PhoneAdd) string {
	t := Telephone{PhoneNumber: p.PhoneNumber, PhoneTechType: p.PhoneTechType, PhoneUseType: p.PhoneUseType}
	return phoneKey(t) + "|" + phoneContent(t)
}

// CloudContact is one address or phone of a cloud profile: id, content key, kind of type and
// whether it is the primary one.
type CloudContact struct {
	ID, Key, Type string
	Primary       bool
}

// CloudContacts are the addresses and phones of a cloud profile.
type CloudContacts struct{ Addresses, Phones []CloudContact }

// ParseCloudContacts reads the addresses and phones of getProfile's profileDetails
// (ohip.Client.ProfileForUpdate) with their keys as AddressAddKey and PhoneAddKey build them.
func ParseCloudContacts(raw json.RawMessage) (CloudContacts, error) {
	var d cloudDetails
	if err := json.Unmarshal(raw, &d); err != nil {
		return CloudContacts{}, fmt.Errorf("profileDetails: %w", err)
	}
	var out CloudContacts
	for _, a := range d.Addresses.AddressInfo {
		out.Addresses = append(out.Addresses, CloudContact{ID: a.ID, Key: addressKey(a.Address) + "|" + addressContent(a.Address), Type: a.Address.Type, Primary: a.Address.PrimaryInd})
	}
	for _, t := range d.Telephones.TelephoneInfo {
		out.Phones = append(out.Phones, CloudContact{ID: t.ID, Key: phoneKey(t.Telephone) + "|" + phoneContent(t.Telephone), Type: t.Telephone.PhoneUseType, Primary: t.Telephone.PrimaryInd})
	}
	return out, nil
}
