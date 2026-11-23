package ohip

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"oxi2ohip/internal/ohip/gen/crm"
	"oxi2ohip/internal/ohip/gen/rsv"
)

// ReservationLinks reads the reservations linked to a cloud reservation (getReservation with
// fetchInstructions LinkedReservations; reservation.linkedReservation.reservationInfo[]
// .reservationIdList), for the Update missing data link (phase 24f): the check before
// postReservationLinks and the read-back after it.
func (c *Client) ReservationLinks(ctx context.Context, reservationID string) ([]string, error) {
	const op = "getReservation"
	fetch := []rsv.GetReservationParamsFetchInstructions{rsv.GetReservationParamsFetchInstructionsReservation, rsv.GetReservationParamsFetchInstructionsLinkedReservations}
	var body struct {
		Reservations struct {
			Reservation []struct {
				LinkedReservation struct {
					ReservationInfo []struct {
						ReservationIDList []struct {
							ID   string `json:"id"`
							Type string `json:"type"`
						} `json:"reservationIdList"`
					} `json:"reservationInfo"`
				} `json:"linkedReservation"`
			} `json:"reservation"`
		} `json:"reservations"`
	}
	if err := decode(op, &body)(c.rsv.GetReservation(ctx, c.cfg.HotelID, reservationID, &rsv.GetReservationParams{FetchInstructions: &fetch})); err != nil {
		return nil, err
	}
	if len(body.Reservations.Reservation) == 0 {
		return nil, fmt.Errorf("%s %s: no reservation in the answer", op, reservationID)
	}
	var out []string
	for _, r := range body.Reservations.Reservation[0].LinkedReservation.ReservationInfo {
		for _, id := range r.ReservationIDList {
			if id.Type == "" || id.Type == "Reservation" {
				out = append(out, id.ID)
			}
		}
	}
	return out, nil
}

// AddReservationLink sends one postReservationLinks body (transform.ReservationLinkBody): it
// links reservationID to the reservation the body names (phase 24f).
func (c *Client) AddReservationLink(ctx context.Context, reservationID string, body []byte) error {
	ctx = tagged(ctx, "postReservationLinks", body, reservationID)
	return noContent("postReservationLinks")(c.rsv.PostReservationLinksWithBody(ctx, c.cfg.HotelID, reservationID, "application/json", bytes.NewReader(body)))
}

// ProfileType reads a cloud profile's type (profileDetails.profileType: Guest, Company, Agent,
// Source, Contact, ...), for a relationship's sides (phase 24f).
func (c *Client) ProfileType(ctx context.Context, profileID string) (string, error) {
	const op = "getProfile"
	fetch := []crm.GetProfileParamsFetchInstructions{crm.GetProfileParamsFetchInstructionsProfile}
	hotel := c.cfg.HotelID
	var body struct {
		ProfileDetails struct {
			ProfileType string `json:"profileType"`
		} `json:"profileDetails"`
	}
	if err := decode(op, &body)(c.crm.GetProfile(ctx, profileID, &crm.GetProfileParams{HotelId: &hotel, FetchInstructions: &fetch})); err != nil {
		return "", err
	}
	if body.ProfileDetails.ProfileType == "" {
		return "", fmt.Errorf("%s %s: no profile type in the answer", op, profileID)
	}
	return body.ProfileDetails.ProfileType, nil
}

// ReservationCurrency reads the currency of a cloud reservation's rate (the first currencyCode
// of its room stay), for a fixed charge's CURRENCY (phase 24f).
func (c *Client) ReservationCurrency(ctx context.Context, reservationID string) (string, error) {
	raw, err := c.ReservationForUpdate(ctx, reservationID)
	if err != nil {
		return "", err
	}
	var r struct {
		RoomStay json.RawMessage `json:"roomStay"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return "", fmt.Errorf("getReservation answer: %w", err)
	}
	return firstCurrency(r.RoomStay), nil
}

// firstCurrency finds the first "currencyCode" value anywhere in raw.
func firstCurrency(raw json.RawMessage) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return ""
	}
	var walk func(x any) string
	walk = func(x any) string {
		switch t := x.(type) {
		case map[string]any:
			if s, ok := t["currencyCode"].(string); ok && s != "" {
				return s
			}
			for _, y := range t {
				if s := walk(y); s != "" {
					return s
				}
			}
		case []any:
			for _, y := range t {
				if s := walk(y); s != "" {
					return s
				}
			}
		}
		return ""
	}
	return walk(v)
}
