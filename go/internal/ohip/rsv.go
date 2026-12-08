package ohip

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"oxi2ohip/internal/ohip/gen/rsv"
)

// CreateReservation posts a create body ({"reservations": {"reservation": [...]}}) and returns
// the new reservation ID from the Location header. The body may hold a card token; it is
// never logged. Operation postReservation in docs/ohip-specs/property/v1/rsv.json.
func (c *Client) CreateReservation(ctx context.Context, body []byte) (string, error) {
	ctx = tagged(ctx, "postReservation", body, "")
	return created("postReservation")(c.rsv.PostReservationWithBody(ctx, c.cfg.HotelID, "application/json", bytes.NewReader(body)))
}

// ReinstateReservation reinstates a cancelled cloud reservation (putReinstateReservation in
// rsv.json, phase 59f) and returns the answer as OHIP sent it (nil when empty). The caller reads
// the reservation first and back: a 2xx is not proof of the status.
func (c *Client) ReinstateReservation(ctx context.Context, reservationID string, body []byte) (json.RawMessage, error) {
	ctx = tagged(ctx, "putReinstateReservation", body, reservationID)
	const op = "putReinstateReservation"
	resp, err := c.rsv.PutReinstateReservationWithBody(ctx, c.cfg.HotelID, reservationID, "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, fmt.Errorf("%s: read response: %w", op, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, &HTTPError{Op: op, Status: resp.StatusCode, Detail: problemText(raw)}
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	return raw, nil
}

// CancelReservation cancels a cloud reservation (postCancelReservation in rsv.json) and
// returns the cancellation number of the answer ("" when it has none). A POST: never repeated
// by the retry, so the caller reads the reservation first.
func (c *Client) CancelReservation(ctx context.Context, reservationID string, body []byte) (string, error) {
	ctx = tagged(ctx, "postCancelReservation", body, reservationID)
	const op = "postCancelReservation"
	var out struct {
		CxlActivityLog []struct {
			CancellationIDList []idEntry `json:"cancellationIdList"`
		} `json:"cxlActivityLog"`
	}
	resp, err := c.rsv.PostCancelReservationWithBody(ctx, c.cfg.HotelID, reservationID, "application/json", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("%s: %w", op, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return "", fmt.Errorf("%s: read response: %w", op, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", &HTTPError{Op: op, Status: resp.StatusCode, Detail: problemText(raw)}
	}
	if len(bytes.TrimSpace(raw)) == 0 || json.Unmarshal(raw, &out) != nil {
		return "", nil // cancelled; the caller reads the reservation back
	}
	for _, l := range out.CxlActivityLog {
		for _, id := range l.CancellationIDList {
			if id.ID != "" {
				return id.ID, nil
			}
		}
	}
	return "", nil
}

// FindReservations returns the IDs of the hotel's reservations that carry the external
// reference id with idContext extSystem (the duplicate check uses PMSID = V5 reservation ID).
// The references of that system are asked for (UAT lists only OPERA and GUESTID otherwise)
// and, when a result shows them, one must equal id, so a filter the server ignored cannot
// pass for a match; the caller treats several IDs as an error.
// Operation getHotelReservations in rsv.json.
func (c *Client) FindReservations(ctx context.Context, extSystem, id string) ([]string, error) {
	const op = "getHotelReservations"
	ids, systems, limit := []string{id}, []string{extSystem}, searchLimit
	p := &rsv.GetHotelReservationsParams{
		ExternalReferenceIds: &ids, ExternalSystemCodes: &systems, ResvExternalReferencesToFetch: &systems, Limit: &limit,
	}
	var body struct {
		Reservations *struct {
			ReservationInfo []struct {
				ReservationIDList  []idEntry `json:"reservationIdList"`
				ExternalReferences []struct {
					ID        string `json:"id"`
					IDContext string `json:"idContext"`
				} `json:"externalReferences"`
			} `json:"reservationInfo"`
		} `json:"reservations"`
	}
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
	var out []string
	for _, ri := range body.Reservations.ReservationInfo {
		listed, found := false, false
		for _, e := range ri.ExternalReferences {
			if strings.EqualFold(e.IDContext, extSystem) {
				listed = true
				found = found || strings.TrimSpace(e.ID) == id
			}
		}
		if listed && !found {
			continue
		}
		for _, e := range ri.ReservationIDList {
			if strings.EqualFold(e.Type, "Reservation") && e.ID != "" {
				out = append(out, e.ID)
				break
			}
		}
	}
	return out, nil
}

// RoutedFolio identifies one routing of a reservation: a folio routing by its payee and folio
// window, a room routing (to another reservation, phase 17l) by that reservation's ID.
type RoutedFolio struct {
	PayeeID       string
	Window        int
	ToReservation string
}

// ReservationRouting returns the folio and room routings a reservation has. Operation
// getReservation in rsv.json with fetchInstructions=RoutingInstructions.
func (c *Client) ReservationRouting(ctx context.Context, reservationID string) ([]RoutedFolio, error) {
	const op = "getReservation"
	fetch := []rsv.GetReservationParamsFetchInstructions{rsv.GetReservationParamsFetchInstructionsRoutingInstructions}
	var body struct {
		Reservations struct {
			Reservation []struct {
				RoutingInstructions []struct {
					Folio *struct {
						FolioWindowNo int `json:"folioWindowNo"`
						PayeeInfo     struct {
							PayeeID idEntry `json:"payeeId"`
						} `json:"payeeInfo"`
					} `json:"folio"`
					Room *struct {
						ReservationNameID idEntry `json:"reservationNameId"`
					} `json:"room"`
				} `json:"routingInstructions"`
			} `json:"reservation"`
		} `json:"reservations"`
	}
	if err := decode(op, &body)(c.rsv.GetReservation(ctx, c.cfg.HotelID, reservationID, &rsv.GetReservationParams{FetchInstructions: &fetch})); err != nil {
		return nil, err
	}
	var out []RoutedFolio
	for _, r := range body.Reservations.Reservation {
		for _, ri := range r.RoutingInstructions {
			if ri.Folio != nil {
				out = append(out, RoutedFolio{PayeeID: ri.Folio.PayeeInfo.PayeeID.ID, Window: ri.Folio.FolioWindowNo})
			}
			if ri.Room != nil && ri.Room.ReservationNameID.ID != "" {
				out = append(out, RoutedFolio{ToReservation: ri.Room.ReservationNameID.ID})
			}
		}
	}
	return out, nil
}

// CreateRouting adds one folio routing ({"criteria": {hotelId, reservationId, folio, ...}}) to
// a reservation. Operation putRoutingInstructions in docs/ohip-specs/property/v1/csh.json.
// Checked on UAT 2026-10-10: this is the call that stores routing; it answers 200 with an
// empty body, also when it stores nothing, so the caller reads the routing back.
// It adds an entry: a lost answer is not repeated (NoRepeat, phase 32l); the caller reads the
// routing before sending again.
func (c *Client) CreateRouting(ctx context.Context, reservationID string, body []byte) error {
	ctx = tagged(ctx, "putRoutingInstructions", body, reservationID)
	const op = "putRoutingInstructions"
	ctx = NoRepeat(ctx)
	resp, err := c.csh.PutRoutingInstructionsWithBody(ctx, c.cfg.HotelID, reservationID, "application/json", bytes.NewReader(body))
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

// ReservationShares returns the cloud IDs of the reservations sharing with reservationID
// (itself left out). Operation getReservation in rsv.json with fetchInstructions=Shares.
// Checked on UAT 2026-10-16: the sharers come back in sharedGuests[].profileId (type
// Reservation), not in the spec's shares.reservation[], and only when Reservation is fetched
// too; both shapes are read.
func (c *Client) ReservationShares(ctx context.Context, reservationID string) ([]string, error) {
	const op = "getReservation"
	fetch := []rsv.GetReservationParamsFetchInstructions{
		rsv.GetReservationParamsFetchInstructionsReservation, rsv.GetReservationParamsFetchInstructionsShares,
	}
	var body struct {
		Reservations struct {
			Reservation []struct {
				SharedGuests []struct {
					ProfileID idEntry `json:"profileId"`
				} `json:"sharedGuests"`
				Shares *struct {
					Reservation []struct {
						ReservationIDList []idEntry `json:"reservationIdList"`
					} `json:"reservation"`
				} `json:"shares"`
			} `json:"reservation"`
		} `json:"reservations"`
	}
	if err := decode(op, &body)(c.rsv.GetReservation(ctx, c.cfg.HotelID, reservationID, &rsv.GetReservationParams{FetchInstructions: &fetch})); err != nil {
		return nil, err
	}
	var out []string
	add := func(e idEntry) {
		if strings.EqualFold(e.Type, "Reservation") && e.ID != "" && e.ID != reservationID && !slices.Contains(out, e.ID) {
			out = append(out, e.ID)
		}
	}
	for _, r := range body.Reservations.Reservation {
		for _, g := range r.SharedGuests {
			add(g.ProfileID)
		}
		if r.Shares == nil {
			continue
		}
		for _, s := range r.Shares.Reservation {
			for _, e := range s.ReservationIDList {
				add(e)
			}
		}
	}
	return out, nil
}

// CombineShares joins an existing reservation to mainID as a sharer ({"criteria": {hotelId,
// existingReservationId, combineShareInstruction}}). Operation postCombineShareReservations in
// rsv.json; the path reservation is the one joined to. The caller reads the shares back.
func (c *Client) CombineShares(ctx context.Context, mainID string, body []byte) error {
	ctx = tagged(ctx, "postCombineShareReservations", body, mainID)
	const op = "postCombineShareReservations"
	resp, err := c.rsv.PostCombineShareReservationsWithBody(ctx, c.cfg.HotelID, mainID, "application/json", bytes.NewReader(body))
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

// GetReservationRoomStay returns a cloud reservation's room stay as getReservation sends it,
// for the block link (sent back in full) and its read-back.
func (c *Client) GetReservationRoomStay(ctx context.Context, reservationID string) (json.RawMessage, error) {
	const op = "getReservation"
	fetch := []rsv.GetReservationParamsFetchInstructions{rsv.GetReservationParamsFetchInstructionsReservation}
	var body struct {
		Reservations struct {
			Reservation []struct {
				RoomStay json.RawMessage `json:"roomStay"`
			} `json:"reservation"`
		} `json:"reservations"`
	}
	if err := decode(op, &body)(c.rsv.GetReservation(ctx, c.cfg.HotelID, reservationID, &rsv.GetReservationParams{FetchInstructions: &fetch})); err != nil {
		return nil, err
	}
	if len(body.Reservations.Reservation) == 0 || len(body.Reservations.Reservation[0].RoomStay) == 0 {
		return nil, fmt.Errorf("%s: reservation %s has no room stay in the answer", op, reservationID)
	}
	return body.Reservations.Reservation[0].RoomStay, nil
}

// UpdateReservation sends a putReservation body (the block link).
func (c *Client) UpdateReservation(ctx context.Context, reservationID string, body []byte) error {
	ctx = tagged(ctx, "putReservation", body, reservationID)
	return noContent("putReservation")(c.rsv.PutReservationWithBody(ctx, c.cfg.HotelID, reservationID, "application/json", bytes.NewReader(body)))
}

// ReservationForUpdate returns a cloud reservation as getReservation sends it, with the parts
// the update (phase 19c) carries ids over from or checks: comments, traces, alerts, packages,
// preferences, payment methods, inventory items, fixed charges, routing and shares.
func (c *Client) ReservationForUpdate(ctx context.Context, reservationID string) (json.RawMessage, error) {
	const op = "getReservation"
	fetch := []rsv.GetReservationParamsFetchInstructions{
		rsv.GetReservationParamsFetchInstructionsReservation, rsv.GetReservationParamsFetchInstructionsComments,
		rsv.GetReservationParamsFetchInstructionsTraces, rsv.GetReservationParamsFetchInstructionsAlerts,
		rsv.GetReservationParamsFetchInstructionsPackages, rsv.GetReservationParamsFetchInstructionsPreferences,
		rsv.GetReservationParamsFetchInstructionsReservationPaymentMethods, rsv.GetReservationParamsFetchInstructionsInventoryItems,
		rsv.GetReservationParamsFetchInstructionsShares,
	}
	var body struct {
		Reservations struct {
			Reservation []json.RawMessage `json:"reservation"`
		} `json:"reservations"`
	}
	if err := decode(op, &body)(c.rsv.GetReservation(ctx, c.cfg.HotelID, reservationID, &rsv.GetReservationParams{FetchInstructions: &fetch})); err != nil {
		return nil, err
	}
	if len(body.Reservations.Reservation) == 0 {
		return nil, fmt.Errorf("%s %s: no reservation in the answer", op, reservationID)
	}
	return body.Reservations.Reservation[0], nil
}

// BreakShare separates a reservation from its share (deleteShareReservation, rsv.json), as
// Oracle's sample "Reservation Shares > delete Share Reservation" does: no body,
// returnShareReservations=false. Phase 19c: a share whose V5 partner changed.
func (c *Client) BreakShare(ctx context.Context, reservationID string) error {
	ctx = tagged(ctx, "deleteShareReservation", nil, reservationID)
	// overrideRateAvailabilityCheck: without it UAT refused the break of a RACK/NORATE share with
	// "No pricing schedule found for room type … on rate code …" (RSV01491, 2026-11-02).
	no, yes := false, true
	return noContent("deleteShareReservation")(c.rsv.DeleteShareReservation(ctx, c.cfg.HotelID, reservationID,
		&rsv.DeleteShareReservationParams{ReturnShareReservations: &no, OverrideRateAvailabilityCheck: &yes}))
}

// AddReservationComment sends one comment-add putReservation (transform.ResCommentAddBody,
// phase 24c). The body holds the comment text and is never logged.
// It adds: a lost answer is not repeated (NoRepeat).
func (c *Client) AddReservationComment(ctx context.Context, reservationID string, body []byte) error {
	return c.UpdateReservation(NoRepeat(ctx), reservationID, body)
}
