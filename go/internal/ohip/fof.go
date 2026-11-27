package ohip

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"

	"oxi2ohip/internal/ohip/gen/rsv"
)

// ReservationStay is a cloud reservation's status (e.g. "Reserved", "InHouse") and the room
// it holds ("" when none), read before and after a check-in.
type ReservationStay struct {
	Status       string
	Room         string
	Confirmation string // the OPERA Cloud confirmation number ("" when the answer has none)
	Guest        string // the primary guest's profile ID, else the first guest's ("" when none)
	Arrival      string // roomStay arrivalDate, YYYY-MM-DD ("" when the answer has none)
}

// GetReservationStay reads the status and the room of a cloud reservation (getReservation).
func (c *Client) GetReservationStay(ctx context.Context, reservationID string) (ReservationStay, error) {
	const op = "getReservation"
	fetch := []rsv.GetReservationParamsFetchInstructions{rsv.GetReservationParamsFetchInstructionsReservation}
	var body struct {
		Reservations struct {
			Reservation []struct {
				ReservationStatus string    `json:"reservationStatus"`
				ReservationIDList []idEntry `json:"reservationIdList"`
				ReservationGuests []struct {
					Primary     bool `json:"primary"`
					ProfileInfo struct {
						ProfileIDList []idEntry `json:"profileIdList"`
					} `json:"profileInfo"`
				} `json:"reservationGuests"`
				RoomStay struct {
					ArrivalDate     string `json:"arrivalDate"`
					CurrentRoomInfo struct {
						RoomID string `json:"roomId"`
					} `json:"currentRoomInfo"`
					RoomRates []struct {
						RoomID string `json:"roomId"`
					} `json:"roomRates"`
				} `json:"roomStay"`
			} `json:"reservation"`
		} `json:"reservations"`
	}
	if err := decode(op, &body)(c.rsv.GetReservation(ctx, c.cfg.HotelID, reservationID, &rsv.GetReservationParams{FetchInstructions: &fetch})); err != nil {
		return ReservationStay{}, err
	}
	if len(body.Reservations.Reservation) == 0 {
		return ReservationStay{}, fmt.Errorf("%s: reservation %s not in the answer", op, reservationID)
	}
	r := body.Reservations.Reservation[0]
	out := ReservationStay{Status: r.ReservationStatus, Room: r.RoomStay.CurrentRoomInfo.RoomID, Arrival: r.RoomStay.ArrivalDate}
	for _, id := range r.ReservationIDList {
		if strings.EqualFold(id.Type, "Confirmation") && out.Confirmation == "" {
			out.Confirmation = id.ID
		}
	}
	for _, rr := range r.RoomStay.RoomRates {
		if out.Room == "" {
			out.Room = rr.RoomID
		}
	}
	for _, g := range r.ReservationGuests {
		if id := profileID(g.ProfileInfo.ProfileIDList); id != "" && (g.Primary || out.Guest == "") {
			out.Guest = id
			if g.Primary {
				break
			}
		}
	}
	return out, nil
}

// AssignRoom puts a cloud reservation in a room (postRoomAssignment).
func (c *Client) AssignRoom(ctx context.Context, reservationID string, body []byte) error {
	ctx = tagged(ctx, "postRoomAssignment", body, reservationID)
	const op = "postRoomAssignment"
	return noContent(op)(c.fof.PostRoomAssignmentWithBody(ctx, c.cfg.HotelID, reservationID, "application/json", bytes.NewReader(body)))
}

// CheckIn checks a cloud reservation in (postCheckIn).
func (c *Client) CheckIn(ctx context.Context, reservationID string, body []byte) error {
	ctx = tagged(ctx, "postCheckIn", body, reservationID)
	const op = "postCheckIn"
	return noContent(op)(c.fof.PostCheckInWithBody(ctx, c.cfg.HotelID, reservationID, "application/json", bytes.NewReader(body)))
}

// noContent turns a call whose answer body is not needed into an error: transport errors and
// non-2xx answers (with OHIP's problem text).
func noContent(op string) func(*http.Response, error) error {
	return func(resp *http.Response, err error) error {
		if err != nil {
			return fmt.Errorf("%s: %w", op, err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			return &HTTPError{Op: op, Status: resp.StatusCode, Detail: problemText(b)}
		}
		return nil
	}
}
