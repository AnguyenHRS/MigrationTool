package preflight

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/orchestrator"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/progress"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Cloud is the read-only part of OPERA Cloud the online checks need; *ohip.Client has it.
type Cloud interface {
	GetBusinessDate(ctx context.Context) (string, error)
	BlockExists(ctx context.Context, code string) (bool, error)
	GetAvailability(ctx context.Context, from, to time.Time) (ohip.Availability, error)
	ItemAvailability(ctx context.Context, start, end string, codes []string) (map[string]map[string]int, error)
}

// Entity of the availability findings: they belong to a night, not to one file.
const EntityAvailability = "availability"

// maxListed caps the reservation IDs named in one availability finding.
const maxListed = 10

// demand is what the run would book on one night.
type demand struct {
	house     map[string]int                 // night -> rooms
	roomTypes map[string]map[string]int      // room type -> night -> rooms
	who       map[string]map[string][]string // "house" or room type -> night -> reservation IDs and "block <code>"
	items     map[string]map[string]int      // inventory item code -> date -> quantity
	itemWho   map[string]map[string][]string // inventory item code -> date -> reservation IDs
	// joining is the part of house/roomTypes that comes from joining share legs counted as a
	// room each (shareOverrideInventory off): "house" or room type -> night -> rooms.
	joining map[string]map[string]int
	// alone are the grids of blocks whose status does not deduct (INQ, PRO, waitlist): they
	// take no house rooms, but OPERA Cloud still checks the grid when it is written, so each
	// is checked on its own instead of being added to the run's demand.
	// A pointer: demand's methods take it by value.
	alone *[]blockGrid
}

// blockGrid is the grid of one non-deducting block: room type -> night -> rooms.
type blockGrid struct {
	code, status string
	rooms        map[string]map[string]int
}

// blockLabel marks a block in demand.who (reservation IDs are listed bare).
const blockLabel = "block "

// Online checks the cloud for what posting needs and the hotel must fix itself (decisions.md:
// sell limits are out of scope): every block code must exist, and every night from the
// business date on must have enough rooms for the reservations and the block grids of the
// run, for the house and for each room type (OPERA Cloud refuses a whole grid when one night
// does not fit, decisions.md 2026-10-22). Reservations already done in the job store, with a
// block (the block holds their rooms), with pseudo room types, or with errors (reported
// offline) are not counted, nor are blocks whose grid is done. Only GETs are made.
func Online(ctx context.Context, files []string, opt Options, st *store.Store, cloud Cloud) ([]Issue, error) {
	bd, err := cloud.GetBusinessDate(ctx)
	if err != nil {
		return nil, err
	}
	ropt := opt.Reservation
	ropt.ProfileID = func(v5 string) string { return "{{profile:" + v5 + "}}" }
	bopt := opt.Block
	bopt.BusinessDate = bd

	type blockRes struct {
		rid  string
		file string
		res  *oxi.Reservation
	}
	blocks := map[string][]blockRes{} // block code -> the reservations using it
	inRun := map[string]bool{}        // block codes created by this run (block files)
	var restrictions []oxi.RavrFile
	var resFiles []orchestrator.ReservationFile
	var blockFiles []orchestrator.BlockFile
	d := demand{house: map[string]int{}, roomTypes: map[string]map[string]int{}, who: map[string]map[string][]string{},
		items: map[string]map[string]int{}, itemWho: map[string]map[string][]string{}, joining: map[string]map[string]int{}, alone: &[]blockGrid{}}
	for _, f := range files {
		f = filepath.ToSlash(f)
		parsed, err := oxi.ParseFileCtx(ctx, f)
		if err == nil && parsed.Kind == oxi.KindBlock {
			blockFiles = append(blockFiles, orchestrator.BlockFile{Path: f, Block: parsed.Block})
			continue
		}
		if err == nil && parsed.Kind == oxi.KindRestriction {
			restrictions = append(restrictions, oxi.RavrFile{Path: f, Ravr: parsed.Restriction, Unknown: parsed.Unknown})
			continue
		}
		if err != nil || parsed.Kind != oxi.KindReservation {
			continue // parse errors are reported offline
		}
		resFiles = append(resFiles, orchestrator.ReservationFile{Path: f, Reservation: parsed.Reservation})
	}
	// One message per block code, the newest, as the post takes it (phase 59a): an older file's
	// grid is not counted on top of it. Its warnings are offline's.
	keptBlocks, _ := orchestrator.SelectBlocks(blockFiles)
	for _, b := range keptBlocks {
		code := transform.BlockCode(b.Block)
		inRun[code] = true
		if err := d.addBlock(ctx, code, b.Block, bopt, st); err != nil {
			return nil, err
		}
	}
	// One message per reservation, as the post takes it (phase 18e); its warnings are offline's.
	kept, _, _ := orchestrator.SelectReservations(resFiles, ropt.SharerOwnPMSID)
	if ropt.ShareRoomless {
		// Phase 25a: a joining leg that will be combined holds no room of its own once joined;
		// with shareOverrideInventory its body carries overrideInventoryCheck and is not counted
		// (the main leg is). Without it the leg is counted and named in the shortfall's hint.
		ropt.ShareKeepsRoom = orchestrator.ShareKeepRoom(ctx, kept, ropt, st)
	}
	for _, k := range kept {
		f, r := k.Path, k.Reservation
		rid := strings.TrimSpace(r.ReservationID)
		if st != nil && rid != "" {
			if _, done, err := st.DstID(ctx, store.EntityReservation, rid); err != nil {
				return nil, err
			} else if done {
				continue // already in the cloud: its rooms are already counted there
			}
		}
		if code := firstBlock(r); code != "" {
			blocks[code] = append(blocks[code], blockRes{rid, f, r})
			continue // counted below once it is known whether the block exists
		}
		if err := d.addReservation(rid, r, ropt, bd); err != nil {
			return nil, err
		}
	}

	var out []Issue
	codes := make([]string, 0, len(blocks))
	for c := range blocks {
		codes = append(codes, c)
	}
	sort.Strings(codes)
	need := orchestrator.RestrictionBlocks(restrictions, opt.Restriction)
	// Progress (phase 20w): one step per block code (reservations' and restrictions'), one for
	// the availability and one for the items, read or not, so the total never grows.
	// The lookups run in parallel, so step is called from several goroutines.
	total, done := len(codes)+len(need)+2, 0
	var mu sync.Mutex
	step := func() {
		mu.Lock()
		defer mu.Unlock()
		done++
		progress.Report(ctx, progress.Cloud, done, total)
	}
	needCodes := slices.Sorted(maps.Keys(need))

	// Which block codes need the cloud's answer: not those created by this run (block files go
	// first) nor those the job store has as done. Each code is asked once, also when reservations
	// and restrictions both use it; weight is the number of progress steps it stands for.
	known := map[string]bool{} // in the run or in the store: no cloud call
	weight := map[string]int{}
	for _, c := range slices.Concat(codes, needCodes) {
		if _, seen := known[c]; !seen {
			k, err := blockKnown(ctx, c, inRun, st)
			if err != nil {
				return nil, err
			}
			known[c] = k
		}
		if known[c] {
			step()
			continue
		}
		weight[c]++
	}
	found, err := blocksInCloud(ctx, cloud, weight, opt.Workers, step)
	if err != nil {
		return nil, err
	}

	for _, c := range codes {
		if known[c] || found[c] {
			continue // created by this run, or the block holds their rooms
		}
		// Posted without the block and linked once it is posted (decisions.md 2026-10-22):
		// until then each holds a house room.
		for _, b := range blocks[c] {
			out = append(out, Issue{
				Code: c, Entity: store.EntityReservation, Field: "RoomStay/inventoryBlockCode", File: b.file, SrcID: b.rid,
				Severity: transform.SeverityPending,
				Problem:  "block not found in the cloud nor in this export: the reservation is posted without it (house rooms) and linked once the block is posted",
			})
			if err := d.addReservation(b.rid, b.res, ropt, bd); err != nil {
				return nil, err
			}
		}
	}

	// Block restrictions whose block is in neither the run, the job store nor the cloud wait for
	// it (decisions.md 2026-10-25).
	for _, c := range needCodes {
		if known[c] || found[c] {
			continue
		}
		out = append(out, Issue{Code: c, Entity: store.EntityRestriction, Field: "blockCode", File: need[c][0], SrcID: need[c][1],
			Severity: transform.SeverityPending, Problem: "block not found in the cloud nor in this export: the restriction waits for it"})
	}

	if len(d.house) > 0 || len(*d.alone) > 0 {
		short, err := d.shortfalls(ctx, cloud, bd)
		if err != nil {
			return nil, err
		}
		out = append(out, short...)
	}
	step()
	if len(d.items) > 0 {
		short, err := d.itemShortfalls(ctx, cloud)
		if err != nil {
			return nil, err
		}
		out = append(out, short...)
	}
	step()
	Sort(out)
	return out, nil
}

// firstBlock is the reservation's V5 block code, "" when it has none.
func firstBlock(r *oxi.Reservation) string {
	for _, rs := range r.RoomStays {
		if code := strings.TrimSpace(rs.InventoryBlockCode); code != "" {
			return code
		}
	}
	return ""
}

// addReservation counts a reservation's room rates; one with errors (reported offline) is
// not counted.
func (d demand) addReservation(rid string, r *oxi.Reservation, ropt transform.ReservationOptions, bd string) error {
	ropt.BlockID = func(string) string { return "" }
	body, ps := transform.Reservation(r, ropt)
	if body == nil || transform.HasErrors(ps) {
		return nil
	}
	joining := transform.JoiningLeg(r, ropt)
	for _, item := range body.Reservations.Reservation {
		if item.OverrideInventoryCheck {
			continue // joining share leg (phase 25a): not counted, its share is one room
		}
		for _, rr := range item.RoomStay.RoomRates {
			d.add(rid, rr, bd, joining)
		}
	}
	needs, _, _ := transform.ItemNeeds(body)
	for _, n := range needs {
		if n.Date < bd {
			continue
		}
		if d.items[n.Code] == nil {
			d.items[n.Code], d.itemWho[n.Code] = map[string]int{}, map[string][]string{}
		}
		d.items[n.Code][n.Date] += n.Quantity
		d.itemWho[n.Code][n.Date] = append(d.itemWho[n.Code][n.Date], rid)
	}
	return nil
}

// itemShortfalls reads the availability of the run's inventory items once and reports each
// item and date where the run needs more than OPERA Cloud has: those reservations wait at the
// post until it is available (decisions.md 2026-10-26), hence a warning.
func (d demand) itemShortfalls(ctx context.Context, cloud Cloud) ([]Issue, error) {
	var codes []string
	start, end := "", ""
	for c, days := range d.items {
		codes = append(codes, c)
		for day := range days {
			if start == "" || day < start {
				start = day
			}
			if day > end {
				end = day
			}
		}
	}
	sort.Strings(codes)
	have, err := cloud.ItemAvailability(ctx, start, end, codes)
	if err != nil {
		return nil, err
	}
	var out []Issue
	for _, c := range codes {
		days := make([]string, 0, len(d.items[c]))
		for day := range d.items[c] {
			days = append(days, day)
		}
		sort.Strings(days)
		avail, listed := have[c]
		for _, day := range days {
			need := d.items[c][day]
			if listed && avail[day] >= need {
				continue
			}
			who := d.itemWho[c][day]
			sort.Strings(who)
			if len(who) > maxListed {
				who = append(who[:maxListed], fmt.Sprintf("and %d more", len(d.itemWho[c][day])-maxListed))
			}
			msg := fmt.Sprintf("%s: the run needs %d of inventory item %s, the cloud has %d available; reservation(s) %s wait until it is", day, need, c, avail[day], strings.Join(who, ", "))
			if !listed {
				msg = fmt.Sprintf("%s: inventory item %s is not sellable on reservations in the cloud; reservation(s) %s wait", day, c, strings.Join(who, ", "))
			}
			out = append(out, Issue{Code: c, Entity: EntityAvailability, Field: "RoomStay/InventoryItems", Problem: msg, Severity: transform.SeverityPending})
			if !listed {
				break // one finding per unsellable item is enough
			}
		}
	}
	return out, nil
}

// add counts one room rate's rooms on each of its nights (start..end, end = last night)
// from the business date on; joining marks a joining share leg counted as a room of its own.
func (d demand) add(rid string, rr transform.ResRoomRate, businessDate string, joining bool) {
	if rr.PseudoRoom || rr.RoomType == "" {
		return // pseudo rooms hold no inventory
	}
	start, err1 := time.Parse(time.DateOnly, rr.Start)
	end, err2 := time.Parse(time.DateOnly, rr.End)
	if err1 != nil || err2 != nil {
		return
	}
	units := max(rr.NumberOfUnits, 1)
	for n := start; !n.After(end); n = n.AddDate(0, 0, 1) {
		night := n.Format(time.DateOnly)
		if night < businessDate {
			continue // past nights are history, not inventory
		}
		d.house[night] += units
		if d.roomTypes[rr.RoomType] == nil {
			d.roomTypes[rr.RoomType] = map[string]int{}
		}
		d.roomTypes[rr.RoomType][night] += units
		d.note("house", night, rid)
		d.note(rr.RoomType, night, rid)
		if joining {
			for _, key := range []string{"house", rr.RoomType} {
				if d.joining[key] == nil {
					d.joining[key] = map[string]int{}
				}
				d.joining[key][night] += units
			}
		}
	}
}

// addBlock counts the rooms of a block grid that is not set yet in the cloud. Blocks with
// errors (reported offline) or that ended before the business date are not counted.
func (d demand) addBlock(ctx context.Context, code string, b *oxi.Block, opt transform.BlockOptions, st *store.Store) error {
	if st != nil {
		j, ok, err := st.Get(ctx, store.EntityBlock, code, store.StepBlockGrid)
		if err != nil {
			return err
		}
		if ok && j.Status == store.Done {
			return nil // the block holds its rooms already
		}
	}
	if _, skipped := transform.BlockSkipped(b, opt); skipped {
		return nil // cancelled, lost or refused: not migrated
	}
	body, ps := transform.Block(b, opt)
	if body == nil || transform.HasErrors(ps) {
		return nil
	}
	if status, deducts, _ := transform.BlockDeducts(b, opt); !deducts {
		// Not deducting in OPERA Cloud: its grid holds no house rooms, checked on its own.
		g := blockGrid{code: code, status: status, rooms: map[string]map[string]int{}}
		for rt, nights := range body.GridRooms() {
			for night, rooms := range nights {
				if night < opt.BusinessDate || rooms <= 0 {
					continue
				}
				if g.rooms[rt] == nil {
					g.rooms[rt] = map[string]int{}
				}
				g.rooms[rt][night] = rooms
			}
		}
		if len(g.rooms) > 0 {
			*d.alone = append(*d.alone, g)
		}
		return nil
	}
	for rt, nights := range body.GridRooms() {
		for night, rooms := range nights {
			if night < opt.BusinessDate || rooms <= 0 {
				continue
			}
			d.house[night] += rooms
			if d.roomTypes[rt] == nil {
				d.roomTypes[rt] = map[string]int{}
			}
			d.roomTypes[rt][night] += rooms
			d.note("house", night, blockLabel+code)
			d.note(rt, night, blockLabel+code)
		}
	}
	return nil
}

func (d demand) note(key, night, rid string) {
	if d.who[key] == nil {
		d.who[key] = map[string][]string{}
	}
	d.who[key][night] = append(d.who[key][night], rid)
}

// shortfalls reads the availability for the nights with demand and reports each night where
// the run needs more rooms than the cloud can sell.
func (d demand) shortfalls(ctx context.Context, cloud Cloud, businessDate string) ([]Issue, error) {
	nights := make([]string, 0, len(d.house))
	for n := range d.house {
		nights = append(nights, n)
	}
	sort.Strings(nights)
	first, last := "", ""
	if len(nights) > 0 {
		first, last = nights[0], nights[len(nights)-1]
	}
	for _, g := range *d.alone {
		for _, ns := range g.rooms {
			for n := range ns {
				if first == "" || n < first {
					first = n
				}
				if n > last {
					last = n
				}
			}
		}
	}
	from, _ := time.Parse(time.DateOnly, first)
	to, _ := time.Parse(time.DateOnly, last)
	avail, err := cloud.GetAvailability(ctx, from, to)
	if err != nil {
		return nil, err
	}

	out := aloneShortfalls(*d.alone, avail)
	for _, n := range nights {
		if is, ok := d.check("house", "", n, d.house[n], avail.House); ok {
			out = append(out, is)
		}
	}
	types := make([]string, 0, len(d.roomTypes))
	for rt := range d.roomTypes {
		types = append(types, rt)
	}
	sort.Strings(types)
	for _, rt := range types {
		for _, n := range nights {
			if need := d.roomTypes[rt][n]; need > 0 {
				if is, ok := d.check("roomType", rt, n, need, avail.RoomTypes[rt]); ok {
					out = append(out, is)
				}
			}
		}
	}
	return out, nil
}

// check returns a finding when need exceeds what is available on night. A night or room
// type the cloud does not report counts as 0 available, with its own wording.
func (d demand) check(field, roomType, night string, need int, avail map[string]int) (Issue, bool) {
	have, known := avail[night]
	if known && need <= have {
		return Issue{}, false
	}
	key, what := "house", "the house"
	if roomType != "" {
		key, what = roomType, "room type "+roomType
	}
	ids := d.who[key][night]
	sort.Strings(ids)
	// Blocks first (they hold the most rooms), then the reservations; with blocks in the list
	// each reservation is named as one.
	var blocks, rids []string
	for _, id := range ids {
		if strings.HasPrefix(id, blockLabel) {
			blocks = append(blocks, id)
		} else {
			rids = append(rids, id)
		}
	}
	if len(blocks) > 0 {
		for i, id := range rids {
			rids[i] = "reservation " + id
		}
	}
	ids = append(blocks, rids...)
	listed := strings.Join(ids[:min(len(ids), maxListed)], ", ")
	if len(ids) > maxListed {
		listed += fmt.Sprintf(" and %d more", len(ids)-maxListed)
	}
	if len(blocks) == 0 {
		listed = "reservations " + listed
	}
	msg := fmt.Sprintf("%s: the run needs %d room(s) of %s, the cloud has %d available (%s); raise the sell limit or free rooms in OPERA Cloud",
		night, need, what, have, listed)
	if !known {
		msg = fmt.Sprintf("%s: the run needs %d room(s) of %s, the cloud reports no availability for it (%s)", night, need, what, listed)
	}
	if j := d.joining[key][night]; j > 0 {
		msg += fmt.Sprintf("; %d of them are joining share legs counted as a room each: switch on shareOverrideInventory to count a share as one room", j)
	}
	return Issue{Code: roomType, Entity: EntityAvailability, Field: field, Problem: msg, Severity: transform.SeverityError}, true
}

// aloneShortfalls checks each non-deducting block's grid on its own: the grid is written
// while the block is in its start status and OPERA Cloud refuses it when a night does not fit
// (decisions.md 2026-10-22), but it takes no house rooms, so other records do not add to it.
func aloneShortfalls(grids []blockGrid, avail ohip.Availability) []Issue {
	var out []Issue
	issue := func(g blockGrid, field, roomType, night string, need int, have map[string]int) {
		n, known := have[night]
		if known && need <= n {
			return
		}
		what := "the house"
		if roomType != "" {
			what = "room type " + roomType
		}
		msg := fmt.Sprintf("%s: the grid of block %s (status %s, not deducting) needs %d room(s) of %s, the cloud has %d available; free rooms or raise the sell limit in OPERA Cloud",
			night, g.code, g.status, need, what, n)
		if !known {
			msg = fmt.Sprintf("%s: the grid of block %s (status %s, not deducting) needs %d room(s) of %s, the cloud reports no availability for it",
				night, g.code, g.status, need, what)
		}
		out = append(out, Issue{Code: roomType, Entity: EntityAvailability, Field: field, Problem: msg, Severity: transform.SeverityError})
	}
	for _, g := range grids {
		house := map[string]int{}
		for _, rt := range slices.Sorted(maps.Keys(g.rooms)) {
			for _, n := range slices.Sorted(maps.Keys(g.rooms[rt])) {
				house[n] += g.rooms[rt][n]
				issue(g, "roomType", rt, n, g.rooms[rt][n], avail.RoomTypes[rt])
			}
		}
		for _, n := range slices.Sorted(maps.Keys(house)) {
			issue(g, "house", "", n, house[n], avail.House)
		}
	}
	return out
}

// blockKnown reports whether block code c needs no cloud call: this run creates it, or the job
// store has it as done.
func blockKnown(ctx context.Context, c string, inRun map[string]bool, st *store.Store) (bool, error) {
	if inRun[c] {
		return true, nil
	}
	if st == nil {
		return false, nil
	}
	_, done, err := st.DstID(ctx, store.EntityBlock, c)
	return done, err
}

// blocksInCloud asks the cloud for every code of weight, at most workers at once (the setting
// workers, the post's bound, so one value sets how hard the tool calls OHIP), and returns the
// codes it has. Each answer counts weight[code] progress steps. The first failure stops the
// others and is returned, as the one-at-a-time loop did; the lowest code's error wins, so the
// message does not depend on timing.
func blocksInCloud(parent context.Context, cloud Cloud, weight map[string]int, workers int, step func()) (map[string]bool, error) {
	codes := slices.Sorted(maps.Keys(weight))
	has := make([]bool, len(codes))
	errs := make([]error, len(codes))
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	orchestrator.RunPool(ctx, workers, len(codes), func(ctx context.Context, i int) {
		if errs[i] = ctx.Err(); errs[i] != nil {
			return // another lookup failed: do not start this one
		}
		if has[i], errs[i] = cloud.BlockExists(ctx, codes[i]); errs[i] != nil {
			cancel()
			return
		}
		for range weight[codes[i]] {
			step()
		}
	})
	var first error
	for _, err := range errs {
		if err == nil {
			continue
		}
		if !errors.Is(err, context.Canceled) {
			return nil, err // a real failure, not one stopped because of it
		}
		if first == nil {
			first = err
		}
	}
	if first != nil {
		return nil, first
	}
	// A context ended before any lookup started leaves no error in errs: never read that as
	// "not in the cloud".
	if err := parent.Err(); err != nil {
		return nil, err
	}
	found := make(map[string]bool, len(codes))
	for i, c := range codes {
		if has[i] {
			found[c] = true
		}
	}
	return found, nil
}
