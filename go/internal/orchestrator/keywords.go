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

// keywords makes sure the profile has its V5 keywords (phase 17e). OPERA Cloud drops keywords
// in the create body, so they are added with one putProfile in the hotel's shape
// (docs/ohip-templates/putProfile.jsonc). The profile's keywords are read first and those
// already there (same type and value) are not sent again, so a lost answer or a re-run never
// doubles one; after the PUT they are read back (a 200 alone is not proof: UAT answered 200 to
// keywords it did not store). Phase 59d: on a profile it may prune, the keywords the export no
// longer has are deleted first (never the V5 ID stamp), each with its own putProfile. Phase 61b:
// the V5 ID stamp is never added to a profile that carries another V5 ID's.
func (p *poster) keywords(ctx context.Context, profileID string, want []transform.ProfileKeyword, hash string) outcome {
	ctx = store.WithJob(ctx, store.EntityProfile, p.src.v5, store.StepKeywords)
	st := p.opt.Store
	const field = "Keywords/Keyword"
	j, err := st.Enqueue(ctx, store.EntityProfile, p.src.v5, store.StepKeywords, p.src.file, hash)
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
	missing := func(have []ohip.KeywordKey) []transform.ProfileKeyword {
		var out []transform.ProfileKeyword
		for _, k := range want {
			if !slices.Contains(have, ohip.KeywordKey{Type: k.Type, Keyword: k.Value}) {
				out = append(out, k)
			}
		}
		return out
	}
	// extra: the keywords the export no longer has (phase 59d), never the V5 ID stamp.
	extra := func(have []ohip.KeywordKey) []transform.ProfileKeyword {
		var out []transform.ProfileKeyword
		if !p.prune {
			return nil
		}
		for _, h := range have {
			if p.opt.StampType != "" && strings.EqualFold(h.Type, p.opt.StampType) {
				continue
			}
			if !slices.ContainsFunc(want, func(k transform.ProfileKeyword) bool { return k.Type == h.Type && k.Value == h.Keyword }) {
				out = append(out, transform.ProfileKeyword{Type: h.Type, Value: h.Keyword})
			}
		}
		return out
	}
	var have []ohip.KeywordKey
	if first {
		if have, err = p.opt.Cloud.ProfileKeywords(ctx, profileID); err != nil {
			return unknown("keywords: read profile " + profileID + ": " + err.Error())
		}
	} else {
		skippedRead(p.opt, "profile", p.src.v5, "keywords")
	}
	// A profile stamped with another V5 ID is that V5 profile's (another hotel or computer took
	// it, or the hotel split a shared profile): nothing is sent to it.
	addsStamp := p.opt.StampType != "" && slices.ContainsFunc(missing(have), func(k transform.ProfileKeyword) bool { return strings.EqualFold(k.Type, p.opt.StampType) })
	if other := otherStamps(have, p.opt.StampType, p.src.v5); addsStamp && len(other) > 0 {
		return fail(fmt.Sprintf("profile %s carries the V5 ID keyword of V5 profile %s, so V5 profile %s's keywords are not added: one V5 ID belongs to one OPERA Cloud profile, see docs/shared-cloud-profiles.md",
			profileID, strings.Join(other, ", "), p.src.v5))
	}
	// One putProfile per keyword, the shape verified on UAT (22c): type and current value only.
	drop := extra(have)
	for _, k := range drop {
		raw, err := json.Marshal(transform.NewRemoveKeywordsBody(profileID, []transform.ProfileKeyword{k}))
		if err != nil {
			return fail(err.Error())
		}
		switch err := p.opt.Cloud.RemoveProfileKeywords(ctx, profileID, raw); {
		case err == nil:
		case ohip.Definite(err) && !isLocked(err):
			return fail("keyword " + k.Type + "=" + k.Value + ": delete: " + store.Scrub(err.Error()))
		default:
			return unknown("keyword " + k.Type + "=" + k.Value + ": delete: " + err.Error())
		}
		p.deleted(field, "keyword "+k.Type+"="+k.Value, profileID)
	}
	send := missing(have)
	if len(drop) > 0 && len(send) == 0 {
		if have, err = p.opt.Cloud.ProfileKeywords(ctx, profileID); err != nil {
			return unknown("keywords: read profile " + profileID + ": " + err.Error())
		}
	}
	if len(send) > 0 {
		raw, err := json.Marshal(transform.NewKeywordsBody(profileID, send))
		if err != nil {
			return fail(err.Error())
		}
		switch err := p.opt.Cloud.AddProfileKeywords(ctx, profileID, raw); {
		case err == nil:
		case ohip.Definite(err) && !isLocked(err):
			return fail(store.Scrub(err.Error()))
		default:
			return unknown(err.Error())
		}
		if have, err = p.opt.Cloud.ProfileKeywords(ctx, profileID); err != nil {
			return unknown("keywords: read profile " + profileID + ": " + err.Error())
		}
		if left := missing(have); len(left) > 0 {
			return fail(fmt.Sprintf("keyword %s=%s was accepted by OHIP but is not on profile %s", left[0].Type, left[0].Value, profileID))
		}
		// A profile created in this run is not read before the PUT, so another hotel or computer
		// that took it meanwhile only shows now.
		if other := otherStamps(have, p.opt.StampType, p.src.v5); addsStamp && len(other) > 0 {
			p.issue(transform.SeverityWarning, field, "", fmt.Sprintf("profile %s also carries the V5 ID keyword of V5 profile %s: split it, docs/shared-cloud-profiles.md", profileID, strings.Join(other, ", ")))
		}
	}
	if len(drop) > 0 {
		if left := extra(have); len(left) > 0 {
			return fail(fmt.Sprintf("keyword %s=%s: the delete was accepted by OHIP but it is still on profile %s", left[0].Type, left[0].Value, profileID))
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
