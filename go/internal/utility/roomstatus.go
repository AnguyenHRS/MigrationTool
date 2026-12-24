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
	Changed = "Changed" // sent, OHIP answered 2xx (no read-back, phase 55b)
	Failed  = "Failed"  // refused, or the answer was lost
)

// Cloud is what the room-status post needs from OPERA Cloud (*ohip.Client): the write only,
// nothing is read back (phase 55b).
type Cloud interface {
	SetRoomStatus(ctx context.Context, rooms []string, status string) error
}

// CheckRoomStatus decides each row: the V5 status code must be known, the room must resolve
// through RoomsMapping.json to a room OPERA Cloud has (rooms = nil: no mapping file, same room
// only), and a room may appear once. A room already in the status is Done; a room out of order
// or out of service in OPERA Cloud is left alone. A room set to the status by an earlier run
// (earlier) that OPERA Cloud now shows otherwise is not sent again: a warning with both statuses
// (phase 62h).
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
		r.Status, r.Severity, r.Shown = Ignore, "warning", true
		r.Problem = fmt.Sprintf("set to %s by an earlier run; OPERA Cloud now says %s: not sent again, change it in OPERA Cloud if needed", r.Target, now.Status)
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

// PostRoomStatus sends the planned calls, one per status, with workers at once (a room is in one
// call only: the check makes a room twice an error), without reading the rooms back (phase 55b:
// the check's read of the rooms is the duplicate guard). Each room has a job
// (store.EntityRoomStatus, step = the status), committed inflight before its call leaves; OHIP's
// 2xx = Changed for every room of the call; a refused call fails its rooms and the next call goes
// on. The call is a PUT: a lost answer fails its rooms too, and the next run sends them again. A
// locked answer is sent again after 5 s and 20 s. Rows that are not Ready are never sent; rs gets
// the outcome of each row.
func PostRoomStatus(ctx context.Context, cloud Cloud, st *store.Store, workers int, file, hash string, rs []Result) (Summary, error) {
	var sum Summary
	sum.count(rs)
	calls := PlanRoomStatus(rs)
	lines := make([][]int, len(calls)) // decided before any worker changes a row's status
	groups := make([][]int, len(calls))
	for n, c := range calls {
		groups[n] = []int{n}
		for i, r := range rs {
			if r.Status == Ready && r.Target == c.Status {
				lines[n] = append(lines[n], i)
			}
		}
	}
	err := runGroups(ctx, workers, groups, func(n int) error {
		c := calls[n]
		jobs := make([]store.Job, len(lines[n]))
		for k, i := range lines[n] {
			j, err := startJob(ctx, st, store.EntityRoomStatus, rs[i].Room, c.Status, file, hash)
			if err != nil {
				return err
			}
			jobs[k] = j
		}
		err := send(ctx, func() error { return cloud.SetRoomStatus(ctx, c.Rooms, c.Status) })
		for k, i := range lines[n] {
			if err != nil {
				if _, serr := st.Fail(ctx, jobs[k], err.Error()); serr != nil {
					return serr
				}
				rs[i].Status, rs[i].Severity, rs[i].Problem = Failed, "error", err.Error()
				continue
			}
			if _, serr := st.Done(ctx, jobs[k], c.Status); serr != nil {
				return serr
			}
			rs[i].Status = Changed
		}
		return nil
	})
	countPosted(&sum, rs)
	return sum, err
}
