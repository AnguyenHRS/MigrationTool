package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestValidateOffline: `validate <folder> --offline` on the samples prints a sorted JSON
// list in the contract's shape. Without a token file every posted card is reported; the
// samples have warnings only, so the exit code is 0.
func TestValidateOffline(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(`{"hotelTimeZone": "Asia/Bangkok"}`), 0o644)
	args := []string{
		"--env", filepath.Join(dir, "missing.env"), "--settings", settings, "--tokens", filepath.Join(dir, "none.csv"),
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue",
		"validate", "../../../testdata/samples", "--offline",
	}
	var stdout, stderr bytes.Buffer
	// An explicitly named token file must exist.
	if code := run(context.Background(), args, &stdout, &stderr); code != exitError {
		t.Fatalf("missing --tokens file: exit %d", code)
	}
	args[5] = "tokens.csv" // the default name, absent here: allowed, every card is reported
	stdout.Reset()
	stderr.Reset()
	code := run(context.Background(), args, &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("exit %d; stderr %s", code, stderr.String())
	}
	var issues []map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &issues); err != nil {
		t.Fatalf("output: %v\n%s", err, stdout.String())
	}
	allowed := map[string]bool{"code": true, "entity": true, "field": true, "file": true, "problem": true, "severity": true, "srcId": true}
	cards, commission := 0, false
	for _, i := range issues {
		for k := range i {
			if !allowed[k] {
				t.Fatalf("key %q is not in the contract: %v", k, i)
			}
		}
		if i["severity"] != "warning" {
			t.Errorf("samples have warnings only: %v", i)
		}
		if strings.HasPrefix(i["field"].(string), "ResCreditCard") {
			cards++
		}
		commission = commission || i["code"] == "18%"
	}
	if cards != 40 || !commission {
		t.Errorf("want 40 cards without a token and the 18%% commission warning; cards=%d commission=%v", cards, commission)
	}
	if !strings.HasPrefix(stdout.String(), "[\n  {\n    \"code\"") {
		t.Errorf("want sorted keys and 2-space indent:\n%.80s", stdout.String())
	}

	// The cloud checks are phase 7b.
	stderr.Reset()
	if code := run(context.Background(), args[:len(args)-1], &stdout, &stderr); code != exitError || !strings.Contains(stderr.String(), "7b") {
		t.Errorf("validate without --offline: exit %d, %s", code, stderr.String())
	}
}

// An error-severity issue gives exit 1.
func TestValidateExitOnError(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "bad.xml"), []byte("<nope/>"), 0o644)
	os.WriteFile(filepath.Join(dir, "ok.xml"), []byte(`<Profile xmlns="profile.fidelio.5.0" profileType="GUEST">`+
		`<IndividualName><nameSur>Phua</nameSur></IndividualName><mfResort>AJM</mfResort><mfResortProfileID>1</mfResortProfileID></Profile>`), 0o644)
	var stdout, stderr bytes.Buffer
	args := []string{"--env", filepath.Join(dir, "missing.env"), "--settings", filepath.Join(dir, "none.json"),
		"--mapping", "../../../mapping", "validate", dir, "--offline"}
	if code := run(context.Background(), args, &stdout, &stderr); code != exitProblems || !strings.Contains(stdout.String(), `"entity": "file"`) {
		t.Errorf("exit %d, out %s, err %s", code, stdout.String(), stderr.String())
	}
}
