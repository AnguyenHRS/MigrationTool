package transform

import (
	"strconv"
	"strings"
)

// OHIP RSV reservation create body (postReservation). Only the fields we send are declared;
// names were checked against docs/ohip-specs/property/v1/rsv.json and TestReservationKeysInSpec
// keeps them honest. Fields are in sorted JSON-key order (see profile_types.go).

// ReservationBody is the create body: {"reservations": {"reservation": [ ... ]}}.
type ReservationBody struct {
	Reservations ReservationList `json:"reservations"`
	// Routing holds the reservation's routing requests (putRoutingInstructions), sent after
	// the create: OPERA Cloud drops routing in the create body (checked on UAT 2026-10-10).
	// Not part of the create body.
	Routing []RoutingRequest `json:"-"`
	// FixedCharges are sent after the create with postFixedCharges, one request per V5 charge
	// (phase 17c). Not part of the create body.
	FixedCharges []FixedChargeRequest `json:"-"`
	// RoomRouting routes billing codes to other reservations (phase 17l), sent with
	// putRoutingInstructions after every reservation of the run is created. Not part of the
	// create body.
	RoomRouting []RoomRoutingRequest `json:"-"`
}

type ReservationList struct {
	Reservation []ReservationItem `json:"reservation"`
}

// ReservationItem is one entry of reservations.reservation.
type ReservationItem struct {
	Alerts                    []ResAlert           `json:"alerts,omitempty"`
	AutoBorrowFromHouse       bool                 `json:"autoBorrowFromHouse,omitempty"`
	Comments                  []ResCommentInfo     `json:"comments,omitempty"`
	ComputedReservationStatus string               `json:"computedReservationStatus,omitempty"`
	ExternalReferences        []ExternalReference  `json:"externalReferences,omitempty"`
	HotelID                   string               `json:"hotelId"`
	InventoryItems            *ResInventoryItems   `json:"inventoryItems,omitempty"`
	OverrideInventoryCheck    bool                 `json:"overrideInventoryCheck,omitempty"`
	OverrideRoomOwnership     bool                 `json:"overrideRoomOwnership"`
	OverrideRotationRoom      bool                 `json:"overrideRotationRoom"`
	PreRegistered             bool                 `json:"preRegistered"`
	PreferenceCollection      []ResPreferenceGroup `json:"preferenceCollection,omitempty"`
	ReservationGuests         []ResGuestInfo       `json:"reservationGuests,omitempty"`
	ReservationIDList         []ResID              `json:"reservationIdList,omitempty"`
	ReservationPackages       []ResPackage         `json:"reservationPackages,omitempty"`
	ReservationPaymentMethods []ResPaymentMethod   `json:"reservationPaymentMethods,omitempty"`
	ReservationStatus         string               `json:"reservationStatus,omitempty"`
	RoomStay                  *ResRoomStay         `json:"roomStay,omitempty"`
	RoomStayReservation       bool                 `json:"roomStayReservation"`
	SourceOfSale              *SourceOfSale        `json:"sourceOfSale,omitempty"`
	Traces                    []ResTrace           `json:"traces,omitempty"`
	UserDefinedFields         *UserDefinedFields   `json:"userDefinedFields,omitempty"`
}

type ResAlert struct {
	Area                string `json:"area,omitempty"`
	Code                string `json:"code"`
	Description         string `json:"description,omitempty"`
	Global              bool   `json:"global"`
	PrinterNotification bool   `json:"printerNotification"`
	ScreenNotification  bool   `json:"screenNotification"`
}

type ResCommentInfo struct {
	Comment ResComment `json:"comment"`
}

type ResComment struct {
	CommentTitle         string      `json:"commentTitle,omitempty"`
	CreateDateTime       string      `json:"createDateTime,omitempty"`
	CreatorID            string      `json:"creatorId,omitempty"`
	NotificationLocation string      `json:"notificationLocation,omitempty"`
	Text                 CommentText `json:"text"`
	Type                 string      `json:"type,omitempty"`
}

type CommentText struct {
	// Language: profile notes only (phase 48, the user's note request sends "en").
	Language string `json:"language,omitempty"`
	Value    string `json:"value"`
}

// ResID is one entry of reservationIdList. The create sends only the TA record locator
// (phase 57a); OPERA Cloud gives the Reservation and Confirmation entries itself.
type ResID struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

type ExternalReference struct {
	ID          string `json:"id"`
	IDContext   string `json:"idContext"`
	IDExtension *int   `json:"idExtension,omitempty"`
}

type ResInventoryItems struct {
	Item []ResInventoryItem `json:"item"`
}

type ResInventoryItem struct {
	Item     InventoryItemCode `json:"item"`
	Quantity int               `json:"quantity"`
	TimeSpan *DateRange        `json:"timeSpan,omitempty"`
}

type InventoryItemCode struct {
	Code string `json:"code"`
}

// DateRange is rsv.json dateRangeType.
type DateRange struct {
	End   string `json:"end,omitempty"`
	Start string `json:"start,omitempty"`
}

type ResPreferenceGroup struct {
	Preference     []ResPreference `json:"preference"`
	PreferenceType string          `json:"preferenceType"`
}

type ResPreference struct {
	Description     string `json:"description,omitempty"`
	PreferenceValue string `json:"preferenceValue"`
}

// ResPackage is reservationPackageType: a stand-alone package (V5 Services). No ratePlanCode
// (not part of a rate) and no price: OPERA Cloud prices it from the package (decisions.md
// 2026-10-26).
type ResPackage struct {
	ConsumptionDetails PackageConsumption `json:"consumptionDetails"`
	EndDate            string             `json:"endDate"`
	PackageCode        string             `json:"packageCode"`
	StartDate          string             `json:"startDate"`
}

type PackageConsumption struct {
	DefaultQuantity int `json:"defaultQuantity"`
}

type ResGuestInfo struct {
	ArrivalTransport   *TransportInfo `json:"arrivalTransport,omitempty"`
	DepartureTransport *TransportInfo `json:"departureTransport,omitempty"`
	Primary            bool           `json:"primary"`
	ProfileInfo        ProfileInfo    `json:"profileInfo"`
}

type ProfileInfo struct {
	ProfileIDList []IDRef `json:"profileIdList"`
}

// TransportInfo is rsv.json transportInfoType (phase 17j).
type TransportInfo struct {
	CarrierCode        string `json:"carrierCode,omitempty"`
	Comments           string `json:"comments,omitempty"`
	DateTime           string `json:"dateTime,omitempty"`
	StationCode        string `json:"stationCode,omitempty"`
	TransportCode      string `json:"transportCode,omitempty"`
	TransportationReqd *bool  `json:"transportationReqd,omitempty"`
	Type               string `json:"type,omitempty"`
}

// ResBlock is roomRateType.reservationBlock (rsv.json): the cloud block of the reservation.
type ResBlock struct {
	BlockIDList []IDRef `json:"blockIdList"`
}

type IDRef struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

type ResPaymentMethod struct {
	FolioView     int             `json:"folioView"`
	PaymentCard   *ResPaymentCard `json:"paymentCard,omitempty"`
	PaymentMethod string          `json:"paymentMethod"`
}

// ResPaymentCard carries the token placeholder only, never a card number or a token
// (hard rule 2); phase 8 swaps the placeholder for the token in the HTTP request.
type ResPaymentCard struct {
	CardHolderName        string `json:"cardHolderName,omitempty"`
	CardNumber            string `json:"cardNumber"`
	CardNumberLast4Digits string `json:"cardNumberLast4Digits,omitempty"` // token cards
	CardNumberMasked      string `json:"cardNumberMasked,omitempty"`      // card-number cards
	CardOrToken           string `json:"cardOrToken"`
	CardType              string `json:"cardType,omitempty"` // card-number cards: the card brand (VA, MC, ...)
	ExpirationDate        string `json:"expirationDate,omitempty"`
}

type ResRoomStay struct {
	ArrivalDate   string            `json:"arrivalDate"`
	BookingMedium string            `json:"bookingMedium,omitempty"`
	DepartureDate string            `json:"departureDate"`
	ExpectedTimes *ResExpectedTimes `json:"expectedTimes,omitempty"`
	Guarantee     *ResGuarantee     `json:"guarantee,omitempty"`
	RoomRates     []ResRoomRate     `json:"roomRates"`
}

type ResExpectedTimes struct {
	ArrivalTime   string `json:"reservationExpectedArrivalTime,omitempty"`
	DepartureTime string `json:"reservationExpectedDepartureTime,omitempty"`
}

type ResGuarantee struct {
	GuaranteeCode string `json:"guaranteeCode"`
}

type ResRoomRate struct {
	ReservationBlock *ResBlock      `json:"reservationBlock,omitempty"`
	Commissionable   bool           `json:"commissionable"`
	Complimentary    bool           `json:"complimentary,omitempty"` // V5 mfcomplementary (phase 17j)
	End              string         `json:"end"`
	FixedRate        bool           `json:"fixedRate"`
	GuestCounts      ResGuestCounts `json:"guestCounts"`
	MarketCode       string         `json:"marketCode,omitempty"`
	NumberOfUnits    int            `json:"numberOfUnits"`
	PseudoRoom       bool           `json:"pseudoRoom"`
	RatePlanCode     string         `json:"ratePlanCode,omitempty"`
	Rates            ResRates       `json:"rates"`
	RoomID           string         `json:"roomId,omitempty"`
	RoomType         string         `json:"roomType,omitempty"`
	RoomTypeCharged  string         `json:"roomTypeCharged,omitempty"`
	SourceCode       string         `json:"sourceCode,omitempty"`
	Start            string         `json:"start"`
	StayProfiles     []StayProfile  `json:"stayProfiles,omitempty"`
	SuppressRate     bool           `json:"suppressRate"`
}

type ResGuestCounts struct {
	Adults    int        `json:"adults"`
	ChildAges []ChildAge `json:"childAges,omitempty"`
	Children  int        `json:"children"`
}

type ChildAge struct {
	Age int `json:"age"`
}

type ResRates struct {
	Rate []ResRate `json:"rate"`
}

type ResRate struct {
	Base     RateBase     `json:"base"`
	Discount RateDiscount `json:"discount"`
	End      string       `json:"end"`
	Start    string       `json:"start"`
}

type RateBase struct {
	AmountBeforeTax Money  `json:"amountBeforeTax"`
	CurrencyCode    string `json:"currencyCode,omitempty"`
}

// RateDiscount is the spec's discountType (rsv.json; no Oracle sample sends one): a percent or an
// amount, never both (phase 43b). Without a V5 discount, or with sendDiscounts off, it is
// amount 0, as before 43b.
type RateDiscount struct {
	Amount         *Money   `json:"amount,omitempty"`
	CurrencyCode   string   `json:"currencyCode,omitempty"`
	DiscountReason string   `json:"discountReason,omitempty"`
	Percent        *float64 `json:"percent,omitempty"`
}

type StayProfile struct {
	ProfileIDList          []IDRef `json:"profileIdList"`
	ReservationProfileType string  `json:"reservationProfileType"`
}

type SourceOfSale struct {
	SourceCode string `json:"sourceCode"`
	SourceType string `json:"sourceType"`
}

type ResTrace struct {
	DepartmentID string        `json:"departmentId"`
	ResolveInfo  *TraceResolve `json:"resolveInfo,omitempty"`
	TimeInfo     TraceTimeInfo `json:"timeInfo"`
	TraceText    string        `json:"traceText,omitempty"`
}

// TraceResolve is rsv.json traceResolveType: a trace resolved in V5 (phase 17p).
type TraceResolve struct {
	ResolvedBy string `json:"resolvedBy,omitempty"`
	ResolvedOn string `json:"resolvedOn"`
}

type TraceTimeInfo struct {
	TraceOn string `json:"traceOn"`
}

// FolioRouting routes charges of the listed billing instructions to a payee's folio window.
type FolioRouting struct {
	FolioWindowNo int              `json:"folioWindowNo"`
	GuestInfo     RoutingGuestInfo `json:"guestInfo"`
	Instructions  []RoutingRule    `json:"instructions"`
	PayeeInfo     PayeeInfo        `json:"payeeInfo"`
}

// RoutingGuestInfo names the reservation's guest; OPERA stores no routing without it.
type RoutingGuestInfo struct {
	ProfileIDList []IDRef `json:"profileIdList"`
}

type PayeeInfo struct {
	PayeeID IDRef `json:"payeeId"`
}

// RoutingRule is csh.json routingInstructionType. It carries billing instructions only:
// the original's empty transactionCode made every routing call fail (known bug 2).
type RoutingRule struct {
	BillingInstructions []BillingInstruction `json:"billingInstructions"`
	Duration            RoutingDays          `json:"duration"`
}

type BillingInstruction struct {
	BillingCode string `json:"billingCode"`
}

// RoutingDays is the duration OPERA stores: every weekday set, daily false, and the dates.
// "daily": true without the weekday flags is accepted and dropped (UAT 2026-10-10).
type RoutingDays struct {
	Daily     bool            `json:"daily"`
	Friday    bool            `json:"friday"`
	Monday    bool            `json:"monday"`
	Saturday  bool            `json:"saturday"`
	Sunday    bool            `json:"sunday"`
	Thursday  bool            `json:"thursday"`
	TimeSpan  RoutingTimeSpan `json:"timeSpan"`
	Tuesday   bool            `json:"tuesday"`
	Wednesday bool            `json:"wednesday"`
}

// allDays is the duration of a rule that applies on every day of span.
func allDays(span RoutingTimeSpan) RoutingDays {
	return RoutingDays{
		Sunday: true, Monday: true, Tuesday: true, Wednesday: true, Thursday: true, Friday: true, Saturday: true,
		TimeSpan: span,
	}
}

// RoutingRequest is the body of putRoutingInstructions (csh.json routingInstructions): one
// folio routing for a reservation that exists. A payment method for the window is not needed.
type RoutingRequest struct {
	Criteria RoutingCriteria `json:"criteria"`
}

type RoutingCriteria struct {
	Comp                           struct{}     `json:"comp"`
	Folio                          FolioRouting `json:"folio"`
	HotelID                        string       `json:"hotelId"`
	RefreshFolio                   bool         `json:"refreshFolio"`
	Request                        struct{}     `json:"request"`
	ReservationID                  IDRef        `json:"reservationId"`
	RetrievePostingsForRoomRouting bool         `json:"retrievePostingsForRoomRouting"`
}

// RoomRoutingRequest is the body of putRoutingInstructions for routing to another reservation
// (csh.json resvRoutingCriteriaType.room), in the shape of the user's working request
// (2026-10-27): the target reservation and its guest profile, no room number.
type RoomRoutingRequest struct {
	Criteria RoomRoutingCriteria `json:"criteria"`
	// Target is the V5 ID of the reservation the codes are routed to. Not sent.
	Target string `json:"-"`
}

type RoomRoutingCriteria struct {
	Comp                           struct{}    `json:"comp"`
	HotelID                        string      `json:"hotelId"`
	RefreshFolio                   bool        `json:"refreshFolio"`
	Request                        struct{}    `json:"request"`
	ReservationID                  IDRef       `json:"reservationId"`
	RetrievePostingsForRoomRouting bool        `json:"retrievePostingsForRoomRouting"`
	Room                           RoomRouting `json:"room"`
}

type RoomRouting struct {
	GuestNameID       IDRef         `json:"guestNameId"`
	Instructions      []RoutingRule `json:"instructions"`
	ReservationNameID IDRef         `json:"reservationNameId"`
}

// RoutingTimeSpan is csh.json timeSpanType.
type RoutingTimeSpan struct {
	EndDate   string `json:"endDate"`
	StartDate string `json:"startDate"`
}

// Money is an amount from the V5 export. It always prints with a decimal point (0 as 0.0,
// 474.3 as 474.3), as Python's json module prints floats; the golden files were written that
// way, and the golden test compares bytes. OHIP reads both forms as the same number.
type Money float64

func (m Money) MarshalJSON() ([]byte, error) {
	s := strconv.FormatFloat(float64(m), 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return []byte(s), nil
}
