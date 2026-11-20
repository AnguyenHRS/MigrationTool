package catalogue

import (
	"sort"
	"strings"

	"oxi2ohip/internal/mapping"
)

// CheckMapping is the online `mapping check`: the offline problems plus every cloud code that
// has V5 codes mapped to it but is not in the file's cloud list, and (when defaults are
// allowed) a defaultValue missing in the cloud. Files without a cloud list are returned in
// unchecked, for the caller to mention.
func CheckMapping(set *mapping.Set, cat *Catalogue, useDefault bool) (problems []mapping.Problem, unchecked []string) {
	problems = mapping.CheckOffline(set, useDefault)
	for name, f := range set.Files {
		list, bound := Bindings[name]
		if !bound || list == "" {
			unchecked = append(unchecked, f.Name)
			continue
		}
		for cloud, v5s := range f.Collection {
			if mapping.OnlyExcluded(name, v5s) {
				continue // a row for codes left out on purpose (phase 29f) is never a problem
			}
			if strings.TrimSpace(cloud) != "" && len(v5s) > 0 && !cat.Has(list, cloud) {
				problems = append(problems, mapping.Problem{File: f.Name, Code: cloud, Problem: "cloud code not in the cloud list " + list, Severity: mapping.SeverityError})
			}
		}
		if dv := strings.TrimSpace(f.DefaultValue); useDefault && !f.MigrateAsIs && dv != "" && !cat.Has(list, dv) {
			problems = append(problems, mapping.Problem{File: f.Name, Code: dv, Problem: "defaultValue not in the cloud list " + list, Severity: mapping.SeverityError})
		}
	}
	mapping.SortProblems(problems)
	sort.Strings(unchecked)
	return problems, unchecked
}

// Coverage is how many of a mapping file's cloud codes exist in its bound list. The original
// tool filled the keys from the cloud, so a correct binding covers nearly all of them.
type Coverage struct {
	File  string `json:"file"`
	Found int    `json:"found"`
	Keys  int    `json:"keys"`
	List  string `json:"list"`
}

// MappingCoverage computes Coverage for every bound mapping file, sorted by file.
func MappingCoverage(set *mapping.Set, cat *Catalogue) []Coverage {
	var out []Coverage
	for name, f := range set.Files {
		list := Bindings[name]
		if list == "" {
			continue
		}
		cv := Coverage{File: f.Name, List: list, Keys: len(f.Collection)}
		for cloud := range f.Collection {
			if cat.Has(list, cloud) {
				cv.Found++
			}
		}
		out = append(out, cv)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].File < out[j].File })
	return out
}
