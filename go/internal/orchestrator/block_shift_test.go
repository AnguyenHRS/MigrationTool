package orchestrator

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// BlockReservations lists the reservations whose room stay carries the block, like
// getHotelReservations with blockIds; extra adds reservations OPERA lists that the fake does
// not hold (made by the hotel).
func (f *fakeCloud) BlockReservations(_ context.Context, blockID string) ([]ohip.BlockReservation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.blkUpd.searches++
	var out []ohip.BlockReservation
	for id, stay := range f.roomStays {
		if transform.RoomStayHasBlock(stay, blockID) {
			status := f.stays[id].Status
			if status == "" {
				status = "Reserved"
			}
			out = append(out, ohip.BlockReservation{ID: id, Status: status})
		}
	}
	return append(out, f.blkUpd.extraRes...), nil
}

// linkedToBlock: a reservation of the fake carries the block (OPERA refuses the shift then).
func (f *fakeCloud) linkedToBlock(blockID string) bool {
	for _, stay := range f.roomStays {
		if transform.RoomStayHasBlock(stay, blockID) {
			return true
		}
	}
	return false
}

// shiftRun posts the test block with its reservation (both in the cloud, the reservation in
// the block), then writes both exports moved two days later; OPERA refuses a shift while a
// reservation is in the block.
func shiftRun(t *testing.T) (context.Context, *store.Store, *fakeCloud, PostOptions, []string, string, string) {
	t.Helper()
	ctx := context.Background()
	cloud := newFakeCloud()
	files := blockFiles(t, true)
	st := openStore(t, t.TempDir()+"/store.db")
	opt := postOptions(t, st, cloud)
	res, err := Post(ctx, files, opt)
	if err != nil || res.Blocks.Created != 1 || res.Reservations.Created != 1 {
		t.Fatalf("create: %v %+v %+v %v", err, res.Blocks, res.Reservations, errorsOf(res.Problems))
	}
	blockID, _, _ := st.DstID(ctx, store.EntityBlock, "TST130626X")
	resID, _, _ := st.DstID(ctx, store.EntityReservation, "30081651")
	if !transform.RoomStayInBlock(cloud.roomStays[resID], blockID) {
		t.Fatalf("reservation not in the block: %s", cloud.roomStays[resID])
	}
	later := func(s string) string {
		for _, d := range [][2]string{{"2026-06-15", "2026-06-17"}, {"2026-06-14", "2026-06-16"}, {"2026-06-13", "2026-06-15"}} {
			s = strings.ReplaceAll(s, d[0], d[1])
		}
		return s
	}
	for _, f := range files {
		b, _ := os.ReadFile(f)
		os.WriteFile(f, []byte(later(string(b))), 0o644)
	}
	cloud.blkUpd.refuseLinked = true
	cloud.linkBodies = nil
	opt.UpdateChanged = true
	return ctx, st, cloud, opt, files, blockID, resID
}

// TestPostBlockShiftUnlinksReservations: acceptance check of phase 19f offline. The shift is
// refused while the reservation is in the block; the tool unlinks it, shifts the block, updates
// the reservation from its export without the block, then links it back. A re-post sends
// nothing.
func TestPostBlockShiftUnlinksReservations(t *testing.T) {
	ctx, st, cloud, opt, files, blockID, resID := shiftRun(t)
	res, err := Post(ctx, files, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 1 || res.Reservations.Updated != 1 || res.BlockLinks == nil || *res.BlockLinks != (BlockLinkCounts{Created: 1}) {
		t.Fatalf("blocks %+v reservations %+v links %+v; %v", res.Blocks, res.Reservations, res.BlockLinks, errorsOf(res.Problems))
	}
	if cloud.blkUpd.start[blockID] != "2026-06-15" || len(cloud.blkUpd.shifts) != 2 {
		t.Errorf("block start %s, %d shifts", cloud.blkUpd.start[blockID], len(cloud.blkUpd.shifts))
	}
	if !hasProblem(res.Problems, "block shifted from 2026-06-13 to 2026-06-15 with its reservations taken out of it ("+resID+")") ||
		!hasProblem(res.Problems, "updated without its block") {
		t.Errorf("problems %v", res.Problems)
	}
	// unlink (no block), update (new dates, no block), link (block on every night).
	if len(cloud.linkBodies) != 3 {
		t.Fatalf("%d putReservation: %v", len(cloud.linkBodies), cloud.linkBodies)
	}
	for i, want := range []bool{false, false, true} {
		if got := strings.Contains(cloud.linkBodies[i], `"reservationBlock"`); got != want {
			t.Errorf("putReservation %d block %v: %.400s", i, got, cloud.linkBodies[i])
		}
	}
	if !strings.Contains(cloud.linkBodies[0], `"start":"2026-06-13"`) || !strings.Contains(cloud.linkBodies[1], `"arrivalDate":"2026-06-15"`) {
		t.Errorf("unlink %.300s\nupdate %.300s", cloud.linkBodies[0], cloud.linkBodies[1])
	}
	stay := cloud.roomStays[resID]
	if !transform.RoomStayInBlock(stay, blockID) || !strings.Contains(string(stay), `"arrivalDate":"2026-06-15"`) {
		t.Errorf("reservation after: %s", stay)
	}
	if j, _, _ := st.Get(ctx, store.EntityReservation, "30081651", store.StepBlockLink); j.Status != store.Done {
		t.Errorf("link job %+v", j)
	}
	again, err := Post(ctx, files, opt)
	if err != nil {
		t.Fatal(err)
	}
	if again.Blocks.Updated != 0 || again.Reservations.Updated != 0 || len(cloud.linkBodies) != 3 || len(cloud.blkUpd.shifts) != 2 {
		t.Errorf("re-post %+v %+v, %d puts, %d shifts; %v", again.Blocks, again.Reservations, len(cloud.linkBodies), len(cloud.blkUpd.shifts), errorsOf(again.Problems))
	}
}

// TestPostBlockShiftForeignReservation: OPERA lists a reservation the tool did not post (the
// hotel's): nothing is taken out of the block, the 19e warning names it, the header is sent.
func TestPostBlockShiftForeignReservation(t *testing.T) {
	ctx, _, cloud, opt, files, blockID, _ := shiftRun(t)
	cloud.blkUpd.extraRes = []ohip.BlockReservation{{ID: "777", Status: "Reserved"}, {ID: "778", Status: "Cancelled"}}
	res, err := Post(ctx, files[:1], opt)
	if err != nil {
		t.Fatal(err)
	}
	if !hasProblem(res.Problems, "777 was not posted by this tool; unlink its reservations") || hasProblem(res.Problems, "778") {
		t.Errorf("problems %v", res.Problems)
	}
	if len(cloud.linkBodies) != 0 || cloud.blkUpd.start[blockID] != "2026-06-13" || res.Blocks.Updated != 1 {
		t.Errorf("%d putReservation, start %s, %+v", len(cloud.linkBodies), cloud.blkUpd.start[blockID], res.Blocks)
	}
}

// TestPostBlockShiftNoExport: the block's reservation has no export in the run (or one outside
// the shifted dates): nothing is unlinked.
func TestPostBlockShiftNoExport(t *testing.T) {
	ctx, _, cloud, opt, files, blockID, resID := shiftRun(t)
	res, _ := Post(ctx, files[:1], opt)
	if !hasProblem(res.Problems, resID+" (V5 30081651) has no export in this run") || len(cloud.linkBodies) != 0 {
		t.Errorf("no export: %d puts; %v", len(cloud.linkBodies), res.Problems)
	}
	b, _ := os.ReadFile(files[1])
	os.WriteFile(files[1], []byte(strings.ReplaceAll(string(b), "<numberOfTimeUnits>2</numberOfTimeUnits>", "<numberOfTimeUnits>3</numberOfTimeUnits>")), 0o644)
	res, _ = Post(ctx, files, opt)
	if !hasProblem(res.Problems, "outside the shifted block (2026-06-15 to 2026-06-17)") || hasProblem(res.Problems, "taken out of it") || cloud.blkUpd.start[blockID] != "2026-06-13" {
		t.Errorf("outside: %d puts, start %s; %v", len(cloud.linkBodies), cloud.blkUpd.start[blockID], res.Problems)
	}
}

// TestPostBlockShiftHouseFull: out of the block the reservation needs a house room; none is
// free, so nothing is sent.
func TestPostBlockShiftHouseFull(t *testing.T) {
	ctx, _, cloud, opt, files, blockID, _ := shiftRun(t)
	cloud.free = map[string]int{"SUAK": 0}
	res, _ := Post(ctx, files, opt)
	if !hasProblem(res.Problems, "the house lacks rooms for its reservations while they are out of the block") || hasProblem(res.Problems, "taken out of it") || cloud.blkUpd.start[blockID] != "2026-06-13" {
		t.Errorf("%d puts, start %s; %v", len(cloud.linkBodies), cloud.blkUpd.start[blockID], res.Problems)
	}
}

// TestPostBlockShiftUnlinkFails: OPERA refuses the unlink: no shift, the block update fails and
// the link job is closed (the reservation never left the block); the next post tries again.
func TestPostBlockShiftUnlinkFails(t *testing.T) {
	ctx, st, cloud, opt, files, blockID, resID := shiftRun(t)
	cloud.linkErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "putReservation", Status: 400, Detail: "unlink refused"}, false
	}
	res, _ := Post(ctx, files, opt)
	if res.Blocks.Failed != 1 || !hasProblem(res.Problems, "unlink refused") || len(cloud.blkUpd.shifts) != 1 || cloud.blkUpd.start[blockID] != "2026-06-13" {
		t.Errorf("%+v, %d shifts; %v", res.Blocks, len(cloud.blkUpd.shifts), res.Problems)
	}
	if j, _, _ := st.Get(ctx, store.EntityReservation, "30081651", store.StepBlockLink); j.Status != store.Done || !transform.RoomStayInBlock(cloud.roomStays[resID], blockID) {
		t.Errorf("link job %+v", j)
	}
	cloud.linkErr = nil
	res, _ = Post(ctx, files, opt)
	if res.Blocks.Updated != 1 || cloud.blkUpd.start[blockID] != "2026-06-15" || res.BlockLinks == nil || *res.BlockLinks != (BlockLinkCounts{Created: 1}) {
		t.Errorf("next post %+v links %+v; %v", res.Blocks, res.BlockLinks, res.Problems)
	}
}

// TestPostBlockShiftRefusedAgain: the shift is refused even with the reservation out of the
// block: the reservation is linked back at its old dates and the block update fails.
func TestPostBlockShiftRefusedAgain(t *testing.T) {
	ctx, st, cloud, opt, files, blockID, resID := shiftRun(t)
	cloud.blkUpd.refuseShift = true
	res, _ := Post(ctx, files, opt)
	if res.Blocks.Failed != 1 || !hasProblem(res.Problems, "BLK11043") || cloud.blkUpd.start[blockID] != "2026-06-13" {
		t.Errorf("%+v start %s; %v", res.Blocks, cloud.blkUpd.start[blockID], res.Problems)
	}
	// unlink, link back at the old dates (then the reservation's own update, block kept).
	if len(cloud.linkBodies) < 2 || strings.Contains(cloud.linkBodies[0], `"reservationBlock"`) || !strings.Contains(cloud.linkBodies[1], `"start":"2026-06-13"`) ||
		!strings.Contains(cloud.linkBodies[1], `"reservationBlock"`) || !transform.RoomStayInBlock(cloud.roomStays[resID], blockID) {
		t.Errorf("rollback: %v", cloud.linkBodies)
	}
	if j, _, _ := st.Get(ctx, store.EntityReservation, "30081651", store.StepBlockLink); j.Status != store.Done {
		t.Errorf("link job %+v", j)
	}
}

// TestPostBlockShiftRelinkFails: the update and shift succeed but OPERA refuses the link: the
// reservation stays out of the block, the link fails and is tried on every post.
func TestPostBlockShiftRelinkFails(t *testing.T) {
	ctx, _, cloud, opt, files, blockID, resID := shiftRun(t)
	cloud.linkErr = func(n int) (error, bool) {
		if n == 3 {
			return &ohip.HTTPError{Op: "putReservation", Status: 400, Detail: "There are no more rooms available"}, false
		}
		return nil, false
	}
	res, _ := Post(ctx, files, opt)
	if cloud.blkUpd.start[blockID] != "2026-06-15" || res.Reservations.Updated != 1 || *res.BlockLinks != (BlockLinkCounts{Failed: 1}) {
		t.Fatalf("%+v links %+v; %v", res.Reservations, res.BlockLinks, errorsOf(res.Problems))
	}
	if transform.RoomStayHasBlock(cloud.roomStays[resID], blockID) {
		t.Errorf("reservation in the block: %s", cloud.roomStays[resID])
	}
	cloud.linkErr = nil
	res, _ = Post(ctx, files, opt)
	if *res.BlockLinks != (BlockLinkCounts{Created: 1}) || !transform.RoomStayInBlock(cloud.roomStays[resID], blockID) {
		t.Errorf("next post links %+v; %v", res.BlockLinks, errorsOf(res.Problems))
	}
}

// TestPostBlockShiftLostAnswer: the unlink's answer is lost but OPERA took it: the read-back
// shows the reservation out of the block and the shift goes on.
func TestPostBlockShiftLostAnswer(t *testing.T) {
	ctx, _, cloud, opt, files, blockID, _ := shiftRun(t)
	cloud.linkErr = func(n int) (error, bool) {
		if n == 1 {
			return &ohip.HTTPError{Op: "putReservation", Status: 504, Detail: "gateway timeout"}, true
		}
		return nil, false
	}
	res, _ := Post(ctx, files, opt)
	if res.Blocks.Updated != 1 || cloud.blkUpd.start[blockID] != "2026-06-15" || *res.BlockLinks != (BlockLinkCounts{Created: 1}) {
		t.Errorf("%+v links %+v; %v", res.Blocks, res.BlockLinks, errorsOf(res.Problems))
	}
}

// TestBlockUnlinkBody: the room stay goes back whole, each night without its block; the
// read-only fields are left out, as in the link body.
func TestBlockUnlinkBody(t *testing.T) {
	stay := json.RawMessage(`{"arrivalDate":"2026-06-13","bookingMedium":"SM","total":{"amount":1},"roomRates":[` +
		`{"start":"2026-06-13","end":"2026-06-13","roomType":"SUAK","roomTypeDescription":"x","reservationBlock":{"blockIdList":[{"id":"9","type":"Block"}]}},` +
		`{"start":"2026-06-14","end":"2026-06-14","roomType":"SUAK"}]}`)
	if !transform.RoomStayHasBlock(stay, "9") || transform.RoomStayInBlock(stay, "9") {
		t.Fatal("has/in block")
	}
	raw, err := transform.BlockUnlinkBody("AJM", "55", stay)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	for _, want := range []string{`"hotelId":"AJM"`, `"id":"55","type":"Reservation"`, `"bookingMedium":"SM"`, `"start":"2026-06-14"`} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s in %s", want, s)
		}
	}
	for _, not := range []string{"reservationBlock", `"total"`, "Description"} {
		if strings.Contains(s, not) {
			t.Errorf("%s in %s", not, s)
		}
	}
	if n := transform.RoomStayNights(stay); len(n) != 2 || n["2026-06-14"] != "SUAK" {
		t.Errorf("nights %v", n)
	}
}
