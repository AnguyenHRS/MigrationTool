package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
)

// Settings are the non-secret behaviour options from docs/cli-contract.md.
// Pointer fields have no default; nil means "not set".
type Settings struct {
	CheckIn                     bool     `json:"checkIn"`
	CombineShares               bool     `json:"combineShares"`
	CancellationSync            bool     `json:"cancellationSync"`
	UseDefaultMappingValue      bool     `json:"useDefaultMappingValue"`
	ChildBuckets                [][]int  `json:"childBuckets"`
	PseudoRoomTypes             []string `json:"pseudoRoomTypes"`
	DefaultRatePlanCode         *string  `json:"defaultRatePlanCode"`
	UDFStampPrefix              *string  `json:"udfStampPrefix"` // nil = hotel ID
	LastNameAllCapitals         bool     `json:"lastNameAllCapitals"`
	SkipSystemComments          bool     `json:"skipSystemComments"`
	ArrivalDepartureToLocalTime bool     `json:"arrivalDepartureToLocalTime"`
}

// DefaultSettings returns the defaults from docs/cli-contract.md.
func DefaultSettings() Settings {
	return Settings{
		ChildBuckets:       [][]int{{0, 9}, {10, 12}, {13, 15}},
		PseudoRoomTypes:    []string{},
		SkipSystemComments: true,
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
	return errors.Join(errs...)
}
