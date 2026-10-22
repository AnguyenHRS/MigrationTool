package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/store"
)

// TestReport: the latest post run's jobs are counted and classed, report.csv lands in its run
// folder, --all covers every job, and the store is not changed.
func TestReport(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "store.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	old, _ := st.Enqueue(ctx, store.EntityProfile, "1", store.StepCreate, "a.xml", "h")
	old, _ = st.Begin(ctx, old)
	st.Done(ctx, old, "7001") // before the run
	if err := st.StartRun(ctx, "20261022-120000", "post"); err != nil {
		t.Fatal(err)
	}
	j, _ := st.Enqueue(ctx, store.EntityReservation, "2", store.StepCreate, "b.xml", "h")
	j, _ = st.Begin(ctx, j)
	st.Fail(ctx, j, "postReservation: HTTP 400 (Invalid special requests; RSV01299)")
	st.FinishRun(ctx, "20261022-120000", `{"run":"20261022-120000"}`)
	st.Close()

	var out, errOut bytes.Buffer
	if code := run(ctx, []string{"--store", path, "report"}, &out, &errOut); code != exitOK {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	var s reportSummary
	if err := json.Unmarshal(out.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	var inner struct{ Run string }
	json.Unmarshal(s.Summary, &inner)
	if s.Run != "20261022-120000" || s.Jobs != 1 || s.Counts["reservation"]["create"]["failed"] != 1 ||
		len(s.ErrorClasses) != 1 || s.ErrorClasses[0].Class != "postReservation HTTP 400 RSV01299" || inner.Run != "20261022-120000" {
		t.Errorf("summary %s", out.String())
	}
	csv, err := os.ReadFile(filepath.Join(dir, "20261022-120000", "report.csv"))
	if err != nil || !strings.Contains(string(csv), "reservation,2,create,failed") || strings.Contains(string(csv), "profile,1") {
		t.Errorf("report.csv %s %v", csv, err)
	}

	out.Reset()
	if code := run(ctx, []string{"--store", path, "report", "--all"}, &out, &errOut); code != exitOK {
		t.Fatalf("--all exit %d: %s", code, errOut.String())
	}
	json.Unmarshal(out.Bytes(), &s)
	if s.Run != "all" || s.Jobs != 2 {
		t.Errorf("--all: %s", out.String())
	}

	out.Reset()
	errOut.Reset()
	if code := run(ctx, []string{"--store", path, "report", "--run", "nope"}, &out, &errOut); code != exitProblems || !strings.Contains(errOut.String(), "no run nope") {
		t.Errorf("unknown run: exit %d %s", code, errOut.String())
	}
	if code := run(ctx, []string{"--store", filepath.Join(dir, "none.db"), "report"}, &out, &errOut); code != exitProblems {
		t.Errorf("no store: exit %d", code)
	}
	if _, err := os.Stat(filepath.Join(dir, "none.db")); !os.IsNotExist(err) {
		t.Error("report created a store")
	}
}
