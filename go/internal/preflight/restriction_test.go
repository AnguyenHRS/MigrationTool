package preflight

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/orchestrator"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// ravrClosed holds the synthetic closings of phase 14a; one is on block GRP1.
const ravrClosed = "../transform/testdata/ravr_closed"

func restrictionTestOptions(t *testing.T) Options {
	t.Helper()
	o := testOptions(t)
	o.Restriction = transform.RestrictionOptions{Resolver: o.Block.Resolver, HotelID: "EH", BusinessDate: "2027-01-01"}
	return o
}

func ravrGlob(t *testing.T, dir string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.xml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no RAVR files in %s (%v)", dir, err)
	}
	return files
}

// TestOfflineRestrictions: validate reports the S_OPEN events of the samples as warnings, no
// error, and the block restriction of the closings that waits for its block.
func TestOfflineRestrictions(t *testing.T) {
	opt := restrictionTestOptions(t)
	is := Offline(ravrGlob(t, filepath.Join(testdataDir, "samples", "restriction")), opt)
	sOpen := 0
	for _, i := range is {
		switch {
		case i.Severity == transform.SeverityError:
			t.Errorf("error %+v", i)
		case i.Entity == store.EntityRestriction && i.Code == "S_OPEN" && i.Field == "currentRestrictionCode" && i.SrcID != "":
			sOpen++
		}
	}
	if sOpen != 34 {
		t.Errorf("%d S_OPEN warnings, want 34", sOpen)
	}

	waits := 0
	for _, i := range Offline(ravrGlob(t, ravrClosed), opt) {
		if i.Severity == transform.SeverityError {
			t.Errorf("error %+v", i)
		}
		if i.Problem == orchestrator.RestrictionBlockWaits && i.Code == "GRP1" {
			waits++
		}
	}
	if waits != 1 {
		t.Errorf("%d block warnings, want 1", waits)
	}
}

// TestOnlineSharedBlockCode: a block code used by a reservation and by a restriction is asked
// once; both get their finding when the cloud lacks it.
func TestOnlineSharedBlockCode(t *testing.T) {
	files := append(ravrGlob(t, ravrClosed), booking(t, t.TempDir(), "1", "GRP1"))
	plenty := map[string]int{"2026-06-30": 50, "2026-07-01": 50}
	cloud := &fakeCloud{businessDate: "2026-06-01", blocks: map[string]bool{},
		avail: ohip.Availability{House: plenty, RoomTypes: map[string]map[string]int{"SUAT": plenty}}}
	opt := restrictionTestOptions(t)
	opt.Workers = 4
	is, err := Online(context.Background(), files, opt, nil, cloud)
	if err != nil {
		t.Fatal(err)
	}
	if got := cloud.sortedBlockCalls(); strings.Join(got, ",") != "GRP1" {
		t.Errorf("GRP1 is asked once, block calls %v", got)
	}
	entities := map[string]int{}
	for _, i := range is {
		if i.Code == "GRP1" {
			entities[i.Entity]++
		}
	}
	if entities[store.EntityReservation] != 1 || entities[store.EntityRestriction] != 1 {
		t.Errorf("want one reservation and one restriction finding for GRP1: %+v", is)
	}
}

// TestOnlineRestrictionBlocks: a block restriction whose block is not in the cloud is a
// warning; once the cloud has the block, nothing is reported.
func TestOnlineRestrictionBlocks(t *testing.T) {
	files := ravrGlob(t, ravrClosed)
	for _, tc := range []struct {
		name  string
		there bool
		want  int
	}{{"missing", false, 1}, {"in the cloud", true, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			cloud := &fakeCloud{businessDate: "2027-01-01", blocks: map[string]bool{"GRP1": tc.there}}
			is, err := Online(context.Background(), files, restrictionTestOptions(t), nil, cloud)
			if err != nil {
				t.Fatal(err)
			}
			n := 0
			for _, i := range is {
				if i.Entity == store.EntityRestriction && i.Code == "GRP1" && strings.Contains(i.Problem, "the restriction waits") &&
					strings.HasSuffix(i.File, "eh.ravr.903.xml") && i.SrcID == "block:GRP1|Closed|2027-03-10..2027-03-11" {
					n++
				} else {
					t.Errorf("unexpected %+v", i)
				}
			}
			if n != tc.want || strings.Join(cloud.sortedBlockCalls(), ",") != "GRP1" {
				t.Errorf("%d warnings (want %d), block calls %v", n, tc.want, cloud.blockCalls)
			}
		})
	}
}
