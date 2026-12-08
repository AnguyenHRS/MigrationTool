package transform

import (
	"strings"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/oxi"
)

// statusCancelled is the V5 RoomStay reservationStatusType of a cancelled reservation.
const statusCancelled = "CANCELED"

// cancelField is where a cancelled reservation's problems point.
const cancelField = "mfCancellationCode"

// Cancelled reports whether a V5 reservation is cancelled (RoomStay reservationStatusType
// CANCELED).
func Cancelled(x *oxi.Reservation) bool {
	return x != nil && len(x.RoomStays) > 0 && strings.EqualFold(trim(x.RoomStays[0].ReservationStatusType), statusCancelled)
}

// Cancellation is what a V5 cancelled reservation says about its cancellation
// (decisions.md 2026-10-24).
type Cancellation struct {
	Arrival     string // YYYY-MM-DD
	Description string // the V5 cancellation comment
	Number      string // the V5 cancellation number (cancellationID)
	Reason      string // cloud cancellation reason (CancellationReasonCodesMapping); "" with an error problem
}

// Cancel reads the cancellation of a V5 reservation cancelled in V5; ok is false for any other
// reservation, and when opt.CancellationSync is off (the create then reports the status). The
// reservation is created as Reserved when it is not in the cloud yet, then cancelled by the
// post-phase.
func Cancel(x *oxi.Reservation, opt ReservationOptions) (Cancellation, []Problem, bool) {
	if !opt.CancellationSync || !Cancelled(x) {
		return Cancellation{}, nil, false
	}
	b := &builder{res: opt.Resolver, loc: opt.Location}
	arrival, _ := b.stayDates(x, &x.RoomStays[0])
	b.ps = nil // its problems are the reservation's, reported there
	c := Cancellation{Arrival: arrival, Description: trim(x.CancellationComment), Number: trim(x.CancellationID)}
	switch {
	case trim(x.CancellationCode) != "": // a V5 code wins; unmapped = error, never the default
		c.Reason = b.code(mapping.CancellationReasonFile, cancelField, x.CancellationCode, SeverityError)
	case opt.DefaultCancellationReason != "":
		c.Reason = b.cancelDefault(opt.DefaultCancellationReason)
	default:
		b.ps.add(SeverityError, cancelField, "", "cancelled reservation has no cancellation code; OPERA Cloud needs a reason (set defaultCancellationReason)")
	}
	return c, b.ps, true
}

// cancelDefault is the reason of a V5 cancellation without a code (phase 42b): the setting, with
// a warning. With the catalogue loaded it must be one of the hotel's cancellation reasons (hard
// rule 1: never an unknown code), so the error comes before posting.
func (b *builder) cancelDefault(code string) string {
	if c := b.res.Catalogue; c != nil && c.Len(catalogue.ListCancellationReasons) > 0 && !c.Has(catalogue.ListCancellationReasons, code) {
		b.ps.add(SeverityError, cancelField, code, "defaultCancellationReason "+code+" is not a cancellation reason in OPERA Cloud")
		return ""
	}
	b.ps.add(SeverityWarning, cancelField, "", "no cancellation code in V5: using defaultCancellationReason "+code)
	return code
}

// NotCreated reports whether a cancelled reservation is never created: its arrival is before
// the business date, which OPERA Cloud refuses (BLK00093). It is cancelled only when it is in
// the cloud already.
func (c Cancellation) NotCreated(businessDate string) bool {
	return businessDate != "" && c.Arrival != "" && c.Arrival < businessDate
}

// CancelRequest is the postCancelReservation body (rsv.json cancelReservation).
type CancelRequest struct {
	Reason       CancelReason       `json:"reason"`
	Reservations []CancelledVersion `json:"reservations"`
}

type CancelReason struct {
	Code        string `json:"code"`
	Description string `json:"description,omitempty"`
}

// CancelledVersion is one reservation of the request (rsv.json cancelReservationType).
// externalCancellationId keeps the V5 cancellation number as the cloud's cancellation number.
type CancelledVersion struct {
	ExternalCancellationID string  `json:"externalCancellationId,omitempty"`
	HotelID                string  `json:"hotelId"`
	ReservationIDList      []IDRef `json:"reservationIdList"`
}

// CancelBody builds the cancel request for the cloud reservation.
func CancelBody(hotelID, cloudID string, c Cancellation) CancelRequest {
	return CancelRequest{
		Reason: CancelReason{Code: c.Reason, Description: c.Description},
		Reservations: []CancelledVersion{{
			ExternalCancellationID: c.Number, HotelID: hotelID,
			ReservationIDList: []IDRef{{ID: cloudID, Type: "Reservation"}},
		}},
	}
}

// ReinstateRequest is the putReinstateReservation body (rsv.json, phase 59f): the Oracle Postman
// sample's fields plus overrideRates and overrideInventory. UAT HRSSG 2026-12-08 (1061664, RACK
// with no rate schedule, fixed rate 150): without overrideRates OPERA refused it, HTTP 400 "No
// pricing schedule found ..."; with it the reservation was Reserved again with its rate, room
// type, dates and confirmation number unchanged. overrideInventory: user decision 2026-12-08, so
// a room type sold since the cancel does not refuse it.
type ReinstateRequest struct {
	AdditionalReservationIDList []IDRef `json:"additionalReservationIdList"`
	HotelID                     string  `json:"hotelId"`
	OverrideInventory           bool    `json:"overrideInventory"`
	OverrideRates               bool    `json:"overrideRates"`
	ReservationIDList           []IDRef `json:"reservationIdList"`
}

// ReinstateBody is the body that reinstates cloud reservation cloudID.
func ReinstateBody(hotelID, cloudID string) ReinstateRequest {
	return ReinstateRequest{
		AdditionalReservationIDList: []IDRef{}, HotelID: hotelID, OverrideInventory: true, OverrideRates: true,
		ReservationIDList: []IDRef{{ID: cloudID, Type: "Reservation"}},
	}
}
