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
		{"newest version failed", []Issue{errorOn("d:/x/new.xml")}, Facts{Groups: [][]string{{"d:/x/new.xml", "d:/x/old.xml"}}},
			map[string]string{"d:/x/new.xml": FileFailed, "d:/x/old.xml": FileFailed}},
		{"older version failed", []Issue{errorOn("d:/x/old.xml")}, Facts{Groups: [][]string{{"d:/x/new.xml", "d:/x/old.xml"}}},
			map[string]string{"d:/x/new.xml": FileFailed, "d:/x/old.xml": FileFailed}},
		{"newest version past", nil, Facts{Past: map[string]bool{"d:/x/new.xml": true}, Groups: [][]string{{"d:/x/new.xml", "d:/x/old.xml"}}},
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

// TestOfflineFilesPackageVersions: the versions of one package are one group, newest first.
// Its transaction code is not mapped: an error is never Ignore, so both versions are Failed
// together.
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
	opt.Package = transform.PackageOptions{Resolver: opt.Reservation.Resolver, HotelID: "AJM"}
	issues, facts := OfflineFiles(context.Background(), []string{older, newer}, opt)
	if len(facts.Groups) != 1 || len(facts.Groups[0]) != 2 {
		t.Fatalf("groups %v; issues %+v", facts.Groups, issues)
	}
	got := FileOutcomes([]string{older, newer}, issues, facts)
	if facts.Groups[0][0] != newer || facts.Past[newer] || got[older] != FileFailed || got[newer] != FileFailed {
		t.Errorf("outcomes %v, groups %v, past %v; issues %+v", got, facts.Groups, facts.Past, issues)
	}
}

// TestOfflineInactivePackageDetails: inactive price rows beside active ones are not migrated;
// the warning keeps the "not read by the tool" start the app's hide box filters on. A package
// with inactive rows only is created from them (phase 39d, VPIRH CHEGDC-EV): the transformer's
// warning says so (not hideable), and the file is not set aside as Ignore.
func TestOfflineInactivePackageDetails(t *testing.T) {
	inactive := `<InactivePackageDetails><PackageTieredDetail><PackageDetail><startDate>2021-12-24T00:00:00.000</startDate>` +
		`<endDate>2021-12-24T00:00:00.000</endDate><price>0</price></PackageDetail></PackageTieredDetail></InactivePackageDetails>`
	active := `<PackageDetails><PackageDetail><startDate>2025-01-01T00:00:00.000</startDate>` +
		`<endDate>2030-12-31T00:00:00.000</endDate><price>5</price></PackageDetail></PackageDetails>`
	pkg := func(body string) string {
		return `<?xml version="1.0" encoding="UTF-8"?><Package xmlns="packages.fidelio.3.0" calculationRule="A" postingRhythm="D">` +
			`<hotelCode>AJM</hotelCode><packageCode>PK1</packageCode>` + body + `</Package>`
	}
	for _, tt := range []struct {
		name, body, want string
	}{
		{"only inactive", inactive, "package has no active price rows (PackageDetails); created from its inactive price rows"},
		{"with active", active + inactive, "not read by the tool: inactive price rows are not migrated; the active PackageDetails are"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.ToSlash(filepath.Join(t.TempDir(), "p.xml"))
			writeFile(t, path, pkg(tt.body))
			opt := testOptions(t)
			opt.Package = transform.PackageOptions{Resolver: opt.Reservation.Resolver, HotelID: "AJM"}
			issues, facts := OfflineFiles(context.Background(), []string{path}, opt)
			if facts.Past[path] {
				t.Errorf("package set aside as having nothing to migrate")
			}
			got := ""
			for _, i := range issues {
				if i.Field == "InactivePackageDetails" {
					if i.Severity != transform.SeverityWarning {
						t.Errorf("severity %s", i.Severity)
					}
					got = i.Problem
				}
			}
			if got != tt.want {
				t.Errorf("got %q, want %q; issues %+v", got, tt.want, issues)
			}
		})
	}
}

// TestVersionNotes (2026-11-26): an older version Failed by the newest version's error gets a
// warning naming that version and its error; a version with its own error, and a group
// without any error, get none.
func TestVersionNotes(t *testing.T) {
	newer, older, other := "d:/x/vpirh.rate.31536732.xml", "d:/x/vpirh.rate.31536118.xml", "d:/x/vpirh.rate.1.xml"
	issues := []Issue{
		{Entity: "rate", File: newer, SrcID: "DISC-AI", Field: "roomTypeList", Severity: transform.SeverityError, Problem: `RoomTypesMapping.json: V5 code "GDN": no mapping`},
		{Entity: "rate", File: newer, SrcID: "DISC-AI", Severity: transform.SeverityError, Problem: "second error"},
	}
	facts := Facts{Groups: [][]string{{newer, older}, {other, "d:/x/vpirh.rate.0.xml"}}}
	got := VersionNotes(issues, facts)
	want := `an older version, not posted; version vpirh.rate.31536732.xml of rate DISC-AI has an error: RoomTypesMapping.json: V5 code "GDN": no mapping`
	if len(got) != 1 || got[0].File != older || got[0].Field != VersionField || got[0].Severity != transform.SeverityWarning || got[0].Problem != want {
		t.Errorf("notes %+v", got)
	}
	// The file stays Failed (a warning does not change the outcome).
	if o := FileOutcomes([]string{newer, older}, append(issues, got...), facts); o[older] != FileFailed {
		t.Errorf("outcomes %v", o)
	}
}
