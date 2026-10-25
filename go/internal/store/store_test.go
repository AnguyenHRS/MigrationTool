package store

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var ctx = context.Background()

func openTemp(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "runs", "store.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}

func enqueue(t *testing.T, s *Store, src string) Job {
	t.Helper()
	j, err := s.Enqueue(ctx, EntityProfile, src, StepCreate, src+".xml", "hash")
	if err != nil {
		t.Fatal(err)
	}
	return j
}

// TestTransitions: acceptance check "state transitions". Every move from every status is
// tried; only the documented ones succeed.
func TestTransitions(t *testing.T) {
	type move struct {
		name string
		do   func(*Store, Job) (Job, error)
	}
	moves := []move{
		{"Begin", func(s *Store, j Job) (Job, error) { return s.Begin(ctx, j) }},
		{"Done", func(s *Store, j Job) (Job, error) { return s.Done(ctx, j, "123") }},
		{"Fail", func(s *Store, j Job) (Job, error) { return s.Fail(ctx, j, "bad") }},
		{"Unknown", func(s *Store, j Job) (Job, error) { return s.Unknown(ctx, j, "timeout") }},
		{"Wait", func(s *Store, j Job) (Job, error) { return s.Wait(ctx, j, []string{"500"}) }},
		{"Release", func(s *Store, j Job) (Job, error) { return s.Release(ctx, j) }},
		{"Retry", func(s *Store, j Job) (Job, error) { return s.Retry(ctx, j) }},
		{"Reject", func(s *Store, j Job) (Job, error) { return s.Reject(ctx, j, "not ACTIVE") }},
	}
	// How to bring a fresh job into each status.
	setup := map[Status]func(*Store, Job) Job{
		Pending:  func(s *Store, j Job) Job { return j },
		Waiting:  func(s *Store, j Job) Job { j, _ = s.Wait(ctx, j, []string{"1"}); return j },
		Inflight: func(s *Store, j Job) Job { j, _ = s.Begin(ctx, j); return j },
		Done:     func(s *Store, j Job) Job { j, _ = s.Begin(ctx, j); j, _ = s.Done(ctx, j, "9"); return j },
		Failed:   func(s *Store, j Job) Job { j, _ = s.Begin(ctx, j); j, _ = s.Fail(ctx, j, "x"); return j },
	}
	allowed := map[Status]map[string]Status{
		Pending:  {"Begin": Inflight, "Wait": Waiting, "Reject": Failed},
		Waiting:  {"Wait": Waiting, "Release": Pending, "Reject": Failed},
		Inflight: {"Begin": Inflight, "Done": Done, "Fail": Failed, "Unknown": Inflight},
		Done:     {},
		Failed:   {"Retry": Pending},
	}
	s, _ := openTemp(t)
	n := 0
	for from, prep := range setup {
		for _, m := range moves {
			n++
			j := prep(s, enqueue(t, s, "job"+strings.Repeat("x", n)))
			if j.Status != from {
				t.Fatalf("setup %s gave %s", from, j.Status)
			}
			got, err := m.do(s, j)
			want, ok := allowed[from][m.name]
			switch {
			case ok && err != nil:
				t.Errorf("%s from %s: %v", m.name, from, err)
			case ok && got.Status != want:
				t.Errorf("%s from %s gave %s, want %s", m.name, from, got.Status, want)
			case !ok && !errors.Is(err, ErrTransition):
				t.Errorf("%s from %s: err = %v, want ErrTransition", m.name, from, err)
			}
		}
	}
}

func TestAttemptsDstIDAndWaiting(t *testing.T) {
	s, _ := openTemp(t)
	j := enqueue(t, s, "100")
	j, _ = s.Begin(ctx, j)
	j, _ = s.Unknown(ctx, j, "timeout")
	j, _ = s.Begin(ctx, j)
	if j.Attempt != 2 || j.LastError != "timeout" {
		t.Errorf("job = %+v", j)
	}
	if _, err := s.Done(ctx, j, " "); err == nil {
		t.Error("done without cloud ID accepted")
	}
	if _, err := s.Done(ctx, j, "C-77"); err != nil {
		t.Fatal(err)
	}
	if id, ok, _ := s.DstID(ctx, EntityProfile, "100"); !ok || id != "C-77" {
		t.Errorf("DstID = %q %v", id, ok)
	}
	if _, ok, _ := s.DstID(ctx, EntityProfile, "nope"); ok {
		t.Error("DstID for an unknown job")
	}

	w := enqueue(t, s, "200")
	w, _ = s.Wait(ctx, w, []string{"500", "600"})
	if w.WaitingOn != "500,600" || w.NextAction() != ActionWait {
		t.Errorf("waiting job = %+v", w)
	}
	// Re-enqueueing a known job keeps its state (resume), only the file is refreshed.
	again, _ := s.Enqueue(ctx, EntityProfile, "200", StepCreate, "new.xml", "h2")
	if again.Status != Waiting || again.File != "new.xml" || again.FileHash != "h2" {
		t.Errorf("re-enqueue = %+v", again)
	}
	c, _ := s.Counts(ctx)
	if c[EntityProfile][Done] != 1 || c[EntityProfile][Waiting] != 1 {
		t.Errorf("counts = %v", c)
	}
}

// TestEnqueueChangedFile: a failed job is pending again on the next run, changed export or not
// (the fix may be in OPERA Cloud or the mapping); a done job keeps the hash it was posted from,
// so every run can tell it is older than the export.
func TestEnqueueChangedFile(t *testing.T) {
	s, _ := openTemp(t)
	failed := enqueue(t, s, "f1")
	failed, _ = s.Begin(ctx, failed)
	failed, _ = s.Fail(ctx, failed, "bad name")
	same, _ := s.Enqueue(ctx, EntityProfile, "f1", StepCreate, "f1.xml", "hash")
	if same.Status != Pending || same.LastError != "" {
		t.Errorf("unchanged file: %+v", same)
	}
	same, _ = s.Begin(ctx, same)
	same, _ = s.Fail(ctx, same, "bad name")
	fixed, _ := s.Enqueue(ctx, EntityProfile, "f1", StepCreate, "f1.xml", "fixed")
	if fixed.Status != Pending || fixed.LastError != "" || fixed.FileHash != "fixed" {
		t.Errorf("changed file: %+v", fixed)
	}

	done := enqueue(t, s, "d1")
	done, _ = s.Begin(ctx, done)
	done, _ = s.Done(ctx, done, "C-1")
	for range 2 {
		again, _ := s.Enqueue(ctx, EntityProfile, "d1", StepCreate, "d1.xml", "newer")
		if again.Status != Done || again.FileHash != "hash" || again.DstID != "C-1" {
			t.Errorf("done job: %+v", again)
		}
	}
}

// TestNoBlindCreateRetry: acceptance check. Whatever happens to a sent create, the store
// never hands out a plain create again; only verify-then-create.
func TestNoBlindCreateRetry(t *testing.T) {
	s, path := openTemp(t)
	j := enqueue(t, s, "300")
	if j.NextAction() != ActionCreate {
		t.Fatalf("fresh job: %s", j.NextAction())
	}
	j, _ = s.Begin(ctx, j)
	if j.NextAction() != ActionVerifyThenCreate {
		t.Errorf("after Begin: %s", j.NextAction())
	}
	j, _ = s.Unknown(ctx, j, "HTTP 502")
	if j.NextAction() != ActionVerifyThenCreate {
		t.Errorf("after a 5xx: %s", j.NextAction())
	}
	// A reopened store says the same.
	s.Close()
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	j, _, _ = s2.Get(ctx, EntityProfile, "300", StepCreate)
	if j.NextAction() != ActionVerifyThenCreate {
		t.Errorf("after reopen: %s", j.NextAction())
	}
	// A failed create is not retried on its own either.
	j, _ = s2.Fail(ctx, j, "400 invalid")
	if j.NextAction() != ActionNone {
		t.Errorf("failed job: %s", j.NextAction())
	}
}

// TestResumeAfterKill: acceptance check. A child process marks a create inflight and is
// killed (os.Exit, no Close, no clean shutdown). The parent reopens the store: the job is
// inflight and resumes as verify-then-create.
func TestResumeAfterKill(t *testing.T) {
	if path := os.Getenv("STORE_KILL_CHILD"); path != "" {
		s, err := Open(path)
		if err != nil {
			os.Exit(2)
		}
		j, _ := s.Enqueue(ctx, EntityReservation, "28486651", StepCreate, "f.xml", "h")
		if _, err := s.Begin(ctx, j); err != nil {
			os.Exit(2)
		}
		os.Exit(3) // killed between sending the create and hearing back
	}
	path := filepath.Join(t.TempDir(), "store.db")
	cmd := exec.Command(os.Args[0], "-test.run=^TestResumeAfterKill$")
	cmd.Env = append(os.Environ(), "STORE_KILL_CHILD="+path)
	err := cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 {
		t.Fatalf("child: %v", err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	j, ok, err := s.Get(ctx, EntityReservation, "28486651", StepCreate)
	if err != nil || !ok {
		t.Fatalf("job lost after kill: %v", err)
	}
	if j.Status != Inflight || j.Attempt != 1 || j.NextAction() != ActionVerifyThenCreate {
		t.Errorf("after kill: %+v -> %s", j, j.NextAction())
	}
}

func TestReadOnly(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "none.db")
	if _, err := OpenReadOnly(missing); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing store: %v", err)
	}
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Error("OpenReadOnly created a store")
	}
	s, path := openTemp(t)
	j := enqueue(t, s, "400")
	j, _ = s.Begin(ctx, j)
	s.Done(ctx, j, "C-1")
	s.Close()
	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if id, ok, _ := ro.DstID(ctx, EntityProfile, "400"); !ok || id != "C-1" {
		t.Errorf("read-only DstID = %q", id)
	}
	if _, err := ro.Enqueue(ctx, EntityProfile, "500", StepCreate, "", ""); err == nil {
		t.Error("read-only store accepted a write")
	}
}

// Hard rule 2: no card number reaches the store, even inside an error text from OHIP.
func TestNoCardNumberInStore(t *testing.T) {
	pan := strings.Repeat("4111", 4) // well-known test PAN, built in code (decisions.md)
	if got := Scrub("card " + pan + " declined; also 4111 1111 1111 1111"); strings.Contains(got, pan) || !strings.Contains(got, "XXXXXXXXXXXX1111") || strings.Contains(got, "4111 1111") {
		t.Errorf("scrub = %q", got)
	}
	if got := Scrub(strings.Repeat("é", 2000)); !strings.HasSuffix(got, "...") || !utf8Valid(got) {
		t.Error("long error not cut cleanly")
	}

	s, path := openTemp(t)
	j := enqueue(t, s, "600")
	j, _ = s.Begin(ctx, j)
	s.Fail(ctx, j, "OHIP: invalid card "+pan)
	s.Close()
	digits := regexp.MustCompile(`\d{13,19}`)
	files, _ := filepath.Glob(path + "*") // store.db plus WAL/SHM files
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), pan) || digits.Match(data) {
			t.Errorf("%s contains a card-like number", filepath.Base(f))
		}
	}
}

func utf8Valid(s string) bool { return strings.ToValidUTF8(s, "�") == s }
