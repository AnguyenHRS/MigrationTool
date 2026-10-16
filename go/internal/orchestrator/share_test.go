package orchestrator

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/store"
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

	reads := cloud.shareReads
	again, _ := Post(ctx, files, shareOptions(t, st, cloud))
	if *again.Shares != (ShareCounts{Existing: 1}) || cloud.sharePosts != 1 || cloud.shareReads != reads {
		t.Errorf("re-run %+v, %d posts, %d new reads", again.Shares, cloud.sharePosts, cloud.shareReads-reads)
	}

	fresh := openStore(t, filepath.Join(dir, "b", "store.db"))
	lost, _ := Post(ctx, files, shareOptions(t, fresh, cloud))
	if lost.Reservations.Matched != 2 || *lost.Shares != (ShareCounts{Existing: 1}) || cloud.sharePosts != 1 {
		t.Errorf("fresh store %+v %+v, %d posts", lost.Reservations, lost.Shares, cloud.sharePosts)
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

// TestPairShares: only two legs that name each other, with exactly one rated leg, form a pair.
func TestPairShares(t *testing.T) {
	tests := []struct {
		name  string
		legs  []reservationSource
		pairs int
		want  ShareCounts
		issue string
	}{
		{"pair", []reservationSource{shareLeg("2", "1.1", "0"), shareLeg("1", "2.1", "4400000")}, 1, ShareCounts{}, ""},
		{"partner missing", []reservationSource{shareLeg("1", "9.1", "10")}, 0, ShareCounts{Waiting: 1}, "not in this export"},
		{"self", []reservationSource{shareLeg("1", "1.1", "10")}, 0, ShareCounts{Invalid: 1}, "itself"},
		{"chain", []reservationSource{shareLeg("1", "2.1", "10"), shareLeg("2", "3.1", "0"), shareLeg("3", "2.1", "0")}, 0, ShareCounts{Invalid: 2}, "not this reservation"},
		{"both rated", []reservationSource{shareLeg("1", "2.1", "10"), shareLeg("2", "1.1", "10")}, 0, ShareCounts{Invalid: 1}, "both share legs"},
		{"none rated", []reservationSource{shareLeg("1", "2.1", "0"), shareLeg("2", "1.1", "0")}, 0, ShareCounts{Invalid: 1}, "neither share leg"},
		{"not shared", []reservationSource{shareLeg("1", "", "10")}, 0, ShareCounts{}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			pairs, issues, c := pairShares(tc.legs)
			if len(pairs) != tc.pairs || c != tc.want || (tc.issue != "" && !hasProblem(issues, tc.issue)) {
				t.Errorf("%d pairs %+v %v", len(pairs), c, issues)
			}
			if tc.name == "pair" && (pairs[0].mainID != "1" || pairs[0].joinID != "2") {
				t.Errorf("main %s join %s", pairs[0].mainID, pairs[0].joinID)
			}
		})
	}
}
