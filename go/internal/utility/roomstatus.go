package utility

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
)

// RoomStatusColumns are the columns of the V5 room-status export.
var RoomStatusColumns = []string{"RESORT", "ROOM", "ROOM_STATUS"}

// roomStatuses maps the V5 housekeeping codes to OPERA Cloud's housekeepingRoomStatus.
var roomStatuses = map[string]string{"CL": "Clean", "DI": "Dirty", "IP": "Inspected", "PU": "Pickup"}

// Results of a post besides the check outcomes.
const (
	Changed = "Changed" // sent and read back
	Failed  = "Failed"  // refused, or not in the new status when read back
)

// Cloud is what the room-status utility needs from OPERA Cloud (*ohip.Client).
type Cloud interface {
	HousekeepingRooms(ctx context.Context) (map[string]ohip.RoomHK, error)
	SetRoomStatus(ctx context.Context, rooms []string, status string) error
}

// CheckRoomStatus decides each row: the V5 status code must be known, the room must resolve
// through RoomsMapping.json to a room OPERA Cloud has (rooms = nil: no mapping file, same room
// only), and a room may appear once. A room already in the status, or set to it by an earlier
// run (earlier), is Done; a room out of order or out of service in OPERA Cloud is left alone.
// The file must hold one hotel (RESORT).
func CheckRoomStatus(rows []csvin.Row, rooms *mapping.File, cloud map[string]ohip.RoomHK, earlier func(room, status string) bool) ([]Result, error) {
	if err := oneResort(rows); err != nil {
		return nil, err
	}
	if rooms == nil {
		rooms = &mapping.File{Name: "RoomsMapping.json"}
	}
	inCloud := func(code string) bool { _, ok := cloud[code]; return ok }
	seen := map[string]int{}
	out := make([]Result, 0, len(rows))
	for _, row := range rows {
		r := Result{Key: row.Get("ROOM"), Line: row.Line, Status: Ready}
		v5Status := row.Get("ROOM_STATUS")
		r.Target = roomStatuses[strings.ToUpper(v5Status)]
		switch {
		case r.Key == "":
			errorf(&r, "", "ROOM is empty")
		case r.Target == "":
			errorf(&r, v5Status, "ROOM_STATUS %q is not one of CL, DI, IP, PU", v5Status)
		default:
			checkRoom(&r, rooms, inCloud, cloud, seen, earlier)
		}
		out = append(out, r)
	}
	return out, nil
}

func checkRoom(r *Result, rooms *mapping.File, inCloud func(string) bool, cloud map[string]ohip.RoomHK, seen map[string]int, earlier func(room, status string) bool) {
	res, err := rooms.Resolve(r.Key, inCloud, false)
	switch {
	case errors.Is(err, mapping.ErrUnmapped):
		errorf(r, r.Key, "room %q is not in OPERA Cloud and not in RoomsMapping.json", r.Key)
		return
	case err != nil:
		errorf(r, r.Key, "%v", err)
		return
	case !inCloud(res.Code):
		errorf(r, r.Key, "room %q is mapped to %q, which is not in OPERA Cloud", r.Key, res.Code)
		return
	}
	r.Room = res.Code
	if line, dup := seen[r.Room]; dup {
		errorf(r, r.Key, "room %s is also on line %d", r.Room, line)
		return
	}
	seen[r.Room] = r.Line
	now := cloud[r.Room]
	switch {
	case now.OutOfOrder():
		r.Status, r.Severity = Ignore, "warning"
		r.Problem = fmt.Sprintf("room is %s in OPERA Cloud: it keeps that status", now.Status)
	case now.Status == r.Target:
		r.Status, r.Problem = Done, "already "+r.Target+" in OPERA Cloud"
	case earlier != nil && earlier(r.Room, r.Target):
		r.Status, r.Problem = Done, "set to "+r.Target+" by an earlier run"
	}
}

func oneResort(rows []csvin.Row) error {
	resorts := map[string]bool{}
	for _, row := range rows {
		if v := row.Get("RESORT"); v != "" {
			resorts[v] = true
		}
	}
	if len(resorts) > 1 {
		return fmt.Errorf("RESORT: one hotel per file, found %s", strings.Join(sortedKeys(resorts), ", "))
	}
	return nil
}

// Call is one putRoomRelatedStatus request: the rooms that get one status.
type Call struct {
	Status string
	Rooms  []string
}

// PlanRoomStatus groups the Ready rows into one call per status (statuses and rooms sorted).
func PlanRoomStatus(rs []Result) []Call {
	by := map[string][]string{}
	for _, r := range rs {
		if r.Status == Ready {
			by[r.Target] = append(by[r.Target], r.Room)
		}
	}
	var calls []Call
	for _, st := range sortedKeys(by) {
		rooms := by[st]
		sort.Strings(rooms)
		calls = append(calls, Call{Status: st, Rooms: rooms})
	}
	return calls
}

// PostRoomStatus sends the planned calls and reads every room back. Each room has a job
// (store.EntityRoomStatus, step = the status), committed inflight before its call leaves; a
// room in the new status when read back is done, any other is failed with the reason, and a
// refused call fails all its rooms. Rows that are not Ready are never sent. rs gets the outcome
// of each row.
func PostRoomStatus(ctx context.Context, cloud Cloud, st *store.Store, file, hash string, rs []Result) (Summary, error) {
	var sum Summary
	sum.count(rs)
	jobs := map[string]store.Job{} // by room
	var sent []Call
	for _, c := range PlanRoomStatus(rs) {
		for _, room := range c.Rooms {
			j, err := st.Enqueue(ctx, store.EntityRoomStatus, room, c.Status, file, hash)
			if err == nil {
				j, err = st.Begin(ctx, j)
			}
			if err != nil {
				return sum, err
			}
			jobs[room] = j
		}
		if err := cloud.SetRoomStatus(ctx, c.Rooms, c.Status); err != nil {
			if err := failRooms(ctx, st, jobs, c.Rooms, err.Error(), rs); err != nil {
				return sum, err
			}
			sum.Failed += len(c.Rooms)
			continue
		}
		sent = append(sent, c)
	}
	if len(sent) == 0 {
		return sum, nil
	}
	back, err := cloud.HousekeepingRooms(ctx)
	if err != nil {
		// The calls were answered with success; without the read-back the jobs stay inflight
		// and the next run reads the cloud first.
		return sum, fmt.Errorf("read back: %w", err)
	}
	for _, c := range sent {
		for _, room := range c.Rooms {
			if got := back[room].Status; got != c.Status {
				cause := fmt.Sprintf("read back: room %s is %q, not %s", room, got, c.Status)
				if err := failRooms(ctx, st, jobs, []string{room}, cause, rs); err != nil {
					return sum, err
				}
				sum.Failed++
				continue
			}
			if _, err := st.Done(ctx, jobs[room], c.Status); err != nil {
				return sum, err
			}
			setOutcome(rs, room, Changed, "")
			sum.Changed++
		}
	}
	return sum, nil
}

func failRooms(ctx context.Context, st *store.Store, jobs map[string]store.Job, rooms []string, cause string, rs []Result) error {
	for _, room := range rooms {
		if _, err := st.Fail(ctx, jobs[room], cause); err != nil {
			return err
		}
		setOutcome(rs, room, Failed, cause)
	}
	return nil
}

func setOutcome(rs []Result, room, status, problem string) {
	for i := range rs {
		if rs[i].Room == room && rs[i].Status == Ready {
			rs[i].Status, rs[i].Problem = status, problem
			if status == Failed {
				rs[i].Severity = "error"
			}
		}
	}
}
