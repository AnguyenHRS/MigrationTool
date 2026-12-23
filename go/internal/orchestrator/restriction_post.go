package orchestrator

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Live restriction post (phase 14c). Each closing left by the replay is read before it is
// created; one OPERA Cloud already holds is matched and nothing is sent (user decision
// 2026-10-25). Restrictions are posted one after the other: a run has few.

// RestrictionPostCounts of a live post. Fields are in sorted key order.
type RestrictionPostCounts struct {
	Created    int `json:"created"`
	Failed     int `json:"failed"`
	Invalid    int `json:"invalid"` // the replay has an error: nothing is sent
	Matched    int `json:"matched"` // OPERA Cloud already holds it: nothing sent
	NoEffect   int `json:"noEffect"`
	Skipped    int `json:"skipped"` // done in an earlier run
	Unfinished int `json:"unfinished"`
	Waiting    int `json:"waiting"` // its block is not in the cloud yet
}

func (c *RestrictionPostCounts) add(o outcome) {
	switch o {
	case outCreated:
		c.Created++
	case outMatched:
		c.Matched++
	case outSkipped:
		c.Skipped++
	case outFailed:
		c.Failed++
	case outInvalid:
		c.Invalid++
	case outUnfinished:
		c.Unfinished++
	case outWaiting:
		c.Waiting++
	}
}

// covers reports whether a restriction OPERA Cloud holds already holds the closing: the same
// code, the same scope (house for a hotel closing without a rate, else the same rate plan; no
// room type or class, which V5 restrictions here never have), dates around ours and every
// weekday we set.
func covers(h ohip.RestrictionHit, code, rate string, start, end string, days [7]bool) bool {
	if !strings.EqualFold(h.Code, code) || h.RoomType != "" || h.RoomClass != "" {
		return false
	}
	if !strings.EqualFold(h.RatePlanCode, rate) {
		return false // "" on both sides for a closing without a rate
	}
	if h.Start == "" || h.End == "" || h.Start > start || h.End < end {
		return false
	}
	for i, want := range days {
		if want && !h.Days[i] {
			return false
		}
	}
	return true
}

// mergeSpans joins cloud restrictions of one code and scope whose dates touch or overlap, so a
// restriction OPERA returns in pieces (one per 90-day read window, or split by the hotel)
// still covers a closing that spans them.
func mergeSpans(hits []ohip.RestrictionHit) []ohip.RestrictionHit {
	type key struct {
		code, rate, roomType, roomClass string
		house                           bool
		days                            [7]bool
	}
	groups := map[key][]ohip.RestrictionHit{}
	var order []key
	for _, h := range hits {
		k := key{strings.ToUpper(h.Code), strings.ToUpper(h.RatePlanCode), h.RoomType, h.RoomClass, h.House, h.Days}
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], h)
	}
	var out []ohip.RestrictionHit
	for _, k := range order {
		g := groups[k]
		sort.Slice(g, func(i, j int) bool { return g[i].Start < g[j].Start })
		cur := g[0]
		for _, h := range g[1:] {
			if h.Start != "" && cur.End != "" && h.Start <= nextDay(cur.End) {
				if h.End > cur.End {
					cur.End = h.End
				}
				continue
			}
			out = append(out, cur)
			cur = h
		}
		out = append(out, cur)
	}
	return out
}

// nextDay is the day after d (YYYY-MM-DD); d itself when it is not a date.
func nextDay(d string) string {
	t, err := time.Parse(time.DateOnly, d)
	if err != nil {
		return d
	}
	return t.AddDate(0, 0, 1).Format(time.DateOnly)
}

// postRestrictions replays the run's restriction files and posts the closings left. A replay
// error sends nothing and leaves every restriction file Pending; a file whose events leave no
// closing (an open, a clear, a cancelled or past closing) has nothing to send: Success.
func postRestrictions(ctx context.Context, files []oxi.RavrFile, hashes *fileHashes, outcomes fileOutcomes, opt PostOptions) (RestrictionPostCounts, []Issue) {
	var counts RestrictionPostCounts
	res, issues, failed := replayRestrictions(files, opt.Restriction)
	counts.NoEffect = len(res.Skipped)
	items := restrictionItems(res)
	if failed {
		counts.Invalid = len(items)
		for _, f := range files {
			outcomes.set(f.Path, FileFailed)
		}
		return counts, issues
	}
	// The replay names files by base name; a run's files are one folder, so names are unique.
	noEffect := map[string]bool{}
	for _, s := range res.Skipped {
		noEffect[s.File] = true
	}
	for _, f := range files {
		if noEffect[filepath.Base(f.Path)] {
			outcomes.note(f.Path, outNone)
		}
	}
	for _, it := range items {
		if ctx.Err() != nil {
			break
		}
		o, is := postRestriction(ctx, it, hashes.of(firstFile(it.files)), opt)
		issues = append(issues, is...)
		counts.add(o)
		for _, f := range it.files {
			outcomes.note(f, o)
		}
		opt.Log("restriction %s: %s", it.key, outcomeName(o))
	}
	if ctx.Err() == nil {
		issues = append(issues, reopenedClosings(ctx, res.Openings, items, opt)...)
	}
	return counts, issues
}

// restrictionPoster carries one restriction job's context.
// restrictionSlot is the post --limit slot of the restriction replay (one record).
const restrictionSlot = "|restrictions|" // no file has this name

type restrictionPoster struct {
	opt    PostOptions
	it     restrictionItem
	issues []Issue
}

func (p *restrictionPoster) issue(severity, field, code, problem string) {
	p.issues = append(p.issues, Issue{Code: code, Entity: store.EntityRestriction, Field: field, File: firstFile(p.it.files),
		Problem: problem, Severity: severity, SrcID: p.it.key})
}

func (p *restrictionPoster) fail(err error) outcome {
	p.issue(transform.SeverityError, "", "", err.Error())
	return outUnfinished
}

func postRestriction(ctx context.Context, it restrictionItem, hash string, opt PostOptions) (outcome, []Issue) {
	ctx = store.WithJob(ctx, store.EntityRestriction, it.key, store.StepCreate)
	p := &restrictionPoster{opt: opt, it: it}
	o := p.run(ctx, hash)
	return o, p.issues
}

func (p *restrictionPoster) run(ctx context.Context, hash string) outcome {
	st, it := p.opt.Store, p.it
	j, ok, err := st.Get(ctx, store.EntityRestriction, it.key, store.StepCreate)
	if err != nil {
		return p.fail(err)
	}
	if ok && j.Status == store.Done {
		return outSkipped
	}
	blockID := ""
	if it.blk != nil {
		id, found, o := p.block(ctx)
		if o != outNone {
			return o
		}
		if !found {
			j, err := st.Enqueue(ctx, store.EntityRestriction, it.key, store.StepCreate, firstFile(it.files), hash)
			if err == nil && (j.Status == store.Pending || j.Status == store.Waiting) {
				_, err = st.Wait(ctx, j, []string{"block:" + it.block})
			}
			if err != nil {
				return p.fail(err)
			}
			p.issue(transform.SeverityPending, "blockCode", it.block, "block not found in the cloud nor in the job store: the restriction waits for it")
			return outWaiting
		}
		blockID = id
	}
	body, err := p.body(blockID)
	if err != nil {
		return p.fail(err)
	}
	j, err = st.Enqueue(ctx, store.EntityRestriction, it.key, store.StepCreate, firstFile(it.files), hash)
	if err == nil && j.Status == store.Waiting {
		j, err = st.Release(ctx, j)
	}
	if err != nil {
		return p.fail(err)
	}
	if j.Status == store.Done {
		return outSkipped
	}
	return p.create(ctx, j, blockID, body)
}

// block finds the cloud ID of the restriction's block: the job store first (posted by this
// tool), else the cloud by code (the hotel's block). outNone: the lookup gave an answer.
func (p *restrictionPoster) block(ctx context.Context) (id string, found bool, o outcome) {
	code := p.it.block
	if blockReady(ctx, p.opt.Store, code) {
		if id, ok, err := p.opt.Store.DstID(ctx, store.EntityBlock, code); err == nil && ok {
			return id, true, outNone
		}
	}
	hits, err := p.opt.Cloud.FindBlocks(ctx, code)
	if err != nil {
		p.issue(transform.SeverityError, "blockCode", code, "block lookup: "+err.Error()+"; tried again on the next run")
		return "", false, outUnfinished
	}
	switch {
	case len(hits) == 0:
		return "", false, outNone
	case len(hits) > 1:
		p.issue(transform.SeverityError, "blockCode", code, "several cloud blocks have this code; the restriction is not posted")
		return "", false, outInvalid
	case hits[0].ID == "":
		p.issue(transform.SeverityError, "blockCode", code, "the cloud block has no ID in the answer; the restriction is not posted")
		return "", false, outInvalid
	}
	return hits[0].ID, true, outNone
}

// body is the JSON to send; a block restriction gets the cloud block ID.
func (p *restrictionPoster) body(blockID string) ([]byte, error) {
	if p.it.hotel != nil {
		return json.Marshal(*p.it.hotel)
	}
	b := *p.it.blk
	b.CreateBlockRestriction.BlockID.ID = blockID
	return json.Marshal(b)
}

// scope of the item for the duplicate check.
func (p *restrictionPoster) scope() (code, rate, start, end string, days [7]bool) {
	if h := p.it.hotel; h != nil {
		x := h.Restriction
		if len(x.RatePlanCodes) > 0 {
			rate = x.RatePlanCodes[0]
		}
		return x.RestrictionStatus.Code, rate, x.Start, x.End, [7]bool{x.Monday, x.Tuesday, x.Wednesday, x.Thursday, x.Friday, x.Saturday, x.Sunday}
	}
	x := p.it.blk.CreateBlockRestriction
	return x.RestrictionStatus.Code, "", x.Start, x.End, [7]bool{x.Monday, x.Tuesday, x.Wednesday, x.Thursday, x.Friday, x.Saturday, x.Sunday}
}

// create runs read-then-create until the outcome is known or the verify budget is spent. A
// covering restriction on the first read of a job never sent before is the hotel's (matched);
// after a create whose answer was lost, in this run or an earlier one, it is ours.
func (p *restrictionPoster) create(ctx context.Context, j store.Job, blockID string, body []byte) outcome {
	// The restriction files are replayed as one export, so they share one slot.
	if !p.opt.take(ctx, restrictionSlot) {
		return outNotSent
	}
	st, cloud := p.opt.Store, p.opt.Cloud
	code, rate, start, end, days := p.scope()
	sentBefore := j.Status == store.Inflight // an earlier run's create had no answer
	var err error
	// unsure: a create of this run got no answer (timeout, 5xx). OPERA may store it late, so
	// the remaining tries only search; a second create could leave an orphan (phase 32k, H1).
	unsure := false
	for try := 0; ; try++ {
		if j, err = st.Begin(ctx, j); err != nil {
			return p.fail(err)
		}
		var hits []ohip.RestrictionHit
		if blockID != "" {
			hits, err = cloud.GetBlockRestrictions(ctx, blockID, start, end)
		} else {
			hits, err = cloud.GetRestrictions(ctx, start, end, rate)
		}
		if err != nil {
			return p.settle(ctx, j, outUnfinished, "duplicate check: "+err.Error()+"; verified on the next run")
		}
		for _, h := range mergeSpans(hits) {
			if blockID == "" && rate == "" && !h.House {
				continue // a hotel closing without a rate is a house restriction
			}
			if !covers(h, code, rate, start, end, days) {
				continue
			}
			if _, err := st.Done(ctx, j, p.it.key); err != nil {
				return p.fail(err)
			}
			if sentBefore || try > 0 {
				return outCreated // our own create, whose answer was lost
			}
			p.issue(transform.SeverityWarning, "", code, "restriction exists in OPERA Cloud: matched, nothing sent")
			return outMatched
		}
		if !unsure {
			if blockID != "" {
				err = cloud.CreateBlockRestriction(ctx, blockID, body)
			} else {
				err = cloud.CreateRestriction(ctx, body)
			}
			switch {
			case err == nil:
				if _, err := st.Done(ctx, j, p.it.key); err != nil {
					return p.fail(err)
				}
				return outCreated
			case ohip.Definite(err):
				return p.settle(ctx, j, outFailed, err.Error())
			}
			if j, err = st.Unknown(ctx, j, store.Scrub(err.Error())); err != nil {
				return p.fail(err)
			}
			unsure = true
		}
		if try >= len(p.opt.VerifyDelays) || !sleep(ctx, p.opt.VerifyDelays[try]) {
			p.issue(transform.SeverityError, "", "", "create outcome unknown ("+j.LastError+"); verified on the next run")
			return outUnfinished
		}
	}
}

func (p *restrictionPoster) settle(ctx context.Context, j store.Job, o outcome, cause string) outcome {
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
