package preflight

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/transform"
)

// TestFileOutcomes: the sorting rules of validate (decisions.md 2026-10-25).
func TestFileOutcomes(t *testing.T) {
	errorOn := func(file string) Issue { return Issue{File: file, Severity: transform.SeverityError} }
	warnOn := func(file string) Issue { return Issue{File: file, Severity: transform.SeverityWarning} }
	files := []string{`d:\x\a.xml`, "d:/x/b.xml", "d:/x/c.xml", "d:/x/new.xml", "d:/x/old.xml"}
	tests := []struct {
		name   string
		issues []Issue
		facts  Facts
		want   map[string]string // files not named are Ready
	}{
		{"clean", nil, Facts{}, nil},
		{"error, warning", []Issue{errorOn(`d:\x\a.xml`), warnOn("d:/x/b.xml")}, Facts{}, map[string]string{"d:/x/a.xml": FileFailed}},
		{"past", []Issue{warnOn("d:/x/c.xml")}, Facts{Past: map[string]bool{"d:/x/c.xml": true}}, map[string]string{"d:/x/c.xml": FileIgnore}},
		{"past with an error", []Issue{errorOn("d:/x/c.xml")}, Facts{Past: map[string]bool{"d:/x/c.xml": true}}, map[string]string{"d:/x/c.xml": FileFailed}},
		// Phase 59i: an older message is Ignore whatever the newest's outcome, and never drags it.
		{"newest version failed", []Issue{errorOn("d:/x/new.xml")}, Facts{Older: map[string]bool{"d:/x/old.xml": true}},
			map[string]string{"d:/x/new.xml": FileFailed, "d:/x/old.xml": FileIgnore}},
		{"older version with an error", []Issue{errorOn("d:/x/old.xml")}, Facts{Older: map[string]bool{"d:/x/old.xml": true}},
			map[string]string{"d:/x/old.xml": FileIgnore}},
		{"newest version past", nil, Facts{Past: map[string]bool{"d:/x/new.xml": true}, Older: map[string]bool{"d:/x/old.xml": true}},
			map[string]string{"d:/x/new.xml": FileIgnore, "d:/x/old.xml": FileIgnore}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := FileOutcomes(files, tc.issues, tc.facts)
			if len(got) != len(files) {
				t.Fatalf("%d outcomes for %d files: %v", len(got), len(files), got)
			}
			for f, o := range got {
				want := tc.want[f]
				if want == "" {
					want = FileReady
				}
				if o != want {
					t.Errorf("%s: %s, want %s", f, o, want)
				}
			}
		})
	}
	// An error that names no file cannot be pinned on one: nothing is sorted.
	if got := FileOutcomes(files, []Issue{errorOn("d:/x/a.xml"), {Severity: transform.SeverityError, Problem: "not enough rooms"}}, Facts{}); got != nil {
		t.Errorf("an error without a file sorted %v", got)
	}
}

// TestOfflineFilesPastStay: an in-house stay that departed by the business date is Ignore,
// with one warning; its embedded guest is not validated (it is not created from it).
func TestOfflineFilesPastStay(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "r.xml")
	writeFile(t, f, strings.Replace(reservationXML("", "SUAT"), `reservationStatusType="RESERVED"`, `reservationStatusType="INHOUSE"`, 1))
	opt := testOptions(t)
	opt.Reservation.BusinessDate = "2026-07-02"
	issues, facts := OfflineFiles(context.Background(), []string{f}, opt)
	if len(issues) != 1 || !strings.Contains(issues[0].Problem, "the stay is over") || !facts.Past[filepath.ToSlash(f)] {
		t.Fatalf("issues %+v, facts %+v", issues, facts)
	}
	if got := FileOutcomes([]string{f}, issues, facts); got[filepath.ToSlash(f)] != FileIgnore {
		t.Errorf("outcomes %v", got)
	}
	opt.Reservation.BusinessDate = "2026-07-01" // one night left: posted
	if _, facts := OfflineFiles(context.Background(), []string{f}, opt); facts.Past[filepath.ToSlash(f)] {
		t.Error("a stay with a night left is past")
	}
}

// TestOfflineFilesPackageVersions: of two versions of one package the older is Ignore (phase
// 59i). Every detail of the sample ends before the business date, but its transaction code is
// not mapped: an error is never Ignore, so the newest is Failed; the older is Ignore all the same
// (it no longer follows the newest).
func TestOfflineFilesPackageVersions(t *testing.T) {
	dir := t.TempDir()
	src, err := os.ReadFile(filepath.Join(testdataDir, "samples", "package", "eh.packages.1521.xml"))
	if err != nil {
		t.Fatal(err)
	}
	older := filepath.ToSlash(filepath.Join(dir, "p1.xml"))
	newer := filepath.ToSlash(filepath.Join(dir, "p2.xml"))
	writeFile(t, older, string(src))
	writeFile(t, newer, string(src)) // same OXI label: the later path is the newest
	opt := testOptions(t)
	opt.Package = transform.PackageOptions{Resolver: opt.Reservation.Resolver, HotelID: "AJM", BusinessDate: "2099-01-01"}
	issues, facts := OfflineFiles(context.Background(), []string{older, newer}, opt)
	if !facts.Older[older] || facts.Older[newer] {
		t.Fatalf("older %v; issues %+v", facts.Older, issues)
	}
	got := FileOutcomes([]string{older, newer}, issues, facts)
	if facts.Past[newer] || got[older] != FileIgnore || got[newer] != FileFailed {
		t.Errorf("outcomes %v, past %v; issues %+v", got, facts.Past, issues)
	}
}
