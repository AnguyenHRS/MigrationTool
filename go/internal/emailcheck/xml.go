package emailcheck

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strings"

	"oxi2ohip/internal/oxi"
)

// Field is one e-mail field of an OXI file: its path (every step indexed, from below the root,
// as the assistant's XML edit tools name fields) and its value.
type Field struct {
	Path  string
	Value string
}

// Fields finds the e-mail fields of an OXI document, wherever the profile sits (a profile file,
// or a profile inside a reservation or block): every ElectronicAddress/eAddress, and the
// phoneNumber of a PhoneNumber whose type holds EMAIL (ALT_EMAIL; transform sends those as
// e-mails, decisions.md 2026-10-16). Empty fields are left out.
func Fields(raw []byte) ([]Field, error) {
	doc, _, err := oxi.DecodeExport(raw)
	if err != nil {
		return nil, err
	}
	d := xml.NewDecoder(bytes.NewReader(doc))
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	type frame struct {
		name   string
		n      int
		counts map[string]int
		email  bool // a PhoneNumber of an e-mail type
	}
	stack := []frame{{counts: map[string]int{}}}
	var out []Field
	var text *strings.Builder
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("not well-formed XML: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			parent := &stack[len(stack)-1]
			parent.counts[t.Name.Local]++
			f := frame{name: t.Name.Local, n: parent.counts[t.Name.Local], counts: map[string]int{}}
			if t.Name.Local == "PhoneNumber" {
				for _, a := range t.Attr {
					if a.Name.Local == "phoneNumberType" && strings.Contains(strings.ToUpper(a.Value), "EMAIL") {
						f.email = true
					}
				}
			}
			stack = append(stack, f)
			text = nil
			if len(stack) >= 3 {
				p := stack[len(stack)-2]
				if (f.name == "eAddress" && p.name == "ElectronicAddress") || (f.name == "phoneNumber" && p.name == "PhoneNumber" && p.email) {
					text = &strings.Builder{}
				}
			}
		case xml.CharData:
			if text != nil {
				text.Write(t)
			}
		case xml.EndElement:
			if text != nil {
				if v := text.String(); strings.TrimSpace(v) != "" {
					var steps []string
					for _, f := range stack[2:] { // below the root
						steps = append(steps, fmt.Sprintf("%s[%d]", f.name, f.n))
					}
					out = append(out, Field{Path: strings.Join(steps, "/"), Value: v})
				}
				text = nil
			}
			stack = stack[:len(stack)-1]
		}
	}
}

// Finding is an e-mail field that is not valid, or valid with a likely typo.
type Finding struct {
	Field
	Result
}

// Scan checks every e-mail field of an OXI document and returns the ones to look at.
func Scan(raw []byte) ([]Finding, error) {
	fields, err := Fields(raw)
	if err != nil {
		return nil, err
	}
	var out []Finding
	for _, f := range fields {
		if r := Fix(f.Value); r.Problems != nil || r.Hint != "" {
			out = append(out, Finding{f, r})
		}
	}
	return out, nil
}
