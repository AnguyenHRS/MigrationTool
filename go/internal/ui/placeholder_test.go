package ui

import (
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestNoPlaceholder (phase 23h): a text box holds only what the user types. No grey text inside
// a box in frontend/src (the generated wailsjs/ is not read): its explanation goes to the hover
// (title) or the Hint beside its label.
func TestNoPlaceholder(t *testing.T) {
	src := filepath.Join("..", "..", "frontend", "src")
	var found []string
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "wailsjs" {
				return filepath.SkipDir
			}
			return nil
		}
		if ext := filepath.Ext(p); ext != ".tsx" && ext != ".ts" {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(b), "\n") {
			if strings.Contains(line, "placeholder=") {
				found = append(found, filepath.ToSlash(p)+":"+strconv.Itoa(i+1))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) > 0 {
		t.Errorf("placeholder= in %d places (move the text to the hover): %s", len(found), strings.Join(found, ", "))
	}
}
