package transform

import (
	"encoding/json"
	"errors"
	"strings"

	"oxi2ohip/internal/oxi"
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
	return roomStayBody(hotelID, reservationID, roomStay, "link", func(night map[string]any) {
		night["reservationBlock"] = map[string]any{"blockIdList": []any{map[string]any{"id": blockID, "type": "Block"}}}
	})
}

// BlockUnlinkBody builds the putReservation body that takes the block off every night of
// roomStay (phase 19f: OPERA Cloud does not shift a block that holds reservations, BLK11043).
// It is BlockLinkBody's shape with reservationBlock left out: the room stay is sent back whole,
// as a putReservation clears the room stay fields it does not carry.
func BlockUnlinkBody(hotelID, reservationID string, roomStay json.RawMessage) ([]byte, error) {
	return roomStayBody(hotelID, reservationID, roomStay, "unlink", func(night map[string]any) {
		delete(night, "reservationBlock")
	})
}

// roomStayBody sends roomStay back as a putReservation body, each night changed by edit.
func roomStayBody(hotelID, reservationID string, roomStay json.RawMessage, what string, edit func(map[string]any)) ([]byte, error) {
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
		return nil, errors.New("reservation has no room rates to " + what)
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
		edit(night)
		nights = append(nights, night)
	}
	out["roomRates"] = nights
	return json.Marshal(map[string]any{"reservations": []any{map[string]any{
		"hotelId":           hotelID,
		"reservationIdList": []any{map[string]any{"id": reservationID, "type": "Reservation"}},
		"roomStay":          out,
	}}})
}

// stayRates is the part of a getReservation room stay the block checks read.
type stayRates struct {
	RoomRates []struct {
		Start            string `json:"start"`
		End              string `json:"end"`
		RoomType         string `json:"roomType"`
		ReservationBlock *struct {
			BlockIDList []IDRef `json:"blockIdList"`
		} `json:"reservationBlock"`
	} `json:"roomRates"`
}

func (r *stayRates) hasBlock(i int, blockID string) bool {
	if b := r.RoomRates[i].ReservationBlock; b != nil {
		for _, id := range b.BlockIDList {
			if id.ID == blockID && strings.EqualFold(id.Type, "Block") {
				return true
			}
		}
	}
	return false
}

// RoomStayHasBlock tells whether any night of a getReservation room stay carries blockID.
func RoomStayHasBlock(roomStay json.RawMessage, blockID string) bool {
	var stay stayRates
	if json.Unmarshal(roomStay, &stay) != nil {
		return false
	}
	for i := range stay.RoomRates {
		if stay.hasBlock(i, blockID) {
			return true
		}
	}
	return false
}

// RoomStayBlock is the block ID of the first night of a getReservation room stay that is in a
// block ("" when no night is; phase 58c).
func RoomStayBlock(roomStay json.RawMessage) string {
	var stay stayRates
	if json.Unmarshal(roomStay, &stay) != nil {
		return ""
	}
	for _, rr := range stay.RoomRates {
		if rr.ReservationBlock == nil {
			continue
		}
		for _, id := range rr.ReservationBlock.BlockIDList {
			if strings.EqualFold(id.Type, "Block") && id.ID != "" {
				return id.ID
			}
		}
	}
	return ""
}

// RoomStayNights gives the room type of each night of a getReservation room stay (roomRates
// start to end, both included).
func RoomStayNights(roomStay json.RawMessage) map[string]string {
	var stay stayRates
	if json.Unmarshal(roomStay, &stay) != nil {
		return nil
	}
	out := map[string]string{}
	for _, rr := range stay.RoomRates {
		for _, d := range days(rr.Start, rr.End) {
			out[d] = rr.RoomType
		}
	}
	return out
}

// StayDates are the arrival and departure of a V5 reservation's first room stay; "" when it
// has none or they do not read (the transform reports that).
func StayDates(x *oxi.Reservation) (string, string) {
	if x == nil || len(x.RoomStays) == 0 {
		return "", ""
	}
	b := &builder{}
	return b.stayDates(x, &x.RoomStays[0])
}

// BlockCodeOf is the V5 block code of a reservation's first room stay ("" without a block).
func BlockCodeOf(x *oxi.Reservation) string {
	if x == nil || len(x.RoomStays) == 0 {
		return ""
	}
	return trim(x.RoomStays[0].InventoryBlockCode)
}

// DropBlock takes the block off every night of a reservation body and tells whether it had
// one (phase 19f: a reservation whose block link is pending is updated without the block, and
// the block link step adds it after).
func (b *ReservationBody) DropBlock() bool {
	dropped := false
	for i := range b.Reservations.Reservation {
		rs := b.Reservations.Reservation[i].RoomStay
		if rs == nil {
			continue
		}
		for j := range rs.RoomRates {
			if rs.RoomRates[j].ReservationBlock != nil {
				rs.RoomRates[j].ReservationBlock = nil
				dropped = true
			}
		}
	}
	return dropped
}

// RoomStayInBlock tells whether every night of a getReservation room stay carries blockID.
func RoomStayInBlock(roomStay json.RawMessage, blockID string) bool {
	var stay stayRates
	if json.Unmarshal(roomStay, &stay) != nil || len(stay.RoomRates) == 0 {
		return false
	}
	for i := range stay.RoomRates {
		if !stay.hasBlock(i, blockID) {
			return false
		}
	}
	return true
}
