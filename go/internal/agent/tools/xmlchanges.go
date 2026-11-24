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
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"

	"oxi2ohip/internal/agent/mask"
	"oxi2ohip/internal/agent/xmledit"
	"oxi2ohip/internal/fsutil"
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
	// Full: proposed with full XML access (phase 37g): personal fields may change, cards never.
	// Accept checks it again at the same level.
	Full bool `json:"full,omitempty"`
}

// XMLItem is one field change of a bulk proposal.
type XMLItem struct {
	// Op is "set" (default: one field, from -> to), "replace_all" (every field the path matches
	// that holds from), "remove" (the element at path), "add" (XML is inserted as the last
	// content of the element at path) or "replace" (the whole element at path, "/" for the
	// root, becomes XML; phase 37g).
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
func checkItems(raw []byte, items []XMLItem, full bool) ([]edit, error) {
	if len(items) == 0 || len(items) > maxXMLItems {
		return nil, fmt.Errorf("a proposal holds 1 to %d changes", maxXMLItems)
	}
	var edits []edit
	for i, it := range items {
		es, err := itemEdits(raw, it, full)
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

func itemEdits(raw []byte, it XMLItem, full bool) ([]edit, error) {
	switch it.Op {
	case "", "set":
		f, err := checkChange(raw, it.Path, it.From, it.To, full)
		if err != nil {
			return nil, err
		}
		repl, err := encodeLike(raw, xmledit.Escape(it.To))
		if err != nil {
			return nil, err
		}
		return []edit{{f.Start, f.End, repl, it.Path}}, nil
	case "replace_all":
		return replaceAllEdits(raw, it, full)
	case "replace":
		return replaceEdits(raw, it, full)
	case "remove":
		e, err := xmledit.LocateElement(raw, it.Path)
		if err != nil {
			return nil, err
		}
		if len(e.Chain) < 2 {
			return nil, errors.New("the root element cannot be removed")
		}
		if err := checkFragment(e.Chain[:len(e.Chain)-1], raw[e.Start:e.End], full); err != nil {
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
		if err := checkText(snippet, full); err != nil {
			return nil, fmt.Errorf("xml: %w", err)
		}
		if err := checkFragment(e.Chain, []byte(snippet), full); err != nil {
			return nil, fmt.Errorf("xml: %w", err)
		}
		if len(mask.Placeholders([]byte(snippet))) > 0 {
			return nil, errors.New("xml: a card placeholder can only be used by replace, where the card already is")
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
		b, err := encodeLike(raw, []byte(repl))
		if err != nil {
			return nil, err
		}
		return []edit{{at, at, b, it.Path}}, nil
	}
	return nil, fmt.Errorf("unknown op %q (set, replace_all, remove, add, replace)", it.Op)
}

// maxReplace caps the XML of one replace (bytes): a whole export file fits.
const maxReplace = 16 << 20

// replaceEdits turns a replace item into one edit: the whole element at path ("/" or the root's
// name for the whole document) becomes the new XML. Every card block inside the old element must
// come back as its placeholder (read_xml shows them so), exactly once; the app puts the original
// bytes back, so card data is never written from the assistant's text.
func replaceEdits(raw []byte, it XMLItem, full bool) ([]edit, error) {
	root, err := xmledit.LocateRoot(raw)
	if err != nil {
		return nil, err
	}
	e := root
	if p := strings.Trim(strings.TrimSpace(it.Path), "/"); p != "" && p != root.Chain[0] {
		if e, err = xmledit.LocateElement(raw, it.Path); err != nil {
			return nil, err
		}
	}
	snippet := strings.TrimSpace(it.XML)
	if snippet == "" || len(snippet) > maxReplace {
		return nil, fmt.Errorf("xml must be 1 to %d bytes", maxReplace)
	}
	if err := checkText(snippet, full); err != nil {
		return nil, fmt.Errorf("xml: %w", err)
	}
	parent := e.Chain[:len(e.Chain)-1]
	// The old element may hold card blocks (they come back below); anything else in it must be
	// changeable at this access level.
	if err := checkFragment(parent, withoutCards(raw[e.Start:e.End]), full); err != nil {
		return nil, fmt.Errorf("%s: %w", it.Path, err)
	}
	if err := checkFragment(parent, []byte(snippet), full); err != nil {
		return nil, fmt.Errorf("xml: %w", err)
	}
	// The card blocks of the whole file, numbered as read_xml numbers them.
	view, toRaw := xmledit.View(raw)
	spans, err := mask.CardBlocks(view)
	if err != nil {
		return nil, err
	}
	var blocks [][]byte
	want := map[int]bool{}
	for i, sp := range spans {
		s, en := toRaw(sp.Start), toRaw(sp.End)
		blocks = append(blocks, raw[s:en])
		if s >= e.Start && en <= e.End {
			want[i+1] = true
		}
	}
	seen := map[int]bool{}
	for _, n := range mask.Placeholders([]byte(snippet)) {
		if !want[n] {
			return nil, fmt.Errorf("xml: card placeholder %d is not inside %s", n, it.Path)
		}
		if seen[n] {
			return nil, fmt.Errorf("xml: card placeholder %d is used twice", n)
		}
		seen[n] = true
	}
	for n := range want {
		if !seen[n] {
			return nil, fmt.Errorf("xml: card placeholder %d is missing: card data cannot be removed or changed", n)
		}
	}
	repl, err := encodeLike(raw, []byte(snippet))
	if err != nil {
		return nil, err
	}
	return []edit{{e.Start, e.End, mask.ReplacePlaceholders(repl, blocks), it.Path}}, nil
}

// withoutCards is an element's bytes with its card blocks taken out (they are checked apart).
func withoutCards(b []byte) []byte {
	view, toRaw := xmledit.View(b)
	spans, err := mask.CardBlocks(view)
	if err != nil {
		return b // checkFragment reports the bad XML
	}
	out := make([]byte, 0, len(b))
	at := 0
	for _, sp := range spans {
		out = append(out, b[at:toRaw(sp.Start)]...)
		at = toRaw(sp.End)
	}
	return append(out, b[at:]...)
}

// encodeLike encodes new text for the file: a file that holds Windows-1252 bytes gets
// Windows-1252 (as asUTF8 reads it), a UTF-8 file the text as it is.
func encodeLike(raw, b []byte) ([]byte, error) {
	if utf8.Valid(raw) {
		return b, nil
	}
	out, err := charmap.Windows1252.NewEncoder().Bytes(b)
	if err != nil {
		return nil, errors.New("the new text has characters this file's encoding (Windows-1252) cannot hold")
	}
	return out, nil
}

// replaceAllEdits changes every field the path matches that holds From; fields it matches with
// another value are left alone. At least one field must change.
func replaceAllEdits(raw []byte, it XMLItem, full bool) ([]edit, error) {
	fields, err := xmledit.LocateAll(raw, it.Path)
	if err != nil {
		return nil, err
	}
	var out []edit
	for _, f := range fields {
		if f.Value != it.From {
			continue
		}
		if err := checkField(f, it.Path, it.From, it.To, full); err != nil {
			return nil, err
		}
		repl, err := encodeLike(raw, xmledit.Escape(it.To))
		if err != nil {
			return nil, err
		}
		out = append(out, edit{f.Start, f.End, repl, it.Path})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s: no field holds %q", it.Path, it.From)
	}
	return out, nil
}

// checkText refuses new XML that looks masked or like card data, and (without full access)
// text that is not plain ASCII or holds an e-mail address.
func checkText(to string, full bool) error {
	if strings.Contains(to, mask.Masked) || mask.Cards(to) != to || strings.Contains(to, "****") {
		return errors.New("looks like masked or card data")
	}
	if !full && mask.Text(to) != to {
		return errors.New("looks like masked or card data")
	}
	for _, r := range to {
		if r == unicode.ReplacementChar || (r < ' ' && r != '\t' && r != '\n' && r != '\r') {
			return errors.New("holds control or broken characters")
		}
		if !full && r > unicode.MaxASCII {
			return errors.New("must be plain ASCII text")
		}
	}
	return nil
}

// checkFragment refuses an XML fragment (inserted or removed) that holds any personal or card
// element, attribute or text anywhere inside. parent is the chain of the element it sits in.
func checkFragment(parent []string, frag []byte, full bool) error {
	// Without full access nothing personal; with it (phase 37g) nothing that is card data.
	forbidden, hide, what := mask.IsPersonal, mask.Text, "personal or card data"
	if full {
		forbidden, hide, what = mask.IsCard, mask.Cards, "card data"
	}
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
			if forbidden(chain, "") {
				return fmt.Errorf("%s is %s: the assistant may not add or remove it", strings.Join(chain, "/"), what)
			}
			for _, a := range t.Attr {
				if forbidden(chain, a.Name.Local) || hide(a.Value) != a.Value {
					return fmt.Errorf("@%s of %s is %s", a.Name.Local, t.Name.Local, what)
				}
			}
		case xml.EndElement:
			chain = chain[:len(chain)-1]
		case xml.CharData:
			if hide(string(t)) != string(t) {
				if full {
					return errors.New("text that looks like a card number")
				}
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
	return fsutil.WriteAtomic(path, b, 0o644)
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
func checkChange(raw []byte, path, from, to string, full bool) (xmledit.Field, error) {
	f, err := xmledit.Locate(raw, path)
	if err != nil {
		return f, err
	}
	return f, checkField(f, path, from, to, full)
}

// checkField checks one field change. Without full access a personal or card field is refused;
// with it only a card field (phase 37g). The new value is never masked or card data.
func checkField(f xmledit.Field, path, from, to string, full bool) error {
	if full {
		if mask.IsCard(f.Chain, f.Attr) || mask.Cards(f.Value) != f.Value {
			return fmt.Errorf("%s is card data: the assistant may not change it", path)
		}
	} else if mask.IsPersonal(f.Chain, f.Attr) || mask.Text(f.Value) != f.Value {
		return fmt.Errorf("%s is personal or card data: the assistant may not change it", path)
	}
	if f.Value != from {
		return fmt.Errorf("%s holds %q now, not %q: read the file again (read_xml)", path, f.Value, from)
	}
	if to == from {
		return errors.New("the new value is the same as the old one")
	}
	if strings.Contains(to, mask.Masked) || mask.Cards(to) != to || strings.Contains(to, "****") {
		return errors.New("the new value looks like masked or card data")
	}
	if !full && mask.Text(to) != to {
		return errors.New("the new value looks like masked or card data")
	}
	for _, r := range to {
		if r == unicode.ReplacementChar || (r < ' ' && r != '\t') || (!full && r > unicode.MaxASCII) {
			if full {
				return errors.New("the new value must be text on one line")
			}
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
	if _, err := checkChange(raw, path, from, to, env.XMLFullAccess); err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(strings.ToLower(file) + "\x00" + path))
	c := XMLChange{At: time.Now().Format(time.RFC3339), File: file, From: from, ID: hex.EncodeToString(sum[:6]), Path: path, Reason: s(in, "reason"), To: to, Full: env.XMLFullAccess}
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
	if err := proposeItems(env, file, raw, items, s(in, "reason")); err != nil {
		return "", err
	}
	return fmt.Sprintf("proposed: %d changes to %s; the user accepts or rejects them together in the assistant panel (the file is not changed until then)", len(items), filepath.Base(file)), nil
}

// proposeItems checks a bulk proposal for one file at the conversation's access level and saves
// it (a proposal with the same changes replaces the older one).
func proposeItems(env Env, file string, raw []byte, items []XMLItem, reason string) error {
	if _, err := checkItems(raw, items, env.XMLFullAccess); err != nil {
		return err
	}
	h := sha256.New()
	h.Write([]byte(strings.ToLower(file)))
	for _, it := range items {
		h.Write([]byte("\x00" + it.Op + "\x00" + it.Path + "\x00" + it.From))
	}
	c := XMLChange{At: time.Now().Format(time.RFC3339), File: file, ID: hex.EncodeToString(h.Sum(nil)[:6]), Reason: reason, Items: items, Full: env.XMLFullAccess}
	proposalsMu.Lock()
	defer proposalsMu.Unlock()
	cur, err := readXMLChanges(env.RunsDir)
	if err != nil {
		return err
	}
	kept := cur[:0]
	for _, q := range cur {
		if q.ID != c.ID {
			kept = append(kept, q)
		}
	}
	return writeXMLChanges(env.RunsDir, append(kept, c))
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
	backup, err := ApplyItems(c.File, c.items(), c.Full)
	if err != nil {
		return *c, backup, err
	}
	return *c, backup, RemoveXMLChange(runsDir, id)
}

// ApplyItems checks changes to one file again, copies the file to
// <its folder>/Backup/<name>-<time>.xml and replaces only the changed bytes. It returns the
// backup's path. full is the access level the changes were made at (the CLI's e-mail fix passes
// true: the user runs it on their own PC).
func ApplyItems(file string, items []XMLItem, full bool) (string, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	edits, err := checkItems(raw, items, full)
	if err != nil {
		return "", fmt.Errorf("not applied: %w", err)
	}
	out := applyEdits(raw, edits)
	if !bytes.Equal(out[:edits[0].start], raw[:edits[0].start]) {
		return "", errors.New("not applied: the change would touch other bytes")
	}
	dir := filepath.Join(filepath.Dir(file), "Backup")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
	backup := filepath.Join(dir, fmt.Sprintf("%s-%s.xml", name, time.Now().Format("20060102-150405")))
	for n := 2; ; n++ {
		if _, err := os.Stat(backup); errors.Is(err, os.ErrNotExist) {
			break
		}
		backup = filepath.Join(dir, fmt.Sprintf("%s-%s-%d.xml", name, time.Now().Format("20060102-150405"), n))
	}
	if err := os.WriteFile(backup, raw, 0o644); err != nil {
		return "", fmt.Errorf("backup: %w", err)
	}
	if err := writeAtomic(file, out); err != nil {
		return backup, err
	}
	return backup, nil
}
