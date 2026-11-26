package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Phase 32d: a post killed midway is summed up at the next start (app start, hotel switch,
// each live post). store.Recover puts the store right (results.jsonl replayed, calls with no
// answer closed, file statuses updated) and lists the runs that never finished; Recover writes
// the run folder of each as a finished post would have: summary.json (interrupted), problems.json
// from problems.jsonl and files.json for sorting the export folder.

// RecoveredCounts are an interrupted run's jobs of one kind, by status. The store knows a
// record is in the cloud (done), not whether it was created or matched.
type RecoveredCounts struct {
	Done       int `json:"done"`
	Failed     int `json:"failed"`
	Pending    int `json:"pending,omitempty"`
	Unfinished int `json:"unfinished"` // inflight: verified by the next run
	Waiting    int `json:"waiting"`
}

// RecoveredRun is an interrupted run as Recover wrote it.
type RecoveredRun struct {
	Run     string // run ID = run folder name
	Dir     string // run folder
	Folder  string // the export folder its files came from ("" when it touched no file)
	Summary PostSummary
}

// Recover recovers the job store at runsDir (the store's folder) and writes the run folder of
// every interrupted post. Running it again finds nothing more to do.
func Recover(ctx context.Context, st *store.Store, runsDir string) ([]RecoveredRun, error) {
	rep, err := st.Recover(ctx, runsDir)
	if err != nil {
		return nil, err
	}
	var out []RecoveredRun
	for _, ir := range rep.Interrupted {
		r, err := writeInterrupted(ir, runsDir)
		if err != nil {
			return out, fmt.Errorf("interrupted run %s: %w", ir.ID, err)
		}
		b, err := json.Marshal(r.Summary)
		if err != nil {
			return out, err
		}
		if err := st.MarkInterrupted(ctx, ir.ID, string(b)); err != nil {
			return out, fmt.Errorf("interrupted run %s: %w", ir.ID, err)
		}
		out = append(out, r)
	}
	return out, nil
}

// writeInterrupted writes summary.json, problems.json and files.json of an interrupted run.
// What the run wrote itself before it died is kept: a problems.json or files.json already there
// came from WritePost and is complete.
func writeInterrupted(ir store.InterruptedRun, runsDir string) (RecoveredRun, error) {
	dir := filepath.Join(runsDir, ir.ID)
	r := RecoveredRun{Run: ir.ID, Dir: dir}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return r, err
	}
	// The run wrote its summary (WritePost) but could not record its end in the store (a run
	// stopped by a store failure): its own summary is complete and is kept.
	if raw, err := os.ReadFile(filepath.Join(dir, "summary.json")); err == nil && json.Unmarshal(raw, &r.Summary) == nil && r.Summary.Run == ir.ID {
		files := map[string]string{}
		if b, err := os.ReadFile(filepath.Join(dir, "files.json")); err == nil {
			json.Unmarshal(b, &files)
		}
		r.Folder = commonFolder(files)
		return r, nil
	}
	problems, err := ReadProblemLines(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return r, err
	}
	if prev, ok := readProblemsJSON(dir); ok && len(prev) >= len(problems) {
		problems = prev
	} else {
		if problems == nil {
			problems = []Issue{}
		}
		if err := writeJSONFile(filepath.Join(dir, "problems.json"), problems); err != nil {
			return r, err
		}
	}
	files := map[string]string{}
	for f, status := range ir.Files {
		files[f] = fileOutcomeOf(status)
	}
	if _, err := os.Stat(filepath.Join(dir, "files.json")); errors.Is(err, os.ErrNotExist) && len(files) > 0 {
		if err := writeJSONFile(filepath.Join(dir, "files.json"), files); err != nil {
			return r, err
		}
	}
	r.Folder = commonFolder(files)
	s := PostSummary{Mode: "post", Out: dir, Run: ir.ID, Interrupted: true, Recovered: map[string]RecoveredCounts{}}
	for _, c := range ir.Jobs {
		key := c.Entity
		if c.Step != store.StepCreate {
			key = c.Entity + " " + c.Step
		}
		k := s.Recovered[key]
		switch c.Status {
		case store.Done:
			k.Done += c.N
		case store.Failed:
			k.Failed += c.N
		case store.Inflight:
			k.Unfinished += c.N
		case store.Waiting:
			k.Waiting += c.N
		default:
			k.Pending += c.N
		}
		s.Recovered[key] = k
	}
	for _, i := range problems {
		if i.Severity == transform.SeverityError {
			s.Problems.Errors++
		} else {
			s.Problems.Warnings++
		}
	}
	r.Summary = s
	return r, writeJSONFile(filepath.Join(dir, "summary.json"), s)
}

// fileOutcomeOf turns a RawFile status into a files.json outcome: only a file whose records
// are all in the cloud is Success; a failed one goes to Failed; one waiting or with an answer the
// run lost goes to Pending; one the run did not start stays in the folder (decisions.md 2026-11-24).
func fileOutcomeOf(status string) string {
	switch status {
	case "Done":
		return FileSuccess
	case "Failed":
		return FileFailed
	case "FailedUpdate": // phase 37c; in OPERA Cloud, only the update was refused: waits (phase 39b)
		return FilePending
	case "Waiting", "Unknown":
		return FilePending
	}
	return FileNotSent
}

func readProblemsJSON(dir string) ([]Issue, bool) {
	raw, err := os.ReadFile(filepath.Join(dir, "problems.json"))
	if err != nil {
		return nil, false
	}
	var p []Issue
	if json.Unmarshal(raw, &p) != nil {
		return nil, false
	}
	return p, true
}

// commonFolder is the folder most of the files are in (a post reads one folder).
func commonFolder(files map[string]string) string {
	n := map[string]int{}
	for f := range files {
		n[filepath.Dir(f)]++
	}
	dirs := make([]string, 0, len(n))
	for d := range n {
		dirs = append(dirs, d)
	}
	sort.Slice(dirs, func(i, j int) bool {
		if n[dirs[i]] != n[dirs[j]] {
			return n[dirs[i]] > n[dirs[j]]
		}
		return dirs[i] < dirs[j]
	})
	if len(dirs) == 0 {
		return ""
	}
	return dirs[0]
}
