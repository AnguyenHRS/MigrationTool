package orchestrator

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
)

// Phase 59h (docs/update-consistency-review.md L2, decision Q5): a reservation found in OPERA
// Cloud by its PMSID, or a block found by its code, is compared with the export and updated when
// different (Update changed records on), its version recorded. A second job store over the same
// fake cloud stands for a new PC, a new store or the old tool's records.

func freshStore(t *testing.T) *store.Store {
	t.Helper()
	return openStore(t, filepath.Join(t.TempDir(), "store.db"))
}

// TestMatchedReservationUpdated: the cloud copy is older than the export: one putReservation, the
// version recorded, counted matched with a warning naming the difference; a re-run sends and reads
// nothing.
func TestMatchedReservationUpdated(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	files, id := changedReservation(t, freshStore(t), cloud)
	st := freshStore(t)
	res, _ := Post(ctx, files, updateOptions(t, st, cloud))
	if res.Reservations.Matched != 1 || res.Reservations.Created != 0 || len(cloud.linkBodies) != 1 || len(errorsOf(res.Problems)) > 0 {
		t.Fatalf("match: %+v, %d PUTs, %v", res.Reservations, len(cloud.linkBodies), errorsOf(res.Problems))
	}
	if !hasProblem(res.Problems, "found in OPERA Cloud ("+id+") differs from this export") || !strings.Contains(cloud.linkBodies[0], "600") {
		t.Errorf("no difference warning or old amount sent: %v\n%s", res.Problems, cloud.linkBodies[0])
	}
	c, _, _ := st.Get(ctx, store.EntityReservation, "29525401", store.StepCreate)
	u, _, _ := st.Get(ctx, store.EntityReservation, "29525401", store.StepUpdate)
	if c.Mark != store.MarkMatched || c.DstID != id || u.Status != store.Done || u.FileHash == "" || u.FileHash == c.FileHash {
		t.Errorf("create %+v update %+v", c, u)
	}
	reads := cloud.resReads
	again, _ := Post(ctx, files, updateOptions(t, st, cloud))
	if again.Reservations.Skipped != 1 || len(cloud.linkBodies) != 1 || cloud.resReads != reads {
		t.Errorf("re-run: %+v, %d PUTs, %d reads", again.Reservations, len(cloud.linkBodies), cloud.resReads-reads)
	}
}

// TestMatchedReservationSame: the cloud holds this export: one read, no PUT, the version recorded.
func TestMatchedReservationSame(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	files := copyReservations(t, "29525401")
	if res, _ := Post(ctx, files, postOptions(t, freshStore(t), cloud)); res.Reservations.Created != 1 {
		t.Fatalf("create: %+v %v", res.Reservations, errorsOf(res.Problems))
	}
	st := freshStore(t)
	reads := cloud.resReads
	res, _ := Post(ctx, files, updateOptions(t, st, cloud))
	if res.Reservations.Matched != 1 || len(cloud.linkBodies) != 0 || cloud.resReads != reads+1 || hasProblem(res.Problems, "differs from this export") {
		t.Fatalf("match: %+v, %d PUTs, %d reads, %v", res.Reservations, len(cloud.linkBodies), cloud.resReads-reads, res.Problems)
	}
	if u, _, _ := st.Get(ctx, store.EntityReservation, "29525401", store.StepUpdate); u.Status != store.Done {
		t.Errorf("version not recorded: %+v", u)
	}
}

// TestMatchedReservationSettingOff: Update changed records off keeps the match as before (nothing
// read, no version), marked matched; the dry run with the setting on then says the post compares
// it, and the post does.
func TestMatchedReservationSettingOff(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	files, _ := changedReservation(t, freshStore(t), cloud)
	st := freshStore(t)
	reads := cloud.resReads
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	if res.Reservations.Matched != 1 || len(cloud.linkBodies) != 0 || cloud.resReads != reads {
		t.Fatalf("off: %+v, %d PUTs, %d reads", res.Reservations, len(cloud.linkBodies), cloud.resReads-reads)
	}
	if _, ok, _ := st.Get(ctx, store.EntityReservation, "29525401", store.StepUpdate); ok {
		t.Errorf("version recorded with the setting off")
	}
	o := options(t, 2, st)
	o.UpdateChanged = true
	p, err := BuildPlan(ctx, files, o)
	if err != nil {
		t.Fatal(err)
	}
	if !hasProblem(p.Problems, "reservation found in OPERA Cloud by PMSID") {
		t.Errorf("dry run does not say the compare: %+v", p.Problems)
	}
	res, _ = Post(ctx, files, updateOptions(t, st, cloud))
	if res.Reservations.Updated != 1 || len(cloud.linkBodies) != 1 {
		t.Errorf("setting on: %+v, %d PUTs, %v", res.Reservations, len(cloud.linkBodies), errorsOf(res.Problems))
	}
}

// TestMatchedReservationInHouse: a matched reservation in house is not compared: warning, no PUT,
// no version; the next run reads it again.
func TestMatchedReservationInHouse(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	files, id := changedReservation(t, freshStore(t), cloud)
	s := cloud.stays[id]
	s.Status = "InHouse"
	cloud.stays[id] = s
	st := freshStore(t)
	res, _ := Post(ctx, files, updateOptions(t, st, cloud))
	if res.Reservations.Matched != 1 || len(cloud.linkBodies) != 0 || !hasProblem(res.Problems, "is not compared with this export (status in OPERA Cloud is InHouse") {
		t.Fatalf("in house: %+v, %d PUTs, %v", res.Reservations, len(cloud.linkBodies), res.Problems)
	}
	if _, ok, _ := st.Get(ctx, store.EntityReservation, "29525401", store.StepUpdate); ok {
		t.Errorf("version recorded for an in-house match")
	}
	reads := cloud.resReads
	if res, _ = Post(ctx, files, updateOptions(t, st, cloud)); res.Reservations.Skipped != 1 || cloud.resReads == reads || len(cloud.linkBodies) != 0 {
		t.Errorf("next run: %+v, %d reads, %d PUTs", res.Reservations, cloud.resReads-reads, len(cloud.linkBodies))
	}
}

// TestMatchedReservationRefused: a refused PUT is an update failure (counted UpdateFailed, file
// Pending as any refused update, phase 39b); the next run compares the unchanged export again and
// updates it.
func TestMatchedReservationRefused(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	files, _ := changedReservation(t, freshStore(t), cloud)
	cloud.linkErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "putReservation", Status: 400, Detail: "refused"}, false
	}
	st := freshStore(t)
	res, _ := Post(ctx, files, updateOptions(t, st, cloud))
	if res.Reservations.UpdateFailed != 1 || res.Files[files[0]] != FilePending {
		t.Fatalf("refused: %+v file %s %v", res.Reservations, res.Files[files[0]], res.Problems)
	}
	cloud.linkErr = nil
	res, _ = Post(ctx, files, updateOptions(t, st, cloud))
	if res.Reservations.Updated != 1 || len(cloud.linkBodies) != 2 {
		t.Errorf("retry: %+v, %d PUTs, %v", res.Reservations, len(cloud.linkBodies), errorsOf(res.Problems))
	}
}

// TestMatchedReservationCancelledInV5: a reservation cancelled in V5 (Cancel reservations on) found
// by its PMSID gets no compare or update: the cancel step cancels it.
func TestMatchedReservationCancelledInV5(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	if res, _ := Post(ctx, copyReservations(t, cancelledRID), cancelOptions(t, freshStore(t), cloud)); res.Reservations.Created != 1 {
		t.Fatalf("create %+v %v", res.Reservations, errorsOf(res.Problems))
	}
	opt := cancelOptions(t, freshStore(t), cloud)
	opt.UpdateChanged = true
	reads := cloud.resReads
	res, _ := Post(ctx, []string{cancelled(t, t.TempDir(), "c.xml", "03")}, opt)
	if res.Reservations.Matched != 1 || len(cloud.linkBodies) != 0 || cloud.resReads != reads || *res.Cancels != (CancelCounts{Cancelled: 1}) {
		t.Errorf("%+v %+v, %d PUTs, %d reads; %v", res.Reservations, res.Cancels, len(cloud.linkBodies), cloud.resReads-reads, errorsOf(res.Problems))
	}
}

// matchedBlockRun creates the test block through one store and returns a second, empty store with
// its options (updates on).
func matchedBlockRun(t *testing.T) (context.Context, *store.Store, *fakeCloud, PostOptions, string) {
	t.Helper()
	ctx, _, cloud, _, id := blockUpdateRun(t)
	st := freshStore(t)
	opt := postOptions(t, st, cloud)
	opt.UpdateChanged = true
	return ctx, st, cloud, opt, id
}

// TestMatchedBlockUpdated: a block found by its code whose header differs gets putBlock; its
// version is recorded and a re-run sends nothing.
func TestMatchedBlockUpdated(t *testing.T) {
	ctx, st, cloud, opt, id := matchedBlockRun(t)
	v2 := blockEdit(t, renamed)
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Matched != 1 || len(cloud.blkUpd.puts) != 1 || !strings.Contains(cloud.blkUpd.puts[0], `"blockName":"Test Group B"`) ||
		!hasProblem(res.Problems, "block found in OPERA Cloud ("+id+") differs from this export") {
		t.Fatalf("counts %+v puts %v %v", res.Blocks, cloud.blkUpd.puts, res.Problems)
	}
	if c, _, _ := st.Get(ctx, store.EntityBlock, "TST130626X", store.StepCreate); c.Mark != store.MarkMatched {
		t.Errorf("create %+v", c)
	}
	if u, _, _ := st.Get(ctx, store.EntityBlock, "TST130626X", store.StepUpdate); u.Status != store.Done {
		t.Errorf("version %+v", u)
	}
	if res, _ = Post(ctx, []string{v2}, opt); res.Blocks.Skipped != 1 || len(cloud.blkUpd.puts) != 1 {
		t.Errorf("re-run %+v puts %d", res.Blocks, len(cloud.blkUpd.puts))
	}
}

// TestMatchedBlockSame: the cloud block is as V5 has it: nothing sent, the version recorded.
func TestMatchedBlockSame(t *testing.T) {
	ctx, st, cloud, opt, _ := matchedBlockRun(t)
	grids, statuses := len(cloud.gridBodies), len(cloud.statusBodies)
	res, err := Post(ctx, blockFiles(t, false), opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Matched != 1 || len(cloud.blkUpd.puts)+len(cloud.blkUpd.shifts) != 0 || len(cloud.gridBodies) != grids || len(cloud.statusBodies) != statuses {
		t.Fatalf("counts %+v puts %d shifts %d grids %d statuses %d %v", res.Blocks, len(cloud.blkUpd.puts), len(cloud.blkUpd.shifts),
			len(cloud.gridBodies)-grids, len(cloud.statusBodies)-statuses, errorsOf(res.Problems))
	}
	if u, _, _ := st.Get(ctx, store.EntityBlock, "TST130626X", store.StepUpdate); u.Status != store.Done {
		t.Errorf("version %+v", u)
	}
}

// TestMatchedBlockShifted: the V5 start moved: putBlockShift before anything else.
func TestMatchedBlockShifted(t *testing.T) {
	ctx, _, cloud, opt, id := matchedBlockRun(t)
	v2 := blockEdit(t, func(s string) string {
		s = strings.Replace(s, "<startTime>2026-06-13</startTime>", "<startTime>2026-06-15</startTime>", 1)
		s = strings.Replace(s, "<mfInventoryDate>2026-06-14</mfInventoryDate>", "<mfInventoryDate>2026-06-16</mfInventoryDate>", 1)
		return strings.Replace(s, "<mfInventoryDate>2026-06-13</mfInventoryDate>", "<mfInventoryDate>2026-06-15</mfInventoryDate>", 1)
	})
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Matched != 1 || len(cloud.blkUpd.shifts) != 1 || cloud.blkUpd.start[id] != "2026-06-15" {
		t.Errorf("counts %+v shifts %v start %s %v", res.Blocks, cloud.blkUpd.shifts, cloud.blkUpd.start[id], errorsOf(res.Problems))
	}
}

// TestMatchedBlockSettingOff: with Update changed records off a match sends nothing, as before.
func TestMatchedBlockSettingOff(t *testing.T) {
	ctx, st, cloud, opt, _ := matchedBlockRun(t)
	opt.UpdateChanged = false
	v2 := blockEdit(t, renamed)
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Matched != 1 || len(cloud.blkUpd.puts) != 0 {
		t.Errorf("counts %+v puts %d", res.Blocks, len(cloud.blkUpd.puts))
	}
	if _, ok, _ := st.Get(ctx, store.EntityBlock, "TST130626X", store.StepUpdate); ok {
		t.Errorf("version recorded with the setting off")
	}
	// The setting on later: the dry run says the compare, the post does it.
	o := options(t, 2, st)
	o.UpdateChanged = true
	p, err := BuildPlan(ctx, []string{v2}, o)
	if err != nil {
		t.Fatal(err)
	}
	if !hasProblem(p.Problems, "block found in OPERA Cloud by its code") {
		t.Errorf("dry run does not say the compare: %+v", p.Problems)
	}
	opt.UpdateChanged = true
	if res, _ = Post(ctx, []string{v2}, opt); res.Blocks.Updated != 1 || len(cloud.blkUpd.puts) != 1 {
		t.Errorf("setting on: %+v puts %d %v", res.Blocks, len(cloud.blkUpd.puts), errorsOf(res.Problems))
	}
}

// TestPlanMatchWarning: the dry run says once that a planned create found in OPERA Cloud is
// compared and updated, only with Update changed records on.
func TestPlanMatchWarning(t *testing.T) {
	ctx := context.Background()
	files := copyReservations(t, "29525401")
	for _, on := range []bool{true, false} {
		o := options(t, 2, freshStore(t))
		o.UpdateChanged = on
		p, err := BuildPlan(ctx, files, o)
		if err != nil {
			t.Fatal(err)
		}
		if got := hasProblem(p.Problems, "the post first searches OPERA Cloud by PMSID / block code"); got != on {
			t.Errorf("setting %v: warning %v: %+v", on, got, p.Problems)
		}
	}
}
