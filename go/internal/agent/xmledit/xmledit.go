// Package xmledit finds one field of an OXI XML file by path and replaces only its bytes, so an
// AI-proposed fix the user accepted changes that value and nothing else (phase 10c,
// decisions.md 2026-10-24). A path names an element's text or an attribute, from the root's
// children down, with 1-based indexes among siblings of the same name:
//
//	RoomStays/RoomStay[1]/TimeSpan/startTime
//	RoomStays/RoomStay[1]/@reservationStatusType
//
// A step without an index matches any sibling of that name; the path must match exactly one
// field. The root element's name may lead the path.
package xmledit

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// Field is one located value: its decoded text and where its raw bytes are in the file.
type Field struct {
	Path       string
	Value      string
	Start, End int      // raw byte range of the value
	Chain      []string // the element names from the root down (for the personal-field check)
	Attr       string   // the attribute name, "" for an element's text
}

type step struct {
	name string
	idx  int // 0 = any
}

func parse(path string) ([]step, string, error) {
	path = strings.Trim(strings.TrimSpace(path), "/")
	if path == "" {
		return nil, "", errors.New("empty path")
	}
	var steps []step
	attr := ""
	parts := strings.Split(path, "/")
	for i, p := range parts {
		if strings.HasPrefix(p, "@") {
			if i != len(parts)-1 || len(p) < 2 {
				return nil, "", fmt.Errorf("%q: an attribute can only be the last step", path)
			}
			attr = p[1:]
			break
		}
		name, idx := p, 0
		if open := strings.Index(p, "["); open >= 0 {
			if !strings.HasSuffix(p, "]") {
				return nil, "", fmt.Errorf("%q: bad step %q", path, p)
			}
			n, err := strconv.Atoi(p[open+1 : len(p)-1])
			if err != nil || n < 1 {
				return nil, "", fmt.Errorf("%q: bad index in %q", path, p)
			}
			name, idx = p[:open], n
		}
		if name == "" {
			return nil, "", fmt.Errorf("%q: empty step", path)
		}
		steps = append(steps, step{name, idx})
	}
	if len(steps) == 0 {
		return nil, "", fmt.Errorf("%q: no element", path)
	}
	return steps, attr, nil
}

type frame struct {
	name   string
	n      int // index among siblings of the same name
	counts map[string]int
}

// Locate finds the one field the path names. It refuses a path that matches no field or several,
// and an element that holds more than plain text.
func Locate(raw []byte, path string) (Field, error) {
	found, err := LocateAll(raw, path)
	if err != nil {
		return Field{}, err
	}
	switch len(found) {
	case 0:
		return Field{}, fmt.Errorf("%s: no such field in the file", path)
	case 1:
		return found[0], nil
	}
	return Field{}, fmt.Errorf("%s matches %d fields: add an index, e.g. RoomStay[1]", path, len(found))
}

// LocateAll finds every field the path names (a step without an index matches any sibling), in
// file order. It returns none, without an error, when nothing matches.
func LocateAll(raw []byte, path string) ([]Field, error) {
	steps, attr, err := parse(path)
	if err != nil {
		return nil, err
	}
	// Offsets below are in the view; every offset kept in a Field is turned back into raw's.
	view, toRaw := utf8View(raw)
	d := xml.NewDecoder(bytes.NewReader(view))
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil } // offsets are bytes; values here are ASCII
	stack := []frame{{counts: map[string]int{}}}
	var found []Field
	var open *Field // a matched element whose text is being read
	for {
		before := int(d.InputOffset())
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("not well-formed XML: %w", err)
		}
		after := int(d.InputOffset())
		switch t := tok.(type) {
		case xml.StartElement:
			if open != nil {
				return nil, fmt.Errorf("%s holds elements, not a value", path)
			}
			parent := &stack[len(stack)-1]
			parent.counts[t.Name.Local]++
			stack = append(stack, frame{name: t.Name.Local, n: parent.counts[t.Name.Local], counts: map[string]int{}})
			chain := stack[1:]
			if len(chain) == 1 && len(steps) > 0 && steps[0].name == t.Name.Local && steps[0].idx <= 1 && (len(steps) > 1 || attr != "") {
				steps = steps[1:] // the root's name leads the path
			}
			if len(chain) == 1 && len(steps) == 0 && attr == "" {
				return nil, fmt.Errorf("%s names the whole document", path)
			}
			if !matches(steps, chain[1:]) {
				continue
			}
			names := make([]string, len(chain))
			for i, f := range chain {
				names[i] = f.name
			}
			if attr != "" {
				f, ok, err := attribute(view, before, after, attr)
				if err != nil {
					return nil, err
				}
				if ok {
					f.Path, f.Chain = path, names
					f.Start, f.End = toRaw(f.Start), toRaw(f.End)
					found = append(found, f)
				}
				continue
			}
			if bytes.HasSuffix(bytes.TrimRight(view[before:after], " \t\r\n"), []byte("/>")) {
				return nil, fmt.Errorf("%s is an empty element (<.../>): no value to change", path)
			}
			open = &Field{Path: path, Start: toRaw(after), End: toRaw(after), Chain: names}
		case xml.CharData:
			if open != nil {
				open.Value += string(t)
				open.End = toRaw(after)
			}
		case xml.EndElement:
			if open != nil && len(stack) > 1 && stack[len(stack)-1].name == t.Name.Local {
				found = append(found, *open)
				open = nil
			}
			stack = stack[:len(stack)-1]
		default:
			if open != nil {
				return nil, fmt.Errorf("%s holds comments or other markup, not a plain value", path)
			}
		}
	}
	return found, nil
}

// matches compares the steps below the root with the element chain below the root.
func matches(steps []step, chain []frame) bool {
	if len(steps) != len(chain) {
		return false
	}
	for i, s := range steps {
		if s.name != chain[i].name || (s.idx != 0 && s.idx != chain[i].n) {
			return false
		}
	}
	return true
}

// attribute finds an attribute's value in a start tag's raw bytes [start, end).
func attribute(raw []byte, start, end int, name string) (Field, bool, error) {
	re := regexp.MustCompile(`(?:^|[\s<])(?:[\w.-]+:)?` + regexp.QuoteMeta(name) + `\s*=\s*("|')`)
	tag := raw[start:end]
	loc := re.FindSubmatchIndex(tag)
	if loc == nil {
		return Field{}, false, nil
	}
	quote := tag[loc[2]]
	vStart := loc[3]
	vEnd := bytes.IndexByte(tag[vStart:], quote)
	if vEnd < 0 {
		return Field{}, false, errors.New("an attribute value is not closed")
	}
	var v struct {
		X string `xml:"x,attr"`
	}
	if err := xml.Unmarshal([]byte(`<a x=`+string(quote)+string(tag[vStart:vStart+vEnd])+string(quote)+`/>`), &v); err != nil {
		return Field{}, false, err
	}
	return Field{Value: v.X, Start: start + vStart, End: start + vStart + vEnd, Attr: name}, true, nil
}

// Replace returns raw with the field's value replaced by to (escaped for XML); every other byte
// stays as it was.
func Replace(raw []byte, f Field, to string) []byte {
	var esc bytes.Buffer
	xml.EscapeText(&esc, []byte(to))
	out := make([]byte, 0, len(raw)+esc.Len())
	out = append(out, raw[:f.Start]...)
	out = append(out, esc.Bytes()...)
	return append(out, raw[f.End:]...)
}

