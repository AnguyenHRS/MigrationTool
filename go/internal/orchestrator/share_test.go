package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

var (
	ratePlans = regexp.MustCompile(`(?s)<RatePlans>.*?</RatePlans>`)
	valueNum  = regexp.MustCompile(`<valueNum>[^<]*</valueNum>`)
)

// shareFiles turns two sample reservations into a share pair in a temp folder, the way V5
// exports one (Newsamples/Sharer, decisions.md 2026-10-16): each RoomStay names the other in
// mfshareCode, both hold the same room, and the joining leg's rates are 0.
func shareFiles(t *testing.T, mainID, joinID string) []string {
	t.Helper()
	files := copyReservations(t, mainID, joinID)
	link := func(f, partner string, zero bool) {
		b := string(mustRead(t, f))
		b = strings.Replace(b, "</RoomStay>", "<roomID>1209</roomID><mfshareCode>"+partner+".1</mfshareCode></RoomStay>", 1)
		if zero {
			b = ratePlans.ReplaceAllStringFunc(b, func(s string) string {
				return valueNum.ReplaceAllString(s, "<valueNum>0</valueNum>")
			})
		}
		if err := os.WriteFile(f, []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link(files[0], joinID, false)
	link(files[1], mainID, true)
	return files
}

func shareOptions(t *testing.T, st *store.Store, cloud Cloud) PostOptions {
	o := postOptions(t, st, cloud)
	o.CombineShares = true
	o.Reservation.ShareRoomless = true
	return o
}

// TestShareFlagOff: acceptance check "flag off = no call". Both legs are posted with their
// rooms, and no share is read or combined.
func TestShareFlagOff(t *testing.T) {
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, err := Post(context.Background(), shareFiles(t, "30081651", "30081652"), postOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if res.Reservations.Created != 2 || res.Shares != nil || cloud.shareReads+cloud.sharePosts != 0 {
		t.Fatalf("%+v shares %+v, %d reads %d posts; %v", res.Reservations, res.Shares, cloud.shareReads, cloud.sharePosts, errorsOf(res.Problems))
	}
	for _, b := range cloud.resBodies {
		if !strings.Contains(b, `"roomId"`) {
			t.Error("flag off: a leg was posted without its room")
		}
	}
	// Phase 18a: the legs are recorded for store export-legacy all the same, not combined.
	if got := legacyShareFlags(t, st); got["30081651"] != "1-1 30081652" || got["30081652"] != "1-- 30081651" {
		t.Errorf("legacy share flags %v", got)
	}
}

// legacyShareFlags reads the share columns store export-legacy writes (IsShared,
// CompleteCombineShare, HasRateAmountShare: 1 or -) and the V5 partners, by V5 ID.
func legacyShareFlags(t *testing.T, st *store.Store) map[string]string {
	t.Helper()
	rows, err := st.LegacyRows(context.Background(), store.EntityReservation)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range rows {
		f := ""
		for _, b := range []bool{r.IsShared, r.CompleteCombineShare, r.HasRateAmountShare} {
			if b {
				f += "1"
			} else {
				f += "-"
			}
		}
		got[r.SrcID] = f + " " + strings.Join(r.SharePartners, ",")
	}
	return got
}

// TestShareCombine: the joining leg is posted without a room and combined onto the rated leg
// once; a re-run makes no share call; a fresh store finds the share already there.
func TestShareCombine(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	dir := t.TempDir()
	files := shareFiles(t, "30081651", "30081652")
	st := openStore(t, filepath.Join(dir, "a", "store.db"))
	res, err := Post(ctx, files, shareOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	mainCloud, _, _ := st.DstID(ctx, store.EntityReservation, "30081651")
	joinCloud, _, _ := st.DstID(ctx, store.EntityReservation, "30081652")
	if res.Reservations.Created != 2 || *res.Shares != (ShareCounts{Created: 1}) || cloud.sharePosts != 1 {
		t.Fatalf("%+v shares %+v, %d posts; %v", res.Reservations, res.Shares, cloud.sharePosts, errorsOf(res.Problems))
	}
	want := mainCloud + ` {"criteria":{"combineShareInstruction":{"distributionType":"Entire"},"existingReservationId":{"id":"` + joinCloud + `","type":"Reservation"},"hotelId":"AJM"}}`
	if cloud.shareBodies[0] != want {
		t.Errorf("combine call\n got %s\nwant %s", cloud.shareBodies[0], want)
	}
	for _, b := range cloud.resBodies {
		hasRoom := strings.Contains(b, `"roomId"`)
		if joining := strings.Contains(b, `"id":"30081652"`); joining == hasRoom {
			t.Errorf("joining leg %v, room in body %v", joining, hasRoom)
		}
	}
	if !hasProblem(res.Problems, "room left out") {
		t.Error("no warning for the joining leg's room")
	}
	// Phase 18b: the joining leg is put in the main leg's room after the combine, once.
	room := cloud.stays[mainCloud].Room
	if room == "" || cloud.stays[joinCloud].Room != room || len(cloud.assignBodies) != 1 || !strings.HasPrefix(cloud.assignBodies[0], joinCloud+" ") {
		t.Errorf("rooms main %q join %q, assigns %v", room, cloud.stays[joinCloud].Room, cloud.assignBodies)
	}

	reads := cloud.shareReads
	again, _ := Post(ctx, files, shareOptions(t, st, cloud))
	if *again.Shares != (ShareCounts{Existing: 1}) || cloud.sharePosts != 1 || cloud.shareReads != reads || len(cloud.assignBodies) != 1 {
		t.Errorf("re-run %+v, %d posts, %d new reads, %d assigns", again.Shares, cloud.sharePosts, cloud.shareReads-reads, len(cloud.assignBodies))
	}

	fresh := openStore(t, filepath.Join(dir, "b", "store.db"))
	lost, _ := Post(ctx, files, shareOptions(t, fresh, cloud))
	if lost.Reservations.Matched != 2 || *lost.Shares != (ShareCounts{Existing: 1}) || cloud.sharePosts != 1 {
		t.Errorf("fresh store %+v %+v, %d posts", lost.Reservations, lost.Shares, cloud.sharePosts)
	}
}

// TestShareRoomRejected: a refused room assignment fails the share step (the combine is
// kept); the next run finds the share and assigns the room again, without a second combine.
func TestShareRoomRejected(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.assignErr = &ohip.HTTPError{Op: "postRoomAssignment", Status: 400, Detail: "room not available"}
	files := shareFiles(t, "30081651", "30081652")
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(ctx, files, shareOptions(t, st, cloud))
	j, _, _ := st.Get(ctx, store.EntityReservation, "30081652", store.StepCombineShare)
	if *res.Shares != (ShareCounts{Failed: 1}) || cloud.sharePosts != 1 || j.Status != store.Failed || !hasProblem(res.Problems, "room not available") {
		t.Fatalf("%+v, %d posts, job %+v; %v", res.Shares, cloud.sharePosts, j, errorsOf(res.Problems))
	}
	cloud.assignErr = nil
	res, _ = Post(ctx, files, shareOptions(t, st, cloud))
	j, _, _ = st.Get(ctx, store.EntityReservation, "30081652", store.StepCombineShare)
	if *res.Shares != (ShareCounts{Existing: 1}) || cloud.sharePosts != 1 || j.Status != store.Done {
		t.Errorf("after fix %+v, %d posts, job %+v", res.Shares, cloud.sharePosts, j)
	}
}

// TestShareStayOverPost: the main leg's stay is over, so it is not posted; the joining leg is
// posted alone with its room and not combined (phase 18c).
func TestShareStayOverPost(t *testing.T) {
	cloud := newFakeCloud()
	files := shareFiles(t, "30081651", "30081652")
	// Both samples arrive 2026-06-13 for 2 nights; the main leg now departs on the business date.
	b := strings.ReplaceAll(string(mustRead(t, files[0])), "2026-06-13", "2026-06-12")
	b = regexp.MustCompile(`<numberOfTimeUnits>[^<]*</numberOfTimeUnits>`).ReplaceAllString(b, "<numberOfTimeUnits>1</numberOfTimeUnits>")
	if err := os.WriteFile(files[0], []byte(b), 0o644); err != nil {
		t.Fatal(err)
	}
	o := shareOptions(t, openStore(t, filepath.Join(t.TempDir(), "store.db")), cloud)
	o.Reservation.BusinessDate = "2026-06-13"
	res, err := Post(context.Background(), files, o)
	if err != nil {
		t.Fatal(err)
	}
	if res.Shares == nil || *res.Shares != (ShareCounts{PartnerOver: 1}) || cloud.shareReads+cloud.sharePosts != 0 || !hasProblem(res.Problems, "stay is over") {
		t.Fatalf("shares %+v, %d reads %d posts; %v", res.Shares, cloud.shareReads, cloud.sharePosts, res.Problems)
	}
	if len(cloud.resBodies) != 1 || !strings.Contains(cloud.resBodies[0], `"roomId"`) {
		t.Errorf("joining leg not posted alone with its room: %v", cloud.resBodies)
	}
}

// TestShareLostAnswer: a combine whose answer is lost is not sent again; the next run reads
// the shares and finds it.
func TestShareLostAnswer(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.shareErr = func(int) (error, bool) { return errors.New("context deadline exceeded"), true }
	files := shareFiles(t, "30081651", "30081652")
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(ctx, files, shareOptions(t, st, cloud))
	if *res.Shares != (ShareCounts{Unfinished: 1}) || cloud.sharePosts != 1 {
		t.Fatalf("lost answer %+v, %d posts", res.Shares, cloud.sharePosts)
	}
	cloud.shareErr = nil
	res, _ = Post(ctx, files, shareOptions(t, st, cloud))
	j, _, _ := st.Get(ctx, store.EntityReservation, "30081652", store.StepCombineShare)
	if *res.Shares != (ShareCounts{Existing: 1}) || cloud.sharePosts != 1 || j.Status != store.Done {
		t.Errorf("after lost answer %+v, %d posts, job %+v", res.Shares, cloud.sharePosts, j)
	}
}

// TestShareRejectedOrNotStored: a rejection fails the share step only; a success answer
// without the share on the main leg is a failure, not done.
func TestShareRejectedOrNotStored(t *testing.T) {
	for name, set := range map[string]func(*fakeCloud){
		"rejected": func(c *fakeCloud) {
			c.shareErr = func(int) (error, bool) {
				return &ohip.HTTPError{Op: "postCombineShareReservations", Status: 400, Detail: "not allowed"}, false
			}
		},
		"not stored": func(c *fakeCloud) { c.shareDrop = true },
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			cloud := newFakeCloud()
			set(cloud)
			st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
			res, _ := Post(ctx, shareFiles(t, "30081651", "30081652"), shareOptions(t, st, cloud))
			j, _, _ := st.Get(ctx, store.EntityReservation, "30081652", store.StepCombineShare)
			if res.Reservations.Created != 2 || *res.Shares != (ShareCounts{Failed: 1}) || j.Status != store.Failed {
				t.Errorf("%+v %+v job %+v", res.Reservations, res.Shares, j)
			}
		})
	}
}

// TestShareWaitsForLeg: a leg that is not posted holds the share back without a call.
func TestShareWaitsForLeg(t *testing.T) {
	cloud := newFakeCloud()
	cloud.resErr = func(n int) (error, bool) {
		if n == 1 {
			return &ohip.HTTPError{Op: "postReservation", Status: 400, Detail: "rate code invalid"}, false
		}
		return nil, false
	}
	o := shareOptions(t, openStore(t, filepath.Join(t.TempDir(), "store.db")), cloud)
	o.Workers = 1
	res, _ := Post(context.Background(), shareFiles(t, "30081651", "30081652"), o)
	if res.Reservations.Failed != 1 || *res.Shares != (ShareCounts{Waiting: 1}) || cloud.shareReads+cloud.sharePosts != 0 {
		t.Errorf("%+v %+v, %d reads %d posts", res.Reservations, res.Shares, cloud.shareReads, cloud.sharePosts)
	}
}

func shareLeg(id, partner, amount string) reservationSource {
	return reservationSource{file: id + ".xml", res: &oxi.Reservation{ReservationID: id, RoomStays: []oxi.RoomStay{{
		ShareCode: partner,
		RatePlans: []oxi.RatePlan{{Rates: []oxi.Rate{{Amount: &oxi.Amount{ValueNum: amount}}}}},
	}}}}
}

// TestPairShares: only two legs that name each other, with one rated leg or both (phase 18d),
// form a pair.
func TestPairShares(t *testing.T) {
	tests := []struct {
		name  string
		legs  []reservationSource
		pairs int
		want  ShareCounts
		issue string
	}{
		{"pair", []reservationSource{shareLeg("2", "1.1", "0"), shareLeg("1", "2.1", "4400000")}, 1, ShareCounts{}, ""},
		// Phase 21b: a partner that is not in the run. A rated or HOUSE leg is the main leg of a
		// pair for the share step; a SHARE leg waits for its main leg and is not created.
		{"partner not in the run, rated", []reservationSource{shareLeg("1", "9.1", "10")}, 1, ShareCounts{}, ""},
		{"partner not in the run, house", []reservationSource{rateCode(shareLeg("1", "9.1", "0"), "HOUSE")}, 1, ShareCounts{}, ""},
		{"partner not in the run, joins", []reservationSource{rateCode(shareLeg("2", "9.1", "0"), "SHARE")}, 0, ShareCounts{Waiting: 1}, ""},
		{"self", []reservationSource{shareLeg("1", "1.1", "10")}, 0, ShareCounts{Invalid: 1}, "itself"},
		{"chain", []reservationSource{shareLeg("1", "2.1", "10"), shareLeg("2", "3.1", "0"), shareLeg("3", "2.1", "0")}, 0, ShareCounts{Invalid: 2}, "not this reservation"},
		// Phase 18d: a V5 Split or Full share; the lower V5 ID is the main leg, in any order.
		{"both rated", []reservationSource{shareLeg("1", "2.1", "10"), shareLeg("2", "1.1", "10")}, 1, ShareCounts{}, "both share legs carry a rate"},
		{"both rated, higher first", []reservationSource{shareLeg("2", "1.1", "20"), shareLeg("1", "2.1", "10")}, 1, ShareCounts{}, "both share legs carry a rate"},
		{"none rated", []reservationSource{shareLeg("1", "2.1", "0"), shareLeg("2", "1.1", "0")}, 0, ShareCounts{Invalid: 1}, "neither share leg"},
		{"not shared", []reservationSource{shareLeg("1", "", "10")}, 0, ShareCounts{}, ""},
		{"house main", []reservationSource{rateCode(shareLeg("1", "2.1", "0"), "HOUSE"), rateCode(shareLeg("2", "1.1", "0"), "SHARE")}, 1, ShareCounts{}, ""},
		{"embedded, host unrated", []reservationSource{shareLeg("1", "29564511", "0"), embeddedIn(rateCode(shareLeg("2", "1.1", "0"), "SHARE"), "1")}, 1, ShareCounts{}, ""},
		{"rooms differ", []reservationSource{inRoom(shareLeg("1", "2.1", "10"), "101"), inRoom(shareLeg("2", "1.1", "0"), "102")}, 0, ShareCounts{Invalid: 1}, "different rooms"},
		{"one room", []reservationSource{inRoom(shareLeg("1", "2.1", "10"), "101"), shareLeg("2", "1.1", "0")}, 1, ShareCounts{}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			set := pairShares(tc.legs, transform.ReservationOptions{}, nil)
			if strings.HasPrefix(tc.name, "partner not in the run") {
				if joins := tc.pairs == 0; joins != (set.waitMain["2"] == "9") || (!joins && (set.pairs[0].mainID != "1" || set.pairs[0].joinID != "9" || !set.keepRoom["1"])) {
					t.Errorf("pairs %+v, waits %v", set.pairs, set.waitMain)
				}
				return
			}
			if len(set.pairs) != tc.pairs || set.counts != tc.want || (tc.issue != "" && !hasProblem(set.issues, tc.issue)) {
				t.Errorf("%d pairs %+v %v", len(set.pairs), set.counts, set.issues)
			}
			if (tc.name == "pair" || tc.name == "house main" || tc.name == "embedded, host unrated" || strings.HasPrefix(tc.name, "both rated")) && (set.pairs[0].mainID != "1" || set.pairs[0].joinID != "2" || !set.keepRoom["1"] || set.keepRoom["2"]) {
				t.Errorf("main %s join %s", set.pairs[0].mainID, set.pairs[0].joinID)
			}
			if bothRated := strings.HasPrefix(tc.name, "both rated"); len(set.pairs) == 1 && set.pairs[0].bothRated != bothRated {
				t.Errorf("bothRated %v", set.pairs[0].bothRated)
			}
			if tc.name == "one room" && set.pairs[0].room != "101" {
				t.Errorf("share room %q", set.pairs[0].room)
			}
			if tc.name == "rooms differ" && (!set.keepRoom["1"] || !set.keepRoom["2"]) {
				t.Errorf("keep room %v", set.keepRoom)
			}
		})
	}
}

func rateCode(s reservationSource, code string) reservationSource {
	s.res.RoomStays[0].RatePlans[0].RatePlanCode = code
	return s
}

func embeddedIn(s reservationSource, host string) reservationSource {
	s.embeddedIn = host
	return s
}

func inRoom(s reservationSource, room string) reservationSource {
	s.res.RoomStays[0].RoomID = room
	return s
}

// dated gives a share leg its stay (arrival, nights).
func dated(s reservationSource, arrival string, nights int) reservationSource {
	s.res.RoomStays[0].TimeSpan = &oxi.TimeSpan{StartTime: arrival + "T00:00:00.000", NumberOfTimeUnits: fmt.Sprint(nights)}
	return s
}

// TestPairSharesStayOver: a leg whose stay is over is not migrated; its partner is posted
// alone with its room and counted partnerOver, not left waiting (phase 18c).
func TestPairSharesStayOver(t *testing.T) {
	const bd = "2025-11-20"
	over := func(s reservationSource) reservationSource { return dated(s, "2025-11-18", 2) } // departs on the business date
	stays := func(s reservationSource) reservationSource { return dated(s, "2025-11-18", 5) }
	tests := []struct {
		name  string
		legs  []reservationSource
		want  ShareCounts
		keep  string
		issue string
	}{
		{"main over", []reservationSource{over(shareLeg("1", "2.1", "10")), stays(shareLeg("2", "1.1", "0"))}, ShareCounts{PartnerOver: 1}, "2", "stay is over"},
		{"joining over", []reservationSource{stays(shareLeg("1", "2.1", "10")), over(shareLeg("2", "1.1", "0"))}, ShareCounts{PartnerOver: 1}, "1", "stay is over"},
		{"both over", []reservationSource{over(shareLeg("1", "2.1", "10")), over(shareLeg("2", "1.1", "0"))}, ShareCounts{}, "", ""},
		{"over, partner missing", []reservationSource{over(shareLeg("1", "9.1", "10"))}, ShareCounts{}, "", ""},
		{"both stay", []reservationSource{stays(shareLeg("1", "2.1", "10")), stays(shareLeg("2", "1.1", "0"))}, ShareCounts{}, "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			set := pairShares(tc.legs, transform.ReservationOptions{BusinessDate: bd}, nil)
			wantPairs := 0
			if tc.name == "both stay" {
				wantPairs = 1
			}
			if len(set.pairs) != wantPairs || set.counts != tc.want || (tc.issue != "" && !hasProblem(set.issues, tc.issue)) {
				t.Errorf("%d pairs %+v %v", len(set.pairs), set.counts, set.issues)
			}
			if tc.issue == "" && len(set.issues) > 0 {
				t.Errorf("issues %v", set.issues)
			}
			if tc.keep != "" && !set.keepRoom[tc.keep] {
				t.Errorf("keep room %v, want %s", set.keepRoom, tc.keep)
			}
		})
	}
}
