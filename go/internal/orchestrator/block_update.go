package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Block update (phase 19e): a block in the cloud whose export changed is shifted when its V5
// start moved (putBlockShift), gets its V5 end (putBlock timeSpan, phase 59j), its header fields
// (putBlock), past its start status the V5 rates of the nights whose rates differ (RATES only:
// after a shift, phase 59l, or a V5 rate change, phase 59m), its grid while it is in its start
// status and the nights it gains past it (putBlockAllocation) and its V5 status
// (putBlockStatus); then it is read back.
// Every attempt starts from a fresh getBlock, so a call whose answer was lost is not repeated
// when the cloud already holds its result (a shift to the date the block has, a status it has).

// blockVersion is the version body of this block (nil: the new export does not transform).
func (p *blockPoster) blockVersion() []byte {
	bopt := p.opt.Block
	bopt.ProfileID = profileID(p.opt.Store)
	v := transform.BlockVersionOf(p.src.block, bopt)
	if v == nil {
		return nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return raw
}

func (p *blockPoster) readBlock(ctx context.Context, blockID string) (transform.CloudBlock, error) {
	b, err := p.opt.Cloud.ReadBlock(ctx, blockID)
	if err != nil {
		return transform.CloudBlock{}, err
	}
	if b == nil {
		return transform.CloudBlock{}, invalidUpdateErr("block " + blockID + " is not in OPERA Cloud any more")
	}
	return cloudBlockOf(b), nil
}

func cloudBlockOf(b *ohip.BlockRead) transform.CloudBlock {
	return transform.CloudBlock{Start: b.Start, End: b.End, Status: b.Status, Name: b.Name, Market: b.Market, Source: b.Source,
		Currency: b.Currency, CutOffDays: b.CutOffDays, InventoryControl: b.InventoryControl, RatePlans: b.RatePlans}
}

// blockGate: a block that ended before the business date is history and takes no update.
func (p *blockPoster) blockGate() func(context.Context, string) (string, error) {
	return func(ctx context.Context, blockID string) (string, error) {
		b, err := p.readBlock(ctx, blockID)
		if err != nil {
			return "", err
		}
		if bd := p.opt.Block.BusinessDate; bd != "" && b.End != "" && b.End <= bd {
			return "the block ended on " + b.End + ", by the business date " + bd, nil
		}
		return "", nil
	}
}

// plan builds the V5 block and its update against the cloud block.
func (p *blockPoster) plan(cloud transform.CloudBlock, blockID string, report bool) (*transform.BlockBody, transform.BlockUpdatePlan, error) {
	bopt := p.opt.Block
	bopt.ProfileID = profileID(p.opt.Store)
	body, ps := transform.Block(p.src.block, bopt)
	if body == nil || transform.HasErrors(ps) {
		if report {
			for _, pr := range ps {
				p.issue(pr.Severity, pr.Field, pr.Code, pr.Problem)
			}
		}
		return nil, transform.BlockUpdatePlan{}, invalidUpdateErr("the new version of the block is invalid or ended before the business date; not updated")
	}
	plan, ups := transform.BlockUpdate(body, cloud, blockID, bopt.HotelID, bopt.BusinessDate)
	if report {
		for _, pr := range append(ps, ups...) {
			p.issue(pr.Severity, pr.Field, pr.Code, pr.Problem)
		}
	}
	return body, plan, nil
}

func (p *blockPoster) blockUpdater() updateFunc {
	return func(ctx context.Context, blockID string, _ []byte) error {
		cloud, err := p.readBlock(ctx, blockID)
		if err != nil {
			return err
		}
		body, plan, err := p.plan(cloud, blockID, true)
		if err != nil {
			return err
		}
		send := func(op string, v any, call func(context.Context, string, []byte) error) error {
			raw, err := json.Marshal(v)
			if err != nil {
				return err
			}
			if err := call(ctx, blockID, raw); err != nil {
				return schedulesErr(op, err)
			}
			return nil
		}
		if plan.Shift != nil {
			err := send("putBlockShift", plan.Shift, p.opt.Cloud.ShiftBlock)
			if activeReservations(err) {
				// UAT 2026-11-03: OPERA Cloud refuses to shift a block that holds active
				// reservations (BLK11043), whatever their dates. Phase 19f takes them out of
				// the block and shifts it when all of them move with it; otherwise the rest of
				// the update is sent and the shift is tried again on the next post.
				var reason string
				if reason, err = p.shiftWithReservations(ctx, blockID, cloud, plan); err == nil && reason != "" {
					p.issue(transform.SeverityWarning, "BlockTimeSpan", plan.Shift.Criteria.NewStartDate, "the block holds active reservations: OPERA Cloud does not shift it ("+
						cloud.Start+" to "+plan.Shift.Criteria.NewStartDate+") and "+reason+"; unlink its reservations, post the block, then link them back")
					plan.KeepDates(body, cloud)
				}
			}
			if err != nil {
				return err
			}
		}
		shifted := plan.Shift != nil // sent and accepted (a kept start clears it)
		if plan.Length != nil {
			if err := p.updateLength(ctx, blockID, body, &plan); err != nil {
				return err
			}
		}
		if err := send("putBlock", plan.Header, p.opt.Cloud.UpdateBlock); err != nil {
			return err
		}
		var ratesSent *transform.BlockBody
		if !strings.EqualFold(cloud.Status, body.StartStatus()) {
			// In the start status the grid step below sends the whole V5 grid, rates included.
			// Past it the V5 rates of the nights that differ are sent here: after this shift
			// (OPERA set them to 0), after a V5 rate change (59m), or still owed from an
			// earlier post whose rates OPERA refused (their job is still open). A night the
			// block never got rooms on is left to the grid step, rates included (61c).
			if plan.Empty, err = p.emptyNights(ctx, blockID, body, plan, cloud.Status); err != nil {
				return err
			}
			owed, err := p.ratesOwed(ctx)
			if err != nil {
				return err
			}
			if ratesSent, err = p.sendRates(ctx, blockID, plan, shifted, owed); err != nil {
				return err
			}
		}
		gridSent, err := p.updateGrid(ctx, blockID, body, plan, cloud.Status)
		if err != nil {
			return err
		}
		if err := p.warnRemovedRooms(ctx, blockID, body); err != nil {
			return err
		}
		if plan.Status != nil {
			from := plan.Status.From
			for _, h := range plan.Status.Hops() { // the status path of phase 28a, one call per hop
				hop := transform.BlockStatusChange{To: h.To, ReservationType: h.ReservationType}
				if err := send("putBlockStatus", hop.StatusRequest(p.opt.Block.HotelID, blockID, from), p.opt.Cloud.ChangeBlockStatus); err != nil {
					return err
				}
				from = h.To
			}
		}
		after, err := p.readBlock(ctx, blockID)
		if err != nil {
			return err
		}
		diff := transform.CheckBlockUpdate(plan, after)
		if gridSent != nil {
			rooms := gridSent.GridRooms()
			held, err := p.roomsInBlock(ctx, blockID, rooms)
			if err != nil {
				return err
			}
			diff = append(diff, gridDiff(rooms, held)...)
			rates, err := p.rateCheck(ctx, blockID, gridSent.GridRates())
			if err != nil {
				return err
			}
			diff = append(diff, rates...)
		}
		if ratesSent != nil {
			rates, err := p.rateCheck(ctx, blockID, ratesSent.GridRates())
			if err != nil {
				return err
			}
			diff = append(diff, rates...)
		}
		if len(diff) > 0 {
			return readBackError("block " + blockID + " update accepted but the read-back differs: " + strings.Join(diff, "; "))
		}
		return nil
	}
}

// activeReservations: putBlockShift refused because the block holds active reservations.
func activeReservations(err error) bool {
	var he *ohip.HTTPError
	return errors.As(err, &he) && strings.Contains(he.Detail, "BLK11043")
}

// updateLength sends the block's V5 end (phase 59j, decisions.md 2026-12-10). A shorter block
// first reads the Initial, Actual and Pickup grids of the nights it loses: a picked-up
// reservation on one of them keeps the end (OPERA refuses it, BLK01215, and the tool does not
// move guests); otherwise their rooms are set to 0 (OPERA refuses the dates while they hold
// rooms), as INITIAL or, where OPERA refuses that, as ACTUAL (phase 61c), then the dates are
// sent. A definite refusal is a warning and keeps the end; the rest of the update goes on and the
// next post tries again. Other errors end the update (retried).
func (p *blockPoster) updateLength(ctx context.Context, blockID string, body *transform.BlockBody, plan *transform.BlockUpdatePlan) error {
	l := plan.Length
	what := "block " + p.src.code + " (" + blockID + "): end " + l.From + " to " + l.To + " (V5 length)"
	refused := func(err error) error {
		if !ohip.Definite(err) {
			return err
		}
		p.issue(transform.SeverityWarning, "BlockTimeSpan", l.To, what+" refused, the block keeps its end: "+err.Error())
		plan.KeepEnd(body)
		return nil
	}
	if from, n := l.Removed(); n > 0 {
		at, _ := time.Parse(time.DateOnly, from)
		g, err := p.opt.Cloud.BlockGrid(ctx, blockID, at, n, "Initial", "Actual", "Pickup")
		if err != nil {
			return err
		}
		if picked := roomNights(g["Pickup"]); len(picked) > 0 {
			p.issue(transform.SeverityWarning, "BlockTimeSpan", l.To, what+" not sent: reservations are picked up on the nights the block loses ("+
				strings.Join(picked, "; ")+"); move or cancel them in OPERA Cloud, then post again")
			plan.KeepEnd(body)
			return nil
		}
		zero := map[string][]string{}
		for _, grid := range []string{"Initial", "Actual"} { // a night opened with ACTUAL alone holds 0 Initial rooms
			for rt, nights := range g[grid] {
				for d, rooms := range nights {
					if rooms > 0 && !slices.Contains(zero[rt], d) {
						zero[rt] = append(zero[rt], d)
					}
				}
			}
		}
		if len(zero) > 0 {
			grid := transform.ZeroGrid(zero)
			err := p.sendGrid(ctx, blockID, opInitial, grid)
			if initialRefused(err) {
				err = p.sendGrid(ctx, blockID, opActual, transform.ActualGrid(grid))
			}
			if err != nil {
				return refused(err)
			}
		}
	}
	raw, err := json.Marshal(l.Body)
	if err != nil {
		return err
	}
	if err := p.opt.Cloud.UpdateBlock(ctx, blockID, raw); err != nil {
		return refused(schedulesErr("putBlock", err))
	}
	return nil
}

// sendRates gives a block past its start status the V5 rates of the nights it keeps. Past the
// start status the grid step sends only the nights it opens, so the nights the block
// keeps whose rates differ get one putBlockAllocation with the RATES group only: no rooms are
// sent (UAT: accepted, rooms unchanged). They differ after a shift, because OPERA's putBlockShift
// sets every rate of the block to 0 (phase 59l, decisions.md 2026-12-11: 168370 DEF, 168372 INQ),
// or because the V5 rates changed (phase 59m, user 2026-12-11: UAT 168573 DEF took the new rates
// on nights with and without pickup). A reservation already picked up keeps its own rate (fixed:
// OPERA did not change 1070003), so without a shift a warning names the picked-up nights whose
// rate changed; after a shift those reservations were moved and updated from their own exports
// (phase 19f). A definite refusal is a warning naming the block and the update goes on (the grid
// step's warning then lists the rates); its job (StepBlockRates) stays failed, so the next post's
// version check reopens the update and the rates are sent again without a new shift (user,
// 2026-12-11, as a refused length change). Other errors end the update (retried). It returns the
// rates sent (nil: none).
func (p *blockPoster) sendRates(ctx context.Context, blockID string, plan transform.BlockUpdatePlan, shifted, owed bool) (*transform.BlockBody, error) {
	st := p.opt.Store
	kept := &transform.BlockBody{Grid: plan.KeptGrid()}
	want := kept.GridRates()
	held, err := p.heldRates(ctx, blockID, want)
	if err != nil {
		return nil, err
	}
	differ := rateNightsDiffering(want, held)
	if len(differ) == 0 && !shifted && !owed {
		return nil, nil // nothing to send and nothing to record
	}
	var picked []string
	if len(differ) > 0 && !shifted {
		if picked, err = p.pickedUp(ctx, blockID, differ); err != nil {
			return nil, err
		}
	}
	ctx = store.WithJob(ctx, store.EntityBlock, p.src.code, store.StepBlockRates)
	// The hash names the export and the start the rates are for: a later shift is a new job.
	j, err := st.Requeue(ctx, store.EntityBlock, p.src.code, store.StepBlockRates, p.src.file, p.hash+"|"+plan.Start, 0)
	if err != nil {
		return nil, err
	}
	if j.Status == store.Done && len(differ) == 0 {
		return nil, nil
	}
	if j.Status == store.Done {
		// Sent for this version already, but the block holds other rates now (changed in OPERA
		// Cloud since): a done job cannot begin again as it is (phase 61c).
		if j, err = st.Reopen(ctx, j, "the block does not hold the V5 rates; sent again"); err != nil {
			return nil, err
		}
	}
	if j, err = st.Begin(ctx, j); err != nil {
		return nil, err
	}
	if len(differ) == 0 { // the block holds the V5 rates (set in OPERA Cloud meanwhile): nothing to send
		_, err := st.Done(ctx, j, blockID)
		return nil, err
	}
	rates := &transform.BlockBody{Grid: transform.RatesOnly(kept.Grid, differ)}
	raw, err := json.Marshal(rates.GridRequest(p.opt.Block.HotelID, blockID))
	if err != nil {
		return nil, err
	}
	if err := p.opt.Cloud.SetBlockAllocation(ctx, blockID, raw); err != nil {
		err = schedulesErr("putBlockAllocation", err)
		cause := store.Scrub(err.Error())
		if !ohip.Definite(err) {
			if _, e := st.Unknown(ctx, j, cause); e != nil {
				return nil, e
			}
			return nil, err
		}
		what := "OPERA Cloud refused the V5 rates: "
		if shifted {
			what = "OPERA Cloud set the rates to 0 when it shifted the block and refused the V5 rates sent again: "
		}
		p.issue(transform.SeverityWarning, "InventoryBlocks", "", "block "+p.src.code+" ("+blockID+"): "+what+err.Error()+"; tried again on the next post")
		_, err = st.Fail(ctx, j, cause)
		return nil, err
	}
	if _, err := st.Done(ctx, j, blockID); err != nil {
		return nil, err
	}
	if len(picked) > 0 {
		p.issue(transform.SeverityWarning, "InventoryBlocks", "", "block "+p.src.code+" ("+blockID+"): V5 rates sent on nights with reservations picked up ("+
			strings.Join(picked, "; ")+"); OPERA Cloud keeps the rate of those reservations: change them in OPERA Cloud if they should take the new block rate")
	}
	return rates, nil
}

// pickedUp lists the nights of differ that hold picked-up reservations: "<night> <room type>:
// <rooms>", sorted.
func (p *blockPoster) pickedUp(ctx context.Context, blockID string, differ map[string]map[string]bool) ([]string, error) {
	nights := map[string]map[string]int{}
	for rt, ns := range differ {
		nights[rt] = map[string]int{}
		for n := range ns {
			nights[rt][n] = 1
		}
	}
	from, n := gridSpan(nights)
	g, err := p.opt.Cloud.BlockGrid(ctx, blockID, from, n, "Pickup")
	if err != nil {
		return nil, err
	}
	in := map[string]map[string]int{}
	for rt, ns := range g["Pickup"] {
		for d, rooms := range ns {
			if differ[rt][d] {
				if in[rt] == nil {
					in[rt] = map[string]int{}
				}
				in[rt][d] = rooms
			}
		}
	}
	return roomNights(in), nil
}

// ratesOwed: the rates of an earlier post were not sent (refused or answer lost), so the next
// update sends them although the block does not move now.
func (p *blockPoster) ratesOwed(ctx context.Context) (bool, error) {
	j, ok, err := p.opt.Store.Get(ctx, store.EntityBlock, p.src.code, store.StepBlockRates)
	return ok && j.Status != store.Done, err
}

// roomNights lists the nights holding rooms: "<night> <room type>: <rooms>", sorted.
func roomNights(g map[string]map[string]int) []string {
	var out []string
	for rt, nights := range g {
		for d, rooms := range nights {
			if rooms > 0 {
				out = append(out, d+" "+rt+": "+strconv.Itoa(rooms))
			}
		}
	}
	sort.Strings(out)
	return out
}

// gridChanges lists the nights of grid whose rooms or rates the block does not hold, with the
// rooms it holds on them.
func (p *blockPoster) gridChanges(ctx context.Context, blockID string, grid *transform.BlockBody) ([]string, map[string]map[string]int, error) {
	want := grid.GridRooms()
	if len(want) == 0 {
		return nil, nil, nil
	}
	held, err := p.roomsInBlock(ctx, blockID, want)
	if err != nil {
		return nil, nil, err
	}
	diff := gridDiff(want, held)
	rates, err := p.rateCheck(ctx, blockID, grid.GridRates())
	if err != nil {
		return nil, nil, err
	}
	return append(diff, rates...), held, nil
}

// updateGrid sends the V5 grid when it differs from what the block holds and the block is
// still in its start status. Past it, a different grid is a warning (the hotel sets it), except
// on the nights that hold no rooms in OPERA Cloud: those a longer block gains (phase 59j) and
// those an earlier update left empty (phase 61c, emptyNights). They get the V5 grid as INITIAL,
// then the same nights as ACTUAL, without which OPERA refuses reservations on them (decisions.md
// 2026-12-10). Where OPERA refuses INITIAL (BLK00062), ACTUAL alone opens them. The rates are
// compared too (phase 36c). It returns the grid sent (nil: nothing sent).
func (p *blockPoster) updateGrid(ctx context.Context, blockID string, body *transform.BlockBody, plan transform.BlockUpdatePlan, status string) (*transform.BlockBody, error) {
	pastStart := !strings.EqualFold(status, body.StartStatus())
	grid := &transform.BlockBody{Grid: plan.Grid}
	if pastStart {
		diff, _, err := p.gridChanges(ctx, blockID, &transform.BlockBody{Grid: plan.KeptGrid()})
		if err != nil {
			return nil, err
		}
		if len(diff) > 0 {
			p.issue(transform.SeverityWarning, "InventoryBlocks", "", "room grid changed in V5 but the block is "+status+", past its start status "+
				body.StartStatus()+", where OPERA Cloud stores the rooms but refuses reservations on them: set the grid in OPERA Cloud ("+strings.Join(diff, "; ")+")")
		}
		grid = &transform.BlockBody{Grid: plan.AddedGrid()}
	}
	diff, held, err := p.gridChanges(ctx, blockID, grid)
	if err != nil || len(diff) == 0 {
		return nil, err
	}
	want := grid.GridRooms()
	from, nights := gridSpan(want)
	avail, err := p.opt.Cloud.GetAvailability(ctx, from, from.AddDate(0, 0, nights-1))
	if err != nil {
		return nil, err
	}
	if short := gridShortfalls(want, held, avail); len(short) > 0 {
		return nil, invalidUpdateErr("the house lacks rooms for the new grid, not sent (free rooms or raise the sell limit in OPERA Cloud, then run again): " + strings.Join(short, "; "))
	}
	err = p.sendGrid(ctx, blockID, opInitial, grid.Grid)
	if pastStart && (err == nil || initialRefused(err)) {
		err = p.sendGrid(ctx, blockID, opActual, transform.ActualGrid(grid.Grid))
	}
	if err != nil {
		return nil, err
	}
	if len(plan.Empty) > 0 {
		p.issue(transform.SeverityWarning, "InventoryBlocks", "", "block "+p.src.code+" ("+blockID+"): OPERA Cloud held no rooms on nights where V5 has rooms ("+
			nightList(plan.Empty)+"): these nights are opened with the V5 rooms and rates")
	}
	return grid, nil
}

// warnRemovedRooms lists the room type nights of the block, within the V5 dates, that hold rooms
// the export does not have (phase 62f, R-10): the grid compare looks only at the nights V5 sends,
// so a room type or night removed in V5 would stay blocked without a word. Nothing is released:
// the hotel may have added the rooms itself. A night sent with 0 rooms is the grid step's.
func (p *blockPoster) warnRemovedRooms(ctx context.Context, blockID string, body *transform.BlockBody) error {
	span := body.Blocks.BlockInfo[0].Block.BlockDetails.TimeSpan
	from, err := time.Parse(time.DateOnly, span.StartDate)
	if err != nil {
		return err
	}
	to, err := time.Parse(time.DateOnly, span.EndDate) // the departure date: not a night
	if err != nil {
		return err
	}
	nights := int(to.Sub(from).Hours() / 24)
	if nights <= 0 {
		return nil
	}
	g, err := p.opt.Cloud.BlockGrid(ctx, blockID, from, nights, "Actual")
	if err != nil {
		return err
	}
	want, more := body.GridRooms(), map[string]map[string]int{}
	for rt, held := range g["Actual"] {
		for n, rooms := range held {
			if _, sent := want[rt][n]; !sent {
				if more[rt] == nil {
					more[rt] = map[string]int{}
				}
				more[rt][n] = rooms
			}
		}
	}
	if list := roomNights(more); len(list) > 0 {
		p.issue(transform.SeverityWarning, "InventoryBlocks", "", "block "+p.src.code+" ("+blockID+"): OPERA Cloud holds rooms that are not in the V5 export; left as they are (release them in OPERA Cloud): "+strings.Join(list, "; "))
	}
	return nil
}

// The two grid calls as errors name them: past the start status a message must tell them apart.
const (
	opInitial = "putBlockAllocation"
	opActual  = "putBlockAllocation (ACTUAL)"
)

// sendGrid sends one putBlockAllocation; op names it in the error.
func (p *blockPoster) sendGrid(ctx context.Context, blockID, op string, grid []transform.BlockGridRoomType) error {
	raw, err := json.Marshal((&transform.BlockBody{Grid: grid}).GridRequest(p.opt.Block.HotelID, blockID))
	if err != nil {
		return err
	}
	if err := p.opt.Cloud.SetBlockAllocation(ctx, blockID, raw); err != nil {
		return schedulesErr(op, err)
	}
	return nil
}

// initialRefused: OPERA does not take INITIAL rooms in the block's status ("Grid type INITIAL is
// not allowed for block status O and allocation class REGULAR_BOOKING", BLK00062: UAT HRSSG
// 173629 DEF, 2026-12-22; on 2026-12-10 it still took them on a DEF block).
func initialRefused(err error) bool {
	var he *ohip.HTTPError
	return errors.As(err, &he) && strings.Contains(he.Detail, "BLK00062")
}

// emptyNights lists the nights the block keeps on which V5 has rooms and the block holds none, of
// any room type, in its Initial, Actual and Pickup grids (phase 61c, decisions.md 2026-12-22): an
// earlier update moved the end, then its rooms were not taken (refused, house full, answer lost).
// A night with any room in OPERA Cloud is not listed: a changed room count stays the hotel's.
// Only a block past its start status that has its V5 status is looked at: in the start status the
// whole grid is sent, and a block the hotel cancelled in OPERA Cloud must not get rooms again. A
// block whose status still changes is looked at by the next run (blockVerify).
func (p *blockPoster) emptyNights(ctx context.Context, blockID string, body *transform.BlockBody, plan transform.BlockUpdatePlan, status string) (map[string]bool, error) {
	if to, _ := body.Target(); strings.EqualFold(status, body.StartStatus()) || !strings.EqualFold(status, to) {
		return nil, nil
	}
	want := (&transform.BlockBody{Grid: plan.KeptGrid()}).GridRooms()
	empty := map[string]bool{}
	for _, nights := range want {
		for n, rooms := range nights {
			if rooms > 0 {
				empty[n] = true
			}
		}
	}
	if len(empty) == 0 {
		return nil, nil
	}
	from, nights := gridSpan(want)
	held, err := p.opt.Cloud.BlockGrid(ctx, blockID, from, nights, "Initial", "Actual", "Pickup")
	if err != nil {
		return nil, err
	}
	for _, grid := range held {
		for _, nights := range grid {
			for n, rooms := range nights {
				if rooms > 0 {
					delete(empty, n)
				}
			}
		}
	}
	return empty, nil
}

func nightList(nights map[string]bool) string {
	return strings.Join(slices.Sorted(maps.Keys(nights)), ", ")
}

// matchUpdate (phase 59h): a block found in OPERA Cloud by its code is compared with this export
// (blockVerify: dates, status, header; the grid stays with the grid step) and updated when it
// differs; see updateMatched.
func (p *blockPoster) matchUpdate(ctx context.Context, created store.Job, hash string) outcome {
	raw := p.blockVersion()
	if raw == nil {
		return outSkipped // invalid or ended now: not compared, as a re-send (phase 47)
	}
	c := change{
		entity: store.EntityBlock, srcID: p.src.code, file: p.src.file, fileHash: hash, label: "block",
		created: created, issue: p.issue, oxiLabel: p.src.block.Label, raw: raw,
		update: p.blockUpdater(), gate: p.blockGate(),
	}
	o := updateMatched(ctx, p.opt, c, p.blockVerify())
	p.opt.Log("block %s: found by its code as %s, compared: %s", p.src.code, created.DstID, outcomeName(o))
	return o
}

// blockVerify checks a block version recorded as sent against the cloud: dates, status and
// header fields (not the grid, which past the start status is the hotel's), whether the rates of
// an earlier post are still owed (phases 59l and 59m: refused, so sent again), and whether a
// night holds no rooms at all (phase 61c: before it, an update whose rooms were refused was
// recorded as done by the next run, with a warning only).
func (p *blockPoster) blockVerify() func(context.Context, string) (string, error) {
	return func(ctx context.Context, blockID string) (string, error) {
		cloud, err := p.readBlock(ctx, blockID)
		if err != nil {
			return "", err
		}
		body, plan, err := p.plan(cloud, blockID, false)
		if err != nil {
			return "", nil // the update reports the invalid version
		}
		diff := transform.CheckBlockUpdate(plan, cloud)
		owed, err := p.ratesOwed(ctx)
		if err != nil {
			return "", err
		}
		if owed {
			diff = append(diff, "the V5 rates were not sent (refused on an earlier post)")
		}
		empty, err := p.emptyNights(ctx, blockID, body, plan, cloud.Status)
		if err != nil {
			return "", err
		}
		if len(empty) > 0 {
			diff = append(diff, "no rooms on "+nightList(empty)+", V5 has rooms there")
		}
		if plan.Shift != nil {
			diff = append(diff, "start "+cloud.Start+", V5 "+plan.Shift.Criteria.NewStartDate)
		}
		return strings.Join(diff, "; "), nil
	}
}

// planBlockUpdate (phase 19e): a block in the cloud whose export and version changed plans its
// putBlock. Dates, grid and status are compared with getBlock at post time, so only the header
// is shown and a warning says so.
func planBlockUpdate(ctx context.Context, src blockSource, opt transform.BlockOptions, st *store.Store, ag again) ([]Request, []transform.Problem) {
	created, ok, err := st.Get(ctx, store.EntityBlock, src.code, store.StepCreate)
	if err != nil || !ok || created.AwaitsVersion() {
		return nil, nil
	}
	if transform.BlockCancelled(src.block, opt) {
		return planBlockCancel(ctx, src, opt, st, created)
	}
	unchanged := created.FileHash == (&fileHashes{}).of(src.file)
	if unchanged && matchOpen(ctx, st, created) {
		return nil, []transform.Problem{{Severity: transform.SeverityWarning, Problem: matchOpenProblem("block", "its code", created.DstID, "getBlock",
			"putBlockShift, putBlock (dates, header), putBlockAllocation, putBlockStatus as needed")}}
	}
	if ag.skip(unchanged, false) {
		return nil, nil
	}
	v := transform.BlockVersionOf(src.block, opt)
	body, ps := transform.Block(src.block, opt)
	if v == nil || body == nil || transform.HasErrors(ps) {
		if unchanged {
			return nil, nil // a re-send of a version invalid or ended now: not sent again (phase 47)
		}
		return nil, append(ps, transform.Problem{Severity: transform.SeverityWarning,
			Problem: "export changed since the block was posted (cloud ID " + created.DstID + "); the new version is invalid or ended, not updated"})
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, nil
	}
	sent := versionSent(ctx, st, store.EntityBlock, src.code, bodyHash(raw))
	if ag.skip(unchanged, sent) {
		return nil, nil // this version is in OPERA Cloud already
	}
	what := "export changed: block " + created.DstID + " is updated"
	if resent := ag.note(unchanged, sent, "block "+created.DstID); resent != "" {
		what = resent
	}
	d := body.Blocks.BlockInfo[0].Block.BlockDetails
	plan, _ := transform.BlockUpdate(body, transform.CloudBlock{Start: d.TimeSpan.StartDate, End: d.TimeSpan.EndDate}, created.DstID, opt.HotelID, "")
	return []Request{{
		Entity: store.EntityBlock, SrcID: src.code, File: src.file,
		Operation: "putBlock", Method: "PUT", Path: "/blk/v1/hotels/" + opt.HotelID + "/blocks/" + created.DstID, Body: plan.Header,
	}}, append(ps, transform.Problem{Severity: transform.SeverityWarning, Problem: what +
		"; getBlock at post time decides the shift (putBlockShift; OPERA sets the block's rates to 0), the rates (past the start status " +
		"the V5 rates of the nights whose rates differ, after a shift or a V5 rate change, putBlockAllocation RATES only; reservations picked up keep their rate), the length (putBlock timeSpan; a shorter block first gets 0 rooms on the nights it loses, " +
		"and keeps its end when reservations are picked up on them), the grid (putBlockAllocation: in the start status, and past it the nights a longer block gains or holds no rooms on, INITIAL then ACTUAL, or ACTUAL alone where OPERA Cloud refuses INITIAL) " +
		"and the status (putBlockStatus)"},
		transform.Problem{Severity: transform.SeverityWarning, Problem: "if OPERA Cloud refuses the shift of block " + created.DstID +
			" because it holds reservations (BLK11043), the post takes them out of the block (putReservation), shifts it, updates each from its export and links it back; " +
			"only when every active reservation of the block was posted by this tool and its export in the same run is in the block and inside the new dates"})
}
