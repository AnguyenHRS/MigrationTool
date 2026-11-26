package orchestrator

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/store"
)

// Phase 21b: shares across batches. The two legs of a share come in different folders, so
// each run sees one leg; the other one is in OPERA Cloud from an earlier run, or not yet.

const (
	batchMain = "30081651" // the rated leg
	batchJoin = "30081652" // rate SHARE, amount 0
)

// batchShareFiles is shareFiles with the joining leg on V5 rate code SHARE, as V5 exports it:
// alone in a folder, that code is what tells that the leg joins.
func batchShareFiles(t *testing.T) (main, join string) {
	t.Helper()
	files := shareFiles(t, batchMain, batchJoin)
	b := string(mustRead(t, files[1]))
	if !strings.Contains(b, "<ratePlanCode>OPRO15B<") {
		t.Fatal("the sample's rate code changed")
	}
	b = strings.ReplaceAll(b, "<ratePlanCode>OPRO15B<", "<ratePlanCode>SHARE<")
	if err := os.WriteFile(files[1], []byte(b), 0o644); err != nil {
		t.Fatal(err)
	}
	return files[0], files[1]
}

func batchOptions(t *testing.T, st *store.Store, cloud Cloud) PostOptions {
	o := shareOptions(t, st, cloud)
	withShareRate(t, &o)
	o.Workers = 1
	return o
}

// TestMainLegPostedAlone: the rated leg whose partner is not in the folder and not in OPERA
// Cloud yet is created with its room; the share join waits for the partner as a job, and the
// file is Pending. Nothing is read or combined.
func TestMainLegPostedAlone(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	main, _ := batchShareFiles(t)
	res, err := Post(ctx, []string{main}, batchOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if res.Reservations.Created != 1 || *res.Shares != (ShareCounts{Waiting: 1}) || cloud.shareReads+cloud.sharePosts != 0 {
		t.Fatalf("%+v shares %+v, %d reads %d posts; %v", res.Reservations, res.Shares, cloud.shareReads, cloud.sharePosts, errorsOf(res.Problems))
	}
	if len(cloud.resBodies) != 1 || !strings.Contains(cloud.resBodies[0], `"roomId"`) {
		t.Errorf("the main leg is created with its room: %d bodies", len(cloud.resBodies))
	}
	j := stepJob(t, st, batchJoin, store.StepCombineShare)
	if j.Status != store.Waiting || j.WaitingOn != "reservation:"+batchJoin || j.File != main || res.Files[main] != FilePending {
		t.Errorf("job %s waiting on %q, file %s; file outcome %s", j.Status, j.WaitingOn, j.File, res.Files[main])
	}
	if !hasProblem(res.Problems, "share with "+batchJoin+" waits until both legs are posted") {
		t.Errorf("no waiting warning: %v", res.Problems)
	}
}

// TestJoiningLegWaitsForMain: the SHARE leg whose main leg is not in the folder and not in
// OPERA Cloud yet is not created: its create waits for the main leg and the file is Pending.
// The dry run and validate show the same leg waiting and name the main leg.
func TestJoiningLegWaitsForMain(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	_, join := batchShareFiles(t)
	o := batchOptions(t, st, cloud)
	res, err := Post(ctx, []string{join}, o)
	if err != nil {
		t.Fatal(err)
	}
	if len(cloud.resBodies) != 0 || res.Reservations.Waiting != 1 || res.Reservations.Created != 0 || *res.Shares != (ShareCounts{Waiting: 1}) {
		t.Fatalf("%d creates, %+v shares %+v; %v", len(cloud.resBodies), res.Reservations, res.Shares, errorsOf(res.Problems))
	}
	j := stepJob(t, st, batchJoin, store.StepCreate)
	if j.Status != store.Waiting || j.WaitingOn != "reservation:"+batchMain || res.Files[join] != FilePending {
		t.Errorf("create job %s waiting on %q; file %s", j.Status, j.WaitingOn, res.Files[join])
	}
	if _, ok, _ := st.Get(ctx, store.EntityReservation, batchJoin, store.StepCombineShare); ok {
		t.Error("a share job for a leg that is not created")
	}
	if !hasProblem(res.Problems, "waits for its main leg "+batchMain) || len(errorsOf(res.Problems)) != 0 {
		t.Errorf("problems %v", res.Problems)
	}

	t.Run("dry run", func(t *testing.T) {
		for _, withStore := range []bool{false, true} {
			po := Options{CreateEmbedded: true, Profile: o.Profile, Reservation: o.Reservation, Workers: 1}
			if withStore {
				po.Store = st
			}
			plan, err := BuildPlan(ctx, []string{join}, po)
			if err != nil {
				t.Fatal(err)
			}
			if plan.Reservations.Waiting != 1 || len(plan.Waiting) != 1 || plan.Waiting[0].SrcID != batchJoin ||
				!slices.Contains(plan.Waiting[0].Missing, "reservation:"+batchMain) {
				t.Errorf("store %v: %+v waiting %+v", withStore, plan.Reservations, plan.Waiting)
			}
			for _, r := range plan.Requests {
				if r.Entity == store.EntityReservation {
					t.Errorf("store %v: planned %s for a leg that waits", withStore, r.Operation)
				}
			}
		}
	})

	t.Run("validate", func(t *testing.T) {
		parsed, err := oxi.ParseFile(join)
		if err != nil {
			t.Fatal(err)
		}
		in := []ReservationFile{{Path: join, Reservation: parsed.Reservation}}
		got := ShareWaits(ctx, in, o.Reservation, st)
		if len(got) != 1 || got[0].SrcID != batchJoin || got[0].Code != batchMain || got[0].Severity != "pending" ||
			!strings.Contains(got[0].Problem, "waits for its main leg "+batchMain) {
			t.Errorf("%+v", got)
		}
		off := o.Reservation
		off.ShareRoomless = false // combine shares off: every leg is posted as it is
		if got := ShareWaits(ctx, in, off, st); len(got) != 0 {
			t.Errorf("combine shares off: %+v", got)
		}
	})
}

// TestPairSharesFromStore: one share pair posted in two runs, one file each. The partner done
// in the job store forms the pair with its cloud ID; the room is the one the cloud main leg
// holds; a re-post sends nothing.
func TestPairSharesFromStore(t *testing.T) {
	ctx := context.Background()

	t.Run("main leg first", func(t *testing.T) {
		cloud := newFakeCloud()
		st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
		main, join := batchShareFiles(t)
		o := batchOptions(t, st, cloud)
		if _, err := Post(ctx, []string{main}, o); err != nil {
			t.Fatal(err)
		}
		res, err := Post(ctx, []string{join}, o)
		if err != nil {
			t.Fatal(err)
		}
		mainCloud, _, _ := st.DstID(ctx, store.EntityReservation, batchMain)
		joinCloud, okJoin, _ := st.DstID(ctx, store.EntityReservation, batchJoin)
		if !okJoin || res.Reservations.Created != 1 || *res.Shares != (ShareCounts{Created: 1}) || cloud.sharePosts != 1 {
			t.Fatalf("%+v shares %+v, %d posts; %v", res.Reservations, res.Shares, cloud.sharePosts, errorsOf(res.Problems))
		}
		want := mainCloud + ` {"criteria":{"combineShareInstruction":{"distributionType":"Entire"},"existingReservationId":{"id":"` + joinCloud + `","type":"Reservation"},"hotelId":"AJM"}}`
		if cloud.shareBodies[0] != want {
			t.Errorf("combine call\n got %s\nwant %s", cloud.shareBodies[0], want)
		}
		if len(cloud.resBodies) != 2 || strings.Contains(cloud.resBodies[1], `"roomId"`) {
			t.Errorf("the joining leg is created without a room: %d bodies", len(cloud.resBodies))
		}
		room := cloud.stays[mainCloud].Room
		if room == "" || cloud.stays[joinCloud].Room != room || len(cloud.assignBodies) != 1 || !strings.HasPrefix(cloud.assignBodies[0], joinCloud+" ") {
			t.Errorf("rooms main %q join %q, assigns %v", room, cloud.stays[joinCloud].Room, cloud.assignBodies)
		}
		// The job run 1 parked is the one run 2 finished, now with the joining leg's file.
		j := stepJob(t, st, batchJoin, store.StepCombineShare)
		if j.Status != store.Done || j.File != join || res.Files[join] != FileSuccess {
			t.Errorf("job %s file %s; file outcome %s", j.Status, j.File, res.Files[join])
		}

		creates, reads, stays := len(cloud.resBodies), cloud.shareReads, cloud.stayReads
		again, err := Post(ctx, []string{join}, o)
		if err != nil {
			t.Fatal(err)
		}
		if *again.Shares != (ShareCounts{Existing: 1}) || len(cloud.resBodies) != creates || cloud.sharePosts != 1 ||
			cloud.shareReads != reads || cloud.stayReads != stays || len(cloud.assignBodies) != 1 || again.Files[join] != FileSuccess {
			t.Errorf("re-post %+v: %d creates, %d share posts, %d share reads, %d stay reads, %d assigns, file %s", again.Shares,
				len(cloud.resBodies)-creates, cloud.sharePosts-1, cloud.shareReads-reads, cloud.stayReads-stays, len(cloud.assignBodies)-1, again.Files[join])
		}
	})

	// The joining leg is in OPERA Cloud already (posted with combine shares off, so with its
	// room); the main leg arrives alone and the pair is combined from it.
	t.Run("joining leg first", func(t *testing.T) {
		cloud := newFakeCloud()
		st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
		main, join := batchShareFiles(t)
		off := batchOptions(t, st, cloud)
		off.CombineShares, off.Reservation.ShareRoomless = false, false
		if _, err := Post(ctx, []string{join}, off); err != nil {
			t.Fatal(err)
		}
		res, err := Post(ctx, []string{main}, batchOptions(t, st, cloud))
		if err != nil {
			t.Fatal(err)
		}
		mainCloud, _, _ := st.DstID(ctx, store.EntityReservation, batchMain)
		joinCloud, _, _ := st.DstID(ctx, store.EntityReservation, batchJoin)
		j := stepJob(t, st, batchJoin, store.StepCombineShare)
		if *res.Shares != (ShareCounts{Created: 1}) || cloud.sharePosts != 1 || !strings.HasPrefix(cloud.shareBodies[0], mainCloud+" ") ||
			!strings.Contains(cloud.shareBodies[0], `"id":"`+joinCloud+`"`) || j.Status != store.Done || res.Files[main] != FileSuccess {
			t.Errorf("%+v, %d posts %v, job %s, file %s; %v", res.Shares, cloud.sharePosts, cloud.shareBodies, j.Status, res.Files[main], errorsOf(res.Problems))
		}
	})

	// The cloud main leg holds another room than the joining leg's V5 room: not combined.
	t.Run("rooms differ", func(t *testing.T) {
		cloud := newFakeCloud()
		st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
		main, join := batchShareFiles(t)
		o := batchOptions(t, st, cloud)
		if _, err := Post(ctx, []string{main}, o); err != nil {
			t.Fatal(err)
		}
		mainCloud, _, _ := st.DstID(ctx, store.EntityReservation, batchMain)
		stay := cloud.stays[mainCloud]
		stay.Room = "0999"
		cloud.stays[mainCloud] = stay
		res, err := Post(ctx, []string{join}, o)
		if err != nil {
			t.Fatal(err)
		}
		j := stepJob(t, st, batchJoin, store.StepCombineShare)
		if *res.Shares != (ShareCounts{Failed: 1}) || cloud.sharePosts != 0 || len(cloud.assignBodies) != 0 || j.Status != store.Failed ||
			!hasProblem(res.Problems, "share legs hold different rooms") || res.Files[join] != FilePending {
			t.Errorf("%+v, %d posts, %d assigns, job %s, file %s; %v", res.Shares, cloud.sharePosts, len(cloud.assignBodies), j.Status, res.Files[join], res.Problems)
		}
	})
}
