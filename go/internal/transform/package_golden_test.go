package transform

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"oxi2ohip/internal/oxi"
)

// packageCatalogueDir holds the test-only EH transaction codes (see its README.md).
const packageCatalogueDir = "testdata/package-catalogue"

func packageGoldenOptions(t *testing.T) PackageOptions {
	t.Helper()
	return PackageOptions{Resolver: goldenResolver(t, packageCatalogueDir), HotelID: "EH"}
}

// TestPackageGolden: acceptance check of phase 15a. Every EH package sample gives exactly its
// signed-off postPackage body (offline: no business date, so every detail), without error
// problems or empty values. Skipped until testdata/expected/package/ is signed off.
func TestPackageGolden(t *testing.T) {
	expected := filepath.Join(testdataDir, "expected", "package")
	if _, err := os.Stat(expected); os.IsNotExist(err) {
		t.Skip("testdata/expected/package/ not signed off yet")
	}
	opt := packageGoldenOptions(t)
	samples, err := filepath.Glob(filepath.Join(testdataDir, "samples", "package", "*.xml"))
	if err != nil || len(samples) == 0 {
		t.Fatalf("no package samples (%v)", err)
	}
	pan := regexp.MustCompile(`\d{13,19}`)
	for _, path := range samples {
		name := strings.TrimSuffix(filepath.Base(path), ".xml")
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if pan.Match(raw) {
				t.Fatal("sample holds a 13-19 digit number; mask it (testdata/README.md)")
			}
			f, err := oxi.ParseFile(path)
			if err != nil || f.Kind != oxi.KindPackage {
				t.Fatalf("parse: %v (%v)", err, f)
			}
			body, ps := Package(f.Package, opt)
			if HasErrors(ps) || body == nil {
				t.Fatalf("problems: %+v", ps)
			}
			got := encode(t, body)
			want, err := os.ReadFile(filepath.Join(expected, name+".json"))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))) {
				t.Errorf("output differs from expected/package/%s.json\n--- got\n%s", name, got)
			}
			assertNoEmptyValues(t, got)
		})
	}
}
