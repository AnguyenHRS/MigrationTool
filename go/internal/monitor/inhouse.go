package monitor

import (
	"sort"
	"strings"
	"time"

	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/v5extract"
)

// In-house tracking (phase 37j): every reservation of the V5 in-house extract (RESV_STATUS
// CHECKED IN) followed into OPERA Cloud. Each one should be posted from the business date and
// checked in (decisions 2026-10-22/23), be in the V5 room and have its share joined. Pure like
// Track: the CLI reads the job store and the saved in-house read-back. It never posts.

// States of an in-house reservation, the first that applies.
const (
	InStayOver    = "stayOver"       // departs on or before the business date: not migrated (2026-10-25)
	InNotPosted   = "notPosted"      // not in OPERA Cloud
	InCheckInOpen = "checkInOpen"    // posted, the check-in is not done
	InNotRead     = "notRead"        // checked in by the tool after the last in-house read (or none yet)
	InNotInHouse  = "notInHouse"     // checked in by the tool, not in house at the last read
	InShare       = "shareNotJoined" // in house, its share not joined
	InDiffers     = "differs"        // in house, room or stay differs
	InOK          = "inHouse"        // in house, as in V5
	InExtra       = "extra"          // in house in OPERA Cloud, not in the V5 extract
)

// LinkShares opens the Shares reservation sub tab.
const LinkShares = "shares"

// inStateOrder sorts the rows: the ones that need attention first.
var inStateOrder = map[string]int{InNotPosted: 0, InCheckInOpen: 1, InNotInHouse: 2, InShare: 3, InDiffers: 4, InExtra: 5,
	InNotRead: 6, InOK: 7, InStayOver: 8}

// inAttention are the states that need attention.
var inAttention = map[string]bool{InNotPosted: true, InCheckInOpen: true, InNotInHouse: true, InShare: true, InDiffers: true, InExtra: true}

// InHouseInput is what in-house tracking compares.
type InHouseInput struct {
	Extract  []v5extract.Reservation
	Jobs     []store.Job
	InHouse  []store.Readback   // the last in-house read-back
	Read     *store.InHouseRead // nil: OPERA Cloud's in-house list never read
	Readback []store.Readback   // the arrival-range read-back: the status of one no longer in house
	// Rooms is RoomsMapping, RoomTypes RoomTypesMapping, Rates RatePlanMapping; nil: codes
	// compared as they are.
	Rooms, RoomTypes, Rates *mapping.File
	UseDefault              bool
	DueOutRate              string // the setting dueOutRatePlanCode ("" = due-outs are not posted)
	KeyColumn               string // the setting extractIdColumn
}

// InHouseRow is one in-house reservation (or one OPERA Cloud has in house that V5 has not).
type InHouseRow struct {
	State          string   `json:"state"`
	V5ID           string   `json:"v5Id,omitempty"`
	V5Confirmation string   `json:"v5Confirmation,omitempty"`
	OCID           string   `json:"ocId,omitempty"`
	OCConfirmation string   `json:"ocConfirmation,omitempty"`
	Room           string   `json:"room"` // "0121" or "0121 → 0123" when it differs
	Arrival        string   `json:"arrival"`
	Departure      string   `json:"departure"`
	ShareID        string   `json:"shareId,omitempty"`
	Problems       []string `json:"problems"`
	Issue          string   `json:"issue"`
	Next           string   `json:"next,omitempty"`
	Link           string   `json:"link,omitempty"`
	Fields         []Field  `json:"fields"`
}

// InHouseSummary counts the in-house reservations.
type InHouseSummary struct {
	InV5          int            `json:"inV5"`        // lines with status CHECKED IN
	OtherStatus   int            `json:"otherStatus"` // lines with another status, not judged
	InHouseOC     int            `json:"inHouseOc"`   // reservations in house in OPERA Cloud at the last read
	OK            int            `json:"ok"`
	NeedAttention int            `json:"needAttention"`
	StaysOver     int            `json:"staysOver"`
	NotRead       int            `json:"notRead"`
	ByState       map[string]int `json:"byState"`
}

// InHouse is the whole result.
type InHouse struct {
	BusinessDate string             `json:"businessDate,omitempty"` // of the last in-house read
	Read         *store.InHouseRead `json:"read,omitempty"`
	Resorts      []string           `json:"resorts"`
	Summary      InHouseSummary     `json:"summary"`
	Rows         []InHouseRow       `json:"rows"`
	Key          KeyChoice          `json:"key"`
}

// TrackInHouse compares the in-house extract with the job store and the in-house read-back.
func TrackInHouse(in InHouseInput) InHouse {
	l := newLinker(in.Jobs, in.InHouse)
	checkIns := map[string]store.Job{}
	for _, j := range in.Jobs {
		if j.Entity == store.EntityReservation && j.Step == store.StepCheckIn {
			checkIns[j.SrcID] = j
		}
	}
	future := newLinker(nil, in.Readback)
	all := append(append([]store.Readback{}, in.InHouse...), in.Readback...)
	k := ChooseKey(in.Extract, in.Jobs, all, in.KeyColumn)
	out := InHouse{Read: in.Read, Resorts: []string{}, Rows: []InHouseRow{}, Key: k}
	out.Summary.ByState = map[string]int{}
	for s := range inStateOrder {
		out.Summary.ByState[s] = 0
	}
	if in.Read != nil {
		out.BusinessDate = in.Read.BusinessDate
		out.Summary.InHouseOC = len(in.InHouse)
	}
	bd := out.BusinessDate
	resorts := map[string]bool{}
	inExtract := map[string]bool{}
	for _, r := range in.Extract {
		if r.Resort != "" {
			resorts[r.Resort] = true
		}
		if !checkedIn(r.Status) {
			out.Summary.OtherStatus++
			continue
		}
		out.Summary.InV5++
		id := keyOf(k, r)
		inExtract[id] = true
		job, hasJob, rb, inHouseOC := l.find(id)
		row := InHouseRow{V5ID: r.ID, V5Confirmation: r.Confirmation, Room: orNone(r.Room), Arrival: r.Arrival, Departure: r.Departure,
			ShareID: r.ShareID, Problems: []string{}}
		if hasJob && job.DstID != "" {
			row.OCID = job.DstID
		}
		over := bd != "" && (r.Departure < bd || (r.Departure == bd && in.DueOutRate == ""))
		posted := (hasJob && job.Status == store.Done) || inHouseOC
		switch {
		case inHouseOC:
			row.OCID, row.OCConfirmation = rb.DstID, rb.Confirmation
			inHouseCompare(&row, r, rb, l, id, bd, in)
		case over:
			row.State = InStayOver
			row.Problems = []string{"departs " + r.Departure + ", on or before the business date " + bd + ": the stay is over, not migrated (Ignore)"}
			row.Fields = inHouseFields(r, nil, in)
		case !posted:
			row.State = InNotPosted
			p, next, link := missingReason(job, hasJob)
			row.Problems, row.Next, row.Link = []string{p}, next, link
			row.Fields = inHouseFields(r, nil, in)
		default:
			ci, hasCI := checkIns[id]
			var status *store.Readback
			if f, ok := future.rbByPMS[id]; ok {
				status = &f
			} else if f, ok := future.rbByDst[job.DstID]; ok {
				status = &f
			}
			row.Fields = inHouseFields(r, status, in)
			switch {
			case !hasCI || ci.Status != store.Done:
				row.State = InCheckInOpen
				row.Problems, row.Next, row.Link = checkInReason(ci, hasCI)
			case in.Read == nil || readBefore(in.Read.ReadAt, ci.UpdatedAt):
				row.State = InNotRead
				row.Problems = []string{"checked in by the tool; OPERA Cloud's in-house list was not read since"}
				row.Next = "Refresh from OPERA Cloud on this tab."
			default:
				row.State = InNotInHouse
				p := "checked in by the tool, not in house in OPERA Cloud at the last read"
				if status != nil && status.Status != "" {
					p += " (status " + status.Status + ")"
				}
				row.Problems = []string{p}
				row.Next = "Look the reservation up in OPERA Cloud: checked out or cancelled there? If that was a mistake, reinstate it in OPERA Cloud; the monitor never changes OPERA Cloud."
				row.Link = LinkCloud
			}
		}
		out.add(row)
	}
	// In house in OPERA Cloud, but not a line of the in-house extract: checked out in V5 since,
	// or made in OPERA Cloud (a walk-in or a test).
	for _, rb := range in.InHouse {
		src := l.source(rb)
		if src != "" && inExtract[src] {
			continue
		}
		row := InHouseRow{State: InExtra, V5ID: src, OCID: rb.DstID, OCConfirmation: rb.Confirmation, Room: orNone(rb.Room),
			Arrival: rb.Arrival, Departure: rb.Departure,
			Problems: []string{"in house in OPERA Cloud, not in the V5 in-house extract"},
			Next:     "If V5 checked the guest out after the extract, check it out in OPERA Cloud too; if it is a test booking, check it out and cancel it there. The monitor never changes OPERA Cloud.",
			Link:     LinkCloud,
			Fields: []Field{{Name: "Room", V5: none, OC: orNone(rb.Room)}, {Name: "Arrival", V5: none, OC: orNone(rb.Arrival)},
				{Name: "Departure", V5: none, OC: orNone(rb.Departure)}, {Name: "Room type", V5: none, OC: orNone(rb.RoomType)},
				{Name: "Rate code", V5: none, OC: orNone(rb.RateCode)}, {Name: "Status", V5: none, OC: orNone(rb.Status)}}}
		if k.Column == KeyConfirmation && src != "" {
			row.V5ID, row.V5Confirmation = "", src
		}
		out.add(row)
	}
	for r := range resorts {
		out.Resorts = append(out.Resorts, r)
	}
	sort.Strings(out.Resorts)
	sort.SliceStable(out.Rows, func(i, j int) bool {
		a, b := out.Rows[i], out.Rows[j]
		if inStateOrder[a.State] != inStateOrder[b.State] {
			return inStateOrder[a.State] < inStateOrder[b.State]
		}
		if a.Room != b.Room {
			return a.Room < b.Room
		}
		return a.V5ID+a.V5Confirmation+a.OCID < b.V5ID+b.V5Confirmation+b.OCID
	})
	return out
}

func (h *InHouse) add(row InHouseRow) {
	row.Issue = strings.Join(row.Problems, "; ")
	h.Rows = append(h.Rows, row)
	h.Summary.ByState[row.State]++
	switch {
	case inAttention[row.State]:
		h.Summary.NeedAttention++
	case row.State == InOK:
		h.Summary.OK++
	case row.State == InStayOver:
		h.Summary.StaysOver++
	case row.State == InNotRead:
		h.Summary.NotRead++
	}
}

// inHouseCompare judges a reservation OPERA Cloud has in house: its share first, then the room
// and the stay.
func inHouseCompare(row *InHouseRow, r v5extract.Reservation, rb store.Readback, l *linker, id, bd string, in InHouseInput) {
	row.Fields = inHouseFields(r, &rb, in)
	room := row.Fields[0]
	if !room.Same {
		row.Room = room.V5 + " → " + room.OC
	}
	var share []string
	if strings.EqualFold(r.ShareYN, "Y") {
		if j, ok := l.shares[id]; ok && j.Status != store.Done {
			share = []string{shareProblem(j)}
		} else if rb.Shared == 0 {
			share = []string{"OPERA Cloud shows no guest sharing this reservation"}
		}
	}
	for _, f := range row.Fields {
		if !f.Same {
			row.Problems = append(row.Problems, strings.ToLower(f.Name[:1])+f.Name[1:]+" differs")
		}
	}
	switch {
	case len(share) > 0:
		row.State = InShare
		row.Problems = append(share, row.Problems...)
		row.Next = "See the share in Shares reservation: post again with Combine shares on (Step 4 Review, then Step 5 Post), or join the legs in OPERA Cloud."
		row.Link = LinkShares
	case len(row.Problems) > 0:
		row.State = InDiffers
		row.Next, row.Link = inHouseNext(row.Fields)
	default:
		row.State = InOK
	}
}

// inHouseFields is the comparison panel; the room first. OPERA Cloud's arrival is the business
// date of the post (earlier nights are not migrated, 2026-10-23), so a later arrival matches.
// A share leg's rate is not compared: an embedded sharer is posted at rate SHARE (2026-10-31).
// A due-out posted as a day use (2026-10-31) has the dueOutRatePlanCode.
func inHouseFields(r v5extract.Reservation, rb *store.Readback, in InHouseInput) []Field {
	names := []string{"Room", "Arrival", "Departure", "Room type", "Booked room type", "Rate code", "Block", "Status"}
	v5 := []string{r.Room, r.Arrival, r.Departure, r.RoomType, r.BookedRoomType, r.RateCode, r.BlockCode, r.Status}
	out := make([]Field, len(names))
	for i, n := range names {
		out[i] = Field{Name: n, V5: orNone(v5[i]), OC: none, Same: true}
	}
	if rb == nil {
		for i := range out {
			out[i].Same = false
		}
		return out
	}
	oc := []string{rb.Room, rb.Arrival, rb.Departure, rb.RoomType, rb.RoomTypeCharged, rb.RateCode, rb.BlockCode, rb.Status}
	for i := range out {
		out[i].OC = orNone(oc[i])
	}
	out[0].Same = codeMatches(in.Rooms, r.Room, rb.Room, in.UseDefault)
	out[1].Same = rb.Arrival >= r.Arrival
	out[2].Same = r.Departure == rb.Departure
	out[3].Same = codeMatches(in.RoomTypes, r.RoomType, rb.RoomType, in.UseDefault)
	out[4].Same = codeMatches(in.RoomTypes, r.BookedRoomType, rb.RoomTypeCharged, in.UseDefault)
	switch {
	case strings.EqualFold(r.ShareYN, "Y"):
		out[5].Same = true
	case in.DueOutRate != "" && strings.EqualFold(rb.RateCode, in.DueOutRate) && rb.Arrival == rb.Departure:
		out[5].Same = true
	default:
		out[5].Same = codeMatches(in.Rates, r.RateCode, rb.RateCode, in.UseDefault)
	}
	out[6].Same = strings.EqualFold(r.BlockCode, rb.BlockCode)
	out[7].Same = strings.EqualFold(strings.ReplaceAll(rb.Status, " ", ""), "InHouse")
	return out
}

// inHouseNext is the instruction for an in-house reservation that differs, by its first field.
func inHouseNext(fields []Field) (string, string) {
	for _, f := range fields {
		if f.Same {
			continue
		}
		switch f.Name {
		case "Room":
			return "Check the room mapping (Step 3 Map). If the mapping is right, the guest moved room after the export: move the room in OPERA Cloud.", LinkMap
		case "Room type", "Booked room type", "Rate code":
			return "Check the " + strings.ToLower(f.Name) + " mapping (Step 3 Map). If the mapping is right, the change was made after the export: send a new OXI export from V5 and post it with Update changed records on.", LinkMap
		case "Status":
			return "OPERA Cloud has it " + f.OC + ": look it up there; the monitor never changes OPERA Cloud.", LinkCloud
		}
	}
	return "Changed in V5 after the export: send a new OXI export of this reservation and post it with Update changed records on (Step 2 Check, Step 4 Review, Step 5 Post).", LinkCheck
}

// checkInReason says why a posted in-house reservation is not checked in.
func checkInReason(j store.Job, has bool) ([]string, string, string) {
	switch {
	case !has:
		return []string{"not checked in: the job store has no check-in for it"},
			"Post again with Check-in on (Step 4 Review, then Step 5 Post). OPERA Cloud checks in on the arrival day only; else check it in by hand in OPERA Cloud.", LinkReview
	case j.Status == store.Waiting && strings.HasPrefix(j.WaitingOn, "businessDate:"):
		arr := strings.TrimPrefix(j.WaitingOn, "businessDate:")
		return []string{"not checked in: its arrival " + arr + " in OPERA Cloud was not the business date of the post"},
			"Check it in by hand in OPERA Cloud (the tool checks in on the arrival day only).", LinkCloud
	case j.Status == store.Waiting:
		return []string{"check-in waits for " + j.WaitingOn},
			"Post what it waits for first; the next post in Step 5 checks it in.", LinkPost
	case j.Status == store.Failed:
		p := firstLine(j.LastError)
		if p == "" {
			p = "the check-in failed"
		}
		return []string{"check-in failed: " + p},
			"Fix the cause (room condition or housekeeping status in OPERA Cloud, card authorization, the room mapping), then post again in Step 5 Post: a failed check-in is tried again.", LinkPost
	case j.Status == store.Inflight:
		return []string{"check-in sent, the answer was not received (unfinished)"},
			"Post again in Step 5: the tool reads OPERA Cloud first and never checks in twice.", LinkPost
	}
	return []string{"check-in not done yet"}, "Post again in Step 5 Post.", LinkPost
}

// checkedIn tells whether a V5 status is in house.
func checkedIn(status string) bool {
	s := strings.ToUpper(strings.ReplaceAll(strings.ReplaceAll(status, " ", ""), "_", ""))
	return s == "CHECKEDIN" || s == "INHOUSE"
}

// readBefore tells whether the read (RFC 3339) was taken before the time t.
func readBefore(readAt string, t time.Time) bool {
	at, err := time.Parse(time.RFC3339Nano, readAt)
	return err == nil && !t.IsZero() && at.Before(t)
}
