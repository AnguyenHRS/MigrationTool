package orchestrator

import (
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
)

// Phase 61c (decisions.md 2026-12-22, R-21): the new nights of a block past its start status get
// their rooms although OPERA Cloud refuses INITIAL there (BLK00062), and a later run repairs a
// night an earlier one left without rooms. The test block is DEF, its start status INQ.

// rate15 gives the night 2026-06-15 of longer another rate: 300 for one guest.
func rate15(s string) string {
	i := strings.LastIndex(s, "<mfRate1>253</mfRate1>")
	return s[:i] + strings.Replace(s[i:], "253", "300", 1)
}

// TestPostBlockLongerInitialRefused: INITIAL is refused, the same night is sent as ACTUAL with its
// rates; the update succeeds and a re-post sends nothing.
func TestPostBlockLongerInitialRefused(t *testing.T) {
	ctx, _, cloud, opt, id := blockUpdateRun(t)
	cloud.blkUpd.refuseInitial = true
	grids := len(cloud.gridBodies)
	v2 := blockEdit(t, func(s string) string { return rate15(longer(s)) })
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	sent := newBodies(cloud, grids)
	if res.Blocks.Updated != 1 || cloud.grids[id]["SUAK"]["2026-06-15"] != 3 || cloud.rates[id]["SUAK"]["2026-06-15"] != (ohip.BlockRate{300, 278}) {
		t.Fatalf("counts %+v grid %v rates %v %v", res.Blocks, cloud.grids[id], cloud.rates[id], errorsOf(res.Problems))
	}
	if len(sent) != 2 || !strings.Contains(sent[0], `"INITIAL"`) || strings.Contains(sent[1], `"INITIAL"`) || !strings.Contains(sent[1], `"RATES"`) ||
		strings.Join(cloud.blkUpd.actual, ",") != "2026-06-15 SUAK" {
		t.Errorf("grid bodies %v actual %v", sent, cloud.blkUpd.actual)
	}
	if hasProblem(res.Problems, "held no rooms") || hasProblem(res.Problems, "set the grid in OPERA Cloud") {
		t.Errorf("problems %+v", res.Problems)
	}
	if res, _ = Post(ctx, []string{v2}, opt); res.Blocks.Skipped != 1 || len(cloud.gridBodies) != grids+2 {
		t.Errorf("re-post %+v grids %d", res.Blocks, len(cloud.gridBodies)-grids)
	}
}

// TestPostBlockEmptyNightRepaired: the state R-21 left in UAT: the end is accepted, the rooms are
// refused (here for another reason: no ACTUAL is tried then), the rates step of the kept nights is
// done and the new night reads the rate plan's own rate. The next run opens the night with the V5
// rooms and rates and says so; the run after it sends nothing.
func TestPostBlockEmptyNightRepaired(t *testing.T) {
	ctx, st, cloud, opt, id := blockUpdateRun(t)
	grids := len(cloud.gridBodies)
	cloud.gridErr = func(n int) (error, bool) {
		if n > grids+1 { // the first call sends the changed rate of 2026-06-14
			return &ohip.HTTPError{Op: "putBlockAllocation", Status: 400, Detail: "grid refused"}, false
		}
		return nil, false
	}
	v2 := blockEdit(t, func(s string) string { return rate15(rate14(longer(s))) })
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Failed != 1 || cloud.blkUpd.end[id] != "2026-06-16" || len(cloud.gridBodies) != grids+2 || len(cloud.blkUpd.actual) != 0 {
		t.Fatalf("first post %+v end %s bodies %v %v", res.Blocks, cloud.blkUpd.end[id], newBodies(cloud, grids), errorsOf(res.Problems))
	}
	if j, _, _ := st.Get(ctx, store.EntityBlock, "TST130626X", store.StepBlockRates); j.Status != store.Done {
		t.Fatalf("rates job %+v", j)
	}
	cloud.gridErr = nil
	cloud.blkUpd.refuseInitial = true
	cloud.rates[id]["SUAK"]["2026-06-15"] = ohip.BlockRate{100, 100}
	if res, err = Post(ctx, []string{v2}, opt); err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 1 || cloud.grids[id]["SUAK"]["2026-06-15"] != 3 || cloud.rates[id]["SUAK"]["2026-06-15"] != (ohip.BlockRate{300, 278}) {
		t.Fatalf("second post %+v grid %v rates %v %v", res.Blocks, cloud.grids[id], cloud.rates[id], errorsOf(res.Problems))
	}
	if !hasProblem(res.Problems, "held no rooms on nights where V5 has rooms (2026-06-15)") || hasProblem(res.Problems, "set the grid in OPERA Cloud") {
		t.Errorf("problems %+v", res.Problems)
	}
	n := len(cloud.gridBodies)
	if res, _ = Post(ctx, []string{v2}, opt); res.Blocks.Skipped != 1 || len(cloud.gridBodies) != n {
		t.Errorf("third post %+v grids %d", res.Blocks, len(cloud.gridBodies)-n)
	}
}

// TestPostBlockEmptyNightHouseFull: the house has too few rooms for the new night: nothing is sent
// for it; once rooms are free the next run opens it.
func TestPostBlockEmptyNightHouseFull(t *testing.T) {
	ctx, _, cloud, opt, id := blockUpdateRun(t)
	cloud.blkUpd.refuseInitial = true
	cloud.free = map[string]int{"SUAK": 2}
	v2 := blockEdit(t, longer)
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 0 || cloud.blkUpd.end[id] != "2026-06-16" || len(cloud.blkUpd.actual) != 0 || !hasProblem(res.Problems, "the house lacks rooms") {
		t.Fatalf("first post %+v actual %v %v", res.Blocks, cloud.blkUpd.actual, errorsOf(res.Problems))
	}
	cloud.free = nil
	if res, _ = Post(ctx, []string{v2}, opt); res.Blocks.Updated != 1 || cloud.grids[id]["SUAK"]["2026-06-15"] != 3 {
		t.Errorf("second post %+v grid %v %v", res.Blocks, cloud.grids[id], errorsOf(res.Problems))
	}
}

// TestPostBlockEmptyNightAfterDone: the program before phase 61c recorded the update as done
// although the night had no rooms: the next run finds the empty night on the unchanged export,
// opens it and then sends nothing more.
func TestPostBlockEmptyNightAfterDone(t *testing.T) {
	ctx, _, cloud, opt, id := blockUpdateRun(t)
	v2 := blockEdit(t, longer)
	if res, err := Post(ctx, []string{v2}, opt); err != nil || res.Blocks.Updated != 1 {
		t.Fatalf("%v %+v %v", err, res.Blocks, errorsOf(res.Problems))
	}
	cloud.blkUpd.refuseInitial = true
	delete(cloud.grids[id]["SUAK"], "2026-06-15")
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 1 || cloud.grids[id]["SUAK"]["2026-06-15"] != 3 || !hasProblem(res.Problems, "no rooms on 2026-06-15, V5 has rooms there") {
		t.Fatalf("counts %+v grid %v problems %+v", res.Blocks, cloud.grids[id], res.Problems)
	}
	n := len(cloud.gridBodies)
	if res, _ = Post(ctx, []string{v2}, opt); res.Blocks.Skipped != 1 || len(cloud.gridBodies) != n {
		t.Errorf("re-post %+v grids %d", res.Blocks, len(cloud.gridBodies)-n)
	}
}

// TestPostBlockEmptyNightCancelled: a block the hotel cancelled in OPERA Cloud holds no rooms: a
// changed export does not give it rooms again.
func TestPostBlockEmptyNightCancelled(t *testing.T) {
	ctx, _, cloud, opt, id := blockUpdateRun(t)
	cloud.blkUpd.refuseInitial = true
	cloud.blockStatus[id] = "CAN"
	cloud.grids[id] = map[string]map[string]int{"SUAK": {}}
	n := len(cloud.gridBodies)
	if _, err := Post(ctx, []string{blockEdit(t, renamed)}, opt); err != nil {
		t.Fatal(err)
	}
	for _, b := range newBodies(cloud, n) {
		if strings.Contains(b, `"INITIAL"`) || strings.Contains(b, `"ACTUAL"`) {
			t.Errorf("rooms sent to a cancelled block: %s", b)
		}
	}
}

// TestPostBlockLoweredNightKept: a night with fewer rooms than V5, and a room type V5 adds on
// nights that hold rooms, stay a warning: nothing is sent.
func TestPostBlockLoweredNightKept(t *testing.T) {
	ctx, _, cloud, opt, id := blockUpdateRun(t)
	cloud.blkUpd.refuseInitial = true
	cloud.grids[id]["SUAK"]["2026-06-14"] = 1
	v2 := blockEdit(t, func(s string) string {
		return strings.Replace(renamed(s), night14, night14+strings.Replace(night14, "SUAK", "SUAT", 1), 1)
	})
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 1 || len(cloud.blkUpd.actual) != 0 || cloud.grids[id]["SUAK"]["2026-06-14"] != 1 || cloud.grids[id]["SUAT"]["2026-06-14"] != 0 ||
		!hasProblem(res.Problems, "set the grid in OPERA Cloud (2026-06-14 SUAK: 1, grid 3; 2026-06-14 SUAT: 0, grid 3") {
		t.Errorf("counts %+v actual %v grid %v problems %+v", res.Blocks, cloud.blkUpd.actual, cloud.grids[id], res.Problems)
	}
}

// TestPostBlockRatesSentAgain: the V5 rates of this version were sent, then changed by hand in
// OPERA Cloud. A re-send (resendUnchangedRecords) sends them again; it stopped with "done ->
// inflight: status transition not allowed" before.
func TestPostBlockRatesSentAgain(t *testing.T) {
	ctx, st, cloud, opt, id := blockUpdateRun(t)
	v2 := blockEdit(t, rate14)
	if res, err := Post(ctx, []string{v2}, opt); err != nil || res.Blocks.Updated != 1 {
		t.Fatalf("%v %+v", err, res.Blocks)
	}
	cloud.rates[id]["SUAK"]["2026-06-14"] = ohip.BlockRate{1, 1}
	opt.ResendUnchanged = true
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 1 || cloud.rates[id]["SUAK"]["2026-06-14"] != (ohip.BlockRate{300, 320}) {
		t.Errorf("counts %+v rates %v %v", res.Blocks, cloud.rates[id], errorsOf(res.Problems))
	}
	if j, _, _ := st.Get(ctx, store.EntityBlock, "TST130626X", store.StepBlockRates); j.Status != store.Done {
		t.Errorf("rates job %+v", j)
	}
}

// TestPostBlockShorterInitialRefused: the 0 rooms of the night the block loses are sent as ACTUAL
// when INITIAL is refused, then the new end.
func TestPostBlockShorterInitialRefused(t *testing.T) {
	ctx, _, cloud, opt, id := blockUpdateRun(t)
	cloud.blkUpd.refuseInitial = true
	grids := len(cloud.gridBodies)
	res, err := Post(ctx, []string{blockEdit(t, shorter)}, opt)
	if err != nil {
		t.Fatal(err)
	}
	sent := newBodies(cloud, grids)
	if res.Blocks.Updated != 1 || cloud.blkUpd.end[id] != "2026-06-14" || len(sent) != 2 ||
		!strings.Contains(sent[1], `"allocation":"ACTUAL"`) || !strings.Contains(sent[1], `"inventory":{"forceOverbook":false,"onePerson":0}`) {
		t.Errorf("counts %+v end %s bodies %v %v", res.Blocks, cloud.blkUpd.end[id], sent, res.Problems)
	}
}

// TestPostBlockLongerThenShorter: a night opened with ACTUAL alone holds 0 Initial rooms: its
// Actual rooms are set to 0 before the block gives the night up again.
func TestPostBlockLongerThenShorter(t *testing.T) {
	ctx, _, cloud, opt, id := blockUpdateRun(t)
	cloud.blkUpd.refuseInitial = true
	if res, err := Post(ctx, []string{blockEdit(t, longer)}, opt); err != nil || res.Blocks.Updated != 1 {
		t.Fatalf("longer: %v %+v %v", err, res.Blocks, errorsOf(res.Problems))
	}
	res, err := Post(ctx, []string{blockEdit(t, renamed)}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 1 || cloud.blkUpd.end[id] != "2026-06-15" || hasProblem(res.Problems, "refused") {
		t.Errorf("shorter: %+v end %s problems %+v", res.Blocks, cloud.blkUpd.end[id], res.Problems)
	}
}
