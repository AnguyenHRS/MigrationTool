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

// profileRouting makes sure the profile has its routing codes at the hotel (phase 31a). The
// cashiering details are read first: codes already there are matched and not sent again. The
// PUT carries the entries the profile has (the PUT may replace the list) and one entry per
// missing code, as the original tool sent it. Read back after (a 2xx alone is not proof on UAT).
// Phase 59d: on a profile it may prune, the codes the export no longer has are left out of it.
func (p *poster) profileRouting(ctx context.Context, profileID string, want []string, hash string) outcome {
	ctx = store.WithJob(ctx, store.EntityProfile, p.src.v5, store.StepProfileRouting)
	st := p.opt.Store
	const field = "ProfRoutingInstructions/ProfRoutingInstruction"
	codes := strings.Join(want, ",")
	j, err := st.Enqueue(ctx, store.EntityProfile, p.src.v5, store.StepProfileRouting, p.src.file, hash)
	if err != nil {
		p.issue(transform.SeverityError, field, codes, err.Error())
		return outFailed
	}
	if j.Status == store.Done {
		return outSkipped
	}
	first := readFirst(p.clean, j)
	if j, err = st.Begin(ctx, j); err != nil {
		p.issue(transform.SeverityError, field, codes, err.Error())
		return outFailed
	}
	unknown := func(cause string) outcome {
		cause = store.Scrub(cause)
		p.issue(transform.SeverityError, field, codes, cause+"; checked on the next run")
		if _, err := st.Unknown(ctx, j, cause); err != nil {
			p.issue(transform.SeverityError, field, codes, err.Error())
		}
		return outUnfinished
	}
	fail := func(cause string) outcome {
		p.issue(transform.SeverityError, field, codes, cause)
		if _, err := st.Fail(ctx, j, cause); err != nil {
			p.issue(transform.SeverityError, field, codes, err.Error())
		}
		return outFailed
	}
	missing := func(have []ohip.CashieringDetail) []string {
		var out []string
		for _, c := range want {
			if !slices.ContainsFunc(have, func(d ohip.CashieringDetail) bool { return slices.Contains(d.Codes, c) }) {
				out = append(out, c)
			}
		}
		return out
	}
	// extra: the codes at this hotel the export no longer has (phase 59d).
	hotel := p.opt.Profile.HotelID
	extra := func(have []ohip.CashieringDetail) []string {
		if !p.prune {
			return nil
		}
		var out []string
		for _, d := range have {
			if d.HotelID != "" && d.HotelID != hotel {
				continue
			}
			for _, c := range d.Codes {
				if !slices.Contains(want, c) && !slices.Contains(out, c) {
					out = append(out, c)
				}
			}
		}
		return out
	}
	read := func() ([]ohip.CashieringDetail, error) {
		return p.opt.Cloud.ProfileCashiering(ctx, profileID)
	}
	var have []ohip.CashieringDetail
	if first {
		if have, err = read(); err != nil {
			return unknown("profile routing: read profile " + profileID + ": " + err.Error())
		}
	} else {
		skippedRead(p.opt, "profile", p.src.v5, "routing")
	}
	send := missing(have)
	drop := extra(have)
	if len(send) > 0 || len(drop) > 0 {
		// The PUT replaces the hotel's entry (31b): the codes to delete are left out of it; an
		// entry with no code left is sent empty (verified on UAT HRSSG 2026-12-07).
		existing := cashieringOf(have)
		for i := range existing {
			existing[i].Codes = slices.DeleteFunc(existing[i].Codes, func(c string) bool { return slices.Contains(drop, c) })
		}
		raw, err := json.Marshal(transform.NewProfileRoutingBody(hotel, existing, send))
		if err != nil {
			return fail(err.Error())
		}
		switch err := p.opt.Cloud.ChangeProfileCashiering(ctx, profileID, raw); {
		case err == nil:
		case ohip.Definite(err) && !isLocked(err):
			return fail(store.Scrub(err.Error()))
		default:
			return unknown(err.Error())
		}
		if have, err = read(); err != nil {
			return unknown("profile routing: read profile " + profileID + ": " + err.Error())
		}
		if left := missing(have); len(left) > 0 {
			return fail("profile routing code " + strings.Join(left, ",") + " was accepted by OHIP but is not on profile " + profileID)
		}
		if left := extra(have); len(drop) > 0 && len(left) > 0 {
			return fail("profile routing code " + strings.Join(left, ",") + ": the delete was accepted by OHIP but it is still on profile " + profileID)
		}
		for _, c := range drop {
			p.deleted(field, "routing code "+c, profileID)
		}
	}
	if _, err := st.Done(ctx, j, profileID); err != nil {
		p.issue(transform.SeverityError, field, codes, err.Error())
		return outFailed
	}
	switch {
	case len(drop) > 0:
		return outUpdated // a value the V5 export no longer has was deleted (phase 59d)
	case len(send) == 0:
		return outMatched
	}
	return outCreated
}

func cashieringOf(have []ohip.CashieringDetail) []transform.ProfileCashiering {
	out := make([]transform.ProfileCashiering, 0, len(have))
	for _, d := range have {
		out = append(out, transform.ProfileCashiering{HotelID: d.HotelID, PaymentMethod: d.PaymentMethod, TaxType: d.TaxType, Codes: d.Codes, AutoPopulate: d.AutoPopulate})
	}
	return out
}
