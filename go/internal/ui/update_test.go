package ui

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMoveFilesUpdate: files set aside go to the UPDATE subfolder like the other sort folders.
func TestMoveFilesUpdate(t *testing.T) {
	a, _, root := testApp(t)
	dir := filepath.Join(root, "export")
	os.MkdirAll(dir, 0o755)
	f := filepath.Join(dir, "r.xml")
	os.WriteFile(f, []byte("<x/>"), 0o644)
	moved, err := a.MoveFiles(dir, []string{f}, "update")
	if err != nil || len(moved) != 1 || filepath.Base(filepath.Dir(moved[0])) != "UPDATE" {
		t.Errorf("moved %v, %v", moved, err)
	}
}
