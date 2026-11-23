package ui

import (
	"context"
	"errors"
	stdlog "log"
	"os"
	"path/filepath"

	"oxi2ohip/internal/orchestrator"
	"oxi2ohip/internal/store"
)

// Phase 32d: recovery at app start and at each hotel switch. A post killed with the app
// (crash, power cut, task manager) is summed up from the store before anything else uses it:
// its run folder gets summary.json (interrupted) and files.json, the export folder's last post
// points at it (Step 5 shows the banner with Sort files), and the copies of the settings that
// the killed post left next to the store are removed. A live post checks again by itself.

// RecoverAtStart runs the recovery for the selected hotel when the app starts. A function, not
// a method, so the page cannot call it (Wails binds every method of App).
func RecoverAtStart(a *App) {
	if a.mode == ModeAssistant {
		return // the assistant's window never posts; the main window recovers
	}
	a.recoverRuns()
}

// recoverRuns recovers the selected hotel's job store. It is skipped while a task runs, and
// when another process holds the store (a CLI post: its run is not interrupted, it is live).
// The caller does not hold a.mu.
func (a *App) recoverRuns() {
	a.mu.Lock()
	if a.hotel == nil || a.busy || a.post != nil {
		a.mu.Unlock()
		return
	}
	a.busy, a.busyWhat = true, "recovering an interrupted post"
	storePath := a.abs(a.paths.Store)
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.busy, a.busyWhat = false, ""
		a.mu.Unlock()
	}()
	runs := store.RunsDir(storePath)
	removeRunSettings(runs)
	if _, err := os.Stat(storePath); err != nil {
		return // no store yet: nothing was ever posted
	}
	st, err := store.Open(storePath)
	if errors.Is(err, store.ErrLocked) {
		stdlog.Printf("recovery skipped: %v", err)
		return
	}
	if err != nil {
		stdlog.Printf("recovery: %v", err)
		return
	}
	defer st.Close()
	recovered, err := orchestrator.Recover(context.Background(), st, runs)
	if err != nil {
		stdlog.Printf("recovery: %v", err)
	}
	if len(recovered) == 0 {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, r := range recovered {
		stdlog.Printf("recovery: the post %s was interrupted; summary in %s", r.Run, r.Dir)
		if r.Folder == "" {
			continue
		}
		key := a.abs(r.Folder)
		// Only a newer run replaces the folder's last post (run names sort by time).
		if prev := a.lastPost[key]; prev == "" || filepath.Base(prev) < r.Run {
			a.lastPost[key] = r.Dir
		}
	}
	if err := a.saveState(); err != nil {
		stdlog.Printf("recovery: state not saved: %v", err)
	}
}

// removeRunSettings removes the settings copies (settings-ui-*.json) a post writes next to the
// store and removes when it ends; one left there belongs to a post that was killed.
func removeRunSettings(runs string) {
	left, _ := filepath.Glob(filepath.Join(runs, "settings-ui-*.json"))
	for _, f := range left {
		if err := os.Remove(f); err == nil {
			stdlog.Printf("recovery: removed %s", f)
		}
	}
}
