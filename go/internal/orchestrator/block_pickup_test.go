package orchestrator

import (
	"strings"
	"testing"

	"oxi2ohip/internal/store"
)

// Phase 61d (decisions.md 2026-12-22, R-23): the V5 rooms are compared with the rooms in the block
// (Actual grid), not with the rooms left in it, so a picked-up night is not a changed one. The test
// block is DEF, past its start status INQ, with 3 SUAK a night on 2026-06-13 and 2026-06-14.

const setGrid = "set the grid in OPERA Cloud"

// pickedUp sets the rooms picked up in the block, night -> SUAK rooms.
func pickedUp(cloud *fakeCloud, id string, nights map[string]int) {
	cloud.blkUpd.pickup = map[string]map[string]map[string]int{id: {"SUAK": nights}}
}

// rooms14 changes the V5 rooms of the night 2026-06-14.
func rooms14(s, rooms string) string {
	return strings.Replace(s, night14, strings.Replace(night14, "<numberToBlock>3<", "<numberToBlock>"+rooms+"<", 1), 1)
}

// TestPostBlockPickedUpGridSame: only the name changed in V5; both nights hold reservations: the
// name is updated, no warning about the grid and no grid sent.
func TestPostBlockPickedUpGridSame(t *testing.T) {
	ctx, _, cloud, opt, id := blockUpdateRun(t)
	pickedUp(cloud, id, map[string]int{"2026-06-13": 1, "2026-06-14": 3})
	grids := len(cloud.gridBodies)
	res, err := Post(ctx, []string{blockEdit(t, renamed)}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 1 || len(cloud.blkUpd.puts) != 1 || len(cloud.gridBodies) != grids || hasProblem(res.Problems, setGrid) {
		t.Errorf("counts %+v puts %d grid bodies %v problems %+v", res.Blocks, len(cloud.blkUpd.puts), newBodies(cloud, grids), res.Problems)
	}
}

// TestPostBlockPickedUpGridChanged: V5 has one room more on a picked-up night: the warning names
// that night only, with the rooms in the block, and nothing is sent for the grid.
func TestPostBlockPickedUpGridChanged(t *testing.T) {
	ctx, _, cloud, opt, id := blockUpdateRun(t)
	pickedUp(cloud, id, map[string]int{"2026-06-13": 1, "2026-06-14": 1})
	grids := len(cloud.gridBodies)
	res, err := Post(ctx, []string{blockEdit(t, func(s string) string { return rooms14(renamed(s), "4") })}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 1 || len(cloud.gridBodies) != grids || !hasProblem(res.Problems, setGrid+" (2026-06-14 SUAK: 3, grid 4)") {
		t.Errorf("counts %+v grid bodies %v problems %+v", res.Blocks, newBodies(cloud, grids), res.Problems)
	}
}

// TestPostBlockBelowPickup: V5 has fewer rooms than are picked up. OPERA Cloud cannot go below the
// pickup, so a block that holds just the picked-up rooms gets no warning; one that holds more does.
func TestPostBlockBelowPickup(t *testing.T) {
	for _, c := range []struct {
		name   string
		rooms  int
		warned bool
	}{{"at the pickup", 2, false}, {"above the pickup", 3, true}} {
		t.Run(c.name, func(t *testing.T) {
			ctx, _, cloud, opt, id := blockUpdateRun(t)
			cloud.grids[id]["SUAK"]["2026-06-14"] = c.rooms
			pickedUp(cloud, id, map[string]int{"2026-06-14": 2})
			grids := len(cloud.gridBodies)
			res, err := Post(ctx, []string{blockEdit(t, func(s string) string { return rooms14(renamed(s), "1") })}, opt)
			if err != nil {
				t.Fatal(err)
			}
			if res.Blocks.Updated != 1 || len(cloud.gridBodies) != grids || hasProblem(res.Problems, setGrid) != c.warned {
				t.Errorf("counts %+v grid bodies %v problems %+v", res.Blocks, newBodies(cloud, grids), res.Problems)
			}
			if c.warned && !hasProblem(res.Problems, setGrid+" (2026-06-14 SUAK: 3, grid 1)") {
				t.Errorf("problems %+v", res.Problems)
			}
		})
	}
}

// TestPostBlockActualNightPickedUp: a night opened with ACTUAL alone (its Initial grid stays 0,
// phase 61c) is picked up; a later change of the name gives no warning.
func TestPostBlockActualNightPickedUp(t *testing.T) {
	ctx, _, cloud, opt, id := blockUpdateRun(t)
	cloud.blkUpd.refuseInitial = true
	if res, err := Post(ctx, []string{blockEdit(t, longer)}, opt); err != nil || res.Blocks.Updated != 1 || !cloud.blkUpd.initialZero["2026-06-15 SUAK"] {
		t.Fatalf("longer: %v %+v %v", err, res.Blocks, errorsOf(res.Problems))
	}
	pickedUp(cloud, id, map[string]int{"2026-06-15": 1})
	grids := len(cloud.gridBodies)
	res, err := Post(ctx, []string{blockEdit(t, func(s string) string { return renamed(longer(s)) })}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 1 || len(cloud.gridBodies) != grids || hasProblem(res.Problems, setGrid) {
		t.Errorf("counts %+v grid bodies %v problems %+v", res.Blocks, newBodies(cloud, grids), res.Problems)
	}
}

// TestMatchedBlockPickedUp: a definite block found by its code, with reservations picked up, holds
// the V5 rooms: the grid step sends nothing and is done, and so is the status step.
func TestMatchedBlockPickedUp(t *testing.T) {
	ctx, st, cloud, opt, id := matchedBlockRun(t)
	cloud.blkUpd.refuseInitial = true
	pickedUp(cloud, id, map[string]int{"2026-06-13": 1, "2026-06-14": 3})
	grids, statuses := len(cloud.gridBodies), len(cloud.statusBodies)
	res, err := Post(ctx, blockFiles(t, false), opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Matched != 1 || res.Blocks.Failed != 0 || len(cloud.gridBodies) != grids || len(cloud.statusBodies) != statuses {
		t.Fatalf("counts %+v grid bodies %v statuses %d %v", res.Blocks, newBodies(cloud, grids), len(cloud.statusBodies)-statuses, errorsOf(res.Problems))
	}
	for _, step := range []string{store.StepBlockGrid, store.StepBlockStatus} {
		if j, _, _ := st.Get(ctx, store.EntityBlock, "TST130626X", step); j.Status != store.Done {
			t.Errorf("%s job %+v", step, j)
		}
	}
}
