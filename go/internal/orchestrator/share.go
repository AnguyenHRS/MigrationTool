package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"strings"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// ShareCounts are the share outcomes of a run (one per pair of legs). Fields are in sorted
// key order.
type ShareCounts struct {
	Created  int `json:"created"`
	Existing int `json:"existing"` // already combined (this or an earlier run)
	Failed   int `json:"failed"`
	Invalid  int `json:"invalid"` // the share codes do not form a pair with a known main leg
	// PartnerOver: the other leg's stay is over (not migrated), so this leg is posted alone
	// with its V5 amounts and not combined (phase 18c).
	PartnerOver int `json:"partnerOver"`
	Unfinished  int `json:"unfinished"`
	Waiting     int `json:"waiting"` // a leg has no cloud ID yet, or is not in the export
}

const shareField = "RoomStay/mfshareCode"

// sharePair is two V5 legs that name each other in mfshareCode; main is the rated leg. A share
// of N legs is N-1 pairs with the same main leg (phase 18j). A leg
// that is not in the run (phase 21b: posted by an earlier run, or not in OPERA Cloud yet) has
// its V5 ID only, no source.
type sharePair struct {
	main, join reservationSource
	mainID     string // V5 reservation IDs
	joinID     string
	room       string // V5 room of the share ("" when no leg of the run has one)
	// bothRated: both legs carry a V5 amount (a Split or Full share, phase 18d); after the
	// combine each leg's amounts are read back and compared with what its create sent.
	bothRated bool
}

// here gives the leg of the pair that is in the run (the joining leg when both are), its V5
// ID and the other leg's: the share job and its problems carry this leg's file.
func (pr sharePair) here() (src reservationSource, rid, other string) {
	if pr.join.res != nil {
		return pr.join, pr.joinID, pr.mainID
	}
	return pr.main, pr.mainID, pr.joinID
}

// files lists the files of the legs that are in the run.
func (pr sharePair) files() []string {
	var out []string
	for _, s := range []reservationSource{pr.join, pr.main} {
		if s.res != nil {
			out = append(out, s.file)
		}
	}
	return out
}

// shareSet is what pairShares finds among the run's reservations.
type shareSet struct {
	pairs  []sharePair
	issues []Issue
	counts ShareCounts
	// keepRoom: legs created with their room although unrated: every main leg (a HOUSE main
	// leg carries no amount either), and legs that will not be combined.
	keepRoom map[string]bool
	// waitMain: joining legs that are not created (phase 21b): their main leg is not in the
	// run and not in OPERA Cloud yet. V5 ID of the leg -> V5 ID of its main leg.
	waitMain map[string]string
}

// reservationInCloud tells whether a V5 reservation is done in the job store. A store that
// cannot be read answers no: the leg then waits, and nothing is combined on a guess.
func reservationInCloud(ctx context.Context, st *store.Store) func(string) bool {
	return func(rid string) bool {
		done, err := isDone(ctx, st, store.EntityReservation, rid)
		return err == nil && done
	}
}

// waitMainProblem is the warning of a joining leg that is not created yet (phase 21b).
func waitMainProblem(main string) string {
	return "waits for its main leg " + main + ", which is not in this export and not in OPERA Cloud yet: not created"
}

// pairShares finds the share pairs among the run's reservations (decisions.md 2026-10-16).
// Legs that do not form a clean pair are reported and counted, never guessed. A leg whose
// stay is over (departure on or before the business date) is never posted: its partner is posted
// alone (phase 18c), and its own problems are not reported (decisions.md 2026-10-25). A sharer
// built from an in-house share message pairs with the main leg it came from (phase 18f); that
// main leg's mfshareCode is a share number, so it is not read.
//
// A partner that is not among srcs (phase 21b, shares across batches) still forms a pair: this
// leg gives the roles (rate SHARE without an amount = joins, anything else = main; an unrated
// HOUSE leg is main as in a full pair). inCloud tells whether a V5 reservation is done in the
// job store (nil: none is). A joining leg whose main leg is not in OPERA Cloud yet, and that
// is not there itself, is not created (waitMain); every other pair goes to the share step,
// which combines it or leaves a waiting job.
func pairShares(srcs []reservationSource, ropt transform.ReservationOptions, inCloud func(rid string) bool) shareSet {
	if inCloud == nil {
		inCloud = func(string) bool { return false }
	}
	type leg struct {
		src       reservationSource
		sh        transform.ShareLeg
		departure string
		past      bool
	}
	legs := map[string]leg{}
	var ids []string
	hosts := map[string]bool{} // main legs of embedded sharers
	for _, s := range srcs {
		if s.embeddedIn != "" {
			hosts[s.embeddedIn] = true
		}
	}
	for _, s := range srcs {
		if sh, ok := transform.Share(s.res); ok {
			rid := strings.TrimSpace(s.res.ReservationID)
			dep, past := transform.ReservationPast(s.res, ropt)
			legs[rid] = leg{s, sh, dep, past}
			ids = append(ids, rid)
		}
	}
	sort.Strings(ids)
	out := shareSet{keepRoom: map[string]bool{}, waitMain: map[string]string{}}
	c := &out.counts
	report := func(l leg, rid, severity, problem string) {
		out.issues = append(out.issues, Issue{Code: l.src.res.RoomStays[0].ShareCode, Entity: store.EntityReservation,
			Field: shareField, File: l.src.file, Problem: problem, Severity: severity, SrcID: rid})
	}
	// Shares of three or more legs (phase 18j): a leg that names several others. Each group is
	// taken once, from its lowest leg in the run, and its legs skip the pair rules below.
	grouped := map[string]bool{}
	for _, rid := range ids {
		a := legs[rid]
		if grouped[rid] || hosts[rid] || len(a.sh.Partners) < 2 {
			continue
		}
		grouped[rid] = true
		if slices.Contains(a.sh.Partners, rid) {
			if !a.past {
				report(a, rid, transform.SeverityError, "share code names the reservation itself; not combined")
				c.Invalid++
			}
			continue
		}
		members := append([]string{rid}, a.sh.Partners...)
		sort.Strings(members)
		var run, missing []string // members in the run (stay over or not), and the others
		for _, m := range members {
			if _, ok := legs[m]; ok && !hosts[m] {
				grouped[m] = true
				run = append(run, m)
			} else {
				missing = append(missing, m)
			}
		}
		var live []string
		agree := true
		for _, m := range run {
			l := legs[m]
			if !l.past {
				live = append(live, m)
			}
			named := append([]string{m}, l.sh.Partners...)
			sort.Strings(named)
			agree = agree && slices.Equal(named, members)
		}
		if len(live) == 0 {
			continue // every leg's stay is over: nothing is migrated
		}
		first := legs[live[0]]
		invalid := func(problem string) {
			report(first, live[0], transform.SeverityError, problem)
			c.Invalid++
		}
		if !agree {
			invalid("share of " + strings.Join(members, ", ") + ": the legs do not name the same reservations; not combined")
			continue
		}
		// The main leg, as for a pair: the only leg with an amount; with no amount at all (a
		// HOUSE or complimentary share), the only leg whose rate code is not a share rate.
		var rated, own []string
		for _, m := range run {
			switch l := legs[m]; {
			case l.sh.Rated:
				rated = append(rated, m)
			case !l.sh.ShareRate:
				own = append(own, m)
			}
		}
		main := ""
		switch {
		case len(rated) > 1:
			invalid("share of " + strings.Join(members, ", ") + ": " + strings.Join(rated, ", ") +
				" each carry a rate (a Split or Full share, not supported); not combined")
			continue
		case len(rated) == 1:
			main = rated[0]
		case len(own) > 1:
			invalid("share of " + strings.Join(members, ", ") + ": no leg carries a rate and " + strings.Join(own, ", ") +
				" each have a rate code of their own: the main leg is unknown; not combined")
			continue
		case len(own) == 1:
			main = own[0]
		case len(missing) == 0:
			invalid("share of " + strings.Join(members, ", ") + ": every leg has a share rate code: the main leg is unknown; not combined")
			continue
		case len(missing) > 1:
			invalid("share of " + strings.Join(members, ", ") + ": the main leg is one of " + strings.Join(missing, ", ") +
				", which are not in this export; not combined")
			continue
		}
		if main == "" {
			// Every leg in the run joins and one leg is not in the run: that is the main leg
			// (phase 21b). A joining leg is created only once the main leg is in OPERA Cloud.
			main = missing[0]
			for _, m := range live {
				if inCloud(main) || inCloud(m) {
					out.pairs = append(out.pairs, sharePair{join: legs[m].src, mainID: main, joinID: m, room: legs[m].sh.Room})
				} else {
					out.waitMain[m] = main
					c.Waiting++
				}
			}
			continue
		}
		if ml := legs[main]; ml.past {
			// Phase 18c: the main leg is not migrated, so each other leg is posted alone.
			for _, m := range live {
				report(legs[m], m, transform.SeverityWarning, "share main leg "+main+"'s stay is over (departs "+ml.departure+
					"): posted alone with its V5 amounts, not combined")
				c.PartnerOver++
				out.keepRoom[m] = true
			}
			continue
		}
		room, differ := legs[main].sh.Room, false
		var held []string
		for _, m := range live {
			r := legs[m].sh.Room
			if r == "" {
				continue
			}
			held = append(held, r+" on "+m)
			if room == "" {
				room = r
			}
			differ = differ || !strings.EqualFold(r, room)
		}
		if differ {
			invalid("share legs hold different rooms (" + strings.Join(held, ", ") + "); not combined")
			for _, m := range live {
				out.keepRoom[m] = true
			}
			continue
		}
		for _, m := range live {
			if m != main {
				out.pairs = append(out.pairs, sharePair{main: legs[main].src, join: legs[m].src, mainID: main, joinID: m, room: room})
			}
		}
		// A leg that is not in the run joins once it is posted (a waiting job until then).
		for _, m := range missing {
			out.pairs = append(out.pairs, sharePair{main: legs[main].src, mainID: main, joinID: m, room: room})
		}
	}
	for _, rid := range ids {
		a := legs[rid]
		if a.past || hosts[rid] || grouped[rid] {
			continue // not migrated, paired from its sharers, or a leg of a group; a posted partner reports the share
		}
		p, ok := legs[a.sh.Partner]
		embedded := a.src.embeddedIn != "" && a.src.embeddedIn == a.sh.Partner
		switch {
		case a.sh.Partner == rid:
			report(a, rid, transform.SeverityError, "share code names the reservation itself; not combined")
			c.Invalid++
		case !ok && (a.sh.Rated || !a.sh.ShareRate):
			out.pairs = append(out.pairs, sharePair{main: a.src, mainID: rid, joinID: a.sh.Partner, room: a.sh.Room})
		case !ok && (inCloud(a.sh.Partner) || inCloud(rid)):
			out.pairs = append(out.pairs, sharePair{join: a.src, mainID: a.sh.Partner, joinID: rid, room: a.sh.Room})
		case !ok:
			out.waitMain[rid] = a.sh.Partner // reported by the create that is held back
			c.Waiting++
		case !embedded && p.sh.Partner != rid:
			// A chain (A->B, B->C) may be a share of three; no export shows one yet.
			report(a, rid, transform.SeverityError, "share partner "+a.sh.Partner+" names "+p.sh.Partner+shareChainMark)
			c.Invalid++
		case p.past:
			report(a, rid, transform.SeverityWarning, "share partner "+a.sh.Partner+"'s stay is over (departs "+p.departure+
				"): posted alone with its V5 amounts, not combined")
			c.PartnerOver++
			out.keepRoom[rid] = true
		case !embedded && rid > a.sh.Partner:
			// The pair is handled once, from its lower ID.
		case a.sh.Room != "" && p.sh.Room != "" && !strings.EqualFold(a.sh.Room, p.sh.Room):
			report(a, rid, transform.SeverityError, "share legs hold different rooms ("+a.sh.Room+" here, "+p.sh.Room+
				" on "+a.sh.Partner+"); not combined")
			c.Invalid++
			out.keepRoom[rid], out.keepRoom[a.sh.Partner] = true, true
		case embedded:
			// The main leg is the message the sharer came from, whatever its rate (HOUSE, 0).
			out.pairs = append(out.pairs, sharePair{main: p.src, join: a.src, mainID: a.sh.Partner, joinID: rid, room: firstRoom(p.sh, a.sh)})
		case a.sh.Rated == p.sh.Rated && !a.sh.Rated && a.sh.ShareRate != p.sh.ShareRate:
			// Neither leg carries an amount (a HOUSE main leg): the SHARE leg joins.
			if p.sh.ShareRate {
				out.pairs = append(out.pairs, sharePair{main: a.src, join: p.src, mainID: rid, joinID: a.sh.Partner, room: firstRoom(a.sh, p.sh)})
			} else {
				out.pairs = append(out.pairs, sharePair{main: p.src, join: a.src, mainID: a.sh.Partner, joinID: rid, room: firstRoom(p.sh, a.sh)})
			}
		case a.sh.Rated && p.sh.Rated:
			// Phase 18d: a V5 Split or Full share. The export does not say which (only the
			// amounts differ), and it need not: each leg is created with its own V5 amounts as a
			// fixed rate, and the combine keeps them (UAT HRSSG 2026-11-30: Entire on two fixed-
			// rate legs is stored as Full, each leg's amounts unchanged). The lower V5 ID is the
			// main leg (rid, as the higher one is skipped above).
			report(a, rid, transform.SeverityWarning, "both share legs carry a rate (with "+a.sh.Partner+
				", V5 Split or Full): combined, each leg keeps its own V5 amounts; OPERA Cloud shows the share as Full")
			out.pairs = append(out.pairs, sharePair{main: a.src, join: p.src, mainID: rid, joinID: a.sh.Partner, room: firstRoom(a.sh, p.sh), bothRated: true})
		case a.sh.Rated == p.sh.Rated:
			report(a, rid, transform.SeverityError, "neither share leg carries a rate (with "+a.sh.Partner+"): the main leg is unknown; not combined")
			c.Invalid++
		case a.sh.Rated:
			out.pairs = append(out.pairs, sharePair{main: a.src, join: p.src, mainID: rid, joinID: a.sh.Partner, room: firstRoom(a.sh, p.sh)})
		default:
			out.pairs = append(out.pairs, sharePair{main: p.src, join: a.src, mainID: a.sh.Partner, joinID: rid, room: firstRoom(p.sh, a.sh)})
		}
	}
	for _, pr := range out.pairs {
		out.keepRoom[pr.mainID] = true
	}
	return out
}

func firstRoom(main, join transform.ShareLeg) string {
	if main.Room != "" {
		return main.Room
	}
	return join.Room
}

// combineShares joins each pair's joining leg to its main leg once both are posted, then puts
// both legs in the V5 room (phase 18b). The shares of the main leg are read first (a lost
// answer or a re-run never combines twice) and read back after a success, as for routing. The
// job belongs to the joining leg. srcs include the legs whose stay is over (phase 18c). The
// pairs in joined (sharePairKey) were joined in the reservation pool this run (phase 38b): they are
// left out, so nothing is sent or counted twice.
func combineShares(ctx context.Context, srcs []reservationSource, hashes *fileHashes, opt PostOptions, joined map[string]bool) (ShareCounts, []Issue) {
	set := pairShares(srcs, opt.Reservation, reservationInCloud(ctx, opt.Store))
	set.pairs = slices.DeleteFunc(set.pairs, func(pr sharePair) bool { return joined[sharePairKey(pr.mainID, pr.joinID)] })
	counts, issues := set.counts, set.issues
	results := make([]jobResult, len(set.pairs))
	// The legs of one share join their main leg one after the other (phase 18j): two combines
	// on the same reservation at once would meet OPERA's lock. Shares run side by side.
	byMain := map[string][]int{}
	var mains []string
	for i, pr := range set.pairs {
		if _, ok := byMain[pr.mainID]; !ok {
			mains = append(mains, pr.mainID)
		}
		byMain[pr.mainID] = append(byMain[pr.mainID], i)
	}
	// A share whose task panics (phase 32b) leaves its legs unfinished, not "created".
	for i := range results {
		results[i] = unfinishedResult()
	}
	runPool(ctx, opt.Workers, len(mains), func(ctx context.Context, g int) {
		for _, i := range byMain[mains[g]] {
			src, _, _ := set.pairs[i].here()
			results[i] = combinePair(ctx, set.pairs[i], hashes.of(src.file), opt)
		}
	})
	for _, r := range results {
		issues = append(issues, r.problems...)
		counts.add(r.profile)
	}
	return counts, issues
}

// plus adds the counts of o.
func (c *ShareCounts) plus(o ShareCounts) {
	c.Created += o.Created
	c.Existing += o.Existing
	c.Failed += o.Failed
	c.Invalid += o.Invalid
	c.PartnerOver += o.PartnerOver
	c.Unfinished += o.Unfinished
	c.Waiting += o.Waiting
}

func (c *ShareCounts) add(o outcome) {
	switch o {
	case outCreated:
		c.Created++
	case outMatched, outSkipped:
		c.Existing++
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

func combinePair(ctx context.Context, pr sharePair, hash string, opt PostOptions) jobResult {
	ctx = store.WithJob(ctx, store.EntityReservation, pr.joinID, store.StepCombineShare)
	st := opt.Store
	// The job is the joining leg's; with one leg in the run it carries that leg's file.
	src, rid, other := pr.here()
	file := src.file
	p := &resPoster{opt: opt, src: src, rid: rid}
	issue := func(severity, problem string) {
		p.issue(severity, shareField, other, problem)
	}
	o := func() outcome {
		// A join done once and broken since (phase 18k): V5 shares the legs again, so the job
		// is open again; first, so that a wait or a room error keeps the file open too.
		// rejoin lets the joining leg leave the room it held on its own.
		rejoin := false
		if j, ok, err := st.Get(ctx, store.EntityReservation, pr.joinID, store.StepCombineShare); err != nil {
			issue(transform.SeverityError, err.Error())
			return outFailed
		} else if ok && j.Mark == store.MarkShareBroken {
			rejoin = true
			if j.ShareBroken() {
				if _, err := st.Reopen(ctx, j, "share broken in OPERA Cloud; V5 shares the legs again"); err != nil {
					issue(transform.SeverityError, err.Error())
					return outFailed
				}
			}
		}
		var room string // cloud room both legs end up in ("" = none in V5)
		if pr.room != "" {
			r, ps := transform.ShareRoom(pr.room, opt.Reservation)
			if transform.HasErrors(ps) {
				cause := ""
				for _, q := range ps {
					p.issue(q.Severity, q.Field, q.Code, q.Problem+"; share not combined")
					if cause == "" && q.Severity == transform.SeverityError {
						cause = q.Problem + "; share not combined"
					}
				}
				// A failed job (phase 21a): the join is open until the room can be mapped.
				if err := rejectStep(ctx, st, pr.joinID, store.StepCombineShare, file, hash, cause); err != nil {
					issue(transform.SeverityError, err.Error())
					return outFailed
				}
				return outInvalid
			}
			room = r
		}
		mainCloud, okMain, err := st.DstID(ctx, store.EntityReservation, pr.mainID)
		if err != nil {
			issue(transform.SeverityError, err.Error())
			return outFailed
		}
		joinCloud, okJoin, err := st.DstID(ctx, store.EntityReservation, pr.joinID)
		if err != nil {
			issue(transform.SeverityError, err.Error())
			return outFailed
		}
		if !okMain || !okJoin {
			// A waiting job (phase 21a): both legs' files stay Pending until the join is done.
			var on []string
			if !okMain {
				on = append(on, waitsFor(pr.mainID))
			}
			if !okJoin {
				on = append(on, waitsFor(pr.joinID))
			}
			if err := parkStep(ctx, st, pr.joinID, store.StepCombineShare, file, hash, on...); err != nil {
				issue(transform.SeverityError, err.Error())
				return outFailed
			}
			issue(transform.SeverityPending, "share with "+other+" waits until both legs are posted")
			return outWaiting
		}
		j, err := startStep(ctx, st, pr.joinID, store.StepCombineShare, file, hash)
		if err != nil {
			issue(transform.SeverityError, err.Error())
			return outFailed
		}
		switch j.Status {
		case store.Done:
			return outSkipped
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
			if _, err := st.Done(ctx, j, mainCloud); err != nil {
				issue(transform.SeverityError, err.Error())
				return outFailed
			}
			return o
		}

		// inRoom puts a leg in the share's room unless it holds it already (the combine may
		// do that); it reads the leg first and back after, as the check-in does.
		inRoom := func(cloudID string) (outcome, bool) {
			if room == "" {
				return 0, true
			}
			stay, err := opt.Cloud.GetReservationStay(ctx, cloudID)
			if err != nil {
				return unknown("share room: read reservation " + cloudID + ": " + err.Error()), false
			}
			past := false
			switch {
			case strings.EqualFold(stay.Room, room):
				return 0, true
			case stay.Room != "" && rejoin && cloudID == joinCloud:
				// The joining leg of a share combined again holds the room it had on its own
				// (user, 2026-11-17): moved to the share room past the rotation and sleep
				// checks, as a leg that leaves a share.
				past = true
				issue(transform.SeverityWarning, "cloud reservation "+cloudID+" moved from room "+stay.Room+" to the share room "+room+" (share combined again)")
			case stay.Room != "":
				return fail("cloud reservation " + cloudID + " holds room " + stay.Room + ", V5 share room " + room), false
			}
			raw, err := json.Marshal(transform.AssignRoomBody(opt.Reservation.HotelID, cloudID, room, past, opt.ForceAssignRoom))
			if err != nil {
				return fail(err.Error()), false
			}
			switch err := opt.Cloud.AssignRoom(ctx, cloudID, raw); {
			case err == nil:
			case ohip.Definite(err) && !isLocked(err):
				return fail("share room " + room + ": " + err.Error()), false
			default:
				return unknown("share room " + room + ": " + err.Error()), false
			}
			if opt.ForceAssignRoom {
				issue(transform.SeverityWarning, transform.ForceAssignWarning(room)+" (cloud reservation "+cloudID+")")
			}
			if stay, err = opt.Cloud.GetReservationStay(ctx, cloudID); err != nil {
				return unknown("share room: read reservation " + cloudID + ": " + err.Error()), false
			}
			if !strings.EqualFold(stay.Room, room) {
				return fail("room assignment accepted by OHIP but reservation " + cloudID + " holds room " + stay.Room), false
			}
			return 0, true
		}
		// The job is done only once both legs hold the room; the main leg first (it was
		// created with the room, so normally this is only a read).
		rooms := func(o outcome) outcome {
			for _, id := range []string{mainCloud, joinCloud} {
				if failed, ok := inRoom(id); !ok {
					return failed
				}
			}
			return done(o)
		}

		if pr.main.res == nil {
			// The main leg was posted by an earlier run (phase 21b): the share's room is the
			// one it holds in OPERA Cloud. A joining leg with another V5 room is not combined.
			stay, err := opt.Cloud.GetReservationStay(ctx, mainCloud)
			if err != nil {
				return unknown("share room: read reservation " + mainCloud + ": " + err.Error())
			}
			switch {
			case stay.Room == "":
			case room != "" && !strings.EqualFold(stay.Room, room):
				return fail("share legs hold different rooms (" + room + " here, " + stay.Room + " on cloud reservation " + mainCloud +
					" of " + pr.mainID + "); not combined")
			default:
				room = stay.Room
			}
		}

		have, err := opt.Cloud.ReservationShares(ctx, mainCloud)
		if err != nil {
			return unknown("shares: read reservation " + mainCloud + ": " + err.Error())
		}
		if slices.Contains(have, joinCloud) {
			return rooms(outMatched)
		}
		raw, err := json.Marshal(transform.CombineShare(opt.Reservation.HotelID, joinCloud))
		if err != nil {
			return fail(err.Error())
		}
		err = opt.Cloud.CombineShares(ctx, mainCloud, raw)
		switch {
		case err == nil:
		case ohip.Definite(err) && !isLocked(err):
			return fail(err.Error())
		default:
			return unknown(err.Error())
		}
		// A 2xx is not proof (UAT answered success to routing it did not store): read it back.
		if have, err = opt.Cloud.ReservationShares(ctx, mainCloud); err != nil {
			return unknown("shares: read reservation " + mainCloud + ": " + err.Error())
		}
		if !slices.Contains(have, joinCloud) {
			return fail("share accepted by OHIP but reservation " + joinCloud + " is not a sharer of " + mainCloud)
		}
		o := rooms(outCreated)
		if pr.bothRated && o == outCreated {
			sharedAmounts(ctx, pr, mainCloud, joinCloud, opt, issue)
		}
		return o
	}()
	// The legs of a share combined in this run follow the export in the share columns (phase
	// 18k, user 2026-11-17): a leg whose update was not sent (in house) is shared again too.
	if o == outCreated || o == outMatched {
		for _, leg := range []struct {
			src reservationSource
			rid string
		}{{pr.main, pr.mainID}, {pr.join, pr.joinID}} {
			if leg.src.res != nil {
				lp := &resPoster{opt: opt, src: leg.src, rid: leg.rid}
				lp.recordShareLeg(ctx)
				p.out.problems = append(p.out.problems, lp.out.problems...)
			}
		}
	}
	opt.Log("reservation %s: share with %s %s", pr.joinID, pr.mainID, outcomeName(o))
	p.out.profile = o
	return p.out
}

// sharedAmounts reads back, after the combine of a share whose legs both carry a rate (phase
// 18d), each leg's nightly amounts and compares them with what its create sent. OPERA keeps them
// (UAT HRSSG 2026-11-30); a leg that now holds others is a warning naming it and the nights,
// never a failure: the share itself is done. Legs not in the run are not compared.
func sharedAmounts(ctx context.Context, pr sharePair, mainCloud, joinCloud string, opt PostOptions, issue func(severity, problem string)) {
	st := opt.Store
	ropt := opt.Reservation
	ropt.ProfileID, ropt.BlockID = profileID(st), blockID(st)
	ropt.Package = packageLookup(st)
	for _, leg := range []struct {
		src          reservationSource
		rid, cloudID string
	}{{pr.main, pr.mainID, mainCloud}, {pr.join, pr.joinID, joinCloud}} {
		if leg.src.res == nil {
			continue
		}
		body, ps := transform.Reservation(leg.src.res, ropt) // its problems are reported by the create
		if body == nil || transform.HasErrors(ps) {
			continue
		}
		want := transform.NightAmounts(body)
		raw, err := opt.Cloud.ReservationForUpdate(ctx, leg.cloudID)
		if err != nil {
			issue(transform.SeverityWarning, "share amounts not read back: reservation "+leg.cloudID+" of "+leg.rid+": "+err.Error())
			continue
		}
		cloud, err := transform.ParseCloudReservation(raw)
		if err != nil {
			issue(transform.SeverityWarning, "share amounts not read back: reservation "+leg.cloudID+" of "+leg.rid+": "+err.Error())
			continue
		}
		var diff []string
		for _, d := range slices.Sorted(maps.Keys(want)) {
			if got := cloud.Nights[d].Amount; math.Abs(got-want[d]) > 0.005 {
				diff = append(diff, fmt.Sprintf("%s %v (sent %v)", d, got, want[d]))
			}
		}
		if len(diff) > 0 {
			issue(transform.SeverityWarning, "after the share, reservation "+leg.cloudID+" of "+leg.rid+
				" holds other amounts than V5: "+strings.Join(diff, ", "))
		}
	}
}

// shareChainMark ends the problem of a share whose partner names a third reservation (a share
// of 3+ legs, out of scope in 18f).
const shareChainMark = ", not this reservation; not combined"

// ShareWaits lists, for validate, the joining share legs the post will not create yet (phase
// 21b): combine shares is on (ShareRoomless), and the main leg is not in the files and not
// done in the job store (nil: nothing posted yet).
func ShareWaits(ctx context.Context, in []ReservationFile, ropt transform.ReservationOptions, st *store.Store) []Issue {
	if !ropt.ShareRoomless {
		return nil
	}
	srcs := make([]reservationSource, len(in))
	for i, f := range in {
		srcs[i] = reservationSource{file: f.Path, res: f.Reservation}
	}
	kept, _ := prepareReservations(srcs, ropt.SharerOwnPMSID)
	wait := pairShares(kept, ropt, reservationInCloud(ctx, st)).waitMain
	var out []Issue
	for _, s := range kept {
		rid := strings.TrimSpace(s.res.ReservationID)
		if main, ok := wait[rid]; ok {
			out = append(out, Issue{Code: main, Entity: store.EntityReservation, Field: shareField, File: s.file,
				Problem: waitMainProblem(main), Severity: transform.SeverityPending, SrcID: rid})
		}
	}
	return out
}

// ShareKeepRoom gives, for pre-flight (phase 25a), what the post sets as ShareKeepsRoom: true for
// the V5 IDs of legs created with their room (main legs, legs that will not be combined).
func ShareKeepRoom(ctx context.Context, in []ReservationFile, ropt transform.ReservationOptions, st *store.Store) func(string) bool {
	srcs := make([]reservationSource, len(in))
	for i, f := range in {
		srcs[i] = reservationSource{file: f.Path, res: f.Reservation}
	}
	kept, _ := prepareReservations(srcs, ropt.SharerOwnPMSID)
	keep := pairShares(kept, ropt, reservationInCloud(ctx, st)).keepRoom
	return func(rid string) bool { return keep[rid] }
}

// IsShareChain tells whether an issue reports a leg of a share of 3+ legs, left out of the
// combine on purpose; Step 6 Verify lists those apart (phase 20h).
func IsShareChain(i Issue) bool {
	return i.Entity == store.EntityReservation && i.Field == shareField && strings.HasSuffix(i.Problem, shareChainMark)
}
