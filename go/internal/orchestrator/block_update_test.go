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

// ShiftBlock moves the dates and the grid, like OPERA's shift (same length).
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
	if len(cloud.gridBodies) != grids || len(cloud.statusBodies) != statuses || len(cloud.blkUpd.shifts) != 0 {
		t.Errorf("grid %d status %d shifts %d sent", len(cloud.gridBodies)-grids, len(cloud.statusBodies)-statuses, len(cloud.blkUpd.shifts))
	}
	if res, _ = Post(ctx, []string{v2}, opt); res.Blocks.Skipped != 1 || len(cloud.blkUpd.puts) != 1 {
		t.Errorf("re-post %+v puts %d", res.Blocks, len(cloud.blkUpd.puts))
	}
}

// TestPostBlockShifted: the V5 start moved by two days: putBlockShift moves the block (and
// its grid), then the header; the grid matches the moved V5 grid, so none is sent.
func TestPostBlockShifted(t *testing.T) {
	ctx, _, cloud, opt, id := blockUpdateRun(t)
	grids := len(cloud.gridBodies)
	v2 := blockEdit(t, func(s string) string {
		s = strings.Replace(s, "<startTime>2026-06-13</startTime>", "<startTime>2026-06-15</startTime>", 1)
		s = strings.Replace(s, "<mfInventoryDate>2026-06-14</mfInventoryDate>", "<mfInventoryDate>2026-06-16</mfInventoryDate>", 1)
		return strings.Replace(s, "<mfInventoryDate>2026-06-13</mfInventoryDate>", "<mfInventoryDate>2026-06-15</mfInventoryDate>", 1)
	})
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
	if len(cloud.gridBodies) != grids {
		t.Errorf("grid sent after the shift: %v", cloud.gridBodies[grids:])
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

// TestPostBlockLengthChanged: a longer block in V5 is a warning; the length is not changed.
func TestPostBlockLengthChanged(t *testing.T) {
	ctx, _, cloud, opt, id := blockUpdateRun(t)
	v2 := blockEdit(t, func(s string) string {
		return strings.Replace(renamed(s), "<numberOfTimeUnits>2</numberOfTimeUnits>", "<numberOfTimeUnits>3</numberOfTimeUnits>", 1)
	})
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 1 || !hasProblem(res.Problems, "does not change the length") || cloud.blkUpd.end[id] != "2026-06-15" {
		t.Errorf("counts %+v end %s problems %+v", res.Blocks, cloud.blkUpd.end[id], res.Problems)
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
