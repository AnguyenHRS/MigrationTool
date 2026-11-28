package orchestrator

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// CheckInCounts are the check-in outcomes of a run (one per in-house V5 reservation). Fields
// are in sorted key order.
type CheckInCounts struct {
	Created    int `json:"created"`
	Existing   int `json:"existing"` // already in house (this or an earlier run)
	Failed     int `json:"failed"`
	Invalid    int `json:"invalid"`   // no room, or the room cannot be mapped
	OtherDate  int `json:"otherDate"` // arrival is not the business date: not checked in
	Unfinished int `json:"unfinished"`
	Waiting    int `json:"waiting"` // the reservation has no cloud ID yet
}

const (
	checkInField  = "RoomStay/@reservationStatusType"
	statusInHouse = "InHouse"
)

func (c *CheckInCounts) add(o outcome) {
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

// checkIns checks in the run's in-house V5 reservations whose arrival is the business date
// (decisions.md 2026-10-22); one that arrived earlier was posted from the business date
// (2026-10-23). OPERA Cloud checks a guest in on the arrival day only; one arriving later
// stays Reserved and is reported for the hotel.
func checkIns(ctx context.Context, srcs []reservationSource, hashes *fileHashes, opt PostOptions) (CheckInCounts, []Issue) {
	var counts CheckInCounts
	var issues []Issue
	type job struct {
		src  reservationSource
		rid  string
		stay transform.CheckInStay
	}
	var jobs []job
	for _, s := range srcs {
		stay, ps, ok := transform.CheckIn(s.res, opt.Reservation)
		if !ok {
			continue
		}
		rid := strings.TrimSpace(s.res.ReservationID)
		report := func(severity, field, code, problem string) {
			issues = append(issues, Issue{Code: code, Entity: store.EntityReservation, Field: field, File: s.file, Problem: problem, Severity: severity, SrcID: rid})
		}
		for _, p := range ps {
			report(p.Severity, p.Field, p.Code, p.Problem)
		}
		// A check-in that is not sent is still open (phase 21a): its job says why, and the file
		// stays Pending. A check-in done by an earlier run stays done.
		var err error
		switch {
		case transform.HasErrors(ps):
			cause := ""
			for _, p := range ps {
				if p.Severity == transform.SeverityError {
					cause = p.Problem
					break
				}
			}
			err = rejectStep(ctx, opt.Store, rid, store.StepCheckIn, s.file, hashes.of(s.file), cause)
			counts.Invalid++
		case stay.Arrival != opt.Reservation.BusinessDate:
			err = parkStep(ctx, opt.Store, rid, store.StepCheckIn, s.file, hashes.of(s.file), "businessDate:"+stay.Arrival)
			report(transform.SeverityPending, checkInField, stay.Arrival, "in-house, but the arrival "+stay.Arrival+" is not the business date "+opt.Reservation.BusinessDate+": not checked in (check it in by hand in OPERA Cloud)")
			counts.OtherDate++
		default:
			jobs = append(jobs, job{s, rid, stay})
		}
		if err != nil {
			report(transform.SeverityError, checkInField, "", err.Error())
		}
	}
	// The legs of a share are in one room, and OPERA Cloud locks the share while one leg is
	// checked in ("being changed by user", OPERAWS-GEN01292; UAT probe 2026-10-31): the legs of
	// a room go one after the other, the main leg first; rooms still run in parallel.
	var rooms [][]int
	byRoom := map[string]int{}
	for i, j := range jobs {
		g, ok := byRoom[j.stay.Room]
		if !ok {
			g = len(rooms)
			byRoom[j.stay.Room] = g
			rooms = append(rooms, nil)
		}
		rooms[g] = append(rooms[g], i)
	}
	for _, g := range rooms {
		slices.SortStableFunc(g, func(a, b int) int { return mainLegFirst(jobs[a].src) - mainLegFirst(jobs[b].src) })
	}
	results := make([]jobResult, len(jobs))
	// A group whose task panics (phase 32b) leaves its records unfinished, not "created".
	for i := range results {
		results[i] = unfinishedResult()
	}
	runPool(ctx, opt.Workers, len(rooms), func(ctx context.Context, g int) {
		for _, i := range rooms[g] {
			results[i] = checkIn(ctx, jobs[i].src, jobs[i].rid, jobs[i].stay, hashes.of(jobs[i].src.file), opt)
		}
	})
	for _, r := range results {
		issues = append(issues, r.problems...)
		counts.add(r.profile)
	}
	return counts, issues
}

// mainLegFirst orders the legs of one room: the main leg (0) before the legs that join it (1):
// a sharer built from an in-house share message (phase 18f), or a two-file leg that carries no
// amount, at rate SHARE when neither leg has one (the combine rule, share.go).
func mainLegFirst(src reservationSource) int {
	if src.embeddedIn != "" {
		return 1
	}
	if leg, ok := transform.Share(src.res); ok && !leg.Rated && leg.ShareRate {
		return 1
	}
	return 0
}

// checkIn reads the cloud reservation first (a lost answer or a re-run never checks in
// twice), assigns the V5 room when the reservation has none, checks it in and reads the
// status back.
func checkIn(ctx context.Context, src reservationSource, rid string, stay transform.CheckInStay, hash string, opt PostOptions) jobResult {
	ctx = store.WithJob(ctx, store.EntityReservation, rid, store.StepCheckIn)
	st := opt.Store
	p := &resPoster{opt: opt, src: src, rid: rid}
	issue := func(severity, problem string) {
		p.issue(severity, checkInField, stay.Room, problem)
	}
	// wait parks the check-in as a waiting job (phase 21a): the file stays Pending and the
	// store tells what it waits for.
	wait := func(on, problem string) outcome {
		if err := parkStep(ctx, st, rid, store.StepCheckIn, src.file, hash, on); err != nil {
			issue(transform.SeverityError, err.Error())
			return outFailed
		}
		issue(transform.SeverityPending, problem)
		return outWaiting
	}
	o := func() outcome {
		cloudID, ok, err := st.DstID(ctx, store.EntityReservation, rid)
		if err != nil {
			issue(transform.SeverityError, err.Error())
			return outFailed
		}
		if !ok {
			return wait(waitsFor(rid), "check-in waits until the reservation is posted")
		}
		// A reservation whose export changed is checked in only with its new version in the
		// cloud (phase 19c): its update failed or its answer was lost in this run.
		if u, ok, err := st.Get(ctx, store.EntityReservation, rid, store.StepUpdate); err == nil && ok && u.Status != store.Done {
			return wait(store.StepUpdate, "check-in waits until the reservation update is done")
		}
		j, err := startStep(ctx, st, rid, store.StepCheckIn, src.file, hash)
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
			if _, err := st.Done(ctx, j, cloudID); err != nil {
				issue(transform.SeverityError, err.Error())
				return outFailed
			}
			return o
		}
		// send runs one call: a definite answer fails the job, anything else (timeout, 5xx,
		// record locked) leaves it for the next run, which reads the reservation first.
		send := func(err error) (outcome, bool) {
			switch {
			case err == nil:
				return 0, true
			case ohip.Definite(err) && !isLocked(err):
				return fail(err.Error()), false
			default:
				return unknown(err.Error()), false
			}
		}

		have, err := opt.Cloud.GetReservationStay(ctx, cloudID)
		if err != nil {
			return unknown("check-in: read reservation " + cloudID + ": " + err.Error())
		}
		if strings.EqualFold(have.Status, statusInHouse) {
			return done(outMatched)
		}
		switch {
		case have.Room == "":
			raw, err := json.Marshal(transform.AssignRoomBody(opt.Reservation.HotelID, cloudID, stay.Room, false, opt.ForceAssignRoom))
			if err != nil {
				return fail(err.Error())
			}
			if o, ok := send(opt.Cloud.AssignRoom(ctx, cloudID, raw)); !ok {
				return o
			}
			if opt.ForceAssignRoom {
				issue(transform.SeverityWarning, transform.ForceAssignWarning(stay.Room))
			}
		case !strings.EqualFold(have.Room, stay.Room):
			return fail("cloud reservation " + cloudID + " holds room " + have.Room + ", V5 room " + stay.Room + ": not checked in")
		}
		raw, err := json.Marshal(transform.CheckInBody(stay.Room, opt.CheckInIgnoreWarnings))
		if err != nil {
			return fail(err.Error())
		}
		if o, ok := send(opt.Cloud.CheckIn(ctx, cloudID, raw)); !ok {
			return o
		}
		// A 2xx is not proof (UAT answered success to routing it did not store): read it back.
		if have, err = opt.Cloud.GetReservationStay(ctx, cloudID); err != nil {
			return unknown("check-in: read reservation " + cloudID + ": " + err.Error())
		}
		if !strings.EqualFold(have.Status, statusInHouse) {
			return fail("check-in accepted by OHIP but reservation " + cloudID + " is " + have.Status)
		}
		if opt.CheckInIgnoreWarnings {
			issue(transform.SeverityWarning, "checked in with checkInIgnoreWarnings on: OPERA Cloud warnings (room status, payment) were not checked; review the reservation")
		}
		return done(outCreated)
	}()
	opt.Log("reservation %s: check-in %s", rid, outcomeName(o))
	p.out.profile = o
	return p.out
}
