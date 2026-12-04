package ui

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"oxi2ohip/internal/cli"
	"oxi2ohip/internal/oxi"
)

// cardsApp is a test app whose validate commands record the card cache they were given.
func cardsApp(t *testing.T) (a *App, seen *[]*oxi.CardCache, exit *int, stopIn *bool) {
	t.Helper()
	a, f, _ := testApp(t)
	// A fresh copy of the lists: the online part loads none.
	a.paths.Catalogue = "snapshot"
	writeEmptySnapshot(a.abs("snapshot"))
	stampLists(a.abs("snapshot"), time.Now())
	seen, exit, stopIn = &[]*oxi.CardCache{}, new(int), new(bool)
	a.run = func(ctx context.Context, args []string, stdout, stderr io.Writer) int {
		if slices.Contains(args, "validate") {
			*seen = append(*seen, oxi.CardCacheFrom(ctx))
			if *stopIn {
				a.Cancel() // the user's Stop while this part runs
			}
			if *exit != cli.ExitOK {
				return *exit
			}
		}
		if slices.Contains(args, "post") {
			*seen = append(*seen, oxi.CardCacheFrom(ctx))
		}
		return f.run(ctx, args, stdout, stderr)
	}
	return a, seen, exit, stopIn
}

// TestCheckCardsOnePerCheck: the online part gets the cache the offline part filled, once;
// then nothing is kept.
func TestCheckCardsOnePerCheck(t *testing.T) {
	a, seen, _, _ := cardsApp(t)
	if _, err := a.Validate("in", true, false, false); err != nil {
		t.Fatal(err)
	}
	if a.cards == nil {
		t.Fatal("the offline part kept no cards")
	}
	if _, err := a.Validate("in", false, false, false); err != nil {
		t.Fatal(err)
	}
	if len(*seen) != 2 || (*seen)[0] == nil || (*seen)[1] != (*seen)[0] {
		t.Fatalf("caches %v", *seen)
	}
	if a.cards != nil {
		t.Error("cards kept after the online part")
	}
	// A second online part (no offline part before it) reads every file itself.
	a.Validate("in", false, false, false)
	if (*seen)[2] != nil {
		t.Error("a second online part reused the cards")
	}
	// Each Check starts its own cache.
	a.Validate("in", true, false, false)
	if (*seen)[3] == nil || (*seen)[3] == (*seen)[0] {
		t.Error("a new Check reused the old cache")
	}
}

// TestCheckCardsDropped: a stopped or failed offline part, a hotel or folder switch and
// EndCheck keep nothing; an online part of another folder gets no cards.
func TestCheckCardsDropped(t *testing.T) {
	cases := map[string]func(a *App, exit *int, stop *bool){
		"stopped": func(a *App, _ *int, stop *bool) { *stop = true },
		"failed":  func(a *App, exit *int, _ *bool) { *exit = cli.ExitError },
	}
	for name, before := range cases {
		t.Run(name, func(t *testing.T) {
			a, _, exit, stop := cardsApp(t)
			before(a, exit, stop)
			a.Validate("in", true, false, false)
			if a.cards != nil {
				t.Error("cards kept")
			}
		})
	}
	after := map[string]func(a *App){
		"hotel switch": func(a *App) {
			a.mu.Lock()
			a.useHotel(Hotel{})
			a.mu.Unlock()
		},
		"folder switch": func(a *App) {
			os.MkdirAll(a.abs("other"), 0o755)
			if err := a.SetExportFolder("other"); err != nil {
				t.Fatal(err)
			}
		},
		"end of the Check": func(a *App) { a.EndCheck() },
	}
	for name, do := range after {
		t.Run(name, func(t *testing.T) {
			a, _, _, _ := cardsApp(t)
			a.Validate("in", true, false, false)
			if a.cards == nil {
				t.Fatal("no cards after the offline part")
			}
			do(a)
			if a.cards != nil {
				t.Error("cards kept")
			}
		})
	}
	t.Run("another folder", func(t *testing.T) {
		a, seen, _, _ := cardsApp(t)
		os.MkdirAll(a.abs("other"), 0o755)
		os.WriteFile(filepath.Join(a.abs("other"), "b.xml"), []byte("<x/>"), 0o644)
		a.Validate("in", true, false, false)
		a.Validate("other", false, false, false)
		if len(*seen) != 2 || (*seen)[1] != nil || a.cards != nil {
			t.Errorf("caches %v, kept %v", *seen, a.cards != nil)
		}
	})
}

// TestDryRunNoCheckCards: the Review step's dry run never gets the Check's cards.
func TestDryRunNoCheckCards(t *testing.T) {
	a, seen, _, _ := cardsApp(t)
	a.Validate("in", true, false, false)
	a.DryRun("in", PostChoice{})
	if len(*seen) < 2 || (*seen)[len(*seen)-1] != nil {
		t.Errorf("caches %v", *seen)
	}
}
