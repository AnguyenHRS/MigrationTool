package transform

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"oxi2ohip/internal/oxi"
)

// ravrClosedDir holds the synthetic closings (see its README.md).
const ravrClosedDir = "testdata/ravr_closed"

func readRavrFolder(t *testing.T, dir string) []oxi.RavrFile {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*.xml"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no RAVR files in %s (%v)", dir, err)
	}
	pan := regexp.MustCompile(`\d{13,19}`)
	var files []oxi.RavrFile
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if pan.Match(raw) {
			t.Fatalf("%s holds a 13-19 digit number; mask it (testdata/README.md)", p)
		}
		f, err := oxi.ParseFile(p)
		if err != nil || f.Kind != oxi.KindRestriction {
			t.Fatalf("parse %s: %v (%v)", p, err, f)
		}
		files = append(files, oxi.RavrFile{Path: p, Ravr: f.Restriction, Unknown: f.Unknown})
	}
	return files
}

func checkRestrictionGolden(t *testing.T, files []oxi.RavrFile, opt RestrictionOptions, expected string) {
	t.Helper()
	res, ps := Restrictions(files, opt)
	if HasErrors(ps) {
		t.Fatalf("problems: %+v", ps)
	}
	got := encode(t, res)
	want, err := os.ReadFile(expected)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))) {
		t.Errorf("output differs from %s\n--- got\n%s", expected, got)
	}
	assertNoEmptyBodies(t, res)
}

// TestRestrictionGolden: acceptance check of phase 14a. The EH samples, replayed as one export
// offline (no business date), give exactly the signed-off result: no request, every file
// skipped with its reason. Skipped until testdata/expected/restriction/ is signed off.
func TestRestrictionGolden(t *testing.T) {
	expected := filepath.Join(testdataDir, "expected", "restriction", "result.json")
	if _, err := os.Stat(expected); os.IsNotExist(err) {
		t.Skip("testdata/expected/restriction/ not signed off yet")
	}
	files := readRavrFolder(t, filepath.Join(testdataDir, "samples", "restriction"))
	checkRestrictionGolden(t, files, restrictionOptions(t), expected)
}

// TestRestrictionClosedGolden: the synthetic closings (cancel, clear, split, block, business
// date) give their expected bodies.
func TestRestrictionClosedGolden(t *testing.T) {
	opt := restrictionOptions(t)
	opt.BusinessDate = "2027-01-01"
	checkRestrictionGolden(t, readRavrFolder(t, ravrClosedDir), opt, filepath.Join(ravrClosedDir, "expected.json"))
}
