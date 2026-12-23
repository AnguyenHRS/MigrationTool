package orchestrator

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/store"
)

// withoutNight14 is the test block with V5's rooms of 2026-06-14 removed (its dates unchanged).
func withoutNight14(s string) string {
	start := strings.Index(s, `<InventoryBlock actionType="SYNC"><inventoryCode>SUAK</inventoryCode><numberToBlock>3</numberToBlock><mfInventoryDate>2026-06-14`)
	end := start + strings.Index(s[start:], "</InventoryBlock>") + len("</InventoryBlock>")
	return s[:start] + s[end:]
}

const removedRoomsWarning = "OPERA Cloud holds rooms that are not in the V5 export; left as they are (release them in OPERA Cloud): 2026-06-14 SUAK: 3"

// TestPostBlockRoomsRemoved (phase 62f, R-10): rooms V5 no longer has stay in the block and a
// warning names them, before and past the start status; a change that removes nothing is silent.
func TestPostBlockRoomsRemoved(t *testing.T) {
	for _, status := range []string{"", "INQ"} {
		ctx, _, cloud, opt, id := blockUpdateRun(t)
		if status != "" {
			cloud.blockStatus[id] = status
		}
		res, err := Post(ctx, []string{blockEdit(t, renamed)}, opt)
		if err != nil || hasProblem(res.Problems, "not in the V5 export") {
			t.Fatalf("status %q, nothing removed: %v %v", status, err, res.Problems)
		}
		res, err = Post(ctx, []string{blockEdit(t, func(s string) string { return withoutNight14(renamed(s)) })}, opt)
		if err != nil || res.Blocks.Updated != 1 || !hasProblem(res.Problems, removedRoomsWarning) || len(errorsOf(res.Problems)) > 0 {
			t.Errorf("status %q: %v %+v %v", status, err, res.Blocks, res.Problems)
		}
		if got := cloud.grids[id]["SUAK"]["2026-06-14"]; got != 3 {
			t.Errorf("status %q: rooms of the removed night %d, want 3", status, got)
		}
	}
}

// TestPostBlockFoundWithMoreRooms: a block found by its code that holds rooms the export does
// not have gets the same warning.
func TestPostBlockFoundWithMoreRooms(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	dir := t.TempDir()
	Post(ctx, blockFiles(t, false), postOptions(t, openStore(t, filepath.Join(dir, "a.db")), cloud))
	for _, update := range []bool{false, true} {
		st := openStore(t, filepath.Join(dir, map[bool]string{false: "b.db", true: "c.db"}[update]))
		opt := postOptions(t, st, cloud)
		opt.UpdateChanged = update
		res, err := Post(ctx, []string{blockEdit(t, withoutNight14)}, opt)
		if err != nil || !hasProblem(res.Problems, removedRoomsWarning) {
			t.Errorf("updates %v: %v %+v %v", update, err, res.Blocks, res.Problems)
		}
		if j, ok, _ := st.Get(ctx, store.EntityBlock, "TST130626X", store.StepCreate); !ok || j.Status != store.Done {
			t.Errorf("create job %+v", j)
		}
	}
}
