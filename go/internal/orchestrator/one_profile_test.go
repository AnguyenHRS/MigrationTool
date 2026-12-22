package orchestrator

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
)

// Phase 61b (finding R-01): each V5 profile gets its own cloud profile, whatever the worker
// timing and whether or not its V5 ID stamp could be added.

// twinFiles copies sample 42467 and adds one copy of it per V5 ID in ids: other V5 profiles
// with the same details.
func twinFiles(t *testing.T, ids ...string) []string {
	t.Helper()
	dir, files := copySamples(t, "42467")
	for _, id := range ids {
		b := strings.Replace(string(mustRead(t, files[0])), "<mfResortProfileID>42467<", "<mfResortProfileID>"+id+"<", 1)
		if !strings.Contains(b, ">"+id+"<") {
			t.Fatal("sample has no mfResortProfileID 42467")
		}
		f := filepath.Join(dir, id+".xml")
		if err := os.WriteFile(f, []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	return files
}

// stampCloud is the fake cloud with a slow or refused keyword PUT; before runs ahead of it.
type stampCloud struct {
	*fakeCloud
	delay  time.Duration
	err    error
	before func(profileID string)
}

func (c *stampCloud) AddProfileKeywords(ctx context.Context, id string, body []byte) error {
	time.Sleep(c.delay)
	if c.before != nil {
		c.before(id)
	}
	if c.err != nil {
		return c.err
	}
	return c.fakeCloud.AddProfileKeywords(ctx, id, body)
}

var stampRefused = &ohip.HTTPError{Op: "putProfile", Status: 400, Detail: "refused"}

// ownProfiles checks that every V5 ID has a cloud profile of its own, with its own stamp only
// (stamp on), and returns the cloud IDs.
func ownProfiles(t *testing.T, st *store.Store, cloud *fakeCloud, stamp bool, ids ...string) map[string]string {
	t.Helper()
	out, holder := map[string]string{}, map[string]string{}
	for _, v5 := range ids {
		id, ok, err := st.DstID(context.Background(), store.EntityProfile, v5)
		if err != nil || !ok || id == "" {
			t.Fatalf("V5 %s has no cloud profile (%v)", v5, err)
		}
		if other := holder[id]; other != "" {
			t.Errorf("V5 %s and %s share cloud profile %s", other, v5, id)
		}
		holder[id], out[v5] = v5, id
		if ks := cloud.keywords[id]; stamp && (!hasStamp(cloud, id, v5) || len(otherStamps(ks, "V5ID", v5)) > 0) {
			t.Errorf("cloud profile %s of V5 %s has keywords %v", id, v5, ks)
		}
	}
	return out
}

// TestOneCloudProfilePerV5ID: two V5 profiles with the same details in one run get one cloud
// profile each, with one or more workers, a keyword PUT as slow as a real one, and without the
// stamp too (user, 2026-12-22). A second run sends nothing.
func TestOneCloudProfilePerV5ID(t *testing.T) {
	ctx := context.Background()
	for _, tt := range []struct {
		name    string
		stamp   bool
		workers int
	}{{"stamp, 1 worker", true, 1}, {"stamp, 2 workers", true, 2}, {"no stamp, 1 worker", false, 1}, {"no stamp, 2 workers", false, 2}} {
		t.Run(tt.name, func(t *testing.T) {
			files := twinFiles(t, "99999")
			cloud := newFakeCloud()
			st := openStore(t, filepath.Join(t.TempDir(), "s.db"))
			opts := func() PostOptions {
				o := postOptions(t, st, cloud)
				if tt.stamp {
					o = stampOptions(t, st, cloud)
				}
				o.Cloud, o.Workers = &stampCloud{fakeCloud: cloud, delay: 200 * time.Millisecond}, tt.workers
				return o
			}
			res, err := Post(ctx, files, opts())
			if err != nil || res.Profiles != (PostCounts{Created: 2}) || cloud.creates != 2 {
				t.Fatalf("%+v, %d creates, %v; %v", res.Profiles, cloud.creates, err, errorsOf(res.Problems))
			}
			ownProfiles(t, st, cloud, tt.stamp, "42467", "99999")
			if !warned(res.Problems, "created beside 1 cloud profile(s) with the same details that belong to another V5 profile: ") || !warned(res.Problems, " in the job store)") {
				t.Errorf("no warning: %+v", res.Problems)
			}
			puts := cloud.kwPuts
			res, _ = Post(ctx, files, opts())
			if res.Profiles != (PostCounts{Skipped: 2}) || cloud.creates != 2 || cloud.kwPuts != puts || cloud.profilePuts != 0 {
				t.Errorf("second run: %+v, %d creates, %d keyword puts, %d profile puts", res.Profiles, cloud.creates, cloud.kwPuts-puts, cloud.profilePuts)
			}
		})
	}
}

// TestOneCloudProfileStampFailed: the stamp of the first V5 profile was refused, so its cloud
// profile has none; a second V5 profile with the same details in the next run is created beside
// it, and the first gets its stamp.
func TestOneCloudProfileStampFailed(t *testing.T) {
	ctx := context.Background()
	files := twinFiles(t, "11111") // sorted before 42467, so posted before its stamp is added
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "s.db"))
	o := stampOptions(t, st, cloud)
	o.Cloud = &stampCloud{fakeCloud: cloud, err: stampRefused}
	res, _ := Post(ctx, files[:1], o)
	if res.Profiles.Created != 1 || len(cloud.keywords) != 0 {
		t.Fatalf("first run: %+v, keywords %v", res.Profiles, cloud.keywords)
	}
	o = stampOptions(t, st, cloud)
	o.Workers = 1
	res, _ = Post(ctx, files, o)
	if res.Profiles != (PostCounts{Created: 1, Skipped: 1}) || cloud.creates != 2 {
		t.Errorf("%+v, %d creates; %v", res.Profiles, cloud.creates, errorsOf(res.Problems))
	}
	ids := ownProfiles(t, st, cloud, true, "42467", "11111")
	if !warned(res.Problems, "belong to another V5 profile: "+ids["42467"]+" (V5 profile 42467 in the job store)") {
		t.Errorf("no warning: %+v", res.Problems)
	}
}

// TestOneCloudProfileHotelsOwn: a profile the hotel made in OPERA Cloud, without a stamp, is
// taken by one of three V5 profiles with its details; the other two get their own.
func TestOneCloudProfileHotelsOwn(t *testing.T) {
	ctx := context.Background()
	for _, stamp := range []bool{true, false} {
		files := twinFiles(t, "99999", "88888")
		cloud := seedCopies(t, files[:1], 1, func(int, map[string]any) {})
		st := openStore(t, filepath.Join(t.TempDir(), "s.db"))
		o := postOptions(t, st, cloud)
		if stamp {
			o = stampOptions(t, st, cloud)
		}
		o.Cloud, o.Workers = &stampCloud{fakeCloud: cloud, delay: 100 * time.Millisecond}, 3
		res, _ := Post(ctx, files, o)
		if res.Profiles != (PostCounts{Created: 2, Matched: 1}) || cloud.creates != 2 {
			t.Errorf("stamp %v: %+v, %d creates; %v", stamp, res.Profiles, cloud.creates, errorsOf(res.Problems))
		}
		ownProfiles(t, st, cloud, stamp, "42467", "99999", "88888")
	}
}

// TestStampNotAddedToAnotherV5: another job store (another hotel or computer) took the profile
// while it had no stamp. The keywords step of the V5 profile that created it sends nothing and
// is an error naming both, on every run.
func TestStampNotAddedToAnotherV5(t *testing.T) {
	ctx := context.Background()
	files := twinFiles(t, "99999")
	cloud := newFakeCloud()
	a := openStore(t, filepath.Join(t.TempDir(), "a.db"))
	o := stampOptions(t, a, cloud)
	o.Cloud = &stampCloud{fakeCloud: cloud, err: stampRefused}
	Post(ctx, files[:1], o)
	b := openStore(t, filepath.Join(t.TempDir(), "b.db"))
	Post(ctx, files[1:], stampOptions(t, b, cloud))
	id := onlyProfile(t, cloud)
	if !hasStamp(cloud, id, "99999") {
		t.Fatalf("store b did not take profile %s: %v", id, cloud.keywords)
	}
	for run := 1; run <= 2; run++ {
		puts := cloud.kwPuts
		res, _ := Post(ctx, files[:1], stampOptions(t, a, cloud))
		if res.Keywords == nil || res.Keywords.Failed != 1 || cloud.kwPuts != puts || hasStamp(cloud, id, "42467") {
			t.Errorf("run %d: keywords %+v, %d puts, on the profile %v", run, res.Keywords, cloud.kwPuts-puts, cloud.keywords[id])
		}
		if !hasProblem(res.Problems, "profile "+id+" carries the V5 ID keyword of V5 profile 99999, so V5 profile 42467's keywords are not added") {
			t.Errorf("run %d: %v", run, errorsOf(res.Problems))
		}
	}
}

// TestStampSharedSeenAfterPut: a profile created in this run is not read before its stamp is
// sent; another V5 ID's stamp that landed meanwhile is a warning after the read-back.
func TestStampSharedSeenAfterPut(t *testing.T) {
	files := twinFiles(t)
	cloud := newFakeCloud()
	o := stampOptions(t, openStore(t, filepath.Join(t.TempDir(), "s.db")), cloud)
	o.Cloud = &stampCloud{fakeCloud: cloud, before: func(id string) {
		cloud.mu.Lock()
		defer cloud.mu.Unlock()
		if cloud.keywords == nil {
			cloud.keywords = map[string][]ohip.KeywordKey{}
		}
		cloud.keywords[id] = append(cloud.keywords[id], ohip.KeywordKey{Type: "V5ID", Keyword: "777"})
	}}
	res, _ := Post(context.Background(), files, o)
	if !warned(res.Problems, "also carries the V5 ID keyword of V5 profile 777") {
		t.Errorf("no warning: %+v", res.Problems)
	}
}

// TestOneCloudProfileLateCreate: the create of 42467 got no answer and OPERA stored it after
// the run. In the next run 11111, with the same details, is posted first and may take it; 42467
// then gets its own. One each, never shared.
func TestOneCloudProfileLateCreate(t *testing.T) {
	ctx := context.Background()
	files := twinFiles(t, "11111")
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "s.db"))
	cloud.createErr = func(int) (error, bool) { return gatewayTimeout, false }
	if res, _ := Post(ctx, files[:1], stampOptions(t, st, cloud)); res.Profiles.Unfinished != 1 {
		t.Fatalf("first run: %+v", res.Profiles)
	}
	cloud.createErr = nil
	cloud.profiles["100"] = seedCopies(t, files[:1], 1, func(int, map[string]any) {}).profiles["100"]
	o := stampOptions(t, st, cloud)
	o.Workers = 1
	res, _ := Post(ctx, files, o)
	if len(cloud.profiles) != 2 {
		t.Errorf("%d cloud profiles, %+v; %v", len(cloud.profiles), res.Profiles, errorsOf(res.Problems))
	}
	ownProfiles(t, st, cloud, true, "42467", "11111")
}
