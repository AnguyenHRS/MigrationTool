package oxi

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestPackageSamples: acceptance check of phase 15a "all package samples parse with nothing
// unread". The round trip proves the struct keeps every value; Unknown must be empty.
func TestPackageSamples(t *testing.T) {
	pan := regexp.MustCompile(`\d{13,19}`)
	for _, path := range sampleFiles(t, "package") {
		t.Run(filepath.Base(path), func(t *testing.T) {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if pan.Match(raw) {
				t.Fatal("sample holds a 13-19 digit number; mask it (testdata/README.md)")
			}
			f, err := ParseFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if f.Kind != KindPackage || f.Package == nil {
				t.Fatalf("kind = %s", f.Kind)
			}
			if len(f.Unknown) != 0 {
				t.Errorf("not read: %v", f.Unknown)
			}
			p := f.Package
			// The file name carries the OXI label: eh.packages.<n>.xml.
			parts := strings.Split(strings.TrimSuffix(filepath.Base(path), ".xml"), ".")
			if want, _ := strconv.ParseInt(parts[len(parts)-1], 10, 64); p.Label != want {
				t.Errorf("label = %d, want %d", p.Label, want)
			}
			if p.Code == "" || p.HotelCode != "EH" || len(p.Details) == 0 || p.TransactionCode == "" {
				t.Errorf("code %q hotel %q details %d department %q", p.Code, p.HotelCode, len(p.Details), p.TransactionCode)
			}
			out, err := xml.Marshal(p)
			if err != nil {
				t.Fatal(err)
			}
			if missing, extra := diff(leaves(t, raw), leaves(t, out)); len(missing)+len(extra) > 0 {
				t.Errorf("lost in parse: %v\nadded by parse: %v", missing, extra)
			}
		})
	}
}

// TestPackageAllowanceSample: the repeated alternates and the posting codes of BFADV land in
// their own fields, not in the header price.
func TestPackageAllowanceSample(t *testing.T) {
	f, err := ParseFile(filepath.Join(samplesDir, "package", "eh.packages.1538.xml"))
	if err != nil {
		t.Fatal(err)
	}
	p := f.Package
	if strings.Join(p.AlternateCodes, ",") != "2000,4500" || p.OverageCode != "9029" || p.ProfitCode != "7701" ||
		p.LossCode != "7700" || p.Allowance != "500000" || p.Details[0].Allowance != "500000" || p.ForecastGroup != "BKF" {
		t.Errorf("got %+v", p)
	}
}

// TestLatestPackages: of several files with one package code the highest OXI label wins,
// whatever the input order.
func TestLatestPackages(t *testing.T) {
	pf := func(path, code string, label int64) PackageFile {
		return PackageFile{Path: path, Package: &Package{Code: code, Label: label}}
	}
	for _, in := range [][]PackageFile{
		{pf("b.xml", "BF", 2), pf("a.xml", "BF", 3), pf("c.xml", "MP", 1)},
		{pf("c.xml", "MP", 1), pf("a.xml", "BF", 3), pf("b.xml", "BF", 2)},
	} {
		latest, superseded := LatestPackages(in)
		if len(latest) != 2 || latest[0].Path != "a.xml" || latest[1].Path != "c.xml" {
			t.Errorf("latest = %+v", latest)
		}
		if len(superseded) != 1 || superseded[0].Path != "b.xml" {
			t.Errorf("superseded = %+v", superseded)
		}
	}
}
