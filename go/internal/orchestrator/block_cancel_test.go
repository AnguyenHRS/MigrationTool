package orchestrator

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// cancelLists: HRSSG's block status flow (catalogue 2026-12-09) and a block cancellation reason.
var cancelLists = map[string]string{
	catalogue.ListBlockStatuses: `{"items": [
	{"code": "ACT", "description": "", "group": "Actual"},
	{"code": "CXL", "description": "", "group": "Cancel"},
	{"code": "DEF", "description": "", "group": "DeductInv", "next": ["ACT", "CXL", "LOS", "RGT"]},
	{"code": "INQ", "description": "", "group": "Inquiry", "next": ["DEF", "CXL", "LOS", "RGT"]},
	{"code": "LOS", "description": "", "group": "Lost"},
	{"code": "RGT", "description": "", "group": "Refused"}
], "list": "blockStatuses", "source": "cloud"}`,
	catalogue.ListBlockCancellationReasons: `{"items": [{"code": "CLI", "description": "Client unresponsive"}], "list": "blockCancellationReasons", "source": "cloud"}`,
}

// cancelledExport is the test block as V5 sends it cancelled (user's sample EH 2301): status type
// CANCEL, the V5 status, the reason and the cancel date, a newer OXI label; the grid is kept.
func cancelledExport(status, reason string, label string) func(string) string {
	return func(s string) string {
		s = strings.Replace(s, `<?xml version="1.0" encoding="UTF-8"?>`, `<?xml version="1.0" encoding="UTF-8"?><?Label AJM|ALLOTMENT|`+label+`|SUCCESS?>`, 1)
		s = strings.Replace(s, `<InventoryBlockNotification xmlns="allotment.fidelio.6.0"`, `<InventoryBlockNotification xmlns="allotment.fidelio.6.0" inventoryBlockNotificationType="FULLOVERLAYMODIFICATION" inventoryBlockStatusType="CANCEL"`, 1)
		s = strings.Replace(s, "<mfBookingStatus>DEF</mfBookingStatus>", "<mfBookingStatus>"+status+"</mfBookingStatus>", 1)
		extra := "<cancelDescription>Client Unresponsive</cancelDescription><cancelDate>2026-06-01T00:00:00.000</cancelDate>"
		if reason != "" {
			extra = "<cancelCode>" + reason + "</cancelCode>" + extra
		}
		return strings.Replace(s, "<owner>ALL</owner>", "<owner>ALL</owner>"+extra, 1)
	}
}

// blockCancelRun posts the test block (DEF in the fake cloud), then gives the options with
// updates on and the HRSSG status flow.
func blockCancelRun(t *testing.T) (context.Context, *store.Store, *fakeCloud, PostOptions, string) {
	t.Helper()
	ctx, st, cloud, opt, id := blockUpdateRun(t)
	if cloud.blockStatus[id] != "DEF" {
		t.Fatalf("cloud status %q", cloud.blockStatus[id])
	}
	return ctx, st, cloud, withCatalogue(t, opt, cancelLists), id
}

func cancelBodies(cloud *fakeCloud, from int) []transform.BlockCancelRequest {
	var out []transform.BlockCancelRequest
	for _, b := range cloud.statusBodies[from:] {
		var r transform.BlockCancelRequest
		_ = json.Unmarshal([]byte(b), &r)
		out = append(out, r)
	}
	return out
}

// TestPostBlockCancelSent: acceptance of phase 59g. One putBlockStatus from the cloud status to
// CXL with the V5 reason, cancelAllPMReservations false and the block's reservation type; nothing
// else of the export is sent; read back CXL; the job keeps the label; a re-post sends nothing.
func TestPostBlockCancelSent(t *testing.T) {
	ctx, st, cloud, opt, id := blockCancelRun(t)
	statuses := len(cloud.statusBodies)
	v2 := blockEdit(t, cancelledExport("CXL", "CLI", "20"))
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.Updated != 1 || res.Blocks.Failed+res.Blocks.Invalid+res.Blocks.Unfinished != 0 {
		t.Fatalf("counts %+v %v", res.Blocks, errorsOf(res.Problems))
	}
	sent := cancelBodies(cloud, statuses)
	if len(sent) != 1 {
		t.Fatalf("%d status calls: %v", len(sent), cloud.statusBodies[statuses:])
	}
	c := sent[0].ChangeBlockStatus
	if c.CurrentBlockStatus != "DEF" || c.NewBlockStatus != "CXL" || c.BlockID.ID != id || c.CancelAllPMReservations || c.OverbookAll ||
		c.CancellationDetails == nil || c.CancellationDetails.CancellationCode == nil || c.CancellationDetails.CancellationCode.Code != "CLI" ||
		c.CancellationDetails.CancellationInfo != "Client Unresponsive" || c.ReservationType == "" {
		t.Errorf("body %s", cloud.statusBodies[statuses])
	}
	if !strings.Contains(cloud.statusBodies[statuses], `"cancelAllPMReservations":false`) || !strings.Contains(cloud.statusBodies[statuses], `"verificationOnly":false`) {
		t.Errorf("sample keys missing: %s", cloud.statusBodies[statuses])
	}
	if len(cloud.blkUpd.puts)+len(cloud.blkUpd.shifts) != 0 || cloud.blockStatus[id] != "CXL" {
		t.Errorf("puts %d shifts %d, cloud status %s", len(cloud.blkUpd.puts), len(cloud.blkUpd.shifts), cloud.blockStatus[id])
	}
	if j, ok, _ := st.Get(ctx, store.EntityBlock, "TST130626X", store.StepBlockCancel); !ok || j.Status != store.Done || j.Label != 20 || j.DstID != id {
		t.Errorf("cancel job %+v", j)
	}
	if res.Files[v2] != FileSuccess {
		t.Errorf("file %q", res.Files[v2])
	}
	res, _ = Post(ctx, []string{v2}, opt)
	if res.Blocks.Skipped != 1 || len(cloud.statusBodies) != statuses+1 {
		t.Errorf("re-post %+v, %d status calls", res.Blocks, len(cloud.statusBodies)-statuses)
	}
}

// TestPostBlockCancelAlready: a block cancelled (or lost) in OPERA Cloud already gets no call; the
// job is done; another cancel status there is left with a warning.
func TestPostBlockCancelAlready(t *testing.T) {
	for _, have := range []string{"CXL", "LOS"} {
		t.Run(have, func(t *testing.T) {
			ctx, st, cloud, opt, id := blockCancelRun(t)
			cloud.blockStatus[id] = have
			statuses := len(cloud.statusBodies)
			res, err := Post(ctx, []string{blockEdit(t, cancelledExport("CXL", "CLI", "20"))}, opt)
			if err != nil {
				t.Fatal(err)
			}
			if res.Blocks.Skipped != 1 || len(cloud.statusBodies) != statuses {
				t.Fatalf("counts %+v, %d status calls; %v", res.Blocks, len(cloud.statusBodies)-statuses, res.Problems)
			}
			if j, ok, _ := st.Get(ctx, store.EntityBlock, "TST130626X", store.StepBlockCancel); !ok || j.Status != store.Done {
				t.Errorf("cancel job %+v", j)
			}
			warned := false
			for _, p := range res.Problems {
				warned = warned || strings.Contains(p.Problem, "is LOS in OPERA Cloud already")
			}
			if warned != (have == "LOS") {
				t.Errorf("warning %v for %s: %v", warned, have, res.Problems)
			}
		})
	}
}

// TestPostBlockCancelRefused: OPERA refuses the cancel (reservations still in the block): the job
// fails with OPERA's reason, an open step, the file Pending; the next post sends it again.
func TestPostBlockCancelRefused(t *testing.T) {
	ctx, st, cloud, opt, id := blockCancelRun(t)
	statuses := len(cloud.statusBodies)
	cloud.statusErr = func(n int) (error, bool) {
		if n == statuses+1 {
			return &ohip.HTTPError{Op: "putBlockStatus", Status: 400, Detail: "Block has active reservations"}, false
		}
		return nil, false
	}
	v2 := blockEdit(t, cancelledExport("CXL", "CLI", "20"))
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Blocks.UpdateFailed != 1 || cloud.blockStatus[id] != "DEF" || res.Files[v2] != FilePending {
		t.Fatalf("counts %+v, cloud %s, file %q", res.Blocks, cloud.blockStatus[id], res.Files[v2])
	}
	j, _, _ := st.Get(ctx, store.EntityBlock, "TST130626X", store.StepBlockCancel)
	if j.Status != store.Failed || !strings.Contains(j.LastError, "active reservations") {
		t.Errorf("job %+v", j)
	}
	found := false
	for _, p := range res.Problems {
		found = found || (p.Severity == transform.SeverityError && strings.Contains(p.Problem, "not set to CXL") && strings.Contains(p.Problem, "active reservations"))
	}
	if !found {
		t.Errorf("no error: %v", res.Problems)
	}
	res, _ = Post(ctx, []string{v2}, opt)
	if res.Blocks.Updated != 1 || cloud.blockStatus[id] != "CXL" {
		t.Errorf("retry %+v, cloud %s; %v", res.Blocks, cloud.blockStatus[id], errorsOf(res.Problems))
	}
}

// TestPostBlockCancelAnswerLost: the call went through but the answer was lost: Unfinished, never
// repeated in the run; the next post reads CXL and closes the job without a call.
func TestPostBlockCancelAnswerLost(t *testing.T) {
	ctx, st, cloud, opt, id := blockCancelRun(t)
	statuses := len(cloud.statusBodies)
	cloud.statusErr = func(n int) (error, bool) {
		if n == statuses+1 {
			return &ohip.HTTPError{Op: "putBlockStatus", Status: 504, Detail: "gateway timeout"}, true
		}
		return nil, false
	}
	v2 := blockEdit(t, cancelledExport("CXL", "CLI", "20"))
	res, _ := Post(ctx, []string{v2}, opt)
	if res.Blocks.Unfinished != 1 || len(cloud.statusBodies) != statuses+1 {
		t.Fatalf("counts %+v, %d calls", res.Blocks, len(cloud.statusBodies)-statuses)
	}
	res, _ = Post(ctx, []string{v2}, opt)
	if res.Blocks.Skipped != 1 || len(cloud.statusBodies) != statuses+1 || cloud.blockStatus[id] != "CXL" {
		t.Errorf("next post %+v, %d calls", res.Blocks, len(cloud.statusBodies)-statuses)
	}
	if j, _, _ := st.Get(ctx, store.EntityBlock, "TST130626X", store.StepBlockCancel); j.Status != store.Done {
		t.Errorf("job %+v", j)
	}
}

// TestPostBlockCancelLostAndRefused: V5 LOS and RGT go to the Lost and Refused statuses; a V5
// cancel without a reason sends no cancellation code.
func TestPostBlockCancelLostAndRefused(t *testing.T) {
	for _, tt := range []struct{ v5, reason string }{{"LOS", "CLI"}, {"RGT", ""}} {
		t.Run(tt.v5, func(t *testing.T) {
			ctx, _, cloud, opt, id := blockCancelRun(t)
			statuses := len(cloud.statusBodies)
			res, err := Post(ctx, []string{blockEdit(t, cancelledExport(tt.v5, tt.reason, "20"))}, opt)
			if err != nil || res.Blocks.Updated != 1 || cloud.blockStatus[id] != tt.v5 {
				t.Fatalf("%v %+v cloud %s; %v", err, res.Blocks, cloud.blockStatus[id], errorsOf(res.Problems))
			}
			c := cancelBodies(cloud, statuses)[0].ChangeBlockStatus
			if (c.CancellationDetails.CancellationCode != nil) != (tt.reason != "") {
				t.Errorf("reason sent: %s", cloud.statusBodies[statuses])
			}
		})
	}
}

// TestPostBlockCancelNotSent: no call when the reason resolves to no cloud reason (an error), the
// status flow has no direct way (ACT: failed, open step), or updates are off (the file goes to
// UPDATE, as every changed export).
func TestPostBlockCancelNotSent(t *testing.T) {
	t.Run("unmapped reason", func(t *testing.T) {
		ctx, st, cloud, opt, _ := blockCancelRun(t)
		statuses := len(cloud.statusBodies)
		res, _ := Post(ctx, []string{blockEdit(t, cancelledExport("CXL", "07", "20"))}, opt)
		if res.Blocks.Invalid != 1 || len(cloud.statusBodies) != statuses {
			t.Errorf("counts %+v, %d calls", res.Blocks, len(cloud.statusBodies)-statuses)
		}
		if _, ok, _ := st.Get(ctx, store.EntityBlock, "TST130626X", store.StepBlockCancel); ok {
			t.Error("cancel job stored")
		}
	})
	t.Run("no way from ACT", func(t *testing.T) {
		ctx, st, cloud, opt, id := blockCancelRun(t)
		cloud.blockStatus[id] = "ACT"
		statuses := len(cloud.statusBodies)
		res, _ := Post(ctx, []string{blockEdit(t, cancelledExport("CXL", "CLI", "20"))}, opt)
		if res.Blocks.UpdateFailed != 1 || len(cloud.statusBodies) != statuses {
			t.Errorf("counts %+v, %d calls", res.Blocks, len(cloud.statusBodies)-statuses)
		}
		if j, _, _ := st.Get(ctx, store.EntityBlock, "TST130626X", store.StepBlockCancel); j.Status != store.Failed || !strings.Contains(j.LastError, "no way from ACT to CXL") {
			t.Errorf("job %+v", j)
		}
	})
	t.Run("updates off", func(t *testing.T) {
		ctx, _, cloud, opt, _ := blockCancelRun(t)
		opt.UpdateChanged = false
		statuses := len(cloud.statusBodies)
		v2 := blockEdit(t, cancelledExport("CXL", "CLI", "20"))
		res, _ := Post(ctx, []string{v2}, opt)
		if len(cloud.statusBodies) != statuses || res.Files[v2] != FileUpdate {
			t.Errorf("%d calls, file %q", len(cloud.statusBodies)-statuses, res.Files[v2])
		}
	})
}

// TestPostBlockCancelThenOlderActive: after the cancel (label 20), an active export with a lower
// label is older than the version in OPERA Cloud (phase 59b): Ignore, nothing sent.
func TestPostBlockCancelThenOlderActive(t *testing.T) {
	ctx, _, cloud, opt, id := blockCancelRun(t)
	if res, _ := Post(ctx, []string{blockEdit(t, cancelledExport("CXL", "CLI", "20"))}, opt); res.Blocks.Updated != 1 {
		t.Fatalf("cancel %+v", res.Blocks)
	}
	statuses, puts := len(cloud.statusBodies), len(cloud.blkUpd.puts)
	old := blockEdit(t, func(s string) string {
		return strings.Replace(renamed(s), `<?xml version="1.0" encoding="UTF-8"?>`, `<?xml version="1.0" encoding="UTF-8"?><?Label AJM|ALLOTMENT|15|SUCCESS?>`, 1)
	})
	res, _ := Post(ctx, []string{old}, opt)
	if res.Files[old] != FileIgnore || len(cloud.statusBodies) != statuses || len(cloud.blkUpd.puts) != puts || cloud.blockStatus[id] != "CXL" {
		t.Errorf("file %q, %d status calls, %d puts, cloud %s", res.Files[old], len(cloud.statusBodies)-statuses, len(cloud.blkUpd.puts)-puts, cloud.blockStatus[id])
	}
}

// TestPlanBlockCancel: the dry run plans the same putBlockStatus (the cloud status as a
// placeholder, read at post time) and counts an update; after the post it plans nothing.
func TestPlanBlockCancel(t *testing.T) {
	ctx, _, _, opt, id := blockCancelRun(t)
	v2 := blockEdit(t, cancelledExport("CXL", "CLI", "20"))
	plan := func() *Plan {
		t.Helper()
		p, err := BuildPlan(ctx, []string{v2}, Options{CreateEmbedded: true, Profile: opt.Profile, Reservation: opt.Reservation, Block: opt.Block,
			Workers: 2, Store: opt.Store, UpdateChanged: true})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := plan()
	if p.Blocks.Updates != 1 || len(p.Requests) != 1 {
		t.Fatalf("blocks %+v, %d requests", p.Blocks, len(p.Requests))
	}
	r := p.Requests[0]
	raw, _ := json.Marshal(r.Body)
	if r.Operation != "putBlockStatus" || !strings.HasSuffix(r.Path, "/blocks/"+id+"/status") ||
		!strings.Contains(string(raw), `"currentBlockStatus":"{{blockStatus:TST130626X}}"`) || !strings.Contains(string(raw), `"newBlockStatus":"CXL"`) {
		t.Errorf("request %s %s %s", r.Operation, r.Path, raw)
	}
	if res, _ := Post(ctx, []string{v2}, opt); res.Blocks.Updated != 1 {
		t.Fatalf("post %+v", res.Blocks)
	}
	if p = plan(); len(p.Requests) != 0 {
		t.Errorf("after the post: %d requests", len(p.Requests))
	}
}
