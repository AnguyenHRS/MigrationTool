package transform

import (
	"strings"

	"oxi2ohip/internal/oxi"
)

// CheckInStay is what a V5 in-house reservation says about its check-in (decisions.md
// 2026-10-22): the arrival date and the cloud room the guest is in.
type CheckInStay struct {
	Arrival string // YYYY-MM-DD
	Room    string // cloud room (RoomsMapping); "" with an error problem
}

// CheckIn reads the check-in of an in-house V5 reservation (RoomStay reservationStatusType
// INHOUSE); ok is false for any other reservation. The reservation itself is created as
// Reserved and checked in by the post-phase.
func CheckIn(x *oxi.Reservation, opt ReservationOptions) (CheckInStay, []Problem, bool) {
	if x == nil || len(x.RoomStays) == 0 {
		return CheckInStay{}, nil, false
	}
	rs := &x.RoomStays[0]
	if !strings.EqualFold(trim(rs.ReservationStatusType), "INHOUSE") {
		return CheckInStay{}, nil, false
	}
	b := &builder{res: opt.Resolver, loc: opt.Location}
	arrival, _ := b.stayOn(x, rs, opt) // an earlier arrival is moved to the business date
	b.ps = nil                         // its problems are the reservation's, reported there
	var room string
	if trim(rs.RoomID) == "" {
		b.ps.add(SeverityError, "RoomStay/roomID", "", "in-house reservation has no room; not checked in")
	} else {
		room = b.code(mapRoom, "RoomStay/roomID", rs.RoomID, SeverityError)
	}
	return CheckInStay{Arrival: arrival, Room: room}, b.ps, true
}

// CheckInRequest is the postCheckIn body (fof.json reservation). roomId makes OPERA Cloud
// check that the reservation holds that room. Warnings are not ignored by default, so a
// warning stops the check-in and is reported (decisions.md 2026-10-22); the setting
// checkInIgnoreWarnings sends ignoreWarnings true, as every Oracle sample does.
type CheckInRequest struct {
	Reservation CheckInCriteria `json:"reservation"`
}

type CheckInCriteria struct {
	IgnoreWarnings    bool   `json:"ignoreWarnings"`
	PrintRegistration bool   `json:"printRegistration"`
	RoomID            string `json:"roomId"`
	StopCheckin       bool   `json:"stopCheckin"`
}

// CheckInBody builds the check-in request for the V5 room.
func CheckInBody(room string, ignoreWarnings bool) CheckInRequest {
	return CheckInRequest{Reservation: CheckInCriteria{RoomID: room, IgnoreWarnings: ignoreWarnings}}
}

// RoomAssignmentRequest is the postRoomAssignment body (fof.json room, criteria =
// reservationRoomSelectionType).
type RoomAssignmentRequest struct {
	Criteria RoomAssignmentCriteria `json:"criteria"`
}

type RoomAssignmentCriteria struct {
	HotelID              string               `json:"hotelId"`
	RoomID               string               `json:"roomId"`
	OverrideInstructions *RoomAssignOverrides `json:"overrideInstructions,omitempty"`
}

// RoomAssignOverrides are the postRoomAssignment overrides (fof.json overrideInstructions) the
// room of a leg leaving a share needs: UAT refused 0106 with "sleep discrepancy … Verify room
// occupancy" and "not next in the room rotation sequence" (2026-11-02).
type RoomAssignOverrides struct {
	OverrideRotationRoom bool `json:"overrideRotationRoom"`
	SleepDiscrepantRoom  bool `json:"sleepDiscrepantRoom"`
}

// RoomAssignment builds the request that puts the reservation in the V5 room.
func RoomAssignment(hotelID, room string) RoomAssignmentRequest {
	return RoomAssignmentRequest{Criteria: RoomAssignmentCriteria{HotelID: hotelID, RoomID: room}}
}

// RoomAssignmentOverride is RoomAssignment past the sleep-discrepancy and room-rotation checks,
// for the V5 room of an updated reservation that has no room in the cloud (phase 19c).
func RoomAssignmentOverride(hotelID, room string) RoomAssignmentRequest {
	r := RoomAssignment(hotelID, room)
	r.Criteria.OverrideInstructions = &RoomAssignOverrides{OverrideRotationRoom: true, SleepDiscrepantRoom: true}
	return r
}
