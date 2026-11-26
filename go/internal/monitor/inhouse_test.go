package monitor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/v5extract"
)

// ih is an in-house extract line found by its CONFIRMATION_NO (the PMSID), room 0101.
func ih(id, arr, dep string) v5extract.Reservation {
	return v5extract.Reservation{ID: "R" + id, Confirmation: id, Status: "CHECKED IN", Arrival: arr, Departure: dep,
		RoomType: "SK", BookedRoomType: "SK", RateCode: "BAR", Room: "0101"}
}

// inRB is OPERA Cloud's in-house row of a posted reservation.
func inRB(dst, pms, arr, dep, room, rate string, shared int) store.Readback {
	return store.Readback{DstID: dst, Confirmation: "C" + dst, PMSID: pms, Arrival: arr, Departure: dep, RoomType: "SK",
		RoomTypeCharged: "SK", RateCode: rate, Status: "InHouse", Shared: shared, Room: room}
}

func checkIn(src string, status store.Status, waiting, lastErr string, at time.Time) store.Job {
	return store.Job{Entity: store.EntityReservation, SrcID: src, Step: store.StepCheckIn, Status: status, DstID: "9" + src,
		WaitingOn: waiting, LastError: lastErr, UpdatedAt: at}
}

func rooms(t *testing.T) *mapping.File {
	t.Helper()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "RoomsMapping.json"), []byte(`{"defaultValue":"","migrateAsIs":false,"collection":{"1101":["0101"]}}`), 0o644)
	set, err := mapping.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return set.File("RoomsMapping")
}

// TestTrackInHouse: one V5 in-house reservation (or one cloud row) per case; its state and a
// part of its reason.
func TestTrackInHouse(t *testing.T) {
	const bd = "2026-11-25"
	readAt := "2026-11-25T10:00:00Z"
	before := time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)
	after := time.Date(2026, 11, 25, 11, 0, 0, 0, time.UTC)
	share := func(r v5extract.Reservation) v5extract.Reservation { r.ShareYN, r.ShareID = "Y", "555"; return r }
	cases := []struct {
		name     string
		line     *v5extract.Reservation
		jobs     []store.Job
		inHouse  []store.Readback
		future   []store.Readback
		noRead   bool
		dueOut   string
		rooms    bool
		state    string
		reason   string
		link     string
		room     string
		attained bool // counted in NeedAttention
	}{
		{name: "in house as in V5", line: ptr(ih("1", "2026-11-20", "2026-11-28")),
			jobs:    []store.Job{done("1", "901"), checkIn("1", store.Done, "", "", before)},
			inHouse: []store.Readback{inRB("901", "1", bd, "2026-11-28", "0101", "BAR", 0)},
			state:   InOK, room: "0101"},
		{name: "not posted, no job", line: ptr(ih("2", "2026-11-20", "2026-11-28")),
			state: InNotPosted, reason: "not in any posted export", link: LinkCheck, attained: true},
		{name: "not posted, failed", line: ptr(ih("3", "2026-11-20", "2026-11-28")),
			jobs:  []store.Job{{Entity: store.EntityReservation, SrcID: "3", Step: store.StepCreate, Status: store.Failed, LastError: "RSV refused\nmore"}},
			state: InNotPosted, reason: "RSV refused", link: LinkPost, attained: true},
		{name: "check-in waits for the business date", line: ptr(ih("4", "2026-11-20", "2026-11-28")),
			jobs:  []store.Job{done("4", "904"), checkIn("4", store.Waiting, "businessDate:2026-11-24", "", before)},
			state: InCheckInOpen, reason: "2026-11-24 in OPERA Cloud was not the business date", link: LinkCloud, attained: true},
		{name: "check-in failed, no room", line: ptr(ih("5", "2026-11-20", "2026-11-28")),
			jobs:  []store.Job{done("5", "905"), checkIn("5", store.Failed, "", "no room to check in", before)},
			state: InCheckInOpen, reason: "check-in failed: no room to check in", link: LinkPost, attained: true},
		{name: "no check-in job", line: ptr(ih("6", "2026-11-20", "2026-11-28")),
			jobs:  []store.Job{done("6", "906")},
			state: InCheckInOpen, reason: "no check-in", link: LinkReview, attained: true},
		{name: "checked in, then not in house (status from the arrival read-back)", line: ptr(ih("7", "2026-11-20", "2026-11-28")),
			jobs:   []store.Job{done("7", "907"), checkIn("7", store.Done, "", "", before)},
			future: []store.Readback{rb("907", "7", bd, "2026-11-28", "SK", "SK", "BAR", "", "CheckedOut", 0)},
			state:  InNotInHouse, reason: "status CheckedOut", link: LinkCloud, attained: true},
		{name: "checked in after the last read", line: ptr(ih("8", "2026-11-20", "2026-11-28")),
			jobs:  []store.Job{done("8", "908"), checkIn("8", store.Done, "", "", after)},
			state: InNotRead},
		{name: "never read", line: ptr(ih("9", "2026-11-20", "2026-11-28")), noRead: true,
			jobs:  []store.Job{done("9", "909"), checkIn("9", store.Done, "", "", before)},
			state: InNotRead},
		{name: "room differs", line: ptr(ih("10", "2026-11-20", "2026-11-28")),
			jobs:    []store.Job{done("10", "910"), checkIn("10", store.Done, "", "", before)},
			inHouse: []store.Readback{inRB("910", "10", bd, "2026-11-28", "0105", "BAR", 0)},
			state:   InDiffers, reason: "room differs", link: LinkMap, room: "0101 → 0105", attained: true},
		{name: "room matches through RoomsMapping", line: ptr(ih("11", "2026-11-20", "2026-11-28")), rooms: true,
			jobs:    []store.Job{done("11", "911"), checkIn("11", store.Done, "", "", before)},
			inHouse: []store.Readback{inRB("911", "11", bd, "2026-11-28", "1101", "BAR", 0)},
			state:   InOK},
		{name: "due-out posted as a day use", line: ptr(ih("12", "2026-11-20", bd)), dueOut: "CUTOFF",
			jobs:    []store.Job{done("12", "912"), checkIn("12", store.Done, "", "", before)},
			inHouse: []store.Readback{inRB("912", "12", bd, bd, "0101", "CUTOFF", 0)},
			state:   InOK},
		{name: "due-out without the setting is over", line: ptr(ih("13", "2026-11-20", bd)),
			state: InStayOver, reason: "the stay is over"},
		{name: "departed before the business date", line: ptr(ih("14", "2026-11-20", "2026-11-22")), dueOut: "CUTOFF",
			state: InStayOver},
		{name: "share leg not joined", line: ptr(share(ih("15", "2026-11-20", "2026-11-28"))),
			jobs: []store.Job{done("15", "915"), checkIn("15", store.Done, "", "", before),
				{Entity: store.EntityReservation, SrcID: "15", Step: store.StepCombineShare, Status: store.Failed, LastError: "dates differ"}},
			inHouse: []store.Readback{inRB("915", "15", bd, "2026-11-28", "0101", "SHARE", 0)},
			state:   InShare, reason: "share not joined: dates differ", link: LinkShares, attained: true},
		{name: "share leg joined (rate SHARE not compared)", line: ptr(share(ih("16", "2026-11-20", "2026-11-28"))),
			jobs:    []store.Job{done("16", "916"), checkIn("16", store.Done, "", "", before)},
			inHouse: []store.Readback{inRB("916", "16", bd, "2026-11-28", "0101", "SHARE", 1)},
			state:   InOK},
		{name: "in house in OPERA Cloud only",
			inHouse: []store.Readback{inRB("999", "", bd, "2026-11-27", "0110", "BAR", 0)},
			state:   InExtra, reason: "not in the V5 in-house extract", link: LinkCloud, room: "0110", attained: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := InHouseInput{Jobs: c.jobs, InHouse: c.inHouse, Readback: c.future, DueOutRate: c.dueOut}
			if c.line != nil {
				in.Extract = []v5extract.Reservation{*c.line}
			}
			if !c.noRead {
				in.Read = &store.InHouseRead{ReadAt: readAt, BusinessDate: bd, Count: len(c.inHouse)}
			}
			if c.rooms {
				in.Rooms = rooms(t)
			}
			out := TrackInHouse(in)
			if len(out.Rows) != 1 {
				t.Fatalf("rows %+v", out.Rows)
			}
			r := out.Rows[0]
			if r.State != c.state || !strings.Contains(r.Issue, c.reason) || r.Link != c.link {
				t.Errorf("got %s %q link %q, want %s %q link %q", r.State, r.Issue, r.Link, c.state, c.reason, c.link)
			}
			if c.room != "" && r.Room != c.room {
				t.Errorf("room %q, want %q", r.Room, c.room)
			}
			if att := out.Summary.NeedAttention == 1; att != c.attained {
				t.Errorf("need attention %d", out.Summary.NeedAttention)
			}
			if out.Summary.ByState[c.state] != 1 {
				t.Errorf("by state %v", out.Summary.ByState)
			}
		})
	}
}

// TestTrackInHouseSummary: other statuses are counted apart; rows needing attention come first.
func TestTrackInHouseSummary(t *testing.T) {
	other := ih("3", "2026-11-20", "2026-11-28")
	other.Status = "RESERVED"
	in := InHouseInput{
		Extract: []v5extract.Reservation{ih("1", "2026-11-20", "2026-11-28"), ih("2", "2026-11-20", "2026-11-28"), other},
		Jobs:    []store.Job{done("1", "901"), checkIn("1", store.Done, "", "", time.Time{})},
		InHouse: []store.Readback{inRB("901", "1", "2026-11-25", "2026-11-28", "0101", "BAR", 0)},
		Read:    &store.InHouseRead{ReadAt: "2026-11-25T10:00:00Z", BusinessDate: "2026-11-25", Count: 1},
	}
	out := TrackInHouse(in)
	s := out.Summary
	if s.InV5 != 2 || s.OtherStatus != 1 || s.InHouseOC != 1 || s.OK != 1 || s.NeedAttention != 1 || out.BusinessDate != "2026-11-25" {
		t.Errorf("summary %+v", s)
	}
	if len(out.Rows) != 2 || out.Rows[0].State != InNotPosted || out.Rows[1].State != InOK {
		t.Errorf("rows %+v", out.Rows)
	}
}

func ptr[T any](v T) *T { return &v }
