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

// fixedChargeKey is the duplicate-check key of one postFixedCharges body.
func fixedChargeKey(rq transform.FixedChargeRequest) ohip.FixedChargeKey {
	c := rq.FixedCharges
	return ohip.FixedChargeKey{
		Code: c.Charge.Transaction.Code, Start: c.Schedule.Start, End: c.Schedule.End,
		Frequency: c.Schedule.Frequency, Amount: float64(c.Charge.ChargeAmount.Amount),
	}
}

// fixedCharges makes sure the reservation has its V5 fixed charges (phase 17c), sent after the
// create with postFixedCharges as Oracle's sample does. The reservation's fixed charges are read
// first and those already there (same code, dates, frequency and amount) are left alone, so a
// lost answer or a re-run never doubles one; after posting they are read back.
func (p *resPoster) fixedCharges(ctx context.Context, hash string) outcome {
	ctx = store.WithJob(ctx, store.EntityReservation, p.rid, store.StepFixedCharges)
	st := p.opt.Store
	const field = "RoomStay/ReservationFixedCharges"
	ropt := p.opt.Reservation
	ropt.ProfileID, ropt.BlockID = profileID(st), blockID(st)
	ropt.Package = packageLookup(st)
	body, ps := transform.Reservation(p.src.res, ropt) // its problems are reported by the create
	if body == nil || transform.HasErrors(ps) || len(body.FixedCharges) == 0 {
		return outNone
	}
	reqs := body.FixedCharges
	j, err := st.Enqueue(ctx, store.EntityReservation, p.rid, store.StepFixedCharges, p.src.file, hash)
	if err != nil {
		p.issue(transform.SeverityError, field, "", err.Error())
		return outFailed
	}
	if j.Status == store.Done {
		return outSkipped
	}
	if j, err = st.Begin(ctx, j); err != nil {
		p.issue(transform.SeverityError, field, "", err.Error())
		return outFailed
	}
	unknown := func(cause string) outcome {
		cause = p.scrub(cause)
		p.issue(transform.SeverityError, field, "", cause+"; checked on the next run")
		if _, err := st.Unknown(ctx, j, cause); err != nil {
			p.issue(transform.SeverityError, field, "", err.Error())
		}
		return outUnfinished
	}
	fail := func(cause string) outcome {
		p.issue(transform.SeverityError, field, "", cause)
		if _, err := st.Fail(ctx, j, cause); err != nil {
			p.issue(transform.SeverityError, field, "", err.Error())
		}
		return outFailed
	}
	have, err := p.opt.Cloud.ReservationFixedCharges(ctx, p.dstID)
	if err != nil {
		return unknown("fixed charges: read reservation " + p.dstID + ": " + err.Error())
	}
	posted := 0
	for _, rq := range reqs {
		if slices.Contains(have, fixedChargeKey(rq)) {
			continue
		}
		raw, err := json.Marshal(rq)
		if err != nil {
			return fail(err.Error())
		}
		err = p.opt.Cloud.CreateFixedCharge(ctx, p.dstID, raw)
		switch {
		case err == nil:
			posted++
		case ohip.Definite(err) && !strings.Contains(err.Error(), recordLocked):
			return fail(p.scrub(err.Error()))
		default:
			// Lost answer or record locked: the next run reads the fixed charges before posting.
			return unknown(err.Error())
		}
	}
	if posted > 0 {
		// A 2xx is not proof (UAT stored no routing it answered 201 to): read them back.
		if have, err = p.opt.Cloud.ReservationFixedCharges(ctx, p.dstID); err != nil {
			return unknown("fixed charges: read reservation " + p.dstID + ": " + err.Error())
		}
		for _, rq := range reqs {
			if k := fixedChargeKey(rq); !slices.Contains(have, k) {
				return fail(fmt.Sprintf("fixed charge %s %s..%s (%v) was accepted by OHIP but is not on reservation %s", k.Code, k.Start, k.End, k.Amount, p.dstID))
			}
		}
	}
	if _, err := st.Done(ctx, j, p.dstID); err != nil {
		p.issue(transform.SeverityError, field, "", err.Error())
		return outFailed
	}
	if posted == 0 {
		return outMatched
	}
	return outCreated
}
