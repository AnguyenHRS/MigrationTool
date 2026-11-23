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

// keywords makes sure the profile has its V5 keywords (phase 17e). OPERA Cloud drops keywords
// in the create body, so they are added with one putProfile in the hotel's shape
// (docs/ohip-templates/putProfile.jsonc). The profile's keywords are read first and those
// already there (same type and value) are not sent again, so a lost answer or a re-run never
// doubles one; after the PUT they are read back (a 200 alone is not proof: UAT answered 200 to
// keywords it did not store).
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
	var have []ohip.KeywordKey
	if first {
		if have, err = p.opt.Cloud.ProfileKeywords(ctx, profileID); err != nil {
			return unknown("keywords: read profile " + profileID + ": " + err.Error())
		}
	} else {
		skippedRead(p.opt, "profile", p.src.v5, "keywords")
	}
	send := missing(have)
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
	}
	if _, err := st.Done(ctx, j, profileID); err != nil {
		p.issue(transform.SeverityError, field, "", err.Error())
		return outFailed
	}
	if len(send) == 0 {
		return outMatched
	}
	return outCreated
}
