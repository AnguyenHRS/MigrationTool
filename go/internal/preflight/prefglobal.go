package preflight

import (
	"sort"
	"strings"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// preferenceGlobalIssues are the checks of the preferences' Global flags that no single
// profile shows (decisions.md 2026-11-23): cloud lists loaded before the flags were read (every
// preference would go as not global; said once, not per preference), and keys of
// HotelPreferencesGlobalMapping that are no OPERA Cloud preference or not under Y or N.
func preferenceGlobalIssues(profiles []*oxi.Profile, opt transform.ProfileOptions) []Issue {
	cat := opt.Resolver.Catalogue
	if cat == nil || cat.Len(catalogue.ListPreferences) == 0 {
		return nil // no preference list to check against
	}
	var out []Issue
	hasPrefs := false
	for _, p := range profiles {
		if len(p.SpecialRequests)+len(p.ResortSpecialRequests) > 0 {
			hasPrefs = true
			break
		}
	}
	// A list built from the mapping files (catalogue from-mapping) never has flags: nothing to reload.
	if hasPrefs && !cat.PreferenceGlobalsLoaded() && cat.Source(catalogue.ListPreferences) == catalogue.SourceCloud {
		out = append(out, Issue{Entity: store.EntityProfile, Field: "SpecialRequests", Severity: transform.SeverityWarning,
			Problem: "the cloud lists hold no preference Global flags (loaded before this version): every preference is sent as not global, and OPERA Cloud does not show a global one; load the cloud lists again"})
	}
	f := opt.Resolver.Mapping.File(mapping.PreferenceGlobalFile)
	if f == nil {
		return out
	}
	values := make([]string, 0, len(f.Collection))
	for v := range f.Collection {
		values = append(values, v)
	}
	sort.Strings(values)
	for _, v := range values {
		for _, key := range f.Collection[v] {
			key = strings.TrimSpace(key)
			switch {
			case key == "":
			case v != "Y" && v != "N":
				out = append(out, Issue{Entity: store.EntityProfile, File: f.Name, Code: key, Severity: transform.SeverityError,
					Problem: key + " is under " + v + ", want Y or N"})
			case !cat.Has(catalogue.ListPreferencePairs, key):
				out = append(out, Issue{Entity: store.EntityProfile, File: f.Name, Code: key, Severity: transform.SeverityWarning,
					Problem: key + " is not an OPERA Cloud preference (GROUP|CODE); the entry is never used"})
			}
		}
	}
	return out
}
