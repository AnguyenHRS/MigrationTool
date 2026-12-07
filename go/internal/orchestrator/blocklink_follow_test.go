package orchestrator

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Phase 59c (docs/update-consistency-review.md U3): the block link job of a reservation in
// OPERA Cloud follows its newest export when the reservation is updated.

const (
	blockA = "TST130626X" // the block of blockFiles
	blockB = "TST130626Y" // the block V5 moves the reservation to
)

// writeBlockB writes a second block, a copy of the test block under another code.
func writeBlockB(t *testing.T, dir string) string {
	t.Helper()
	f := filepath.Join(dir, "a.allotment."+blockB+".xml")
	if err := os.WriteFile(f, []byte(strings.ReplaceAll(testBlock, blockA, blockB)), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

// moveRes rewrites the reservation file in block to (no block when to is ""): a newer export.
func moveRes(t *testing.T, f, to string) {
	t.Helper()
	el := ""
	if to != "" {
		el = "<inventoryBlockCode>" + to + "</inventoryBlockCode>"
	}
	b := string(mustRead(t, f))
	nb := strings.Replace(b, "<inventoryBlockCode>"+blockA+"</inventoryBlockCode>", el, 1)
	if nb == b {
		t.Fatalf("no block %s in %s", blockA, f)
	}
	if err := os.WriteFile(f, []byte(nb), 0o644); err != nil {
		t.Fatal(err)
	}
}

// planFollow is the dry run of files against the store, with updates on.
func planFollow(t *testing.T, st *store.Store, files []string) *Plan {
	t.Helper()
	o := options(t, 4, st)
	o.UpdateChanged = true
	// As postOptions: no token file, so the planned body is the body the post builds and the
	// dry run finds a version already in OPERA Cloud as the post does.
	o.Reservation.HasToken = func(string, string) bool { return false }
	p, err := BuildPlan(context.Background(), files, o)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func hasPlanProblem(p *Plan, s string) bool {
	for _, pr := range p.Problems {
		if strings.Contains(pr.Problem, s) {
			return true
		}
	}
	return false
}

// putHasBlock tells whether the last putReservation carries the block's cloud ID.
func putHasBlock(cloud *fakeCloud, blockCloud string) bool {
	last := cloud.linkBodies[len(cloud.linkBodies)-1]
	return strings.Contains(last, `"reservationBlock"`) && strings.Contains(last, `"id":"`+blockCloud+`"`)
}

// TestFollowExportToBlockNotReady: the reservation is in block A in OPERA Cloud; the newer
// export moves it to block B, which is not in OPERA Cloud. The dry run and the post say the same:
// updated without a block, the link job set to B and waiting on it. The post of B links it.
func TestFollowExportToBlockNotReady(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	files := blockFiles(t, true)
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	opt := postOptions(t, st, cloud)
	if res, _ := Post(ctx, files, opt); res.Reservations.Created != 1 || res.BlockLinks != nil {
		t.Fatalf("create: %+v links %+v; %v", res.Reservations, res.BlockLinks, errorsOf(res.Problems))
	}
	resID, _, _ := st.DstID(ctx, store.EntityReservation, "30081651")
	idA, _, _ := st.DstID(ctx, store.EntityBlock, blockA)
	if !transform.RoomStayInBlock(cloud.roomStays[resID], idA) {
		t.Fatalf("not in block A: %s", cloud.roomStays[resID])
	}
	moveRes(t, files[1], blockB)

	p := planFollow(t, st, files[1:])
	if p.Reservations.Updates != 1 || p.Operations.BlockLinks.Later != 1 || !hasPlanProblem(p, "updated without block "+blockB) ||
		hasPlanProblem(p, "is not in the cloud nor in this export") {
		t.Errorf("dry run: %+v links %+v; %v", p.Reservations, p.Operations.BlockLinks, p.Problems)
	}

	opt.UpdateChanged = true
	res, _ := Post(ctx, files[1:], opt)
	if res.Reservations.Updated != 1 || res.BlockLinks == nil || *res.BlockLinks != (BlockLinkCounts{Waiting: 1}) ||
		!hasProblem(res.Problems, "updated without block "+blockB) {
		t.Fatalf("update: %+v links %+v; %v", res.Reservations, res.BlockLinks, res.Problems)
	}
	if strings.Contains(cloud.linkBodies[len(cloud.linkBodies)-1], `"reservationBlock"`) || transform.RoomStayInBlock(cloud.roomStays[resID], idA) {
		t.Errorf("update sent with a block: %.400s", cloud.linkBodies[len(cloud.linkBodies)-1])
	}
	if j := linkJob(t, st, "30081651"); j.Status != store.Waiting || j.WaitingOn != "block:"+blockB || !strings.HasPrefix(j.FileHash, blockB+"|") {
		t.Fatalf("link job %+v", j)
	}

	bFile := writeBlockB(t, filepath.Dir(files[0]))
	res, _ = Post(ctx, []string{bFile}, opt)
	idB, _, _ := st.DstID(ctx, store.EntityBlock, blockB)
	if res.BlockLinks == nil || *res.BlockLinks != (BlockLinkCounts{Created: 1}) || !transform.RoomStayInBlock(cloud.roomStays[resID], idB) {
		t.Fatalf("block B: links %+v; %s; %v", res.BlockLinks, cloud.roomStays[resID], res.Problems)
	}
	if j := linkJob(t, st, "30081651"); j.Status != store.Done || j.NotNeeded() {
		t.Errorf("link job after B: %+v", j)
	}
}

// TestFollowExportToReadyBlock: the reservation was posted without block A (A not ready, its
// link waits); the newer export moves it to block B, in OPERA Cloud: the update carries B and the
// link to A is closed as not needed, so the later post of A links nothing.
func TestFollowExportToReadyBlock(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st, files := postWithoutBlock(t, cloud)
	opt := postOptions(t, st, cloud)
	bFile := writeBlockB(t, filepath.Dir(files[0]))
	if res, _ := Post(ctx, []string{bFile}, opt); res.Blocks.Created != 1 {
		t.Fatalf("block B: %+v; %v", res.Blocks, errorsOf(res.Problems))
	}
	moveRes(t, files[1], blockB)
	closed := "block link to " + blockA + " closed, not needed: V5 now has block " + blockB

	p := planFollow(t, st, files[1:])
	if p.Reservations.Updates != 1 || p.Operations.BlockLinks.Later != 0 || !hasPlanProblem(p, closed) {
		t.Errorf("dry run: %+v links %+v; %v", p.Reservations, p.Operations.BlockLinks, p.Problems)
	}

	opt.UpdateChanged = true
	res, _ := Post(ctx, files[1:], opt)
	idB, _, _ := st.DstID(ctx, store.EntityBlock, blockB)
	resID, _, _ := st.DstID(ctx, store.EntityReservation, "30081651")
	if res.Reservations.Updated != 1 || res.BlockLinks != nil || !hasProblem(res.Problems, closed) || hasProblem(res.Problems, "updated without its block") {
		t.Fatalf("update: %+v links %+v; %v", res.Reservations, res.BlockLinks, res.Problems)
	}
	if !putHasBlock(cloud, idB) || !transform.RoomStayInBlock(cloud.roomStays[resID], idB) {
		t.Errorf("update without block B: %.400s", cloud.linkBodies[len(cloud.linkBodies)-1])
	}
	if j := linkJob(t, st, "30081651"); !j.NotNeeded() || j.DstID != resID {
		t.Fatalf("link job %+v", j)
	}

	puts := len(cloud.linkBodies)
	res, _ = Post(ctx, files[:1], opt)
	if res.Blocks.Created != 1 || res.BlockLinks != nil || len(cloud.linkBodies) != puts || !transform.RoomStayInBlock(cloud.roomStays[resID], idB) {
		t.Errorf("block A later: %+v links %+v, %d puts; %v", res.Blocks, res.BlockLinks, len(cloud.linkBodies)-puts, res.Problems)
	}
}

// TestFollowExportNoBlock: the reservation was posted without block A (A not ready, its link
// waits); the newer export has no block any more. Its body is the one already in OPERA Cloud, so
// no update is sent, yet the link to A is closed (warning) and the later post of A links nothing.
func TestFollowExportNoBlock(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st, files := postWithoutBlock(t, cloud)
	moveRes(t, files[1], "")
	closed := "block link to " + blockA + " closed, not needed: V5 has no block any more"

	p := planFollow(t, st, files[1:])
	if p.Reservations.Updates != 0 || p.Operations.BlockLinks.Later != 0 || !hasPlanProblem(p, closed) {
		t.Errorf("dry run: %+v links %+v; %v", p.Reservations, p.Operations.BlockLinks, p.Problems)
	}

	opt := postOptions(t, st, cloud)
	opt.UpdateChanged = true
	res, _ := Post(ctx, files[1:], opt)
	if res.Reservations.Skipped != 1 || res.BlockLinks != nil || len(cloud.linkBodies) != 0 || !hasProblem(res.Problems, closed) {
		t.Fatalf("update: %+v links %+v, %d puts; %v", res.Reservations, res.BlockLinks, len(cloud.linkBodies), res.Problems)
	}
	if j := linkJob(t, st, "30081651"); !j.NotNeeded() {
		t.Fatalf("link job %+v", j)
	}
	if res, _ = Post(ctx, files[:1], opt); res.Blocks.Created != 1 || res.BlockLinks != nil || len(cloud.linkBodies) != 0 {
		t.Errorf("block A later: %+v links %+v, %d puts", res.Blocks, res.BlockLinks, len(cloud.linkBodies))
	}
}

// TestFollowExportSameBodyToBlockNotReady (U3 example 2): the reservation was posted without
// block A (its link waits on A); the newer export moves it to block B, not ready either. The body
// is the one in OPERA Cloud (no block), so nothing is sent, but the link job moves to B: the post
// of A links nothing, the post of B links it to B.
func TestFollowExportSameBodyToBlockNotReady(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st, files := postWithoutBlock(t, cloud)
	moveRes(t, files[1], blockB)
	moved := "updated without block " + blockB

	p := planFollow(t, st, files[1:])
	if p.Reservations.Updates != 0 || p.Operations.BlockLinks.Later != 1 || !hasPlanProblem(p, moved) || !hasPlanProblem(p, "the block link to "+blockA+" is replaced") {
		t.Errorf("dry run: %+v links %+v; %v", p.Reservations, p.Operations.BlockLinks, p.Problems)
	}

	opt := postOptions(t, st, cloud)
	opt.UpdateChanged = true
	res, _ := Post(ctx, files[1:], opt)
	if res.Reservations.Skipped != 1 || len(cloud.linkBodies) != 0 || !hasProblem(res.Problems, moved) {
		t.Fatalf("export: %+v links %+v, %d puts; %v", res.Reservations, res.BlockLinks, len(cloud.linkBodies), res.Problems)
	}
	if j := linkJob(t, st, "30081651"); j.Status != store.Waiting || j.WaitingOn != "block:"+blockB || !strings.HasPrefix(j.FileHash, blockB+"|") {
		t.Fatalf("link job %+v", j)
	}
	if res, _ = Post(ctx, files[:1], opt); res.Blocks.Created != 1 || len(cloud.linkBodies) != 0 {
		t.Fatalf("block A: %+v links %+v, %d puts; %v", res.Blocks, res.BlockLinks, len(cloud.linkBodies), res.Problems)
	}
	resID, _, _ := st.DstID(ctx, store.EntityReservation, "30081651")
	res, _ = Post(ctx, []string{writeBlockB(t, filepath.Dir(files[0]))}, opt)
	idB, _, _ := st.DstID(ctx, store.EntityBlock, blockB)
	if res.BlockLinks == nil || *res.BlockLinks != (BlockLinkCounts{Created: 1}) || !transform.RoomStayInBlock(cloud.roomStays[resID], idB) {
		t.Errorf("block B: links %+v; %s; %v", res.BlockLinks, cloud.roomStays[resID], res.Problems)
	}
}

// TestFailedLinkFollowsExport: a refused link is tried again on a changed export with the block
// of that export, not the one the job was made from; an export without a block closes it. (With
// updates off the file goes to UPDATE before it is read, so the job is not touched.)
func TestFailedLinkFollowsExport(t *testing.T) {
	failedLink := func(t *testing.T) (*store.Store, *fakeCloud, []string) {
		t.Helper()
		cloud := newFakeCloud()
		st, files := postWithoutBlock(t, cloud)
		cloud.linkErr = func(int) (error, bool) {
			return &ohip.HTTPError{Op: "putReservation", Status: 400, Detail: "There are no more rooms available for room type SUAK"}, false
		}
		if res, _ := Post(context.Background(), files[:1], postOptions(t, st, cloud)); *res.BlockLinks != (BlockLinkCounts{Failed: 1}) {
			t.Fatalf("refused: %+v; %v", res.BlockLinks, res.Problems)
		}
		cloud.linkErr = nil
		return st, cloud, files
	}

	t.Run("another block", func(t *testing.T) {
		st, cloud, files := failedLink(t)
		moveRes(t, files[1], blockB)
		puts := len(cloud.linkBodies)
		opt := postOptions(t, st, cloud)
		opt.UpdateChanged = true
		res, _ := Post(context.Background(), files[1:], opt)
		if res.BlockLinks == nil || *res.BlockLinks != (BlockLinkCounts{Waiting: 1}) || len(cloud.linkBodies) != puts {
			t.Fatalf("%+v links %+v, %d puts; %v", res.Reservations, res.BlockLinks, len(cloud.linkBodies)-puts, res.Problems)
		}
		if j := linkJob(t, st, "30081651"); j.Status != store.Waiting || j.WaitingOn != "block:"+blockB || !strings.HasPrefix(j.FileHash, blockB+"|") {
			t.Errorf("link job %+v", j)
		}
	})
	t.Run("no block", func(t *testing.T) {
		st, cloud, files := failedLink(t)
		moveRes(t, files[1], "")
		opt := postOptions(t, st, cloud)
		opt.UpdateChanged = true
		res, _ := Post(context.Background(), files[1:], opt)
		if res.BlockLinks != nil || !hasProblem(res.Problems, "failed block link to "+blockA+" closed, not needed") {
			t.Fatalf("links %+v; %v", res.BlockLinks, res.Problems)
		}
		if j := linkJob(t, st, "30081651"); !j.NotNeeded() {
			t.Errorf("link job %+v", j)
		}
	})
}

// TestBlockLinkCancelledInCloud: a reservation Cancelled in OPERA Cloud while its link waited is
// never put into the block: the link is closed, nothing is sent.
func TestBlockLinkCancelledInCloud(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st, files := postWithoutBlock(t, cloud)
	resID, _, _ := st.DstID(ctx, store.EntityReservation, "30081651")
	s := cloud.stays[resID]
	s.Status = "Cancelled"
	cloud.stays[resID] = s
	res, _ := Post(ctx, files[:1], postOptions(t, st, cloud))
	if res.BlockLinks == nil || *res.BlockLinks != (BlockLinkCounts{Closed: 1}) || len(cloud.linkBodies) != 0 ||
		!hasProblem(res.Problems, "reservation "+resID+" is Cancelled in OPERA Cloud: block link to "+blockA+" closed, not sent") {
		t.Fatalf("links %+v, %d puts; %v", res.BlockLinks, len(cloud.linkBodies), res.Problems)
	}
	if j := linkJob(t, st, "30081651"); !j.NotNeeded() {
		t.Errorf("link job %+v", j)
	}
	if res, _ = Post(ctx, files[:1], postOptions(t, st, cloud)); res.BlockLinks != nil || len(cloud.linkBodies) != 0 {
		t.Errorf("re-run: links %+v, %d puts", res.BlockLinks, len(cloud.linkBodies))
	}
}
