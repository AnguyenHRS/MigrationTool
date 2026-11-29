package orchestrator

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Phase 48: the V5 ID stamp first, then the strict identity match among unstamped profiles; a
// profile this store did not create is updated add-only, one it created whole.

// udf05 is a UDF block added to sample 49463 (which holds UDFC10 only).
const udf05 = `<Udf xmlns="udf.fidelio.2.0"><UdfDefinition xmlns="udfdefinition.fidelio.2.0"><pmsTableName>NAME</pmsTableName><pmsColumnName>UDFC05</pmsColumnName></UdfDefinition><udfValue>NEW05</udfValue></Udf></Udfs>`

// editCloud changes one stored fake profile.
func editCloud(t *testing.T, cloud *fakeCloud, id string, change func(m map[string]any)) {
	t.Helper()
	cloud.mu.Lock()
	defer cloud.mu.Unlock()
	var m map[string]any
	if err := json.Unmarshal(cloud.profiles[id], &m); err != nil {
		t.Fatal(err)
	}
	change(m)
	cloud.profiles[id], _ = json.Marshal(m)
}

func onlyProfile(t *testing.T, cloud *fakeCloud) string {
	t.Helper()
	if len(cloud.profiles) != 1 {
		t.Fatalf("%d cloud profiles", len(cloud.profiles))
	}
	for id := range cloud.profiles {
		return id
	}
	return ""
}

func compact(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func lastPut(cloud *fakeCloud) string {
	cloud.mu.Lock()
	defer cloud.mu.Unlock()
	if len(cloud.profilePutBodies) == 0 {
		return ""
	}
	return cloud.profilePutBodies[len(cloud.profilePutBodies)-1]
}

func warned(ps []Issue, sub string) bool {
	for _, p := range ps {
		if p.Severity == transform.SeverityWarning && strings.Contains(p.Problem, sub) {
			return true
		}
	}
	return false
}

// TestStampMatchAddOnly: another job store (another hotel, another computer) finds the profile
// by its stamp and adds only what OPERA Cloud lacks: the phone removed in the cloud and the new
// UDFC05; UDFC10, which differs, is kept with a warning; the home hotel is not sent. A re-run
// sends nothing.
func TestStampMatchAddOnly(t *testing.T) {
	ctx := context.Background()
	_, files := copySamples(t, "49463")
	cloud := newFakeCloud()
	Post(ctx, files, stampOptions(t, openStore(t, filepath.Join(t.TempDir(), "a.db")), cloud))
	id := onlyProfile(t, cloud)
	editCloud(t, cloud, id, func(m map[string]any) {
		delete(m, "telephones")
		m["userDefinedFields"] = map[string]any{"characterUDFs": []any{map[string]any{"name": "UDFC10", "value": "SET BY HOTEL A"}}}
	})
	changeFile(t, files[0], "</Udfs>", udf05)
	creates, puts := cloud.creates, cloud.profilePuts

	st := openStore(t, filepath.Join(t.TempDir(), "b.db"))
	res, _ := Post(ctx, files, stampOptions(t, st, cloud))
	if res.Profiles != (PostCounts{Matched: 1}) || cloud.creates != creates {
		t.Fatalf("%+v, %d new creates; %v", res.Profiles, cloud.creates-creates, errorsOf(res.Problems))
	}
	if cloud.profilePuts != puts+1 {
		t.Fatalf("want one add-only putProfile, got %d", cloud.profilePuts-puts)
	}
	body := lastPut(cloud)
	for _, s := range []string{`"UDFC05"`, `"NEW05"`, `91784232`} {
		if !strings.Contains(body, s) {
			t.Errorf("add-only body lacks %s:\n%s", s, body)
		}
	}
	for _, s := range []string{"UDFC10", "registeredProperty", "requestForHotel", "statusCode", "profileType", "von_88@hotmail.com", `"id":"ADDR`, `"id":"EM`} {
		if strings.Contains(body, s) {
			t.Errorf("add-only body holds %s:\n%s", s, body)
		}
	}
	if !warned(res.Problems, `UDF UDFC10 differs in OPERA Cloud ("SET BY HOTEL A", V5 "49463")`) {
		t.Errorf("no warning for the differing UDF: %+v", res.Problems)
	}
	j, _, _ := st.Get(ctx, store.EntityProfile, "49463", store.StepCreate)
	u, _, _ := st.Get(ctx, store.EntityProfile, "49463", store.StepUpdate)
	if j.Mark != store.MarkMatched || u.Status != store.Done {
		t.Errorf("create mark %q, update job %+v", j.Mark, u)
	}

	res, _ = Post(ctx, files, stampOptions(t, st, cloud))
	if res.Profiles != (PostCounts{Skipped: 1}) || cloud.profilePuts != puts+1 {
		t.Errorf("re-run: %+v, %d puts", res.Profiles, cloud.profilePuts-puts)
	}
}

// TestStampChangedExportWholeRecord: a profile this store created is updated whole when its
// export changes, also with updateChangedRecords off.
func TestStampChangedExportWholeRecord(t *testing.T) {
	ctx := context.Background()
	_, files := copySamples(t, "49463")
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "a.db"))
	opt := stampOptions(t, st, cloud)
	if opt.UpdateChanged {
		t.Fatal("the test needs updateChangedRecords off")
	}
	Post(ctx, files, opt)
	changeFile(t, files[0], "</Udfs>", udf05)
	res, _ := Post(ctx, files, opt)
	if res.Profiles != (PostCounts{Updated: 1}) {
		t.Fatalf("%+v; %v", res.Profiles, errorsOf(res.Problems))
	}
	if body := lastPut(cloud); !strings.Contains(body, "requestForHotel") || !strings.Contains(body, "UDFC05") || !strings.Contains(body, "UDFC10") {
		t.Errorf("want the whole record:\n%s", body)
	}
}

// TestStampIdentityUnstampedOnly: no stamp found, the identity match takes only a cloud profile
// without a stamp; a copy stamped with another V5 ID is that V5 profile's: created beside it,
// with a warning.
func TestStampIdentityUnstampedOnly(t *testing.T) {
	ctx := context.Background()
	_, files := copySamples(t, "49463")
	cloud := seedCopies(t, files, 2, func(int, map[string]any) {})
	cloud.keywords = map[string][]ohip.KeywordKey{"100": {{Type: "V5ID", Keyword: "777"}}}
	st := openStore(t, filepath.Join(t.TempDir(), "a.db"))
	res, _ := Post(ctx, files, stampOptions(t, st, cloud))
	got, _, _ := st.DstID(ctx, store.EntityProfile, "49463")
	if res.Profiles != (PostCounts{Matched: 1}) || got != "101" || !hasStamp(cloud, "101", "49463") || cloud.creates != 0 {
		t.Errorf("%+v, matched %q, keywords %v; %v", res.Profiles, got, cloud.keywords, errorsOf(res.Problems))
	}

	cloud = seedCopies(t, files, 1, func(int, map[string]any) {})
	cloud.keywords = map[string][]ohip.KeywordKey{"100": {{Type: "V5ID", Keyword: "777"}}}
	res, _ = Post(ctx, files, stampOptions(t, openStore(t, filepath.Join(t.TempDir(), "b.db")), cloud))
	if res.Profiles.Created != 1 || cloud.creates != 1 || !warned(res.Problems, "carry the V5 ID stamp of another V5 profile: 100 (V5ID=777)") {
		t.Errorf("%+v, %d creates; %+v", res.Profiles, cloud.creates, res.Problems)
	}
}

// TestStampSharedProfileGuard: a cloud profile that carries the stamps of two V5 profiles is
// matched but never updated; the warning names the other V5 ID.
func TestStampSharedProfileGuard(t *testing.T) {
	ctx := context.Background()
	_, files := copySamples(t, "49463")
	cloud := seedCopies(t, files, 1, func(_ int, m map[string]any) { delete(m, "telephones") })
	cloud.keywords = map[string][]ohip.KeywordKey{"100": {{Type: "V5ID", Keyword: "555"}, {Type: "V5ID", Keyword: "49463"}}}
	st := openStore(t, filepath.Join(t.TempDir(), "a.db"))
	// Phase 47: the update right after the match is not guarded (add-only: the phone is added).
	res, _ := Post(ctx, files, stampOptions(t, st, cloud))
	if res.Profiles != (PostCounts{Matched: 1}) || cloud.profilePuts != 1 || warned(res.Problems, "also holds") {
		t.Errorf("match: %+v, %d puts; %v", res.Profiles, cloud.profilePuts, res.Problems)
	}
	// A re-send of the unchanged export is: the cloud profile holds 555 too.
	o := stampOptions(t, st, cloud)
	o.UpdateChanged, o.ResendUnchanged = true, true
	res, _ = Post(ctx, files, o)
	if res.Profiles != (PostCounts{Skipped: 1}) || cloud.profilePuts != 1 {
		t.Errorf("re-send: %+v, %d puts; %v", res.Profiles, cloud.profilePuts, errorsOf(res.Problems))
	}
	if !warned(res.Problems, "also holds the V5 profile(s) 555") || !warned(res.Problems, "docs/shared-cloud-profiles.md") {
		t.Errorf("no guard warning: %+v", res.Problems)
	}
}

// TestStampAddOnlyRetried: an add-only update refused right after the match is sent again on
// the next run, although the export did not change.
func TestStampAddOnlyRetried(t *testing.T) {
	ctx := context.Background()
	_, files := copySamples(t, "49463")
	cloud := seedCopies(t, files, 1, func(_ int, m map[string]any) { delete(m, "telephones") })
	cloud.keywords = map[string][]ohip.KeywordKey{"100": {{Type: "V5ID", Keyword: "49463"}}}
	cloud.profilePutErr = func(n int) (error, bool) {
		if n == 1 {
			return &ohip.HTTPError{Op: "putProfile", Status: 400, Detail: "refused"}, false
		}
		return nil, false
	}
	st := openStore(t, filepath.Join(t.TempDir(), "a.db"))
	res, _ := Post(ctx, files, stampOptions(t, st, cloud))
	if res.Profiles.UpdateFailed != 1 {
		t.Fatalf("%+v; %v", res.Profiles, errorsOf(res.Problems))
	}
	res, _ = Post(ctx, files, stampOptions(t, st, cloud))
	if res.Profiles.Updated != 1 || cloud.profilePuts != 2 || !strings.Contains(lastPut(cloud), "91784232") {
		t.Errorf("retry: %+v, %d puts; %v", res.Profiles, cloud.profilePuts, errorsOf(res.Problems))
	}
}

// TestStampUnknownCreateStampedNotOurs: a create without an answer is verified by the identity
// search, which never takes a profile stamped with another V5 ID for this one's create.
func TestStampUnknownCreateStampedNotOurs(t *testing.T) {
	ctx := context.Background()
	_, files := copySamples(t, "49463")
	cloud := seedCopies(t, files, 1, func(int, map[string]any) {})
	cloud.keywords = map[string][]ohip.KeywordKey{"100": {{Type: "V5ID", Keyword: "777"}}}
	cloud.createErr = func(int) (error, bool) { return gatewayTimeout, false }
	st := openStore(t, filepath.Join(t.TempDir(), "a.db"))
	res, _ := Post(ctx, files, stampOptions(t, st, cloud))
	if res.Profiles.Unfinished != 1 || cloud.creates != 1 {
		t.Errorf("%+v, %d creates", res.Profiles, cloud.creates)
	}
	if id, ok, _ := st.DstID(ctx, store.EntityProfile, "49463"); ok {
		t.Errorf("taken %s for its own create", id)
	}
}

// TestStampPlanChangedProfile: with the stamp, the dry run plans the update of a changed profile
// also with updateChangedRecords off (the file is not set aside); a profile this store matched
// is planned add-only (no home hotel), one it created whole.
func TestStampPlanChangedProfile(t *testing.T) {
	ctx := context.Background()
	_, files := copySamples(t, "49463")
	plan := func(st *store.Store) (*Request, *Plan) {
		opt := options(t, 2, st)
		opt.Profile.V5IDKeywordType = "V5ID"
		p, err := BuildPlan(ctx, files, opt)
		if err != nil {
			t.Fatal(err)
		}
		for i, r := range p.Requests {
			if r.Operation == "putProfile" && !strings.Contains(r.Path, "{{") {
				return &p.Requests[i], p
			}
		}
		return nil, p
	}
	cloud := newFakeCloud()
	created := openStore(t, filepath.Join(t.TempDir(), "a.db"))
	Post(ctx, files, stampOptions(t, created, cloud))
	matched := openStore(t, filepath.Join(t.TempDir(), "b.db"))
	Post(ctx, files, stampOptions(t, matched, cloud))
	changeFile(t, files[0], "</Udfs>", udf05)

	r, p := plan(created)
	if r == nil || p.Changed != 0 {
		t.Fatalf("created here: %v, %d set aside", r, p.Changed)
	}
	if body := compact(t, r.Body); !strings.Contains(body, "requestForHotel") {
		t.Errorf("created here: want the whole record: %s", body)
	}
	r, p = plan(matched)
	if r == nil || p.Changed != 0 {
		t.Fatalf("matched: %v, %d set aside", r, p.Changed)
	}
	if body := compact(t, r.Body); strings.Contains(body, "requestForHotel") || !strings.Contains(body, "UDFC05") {
		t.Errorf("matched: want add-only: %s", body)
	}
}

// TestStampEmbeddedOnlyMatched: a profile copy inside a reservation file is matched by its
// stamp and never updated (decisions.md 2026-10-10).
func TestStampEmbeddedOnlyMatched(t *testing.T) {
	ctx := context.Background()
	_, files := copySamples(t, "49463")
	cloud := seedCopies(t, files, 1, func(_ int, m map[string]any) { delete(m, "telephones") })
	cloud.keywords = map[string][]ohip.KeywordKey{"100": {{Type: "V5ID", Keyword: "49463"}}}
	opt := stampOptions(t, openStore(t, filepath.Join(t.TempDir(), "a.db")), cloud)
	opt.Log = func(string, ...any) {} // Post sets it; postProfile is called directly here
	// postProfile with an embedded source: built from the same file.
	srcs, _, _, _, _, _ := collectSources(ctx, files, opt.Reservation)
	if len(srcs) != 1 {
		t.Fatalf("%d sources", len(srcs))
	}
	src := srcs[0]
	src.embedded = true
	out := postProfile(ctx, src, (&fileHashes{}).of(src.file), &keyedLocks{}, opt)
	if out.profile != outMatched || cloud.profilePuts != 0 {
		t.Errorf("outcome %s, %d puts", outcomeName(out.profile), cloud.profilePuts)
	}
}
