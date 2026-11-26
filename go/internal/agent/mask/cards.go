package mask

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// Full XML access (phase 37g, decisions.md 2026-11-24): the user may let the assistant read and
// change personal fields. Card data stays out of its reach whatever the setting (hard rule 2):
// card numbers keep their last 4 digits, and every card block is shown as a placeholder that a
// whole-element rewrite puts back where the card goes; the app then restores the original bytes.

// cardBlocks are the elements that hold a card (number, expiry, holder).
var cardBlocks = map[string]bool{"CreditCard": true, "CreditCards": true, "ResCreditCard": true, "ResCreditCards": true}

// IsCard reports whether a field (element chain from the root, attribute or "") is card data:
// inside a card block, or a name that says card number or expiry.
func IsCard(chain []string, attr string) bool {
	for _, n := range chain {
		if cardBlocks[n] {
			return true
		}
	}
	last := attr
	if last == "" && len(chain) > 0 {
		last = chain[len(chain)-1]
	}
	l := strings.ToLower(last)
	return strings.Contains(l, "creditcard") || strings.Contains(l, "cardnumber") || strings.Contains(l, "cardexpire") || l == "nameoncard"
}

// Cards masks only card numbers in free text (last 4 digits kept); e-mails and names stay.
func Cards(s string) string {
	return panRe.ReplaceAllStringFunc(s, func(m string) string {
		digits := strings.NewReplacer(" ", "", "-", "").Replace(m)
		if !luhn(digits) {
			return m
		}
		return "****" + digits[len(digits)-4:]
	})
}

// CardPlaceholder is the comment that stands for the n-th card block (1-based, file order).
func CardPlaceholder(n int) string { return fmt.Sprintf("<!--oxi2ohip-card-%d-->", n) }

var placeholderRe = regexp.MustCompile(`<!--oxi2ohip-card-(\d+)-->`)

// Placeholders returns the card numbers named by placeholders in s, in order.
func Placeholders(s []byte) []int {
	var out []int
	for _, m := range placeholderRe.FindAllSubmatch(s, -1) {
		n, _ := strconv.Atoi(string(m[1]))
		out = append(out, n)
	}
	return out
}

// ReplacePlaceholders puts back the card blocks: placeholder n becomes blocks[n-1].
func ReplacePlaceholders(s []byte, blocks [][]byte) []byte {
	return placeholderRe.ReplaceAllFunc(s, func(m []byte) []byte {
		n, _ := strconv.Atoi(string(placeholderRe.FindSubmatch(m)[1]))
		if n < 1 || n > len(blocks) {
			return m
		}
		return blocks[n-1]
	})
}

// Span is a byte range [Start, End) of a document.
type Span struct{ Start, End int }

// CardBlocks returns the outermost card blocks of a UTF-8 document, in file order.
func CardBlocks(doc []byte) ([]Span, error) {
	d := xml.NewDecoder(bytes.NewReader(doc))
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	var out []Span
	depth, start, inside := 0, 0, 0 // inside: depth of the open card block, 0 = none
	for {
		before := int(d.InputOffset())
		tok, err := d.Token()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if inside == 0 && cardBlocks[t.Name.Local] {
				inside, start = depth, before
			}
		case xml.EndElement:
			if inside == depth {
				out = append(out, Span{start, int(d.InputOffset())})
				inside = 0
			}
			depth--
		}
	}
}

// XMLCardsOnly is the full-access view of a document: each card block becomes its placeholder,
// any card number left elsewhere keeps its last 4 digits, everything else is as in the file.
func XMLCardsOnly(doc string) string {
	spans, err := CardBlocks([]byte(doc))
	if err != nil {
		return XML(doc) // not well-formed: the masked view, never less
	}
	var b strings.Builder
	at := 0
	for i, s := range spans {
		b.WriteString(doc[at:s.Start])
		b.WriteString(CardPlaceholder(i + 1))
		at = s.End
	}
	b.WriteString(doc[at:])
	return Cards(b.String())
}
