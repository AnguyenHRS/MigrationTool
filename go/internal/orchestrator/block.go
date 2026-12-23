package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Blocks (phase 8d, decisions.md 2026-10-20): created after the profiles and before the
// reservations, which link to them and wait for them.

// blockSource is one V5 allotment to create.
type blockSource struct {
	code  string
	file  string
	block *oxi.Block
	// superseded: files of older messages of the same block code, newest first (phase 59a);
	// never posted, they go to Ignore.
	superseded []string
}

// BlockCounts are the block outcomes of a run. Fields are in sorted key order.
type BlockCounts struct {
	Created      int `json:"created"`
	Failed       int `json:"failed"`
	Ignored      int `json:"ignored,omitempty"` // status Cancel, Lost or Refused in OPERA Cloud: not migrated (phase 28b)
	Invalid      int `json:"invalid"`
	Matched      int `json:"matched"`              // a cloud block with this code exists; its ID is used
	Past         int `json:"past"`                 // ended before the business date: not migrated
	Skipped      int `json:"skipped"`              // done in an earlier run
	Superseded   int `json:"superseded,omitempty"` // older messages, not posted (phase 59a; older than OPERA Cloud, 59b)
	Unfinished   int `json:"unfinished"`
	UpdateFailed int `json:"updateFailed,omitempty"` // of Failed: in OPERA Cloud already, the update refused (phase 41b)
	Updated      int `json:"updated,omitempty"`      // in the cloud already, updated from a newer export (phase 19)
	Waiting      int `json:"waiting"`                // a profile it needs has no cloud ID yet, or the house lacks its rooms
}

func (c *BlockCounts) add(o outcome) {
	switch o {
	case outCreated:
		c.Created++
	case outMatched:
		c.Matched++
	case outChanged: // set aside into UPDATE
		c.Skipped++
	case outUpdated:
		c.Updated++
	case outSkipped:
		c.Skipped++
	case outFailed, outUpdateFailed:
		c.Failed++
		if o == outUpdateFailed {
			c.UpdateFailed++
		}
	case outInvalid:
		c.Invalid++
	case outUnfinished:
		c.Unfinished++
	case outWaiting:
		c.Waiting++
	case outNone:
		c.Past++
	case outIgnored:
		c.Ignored++
	}
}

// blockSkip tells which blocks are not migrated (phase 28b), for collectSourcesSkipping.
func blockSkip(bopt transform.BlockOptions) func(*oxi.Block) bool {
	return func(b *oxi.Block) bool {
		_, skip := transform.BlockSkipped(b, bopt)
		return skip
	}
}

// skippedBlocks names the run's blocks that are not migrated and why; their reservations are
// posted without the link (transform.ReservationOptions.SkippedBlocks). A block already in
// the cloud is not one of them: it is updated, and its reservations keep their link. Nil when
// none.
func skippedBlocks(ctx context.Context, blocks []blockSource, bopt transform.BlockOptions, st *store.Store) map[string]string {
	var out map[string]string
	for _, b := range blocks {
		why, skip := transform.BlockSkipped(b.block, bopt)
		if !skip || b.code == "" {
			continue
		}
		if done, _ := isDone(ctx, st, store.EntityBlock, b.code); !done {
			if out == nil {
				out = map[string]string{}
			}
			out[b.code] = why
		}
	}
	return out
}

// blockProfileIDs lists the V5 profiles a block attaches (types a block can hold).
func blockProfileIDs(b *oxi.Block) []string {
	var out []string
	for _, p := range b.Profiles {
		if _, ok := transform.BlockProfileType(p.ProfileType); ok {
			if v := strings.TrimSpace(p.ResortProfileID); v != "" {
				out = append(out, v)
			}
		}
	}
	return out
}

// missingBlocks lists the block a reservation needs ("block:<code>") when it neither exists in
// the cloud nor is created in this run.
func missingBlocks(ctx context.Context, r *oxi.Reservation, available map[string]bool, skipped map[string]string, st *store.Store) []string {
	var missing []string
	for _, rs := range r.RoomStays {
		code := strings.TrimSpace(rs.InventoryBlockCode)
		if _, never := skipped[code]; code == "" || available[code] || never {
			continue // a skipped block is never created: nothing to wait for
		}
		if blockReady(ctx, st, code) {
			continue
		}
		missing = append(missing, "block:"+code)
	}
	sort.Strings(missing)
	return missing
}

// blockReady: the block is created and, when it needed them, its grid and status change are
// done. A block without its grid or still in its start status (INQ) holds no rooms, so a
// reservation cannot pick up.
func blockReady(ctx context.Context, st *store.Store, code string) bool {
	if done, _ := isDone(ctx, st, store.EntityBlock, code); !done {
		return false
	}
	for _, step := range []string{store.StepBlockGrid, store.StepBlockStatus} {
		j, ok, err := st.Get(ctx, store.EntityBlock, code, step)
		if err != nil || (ok && j.Status != store.Done) {
			return false
		}
	}
	return true
}

// blockID: the cloud ID when the block is done, else the placeholder resolved at posting.
func blockID(st *store.Store) func(string) string {
	return func(code string) string {
		if st != nil {
			if id, ok, err := st.DstID(context.Background(), store.EntityBlock, code); err == nil && ok {
				return id
			}
		}
		return transform.BlockPlaceholder(code)
	}
}

// blockPoster carries one block job's context for issue reporting.
type blockPoster struct {
	opt  PostOptions
	src  blockSource
	hash string
	out  jobResult
}

func (p *blockPoster) issue(severity, field, code, problem string) {
	p.out.problems = append(p.out.problems, Issue{
		Code: code, Entity: store.EntityBlock, Field: field, File: p.src.file,
		Problem: problem, Severity: severity, SrcID: p.src.code,
	})
}

// postBlock creates one block once its profiles have cloud IDs: getBlocks by code first, so
// a re-run or a lost answer never makes a second block (no blind create retry).
func postBlock(ctx context.Context, src blockSource, hash string, opt PostOptions) jobResult {
	ctx = store.WithJob(ctx, store.EntityBlock, src.code, store.StepCreate)
	p := &blockPoster{opt: opt, src: src, hash: hash, out: jobResult{ar: outNone, routing: outNone}}
	st := opt.Store
	p.out.profile = func() outcome {
		if j, ok, err := st.Get(ctx, store.EntityBlock, src.code, store.StepCreate); err != nil {
			p.issue(transform.SeverityError, "", "", err.Error())
			return outFailed
		} else if ok && j.Status == store.Done {
			if j.AwaitsVersion() {
				return adoptVersion(ctx, st, j, hash, p.issue)
			}
			// Phase 59g: a newest export cancelled, lost or refused in V5 sets the block to that
			// status in OPERA Cloud; nothing else of it is sent.
			if opt.UpdateChanged && transform.BlockCancelled(src.block, opt.Block) {
				return p.cancelBlock(ctx, j)
			}
			// Phase 19e: a changed export updates the block (shift, header, grid, status).
			c := change{entity: store.EntityBlock, srcID: src.code, file: src.file, fileHash: hash, label: "block", created: j, issue: p.issue, oxiLabel: src.block.Label}
			// With resendUnchangedRecords (phase 47) an unchanged export is built too, to be sent
			// again; one invalid or ended now is not re-sent (no raw) and stays skipped.
			changed := j.FileHash != hash
			updating := opt.UpdateChanged && (changed || opt.ResendUnchanged)
			// A block found by its code whose compare did not finish (phase 59h).
			compare := opt.UpdateChanged && !changed && matchOpen(ctx, st, j)
			if updating || compare {
				if c.raw = p.blockVersion(); c.raw == nil && changed {
					p.transform() // reports the problems
					p.issue(transform.SeverityWarning, "", "", "export changed since the block was posted (cloud ID "+j.DstID+"); the new version is invalid or ended, not updated")
					return outInvalid
				}
				if c.raw != nil {
					c.update, c.gate, c.verify = p.blockUpdater(), p.blockGate(), p.blockVerify()
				}
			}
			var o outcome
			if compare && c.raw != nil {
				o = p.matchUpdate(ctx, j, hash)
			} else {
				o = updateChanged(ctx, opt, c)
			}
			if o == outChanged || o == outFailed || o == outUpdateFailed || o == outUnfinished {
				return o
			}
			// A store from before the grid step has no grid job: the grid is set now. A failed
			// grid is tried again when the export changed (Enqueue); with updates on, the update
			// above sends the grid, so the grid job keeps the hash of its own export.
			gridHash := hash
			if updating {
				gridHash = j.FileHash
			}
			if _, err := st.Enqueue(ctx, store.EntityBlock, src.code, store.StepBlockGrid, src.file, gridHash); err != nil {
				p.issue(transform.SeverityError, "", "", err.Error())
				return outFailed
			}
			if so := p.steps(ctx, j.DstID, nil); so != outSkipped && so != outNone && so != outCreated {
				return so
			}
			if o == outUpdated {
				return o
			}
			return outSkipped
		}
		// A block that is not migrated waits for nothing: its profiles are never created.
		if _, skip := transform.BlockSkipped(src.block, opt.Block); skip {
			_, why := p.transform() // reports the reason
			return why
		}
		var missing []string
		for _, v5 := range blockProfileIDs(src.block) {
			if done, _ := isDone(ctx, st, store.EntityProfile, v5); !done {
				missing = append(missing, v5)
			}
		}
		if len(missing) > 0 {
			j, err := st.Enqueue(ctx, store.EntityBlock, src.code, store.StepCreate, src.file, hash)
			if err == nil && (j.Status == store.Pending || j.Status == store.Waiting) {
				_, err = st.Wait(ctx, j, missing)
			}
			if err != nil {
				p.issue(transform.SeverityError, "", "", err.Error())
				return outFailed
			}
			p.issue(transform.SeverityPending, "", "", "waits for profile(s) without a cloud ID: "+strings.Join(missing, ", "))
			return outWaiting
		}

		body, why := p.transform()
		if body == nil {
			return why
		}
		raw, err := json.Marshal(body)
		if err != nil {
			p.issue(transform.SeverityError, "", "", err.Error())
			return outFailed
		}
		if m := leftPlaceholder.Find(raw); m != nil {
			p.issue(transform.SeverityError, "", "", "placeholder "+string(m)+" left in the body; not posted")
			return outInvalid
		}

		j, err := st.Enqueue(ctx, store.EntityBlock, src.code, store.StepCreate, src.file, hash)
		if err == nil && j.Status == store.Waiting {
			j, err = st.Release(ctx, j)
		}
		if err != nil {
			p.issue(transform.SeverityError, "", "", err.Error())
			return outFailed
		}
		switch j.Status {
		case store.Done:
			return outSkipped
		}
		o := p.create(ctx, j, raw, body.Next, versionSeed(src.file, p.blockVersion(), src.block.Label))
		if o == outMatched && opt.UpdateChanged {
			// Compared before the grid and status steps: a shift goes before the grid.
			created, _, err := st.Get(ctx, store.EntityBlock, src.code, store.StepCreate)
			if err != nil {
				p.issue(transform.SeverityError, "", "", err.Error())
				return outFailed
			}
			if o = keepMatched(p.matchUpdate(ctx, created, hash)); o != outMatched {
				return o
			}
		}
		if o == outCreated || o == outMatched {
			id, _, _ := st.DstID(ctx, store.EntityBlock, src.code)
			if so := p.steps(ctx, id, body); so != outSkipped && so != outNone && so != outCreated {
				return so
			}
			if o == outMatched { // the hotel's block, or one posted before: more rooms than V5 has?
				if err := p.warnRemovedRooms(ctx, id, body); err != nil {
					p.issue(transform.SeverityWarning, "InventoryBlocks", "", "block "+src.code+" ("+id+"): rooms not in the V5 export not checked: "+store.Scrub(err.Error()))
				}
			}
		}
		return o
	}()
	opt.Log("block %s: %s", src.code, outcomeName(p.out.profile))
	return p.out
}

// transform builds the block body with the cloud profile IDs and reports its problems. A nil
// body comes with outInvalid (errors) or outNone (ended before the business date).
func (p *blockPoster) transform() (*transform.BlockBody, outcome) {
	bopt := p.opt.Block
	bopt.ProfileID = profileID(p.opt.Store)
	body, ps := transform.Block(p.src.block, bopt)
	for _, pr := range ps {
		p.issue(pr.Severity, pr.Field, pr.Code, pr.Problem)
	}
	if _, skip := transform.BlockSkipped(p.src.block, bopt); skip {
		return nil, outIgnored // nothing sent, no job (warning above)
	}
	if transform.HasErrors(ps) {
		return nil, outInvalid
	}
	if body == nil {
		return nil, outNone // ended before the business date (warning above)
	}
	return body, outCreated
}

// steps runs the grid, then the status change, of a created block. The status waits for the
// grid: OPERA Cloud sets it in any status, and a definite block without rooms would only
// make its reservations fail. body may be nil (built when the grid still needs it).
func (p *blockPoster) steps(ctx context.Context, blockID string, body *transform.BlockBody) outcome {
	if o := p.gridStep(ctx, blockID, body); o != outSkipped && o != outNone && o != outCreated {
		return o
	}
	return p.statusStep(ctx, blockID, p.hash)
}

// create runs search-then-create (getBlocks by code) until the outcome is known or the
// verify budget is spent, as for profiles and reservations.
// seed is the version recorded with the cloud ID when the block is ours.
func (p *blockPoster) create(ctx context.Context, j store.Job, body []byte, next *transform.BlockStatusChange, seed *store.VersionSeed) outcome {
	if !p.opt.take(ctx, p.src.file) {
		return outNotSent // post --limit used up, or stopped: the next run sends it
	}
	st := p.opt.Store
	var err error
	// unsure: a create of this run got no answer (timeout, 5xx). OPERA may store it late, so
	// the remaining tries only search; a second create could leave an orphan (phase 32k, H1).
	unsure := false
	for try := 0; ; try++ {
		if j, err = st.Begin(ctx, j); err != nil {
			p.issue(transform.SeverityError, "", "", err.Error())
			return outFailed
		}
		found, err := p.opt.Cloud.FindBlocks(ctx, p.src.code)
		if err != nil {
			return p.settle(ctx, j, outUnfinished, "duplicate check: "+err.Error()+"; verified on the next run")
		}
		switch {
		case len(found) == 1 && found[0].ID != "?":
			if err := p.enqueueSteps(ctx, next); err != nil {
				p.issue(transform.SeverityError, "", "", err.Error())
				return outFailed
			}
			if try > 0 {
				// Our own create, whose answer was lost: its version is the body sent.
				if _, err := st.DoneSeed(ctx, j, found[0].ID, seed); err != nil {
					p.issue(transform.SeverityError, "", "", err.Error())
					return outFailed
				}
				return outCreated
			}
			// Found before any create of this run: marked matched, so its compare (phase 59h)
			// is tried again until its version is recorded.
			if _, err := st.DoneMatch(ctx, j, found[0].ID); err != nil {
				p.issue(transform.SeverityError, "", "", err.Error())
				return outFailed
			}
			return outMatched
		case len(found) == 1:
			return p.settle(ctx, j, outFailed, "a cloud block with this code exists but the answer has no block ID; not posted")
		case len(found) > 1:
			ids := make([]string, len(found))
			for i, h := range found {
				ids[i] = h.ID
			}
			return p.settle(ctx, j, outFailed, fmt.Sprintf("%d cloud blocks carry this code (%s); not posted", len(found), strings.Join(ids, ", ")))
		}

		if !unsure {
			// The grid and status jobs are made before the create, so a crash right after it cannot
			// leave a block without rooms, or in its start status, that reservations treat as ready.
			if err := p.enqueueSteps(ctx, next); err != nil {
				p.issue(transform.SeverityError, "", "", err.Error())
				return outFailed
			}
			id, err := p.opt.Cloud.CreateBlock(ctx, body)
			switch {
			case err == nil:
				if _, err := st.DoneSeed(ctx, j, id, seed); err != nil {
					p.issue(transform.SeverityError, "", "", err.Error())
					return outFailed
				}
				return outCreated
			case ohip.Definite(err):
				return p.settle(ctx, j, outFailed, err.Error())
			}
			if j, err = st.Unknown(ctx, j, store.Scrub(err.Error())); err != nil {
				p.issue(transform.SeverityError, "", "", err.Error())
				return outFailed
			}
			unsure = true
		}
		if try >= len(p.opt.VerifyDelays) || !sleep(ctx, p.opt.VerifyDelays[try]) {
			p.issue(transform.SeverityError, "", "", "create outcome unknown ("+j.LastError+"); verified on the next run")
			return outUnfinished
		}
	}
}

// settle records a failure (failed) or an unknown outcome (unfinished, verified next run).
func (p *blockPoster) settle(ctx context.Context, j store.Job, o outcome, cause string) outcome {
	cause = store.Scrub(cause)
	p.issue(transform.SeverityError, "", "", cause)
	var err error
	if o == outFailed {
		_, err = p.opt.Store.Fail(ctx, j, cause)
	} else {
		_, err = p.opt.Store.Unknown(ctx, j, cause)
	}
	if err != nil {
		p.issue(transform.SeverityError, "", "", err.Error())
	}
	return o
}

// enqueueSteps records that the block needs its grid and, when next is set, its status
// change. The status target is remembered in the job's file-hash field ("<from>><to>|<reservation
// type>"), so a later run needs no export and a changed target counts as a changed file.
func (p *blockPoster) enqueueSteps(ctx context.Context, next *transform.BlockStatusChange) error {
	if _, err := p.opt.Store.Enqueue(ctx, store.EntityBlock, p.src.code, store.StepBlockGrid, p.src.file, p.hash); err != nil {
		return err
	}
	if next == nil {
		return nil
	}
	_, err := p.opt.Store.Enqueue(ctx, store.EntityBlock, p.src.code, store.StepBlockStatus, p.src.file, statusKey(*next))
	return err
}

// gridStep sets the block's room grid (putBlockAllocation). The block is read first, so a
// lost answer or a re-run never sends the grid twice. Before sending, the house availability
// is checked: OPERA Cloud refuses the whole grid when one night does not fit, and a shortfall
// is the hotel's to fix, so the job waits (decisions.md 2026-10-22). After sending, the grid
// is read back: UAT answered success to grids it did not store.
func (p *blockPoster) gridStep(ctx context.Context, blockID string, body *transform.BlockBody) outcome {
	ctx = store.WithJob(ctx, store.EntityBlock, p.src.code, store.StepBlockGrid)
	st := p.opt.Store
	const field = "InventoryBlocks"
	j, ok, err := st.Get(ctx, store.EntityBlock, p.src.code, store.StepBlockGrid)
	switch {
	case err != nil:
		p.issue(transform.SeverityError, field, "", err.Error())
		return outFailed
	case !ok:
		return outNone
	case j.Status == store.Done:
		return outSkipped
	case j.Status == store.Failed:
		if j, err = st.Retry(ctx, j); err != nil {
			p.issue(transform.SeverityError, field, "", err.Error())
			return outFailed
		}
	case j.Status == store.Waiting:
		if j, err = st.Release(ctx, j); err != nil {
			p.issue(transform.SeverityError, field, "", err.Error())
			return outFailed
		}
	}
	if body == nil {
		var o outcome
		if body, o = p.transform(); body == nil {
			return o
		}
	}
	want := body.GridRooms()
	wantRates := body.GridRates()
	done := func() outcome {
		if j.Status != store.Inflight {
			var err error
			if j, err = st.Begin(ctx, j); err != nil {
				p.issue(transform.SeverityError, field, "", err.Error())
				return outFailed
			}
		}
		if _, err := st.Done(ctx, j, blockID); err != nil {
			p.issue(transform.SeverityError, field, "", err.Error())
			return outFailed
		}
		p.opt.Log("block %s: room grid set", p.src.code)
		return outCreated
	}
	if len(want) == 0 {
		return done() // every night is before the business date (warning from the transform)
	}
	held, err := p.roomsInBlock(ctx, blockID, want)
	if err != nil {
		p.issue(transform.SeverityError, field, "", "room grid: "+store.Scrub(err.Error())+"; checked on the next run")
		return outUnfinished
	}
	rateDiffs, err := p.rateCheck(ctx, blockID, wantRates)
	if err != nil {
		p.issue(transform.SeverityError, field, "", "grid rates: "+store.Scrub(err.Error())+"; checked on the next run")
		return outUnfinished
	}
	if len(gridDiff(want, held)) == 0 && len(rateDiffs) == 0 {
		return done() // already in the cloud (an earlier answer was lost)
	}
	// Past its start status the block has no Original grid to write: OPERA Cloud then stores
	// the rooms but refuses reservations on them (UAT, EAS211125X). The hotel sets the grid.
	if s, ok, err := st.Get(ctx, store.EntityBlock, p.src.code, store.StepBlockStatus); err != nil {
		p.issue(transform.SeverityError, field, "", err.Error())
		return outFailed
	} else if ok && s.Status == store.Done {
		cause := "room grid not sent: the block is already past its start status, where OPERA Cloud stores the rooms but refuses reservations on them; set the grid in OPERA Cloud"
		p.issue(transform.SeverityError, field, "", cause)
		if j, err = st.Begin(ctx, j); err == nil {
			_, err = st.Fail(ctx, j, cause)
		}
		if err != nil {
			p.issue(transform.SeverityError, field, "", err.Error())
		}
		return outFailed
	}

	from, nights := gridSpan(want)
	avail, err := p.opt.Cloud.GetAvailability(ctx, from, from.AddDate(0, 0, nights-1))
	if err != nil {
		p.issue(transform.SeverityError, field, "", "house availability: "+store.Scrub(err.Error())+"; checked on the next run")
		return outUnfinished
	}
	if short := gridShortfalls(want, held, avail); len(short) > 0 {
		if _, err := st.Wait(ctx, j, []string{"availability"}); err != nil {
			p.issue(transform.SeverityError, field, "", err.Error())
			return outFailed
		}
		// Pending, not an error (phase 23a): the job waits on `availability` and the next run
		// sends the grid once the hotel has freed the rooms.
		p.issue(transform.SeverityPending, field, "", "the house lacks rooms for the grid, not sent (free rooms or raise the sell limit in OPERA Cloud, then run again): "+strings.Join(short, "; "))
		return outWaiting
	}

	settle := func(o outcome, cause string) outcome {
		cause = store.Scrub(cause)
		p.issue(transform.SeverityError, field, "", cause)
		if o == outFailed {
			_, err = st.Fail(ctx, j, cause)
		} else {
			_, err = st.Unknown(ctx, j, cause)
		}
		if err != nil {
			p.issue(transform.SeverityError, field, "", err.Error())
		}
		return o
	}
	if j, err = st.Begin(ctx, j); err != nil {
		p.issue(transform.SeverityError, field, "", err.Error())
		return outFailed
	}
	raw, err := json.Marshal(body.GridRequest(p.opt.Block.HotelID, blockID))
	if err != nil {
		return settle(outFailed, err.Error())
	}
	err = p.opt.Cloud.SetBlockAllocation(ctx, blockID, raw)
	switch {
	case err == nil:
	case ohip.Definite(err):
		return settle(outFailed, "room grid: "+err.Error())
	default:
		return settle(outUnfinished, "room grid: "+err.Error()+"; checked on the next run")
	}
	if held, err = p.roomsInBlock(ctx, blockID, want); err != nil {
		return settle(outUnfinished, "room grid: "+err.Error()+"; checked on the next run")
	}
	if diff := gridDiff(want, held); len(diff) > 0 {
		return settle(outFailed, "room grid accepted by OHIP but the block holds other rooms: "+strings.Join(diff, "; "))
	}
	// The rates too: OPERA Cloud answers 200 and drops rates it does not take (phase 36c).
	if rateDiffs, err = p.rateCheck(ctx, blockID, wantRates); err != nil {
		return settle(outUnfinished, "grid rates: "+err.Error()+"; checked on the next run")
	}
	if len(rateDiffs) > 0 {
		return settle(outFailed, "grid rates accepted by OHIP but the block holds other rates: "+strings.Join(rateDiffs, "; "))
	}
	return done()
}

// rateCheck reads the block's Rates grid over the nights of want and lists the nights whose
// rates differ (nil when want is empty: no read).
func (p *blockPoster) rateCheck(ctx context.Context, blockID string, want map[string]map[string][4]*float64) ([]string, error) {
	held, err := p.heldRates(ctx, blockID, want)
	if err != nil {
		return nil, err
	}
	return rateDiff(want, held), nil
}

// heldRates reads the block's Rates grid over the nights of want (nil when want is empty: no read).
func (p *blockPoster) heldRates(ctx context.Context, blockID string, want map[string]map[string][4]*float64) (map[string]map[string]ohip.BlockRate, error) {
	if len(want) == 0 {
		return nil, nil
	}
	nights := map[string]map[string]int{}
	for rt, ns := range want {
		nights[rt] = map[string]int{}
		for n := range ns {
			nights[rt][n] = 1
		}
	}
	from, n := gridSpan(nights)
	return p.opt.Cloud.BlockRates(ctx, blockID, from, n)
}

// rateDiff lists the nights whose sent rates the block does not hold (to the cent). A rate not
// sent is not compared: OPERA Cloud fills it (0 on UAT).
func rateDiff(want map[string]map[string][4]*float64, held map[string]map[string]ohip.BlockRate) []string {
	var out []string
	for _, rt := range sortedKeys(want) {
		for _, n := range sortedKeys(want[rt]) {
			h := held[rt][n]
			for i, w := range want[rt][n] {
				if w != nil && math.Abs(h[i]-*w) >= 0.005 {
					out = append(out, fmt.Sprintf("%s %s %d-person rate: %v, grid %v", n, rt, i+1, h[i], *w))
				}
			}
		}
	}
	return out
}

// rateNightsDiffering is rateDiff by night: room type -> nights whose sent rates differ.
func rateNightsDiffering(want map[string]map[string][4]*float64, held map[string]map[string]ohip.BlockRate) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for rt, ns := range want {
		for n, rates := range ns {
			for i, w := range rates {
				if w != nil && math.Abs(held[rt][n][i]-*w) >= 0.005 {
					if out[rt] == nil {
						out[rt] = map[string]bool{}
					}
					out[rt][n] = true
				}
			}
		}
	}
	return out
}

// gridSpan returns the first night and the number of nights the grid covers.
func gridSpan(rooms map[string]map[string]int) (time.Time, int) {
	var first, last string
	for _, nights := range rooms {
		for n := range nights {
			if first == "" || n < first {
				first = n
			}
			if n > last {
				last = n
			}
		}
	}
	from, _ := time.Parse(time.DateOnly, first)
	to, _ := time.Parse(time.DateOnly, last)
	return from, int(to.Sub(from).Hours()/24) + 1
}

// roomsInBlock reads the rooms the block holds on the nights of want: room type -> night -> rooms.
// It is the Actual grid, not the rooms left (getBlockAvailability), which a picked-up reservation
// lowers, and not Initial, which stays 0 on a night opened with ACTUAL alone (phase 61d,
// decisions.md 2026-12-22, R-23). OPERA Cloud never holds fewer rooms than are picked up (UAT
// 168573: 0 rooms sent with 1 picked up reads Actual 1), so where want is below the pickup and the
// block is down to it, the night counts as holding want: the hotel cannot go lower.
func (p *blockPoster) roomsInBlock(ctx context.Context, blockID string, want map[string]map[string]int) (map[string]map[string]int, error) {
	from, nights := gridSpan(want)
	g, err := p.opt.Cloud.BlockGrid(ctx, blockID, from, nights, "Actual", "Pickup")
	if err != nil {
		return nil, err
	}
	held := g["Actual"]
	for rt, ns := range want {
		for n, rooms := range ns {
			if picked := g["Pickup"][rt][n]; rooms < picked && held[rt][n] == picked {
				held[rt][n] = rooms
			}
		}
	}
	return held, nil
}

// gridDiff lists the room type nights where the block holds other rooms than the grid.
func gridDiff(want, held map[string]map[string]int) []string {
	var out []string
	for _, rt := range sortedKeys(want) {
		for _, n := range sortedKeys(want[rt]) {
			if h := held[rt][n]; h != want[rt][n] {
				out = append(out, fmt.Sprintf("%s %s: %d, grid %d", n, rt, h, want[rt][n]))
			}
		}
	}
	return out
}

// gridShortfalls lists the nights where the house cannot hold the rooms the grid adds to what
// the block holds already, per room type and for the house.
func gridShortfalls(want, held map[string]map[string]int, avail ohip.Availability) []string {
	var out []string
	house := map[string]int{}
	for _, rt := range sortedKeys(want) {
		for _, n := range sortedKeys(want[rt]) {
			need := want[rt][n] - held[rt][n]
			if need <= 0 {
				continue
			}
			house[n] += need
			if have := avail.RoomTypes[rt][n]; need > have {
				out = append(out, fmt.Sprintf("%s %s: needs %d, %d available", n, rt, need, have))
			}
		}
	}
	for _, n := range sortedKeys(house) {
		if have := avail.House[n]; house[n] > have {
			out = append(out, fmt.Sprintf("%s house: needs %d, %d available", n, house[n], have))
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// statusKey is the status job's target: "<from>><to>|<type of to>", and for a change through
// other statuses (phase 28a) a third part "<status>:<type>,..." with those statuses in order.
// A key without it is one hop, as the jobs written before the phase.
func statusKey(c transform.BlockStatusChange) string {
	k := c.From + ">" + c.To + "|" + c.ReservationType
	if len(c.Via) == 0 {
		return k
	}
	via := make([]string, len(c.Via))
	for i, h := range c.Via {
		via[i] = h.To + ":" + h.ReservationType
	}
	return k + "|" + strings.Join(via, ",")
}

func parseStatusKey(s string) (transform.BlockStatusChange, bool) {
	parts := strings.SplitN(s, "|", 3)
	if len(parts) < 2 {
		return transform.BlockStatusChange{}, false
	}
	from, to, ok := strings.Cut(parts[0], ">")
	c := transform.BlockStatusChange{From: from, To: to, ReservationType: parts[1]}
	if len(parts) == 3 && parts[2] != "" {
		for _, v := range strings.Split(parts[2], ",") {
			st, rt, _ := strings.Cut(v, ":")
			c.Via = append(c.Via, transform.BlockStatusHop{To: st, ReservationType: rt})
		}
	}
	return c, ok && to != ""
}

// statusStep moves the block to its V5 status: the status is read first (a lost answer or a
// re-run never sends the change twice), changed when it is still the start status, and read
// back. outNone: the block needs no status change.
func (p *blockPoster) statusStep(ctx context.Context, blockID, hash string) outcome {
	ctx = store.WithJob(ctx, store.EntityBlock, p.src.code, store.StepBlockStatus)
	st := p.opt.Store
	const field = "mfBookingStatus"
	j, ok, err := st.Get(ctx, store.EntityBlock, p.src.code, store.StepBlockStatus)
	switch {
	case err != nil:
		p.issue(transform.SeverityError, field, "", err.Error())
		return outFailed
	case !ok:
		return outNone
	case j.Status == store.Done:
		return outSkipped
	case j.Status == store.Failed:
		if j, err = st.Retry(ctx, j); err != nil {
			p.issue(transform.SeverityError, field, "", err.Error())
			return outFailed
		}
	}
	next, ok := parseStatusKey(j.FileHash)
	if !ok {
		p.issue(transform.SeverityError, field, "", "status job without a target")
		return outFailed
	}
	if j, err = st.Begin(ctx, j); err != nil {
		p.issue(transform.SeverityError, field, "", err.Error())
		return outFailed
	}
	current := func() (string, error) {
		hits, err := p.opt.Cloud.FindBlocks(ctx, p.src.code)
		if err != nil {
			return "", err
		}
		for _, h := range hits {
			if h.ID == blockID {
				return h.Status, nil
			}
		}
		return "", fmt.Errorf("block %s not found by its code", blockID)
	}
	settle := func(o outcome, cause string) outcome {
		cause = store.Scrub(cause)
		p.issue(transform.SeverityError, field, next.To, cause)
		if o == outFailed {
			_, err = st.Fail(ctx, j, cause)
		} else {
			_, err = st.Unknown(ctx, j, cause)
		}
		if err != nil {
			p.issue(transform.SeverityError, field, "", err.Error())
		}
		return o
	}
	now, err := current()
	if err != nil {
		return settle(outUnfinished, "status: "+err.Error()+"; checked on the next run")
	}
	// One putBlockStatus per hop of the path, each from the status the block has now: a run that
	// stopped between two hops goes on with the next one and never repeats a hop.
	hops := next.Hops()
	for !strings.EqualFold(now, next.To) {
		hop, ok := nextHop(next, hops, now)
		if !ok {
			return settle(outFailed, "status: the block is "+now+", which is not on the planned way "+next.From+" -> "+hopsText(hops)+"; set its status in OPERA Cloud")
		}
		raw, err := json.Marshal(transform.BlockStatusChange{To: hop.To, ReservationType: hop.ReservationType}.StatusRequest(p.opt.Block.HotelID, blockID, now))
		if err != nil {
			return settle(outFailed, err.Error())
		}
		err = p.opt.Cloud.ChangeBlockStatus(ctx, blockID, raw)
		switch {
		case err == nil:
		case ohip.Definite(err):
			return settle(outFailed, "status "+now+" -> "+hop.To+": "+err.Error())
		default:
			return settle(outUnfinished, err.Error()+"; checked on the next run")
		}
		if now, err = current(); err != nil {
			return settle(outUnfinished, "status: "+err.Error()+"; checked on the next run")
		}
		if !strings.EqualFold(now, hop.To) {
			return settle(outFailed, "status change to "+hop.To+" accepted by OHIP but the block is "+now)
		}
		p.opt.Log("block %s: status %s", p.src.code, now)
	}
	if _, err := st.Done(ctx, j, blockID); err != nil {
		p.issue(transform.SeverityError, field, "", err.Error())
		return outFailed
	}
	return outCreated
}

// nextHop is the hop that leaves status now: the one after now on the planned way. A block in
// a status off that way is moved straight to the target only when the way is one hop (jobs
// written before phase 28a, and a hotel whose flow is not known).
func nextHop(c transform.BlockStatusChange, hops []transform.BlockStatusHop, now string) (transform.BlockStatusHop, bool) {
	if strings.EqualFold(now, c.From) {
		return hops[0], true
	}
	for i, h := range hops[:len(hops)-1] {
		if strings.EqualFold(now, h.To) {
			return hops[i+1], true
		}
	}
	if len(hops) == 1 {
		return hops[0], true
	}
	return transform.BlockStatusHop{}, false
}

func hopsText(hops []transform.BlockStatusHop) string {
	to := make([]string, len(hops))
	for i, h := range hops {
		to[i] = h.To
	}
	return strings.Join(to, " -> ")
}
