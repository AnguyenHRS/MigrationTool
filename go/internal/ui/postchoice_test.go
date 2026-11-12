package ui

import (
	"context"
	"strings"
	"testing"
)

// TestDryChoice (phase 20x): the choice of the dry run is kept with the folder and shown by
// PostState; Create AR accounts reaches the run's settings; a live post with another Combine
// shares is refused like another Cancel reservations, while Check-in and AR accounts may change.
func TestDryChoice(t *testing.T) {
	a, f, _ := testApp(t)
	if s := a.PostState("in"); s.DryChoice != nil {
		t.Errorf("a choice before any dry run: %+v", s.DryChoice)
	}
	a.Validate("in", false, false, false)
	dry := PostChoice{ARAccounts: true, CombineShares: true}
	a.DryRun("in", dry)
	if f.settings["arAccounts"] != true || f.settings["combineShares"] != true {
		t.Errorf("dry run settings %v", f.settings)
	}
	if s := a.PostState("in"); s.DryChoice == nil || *s.DryChoice != dry {
		t.Errorf("PostState.DryChoice %+v, want %+v", s.DryChoice, dry)
	}
	post := func(c PostChoice) error {
		_, err := a.livePost(context.Background(), "in", c, nil)
		return err
	}
	if err := post(PostChoice{ARAccounts: true}); err == nil || !strings.Contains(err.Error(), "Combine shares on") {
		t.Errorf("post with another Combine shares: %v", err)
	}
	if err := post(PostChoice{CombineShares: true, CancellationSync: true}); err == nil || !strings.Contains(err.Error(), "Cancel reservations off") {
		t.Errorf("post with another Cancel reservations: %v", err)
	}
	// Check-in and AR accounts are not in the planned requests: changed on Post, no new dry run.
	if err := post(PostChoice{CombineShares: true, CheckIn: true}); err != nil {
		t.Errorf("post with Check-in on and AR accounts off: %v", err)
	}
	if f.settings["arAccounts"] != false || f.settings["checkIn"] != true {
		t.Errorf("post settings %v", f.settings)
	}
	// A state saved before 20x holds the Cancel choice only: Combine shares is not compared.
	a.mu.Lock()
	delete(a.dryChoice, a.abs("in"))
	a.mu.Unlock()
	if err := post(PostChoice{}); err != nil {
		t.Errorf("post on a state without the dry run's choice: %v", err)
	}
	if s := a.PostState("in"); s.DryChoice != nil {
		t.Errorf("a choice that was never saved: %+v", s.DryChoice)
	}
}

// TestDryChoiceSaved (phase 20x): the dry run's choice is saved with the hotel, so the ticks
// are there after a restart, and it goes when the round ends.
func TestDryChoiceSaved(t *testing.T) {
	root := legacySetup(t)
	a, _ := hotelsApp(t, root)
	dir := hotelIn(t, root, "HRSSG-UAT")
	a.Validate(dir, false, false, false)
	dry := PostChoice{ARAccounts: true, CheckIn: true, CancellationSync: true}
	a.DryRun(dir, dry)
	b, _ := hotelsApp(t, root)
	if s := b.PostState(dir); s.DryChoice == nil || *s.DryChoice != dry {
		t.Fatalf("after a restart %+v, want %+v", s.DryChoice, dry)
	}
	b.mu.Lock()
	b.endRound(b.abs(dir))
	b.mu.Unlock()
	if s := b.PostState(dir); s.DryChoice != nil {
		t.Errorf("after the round ended %+v", s.DryChoice)
	}
	c, _ := hotelsApp(t, root)
	if s := c.PostState(dir); s.DryChoice != nil {
		t.Errorf("saved after the round ended %+v", s.DryChoice)
	}
}
