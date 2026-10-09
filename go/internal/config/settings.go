package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
	_ "time/tzdata" // zone names must load on Windows, which has no zoneinfo database
)

// Settings are the non-secret behaviour options from docs/cli-contract.md.
// Pointer fields have no default; nil means "not set".
type Settings struct {
	CheckIn                     bool     `json:"checkIn"`
	CombineShares               bool     `json:"combineShares"`
	CancellationSync            bool     `json:"cancellationSync"`
	UseDefaultMappingValue      bool     `json:"useDefaultMappingValue"`
	ChildBuckets                [][]int  `json:"childBuckets"`
	ChildBucketAges             []int    `json:"childBucketAges"` // nil = each bucket's max
	PseudoRoomTypes             []string `json:"pseudoRoomTypes"`
	DefaultRatePlanCode         *string  `json:"defaultRatePlanCode"`
	UDFStampPrefix              *string  `json:"udfStampPrefix"` // nil = hotel ID
	LastNameAllCapitals         bool     `json:"lastNameAllCapitals"`
	SkipSystemComments          bool     `json:"skipSystemComments"`
	ArrivalDepartureToLocalTime bool     `json:"arrivalDepartureToLocalTime"`
	HotelTimeZone               *string  `json:"hotelTimeZone"` // IANA name; nil = this machine's zone
	Workers                     int      `json:"workers"`       // files processed at once
}

// Worker limits: OHIP throttles busy clients (429) and the hotel's system is live during
// cut-over, so the pool stays small (docs/decisions.md).
const (
	DefaultWorkers = 4
	MaxWorkers     = 16
)

// DefaultSettings returns the defaults from docs/cli-contract.md.
func DefaultSettings() Settings {
	return Settings{
		ChildBuckets:       [][]int{{0, 9}, {10, 12}, {13, 15}},
		PseudoRoomTypes:    []string{},
		SkipSystemComments: true,
		Workers:            DefaultWorkers,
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

// Validate checks what a JSON decode cannot.
func (s Settings) Validate() error {
	var errs []error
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
	if s.Workers < 1 || s.Workers > MaxWorkers {
		errs = append(errs, fmt.Errorf("workers must be between 1 and %d", MaxWorkers))
	}
	if s.ChildBucketAges != nil {
		if len(s.ChildBucketAges) != len(s.ChildBuckets) {
			errs = append(errs, fmt.Errorf("childBucketAges needs one age per child bucket (%d), got %d", len(s.ChildBuckets), len(s.ChildBucketAges)))
		} else {
			for i, age := range s.ChildBucketAges {
				if b := s.ChildBuckets[i]; len(b) == 2 && (age < b[0] || age > b[1]) {
					errs = append(errs, fmt.Errorf("childBucketAges[%d] = %d is outside bucket [%d,%d]", i, age, b[0], b[1]))
				}
			}
		}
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
	if s.UDFStampPrefix != nil && *s.UDFStampPrefix == "" {
		errs = append(errs, errors.New("udfStampPrefix must not be empty; remove the key instead"))
	}
	if s.HotelTimeZone != nil {
		if _, err := s.Location(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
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
