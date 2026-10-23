package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"oxi2ohip/internal/report"
	"oxi2ohip/internal/store"
)

// reportSummary is the JSON printed by `report`. Fields are in sorted key order.
type reportSummary struct {
	Counts       report.Counts       `json:"counts"`
	CSV          string              `json:"csv"`
	ErrorClasses []report.ErrorClass `json:"errorClasses"`
	Finished     string              `json:"finished,omitempty"`
	HTTPRequests map[string]int      `json:"httpRequests"` // OHIP calls (each try) per HTTP code; "0" = no answer
	Jobs         int                 `json:"jobs"`
	Mode         string              `json:"mode,omitempty"`
	Run          string              `json:"run"` // "all" with --all
	Started      string              `json:"started,omitempty"`
	Summary      json.RawMessage     `json:"summary,omitempty"` // the run's own summary
}

// runReport summarises the job store, read-only: the jobs one run changed (--run, default
// the latest post), or every job (--all). It writes report.csv into the run folder.
func runReport(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	fs := newFlagSet("report", g, stderr)
	runID := fs.String("run", "", "run ID (default: the latest post)")
	all := fs.Bool("all", false, "every job in the store, not one run")
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	fail := func(err error) int {
		fmt.Fprintln(stderr, "report:", err)
		return exitProblems
	}
	if *all && *runID != "" {
		return fail(errors.New("--run and --all exclude each other"))
	}
	st, err := store.OpenReadOnly(g.store)
	if errors.Is(err, os.ErrNotExist) {
		return fail(fmt.Errorf("no job store at %s", g.store))
	}
	if err != nil {
		return fail(err)
	}
	defer st.Close()

	runsDir := filepath.Dir(g.store)
	var s reportSummary
	var jobs []store.Job
	var dir string
	if *all {
		s.Run = "all"
		dir = filepath.Join(runsDir, "report-"+time.Now().Format("20060102-150405"))
		jobs, err = st.Jobs(ctx, time.Time{}, time.Time{})
	} else {
		var r store.Run
		if *runID != "" {
			r, err = st.GetRun(ctx, *runID)
		} else {
			r, err = st.LatestRun(ctx, "post")
		}
		if errors.Is(err, store.ErrNoRun) {
			if *runID != "" {
				return fail(fmt.Errorf("no run %s in %s", *runID, g.store))
			}
			return fail(fmt.Errorf("no post run in %s", g.store))
		}
		if err != nil {
			return fail(err)
		}
		s.Run, s.Mode, s.Started = r.ID, r.Mode, r.Started.UTC().Format(time.RFC3339)
		to := r.Finished
		if to.IsZero() {
			to = time.Now() // killed or still running: everything since its start
		} else {
			s.Finished = r.Finished.UTC().Format(time.RFC3339)
		}
		if r.Summary != "" && json.Valid([]byte(r.Summary)) {
			s.Summary = json.RawMessage(r.Summary)
		}
		dir = filepath.Join(runsDir, r.ID)
		jobs, err = st.Jobs(ctx, r.Started, to)
	}
	if err != nil {
		return fail(err)
	}
	s.Jobs = len(jobs)
	s.Counts, s.ErrorClasses = report.Build(jobs)
	runFilter := s.Run
	if *all {
		runFilter = ""
	}
	calls, err := st.CallCount(ctx, runFilter)
	if err != nil {
		return fail(err)
	}
	s.HTTPRequests = map[string]int{}
	for code, n := range calls {
		s.HTTPRequests[strconv.Itoa(code)] = n
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fail(err)
	}
	s.CSV = filepath.Join(dir, "report.csv")
	f, err := os.Create(s.CSV)
	if err != nil {
		return fail(err)
	}
	if err := report.WriteCSV(f, jobs); err != nil {
		f.Close()
		return fail(err)
	}
	if err := f.Close(); err != nil {
		return fail(err)
	}
	if err := writeJSON(stdout, s); err != nil {
		return fail(err)
	}
	return exitOK
}
