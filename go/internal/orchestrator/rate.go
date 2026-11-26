package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Rate plans (phase 13, decisions.md 2026-10-25): created after the profiles and before the
// blocks and reservations, which use rate codes. Of several files with one rate code the
// highest OXI label is posted; a rate code already in the cloud is matched and nothing is
// sent; a rate waits until its advanced base rate exists.

// rateSource is one V5 rate code to create, with the older versions it supersedes.
type rateSource struct {
	code       string // V5 rate code (job store SrcID)
	file       string
	rate       *oxi.RateHeader
	superseded []string // files of older versions of the same rate code
}

// RateCounts are the rate outcomes of a live post. Fields are in sorted key order.
type RateCounts struct {
	Created    int `json:"created"`
	Failed     int `json:"failed"` // incl. rates that are not ACTIVE in V5
	Invalid    int `json:"invalid"`
	Matched    int `json:"matched"` // the rate code exists in the cloud: nothing sent
	Skipped    int `json:"skipped"` // done in an earlier run
	Superseded int `json:"superseded"`
	Unfinished int `json:"unfinished"`
	Updated    int `json:"updated,omitempty"` // in the cloud already, updated from a newer export (phase 19)
	Waiting    int `json:"waiting"`           // its base rate does not exist yet
}

func (c *RateCounts) add(o outcome) {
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
	case outInvalid:
		c.Invalid++
	case outUnfinished:
		c.Unfinished++
	case outWaiting:
		c.Waiting++
	}
}

// RatePlanCounts are the rate counts of a dry run. Fields are in sorted key order.
type RatePlanCounts struct {
	Failed     int `json:"failed"` // not ACTIVE in V5: the post marks them failed
	Invalid    int `json:"invalid"`
	Planned    int `json:"planned"`
	Skipped    int `json:"skipped"`
	Superseded int `json:"superseded"`
	Updates    int `json:"updates,omitempty"` // in the cloud, export changed, putRatePlan planned (phase 19d)
	Waiting    int `json:"waiting"`
}

const (
	rateStatusField     = "@rateStatus"
	inactiveRateProblem = "rate is not ACTIVE in V5; not migrated (OPERA Cloud rate plans have no inactive status): Failed"
	mapRatePlan         = "RatePlanMapping"
)

// latestRateSources keeps the newest version of each rate code and reports the others as
// superseded (warning), in the order the rates must be posted: a base rate before the rates
// built on it.
func latestRateSources(files []oxi.RateFile) ([]rateSource, []Issue) {
	latest, older := oxi.LatestRates(files)
	idx := map[string]int{}
	var out []rateSource
	for _, f := range latest {
		idx[f.Rate.Code] = len(out)
		out = append(out, rateSource{code: transform.RateCode(f.Rate), file: f.Path, rate: f.Rate})
	}
	var issues []Issue
	for _, f := range older {
		n := &out[idx[f.Rate.Code]]
		n.superseded = append(n.superseded, f.Path)
		issues = append(issues, Issue{
			Entity: store.EntityRate, File: f.Path, SrcID: n.code, Severity: transform.SeverityWarning,
			Problem: "older version of the rate (OXI label " + strconv.FormatInt(f.Rate.Label, 10) + ") than " + n.file +
				" (" + strconv.FormatInt(n.rate.Label, 10) + "); not posted, the newest version is",
		})
	}
	return rateOrder(out), issues
}

// rateOrder puts each rate after the rate of the run it is based on. A cycle keeps its V5
// order at the end; those rates then wait for each other.
func rateOrder(rs []rateSource) []rateSource {
	inRun := map[string]bool{}
	for _, r := range rs {
		inRun[r.code] = true
	}
	placed := map[string]bool{}
	var out []rateSource
	for len(out) < len(rs) {
		progress := false
		for _, r := range rs {
			if placed[r.code] {
				continue
			}
			if base := rateBase(r.rate); base == "" || base == r.code || !inRun[base] || placed[base] {
				placed[r.code] = true
				out = append(out, r)
				progress = true
			}
		}
		if !progress {
			for _, r := range rs {
				if !placed[r.code] {
					placed[r.code] = true
					out = append(out, r)
				}
			}
		}
	}
	return out
}

func rateBase(x *oxi.RateHeader) string { return strings.TrimSpace(x.AdvBaseRateCode) }

// missingBase lists the base rate ("rate:<V5 code>") when it is not in the cloud catalogue
// (hard rule 4), not done in the job store and not created in this run (run).
func missingBase(ctx context.Context, x *oxi.RateHeader, opt transform.RateOptions, st *store.Store, run map[string]bool) []string {
	base := rateBase(x)
	if base == "" || run[base] {
		return nil
	}
	if done, _ := isDone(ctx, st, store.EntityRate, base); done {
		return nil
	}
	if _, err := opt.Resolver.Code(mapRatePlan, base); err == nil {
		return nil
	}
	return []string{"rate:" + base}
}

// baseRateID gives the cloud code of a base rate created by the tool: done in the store, or
// created in this run (its target code). "" lets the transformer apply hard rule 4.
func baseRateID(st *store.Store, run map[string]bool, opt transform.RateOptions) func(string) string {
	return func(v5 string) string {
		if st != nil {
			if id, ok, err := st.DstID(context.Background(), store.EntityRate, v5); err == nil && ok {
				return id
			}
		}
		if run[v5] {
			if c, err := transform.RateTargetCode(opt.Resolver, v5); err == nil {
				return c
			}
		}
		return ""
	}
}

// rateBodies builds both bodies and their problems, without repeats (the rate code is checked
// by both transforms).
func rateBodies(x *oxi.RateHeader, opt transform.RateOptions) (*transform.RatePlanBody, *transform.RateSchedulesBody, []transform.Problem) {
	plan, ps := transform.RatePlanCreate(x, opt)
	sched, sps := transform.RateSchedules(x, opt)
	seen := map[transform.Problem]bool{}
	var out []transform.Problem
	for _, p := range append(ps, sps...) {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return plan, sched, out
}

// CheckRates is the rate part of `validate`: superseded versions, rates that are not ACTIVE
// (Failed in the post), a base rate in neither the cloud nor the files (the rate waits) and
// every transform problem.
func CheckRates(files []oxi.RateFile, opt transform.RateOptions) []Issue {
	srcs, out := latestRateSources(files)
	run := map[string]bool{}
	for _, s := range srcs {
		run[s.code] = true
	}
	for _, s := range srcs {
		add := func(ps []transform.Problem) {
			for _, p := range ps {
				out = append(out, Issue{Code: p.Code, Entity: store.EntityRate, Field: p.Field, File: s.file, Problem: p.Problem, Severity: p.Severity, SrcID: s.code})
			}
		}
		if !transform.RateActive(s.rate) {
			add([]transform.Problem{{Field: rateStatusField, Code: strings.ToUpper(strings.TrimSpace(s.rate.Status)), Severity: transform.SeverityError, Problem: inactiveRateProblem}})
			continue
		}
		o := opt
		o.BaseRate = baseRateID(nil, run, opt)
		if missing := missingBase(context.Background(), s.rate, opt, nil, run); len(missing) > 0 {
			base := rateBase(s.rate)
			add([]transform.Problem{{Field: "advBaseRateCode", Code: base, Severity: transform.SeverityPending,
				Problem: "base rate " + base + " is not in the cloud nor in these files: the rate waits for it"}})
			// Not an error as well: the post waits instead of failing.
			o.BaseRate = func(string) string { return base }
		}
		_, _, ps := rateBodies(s.rate, o)
		add(ps)
	}
	return out
}

// planRates plans getRatePlan (the duplicate check), postRatePlan and postRatePlanSchedules of
// each rate, base rates first. The rates of the run are available to the ones built on them.
func planRates(ctx context.Context, p *Plan, rates []rateSource, pkgs *packageRun, opt Options) error {
	if len(rates) == 0 {
		return nil
	}
	p.Rates = &RatePlanCounts{}
	run := map[string]bool{}
	for _, r := range rates {
		p.Rates.Superseded += len(r.superseded)
		if done, err := isDone(ctx, opt.Store, store.EntityRate, r.code); err != nil {
			return err
		} else if done {
			p.Rates.Skipped++
			run[r.code] = true
			updating := false
			if opt.UpdateChanged {
				o := opt.Rate
				o.BaseRate = baseRateID(opt.Store, run, opt.Rate)
				o.Package = pkgs.lookup(opt.Store)
				o.PackageGroup = pkgs.groupLookup(opt.Store)
				reqs, ps := planRateUpdate(ctx, r, o, opt.Store)
				p.addProblems(store.EntityRate, r.code, r.file, ps)
				if len(reqs) > 0 {
					p.Rates.Updates++
					p.Requests = append(p.Requests, reqs...)
					updating = true
				}
			}
			p.addSkipped(ctx, opt.Store, store.EntityRate, r.code, r.file, skipNote(updating, false))
			continue
		}
		if !transform.RateActive(r.rate) {
			p.Rates.Failed++
			p.addProblems(store.EntityRate, r.code, r.file, []transform.Problem{{Field: rateStatusField,
				Code: strings.ToUpper(strings.TrimSpace(r.rate.Status)), Severity: transform.SeverityError, Problem: inactiveRateProblem}})
			continue
		}
		missing := append(missingBase(ctx, r.rate, opt.Rate, opt.Store, run), pkgs.missing(r.rate, opt.Store, opt.Rate.Resolver)...)
		if len(missing) > 0 {
			p.Rates.Waiting++
			p.Waiting = append(p.Waiting, WaitingItem{File: r.file, Missing: missing, SrcID: r.code})
			continue
		}
		o := opt.Rate
		o.BaseRate = baseRateID(opt.Store, run, opt.Rate)
		o.Package = pkgs.lookup(opt.Store)
		o.PackageGroup = pkgs.groupLookup(opt.Store)
		plan, sched, ps := rateBodies(r.rate, o)
		p.addProblems(store.EntityRate, r.code, r.file, ps)
		if plan == nil || transform.HasErrors(ps) {
			p.Rates.Invalid++
			continue
		}
		p.Rates.Planned++
		run[r.code] = true
		path := "/rtp/v1/hotels/" + o.HotelID + "/ratePlans"
		target := plan.RatePlan.RatePlanCode
		req := func(op, method, path string, body any) Request {
			return Request{Entity: store.EntityRate, SrcID: r.code, File: r.file, Operation: op, Method: method, Path: path, Body: body}
		}
		p.Requests = append(p.Requests,
			req("getRatePlan", "GET", path+"/"+target, nil),
			req("postRatePlan", "POST", path, plan))
		if sched != nil {
			p.Requests = append(p.Requests, req("postRatePlanSchedules", "POST", path+"/"+target+"/schedules", sched))
		}
	}
	return nil
}

// postRates posts the rates one after the other, base rates first: a rate needs its base in
// the cloud before it can be created, and a run has few rate codes.
func postRates(ctx context.Context, rates []rateSource, pkgs *packageRun, hashes *fileHashes, opt PostOptions) (RateCounts, []jobResult) {
	var counts RateCounts
	results := make([]jobResult, len(rates))
	if opt.Rate.PackageGroupExists == nil && opt.Cloud != nil {
		opt.Rate.PackageGroupExists = groupExistsCache(opt.Cloud) // one read per code and run (phase 40f)
	}
	for i, r := range rates {
		ControlFrom(ctx).wait(ctx) // a paused post holds the next rate back
		if ctx.Err() != nil {
			break
		}
		if opt.closed(r.file) {
			results[i] = notSentResult()
		} else {
			results[i] = postRate(ctx, r, pkgs, hashes.of(r.file), opt)
		}
		opt.event("rate", r.code, r.file, results[i], r.superseded...)
		counts.add(results[i].profile)
		counts.Superseded += len(r.superseded)
	}
	return counts, results
}

// ratePoster carries one rate job's context.
type ratePoster struct {
	opt  PostOptions
	src  rateSource
	hash string
	ropt transform.RateOptions
	out  jobResult
}

func (p *ratePoster) issue(severity, field, code, problem string) {
	p.out.problems = append(p.out.problems, Issue{Code: code, Entity: store.EntityRate, Field: field, File: p.src.file,
		Problem: problem, Severity: severity, SrcID: p.src.code})
}

func (p *ratePoster) fail(err error) outcome {
	p.issue(transform.SeverityError, "", "", err.Error())
	return outFailed
}

// postRate: getRatePlan first, so a re-run or a lost answer never makes a second rate plan
// (no blind create retry); a rate plan the cloud has already is matched and nothing is sent.
func postRate(ctx context.Context, src rateSource, pkgs *packageRun, hash string, opt PostOptions) jobResult {
	ctx = store.WithJob(ctx, store.EntityRate, src.code, store.StepCreate)
	st := opt.Store
	p := &ratePoster{opt: opt, src: src, hash: hash, out: jobResult{ar: outNone, routing: outNone}}
	p.ropt = opt.Rate
	p.ropt.BaseRate = baseRateID(st, nil, opt.Rate)
	p.ropt.Package = pkgs.lookup(st)
	p.ropt.PackageGroup = pkgs.groupLookup(st)
	p.out.profile = func() outcome {
		j, ok, err := st.Get(ctx, store.EntityRate, src.code, store.StepCreate)
		if err != nil {
			return p.fail(err)
		}
		if ok && j.Status == store.Done {
			// Phase 19d: a changed export updates the rate plan (header and schedules).
			c := change{entity: store.EntityRate, srcID: src.code, file: src.file, fileHash: hash, label: "rate plan", created: j, issue: p.issue}
			if j.FileHash != hash && opt.UpdateChanged {
				if c.raw = p.rateVersion(); c.raw == nil {
					_, _, ps := rateBodies(src.rate, p.ropt)
					for _, pr := range ps {
						p.issue(pr.Severity, pr.Field, pr.Code, pr.Problem)
					}
					p.issue(transform.SeverityWarning, "", "", "export changed since the rate plan was posted (cloud ID "+j.DstID+"); the new version is invalid, not updated")
					return outInvalid
				}
				if missing := pkgs.missing(src.rate, st, p.ropt.Resolver); len(missing) > 0 {
					p.issue(transform.SeverityError, "packages", "", "rate plan update waits for "+strings.Join(missing, ", ")+"; tried again on the next run")
					return outUnfinished
				}
				c.update = p.rateUpdater()
				c.verify = p.rateVerify()
			}
			o := updateChanged(ctx, opt, c)
			if o == outChanged || o == outFailed || o == outUpdateFailed || o == outUnfinished {
				return o
			}
			if so := p.schedules(ctx, j.DstID); so == outFailed || so == outUnfinished {
				return so
			}
			if o == outUpdated {
				return o
			}
			return outSkipped
		}
		if !transform.RateActive(src.rate) {
			p.issue(transform.SeverityError, rateStatusField, strings.ToUpper(strings.TrimSpace(src.rate.Status)), inactiveRateProblem)
			j, err := st.Enqueue(ctx, store.EntityRate, src.code, store.StepCreate, src.file, hash)
			if err == nil && (j.Status == store.Pending || j.Status == store.Waiting) {
				_, err = st.Reject(ctx, j, inactiveRateProblem)
			}
			if err != nil {
				return p.fail(err)
			}
			return outFailed
		}
		if missing := append(missingBase(ctx, src.rate, p.ropt, st, nil), pkgs.missing(src.rate, st, p.ropt.Resolver)...); len(missing) > 0 {
			j, err := st.Enqueue(ctx, store.EntityRate, src.code, store.StepCreate, src.file, hash)
			if err == nil && (j.Status == store.Pending || j.Status == store.Waiting) {
				_, err = st.Wait(ctx, j, missing)
			}
			if err != nil {
				return p.fail(err)
			}
			field, code := "advBaseRateCode", rateBase(src.rate)
			if !strings.HasPrefix(missing[0], "rate:") {
				field, code = "packages", ""
			}
			p.issue(transform.SeverityPending, field, code, "waits for "+strings.Join(missing, ", "))
			return outWaiting
		}
		plan, sched, ps := rateBodies(src.rate, p.ropt)
		for _, pr := range ps {
			p.issue(pr.Severity, pr.Field, pr.Code, pr.Problem)
		}
		if plan == nil || transform.HasErrors(ps) {
			return outInvalid
		}
		raw, err := json.Marshal(plan)
		if err != nil {
			return p.fail(err)
		}
		j, err = st.Enqueue(ctx, store.EntityRate, src.code, store.StepCreate, src.file, hash)
		if err == nil && j.Status == store.Waiting {
			j, err = st.Release(ctx, j)
		}
		if err != nil {
			return p.fail(err)
		}
		if j.Status == store.Done {
			return outSkipped
		}
		target := plan.RatePlan.RatePlanCode
		o := p.create(ctx, j, target, raw, sched != nil, versionSeed(src.file, p.rateVersion()))
		if o == outCreated {
			if so := p.schedules(ctx, target); so == outFailed || so == outUnfinished {
				return so
			}
		}
		return o
	}()
	opt.Log("rate %s: %s", src.code, outcomeName(p.out.profile))
	return p.out
}

// create runs read-then-create (getRatePlan) until the outcome is known or the verify budget
// is spent. A rate plan found on the first read is the hotel's (matched, nothing more is
// sent) unless this tool made the schedules job before an earlier create: then it is ours.
// seed is the version recorded with the code when the rate plan is ours.
func (p *ratePoster) create(ctx context.Context, j store.Job, target string, body []byte, hasSchedules bool, seed *store.VersionSeed) outcome {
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
			return p.fail(err)
		}
		hit, err := p.opt.Cloud.GetRatePlan(ctx, target)
		if err != nil {
			return p.settle(ctx, j, outUnfinished, "duplicate check: "+err.Error()+"; verified on the next run")
		}
		if hit.Found {
			_, ours, err := st.Get(ctx, store.EntityRate, p.src.code, store.StepRateSchedules)
			if err != nil {
				return p.fail(err)
			}
			var mine *store.VersionSeed
			if ours || try > 0 {
				mine = seed
			}
			if _, err := st.DoneSeed(ctx, j, target, mine); err != nil {
				return p.fail(err)
			}
			if ours || try > 0 {
				return outCreated // our own create, whose answer was lost
			}
			p.issue(transform.SeverityWarning, "rateCode", p.src.code, "rate plan "+target+" exists in OPERA Cloud: matched, nothing sent")
			return outMatched
		}
		if !unsure {
			// The schedules job is made before the create, so a crash right after it cannot leave
			// the rate plan without its schedules.
			if hasSchedules {
				if _, err := st.Enqueue(ctx, store.EntityRate, p.src.code, store.StepRateSchedules, p.src.file, p.hash); err != nil {
					return p.fail(err)
				}
			}
			err = p.opt.Cloud.CreateRatePlan(ctx, body)
			switch {
			case err == nil:
				if _, err := st.DoneSeed(ctx, j, target, seed); err != nil {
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

// schedules posts the rate plan's schedules when its job is open. The rate plan is read first:
// schedulesDefined means an earlier post arrived although its answer was lost, so nothing is
// sent twice. outNone: nothing to do.
func (p *ratePoster) schedules(ctx context.Context, target string) outcome {
	ctx = store.WithJob(ctx, store.EntityRate, p.src.code, store.StepRateSchedules)
	st := p.opt.Store
	j, ok, err := st.Get(ctx, store.EntityRate, p.src.code, store.StepRateSchedules)
	if err != nil {
		return p.fail(err)
	}
	if !ok || j.Status == store.Done {
		return outNone
	}
	if j.Status == store.Failed {
		// Every post tries a failed step again (decisions.md 2026-10-23).
		if j, err = st.Retry(ctx, j); err != nil {
			return p.fail(err)
		}
	}
	body, ps := transform.RateSchedules(p.src.rate, p.ropt)
	if transform.HasErrors(ps) {
		for _, pr := range ps {
			p.issue(pr.Severity, pr.Field, pr.Code, pr.Problem)
		}
		return outInvalid
	}
	if j, err = st.Begin(ctx, j); err != nil {
		return p.fail(err)
	}
	if body == nil {
		// Every schedule ended before the business date since the create: nothing to send.
		if _, err := st.Done(ctx, j, target); err != nil {
			return p.fail(err)
		}
		return outNone
	}
	hit, err := p.opt.Cloud.GetRatePlan(ctx, target)
	if err != nil {
		return p.settle(ctx, j, outUnfinished, "schedules check: "+err.Error()+"; verified on the next run")
	}
	toSend := body.RatePlanScheduleList
	if hit.SchedulesDefined {
		// An earlier post arrived, whole or in part (an answer lost, a stop between batches, a
		// failed read-back): only the schedules OPERA does not hold yet are sent (phase 40k).
		got, err := p.opt.Cloud.ReadRatePlan(ctx, target)
		if err != nil {
			return p.settle(ctx, j, outUnfinished, "schedules check: "+err.Error()+"; verified on the next run")
		}
		if got == nil {
			return p.settle(ctx, j, outFailed, "schedules check: rate plan "+target+" not found")
		}
		if toSend = transform.MissingSchedules(body, cloudRatePlan(got).Schedules); len(toSend) == 0 {
			if o := p.readBackSchedules(ctx, j, target, body); o != outNone {
				return o
			}
			if _, err := st.Done(ctx, j, target); err != nil {
				return p.fail(err)
			}
			return outSkipped
		}
	}
	if o := p.sendSchedules(ctx, j, target, toSend); o != outNone {
		return o
	}
	if o := p.readBackSchedules(ctx, j, target, body); o != outNone {
		return o
	}
	if _, err := st.Done(ctx, j, target); err != nil {
		return p.fail(err)
	}
	return outCreated
}

// scheduleRequestMax is the size a postRatePlanSchedules body is kept under (phase 40k): VPIRH's
// OPERA Cloud answers HTTP 413 above 102,400 bytes ("Request content length 1300114 bytes exceeds
// max allowed 102400 bytes", BAR-AI, post 20261126-223449); the margin leaves room for the
// headers and envelope.
const scheduleRequestMax = 95_000

// sendSchedules posts the schedules in batches that stay under scheduleRequestMax, one call after
// the other. A batch OPERA still answers 413 is split in two and sent again. outNone: all sent. A
// refusal fails the step; an unknown outcome leaves it unfinished, and the next run sends only the
// schedules OPERA does not hold (MissingSchedules), so none is created twice.
func (p *ratePoster) sendSchedules(ctx context.Context, j store.Job, target string, list []transform.RateSchedule) outcome {
	batches, err := scheduleBatches(p.opt.Rate.HotelID, target, list)
	if err != nil {
		return p.fail(err)
	}
	var send func(b []transform.RateSchedule) outcome
	send = func(b []transform.RateSchedule) outcome {
		raw, err := json.Marshal(transform.RateSchedulesBody{HotelID: p.opt.Rate.HotelID, RatePlanCode: target, RatePlanScheduleList: b})
		if err != nil {
			return p.fail(err)
		}
		err = p.opt.Cloud.CreateRatePlanSchedules(ctx, target, raw)
		var he *ohip.HTTPError
		switch {
		case err == nil:
			return outNone
		case errors.As(err, &he) && he.Status == http.StatusRequestEntityTooLarge && len(b) > 1:
			if o := send(b[:len(b)/2]); o != outNone {
				return o
			}
			return send(b[len(b)/2:])
		case ohip.Definite(err):
			return p.settle(ctx, j, outFailed, "schedules: "+err.Error())
		}
		return p.settle(ctx, j, outUnfinished, "schedules outcome unknown ("+err.Error()+"); the next run sends the schedules OPERA does not hold")
	}
	for _, b := range batches {
		if o := send(b); o != outNone {
			return o
		}
	}
	return outNone
}

// scheduleBatches cuts the schedules into batches whose postRatePlanSchedules body stays under
// scheduleRequestMax, in export order.
func scheduleBatches(hotel, target string, list []transform.RateSchedule) ([][]transform.RateSchedule, error) {
	empty, err := json.Marshal(transform.RateSchedulesBody{HotelID: hotel, RatePlanCode: target, RatePlanScheduleList: []transform.RateSchedule{}})
	if err != nil {
		return nil, err
	}
	var out [][]transform.RateSchedule
	var cur []transform.RateSchedule
	size := len(empty)
	for _, s := range list {
		raw, err := json.Marshal(s)
		if err != nil {
			return nil, err
		}
		if len(cur) > 0 && size+len(raw)+1 > scheduleRequestMax {
			out, cur, size = append(out, cur), nil, len(empty)
		}
		cur = append(cur, s)
		size += len(raw) + 1 // the comma between schedules
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out, nil
}

// readBackSchedules reads the rate plan back after its schedules were sent (phase 40e, user
// 2026-11-26) and compares each schedule, prices included: OPERA accepted an extraChildRate on
// a hotel with age buckets and kept nothing (UAT HRSSG, phase 40b). outNone: all held as sent.
// A difference fails the step; a read that fails leaves it unfinished, checked on the next run.
func (p *ratePoster) readBackSchedules(ctx context.Context, j store.Job, target string, sent *transform.RateSchedulesBody) outcome {
	got, err := p.opt.Cloud.ReadRatePlan(ctx, target)
	if err != nil {
		return p.settle(ctx, j, outUnfinished, "schedules read-back: "+err.Error()+"; checked on the next run")
	}
	if got == nil {
		return p.settle(ctx, j, outFailed, "schedules read-back: rate plan "+target+" not found")
	}
	diff := transform.CheckSchedulesCreated(sent, cloudRatePlan(got).Schedules)
	// Room transaction codes (phase 40c): compared when OPERA returns some. A hotel without
	// transaction codes by room type (UAT HRSSG) keeps none and returns none; VPIRH returns them.
	if plan, _, _ := rateBodies(p.src.rate, p.ropt); plan != nil && plan.RatePlan.TransactionDetails != nil && len(got.RoomTransactionCodes) > 0 {
		diff = append(diff, roomTransactionDiff(plan.RatePlan.TransactionDetails.RoomTransactionCodes, got.RoomTransactionCodes)...)
	}
	if len(diff) > 0 {
		return p.settle(ctx, j, outFailed, "schedules read-back: OPERA Cloud does not hold what was sent: "+strings.Join(diff, "; "))
	}
	return outNone
}

// roomTransactionDiff names each room type whose transaction code OPERA Cloud does not hold as
// sent (phase 40c).
func roomTransactionDiff(sent []transform.RateRoomTransactionCode, got []json.RawMessage) []string {
	have := map[string]string{}
	for _, raw := range got {
		var r struct {
			RoomType        string `json:"roomType"`
			TransactionCode string `json:"transactionCode"`
		}
		if json.Unmarshal(raw, &r) == nil && r.RoomType != "" {
			have[strings.ToUpper(r.RoomType)] = r.TransactionCode
		}
	}
	var diff []string
	for _, s := range sent {
		if h, ok := have[strings.ToUpper(s.RoomType)]; !ok || h != s.TransactionCode {
			if !ok {
				h = "none"
			}
			diff = append(diff, "room type "+s.RoomType+" transaction code "+h+", sent "+s.TransactionCode)
		}
	}
	return diff
}

// settle records a failure (failed) or an unknown outcome (unfinished, verified next run).
func (p *ratePoster) settle(ctx context.Context, j store.Job, o outcome, cause string) outcome {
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
