package oxi

import "encoding/xml"

// Reservation is the root of a V5 reservation file.
type Reservation struct {
	XMLName           xml.Name `xml:"Reservation"`
	ReservationAction string   `xml:"mfReservationAction,attr,omitempty"`
	ShareAction       string   `xml:"mfShareAction,attr,omitempty"`
	// Label is the OXI message number from <?Label hotel|RESERVATION|<n>|...?>; 0 when absent.
	// An export can hold several messages of one reservation; the newest is posted (phase 18e).
	Label int64 `xml:"-"`

	ReservationID             string               `xml:"reservationID,omitempty" mask:"id"`
	ReservationOriginatorCode string               `xml:"reservationOriginatorCode,omitempty"`
	OriginalBookingDate       string               `xml:"originalBookingDate,omitempty"`
	HotelCode                 string               `xml:"HotelReference>hotelCode,omitempty"`
	StayDateRange             *TimeSpan            `xml:"StayDateRange"`
	GuestCounts               []GuestCount         `xml:"GuestCounts>GuestCount"`
	RoomStays                 []RoomStay           `xml:"RoomStays>RoomStay"`
	ResGuests                 []ResGuest           `xml:"ResGuests>ResGuest"`
	ResProfiles               []ResProfile         `xml:"ResProfiles>ResProfile"`
	SelectedMemberships       []SelectedMembership `xml:"SelectedMemberships>SelectedMembership"` // phase 17k
	RateServices              []RateService        `xml:"RateServices>RateService"`
	Services                  []Service            `xml:"Services>Service"` // stand-alone packages (phase 17b)
	ServiceRPHs               string               `xml:"serviceRPHs,omitempty"`
	ResComments               []ResComment         `xml:"ResComments>ResComment"`
	ResCreditCards            []ResCreditCard      `xml:"ResCreditCards>ResCreditCard"`
	SpecialRequests           []SpecialRequest     `xml:"SpecialRequests>SpecialRequest"`
	RoomRevenues              []RoomRevenue        `xml:"RoomRevenues>RoomRevenue"`
	Udfs                      []Udf                `xml:"Udfs>Udf"` // reservation-level (RESERVATION_NAME); profile UDFs sit in Profile
	Image                     *Image               `xml:"mfImage"`
	LegNumbers                string               `xml:"mfLegNumbers,omitempty"`
	Complementary             string               `xml:"mfcomplementary,omitempty"`
	UpdateDate                string               `xml:"mfupdateDate,omitempty"`
	// Cancellation of a reservation cancelled in V5 (RoomStay reservationStatusType CANCELED).
	CancellationID       string `xml:"cancellationID,omitempty" mask:"id"`
	CancellationDate     string `xml:"cancellationDate,omitempty"`
	CancellationCode     string `xml:"mfCancellationCode,omitempty"`
	CancellationComment  string `xml:"mfcancellationComment,omitempty"`
	CancelOriginatorCode string `xml:"cancelOriginatorCode,omitempty"`
	ResCommentRPHs       string `xml:"resCommentRPHs,omitempty"`
	ResProfileRPHs       string `xml:"resProfileRPHs,omitempty"`
	SpecialRequestRPHs   string `xml:"specialRequestRPHs,omitempty"`
}

// TimeSpan is a start plus a number of time units (StayDateRange, TimeSpan, InHouseTimeSpan).
type TimeSpan struct {
	TimeUnitType      string `xml:"timeUnitType,attr,omitempty"`
	StartTime         string `xml:"startTime,omitempty"`
	NumberOfTimeUnits string `xml:"numberOfTimeUnits,omitempty"`
}

// Amount is a value with its currency (Amount, Price, NetRoomRate).
type Amount struct {
	CurrencyCode string `xml:"currencyCode,attr,omitempty"`
	ValueNum     string `xml:"valueNum,omitempty"`
}

type GuestCount struct {
	AgeQualifyingCode string `xml:"ageQualifyingCode,omitempty"`
	Count             string `xml:"mfCount,omitempty"`
}

type RoomStay struct {
	ReservationAction      string               `xml:"mfReservationAction,attr,omitempty"`
	ShareAction            string               `xml:"mfShareAction,attr,omitempty"`
	ReservationActionType  string               `xml:"reservationActionType,attr,omitempty"`
	ReservationStatusType  string               `xml:"reservationStatusType,attr,omitempty"`
	TimeSpan               *TimeSpan            `xml:"TimeSpan"`
	GuestCounts            []GuestCount         `xml:"GuestCounts>GuestCount"`
	RatePlans              []RatePlan           `xml:"RatePlans>RatePlan"`
	GuaranteeInfo          *GuaranteeInfo       `xml:"GuaranteeInfo"`
	PaymentInstructions    []PaymentInstr       `xml:"PaymentInstructions>PaymentInstruction"`
	InventoryItems         []InventoryItem      `xml:"InventoryItems>InventoryItem"`
	FixedCharges           []FixedCharge        `xml:"ReservationFixedCharges>ReservationFixedCharge"`
	CancelPenalties        []CancelPenalty      `xml:"CancelPenalties>CancelPenalty"`
	Alerts                 []Alert              `xml:"ReservationAlerts>ReservationAlert"`
	Traces                 []Trace              `xml:"ReservationTraces>ReservationTrace"`
	RouteToProfiles        []RouteToProfile     `xml:"RouteToProfiles>RouteToProfile"`
	RouteToReservations    []RouteToReservation `xml:"RouteToReservations>RouteToReservation"` // phase 17l
	MarketSegmentCode      string               `xml:"marketSegmentCode,omitempty"`
	AsbProrated            string               `xml:"mfAsbProrated,omitempty"`
	ChannelCode            string               `xml:"mfchannelCode,omitempty"`
	ComplementaryCode      string               `xml:"mfcomplementaryCode,omitempty"`
	ConfidentialRate       string               `xml:"mfconfidentialRate,omitempty"`
	SourceCode             string               `xml:"mfsourceCode,omitempty"`
	ResCommentRPHs         string               `xml:"resCommentRPHs,omitempty"`
	ResGuestRPHs           string               `xml:"resGuestRPHs,omitempty"`
	RoomID                 string               `xml:"roomID,omitempty"`
	RoomInventoryCode      string               `xml:"roomInventoryCode,omitempty"`
	RoomStayRPH            string               `xml:"roomStayRPH,omitempty"`
	SpecialRequestRPHs     string               `xml:"specialRequestRPHs,omitempty"`
	ServiceRPHs            string               `xml:"serviceRPHs,omitempty"`            // links Services; one room stay per reservation, so not needed
	SelectedMembershipRPHs string               `xml:"selectedMembershipRPHs,omitempty"` // links SelectedMemberships (phase 17k)
	InventoryBlockCode     string               `xml:"inventoryBlockCode,omitempty"`     // not in samples
	ShareCode              string               `xml:"mfshareCode,omitempty"`            // "<partner V5 reservation ID>.<leg>"
	DiscountReason         string               `xml:"mfdiscountReason,omitempty"`       // fallback of Rate/Discount/mfdiscountReason (phase 43b)
}

type RatePlan struct {
	ReservationActionType string    `xml:"reservationActionType,attr,omitempty"`
	TimeSpan              *TimeSpan `xml:"TimeSpan"`
	Rates                 []Rate    `xml:"Rates>Rate"`
	MarketCode            string    `xml:"mfMarketCode,omitempty"`
	SourceCode            string    `xml:"mfsourceCode,omitempty"`
	RatePlanCode          string    `xml:"ratePlanCode,omitempty"`
	RatePlanRPH           string    `xml:"ratePlanRPH,omitempty"`
}

type Rate struct {
	RateBasisTimeUnitType string     `xml:"rateBasisTimeUnitType,attr,omitempty"`
	ReservationActionType string     `xml:"reservationActionType,attr,omitempty"`
	Amount                *Amount    `xml:"Amount"`
	Discount              *Discount  `xml:"Discount"`
	TimeSpan              *TimeSpan  `xml:"TimeSpan"`
	Adults                string     `xml:"mfAdults,omitempty"`
	Children              string     `xml:"mfChildren,omitempty"`
	Children1             string     `xml:"mfChildren1,omitempty"`
	Children2             string     `xml:"mfChildren2,omitempty"`
	Children3             string     `xml:"mfChildren3,omitempty"`
	Children4             string     `xml:"mfChildren4,omitempty"`
	Children5             string     `xml:"mfChildren5,omitempty"`
	Cribs                 string     `xml:"mfCribs,omitempty"`
	ExtraBeds             string     `xml:"mfExtraBeds,omitempty"`
	MarketCode            string     `xml:"mfMarketCode,omitempty"`
	SourceCode            string     `xml:"mfsourceCode,omitempty"`
	RateBasisUnits        string     `xml:"rateBasisUnits,omitempty"`
	RateRPH               string     `xml:"rateRPH,omitempty"`
	RateRoomType          string     `xml:"rateRoomType,omitempty"`
	ChildAges             []ChildAge `xml:"ReservationChildAges>ReservationChildAge"` // phase 17j
}

// ChildAge is one child's real age in V5 (ReservationChildAge/@childAge).
type ChildAge struct {
	Age string `xml:"childAge,attr,omitempty"`
}

// Transport is a V5 arrival or departure transport (phase 17j).
type Transport struct {
	Type     string `xml:"transportType,attr,omitempty"`
	Time     string `xml:"transportTime,omitempty"`
	ID       string `xml:"transportID,omitempty"`
	Required string `xml:"mftransportRequired,omitempty"`
	Location string `xml:"locationCode,omitempty"`
}

// Discount is a V5 rate period's discount: type PERCENT or AMOUNT, the value and its reason
// (phase 43b).
type Discount struct {
	Type     string `xml:"type,attr,omitempty"`
	ValueNum string `xml:"valueNum,omitempty"`
	Reason   string `xml:"mfdiscountReason,omitempty"`
}

type GuaranteeInfo struct {
	GuaranteeType    string            `xml:"guaranteeType,attr,omitempty"`
	MfGuaranteeType  string            `xml:"mfGuaranteeType,omitempty"`
	GuaranteeDeposit *AmountWithCancel `xml:"GuaranteeDeposit"`
}

// AmountWithCancel is GuaranteeDeposit and PaymentDue.
type AmountWithCancel struct {
	Amount              *Amount `xml:"Amount"`
	CancelIfNotReceived string  `xml:"cancelIfNotReceived,omitempty"`
	DueDate             string  `xml:"dueDate,omitempty"` // PaymentDue only; not sent (decisions.md 2026-10-27)
}

// CancelPenalty is a V5 cancellation or deposit rule of the stay (mfRuleType CANCEL or
// DEPOSIT). manualRule 0 = attached from the rate code: OPERA Cloud applies the rate plan's
// policy instead (phase 17d, decisions.md 2026-10-27).
type CancelPenalty struct {
	RuleType         string  `xml:"mfRuleType,attr,omitempty"`
	ManualRule       string  `xml:"manualRule,attr,omitempty"`
	CancelByDate     string  `xml:"cancelByDate,omitempty"`
	Amount           *Amount `xml:"Amount"`
	RuleScope        string  `xml:"mfRuleScope,omitempty"`
	Percentage       string  `xml:"mfPercentage,omitempty"`
	CancelPercentDue string  `xml:"mfCancelPercentDue,omitempty"`
	CancelRoomNights string  `xml:"mfCancelRoomNights,omitempty"`
	RuleDescription  string  `xml:"mfRuleDescription,omitempty"`
	RoomDeposit      string  `xml:"roomDeposit,omitempty"` // DEPOSIT rules: amounts V5 worked out; OPERA works out its own
	ActivityDeposit  string  `xml:"activityDeposit,omitempty"`
	RuleCode         string  `xml:"ruleCode,omitempty"`
}

type PaymentInstr struct {
	PaymentMethodType string            `xml:"paymentMethodType,attr,omitempty"`
	PaymentMethod     string            `xml:"mfPaymentMethod,omitempty"`
	PaymentDue        *AmountWithCancel `xml:"PaymentDue"`
	ResCreditCardRPH  string            `xml:"resCreditCardRPH,omitempty"`
}

// FixedCharge is a V5 reservation fixed charge (phase 17c); beginDate..endDate inclusive.
type FixedCharge struct {
	TransactionCode string `xml:"transactionCode,omitempty"`
	Quantity        string `xml:"quantity,omitempty"`
	Price           string `xml:"price,omitempty"`
	Frequency       string `xml:"frequency,omitempty"` // D in every sample
	BeginDate       string `xml:"beginDate,omitempty"`
	EndDate         string `xml:"endDate,omitempty"`
	Supplement      string `xml:"supplement,omitempty"` // named in the reverse-engineering report, not in samples
}

type InventoryItem struct {
	Type          string `xml:"type,attr,omitempty"`
	Item          string `xml:"item,omitempty"`
	Quantity      string `xml:"quantity,omitempty"`
	BeginDate     string `xml:"beginDate,omitempty"`
	EndDate       string `xml:"endDate,omitempty"`
	BeginDateTime string `xml:"beginDateTime,omitempty"`
	EndDateTime   string `xml:"endDateTime,omitempty"`
}

type Alert struct {
	ReservationActionType string `xml:"reservationActionType,attr,omitempty"`
	AlertCode             string `xml:"alertCode,omitempty"`
	AlertArea             string `xml:"alertArea,omitempty"`
	AlertDescription      string `xml:"alertDescription,omitempty"`
}

type Trace struct {
	TraceDate       string `xml:"traceDate,omitempty"`
	TraceDepartment string `xml:"traceDepartment,omitempty"`
	TraceText       string `xml:"traceText,omitempty"`
	Resolved        string `xml:"resolved,omitempty"`     // when the trace was resolved (phase 17p)
	ResolvedUser    string `xml:"resolvedUser,omitempty"` // V5 user who resolved it
}

type RouteToProfile struct {
	Code            string `xml:"code,attr,omitempty"`
	Folio           string `xml:"folio,attr,omitempty"`
	ResortProfileID string `xml:"mfResortProfileID,omitempty" mask:"id"`
	BeginDate       string `xml:"beginDate,omitempty"`
	EndDate         string `xml:"endDate,omitempty"`
	CompCovers      string `xml:"compCovers,omitempty"`
	CreditLimit     string `xml:"creditLimit,omitempty"`
	Day1            string `xml:"day1,omitempty"`
	Day2            string `xml:"day2,omitempty"`
	Day3            string `xml:"day3,omitempty"`
	Day4            string `xml:"day4,omitempty"`
	Day5            string `xml:"day5,omitempty"`
	Day6            string `xml:"day6,omitempty"`
	Day7            string `xml:"day7,omitempty"`
	RoutingPercent  string `xml:"routingPercent,omitempty"`
}

// RouteToReservation routes billing codes to another V5 reservation, e.g. a group's rooms to
// their master (phase 17l). It has the code, dates, weekdays and limits of RouteToProfile;
// folio and mfResortProfileID stay empty.
type RouteToReservation struct {
	RouteToProfile
	ReservationID     string `xml:"reservationID,omitempty" mask:"id"`
	ConfirmationLegNo string `xml:"mfConfirmationLegNo,omitempty"`
}

type ResGuest struct {
	ReservationActionType string          `xml:"reservationActionType,attr,omitempty"`
	InHouseTimeSpan       *TimeSpan       `xml:"InHouseTimeSpan"`
	References            []Reference     `xml:"ReservationReferences>ReservationReference"`
	ArrivalTime           string          `xml:"arrivalTime,omitempty"`
	DepartureTime         string          `xml:"departureTime,omitempty"`
	CheckoutDate          string          `xml:"checkoutDate,omitempty"` // not in samples
	CommissionPaidTo      string          `xml:"commissionPaidTo,omitempty"`
	ConfirmationLegNo     string          `xml:"mfConfirmationLegNo,omitempty" mask:"id"`
	PreRegistered         string          `xml:"preRegistered,omitempty"`
	ProfileRPHs           string          `xml:"profileRPHs,omitempty"`
	ResGuestRPH           string          `xml:"resGuestRPH,omitempty"`
	ReservationID         string          `xml:"reservationID,omitempty" mask:"id"`
	PaymentWindows        []PaymentWindow `xml:"PaymentWindows>PaymentWindow"`             // phase 17i
	ChildAges             []ChildAge      `xml:"ReservationChildAges>ReservationChildAge"` // phase 17j
	ArrivalTransport      *Transport      `xml:"ArrivalTransport"`
	DepartureTransport    *Transport      `xml:"DepartureTransport"`
}

// PaymentWindow is the payment method of a further V5 folio window (2 in the exports). Its
// card is a CreditCard, so the parser masks its number like every other card (hard rule 2).
type PaymentWindow struct {
	Folio         string      `xml:"folio,attr,omitempty"`
	PaymentMethod string      `xml:"mfPaymentMethod,omitempty"`
	CreditCard    *CreditCard `xml:"CreditCard"`
}

// Reference is an external reservation reference (GUESTID, PMSID, SYNXIS2, ...).
// SelectedMembership is the guest membership a V5 reservation is booked under (phase 17k).
type SelectedMembership struct {
	RPH         string `xml:"selectedMembershipRPH,omitempty"`
	ProgramCode string `xml:"programCode,omitempty"`
	AccountID   string `xml:"accountID,omitempty" mask:"id"`
	Level       string `xml:"mfmembershipCategory,omitempty"`
}

type Reference struct {
	Type            string `xml:"type,attr,omitempty"`
	ReferenceNumber string `xml:"referenceNumber,attr,omitempty" mask:"id"`
	LegNumber       string `xml:"legNumber,attr,omitempty"`
}

// ResProfile attaches a profile (guest, company, agent, group) to the reservation. Profile
// may be nil; transformers must not assume it is present (known bug 3).
type ResProfile struct {
	Profile       *Profile `xml:"Profile"`
	ResProfileRPH string   `xml:"resProfileRPH,omitempty"`
}

type RateService struct {
	Service *Service `xml:"Service"`
}

type Service struct {
	ReservationActionType string         `xml:"reservationActionType,attr,omitempty"`
	ReservationStatusType string         `xml:"reservationStatusType,attr,omitempty"`
	ServicePricingType    string         `xml:"servicePricingType,attr,omitempty"`
	Price                 *Amount        `xml:"Price"`
	ServicePrices         []ServicePrice `xml:"ServicePrices>ServicePrice"`
	TimeSpan              *TimeSpan      `xml:"TimeSpan"`
	AddToRate             string         `xml:"addToRate,omitempty"`
	PrintSeparate         string         `xml:"printSeparate,omitempty"`
	Quantity              string         `xml:"quantity,omitempty"`
	RatePlanCode          string         `xml:"ratePlanCode,omitempty"`
	ServiceInventoryCode  string         `xml:"serviceInventoryCode,omitempty"`
	ServiceRPH            string         `xml:"serviceRPH,omitempty"`
}

type ServicePrice struct {
	BeginDate string `xml:"beginDate,omitempty"`
	EndDate   string `xml:"endDate,omitempty"`
	UnitPrice string `xml:"unitPrice,omitempty"`
}

type ResComment struct {
	ReservationActionType string `xml:"reservationActionType,attr,omitempty"`
	Comment               string `xml:"comment,omitempty"`
	OriginatorCode        string `xml:"commentOriginatorCode,omitempty"`
	GuestViewable         string `xml:"guestViewable,omitempty"`
	CommentDate           string `xml:"mfcommentDate,omitempty"`
	CommentType           string `xml:"mfcommentType,omitempty"`
	ResCommentRPH         string `xml:"resCommentRPH,omitempty"`
}

type ResCreditCard struct {
	ReservationActionType string      `xml:"reservationActionType,attr,omitempty"`
	CreditCard            *CreditCard `xml:"CreditCard"`
	ResCreditCardRPH      string      `xml:"resCreditCardRPH,omitempty"`
}

// SpecialRequest is a reservation preference.
type SpecialRequest struct {
	Type                  string `xml:"mfSpecialRequestType,attr,omitempty"`
	ReservationActionType string `xml:"reservationActionType,attr,omitempty"`
	RequestCode           string `xml:"requestCode,omitempty"`
	RequestComments       string `xml:"requestComments,omitempty"`
	SpecialRequestRPH     string `xml:"specialRequestRPH,omitempty"`
}

type RoomRevenue struct {
	NetRoomRate *Amount `xml:"NetRoomRate"`
	StayDate    string  `xml:"stayDate,omitempty"`
}

type Image struct {
	InsertUser string `xml:"Describe>insertUser,omitempty"`
	UpdateUser string `xml:"Describe>updateUser,omitempty"`
	NumRooms   string `xml:"numRooms,omitempty"`
}
