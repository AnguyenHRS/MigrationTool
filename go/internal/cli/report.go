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
	"strings"
	"time"

	"oxi2ohip/internal/report"
	"oxi2ohip/internal/store"
)

// reportSummary is the JSON printed by `report`. Fields are in sorted key order.
type reportSummary struct {
	// ByHand counts the records resolved by hand (`resolve apply`, phase 23d) per entity, in the
	// whole store: an apply is not part of a run.
	ByHand       map[string]int      `json:"byHand"`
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
	open := fs.Bool("open", false, "the open steps: every job that is not done")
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
	if *open && (*all || *runID != "") {
		return fail(errors.New("--open excludes --run and --all"))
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
	if *open {
		if err := reportOpen(ctx, st, runsDir, stdout); err != nil {
			return fail(err)
		}
		return exitOK
	}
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
	if s.ByHand, err = byHand(ctx, st); err != nil {
		return fail(err)
	}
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

// openSummary is the JSON printed by `report --open`. Fields are in sorted key order.
type openSummary struct {
	Counts map[string]map[string]int `json:"counts"` // kind -> status
	CSV    string                    `json:"csv"`
	Open   int                       `json:"open"`
	Rows   []report.OpenStep         `json:"rows"`
}

// reportOpen lists every job that is not done (phase 21c) and writes open-steps.csv into a
// run folder of its own. It reads the store and looks where the files are; nothing else.
func reportOpen(ctx context.Context, st *store.Store, runsDir string, stdout io.Writer) error {
	jobs, err := st.Jobs(ctx, time.Time{}, time.Time{})
	if err != nil {
		return err
	}
	rows := report.OpenSteps(jobs, FileFolder)
	dir := filepath.Join(runsDir, "open-"+time.Now().Format("20060102-150405"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	s := openSummary{Counts: report.OpenCounts(rows), CSV: filepath.Join(dir, "open-steps.csv"), Open: len(rows), Rows: rows}
	f, err := os.Create(s.CSV)
	if err != nil {
		return err
	}
	if err := report.WriteOpenCSV(f, rows); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return writeJSON(stdout, s)
}

// FileFolder tells where a job's file is now: the sort folder the app moved it into, or
// report.FolderTop while it is still in its export folder. The job keeps the path the file was
// posted from (a relative one is read from the working directory, as the post did), which may
// already be inside a sort folder.
func FileFolder(path string) string {
	path = filepath.FromSlash(strings.ReplaceAll(path, `\`, "/"))
	dir, base := filepath.Dir(path), filepath.Base(path)
	if IsSortFolder(filepath.Base(dir)) {
		dir = filepath.Dir(dir)
	}
	if isFile(filepath.Join(dir, base)) {
		return report.FolderTop
	}
	for _, s := range SortFolders {
		if isFile(filepath.Join(dir, s, base)) {
			return s
		}
	}
	return report.FolderGone
}

func isFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}

// byHand counts the create jobs done with the mark manual, per entity.
func byHand(ctx context.Context, st *store.Store) (map[string]int, error) {
	all, err := st.Jobs(ctx, time.Time{}, time.Time{})
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	for _, j := range all {
		if j.Step == store.StepCreate && j.Status == store.Done && j.Mark == store.MarkManual {
			out[j.Entity]++
		}
	}
	return out, nil
}
