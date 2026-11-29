package ui

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"oxi2ohip/internal/cli"
	"oxi2ohip/internal/store"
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

// TestPostingSettingsStampGuard (phase 48): another Keyword Type is refused while the job store
// holds profiles stamped with the one it recorded; the same type and switching off are saved.
func TestPostingSettingsStampGuard(t *testing.T) {
	a, _, root := testApp(t)
	if _, err := a.SetPostingSettings(PostingSettings{V5IDKeywordType: "HRSHK_V5"}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	st, err := store.Open(a.abs(a.paths.Store))
	if err != nil {
		t.Fatal(err)
	}
	j, err := st.Enqueue(ctx, store.EntityProfile, "49463", store.StepCreate, "p.xml", "h")
	if err == nil {
		j, err = st.Begin(ctx, j)
	}
	if err == nil {
		_, err = st.Done(ctx, j, "900")
	}
	if err == nil {
		err = st.SetStampType(ctx, "HRSHK_V5")
	}
	st.Close()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetPostingSettings(PostingSettings{V5IDKeywordType: "other"}); err == nil || !strings.Contains(err.Error(), "1 profiles are stamped with HRSHK_V5") {
		t.Fatalf("another type: %v", err)
	}
	if !strings.Contains(readFile(t, root), `"v5IdKeywordType": "HRSHK_V5"`) {
		t.Error("the refused type was written")
	}
	if _, err := a.SetPostingSettings(PostingSettings{V5IDKeywordType: "hrshk_v5"}); err != nil {
		t.Errorf("same type: %v", err)
	}
	if _, err := a.SetPostingSettings(PostingSettings{}); err != nil {
		t.Errorf("off: %v", err)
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
