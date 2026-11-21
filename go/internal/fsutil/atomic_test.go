package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "state.json")

	// New file, folder created.
	if err := WriteAtomic(path, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Replaced.
	if err := WriteAtomic(path, []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "two" {
		t.Fatalf("content %q, want two", b)
	}
	// A failed check keeps the old file.
	bad := errors.New("does not load")
	err := WriteAtomicChecked(path, []byte("three"), 0o644, func(tmp string) error {
		if b, _ := os.ReadFile(tmp); string(b) != "three" {
			t.Errorf("check sees %q, want the new data", b)
		}
		return bad
	})
	if !errors.Is(err, bad) {
		t.Fatalf("err %v, want the check's error", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "two" {
		t.Fatalf("content after a failed write %q, want two", b)
	}
	// A rename that cannot happen (path is a folder) keeps the folder and leaves no temp.
	if err := WriteAtomic(filepath.Join(dir, "sub"), []byte("x"), 0o644); err == nil {
		t.Fatal("writing over a folder worked")
	}
	for _, d := range []string{dir, filepath.Dir(path)} {
		entries, _ := os.ReadDir(d)
		for _, e := range entries {
			if filepath.Ext(e.Name()) == ".tmp" {
				t.Errorf("temp file left: %s", e.Name())
			}
		}
	}
}
