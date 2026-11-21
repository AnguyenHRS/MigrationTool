package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"oxi2ohip/internal/orchestrator"
	"oxi2ohip/internal/store"
)

// TestRecoverRunsAtStart: a post killed with the app is summed up when the app starts or the
// hotel is selected: its run folder gets the interrupted summary and files.json, the export
// folder's last post points at it (Step 5's banner, not done), and the settings copy the
// killed post left next to the store is removed. A store held by another process (a CLI post
// running now) is left alone.
func TestRecoverRunsAtStart(t *testing.T) {
	ctx := context.Background()
	a, _, _ := testApp(t)
	a.hotel = &Hotel{HotelID: "HRSSG"}
	runs := filepath.Dir(a.abs(a.paths.Store))
	file := filepath.Join(a.abs("in"), "a.xml")

	st, err := store.Open(a.abs(a.paths.Store))
	if err != nil {
		t.Fatal(err)
	}
	dir, run, err := orchestrator.NewRunFolder(runs, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	st.SetResultJournal(filepath.Join(dir, store.ResultsFile), run)
	st.StartRun(ctx, run, "post")
	st.RecordFile(ctx, store.FileInfo{Filename: file, Hash: "ha", Type: "Profile"})
	j, _ := st.Enqueue(ctx, store.EntityProfile, "p1", store.StepCreate, file, "ha")
	j, _ = st.Begin(ctx, j)
	st.Done(ctx, j, "C1")
	st.Close() // the process died here: no summary.json
	left := filepath.Join(runs, "settings-ui-123.json")
	os.WriteFile(left, []byte("{}"), 0o644)

	// Another process holds the store: nothing is touched.
	other, err := store.Open(a.abs(a.paths.Store))
	if err != nil {
		t.Fatal(err)
	}
	a.recoverRuns()
	if _, err := os.Stat(filepath.Join(dir, "summary.json")); err == nil {
		t.Error("recovered a run while another process held the store")
	}
	other.Close()

	RecoverAtStart(a)
	if got := a.lastPost[a.abs("in")]; got != dir {
		t.Errorf("last post of the folder %q, want %q", got, dir)
	}
	if _, err := os.Stat(left); !os.IsNotExist(err) {
		t.Error("the settings copy of the killed post is still there")
	}
	s := a.PostState("in")
	if s.LastPost["interrupted"] != true || s.Done {
		t.Errorf("post state %+v: want the interrupted run, not done", s)
	}
	files, err := a.RunFiles(dir)
	if err != nil || files[file] != orchestrator.FileSuccess {
		t.Errorf("files.json %v %v, want %s Success", files, err, file)
	}
	if a.busy {
		t.Error("the app is left busy after the recovery")
	}
}
