package ui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestDryChoice (phase 20x, options from settings.json): the four operations come from the
// settings file whatever the screen sends (Combine shares is always on); the choice of the dry
// run is kept with the folder and shown by PostState; a live post is refused after settings.json changed.
func TestDryChoice(t *testing.T) {
	a, f, root := testApp(t)
	write := func(s string) {
		if err := os.WriteFile(filepath.Join(root, "settings.json"), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"workers":2,"cancellationSync":false,"checkIn":false}`)
	if s := a.PostState("in"); s.DryChoice != nil {
		t.Errorf("a choice before any dry run: %+v", s.DryChoice)
	}
	a.Validate("in", false, false, false)
	// The screen's values are overridden by settings.json (arAccounts default on).
	a.DryRun("in", PostChoice{CheckIn: true, CancellationSync: true})
	if f.settings["arAccounts"] != true || f.settings["combineShares"] != true || f.settings["checkIn"] != false || f.settings["cancellationSync"] != false {
		t.Errorf("dry run settings %v", f.settings)
	}
	dry := PostChoice{ARAccounts: true, CombineShares: true}
	if s := a.PostState("in"); s.DryChoice == nil || *s.DryChoice != dry {
		t.Errorf("PostState.DryChoice %+v, want %+v", s.DryChoice, dry)
	}
	post := func() error {
		_, err := a.livePost(context.Background(), "in", PostChoice{}, nil)
		return err
	}
	// settings.json changed after the dry run: the gate closes (the settings are in its
	// fingerprint), so a changed Cancel reservations cannot reach a post.
	write(`{"workers":2,"cancellationSync":true,"checkIn":false}`)
	if err := post(); err == nil {
		t.Errorf("post after settings.json changed")
	}
	write(`{"workers":2,"cancellationSync":false,"checkIn":true,"arAccounts":false}`)
	a.Validate("in", false, false, false)
	a.DryRun("in", PostChoice{})
	if err := post(); err != nil {
		t.Errorf("post after a new dry run: %v", err)
	}
	if f.settings["arAccounts"] != false || f.settings["checkIn"] != true || f.settings["combineShares"] != true {
		t.Errorf("post settings %v", f.settings)
	}
	// A state saved before 20x holds the Cancel choice only: Combine shares is not compared.
	a.mu.Lock()
	delete(a.dryChoice, a.abs("in"))
	a.mu.Unlock()
	if err := post(); err != nil {
		t.Errorf("post on a state without the dry run's choice: %v", err)
	}
	if s := a.PostState("in"); s.DryChoice != nil {
		t.Errorf("a choice that was never saved: %+v", s.DryChoice)
	}
}

// TestPostOptionsReset: the options read from settings.json (defaults all on, Combine shares
// always on) and Reset default writes the four keys as on, every other key kept.
func TestPostOptionsReset(t *testing.T) {
	a, _, root := testApp(t)
	path := filepath.Join(root, "settings.json")
	os.WriteFile(path, []byte(`{"workers":2,"checkIn":false,"combineShares":false,"cancellationSync":false,"arAccounts":false}`), 0o644)
	o, err := a.PostOptions()
	if err != nil || o != (PostOptionState{CombineShares: true}) {
		t.Fatalf("options %+v, %v", o, err)
	}
	if o, err = a.ResetPostOptions(); err != nil || o != (PostOptionState{CheckIn: true, CombineShares: true, CancellationSync: true, ARAccounts: true}) {
		t.Fatalf("after reset %+v, %v", o, err)
	}
	raw, _ := os.ReadFile(path)
	var keys map[string]any
	json.Unmarshal(raw, &keys)
	for _, k := range []string{"checkIn", "combineShares", "cancellationSync", "arAccounts"} {
		if keys[k] != true {
			t.Errorf("%s = %v after reset", k, keys[k])
		}
	}
	if keys["workers"] != float64(2) {
		t.Errorf("workers lost: %v", keys["workers"])
	}
	// No settings file at all: the defaults, all on.
	os.Remove(path)
	if o, _ := a.PostOptions(); o != (PostOptionState{CheckIn: true, CombineShares: true, CancellationSync: true, ARAccounts: true}) {
		t.Errorf("defaults %+v", o)
	}
}

// TestDryChoiceSaved (phase 20x): the dry run's choice is saved with the hotel, so the ticks
// are there after a restart, and it goes when the round ends.
func TestDryChoiceSaved(t *testing.T) {
	root := legacySetup(t)
	a, _ := hotelsApp(t, root)
	dir := hotelIn(t, root, "HRSSG-UAT")
	a.Validate(dir, false, false, false)
	dry := PostChoice{ARAccounts: true, CheckIn: true, CancellationSync: true, CombineShares: true}
	a.DryRun(dir, PostChoice{})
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
