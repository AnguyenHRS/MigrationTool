package xmledit

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

const sample = "../../../../testdata/samples/reservation/28486651.xml"

// TestLocateReplace: on a real OXI file, an element's text and an attribute are found by path
// and replaced; every other byte stays the same; the root's name may lead the path.
func TestLocateReplace(t *testing.T) {
	raw, err := os.ReadFile(sample)
	if err != nil {
		t.Fatal(err)
	}
	f, err := Locate(raw, "RoomStays/RoomStay[1]/TimeSpan/startTime")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(f.Value, "20") || string(raw[f.Start:f.End]) != f.Value {
		t.Fatalf("field %+v raw %q", f, raw[f.Start:f.End])
	}
	if g, err := Locate(raw, "Reservation/RoomStays/RoomStay/TimeSpan/startTime"); err != nil || g.Start != f.Start {
		t.Errorf("root-led path: %+v %v", g, err)
	}
	out := Replace(raw, f, "2027-01-01T00:00:00.000")
	if !bytes.Equal(out[:f.Start], raw[:f.Start]) || !bytes.Equal(out[f.Start+len("2027-01-01T00:00:00.000"):], raw[f.End:]) {
		t.Error("bytes outside the field changed")
	}
	if g, err := Locate(out, "RoomStays/RoomStay[1]/TimeSpan/startTime"); err != nil || g.Value != "2027-01-01T00:00:00.000" {
		t.Errorf("after replace: %+v %v", g, err)
	}

	a, err := Locate(raw, "RoomStays/RoomStay[1]/@reservationStatusType")
	if err != nil || a.Value != "RESERVED" || a.Attr != "reservationStatusType" {
		t.Fatalf("attribute %+v %v", a, err)
	}
	out = Replace(raw, a, "INHOUSE")
	if !bytes.Contains(out, []byte(`reservationStatusType="INHOUSE"`)) || len(out) != len(raw)-len("RESERVED")+len("INHOUSE") {
		t.Errorf("attribute replace: %d bytes", len(out))
	}
	if strings.Contains(string(raw[a.Start-30:a.Start]), "Profile") {
		t.Error("the attribute came from the wrong element")
	}
}

// TestLocateRefuses: a path matching several fields, no field, an element with children, an
// empty element and bad syntax are refused.
func TestLocateRefuses(t *testing.T) {
	raw := []byte(`<?xml version="1.0"?><R xmlns="x"><A><b>1</b></A><A><b>2</b></A><C/><D><e>3</e></D><F>t<!-- c --></F></R>`)
	if f, err := Locate(raw, "A[2]/b"); err != nil || f.Value != "2" {
		t.Errorf("A[2]/b: %+v %v", f, err)
	}
	for path, want := range map[string]string{
		"A/b":    "matches 2",
		"A[3]/b": "no such field",
		"D":      "holds elements",
		"C":      "empty element",
		"F":      "comments",
		"A[x]/b": "bad index",
		"":       "empty path",
		"A/@x/b": "last step",
	} {
		if _, err := Locate(raw, path); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", path, err, want)
		}
	}
}

// TestReplaceEscapes: a new value is escaped for XML.
func TestReplaceEscapes(t *testing.T) {
	raw := []byte(`<R><a>x</a></R>`)
	f, _ := Locate(raw, "a")
	if out := string(Replace(raw, f, `A&B<"`)); out != `<R><a>A&amp;B&lt;&#34;</a></R>` {
		t.Errorf("%s", out)
	}
}
