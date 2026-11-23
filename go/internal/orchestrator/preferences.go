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

// preferences makes sure the profile has its V5 preferences (phase 17r). OPERA Cloud drops
// preferenceCollection in the create body (UAT 2026-10-27), so they are added with one
// postPreference in Oracle's sample shape. The profile's preferences are read first and those
// already there (same group and code) are not sent again, so a lost answer or a re-run never
// doubles one; after the post they are read back (a 2xx alone is not proof), with their global
// flag when OPERA returns it (decisions.md 2026-11-23). A preference already there with the other
// flag is reported, not changed: no operation to change it is in use.
func (p *poster) preferences(ctx context.Context, profileID string, want []transform.PreferenceGroup, hash string) outcome {
	ctx = store.WithJob(ctx, store.EntityProfile, p.src.v5, store.StepPreferences)
	st := p.opt.Store
	const field = "SpecialRequests/SpecialRequest"
	j, err := st.Enqueue(ctx, store.EntityProfile, p.src.v5, store.StepPreferences, p.src.file, hash)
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
	// find returns the cloud's preference of this group and code, or nil.
	find := func(have []ohip.ProfilePreference, group, code string) *ohip.ProfilePreference {
		i := slices.IndexFunc(have, func(h ohip.ProfilePreference) bool { return h.Type == group && h.Value == code })
		if i < 0 {
			return nil
		}
		return &have[i]
	}
	// missing keeps, per group, the preferences the profile does not have yet.
	missing := func(have []ohip.ProfilePreference) []transform.PreferenceGroup {
		var out []transform.PreferenceGroup
		for _, g := range want {
			left := transform.PreferenceGroup{PreferenceType: g.PreferenceType}
			for _, pr := range g.Preference {
				if find(have, g.PreferenceType, pr.PreferenceValue) == nil {
					left.Preference = append(left.Preference, pr)
				}
			}
			if len(left.Preference) > 0 {
				out = append(out, left)
			}
		}
		return out
	}
	// otherFlag is the first preference of groups the cloud holds with the other global flag.
	otherFlag := func(have []ohip.ProfilePreference, groups []transform.PreferenceGroup) (string, bool) {
		for _, g := range groups {
			for _, pr := range g.Preference {
				if h := find(have, g.PreferenceType, pr.PreferenceValue); h != nil && h.Global != nil && *h.Global != pr.Global {
					return g.PreferenceType + "/" + pr.PreferenceValue, *h.Global
				}
			}
		}
		return "", false
	}
	var have []ohip.ProfilePreference
	if first {
		if have, err = p.opt.Cloud.ProfilePreferences(ctx, profileID); err != nil {
			return unknown("preferences: read profile " + profileID + ": " + err.Error())
		}
	} else {
		skippedRead(p.opt, "profile", p.src.v5, "preferences")
	}
	if k, cloud := otherFlag(have, want); k != "" {
		p.issue(transform.SeverityWarning, field, k, fmt.Sprintf("preference %s is on profile %s with global %v, the migration would send %v; left as it is (no operation to change it)", k, profileID, cloud, !cloud))
	}
	send := missing(have)
	if len(send) > 0 {
		raw, err := json.Marshal(transform.NewPreferencesBody(profileID, p.opt.Profile.HotelID, send))
		if err != nil {
			return fail(err.Error())
		}
		switch err := p.opt.Cloud.AddProfilePreferences(ctx, profileID, raw); {
		case err == nil:
		case ohip.Definite(err) && !isLocked(err):
			return fail(store.Scrub(err.Error()))
		default:
			return unknown(err.Error())
		}
		if have, err = p.opt.Cloud.ProfilePreferences(ctx, profileID); err != nil {
			return unknown("preferences: read profile " + profileID + ": " + err.Error())
		}
		if left := missing(have); len(left) > 0 {
			return fail(fmt.Sprintf("preference %s/%s was accepted by OHIP but is not on profile %s", left[0].PreferenceType, left[0].Preference[0].PreferenceValue, profileID))
		}
		if k, cloud := otherFlag(have, send); k != "" {
			return fail(fmt.Sprintf("preference %s was sent with global %v but is on profile %s with global %v", k, !cloud, profileID, cloud))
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
