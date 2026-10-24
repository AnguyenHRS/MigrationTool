package tools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"oxi2ohip/internal/agent/mask"
	"oxi2ohip/internal/agent/xmledit"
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
	if mask.IsPersonal(f.Chain, f.Attr) || mask.Text(f.Value) != f.Value {
		return f, fmt.Errorf("%s is personal or card data: the assistant may not change it", path)
	}
	if f.Value != from {
		return f, fmt.Errorf("%s holds %q now, not %q: read the file again (read_xml)", path, f.Value, from)
	}
	if to == from {
		return f, errors.New("the new value is the same as the old one")
	}
	if strings.Contains(to, mask.Masked) || mask.Text(to) != to || strings.Contains(to, "****") {
		return f, errors.New("the new value looks like masked or card data")
	}
	for _, r := range to {
		if r > unicode.MaxASCII || (r < ' ' && r != '\t') {
			return f, errors.New("the new value must be plain ASCII text on one line")
		}
	}
	return f, nil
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
	f, err := checkChange(raw, c.Path, c.From, c.To)
	if err != nil {
		return *c, "", fmt.Errorf("not applied: %w", err)
	}
	out := xmledit.Replace(raw, f, c.To)
	if !bytes.Equal(out[:f.Start], raw[:f.Start]) {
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
