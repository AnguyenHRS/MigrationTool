package mapping

import (
	"fmt"
	"sort"
	"strings"
)

// CheckOffline lists the problems that need no cloud catalogue: files that did not load,
// empty codes, a V5 code under several cloud codes, a V5 code twice in one list, empty
// files and (when defaults are allowed) a defaultValue that is not a cloud code of its file.
// The result is sorted by file, code, problem.
func CheckOffline(set *Set, useDefault bool) []Problem {
	out := append([]Problem(nil), set.Problems...)
	for _, f := range set.Files {
		out = append(out, checkFile(f, useDefault)...)
	}
	SortProblems(out)
	return out
}

// SortProblems orders problems by file, code, problem (the CLI's stable output order).
func SortProblems(ps []Problem) {
	sort.Slice(ps, func(i, j int) bool {
		a, b := ps[i], ps[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Code != b.Code {
			return a.Code < b.Code
		}
		return a.Problem < b.Problem
	})
}

func checkFile(f *File, useDefault bool) []Problem {
	var out []Problem
	add := func(code, format string, args ...any) {
		out = append(out, Problem{File: f.Name, Code: code, Problem: fmt.Sprintf(format, args...), Severity: SeverityError})
	}

	if len(f.Collection) == 0 {
		// A warning: its codes go by the same code in the cloud or the default value, and
		// validate reports any that then goes nowhere.
		out = append(out, Problem{File: f.Name, Problem: "empty mapping: no cloud codes and no V5 codes", Severity: SeverityWarning})
	}
	for cloud, v5s := range f.Collection {
		if strings.TrimSpace(cloud) == "" {
			add("", "empty cloud code in collection")
		}
		seen := map[string]bool{}
		for _, v5 := range v5s {
			v5 = strings.TrimSpace(v5)
			switch {
			case v5 == "":
				add("", "empty V5 code under cloud code %q", cloud)
			case seen[v5]:
				add(v5, "V5 code listed twice under cloud code %q", cloud)
			}
			seen[v5] = true
		}
	}
	for v5, clouds := range f.byV5 {
		if len(clouds) > 1 {
			add(v5, "V5 code under several cloud codes: %s", strings.Join(clouds, ", "))
		}
	}
	if useDefault && !f.MigrateAsIs {
		dv := strings.TrimSpace(f.DefaultValue)
		if _, ok := f.Collection[dv]; dv == "" {
			add("", "defaultValue is empty but useDefaultMappingValue is on")
		} else if !ok {
			add(dv, "defaultValue is not a cloud code of this file")
		}
	}
	return out
}
