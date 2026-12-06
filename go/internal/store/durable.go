package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"oxi2ohip/internal/crashpoint"
)

// Phase 32c: a result of a call already sent is never lost. It is written even when the run is
// cancelled, retried a few times, and when the store still refuses it, kept in the run's result
// journal (results.jsonl) and the run is stopped.

// resultRetries are the pauses between the tries of a result write (a var for tests).
var resultRetries = []time.Duration{100 * time.Millisecond, 500 * time.Millisecond, 2 * time.Second}

// durable is the Store's part for phase 32c, set once per run.
type durable struct {
	mu           sync.Mutex
	onWriteError func(error)
	journalPath  string
	journalRun   string
	journal      *os.File
}

// OnWriteError sets the function told about every failed store write of a run (the post
// stops on it); nil removes it.
func (s *Store) OnWriteError(f func(error)) {
	s.dur.mu.Lock()
	s.dur.onWriteError = f
	s.dur.mu.Unlock()
}

// SetResultJournal names the run's results.jsonl; it is created only when a result cannot be
// written to the store.
func (s *Store) SetResultJournal(path, run string) {
	s.dur.mu.Lock()
	defer s.dur.mu.Unlock()
	if s.dur.journal != nil {
		s.dur.journal.Close()
		s.dur.journal = nil
	}
	s.dur.journalPath, s.dur.journalRun = path, run
}

// closeJournal closes the result journal (Close).
func (s *Store) closeJournal() {
	s.dur.mu.Lock()
	defer s.dur.mu.Unlock()
	if s.dur.journal != nil {
		s.dur.journal.Close()
		s.dur.journal = nil
	}
}

// writeFailed tells the run about a failed write. A refused status change (ErrTransition) and
// a cancelled context are not store failures.
func (s *Store) writeFailed(err error) {
	if err == nil || errors.Is(err, ErrTransition) || errors.Is(err, errNoJob) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return
	}
	s.dur.mu.Lock()
	f := s.dur.onWriteError
	s.dur.mu.Unlock()
	if f != nil {
		f(err)
	}
}

// ResultLine is one line of results.jsonl: a result the store could not take. Never a body;
// LastError is masked like everything stored.
type ResultLine struct {
	Time      string `json:"time"`
	Run       string `json:"run"`
	Entity    string `json:"entity"`
	SrcID     string `json:"srcId"`
	Step      string `json:"step"`
	Status    Status `json:"status"`
	DstID     string `json:"dstId,omitempty"`
	LastError string `json:"lastError,omitempty"`
	// SeedFile and SeedHash: the version seeded with a create (DoneSeed); SeedLabel its OXI
	// label (phase 59b), written on the create job too.
	SeedFile  string `json:"seedFile,omitempty"`
	SeedHash  string `json:"seedHash,omitempty"`
	SeedLabel int64  `json:"seedLabel,omitempty"`
	// Mark: the mark written with a done result (DoneMatch, MarkMatched).
	Mark string `json:"mark,omitempty"`
	// StoreError is why the store refused it.
	StoreError string `json:"storeError"`
}

// keepResult appends a line to the result journal and syncs it to disk.
func (s *Store) keepResult(l ResultLine) error {
	s.dur.mu.Lock()
	defer s.dur.mu.Unlock()
	if s.dur.journalPath == "" {
		return errors.New("no result journal for this run")
	}
	if s.dur.journal == nil {
		if err := os.MkdirAll(filepath.Dir(s.dur.journalPath), 0o755); err != nil {
			return err
		}
		f, err := os.OpenFile(s.dur.journalPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return err
		}
		s.dur.journal = f
	}
	l.Time = now()
	l.Run = s.dur.journalRun
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	if _, err := s.dur.journal.Write(append(b, '\n')); err != nil {
		return err
	}
	return s.dur.journal.Sync()
}

// result writes the result of a call already sent: with the run's cancel removed, tried again
// after resultRetries, and else kept in the result journal (the error says so) and reported.
func (s *Store) result(ctx context.Context, line ResultLine, write func(context.Context) (Job, error)) (Job, error) {
	ctx = context.WithoutCancel(ctx)
	var j Job
	var err error
	for try := 0; ; try++ {
		if j, err = write(ctx); err == nil {
			return j, nil
		}
		if errors.Is(err, ErrTransition) || errors.Is(err, errNoJob) || s.readOnly || try >= len(resultRetries) {
			break
		}
		time.Sleep(resultRetries[try])
	}
	if errors.Is(err, ErrTransition) || errors.Is(err, errNoJob) || s.readOnly {
		return Job{}, err
	}
	line.LastError = s.Mask(line.LastError)
	line.StoreError = s.Mask(err.Error())
	if jerr := s.keepResult(line); jerr != nil {
		err = fmt.Errorf("%w; the result could not be kept in results.jsonl either: %v", err, jerr)
	} else {
		err = fmt.Errorf("%w; the result is kept in results.jsonl", err)
	}
	s.writeFailed(err)
	return Job{}, err
}

// querier is a database or a transaction.
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// exec runs a write and reports a failure to the run (OnWriteError).
func (s *Store) exec(ctx context.Context, q querier, query string, args ...any) (sql.Result, error) {
	if err := crashpoint.StoreFault(); err != nil {
		s.writeFailed(err)
		return nil, err
	}
	res, err := q.ExecContext(ctx, query, args...)
	if err != nil && ctx.Err() == nil {
		s.writeFailed(err)
	}
	return res, err
}

// VersionSeed is the version recorded with a create (StepUpdate job, done, the body hash), so
// the next export of the record sends an update only when its content changed (phase 19).
// Label is the export's OXI label (phase 59b, 0 = unknown), recorded on the create job and the
// seeded update job, so an older export is never sent over this version.
type VersionSeed struct {
	File  string
	Hash  string
	Label int64
}

// DoneSeed records the cloud ID (inflight -> done) and, with seed, the version just created,
// in one transaction: a crash never leaves a created record without its version.
func (s *Store) DoneSeed(ctx context.Context, j Job, dstID string, seed *VersionSeed) (Job, error) {
	return s.doneWith(ctx, j, dstID, seed, "")
}

// DoneMatch records the cloud ID of a record matched to one already in OPERA Cloud (inflight ->
// done) with the mark MarkMatched, in one statement (phase 48): the store did not create it,
// so a profile gets only add-only updates. No version is seeded.
func (s *Store) DoneMatch(ctx context.Context, j Job, dstID string) (Job, error) {
	return s.doneWith(ctx, j, dstID, nil, MarkMatched)
}

// doneSetMark is doneSet that writes a mark.
const doneSetMark = "dst_id = ?, last_error = '', mark = ?"

func (s *Store) doneWith(ctx context.Context, j Job, dstID string, seed *VersionSeed, mark string) (Job, error) {
	crashpoint.Hit("before-done")
	if strings.TrimSpace(dstID) == "" {
		return Job{}, errors.New("done needs the cloud ID")
	}
	if mark != "" && s.version < 8 {
		return Job{}, fmt.Errorf("job store schema version %d has no mark", s.version)
	}
	line := ResultLine{Entity: j.Entity, SrcID: j.SrcID, Step: j.Step, Status: Done, DstID: dstID, Mark: mark}
	if seed != nil {
		line.SeedFile, line.SeedHash, line.SeedLabel = seed.File, seed.Hash, seed.Label
	}
	set, args := doneSet, []any{dstID}
	if mark != "" {
		set, args = doneSetMark, []any{dstID, mark}
	}
	if seed != nil && seed.Label != 0 {
		set, args = set+labelSet, append(args, seed.Label)
	}
	return s.result(ctx, line, func(ctx context.Context) (Job, error) {
		if s.readOnly {
			return Job{}, errors.New("job store is read-only")
		}
		if err := crashpoint.StoreFault(); err != nil {
			return Job{}, err
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return Job{}, err
		}
		defer tx.Rollback()
		done, err := s.moveOn(ctx, tx, j, []Status{Inflight}, Done, set, args...)
		if err != nil {
			return Job{}, err
		}
		if seed != nil {
			if _, err := tx.ExecContext(ctx, seedSQL, j.Entity, j.SrcID, StepUpdate, dstID, seed.File, seed.Hash, now(), now(), seed.Label); err != nil {
				return Job{}, fmt.Errorf("seed %s %s: %w", j.Entity, j.SrcID, err)
			}
		}
		if err := tx.Commit(); err != nil {
			return Job{}, fmt.Errorf("%s %s -> done: %w", j.Entity, j.SrcID, err)
		}
		return done, nil
	})
}
