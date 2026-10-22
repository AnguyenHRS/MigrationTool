package orchestrator

import (
	"context"
	"encoding/json"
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
// (decisions.md 2026-10-22). OPERA Cloud checks a guest in on the arrival day only; other
// in-house reservations stay Reserved and are reported for the hotel.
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
		switch {
		case transform.HasErrors(ps):
			counts.Invalid++
		case stay.Arrival != opt.Reservation.BusinessDate:
			report(transform.SeverityWarning, checkInField, stay.Arrival, "in-house, but the arrival "+stay.Arrival+" is not the business date "+opt.Reservation.BusinessDate+": not checked in (check it in by hand in OPERA Cloud)")
			counts.OtherDate++
		default:
			jobs = append(jobs, job{s, rid, stay})
		}
	}
	results := make([]jobResult, len(jobs))
	runPool(ctx, opt.Workers, len(jobs), func(ctx context.Context, i int) {
		results[i] = checkIn(ctx, jobs[i].src, jobs[i].rid, jobs[i].stay, hashes.of(jobs[i].src.file), opt)
	})
	for _, r := range results {
		issues = append(issues, r.problems...)
		counts.add(r.profile)
	}
	return counts, issues
}

// checkIn reads the cloud reservation first (a lost answer or a re-run never checks in
// twice), assigns the V5 room when the reservation has none, checks it in and reads the
// status back.
func checkIn(ctx context.Context, src reservationSource, rid string, stay transform.CheckInStay, hash string, opt PostOptions) jobResult {
	st := opt.Store
	p := &resPoster{opt: opt, src: src, rid: rid}
	issue := func(severity, problem string) {
		p.issue(severity, checkInField, stay.Room, problem)
	}
	o := func() outcome {
		cloudID, ok, err := st.DstID(ctx, store.EntityReservation, rid)
		if err != nil {
			issue(transform.SeverityError, err.Error())
			return outFailed
		}
		if !ok {
			issue(transform.SeverityWarning, "check-in waits until the reservation is posted")
			return outWaiting
		}
		j, err := st.Enqueue(ctx, store.EntityReservation, rid, store.StepCheckIn, src.file, hash)
		if err != nil {
			issue(transform.SeverityError, err.Error())
			return outFailed
		}
		switch j.Status {
		case store.Done:
			return outSkipped
		case store.Failed:
			issue(transform.SeverityError, "check-in failed in an earlier run: "+j.LastError+" (fix the export or the room in OPERA Cloud, then change the export to try again)")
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
			case ohip.Definite(err) && !strings.Contains(err.Error(), recordLocked):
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
			raw, err := json.Marshal(transform.RoomAssignment(opt.Reservation.HotelID, stay.Room))
			if err != nil {
				return fail(err.Error())
			}
			if o, ok := send(opt.Cloud.AssignRoom(ctx, cloudID, raw)); !ok {
				return o
			}
		case !strings.EqualFold(have.Room, stay.Room):
			return fail("cloud reservation " + cloudID + " holds room " + have.Room + ", V5 room " + stay.Room + ": not checked in")
		}
		raw, err := json.Marshal(transform.CheckInBody(stay.Room))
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
		return done(outCreated)
	}()
	opt.Log("reservation %s: check-in %s", rid, outcomeName(o))
	p.out.profile = o
	return p.out
}
