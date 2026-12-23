package orchestrator

import (
	"context"
	"encoding/json"
	"slices"
	"sort"
	"strconv"
	"strings"

	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Options configure a plan. Profile and Reservation hold the transformer options; the
// orchestrator fills Reservation.ProfileID itself.
type Options struct {
	Profile     transform.ProfileOptions
	Reservation transform.ReservationOptions
	Block       transform.BlockOptions       // ProfileID is filled by the orchestrator
	Package     transform.PackageOptions     // ForecastGroups only in online runs
	Rate        transform.RateOptions        // BaseRate and Package are filled by the orchestrator
	Restriction transform.RestrictionOptions // BlockID is filled by the orchestrator
	Workers     int
	// Store gives cloud IDs and finished jobs. Nil: nothing migrated yet. A dry run passes
	// a read-only store, so planning never changes it.
	Store *store.Store
	// UpdateChanged (setting updateChangedRecords): off, files whose records are in the cloud
	// already and changed are set aside (UPDATE), as the live post does (phase 19).
	UpdateChanged bool
	// ResendUnchanged (setting resendUnchangedRecords, phase 47): a done record whose export is
	// unchanged, or whose version is in OPERA Cloud already, is planned again, as the live post
	// sends it. resent counts them (set by BuildPlan).
	ResendUnchanged bool
	resent          *resends
	// CreateEmbedded (setting createProfileFromReservationXML, phase 40b): a profile inside a
	// reservation or block file is planned from that copy. Off: it is not, and its
	// reservation waits, as the live post does.
	CreateEmbedded bool
}

// again is the re-send part of a dry run's update planning (phase 47).
type again struct {
	on bool     // setting resendUnchangedRecords
	n  *resends // counts the records planned again
}

func (o Options) again() again { return again{on: o.ResendUnchanged, n: o.resent} }

// skip reports whether a record in the cloud is not planned: an unchanged export, or a version
// already sent, without the setting. A changed export is always planned.
func (a again) skip(unchanged, sent bool) bool { return (unchanged || sent) && !a.on }

// note counts a re-send and gives its warning; "" when the record is a plain update.
func (a again) note(unchanged, sent bool, what string) string {
	if !unchanged && !sent {
		return ""
	}
	a.n.add()
	return "resendUnchangedRecords is on: " + what + " is sent again (its export is unchanged, or this version was sent)"
}

// Request is one planned OHIP call.
type Request struct {
	Seq       int
	Entity    string
	SrcID     string
	File      string
	Operation string
	Method    string
	Path      string
	Body      any
}

// Issue is a problem of one file or record. Fields are in sorted key order (CLI output).
type Issue struct {
	Code     string `json:"code,omitempty"`
	Entity   string `json:"entity"`
	Field    string `json:"field,omitempty"`
	File     string `json:"file"`
	Problem  string `json:"problem"`
	Severity string `json:"severity"`
	SrcID    string `json:"srcId,omitempty"`
}

// WaitingItem is a reservation held back because profiles it needs have no cloud ID and are
// not created in this run, or (a joining share leg, phase 21b) because its main leg is not in
// OPERA Cloud yet: Missing then holds "reservation:<V5 ID of the main leg>".
type WaitingItem struct {
	File    string   `json:"file"`
	Missing []string `json:"missing"`
	SrcID   string   `json:"srcId"`
}

// SkippedItem is a record the plan does not send, with the reason (phase 20t): the counts
// alone did not say which record was skipped, so Review could not show it.
type SkippedItem struct {
	DstID  string `json:"dstId,omitempty"` // its OPERA Cloud ID, when it is there
	Entity string `json:"entity"`
	File   string `json:"file"`
	Reason string `json:"reason"`
	SrcID  string `json:"srcId"`
}

// Counts per entity. Fields are in sorted key order.
type Counts struct {
	FromReservations int `json:"fromReservations,omitempty"` // profiles only: created from an embedded copy
	Invalid          int `json:"invalid"`                    // not planned: error problems
	Ignored          int `json:"ignored,omitempty"`          // blocks: status Cancel, Lost or Refused, not migrated (Ignore, phase 28b)
	Past             int `json:"past,omitempty"`             // reservations: depart by the business date (Ignore)
	Planned          int `json:"planned"`
	Retries          int `json:"retries,omitempty"`    // of skipped: failed or unfinished later steps sent again (phase 35c)
	Skipped          int `json:"skipped"`              // already done in the job store
	Superseded       int `json:"superseded,omitempty"` // reservations: older messages, not posted (phase 18e)
	Updates          int `json:"updates,omitempty"`    // in the cloud, export changed, putProfile / putReservation / putBlock planned (phase 19b, 19c, 19e)
	Waiting          int `json:"waiting"`
}

// Plan is the ordered list of calls of a run: profiles, then packages, then rates, then
// blocks, then restrictions, then reservations.
type Plan struct {
	Requests     []Request
	Problems     []Issue
	Waiting      []WaitingItem
	Skipped      []SkippedItem // records not sent, with the reason
	Profiles     Counts
	Blocks       *Counts            // nil when the run has no block files
	Packages     *PackagePlanCounts // nil when the run has no package files
	Rates        *RatePlanCounts    // nil when the run has no rate files
	Restrictions *RestrictionCounts // nil when the run has no restriction files
	Reservations Counts
	Stays        *Counts // nil when the run has no stay files
	Changed      int     // files set aside into UPDATE (Update changed records = No)
	// Operations: what the optional operations of the live post would touch (phase 20x).
	Operations Operations
	// BusinessDate is the cloud date the plan was made for (phase 62d); "" offline.
	BusinessDate string
}

// profileSource is one profile to create: from the profile export, or the full copy
// embedded in a reservation when the export lacks it (decisions.md, 2026-10-09).
type profileSource struct {
	v5       string
	file     string
	profile  *oxi.Profile
	embedded bool
	// superseded: files of older messages of the same V5 profile, newest first (phase 59a);
	// never posted, they go to Ignore. Never set on an embedded copy.
	superseded []string
}

type reservationSource struct {
	file       string
	res        *oxi.Reservation
	superseded []string // files of older messages of the same reservation (phase 18e)
	// embeddedIn: a sharer built from an in-house share message, the V5 ID of the main leg
	// whose message it came from (phase 18f); "" for a reservation of its own.
	embeddedIn string
	// pmsidFixed: an embedded sharer whose PMSID was the main leg's and is sent as its own
	// (setting sharerOwnPMSID, phase 35e); counted for the run's one warning when kept.
	pmsidFixed bool
	// sharers: on the main leg of an in-house share message, the V5 IDs of the sharers built
	// from it; its mfshareCode is a share number, not a partner (phase 19c share check).
	sharers []string
	// coSharers: on an embedded sharer, the other sharers of the same message. OPERA shows a
	// leg every member of its share, so the update's share check counts them as V5 partners
	// (phase 58a; PDXSIN-PRD 2026-11-30: a share of 3 was broken on every update).
	coSharers []string
}

// result of one transform, written by exactly one worker into its own slot.
type result struct {
	req      *Request
	after    []Request // calls that follow req for the same record (reservation routing)
	problems []transform.Problem
	skipped  bool
	past     bool // reservations: the stay is over, not planned (Ignore)
	ignored  bool // blocks: status Cancel, Lost or Refused, not migrated (Ignore, phase 28b)
	update   bool // in the cloud, export changed: an update is planned (phase 19b, 19c)
	// link: what the update (or the version already in OPERA Cloud) means for the block link
	// (phase 59c).
	link linkNote
	// changedInvalid: in the cloud, export changed, the new version has errors: counted as
	// invalid, as the live post does (phase 21a); the record itself stays available.
	changedInvalid bool
	// wait: a reservation in the cloud whose update waits for these profiles, not in OPERA Cloud
	// nor in this run (phase 59e): nothing is planned for it, as the post sends nothing.
	wait []string
	// notCreated: a reservation cancelled in V5 that arrives before the business date; skipped
	// because it is never created, not because it is in the cloud.
	notCreated bool
	// reinstate: the putReinstateReservation of a reservation the cancel step cancelled whose
	// newest export is active again (phase 59f); sent before its update, even one that waits.
	reinstate *Request
	err       error
}

// BuildPlan parses files (sorted), then transforms profiles and, once all of them are done,
// reservations, each phase through a pool of opt.Workers. Request numbers are assigned after
// both phases in file order, so the plan is the same for any worker count.
func BuildPlan(ctx context.Context, files []string, opt Options) (*Plan, error) {
	files = append([]string(nil), files...)
	sort.Strings(files)
	p := &Plan{BusinessDate: opt.Reservation.BusinessDate}
	opt.resent = &resends{}
	defer func() {
		if w := resendWarning(opt.resent.count(), "planned to be sent"); w != "" {
			p.Problems = append(p.Problems, Issue{Entity: "run", Severity: transform.SeverityWarning, Problem: w})
		}
		if w := matchWarning(opt.UpdateChanged, p); w != "" {
			p.Problems = append(p.Problems, Issue{Entity: "run", Severity: transform.SeverityWarning, Problem: w})
		}
	}()
	var changed map[string]string
	if !opt.UpdateChanged {
		var older []Issue // older messages of a profile or block set aside: Ignore (phase 59a)
		changed, older = ChangedFilesStamped(ctx, opt.Store, files, opt.Reservation, opt.Profile.V5IDKeywordType != "")
		files = notIn(notIn(files, changed), issueFiles(older))
		p.Changed = len(changed)
		p.Problems = append(p.Problems, changedIssues(changed)...)
		p.Problems = append(p.Problems, older...)
		for _, i := range changedIssues(changed) {
			p.Skipped = append(p.Skipped, SkippedItem{Entity: "file", File: i.File,
				Reason: changed[i.File] + " is in OPERA Cloud and its export changed: set aside to UPDATE (Update changed records is off)"})
		}
	}

	profiles, reservations, blocks, stays, rates, problems := collectSourcesSkipping(ctx, files, opt.Reservation, blockSkip(opt.Block))
	pkgs, pkgIssues := collectPackages(ctx, files)
	// Phase 59b: an export older than the version in OPERA Cloud leaves the run, for Ignore, as
	// in the post.
	older, err := dropOlder(ctx, opt.Store, &profiles, &reservations, &blocks, &stays, &rates, &pkgs)
	if err != nil {
		return nil, err
	}
	opt.Reservation.SkippedBlocks = skippedBlocks(ctx, blocks, opt.Block, opt.Store)
	p.Problems = append(p.Problems, problems...)
	p.Problems = append(p.Problems, older.issues...)
	for _, i := range older.issues {
		it := SkippedItem{Entity: i.Entity, SrcID: i.SrcID, File: i.File, Reason: i.Problem}
		it.DstID, _, _ = opt.Store.DstID(ctx, i.Entity, i.SrcID)
		p.Skipped = append(p.Skipped, it)
	}
	defer older.countPlan(p, profiles, blocks)
	for _, r := range reservations {
		p.Reservations.Superseded += len(r.superseded)
	}
	// Cancelled reservations as the live post takes them: one file per cancellation, created
	// only when the run has no other file for it; the rest are cancelled after the creates.
	var cancelOnly, cancels []reservationSource
	// What V5 still holds: a sharer it holds is not cancelled with its main guest (phase 58b).
	var sc sharerScope
	if hasCancelled(reservations) {
		// An older export left out (59b) is still held: V5 has it, in a newer version.
		sc = newSharerScope(reservations, asideSources(ctx, changed, opt.Reservation), older.reservations)
	}
	p.Operations.countCancels(ctx, reservations, sc, opt) // counted with the switch off too
	if opt.Reservation.CancellationSync {
		create, cancel, issues, ignored := splitCancelled(reservations, opt.Reservation)
		cancels = cancel
		p.Problems = append(p.Problems, issues...)
		for f, o := range ignored {
			switch o {
			case outInvalid:
				p.Reservations.Invalid++
			case outIgnored: // a cancellation V5 reinstated after (phase 59f), as the post counts it
				p.Reservations.Superseded++
				for _, i := range issues {
					if i.File == f {
						p.Skipped = append(p.Skipped, SkippedItem{Entity: store.EntityReservation, SrcID: i.SrcID, File: f, Reason: i.Problem})
					}
				}
			}
		}
		creating := map[string]bool{}
		for _, r := range create {
			creating[r.file] = true
		}
		for _, r := range cancel {
			if !creating[r.file] {
				cancelOnly = append(cancelOnly, r)
			}
		}
		reservations = create
	}

	// Phase 1: profiles. All of them finish before any reservation is looked at.
	pres := make([]result, len(profiles))
	runPool(ctx, opt.Workers, len(profiles), func(ctx context.Context, i int) {
		pres[i] = planProfile(ctx, profiles[i], opt)
	})
	available := map[string]bool{} // created in this run or already done
	for i, r := range pres {
		src := profiles[i]
		if r.err != nil {
			return nil, r.err
		}
		p.addProblems(store.EntityProfile, src.v5, src.file, r.problems)
		switch {
		case r.skipped:
			if r.changedInvalid {
				p.Profiles.Invalid++
			} else {
				p.Profiles.Skipped++
			}
			available[src.v5] = true
			p.Operations.countARAccount(ctx, src, opt.Store)
			if len(r.after) > 0 {
				p.Profiles.Updates++
				p.Requests = append(p.Requests, r.after...)
			}
			if retry := p.addSkipped(ctx, opt.Store, store.EntityProfile, src.v5, src.file, skipNote(len(r.after) > 0, false)); len(retry) > 0 {
				p.Profiles.Retries++
				p.Requests = append(p.Requests, planProfileRetries(ctx, src, retry, opt)...)
			}
		case r.notCreated:
			// Inside a reservation or block file, setting createProfileFromReservationXML off:
			// not a record of its file, counted nowhere; its reservation waits (phase 40b).
		case r.req == nil:
			p.Profiles.Invalid++
		default:
			p.Profiles.Planned++
			if src.embedded {
				p.Profiles.FromReservations++
			}
			available[src.v5] = true
			p.Operations.countARAccount(ctx, src, opt.Store)
			p.Requests = append(p.Requests, *r.req)
			p.Requests = append(p.Requests, r.after...)
		}
	}

	// Packages, after the profiles, before the rates that reference them.
	p.Problems = append(p.Problems, pkgIssues...)
	pkgRun, err := planPackages(ctx, p, pkgs, opt)
	if err != nil {
		return nil, err
	}

	// Rates, after the profiles, before the blocks and reservations that use rate codes.
	if err := planRates(ctx, p, rates, pkgRun, opt); err != nil {
		return nil, err
	}

	// Negotiated rates (phase 17g), after the rates they name, before the reservations.
	p.Requests = append(p.Requests, planNegotiated(ctx, profiles, pres, rates, opt)...)

	// Profile relationships (phase 17s), once both profiles exist.
	rels, relIssues := planRelationships(profiles, pres, available, opt)
	p.Requests = append(p.Requests, rels...)
	p.Problems = append(p.Problems, relIssues...)

	// Phase 2: blocks whose profiles all exist.
	availableBlocks := map[string]bool{}
	if len(blocks) > 0 {
		p.Blocks = &Counts{}
		bopt := opt.Block
		bopt.ProfileID = profileID(opt.Store)
		for _, b := range blocks {
			var wait []string
			// A block that is not migrated waits for nothing (its profiles are never created);
			// one already in the cloud goes the usual way (the update), as in the post.
			if _, skip := transform.BlockSkipped(b.block, bopt); skip {
				if done, err := isDone(ctx, opt.Store, store.EntityBlock, b.code); err != nil {
					return nil, err
				} else if !done {
					p.addProblems(store.EntityBlock, b.code, b.file, planBlock(ctx, b, bopt, opt.Store).problems)
					p.Blocks.Ignored++
					continue
				}
			}
			for _, v5 := range blockProfileIDs(b.block) {
				if done, _ := isDone(ctx, opt.Store, store.EntityProfile, v5); !available[v5] && !done {
					wait = append(wait, v5)
				}
			}
			if len(wait) > 0 {
				p.Blocks.Waiting++
				p.Waiting = append(p.Waiting, WaitingItem{File: b.file, Missing: wait, SrcID: b.code})
				continue
			}
			r := planBlock(ctx, b, bopt, opt.Store)
			if r.err != nil {
				return nil, r.err
			}
			updating := false
			if r.skipped && opt.UpdateChanged {
				reqs, ps := planBlockUpdate(ctx, b, bopt, opt.Store, opt.again())
				r.problems = append(r.problems, ps...)
				if len(reqs) > 0 {
					p.Blocks.Updates++
					p.Requests = append(p.Requests, reqs...)
					updating = true
				}
			}
			p.addProblems(store.EntityBlock, b.code, b.file, r.problems)
			switch {
			case r.ignored:
				p.Blocks.Ignored++
			case r.skipped:
				p.Blocks.Skipped++
				availableBlocks[b.code] = true
				if retry := p.addSkipped(ctx, opt.Store, store.EntityBlock, b.code, b.file, skipNote(updating, false)); len(retry) > 0 {
					p.Blocks.Retries++
				}
			case r.req == nil:
				p.Blocks.Invalid++
			default:
				p.Blocks.Planned++
				availableBlocks[b.code] = true
				p.Requests = append(p.Requests, *r.req)
				p.Requests = append(p.Requests, r.after...)
			}
		}
	}

	// Restrictions, after the rates and blocks they name, before the reservations.
	if err := planRestrictions(ctx, p, collectRestrictions(ctx, files), availableBlocks, opt); err != nil {
		return nil, err
	}

	// Phase 3: reservations whose profiles all exist (in the cloud or in this run). A block in
	// neither is left out of the create; the live post links it once the block is posted.
	ropt := opt.Reservation
	ropt.ProfileID = profileID(opt.Store)
	ropt.BlockID = blockID(opt.Store)
	ropt.Package = pkgRun.lookup(opt.Store) // packages planned in this run resolve to their code
	type pending struct {
		src   reservationSource
		rid   string
		wait  []string
		later []string // blocks left out ("block:<code>")
		// missing: the first missing entries of later are blocks not in the cloud yet; the
		// rest is a block a joining share leg leaves out (shareWithoutBlock, phase 38a test B6).
		missing int
	}
	var todo []pending
	p.Operations.countShares(ctx, reservations, opt)
	// With combine shares on, a joining share leg whose main leg is not in the folder and not
	// in OPERA Cloud yet is not created (phase 21b): it waits, and names its main leg.
	var waitMain map[string]string
	if ropt.ShareRoomless {
		set := pairShares(reservations, ropt, reservationInCloud(ctx, opt.Store))
		waitMain = set.waitMain
		// The share problems the post's share step reports (phase 18d: a share whose legs both
		// carry a rate is combined with a warning), so the dry run says them before the post.
		p.Problems = append(p.Problems, set.issues...)
		// As the post does (post.go): a leg that will not be combined keeps its room and gets no
		// share override, so the dry-run body is the body that is sent (phase 25a).
		ropt.ShareKeepsRoom = func(rid string) bool { return set.keepRoom[rid] }
		// The post sends a share with every leg in the run as one unit, main leg first (phase
		// 38b): the plan lists them in that order too.
		reservations = unitOrder(reservations, set.pairs)
	}
	inCloud := reservationInCloud(ctx, opt.Store)
	for _, r := range reservations {
		rid := strings.TrimSpace(r.res.ReservationID)
		if _, past := transform.ReservationPast(r.res, ropt); past {
			todo = append(todo, pending{src: r, rid: rid}) // never waits: planReservation reports it
			continue
		}
		var wait []string
		if !inCloud(rid) {
			// A reservation in OPERA Cloud waits for its profiles only when the post would update
			// it (planReservationUpdate, phase 59e); an unchanged or cancelled one does not.
			wait = missingProfiles(ctx, r.res, available, opt.Store)
		}
		if main, ok := waitMain[rid]; ok {
			wait = append(wait, waitsFor(main))
		}
		missing := missingBlocks(ctx, r.res, availableBlocks, opt.Reservation.SkippedBlocks, opt.Store)
		todo = append(todo, pending{src: r, rid: rid, wait: wait, missing: len(missing),
			later: withShareBlock(missing, r.res, ropt)})
	}
	rres := make([]result, len(todo))
	runPool(ctx, opt.Workers, len(todo), func(ctx context.Context, i int) {
		if len(todo[i].wait) > 0 {
			return
		}
		o := ropt
		if len(todo[i].later) > 0 {
			o.BlockID = laterBlockID(opt.Store, todo[i].later)
		}
		rres[i] = planReservation(ctx, todo[i].src, todo[i].rid, o, opt.Store)
		if rres[i].skipped && rres[i].err == nil && opt.UpdateChanged {
			reqs, ps, link, wait := planReservationUpdate(ctx, todo[i].src, todo[i].rid, o, opt.Store, opt.again(), todo[i].later, available)
			rres[i].wait = wait
			rres[i].after = append(reqs, rres[i].after...)
			rres[i].problems = append(rres[i].problems, ps...)
			rres[i].update = len(reqs) > 0
			rres[i].link = link
			rres[i].changedInvalid = len(reqs) == 0 && transform.HasErrors(ps)
		}
		if rres[i].skipped && rres[i].err == nil {
			req, ps, err := planReinstate(ctx, todo[i].src, todo[i].rid, o, opt.Store)
			rres[i].reinstate, rres[i].err = req, err
			rres[i].problems = append(rres[i].problems, ps...)
		}
	})
	for i, t := range todo {
		r := rres[i]
		if r.err != nil {
			return nil, r.err
		}
		if len(t.wait) > 0 {
			p.Reservations.Waiting++
			p.Waiting = append(p.Waiting, WaitingItem{File: t.src.file, Missing: t.wait, SrcID: t.rid})
			continue
		}
		p.Operations.countReinstate(ctx, t.src, t.rid, opt)
		if r.reinstate != nil {
			p.Requests = append(p.Requests, *r.reinstate) // before the update, as the post sends it
		}
		if len(r.wait) > 0 {
			// In OPERA Cloud, its update waits for profiles (phase 59e): its block link still
			// follows the export, as the post makes it.
			p.addProblems(store.EntityReservation, t.rid, t.src.file, r.problems)
			p.Reservations.Waiting++
			p.Waiting = append(p.Waiting, WaitingItem{File: t.src.file, Missing: r.wait, SrcID: t.rid})
			continue
		}
		p.addProblems(store.EntityReservation, t.rid, t.src.file, r.problems)
		for _, l := range t.later[:t.missing] { // the share case has its warning from the transform
			if r.link.followed {
				break // an update says what happens to its block link itself (phase 59c)
			}
			code := strings.TrimPrefix(l, "block:")
			p.addProblems(store.EntityReservation, t.rid, t.src.file, []transform.Problem{{Field: blockLinkField, Code: code, Severity: transform.SeverityPending,
				Problem: "block " + code + " is not in the cloud nor in this export: the reservation is posted without it and linked once the block is posted"}})
		}
		switch {
		case r.past:
			p.Reservations.Past++
			p.Skipped = append(p.Skipped, SkippedItem{Entity: store.EntityReservation, SrcID: t.rid, File: t.src.file,
				Reason: "the stay is over (departs by the business date): not posted (Ignore)"})
		case r.skipped:
			if r.changedInvalid {
				p.Reservations.Invalid++
			} else {
				p.Reservations.Skipped++
			}
			if r.update {
				p.Reservations.Updates++
			}
			p.Requests = append(p.Requests, r.after...) // an update or a cancel of a reservation already in the cloud
			if r.notCreated {
				reason := "cancelled in V5, arrival before the business date: not created"
				if len(r.after) > 0 {
					reason += "; its cancellation is sent"
				}
				p.Skipped = append(p.Skipped, SkippedItem{Entity: store.EntityReservation, SrcID: t.rid, File: t.src.file, Reason: reason})
				break
			}
			p.Operations.countReservation(ctx, t.src, t.rid, false, r.link.later, r.link.followed, opt)
			// Without an update, what follows a reservation already in the cloud is its cancel.
			if retry := p.addSkipped(ctx, opt.Store, store.EntityReservation, t.rid, t.src.file, skipNote(r.update, !r.update && len(r.after) > 0)); len(retry) > 0 {
				p.Reservations.Retries++
			}
		case r.req == nil:
			p.Reservations.Invalid++
		default:
			p.Reservations.Planned++
			p.Operations.countReservation(ctx, t.src, t.rid, true, len(t.later) > 0, false, opt)
			p.Requests = append(p.Requests, *r.req)
			p.Requests = append(p.Requests, r.after...)
		}
	}

	// Stays, after the reservations: they need their profiles only.
	if err := planStays(ctx, p, stays, available, opt); err != nil {
		return nil, err
	}

	// Cancels whose reservation is created from another file of the run (or not at all).
	for _, r := range cancelOnly {
		rid := strings.TrimSpace(r.res.ReservationID)
		_, ps, _ := transform.Cancel(r.res, opt.Reservation)
		p.addProblems(store.EntityReservation, rid, r.file, ps)
		if transform.HasErrors(ps) {
			p.Reservations.Invalid++
			continue
		}
		reqs, err := planCancel(ctx, r, rid, opt.Reservation, opt.Store)
		if err != nil {
			return nil, err
		}
		p.Requests = append(p.Requests, reqs...)
	}
	// The embedded sharers cancelled with their main guest (phase 58b), after every cancel.
	sharers, err := sharerCancelPlan(ctx, cancels, sc, opt.Reservation, opt.Store)
	if err != nil {
		return nil, err
	}
	for _, s := range sharers {
		p.Requests = append(p.Requests, s.req)
		p.addProblems(store.EntityReservation, s.rid, s.file, []transform.Problem{{Severity: transform.SeverityWarning, Field: cancelStatusField,
			Problem: "sharer " + s.rid + " of cancelled main guest " + s.main + " is cancelled with it (cloud " + s.cloudID + ")"}})
	}

	for i := range p.Requests {
		p.Requests[i].Seq = i + 1
	}
	return p, nil
}

// collectSources parses files (already sorted) into the profiles to create and the
// reservations. Profiles a reservation embeds but the export lacks are added after the
// export's own profiles; the export copy always wins (decisions.md 2026-10-09). A reservation
// that is past at the business date embeds none (it is not posted).
func collectSources(ctx context.Context, files []string, ropt transform.ReservationOptions) ([]profileSource, []reservationSource, []blockSource, []staySource, []rateSource, []Issue) {
	return collectSourcesSkipping(ctx, files, ropt, nil)
}

// collectSourcesSkipping is collectSources for the post and the dry run: a block that skip
// names (not migrated, phase 28b) keeps its source, so it is reported as Ignore, but its
// profiles are not created from it (profiles are permanent in OPERA Cloud).
func collectSourcesSkipping(ctx context.Context, files []string, ropt transform.ReservationOptions, skip func(*oxi.Block) bool) ([]profileSource, []reservationSource, []blockSource, []staySource, []rateSource, []Issue) {
	var rateFiles []oxi.RateFile
	var profiles []profileSource
	var reservations []reservationSource
	var blocks []blockSource
	var stays []staySource
	var problems []Issue
	stayIDs := map[string]string{} // stay ID -> file
	for _, f := range files {
		parsed, err := oxi.ParseFileCtx(ctx, f)
		if err != nil {
			problems = append(problems, Issue{Entity: "file", File: f, Problem: err.Error(), Severity: transform.SeverityError})
			continue
		}
		switch parsed.Kind {
		case oxi.KindProfile:
			v5 := strings.TrimSpace(parsed.Profile.ResortProfileID)
			if v5 == "" {
				problems = append(problems, Issue{Entity: store.EntityProfile, File: f, Field: "mfResortProfileID", Problem: "profile has no V5 ID", Severity: transform.SeverityError})
				continue
			}
			profiles = append(profiles, profileSource{v5: v5, file: f, profile: parsed.Profile})
		case oxi.KindReservation:
			reservations = append(reservations, reservationSource{file: f, res: parsed.Reservation})
		case oxi.KindBlock:
			blocks = append(blocks, blockSource{code: transform.BlockCode(parsed.Block), file: f, block: parsed.Block})
		case oxi.KindStay:
			id := transform.StayID(parsed.Stay)
			if first, dup := stayIDs[id]; dup {
				problems = append(problems, Issue{Entity: store.EntityStay, File: f, SrcID: id, Problem: "same V5 stay as " + first + "; this file is ignored", Severity: transform.SeverityError})
				continue
			}
			stayIDs[id] = f
			stays = append(stays, staySource{id: id, file: f, stay: parsed.Stay})
		case oxi.KindRate:
			if transform.RateCode(parsed.Rate) == "" {
				problems = append(problems, Issue{Entity: store.EntityRate, File: f, Field: "rateCode", Problem: "rate has no code", Severity: transform.SeverityError})
				continue
			}
			rateFiles = append(rateFiles, oxi.RateFile{Path: f, Rate: parsed.Rate})
		}
	}
	// Several files of one profile or block: the newest message is posted, the others are
	// superseded (phase 59a, decisions.md 2026-12-06). The profiles and blocks embedded below
	// come from the kept files only.
	profiles, older := latestProfiles(profiles)
	problems = append(problems, older...)
	blocks, older = latestBlocks(blocks)
	problems = append(problems, older...)
	known := map[string]int{} // V5 profile ID -> index in profiles
	for i, p := range profiles {
		known[p.v5] = i
	}
	// A block's associated profiles (the types a block holds) are created like the profiles
	// a reservation embeds.
	for _, b := range blocks {
		if skip != nil && skip(b.block) {
			continue
		}
		for i := range b.block.Profiles {
			bp := &b.block.Profiles[i]
			v5 := strings.TrimSpace(bp.ResortProfileID)
			if _, attach := transform.BlockProfileType(bp.ProfileType); !attach {
				continue
			}
			if _, ok := known[v5]; v5 == "" || ok {
				continue
			}
			known[v5] = len(profiles)
			profiles = append(profiles, profileSource{v5: v5, file: b.file, profile: bp, embedded: true})
		}
	}
	reservations, older = prepareReservations(reservations, ropt.SharerOwnPMSID)
	problems = append(problems, older...)
	for _, r := range reservations {
		if _, past := transform.ReservationPast(r.res, ropt); past {
			continue // not posted: its guest is not created from it (profiles are permanent)
		}
		for _, rp := range r.res.ResProfiles {
			if rp.Profile == nil {
				continue
			}
			v5 := strings.TrimSpace(rp.Profile.ResortProfileID)
			if _, ok := known[v5]; v5 == "" || ok {
				continue
			}
			known[v5] = len(profiles)
			profiles = append(profiles, profileSource{v5: v5, file: r.file, profile: rp.Profile, embedded: true})
		}
	}
	rates, superseded := latestRateSources(rateFiles)
	problems = append(problems, superseded...)
	return profiles, reservations, blocks, stays, rates, problems
}

func planBlock(ctx context.Context, src blockSource, opt transform.BlockOptions, st *store.Store) result {
	if done, err := isDone(ctx, st, store.EntityBlock, src.code); err != nil || done {
		return result{skipped: done, err: err}
	}
	body, ps := transform.Block(src.block, opt)
	if _, skip := transform.BlockSkipped(src.block, opt); skip {
		return result{problems: ps, ignored: true}
	}
	if body == nil || transform.HasErrors(ps) {
		return result{problems: ps}
	}
	res := result{problems: ps, req: &Request{
		Entity: store.EntityBlock, SrcID: src.code, File: src.file,
		Operation: "postBlock", Method: "POST", Path: "/blk/v1/hotels/" + opt.HotelID + "/block", Body: body,
	}}
	id := transform.BlockPlaceholder(src.code)
	if len(body.Grid) > 0 {
		res.after = append(res.after, Request{
			Entity: store.EntityBlock, SrcID: src.code, File: src.file,
			Operation: "putBlockAllocation", Method: "PUT", Path: "/blk/v1/hotels/" + opt.HotelID + "/blocks/" + id + "/allocation",
			Body: body.GridRequest(opt.HotelID, id),
		})
	}
	if n := body.Next; n != nil {
		// One request per hop of the status path (phase 28a), each from the status before it.
		from := n.From
		for _, h := range n.Hops() {
			res.after = append(res.after, Request{
				Entity: store.EntityBlock, SrcID: src.code, File: src.file,
				Operation: "putBlockStatus", Method: "PUT", Path: "/blk/v1/hotels/" + opt.HotelID + "/blocks/" + id + "/status",
				Body: transform.BlockStatusChange{To: h.To, ReservationType: h.ReservationType}.StatusRequest(opt.HotelID, id, from),
			})
			from = h.To
		}
	}
	return res
}

// planNegotiated plans one postNegotiatedRates per profile with links: a profile planned in
// this run as {{profile:<v5 id>}}, one done earlier by its cloud ID; invalid profiles are left
// out. A rate plan of this run resolves to its target code.
func planNegotiated(ctx context.Context, profiles []profileSource, pres []result, rates []rateSource, opt Options) []Request {
	inRun := map[string]bool{}
	for _, r := range rates {
		inRun[r.code] = true
	}
	done := ratePlanCode(opt.Store)
	created := func(v5 string) string {
		if c := done(v5); c != "" {
			return c
		}
		if inRun[v5] {
			if c, err := transform.RateTargetCode(opt.Rate.Resolver, v5); err == nil {
				return c
			}
		}
		return ""
	}
	var out []Request
	for i, src := range profiles {
		if pres[i].req == nil && !pres[i].skipped {
			continue
		}
		links, _ := transform.NegotiatedRates(src.profile, opt.Profile, created)
		if len(links) == 0 {
			continue
		}
		id := "{{profile:" + src.v5 + "}}"
		if opt.Store != nil {
			if c, ok, err := opt.Store.DstID(ctx, store.EntityProfile, src.v5); err == nil && ok {
				id = c
			}
		}
		out = append(out, Request{
			Entity: store.EntityProfile, SrcID: src.v5, File: src.file,
			Operation: "postNegotiatedRates", Method: "POST", Path: "/rtp/v1/hotels/" + opt.Profile.HotelID + "/negotiatedRates",
			Body: transform.NewNegotiatedRatesBody(id, links),
		})
	}
	return out
}

// planRelationships plans one postProfileRelationship per relationship of the run's profiles
// (phase 17s), one per pair as the post sends them (pickRelationships). Both profiles must be
// created in this run or already done; a relationship whose other profile is neither waits for
// it (warning) and is posted by a later run. Problems of the relations themselves were reported
// with the profile.
func planRelationships(profiles []profileSource, pres []result, available map[string]bool, opt Options) ([]Request, []Issue) {
	var out []Request
	var issues []Issue
	id := profileID(opt.Store)
	links := pickRelationships(profiles, func(i int) bool { return pres[i].req != nil || pres[i].skipped }, opt.Profile)
	for _, r := range links {
		src, l := r.src, r.link
		if !available[l.TargetV5] {
			issues = append(issues, Issue{
				Entity: store.EntityProfile, SrcID: src.v5, File: src.file, Field: "Relationships", Code: l.TargetV5,
				Severity: transform.SeverityPending,
				Problem:  "relationship " + l.Body.Relationship.SourceRelation + " waits for profile " + l.TargetV5 + ": not in this export and not posted yet",
			})
			continue
		}
		out = append(out, Request{
			Entity: store.EntityProfile, SrcID: src.v5, File: src.file,
			Operation: "postProfileRelationship", Method: "POST",
			Path: "/crm/v1/profiles/" + id(src.v5) + "/relationships/" + id(l.TargetV5),
			Body: l.Body,
		})
	}
	return out, issues
}

func planProfile(ctx context.Context, src profileSource, opt Options) result {
	if done, err := isDone(ctx, opt.Store, store.EntityProfile, src.v5); err != nil || done {
		res := result{skipped: done, err: err}
		// With the V5 ID stamp a changed profile is updated also with the setting off (phase 48).
		if done && err == nil && (opt.UpdateChanged || opt.Profile.V5IDKeywordType != "") && !src.embedded {
			res.after, res.problems = planProfileUpdate(ctx, src, opt)
			res.changedInvalid = len(res.after) == 0 && transform.HasErrors(res.problems)
			if !res.changedInvalid {
				reqs, ps := planProfileResync(ctx, src, opt)
				res.after, res.problems = append(res.after, reqs...), append(res.problems, ps...)
			}
		}
		return res
	}
	if src.embedded && !opt.CreateEmbedded {
		return result{notCreated: true, problems: []transform.Problem{{Severity: transform.SeverityWarning, Problem: EmbeddedNotCreated}}}
	}
	body, ps := transform.Profile(src.profile, opt.Profile)
	if body == nil || transform.HasErrors(ps) {
		return result{problems: ps}
	}
	path := "/crm/v1/profiles"
	if body.Operation() == "postCompanyProfile" {
		path = "/crm/v1/companies"
	}
	res := result{problems: ps, req: &Request{
		Entity: store.EntityProfile, SrcID: src.v5, File: src.file,
		Operation: body.Operation(), Method: "POST", Path: path, Body: body,
	}}
	// Keywords follow the create with one putProfile (phase 17e); the cloud ID is known only
	// then, hence the placeholder.
	if len(body.Keywords) > 0 {
		id := "{{profile:" + src.v5 + "}}"
		res.after = append(res.after, Request{
			Entity: store.EntityProfile, SrcID: src.v5, File: src.file,
			Operation: "putProfile", Method: "PUT", Path: "/crm/v1/profiles/" + id,
			Body: transform.NewKeywordsBody(id, body.Keywords),
		})
	}
	// The commission account follows with one postProfileCommissionAccount (phase 17m): OPERA
	// drops commissionInfoList in the create, and a new profile has no account to PUT.
	if c := body.CommissionAccount; c != nil {
		id := "{{profile:" + src.v5 + "}}"
		res.after = append(res.after, Request{
			Entity: store.EntityProfile, SrcID: src.v5, File: src.file,
			Operation: "postProfileCommissionAccount", Method: "POST", Path: "/crm/v1/profiles/" + id + "/commissionAccount",
			Body: transform.NewAddCommissionAccountBody(opt.Profile.HotelID, id, *c),
		})
	}
	// Routing codes follow with one changeProfileCashieringDetails (phase 31a). A new profile
	// has none; codes already on a cloud profile are read at post time and sent back with these.
	if len(body.Routing) > 0 {
		id := "{{profile:" + src.v5 + "}}"
		res.after = append(res.after, Request{
			Entity: store.EntityProfile, SrcID: src.v5, File: src.file,
			Operation: "changeProfileCashieringDetails", Method: "PUT", Path: "/crm/v1/profiles/" + id + "/cashieringDetails",
			Body: transform.NewProfileRoutingBody(opt.Profile.HotelID, nil, body.Routing),
		})
	}
	// Preferences follow with one postPreference (phase 17r): OPERA drops them in the create.
	if len(body.Preferences) > 0 {
		id := "{{profile:" + src.v5 + "}}"
		res.after = append(res.after, Request{
			Entity: store.EntityProfile, SrcID: src.v5, File: src.file,
			Operation: "postPreference", Method: "POST", Path: "/crm/v1/profiles/" + id + "/preferences",
			Body: transform.NewPreferencesBody(id, opt.Profile.HotelID, body.Preferences),
		})
	}
	return res
}

// planProfileRetries (phase 35c): a profile in the cloud whose later steps failed or did not
// finish gets their requests with its cloud ID, in the shape the create branch plans them. The
// post reads the profile first and sends only what is missing, so the dry run shows the most it
// may send. Negotiated rates are planned for every profile by planNegotiated; the AR account and
// relationships are named in the skip reason only.
func planProfileRetries(ctx context.Context, src profileSource, retry []store.Job, opt Options) []Request {
	id, ok, err := opt.Store.DstID(ctx, store.EntityProfile, src.v5)
	if err != nil || !ok {
		return nil
	}
	body, ps := transform.Profile(src.profile, opt.Profile)
	if body == nil || transform.HasErrors(ps) {
		return nil // its errors are reported with the profile
	}
	var out []Request
	add := func(op, method, path string, b any) {
		out = append(out, Request{Entity: store.EntityProfile, SrcID: src.v5, File: src.file, Operation: op, Method: method, Path: path, Body: b})
	}
	if hasStep(retry, store.StepKeywords) && len(body.Keywords) > 0 {
		add("putProfile", "PUT", "/crm/v1/profiles/"+id, transform.NewKeywordsBody(id, body.Keywords))
	}
	if hasStep(retry, store.StepCommissionAccount) && body.CommissionAccount != nil {
		add("postProfileCommissionAccount", "POST", "/crm/v1/profiles/"+id+"/commissionAccount",
			transform.NewAddCommissionAccountBody(opt.Profile.HotelID, id, *body.CommissionAccount))
	}
	if hasStep(retry, store.StepProfileRouting) && len(body.Routing) > 0 {
		add("changeProfileCashieringDetails", "PUT", "/crm/v1/profiles/"+id+"/cashieringDetails",
			transform.NewProfileRoutingBody(opt.Profile.HotelID, nil, body.Routing))
	}
	if hasStep(retry, store.StepPreferences) && len(body.Preferences) > 0 {
		add("postPreference", "POST", "/crm/v1/profiles/"+id+"/preferences",
			transform.NewPreferencesBody(id, opt.Profile.HotelID, body.Preferences))
	}
	return out
}

// planProfileResync (phase 59d): a profile in the cloud whose export changed opens its own steps
// done with another file again, as the post does (resyncSteps). The dry run reads nothing, so it
// plans each step's add with every V5 value (the most it may send) and says in a warning that
// the post reads OPERA Cloud and deletes what the export no longer has.
func planProfileResync(ctx context.Context, src profileSource, opt Options) ([]Request, []transform.Problem) {
	created, ok, err := opt.Store.Get(ctx, store.EntityProfile, src.v5, store.StepCreate)
	hash := (&fileHashes{}).of(src.file)
	if err != nil || !ok || created.Status != store.Done || created.FileHash == hash {
		return nil, nil
	}
	var steps []store.Job
	var names []string
	for _, step := range profileSteps {
		j, ok, err := opt.Store.Get(ctx, store.EntityProfile, src.v5, step)
		if err != nil || !ok || j.Status != store.Done || j.FileHash == hash {
			continue // a failed or unfinished step is planned as a retry (planProfileRetries)
		}
		steps = append(steps, j)
		names = append(names, retryName[step])
	}
	if len(steps) == 0 {
		return nil, nil
	}
	what := "export changed: its own steps (" + strings.Join(names, ", ") + ") are read again at post time; "
	if here, err := createdHere(ctx, opt.Store, created); err == nil && here {
		what += "the values the V5 export no longer has are deleted (never the V5 ID stamp), the missing ones added"
		if slices.Contains(names, retryName[store.StepARAccount]) {
			// The store keeps the account's cloud ID, not its number: only the post can tell.
			what += "; an AR number not found in OPERA Cloud deletes the old AR account and creates the new one (not counted in arAccounts)"
		}
	} else {
		what += "the missing values are added; nothing is deleted (profile not created by this job store)"
	}
	return planProfileRetries(ctx, src, steps, opt), []transform.Problem{{Severity: transform.SeverityWarning, Problem: what}}
}

// planProfileUpdate (phase 19b): a profile in the cloud whose export and body changed plans
// its putProfile. The cloud ids are read only at post time, so the body is built against an
// empty cloud profile (every sub-record shown without its id) and a warning says so.
func planProfileUpdate(ctx context.Context, src profileSource, opt Options) ([]Request, []transform.Problem) {
	created, ok, err := opt.Store.Get(ctx, store.EntityProfile, src.v5, store.StepCreate)
	if err != nil || !ok {
		return nil, nil
	}
	ag := opt.again()
	unchanged := created.FileHash == (&fileHashes{}).of(src.file)
	if ag.skip(unchanged, false) {
		return nil, nil
	}
	body, ps := transform.Profile(src.profile, opt.Profile)
	if body == nil || transform.HasErrors(ps) {
		if unchanged {
			return nil, nil // a re-send of a version invalid now: not sent again (phase 47)
		}
		return nil, append(ps, transform.Problem{Severity: transform.SeverityWarning,
			Problem: "export changed since the profile was posted (cloud ID " + created.DstID + "); the new version is invalid, not updated"})
	}
	sent := versionSent(ctx, opt.Store, store.EntityProfile, src.v5, profileVersion(body))
	if ag.skip(unchanged, sent) {
		return nil, nil // this version is in OPERA Cloud already
	}
	if unchanged || sent {
		// The guard of a re-send, its job store half (the post also reads the stamps).
		if v5, err := sharedInStore(ctx, opt.Store, src.v5, created.DstID); err == nil && len(v5) > 0 {
			return nil, append(ps, transform.Problem{Severity: transform.SeverityWarning, Problem: "profile " + created.DstID + " not sent again: " + sharedReason(v5)})
		}
	}
	resent := ag.note(unchanged, sent, "profile "+created.DstID)
	// A profile this store did not create gets the add-only update (phase 48; phase 47: also
	// without the stamp).
	if here, err := createdHere(ctx, opt.Store, created); err == nil && !here {
		add, _, aps := transform.ProfileAddOnly(body, transform.CloudProfile{}, created.DstID, opt.Profile.HotelID)
		ps = append(ps, aps...)
		if add == nil {
			return nil, ps
		}
		what := "export changed: profile " + created.DstID
		if resent != "" {
			what = resent + "; profile " + created.DstID
		}
		return []Request{{
			Entity: store.EntityProfile, SrcID: src.v5, File: src.file,
			Operation: "putProfile", Method: "PUT", Path: "/crm/v1/profiles/" + created.DstID, Body: *add,
		}}, append(ps, transform.Problem{Severity: transform.SeverityWarning, Problem: what +
			" was not created by this job store and is updated add-only; the post reads it with getProfile first and sends only what OPERA Cloud lacks"})
	}
	what := "export changed: profile " + created.DstID + " is updated"
	if resent != "" {
		what = resent
	}
	_, update, _, _ := transform.ProfileUpdate(body, transform.CloudProfile{}, created.DstID, opt.Profile.HotelID)
	return []Request{{
		Entity: store.EntityProfile, SrcID: src.v5, File: src.file,
		Operation: "putProfile", Method: "PUT", Path: "/crm/v1/profiles/" + created.DstID, Body: update,
	}}, append(ps, transform.Problem{Severity: transform.SeverityWarning, Problem: what +
		"; the cloud ids of its sub-records (and any removal of a changed note or of a duplicate address, phone or e-mail) are read with getProfile at post time"})
}

func planReservation(ctx context.Context, src reservationSource, rid string, opt transform.ReservationOptions, st *store.Store) result {
	// A reservation cancelled in V5 (cancellationSync on) is cancelled after its create; one
	// arriving before the business date is never created, only cancelled if the cloud has it.
	c, cps, cancelling := transform.Cancel(src.res, opt)
	cancelReq, err := planCancel(ctx, src, rid, opt, st)
	if err != nil {
		return result{err: err}
	}
	if done, err := isDone(ctx, st, store.EntityReservation, rid); err != nil || done {
		return result{skipped: done, err: err, problems: cps, after: cancelReq}
	}
	if _, past := transform.ReservationPast(src.res, opt); past {
		_, ps := transform.Reservation(src.res, opt) // the "stay is over" warning only
		return result{past: true, problems: ps}
	}
	if cancelling && c.NotCreated(opt.BusinessDate) {
		_, ps := transform.Reservation(src.res, opt)
		return result{skipped: true, notCreated: true, problems: append(ps, cps...), after: cancelReq}
	}
	body, ps := transform.Reservation(src.res, opt)
	ps = append(ps, cps...)
	if body == nil || transform.HasErrors(ps) {
		return result{problems: ps}
	}
	res := result{problems: ps, req: &Request{
		Entity: store.EntityReservation, SrcID: rid, File: src.file,
		Operation: "postReservation", Method: "POST",
		Path: "/rsv/v1/hotels/" + opt.HotelID + "/reservations", Body: body,
	}}
	// Routing follows the create, one call per payee + folio window; the reservation's cloud
	// ID is known only then, hence the placeholder in the path and the body.
	for _, rq := range body.Routing {
		res.after = append(res.after, Request{
			Entity: store.EntityReservation, SrcID: rid, File: src.file,
			Operation: "putRoutingInstructions", Method: "PUT",
			Path: "/csh/v1/hotels/" + opt.HotelID + "/reservations/" + transform.ReservationPlaceholder(rid) + "/routingInstructions/create",
			Body: rq,
		})
	}
	// Fixed charges follow too, one postFixedCharges per V5 charge (phase 17c).
	for _, fc := range body.FixedCharges {
		res.after = append(res.after, Request{
			Entity: store.EntityReservation, SrcID: rid, File: src.file,
			Operation: "postFixedCharges", Method: "POST",
			Path: "/csh/v1/hotels/" + opt.HotelID + "/reservations/" + transform.ReservationPlaceholder(rid) + "/fixedCharges",
			Body: fc,
		})
	}
	// Room routing to other reservations follows every create of the run (phase 17l); the
	// target and its guest stay placeholders until the target is in the cloud.
	for _, rq := range body.RoomRouting {
		res.after = append(res.after, Request{
			Entity: store.EntityReservation, SrcID: rid, File: src.file,
			Operation: "putRoutingInstructions", Method: "PUT",
			Path: "/csh/v1/hotels/" + opt.HotelID + "/reservations/" + transform.ReservationPlaceholder(rid) + "/routingInstructions/create",
			Body: rq,
		})
	}
	res.after = append(res.after, cancelReq...)
	return res
}

// planReservationUpdate (phase 19c): a reservation in the cloud whose export and body changed
// plans its putReservation, built against an empty cloud reservation: the cloud ids, the status
// (only one before arrival is updated) and the room stay fields kept from the cloud are read
// with getReservation at post time, and a warning says so. A reservation cancelled in V5 is the
// cancel step's; one whose stay is over is not updated.
// linkNote is what the dry run of an update says of the reservation's block link (phase 59c):
// followed, the link job follows the export (an update planned, or none needed because this
// version is in OPERA Cloud); later, a link is still to make after it.
type linkNote struct{ followed, later bool }

// followNote runs followExport for the dry run: its problems and the note.
func followNote(ctx context.Context, st *store.Store, src reservationSource, rid string, opt transform.ReservationOptions, later []string) ([]transform.Problem, linkNote) {
	l, err := followExport(ctx, st, rid, src.res, opt, later)
	if err != nil {
		return nil, linkNote{}
	}
	return l.problems, linkNote{followed: true, later: l.target != "" || l.has && l.job.Status != store.Done && !l.close}
}

// planReservationUpdate plans the update of a reservation in OPERA Cloud (phase 19c, above);
// wait (phase 59e) is the profiles that update waits for, neither in OPERA Cloud nor in this run
// (available): nothing is planned then, and only the block link notes are returned.
func planReservationUpdate(ctx context.Context, src reservationSource, rid string, opt transform.ReservationOptions, st *store.Store, ag again, later []string, available map[string]bool) ([]Request, []transform.Problem, linkNote, []string) {
	created, ok, err := st.Get(ctx, store.EntityReservation, rid, store.StepCreate)
	if err != nil || !ok || created.Status != store.Done || created.AwaitsVersion() {
		return nil, nil, linkNote{}, nil
	}
	unchanged := created.FileHash == (&fileHashes{}).of(src.file)
	if _, _, cancelling := transform.Cancel(src.res, opt); cancelling {
		return nil, nil, linkNote{}, nil
	}
	if _, past := transform.ReservationPast(src.res, opt); unchanged && !past && matchOpen(ctx, st, created) {
		return nil, []transform.Problem{{Severity: transform.SeverityWarning, Problem: matchOpenProblem("reservation", PMSID, created.DstID, "getReservation", "putReservation")}}, linkNote{}, nil
	}
	if ag.skip(unchanged, false) {
		return nil, nil, linkNote{}, nil
	}
	what := "export changed since the reservation was posted (cloud ID " + created.DstID + ")"
	if departure, past := transform.ReservationPast(src.res, opt); past {
		if unchanged {
			return nil, nil, linkNote{}, nil // a stay that is over is not sent again (phase 47)
		}
		return nil, []transform.Problem{{Severity: transform.SeverityWarning, Field: "RoomStay/TimeSpan/startTime",
			Problem: what + "; it is not updated (the V5 stay departs " + departure + ", on or before the business date)"}}, linkNote{}, nil
	}
	if wait := missingProfiles(ctx, src.res, available, st); len(wait) > 0 {
		// The post waits before it builds the update (waitForProfiles); the link follows the export.
		ps, _ := followNote(ctx, st, src, rid, opt, later)
		return nil, ps, linkNote{}, wait
	}
	body, ps := transform.Reservation(src.res, opt)
	if body == nil || transform.HasErrors(ps) {
		if unchanged {
			return nil, nil, linkNote{}, nil
		}
		return nil, append(ps, transform.Problem{Severity: transform.SeverityWarning, Problem: what + "; the new version is invalid, not updated"}), linkNote{}, nil
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, nil, linkNote{}, nil
	}
	sent := versionSent(ctx, st, store.EntityReservation, rid, bodyHash(raw))
	if ag.skip(unchanged, sent) {
		// This version is in OPERA Cloud already: nothing is sent, yet the block link follows
		// the export, as the post does.
		ps, note := followNote(ctx, st, src, rid, opt, later)
		return nil, ps, note, nil
	}
	if resent := ag.note(unchanged, sent, "reservation "+created.DstID); resent != "" {
		what = resent
	}
	put, _, ups := transform.ReservationUpdate(body, transform.CloudReservation{}, created.DstID)
	for _, pr := range ups {
		if pr.Severity == transform.SeverityError {
			ps = append(ps, pr)
		}
	}
	if note := unblockNote(ctx, st, src, rid, created.DstID, opt); note != "" {
		ps = append(ps, transform.Problem{Severity: transform.SeverityWarning, Field: shareField, Problem: note})
	}
	// The block link job follows this export, as the post sets it before its PUT (phase 59c).
	lps, note := followNote(ctx, st, src, rid, opt, later)
	ps = append(ps, lps...)
	return []Request{{
		Entity: store.EntityReservation, SrcID: rid, File: src.file,
		Operation: "putReservation", Method: "PUT", Path: "/rsv/v1/hotels/" + opt.HotelID + "/reservations/" + created.DstID, Body: put,
	}}, append(ps, transform.Problem{Severity: transform.SeverityWarning, Problem: what + ": reservation " + created.DstID +
		" is updated if it is still before arrival; its status, the cloud ids of its notes, traces, alerts and packages and the room stay fields kept from the cloud are read with getReservation at post time; routing and fixed charges are compared again after it"}), note, nil
}

// planCancel plans the postCancelReservation of a reservation cancelled in V5 (nothing for any
// other reservation, a cancellation with errors, or one already done in the store).
func planCancel(ctx context.Context, src reservationSource, rid string, opt transform.ReservationOptions, st *store.Store) ([]Request, error) {
	c, ps, ok := transform.Cancel(src.res, opt)
	if !ok || transform.HasErrors(ps) {
		return nil, nil
	}
	if done, err := cancelDoneInStore(ctx, st, rid); err != nil || done {
		return nil, err
	}
	id := transform.ReservationPlaceholder(rid)
	return []Request{{
		Entity: store.EntityReservation, SrcID: rid, File: src.file,
		Operation: "postCancelReservation", Method: "POST",
		Path: "/rsv/v1/hotels/" + opt.HotelID + "/reservations/" + id + "/cancellations", Body: transform.CancelBody(opt.HotelID, id, c),
	}}, nil
}

// planReinstate plans the putReinstateReservation of a reservation in OPERA Cloud that V5
// reinstated after the cancel step cancelled it (phase 59f, reinstateDue); the post reads the
// cloud status first and sends nothing when the reservation is no longer Cancelled.
func planReinstate(ctx context.Context, src reservationSource, rid string, opt transform.ReservationOptions, st *store.Store) (*Request, []transform.Problem, error) {
	cl, err := reinstateDue(ctx, st, rid, src, opt)
	if err != nil || cl == 0 {
		return nil, nil, err
	}
	dst, _, err := st.DstID(ctx, store.EntityReservation, rid)
	if err != nil || dst == "" {
		return nil, nil, err
	}
	return &Request{
		Entity: store.EntityReservation, SrcID: rid, File: src.file,
		Operation: "putReinstateReservation", Method: "PUT",
		Path: "/rsv/v1/hotels/" + opt.HotelID + "/reservations/" + dst + "/cancellations", Body: transform.ReinstateBody(opt.HotelID, dst),
	}, []transform.Problem{{Severity: transform.SeverityWarning, Field: reinstateField, Problem: "cancelled in OPERA Cloud (cancellation OXI label " +
		strconv.FormatInt(cl, 10) + ") and active again in V5 (OXI label " + strconv.FormatInt(src.res.Label, 10) + "): reservation " + dst +
		" is reinstated, then updated from this export (its status is read at post time)"}}, nil
}

// cancelDoneInStore reports whether the cancel of a reservation is done in the job store and
// stays so: a cancel done before a reinstatement (phase 59f) is sent again by a newer cancel.
func cancelDoneInStore(ctx context.Context, st *store.Store, rid string) (bool, error) {
	done, err := isStepDone(ctx, st, rid, store.StepCancel)
	if err != nil || !done {
		return false, err
	}
	c, _, err := st.Get(ctx, store.EntityReservation, rid, store.StepCancel)
	if err != nil {
		return false, err
	}
	r, ok, err := st.Get(ctx, store.EntityReservation, rid, store.StepReinstate)
	if err != nil {
		return false, err
	}
	return !(ok && r.Status == store.Done && r.Label > c.Label), nil
}

// isStepDone reports whether a reservation's job for step is done in the store.
func isStepDone(ctx context.Context, st *store.Store, rid, step string) (bool, error) {
	if st == nil || rid == "" {
		return false, nil
	}
	j, ok, err := st.Get(ctx, store.EntityReservation, rid, step)
	return ok && j.Status == store.Done && !j.ShareBroken(), err // a broken share is joined again (phase 18k)
}

// missingProfiles lists the V5 profiles a reservation needs (attached profiles and routing
// payees) that neither exist in the cloud nor are created in this run.
func missingProfiles(ctx context.Context, r *oxi.Reservation, available map[string]bool, st *store.Store) []string {
	need := map[string]bool{}
	for _, rp := range r.ResProfiles {
		if rp.Profile != nil {
			if v := strings.TrimSpace(rp.Profile.ResortProfileID); v != "" {
				need[v] = true
			}
		}
	}
	for _, rs := range r.RoomStays {
		for _, rt := range rs.RouteToProfiles {
			if v := strings.TrimSpace(rt.ResortProfileID); v != "" {
				need[v] = true
			}
		}
	}
	var missing []string
	for v := range need {
		if available[v] {
			continue
		}
		if done, _ := isDone(ctx, st, store.EntityProfile, v); done {
			continue
		}
		missing = append(missing, v)
	}
	sort.Strings(missing)
	return missing
}

func isDone(ctx context.Context, st *store.Store, entity, v5 string) (bool, error) {
	if st == nil || v5 == "" {
		return false, nil
	}
	_, ok, err := st.DstID(ctx, entity, v5)
	return ok, err
}

// profileID: the cloud ID when the profile is done, else the placeholder that the posting
// phase resolves once the profile is created in this run.
func profileID(st *store.Store) func(string) string {
	return func(v5 string) string {
		if st != nil {
			if id, ok, err := st.DstID(context.Background(), store.EntityProfile, v5); err == nil && ok {
				return id
			}
		}
		return "{{profile:" + v5 + "}}"
	}
}

// skipNote is what follows "already in OPERA Cloud as <id>" in a skip reason.
func skipNote(update, cancel bool) string {
	switch {
	case update:
		return "the changed export is sent as an update"
	case cancel:
		return "its cancellation is sent"
	}
	return "not sent again"
}

// addSkipped lists a record that is done in the job store, with its cloud ID and the day it
// was posted (UTC), so Review says which record is skipped and why. A record whose later steps
// failed or did not finish has them named: the post sends them again (phase 35c). It returns
// those steps (nil: none).
func (p *Plan) addSkipped(ctx context.Context, st *store.Store, entity, srcID, file, note string) []store.Job {
	it := SkippedItem{Entity: entity, SrcID: srcID, File: file, Reason: "already in OPERA Cloud; " + note}
	var retry []store.Job
	if st != nil {
		if j, ok, err := st.Get(ctx, entity, srcID, store.StepCreate); err == nil && ok {
			it.DstID = j.DstID
			posted := ""
			if !j.UpdatedAt.IsZero() {
				posted = ", posted " + j.UpdatedAt.UTC().Format("2006-01-02")
			}
			it.Reason = "already in OPERA Cloud as " + j.DstID + posted + "; " + note
		}
		retry, _ = st.RetrySteps(ctx, entity, srcID) // a read error only leaves the note out
		if len(retry) > 0 {
			// The record is not created again, but the post does send something for it.
			it.Reason = strings.Replace(it.Reason, "; not sent again", "; not created again", 1) + "; " + retryNote(retry)
		}
	}
	p.Skipped = append(p.Skipped, it)
	return retry
}

// retryName is how a step is named in a skip reason.
var retryName = map[string]string{
	store.StepKeywords: "keywords", store.StepPreferences: "preferences", store.StepNegotiatedRates: "negotiated rates",
	store.StepCommissionAccount: "commission account", store.StepProfileRouting: "profile routing",
	store.StepARAccount: "AR account", store.StepRelationships: "relationships", store.StepRouting: "routing",
	store.StepFixedCharges: "fixed charges", store.StepRoomRouting: "room routing", store.StepCheckIn: "check-in",
	store.StepBlockLink: "block link", store.StepCombineShare: "share join", store.StepCancel: "cancel",
	store.StepBlockGrid: "block grid", store.StepBlockStatus: "block status", store.StepRateSchedules: "rate schedules",
}

// retryNote: "failed or unfinished steps sent again: preferences (failed: <error>), keywords".
func retryNote(steps []store.Job) string {
	var names []string
	for _, j := range steps {
		n := retryName[j.Step]
		if n == "" {
			n = j.Step
		}
		if j.Status == store.Failed && j.LastError != "" {
			n += " (failed: " + shorten(store.Scrub(j.LastError), 120) + ")"
		}
		names = append(names, n)
	}
	return "failed or unfinished steps sent again: " + strings.Join(names, ", ")
}

// shorten cuts s to at most n runes, with "..." when cut.
func shorten(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

// hasStep tells whether one of steps is step.
func hasStep(steps []store.Job, step string) bool {
	return slices.ContainsFunc(steps, func(j store.Job) bool { return j.Step == step })
}

func (p *Plan) addProblems(entity, srcID, file string, ps []transform.Problem) {
	for _, pr := range ps {
		p.Problems = append(p.Problems, Issue{
			Code: pr.Code, Entity: entity, Field: pr.Field, File: file,
			Problem: pr.Problem, Severity: pr.Severity, SrcID: srcID,
		})
	}
}

// ErrorCount counts the error problems of a plan.
func (p *Plan) ErrorCount() int {
	n := 0
	for _, i := range p.Problems {
		if i.Severity == transform.SeverityError {
			n++
		}
	}
	return n
}
