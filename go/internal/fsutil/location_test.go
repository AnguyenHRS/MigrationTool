package fsutil

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSyncFolderWarning (phase 32e): a store inside a sync client's folder is named, a plain
// local folder is not.
func TestSyncFolderWarning(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		dir  string
		want bool
	}{
		{"hotels", false},
		{"OneDrive", true},
		{"OneDrive - HRS Group", true},
		{"Dropbox (Personal)", true},
		{"Google Drive", true},
		{"iCloudDrive", true},
		{"my one drive notes", false},
	} {
		got := SyncOrNetwork(filepath.Join(root, tc.dir, "HRSSG", "runs", "store.db"))
		if (got != "") != tc.want {
			t.Errorf("%s: %q, want a warning: %v", tc.dir, got, tc.want)
		}
	}
}

func TestRotateLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	write := func(body string) { os.WriteFile(path, []byte(body), 0o644) }
	read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }
	write("small")
	RotateLog(path, 10, 5)
	if read(path) != "small" {
		t.Fatal("a small log was rotated")
	}
	for i := 1; i <= 7; i++ { // seven big logs: gen1 oldest ... gen7 newest
		write("0123456789-gen" + string(rune('0'+i)))
		RotateLog(path, 10, 5)
	}
	if _, err := os.Stat(path); err == nil {
		t.Errorf("the rotated log is still in place")
	}
	for i, want := range map[int]string{1: "gen7", 2: "gen6", 3: "gen5", 4: "gen4"} {
		if got := read(path + "." + string(rune('0'+i))); got != "0123456789-"+want {
			t.Errorf("%s.%d = %q, want %s", path, i, got, want)
		}
	}
	if _, err := os.Stat(path + ".5"); err == nil {
		t.Errorf("a fifth old log was kept: 5 files in all means the log and 4 older ones")
	}
}
