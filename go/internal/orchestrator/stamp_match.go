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
// stamp. A cloud profile this job store did not create is updated add-only ("first hotel wins");
// one it created keeps the whole-record update of 19b.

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

// sharedProfileGuard is the guard of a profile update (phase 48, user 2026-11-29): a cloud
// profile that holds more than one V5 profile is not updated, since each V5 profile would write
// its own data onto it (a production profile held 25 V5 ID stamps). Two checks: another V5 ID
// whose create in this job store points to the same cloud profile, and stamps of another V5 ID
// of the stamp type on the cloud profile (that one also covers a store that has not met the
// other V5 profiles yet).
func sharedProfileGuard(opt PostOptions, srcID string) func(ctx context.Context, cloudID string) (string, error) {
	return func(ctx context.Context, cloudID string) (string, error) {
		others, err := opt.Store.CreatesWithCloudID(ctx, store.EntityProfile, cloudID)
		if err != nil {
			return "", err
		}
		var v5 []string
		for _, o := range others {
			if o != srcID {
				v5 = append(v5, o)
			}
		}
		ks, err := opt.Cloud.ProfileKeywords(ctx, cloudID)
		if err != nil {
			return "", err
		}
		for _, k := range ks {
			if id := strings.TrimSpace(k.Keyword); strings.EqualFold(k.Type, opt.StampType) && id != srcID && !slices.Contains(v5, id) {
				v5 = append(v5, id)
			}
		}
		if len(v5) == 0 {
			return "", nil
		}
		slices.Sort(v5)
		return "it also holds the V5 profile(s) " + strings.Join(v5, ", ") + "; each would write its own data onto it: merge or split it in OPERA Cloud", nil
	}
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
