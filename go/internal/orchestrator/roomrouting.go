package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// RoomRoutingCounts are the outcomes of the room-routing post-phase (phase 17l), one per
// reservation that routes to another. Fields are in sorted key order.
type RoomRoutingCounts struct {
	Created    int `json:"created"`
	Existing   int `json:"existing"` // already routed (this or an earlier run)
	Failed     int `json:"failed"`
	Unfinished int `json:"unfinished"`
	Waiting    int `json:"waiting"` // the reservation or a target has no cloud ID yet
}

func (c *RoomRoutingCounts) add(o outcome) {
	switch o {
	case outCreated:
		c.Created++
	case outMatched, outSkipped:
		c.Existing++
	case outFailed, outInvalid:
		c.Failed++
	case outUnfinished:
		c.Unfinished++
	case outWaiting:
		c.Waiting++
	}
}

const roomRoutingField = "RouteToReservations"

// roomRoutings routes the billing codes of the run's reservations to other reservations, after
// every reservation is created: the target (a group master, say) may come later in the run. A
// reservation whose target has no cloud ID yet waits for a later post. Routings into one target
// run one at a time, since OPERA locks the target while it changes ("being changed by another
// user").
func roomRoutings(ctx context.Context, srcs []reservationSource, hashes *fileHashes, locks *keyedLocks, opt PostOptions) (RoomRoutingCounts, []Issue) {
	var counts RoomRoutingCounts
	type job struct {
		src  reservationSource
		rid  string
		reqs []transform.RoomRoutingRequest
	}
	ropt := storeLookups(opt)
	var jobs []job
	for _, s := range srcs {
		reqs := roomRoutingRequests(s, ropt) // the same rule as neededSteps
		if len(reqs) == 0 {
			continue
		}
		jobs = append(jobs, job{s, strings.TrimSpace(s.res.ReservationID), reqs})
	}
	results := make([]jobResult, len(jobs))
	runJobPool(ctx, opt.Workers, results, func(ctx context.Context, i int) {
		results[i] = roomRoute(ctx, jobs[i].src, jobs[i].rid, jobs[i].reqs, hashes.of(jobs[i].src.file), locks, opt)
	})
	var issues []Issue
	for _, r := range results {
		issues = append(issues, r.problems...)
		counts.add(r.profile)
	}
	return counts, issues
}

// roomRoute reads the reservation's routing first, so a lost answer or a re-run never routes
// twice, puts each missing room routing with the target's cloud ID and guest profile (read from
// the target), and reads the routing back: a 2xx is not proof.
func roomRoute(ctx context.Context, src reservationSource, rid string, reqs []transform.RoomRoutingRequest, hash string, locks *keyedLocks, opt PostOptions) jobResult {
	ctx = store.WithJob(ctx, store.EntityReservation, rid, store.StepRoomRouting)
	st := opt.Store
	p := &resPoster{opt: opt, src: src, rid: rid}
	issue := func(severity, code, problem string) { p.issue(severity, roomRoutingField, code, problem) }
	// wait parks the step as a waiting job (phase 21a): the file stays Pending and the store
	// tells what the routing waits for.
	wait := func(on, code, problem string) outcome {
		if err := parkStep(ctx, st, rid, store.StepRoomRouting, src.file, hash, waitsFor(on)); err != nil {
			issue(transform.SeverityError, code, err.Error())
			return outFailed
		}
		issue(transform.SeverityPending, code, problem)
		return outWaiting
	}
	o := func() outcome {
		if done, err := isStepDone(ctx, st, rid, store.StepRoomRouting); err != nil {
			issue(transform.SeverityError, "", err.Error())
			return outFailed
		} else if done {
			return outSkipped
		}
		dst, ok, err := st.DstID(ctx, store.EntityReservation, rid)
		if err != nil {
			issue(transform.SeverityError, "", err.Error())
			return outFailed
		}
		if !ok {
			return wait(rid, "", "routing to another reservation waits until this reservation is posted")
		}
		targets := make([]string, len(reqs)) // cloud IDs of the targets
		for i, rq := range reqs {
			id, ok, err := st.DstID(ctx, store.EntityReservation, rq.Target)
			if err != nil {
				issue(transform.SeverityError, rq.Target, err.Error())
				return outFailed
			}
			if !ok {
				return wait(rq.Target, rq.Target, "routing to reservation "+rq.Target+" waits until it is posted (it must be in this or a later export)")
			}
			targets[i] = id
		}
		j, err := startStep(ctx, st, rid, store.StepRoomRouting, src.file, hash)
		if err != nil {
			issue(transform.SeverityError, "", err.Error())
			return outFailed
		}
		if j.Status == store.Done {
			return outSkipped
		}
		if j, err = st.Begin(ctx, j); err != nil {
			issue(transform.SeverityError, "", err.Error())
			return outFailed
		}
		unknown := func(cause string) outcome {
			cause = p.scrub(cause)
			issue(transform.SeverityError, "", cause+"; checked on the next run")
			if _, err := st.Unknown(ctx, j, cause); err != nil {
				issue(transform.SeverityError, "", err.Error())
			}
			return outUnfinished
		}
		fail := func(cause string) outcome {
			cause = p.scrub(cause)
			issue(transform.SeverityError, "", cause)
			if _, err := st.Fail(ctx, j, cause); err != nil {
				issue(transform.SeverityError, "", err.Error())
			}
			return outFailed
		}
		have, err := opt.Cloud.ReservationRouting(ctx, dst)
		if err != nil {
			return unknown("room routing: read reservation " + dst + ": " + err.Error())
		}
		posted := 0
		for i, rq := range reqs {
			if slices.Contains(have, ohip.RoutedFolio{ToReservation: targets[i]}) {
				continue
			}
			target, err := opt.Cloud.GetReservationStay(ctx, targets[i])
			if err != nil {
				return unknown("room routing: read target reservation " + targets[i] + ": " + err.Error())
			}
			if target.Guest == "" {
				return fail("target reservation " + targets[i] + " (V5 " + rq.Target + ") has no guest profile to route to")
			}
			rq.Criteria.ReservationID.ID = dst
			rq.Criteria.Room.ReservationNameID.ID = targets[i]
			rq.Criteria.Room.GuestNameID.ID = target.Guest
			raw, err := json.Marshal(rq)
			if err != nil {
				return fail(err.Error())
			}
			if m := leftPlaceholder.Find(raw); m != nil {
				return unknown("room routing: placeholder " + string(m) + " left in the request")
			}
			unlock := locks.lock("reservation|" + targets[i])
			err = opt.Cloud.CreateRouting(ctx, dst, raw)
			unlock()
			switch {
			case err == nil:
				posted++
			case ohip.Definite(err) && !isLocked(err):
				return fail(err.Error())
			default:
				// Lost answer or record locked: the next run reads the routing before posting.
				return unknown(err.Error())
			}
		}
		if posted > 0 {
			if have, err = opt.Cloud.ReservationRouting(ctx, dst); err != nil {
				return unknown("room routing: read reservation " + dst + ": " + err.Error())
			}
			for i, rq := range reqs {
				if !slices.Contains(have, ohip.RoutedFolio{ToReservation: targets[i]}) {
					return fail("routing to reservation " + targets[i] + " (V5 " + rq.Target + ") was accepted by OHIP but is not on reservation " + dst)
				}
			}
		}
		for i, rq := range reqs {
			if n := countOf(have, ohip.RoutedFolio{ToReservation: targets[i]}); n > 1 {
				issue(transform.SeverityWarning, rq.Target, fmt.Sprintf("routing to reservation %s (V5 %s) is on reservation %s %d times; remove the extra in OPERA Cloud", targets[i], rq.Target, dst, n))
			}
		}
		if _, err := st.Done(ctx, j, dst); err != nil {
			issue(transform.SeverityError, "", err.Error())
			return outFailed
		}
		if posted == 0 {
			return outMatched
		}
		return outCreated
	}()
	p.out.profile = o
	opt.Log("reservation %s: room routing %s", rid, outcomeName(o))
	return p.out
}
