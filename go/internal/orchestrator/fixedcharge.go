package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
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
// first and those already there (same code, dates, frequency and amount, counted one for one:
// a charge V5 has twice needs two in the cloud) are left alone, so a lost answer or a re-run
// never doubles one nor drops the second copy; after posting they are read back.
func (p *resPoster) fixedCharges(ctx context.Context, hash string) outcome {
	ctx = store.WithJob(ctx, store.EntityReservation, p.rid, store.StepFixedCharges)
	st := p.opt.Store
	const field = "RoomStay/ReservationFixedCharges"
	ropt := p.opt.Reservation
	ropt.ProfileID, ropt.BlockID = profileID(st), blockID(st)
	ropt.Package = packageLookup(st)
	body, ps := transform.Reservation(p.src.res, ropt) // its problems are reported by the create
	if body == nil || transform.HasErrors(ps) {
		return outNone
	}
	if len(body.FixedCharges) == 0 {
		return p.removedFixedCharges(ctx)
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
	first := readFirst(p.clean, j)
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
	var have []ohip.FixedChargeKey
	if first {
		if have, err = p.opt.Cloud.ReservationFixedCharges(ctx, p.dstID); err != nil {
			return unknown("fixed charges: read reservation " + p.dstID + ": " + err.Error())
		}
	} else {
		skippedRead(p.opt, "reservation", p.rid, "fixed charges")
	}
	keys := make([]ohip.FixedChargeKey, len(reqs))
	for i, rq := range reqs {
		keys[i] = fixedChargeKey(rq)
	}
	byCode := func(k ohip.FixedChargeKey) string { return k.Code }
	exact, changed, extra := resyncKeys(keys, have, byCode)
	for _, k := range extra {
		p.issue(transform.SeverityWarning, field, k.Code, fixedChargeLeft(k))
	}
	posted := 0
	for i, rq := range reqs {
		if exact[i] || changed[i] != nil {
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
		case ohip.Definite(err) && !isLocked(err):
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
		back, _, _ := resyncKeys(keys, have, byCode)
		for i := range reqs {
			if k := keys[i]; changed[i] == nil && !back[i] {
				return fail(fmt.Sprintf("fixed charge %s %s..%s (%v) was accepted by OHIP but is not on reservation %s", k.Code, k.Start, k.End, k.Amount, p.dstID))
			}
		}
	}
	// A changed charge is never added next to the old one (it would bill twice, and there is
	// no delete): the hotel corrects it by hand; the step fails, so it is reported every run.
	var diffs []string
	for i, old := range changed {
		if old != nil {
			diffs = append(diffs, "fixed charge "+fixedChargeText(*old)+" in OPERA Cloud, "+fixedChargeText(keys[i])+" in V5")
		}
	}
	if len(diffs) > 0 {
		return fail(strings.Join(diffs, "; ") + ": changed, not added (change it in OPERA Cloud by hand)")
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

// removedFixedCharges: the export has no fixed charge any more, but the tool posted some before
// and the step was made to run again (phase 62f, R-04). The charges OPERA Cloud still holds are
// named; none is removed. No step, or a done one: nothing to read.
func (p *resPoster) removedFixedCharges(ctx context.Context) outcome {
	const field = "RoomStay/ReservationFixedCharges"
	st := p.opt.Store
	j, ok, err := st.Get(ctx, store.EntityReservation, p.rid, store.StepFixedCharges)
	if err == nil && (!ok || j.Status == store.Done) {
		return outNone
	}
	if err == nil {
		j, err = st.Begin(ctx, j)
	}
	if err != nil {
		p.issue(transform.SeverityError, field, "", err.Error())
		return outFailed
	}
	have, err := p.opt.Cloud.ReservationFixedCharges(ctx, p.dstID)
	if err != nil {
		cause := p.scrub("fixed charges: read reservation " + p.dstID + ": " + err.Error())
		p.issue(transform.SeverityError, field, "", cause+"; checked on the next run")
		if _, err := st.Unknown(ctx, j, cause); err != nil {
			p.issue(transform.SeverityError, field, "", err.Error())
		}
		return outUnfinished
	}
	for _, k := range have {
		p.issue(transform.SeverityWarning, field, k.Code, fixedChargeLeft(k))
	}
	if _, err := st.Done(ctx, j, p.dstID); err != nil {
		p.issue(transform.SeverityError, field, "", err.Error())
		return outFailed
	}
	return outNone
}

// fixedChargeLeft is the warning for a charge OPERA Cloud holds and V5 does not.
func fixedChargeLeft(k ohip.FixedChargeKey) string {
	return fmt.Sprintf("fixed charge %s in OPERA Cloud is not in the V5 export; left as it is", fixedChargeText(k))
}

func fixedChargeText(k ohip.FixedChargeKey) string {
	return fmt.Sprintf("%s %s..%s %s %v", k.Code, k.Start, k.End, k.Frequency, k.Amount)
}

// resyncKeys compares what V5 wants with what the cloud has (phase 19c). exact[i]: want[i] is
// in the cloud, paired one for one (an entry V5 has twice needs two cloud copies). changed[i] is the cloud
// entry that want[i] replaces: same group (fixed charge code, routing folio window), other
// values, not matched exactly by another V5 entry. extra are cloud entries V5 does not have.
func resyncKeys[K comparable](want, have []K, group func(K) string) (exact []bool, changed []*K, extra []K) {
	taken := make([]bool, len(have))
	exact = make([]bool, len(want))
	for i, w := range want {
		for j, h := range have {
			if !taken[j] && h == w {
				taken[j], exact[i] = true, true
				break
			}
		}
	}
	changed = make([]*K, len(want))
	for i, w := range want {
		if exact[i] {
			continue
		}
		for j, h := range have {
			if !taken[j] && group(h) == group(w) {
				taken[j] = true
				changed[i] = &have[j]
				break
			}
		}
	}
	for j, h := range have {
		if !taken[j] {
			extra = append(extra, h)
		}
	}
	return exact, changed, extra
}
