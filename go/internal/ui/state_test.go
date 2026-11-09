package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestStateIgnoresOldLayoutFields (phase 20i): a state file saved while the old screens existed
// (layout switch, menu tab) still loads everything else, and the next save drops those keys.
func TestStateIgnoresOldLayoutFields(t *testing.T) {
	a, _, root := testApp(t)
	path := filepath.Join(root, "runs", "oxi2ohip-ui.json")
	old := `{"exportFolder":"in","updateChanged":true,"utility":{"room-status":"in/Room_Status.csv"},` +
		`"newLayout":true,"layout":"old","group":"utilities"}`
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	a = New(root)
	if a.ExportFolder() != "in" || !a.UpdateChanged() || a.UtilityFile("room-status") != "in/Room_Status.csv" {
		t.Fatalf("old state not loaded: folder %q update %v utility %q", a.ExportFolder(), a.UpdateChanged(), a.UtilityFile("room-status"))
	}
	if err := a.SetExportFolder("in2"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"newLayout"`, `"layout"`, `"group"`} {
		if strings.Contains(string(raw), key) {
			t.Errorf("%s still saved: %s", key, raw)
		}
	}
}
