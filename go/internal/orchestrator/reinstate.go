package orchestrator

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Phase 59f (docs/update-consistency-review.md U6; decisions.md 2026-12-08): V5 sends the
// reinstatement of a cancelled reservation as an ordinary active message with a higher OXI label
// than the cancellation (user's sample, Newsamples/Resv_Cancel_Reinstate, EH 508372: labels 2021
// CANCELED and 2022 RESERVED, same ID, same SYNCH action). A reservation the cancel step cancelled
// (its done cancel job keeps the cancellation's label) whose newest export is active and newer is
// reinstated with putReinstateReservation before it is updated. A reservation cancelled in OPERA
// Cloud by anyone else, or by a cancel sent before 59f (label 0), is not reinstated: the update
// gate still reports its status.

// reinstateField is the field the reinstate step reports on.
const reinstateField = "RoomStay/@reservationStatusType"

// reinstateDue reports the label of the cancellation a reservation's active export reinstates:
// cancellationSync on, the export active and newer than the done cancel, and no reinstate done
// since that cancel. 0 when none is due. Read from the job store only (the dry run uses it too).
func reinstateDue(ctx context.Context, st *store.Store, rid string, src reservationSource, opt transform.ReservationOptions) (int64, error) {
	label := src.res.Label
	if st == nil || !opt.CancellationSync || rid == "" || label <= 0 || transform.Cancelled(src.res) {
		return 0, nil
	}
	if _, past := transform.ReservationPast(src.res, opt); past {
		return 0, nil // the stay is over: not migrated, so not reinstated either
	}
	cl, err := st.CancelLabel(ctx, store.EntityReservation, rid)
	if err != nil || cl <= 0 || label <= cl {
		return 0, err
	}
	if r, ok, err := st.Get(ctx, store.EntityReservation, rid, store.StepReinstate); err != nil {
		return 0, err
	} else if ok && r.Status == store.Done && r.Label > cl {
		return 0, nil // reinstated after this cancellation already
	}
	return cl, nil
}

// reinstate runs the reinstate step of a reservation in OPERA Cloud before its update. It reads
// the reservation first: one no longer Cancelled (reinstated by hand, or an answer lost) is done
// without a call. stop is true when the update must not run: the reinstate was refused (a
// Failed reinstate job, an open step "Reinstate" that blocks Verify, the file Pending), its answer
// is unknown, or the record limit kept it back.
func (p *resPoster) reinstate(ctx context.Context, st *store.Store, hash string) (o outcome, stop bool) {
	cl, err := reinstateDue(ctx, st, p.rid, p.src, p.opt.Reservation)
	if err != nil {
		p.issue(transform.SeverityError, reinstateField, "", err.Error())
		return outFailed, true
	}
	if cl == 0 {
		return outNone, false
	}
	ctx = store.WithJob(ctx, store.EntityReservation, p.rid, store.StepReinstate)
	label := p.src.res.Label
	what := "cancelled in OPERA Cloud (cancellation OXI label " + strconv.FormatInt(cl, 10) + ") and active again in V5 (OXI label " + strconv.FormatInt(label, 10) + ")"
	j, err := st.Requeue(ctx, store.EntityReservation, p.rid, store.StepReinstate, p.src.file, hash, label)
	if err != nil {
		p.issue(transform.SeverityError, reinstateField, "", err.Error())
		return outFailed, true
	}
	if j.Status == store.Done {
		return outNone, false
	}
	if !p.opt.take(ctx, p.src.file) {
		return outNotSent, true
	}
	if j, err = st.Begin(ctx, j); err != nil {
		p.issue(transform.SeverityError, reinstateField, "", err.Error())
		return outFailed, true
	}
	unknown := func(cause string) (outcome, bool) {
		cause = p.scrub(cause)
		p.issue(transform.SeverityError, reinstateField, "", "reinstate: "+cause+"; checked on the next run")
		if _, err := st.Unknown(ctx, j, cause); err != nil {
			p.issue(transform.SeverityError, reinstateField, "", err.Error())
		}
		return outUnfinished, true
	}
	fail := func(cause string) (outcome, bool) {
		cause = p.scrub(cause)
		p.issue(transform.SeverityError, reinstateField, "", what+": not reinstated: "+cause+"; reinstate it in OPERA Cloud, then post again")
		if _, err := st.Fail(ctx, j, cause); err != nil {
			p.issue(transform.SeverityError, reinstateField, "", err.Error())
		}
		return outUpdateFailed, true
	}
	done := func() (outcome, bool) {
		if _, err := st.Done(ctx, j, p.dstID); err != nil {
			p.issue(transform.SeverityError, reinstateField, "", err.Error())
			return outFailed, true
		}
		return outNone, false
	}
	have, err := p.opt.Cloud.GetReservationStay(ctx, p.dstID)
	if err != nil {
		return unknown("read reservation " + p.dstID + ": " + err.Error())
	}
	if !strings.EqualFold(have.Status, statusCancelled) {
		p.opt.Log("reservation %s: reinstate not needed, %s is %s", p.rid, p.dstID, have.Status)
		return done()
	}
	raw, err := json.Marshal(transform.ReinstateBody(p.opt.Reservation.HotelID, p.dstID))
	if err != nil {
		return fail(err.Error())
	}
	// Never repeated by the retry: a lost answer is read on the next run, as a cancel is.
	if _, err := p.opt.Cloud.ReinstateReservation(ohip.NoRepeat(ctx), p.dstID, raw); err != nil {
		if ohip.Definite(err) && !isLocked(err) {
			return fail(err.Error())
		}
		return unknown(err.Error())
	}
	// A 2xx is not proof: read the status back.
	if have, err = p.opt.Cloud.GetReservationStay(ctx, p.dstID); err != nil {
		return unknown("read reservation " + p.dstID + ": " + err.Error())
	}
	if strings.EqualFold(have.Status, statusCancelled) {
		return fail("accepted by OHIP but reservation " + p.dstID + " is still Cancelled")
	}
	p.issue(transform.SeverityWarning, reinstateField, "", what+": reservation "+p.dstID+" reinstated, then updated from this export")
	p.out.reinstated = true
	p.opt.Log("reservation %s: reinstated %s", p.rid, p.dstID)
	return done()
}
