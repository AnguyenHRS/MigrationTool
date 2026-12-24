// Package utility holds the CSV utilities of the desktop app's Utilities tab
// (docs/utilities-design.md): each reads one V5 report export and posts it to OPERA Cloud.
// Checking and planning are pure; posting goes through a small Cloud interface and the job store.
package utility

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"sort"
)

// Kinds of utility, as named on the command line.
const (
	KindRoomStatus = "room-status"
)

// Kinds lists the utilities built so far.
var Kinds = []string{KindRoomStatus}

// Row outcomes of a check.
const (
	Ready  = "Ready"  // will be sent
	Error  = "Error"  // never sent (hard rule 1)
	Done   = "Done"   // OPERA Cloud already holds it, or an earlier run set it
	Ignore = "Ignore" // nothing to do (warning says why)
	// Differs: a single-value field in OPERA Cloud holds another value (Update missing data,
	// phase 24a); never overwritten, fixed by hand.
	Differs = "Differs"
)

// Result is the outcome of one CSV line. Fields are in sorted key order.
type Result struct {
	Account string `json:"account,omitempty"` // the cloud AR account (Update missing data, phase 44)
	Block   string `json:"block,omitempty"`   // the cloud block (Update missing data, phase 24c)
	Cloud   string `json:"cloud,omitempty"`   // the value OPERA Cloud holds (Differs); the main leg's cloud reservation (Combine share)
	Code    string `json:"code,omitempty"`    // the V5 value that caused the problem
	Key     string `json:"key"`               // V5 key of the row (the room for room status)
	Line    int    `json:"line"`              // line in the CSV file
	Problem string `json:"problem,omitempty"` // why it is not Ready
	Profile string `json:"profile,omitempty"` // the cloud profile (V5 ID stamp removal)
	// Reservation is the cloud reservation (deposit ledger).
	Reservation string `json:"reservation,omitempty"`
	Room        string `json:"room,omitempty"` // the cloud room
	Severity    string `json:"severity,omitempty"`
	// Shown: an Ignore line the screen shows without asking (room status, phase 62h).
	Shown  bool   `json:"shown,omitempty"`
	Status string `json:"status"`
	Target string `json:"target,omitempty"` // the cloud value it gets (the housekeeping status)
}

// Summary counts the outcomes of a dry run or a post. Fields are in sorted key order.
type Summary struct {
	Changed int `json:"changed"`           // sent, OHIP answered 2xx (post, no read-back) or planned (dry run)
	Differs int `json:"differs,omitempty"` // OPERA Cloud holds another value, never sent (phase 24a)
	Done    int `json:"done"`              // already right, nothing sent
	Failed  int `json:"failed"`
	Ignored int `json:"ignored"`
	Invalid int `json:"invalid"` // rows with an error, never sent
	Waiting int `json:"waiting"` // rows whose record is not in OPERA Cloud yet (deposit ledger)
}

// count adds the check outcomes that need no call.
func (s *Summary) count(rs []Result) {
	for _, r := range rs {
		switch r.Status {
		case Done:
			s.Done++
		case Ignore:
			s.Ignored++
		case Error:
			s.Invalid++
		case Differs:
			s.Differs++
		}
	}
}

// PlanSummary is the summary of a dry run: the Ready rows are counted as changed.
func PlanSummary(rs []Result) Summary {
	var s Summary
	s.count(rs)
	for _, r := range rs {
		switch r.Status {
		case Ready:
			s.Changed++
		case Waiting:
			s.Waiting++
		}
	}
	return s
}

// HasErrors tells whether a check found a row that cannot be sent.
func HasErrors(rs []Result) bool {
	for _, r := range rs {
		if r.Status == Error {
			return true
		}
	}
	return false
}

// FileHash is the SHA-256 of the CSV file, kept with each job (as for XML exports).
func FileHash(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// sortedKeys returns the keys of a map in order, for stable plans.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func errorf(r *Result, code, format string, a ...any) {
	r.Status, r.Severity, r.Code, r.Problem = Error, "error", code, fmt.Sprintf(format, a...)
}
