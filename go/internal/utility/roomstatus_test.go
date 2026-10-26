package utility

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
)

func rows(t *testing.T, csv string) []csvin.Row {
	t.Helper()
	rs, err := csvin.Read(strings.NewReader(csv), RoomStatusColumns)
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

// TestRoomStatusSample: the V5 sample parses (40 rooms, all DI); its KORA rooms are not in a
// cloud that lacks them, so every row is an error naming the room.
func TestRoomStatusSample(t *testing.T) {
	rs, err := csvin.Load(filepath.Join("..", "..", "..", "Newsamples", "Utilities", "Room_Status.csv"), RoomStatusColumns)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 40 {
		t.Fatalf("%d rows", len(rs))
	}
	cloud := map[string]ohip.RoomHK{}
	for _, r := range rs {
		cloud[r.Get("ROOM")] = ohip.RoomHK{Status: "Clean"}
	}
	got, err := CheckRoomStatus(rs, nil, cloud, nil)
	if err != nil {
		t.Fatal(err)
	}
	calls := PlanRoomStatus(got)
	if len(calls) != 1 || calls[0].Status != "Dirty" || len(calls[0].Rooms) != 40 {
		t.Errorf("plan %+v", calls)
	}
	got, _ = CheckRoomStatus(rs, nil, map[string]ohip.RoomHK{"0101": {Status: "Clean"}}, nil)
	for _, r := range got {
		if r.Status != Error || r.Code != r.Key || !strings.Contains(r.Problem, "not in OPERA Cloud") {
			t.Fatalf("row %+v", r)
		}
	}
}

func TestCheckRoomStatus(t *testing.T) {
	csv := "RESORT,ROOM,ROOM_STATUS\n" +
		"H,0101,DI\n" + // Ready
		"H,0102,cl\n" + // already Clean: Done
		"H,0103,DI\n" + // out of order: Ignore
		"H,0104,XX\n" + // unknown status code
		"H,9999,DI\n" + // room not in the cloud
		"H,V5A,IP\n" + // mapped to 0105: Ready
		"H,0105,PU\n" + // 0105 again
		"H,0106,PU\n" + // set by an earlier run: Done
		"H,,DI\n"
	rooms := map[string]ohip.RoomHK{
		"0101": {Status: "Clean"}, "0102": {Status: "Clean"}, "0103": {Status: "OutOfOrder"},
		"0104": {Status: "Clean"}, "0105": {Status: "Dirty"}, "0106": {Status: "Dirty"},
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "RoomsMapping.json"), []byte(`{"defaultValue":"","migrateAsIs":false,"collection":{"0105":["V5A"]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	set, err := mapping.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	mf := set.File("RoomsMapping")
	earlier := func(room, status string) bool { return room == "0106" && status == "Pickup" }
	got, err := CheckRoomStatus(rows(t, csv), mf, rooms, earlier)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ status, room, target, problem string }{
		{Ready, "0101", "Dirty", ""},
		{Done, "0102", "Clean", "already Clean"},
		{Ignore, "0103", "Dirty", "OutOfOrder in OPERA Cloud"},
		{Error, "", "", `ROOM_STATUS "XX" is not one of`},
		{Error, "", "Dirty", `room "9999" is not in OPERA Cloud`},
		{Ready, "0105", "Inspected", ""},
		{Error, "0105", "Pickup", "also on line 7"},
		{Done, "0106", "Pickup", "earlier run"},
		{Error, "", "Dirty", "ROOM is empty"},
	}
	for i, w := range want {
		r := got[i]
		if r.Status != w.status || r.Room != w.room || r.Target != w.target || !strings.Contains(r.Problem, w.problem) {
			t.Errorf("line %d: %+v, want %+v", r.Line, r, w)
		}
	}
	calls := PlanRoomStatus(got)
	if fmt.Sprint(calls) != "[{Dirty [0101]} {Inspected [0105]}]" {
		t.Errorf("plan %v", calls)
	}
	if _, err := CheckRoomStatus(rows(t, "RESORT,ROOM,ROOM_STATUS\nA,1,DI\nB,2,DI\n"), nil, rooms, nil); err == nil || !strings.Contains(err.Error(), "found A, B") {
		t.Errorf("two resorts: %v", err)
	}
}

// fakeHK is an OPERA Cloud with rooms; refuse makes SetRoomStatus fail, stuck rooms keep
// their status (read-back mismatch).
type fakeHK struct {
	rooms  map[string]ohip.RoomHK
	puts   []string
	refuse error
	stuck  map[string]bool
}

func (f *fakeHK) HousekeepingRooms(context.Context) (map[string]ohip.RoomHK, error) {
	out := map[string]ohip.RoomHK{}
	for k, v := range f.rooms {
		out[k] = v
	}
	return out, nil
}

func (f *fakeHK) SetRoomStatus(_ context.Context, rooms []string, status string) error {
	f.puts = append(f.puts, status+":"+strings.Join(rooms, ","))
	if f.refuse != nil {
		return f.refuse
	}
	for _, r := range rooms {
		if !f.stuck[r] {
			f.rooms[r] = ohip.RoomHK{Status: status}
		}
	}
	return nil
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// earlierFrom is what the CLI passes as earlier: a done job of the store.
func earlierFrom(st *store.Store) func(room, status string) bool {
	return func(room, status string) bool {
		j, ok, _ := st.Get(context.Background(), store.EntityRoomStatus, room, status)
		return ok && j.Status == store.Done
	}
}

// TestPostRoomStatus: one call per status, rooms read back and done; a re-run sends nothing;
// a room that keeps its status when read back fails; a refused call fails its rooms and a
// later run tries them again.
func TestPostRoomStatus(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	cloud := &fakeHK{rooms: map[string]ohip.RoomHK{
		"0101": {Status: "Clean"}, "0102": {Status: "Clean"}, "0103": {Status: "Dirty"}, "0104": {Status: "Clean"},
	}, stuck: map[string]bool{"0104": true}}
	csv := "RESORT,ROOM,ROOM_STATUS\nH,0101,DI\nH,0102,DI\nH,0103,CL\nH,0104,DI\n"
	post := func() ([]Result, Summary) {
		rs, err := CheckRoomStatus(rows(t, csv), nil, mustRooms(t, cloud), earlierFrom(st))
		if err != nil {
			t.Fatal(err)
		}
		sum, err := PostRoomStatus(ctx, cloud, st, "rs.csv", "h1", rs)
		if err != nil {
			t.Fatal(err)
		}
		return rs, sum
	}
	rs, sum := post()
	if fmt.Sprint(cloud.puts) != "[Clean:0103 Dirty:0101,0102,0104]" {
		t.Errorf("puts %v", cloud.puts)
	}
	if sum != (Summary{Changed: 3, Failed: 1}) {
		t.Errorf("summary %+v", sum)
	}
	if rs[3].Status != Failed || !strings.Contains(rs[3].Problem, `room 0104 is "Clean", not Dirty`) {
		t.Errorf("stuck room %+v", rs[3])
	}
	if j, _, _ := st.Get(ctx, store.EntityRoomStatus, "0101", "Dirty"); j.Status != store.Done || j.DstID != "Dirty" {
		t.Errorf("job %+v", j)
	}

	// Re-run: only the failed room is tried again.
	cloud.puts = nil
	_, sum = post()
	if fmt.Sprint(cloud.puts) != "[Dirty:0104]" || sum != (Summary{Done: 3, Failed: 1}) {
		t.Errorf("re-run puts %v summary %+v", cloud.puts, sum)
	}

	// Once the room can change, the next run sets it; after that nothing is sent.
	delete(cloud.stuck, "0104")
	cloud.puts = nil
	if _, sum = post(); sum != (Summary{Changed: 1, Done: 3}) {
		t.Errorf("third run %+v", sum)
	}
	cloud.puts = nil
	if _, sum = post(); len(cloud.puts) != 0 || sum != (Summary{Done: 4}) {
		t.Errorf("fourth run puts %v summary %+v", cloud.puts, sum)
	}

	// A refused call fails its rooms (housekeeping changed 0101 back meanwhile, but the done
	// job means it is not sent again: re-runs never overwrite the hotel's later changes).
	cloud.rooms["0101"] = ohip.RoomHK{Status: "Clean"}
	cloud.rooms["0102"] = ohip.RoomHK{Status: "Inspected"}
	csv = "RESORT,ROOM,ROOM_STATUS\nH,0101,DI\nH,0102,CL\n"
	cloud.refuse, cloud.puts = errors.New("HTTP 400"), nil
	rs, sum = post()
	if fmt.Sprint(cloud.puts) != "[Clean:0102]" || sum != (Summary{Done: 1, Failed: 1}) || rs[1].Status != Failed {
		t.Errorf("refused: puts %v summary %+v rows %+v", cloud.puts, sum, rs)
	}
}

func mustRooms(t *testing.T, c *fakeHK) map[string]ohip.RoomHK {
	m, err := c.HousekeepingRooms(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return m
}
