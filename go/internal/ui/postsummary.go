package ui

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"oxi2ohip/internal/fsutil"
)

// SavePostSummary writes the end-of-post summary (phase 41b, user 2026-11-27: files per folder
// and records per kind, made by Step 5) to path, chosen with SaveCSV, and returns the path
// written (.csv added when missing). Counts only: the page builds it from summary.json, which
// holds no body and no card data.
func (a *App) SavePostSummary(path, csv string) (string, error) {
	if err := a.licensed(); err != nil {
		return "", err
	}
	if path == "" {
		return "", errors.New("no file chosen")
	}
	if !strings.EqualFold(filepath.Ext(path), ".csv") {
		path += ".csv"
	}
	if err := fsutil.WriteAtomic(path, []byte(csv), 0o644); err != nil {
		return "", fmt.Errorf("save %s: %w", filepath.Base(path), err)
	}
	return path, nil
}
