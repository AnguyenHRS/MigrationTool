package ui

import (
	"slices"
	"testing"
)

// TestUpdatePostNeedsHotelCodePerAction (phase 22c): an action posts only after its own check
// found something to send and with the hotel code typed; a post closes it again.
func TestUpdatePostNeedsHotelCodePerAction(t *testing.T) {
	root := legacySetup(t)
	a, f := hotelsApp(t, root)
	if acts := a.UpdateActions(); len(acts) == 0 || acts[0].Name != "remove-stamp" || acts[0].File {
		t.Fatalf("actions = %+v", acts)
	}
	if _, err := a.UpdatePost("remove-stamp", "", "HRSSG"); err == nil {
		t.Fatal("posted without a check")
	}
	if _, err := a.UpdateCheck("nope", ""); err == nil {
		t.Error("an unknown action was checked")
	}
	f.checkOut = `[{"key":"29464","line":1,"profile":"7970519","status":"Ready"}]`
	if _, err := a.UpdateCheck("remove-stamp", ""); err != nil {
		t.Fatal(err)
	}
	last := f.calls[len(f.calls)-1]
	if !slices.Equal(last[len(last)-3:], []string{"update", "check", "remove-stamp"}) {
		t.Errorf("check args = %v", last)
	}
	n := len(f.calls)
	for _, code := range []string{"", "HRSSG-UAT", "X"} {
		if _, err := a.UpdatePost("remove-stamp", "", code); err == nil {
			t.Errorf("posted with code %q", code)
		}
	}
	if len(f.calls) != n {
		t.Fatal("a refused post reached the CLI")
	}
	if _, err := a.UpdatePost("remove-stamp", "", " hrssg "); err != nil || !slices.Contains(f.calls[len(f.calls)-1], "update") || !slices.Contains(f.calls[len(f.calls)-1], "post") {
		t.Fatalf("post with the code: %v %v", err, f.calls[len(f.calls)-1])
	}
	if _, err := a.UpdatePost("remove-stamp", "", "HRSSG"); err == nil {
		t.Error("a second post without a new check")
	}
	f.checkOut = `[{"key":"29464","line":1,"profile":"7970519","status":"Done"}]`
	a.UpdateCheck("remove-stamp", "")
	if _, err := a.UpdatePost("remove-stamp", "", "HRSSG"); err == nil {
		t.Error("posted after a check with nothing to send")
	}
}
