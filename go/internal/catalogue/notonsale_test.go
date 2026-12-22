package catalogue

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/catalogue/catalogtest"
	"oxi2ohip/internal/mapping"
)

// Phase 61a: the rates OPERA Cloud has but does not sell on the business date are a list of
// their own. In the fake cloud PROMO has ended and SUMMER has not started.

func TestNotOnSale(t *testing.T) {
	cat, err := fetchFake(t, &catalogtest.Server{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := cat.Write(dir); err != nil {
		t.Fatal(err)
	}
	back, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]*Catalogue{"fetched": cat, "read back": back} {
		promo, off := c.NotOnSale("RatePlanMapping.json", "PROMO")
		if !off || promo.SellPeriod() != "sell period 2025-03-01 to 2025-03-31" {
			t.Errorf("%s: PROMO %+v, %v", name, promo, off)
		}
		if summer, off := c.NotOnSale("RatePlanMapping", "SUMMER"); !off || summer.SellPeriod() != "sell period from 2030-06-01" {
			t.Errorf("%s: SUMMER %+v, %v", name, summer, off)
		}
		for file, code := range map[string]string{"RatePlanMapping": "BAR1", "RoomTypesMapping": "PROMO", "NoSuchMapping": "PROMO"} {
			if _, off := c.NotOnSale(file, code); off {
				t.Errorf("%s: %s of %s is not on sale", name, code, file)
			}
		}
		in, exists := c.InCloud("RatePlanMapping"), c.Exists("RatePlanMapping")
		if in("PROMO") || !exists("PROMO") || !in("BAR1") || !exists("BAR1") || exists("NOSUCH") {
			t.Errorf("%s: InCloud and Exists do not tell the two lists apart", name)
		}
		// The mapping editor offers them, last and marked.
		items := c.Items("RatePlanMapping")
		if len(items) != 4 || items[2].Code != "PROMO" || items[2].Description != "Old promotion (not on sale, sell period 2025-03-01 to 2025-03-31)" ||
			items[3].Description != "(not on sale, sell period from 2030-06-01)" {
			t.Errorf("%s: items %+v", name, items)
		}
	}
	if cat.Exists("BookingMediumMapping") != nil {
		t.Error("Exists for a file without a cloud list")
	}
}

// TestSnapshotBeforeNotOnSale: a snapshot saved before the list existed still loads, and stays
// one when it is written again (catalogue from-mapping copies lists of such a snapshot).
func TestSnapshotBeforeNotOnSale(t *testing.T) {
	cat, err := fetchFake(t, &catalogtest.Server{})
	if err != nil {
		t.Fatal(err)
	}
	old := t.TempDir()
	if err := cat.Write(old); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(old, "ratePlansNotOnSale.json")); err != nil {
		t.Fatal(err)
	}
	read, err := Read(old)
	if err != nil {
		t.Fatal(err)
	}
	if _, off := read.NotOnSale("RatePlanMapping", "PROMO"); off || read.Exists("RatePlanMapping")("PROMO") || len(read.Items("RatePlanMapping")) != 2 {
		t.Error("a rate not on sale is known without the list")
	}
	set, err := mapping.Load("../mapping/testdata/mapping")
	if err != nil {
		t.Fatal(err)
	}
	from, err := FromMapping(set, read)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]*Catalogue{"read": read, "from mapping": from} {
		dir := t.TempDir()
		if err := c.Write(dir); err != nil {
			t.Fatal(err)
		}
		if _, err := Read(dir); err != nil {
			t.Errorf("%s, written again: %v", name, err)
		}
		if _, err := os.Stat(filepath.Join(dir, "ratePlansNotOnSale.json")); !os.IsNotExist(err) {
			t.Errorf("%s: the unknown list was written", name)
		}
	}
}

// TestCheckMappingNotOnSale: a mapping or a default value to such a rate is a warning.
func TestCheckMappingNotOnSale(t *testing.T) {
	cat, err := fetchFake(t, &catalogtest.Server{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "RatePlanMapping.json"),
		[]byte(`{"defaultValue":"SUMMER","migrateAsIs":false,"collection":{"PROMO":["OLD"],"SUMMER":[],"GONE":["X"],"BAR1":["B"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	set, err := mapping.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	problems, _ := CheckMapping(set, cat, true)
	got := map[string]string{}
	for _, p := range problems {
		got[p.Code] = p.Severity + ": " + p.Problem
		if p.Severity == mapping.SeverityWarning && strings.Contains(p.Problem, "not in the cloud list") {
			t.Errorf("a warning reads as a missing code: %+v", p)
		}
	}
	want := map[string]string{
		"PROMO":  "warning: the rate exists in OPERA Cloud but is not on sale (sell period 2025-03-01 to 2025-03-31): only reservations can use it",
		"SUMMER": "warning: the rate exists in OPERA Cloud but is not on sale (sell period from 2030-06-01): only reservations can use it",
		"GONE":   "error: cloud code not in the cloud list ratePlans",
	}
	if len(got) != len(want) {
		t.Errorf("problems %+v", problems)
	}
	for code, w := range want {
		if got[code] != w {
			t.Errorf("%s: %q, want %q", code, got[code], w)
		}
	}
	for _, c := range MappingCoverage(set, cat) {
		if c.File == "RatePlanMapping.json" && (c.Found != 3 || c.Keys != 4) {
			t.Errorf("coverage %+v", c)
		}
	}
}
