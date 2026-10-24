package oxi

import "encoding/xml"

// StayNS is the namespace of a V5 stay export (one past stay per file; phase 12).
const StayNS = "stay.fidelio.3.0"

// Stay is the root of a V5 stay file: a finished (checked out or cancelled) stay with its
// profiles, codes, rates and revenues, for the profile's stay history in OPERA Cloud.
type Stay struct {
	XMLName   xml.Name `xml:"Stay"`
	HotelCode string   `xml:"HotelReference>hotelCode,omitempty"`

	ReservationID     string  `xml:"reservationID,omitempty" mask:"id"`
	ResortBookNo      string  `xml:"resortBookNo,omitempty" mask:"id"`
	ResortLegNo       string  `xml:"resortLegNo,omitempty"`
	ConfirmationLegNo string  `xml:"mfConfirmationLegNo,omitempty"`
	ReservationStatus string  `xml:"reservationStatus,omitempty"` // CHECKED OUT, CANCELLED, ...
	BookDate          string  `xml:"bookDate,omitempty"`
	BookedArrival     string  `xml:"bookedArrivalDate,omitempty"`
	BookedDeparture   string  `xml:"bookedDepartureDate,omitempty"`
	ActualArrival     string  `xml:"actualArrivalDate,omitempty"`
	ActualDeparture   string  `xml:"actualDepartureDate,omitempty"`
	CancellationDate  string  `xml:"cancellationDate,omitempty"`
	Adults            string  `xml:"adults,omitempty"`
	Children          string  `xml:"children,omitempty"`
	Complimentary     string  `xml:"compYN,omitempty"`
	RoomCategory      string  `xml:"pmsRoomCategory,omitempty"`
	RoomNumber        string  `xml:"roomNumber,omitempty"`
	RateCode          string  `xml:"pmsRateCode,omitempty"`
	Rate              *Amount `xml:"pmsRate"`
	CurrencyCode      string  `xml:"pmsCurrencyCode,omitempty"`
	RateCurrencyCode  string  `xml:"rateCurrencyCode,omitempty"`
	SourceCode        string  `xml:"sourceCode,omitempty"`
	MarketCode        string  `xml:"marketCode,omitempty"`
	Channel           string  `xml:"channel,omitempty"`
	PaymentMethod     string  `xml:"paymentMethod,omitempty"`
	AllotmentCode     string  `xml:"allotmentCode,omitempty"`
	TotalRevenue      string  `xml:"totalRevenue,omitempty"`
	RoomRevenue       string  `xml:"roomRevenue,omitempty"`
	FBRevenue         string  `xml:"fbRevenue,omitempty"`
	HasDailyRooms     string  `xml:"hasDailyRooms,omitempty"`
	GuestID           string  `xml:"pmsGuestId,omitempty"`
	CompanyID         string  `xml:"pmsCompanyId,omitempty"`
	TravelAgentID     string  `xml:"pmsTaId,omitempty"`
	WholesalerID      string  `xml:"pmsWholesalerId,omitempty"`
	GroupID           string  `xml:"pmsGroupId,omitempty"`
	ResvContactID     string  `xml:"pmsResvContactId,omitempty"`
	BillingContactID  string  `xml:"pmsBillingContactId,omitempty"`

	Revenues       []StayRevenue    `xml:"StayRevenues>StayRevenue"`
	WindowRevenues []StayRevenue    `xml:"StayWindowRevenues>StayWindowRevenue"`
	DailyRates     []StayDailyRate  `xml:"DailyRates>DailyRate"`
	DailyRevenues  []StayRevenue    `xml:"DailyRevenues>DailyRevenue"`
	Memberships    []StayMembership `xml:"StayMemberships>StayMembership"`
}

// StayRevenue is one revenue amount by V5 revenue type: for the whole stay, per folio window,
// or per day (TrxDate set).
type StayRevenue struct {
	TrxDate     string  `xml:"trxDate,omitempty"`
	FolioWindow string  `xml:"folioWindow,omitempty"`
	RevenueType string  `xml:"revenueType,omitempty"`
	Amount      *Amount `xml:"Amount"`
}

// StayDailyRate is the rate of one night.
type StayDailyRate struct {
	TrxDate      string  `xml:"trxDate,omitempty"`
	RateCode     string  `xml:"pmsRateCode,omitempty"`
	MarketCode   string  `xml:"marketCode,omitempty"`
	Rate         *Amount `xml:"pmsRate"`
	RoomNumber   string  `xml:"roomNumber,omitempty"`
	ResourceID   string  `xml:"resourceId,omitempty"`
	PseudoRoom   string  `xml:"pseudoRoom,omitempty"`
	RoomCategory string  `xml:"pmsRoomCategory,omitempty"`
}

type StayMembership struct {
	Type   string `xml:"membershipType,omitempty"`
	Number string `xml:"membershipNumber,omitempty" mask:"id"`
}
