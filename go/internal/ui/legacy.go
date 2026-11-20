package ui

import "context"

// Sharing migration state with the old tool's data.db (decisions.md 2026-10-24), through the
// CLI's store commands so the two never drift. The result's output is the JSON report.

// ImportLegacy takes over what the old tool already created (read-only on data.db).
func (a *App) ImportLegacy(path string) (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	return a.command(context.Background(), nil, "store", "import-legacy", a.abs(path))
}

// ExportLegacy writes the job store's records into the old tool's data.db (a backup is made
// next to it first; the old tool must be closed).
func (a *App) ExportLegacy(path string) (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	return a.command(context.Background(), nil, "store", "export-legacy", a.abs(path))
}
