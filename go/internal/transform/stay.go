package transform

import (
	"sort"
	"strconv"
	"strings"

	"oxi2ohip/internal/oxi"
)

// StayOptions configure the stay transformer (phase 12, decisions.md 2026-10-24).
type StayOptions struct {
	Resolver Resolver
	HotelID  string
	// ProfileID gives the cloud profile ID for a V5 profile ID. Nil: the placeholder
	// {{profile:<v5 id>}}, so transform works without a job store.
	ProfileID func(v5 string) string
}

// mapRevenueBucket maps a V5 revenue type to an OPERA Cloud revenue bucket code of bucket
// type PROFILE (decisions.md 2026-10-24).
const mapRevenueBucket = "RevenueBucketCodesMapping"

// stayStatuses are the statuses a stay record takes (Oracle: CANCELLED, NO SHOW, CHECKED OUT,
// PASSERBY); V5 writes them the same way.
var stayStatuses = map[string]bool{"CHECKED OUT": true, "CANCELLED": true, "NO SHOW": true, "PASSERBY": true}

// StayBody is the postStayRecord body (crm.json stayRecordDetails).
type StayBody struct {
	StayRecord StayRecord `json:"stayRecord"`
}

type StayRecord struct {
	HotelID             string              `json:"hotelId"`
	StayDailyRates      []StayDailyRate     `json:"stayDailyRates,omitempty"`
	StayMemberships     []StayMembership    `json:"stayMemberships,omitempty"`
	StayProfiles        []StayContact       `json:"stayProfiles,omitempty"`
	StayRecordsList     []StayRecordItem    `json:"stayRecordsList"`
	StayRevenuesDetails []StayRevenueDetail `json:"stayRevenuesDetails,omitempty"`
}

// StayRecordItem is crm.json stayRecordsType. Codes are mapped; IDs are cloud profile IDs.
type StayRecordItem struct {
	Adults                *int     `json:"adults,omitempty"`
	ArrivalDate           string   `json:"arrivalDate"`
	BaseRateAmount        *float64 `json:"baseRateAmount,omitempty"`
	BaseRateCode          string   `json:"baseRateCode,omitempty"`
	BaseRateCurrencyCode  string   `json:"baseRateCurrencyCode,omitempty"`
	BlockCode             string   `json:"blockCode,omitempty"`
	BookedRoomType        string   `json:"bookedRoomType,omitempty"`
	BookingDate           string   `json:"bookingDate,omitempty"`
	CancellationDate      string   `json:"cancellationDate,omitempty"`
	Channel               string   `json:"channel,omitempty"`
	Children              *int     `json:"children,omitempty"`
	CompanyID             string   `json:"companyId,omitempty"`
	Complimentary         bool     `json:"complimentary"`
	ConfirmationLegNumber *int     `json:"confirmationLegNumber,omitempty"`
	ConfirmationNumber    string   `json:"confirmationNumber"`
	CurrencyCode          string   `json:"currencyCode,omitempty"`
	DepartureDate         string   `json:"departureDate"`
	ExternalReservationID string   `json:"externalReservationId"`
	GroupID               string   `json:"groupId,omitempty"`
	GuestNameID           string   `json:"guestNameId"`
	PaymentMethod         string   `json:"paymentMethod,omitempty"`
	ReservationStatus     string   `json:"reservationStatus"`
	RoomID                string   `json:"roomId,omitempty"`
	RoomRevenue           *float64 `json:"roomRevenue,omitempty"`
	RoomType              string   `json:"roomType,omitempty"`
	SourceCode            string   `json:"sourceCode,omitempty"`
	SourceID              string   `json:"sourceId,omitempty"`
	TotalRevenue          *float64 `json:"totalRevenue,omitempty"`
	TravelAgentID         string   `json:"travelAgentId,omitempty"`
}

type StayDailyRate struct {
	BookedRoomType  string   `json:"bookedRoomType,omitempty"`
	CurrencyCode    string   `json:"currencyCode,omitempty"`
	MarketCode      string   `json:"marketCode,omitempty"`
	PseudoRoom      bool     `json:"pseudoRoom"`
	RateAmount      *float64 `json:"rateAmount,omitempty"`
	RateCode        string   `json:"rateCode"`
	RoomID          string   `json:"roomId,omitempty"`
	RoomType        string   `json:"roomType,omitempty"`
	TransactionDate string   `json:"transactionDate"`
}

type StayMembership struct {
	MembershipNumber string `json:"membershipNumber"`
	MembershipType   string `json:"membershipType"`
}

// StayContact is a contact of the stay (Oracle roles CONTACT_RESV, CONTACT_RESV_BILL).
type StayContact struct {
	NameID      string `json:"nameId"`
	ProfileRole string `json:"profileRole"`
}

// StayRevenueDetail is the revenue of one folio window, per day and bucket.
type StayRevenueDetail struct {
	FolioView     string        `json:"folioView,omitempty"`
	RevenueAmount *float64      `json:"revenueAmount,omitempty"`
	StayRevenues  []StayRevenue `json:"stayRevenues"`
}

type StayRevenue struct {
	RevenueAmount     *float64 `json:"revenueAmount,omitempty"`
	RevenueBucketCode string   `json:"revenueBucketCode"`
	TransactionDate   string   `json:"transactionDate"`
}

// StayID is the job store key of a stay: V5 reservation ID and leg ("2092637.1").
func StayID(x *oxi.Stay) string {
	leg := trim(x.ResortLegNo)
	if leg == "" {
		leg = "1"
	}
	return trim(x.ReservationID) + "." + leg
}

// StayProfileIDs are the V5 profiles a stay names, guest first; the stay waits until each has
// a cloud ID.
func StayProfileIDs(x *oxi.Stay) []string {
	var out []string
	seen := map[string]bool{}
	for _, v := range []string{x.GuestID, x.CompanyID, x.TravelAgentID, x.WholesalerID, x.GroupID, x.ResvContactID, x.BillingContactID} {
		if v = trim(v); v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// Stay builds the postStayRecord body for one V5 stay. Codes that cannot be mapped are error
// problems and are left out, never sent empty.
func Stay(x *oxi.Stay, opt StayOptions) (*StayBody, []Problem) {
	b := &builder{res: opt.Resolver}
	if trim(x.ReservationID) == "" {
		b.ps.add(SeverityError, "reservationID", "", "stay has no reservation ID")
	}
	profile := func(field, v5 string) string {
		v5 = trim(v5)
		if v5 == "" {
			return ""
		}
		if opt.ProfileID == nil {
			return "{{profile:" + v5 + "}}"
		}
		id := opt.ProfileID(v5)
		if id == "" {
			b.ps.add(SeverityError, field, v5, "profile has no cloud ID")
		}
		return id
	}
	r := StayRecordItem{
		ConfirmationNumber: trim(x.ReservationID), ExternalReservationID: trim(x.ReservationID),
		ReservationStatus: strings.ToUpper(trim(x.ReservationStatus)),
		Complimentary:     yes(x.Complimentary),
		BlockCode:         trim(x.AllotmentCode),
		CurrencyCode:      trim(x.CurrencyCode),
	}
	if !stayStatuses[r.ReservationStatus] {
		b.ps.add(SeverityError, "reservationStatus", r.ReservationStatus, "stay status not supported (CHECKED OUT, CANCELLED, NO SHOW, PASSERBY)")
	}
	if r.GuestNameID = profile("pmsGuestId", x.GuestID); trim(x.GuestID) == "" {
		b.ps.add(SeverityError, "pmsGuestId", "", "stay has no guest")
	}
	r.CompanyID = profile("pmsCompanyId", x.CompanyID)
	r.TravelAgentID = profile("pmsTaId", x.TravelAgentID)
	r.SourceID = profile("pmsWholesalerId", x.WholesalerID)
	r.GroupID = profile("pmsGroupId", x.GroupID)

	r.ArrivalDate = b.stayDate("actualArrivalDate", firstSet(x.ActualArrival, x.BookedArrival), true)
	r.DepartureDate = b.stayDate("actualDepartureDate", firstSet(x.ActualDeparture, x.BookedDeparture), true)
	r.BookingDate = b.stayDate("bookDate", x.BookDate, false)
	r.CancellationDate = b.stayDate("cancellationDate", x.CancellationDate, false)
	if r.ReservationStatus == "CANCELLED" && r.CancellationDate == "" {
		b.ps.add(SeverityError, "cancellationDate", "", "cancelled stay has no cancellation date")
	}
	r.Adults, r.Children = b.optCount("adults", x.Adults), b.optCount("children", x.Children)
	r.ConfirmationLegNumber = b.optCount("mfConfirmationLegNo", x.ConfirmationLegNo)

	r.RoomType = b.code(mapRoomType, "pmsRoomCategory", x.RoomCategory, SeverityError)
	r.BookedRoomType = r.RoomType
	r.RoomID = b.code(mapRoom, "roomNumber", x.RoomNumber, SeverityError)
	r.BaseRateCode = b.code(mapRatePlan, "pmsRateCode", x.RateCode, SeverityError)
	if x.Rate != nil {
		r.BaseRateAmount = b.amount("pmsRate/valueNum", x.Rate.ValueNum)
		r.BaseRateCurrencyCode = firstSet(x.Rate.CurrencyCode, x.RateCurrencyCode)
	}
	// OPERA Cloud suspends a stay record without market or source code (26.2 release notes).
	if r.SourceCode = b.code(mapSource, "sourceCode", x.SourceCode, SeverityError); trim(x.SourceCode) == "" {
		b.ps.add(SeverityError, "sourceCode", "", "stay has no source code; OPERA Cloud suspends it")
	}
	r.Channel = b.code(mapBookingMedium, "channel", x.Channel, SeverityError)
	r.PaymentMethod = b.code(mapPaymentType, "paymentMethod", x.PaymentMethod, SeverityError)
	r.RoomRevenue = b.amount("roomRevenue", x.RoomRevenue)
	r.TotalRevenue = b.amount("totalRevenue", x.TotalRevenue)

	body := &StayBody{StayRecord: StayRecord{HotelID: opt.HotelID, StayRecordsList: []StayRecordItem{r}}}
	sr := &body.StayRecord
	market := false
	for i, d := range x.DailyRates {
		field := "DailyRates/DailyRate[" + strconv.Itoa(i+1) + "]"
		dr := StayDailyRate{
			TransactionDate: b.stayDate(field+"/trxDate", d.TrxDate, true),
			RateCode:        b.code(mapRatePlan, field+"/pmsRateCode", firstSet(d.RateCode, x.RateCode), SeverityError),
			MarketCode:      b.code(mapMarket, field+"/marketCode", firstSet(d.MarketCode, x.MarketCode), SeverityError),
			RoomType:        b.code(mapRoomType, field+"/pmsRoomCategory", firstSet(d.RoomCategory, x.RoomCategory), SeverityError),
			RoomID:          b.code(mapRoom, field+"/roomNumber", d.RoomNumber, SeverityError),
			PseudoRoom:      trim(d.PseudoRoom) == "1",
		}
		dr.BookedRoomType = dr.RoomType
		if trim(firstSet(d.MarketCode, x.MarketCode)) != "" {
			market = true
		}
		if d.Rate != nil {
			dr.RateAmount = b.amount(field+"/pmsRate/valueNum", d.Rate.ValueNum)
			dr.CurrencyCode = trim(d.Rate.CurrencyCode)
		}
		sr.StayDailyRates = append(sr.StayDailyRates, dr)
	}
	if !market && trim(x.MarketCode) == "" {
		b.ps.add(SeverityError, "marketCode", "", "stay has no market code; OPERA Cloud suspends it")
	}
	sr.StayRevenuesDetails = b.stayRevenues(x)
	for i, m := range x.Memberships {
		field := "StayMemberships/StayMembership[" + strconv.Itoa(i+1) + "]"
		mt := b.code(mapMemberType, field+"/membershipType", m.Type, SeverityError)
		if mt != "" && trim(m.Number) != "" {
			sr.StayMemberships = append(sr.StayMemberships, StayMembership{MembershipType: mt, MembershipNumber: trim(m.Number)})
		}
	}
	for _, c := range []struct{ field, v5, role string }{
		{"pmsResvContactId", x.ResvContactID, "CONTACT_RESV"},
		{"pmsBillingContactId", x.BillingContactID, "CONTACT_RESV_BILL"},
	} {
		if id := profile(c.field, c.v5); id != "" {
			sr.StayProfiles = append(sr.StayProfiles, StayContact{NameID: id, ProfileRole: c.role})
		}
	}
	return body, b.ps
}

// stayRevenues groups the V5 daily revenues by folio window; a zero amount is left out.
func (b *builder) stayRevenues(x *oxi.Stay) []StayRevenueDetail {
	byWindow := map[string]*StayRevenueDetail{}
	var windows []string
	for i, d := range x.DailyRevenues {
		field := "DailyRevenues/DailyRevenue[" + strconv.Itoa(i+1) + "]"
		if d.Amount == nil {
			continue
		}
		amt := b.amount(field+"/Amount/valueNum", d.Amount.ValueNum)
		if amt == nil || *amt == 0 {
			continue
		}
		bucket := b.code(mapRevenueBucket, field+"/revenueType", d.RevenueType, SeverityError)
		date := b.stayDate(field+"/trxDate", d.TrxDate, true)
		if bucket == "" || date == "" {
			continue
		}
		w := trim(d.FolioWindow)
		det, ok := byWindow[w]
		if !ok {
			det = &StayRevenueDetail{FolioView: w, RevenueAmount: new(float64)}
			byWindow[w] = det
			windows = append(windows, w)
		}
		*det.RevenueAmount += *amt
		det.StayRevenues = append(det.StayRevenues, StayRevenue{RevenueAmount: amt, RevenueBucketCode: bucket, TransactionDate: date})
	}
	sort.Strings(windows)
	var out []StayRevenueDetail
	for _, w := range windows {
		out = append(out, *byWindow[w])
	}
	return out
}

// stayDate takes the date part of a V5 date-time (YYYY-MM-DD); a missing required date is an
// error.
func (b *builder) stayDate(field, v string, required bool) string {
	v = firstN(trim(v), 10)
	if v == "" {
		if required {
			b.ps.add(SeverityError, field, "", "date missing")
		}
		return ""
	}
	if len(v) != 10 || v[4] != '-' || v[7] != '-' {
		b.ps.add(SeverityError, field, v, "not a date")
		return ""
	}
	return v
}

// optCount reads a count; empty is left out (nil), not 0.
func (b *builder) optCount(field, v string) *int {
	if v = trim(v); v == "" {
		return nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		b.ps.add(SeverityError, field, v, "not a count")
		return nil
	}
	return &n
}

func (b *builder) amount(field, v string) *float64 {
	if v = trim(v); v == "" {
		return nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		b.ps.add(SeverityError, field, v, "not an amount")
		return nil
	}
	return &f
}
