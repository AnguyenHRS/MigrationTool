package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// TestPostLogHasEveryRecord: with a trail, a post writes one line per finished record to
// post.log as it goes and every problem to problems.jsonl, the same problems the summary
// counts; lines are masked.
func TestPostLogHasEveryRecord(t *testing.T) {
	dir := t.TempDir()
	trail := NewTrail(func(s string) string { return strings.ReplaceAll(s, "tok-SECRET-1234", "[redacted]") })
	trail.Line("before the folder: %s", "held") // the CLI's lines before the run folder exists
	if err := trail.Open(dir); err != nil {
		t.Fatal(err)
	}
	trail.Line("card token tok-SECRET-1234 used")

	ctrl := NewControl()
	var mu sync.Mutex
	var events []Event
	ctrl.Event = func(e Event) {
		mu.Lock()
		events = append(events, e)
		mu.Unlock()
	}
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	opt := postOptions(t, st, newFakeCloud())
	opt.Trail = trail
	res, err := Post(WithControl(context.Background(), ctrl), sampleFiles(t), opt)
	if err != nil {
		t.Fatal(err)
	}
	if err := trail.Close(); err != nil {
		t.Fatal(err)
	}
	if len(events) == 0 {
		t.Fatal("the post finished no record")
	}

	raw, err := os.ReadFile(filepath.Join(dir, PostLogFile))
	if err != nil {
		t.Fatal(err)
	}
	log := string(raw)
	for _, e := range events {
		want := fmt.Sprintf("record %s %s %s (file %s)", e.Kind, e.SrcID, e.Outcome, filepath.Base(e.File))
		if !strings.Contains(log, want) {
			t.Errorf("post.log has no line %q", want)
		}
	}
	// Beyond the screen's events, post.log has a line for each profile embedded in a
	// reservation or block file (a record of the store, not of its file).
	if n, embedded := strings.Count(log, " record "), strings.Count(log, " record profile "); n < len(events) || n-len(events) > embedded {
		t.Errorf("%d record lines (%d profiles) for %d finished records", n, embedded, len(events))
	}
	if res.Profiles.FromReservations == 0 {
		t.Error("no embedded profile in the samples: the line count above proves less")
	}
	if strings.Contains(log, "tok-SECRET-1234") || !strings.Contains(log, "[redacted]") {
		t.Error("post.log is not masked")
	}
	if i, j := strings.Index(log, "held"), strings.Index(log, "[redacted]"); i < 0 || i > j {
		t.Error("the line held before the run folder is missing or out of order")
	}

	lines, err := ReadProblemLines(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := issueKeys(lines), issueKeys(res.Problems); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("problems.jsonl differs from the post's problems:\n got %d %v\nwant %d %v", len(got), got, len(want), want)
	}
	if len(res.Problems) == 0 {
		t.Error("the samples gave no problem: the check above proves nothing")
	}
}

func issueKeys(list []Issue) []string {
	out := make([]string, 0, len(list))
	for _, i := range list {
		b, _ := json.Marshal(i)
		out = append(out, string(b))
	}
	sort.Strings(out)
	return out
}

// TestRecoverInterruptedRun: a post killed midway (run started, never finished) gets at the
// next start a summary.json marked interrupted with its jobs per status, problems.json from
// its problems.jsonl and files.json for sorting; the call left at -1 is closed, the run is
// finished in the store, and a second recovery finds nothing.
func TestRecoverInterruptedRun(t *testing.T) {
	ctx := context.Background()
	runs := t.TempDir()
	st := openStore(t, filepath.Join(runs, "store.db"))
	export := filepath.Join(t.TempDir(), "export")
	file := func(name string) string { return filepath.Join(export, name) }

	dir, run, err := NewRunFolder(runs, mustTime(t, "2026-11-21T18:14:20"))
	if err != nil {
		t.Fatal(err)
	}
	// p4 was created by an earlier post; this run only sends its update, which is refused
	// (phase 37c): its file is known by the update job alone and goes to Failed_update.
	p4, err := st.Enqueue(ctx, store.EntityProfile, "p4", store.StepCreate, file("p4.xml"), "old")
	if err != nil {
		t.Fatal(err)
	}
	if p4, err = st.Begin(ctx, p4); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Done(ctx, p4, "C4"); err != nil {
		t.Fatal(err)
	}
	st.SetResultJournal(filepath.Join(dir, store.ResultsFile), run)
	if err := st.StartRun(ctx, run, "post"); err != nil {
		t.Fatal(err)
	}
	u, err := st.Requeue(ctx, store.EntityProfile, "p4", store.StepUpdate, file("p4.xml"), "body")
	if err != nil {
		t.Fatal(err)
	}
	if u, err = st.Begin(ctx, u); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Fail(ctx, u, "HTTP 400"); err != nil {
		t.Fatal(err)
	}
	job := func(src string) store.Job {
		f := file(src + ".xml")
		if err := st.RecordFile(ctx, store.FileInfo{Filename: f, Hash: "h" + src, Type: "Profile"}); err != nil {
			t.Fatal(err)
		}
		j, err := st.Enqueue(ctx, store.EntityProfile, src, store.StepCreate, f, "h"+src)
		if err != nil {
			t.Fatal(err)
		}
		if j, err = st.Begin(ctx, j); err != nil {
			t.Fatal(err)
		}
		return j
	}
	if _, err := st.Done(ctx, job("p1"), "C1"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Fail(ctx, job("p2"), "HTTP 400"); err != nil {
		t.Fatal(err)
	}
	job("p3") // inflight when the process died
	if _, err := st.StartCall(ctx, store.Call{RunID: run, Method: "POST", Path: "/crm/v1/profiles"}); err != nil {
		t.Fatal(err)
	}
	trail := NewTrail(nil)
	trail.Open(dir)
	trail.Record("profile", "p2", file("p2.xml"), "failed", []Issue{{Entity: "profile", SrcID: "p2", File: file("p2.xml"), Problem: "HTTP 400", Severity: transform.SeverityError}})
	trail.Problems([]Issue{{Entity: "profile", SrcID: "p1", Problem: "a warning", Severity: transform.SeverityWarning}})
	trail.Close()
	st.SetResultJournal("", "") // the process is gone

	got, err := Recover(ctx, st, runs)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Run != run || got[0].Folder != export {
		t.Fatalf("recovered %+v, want run %s of folder %s", got, run, export)
	}
	var sum PostSummary
	readJSON(t, filepath.Join(dir, "summary.json"), &sum)
	if !sum.Interrupted || sum.Mode != "post" || sum.Run != run || sum.Out != dir {
		t.Errorf("summary %+v", sum)
	}
	if c := sum.Recovered[store.EntityProfile]; c != (RecoveredCounts{Done: 1, Failed: 1, Unfinished: 1}) {
		t.Errorf("profile counts %+v, want 1 done, 1 failed, 1 unfinished", c)
	}
	if sum.Problems.Errors != 1 || sum.Problems.Warnings != 1 {
		t.Errorf("problem counts %+v", sum.Problems)
	}
	var problems []Issue
	readJSON(t, filepath.Join(dir, "problems.json"), &problems)
	if len(problems) != 2 {
		t.Errorf("problems.json has %d problems, want 2", len(problems))
	}
	var files map[string]string
	readJSON(t, filepath.Join(dir, "files.json"), &files)
	want := map[string]string{file("p1.xml"): FileSuccess, file("p2.xml"): FileFailed, file("p3.xml"): FilePending, file("p4.xml"): FileFailedUpdate}
	if fmt.Sprint(files) != fmt.Sprint(want) {
		t.Errorf("files.json %v, want %v", files, want)
	}
	if calls, _ := st.CallCount(ctx, run); calls[store.CallPending] != 0 || calls[0] != 1 {
		t.Errorf("calls by answer %v: the call left at -1 must be 0 now", calls)
	}
	r, err := st.GetRun(ctx, run)
	if err != nil || r.Finished.IsZero() || !strings.Contains(r.Summary, `"interrupted":true`) {
		t.Errorf("run not finished as interrupted: %+v %v", r, err)
	}
	if again, err := Recover(ctx, st, runs); err != nil || len(again) != 0 {
		t.Errorf("second recovery: %+v %v", again, err)
	}
}

func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.ParseInLocation("2006-01-02T15:04:05", s, time.Local)
	if err != nil {
		t.Fatal(err)
	}
	return v
}
