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
	Created    int `json:"created"`
	Existing   int `json:"existing"` // already combined (this or an earlier run)
	Failed     int `json:"failed"`
	Invalid    int `json:"invalid"` // the share codes do not form a pair with one rated leg
	Unfinished int `json:"unfinished"`
	Waiting    int `json:"waiting"` // a leg has no cloud ID yet, or is not in the export
}

const shareField = "RoomStay/mfshareCode"

// sharePair is two V5 legs that name each other in mfshareCode; main is the rated leg.
type sharePair struct {
	main, join reservationSource
	mainID     string // V5 reservation IDs
	joinID     string
}

// pairShares finds the share pairs among the run's reservations (decisions.md 2026-10-16).
// Legs that do not form a clean pair are reported and counted, never guessed.
func pairShares(srcs []reservationSource) ([]sharePair, []Issue, ShareCounts) {
	type leg struct {
		src reservationSource
		sh  transform.ShareLeg
	}
	legs := map[string]leg{}
	var ids []string
	for _, s := range srcs {
		if sh, ok := transform.Share(s.res); ok {
			rid := strings.TrimSpace(s.res.ReservationID)
			legs[rid] = leg{s, sh}
			ids = append(ids, rid)
		}
	}
	sort.Strings(ids)
	var pairs []sharePair
	var issues []Issue
	var c ShareCounts
	report := func(l leg, rid, severity, problem string) {
		issues = append(issues, Issue{Code: l.src.res.RoomStays[0].ShareCode, Entity: store.EntityReservation,
			Field: shareField, File: l.src.file, Problem: problem, Severity: severity, SrcID: rid})
	}
	for _, rid := range ids {
		a := legs[rid]
		p, ok := legs[a.sh.Partner]
		switch {
		case a.sh.Partner == rid:
			report(a, rid, transform.SeverityError, "share code names the reservation itself; not combined")
			c.Invalid++
		case !ok:
			report(a, rid, transform.SeverityWarning, "share partner "+a.sh.Partner+" is not in this export; not combined")
			c.Waiting++
		case p.sh.Partner != rid:
			// A chain (A->B, B->C) may be a share of three; no export shows one yet.
			report(a, rid, transform.SeverityError, "share partner "+a.sh.Partner+" names "+p.sh.Partner+", not this reservation; not combined")
			c.Invalid++
		case rid > a.sh.Partner:
			// The pair is handled once, from its lower ID.
		case a.sh.Rated == p.sh.Rated:
			msg := "both share legs carry a rate"
			if !a.sh.Rated {
				msg = "neither share leg carries a rate"
			}
			report(a, rid, transform.SeverityError, msg+" (with "+a.sh.Partner+"): the main leg is unknown; not combined")
			c.Invalid++
		case a.sh.Rated:
			pairs = append(pairs, sharePair{main: a.src, join: p.src, mainID: rid, joinID: a.sh.Partner})
		default:
			pairs = append(pairs, sharePair{main: p.src, join: a.src, mainID: a.sh.Partner, joinID: rid})
		}
	}
	return pairs, issues, c
}

// combineShares joins each pair's joining leg to its main leg once both are posted. The
// shares of the main leg are read first (a lost answer or a re-run never combines twice) and
// read back after a success, as for routing. The job belongs to the joining leg.
func combineShares(ctx context.Context, srcs []reservationSource, hashes *fileHashes, opt PostOptions) (ShareCounts, []Issue) {
	pairs, issues, counts := pairShares(srcs)
	results := make([]jobResult, len(pairs))
	runPool(ctx, opt.Workers, len(pairs), func(ctx context.Context, i int) {
		results[i] = combinePair(ctx, pairs[i], hashes.of(pairs[i].join.file), opt)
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
	st := opt.Store
	p := &resPoster{opt: opt, src: pr.join, rid: pr.joinID}
	issue := func(severity, problem string) {
		p.issue(severity, shareField, pr.mainID, problem)
	}
	o := func() outcome {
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
			issue(transform.SeverityWarning, "share with "+pr.mainID+" waits until both legs are posted")
			return outWaiting
		}
		j, err := st.Enqueue(ctx, store.EntityReservation, pr.joinID, store.StepCombineShare, pr.join.file, hash)
		if err != nil {
			issue(transform.SeverityError, err.Error())
			return outFailed
		}
		switch j.Status {
		case store.Done:
			return outSkipped
		case store.Failed:
			issue(transform.SeverityError, "share failed in an earlier run: "+j.LastError+" (fix the export to try again)")
			return outFailed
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

		have, err := opt.Cloud.ReservationShares(ctx, mainCloud)
		if err != nil {
			return unknown("shares: read reservation " + mainCloud + ": " + err.Error())
		}
		if slices.Contains(have, joinCloud) {
			return done(outMatched)
		}
		raw, err := json.Marshal(transform.CombineShare(opt.Reservation.HotelID, joinCloud))
		if err != nil {
			return fail(err.Error())
		}
		err = opt.Cloud.CombineShares(ctx, mainCloud, raw)
		switch {
		case err == nil:
		case ohip.Definite(err) && !strings.Contains(err.Error(), recordLocked):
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
		return done(outCreated)
	}()
	opt.Log("reservation %s: share with %s %s", pr.joinID, pr.mainID, outcomeName(o))
	p.out.profile = o
	return p.out
}
