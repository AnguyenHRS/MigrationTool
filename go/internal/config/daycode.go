package config

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

// DayCode is the code of the day that guards the card-number switch (decisions.md 2026-10-31)
// and the records resolved by hand (phase 23c): year + month×3 + day×2 of the system date.
func DayCode(t time.Time) int {
	return t.Year() + int(t.Month())*3 + t.Day()*2
}

// ErrDayCode: the code typed is not today's. Its text never shows the right code.
var ErrDayCode = errors.New("the day code is not right")

// CheckDayCode returns ErrDayCode unless code is the code of today.
func CheckDayCode(code string, today time.Time) error {
	if strings.TrimSpace(code) != strconv.Itoa(DayCode(today)) {
		return ErrDayCode
	}
	return nil
}
