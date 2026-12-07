package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// ratePlanCode gives the cloud code of a rate plan the tool made (a rate job's DstID is the
// cloud rate plan code), "" for any other: the transform then applies hard rule 4.
func ratePlanCode(st *store.Store) func(string) string {
	return func(v5 string) string {
		if st != nil {
			if code, ok, err := st.DstID(context.Background(), store.EntityRate, v5); err == nil && ok {
				return code
			}
		}
		return ""
	}
}

// postNegotiatedRates links the run's profiles to their rate plans (phase 17g). It runs after
// the rates, so a rate plan the run created is there, and before the reservations booked on
// them. Only profiles done in the store take part; their link problems (unmapped rate codes,
// ended links) were already reported when the profile was posted. nil counts: no profile of
// the run has a link. created holds the profiles' own results (same order): a profile created
// clean in this run skips the read before its links (phase 32o).
func postNegotiatedRates(ctx context.Context, profiles []profileSource, created []jobResult, hashes *fileHashes, opt PostOptions) (*ARCounts, []jobResult) {
	results := make([]jobResult, len(profiles))
	runJobPool(ctx, opt.Workers, results, func(ctx context.Context, i int) {
		results[i] = jobResult{ar: outNone, keywords: outNone, negotiated: outNone, preferences: outNone, commission: outNone, profileRouting: outNone}
		src := profiles[i]
		// Phase 59d: a profile whose negotiated-rates job is open (its changed export opened it)
		// runs even without a link left, so the links OPERA Cloud still holds are deleted.
		p := &poster{opt: opt, src: src, out: results[i], clean: i < len(created) && created[i].clean}
		open := p.open(ctx, store.StepNegotiatedRates)
		if len(src.profile.NegotiatedRates)+len(src.profile.MfNegotiatedRates) == 0 && !open {
			return
		}
		id, done, err := opt.Store.DstID(ctx, store.EntityProfile, src.v5)
		if err != nil || !done {
			return // the profile's own failure is reported by its create
		}
		links, ps := transform.NegotiatedRates(src.profile, opt.Profile, ratePlanCode(opt.Store))
		if len(links) == 0 && !open {
			return
		}
		// A link the export has but that could not be built (unmapped rate code) would look
		// removed: nothing is deleted then (its problem was reported with the profile).
		p.prune = !transform.HasErrors(ps) && mayPrune(ctx, opt, src)
		p.out.negotiated = p.negotiatedRates(ctx, id, links, hashes.of(src.file))
		opt.Log("profile %s: negotiated rates %s", src.v5, outcomeName(p.out.negotiated))
		results[i] = p.out
	})
	var counts *ARCounts
	for _, r := range results {
		if r.negotiated != outNone {
			if counts == nil {
				counts = &ARCounts{}
			}
			counts.add(r.negotiated)
		}
	}
	return counts, results
}

// negotiatedRates makes sure the profile has its negotiated rates. The profile's links are
// read first and only missing ones (rate plan and dates) are sent, in one postNegotiatedRates
// as Oracle's sample; they are read back after (a 2xx alone is not proof on UAT). Phase 59d: on a
// profile it may prune, the links the export no longer has are deleted first.
func (p *poster) negotiatedRates(ctx context.Context, profileID string, want []transform.NegotiatedLink, hash string) outcome {
	ctx = store.WithJob(ctx, store.EntityProfile, p.src.v5, store.StepNegotiatedRates)
	st := p.opt.Store
	const field = "ResortNegotiatedRates/NegotiatedRate"
	j, err := st.Enqueue(ctx, store.EntityProfile, p.src.v5, store.StepNegotiatedRates, p.src.file, hash)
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
		cause = store.Scrub(cause)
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
	missing := func(have []ohip.NegotiatedKey) []transform.NegotiatedLink {
		var out []transform.NegotiatedLink
		for _, l := range want {
			if !slices.Contains(have, ohip.NegotiatedKey{RatePlan: l.RatePlan, Start: l.Start, End: l.End}) {
				out = append(out, l)
			}
		}
		return out
	}
	// extra: the links at this hotel the export no longer has (phase 59d); a link whose dates
	// changed is one of them, deleted before the new one is added.
	extra := func(have []ohip.NegotiatedKey) []ohip.NegotiatedKey {
		if !p.prune {
			return nil
		}
		var out []ohip.NegotiatedKey
		for _, h := range have {
			if !slices.ContainsFunc(want, func(l transform.NegotiatedLink) bool {
				return l.RatePlan == h.RatePlan && l.Start == h.Start && l.End == h.End
			}) {
				out = append(out, h)
			}
		}
		return out
	}
	var have []ohip.NegotiatedKey
	if first {
		if have, err = p.opt.Cloud.ProfileNegotiatedRates(ctx, profileID); err != nil {
			return unknown("negotiated rates: read profile " + profileID + ": " + err.Error())
		}
	} else {
		skippedRead(p.opt, "profile", p.src.v5, "negotiated rates")
	}
	// deleteNegotiatedRates by rate plan code and start date (verified on UAT HRSSG 2026-12-07,
	// docs/ohip-templates/deleteNegotiatedRates.jsonc).
	drop := extra(have)
	for _, h := range drop {
		k := fmt.Sprintf("%s %s..%s", h.RatePlan, h.Start, h.End)
		switch err := p.opt.Cloud.DeleteNegotiatedRate(ctx, profileID, h); {
		case err == nil:
		case ohip.Definite(err) && !isLocked(err):
			return fail("negotiated rate " + k + ": delete: " + store.Scrub(err.Error()))
		default:
			return unknown("negotiated rate " + k + ": delete: " + err.Error())
		}
		p.deleted(field, "negotiated rate "+k, profileID)
	}
	send := missing(have)
	if len(drop) > 0 && len(send) == 0 {
		if have, err = p.opt.Cloud.ProfileNegotiatedRates(ctx, profileID); err != nil {
			return unknown("negotiated rates: read profile " + profileID + ": " + err.Error())
		}
	}
	if len(send) > 0 {
		raw, err := json.Marshal(transform.NewNegotiatedRatesBody(profileID, send))
		if err != nil {
			return fail(err.Error())
		}
		switch err := p.opt.Cloud.CreateNegotiatedRates(ctx, raw); {
		case err == nil:
		case ohip.Definite(err) && !isLocked(err):
			return fail(store.Scrub(err.Error()))
		default:
			return unknown(err.Error())
		}
		if have, err = p.opt.Cloud.ProfileNegotiatedRates(ctx, profileID); err != nil {
			return unknown("negotiated rates: read profile " + profileID + ": " + err.Error())
		}
		if left := missing(have); len(left) > 0 {
			l := left[0]
			return fail(fmt.Sprintf("negotiated rate %s %s..%s was accepted by OHIP but is not on profile %s", l.RatePlan, l.Start, l.End, profileID))
		}
	}
	if len(drop) > 0 {
		if left := extra(have); len(left) > 0 {
			l := left[0]
			return fail(fmt.Sprintf("negotiated rate %s %s..%s: the delete was accepted by OHIP but it is still on profile %s", l.RatePlan, l.Start, l.End, profileID))
		}
	}
	if _, err := st.Done(ctx, j, profileID); err != nil {
		p.issue(transform.SeverityError, field, "", err.Error())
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
