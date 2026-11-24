package ui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"oxi2ohip/internal/orchestrator"
	"oxi2ohip/internal/store"
)

// Sorting the export folder after a post (decisions.md 2026-11-24). Every file of the run goes
// to the subfolder of its outcome; only a file the run did not send (a stop) stays, so a post of
// every record leaves the folder empty. A file whose record is in OPERA Cloud and whose update was
// refused goes to UPDATE (phase 37f; Failed_update before, phase 37c). Then the files of Failed,
// UPDATE, Pending and the legacy Failed_update whose records are all done in the job store (a later post finished their steps, or they were resolved by hand)
// go to Success, so every file ends in the folder that says where its records are.

// sortedMark is written in a run folder once its files are sorted: Step 5 offers Sort files
// for a post whose files were not (the app closed, or the move failed).
const sortedMark = "sorted.json"

// SortResult is what a sort did.
type SortResult struct {
	Moved   map[string][]string `json:"moved"`   // subfolder -> files moved there from the folder
	Left    []string            `json:"left"`    // not sent by the run: still in the folder
	Settled []string            `json:"settled"` // from Failed, UPDATE, Pending or Failed_update to Success: every record done
}

// outcomeFolder is the subfolder of each file outcome; NotSent has none (it stays).
var outcomeFolder = map[string]string{
	orchestrator.FileSuccess: "Success", orchestrator.FileFailed: "Failed", orchestrator.FilePending: "Pending",
	orchestrator.FileIgnore: "Ignore", orchestrator.FileUpdate: "UPDATE", orchestrator.FileFailedUpdate: "UPDATE",
}

// SortPostFiles sorts the files a post left directly in folder by its run's files.json, settles
// Failed, UPDATE, Pending and Failed_update (see above) and marks the run sorted.
func (a *App) SortPostFiles(folder, runFolder string) (SortResult, error) {
	if err := a.licensed(); err != nil {
		return SortResult{}, err
	}
	defer timed("SortPostFiles")()
	outcomes, err := a.runFiles(runFolder)
	if err != nil {
		return SortResult{}, fmt.Errorf("files.json of %s: %w", runFolder, err)
	}
	a.mu.Lock()
	storePath := a.abs(a.paths.Store)
	a.mu.Unlock()
	r, err := sortFolder(a.abs(folder), outcomes, storePath, a.abs)
	if err == nil {
		markSorted(a.abs(runFolder))
	}
	return r, err
}

// sortFolder is SortPostFiles on paths.
func sortFolder(dir string, outcomes map[string]string, storePath string, abs func(string) string) (SortResult, error) {
	r := SortResult{Moved: map[string][]string{}, Left: []string{}, Settled: []string{}}
	for _, sub := range outcomeFolder {
		r.Moved[sub] = []string{}
	}
	for f, o := range outcomes {
		if !inFolder(f, dir) || !fileExists(f) {
			continue // sorted already, or of another folder
		}
		sub, ok := outcomeFolder[o]
		if !ok {
			r.Left = append(r.Left, f)
			continue
		}
		to, err := moveUnique(f, filepath.Join(dir, sub))
		if err != nil {
			return r, err
		}
		r.Moved[sub] = append(r.Moved[sub], to)
	}
	settled, err := settle(dir, storePath, abs)
	r.Settled = append(r.Settled, settled...)
	return r, err
}

// settle moves to Success the files of dir's retry subfolders (Failed, UPDATE, Pending, Failed_update) whose records have
// jobs in the store and all of them done. A file without a job (never posted: invalid, or an
// older version of a record) stays where it is. No store yet: nothing to settle. abs makes a
// job's relative file path absolute (from the app's folder).
func settle(dir, storePath string, abs func(string) string) ([]string, error) {
	moved := []string{}
	if _, err := os.Stat(storePath); err != nil {
		return moved, nil
	}
	st, err := store.OpenReadOnly(storePath)
	if err != nil {
		return moved, fmt.Errorf("job store: %w", err)
	}
	jobs, err := st.Jobs(context.Background(), time.Time{}, time.Time{})
	st.Close()
	if err != nil {
		return moved, fmt.Errorf("job store: %w", err)
	}
	// base name (lower case) of a file of dir -> all its jobs done; the hashes its create jobs
	// were posted from; and whether an update was sent from it (phase 37c)
	done := map[string]bool{}
	created := map[string][]string{}
	updated := map[string]bool{}
	for _, j := range jobs {
		file := j.File
		if file != "" && !filepath.IsAbs(file) && abs != nil {
			file = abs(file)
		}
		if file == "" || !inFolder(file, dir) {
			continue
		}
		key := strings.ToLower(filepath.Base(file))
		ok, seen := done[key]
		done[key] = (ok || !seen) && j.Status == store.Done
		if j.Step == store.StepCreate {
			created[key] = append(created[key], j.FileHash)
		}
		if j.Step == store.StepUpdate && j.Status == store.Done {
			updated[key] = true
		}
	}
	for _, sub := range retryFolders {
		entries, err := os.ReadDir(filepath.Join(dir, sub))
		if err != nil {
			continue // no such subfolder
		}
		for _, e := range entries {
			key := strings.ToLower(e.Name())
			if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".xml") || !done[key] {
				continue
			}
			// Only the version that was posted: a changed export that was invalid has the
			// earlier version's jobs, all done, but is not in OPERA Cloud itself. A file of
			// UPDATE (or the legacy Failed_update) was not created from: its update job keeps the
			// body's hash, not the file's, so a done update of it is enough (phase 37c, 37f).
			sentUpdate := (sub == "UPDATE" || sub == "Failed_update") && updated[key]
			if h := sha256File(filepath.Join(dir, sub, e.Name())); !sentUpdate && (h == "" || !slices.Contains(created[key], h)) {
				continue
			}
			if fileExists(filepath.Join(dir, e.Name())) {
				continue // a newer export of the same name waits in the folder: leave both
			}
			to, err := moveUnique(filepath.Join(dir, sub, e.Name()), filepath.Join(dir, "Success"))
			if err != nil {
				return moved, err
			}
			moved = append(moved, to)
		}
	}
	return moved, nil
}

// moveUnique moves src into the folder dest (created when missing); a name already there gets
// -2, -3, ...; nothing is overwritten. It returns where the file went.
func moveUnique(src, dest string) (string, error) {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return "", err
	}
	base := filepath.Base(src)
	to := filepath.Join(dest, base)
	ext := filepath.Ext(base)
	for n := 2; fileExists(to); n++ {
		to = filepath.Join(dest, fmt.Sprintf("%s-%d%s", strings.TrimSuffix(base, ext), n, ext))
	}
	return to, os.Rename(src, to)
}

// markSorted writes the sorted mark in a run folder (nothing for no run).
func markSorted(runFolder string) {
	if runFolder == "" {
		return
	}
	b, _ := json.Marshal(map[string]string{"at": time.Now().UTC().Format(time.RFC3339)})
	os.WriteFile(filepath.Join(runFolder, sortedMark), b, 0o644)
}

// unsortedFiles counts the files of dir that a post run marked for a subfolder and that are still
// in dir, when the run is not marked sorted: Step 5 then offers Sort files.
func unsortedFiles(dir, runFolder string) int {
	if runFolder == "" || fileExists(filepath.Join(runFolder, sortedMark)) {
		return 0
	}
	raw, err := os.ReadFile(filepath.Join(runFolder, "files.json"))
	if err != nil {
		return 0
	}
	outcomes := map[string]string{}
	if json.Unmarshal(raw, &outcomes) != nil {
		return 0
	}
	n := 0
	for f, o := range outcomes {
		if _, ok := outcomeFolder[o]; ok && inFolder(f, dir) && fileExists(f) {
			n++
		}
	}
	return n
}

// sha256File is the hash the job store keeps for the file a record was posted from (as the
// post's fileHashes); empty when the file cannot be read.
func sha256File(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
