package ui

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// TestFingerprintCache (phase 32a): a second fingerprint of an unchanged folder reads no file;
// a file whose content and time change is read again and changes the fingerprint; a file added
// is read once.
func TestFingerprintCache(t *testing.T) {
	var reads atomic.Int32
	readForHash = func(p string) ([]byte, error) { reads.Add(1); return os.ReadFile(p) }
	t.Cleanup(func() { readForHash = os.ReadFile })

	root := t.TempDir()
	a := New(root)
	in := filepath.Join(root, "in")
	os.MkdirAll(in, 0o755)
	os.MkdirAll(filepath.Join(root, "mapping"), 0o755)
	os.WriteFile(filepath.Join(root, "mapping", "M.json"), []byte(`{}`), 0o644)
	os.WriteFile(filepath.Join(root, "settings.json"), []byte(`{}`), 0o644)
	for _, n := range []string{"a.xml", "b.xml", "c.xml"} {
		os.WriteFile(filepath.Join(in, n), []byte("<"+n+"/>"), 0o644)
	}
	first, err := a.fingerprint("in")
	if err != nil {
		t.Fatal(err)
	}
	if n := reads.Load(); n != 5 { // 3 XML, the mapping file, the settings (.env and tokens missing)
		t.Fatalf("first fingerprint read %d files, want 5", n)
	}
	reads.Store(0)
	again, _ := a.fingerprint("in")
	if again != first || reads.Load() != 0 {
		t.Errorf("unchanged folder: same=%v, %d reads", again == first, reads.Load())
	}
	// Same size, new content and time: read again, and the fingerprint changes.
	b := filepath.Join(in, "b.xml")
	os.WriteFile(b, []byte("<B.xml/>"), 0o644)
	later := time.Now().Add(2 * time.Second)
	os.Chtimes(b, later, later)
	os.WriteFile(filepath.Join(in, "d.xml"), []byte("<d/>"), 0o644)
	changed, _ := a.fingerprint("in")
	if changed == first || reads.Load() != 2 {
		t.Errorf("changed folder: same=%v, %d reads (want 2: b and d)", changed == first, reads.Load())
	}
	// The cache gives what a fresh app computes.
	if fresh, _ := New(root).fingerprint("in"); fresh != changed {
		t.Error("the cached fingerprint differs from a fresh one")
	}
}
