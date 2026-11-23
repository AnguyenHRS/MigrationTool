package orchestrator

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// TestRoutingDuplicateReported (phase 32l): a folio routing OPERA holds twice (a repeat stored
// twice) is found by the read-first path, nothing is sent, and the duplicate is reported.
func TestRoutingDuplicateReported(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.routeErr = func(int) (error, bool) { return errors.New("context deadline exceeded"), true }
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := copyReservations(t, "29525401")
	if res, _ := Post(ctx, files, postOptions(t, st, cloud)); res.Routing != (ARCounts{Unfinished: 1}) || cloud.routePosts != 1 {
		t.Fatalf("lost answer: %+v, %d posts", res.Routing, cloud.routePosts)
	}
	resID, _, _ := st.DstID(ctx, store.EntityReservation, "29525401")
	cloud.mu.Lock()
	cloud.routing[resID] = append(cloud.routing[resID], cloud.routing[resID]...)
	cloud.mu.Unlock()
	cloud.routeErr = nil

	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	if res.Routing != (ARCounts{Existing: 1}) || cloud.routePosts != 1 {
		t.Errorf("next run: %+v, %d posts", res.Routing, cloud.routePosts)
	}
	if !hasProblem(res.Problems, "2 times; remove the extra in OPERA Cloud") {
		t.Errorf("duplicate not reported: %+v", res.Problems)
	}
	if hasProblem(res.Problems, "not in the V5 export") {
		t.Errorf("the second copy is also reported as not in V5: %+v", res.Problems)
	}
}

// TestUpdateAddNoRepeat (phase 32l): a profile update that adds a sub-record without an id
// (a changed note, after the old one is removed) is sent under ohip.NoRepeat; the note
// removal and an update that only changes records (a phone under its cloud id) are not.
func TestUpdateAddNoRepeat(t *testing.T) {
	cloud := newFakeCloud()
	if _, err := updateNotes(t, cloud); err != nil {
		t.Fatal(err)
	}
	if want := []bool{false, true}; !slices.Equal(cloud.profilePutOnce, want) {
		t.Errorf("note change: NoRepeat per PUT %v, want %v (removal, then the add)", cloud.profilePutOnce, want)
	}

	ctx := context.Background()
	cloud = newFakeCloud()
	_, files := copySamples(t, "15470")
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	opt := postOptions(t, st, cloud)
	opt.UpdateChanged = true
	Post(ctx, files, opt)
	changeFile(t, files[0], "66 2 55 2940", "66 2 55 2999")
	if res, _ := Post(ctx, files, opt); res.Profiles.Updated != 1 {
		t.Fatalf("update: %+v %v", res.Profiles, res.Problems)
	}
	if want := []bool{false}; !slices.Equal(cloud.profilePutOnce, want) {
		t.Errorf("phone change: NoRepeat per PUT %v, want %v", cloud.profilePutOnce, want)
	}
}

// TestReservationAdds: a reservation update adds when it expects more notes, traces, alerts
// or packages than the cloud holds, or a preference the cloud lacks.
func TestReservationAdds(t *testing.T) {
	cloud := transform.CloudReservation{
		Records:     map[string][]transform.CloudRecord{"note": {{ID: "1"}}},
		Packages:    []transform.CloudPackage{{Code: "BKF"}},
		Preferences: []string{"floor|high"},
	}
	tests := []struct {
		name string
		want transform.ReservationUpdateExpect
		adds bool
	}{
		{"same", transform.ReservationUpdateExpect{Counts: map[string]int{"note": 1, "package": 1}, Preferences: []string{"floor|high"}}, false},
		{"new note", transform.ReservationUpdateExpect{Counts: map[string]int{"note": 2, "package": 1}}, true},
		{"new package", transform.ReservationUpdateExpect{Counts: map[string]int{"note": 1, "package": 2}}, true},
		{"new preference", transform.ReservationUpdateExpect{Counts: map[string]int{"note": 1}, Preferences: []string{"bed|king"}}, true},
	}
	for _, tt := range tests {
		if got := reservationAdds(tt.want, cloud); got != tt.adds {
			t.Errorf("%s: adds %v, want %v", tt.name, got, tt.adds)
		}
	}
}
