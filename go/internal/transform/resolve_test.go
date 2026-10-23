package transform

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/mapping"
)

// TestResolverTargetInCloud: an explicit mapping target the cloud lacks is an error before
// posting (found in 8b and 8d: GCORB -> FIX_ME, GCOR and GRPS passed validate on UAT); a file
// whose cloud list the catalogue does not hold is not checked.
func TestResolverTargetInCloud(t *testing.T) {
	dir := t.TempDir()
	files, err := filepath.Glob(filepath.Join(mappingDir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Base(f) == "MarketCodesMapping.json" {
			// V5 ZZTEST is mapped to a cloud code that no catalogue holds.
			b = []byte(strings.Replace(string(b), `"collection": {`, `"collection": {"NOT-IN-CLOUD": ["ZZTEST"],`, 1))
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(f)), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	set, err := mapping.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	cat, err := catalogue.Read(filepath.Join(testdataDir, "catalogue"))
	if err != nil {
		t.Fatal(err)
	}
	r := Resolver{Mapping: set, Catalogue: cat}
	if _, err := r.Code(mapMarket, "ZZTEST"); !errors.Is(err, mapping.ErrUnmapped) || !strings.Contains(err.Error(), "NOT-IN-CLOUD") {
		t.Errorf("target missing in the cloud: %v", err)
	}
	if c, err := r.Code(mapMarket, "OPRO"); err != nil || c == "" {
		t.Errorf("mapped target in the cloud: %q %v", c, err)
	}
	// BookingMedium has no cloud list: explicit mappings stay unchecked.
	if c, err := r.Code(mapBookingMedium, "EM"); err != nil || c != "EM" {
		t.Errorf("file without a cloud list: %q %v", c, err)
	}
	// Without a catalogue nothing can be checked (offline transform without --catalogue).
	if c, err := (Resolver{Mapping: set}).Code(mapMarket, "ZZTEST"); err != nil || c != "NOT-IN-CLOUD" {
		t.Errorf("no catalogue: %q %v", c, err)
	}
}

// TestResolverSeen: the hook hears every non-empty code with its file and changes no result.
func TestResolverSeen(t *testing.T) {
	set, err := mapping.Load(mappingDir)
	if err != nil {
		t.Fatal(err)
	}
	var heard []string
	plain := Resolver{Mapping: set}
	hooked := Resolver{Mapping: set, Seen: func(file, v5 string) { heard = append(heard, file+":"+v5) }}
	for _, v5 := range []string{"E", "ZZNOPE", ""} {
		a, errA := plain.Code("LanguageMappings", v5)
		b, errB := hooked.Code("LanguageMappings", v5)
		if a != b || (errA == nil) != (errB == nil) {
			t.Errorf("%q: %q/%v vs %q/%v", v5, a, errA, b, errB)
		}
	}
	if strings.Join(heard, ",") != "LanguageMappings:E,LanguageMappings:ZZNOPE" {
		t.Errorf("heard %v", heard)
	}
}
