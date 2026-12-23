package monitor

import (
	"strings"
	"testing"
	"time"

	"oxi2ohip/internal/store"
	"oxi2ohip/internal/v5extract"
)

// The in-house check of Step 6 (phase 62g, F-01 to F-03), on the comparison of 37j.

var inHouseReadAt = time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)

func inHouseLine(id, room string) v5extract.Reservation {
	return v5extract.Reservation{ID: id, Confirmation: id, Status: "CHECKED IN", Arrival: "2026-11-20", Departure: "2026-11-28",
		RoomType: "SK", BookedRoomType: "SK", RateCode: "BAR", Room: room}
}

func inHouseCloud(id, pms, room string) store.Readback {
	return store.Readback{DstID: id, PMSID: pms, Arrival: "2026-11-25", Departure: "2026-11-28", RoomType: "SK",
		RoomTypeCharged: "SK", RateCode: "BAR", Status: "InHouse", Room: room}
}

func inHouseJob(src, step string, status store.Status, dst string) store.Job {
	return store.Job{Entity: store.EntityReservation, SrcID: src, Step: step, Status: status, DstID: dst,
		UpdatedAt: inHouseReadAt.Add(-time.Hour)}
}

// inHouseInput is one guest in house in V5 and in OPERA Cloud, posted and checked in.
func inHouseInput() InHouseInput {
	return InHouseInput{
		Extract: []v5extract.Reservation{inHouseLine("7001", "0101")},
		Jobs: []store.Job{inHouseJob("7001", store.StepCreate, store.Done, "901"),
			inHouseJob("7001", store.StepCheckIn, store.Done, "901")},
		InHouse: []store.Readback{inHouseCloud("901", "7001", "0101")},
		Read:    &store.InHouseRead{ReadAt: inHouseReadAt.Format(time.RFC3339), Count: 1, BusinessDate: "2026-11-25"},
	}
}

func inHouseStateOf(in InHouseInput) InHouseState {
	h := TrackInHouse(in)
	return InHouseState{Result: &h, Extract: true, ReadAt: inHouseReadAt, ReadCount: len(in.InHouse),
		LastPost: inHouseReadAt.Add(-time.Hour), ExtractTime: inHouseReadAt.Add(-2 * time.Hour), CheckIns: 1}
}

func passingInHouse() InHouseState { return inHouseStateOf(inHouseInput()) }

func TestInHouseCheckMatches(t *testing.T) {
	c := passingInHouse().Decide()
	if !c.Pass || c.Situation != InHouseMatches || !strings.Contains(c.Detail, "1 guest in house as in V5") {
		t.Fatalf("%+v", c)
	}
}

// F-01 to F-03: each of them blocks the gate.
func TestInHouseCheckBlocks(t *testing.T) {
	cases := []struct {
		name, want string
		edit       func(*InHouseInput)
	}{
		{"F-01 checked out in V5", "1 reservation in house only in OPERA Cloud", func(in *InHouseInput) {
			in.InHouse = append(in.InHouse, inHouseCloud("902", "", "0102"))
		}},
		{"F-02 room", "with a difference", func(in *InHouseInput) { in.InHouse[0].Room = "0103" }},
		{"F-02 departure", "with a difference", func(in *InHouseInput) { in.Extract[0].Departure = "2026-11-29" }},
		{"F-02 room type", "with a difference", func(in *InHouseInput) { in.Extract[0].RoomType = "DXK" }},
		{"F-02 rate", "with a difference", func(in *InHouseInput) { in.Extract[0].RateCode = "RACK" }},
		{"F-02 block", "with a difference", func(in *InHouseInput) { in.Extract[0].BlockCode = "GRP1" }},
		{"F-02 share", "share not joined", func(in *InHouseInput) { in.Extract[0].ShareYN = "Y" }},
		{"F-03 not posted", "1 reservation not posted", func(in *InHouseInput) {
			in.Extract = append(in.Extract, inHouseLine("7002", "0102"))
		}},
		{"F-03 left Reserved", "1 reservation not checked in", func(in *InHouseInput) {
			in.InHouse, in.Jobs = nil, in.Jobs[:1]
		}},
		{"F-03 not in house", "1 reservation not in house", func(in *InHouseInput) { in.InHouse = nil }},
		{"checked in after the read", "1 reservation not read back", func(in *InHouseInput) {
			in.InHouse = nil
			in.Jobs[1].UpdatedAt = inHouseReadAt.Add(time.Minute)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := inHouseInput()
			tc.edit(&in)
			g := passingGate()
			g.InHouse = inHouseStateOf(in)
			r := Gate(g)
			if got := failing(r); len(got) != 1 || got[0] != CheckInHouse {
				t.Fatalf("want only inHouse failing, got %v: %+v", got, r.Checks[6])
			}
			if c := g.InHouse.Decide(); c.Situation != InHouseDiffers || !strings.Contains(c.Detail, tc.want) {
				t.Fatalf("%+v, want %q", c, tc.want)
			}
		})
	}
}

func TestInHouseCheckOldRead(t *testing.T) {
	cases := []struct {
		name, situation, want string
		edit                  func(*InHouseState)
	}{
		{"no extract", InHouseNoExtract, "Choose the V5 in-house extract", func(s *InHouseState) { s.Extract = false }},
		{"never read", InHouseStale, "never read", func(s *InHouseState) { s.ReadAt = time.Time{} }},
		{"before the last post", InHouseStale, "before the last post", func(s *InHouseState) { s.LastPost = inHouseReadAt.Add(time.Minute) }},
		{"before the extract", InHouseStale, "before the extract", func(s *InHouseState) { s.ExtractTime = inHouseReadAt.Add(time.Minute) }},
		{"store unreadable", InHouseUnknown, "locked", func(s *InHouseState) { s.Error = "locked" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := passingInHouse()
			s.Accepted, s.Reason = true, "seen" // never covers an old read
			tc.edit(&s)
			if c := s.Decide(); c.Pass || c.Situation != tc.situation || !strings.Contains(c.Detail, tc.want) {
				t.Fatalf("%+v", c)
			}
		})
	}
}

// TestInHouseCheckAccepted: an acceptance holds for exactly these rows and values.
func TestInHouseCheckAccepted(t *testing.T) {
	in := inHouseInput()
	in.InHouse[0].Room = "0103"
	s := inHouseStateOf(in)
	print := InHouseFingerprint(s.Result.Rows)
	s.Accepted, s.Reason = true, "moved in OPERA Cloud"
	if c := s.Decide(); !c.Pass || c.Situation != InHouseAccepted || !strings.Contains(c.Detail, "accepted: moved in OPERA Cloud") {
		t.Fatalf("%+v", c)
	}
	rows := TrackInHouse(in).Rows
	rows[0].Issue, rows[0].Next = "another text", "another step"
	if InHouseFingerprint(rows) != print {
		t.Error("a reworded issue changed the fingerprint")
	}
	in.InHouse[0].Room = "0104"
	if InHouseFingerprint(TrackInHouse(in).Rows) == print {
		t.Error("another room has the same fingerprint")
	}
	in.InHouse[0].Room = "0103"
	in.InHouse = append(in.InHouse, inHouseCloud("902", "", "0102"))
	if InHouseFingerprint(TrackInHouse(in).Rows) == print {
		t.Error("another guest has the same fingerprint")
	}
}

func TestInHouseCheckNoGuests(t *testing.T) {
	none := func() InHouseState {
		return InHouseState{NoGuests: true, ReadAt: inHouseReadAt, LastPost: inHouseReadAt.Add(-time.Hour)}
	}
	if c := none().Decide(); !c.Pass || c.Situation != InHouseNone {
		t.Fatalf("%+v", c)
	}
	in := inHouseInput()
	h := TrackInHouse(in)
	cases := []struct {
		name, situation, want string
		edit                  func(*InHouseState)
	}{
		{"a check-in", InHouseInUse, "1 check-in", func(s *InHouseState) { s.CheckIns = 1 }},
		{"in house at the read", InHouseInUse, "2 reservations in house", func(s *InHouseState) { s.ReadCount = 2 }},
		{"in the extract", InHouseInUse, "V5 has 1 guest", func(s *InHouseState) { s.Extract, s.Result = true, &h }},
		{"never read", InHouseStale, "never read", func(s *InHouseState) { s.ReadAt = time.Time{} }},
		{"before the last post", InHouseStale, "before the last post", func(s *InHouseState) { s.LastPost = inHouseReadAt }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := none()
			tc.edit(&s)
			if c := s.Decide(); c.Pass || c.Situation != tc.situation || !strings.Contains(c.Detail, tc.want) {
				t.Fatalf("%+v", c)
			}
		})
	}
}
