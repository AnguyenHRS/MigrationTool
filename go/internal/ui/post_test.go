package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"oxi2ohip/internal/orchestrator"
)

// stepFiveApp is a test app with a hotel selected and its gate opened by a clean online
// validate and dry run of "in"; the dry run and the post write their summary.json like the CLI.
func stepFiveApp(t *testing.T) (*App, *fakeCLI, string, func(func(ctx context.Context, args []string) string)) {
	t.Helper()
	a, f, root := testApp(t)
	a.hotel = &Hotel{HotelID: "HRSSG"}
	var mu sync.Mutex
	onPost := func(ctx context.Context, args []string) string { return `{"mode":"post","profiles":{"created":1}}` }
	a.run = func(ctx context.Context, args []string, stdout, stderr io.Writer) int {
		if !slices.Contains(args, "post") {
			return f.run(ctx, args, stdout, stderr)
		}
		f.calls = append(f.calls, args)
		dir := filepath.Join(root, "runs", fmt.Sprint(len(f.calls)))
		os.MkdirAll(dir, 0o755)
		makeStore(t, filepath.Join(root, "runs", "store.db")) // a post leaves its store (phase 32e)
		var out string
		if slices.Contains(args, "--dry-run") {
			out = `{"mode":"dry-run","profiles":{"planned":2},"reservations":{"planned":3},"problems":{"errors":0}}`
		} else {
			mu.Lock()
			post := onPost
			mu.Unlock()
			out = post(ctx, args)
		}
		var m map[string]any
		json.Unmarshal([]byte(out), &m)
		m["out"] = dir
		b, _ := json.Marshal(m)
		os.WriteFile(filepath.Join(dir, "summary.json"), b, 0o644)
		stdout.Write(b)
		return 0
	}
	a.Validate("in", false, false, false)
	if _, err := a.DryRun("in", PostChoice{}); err != nil {
		t.Fatal(err)
	}
	if g := a.PostGate("in"); g.Reason != "" {
		t.Fatalf("gate %+v", g)
	}
	return a, f, root, func(p func(ctx context.Context, args []string) string) {
		mu.Lock()
		onPost = p
		mu.Unlock()
	}
}

// TestPostRecords: Step 5 posts with --limit only after the hotel code is typed; the dry run's
// summary gives the totals and the post's summary the results, also after a restart.
func TestPostRecords(t *testing.T) {
	a, f, _, _ := stepFiveApp(t)
	if _, err := a.PostRecords("in", PostChoice{}, 1, "OTHER"); err == nil || !strings.Contains(err.Error(), "HRSSG") {
		t.Fatalf("wrong hotel code: %v", err)
	}
	if _, err := a.PostRecords("in", PostChoice{}, 0, "HRSSG"); err == nil {
		t.Fatal("0 records accepted")
	}
	before := len(f.calls)
	s := a.PostState("in")
	if fmt.Sprint(s.DryRun["reservations"]) != "map[planned:3]" || s.LastPost != nil || s.Done || s.PostAfterDry {
		t.Fatalf("before the post %+v", s)
	}
	old := time.Now().Add(-time.Minute) // the dry run was made before the post
	os.Chtimes(filepath.Join(a.dryOut[a.abs("in")], "summary.json"), old, old)
	r, err := a.PostRecords("in", PostChoice{}, 5, "hrssg")
	if err != nil || r.ExitCode != 0 {
		t.Fatalf("post %+v %v", r, err)
	}
	last := f.calls[len(f.calls)-1]
	if len(f.calls) != before+1 || !slices.Contains(last, "--limit") || last[slices.Index(last, "--limit")+1] != "5" {
		t.Errorf("post args %v", last)
	}
	s = a.PostState("in")
	if fmt.Sprint(s.LastPost["profiles"]) != "map[created:1]" || !s.Done || !s.PostAfterDry {
		t.Errorf("after the post %+v", s)
	}
	// The gate is unchanged by the post itself; a file added to the folder closes it (files that
	// leave do not, TestPostGateFilesLeave).
	os.WriteFile(filepath.Join(a.abs("in"), "b.xml"), []byte("<x/>"), 0o644)
	if _, err := a.PostRecords("in", PostChoice{}, 1, "HRSSG"); err == nil || !strings.Contains(err.Error(), "online check") {
		t.Errorf("post after a change: %v", err)
	}
	// An empty folder is refused, and no post runs (phase 20u).
	os.Remove(filepath.Join(a.abs("in"), "a.xml"))
	os.Remove(filepath.Join(a.abs("in"), "b.xml"))
	before = len(f.calls)
	if _, err := a.PostRecords("in", PostChoice{}, 1, "HRSSG"); err == nil || !strings.Contains(err.Error(), "no XML file") || len(f.calls) != before {
		t.Errorf("post of an empty folder: %v", err)
	}
}

// TestPostRecordsStop: Stop, Pause and Resume reach the running post's control, and the
// records' events reach the page in "post-batch" events, the last one before the result
// (phase 32a); no "log" or "post" event per line or record.
func TestPostRecordsStop(t *testing.T) {
	a, _, _, setPost := stepFiveApp(t)
	var mu sync.Mutex
	var batches []PostBatch
	var other []string
	a.Emit = func(ev string, d any) {
		mu.Lock()
		defer mu.Unlock()
		if ev == "post-batch" {
			batches = append(batches, d.(PostBatch))
		} else {
			other = append(other, ev)
		}
	}
	started := make(chan struct{})
	setPost(func(ctx context.Context, args []string) string {
		c := orchestrator.ControlFrom(ctx)
		c.Event(orchestrator.Event{Kind: "profile", SrcID: "1", Outcome: "created"})
		close(started)
		for !c.Stopped() {
			time.Sleep(5 * time.Millisecond)
		}
		return fmt.Sprintf(`{"mode":"post","paused":%v,"stopped":true,"notSent":{"profiles":1}}`, c.Paused())
	})
	type out struct {
		r   Result
		err error
	}
	done := make(chan out)
	go func() {
		r, err := a.PostRecords("in", PostChoice{}, 2, "HRSSG")
		done <- out{r, err}
	}()
	<-started
	a.PausePost()
	a.StopPost()
	o := <-done
	if o.err != nil || !strings.Contains(string(o.r.Output), `"paused":true`) {
		t.Fatalf("%+v %v", o.r, o.err)
	}
	mu.Lock()
	if len(batches) == 0 || batches[len(batches)-1].Counts["profile"]["created"] != 1 || len(other) != 0 {
		t.Errorf("batches %+v, other events %v", batches, other)
	}
	mu.Unlock()
	if len(o.r.Log) != 0 {
		t.Errorf("the result holds log lines: %v", o.r.Log)
	}
	if s := a.PostState("in"); s.Done {
		t.Error("a stopped post ticks the Post step")
	}
	a.StopPost() // no post running: nothing happens
}

func TestPostDone(t *testing.T) {
	for _, c := range []struct {
		summary string
		done    bool
	}{
		{`{"profiles":{"created":2,"failed":0},"reservations":{"created":1,"waiting":0},"problems":{"errors":0}}`, true},
		{`{"profiles":{"created":2},"reservations":{"waiting":1},"problems":{"errors":0}}`, false},
		{`{"profiles":{"created":2},"blocks":{"failed":1},"problems":{"errors":0}}`, false},
		{`{"profiles":{"created":2},"notSent":{"reservations":4},"problems":{"errors":0}}`, false},
		{`{"profiles":{"created":2},"stopped":true,"problems":{"errors":0}}`, false},
		{`{"profiles":{"created":2},"problems":{"errors":1}}`, false},
	} {
		if got := postDone(json.RawMessage(c.summary)); got != c.done {
			t.Errorf("%s: %v", c.summary, got)
		}
	}
}

// TestFailureLine: a post's result keeps no log line, except the reason when it could not run.
func TestFailureLine(t *testing.T) {
	ok := Result{ExitCode: 0, Log: []string{"profile 1 created", "warning: x"}}
	bad := Result{ExitCode: 2, Log: []string{"profile 1 created", "post: the lists are old", "warning: x", ""}}
	if got := failureLine(ok); len(got) != 0 {
		t.Errorf("ok: %v", got)
	}
	if got := failureLine(bad); len(got) != 1 || got[0] != "post: the lists are old" {
		t.Errorf("failed: %v", got)
	}
}
