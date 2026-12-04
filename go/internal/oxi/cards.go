package oxi

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"

	"oxi2ohip/internal/progress"
)

// CardVault holds the card values of an export, read only when the setting postCardNumbers
// is on (decisions.md 2026-10-31, hard rule 2): full numbers, and the masked or partial values
// that are sent as is (decisions.md 2026-11-21). Parse* still masks every card, so the numbers
// exist only here, in memory: the vault prints, formats and marshals as [redacted], and a
// value leaves it only through Number, for the HTTP request.
type CardVault struct {
	cards map[cardKey]vaultCard
}

type cardKey struct{ reservationID, last4 string }

type vaultCard struct {
	number   string
	cardType string // V5 creditCardCode (MC, VA, AX, ...)
	// asIs: not a full number (masked like XXXXXXXXXXXX1234, or the last 4 digits only); sent
	// unchanged on every host, UAT included, since it is no guest card (decisions.md 2026-11-21).
	asIs bool
}

const vaultRedacted = "[redacted]"

func (*CardVault) String() string               { return vaultRedacted }
func (*CardVault) GoString() string             { return vaultRedacted }
func (*CardVault) MarshalJSON() ([]byte, error) { return []byte(`"` + vaultRedacted + `"`), nil }
func (*CardVault) MarshalText() ([]byte, error) { return []byte(vaultRedacted), nil }
func (*CardVault) Format(f fmt.State, _ rune)   { io.WriteString(f, vaultRedacted) }

// ReadCardNumbers reads the card values of the files: Luhn-valid numbers of 13 to 19 digits,
// and any other value ending in 4 digits (masked or partial, kept as is; decisions.md
// 2026-11-21). A full number wins over another value with the same last 4. Each is filed under
// every reservation ID of its file, so a sharer built from a host message (phase 18f) finds
// the host's card too.
//
// A file that cannot be read is skipped and returned in skipped, so one bad file does not stop
// the run: this reader is looser than the full parse (non-strict, same DecodeExport), so that
// file fails the parse too and is reported there as a file error (Failed), and nothing of it is
// posted. The decoder's message is dropped: it could quote the number.
//
// A file that exists but cannot be opened (another program holds it) is tried again and, when
// still held, returned in locked: it may open a moment later for the full parse, so its booking
// would be posted without its card.
//
// The steps are reported as progress.Cards. A cancelled ctx gives an error and no vault, so a
// caller never goes on with part of the cards.
func ReadCardNumbers(ctx context.Context, paths []string) (v *CardVault, skipped, locked []string, err error) {
	return ReadCardNumbersCached(ctx, paths, nil)
}

// ReadCardNumbersCached is ReadCardNumbers with a cache of each file's cards (phase 56b): a file
// whose path, size and time are those of the cached copy is not opened again; any other file is
// read and its cards replace the cached ones. The cards are merged in the order of paths, as a
// fresh reading does, so the vault is the same. Held and unreadable files are never cached: they
// are read (and reported) again. A nil cache reads every file. A cancelled ctx gives an error
// and no vault; the cache then keeps only whole files.
func ReadCardNumbersCached(ctx context.Context, paths []string, cache *CardCache) (v *CardVault, skipped, locked []string, err error) {
	v = &CardVault{cards: map[cardKey]vaultCard{}}
	for i, p := range paths {
		fc, err := cache.read(ctx, p)
		if ctx.Err() != nil {
			return nil, nil, nil, ctx.Err()
		}
		switch {
		case err == nil:
			v.merge(fc)
		case held(err):
			locked = append(locked, p)
		default:
			skipped = append(skipped, p)
		}
		progress.Report(ctx, progress.Cards, i+1, len(paths))
	}
	return v, skipped, locked, nil
}

// cardRetries are the waits before a held file is opened again.
var cardRetries = []time.Duration{200 * time.Millisecond, 500 * time.Millisecond, time.Second}

// openCardFile opens an export file (replaced in tests).
var openCardFile = func(path string) (io.ReadCloser, error) { return os.Open(path) }

// held: the file system refused a file that is there, so a later try may work. A file that is
// gone, or too large, stays as it is.
func held(err error) bool {
	var pe *fs.PathError
	return errors.As(err, &pe) && !errors.Is(err, fs.ErrNotExist)
}

func readCardFile(ctx context.Context, path string) ([]byte, error) {
	for try := 0; ; try++ {
		data, err := readOnce(path)
		if !held(err) || try == len(cardRetries) {
			return data, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(cardRetries[try]):
		}
	}
}

func readOnce(path string) ([]byte, error) {
	f, err := openCardFile(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readAll(f)
}

// fileCards are the card values of one file and the reservation IDs they are filed under.
type fileCards struct {
	ids   []string
	cards []vaultCard
}

// parseCards reads the card values of one file's bytes.
func parseCards(data []byte) (fileCards, error) {
	var err error
	// The same decode as the parser: a Windows-1252 name (ü, 0xA0) must not stop the vault.
	if data, _, err = DecodeExport(data); err != nil {
		return fileCards{}, err
	}
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = false
	var ids []string
	var cards []vaultCard
	var cur *vaultCard // inside a CreditCard element
	var field string   // element whose text is read
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fileCards{}, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch name := t.Name.Local; {
			case name == "CreditCard":
				cur = &vaultCard{}
			case name == "reservationID", cur != nil && (name == "creditCardNumber" || name == "creditCardCode"):
				field = name
			}
		case xml.CharData:
			s := strings.TrimSpace(string(t))
			switch {
			case field == "reservationID" && s != "":
				ids = append(ids, s)
			case field == "creditCardNumber":
				cur.number += s
			case field == "creditCardCode":
				cur.cardType += s
			}
		case xml.EndElement:
			field = ""
			if t.Name.Local == "CreditCard" && cur != nil {
				switch {
				case fullCardNumber(cur.number):
					cards = append(cards, *cur)
				case last4(cur.number) != "":
					cur.asIs = true
					cards = append(cards, *cur)
				}
				cur = nil
			}
		}
	}
	return fileCards{ids: ids, cards: cards}, nil
}

// merge files one file's cards under each of its reservation IDs; a later file wins, except
// that a full number is never replaced by a masked or partial value.
func (v *CardVault) merge(fc fileCards) {
	for _, c := range fc.cards {
		for _, id := range fc.ids {
			k := cardKey{id, c.number[len(c.number)-4:]}
			if old, ok := v.cards[k]; ok && !old.asIs && c.asIs {
				continue // the full number stays
			}
			v.cards[k] = c
		}
	}
}

// fullCardNumber: 13 to 19 digits only, Luhn-valid.
func fullCardNumber(s string) bool {
	if len(s) < 13 || len(s) > 19 {
		return false
	}
	pos := make([]int, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
		pos[i] = i
	}
	return luhn([]byte(s), pos)
}

// Has tells whether the export holds a value of the reservation's card (full or as is).
func (v *CardVault) Has(reservationID, last4 string) bool {
	if v == nil {
		return false
	}
	_, ok := v.cards[cardKey{reservationID, last4}]
	return ok
}

// Number gives the card value and the V5 card type, for the HTTP request only: never print,
// log or store it. asIs is true for a masked or partial value, sent unchanged.
func (v *CardVault) Number(reservationID, last4 string) (number, cardType string, asIs, ok bool) {
	if v == nil {
		return "", "", false, false
	}
	c, ok := v.cards[cardKey{reservationID, last4}]
	return c.number, c.cardType, c.asIs, ok
}

// Brand gives the brand of the reservation's card from the first digits of its full number
// (CardBrand); "" for a masked or partial value or an unknown card. Only the brand leaves the
// vault, so the transformer can send cardType without seeing the number.
func (v *CardVault) Brand(reservationID, last4 string) string {
	if v == nil {
		return ""
	}
	c, ok := v.cards[cardKey{reservationID, last4}]
	if !ok || c.asIs {
		return ""
	}
	return CardBrand(c.number)
}

// AsIs tells whether the reservation's card is a masked or partial value, sent as is.
func (v *CardVault) AsIs(reservationID, last4 string) bool {
	if v == nil {
		return false
	}
	c, ok := v.cards[cardKey{reservationID, last4}]
	return ok && c.asIs
}

// Len is the number of (reservation, card) entries.
func (v *CardVault) Len() int {
	if v == nil {
		return 0
	}
	return len(v.cards)
}

// Secrets returns every number, only so that they can be masked in what is stored
// (store.SetSecrets); never print or store the result. A value with at most 4 digits (masked,
// last 4 only) is no secret and is left out: masking a bare "1234" would cut it from every text.
func (v *CardVault) Secrets() []string {
	if v == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, c := range v.cards {
		if c.asIs && digits(c.number) <= 4 {
			continue
		}
		if !seen[c.number] {
			seen[c.number] = true
			out = append(out, c.number)
		}
	}
	return out
}

func digits(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			n++
		}
	}
	return n
}
