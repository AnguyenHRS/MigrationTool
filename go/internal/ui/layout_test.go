package ui

import "testing"

// TestNewLayoutPersists: the switch starts off and keeps its value across restarts, both ways.
func TestNewLayoutPersists(t *testing.T) {
	a, _, root := testApp(t)
	if a.NewLayout() {
		t.Fatal("the new layout must start off")
	}
	for _, on := range []bool{true, false} {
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
