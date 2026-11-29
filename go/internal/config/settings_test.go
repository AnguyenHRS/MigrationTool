package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func writeSettings(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadSettingsMissingFileGivesDefaults(t *testing.T) {
	s, err := LoadSettings(filepath.Join(t.TempDir(), "nope.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s, DefaultSettings()) {
		t.Errorf("got %+v, want defaults", s)
	}
	if !s.SkipSystemComments || !s.CheckIn || !s.CombineShares || !s.CancellationSync || !s.ARAccounts || len(s.ChildBuckets) != 3 {
		t.Errorf("defaults differ from cli-contract.md: %+v", s)
	}
}

func TestLoadSettingsOverridesOnlyGivenKeys(t *testing.T) {
	s, err := LoadSettings(writeSettings(t, `{"checkIn": true, "defaultRatePlanCode": "NORATE", "defaultCancellationReason": "GUEST"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !s.CheckIn || s.DefaultRatePlanCode == nil || *s.DefaultRatePlanCode != "NORATE" || s.DefaultCancellationReason == nil || *s.DefaultCancellationReason != "GUEST" {
		t.Errorf("override not applied: %+v", s)
	}
	if !s.SkipSystemComments || len(s.ChildBuckets) != 3 {
		t.Errorf("defaults lost: %+v", s)
	}
}

// shareOverrideInventory (phase 25a) is off unless settings.json switches it on.
func TestShareOverrideInventorySetting(t *testing.T) {
	if DefaultSettings().ShareOverrideInventory {
		t.Error("shareOverrideInventory must default to off")
	}
	s, err := LoadSettings(writeSettings(t, `{"shareOverrideInventory": true}`))
	if err != nil || !s.ShareOverrideInventory || !s.CombineShares {
		t.Errorf("got %+v, %v", s, err)
	}
}

// TestShareBlockTestSettings (phase 38a): both test switches default to off and load.
func TestShareBlockTestSettings(t *testing.T) {
	if d := DefaultSettings(); d.ShareAutoBorrow || d.ShareWithoutBlock {
		t.Error("shareAutoBorrow and shareWithoutBlock must default to off")
	}
	s, err := LoadSettings(writeSettings(t, `{"shareAutoBorrow": true, "shareWithoutBlock": true}`))
	if err != nil || !s.ShareAutoBorrow || !s.ShareWithoutBlock {
		t.Errorf("got %+v, %v", s, err)
	}
}

// TestCardBrandsSetting: phase 39a, the hotel's own V5 card types and their brands.
func TestCardBrandsSetting(t *testing.T) {
	if DefaultSettings().CardBrands != nil {
		t.Error("cardBrands must default to none")
	}
	s, err := LoadSettings(writeSettings(t, `{"cardBrands": {"VAW": "VA", "MCW": "MC", "JCP": "JC"}}`))
	if err != nil || s.CardBrands["VAW"] != "VA" || s.CardBrands["JCP"] != "JC" || len(s.CardBrands) != 3 {
		t.Errorf("got %v, %v", s.CardBrands, err)
	}
}

// TestOverwriteCardTypeSetting: phase 39d, off by default, a card type of the spec loads.
func TestOverwriteCardTypeSetting(t *testing.T) {
	if DefaultSettings().OverwriteCardType != nil {
		t.Error("overwriteCardType must default to none")
	}
	s, err := LoadSettings(writeSettings(t, `{"overwriteCardType": "ZZ"}`))
	if err != nil || s.OverwriteCardType == nil || *s.OverwriteCardType != "ZZ" {
		t.Errorf("got %v, %v", s.OverwriteCardType, err)
	}
}

// TestCreateProfileFromReservationXMLSetting (phase 40b): off by default, read from settings.json.
func TestCreateProfileFromReservationXMLSetting(t *testing.T) {
	if DefaultSettings().CreateProfileFromReservationXML {
		t.Error("createProfileFromReservationXML must default to off")
	}
	s, err := LoadSettings(writeSettings(t, `{"createProfileFromReservationXML": true}`))
	if err != nil || !s.CreateProfileFromReservationXML {
		t.Errorf("got %v, %v", s.CreateProfileFromReservationXML, err)
	}
}

func TestLoadSettingsErrors(t *testing.T) {
	tests := []struct{ name, content, wantErr string }{
		{"unknown key", `{"chekIn": true}`, `unknown field "chekIn"`},
		{"sell limits removed", `{"raiseSellLimits": true}`, "unknown field"},
		{"wrong type", `{"checkIn": "yes"}`, "cannot unmarshal"},
		{"trailing data", `{} {}`, "unexpected data"},
		{"bucket size", `{"childBuckets": [[0,9,12]]}`, "must be [min,max]"},
		{"bucket min>max", `{"childBuckets": [[9,0]]}`, "min <= max"},
		{"bucket overlap", `{"childBuckets": [[0,9],[9,12]]}`, "overlaps"},
		{"empty rate code", `{"defaultRatePlanCode": ""}`, "must not be empty"},
		{"empty cancellation reason", `{"defaultCancellationReason": ""}`, "defaultCancellationReason must not be empty; remove the key instead"},
		{"empty pseudo room", `{"pseudoRoomTypes": ["PF",""]}`, "pseudoRoomTypes[1] is empty"},
		{"no workers", `{"workers": 0}`, "workers must be between 1 and 16"},
		{"too many workers", `{"workers": 17}`, "workers must be between 1 and 16"},
		{"empty time zone", `{"hotelTimeZone": ""}`, "hotelTimeZone must not be empty"},
		{"empty commission bank account", `{"commissionBankAccount": ""}`, "commissionBankAccount must not be empty"},
		{"empty default language", `{"defaultLanguage": ""}`, "defaultLanguage must not be empty"},
		{"bad time zone", `{"hotelTimeZone": "Mars/Base"}`, "not a time zone name"},
		{"card brand not a brand", `{"cardBrands": {"VAW": "VISA"}}`, `"VISA" is not a card brand`},
		{"card brand lower case", `{"cardBrands": {"VAW": "va"}}`, `"va" is not a card brand`},
		{"card brand empty type", `{"cardBrands": {" ": "VA"}}`, "a V5 card type is empty"},
		{"card brand twice", `{"cardBrands": {"VAW": "VA", "vaw": "VA"}}`, "the same V5 card type"},
		{"overwrite card type unknown", `{"overwriteCardType": "VISA"}`, `overwriteCardType "VISA" is not an OPERA Cloud card type`},
		{"overwrite card type empty", `{"overwriteCardType": ""}`, `overwriteCardType "" is not`},
		{"overwrite card type lower case", `{"overwriteCardType": "zz"}`, `overwriteCardType "zz" is not`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := LoadSettings(writeSettings(t, tt.content))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestHotelTimeZone(t *testing.T) {
	s, err := LoadSettings(writeSettings(t, `{"hotelTimeZone": "Asia/Bangkok"}`))
	if err != nil {
		t.Fatal(err)
	}
	loc, err := s.Location()
	if err != nil || loc.String() != "Asia/Bangkok" {
		t.Errorf("location = %v, %v", loc, err)
	}
	if loc, _ := DefaultSettings().Location(); loc != time.Local {
		t.Errorf("default location = %v, want the machine's zone", loc)
	}
}

func TestBucketAges(t *testing.T) {
	if got := DefaultSettings().BucketAges(); !reflect.DeepEqual(got, []int{9, 12, 15}) {
		t.Errorf("default ages = %v, want each bucket's max", got)
	}
	s, err := LoadSettings(writeSettings(t, `{"childBucketAges": [5, 11, 14]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := s.BucketAges(); !reflect.DeepEqual(got, []int{5, 11, 14}) {
		t.Errorf("ages = %v", got)
	}
}

// TestChildAgeSettings: the phase 26b settings (docs/child-ages.md "Settings").
func TestChildAgeSettings(t *testing.T) {
	const loaded = `"childBucketsLoaded": "2026-11-16T10:00:00Z"`
	ok := []string{
		`{"childBucketAges": [5]}`,
		`{"childBucketAges": [5, 12]}`, // per V5 bucket: not one per OPERA Cloud bucket
		`{"childBucketAges": [0, 17, 17, 17, 17]}`,
		`{"childAgeNoBucket": 0}`,
		`{"childAgeNoBucket": 17}`,
		`{"amendChildAges": true, ` + loaded + `}`,
		`{"amendChildAges": false}`,
	}
	for _, c := range ok {
		if _, err := LoadSettings(writeSettings(t, c)); err != nil {
			t.Errorf("%s: %v", c, err)
		}
	}
	bad := []struct{ content, want string }{
		{`{"childBucketAges": []}`, "1 to 5 ages"},
		{`{"childBucketAges": [1, 2, 3, 4, 5, 6]}`, "1 to 5 ages"},
		{`{"childBucketAges": [5, 18]}`, "childBucketAges[1] = 18 is not a child age"},
		{`{"childBucketAges": [-1]}`, "childBucketAges[0] = -1"},
		{`{"childAgeNoBucket": 18}`, "childAgeNoBucket = 18"},
		{`{"childAgeNoBucket": -1}`, "childAgeNoBucket = -1"},
		{`{"amendChildAges": true}`, "amendChildAges needs the child buckets loaded"},
		{`{"childBucketsLoaded": "yesterday"}`, "not an RFC 3339 time"},
	}
	for _, c := range bad {
		if _, err := LoadSettings(writeSettings(t, c.content)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", c.content, err, c.want)
		}
	}
	// Loaded buckets only: the default or typed ones are never used to check ages.
	if b := DefaultSettings().CloudBuckets(); b != nil {
		t.Errorf("not loaded: %v", b)
	}
	s, err := LoadSettings(writeSettings(t, `{"childBuckets": [], `+loaded+`}`))
	if err != nil || s.CloudBuckets() == nil || len(s.CloudBuckets()) != 0 {
		t.Errorf("loaded off: %v %v", s.CloudBuckets(), err)
	}
}

func TestWorkersDefault(t *testing.T) {
	if DefaultSettings().Workers != 4 {
		t.Errorf("default workers = %d", DefaultSettings().Workers)
	}
	s, err := LoadSettings(writeSettings(t, `{"workers": 1}`))
	if err != nil || s.Workers != 1 {
		t.Errorf("workers = %d, %v", s.Workers, err)
	}
}

func TestARAndMatchSettings(t *testing.T) {
	d := DefaultSettings()
	if !d.ARAccounts || d.ARAccountType != "DFT" || !reflect.DeepEqual(d.ProfileMatchFields, AllMatchFields) {
		t.Errorf("defaults: %v %q %v", d.ARAccounts, d.ARAccountType, d.ProfileMatchFields)
	}
	s, err := LoadSettings(writeSettings(t, `{"arAccountType": "CITY", "profileMatchFields": ["profileType", "name", "email"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if s.ARAccountType != "CITY" || !reflect.DeepEqual(s.ProfileMatchFields, []string{"profileType", "name", "email"}) {
		t.Errorf("loaded %q %v", s.ARAccountType, s.ProfileMatchFields)
	}
	// Phase 49: udf is a match field, on by default, and can be chosen or left out.
	if !slices.Contains(d.ProfileMatchFields, MatchUDF) {
		t.Errorf("udf not in the default match fields: %v", d.ProfileMatchFields)
	}
	if s, err := LoadSettings(writeSettings(t, `{"profileMatchFields": ["profileType", "name", "udf"]}`)); err != nil || !reflect.DeepEqual(s.ProfileMatchFields, []string{"profileType", "name", "udf"}) {
		t.Errorf("udf chosen: %v err %v", s.ProfileMatchFields, err)
	}
	if _, err := LoadSettings(writeSettings(t, `{"arAccounts": false, "arAccountType": ""}`)); err != nil {
		t.Errorf("empty type with AR accounts off: %v", err)
	}
	for content, want := range map[string]string{
		`{"arAccountType": ""}`:                          "arAccountType must not be empty",
		`{"profileMatchFields": ["profileType", "nme"]}`: `unknown field "nme"`,
		`{"profileMatchFields": ["name", "email"]}`:      `must include "profileType"`,
		`{"profileMatchFields": []}`:                     `must include "name"`,
	} {
		if _, err := LoadSettings(writeSettings(t, content)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err %v, want %q", content, err, want)
		}
	}
}

// TestChildBucketsLoaded (phase 26a): the time the buckets were loaded from OPERA Cloud is
// RFC 3339 or absent, and the buckets may be [] (off in OPERA Cloud).
func TestChildBucketsLoaded(t *testing.T) {
	dir := t.TempDir()
	tests := []struct{ content, wantErr string }{
		{`{"childBuckets": [[0,6],[7,12],[13,18]], "childBucketsLoaded": "2026-11-16T10:30:00+07:00"}`, ""},
		{`{"childBuckets": [], "childBucketsLoaded": "2026-11-16T03:30:00Z"}`, ""},
		{`{"childBucketsLoaded": "16/11/2026"}`, "not an RFC 3339 time"},
	}
	for i, tt := range tests {
		path := filepath.Join(dir, fmt.Sprintf("s%d.json", i))
		if err := os.WriteFile(path, []byte(tt.content), 0o600); err != nil {
			t.Fatal(err)
		}
		s, err := LoadSettings(path)
		if tt.wantErr == "" {
			if err != nil || s.ChildBucketsLoaded == "" {
				t.Errorf("%s: %+v %v", tt.content, s.ChildBuckets, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
			t.Errorf("%s: %v, want %q", tt.content, err, tt.wantErr)
		}
	}
	if DefaultSettings().ChildBucketsLoaded != "" {
		t.Error("the default buckets are not loaded")
	}
}

// TestPauseAfterErrorsSetting (phase 32f): default 5, 0 turns the breaker off, -1 and 101 are refused.
func TestPauseAfterErrorsSetting(t *testing.T) {
	if DefaultSettings().PauseAfterErrors != 5 {
		t.Errorf("default %d, want 5", DefaultSettings().PauseAfterErrors)
	}
	if s, err := LoadSettings(writeSettings(t, `{"pauseAfterErrors": 0}`)); err != nil || s.PauseAfterErrors != 0 {
		t.Errorf("0: %+v, %v", s.PauseAfterErrors, err)
	}
	for _, bad := range []string{"-1", "101"} {
		if _, err := LoadSettings(writeSettings(t, `{"pauseAfterErrors": `+bad+`}`)); err == nil || !strings.Contains(err.Error(), "pauseAfterErrors must be between 0 (off) and 100") {
			t.Errorf("%s: err %v", bad, err)
		}
	}
}

// Phase 35e: sharerOwnPMSID is off unless settings.json switches it on.
func TestSharerOwnPMSIDDefaultOff(t *testing.T) {
	if DefaultSettings().SharerOwnPMSID {
		t.Error("sharerOwnPMSID on by default")
	}
	p := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(p, []byte(`{"sharerOwnPMSID": true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if s, err := LoadSettings(p); err != nil || !s.SharerOwnPMSID {
		t.Errorf("loaded %v, %v", s.SharerOwnPMSID, err)
	}
}
