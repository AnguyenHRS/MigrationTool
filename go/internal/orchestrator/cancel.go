package orchestrator

import (
	"context"
	"encoding/json"
	"strings"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// CancelCounts are the cancellation outcomes of a run (one per V5 reservation cancelled in
// V5). Fields are in sorted key order.
type CancelCounts struct {
	Cancelled  int `json:"cancelled"`
	Existing   int `json:"existing"` // already cancelled (this or an earlier run)
	Failed     int `json:"failed"`
	Invalid    int `json:"invalid"`    // no cancellation reason, or it cannot be mapped
	NotInCloud int `json:"notInCloud"` // never created (arrival before the business date) and not in the cloud
	Unfinished int `json:"unfinished"`
	Waiting    int `json:"waiting"` // the reservation has no cloud ID yet
}

const cancelStatusField = "RoomStay/@reservationStatusType"

// statusCancelled is the cloud status of a cancelled reservation (rsv.json pMSResStatusType).
const statusCancelled = "Cancelled"

// notCancellable are the cloud statuses a cancel cannot apply to: the guest is or was in house.
var notCancellable = map[string]bool{"inhouse": true, "checkedout": true, "dueout": true, "pendingcheckout": true}

func (c *CancelCounts) add(o outcome) {
	switch o {
	case outCreated:
		c.Cancelled++
	case outMatched, outSkipped:
		c.Existing++
	case outFailed:
		c.Failed++
	case outInvalid:
		c.Invalid++
	case outNone:
		c.NotInCloud++
	case outUnfinished:
		c.Unfinished++
	case outWaiting:
		c.Waiting++
	}
}

// cancelResult is one cancellation's outcome and the file it came from.
type cancelResult struct {
	file string
	jobResult
}

// cancels cancels in the cloud the run's reservations cancelled in V5 (decisions.md
// 2026-10-24): the cloud reservation is the one the store has for the V5 reservation ID, else
// the one with that PMSID in the cloud. It runs after the creates, so a cancelled reservation
// the cloud lacked was created first. Then the embedded sharers of each main guest cancelled
// are cancelled too (phase 58b, cancelSharers), except those sc says V5 still holds.
func cancels(ctx context.Context, srcs []reservationSource, sc sharerScope, hashes *fileHashes, opt PostOptions) (CancelCounts, []cancelResult) {
	var counts CancelCounts
	var out []cancelResult
	type job struct {
		src      reservationSource
		rid      string
		c        transform.Cancellation
		warnings []Issue // e.g. the defaultCancellationReason warning (phase 42b), kept with the result
	}
	var jobs []job
	for _, s := range srcs {
		c, ps, ok := transform.Cancel(s.res, opt.Reservation)
		if !ok {
			continue
		}
		rid := strings.TrimSpace(s.res.ReservationID)
		r := cancelResult{file: s.file}
		for _, p := range ps {
			r.problems = append(r.problems, Issue{Code: p.Code, Entity: store.EntityReservation, Field: p.Field, File: s.file, Problem: p.Problem, Severity: p.Severity, SrcID: rid})
		}
		if transform.HasErrors(ps) {
			r.profile = outInvalid
			counts.add(r.profile)
			out = append(out, r)
			continue
		}
		jobs = append(jobs, job{s, rid, c, r.problems})
	}
	results := make([]jobResult, len(jobs))
	runJobPool(ctx, opt.Workers, results, func(ctx context.Context, i int) {
		if opt.closed(jobs[i].src.file) {
			results[i] = notSentResult()
		} else {
			results[i] = cancel(ctx, jobs[i].src, jobs[i].rid, jobs[i].c, hashes.of(jobs[i].src.file), opt)
		}
		opt.event("cancel", jobs[i].rid, jobs[i].src.file, results[i])
	})
	type mainCancel struct {
		src reservationSource
		rid string
		c   transform.Cancellation
	}
	var mains []mainCancel
	for i, r := range results {
		counts.add(r.profile)
		r.problems = append(jobs[i].warnings, r.problems...)
		out = append(out, cancelResult{file: jobs[i].src.file, jobResult: r})
		if cancelDone(r.profile) {
			mains = append(mains, mainCancel{jobs[i].src, jobs[i].rid, jobs[i].c})
		}
	}
	if ctx.Err() != nil {
		return counts, out
	}

	// Phase 58b: the embedded sharers of the main guests cancelled, this run or before (a re-run
	// finds their cancel jobs done and sends nothing).
	type sharerJob struct {
		src reservationSource
		s   sharerCancel
		c   transform.Cancellation
	}
	var sjobs []sharerJob
	seen := map[string]bool{}
	for _, m := range mains {
		sharers, err := embeddedSharers(ctx, opt.Store, m.rid, sc)
		if err != nil {
			out = append(out, cancelResult{file: m.src.file, jobResult: jobResult{profile: outFailed, problems: []Issue{{
				Entity: store.EntityReservation, Field: cancelStatusField, File: m.src.file, SrcID: m.rid, Severity: transform.SeverityError,
				Problem: "sharers of the cancelled main guest not read from the job store: " + err.Error()}}}})
			counts.add(outFailed)
			continue
		}
		for _, s := range sharers {
			if !seen[s.rid] {
				seen[s.rid] = true
				sjobs = append(sjobs, sharerJob{sharerSource(m.src, s), s, sharerCancellation(m.c)})
			}
		}
	}
	sresults := make([]jobResult, len(sjobs))
	runJobPool(ctx, opt.Workers, sresults, func(ctx context.Context, i int) {
		j := sjobs[i]
		if opt.closed(j.src.file) {
			sresults[i] = notSentResult()
		} else {
			sresults[i] = cancel(ctx, j.src, j.s.rid, j.c, hashes.of(j.src.file), opt)
		}
		opt.event("cancel", j.s.rid, j.src.file, sresults[i])
	})
	for i, r := range sresults {
		j := sjobs[i]
		counts.add(r.profile)
		if r.profile == outCreated {
			r.problems = append(r.problems, Issue{Entity: store.EntityReservation, Field: cancelStatusField, File: j.src.file, SrcID: j.s.rid,
				Severity: transform.SeverityWarning, Problem: "sharer " + j.s.rid + " of cancelled main guest " + j.s.main + " cancelled (cloud " + j.s.cloudID + ")"})
		}
		out = append(out, cancelResult{file: j.src.file, jobResult: r})
	}
	return counts, out
}

// cancelDone: the reservation is cancelled in the cloud (this run, or found so).
func cancelDone(o outcome) bool {
	return o == outCreated || o == outMatched || o == outSkipped
}

// cancel reads the cloud reservation first (a lost answer or a re-run never cancels twice),
// cancels it and reads the status back.
func cancel(ctx context.Context, src reservationSource, rid string, c transform.Cancellation, hash string, opt PostOptions) jobResult {
	ctx = store.WithJob(ctx, store.EntityReservation, rid, store.StepCancel)
	st := opt.Store
	p := &resPoster{opt: opt, src: src, rid: rid}
	issue := func(severity, problem string) {
		p.issue(severity, cancelStatusField, "", problem)
	}
	o := func() outcome {
		cloudID, o, ok := cancelTarget(ctx, p, rid, c, issue)
		if !ok {
			return o
		}
		// The job keeps the cancellation's OXI label (phase 59f): an active export newer than it
		// reinstates the reservation, an older one is not sent over it. A newer cancellation (V5
		// cancelled it again after a reinstatement) re-opens a done job; the read below decides.
		j, err := st.Requeue(ctx, store.EntityReservation, rid, store.StepCancel, src.file, hash, src.res.Label)
		if err != nil {
			issue(transform.SeverityError, err.Error())
			return outFailed
		}
		if j.Status == store.Done {
			return outSkipped
		}
		if !opt.take(ctx, src.file) {
			return outNotSent // a cancel uses a slot like a create (user, 2026-11-07)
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
		done := func(o outcome, number string) outcome {
			if number == "" {
				number = cloudID
			}
			if _, err := st.Done(ctx, j, number); err != nil {
				issue(transform.SeverityError, err.Error())
				return outFailed
			}
			return o
		}

		have, err := opt.Cloud.GetReservationStay(ctx, cloudID)
		if err != nil {
			return unknown("cancel: read reservation " + cloudID + ": " + err.Error())
		}
		switch {
		case strings.EqualFold(have.Status, statusCancelled):
			return done(outMatched, "")
		case notCancellable[strings.ToLower(have.Status)]:
			return fail("cloud reservation " + cloudID + " is " + have.Status + ": not cancelled")
		}
		raw, err := json.Marshal(transform.CancelBody(opt.Reservation.HotelID, cloudID, c))
		if err != nil {
			return fail(err.Error())
		}
		number, err := opt.Cloud.CancelReservation(ctx, cloudID, raw)
		switch {
		case err == nil:
		case ohip.Definite(err) && !isLocked(err):
			return fail(err.Error())
		default:
			return unknown(err.Error())
		}
		// A 2xx is not proof (UAT answered success to routing it did not store): read it back.
		if have, err = opt.Cloud.GetReservationStay(ctx, cloudID); err != nil {
			return unknown("cancel: read reservation " + cloudID + ": " + err.Error())
		}
		if !strings.EqualFold(have.Status, statusCancelled) {
			return fail("cancel accepted by OHIP but reservation " + cloudID + " is " + have.Status)
		}
		return done(outCreated, number)
	}()
	opt.Log("reservation %s: cancel %s", rid, outcomeName(o))
	p.out.profile = o
	return p.out
}

// cancelTarget finds the cloud reservation to cancel: the store's when its create is done;
// none while the create waits or is unfinished; else the one with this PMSID in the cloud
// (posted before the job store, or by the original tool). ok is false with the outcome to
// report when there is nothing to cancel now.
func cancelTarget(ctx context.Context, p *resPoster, rid string, c transform.Cancellation, issue func(severity, problem string)) (string, outcome, bool) {
	j, ok, err := p.opt.Store.Get(ctx, store.EntityReservation, rid, store.StepCreate)
	switch {
	case err != nil:
		issue(transform.SeverityError, err.Error())
		return "", outFailed, false
	case ok && j.Status == store.Done:
		return j.DstID, 0, true
	case ok && j.Status != store.Failed:
		issue(transform.SeverityPending, "cancel waits until the reservation is posted")
		return "", outWaiting, false
	}
	ids, err := p.opt.Cloud.FindReservations(ctx, PMSID, rid)
	switch {
	case err != nil:
		issue(transform.SeverityError, "cancel: search by "+PMSID+": "+p.scrub(err.Error())+"; tried again on the next run")
		return "", outUnfinished, false
	case len(ids) > 1:
		issue(transform.SeverityError, "cancel: "+strings.Join(ids, ", ")+" all have "+PMSID+" "+rid+": not cancelled")
		return "", outFailed, false
	case len(ids) == 1:
		return ids[0], 0, true
	case c.NotCreated(p.opt.Reservation.BusinessDate):
		issue(transform.SeverityWarning, "cancelled in V5, never in OPERA Cloud: nothing to cancel")
		return "", outNone, false
	}
	// Not created this run (validation errors, reported by the create): nothing to cancel yet.
	issue(transform.SeverityPending, "cancel waits until the reservation is posted")
	return "", outWaiting, false
}
