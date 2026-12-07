package orchestrator

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Phase 59d: the deletes of the fake cloud, as UAT HRSSG answered them on 2026-12-07.

func (f *fakeCloud) RemoveProfileKeywords(_ context.Context, id string, body []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	var b transform.RemoveKeywordsBody
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	for _, k := range b.ProfileDetails.Keywords.Keyword {
		f.kwDels = append(f.kwDels, k.Type+"="+k.Keyword)
		f.keywords[id] = slices.DeleteFunc(f.keywords[id], func(h ohip.KeywordKey) bool { return h.Type == k.Type && h.Keyword == k.Keyword })
	}
	return nil
}

func (f *fakeCloud) DeletePreference(_ context.Context, id string, k ohip.PreferenceKey, global bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	scope := "hotel"
	if global {
		scope = "global"
	}
	f.prefDels = append(f.prefDels, k.Type+"/"+k.Value+" "+scope)
	f.prefs[id] = slices.DeleteFunc(f.prefs[id], func(h ohip.ProfilePreference) bool { return h.PreferenceKey == k })
	return nil
}

func (f *fakeCloud) DeleteNegotiatedRate(_ context.Context, id string, k ohip.NegotiatedKey) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.negDels = append(f.negDels, k.RatePlan+" "+k.Start)
	f.negotiated[id] = slices.DeleteFunc(f.negotiated[id], func(h ohip.NegotiatedKey) bool { return h.RatePlan == k.RatePlan && h.Start == k.Start })
	return nil
}

// DeleteARAccount refuses with arDelErr (an open balance on UAT: FOF00316), else removes it.
func (f *fakeCloud) DeleteARAccount(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.arDels = append(f.arDels, id)
	if f.arDelErr != nil {
		return f.arDelErr
	}
	f.accounts = slices.DeleteFunc(f.accounts, func(a ohip.ARAccount) bool { return a.ID == id })
	return nil
}

const resyncV5 = "59401"

// resyncAgentFile writes a travel agent export (made-up name, AJM) holding the given parts.
func resyncAgentFile(t *testing.T, dir, parts string) string {
	t.Helper()
	path := filepath.Join(dir, "agent-59d.xml")
	writeTestFile(t, path, `<?xml version="1.0" encoding="UTF-8"?><Profile xmlns="profile.fidelio.5.0" profileType="TRAVEL">`+
		`<IndividualName><nameSur>Resync Travel</nameSur></IndividualName><primaryLanguageID>E</primaryLanguageID>`+
		parts+`<mfResort>AJM</mfResort><mfResortProfileID>`+resyncV5+`</mfResortProfileID></Profile>`)
	return path
}

func keywordsXML(values ...string) string {
	s := "<Keywords>"
	for _, v := range values {
		s += `<Keyword type="KEY" value="` + v + `" action="UPDATE"/>`
	}
	return s + "</Keywords>"
}

func prefsXML(codes ...string) string {
	s := "<SpecialRequests>"
	for _, c := range codes {
		s += `<SpecialRequest mfSpecialRequestType="SPE"><requestCode>` + c + `</requestCode><mfResort>AJM</mfResort></SpecialRequest>`
	}
	return s + "</SpecialRequests>"
}

func negotiatedXML(start string) string {
	return "<ResortNegotiatedRates><NegotiatedRate><mfResort>AJM</mfResort><rateCode>AACB</rateCode>" +
		"<rateBeginDate>" + start + "</rateBeginDate><rateEndDate>2026-12-31</rateEndDate></NegotiatedRate></ResortNegotiatedRates>"
}

const commissionXML = `<ResortCommissions><ResortCommission><mfResort>AJM</mfResort><commissionPlanCode>NON</commissionPlanCode><mfCommissionCurrencyCode>SGD</mfCommissionCurrencyCode></ResortCommission></ResortCommissions>`

func routingXML(codes ...string) string {
	s := "<ProfRoutingInstructions>"
	for _, c := range codes {
		s += `<ProfRoutingInstruction routingCode="` + c + `"><mfResort>AJM</mfResort></ProfRoutingInstruction>`
	}
	return s + "</ProfRoutingInstructions>"
}

// resyncOptions: updateChangedRecords on, the test keyword mapping and the commission lists.
func resyncOptions(t *testing.T, st *store.Store, cloud Cloud) PostOptions {
	t.Helper()
	opt := withKeywordMapping(t, commissionOptions(t, st, cloud))
	opt.UpdateChanged = true
	return opt
}

// TestProfileResync is the phase 59d acceptance offline: a later export of an agent created by
// this job store adds the values it gained once, deletes the values it lost once, and a re-run of
// the same export makes no call.
func TestProfileResync(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	dir := t.TempDir()
	st := openStore(t, filepath.Join(dir, "store.db"))
	first := keywordsXML("AGO") + prefsXML("NS", "B1") + negotiatedXML("2026-01-01") + commissionXML + routingXML("RB", "RO")
	file := resyncAgentFile(t, dir, first)
	res, err := Post(ctx, []string{file}, resyncOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	id, _, _ := st.DstID(ctx, store.EntityProfile, resyncV5)
	for name, c := range map[string]*ARCounts{"keywords": res.Keywords, "preferences": res.Preferences, "negotiated": res.Negotiated, "commission": res.Commissions, "routing": res.ProfileRouting} {
		if c == nil || *c != (ARCounts{Created: 1}) {
			t.Fatalf("run 1 %s: %+v; %v", name, c, errorsOf(res.Problems))
		}
	}

	// The later export: keyword BKG added, B1 and RO gone, the rate's start moved, no commission.
	resyncAgentFile(t, dir, keywordsXML("AGO", "BKG")+prefsXML("NS")+negotiatedXML("2026-02-01")+routingXML("RB"))
	kwPuts, prefPosts, negPosts := cloud.kwPuts, cloud.prefPosts, cloud.negPosts
	res, _ = Post(ctx, []string{file}, resyncOptions(t, st, cloud))
	if len(errorsOf(res.Problems)) > 0 {
		t.Fatalf("run 2 errors: %v", errorsOf(res.Problems))
	}
	if cloud.kwPuts != kwPuts+1 || !slices.Contains(cloud.keywords[id], ohip.KeywordKey{Type: "V5MIG", Keyword: "BKG"}) || len(cloud.kwDels) != 0 {
		t.Errorf("keyword added: %d puts, %v, deleted %v", cloud.kwPuts-kwPuts, cloud.keywords[id], cloud.kwDels)
	}
	if cloud.prefPosts != prefPosts || !slices.Equal(cloud.prefDels, []string{"SPECIALS/B1 hotel"}) || len(cloud.prefs[id]) != 1 {
		t.Errorf("preference: %d posts, deleted %v, left %v", cloud.prefPosts-prefPosts, cloud.prefDels, cloud.prefs[id])
	}
	if cloud.negPosts != negPosts+1 || !slices.Equal(cloud.negDels, []string{"AACB 2026-01-01"}) ||
		!slices.Equal(cloud.negotiated[id], []ohip.NegotiatedKey{{RatePlan: "AACB", Start: "2026-02-01", End: "2026-12-31"}}) {
		t.Errorf("negotiated: %d posts, deleted %v, left %v", cloud.negPosts-negPosts, cloud.negDels, cloud.negotiated[id])
	}
	if len(cloud.commDels) != 1 || len(cloud.commissions[id]) != 0 {
		t.Errorf("commission: deleted %v, left %v", cloud.commDels, cloud.commissions[id])
	}
	if got := cloud.cashiering[id]; len(got) != 1 || !slices.Equal(got[0].Codes, []string{"RB"}) {
		t.Errorf("routing left %+v", got)
	}
	// A step that deleted a value counts as updated (the commission was only deleted, not created);
	// the keywords only added one.
	for name, c := range map[string]*ARCounts{"keywords": res.Keywords, "preferences": res.Preferences, "negotiated": res.Negotiated, "commission": res.Commissions, "routing": res.ProfileRouting} {
		want := ARCounts{Updated: 1}
		if name == "keywords" {
			want = ARCounts{Created: 1}
		}
		if c == nil || *c != want {
			t.Errorf("run 2 %s: %+v, want %+v", name, c, want)
		}
	}
	for _, w := range []string{"preference SPECIALS/B1 deleted from profile", "negotiated rate AACB 2026-01-01..2026-12-31 deleted", "commission account NON", "routing code RO deleted"} {
		if !hasProblem(res.Problems, w) {
			t.Errorf("no warning %q: %v", w, res.Problems)
		}
	}

	// The same export again: nothing is read or sent by the steps.
	calls := []int{cloud.kwPuts, cloud.prefPosts, cloud.negPosts, len(cloud.kwDels), len(cloud.prefDels), len(cloud.negDels), len(cloud.commDels), cloud.cashPuts, cloud.commPuts, cloud.kwReads}
	res, _ = Post(ctx, []string{file}, resyncOptions(t, st, cloud))
	again := []int{cloud.kwPuts, cloud.prefPosts, cloud.negPosts, len(cloud.kwDels), len(cloud.prefDels), len(cloud.negDels), len(cloud.commDels), cloud.cashPuts, cloud.commPuts, cloud.kwReads}
	if !slices.Equal(calls, again) {
		t.Errorf("unchanged export made calls: before %v after %v; %v", calls, again, res.Problems)
	}
}

// TestProfileResyncAllRemoved: an export without any value left for a step deletes every value
// OPERA Cloud holds for it: the keywords (never the V5 ID stamp), the routing codes (an empty
// entry, as UAT accepts it).
func TestProfileResyncAllRemoved(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	dir := t.TempDir()
	st := openStore(t, filepath.Join(dir, "store.db"))
	file := resyncAgentFile(t, dir, keywordsXML("AGO")+routingXML("RB"))
	if res, _ := Post(ctx, []string{file}, resyncOptions(t, st, cloud)); res.Keywords == nil || res.ProfileRouting == nil {
		t.Fatalf("run 1: %+v %+v", res.Keywords, res.ProfileRouting)
	}
	id, _, _ := st.DstID(ctx, store.EntityProfile, resyncV5)
	cloud.keywords[id] = append(cloud.keywords[id], ohip.KeywordKey{Type: "HRSV5", Keyword: resyncV5}) // the V5 ID stamp

	resyncAgentFile(t, dir, "")
	opt := resyncOptions(t, st, cloud)
	opt.StampType = "HRSV5"
	res, _ := Post(ctx, []string{file}, opt)
	if !slices.Equal(cloud.kwDels, []string{"V5MIG=AGO"}) || !slices.Equal(cloud.keywords[id], []ohip.KeywordKey{{Type: "HRSV5", Keyword: resyncV5}}) {
		t.Errorf("keywords: deleted %v, left %v; %v", cloud.kwDels, cloud.keywords[id], errorsOf(res.Problems))
	}
	if got := cloud.cashiering[id]; len(got) != 1 || len(got[0].Codes) != 0 || !strings.Contains(cloud.cashBodies[len(cloud.cashBodies)-1], `"billingInstructions":[]`) {
		t.Errorf("routing: %+v, last body %s", got, cloud.cashBodies[len(cloud.cashBodies)-1])
	}
	for _, step := range []string{store.StepKeywords, store.StepProfileRouting} {
		if j, _, _ := st.Get(ctx, store.EntityProfile, resyncV5, step); j.Status != store.Done {
			t.Errorf("%s job %+v", step, j)
		}
	}
}

// TestProfileResyncSetAsideNoStep: with updateChangedRecords off the changed export is set
// aside (UPDATE) and no step runs; a refused update opens nothing either.
func TestProfileResyncSetAsideNoStep(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []string{"set aside", "update refused"} {
		t.Run(tc, func(t *testing.T) {
			cloud := newFakeCloud()
			dir := t.TempDir()
			st := openStore(t, filepath.Join(dir, "store.db"))
			file := resyncAgentFile(t, dir, keywordsXML("AGO")+prefsXML("NS", "B1"))
			Post(ctx, []string{file}, resyncOptions(t, st, cloud))
			resyncAgentFile(t, dir, keywordsXML("BKG")+prefsXML("NS"))
			changeFile(t, file, "<nameSur>Resync Travel</nameSur>", "<nameSur>Resync Travel Changed</nameSur>")
			opt := resyncOptions(t, st, cloud)
			if tc == "set aside" {
				opt.UpdateChanged = false
			} else {
				cloud.profilePutErr = func(int) (error, bool) {
					return &ohip.HTTPError{Op: "putProfile", Status: 400, Detail: "refused"}, false
				}
			}
			kwPuts, kwReads := cloud.kwPuts, cloud.kwReads
			res, _ := Post(ctx, []string{file}, opt)
			if cloud.kwPuts != kwPuts || cloud.kwReads != kwReads || len(cloud.kwDels)+len(cloud.prefDels) != 0 || (res.Keywords != nil && *res.Keywords != (ARCounts{Existing: 1})) {
				t.Errorf("steps ran: %d puts, %d reads, deleted %v %v, %+v", cloud.kwPuts-kwPuts, cloud.kwReads-kwReads, cloud.kwDels, cloud.prefDels, res.Keywords)
			}
			for _, step := range []string{store.StepKeywords, store.StepPreferences} {
				if j, _, _ := st.Get(ctx, store.EntityProfile, resyncV5, step); j.Status != store.Done {
					t.Errorf("%s job reopened: %+v", step, j)
				}
			}
		})
	}
}

// TestProfileResyncMatchedAddsOnly: a profile the job store matched rather than created gets the
// values it lacks, nothing is deleted (decisions.md 2026-12-07 (2)).
func TestProfileResyncMatchedAddsOnly(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	dir := t.TempDir()
	st := openStore(t, filepath.Join(dir, "store.db"))
	file := resyncAgentFile(t, dir, keywordsXML("AGO"))
	Post(ctx, []string{file}, resyncOptions(t, st, cloud))
	if err := st.SetMark(ctx, store.EntityProfile, resyncV5, store.StepCreate, store.MarkMatched); err != nil {
		t.Fatal(err)
	}
	id, _, _ := st.DstID(ctx, store.EntityProfile, resyncV5)
	resyncAgentFile(t, dir, keywordsXML("BKG"))
	res, _ := Post(ctx, []string{file}, resyncOptions(t, st, cloud))
	if len(cloud.kwDels) != 0 || !slices.Contains(cloud.keywords[id], ohip.KeywordKey{Type: "V5MIG", Keyword: "BKG"}) || !slices.Contains(cloud.keywords[id], ohip.KeywordKey{Type: "V5MIG", Keyword: "AGO"}) {
		t.Errorf("matched: deleted %v, keywords %v; %v", cloud.kwDels, cloud.keywords[id], errorsOf(res.Problems))
	}
}

// TestARNumberChanged (decision Q4): a changed AR number deletes the old account, then creates
// the new one; a refused delete (an open balance) still creates the new one, with a warning
// naming the old account.
func TestARNumberChanged(t *testing.T) {
	ctx := context.Background()
	for _, refused := range []bool{false, true} {
		cloud := newFakeCloud()
		_, files := copySamples(t, "11214") // CORPORATE, mfARNumber CC0001
		st := openStore(t, filepath.Join(t.TempDir(), "s.db"))
		opt := postOptions(t, st, cloud)
		opt.UpdateChanged = true
		if res, _ := Post(ctx, files, opt); res.ARAccounts.Created != 1 {
			t.Fatalf("run 1: %+v", res.ARAccounts)
		}
		old := cloud.accounts[0].ID
		if refused {
			cloud.arDelErr = &ohip.HTTPError{Op: "deleteAccount", Status: 400, Detail: "Account " + old + " at property AJM has an open balance and cannot be deleted.; FOF00316"}
		}
		changeFile(t, files[0], "CC0001", "CC0099")
		res, _ := Post(ctx, files, opt)
		var nos []string
		for _, a := range cloud.accounts {
			nos = append(nos, a.AccountNo)
		}
		j, _, _ := st.Get(ctx, store.EntityProfile, "11214", store.StepARAccount)
		if res.ARAccounts.Created != 1 || !slices.Equal(cloud.arDels, []string{old}) || j.Status != store.Done || j.DstID == old {
			t.Errorf("refused %v: %+v, deleted %v, job %+v; %v", refused, res.ARAccounts, cloud.arDels, j, errorsOf(res.Problems))
		}
		wantNos, warn := []string{"CC0099"}, "the old AR account "+old+" is deleted"
		if refused {
			wantNos, warn = []string{"CC0001", "CC0099"}, "the old AR account "+old+" could not be deleted"
		}
		if !slices.Equal(nos, wantNos) || !hasProblem(res.Problems, warn) {
			t.Errorf("refused %v: accounts %v; %v", refused, nos, res.Problems)
		}
	}
}

// TestARNumberRemoved: an export without its AR number any more keeps the account, with a warning.
func TestARNumberRemoved(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	_, files := copySamples(t, "11214")
	st := openStore(t, filepath.Join(t.TempDir(), "s.db"))
	opt := postOptions(t, st, cloud)
	opt.UpdateChanged = true
	Post(ctx, files, opt)
	for range 3 { // the number, and in two ResortARs rows
		changeFile(t, files[0], "CC0001", "")
	}
	res, _ := Post(ctx, files, opt)
	j, _, _ := st.Get(ctx, store.EntityProfile, "11214", store.StepARAccount)
	if len(cloud.arDels) != 0 || len(cloud.accounts) != 1 || j.Status != store.Done || !hasProblem(res.Problems, "has no AR number any more") {
		t.Errorf("deleted %v, accounts %v, job %+v; %v", cloud.arDels, cloud.accounts, j, res.Problems)
	}
}

// TestDryRunProfileResync: the dry run names the steps the post reads again and plans their adds.
func TestDryRunProfileResync(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	dir := t.TempDir()
	st := openStore(t, filepath.Join(dir, "store.db"))
	file := resyncAgentFile(t, dir, keywordsXML("AGO")+routingXML("RB", "RO"))
	Post(ctx, []string{file}, resyncOptions(t, st, cloud))
	resyncAgentFile(t, dir, keywordsXML("AGO", "BKG")+routingXML("RB"))
	opt := options(t, 1, st)
	opt.Profile = resyncOptions(t, st, cloud).Profile
	opt.UpdateChanged = true
	plan, err := BuildPlan(ctx, []string{file}, opt)
	if err != nil {
		t.Fatal(err)
	}
	var ops []string
	for _, r := range plan.Requests {
		ops = append(ops, r.Operation)
	}
	if !slices.Contains(ops, "changeProfileCashieringDetails") || !hasProblem(plan.Problems, "own steps (keywords, profile routing) are read again at post time") {
		t.Errorf("ops %v; %v", ops, plan.Problems)
	}
}

// TestPostProfileUpdateDuplicateRemoved (decisions.md 2026-12-07 (4)): a changed export of a
// profile whose cloud copy holds a phone twice removes the copy id-only with its own putProfile,
// read back before the update; the read-back of the update then counts one phone less.
func TestPostProfileUpdateDuplicateRemoved(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	_, files := copySamples(t, "15470")
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	opt := postOptions(t, st, cloud)
	opt.UpdateChanged = true
	if res, _ := Post(ctx, files, opt); res.Profiles.Created != 1 {
		t.Fatalf("create: %+v", res.Profiles)
	}
	j, _, _ := st.Get(ctx, store.EntityProfile, "15470", store.StepCreate)
	// A copy of the first phone, as a second post or a hand entry leaves it.
	var m map[string]any
	json.Unmarshal(cloud.profiles[j.DstID], &m)
	list := m["telephones"].(map[string]any)["telephoneInfo"].([]any)
	dup := map[string]any{"id": "PHDUP", "type": "Telephone", "telephone": list[0].(map[string]any)["telephone"]}
	m["telephones"].(map[string]any)["telephoneInfo"] = append(list, dup)
	cloud.profiles[j.DstID], _ = json.Marshal(m)

	changeFile(t, files[0], "66 2 55 2940", "66 2 55 2999")
	puts := cloud.profilePuts
	res, _ := Post(ctx, files, opt)
	if res.Profiles.Updated != 1 || cloud.profilePuts != puts+2 || len(errorsOf(res.Problems)) > 0 {
		t.Fatalf("update: %+v, %d PUTs; %v", res.Profiles, cloud.profilePuts-puts, errorsOf(res.Problems))
	}
	if body := cloud.profilePutBodies[puts]; !strings.Contains(body, `{"id":"PHDUP","type":"Telephone"}`) {
		t.Errorf("removal body %s", body)
	}
	after := cloud.stored(t, j.DstID)
	for _, r := range after.Records[transform.KindTelephone] {
		if r.ID == "PHDUP" {
			t.Errorf("duplicate still there")
		}
	}
	if len(after.Records[transform.KindTelephone]) != 3 || !hasProblem(res.Problems, "the copy with cloud id PHDUP is removed") {
		t.Errorf("%d phones; %v", len(after.Records[transform.KindTelephone]), res.Problems)
	}
}
