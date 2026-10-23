package orchestrator

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
)

// postWithoutBlock posts the reservation of blockFiles alone (its block file is held back), so
// it goes to the cloud without the block and its link waits.
func postWithoutBlock(t *testing.T, cloud *fakeCloud) (*store.Store, []string) {
	t.Helper()
	files := blockFiles(t, true)
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(context.Background(), files[1:], postOptions(t, st, cloud))
	if res.Reservations.Created != 1 || res.BlockLinks == nil || *res.BlockLinks != (BlockLinkCounts{Waiting: 1}) ||
		strings.Contains(cloud.resBodies[0], "reservationBlock") || !hasProblem(res.Problems, "linked once the block is posted") {
		t.Fatalf("without block: %+v links %+v; %v", res.Reservations, res.BlockLinks, res.Problems)
	}
	j, _, _ := st.Get(context.Background(), store.EntityReservation, "30081651", store.StepBlockLink)
	if j.Status != store.Waiting || j.WaitingOn != "block:TST130626X" || !strings.HasPrefix(j.FileHash, "TST130626X|") {
		t.Fatalf("link job %+v", j)
	}
	return st, files
}

// TestBlockLinkLater: the block comes in a later export without the reservation; the run
// posts the block, then links the waiting reservation with its full room stay. A re-run sends
// nothing.
func TestBlockLinkLater(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st, files := postWithoutBlock(t, cloud)
	res, _ := Post(ctx, files[:1], postOptions(t, st, cloud))
	blockCloud, _, _ := st.DstID(ctx, store.EntityBlock, "TST130626X")
	if *res.Blocks != (BlockCounts{Created: 1}) || *res.BlockLinks != (BlockLinkCounts{Created: 1}) || len(cloud.linkBodies) != 1 {
		t.Fatalf("block later: %+v links %+v, %d puts; %v", res.Blocks, res.BlockLinks, len(cloud.linkBodies), res.Problems)
	}
	if b := cloud.linkBodies[0]; !strings.Contains(b, `"reservationBlock":{"blockIdList":[{"id":"`+blockCloud+`","type":"Block"}]}`) ||
		!strings.Contains(b, `"bookingMedium"`) || !strings.Contains(b, `"hotelId":"AJM"`) {
		t.Errorf("link body %.600s", b)
	}
	again, _ := Post(ctx, files, postOptions(t, st, cloud))
	if again.BlockLinks != nil || len(cloud.linkBodies) != 1 {
		t.Errorf("re-run: links %+v, %d puts", again.BlockLinks, len(cloud.linkBodies))
	}
}

// TestBlockLinkRefused: OPERA refuses the link (no room left in the block): the job fails with
// its answer; the next run reads the reservation and sends the link again.
func TestBlockLinkRefused(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st, files := postWithoutBlock(t, cloud)
	cloud.linkErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "putReservation", Status: 400, Detail: "There are no more rooms available for room type SUAK"}, false
	}
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	if *res.BlockLinks != (BlockLinkCounts{Failed: 1}) || !hasProblem(res.Problems, "no more rooms available") {
		t.Fatalf("refused: %+v; %v", res.BlockLinks, res.Problems)
	}
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	if *res.BlockLinks != (BlockLinkCounts{Failed: 1}) || len(cloud.linkBodies) != 2 {
		t.Errorf("re-run: %+v, %d puts", res.BlockLinks, len(cloud.linkBodies))
	}
	cloud.linkErr = nil // rooms added to the block in OPERA Cloud
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	if *res.BlockLinks != (BlockLinkCounts{Created: 1}) || len(cloud.linkBodies) != 3 {
		t.Errorf("after fix: %+v, %d puts; %v", res.BlockLinks, len(cloud.linkBodies), res.Problems)
	}
}

// TestBlockLinkLostAndDropped: a lost answer is read on the next run and not sent again; a
// success that leaves the reservation outside the block fails the job.
func TestBlockLinkLostAndDropped(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st, files := postWithoutBlock(t, cloud)
	cloud.linkErr = func(int) (error, bool) { return errors.New("context deadline exceeded"), true }
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	if *res.BlockLinks != (BlockLinkCounts{Unfinished: 1}) {
		t.Fatalf("lost: %+v", res.BlockLinks)
	}
	cloud.linkErr = nil
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	if *res.BlockLinks != (BlockLinkCounts{Existing: 1}) || len(cloud.linkBodies) != 1 {
		t.Errorf("after lost answer: %+v, %d puts", res.BlockLinks, len(cloud.linkBodies))
	}

	dropped := newFakeCloud()
	st, files = postWithoutBlock(t, dropped)
	dropped.linkDrop = true
	res, _ = Post(ctx, files, postOptions(t, st, dropped))
	if *res.BlockLinks != (BlockLinkCounts{Failed: 1}) || !hasProblem(res.Problems, "block link accepted by OHIP but reservation") {
		t.Errorf("dropped: %+v; %v", res.BlockLinks, res.Problems)
	}
}
