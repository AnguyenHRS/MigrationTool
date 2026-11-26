package orchestrator

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
)

// testBlock is a V5 allotment built in code with AJM codes, so it resolves against the shared
// mapping and the reference catalogue (the OGP samples use another property's codes).
const testBlock = `<?xml version="1.0" encoding="UTF-8"?>
<InventoryBlockNotification xmlns="allotment.fidelio.6.0" mfBlockType="NONELASTIC" subAllotment="0" mfBookingType="GTOS">
  <HotelReference><hotelCode>AJM</hotelCode></HotelReference>
  <inventoryBlockName>Test Group</inventoryBlockName>
  <inventoryBlockGroupingCode>TST130626X</inventoryBlockGroupingCode>
  <BlockTimeSpan timeUnitType="DAY"><startTime>2026-06-13</startTime><numberOfTimeUnits>2</numberOfTimeUnits></BlockTimeSpan>
  <AssociatedProfiles>
    <Profile xmlns="profile.fidelio.5.0" profileType="GROUP"><IndividualName><nameSur>Test Group 2026</nameSur></IndividualName><mfResortProfileID>990001</mfResortProfileID></Profile>
    <Profile xmlns="profile.fidelio.5.0" profileType="GUEST"><IndividualName><nameSur>Leader</nameSur><nameFirst>Tour</nameFirst></IndividualName><mfResortProfileID>990002</mfResortProfileID></Profile>
  </AssociatedProfiles>
  <InventoryBlocks>
    <InventoryBlock actionType="SYNC"><inventoryCode>SUAK</inventoryCode><numberToBlock>3</numberToBlock><mfInventoryDate>2026-06-13</mfInventoryDate><mfNumberSold>3</mfNumberSold><mfRate1>253</mfRate1><mfRate2>278</mfRate2></InventoryBlock>
    <InventoryBlock actionType="SYNC"><inventoryCode>SUAK</inventoryCode><numberToBlock>3</numberToBlock><mfInventoryDate>2026-06-14</mfInventoryDate><mfNumberSold>3</mfNumberSold><mfRate1>253</mfRate1><mfRate2>278</mfRate2></InventoryBlock>
  </InventoryBlocks>
  <mfMarketCode>OPRO</mfMarketCode>
  <mfSourceCode>OTA</mfSourceCode>
  <mfCutoffDays>0</mfCutoffDays>
  <mfReservationType>DBLK</mfReservationType>
  <mfBookingStatus>DEF</mfBookingStatus>
  <mfCurrencyCode>MYR</mfCurrencyCode>
  <owner>ALL</owner>
  <AllotmentRateCodes><AllotmentRateCode rateType="ALLOTMENT" rateCode="OPRO15B" rateprimary="1"/></AllotmentRateCodes>
</InventoryBlockNotification>
`

// blockFiles writes the test block and, when inBlock, reservation 30081651 booked into it.
func blockFiles(t *testing.T, withReservation bool) []string {
	t.Helper()
	dir := t.TempDir()
	files := []string{filepath.Join(dir, "a.allotment.TST130626X.xml")}
	if err := os.WriteFile(files[0], []byte(testBlock), 0o644); err != nil {
		t.Fatal(err)
	}
	if withReservation {
		res := string(mustRead(t, filepath.Join(testdata, "samples", "reservation", "30081651.xml")))
		res = strings.Replace(res, "</RoomStay>", "<inventoryBlockCode>TST130626X</inventoryBlockCode></RoomStay>", 1)
		f := filepath.Join(dir, "b.reservation.30081651.xml")
		if err := os.WriteFile(f, []byte(res), 0o644); err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	return files
}

// TestPostBlock: profiles first (the guest of the block is not attached), then the block
// with search-then-create, then the reservation with the cloud block ID. A re-run makes no
// call; a fresh store finds the block by its code.
func TestPostBlock(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	dir := t.TempDir()
	files := blockFiles(t, true)
	st := openStore(t, filepath.Join(dir, "a", "store.db"))
	res, err := Post(ctx, files, postOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks == nil || *res.Blocks != (BlockCounts{Created: 1}) || cloud.blockCreates != 1 || res.Reservations.Created != 1 {
		t.Fatalf("blocks %+v, %d creates, reservations %+v; %v", res.Blocks, cloud.blockCreates, res.Reservations, errorsOf(res.Problems))
	}
	blockCloud, _, _ := st.DstID(ctx, store.EntityBlock, "TST130626X")
	group, _, _ := st.DstID(ctx, store.EntityProfile, "990001")
	if _, guest, _ := st.DstID(ctx, store.EntityProfile, "990002"); guest {
		t.Error("the block's guest profile was created")
	}
	body := cloud.blockBodies[0]
	for _, want := range []string{`"blockCode":"TST130626X"`, `"id":"` + group + `"`, `"blockProfileType":"Group"`, `"ownerCode":"ALL"`} {
		if !strings.Contains(body, want) {
			t.Errorf("block body lacks %s: %s", want, body)
		}
	}
	if strings.Contains(body, "mfNumberSold") || strings.Contains(body, "{{") || strings.Contains(body, "roomAllocation") {
		t.Errorf("block body: %s", body)
	}
	// The grid follows the create (putBlockAllocation), before the status change.
	if len(cloud.gridBodies) != 1 || !strings.Contains(cloud.gridBodies[0], `"allocation":"INITIAL"`) ||
		!strings.Contains(cloud.gridBodies[0], `"id":"`+blockCloud+`","idContext":"OPERA"`) || cloud.grids[blockCloud]["SUAK"]["2026-06-14"] != 3 {
		t.Errorf("grid %v after %v", cloud.grids[blockCloud], cloud.gridBodies)
	}
	if !strings.Contains(cloud.resBodies[0], `"reservationBlock":{"blockIdList":[{"id":"`+blockCloud+`","type":"Block"}]}`) {
		t.Errorf("reservation without its block %s: %.300s", blockCloud, cloud.resBodies[0])
	}

	if cloud.blockStatus[blockCloud] != "DEF" || len(cloud.statusBodies) != 1 ||
		!strings.Contains(cloud.statusBodies[0], `"currentBlockStatus":"INQ"`) || !strings.Contains(cloud.statusBodies[0], `"newBlockStatus":"DEF"`) {
		t.Errorf("status %s after %v", cloud.blockStatus[blockCloud], cloud.statusBodies)
	}
	if !strings.Contains(body, `"ownership":"Block"`) || !strings.Contains(body, `"primary":true`) || !strings.Contains(body, `"code":"INQ"`) {
		t.Errorf("block body: %s", body)
	}

	finds := cloud.blockFinds
	again, _ := Post(ctx, files, postOptions(t, st, cloud))
	if *again.Blocks != (BlockCounts{Skipped: 1}) || cloud.blockCreates != 1 || cloud.blockFinds != finds || len(cloud.statusBodies) != 1 || len(cloud.gridBodies) != 1 {
		t.Errorf("re-run %+v, %d creates, %d new finds", again.Blocks, cloud.blockCreates, cloud.blockFinds-finds)
	}
	fresh := openStore(t, filepath.Join(dir, "b", "store.db"))
	lost, _ := Post(ctx, files, postOptions(t, fresh, cloud))
	// The matched block already holds its grid (read back first), so nothing is sent again.
	if *lost.Blocks != (BlockCounts{Matched: 1}) || cloud.blockCreates != 1 || lost.Reservations.Matched != 1 || len(cloud.statusBodies) != 1 || len(cloud.gridBodies) != 1 {
		t.Errorf("fresh store %+v %+v, %d creates", lost.Blocks, lost.Reservations, cloud.blockCreates)
	}
}

// TestPostBlockLostAnswer: a create whose answer is lost is found by code, not sent again.
func TestPostBlockLostAnswer(t *testing.T) {
	cloud := newFakeCloud()
	cloud.blockErr = func(int) (error, bool) { return errors.New("context deadline exceeded"), true }
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(context.Background(), blockFiles(t, false), postOptions(t, st, cloud))
	if *res.Blocks != (BlockCounts{Created: 1}) || cloud.blockCreates != 1 || len(cloud.blocks) != 1 {
		t.Errorf("%+v, %d creates, %d blocks", res.Blocks, cloud.blockCreates, len(cloud.blocks))
	}
}

// TestPostBlockRejectedReservationWaits: a refused block fails; the reservation in it is
// posted without the block, and its block link waits (decisions.md 2026-10-22).
func TestPostBlockRejectedReservationWaits(t *testing.T) {
	cloud := newFakeCloud()
	cloud.blockErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "postBlock", Status: 400, Detail: "Invalid block status"}, false
	}
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(context.Background(), blockFiles(t, true), postOptions(t, st, cloud))
	if *res.Blocks != (BlockCounts{Failed: 1}) || res.Reservations != (ResCounts{Created: 1}) || res.BlockLinks == nil || *res.BlockLinks != (BlockLinkCounts{Waiting: 1}) || cloud.resCreates != 1 || !hasProblem(res.Problems, "linked once the block is posted") ||
		strings.Contains(cloud.resBodies[0], "reservationBlock") {
		t.Errorf("%+v %+v, %d reservation creates; %v", res.Blocks, res.Reservations, cloud.resCreates, res.Problems)
	}
}

// TestPostBlockPast: a block that ended before the business date is not posted.
func TestPostBlockPast(t *testing.T) {
	cloud := newFakeCloud()
	o := postOptions(t, openStore(t, filepath.Join(t.TempDir(), "store.db")), cloud)
	o.Block.BusinessDate = "2026-06-15"
	res, _ := Post(context.Background(), blockFiles(t, false), o)
	if *res.Blocks != (BlockCounts{Past: 1}) || cloud.blockCreates+cloud.blockFinds != 0 || !hasProblem(res.Problems, "before the business date") {
		t.Errorf("%+v, %d creates %d finds", res.Blocks, cloud.blockCreates, cloud.blockFinds)
	}
}

// TestPlanBlock: the dry run plans the block between the profiles and the reservation, which
// carries {{block:<code>}}.
func TestPlanBlock(t *testing.T) {
	o := postOptions(t, nil, nil)
	plan, err := BuildPlan(context.Background(), blockFiles(t, true), Options{CreateEmbedded: true, Profile: o.Profile, Reservation: o.Reservation, Block: o.Block, Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	var ops, blockOps []string
	for _, r := range plan.Requests {
		ops = append(ops, r.Entity)
		if r.Entity == store.EntityBlock {
			blockOps = append(blockOps, r.Operation)
		}
		if r.Operation == "putBlockStatus" && !strings.Contains(mustJSON(t, r.Body), `"newBlockStatus":"DEF"`) {
			t.Errorf("status request %s", mustJSON(t, r.Body))
		}
	}
	got := strings.Join(ops, ",")
	if !strings.Contains(got, "profile,block,block,block,reservation") || strings.Join(blockOps, ",") != "postBlock,putBlockAllocation,putBlockStatus" ||
		plan.Blocks == nil || *plan.Blocks != (Counts{Planned: 1}) {
		t.Fatalf("order %s, blocks %+v; %v", got, plan.Blocks, plan.Problems)
	}
	for _, r := range plan.Requests {
		if r.Entity == store.EntityReservation && r.Operation == "postReservation" {
			if raw := mustJSON(t, r.Body); !strings.Contains(raw, "{{block:TST130626X}}") {
				t.Errorf("planned reservation without the block placeholder: %.300s", raw)
			}
		}
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestPostBlockStatusLost: a status change whose answer is lost is read back on the next run
// and not sent again; the reservation is posted without the block and linked once the block
// has its V5 status.
func TestPostBlockStatusLost(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.statusErr = func(int) (error, bool) { return errors.New("context deadline exceeded"), true }
	files := blockFiles(t, true)
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	if *res.Blocks != (BlockCounts{Unfinished: 1}) || res.Reservations != (ResCounts{Created: 1}) || res.BlockLinks == nil || *res.BlockLinks != (BlockLinkCounts{Waiting: 1}) || cloud.resCreates != 1 {
		t.Fatalf("lost status answer: %+v %+v, %d reservation creates", res.Blocks, res.Reservations, cloud.resCreates)
	}
	cloud.statusErr = nil
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	if *res.Blocks != (BlockCounts{Skipped: 1}) || res.Reservations.Skipped != 1 || *res.BlockLinks != (BlockLinkCounts{Created: 1}) || len(cloud.statusBodies) != 1 {
		t.Errorf("after lost answer: %+v %+v, %d status calls", res.Blocks, res.Reservations, len(cloud.statusBodies))
	}
}

// TestPostBlockStatusRefused: a refused status change fails the block; its reservation is
// posted without it and the link waits.
func TestPostBlockStatusRefused(t *testing.T) {
	cloud := newFakeCloud()
	cloud.statusErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "putBlockStatus", Status: 400, Detail: "status change not allowed"}, false
	}
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(context.Background(), blockFiles(t, true), postOptions(t, st, cloud))
	j, _, _ := st.Get(context.Background(), store.EntityBlock, "TST130626X", store.StepBlockStatus)
	if *res.Blocks != (BlockCounts{Failed: 1}) || res.Reservations != (ResCounts{Created: 1}) || res.BlockLinks == nil || *res.BlockLinks != (BlockLinkCounts{Waiting: 1}) || j.Status != store.Failed {
		t.Errorf("%+v %+v job %+v", res.Blocks, res.Reservations, j)
	}
}

// TestPostBlockGridShortfall: the house lacks rooms on one night, so the grid is not sent,
// the block stays in its start status and its reservation is posted without it; once rooms
// are free a re-run sends the grid, then the status change, then links the reservation.
func TestPostBlockGridShortfall(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.free = map[string]int{"SUAK": 2}
	files := blockFiles(t, true)
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	j, _, _ := st.Get(ctx, store.EntityBlock, "TST130626X", store.StepBlockGrid)
	if *res.Blocks != (BlockCounts{Waiting: 1}) || res.Reservations != (ResCounts{Created: 1}) || res.BlockLinks == nil || *res.BlockLinks != (BlockLinkCounts{Waiting: 1}) || len(cloud.gridBodies) != 0 ||
		len(cloud.statusBodies) != 0 || j.Status != store.Waiting || !hasProblem(res.Problems, "2026-06-13 SUAK: needs 3, 2 available") {
		t.Fatalf("%+v %+v, %d grids, %d status, job %+v; %v", res.Blocks, res.Reservations, len(cloud.gridBodies), len(cloud.statusBodies), j, res.Problems)
	}
	cloud.free = nil
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	if *res.Blocks != (BlockCounts{Skipped: 1}) || res.Reservations.Skipped != 1 || *res.BlockLinks != (BlockLinkCounts{Created: 1}) || len(cloud.gridBodies) != 1 || len(cloud.statusBodies) != 1 || cloud.blockCreates != 1 {
		t.Errorf("after rooms freed: %+v %+v, %d grids, %d status; %v", res.Blocks, res.Reservations, len(cloud.gridBodies), len(cloud.statusBodies), res.Problems)
	}
}

// TestPostBlockGridNotStored: OHIP answers success but the block holds no rooms (as UAT did):
// the read-back fails the block, and its reservation is posted without it (link waiting).
func TestPostBlockGridNotStored(t *testing.T) {
	cloud := newFakeCloud()
	cloud.gridDrop = true
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(context.Background(), blockFiles(t, true), postOptions(t, st, cloud))
	j, _, _ := st.Get(context.Background(), store.EntityBlock, "TST130626X", store.StepBlockGrid)
	if *res.Blocks != (BlockCounts{Failed: 1}) || res.Reservations != (ResCounts{Created: 1}) || res.BlockLinks == nil || *res.BlockLinks != (BlockLinkCounts{Waiting: 1}) || j.Status != store.Failed ||
		len(cloud.statusBodies) != 0 || !hasProblem(res.Problems, "accepted by OHIP but the block holds other rooms") {
		t.Errorf("%+v %+v job %+v; %v", res.Blocks, res.Reservations, j, res.Problems)
	}
}

// TestPostBlockGridRatesNotStored (phase 36c): OHIP answers success and stores the rooms but
// drops the grid rates (as UAT did with rates inside INITIAL): the rate read-back fails the
// block instead of passing it.
func TestPostBlockGridRatesNotStored(t *testing.T) {
	cloud := newFakeCloud()
	cloud.rateDrop = true
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(context.Background(), blockFiles(t, true), postOptions(t, st, cloud))
	j, _, _ := st.Get(context.Background(), store.EntityBlock, "TST130626X", store.StepBlockGrid)
	if *res.Blocks != (BlockCounts{Failed: 1}) || j.Status != store.Failed || len(cloud.statusBodies) != 0 ||
		!hasProblem(res.Problems, "grid rates accepted by OHIP but the block holds other rates") {
		t.Errorf("%+v job %+v; %v", res.Blocks, j, res.Problems)
	}
	if len(cloud.gridBodies) != 1 || !strings.Contains(cloud.gridBodies[0], `"allocation":"RATES"`) {
		t.Errorf("grid bodies %v", cloud.gridBodies)
	}
}

// TestPostBlockGridLost: a grid whose answer is lost is read back on the next run and not
// sent again.
func TestPostBlockGridLost(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.gridErr = func(int) (error, bool) { return errors.New("context deadline exceeded"), true }
	files := blockFiles(t, true)
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	if *res.Blocks != (BlockCounts{Unfinished: 1}) || res.Reservations != (ResCounts{Created: 1}) || res.BlockLinks == nil || *res.BlockLinks != (BlockLinkCounts{Waiting: 1}) {
		t.Fatalf("lost grid answer: %+v %+v", res.Blocks, res.Reservations)
	}
	cloud.gridErr = nil
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	if *res.Blocks != (BlockCounts{Skipped: 1}) || res.Reservations.Skipped != 1 || *res.BlockLinks != (BlockLinkCounts{Created: 1}) || len(cloud.gridBodies) != 1 {
		t.Errorf("after lost answer: %+v %+v, %d grid calls", res.Blocks, res.Reservations, len(cloud.gridBodies))
	}
}

// TestPostBlockGridOldStore: a block created and made definite before the grid step (no grid
// job) does not get its grid on the next run: past the start status OPERA Cloud stores the
// rooms but refuses reservations on them, so the block fails with the reason.
func TestPostBlockGridOldStore(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	files := blockFiles(t, false)
	path := filepath.Join(t.TempDir(), "store.db")
	st := openStore(t, path)
	Post(ctx, files, postOptions(t, st, cloud))
	id, _, _ := st.DstID(ctx, store.EntityBlock, "TST130626X")
	delete(cloud.grids, id)
	cloud.gridBodies = nil
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM jobs WHERE step = ?`, store.StepBlockGrid); err != nil {
		t.Fatal(err)
	}
	db.Close()
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	if *res.Blocks != (BlockCounts{Failed: 1}) || len(cloud.gridBodies) != 0 || cloud.blockCreates != 1 || !hasProblem(res.Problems, "already past its start status") {
		t.Errorf("%+v, %d grids, %d creates; %v", res.Blocks, len(cloud.gridBodies), cloud.blockCreates, res.Problems)
	}
}
