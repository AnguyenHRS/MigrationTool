package ui

import (
	"os"
	"path/filepath"
	"testing"
)

// TestNewLayoutPersists: the new layout is the default (phase 20h) and the switch keeps its
// value across restarts, both ways.
func TestNewLayoutPersists(t *testing.T) {
	a, _, root := testApp(t)
	if !a.NewLayout() {
		t.Fatal("the new layout must be the default")
	}
	for _, on := range []bool{false, true, false} {
		if err := a.SetNewLayout(on); err != nil {
			t.Fatal(err)
		}
		b := New(root) // a restart reads the saved state
		if b.NewLayout() != on {
			t.Errorf("after a restart NewLayout = %v, want %v", b.NewLayout(), on)
		}
	}
}

// TestNewLayoutKeepsState: turning the switch on leaves what the current screens remember
// as it was (export folder, menu tab, UpdateYN, Include subfolders, AI settings).
func TestNewLayoutKeepsState(t *testing.T) {
	a, _, root := testApp(t)
	if err := a.SetExportFolder("export"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetGroup("utilities"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetUpdateChanged(true); err != nil {
		t.Fatal(err)
	}
	if err := a.SetSubfolders("validate", true); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	a.ai.settings.Provider = "test-provider"
	a.mu.Unlock()
	if err := a.SetNewLayout(true); err != nil {
		t.Fatal(err)
	}
	b := New(root)
	if !b.NewLayout() || b.ExportFolder() != "export" || b.Group() != "utilities" || !b.UpdateChanged() ||
		!b.Subfolders("validate") || b.ai.settings.Provider != "test-provider" {
		t.Errorf("state changed by the switch: layout %v folder %q group %q update %v subfolders %v ai %q",
			b.NewLayout(), b.ExportFolder(), b.Group(), b.UpdateChanged(), b.Subfolders("validate"), b.ai.settings.Provider)
	}
}

// TestNewLayoutDefaultFromOldState: a state saved before phase 20h opens the new layout
// whether it held newLayout or not; only a saved "old" keeps the current screens.
func TestNewLayoutDefaultFromOldState(t *testing.T) {
	for _, tc := range []struct {
		state string
		want  bool
	}{
		{`{"exportFolder":"in"}`, true},
		{`{"newLayout":true}`, true},
		{`{"layout":"old"}`, false},
		{`{"newLayout":true,"layout":"new"}`, true},
	} {
		_, _, root := testApp(t)
		if err := os.WriteFile(filepath.Join(root, "runs", "oxi2ohip-ui.json"), []byte(tc.state), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := New(root).NewLayout(); got != tc.want {
			t.Errorf("%s: NewLayout = %v, want %v", tc.state, got, tc.want)
		}
	}
}
