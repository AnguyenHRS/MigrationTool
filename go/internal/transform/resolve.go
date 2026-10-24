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
	// Seen, when set, is told every V5 code looked up and its mapping file ("LanguageMappings"),
	// so `mapping codes` can list the codes an export uses per file. It does not change a result.
	Seen func(file, v5 string)
}

// Code resolves one V5 code with the named mapping file ("LanguageMappings"). The error
// wraps mapping.ErrEmptyCode, ErrUnmapped or ErrAmbiguous; the result is never "".
func (r Resolver) Code(file, v5 string) (string, error) {
	res, err := r.Resolve(file, v5)
	return res.Code, err
}

// Resolve is Code with the rule that resolved the code (mapped, same code, as is, default),
// for the mapping editor.
func (r Resolver) Resolve(file, v5 string) (mapping.Result, error) {
	if r.Seen != nil && v5 != "" {
		r.Seen(file, v5)
	}
	f := r.Mapping.File(file)
	if f == nil && mapping.Optional[file] {
		f = &mapping.File{Name: file + ".json"} // a folder may lack it: no explicit entries
	}
	if f == nil {
		return mapping.Result{}, fmt.Errorf("mapping file %s.json is missing", file)
	}
	var inCloud func(string) bool
	if r.Catalogue != nil {
		inCloud = r.Catalogue.InCloud(file)
	}
	res, err := f.Resolve(v5, inCloud, r.UseDefault)
	if err != nil {
		return mapping.Result{}, err
	}
	// A mapped, as-is or default target must exist in the cloud too, or OPERA refuses it at
	// posting (found in 8b: GCORB -> FIX_ME, GCOR and GRPS passed validate on UAT). Checked
	// only when the catalogue holds the file's list.
	if res.Rule != mapping.RuleSameCode && inCloud != nil && r.Catalogue.KnowsList(file) && !inCloud(res.Code) {
		return mapping.Result{}, fmt.Errorf("%s: V5 code %q is mapped to %q, which is not in the cloud catalogue: %w", f.Name, v5, res.Code, mapping.ErrUnmapped)
	}
	return res, nil
}

// MembershipLevels returns the levels the catalogue knows for a membership type; known is
// false without a catalogue or without levels per type (then nothing is checked).
func (r Resolver) MembershipLevels(membershipType string) (levels []string, known bool) {
	if r.Catalogue == nil {
		return nil, false
	}
	return r.Catalogue.MembershipLevels(membershipType)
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
