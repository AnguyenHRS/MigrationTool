package mapping

import (
	"errors"
	"fmt"
	"strings"
)

// Resolution errors. Callers check them with errors.Is.
var (
	// ErrEmptyCode: the V5 value is empty. The caller leaves the OHIP field out; it never
	// sends "" (hard rule 1, known bug 1).
	ErrEmptyCode = errors.New("empty V5 code")
	// ErrUnmapped: no rule gave a cloud code. A validation error, reported before posting.
	ErrUnmapped = errors.New("no mapping and not in the cloud catalogue")
	// ErrAmbiguous: the V5 code is listed under several cloud codes in the file.
	ErrAmbiguous = errors.New("V5 code listed under several cloud codes")
	// ErrNotOnSale: the rate exists in OPERA Cloud but is not on sale on the business date, so
	// only a reservation can use it (phase 61a). It is an ErrUnmapped too (errors.Is): no code
	// is sent. Its text has no "no mapping", because a mapping does not solve it.
	ErrNotOnSale error = notOnSale{}
)

type notOnSale struct{}

func (notOnSale) Error() string { return "the rate exists in OPERA Cloud but is not on sale" }

func (notOnSale) Is(target error) bool { return target == ErrUnmapped }

// Rule names how a code was resolved, for reports.
type Rule string

const (
	RuleAsIs     Rule = "asIs"     // migrateAsIs: V5 code sent unchanged
	RuleExplicit Rule = "explicit" // listed in collection
	RuleSameCode Rule = "sameCode" // same code exists in the cloud
	RuleDefault  Rule = "default"  // defaultValue, only when allowed
)

// Result is a resolved cloud code; Code is never empty when the error is nil.
type Result struct {
	Code string
	Rule Rule
}

// Resolve maps one V5 code (hard rule 4): explicit mapping → same code if inCloud says the
// cloud has it → defaultValue when useDefault → ErrUnmapped. With migrateAsIs the V5 code
// is returned unchanged (docs/decisions.md); validation still checks it against the cloud.
// inCloud may be nil when no catalogue is available: the same-code rule then never applies.
func (f *File) Resolve(v5 string, inCloud func(code string) bool, useDefault bool) (Result, error) {
	v5 = strings.TrimSpace(v5)
	if v5 == "" {
		return Result{}, fmt.Errorf("%s: %w", f.Name, ErrEmptyCode)
	}
	if f.MigrateAsIs {
		return Result{Code: v5, Rule: RuleAsIs}, nil
	}
	switch clouds := f.byV5[v5]; len(clouds) {
	case 0:
	case 1:
		return Result{Code: clouds[0], Rule: RuleExplicit}, nil
	default:
		// Never pick one: that is how preferences landed in the wrong group (known bug 5).
		return Result{}, fmt.Errorf("%s: V5 code %q (cloud codes %s): %w", f.Name, v5, strings.Join(clouds, ", "), ErrAmbiguous)
	}
	if inCloud != nil && inCloud(v5) {
		return Result{Code: v5, Rule: RuleSameCode}, nil
	}
	if useDefault && strings.TrimSpace(f.DefaultValue) != "" {
		return Result{Code: strings.TrimSpace(f.DefaultValue), Rule: RuleDefault}, nil
	}
	return Result{}, fmt.Errorf("%s: V5 code %q: %w", f.Name, v5, ErrUnmapped)
}
