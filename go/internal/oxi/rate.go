package oxi

import (
	"encoding/xml"
	"sort"
	"strconv"
	"strings"
)

// RateNS is the namespace of a V5 rate export (phase 13, KIBKK1 samples).
const RateNS = "rate.fidelio.6.0"

// RateHeader is the root of a V5 rate file (RateHeader, HEADERWITHDETAIL): one rate code with its
// header and its detail rows (date ranges with room types, packages and weekdays).
type RateHeader struct {
	XMLName     xml.Name `xml:"RateHeader"`
	Status      string   `xml:"rateStatus,attr,omitempty"`  // ACTIVE in all samples
	TaxIncluded string   `xml:"taxIncluded,attr,omitempty"` // YES / NO
	YieldStatus string   `xml:"yieldStatus,attr,omitempty"` // FULLY, ...
	SellSeq     string   `xml:"sellSequence,attr,omitempty"`
	MessageType string   `xml:"rateMessageType,attr,omitempty"`

	// Label is the OXI message number from <?Label hotel|RATE|<n>|...?>; 0 when absent. Of
	// several files with one rate code the highest wins (decisions.md 2026-10-25).
	Label int64 `xml:"-"`

	HotelCode       string   `xml:"hotelCode,omitempty"`
	CategoryText    string   `xml:"RateCategory>catDescription,omitempty"`
	Category        string   `xml:"RateCategory>category,omitempty"`
	Code            string   `xml:"rateCode,omitempty"`
	StartSell       string   `xml:"startSell,omitempty"`
	EndSell         string   `xml:"endSell,omitempty"`
	DisplayText     string   `xml:"displayText,omitempty"`
	FolioText       string   `xml:"folioText,omitempty"`
	LongInfo        string   `xml:"longInfo,omitempty"`
	ShortInfo       string   `xml:"shortInfo,omitempty"`
	MinLOS          string   `xml:"minLos,omitempty"`
	MaxLOS          string   `xml:"maxLos,omitempty"`
	Packages        []string `xml:"packages"`
	MarketCode      string   `xml:"marketCode,omitempty"`
	CommissionCode  string   `xml:"commissionCode,omitempty"`
	Commission      string   `xml:"commission,omitempty"`
	CurrencyCode    string   `xml:"foreignCurrencyDepartmentCode,omitempty"` // THB: the rate currency
	TransactionCode string   `xml:"departmentCode,omitempty"`
	Confidential    string   `xml:"confidential,omitempty"` // Y / N
	PrintRate       string   `xml:"printRate,omitempty"`
	Tiered          string   `xml:"rateTiered,omitempty"`
	Negotiated      string   `xml:"negotiated,omitempty"`
	DayUse          string   `xml:"dayUse,omitempty"`
	Complimentary   string   `xml:"complimentary,omitempty"`
	HouseUse        string   `xml:"houseUse,omitempty"`
	DayType         string   `xml:"dayType,omitempty"`
	Discount        string   `xml:"discount,omitempty"`
	PackageTxnCode  string   `xml:"packageTxnCode,omitempty"`
	// TransactionCodes are the transaction codes by room type (entityType ROOM_TYPE) or room
	// class; phase 40c (VPIRH: every rate; its OPERA Cloud refuses a rate plan without them).
	TransactionCodes   []RateTransactionCode `xml:"RateTransactionCodes>RateTransactionCode"`
	Details            []RateDetail          `xml:"RateDetails>RateDetail"`
	GDSAllowed         string                `xml:"gdsAllowed,omitempty"`
	RatePackages       []RatePackage         `xml:"RatePackages>RatePackage>Package"`
	RegionalAvail      string                `xml:"regionalAvailability,omitempty"`
	ChannelRestriction string                `xml:"channelRestriction,omitempty"`
	ChannelRateUpdate  string                `xml:"channelRateUpdate,omitempty"`
	DailyRate          string                `xml:"dailyRate,omitempty"`
	ROD                string                `xml:"rod,omitempty"`
	RODBased           string                `xml:"rodBased,omitempty"`
	BBAR               string                `xml:"bbar,omitempty"`
	BBARBased          string                `xml:"bbarBased,omitempty"`
	DBaseCompare       string                `xml:"dbaseCompare,omitempty"`
	MinOccupancy       string                `xml:"minOccupancy,omitempty"`
	MaxOccupancy       string                `xml:"maxOccupancy,omitempty"`
	SourceCode         string                `xml:"sourceCode,omitempty"`
	// BAR / ROD / daily base offsets: no OHIP rate plan field (decisions.md 2026-11-26), read so
	// they are reported as not migrated rather than unread.
	RODBaseFltPct    string   `xml:"rodBaseFltPct,omitempty"`
	RODBaseRounding  string   `xml:"rodBaseRounding,omitempty"`
	BBARBaseFltPct   string   `xml:"bbarBaseFltPct,omitempty"`
	BBARBaseRounding string   `xml:"bbarBaseRounding,omitempty"`
	BBARBaseAmount   string   `xml:"bbarBaseAmount,omitempty"`
	DBaseFltPct      string   `xml:"dbaseFltPct,omitempty"`
	DBaseRounding    string   `xml:"dbaseRounding,omitempty"`
	RoomTypes        []string `xml:"roomTypeList"`
	MFNUpload        string   `xml:"mfnUpload,omitempty"`
	RateFloor        string   `xml:"rateFloor,omitempty"`
	Membership       string   `xml:"membership,omitempty"`
	AdvBaseRateCode  string   `xml:"advBaseRateCode,omitempty"`
	AdvBaseRounding  string   `xml:"advBaseRounding,omitempty"`
	// BaseRateCode is the V5 rate this one is based on (not the advanced base rate). Its link
	// is not migrated yet (phase 40d): the rate is posted with its own exported amounts.
	BaseRateCode       string `xml:"baseRateCode,omitempty"`
	ExchangePosting    string `xml:"exchangePostingType,omitempty"`
	BBARCompare        string `xml:"bbarCompare,omitempty"`
	FullDailyDetails   string `xml:"fullDailyRateDetails,omitempty"`
	Redemption         string `xml:"redemption,omitempty"`
	ApartmentBilling   string `xml:"apartmentBillingCycle,omitempty"`
	AdvBaseCompare     string `xml:"advBaseCompare,omitempty"`
	DefaultHighestBar  string `xml:"defaultToHighestBar,omitempty"`
	RepeatRhythm       string `xml:"repeatPostingRhythm,omitempty"`
	DiscountPercentage string `xml:"discountRatePercentage,omitempty"`
}

// RateDetail is one V5 rate detail row: a date range with its room types, packages, weekdays
// and its own amounts and/or the offset from the advanced base rate (KIBKK1 carries only the
// offset, PDXSIN TCBAR and VPIRH only amounts).
type RateDetail struct {
	RateCode      string   `xml:"rateCode,omitempty"`
	Start         string   `xml:"startDate,omitempty"`
	End           string   `xml:"endDate,omitempty"`
	RoomTypes     []string `xml:"roomTypeList"`
	Packages      []string `xml:"packages"`
	Rate1         string   `xml:"rate1,omitempty"` // 1 to 5 persons
	Rate2         string   `xml:"rate2,omitempty"`
	Rate3         string   `xml:"rate3,omitempty"`
	Rate4         string   `xml:"rate4,omitempty"`
	Rate5         string   `xml:"rate5,omitempty"`
	ExtraBed      string   `xml:"extraBed,omitempty"` // extra adult (decisions.md 2026-11-26)
	Monday        string   `xml:"RateDaysOfWeek>monday,omitempty"`
	Tuesday       string   `xml:"RateDaysOfWeek>tuesday,omitempty"`
	Wednesday     string   `xml:"RateDaysOfWeek>wednesday,omitempty"`
	Thursday      string   `xml:"RateDaysOfWeek>thursday,omitempty"`
	Friday        string   `xml:"RateDaysOfWeek>friday,omitempty"`
	Saturday      string   `xml:"RateDaysOfWeek>saturday,omitempty"`
	Sunday        string   `xml:"RateDaysOfWeek>sunday,omitempty"`
	FreeChildren  string   `xml:"freeChildren,omitempty"`
	AdvBaseFltPct string   `xml:"advBaseFltPct,omitempty"` // FLT / PCT
	AdvBaseAmount string   `xml:"advBaseAmount,omitempty"`
	BAR           string   `xml:"bar,omitempty"`
	BARFltPct     string   `xml:"barFltPct,omitempty"`
	BARRounding   string   `xml:"barRounding,omitempty"`

	// Child prices (phases 40a/40e local, decisions.md 2026-11-26): the extra child (child), the
	// child in its own room, and the child age-bucket prices in the parents' room. The ChildExc
	// thresholds have no OPERA Cloud field.
	Child            string `xml:"child,omitempty"`
	Child1OwnRoom    string `xml:"child1RateOwnRoom,omitempty"`
	Child1ParentRoom string `xml:"child1RateParentRoom,omitempty"`
	Child2ParentRoom string `xml:"child2RateParentRoom,omitempty"`
	Child3ParentRoom string `xml:"child3RateParentRoom,omitempty"`
	ChildExc1        string `xml:"childExcThreshold1,omitempty"`
	ChildExc2        string `xml:"childExcThreshold2,omitempty"`
	ChildExc3        string `xml:"childExcThreshold3,omitempty"`
}

// RateTransactionCode is one V5 rate transaction code for a room type or a room class.
type RateTransactionCode struct {
	TransactionCode string `xml:"transactionCode,attr,omitempty"`
	EntityType      string `xml:"entityType,omitempty"` // ROOM_TYPE (all VPIRH exports) or ROOM_CLASS
	EntityValue     string `xml:"entityValue,omitempty"`
}

// RatePackage is the V5 package definition embedded in a rate (namespace
// packages.fidelio.3.0). Packages are referenced by code only and never created
// (decisions.md 2026-10-25); the definition is read so nothing is reported as unread.
type RatePackage struct {
	CalculationRule  string `xml:"calculationRule,attr,omitempty"`
	PostingRhythm    string `xml:"postingRhythm,attr,omitempty"`
	PackageElement   string `xml:"packageElement,attr,omitempty"`
	AddToRateMode    string `xml:"addToRateMode,attr,omitempty"`
	HotelCode        string `xml:"hotelCode,omitempty"`
	Code             string `xml:"packageCode,omitempty"`
	Description      string `xml:"packageDescription,omitempty"`
	PrintSeparately  string `xml:"printSeperately,omitempty"`
	AddToRate        string `xml:"addToRate,omitempty"`
	TaxIncluded      string `xml:"taxIncluded,omitempty"`
	Allowance        string `xml:"allowance,omitempty"`
	CurrencyCode     string `xml:"currencyCode,omitempty"`
	SellSeparate     string `xml:"sellSeparate,omitempty"`
	PostNextDay      string `xml:"postNextDay,omitempty"`
	Formula          string `xml:"formula,omitempty"` // V5 PL/SQL; not migrated
	Catering         string `xml:"cateringPackage,omitempty"`
	ForecastNextDay  string `xml:"forecastNextDay,omitempty"`
	OverrideFixed    string `xml:"overrideFixedRate,omitempty"`
	InactiveDetails  string `xml:"containsInactiveDetails,omitempty"`
	HasInventoryItem string `xml:"hasInvItems,omitempty"`
}

// oxiLabel returns the message number of the <?Label hotel|TYPE|<n>|STATUS?> instruction
// before the root element, or 0 when there is none.
func oxiLabel(data []byte) int64 {
	d := newDecoder(data)
	for {
		tok, err := d.Token()
		if err != nil {
			return 0
		}
		switch t := tok.(type) {
		case xml.ProcInst:
			if t.Target != "Label" {
				continue
			}
			parts := strings.Split(strings.TrimSpace(string(t.Inst)), "|")
			if len(parts) < 3 {
				return 0
			}
			n, err := strconv.ParseInt(strings.TrimSpace(parts[2]), 10, 64)
			if err != nil {
				return 0
			}
			return n
		case xml.StartElement:
			return 0
		}
	}
}

// RateFile is a parsed rate file with its path, for LatestRates.
type RateFile struct {
	Path string
	Rate *RateHeader
}

// LatestRates keeps, per rate code, the file with the highest OXI label (decisions.md
// 2026-10-25: successive messages of one rate code are versions of it). It returns the kept
// files sorted by rate code and the superseded ones sorted by path. A tie on the label keeps
// the later path, so the result does not depend on the input order.
func LatestRates(files []RateFile) (latest, superseded []RateFile) {
	best := map[string]RateFile{}
	for _, f := range files {
		cur, ok := best[f.Rate.Code]
		switch {
		case !ok:
			best[f.Rate.Code] = f
		case f.Rate.Label > cur.Rate.Label || (f.Rate.Label == cur.Rate.Label && f.Path > cur.Path):
			superseded = append(superseded, cur)
			best[f.Rate.Code] = f
		default:
			superseded = append(superseded, f)
		}
	}
	for _, f := range best {
		latest = append(latest, f)
	}
	sort.Slice(latest, func(i, j int) bool { return latest[i].Rate.Code < latest[j].Rate.Code })
	sort.Slice(superseded, func(i, j int) bool { return superseded[i].Path < superseded[j].Path })
	return latest, superseded
}
