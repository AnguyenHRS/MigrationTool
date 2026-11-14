package config

import (
	"errors"
	"testing"
	"time"
)

func TestDayCode(t *testing.T) {
	for d, want := range map[string]int{"2026-10-31": 2118, "2026-01-01": 2031, "2027-12-25": 2113} {
		tm, _ := time.Parse(time.DateOnly, d)
		if got := DayCode(tm); got != want {
			t.Errorf("%s: %d, want %d", d, got, want)
		}
	}
	day := time.Date(2026, 11, 14, 9, 0, 0, 0, time.Local) // 2026+33+28
	if err := CheckDayCode(" 2087 ", day); err != nil {
		t.Errorf("right code: %v", err)
	}
	if err := CheckDayCode("2088", day); !errors.Is(err, ErrDayCode) || err.Error() != "the day code is not right" {
		t.Errorf("wrong code: %v", err)
	}
}
