package orchestrator

import (
	"context"
	"strings"

	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// neededStep is a step after the create that a reservation of the run needs (phase 21a): its
// file is Success only once the step's job is done. The job is (reservation, rid, step).
type neededStep struct {
	rid   string
	step  string
	file  string   // the job's file
	files []string // every file the step needs: both legs' files for a share join
	rids  []string // the V5 reservations the step works on
}

// roomRoutingRequests gives the room routings of a reservation, nil when it has none or its
// transform has errors (reported by the create). ropt carries the store's ID lookups.
func roomRoutingRequests(s reservationSource, ropt transform.ReservationOptions) []transform.RoomRoutingRequest {
	if len(s.res.RoomStays) == 0 || len(s.res.RoomStays[0].RouteToReservations) == 0 {
		return nil
	}
	body, ps := transform.Reservation(s.res, ropt)
	if body == nil || transform.HasErrors(ps) {
		return nil
	}
	return body.RoomRouting
}

// storeLookups adds the store's profile, block and package IDs to the reservation options.
func storeLookups(opt PostOptions) transform.ReservationOptions {
	ropt := opt.Reservation
	ropt.ProfileID, ropt.BlockID = profileID(opt.Store), blockID(opt.Store)
	ropt.Package = packageLookup(opt.Store)
	return ropt
}

// neededSteps lists the room routing, share join and check-in steps the run's reservations
// need, by the rules the post-phases select their work with. srcs are the reservations whose
// stay is not over; all includes those (a share pair is found among all). Steps left out on
// purpose (partner's stay over, a share of 3+ legs with several rated legs, neither leg rated, different rooms) form no
// pair and are not needed; block link and cancel are read from their jobs (notePostPhases).
func neededSteps(srcs, all []reservationSource, opt PostOptions) []neededStep {
	var out []neededStep
	ropt := storeLookups(opt)
	for _, s := range srcs {
		rid := strings.TrimSpace(s.res.ReservationID)
		if len(roomRoutingRequests(s, ropt)) > 0 {
			out = append(out, neededStep{rid: rid, step: store.StepRoomRouting, file: s.file, files: []string{s.file}, rids: []string{rid}})
		}
		if opt.CheckIn {
			if _, _, ok := transform.CheckIn(s.res, opt.Reservation); ok {
				out = append(out, neededStep{rid: rid, step: store.StepCheckIn, file: s.file, files: []string{s.file}, rids: []string{rid}})
			}
		}
	}
	if opt.CombineShares {
		// A leg posted by an earlier run, or not in OPERA Cloud yet, has no file here (phase 21b).
		for _, pr := range pairShares(all, opt.Reservation, reservationInCloud(context.Background(), opt.Store)).pairs {
			src, _, _ := pr.here()
			out = append(out, neededStep{rid: pr.joinID, step: store.StepCombineShare, file: src.file,
				files: pr.files(), rids: []string{pr.joinID, pr.mainID}})
		}
	}
	return out
}

// startStep gives the job of a step that can run now: a new or failed job is pending, a job
// parked by an earlier run is released. A done job comes back done.
func startStep(ctx context.Context, st *store.Store, rid, step, file, hash string) (store.Job, error) {
	j, err := st.Enqueue(ctx, store.EntityReservation, rid, step, file, hash)
	if err == nil && j.Status == store.Waiting {
		j, err = st.Release(ctx, j)
	}
	return j, err
}

// parkStep records a step that cannot run yet as a waiting job, so the store alone tells
// what is open (phase 21a, as the block link). A done or inflight job is left as it is.
func parkStep(ctx context.Context, st *store.Store, rid, step, file, hash string, on ...string) error {
	j, err := st.Enqueue(ctx, store.EntityReservation, rid, step, file, hash)
	if err == nil && (j.Status == store.Pending || j.Status == store.Waiting) {
		_, err = st.Wait(ctx, j, on)
	}
	return err
}

// rejectStep records a step that cannot be sent as it is (no room, a room that is not mapped)
// as a failed job with the reason; every run tries it again.
func rejectStep(ctx context.Context, st *store.Store, rid, step, file, hash, cause string) error {
	j, err := st.Enqueue(ctx, store.EntityReservation, rid, step, file, hash)
	if err == nil && (j.Status == store.Pending || j.Status == store.Waiting) {
		_, err = st.Reject(ctx, j, cause)
	}
	return err
}

// waitsFor names a reservation in a job's waiting_on, as "block:<code>" names a block.
func waitsFor(rid string) string { return "reservation:" + rid }

// parkNotStarted gives every needed step that has no job a pending one, after a Stop left the
// post-phases for the next run (decisions.md 2026-11-07): the step is open, and the next run
// takes the job as it is. A step of reservations that are not in OPERA Cloud yet gets none;
// their file is Pending by its create.
func parkNotStarted(ctx context.Context, steps []neededStep, hashes *fileHashes, opt PostOptions) error {
	st := opt.Store
	for _, n := range steps {
		if _, ok, err := st.Get(ctx, store.EntityReservation, n.rid, n.step); err != nil {
			return err
		} else if ok {
			continue
		}
		posted := false
		for _, rid := range n.rids {
			if _, ok, err := st.DstID(ctx, store.EntityReservation, rid); err != nil {
				return err
			} else if ok {
				posted = true
			}
		}
		if !posted {
			continue
		}
		if _, err := st.Enqueue(ctx, store.EntityReservation, n.rid, n.step, n.file, hashes.of(n.file)); err != nil {
			return err
		}
	}
	return nil
}
