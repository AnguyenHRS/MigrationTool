package oxi

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestRavrSamples: acceptance check of phase 14a "all RAVR samples parse with nothing unread".
// The round trip proves the struct keeps every value; Unknown must be empty.
func TestRavrSamples(t *testing.T) {
	for _, path := range sampleFiles(t, "restriction") {
		t.Run(filepath.Base(path), func(t *testing.T) {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			f, err := ParseFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if f.Kind != KindRestriction || f.Restriction == nil {
				t.Fatalf("kind = %s", f.Kind)
			}
			if len(f.Unknown) != 0 {
				t.Errorf("not read: %v", f.Unknown)
			}
			r := f.Restriction
			// The file name carries the OXI label: eh.ravr.<n>.xml.
			parts := strings.Split(strings.TrimSuffix(filepath.Base(path), ".xml"), ".")
			if want, _ := strconv.ParseInt(parts[len(parts)-1], 10, 64); r.Label != want {
				t.Errorf("label = %d, want %d", r.Label, want)
			}
			if r.HotelCode != "EH" || r.TimeSpan == nil || r.Code == "" {
				t.Errorf("hotel %q timespan %v code %q", r.HotelCode, r.TimeSpan, r.Code)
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

// TestRavrUnknownRoomType: a room element the struct does not know yet is reported, so the
// transformer can refuse a closing that would otherwise widen to the whole house.
func TestRavrUnknownRoomType(t *testing.T) {
	doc := `<?Label EH|RAVR|9|SUCCESS?><Ravr xmlns="ravr.fidelio.2.0"><roomType>DLX</roomType><currentRestrictionCode>CLOSED</currentRestrictionCode></Ravr>`
	f, err := parseBytes([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	if f.Kind != KindRestriction || f.Restriction.Label != 9 {
		t.Fatalf("kind %s label %d", f.Kind, f.Restriction.Label)
	}
	if len(f.Unknown) != 1 || !strings.Contains(f.Unknown[0], "roomType") {
		t.Errorf("unknown = %v", f.Unknown)
	}
}

func TestSortRavr(t *testing.T) {
	files := []RavrFile{
		{Path: "b", Ravr: &Ravr{Label: 2}},
		{Path: "c", Ravr: &Ravr{Label: 1}},
		{Path: "a", Ravr: &Ravr{Label: 2}},
	}
	SortRavr(files)
	var got []string
	for _, f := range files {
		got = append(got, f.Path)
	}
	if strings.Join(got, ",") != "c,a,b" {
		t.Errorf("order = %v", got)
	}
}
