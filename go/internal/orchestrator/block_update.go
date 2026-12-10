package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Block update (phase 19e): a block in the cloud whose export changed is shifted when its V5
// start moved (putBlockShift), gets its header fields (putBlock), its grid while it is in its
// start status (putBlockAllocation) and its V5 status (putBlockStatus); then it is read back.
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
		if err := send("putBlock", plan.Header, p.opt.Cloud.UpdateBlock); err != nil {
			return err
		}
		gridSent, err := p.updateGrid(ctx, blockID, body, plan, cloud.Status)
		if err != nil {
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
			from, nights := gridSpan(rooms)
			held, err := p.opt.Cloud.BlockInventory(ctx, blockID, from, nights)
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

// updateGrid sends the V5 grid when it differs from what the block holds and the block is
// still in its start status; past it, a different grid is a warning (the hotel sets it). The
// rates are compared too (phase 36c). It returns the grid sent (nil: nothing sent).
func (p *blockPoster) updateGrid(ctx context.Context, blockID string, body *transform.BlockBody, plan transform.BlockUpdatePlan, status string) (*transform.BlockBody, error) {
	grid := &transform.BlockBody{Grid: plan.Grid}
	want := grid.GridRooms()
	if len(want) == 0 {
		return nil, nil
	}
	from, nights := gridSpan(want)
	held, err := p.opt.Cloud.BlockInventory(ctx, blockID, from, nights)
	if err != nil {
		return nil, err
	}
	diff := gridDiff(want, held)
	rates, err := p.rateCheck(ctx, blockID, grid.GridRates())
	if err != nil {
		return nil, err
	}
	diff = append(diff, rates...)
	if len(diff) == 0 {
		return nil, nil
	}
	if !strings.EqualFold(status, body.StartStatus()) {
		p.issue(transform.SeverityWarning, "InventoryBlocks", "", "room grid changed in V5 but the block is "+status+", past its start status "+
			body.StartStatus()+", where OPERA Cloud stores the rooms but refuses reservations on them: set the grid in OPERA Cloud ("+strings.Join(diff, "; ")+")")
		return nil, nil
	}
	avail, err := p.opt.Cloud.GetAvailability(ctx, from, from.AddDate(0, 0, nights-1))
	if err != nil {
		return nil, err
	}
	if short := gridShortfalls(want, held, avail); len(short) > 0 {
		return nil, invalidUpdateErr("the house lacks rooms for the new grid, not sent (free rooms or raise the sell limit in OPERA Cloud, then run again): " + strings.Join(short, "; "))
	}
	raw, err := json.Marshal(grid.GridRequest(p.opt.Block.HotelID, blockID))
	if err != nil {
		return nil, err
	}
	if err := p.opt.Cloud.SetBlockAllocation(ctx, blockID, raw); err != nil {
		return nil, schedulesErr("putBlockAllocation", err)
	}
	return grid, nil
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
// header fields (not the grid, which past the start status is the hotel's).
func (p *blockPoster) blockVerify() func(context.Context, string) (string, error) {
	return func(ctx context.Context, blockID string) (string, error) {
		cloud, err := p.readBlock(ctx, blockID)
		if err != nil {
			return "", err
		}
		_, plan, err := p.plan(cloud, blockID, false)
		if err != nil {
			return "", nil // the update reports the invalid version
		}
		diff := transform.CheckBlockUpdate(plan, cloud)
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
			"putBlockShift, putBlock, putBlockAllocation, putBlockStatus as needed")}}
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
		"; getBlock at post time decides the shift (putBlockShift), the grid (putBlockAllocation, only in the start status) and the status (putBlockStatus)"},
		transform.Problem{Severity: transform.SeverityWarning, Problem: "if OPERA Cloud refuses the shift of block " + created.DstID +
			" because it holds reservations (BLK11043), the post takes them out of the block (putReservation), shifts it, updates each from its export and links it back; " +
			"only when every active reservation of the block was posted by this tool and its export in the same run is in the block and inside the new dates"})
}
