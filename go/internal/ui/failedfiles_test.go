package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/report"
)

func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("<x/>"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestFailedFiles: the XML files of Failed, each with the open steps of its records there.
func TestFailedFiles(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "Failed", "b.xml"))
	writeFile(t, filepath.Join(dir, "Failed", "a.xml"))
	writeFile(t, filepath.Join(dir, "Failed", "note.txt"))
	steps := []report.OpenStep{
		{File: "a.xml", Folder: "Failed", Record: "Profile", V5ID: "27576967", Kind: "Preferences", Status: "Failed", Reason: "not on profile"},
		{File: "a.xml", Folder: report.FolderTop, Record: "Profile", V5ID: "1", Kind: "Keywords", Status: "Failed"},
	}
	got, err := failedFilesIn(dir, steps)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "a.xml" || got[1].Name != "b.xml" {
		t.Fatalf("files %+v", got)
	}
	if len(got[0].Steps) != 1 || got[0].Steps[0] != "Profile 27576967: Preferences, Failed: not on profile" || len(got[1].Steps) != 0 {
		t.Errorf("steps %q / %q", got[0].Steps, got[1].Steps)
	}
	if none, err := failedFilesIn(t.TempDir(), nil); err != nil || none == nil || len(none) != 0 {
		t.Errorf("no Failed folder: %v, %v", none, err)
	}
}

// TestRestoreFailedFiles: back into the folder; a name already there, or a file outside Failed,
// refuses the whole call and moves nothing.
func TestRestoreFailedFiles(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "Failed", "a.xml"), filepath.Join(dir, "Failed", "b.xml")
	writeFile(t, a)
	writeFile(t, b)
	writeFile(t, filepath.Join(dir, "b.xml"))
	if _, err := restoreFailed(dir, []string{a, b}); err == nil || !strings.Contains(err.Error(), "already in the export folder") {
		t.Errorf("clash: %v", err)
	}
	if !fileExists(a) {
		t.Fatal("a.xml moved despite the refusal")
	}
	other := filepath.Join(dir, "Success", "c.xml")
	writeFile(t, other)
	if _, err := restoreFailed(dir, []string{other}); err == nil || !strings.Contains(err.Error(), "not in the Failed, UPDATE, Pending or Failed_update folder") {
		t.Errorf("outside Failed: %v", err)
	}
	moved, err := restoreFailed(dir, []string{a})
	if err != nil || len(moved) != 1 || moved[0] != filepath.Join(dir, "a.xml") || fileExists(a) || !fileExists(moved[0]) {
		t.Errorf("restore: %v, %v", moved, err)
	}
}
