package orchestrator

import (
	"context"
	"slices"
	"strings"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
)

// Phase 48 (user, 2026-11-28/29): with the V5 ID stamp on (setting v5IdKeywordType) a profile
// is found by its stamp first, then by the strict identity match among cloud profiles without a
// stamp that no other V5 profile of the job store holds (phase 61b, also with the stamp off).
// A cloud profile this job store did not create is updated add-only ("first hotel wins"); one it
// created keeps the whole-record update of 19b.

// createdHere reports whether this job store created the cloud profile of done create job j
// (user, 2026-11-29): a job marked matched did not; an unmarked one (posted before 48) did only
// when its version was recorded (StepUpdate, seeded with every create since phase 32c). A
// profile matched before 48 has no version: it gets add-only updates, the safe side.
func createdHere(ctx context.Context, st *store.Store, j store.Job) (bool, error) {
	if j.Mark == store.MarkMatched {
		return false, nil
	}
	_, ok, err := st.Get(ctx, store.EntityProfile, j.SrcID, store.StepUpdate)
	return ok, err
}

// sharedProfileGuard is the guard of a profile re-send (phase 48, user 2026-11-29; since phase
// 47 a re-send only): a cloud profile that holds more than one V5 profile is not sent again,
// since each V5 profile would write its own data onto it on every run (a production profile
// held 25 V5 ID stamps). One V5 ID belongs to one OPERA Cloud profile (user, 2026-11-29), so
// such a profile is split (docs/shared-cloud-profiles.md). Two checks: another V5 ID whose
// create in this job store points to the same cloud profile, and, with the stamp on, stamps of
// another V5 ID on the cloud profile (that one also covers a store that has not met the other
// V5 profiles yet). Without the stamp it reads the job store only, no OHIP call.
func sharedProfileGuard(opt PostOptions, srcID string) func(ctx context.Context, cloudID string) (string, error) {
	return func(ctx context.Context, cloudID string) (string, error) {
		v5, err := sharedInStore(ctx, opt.Store, srcID, cloudID)
		if err != nil {
			return "", err
		}
		if opt.StampType != "" {
			ks, err := opt.Cloud.ProfileKeywords(ctx, cloudID)
			if err != nil {
				return "", err
			}
			for _, id := range otherStamps(ks, opt.StampType, srcID) {
				if !slices.Contains(v5, id) {
					v5 = append(v5, id)
				}
			}
		}
		return sharedReason(v5), nil
	}
}

// sharedInStore lists the other V5 profiles whose create in this job store points to cloudID.
func sharedInStore(ctx context.Context, st *store.Store, srcID, cloudID string) ([]string, error) {
	others, err := st.CreatesWithCloudID(ctx, store.EntityProfile, cloudID)
	if err != nil {
		return nil, err
	}
	var v5 []string
	for _, o := range others {
		if o != srcID {
			v5 = append(v5, o)
		}
	}
	return v5, nil
}

// sharedReason is the guard's reason for the other V5 profiles v5 ("" = none).
func sharedReason(v5 []string) string {
	if len(v5) == 0 {
		return ""
	}
	slices.Sort(v5)
	return "it also holds the V5 profile(s) " + strings.Join(v5, ", ") + " (matched to this one cloud profile by an older version of the tool; one V5 ID belongs to one OPERA Cloud profile); " +
		"a changed export is still updated; split it: docs/shared-cloud-profiles.md"
}

// otherStamps lists the V5 IDs other than srcID whose stamp of type t is among keywords ks.
func otherStamps(ks []ohip.KeywordKey, t, srcID string) []string {
	var v5 []string
	for _, k := range ks {
		if id := strings.TrimSpace(k.Keyword); t != "" && strings.EqualFold(k.Type, t) && id != "" && id != srcID && !slices.Contains(v5, id) {
			v5 = append(v5, id)
		}
	}
	return v5
}

// hasStampType reports whether keywords ks hold a stamp of type t (any V5 ID).
func hasStampType(ks []ohip.KeywordKey, t string) (string, bool) {
	for _, k := range ks {
		if strings.EqualFold(k.Type, t) && strings.TrimSpace(k.Keyword) != "" {
			return strings.TrimSpace(k.Keyword), true
		}
	}
	return "", false
}
