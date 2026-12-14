package oxi

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"sync"
)

// ParseBytes parses one OXI message held in memory, as ParseFile does for a file. The probe
// (go/cmd/probe) receives messages over HTTP and must not write them to disk in clear to parse
// them. The result is masked like every other parse.
func ParseBytes(data []byte) (*File, error) {
	if len(data) > maxFileSize {
		return nil, errMessageTooLarge
	}
	return parseBytes(data)
}

var errMessageTooLarge = errors.New("message larger than 64 MB")

// MaskXML masks the card numbers of a raw OXI message and returns the masked copy; every other
// byte stays as it was, so the copy can be stored and parsed later (hard rule 2: no full PAN on
// disk). It follows the same rules as the parser (mask.go):
//   - the text of an element tagged mask:"card" (creditCardNumber) keeps its last 4 digits;
//   - the text of an element tagged mask:"id" (reservationID, membership numbers, ...) is left
//     alone, as a long ID may pass the Luhn check by chance;
//   - all other text and attribute values have Luhn-valid 13-19 digit runs masked.
//
// An element name tagged "id" in one struct and plain in another is scanned (masked), so a
// card typed into a free-text field of the same name is never left in clear.
func MaskXML(data []byte) []byte {
	cards, ids := maskTagNames()
	out := make([]byte, 0, len(data))
	var stack []string // local names of the open elements
	for i := 0; i < len(data); {
		if data[i] != '<' {
			j := bytes.IndexByte(data[i:], '<')
			if j < 0 {
				j = len(data) - i
			}
			out = append(out, maskText(data[i:i+j], top(stack), cards, ids)...)
			i += j
			continue
		}
		switch {
		case bytes.HasPrefix(data[i:], []byte("<![CDATA[")):
			end := bytes.Index(data[i:], []byte("]]>"))
			if end < 0 {
				end = len(data) - i - 3
			}
			body := data[i+9 : i+end]
			out = append(out, "<![CDATA["...)
			out = append(out, maskText(body, top(stack), cards, ids)...)
			out = append(out, "]]>"...)
			i += end + 3
		case bytes.HasPrefix(data[i:], []byte("<!--")):
			end := bytes.Index(data[i:], []byte("-->"))
			if end < 0 {
				end = len(data) - i - 3
			}
			// A comment is not data the parser reads, but scan it anyway.
			out = append(out, maskFreeText(string(data[i:i+end+3]))...)
			i += end + 3
		case bytes.HasPrefix(data[i:], []byte("<?")):
			// The <?xml?> declaration and the OXI <?Label?>: no card, kept as is.
			end := bytes.Index(data[i:], []byte("?>"))
			if end < 0 {
				end = len(data) - i - 2
			}
			out = append(out, data[i:i+end+2]...)
			i += end + 2
		default:
			end := tagEnd(data[i:])
			tag := data[i : i+end+1]
			name := tagName(tag)
			switch {
			case len(tag) > 1 && tag[1] == '/':
				if len(stack) > 0 {
					stack = stack[:len(stack)-1]
				}
			case bytes.HasSuffix(tag, []byte("/>")):
			default:
				stack = append(stack, name)
			}
			// Attribute values: free-text rule (the attributes the structs read hold codes and
			// flags, never IDs).
			out = append(out, maskFreeText(string(tag))...)
			i += end + 1
		}
	}
	return out
}

// tagEnd finds the '>' closing a tag, skipping quoted attribute values.
func tagEnd(b []byte) int {
	var quote byte
	for k := 1; k < len(b); k++ {
		switch c := b[k]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '>':
			return k
		}
	}
	return len(b) - 1
}

// tagName is the local name of a start or end tag ("<ns:creditCardNumber a=1>" → creditCardNumber).
func tagName(tag []byte) string {
	s := strings.TrimLeft(string(tag[1:]), "/")
	if k := strings.IndexAny(s, " \t\r\n/>"); k >= 0 {
		s = s[:k]
	}
	if k := strings.LastIndexByte(s, ':'); k >= 0 {
		s = s[k+1:]
	}
	return s
}

func top(stack []string) string {
	if len(stack) == 0 {
		return ""
	}
	return stack[len(stack)-1]
}

func maskText(text []byte, elem string, cards, ids map[string]bool) []byte {
	switch {
	case cards[elem]:
		// Keep the whitespace around the number, as the parser would trim it anyway.
		s := string(text)
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			return text
		}
		k := strings.Index(s, trimmed)
		return []byte(s[:k] + maskCard(trimmed) + s[k+len(trimmed):])
	case ids[elem]:
		return text
	default:
		return []byte(maskFreeText(string(text)))
	}
}

var (
	tagNamesOnce sync.Once
	cardTags     map[string]bool
	idTags       map[string]bool
)

// maskTagNames reads the element names tagged mask:"card" and mask:"id" from the parser's
// structs, so the raw masker cannot drift from the parser.
func maskTagNames() (cards, ids map[string]bool) {
	tagNamesOnce.Do(func() {
		cardTags, idTags = map[string]bool{}, map[string]bool{}
		plain := map[string]bool{}
		seen := map[reflect.Type]bool{}
		for _, v := range []any{Profile{}, Reservation{}, Block{}, Stay{}, RateHeader{}, Ravr{}, Package{}} {
			collectTags(reflect.TypeOf(v), seen, plain)
		}
		for n := range plain {
			delete(idTags, n) // also a plain field somewhere: scan it
		}
	})
	return cardTags, idTags
}

func collectTags(t reflect.Type, seen map[reflect.Type]bool, plain map[string]bool) {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || seen[t] {
		return
	}
	seen[t] = true
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name := xmlLocal(f.Tag.Get("xml"))
		ft := f.Type
		for ft.Kind() == reflect.Pointer || ft.Kind() == reflect.Slice {
			ft = ft.Elem()
		}
		if ft.Kind() == reflect.String && name != "" {
			switch f.Tag.Get("mask") {
			case "card":
				cardTags[name] = true
			case "id":
				idTags[name] = true
			default:
				plain[name] = true
			}
		}
		collectTags(f.Type, seen, plain)
	}
}

// xmlLocal is the element name of an xml struct tag: "HotelReference>hotelCode,omitempty" →
// hotelCode; attributes, chardata and "-" give "".
func xmlLocal(tag string) string {
	parts := strings.Split(tag, ",")
	for _, p := range parts[1:] {
		if p == "attr" || p == "chardata" || p == "innerxml" || p == "any" {
			return ""
		}
	}
	name := parts[0]
	if name == "-" {
		return ""
	}
	if k := strings.LastIndexByte(name, '>'); k >= 0 {
		name = name[k+1:]
	}
	if k := strings.LastIndexByte(name, ' '); k >= 0 { // "namespace local"
		name = name[k+1:]
	}
	return name
}
