package transform

import (
	"fmt"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/mapping"
)

// Resolver maps V5 codes to cloud codes through the mapping files and the catalogue
// (hard rule 4). It only reads its inputs, so one Resolver can serve every worker.
type Resolver struct {
	Mapping    *mapping.Set
	Catalogue  *catalogue.Catalogue // nil: the same-code rule never applies
	UseDefault bool                 // settings.useDefaultMappingValue
}

// Code resolves one V5 code with the named mapping file ("LanguageMappings"). The error
// wraps mapping.ErrEmptyCode, ErrUnmapped or ErrAmbiguous; the result is never "".
func (r Resolver) Code(file, v5 string) (string, error) {
	f := r.Mapping.File(file)
	if f == nil {
		return "", fmt.Errorf("mapping file %s.json is missing", file)
	}
	var inCloud func(string) bool
	if r.Catalogue != nil {
		inCloud = r.Catalogue.InCloud(file)
	}
	res, err := f.Resolve(v5, inCloud, r.UseDefault)
	if err != nil {
		return "", err
	}
	// A mapped, as-is or default target must exist in the cloud too, or OPERA refuses it at
	// posting (found in 8b: GCORB -> FIX_ME, GCOR and GRPS passed validate on UAT). Checked
	// only when the catalogue holds the file's list.
	if res.Rule != mapping.RuleSameCode && inCloud != nil && r.Catalogue.KnowsList(file) && !inCloud(res.Code) {
		return "", fmt.Errorf("%s: V5 code %q is mapped to %q, which is not in the cloud catalogue: %w", f.Name, v5, res.Code, mapping.ErrUnmapped)
	}
	return res.Code, nil
}

// PreferenceGroups returns the cloud groups the catalogue knows for a preference code, or nil
// when the catalogue has no group information (the reference catalogue has none).
func (r Resolver) PreferenceGroups(code string) []string {
	if r.Catalogue == nil {
		return nil
	}
	return r.Catalogue.PreferenceGroups(code)
}

// inCloud returns the cloud lookup of a mapping file's list, or nil when the catalogue does
// not hold that list (then nothing can be checked).
func (b *builder) inCloud(file string) func(string) bool {
	if b.res.Catalogue == nil || !b.res.Catalogue.KnowsList(file) {
		return nil
	}
	return b.res.Catalogue.InCloud(file)
}
