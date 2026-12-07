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
	// Closed: closed without a call, the reservation is Cancelled in OPERA Cloud (phase 59c).
	Closed     int `json:"closed,omitempty"`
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
	case outIgnored:
		c.Closed++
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

// exportLink is what the newest export of a reservation already in OPERA Cloud means for its
// block link job when the reservation is updated (phase 59c, docs/update-consistency-review.md
// U3). The update's room stay replaces the cloud's, so the block the export names is the block
// the reservation ends in: the job follows that export, never an older one.
type exportLink struct {
	job store.Job // the reservation's block link job, when has
	has bool
	// close: the job is closed as not needed (store.MarkNotNeeded), nothing sent.
	close bool
	// target: the job is set to this V5 block, not ready yet, and waits on it.
	target   string
	problems []transform.Problem
}

// followExport decides exportLink from the store; later names the blocks not ready
// ("block:<code>", missingBlocks). The post applies it inside the update before its first PUT
// (followExportBlock), the dry run reports it (planReservationUpdate).
func followExport(ctx context.Context, st *store.Store, rid string, r *oxi.Reservation, ropt transform.ReservationOptions, later []string) (exportLink, error) {
	var l exportLink
	if transform.ShareLeavesBlock(r, ropt) != "" {
		// A joining share leg posted without its block (shareWithoutBlock) keeps its link as
		// before: a block sent to a joined leg moves the whole share (phase 58c).
		return l, nil
	}
	j, ok, err := st.Get(ctx, store.EntityReservation, rid, store.StepBlockLink)
	if err != nil {
		return l, err
	}
	l.job, l.has = j, ok
	old, _, _ := strings.Cut(j.FileHash, "|")
	open := ok && j.Status != store.Done
	code := transform.BlockCodeOf(r)
	why, skipped := ropt.SkippedBlocks[code]
	add := func(severity, code, problem string) {
		l.problems = append(l.problems, transform.Problem{Severity: severity, Field: blockLinkField, Code: code, Problem: problem})
	}
	switch {
	case code == "" || skipped:
		if !open {
			return l, nil
		}
		reason := "V5 has no block any more"
		if skipped {
			reason = "V5 block " + code + " is not migrated (" + why + ")"
		}
		l.close = true
		add(transform.SeverityWarning, old, "block link to "+old+" closed, not needed: "+reason)
	case slices.Contains(later, "block:"+code):
		l.target = code
		problem := "updated without block " + code + " (not in OPERA Cloud yet, or its grid or status is not done): linked once the block is ready"
		if open && old != code {
			problem += "; the block link to " + old + " is replaced"
		}
		// A link sent to the old block with no answer is closed first: the link step would
		// otherwise read the cloud for the old block, not the new one.
		l.close = ok && j.Status == store.Inflight && old != code
		add(transform.SeverityWarning, code, problem)
	case open && old != code:
		l.close = true
		add(transform.SeverityWarning, old, "block link to "+old+" closed, not needed: V5 now has block "+code+", sent with the update")
	}
	return l, nil
}

// followExportBlock applies followExport for the update about to be sent, once per job (the
// update may be tried more than once): the job is right before the PUT, so a crash after it
// never leaves the reservation out of its block with nothing to link it.
func (p *resPoster) followExportBlock(ctx context.Context) error {
	if p.linkFollowed {
		return nil
	}
	p.linkFollowed = true
	st := p.opt.Store
	l, err := followExport(ctx, st, p.rid, p.src.res, p.opt.Reservation, p.later)
	if err != nil {
		return err
	}
	if l.close {
		if _, err := closeLink(ctx, st, l.job, p.dstID); err != nil {
			return err
		}
	}
	if l.target != "" {
		j, err := st.Requeue(ctx, store.EntityReservation, p.rid, store.StepBlockLink, p.src.file, l.target+"|"+p.linkHash, 0)
		if err != nil {
			return err
		}
		if j.Status == store.Pending {
			if _, err := st.Wait(ctx, j, []string{"block:" + l.target}); err != nil {
				return err
			}
		}
	}
	for _, pr := range l.problems {
		p.issue(pr.Severity, pr.Field, pr.Code, pr.Problem)
	}
	return nil
}

// closeLink closes a block link job as not needed (phase 59c): it goes through the moves every
// job takes (failed -> pending, waiting -> pending, pending -> inflight), then done with
// store.MarkNotNeeded, so the result journal keeps it like any done result.
func closeLink(ctx context.Context, st *store.Store, j store.Job, cloudID string) (store.Job, error) {
	var err error
	if j.Status == store.Failed {
		j, err = st.Retry(ctx, j)
	}
	if err == nil && j.Status == store.Waiting {
		j, err = st.Release(ctx, j)
	}
	if err == nil && j.Status == store.Pending {
		j, err = st.Begin(ctx, j)
	}
	if err != nil {
		return j, err
	}
	return st.DoneNotNeeded(ctx, j, cloudID)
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
		// A reservation Cancelled in OPERA Cloud is never put into a block (phase 59c): the job
		// is closed, nothing is sent. Read only when the link is about to be sent.
		have, err := opt.Cloud.GetReservationStay(ctx, cloudID)
		if err != nil {
			issue(transform.SeverityError, "block link: read reservation "+cloudID+": "+p.scrub(err.Error())+"; tried again on the next run")
			return outUnfinished
		}
		if strings.EqualFold(have.Status, statusCancelled) {
			if _, err := closeLink(ctx, st, j, cloudID); err != nil {
				issue(transform.SeverityError, err.Error())
				return outFailed
			}
			issue(transform.SeverityWarning, "reservation "+cloudID+" is Cancelled in OPERA Cloud: block link to "+code+" closed, not sent")
			return outIgnored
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
