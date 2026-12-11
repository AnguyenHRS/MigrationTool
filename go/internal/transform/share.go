package transform

import (
	"strconv"
	"strings"

	"oxi2ohip/internal/oxi"
)

// ShareLeg is what one V5 reservation says about its share (decisions.md 2026-10-16).
type ShareLeg struct {
	Partner string // V5 reservation ID of the other leg (the first one named), from RoomStay/mfshareCode
	Leg     string // leg number after the dot ("1"), "" when absent
	// Partners: every other leg the code names, in its order. A share of N legs lists the
	// N-1 others on each leg ("956653.1,958655.1,958659.1", phase 18j); a pair has one.
	Partners []string
	// Rated: the leg carries a rate amount. The rated leg is the main sharer; the other one
	// (V5 rate code SHARE, amount 0) joins it. When both legs of a pair are rated (V5 Split or
	// Full, phase 18d), the lower V5 ID is the main leg and each keeps its own amounts.
	Rated bool
	Room  string // V5 room number (RoomStay/roomID), "" when none
	// ShareRate: the leg's V5 rate code is a share rate (IsShareRate). When no leg carries an
	// amount (a HOUSE or complimentary main leg), the share-rate legs are the ones that join.
	ShareRate bool
}

// ShareDistributionEntire keeps the V5 amounts: the main leg carries the whole rate and the
// joining leg none (decisions.md 2026-10-16; checked on UAT before 8c closes). Two fixed-rate
// legs that both carry a rate keep their own amounts (UAT HRSSG 2026-11-30, stored as Full;
// phase 18d).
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

// Share reads RoomStay/mfshareCode: "<partner V5 reservation ID>.<leg>", or a comma-separated
// list of them on a leg of a share of three or more (phase 18j). ok is false when the
// reservation is not shared. mfShareAction is not used: it is NA on every leg of the export.
func Share(x *oxi.Reservation) (ShareLeg, bool) {
	if x == nil || len(x.RoomStays) == 0 {
		return ShareLeg{}, false
	}
	rs := &x.RoomStays[0]
	sh := ShareLeg{Room: trim(rs.RoomID)}
	for _, part := range strings.Split(rs.ShareCode, ",") {
		partner, leg, _ := strings.Cut(trim(part), ".")
		if partner = trim(partner); partner == "" {
			continue
		}
		if len(sh.Partners) == 0 {
			sh.Partner, sh.Leg = partner, trim(leg)
		}
		if !contains(sh.Partners, partner) {
			sh.Partners = append(sh.Partners, partner)
		}
	}
	if sh.Partner == "" {
		return ShareLeg{}, false
	}
	for _, p := range rs.RatePlans {
		sh.ShareRate = sh.ShareRate || IsShareRate(p.RatePlanCode)
		for _, r := range p.Rates {
			if r.Amount == nil {
				continue
			}
			if v, err := strconv.ParseFloat(trim(r.Amount.ValueNum), 64); err == nil && v != 0 {
				sh.Rated = true
			}
		}
	}
	return sh, true
}

// ShareRatePlanCode is the V5 rate code of a joining share leg (amount 0), as V5 exports the
// legs of a share before arrival; it goes through RatePlanMapping like any other code.
const ShareRatePlanCode = "SHARE"

// IsShareRate tells whether a V5 rate code is a share rate: SHARE, or SHARE with a currency
// behind it (SHAREUSD, hotel SB; phase 18j). Hotels name it per currency, so the prefix decides.
func IsShareRate(code string) bool {
	return strings.HasPrefix(strings.ToUpper(trim(code)), ShareRatePlanCode)
}

// EmbeddedSharers splits an in-house share message (phase 18f). Once a share is checked in,
// V5 (OXI FULL OPERA SHARES = NS/NU) sends one message for all its legs: each sharer is a
// further ResGuest with its own reservationID, not listed in RoomStay/resGuestRPHs, its
// profiles at its profileRPHs, and the rates on the main guest only. Each sharer becomes a V5
// reservation of its own, as its pre-arrival message was: the main leg's room stay with its
// own dates, 0 adults, rate code SHARE at 0, mfshareCode naming the main leg. Comments,
// traces, alerts, routing, packages, fixed charges and items stay with the main leg. host is
// x without the sharers and their profiles; with no sharer it is x itself.
//
// V5 copies the main leg's PMSID onto each embedded sharer (PDXSIN, 2026-11-24). With ownPMSID
// (setting sharerOwnPMSID, phase 35e) the sharer's PMSID is set to its own reservation ID
// (phase 35d), and pmsidFixed names the sharers changed so the caller says it once per run,
// not once per sharer. Without it the references stay as exported and the transform reports
// the sharer as an error.
func EmbeddedSharers(x *oxi.Reservation, ownPMSID bool) (host *oxi.Reservation, sharers []*oxi.Reservation, ps []Problem, pmsidFixed []string) {
	if x == nil || len(x.RoomStays) == 0 || len(x.ResGuests) < 2 {
		return x, nil, nil, nil
	}
	b := &builder{}
	mainID := trim(x.ReservationID)
	rs := x.RoomStays[0]
	onStay := map[string]bool{}
	for _, r := range strings.Split(rs.ResGuestRPHs, ",") {
		onStay[trim(r)] = true
	}
	// V5 does not always list the main guest first (PDXSIN 6249280: a sharer at index 0, the
	// main guest second, resGuestRPHs naming it). The main guest goes first in the host, as the
	// reservation transform reads its guest, references and transport from the first one.
	mainIdx := mainResGuest(x.ResGuests, mainID, onStay)
	keepGuests := []oxi.ResGuest{x.ResGuests[mainIdx]}
	var sharerGuests []oxi.ResGuest
	for i, g := range x.ResGuests {
		id := trim(g.ReservationID)
		switch {
		case i == mainIdx:
			// already first
		case id == "" || id == mainID:
			keepGuests = append(keepGuests, g) // an accompanying guest
		case onStay[trim(g.ResGuestRPH)]:
			b.ps.add(SeverityWarning, "ResGuests/ResGuest/reservationID", id, "guest with its own reservation ID but on the room stay: not migrated as a sharer")
			keepGuests = append(keepGuests, g)
		default:
			sharerGuests = append(sharerGuests, g)
		}
	}
	if len(sharerGuests) == 0 {
		return x, nil, b.ps, nil
	}
	// profile looks a ResProfile up by its resProfileRPH, else by its position.
	profile := func(rph string) (oxi.ResProfile, bool) {
		for _, p := range x.ResProfiles {
			if trim(p.ResProfileRPH) == rph {
				return p, true
			}
		}
		if n, err := strconv.Atoi(rph); err == nil && n >= 0 && n < len(x.ResProfiles) && trim(x.ResProfiles[n].ResProfileRPH) == "" {
			return x.ResProfiles[n], true
		}
		return oxi.ResProfile{}, false
	}
	rphs := func(g oxi.ResGuest) []string {
		var out []string
		for _, r := range strings.Split(g.ProfileRPHs, ",") {
			if r = trim(r); r != "" {
				out = append(out, r)
			}
		}
		return out
	}
	// pick copies the profiles of guests, renumbered from 0, and points each guest at its copies.
	pick := func(guests []oxi.ResGuest) ([]oxi.ResGuest, []oxi.ResProfile) {
		var profs []oxi.ResProfile
		at := map[string]string{} // old RPH -> new RPH
		out := make([]oxi.ResGuest, len(guests))
		for i, g := range guests {
			var mine []string
			for _, r := range rphs(g) {
				if _, ok := at[r]; !ok {
					p, found := profile(r)
					if !found {
						b.ps.add(SeverityError, "ResGuests/ResGuest/profileRPHs", r, "guest names a profile that is not in ResProfiles")
						continue
					}
					at[r] = strconv.Itoa(len(profs))
					p.ResProfileRPH = at[r]
					profs = append(profs, p)
				}
				mine = append(mine, at[r])
			}
			g.ProfileRPHs = strings.Join(mine, ", ")
			out[i] = g
		}
		return out, profs
	}

	h := *x
	h.ResGuests, h.ResProfiles = pick(keepGuests)
	host = &h
	for _, g := range sharerGuests {
		id := trim(g.ReservationID)
		g.ResGuestRPH = "0"
		if ownPMSID {
			var fixed bool
			g.References, fixed = ownPMSIDRefs(g.References, id)
			if fixed {
				pmsidFixed = append(pmsidFixed, id)
			}
		}
		s := oxi.Reservation{
			XMLName: x.XMLName, ReservationAction: x.ReservationAction, ShareAction: x.ShareAction, Label: x.Label,
			ReservationID: id, ReservationOriginatorCode: x.ReservationOriginatorCode, OriginalBookingDate: x.OriginalBookingDate,
			HotelCode: x.HotelCode, ResCreditCards: x.ResCreditCards, Image: x.Image,
		}
		s.ResGuests, s.ResProfiles = pick([]oxi.ResGuest{g})
		span := g.InHouseTimeSpan
		if span == nil {
			span = rs.TimeSpan
		}
		zero := []oxi.GuestCount{{AgeQualifyingCode: "ADULT", Count: "0"}, {AgeQualifyingCode: "CHILD", Count: "0"}}
		s.StayDateRange, s.GuestCounts = span, zero
		stay := oxi.RoomStay{
			ReservationAction: rs.ReservationAction, ShareAction: rs.ShareAction, ReservationActionType: rs.ReservationActionType,
			ReservationStatusType: rs.ReservationStatusType, TimeSpan: span, GuestCounts: zero,
			GuaranteeInfo: rs.GuaranteeInfo, PaymentInstructions: rs.PaymentInstructions,
			MarketSegmentCode: rs.MarketSegmentCode, ChannelCode: rs.ChannelCode, SourceCode: rs.SourceCode,
			ConfidentialRate: rs.ConfidentialRate, RoomID: rs.RoomID, RoomInventoryCode: rs.RoomInventoryCode,
			RoomStayRPH: rs.RoomStayRPH, InventoryBlockCode: rs.InventoryBlockCode,
			ResGuestRPHs: "0", ShareCode: mainID + ".1",
		}
		var currency string
		if len(rs.RatePlans) > 0 && len(rs.RatePlans[0].Rates) > 0 && rs.RatePlans[0].Rates[0].Amount != nil {
			currency = rs.RatePlans[0].Rates[0].Amount.CurrencyCode
		}
		plan := oxi.RatePlan{RatePlanCode: ShareRatePlanCode, TimeSpan: span, Rates: []oxi.Rate{{
			RateBasisTimeUnitType: "DAY", Amount: &oxi.Amount{CurrencyCode: currency, ValueNum: "0"}, TimeSpan: span, Adults: "0", Children: "0",
		}}}
		if len(rs.RatePlans) > 0 {
			plan.MarketCode, plan.SourceCode = rs.RatePlans[0].MarketCode, rs.RatePlans[0].SourceCode
		}
		stay.RatePlans = []oxi.RatePlan{plan}
		s.RoomStays = []oxi.RoomStay{stay}
		sharers = append(sharers, &s)
	}
	return host, sharers, b.ps, pmsidFixed
}

// mainResGuest finds the main guest of a share message: the guest with the message's own
// reservation ID, else the first guest on the room stay, else the first guest.
func mainResGuest(guests []oxi.ResGuest, mainID string, onStay map[string]bool) int {
	for i, g := range guests {
		if trim(g.ReservationID) == mainID {
			return i
		}
	}
	for i, g := range guests {
		if onStay[trim(g.ResGuestRPH)] {
			return i
		}
	}
	return 0
}

// ownPMSIDRefs returns a copy of refs whose PMSID references carry id (the slice is shared
// with the message the sharer came from, so it is never changed in place); fixed tells
// whether one differed.
func ownPMSIDRefs(refs []oxi.Reference, id string) (out []oxi.Reference, fixed bool) {
	out = append([]oxi.Reference(nil), refs...)
	for i := range out {
		if strings.EqualFold(trim(out[i].Type), "PMSID") && trim(out[i].ReferenceNumber) != id {
			out[i].ReferenceNumber = id
			fixed = true
		}
	}
	return out, fixed
}

// ShareRoom maps a share's V5 room to the cloud room the legs are put in after the combine
// (phase 18b). The joining leg is created without it, so its mapping problems are reported here.
func ShareRoom(room string, opt ReservationOptions) (string, []Problem) {
	b := &builder{res: opt.Resolver}
	return b.code(mapRoom, "RoomStay/roomID", room, SeverityError), b.ps
}
