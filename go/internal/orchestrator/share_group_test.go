package orchestrator

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Shares of three or more legs (phase 18j), as hotel SB exports them: every leg lists all the
// others in mfshareCode, one leg has a rate code of its own (rated, or COMP at 0) and every
// other leg is on SHAREUSD at 0.

// groupLeg is a leg of a share that names the other legs.
func groupLeg(id, amount, code string, others ...string) reservationSource {
	for i, o := range others {
		others[i] = o + ".1"
	}
	return rateCode(shareLeg(id, strings.Join(others, ","), amount), code)
}

// TestPairSharesGroup: the legs of a share of three or more become one pair per joining leg,
// all with the same main leg; a group whose main leg cannot be told is reported, not guessed.
func TestPairSharesGroup(t *testing.T) {
	tests := []struct {
		name  string
		legs  []reservationSource
		joins []string // joinID of each pair, in order; the main leg is "1"
		want  ShareCounts
		issue string
	}{
		{"rated main", []reservationSource{groupLeg("3", "0", "SHAREUSD", "1", "2"), groupLeg("1", "10", "BAR", "2", "3"),
			groupLeg("2", "0", "SHAREUSD", "1", "3")}, []string{"2", "3"}, ShareCounts{}, ""},
		{"comp main", []reservationSource{groupLeg("1", "0", "COMP", "2", "3"), groupLeg("2", "0", "SHAREUSD", "1", "3"),
			groupLeg("3", "0", "SHAREUSD", "1", "2")}, []string{"2", "3"}, ShareCounts{}, ""},
		{"rated main, own codes at 0", []reservationSource{groupLeg("1", "10", "BAR", "2", "3"), groupLeg("2", "0", "BAR", "1", "3"),
			groupLeg("3", "0", "BAR", "1", "2")}, []string{"2", "3"}, ShareCounts{}, ""},
		{"four legs", []reservationSource{groupLeg("1", "10", "BAR", "2", "3", "4"), groupLeg("2", "0", "SHARE", "1", "3", "4"),
			groupLeg("3", "0", "SHARE", "1", "2", "4"), groupLeg("4", "0", "SHARE", "1", "2", "3")}, []string{"2", "3", "4"}, ShareCounts{}, ""},
		{"joining leg not in the run", []reservationSource{groupLeg("1", "10", "BAR", "2", "3"), groupLeg("2", "0", "SHAREUSD", "1", "3")},
			[]string{"2", "3"}, ShareCounts{}, ""},
		{"two rated", []reservationSource{groupLeg("1", "10", "BAR", "2", "3"), groupLeg("2", "10", "BAR", "1", "3"),
			groupLeg("3", "0", "SHAREUSD", "1", "2")}, nil, ShareCounts{Invalid: 1}, "Split or Full"},
		{"two own codes, none rated", []reservationSource{groupLeg("1", "0", "COMP", "2", "3"), groupLeg("2", "0", "COMP", "1", "3"),
			groupLeg("3", "0", "SHAREUSD", "1", "2")}, nil, ShareCounts{Invalid: 1}, "main leg is unknown"},
		{"all share rates", []reservationSource{groupLeg("1", "0", "SHAREUSD", "2", "3"), groupLeg("2", "0", "SHAREUSD", "1", "3"),
			groupLeg("3", "0", "SHAREUSD", "1", "2")}, nil, ShareCounts{Invalid: 1}, "main leg is unknown"},
		{"legs disagree", []reservationSource{groupLeg("1", "10", "BAR", "2", "3"), groupLeg("2", "0", "SHAREUSD", "1", "3"),
			groupLeg("3", "0", "SHAREUSD", "1", "4")}, nil, ShareCounts{Invalid: 1}, "do not name the same"},
		{"rooms differ", []reservationSource{inRoom(groupLeg("1", "10", "BAR", "2", "3"), "101"), inRoom(groupLeg("2", "0", "SHAREUSD", "1", "3"), "101"),
			inRoom(groupLeg("3", "0", "SHAREUSD", "1", "2"), "102")}, nil, ShareCounts{Invalid: 1}, "different rooms"},
		{"self", []reservationSource{groupLeg("1", "10", "BAR", "1", "2")}, nil, ShareCounts{Invalid: 1}, "itself"},
		{"main leg not in the run", []reservationSource{groupLeg("2", "0", "SHAREUSD", "1", "3"), groupLeg("3", "0", "SHAREUSD", "1", "2")},
			nil, ShareCounts{Waiting: 2}, ""},
		{"two legs not in the run, no main", []reservationSource{groupLeg("3", "0", "SHAREUSD", "1", "2")}, nil, ShareCounts{Invalid: 1}, "not in this export"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			set := pairShares(tc.legs, transform.ReservationOptions{}, nil)
			var joins []string
			for _, pr := range set.pairs {
				if pr.mainID != "1" {
					t.Errorf("main leg %s of pair with %s", pr.mainID, pr.joinID)
				}
				joins = append(joins, pr.joinID)
			}
			if strings.Join(joins, ",") != strings.Join(tc.joins, ",") || set.counts != tc.want || (tc.issue != "" && !hasProblem(set.issues, tc.issue)) {
				t.Errorf("joins %v %+v %v", joins, set.counts, set.issues)
			}
			if tc.issue == "" && len(set.issues) > 0 {
				t.Errorf("issues %v", set.issues)
			}
			if len(tc.joins) > 0 && (!set.keepRoom["1"] || set.keepRoom["2"]) {
				t.Errorf("keep room %v", set.keepRoom)
			}
			switch tc.name {
			case "joining leg not in the run":
				if set.pairs[1].join.res != nil || set.pairs[1].main.res == nil {
					t.Errorf("pair of the missing leg %+v", set.pairs[1])
				}
			case "main leg not in the run":
				if set.waitMain["2"] != "1" || set.waitMain["3"] != "1" {
					t.Errorf("waits %v", set.waitMain)
				}
			case "rooms differ":
				if !set.keepRoom["1"] || !set.keepRoom["2"] || !set.keepRoom["3"] {
					t.Errorf("keep room %v", set.keepRoom)
				}
			}
		})
	}
}

// TestPairSharesGroupRoom: the share's room is the main leg's, else the first one a leg holds.
func TestPairSharesGroupRoom(t *testing.T) {
	set := pairShares([]reservationSource{groupLeg("1", "10", "BAR", "2", "3"), inRoom(groupLeg("2", "0", "SHAREUSD", "1", "3"), "203"),
		groupLeg("3", "0", "SHAREUSD", "1", "2")}, transform.ReservationOptions{}, nil)
	if len(set.pairs) != 2 || set.pairs[0].room != "203" || set.pairs[1].room != "203" {
		t.Errorf("pairs %+v %v", set.pairs, set.issues)
	}
}

// TestPairSharesGroupMainInCloud: with the main leg posted by an earlier run, the joining
// legs of this run go to the share step (phase 21b).
func TestPairSharesGroupMainInCloud(t *testing.T) {
	legs := []reservationSource{groupLeg("2", "0", "SHAREUSD", "1", "3"), groupLeg("3", "0", "SHAREUSD", "1", "2")}
	set := pairShares(legs, transform.ReservationOptions{}, func(rid string) bool { return rid == "1" })
	if len(set.pairs) != 2 || set.pairs[0].mainID != "1" || set.pairs[0].joinID != "2" || set.pairs[1].joinID != "3" ||
		set.pairs[0].main.res != nil || len(set.waitMain) != 0 || set.counts != (ShareCounts{}) {
		t.Errorf("pairs %+v waits %v %+v", set.pairs, set.waitMain, set.counts)
	}
}

// TestPairSharesGroupStayOver: phase 18c for a group. A joining leg whose stay is over is left
// out; with the main leg's stay over, each other leg is posted alone with its room.
func TestPairSharesGroupStayOver(t *testing.T) {
	const bd = "2025-11-20"
	over := func(s reservationSource) reservationSource { return dated(s, "2025-11-18", 2) }
	stays := func(s reservationSource) reservationSource { return dated(s, "2025-11-18", 5) }
	main, two, three := groupLeg("1", "10", "BAR", "2", "3"), groupLeg("2", "0", "SHAREUSD", "1", "3"), groupLeg("3", "0", "SHAREUSD", "1", "2")

	set := pairShares([]reservationSource{stays(main), over(two), stays(three)}, transform.ReservationOptions{BusinessDate: bd}, nil)
	if len(set.pairs) != 1 || set.pairs[0].joinID != "3" || set.counts != (ShareCounts{}) || len(set.issues) != 0 {
		t.Errorf("joining leg over: %+v %+v %v", set.pairs, set.counts, set.issues)
	}

	set = pairShares([]reservationSource{over(main), stays(two), stays(three)}, transform.ReservationOptions{BusinessDate: bd}, nil)
	if len(set.pairs) != 0 || set.counts != (ShareCounts{PartnerOver: 2}) || !set.keepRoom["2"] || !set.keepRoom["3"] || !hasProblem(set.issues, "stay is over") {
		t.Errorf("main leg over: %+v %+v %v", set.pairs, set.counts, set.issues)
	}

	set = pairShares([]reservationSource{over(main), over(two), over(three)}, transform.ReservationOptions{BusinessDate: bd}, nil)
	if len(set.pairs) != 0 || set.counts != (ShareCounts{}) || len(set.issues) != 0 {
		t.Errorf("all over: %+v %+v %v", set.pairs, set.counts, set.issues)
	}
}

// TestPairSharesShareRatePrefix: SHAREUSD is a share rate, so a COMP main leg and its SHAREUSD
// sharer form a pair, and a SHAREUSD leg whose partner is not in the run waits for it.
func TestPairSharesShareRatePrefix(t *testing.T) {
	set := pairShares([]reservationSource{rateCode(shareLeg("2", "1.1", "0"), "SHAREUSD"), rateCode(shareLeg("1", "2.1", "0"), "COMP")},
		transform.ReservationOptions{}, nil)
	if len(set.pairs) != 1 || set.pairs[0].mainID != "1" || set.pairs[0].joinID != "2" || len(set.issues) != 0 {
		t.Errorf("pair %+v %v", set.pairs, set.issues)
	}
	set = pairShares([]reservationSource{rateCode(shareLeg("2", "9.1", "0"), "SHAREUSD")}, transform.ReservationOptions{}, nil)
	if len(set.pairs) != 0 || set.waitMain["2"] != "9" {
		t.Errorf("partner not in the run: %+v waits %v", set.pairs, set.waitMain)
	}
}

// shareGroupFiles turns the two sample reservations into a share of three in a temp folder:
// the second sample is copied under a third reservation ID, every leg names the two others,
// all hold room 1209, and the joining legs' rates are 0.
func shareGroupFiles(t *testing.T, mainID, joinID, thirdID string) []string {
	t.Helper()
	files := copyReservations(t, mainID, joinID)
	third := filepath.Join(filepath.Dir(files[1]), thirdID+".xml")
	if err := os.WriteFile(third, []byte(strings.ReplaceAll(string(mustRead(t, files[1])), joinID, thirdID)), 0o644); err != nil {
		t.Fatal(err)
	}
	files = append(files, third)
	ids := []string{mainID, joinID, thirdID}
	for i, f := range files {
		var others []string
		for _, id := range ids {
			if id != ids[i] {
				others = append(others, id+".1")
			}
		}
		b := string(mustRead(t, f))
		b = strings.Replace(b, "</RoomStay>", "<roomID>1209</roomID><mfshareCode>"+strings.Join(others, ",")+"</mfshareCode></RoomStay>", 1)
		if i > 0 {
			b = ratePlans.ReplaceAllStringFunc(b, func(s string) string {
				return valueNum.ReplaceAllString(s, "<valueNum>0</valueNum>")
			})
		}
		if err := os.WriteFile(f, []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return files
}

// TestCombineGroupInOrder: a share of three is two combines on the same main leg, one after
// the other, each joining leg created without its room and put in the share's room after its
// combine; a re-run makes no share call.
func TestCombineGroupInOrder(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	files := shareGroupFiles(t, "30081651", "30081652", "30081653")
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, err := Post(ctx, files, shareOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if res.Reservations.Created != 3 || res.Shares == nil || *res.Shares != (ShareCounts{Created: 2}) || cloud.sharePosts != 2 {
		t.Fatalf("%+v shares %+v, %d posts; %v", res.Reservations, res.Shares, cloud.sharePosts, errorsOf(res.Problems))
	}
	mainCloud, _, _ := st.DstID(ctx, store.EntityReservation, "30081651")
	for i, v5 := range []string{"30081652", "30081653"} {
		joinCloud, _, _ := st.DstID(ctx, store.EntityReservation, v5)
		if !strings.HasPrefix(cloud.shareBodies[i], mainCloud+" ") || !strings.Contains(cloud.shareBodies[i], `"id":"`+joinCloud+`"`) {
			t.Errorf("combine %d: %s, want %s joined to %s", i, cloud.shareBodies[i], joinCloud, mainCloud)
		}
		if room := cloud.stays[mainCloud].Room; room == "" || cloud.stays[joinCloud].Room != room {
			t.Errorf("rooms main %q, leg %s %q", room, v5, cloud.stays[joinCloud].Room)
		}
	}
	if len(cloud.assignBodies) != 2 {
		t.Errorf("room assignments %v", cloud.assignBodies)
	}

	reads := cloud.shareReads
	again, _ := Post(ctx, files, shareOptions(t, st, cloud))
	if again.Shares == nil || *again.Shares != (ShareCounts{Existing: 2}) || cloud.sharePosts != 2 || cloud.shareReads != reads {
		t.Errorf("re-run %+v, %d posts, %d new reads", again.Shares, cloud.sharePosts, cloud.shareReads-reads)
	}
}
