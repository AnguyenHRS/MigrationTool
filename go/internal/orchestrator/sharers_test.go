package orchestrator

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/store"
)

var (
	resGuest   = regexp.MustCompile(`(?s)<ResGuest .*?</ResGuest>`)
	resProfile = regexp.MustCompile(`(?s)<ResProfile>.*?</ResProfile>`)
)

// hostFile turns the masked sample 30081651 into an in-house share message as V5 sends it
// (Newsamples/ReservationBKK1, phase 18f): each sharer is a further ResGuest with its own
// reservation ID and PMSID and its own GUEST profile, not on the room stay; the room stay holds
// room 1209 and a share number as mfshareCode.
func hostFile(t *testing.T, sharers ...string) string {
	t.Helper()
	f := copyReservations(t, "30081651")[0]
	b := string(mustRead(t, f))
	guest := resGuest.FindString(b)
	profile := resProfile.FindString(b)
	var guests, profiles string
	for i, id := range sharers {
		rph := strconv.Itoa(2 + i) // the sample has profiles 0 and 1
		g := strings.ReplaceAll(guest, "30081651", id)
		g = strings.Replace(g, "<resGuestRPH>0</resGuestRPH>", "<resGuestRPH>"+strconv.Itoa(1+i)+"</resGuestRPH>", 1)
		g = strings.Replace(g, "<profileRPHs>0, 1</profileRPHs>", "<profileRPHs>"+rph+"</profileRPHs>", 1)
		guests += g
		p := strings.Replace(profile, "<mfResortProfileID>27649467</mfResortProfileID>", "<mfResortProfileID>2764990"+strconv.Itoa(i)+"</mfResortProfileID>", 1)
		p = strings.Replace(p, "<resProfileRPH>0</resProfileRPH>", "<resProfileRPH>"+rph+"</resProfileRPH>", 1)
		profiles += p
	}
	b = strings.Replace(b, "</ResGuests>", guests+"</ResGuests>", 1)
	b = strings.Replace(b, "</ResProfiles>", profiles+"</ResProfiles>", 1)
	b = strings.Replace(b, "</RoomStay>", "<roomID>1209</roomID><mfshareCode>29564511</mfshareCode></RoomStay>", 1)
	if err := os.WriteFile(f, []byte(b), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

// withShareRate maps the joining legs' V5 rate code SHARE to NORATE, as the UAT test mapping
// does (decisions.md 2026-10-16).
func withShareRate(t *testing.T, o *PostOptions) {
	t.Helper()
	raw := mustRead(t, filepath.Join("..", "..", "..", "mapping", "RatePlanMapping.json"))
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	coll := doc["collection"].(map[string]any)
	list, _ := coll["NORATE"].([]any)
	coll["NORATE"] = append(list, "SHARE")
	out, _ := json.Marshal(doc)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "RatePlanMapping.json"), out, 0o644); err != nil {
		t.Fatal(err)
	}
	set, err := mapping.Load(dir)
	if err != nil || set.File("RatePlanMapping") == nil {
		t.Fatal(err, set.Problems)
	}
	o.Reservation.Resolver.Mapping.Files["RatePlanMapping"] = set.File("RatePlanMapping")
}

// TestPostEmbeddedSharers: one in-house share message gives the main leg and one reservation
// per sharer (its own guest, PMSID, 0 adults, no room in the create); both sharers are combined
// onto the main leg and put in its room; a re-run sends nothing new.
func TestPostEmbeddedSharers(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	files := []string{hostFile(t, "30081698", "30081699")}
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	o := shareOptions(t, st, cloud)
	withShareRate(t, &o)
	res, err := Post(ctx, files, o)
	if err != nil {
		t.Fatal(err)
	}
	if res.Reservations.Created != 3 || res.Shares == nil || *res.Shares != (ShareCounts{Created: 2}) || cloud.sharePosts != 2 {
		t.Fatalf("%+v shares %+v, %d combines; %v", res.Reservations, res.Shares, cloud.sharePosts, errorsOf(res.Problems))
	}
	if hasProblem(res.Problems, "second guest profile") || hasProblem(res.Problems, "not in this export") {
		t.Errorf("sharer treated as a guest of the main leg: %v", res.Problems)
	}
	mainCloud, _, _ := st.DstID(ctx, store.EntityReservation, "30081651")
	room := cloud.stays[mainCloud].Room
	for _, id := range []string{"30081698", "30081699"} {
		cid, ok, _ := st.DstID(ctx, store.EntityReservation, id)
		if !ok || cloud.stays[cid].Room != room || room == "" {
			t.Errorf("sharer %s: cloud %q room %q, main room %q", id, cid, cloud.stays[cid].Room, room)
		}
		if !slices.Contains(cloud.shares[mainCloud], cid) {
			t.Errorf("sharer %s not combined onto %s: %v", id, mainCloud, cloud.shares)
		}
	}
	var sharerBodies int
	for _, b := range cloud.resBodies {
		if !strings.Contains(b, `"id":"30081698"`) && !strings.Contains(b, `"id":"30081699"`) {
			continue
		}
		sharerBodies++
		if strings.Contains(b, `"roomId"`) || !strings.Contains(b, `"adults":0`) || !strings.Contains(b, `"ratePlanCode":"NORATE"`) {
			t.Errorf("sharer body: %s", b)
		}
	}
	if sharerBodies != 2 || res.Files[files[0]] != FileSuccess {
		t.Errorf("%d sharer bodies, file %s", sharerBodies, res.Files[files[0]])
	}

	again, _ := Post(ctx, files, o)
	if again.Reservations.Skipped != 3 || *again.Shares != (ShareCounts{Existing: 2}) || cloud.sharePosts != 2 {
		t.Errorf("re-run %+v %+v, %d combines", again.Reservations, again.Shares, cloud.sharePosts)
	}
}

// TestCheckInShareLegsInTurn: OPERA Cloud locks a share while one leg is checked in (UAT
// probe 2026-10-31, OPERAWS-GEN01292), so the legs of one room are checked in one after the
// other, the main leg first, even with several workers.
func TestCheckInShareLegsInTurn(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	f := hostFile(t, "30081698", "30081699")
	b := strings.Replace(string(mustRead(t, f)), `reservationStatusType="RESERVED"`, `reservationStatusType="INHOUSE"`, 1)
	if err := os.WriteFile(f, []byte(b), 0o644); err != nil {
		t.Fatal(err)
	}
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	o := shareOptions(t, st, cloud)
	withShareRate(t, &o)
	o.CheckIn = true
	o.Reservation.BusinessDate = "2026-06-13"
	o.Workers = 4
	var inFlight, overlap atomic.Int32
	var order []string
	var mu sync.Mutex
	cloud.onCheckIn = func(id string) {
		if inFlight.Add(1) > 1 {
			overlap.Add(1)
		}
		mu.Lock()
		order = append(order, id)
		mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		inFlight.Add(-1)
	}
	res, err := Post(ctx, []string{f}, o)
	if err != nil {
		t.Fatal(err)
	}
	if res.CheckIns == nil || *res.CheckIns != (CheckInCounts{Created: 3}) {
		t.Fatalf("check-ins %+v; %v", res.CheckIns, errorsOf(res.Problems))
	}
	if overlap.Load() != 0 {
		t.Errorf("%d check-ins of one room overlapped", overlap.Load())
	}
	mainCloud, _, _ := st.DstID(ctx, store.EntityReservation, "30081651")
	if len(order) != 3 || order[0] != mainCloud {
		t.Errorf("check-in order %v, main leg %s", order, mainCloud)
	}
}
