package orchestrator

import (
	"context"
	"path/filepath"
	"testing"

	"oxi2ohip/internal/store"
)

// Phase 40b: setting createProfileFromReservationXML decides whether a profile inside a
// reservation or block file is created from that copy, with or without a record limit.

// TestPostEmbeddedOffNoLimit: off (the default), the copy is not created even without a limit
// (before 40b only a limit held it back); the reservation waits and its file goes to Failed.
func TestPostEmbeddedOffNoLimit(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := copyReservations(t, "29525401")
	opt := postOptions(t, st, cloud)
	opt.CreateEmbedded = false
	res, err := Post(ctx, files, opt)
	if err != nil {
		t.Fatal(err)
	}
	if cloud.creates != 0 || cloud.resCreates != 0 || res.Reservations.Waiting != 1 || res.Files[files[0]] != FileFailed {
		t.Fatalf("%d profile creates, %d reservation creates, %+v, file %s", cloud.creates, cloud.resCreates, res.Reservations, res.Files[files[0]])
	}
	if !hasProblem(res.Problems, "createProfileFromReservationXML is off") {
		t.Errorf("no warning naming the setting: %v", res.Problems)
	}
}

// TestPostEmbeddedOnLimit: on, the copy is created with a limit too. It uses its own file's
// slot (no extra one), so with limit 1 only the first file's profiles and reservation are
// created and the second file is not reached.
func TestPostEmbeddedOnLimit(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := copyReservations(t, "29525401", "30081651")
	opt := postOptions(t, st, cloud)
	opt.CreateEmbedded = true
	opt.Limit = 1
	opt.Workers = 1
	res, err := Post(ctx, files, opt)
	if err != nil {
		t.Fatal(err)
	}
	if cloud.resCreates != 1 || res.Reservations.Created != 1 || res.Files[files[0]] != FileSuccess || res.Files[files[1]] != FileNotSent {
		t.Fatalf("%d reservation creates, %+v, files %v; %v", cloud.resCreates, res.Reservations, res.Files, errorsOf(res.Problems))
	}
	// The first file's guest and other profile, from its copies; none from the second file.
	for _, v5 := range []string{"12963", "17250969"} {
		if j, ok, _ := st.Get(ctx, store.EntityProfile, v5, store.StepCreate); !ok || j.Status != store.Done {
			t.Errorf("profile %s not created from the reservation file", v5)
		}
	}
	if cloud.creates != 2 || res.Profiles.FromReservations != 2 {
		t.Errorf("%d profile creates, %+v; want the 2 of the first file", cloud.creates, res.Profiles)
	}
	if res.NotSent["profiles"] != 0 {
		t.Errorf("embedded profiles counted as records: %v", res.NotSent)
	}
}

// TestPlanEmbeddedOff: the dry run agrees with the post: no create for the copy, the
// reservation waits, the warning names the setting; on, the copy is planned.
func TestPlanEmbeddedOff(t *testing.T) {
	o := postOptions(t, nil, nil)
	for _, on := range []bool{false, true} {
		plan, err := BuildPlan(context.Background(), copyReservations(t, "29525401"), Options{CreateEmbedded: on, Profile: o.Profile, Reservation: o.Reservation, Block: o.Block, Workers: 2})
		if err != nil {
			t.Fatal(err)
		}
		profiles := 0
		for _, r := range plan.Requests {
			if r.Entity == store.EntityProfile {
				profiles++
			}
		}
		warned := false
		for _, p := range plan.Problems {
			warned = warned || p.Problem == EmbeddedNotCreated
		}
		if on && (profiles == 0 || plan.Profiles.FromReservations != 2 || plan.Reservations.Waiting != 0 || warned) {
			t.Errorf("on: %d profile requests, %+v, reservations %+v, warned %v", profiles, plan.Profiles, plan.Reservations, warned)
		}
		if !on && (profiles != 0 || plan.Profiles.Planned != 0 || plan.Reservations.Waiting != 1 || !warned) {
			t.Errorf("off: %d profile requests, %+v, reservations %+v, warned %v", profiles, plan.Profiles, plan.Reservations, warned)
		}
	}
}

// TestPlanEmbeddedOffBlock: the setting covers the profiles attached to a block file too.
func TestPlanEmbeddedOffBlock(t *testing.T) {
	o := postOptions(t, nil, nil)
	plan, err := BuildPlan(context.Background(), blockFiles(t, false), Options{Profile: o.Profile, Reservation: o.Reservation, Block: o.Block, Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range plan.Requests {
		if r.Entity == store.EntityProfile {
			t.Errorf("profile planned from the block file: %s %s", r.Operation, r.SrcID)
		}
	}
	warned := false
	for _, p := range plan.Problems {
		warned = warned || p.Problem == EmbeddedNotCreated
	}
	if !warned {
		t.Errorf("no warning naming the setting: %v", plan.Problems)
	}
}
