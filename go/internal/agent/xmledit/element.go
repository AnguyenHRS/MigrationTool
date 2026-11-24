package xmledit

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
)

// Escape returns text escaped for use as an XML value.
func Escape(to string) []byte {
	var esc bytes.Buffer
	xml.EscapeText(&esc, []byte(to))
	return esc.Bytes()
}

// Element is one located element: the raw bytes of the whole element and of its content.
type Element struct {
	Path        string
	Start, End  int      // the whole element, from "<" of the start tag to ">" of the end tag
	Open, Close int      // Open: just after the start tag; Close: where the end tag begins
	SelfClosing bool     // <a/>: nothing can be added inside
	Chain       []string // element names from the root down, this element last
}

// LocateElement finds the one element the path names. The root itself cannot be named.
func LocateElement(raw []byte, path string) (Element, error) {
	steps, attr, err := parse(path)
	if err != nil {
		return Element{}, err
	}
	if attr != "" {
		return Element{}, fmt.Errorf("%s: an element path cannot end in an attribute", path)
	}
	// Offsets below are in the view; every offset kept in an Element is turned back into raw's.
	view, toRaw := utf8View(raw)
	d := xml.NewDecoder(bytes.NewReader(view))
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	stack := []frame{{counts: map[string]int{}}}
	var found []Element
	var open, depths []int // matched elements still open: index into found, and stack depth
	for {
		before := int(d.InputOffset())
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return Element{}, fmt.Errorf("not well-formed XML: %w", err)
		}
		after := int(d.InputOffset())
		switch t := tok.(type) {
		case xml.StartElement:
			parent := &stack[len(stack)-1]
			parent.counts[t.Name.Local]++
			stack = append(stack, frame{name: t.Name.Local, n: parent.counts[t.Name.Local], counts: map[string]int{}})
			chain := stack[1:]
			if len(chain) == 1 && len(steps) > 1 && steps[0].name == t.Name.Local && steps[0].idx <= 1 {
				steps = steps[1:] // the root's name leads the path
			}
			if len(chain) == 1 || !matches(steps, chain[1:]) {
				continue
			}
			names := make([]string, len(chain))
			for i, f := range chain {
				names[i] = f.name
			}
			self := bytes.HasSuffix(bytes.TrimRight(view[before:after], " \t\r\n"), []byte("/>"))
			found = append(found, Element{Path: path, Start: toRaw(before), Open: toRaw(after), Close: toRaw(after), Chain: names, SelfClosing: self})
			open = append(open, len(found)-1)
			depths = append(depths, len(stack))
		case xml.EndElement:
			if n := len(depths); n > 0 && depths[n-1] == len(stack) {
				e := &found[open[n-1]]
				e.End = toRaw(after)
				if !e.SelfClosing {
					e.Close = toRaw(before)
				}
				open, depths = open[:n-1], depths[:n-1]
			}
			stack = stack[:len(stack)-1]
		}
	}
	switch len(found) {
	case 0:
		return Element{}, fmt.Errorf("%s: no such element in the file", path)
	case 1:
		return found[0], nil
	}
	return Element{}, fmt.Errorf("%s matches %d elements: add an index, e.g. RoomStay[1]", path, len(found))
}

// WholeLines widens [start, end) over the blank space around an element that stands alone on its
// line, so removing it leaves no empty line. Otherwise the range is returned as it is.
func WholeLines(raw []byte, start, end int) (int, int) {
	s := start
	for s > 0 && (raw[s-1] == ' ' || raw[s-1] == '\t') {
		s--
	}
	e := end
	for e < len(raw) && (raw[e] == ' ' || raw[e] == '\t') {
		e++
	}
	if (s == 0 || raw[s-1] == '\n') && e < len(raw) {
		if raw[e] == '\n' {
			return s, e + 1
		}
		if raw[e] == '\r' && e+1 < len(raw) && raw[e+1] == '\n' {
			return s, e + 2
		}
	}
	return start, end
}

// LocateRoot returns the document's root element.
func LocateRoot(raw []byte) (Element, error) {
	view, toRaw := utf8View(raw)
	d := xml.NewDecoder(bytes.NewReader(view))
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	depth := 0
	var e Element
	for {
		before := int(d.InputOffset())
		tok, err := d.Token()
		if err == io.EOF {
			return Element{}, fmt.Errorf("no root element")
		}
		if err != nil {
			return Element{}, fmt.Errorf("not well-formed XML: %w", err)
		}
		after := int(d.InputOffset())
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if depth == 1 {
				e = Element{Path: "/", Start: toRaw(before), Open: toRaw(after), Close: toRaw(after), Chain: []string{t.Name.Local},
					SelfClosing: bytes.HasSuffix(bytes.TrimRight(view[before:after], " \t\r\n"), []byte("/>"))}
			}
		case xml.EndElement:
			depth--
			if depth == 0 {
				e.End = toRaw(after)
				if !e.SelfClosing {
					e.Close = toRaw(before)
				}
				return e, nil
			}
		}
	}
}

// View is the document as encoding/xml reads it (Windows-1252 bytes turned into UTF-8) and the
// function that turns an offset in it back into an offset in raw.
func View(raw []byte) ([]byte, func(int) int) { return utf8View(raw) }
