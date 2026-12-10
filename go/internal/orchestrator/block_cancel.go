package orchestrator

import (
	"context"
	"encoding/json"
	"strings"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Phase 59g (docs/update-consistency-review.md U5; decisions.md 2026-12-06 (2), option 2 of Q3):
// a block in OPERA Cloud whose newest V5 export is cancelled, lost or refused is moved to that
// status with putBlockStatus (Oracle's sample "put Block Status DEF to CXL"), with the V5 reason.
// Before 59g such an export was "invalid, not updated" and the block stayed active, keeping rooms
// V5 had released. Nothing else of the export is sent: no header, no grid, no shift.
//
// The step reads the block first (cancelled, lost or refused already: done, no call), reads it
// back after the call, and is never repeated blindly: a lost answer is read on the next run. A
// refusal (OPERA's reason, e.g. reservations still picked up) or no direct way in the status flow
// fails the job: an open step "Block cancel" that blocks Verify, the file Pending, tried again on
// every post (user, 2026-12-09: option (a); cancelAllPMReservations false).

// blockCancelField is the field the block cancel step reports on.
const blockCancelField = "mfBookingStatus"

// cancelBlock runs the block cancel step of a block done in the store (created = its create job).
func (p *blockPoster) cancelBlock(ctx context.Context, created store.Job) outcome {
	st, src := p.opt.Store, p.src
	bopt := p.opt.Block
	c, ps := transform.BlockCancelOf(src.block, bopt)
	for _, pr := range ps {
		p.issue(pr.Severity, pr.Field, pr.Code, pr.Problem)
	}
	if transform.HasErrors(ps) {
		return outInvalid
	}
	if c == nil {
		return outNone // ended before the business date (warning above)
	}
	blockID := created.DstID
	ctx = store.WithJob(ctx, store.EntityBlock, src.code, store.StepBlockCancel)
	j, err := st.Requeue(ctx, store.EntityBlock, src.code, store.StepBlockCancel, src.file, p.hash, src.block.Label)
	if err != nil {
		p.issue(transform.SeverityError, blockCancelField, "", err.Error())
		return outFailed
	}
	if j.Status == store.Done {
		return outSkipped // this export's cancel is in OPERA Cloud already
	}
	if !p.opt.take(ctx, src.file) {
		return outNotSent
	}
	if j, err = st.Begin(ctx, j); err != nil {
		p.issue(transform.SeverityError, blockCancelField, "", err.Error())
		return outFailed
	}
	what := blockCancelWhat(src.block.BookingStatus, src.block.CancelCode, c)
	unknown := func(cause string) outcome {
		cause = store.Scrub(cause)
		p.issue(transform.SeverityError, blockCancelField, "", what+": "+cause+"; checked on the next run")
		if _, err := st.Unknown(ctx, j, cause); err != nil {
			p.issue(transform.SeverityError, blockCancelField, "", err.Error())
		}
		return outUnfinished
	}
	fail := func(cause string) outcome {
		cause = store.Scrub(cause)
		p.issue(transform.SeverityError, blockCancelField, "", what+": block "+blockID+" not set to "+c.Status+": "+cause+
			"; fix it in OPERA Cloud (or set the block to "+c.Status+" there), then post again")
		if _, err := st.Fail(ctx, j, cause); err != nil {
			p.issue(transform.SeverityError, blockCancelField, "", err.Error())
		}
		return outUpdateFailed
	}
	done := func() outcome {
		if _, err := st.Done(ctx, j, blockID); err != nil {
			p.issue(transform.SeverityError, blockCancelField, "", err.Error())
			return outFailed
		}
		p.closeCreateSteps(ctx, blockID)
		return outUpdated
	}
	have, err := p.opt.Cloud.ReadBlock(ctx, blockID)
	if err != nil {
		return unknown("read block " + blockID + ": " + err.Error())
	}
	if have == nil {
		return fail("block " + blockID + " is not in OPERA Cloud any more")
	}
	if c.Has(bopt, have.Status) {
		p.opt.Log("block %s: cancel not needed, %s is %s", src.code, blockID, have.Status)
		if !strings.EqualFold(have.Status, c.Status) {
			p.issue(transform.SeverityWarning, blockCancelField, have.Status, what+": block "+blockID+" is "+have.Status+" in OPERA Cloud already; left so")
		}
		if o := done(); o != outUpdated {
			return o
		}
		return outSkipped
	}
	if why := transform.BlockCancelHop(bopt, have.Status, c.Status); why != "" {
		return fail(why)
	}
	raw, err := json.Marshal(c.Request(bopt.HotelID, blockID, have.Status, have.ReservationType))
	if err != nil {
		return fail(err.Error())
	}
	// Never repeated by the retry: a lost answer is read on the next run, as a reservation cancel.
	if err := p.opt.Cloud.ChangeBlockStatus(ohip.NoRepeat(ctx), blockID, raw); err != nil {
		if ohip.Definite(err) && !isLocked(err) {
			return fail(err.Error())
		}
		return unknown(err.Error())
	}
	// A 2xx is not proof: read the status back.
	after, err := p.opt.Cloud.ReadBlock(ctx, blockID)
	if err != nil {
		return unknown("read block " + blockID + ": " + err.Error())
	}
	if after == nil || !c.Has(bopt, after.Status) {
		now := "gone"
		if after != nil {
			now = after.Status
		}
		return fail("accepted by OHIP but block " + blockID + " is " + now)
	}
	p.issue(transform.SeverityWarning, blockCancelField, c.Status, what+": block "+blockID+" set to "+after.Status+" in OPERA Cloud (from "+have.Status+")")
	p.opt.Log("block %s: %s set to %s", src.code, blockID, after.Status)
	return done()
}

// blockCancelWhat names the V5 cancel in the block's messages.
func blockCancelWhat(v5Status, v5Reason string, c *transform.BlockCancel) string {
	what := cancelledWord(c.Type) + " in V5 (status " + strings.TrimSpace(v5Status)
	if r := strings.TrimSpace(v5Reason); r != "" {
		what += ", reason " + r
		if c.Reason != "" && !strings.EqualFold(c.Reason, r) {
			what += " -> " + c.Reason
		}
	}
	return what + ")"
}

// closeCreateSteps closes the grid and status jobs of a block cancelled in OPERA Cloud that are
// not done (a block created but not yet given its grid or its V5 status): a cancelled block needs
// neither, and left open they would stay open steps for ever. Closed as not needed, no call.
func (p *blockPoster) closeCreateSteps(ctx context.Context, blockID string) {
	st := p.opt.Store
	for _, step := range []string{store.StepBlockGrid, store.StepBlockStatus} {
		j, ok, err := st.Get(ctx, store.EntityBlock, p.src.code, step)
		if err != nil || !ok || j.Status == store.Done || j.Status == store.Inflight {
			continue
		}
		if _, err := closeLink(ctx, st, j, blockID); err != nil {
			p.issue(transform.SeverityError, blockCancelField, "", err.Error())
		}
	}
}

// planBlockCancel plans the cancel of a block in OPERA Cloud cancelled, lost or refused in V5
// (phase 59g). The dry run reads no cloud: the block's current status and reservation type come
// from getBlock at post time, so the body shows a placeholder for the status and no reservation
// type, and the post sends nothing when the block is cancelled, lost or refused there already.
// Nothing is planned once this export's cancel is done.
func planBlockCancel(ctx context.Context, src blockSource, opt transform.BlockOptions, st *store.Store, created store.Job) ([]Request, []transform.Problem) {
	c, ps := transform.BlockCancelOf(src.block, opt)
	if c == nil || transform.HasErrors(ps) {
		return nil, ps
	}
	if j, ok, err := st.Get(ctx, store.EntityBlock, src.code, store.StepBlockCancel); err != nil || (ok && j.Status == store.Done && j.FileHash == (&fileHashes{}).of(src.file)) {
		return nil, ps
	}
	what := blockCancelWhat(src.block.BookingStatus, src.block.CancelCode, c)
	return []Request{{
		Entity: store.EntityBlock, SrcID: src.code, File: src.file,
		Operation: "putBlockStatus", Method: "PUT", Path: "/blk/v1/hotels/" + opt.HotelID + "/blocks/" + created.DstID + "/status",
		Body: c.Request(opt.HotelID, created.DstID, cloudStatusPlaceholder(src.code), ""),
	}}, append(ps, transform.Problem{Severity: transform.SeverityWarning, Field: blockCancelField, Code: c.Status,
		Problem: what + ": block " + created.DstID + " is set to " + c.Status + " in OPERA Cloud; getBlock at post time gives its current status and reservation type, and a block " +
			cancelledWord(c.Type) + " there already gets no call"})
}

// cloudStatusPlaceholder stands, in a dry run body, for the block's status that getBlock gives at
// post time.
func cloudStatusPlaceholder(code string) string { return "{{blockStatus:" + code + "}}" }

// cancelledWord is the status type as a word for messages: Cancel -> cancelled.
func cancelledWord(typ string) string {
	if strings.EqualFold(typ, "Cancel") {
		return "cancelled"
	}
	return strings.ToLower(typ) // lost, refused
}
