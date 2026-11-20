package mapping

import "strings"

// ExcludedCode is a V5 code that has no OPERA Cloud equivalent and that the tool leaves out on
// purpose (phase 29f, decisions.md 2026-11-19).
type ExcludedCode struct {
	File string // mapping file, without .json
	Code string // V5 code as the export writes it
	Why  string // shown to nobody: the reason, for the next reader of this list
}

// Excluded are the V5 codes never listed for mapping (`mapping codes`, the Mapping screen, the
// Excel template), never checked (`mapping check`) and never sent (the field is left out, never
// ""). A mapping row that maps the code to a real cloud code still wins.
//
// One line per code: add or remove a line and rebuild.
var Excluded = []ExcludedCode{
	{File: "GuaranteeCodesMapping", Code: "CHECKED IN", Why: "V5 writes it over the reservation type at check-in; OPERA Cloud sets it itself at check-in (29e)"},
}

// IsExcluded tells whether a V5 code of a mapping file (name with or without .json) is in
// Excluded; the code is compared trimmed and in any case.
func IsExcluded(file, v5 string) bool {
	file = strings.TrimSuffix(file, ".json")
	v5 = strings.TrimSpace(v5)
	for _, e := range Excluded {
		if e.File == file && strings.EqualFold(e.Code, v5) {
			return true
		}
	}
	return false
}

// OnlyExcluded tells whether every V5 code of a mapping row is in Excluded (false for none). Such
// a row is never a problem: not checked by `mapping check`, not counted Not found by the Mapping
// screen, and a cloud code outside the cloud list leaves the field out (the transformer).
func OnlyExcluded(file string, v5s []string) bool {
	for _, v := range v5s {
		if !IsExcluded(file, v) {
			return false
		}
	}
	return len(v5s) > 0
}

// ExcludedOf lists the excluded V5 codes of a mapping file (name with or without .json).
func ExcludedOf(file string) []string {
	file = strings.TrimSuffix(file, ".json")
	out := []string{}
	for _, e := range Excluded {
		if e.File == file {
			out = append(out, e.Code)
		}
	}
	return out
}
