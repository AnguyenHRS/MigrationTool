package oxi

import "encoding/xml"

// BlockNS is the namespace of an allotment (block) export (phase 8d, OGP samples).
const BlockNS = "allotment.fidelio.6.0"

// Block is the root of a V5 allotment file (InventoryBlockNotification). The associated
// profiles are full profile copies, like the profiles embedded in a reservation.
type Block struct {
	XMLName          xml.Name `xml:"InventoryBlockNotification"`
	CodeType         string   `xml:"inventoryBlockCodeType,attr,omitempty"`
	NotificationType string   `xml:"inventoryBlockNotificationType,attr,omitempty"`
	StatusType       string   `xml:"inventoryBlockStatusType,attr,omitempty"`
	BlockType        string   `xml:"mfBlockType,attr,omitempty"` // NONELASTIC in all samples
	MessageType      string   `xml:"mfBlockMessageType,attr,omitempty"`
	BookingType      string   `xml:"mfBookingType,attr,omitempty"`
	SubAllotment     string   `xml:"subAllotment,attr,omitempty"`
	// Label is the OXI message number from <?Label hotel|ALLOTMENT|<n>|...?>; 0 when absent. A
	// run can hold several files of one block code; the newest is posted (phase 59a).
	Label int64 `xml:"-"`

	HotelCode          string             `xml:"HotelReference>hotelCode,omitempty"`
	Name               string             `xml:"inventoryBlockName,omitempty"`
	Code               string             `xml:"inventoryBlockGroupingCode,omitempty"`
	Codes              string             `xml:"inventoryBlockCodes,omitempty"` // e.g. RESVTYPE=DBLK
	TimeSpan           *TimeSpan          `xml:"BlockTimeSpan"`
	PriceViewable      string             `xml:"priceViewable,omitempty"`
	PricePrintable     string             `xml:"pricePrintable,omitempty"`
	Profiles           []Profile          `xml:"AssociatedProfiles>Profile"`
	Grid               []BlockGridRow     `xml:"InventoryBlocks>InventoryBlock"`
	RatePlanCodes      string             `xml:"ratePlanCodes,omitempty"`
	MarketCode         string             `xml:"mfMarketCode,omitempty"`
	SourceCode         string             `xml:"mfSourceCode,omitempty"`
	ChannelCode        string             `xml:"mfChannelCode,omitempty"`
	OriginatorCode     string             `xml:"mfBlockOriginatorCode,omitempty"`
	CutoffDays         string             `xml:"mfCutoffDays,omitempty"`
	ReservationType    string             `xml:"mfReservationType,omitempty"`
	BookingStatus      string             `xml:"mfBookingStatus,omitempty"`
	CurrencyCode       string             `xml:"mfCurrencyCode,omitempty"`
	CateringFlag       string             `xml:"mfCateringFlag,omitempty"`
	Udfs               []Udf              `xml:"Udfs>Udf"`
	ContractFinalized  string             `xml:"Catering>contractFinalized,omitempty"`
	Relationships      []Relationship     `xml:"Relationships>Relationship"`
	Owner              string             `xml:"owner,omitempty"`
	RateCodes          []BlockRateCode    `xml:"AllotmentRateCodes>AllotmentRateCode"`
	ResortAllotmentID  string             `xml:"mfResortAllotmentId,omitempty" mask:"id"`
	SyncContract       string             `xml:"syncContract,omitempty"`
	AllowAltDates      string             `xml:"allowAlternateDates,omitempty"`
	SfaAttachments     string             `xml:"sfaAttachments,omitempty"`
	AgendaCurrencyCode string             `xml:"agendaCurrencyCode,omitempty"`
	RateOverride       string             `xml:"rateOverride,omitempty"`
	Classification     string             `xml:"allotmentClassification,omitempty"`
	NonCompete         string             `xml:"nonCompete,omitempty"`
	RateGuaranteed     string             `xml:"rateGuaranteed,omitempty"`
	RateProtection     string             `xml:"rateProtection,omitempty"`
	RemoteOwners       []BlockRemoteOwner `xml:"RemoteOwners>RemoteOwner"`
	Entity             *BlockEntity       `xml:"AllotmentEntity"`

	// A block cancelled, lost or refused in V5 comes with inventoryBlockStatusType="CANCEL",
	// its V5 reason and the day it was cancelled (user's sample Newsamples/Block_Cancelled, EH
	// 2276 LOS "CLI Client Unresponsive", 2301 CLX "07 Other (Hotel)"; phase 59g).
	CancelCode        string `xml:"cancelCode,omitempty"`
	CancelDescription string `xml:"cancelDescription,omitempty"`
	CancelDate        string `xml:"cancelDate,omitempty"`
}

// BlockGridRow is one room type on one night of the block grid.
type BlockGridRow struct {
	ActionType    string `xml:"actionType,attr,omitempty"`
	RoomType      string `xml:"inventoryCode,omitempty"`
	Rooms         string `xml:"numberToBlock,omitempty"` // allotted
	Date          string `xml:"mfInventoryDate,omitempty"`
	Sold          string `xml:"mfNumberSold,omitempty"`
	Rate1         string `xml:"mfRate1,omitempty"` // 1-4 person rates
	Rate2         string `xml:"mfRate2,omitempty"`
	Rate3         string `xml:"mfRate3,omitempty"`
	Rate4         string `xml:"mfRate4,omitempty"`
	ProjectedOcc1 string `xml:"mfProjectedOcc1,omitempty"`
	ProjectedOcc2 string `xml:"mfProjectedOcc2,omitempty"`
	ProjectedOcc3 string `xml:"mfProjectedOcc3,omitempty"`
	ProjectedOcc4 string `xml:"mfProjectedOcc4,omitempty"`
	CutoffDate    string `xml:"mfCutoffDate,omitempty"`
	PickedUpOcc1  string `xml:"mfPickedUpOcc1,omitempty"`
	PickedUpOcc2  string `xml:"mfPickedUpOcc2,omitempty"`
	PickedUpOcc3  string `xml:"mfPickedUpOcc3,omitempty"`
	PickedUpOcc4  string `xml:"mfPickedUpOcc4,omitempty"`
	FixedRate     string `xml:"fixedRate,omitempty"`
}

// Relationship groups the relations of a block or a profile (relationship.fidelio.3.0;
// sourceSystem OPERA or absent, destinationSystem ORS).
type Relationship struct {
	SourceSystem      string     `xml:"sourceSystem,attr,omitempty"`
	DestinationSystem string     `xml:"destinationSystem,attr,omitempty"`
	Relations         []Relation `xml:"Relations>Relation"`
}

// Relation links the block or profile to a profile (relatedToObjectSourceId = V5 profile ID).
// relatedToObjectDestId is the ORS ID of that profile, not an OPERA Cloud ID.
type Relation struct {
	Relation        string `xml:"relation,attr,omitempty"` // block: AGENT, ACCOUNT; profile: CONTACT, C-MASTER, ...
	SourceID        string `xml:"objectSourceId,omitempty" mask:"id"`
	DestID          string `xml:"objectDestId,omitempty"`
	RelatedType     string `xml:"relatedToObjectType,omitempty"` // TRAVEL_AGENT, COMPANY, CORPORATE, ...
	RelatedSourceID string `xml:"relatedToObjectSourceId,omitempty" mask:"id"`
	RelatedDestID   string `xml:"relatedToObjectDestId,omitempty" mask:"id"` // profiles only (ORS ID)
	RelatedInfo     string `xml:"relatedToObjectInfo,omitempty"`             // profiles only: the other profile's name
	Primary         string `xml:"primaryRelation,omitempty"`
	DefaultPrint    string `xml:"defaultPrint,omitempty"`
	Description     string `xml:"relationDescription,omitempty"` // profiles only: "Employee", ...
}

type BlockRateCode struct {
	RateType string `xml:"rateType,attr,omitempty"`
	RateCode string `xml:"rateCode,attr,omitempty"`
	Primary  string `xml:"rateprimary,attr,omitempty"`
}

type BlockRemoteOwner struct {
	Resort    string `xml:"ownerResort,omitempty"`
	Code      string `xml:"ownerCode,omitempty"`
	Origin    string `xml:"ownerOrigin,omitempty"`
	LastName  string `xml:"lastName,omitempty"`
	FirstName string `xml:"firstName,omitempty"`
}

type BlockEntity struct {
	DateProtection string `xml:"AllotDateProtection,omitempty"`
	Packages       string `xml:"AllotPackages,omitempty"`
}
