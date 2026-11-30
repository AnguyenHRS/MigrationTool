package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
	"oxi2ohip/internal/utility"
)

// stayCloud is a fake OPERA Cloud for the reservation utilities: each cloud reservation's stay,
// the PMSID of the reservations not in the job store, and the calls sent.
type stayCloud struct {
	mu        sync.Mutex
	stays     map[string]*ohip.ReservationStay
	pmsid     map[string][]string
	today     string
	calls     []string
	lose      bool // the check-in or cancel answer is lost (the change is made)
	refuse    bool // the check-in or cancel is refused (400)
	cancelNum string
}

func (c *stayCloud) FindReservations(_ context.Context, _, id string) ([]string, error) {
	return c.pmsid[id], nil
}

func (c *stayCloud) GetReservationStay(_ context.Context, id string) (ohip.ReservationStay, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.stays[id]
	if !ok {
		return ohip.ReservationStay{}, errors.New("not found")
	}
	return *s, nil
}

func (c *stayCloud) GetBusinessDate(context.Context) (string, error) { return c.today, nil }

func (c *stayCloud) AssignRoom(_ context.Context, id string, body []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, "room "+id+" "+string(body))
	c.stays[id].Room = "101"
	return nil
}

func (c *stayCloud) result(id, status string) error {
	if c.refuse {
		return &ohip.HTTPError{Op: "x", Status: 400, Detail: "refused"}
	}
	c.stays[id].Status = status
	if c.lose {
		return errors.New("timeout")
	}
	return nil
}

func (c *stayCloud) CheckIn(_ context.Context, id string, body []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, "checkin "+id+" "+string(body))
	return c.result(id, "InHouse")
}

func (c *stayCloud) CancelReservation(_ context.Context, id string, body []byte) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, "cancel "+id+" "+string(body))
	return c.cancelNum, c.result(id, "Cancelled")
}

// resActionMapping: V5 room 0101 -> cloud 101, V5 cancellation code 03 -> CXL.
func resActionMapping(t *testing.T) *mapping.Set {
	t.Helper()
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("RoomsMapping", `{"defaultValue":"","migrateAsIs":false,"collection":{"101":["0101"],"102":["0102"]}}`)
	write(mapping.CancellationReasonFile, `{"defaultValue":"","migrateAsIs":false,"collection":{"CXL":["03"]}}`)
	set, err := mapping.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// resActionEnvFor: V1 and V2 are migrated (C1, C2); V3 is in OPERA Cloud by PMSID only (C3).
func resActionEnvFor(t *testing.T, a Action, csv string, cloud *stayCloud) Env {
	t.Helper()
	st := openStore(t)
	migratedAs(t, st, store.EntityReservation, map[string]string{"V1": "C1", "V2": "C2"})
	if cloud.pmsid == nil {
		cloud.pmsid = map[string][]string{"V3": {"C3"}, "V9": {"C8", "C9"}}
	}
	return Env{
		Cloud: cloud, Store: st, Settings: config.Settings{Workers: 2}, File: "list.csv", HotelID: "HRSSG",
		Rows:     csvRows(t, a.Input(), csv),
		Resolver: transform.Resolver{Mapping: resActionMapping(t)},
	}
}

func problems(rows []utility.Result) string {
	var s []string
	for _, r := range rows {
		s = append(s, r.Problem)
	}
	return strings.Join(s, " | ")
}

// TestCheckInCheck: Ready from Reserved / Due in today with a room (the CSV's or the cloud's);
// In house = Done; not found, found twice, another arrival date, a room mismatch, no room at
// all, an unmapped room and a checked-out reservation are Errors; a repeated line is Ignore.
func TestCheckInCheck(t *testing.T) {
	cloud := &stayCloud{today: "2026-11-27", stays: map[string]*ohip.ReservationStay{
		"C1": {Status: "Reserved", Arrival: "2026-11-27"},             // 2: CSV room, assigned first
		"C2": {Status: "InHouse", Arrival: "2026-11-27", Room: "101"}, // 3: Done
		"C3": {Status: "DueIn", Arrival: "2026-11-27", Room: "102"},   // 4: by PMSID, cloud room
	}}
	a := ReservationCheckIn{}
	env := resActionEnvFor(t, a, "V5_CONFIRMATION_NO,ROOM\n"+
		"V1,0101\n"+ // 2
		"V2,\n"+ // 3
		"V3,\n"+ // 4
		"V4,\n"+ // 5: not in OPERA Cloud
		"V9,\n"+ // 6: two reservations by PMSID
		"V1,0101\n"+ // 7: repeated
		"V5,0999\n"+ // 8: unmapped room
		",0101\n", // 9: empty
		cloud)
	rows, err := a.Check(context.Background(), env)
	if err != nil {
		t.Fatal(err)
	}
	want := "2:Ready 3:Done 4:Ready 5:Error 6:Error 7:Ignore 8:Error 9:Error"
	if got := lineStatuses(rows); got != want {
		t.Fatalf("statuses = %s, want %s\n%s", got, want, problems(rows))
	}
	if rows[0].Room != "101" || rows[0].Reservation != "C1" || !strings.HasPrefix(rows[0].Target, "assign room") {
		t.Errorf("line 2 = %+v", rows[0])
	}
	if rows[2].Room != "102" || rows[2].Reservation != "C3" {
		t.Errorf("line 4 = %+v", rows[2])
	}
	if rows[6].Code != "0999" {
		t.Errorf("line 8 code = %q", rows[6].Code)
	}

	for _, c := range []struct {
		name string
		stay ohip.ReservationStay
		room string
		want string
	}{
		{"other day", ohip.ReservationStay{Status: "Reserved", Arrival: "2026-11-28", Room: "101"}, "", "arrives on 2026-11-28"},
		{"room mismatch", ohip.ReservationStay{Status: "Reserved", Arrival: "2026-11-27", Room: "102"}, "0101", "holds room 102"},
		{"no room", ohip.ReservationStay{Status: "Reserved", Arrival: "2026-11-27"}, "", "has no room"},
		{"checked out", ohip.ReservationStay{Status: "CheckedOut", Arrival: "2026-11-27", Room: "101"}, "", "is CheckedOut"},
	} {
		t.Run(c.name, func(t *testing.T) {
			stay := c.stay
			cloud := &stayCloud{today: "2026-11-27", stays: map[string]*ohip.ReservationStay{"C1": &stay}}
			env := resActionEnvFor(t, a, "CONFIRMATION_NO,ROOM\nV1,"+c.room+"\n", cloud)
			rows, err := a.Check(context.Background(), env)
			if err != nil {
				t.Fatal(err)
			}
			if rows[0].Status != utility.Error || !strings.Contains(rows[0].Problem, c.want) {
				t.Errorf("row = %+v, want Error with %q", rows[0], c.want)
			}
		})
	}
}

// TestCheckInPlanAndPost: the dry run plans the room assignment only for a reservation without
// one; the post assigns, checks in, reads back In house and records the job done; a second run
// finds it Done and sends nothing.
func TestCheckInPlanAndPost(t *testing.T) {
	cloud := &stayCloud{today: "2026-11-27", stays: map[string]*ohip.ReservationStay{
		"C1": {Status: "Reserved", Arrival: "2026-11-27"},
		"C3": {Status: "Reserved", Arrival: "2026-11-27", Room: "102"},
	}}
	a := ReservationCheckIn{}
	env := resActionEnvFor(t, a, "CONFIRMATION_NO,ROOM\nV1,0101\nV3,\n", cloud)
	ctx := context.Background()
	rows, err := a.Check(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	reqs, err := a.Plan(env, rows)
	if err != nil {
		t.Fatal(err)
	}
	var ops []string
	for _, r := range reqs {
		ops = append(ops, r.Operation+" "+r.Path)
	}
	want := "postRoomAssignment /fof/v1/hotels/HRSSG/reservations/C1/roomAssignments, postCheckIn /fof/v1/hotels/HRSSG/reservations/C1/checkIns, postCheckIn /fof/v1/hotels/HRSSG/reservations/C3/checkIns"
	if got := strings.Join(ops, ", "); got != want {
		t.Fatalf("plan = %s", got)
	}
	if !strings.Contains(string(reqs[1].Body), `"roomId":"101"`) || !strings.Contains(string(reqs[1].Body), `"ignoreWarnings":false`) {
		t.Errorf("check-in body = %s", reqs[1].Body)
	}

	sum, err := a.Post(ctx, env, rows)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Changed != 2 || sum.Failed != 0 || len(cloud.calls) != 3 {
		t.Fatalf("summary %+v, calls %v, %s", sum, cloud.calls, problems(rows))
	}
	for _, v5 := range []string{"V1", "V3"} {
		j, ok, err := env.Store.Get(ctx, store.EntityReservation, v5, store.StepCheckIn)
		if err != nil || !ok || j.Status != store.Done {
			t.Errorf("%s job = %+v %v %v", v5, j, ok, err)
		}
	}
	rows, err = a.Check(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	if got := lineStatuses(rows); got != "2:Done 3:Done" {
		t.Errorf("second check = %s", got)
	}
}

// TestCheckInForceAssignRoom (phase 46a): with forceAssignRoom on, the check says
// "force-assign", the dry run and the post send the force body (every override flag, the
// reservation in reservationIdList) and the checked-in line carries the warning.
func TestCheckInForceAssignRoom(t *testing.T) {
	cloud := &stayCloud{today: "2026-11-27", stays: map[string]*ohip.ReservationStay{
		"C1": {Status: "Reserved", Arrival: "2026-11-27"},
	}}
	a := ReservationCheckIn{}
	env := resActionEnvFor(t, a, "CONFIRMATION_NO,ROOM\nV1,0101\n", cloud)
	env.Settings.ForceAssignRoom = true
	ctx := context.Background()
	rows, err := a.Check(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	if rows[0].Status != utility.Ready || rows[0].Target != "force-assign room 101, check in" {
		t.Fatalf("row = %+v", rows[0])
	}
	reqs, err := a.Plan(env, rows)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"dirtyRoom":true`, `"includeDepartureRooms":true`, `"reservationIdList":[{"id":"C1","type":"Reservation"}]`} {
		if !strings.Contains(string(reqs[0].Body), want) {
			t.Errorf("planned room body lacks %s: %s", want, reqs[0].Body)
		}
	}
	if _, err := a.Post(ctx, env, rows); err != nil {
		t.Fatal(err)
	}
	if len(cloud.calls) != 2 || !strings.Contains(cloud.calls[0], `"holdRoom":true`) {
		t.Fatalf("calls = %v", cloud.calls)
	}
	if rows[0].Status != utility.Changed || rows[0].Severity != "warning" || !strings.Contains(rows[0].Problem, "forceAssignRoom on") {
		t.Errorf("row = %+v", rows[0])
	}
}

// TestCheckInLostAnswer: a lost answer leaves the job inflight and the line Failed; the next check
// reads In house and the post closes the job without a second call. A refusal fails the job.
func TestCheckInLostAnswer(t *testing.T) {
	cloud := &stayCloud{today: "2026-11-27", lose: true, stays: map[string]*ohip.ReservationStay{
		"C1": {Status: "Reserved", Arrival: "2026-11-27", Room: "101"},
		"C2": {Status: "Reserved", Arrival: "2026-11-27", Room: "102"},
	}}
	a := ReservationCheckIn{}
	env := resActionEnvFor(t, a, "CONFIRMATION_NO\nV1\n", cloud)
	ctx := context.Background()
	rows, _ := a.Check(ctx, env)
	if _, err := a.Post(ctx, env, rows); err != nil {
		t.Fatal(err)
	}
	if rows[0].Status != utility.Failed {
		t.Fatalf("row = %+v", rows[0])
	}
	if j, _, _ := env.Store.Get(ctx, store.EntityReservation, "V1", store.StepCheckIn); j.Status != store.Inflight {
		t.Fatalf("job = %+v", j)
	}
	rows, _ = a.Check(ctx, env)
	if _, err := a.Post(ctx, env, rows); err != nil {
		t.Fatal(err)
	}
	if j, _, _ := env.Store.Get(ctx, store.EntityReservation, "V1", store.StepCheckIn); j.Status != store.Done || len(cloud.calls) != 1 {
		t.Fatalf("job = %+v, calls %v", j, cloud.calls)
	}

	cloud.lose, cloud.refuse = false, true
	env.Rows = csvRows(t, a.Input(), "CONFIRMATION_NO\nV2\n")
	rows, _ = a.Check(ctx, env)
	if _, err := a.Post(ctx, env, rows); err != nil {
		t.Fatal(err)
	}
	if j, _, _ := env.Store.Get(ctx, store.EntityReservation, "V2", store.StepCheckIn); rows[0].Status != utility.Failed || j.Status != store.Failed {
		t.Fatalf("refused: row %+v, job %+v", rows[0], j)
	}
}

// TestCancelCheckPlanPost: the reason through CancellationReasonCodesMapping (empty or unmapped =
// Error); Cancelled = Done; in house = Error; the body carries the reason, comment and V5 number;
// the post reads back Cancelled and keeps the cancellation number as the job's ID.
func TestCancelCheckPlanPost(t *testing.T) {
	cloud := &stayCloud{cancelNum: "512140", stays: map[string]*ohip.ReservationStay{
		"C1": {Status: "Reserved"},
		"C2": {Status: "Cancelled"},
		"C3": {Status: "InHouse"},
	}}
	a := ReservationCancel{}
	env := resActionEnvFor(t, a, "CONFIRMATION_NO,CANCELLATION_CODE,CANCELLATION_COMMENT,CANCELLATION_NO\n"+
		"V1,03,Guest called,4711\n"+ // 2: Ready
		"V2,03,,\n"+ // 3: Done
		"V3,03,,\n"+ // 4: in house
		"V4,99,,\n"+ // 5: unmapped
		"V5,,,\n", // 6: no reason
		cloud)
	ctx := context.Background()
	rows, err := a.Check(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	if got := lineStatuses(rows); got != "2:Ready 3:Done 4:Error 5:Error 6:Error" {
		t.Fatalf("statuses = %s\n%s", got, problems(rows))
	}
	reqs, err := a.Plan(env, rows)
	if err != nil {
		t.Fatal(err)
	}
	body := string(reqs[0].Body)
	if len(reqs) != 1 || reqs[0].Path != "/rsv/v1/hotels/HRSSG/reservations/C1/cancellations" ||
		!strings.Contains(body, `"code":"CXL"`) || !strings.Contains(body, `"description":"Guest called"`) || !strings.Contains(body, `"externalCancellationId":"4711"`) {
		t.Fatalf("plan = %+v %s", reqs, body)
	}
	sum, err := a.Post(ctx, env, rows)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Changed != 1 || len(cloud.calls) != 1 {
		t.Fatalf("summary %+v, calls %v", sum, cloud.calls)
	}
	j, _, _ := env.Store.Get(ctx, store.EntityReservation, "V1", store.StepCancel)
	if j.Status != store.Done || j.DstID != "512140" {
		t.Errorf("job = %+v", j)
	}
}

// TestReservationActionsListed: both are on the reservation screen, read a file and keep their
// template's required columns.
func TestReservationActionsListed(t *testing.T) {
	for _, name := range []string{"reservation-checkin", "reservation-cancel", "reservation-share"} {
		a, ok := Lookup(name)
		if !ok {
			t.Fatalf("%s not registered", name)
		}
		if s, ok := a.(Screened); !ok || s.Screen() != ReservationScreen {
			t.Errorf("%s screen", name)
		}
		if tp, ok := a.(Templated); !ok || tp.Group() != "" {
			t.Errorf("%s must be templated without group", name)
		}
		if in := a.Input(); !in.File || in.RequiredColumns()[0] != "CONFIRMATION_NO" {
			t.Errorf("%s input = %+v", name, in)
		}
	}
	if in := (ReservationCancel{}).Input(); strings.Join(in.RequiredColumns(), ",") != "CONFIRMATION_NO,CANCELLATION_REASON" {
		t.Errorf("cancel required = %v", in.RequiredColumns())
	}
}
