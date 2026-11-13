package orchestrator

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
)

// stampOptions turns the V5 ID stamp on (phase 22b): the transform adds the keyword, the post
// searches for it first.
func stampOptions(t *testing.T, st *store.Store, cloud Cloud) PostOptions {
	t.Helper()
	o := postOptions(t, st, cloud)
	o.Profile.V5IDKeywordType, o.StampType = "V5ID", "V5ID"
	return o
}

func hasStamp(cloud *fakeCloud, profileID, v5 string) bool {
	return slices.Contains(cloud.keywords[profileID], ohip.KeywordKey{Type: "V5ID", Keyword: v5})
}

// TestStampAddedOnCreate: a created profile gets its V5 ID as a keyword (keywords step).
func TestStampAddedOnCreate(t *testing.T) {
	ctx := context.Background()
	_, files := copySamples(t, "49463")
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(ctx, files, stampOptions(t, st, cloud))
	id, _, _ := st.DstID(ctx, store.EntityProfile, "49463")
	if res.Profiles.Created != 1 || res.Keywords == nil || res.Keywords.Created != 1 || !hasStamp(cloud, id, "49463") {
		t.Errorf("%+v %+v, keywords of %s: %v; %v", res.Profiles, res.Keywords, id, cloud.keywords[id], errorsOf(res.Problems))
	}
	if cloud.keywordSearches != 1 {
		t.Errorf("%d keyword searches, want 1", cloud.keywordSearches)
	}
}

// TestStampAddedOnMatch: a profile matched by its identity (created before the stamp was on)
// gets the stamp too.
func TestStampAddedOnMatch(t *testing.T) {
	ctx := context.Background()
	_, files := copySamples(t, "49463")
	cloud := seedCopies(t, files, 1, func(int, map[string]any) {})
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(ctx, files, stampOptions(t, st, cloud))
	if res.Profiles != (PostCounts{Matched: 1}) || cloud.creates != 0 || !hasStamp(cloud, "100", "49463") {
		t.Errorf("%+v, %d creates, keywords %v; %v", res.Profiles, cloud.creates, cloud.keywords, errorsOf(res.Problems))
	}
}

// TestStampFoundFirst: the profile was changed in OPERA Cloud after the migration (another
// e-mail), so the identity no longer matches; a new job store still finds it by the stamp.
func TestStampFoundFirst(t *testing.T) {
	ctx := context.Background()
	_, files := copySamples(t, "49463")
	cloud := newFakeCloud()
	Post(ctx, files, stampOptions(t, openStore(t, filepath.Join(t.TempDir(), "a.db")), cloud))
	var id string
	for k := range cloud.profiles {
		id = k
	}
	var m map[string]any
	json.Unmarshal(cloud.profiles[id], &m)
	m["emails"] = map[string]any{"emailInfo": []any{map[string]any{"email": map[string]any{"emailAddress": "changed@example.com"}}}}
	cloud.profiles[id], _ = json.Marshal(m)
	creates := cloud.creates

	st := openStore(t, filepath.Join(t.TempDir(), "b.db"))
	res, _ := Post(ctx, files, stampOptions(t, st, cloud))
	got, _, _ := st.DstID(ctx, store.EntityProfile, "49463")
	if res.Profiles != (PostCounts{Matched: 1}) || cloud.creates != creates || got != id {
		t.Errorf("%+v, %d new creates, matched %q want %q; %v", res.Profiles, cloud.creates-creates, got, id, errorsOf(res.Problems))
	}
	// Without the stamp the changed profile is another person: a second profile.
	cloud.creates = 0
	res, _ = Post(ctx, files, postOptions(t, openStore(t, filepath.Join(t.TempDir(), "c.db")), cloud))
	if res.Profiles.Created != 1 || cloud.creates != 1 {
		t.Errorf("no stamp: %+v", res.Profiles)
	}
}

// TestStampKeywordOfAnotherType: a profile holding the V5 ID under another keyword type is not
// a stamp match (the search filters on the value only).
func TestStampKeywordOfAnotherType(t *testing.T) {
	ctx := context.Background()
	_, files := copySamples(t, "49463")
	cloud := seedCopies(t, files, 1, func(_ int, m map[string]any) { delete(m, "emails") })
	cloud.keywords = map[string][]ohip.KeywordKey{"100": {{Type: "OTHER", Keyword: "49463"}}}
	res, _ := Post(ctx, files, stampOptions(t, openStore(t, filepath.Join(t.TempDir(), "s.db")), cloud))
	if res.Profiles.Created != 1 || cloud.creates != 1 {
		t.Errorf("%+v, %d creates", res.Profiles, cloud.creates)
	}
}

// TestNoStampWhenSettingEmpty: setting off: no keyword search and no keyword step.
func TestNoStampWhenSettingEmpty(t *testing.T) {
	ctx := context.Background()
	_, files := copySamples(t, "49463")
	cloud := newFakeCloud()
	res, _ := Post(ctx, files, postOptions(t, openStore(t, filepath.Join(t.TempDir(), "s.db")), cloud))
	if res.Profiles.Created != 1 || cloud.keywordSearches != 0 || res.Keywords != nil || cloud.kwPuts != 0 {
		t.Errorf("%+v, %d keyword searches, keywords %+v, %d puts", res.Profiles, cloud.keywordSearches, res.Keywords, cloud.kwPuts)
	}
}
