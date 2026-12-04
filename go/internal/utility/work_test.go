package utility

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"oxi2ohip/internal/ohip"
)

// Phase 55b: the utilities post without reading back, with workers, the lines of one account,
// reservation or room one after another; a locked answer is tried again; a failed line or an
// unreadable record never stops the others.

// recorder logs the calls a post makes ("R" read, "W" write) and notices two writes on one
// record (account, reservation, room) at the same time.
type recorder struct {
	mu      sync.Mutex
	log     []string
	busy    map[string]bool
	overlap []string
	maxBusy int
	// meet: a write waits (up to 2 s) until two records are written at once, so a test of
	// workers sees them together whatever the machine's load; once seen, no write waits.
	meet bool
}

func (c *recorder) read(what string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.log = append(c.log, "R "+what)
}

// write runs a write on the records keys, held for a moment so that a second write on one of
// them at once would be seen.
func (c *recorder) write(keys []string, w func() error) error {
	c.mu.Lock()
	c.log = append(c.log, "W "+strings.Join(keys, ","))
	if c.busy == nil {
		c.busy = map[string]bool{}
	}
	for _, k := range keys {
		if c.busy[k] {
			c.overlap = append(c.overlap, k)
		}
		c.busy[k] = true
	}
	c.maxBusy = max(c.maxBusy, len(c.busy))
	c.mu.Unlock()
	for end := time.Now().Add(2 * time.Second); c.meet && time.Now().Before(end); time.Sleep(time.Millisecond) {
		c.mu.Lock()
		met := c.maxBusy >= 2
		c.mu.Unlock()
		if met {
			break
		}
	}
	time.Sleep(2 * time.Millisecond)
	err := w()
	c.mu.Lock()
	for _, k := range keys {
		delete(c.busy, k)
	}
	c.mu.Unlock()
	return err
}

// reset forgets the calls so far (the check's reads).
func (c *recorder) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.log, c.overlap, c.maxBusy = nil, nil, 0
}

// readsAfterWrite are the reads logged after the first write.
func (c *recorder) readsAfterWrite() []string {
	var out []string
	wrote := false
	for _, l := range c.log {
		wrote = wrote || strings.HasPrefix(l, "W ")
		if wrote && strings.HasPrefix(l, "R ") {
			out = append(out, l)
		}
	}
	return out
}

func (c *recorder) count(prefix string) int {
	n := 0
	for _, l := range c.log {
		if strings.HasPrefix(l, prefix) {
			n++
		}
	}
	return n
}

// recAR is fakeAR with its calls recorded; lockedFor answers a POST "locked" that many times,
// refuseRef refuses the POST of one reference, failRead fails the old-balance read of an account.
type recAR struct {
	*fakeAR
	rec       recorder
	lockedFor int
	refuseRef string
	failRead  string
}

func (f *recAR) FindARAccounts(ctx context.Context, no string) ([]ohip.ARAccount, error) {
	f.rec.read("getAccounts " + no)
	return f.fakeAR.FindARAccounts(ctx, no)
}

func (f *recAR) ARPostings(ctx context.Context, id string) ([]ohip.ARPosting, error) {
	f.rec.read("ARPostings " + id)
	if id == f.failRead {
		return nil, errors.New("getInvoices: HTTP 503")
	}
	return f.fakeAR.ARPostings(ctx, id)
}

func (f *recAR) PostOldBalance(ctx context.Context, body []byte) error {
	var b struct {
		OldBalances []struct {
			AccountID struct{ AccountID struct{ ID string } }
			Posting   struct{ PostingReference string }
		}
	}
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	ob := b.OldBalances[0]
	return f.rec.write([]string{ob.AccountID.AccountID.ID}, func() error {
		f.fakeAR.mu.Lock()
		locked := f.lockedFor > 0
		if locked {
			f.lockedFor--
		}
		f.fakeAR.mu.Unlock()
		switch {
		case locked:
			return &ohip.HTTPError{Op: "postAROldBalances", Status: 400, Detail: "OPERAWS-GEN01292 This reservation is being changed by user H."}
		case ob.Posting.PostingReference == f.refuseRef:
			return &ohip.HTTPError{Op: "postAROldBalances", Status: 400, Detail: "bad folio"}
		}
		return f.fakeAR.PostOldBalance(ctx, body)
	})
}

func noLockWait(t *testing.T) {
	old := lockDelays
	lockDelays = []time.Duration{0, 0}
	t.Cleanup(func() { lockDelays = old })
}

// arLedger checks and posts AR lines with workers on a fresh store; the recorder holds the post's
// calls only.
func arLedger(t *testing.T, cloud *recAR, workers int, lines ...string) ([]ARRow, Summary) {
	t.Helper()
	ctx := context.Background()
	st := openStore(t)
	in := arInput(st)
	in.Workers = workers
	rows, err := CheckARLedger(ctx, arRows(t, lines...), in, cloud)
	if err != nil {
		t.Fatal(err)
	}
	cloud.rec.reset()
	sum, err := PostARLedger(ctx, cloud, st, "H", 24, workers, "AR_Ledger.csv", "h1", rows)
	if err != nil {
		t.Fatal(err)
	}
	return rows, sum
}

func newRecAR(accounts ...string) *recAR {
	f := &fakeAR{accounts: map[string][]ohip.ARAccount{}, postings: map[string][]ohip.ARPosting{}}
	for i, no := range accounts {
		f.accounts[no] = []ohip.ARAccount{arAcc(fmt.Sprint(i+1), no)}
	}
	return &recAR{fakeAR: f}
}

// arLines are n invoices on each account.
func arLines(n int, accounts ...string) []string {
	var out []string
	for _, no := range accounts {
		for i := 0; i < n; i++ {
			out = append(out, fmt.Sprintf("X,%s,N,2026-08-12,%s-%d,500,%d,SGD,%d", no, no, i, 10+i, 10+i))
		}
	}
	return out
}

// TestARGuardOneReadFivePosts: five lines on one account = one account lookup, one old-balance
// read (the guard, in the check) and five POSTs with no read after them (the UAT acceptance shape).
func TestARGuardOneReadFivePosts(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	cloud := newRecAR("CO1")
	in := arInput(st)
	in.Workers = 4
	rows, err := CheckARLedger(ctx, arRows(t, arLines(5, "CO1")...), in, cloud)
	if err != nil {
		t.Fatal(err)
	}
	sum, err := PostARLedger(ctx, cloud, st, "H", 24, 4, "AR_Ledger.csv", "h1", rows)
	if err != nil {
		t.Fatal(err)
	}
	if cloud.rec.count("R getAccounts") != 1 || cloud.rec.count("R ARPostings") != 1 || cloud.rec.count("W ") != 5 || sum != (Summary{Changed: 5}) {
		t.Errorf("calls %v summary %+v", cloud.rec.log, sum)
	}
	if r := cloud.rec.readsAfterWrite(); len(r) != 0 {
		t.Errorf("reads after a write: %v", r)
	}
	if len(cloud.rec.overlap) != 0 {
		t.Errorf("two POSTs on one account at once: %v", cloud.rec.overlap)
	}
}

// TestARWorkers: workers 4 give the same lines, summary and POSTs as workers 1; the accounts
// run at once, the lines of one account never; no read in the post.
func TestARWorkers(t *testing.T) {
	accounts := []string{"CO1", "CO2", "CO3", "CO4", "CO5", "CO6"}
	one := newRecAR(accounts...)
	rows1, sum1 := arLedger(t, one, 1, arLines(3, accounts...)...)
	four := newRecAR(accounts...)
	four.rec.meet = true
	rows4, sum4 := arLedger(t, four, 4, arLines(3, accounts...)...)
	sameJSON(t, "rows", rows1, rows4)
	if sum1 != sum4 || sum1 != (Summary{Changed: 18}) {
		t.Errorf("summary 1 worker %+v, 4 workers %+v", sum1, sum4)
	}
	if a, b := sorted(one.fakeAR.posts), sorted(four.fakeAR.posts); a != b {
		t.Errorf("posts\n%s\n%s", a, b)
	}
	if len(four.rec.overlap) != 0 || four.rec.maxBusy < 2 {
		t.Errorf("overlap %v, accounts at once %d", four.rec.overlap, four.rec.maxBusy)
	}
	if r := four.rec.readsAfterWrite(); len(r) != 0 || four.rec.count("R ") != 0 {
		t.Errorf("reads in the post: %v", four.rec.log)
	}
}

// TestARLockedRetried: a locked answer is sent again after a pause: locked once = Changed after
// two POSTs; locked every time = Failed after three (5 s and 20 s in a run).
func TestARLockedRetried(t *testing.T) {
	noLockWait(t)
	cloud := newRecAR("CO1")
	cloud.lockedFor = 1
	if rows, sum := arLedger(t, cloud, 1, arLines(1, "CO1")...); sum != (Summary{Changed: 1}) || cloud.rec.count("W ") != 2 {
		t.Errorf("locked once: %+v %+v calls %v", sum, rows[0], cloud.rec.log)
	}
	cloud = newRecAR("CO1")
	cloud.lockedFor = 99
	rows, sum := arLedger(t, cloud, 1, arLines(1, "CO1")...)
	if sum != (Summary{Failed: 1}) || cloud.rec.count("W ") != 3 || !strings.Contains(rows[0].Problem, "GEN01292") {
		t.Errorf("always locked: %+v %+v calls %v", sum, rows[0], cloud.rec.log)
	}
}

// TestARNoStop: a refused line fails alone, the next line of its account is still sent; an
// account whose old balances cannot be read makes its lines errors, the other account goes on.
func TestARNoStop(t *testing.T) {
	cloud := newRecAR("CO1", "CO2")
	cloud.refuseRef = "MIG-AR CO1-0"
	cloud.failRead = "2" // CO2's cloud ID
	rows, sum := arLedger(t, cloud, 2, arLines(2, "CO1", "CO2")...)
	if sum != (Summary{Changed: 1, Failed: 1, Invalid: 2}) {
		t.Errorf("summary %+v", sum)
	}
	if rows[0].Status != Failed || rows[1].Status != Changed {
		t.Errorf("CO1 lines %+v / %+v", rows[0], rows[1])
	}
	for _, r := range rows[2:] {
		if r.Status != Error || !strings.Contains(r.Problem, "could not read OPERA Cloud") || !strings.Contains(r.Problem, "next run") {
			t.Errorf("CO2 line %+v", r)
		}
	}
}

// recDeposits is fakeDeposits with its calls recorded.
type recDeposits struct {
	*fakeDeposits
	rec recorder
}

func (f *recDeposits) FindReservations(ctx context.Context, sys, id string) ([]string, error) {
	f.rec.read("find " + id)
	return f.fakeDeposits.FindReservations(ctx, sys, id)
}

func (f *recDeposits) DepositState(ctx context.Context, id string) (ohip.Deposit, error) {
	f.rec.read("deposit " + id)
	return f.fakeDeposits.DepositState(ctx, id)
}

func (f *recDeposits) PostDeposit(ctx context.Context, id string, body []byte) error {
	return f.rec.write([]string{id}, func() error { return f.fakeDeposits.PostDeposit(ctx, id, body) })
}

// TestDepositWorkers: workers 4 = workers 1; two V5 reservations on one cloud reservation are
// never posted at once; no read in the post.
func TestDepositWorkers(t *testing.T) {
	run := func(workers int) ([]DepositRow, Summary, *recDeposits) {
		ctx := context.Background()
		st := openStore(t)
		cloud := &recDeposits{fakeDeposits: &fakeDeposits{byPMS: map[string][]string{}, paid: map[string]float64{}}}
		cloud.rec.meet = workers > 1
		var lines []string
		for i := 1; i <= 12; i++ {
			cloud.byPMS[fmt.Sprint(i)] = []string{fmt.Sprint(900 + (i+1)/2)} // two V5 lines per cloud reservation
			lines = append(lines, fmt.Sprintf("H,%d,01-DEC-25,C%d,BTN,%d,,CS", i, i, 10*i))
		}
		in := depositInput(t, st)
		in.Workers = workers
		rows, err := CheckDeposits(ctx, depositRows(t, lines...), in, cloud)
		if err != nil {
			t.Fatal(err)
		}
		cloud.rec.reset()
		sum, err := PostDeposits(ctx, cloud, st, "H", 7, workers, "Deposit_Ledger.csv", "h1", rows)
		if err != nil {
			t.Fatal(err)
		}
		return rows, sum, cloud
	}
	rows1, sum1, one := run(1)
	rows4, sum4, four := run(4)
	sameJSON(t, "rows", rows1, rows4)
	if sum1 != sum4 || sum1 != (Summary{Changed: 12}) || sorted(one.posts) != sorted(four.posts) {
		t.Errorf("summary %+v / %+v posts %v / %v", sum1, sum4, one.posts, four.posts)
	}
	if len(four.rec.overlap) != 0 || four.rec.maxBusy < 2 || four.rec.count("R ") != 0 {
		t.Errorf("overlap %v, at once %d, calls %v", four.rec.overlap, four.rec.maxBusy, four.rec.log)
	}
}

// recGuest is fakeGuest with its calls recorded.
type recGuest struct {
	*fakeGuest
	rec recorder
}

func (f *recGuest) FindReservations(ctx context.Context, sys, id string) ([]string, error) {
	f.rec.read("find " + id)
	return f.fakeGuest.FindReservations(ctx, sys, id)
}
func (f *recGuest) InHouseInRoom(ctx context.Context, room string) ([]string, error) {
	f.rec.read("room " + room)
	return f.fakeGuest.InHouseInRoom(ctx, room)
}
func (f *recGuest) GetReservationStay(ctx context.Context, id string) (ohip.ReservationStay, error) {
	f.rec.read("stay " + id)
	return f.fakeGuest.GetReservationStay(ctx, id)
}
func (f *recGuest) DepositState(ctx context.Context, id string) (ohip.Deposit, error) {
	f.rec.read("deposit " + id)
	return f.fakeGuest.DepositState(ctx, id)
}
func (f *recGuest) GuestPostings(ctx context.Context, id, prefix string) ([]ohip.Posting, error) {
	f.rec.read("postings " + id)
	return f.fakeGuest.GuestPostings(ctx, id, prefix)
}
func (f *recGuest) PostCharge(ctx context.Context, id string, body []byte) error {
	return f.rec.write([]string{id}, func() error { return f.fakeGuest.PostCharge(ctx, id, body) })
}

// TestGuestWorkers: workers 4 = workers 1; the windows of one reservation are never posted at
// once; each reservation read once in the check; no read in the post.
func TestGuestWorkers(t *testing.T) {
	run := func(workers int) ([]GuestRow, Summary, *recGuest) {
		ctx := context.Background()
		st := openStore(t)
		cloud := &recGuest{fakeGuest: &fakeGuest{byRoom: map[string][]string{}, status: map[string]string{}, postings: map[string][]ohip.Posting{}}}
		cloud.rec.meet = workers > 1
		var lines []string
		for i := 1; i <= 5; i++ {
			room, id := fmt.Sprintf("010%d", i), fmt.Sprint(905150+i)
			cloud.byRoom[room], cloud.status[id] = []string{id}, "InHouse"
			lines = append(lines, fmt.Sprintf("G%d,SGD,%d,1,%s", i, 10*i, room), fmt.Sprintf("G%d,SGD,-%d,2,%s", i, i, room))
		}
		in := guestInput(st)
		in.Workers = workers
		rows, err := CheckGuestLedger(ctx, guestRows(t, "CONFIRMATION_NO,CURRENCY,GUEST_BALANCE,FOLIO_VIEW,ROOM", lines...), in, cloud)
		if err != nil {
			t.Fatal(err)
		}
		if n := cloud.rec.count("R postings"); n != 5 {
			t.Errorf("check read the postings %d times, want once per reservation (5)", n)
		}
		cloud.rec.reset()
		sum, err := PostGuestLedger(ctx, cloud, st, "H", in.PostingSetup, workers, "Guest_Ledger.csv", "h1", rows)
		if err != nil {
			t.Fatal(err)
		}
		return rows, sum, cloud
	}
	rows1, sum1, one := run(1)
	rows4, sum4, four := run(4)
	sameJSON(t, "rows", rows1, rows4)
	if sum1 != sum4 || sum1 != (Summary{Changed: 10}) || sorted(one.posts) != sorted(four.posts) {
		t.Errorf("summary %+v / %+v posts %v / %v", sum1, sum4, one.posts, four.posts)
	}
	if len(four.rec.overlap) != 0 || four.rec.maxBusy < 2 || four.rec.count("R ") != 0 {
		t.Errorf("overlap %v, at once %d, calls %v", four.rec.overlap, four.rec.maxBusy, four.rec.log)
	}
}

// recOOO is fakeOOO's write with its calls recorded; its interface has no read (no read-back).
type recOOO struct {
	*fakeOOO
	rec recorder
}

func (f *recOOO) SetOutOfOrder(ctx context.Context, kind string, body []byte) error {
	var b struct {
		Criteria struct{ RoomRangeList struct{ RoomIDs []string } }
	}
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	return f.rec.write(b.Criteria.RoomRangeList.RoomIDs, func() error {
		f.fakeOOO.mu.Lock()
		defer f.fakeOOO.mu.Unlock()
		return f.fakeOOO.SetOutOfOrder(ctx, kind, body)
	})
}

// TestOutOfOrderWorkers: workers 4 = workers 1; calls that share a room (0101 in December and
// January) never run at once, the others do.
func TestOutOfOrderWorkers(t *testing.T) {
	lines := []string{
		`H,0101,RR,2025-12-01,2025-12-03,OO,DI,,`, `H,0102,RR,2025-12-01,2025-12-03,OO,DI,,`,
		`H,0101,RR,2026-01-05,2026-01-06,OO,CL,,`, `H,0103,RR,2025-12-05,2025-12-06,OS,CL,,`,
		`H,0104,OT,2025-12-07,2025-12-08,OO,DI,,`, `H,0105,RR,2025-12-09,2025-12-10,OS,DI,,`,
	}
	run := func(workers int) ([]OOORow, Summary, *recOOO) {
		st := openStore(t)
		rows, err := CheckOutOfOrder(oooRows(t, lines...), oooInput(t))
		if err != nil {
			t.Fatal(err)
		}
		cloud := &recOOO{fakeOOO: &fakeOOO{}}
		cloud.rec.meet = workers > 1
		sum, err := PostOutOfOrder(context.Background(), cloud, st, workers, "OO_OS.csv", "h1", rows)
		if err != nil {
			t.Fatal(err)
		}
		return rows, sum, cloud
	}
	rows1, sum1, one := run(1)
	rows4, sum4, four := run(4)
	sameJSON(t, "rows", rows1, rows4)
	if sum1 != sum4 || sum1 != (Summary{Changed: 6}) || sorted(one.posts) != sorted(four.posts) {
		t.Errorf("summary %+v / %+v posts %v / %v", sum1, sum4, one.posts, four.posts)
	}
	if len(four.rec.overlap) != 0 || four.rec.maxBusy < 2 {
		t.Errorf("overlap %v, rooms at once %d", four.rec.overlap, four.rec.maxBusy)
	}
}

// TestCallsByRoom: calls joined by a shared room (also through a third call) form one group,
// in plan order.
func TestCallsByRoom(t *testing.T) {
	calls := []OOOCall{{Rooms: []string{"1", "2"}}, {Rooms: []string{"3"}}, {Rooms: []string{"4", "2"}}, {Rooms: []string{"5", "4"}}, {Rooms: []string{"6"}}}
	if got := fmt.Sprint(callsByRoom(calls)); got != "[[0 2 3] [1] [4]]" {
		t.Errorf("groups %s", got)
	}
}

// recHK is fakeHK's write with its calls recorded; its interface has no read (no read-back).
type recHK struct {
	*fakeHK
	rec recorder
	mu  sync.Mutex
}

func (f *recHK) SetRoomStatus(ctx context.Context, rooms []string, status string) error {
	return f.rec.write(rooms, func() error {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.fakeHK.SetRoomStatus(ctx, rooms, status)
	})
}

// TestRoomStatusWorkers: workers 4 = workers 1; the statuses' calls run at once.
func TestRoomStatusWorkers(t *testing.T) {
	csv := "RESORT,ROOM,ROOM_STATUS\nH,0101,DI\nH,0102,CL\nH,0103,IP\nH,0104,PU\nH,0105,DI\n"
	run := func(workers int) ([]Result, Summary, *recHK) {
		cloud := &recHK{fakeHK: &fakeHK{rooms: map[string]ohip.RoomHK{
			"0101": {Status: "Clean"}, "0102": {Status: "Dirty"}, "0103": {Status: "Dirty"}, "0104": {Status: "Dirty"}, "0105": {Status: "Clean"},
		}}}
		cloud.rec.meet = workers > 1
		st := openStore(t)
		rs, err := CheckRoomStatus(rows(t, csv), nil, mustRooms(t, cloud.fakeHK), earlierFrom(st))
		if err != nil {
			t.Fatal(err)
		}
		sum, err := PostRoomStatus(context.Background(), cloud, st, workers, "rs.csv", "h1", rs)
		if err != nil {
			t.Fatal(err)
		}
		return rs, sum, cloud
	}
	rs1, sum1, one := run(1)
	rs4, sum4, four := run(4)
	sameJSON(t, "rows", rs1, rs4)
	if sum1 != sum4 || sum1 != (Summary{Changed: 5}) || sorted(one.puts) != sorted(four.puts) {
		t.Errorf("summary %+v / %+v puts %v / %v", sum1, sum4, one.puts, four.puts)
	}
	if len(four.rec.overlap) != 0 || four.rec.maxBusy < 2 {
		t.Errorf("overlap %v, rooms at once %d", four.rec.overlap, four.rec.maxBusy)
	}
}

// TestRunGroupsStoreErrorStops: a task's error (the job store's) stops handing out work and is
// returned; the items of its group after it are not run.
func TestRunGroupsStoreErrorStops(t *testing.T) {
	var ran []int
	err := runGroups(context.Background(), 1, [][]int{{0, 1}, {2}}, func(i int) error {
		ran = append(ran, i)
		if i == 0 {
			return errors.New("store: disk full")
		}
		return nil
	})
	if err == nil || fmt.Sprint(ran) != "[0]" {
		t.Errorf("err %v ran %v", err, ran)
	}
}

func sameJSON(t *testing.T, what string, a, b any) {
	t.Helper()
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	if string(ja) != string(jb) {
		t.Errorf("%s differ with workers:\n%s\n%s", what, ja, jb)
	}
}

func sorted(s []string) string {
	c := append([]string(nil), s...)
	sort.Strings(c)
	return strings.Join(c, "\n")
}
