package audit

import (
	"bytes"
	"regexp"
)

// cardLike is a run of 13 to 19 digits, spaces or dashes allowed between them (as the job
// store's Scrub).
var cardLike = regexp.MustCompile(`\d(?:[ -]?\d){12,18}`)

// Scrub makes a body safe to keep: every secret of the run (provider tokens, card numbers the
// run looked up) becomes [token], and a card-like number that passes the Luhn check keeps its
// last 4 digits. Bodies are built with card placeholders, so this is a second line of defence
// (hard rule 2). Long IDs, phone and membership numbers that fail the Luhn check are kept as
// they are, so the audit copy still says what was sent.
func Scrub(body []byte, secrets []string) []byte {
	for _, s := range secrets {
		if len(s) >= 4 {
			body = bytes.ReplaceAll(body, []byte(s), []byte("[token]"))
		}
	}
	return cardLike.ReplaceAllFunc(body, func(m []byte) []byte {
		var digits []byte
		for _, c := range m {
			if c >= '0' && c <= '9' {
				digits = append(digits, c)
			}
		}
		if !luhn(digits) {
			return m
		}
		out := bytes.Repeat([]byte("X"), len(digits)-4)
		return append(out, digits[len(digits)-4:]...)
	})
}

func luhn(digits []byte) bool {
	sum := 0
	double := false
	for i := len(digits) - 1; i >= 0; i-- {
		d := int(digits[i] - '0')
		if double {
			if d *= 2; d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}
	return sum%10 == 0
}
