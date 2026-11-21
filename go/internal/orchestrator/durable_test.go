package orchestrator

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/store"
)

// TestStoreWriteErrorStopsRun (phase 32c): when the store refuses the result of a create, no
// further record is sent; the run ends stopped with the reason, the job stays inflight, and the
// next run verifies it (found, not created again) and goes on.
func TestStoreWriteErrorStopsRun(t *testing.T) {
	ctx := context.Background()
	want := validProfiles(t)
	path := filepath.Join(t.TempDir(), "store.db")
	st := openStore(t, path)
	// Another connection makes the version insert fail, as a full or broken disk would.
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TRIGGER no_seed BEFORE INSERT ON jobs WHEN NEW.step = 'update'
		BEGIN SELECT RAISE(ABORT, 'disk I/O error'); END`); err != nil {
		t.Fatal(err)
	}
	cloud := newFakeCloud()
	opt := postOptions(t, st, cloud)
	opt.Workers = 1
	res, err := Post(ctx, profileFiles(t), opt)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Stopped || cloud.creates != 1 {
		t.Fatalf("stopped %v after %d creates: want stopped after the first", res.Stopped, cloud.creates)
	}
	var reason bool
	for _, p := range res.Problems {
		reason = reason || p.Entity == "store" && strings.Contains(p.Problem, "disk I/O error") && strings.Contains(p.Problem, "the run stopped")
	}
	if !reason {
		t.Errorf("no store problem in %+v", res.Problems)
	}
	counts, _ := st.Counts(ctx)
	if counts[store.EntityProfile][store.Inflight] != 1 {
		t.Errorf("profile jobs %v: want the refused one inflight", counts[store.EntityProfile])
	}

	if _, err := db.Exec(`DROP TRIGGER no_seed`); err != nil {
		t.Fatal(err)
	}
	res, err = Post(ctx, profileFiles(t), postOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if res.Stopped || cloud.creates != want {
		t.Errorf("re-run stopped %v, %d creates in all, want %d (none twice)", res.Stopped, cloud.creates, want)
	}
}

// TestCreateSeedsVersion: a profile created gets its version with its cloud ID (one
// transaction), so the next run of the same export sends no update.
func TestCreateSeedsVersion(t *testing.T) {
	ctx := context.Background()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	_, files := copySamples(t, "11219")
	cloud := newFakeCloud()
	if _, err := Post(ctx, files, postOptions(t, st, cloud)); err != nil {
		t.Fatal(err)
	}
	created, _, _ := st.Get(ctx, store.EntityProfile, "11219", store.StepCreate)
	v, ok, err := st.Get(ctx, store.EntityProfile, "11219", store.StepUpdate)
	if err != nil || !ok || v.Status != store.Done || v.DstID != created.DstID || v.FileHash == "" {
		t.Errorf("version %+v (%v, %v) for create %+v", v, ok, err, created)
	}
}
