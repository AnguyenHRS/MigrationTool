package orchestrator

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
)

// resolvedBlockSetup: the test block was refused by OPERA Cloud, so its reservation was posted
// without it and its block link waits; then the user made the block by hand (cloud ID HB1) and
// `resolve apply` wrote it done (phase 23c).
func resolvedBlockSetup(t *testing.T) (*fakeCloud, *store.Store, []string) {
	t.Helper()
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.blockErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "postBlock", Status: 400, Detail: "Invalid block status"}, false
	}
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := blockFiles(t, true)
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	if *res.Blocks != (BlockCounts{Failed: 1}) || *res.BlockLinks != (BlockLinkCounts{Waiting: 1}) {
		t.Fatalf("setup %+v %+v", res.Blocks, res.BlockLinks)
	}
	cloud.blockErr = nil
	cloud.mu.Lock()
	if cloud.blocks == nil { // the fake makes its maps at its first block create
		cloud.blocks, cloud.blockStatus = map[string]string{}, map[string]string{}
	}
	cloud.blocks["HB1"], cloud.blockStatus["HB1"] = "TST130626X", "DEF"
	cloud.mu.Unlock()
	err := st.ResolveManual(ctx, []store.Manual{{Entity: store.EntityBlock, SrcID: "TST130626X", DstID: "HB1",
		Steps: []store.ManualStep{{Step: store.StepBlockGrid, Insert: true}, {Step: store.StepBlockStatus}}}})
	if err != nil {
		t.Fatal(err)
	}
	return cloud, st, files
}

// TestResolveApplyReleasesWaiting: after the apply a dry run plans no create for the block, and
// the next post links the waiting reservation to the block made by hand, sending nothing for
// the block itself (no create, no grid, no status).
func TestResolveApplyReleasesWaiting(t *testing.T) {
	ctx := context.Background()
	cloud, st, files := resolvedBlockSetup(t)
	o := postOptions(t, st, cloud)
	plan, err := BuildPlan(ctx, files, Options{CreateEmbedded: true, Profile: o.Profile, Reservation: o.Reservation, Block: o.Block, Workers: 2, Store: st})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range plan.Requests {
		if r.Entity == store.EntityBlock {
			t.Errorf("dry run plans %s for the block resolved by hand", r.Operation)
		}
	}
	if plan.Blocks == nil || plan.Blocks.Skipped != 1 {
		t.Errorf("dry run blocks %+v", plan.Blocks)
	}

	creates, grids, statuses := cloud.blockCreates, len(cloud.gridBodies), len(cloud.statusBodies)
	res, err := Post(ctx, files, o)
	if err != nil {
		t.Fatal(err)
	}
	if res.BlockLinks == nil || res.BlockLinks.Created != 1 || res.BlockLinks.Waiting != 0 {
		t.Errorf("block link %+v; %v", res.BlockLinks, res.Problems)
	}
	if cloud.blockCreates != creates || len(cloud.gridBodies) != grids || len(cloud.statusBodies) != statuses {
		t.Errorf("sent for the block made by hand: %d creates, %d grids, %d statuses", cloud.blockCreates-creates, len(cloud.gridBodies)-grids, len(cloud.statusBodies)-statuses)
	}
	if j, _, _ := st.Get(ctx, store.EntityReservation, "30081651", store.StepBlockLink); j.Status != store.Done {
		t.Errorf("block link job %+v", j)
	}
	for _, step := range []string{store.StepCreate, store.StepBlockGrid} {
		if j, _, _ := st.Get(ctx, store.EntityBlock, "TST130626X", step); j.Status != store.Done || j.DstID != "HB1" || j.Mark != store.MarkManual {
			t.Errorf("block %s job %+v", step, j)
		}
	}
}

// TestResolveAdoptsExportVersion: the first post after the apply records the export's version
// without an update, even with updateChangedRecords on; only an export changed after that is
// a change (user, 2026-11-14).
func TestResolveAdoptsExportVersion(t *testing.T) {
	ctx := context.Background()
	cloud, st, files := resolvedBlockSetup(t)
	if got, _ := ChangedFiles(ctx, st, files, postOptions(t, st, cloud).Reservation); len(got) != 0 {
		t.Errorf("a record resolved by hand counts as changed before its first post: %v", got)
	}
	o := postOptions(t, st, cloud)
	o.UpdateChanged = true
	if _, err := Post(ctx, files, o); err != nil {
		t.Fatal(err)
	}
	if len(cloud.blkUpd.puts)+len(cloud.blkUpd.shifts) != 0 {
		t.Errorf("block made by hand updated from V5: %v %v", cloud.blkUpd.puts, cloud.blkUpd.shifts)
	}
	j, _, _ := st.Get(ctx, store.EntityBlock, "TST130626X", store.StepCreate)
	if j.FileHash != (&fileHashes{}).of(files[0]) || j.Mark != store.MarkManual || j.DstID != "HB1" {
		t.Errorf("version not adopted: %+v", j)
	}
	edited := blockEdit(t, func(s string) string {
		return strings.Replace(s, "Test Group</inventoryBlockName>", "Test Group B</inventoryBlockName>", 1)
	})
	if got, _ := ChangedFiles(ctx, st, []string{edited}, o.Reservation); len(got) != 1 {
		t.Errorf("an export changed after the adoption is not a change: %v", got)
	}
}

// TestResolveARAccountOnProfile: the profile's AR step takes the AR account resolved by hand,
// though it carries another number in OPERA Cloud, and creates none; an account resolved by hand
// that belongs to another profile fails the step.
func TestResolveARAccountOnProfile(t *testing.T) {
	ctx := context.Background()
	for _, owner := range []string{"", "P-OTHER"} {
		cloud := newFakeCloud()
		st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
		files := []string{filepath.Join(testdata, "samples", "profile", "11214.xml")} // mfARNumber CC0001
		o := postOptions(t, st, cloud)
		o.ARAccounts = false
		if _, err := Post(ctx, files, o); err != nil {
			t.Fatal(err)
		}
		profile, ok, _ := st.DstID(ctx, store.EntityProfile, "11214")
		if !ok {
			t.Fatal("profile not created")
		}
		if owner == "" {
			owner = profile
		}
		cloud.mu.Lock()
		cloud.accounts = append(cloud.accounts, ohip.ARAccount{ID: "HA1", AccountNo: "HAND1", ProfileID: owner})
		cloud.mu.Unlock()
		if err := st.ResolveManual(ctx, []store.Manual{{Entity: store.EntityARAccount, SrcID: "CC0001", DstID: "HA1", Confirmation: "HAND1"}}); err != nil {
			t.Fatal(err)
		}
		o.ARAccounts = true
		if _, err := Post(ctx, files, o); err != nil {
			t.Fatal(err)
		}
		j, _, _ := st.Get(ctx, store.EntityProfile, "11214", store.StepARAccount)
		if cloud.arPosts != 0 {
			t.Errorf("owner %s: %d AR accounts created", owner, cloud.arPosts)
		}
		if owner == profile && (j.Status != store.Done || j.DstID != "HA1") {
			t.Errorf("own account: job %+v", j)
		}
		if owner == "P-OTHER" && (j.Status != store.Failed || !strings.Contains(j.LastError, "belongs to cloud profile P-OTHER")) {
			t.Errorf("another profile's account: job %+v", j)
		}
	}
}
