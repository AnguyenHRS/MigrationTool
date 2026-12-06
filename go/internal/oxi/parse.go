package oxi

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
)

// maxFileSize guards against reading a wrong (huge) file into memory; the largest sample is
// under 100 KB.
const maxFileSize = 64 << 20

// Kind is the type of an OXI file, taken from its root element.
type Kind string

const (
	KindProfile     Kind = "profile"
	KindReservation Kind = "reservation"
	KindBlock       Kind = "block"
	KindStay        Kind = "stay"
	KindRate        Kind = "rate"
	KindRestriction Kind = "restriction"
	KindPackage     Kind = "package"
)

// File is a parsed OXI file: exactly one of Profile, Reservation, Block, Stay, Rate,
// Restriction and Package is set.
type File struct {
	Kind        Kind
	Profile     *Profile
	Reservation *Reservation
	Block       *Block
	Stay        *Stay
	Rate        *RateHeader
	Restriction *Ravr
	Package     *Package
	// Windows1252 is set when the file was not valid UTF-8 and was read as Windows-1252
	// (decisions.md 2026-10-20); validation reports it as a warning.
	Windows1252 bool
	// Unknown lists the element and attribute paths the structs do not read (values are
	// dropped by the parser); validation reports them as warnings.
	Unknown []string
}

// ParseFile reads one OXI file and detects its kind from the root element. Errors name the
// file and a line number, never a value from it.
func ParseFile(path string) (*File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := readAll(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	out, err := parseBytes(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return out, nil
}

// ParseProfile reads a profile file (root Profile in namespace profile.fidelio.5.0).
func ParseProfile(r io.Reader) (*Profile, error) {
	f, err := parseReader(r)
	if err != nil {
		return nil, err
	}
	if f.Kind != KindProfile {
		return nil, fmt.Errorf("expected a profile, got a %s", f.Kind)
	}
	return f.Profile, nil
}

// ParseReservation reads a reservation file (root Reservation in reservation.fidelio.5.0).
func ParseReservation(r io.Reader) (*Reservation, error) {
	f, err := parseReader(r)
	if err != nil {
		return nil, err
	}
	if f.Kind != KindReservation {
		return nil, fmt.Errorf("expected a reservation, got a %s", f.Kind)
	}
	return f.Reservation, nil
}

func parseReader(r io.Reader) (*File, error) {
	data, err := readAll(r)
	if err != nil {
		return nil, err
	}
	return parseBytes(data)
}

func readAll(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFileSize {
		return nil, fmt.Errorf("file larger than %d MB", maxFileSize>>20)
	}
	return data, nil
}

// DecodeExport turns an export's bytes into what encoding/xml can read. Every reader of export
// files uses it, so they all accept the same files (the card reader once refused files the
// parser took).
func DecodeExport(data []byte) (out []byte, windows1252 bool, err error) {
	// A BOM made the original tool fail with "Data at the root level is invalid" (report,
	// error 12); encoding/xml rejects it too.
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	// Some exports declare UTF-8 but hold Windows-1252 bytes (OGP blocks: 0x96, an en dash;
	// HRSSG profiles: ü, é, a non-breaking space 0xA0 in names and addresses).
	if utf8.Valid(data) {
		return data, false, nil
	}
	u, err := charmap.Windows1252.NewDecoder().Bytes(data)
	if err != nil {
		return nil, false, fmt.Errorf("not UTF-8 and not Windows-1252: %w", err)
	}
	return u, true, nil
}

func parseBytes(data []byte) (*File, error) {
	if len(bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))) == 0 {
		return nil, errors.New("empty file")
	}
	data, recoded, err := DecodeExport(data)
	if err != nil {
		return nil, err
	}

	root, err := rootElement(data)
	if err != nil {
		return nil, err
	}
	var out *File
	switch {
	case root.Local == "Profile" && root.Space == ProfileNS:
		var p Profile
		if err := decode(data, &p); err != nil {
			return nil, err
		}
		maskStruct(&p)
		p.Label = oxiLabel(data)
		out = &File{Kind: KindProfile, Profile: &p}
	case root.Local == "Reservation" && root.Space == ReservationNS:
		var r Reservation
		if err := decode(data, &r); err != nil {
			return nil, err
		}
		maskStruct(&r)
		r.Label = oxiLabel(data)
		out = &File{Kind: KindReservation, Reservation: &r}
	case root.Local == "InventoryBlockNotification" && root.Space == BlockNS:
		var b Block
		if err := decode(data, &b); err != nil {
			return nil, err
		}
		maskStruct(&b)
		b.Label = oxiLabel(data)
		out = &File{Kind: KindBlock, Block: &b}
	case root.Local == "Stay" && root.Space == StayNS:
		var st Stay
		if err := decode(data, &st); err != nil {
			return nil, err
		}
		maskStruct(&st)
		out = &File{Kind: KindStay, Stay: &st}
	case root.Local == "RateHeader" && root.Space == RateNS:
		var rt RateHeader
		if err := decode(data, &rt); err != nil {
			return nil, err
		}
		maskStruct(&rt)
		rt.Label = oxiLabel(data)
		out = &File{Kind: KindRate, Rate: &rt}
	case root.Local == "Ravr" && root.Space == RavrNS:
		var rv Ravr
		if err := decode(data, &rv); err != nil {
			return nil, err
		}
		maskStruct(&rv)
		rv.Label = oxiLabel(data)
		out = &File{Kind: KindRestriction, Restriction: &rv}
	case root.Local == "Package" && root.Space == PackageNS:
		var pk Package
		if err := decode(data, &pk); err != nil {
			return nil, err
		}
		maskStruct(&pk)
		pk.Label = oxiLabel(data)
		out = &File{Kind: KindPackage, Package: &pk}
	default:
		return nil, fmt.Errorf("root element {%s}%s is not an OXI profile, reservation, block, stay, rate, restriction or package", root.Space, root.Local)
	}
	out.Windows1252 = recoded
	if out.Unknown, err = unknownElements(data, root.Local); err != nil {
		return nil, err
	}
	return out, nil
}

func newDecoder(data []byte) *xml.Decoder {
	d := xml.NewDecoder(bytes.NewReader(data))
	// encoding/xml reads UTF-8 only and calls CharsetReader for any other declared encoding.
	// All exports seen so far are UTF-8; refuse others instead of guessing (decided in phase 2).
	d.CharsetReader = func(label string, _ io.Reader) (io.Reader, error) {
		return nil, fmt.Errorf("encoding %q is not supported, only UTF-8", label)
	}
	return d
}

func rootElement(data []byte) (xml.Name, error) {
	d := newDecoder(data)
	for {
		tok, err := d.Token()
		if err != nil {
			return xml.Name{}, fmt.Errorf("no root element: %w", cleanXMLError(err))
		}
		if se, ok := tok.(xml.StartElement); ok {
			return se.Name, nil
		}
	}
}

func decode(data []byte, v any) error {
	if err := newDecoder(data).Decode(v); err != nil {
		return cleanXMLError(err)
	}
	return nil
}

// cleanXMLError keeps the line number and drops anything quoting the document, so an error
// message can never carry a card number or other content.
func cleanXMLError(err error) error {
	var se *xml.SyntaxError
	if errors.As(err, &se) {
		msg := se.Msg
		if i := strings.IndexAny(msg, "\"'<&"); i >= 0 {
			msg = strings.TrimSpace(msg[:i])
		}
		return fmt.Errorf("XML syntax error on line %d: %s", se.Line, msg)
	}
	if errors.Is(err, io.EOF) {
		return errors.New("unexpected end of file")
	}
	return err
}
