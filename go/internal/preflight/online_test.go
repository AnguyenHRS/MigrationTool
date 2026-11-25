package preflight

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// fakeCloud answers the three read-only calls and records what was asked. The block lookups
// run in parallel (the setting workers), so they are recorded under a lock.
type fakeCloud struct {
	businessDate string
	blocks       map[string]bool
	blockErrs    map[string]error // block code -> the error its lookup returns
	avail        ohip.Availability
	mu           sync.Mutex
	blockCalls   []string
	availCalls   [][2]string
	items        map[string]map[string]int // inventory item code -> date -> available
	itemCalls    []string
}

func (f *fakeCloud) GetBusinessDate(context.Context) (string, error) { return f.businessDate, nil }

func (f *fakeCloud) BlockExists(_ context.Context, code string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.blockCalls = append(f.blockCalls, code)
	return f.blocks[code], f.blockErrs[code]
}

// sortedBlockCalls is blockCalls in code order: parallel lookups finish in any order.
func (f *fakeCloud) sortedBlockCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Sorted(slices.Values(f.blockCalls))
}

// TestOnlineBlocksParallel: the block lookups give the same findings for any worker count,
// each code is asked once, and a failed lookup stops the check with its error.
func TestOnlineBlocksParallel(t *testing.T) {
	dir := t.TempDir()
	var files, want []string
	blocks := map[string]bool{}
	for i := range 30 {
		code := fmt.Sprintf("B%02d", i)
		files = append(files, booking(t, dir, fmt.Sprint(i+1), code))
		want = append(want, code)
		blocks[code] = i%3 == 0 // every third block is in the cloud
	}
	plenty := map[string]int{"2026-06-30": 100, "2026-07-01": 100}
	newCloud := func() *fakeCloud {
		return &fakeCloud{businessDate: "2026-06-01", blocks: blocks,
			avail: ohip.Availability{House: plenty, RoomTypes: map[string]map[string]int{"SUAT": plenty}}}
	}

	var first []Issue
	for _, workers := range []int{0, 1, 4, 16} {
		opt := testOptions(t)
		opt.Workers = workers
		cloud := newCloud()
		is, err := Online(context.Background(), files, opt, nil, cloud)
		if err != nil {
			t.Fatalf("workers %d: %v", workers, err)
		}
		if got := cloud.sortedBlockCalls(); !slices.Equal(got, want) {
			t.Errorf("workers %d: each code asked once, got %v", workers, got)
		}
		if pending := len(is); pending != 20 {
			t.Errorf("workers %d: %d findings, want 20 (the blocks not in the cloud)", workers, pending)
		}
		if first == nil {
			first = is
		} else if !reflect.DeepEqual(is, first) {
			t.Errorf("workers %d: findings differ from one at a time:\n%+v\nwant\n%+v", workers, is, first)
		}
	}

	opt := testOptions(t)
	opt.Workers = 4
	cloud := newCloud()
	boom := errors.New("getBlocks: 503")
	cloud.blockErrs = map[string]error{"B07": boom}
	if _, err := Online(context.Background(), files, opt, nil, cloud); !errors.Is(err, boom) {
		t.Errorf("a failed lookup stops the check with its error, got %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Online(ctx, files, opt, nil, newCloud()); err == nil {
		t.Error("a cancelled check must not read unanswered blocks as missing")
	}
}

func (f *fakeCloud) ItemAvailability(_ context.Context, start, end string, codes []string) (map[string]map[string]int, error) {
	f.itemCalls = append(f.itemCalls, start+".."+end+" "+strings.Join(codes, ","))
	out := map[string]map[string]int{}
	for _, c := range codes {
		if days, ok := f.items[c]; ok {
			out[c] = days
		}
	}
	return out, nil
}

func (f *fakeCloud) GetAvailability(_ context.Context, from, to time.Time) (ohip.Availability, error) {
	f.availCalls = append(f.availCalls, [2]string{from.Format(time.DateOnly), to.Format(time.DateOnly)})
	return f.avail, nil
}

// booking writes reservation id (nights 2026-06-30 and 2026-07-01, room type SUAT) with an
// optional block code, and returns its path.
func booking(t *testing.T, dir, id, block string) string {
	t.Helper()
	x := strings.Replace(reservationXML("", "SUAT"), "<reservationID>100<", "<reservationID>"+id+"<", 1)
	if block != "" {
		x = strings.Replace(x, "</RoomStay>", "<inventoryBlockCode>"+block+"</inventoryBlockCode></RoomStay>", 1)
	}
	p := filepath.Join(dir, id+".xml")
	writeFile(t, p, x)
	return p
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestOnlineItems: inventory items are summed over the run per date and read once; a date
// where the run needs more than the cloud has, or an item not sellable on reservations, is a
// warning naming the reservations (they wait at the post).
func TestOnlineItems(t *testing.T) {
	dir := t.TempDir()
	withItem := func(p, code string) string {
		x := strings.Replace(readFile(t, p), "</RoomStay>", "<InventoryItems><InventoryItem><item>"+code+"</item><quantity>1</quantity>"+
			"<beginDate>2026-06-30</beginDate><endDate>2026-07-01</endDate></InventoryItem></InventoryItems></RoomStay>", 1)
		writeFile(t, p, x)
		return p
	}
	files := []string{withItem(booking(t, dir, "1", ""), "BBC"), withItem(booking(t, dir, "2", ""), "BBC"), booking(t, dir, "3", "")}
	plenty := map[string]int{"2026-06-30": 50, "2026-07-01": 50}
	cloud := &fakeCloud{businessDate: "2026-06-01", avail: ohip.Availability{House: plenty, RoomTypes: map[string]map[string]int{"SUAT": plenty}},
		items: map[string]map[string]int{"BBC": {"2026-06-30": 1, "2026-07-01": 5}}}
	is, err := Online(context.Background(), files, testOptions(t), nil, cloud)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(cloud.itemCalls, ";") != "2026-06-30..2026-07-01 BBC" {
		t.Errorf("item availability asked for %v", cloud.itemCalls)
	}
	if len(is) != 1 || is[0].Severity != transform.SeverityPending || is[0].Code != "BBC" ||
		!strings.Contains(is[0].Problem, "2026-06-30: the run needs 2 of inventory item BBC, the cloud has 1 available; reservation(s) 1, 2 wait") {
		t.Errorf("want BBC short on 2026-06-30 for 1 and 2: %+v", is)
	}

	cloud.items, cloud.itemCalls = map[string]map[string]int{}, nil // BBC not sellable on reservations
	if is, _ = Online(context.Background(), files, testOptions(t), nil, cloud); len(is) != 1 || !strings.Contains(is[0].Problem, "not sellable on reservations") {
		t.Errorf("not sellable: %+v", is)
	}
}

// TestOnlineBlocks: a reservation whose block exists nowhere is a warning (posted without
// the block, linked later) and holds a house room until then; one whose block exists takes
// its room from the block and is not counted.
func TestOnlineBlocks(t *testing.T) {
	dir := t.TempDir()
	files := []string{booking(t, dir, "1", "MISSING"), booking(t, dir, "2", "THERE"), booking(t, dir, "3", "MISSING")}
	cloud := &fakeCloud{businessDate: "2026-06-01", blocks: map[string]bool{"THERE": true}, avail: ohip.Availability{
		House:     map[string]int{"2026-06-30": 1, "2026-07-01": 5},
		RoomTypes: map[string]map[string]int{"SUAT": {"2026-06-30": 5, "2026-07-01": 5}},
	}}
	is, err := Online(context.Background(), files, testOptions(t), nil, cloud)
	if err != nil {
		t.Fatal(err)
	}
	if len(cloud.sortedBlockCalls()) != 2 {
		t.Errorf("each block code is looked up once: %v", cloud.blockCalls)
	}
	var warned []string
	short := 0
	for _, i := range is {
		switch {
		case i.Code == "MISSING" && i.Severity == transform.SeverityPending:
			warned = append(warned, i.SrcID)
		case i.Entity == "availability" && strings.Contains(i.Problem, "needs 2 room(s) of the house") && strings.Contains(i.Problem, "reservations 1, 3"):
			short++
		default:
			t.Errorf("unexpected %+v", i)
		}
	}
	if strings.Join(warned, ",") != "1,3" || short != 1 {
		t.Errorf("want 2 warnings and the house short on 2026-06-30 for 1 and 3: %+v", is)
	}
}

// shareBooking writes a booking of room type SUAT that names a share partner; joins = the leg
// with no rate amount (it joins the rated main leg).
func shareBooking(t *testing.T, dir, id, partner string, joins bool) string {
	t.Helper()
	x := strings.Replace(reservationXML("", "SUAT"), "<reservationID>100<", "<reservationID>"+id+"<", 1)
	x = strings.Replace(x, "</RoomStay>", "<mfshareCode>"+partner+".1</mfshareCode></RoomStay>", 1)
	if joins {
		x = strings.Replace(x, "<valueNum>382.5</valueNum>", "<valueNum>0</valueNum>", 1)
	}
	p := filepath.Join(dir, id+".xml")
	writeFile(t, p, x)
	return p
}

// TestOnlineShareOverrideInventory (phase 25a): with shareOverrideInventory on, a share counts as
// one room (its main leg); off, every leg counts, as before. A plain booking always counts.
func TestOnlineShareOverrideInventory(t *testing.T) {
	dir := t.TempDir()
	files := []string{shareBooking(t, dir, "1", "2", false), shareBooking(t, dir, "2", "1", true), booking(t, dir, "3", "")}
	two := map[string]int{"2026-06-30": 2, "2026-07-01": 2}
	cloud := &fakeCloud{businessDate: "2026-06-01", avail: ohip.Availability{
		House: map[string]int{"2026-06-30": 50, "2026-07-01": 50}, RoomTypes: map[string]map[string]int{"SUAT": two}}}
	for _, on := range []bool{false, true} {
		opt := testOptions(t)
		opt.Reservation.ShareRoomless, opt.Reservation.ShareOverrideInventory = true, on
		is, err := Online(context.Background(), files, opt, nil, cloud)
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case on && len(is) != 0:
			t.Errorf("setting on: the share is one room, 2 of 2 fit: %+v", is)
		case !on && (len(is) != 2 || !strings.Contains(is[0].Problem, "needs 3 room(s) of room type SUAT")):
			t.Errorf("setting off: three legs count, want a shortfall of 3 on each of the 2 nights: %+v", is)
		case !on && !strings.Contains(is[0].Problem, "; 1 of them are joining share legs counted as a room each: switch on shareOverrideInventory"):
			t.Errorf("setting off: the finding names the joining leg: %+v", is)
		}
	}
}

func TestOnlineAvailability(t *testing.T) {
	dir := t.TempDir()
	files := []string{booking(t, dir, "1", ""), booking(t, dir, "2", ""), booking(t, dir, "3", "")}
	cloud := &fakeCloud{
		businessDate: "2026-06-01",
		avail: ohip.Availability{
			House:     map[string]int{"2026-06-30": 2, "2026-07-01": 50},
			RoomTypes: map[string]map[string]int{"SUAT": {"2026-06-30": 10, "2026-07-01": 1}},
		},
	}
	is, err := Online(context.Background(), files, testOptions(t), nil, cloud)
	if err != nil {
		t.Fatal(err)
	}
	if len(cloud.availCalls) != 1 || cloud.availCalls[0] != [2]string{"2026-06-30", "2026-07-01"} {
		t.Errorf("availability asked for %v, want the nights with demand", cloud.availCalls)
	}
	if len(is) != 2 {
		t.Fatalf("want a house and a room-type shortfall, got %+v", is)
	}
	house, room := is[0], is[1]
	if house.Entity != EntityAvailability || house.Field != "house" || house.Code != "" ||
		!strings.HasPrefix(house.Problem, "2026-06-30: the run needs 3 room(s) of the house, the cloud has 2 available (reservations 1, 2, 3)") {
		t.Errorf("house: %+v", house)
	}
	if room.Field != "roomType" || room.Code != "SUAT" || !strings.HasPrefix(room.Problem, "2026-07-01: the run needs 3 room(s) of room type SUAT, the cloud has 1 available") {
		t.Errorf("room type: %+v", room)
	}
}

func TestOnlineSkipsPastNightsPseudoRoomsAndDoneReservations(t *testing.T) {
	dir := t.TempDir()
	files := []string{booking(t, dir, "1", ""), booking(t, dir, "2", "")}
	zero := ohip.Availability{House: map[string]int{"2026-06-30": 0, "2026-07-01": 0},
		RoomTypes: map[string]map[string]int{"SUAT": {"2026-06-30": 0, "2026-07-01": 0}}}

	t.Run("past nights", func(t *testing.T) {
		cloud := &fakeCloud{businessDate: "2026-07-01", avail: zero}
		is, err := Online(context.Background(), files, testOptions(t), nil, cloud)
		if err != nil {
			t.Fatal(err)
		}
		if len(cloud.availCalls) != 1 || cloud.availCalls[0][0] != "2026-07-01" {
			t.Errorf("asked %v, want from the business date", cloud.availCalls)
		}
		for _, i := range is {
			if strings.HasPrefix(i.Problem, "2026-06-30") {
				t.Errorf("night before the business date reported: %+v", i)
			}
		}
	})

	t.Run("pseudo room types", func(t *testing.T) {
		opt := testOptions(t)
		opt.Reservation.PseudoRoomTypes = []string{"SUAT"}
		cloud := &fakeCloud{businessDate: "2026-06-01", avail: zero}
		is, err := Online(context.Background(), files, opt, nil, cloud)
		if err != nil || len(is) != 0 || len(cloud.availCalls) != 0 {
			t.Errorf("pseudo rooms hold no inventory: %v %+v %v", err, is, cloud.availCalls)
		}
	})

	t.Run("done in the job store", func(t *testing.T) {
		ctx := context.Background()
		s, err := store.Open(filepath.Join(t.TempDir(), "store.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		for _, id := range []string{"1", "2"} {
			j, _ := s.Enqueue(ctx, store.EntityReservation, id, store.StepCreate, id+".xml", "h")
			j, _ = s.Begin(ctx, j)
			if _, err := s.Done(ctx, j, "CLOUD-"+id); err != nil {
				t.Fatal(err)
			}
		}
		cloud := &fakeCloud{businessDate: "2026-06-01", avail: zero}
		is, err := Online(ctx, files, testOptions(t), s, cloud)
		if err != nil || len(is) != 0 || len(cloud.availCalls) != 0 {
			t.Errorf("posted reservations already hold their rooms: %v %+v %v", err, is, cloud.availCalls)
		}
	})
}

func TestOnlineRoomTypeMissingInCloud(t *testing.T) {
	files := []string{booking(t, t.TempDir(), "1", "")}
	cloud := &fakeCloud{businessDate: "2026-06-01", avail: ohip.Availability{
		House: map[string]int{"2026-06-30": 9, "2026-07-01": 9}, RoomTypes: map[string]map[string]int{}}}
	is, err := Online(context.Background(), files, testOptions(t), nil, cloud)
	if err != nil {
		t.Fatal(err)
	}
	if len(is) != 2 || !strings.Contains(is[0].Problem, "reports no availability") {
		t.Errorf("want one finding per night for a room type the cloud does not report: %+v", is)
	}
}

func TestOnlineListsAtMostTenReservations(t *testing.T) {
	dir := t.TempDir()
	var files []string
	for _, id := range []string{"10", "11", "12", "13", "14", "15", "16", "17", "18", "19", "20", "21"} {
		files = append(files, booking(t, dir, id, ""))
	}
	cloud := &fakeCloud{businessDate: "2026-06-01", avail: ohip.Availability{
		House: map[string]int{"2026-06-30": 0, "2026-07-01": 99}, RoomTypes: map[string]map[string]int{"SUAT": {"2026-06-30": 99, "2026-07-01": 99}}}}
	is, err := Online(context.Background(), files, testOptions(t), nil, cloud)
	if err != nil {
		t.Fatal(err)
	}
	if len(is) != 1 || !strings.Contains(is[0].Problem, "(reservations 10, 11, 12, 13, 14, 15, 16, 17, 18, 19 and 2 more)") {
		t.Errorf("%+v", is)
	}
}

// TestOnlineBlockGrid: a block grid of the run counts against the house availability, as
// OPERA Cloud refuses the whole grid when one night does not fit; the finding names the block.
// A block whose grid is done in the store is not counted again.
func TestOnlineBlockGrid(t *testing.T) {
	ctx := context.Background()
	files := []string{filepath.Join(testdataDir, "samples", "block", "KEM080725X.xml")}
	nights := []string{"2025-07-08", "2025-07-09", "2025-07-10"}
	avail := ohip.Availability{House: map[string]int{}, RoomTypes: map[string]map[string]int{"DXAK": {}, "DXAT": {}}}
	for _, n := range nights {
		avail.House[n], avail.RoomTypes["DXAK"][n], avail.RoomTypes["DXAT"][n] = 200, 99, 99
	}
	avail.RoomTypes["DXAK"]["2025-07-09"] = 20
	cloud := &fakeCloud{businessDate: "2025-07-01", avail: avail}
	is, err := Online(ctx, files, testOptions(t), nil, cloud)
	if err != nil {
		t.Fatal(err)
	}
	if len(is) != 1 || is[0].Code != "DXAK" || !strings.HasPrefix(is[0].Problem, "2025-07-09: the run needs 26 room(s) of room type DXAK, the cloud has 20 available (block KEM080725X)") {
		t.Fatalf("want the DXAK night of the block: %+v", is)
	}

	st, err := store.Open(filepath.Join(t.TempDir(), "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	j, _ := st.Enqueue(ctx, store.EntityBlock, "KEM080725X", store.StepBlockGrid, files[0], "h")
	j, _ = st.Begin(ctx, j)
	if _, err := st.Done(ctx, j, "159101"); err != nil {
		t.Fatal(err)
	}
	if is, err := Online(ctx, files, testOptions(t), st, cloud); err != nil || len(is) != 0 {
		t.Errorf("grid done, still counted: %v %+v", err, is)
	}
}

// typedStatuses gives the block statuses OPERA's room status types (as PDXSIN's catalogue):
// no flow, so a block is created in INQ and moved in one hop.
const typedStatuses = `{"items": [
	{"code": "CXL", "description": "", "group": "Cancel"},
	{"code": "DEF", "description": "", "group": "DeductInv"},
	{"code": "INQ", "description": "", "group": "Inquiry"},
	{"code": "TEN", "description": "", "group": "NonDeductInv"}
], "list": "blockStatuses", "source": "cloud"}`

// blockCopy writes the sample block KEM080725X (DXAK: 26 rooms on 2025-07-09) under another
// code and V5 status.
func blockCopy(t *testing.T, dir, code, status string) string {
	t.Helper()
	b := readFile(t, filepath.Join(testdataDir, "samples", "block", "KEM080725X.xml"))
	b = strings.ReplaceAll(b, "KEM080725X", code)
	b = strings.Replace(b, "<mfBookingStatus>DEF<", "<mfBookingStatus>"+status+"<", 1)
	p := filepath.Join(dir, code+".xml")
	writeFile(t, p, b)
	return p
}

// TestOnlineBlockStatusTypes: only deducting blocks add up in the house demand. Two DEF grids
// of 26 need 52 DXAK rooms; two INQ or TEN grids are each checked alone against the 30
// available, and fit; a CXL block is not migrated and not counted. Without the status types
// (reference catalogue) every block counts, as before.
func TestOnlineBlockStatusTypes(t *testing.T) {
	ctx := context.Background()
	nights := []string{"2025-07-08", "2025-07-09", "2025-07-10"}
	avail := func(dxak int) ohip.Availability {
		a := ohip.Availability{House: map[string]int{}, RoomTypes: map[string]map[string]int{"DXAK": {}, "DXAT": {}}}
		for _, n := range nights {
			a.House[n], a.RoomTypes["DXAK"][n], a.RoomTypes["DXAT"][n] = 500, 99, 99
		}
		a.RoomTypes["DXAK"]["2025-07-09"] = dxak
		return a
	}
	typed := map[string]string{"blockStatuses.json": typedStatuses}
	for _, c := range []struct {
		name     string
		statuses []string
		lists    map[string]string
		dxak     int
		want     string // the one finding's start; "" = none
	}{
		{"DEF adds up", []string{"DEF", "DEF"}, typed, 30, "2025-07-09: the run needs 52 room(s) of room type DXAK, the cloud has 30 available (block A1, block A2)"},
		{"INQ alone fits", []string{"INQ", "INQ"}, typed, 30, ""},
		{"TEN alone fits", []string{"TEN", "TEN"}, typed, 30, ""},
		{"INQ alone too big", []string{"INQ"}, typed, 20, "2025-07-09: the grid of block A1 (status INQ, not deducting) needs 26 room(s) of room type DXAK, the cloud has 20 available"},
		{"CXL not counted", []string{"CXL"}, typed, 0, ""},
		{"no status types", []string{"INQ", "INQ"}, nil, 30, "2025-07-09: the run needs 52 room(s) of room type DXAK"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			var files []string
			for i, s := range c.statuses {
				files = append(files, blockCopy(t, dir, fmt.Sprintf("A%d", i+1), s))
			}
			cloud := &fakeCloud{businessDate: "2025-07-01", avail: avail(c.dxak)}
			is, err := Online(ctx, files, testOptionsWith(t, c.lists), nil, cloud)
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case c.want == "" && len(is) != 0:
				t.Errorf("want no finding: %+v", is)
			case c.want != "" && (len(is) != 1 || !strings.HasPrefix(is[0].Problem, c.want) || is[0].Code != "DXAK"):
				t.Errorf("want %q: %+v", c.want, is)
			}
		})
	}
}
