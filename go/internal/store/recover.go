package store

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Phase 32d: recovery at start. A post killed midway (crash, power cut, task manager) leaves
// its run unfinished in the runs table, maybe results the store refused in results.jsonl
// (phase 32c), and write calls with no answer recorded (HttpResponseCode -1). Recover puts the
// store right before anything else uses it; the caller (orchestrator.Recover) writes the
// interrupted run's summary from what Recover returns.

// migrationV13 records which run moved a job last, so an interrupted run can be summed up
// from the store (its own counts never reached summary.json).
const migrationV13 = `ALTER TABLE jobs ADD COLUMN run_id TEXT NOT NULL DEFAULT '';
` + migrationV13Index

const migrationV13Index = `CREATE INDEX IF NOT EXISTS jobs_run ON jobs (run_id);`

// hasColumn tells whether table has the column.
func hasColumn(tx *sql.Tx, table, column string) bool {
	var n int
	err := tx.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, table, column).Scan(&n)
	return err == nil && n > 0
}

// ResultsFile is a run's journal of refused results; ReplayedFile is its name once replayed,
// kept as a trace and never read again.
const (
	ResultsFile  = "results.jsonl"
	ReplayedFile = "results.replayed.jsonl"
)

// NoAnswerProblem is the StateDescription of a write call whose answer was never recorded.
const NoAnswerProblem = "no answer recorded: the run was interrupted"

// currentRun is the run the store works for now ("" outside a post).
func (s *Store) currentRun() string {
	s.dur.mu.Lock()
	defer s.dur.mu.Unlock()
	return s.dur.journalRun
}

// InterruptedRun is a post run that never finished, as the store saw it at recovery.
type InterruptedRun struct {
	ID      string
	Started string // RFC 3339, as stored
	// Jobs counts the run's jobs per entity, step and status (create jobs and extra steps).
	Jobs []RunJobCount
	// Files is each file of the run's records and its RawFile status (Done, Failed, Unknown,
	// Waiting, Pending), after UpdateFileStatuses; FailedUpdate when its failed jobs are all
	// updates (phase 37c).
	Files map[string]string
}

// RunJobCount is one line of InterruptedRun.Jobs.
type RunJobCount struct {
	Entity, Step string
	Status       Status
	N            int
}

// RecoverReport is what Recover did.
type RecoverReport struct {
	Replayed    int // results.jsonl lines written to the store
	CallsClosed int // HttpRequest rows moved from -1 to 0
	Interrupted []InterruptedRun
}

// Recover replays every results.jsonl under runsDir, closes the write calls left at -1 and
// returns the post runs that never finished, with their jobs and files. It needs the store's
// run lock (a writable store), so it never runs beside a live post: an unfinished run is then
// truly interrupted. Running it twice changes nothing the second time.
func (s *Store) Recover(ctx context.Context, runsDir string) (RecoverReport, error) {
	var rep RecoverReport
	if err := s.writable(); err != nil {
		return rep, err
	}
	n, err := s.replayResults(ctx, runsDir)
	rep.Replayed = n
	if err != nil {
		return rep, err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE HttpRequest SET HttpResponseCode = 0, StateDescription = ?
		WHERE HttpResponseCode = ?`, NoAnswerProblem, CallPending)
	if err != nil {
		return rep, fmt.Errorf("recover calls: %w", err)
	}
	c, _ := res.RowsAffected()
	rep.CallsClosed = int(c)
	// Only a recovery reads the file statuses (runDetails), and refreshing them all takes about a
	// minute on a large store: a start with nothing to recover leaves them alone.
	var unfinished int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs WHERE mode = 'post' AND finished = ''`).Scan(&unfinished); err != nil {
		return rep, fmt.Errorf("recover runs: %w", err)
	}
	if rep.Replayed == 0 && rep.CallsClosed == 0 && unfinished == 0 {
		return rep, nil
	}
	if err := s.UpdateFileStatuses(ctx); err != nil {
		return rep, fmt.Errorf("recover file statuses: %w", err)
	}
	rep.Interrupted, err = s.unfinishedRuns(ctx)
	return rep, err
}

// replayResults writes each line of each run's results.jsonl to the store, then renames the
// file so it is not read again.
func (s *Store) replayResults(ctx context.Context, runsDir string) (int, error) {
	paths, _ := filepath.Glob(filepath.Join(runsDir, "*", ResultsFile))
	sort.Strings(paths)
	total := 0
	for _, p := range paths {
		lines, err := readResultLines(p)
		if err != nil {
			return total, err
		}
		for _, l := range lines {
			ok, err := s.replay(ctx, l)
			if err != nil {
				return total, fmt.Errorf("replay %s: %w", p, err)
			}
			if ok {
				total++
			}
		}
		if err := os.Rename(p, filepath.Join(filepath.Dir(p), ReplayedFile)); err != nil {
			return total, fmt.Errorf("replay %s: %w", p, err)
		}
	}
	return total, nil
}

// readResultLines reads a journal. A last line cut off by the crash is skipped: its write was
// not synced, so the result it held never counted as kept.
func readResultLines(path string) ([]ResultLine, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []ResultLine
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var l ResultLine
		if json.Unmarshal([]byte(line), &l) != nil {
			continue
		}
		out = append(out, l)
	}
	return out, sc.Err()
}

// replay applies one kept result to its job, only while the job is still inflight (a later
// run may have verified it since). It reports whether the store changed.
func (s *Store) replay(ctx context.Context, l ResultLine) (bool, error) {
	j, ok, err := s.Get(ctx, l.Entity, l.SrcID, l.Step)
	if err != nil || !ok || j.Status != Inflight {
		return false, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	prev := s.swapRun(l.Run) // the job is credited to the run that sent the call
	defer s.swapRun(prev)
	switch l.Status {
	case Done:
		if strings.TrimSpace(l.DstID) == "" {
			return false, nil
		}
		set, args := doneSet, []any{l.DstID}
		if l.Mark != "" {
			set, args = doneSetMark, []any{l.DstID, l.Mark}
		}
		if l.SeedLabel != 0 {
			set, args = set+labelSet, append(args, l.SeedLabel)
		}
		if _, err := s.moveOn(ctx, tx, j, []Status{Inflight}, Done, set, args...); err != nil {
			return false, ignoreTransition(err)
		}
		if l.SeedFile != "" || l.SeedHash != "" {
			if _, err := tx.ExecContext(ctx, seedSQL, j.Entity, j.SrcID, StepUpdate, l.DstID, l.SeedFile, l.SeedHash, now(), now(), l.SeedLabel); err != nil {
				return false, fmt.Errorf("seed %s %s: %w", j.Entity, j.SrcID, err)
			}
		}
	case Failed, Inflight:
		if _, err := s.moveOn(ctx, tx, j, []Status{Inflight}, l.Status, "last_error = ?", l.LastError); err != nil {
			return false, ignoreTransition(err)
		}
	default:
		return false, nil
	}
	return true, tx.Commit()
}

func ignoreTransition(err error) error {
	if errors.Is(err, ErrTransition) || errors.Is(err, errNoJob) {
		return nil
	}
	return err
}

// swapRun sets the store's current run and returns the one before.
func (s *Store) swapRun(run string) string {
	s.dur.mu.Lock()
	defer s.dur.mu.Unlock()
	prev := s.dur.journalRun
	s.dur.journalRun = run
	return prev
}

// unfinishedRuns lists the post runs with no finish time, oldest first.
func (s *Store) unfinishedRuns(ctx context.Context) ([]InterruptedRun, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, started FROM runs WHERE mode = 'post' AND finished = '' ORDER BY started`)
	if err != nil {
		return nil, fmt.Errorf("recover runs: %w", err)
	}
	var runs []InterruptedRun
	for rows.Next() {
		var r InterruptedRun
		if err := rows.Scan(&r.ID, &r.Started); err != nil {
			rows.Close()
			return nil, err
		}
		runs = append(runs, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range runs {
		if err := s.runDetails(ctx, &runs[i]); err != nil {
			return nil, err
		}
	}
	return runs, nil
}

func (s *Store) runDetails(ctx context.Context, r *InterruptedRun) error {
	rows, err := s.db.QueryContext(ctx, `SELECT entity, step, status, COUNT(*) FROM jobs WHERE run_id = ?
		GROUP BY entity, step, status ORDER BY entity, step, status`, r.ID)
	if err != nil {
		return fmt.Errorf("recover run %s: %w", r.ID, err)
	}
	for rows.Next() {
		var c RunJobCount
		if err := rows.Scan(&c.Entity, &c.Step, &c.Status, &c.N); err != nil {
			rows.Close()
			return err
		}
		r.Jobs = append(r.Jobs, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	// The files of the run's create jobs, with their status from RawFile (the version the job
	// came from); a file without a RawFile row is Unknown.
	rows, err = s.db.QueryContext(ctx, `SELECT DISTINCT j.file, COALESCE((SELECT f.FileProcessingStatus FROM RawFile f
			WHERE f.Filename = j.file AND f.ContentHash = j.file_hash ORDER BY f.Version DESC LIMIT 1), '')
		FROM jobs j WHERE j.run_id = ? AND j.step = ? AND j.file <> ''`, r.ID, StepCreate)
	if err != nil {
		return fmt.Errorf("recover run %s files: %w", r.ID, err)
	}
	defer rows.Close()
	r.Files = map[string]string{}
	for rows.Next() {
		var file, status string
		if err := rows.Scan(&file, &status); err != nil {
			return err
		}
		if status == "" {
			status = "Unknown"
		}
		// A file holding several records keeps the worst status (failed before unknown …).
		if fileStatusRank[status] >= fileStatusRank[r.Files[file]] {
			r.Files[file] = status
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	return s.recoverUpdates(ctx, r)
}

// recoverUpdates adds the files of the run's update jobs (phase 37c): a record created by an
// earlier run has no create job in this one, so its newer export is only known by its update.
// Failed → FailedUpdate (in OPERA Cloud, the update refused), inflight → Unknown, done → Done;
// a file keeps the worst status, so one with a failed create stays Failed.
func (s *Store) recoverUpdates(ctx context.Context, r *InterruptedRun) error {
	rows, err := s.db.QueryContext(ctx, `SELECT file, status FROM jobs WHERE run_id = ? AND step = ? AND file <> ''`, r.ID, StepUpdate)
	if err != nil {
		return fmt.Errorf("recover run %s updates: %w", r.ID, err)
	}
	defer rows.Close()
	for rows.Next() {
		var file string
		var st Status
		if err := rows.Scan(&file, &st); err != nil {
			return err
		}
		status := map[Status]string{Done: "Done", Failed: "FailedUpdate", Inflight: "Unknown", Waiting: "Waiting"}[st]
		if status == "" {
			status = "Pending"
		}
		if fileStatusRank[status] >= fileStatusRank[r.Files[file]] {
			r.Files[file] = status
		}
	}
	return rows.Err()
}

var fileStatusRank = map[string]int{"": -1, "Done": 0, "NotUpdated": 0, "Pending": 1, "Waiting": 2, "Unknown": 3, "FailedUpdate": 4, "Failed": 5}

// MarkInterrupted finishes an interrupted run with its recovered summary (JSON).
func (s *Store) MarkInterrupted(ctx context.Context, id, summary string) error {
	if err := s.writable(); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE runs SET finished = ?, summary = ? WHERE id = ? AND finished = ''`, now(), summary, id)
	return err
}
