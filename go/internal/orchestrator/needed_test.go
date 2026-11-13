package orchestrator

import (
	"context"
	"path/filepath"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
)

// Phase 21a: no file is Success while a step its record needs is open, and the open step has
// a job, so the store alone tells what is open.

// stepJob reads the job of a reservation's step; a missing job has status "".
func stepJob(t *testing.T, st *store.Store, rid, step string) store.Job {
	t.Helper()
	j, _, err := st.Get(context.Background(), store.EntityReservation, rid, step)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

// stopAtReservation stops the run from inside the n-th reservation create: that create
// finishes, nothing new starts and the post-phases are left for the next run.
func stopAtReservation(cloud *fakeCloud, ctrl *Control, n int) {
	cloud.resErr = func(i int) (error, bool) {
		if i == n {
			ctrl.Stop()
		}
		return nil, false
	}
}

// TestRoomRoutingWaitsKeepsFile: a routing whose target is not in OPERA Cloud waits as a job
// and keeps its file Pending; once the target is posted the routing is done and the file is
// Success.
func TestRoomRoutingWaitsKeepsFile(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := withRoomRouting(t)
	res, err := Post(ctx, files[:1], postOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	j := stepJob(t, st, "30081651", store.StepRoomRouting)
	if res.Reservations.Created != 1 || res.Files[files[0]] != FilePending || j.Status != store.Waiting || j.WaitingOn != "reservation:29525401" {
		t.Fatalf("target missing: %+v, file %s, job %s waiting on %q", res.Reservations, res.Files[files[0]], j.Status, j.WaitingOn)
	}
	res, err = Post(ctx, files, postOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	j = stepJob(t, st, "30081651", store.StepRoomRouting)
	if j.Status != store.Done || j.WaitingOn != "" || res.Files[files[0]] != FileSuccess || res.Files[files[1]] != FileSuccess || len(cloud.roomRoutingBodies) != 1 {
		t.Errorf("target posted: job %s waiting on %q, files %s %s, %d routings; %v", j.Status, j.WaitingOn,
			res.Files[files[0]], res.Files[files[1]], len(cloud.roomRoutingBodies), errorsOf(res.Problems))
	}
}

// TestRoomRoutingFailedKeepsFile: a room routing that failed is an open step of a
// reservation that was created: its file is Pending, not Success. Both reservations and their
// own routing to profiles are posted first, so only the room routing is left to fail.
func TestRoomRoutingFailedKeepsFile(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := withRoomRouting(t)
	for _, run := range [][]string{files[:1], files[1:]} {
		if res, err := Post(ctx, run, postOptions(t, st, cloud)); err != nil || res.Reservations.Created != 1 || res.Routing.Failed != 0 {
			t.Fatalf("setup: %v %+v", err, res)
		}
	}
	cloud.routeDrop = true // accepted but not stored: the read-back fails the step
	res, err := Post(ctx, files, postOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if j := stepJob(t, st, "30081651", store.StepRoomRouting); res.Routing.Failed != 0 || j.Status != store.Failed ||
		res.Files[files[0]] != FilePending || res.Files[files[1]] != FileSuccess {
		t.Errorf("routing %+v, job %s, files %s %s; %v", res.Routing, j.Status, res.Files[files[0]], res.Files[files[1]], errorsOf(res.Problems))
	}
}

// TestShareWaitingKeepsFile: a share whose joining leg was refused waits as a job of the
// joining leg, and the main leg's file is not Success either: the join needs both files.
func TestShareWaitingKeepsFile(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.resErr = func(n int) (error, bool) {
		if n == 2 {
			return &ohip.HTTPError{Op: "postReservation", Status: 400, Detail: "rate code invalid"}, false
		}
		return nil, false
	}
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	o := shareOptions(t, st, cloud)
	o.Workers = 1
	files := shareFiles(t, "30081651", "30081652")
	res, err := Post(ctx, files, o)
	if err != nil {
		t.Fatal(err)
	}
	j := stepJob(t, st, "30081652", store.StepCombineShare)
	if res.Reservations.Created != 1 || res.Reservations.Failed != 1 || *res.Shares != (ShareCounts{Waiting: 1}) {
		t.Fatalf("%+v %+v", res.Reservations, res.Shares)
	}
	if res.Files[files[0]] != FilePending || res.Files[files[1]] != FileFailed || j.Status != store.Waiting || j.WaitingOn != "reservation:30081652" {
		t.Errorf("files %s %s, job %s waiting on %q", res.Files[files[0]], res.Files[files[1]], j.Status, j.WaitingOn)
	}
	// Fixed in OPERA Cloud: the next run creates the leg, combines and both files are Success.
	cloud.resErr = nil
	res, err = Post(ctx, files, o)
	if err != nil {
		t.Fatal(err)
	}
	j = stepJob(t, st, "30081652", store.StepCombineShare)
	if *res.Shares != (ShareCounts{Created: 1}) || cloud.sharePosts != 1 || j.Status != store.Done ||
		res.Files[files[0]] != FileSuccess || res.Files[files[1]] != FileSuccess {
		t.Errorf("next run: %+v, %d posts, job %s, files %s %s; %v", res.Shares, cloud.sharePosts, j.Status,
			res.Files[files[0]], res.Files[files[1]], errorsOf(res.Problems))
	}
}

// TestShareOpenKeepsBothFiles: a combine OPERA Cloud refuses keeps the file of the main leg
// Pending too, although the job belongs to the joining leg.
func TestShareOpenKeepsBothFiles(t *testing.T) {
	cloud := newFakeCloud()
	cloud.shareErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "combineShareReservations", Status: 400, Detail: "share refused"}, false
	}
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := shareFiles(t, "30081651", "30081652")
	res, err := Post(context.Background(), files, shareOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if j := stepJob(t, st, "30081652", store.StepCombineShare); j.Status != store.Failed || res.Files[files[0]] != FilePending || res.Files[files[1]] != FilePending {
		t.Errorf("job %s, files %s %s", j.Status, res.Files[files[0]], res.Files[files[1]])
	}
}

// TestStopKeepsPostPhaseFiles: a stop leaves the post-phases for the next run (decisions.md
// 2026-11-07); the steps that did not start get a pending job and their files stay Pending.
// The next run does them once and the files are Success.
func TestStopKeepsPostPhaseFiles(t *testing.T) {
	ctx := context.Background()
	t.Run("room routing", func(t *testing.T) {
		cloud := newFakeCloud()
		ctrl := NewControl()
		stopAtReservation(cloud, ctrl, 2)
		st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
		files := withRoomRouting(t)
		o := postOptions(t, st, cloud)
		o.Workers = 1
		res, err := Post(WithControl(ctx, ctrl), files, o)
		if err != nil {
			t.Fatal(err)
		}
		j := stepJob(t, st, "30081651", store.StepRoomRouting)
		if !res.Stopped || res.Reservations.Created != 2 || res.RoomRouting != nil || len(cloud.roomRoutingBodies) != 0 {
			t.Fatalf("stopped %v, %+v, routing %+v, %d bodies", res.Stopped, res.Reservations, res.RoomRouting, len(cloud.roomRoutingBodies))
		}
		if j.Status != store.Pending || j.WaitingOn != "" || j.Attempt != 0 || res.Files[files[0]] != FilePending || res.Files[files[1]] != FileSuccess {
			t.Errorf("job %s (attempt %d, waiting on %q), files %s %s", j.Status, j.Attempt, j.WaitingOn, res.Files[files[0]], res.Files[files[1]])
		}
		cloud.resErr = nil
		res, err = Post(ctx, files, postOptions(t, st, cloud))
		if err != nil {
			t.Fatal(err)
		}
		if j = stepJob(t, st, "30081651", store.StepRoomRouting); j.Status != store.Done || len(cloud.roomRoutingBodies) != 1 ||
			cloud.resCreates != 2 || res.Files[files[0]] != FileSuccess {
			t.Errorf("next run: job %s, %d routings, %d creates, file %s", j.Status, len(cloud.roomRoutingBodies), cloud.resCreates, res.Files[files[0]])
		}
	})
	t.Run("share and check-in", func(t *testing.T) {
		cloud := newFakeCloud()
		ctrl := NewControl()
		stopAtReservation(cloud, ctrl, 2)
		st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
		files := shareFiles(t, "30081651", "30081652")
		for _, f := range files {
			changeFile(t, f, `reservationStatusType="RESERVED"`, `reservationStatusType="INHOUSE"`)
		}
		opts := func() PostOptions {
			o := shareOptions(t, st, cloud)
			o.CheckIn = true
			o.Reservation.BusinessDate = "2026-06-13"
			o.Workers = 1
			return o
		}
		res, err := Post(WithControl(ctx, ctrl), files, opts())
		if err != nil {
			t.Fatal(err)
		}
		if !res.Stopped || res.Reservations.Created != 2 || res.Shares != nil || res.CheckIns != nil || cloud.sharePosts+len(cloud.checkInBodies) != 0 {
			t.Fatalf("stopped %v, %+v, shares %+v, check-ins %+v", res.Stopped, res.Reservations, res.Shares, res.CheckIns)
		}
		for _, c := range []struct{ rid, step string }{
			{"30081652", store.StepCombineShare}, {"30081651", store.StepCheckIn}, {"30081652", store.StepCheckIn},
		} {
			if j := stepJob(t, st, c.rid, c.step); j.Status != store.Pending || j.Attempt != 0 {
				t.Errorf("%s %s: job %q, attempt %d", c.rid, c.step, j.Status, j.Attempt)
			}
		}
		if j := stepJob(t, st, "30081651", store.StepCombineShare); j.Status != "" {
			t.Errorf("main leg has a combine job (%s): the job belongs to the joining leg", j.Status)
		}
		if res.Files[files[0]] != FilePending || res.Files[files[1]] != FilePending {
			t.Errorf("files %s %s", res.Files[files[0]], res.Files[files[1]])
		}
		cloud.resErr = nil
		res, err = Post(ctx, files, opts())
		if err != nil {
			t.Fatal(err)
		}
		if cloud.sharePosts != 1 || len(cloud.checkInBodies) != 2 || cloud.resCreates != 2 ||
			res.Files[files[0]] != FileSuccess || res.Files[files[1]] != FileSuccess {
			t.Errorf("next run: %d share posts, %d check-ins, %d creates, files %s %s; %v", cloud.sharePosts, len(cloud.checkInBodies),
				cloud.resCreates, res.Files[files[0]], res.Files[files[1]], errorsOf(res.Problems))
		}
	})
}

// TestCheckInOtherDateKeepsFile: an in-house reservation that is not checked in (its arrival is
// not the business date, or it has no room) keeps its file Pending, with a job that says why
// and no check-in call; the run on the arrival date checks it in.
func TestCheckInOtherDateKeepsFile(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := inHouseFile(t, "1209")
	res, err := Post(ctx, files, checkInOptions(t, st, cloud, "2026-06-12"))
	if err != nil {
		t.Fatal(err)
	}
	j := stepJob(t, st, "30081651", store.StepCheckIn)
	if *res.CheckIns != (CheckInCounts{OtherDate: 1}) || len(cloud.checkInBodies) != 0 || res.Files[files[0]] != FilePending ||
		j.Status != store.Waiting || j.WaitingOn != "businessDate:2026-06-13" {
		t.Fatalf("%+v, %d check-ins, file %s, job %s waiting on %q", res.CheckIns, len(cloud.checkInBodies), res.Files[files[0]], j.Status, j.WaitingOn)
	}
	res, err = Post(ctx, files, checkInOptions(t, st, cloud, "2026-06-13"))
	if err != nil {
		t.Fatal(err)
	}
	if j = stepJob(t, st, "30081651", store.StepCheckIn); *res.CheckIns != (CheckInCounts{Created: 1}) || j.Status != store.Done || j.WaitingOn != "" ||
		res.Files[files[0]] != FileSuccess {
		t.Errorf("arrival date: %+v, job %s, file %s; %v", res.CheckIns, j.Status, res.Files[files[0]], errorsOf(res.Problems))
	}

	// No room in V5: the check-in cannot be sent; a failed job holds the reason.
	cloud = newFakeCloud()
	st = openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files = inHouseFile(t, "")
	res, err = Post(ctx, files, checkInOptions(t, st, cloud, "2026-06-13"))
	if err != nil {
		t.Fatal(err)
	}
	if j = stepJob(t, st, "30081651", store.StepCheckIn); *res.CheckIns != (CheckInCounts{Invalid: 1}) || j.Status != store.Failed || j.LastError == "" ||
		j.Attempt != 0 || res.Files[files[0]] != FilePending {
		t.Errorf("no room: %+v, job %s (%q, attempt %d), file %s", res.CheckIns, j.Status, j.LastError, j.Attempt, res.Files[files[0]])
	}

	// The switch off: no check-in is needed, the file is Success and no job is made.
	cloud = newFakeCloud()
	st = openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files = inHouseFile(t, "1209")
	res, err = Post(ctx, files, postOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if j = stepJob(t, st, "30081651", store.StepCheckIn); j.Status != "" || res.Files[files[0]] != FileSuccess {
		t.Errorf("switch off: job %q, file %s", j.Status, res.Files[files[0]])
	}
}

// TestChangedInvalidIsPending: a record in OPERA Cloud whose export changed into an invalid
// version is invalid (file Pending), not skipped: the new version is not in OPERA Cloud. The
// same record with an unchanged file stays skipped (Success).
func TestChangedInvalidIsPending(t *testing.T) {
	ctx := context.Background()
	t.Run("reservation", func(t *testing.T) {
		cloud := newFakeCloud()
		st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
		files := copyReservations(t, "29525401")
		opt := updateOptions(t, st, cloud)
		if res, _ := Post(ctx, files, opt); res.Reservations.Created != 1 {
			t.Fatalf("create: %+v %v", res.Reservations, errorsOf(res.Problems))
		}
		res, err := Post(ctx, files, opt)
		if err != nil {
			t.Fatal(err)
		}
		if res.Reservations.Skipped != 1 || res.Files[files[0]] != FileSuccess {
			t.Fatalf("unchanged: %+v, file %s", res.Reservations, res.Files[files[0]])
		}
		changeFile(t, files[0], "<ratePlanCode>O15A4<", "<ratePlanCode>NOSUCH<")
		res, err = Post(ctx, files, opt)
		if err != nil {
			t.Fatal(err)
		}
		if res.Reservations.Invalid != 1 || res.Reservations.Skipped != 0 || res.Files[files[0]] != FilePending ||
			cloud.resCreates != 1 || len(cloud.linkBodies) != 0 || !hasProblem(res.Problems, "the new version is invalid, not updated") {
			t.Errorf("changed and invalid: %+v, file %s, %d creates %d updates; %v", res.Reservations, res.Files[files[0]],
				cloud.resCreates, len(cloud.linkBodies), res.Problems)
		}
		if j, _, _ := st.Get(ctx, store.EntityReservation, "29525401", store.StepCreate); j.Status != store.Done {
			t.Errorf("create job %s: the reservation stays done", j.Status)
		}
		// The dry run counts it the same way.
		po := options(t, 1, st)
		po.UpdateChanged = true
		plan, err := BuildPlan(ctx, files, po)
		if err != nil {
			t.Fatal(err)
		}
		if plan.Reservations.Invalid != 1 || plan.Reservations.Skipped != 0 {
			t.Errorf("dry run: %+v", plan.Reservations)
		}
	})
	t.Run("profile", func(t *testing.T) {
		cloud := newFakeCloud()
		_, files := copySamples(t, "15470")
		st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
		opt := updateOptions(t, st, cloud)
		if res, _ := Post(ctx, files, opt); res.Profiles.Created != 1 {
			t.Fatalf("create: %+v", res.Profiles)
		}
		res, err := Post(ctx, files, opt)
		if err != nil {
			t.Fatal(err)
		}
		if res.Profiles.Skipped != 1 || res.Files[files[0]] != FileSuccess {
			t.Fatalf("unchanged: %+v, file %s", res.Profiles, res.Files[files[0]])
		}
		changeFile(t, files[0], "<mfAddressLanguage>E<", "<mfAddressLanguage>NOSUCH<")
		res, err = Post(ctx, files, opt)
		if err != nil {
			t.Fatal(err)
		}
		if res.Profiles.Invalid != 1 || res.Profiles.Skipped != 0 || res.Files[files[0]] != FilePending || cloud.creates != 1 || cloud.profilePuts != 0 {
			t.Errorf("changed and invalid: %+v, file %s, %d creates %d PUTs; %v", res.Profiles, res.Files[files[0]], cloud.creates, cloud.profilePuts, res.Problems)
		}
		if j, _, _ := st.Get(ctx, store.EntityProfile, "15470", store.StepCreate); j.Status != store.Done {
			t.Errorf("create job %s: the profile stays done", j.Status)
		}
		po := options(t, 1, st)
		po.UpdateChanged = true
		plan, err := BuildPlan(ctx, files, po)
		if err != nil {
			t.Fatal(err)
		}
		if plan.Profiles.Invalid != 1 || plan.Profiles.Skipped != 0 {
			t.Errorf("dry run: %+v", plan.Profiles)
		}
	})
}
