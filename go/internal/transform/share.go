package transform

import (
	"strconv"
	"strings"

	"oxi2ohip/internal/oxi"
)

// ShareLeg is what one V5 reservation says about its share (decisions.md 2026-10-16).
type ShareLeg struct {
	Partner string // V5 reservation ID of the other leg, from RoomStay/mfshareCode
	Leg     string // leg number after the dot ("1"), "" when absent
	// Rated: the leg carries a rate amount. The rated leg is the main sharer; the other one
	// (V5 rate code SHARE, amount 0) joins it.
	Rated bool
}

// ShareDistributionEntire keeps the V5 amounts: the main leg carries the whole rate and the
// joining leg none (decisions.md 2026-10-16; checked on UAT before 8c closes).
const ShareDistributionEntire = "Entire"

// CombineShareRequest is the postCombineShareReservations body (rsv.json
// combineShareReservations): the path names the main leg, existingReservationId the leg that
// joins it.
type CombineShareRequest struct {
	Criteria CombineShareCriteria `json:"criteria"`
}

type CombineShareCriteria struct {
	CombineShareInstruction CombineShareInstruction `json:"combineShareInstruction"`
	ExistingReservationID   IDRef                   `json:"existingReservationId"`
	HotelID                 string                  `json:"hotelId"`
}

type CombineShareInstruction struct {
	DistributionType string `json:"distributionType"`
}

// CombineShare builds the request that joins the cloud reservation joinID to the main leg.
func CombineShare(hotelID, joinID string) CombineShareRequest {
	return CombineShareRequest{Criteria: CombineShareCriteria{
		CombineShareInstruction: CombineShareInstruction{DistributionType: ShareDistributionEntire},
		ExistingReservationID:   IDRef{ID: joinID, Type: "Reservation"},
		HotelID:                 hotelID,
	}}
}

// Share reads RoomStay/mfshareCode ("<partner V5 reservation ID>.<leg>"); ok is false when the
// reservation is not shared. mfShareAction is not used: it is NA on both legs of the export.
func Share(x *oxi.Reservation) (ShareLeg, bool) {
	if x == nil || len(x.RoomStays) == 0 {
		return ShareLeg{}, false
	}
	rs := &x.RoomStays[0]
	code := trim(rs.ShareCode)
	if code == "" {
		return ShareLeg{}, false
	}
	partner, leg, _ := strings.Cut(code, ".")
	sh := ShareLeg{Partner: trim(partner), Leg: trim(leg)}
	for _, p := range rs.RatePlans {
		for _, r := range p.Rates {
			if r.Amount == nil {
				continue
			}
			if v, err := strconv.ParseFloat(trim(r.Amount.ValueNum), 64); err == nil && v != 0 {
				sh.Rated = true
			}
		}
	}
	return sh, sh.Partner != ""
}
