package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/store"
)

// TestValidateSetsChangedAside: phase 19, UpdateYN = No. A file whose profile is in OPERA Cloud
// already (done from an older export) is not validated: its unmapped VIP code gives no error,
// only the warning that it goes to UPDATE, and --files gives it the outcome Update. With
// UpdateYN = Yes it is validated as any other.
func TestValidateSetsChangedAside(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in")
	os.MkdirAll(in, 0o755)
	os.WriteFile(filepath.Join(in, "p1.xml"), []byte(`<Profile xmlns="profile.fidelio.5.0" profileType="GUEST">`+
		`<IndividualName><nameSur>Phua</nameSur></IndividualName><mfResort>AJM</mfResort><mfResortProfileID>1</mfResortProfileID>`+
		`<mfVipStatus>ZZZ</mfVipStatus></Profile>`), 0o644)
	storePath := filepath.Join(dir, "runs", "store.db")
	os.MkdirAll(filepath.Dir(storePath), 0o755)
	st, err := store.Open(storePath)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	j, _ := st.Enqueue(ctx, store.EntityProfile, "1", store.StepCreate, "old.xml", "older-export")
	j, _ = st.Begin(ctx, j)
	if _, err := st.Done(ctx, j, "900"); err != nil {
		t.Fatal(err)
	}
	st.Close()

	validate := func(yes bool) (int, string) {
		settings := filepath.Join(dir, "settings.json")
		body := `{"hotelTimeZone": "Asia/Bangkok"}`
		if yes {
			body = `{"hotelTimeZone": "Asia/Bangkok", "updateChangedRecords": true}`
		}
		os.WriteFile(settings, []byte(body), 0o644)
		var stdout, stderr bytes.Buffer
		args := []string{"--env", filepath.Join(dir, "missing.env"), "--settings", settings, "--store", storePath,
			"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue", "validate", in, "--offline"}
		code := run(context.Background(), args, &stdout, &stderr)
		return code, stdout.String() + stderr.String()
	}
	code, out := validate(false)
	var issues []map[string]any
	json.Unmarshal([]byte(out[:strings.LastIndex(out, "]")+1]), &issues)
	if code != exitOK || len(issues) != 1 || !strings.Contains(issues[0]["problem"].(string), "moved to UPDATE") {
		t.Errorf("No: exit %d, %s", code, out)
	}
	if code, out := validate(true); code != exitProblems || !strings.Contains(out, "ZZZ") || strings.Contains(out, "moved to UPDATE") {
		t.Errorf("Yes: exit %d, %s", code, out)
	}
}

// TestValidateOlderProfileSetAside: phase 59a with UpdateYN = No. Two messages of a profile that
// is in OPERA Cloud already: the newest goes to UPDATE; the older leaves the check with it and is
// Ignore (user, 2026-12-06), never checked alone as if it were the one to post.
func TestValidateOlderProfileSetAside(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in")
	os.MkdirAll(in, 0o755)
	profile := func(label, vip string) []byte {
		return []byte(`<?xml version="1.0" encoding="UTF-8"?><?Label AJM|PROFILE|` + label + `|SUCCESS?>` +
			`<Profile xmlns="profile.fidelio.5.0" profileType="GUEST"><IndividualName><nameSur>Phua</nameSur></IndividualName>` +
			`<mfResort>AJM</mfResort><mfResortProfileID>1</mfResortProfileID><mfVipStatus>` + vip + `</mfVipStatus></Profile>`)
	}
	older, newer := filepath.Join(in, "ajm.profile.100.xml"), filepath.Join(in, "ajm.profile.200.xml")
	os.WriteFile(older, profile("100", "ZZZ"), 0o644) // an error that must not be reported
	os.WriteFile(newer, profile("200", "ZZZ"), 0o644)
	storePath := filepath.Join(dir, "runs", "store.db")
	os.MkdirAll(filepath.Dir(storePath), 0o755)
	st, err := store.Open(storePath)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	j, _ := st.Enqueue(ctx, store.EntityProfile, "1", store.StepCreate, "old.xml", "older-export")
	j, _ = st.Begin(ctx, j)
	if _, err := st.Done(ctx, j, "900"); err != nil {
		t.Fatal(err)
	}
	st.Close()

	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(`{"hotelTimeZone": "Asia/Bangkok"}`), 0o644)
	filesOut := filepath.Join(dir, "files.json")
	var stdout, stderr bytes.Buffer
	code := run(ctx, []string{"--env", filepath.Join(dir, "missing.env"), "--settings", settings, "--store", storePath,
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue", "validate", in, "--offline", "--files", filesOut}, &stdout, &stderr)
	out := stdout.String() + stderr.String()
	if code != exitOK || strings.Contains(out, "ZZZ") || !strings.Contains(out, "moved to UPDATE") ||
		!strings.Contains(out, "older message (OXI label 100) of the profile: not posted (Ignore)") {
		t.Errorf("exit %d, %s", code, out)
	}
	var outcomes map[string]string
	raw, _ := os.ReadFile(filesOut)
	json.Unmarshal(raw, &outcomes)
	if outcomes[filepath.ToSlash(newer)] != "Update" || outcomes[filepath.ToSlash(older)] != "Ignore" {
		t.Errorf("outcomes %v", outcomes)
	}
}

// TestValidateOlderThanCloud: phase 59b, both settings. A profile export older than the version
// in OPERA Cloud (label 300 in the store) is not checked (its unmapped VIP code gives no error):
// a warning and the outcome Ignore (user, Q1). A newer export is checked as before.
func TestValidateOlderThanCloud(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in")
	os.MkdirAll(in, 0o755)
	file := filepath.Join(in, "ajm.profile.250.xml")
	write := func(label string) {
		os.WriteFile(file, []byte(`<?xml version="1.0" encoding="UTF-8"?><?Label AJM|PROFILE|`+label+`|SUCCESS?>`+
			`<Profile xmlns="profile.fidelio.5.0" profileType="GUEST"><IndividualName><nameSur>Phua</nameSur></IndividualName>`+
			`<mfResort>AJM</mfResort><mfResortProfileID>1</mfResortProfileID><mfVipStatus>ZZZ</mfVipStatus></Profile>`), 0o644)
	}
	storePath := filepath.Join(dir, "runs", "store.db")
	os.MkdirAll(filepath.Dir(storePath), 0o755)
	st, err := store.Open(storePath)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	j, _ := st.Enqueue(ctx, store.EntityProfile, "1", store.StepCreate, "old.xml", "older-export")
	j, _ = st.Begin(ctx, j)
	if _, err := st.DoneSeed(ctx, j, "900", &store.VersionSeed{File: "old.xml", Hash: "v", Label: 300}); err != nil {
		t.Fatal(err)
	}
	st.Close()

	validate := func(yes bool) (int, string, map[string]string) {
		settings := filepath.Join(dir, "settings.json")
		body := `{"hotelTimeZone": "Asia/Bangkok"}`
		if yes {
			body = `{"hotelTimeZone": "Asia/Bangkok", "updateChangedRecords": true}`
		}
		os.WriteFile(settings, []byte(body), 0o644)
		filesOut := filepath.Join(dir, "files.json")
		var stdout, stderr bytes.Buffer
		code := run(ctx, []string{"--env", filepath.Join(dir, "missing.env"), "--settings", settings, "--store", storePath,
			"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue", "validate", in, "--offline", "--files", filesOut}, &stdout, &stderr)
		var outcomes map[string]string
		raw, _ := os.ReadFile(filesOut)
		json.Unmarshal(raw, &outcomes)
		return code, stdout.String() + stderr.String(), outcomes
	}
	write("250")
	for _, yes := range []bool{false, true} {
		code, out, outcomes := validate(yes)
		if code != exitOK || strings.Contains(out, "ZZZ") || strings.Contains(out, "moved to UPDATE") ||
			!strings.Contains(out, "export of the profile (OXI label 250) is older than the version in OPERA Cloud (OXI label 300, cloud ID 900): not sent (Ignore)") ||
			outcomes[filepath.ToSlash(file)] != "Ignore" {
			t.Errorf("older, updates %v: exit %d, %v, %s", yes, code, outcomes, out)
		}
	}
	write("400")
	if code, out, _ := validate(true); code != exitProblems || !strings.Contains(out, "ZZZ") || strings.Contains(out, "older than the version") {
		t.Errorf("newer: exit %d, %s", code, out)
	}
}
