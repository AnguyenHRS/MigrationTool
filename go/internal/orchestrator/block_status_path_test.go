package orchestrator

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/transform"
)

// pathFlow is a hotel whose flow has no INQ -> DEF: INQ -> TEN -> DEF (phase 28a).
var pathFlow = map[string]string{catalogue.ListBlockStatuses: `{"items": [
	{"code": "ACT", "description": "", "next": []},
	{"code": "DEF", "description": "", "next": ["ACT"]},
	{"code": "INQ", "description": "", "next": ["TEN"]},
	{"code": "TEN", "description": "", "next": ["DEF"]}
], "list": "blockStatuses", "source": "cloud"}`}

func TestStatusKeyRoundTrip(t *testing.T) {
	for _, c := range []transform.BlockStatusChange{
		{From: "INQ", To: "DEF", ReservationType: "DBLK"},
		{From: "INQ", To: "ACT", ReservationType: "GG", Via: []transform.BlockStatusHop{{To: "TENT", ReservationType: "GT"}, {To: "DEF", ReservationType: "GG"}}},
	} {
		got, ok := parseStatusKey(statusKey(c))
		if !ok || !reflect.DeepEqual(got, c) {
			t.Errorf("%q -> %+v, %v; want %+v", statusKey(c), got, ok, c)
		}
	}
	// A job written before the phase has two parts only.
	if got, ok := parseStatusKey("INQ>DEF|DBLK"); !ok || got.To != "DEF" || len(got.Via) != 0 {
		t.Errorf("old key: %+v, %v", got, ok)
	}
	if _, ok := parseStatusKey("garbage"); ok {
		t.Error("a key without a target was read")
	}
}

// TestPostBlockStatusPath: the block goes INQ -> TEN -> DEF in two putBlockStatus calls, each
// from the status the block has and with the reservation type of the status it enters.
func TestPostBlockStatusPath(t *testing.T) {
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	opt := withCatalogue(t, postOptions(t, st, cloud), pathFlow)
	res, _ := Post(context.Background(), blockFiles(t, false), opt)
	if *res.Blocks != (BlockCounts{Created: 1}) || len(cloud.statusBodies) != 2 {
		t.Fatalf("%+v, %d status calls; %v", res.Blocks, len(cloud.statusBodies), res.Problems)
	}
	want := []string{
		`"currentBlockStatus":"INQ"`, `"newBlockStatus":"TEN"`, `"reservationType":"TBLK"`,
		`"currentBlockStatus":"TEN"`, `"newBlockStatus":"DEF"`, `"reservationType":"DBLK"`,
	}
	for i, w := range want {
		if !strings.Contains(cloud.statusBodies[i/3], w) {
			t.Errorf("call %d lacks %s: %s", i/3+1, w, cloud.statusBodies[i/3])
		}
	}
	for _, id := range cloud.blockStatus {
		if id != "DEF" {
			t.Errorf("block status %s", id)
		}
	}
}

// TestPostBlockStatusPathResumes: the second hop is refused; the next run sends that hop only,
// from TEN, and never the first one again.
func TestPostBlockStatusPathResumes(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.statusErr = func(n int) (error, bool) {
		if n == 2 {
			return &ohip.HTTPError{Op: "putBlockStatus", Status: 400, Detail: "not now"}, false
		}
		return nil, false
	}
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := blockFiles(t, false)
	opt := withCatalogue(t, postOptions(t, st, cloud), pathFlow)
	res, _ := Post(ctx, files, opt)
	if *res.Blocks != (BlockCounts{Failed: 1}) || len(cloud.statusBodies) != 2 {
		t.Fatalf("first run: %+v, %d status calls; %v", res.Blocks, len(cloud.statusBodies), res.Problems)
	}
	cloud.statusErr = nil
	res, _ = Post(ctx, files, withCatalogue(t, postOptions(t, st, cloud), pathFlow))
	if len(cloud.statusBodies) != 3 || !strings.Contains(cloud.statusBodies[2], `"currentBlockStatus":"TEN"`) || !strings.Contains(cloud.statusBodies[2], `"newBlockStatus":"DEF"`) {
		t.Errorf("second run: %+v, status calls %v; %v", res.Blocks, cloud.statusBodies, res.Problems)
	}
}

// TestPlanBlockStatusPath: the dry run lists one putBlockStatus per hop.
func TestPlanBlockStatusPath(t *testing.T) {
	o := withCatalogue(t, postOptions(t, nil, nil), pathFlow)
	plan, err := BuildPlan(context.Background(), blockFiles(t, false), Options{CreateEmbedded: true, Profile: o.Profile, Reservation: o.Reservation, Block: o.Block, Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	var ops []string
	for _, r := range plan.Requests {
		if r.Entity == "block" {
			ops = append(ops, r.Operation)
		}
	}
	if got := strings.Join(ops, ","); got != "postBlock,putBlockAllocation,putBlockStatus,putBlockStatus" {
		t.Errorf("block requests %s; %v", got, plan.Problems)
	}
}
