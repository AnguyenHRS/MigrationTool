package ohip

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"oxi2ohip/internal/ohip/gen/hsk"
)

// RoomHK is a room's housekeeping status in OPERA Cloud (getHousekeepingOverview):
// Clean, Dirty, Pickup, Inspected, OutOfOrder or OutOfService.
type RoomHK struct {
	Status string
}

// OutOfOrder tells whether the room is out of order or out of service: OPERA keeps that
// status, so the room-status utility leaves such rooms alone.
func (r RoomHK) OutOfOrder() bool {
	return r.Status == "OutOfOrder" || r.Status == "OutOfService"
}

// hkPage is the number of rooms read per getHousekeepingOverview call: UAT refuses more than
// 100 (HTTP 400 OPERAWS-ODE09998 "The maximum limit for this API is 100", 2026-10-26).
const hkPage = 100

// HousekeepingRooms reads the housekeeping status of every room of the hotel, page by page.
func (c *Client) HousekeepingRooms(ctx context.Context) (map[string]RoomHK, error) {
	const op = "getHousekeepingOverview"
	out := map[string]RoomHK{}
	for offset := 0; ; offset += hkPage {
		var body struct {
			HousekeepingRoomInfo struct {
				HasMore           bool `json:"hasMore"`
				HousekeepingRooms struct {
					Room []struct {
						RoomID       string `json:"roomId"`
						Housekeeping struct {
							HousekeepingRoomStatus struct {
								HousekeepingRoomStatus string `json:"housekeepingRoomStatus"`
							} `json:"housekeepingRoomStatus"`
						} `json:"housekeeping"`
					} `json:"room"`
				} `json:"housekeepingRooms"`
			} `json:"housekeepingRoomInfo"`
		}
		limit, off := hkPage, offset
		params := &hsk.GetHousekeepingOverviewParams{Limit: &limit, Offset: &off}
		if err := decode(op, &body)(c.hsk.GetHousekeepingOverview(ctx, c.cfg.HotelID, params)); err != nil {
			return nil, err
		}
		rooms := body.HousekeepingRoomInfo.HousekeepingRooms.Room
		for _, r := range rooms {
			out[r.RoomID] = RoomHK{Status: r.Housekeeping.HousekeepingRoomStatus.HousekeepingRoomStatus}
		}
		// An empty page also ends the loop, so a hasMore that never turns false cannot spin.
		if !body.HousekeepingRoomInfo.HasMore || len(rooms) == 0 {
			return out, nil
		}
	}
}

// SetRoomStatus sets the housekeeping status of the rooms (putRoomRelatedStatus); status is
// one of Clean, Dirty, Pickup, Inspected.
func (c *Client) SetRoomStatus(ctx context.Context, rooms []string, status string) error {
	const op = "putRoomRelatedStatus"
	body, err := RoomStatusBody(rooms, status)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	return noContent(op)(c.hsk.PutRoomRelatedStatusWithBody(ctx, c.cfg.HotelID, "application/json", bytes.NewReader(body)))
}

// RoomStatusBody is the putRoomRelatedStatus body; the dry run writes the same bytes.
func RoomStatusBody(rooms []string, status string) ([]byte, error) {
	type room struct {
		RoomID string `json:"roomId"`
	}
	b := struct {
		RoomList               []room `json:"roomList"`
		HousekeepingRoomStatus string `json:"housekeepingRoomStatus"`
	}{HousekeepingRoomStatus: status}
	for _, r := range rooms {
		b.RoomList = append(b.RoomList, room{r})
	}
	return json.Marshal(b)
}
