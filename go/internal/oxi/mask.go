package oxi

import (
	"reflect"
	"regexp"
	"strings"
)

// Masking runs inside Parse*, so no unmasked card number leaves this package (hard rule 2).
//
//   - Fields tagged mask:"card" are always masked: X for every character but the last 4
//     digits, whatever the value looks like. Already-masked input stays the same.
//   - Fields tagged mask:"id" are identifiers (membership, document, phone, reference
//     numbers) and are left alone: a 14-digit membership number may pass the Luhn check by
//     chance, and masking it would corrupt real data.
//   - Every other string is scanned for card numbers a user typed into free text, e.g. a
//     comment "CC 4111 1111 1111 1111": a Luhn-valid run of 13-19 digits is masked.

// digitRun finds digit groups joined by single spaces or dashes. Groups of 3+ digits only,
// so dates such as 2024-01-05 are not glued into one long number, while card layouts
// (4-4-4-4, Amex 4-6-5) still are.
var digitRun = regexp.MustCompile(`\d{3,}(?:[ -]\d{3,})*`)

// maskStruct masks every string reachable from v (a pointer to a struct).
func maskStruct(v any) {
	maskValue(reflect.ValueOf(v), "")
}

func maskValue(v reflect.Value, tag string) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			maskValue(v.Elem(), tag)
		}
	case reflect.Struct:
		t := v.Type()
		for i := range t.NumField() {
			if t.Field(i).IsExported() {
				maskValue(v.Field(i), t.Field(i).Tag.Get("mask"))
			}
		}
	case reflect.Slice:
		for i := range v.Len() {
			maskValue(v.Index(i), tag)
		}
	case reflect.String:
		switch tag {
		case "card":
			v.SetString(maskCard(v.String()))
		case "id":
		default:
			v.SetString(maskFreeText(v.String()))
		}
	}
}

// maskCard keeps the last 4 digits and replaces everything else (spaces and dashes are
// dropped) with X: "4111 1111 1111 1111" -> "XXXXXXXXXXXX1111".
func maskCard(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	compact := strings.NewReplacer(" ", "", "-", "").Replace(s)
	keep := last4(compact)
	return strings.Repeat("X", len(compact)-len(keep)) + keep
}

// last4 returns the last four characters when they are all digits, else "".
func last4(s string) string {
	if len(s) < 4 {
		return ""
	}
	tail := s[len(s)-4:]
	for _, r := range tail {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return tail
}

// maskFreeText masks card numbers inside digit runs, keeping each card's last 4 digits.
func maskFreeText(s string) string {
	if !digitRun.MatchString(s) {
		return s
	}
	return digitRun.ReplaceAllStringFunc(s, maskRun)
}

// maskRun tests whole groups only: a candidate is one or more consecutive groups of the run
// ("4111 1111 1111 1111 123" -> the first four groups). Testing every 13-19 digit window
// inside a long number instead would flag most ordinary 16-digit numbers, since each window
// has a 1 in 10 chance to pass the Luhn check.
func maskRun(run string) string {
	b := []byte(run)
	var groups [][]int // byte positions of the digits of each group
	var cur []int
	for i, c := range b {
		if c >= '0' && c <= '9' {
			cur = append(cur, i)
			continue
		}
		groups, cur = append(groups, cur), nil
	}
	groups = append(groups, cur)

	for first := 0; first < len(groups); {
		last, pos := matchCard(b, groups[first:])
		if pos == nil {
			first++
			continue
		}
		for _, p := range pos[:len(pos)-4] {
			b[p] = 'X'
		}
		first += last + 1
	}
	return string(b)
}

// matchCard finds the longest prefix of groups holding a Luhn-valid 13-19 digit number and
// returns the index of its last group and its digit positions, or nil.
func matchCard(b []byte, groups [][]int) (int, []int) {
	var pos []int
	var best []int
	bestLast := -1
	for i, g := range groups {
		pos = append(pos, g...)
		if len(pos) > 19 {
			break
		}
		if len(pos) >= 13 && luhn(b, pos) {
			best, bestLast = append([]int(nil), pos...), i
		}
	}
	return bestLast, best
}

// luhn reports whether the digits of b at the given positions pass the Luhn check.
func luhn(b []byte, pos []int) bool {
	sum := 0
	for i := len(pos) - 1; i >= 0; i-- {
		d := int(b[pos[i]] - '0')
		if (len(pos)-1-i)%2 == 1 {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
	}
	return sum%10 == 0
}

// IsLuhnPAN reports whether s, without spaces and dashes, is 13-19 digits passing the Luhn
// check: what a real card number looks like. Used by the token loader and the tests.
func IsLuhnPAN(s string) bool {
	compact := strings.NewReplacer(" ", "", "-", "").Replace(s)
	if len(compact) < 13 || len(compact) > 19 {
		return false
	}
	pos := make([]int, len(compact))
	for i := range compact {
		if compact[i] < '0' || compact[i] > '9' {
			return false
		}
		pos[i] = i
	}
	return luhn([]byte(compact), pos)
}
