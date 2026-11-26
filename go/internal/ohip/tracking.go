package ohip

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"oxi2ohip/internal/ohip/gen/rsv"
)

// TrackedReservation is what reservation tracking keeps of one OPERA Cloud reservation (phase
// 20f): codes and dates, never the guest. Field names verified on UAT HRSSG 2026-11-08 (an
// arrival-range search and the search by reservationIdList of a block-linked reservation and
// a combined share pair): roomStay.roomType / roomTypeCharged / ratePlanCode /
// reservationBlock.blockIdList[type BlockCode], reservationStatus, sharedGuests[] (profiles
// only, no partner reservation ID), externalReferences[idContext PMSID] when asked for.
type TrackedReservation struct {
	ID, Confirmation, PMSID     string
	Arrival, Departure          string
	RoomType, RoomTypeCharged   string
	RateCode, BlockCode, Status string
	Shared                      int
	Room                        string // roomStay.roomId (rsv.json stayInfoType); read for in-house tracking (37j)
}

// trackingLimit is the page size of Oracle's sample "get Hotel Reservations -> Future Arrivals".
const trackingLimit = 100

// trackingPages bounds one month's search: 100 pages of 100.
const trackingPages = 100

// ReservationsByArrival reads every reservation arriving in [from, to] (getHotelReservations
// by arrivalStartDate/arrivalEndDate, Oracle sample "Future Arrivals"), one calendar month at a
// time and page by page. Only GETs: the caller passes a read-only client.
func (c *Client) ReservationsByArrival(ctx context.Context, from, to time.Time) ([]TrackedReservation, error) {
	var out []TrackedReservation
	for start := from; !start.After(to); {
		end := time.Date(start.Year(), start.Month()+1, 0, 0, 0, 0, 0, time.UTC) // last day of the month
		if end.After(to) {
			end = to
		}
		rows, err := c.reservationsArriving(ctx, start, end)
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
		start = end.AddDate(0, 0, 1)
	}
	return out, nil
}

func (c *Client) reservationsArriving(ctx context.Context, from, to time.Time) ([]TrackedReservation, error) {
	const op = "getHotelReservations"
	start, end := openapi_types.Date{Time: from}, openapi_types.Date{Time: to}
	systems, limit := []string{"PMSID"}, trackingLimit
	var out []TrackedReservation
	for page := 0; page < trackingPages; page++ {
		offset := page * limit
		p := &rsv.GetHotelReservationsParams{ArrivalStartDate: &start, ArrivalEndDate: &end,
			ResvExternalReferencesToFetch: &systems, Limit: &limit, Offset: &offset}
		var body trackingPage
		resp, err := c.rsv.GetHotelReservations(ctx, c.cfg.HotelID, p)
		if resp != nil && resp.StatusCode == http.StatusNoContent {
			resp.Body.Close()
			return out, nil
		}
		if err := decode(op, &body)(resp, err); err != nil {
			return nil, err
		}
		if body.Reservations == nil {
			return out, nil
		}
		for _, ri := range body.Reservations.ReservationInfo {
			out = append(out, ri.tracked())
		}
		if !body.Reservations.HasMore || len(body.Reservations.ReservationInfo) == 0 {
			return out, nil
		}
	}
	return nil, fmt.Errorf("%s: more than %d reservations arrive from %s to %s", op, trackingPages*trackingLimit,
		from.Format("2006-01-02"), to.Format("2006-01-02"))
}

// ReservationsInHouse reads every reservation OPERA Cloud has in house (getHotelReservations
// with searchType InHouse, as the guest ledger's room search; phase 37j), page by page, with
// the PMSID. Only GETs: the caller passes a read-only client.
func (c *Client) ReservationsInHouse(ctx context.Context) ([]TrackedReservation, error) {
	const op = "getHotelReservations"
	search, systems, limit := rsv.GetHotelReservationsParamsSearchTypeInHouse, []string{"PMSID"}, trackingLimit
	var out []TrackedReservation
	for page := 0; page < trackingPages; page++ {
		offset := page * limit
		p := &rsv.GetHotelReservationsParams{SearchType: &search, ResvExternalReferencesToFetch: &systems, Limit: &limit, Offset: &offset}
		var body trackingPage
		resp, err := c.rsv.GetHotelReservations(ctx, c.cfg.HotelID, p)
		if resp != nil && resp.StatusCode == http.StatusNoContent {
			resp.Body.Close()
			return out, nil
		}
		if err := decode(op, &body)(resp, err); err != nil {
			return nil, err
		}
		if body.Reservations == nil {
			return out, nil
		}
		for _, ri := range body.Reservations.ReservationInfo {
			out = append(out, ri.tracked())
		}
		if !body.Reservations.HasMore || len(body.Reservations.ReservationInfo) == 0 {
			return out, nil
		}
	}
	return nil, fmt.Errorf("%s: more than %d reservations in house", op, trackingPages*trackingLimit)
}

type trackingPage struct {
	Reservations *struct {
		ReservationInfo []trackingInfo `json:"reservationInfo"`
		HasMore         bool           `json:"hasMore"`
	} `json:"reservations"`
}

type trackingInfo struct {
	ReservationIDList  []idEntry `json:"reservationIdList"`
	ExternalReferences []struct {
		ID        string `json:"id"`
		IDContext string `json:"idContext"`
	} `json:"externalReferences"`
	ReservationStatus string `json:"reservationStatus"`
	RoomStay          struct {
		ArrivalDate      string `json:"arrivalDate"`
		DepartureDate    string `json:"departureDate"`
		RoomType         string `json:"roomType"`
		RoomTypeCharged  string `json:"roomTypeCharged"`
		RatePlanCode     string `json:"ratePlanCode"`
		RoomID           string `json:"roomId"`
		ReservationBlock *struct {
			BlockIDList []idEntry `json:"blockIdList"`
		} `json:"reservationBlock"`
	} `json:"roomStay"`
	SharedGuests []struct{} `json:"sharedGuests"` // counted only: the entries hold guest names
}

func (ri trackingInfo) tracked() TrackedReservation {
	rs := ri.RoomStay
	t := TrackedReservation{Arrival: rs.ArrivalDate, Departure: rs.DepartureDate, RoomType: rs.RoomType,
		RoomTypeCharged: rs.RoomTypeCharged, RateCode: rs.RatePlanCode, Status: ri.ReservationStatus, Shared: len(ri.SharedGuests), Room: rs.RoomID}
	for _, e := range ri.ReservationIDList {
		switch {
		case strings.EqualFold(e.Type, "Reservation") && t.ID == "":
			t.ID = e.ID
		case strings.EqualFold(e.Type, "Confirmation") && t.Confirmation == "":
			t.Confirmation = e.ID
		}
	}
	for _, e := range ri.ExternalReferences {
		if strings.EqualFold(e.IDContext, "PMSID") {
			t.PMSID = strings.TrimSpace(e.ID)
		}
	}
	if rs.ReservationBlock != nil {
		for _, e := range rs.ReservationBlock.BlockIDList {
			if strings.EqualFold(e.Type, "BlockCode") {
				t.BlockCode = e.ID
			}
		}
	}
	return t
}

// ReservationsByConfirmation returns the hotel's reservations with this OPERA Cloud
// confirmation number (getHotelReservations with confirmationNumberList, a parameter of the
// operation in rsv.json; records resolved by hand, phase 23c). Only a reservation whose answer
// shows that confirmation number counts, so a filter the server ignored cannot pass for a
// match; the caller treats several as an error. A GET: the caller passes a read-only client.
func (c *Client) ReservationsByConfirmation(ctx context.Context, confirmation string) ([]TrackedReservation, error) {
	const op = "getHotelReservations"
	nos, systems, limit := []string{confirmation}, []string{"PMSID"}, searchLimit
	p := &rsv.GetHotelReservationsParams{ConfirmationNumberList: &nos, ResvExternalReferencesToFetch: &systems, Limit: &limit}
	var body trackingPage
	resp, err := c.rsv.GetHotelReservations(ctx, c.cfg.HotelID, p)
	if resp != nil && resp.StatusCode == http.StatusNoContent {
		resp.Body.Close()
		return nil, nil
	}
	if err := decode(op, &body)(resp, err); err != nil {
		return nil, err
	}
	if body.Reservations == nil {
		return nil, nil
	}
	var out []TrackedReservation
	for _, ri := range body.Reservations.ReservationInfo {
		if t := ri.tracked(); strings.TrimSpace(t.Confirmation) == strings.TrimSpace(confirmation) {
			out = append(out, t)
		}
	}
	return out, nil
}
