package orchestrator

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"oxi2ohip/internal/store"
)

// TestWorkerPanicStopsRun: acceptance check of phase 32b. A panic while a record is being sent
// does not crash the post: the record's job stays inflight (its request went out, the next run
// checks it), it counts as unfinished with an error naming its file, the run is stopped like a
// user Stop (nothing new starts) and still ends with its summary.
func TestWorkerPanicStopsRun(t *testing.T) {
	want := validProfiles(t)
	cloud := newFakeCloud()
	ctrl := NewControl()
	var live []bool
	cloud.createErr = func(n int) (error, bool) {
		live = append(live, ctrl.Live())
		if n == 2 {
			panic("boom")
		}
		return nil, false
	}
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	opt := postOptions(t, st, cloud)
	opt.Workers = 1
	res, err := Post(WithControl(context.Background(), ctrl), profileFiles(t), opt)
	if err != nil {
		t.Fatal(err)
	}
	// The CLI's first Ctrl+C stops gracefully only while a live post runs (phase 32b).
	if len(live) == 0 || !live[0] || ctrl.Live() {
		t.Errorf("live during the post %v, after %v", live, ctrl.Live())
	}
	if !res.Stopped || !ctrl.Stopped() {
		t.Errorf("run not stopped: %v", res.Stopped)
	}
	if res.Profiles.Created != 1 || res.Profiles.Unfinished != 1 || cloud.creates != 2 || res.NotSent["profiles"] != want-2 {
		t.Errorf("%+v, %d creates, not sent %v; want 1 created, 1 unfinished, %d not sent", res.Profiles, cloud.creates, res.NotSent, want-2)
	}
	found := false
	for _, p := range res.Problems {
		if strings.Contains(p.Problem, "internal error: boom") && p.File != "" {
			found = true
		}
	}
	if !found {
		t.Errorf("no problem for the panicked record: %+v", res.Problems)
	}
	jobs, err := st.Jobs(context.Background(), time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	inflight := 0
	for _, j := range jobs {
		if j.Entity == store.EntityProfile && j.Status == store.Inflight {
			inflight++
		}
	}
	if inflight != 1 {
		t.Errorf("%d inflight profile jobs, want 1", inflight)
	}
}

// TestRunPoolPanicWithoutControl: without a control the pool stops handing out work after a
// panic and returns, never crashing.
func TestRunPoolPanicWithoutControl(t *testing.T) {
	var ran []int
	var panicked []int
	runPoolOnPanic(context.Background(), 1, 5, func(_ context.Context, i int) {
		if i == 1 {
			panic("boom")
		}
		ran = append(ran, i)
	}, func(i int, _ any) { panicked = append(panicked, i) })
	if len(panicked) != 1 || panicked[0] != 1 {
		t.Errorf("panicked %v", panicked)
	}
	// Index 2 may already have been handed out when the panic was seen; nothing after it.
	if len(ran) == 0 || ran[0] != 0 || len(ran) > 2 {
		t.Errorf("ran %v", ran)
	}
}
