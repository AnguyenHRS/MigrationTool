package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestPendingFiles: the newest live post of the folder decides; only its Pending files still in
// the folder are listed; dry runs and posts of other folders are passed over.
func TestPendingFiles(t *testing.T) {
	a, _, root := testApp(t)
	in := filepath.Join(root, "in")
	other := filepath.Join(root, "other")
	for _, f := range []string{"a.xml", "b.xml", "c.xml"} {
		os.WriteFile(filepath.Join(in, f), []byte("<x/>"), 0o644)
	}
	run := func(name string, files map[string]string) {
		t.Helper()
		dir := filepath.Join(root, "runs", name)
		os.MkdirAll(dir, 0o755)
		if files != nil {
			b, _ := json.Marshal(files)
			os.WriteFile(filepath.Join(dir, "files.json"), b, 0o644)
		}
	}
	slash := func(f string) string { return filepath.ToSlash(filepath.Join(in, f)) }

	got, err := a.PendingFiles("in")
	if err != nil || len(got) != 0 {
		t.Fatalf("no runs: %v %v", got, err)
	}
	// Older post: a and b Pending. Newer post of the folder: only b Pending, c moved away (gone).
	run("20261101-100000", map[string]string{slash("a.xml"): "Pending", slash("b.xml"): "Pending"})
	run("20261102-100000", map[string]string{slash("b.xml"): "Pending", slash("c.xml"): "Success", slash("gone.xml"): "Pending"})
	// Newer still: a dry run (no files.json) and a post of another folder.
	run("20261103-100000", nil)
	run("20261104-100000", map[string]string{filepath.ToSlash(filepath.Join(other, "a.xml")): "Pending"})

	got, err = a.PendingFiles("in")
	if err != nil || len(got) != 1 || filepath.Base(got[0]) != "b.xml" {
		t.Errorf("got %v %v, want b.xml only", got, err)
	}
	// A file below the folder is not the folder's.
	if inFolder(filepath.Join(in, "Pending", "b.xml"), in) {
		t.Error("a subfolder file counted as in the folder")
	}
}

// TestMappingShared: only the repository's own mapping/ is the shared, read-only folder; a
// hotel's hotels/<key>/mapping (whose name also ends in "mapping") and a working copy are not.
func TestMappingShared(t *testing.T) {
	a, _, root := testApp(t)
	for _, c := range []struct {
		mapping string
		want    bool
	}{
		{"mapping", true},
		{filepath.Join(root, "mapping"), true},
		{filepath.Join("hotels", "HRSSG-UAT", "mapping"), false},
		{filepath.Join(root, "hotels", "HRSSG-PRD", "mapping"), false},
		{filepath.Join("runs", "mapping-uat-HRSSG"), false},
	} {
		a.paths.Mapping = c.mapping
		if got := a.MappingShared(); got != c.want {
			t.Errorf("%s: shared %v, want %v", c.mapping, got, c.want)
		}
	}
}
