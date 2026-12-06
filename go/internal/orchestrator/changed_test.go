package orchestrator

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/store"
)

// doneOlder records a create as done from an older version of the export (another hash).
func doneOlder(t *testing.T, st *store.Store, entity, id, file string) {
	t.Helper()
	ctx := context.Background()
	j, err := st.Enqueue(ctx, entity, id, store.StepCreate, file, "older-export")
	if err == nil {
		j, err = st.Begin(ctx, j)
	}
	if err == nil {
		_, err = st.Done(ctx, j, "900")
	}
	if err != nil {
		t.Fatal(err)
	}
}

// TestChangedFiles: phase 19, UpdateYN = No. A file holding a record already in OPERA Cloud
// whose export changed is set aside; an unchanged one, a new one, a profile inside a reservation
// file and a reservation cancelled in V5 (cancellationSync) are not.
func TestChangedFiles(t *testing.T) {
	ctx := context.Background()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	_, profiles := copySamples(t, "42467")
	res := copyReservations(t, "29525401")
	dir := t.TempDir()
	cancelledFile := cancelled(t, dir, "c.xml", "")

	if got, _ := ChangedFiles(ctx, nil, profiles, options(t, 1, nil).Reservation); len(got) != 0 {
		t.Errorf("nil store: %v", got)
	}
	doneOlder(t, st, store.EntityProfile, "42467", profiles[0])
	doneOlder(t, st, store.EntityReservation, cancelledRID, cancelledFile)
	ropt := options(t, 1, nil).Reservation
	ropt.CancellationSync = true
	got, _ := ChangedFiles(ctx, st, append(append(profiles, res...), cancelledFile), ropt)
	if len(got) != 1 || !strings.Contains(got[profiles[0]], "profile 42467 (cloud ID 900)") {
		t.Fatalf("changed %v", got)
	}

	// The reservation's guest profile is embedded in its file: it never sets the file aside.
	b := string(mustRead(t, res[0]))
	var guest string
	if i := strings.Index(b, "<mfResortProfileID>"); i >= 0 {
		guest = b[i+len("<mfResortProfileID>"):]
		guest = guest[:strings.Index(guest, "<")]
	}
	if guest == "" {
		t.Fatal("no embedded profile in the sample")
	}
	doneOlder(t, st, store.EntityProfile, guest, res[0])
	if got, _ := ChangedFiles(ctx, st, res, ropt); len(got) != 0 {
		t.Errorf("embedded profile set its file aside: %v", got)
	}
	// The same reservation done from an older export: set aside.
	doneOlder(t, st, store.EntityReservation, "29525401", res[0])
	if got, _ := ChangedFiles(ctx, st, res, ropt); len(got) != 1 || !strings.Contains(got[res[0]], "reservation 29525401") {
		t.Errorf("changed reservation: %v", got)
	}
}

// TestPlanSetsChangedAside: the dry run sets the same files aside as the post, with a warning
// and the count, and plans nothing for them.
func TestPlanSetsChangedAside(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "store.db")
	st := openStore(t, path)
	_, profiles := copySamples(t, "42467")
	doneOlder(t, st, store.EntityProfile, "42467", profiles[0])
	st.Close()
	ro, err := store.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	plan, err := BuildPlan(ctx, profiles, options(t, 1, ro))
	if err != nil {
		t.Fatal(err)
	}
	if plan.Changed != 1 || len(plan.Requests) != 0 || !hasProblem(plan.Problems, "moved to UPDATE") {
		t.Errorf("No: changed %d, %d requests, %v", plan.Changed, len(plan.Requests), plan.Problems)
	}
	opt := options(t, 1, ro)
	opt.UpdateChanged = true
	if plan, _ = BuildPlan(ctx, profiles, opt); plan.Changed != 0 || hasProblem(plan.Problems, "moved to UPDATE") {
		t.Errorf("Yes: changed %d, %v", plan.Changed, plan.Problems)
	}
}
