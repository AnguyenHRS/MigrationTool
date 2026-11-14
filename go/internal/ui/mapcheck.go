package ui

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
)

// Phase 23e: Step 3 Map no longer starts the mapping check by itself; it asks (Start or Ignore,
// with "Load the lists from OPERA Cloud first"). A check without an error is kept for the export
// folder with the Post gate's fingerprint (App.fingerprint: the mapping files, settings, .env,
// token file and the XML files), so an unchanged folder and mapping keep it after Ignore or a
// restart; a file added or changed, or a mapping file changed, closes it (covers, as the gate).

// MapState is the kept mapping check of a folder. Key names the mapping state the step's pop-up
// was answered for ("" when the folder cannot be read).
type MapState struct {
	Held bool   `json:"held"`
	Key  string `json:"key"`
}

// noteMapCheck keeps an online mapping check of the current export folder when it ran to its end
// without an error problem, and forgets the kept one otherwise.
func (a *App) noteMapCheck(r Result) {
	a.mu.Lock()
	folder := a.exportFolder
	a.mu.Unlock()
	if folder == "" {
		return
	}
	clean := r.ExitCode == 0
	if clean {
		var problems []struct {
			Severity string `json:"severity"`
		}
		if json.Unmarshal(r.Output, &problems) != nil {
			clean = false
		}
		for _, p := range problems {
			if p.Severity != "warning" {
				clean = false
			}
		}
	}
	fp, err := a.fingerprint(folder)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.mapChecked == nil {
		a.mapChecked = map[string]string{}
	}
	if clean && err == nil {
		a.mapChecked[a.abs(folder)] = fp
	} else {
		delete(a.mapChecked, a.abs(folder))
	}
	a.saveState()
}

// MapCheckState tells Step 3 whether the last mapping check without an error still holds for the
// folder, and the key of the mapping state now. No command runs; nothing is read from OPERA Cloud.
func (a *App) MapCheckState(folder string) MapState {
	if folder == "" || a.checkExportFolder(folder) != nil {
		return MapState{}
	}
	fp, err := a.fingerprint(folder)
	if err != nil {
		return MapState{}
	}
	sum := sha256.Sum256([]byte(fp))
	a.mu.Lock()
	defer a.mu.Unlock()
	return MapState{Held: covers(a.mapChecked[a.abs(folder)], fp), Key: hex.EncodeToString(sum[:8])}
}

// MapLoadLists is the Step 3 check box "Load the lists from OPERA Cloud first", saved per hotel.
func (a *App) MapLoadLists() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.mapLoadLists
}

// SetMapLoadLists saves the check box.
func (a *App) SetMapLoadLists(on bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.hotelsOn && a.hotel == nil {
		return errors.New("no hotel selected")
	}
	a.mapLoadLists = on
	return a.saveState()
}
