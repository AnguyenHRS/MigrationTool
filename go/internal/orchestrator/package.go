package orchestrator

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Packages (phase 15, decisions.md 2026-10-25): created after the profiles and before the
// rates, which reference them. Of several files with one package code the highest OXI label
// is posted; a package code already in the cloud is matched and nothing is sent; a rate
// whose package is in the run but not created yet waits for it.

const mapPackageProduct = "PackageProductMapping"

// packageSource is one V5 package code to create, with the older versions it supersedes.
type packageSource struct {
	code       string // V5 package code (job store SrcID)
	file       string
	pkg        *oxi.Package
	superseded []string // files of older versions of the same package code
}

// PackageCounts are the package outcomes of a live post. Fields are in sorted key order.
type PackageCounts struct {
	Created    int `json:"created"`
	Failed     int `json:"failed"`
	Invalid    int `json:"invalid"`
	Matched    int `json:"matched"` // the package code exists in the cloud: nothing sent
	Past       int `json:"past"`    // no valid detail: not migrated (name kept from the old date rule)
	Skipped    int `json:"skipped"` // done in an earlier run
	Superseded int `json:"superseded"`
	Unfinished int `json:"unfinished"`
	Updated    int `json:"updated,omitempty"` // in the cloud already, updated from a newer export (phase 19)
}

func (c *PackageCounts) add(o outcome) {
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
	case outNone:
		c.Past++
	}
}

// PackagePlanCounts are the package counts of a dry run. Fields are in sorted key order.
type PackagePlanCounts struct {
	Invalid    int `json:"invalid"`
	Planned    int `json:"planned"`
	Skipped    int `json:"skipped"`
	Superseded int `json:"superseded"`
	Updates    int `json:"updates,omitempty"` // in the cloud, export changed, putPackage planned (phase 19e)
}

// packageRun is what the rates need to know about the run's packages: which V5 codes the run
// creates, and the cloud code of the ones that exist (done in the store, or planned or created
// in this run).
type packageRun struct {
	inRun   map[string]bool
	created map[string]string // V5 code -> cloud code
	// planned is the description a dry run's create body gives each package it plans (cloud
	// code -> description): what OPERA will hold once the post creates it (phase 39f).
	planned map[string]string
	// groups are the package groups of the run (V5 code -> cloud code) and groupsReady the ones
	// a rate may use now (planned in a dry run; in the job store when done): a rate that names
	// a group of the run waits until it is there (phase 40f).
	groups      map[string]string
	groupsReady map[string]string
}

// addGroups notes the package groups of the run for the rates (phase 40f).
func (r *packageRun) addGroups(groups []packageSource, res transform.Resolver) {
	if r == nil {
		return
	}
	if r.groups == nil {
		r.groups, r.groupsReady = map[string]string{}, map[string]string{}
	}
	for _, g := range groups {
		if c, err := transform.PackageGroupTargetCode(res, g.code); err == nil {
			r.groups[g.code] = c
		}
	}
}

// groupLookup gives a rate the cloud code of a V5 package group it may use: ready in this run
// (planned, or every group of the files in a validate) or done in the job store; "" otherwise.
func (r *packageRun) groupLookup(st *store.Store) func(string) string {
	return func(v5 string) string {
		if r != nil {
			if c, ok := r.groupsReady[v5]; ok {
				return c
			}
		}
		if st != nil {
			if id, ok, err := st.DstID(context.Background(), store.EntityPackageGroup, v5); err == nil && ok {
				return id
			}
		}
		return ""
	}
}

func newPackageRun(pkgs []packageSource) *packageRun {
	r := &packageRun{inRun: map[string]bool{}, created: map[string]string{}, planned: map[string]string{}}
	for _, p := range pkgs {
		r.inRun[p.code] = true
	}
	return r
}

// lookup gives the transform the cloud code of a package the tool made; "" lets the
// transformer apply hard rule 4 (a package already in the cloud).
func (r *packageRun) lookup(st *store.Store) func(string) string {
	return func(v5 string) string {
		if r != nil {
			if c, ok := r.created[v5]; ok {
				return c
			}
		}
		if st != nil {
			if id, ok, err := st.DstID(context.Background(), store.EntityPackage, v5); err == nil && ok {
				return id
			}
		}
		return ""
	}
}

// missing lists the rate's packages ("package:<V5 code>") that the run creates but that are
// not in the cloud yet (neither done by the tool nor in the catalogue): the rate waits for
// them. A package not in the run is left to the transform (in the cloud or an error).
func (r *packageRun) missing(x *oxi.RateHeader, st *store.Store, res transform.Resolver) []string {
	if r == nil {
		return nil
	}
	codes := append([]string{}, x.Packages...)
	for _, d := range x.Details {
		codes = append(codes, d.Packages...)
	}
	return r.missingCodes(codes, st, res)
}

// missingCodes lists the V5 package codes ("package:<V5 code>") that the run creates but that
// are not in the cloud yet: a rate or a package group (phase 39) holding them waits.
func (r *packageRun) missingCodes(codes []string, st *store.Store, res transform.Resolver) []string {
	if r == nil {
		return nil
	}
	have := r.lookup(st)
	ready := r.groupLookup(st)
	seen := map[string]bool{}
	var out []string
	check := func(codes []string) {
		for _, v := range codes {
			v = strings.TrimSpace(v)
			if _, group := r.groups[v]; group && !seen[v] && !r.inRun[v] && ready(v) == "" {
				// A package group of the run not in the cloud yet (phase 40f).
				seen[v] = true
				out = append(out, "packageGroup:"+v)
				continue
			}
			if v == "" || seen[v] || !r.inRun[v] || have(v) != "" {
				continue
			}
			if _, err := res.Code(mapPackageProduct, v); err == nil {
				continue // the hotel has it already
			}
			seen[v] = true
			out = append(out, "package:"+v)
		}
	}
	check(codes)
	sort.Strings(out)
	return out
}

// collectPackages picks the package files out of files (already sorted) and keeps the newest
// version of each package code; the others are reported as superseded (warning).
func collectPackages(ctx context.Context, files []string) ([]packageSource, []Issue) {
	var found []oxi.PackageFile
	var issues []Issue
	for _, f := range files {
		if !oxi.IsPackageFile(f) {
			continue
		}
		parsed, err := oxi.ParseFileCtx(ctx, f)
		if err != nil || parsed.Kind != oxi.KindPackage {
			continue // reported with the other files' parse errors
		}
		if transform.PackageCode(parsed.Package) == "" {
			issues = append(issues, Issue{Entity: store.EntityPackage, File: f, Field: "packageCode", Problem: "package has no code", Severity: transform.SeverityError})
			continue
		}
		found = append(found, oxi.PackageFile{Path: f, Package: parsed.Package})
	}
	srcs, superseded := latestPackageSources(found)
	return srcs, append(issues, superseded...)
}

func latestPackageSources(files []oxi.PackageFile) ([]packageSource, []Issue) {
	latest, older := oxi.LatestPackages(files)
	idx := map[string]int{}
	var out []packageSource
	for _, f := range latest {
		idx[f.Package.Code] = len(out)
		out = append(out, packageSource{code: transform.PackageCode(f.Package), file: f.Path, pkg: f.Package})
	}
	var issues []Issue
	for _, f := range older {
		n := &out[idx[f.Package.Code]]
		n.superseded = append(n.superseded, f.Path)
		issues = append(issues, Issue{
			Entity: store.EntityPackage, File: f.Path, SrcID: n.code, Severity: transform.SeverityWarning,
			Problem: "older version of the package (OXI label " + strconv.FormatInt(f.Package.Label, 10) + ") than " + n.file +
				" (" + strconv.FormatInt(n.pkg.Label, 10) + "); not posted, the newest version is",
		})
	}
	return out, issues
}

// CheckPackages is the package part of `validate`: superseded versions and every transform
// problem. It returns the lookup that lets the rates of the same files use these packages.
func CheckPackages(files []oxi.PackageFile, opt transform.PackageOptions) ([]Issue, func(string) string) {
	all, out := latestPackageSources(files)
	srcs, groups := splitGroups(all)
	run := newPackageRun(srcs)
	for _, s := range srcs {
		_, ps := transform.Package(s.pkg, opt)
		for _, p := range ps {
			out = append(out, Issue{Code: p.Code, Entity: store.EntityPackage, Field: p.Field, File: s.file, Problem: p.Problem, Severity: p.Severity, SrcID: s.code})
		}
		// The rates see every package of the files, valid or not: its own problems are reported
		// here, so a rate is not reported again for it.
		if c, err := transform.PackageTargetCode(opt.Resolver, s.code); err == nil {
			run.created[s.code] = c
		}
	}
	// Package groups (phase 39): their members made from the same files count as created.
	out = append(out, checkPackageGroups(groups, opt, run)...)
	return out, run.lookup(nil)
}

// PackageGroupCodes gives the rates of a validate the cloud code of each package group of
// these files (phase 40f): created before the rates, as their packages are; and of each group
// an earlier post created (the job store, read only; st may be nil).
func PackageGroupCodes(files []oxi.PackageFile, res transform.Resolver, st *store.Store) func(string) string {
	all, _ := latestPackageSources(files)
	_, groups := splitGroups(all)
	run := newPackageRun(nil)
	run.addGroups(groups, res)
	for v5, c := range run.groups {
		run.groupsReady[v5] = c
	}
	return run.groupLookup(st)
}

// planPackages plans getPackage (the duplicate check) and postPackage of each package. It
// returns what the rates need: the packages the run creates.
func planPackages(ctx context.Context, p *Plan, pkgs []packageSource, opt Options) (*packageRun, error) {
	run := newPackageRun(pkgs)
	if len(pkgs) == 0 {
		return run, nil
	}
	p.Packages = &PackagePlanCounts{}
	for _, s := range pkgs {
		p.Packages.Superseded += len(s.superseded)
		if id, ok, err := dstID(ctx, opt.Store, store.EntityPackage, s.code); err != nil {
			return nil, err
		} else if ok {
			p.Packages.Skipped++
			run.created[s.code] = id
			updating := false
			if opt.UpdateChanged || opt.ResendPackages {
				reqs, ps := planPackageUpdate(ctx, s, opt.Package, opt.Store, opt.UpdateChanged, opt.ResendPackages)
				p.addProblems(store.EntityPackage, s.code, s.file, ps)
				if len(reqs) > 0 {
					p.Packages.Updates++
					p.Requests = append(p.Requests, reqs...)
					updating = true
				}
			}
			p.addSkipped(ctx, opt.Store, store.EntityPackage, s.code, s.file, skipNote(updating, false))
			continue
		}
		body, ps := transform.Package(s.pkg, opt.Package)
		p.addProblems(store.EntityPackage, s.code, s.file, ps)
		if body == nil || transform.HasErrors(ps) {
			p.Packages.Invalid++
			continue
		}
		p.Packages.Planned++
		target := body.PackageCode.Code
		run.created[s.code] = target
		run.planned[target] = body.PackageCode.Header.PrimaryDetails.Description
		path := "/rtp/v1/hotels/" + opt.Package.HotelID + "/packages/" + target
		req := func(op, method string, body any) Request {
			return Request{Entity: store.EntityPackage, SrcID: s.code, File: s.file, Operation: op, Method: method, Path: path, Body: body}
		}
		p.Requests = append(p.Requests, req("getPackage", "GET", nil), req("postPackage", "POST", body))
	}
	return run, nil
}

// dstID is the cloud ID of a done job; false without a store.
func dstID(ctx context.Context, st *store.Store, entity, v5 string) (string, bool, error) {
	if st == nil {
		return "", false, nil
	}
	return st.DstID(ctx, entity, v5)
}

// postPackages posts the packages one after the other (a run has few) and returns what the
// rates need: the packages the run creates, with the cloud codes of those now in the cloud.
func postPackages(ctx context.Context, pkgs []packageSource, hashes *fileHashes, opt PostOptions) (PackageCounts, []jobResult, *packageRun) {
	var counts PackageCounts
	run := newPackageRun(pkgs)
	results := make([]jobResult, len(pkgs))
	for i, s := range pkgs {
		ControlFrom(ctx).wait(ctx) // a paused post holds the next package back
		if ctx.Err() != nil {
			break
		}
		if opt.closed(s.file) {
			results[i] = notSentResult()
		} else {
			results[i] = postPackage(ctx, s, hashes.of(s.file), opt)
		}
		opt.event("package", s.code, s.file, results[i], s.superseded...)
		counts.add(results[i].profile)
		counts.Superseded += len(s.superseded)
	}
	return counts, results, run
}

// packagePoster carries one package job's context.
type packagePoster struct {
	opt PostOptions
	src packageSource
	out jobResult
}

func (p *packagePoster) issue(severity, field, code, problem string) {
	p.out.problems = append(p.out.problems, Issue{Code: code, Entity: store.EntityPackage, Field: field, File: p.src.file,
		Problem: problem, Severity: severity, SrcID: p.src.code})
}

func (p *packagePoster) fail(err error) outcome {
	p.issue(transform.SeverityError, "", "", err.Error())
	return outFailed
}

// postPackage: getPackage first, so a re-run or a lost answer never makes a second package
// (no blind create retry); a package the cloud has already is matched and nothing is sent.
func postPackage(ctx context.Context, src packageSource, hash string, opt PostOptions) jobResult {
	ctx = store.WithJob(ctx, store.EntityPackage, src.code, store.StepCreate)
	st := opt.Store
	p := &packagePoster{opt: opt, src: src, out: jobResult{ar: outNone, routing: outNone}}
	p.out.profile = func() outcome {
		j, ok, err := st.Get(ctx, store.EntityPackage, src.code, store.StepCreate)
		if err != nil {
			return p.fail(err)
		}
		if ok && j.Status == store.Done {
			// Phase 19e: a changed export updates the package (putPackage).
			c := change{entity: store.EntityPackage, srcID: src.code, file: src.file, fileHash: hash, label: "package", created: j, issue: p.issue}
			// Phase 38b: post --resend-packages checks an unchanged package the tool created.
			c.force = opt.ResendPackages && j.FileHash == hash && packageOurs(ctx, st, src.code)
			if (j.FileHash != hash && opt.UpdateChanged) || c.force {
				if c.raw = p.packageVersion(); c.raw == nil {
					_, _ = p.putBody(true) // reports the problems
					p.issue(transform.SeverityWarning, "", "", "package "+j.DstID+": the export is invalid, not updated")
					return outInvalid
				}
				c.update, c.verify = p.packageUpdater(), p.packageVerify()
			}
			return updateChanged(ctx, opt, c)
		}
		body, ps := transform.Package(src.pkg, opt.Package)
		for _, pr := range ps {
			p.issue(pr.Severity, pr.Field, pr.Code, pr.Problem)
		}
		if transform.HasErrors(ps) {
			return outInvalid
		}
		if body == nil {
			return outNone // no valid detail at all (warning above)
		}
		raw, err := json.Marshal(body)
		if err != nil {
			return p.fail(err)
		}
		if j, err = st.Enqueue(ctx, store.EntityPackage, src.code, store.StepCreate, src.file, hash); err != nil {
			return p.fail(err)
		}
		if j.Status == store.Done {
			return outSkipped
		}
		return p.create(ctx, j, body.PackageCode.Code, raw, versionSeed(src.file, p.packageVersion()))
	}()
	opt.Log("package %s: %s", src.code, outcomeName(p.out.profile))
	return p.out
}

// create runs read-then-create (getPackage) until the outcome is known or the verify budget is
// spent. A package found on the first read is the hotel's (matched) unless the job was left
// inflight by an earlier run, whose create answer was lost: then it is ours.
// seed is the version recorded with the code when the package is ours.
func (p *packagePoster) create(ctx context.Context, j store.Job, target string, body []byte, seed *store.VersionSeed) outcome {
	if !p.opt.take(ctx, p.src.file) {
		return outNotSent // post --limit used up, or stopped: the next run sends it
	}
	st := p.opt.Store
	ours := j.Status == store.Inflight
	var err error
	// unsure: a create of this run got no answer (timeout, 5xx). OPERA may store it late, so
	// the remaining tries only search; a second create could leave an orphan (phase 32k, H1).
	unsure := false
	for try := 0; ; try++ {
		if j, err = st.Begin(ctx, j); err != nil {
			return p.fail(err)
		}
		found, err := p.opt.Cloud.GetPackage(ctx, target)
		if err != nil {
			return p.settle(ctx, j, outUnfinished, "duplicate check: "+err.Error()+"; verified on the next run")
		}
		if found {
			var mine *store.VersionSeed
			if ours || try > 0 {
				mine = seed
			}
			if _, err := st.DoneSeed(ctx, j, target, mine); err != nil {
				return p.fail(err)
			}
			if ours || try > 0 {
				return outCreated
			}
			p.issue(transform.SeverityWarning, "packageCode", p.src.code, "package "+target+" exists in OPERA Cloud: matched, nothing sent")
			return outMatched
		}
		if !unsure {
			err = p.opt.Cloud.CreatePackage(ctx, target, body)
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

// settle records a failure (failed) or an unknown outcome (unfinished, verified next run).
func (p *packagePoster) settle(ctx context.Context, j store.Job, o outcome, cause string) outcome {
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

// packageLookup gives a reservation the cloud code of a package the tool made: packages are
// posted before the reservations, so a package of this run is in the job store by then (one
// that failed leaves the reservation with an unknown package, an error).
func packageLookup(st *store.Store) func(string) string {
	var none *packageRun
	return none.lookup(st)
}
