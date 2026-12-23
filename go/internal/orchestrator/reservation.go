package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// PMSID is the external reference that carries the V5 reservation ID; the duplicate check
// searches by it (decisions.md 2026-10-09).
const PMSID = "PMSID"

// ResCounts are the reservation outcomes of a run. Fields are in sorted key order.
type ResCounts struct {
	Created      int `json:"created"`
	Failed       int `json:"failed"`               // this run, or earlier and the file is unchanged
	Invalid      int `json:"invalid"`              // not posted: error problems
	Matched      int `json:"matched"`              // a cloud reservation with this PMSID exists; its ID is used
	Past         int `json:"past,omitempty"`       // departs by the business date: not migrated
	Reinstated   int `json:"reinstated,omitempty"` // of Skipped/Updated: cancelled in OPERA Cloud, active again in V5, reinstated (phase 59f)
	Skipped      int `json:"skipped"`              // done in an earlier run
	Superseded   int `json:"superseded,omitempty"` // older messages of a reservation, not posted (phase 18e)
	Unfinished   int `json:"unfinished"`
	UpdateFailed int `json:"updateFailed,omitempty"` // of Failed: in OPERA Cloud already, the update refused (phase 41b)
	Updated      int `json:"updated,omitempty"`      // in the cloud already, updated from a newer export (phase 19)
	Waiting      int `json:"waiting"`                // a profile it needs has no cloud ID yet
}

func (c *ResCounts) add(o outcome) {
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
	case outPast:
		c.Past++
	}
}

// TokenFunc returns the provider token of a card (V5 reservation ID + last 4), revealed.
type TokenFunc func(reservationID, last4 string) (string, bool)

// resPoster carries one reservation job's context for issue reporting.
type resPoster struct {
	opt    PostOptions
	src    reservationSource
	rid    string
	tokens []string // tokens and card numbers put into this job's request, removed from every error text
	dstID  string   // cloud reservation ID once done
	locks  *keyedLocks
	out    jobResult
	// ageNotes are the child ages adjusted or assumed in the body build made (phase 26b);
	// built tells they were read.
	ageNotes []string
	built    bool
	// resend: the update of this run is a re-send (setting resendUnchangedRecords, phase 47),
	// so done routing and fixed charges are not compared again after it.
	resend bool
	// clean: the reservation was created clean in this run (phase 32o), see readFirst.
	clean bool
	// waitOn: a joining share leg posted with its main leg as one unit (phase 38b) whose main
	// leg is not done: it waits on that V5 ID instead of being created.
	waitOn string
	// unblock: the share this update took out of its block for a break (phase 58c); its guests
	// are linked back once the update is done.
	unblock *unblocked
	// later and linkHash: the blocks not ready of the version being updated and its file hash;
	// the update sets the block link job by them (phase 59c, followExportBlock), once
	// (linkFollowed).
	later        []string
	linkHash     string
	linkFollowed bool
}

func (p *resPoster) issue(severity, field, code, problem string) {
	p.out.problems = append(p.out.problems, Issue{
		Code: code, Entity: store.EntityReservation, Field: field, File: p.src.file,
		Problem: problem, Severity: severity, SrcID: p.rid,
	})
}

// scrub removes card-like numbers and this job's tokens from an error text before it is
// reported or stored (hard rule 2: OHIP errors may quote a value of the request).
func (p *resPoster) scrub(s string) string {
	for _, t := range p.tokens {
		s = strings.ReplaceAll(s, t, "[redacted]")
	}
	return store.Scrub(s)
}

// postReservation creates one reservation once every profile it needs has a cloud ID.
// Profiles are never updated from a reservation (decisions.md 2026-10-09). waitOn (phase 38b,
// "" = none) is the main leg of a joining share leg that is not done: the leg is not created.
func postReservation(ctx context.Context, src reservationSource, rid, hash string, locks *keyedLocks, opt PostOptions, waitOn string) jobResult {
	p := &resPoster{opt: opt, src: src, rid: rid, locks: locks, waitOn: waitOn, out: jobResult{ar: outNone, routing: outNone, fixed: outNone}}
	// OPERA updates the guest profile when a reservation is made or changed; two calls for
	// one guest at the same moment answer "being changed by another user" (seen on UAT).
	defer locks.lock("guest|" + guestV5(src.res))()
	ctx = store.WithJob(ctx, store.EntityReservation, rid, store.StepCreate)
	p.out.profile = p.run(ctx, opt.Store, hash)
	p.saveAgeNotes(ctx)
	p.saveShareLeg(ctx)
	// A reservation already in the cloud (skipped or updated) runs them too, so a routing or
	// fixed charge that failed before is tried again; a done step makes no call (phase 19).
	if (p.out.profile == outCreated || p.out.profile == outMatched || p.out.profile == outSkipped || p.out.profile == outUpdated) && p.dstID != "" {
		p.confirm(ctx)
	}
	opt.Log("reservation %s: %s %s", rid, outcomeName(p.out.profile), p.dstID)
	// A reservation whose update failed or is unfinished keeps its old routing and fixed
	// charges until the update is done: they belong to the new version (UAT 2026-11-02: a
	// routing was added to a share leg whose update had been refused).
	if p.dstID != "" {
		if u, ok, err := opt.Store.Get(ctx, store.EntityReservation, rid, store.StepUpdate); err == nil && ok && u.Status != store.Done {
			p.issue(transform.SeverityPending, "", "", "routing and fixed charges wait until the reservation update is done")
			return p.out
		}
	}
	if p.dstID != "" {
		if p.out.profile == outUpdated && !p.resend {
			p.resync(ctx, hash) // a re-send (phase 47) leaves done routing and fixed charges done
		} else if opt.UpdateChanged && !p.cancelling() && (p.out.profile == outSkipped || p.out.profile == outUpdated) {
			p.recheckFixedCharges(ctx, hash)
		}
		p.out.routing = p.routing(ctx, hash)
		if p.out.routing != outNone {
			opt.Log("reservation %s: routing %s", rid, outcomeName(p.out.routing))
		}
		p.out.fixed = p.fixedCharges(ctx, hash)
		if p.out.fixed != outNone {
			opt.Log("reservation %s: fixed charges %s", rid, outcomeName(p.out.fixed))
		}
	}
	return p.out
}

// routing makes sure the reservation has its routing instructions. UAT answers 201 to a
// create body with routing but stores none, so each folio entry (payee + window) is sent
// with putRoutingInstructions (cashiering). The reservation's routing is read first and
// entries already there are left alone, so a lost answer or a re-run never doubles one.
// confirm stores the cloud confirmation number of a reservation just created or found by its
// PMSID (one getReservation read); a failed read leaves it empty and never fails the job.
func (p *resPoster) confirm(ctx context.Context) {
	st := p.opt.Store
	if c, _ := st.Confirmation(ctx, store.EntityReservation, p.rid); c != "" {
		return
	}
	stay, err := p.opt.Cloud.GetReservationStay(ctx, p.dstID)
	if err != nil || stay.Confirmation == "" {
		return
	}
	st.SetConfirmation(ctx, store.EntityReservation, p.rid, stay.Confirmation)
}

func (p *resPoster) routing(ctx context.Context, hash string) outcome {
	ctx = store.WithJob(ctx, store.EntityReservation, p.rid, store.StepRouting)
	st := p.opt.Store
	const field = "RouteToProfiles"
	ropt := p.opt.Reservation
	ropt.ProfileID, ropt.BlockID = profileID(st), blockID(st)
	ropt.Package = packageLookup(st)
	body, ps := transform.Reservation(p.src.res, ropt) // its problems are reported by the create
	if body == nil || transform.HasErrors(ps) {
		return outNone
	}
	reqs := body.Routing
	if len(reqs) == 0 {
		return outNone
	}
	j, err := st.Enqueue(ctx, store.EntityReservation, p.rid, store.StepRouting, p.src.file, hash)
	if err != nil {
		p.issue(transform.SeverityError, field, "", err.Error())
		return outFailed
	}
	switch j.Status {
	case store.Done:
		return outSkipped
	}
	// OPERA copies a profile's routing onto a new reservation by itself (autoPopulateRouting),
	// so a clean create skips the read only when no profile on it routes (user, 2026-11-23).
	first := readFirst(p.clean, j) || p.profileRoutes(ctx)
	if j, err = st.Begin(ctx, j); err != nil {
		p.issue(transform.SeverityError, field, "", err.Error())
		return outFailed
	}
	unknown := func(cause string) outcome {
		cause = p.scrub(cause)
		p.issue(transform.SeverityError, field, "", cause+"; checked on the next run")
		if _, err := st.Unknown(ctx, j, cause); err != nil {
			p.issue(transform.SeverityError, field, "", err.Error())
		}
		return outUnfinished
	}
	var have []ohip.RoutedFolio
	if first {
		if have, err = p.opt.Cloud.ReservationRouting(ctx, p.dstID); err != nil {
			return unknown("routing: read reservation " + p.dstID + ": " + err.Error())
		}
	} else {
		skippedRead(p.opt, "reservation", p.rid, "routing")
	}
	// Folio routings only (room routings have their own step); a window routed to another
	// payee in the cloud is a changed entry: reported, never added next to the old one.
	var folios []ohip.RoutedFolio
	for _, h := range have {
		if h.PayeeID != "" && h.ToReservation == "" {
			folios = append(folios, h)
		}
	}
	keys := make([]ohip.RoutedFolio, len(reqs))
	for i, rq := range reqs {
		keys[i] = ohip.RoutedFolio{PayeeID: rq.Criteria.Folio.PayeeInfo.PayeeID.ID, Window: rq.Criteria.Folio.FolioWindowNo}
	}
	_, changed, extra := resyncKeys(keys, folios, func(k ohip.RoutedFolio) string { return fmt.Sprint(k.Window) })
	for _, k := range extra {
		if slices.Contains(keys, k) {
			continue // a second copy of a V5 entry: reported as a duplicate below
		}
		p.issue(transform.SeverityWarning, field, k.PayeeID, fmt.Sprintf("routing to payee %s, folio window %d in OPERA Cloud is not in the V5 export; left as it is", k.PayeeID, k.Window))
	}
	posted := 0
	for i, rq := range reqs {
		rq.Criteria.ReservationID.ID = p.dstID
		if slices.Contains(have, keys[i]) || changed[i] != nil {
			continue
		}
		raw, err := json.Marshal(rq)
		if err != nil {
			p.issue(transform.SeverityError, field, "", err.Error())
			return outFailed
		}
		if m := leftPlaceholder.Find(raw); m != nil {
			return unknown("routing: placeholder " + string(m) + " left in the request")
		}
		err = p.opt.Cloud.CreateRouting(ctx, p.dstID, raw)
		switch {
		case err == nil:
			posted++
		case ohip.Definite(err) && !isLocked(err):
			cause := p.scrub(err.Error())
			p.issue(transform.SeverityError, field, "", cause)
			if _, err := st.Fail(ctx, j, cause); err != nil {
				p.issue(transform.SeverityError, field, "", err.Error())
			}
			return outFailed
		default:
			// Lost answer or record locked: the next run reads the routing before posting.
			return unknown(err.Error())
		}
	}
	if posted > 0 {
		// A 2xx is not proof: UAT answered success to routing it did not store. Read it back.
		have, err = p.opt.Cloud.ReservationRouting(ctx, p.dstID)
		if err != nil {
			return unknown("routing: read reservation " + p.dstID + ": " + err.Error())
		}
		for i, rq := range reqs {
			f := rq.Criteria.Folio
			if changed[i] == nil && !slices.Contains(have, keys[i]) {
				cause := fmt.Sprintf("routing to payee %s, folio window %d was accepted by OHIP but is not on reservation %s", f.PayeeInfo.PayeeID.ID, f.FolioWindowNo, p.dstID)
				p.issue(transform.SeverityError, field, "", cause)
				if _, err := st.Fail(ctx, j, cause); err != nil {
					p.issue(transform.SeverityError, field, "", err.Error())
				}
				return outFailed
			}
		}
	}
	// have is the read-back, or the first read when nothing was sent: an entry twice (an earlier
	// tool or a repeat that OPERA stored twice) is reported, never removed by us (phase 32l).
	for _, k := range keys {
		if n := countOf(have, k); n > 1 {
			p.issue(transform.SeverityWarning, field, k.PayeeID, fmt.Sprintf("routing to payee %s, folio window %d is on reservation %s %d times; remove the extra in OPERA Cloud", k.PayeeID, k.Window, p.dstID, n))
		}
	}
	var diffs []string
	for i, old := range changed {
		if old != nil {
			diffs = append(diffs, fmt.Sprintf("folio window %d routed to payee %s in OPERA Cloud, to %s in V5", keys[i].Window, old.PayeeID, keys[i].PayeeID))
		}
	}
	if len(diffs) > 0 {
		cause := strings.Join(diffs, "; ") + ": changed, not added (change it in OPERA Cloud by hand)"
		p.issue(transform.SeverityError, field, "", cause)
		if _, err := st.Fail(ctx, j, cause); err != nil {
			p.issue(transform.SeverityError, field, "", err.Error())
		}
		return outFailed
	}
	if _, err := st.Done(ctx, j, p.dstID); err != nil {
		p.issue(transform.SeverityError, field, "", err.Error())
		return outFailed
	}
	if posted == 0 {
		return outMatched
	}
	return outCreated
}

// profileRoutes reports whether a profile on the reservation has routing codes: in the V5
// export (the copy inside the reservation file) or as a profile-routing step in the store (the
// profile posted from its own file). A store that cannot be read counts as routing.
func (p *resPoster) profileRoutes(ctx context.Context) bool {
	for _, rp := range p.src.res.ResProfiles {
		if rp.Profile == nil {
			continue
		}
		if len(rp.Profile.ProfRouting) > 0 {
			return true
		}
		v5 := strings.TrimSpace(rp.Profile.ResortProfileID)
		if v5 == "" {
			continue
		}
		if _, ok, err := p.opt.Store.Get(ctx, store.EntityProfile, v5, store.StepProfileRouting); err != nil || ok {
			return true
		}
	}
	return false
}

// countOf counts the routing entries equal to k.
func countOf(have []ohip.RoutedFolio, k ohip.RoutedFolio) int {
	n := 0
	for _, h := range have {
		if h == k {
			n++
		}
	}
	return n
}

// cancelling reports whether the reservation is cancelled in V5 and the cancel post-phase
// takes care of it, so an export that changed since the create is expected.
func (p *resPoster) cancelling() bool {
	return p.opt.CancellationSync && transform.Cancelled(p.src.res)
}

func (p *resPoster) run(ctx context.Context, st *store.Store, hash string) outcome {
	if p.rid == "" {
		p.issue(transform.SeverityError, "reservationID", "", "reservation has no ID")
		return outInvalid
	}
	if j, ok, err := st.Get(ctx, store.EntityReservation, p.rid, store.StepCreate); err != nil {
		p.issue(transform.SeverityError, "", "", err.Error())
		return outFailed
	} else if ok && j.Status == store.Done {
		p.dstID = j.DstID
		if j.AwaitsVersion() {
			return adoptVersion(ctx, st, j, hash, p.issue)
		}
		// Reinstated first when V5 reinstated it after the cancel step cancelled it (phase 59f),
		// before the hash decides: the update gate refuses a Cancelled reservation.
		if o, stop := p.reinstate(ctx, st, hash); stop {
			return o
		}
		// A reservation found by its PMSID whose compare did not finish (phase 59h).
		if p.opt.UpdateChanged && !p.cancelling() && j.FileHash == hash && matchOpen(ctx, st, j) {
			return p.compareMatched(ctx, st, j, hash)
		}
		if p.cancelling() || j.FileHash == hash && !p.opt.ResendUnchanged {
			return outSkipped
		}
		if j.FileHash != hash {
			p.retryFailedLink(ctx, hash)
		}
		return p.changed(ctx, st, j, hash)
	}

	if departure, past := transform.ReservationPast(p.src.res, p.opt.Reservation); past {
		p.issue(transform.SeverityWarning, "RoomStay/TimeSpan/startTime", "", "reservation departs "+departure+
			", on or before the business date "+p.opt.Reservation.BusinessDate+": the stay is over, not migrated (Ignore)")
		return outPast
	}
	if c, _, ok := transform.Cancel(p.src.res, p.opt.Reservation); ok && c.NotCreated(p.opt.Reservation.BusinessDate) {
		p.issue(transform.SeverityWarning, "RoomStay/TimeSpan/startTime", c.Arrival, "cancelled in V5, arrival "+c.Arrival+" is before the business date: not created")
		return outNone // the cancel post-phase reports it
	}
	if main, ok := p.opt.waitMain[p.rid]; ok {
		// A joining share leg is created only once its main leg is in OPERA Cloud (phase 21b).
		return p.waitOnMain(ctx, main, hash, waitMainProblem(main))
	}
	if p.waitOn != "" {
		return p.waitOnMain(ctx, p.waitOn, hash, unitWaitProblem(p.waitOn))
	}
	if missing := missingProfiles(ctx, p.src.res, nil, st); len(missing) > 0 {
		j, err := st.Enqueue(ctx, store.EntityReservation, p.rid, store.StepCreate, p.src.file, hash)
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
	// A block not in the cloud yet does not hold the reservation back: it is posted without
	// the block and linked once the block is posted (decisions.md 2026-10-22).
	body, ps, later := p.build(ctx, st)
	for _, pr := range ps {
		p.issue(pr.Severity, pr.Field, pr.Code, pr.Problem)
	}
	if body == nil || transform.HasErrors(ps) {
		return outInvalid
	}
	raw, err := json.Marshal(body)
	if err != nil {
		p.issue(transform.SeverityError, "", "", err.Error())
		return outFailed
	}
	if !hasPMSID(body, p.rid) {
		// Without it a lost answer could never be verified, so nothing is sent. A PMSID that is
		// there but another reservation's gets the hint of the setting that fixes it (35e).
		msg := "no " + PMSID + " reference equal to the reservation ID; not posted (duplicate check impossible)"
		if otherPMSID(body) {
			msg += "; " + transform.SharerOwnPMSIDHint
		}
		p.issue(transform.SeverityError, "ReservationReferences", "", msg)
		return outInvalid
	}
	if m := leftProfile.Find(raw); m != nil {
		p.issue(transform.SeverityError, "", "", "placeholder "+string(m)+" left in the body; not posted")
		return outInvalid
	}
	send, err := p.withTokens(raw)
	if err != nil {
		p.issue(transform.SeverityError, "", "", err.Error())
		return outInvalid
	}

	// Inventory items (extra bed, crib) are checked against OPERA's availability under one
	// run-wide lock held through the create, so the next reservation sees this one's items
	// counted; a short item makes the reservation wait (decisions.md 2026-10-26).
	if needs, start, end := transform.ItemNeeds(body); len(needs) > 0 && p.locks != nil {
		defer p.locks.lock(itemsLock)()
		short, err := p.shortItems(ctx, needs, start, end)
		if err != nil {
			p.issue(transform.SeverityError, "RoomStay/InventoryItems", "", "item availability: "+err.Error()+"; not posted, checked again on the next run")
			return outFailed
		}
		if len(short) > 0 {
			return p.waitForItems(ctx, hash, short)
		}
	}

	j, err := st.Enqueue(ctx, store.EntityReservation, p.rid, store.StepCreate, p.src.file, hash)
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
	// The link job is made before the create, so a crash right after it cannot leave a
	// reservation outside its block with nothing to link it.
	if err := p.enqueueBlockLink(ctx, later, hash); err != nil {
		p.issue(transform.SeverityError, "", "", err.Error())
		return outFailed
	}
	// A joining leg created without its block (shareWithoutBlock, phase 38a test B6): its
	// share job is opened now, so the block link, which runs before the shares, waits for it.
	if transform.ShareLeavesBlock(p.src.res, p.opt.Reservation) != "" {
		if _, err := st.Enqueue(ctx, store.EntityReservation, p.rid, store.StepCombineShare, p.src.file, hash); err != nil {
			p.issue(transform.SeverityError, "", "", err.Error())
			return outFailed
		}
	}
	// The version is the body with its placeholders, never the request with tokens or card numbers.
	o := p.create(ctx, j, raw, send, versionSeed(p.src.file, raw, p.src.res.Label))
	if o == outMatched && p.opt.UpdateChanged && !p.cancelling() {
		created, _, err := st.Get(ctx, store.EntityReservation, p.rid, store.StepCreate)
		if err != nil {
			p.issue(transform.SeverityError, "", "", err.Error())
			return outFailed
		}
		p.later, p.linkHash = later, hash
		o = keepMatched(p.matchUpdate(ctx, created, raw, hash))
	}
	return o
}

// matchUpdate (phase 59h): a reservation found in OPERA Cloud by its PMSID is compared with this
// export (raw, its transformed body) and updated when it differs; see updateMatched.
func (p *resPoster) matchUpdate(ctx context.Context, created store.Job, raw []byte, hash string) outcome {
	c := change{
		entity: store.EntityReservation, srcID: p.rid, file: p.src.file, fileHash: hash,
		label: "reservation", created: created, issue: p.issue, oxiLabel: p.src.res.Label, raw: raw,
	}
	var compare compareFunc
	c.update, c.gate, compare = p.reservationUpdateCompare(raw)
	o := updateMatched(ctx, p.opt, c, compare)
	p.opt.Log("reservation %s: found by %s as %s, compared: %s", p.rid, PMSID, created.DstID, outcomeName(o))
	return o
}

// compareMatched compares a reservation matched in an earlier run whose version is not recorded
// yet (matchOpen) with its unchanged export, as the match does (phase 59h).
func (p *resPoster) compareMatched(ctx context.Context, st *store.Store, created store.Job, hash string) outcome {
	if _, past := transform.ReservationPast(p.src.res, p.opt.Reservation); past {
		return outSkipped
	}
	if o, wait := p.waitForProfiles(ctx, st, hash); wait {
		return o
	}
	body, ps, later := p.build(ctx, st)
	raw, err := json.Marshal(body)
	if body == nil || transform.HasErrors(ps) || err != nil {
		return outSkipped // invalid now: not compared, as a re-send (phase 47)
	}
	p.later, p.linkHash = later, hash
	return p.matchUpdate(ctx, created, raw, hash)
}

// retryFailedLink tries a failed block link again when the export changed, to the block of this
// export (phase 59c: never the block of the export the job was made from); an export without a
// block, or whose block is not migrated, closes the job as not needed.
func (p *resPoster) retryFailedLink(ctx context.Context, hash string) {
	st := p.opt.Store
	l, ok, err := st.Get(ctx, store.EntityReservation, p.rid, store.StepBlockLink)
	if err != nil || !ok || l.Status != store.Failed {
		return
	}
	old, _, _ := strings.Cut(l.FileHash, "|")
	code := transform.BlockCodeOf(p.src.res)
	if _, skipped := p.opt.Reservation.SkippedBlocks[code]; code != "" && !skipped {
		if _, err := st.Enqueue(ctx, store.EntityReservation, p.rid, store.StepBlockLink, p.src.file, code+"|"+hash); err != nil {
			p.issue(transform.SeverityError, blockLinkField, code, err.Error())
		}
		return
	}
	if _, err := closeLink(ctx, st, l, p.dstID); err != nil {
		p.issue(transform.SeverityError, blockLinkField, old, err.Error())
		return
	}
	p.issue(transform.SeverityWarning, blockLinkField, old, "failed block link to "+old+" closed, not needed: the new export has no migrated block")
}

// waitOnMain leaves the create job of a joining share leg waiting on its main leg: no request
// is sent, the file stays Pending, and the next run creates it once the main leg is done.
func (p *resPoster) waitOnMain(ctx context.Context, main, hash, problem string) outcome {
	st := p.opt.Store
	j, err := st.Enqueue(ctx, store.EntityReservation, p.rid, store.StepCreate, p.src.file, hash)
	if err == nil && (j.Status == store.Pending || j.Status == store.Waiting) {
		_, err = st.Wait(ctx, j, []string{waitsFor(main)})
	}
	if err != nil {
		p.issue(transform.SeverityError, "", "", err.Error())
		return outFailed
	}
	p.issue(transform.SeverityPending, shareField, main, problem)
	return outWaiting
}

// build transforms the reservation for this run: profile, block and package IDs come from the
// store; later names the blocks not in the cloud yet (linked after their post).
func (p *resPoster) build(ctx context.Context, st *store.Store) (*transform.ReservationBody, []transform.Problem, []string) {
	later := withShareBlock(missingBlocks(ctx, p.src.res, nil, p.opt.Reservation.SkippedBlocks, st), p.src.res, p.opt.Reservation)
	ropt := p.opt.Reservation
	ropt.ProfileID, ropt.BlockID = profileID(st), laterBlockID(st, later)
	ropt.Package = packageLookup(st)
	body, ps := transform.Reservation(p.src.res, ropt)
	p.ageNotes, p.built = transform.ChildAgeNotes(ps), true
	return body, ps, later
}

// saveAgeNotes keeps the child ages adjusted or assumed of the version just created or updated
// in OPERA Cloud with the reservation's jobs (store.SetChildAgeNotes), so Step 6 Verify lists
// them after any later post. A reservation skipped, matched or not sent keeps the notes it has.
func (p *resPoster) saveAgeNotes(ctx context.Context) {
	if !p.built || (p.out.profile != outCreated && p.out.profile != outUpdated) {
		return
	}
	if err := p.opt.Store.SetChildAgeNotes(ctx, p.rid, p.src.file, p.ageNotes); err != nil {
		p.issue(transform.SeverityWarning, "", "", "child ages adjusted or assumed not kept for Step 6 Verify: "+err.Error())
	}
}

// saveShareLeg records the V5 share partners of the reservation and whether it carries a rate
// amount (store.SetShareLeg), whatever the combineShares setting is: the old tool's share
// columns come from them (phase 18a). A reservation set aside to UPDATE or not migrated (stay
// over) keeps what it has; every other outcome, a failed create too, follows this export, as the
// old tool marks a share leg whatever its status.
func (p *resPoster) saveShareLeg(ctx context.Context) {
	if p.out.profile == outChanged || p.out.profile == outPast {
		return
	}
	p.recordShareLeg(ctx)
}

// recordShareLeg is saveShareLeg without the outcome rule; the share step calls it for the legs
// it combined (phase 18k), so a leg set aside to UPDATE (in house) is still marked as shared.
func (p *resPoster) recordShareLeg(ctx context.Context) {
	sh, _ := transform.Share(p.src.res)
	if err := p.opt.Store.SetShareLeg(ctx, p.rid, p.v5Partners(), sh.Rated); err != nil {
		p.issue(transform.SeverityWarning, shareField, "", "share legs not kept for store export-legacy: "+err.Error())
	}
}

// changed: the reservation is in the cloud and its export changed (phase 19), or it is sent
// again unchanged (setting resendUnchangedRecords, phase 47). The new version is transformed;
// an invalid one is reported and not sent.
func (p *resPoster) changed(ctx context.Context, st *store.Store, created store.Job, hash string) outcome {
	c := change{
		entity: store.EntityReservation, srcID: p.rid, file: p.src.file, fileHash: hash,
		label: "reservation", created: created, issue: p.issue, oxiLabel: p.src.res.Label,
	}
	c.update, c.gate = p.reservationUpdate()
	if p.opt.UpdateChanged && created.FileHash == hash {
		// A re-send: a stay that is over or a version invalid now is not sent again and stays
		// skipped, without the "export changed" warnings.
		if _, past := transform.ReservationPast(p.src.res, p.opt.Reservation); past {
			return outSkipped
		}
		if o, wait := p.waitForProfiles(ctx, st, hash); wait {
			return o
		}
		body, ps, later := p.build(ctx, st)
		raw, err := json.Marshal(body)
		if body == nil || transform.HasErrors(ps) || err != nil {
			return outSkipped
		}
		p.later, p.linkHash = later, hash
		c.raw, p.resend = raw, true
		return updateChanged(ctx, p.opt, c)
	}
	if p.opt.UpdateChanged {
		if departure, past := transform.ReservationPast(p.src.res, p.opt.Reservation); past {
			p.issue(transform.SeverityWarning, "RoomStay/TimeSpan/startTime", "", "export changed since the reservation was posted (cloud ID "+created.DstID+
				"); it is not updated (the V5 stay departs "+departure+", on or before the business date): the file goes to UPDATE")
			return outChanged
		}
		if o, wait := p.waitForProfiles(ctx, st, hash); wait {
			return o
		}
		body, ps, later := p.build(ctx, st)
		p.later, p.linkHash = later, hash
		if body == nil || transform.HasErrors(ps) {
			for _, pr := range ps {
				p.issue(pr.Severity, pr.Field, pr.Code, pr.Problem)
			}
			p.issue(transform.SeverityWarning, "", "", "export changed since the reservation was posted (cloud ID "+created.DstID+"); the new version is invalid, not updated")
			return outInvalid // not skipped: the new version is not in OPERA Cloud, the file stays Pending (phase 21a)
		}
		raw, err := json.Marshal(body)
		if err != nil {
			p.issue(transform.SeverityError, "", "", err.Error())
			return outFailed
		}
		c.raw = raw
		// The same version already in OPERA Cloud is a re-send too (phase 47).
		sent := versionSent(ctx, st, store.EntityReservation, p.rid, bodyHash(raw))
		p.resend = p.opt.ResendUnchanged && sent
		if sent && !p.resend {
			// Nothing is sent (this version is in OPERA Cloud), yet the block link still follows
			// the export (phase 59c): a reservation posted without block A whose export now has
			// no block, or a block not ready, has the same body, and its old link must not fire.
			if err := p.followExportBlock(ctx); err != nil {
				p.issue(transform.SeverityError, blockLinkField, "", "block link: "+err.Error())
				return outFailed
			}
		}
	}
	return updateChanged(ctx, p.opt, c)
}

// waitForProfiles (phase 59e, docs/update-consistency-review.md U7): the update of a reservation
// in OPERA Cloud whose export names a profile without a cloud ID (a new guest, company, agent,
// contact or routing payee) is not built or sent: its update job waits on those profiles, as the
// create does, and the next run sends it once they are in OPERA Cloud. Nothing is read from OPERA
// Cloud. wait is false when every profile is there; an update job left waiting by an earlier run
// is then made pending again, so it no longer names profiles that are done.
func (p *resPoster) waitForProfiles(ctx context.Context, st *store.Store, hash string) (outcome, bool) {
	missing := missingProfiles(ctx, p.src.res, nil, st)
	if len(missing) == 0 {
		if u, ok, err := st.Get(ctx, store.EntityReservation, p.rid, store.StepUpdate); err == nil && ok && u.Status == store.Waiting {
			if _, err := st.Release(ctx, u); err != nil {
				p.issue(transform.SeverityError, "", "", err.Error())
				return outFailed, true
			}
		}
		return outNone, false
	}
	// The block link follows this export as the update would make it follow (phase 59c): before
	// 59e the update did so, then failed on the profile placeholder.
	p.later = withShareBlock(missingBlocks(ctx, p.src.res, nil, p.opt.Reservation.SkippedBlocks, st), p.src.res, p.opt.Reservation)
	p.linkHash = hash
	if err := p.followExportBlock(ctx); err != nil {
		p.issue(transform.SeverityError, blockLinkField, "", "block link: "+err.Error())
		return outFailed, true
	}
	// The body version is known only once the profiles have cloud IDs, so the job holds the
	// export's file hash until then (never equal to a body hash, so never taken as a version
	// sent). The label is recorded: this newer export waits, an older one must not be sent
	// meanwhile (store.Label). An inflight job (an earlier version's lost answer) stays inflight.
	j, err := st.Requeue(ctx, store.EntityReservation, p.rid, store.StepUpdate, p.src.file, hash, p.src.res.Label)
	if err == nil && (j.Status == store.Pending || j.Status == store.Waiting) {
		_, err = st.Wait(ctx, j, missing)
	}
	if err != nil {
		p.issue(transform.SeverityError, "", "", err.Error())
		return outFailed, true
	}
	p.issue(transform.SeverityPending, "", "", "update waits for profile(s) without a cloud ID: "+strings.Join(missing, ", ")+"; sent once they are in OPERA Cloud")
	return outWaiting, true
}

// versionSent reports whether version h of a record is recorded as sent (its StepUpdate done).
func versionSent(ctx context.Context, st *store.Store, entity, srcID, h string) bool {
	u, ok, err := st.Get(ctx, entity, srcID, store.StepUpdate)
	return err == nil && ok && u.Status == store.Done && u.FileHash == h
}

// guestV5 is the V5 ID of the reservation's guest profile: the first GUEST, else the first
// CONTACT (phase 37k), as in transform. It is only the lock key: a group or company standing in
// for the guest (27a, 51) gives "", so those posts share one lock, which also keeps two posting
// masters of one company apart.
func guestV5(r *oxi.Reservation) string {
	for _, typ := range []string{"GUEST", "CONTACT"} {
		for _, rp := range r.ResProfiles {
			if rp.Profile != nil && strings.EqualFold(strings.TrimSpace(rp.Profile.ProfileType), typ) {
				return strings.TrimSpace(rp.Profile.ResortProfileID)
			}
		}
	}
	return ""
}

// isLocked reports a definite answer that only means "locked, try again" (ohip.Locked, shared
// with the update and utility posts since phase 55).
func isLocked(err error) bool { return ohip.Locked(err) }

var (
	leftProfile     = regexp.MustCompile(`\{\{(profile|block):[^}]*\}\}`)
	leftPlaceholder = regexp.MustCompile(`\{\{[^}]*\}\}`)
)

// otherPMSID tells whether the body carries a PMSID reference at all (hasPMSID failed, so it is
// another reservation's).
func otherPMSID(b *transform.ReservationBody) bool {
	for _, r := range b.Reservations.Reservation {
		for _, e := range r.ExternalReferences {
			if strings.EqualFold(e.IDContext, PMSID) {
				return true
			}
		}
	}
	return false
}

func hasPMSID(b *transform.ReservationBody, rid string) bool {
	for _, r := range b.Reservations.Reservation {
		for _, e := range r.ExternalReferences {
			if strings.EqualFold(e.IDContext, PMSID) && e.ID == rid {
				return true
			}
		}
	}
	return false
}

// withTokens swaps every card placeholder for its provider token, and every card-number
// placeholder for its number (setting postCardNumbers). The result is only ever handed to the
// HTTP call; the values are remembered so error texts can be cleaned.
func (p *resPoster) withTokens(raw []byte) ([]byte, error) {
	out, missing := p.swap(raw, transform.TokenPlaceholderPattern, p.opt.Token)
	if missing != "" {
		return nil, fmt.Errorf("no token for the card ending %s; not posted", missing)
	}
	out, missing = p.swap(out, transform.CardPlaceholderPattern, p.opt.CardNumber)
	if missing != "" {
		return nil, fmt.Errorf("no card number for the card ending %s; not posted", missing)
	}
	return out, nil
}

// swap replaces each match of a placeholder pattern (groups: reservation ID, last 4) with
// the value lookup gives; missing names the last 4 of a card it could not fill.
func (p *resPoster) swap(raw []byte, pattern *regexp.Regexp, lookup TokenFunc) ([]byte, string) {
	var missing string
	out := pattern.ReplaceAllFunc(raw, func(m []byte) []byte {
		sub := pattern.FindSubmatch(m)
		var v string
		ok := false
		if lookup != nil {
			v, ok = lookup(string(sub[1]), string(sub[2]))
		}
		if !ok || v == "" {
			missing = string(sub[2])
			return m
		}
		p.tokens = append(p.tokens, v)
		q, _ := json.Marshal(v)
		return q[1 : len(q)-1] // inside the quotes of the placeholder string
	})
	return out, missing
}

// create runs search-then-create (PMSID) until the outcome is known or the verify budget is
// spent, as for profiles: a lost answer is verified, never re-sent blindly.
// seed is the version recorded with the cloud ID when the reservation is ours (created now, or
// found after a lost answer). raw is the body as built (card placeholders), kept by the audit
// copy; body is the one sent (tokens swapped in).
func (p *resPoster) create(ctx context.Context, j store.Job, raw, body []byte, seed *store.VersionSeed) outcome {
	if !p.opt.take(ctx, p.src.file) {
		return outNotSent // post --limit used up, or stopped: the next run sends it
	}
	st := p.opt.Store
	var err error
	// unsure: a create of this run got no answer (timeout, 5xx). OPERA may store it late, so
	// the remaining tries only search; a second create could leave an orphan (phase 32k, H1).
	// A definite "locked" answer stored nothing and leaves it false: that create is sent again.
	unsure := false
	for try := 0; ; try++ {
		if j, err = st.Begin(ctx, j); err != nil {
			p.issue(transform.SeverityError, "", "", err.Error())
			return outFailed
		}
		found, err := p.opt.Cloud.FindReservations(ctx, PMSID, p.rid)
		if err != nil {
			return p.unknown(ctx, j, "duplicate check: "+err.Error())
		}
		switch len(found) {
		case 0:
		case 1:
			if try > 0 {
				// Our own create, whose answer was lost: its version is the body sent.
				if _, err := st.DoneSeed(ctx, j, found[0], seed); err != nil {
					p.issue(transform.SeverityError, "", "", err.Error())
					return outFailed
				}
				p.dstID = found[0]
				return outCreated
			}
			// Found before any create of this run: marked matched, so its compare (phase 59h)
			// is tried again until its version is recorded.
			if _, err := st.DoneMatch(ctx, j, found[0]); err != nil {
				p.issue(transform.SeverityError, "", "", err.Error())
				return outFailed
			}
			p.dstID = found[0]
			return outMatched
		default:
			return p.fail(ctx, j, fmt.Sprintf("%d cloud reservations carry %s %s (%s); not posted", len(found), PMSID, p.rid, strings.Join(found, ", ")))
		}

		if !unsure {
			id, err := p.opt.Cloud.CreateReservation(ohip.WithAuditBody(ctx, raw), body)
			switch {
			case err == nil:
				if _, err := st.DoneSeed(ctx, j, id, seed); err != nil {
					p.issue(transform.SeverityError, "", "", err.Error())
					return outFailed
				}
				p.dstID = id
				// 201 on the first try; a create sent again after "locked" is not clean.
				p.clean = try == 0
				return outCreated
			case ohip.Definite(err) && !(isLocked(err) && try < len(p.opt.VerifyDelays)):
				return p.fail(ctx, j, err.Error())
			}
			locked := isLocked(err)
			if j, err = st.Unknown(ctx, j, p.scrub(err.Error())); err != nil {
				p.issue(transform.SeverityError, "", "", err.Error())
				return outFailed
			}
			unsure = !locked
		}
		if try >= len(p.opt.VerifyDelays) || !sleep(ctx, p.opt.VerifyDelays[try]) {
			p.issue(transform.SeverityError, "", "", "create outcome unknown ("+j.LastError+"); verified on the next run")
			return outUnfinished
		}
	}
}

func (p *resPoster) fail(ctx context.Context, j store.Job, cause string) outcome {
	cause = p.scrub(cause)
	p.issue(transform.SeverityError, "", "", cause)
	if _, err := p.opt.Store.Fail(ctx, j, cause); err != nil {
		p.issue(transform.SeverityError, "", "", err.Error())
	}
	return outFailed
}

func (p *resPoster) unknown(ctx context.Context, j store.Job, cause string) outcome {
	cause = p.scrub(cause)
	p.issue(transform.SeverityError, "", "", cause+"; verified on the next run")
	if _, err := p.opt.Store.Unknown(ctx, j, cause); err != nil {
		p.issue(transform.SeverityError, "", "", err.Error())
	}
	return outUnfinished
}
