package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode/utf8" // zone names must load on Windows, which has no zoneinfo database

	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/v5key"
)

// Settings are the non-secret behaviour options from docs/cli-contract.md.
// Pointer fields have no default; nil means "not set".
type Settings struct {
	CheckIn bool `json:"checkIn"`
	// CheckInIgnoreWarnings sends postCheckIn with ignoreWarnings true, as the Oracle samples
	// do: OPERA Cloud then checks in past its warnings (a Clean, not Inspected, room), which
	// the screen would ask about. Off by default (decisions.md 2026-10-22: a warning stops the
	// check-in); each check-in made with it on is reported.
	CheckInIgnoreWarnings bool `json:"checkInIgnoreWarnings"`
	// ForceAssignRoom (phase 46a, user 2026-11-28) sends every postRoomAssignment with all the
	// override flags of the user's working request (transform.RoomAssignmentForce): PDXSIN-UAT
	// refused rooms that were Clean, not Inspected (FOF00081), and rooms an earlier guest still
	// held (FOF00041). Off by default; each room assigned with it on is reported.
	ForceAssignRoom bool `json:"forceAssignRoom"`
	// PostCardNumbers: a card without a token is sent with its full number from the export
	// (decisions.md 2026-10-31); on a UAT host the test number of its type instead. A masked or
	// partial value goes as is on every host (decisions.md 2026-11-21). Off by default; the
	// Connection screen switches it on with the day code.
	PostCardNumbers bool `json:"postCardNumbers"`
	// CardBrands (phase 39a, settings.json only) gives the brand of the hotel's own V5 card types
	// (VAW -> VA), used for cardType when the number gives none (masked export value) and the V5
	// type is no brand itself. Values must be brands (oxi.Brands); nil = no hotel types.
	CardBrands map[string]string `json:"cardBrands"`
	// OverwriteCardType (phase 39d, settings.json only): when set, every card sent from the export
	// goes with this cardType (e.g. ZZ), the brand lookup skipped; nil = the card's brand.
	OverwriteCardType *string `json:"overwriteCardType"`
	// UpdateChangedRecords: a record already in OPERA Cloud whose export changed is updated
	// with the whole record from V5 (phase 19, decisions.md 2026-10-31). Off by default, so a
	// re-run of an old folder never overwrites what the hotel changed in OPERA Cloud.
	UpdateChangedRecords bool `json:"updateChangedRecords"`
	// ResendUnchangedRecords (phase 47, user 2026-11-28): every done record met again is sent
	// again through the update path, also when its export is unchanged or its version is in
	// OPERA Cloud already (production profiles matched without their UDFs and notes). Off by
	// default; it stays on until switched off, so every run re-sends all done records. Needs
	// updateChangedRecords on in the CLI (the app always runs with it on).
	ResendUnchangedRecords bool `json:"resendUnchangedRecords"`
	// CreateProfileFromReservationXML (phase 40b, settings.json only): a profile found only
	// inside a reservation or block file is created from that copy (searched by the V5 ID
	// keyword, then by identity, first). Off by default: such a profile is never created and
	// its reservation or block waits for the profile's own file (decisions.md 2026-11-26).
	CreateProfileFromReservationXML bool `json:"createProfileFromReservationXML"`
	CombineShares                   bool `json:"combineShares"`
	// ShareOverrideInventory (phase 25a, settings.json only): with combineShares on, the joining
	// leg of a share that will be combined is created with overrideInventoryCheck, and pre-flight
	// counts the share as one room (the main leg). Off by default (decisions.md 2026-10-08/22:
	// a shortfall is an error).
	ShareOverrideInventory bool `json:"shareOverrideInventory"`
	// ShareAutoBorrow (phase 38a test, settings.json only): with combineShares on, the joining
	// leg of a share that will be combined and carries a block is created with
	// autoBorrowFromHouse (UAT 2026-11-26: overrideInventoryCheck does not pass a full block).
	ShareAutoBorrow bool `json:"shareAutoBorrow"`
	// ShareWithoutBlock (phase 38a test B6, settings.json only): with combineShares on, that
	// joining leg is created without its block and linked once the share is joined.
	ShareWithoutBlock bool `json:"shareWithoutBlock"`
	// SharerOwnPMSID (phase 35e, Step 1 Connect, Migration postings): a reservation whose PMSID
	// reference is another reservation's (an OXI export copies the main leg's PMSID onto each
	// embedded sharer) is sent with its own ID as PMSID. Off by default: such a reservation is a
	// validation error, never posted with the other reservation's PMSID (decisions.md 2026-11-24).
	SharerOwnPMSID         bool    `json:"sharerOwnPMSID"`
	CancellationSync       bool    `json:"cancellationSync"`
	UseDefaultMappingValue bool    `json:"useDefaultMappingValue"`
	ChildBuckets           [][]int `json:"childBuckets"`
	// ChildBucketAges is the age sent for a child counted in V5 bucket n (mfChildren<n>) without
	// an age, one per V5 bucket (1-5 ages, each 0-17; phase 26b). nil = each childBuckets max.
	ChildBucketAges []int `json:"childBucketAges"`
	// AmendChildAges (Connection screen switch, phase 26b, docs/child-ages.md rules 3 and 4):
	// every age sent is fitted to the loaded OPERA Cloud buckets and children in no V5 bucket get
	// ChildAgeNoBucket. Off: ages are sent as the extract has them, and an age outside the loaded
	// buckets is an error before posting. Needs childBucketsLoaded.
	AmendChildAges bool `json:"amendChildAges"`
	// ChildAgeNoBucket is the age sent for a child in no V5 bucket while AmendChildAges is on;
	// nil = such a child is sent without an age (warning).
	ChildAgeNoBucket *int `json:"childAgeNoBucket"`
	// ChildBucketsLoaded is when childBuckets was read from OPERA Cloud (Connection screen,
	// phase 26a), RFC 3339; "" = not loaded (typed or the default buckets).
	ChildBucketsLoaded  string   `json:"childBucketsLoaded"`
	PseudoRoomTypes     []string `json:"pseudoRoomTypes"`
	DefaultRatePlanCode *string  `json:"defaultRatePlanCode"`
	DueOutRatePlanCode  *string  `json:"dueOutRatePlanCode"` // cloud rate of due-outs posted as day use (phase 18g); nil = Ignore
	// DefaultCancellationReason is the cloud cancellation reason of a V5 cancellation without
	// mfCancellationCode (phase 42b); nil = such a cancellation is an error.
	DefaultCancellationReason *string `json:"defaultCancellationReason"`
	// SendDiscounts (phase 43b, user 2026-11-27): a V5 rate discount is sent as discount.percent
	// or discount.amount with its discountReason, and OPERA Cloud takes it off the V5 amount.
	// Off (default): the V5 amount is sent as it is, with a zero discount and a warning, as the
	// V5 amount may already be after the discount (HRSSG exports).
	SendDiscounts        bool    `json:"sendDiscounts"`
	DefaultPaymentMethod *string `json:"defaultPaymentMethod"` // cloud code for reservations without one
	// DefaultLanguage is the OPERA Cloud language code sent for a person's or an address's
	// language that is empty in V5 (phase 23i, known bug 1); nil = such a profile is an error.
	DefaultLanguage *string `json:"defaultLanguage"`
	// CommissionBankAccount is the hotel's cloud bank account ID (lov getBankAccountsLOV) of every
	// travel-agent commission account (phase 17m): V5 has no bank account. nil = commissions not sent.
	CommissionBankAccount       *string `json:"commissionBankAccount"`
	UDFStampPrefix              *string `json:"udfStampPrefix"` // nil = hotel ID
	LastNameAllCapitals         bool    `json:"lastNameAllCapitals"`
	SkipSystemComments          bool    `json:"skipSystemComments"`
	ArrivalDepartureToLocalTime bool    `json:"arrivalDepartureToLocalTime"` // not used; kept so a file that has the key loads
	HotelTimeZone               *string `json:"hotelTimeZone"`               // IANA name; nil = this machine's zone
	Workers                     int     `json:"workers"`                     // files processed at once
	// PauseAfterErrors: calls in a row without an answer, or with a 5xx, 401 or 403, that pause a
	// live post (the outage breaker, phase 32f); 0 = off.
	PauseAfterErrors int    `json:"pauseAfterErrors"`
	ARAccounts       bool   `json:"arAccounts"`    // create AR accounts from mfARNumber
	ARAccountType    string `json:"arAccountType"` // type of those accounts
	ARAddressType    string `json:"arAddressType"` // address type the accounts point at
	// AddMissingARAddress (phase 53, default on): a cloud profile without an address of
	// arAddressType gets the V5 primary address added as one before its AR account is created.
	AddMissingARAddress bool `json:"addMissingARAddress"`
	// MissingARAddressText (phase 53b): with addMissingARAddress on, a V5 profile without any
	// address gets an AR address with only this line, for the hotel to complete in OPERA Cloud.
	// "" = no placeholder: such an AR account is not created.
	MissingARAddressText string   `json:"missingARAddressText"`
	ProfileMatchFields   []string `json:"profileMatchFields"`
	// V5IDKeywordType is the OPERA Cloud keyword type that carries the V5 profile ID on every
	// profile (phase 22b, decisions.md 2026-11-13): the exact key of the duplicate search.
	// nil = no stamp and no stamp search.
	V5IDKeywordType *string `json:"v5IdKeywordType"`
	// CashierID is the OPERA Cloud cashier the utilities post payments under (deposit ledger;
	// UAT refuses a deposit without one: FOF00094 Invalid Cashier). nil = not set.
	CashierID *int `json:"cashierId"`
	// MigrationPaymentMethod is the OPERA Cloud payment method of the deposit ledger (the hotel's
	// "deposit forward" method, so migrated money can be traced); nil = not set.
	MigrationPaymentMethod *string `json:"migrationPaymentMethod"`
	// MigrationTransactionCode is the OPERA Cloud balance-forward transaction code of every
	// guest-ledger line, a credit as a negative charge (decisions.md 2026-12-01); nil = not set.
	MigrationTransactionCode *string `json:"migrationTransactionCode"`
	// ExtractIDColumn is the column of V5 reports whose ID finds a reservation (phase 37h,
	// Reservation tracking "Match by"): "" (Auto) = CONFIRMATION_NO, the PMSID; RESV_NAME_ID only
	// for an export that breaks that rule.
	ExtractIDColumn string `json:"extractIdColumn,omitempty"`
}

// Identity fields of the profile duplicate search (decisions.md 2026-10-09). The setting
// profileMatchFields picks a subset; profileType and name are always required, so a match
// can never rest on a phone number alone.
const (
	MatchProfileType = "profileType"
	MatchName        = "name" // surname, or company name
	MatchGivenName   = "givenName"
	MatchEmail       = "email"
	MatchPhone       = "phone"
	MatchBirthDate   = "birthDate"
	MatchAddress     = "address" // street, city, postal code, country together
	MatchMembership  = "membership"
	MatchIDNumber    = "idNumber"
	// Character UDFs (name and value) as a set, compared only, never searched (phase 49).
	MatchUDF = "udf"
)

// AllMatchFields is the default of profileMatchFields: every identity field.
var AllMatchFields = []string{
	MatchProfileType, MatchName, MatchGivenName, MatchEmail, MatchPhone,
	MatchBirthDate, MatchAddress, MatchMembership, MatchIDNumber, MatchUDF,
}

// Worker limits: OHIP throttles busy clients (429) and the hotel's system is live during
// cut-over, so the pool stays small (docs/decisions.md).
const (
	DefaultWorkers = 4
	MaxWorkers     = 16
)

// Outage breaker limits (phase 32f).
const (
	DefaultPauseAfterErrors = 5
	MaxPauseAfterErrors     = 100
)

// The placeholder AR address line (phase 53b) and the length OPERA allows for one address line.
const (
	DefaultMissingARAddressText = "Update missing AR address"
	MaxMissingARAddressText     = 80
)

// DefaultSettings returns the defaults from docs/cli-contract.md.
func DefaultSettings() Settings {
	return Settings{
		ChildBuckets:       [][]int{{0, 9}, {10, 12}, {13, 15}},
		PseudoRoomTypes:    []string{},
		SkipSystemComments: true,
		Workers:            DefaultWorkers,
		PauseAfterErrors:   DefaultPauseAfterErrors,
		ARAccounts:         true,
		// Review and Post run these by default and the screens have no switch for them; only
		// settings.json turns them off, and Review warns when it does.
		CheckIn:              true,
		CombineShares:        true,
		CancellationSync:     true,
		ARAccountType:        "DFT",        // the original tool's ARDefaultType
		ARAddressType:        "AR ADDRESS", // OPERA's AR address type on UAT
		AddMissingARAddress:  true,
		MissingARAddressText: DefaultMissingARAddressText,
		ProfileMatchFields:   append([]string(nil), AllMatchFields...),
	}
}

// LoadSettings reads path over the defaults. A missing file means all defaults;
// unknown keys are an error so a typo cannot silently fall back to a default.
func LoadSettings(path string) (Settings, error) {
	s := DefaultSettings()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, fmt.Errorf("read settings: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return s, fmt.Errorf("settings %s: %w", path, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return s, fmt.Errorf("settings %s: unexpected data after the JSON object", path)
	}
	if err := s.Validate(); err != nil {
		return s, fmt.Errorf("settings %s: %w", path, err)
	}
	return s, nil
}

// CheckCLI is the CLI's settings check on top of Validate (phase 47): a combination the app
// makes right by itself (it runs every post with updateChangedRecords on) but a CLI run would
// not. The app's Setting tab does not call it, so it never refuses a save there.
func (s Settings) CheckCLI() error {
	if s.ResendUnchangedRecords && !s.UpdateChangedRecords {
		return errors.New("resendUnchangedRecords is on but updateChangedRecords is off: a record is re-sent through the update path, so switch updateChangedRecords on, or resendUnchangedRecords off")
	}
	return nil
}

// Validate checks what a JSON decode cannot.
func (s Settings) Validate() error {
	var errs []error
	if !v5key.Valid(s.ExtractIDColumn) {
		errs = append(errs, fmt.Errorf("extractIdColumn %q: use RESV_NAME_ID or CONFIRMATION_NO, or leave it out to detect it", s.ExtractIDColumn))
	}
	prevMax := -1
	for i, b := range s.ChildBuckets {
		if len(b) != 2 {
			errs = append(errs, fmt.Errorf("childBuckets[%d] must be [min,max]", i))
			continue
		}
		if b[0] < 0 || b[0] > b[1] {
			errs = append(errs, fmt.Errorf("childBuckets[%d]: need 0 <= min <= max", i))
		}
		if b[0] <= prevMax {
			errs = append(errs, fmt.Errorf("childBuckets[%d] overlaps or is out of order", i))
		}
		prevMax = b[1]
	}
	if s.ChildBucketsLoaded != "" {
		if _, err := time.Parse(time.RFC3339, s.ChildBucketsLoaded); err != nil {
			errs = append(errs, fmt.Errorf("childBucketsLoaded %q is not an RFC 3339 time", s.ChildBucketsLoaded))
		}
	}
	if s.Workers < 1 || s.Workers > MaxWorkers {
		errs = append(errs, fmt.Errorf("workers must be between 1 and %d", MaxWorkers))
	}
	if s.PauseAfterErrors < 0 || s.PauseAfterErrors > MaxPauseAfterErrors {
		errs = append(errs, fmt.Errorf("pauseAfterErrors must be between 0 (off) and %d", MaxPauseAfterErrors))
	}
	// Ages per V5 bucket, not per OPERA Cloud bucket (phase 26b): V5 has 5 buckets, and an
	// assumed age outside OPERA Cloud's buckets is fitted or reported by the transform.
	if s.ChildBucketAges != nil {
		if n := len(s.ChildBucketAges); n < 1 || n > 5 {
			errs = append(errs, fmt.Errorf("childBucketAges needs 1 to 5 ages, one per V5 child bucket; got %d", n))
		}
		for i, age := range s.ChildBucketAges {
			if age < 0 || age > 17 {
				errs = append(errs, fmt.Errorf("childBucketAges[%d] = %d is not a child age (0-17)", i, age))
			}
		}
	}
	if s.ChildAgeNoBucket != nil && (*s.ChildAgeNoBucket < 0 || *s.ChildAgeNoBucket > 17) {
		errs = append(errs, fmt.Errorf("childAgeNoBucket = %d is not a child age (0-17)", *s.ChildAgeNoBucket))
	}
	// Ages are never fitted to buckets OPERA Cloud did not give (docs/child-ages.md).
	if s.AmendChildAges && s.ChildBucketsLoaded == "" {
		errs = append(errs, errors.New("amendChildAges needs the child buckets loaded from OPERA Cloud (childBucketsLoaded)"))
	}
	for i, rt := range s.PseudoRoomTypes {
		if rt == "" {
			errs = append(errs, fmt.Errorf("pseudoRoomTypes[%d] is empty", i))
		}
	}
	// Hard rule 1: a code is never sent as "". Leave the key out to mean "not set".
	if s.DefaultRatePlanCode != nil && *s.DefaultRatePlanCode == "" {
		errs = append(errs, errors.New("defaultRatePlanCode must not be empty; remove the key instead"))
	}
	if s.DueOutRatePlanCode != nil && *s.DueOutRatePlanCode == "" {
		errs = append(errs, errors.New("dueOutRatePlanCode must not be empty; remove the key instead"))
	}
	if s.DefaultCancellationReason != nil && *s.DefaultCancellationReason == "" {
		errs = append(errs, errors.New("defaultCancellationReason must not be empty; remove the key instead"))
	}
	if s.V5IDKeywordType != nil && *s.V5IDKeywordType == "" {
		errs = append(errs, errors.New("v5IdKeywordType must not be empty; remove the key instead"))
	}
	if s.CommissionBankAccount != nil && *s.CommissionBankAccount == "" {
		errs = append(errs, errors.New("commissionBankAccount must not be empty; remove the key instead"))
	}
	if s.DefaultPaymentMethod != nil && *s.DefaultPaymentMethod == "" {
		errs = append(errs, errors.New("defaultPaymentMethod must not be empty; remove the key instead"))
	}
	if s.DefaultLanguage != nil && *s.DefaultLanguage == "" {
		errs = append(errs, errors.New("defaultLanguage must not be empty; remove the key instead"))
	}
	if s.UDFStampPrefix != nil && *s.UDFStampPrefix == "" {
		errs = append(errs, errors.New("udfStampPrefix must not be empty; remove the key instead"))
	}
	if s.ARAccounts && s.ARAccountType == "" {
		errs = append(errs, errors.New("arAccountType must not be empty while arAccounts is on"))
	}
	if s.ARAccounts && s.ARAddressType == "" {
		errs = append(errs, errors.New("arAddressType must not be empty while arAccounts is on"))
	}
	if n := utf8.RuneCountInString(s.MissingARAddressText); n > MaxMissingARAddressText {
		errs = append(errs, fmt.Errorf("missingARAddressText has %d characters: an address line holds at most %d", n, MaxMissingARAddressText))
	}
	errs = append(errs, validateMatchFields(s.ProfileMatchFields)...)
	errs = append(errs, validateCardBrands(s.CardBrands)...)
	if s.OverwriteCardType != nil && !slices.Contains(oxi.CardTypes, *s.OverwriteCardType) {
		errs = append(errs, fmt.Errorf("overwriteCardType %q is not an OPERA Cloud card type (%s); remove the key to send the card's brand", *s.OverwriteCardType, strings.Join(oxi.CardTypes, ", ")))
	}
	if s.HotelTimeZone != nil {
		if _, err := s.Location(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// validateCardBrands: hard rule 1, a cardType is never guessed, so a typo in the hotel's table
// (VISA, va) is an error before any file is read, not a brand silently missing later.
func validateCardBrands(m map[string]string) []error {
	var errs []error
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	seen := map[string]string{}
	for _, k := range keys {
		key := strings.ToUpper(strings.TrimSpace(k))
		if key == "" {
			errs = append(errs, errors.New("cardBrands: a V5 card type is empty"))
			continue
		}
		if !oxi.IsBrand(m[k]) {
			errs = append(errs, fmt.Errorf("cardBrands %q: %q is not a card brand (%s)", k, m[k], strings.Join(oxi.Brands, ", ")))
		}
		if prev, ok := seen[key]; ok {
			errs = append(errs, fmt.Errorf("cardBrands: %q and %q are the same V5 card type", prev, k))
		}
		seen[key] = k
	}
	return errs
}

func validateMatchFields(fields []string) []error {
	var errs []error
	seen := map[string]bool{}
	for _, f := range fields {
		if !slices.Contains(AllMatchFields, f) {
			errs = append(errs, fmt.Errorf("profileMatchFields: unknown field %q (allowed: %s)", f, strings.Join(AllMatchFields, ", ")))
		}
		seen[f] = true
	}
	for _, must := range []string{MatchProfileType, MatchName} {
		if !seen[must] {
			errs = append(errs, fmt.Errorf("profileMatchFields must include %q", must))
		}
	}
	return errs
}

// BucketAges returns the age sent for a child of each bucket: childBucketAges, or each
// bucket's max when it is not set (docs/cli-contract.md).
func (s Settings) BucketAges() []int {
	if s.ChildBucketAges != nil {
		return s.ChildBucketAges
	}
	ages := make([]int, len(s.ChildBuckets))
	for i, b := range s.ChildBuckets {
		if len(b) == 2 {
			ages[i] = b[1]
		}
	}
	return ages
}

// CloudBuckets returns OPERA Cloud's child buckets when they were loaded from OPERA Cloud, else
// nil: the default or typed buckets are never used to check or fit ages (phase 26b).
func (s Settings) CloudBuckets() [][]int {
	if s.ChildBucketsLoaded == "" {
		return nil
	}
	if s.ChildBuckets == nil {
		return [][]int{}
	}
	return s.ChildBuckets
}

// Location is the hotel time zone that V5 timestamps (which carry no offset) are read in:
// hotelTimeZone when set, else the zone of the machine running the tool, as the original
// tool did. The binary embeds the zone database (time/tzdata), so names load on Windows.
func (s Settings) Location() (*time.Location, error) {
	if s.HotelTimeZone == nil {
		return time.Local, nil
	}
	if *s.HotelTimeZone == "" {
		return nil, errors.New("hotelTimeZone must not be empty; remove the key instead")
	}
	loc, err := time.LoadLocation(*s.HotelTimeZone)
	if err != nil {
		return nil, fmt.Errorf("hotelTimeZone %q is not a time zone name such as Asia/Bangkok", *s.HotelTimeZone)
	}
	return loc, nil
}
