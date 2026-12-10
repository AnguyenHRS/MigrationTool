// Package mapping loads the V5 → OPERA Cloud code-mapping files and resolves codes
// (hard rule 4). File format, kept from the original tool:
//
//	{ "defaultValue": "...", "migrateAsIs": false, "collection": { "<cloudCode>": ["<v5Code>", ...] } }
//
// Loading never stops at the first problem: `mapping check` must list them all. A file with
// conflicts still loads, and Resolve refuses the codes it cannot resolve safely.
package mapping

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Problem is one finding of `mapping check` (docs/cli-contract.md). Fields are in sorted
// order so the CLI's JSON output has sorted keys.
type Problem struct {
	Code    string `json:"code"`
	File    string `json:"file"`
	Problem string `json:"problem"`
	// Severity is SeverityError or SeverityWarning. Only an error makes `mapping check` exit 1.
	Severity string `json:"severity"`
}

// Problem severities. A warning is shown but stops nothing. No check gives one today: an empty
// mapping file was the only warning and is no problem at all since 2026-11-10 (decisions.md).
const (
	SeverityError   = "error"
	SeverityWarning = "warning"
)

// HasErrors tells whether any problem is an error (not only warnings).
func HasErrors(ps []Problem) bool {
	for _, p := range ps {
		if p.Severity != SeverityWarning {
			return true
		}
	}
	return false
}

// File is one loaded mapping file.
type File struct {
	Name         string // file name, e.g. "LanguageMappings.json"
	DefaultValue string
	MigrateAsIs  bool
	Collection   map[string][]string // cloud code -> V5 codes

	byV5 map[string][]string // V5 code -> cloud codes (sorted, unique)
}

// Set is every mapping file of a folder, by name without ".json".
type Set struct {
	Files    map[string]*File
	Problems []Problem // files that could not be loaded
}

// PreferencePairFile maps a V5 preference (type and code) to a cloud group and code other than
// its type gives (decisions.md 2026-10-23): keys "GROUP|CODE", values "TYPE|CODE".
const PreferencePairFile = "HotelPreferencesPairMapping"

// PreferenceToGroupFile maps a V5 preference code to the cloud group of its OPERA Cloud code,
// for a code that changes group from the one its V5 type gives.
const PreferenceToGroupFile = "HotelPreferencesToGroupMapping"

// CancellationReasonFile maps the V5 cancellation code (mfCancellationCode) of a reservation
// cancelled in V5 to an OPERA Cloud cancellation reason (decisions.md 2026-10-24). Not one of
// the original 44 files, so a folder may lack it: it then resolves like an empty file.
const CancellationReasonFile = "CancellationReasonCodesMapping"

// OutOfOrderReasonFile maps the V5 reason code of an out-of-order or out-of-service room
// (OO_OS.csv REASON_CODE) to an OPERA Cloud reason (user decision 2026-10-26, utility of phase
// 16b). Not one of the original 44 files, so a folder may lack it: it then resolves like an
// empty file.
const OutOfOrderReasonFile = "OutOfOrderReasonsMapping"

// KeywordTypeFile maps a V5 profile keyword type (Keywords/Keyword/@type) to an OPERA Cloud
// keyword type (user decision 2026-10-27, phase 17e). Not one of the original 44 files, so a
// folder may lack it: it then resolves like an empty file.
const KeywordTypeFile = "KeywordTypesMapping"

// RelationshipFile maps a V5 profile relation code (Relationships/.../Relation/@relation) to an
// OPERA Cloud relation code (phase 17s). Not one of the original 44 files, so a folder may lack
// it: it then resolves like an empty file (same code).
const RelationshipFile = "ProfileRelationshipsMapping"

// BlockNoteTypeFile maps a V5 block note type to an OPERA Cloud block note type (Update missing
// data, phase 24c). Not one of the original 44 files, so a folder may lack it: it then resolves
// like an empty file (same code, checked against the cloud's block note types).
const BlockNoteTypeFile = "BlockNoteTypesMapping"

// DiscountReasonFile maps a V5 discount reason (Rate/Discount/mfdiscountReason, else
// RoomStay/mfdiscountReason) to an OPERA Cloud discount reason (phase 43b), used only while the
// setting sendDiscounts is on. Not one of the original 44 files, so a folder may lack it: it then
// resolves like an empty file (same code, checked against the cloud's discount reasons).
const DiscountReasonFile = "DiscountReasonCodesMapping"

// BlockCancellationReasonFile maps the V5 cancellation code of a block cancelled, lost or
// refused in V5 (cancelCode) to an OPERA Cloud block cancellation reason (phase 59g). Not one of
// the original 44 files, so a folder may lack it: it then resolves like an empty file (same code,
// checked against the cloud's block cancellation reasons).
const BlockCancellationReasonFile = "BlockCancellationReasonCodesMapping"

// PreferenceGlobalFile overrides OPERA Cloud's Global flag of a preference (user decision
// 2026-11-23): keys Y or N, values "GROUP|CODE" (cloud group and code). A preference it does
// not list takes the flag of its template preference from the catalogue. Not one of the
// original 44 files, so a folder may lack it.
const PreferenceGlobalFile = "HotelPreferencesGlobalMapping"

// Exceptions are the files that list only the codes that differ (explicit entries only): a code
// they do not list is normal, never a mapping gap.
var Exceptions = map[string]bool{PreferencePairFile: true, PreferenceToGroupFile: true, PreferenceGlobalFile: true}

// Optional are the mapping files a folder may lack (name without .json): a missing one has no
// entries. The 44 original files are all required.
var Optional = map[string]bool{PreferencePairFile: true, CancellationReasonFile: true, OutOfOrderReasonFile: true, KeywordTypeFile: true, RelationshipFile: true, BlockNoteTypeFile: true, PreferenceGlobalFile: true, DiscountReasonFile: true, BlockCancellationReasonFile: true}

// File returns the mapping file with this name ("LanguageMappings"), or nil.
func (s *Set) File(name string) *File { return s.Files[strings.TrimSuffix(name, ".json")] }

// Load reads every *.json file of dir. An error is returned only when dir cannot be read;
// problems with single files are in Set.Problems.
func Load(dir string) (*Set, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(dir); err != nil {
		return nil, fmt.Errorf("mapping folder: %w", err)
	}
	set := &Set{Files: map[string]*File{}}
	for _, path := range paths {
		name := filepath.Base(path)
		data, err := os.ReadFile(path)
		if err != nil {
			set.Problems = append(set.Problems, Problem{File: name, Problem: err.Error(), Severity: SeverityError})
			continue
		}
		f, err := parseFile(name, data)
		if err != nil {
			set.Problems = append(set.Problems, Problem{File: name, Problem: err.Error(), Severity: SeverityError})
			continue
		}
		set.Files[strings.TrimSuffix(name, ".json")] = f
	}
	return set, nil
}

type rawFile struct {
	DefaultValue string          `json:"defaultValue"`
	MigrateAsIs  bool            `json:"migrateAsIs"` // missing = false (docs/decisions.md)
	Collection   json.RawMessage `json:"collection"`
}

func parseFile(name string, data []byte) (*File, error) {
	// PackageGroupsMapping.json ships with a BOM; the original tool failed on such files.
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var raw rawFile
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("invalid mapping file: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("invalid mapping file: data after the JSON object")
	}
	if len(raw.Collection) == 0 || string(raw.Collection) == "null" {
		return nil, errors.New("invalid mapping file: collection missing")
	}
	// Go's map decoding keeps the last of two equal keys silently; a hand-edited file with
	// a cloud code twice would lose mappings, so look for that first.
	if dup, err := duplicateKey(raw.Collection); err != nil {
		return nil, fmt.Errorf("invalid mapping file: collection: %w", err)
	} else if dup != "" {
		return nil, fmt.Errorf("invalid mapping file: cloud code %q appears twice in collection", dup)
	}
	var coll map[string][]string
	if err := json.Unmarshal(raw.Collection, &coll); err != nil {
		return nil, fmt.Errorf("invalid mapping file: collection must map cloud codes to lists of V5 codes: %w", err)
	}

	f := &File{Name: name, DefaultValue: raw.DefaultValue, MigrateAsIs: raw.MigrateAsIs, Collection: coll, byV5: map[string][]string{}}
	for cloud, v5s := range coll {
		for _, v5 := range v5s {
			v5 = strings.TrimSpace(v5)
			if v5 == "" || cloud == "" || contains(f.byV5[v5], cloud) {
				continue // reported by CheckOffline
			}
			f.byV5[v5] = append(f.byV5[v5], cloud)
		}
	}
	for _, clouds := range f.byV5 {
		sort.Strings(clouds)
	}
	return f, nil
}

// duplicateKey returns the first object key that appears twice at the top of obj.
func duplicateKey(obj json.RawMessage) (string, error) {
	dec := json.NewDecoder(bytes.NewReader(obj))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return "", errors.New("must be a JSON object")
	}
	seen := map[string]bool{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return "", err
		}
		key, _ := tok.(string)
		if seen[key] {
			return key, nil
		}
		seen[key] = true
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return "", err
		}
	}
	return "", nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
