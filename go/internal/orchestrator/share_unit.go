package orchestrator

import (
	"context"
	"strings"

	"oxi2ohip/internal/store"
)

// A share whose legs are all in the run is posted as one unit (phase 38b): the main leg first,
// then each joining leg only once the main leg is done, each joined at once. Posted side by
// side, a joining leg could take the last block room before its main leg (PDXSIN-UAT runs
// 20261125-171020 and 181814: the main legs were then refused "no more rooms … for Block").

// unitWaitProblem is the warning of a joining leg held back because its main leg, in the same
// run, is not done.
func unitWaitProblem(main string) string {
	return "waits for its main leg " + main + ", which is not created yet in this run (failed, refused, waiting or not sent): not created"
}

// shareUnits groups the indexes of rids (the run's reservations, in plan order) into the units
// the pool hands out: a main leg with the joining legs of its pairs whose both legs are in the
// run, every other reservation alone. A unit takes the place of its first member; inside it the
// main leg comes first, then its joining legs in pair order. pairOf gives the pair of each
// joining leg in a unit. A leg that is a main leg in one pair and a joining leg in another (no
// clean share) is left out of the units: the share post-phase handles it as before.
func shareUnits(rids []string, pairs []sharePair) (units [][]int, pairOf map[int]sharePair) {
	idx := make(map[string]int, len(rids))
	for i, r := range rids {
		idx[r] = i
	}
	type both struct {
		main, join int
		pr         sharePair
	}
	var full []both
	mains, joins := map[int]bool{}, map[int]bool{}
	for _, pr := range pairs {
		if pr.main.res == nil || pr.join.res == nil {
			continue
		}
		m, okM := idx[pr.mainID]
		j, okJ := idx[pr.joinID]
		if !okM || !okJ || m == j {
			continue
		}
		full = append(full, both{m, j, pr})
		mains[m], joins[j] = true, true
	}
	joinCount := map[int]int{} // a leg joining two main legs is no clean share: not grouped
	for _, b := range full {
		joinCount[b.join]++
	}
	byMain := map[int][]int{}
	mainOf := map[int]int{}
	pairOf = map[int]sharePair{}
	for _, b := range full {
		if joins[b.main] || mains[b.join] || joinCount[b.join] > 1 {
			continue
		}
		byMain[b.main] = append(byMain[b.main], b.join)
		mainOf[b.join] = b.main
		pairOf[b.join] = b.pr
	}
	placed := make([]bool, len(rids))
	for i := range rids {
		if placed[i] {
			continue
		}
		m := i
		if mm, ok := mainOf[i]; ok {
			m = mm
		}
		unit := append([]int{m}, byMain[m]...)
		for _, k := range unit {
			placed[k] = true
		}
		units = append(units, unit)
	}
	return units, pairOf
}

// unitOrder gives srcs in the order the post hands them out: each unit's legs together, main
// leg first (shareUnits).
func unitOrder(srcs []reservationSource, pairs []sharePair) []reservationSource {
	rids := make([]string, len(srcs))
	for i, s := range srcs {
		rids[i] = strings.TrimSpace(s.res.ReservationID)
	}
	units, _ := shareUnits(rids, pairs)
	out := make([]reservationSource, 0, len(srcs))
	for _, u := range units {
		for _, i := range u {
			out = append(out, srcs[i])
		}
	}
	return out
}

// combineNow tells whether the pair just posted in its unit is joined at once: not after a
// stop (the post-phases wait for the next run), only with both legs done, and not while a leg
// waits for its block link (a block not posted yet, or shareWithoutBlock): the block links run
// before the shares, so those stay with the share post-phase as before.
func combineNow(ctx context.Context, pr sharePair, opt PostOptions) bool {
	if opt.gate.stopped() {
		return false
	}
	inCloud := reservationInCloud(ctx, opt.Store)
	if !inCloud(pr.mainID) || !inCloud(pr.joinID) {
		return false
	}
	for _, rid := range []string{pr.mainID, pr.joinID} {
		j, ok, err := opt.Store.Get(ctx, store.EntityReservation, rid, store.StepBlockLink)
		if err != nil || (ok && j.Status != store.Done) {
			return false
		}
	}
	return true
}

// sharePairKey names a share pair in the set of pairs joined in the pool.
func sharePairKey(mainID, joinID string) string { return mainID + "|" + joinID }

// postUnit posts the legs of one unit in order into results (indexed like jobs; filled marks the
// slots written, for the panic hook) and joins each joining leg at once when combineNow allows.
// combined receives the share result of each pair joined here, at its joining leg's index.
func postUnit(ctx context.Context, unit []int, pairOf map[int]sharePair, srcs []reservationSource, rids []string,
	hashes *fileHashes, locks *keyedLocks, opt PostOptions, results []jobResult, filled []bool, combined []*jobResult) {
	inCloud := reservationInCloud(ctx, opt.Store)
	for k, i := range unit {
		src, rid := srcs[i], rids[i]
		pr, joining := pairOf[i]
		joining = joining && k > 0
		switch {
		case opt.closed(src.file):
			results[i] = notSentResult()
		case joining && results[unit[0]].profile == outNotSent:
			// The main leg was kept back by the limit or a stop: so is this leg, with no job.
			results[i] = notSentResult()
		default:
			waitOn := ""
			if joining && !inCloud(pr.mainID) {
				waitOn = pr.mainID
			}
			results[i] = postReservation(ctx, src, rid, hashes.of(src.file), locks, opt, waitOn)
		}
		filled[i] = true
		opt.event("reservation", rid, src.file, results[i], src.superseded...)
		if joining && combineNow(ctx, pr, opt) {
			here, _, _ := pr.here()
			r := combinePair(ctx, pr, hashes.of(here.file), opt)
			combined[i] = &r
		}
	}
}
