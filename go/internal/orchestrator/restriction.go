package orchestrator

import (
	"context"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Restrictions (phase 14, decisions.md 2026-10-25): the RAVR files of a run are replayed as one
// export by transform.Restrictions, and each closing left is one job, keyed by its scope, code
// and dates. Restrictions come after the rates and blocks they name, before the reservations.

// RestrictionCounts of a run. Fields are in sorted key order.
type RestrictionCounts struct {
	Files    int `json:"files"`    // RAVR files of the run
	Invalid  int `json:"invalid"`  // closings not planned: the replay has an error
	NoEffect int `json:"noEffect"` // files that give no request (open, clear, cancelled, past)
	Planned  int `json:"planned"`
	Skipped  int `json:"skipped"` // done in the job store
	Waiting  int `json:"waiting"` // block restrictions whose block is not in the cloud nor in the run
}

// restrictionItem is one closing to post.
type restrictionItem struct {
	key   string
	block string // V5 block code; "" for a hotel restriction
	files []string
	hotel *transform.RestrictionBody
	blk   *transform.BlockRestrictionBody
}

// collectRestrictions parses the RAVR files of a run. Other files and files that do not parse
// are left to collectSources, which reports parse errors once.
func collectRestrictions(ctx context.Context, files []string) []oxi.RavrFile {
	var out []oxi.RavrFile
	for _, f := range files {
		if !oxi.IsRestrictionFile(f) {
			continue
		}
		parsed, err := oxi.ParseFileCtx(ctx, f)
		if err != nil || parsed.Kind != oxi.KindRestriction {
			continue
		}
		out = append(out, oxi.RavrFile{Path: f, Ravr: parsed.Restriction, Unknown: parsed.Unknown})
	}
	return out
}

// restrictionItems lists the closings of a replay with their job keys, hotel ones first.
func restrictionItems(res *transform.RestrictionResult) []restrictionItem {
	var out []restrictionItem
	for i := range res.Restrictions {
		b := &res.Restrictions[i]
		x := b.Restriction
		rate := "*"
		if len(x.RatePlanCodes) > 0 {
			rate = strings.Join(x.RatePlanCodes, ",")
		}
		out = append(out, restrictionItem{key: "hotel|" + rate + "|" + x.RestrictionStatus.Code + "|" + x.Start + ".." + x.End, files: b.Files, hotel: b})
	}
	for i := range res.BlockRestrictions {
		b := &res.BlockRestrictions[i]
		x := b.CreateBlockRestriction
		out = append(out, restrictionItem{key: "block:" + b.BlockCode + "|" + x.RestrictionStatus.Code + "|" + x.Start + ".." + x.End,
			block: b.BlockCode, files: b.Files, blk: b})
	}
	return out
}

// restrictionIssues turns the replay's problems into issues. The transformer names the file in
// the field ("eh.ravr.1604.xml/currentRestrictionCode"); the issue gets the path and the label.
func restrictionIssues(files []oxi.RavrFile, ps []transform.Problem) []Issue {
	byName := map[string]oxi.RavrFile{}
	for _, f := range files {
		byName[filepath.Base(f.Path)] = f
	}
	out := make([]Issue, 0, len(ps))
	for _, p := range ps {
		is := Issue{Code: p.Code, Entity: store.EntityRestriction, Field: p.Field, Problem: p.Problem, Severity: p.Severity}
		name, field, _ := strings.Cut(p.Field, "/")
		if f, ok := byName[name]; ok {
			is.File, is.Field, is.SrcID = f.Path, field, strconv.FormatInt(f.Ravr.Label, 10)
		}
		out = append(out, is)
	}
	return out
}

func firstFile(files []string) string {
	if len(files) == 0 {
		return ""
	}
	return files[0]
}

// replayRestrictions replays the files with the block IDs left as placeholders, so the job
// keys do not depend on the cloud IDs.
func replayRestrictions(files []oxi.RavrFile, opt transform.RestrictionOptions) (*transform.RestrictionResult, []Issue, bool) {
	opt.BlockID = nil
	res, ps := transform.Restrictions(files, opt)
	return res, restrictionIssues(files, ps), transform.HasErrors(ps)
}

// CheckRestrictions is the restriction part of `validate`: every replay problem, and a block
// restriction whose block is not in the files (it waits unless the block is in the cloud, which
// the online check asks).
func CheckRestrictions(files []oxi.RavrFile, opt transform.RestrictionOptions, blocksInRun map[string]bool) []Issue {
	if len(files) == 0 {
		return nil
	}
	res, out, _ := replayRestrictions(files, opt)
	for _, it := range restrictionItems(res) {
		if it.block == "" || blocksInRun[it.block] {
			continue
		}
		out = append(out, Issue{Code: it.block, Entity: store.EntityRestriction, Field: "blockCode", File: firstFile(it.files), SrcID: it.key,
			Severity: transform.SeverityPending, Problem: RestrictionBlockWaits})
	}
	return out
}

// RestrictionBlockWaits is the warning of a block restriction whose block is not in the files.
const RestrictionBlockWaits = "block is not in these files: the restriction waits for it unless it is already in the cloud"

// RestrictionBlocks lists the V5 block codes the block restrictions of a replay need, with the
// first file and job key of each, for the online check.
func RestrictionBlocks(files []oxi.RavrFile, opt transform.RestrictionOptions) map[string][2]string {
	res, _, _ := replayRestrictions(files, opt)
	out := map[string][2]string{}
	for _, it := range restrictionItems(res) {
		if _, seen := out[it.block]; it.block != "" && !seen {
			out[it.block] = [2]string{firstFile(it.files), it.key}
		}
	}
	return out
}

// planRestrictions plans the duplicate check and the create of each closing left by the
// replay. An error anywhere in the replay plans none of them: the net state is one result, and
// an event left out (an unmapped opening) could leave a stale closing (decisions.md 2026-10-25).
func planRestrictions(ctx context.Context, p *Plan, files []oxi.RavrFile, availableBlocks map[string]bool, opt Options) error {
	if len(files) == 0 {
		return nil
	}
	p.Restrictions = &RestrictionCounts{Files: len(files)}
	res, issues, failed := replayRestrictions(files, opt.Restriction)
	p.Problems = append(p.Problems, issues...)
	p.Restrictions.NoEffect = len(res.Skipped)
	items := restrictionItems(res)
	if failed {
		p.Restrictions.Invalid = len(items)
		return nil
	}
	hotel := opt.Restriction.HotelID
	ids := blockID(opt.Store)
	for _, it := range items {
		done, err := isDone(ctx, opt.Store, store.EntityRestriction, it.key)
		if err != nil {
			return err
		}
		if done {
			p.Restrictions.Skipped++
			p.addSkipped(ctx, opt.Store, store.EntityRestriction, it.key, firstFile(it.files), skipNote(false, false))
			continue
		}
		req := func(op, method, path string, body any) Request {
			return Request{Entity: store.EntityRestriction, SrcID: it.key, File: firstFile(it.files), Operation: op, Method: method, Path: path, Body: body}
		}
		if it.hotel != nil {
			x := it.hotel.Restriction
			q := url.Values{"restrictionSearchCriteriaStartDate": {x.Start}, "end": {x.End}}
			if len(x.RatePlanCodes) > 0 {
				q.Set("ratePlanCode", x.RatePlanCodes[0])
			}
			path := "/par/v1/hotels/" + hotel + "/restrictions"
			p.Requests = append(p.Requests, req("getRestrictionsByDateRange", "GET", path+"?"+q.Encode(), nil), req("postRestriction", "POST", path, *it.hotel))
			p.Restrictions.Planned++
			continue
		}
		if !availableBlocks[it.block] && !blockReady(ctx, opt.Store, it.block) {
			p.Restrictions.Waiting++
			p.Waiting = append(p.Waiting, WaitingItem{File: firstFile(it.files), Missing: []string{"block:" + it.block}, SrcID: it.key})
			continue
		}
		body := *it.blk
		body.CreateBlockRestriction.BlockID.ID = ids(it.block)
		x := body.CreateBlockRestriction
		path := "/blk/v1/blocks/" + x.BlockID.ID + "/restrictions" // as the grid path: placeholder resolved at posting
		q := url.Values{"hotelId": {hotel}, "startDate": {x.Start}, "endDate": {x.End}}
		p.Requests = append(p.Requests, req("getBlockRestrictions", "GET", path+"?"+q.Encode(), nil), req("postBlockRestriction", "POST", path, body))
		p.Restrictions.Planned++
	}
	return nil
}
