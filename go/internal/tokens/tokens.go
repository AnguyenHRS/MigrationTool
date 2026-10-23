// Package tokens loads the payment-provider token file (docs/cli-contract.md, "Token file"):
// CSV with header reservationId,last4,expiry,token. Cards are posted only as these tokens;
// a card is matched on V5 reservation ID + last 4 digits.
//
// Token values are never printed: errors name a line number only, and Token formats as
// [redacted] everywhere except Reveal.
package tokens

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"oxi2ohip/internal/oxi"
)

// Token is a provider card token. Every formatting path hides it; use Reveal to post it.
type Token string

const redacted = "[redacted]"

func (Token) String() string               { return redacted }
func (Token) GoString() string             { return redacted }
func (Token) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }
func (Token) MarshalText() ([]byte, error) { return []byte(redacted), nil }
func (t Token) Reveal() string             { return string(t) }
func (t Token) Format(f fmt.State, _ rune) { io.WriteString(f, redacted) }

// Entry is one row of the token file.
type Entry struct {
	ReservationID string
	Last4         string
	Expiry        string // YYYY-MM
	Token         Token
}

// File is a loaded token file indexed by reservation ID + last 4 digits.
type File struct {
	entries map[key]Entry
}

type key struct{ reservationID, last4 string }

var (
	last4Pattern  = regexp.MustCompile(`^\d{4}$`)
	expiryPattern = regexp.MustCompile(`^\d{4}-(0[1-9]|1[0-2])$`)
	columns       = []string{"reservationId", "last4", "expiry", "token"}
)

// Load reads a token file from disk.
func Load(path string) (*File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	tf, err := Read(f)
	if err != nil {
		return nil, fmt.Errorf("token file %s: %w", path, err)
	}
	return tf, nil
}

// Read parses a token file. Columns are found by header name, so their order is free.
func Read(r io.Reader) (*File, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1 // checked per row below, with our own message
	header, err := cr.Read()
	if errors.Is(err, io.EOF) {
		return nil, errors.New("empty file, expected header " + strings.Join(columns, ","))
	}
	if err != nil {
		return nil, csvError(err)
	}
	col, err := columnIndex(header)
	if err != nil {
		return nil, err
	}

	tf := &File{entries: map[key]Entry{}}
	seen := map[key]int{}
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, csvError(err)
		}
		line, _ := cr.FieldPos(0)
		if len(rec) == 1 && strings.TrimSpace(rec[0]) == "" {
			continue // blank line
		}
		if len(rec) != len(header) {
			return nil, fmt.Errorf("line %d: %d fields, header has %d", line, len(rec), len(header))
		}
		e := Entry{
			ReservationID: strings.TrimSpace(rec[col["reservationId"]]),
			Last4:         strings.TrimSpace(rec[col["last4"]]),
			Expiry:        strings.TrimSpace(rec[col["expiry"]]),
			Token:         Token(strings.TrimSpace(rec[col["token"]])),
		}
		if err := validate(e); err != nil {
			return nil, fmt.Errorf("line %d: %w", line, err)
		}
		k := key{e.ReservationID, e.Last4}
		if prev, ok := seen[k]; ok {
			return nil, fmt.Errorf("line %d: reservation %s card ending %s already on line %d", line, e.ReservationID, e.Last4, prev)
		}
		seen[k] = line
		tf.entries[k] = e
	}
	return tf, nil
}

// Lookup returns the token entry for a card of a V5 reservation.
func (f *File) Lookup(reservationID, last4 string) (Entry, bool) {
	e, ok := f.entries[key{reservationID, last4}]
	return e, ok
}

// Len is the number of tokens loaded.
func (f *File) Len() int { return len(f.entries) }

// Secrets returns every token of the file, only so that they can be masked in what is stored
// (store.SetSecrets); never print or store the result.
func (f *File) Secrets() []string {
	out := make([]string, 0, len(f.entries))
	for _, e := range f.entries {
		out = append(out, e.Token.Reveal())
	}
	return out
}

func columnIndex(header []string) (map[string]int, error) {
	col := map[string]int{}
	for i, h := range header {
		h = strings.TrimSpace(strings.TrimPrefix(h, "\xef\xbb\xbf")) // Excel writes a BOM
		if _, dup := col[h]; dup {
			return nil, fmt.Errorf("header: column %q twice", h)
		}
		col[h] = i
	}
	for _, c := range columns {
		if _, ok := col[c]; !ok {
			return nil, fmt.Errorf("header: column %q missing, expected %s", c, strings.Join(columns, ","))
		}
	}
	if len(col) != len(columns) {
		return nil, fmt.Errorf("header: unexpected columns, expected exactly %s", strings.Join(columns, ","))
	}
	return col, nil
}

func validate(e Entry) error {
	switch {
	case e.ReservationID == "":
		return errors.New("reservationId is empty")
	case !last4Pattern.MatchString(e.Last4):
		return errors.New("last4 must be 4 digits")
	case !expiryPattern.MatchString(e.Expiry):
		return errors.New("expiry must be YYYY-MM")
	case e.Token == "":
		return errors.New("token is empty")
	case oxi.IsLuhnPAN(e.Token.Reveal()):
		// A raw card number in the token column would be posted as a "token".
		return errors.New("token looks like a card number (13-19 digits passing the Luhn check); expected a provider token")
	}
	return nil
}

// csvError keeps the position of a CSV syntax error and drops the record content.
func csvError(err error) error {
	var pe *csv.ParseError
	if errors.As(err, &pe) {
		return fmt.Errorf("line %d: %v", pe.Line, pe.Err)
	}
	return err
}
