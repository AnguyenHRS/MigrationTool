package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"oxi2ohip/internal/config"
)

// The Setting tab (phase 41c, user 2026-11-27) shows the settings file's keys that have no
// other screen. The keys of Step 1 Connect (Migration postings, child ages) and the card-number
// switch (its own row on the tab, with the day code) are not on this list and SetGeneralSetting
// refuses them.
// combineShares is shown but read-only: always on in the app (decisions.md 2026-11-18).
// extractIdColumn is set only with Match by on Reservation tracking (user, 2026-12-11: one place).
// arrivalDepartureToLocalTime is left out: nothing reads it (user, 2026-12-12).
var generalKeys = []string{
	"checkIn", "checkInIgnoreWarnings", "forceAssignRoom", "combineShares", "cancellationSync", "sendDiscounts", "arAccounts",
	"arAccountType", "arAddressType", "addMissingARAddress", "missingARAddressText", "updateChangedRecords", "resendUnchangedRecords", "createProfileFromReservationXML",
	"shareOverrideInventory", "shareAutoBorrow", "shareWithoutBlock",
	"cardBrands", "overwriteCardType",
	"useDefaultMappingValue", "defaultRatePlanCode", "defaultCancellationReason", "pseudoRoomTypes", "commissionBankAccount",
	"profileMatchFields", "lastNameAllCapitals", "skipSystemComments", "udfStampPrefix",
	"hotelTimeZone",
	"workers", "pauseAfterErrors",
}

// readOnlyKeys are shown in the tab but not changed from it.
var readOnlyKeys = []string{"combineShares"}

// upperKeys hold OPERA Cloud codes: saved trimmed and upper-cased, as the
// Migration postings card does.
var upperKeys = []string{"arAccountType", "arAddressType", "overwriteCardType", "defaultRatePlanCode", "defaultCancellationReason", "commissionBankAccount"}

// SettingRow is one key of the Setting tab. Value and Default are JSON text (the key's type
// varies); Set: the key is in the settings file (else the default applies).
type SettingRow struct {
	Default string `json:"default"`
	Key     string `json:"key"`
	Set     bool   `json:"set"`
	Value   string `json:"value"`
}

// GeneralSettings reads the Setting tab's keys from the settings file, in generalKeys order.
func (a *App) GeneralSettings() ([]SettingRow, error) {
	if err := a.licensed(); err != nil {
		return nil, err
	}
	path := a.abs(a.paths.Settings)
	s, err := config.LoadSettings(path)
	if err != nil {
		return nil, err
	}
	raw := map[string]json.RawMessage{}
	if b, err := os.ReadFile(path); err == nil && len(b) > 0 {
		if err := json.Unmarshal(b, &raw); err != nil {
			return nil, fmt.Errorf("settings %s: %w", a.paths.Settings, err)
		}
	}
	cur, err := settingsFields(s)
	if err != nil {
		return nil, err
	}
	def, err := settingsFields(config.DefaultSettings())
	if err != nil {
		return nil, err
	}
	rows := make([]SettingRow, 0, len(generalKeys))
	for _, k := range generalKeys {
		_, set := raw[k]
		rows = append(rows, SettingRow{Key: k, Value: jsonText(cur[k]), Default: jsonText(def[k]), Set: set})
	}
	return rows, nil
}

// SetGeneralSetting writes one key of the Setting tab (value is JSON text), or removes it so the
// default applies. The file is read back with the strict loader before it replaces the old one
// (updateSettings), so a value the commands would refuse is never saved. An empty string or
// null removes the key: a code is never saved as "" (hard rule 1).
func (a *App) SetGeneralSetting(key, value string, remove bool) ([]SettingRow, error) {
	if err := a.licensed(); err != nil {
		return nil, err
	}
	if !slices.Contains(generalKeys, key) {
		return nil, fmt.Errorf("%s is not changed in the Setting tab", key)
	}
	if slices.Contains(readOnlyKeys, key) {
		return nil, fmt.Errorf("%s is always on in the app", key)
	}
	var v any
	if !remove {
		if err := json.Unmarshal([]byte(value), &v); err != nil {
			return nil, fmt.Errorf("%s: the value is not valid: %w", key, err)
		}
		v = tidy(v, slices.Contains(upperKeys, key))
		if str, ok := v.(string); v == nil || ok && str == "" {
			remove = true
		}
	}
	if err := a.updateSettings(func(set func(key string, v any, empty bool)) { set(key, v, remove) }); err != nil {
		return nil, errors.New(withoutTempName(err.Error()))
	}
	return a.GeneralSettings()
}

// tidy trims the strings of a value (lists and map values too); upper also upper-cases them.
func tidy(v any, upper bool) any {
	switch x := v.(type) {
	case string:
		x = strings.TrimSpace(x)
		if upper {
			x = strings.ToUpper(x)
		}
		return x
	case []any:
		for i := range x {
			x[i] = tidy(x[i], upper)
		}
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			// cardBrands: the V5 type and the brand are both codes.
			out[strings.ToUpper(strings.TrimSpace(k))] = tidy(e, true)
		}
		return out
	}
	return v
}

// withoutTempName drops the check's temporary file name ("settings not saved: settings
// C:\...\.settings.json-123.tmp: workers must be ...") so the screen shows the reason alone.
func withoutTempName(msg string) string {
	if i := strings.Index(msg, ".tmp: "); i >= 0 {
		return "settings not saved: " + msg[i+len(".tmp: "):]
	}
	return msg
}

func settingsFields(s config.Settings) (map[string]json.RawMessage, error) {
	b, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	m := map[string]json.RawMessage{}
	return m, json.Unmarshal(b, &m)
}

// jsonText: a key left out by omitempty reads as null.
func jsonText(m json.RawMessage) string {
	if len(m) == 0 {
		return "null"
	}
	return string(m)
}
