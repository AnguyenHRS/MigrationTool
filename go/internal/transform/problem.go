// Package transform turns parsed OXI structs into OHIP request bodies. Transformers are pure
// (hard rule 5): no HTTP, no files, no clock. Everything they need comes in through Options.
package transform

// Severity of a Problem. Errors block posting; warnings are reported and the value is left
// out of the body. Pending (phase 23a): the record or one of its steps is not in OPERA Cloud
// yet and waits for something (a block, a share partner, a profile, a check-in date,
// availability); a later run takes it. Only an error blocks: pending counts, sorts and exits
// as a warning did.
const (
	SeverityError   = "error"
	SeverityWarning = "warning"
	SeverityPending = "pending"
)

// Problem is one finding of a transformer. It never carries a card number (cards are masked
// at parse) and names the V5 code only, so it is safe to print. Fields are in sorted order
// so the JSON keys come out sorted.
type Problem struct {
	Code     string `json:"code,omitempty"` // V5 value that caused it, when there is one
	Field    string `json:"field"`          // OXI element, e.g. "Memberships/Membership[1]/levelCode"
	Problem  string `json:"problem"`
	Severity string `json:"severity"`
}

// HasErrors reports whether any problem blocks posting.
func HasErrors(ps []Problem) bool {
	for _, p := range ps {
		if p.Severity == SeverityError {
			return true
		}
	}
	return false
}

// problems collects findings while a body is built.
type problems []Problem

func (ps *problems) add(severity, field, code, msg string) {
	*ps = append(*ps, Problem{Code: code, Field: field, Problem: msg, Severity: severity})
}
