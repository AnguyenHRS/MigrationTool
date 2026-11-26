package orchestrator

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// BlockLinkCounts are the outcomes of the block links of a run (reservations posted before
// their block existed). Fields are in sorted key order.
type BlockLinkCounts struct {
	Created    int `json:"created"`
	Existing   int `json:"existing"` // already in the block (this or an earlier run)
	Failed     int `json:"failed"`
	Unfinished int `json:"unfinished"`
	Waiting    int `json:"waiting"` // the block is not in the cloud yet
}

const blockLinkField = "RoomStay/inventoryBlockCode"

func (c *BlockLinkCounts) add(o outcome) {
	switch o {
	case outCreated:
		c.Created++
	case outMatched, outSkipped:
		c.Existing++
	case outFailed, outInvalid:
		c.Failed++
	case outUnfinished:
		c.Unfinished++
	case outWaiting:
		c.Waiting++
	}
}

// laterBlockID is blockID for a reservation create, except that the blocks in later (not in
// the cloud yet, "block:<code>") give "": the reservation is posted without them.
func laterBlockID(st *store.Store, later []string) func(string) string {
	ids := blockID(st)
	return func(code string) string {
		for _, l := range later {
			if l == "block:"+code {
				return ""
			}
		}
		return ids(code)
	}
}

// withShareBlock adds to later the block a joining share leg is created without (setting
// shareWithoutBlock, phase 38a test B6), so its block link job is recorded like that of a
// reservation whose block is not in the cloud yet.
func withShareBlock(later []string, r *oxi.Reservation, ropt transform.ReservationOptions) []string {
	code := transform.ShareLeavesBlock(r, ropt)
	if code == "" || slices.Contains(later, "block:"+code) {
		return later
	}
	return append(later, "block:"+code)
}

// shareJoinOpen tells whether the reservation is a joining share leg whose join is not done:
// with shareWithoutBlock its block link waits for the join (phase 38a test B6).
func shareJoinOpen(ctx context.Context, st *store.Store, rid string) bool {
	j, ok, err := st.Get(ctx, store.EntityReservation, rid, store.StepCombineShare)
	return err == nil && ok && j.Status != store.Done
}

// enqueueBlockLink records that the reservation must be linked to its block once the block
// is posted (decisions.md 2026-10-22); the job waits on the block. A reservation has one
// block (the first room stay's).
func (p *resPoster) enqueueBlockLink(ctx context.Context, later []string, hash string) error {
	if len(later) == 0 {
		return nil
	}
	code := strings.TrimPrefix(later[0], "block:")
	st := p.opt.Store
	j, err := st.Enqueue(ctx, store.EntityReservation, p.rid, store.StepBlockLink, p.src.file, code+"|"+hash)
	if err != nil {
		return err
	}
	if j.Status == store.Pending {
		if _, err := st.Wait(ctx, j, []string{later[0]}); err != nil {
			return err
		}
	}
	return nil
}

// linkBlocks links every reservation of the store whose block link is not done and whose
// block is now in the cloud, whether or not the reservation is in this run's export: the
// block may come in a later export. Nil counts: the store has no block link.
func linkBlocks(ctx context.Context, opt PostOptions) (*BlockLinkCounts, []Issue, error) {
	jobs, err := opt.Store.Jobs(ctx, time.Time{}, time.Time{})
	if err != nil {
		return nil, nil, err
	}
	var todo []store.Job
	for _, j := range jobs {
		if j.Entity == store.EntityReservation && j.Step == store.StepBlockLink && j.Status != store.Done {
			todo = append(todo, j)
		}
	}
	if len(todo) == 0 {
		return nil, nil, nil
	}
	// Each link changes its block's pickup, so OPERA locks the block while one is sent: links to
	// the same block go one after another (UAT answered "Record is locked; GEN09996" to the 4th
	// of 4 sent at once, 2026-11-06). Different blocks still go in parallel.
	var groups [][]int
	byBlock := map[string]int{}
	for i, j := range todo {
		code, _, _ := strings.Cut(j.FileHash, "|")
		g, ok := byBlock[code]
		if !ok {
			g = len(groups)
			byBlock[code] = g
			groups = append(groups, nil)
		}
		groups[g] = append(groups[g], i)
	}
	results := make([]jobResult, len(todo))
	// A group whose task panics (phase 32b) leaves its records unfinished, not "created".
	for i := range results {
		results[i] = unfinishedResult()
	}
	runPool(ctx, opt.Workers, len(groups), func(ctx context.Context, g int) {
		for _, i := range groups[g] {
			results[i] = linkBlock(ctx, todo[i], opt)
		}
	})
	counts := &BlockLinkCounts{}
	var issues []Issue
	for _, r := range results {
		issues = append(issues, r.problems...)
		counts.add(r.profile)
	}
	return counts, issues, nil
}

// linkBlock reads the cloud reservation first (a lost answer or a re-run never sends the link
// twice), sends its room stay back with the block on every night and reads it back.
func linkBlock(ctx context.Context, j store.Job, opt PostOptions) jobResult {
	ctx = store.WithJob(ctx, store.EntityReservation, j.SrcID, store.StepBlockLink)
	st := opt.Store
	code, _, _ := strings.Cut(j.FileHash, "|")
	p := &resPoster{opt: opt, src: reservationSource{file: j.File}, rid: j.SrcID}
	issue := func(severity, problem string) {
		p.issue(severity, blockLinkField, code, problem)
	}
	o := func() outcome {
		if j.Status == store.Failed {
			var err error
			if j, err = st.Retry(ctx, j); err != nil {
				issue(transform.SeverityError, err.Error())
				return outFailed
			}
		}
		cloudID, ok, err := st.DstID(ctx, store.EntityReservation, j.SrcID)
		if err != nil {
			issue(transform.SeverityError, err.Error())
			return outFailed
		}
		if !ok {
			issue(transform.SeverityPending, "block link waits until the reservation is posted")
			return outWaiting
		}
		if !blockReady(ctx, st, code) {
			if j.Status == store.Pending {
				if _, err := st.Wait(ctx, j, []string{"block:" + code}); err != nil {
					issue(transform.SeverityError, err.Error())
					return outFailed
				}
			}
			issue(transform.SeverityPending, "block "+code+" is not in the cloud yet: reservation "+cloudID+" is posted without it and linked once the block is posted")
			return outWaiting
		}
		if opt.Reservation.ShareWithoutBlock && shareJoinOpen(ctx, st, j.SrcID) {
			issue(transform.SeverityPending, "block link of reservation "+cloudID+" waits until its share is joined (setting shareWithoutBlock)")
			return outWaiting
		}
		blockCloud, _, err := st.DstID(ctx, store.EntityBlock, code)
		if err != nil {
			issue(transform.SeverityError, err.Error())
			return outFailed
		}
		if j.Status == store.Waiting {
			if j, err = st.Release(ctx, j); err != nil {
				issue(transform.SeverityError, err.Error())
				return outFailed
			}
		}
		if j, err = st.Begin(ctx, j); err != nil {
			issue(transform.SeverityError, err.Error())
			return outFailed
		}
		unknown := func(cause string) outcome {
			cause = p.scrub(cause)
			issue(transform.SeverityError, cause+"; checked on the next run")
			if _, err := st.Unknown(ctx, j, cause); err != nil {
				issue(transform.SeverityError, err.Error())
			}
			return outUnfinished
		}
		fail := func(cause string) outcome {
			cause = p.scrub(cause)
			issue(transform.SeverityError, cause)
			if _, err := st.Fail(ctx, j, cause); err != nil {
				issue(transform.SeverityError, err.Error())
			}
			return outFailed
		}
		done := func(o outcome) outcome {
			if _, err := st.Done(ctx, j, cloudID); err != nil {
				issue(transform.SeverityError, err.Error())
				return outFailed
			}
			return o
		}

		var stay json.RawMessage
		for try := 0; ; try++ {
			// Read before each send: a re-run, or a retry after a lock, never links twice.
			if stay, err = opt.Cloud.GetReservationRoomStay(ctx, cloudID); err != nil {
				return unknown("block link: read reservation " + cloudID + ": " + err.Error())
			}
			if transform.RoomStayInBlock(stay, blockCloud) {
				if try > 0 {
					return done(outCreated) // a locked answer that was stored after all
				}
				return done(outMatched)
			}
			raw, err := transform.BlockLinkBody(opt.Reservation.HotelID, cloudID, stay, blockCloud)
			if err != nil {
				return fail("block link: " + err.Error())
			}
			err = opt.Cloud.UpdateReservation(ctx, cloudID, raw)
			if err == nil {
				break
			}
			if ohip.Definite(err) && !isLocked(err) {
				return fail(err.Error())
			}
			// Locked or no answer: wait and try again in this run while the delays last.
			if try >= len(opt.VerifyDelays) || !sleep(ctx, opt.VerifyDelays[try]) {
				return unknown(err.Error())
			}
		}
		// A 2xx is not proof (UAT answered success to routing it did not store): read it back.
		if stay, err = opt.Cloud.GetReservationRoomStay(ctx, cloudID); err != nil {
			return unknown("block link: read reservation " + cloudID + ": " + err.Error())
		}
		if !transform.RoomStayInBlock(stay, blockCloud) {
			return fail("block link accepted by OHIP but reservation " + cloudID + " is not in block " + blockCloud + " on every night")
		}
		return done(outCreated)
	}()
	opt.Log("reservation %s: block link %s %s", j.SrcID, code, outcomeName(o))
	p.out.profile = o
	return p.out
}
