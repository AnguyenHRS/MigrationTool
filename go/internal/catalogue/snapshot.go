package catalogue

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// snapshotFile is the content of <dir>/<list>.json. Keys are in sorted order and items are
// sorted, so a snapshot of the same cloud is byte-identical and diffs are reviewable.
type snapshotFile struct {
	Items  []Item `json:"items"`
	List   string `json:"list"`
	Source string `json:"source"` // SourceCloud or SourceMapping
}

// Write stores every list in dir, one file per list.
func (c *Catalogue) Write(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, name := range ListNames() {
		if c.sources[name] == "" && laterLists[name] {
			continue // read from a snapshot older than the list: still not known
		}
		items := c.lists[name]
		if items == nil {
			items = []Item{}
		}
		b, err := json.MarshalIndent(snapshotFile{Items: items, List: name, Source: c.sources[name]}, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, name+".json"), append(b, '\n'), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// Read loads a snapshot written by Write. Every list must be present: a missing file would
// silently turn valid codes into "missing in the cloud".
// laterLists were added after snapshots were first taken; an older snapshot lacks them until
// the cloud lists are loaded again.
var laterLists = map[string]bool{ListCancellationReasons: true, ListRevenueBucketCodes: true, ListOutOfOrderReasons: true, ListKeywordTypes: true, ListNoteTypesProfile: true, ListRelationshipPairs: true, ListBankAccounts: true, ListNoteTypesBlock: true, ListNoteLocationsReservation: true, ListDiscountReasons: true, ListBlockCancellationReasons: true, ListRatePlansNotOnSale: true}

func Read(dir string) (*Catalogue, error) {
	lists := map[string][]Item{}
	sources := map[string]string{}
	for _, name := range ListNames() {
		path := filepath.Join(dir, name+".json")
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) && laterLists[name] {
			continue // a snapshot taken before the list existed: nothing is checked against it
		}
		if err != nil {
			return nil, fmt.Errorf("catalogue snapshot %s: %w", dir, err)
		}
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		var f snapshotFile
		if err := dec.Decode(&f); err != nil {
			return nil, fmt.Errorf("catalogue snapshot %s: %w", path, err)
		}
		if f.List != name {
			return nil, fmt.Errorf("catalogue snapshot %s: list is %q, want %q", path, f.List, name)
		}
		if f.Source != SourceCloud && f.Source != SourceMapping {
			return nil, fmt.Errorf("catalogue snapshot %s: source is %q, want %q or %q", path, f.Source, SourceCloud, SourceMapping)
		}
		lists[name] = f.Items
		sources[name] = f.Source
	}
	return build(lists, sources), nil
}
