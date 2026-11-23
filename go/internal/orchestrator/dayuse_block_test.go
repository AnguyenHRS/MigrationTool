package orchestrator

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Phase 27c: the simulated HRSSG files of transform's day-use tests (a zero-day block and its
// PM day use, built on the PSMCQ structure) and their test catalogue.
const dayUseTestdata = "../transform/testdata"

// dayUsePostOptions are postOptions for HRSSG: the shared catalogue with the day-use codes
// merged in (as transform's goldenResolver), PM a pseudo room, NORATE the default rate.
func dayUsePostOptions(t *testing.T, st *store.Store, cloud Cloud) PostOptions {
	t.Helper()
	set, err := mapping.Load("../../../mapping")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	files, _ := filepath.Glob(filepath.Join(testdata, "catalogue", "*.json"))
	if len(files) == 0 {
		t.Fatal("no shared catalogue")
	}
	type list struct {
		Items  []catalogue.Item `json:"items"`
		List   string           `json:"list"`
		Source string           `json:"source"`
	}
	read := func(path string, l *list) {
		if err := json.Unmarshal(mustRead(t, path), l); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range files {
		var l list
		read(path, &l)
		if extra := filepath.Join(dayUseTestdata, "dayuse-catalogue", filepath.Base(path)); fileExists(extra) {
			var x list
			read(extra, &x)
			l.Items = append(l.Items, x.Items...)
		}
		data, err := json.Marshal(l)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(path)), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cat, err := catalogue.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	res := transform.Resolver{Mapping: set, Catalogue: cat}
	o := postOptions(t, st, cloud)
	o.Profile.Resolver, o.Profile.HotelID = res, "HRSSG"
	o.Reservation.Resolver, o.Reservation.HotelID = res, "HRSSG"
	o.Reservation.PseudoRoomTypes = []string{"PM"}
	o.Reservation.DefaultRatePlanCode = "NORATE"
	o.Block.Resolver, o.Block.HotelID = res, "HRSSG"
	return o
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// TestDayUseBlockLinkLater: the PM day use comes first, without its zero-day block: it is
// posted without the block and its link waits. The block comes in a later export: it is
// created with startDate = endDate and no grid call, then the day use is linked with its full
// room stay and read back. A re-run sends nothing.
func TestDayUseBlockLinkLater(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	block := filepath.Join(dayUseTestdata, "dayuse", "block-zeroday.xml")
	dayUse := filepath.Join(dayUseTestdata, "dayuse", "dayuse-pm-block.xml")

	res, _ := Post(ctx, []string{dayUse}, dayUsePostOptions(t, st, cloud))
	if res.Reservations.Created != 1 || res.BlockLinks == nil || *res.BlockLinks != (BlockLinkCounts{Waiting: 1}) ||
		strings.Contains(cloud.resBodies[0], "reservationBlock") || !hasProblem(res.Problems, "linked once the block is posted") {
		t.Fatalf("day use alone: %+v links %+v; %v", res.Reservations, res.BlockLinks, errorsOf(res.Problems))
	}
	if j, _, _ := st.Get(ctx, store.EntityReservation, "8480011", store.StepBlockLink); j.Status != store.Waiting || j.WaitingOn != "block:DMU101226X" {
		t.Fatalf("link job %+v", j)
	}

	res, _ = Post(ctx, []string{block}, dayUsePostOptions(t, st, cloud))
	blockCloud, _, _ := st.DstID(ctx, store.EntityBlock, "DMU101226X")
	if res.Blocks == nil || *res.Blocks != (BlockCounts{Created: 1}) || res.BlockLinks == nil || *res.BlockLinks != (BlockLinkCounts{Created: 1}) {
		t.Fatalf("block later: %+v links %+v; %v", res.Blocks, res.BlockLinks, errorsOf(res.Problems))
	}
	if b := cloud.blockBodies[0]; !strings.Contains(b, `"startDate":"2026-12-10"`) || !strings.Contains(b, `"endDate":"2026-12-10"`) || strings.Contains(b, "ratePlanCode") {
		t.Errorf("block body %.800s", b)
	}
	if len(cloud.gridBodies) != 0 {
		t.Errorf("grid sent for a zero-day block: %v", cloud.gridBodies)
	}
	if !hasProblem(res.Problems, "block has no rate code: left out") {
		t.Errorf("no rate-code warning: %v", res.Problems)
	}
	if len(cloud.linkBodies) != 1 || !strings.Contains(cloud.linkBodies[0], `"reservationBlock":{"blockIdList":[{"id":"`+blockCloud+`","type":"Block"}]}`) ||
		!strings.Contains(cloud.linkBodies[0], `"hotelId":"HRSSG"`) {
		t.Errorf("link bodies %v", cloud.linkBodies)
	}

	again, _ := Post(ctx, []string{block, dayUse}, dayUsePostOptions(t, st, cloud))
	if again.BlockLinks != nil || len(cloud.linkBodies) != 1 || cloud.blockCreates != 1 || len(cloud.resBodies) != 1 {
		t.Errorf("re-run: links %+v, %d puts, %d block creates, %d reservation posts", again.BlockLinks, len(cloud.linkBodies), cloud.blockCreates, len(cloud.resBodies))
	}
}
