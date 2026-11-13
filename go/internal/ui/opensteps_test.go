package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/xuri/excelize/v2"

	"oxi2ohip/internal/store"
)

// TestOpenStepsUI: the app lists the store's open steps with the folder of their file (a
// relative path read from the app's folder) and their next step; no store gives an empty list.
func TestOpenStepsUI(t *testing.T) {
	a, _, root := testApp(t)
	r, err := a.OpenSteps()
	if err != nil || r.Store || r.Open != 0 || r.Rows == nil {
		t.Fatalf("no store: %+v %v", r, err)
	}

	ctx := context.Background()
	os.MkdirAll(filepath.Join(root, "in", "Pending"), 0o755)
	os.WriteFile(filepath.Join(root, "in", "Pending", "r2.xml"), []byte("<x/>"), 0o644)
	st, err := store.Open(filepath.Join(root, a.paths.Store))
	if err != nil {
		t.Fatal(err)
	}
	created, _ := st.Enqueue(ctx, store.EntityReservation, "2", store.StepCreate, "in/r2.xml", "h")
	created, _ = st.Begin(ctx, created)
	st.Done(ctx, created, "9002")
	link, _ := st.Enqueue(ctx, store.EntityReservation, "2", store.StepBlockLink, "in/r2.xml", "GRP1|h")
	st.Wait(ctx, link, []string{"block:GRP1"})
	failed, _ := st.Enqueue(ctx, store.EntityReservation, "3", store.StepCreate, "in/r3.xml", "h")
	failed, _ = st.Begin(ctx, failed)
	st.Fail(ctx, failed, "postReservation: HTTP 400 (Invalid special requests; RSV01299)")
	st.Close()

	r, err = a.OpenSteps()
	if err != nil || !r.Store || r.Open != 2 || len(r.Rows) != 2 {
		t.Fatalf("open steps %+v %v", r, err)
	}
	if r.Counts["Block link"]["Waiting"] != 1 || r.Counts["Create"]["Failed"] != 1 {
		t.Errorf("counts %v", r.Counts)
	}
	l, c := r.Rows[0], r.Rows[1]
	if l.Kind != "Block link" || l.CloudID != "9002" || l.Folder != "Pending" || l.NextStep != "Post block GRP1 first" {
		t.Errorf("block link row %+v", l)
	}
	if c.Kind != "Create" || c.Folder != "(not found)" || c.NextStep != "Fix: postReservation: HTTP 400 (Invalid special requests; RSV01299); then post again" {
		t.Errorf("create row %+v", c)
	}
}

// TestSaveOpenSteps: the rows shown are written to an Excel workbook with the next step.
func TestSaveOpenSteps(t *testing.T) {
	a, _, _ := testApp(t)
	rows := []OpenStepRow{{Kind: "Block link", V5ID: "2", Status: "Waiting", Attempt: 1, NextStep: "Post block GRP1 first"}}
	if _, err := a.SaveOpenSteps("", rows); err == nil {
		t.Fatal("saved without a path")
	}
	path, err := a.SaveOpenSteps(filepath.Join(t.TempDir(), "open"), rows)
	if err != nil || filepath.Ext(path) != ".xlsx" {
		t.Fatalf("%s %v", path, err)
	}
	f, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got, err := f.GetRows("Open steps")
	if err != nil || len(got) != 2 {
		t.Fatalf("rows %v %v", got, err)
	}
	if got[0][0] != "Kind" || got[0][11] != "Next step" || got[1][0] != "Block link" || got[1][2] != "2" ||
		got[1][4] != "Waiting" || got[1][10] != "1" || got[1][11] != "Post block GRP1 first" {
		t.Errorf("sheet %v", got)
	}
}
