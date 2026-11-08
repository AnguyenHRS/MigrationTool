package ui

import (
	"context"
	"errors"
	"path/filepath"
)

// Reservation tracking (phase 20f) runs `monitor reservations`: offline from the job store and
// the saved read-back; Refresh adds --refresh, which reads OPERA Cloud by arrival range with
// GETs only. The screen never posts: its next steps link to the migration steps. The chosen
// extracts are remembered per hotel with the utility files (keys trackingKind, sinceKind).

const (
	trackingKind = "tracking-extract"
	sinceKind    = "tracking-since"
)

// Tracking compares the extract with the job store and the read-back (no cloud call); since is
// an older extract ("" for none).
func (a *App) Tracking(extract, since string) (Result, error) {
	return a.tracking(extract, since, false)
}

// TrackingRefresh reads OPERA Cloud first (GETs only), saves the read-back, then compares.
func (a *App) TrackingRefresh(extract, since string) (Result, error) {
	return a.tracking(extract, since, true)
}

func (a *App) tracking(extract, since string, refresh bool) (Result, error) {
	if extract == "" {
		return Result{}, errors.New("choose the V5 future reservations extract first")
	}
	args := []string{"monitor", "reservations", a.abs(extract)}
	if since != "" {
		args = append(args, "--since", a.abs(since))
	}
	if refresh {
		args = append(args, "--refresh")
	}
	return a.command(context.Background(), nil, args...)
}

// TrackingFiles are the extracts last chosen for this hotel: [extract, older extract].
func (a *App) TrackingFiles() []string {
	return []string{a.UtilityFile(trackingKind), a.UtilityFile(sinceKind)}
}

// SetTrackingFiles remembers the extracts ("" forgets one).
func (a *App) SetTrackingFiles(extract, since string) error {
	if err := a.SetUtilityFile(trackingKind, extract); err != nil {
		return err
	}
	return a.SetUtilityFile(sinceKind, since)
}

// OpenExtract opens a file dialog for a V5 future reservations extract (.xlsx or .csv).
func (a *App) OpenExtract(title, current string) (string, error) {
	if a.PickOpenFile == nil {
		return "", errors.New("no file dialog")
	}
	dir := a.abs(filepath.Dir(a.paths.Store))
	if current != "" {
		dir = filepath.Dir(a.abs(current))
	}
	return a.PickOpenFile(title, dir, "extract")
}
