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
		{"wrong root", `<Rate xmlns="reservation.fidelio.5.0"/>`, "not an OXI profile or reservation"},
		{"wrong namespace", `<Profile xmlns="profile.fidelio.4.0"/>`, "not an OXI profile or reservation"},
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
