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

// TestPackageGroupSamples (phase 39): the VPIRH package groups parse with nothing unread, their
// members in Members, in export order.
func TestPackageGroupSamples(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "transform", "testdata", "packagegroup", "*.xml"))
	if err != nil || len(paths) != 3 {
		t.Fatalf("samples %v %v", paths, err)
	}
	for _, path := range paths {
		f, err := ParseFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if len(f.Unknown) != 0 {
			t.Errorf("%s not read: %v", path, f.Unknown)
		}
		p := f.Package
		if !p.IsGroup() || p.Code == "" || len(p.Members) < 2 || len(p.Details) != 0 {
			t.Errorf("%s: %+v", path, p)
		}
		raw, _ := os.ReadFile(path)
		out, err := xml.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		if missing, extra := diff(leaves(t, raw), leaves(t, out)); len(missing)+len(extra) > 0 {
			t.Errorf("%s lost in parse: %v\nadded by parse: %v", path, missing, extra)
		}
	}
	f, _ := ParseFile(filepath.Join("..", "transform", "testdata", "packagegroup", "vpirh.packages.31504225.xml"))
	if got := strings.Join(f.Package.Members, ","); f.Package.Code != "BB-BPV-OTA" || got != "BFBPVADOT,BFBPVCDOT" {
		t.Errorf("BB-BPV-OTA members %s", got)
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

// TestPackageBucketPrices (phase 38d): bucket2Price and bucket3Price are read, nothing left
// unread (VPIRH BVHAVCD shape).
func TestPackageBucketPrices(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.xml")
	src := `<?xml version = '1.0' encoding = 'UTF-8'?><?Label VPIRH|PACKAGES|7|SUCCESS?>
<Package xmlns="packages.fidelio.3.0" calculationRule="C" packageElement="ELEMENT"><packageCode>BVHAVCD</packageCode>
<PackageDetails><PackageDetail><startDate>2019-09-13T00:00:00.000</startDate><endDate>2020-07-31T00:00:00.000</endDate>
<price>0</price><bucket2Price>30.8</bucket2Price><bucket3Price>4</bucket3Price></PackageDetail></PackageDetails></Package>`
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := ParseFile(path)
	if err != nil {
		t.Fatal(err)
	}
	d := f.Package.Details[0]
	if len(f.Unknown) != 0 || d.Price != "0" || d.Bucket2Price != "30.8" || d.Bucket3Price != "4" {
		t.Errorf("unknown %v detail %+v", f.Unknown, d)
	}
}

// TestPackageCustomScheduleParse (phase 38e): both V5 custom schedule elements are read,
// nothing left unread (VPIRH LEPAIAD shape).
func TestPackageCustomScheduleParse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.xml")
	src := `<?xml version = '1.0' encoding = 'UTF-8'?><?Label VPIRH|PACKAGES|7|SUCCESS?>
<Package xmlns="packages.fidelio.3.0" calculationRule="A" postingRhythm="C" packageElement="ELEMENT"><packageCode>LEPAIAD</packageCode>
<customPostingRhythm>00000010000000</customPostingRhythm>
<PostingRhythmAttributes><customPostingSchedule>00000010000001</customPostingSchedule></PostingRhythmAttributes></Package>`
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := ParseFile(path)
	if err != nil {
		t.Fatal(err)
	}
	p := f.Package
	if len(f.Unknown) != 0 || p.PostingRhythm != "C" || p.CustomRhythm != "00000010000000" || p.CustomSchedule != "00000010000001" {
		t.Errorf("unknown %v package %+v", f.Unknown, p)
	}
}

// TestPackageInactiveOnlyParse (phase 39d): an export with inactive price rows only (VPIRH
// CHEGDC-EV shape) takes them as its details; beside active rows they stay apart. Nothing is
// left unread either way.
func TestPackageInactiveOnlyParse(t *testing.T) {
	inactive := `<InactivePackageDetails>` +
		`<PackageTieredDetail><PackageDetail><startDate>2020-09-21T00:00:00.000</startDate><endDate>2020-12-23T00:00:00.000</endDate>` +
		`<price>0</price><bucket2Price>0</bucket2Price></PackageDetail></PackageTieredDetail>` +
		`<PackageTieredDetail><PackageDetail><startDate>2021-12-24T00:00:00.000</startDate><endDate>2021-12-24T00:00:00.000</endDate>` +
		`<price>0</price><bucket2Price>42.68</bucket2Price></PackageDetail></PackageTieredDetail>` +
		`<PackageTieredDetail><PackageDetail><startDate>2021-12-25T00:00:00.000</startDate><endDate>2030-09-21T00:00:00.000</endDate>` +
		`<price>0</price></PackageDetail></PackageTieredDetail></InactivePackageDetails>`
	active := `<PackageDetails><PackageDetail><startDate>2025-01-01T00:00:00.000</startDate>` +
		`<endDate>2030-12-31T00:00:00.000</endDate><price>5</price></PackageDetail></PackageDetails>`
	parse := func(body string) *File {
		path := filepath.Join(t.TempDir(), "p.xml")
		src := `<?xml version = '1.0' encoding = 'UTF-8'?><?Label VPIRH|PACKAGES|31503896|SUCCESS?>` +
			`<Package xmlns="packages.fidelio.3.0" calculationRule="C" postingRhythm="D" packageElement="ELEMENT">` +
			`<packageCode>CHEGDC-EV</packageCode>` + body + `<containsInactiveDetails>1</containsInactiveDetails></Package>`
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		f, err := ParseFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	f := parse(inactive)
	p := f.Package
	if len(f.Unknown) != 0 || !p.FromInactive || len(p.Details) != 3 || p.Details[1].Bucket2Price != "42.68" ||
		p.Details[2].End != "2030-09-21T00:00:00.000" {
		t.Errorf("only inactive: unknown %v package %+v", f.Unknown, p)
	}
	f = parse(active + inactive)
	p = f.Package
	if len(f.Unknown) != 0 || p.FromInactive || len(p.Details) != 1 || p.Details[0].Price != "5" || len(p.Inactive) != 3 {
		t.Errorf("with active: unknown %v package %+v", f.Unknown, p)
	}
}
