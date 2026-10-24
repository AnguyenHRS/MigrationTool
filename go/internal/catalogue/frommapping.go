package catalogue

import (
	"fmt"
	"sort"

	"oxi2ohip/internal/mapping"
)

// FromMapping builds a reference catalogue for offline work and the golden tests
// (docs/decisions.md, phase 3b option c). The original tool filled each mapping file's
// cloud codes from the property's cloud, so the keys of the files bound to a list are that
// property's list. Lists no mapping file is bound to (reservation statuses, payment types)
// are copied from base, a snapshot of a real cloud. Lists built here are marked
// SourceMapping and have no descriptions; preference codes have no group (the files only
// say which groups exist).
func FromMapping(set *mapping.Set, base *Catalogue) (*Catalogue, error) {
	filesOf := map[string][]string{}
	for file, list := range Bindings {
		if list != "" {
			filesOf[list] = append(filesOf[list], file)
		}
	}
	lists := map[string][]Item{}
	sources := map[string]string{}
	for _, name := range ListNames() {
		files := filesOf[name]
		if len(files) == 0 {
			lists[name] = append([]Item(nil), base.lists[name]...)
			sources[name] = base.sources[name]
			continue
		}
		sort.Strings(files)
		items := []Item{}
		for _, file := range files {
			f := set.File(file)
			if f == nil && mapping.Optional[file] {
				continue // a folder may lack it
			}
			if f == nil {
				return nil, fmt.Errorf("catalogue from mapping: %s.json missing or not loadable", file)
			}
			for cloud := range f.Collection {
				if cloud != "" {
					items = append(items, Item{Code: cloud})
				}
			}
		}
		lists[name] = items
		sources[name] = SourceMapping
	}
	return build(lists, sources), nil
}
