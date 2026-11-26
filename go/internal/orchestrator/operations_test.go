package orchestrator

import (
	"context"
	"path/filepath"
	"testing"

	"oxi2ohip/internal/mapping"
)

// planOps is the dry run's count of the optional operations for these files.
func planOps(t *testing.T, files []string, opt Options) Operations {
	t.Helper()
	p, err := BuildPlan(context.Background(), files, opt)
	if err != nil {
		t.Fatal(err)
	}
	return p.Operations
}

// TestPlanOperations (phase 20x): the dry run counts what each optional operation of the live
// post would touch, whatever its switch is, and leaves out what an earlier run did.
func TestPlanOperations(t *testing.T) {
	ctx := context.Background()

	t.Run("check-in on and off the business date", func(t *testing.T) {
		files := inHouseFile(t, "1209") // arrives 2026-06-13
		o := checkInOptions(t, nil, nil, "2026-06-13")
		opt := Options{CreateEmbedded: true, Profile: o.Profile, Reservation: o.Reservation, Workers: 1}
		if got := planOps(t, files, opt); got.CheckIns != (CheckInPlan{Planned: 1}) {
			t.Errorf("arrival day: %+v", got)
		}
		// Arriving after the business date: left Reserved (one that arrived earlier is posted
		// from the business date, so it is checked in).
		opt.Reservation.BusinessDate = "2026-06-12"
		if got := planOps(t, files, opt); got.CheckIns != (CheckInPlan{OtherDate: 1}) {
			t.Errorf("another day: %+v", got)
		}
		// A reservation that is not in house has no check-in.
		if got := planOps(t, copyReservations(t, "30081651"), opt); got.CheckIns != (CheckInPlan{}) {
			t.Errorf("reserved: %+v", got)
		}
	})

	t.Run("check-in done by an earlier run", func(t *testing.T) {
		cloud := newFakeCloud()
		st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
		files := inHouseFile(t, "1209")
		o := checkInOptions(t, st, cloud, "2026-06-13")
		if res, err := Post(ctx, files, o); err != nil || res.CheckIns == nil || res.CheckIns.Created != 1 {
			t.Fatalf("post %+v %v", res, err)
		}
		opt := Options{CreateEmbedded: true, Profile: o.Profile, Reservation: o.Reservation, Workers: 1, Store: st}
		if got := planOps(t, files, opt); got.CheckIns != (CheckInPlan{}) {
			t.Errorf("after the check-in: %+v", got)
		}
	})

	t.Run("share pair", func(t *testing.T) {
		o := shareOptions(t, nil, nil)
		opt := Options{CreateEmbedded: true, Profile: o.Profile, Reservation: o.Reservation, Workers: 1}
		if got := planOps(t, shareFiles(t, "30081651", "30081652"), opt); got.Shares != 1 {
			t.Errorf("%+v", got)
		}
	})

	t.Run("cancel with the switch off and on", func(t *testing.T) {
		files := copyReservations(t, cancelledRID)
		dir := filepath.Dir(files[0])
		files = append(files, cancelled(t, dir, "c1.xml", "03"), cancelled(t, dir, "c2.xml", "03"))
		opt := options(t, 4, nil)
		opt.Reservation.Resolver.Mapping.Files[mapping.CancellationReasonFile] = cancelOptions(t, nil, nil).Reservation.Resolver.Mapping.File(mapping.CancellationReasonFile)
		for _, on := range []bool{false, true} {
			opt.Reservation.CancellationSync = on
			p, err := BuildPlan(ctx, files, opt)
			if err != nil {
				t.Fatal(err)
			}
			// One reservation, cancelled once (the second copy is ignored).
			if p.Operations.Cancels != 1 {
				t.Errorf("switch %v: %+v", on, p.Operations)
			}
			if n := cancelRequests(p.Requests); (n == 1) != on {
				t.Errorf("switch %v: %d cancel requests", on, n)
			}
		}
	})

	t.Run("AR account", func(t *testing.T) {
		_, withAR := copySamples(t, "11214") // CORPORATE, mfARNumber CC0001
		opt := options(t, 1, nil)
		if got := planOps(t, withAR, opt); got.ARAccounts != 1 {
			t.Errorf("profile with an AR number: %+v", got)
		}
		_, without := copySamples(t, "15464")
		if got := planOps(t, without, opt); got.ARAccounts != 0 {
			t.Errorf("profile without an AR number: %+v", got)
		}
		// Created by an earlier run: not counted again.
		st := openStore(t, filepath.Join(t.TempDir(), "s.db"))
		if res, err := Post(ctx, withAR, postOptions(t, st, newFakeCloud())); err != nil || res.ARAccounts.Created != 1 {
			t.Fatalf("post %+v %v", res, err)
		}
		opt.Store = st
		if got := planOps(t, withAR, opt); got.ARAccounts != 0 {
			t.Errorf("after the account was created: %+v", got)
		}
	})

	t.Run("block at the create and later", func(t *testing.T) {
		o := postOptions(t, nil, nil)
		opt := Options{CreateEmbedded: true, Profile: o.Profile, Reservation: o.Reservation, Block: o.Block, Workers: 2}
		files := blockFiles(t, true) // the block and its reservation
		if got := planOps(t, files, opt); got.BlockLinks != (BlockLinkPlan{AtCreate: 1}) {
			t.Errorf("block in the run: %+v", got)
		}
		// The reservation alone: its block is neither in the cloud nor in the run.
		if got := planOps(t, files[1:], opt); got.BlockLinks != (BlockLinkPlan{Later: 1}) {
			t.Errorf("block later: %+v", got)
		}
	})
}
