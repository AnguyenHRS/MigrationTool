package ohip

import "strings"

// lockedCodes are OPERA's answers for a record another call is changing: nothing was changed and
// the same request works a moment later.
//   - GEN00041 "This Reservation or the guest profile is being changed by another user" (UAT,
//     two reservations of one guest posted at once; decisions.md 2026-10-10);
//   - GEN09996 "Record is locked" (UAT 2026-11-06, four reservations linked to one block at once);
//   - GEN01292 "This reservation is being changed by user <hotel>." (PDXSIN-PRD 2026-12-01,
//     putReservation of linked reservations with 10 workers; the line went through a run later).
var lockedCodes = []string{"OPERAWS-GEN00041", "GEN09996", "Record is locked", "OPERAWS-GEN01292"}

// Locked reports an answer that only means "locked, try again".
func Locked(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	for _, c := range lockedCodes {
		if strings.Contains(msg, c) {
			return true
		}
	}
	return false
}
