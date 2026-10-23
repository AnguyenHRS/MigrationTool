package mapping

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Doc is one mapping file as the desktop editor (phase 9) changes it: the cloud codes in file
// order, and the file's own layout (BOM, line ends, final newline, keys present), so saving an
// unchanged file gives the same bytes and a changed one keeps the original format (hard rule 4).
type Doc struct {
	DefaultValue string  `json:"defaultValue"`
	MigrateAsIs  bool    `json:"migrateAsIs"`
	Collection   []Entry `json:"collection"`

	bom, crlf, finalNewline bool
	hasDefault, hasAsIs     bool
}

// Entry is one cloud code and the V5 codes mapped to it.
type Entry struct {
	Cloud string   `json:"cloud"`
	V5    []string `json:"v5"`
}

// NewDoc is an empty mapping file (an optional file a folder does not have yet), written with
// both settings and a final newline like the original files.
func NewDoc() *Doc {
	return &Doc{Collection: []Entry{}, finalNewline: true, hasDefault: true, hasAsIs: true}
}

// ReadDoc reads a mapping file with its order and layout.
func ReadDoc(path string) (*Doc, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseDoc(filepath.Base(path), data)
}

func parseDoc(name string, data []byte) (*Doc, error) {
	if _, err := parseFile(name, data); err != nil {
		return nil, err // the loader's checks (unknown keys, duplicates, shape) apply first
	}
	d := &Doc{
		bom:          bytes.HasPrefix(data, []byte("\xef\xbb\xbf")),
		crlf:         bytes.Contains(data, []byte("\r\n")),
		finalNewline: bytes.HasSuffix(data, []byte("\n")),
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, err
	}
	if raw, ok := top["defaultValue"]; ok {
		d.hasDefault = true
		json.Unmarshal(raw, &d.DefaultValue)
	}
	if raw, ok := top["migrateAsIs"]; ok {
		d.hasAsIs = true
		json.Unmarshal(raw, &d.MigrateAsIs)
	}
	// Collection keys in file order: walk the tokens.
	dec := json.NewDecoder(bytes.NewReader(top["collection"]))
	if _, err := dec.Token(); err != nil { // {
		return nil, err
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		e := Entry{Cloud: tok.(string), V5: []string{}}
		if err := dec.Decode(&e.V5); err != nil {
			return nil, err
		}
		if e.V5 == nil {
			e.V5 = []string{}
		}
		d.Collection = append(d.Collection, e)
	}
	if d.Collection == nil {
		d.Collection = []Entry{}
	}
	return d, nil
}

// Bytes renders the document in the mapping file format: 2-space indent, keys in the
// original order, the file's own line ends.
func (d *Doc) Bytes() []byte {
	var b strings.Builder
	str := func(s string) string {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		enc.Encode(s)
		return strings.TrimSuffix(buf.String(), "\n")
	}
	var head []string
	if d.hasDefault || d.DefaultValue != "" {
		head = append(head, `  "defaultValue": `+str(d.DefaultValue))
	}
	if d.hasAsIs || d.MigrateAsIs {
		head = append(head, fmt.Sprintf(`  "migrateAsIs": %t`, d.MigrateAsIs))
	}
	b.WriteString("{\n")
	for _, h := range head {
		b.WriteString(h + ",\n")
	}
	if len(d.Collection) == 0 {
		b.WriteString("  \"collection\": {}\n}")
	} else {
		b.WriteString("  \"collection\": {\n")
		for i, e := range d.Collection {
			b.WriteString("    " + str(e.Cloud) + ": ")
			if len(e.V5) == 0 {
				b.WriteString("[]")
			} else {
				b.WriteString("[\n")
				for j, v := range e.V5 {
					b.WriteString("      " + str(v))
					if j < len(e.V5)-1 {
						b.WriteString(",")
					}
					b.WriteString("\n")
				}
				b.WriteString("    ]")
			}
			if i < len(d.Collection)-1 {
				b.WriteString(",")
			}
			b.WriteString("\n")
		}
		b.WriteString("  }\n}")
	}
	out := b.String()
	if d.finalNewline {
		out += "\n"
	}
	if d.crlf {
		out = strings.ReplaceAll(out, "\n", "\r\n")
	}
	if d.bom {
		out = "\xef\xbb\xbf" + out
	}
	return []byte(out)
}

// WriteDoc saves the document, refusing one the loader would not accept (a V5 code under two
// cloud codes is reported by the check, not refused here, as for hand-edited files).
func WriteDoc(path string, d *Doc) error {
	out := d.Bytes()
	if _, err := parseFile(filepath.Base(path), out); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, e := range d.Collection {
		if strings.TrimSpace(e.Cloud) == "" {
			return errors.New("a cloud code is empty")
		}
		if seen[e.Cloud] {
			return fmt.Errorf("cloud code %q appears twice", e.Cloud)
		}
		seen[e.Cloud] = true
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".mapping-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, bytes.NewReader(out)); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
