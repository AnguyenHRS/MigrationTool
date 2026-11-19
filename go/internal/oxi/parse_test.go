package oxi

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const samplesDir = "../../../testdata/samples"

func sampleFiles(t *testing.T, kind string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(samplesDir, kind, "*.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatalf("no samples in %s/%s", samplesDir, kind)
	}
	return files
}

// TestAllSamplesParse: acceptance check "all files in testdata/samples parse".
func TestAllSamplesParse(t *testing.T) {
	for _, kind := range []Kind{KindProfile, KindReservation} {
		for _, path := range sampleFiles(t, string(kind)) {
			t.Run(string(kind)+"/"+filepath.Base(path), func(t *testing.T) {
				f, err := ParseFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if f.Kind != kind {
					t.Fatalf("kind = %s", f.Kind)
				}
				id := strings.TrimSuffix(filepath.Base(path), ".xml")
				switch kind {
				case KindProfile:
					if f.Profile.ResortProfileID != id {
						t.Errorf("mfResortProfileID = %q, want %q", f.Profile.ResortProfileID, id)
					}
				case KindReservation:
					r := f.Reservation
					if r.ReservationID != id {
						t.Errorf("reservationID = %q, want %q", r.ReservationID, id)
					}
					if len(r.RoomStays) == 0 || len(r.ResGuests) == 0 || len(r.ResProfiles) == 0 {
						t.Errorf("roomStays=%d resGuests=%d resProfiles=%d, want all > 0", len(r.RoomStays), len(r.ResGuests), len(r.ResProfiles))
					}
				}
			})
		}
	}
}

// TestRoundTrip proves the structs cover every element and attribute in the samples: the
// (path, value) pairs of the original and of the re-marshalled struct must be equal.
func TestRoundTrip(t *testing.T) {
	for _, kind := range []string{"profile", "reservation"} {
		for _, path := range sampleFiles(t, kind) {
			t.Run(kind+"/"+filepath.Base(path), func(t *testing.T) {
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				f, err := ParseFile(path)
				if err != nil {
					t.Fatal(err)
				}
				var v any = f.Profile
				if f.Reservation != nil {
					v = f.Reservation
				}
				out, err := xml.Marshal(v)
				if err != nil {
					t.Fatal(err)
				}
				want, got := leaves(t, raw), leaves(t, out)
				if missing, extra := diff(want, got); len(missing)+len(extra) > 0 {
					t.Errorf("lost in parse: %v\nadded by parse: %v", missing, extra)
				}
			})
		}
	}
}

// leaves lists "path=value" for every non-empty text node and attribute, by local name.
func leaves(t *testing.T, doc []byte) []string {
	t.Helper()
	d := xml.NewDecoder(bytes.NewReader(doc))
	var stack, out []string
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		switch e := tok.(type) {
		case xml.StartElement:
			stack = append(stack, e.Name.Local)
			for _, a := range e.Attr {
				if a.Name.Space == "xmlns" || a.Name.Local == "xmlns" || a.Value == "" {
					continue
				}
				out = append(out, strings.Join(stack, "/")+"/@"+a.Name.Local+"="+a.Value)
			}
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if s := strings.TrimSpace(string(e)); s != "" {
				out = append(out, strings.Join(stack, "/")+"="+s)
			}
		}
	}
	sort.Strings(out)
	return out
}

func diff(want, got []string) (missing, extra []string) {
	count := map[string]int{}
	for _, w := range want {
		count[w]++
	}
	for _, g := range got {
		count[g]--
	}
	for k, n := range count {
		for ; n > 0; n-- {
			missing = append(missing, k)
		}
		for ; n < 0; n++ {
			extra = append(extra, k)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	return missing, extra
}

func TestParseErrors(t *testing.T) {
	const profile = `<?xml version="1.0" encoding="UTF-8"?><Profile xmlns="profile.fidelio.5.0"><mfResortProfileID>1</mfResortProfileID></Profile>`
	tests := []struct{ name, doc, wantErr string }{
		{"empty", "", "empty file"},
		{"whitespace", " \r\n\t", "empty file"},
		{"bom only", "\xef\xbb\xbf", "empty file"},
		{"not xml", "hello", "no root element"},
		{"wrong root", `<Rate xmlns="reservation.fidelio.5.0"/>`, "not an OXI profile, reservation, block, stay, rate, restriction or package"},
		{"wrong namespace", `<Profile xmlns="profile.fidelio.4.0"/>`, "not an OXI profile, reservation, block, stay, rate, restriction or package"},
		{"latin-1", `<?xml version="1.0" encoding="ISO-8859-1"?><Profile xmlns="profile.fidelio.5.0"/>`, "only UTF-8"},
		{"truncated", profile[:len(profile)-12], "XML syntax error on line 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseBytes([]byte(tt.doc))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}

	t.Run("bom accepted", func(t *testing.T) {
		p, err := ParseProfile(strings.NewReader("\xef\xbb\xbf" + profile))
		if err != nil || p.ResortProfileID != "1" {
			t.Errorf("p = %+v, err = %v", p, err)
		}
	})
	t.Run("kind mismatch", func(t *testing.T) {
		if _, err := ParseReservation(strings.NewReader(profile)); err == nil || !strings.Contains(err.Error(), "expected a reservation") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("file name in error", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "bad.xml")
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ParseFile(path); err == nil || !strings.Contains(err.Error(), "bad.xml: empty file") {
			t.Errorf("err = %v", err)
		}
	})
}

// TestSyntaxErrorHidesContent: an XML error must not quote the document.
func TestSyntaxErrorHidesContent(t *testing.T) {
	doc := `<Profile xmlns="profile.fidelio.5.0"><a>4111111111111111</b></Profile>`
	_, err := parseBytes([]byte(doc))
	if err == nil {
		t.Fatal("want error")
	}
	if strings.ContainsAny(err.Error(), "<\"") || strings.Contains(err.Error(), "4111") {
		t.Errorf("error quotes the document: %v", err)
	}
}

// TestParseBlockAndWindows1252: an allotment export parses as a block; a file that is not
// valid UTF-8 is read as Windows-1252 and flagged (decisions.md 2026-10-20); a card number
// in a block profile is masked like everywhere else.
func TestParseBlockAndWindows1252(t *testing.T) {
	pan := "4111" + "1111" + "1111" + "1111" // test PAN built in code (decisions.md 2026-10-08)
	doc := `<?xml version="1.0" encoding="UTF-8"?><InventoryBlockNotification xmlns="allotment.fidelio.6.0" mfBlockType="NONELASTIC">` +
		`<inventoryBlockName>Group ` + "\x96" + ` Series</inventoryBlockName><inventoryBlockGroupingCode>HAP181125X_001</inventoryBlockGroupingCode>` +
		`<BlockTimeSpan><startTime>2025-11-18</startTime><numberOfTimeUnits>3</numberOfTimeUnits></BlockTimeSpan>` +
		`<AssociatedProfiles><Profile xmlns="profile.fidelio.5.0" profileType="CORPORATE"><CreditCards><CreditCard><creditCardNumber>` + pan + `</creditCardNumber></CreditCard></CreditCards><mfResortProfileID>42</mfResortProfileID></Profile></AssociatedProfiles>` +
		`<InventoryBlocks><InventoryBlock actionType="SYNC"><inventoryCode>SUAK</inventoryCode><numberToBlock>4</numberToBlock><mfInventoryDate>2025-11-18</mfInventoryDate><mfRate1>253</mfRate1></InventoryBlock></InventoryBlocks>` +
		`<Relationships><Relationship sourceSystem="OPERA" destinationSystem="ORS"><Relations><Relation relation="COMPANY"><relatedToObjectSourceId>42</relatedToObjectSourceId></Relation></Relations></Relationship></Relationships>` +
		`</InventoryBlockNotification>`
	f, err := parseBytes([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	b := f.Block
	if f.Kind != KindBlock || !f.Windows1252 || b.Name != "Group – Series" || b.Code != "HAP181125X_001" || len(b.Grid) != 1 || b.Grid[0].Rooms != "4" {
		t.Fatalf("kind %s recoded %v block %+v", f.Kind, f.Windows1252, b)
	}
	if got := b.Profiles[0].CreditCards[0].Number; strings.Contains(got, pan) || !strings.HasSuffix(got, "1111") {
		t.Errorf("card not masked: %q", got)
	}
	if len(b.Relationships) != 1 || b.Relationships[0].SourceSystem != "OPERA" || b.Relationships[0].Relations[0].RelatedSourceID != "42" || len(f.Unknown) != 0 {
		t.Errorf("relationships %+v unknown %v", b.Relationships, f.Unknown)
	}
	if f, err := parseBytes([]byte(`<?xml version="1.0" encoding="UTF-8"?><Profile xmlns="profile.fidelio.5.0"/>`)); err != nil || f.Windows1252 {
		t.Errorf("a UTF-8 file was recoded: %v %v", f, err)
	}
}

// TestDecodeExport: UTF-8 passes through (BOM removed); Windows-1252 bytes become UTF-8.
func TestDecodeExport(t *testing.T) {
	for _, c := range []struct {
		in, want string
		recoded  bool
	}{
		{"<a>Müller</a>", "<a>Müller</a>", false},
		{"\xef\xbb\xbf<a>x</a>", "<a>x</a>", false},
		{"<a>\xab11\xa02 M\xfcller \x96</a>", "<a>«11 2 Müller –</a>", true},
	} {
		got, recoded, err := DecodeExport([]byte(c.in))
		if err != nil || string(got) != c.want || recoded != c.recoded {
			t.Errorf("%q: got %q %v %v", c.in, got, recoded, err)
		}
	}
}

// TestParseProfileRelationships (phase 17s): a profile export with RELATIONSHIPS included has
// the same relationship.fidelio.3.0 element as a block, with the other profile's type, name and
// the relation's description; nothing of it is reported as unknown.
func TestParseProfileRelationships(t *testing.T) {
	doc := `<?xml version="1.0" encoding="UTF-8"?><Profile xmlns="profile.fidelio.5.0" profileType="CONTACT">` +
		`<IndividualName><nameSur>Tester</nameSur></IndividualName>` +
		`<Relationships><Relationship xmlns="relationship.fidelio.3.0" destinationSystem="ORS"><Relations><Relation relation="CONTACT">` +
		`<relatedToObjectType>CORPORATE</relatedToObjectType><relatedToObjectSourceId>364835</relatedToObjectSourceId>` +
		`<relatedToObjectDestId>161910575</relatedToObjectDestId><relatedToObjectInfo>Example Garment Factory</relatedToObjectInfo>` +
		`<primaryRelation>1</primaryRelation><relationDescription>Employee</relationDescription>` +
		`</Relation></Relations></Relationship></Relationships>` +
		`<mfResortProfileID>364836</mfResortProfileID></Profile>`
	f, err := parseBytes([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	want := Relation{Relation: "CONTACT", RelatedType: "CORPORATE", RelatedSourceID: "364835", RelatedDestID: "161910575",
		RelatedInfo: "Example Garment Factory", Primary: "1", Description: "Employee"}
	p := f.Profile
	if len(p.Relationships) != 1 || p.Relationships[0].DestinationSystem != "ORS" || len(p.Relationships[0].Relations) != 1 ||
		p.Relationships[0].Relations[0] != want || len(f.Unknown) != 0 {
		t.Errorf("relationships %+v unknown %v", p.Relationships, f.Unknown)
	}
}
