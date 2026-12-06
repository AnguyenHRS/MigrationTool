package catalogue

import (
	"testing"

	"oxi2ohip/internal/ohip"
)

// The profile note types are read from two departments (ACCOUNT and CONTACT, user 2026-12-01):
// a code in both is listed once, with the first department's description.
func TestMergeNoteTypes(t *testing.T) {
	seen := map[string]bool{}
	out := mergeNoteTypes(nil, seen, []ohip.ListItem{{Code: "GEN", Description: "General"}, {Code: "FIN", Description: "Finance"}})
	out = mergeNoteTypes(out, seen, []ohip.ListItem{{Code: "BKG", Description: "Booking"}, {Code: "GEN", Description: "General contact"}})
	if len(out) != 3 {
		t.Fatalf("got %d items, want 3: %v", len(out), out)
	}
	want := []string{"GEN", "FIN", "BKG"}
	for i, c := range want {
		if out[i].Code != c {
			t.Errorf("item %d = %s, want %s", i, out[i].Code, c)
		}
	}
	if out[0].Description != "General" {
		t.Errorf("GEN description %q, want the first department's", out[0].Description)
	}
}
