package orchestrator

import (
	"context"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"testing"
	"time"

	"oxi2ohip/internal/store"
)

// validProfiles is the number of profile samples a full post creates (the rest are invalid).
func validProfiles(t *testing.T) int {
	t.Helper()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, err := Post(context.Background(), profileFiles(t), postOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	return res.Profiles.Created
}

// createdFiles lists the files of the profiles done in the store, sorted.
func createdFiles(t *testing.T, st *store.Store) []string {
	t.Helper()
	jobs, err := st.Jobs(context.Background(), time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, j := range jobs {
		if j.Entity == store.EntityProfile && j.Step == store.StepCreate && j.Status == store.Done {
			out = append(out, j.File)
		}
	}
	sort.Strings(out)
	return out
}

// TestPostLimit: acceptance check "--limit n creates at most n records and a second run
// continues with the next ones": each run creates the next 3 profiles in plan order (file
// name), the others are not sent and their files stay Pending; runs go on until everything is
// in the cloud, and no profile is ever created twice.
func TestPostLimit(t *testing.T) {
	ctx := context.Background()
	want := validProfiles(t)
	files := profileFiles(t)
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	var done []string
	for run := 1; len(done) < want; run++ {
		if run > want {
			t.Fatalf("no progress after %d runs: %d of %d", run, len(done), want)
		}
		opt := postOptions(t, st, cloud)
		opt.Limit = 3
		res, err := Post(ctx, files, opt)
		if err != nil {
			t.Fatal(err)
		}
		n := min(3, want-len(done))
		if res.Profiles.Created != n || cloud.creates != len(done)+n || res.Limit != 3 {
			t.Fatalf("run %d: %+v, %d creates in all", run, res.Profiles, cloud.creates)
		}
		if left := want - len(done) - n; res.NotSent["profiles"] != left {
			t.Errorf("run %d: not sent %v, want %d", run, res.NotSent, left)
		}
		now := createdFiles(t, st)
		// The new ones are the first files in plan order that were not done yet.
		var next []string
		for _, f := range files {
			if !slices.Contains(done, f) && slices.Contains(now, f) {
				next = append(next, f)
			}
		}
		for _, f := range files {
			if slices.Contains(next, f) {
				break
			}
			if !slices.Contains(done, f) && res.Files[f] == FileSuccess {
				t.Errorf("run %d: %s skipped over", run, filepath.Base(f))
			}
		}
		for _, f := range files {
			if !slices.Contains(now, f) && res.Files[f] == FileSuccess {
				t.Errorf("run %d: %s Success but not in the cloud", run, filepath.Base(f))
			}
		}
		done = now
	}
	if len(cloud.profiles) != want || cloud.creates != want {
		t.Errorf("%d cloud profiles, %d creates; want %d", len(cloud.profiles), cloud.creates, want)
	}
	// A run after the last one sends nothing.
	opt := postOptions(t, st, cloud)
	opt.Limit = 3
	res, _ := Post(ctx, files, opt)
	if res.Profiles.Created != 0 || res.Profiles.Skipped != want || cloud.creates != want || res.NotSent != nil {
		t.Errorf("re-run %+v, not sent %v, %d creates", res.Profiles, res.NotSent, cloud.creates)
	}
}

// TestPostLimitParallel: a limit above the setting workers posts in parallel, yet each run
// creates exactly min(limit, left) profiles and no profile is ever created twice.
func TestPostLimitParallel(t *testing.T) {
	ctx := context.Background()
	want := validProfiles(t)
	files := profileFiles(t)
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	const limit = 5 // postOptions uses 4 workers
	done := 0
	for run := 1; done < want; run++ {
		if run > want {
			t.Fatalf("no progress after %d runs: %d of %d", run, done, want)
		}
		opt := postOptions(t, st, cloud)
		opt.Limit = limit
		res, err := Post(ctx, files, opt)
		if err != nil {
			t.Fatal(err)
		}
		n := min(limit, want-done)
		if res.Profiles.Created != n || cloud.creates != done+n {
			t.Fatalf("run %d: %+v, %d creates in all, want %d", run, res.Profiles, cloud.creates, done+n)
		}
		done += n
	}
	if len(cloud.profiles) != want || cloud.creates != want {
		t.Errorf("%d cloud profiles, %d creates; want %d", len(cloud.profiles), cloud.creates, want)
	}
}

// TestPostLimitEmbeddedProfiles: with a limit and createProfileFromReservationXML off a
// reservation uses only profiles posted from profile files (user, 2026-11-07): its own copies
// are never created and it waits, its file in Failed (user, 2026-11-26); once its profiles are
// in the cloud it takes one slot.
func TestPostLimitEmbeddedProfiles(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := copyReservations(t, "29525401")
	opt := postOptions(t, st, cloud)
	opt.Limit = 1
	opt.CreateEmbedded = false
	res, err := Post(ctx, files, opt)
	if err != nil {
		t.Fatal(err)
	}
	// Its file was taken: Failed, not left in the folder (user 2026-11-26; was NotSent).
	if cloud.creates != 0 || res.Reservations.Waiting != 1 || cloud.resCreates != 0 || res.Files[files[0]] != FileFailed {
		t.Fatalf("%d profile creates, %+v, file %s", cloud.creates, res.Reservations, res.Files[files[0]])
	}
	if res.NotSent["profiles"] != 0 {
		t.Errorf("embedded profiles counted as records: %v", res.NotSent)
	}
	// The guest and the other profile posted from their profile files (seeded here).
	for _, v5 := range []string{"12963", "17250969"} {
		id, _ := cloud.CreateProfile(ctx, "postGuestProfile", []byte(`{"profileDetails":{}}`))
		if err := st.Seed(ctx, store.EntityProfile, v5, store.StepCreate, "profile-"+v5+".xml", "h", id); err != nil {
			t.Fatal(err)
		}
	}
	creates := cloud.creates
	res, err = Post(ctx, files, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Reservations.Created != 1 || cloud.resCreates != 1 || cloud.creates != creates {
		t.Errorf("%+v, %d reservation creates, %d new profile creates; %v", res.Reservations, cloud.resCreates, cloud.creates-creates, errorsOf(res.Problems))
	}
}

// blockingCreates makes the n-th profile create wait (inside the call, after it was "sent")
// until release is closed; started is closed when it begins.
func blockingCreates(cloud *fakeCloud, n int) (started, release chan struct{}) {
	started, release = make(chan struct{}), make(chan struct{})
	cloud.createErr = func(i int) (error, bool) {
		if i == n {
			close(started)
			<-release
		}
		return nil, false
	}
	return started, release
}

// TestPostStop: acceptance check "stop never cuts off a request already sent; a resumed run
// sends nothing twice". A stop while a create is under way lets it finish and be stored; no
// other record starts, the post-phases wait, the run still ends with its summary; the next run
// creates the rest and none twice.
func TestPostStop(t *testing.T) {
	want := validProfiles(t)
	files := profileFiles(t)
	cloud := newFakeCloud()
	started, release := blockingCreates(cloud, 1)
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	ctrl := NewControl()
	ctx := WithControl(context.Background(), ctrl)
	opt := postOptions(t, st, cloud)
	opt.Workers = 1
	go func() {
		<-started
		ctrl.Stop()
		close(release)
	}()
	res, err := Post(ctx, files, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Profiles.Created != 1 || cloud.creates != 1 || !res.Stopped || res.NotSent["profiles"] == 0 {
		t.Fatalf("%+v, %d creates, stopped %v, not sent %v", res.Profiles, cloud.creates, res.Stopped, res.NotSent)
	}
	if got := createdFiles(t, st); len(got) != 1 {
		t.Errorf("done in the store: %v", got)
	}
	cloud.createErr = nil
	res, err = Post(context.Background(), files, postOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if res.Profiles.Created != want-1 || res.Profiles.Skipped != 1 || cloud.creates != want || len(cloud.profiles) != want {
		t.Errorf("next run %+v, %d creates, %d cloud profiles; want %d", res.Profiles, cloud.creates, len(cloud.profiles), want)
	}
}

// TestPostPause: a pause lets the running create finish and starts nothing new until Resume;
// then the run ends as an unpaused one would.
func TestPostPause(t *testing.T) {
	want := validProfiles(t)
	cloud := newFakeCloud()
	started, release := blockingCreates(cloud, 1)
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	ctrl := NewControl()
	ctx := WithControl(context.Background(), ctrl)
	opt := postOptions(t, st, cloud)
	var mu sync.Mutex
	var events []Event
	ctrl.Event = func(e Event) {
		mu.Lock()
		events = append(events, e)
		mu.Unlock()
	}
	type out struct {
		res *PostResult
		err error
	}
	done := make(chan out)
	go func() {
		r, err := Post(ctx, profileFiles(t), opt)
		done <- out{r, err}
	}()
	<-started
	ctrl.Pause()
	close(release)
	time.Sleep(300 * time.Millisecond)
	cloud.mu.Lock()
	creates := cloud.creates
	cloud.mu.Unlock()
	if creates > opt.Workers {
		t.Errorf("%d creates while paused (at most the %d running)", creates, opt.Workers)
	}
	select {
	case <-done:
		t.Fatal("the run ended while paused")
	default:
	}
	ctrl.Resume()
	o := <-done
	if o.err != nil {
		t.Fatal(o.err)
	}
	if o.res.Profiles.Created != want || cloud.creates != want || o.res.Stopped || o.res.NotSent != nil {
		t.Errorf("%+v, %d creates, not sent %v", o.res.Profiles, cloud.creates, o.res.NotSent)
	}
	// Progress: one event per profile file, the created ones add up to the summary.
	created := 0
	for _, e := range events {
		if e.Kind == "profile" && e.Outcome == "created" {
			created++
		}
	}
	if len(events) != len(profileFiles(t)) || created != o.res.Profiles.Created {
		t.Errorf("%d events, %d created; summary %+v", len(events), created, o.res.Profiles)
	}
}

// TestPostEventsMatchDryRun: acceptance check "progress counts add up to the dry run's":
// the records a dry run plans are the records the live post reports as created.
func TestPostEventsMatchDryRun(t *testing.T) {
	ctx := context.Background()
	files := sampleFiles(t)
	plan, err := BuildPlan(ctx, files, options(t, 4, nil))
	if err != nil {
		t.Fatal(err)
	}
	sum, err := WriteDryRun(plan, t.TempDir(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	ctrl := NewControl()
	var mu sync.Mutex
	got := map[string]map[string]int{}
	ctrl.Event = func(e Event) {
		mu.Lock()
		defer mu.Unlock()
		if got[e.Kind] == nil {
			got[e.Kind] = map[string]int{}
		}
		got[e.Kind][e.Outcome]++
	}
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, err := Post(WithControl(ctx, ctrl), files, postOptions(t, st, newFakeCloud()))
	if err != nil {
		t.Fatal(err)
	}
	if got["reservation"]["created"] != sum.Reservations.Planned || got["reservation"]["waiting"] != sum.Reservations.Waiting {
		t.Errorf("reservation events %v, dry run %+v", got["reservation"], sum.Reservations)
	}
	if got["reservation"]["created"] != res.Reservations.Created {
		t.Errorf("reservation events %v, summary %+v", got["reservation"], res.Reservations)
	}
	// Profiles: the dry run counts every planned profile, embedded copies too; the events
	// cover the profile files.
	if got["profile"]["created"] != sum.Profiles.Planned-sum.Profiles.FromReservations {
		t.Errorf("profile events %v, dry run %+v", got["profile"], sum.Profiles)
	}
}

// TestPostLimitEmitsNoNotSentEvents (phase 32a): with a record limit, the records kept back
// send no progress event; the summary's notSent still counts them.
func TestPostLimitEmitsNoNotSentEvents(t *testing.T) {
	ctrl := NewControl()
	var mu sync.Mutex
	var events []Event
	ctrl.Event = func(e Event) {
		mu.Lock()
		events = append(events, e)
		mu.Unlock()
	}
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	opt := postOptions(t, st, newFakeCloud())
	opt.Limit = 1
	res, err := Post(WithControl(context.Background(), ctrl), sampleFiles(t), opt)
	if err != nil {
		t.Fatal(err)
	}
	kept := 0
	for _, n := range res.NotSent {
		kept += n
	}
	if kept == 0 {
		t.Fatalf("nothing kept back by the limit: %v", res.NotSent)
	}
	for _, e := range events {
		if e.Outcome == "notSent" {
			t.Errorf("event for a record kept back: %+v", e)
		}
	}
	if len(events) == 0 || len(events) > 1+len(sampleFiles(t))-kept {
		t.Errorf("%d events with %d kept back of %d files", len(events), kept, len(sampleFiles(t)))
	}
}

// TestControlPauseFor (phase 32f): an outage pause keeps its reason and tells OnPause; Resume
// clears it (OnPause hears ""), and a held call is let go by Resume and refused after Stop.
func TestControlPauseFor(t *testing.T) {
	c := NewControl()
	var heard []string
	c.OnPause = func(r string) { heard = append(heard, r) }
	c.PauseFor("OPERA Cloud did not answer 5 calls in a row")
	if !c.Paused() || c.Reason() == "" {
		t.Fatalf("paused %v, reason %q", c.Paused(), c.Reason())
	}
	done := make(chan error, 1)
	go func() { done <- c.WaitHeld(context.Background()) }()
	select {
	case err := <-done:
		t.Fatalf("held call let go while paused: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	c.Resume()
	if err := <-done; err != nil || c.Reason() != "" || !slices.Equal(heard, []string{"OPERA Cloud did not answer 5 calls in a row", ""}) {
		t.Fatalf("err %v, reason %q, heard %q", err, c.Reason(), heard)
	}
	// A manual pause has no reason and Resume tells OnPause nothing.
	c.Pause()
	c.Resume()
	if len(heard) != 2 {
		t.Errorf("heard %q after a manual pause", heard)
	}
	c.PauseFor("down")
	go func() { done <- c.WaitHeld(context.Background()) }()
	c.Stop()
	if err := <-done; err == nil {
		t.Error("a held call was let go after Stop")
	}
}

// TestPostLimitEmbeddedNotReached (user, 2026-11-26): a file whose profile inside was skipped by
// the limit goes to Failed only when the post took it (TestPostLimitEmbeddedProfiles); a file the
// limit did not reach stays in the folder.
func TestPostLimitEmbeddedNotReached(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := copyReservations(t, "29525401", "30081651")
	// 29525401's profiles are in the cloud: it is created and uses the one slot; 30081651 is not
	// reached.
	for _, v5 := range []string{"12963", "17250969"} {
		id, _ := cloud.CreateProfile(ctx, "postGuestProfile", []byte(`{"profileDetails":{}}`))
		if err := st.Seed(ctx, store.EntityProfile, v5, store.StepCreate, "profile-"+v5+".xml", "h", id); err != nil {
			t.Fatal(err)
		}
	}
	opt := postOptions(t, st, cloud)
	opt.Limit = 1
	opt.Workers = 1
	opt.CreateEmbedded = false
	res, err := Post(ctx, files, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Reservations.Created != 1 || res.Files[files[0]] == FileFailed || res.Files[files[1]] != FileNotSent {
		t.Errorf("%+v files %v, want 29525401 created and 30081651 left in the folder (not reached)", res.Reservations, res.Files)
	}
}
