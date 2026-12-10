package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/progress"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Block shift with linked reservations (phase 19f, decisions.md 2026-11-03). OPERA Cloud does
// not shift a block that holds active reservations (BLK11043). When every such reservation is
// one this tool posted and its export in this run is in the block and inside the shifted
// dates, the tool:
//  1. records a block link job for each (so a crash or a lost answer is picked up on the next
//     post: the link step reads the reservation and links it),
//  2. unlinks each (putReservation, the room stay sent back without reservationBlock),
//  3. shifts the block (putBlockShift);
//
// then, later in the run, each reservation is updated from its export without the block (its
// new dates; the update leaves the block out while the link is pending) and the block link step
// links it back. A failed unlink or shift links the reservations back at their old dates and
// fails the block update (tried again on the next post).

// linkedRes is one reservation of the block that is moved with it.
type linkedRes struct {
	cloudID, rid, file string
	stay               json.RawMessage // room stay before the unlink
	inBlock            bool            // the room stay carries the block
	link               store.Job       // its block link job, once recorded
}

// shiftWithReservations runs the flow above. reason != "": a precondition failed and nothing
// was sent (the caller keeps the 19e warning); err: something was sent and failed, rolled back.
func (p *blockPoster) shiftWithReservations(ctx context.Context, blockID string, cloud transform.CloudBlock, plan transform.BlockUpdatePlan) (string, error) {
	todo, reason, err := p.linkedReservations(ctx, blockID, plan)
	if err != nil || reason != "" {
		return reason, err
	}
	if short, err := p.houseShortfalls(ctx, todo); err != nil {
		return "", err
	} else if len(short) > 0 {
		return "the house lacks rooms for its reservations while they are out of the block (" + strings.Join(short, "; ") + ")", nil
	}
	st := p.opt.Store
	var touched []*linkedRes
	for _, r := range todo {
		// The link job first: whatever happens next, the link step links the reservation back.
		hash := p.src.code + "|" + (&fileHashes{}).of(r.file) + "|shift " + plan.Start
		j, err := st.Requeue(ctx, store.EntityReservation, r.rid, store.StepBlockLink, r.file, hash, 0)
		if err == nil && j.Status == store.Done {
			// Closed by an earlier attempt's rollback with the same export and shift.
			j, err = st.Reopen(ctx, j, "taken out of block "+p.src.code+" for its shift to "+plan.Start)
		}
		if err != nil {
			return "", p.rollback(ctx, blockID, touched, err)
		}
		r.link = j
		touched = append(touched, r)
		if !r.inBlock {
			continue // out of the block already (an earlier run stopped after its unlink)
		}
		if err := p.unlink(ctx, blockID, r); err != nil {
			return "", p.rollback(ctx, blockID, touched, err)
		}
	}
	raw, err := json.Marshal(plan.Shift)
	if err != nil {
		return "", p.rollback(ctx, blockID, touched, err)
	}
	if err := p.opt.Cloud.ShiftBlock(ctx, blockID, raw); err != nil {
		return "", p.rollback(ctx, blockID, touched, schedulesErr("putBlockShift", err))
	}
	ids := make([]string, len(todo))
	for i, r := range todo {
		ids[i] = r.cloudID
	}
	p.issue(transform.SeverityWarning, "BlockTimeSpan", plan.Shift.Criteria.NewStartDate, fmt.Sprintf(
		"block shifted from %s to %s with its reservations taken out of it (%s): each is updated from its export, then linked back to the block",
		cloud.Start, plan.Shift.Criteria.NewStartDate, strings.Join(ids, ", ")))
	return "", nil
}

// linkedReservations lists the block's active reservations and checks each can move with it.
func (p *blockPoster) linkedReservations(ctx context.Context, blockID string, plan transform.BlockUpdatePlan) ([]*linkedRes, string, error) {
	listed, err := p.opt.Cloud.BlockReservations(ctx, blockID)
	if err != nil {
		return nil, "", err
	}
	byCloud, err := reservationsByCloudID(ctx, p.opt.Store)
	if err != nil {
		return nil, "", err
	}
	todo, findings := checkShiftReservations(listed, byCloud, p.opt.runReservations, p.src.code, plan)
	if len(findings) > 0 {
		why := make([]string, len(findings))
		for i, f := range findings {
			why[i] = f.text
		}
		return nil, "its reservations are not moved with it: " + strings.Join(why, "; "), nil
	}
	if len(todo) == 0 {
		return nil, "OPERA Cloud lists no active reservation in the block", nil
	}
	for _, r := range todo {
		stay, err := p.opt.Cloud.GetReservationRoomStay(ctx, r.cloudID)
		if err != nil {
			return nil, "", err
		}
		r.stay, r.inBlock = stay, transform.RoomStayHasBlock(stay, blockID)
	}
	return todo, "", nil
}

// shiftFinding is why one reservation of a block keeps the block from being shifted with it.
// fixable: adding or correcting the reservation's export in the run fixes it (validate reports
// an error); otherwise only OPERA Cloud can (a warning: the post sends the rest of the update).
type shiftFinding struct {
	text    string
	fixable bool
}

// checkShiftReservations is the one check of phase 19f, shared by the post and validate: each
// active reservation OPERA lists in the block (listed) must be one this tool posted (byCloud:
// cloud ID -> V5 ID), before arrival, with its export in the run (run: V5 ID -> export) in
// block code and inside the shifted dates. It returns the reservations to move, by cloud ID.
func checkShiftReservations(listed []ohip.BlockReservation, byCloud map[string]string, run map[string]reservationSource, code string, plan transform.BlockUpdatePlan) ([]*linkedRes, []shiftFinding) {
	var todo []*linkedRes
	var out []shiftFinding
	for _, l := range listed {
		switch strings.ToLower(l.Status) {
		case "cancelled", "noshow":
			continue // not active: OPERA does not count it
		}
		rid, ok := byCloud[l.ID]
		if !ok {
			out = append(out, shiftFinding{text: l.ID + " was not posted by this tool"})
			continue
		}
		if !transform.UpdatableStatus(l.Status) {
			out = append(out, shiftFinding{text: l.ID + " (V5 " + rid + ") is " + l.Status})
			continue
		}
		src, ok := run[rid]
		if !ok {
			out = append(out, shiftFinding{text: l.ID + " (V5 " + rid + ") has no export in this run", fixable: true})
			continue
		}
		if c := transform.BlockCodeOf(src.res); !strings.EqualFold(c, code) {
			out = append(out, shiftFinding{text: l.ID + " (V5 " + rid + ") is not in block " + code + " in its export " + filepath.Base(src.file), fixable: true})
			continue
		}
		arrival, departure := transform.StayDates(src.res)
		if arrival == "" || arrival < plan.Start || departure > plan.End {
			out = append(out, shiftFinding{text: fmt.Sprintf("%s (V5 %s) stays %s to %s in its export %s, outside the shifted block (%s to %s)",
				l.ID, rid, arrival, departure, filepath.Base(src.file), plan.Start, plan.End), fixable: true})
			continue
		}
		todo = append(todo, &linkedRes{cloudID: l.ID, rid: rid, file: src.file})
	}
	sort.Slice(todo, func(i, j int) bool { return todo[i].cloudID < todo[j].cloudID })
	return todo, out
}

// runReservationsOf maps the run's reservation exports by V5 ID (the first file of an ID).
func runReservationsOf(reservations []reservationSource) map[string]reservationSource {
	out := map[string]reservationSource{}
	for _, r := range reservations {
		if rid := strings.TrimSpace(r.res.ReservationID); rid != "" {
			if _, dup := out[rid]; !dup {
				out[rid] = r
			}
		}
	}
	return out
}

// lengthCheck says what the post does with the block's V5 length (phase 59j): the nights a
// shorter block loses are read where they are now (before a shift, at the block's cloud start).
func lengthCheck(ctx context.Context, cloud BlockShiftCloud, blockID string, read *ohip.BlockRead, plan transform.BlockUpdatePlan) (string, string, error) {
	l := plan.Length
	what := "block " + blockID + ": end " + l.From + " to " + l.To + " (V5 length)"
	from, n := l.Removed()
	if n == 0 {
		return transform.SeverityWarning, what + ": sent (putBlock timeSpan); the nights it gains get the V5 grid (INITIAL, then ACTUAL past the start status)", nil
	}
	at, _ := time.Parse(time.DateOnly, from)
	if plan.Shift != nil {
		s, _ := time.Parse(time.DateOnly, read.Start)
		e, _ := time.Parse(time.DateOnly, plan.Start)
		at = at.Add(s.Sub(e))
	}
	g, err := cloud.BlockGrid(ctx, blockID, at, n, "Pickup")
	if err != nil {
		return "", "", err
	}
	if picked := roomNights(g["Pickup"]); len(picked) > 0 {
		return transform.SeverityWarning, what + ": not sent, reservations are picked up on the nights the block loses (" + strings.Join(picked, "; ") +
			"); move or cancel them in OPERA Cloud", nil
	}
	return transform.SeverityWarning, what + ": sent (putBlock timeSpan) after the nights it loses are set to 0 rooms", nil
}

// BlockShiftCloud is what CheckBlockShifts reads (GETs only).
type BlockShiftCloud interface {
	ReadBlock(ctx context.Context, blockID string) (*ohip.BlockRead, error)
	BlockReservations(ctx context.Context, blockID string) ([]ohip.BlockReservation, error)
	BlockGrid(ctx context.Context, blockID string, arrival time.Time, nights int, criteria ...string) (map[string]map[string]map[string]int, error)
}

// CheckBlockShifts is online validate's side of phase 19f (setting updateChangedRecords on):
// for each block of files already in the cloud whose V5 start moved (the post will shift it),
// it reads the block's reservations and reports, with the post's own check, every reservation
// that keeps it from moving them: an error when the run lacks or has a wrong export of it
// (add or fix the file), a warning when only OPERA Cloud can change it (made by the hotel, in
// house). bopt.BusinessDate must be the cloud's. Nil store: nothing was posted, nothing to say.
// It also says what the post does with a changed length (phase 59j): sent, or not sent because
// reservations are picked up on the nights the block loses.
func CheckBlockShifts(ctx context.Context, cloud BlockShiftCloud, st *store.Store, files []string, ropt transform.ReservationOptions, bopt transform.BlockOptions) ([]Issue, error) {
	if st == nil {
		return nil, nil
	}
	_, reservations, blocks, _, _, _ := collectSources(ctx, files, ropt)
	run := runReservationsOf(reservations)
	bopt.ProfileID = profileID(st)
	var byCloud map[string]string
	var out []Issue
	for i, b := range blocks {
		progress.Report(ctx, progress.Shifts, i+1, len(blocks)) // phase 20w
		created, ok, err := st.Get(ctx, store.EntityBlock, b.code, store.StepCreate)
		if err != nil {
			return nil, err
		}
		if !ok || created.Status != store.Done || created.DstID == "" {
			continue
		}
		body, ps := transform.Block(b.block, bopt)
		if body == nil || transform.HasErrors(ps) {
			continue // reported by the offline checks
		}
		read, err := cloud.ReadBlock(ctx, created.DstID)
		if err != nil {
			return nil, err
		}
		if read == nil {
			continue
		}
		plan, _ := transform.BlockUpdate(body, cloudBlockOf(read), created.DstID, bopt.HotelID, bopt.BusinessDate)
		if plan.Length != nil {
			severity, problem, err := lengthCheck(ctx, cloud, created.DstID, read, plan)
			if err != nil {
				return nil, err
			}
			out = append(out, Issue{Code: plan.End, Entity: store.EntityBlock, Field: "BlockTimeSpan", File: b.file, Problem: problem, Severity: severity, SrcID: b.code})
		}
		if plan.Shift == nil {
			continue
		}
		listed, err := cloud.BlockReservations(ctx, created.DstID)
		if err != nil {
			return nil, err
		}
		if byCloud == nil {
			if byCloud, err = reservationsByCloudID(ctx, st); err != nil {
				return nil, err
			}
		}
		todo, findings := checkShiftReservations(listed, byCloud, run, b.code, plan)
		issue := func(severity, problem string) {
			out = append(out, Issue{Code: plan.Start, Entity: store.EntityBlock, Field: "BlockTimeSpan", File: b.file, Problem: problem, Severity: severity, SrcID: b.code})
		}
		what := "block " + created.DstID + " moves from " + read.Start + " to " + plan.Start
		for _, f := range findings {
			if f.fixable {
				issue(transform.SeverityError, what+" with its reservations, but "+f.text+": add the reservation's newest export to this run")
			} else {
				issue(transform.SeverityWarning, what+", but "+f.text+": OPERA Cloud will not shift the block while it holds it; the rest of the update is sent")
			}
		}
		if len(findings) == 0 && len(todo) > 0 {
			ids := make([]string, len(todo))
			for i, r := range todo {
				ids[i] = r.cloudID
			}
			issue(transform.SeverityWarning, what+": its reservations ("+strings.Join(ids, ", ")+") are taken out of the block, updated from their exports in this run and linked back")
		}
	}
	return out, nil
}

// reservationsByCloudID maps the cloud ID of every reservation this tool created to its V5 ID.
func reservationsByCloudID(ctx context.Context, st *store.Store) (map[string]string, error) {
	jobs, err := st.Jobs(ctx, time.Time{}, time.Time{})
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, j := range jobs {
		if j.Entity == store.EntityReservation && j.Step == store.StepCreate && j.Status == store.Done && j.DstID != "" {
			out[j.DstID] = j.SrcID
		}
	}
	return out, nil
}

// houseShortfalls: out of the block, each reservation takes a house room on its nights while
// the block still holds its rooms; the house must have one free per night and room type.
func (p *blockPoster) houseShortfalls(ctx context.Context, todo []*linkedRes) ([]string, error) {
	need := map[string]map[string]int{} // room type -> night -> rooms
	var first, last string
	for _, r := range todo {
		if !r.inBlock {
			continue
		}
		for n, rt := range transform.RoomStayNights(r.stay) {
			if need[rt] == nil {
				need[rt] = map[string]int{}
			}
			need[rt][n]++
			if first == "" || n < first {
				first = n
			}
			if n > last {
				last = n
			}
		}
	}
	if first == "" {
		return nil, nil
	}
	from, err1 := time.Parse(time.DateOnly, first)
	to, err2 := time.Parse(time.DateOnly, last)
	if err := errors.Join(err1, err2); err != nil {
		return nil, err
	}
	avail, err := p.opt.Cloud.GetAvailability(ctx, from, to)
	if err != nil {
		return nil, err
	}
	return gridShortfalls(need, nil, avail), nil
}

// unlink takes the block off a reservation and reads it back. A lost answer is read: the
// reservation out of the block is an unlink done.
func (p *blockPoster) unlink(ctx context.Context, blockID string, r *linkedRes) error {
	raw, err := transform.BlockUnlinkBody(p.opt.Block.HotelID, r.cloudID, r.stay)
	if err != nil {
		return fmt.Errorf("unlink reservation %s: %w", r.cloudID, err)
	}
	sent := p.opt.Cloud.UpdateReservation(ctx, r.cloudID, raw)
	if sent != nil && ohip.Definite(sent) {
		return fmt.Errorf("unlink reservation %s from block %s: %w", r.cloudID, blockID, sent)
	}
	after, err := p.opt.Cloud.GetReservationRoomStay(ctx, r.cloudID)
	if err != nil {
		return fmt.Errorf("unlink reservation %s: read back: %w", r.cloudID, err)
	}
	if transform.RoomStayHasBlock(after, blockID) {
		if sent != nil {
			return fmt.Errorf("unlink reservation %s from block %s: %w", r.cloudID, blockID, sent)
		}
		return readBackError("unlink accepted by OHIP but reservation " + r.cloudID + " is still in block " + blockID)
	}
	return nil
}

// rollback puts every reservation whose link job was recorded back in the block at its old
// dates (the block was not shifted) and closes its link job; one still in the block only has
// its job closed. One that cannot be linked keeps its job, which the link step tries again.
// It returns cause, which fails the block update (tried again on the next post).
func (p *blockPoster) rollback(ctx context.Context, blockID string, touched []*linkedRes, cause error) error {
	st := p.opt.Store
	for _, r := range touched {
		err := func() error {
			now, err := p.opt.Cloud.GetReservationRoomStay(ctx, r.cloudID)
			if err != nil {
				return err
			}
			if !transform.RoomStayInBlock(now, blockID) {
				raw, err := transform.BlockLinkBody(p.opt.Block.HotelID, r.cloudID, now, blockID)
				if err != nil {
					return err
				}
				sent := p.opt.Cloud.UpdateReservation(ctx, r.cloudID, raw)
				if now, err = p.opt.Cloud.GetReservationRoomStay(ctx, r.cloudID); err != nil {
					return err
				}
				if !transform.RoomStayInBlock(now, blockID) {
					if sent != nil {
						return sent
					}
					return errors.New("accepted, but the reservation is not in the block on every night")
				}
			}
			j, err := st.Begin(ctx, r.link)
			if err == nil {
				_, err = st.Done(ctx, j, r.cloudID)
			}
			return err
		}()
		if err != nil {
			p.issue(transform.SeverityError, blockLinkField, p.src.code, "reservation "+r.cloudID+" is out of block "+blockID+
				" after the block shift failed, not linked back ("+store.Scrub(err.Error())+"); the block link step tries again")
		}
	}
	return cause
}
