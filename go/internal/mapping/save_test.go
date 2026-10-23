package mapping

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDocRoundTrip: every shared mapping file reads and renders back byte for byte, so the
// editor keeps the original format (hard rule 4).
func TestDocRoundTrip(t *testing.T) {
	paths, _ := filepath.Glob("../../../mapping/*.json")
	if len(paths) < 44 {
		t.Fatalf("found %d mapping files", len(paths))
	}
	for _, p := range paths {
		want, _ := os.ReadFile(p)
		d, err := ReadDoc(p)
		if err != nil {
			t.Errorf("%s: %v", p, err)
			continue
		}
		if got := d.Bytes(); !bytes.Equal(got, want) {
			t.Errorf("%s: round trip differs\n got %q\nwant %q", filepath.Base(p), first(got), first(want))
		}
	}
}

func first(b []byte) []byte {
	if len(b) > 200 {
		return b[:200]
	}
	return b
}

// TestWriteDoc: an edit saves in the same layout and loads again; a cloud code twice is refused.
func TestWriteDoc(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "EmailTypesMapping.json")
	src, _ := os.ReadFile("../../../mapping/EmailTypesMapping.json")
	os.WriteFile(path, src, 0o644)
	d, err := ReadDoc(path)
	if err != nil {
		t.Fatal(err)
	}
	d.Collection = append(d.Collection, Entry{Cloud: "WORK", V5: []string{"BUS_EMAIL"}})
	if err := WriteDoc(path, d); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if !strings.Contains(string(got), "\"WORK\": [\r\n      \"BUS_EMAIL\"\r\n    ]\r\n  }\r\n}") {
		t.Errorf("saved %q", got)
	}
	set, err := Load(dir)
	if err != nil || len(set.Problems) > 0 || set.File("EmailTypesMapping").Collection["WORK"][0] != "BUS_EMAIL" {
		t.Errorf("load after save: %v %v", err, set.Problems)
	}
	d.Collection = append(d.Collection, Entry{Cloud: "WORK", V5: []string{}})
	if err := WriteDoc(path, d); err == nil {
		t.Error("cloud code twice saved")
	}
}
