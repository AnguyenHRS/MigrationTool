package orchestrator

import (
	"os"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/transform"
)

// TestCheckBlockShifts: online validate's check of phase 19f, one case per finding. A block
// that moves needs the newest export of each reservation it holds in the same run (error when
// missing or wrong); a reservation only OPERA Cloud can change is a warning; a block that does
// not move is not checked.
func TestCheckBlockShifts(t *testing.T) {
	type tc struct {
		name  string
		setup func(t *testing.T, cloud *fakeCloud, files []string, resID string) []string // files validated
		want  string
		sev   string
	}
	for _, c := range []tc{
		{"all exports in the run", func(_ *testing.T, _ *fakeCloud, files []string, _ string) []string { return files },
			"are taken out of the block, updated from their exports in this run and linked back", transform.SeverityWarning},
		{"reservation export missing", func(_ *testing.T, _ *fakeCloud, files []string, _ string) []string { return files[:1] },
			"(V5 30081651) has no export in this run: add the reservation's newest export to this run", transform.SeverityError},
		{"export outside the new dates", func(t *testing.T, _ *fakeCloud, files []string, _ string) []string {
			b, _ := os.ReadFile(files[1])
			os.WriteFile(files[1], []byte(strings.ReplaceAll(string(b), "<numberOfTimeUnits>2</numberOfTimeUnits>", "<numberOfTimeUnits>3</numberOfTimeUnits>")), 0o644)
			return files
		}, "stays 2026-06-15 to 2026-06-18 in its export b.reservation.30081651.xml, outside the shifted block (2026-06-15 to 2026-06-17)", transform.SeverityError},
		{"export not in the block", func(t *testing.T, _ *fakeCloud, files []string, _ string) []string {
			changeFile(t, files[1], "<inventoryBlockCode>TST130626X</inventoryBlockCode>", "")
			return files
		}, "is not in block TST130626X in its export b.reservation.30081651.xml", transform.SeverityError},
		{"made by the hotel", func(_ *testing.T, cloud *fakeCloud, files []string, _ string) []string {
			cloud.blkUpd.extraRes = []ohip.BlockReservation{{ID: "777", Status: "Reserved"}}
			return files
		}, "but 777 was not posted by this tool: OPERA Cloud will not shift the block while it holds it", transform.SeverityWarning},
		{"in house", func(_ *testing.T, cloud *fakeCloud, files []string, resID string) []string {
			s := cloud.stays[resID]
			s.Status = "InHouse"
			cloud.stays[resID] = s
			return files
		}, "(V5 30081651) is InHouse: OPERA Cloud will not shift the block", transform.SeverityWarning},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, st, cloud, opt, files, blockID, resID := shiftRun(t)
			got, err := CheckBlockShifts(ctx, cloud, st, c.setup(t, cloud, files, resID), opt.Reservation, opt.Block)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || !strings.Contains(got[0].Problem, c.want) || got[0].Severity != c.sev ||
				got[0].SrcID != "TST130626X" || !strings.HasSuffix(got[0].File, "a.allotment.TST130626X.xml") ||
				!strings.HasPrefix(got[0].Problem, "block "+blockID+" moves from 2026-06-13 to 2026-06-15") {
				t.Errorf("got %+v", got)
			}
			if len(cloud.linkBodies) != 0 || len(cloud.blkUpd.shifts) != 0 || len(cloud.blkUpd.puts) != 0 {
				t.Errorf("validate sent: %d putReservation, %d shifts, %d putBlock", len(cloud.linkBodies), len(cloud.blkUpd.shifts), len(cloud.blkUpd.puts))
			}
		})
	}
}

// TestCheckBlockShiftsNotMoved: a block whose start did not move, or no store, is not checked
// (no reservation search).
func TestCheckBlockShiftsNotMoved(t *testing.T) {
	ctx, st, cloud, opt, _, _, _ := shiftRun(t)
	same := blockFiles(t, true) // the exports as first posted
	got, err := CheckBlockShifts(ctx, cloud, st, same, opt.Reservation, opt.Block)
	if err != nil || len(got) != 0 || cloud.blkUpd.searches != 0 {
		t.Errorf("not moved: %v %+v, %d searches", err, got, cloud.blkUpd.searches)
	}
	if got, err := CheckBlockShifts(ctx, cloud, nil, same, opt.Reservation, opt.Block); err != nil || got != nil {
		t.Errorf("no store: %v %+v", err, got)
	}
}

// TestCheckBlockShiftsAgreesWithPost: what validate reports as missing is what keeps the post
// from shifting the block (one check for both).
func TestCheckBlockShiftsAgreesWithPost(t *testing.T) {
	ctx, st, cloud, opt, files, blockID, resID := shiftRun(t)
	got, err := CheckBlockShifts(ctx, cloud, st, files[:1], opt.Reservation, opt.Block)
	if err != nil || len(got) != 1 {
		t.Fatalf("validate: %v %+v", err, got)
	}
	finding := resID + " (V5 30081651) has no export in this run"
	res, err := Post(ctx, files[:1], opt)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got[0].Problem, finding) || !hasProblem(res.Problems, "its reservations are not moved with it: "+finding) || cloud.blkUpd.start[blockID] != "2026-06-13" {
		t.Errorf("validate %q; post %v", got[0].Problem, res.Problems)
	}
}

// TestCheckBlockLength: online validate says what the post does with a changed V5 length
// (phase 59j): sent, sent after the lost nights are set to 0 rooms, or not sent because a
// reservation is picked up on a night the block loses. Validate sends nothing.
func TestCheckBlockLength(t *testing.T) {
	for _, c := range []struct {
		name   string
		edit   func(string) string
		pickup bool
		want   string
	}{
		{"longer", longer, false, "end 2026-06-15 to 2026-06-16 (V5 length): sent (putBlock timeSpan); the nights it gains get the V5 grid"},
		{"shorter", shorter, false, "end 2026-06-15 to 2026-06-14 (V5 length): sent (putBlock timeSpan) after the nights it loses are set to 0 rooms"},
		{"shorter, picked up", shorter, true, "end 2026-06-15 to 2026-06-14 (V5 length): not sent, reservations are picked up on the nights the block loses (2026-06-14 SUAK: 1)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, st, cloud, opt, id := blockUpdateRun(t)
			if c.pickup {
				cloud.blkUpd.pickup = map[string]map[string]map[string]int{id: {"SUAK": {"2026-06-14": 1}}}
			}
			grids := len(cloud.gridBodies)
			got, err := CheckBlockShifts(ctx, cloud, st, []string{blockEdit(t, c.edit)}, opt.Reservation, opt.Block)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || !strings.HasPrefix(got[0].Problem, "block "+id+": "+c.want) ||
				got[0].Severity != transform.SeverityWarning || got[0].SrcID != "TST130626X" || got[0].Field != "BlockTimeSpan" {
				t.Errorf("got %+v", got)
			}
			if len(cloud.blkUpd.lengths) != 0 || len(cloud.gridBodies) != grids || len(cloud.blkUpd.puts) != 0 {
				t.Errorf("validate sent: %d lengths, %d grids, %d putBlock", len(cloud.blkUpd.lengths), len(cloud.gridBodies)-grids, len(cloud.blkUpd.puts))
			}
		})
	}
}
