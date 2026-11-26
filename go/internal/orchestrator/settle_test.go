package orchestrator

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
)

// Phase 39b (user, 2026-11-26): a file goes to Failed only when one of its own records is not in
// OPERA Cloud; a created record whose later step was refused waits in Pending.

// TestSettleFixedChargeRefused: the reservation is created, its fixed charge refused (PDXSIN-UAT
// run 20261126-115920, FOF01976): the file is Pending, the counts still say failed.
func TestSettleFixedChargeRefused(t *testing.T) {
	cloud := newFakeCloud()
	cloud.fixedErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "postFixedCharges", Status: 400, Detail: "Transaction revenue date must be before the reservation departure date."}, false
	}
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := withFixedCharge(t)
	res, _ := Post(context.Background(), files, postOptions(t, st, cloud))
	if res.Reservations.Created != 1 || *res.FixedCharges != (ARCounts{Failed: 1}) || res.Files[files[0]] != FilePending {
		t.Errorf("%+v %+v file %s", res.Reservations, res.FixedCharges, res.Files[files[0]])
	}
}

// TestSettleBlockGridRefused: the block is created, its grid refused: the block file is Pending.
func TestSettleBlockGridRefused(t *testing.T) {
	cloud := newFakeCloud()
	cloud.rateDrop = true
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := blockFiles(t, false)
	res, _ := Post(context.Background(), files, postOptions(t, st, cloud))
	if *res.Blocks != (BlockCounts{Failed: 1}) || res.Files[files[0]] != FilePending {
		t.Errorf("%+v file %s", res.Blocks, res.Files[files[0]])
	}
}

// TestSettleCreateRefusedStaysFailed: a refused create keeps the file in Failed, also next to a
// created reservation of another file.
func TestSettleCreateRefusedStaysFailed(t *testing.T) {
	cloud := newFakeCloud()
	cloud.resErr = func(n int) (error, bool) {
		if n == 1 {
			return &ohip.HTTPError{Op: "postReservation", Status: 400, Detail: "There are no more rooms available"}, false
		}
		return nil, false
	}
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	opt := postOptions(t, st, cloud)
	opt.Workers = 1
	files := copyReservations(t, "30081651", "29525401")
	res, _ := Post(context.Background(), files, opt)
	failed, other := 0, 0
	for _, f := range files {
		switch res.Files[f] {
		case FileFailed:
			failed++
		case FileSuccess:
			other++
		}
	}
	if res.Reservations.Failed != 1 || res.Reservations.Created != 1 || failed != 1 || other != 1 {
		t.Errorf("%+v files %v", res.Reservations, res.Files)
	}
}

// TestSettleDuplicateFollowsPosted: a second file of the same V5 reservation ID that is not one
// of its versions (a cancelled message, cancellationSync off) is not posted and goes where the
// posted file goes, with a warning (phase 39b; was Failed).
func TestSettleDuplicateFollowsPosted(t *testing.T) {
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := copyReservations(t, "29525401")
	dup := filepath.Join(filepath.Dir(files[0]), "zz.29525401.xml")
	b := strings.Replace(string(mustRead(t, files[0])), `reservationStatusType="RESERVED"`, `reservationStatusType="CANCELED"`, 1)
	if err := os.WriteFile(dup, []byte(b), 0o644); err != nil {
		t.Fatal(err)
	}
	opt := postOptions(t, st, cloud)
	opt.CancellationSync = false
	res, _ := Post(context.Background(), append(files, dup), opt)
	if res.Files[dup] != res.Files[files[0]] || res.Files[files[0]] != FileSuccess || res.Reservations.Invalid != 0 ||
		!hasProblem(res.Problems, "goes where") {
		t.Errorf("%+v files %v; %v", res.Reservations, res.Files, errorsOf(res.Problems))
	}
}
