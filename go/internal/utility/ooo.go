package utility

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
)

// KindOutOfOrder is the out-of-order / out-of-service utility (phase 16b).
const KindOutOfOrder = "ooo-oos"

// OutOfOrderColumns are the columns of the V5 OOO/OOS export.
var OutOfOrderColumns = []string{"RESORT", "ROOM", "REASON_CODE", "BEGIN_DATE", "END_DATE", "ROOM_STATUS", "RETURN_STATUS", "REPAIR_REMARKS", "COMPLETED_DATE"}

// maxRemarks is the longest repairRemarks OPERA Cloud takes (hsk spec maxLength).
const maxRemarks = 2000

// OOORow is a checked line of the export: its result and what OPERA Cloud gets.
type OOORow struct {
	Result
	Kind         string // "OO" or "OS"
	Reason       string // the cloud reason
	ReturnStatus string // Clean, Dirty, Inspected, Pickup
	Start, End   string // YYYY-MM-DD; Start moved to the business date when earlier
	Remarks      string
	V5Start      string // BEGIN_DATE as exported: with the room, the key of the job
}

// jobKey is the job's SrcID: the cloud room and the V5 begin date.
func (r OOORow) jobKey() string { return r.Room + "|" + r.V5Start }

// span is the job's DstID and the row's target text.
func (r OOORow) span() string { return r.Reason + " " + r.Start + ".." + r.End }

// OOOInput is what the check needs from OPERA Cloud and the mapping folder.
type OOOInput struct {
	Rooms, Reasons *mapping.File          // nil: no such mapping file (same code only)
	CloudRooms     map[string]bool        // the hotel's rooms
	CloudReasons   map[string]bool        // the OOO/OOS reason codes (getListOfValues OOSReasonsConfig)
	BusinessDate   string                 // YYYY-MM-DD
	Ranges         []ohip.OutOfOrderRange // existing OO and OS ranges around the export's dates
	// Earlier tells whether an earlier run set this range (a done job of the store).
	Earlier func(key, kind string) bool
}

// CheckOutOfOrder decides each line (docs/utilities-design.md §3, decisions.md 2026-10-26):
// unknown ROOM_STATUS or RETURN_STATUS, unmapped reason or room, bad dates, a room and begin date
// twice and an overlap with another cloud range are errors; a completed range or one ending
// before the business date is Ignore; a start before it moves to it (warning); a cloud range of
// the same kind and reason that covers the dates, or a range set by an earlier run, is Done.
func CheckOutOfOrder(rows []csvin.Row, in OOOInput) ([]OOORow, error) {
	if err := oneResort(rows); err != nil {
		return nil, err
	}
	if in.Rooms == nil {
		in.Rooms = &mapping.File{Name: "RoomsMapping.json"}
	}
	if in.Reasons == nil {
		in.Reasons = &mapping.File{Name: mapping.OutOfOrderReasonFile + ".json"}
	}
	seen := map[string]int{}
	out := make([]OOORow, 0, len(rows))
	for _, row := range rows {
		r := OOORow{Result: Result{Key: row.Get("ROOM"), Line: row.Line, Status: Ready}}
		checkOOORow(&r, row, in, seen)
		out = append(out, r)
	}
	return out, nil
}

func checkOOORow(r *OOORow, row csvin.Row, in OOOInput, seen map[string]int) {
	kinds := map[string]string{"OO": "OO", "OS": "OS"}
	r.Kind = kinds[strings.ToUpper(row.Get("ROOM_STATUS"))]
	ret := row.Get("RETURN_STATUS")
	r.ReturnStatus = roomStatuses[strings.ToUpper(ret)]
	start, errS := parseDate(row.Get("BEGIN_DATE"))
	end, errE := parseDate(row.Get("END_DATE"))
	r.V5Start, r.Start, r.End = start, start, end
	switch {
	case r.Key == "":
		errorf(&r.Result, "", "ROOM is empty")
	case r.Kind == "":
		errorf(&r.Result, row.Get("ROOM_STATUS"), "ROOM_STATUS %q is not OO or OS", row.Get("ROOM_STATUS"))
	case r.ReturnStatus == "":
		errorf(&r.Result, ret, "RETURN_STATUS %q is not one of CL, DI, IP, PU", ret)
	case errS != nil:
		errorf(&r.Result, row.Get("BEGIN_DATE"), "BEGIN_DATE: %v", errS)
	case errE != nil:
		errorf(&r.Result, row.Get("END_DATE"), "END_DATE: %v", errE)
	case end < start:
		errorf(&r.Result, "", "END_DATE %s is before BEGIN_DATE %s", end, start)
	}
	if r.Status == Error {
		return
	}
	if !resolveOOO(r, row, in) {
		return
	}
	if line, dup := seen[r.jobKey()]; dup {
		errorf(&r.Result, r.Key, "room %s from %s is also on line %d", r.Room, r.V5Start, line)
		return
	}
	seen[r.jobKey()] = r.Line
	r.Target = r.Kind + " " + r.span() + ", returns " + r.ReturnStatus
	switch {
	case row.Get("COMPLETED_DATE") != "":
		r.Status, r.Severity, r.Problem = Ignore, "warning", "completed in V5 on "+row.Get("COMPLETED_DATE")
		return
	case r.End < in.BusinessDate:
		r.Status, r.Severity, r.Problem = Ignore, "warning", "ended before the business date "+in.BusinessDate
		return
	}
	var notes []string
	if r.Start < in.BusinessDate {
		r.Start = in.BusinessDate
		r.Target = r.Kind + " " + r.span() + ", returns " + r.ReturnStatus
		notes = append(notes, "starts on the business date "+in.BusinessDate+" (V5 "+r.V5Start+")")
	}
	r.Remarks = row.Get("REPAIR_REMARKS")
	if n := len([]rune(r.Remarks)); n > maxRemarks {
		r.Remarks = string([]rune(r.Remarks)[:maxRemarks])
		notes = append(notes, fmt.Sprintf("remarks cut to %d characters (V5 %d)", maxRemarks, n))
	}
	if len(notes) > 0 {
		r.Severity, r.Problem = "warning", strings.Join(notes, "; ")
	}
	cloudRange(r, in)
}

// resolveOOO maps the room and the reason; false when one does not resolve (row in error).
func resolveOOO(r *OOORow, row csvin.Row, in OOOInput) bool {
	room, err := in.Rooms.Resolve(r.Key, func(c string) bool { return in.CloudRooms[c] }, false)
	switch {
	case errors.Is(err, mapping.ErrUnmapped):
		errorf(&r.Result, r.Key, "room %q is not in OPERA Cloud and not in RoomsMapping.json", r.Key)
		return false
	case err != nil:
		errorf(&r.Result, r.Key, "%v", err)
		return false
	case !in.CloudRooms[room.Code]:
		errorf(&r.Result, r.Key, "room %q is mapped to %q, which is not in OPERA Cloud", r.Key, room.Code)
		return false
	}
	r.Room = room.Code
	v5 := row.Get("REASON_CODE")
	reason, err := in.Reasons.Resolve(v5, func(c string) bool { return in.CloudReasons[c] }, false)
	switch {
	case errors.Is(err, mapping.ErrEmptyCode):
		errorf(&r.Result, "", "REASON_CODE is empty")
		return false
	case errors.Is(err, mapping.ErrUnmapped):
		errorf(&r.Result, v5, "reason %q is not in OPERA Cloud and not in %s.json", v5, mapping.OutOfOrderReasonFile)
		return false
	case err != nil:
		errorf(&r.Result, v5, "%v", err)
		return false
	case !in.CloudReasons[reason.Code]:
		errorf(&r.Result, v5, "reason %q is mapped to %q, which is not in OPERA Cloud", v5, reason.Code)
		return false
	}
	r.Reason = reason.Code
	return true
}

// cloudRange compares the row with the cloud ranges of its room: a range of the same kind and
// reason that covers it is Done; any other range that touches its dates is an error (OPERA keeps
// one OO/OS range per room and night).
func cloudRange(r *OOORow, in OOOInput) {
	for _, c := range in.Ranges {
		if c.Room != r.Room || c.End < r.Start || c.Start > r.End {
			continue
		}
		if c.Kind == r.Kind && c.Reason == r.Reason && c.Start <= r.Start && c.End >= r.End {
			r.Status, r.Severity, r.Problem = Done, "", "OPERA Cloud already has "+c.Kind+" "+c.Reason+" "+c.Start+".."+c.End
			return
		}
		errorf(&r.Result, "", "room %s is already %s %s %s..%s in OPERA Cloud", r.Room, c.Kind, c.Reason, c.Start, c.End)
		return
	}
	if in.Earlier != nil && in.Earlier(r.jobKey(), r.Kind) {
		r.Status, r.Severity, r.Problem = Done, "", "set by an earlier run"
	}
}

// parseDate reads 2026-08-18 and the Oracle form 18-AUG-26.
func parseDate(s string) (string, error) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{time.DateOnly, "02-Jan-06"} {
		if t, err := time.Parse(layout, titleMonth(s)); err == nil {
			return t.Format(time.DateOnly), nil
		}
	}
	return "", fmt.Errorf("%q is not a date (YYYY-MM-DD or DD-MON-YY)", s)
}

// titleMonth turns 18-AUG-26 into 18-Aug-26, the case Go's layout needs.
func titleMonth(s string) string {
	if len(s) == 9 && s[2] == '-' && s[6] == '-' {
		return s[:3] + s[3:4] + strings.ToLower(s[4:6]) + s[6:]
	}
	return s
}

// SpanOf is the date range the Ready and Done lines cover (for reading the cloud ranges);
// ok is false when no line needs it.
func SpanOf(rows []OOORow) (start, end string, ok bool) {
	for _, r := range rows {
		if r.Status != Ready && r.Status != Done {
			continue
		}
		if !ok || r.Start < start {
			start = r.Start
		}
		if !ok || r.End > end {
			end = r.End
		}
		ok = true
	}
	return start, end, ok
}

// OOOCall is one postOutOfOrderRooms / postOutOfServiceRooms request.
type OOOCall struct {
	Kind, Reason, ReturnStatus, Start, End, Remarks string
	Rooms                                           []string
}

// PlanOutOfOrder groups the Ready lines into one call per kind, reason, return status, dates
// and remarks (calls and rooms sorted).
func PlanOutOfOrder(rows []OOORow) []OOOCall {
	by := map[string]*OOOCall{}
	for _, r := range rows {
		if r.Status != Ready {
			continue
		}
		k := strings.Join([]string{r.Kind, r.Reason, r.ReturnStatus, r.Start, r.End, r.Remarks}, "\x00")
		if by[k] == nil {
			by[k] = &OOOCall{Kind: r.Kind, Reason: r.Reason, ReturnStatus: r.ReturnStatus, Start: r.Start, End: r.End, Remarks: r.Remarks}
		}
		by[k].Rooms = append(by[k].Rooms, r.Room)
	}
	var calls []OOOCall
	for _, k := range sortedKeys(by) {
		c := *by[k]
		sort.Strings(c.Rooms)
		calls = append(calls, c)
	}
	return calls
}

// Results are the plain results of the lines, for printing.
func Results(rows []OOORow) []Result {
	out := make([]Result, len(rows))
	for i, r := range rows {
		out[i] = r.Result
	}
	return out
}

// OOOCloud is what posting needs from OPERA Cloud (*ohip.Client).
type OOOCloud interface {
	OutOfOrderRanges(ctx context.Context, kind, start, end string) ([]ohip.OutOfOrderRange, error)
	SetOutOfOrder(ctx context.Context, kind string, body []byte) error
}

// PostOutOfOrder sends the planned calls and reads the ranges back. Each line has a job
// (store.EntityOutOfOrder, step = OO or OS), committed inflight before its call leaves. A POST is
// never sent blindly twice: when its answer is lost (not a definite refusal) the jobs stay
// inflight, and the next run's check reads OPERA Cloud first. A refused call fails its lines; a
// line whose range is not there when read back fails.
func PostOutOfOrder(ctx context.Context, cloud OOOCloud, st *store.Store, file, hash string, rows []OOORow) (Summary, error) {
	var sum Summary
	sum.count(Results(rows))
	if err := closeFound(ctx, st, rows); err != nil {
		return sum, err
	}
	jobs := map[string]store.Job{} // by job key
	var sent []OOOCall
	for _, c := range PlanOutOfOrder(rows) {
		lines := linesOf(rows, c)
		for _, i := range lines {
			j, err := st.Enqueue(ctx, store.EntityOutOfOrder, rows[i].jobKey(), c.Kind, file, hash)
			if err == nil {
				j, err = st.Begin(ctx, j)
			}
			if err != nil {
				return sum, err
			}
			jobs[rows[i].jobKey()] = j
		}
		body, err := ohip.OutOfOrderBody(c.Rooms, c.Reason, c.ReturnStatus, c.Start, c.End, c.Remarks)
		if err == nil {
			err = cloud.SetOutOfOrder(ctx, c.Kind, body)
		}
		if err != nil {
			for _, i := range lines {
				var serr error
				if ohip.Definite(err) {
					_, serr = st.Fail(ctx, jobs[rows[i].jobKey()], err.Error())
					rows[i].Problem = err.Error()
				} else {
					_, serr = st.Unknown(ctx, jobs[rows[i].jobKey()], err.Error())
					rows[i].Problem = "answer lost (" + err.Error() + "); the next run reads OPERA Cloud first"
				}
				if serr != nil {
					return sum, serr
				}
				rows[i].Status, rows[i].Severity = Failed, "error"
				sum.Failed++
			}
			continue
		}
		sent = append(sent, c)
	}
	return sum, readBackOOO(ctx, cloud, st, rows, sent, jobs, &sum)
}

// closeFound marks done the inflight jobs (an earlier answer was lost) whose range the check
// found in OPERA Cloud.
func closeFound(ctx context.Context, st *store.Store, rows []OOORow) error {
	for _, r := range rows {
		if r.Status != Done {
			continue
		}
		j, ok, err := st.Get(ctx, store.EntityOutOfOrder, r.jobKey(), r.Kind)
		if err != nil {
			return err
		}
		if ok && j.Status == store.Inflight {
			if _, err := st.Done(ctx, j, r.span()); err != nil {
				return err
			}
		}
	}
	return nil
}

func readBackOOO(ctx context.Context, cloud OOOCloud, st *store.Store, rows []OOORow, sent []OOOCall, jobs map[string]store.Job, sum *Summary) error {
	back := map[string][]ohip.OutOfOrderRange{} // by kind
	for _, c := range sent {
		if _, ok := back[c.Kind]; ok {
			continue
		}
		start, end, _ := spanOfCalls(sent, c.Kind)
		ranges, err := cloud.OutOfOrderRanges(ctx, c.Kind, start, end)
		if err != nil {
			return fmt.Errorf("read back: %w", err) // jobs stay inflight: the next run reads first
		}
		back[c.Kind] = ranges
	}
	for _, c := range sent {
		for _, i := range linesOf(rows, c) {
			r := &rows[i]
			j := jobs[r.jobKey()]
			if !covered(back[c.Kind], *r) {
				cause := "read back: no " + r.Kind + " " + r.span() + " on room " + r.Room
				if _, err := st.Fail(ctx, j, cause); err != nil {
					return err
				}
				r.Status, r.Severity, r.Problem = Failed, "error", cause
				sum.Failed++
				continue
			}
			if _, err := st.Done(ctx, j, r.span()); err != nil {
				return err
			}
			r.Status = Changed
			sum.Changed++
		}
	}
	return nil
}

// linesOf are the indexes of the Ready lines a call carries.
func linesOf(rows []OOORow, c OOOCall) []int {
	var out []int
	for i, r := range rows {
		if r.Status == Ready && r.Kind == c.Kind && r.Reason == c.Reason && r.ReturnStatus == c.ReturnStatus &&
			r.Start == c.Start && r.End == c.End && r.Remarks == c.Remarks {
			out = append(out, i)
		}
	}
	return out
}

func spanOfCalls(calls []OOOCall, kind string) (start, end string, ok bool) {
	for _, c := range calls {
		if c.Kind != kind {
			continue
		}
		if !ok || c.Start < start {
			start = c.Start
		}
		if !ok || c.End > end {
			end = c.End
		}
		ok = true
	}
	return start, end, ok
}

func covered(ranges []ohip.OutOfOrderRange, r OOORow) bool {
	for _, c := range ranges {
		if c.Room == r.Room && c.Kind == r.Kind && c.Reason == r.Reason && c.Start <= r.Start && c.End >= r.End {
			return true
		}
	}
	return false
}
