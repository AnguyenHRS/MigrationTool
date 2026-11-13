package orchestrator

import (
	"context"
	"encoding/json"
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
	Invalid  int `json:"invalid"` // the share codes do not form a pair with one rated leg
	// PartnerOver: the other leg's stay is over (not migrated), so this leg is posted alone
	// with its V5 amounts and not combined (phase 18c).
	PartnerOver int `json:"partnerOver"`
	Unfinished  int `json:"unfinished"`
	Waiting     int `json:"waiting"` // a leg has no cloud ID yet, or is not in the export
}

const shareField = "RoomStay/mfshareCode"

// sharePair is two V5 legs that name each other in mfshareCode; main is the rated leg.
type sharePair struct {
	main, join reservationSource
	mainID     string // V5 reservation IDs
	joinID     string
	room       string // V5 room of the share ("" when neither leg has one)
}

// shareSet is what pairShares finds among the run's reservations.
type shareSet struct {
	pairs  []sharePair
	issues []Issue
	counts ShareCounts
	// keepRoom: legs created with their room although unrated: every main leg (a HOUSE main
	// leg carries no amount either), and legs that will not be combined.
	keepRoom map[string]bool
}

// pairShares finds the share pairs among the run's reservations (decisions.md 2026-10-16).
// Legs that do not form a clean pair are reported and counted, never guessed. A leg whose
// stay is over (departure on or before the business date) is never posted: its partner is posted
// alone (phase 18c), and its own problems are not reported (decisions.md 2026-10-25). A sharer
// built from an in-house share message pairs with the main leg it came from (phase 18f); that
// main leg's mfshareCode is a share number, so it is not read.
func pairShares(srcs []reservationSource, ropt transform.ReservationOptions) shareSet {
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
	out := shareSet{keepRoom: map[string]bool{}}
	c := &out.counts
	report := func(l leg, rid, severity, problem string) {
		out.issues = append(out.issues, Issue{Code: l.src.res.RoomStays[0].ShareCode, Entity: store.EntityReservation,
			Field: shareField, File: l.src.file, Problem: problem, Severity: severity, SrcID: rid})
	}
	for _, rid := range ids {
		a := legs[rid]
		if a.past || hosts[rid] {
			continue // not migrated, or paired from its sharers; a posted partner reports the share
		}
		p, ok := legs[a.sh.Partner]
		embedded := a.src.embeddedIn != "" && a.src.embeddedIn == a.sh.Partner
		switch {
		case a.sh.Partner == rid:
			report(a, rid, transform.SeverityError, "share code names the reservation itself; not combined")
			c.Invalid++
		case !ok:
			report(a, rid, transform.SeverityWarning, "share partner "+a.sh.Partner+" is not in this export; not combined")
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
		case a.sh.Rated == p.sh.Rated:
			msg := "both share legs carry a rate"
			if !a.sh.Rated {
				msg = "neither share leg carries a rate"
			}
			report(a, rid, transform.SeverityError, msg+" (with "+a.sh.Partner+"): the main leg is unknown; not combined")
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
// job belongs to the joining leg. srcs include the legs whose stay is over (phase 18c).
func combineShares(ctx context.Context, srcs []reservationSource, hashes *fileHashes, opt PostOptions) (ShareCounts, []Issue) {
	set := pairShares(srcs, opt.Reservation)
	counts, issues := set.counts, set.issues
	results := make([]jobResult, len(set.pairs))
	runPool(ctx, opt.Workers, len(set.pairs), func(ctx context.Context, i int) {
		results[i] = combinePair(ctx, set.pairs[i], hashes.of(set.pairs[i].join.file), opt)
	})
	for _, r := range results {
		issues = append(issues, r.problems...)
		counts.add(r.profile)
	}
	return counts, issues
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
	p := &resPoster{opt: opt, src: pr.join, rid: pr.joinID}
	issue := func(severity, problem string) {
		p.issue(severity, shareField, pr.mainID, problem)
	}
	o := func() outcome {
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
				if err := rejectStep(ctx, st, pr.joinID, store.StepCombineShare, pr.join.file, hash, cause); err != nil {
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
			if err := parkStep(ctx, st, pr.joinID, store.StepCombineShare, pr.join.file, hash, on...); err != nil {
				issue(transform.SeverityError, err.Error())
				return outFailed
			}
			issue(transform.SeverityWarning, "share with "+pr.mainID+" waits until both legs are posted")
			return outWaiting
		}
		j, err := startStep(ctx, st, pr.joinID, store.StepCombineShare, pr.join.file, hash)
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
			switch {
			case strings.EqualFold(stay.Room, room):
				return 0, true
			case stay.Room != "":
				return fail("cloud reservation " + cloudID + " holds room " + stay.Room + ", V5 share room " + room), false
			}
			raw, err := json.Marshal(transform.RoomAssignment(opt.Reservation.HotelID, room))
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
		return rooms(outCreated)
	}()
	opt.Log("reservation %s: share with %s %s", pr.joinID, pr.mainID, outcomeName(o))
	p.out.profile = o
	return p.out
}

// shareChainMark ends the problem of a share whose partner names a third reservation (a share
// of 3+ legs, out of scope in 18f).
const shareChainMark = ", not this reservation; not combined"

// IsShareChain tells whether an issue reports a leg of a share of 3+ legs, left out of the
// combine on purpose; Step 6 Verify lists those apart (phase 20h).
func IsShareChain(i Issue) bool {
	return i.Entity == store.EntityReservation && i.Field == shareField && strings.HasSuffix(i.Problem, shareChainMark)
}
