package ui

import (
	"slices"
	"strings"
	"testing"
)

func rowOf(t *testing.T, rows []SettingRow, key string) SettingRow {
	t.Helper()
	for _, r := range rows {
		if r.Key == key {
			return r
		}
	}
	t.Fatalf("no row %s", key)
	return SettingRow{}
}

// TestGeneralSettingsRows (phase 41c): the Setting tab lists its keys with their defaults, and
// none of Step 1 Connect's.
func TestGeneralSettingsRows(t *testing.T) {
	a, _, _ := testApp(t)
	rows, err := a.GeneralSettings()
	if err != nil || len(rows) != len(generalKeys) {
		t.Fatalf("%d rows, %v", len(rows), err)
	}
	for _, connect := range []string{"cashierId", "migrationPaymentMethod", "migrationTransactionCode", "dueOutRatePlanCode",
		"defaultPaymentMethod", "defaultLanguage", "v5IdKeywordType", "postCardNumbers", "sharerOwnPMSID",
		"childBuckets", "childBucketsLoaded", "childBucketAges", "amendChildAges", "childAgeNoBucket"} {
		if slices.Contains(generalKeys, connect) {
			t.Errorf("%s belongs to Step 1 Connect", connect)
		}
		if _, err := a.SetGeneralSetting(connect, `"X"`, false); err == nil {
			t.Errorf("%s: saved from the Setting tab", connect)
		}
	}
	if w := rowOf(t, rows, "workers"); w.Default != "4" || (w.Set == (w.Value == "4")) {
		t.Errorf("workers %+v", w)
	}
	if z := rowOf(t, rows, "hotelTimeZone"); z.Value != "null" {
		t.Errorf("hotelTimeZone %+v", z)
	}
}

// TestSetGeneralSetting: a value is saved tidied and read back, other keys are kept, an invalid
// value leaves the file as it was with the loader's reason, and "" or remove takes the key out.
func TestSetGeneralSetting(t *testing.T) {
	a, _, root := testApp(t)
	if _, err := a.SetPostingSettings(PostingSettings{DefaultPaymentMethod: "CA"}); err != nil {
		t.Fatal(err)
	}
	rows, err := a.SetGeneralSetting("workers", "8", false)
	if err != nil || rowOf(t, rows, "workers").Value != "8" || !rowOf(t, rows, "workers").Set {
		t.Fatalf("workers: %v", err)
	}
	rows, err = a.SetGeneralSetting("cardBrands", `{" vaw ":" va"}`, false)
	if err != nil || rowOf(t, rows, "cardBrands").Value != `{"VAW":"VA"}` {
		t.Fatalf("cardBrands: %+v %v", rows, err)
	}
	if _, err := a.SetGeneralSetting("defaultRatePlanCode", `" rack "`, false); err != nil || !strings.Contains(readFile(t, root), `"defaultRatePlanCode": "RACK"`) {
		t.Fatalf("rate: %v", err)
	}
	before := readFile(t, root)
	for key, bad := range map[string]string{"workers": "20", "hotelTimeZone": `"Mars/Base"`, "cardBrands": `{"VAW":"VISA"}`, "checkIn": `"yes"`, "pauseAfterErrors": "abc"} {
		_, err := a.SetGeneralSetting(key, bad, false)
		if err == nil || strings.Contains(err.Error(), ".tmp") {
			t.Errorf("%s=%s: %v", key, bad, err)
		}
		if readFile(t, root) != before {
			t.Fatalf("%s=%s changed the file", key, bad)
		}
	}
	if _, err := a.SetGeneralSetting("combineShares", "false", false); err == nil {
		t.Error("combineShares switched off")
	}
	if _, err := a.SetGeneralSetting("defaultRatePlanCode", `"  "`, false); err != nil || strings.Contains(readFile(t, root), "defaultRatePlanCode") {
		t.Errorf("empty code kept: %v", err)
	}
	rows, err = a.SetGeneralSetting("workers", "", true)
	if err != nil || rowOf(t, rows, "workers").Set || rowOf(t, rows, "workers").Value != "4" {
		t.Errorf("remove: %v", err)
	}
	if !strings.Contains(readFile(t, root), `"defaultPaymentMethod": "CA"`) {
		t.Error("another key was lost")
	}
}

// TestSetDefaultCancellationReason (phase 42b): the key is a row of the Setting tab, saved
// trimmed and upper-cased, read back; an empty value or Default removes it.
func TestSetDefaultCancellationReason(t *testing.T) {
	a, _, root := testApp(t)
	rows, err := a.SetGeneralSetting("defaultCancellationReason", `" guest "`, false)
	if err != nil || rowOf(t, rows, "defaultCancellationReason").Value != `"GUEST"` || !strings.Contains(readFile(t, root), `"defaultCancellationReason": "GUEST"`) {
		t.Fatalf("save: %+v %v", rowOf(t, rows, "defaultCancellationReason"), err)
	}
	if _, err := a.SetGeneralSetting("defaultCancellationReason", `"  "`, false); err != nil || strings.Contains(readFile(t, root), "defaultCancellationReason") {
		t.Errorf("empty value kept: %v", err)
	}
	a.SetGeneralSetting("defaultCancellationReason", `"CXL"`, false)
	rows, err = a.SetGeneralSetting("defaultCancellationReason", "", true)
	if err != nil || rowOf(t, rows, "defaultCancellationReason").Set || strings.Contains(readFile(t, root), "defaultCancellationReason") {
		t.Errorf("Default: %v", err)
	}
}

// TestSetSendDiscounts (phase 43b): the switch is a row of the Setting tab, off by default, saved
// and read back.
func TestSetSendDiscounts(t *testing.T) {
	a, _, root := testApp(t)
	rows, err := a.GeneralSettings()
	if r := rowOf(t, rows, "sendDiscounts"); err != nil || r.Default != "false" {
		t.Fatalf("default %+v %v", r, err)
	}
	rows, err = a.SetGeneralSetting("sendDiscounts", "true", false)
	if err != nil || rowOf(t, rows, "sendDiscounts").Value != "true" || !strings.Contains(readFile(t, root), `"sendDiscounts": true`) {
		t.Fatalf("save: %+v %v", rowOf(t, rows, "sendDiscounts"), err)
	}
}
