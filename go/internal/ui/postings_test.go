package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"oxi2ohip/internal/cli"
)

// TestSetPostCardNumbers: switching card numbers on needs the day code (year + month×3 +
// day×2 of the system date); a wrong code changes nothing; switching off needs no code.
func TestSetPostCardNumbers(t *testing.T) {
	a, _, root := testApp(t)
	defer func(f func() time.Time) { today = f }(today)
	today = func() time.Time { return time.Date(2026, 10, 31, 9, 0, 0, 0, time.Local) } // 2026+30+62

	for _, code := range []string{"", "2117", "2026-10-31"} {
		if _, err := a.SetPostCardNumbers(true, code); err == nil || strings.Contains(err.Error(), "2118") {
			t.Errorf("code %q: %v", code, err)
		}
	}
	if p, _ := a.PostingSettings(); p.PostCardNumbers || strings.Contains(readFile(t, root), "postCardNumbers") {
		t.Fatal("a wrong code switched card numbers on")
	}
	p, err := a.SetPostCardNumbers(true, " 2118 ")
	if err != nil || !p.PostCardNumbers || !strings.Contains(readFile(t, root), `"postCardNumbers": true`) {
		t.Fatalf("right code: %+v %v", p, err)
	}
	// Saving the other fields keeps the switch as it is, and stores the default payment method.
	p, err = a.SetPostingSettings(PostingSettings{DefaultPaymentMethod: " ca ", PostCardNumbers: false})
	if err != nil || !p.PostCardNumbers || p.DefaultPaymentMethod != "CA" || !strings.Contains(readFile(t, root), `"defaultPaymentMethod": "CA"`) {
		t.Errorf("save kept %+v %v", p, err)
	}
	if p, err := a.SetPostCardNumbers(false, ""); err != nil || p.PostCardNumbers || strings.Contains(readFile(t, root), "postCardNumbers") {
		t.Errorf("off: %+v %v", p, err)
	}
}

// TestPostingSettingsStamp (phase 22b): the keyword type of the V5 ID is saved upper-cased
// and read back; empty removes the key.
func TestPostingSettingsStamp(t *testing.T) {
	a, _, root := testApp(t)
	p, err := a.SetPostingSettings(PostingSettings{V5IDKeywordType: " hrshk_v5 "})
	if err != nil || p.V5IDKeywordType != "HRSHK_V5" || !strings.Contains(readFile(t, root), `"v5IdKeywordType": "HRSHK_V5"`) {
		t.Fatalf("save: %+v %v", p, err)
	}
	if p, err := a.SetPostingSettings(PostingSettings{}); err != nil || p.V5IDKeywordType != "" || strings.Contains(readFile(t, root), "v5IdKeywordType") {
		t.Errorf("clear: %+v %v", p, err)
	}
}

// TestCheckPostingSettings (phase 23f): the app runs `settings check`; with nothing set no
// list is read, so it needs no connection, and every field says what is not sent.
func TestCheckPostingSettings(t *testing.T) {
	a, _, _ := testApp(t)
	a.run = cli.Run // the real command: nothing set, so it makes no call
	r, err := a.CheckPostingSettings()
	if err != nil || r.ExitCode != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	// Seven posting fields, all empty, then the child buckets (phase 26a): without an .env they
	// cannot be read, which is reported and is not a failure.
	var fields []struct{ Key, Status string }
	if err := json.Unmarshal(r.Output, &fields); err != nil || len(fields) != 8 {
		t.Fatalf("output %s: %v", r.Output, err)
	}
	for i, f := range fields {
		if want := map[bool]string{true: "unread", false: "empty"}[i == 7]; f.Status != want || (i == 7) != (f.Key == "childBuckets") {
			t.Errorf("%+v", f)
		}
	}
}

// TestPostingSettingsDefaultLanguage (phase 23i): the default language is saved upper-cased
// beside the other posting settings, read back, and an empty value removes its key.
func TestPostingSettingsDefaultLanguage(t *testing.T) {
	a, _, root := testApp(t)
	p, err := a.SetPostingSettings(PostingSettings{DefaultLanguage: " en ", DefaultPaymentMethod: "CA"})
	if err != nil || p.DefaultLanguage != "EN" || !strings.Contains(readFile(t, root), `"defaultLanguage": "EN"`) {
		t.Fatalf("save: %+v %v", p, err)
	}
	if p, _ := a.PostingSettings(); p.DefaultLanguage != "EN" || p.DefaultPaymentMethod != "CA" {
		t.Errorf("read back %+v", p)
	}
	p, err = a.SetPostingSettings(PostingSettings{DefaultPaymentMethod: "CA"})
	if err != nil || p.DefaultLanguage != "" || strings.Contains(readFile(t, root), "defaultLanguage") {
		t.Errorf("empty: %+v %v", p, err)
	}
}

// TestPostingSettingsRetiredRoomTypes (phase 40l): the retired room types are saved trimmed,
// upper-cased and without repeats, read back, and an empty list removes the key. A code the
// room type mapping maps or OPERA Cloud's snapshot lists is refused and nothing is saved.
func TestPostingSettingsRetiredRoomTypes(t *testing.T) {
	a, _, root := testApp(t)
	os.MkdirAll(filepath.Join(root, "mapping"), 0o755)
	os.WriteFile(filepath.Join(root, "mapping", "RoomTypesMapping.json"), []byte(`{"defaultValue":"","migrateAsIs":false,"collection":{"DXAT":["DV"]}}`), 0o644)
	cat, err := filepath.Abs("../../../testdata/catalogue") // read only; its room types include DXAK
	if err != nil {
		t.Fatal(err)
	}
	a.paths.Catalogue = cat

	if p, err := a.PostingSettings(); err != nil || p.RetiredRoomTypes == nil || len(p.RetiredRoomTypes) != 0 {
		t.Fatalf("default: %+v %v", p, err)
	}
	p, err := a.SetPostingSettings(PostingSettings{RetiredRoomTypes: []string{" gdn ", "", "SBX", "GDN"}})
	if err != nil || strings.Join(p.RetiredRoomTypes, ",") != "GDN,SBX" || !strings.Contains(readFile(t, root), `"retiredRoomTypes": [`) {
		t.Fatalf("save: %+v %v", p, err)
	}
	for _, code := range []string{"dv", "dxak"} { // mapped; in the cloud
		_, err := a.SetPostingSettings(PostingSettings{RetiredRoomTypes: []string{"GDN", code}})
		if err == nil || !strings.Contains(err.Error(), strings.ToUpper(code)) {
			t.Errorf("%s: %v", code, err)
		}
	}
	if p, _ := a.PostingSettings(); strings.Join(p.RetiredRoomTypes, ",") != "GDN,SBX" {
		t.Errorf("a refused save changed the file: %+v", p)
	}
	if p, err := a.SetPostingSettings(PostingSettings{}); err != nil || len(p.RetiredRoomTypes) != 0 || strings.Contains(readFile(t, root), "retiredRoomTypes") {
		t.Errorf("clear: %+v %v", p, err)
	}
}

// TestPostingSettingsSharerOwnPMSID (phase 35e): the switch is saved as sharerOwnPMSID true and
// read back; off removes the key (the default).
func TestPostingSettingsSharerOwnPMSID(t *testing.T) {
	a, _, root := testApp(t)
	if p, err := a.PostingSettings(); err != nil || p.SharerOwnPMSID {
		t.Fatalf("default: %+v %v", p, err)
	}
	p, err := a.SetPostingSettings(PostingSettings{SharerOwnPMSID: true})
	if err != nil || !p.SharerOwnPMSID || !strings.Contains(readFile(t, root), `"sharerOwnPMSID": true`) {
		t.Fatalf("on: %+v %v", p, err)
	}
	if p, err := a.SetPostingSettings(PostingSettings{}); err != nil || p.SharerOwnPMSID || strings.Contains(readFile(t, root), "sharerOwnPMSID") {
		t.Errorf("off: %+v %v", p, err)
	}
}
