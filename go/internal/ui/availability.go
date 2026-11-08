package ui

import (
	"context"
	"errors"
	"path/filepath"
)

// Availability balance (phase 20g1) runs `monitor availability`: the V5 availability report
// against the saved OPERA Cloud availability, offline; Read back again adds --refresh, which
// reads the business date and getInventoryStatistics with GETs only. The screen never posts.
// The chosen report is remembered per hotel with the utility files (key availabilityKind).

const availabilityKind = "availability-report"

// Availability compares the report with the saved OPERA Cloud availability (no cloud call).
func (a *App) Availability(report string) (Result, error) {
	return a.availability(report, false)
}

// AvailabilityRefresh reads OPERA Cloud first (GETs only), saves it, then compares.
func (a *App) AvailabilityRefresh(report string) (Result, error) {
	return a.availability(report, true)
}

func (a *App) availability(report string, refresh bool) (Result, error) {
	if report == "" {
		return Result{}, errors.New("choose the V5 availability report first")
	}
	args := []string{"monitor", "availability", a.abs(report)}
	if refresh {
		args = append(args, "--refresh")
	}
	return a.command(context.Background(), nil, args...)
}

// AvailabilityFile is the report last chosen for this hotel.
func (a *App) AvailabilityFile() string { return a.UtilityFile(availabilityKind) }

// SetAvailabilityFile remembers the report ("" forgets it).
func (a *App) SetAvailabilityFile(report string) error {
	return a.SetUtilityFile(availabilityKind, report)
}

// OpenAvailabilityReport opens a file dialog for the V5 availability report (.txt).
func (a *App) OpenAvailabilityReport(current string) (string, error) {
	if a.PickOpenFile == nil {
		return "", errors.New("no file dialog")
	}
	dir := a.abs(filepath.Dir(a.paths.Store))
	if current != "" {
		dir = filepath.Dir(a.abs(current))
	}
	return a.PickOpenFile("V5 availability report", dir, "avail")
}
