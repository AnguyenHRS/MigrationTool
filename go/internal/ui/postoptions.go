package ui

import (
	"encoding/json"
	"os"

	"oxi2ohip/internal/config"
)

// PostOptionState is the four options of a post as settings.json holds them. The Review and
// Post screens have no switch for them: settings.json decides, Combine shares is always on
// (like Block links), and Review offers ResetPostOptions when one of the others is off.
type PostOptionState struct {
	CheckIn          bool `json:"checkIn"`
	CombineShares    bool `json:"combineShares"`
	CancellationSync bool `json:"cancellationSync"`
	ARAccounts       bool `json:"arAccounts"`
}

// PostOptions reads the options from the settings file (defaults when a key is missing).
func (a *App) PostOptions() (PostOptionState, error) {
	if err := a.licensed(); err != nil {
		return PostOptionState{}, err
	}
	s, err := config.LoadSettings(a.abs(a.paths.Settings))
	if err != nil {
		return PostOptionState{}, err
	}
	return PostOptionState{CheckIn: s.CheckIn, CombineShares: true, CancellationSync: s.CancellationSync, ARAccounts: s.ARAccounts}, nil
}

// writeMissingOptions (run when a hotel is opened, never on a read: the settings are part of
// the post gate's fingerprint) adds the four keys (on) to a settings file that lacks them, so a hotel's
// settings.json shows them; a key that is there, on or off, is never changed. Best effort: a
// file the strict loader refuses is left alone and PostOptions reports the error.
func (a *App) writeMissingOptions() {
	raw, err := os.ReadFile(a.abs(a.paths.Settings))
	keys := map[string]json.RawMessage{}
	if err == nil && json.Unmarshal(raw, &keys) != nil {
		return
	}
	var missing []string
	for _, k := range []string{"checkIn", "combineShares", "cancellationSync", "arAccounts"} {
		if _, ok := keys[k]; !ok {
			missing = append(missing, k)
		}
	}
	if len(missing) == 0 {
		return
	}
	a.updateSettings(func(set func(key string, v any, empty bool)) {
		for _, k := range missing {
			set(k, true, false)
		}
	})
}

// ResetPostOptions writes the default (on) for the four options into settings.json, every
// other key kept.
func (a *App) ResetPostOptions() (PostOptionState, error) {
	if err := a.licensed(); err != nil {
		return PostOptionState{}, err
	}
	err := a.updateSettings(func(set func(key string, v any, empty bool)) {
		for _, k := range []string{"checkIn", "combineShares", "cancellationSync", "arAccounts"} {
			set(k, true, false)
		}
	})
	if err != nil {
		return PostOptionState{}, err
	}
	return a.PostOptions()
}

// fixedChoice puts the options of settings.json over what the screen sent, so a stale choice
// (restored after a restart, or from an older build) cannot change a run.
func (a *App) fixedChoice(c PostChoice) PostChoice {
	if o, err := a.PostOptions(); err == nil {
		c.CheckIn, c.CombineShares, c.CancellationSync, c.ARAccounts = o.CheckIn, o.CombineShares, o.CancellationSync, o.ARAccounts
	}
	return c
}
