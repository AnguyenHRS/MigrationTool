package transform

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // Asia/Bangkok must load on Windows, which has no zoneinfo

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/jsonout"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/oxi"
)

const (
	testdataDir = "../../../testdata"
	mappingDir  = "../../../mapping"
)

// goldenOptions are the settings the expected files were curated with: hotel AJM in
// Thailand (+07:00, as the original tool stamped), reference catalogue, no defaults.
func goldenOptions(t *testing.T) ProfileOptions {
	t.Helper()
	set, err := mapping.Load(mappingDir)
	if err != nil {
		t.Fatal(err)
	}
	cat, err := catalogue.Read(filepath.Join(testdataDir, "catalogue"))
	if err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocation("Asia/Bangkok")
	if err != nil {
		t.Fatal(err)
	}
	return ProfileOptions{Resolver: Resolver{Mapping: set, Catalogue: cat}, HotelID: "AJM", Location: loc}
}

func encode(t *testing.T, v any) []byte {
	t.Helper()
	b, err := jsonout.Marshal(v) // the CLI's encoder, so the test sees the CLI's bytes
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestProfileGolden: acceptance check of phase 4b. Every sample must give exactly its
// signed-off expected file, with no error problems.
func TestProfileGolden(t *testing.T) {
	opt := goldenOptions(t)
	samples, err := filepath.Glob(filepath.Join(testdataDir, "samples", "profile", "*.xml"))
	if err != nil || len(samples) == 0 {
		t.Fatalf("no profile samples (%v)", err)
	}
	for _, path := range samples {
		id := strings.TrimSuffix(filepath.Base(path), ".xml")
		t.Run(id, func(t *testing.T) {
			body, ps := transformFile(t, path, opt)
			if HasErrors(ps) {
				t.Errorf("problems: %+v", ps)
			}
			got := encode(t, body)
			want, err := os.ReadFile(filepath.Join(testdataDir, "expected", "profile", id+".json"))
			if err != nil {
				t.Fatal(err)
			}
			// A Windows checkout with core.autocrlf turns the LF files into CRLF.
			want = bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))
			if !bytes.Equal(got, want) {
				t.Errorf("output differs from expected/profile/%s.json\n--- got\n%s", id, got)
			}
			assertNoEmptyValues(t, got)
		})
	}
}

func transformFile(t *testing.T, path string, opt ProfileOptions) (*ProfileBody, []Problem) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	p, err := oxi.ParseProfile(f)
	if err != nil {
		t.Fatal(err)
	}
	return Profile(p, opt)
}

// assertNoEmptyValues: hard rule 1 and known bug 1. No "", no null, no empty list or
// object anywhere in a body.
func assertNoEmptyValues(t *testing.T, body []byte) {
	t.Helper()
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatal(err)
	}
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch x := v.(type) {
		case nil:
			t.Errorf("%s is null", path)
		case string:
			if strings.TrimSpace(x) == "" {
				t.Errorf("%s is an empty string", path)
			}
		case []any:
			if len(x) == 0 {
				t.Errorf("%s is an empty list", path)
			}
			for i, e := range x {
				walk(fmt.Sprintf("%s[%d]", path, i), e)
			}
		case map[string]any:
			if len(x) == 0 {
				t.Errorf("%s is an empty object", path)
			}
			for k, e := range x {
				walk(path+"."+k, e)
			}
		}
	}
	walk("$", v)
}
