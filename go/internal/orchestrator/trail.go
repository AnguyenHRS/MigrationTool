package orchestrator

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Phase 32d: the run trail. summary.json and problems.json are written once a post ends; a
// post killed midway left nothing but the store. The trail is written while the post runs:
//   - post.log: every log line of the run (CLI and app alike) and one line per finished record,
//   - problems.jsonl: each problem as soon as it is known, one JSON Issue per line,
//
// both masked like everything stored and synced at each finished record, so the next start
// (Recover) can tell what the killed run did.

// Trail file names in a run folder.
const (
	PostLogFile      = "post.log"
	ProblemsLineFile = "problems.jsonl"
)

// Trail is a live post's trail. Its methods are safe for concurrent use and do nothing on a
// nil Trail (tests and dry runs post without one).
type Trail struct {
	mu       sync.Mutex
	mask     func(string) string
	log      *os.File
	problems *os.File
	held     bytes.Buffer // lines written before Open (the run folder does not exist yet)
	partial  []byte       // a log line not ended yet (Writer)
	err      error        // the first write error; the trail stops writing, the post goes on
}

// NewTrail starts a trail; lines written before Open are held and written by Open. mask is
// applied to every line (the store's Mask: tokens and card numbers removed).
func NewTrail(mask func(string) string) *Trail {
	if mask == nil {
		mask = func(s string) string { return s }
	}
	return &Trail{mask: mask}
}

// SetMask replaces the mask (the card numbers are known only after the export is read).
func (t *Trail) SetMask(mask func(string) string) {
	if t == nil || mask == nil {
		return
	}
	t.mu.Lock()
	t.mask = mask
	t.mu.Unlock()
}

// Open creates post.log and problems.jsonl in the run folder and writes the lines held so far.
func (t *Trail) Open(dir string) error {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	open := func(name string) (*os.File, error) {
		return os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	}
	var err error
	if t.log, err = open(PostLogFile); err != nil {
		return err
	}
	if t.problems, err = open(ProblemsLineFile); err != nil {
		t.log.Close()
		t.log = nil
		return err
	}
	if t.held.Len() > 0 {
		t.write(t.log, t.held.Bytes())
		t.held.Reset()
	}
	return t.sync()
}

// Close flushes a line not ended yet and closes both files.
func (t *Trail) Close() error {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.partial) > 0 {
		t.logLine(string(t.partial))
		t.partial = nil
	}
	err := t.sync()
	for _, f := range []*os.File{t.log, t.problems} {
		if f != nil {
			f.Close()
		}
	}
	t.log, t.problems = nil, nil
	return err
}

// Line adds a log line (not synced: the next finished record syncs it).
func (t *Trail) Line(format string, args ...any) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.logLine(fmt.Sprintf(format, args...))
}

// Writer is an io.Writer whose lines go to post.log: the run's stderr is copied into it.
func (t *Trail) Writer() io.Writer { return trailWriter{t} }

type trailWriter struct{ t *Trail }

func (w trailWriter) Write(p []byte) (int, error) {
	t := w.t
	if t == nil {
		return len(p), nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.partial = append(t.partial, p...)
	for {
		i := bytes.IndexByte(t.partial, '\n')
		if i < 0 {
			break
		}
		t.logLine(strings.TrimRight(string(t.partial[:i]), "\r"))
		t.partial = t.partial[i+1:]
	}
	return len(p), nil
}

// Record notes a finished record and its problems, then syncs both files: once Record
// returns, the record is in the trail even if the process dies the next moment.
func (t *Trail) Record(kind, srcID, file, outcome string, problems []Issue) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.logLine(fmt.Sprintf("record %s %s %s (file %s)", kind, srcID, outcome, filepath.Base(file)))
	t.addProblems(problems)
	t.sync()
}

// Problems adds problems found outside a record (reading the files, the post-phases).
func (t *Trail) Problems(problems []Issue) {
	if t == nil || len(problems) == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.addProblems(problems)
	t.sync()
}

// add writes problems to the trail and appends them to list (res.Problems).
func (t *Trail) add(list []Issue, problems ...Issue) []Issue {
	t.Problems(problems)
	return append(list, problems...)
}

// Err is the first write error of the trail (nil when every line was written).
func (t *Trail) Err() error {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.err
}

// logLine writes one masked, time-stamped line; the caller holds t.mu.
func (t *Trail) logLine(line string) {
	b := []byte(time.Now().Format("15:04:05.000") + " " + t.mask(line) + "\n")
	if t.log == nil {
		t.held.Write(b)
		return
	}
	t.write(t.log, b)
}

func (t *Trail) addProblems(problems []Issue) {
	if t.problems == nil || len(problems) == 0 {
		return
	}
	var buf bytes.Buffer
	for _, p := range problems {
		b, err := json.Marshal(p)
		if err != nil {
			continue
		}
		buf.WriteString(t.mask(string(b)))
		buf.WriteByte('\n')
	}
	t.write(t.problems, buf.Bytes())
}

func (t *Trail) write(f *os.File, b []byte) {
	if t.err != nil {
		return
	}
	if _, err := f.Write(b); err != nil {
		t.err = err
	}
}

func (t *Trail) sync() error {
	for _, f := range []*os.File{t.log, t.problems} {
		if f == nil {
			continue
		}
		if err := f.Sync(); err != nil && t.err == nil {
			t.err = err
		}
	}
	return t.err
}

// ReadProblemLines reads a run's problems.jsonl; a last line cut off by a crash is skipped.
func ReadProblemLines(dir string) ([]Issue, error) {
	raw, err := os.ReadFile(filepath.Join(dir, ProblemsLineFile))
	if err != nil {
		return nil, err
	}
	var out []Issue
	for _, line := range strings.Split(string(raw), "\n") {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		var i Issue
		if json.Unmarshal([]byte(line), &i) == nil {
			out = append(out, i)
		}
	}
	return out, nil
}
