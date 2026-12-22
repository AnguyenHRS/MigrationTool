// Package catalogue loads the OPERA Cloud reference lists once per run (known bug 7: the
// original re-read the preference list for every profile), keeps them in memory, and writes
// or reads a snapshot so `transform` and the golden tests work offline.
package catalogue

// Bindings tie each mapping file (name without .json) to the cloud list its cloud codes
// come from. An empty list means the file has no cloud list: fixed OHIP values or nothing
// to compare with; those files are resolved through their explicit mappings only.
// The original tool filled each file's keys from the cloud lists, so a correct binding
// covers nearly all of a file's keys; `catalogue snapshot` prints that coverage.
var Bindings = map[string]string{
	"AddressTypesMapping":              ListAddressTypes,
	"AlertsMapping":                    ListAlertCodes,
	"AllocationToBlockStatusMapping":   "", // fixed OHIP values (Initial, Actual, Pickup, ...)
	"BlockOwnerCodesMapping":           ListBlockOwners,
	"BlockRateOverrideReasonsMapping":  ListBlockRateOverrideReasons,
	"BlockStatusMapping":               ListBlockStatuses,
	"BookingMediumMapping":             "", // no matching cloud list
	"CancellationPolicyCodesMapping":   ListCancellationPolicies,
	"CancellationReasonCodesMapping":   ListCancellationReasons, // optional (decisions.md 2026-10-24)
	"ComissionCodesMapping":            ListCommissionCodes,
	"CommentLocationTypesMapping":      ListNoteLocationsReservation, // getListOfValues ReservationNoteTypes (phase 24c)
	"CommentTypeProfileMapping":        ListNoteTypesProfile,         // department ACCOUNT (phase 17f; PROFILE and GUEST are empty on UAT)
	"CommentTypesMapping":              ListNoteTypesReservation,
	"BlockNoteTypesMapping":            ListNoteTypesBlock, // optional file (phase 24c), department BOOKING
	"DepartmentCodesMapping":           ListDepartments,
	"DepositPolicyCodesMapping":        ListDepositPolicies,
	"DiscountReasonCodesMapping":       ListDiscountReasons, // optional (phase 43b), only with sendDiscounts
	"EmailTypesMapping":                ListCommunicationTypeEmail,
	"GuaranteeCodesMapping":            ListGuaranteeCodes,
	"HotelPreferencesGlobalMapping":    "", // optional; Y/N over GROUP|CODE keys (decisions.md 2026-11-23)
	"HotelPreferencesGroupMapping":     ListPreferenceGroups,
	"HotelPreferencesMapping":          ListPreferences,
	"HotelPreferencesPairMapping":      ListPreferencePairs, // optional; keys GROUP|CODE (decisions.md 2026-10-23)
	"HotelPreferencesToGroupMapping":   ListPreferenceGroups,
	"IdentificationTypesMapping":       ListIdentificationTypes,
	"InventoryItemCodesMapping":        ListItemCodes,
	"InventoryItemTypesMapping":        ListInvItemsClasses,
	"KeywordTypesMapping":              ListKeywordTypes, // optional (decisions.md 2026-10-27)
	"LanguageMappings":                 ListLanguageCodes,
	"MarketCodesMapping":               ListMarketCodes,
	"MembershipLevelsMapping":          ListMembershipLevels,
	"MembershipTypesMapping":           ListMembershipTypes,
	"OutOfOrderReasonsMapping":         ListOutOfOrderReasons, // optional (decisions.md 2026-10-26)
	"PackageGroupsMapping":             "",                    // no matching cloud list
	"PackageProductMapping":            ListPackages,
	"PaymentTypesMapping":              ListPaymentMethods,
	"PhoneMappings":                    ListPhoneTypes,
	"ProfileRelationshipsMapping":      ListRelationships, // optional (phase 17s)
	"ProfileRestrictionReasonsMapping": ListProfileRestrictionReasons,
	"RateCategoriesMapping":            ListRateCategories,
	"RateClassesMapping":               ListRateClasses,
	"RatePlanMapping":                  ListRatePlans,
	"ReservationTypeToBlockStatus":     ListGuaranteeCodes,     // V5 reservation types are guarantee codes (TBLK, DBLK, TALL)
	"RestrictionCodesMapping":          "",                     // fixed OHIP values (Closed, ClosedForArrival, ...)
	"RevenueBucketCodesMapping":        ListRevenueBucketCodes, // PROFILE bucket codes, for stay revenue (decisions.md 2026-10-24)
	"RoomTypesMapping":                 ListRoomTypes,
	"RoomsMapping":                     ListRooms,
	"RoutingCodesMapping":              "", // billing instruction codes (RO, RB); no cloud list loaded yet
	"SourceCodesMapping":               ListSourceCodes,
	"SourceGroupMapping":               ListSourceGroups,
	"TransactionCodesMapping":          ListTransactionCodes,
	"TransportTypesMapping":            ListTransportTypes,
	"VipStatusesMapping":               ListVIPStatuses,

	"BlockCancellationReasonCodesMapping": ListBlockCancellationReasons, // optional (phase 59g)
}

// PreferencePair is a preference as its group and code, "GROUP|CODE": the cloud key of
// HotelPreferencesPairMapping, and, as "TYPE|CODE", its V5 value.
func PreferencePair(group, code string) string { return group + "|" + code }

// List names; each is one snapshot file <name>.json (preferencePairs and relationships excepted).
const (
	ListAddressTypes              = "addressTypes"
	ListBankAccounts              = "bankAccounts" // code = bank account ID; no mapping file (setting commissionBankAccount)
	ListAlertCodes                = "alertCodes"
	ListBlockCancellationReasons  = "blockCancellationReasons" // phase 59g
	ListBlockOwners               = "blockOwners"
	ListBlockRateOverrideReasons  = "blockRateOverrideReasons"
	ListBlockStatuses             = "blockStatuses"
	ListCancellationPolicies      = "cancellationPolicies"
	ListCancellationReasons       = "cancellationReasons"
	ListCommissionCodes           = "commissionCodes"
	ListCommunicationTypeEmail    = "communicationTypeEmail"
	ListDepartments               = "departments"
	ListDepositPolicies           = "depositPolicies"
	ListDiscountReasons           = "discountReasons" // phase 43b
	ListGuaranteeCodes            = "guaranteeCodes"
	ListIdentificationTypes       = "identificationTypes"
	ListInvItemsClasses           = "invItemsClasses"
	ListItemCodes                 = "itemCodes"
	ListKeywordTypes              = "keywordTypes"
	ListLanguageCodes             = "languageCodes"
	ListMarketCodes               = "marketCodes"
	ListMembershipLevels          = "membershipLevels"
	ListMembershipTypes           = "membershipTypes"
	ListNoteTypesProfile          = "noteTypesProfile"
	ListNoteTypesReservation      = "noteTypesReservation"
	ListNoteTypesBlock            = "noteTypesBlock"
	ListNoteLocationsReservation  = "noteLocationsReservation"
	ListOutOfOrderReasons         = "outOfOrderReasons"
	ListPackages                  = "packages"
	ListPaymentMethods            = "paymentMethods"
	ListPaymentTypes              = "paymentTypes"
	ListPhoneTypes                = "phoneTypes"
	ListPreferences               = "preferences"
	ListPreferenceGroups          = "preferenceGroups"
	ListPreferencePairs           = "preferencePairs" // derived from preferences, never stored
	ListProfileRestrictionReasons = "profileRestrictionReasons"
	ListRateCategories            = "rateCategories"
	ListRateClasses               = "rateClasses"
	ListRatePlans                 = "ratePlans"
	ListRatePlansNotOnSale        = "ratePlansNotOnSale" // rates getRatePlansLOV leaves out (phase 61a)
	ListRelationshipPairs         = "relationshipPairs"  // crmcfg profile links, one item per pair (phase 17s)
	ListRelationships             = "relationships"      // derived from relationshipPairs, never stored
	ListReservationStatuses       = "reservationStatuses"
	ListRevenueBucketCodes        = "revenueBucketCodes" // bucket type PROFILE only
	ListRevenueBucketTypes        = "revenueBucketTypes"
	ListRooms                     = "rooms"
	ListRoomTypes                 = "roomTypes"
	ListSourceCodes               = "sourceCodes"
	ListSourceGroups              = "sourceGroups"
	ListTransactionCodes          = "transactionCodes"
	ListTransportTypes            = "transportTypes"
	ListVIPStatuses               = "vipStatuses"
)
