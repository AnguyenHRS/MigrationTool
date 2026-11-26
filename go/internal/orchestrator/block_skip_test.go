package orchestrator

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/catalogue"
)

// skipFlow: block statuses with OPERA's room status types, as HRSSG answers them (phase 28b).
var skipFlow = map[string]string{catalogue.ListBlockStatuses: `{"items": [
	{"code": "CXL", "description": "", "group": "Cancel"},
	{"code": "DEF", "description": "", "group": "DeductInv", "next": ["CXL"]},
	{"code": "INQ", "description": "", "group": "Inquiry", "next": ["DEF", "CXL"]}
], "list": "blockStatuses", "source": "cloud"}`}

// cancelledBlockFiles are blockFiles with the block in V5 status CXL.
func cancelledBlockFiles(t *testing.T, withReservation bool) []string {
	t.Helper()
	files := blockFiles(t, withReservation)
	raw := strings.Replace(string(mustRead(t, files[0])), "<mfBookingStatus>DEF</mfBookingStatus>", "<mfBookingStatus>CXL</mfBookingStatus>", 1)
	if err := os.WriteFile(files[0], []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	return files
}

// TestPostBlockSkippedIsIgnore: a cancelled V5 block sends nothing (not even its group
// profile), leaves no job and its file goes to Ignore.
func TestPostBlockSkippedIsIgnore(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := cancelledBlockFiles(t, false)
	res, err := Post(ctx, files, withCatalogue(t, postOptions(t, st, cloud), skipFlow))
	if err != nil {
		t.Fatal(err)
	}
	if *res.Blocks != (BlockCounts{Ignored: 1}) || cloud.blockCreates != 0 || len(cloud.statusBodies) != 0 || cloud.creates != 0 {
		t.Fatalf("blocks %+v, %d block creates, %d status calls, %d profile creates; %v", res.Blocks, cloud.blockCreates, len(cloud.statusBodies), cloud.creates, res.Problems)
	}
	if res.Files[files[0]] != FileIgnore {
		t.Errorf("file outcome %q", res.Files[files[0]])
	}
	if _, ok, _ := st.Get(ctx, "block", "TST130626X", "create"); ok {
		t.Error("a job was stored for a skipped block")
	}
	found := false
	for _, p := range res.Problems {
		found = found || strings.Contains(p.Problem, "is Cancel in OPERA Cloud (CXL): not migrated")
	}
	if !found {
		t.Errorf("no reason given: %v", res.Problems)
	}
}

// TestPostReservationOfSkippedBlock: the reservation of a cancelled block is created without
// the block link and does not wait for the block.
func TestPostReservationOfSkippedBlock(t *testing.T) {
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, err := Post(context.Background(), cancelledBlockFiles(t, true), withCatalogue(t, postOptions(t, st, cloud), skipFlow))
	if err != nil {
		t.Fatal(err)
	}
	if res.Reservations.Created != 1 || len(cloud.resBodies) != 1 {
		t.Fatalf("reservations %+v; %v", res.Reservations, errorsOf(res.Problems))
	}
	if strings.Contains(cloud.resBodies[0], "reservationBlock") {
		t.Errorf("block link sent: %.300s", cloud.resBodies[0])
	}
	found := false
	for _, p := range res.Problems {
		found = found || strings.Contains(p.Problem, "block TST130626X is not migrated")
	}
	if !found {
		t.Errorf("no warning: %v", res.Problems)
	}
}

// TestPlanBlockSkipped: the dry run plans nothing for a cancelled block and counts it ignored.
func TestPlanBlockSkipped(t *testing.T) {
	o := withCatalogue(t, postOptions(t, nil, nil), skipFlow)
	plan, err := BuildPlan(context.Background(), cancelledBlockFiles(t, false), Options{CreateEmbedded: true, Profile: o.Profile, Reservation: o.Reservation, Block: o.Block, Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Blocks == nil || plan.Blocks.Ignored != 1 || plan.Blocks.Planned != 0 || len(plan.Requests) != 0 {
		t.Errorf("blocks %+v, requests %d", plan.Blocks, len(plan.Requests))
	}
}
