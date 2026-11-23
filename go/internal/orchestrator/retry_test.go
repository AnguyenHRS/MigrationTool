package orchestrator

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/store"
)

// TestPlanRetriesFailedSteps (phase 35c): a profile in the cloud whose preferences step failed
// is not "not sent again" in the dry run: its skip reason names the step, it counts as a retry
// and its postPreference is planned with the cloud ID. The post of the same file sends it once;
// after that the plan has nothing to retry.
func TestPlanRetriesFailedSteps(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.prefDrop = true // accepted but not stored: the step fails
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := copyReservations(t, "29999901")
	if _, err := Post(ctx, files, postOptions(t, st, cloud)); err != nil {
		t.Fatal(err)
	}
	const v5 = "27576967"
	guest, _, _ := st.DstID(ctx, store.EntityProfile, v5)
	if j, _, _ := st.Get(ctx, store.EntityProfile, v5, store.StepPreferences); j.Status != store.Failed {
		t.Fatalf("preferences job %+v, want failed", j)
	}

	plan := func() (*Plan, int, string) {
		p, err := BuildPlan(ctx, files, options(t, 2, st))
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, r := range p.Requests {
			if r.Operation == "postPreference" && r.SrcID == v5 {
				n++
				if r.Path != "/crm/v1/profiles/"+guest+"/preferences" {
					t.Errorf("path %s, want the cloud ID %s", r.Path, guest)
				}
			}
		}
		reason := ""
		for _, s := range p.Skipped {
			if s.Entity == store.EntityProfile && s.SrcID == v5 {
				reason = s.Reason
			}
		}
		return p, n, reason
	}
	p, n, reason := plan()
	if p.Profiles.Retries != 1 || n != 1 || !strings.Contains(reason, "failed or unfinished steps sent again: preferences (failed:") {
		t.Errorf("failed step: retries %d, %d postPreference, reason %q", p.Profiles.Retries, n, reason)
	}

	cloud.prefDrop = false
	posts := cloud.prefPosts
	res, err := Post(ctx, files, postOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if cloud.prefPosts != posts+1 || res.Preferences == nil || res.Preferences.Created != 1 {
		t.Errorf("retry post: %d posts (was %d), %+v", cloud.prefPosts, posts, res.Preferences)
	}
	if j, _, _ := st.Get(ctx, store.EntityProfile, v5, store.StepPreferences); j.Status != store.Done {
		t.Errorf("preferences job %+v, want done", j)
	}
	for f, o := range res.Files {
		if o != FileSuccess {
			t.Errorf("file %s: %s, want %s", filepath.Base(f), o, FileSuccess)
		}
	}

	p, n, reason = plan()
	if p.Profiles.Retries != 0 || n != 0 || strings.Contains(reason, "steps sent again") {
		t.Errorf("all done: retries %d, %d postPreference, reason %q", p.Profiles.Retries, n, reason)
	}
	Post(ctx, files, postOptions(t, st, cloud))
	if cloud.prefPosts != posts+1 {
		t.Errorf("second post sent preferences again: %d", cloud.prefPosts)
	}
}
