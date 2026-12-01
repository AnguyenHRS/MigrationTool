package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// The profile fields of phase 24e: address, phone and preference. Decisions (user, 2026-11-14):
// a phone is added with putProfile telephones (the collection's POST /profiles/{id}/telephones
// is in no OHIP spec); a preference needs PREFERENCE_TYPE (the V5 type gives the group, known
// bug 5); PRIMARY_YN Y while the profile already has a primary one of that kind is Differs
// (the primary is never changed); an address of a type the profile has with other content is
// added (addresses and phones are lists).

// ProfilePartCloud is what the profile fields need from OPERA Cloud (*ohip.Client).
type ProfilePartCloud interface {
	ProfileForUpdate(ctx context.Context, id string) (json.RawMessage, error)
	UpdateProfile(ctx context.Context, profileID string, body []byte) error
	ProfilePreferences(ctx context.Context, profileID string) ([]ohip.ProfilePreference, error)
	AddProfilePreferences(ctx context.Context, profileID string, body []byte) error
}

func profileCloud(cloud any) (ProfilePartCloud, error) {
	c, ok := cloud.(ProfilePartCloud)
	if !ok {
		return nil, errors.New("the client cannot read or change profiles")
	}
	return c, nil
}

var nameIDColumn = Column{Name: "NAME_ID", Required: true, Aliases: []string{"V5_PROFILE_ID", "PROFILE_ID"}, Example: "29464",
	Help: "V5 profile ID (NAME_ID); the OPERA Cloud profile is the one the migration posted it to"}

// yesNo reads a Y/N column: Y = true, N or empty = false, anything else an error.
func yesNo(column, v string) (bool, error) {
	switch strings.ToUpper(v) {
	case "Y":
		return true, nil
	case "", "N":
		return false, nil
	}
	return false, fmt.Errorf("%s is %q: Y, N or empty", column, v)
}

// hasError reports whether a resolution has an error problem.
func hasError(ps []transform.Problem) bool {
	for _, p := range ps {
		if p.Severity == transform.SeverityError {
			return true
		}
	}
	return false
}

// firstError is the first error problem of a resolution, for the line's message.
func firstError(ps []transform.Problem) (code, msg string) {
	for _, p := range ps {
		if p.Severity == transform.SeverityError {
			return p.Code, p.Problem
		}
	}
	return "", "cannot be resolved"
}

// contactItems turns cloud addresses or phones into items, plus one marker item for the primary
// one (Slot primary, Value its id): a line asking for primary meets it as Differs.
func contactItems(cs []transform.CloudContact, kind string) []CloudItem {
	var out []CloudItem
	for _, c := range cs {
		out = append(out, CloudItem{ID: c.ID, Key: c.Key})
		if c.Primary {
			out = append(out, CloudItem{Key: "primary:" + kind + ":" + c.ID, Slot: "primary-" + kind, Value: kind + " id " + c.ID + " (" + c.Type + ")"})
		}
	}
	return out
}

func putProfileRequest(id string, b any) (Request, error) {
	raw, err := json.Marshal(b)
	if err != nil {
		return Request{}, err
	}
	return Request{Method: "PUT", Operation: "putProfile", Path: "/crm/v1/profiles/" + id, Body: raw}, nil
}

func readContacts(ctx context.Context, cloud any, id string) (transform.CloudContacts, error) {
	c, err := profileCloud(cloud)
	if err != nil {
		return transform.CloudContacts{}, err
	}
	raw, err := c.ProfileForUpdate(ctx, id)
	if err != nil {
		return transform.CloudContacts{}, err
	}
	return transform.ParseCloudContacts(raw)
}

func sendPutProfile(ctx context.Context, cloud any, id string, body []byte) error {
	c, err := profileCloud(cloud)
	if err != nil {
		return err
	}
	return c.UpdateProfile(ctx, id, body)
}

// --- Profile address ---

const mapAddressType = "AddressTypesMapping"

// ProfileAddress adds one address per CSV line, in the collection's shape.
var ProfileAddress = Field{
	Name: "profile-address", Title: "Profile address", Group: "Profile",
	Entity: store.EntityProfile, Operation: "putProfile",
	Columns: []Column{
		nameIDColumn,
		{Name: "ADDRESS_TYPE", Required: true, Mapping: mapAddressType + ".json", Example: "HOME", Help: "V5 address type, mapped to the OPERA Cloud address type"},
		{Name: "ADDRESS1", Required: true, Example: "12 Orchard Road", Help: "first address line"},
		{Name: "ADDRESS2", Example: "#05-01", Help: "second address line; may be empty"},
		{Name: "ADDRESS3", Example: "", Help: "third address line; may be empty"},
		{Name: "CITY", Example: "Singapore", Help: "city"},
		{Name: "ZIP_CODE", Example: "238841", Help: "postal code"},
		{Name: "STATE", Example: "", Help: "state code; may be empty"},
		{Name: "COUNTRY", Example: "SG", Help: "country code, sent as in V5"},
		{Name: "LANGUAGE", Mapping: "LanguageMappings.json", Example: "E", Help: "V5 language; empty = the setting defaultLanguage"},
		{Name: "PRIMARY_YN", Example: "N", Help: "Y = primary address (only when the profile has none), N or empty = not"},
	},
	Parse: func(env Env, row csvin.Row) (Item, string, error) {
		v5Type := row.Get("ADDRESS_TYPE")
		if v5Type == "" {
			return Item{}, "", errors.New("ADDRESS_TYPE is empty")
		}
		if row.Get("ADDRESS1") == "" {
			return Item{}, "", errors.New("ADDRESS1 is empty")
		}
		for col, max := range map[string]int{"ADDRESS1": 80, "ADDRESS2": 80, "ADDRESS3": 80, "CITY": 40, "ZIP_CODE": 15, "STATE": 20, "COUNTRY": 20} {
			if utf8.RuneCountInString(row.Get(col)) > max {
				return Item{}, "", fmt.Errorf("%s holds at most %d characters", col, max)
			}
		}
		primary, err := yesNo("PRIMARY_YN", row.Get("PRIMARY_YN"))
		if err != nil {
			return Item{}, row.Get("PRIMARY_YN"), err
		}
		typ, err := env.Resolver.Code(mapAddressType, v5Type)
		if err != nil {
			return Item{}, v5Type, fmt.Errorf("ADDRESS_TYPE: %w", err)
		}
		def := ""
		if env.Settings.DefaultLanguage != nil {
			def = *env.Settings.DefaultLanguage
		}
		lang, ps := transform.ResolveLanguage(env.Resolver, def, row.Get("LANGUAGE"))
		if lang == "" {
			code, msg := firstError(ps)
			return Item{}, code, errors.New("LANGUAGE: " + msg)
		}
		a := transform.AddressAdd{
			AddressLine: []string{row.Get("ADDRESS1"), row.Get("ADDRESS2"), row.Get("ADDRESS3")},
			CityName:    row.Get("CITY"), Language: lang, PostalCode: row.Get("ZIP_CODE"), PrimaryInd: primary,
			State: row.Get("STATE"), Type: typ,
		}
		if c := strings.ToUpper(row.Get("COUNTRY")); c != "" {
			a.Country = &transform.CountryAdd{Value: c}
		}
		it := Item{Key: transform.AddressAddKey(a), Label: typ, Data: a}
		if row.Get("LANGUAGE") == "" {
			it.Label += ", language " + lang + " (defaultLanguage)"
		}
		if primary {
			it.Slot, it.Value, it.Label = "primary-address", "primary", it.Label+", primary"
		}
		return it, "", nil
	},
	Read: func(ctx context.Context, cloud any, id string) ([]CloudItem, error) {
		c, err := readContacts(ctx, cloud, id)
		return contactItems(c.Addresses, "address"), err
	},
	Body: func(env Env, id string, it Item) (Request, error) {
		a, ok := it.Data.(transform.AddressAdd)
		if !ok {
			return Request{}, errors.New("profile-address: no address on this line")
		}
		return putProfileRequest(id, transform.NewAddressAddBody(id, env.HotelID, a))
	},
	Send: sendPutProfile,
}

// --- Profile phone ---

const mapPhone = "PhoneMappings"

// ProfilePhone adds one phone per CSV line with putProfile telephones.
var ProfilePhone = Field{
	Name: "profile-phone", Title: "Profile phone", Group: "Profile",
	Entity: store.EntityProfile, Operation: "putProfile",
	Columns: []Column{
		nameIDColumn,
		{Name: "PHONE_TECH_TYPE", Example: "PHONE", Help: "PHONE or FAX; empty = FAX when the use type is a fax, else PHONE"},
		{Name: "PHONE_USE_TYPE", Required: true, Mapping: mapPhone + ".json", Example: "BUSINESS", Help: "V5 phone type, mapped to the OPERA Cloud phone use type"},
		{Name: "PHONE_NUMBER", Required: true, Example: "+65 6123 4567", Help: "the number"},
		{Name: "PHONE_EXT", Example: "204", Help: "extension; may be empty"},
		{Name: "PRIMARY_YN", Example: "N", Help: "Y = primary phone (only when the profile has none), N or empty = not"},
	},
	Parse: func(env Env, row csvin.Row) (Item, string, error) {
		v5Use, num, ext := row.Get("PHONE_USE_TYPE"), row.Get("PHONE_NUMBER"), row.Get("PHONE_EXT")
		switch {
		case v5Use == "":
			return Item{}, "", errors.New("PHONE_USE_TYPE is empty")
		case num == "":
			return Item{}, "", errors.New("PHONE_NUMBER is empty")
		case utf8.RuneCountInString(num) > 40 || utf8.RuneCountInString(ext) > 20:
			return Item{}, "", errors.New("PHONE_NUMBER holds at most 40 characters, PHONE_EXT 20")
		}
		primary, err := yesNo("PRIMARY_YN", row.Get("PRIMARY_YN"))
		if err != nil {
			return Item{}, row.Get("PRIMARY_YN"), err
		}
		use, err := env.Resolver.Code(mapPhone, v5Use)
		if err != nil {
			return Item{}, v5Use, fmt.Errorf("PHONE_USE_TYPE: %w", err)
		}
		if use == "WEB" {
			return Item{}, v5Use, errors.New("PHONE_USE_TYPE is a web address in OPERA Cloud, not a phone")
		}
		tech := strings.ToUpper(row.Get("PHONE_TECH_TYPE"))
		switch tech {
		case "":
			tech = "PHONE"
			if strings.Contains(use, "FAX") {
				tech = "FAX"
			}
		case "PHONE", "FAX":
		default:
			return Item{}, tech, fmt.Errorf("PHONE_TECH_TYPE %q: PHONE, FAX or empty", tech)
		}
		p := transform.PhoneAdd{Extension: ext, PhoneNumber: num, PhoneTechType: tech, PhoneUseType: use, PrimaryInd: primary}
		it := Item{Key: transform.PhoneAddKey(p), Label: tech + " " + use, Data: p}
		if primary {
			it.Slot, it.Value, it.Label = "primary-phone", "primary", it.Label+", primary"
		}
		return it, "", nil
	},
	Read: func(ctx context.Context, cloud any, id string) ([]CloudItem, error) {
		c, err := readContacts(ctx, cloud, id)
		return contactItems(c.Phones, "phone"), err
	},
	Body: func(_ Env, id string, it Item) (Request, error) {
		p, ok := it.Data.(transform.PhoneAdd)
		if !ok {
			return Request{}, errors.New("profile-phone: no phone on this line")
		}
		return putProfileRequest(id, transform.NewPhoneAddBody(id, p))
	},
	Send: sendPutProfile,
}

// --- Profile preference ---

type prefData struct {
	Group, Code string
	Global      bool
}

func prefKey(group, code string) string { return strings.ToUpper(group) + "|" + code }

// ProfilePreference adds one preference per CSV line with the migration's postPreference.
var ProfilePreference = Field{
	Name: "profile-preference", Title: "Profile preference", Group: "Profile",
	Entity: store.EntityProfile, Operation: "postPreference", Guard: true,
	Columns: []Column{
		nameIDColumn,
		{Name: "PREFERENCE_TYPE", Required: true, Mapping: "HotelPreferencesGroupMapping.json", Example: "SPE", Help: "V5 special request type: gives the OPERA Cloud preference group"},
		{Name: "PREFERENCE", Required: true, Mapping: "HotelPreferencesMapping.json", Example: "NS", Help: "V5 preference code (pairs in HotelPreferencesPairMapping.json)"},
		{Name: "GLOBAL_YN", Example: "", Help: "empty = OPERA Cloud's Global flag of the code (or HotelPreferencesGlobalMapping.json); Y = global, N = this hotel"},
	},
	Parse: func(env Env, row csvin.Row) (Item, string, error) {
		typ, v5 := row.Get("PREFERENCE_TYPE"), row.Get("PREFERENCE")
		switch {
		case typ == "":
			return Item{}, "", errors.New("PREFERENCE_TYPE is empty")
		case v5 == "":
			return Item{}, "", errors.New("PREFERENCE is empty")
		}
		given := strings.ToUpper(row.Get("GLOBAL_YN"))
		global, err := yesNo("GLOBAL_YN", given)
		if err != nil {
			return Item{}, row.Get("GLOBAL_YN"), err
		}
		group, code, ok, ps := transform.ResolvePreference(env.Resolver, typ, v5)
		if !ok {
			c, msg := firstError(ps)
			return Item{}, c, errors.New("PREFERENCE: " + msg)
		}
		// Empty GLOBAL_YN takes the flag the migration sends (override file, else OPERA Cloud's);
		// a Y or N that differs from it is sent as given, and the label says so (user, 2026-11-23).
		cloud, known, gps := transform.PreferenceGlobal(env.Resolver, group, code)
		if c, msg := firstError(gps); hasError(gps) {
			return Item{}, c, errors.New("GLOBAL_YN: " + msg)
		}
		if given == "" {
			global = cloud
		}
		label := group + " " + code
		if global {
			label += ", global"
		}
		if given != "" && known && global != cloud {
			label += map[bool]string{true: " (OPERA Cloud: global)", false: " (OPERA Cloud: not global)"}[cloud]
		}
		return Item{Key: prefKey(group, code), Label: label, Data: prefData{group, code, global}}, "", nil
	},
	Read: func(ctx context.Context, cloud any, id string) ([]CloudItem, error) {
		c, err := profileCloud(cloud)
		if err != nil {
			return nil, err
		}
		ps, err := c.ProfilePreferences(ctx, id)
		var out []CloudItem
		for _, p := range ps {
			out = append(out, CloudItem{Key: prefKey(p.Type, p.Value)})
		}
		return out, err
	},
	Body: func(env Env, id string, it Item) (Request, error) {
		d, ok := it.Data.(prefData)
		if !ok {
			return Request{}, errors.New("profile-preference: no preference on this line")
		}
		b := transform.NewPreferencesBody(id, env.HotelID, []transform.PreferenceGroup{{PreferenceType: d.Group, Preference: []transform.Preference{{PreferenceValue: d.Code}}}})
		b.PreferenceCollections[0].Preference[0].Global = d.Global
		raw, err := json.Marshal(b)
		if err != nil {
			return Request{}, err
		}
		return Request{Method: "POST", Operation: "postPreference", Path: "/crm/v1/profiles/" + id + "/preferences", Body: raw}, nil
	},
	Send: func(ctx context.Context, cloud any, id string, body []byte) error {
		c, err := profileCloud(cloud)
		if err != nil {
			return err
		}
		return c.AddProfilePreferences(ctx, id, body)
	},
}
