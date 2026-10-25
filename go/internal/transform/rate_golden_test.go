package transform

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/oxi"
)

// rateCatalogueDir holds the test-only KIBKK1 lists (see its README.md).
const rateCatalogueDir = "testdata/rate-catalogue"

// rateGoldenOptions resolves against the shared reference catalogue with the KIBKK1 lists of
// rateCatalogueDir merged in: the shared one is built from another property's mappings.
func rateGoldenOptions(t *testing.T) RateOptions {
	t.Helper()
	return RateOptions{Resolver: goldenResolver(t, rateCatalogueDir), HotelID: "KIBKK1"}
}

// goldenResolver resolves against a copy of the shared reference catalogue with the lists of
// extraDir (test-only codes of the sample's property) merged in.
func goldenResolver(t *testing.T, extraDir string) Resolver {
	t.Helper()
	set, err := mapping.Load(mappingDir)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	shared := filepath.Join(testdataDir, "catalogue")
	files, err := filepath.Glob(filepath.Join(shared, "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no catalogue in %s (%v)", shared, err)
	}
	type list struct {
		Items  []catalogue.Item `json:"items"`
		List   string           `json:"list"`
		Source string           `json:"source"`
	}
	for _, path := range files {
		var l list
		readJSON(t, path, &l)
		extra := filepath.Join(extraDir, filepath.Base(path))
		if _, err := os.Stat(extra); err == nil {
			var x list
			readJSON(t, extra, &x)
			l.Items = append(l.Items, x.Items...)
		}
		data, err := json.Marshal(l)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(path)), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cat, err := catalogue.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	return Resolver{Mapping: set, Catalogue: cat}
}

func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

// TestRateGolden: acceptance check of phase 13a. Every masked KIBKK1 rate sample gives exactly
// its signed-off create body and schedules (offline: no business date, so every detail),
// without error problems or empty values. Skipped until testdata/expected/rate/ is signed off.
func TestRateGolden(t *testing.T) {
	expected := filepath.Join(testdataDir, "expected", "rate")
	if _, err := os.Stat(expected); os.IsNotExist(err) {
		t.Skip("testdata/expected/rate/ not signed off yet")
	}
	opt := rateGoldenOptions(t)
	samples, err := filepath.Glob(filepath.Join(testdataDir, "samples", "rate", "*.xml"))
	if err != nil || len(samples) == 0 {
		t.Fatalf("no rate samples (%v)", err)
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
			if err != nil || f.Kind != oxi.KindRate {
				t.Fatalf("parse: %v (%v)", err, f)
			}
			plan, ps := RatePlanCreate(f.Rate, opt)
			if HasErrors(ps) || plan == nil {
				t.Fatalf("problems: %+v", ps)
			}
			sched, ps := RateSchedules(f.Rate, opt)
			if HasErrors(ps) || sched == nil {
				t.Fatalf("problems: %+v", ps)
			}
			for _, c := range []struct {
				file string
				v    any
			}{{name + ".json", plan}, {name + ".schedules.json", sched}} {
				got := encode(t, c.v)
				want, err := os.ReadFile(filepath.Join(expected, c.file))
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(got, bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))) {
					t.Errorf("output differs from expected/rate/%s\n--- got\n%s", c.file, got)
				}
				assertNoEmptyValues(t, got)
			}
		})
	}
}
