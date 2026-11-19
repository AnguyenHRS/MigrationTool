package tools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"oxi2ohip/internal/agent/mask"
	"oxi2ohip/internal/agent/xmledit"
	"oxi2ohip/internal/oxi"
)

// XML field changes (phase 10c, decisions.md 2026-10-24): the agent proposes a change to one
// field of an export file; the app applies it only when the user accepts it, after a backup,
// changing only that value. Proposals live in runs/ai/xmlchanges.json (shared with a local
// CLI's MCP server, another process). The agent never writes an export file.

// XMLChange is one proposed field change. Fields are in sorted key order.
type XMLChange struct {
	At     string `json:"at"`
	File   string `json:"file"` // absolute path
	From   string `json:"from"`
	ID     string `json:"id"`
	Path   string `json:"path"`
	Reason string `json:"reason"`
	To     string `json:"to"`
	// Items is set for a bulk proposal (propose_xml_changes): then From, To and Path are empty
	// and every item is checked and applied together, all or none.
	Items []XMLItem `json:"items,omitempty"`
}

// XMLItem is one field change of a bulk proposal.
type XMLItem struct {
	// Op is "set" (default: one field, from -> to), "replace_all" (every field the path matches
	// that holds from), "remove" (the element at path) or "add" (XML is inserted as the last
	// content of the element at path).
	Op   string `json:"op,omitempty"`
	From string `json:"from,omitempty"`
	Path string `json:"path"`
	To   string `json:"to,omitempty"`
	XML  string `json:"xml,omitempty"`
}

// maxXMLItems caps one bulk proposal: one Accept covers up to this many fields.
const maxXMLItems = 5000

// items is the field changes of a proposal, single or bulk.
func (c XMLChange) items() []XMLItem {
	if len(c.Items) > 0 {
		return c.Items
	}
	return []XMLItem{{From: c.From, Path: c.Path, To: c.To}}
}

// edit is one byte-range replacement of the file.
type edit struct {
	start, end int
	repl       []byte
	path       string
}

// maxXMLSnippet caps the XML an "add" item inserts (bytes).
const maxXMLSnippet = 20000

// checkItems turns every item into byte edits against the file, checks them all, and returns the
// edits in file order. One failure refuses the whole set; the edits must not overlap, and the
// result must still be well-formed XML.
func checkItems(raw []byte, items []XMLItem) ([]edit, error) {
	if len(items) == 0 || len(items) > maxXMLItems {
		return nil, fmt.Errorf("a proposal holds 1 to %d changes", maxXMLItems)
	}
	var edits []edit
	for i, it := range items {
		es, err := itemEdits(raw, it)
		if err != nil {
			return nil, fmt.Errorf("change %d of %d: %w", i+1, len(items), err)
		}
		edits = append(edits, es...)
	}
	if len(edits) > maxXMLItems {
		return nil, fmt.Errorf("the changes touch %d places: at most %d", len(edits), maxXMLItems)
	}
	sort.SliceStable(edits, func(i, j int) bool { return edits[i].start < edits[j].start })
	for i := 1; i < len(edits); i++ {
		if edits[i].start < edits[i-1].end {
			return nil, fmt.Errorf("%s and %s change the same part of the file", edits[i-1].path, edits[i].path)
		}
	}
	if err := wellFormed(applyEdits(raw, edits)); err != nil {
		return nil, fmt.Errorf("the changes would leave the file not well-formed: %w", err)
	}
	return edits, nil
}

// applyEdits applies sorted, non-overlapping edits, last first so the offsets stay valid.
func applyEdits(raw []byte, edits []edit) []byte {
	out := raw
	for i := len(edits) - 1; i >= 0; i-- {
		e := edits[i]
		n := make([]byte, 0, len(out)+len(e.repl))
		n = append(n, out[:e.start]...)
		n = append(n, e.repl...)
		out = append(n, out[e.end:]...)
	}
	return out
}

// asUTF8 reads an export (or a slice of one) the way the parser does: a file that holds
// Windows-1252 bytes (ü, 0xA0 in HRSSG names) is checked as Windows-1252, not refused.
func asUTF8(b []byte) ([]byte, error) {
	u, _, err := oxi.DecodeExport(b)
	return u, err
}

func wellFormed(b []byte) error {
	b, err := asUTF8(b)
	if err != nil {
		return err
	}
	d := xml.NewDecoder(bytes.NewReader(b))
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	for {
		if _, err := d.Token(); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
	}
}

func itemEdits(raw []byte, it XMLItem) ([]edit, error) {
	switch it.Op {
	case "", "set":
		f, err := checkChange(raw, it.Path, it.From, it.To)
		if err != nil {
			return nil, err
		}
		return []edit{{f.Start, f.End, xmledit.Escape(it.To), it.Path}}, nil
	case "replace_all":
		return replaceAllEdits(raw, it)
	case "remove":
		e, err := xmledit.LocateElement(raw, it.Path)
		if err != nil {
			return nil, err
		}
		if len(e.Chain) < 2 {
			return nil, errors.New("the root element cannot be removed")
		}
		if err := checkFragment(e.Chain[:len(e.Chain)-1], raw[e.Start:e.End]); err != nil {
			return nil, fmt.Errorf("%s: %w", it.Path, err)
		}
		s, en := xmledit.WholeLines(raw, e.Start, e.End)
		return []edit{{s, en, nil, it.Path}}, nil
	case "add":
		e, err := xmledit.LocateElement(raw, it.Path)
		if err != nil {
			return nil, err
		}
		if e.SelfClosing {
			return nil, fmt.Errorf("%s is an empty element (<.../>): nothing can be added inside", it.Path)
		}
		snippet := strings.TrimSpace(it.XML)
		if snippet == "" || len(snippet) > maxXMLSnippet {
			return nil, fmt.Errorf("xml must be 1 to %d bytes", maxXMLSnippet)
		}
		if err := checkText(snippet); err != nil {
			return nil, fmt.Errorf("xml: %w", err)
		}
		if err := checkFragment(e.Chain, []byte(snippet)); err != nil {
			return nil, fmt.Errorf("xml: %w", err)
		}
		// Keep the file tidy: when the end tag stands on its own line, put the snippet on a line
		// of its own above it, indented two spaces deeper.
		at, repl := e.Close, snippet
		ls := bytes.LastIndexByte(raw[:e.Close], '\n') + 1
		if ls > 0 && len(bytes.TrimLeft(raw[ls:e.Close], " \t")) == 0 {
			eol := "\n"
			if ls > 1 && raw[ls-2] == '\r' {
				eol = "\r\n"
			}
			at, repl = ls, string(raw[ls:e.Close])+"  "+snippet+eol
		}
		return []edit{{at, at, []byte(repl), it.Path}}, nil
	}
	return nil, fmt.Errorf("unknown op %q (set, replace_all, remove, add)", it.Op)
}

// replaceAllEdits changes every field the path matches that holds From; fields it matches with
// another value are left alone. At least one field must change.
func replaceAllEdits(raw []byte, it XMLItem) ([]edit, error) {
	fields, err := xmledit.LocateAll(raw, it.Path)
	if err != nil {
		return nil, err
	}
	var out []edit
	for _, f := range fields {
		if f.Value != it.From {
			continue
		}
		if err := checkField(f, it.Path, it.From, it.To); err != nil {
			return nil, err
		}
		out = append(out, edit{f.Start, f.End, xmledit.Escape(it.To), it.Path})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s: no field holds %q", it.Path, it.From)
	}
	return out, nil
}

// checkText refuses new XML that is not plain ASCII or looks masked or like card data.
func checkText(to string) error {
	if strings.Contains(to, mask.Masked) || mask.Text(to) != to || strings.Contains(to, "****") {
		return errors.New("looks like masked or card data")
	}
	for _, r := range to {
		if r > unicode.MaxASCII || (r < ' ' && r != '\t' && r != '\n' && r != '\r') {
			return errors.New("must be plain ASCII text")
		}
	}
	return nil
}

// checkFragment refuses an XML fragment (inserted or removed) that holds any personal or card
// element, attribute or text anywhere inside. parent is the chain of the element it sits in.
func checkFragment(parent []string, frag []byte) error {
	frag, err := asUTF8(frag)
	if err != nil {
		return err
	}
	d := xml.NewDecoder(bytes.NewReader(frag))
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	chain := append([]string(nil), parent...)
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("not well-formed XML: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			chain = append(chain, t.Name.Local)
			if mask.IsPersonal(chain, "") {
				return fmt.Errorf("%s is personal or card data: the assistant may not add or remove it", strings.Join(chain, "/"))
			}
			for _, a := range t.Attr {
				if mask.IsPersonal(chain, a.Name.Local) || mask.Text(a.Value) != a.Value {
					return fmt.Errorf("@%s of %s is personal or card data", a.Name.Local, t.Name.Local)
				}
			}
		case xml.EndElement:
			chain = chain[:len(chain)-1]
		case xml.CharData:
			if mask.Text(string(t)) != string(t) {
				return errors.New("text that looks like card data or an e-mail address")
			}
		}
	}
}

// XMLChangesPath is runs/ai/xmlchanges.json next to the job store.
func XMLChangesPath(runsDir string) string { return filepath.Join(runsDir, "ai", "xmlchanges.json") }

func readXMLChanges(runsDir string) ([]XMLChange, error) {
	b, err := os.ReadFile(XMLChangesPath(runsDir))
	if errors.Is(err, os.ErrNotExist) {
		return []XMLChange{}, nil
	}
	if err != nil {
		return nil, err
	}
	var out []XMLChange
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("%s: %w", XMLChangesPath(runsDir), err)
	}
	return out, nil
}

func writeXMLChanges(runsDir string, list []XMLChange) error {
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(XMLChangesPath(runsDir), b)
}

// writeAtomic replaces a file through a temporary file in the same folder.
func writeAtomic(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// LoadXMLChanges lists the proposed changes.
func LoadXMLChanges(runsDir string) ([]XMLChange, error) {
	proposalsMu.Lock()
	defer proposalsMu.Unlock()
	return readXMLChanges(runsDir)
}

// RemoveXMLChange drops a proposal (rejected or applied).
func RemoveXMLChange(runsDir, id string) error {
	proposalsMu.Lock()
	defer proposalsMu.Unlock()
	list, err := readXMLChanges(runsDir)
	if err != nil {
		return err
	}
	kept := list[:0]
	for _, c := range list {
		if c.ID != id {
			kept = append(kept, c)
		}
	}
	return writeXMLChanges(runsDir, kept)
}

// exportFile resolves an export file the agent names: an .xml file outside the shared
// folders testdata/ and mapping/.
func exportFile(env Env, p string) (string, error) {
	if !strings.EqualFold(filepath.Ext(p), ".xml") {
		return "", errors.New("only .xml export files can be changed")
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(env.Root, p)
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	for _, shared := range []string{"testdata", "mapping"} {
		dir, _ := filepath.Abs(filepath.Join(env.Root, shared))
		if rel, err := filepath.Rel(dir, abs); err == nil && !strings.HasPrefix(rel, "..") {
			return "", fmt.Errorf("%s is in the shared %s/ folder, which is never changed", filepath.Base(abs), shared)
		}
	}
	return abs, nil
}

// checkChange locates the field and checks a change to it: the file still holds from, the
// field is not personal or card data, and the new value is plain text masking would not hide.
func checkChange(raw []byte, path, from, to string) (xmledit.Field, error) {
	f, err := xmledit.Locate(raw, path)
	if err != nil {
		return f, err
	}
	return f, checkField(f, path, from, to)
}

func checkField(f xmledit.Field, path, from, to string) error {
	if mask.IsPersonal(f.Chain, f.Attr) || mask.Text(f.Value) != f.Value {
		return fmt.Errorf("%s is personal or card data: the assistant may not change it", path)
	}
	if f.Value != from {
		return fmt.Errorf("%s holds %q now, not %q: read the file again (read_xml)", path, f.Value, from)
	}
	if to == from {
		return errors.New("the new value is the same as the old one")
	}
	if strings.Contains(to, mask.Masked) || mask.Text(to) != to || strings.Contains(to, "****") {
		return errors.New("the new value looks like masked or card data")
	}
	for _, r := range to {
		if r > unicode.MaxASCII || (r < ' ' && r != '\t') {
			return errors.New("the new value must be plain ASCII text on one line")
		}
	}
	return nil
}

func proposeXMLChange(_ context.Context, env Env, in map[string]any) (string, error) {
	file, err := exportFile(env, s(in, "file"))
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	path, from, to := s(in, "path"), s(in, "from"), s(in, "to")
	if _, err := checkChange(raw, path, from, to); err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(strings.ToLower(file) + "\x00" + path))
	c := XMLChange{At: time.Now().Format(time.RFC3339), File: file, From: from, ID: hex.EncodeToString(sum[:6]), Path: path, Reason: s(in, "reason"), To: to}
	proposalsMu.Lock()
	defer proposalsMu.Unlock()
	list, err := readXMLChanges(env.RunsDir)
	if err != nil {
		return "", err
	}
	kept := list[:0]
	for _, q := range list {
		if q.ID != c.ID {
			kept = append(kept, q)
		}
	}
	if err := writeXMLChanges(env.RunsDir, append(kept, c)); err != nil {
		return "", err
	}
	return fmt.Sprintf("proposed: %s %s: %q -> %q; the user accepts or rejects it in the assistant panel (the file is not changed until then)", filepath.Base(file), path, from, to), nil
}

// proposeXMLChanges proposes many field changes of one file at once (all or none).
func proposeXMLChanges(_ context.Context, env Env, in map[string]any) (string, error) {
	file, err := exportFile(env, s(in, "file"))
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	list, _ := in["changes"].([]any)
	var items []XMLItem
	for _, v := range list {
		m, _ := v.(map[string]any)
		items = append(items, XMLItem{Op: s(m, "op"), Path: s(m, "path"), From: s(m, "from"), To: s(m, "to"), XML: s(m, "xml")})
	}
	if _, err := checkItems(raw, items); err != nil {
		return "", err
	}
	h := sha256.New()
	h.Write([]byte(strings.ToLower(file)))
	for _, it := range items {
		h.Write([]byte("\x00" + it.Op + "\x00" + it.Path + "\x00" + it.From))
	}
	c := XMLChange{At: time.Now().Format(time.RFC3339), File: file, ID: hex.EncodeToString(h.Sum(nil)[:6]), Reason: s(in, "reason"), Items: items}
	proposalsMu.Lock()
	defer proposalsMu.Unlock()
	cur, err := readXMLChanges(env.RunsDir)
	if err != nil {
		return "", err
	}
	kept := cur[:0]
	for _, q := range cur {
		if q.ID != c.ID {
			kept = append(kept, q)
		}
	}
	if err := writeXMLChanges(env.RunsDir, append(kept, c)); err != nil {
		return "", err
	}
	return fmt.Sprintf("proposed: %d changes to %s; the user accepts or rejects them together in the assistant panel (the file is not changed until then)", len(items), filepath.Base(file)), nil
}

// ApplyXMLChange applies an accepted proposal: the file is checked again, copied to
// <its folder>/Backup/<name>-<time>.xml, and only the field's bytes are replaced. It returns
// the backup's path; the proposal is removed.
func ApplyXMLChange(runsDir, id string) (XMLChange, string, error) {
	proposalsMu.Lock()
	list, err := readXMLChanges(runsDir)
	proposalsMu.Unlock()
	if err != nil {
		return XMLChange{}, "", err
	}
	var c *XMLChange
	for i := range list {
		if list[i].ID == id {
			c = &list[i]
		}
	}
	if c == nil {
		return XMLChange{}, "", errors.New("no such proposed change")
	}
	raw, err := os.ReadFile(c.File)
	if err != nil {
		return *c, "", err
	}
	edits, err := checkItems(raw, c.items())
	if err != nil {
		return *c, "", fmt.Errorf("not applied: %w", err)
	}
	out := applyEdits(raw, edits)
	if !bytes.Equal(out[:edits[0].start], raw[:edits[0].start]) {
		return *c, "", errors.New("not applied: the change would touch other bytes")
	}
	dir := filepath.Join(filepath.Dir(c.File), "Backup")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return *c, "", err
	}
	name := strings.TrimSuffix(filepath.Base(c.File), filepath.Ext(c.File))
	backup := filepath.Join(dir, fmt.Sprintf("%s-%s.xml", name, time.Now().Format("20060102-150405")))
	for n := 2; ; n++ {
		if _, err := os.Stat(backup); errors.Is(err, os.ErrNotExist) {
			break
		}
		backup = filepath.Join(dir, fmt.Sprintf("%s-%s-%d.xml", name, time.Now().Format("20060102-150405"), n))
	}
	if err := os.WriteFile(backup, raw, 0o644); err != nil {
		return *c, "", fmt.Errorf("backup: %w", err)
	}
	if err := writeAtomic(c.File, out); err != nil {
		return *c, backup, err
	}
	return *c, backup, RemoveXMLChange(runsDir, id)
}
