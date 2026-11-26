package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strings"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Package groups (phase 39, decisions.md 2026-11-24): V5 package exports with packageElement
// GROUP. They are posted after the packages, which they hold, and before the rates. A group
// already in OPERA Cloud is matched and nothing is sent; a group is never updated. A member
// package the run creates but that is not in the cloud yet makes the group wait; a member that
// is in neither is an error.

// PackageGroupCounts are the package group outcomes of a live post. Sorted key order.
type PackageGroupCounts struct {
	Created    int `json:"created"`
	Failed     int `json:"failed"`
	Invalid    int `json:"invalid"`
	Matched    int `json:"matched"` // the group code exists in the cloud: nothing sent
	Skipped    int `json:"skipped"` // done in an earlier run
	Superseded int `json:"superseded"`
	Unfinished int `json:"unfinished"`
	Waiting    int `json:"waiting"` // a member package of the run is not in the cloud yet
}

func (c *PackageGroupCounts) add(o outcome) {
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

// PackageGroupPlanCounts are the package group counts of a dry run. Sorted key order.
type PackageGroupPlanCounts struct {
	Invalid    int `json:"invalid"`
	Planned    int `json:"planned"`
	Skipped    int `json:"skipped"`
	Superseded int `json:"superseded"`
	Waiting    int `json:"waiting"`
}

// splitGroups separates the package groups from the element packages (same files, same
// newest-version rule).
func splitGroups(srcs []packageSource) (elements, groups []packageSource) {
	for _, s := range srcs {
		if s.pkg.IsGroup() {
			groups = append(groups, s)
		} else {
			elements = append(elements, s)
		}
	}
	return elements, groups
}

// groupOptions are the group transformer's options: the package options' resolver and hotel,
// the packages the tool makes, and (online) whether the cloud has a package code.
func groupOptions(opt transform.PackageOptions, run *packageRun, st *store.Store) transform.PackageGroupOptions {
	return transform.PackageGroupOptions{Resolver: opt.Resolver, HotelID: opt.HotelID, Created: run.lookup(st),
		MemberExists: opt.PackageExists, MemberDescription: opt.PackageDescription}
}

func groupIssues(s packageSource, ps []transform.Problem) []Issue {
	var out []Issue
	for _, p := range ps {
		out = append(out, Issue{Code: p.Code, Entity: store.EntityPackageGroup, Field: p.Field, File: s.file, Problem: p.Problem, Severity: p.Severity, SrcID: s.code})
	}
	return out
}

// checkPackageGroups is the group part of `validate`: every transform problem. Members made
// from the same files count as created.
func checkPackageGroups(groups []packageSource, opt transform.PackageOptions, run *packageRun) []Issue {
	var out []Issue
	for _, s := range groups {
		_, ps := transform.PackageGroup(s.pkg, groupOptions(opt, run, nil))
		out = append(out, groupIssues(s, ps)...)
	}
	return out
}

// planPackageGroups plans getPackageGroups (the duplicate check) and postPackageGroup.
func planPackageGroups(ctx context.Context, p *Plan, groups []packageSource, run *packageRun, opt Options) error {
	if len(groups) == 0 {
		return nil
	}
	p.PackageGroups = &PackageGroupPlanCounts{}
	for _, s := range groups {
		p.PackageGroups.Superseded += len(s.superseded)
		if id, ok, err := dstID(ctx, opt.Store, store.EntityPackageGroup, s.code); err != nil {
			return err
		} else if ok {
			if run != nil && run.groupsReady != nil {
				run.groupsReady[s.code] = id
			}
			p.PackageGroups.Skipped++
			p.addSkipped(ctx, opt.Store, store.EntityPackageGroup, s.code, s.file, skipNote(false, false))
			continue
		}
		if missing := run.missingCodes(s.pkg.Members, opt.Store, opt.Package.Resolver); len(missing) > 0 {
			p.PackageGroups.Waiting++
			p.Waiting = append(p.Waiting, WaitingItem{File: s.file, Missing: missing, SrcID: s.code})
			continue
		}
		gopt := groupOptions(opt.Package, run, opt.Store)
		gopt.MemberDescription = run.plannedDescription
		body, ps := transform.PackageGroup(s.pkg, gopt)
		p.Problems = append(p.Problems, groupIssues(s, ps)...)
		if body == nil {
			p.PackageGroups.Invalid++
			continue
		}
		p.PackageGroups.Planned++
		code := body.PackageGroups.PackageGroup[0].Code
		if run != nil && run.groupsReady != nil {
			run.groupsReady[s.code] = code // the rates of the dry run may use it (phase 40f)
		}
		path := "/rtp/v1/hotels/" + opt.Package.HotelID + "/packageGroups"
		p.Requests = append(p.Requests,
			Request{Entity: store.EntityPackageGroup, SrcID: s.code, File: s.file, Operation: "getPackageGroups", Method: "GET", Path: path + "?code=" + url.QueryEscape(code)},
			Request{Entity: store.EntityPackageGroup, SrcID: s.code, File: s.file, Operation: "postPackageGroup", Method: "POST", Path: path, Body: body})
	}
	return nil
}

// plannedDescription is a member's description in a dry run's group body (phase 39f). The live
// post reads it from OPERA Cloud (phase 39c); the dry run is offline, so a member the run
// creates gets the description of its own planned create body, and any other member the
// placeholder the post fills in.
func (r *packageRun) plannedDescription(code string) string {
	if d, ok := r.planned[code]; ok {
		return d
	}
	return "{{packageDescription:" + code + "}}"
}

// postPackageGroups posts the groups one after the other, after the packages of the run.
func postPackageGroups(ctx context.Context, groups []packageSource, run *packageRun, hashes *fileHashes, opt PostOptions) (PackageGroupCounts, []jobResult) {
	var counts PackageGroupCounts
	results := make([]jobResult, len(groups))
	exists := packageExistsCache(opt)
	for i, s := range groups {
		ControlFrom(ctx).wait(ctx)
		if ctx.Err() != nil {
			break
		}
		if opt.closed(s.file) {
			results[i] = notSentResult()
		} else {
			results[i] = postPackageGroup(ctx, s, hashes.of(s.file), run, exists, opt)
		}
		opt.event("packageGroup", s.code, s.file, results[i])
		counts.add(results[i].profile)
		counts.Superseded += len(s.superseded)
	}
	return counts, results
}

// groupExistsCache answers whether OPERA Cloud has a package group code (getPackageGroups,
// one read per code and rate run; phase 40f). A read that fails answers no: the rate is then
// reported with the code it could not resolve and tried again on the next run.
func groupExistsCache(cloud Cloud) func(string) bool {
	seen := map[string]bool{}
	return func(code string) bool {
		if v, ok := seen[code]; ok {
			return v
		}
		_, found, err := cloud.GetPackageGroup(context.Background(), code)
		seen[code] = found && err == nil
		return seen[code]
	}
}

// packageExists answers whether the cloud has a package code and the description it holds;
// err when it could not be read.
type packageExists func(code string) (desc string, found bool, err error)

type memberRead struct {
	desc  string
	found bool
}

// packageExistsCache reads each member package code once per run (getPackage): the one read
// answers both the member check and the member's description (phase 39c).
func packageExistsCache(opt PostOptions) packageExists {
	seen := map[string]memberRead{}
	return func(code string) (string, bool, error) {
		if v, ok := seen[code]; ok {
			return v.desc, v.found, nil
		}
		desc, found, err := opt.Cloud.PackageDescription(context.Background(), code)
		if err != nil {
			return "", false, err
		}
		seen[code] = memberRead{desc, found}
		return desc, found, nil
	}
}

type groupPoster struct {
	opt PostOptions
	src packageSource
	out jobResult
}

func (p *groupPoster) issue(severity, field, code, problem string) {
	p.out.problems = append(p.out.problems, Issue{Code: code, Entity: store.EntityPackageGroup, Field: field, File: p.src.file,
		Problem: problem, Severity: severity, SrcID: p.src.code})
}

func (p *groupPoster) fail(err error) outcome {
	p.issue(transform.SeverityError, "", "", err.Error())
	return outFailed
}

func postPackageGroup(ctx context.Context, src packageSource, hash string, run *packageRun, exists packageExists, opt PostOptions) jobResult {
	ctx = store.WithJob(ctx, store.EntityPackageGroup, src.code, store.StepCreate)
	st := opt.Store
	p := &groupPoster{opt: opt, src: src, out: jobResult{ar: outNone, routing: outNone}}
	p.out.profile = func() outcome {
		j, ok, err := st.Get(ctx, store.EntityPackageGroup, src.code, store.StepCreate)
		if err != nil {
			return p.fail(err)
		}
		if ok && j.Status == store.Done {
			if j.FileHash != hash {
				p.issue(transform.SeverityWarning, "", "", "export changed since the package group was posted ("+j.DstID+"); package groups are never updated")
			}
			return outSkipped
		}
		if missing := run.missingCodes(src.pkg.Members, st, opt.Package.Resolver); len(missing) > 0 {
			j, err := st.Enqueue(ctx, store.EntityPackageGroup, src.code, store.StepCreate, src.file, hash)
			if err == nil && (j.Status == store.Pending || j.Status == store.Waiting) {
				_, err = st.Wait(ctx, j, missing)
			}
			if err != nil {
				return p.fail(err)
			}
			p.issue(transform.SeverityPending, "packageList", "", "waits for "+strings.Join(missing, ", "))
			return outWaiting
		}
		gopt := groupOptions(opt.Package, run, st)
		var readErr error
		read := func(code string) (string, bool) {
			desc, found, err := exists(code)
			if err != nil && readErr == nil {
				readErr = err
			}
			return desc, found || err != nil // a failed read is not an absent package
		}
		gopt.MemberExists = func(code string) bool { _, found := read(code); return found }
		gopt.MemberDescription = func(code string) string { desc, _ := read(code); return desc }
		body, ps := transform.PackageGroup(src.pkg, gopt)
		for _, pr := range ps {
			p.issue(pr.Severity, pr.Field, pr.Code, pr.Problem)
		}
		if readErr != nil {
			p.issue(transform.SeverityError, "packageList", "", "member check: "+store.Scrub(readErr.Error())+"; tried again on the next run")
			return outUnfinished
		}
		if body == nil {
			return outInvalid
		}
		raw, err := json.Marshal(body)
		if err != nil {
			return p.fail(err)
		}
		if j, err = st.Enqueue(ctx, store.EntityPackageGroup, src.code, store.StepCreate, src.file, hash); err == nil && j.Status == store.Waiting {
			j, err = st.Release(ctx, j)
		}
		if err != nil {
			return p.fail(err)
		}
		if j.Status == store.Done {
			return outSkipped
		}
		g := body.PackageGroups.PackageGroup[0]
		var want []string
		for _, m := range g.MembersList {
			want = append(want, m.Code)
		}
		return p.create(ctx, j, g.Code, raw, want)
	}()
	opt.Log("package group %s: %s", src.code, outcomeName(p.out.profile))
	return p.out
}

// create runs read-then-create (getPackageGroups) as packages do: a group found on the first
// read is the hotel's (matched) unless an earlier run left the job inflight; a create without
// an answer is only searched for afterwards, never sent twice. A created group is read back:
// a member OPERA did not keep fails the job.
func (p *groupPoster) create(ctx context.Context, j store.Job, target string, body []byte, want []string) outcome {
	if !p.opt.take(ctx, p.src.file) {
		return outNotSent
	}
	st := p.opt.Store
	ours := j.Status == store.Inflight
	unsure := false
	var err error
	for try := 0; ; try++ {
		if j, err = st.Begin(ctx, j); err != nil {
			return p.fail(err)
		}
		members, found, err := p.opt.Cloud.GetPackageGroup(ctx, target)
		if err != nil {
			return p.settle(ctx, j, outUnfinished, "duplicate check: "+err.Error()+"; verified on the next run")
		}
		if found {
			if !ours && try == 0 {
				if _, err := st.Done(ctx, j, target); err != nil {
					return p.fail(err)
				}
				p.issue(transform.SeverityWarning, "packageCode", p.src.code, "package group "+target+" exists in OPERA Cloud: matched, nothing sent")
				return outMatched
			}
			return p.checked(ctx, j, target, want, members)
		}
		if !unsure {
			err = p.opt.Cloud.CreatePackageGroup(ctx, target, body)
			switch {
			case err == nil:
				members, found, rerr := p.opt.Cloud.GetPackageGroup(ctx, target)
				if rerr != nil {
					return p.settle(ctx, j, outUnfinished, "read-back: "+rerr.Error()+"; verified on the next run")
				}
				if !found {
					return p.settle(ctx, j, outFailed, "postPackageGroup accepted but the group "+target+" is not found on read-back")
				}
				return p.checked(ctx, j, target, want, members)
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

// checked finishes a group of ours: every member sent must be in the cloud group.
func (p *groupPoster) checked(ctx context.Context, j store.Job, target string, want, members []string) outcome {
	have := map[string]bool{}
	for _, m := range members {
		have[strings.ToUpper(m)] = true
	}
	var lost []string
	for _, w := range want {
		if !have[strings.ToUpper(w)] {
			lost = append(lost, w)
		}
	}
	if len(lost) > 0 {
		sort.Strings(lost)
		return p.settle(ctx, j, outFailed, "package group "+target+" read back without member(s) "+strings.Join(lost, ", "))
	}
	if _, err := p.opt.Store.Done(ctx, j, target); err != nil {
		return p.fail(err)
	}
	return outCreated
}

func (p *groupPoster) settle(ctx context.Context, j store.Job, o outcome, cause string) outcome {
	cause = store.Scrub(cause)
	p.issue(transform.SeverityError, "", "", cause)
	var err error
	if o == outFailed {
		_, err = p.opt.Store.Fail(ctx, j, cause)
	} else {
		_, err = p.opt.Store.Unknown(ctx, j, cause)
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		p.issue(transform.SeverityError, "", "", err.Error())
	}
	return o
}
