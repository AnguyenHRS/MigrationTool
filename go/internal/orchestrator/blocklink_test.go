package orchestrator

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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

// TestShareWithoutBlockLinkAfterJoin (phase 38a test B6, setting shareWithoutBlock): a share
// in a block that is in the cloud. The main leg is created in the block, the joining leg
// without it; its block link waits in the run that creates and joins it (block links run
// before the shares) and is sent by the next run, after the join. A third run sends nothing.
// Off, both legs carry the block and no link job is made.
func TestShareWithoutBlockLinkAfterJoin(t *testing.T) {
	ctx := context.Background()
	legs := shareFiles(t, "30081651", "30081652")
	block := filepath.Join(filepath.Dir(legs[0]), "a.allotment.TST130626X.xml")
	if err := os.WriteFile(block, []byte(testBlock), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, f := range legs {
		b := strings.Replace(string(mustRead(t, f)), "</RoomStay>", "<inventoryBlockCode>TST130626X</inventoryBlockCode></RoomStay>", 1)
		if err := os.WriteFile(f, []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files := append([]string{block}, legs...)
	opts := func(st *store.Store, cloud Cloud, on bool) PostOptions {
		o := shareOptions(t, st, cloud)
		o.Reservation.ShareWithoutBlock = on
		return o
	}

	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, err := Post(ctx, files, opts(st, cloud, true))
	if err != nil {
		t.Fatal(err)
	}
	if res.Reservations.Created != 2 || *res.Shares != (ShareCounts{Created: 1}) || res.BlockLinks == nil ||
		*res.BlockLinks != (BlockLinkCounts{Waiting: 1}) || len(cloud.linkBodies) != 0 ||
		!hasProblem(res.Problems, "waits until its share is joined") || !hasProblem(res.Problems, "joining share leg posted without block TST130626X") {
		t.Fatalf("run 1: %+v shares %+v links %+v, %d puts; %v", res.Reservations, res.Shares, res.BlockLinks, len(cloud.linkBodies), res.Problems)
	}
	for _, b := range cloud.resBodies {
		inBlock := strings.Contains(b, "reservationBlock")
		if joining := strings.Contains(b, `"id":"30081652"`); joining == inBlock {
			t.Errorf("joining leg %v, block in body %v", joining, inBlock)
		}
	}
	res, _ = Post(ctx, files, opts(st, cloud, true))
	if res.BlockLinks == nil || *res.BlockLinks != (BlockLinkCounts{Created: 1}) || len(cloud.linkBodies) != 1 || cloud.sharePosts != 1 {
		t.Fatalf("run 2: links %+v, %d puts, %d combines; %v", res.BlockLinks, len(cloud.linkBodies), cloud.sharePosts, res.Problems)
	}
	if res, _ = Post(ctx, files, opts(st, cloud, true)); res.BlockLinks != nil || len(cloud.linkBodies) != 1 {
		t.Errorf("run 3: links %+v, %d puts", res.BlockLinks, len(cloud.linkBodies))
	}

	off := newFakeCloud()
	st = openStore(t, filepath.Join(t.TempDir(), "store.db"))
	if res, _ = Post(ctx, files, opts(st, off, false)); res.BlockLinks != nil || res.Reservations.Created != 2 {
		t.Fatalf("off: links %+v %+v; %v", res.BlockLinks, res.Reservations, res.Problems)
	}
	for _, b := range off.resBodies {
		if !strings.Contains(b, "reservationBlock") {
			t.Error("off: a leg was posted without its block")
		}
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
	// The reservation is in the cloud, its link was refused: Failed (decisions.md 2026-11-24); the block file Success.
	if res.Files[files[1]] != FileFailed || res.Files[files[0]] != FileSuccess {
		t.Errorf("files %v", res.Files)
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

// TestBlockLinkLostAndDropped: a lost answer is read back in the same run and not sent again;
// one that stays lost through the delays is read on the next run; a success that leaves the
// reservation outside the block fails the job.
func TestBlockLinkLostAndDropped(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st, files := postWithoutBlock(t, cloud)
	cloud.linkErr = func(int) (error, bool) { return errors.New("context deadline exceeded"), true }
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	if *res.BlockLinks != (BlockLinkCounts{Created: 1}) || len(cloud.linkBodies) != 1 {
		t.Fatalf("lost: %+v, %d puts", res.BlockLinks, len(cloud.linkBodies))
	}

	never := newFakeCloud()
	st, files = postWithoutBlock(t, never)
	never.linkErr = func(int) (error, bool) { return errors.New("context deadline exceeded"), false } // not stored
	res, _ = Post(ctx, files, postOptions(t, st, never))
	if *res.BlockLinks != (BlockLinkCounts{Unfinished: 1}) || len(never.linkBodies) != 3 { // 1 + 2 delays
		t.Fatalf("no answer: %+v, %d puts", res.BlockLinks, len(never.linkBodies))
	}
	never.linkErr = nil
	res, _ = Post(ctx, files, postOptions(t, st, never))
	if *res.BlockLinks != (BlockLinkCounts{Created: 1}) || len(never.linkBodies) != 4 {
		t.Errorf("next run: %+v, %d puts", res.BlockLinks, len(never.linkBodies))
	}

	dropped := newFakeCloud()
	st, files = postWithoutBlock(t, dropped)
	dropped.linkDrop = true
	res, _ = Post(ctx, files, postOptions(t, st, dropped))
	if *res.BlockLinks != (BlockLinkCounts{Failed: 1}) || !hasProblem(res.Problems, "block link accepted by OHIP but reservation") {
		t.Errorf("dropped: %+v; %v", res.BlockLinks, res.Problems)
	}
}

// TestBlockLinkLocked: OPERA answers "Record is locked" (GEN09996) while another link changes
// the block; the link waits and is sent again in the same run instead of failing.
func TestBlockLinkLocked(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st, files := postWithoutBlock(t, cloud)
	cloud.linkErr = func(n int) (error, bool) {
		if n == 1 {
			return &ohip.HTTPError{Op: "putReservation", Status: 400, Detail: "Record is locked; GEN09996"}, false
		}
		return nil, false
	}
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	if *res.BlockLinks != (BlockLinkCounts{Created: 1}) || len(cloud.linkBodies) != 2 || len(errorsOf(res.Problems)) != 0 {
		t.Errorf("locked once: %+v, %d puts; %v", res.BlockLinks, len(cloud.linkBodies), res.Problems)
	}
}

// overlapCloud records how many putReservation calls run at the same time.
type overlapCloud struct {
	*fakeCloud
	inFlight, most atomic.Int32
}

func (c *overlapCloud) UpdateReservation(ctx context.Context, id string, body []byte) error {
	n := c.inFlight.Add(1)
	defer c.inFlight.Add(-1)
	for m := c.most.Load(); n > m && !c.most.CompareAndSwap(m, n); m = c.most.Load() {
	}
	time.Sleep(20 * time.Millisecond) // long enough for parallel workers to overlap
	return c.fakeCloud.UpdateReservation(ctx, id, body)
}

// TestBlockLinkSameBlockSequential: 4 reservations wait for one block; with 4 workers their
// links are still sent one after another, as OPERA locks the block while one is linked.
func TestBlockLinkSameBlockSequential(t *testing.T) {
	ctx := context.Background()
	cloud := &overlapCloud{fakeCloud: newFakeCloud()}
	files := blockFiles(t, true)
	src := string(mustRead(t, files[1]))
	dir := filepath.Dir(files[1])
	var resFiles []string
	for _, id := range []string{"30081651", "30081652", "30081653", "30081654"} {
		f := filepath.Join(dir, "b.reservation."+id+".xml")
		if err := os.WriteFile(f, []byte(strings.ReplaceAll(src, "30081651", id)), 0o644); err != nil {
			t.Fatal(err)
		}
		resFiles = append(resFiles, f)
	}
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(ctx, resFiles, postOptions(t, st, cloud))
	if res.Reservations.Created != 4 || *res.BlockLinks != (BlockLinkCounts{Waiting: 4}) {
		t.Fatalf("without block: %+v links %+v; %v", res.Reservations, res.BlockLinks, errorsOf(res.Problems))
	}
	res, _ = Post(ctx, files[:1], postOptions(t, st, cloud))
	if *res.BlockLinks != (BlockLinkCounts{Created: 4}) || len(cloud.linkBodies) != 4 {
		t.Fatalf("block posted: %+v, %d puts; %v", res.BlockLinks, len(cloud.linkBodies), errorsOf(res.Problems))
	}
	if m := cloud.most.Load(); m != 1 {
		t.Errorf("%d links of the same block sent at once, want 1", m)
	}
}

func TestIsLocked(t *testing.T) {
	for _, c := range []struct {
		err  error
		want bool
	}{
		{&ohip.HTTPError{Op: "putReservation", Status: 400, Detail: "Record is locked; GEN09996"}, true},
		{&ohip.HTTPError{Op: "postReservation", Status: 400, Detail: "OPERAWS-GEN00041 being changed by another user"}, true},
		{&ohip.HTTPError{Op: "putReservation", Status: 400, Detail: "There are no more rooms available"}, false},
		{nil, false},
	} {
		if got := isLocked(c.err); got != c.want {
			t.Errorf("isLocked(%v) = %v", c.err, got)
		}
	}
}
