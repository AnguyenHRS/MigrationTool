package update

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/utility"
)

// stampCloud is a fake OPERA Cloud for the stamp removal: keywords per cloud profile. A removal
// body takes out each {type, keyword} it names, unless ignore is set (2xx, nothing removed,
// as OPERA does with a wrong body).
type stampCloud struct {
	mu     sync.Mutex
	kws    map[string][]ohip.KeywordKey
	puts   map[string][]string // cloud profile -> bodies sent
	refuse error
	ignore bool
}

func (c *stampCloud) ProfileKeywords(_ context.Context, id string) ([]ohip.KeywordKey, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]ohip.KeywordKey(nil), c.kws[id]...), nil
}

func (c *stampCloud) RemoveProfileKeywords(_ context.Context, id string, body []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.puts == nil {
		c.puts = map[string][]string{}
	}
	c.puts[id] = append(c.puts[id], string(body))
	if c.refuse != nil {
		return c.refuse
	}
	if c.ignore {
		return nil
	}
	var b struct {
		ProfileDetails struct {
			Keywords struct {
				Keyword []map[string]any `json:"keyword"`
			} `json:"keywords"`
		} `json:"profileDetails"`
	}
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	for _, k := range b.ProfileDetails.Keywords.Keyword {
		if _, ok := k["keywordDetail"]; ok {
			continue // not a removal
		}
		var keep []ohip.KeywordKey
		for _, have := range c.kws[id] {
			if have.Type != k["type"] || have.Keyword != k["keyword"] {
				keep = append(keep, have)
			}
		}
		c.kws[id] = keep
	}
	return nil
}

// migrated seeds done profile create jobs: V5 ID -> cloud ID.
func migrated(t *testing.T, st *store.Store, pairs map[string]string) {
	t.Helper()
	ctx := context.Background()
	for v5, cloud := range pairs {
		j, err := st.Enqueue(ctx, store.EntityProfile, v5, store.StepCreate, "p.xml", "h")
		if err == nil {
			j, err = st.Begin(ctx, j)
		}
		if err == nil {
			_, err = st.Done(ctx, j, cloud)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

const stampT = "HRSHK_V5"

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func stampEnv(st *store.Store, cloud *stampCloud, workers int) Env {
	typ := stampT
	return Env{Cloud: cloud, Store: st, Settings: config.Settings{V5IDKeywordType: &typ, Workers: workers}}
}

// check runs the action's check and fails the test on an error.
func check(t *testing.T, env Env) []utility.Result {
	t.Helper()
	rows, err := RemoveStamp{}.Check(context.Background(), env)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func stampFixture(t *testing.T) (*store.Store, *stampCloud) {
	st := openStore(t)
	// 29464 and 29465 were matched to one cloud profile (22a); 30001 has no stamp.
	migrated(t, st, map[string]string{"29464": "7970519", "29465": "7970519", "30001": "7970600", "30002": "7970601"})
	cloud := &stampCloud{kws: map[string][]ohip.KeywordKey{
		"7970519": {{Type: stampT, Keyword: "29464"}, {Type: stampT, Keyword: "29465"}, {Type: "V5MIG", Keyword: "BOO"}},
		"7970600": {{Type: "MASTER_ACCOUNT", Keyword: "VCHR"}},
		"7970601": {{Type: stampT, Keyword: "30002"}, {Type: stampT, Keyword: "99999"}},
	}}
	return st, cloud
}

func statuses(rows []utility.Result) string {
	var s []string
	for _, r := range rows {
		s = append(s, r.Key+":"+r.Status)
	}
	return strings.Join(s, " ")
}

// TestStampRemovalCheck: only done profile create jobs are listed; a profile is Ready when its
// cloud profile holds {stamp type, V5 ID}, Done when not.
func TestStampRemovalCheck(t *testing.T) {
	st, cloud := stampFixture(t)
	// A profile not created (failed) is not listed.
	j, _ := st.Enqueue(context.Background(), store.EntityProfile, "40000", store.StepCreate, "p.xml", "h")
	j, _ = st.Begin(context.Background(), j)
	st.Fail(context.Background(), j, "refused")
	rows := check(t, stampEnv(st, cloud, 4))
	if got, want := statuses(rows), "29464:Ready 29465:Ready 30001:Done 30002:Ready"; got != want {
		t.Errorf("statuses = %s, want %s", got, want)
	}
	if rows[0].Profile != "7970519" || rows[0].Target != stampT+"=29464" {
		t.Errorf("row = %+v", rows[0])
	}
}

// TestStampRemovalDryRunSendsNothing: the plan is one body per cloud profile, in the verified
// removal shape (type + current value, no keywordDetail), and nothing is sent.
func TestStampRemovalDryRunSendsNothing(t *testing.T) {
	st, cloud := stampFixture(t)
	env := stampEnv(st, cloud, 2)
	rows := check(t, env)
	reqs, err := RemoveStamp{}.Plan(env, rows)
	if err != nil {
		t.Fatal(err)
	}
	if len(reqs) != 2 || reqs[0].Name != "7970519" || reqs[1].Name != "7970601" || reqs[0].Operation != "putProfile" || reqs[0].Path != "/crm/v1/profiles/7970519" {
		t.Fatalf("requests = %+v", reqs)
	}
	want := `{"profileDetails":{"keywords":{"keyword":[{"keyword":"29464","type":"HRSHK_V5"},{"keyword":"29465","type":"HRSHK_V5"}]},"statusCode":"ACTIVE"},"profileIdList":[{"id":"7970519","type":"Profile"}]}`
	if string(reqs[0].Body) != want {
		t.Errorf("body\n got %s\nwant %s", reqs[0].Body, want)
	}
	if len(cloud.puts) != 0 {
		t.Errorf("dry run sent %v", cloud.puts)
	}
}

// TestStampRemovalPost: one PUT per cloud profile with stamps, read back, jobs done; a re-run
// finds nothing and sends nothing.
func TestStampRemovalPost(t *testing.T) {
	st, cloud := stampFixture(t)
	ctx := context.Background()
	env := stampEnv(st, cloud, 4)
	sum, err := RemoveStamp{}.Post(ctx, env, check(t, env))
	if err != nil {
		t.Fatal(err)
	}
	if sum.Changed != 3 || sum.Done != 1 || sum.Failed != 0 {
		t.Errorf("summary = %+v", sum)
	}
	if len(cloud.puts["7970519"]) != 1 || len(cloud.puts["7970601"]) != 1 || len(cloud.puts) != 2 {
		t.Errorf("puts = %v", cloud.puts)
	}
	for _, v5 := range []string{"29464", "29465", "30002"} {
		if j, ok, _ := st.Get(ctx, store.EntityStampRemoval, v5, store.StepRemove); !ok || j.Status != store.Done {
			t.Errorf("job %s = %+v", v5, j)
		}
	}
	sum, err = RemoveStamp{}.Post(ctx, env, check(t, env))
	if err != nil || sum.Changed != 0 || sum.Done != 4 || len(cloud.puts) != 2 || len(cloud.puts["7970519"]) != 1 {
		t.Errorf("re-run: %+v %v, puts %v", sum, err, cloud.puts)
	}
}

// TestStampRemovalOtherKeywordsUntouched: keywords of other types and stamp-type keywords
// that are not the profile's V5 ID are never sent and stay in OPERA Cloud.
func TestStampRemovalOtherKeywordsUntouched(t *testing.T) {
	st, cloud := stampFixture(t)
	env := stampEnv(st, cloud, 4)
	if _, err := (RemoveStamp{}).Post(context.Background(), env, check(t, env)); err != nil {
		t.Fatal(err)
	}
	for id, bodies := range cloud.puts {
		for _, b := range bodies {
			if strings.Contains(b, "V5MIG") || strings.Contains(b, "99999") || strings.Contains(b, "keywordDetail") {
				t.Errorf("%s: body sends another keyword: %s", id, b)
			}
		}
	}
	want := map[string][]ohip.KeywordKey{
		"7970519": {{Type: "V5MIG", Keyword: "BOO"}},
		"7970600": {{Type: "MASTER_ACCOUNT", Keyword: "VCHR"}},
		"7970601": {{Type: stampT, Keyword: "99999"}},
	}
	for id, w := range want {
		if got := cloud.kws[id]; len(got) != len(w) || got[0] != w[0] {
			t.Errorf("%s keywords = %v, want %v", id, got, w)
		}
	}
}

// TestStampRemovalReadBackFails: a 2xx that removes nothing is Failed by the read-back; a
// refused call fails its rows; a lost answer leaves the job inflight and the next run closes it.
func TestStampRemovalReadBackFails(t *testing.T) {
	ctx := context.Background()
	st, cloud := stampFixture(t)
	cloud.ignore = true
	env := stampEnv(st, cloud, 1)
	rows := check(t, env)
	sum, err := RemoveStamp{}.Post(ctx, env, rows)
	if err != nil || sum.Failed != 3 || sum.Changed != 0 {
		t.Fatalf("summary = %+v, %v", sum, err)
	}
	if !strings.Contains(rows[0].Problem, "still on cloud profile 7970519") {
		t.Errorf("problem = %q", rows[0].Problem)
	}
	if j, _, _ := st.Get(ctx, store.EntityStampRemoval, "29464", store.StepRemove); j.Status != store.Failed {
		t.Errorf("job = %+v", j)
	}

	st, cloud = stampFixture(t)
	cloud.refuse = &ohip.HTTPError{Op: "putProfile", Status: 400, Detail: "bad keyword"}
	env = stampEnv(st, cloud, 1)
	if sum, _ := (RemoveStamp{}).Post(ctx, env, check(t, env)); sum.Failed != 3 {
		t.Errorf("refused: %+v", sum)
	}

	st, cloud = stampFixture(t)
	cloud.refuse = &ohip.HTTPError{Op: "putProfile", Status: 503, Detail: "unavailable"}
	env = stampEnv(st, cloud, 1)
	RemoveStamp{}.Post(ctx, env, check(t, env))
	if j, _, _ := st.Get(ctx, store.EntityStampRemoval, "30002", store.StepRemove); j.Status != store.Inflight {
		t.Errorf("lost answer: job = %+v", j)
	}
	// The next run finds the stamp gone (the lost call worked) and closes the job.
	cloud.refuse = nil
	cloud.kws["7970601"] = nil
	if _, err := (RemoveStamp{}).Post(ctx, env, check(t, env)); err != nil {
		t.Fatal(err)
	}
	if j, _, _ := st.Get(ctx, store.EntityStampRemoval, "30002", store.StepRemove); j.Status != store.Done || j.DstID != "7970601" {
		t.Errorf("closed: job = %+v", j)
	}
}

// TestStampRemovalNeedsSetting: without v5IdKeywordType there is no stamp; the action stops
// before any call.
func TestStampRemovalNeedsSetting(t *testing.T) {
	st, cloud := stampFixture(t)
	env := Env{Cloud: cloud, Store: st}
	if _, err := (RemoveStamp{}).Check(context.Background(), env); err == nil || !strings.Contains(err.Error(), "v5IdKeywordType is not set") {
		t.Errorf("check: %v", err)
	}
	if len(cloud.puts) != 0 {
		t.Error("a call was sent")
	}
}

// TestUpdateList: the actions in tab order; a name finds its action, an unknown one nothing.
func TestUpdateList(t *testing.T) {
	if len(List()) == 0 || List()[0].Name() != "remove-stamp" || List()[0].Title() != "Remove V5 ID keywords" || List()[0].Input().File {
		t.Errorf("list = %v", Names())
	}
	if a, ok := Lookup("remove-stamp"); !ok || a.Name() != "remove-stamp" {
		t.Error("remove-stamp not found")
	}
	if _, ok := Lookup("nope"); ok {
		t.Error("an unknown action was found")
	}
}
