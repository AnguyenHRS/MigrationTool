package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPostDryRun: acceptance check "post --dry-run <folder> writes the planned requests to
// a run folder". The Agoda agent's unmapped commission 18% is only a warning; the 5
// rebooked reservations wait on routing payee 4052972, so the exit code is 1.
func TestPostDryRun(t *testing.T) {
	dir := t.TempDir()
	flat := flatSamples(t)
	storePath := filepath.Join(dir, "runs", "store.db")
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(`{"createProfileFromReservationXML": true, "hotelTimeZone": "Asia/Bangkok", "defaultLanguage": "E", "workers": 2}`), 0o644)
	args := []string{
		"--env", filepath.Join(dir, "missing.env"), "--settings", settings, "--store", storePath,
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue",
		"post", "--dry-run", flat,
	}
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), args, &stdout, &stderr)
	if code != exitProblems {
		t.Fatalf("exit %d; stderr %s", code, stderr.String())
	}
	var s struct {
		Mode     string
		Out      string
		Requests int
		Problems struct{ Errors int }
		Profiles struct{ Planned, Invalid int }
		Blocks   struct{ Planned, Invalid int }
		Waiting  []struct {
			SrcID   string
			Missing []string
		}
	}
	if err := json.Unmarshal(stdout.Bytes(), &s); err != nil {
		t.Fatalf("summary: %v\n%s", err, stdout.String())
	}
	if s.Mode != "dry-run" || filepath.Dir(s.Out) != filepath.Dir(storePath) || s.Requests != 159 || s.Profiles.Planned != 75 || s.Blocks.Planned != 3 || s.Profiles.Invalid != 0 || len(s.Waiting) != 5 || s.Problems.Errors != 0 {
		t.Errorf("summary = %+v", s)
	}
	reqs, _ := filepath.Glob(filepath.Join(s.Out, "requests", "*.json"))
	// 139 for profiles and reservations + 6 block profiles + 3 blocks with their grid and status
	// change + 3 negotiated-rate links of block profiles (GCORB, GINEA, GGOVB; phase 17g).
	if len(reqs) != 159 { // 157 + 2 postPreference (phase 17r)
		t.Errorf("%d request files", len(reqs))
	}
	for _, f := range []string{"summary.json", "problems.json"} {
		if _, err := os.Stat(filepath.Join(s.Out, f)); err != nil {
			t.Error(err)
		}
	}
	if p := string(mustReadFile(t, filepath.Join(s.Out, "problems.json"))); !strings.Contains(p, `"code": "18%"`) || !strings.Contains(p, `"severity": "warning"`) {
		t.Error("commission warning not reported")
	}
	if _, err := os.Stat(storePath); !os.IsNotExist(err) {
		t.Error("dry run created the job store")
	}

	// A live post needs the connection; without .env it stops before touching the store.
	stderr.Reset()
	live := []string{"--env", filepath.Join(dir, "missing.env"), "--store", storePath, "post", flat}
	if code := run(context.Background(), live, &stdout, &stderr); code != exitError || !strings.Contains(stderr.String(), "env") {
		t.Errorf("post without .env: exit %d, %s", code, stderr.String())
	}
	if _, err := os.Stat(storePath); !os.IsNotExist(err) {
		t.Error("failed live post created the job store")
	}
}

func mustReadFile(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// flatSamples copies every sample of testdata/samples (which keeps them in subfolders) into one
// folder, as post reads the top level only.
func flatSamples(t *testing.T) string {
	t.Helper()
	out := t.TempDir()
	files, err := xmlFiles("../../../testdata/samples", true)
	if err != nil || len(files) == 0 {
		t.Fatalf("samples: %v", err)
	}
	for _, f := range files {
		if k := filepath.Base(filepath.Dir(f)); k == "rate" || k == "package" || k == "reservation-ogp" {
			continue // KIBKK1 rates, EH packages, OGP reservations beyond the legacy set: their codes are not in the shared catalogue (own tests)
		}
		name := filepath.Base(filepath.Dir(f)) + "-" + filepath.Base(f)
		if err := os.WriteFile(filepath.Join(out, name), mustReadFile(t, f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// nonRateSamples is testdata/samples without samples/rate and samples/package: the KIBKK1 rate
// codes and the EH transaction codes are not in the shared catalogue (another property's codes);
// the orchestrator and transform tests resolve them with their own lists.
func nonRateSamples(t *testing.T) string {
	t.Helper()
	out := t.TempDir()
	files, err := xmlFiles("../../../testdata/samples", true)
	if err != nil || len(files) == 0 {
		t.Fatalf("samples: %v", err)
	}
	for _, f := range files {
		kind := filepath.Base(filepath.Dir(f))
		if kind == "rate" || kind == "package" || kind == "reservation-ogp" {
			continue
		}
		if err := os.MkdirAll(filepath.Join(out, kind), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(out, kind, filepath.Base(f)), mustReadFile(t, f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// TestXMLFiles: the top level only, or with subfolders; Success, Failed, Pending and Ignore
// (any case) are never read.
// TestPostDryRunRestrictions: the dry run of the synthetic closings (offline, so no business
// date cut) writes their requests and the restriction counts; the block one waits for GRP1.
func TestPostDryRunRestrictions(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(settings, []byte(`{"hotelTimeZone": "Asia/Bangkok"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	args := []string{
		"--env", filepath.Join(dir, "missing.env"), "--settings", settings, "--store", filepath.Join(dir, "runs", "store.db"),
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue",
		"post", "--dry-run", "../transform/testdata/ravr_closed",
	}
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), args, &stdout, &stderr); code != exitOK && code != exitProblems {
		t.Fatalf("exit %d; stderr %s", code, stderr.String())
	}
	var s struct {
		Out          string
		Requests     int
		Restrictions struct{ Files, NoEffect, Planned, Waiting, Invalid int }
	}
	if err := json.Unmarshal(stdout.Bytes(), &s); err != nil {
		t.Fatalf("summary: %v\n%s", err, stdout.String())
	}
	r := s.Restrictions
	if s.Requests != 8 || r.Files != 6 || r.NoEffect != 2 || r.Planned != 4 || r.Waiting != 1 || r.Invalid != 0 {
		t.Errorf("summary %+v", s)
	}
	reqs, _ := filepath.Glob(filepath.Join(s.Out, "requests", "*-restriction-*.json"))
	if len(reqs) != 8 {
		t.Errorf("%d restriction request files", len(reqs))
	}
}

func TestXMLFiles(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"a.xml", "B.XML", "notes.txt", "Backup/c.xml", "Success/d.xml", "pending/e.xml", "Failed/x/f.xml", "IGNORE/h.xml", "deep/more/g.xml"} {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o755)
		os.WriteFile(filepath.Join(dir, f), []byte("<x/>"), 0o644)
	}
	names := func(files []string) string {
		var out []string
		for _, f := range files {
			rel, _ := filepath.Rel(dir, f)
			out = append(out, filepath.ToSlash(rel))
		}
		return strings.Join(out, ",")
	}
	top, _ := xmlFiles(dir, false)
	all, _ := xmlFiles(dir, true)
	if names(top) != "B.XML,a.xml" {
		t.Errorf("top level %s", names(top))
	}
	if names(all) != "B.XML,Backup/c.xml,a.xml,deep/more/g.xml" {
		t.Errorf("with subfolders %s", names(all))
	}
}
