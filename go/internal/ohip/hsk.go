package ohip

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"oxi2ohip/internal/ohip/gen/hsk"

	openapi_types "github.com/oapi-codegen/runtime/types"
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
	ctx = tagged(ctx, op, body, "")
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

// OutOfOrderRange is one out-of-order or out-of-service range of a room in OPERA Cloud.
type OutOfOrderRange struct {
	Room         string
	Kind         string // "OO" (out of order) or "OS" (out of service)
	Reason       string
	Start, End   string // YYYY-MM-DD
	ReturnStatus string
}

// OutOfOrderRanges reads the out-of-order (kind "OO") or out-of-service ("OS") ranges that touch
// start..end, in windows of at most 90 days (the hsk reads refuse more, like the restriction
// reads); a range seen in two windows is kept once.
func (c *Client) OutOfOrderRanges(ctx context.Context, kind, start, end string) ([]OutOfOrderRange, error) {
	op := "getOutOfOrderRooms"
	if kind == "OS" {
		op = "getOutOfServiceRooms"
	}
	from, to, err := dateRange(op, start, end)
	if err != nil {
		return nil, err
	}
	var out []OutOfOrderRange
	seen := map[OutOfOrderRange]bool{}
	for w := from.Time; !w.After(to.Time); w = w.AddDate(0, 0, restrictionWindowDays) {
		last := w.AddDate(0, 0, restrictionWindowDays-1)
		if last.After(to.Time) {
			last = to.Time
		}
		var body struct {
			HousekeepingRooms struct {
				Room []struct {
					RoomID     string `json:"roomId"`
					OutOfOrder []struct {
						ReasonCode   string `json:"reasonCode"`
						Start        string `json:"start"`
						End          string `json:"end"`
						ReturnStatus string `json:"returnStatus"`
					} `json:"outOfOrder"`
				} `json:"room"`
			} `json:"housekeepingRooms"`
		}
		ws, we := openapi_types.Date{Time: w}, openapi_types.Date{Time: last}
		var resp *http.Response
		if kind == "OS" {
			resp, err = c.hsk.GetOutOfServiceRooms(ctx, c.cfg.HotelID, &hsk.GetOutOfServiceRoomsParams{StartDate: ws, EndDate: &we})
		} else {
			resp, err = c.hsk.GetOutOfOrderRooms(ctx, c.cfg.HotelID, &hsk.GetOutOfOrderRoomsParams{StartDate: ws, EndDate: &we})
		}
		found, err := decodeOptional(op, &body)(resp, err)
		if err != nil {
			return nil, err
		}
		if !found {
			continue // 204: no range in this window
		}
		for _, r := range body.HousekeepingRooms.Room {
			for _, o := range r.OutOfOrder {
				rg := OutOfOrderRange{Room: r.RoomID, Kind: kind, Reason: o.ReasonCode, Start: dateOnly(o.Start), End: dateOnly(o.End), ReturnStatus: o.ReturnStatus}
				if !seen[rg] {
					seen[rg] = true
					out = append(out, rg)
				}
			}
		}
	}
	return out, nil
}

// dateOnly keeps the date of a date or date-time value.
func dateOnly(s string) string {
	if len(s) > 10 {
		return s[:10]
	}
	return s
}

// SetOutOfOrder sets rooms out of order (kind "OO") or out of service ("OS") with the body of
// OutOfOrderBody (postOutOfOrderRooms / postOutOfServiceRooms).
func (c *Client) SetOutOfOrder(ctx context.Context, kind string, body []byte) error {
	if kind == "OS" {
		ctx = tagged(ctx, "postOutOfServiceRooms", body, "")
		return noContent("postOutOfServiceRooms")(c.hsk.PostOutOfServiceRoomsWithBody(ctx, c.cfg.HotelID, "application/json", bytes.NewReader(body)))
	}
	ctx = tagged(ctx, "postOutOfOrderRooms", body, "")
	return noContent("postOutOfOrderRooms")(c.hsk.PostOutOfOrderRoomsWithBody(ctx, c.cfg.HotelID, "application/json", bytes.NewReader(body)))
}

// OutOfOrderBody is the postOutOfOrderRooms / postOutOfServiceRooms body: the rooms, the cloud
// reason, the status the rooms return to, the dates and the remarks ("" leaves them out).
func OutOfOrderBody(rooms []string, reason, returnStatus, start, end, remarks string) ([]byte, error) {
	type repair struct {
		ReasonCode    string `json:"reasonCode"`
		ReturnStatus  string `json:"returnStatus"`
		Start         string `json:"start"`
		End           string `json:"end"`
		RepairRemarks string `json:"repairRemarks,omitempty"`
	}
	var b struct {
		Criteria struct {
			RoomRangeList struct {
				RoomIDs        []string `json:"roomIds"`
				RoomOutOfOrder repair   `json:"roomOutOfOrder"`
			} `json:"roomRangeList"`
		} `json:"criteria"`
	}
	b.Criteria.RoomRangeList.RoomIDs = rooms
	b.Criteria.RoomRangeList.RoomOutOfOrder = repair{reason, returnStatus, start, end, remarks}
	return json.Marshal(b)
}
