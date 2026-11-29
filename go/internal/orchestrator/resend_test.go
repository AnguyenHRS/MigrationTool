package orchestrator

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Phase 47: setting resendUnchangedRecords. A done record met again is sent again through the
// update path, also when its export is unchanged; without the setting it is skipped as before.

func resendOn(o PostOptions) PostOptions {
	o.UpdateChanged, o.ResendUnchanged = true, true
	return o
}

// TestResendProfile: an unchanged profile is skipped without the setting and sent again with
// it (one putProfile, its version done again, the run warning); a done keyword step is not sent
// again.
func TestResendProfile(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	_, files := copySamples(t, "15470")
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	opt := postOptions(t, st, cloud)
	opt.UpdateChanged = true
	if res, _ := Post(ctx, files, opt); res.Profiles.Created != 1 {
		t.Fatalf("create: %+v", res.Profiles)
	}
	if res, _ := Post(ctx, files, opt); res.Profiles.Skipped != 1 || cloud.profilePuts != 0 || warned(res.Problems, "resendUnchangedRecords") {
		t.Fatalf("setting off: %+v, %d PUTs", res.Profiles, cloud.profilePuts)
	}
	kw, prefs := cloud.kwPuts, cloud.prefPosts
	res, _ := Post(ctx, files, resendOn(opt))
	if res.Profiles.Updated != 1 || cloud.profilePuts != 1 || len(errorsOf(res.Problems)) > 0 {
		t.Fatalf("re-send: %+v, %d PUTs, %v", res.Profiles, cloud.profilePuts, errorsOf(res.Problems))
	}
	if !warned(res.Problems, "resendUnchangedRecords is on: 1 records already in OPERA Cloud are sent again") {
		t.Errorf("no run warning: %+v", res.Problems)
	}
	if cloud.kwPuts != kw || cloud.prefPosts != prefs {
		t.Errorf("done steps sent again: keywords %d, preferences %d", cloud.kwPuts-kw, cloud.prefPosts-prefs)
	}
	if u, _, _ := st.Get(ctx, store.EntityProfile, "15470", store.StepUpdate); u.Status != store.Done {
		t.Errorf("update job %+v", u)
	}
	// It stays on: the next run sends it again.
	if res, _ = Post(ctx, files, resendOn(opt)); res.Profiles.Updated != 1 || cloud.profilePuts != 2 {
		t.Errorf("second re-send: %+v, %d PUTs", res.Profiles, cloud.profilePuts)
	}
}

// TestResendReservation: an unchanged reservation is sent again (one putReservation); its
// done routing and fixed charges are not compared or sent again, and the profile inside its file
// is never updated.
func TestResendReservation(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := copyReservations(t, "29525401")
	if res, _ := Post(ctx, files, updateOptions(t, st, cloud)); res.Reservations.Created != 1 {
		t.Fatalf("create: %+v %v", res.Reservations, errorsOf(res.Problems))
	}
	if res, _ := Post(ctx, files, updateOptions(t, st, cloud)); res.Reservations.Skipped != 1 || len(cloud.linkBodies) != 0 {
		t.Fatalf("setting off: %+v, %d PUTs", res.Reservations, len(cloud.linkBodies))
	}
	routes, fixed, puts := cloud.routePosts, cloud.fixedPosts, cloud.profilePuts
	routeReads := cloud.routeReads
	res, _ := Post(ctx, files, resendOn(updateOptions(t, st, cloud)))
	if res.Reservations.Updated != 1 || len(cloud.linkBodies) != 1 || len(errorsOf(res.Problems)) > 0 {
		t.Fatalf("re-send: %+v, %d PUTs, %v", res.Reservations, len(cloud.linkBodies), errorsOf(res.Problems))
	}
	if cloud.routePosts != routes || cloud.fixedPosts != fixed || cloud.routeReads != routeReads {
		t.Errorf("routing or fixed charges sent again: %d routings, %d fixed, %d routing reads", cloud.routePosts-routes, cloud.fixedPosts-fixed, cloud.routeReads-routeReads)
	}
	if cloud.profilePuts != puts {
		t.Errorf("the profile inside the reservation file was updated: %d PUTs", cloud.profilePuts-puts)
	}
}

// TestResendReservationInHouse: the gate still holds: a reservation in house in the cloud is
// not sent again (warning), the file is not set aside to UPDATE, its done version untouched.
func TestResendReservationInHouse(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := copyReservations(t, "29525401")
	if res, _ := Post(ctx, files, updateOptions(t, st, cloud)); res.Reservations.Created != 1 {
		t.Fatalf("create: %+v", res.Reservations)
	}
	id, _, _ := st.DstID(ctx, store.EntityReservation, "29525401")
	s := cloud.stays[id]
	s.Status = "InHouse"
	cloud.stays[id] = s
	res, _ := Post(ctx, files, resendOn(updateOptions(t, st, cloud)))
	if res.Reservations.Skipped != 1 || len(cloud.linkBodies) != 0 || res.Files[files[0]] == FileUpdate ||
		!warned(res.Problems, "not sent again (status in OPERA Cloud is InHouse") {
		t.Errorf("%+v file %s, %d PUTs, %v", res.Reservations, res.Files[files[0]], len(cloud.linkBodies), res.Problems)
	}
	if u, _, _ := st.Get(ctx, store.EntityReservation, "29525401", store.StepUpdate); u.Status != store.Done || u.Attempt != 0 {
		t.Errorf("update job touched: %+v", u)
	}
}

// TestResendBlockRatePackage: an unchanged block, rate plan and package are skipped without
// the setting and sent again with it.
func TestResendBlockRatePackage(t *testing.T) {
	t.Run("block", func(t *testing.T) {
		ctx, _, cloud, opt, _ := blockUpdateRun(t)
		same := blockEdit(t, func(s string) string { return s })
		if res, _ := Post(ctx, []string{same}, opt); res.Blocks.Skipped != 1 || len(cloud.blkUpd.puts) != 0 {
			t.Fatalf("setting off: %+v, puts %v", res.Blocks, cloud.blkUpd.puts)
		}
		res, _ := Post(ctx, []string{same}, resendOn(opt))
		if res.Blocks.Updated != 1 || len(cloud.blkUpd.puts) != 1 || len(errorsOf(res.Problems)) > 0 {
			t.Errorf("re-send: %+v, puts %d, %v", res.Blocks, len(cloud.blkUpd.puts), errorsOf(res.Problems))
		}
	})
	t.Run("rate plan", func(t *testing.T) {
		ctx, _, cloud, opt, _ := rateUpdateRun(t)
		same := rateFile(t, t.TempDir(), "bnb.xml", func(s string) string { return s })
		if res, _ := Post(ctx, []string{same}, opt); res.Rates.Skipped != 1 || len(cloud.rateUpd.putPlans) != 0 {
			t.Fatalf("setting off: %+v, puts %v", res.Rates, cloud.rateUpd.putPlans)
		}
		res, _ := Post(ctx, []string{same}, resendOn(opt))
		if res.Rates.Updated != 1 || len(cloud.rateUpd.putPlans) != 1 || len(errorsOf(res.Problems)) > 0 {
			t.Errorf("re-send: %+v, putRatePlan %d, %v", res.Rates, len(cloud.rateUpd.putPlans), errorsOf(res.Problems))
		}
		// A re-send sends the header only: UAT's putRatePlanSchedules drops packages (user, 2026-11-29).
		if len(cloud.rateUpd.putScheds) != 0 {
			t.Errorf("schedules sent again: %v", cloud.rateUpd.putScheds)
		}
	})
	t.Run("package", func(t *testing.T) {
		ctx, _, cloud, opt, _ := packageUpdateRun(t)
		same := packageFile(t, t.TempDir(), "eh.packages.1533.xml", func(s string) string { return s })
		if res, _ := Post(ctx, []string{same}, opt); res.Packages.Skipped != 1 || len(cloud.pkgUpd.puts) != 0 {
			t.Fatalf("setting off: %+v, puts %v", res.Packages, cloud.pkgUpd.puts)
		}
		res, _ := Post(ctx, []string{same}, resendOn(opt))
		if res.Packages.Updated != 1 || len(cloud.pkgUpd.puts) != 1 || len(errorsOf(res.Problems)) > 0 {
			t.Errorf("re-send: %+v, puts %d, %v", res.Packages, len(cloud.pkgUpd.puts), errorsOf(res.Problems))
		}
	})
}

// TestResendLimit: a re-send uses a record-limit slot; the record the limit leaves out keeps
// its done version (reopened only after the slot).
func TestResendLimit(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	_, files := copySamples(t, "15470", "42467")
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	opt := postOptions(t, st, cloud)
	if res, _ := Post(ctx, files, opt); res.Profiles.Created != 2 {
		t.Fatalf("create: %+v", res.Profiles)
	}
	o := resendOn(opt)
	o.Limit = 1
	res, _ := Post(ctx, files, o)
	if res.Profiles.Updated != 1 || cloud.profilePuts != 1 || res.NotSent["profiles"]+res.NotSent["profile"] != 1 {
		t.Fatalf("limit 1: %+v, %d PUTs, not sent %v", res.Profiles, cloud.profilePuts, res.NotSent)
	}
	for _, v5 := range []string{"15470", "42467"} {
		if u, _, _ := st.Get(ctx, store.EntityProfile, v5, store.StepUpdate); u.Status != store.Done {
			t.Errorf("%s update job %+v", v5, u)
		}
	}
}

// TestResendSharedProfileNoStamp: without the stamp the guard reads the job store: a cloud
// profile another V5 profile of the store points to is not sent again (warning naming it), but
// a changed export of it is still updated (phase 47: only a re-send is guarded).
func TestResendSharedProfileNoStamp(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	_, files := copySamples(t, "15470")
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	opt := postOptions(t, st, cloud)
	if res, _ := Post(ctx, files, opt); res.Profiles.Created != 1 {
		t.Fatalf("create: %+v", res.Profiles)
	}
	dst, _, _ := st.DstID(ctx, store.EntityProfile, "15470")
	// A second V5 profile matched to the same cloud profile before phase 48.
	j, err := st.Enqueue(ctx, store.EntityProfile, "999", store.StepCreate, "other.xml", "h")
	if err == nil {
		j, err = st.Begin(ctx, j)
	}
	if err == nil {
		_, err = st.Done(ctx, j, dst)
	}
	if err != nil {
		t.Fatal(err)
	}
	reads := cloud.kwReads
	res, _ := Post(ctx, files, resendOn(opt))
	if res.Profiles.Skipped != 1 || cloud.profilePuts != 0 || !warned(res.Problems, "also holds the V5 profile(s) 999") {
		t.Errorf("re-send: %+v, %d PUTs, %v", res.Profiles, cloud.profilePuts, res.Problems)
	}
	if cloud.kwReads != reads {
		t.Errorf("guard without the stamp read the keywords %d times", cloud.kwReads-reads)
	}
	changeFile(t, files[0], "66 2 55 2940", "66 2 55 2999")
	if res, _ = Post(ctx, files, resendOn(opt)); res.Profiles.Updated != 1 || cloud.profilePuts != 1 {
		t.Errorf("changed export: %+v, %d PUTs, %v", res.Profiles, cloud.profilePuts, res.Problems)
	}
}

// TestResendMatchedStaysAddOnly: a profile matched before phase 48 (no mark, no version) is
// marked matched before its update and updated add-only, also without the stamp: the changed
// phone is added beside the cloud's, nothing is replaced.
func TestResendMatchedStaysAddOnly(t *testing.T) {
	ctx := context.Background()
	_, files := copySamples(t, "15470")
	cloud := seedCopies(t, files, 1, func(int, map[string]any) {})
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	opt := postOptions(t, st, cloud)
	if res, _ := Post(ctx, files, opt); res.Profiles.Matched != 1 {
		t.Fatalf("match: %+v %v", res.Profiles, errorsOf(res.Problems))
	}
	if err := st.SetMark(ctx, store.EntityProfile, "15470", store.StepCreate, ""); err != nil { // as before phase 48
		t.Fatal(err)
	}
	before := len(cloud.stored(t, "100").Records[transform.KindTelephone])
	changeFile(t, files[0], "66 2 55 2940", "66 2 55 2999")
	res, _ := Post(ctx, files, resendOn(opt))
	if res.Profiles.Updated != 1 || len(errorsOf(res.Problems)) > 0 {
		t.Fatalf("update: %+v %v", res.Profiles, errorsOf(res.Problems))
	}
	if after := len(cloud.stored(t, "100").Records[transform.KindTelephone]); after != before+1 {
		t.Errorf("phones %d before, %d after: not add-only", before, after)
	}
	if j, _, _ := st.Get(ctx, store.EntityProfile, "15470", store.StepCreate); j.Mark != store.MarkMatched {
		t.Errorf("mark %q", j.Mark)
	}
}

// TestPlanResend: the dry run plans the re-send of an unchanged profile with the setting, with
// the run warning, and nothing without it.
func TestPlanResend(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	_, files := copySamples(t, "15470")
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	Post(ctx, files, postOptions(t, st, cloud))
	dst, _, _ := st.DstID(ctx, store.EntityProfile, "15470")
	opt := options(t, 2, st)
	opt.UpdateChanged = true
	puts := func() (int, *Plan) {
		p, err := BuildPlan(ctx, files, opt)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, r := range p.Requests {
			if r.Operation == "putProfile" && r.Path == "/crm/v1/profiles/"+dst {
				n++
			}
		}
		return n, p
	}
	if n, _ := puts(); n != 0 {
		t.Errorf("setting off: %d putProfile planned", n)
	}
	opt.ResendUnchanged = true
	n, p := puts()
	if n != 1 || p.Profiles.Updates != 1 {
		t.Errorf("re-send: %d putProfile, %+v", n, p.Profiles)
	}
	found := false
	for _, i := range p.Problems {
		if i.Entity == "run" && strings.Contains(i.Problem, "1 records already in OPERA Cloud are planned to be sent again") {
			found = true
		}
	}
	if !found {
		t.Errorf("no run warning: %+v", p.Problems)
	}
}

// TestPlanResendRateHeaderOnly: the dry run plans the re-send of an unchanged rate plan as its
// header only (putRatePlan, no putRatePlanSchedules), as the post sends it.
func TestPlanResendRateHeaderOnly(t *testing.T) {
	ctx, st, _, _, _ := rateUpdateRun(t)
	same := rateFile(t, t.TempDir(), "bnb.xml", func(s string) string { return s })
	o := rateOptions(t, st, true)
	o.UpdateChanged, o.ResendUnchanged = true, true
	p, err := BuildPlan(ctx, []string{same}, o)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ops(p.Requests), ","); got != "putRatePlan BNB" || p.Rates.Updates != 1 {
		t.Errorf("requests %s, counts %+v", got, p.Rates)
	}
}
