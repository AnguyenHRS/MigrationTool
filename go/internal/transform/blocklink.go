package transform

import (
	"encoding/json"
	"errors"
	"strings"
)

// Block link after the create (decisions.md 2026-10-22): a reservation posted before its
// block existed gets the block with putReservation. OPERA Cloud replaces the room stay fields
// a putReservation carries and clears the ones it leaves out (UAT 2026-10-22: a body without
// roomStay.bookingMedium emptied it), so the room stay is sent back in full as getReservation
// returned it, each night with the block added.

// roomStayReadOnly are getReservation room stay fields that are computed by OPERA Cloud and
// not sent back.
var roomStayReadOnly = map[string]bool{"total": true, "totalPoints": true, "registrationNumber": true}

// BlockLinkBody builds the putReservation body that adds blockID to every night of roomStay
// (the getReservation room stay, unchanged otherwise).
func BlockLinkBody(hotelID, reservationID string, roomStay json.RawMessage, blockID string) ([]byte, error) {
	if blockID == "" {
		return nil, errors.New("block link without a block ID")
	}
	var stay map[string]any
	if err := json.Unmarshal(roomStay, &stay); err != nil {
		return nil, err
	}
	out := map[string]any{}
	for k, v := range stay {
		if !roomStayReadOnly[k] && !strings.HasSuffix(k, "Description") {
			out[k] = v
		}
	}
	rates, _ := stay["roomRates"].([]any)
	if len(rates) == 0 {
		return nil, errors.New("reservation has no room rates to link")
	}
	nights := make([]any, 0, len(rates))
	for _, r := range rates {
		rr, ok := r.(map[string]any)
		if !ok {
			return nil, errors.New("room rate is not an object")
		}
		night := map[string]any{}
		for k, v := range rr {
			if !strings.HasSuffix(k, "Description") {
				night[k] = v
			}
		}
		night["reservationBlock"] = map[string]any{"blockIdList": []any{map[string]any{"id": blockID, "type": "Block"}}}
		nights = append(nights, night)
	}
	out["roomRates"] = nights
	return json.Marshal(map[string]any{"reservations": []any{map[string]any{
		"hotelId":           hotelID,
		"reservationIdList": []any{map[string]any{"id": reservationID, "type": "Reservation"}},
		"roomStay":          out,
	}}})
}

// RoomStayInBlock tells whether every night of a getReservation room stay carries blockID.
func RoomStayInBlock(roomStay json.RawMessage, blockID string) bool {
	var stay struct {
		RoomRates []struct {
			ReservationBlock *struct {
				BlockIDList []IDRef `json:"blockIdList"`
			} `json:"reservationBlock"`
		} `json:"roomRates"`
	}
	if json.Unmarshal(roomStay, &stay) != nil || len(stay.RoomRates) == 0 {
		return false
	}
	for _, rr := range stay.RoomRates {
		found := false
		if rr.ReservationBlock != nil {
			for _, id := range rr.ReservationBlock.BlockIDList {
				if id.ID == blockID && strings.EqualFold(id.Type, "Block") {
					found = true
				}
			}
		}
		if !found {
			return false
		}
	}
	return true
}
