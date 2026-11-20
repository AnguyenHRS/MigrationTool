package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// PendingFiles lists the files of an export folder that the last live post of that folder left
// Pending (a record failed validation, waits for a profile or block, or is unfinished) and that
// are still directly in the folder. Step 2 Check of the new layout (phase 20c) offers to move
// them into Pending; the old Post screen only offered it right after the post, so the offer
// was lost on a restart. The run folders sit next to the job store (internal/cli post).
func (a *App) PendingFiles(folder string) ([]string, error) {
	if err := a.licensed(); err != nil {
		return nil, err
	}
	a.mu.Lock()
	runs := filepath.Dir(a.abs(a.paths.Store))
	a.mu.Unlock()
	entries, err := os.ReadDir(runs)
	if err != nil {
		if os.IsNotExist(err) {
			return []string{}, nil
		}
		return nil, err
	}
	// Run folders are named yyyyMMdd-HHmmss (-2, -3 when two start in one second): newest first.
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	dir := a.abs(folder)
	for _, n := range names {
		raw, err := os.ReadFile(filepath.Join(runs, n, "files.json"))
		if err != nil {
			continue // a dry run or a utility run: no file outcomes
		}
		outcome := map[string]string{}
		if json.Unmarshal(raw, &outcome) != nil {
			continue
		}
		mine, out := false, []string{}
		for f, o := range outcome {
			if !inFolder(f, dir) {
				continue
			}
			mine = true
			if o != "Pending" {
				continue
			}
			if st, err := os.Stat(f); err == nil && !st.IsDir() {
				out = append(out, f)
			}
		}
		if mine {
			sort.Strings(out)
			return out, nil
		}
	}
	return []string{}, nil
}

// inFolder tells whether file sits directly in dir (either slash, any case), as the page's
// sameFolder does.
func inFolder(file, dir string) bool {
	norm := func(s string) string {
		return strings.TrimRight(strings.ToLower(filepath.ToSlash(s)), "/")
	}
	f := norm(file)
	i := strings.LastIndex(f, "/")
	return i >= 0 && f[:i] == norm(dir)
}
