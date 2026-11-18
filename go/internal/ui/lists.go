package ui

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The OPERA Cloud lists are downloaded once and saved (the catalogue snapshot); Step 2's online
// Check loads them when there is no saved copy or it is older than listsMaxAge, and everything
// after it (the mapping check, Validate again, the dry run, the post) reads the saved copy.
// The load time is stamped in a small file next to the lists, not inside them, so the snapshot
// files stay byte-identical for the same cloud (catalogue.Write). The stamp is part of the Post
// gate's fingerprint: loading the lists again closes the gate.

const (
	listsMaxAge = 24 * time.Hour
	listsStamp  = "loaded-at.txt"
)

// stampLists records when the lists in dir were loaded.
func stampLists(dir string, at time.Time) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, listsStamp), []byte(at.UTC().Format(time.RFC3339Nano)+"\n"), 0o644)
}

// ListsInfo tells Step 2 and the Post screen how old the saved lists are.
type ListsInfo struct {
	Set        bool   `json:"set"`        // a saved copy is in use
	LoadedAt   string `json:"loadedAt"`   // RFC 3339; "" when the copy has no stamp (made by hand or by the CLI)
	AgeMinutes int    `json:"ageMinutes"` // minutes since LoadedAt; 0 when it is unknown
	Stale      bool   `json:"stale"`      // unknown age, or older than 24 h: Check loads the lists again
}

// ListsAge reads the stamp of the lists in use. No command runs and nothing is read from OPERA Cloud.
func (a *App) ListsAge() ListsInfo {
	a.mu.Lock()
	dir := a.paths.Catalogue
	a.mu.Unlock()
	return a.listsInfo(dir, time.Now())
}

func (a *App) listsInfo(dir string, now time.Time) ListsInfo {
	if dir == "" {
		return ListsInfo{Stale: true}
	}
	info := ListsInfo{Set: true, Stale: true}
	raw, err := os.ReadFile(filepath.Join(a.abs(dir), listsStamp))
	if err != nil {
		return info
	}
	at, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(string(raw)))
	if err != nil {
		return info
	}
	age := max(now.Sub(at), 0)
	info.LoadedAt = at.UTC().Format(time.RFC3339)
	info.AgeMinutes = int(age / time.Minute)
	info.Stale = age > listsMaxAge
	return info
}

// listsOld is true only for a stamped copy older than listsMaxAge: the Post gate refuses it. A
// copy with no stamp is not refused there (Check loads it again; see Validate), so a folder
// checked before this rule keeps working until its next Check.
func (a *App) listsOld() bool {
	i := a.ListsAge()
	return i.Set && i.LoadedAt != "" && i.Stale
}
