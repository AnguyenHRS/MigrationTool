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

// TestRateSamples: acceptance check of phase 13a "all rate samples parse with nothing
// unread". The round trip proves the struct keeps every value; Unknown must be empty.
func TestRateSamples(t *testing.T) {
	pan := regexp.MustCompile(`\d{13,19}`)
	for _, path := range sampleFiles(t, "rate") {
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
			if f.Kind != KindRate || f.Rate == nil {
				t.Fatalf("kind = %s", f.Kind)
			}
			if len(f.Unknown) != 0 {
				t.Errorf("not read: %v", f.Unknown)
			}
			r := f.Rate
			// The file name carries the OXI label: kibkk1.rate.<n>.xml.
			parts := strings.Split(strings.TrimSuffix(filepath.Base(path), ".xml"), ".")
			if want, _ := strconv.ParseInt(parts[len(parts)-1], 10, 64); r.Label != want {
				t.Errorf("label = %d, want %d", r.Label, want)
			}
			if r.Code != "BNB" || r.HotelCode != "KIBKK1" || len(r.Details) == 0 || len(r.RatePackages) != 1 || r.AdvBaseRateCode != "DAILY" {
				t.Errorf("code %q hotel %q details %d packages %d base %q", r.Code, r.HotelCode, len(r.Details), len(r.RatePackages), r.AdvBaseRateCode)
			}
			out, err := xml.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			if missing, extra := diff(leaves(t, raw), leaves(t, out)); len(missing)+len(extra) > 0 {
				t.Errorf("lost in parse: %v\nadded by parse: %v", missing, extra)
			}
		})
	}
}

func TestOXILabel(t *testing.T) {
	for _, tc := range []struct {
		doc  string
		want int64
	}{
		{`<?xml version="1.0"?><?Label KIBKK1|RATE|197384125|SUCCESS?><RateHeader/>`, 197384125},
		{`<?xml version="1.0"?><RateHeader/>`, 0},
		{`<?Label KIBKK1|RATE?><RateHeader/>`, 0},
		{`<?Label KIBKK1|RATE|x|SUCCESS?><RateHeader/>`, 0},
		{`<RateHeader/><?Label KIBKK1|RATE|5|SUCCESS?>`, 0}, // after the root: not the file's label
	} {
		if got := oxiLabel([]byte(tc.doc)); got != tc.want {
			t.Errorf("%s: got %d, want %d", tc.doc, got, tc.want)
		}
	}
}

// TestLatestRates: of several files with one rate code the highest OXI label wins
// (decisions.md 2026-10-25), whatever the input order.
func TestLatestRates(t *testing.T) {
	rf := func(path, code string, label int64) RateFile {
		return RateFile{Path: path, Rate: &RateHeader{Code: code, Label: label}}
	}
	in := []RateFile{
		rf("b.xml", "BNB", 197379736), rf("a.xml", "BNB", 197384125), rf("c.xml", "BNB", 197379563),
		rf("d.xml", "DAILY", 7), rf("e.xml", "DAILY", 7), // a tie keeps the later path
	}
	for _, order := range [][]int{{0, 1, 2, 3, 4}, {4, 3, 2, 1, 0}, {2, 0, 4, 1, 3}} {
		var files []RateFile
		for _, i := range order {
			files = append(files, in[i])
		}
		latest, superseded := LatestRates(files)
		if len(latest) != 2 || latest[0].Path != "a.xml" || latest[1].Path != "e.xml" {
			t.Errorf("order %v: latest %v", order, latest)
		}
		var paths []string
		for _, s := range superseded {
			paths = append(paths, s.Path)
		}
		if strings.Join(paths, ",") != "b.xml,c.xml,d.xml" {
			t.Errorf("order %v: superseded %v", order, paths)
		}
	}
}

// TestLatestRateSamples: of the three BNB samples, 197384125 is the version that is posted.
func TestLatestRateSamples(t *testing.T) {
	var files []RateFile
	for _, path := range sampleFiles(t, "rate") {
		f, err := ParseFile(path)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, RateFile{Path: path, Rate: f.Rate})
	}
	latest, superseded := LatestRates(files)
	if len(latest) != 1 || latest[0].Rate.Label != 197384125 || len(superseded) != len(files)-1 {
		t.Errorf("latest %+v, %d superseded", latest, len(superseded))
	}
}

// TestRateAmountsAreRead: phase 40a. The fields of a priced V5 rate (PDXSIN TCBAR) are read:
// detail amounts, occupancy, source code and the BAR / ROD / daily base offsets.
func TestRateAmountsAreRead(t *testing.T) {
	xml := `<RateHeader xmlns="rate.fidelio.6.0" rateStatus="ACTIVE"><rateCode>TCB</rateCode>
<sourceCode>TRP</sourceCode><RateDetails><RateDetail><rateCode>TCB</rateCode><startDate>2026-01-01</startDate>
<endDate>2026-12-31</endDate><roomTypeList>BKO</roomTypeList><rate1>999</rate1><rate2>998</rate2><rate3>997</rate3>
<rate4>996</rate4><rate5>995</rate5><extraBed>80</extraBed></RateDetail></RateDetails><minOccupancy>1</minOccupancy>
<maxOccupancy>3</maxOccupancy><rodBaseFltPct>FLT</rodBaseFltPct><rodBaseRounding>N</rodBaseRounding>
<bbarBaseFltPct>FLT</bbarBaseFltPct><bbarBaseRounding>N</bbarBaseRounding><bbarBaseAmount>0</bbarBaseAmount>
<dbaseFltPct>FLT</dbaseFltPct><dbaseRounding>N</dbaseRounding></RateHeader>`
	f, err := parseBytes([]byte(xml))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Unknown) > 0 {
		t.Errorf("unknown %q", f.Unknown)
	}
	r := f.Rate
	d := r.Details[0]
	if d.Rate1 != "999" || d.Rate5 != "995" || d.ExtraBed != "80" || r.MinOccupancy != "1" || r.MaxOccupancy != "3" || r.SourceCode != "TRP" {
		t.Errorf("rate %+v detail %+v", r, d)
	}
}
