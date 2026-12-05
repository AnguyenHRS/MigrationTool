package orchestrator

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// unblockCloud is the fake cloud with block grids and OPERA's share behaviour seen on UAT HRSSG
// 2026-12-05 (phase 58c): a link or a break that needs a block room more than the grid has is
// refused (RSV01155 for the break), and with moveShare a block or room type sent to a sharing
// guest moves the whole share. A share holds one block room.
type unblockCloud struct {
	*fakeCloud
	rooms     map[string]int // cloud block ID -> rooms of its grid each night (0 or missing: no limit)
	moveShare bool
	puts      int
	panicAt   int      // panic on this putReservation (counted over the fake's life): the run stops
	calls     []string // "unlink|link|put|break|break refused <cloud ID>", in order
	breaksNo  int      // breaks refused for want of a block room
}

func newUnblockCloud(rooms int) *unblockCloud {
	return &unblockCloud{fakeCloud: newFakeCloud(), rooms: map[string]int{"*": rooms}}
}

// capOf is the grid of a block: "*" stands for every block.
func (c *unblockCloud) capOf(block string) int {
	if n, ok := c.rooms[block]; ok {
		return n
	}
	return c.rooms["*"]
}

// groupOf is the share of a reservation (itself when it shares with nobody); f.mu held.
func (c *unblockCloud) groupOf(id string) []string {
	for main, joins := range c.shares {
		if main == id || slices.Contains(joins, id) {
			return append([]string{main}, joins...)
		}
	}
	return []string{id}
}

// usedRooms: the block rooms held, one per share or single reservation in the block, leaving
// out the group of skip; f.mu held.
func (c *unblockCloud) usedRooms(block, skip string) int {
	groups := map[string]bool{}
	skipKey := ""
	if skip != "" {
		g := c.groupOf(skip)
		sort.Strings(g)
		skipKey = strings.Join(g, ",")
	}
	for id, stay := range c.roomStays {
		if transform.RoomStayBlock(stay) != block {
			continue
		}
		g := c.groupOf(id)
		sort.Strings(g)
		if k := strings.Join(g, ","); k != skipKey {
			groups[k] = true
		}
	}
	return len(groups)
}

func firstRoomType(stay json.RawMessage) string {
	nights := transform.RoomStayNights(stay)
	first := ""
	for n := range nights {
		if first == "" || n < first {
			first = n
		}
	}
	return nights[first]
}

// moved is a room stay with every night in block ("" none) and of room type rt ("" unchanged).
func moved(stay json.RawMessage, block, rt string) json.RawMessage {
	var m map[string]any
	if json.Unmarshal(stay, &m) != nil {
		return stay
	}
	rates, _ := m["roomRates"].([]any)
	for _, x := range rates {
		rr, _ := x.(map[string]any)
		if rr == nil {
			continue
		}
		if block == "" {
			delete(rr, "reservationBlock")
		} else {
			rr["reservationBlock"] = map[string]any{"blockIdList": []any{map[string]any{"id": block, "type": "Block"}}}
		}
		if rt != "" {
			rr["roomType"] = rt
			rr["roomTypeCharged"] = rt
		}
	}
	out, _ := json.Marshal(m)
	return out
}

func (c *unblockCloud) UpdateReservation(ctx context.Context, id string, body []byte) error {
	var b struct {
		Reservations []struct {
			RoomStay json.RawMessage `json:"roomStay"`
		} `json:"reservations"`
	}
	json.Unmarshal(body, &b)
	c.mu.Lock()
	c.puts++
	n := c.puts
	old := c.roomStays[id]
	c.mu.Unlock()
	if n == c.panicAt {
		panic("run stopped by the test")
	}
	var stay json.RawMessage
	if len(b.Reservations) == 1 {
		stay = b.Reservations[0].RoomStay
	}
	oldBlock, newBlock := transform.RoomStayBlock(old), transform.RoomStayBlock(stay)
	oldType, newType := firstRoomType(old), firstRoomType(stay)
	c.mu.Lock()
	if len(stay) > 0 && newBlock != "" && newBlock != oldBlock && c.capOf(newBlock) > 0 && c.usedRooms(newBlock, id)+1 > c.capOf(newBlock) {
		c.calls = append(c.calls, "link refused "+id)
		c.mu.Unlock()
		return &ohip.HTTPError{Op: "putReservation", Status: 400, Detail: "There are no more rooms available for room type " + newType + " for Block"}
	}
	c.mu.Unlock()
	if err := c.fakeCloud.UpdateReservation(ctx, id, body); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	what := "put"
	switch {
	case len(stay) == 0:
	case oldBlock != "" && newBlock == "":
		what = "unlink"
	case oldBlock == "" && newBlock != "":
		what = "link"
	}
	c.calls = append(c.calls, what+" "+id)
	if c.moveShare && len(stay) > 0 && (newBlock != oldBlock || newType != oldType) {
		rt := ""
		if newType != oldType {
			rt = newType
		}
		for _, g := range c.groupOf(id) {
			if g != id {
				c.roomStays[g] = moved(c.roomStays[g], newBlock, rt)
			}
		}
	}
	return nil
}

func (c *unblockCloud) BreakShare(ctx context.Context, id string) error {
	c.mu.Lock()
	blk := transform.RoomStayBlock(c.roomStays[id])
	if blk != "" && c.capOf(blk) > 0 && c.usedRooms(blk, "")+1 > c.capOf(blk) {
		c.calls = append(c.calls, "break refused "+id)
		c.breaksNo++
		c.mu.Unlock()
		return &ohip.HTTPError{Op: "deleteShareReservation", Status: 400, Detail: "There are not enough rooms available on {0} level.; RSV01155"}
	}
	c.calls = append(c.calls, "break "+id)
	c.mu.Unlock()
	return c.fakeCloud.BreakShare(ctx, id)
}

// blockOf is the block a reservation is in now ("" none).
func (c *unblockCloud) blockOf(id string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return transform.RoomStayBlock(c.roomStays[id])
}

func (c *unblockCloud) roomTypeOf(id string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return firstRoomType(c.roomStays[id])
}

// unblockFiles: block TST130626X (and TST130626Y when second) and the share pair
// 30081651/30081652 booked into TST130626X.
func unblockFiles(t *testing.T, second bool) []string {
	t.Helper()
	legs := shareFiles(t, "30081651", "30081652")
	inBlock(t, legs...)
	dir := filepath.Dir(legs[0])
	files := []string{filepath.Join(dir, "a.allotment.TST130626X.xml")}
	os.WriteFile(files[0], []byte(testBlock), 0o644)
	if second {
		f := filepath.Join(dir, "a.allotment.TST130626Y.xml")
		os.WriteFile(f, []byte(strings.ReplaceAll(testBlock, "TST130626X", "TST130626Y")), 0o644)
		files = append(files, f)
	}
	return append(files, legs...)
}

// leaveShare makes export 2: V5 no longer shares the pair; 30081652 is a reservation of its own
// in block (its sample amounts, room 1210) of room type rt.
func leaveShare(t *testing.T, files []string, block, rt string) {
	t.Helper()
	main, join := files[len(files)-2], files[len(files)-1]
	os.WriteFile(main, []byte(strings.Replace(string(mustRead(t, main)), "<mfshareCode>30081652.1</mfshareCode>", "", 1)), 0o644)
	alone := string(mustRead(t, filepath.Join(testdata, "samples", "reservation", "30081652.xml")))
	alone = strings.Replace(alone, "</RoomStay>", "<roomID>1210</roomID><inventoryBlockCode>"+block+"</inventoryBlockCode></RoomStay>", 1)
	alone = strings.ReplaceAll(alone, ">SUAK<", ">"+rt+"<")
	os.WriteFile(join, []byte(alone), 0o644)
}

// unblockSetup posts export 1 (block and share) and returns the store, options and both legs'
// cloud IDs and the cloud ID of block TST130626X.
func unblockSetup(t *testing.T, cloud *unblockCloud, files []string) (*store.Store, func() PostOptions, string, string, string) {
	t.Helper()
	ctx := context.Background()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	opts := func() PostOptions {
		o := shareOptions(t, st, cloud)
		o.UpdateChanged = true
		o.Workers = 1
		return o
	}
	res, _ := Post(ctx, files, opts())
	if *res.Shares != (ShareCounts{Created: 1}) || len(errorsOf(res.Problems)) > 0 {
		t.Fatalf("export 1: %+v %v", res.Shares, errorsOf(res.Problems))
	}
	main, _, _ := st.DstID(ctx, store.EntityReservation, "30081651")
	join, _, _ := st.DstID(ctx, store.EntityReservation, "30081652")
	blk, _, _ := st.DstID(ctx, store.EntityBlock, "TST130626X")
	if cloud.blockOf(main) != blk || cloud.blockOf(join) != blk {
		t.Fatalf("export 1: legs in blocks %q %q, want %s", cloud.blockOf(main), cloud.blockOf(join), blk)
	}
	cloud.calls = nil
	return st, opts, main, join, blk
}

func linkJob(t *testing.T, st *store.Store, rid string) store.Job {
	t.Helper()
	j, _, err := st.Get(context.Background(), store.EntityReservation, rid, store.StepBlockLink)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

// TestUnblockBreakFullBlock (phase 58c, UAT P1): the block has one room, held by the share. The
// share is taken out of the block, broken, and the guest that stays goes back into the block;
// the leaving guest's link is refused and waits with the grid to raise. Once the grid has two
// rooms the next post links it; a third post sends nothing.
func TestUnblockBreakFullBlock(t *testing.T) {
	ctx := context.Background()
	cloud := newUnblockCloud(1)
	files := unblockFiles(t, false)
	st, opts, main, join, blk := unblockSetup(t, cloud, files)

	leaveShare(t, files, "TST130626X", "SUAK")
	res, _ := Post(ctx, files, opts())
	if cloud.breaksNo != 0 || cloud.shareBreaks != 1 || len(cloud.shares) != 0 {
		t.Fatalf("break: %d refused, %d done, shares %v; calls %v; %v", cloud.breaksNo, cloud.shareBreaks, cloud.shares, cloud.calls, errorsOf(res.Problems))
	}
	if cloud.blockOf(main) != blk || cloud.blockOf(join) != "" {
		t.Errorf("blocks after the break: main %q, leaving %q; calls %v", cloud.blockOf(main), cloud.blockOf(join), cloud.calls)
	}
	if !hasProblem(res.Problems, "raise the grid of block TST130626X") {
		t.Errorf("no grid message: %v", errorsOf(res.Problems))
	}
	if j := linkJob(t, st, "30081652"); j.Status == store.Done {
		t.Errorf("leaving guest's link job %s", j.Status)
	}
	// The order: both out of the block, the rate (no block), the break, the rest, the links.
	if i, k := slices.Index(cloud.calls, "unlink "+join), slices.Index(cloud.calls, "break "+join); i < 0 || k < i {
		t.Errorf("calls %v", cloud.calls)
	}

	cloud.rooms["*"] = 2 // the hotel raised the grid
	res, _ = Post(ctx, files, opts())
	if cloud.blockOf(join) != blk || res.BlockLinks == nil || res.BlockLinks.Created != 1 {
		t.Fatalf("after the grid: leaving guest in %q, links %+v; %v", cloud.blockOf(join), res.BlockLinks, errorsOf(res.Problems))
	}
	puts := cloud.puts
	if res, _ = Post(ctx, files, opts()); cloud.puts != puts || cloud.shareBreaks != 1 {
		t.Errorf("re-post: %d puts, %d breaks; %v", cloud.puts-puts, cloud.shareBreaks, errorsOf(res.Problems))
	}
}

// TestUnblockBreakFreeRoom: a block with a free room: both guests end in the block, nothing
// refused, and the old flow's first PUT carries no block.
func TestUnblockBreakFreeRoom(t *testing.T) {
	ctx := context.Background()
	cloud := newUnblockCloud(2)
	files := unblockFiles(t, false)
	_, opts, main, join, blk := unblockSetup(t, cloud, files)
	leaveShare(t, files, "TST130626X", "SUAK")
	res, _ := Post(ctx, files, opts())
	if errs := errorsOf(res.Problems); len(errs) > 0 || cloud.shareBreaks != 1 || len(cloud.shares) != 0 {
		t.Fatalf("break: %v, %d breaks, shares %v", errs, cloud.shareBreaks, cloud.shares)
	}
	if cloud.blockOf(main) != blk || cloud.blockOf(join) != blk {
		t.Errorf("blocks: main %q, leaving %q; calls %v", cloud.blockOf(main), cloud.blockOf(join), cloud.calls)
	}
	if !hasProblem(res.Problems, "share taken out of its block for the break") {
		t.Error("no warning on the share taken out of its block")
	}
	puts := cloud.puts
	if Post(ctx, files, opts()); cloud.puts != puts {
		t.Errorf("re-post sent %d puts", cloud.puts-puts)
	}
}

// TestUnblockLeavingToOtherBlock (UAT T1): the leaving guest moves to block Y. OPERA moves the
// whole share with a block sent to one guest; the guest that stays must end in its block X.
func TestUnblockLeavingToOtherBlock(t *testing.T) {
	ctx := context.Background()
	cloud := newUnblockCloud(2)
	cloud.moveShare = true
	files := unblockFiles(t, true)
	st, opts, main, join, blk := unblockSetup(t, cloud, files)
	other, _, _ := st.DstID(ctx, store.EntityBlock, "TST130626Y")
	leaveShare(t, files, "TST130626Y", "SUAK")
	res, _ := Post(ctx, files, opts())
	if errs := errorsOf(res.Problems); len(errs) > 0 || cloud.shareBreaks != 1 {
		t.Fatalf("break: %v, %d breaks; calls %v", errs, cloud.shareBreaks, cloud.calls)
	}
	if cloud.blockOf(main) != blk || cloud.blockOf(join) != other {
		t.Errorf("blocks: main %q (want %s), leaving %q (want %s); calls %v", cloud.blockOf(main), blk, cloud.blockOf(join), other, cloud.calls)
	}
}

// TestUnblockLeavingChangesRoomType (UAT T2): the leaving guest changes room type. The first PUT
// sends the cloud's room type, so the guest that stays keeps its own.
func TestUnblockLeavingChangesRoomType(t *testing.T) {
	ctx := context.Background()
	cloud := newUnblockCloud(2)
	cloud.moveShare = true
	files := unblockFiles(t, false)
	_, opts, main, join, blk := unblockSetup(t, cloud, files)
	leaveShare(t, files, "TST130626X", "SUAT")
	res, _ := Post(ctx, files, opts())
	if errs := errorsOf(res.Problems); len(errs) > 0 || cloud.shareBreaks != 1 {
		t.Fatalf("break: %v, %d breaks; calls %v", errs, cloud.shareBreaks, cloud.calls)
	}
	if cloud.roomTypeOf(main) != "SUAK" || cloud.roomTypeOf(join) != "SUAT" {
		t.Errorf("room types: main %s (want SUAK), leaving %s (want SUAT)", cloud.roomTypeOf(main), cloud.roomTypeOf(join))
	}
	if cloud.blockOf(main) != blk || cloud.blockOf(join) != blk {
		t.Errorf("blocks: main %q, leaving %q", cloud.blockOf(main), cloud.blockOf(join))
	}
}

// TestUnblockHouseShort: the hotel has no room for the guests out of the block: nothing is
// sent, the update fails with the reason, and the share stays in the block.
func TestUnblockHouseShort(t *testing.T) {
	ctx := context.Background()
	cloud := newUnblockCloud(2)
	files := unblockFiles(t, false)
	st, opts, main, join, blk := unblockSetup(t, cloud, files)
	leaveShare(t, files, "TST130626X", "SUAK")
	cloud.free = map[string]int{"SUAK": 0}
	puts := cloud.puts
	res, _ := Post(ctx, files, opts())
	if cloud.puts != puts || cloud.shareBreaks != 0 || len(cloud.shares) != 1 {
		t.Errorf("sent %d puts, %d breaks; shares %v; calls %v", cloud.puts-puts, cloud.shareBreaks, cloud.shares, cloud.calls)
	}
	if res.Reservations.UpdateFailed != 1 || !hasProblem(res.Problems, "the hotel has no room for the share out of its block") {
		t.Errorf("update %+v; %v", res.Reservations, errorsOf(res.Problems))
	}
	if cloud.blockOf(main) != blk || cloud.blockOf(join) != blk {
		t.Errorf("blocks: main %q, leaving %q", cloud.blockOf(main), cloud.blockOf(join))
	}
	if _, ok, _ := st.Get(ctx, store.EntityReservation, "30081652", store.StepBlockLink); ok {
		t.Error("a block link job was recorded although nothing was sent")
	}
}

// TestUnblockBreakRefusedRollback: OPERA refuses the break out of the block: every guest goes
// back into its block, still shared, and the update fails (tried again on the next post).
func TestUnblockBreakRefusedRollback(t *testing.T) {
	ctx := context.Background()
	cloud := newUnblockCloud(2)
	files := unblockFiles(t, false)
	st, opts, main, join, blk := unblockSetup(t, cloud, files)
	leaveShare(t, files, "TST130626X", "SUAK")
	cloud.breakErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "deleteShareReservation", Status: 400, Detail: "refused by the test"}, false
	}
	res, _ := Post(ctx, files, opts())
	if res.Reservations.UpdateFailed != 1 || len(cloud.shares) != 1 {
		t.Fatalf("update %+v, shares %v; %v", res.Reservations, cloud.shares, errorsOf(res.Problems))
	}
	if cloud.blockOf(main) != blk || cloud.blockOf(join) != blk {
		t.Errorf("not back in the block: main %q, leaving %q; calls %v", cloud.blockOf(main), cloud.blockOf(join), cloud.calls)
	}
	for _, rid := range []string{"30081651", "30081652"} {
		if j := linkJob(t, st, rid); j.Status != store.Done {
			t.Errorf("link job of %s %s", rid, j.Status)
		}
	}
	cloud.breakErr = nil
	if Post(ctx, files, opts()); len(cloud.shares) != 0 || cloud.blockOf(main) != blk || cloud.blockOf(join) != blk {
		t.Errorf("next post: shares %v, blocks %q %q", cloud.shares, cloud.blockOf(main), cloud.blockOf(join))
	}
}

// TestUnblockStoppedAfterUnlink: the run stops after the share was taken out of its block (a
// panic on the rate PUT). The next posts link the guests back and finish the break.
func TestUnblockStoppedAfterUnlink(t *testing.T) {
	ctx := context.Background()
	cloud := newUnblockCloud(2)
	files := unblockFiles(t, false)
	_, opts, main, join, blk := unblockSetup(t, cloud, files)
	leaveShare(t, files, "TST130626X", "SUAK")
	cloud.panicAt = cloud.puts + 3 // unlink, unlink, then the rate PUT
	Post(ctx, files, opts())
	if cloud.blockOf(main) != "" || cloud.blockOf(join) != "" || cloud.shareBreaks != 0 {
		t.Fatalf("the test did not stop the run after the unlink: blocks %q %q, %d breaks; calls %v", cloud.blockOf(main), cloud.blockOf(join), cloud.shareBreaks, cloud.calls)
	}
	cloud.panicAt = 0
	for run := 0; run < 3; run++ {
		Post(ctx, files, opts())
	}
	if len(cloud.shares) != 0 || cloud.blockOf(main) != blk || cloud.blockOf(join) != blk {
		t.Errorf("after the stop: shares %v, blocks %q %q; calls %v", cloud.shares, cloud.blockOf(main), cloud.blockOf(join), cloud.calls)
	}
}

// TestUnblockDryRun: the dry run names the share the post will break and says how a share in a
// block is handled; it sends nothing.
func TestUnblockDryRun(t *testing.T) {
	ctx := context.Background()
	cloud := newUnblockCloud(2)
	files := unblockFiles(t, false)
	st, opts, _, join, _ := unblockSetup(t, cloud, files)
	leaveShare(t, files, "TST130626X", "SUAK")
	o := opts()
	puts := cloud.puts
	plan, err := BuildPlan(ctx, files, Options{CreateEmbedded: true, Profile: o.Profile, Reservation: o.Reservation, Block: o.Block, Workers: 1, Store: st, UpdateChanged: true})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range plan.Problems {
		found = found || p.SrcID == "30081652" && strings.Contains(p.Problem, "the share with "+mainCloud(t, st)+" (30081651) is broken at post time")
	}
	if !found {
		t.Errorf("no break note for %s: %v", join, plan.Problems)
	}
	if cloud.puts != puts {
		t.Error("the dry run sent a PUT")
	}
}

func mainCloud(t *testing.T, st *store.Store) string {
	id, _, _ := st.DstID(context.Background(), store.EntityReservation, "30081651")
	return id
}

// TestUnblockShareOfThree: a share of 3 in a block, in one in-house share message (main
// 30081651, sharers 30081698 and 30081699). V5's next message drops 30081699, which comes in a
// message of its own. Whichever guest's update breaks first, the posts end with 30081651 and
// 30081698 shared and 30081699 on its own, all three in the block, and a re-post sends nothing.
func TestUnblockShareOfThree(t *testing.T) {
	ctx := context.Background()
	cloud := newUnblockCloud(3)
	host := hostFile(t, "30081698", "30081699")
	inBlock(t, host)
	dir := filepath.Dir(host)
	blockFile := filepath.Join(dir, "a.allotment.TST130626X.xml")
	os.WriteFile(blockFile, []byte(testBlock), 0o644)
	files := []string{blockFile, host}
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	opts := func() PostOptions {
		o := shareOptions(t, st, cloud)
		withShareRate(t, &o)
		o.UpdateChanged = true
		o.Workers = 1
		return o
	}
	if res, _ := Post(ctx, files, opts()); *res.Shares != (ShareCounts{Created: 2}) || len(errorsOf(res.Problems)) > 0 {
		t.Fatalf("export 1: %+v %v", res.Shares, errorsOf(res.Problems))
	}
	// Export 2: the message keeps one sharer; 30081699 is a reservation of its own in the block.
	two := hostFile(t, "30081698")
	inBlock(t, two)
	os.WriteFile(host, mustRead(t, two), 0o644)
	alone := strings.ReplaceAll(string(mustRead(t, filepath.Join(testdata, "samples", "reservation", "30081652.xml"))), "30081652", "30081699")
	alone = strings.Replace(alone, "</RoomStay>", "<roomID>1210</roomID><inventoryBlockCode>TST130626X</inventoryBlockCode></RoomStay>", 1)
	own := filepath.Join(dir, "c.reservation.30081699.xml")
	os.WriteFile(own, []byte(alone), 0o644)
	files = append(files, own)
	var res *PostResult
	for run := 0; run < 3; run++ {
		res, _ = Post(ctx, files, opts())
	}
	id := func(rid string) string { c, _, _ := st.DstID(ctx, store.EntityReservation, rid); return c }
	m, s8, s9 := id("30081651"), id("30081698"), id("30081699")
	blk, _, _ := st.DstID(ctx, store.EntityBlock, "TST130626X")
	cloud.mu.Lock()
	g8, g9 := cloud.groupOf(s8), cloud.groupOf(s9)
	cloud.mu.Unlock()
	if !slices.Contains(g8, m) || len(g8) != 2 || len(g9) != 1 {
		t.Errorf("shares after: 30081698 with %v, 30081699 with %v (main %s); calls %v; %v", g8, g9, m, cloud.calls, errorsOf(res.Problems))
	}
	for _, c := range []string{m, s8, s9} {
		if cloud.blockOf(c) != blk {
			t.Errorf("%s in block %q, want %s", c, cloud.blockOf(c), blk)
		}
	}
	puts, breaks := cloud.puts, cloud.shareBreaks
	if Post(ctx, files, opts()); cloud.puts != puts || cloud.shareBreaks != breaks {
		t.Errorf("re-post: %d puts, %d breaks", cloud.puts-puts, cloud.shareBreaks-breaks)
	}
}
