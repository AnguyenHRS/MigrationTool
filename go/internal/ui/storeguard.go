package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"oxi2ohip/internal/fsutil"
	"oxi2ohip/internal/store"
)

// Phase 32e: what Step 5 shows when the job store is not safe to post with. The gate's Store
// field holds the kind, its Reason the text, and the page offers the matching buttons.
const (
	storeSync    = "sync"    // on a network drive or in a sync folder: confirm (AcceptSyncFolder) or move it
	storeMissing = "missing" // no store (or a blank one), but the hotel has posted: Restore latest backup or Start a new store
	storeCorrupt = "corrupt" // the last post was refused by the store's quick_check: the same two buttons
)

// storeGuardState is the app's memory of the checks (guarded by App.mu). The gate reads only
// file names and times: the full check of the store (PRAGMA quick_check) is the post's own, at
// its start, so a gate refresh after a post never reads the whole file (phase 32a).
type storeGuardState struct {
	syncOK map[string]bool // store path -> the user confirmed it (until the app closes)
	// refused: store path -> what a post refused it as (damaged, or blank with post history)
	// and the file key then; it stands until the files change (Restore, Start new, a copy put
	// back by hand).
	refused map[string]refusal
	// The last post-history answer, keyed by the runs folder's time (a new run folder changes it).
	histKey string
	hist    bool
}

type refusal struct{ kind, key string }

// storeProblem returns the kind and the reason of a store problem that closes the gate, or
// "" when the store is fine. It reads files, so the caller does not hold a.mu.
func (a *App) storeProblem() (kind, reason, backup string) {
	a.mu.Lock()
	path := a.abs(a.paths.Store)
	ok := a.guard.syncOK[path]
	ref := a.guard.refused[path]
	posted := false
	for _, run := range a.lastPost {
		posted = posted || run != ""
	}
	a.mu.Unlock()
	if path == "" {
		return "", "", ""
	}
	if why := fsutil.SyncOrNetwork(path); why != "" && !ok {
		return storeSync, "The job store is " + why + ". A sync client or a network drive can copy or lock a SQLite store while it is written, and a damaged store makes the next post create records again. Move the hotel folder to a local drive, or confirm to post from here.", ""
	}
	if b := store.LatestBackup(path); b != "" {
		backup = filepath.Base(b)
	}
	if ref.kind != "" && ref.key == storeFileKey(path) {
		if ref.kind == storeCorrupt {
			return storeCorrupt, "The last post was refused: the job store failed its integrity check. A post with it could create records again.", backup
		}
		return storeMissing, "The last post was refused: the job store is empty, but this hotel has posted before. A post with it would create every record again.", backup
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if posted || a.postHistory(filepath.Dir(path)) {
			return storeMissing, "The job store is missing, but this hotel has posted before. A new empty store would post every record again.", backup
		}
	}
	return "", "", ""
}

// postHistory is store.HasPostHistory, kept while the runs folder is unchanged: a hotel that
// never posted has no store, and its gate is read often.
func (a *App) postHistory(runs string) bool {
	key := runs + "|" + fileKey(runs)
	a.mu.Lock()
	if a.guard.histKey == key {
		h := a.guard.hist
		a.mu.Unlock()
		return h
	}
	a.mu.Unlock()
	h := store.HasPostHistory(runs)
	a.mu.Lock()
	a.guard.histKey, a.guard.hist = key, h
	a.mu.Unlock()
	return h
}

// notePostRefusal remembers a post refused for its store (damaged, or blank with post
// history), so Step 5 offers the way out; a.mu is not held.
func (a *App) notePostRefusal(r Result) {
	kind := ""
	for _, l := range r.Log {
		switch {
		case strings.Contains(l, store.ErrCorrupt.Error()):
			kind = storeCorrupt
		case strings.Contains(l, store.ErrMissing.Error()) && kind == "":
			kind = storeMissing
		}
	}
	if kind == "" {
		return
	}
	a.mu.Lock()
	path := a.abs(a.paths.Store)
	a.mu.Unlock()
	key := storeFileKey(path)
	a.mu.Lock()
	if a.guard.refused == nil {
		a.guard.refused = map[string]refusal{}
	}
	a.guard.refused[path] = refusal{kind, key}
	a.mu.Unlock()
}

// storeFileKey changes whenever the store or its log is replaced or written.
func storeFileKey(path string) string { return fileKey(path) + "|" + fileKey(path+"-wal") }

func fileKey(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return "-"
	}
	return fmt.Sprintf("%d@%d", info.Size(), info.ModTime().UnixNano())
}

// idle refuses a store change while a command or a post runs.
func (a *App) idle(what string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.post != nil || a.busy {
		return errors.New(what + ": another task is running")
	}
	return nil
}

func (a *App) forgetRefusal(path string) {
	a.mu.Lock()
	delete(a.guard.refused, path)
	a.mu.Unlock()
}

// RestoreStore puts the newest backup in place of the missing or damaged job store (the old
// files are kept beside it as store.db.aside-<time>). It returns the backup used. Records
// posted after that backup are not in it; the next post searches OPERA Cloud before it
// creates them.
func (a *App) RestoreStore() (string, error) {
	if err := a.licensed(); err != nil {
		return "", err
	}
	if err := a.idle("restore the job store"); err != nil {
		return "", err
	}
	if kind, _, _ := a.storeProblem(); kind != storeMissing && kind != storeCorrupt {
		return "", errors.New("restore the job store: the store is not missing or damaged")
	}
	a.mu.Lock()
	path := a.abs(a.paths.Store)
	a.mu.Unlock()
	b, err := store.Restore(path)
	if err != nil {
		return "", err
	}
	a.forgetRefusal(path)
	return filepath.Base(b), nil
}

// StartNewStore starts an empty job store in place of the missing or damaged one, after the
// user typed the hotel code. Every record posted before is then unknown to the tool.
func (a *App) StartNewStore(hotelCode string) error {
	if err := a.licensed(); err != nil {
		return err
	}
	if err := a.idle("start a new job store"); err != nil {
		return err
	}
	a.mu.Lock()
	h := a.hotel
	path := a.abs(a.paths.Store)
	a.mu.Unlock()
	if h == nil {
		return errors.New("start a new job store: select a hotel first")
	}
	if !strings.EqualFold(strings.TrimSpace(hotelCode), h.HotelID) {
		return errors.New("start a new job store: type the hotel code " + h.HotelID + " to confirm")
	}
	if kind, _, _ := a.storeProblem(); kind != storeMissing && kind != storeCorrupt {
		return errors.New("start a new job store: the store is not missing or damaged")
	}
	if err := store.StartNew(path); err != nil {
		return err
	}
	a.forgetRefusal(path)
	return nil
}

// AcceptSyncFolder confirms the job store in its network or sync folder until the app closes.
func (a *App) AcceptSyncFolder() error {
	if err := a.licensed(); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.guard.syncOK == nil {
		a.guard.syncOK = map[string]bool{}
	}
	a.guard.syncOK[a.abs(a.paths.Store)] = true
	return nil
}
