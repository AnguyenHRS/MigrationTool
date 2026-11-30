package update

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/utility"
)

// shareFake adds shares to stayCloud: group names each shared reservation's main leg (a main
// leg names itself); the room assigned is the one in the body.
type shareFake struct {
	*stayCloud
	group        map[string]string
	loseCombine  bool
	refuseRemote bool
}

func (c *shareFake) ReservationShares(_ context.Context, id string) ([]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	g, ok := c.group[id]
	if !ok {
		return nil, nil
	}
	var out []string
	for other, og := range c.group {
		if other != id && og == g {
			out = append(out, other)
		}
	}
	return out, nil
}

func (c *shareFake) CombineShares(_ context.Context, main string, body []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	var req struct {
		Criteria struct {
			ExistingReservationID struct{ ID string } `json:"existingReservationId"`
		} `json:"criteria"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return err
	}
	join := req.Criteria.ExistingReservationID.ID
	c.calls = append(c.calls, "combine "+join+" to "+main)
	if c.refuseRemote {
		return &ohip.HTTPError{Op: "x", Status: 400, Detail: "refused"}
	}
	g, ok := c.group[main]
	if !ok {
		g = main
		c.group[main] = main
	}
	c.group[join] = g
	if c.loseCombine {
		return errors.New("timeout")
	}
	return nil
}

func (c *shareFake) AssignRoom(_ context.Context, id string, body []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, "room "+id)
	c.stays[id].Room = c.roomOf(body)
	return nil
}

// roomOf finds the roomId anywhere in an assignment body.
func (c *shareFake) roomOf(body []byte) string {
	s := string(body)
	i := strings.Index(s, `"roomId":"`)
	if i < 0 {
		return ""
	}
	s = s[i+len(`"roomId":"`):]
	return s[:strings.IndexByte(s, '"')]
}

// shareEnv: V1..V13 are migrated as C1..C13; V0 is nowhere.
func shareEnv(t *testing.T, csv string, cloud *shareFake) Env {
	t.Helper()
	a := ReservationShare{}
	env := resActionEnvFor(t, a, csv, cloud.stayCloud)
	env.Cloud = cloud
	pairs := map[string]string{}
	for _, n := range []string{"4", "5", "6", "7", "10", "11", "12", "13"} {
		pairs["V"+n] = "C" + n
	}
	migratedAs(t, env.Store, store.EntityReservation, pairs)
	return env
}

func newShareFake(stays map[string]*ohip.ReservationStay, group map[string]string) *shareFake {
	if group == nil {
		group = map[string]string{}
	}
	return &shareFake{stayCloud: &stayCloud{stays: stays}, group: group}
}

// TestShareCheck: Ready for two legs of one main leg (the room is the main leg's); Done when
// already shared in the same room; a leg shared with another reservation, not found, a room
// conflict, a checked-out main leg, the reservation itself and an empty main leg are Errors; a
// repeated line is Ignore. A pair V5 does not share carries the warning.
func TestShareCheck(t *testing.T) {
	cloud := newShareFake(map[string]*ohip.ReservationStay{
		"C1":  {Status: "Reserved", Room: "101"},
		"C2":  {Status: "Reserved"},
		"C3":  {Status: "DueIn"},
		"C4":  {Status: "Reserved", Room: "102"},
		"C5":  {Status: "Reserved", Room: "102"},
		"C6":  {Status: "Reserved"},
		"C7":  {Status: "Reserved"},
		"C10": {Status: "Reserved", Room: "103"},
		"C11": {Status: "Reserved", Room: "104"},
		"C12": {Status: "Reserved"},
		"C13": {Status: "CheckedOut"},
	}, map[string]string{"C4": "C5", "C5": "C5", "C6": "C7", "C7": "C7"})
	env := shareEnv(t, "CONFIRMATION_NO,MAIN_CONFIRMATION_NO\n"+
		"V2,V1\n"+ // 2: Ready
		"V3,V1\n"+ // 3: Ready, same main leg
		"V4,V5\n"+ // 4: Done
		"V6,V1\n"+ // 5: shares with C7
		"V0,V1\n"+ // 6: not in OPERA Cloud
		"V2,V1\n"+ // 7: repeated
		"V1,V1\n"+ // 8: itself
		"V11,\n"+ // 9: no main leg
		"V10,V11\n"+ // 10: two rooms
		"V12,V13\n", // 11: main leg checked out
		cloud)
	if err := env.Store.SetShareLeg(context.Background(), "V2", []string{"V1"}, false); err != nil {
		t.Fatal(err)
	}
	rows, err := ReservationShare{}.Check(context.Background(), env)
	if err != nil {
		t.Fatal(err)
	}
	want := "2:Ready 3:Ready 4:Done 5:Error 6:Error 7:Ignore 8:Error 9:Error 10:Error 11:Error"
	if got := lineStatuses(rows); got != want {
		t.Fatalf("statuses = %s, want %s\n%s", got, want, problems(rows))
	}
	if r := rows[0]; r.Reservation != "C2" || r.Cloud != "C1" || r.Room != "101" || r.Target != "join C2 to C1, room 101" || r.Severity != "" {
		t.Errorf("line 2 = %+v", r)
	}
	if r := rows[1]; r.Severity != "warning" || !strings.Contains(r.Problem, "V5 does not share V3 with V1") {
		t.Errorf("line 3 = %+v", r)
	}
	for i, frag := range map[int]string{3: "shares with C7", 8: "holds room 103", 9: "is CheckedOut", 6: "names the reservation itself", 7: "SHARE_WITH is empty"} {
		if !strings.Contains(rows[i].Problem, frag) {
			t.Errorf("line %d problem = %q, want %q", rows[i].Line, rows[i].Problem, frag)
		}
	}
	if len(cloud.calls) != 0 {
		t.Errorf("check sent %v", cloud.calls)
	}

	// A chain: B joins A, A joins M. Both lines are Errors, nothing is read.
	env.Rows = csvRows(t, ReservationShare{}.Input(), "CONFIRMATION_NO,SHARE_WITH\nV2,V1\nV3,V2\n")
	rows, _ = ReservationShare{}.Check(context.Background(), env)
	if got := lineStatuses(rows); got != "2:Error 3:Error" || !strings.Contains(rows[1].Problem, "joins another share on line 2") {
		t.Errorf("chain = %s %s", got, problems(rows))
	}
}

// TestSharePlanAndPost: the dry run plans each join and the room of each joining leg; the post
// joins the legs of one main leg one after the other, puts them in the main leg's room, reads
// them back and records the combineShare job with the main leg's cloud ID; a second run finds
// them Done and sends nothing.
func TestSharePlanAndPost(t *testing.T) {
	cloud := newShareFake(map[string]*ohip.ReservationStay{
		"C1": {Status: "Reserved", Room: "101"},
		"C2": {Status: "Reserved"},
		"C3": {Status: "DueIn"},
	}, nil)
	env := shareEnv(t, "CONFIRMATION_NO,SHARE_WITH\nV2,V1\nV3,V1\n", cloud)
	ctx := context.Background()
	a := ReservationShare{}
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
	want := "postCombineShareReservations /rsv/v1/hotels/HRSSG/reservations/C1/shares, postRoomAssignment /fof/v1/hotels/HRSSG/reservations/C2/roomAssignments, " +
		"postCombineShareReservations /rsv/v1/hotels/HRSSG/reservations/C1/shares, postRoomAssignment /fof/v1/hotels/HRSSG/reservations/C3/roomAssignments"
	if got := strings.Join(ops, ", "); got != want {
		t.Fatalf("plan = %s", got)
	}
	if b := string(reqs[0].Body); !strings.Contains(b, `"existingReservationId":{"id":"C2","type":"Reservation"}`) || !strings.Contains(b, `"distributionType":"Entire"`) {
		t.Errorf("combine body = %s", b)
	}

	sum, err := a.Post(ctx, env, rows)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(cloud.calls, ", "); sum.Changed != 2 || got != "combine C2 to C1, room C2, combine C3 to C1, room C3" {
		t.Fatalf("summary %+v, calls %s, %s", sum, got, problems(rows))
	}
	for _, v5 := range []string{"V2", "V3"} {
		j, ok, err := env.Store.Get(ctx, store.EntityReservation, v5, store.StepCombineShare)
		if err != nil || !ok || j.Status != store.Done || j.DstID != "C1" {
			t.Errorf("%s job = %+v %v %v", v5, j, ok, err)
		}
	}
	if rows[0].Status != utility.Changed || rows[0].Severity != "warning" || !strings.Contains(rows[0].Problem, "V5 does not share") {
		t.Errorf("line 2 after post = %+v", rows[0])
	}
	rows, _ = a.Check(ctx, env)
	if got := lineStatuses(rows); got != "2:Done 3:Done" {
		t.Errorf("second check = %s %s", got, problems(rows))
	}
	if _, err := a.Post(ctx, env, rows); err != nil || len(cloud.calls) != 4 {
		t.Errorf("second post sent %v (%v)", cloud.calls, err)
	}
}

// TestShareLostAnswer: a lost combine answer leaves the job inflight; the next check finds the
// share made but the joining leg without the room, and the post only assigns it. A refusal fails
// the job.
func TestShareLostAnswer(t *testing.T) {
	cloud := newShareFake(map[string]*ohip.ReservationStay{
		"C1": {Status: "Reserved", Room: "101"},
		"C2": {Status: "Reserved"},
		"C4": {Status: "Reserved"},
		"C5": {Status: "Reserved"},
	}, nil)
	cloud.loseCombine = true
	env := shareEnv(t, "CONFIRMATION_NO,SHARE_WITH\nV2,V1\n", cloud)
	ctx := context.Background()
	a := ReservationShare{}
	rows, _ := a.Check(ctx, env)
	if _, err := a.Post(ctx, env, rows); err != nil {
		t.Fatal(err)
	}
	if j, _, _ := env.Store.Get(ctx, store.EntityReservation, "V2", store.StepCombineShare); rows[0].Status != utility.Failed || j.Status != store.Inflight {
		t.Fatalf("row %+v, job %+v", rows[0], j)
	}
	cloud.loseCombine = false
	rows, _ = a.Check(ctx, env)
	if rows[0].Status != utility.Ready || !strings.HasPrefix(rows[0].Target, "shared; assign room 101 to C2") {
		t.Fatalf("re-check = %+v", rows[0])
	}
	if _, err := a.Post(ctx, env, rows); err != nil {
		t.Fatal(err)
	}
	j, _, _ := env.Store.Get(ctx, store.EntityReservation, "V2", store.StepCombineShare)
	if got := strings.Join(cloud.calls, ", "); j.Status != store.Done || got != "combine C2 to C1, room C2" {
		t.Fatalf("job %+v, calls %s", j, got)
	}

	cloud.refuseRemote = true
	env.Rows = csvRows(t, a.Input(), "CONFIRMATION_NO,SHARE_WITH\nV4,V5\n")
	rows, _ = a.Check(ctx, env)
	if _, err := a.Post(ctx, env, rows); err != nil {
		t.Fatal(err)
	}
	if j, _, _ := env.Store.Get(ctx, store.EntityReservation, "V4", store.StepCombineShare); rows[0].Status != utility.Failed || j.Status != store.Failed {
		t.Fatalf("refused: row %+v, job %+v", rows[0], j)
	}
}

// TestShareBrokenJoinedAgain: a combineShare job marked shareBroken (phase 18k) is joined again
// and its mark cleared; one whose share OPERA Cloud already holds again is closed without a call.
func TestShareBrokenJoinedAgain(t *testing.T) {
	cloud := newShareFake(map[string]*ohip.ReservationStay{
		"C1": {Status: "Reserved"},
		"C2": {Status: "Reserved"},
		"C4": {Status: "Reserved"},
		"C5": {Status: "Reserved"},
	}, map[string]string{"C4": "C5", "C5": "C5"})
	env := shareEnv(t, "CONFIRMATION_NO,SHARE_WITH\nV2,V1\nV4,V5\n", cloud)
	ctx := context.Background()
	st := env.Store
	for v5, main := range map[string]string{"V2": "C1", "V4": "C5"} {
		j, err := st.Enqueue(ctx, store.EntityReservation, v5, store.StepCombineShare, "x.xml", "h")
		if err == nil {
			j, err = st.Begin(ctx, j)
		}
		if err == nil {
			_, err = st.Done(ctx, j, main)
		}
		if err == nil {
			_, err = st.MarkCombineBroken(ctx, v5, main)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	a := ReservationShare{}
	rows, _ := a.Check(ctx, env)
	if got := lineStatuses(rows); got != "2:Ready 3:Done" {
		t.Fatalf("statuses = %s %s", got, problems(rows))
	}
	if _, err := a.Post(ctx, env, rows); err != nil {
		t.Fatal(err)
	}
	for _, v5 := range []string{"V2", "V4"} {
		j, _, _ := st.Get(ctx, store.EntityReservation, v5, store.StepCombineShare)
		if j.Status != store.Done || j.Mark != "" {
			t.Errorf("%s job = %+v", v5, j)
		}
	}
	if got := strings.Join(cloud.calls, ", "); got != "combine C2 to C1" {
		t.Errorf("calls = %s", got)
	}
}
