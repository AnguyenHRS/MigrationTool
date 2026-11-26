package orchestrator

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// blockCapCloud is the fake cloud with a block grid (phase 38b): a create into a block whose
// rooms are all held is refused as OPERA refuses it, and a join gives the joining leg's block
// room back (the share then holds one room, as the first guest's). Every test stay here is on
// the same nights (2026-06-13, 2 nights), so the grid is one number per block. order is the
// creates ("create <V5 ID>") and joins ("combine <joining cloud ID>") as they reached the cloud.
type blockCapCloud struct {
	*fakeCloud
	rooms   int
	mu      sync.Mutex
	held    map[string]string // cloud reservation ID -> cloud block ID it holds a room of
	order   []string
	refused []string // V5 IDs refused for the block
}

func newBlockCapCloud(rooms int) *blockCapCloud {
	return &blockCapCloud{fakeCloud: newFakeCloud(), rooms: rooms, held: map[string]string{}}
}

var bodyBlockID = regexp.MustCompile(`"reservationBlock":\{.*?"id":"([^"]+)"`)

func (c *blockCapCloud) CreateReservation(ctx context.Context, body []byte) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var b transform.ReservationBody
	if err := json.Unmarshal(body, &b); err != nil {
		return "", err
	}
	v5 := ""
	for _, r := range b.Reservations.Reservation {
		for _, e := range r.ExternalReferences {
			if e.IDContext == PMSID {
				v5 = e.ID
			}
		}
	}
	blk := ""
	if m := bodyBlockID.FindSubmatch(body); m != nil {
		blk = string(m[1])
	}
	used := 0
	for _, h := range c.held {
		if h == blk {
			used++
		}
	}
	if blk != "" && used >= c.rooms {
		c.refused = append(c.refused, v5)
		return "", &ohip.HTTPError{Op: "postReservation", Status: 400, Detail: "There are no more rooms available for Block " + blk}
	}
	id, err := c.fakeCloud.CreateReservation(ctx, body)
	if err == nil {
		c.order = append(c.order, "create "+v5)
		if blk != "" {
			c.held[id] = blk
		}
	}
	return id, err
}

func (c *blockCapCloud) CombineShares(ctx context.Context, mainID string, body []byte) error {
	err := c.fakeCloud.CombineShares(ctx, mainID, body)
	var b transform.CombineShareRequest
	if err == nil && json.Unmarshal(body, &b) == nil {
		c.mu.Lock()
		join := b.Criteria.ExistingReservationID.ID
		c.order = append(c.order, "combine "+join)
		delete(c.held, join)
		c.mu.Unlock()
	}
	return err
}

// orderV5 is the cloud's order with each joined cloud ID written as its V5 ID.
func orderV5(t *testing.T, st *store.Store, c *blockCapCloud) []string {
	t.Helper()
	ctx := context.Background()
	v5 := map[string]string{}
	for _, line := range c.order {
		if id, ok := strings.CutPrefix(line, "create "); ok {
			cloud, _, _ := st.DstID(ctx, store.EntityReservation, id)
			v5[cloud] = id
		}
	}
	out := make([]string, len(c.order))
	for i, line := range c.order {
		if id, ok := strings.CutPrefix(line, "combine "); ok {
			line = "combine " + v5[id]
		}
		out[i] = line
	}
	return out
}

// inBlock books the reservation files into the test block TST130626X.
func inBlock(t *testing.T, files ...string) {
	t.Helper()
	for _, f := range files {
		b := strings.Replace(string(mustRead(t, f)), "</RoomStay>", "<inventoryBlockCode>TST130626X</inventoryBlockCode></RoomStay>", 1)
		if err := os.WriteFile(f, []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// withSingle copies a sample reservation (same nights as the share samples) into dir.
func withSingle(t *testing.T, dir, id string) string {
	t.Helper()
	f := filepath.Join(dir, id+".xml")
	if err := os.WriteFile(f, mustRead(t, filepath.Join(testdata, "samples", "reservation", id+".xml")), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestShareUnits(t *testing.T) {
	leg := func(id string) reservationSource { return shareLeg(id, "", "0") }
	pair := func(m, j string, both bool) sharePair {
		pr := sharePair{main: leg(m), join: leg(j), mainID: m, joinID: j}
		if !both {
			pr.join = reservationSource{}
		}
		return pr
	}
	rids := []string{"J1", "M1", "S", "M2", "J2a", "J2b", "M3", "X", "Y", "Z"}
	pairs := []sharePair{
		pair("M1", "J1", true),
		pair("M2", "J2a", true), pair("M2", "J2b", true),
		pair("M3", "OUT", false),                   // the joining leg is not in the run: no unit
		pair("X", "Y", true), pair("Y", "Z", true), // Y joins one share and is the main of another: not grouped
	}
	units, pairOf := shareUnits(rids, pairs)
	var got []string
	for _, u := range units {
		var names []string
		for _, i := range u {
			names = append(names, rids[i])
		}
		got = append(got, strings.Join(names, "+"))
	}
	want := []string{"M1+J1", "S", "M2+J2a+J2b", "M3", "X", "Y", "Z"}
	if !slices.Equal(got, want) {
		t.Errorf("units %v, want %v", got, want)
	}
	if pairOf[4].mainID != "M2" || pairOf[0].mainID != "M1" || len(pairOf) != 3 {
		t.Errorf("pairOf %v", pairOf)
	}
}

// TestShareUnitMainFirst: the joining leg comes first in the folder, yet its main leg is created
// first and the join follows its create at once, with one worker or four.
func TestShareUnitMainFirst(t *testing.T) {
	for _, workers := range []int{1, 4} {
		cloud := newBlockCapCloud(10)
		legs := shareFiles(t, "30081652", "30081651") // main 30081652, joining leg 30081651
		dir := filepath.Dir(legs[0])
		files := append(legs, withSingle(t, dir, "30252401"), withSingle(t, dir, "30366401"))
		st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
		o := shareOptions(t, st, cloud)
		o.Workers = workers
		res, err := Post(context.Background(), files, o)
		if err != nil {
			t.Fatal(err)
		}
		if res.Reservations.Created != 4 || res.Shares == nil || *res.Shares != (ShareCounts{Created: 1}) {
			t.Fatalf("workers %d: %+v shares %+v; %v", workers, res.Reservations, res.Shares, errorsOf(res.Problems))
		}
		// Other reservations run beside the unit with four workers; inside it the order holds.
		got := orderV5(t, st, cloud)
		m, j, c := slices.Index(got, "create 30081652"), slices.Index(got, "create 30081651"), slices.Index(got, "combine 30081651")
		if m < 0 || j < m || c < j || (workers == 1 && (j != m+1 || c != j+1)) {
			t.Errorf("workers %d: order %v", workers, got)
		}
	}
}

// TestShareJoinerWaitsWhenMainRefused: the main leg is refused, so its joining leg is not created
// (a waiting job on the main leg, its file Pending, no request); once the main leg goes through,
// the next run creates both and joins them.
func TestShareJoinerWaitsWhenMainRefused(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.resErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "postReservation", Status: 400, Detail: "There are no more rooms available for Block X"}, false
	}
	files := shareFiles(t, "30081651", "30081652")
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	o := shareOptions(t, st, cloud)
	o.Workers = 4
	res, err := Post(ctx, files, o)
	if err != nil {
		t.Fatal(err)
	}
	j, _, _ := st.Get(ctx, store.EntityReservation, "30081652", store.StepCreate)
	if cloud.resCreates != 1 || res.Reservations.Failed != 1 || res.Reservations.Waiting != 1 || j.Status != store.Waiting ||
		!strings.Contains(j.WaitingOn, waitsFor("30081651")) || !hasProblem(res.Problems, unitWaitProblem("30081651")) ||
		res.Files[files[1]] != FilePending || *res.Shares != (ShareCounts{Waiting: 1}) || cloud.sharePosts != 0 {
		t.Fatalf("%d creates %+v job %+v files %v shares %+v; %v", cloud.resCreates, res.Reservations, j, res.Files, res.Shares, res.Problems)
	}
	if strings.Contains(strings.Join(cloud.resBodies, ""), `"id":"30081652"`) {
		t.Error("the joining leg was sent")
	}

	cloud.resErr = nil
	b := strings.Replace(string(mustRead(t, files[0])), "</RoomStay>", "<!-- fixed --></RoomStay>", 1)
	if err := os.WriteFile(files[0], []byte(b), 0o644); err != nil {
		t.Fatal(err)
	}
	res, _ = Post(ctx, files, o)
	if res.Reservations.Created != 2 || *res.Shares != (ShareCounts{Created: 1}) || cloud.sharePosts != 1 {
		t.Errorf("second run %+v shares %+v, %d combines; %v", res.Reservations, res.Shares, cloud.sharePosts, errorsOf(res.Problems))
	}
}

// TestShareJoinedAtOnceKeepsBlockRoom (the LAT241126 shape): a block of 2 rooms, a share in it
// and a single reservation after it. Both legs take a room at their create; the join at once
// gives one back, so the single gets the last room. Joined only in the post-phase, the single
// was refused.
func TestShareJoinedAtOnceKeepsBlockRoom(t *testing.T) {
	cloud := newBlockCapCloud(2)
	legs := shareFiles(t, "30081651", "30081652")
	dir := filepath.Dir(legs[0])
	block := filepath.Join(dir, "a.allotment.TST130626X.xml")
	if err := os.WriteFile(block, []byte(testBlock), 0o644); err != nil {
		t.Fatal(err)
	}
	single := withSingle(t, dir, "30252401")
	inBlock(t, legs[0], legs[1], single)
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	o := shareOptions(t, st, cloud)
	o.Workers = 1
	res, err := Post(context.Background(), append([]string{block}, append(legs, single)...), o)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"create 30081651", "create 30081652", "combine 30081652", "create 30252401"}
	if got := orderV5(t, st, cloud); !slices.Equal(got, want) || len(cloud.refused) != 0 || res.Reservations.Created != 3 {
		t.Errorf("order %v (want %v), refused %v, %+v; %v", got, want, cloud.refused, res.Reservations, errorsOf(res.Problems))
	}
}

// TestShareImmediateCombineCountedOnce: the share joined in the pool is one combine, counted
// once; the share post-phase reads nothing more.
func TestShareImmediateCombineCountedOnce(t *testing.T) {
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, err := Post(context.Background(), shareFiles(t, "30081651", "30081652"), shareOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	// Two share reads: the one before the combine and its read-back.
	if res.Shares == nil || *res.Shares != (ShareCounts{Created: 1}) || cloud.sharePosts != 1 || cloud.shareReads != 2 {
		t.Errorf("shares %+v, %d combines, %d reads", res.Shares, cloud.sharePosts, cloud.shareReads)
	}
}

// TestShareBlockLinkLeftToPostPhase: a leg waiting for its block link (block not in the cloud
// yet, or created without it under shareWithoutBlock) is not joined in the pool: the share
// post-phase joins it, after every create, as before.
func TestShareBlockLinkLeftToPostPhase(t *testing.T) {
	for _, withoutBlock := range []bool{false, true} {
		cloud := newBlockCapCloud(10)
		legs := shareFiles(t, "30081651", "30081652")
		dir := filepath.Dir(legs[0])
		files := append(legs, withSingle(t, dir, "30252401"))
		inBlock(t, legs...)
		if withoutBlock {
			block := filepath.Join(dir, "a.allotment.TST130626X.xml")
			if err := os.WriteFile(block, []byte(testBlock), 0o644); err != nil {
				t.Fatal(err)
			}
			files = append([]string{block}, files...)
		}
		st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
		o := shareOptions(t, st, cloud)
		o.Workers = 1
		o.Reservation.ShareWithoutBlock = withoutBlock
		res, err := Post(context.Background(), files, o)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"create 30081651", "create 30081652", "create 30252401", "combine 30081652"}
		if got := orderV5(t, st, cloud); !slices.Equal(got, want) || res.Shares == nil || *res.Shares != (ShareCounts{Created: 1}) {
			t.Errorf("withoutBlock %v: order %v (want %v), shares %+v; %v", withoutBlock, got, want, res.Shares, errorsOf(res.Problems))
		}
	}
}

// TestShareThreeLegsSequential: a share of three is main, joining leg, its join, next joining
// leg, its join: never two joins on the main leg at once.
func TestShareThreeLegsSequential(t *testing.T) {
	cloud := newBlockCapCloud(10)
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	o := shareOptions(t, st, cloud)
	o.Workers = 4
	res, err := Post(context.Background(), shareGroupFiles(t, "30081651", "30081652", "30081653"), o)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"create 30081651", "create 30081652", "combine 30081652", "create 30081653", "combine 30081653"}
	if got := orderV5(t, st, cloud); !slices.Equal(got, want) || res.Shares == nil || *res.Shares != (ShareCounts{Created: 2}) {
		t.Errorf("order %v (want %v), shares %+v; %v", got, want, res.Shares, errorsOf(res.Problems))
	}
}

// TestShareUnitStopGate: with post --limit 1, or a Stop after the main leg's create, the joining
// leg is not sent and gets no job, and nothing is joined; the next run finishes the share.
func TestShareUnitStopGate(t *testing.T) {
	for _, name := range []string{"limit", "stop"} {
		t.Run(name, func(t *testing.T) {
			ctx := WithControl(context.Background(), NewControl())
			cloud := newFakeCloud()
			files := shareFiles(t, "30081651", "30081652")
			st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
			o := shareOptions(t, st, cloud)
			if name == "limit" {
				// With a limit a reservation uses profiles posted from profile files: seeded here.
				o.Limit = 1
				profiles, _, _, _, _, _ := collectSources(ctx, files, o.Reservation)
				for _, p := range profiles {
					id, _ := cloud.CreateProfile(ctx, "postGuestProfile", []byte(`{"profileDetails":{}}`))
					if err := st.Seed(ctx, store.EntityProfile, p.v5, store.StepCreate, "profile-"+p.v5+".xml", "h", id); err != nil {
						t.Fatal(err)
					}
				}
			} else {
				o.Workers = 1
				cloud.resErr = func(int) (error, bool) {
					ControlFrom(ctx).Stop()
					return nil, false
				}
			}
			res, err := Post(ctx, files, o)
			if err != nil {
				t.Fatal(err)
			}
			_, joinJob, _ := st.Get(context.Background(), store.EntityReservation, "30081652", store.StepCreate)
			if cloud.resCreates != 1 || res.Reservations.Created != 1 || joinJob || res.NotSent["reservations"] != 1 || cloud.sharePosts != 0 {
				t.Fatalf("%d creates %+v, join job %v, not sent %v, %d combines; %v", cloud.resCreates, res.Reservations, joinJob, res.NotSent, cloud.sharePosts, res.Problems)
			}
			cloud.resErr = nil
			o.Limit = 0
			res, _ = Post(WithControl(context.Background(), NewControl()), files, o)
			if res.Reservations.Created != 1 || res.Shares == nil || *res.Shares != (ShareCounts{Created: 1}) || cloud.sharePosts != 1 {
				t.Errorf("next run %+v shares %+v, %d combines; %v", res.Reservations, res.Shares, cloud.sharePosts, errorsOf(res.Problems))
			}
		})
	}
}

// TestPlanShareUnitOrder: the dry run lists a joining leg right after its main leg, as the post
// sends them, though the joining leg comes first in the folder.
func TestPlanShareUnitOrder(t *testing.T) {
	legs := shareFiles(t, "30081652", "30081651") // main 30081652
	files := append(legs, withSingle(t, filepath.Dir(legs[0]), "30252401"))
	o := shareOptions(t, openStore(t, filepath.Join(t.TempDir(), "store.db")), newFakeCloud())
	plan, err := BuildPlan(context.Background(), files, Options{CreateEmbedded: true, Profile: o.Profile, Reservation: o.Reservation, Block: o.Block, Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range plan.Requests {
		if r.Entity == store.EntityReservation && r.Operation == "postReservation" {
			got = append(got, r.SrcID)
		}
	}
	if want := []string{"30081652", "30081651", "30252401"}; !slices.Equal(got, want) {
		t.Errorf("plan order %v, want %v", got, want)
	}
}
