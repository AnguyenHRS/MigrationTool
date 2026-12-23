package orchestrator

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// blockUpdateFake keeps each cloud block's header and dates as OPERA does; its helpers run
// with fakeCloud.mu held.
type blockUpdateFake struct {
	items       map[string]transform.BlockItem
	start, end  map[string]string
	puts        []string // every putBlock body
	shifts      []string // every putBlockShift body
	keepName    bool     // accept putBlock but keep the old block name
	refuseShift bool     // like UAT with active reservations: BLK11043
	// refuseLinked: BLK11043 while a reservation of the fake is in the block (phase 19f).
	refuseLinked bool
	extraRes     []ohip.BlockReservation // listed in the block, not held by the fake
	searches     int                     // getHotelReservations by block
	// Phase 59j: lengths holds every putBlock timeSpan body; pickup the rooms reservations
	// picked up (cloud ID -> room type -> night); actual the "<night> <room type>" sent as
	// ACTUAL; refuseLength refuses every date change (HTTP 400); gridReads counts BlockGrid.
	lengths      []string
	pickup       map[string]map[string]map[string]int
	actual       []string
	refuseLength bool
	gridReads    int
	// keepRates: the shift keeps the rates (phase 59l; OPERA sets them to 0, UAT 2026-12-11).
	keepRates bool
	// Phase 61c: refuseInitial refuses INITIAL past INQ (BLK00062, UAT 2026-12-22), and ACTUAL
	// alone then opens a night; initialZero holds those nights ("<night> <room type>"), whose
	// Initial grid stays 0 (UAT 173629).
	refuseInitial bool
	initialZero   map[string]bool
}

func (b *blockUpdateFake) setBlock(id string, item transform.BlockItem) {
	if b.items == nil {
		b.items, b.start, b.end = map[string]transform.BlockItem{}, map[string]string{}, map[string]string{}
	}
	b.items[id] = item
	b.start[id], b.end[id] = item.BlockDetails.TimeSpan.StartDate, item.BlockDetails.TimeSpan.EndDate
}

func (f *fakeCloud) ReadBlock(_ context.Context, id string) (*ohip.BlockRead, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	it, ok := f.blkUpd.items[id]
	if !ok {
		return nil, nil
	}
	d, r := it.BlockDetails, it.ReservationDetails
	out := &ohip.BlockRead{Code: d.BlockCode, Name: d.BlockName, Start: f.blkUpd.start[id], End: f.blkUpd.end[id], Status: f.blockStatus[id],
		Currency: d.CurrencyCode, CutOffDays: r.CutOffDays, InventoryControl: r.InventoryControl}
	if d.MarketCode != nil {
		out.Market = d.MarketCode.MarketCode
	}
	if d.SourceOfSale != nil {
		out.Source = d.SourceOfSale.SourceCode.SourceCode
	}
	if d.ReservationType != nil {
		out.ReservationType = d.ReservationType.ReservationType
	}
	for _, rp := range r.RatePlanCode {
		out.RatePlans = append(out.RatePlans, rp.RatePlanCode)
	}
	return out, nil
}

func (f *fakeCloud) UpdateBlock(_ context.Context, id string, body []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	var ts transform.BlockLengthBody
	if err := json.Unmarshal(body, &ts); err == nil && len(ts.Blocks) == 1 && ts.Blocks[0].BlockDetails.TimeSpan.EndDate != "" {
		return f.changeLength(id, string(body), ts.Blocks[0])
	}
	f.blkUpd.puts = append(f.blkUpd.puts, string(body))
	var b transform.BlockChangeBody
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	if len(b.Blocks) != 1 || len(b.Blocks[0].BlockIDList) != 1 || b.Blocks[0].BlockIDList[0].ID != id {
		return &ohip.HTTPError{Op: "putBlock", Status: 400, Detail: "block id"}
	}
	it := f.blkUpd.items[id]
	c := b.Blocks[0]
	if !f.blkUpd.keepName {
		it.BlockDetails.BlockName = c.BlockDetails.BlockName
	}
	it.BlockDetails.MarketCode, it.BlockDetails.SourceOfSale = c.BlockDetails.MarketCode, c.BlockDetails.SourceOfSale
	it.ReservationDetails = c.ReservationDetails
	f.blkUpd.items[id] = it
	return nil
}

// changeLength is putBlock with timeSpan, like OPERA on UAT (decisions.md 2026-12-10): a night
// the block loses that holds rooms or a pickup is refused with BLK01215; a longer block gets
// its new nights empty.
func (f *fakeCloud) changeLength(id, body string, it transform.BlockLengthItem) error {
	f.blkUpd.lengths = append(f.blkUpd.lengths, body)
	if len(it.BlockIDList) != 1 || it.BlockIDList[0].ID != id {
		return &ohip.HTTPError{Op: "putBlock", Status: 400, Detail: "block id"}
	}
	blk01215 := &ohip.HTTPError{Op: "putBlock", Status: 400, Detail: "This date change will require moving room inventory. Please use Shift Block Dates to change the block dates.; BLK01215"}
	if f.blkUpd.refuseLength {
		return blk01215
	}
	end := it.BlockDetails.TimeSpan.EndDate
	for _, g := range []map[string]map[string]int{f.grids[id], f.blkUpd.pickup[id]} {
		for _, nights := range g {
			for n, rooms := range nights {
				if n >= end && n < f.blkUpd.end[id] && rooms > 0 {
					return blk01215
				}
			}
		}
	}
	for _, nights := range f.grids[id] {
		for n := range nights {
			if n >= end {
				delete(nights, n)
			}
		}
	}
	f.blkUpd.start[id], f.blkUpd.end[id] = it.BlockDetails.TimeSpan.StartDate, end
	return nil
}

// ShiftBlock moves the dates and the grid, like OPERA's shift (same length), and sets every rate
// of the block to 0 (UAT 168370 DEF, 168372 INQ: decisions.md 2026-12-11).
func (f *fakeCloud) ShiftBlock(_ context.Context, id string, body []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.blkUpd.shifts = append(f.blkUpd.shifts, string(body))
	if f.blkUpd.refuseShift || (f.blkUpd.refuseLinked && f.linkedToBlock(id)) {
		return &ohip.HTTPError{Op: "putBlockShift", Status: 400, Detail: "Block contains active reservations. Cannot be moved.; BLK11043"}
	}
	var b transform.BlockShiftBody
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	old, _ := time.Parse(time.DateOnly, f.blkUpd.start[id])
	nw, err := time.Parse(time.DateOnly, b.Criteria.NewStartDate)
	if err != nil {
		return &ohip.HTTPError{Op: "putBlockShift", Status: 400, Detail: "date"}
	}
	shift := func(d string) string {
		t, _ := time.Parse(time.DateOnly, d)
		return t.Add(nw.Sub(old)).Format(time.DateOnly)
	}
	f.blkUpd.start[id], f.blkUpd.end[id] = shift(f.blkUpd.start[id]), shift(f.blkUpd.end[id])
	for rt, g := range f.grids[id] {
		moved := map[string]int{}
		for n, rooms := range g {
			moved[shift(n)] = rooms
		}
		f.grids[id][rt] = moved
	}
	if f.blkUpd.keepRates {
		for rt, g := range f.rates[id] {
			moved := map[string]ohip.BlockRate{}
			for n, r := range g {
				moved[shift(n)] = r
			}
			f.rates[id][rt] = moved
		}
		return nil
	}
	delete(f.rates, id) // read as 0 on every night
	return nil
}

// blockEdit writes the test block with edit applied, in a new folder.
func blockEdit(t *testing.T, edit func(string) string) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "a.allotment.TST130626X.xml")
	if err := os.WriteFile(f, []byte(edit(testBlock)), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

// blockUpdateRun posts the test block (status DEF after the create) and returns the options
// with updates on and the block's cloud ID.
func blockUpdateRun(t *testing.T) (context.Context, *store.Store, *fakeCloud, PostOptions, string) {
	t.Helper()
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	opt := postOptions(t, st, cloud)
	res, err := Post(ctx, blockFiles(t, false), opt)
	if err != nil || res.Blocks == nil || res.Blocks.Created != 1 {
		t.Fatalf("create: %v %+v %v", err, res.Blocks, errorsOf(res.Problems))
	}
	id, _, _ := st.DstID(ctx, store.EntityBlock, "TST130626X")
	opt.UpdateChanged = true
	return ctx, st, cloud, opt, id
}

func renamed(s string) string {
	s = strings.Replace(s, "<inventoryBlockName>Test Group</inventoryBlockName>", "<inventoryBlockName>Test Group B</inventoryBlockName>", 1)
	return strings.Replace(s, "<mfCutoffDays>0</mfCutoffDays>", "<mfCutoffDays>2</mfCutoffDays>", 1)
}

// TestPostBlockVersionSeeded: the create records the version; the same block in another file
// sends nothing.
func TestPostBlockVersionSeeded(t *testing.T) {
	ctx, st, cloud, opt, _ := blockUpdateRun(t)
	if u, ok, _ := st.Get(ctx, store.EntityBlock, "TST130626X", store.StepUpdate); !ok || u.Status != store.Done {
		t.Fatalf("version job %+v", u)
	}
	same := blockEdit(t, func(s string) string { return strings.Replace(s, "<owner>ALL</owner>", "<owner>ALL</owner> ", 1) })
	res, err := Post(ctx, []string{same}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 0 || len(cloud.blkUpd.puts) != 0 {
		t.Errorf("counts %+v puts %v", res.Blocks, cloud.blkUpd.puts)
	}
}

// TestPostBlockUpdated: acceptance check of phase 19e. Header fields go by putBlock with the
// block id and without profiles, owners or status; the grid and status are unchanged, so
// nothing else is sent; the read-back matches; a re-post sends nothing.
func TestPostBlockUpdated(t *testing.T) {
	ctx, _, cloud, opt, id := blockUpdateRun(t)
	grids, statuses := len(cloud.gridBodies), len(cloud.statusBodies)
	v2 := blockEdit(t, renamed)
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 1 || res.Blocks.Failed+res.Blocks.Unfinished != 0 {
		t.Fatalf("counts %+v %v", res.Blocks, errorsOf(res.Problems))
	}
	put := cloud.blkUpd.puts[0]
	for _, want := range []string{`"blockName":"Test Group B"`, `"cutOffDays":2`, `"blockIdList":[{"id":"` + id + `","idContext":"OPERA","type":"Block"}]`, `"markAsRecentlyAccessed":false`} {
		if !strings.Contains(put, want) {
			t.Errorf("putBlock lacks %s: %s", want, put)
		}
	}
	for _, not := range []string{"blockProfiles", "blockOwners", "blockStatus", "timeSpan"} {
		if strings.Contains(put, not) {
			t.Errorf("putBlock sends %s: %s", not, put)
		}
	}
	if len(cloud.gridBodies) != grids || len(cloud.statusBodies) != statuses || len(cloud.blkUpd.shifts) != 0 || len(cloud.blkUpd.lengths) != 0 {
		t.Errorf("grid %d status %d shifts %d sent", len(cloud.gridBodies)-grids, len(cloud.statusBodies)-statuses, len(cloud.blkUpd.shifts))
	}
	if res, _ = Post(ctx, []string{v2}, opt); res.Blocks.Skipped != 1 || len(cloud.blkUpd.puts) != 1 {
		t.Errorf("re-post %+v puts %d", res.Blocks, len(cloud.blkUpd.puts))
	}
}

// shifted2 moves the test block's start and grid two days later (2026-06-15..17).
func shifted2(s string) string {
	s = strings.Replace(s, "<startTime>2026-06-13</startTime>", "<startTime>2026-06-15</startTime>", 1)
	s = strings.Replace(s, "<mfInventoryDate>2026-06-14</mfInventoryDate>", "<mfInventoryDate>2026-06-16</mfInventoryDate>", 1)
	return strings.Replace(s, "<mfInventoryDate>2026-06-13</mfInventoryDate>", "<mfInventoryDate>2026-06-15</mfInventoryDate>", 1)
}

// ratesOnlyBody is the putBlockAllocation of phase 59l for the shifted test block: RATES only.
func ratesOnlyBody(id string) string {
	night := func(d string) string {
		return `{"end":"` + d + `","inventory":{"forceOverbook":false},"rate":{"onePerson":253.0,"twoPerson":278.0},"start":"` + d + `"}`
	}
	return `{"criteria":{"allocationRoomTypes":[{"allocationGridDates":[{"allocation":"RATES","roomAllocationInfo":[` + night("2026-06-15") + "," + night("2026-06-16") +
		`]}],"roomType":"SUAK"}],"blockId":{"id":"` + id + `","idContext":"OPERA","type":"Block"},"genericRoomType":false,"hotelId":"AJM"}}`
}

// TestPostBlockShifted: acceptance check of phase 59l (decisions.md 2026-12-11). The V5 start
// moved by two days on a DEF block, past its start status: putBlockShift moves the block and
// its rooms but sets its rates to 0 (as OPERA on UAT), so the V5 rates of its nights are sent
// once with the RATES group only (no rooms, no ACTUAL), then read back; a re-post sends nothing.
func TestPostBlockShifted(t *testing.T) {
	ctx, st, cloud, opt, id := blockUpdateRun(t)
	grids := len(cloud.gridBodies)
	v2 := blockEdit(t, shifted2)
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 1 || len(cloud.blkUpd.shifts) != 1 || !strings.Contains(cloud.blkUpd.shifts[0], `"newStartDate":"2026-06-15"`) {
		t.Fatalf("counts %+v shifts %v %v", res.Blocks, cloud.blkUpd.shifts, errorsOf(res.Problems))
	}
	if !strings.Contains(cloud.blkUpd.shifts[0], `"overrideEventsProcessingWarnings":false`) || cloud.blkUpd.start[id] != "2026-06-15" || cloud.blkUpd.end[id] != "2026-06-17" {
		t.Errorf("shift %s dates %s..%s", cloud.blkUpd.shifts[0], cloud.blkUpd.start[id], cloud.blkUpd.end[id])
	}
	sent := newBodies(cloud, grids)
	if len(sent) != 1 || sent[0] != ratesOnlyBody(id) {
		t.Errorf("grid bodies %v\nwant %s", sent, ratesOnlyBody(id))
	}
	if r := cloud.rates[id]["SUAK"]; r["2026-06-15"] != (ohip.BlockRate{253, 278}) || r["2026-06-16"] != (ohip.BlockRate{253, 278}) || cloud.grids[id]["SUAK"]["2026-06-15"] != 3 {
		t.Errorf("rates %v grid %v", cloud.rates[id], cloud.grids[id])
	}
	if len(cloud.blkUpd.actual) != 0 || hasProblem(res.Problems, "set the grid in OPERA Cloud") {
		t.Errorf("actual %v problems %+v", cloud.blkUpd.actual, res.Problems)
	}
	if j, ok, _ := st.Get(ctx, store.EntityBlock, "TST130626X", store.StepBlockRates); !ok || j.Status != store.Done || j.DstID != id {
		t.Errorf("rates job %+v", j)
	}
	if res, _ = Post(ctx, []string{v2}, opt); res.Blocks.Skipped != 1 || len(cloud.gridBodies) != grids+1 || len(cloud.blkUpd.shifts) != 1 {
		t.Errorf("re-post %+v grids %d shifts %d", res.Blocks, len(cloud.gridBodies)-grids, len(cloud.blkUpd.shifts))
	}
}

// TestPostBlockShiftRatesKept: a shift that keeps the rates (not what OPERA does, 2026-12-11)
// sends no rates call: only the nights whose rates differ are sent.
func TestPostBlockShiftRatesKept(t *testing.T) {
	ctx, _, cloud, opt, _ := blockUpdateRun(t)
	cloud.blkUpd.keepRates = true
	grids := len(cloud.gridBodies)
	res, err := Post(ctx, []string{blockEdit(t, shifted2)}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 1 || len(cloud.blkUpd.shifts) != 1 || len(cloud.gridBodies) != grids {
		t.Errorf("counts %+v shifts %d grid bodies %v %v", res.Blocks, len(cloud.blkUpd.shifts), newBodies(cloud, grids), errorsOf(res.Problems))
	}
}

// TestPostBlockShiftRatesRefused: OPERA refuses the rates sent again after the shift: a warning
// names the block and OPERA's message, the grid step's warning lists the rates, the rest of the
// update is sent, and the rates job stays failed. The next post of the same file (user,
// 2026-12-11: retried as a refused length change) reopens the update and sends the rates without
// a new shift; the one after sends nothing.
func TestPostBlockShiftRatesRefused(t *testing.T) {
	ctx, st, cloud, opt, id := blockUpdateRun(t)
	grids := len(cloud.gridBodies)
	cloud.gridErr = func(n int) (error, bool) {
		if n == grids+1 {
			return &ohip.HTTPError{Op: "putBlockAllocation", Status: 400, Detail: "rates refused"}, false
		}
		return nil, false
	}
	v2 := blockEdit(t, func(s string) string { return renamed(shifted2(s)) })
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 1 || cloud.blkUpd.start[id] != "2026-06-15" || len(cloud.gridBodies) != grids+1 ||
		!hasProblem(res.Problems, "block TST130626X ("+id+"): OPERA Cloud set the rates to 0 when it shifted the block and refused the V5 rates sent again: putBlockAllocation: HTTP 400") ||
		!hasProblem(res.Problems, "set the grid in OPERA Cloud (2026-06-15 SUAK 1-person rate: 0, grid 253") {
		t.Fatalf("counts %+v start %s grids %d problems %+v", res.Blocks, cloud.blkUpd.start[id], len(cloud.gridBodies)-grids, res.Problems)
	}
	if len(cloud.blkUpd.puts) != 1 || !strings.Contains(cloud.blkUpd.puts[0], `"blockName":"Test Group B"`) {
		t.Errorf("header puts %v", cloud.blkUpd.puts)
	}
	if j, ok, _ := st.Get(ctx, store.EntityBlock, "TST130626X", store.StepBlockRates); !ok || j.Status != store.Failed || !strings.Contains(j.LastError, "rates refused") {
		t.Fatalf("rates job %+v", j)
	}
	cloud.gridErr = nil
	res, err = Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	sent := newBodies(cloud, grids+1)
	if res.Blocks.Updated != 1 || len(cloud.blkUpd.shifts) != 1 || len(sent) != 1 || sent[0] != ratesOnlyBody(id) ||
		!hasProblem(res.Problems, "the V5 rates were not sent (refused on an earlier post)") {
		t.Fatalf("second post %+v shifts %d grid bodies %v problems %+v", res.Blocks, len(cloud.blkUpd.shifts), sent, res.Problems)
	}
	if j, _, _ := st.Get(ctx, store.EntityBlock, "TST130626X", store.StepBlockRates); j.Status != store.Done || j.DstID != id {
		t.Errorf("rates job after the retry %+v", j)
	}
	if res, _ = Post(ctx, []string{v2}, opt); res.Blocks.Skipped != 1 || len(cloud.gridBodies) != grids+2 {
		t.Errorf("third post %+v grids %d", res.Blocks, len(cloud.gridBodies)-grids)
	}
}

// TestPostBlockShiftedStartStatus: in its start status (INQ) the shifted block gets the whole V5
// grid from the grid step (19e), rates included, and no separate rates call.
func TestPostBlockShiftedStartStatus(t *testing.T) {
	ctx, _, cloud, opt, id := blockUpdateRun(t)
	cloud.blockStatus[id] = "INQ"
	grids := len(cloud.gridBodies)
	res, err := Post(ctx, []string{blockEdit(t, shifted2)}, opt)
	if err != nil {
		t.Fatal(err)
	}
	sent := newBodies(cloud, grids)
	if res.Blocks.Updated != 1 || len(sent) != 1 || !strings.Contains(sent[0], `"allocation":"INITIAL"`) || !strings.Contains(sent[0], `"allocation":"RATES"`) {
		t.Fatalf("counts %+v grid bodies %v %v", res.Blocks, sent, errorsOf(res.Problems))
	}
	if r := cloud.rates[id]["SUAK"]; r["2026-06-15"] != (ohip.BlockRate{253, 278}) || r["2026-06-16"] != (ohip.BlockRate{253, 278}) {
		t.Errorf("rates %v", cloud.rates[id])
	}
}

// TestPostBlockGridPastStartStatus: the V5 grid changed but the block is DEF, past its start
// status: the grid is not sent (warning), the rest of the update is done.
func TestPostBlockGridPastStartStatus(t *testing.T) {
	ctx, _, cloud, opt, _ := blockUpdateRun(t)
	grids := len(cloud.gridBodies)
	v2 := blockEdit(t, func(s string) string {
		return strings.Replace(renamed(s), "<numberToBlock>3</numberToBlock>", "<numberToBlock>4</numberToBlock>", 1)
	})
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 1 || len(cloud.gridBodies) != grids || !hasProblem(res.Problems, "set the grid in OPERA Cloud") {
		t.Errorf("counts %+v grids %d problems %+v", res.Blocks, len(cloud.gridBodies)-grids, res.Problems)
	}
}

// rate14 changes the V5 rates of the test block's night 2026-06-14 to 300/320 (rooms unchanged).
func rate14(s string) string {
	return strings.Replace(s, "<mfInventoryDate>2026-06-14</mfInventoryDate><mfNumberSold>3</mfNumberSold><mfRate1>253</mfRate1><mfRate2>278</mfRate2>",
		"<mfInventoryDate>2026-06-14</mfInventoryDate><mfNumberSold>3</mfNumberSold><mfRate1>300</mfRate1><mfRate2>320</mfRate2>", 1)
}

// rate14Body is the RATES-only putBlockAllocation of rate14 (phase 59m).
const rate14Body = `{"criteria":{"allocationRoomTypes":[{"allocationGridDates":[{"allocation":"RATES","roomAllocationInfo":[` +
	`{"end":"2026-06-14","inventory":{"forceOverbook":false},"rate":{"onePerson":300.0,"twoPerson":320.0},"start":"2026-06-14"}]}],"roomType":"SUAK"}],` +
	`"blockId":{"id":"ID","idContext":"OPERA","type":"Block"},"genericRoomType":false,"hotelId":"AJM"}}`

// TestPostBlockRatesPastStartStatus: acceptance check of phase 59m (user, 2026-12-11; UAT 168573).
// A V5 rate change on a DEF block that does not move: the night whose rates differ is sent once
// with the RATES group only (no rooms, no ACTUAL), read back, no "set the grid" warning and no
// pickup warning (nothing picked up); a re-post sends nothing.
func TestPostBlockRatesPastStartStatus(t *testing.T) {
	ctx, st, cloud, opt, id := blockUpdateRun(t)
	grids := len(cloud.gridBodies)
	v2 := blockEdit(t, rate14)
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	sent := newBodies(cloud, grids)
	if res.Blocks.Updated != 1 || len(sent) != 1 || sent[0] != strings.Replace(rate14Body, `"ID"`, `"`+id+`"`, 1) || len(cloud.blkUpd.shifts) != 0 {
		t.Fatalf("counts %+v grid bodies %v shifts %v %v", res.Blocks, sent, cloud.blkUpd.shifts, errorsOf(res.Problems))
	}
	if r := cloud.rates[id]["SUAK"]; r["2026-06-14"] != (ohip.BlockRate{300, 320}) || r["2026-06-13"] != (ohip.BlockRate{253, 278}) || cloud.grids[id]["SUAK"]["2026-06-14"] != 3 {
		t.Errorf("rates %v grid %v", cloud.rates[id], cloud.grids[id])
	}
	if len(cloud.blkUpd.actual) != 0 || hasProblem(res.Problems, "set the grid in OPERA Cloud") || hasProblem(res.Problems, "picked up") {
		t.Errorf("actual %v problems %+v", cloud.blkUpd.actual, res.Problems)
	}
	if j, ok, _ := st.Get(ctx, store.EntityBlock, "TST130626X", store.StepBlockRates); !ok || j.Status != store.Done || j.DstID != id {
		t.Errorf("rates job %+v", j)
	}
	if res, _ = Post(ctx, []string{v2}, opt); res.Blocks.Skipped != 1 || len(cloud.gridBodies) != grids+1 {
		t.Errorf("re-post %+v grids %d", res.Blocks, len(cloud.gridBodies)-grids)
	}
}

// TestPostBlockRatesUnchangedPastStartStatus: a header change on a DEF block whose V5 rates the
// block holds sends no rates call and records no rates job.
func TestPostBlockRatesUnchangedPastStartStatus(t *testing.T) {
	ctx, st, cloud, opt, _ := blockUpdateRun(t)
	grids := len(cloud.gridBodies)
	res, err := Post(ctx, []string{blockEdit(t, renamed)}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 1 || len(cloud.gridBodies) != grids {
		t.Errorf("counts %+v grid bodies %v", res.Blocks, newBodies(cloud, grids))
	}
	if j, ok, _ := st.Get(ctx, store.EntityBlock, "TST130626X", store.StepBlockRates); ok {
		t.Errorf("rates job %+v", j)
	}
}

// TestPostBlockRatesPickedUp: the night whose V5 rates changed holds a picked-up reservation:
// the rates are still sent (user, 2026-12-11) and a warning names the night, since OPERA keeps
// the reservation's own rate (UAT 1070003).
func TestPostBlockRatesPickedUp(t *testing.T) {
	ctx, _, cloud, opt, id := blockUpdateRun(t)
	cloud.blkUpd.pickup = map[string]map[string]map[string]int{id: {"SUAK": {"2026-06-13": 2, "2026-06-14": 1}}}
	grids := len(cloud.gridBodies)
	res, err := Post(ctx, []string{blockEdit(t, rate14)}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 1 || len(newBodies(cloud, grids)) != 1 || cloud.rates[id]["SUAK"]["2026-06-14"] != (ohip.BlockRate{300, 320}) {
		t.Fatalf("counts %+v grid bodies %v %v", res.Blocks, newBodies(cloud, grids), errorsOf(res.Problems))
	}
	if !hasProblem(res.Problems, "block TST130626X ("+id+"): V5 rates sent on nights with reservations picked up (2026-06-14 SUAK: 1); OPERA Cloud keeps the rate of those reservations") ||
		hasProblem(res.Problems, "2026-06-13 SUAK: 2") || hasProblem(res.Problems, "set the grid in OPERA Cloud") {
		t.Errorf("problems %+v", res.Problems)
	}
}

// TestPostBlockRatesRefusedPastStartStatus: OPERA refuses the V5 rate change: a warning names the
// block and OPERA's message (no shift mentioned), the grid step's warning lists the rate, the rates
// job stays failed. The next post of the same file reopens the update and sends the rates once;
// the one after sends nothing.
func TestPostBlockRatesRefusedPastStartStatus(t *testing.T) {
	ctx, st, cloud, opt, id := blockUpdateRun(t)
	grids := len(cloud.gridBodies)
	cloud.gridErr = func(n int) (error, bool) {
		if n == grids+1 {
			return &ohip.HTTPError{Op: "putBlockAllocation", Status: 400, Detail: "rates refused"}, false
		}
		return nil, false
	}
	v2 := blockEdit(t, rate14)
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 1 || len(cloud.gridBodies) != grids+1 ||
		!hasProblem(res.Problems, "block TST130626X ("+id+"): OPERA Cloud refused the V5 rates: putBlockAllocation: HTTP 400") ||
		hasProblem(res.Problems, "when it shifted the block") ||
		!hasProblem(res.Problems, "set the grid in OPERA Cloud (2026-06-14 SUAK 1-person rate: 253, grid 300") {
		t.Fatalf("counts %+v grids %d problems %+v", res.Blocks, len(cloud.gridBodies)-grids, res.Problems)
	}
	if j, ok, _ := st.Get(ctx, store.EntityBlock, "TST130626X", store.StepBlockRates); !ok || j.Status != store.Failed || !strings.Contains(j.LastError, "rates refused") {
		t.Fatalf("rates job %+v", j)
	}
	cloud.gridErr = nil
	res, err = Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	sent := newBodies(cloud, grids+1)
	if res.Blocks.Updated != 1 || len(sent) != 1 || sent[0] != strings.Replace(rate14Body, `"ID"`, `"`+id+`"`, 1) ||
		!hasProblem(res.Problems, "the V5 rates were not sent (refused on an earlier post)") {
		t.Fatalf("second post %+v grid bodies %v problems %+v", res.Blocks, sent, res.Problems)
	}
	if j, _, _ := st.Get(ctx, store.EntityBlock, "TST130626X", store.StepBlockRates); j.Status != store.Done || j.DstID != id {
		t.Errorf("rates job after the retry %+v", j)
	}
	if res, _ = Post(ctx, []string{v2}, opt); res.Blocks.Skipped != 1 || len(cloud.gridBodies) != grids+2 {
		t.Errorf("third post %+v grids %d", res.Blocks, len(cloud.gridBodies)-grids)
	}
}

// night14 is the test block's grid row of 2026-06-14 (SUAK, 3 rooms, 253/278).
const night14 = `<InventoryBlock actionType="SYNC"><inventoryCode>SUAK</inventoryCode><numberToBlock>3</numberToBlock><mfInventoryDate>2026-06-14</mfInventoryDate><mfNumberSold>3</mfNumberSold><mfRate1>253</mfRate1><mfRate2>278</mfRate2></InventoryBlock>`

// longer makes the test block 3 nights (2026-06-13..16) with the same grid on its new night.
func longer(s string) string {
	s = strings.Replace(s, "<numberOfTimeUnits>2</numberOfTimeUnits>", "<numberOfTimeUnits>3</numberOfTimeUnits>", 1)
	return strings.Replace(s, night14, night14+strings.Replace(night14, "2026-06-14", "2026-06-15", 1), 1)
}

// shorter makes the test block 1 night (2026-06-13..14) without its 2026-06-14 grid row.
func shorter(s string) string {
	s = strings.Replace(s, "<numberOfTimeUnits>2</numberOfTimeUnits>", "<numberOfTimeUnits>1</numberOfTimeUnits>", 1)
	return strings.Replace(s, night14, "", 1)
}

// newBodies returns the grid bodies sent since n.
func newBodies(cloud *fakeCloud, n int) []string { return cloud.gridBodies[n:] }

// TestPostBlockLonger: acceptance check of phase 59j (decisions.md 2026-12-10), a DEF block
// past its start status one night longer in V5: putBlock with timeSpan only, then the new
// night's grid as INITIAL and again as ACTUAL (pickup needs it); the old nights are not sent;
// the read-back matches and a re-post sends nothing.
func TestPostBlockLonger(t *testing.T) {
	ctx, _, cloud, opt, id := blockUpdateRun(t)
	grids := len(cloud.gridBodies)
	v2 := blockEdit(t, longer)
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 1 || cloud.blkUpd.end[id] != "2026-06-16" || hasProblem(res.Problems, "set the grid in OPERA Cloud") {
		t.Fatalf("counts %+v end %s problems %+v", res.Blocks, cloud.blkUpd.end[id], res.Problems)
	}
	want := `{"blocks":[{"blockDetails":{"blockCode":"TST130626X","timeSpan":{"endDate":"2026-06-16","startDate":"2026-06-13"}},"blockIdList":[{"id":"` + id +
		`","idContext":"OPERA","type":"Block"}],"hotelId":"AJM","markAsRecentlyAccessed":false}]}`
	if len(cloud.blkUpd.lengths) != 1 || cloud.blkUpd.lengths[0] != want {
		t.Errorf("length bodies %v\nwant %s", cloud.blkUpd.lengths, want)
	}
	sent := newBodies(cloud, grids)
	if len(sent) != 2 || !strings.Contains(sent[0], `"allocation":"INITIAL"`) || strings.Contains(sent[0], "2026-06-14") ||
		!strings.Contains(sent[1], `"allocation":"ACTUAL"`) || !strings.Contains(sent[1], `"inventory":{"forceOverbook":false,"onePerson":3}`) {
		t.Errorf("grid bodies %v", sent)
	}
	if strings.Join(cloud.blkUpd.actual, ",") != "2026-06-15 SUAK" || cloud.grids[id]["SUAK"]["2026-06-15"] != 3 || cloud.grids[id]["SUAK"]["2026-06-13"] != 3 {
		t.Errorf("actual %v grid %v", cloud.blkUpd.actual, cloud.grids[id])
	}
	if res, _ = Post(ctx, []string{v2}, opt); res.Blocks.Skipped != 1 || len(cloud.blkUpd.lengths) != 1 || len(cloud.gridBodies) != grids+2 {
		t.Errorf("re-post %+v lengths %d grids %d", res.Blocks, len(cloud.blkUpd.lengths), len(cloud.gridBodies)-grids)
	}
}

// TestPostBlockLongerStartStatus: in its start status the block gets the whole V5 grid as
// before (19e), its new night included, and no ACTUAL call.
func TestPostBlockLongerStartStatus(t *testing.T) {
	ctx, _, cloud, opt, id := blockUpdateRun(t)
	cloud.blockStatus[id] = "INQ"
	grids := len(cloud.gridBodies)
	res, err := Post(ctx, []string{blockEdit(t, longer)}, opt)
	if err != nil {
		t.Fatal(err)
	}
	sent := newBodies(cloud, grids)
	if res.Blocks.Updated != 1 || len(cloud.blkUpd.lengths) != 1 || cloud.blkUpd.end[id] != "2026-06-16" || cloud.blockStatus[id] != "DEF" {
		t.Fatalf("counts %+v lengths %v end %s status %s %v", res.Blocks, cloud.blkUpd.lengths, cloud.blkUpd.end[id], cloud.blockStatus[id], errorsOf(res.Problems))
	}
	if len(sent) != 1 || !strings.Contains(sent[0], "2026-06-15") || strings.Contains(sent[0], "ACTUAL") || len(cloud.blkUpd.actual) != 0 {
		t.Errorf("grid bodies %v", sent)
	}
}

// TestPostBlockShorter: one night shorter in V5: the Initial, Actual and Pickup grids of the
// night the block loses are read, its rooms set to 0 (OPERA refuses the dates otherwise), then
// the dates. The second grid read looks for nights without rooms (phase 61c), the third compares
// the rooms of the nights kept (phase 61d), the fourth looks for rooms V5 does not have (phase
// 62f).
func TestPostBlockShorter(t *testing.T) {
	ctx, _, cloud, opt, id := blockUpdateRun(t)
	grids, reads := len(cloud.gridBodies), cloud.blkUpd.gridReads
	res, err := Post(ctx, []string{blockEdit(t, shorter)}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 1 || cloud.blkUpd.end[id] != "2026-06-14" || cloud.blkUpd.gridReads != reads+4 {
		t.Fatalf("counts %+v end %s reads %d %v", res.Blocks, cloud.blkUpd.end[id], cloud.blkUpd.gridReads-reads, errorsOf(res.Problems))
	}
	sent := newBodies(cloud, grids)
	if len(sent) != 1 || !strings.Contains(sent[0], `"start":"2026-06-14"`) || !strings.Contains(sent[0], `"onePerson":0`) || strings.Contains(sent[0], "2026-06-13") {
		t.Errorf("grid bodies %v", sent)
	}
	if len(cloud.blkUpd.lengths) != 1 || !strings.Contains(cloud.blkUpd.lengths[0], `"endDate":"2026-06-14"`) {
		t.Errorf("length bodies %v", cloud.blkUpd.lengths)
	}
}

// TestPostBlockShorterPickedUp: a reservation is picked up on the night the block loses: no
// 0-room grid and no date change (OPERA refuses it, BLK01215, and guests are not moved), a
// warning names the night; the rest of the update is sent. Once the reservation is gone, the
// next post shortens the block.
func TestPostBlockShorterPickedUp(t *testing.T) {
	ctx, _, cloud, opt, id := blockUpdateRun(t)
	cloud.blkUpd.pickup = map[string]map[string]map[string]int{id: {"SUAK": {"2026-06-14": 1}}}
	grids := len(cloud.gridBodies)
	v2 := blockEdit(t, func(s string) string { return renamed(shorter(s)) })
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 1 || cloud.blkUpd.end[id] != "2026-06-15" || len(cloud.blkUpd.lengths) != 0 || len(cloud.gridBodies) != grids ||
		!hasProblem(res.Problems, "end 2026-06-15 to 2026-06-14 (V5 length) not sent: reservations are picked up on the nights the block loses (2026-06-14 SUAK: 1)") {
		t.Fatalf("counts %+v end %s lengths %v grids %d problems %+v", res.Blocks, cloud.blkUpd.end[id], cloud.blkUpd.lengths, len(cloud.gridBodies)-grids, res.Problems)
	}
	if len(cloud.blkUpd.puts) != 1 || !strings.Contains(cloud.blkUpd.puts[0], `"blockName":"Test Group B"`) {
		t.Errorf("header puts %v", cloud.blkUpd.puts)
	}
	cloud.blkUpd.pickup = nil
	if res, _ = Post(ctx, []string{v2}, opt); res.Blocks.Updated != 1 || cloud.blkUpd.end[id] != "2026-06-14" {
		t.Errorf("second post %+v end %s %v", res.Blocks, cloud.blkUpd.end[id], errorsOf(res.Problems))
	}
}

// TestPostBlockLengthRefused: OPERA refuses the date change: a warning names the block and
// OPERA's message, the block keeps its end and its new night gets no grid, the header is still
// sent; the next post tries again.
func TestPostBlockLengthRefused(t *testing.T) {
	ctx, _, cloud, opt, id := blockUpdateRun(t)
	cloud.blkUpd.refuseLength = true
	grids := len(cloud.gridBodies)
	v2 := blockEdit(t, func(s string) string { return renamed(longer(s)) })
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 1 || cloud.blkUpd.end[id] != "2026-06-15" || len(cloud.gridBodies) != grids ||
		!hasProblem(res.Problems, "block TST130626X ("+id+"): end 2026-06-15 to 2026-06-16 (V5 length) refused, the block keeps its end: putBlock: HTTP 400") ||
		!hasProblem(res.Problems, "BLK01215") {
		t.Fatalf("counts %+v end %s grids %d problems %+v", res.Blocks, cloud.blkUpd.end[id], len(cloud.gridBodies)-grids, res.Problems)
	}
	if len(cloud.blkUpd.puts) != 1 || !strings.Contains(cloud.blkUpd.puts[0], `"blockName":"Test Group B"`) {
		t.Errorf("header puts %v", cloud.blkUpd.puts)
	}
	cloud.blkUpd.refuseLength = false
	if res, _ = Post(ctx, []string{v2}, opt); res.Blocks.Updated != 1 || cloud.blkUpd.end[id] != "2026-06-16" || len(cloud.blkUpd.actual) != 1 {
		t.Errorf("second post %+v end %s actual %v %v", res.Blocks, cloud.blkUpd.end[id], cloud.blkUpd.actual, errorsOf(res.Problems))
	}
}

// TestPostBlockShiftAndLonger: start and end both moved: putBlockShift first (same length),
// then the end from the new start; the night gained after the shift gets INITIAL and ACTUAL.
func TestPostBlockShiftAndLonger(t *testing.T) {
	ctx, _, cloud, opt, id := blockUpdateRun(t)
	v2 := blockEdit(t, func(s string) string {
		s = strings.Replace(s, "<startTime>2026-06-13</startTime>", "<startTime>2026-06-15</startTime>", 1)
		s = strings.Replace(s, "<numberOfTimeUnits>2</numberOfTimeUnits>", "<numberOfTimeUnits>3</numberOfTimeUnits>", 1)
		row := func(d string) string { return strings.Replace(night14, "2026-06-14", d, 1) }
		s = strings.Replace(s, night14, row("2026-06-16")+row("2026-06-17"), 1)
		return strings.Replace(s, "<mfInventoryDate>2026-06-13</mfInventoryDate>", "<mfInventoryDate>2026-06-15</mfInventoryDate>", 1)
	})
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 1 || len(cloud.blkUpd.shifts) != 1 || cloud.blkUpd.start[id] != "2026-06-15" || cloud.blkUpd.end[id] != "2026-06-18" {
		t.Fatalf("counts %+v shifts %d dates %s..%s %v", res.Blocks, len(cloud.blkUpd.shifts), cloud.blkUpd.start[id], cloud.blkUpd.end[id], errorsOf(res.Problems))
	}
	if len(cloud.blkUpd.lengths) != 1 || !strings.Contains(cloud.blkUpd.lengths[0], `"timeSpan":{"endDate":"2026-06-18","startDate":"2026-06-15"}`) {
		t.Errorf("length bodies %v", cloud.blkUpd.lengths)
	}
	if strings.Join(cloud.blkUpd.actual, ",") != "2026-06-17 SUAK" {
		t.Errorf("actual %v", cloud.blkUpd.actual)
	}
}

// TestPostBlockUpdateReadBackFails: OPERA accepts putBlock but keeps the old name: the update
// fails (definite) and is sent again on the next post.
func TestPostBlockUpdateReadBackFails(t *testing.T) {
	ctx, st, cloud, opt, _ := blockUpdateRun(t)
	cloud.blkUpd.keepName = true
	v2 := blockEdit(t, renamed)
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	j, _, _ := st.Get(ctx, store.EntityBlock, "TST130626X", store.StepUpdate)
	if res.Blocks.Failed != 1 || j.Status != store.Failed || !strings.Contains(j.LastError, "blockName Test Group, sent Test Group B") {
		t.Fatalf("counts %+v job %+v", res.Blocks, j)
	}
	cloud.blkUpd.keepName = false
	if res, _ = Post(ctx, []string{v2}, opt); res.Blocks.Updated != 1 {
		t.Errorf("retry %+v %v", res.Blocks, errorsOf(res.Problems))
	}
}

// TestPlanBlockUpdate: the dry run plans putBlock for the changed block.
func TestPlanBlockUpdate(t *testing.T) {
	ctx, st, _, _, id := blockUpdateRun(t)
	o := options(t, 2, st)
	o.UpdateChanged = true
	p, err := BuildPlan(ctx, []string{blockEdit(t, renamed)}, o)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ops(p.Requests), ","); got != "putBlock TST130626X" || p.Blocks.Updates != 1 || !strings.HasSuffix(p.Requests[0].Path, "/blocks/"+id) {
		t.Errorf("requests %s counts %+v", got, p.Blocks)
	}
	// Phase 19f: the dry run says what a refused shift leads to.
	found := false
	for _, pr := range p.Problems {
		found = found || strings.Contains(pr.Problem, "takes them out of the block (putReservation), shifts it, updates each from its export and links it back")
	}
	if !found {
		t.Errorf("no block shift warning: %+v", p.Problems)
	}
	// Phase 59j: and what it does with the length.
	if !hasPlanProblem(p, "the length (putBlock timeSpan; a shorter block first gets 0 rooms on the nights it loses") {
		t.Errorf("no block length warning: %+v", p.Problems)
	}
	// Phases 59l and 59m: and that past the start status the rates follow a shift or a V5 rate change.
	if !hasPlanProblem(p, "the shift (putBlockShift; OPERA sets the block's rates to 0), the rates (past the start status the V5 rates of the nights whose rates differ, "+
		"after a shift or a V5 rate change, putBlockAllocation RATES only; reservations picked up keep their rate)") {
		t.Errorf("no block rates warning: %+v", p.Problems)
	}
}

// packageUpdateFake keeps each package as OPERA does: header and schedules.
type packageUpdateFake struct {
	pkgs      map[string]transform.PackageInfo
	puts      []string
	keepPrice bool // accept putPackage but keep the old prices
}

func (p *packageUpdateFake) set(code string, info transform.PackageInfo) {
	if p.pkgs == nil {
		p.pkgs = map[string]transform.PackageInfo{}
	}
	p.pkgs[code] = info
}

func (f *fakeCloud) UpdatePackage(_ context.Context, code string, body []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pkgUpd.puts = append(f.pkgUpd.puts, code+" "+string(body))
	var b transform.PutPackageBody
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	if !b.PackageCode.AdjustOverlappingRange {
		return &ohip.HTTPError{Op: "putPackage", Status: 400, Detail: "overlapping dates"}
	}
	if !f.pkgUpd.keepPrice {
		f.pkgUpd.set(code, b.PackageCode.PackageInfo)
	}
	return nil
}

// ReadPackage answers in getPackage's shape: schedules with start, end and prices.
func (f *fakeCloud) ReadPackage(_ context.Context, code string) (json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.pkgUpd.pkgs[code]
	if !ok {
		return nil, nil
	}
	type sched struct {
		Start          string                   `json:"start"`
		End            string                   `json:"end"`
		SchedulePrices []transform.PackagePrice `json:"schedulePrices"`
	}
	out := struct {
		Header    transform.PackageHeader `json:"header"`
		Schedules []sched                 `json:"schedules"`
	}{Header: p.Header}
	for _, s := range p.Schedules {
		out.Schedules = append(out.Schedules, sched{Start: s.NewTimeSpan.StartDate, End: s.NewTimeSpan.EndDate, SchedulePrices: s.SchedulePrices})
	}
	return json.Marshal(out)
}

// packageUpdateRun posts BF4$ and returns the options with updates on and a changed export
// (the first detail's price 92520 -> 90000).
func packageUpdateRun(t *testing.T) (context.Context, *store.Store, *fakeCloud, PostOptions, string) {
	t.Helper()
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	opt := packagePostOptions(t, st, cloud)
	v1 := packageFile(t, t.TempDir(), "eh.packages.1533.xml", func(s string) string { return s })
	res, err := Post(ctx, []string{v1}, opt)
	if err != nil || res.Packages == nil || res.Packages.Created != 1 {
		t.Fatalf("create: %v %+v", err, res.Packages)
	}
	opt.UpdateChanged = true
	v2 := packageFile(t, t.TempDir(), "eh.packages.1534.xml", func(s string) string {
		s = strings.Replace(s, "|PACKAGES|1533|", "|PACKAGES|1534|", 1)
		return strings.Replace(s, "<price>92520</price>", "<price>90000</price>", 1)
	})
	return ctx, st, cloud, opt, v2
}

// TestPostPackageUpdated: putPackage carries adjustOverlappingRange true and the new price;
// the read-back matches; a re-post sends nothing.
func TestPostPackageUpdated(t *testing.T) {
	ctx, st, cloud, opt, v2 := packageUpdateRun(t)
	if u, ok, _ := st.Get(ctx, store.EntityPackage, "BF4$", store.StepUpdate); !ok || u.Status != store.Done {
		t.Fatalf("version not seeded: %+v", u)
	}
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Packages.Updated != 1 || len(cloud.pkgUpd.puts) != 1 {
		t.Fatalf("counts %+v puts %v problems %+v", res.Packages, cloud.pkgUpd.puts, res.Problems)
	}
	put := cloud.pkgUpd.puts[0]
	if !strings.HasPrefix(put, `BF4$ {"packageCode":{"adjustOverlappingRange":true,"code":"BF4$"`) || !strings.Contains(put, `"unitPrice":90000`) {
		t.Errorf("putPackage %s", put)
	}
	if res, _ = Post(ctx, []string{v2}, opt); res.Packages.Skipped != 1 || len(cloud.pkgUpd.puts) != 1 {
		t.Errorf("re-post %+v puts %d", res.Packages, len(cloud.pkgUpd.puts))
	}
}

// TestPostPackageUpdateReadBackFails: OPERA keeps the old price: the update fails, then is
// sent again on the next post.
func TestPostPackageUpdateReadBackFails(t *testing.T) {
	ctx, st, cloud, opt, v2 := packageUpdateRun(t)
	cloud.pkgUpd.keepPrice = true
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	j, _, _ := st.Get(ctx, store.EntityPackage, "BF4$", store.StepUpdate)
	if res.Packages.Failed != 1 || !strings.Contains(j.LastError, "price 92520, sent 90000") {
		t.Fatalf("counts %+v job %+v", res.Packages, j)
	}
	cloud.pkgUpd.keepPrice = false
	if res, _ = Post(ctx, []string{v2}, opt); res.Packages.Updated != 1 {
		t.Errorf("retry %+v", res.Packages)
	}
}

// TestPlanPackageUpdate: the dry run plans putPackage for the changed package.
func TestPlanPackageUpdate(t *testing.T) {
	ctx, st, _, _, v2 := packageUpdateRun(t)
	o := packagePlanOptions(t)
	o.Store = st
	o.UpdateChanged = true
	p, err := BuildPlan(ctx, []string{v2}, o)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ops(p.Requests), ","); got != "putPackage BF4$" || p.Packages.Updates != 1 {
		t.Errorf("requests %s counts %+v", got, p.Packages)
	}
}

// TestPostBlockShiftRefused: OPERA refuses the shift because the block holds active
// reservations (BLK11043, UAT 2026-11-03): a warning says what to do, the header is still
// sent, the dates stay; the next post tries the shift again and, once refused no more, shifts.
func TestPostBlockShiftRefused(t *testing.T) {
	ctx, _, cloud, opt, id := blockUpdateRun(t)
	cloud.blkUpd.refuseShift = true
	v2 := blockEdit(t, func(s string) string {
		s = renamed(s)
		s = strings.Replace(s, "<startTime>2026-06-13</startTime>", "<startTime>2026-06-15</startTime>", 1)
		s = strings.Replace(s, "<mfInventoryDate>2026-06-14</mfInventoryDate>", "<mfInventoryDate>2026-06-16</mfInventoryDate>", 1)
		return strings.Replace(s, "<mfInventoryDate>2026-06-13</mfInventoryDate>", "<mfInventoryDate>2026-06-15</mfInventoryDate>", 1)
	})
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 1 || !hasProblem(res.Problems, "the block holds active reservations: OPERA Cloud does not shift it (2026-06-13 to 2026-06-15) and OPERA Cloud lists no active reservation in the block; unlink its reservations, post the block, then link them back") {
		t.Fatalf("counts %+v problems %+v", res.Blocks, res.Problems)
	}
	if len(cloud.blkUpd.puts) != 1 || !strings.Contains(cloud.blkUpd.puts[0], `"blockName":"Test Group B"`) || cloud.blkUpd.start[id] != "2026-06-13" {
		t.Errorf("puts %v start %s", cloud.blkUpd.puts, cloud.blkUpd.start[id])
	}
	// The reservations are unlinked in the meantime: the next post shifts the block.
	cloud.blkUpd.refuseShift = false
	res, err = Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 1 || cloud.blkUpd.start[id] != "2026-06-15" || len(cloud.blkUpd.shifts) != 2 {
		t.Errorf("second post %+v start %s shifts %d %v", res.Blocks, cloud.blkUpd.start[id], len(cloud.blkUpd.shifts), errorsOf(res.Problems))
	}
}
