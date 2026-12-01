package ohip

import (
	"errors"
	"testing"
)

// TestLocked: OPERA's "record locked, try again" answers, and nothing else.
func TestLocked(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{nil, false},
		{&HTTPError{Op: "postReservation", Status: 400, Detail: "This Reservation or the guest profile is being changed by another user; OPERAWS-GEN00041"}, true},
		{&HTTPError{Op: "postReservationLinks", Status: 400, Detail: "Record is locked; GEN09996"}, true},
		{&HTTPError{Op: "putReservation", Status: 400, Detail: "This reservation is being changed by user PDXSIN.; OPERAWS-GEN01292"}, true},
		{&HTTPError{Op: "putReservation", Status: 400, Detail: "Invalid UDF; OPERAWS-RSV00001"}, false},
		{errors.New("connection reset"), false},
	} {
		if got := Locked(tc.err); got != tc.want {
			t.Errorf("Locked(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}
