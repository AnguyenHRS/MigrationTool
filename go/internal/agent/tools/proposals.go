package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"oxi2ohip/internal/catalogue"
)

// Mapping suggestions (phase 10b): the agent proposes, the user accepts or rejects on the
// Mapping screen. They live in runs/ai/proposals.json, per mapping folder, so the app and a
// local CLI's MCP server (another process) see the same list. A mapping file changes only when
// the user saves it.

// Proposal is one suggested mapping. Fields are in sorted key order.
type Proposal struct {
	At     string `json:"at"` // when it was proposed (RFC 3339)
	Cloud  string `json:"cloud"`
	File   string `json:"file"` // mapping file name with .json
	Reason string `json:"reason"`
	V5     string `json:"v5"`
}

var proposalsMu sync.Mutex // one writer per process; the file is replaced atomically

// ProposalsPath is runs/ai/proposals.json next to the job store.
func ProposalsPath(runsDir string) string { return filepath.Join(runsDir, "ai", "proposals.json") }

func readProposals(runsDir string) (map[string][]Proposal, error) {
	all := map[string][]Proposal{}
	b, err := os.ReadFile(ProposalsPath(runsDir))
	if errors.Is(err, os.ErrNotExist) {
		return all, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &all); err != nil {
		return nil, fmt.Errorf("%s: %w", ProposalsPath(runsDir), err)
	}
	return all, nil
}

func writeProposals(runsDir string, all map[string][]Proposal) error {
	path := ProposalsPath(runsDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".proposals-*.tmp")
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

func folderKey(mappingDir string) string {
	if abs, err := filepath.Abs(mappingDir); err == nil {
		mappingDir = abs
	}
	return strings.ToLower(filepath.Clean(mappingDir))
}

// LoadProposals returns the suggestions for the mapping files of a mapping folder.
func LoadProposals(runsDir, mappingDir string) ([]Proposal, error) {
	proposalsMu.Lock()
	defer proposalsMu.Unlock()
	all, err := readProposals(runsDir)
	if err != nil {
		return nil, err
	}
	out := all[folderKey(mappingDir)]
	if out == nil {
		out = []Proposal{}
	}
	return out, nil
}

// RemoveProposals drops the suggestions for these V5 codes of a mapping file (accepted or
// rejected).
func RemoveProposals(runsDir, mappingDir, file string, v5 []string) error {
	proposalsMu.Lock()
	defer proposalsMu.Unlock()
	all, err := readProposals(runsDir)
	if err != nil {
		return err
	}
	drop := map[string]bool{}
	for _, c := range v5 {
		drop[c] = true
	}
	key := folderKey(mappingDir)
	kept := all[key][:0]
	for _, p := range all[key] {
		if !(p.File == file && drop[p.V5]) {
			kept = append(kept, p)
		}
	}
	if len(kept) == 0 {
		delete(all, key)
	} else {
		all[key] = kept
	}
	return writeProposals(runsDir, all)
}

// proposeMapping stores a suggestion after checking it: the mapping file exists and the OPERA
// Cloud code is in its cloud list (when the catalogue has the list). A newer suggestion for the
// same V5 code replaces the older one.
func proposeMapping(_ context.Context, env Env, in map[string]any) (string, error) {
	file := s(in, "file")
	if !strings.HasSuffix(file, ".json") {
		file += ".json"
	}
	path, err := mappingFile(env, file)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(path); err != nil {
		if strings.TrimSuffix(file, ".json") != "HotelPreferencesPairMapping" {
			return "", fmt.Errorf("there is no mapping file %s in the mapping folder", file)
		}
	}
	v5, cloud := s(in, "v5"), s(in, "cloud")
	if env.CatalogueDir != "" {
		if cat, err := catalogue.Read(env.CatalogueDir); err == nil && cat.KnowsList(file) && !cat.InCloud(file)(cloud) {
			return "", fmt.Errorf("%s is not in the OPERA Cloud list of %s: pick a code from cloud_list", cloud, file)
		}
	}
	p := Proposal{At: time.Now().Format(time.RFC3339), Cloud: cloud, File: file, Reason: s(in, "reason"), V5: v5}
	proposalsMu.Lock()
	defer proposalsMu.Unlock()
	all, err := readProposals(env.RunsDir)
	if err != nil {
		return "", err
	}
	key := folderKey(env.MappingDir)
	list := all[key][:0:0]
	for _, q := range all[key] {
		if !(q.File == file && q.V5 == v5) {
			list = append(list, q)
		}
	}
	all[key] = append(list, p)
	if err := writeProposals(env.RunsDir, all); err != nil {
		return "", err
	}
	return fmt.Sprintf("suggested: %s %s -> %s; the user accepts or rejects it on the Mapping screen (nothing is changed until then)", file, v5, cloud), nil
}
