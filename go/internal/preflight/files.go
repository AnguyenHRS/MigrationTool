package preflight

import (
	"path/filepath"

	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/transform"
)

// File outcomes of a validate, for sorting the export folder before the post (decisions.md
// 2026-10-25): Ready files stay in the folder and are posted; Failed and Ignore files are
// moved into those subfolders, unless the user keeps them for the post.
const (
	FileReady  = "Ready"  // no error: posted
	FileFailed = "Failed" // at least one error of its own (or of another version of the record)
	FileIgnore = "Ignore" // nothing left to migrate: a package or a stay that is over
	// FileUpdate: a record of the file is in OPERA Cloud already and its export changed, with
	// Update changed records = No: not validated, moved to UPDATE for a later batch (phase 19).
	FileUpdate = "Update"
)

// Facts are what the issues alone do not tell: the files with nothing left to migrate and the
// files that hold versions of one record. Paths use forward slashes, as the issues do.
type Facts struct {
	Past    map[string]bool
	Groups  [][]string      // versions of one package or rate, the newest (posted) first
	Changed map[string]bool // set aside, not validated (Update changed records = No)
}

// addPackages notes the package versions and the packages with no detail left after the
// business date (no error, no body), as the post decides it.
func (f *Facts) addPackages(files []oxi.PackageFile, opt transform.PackageOptions) {
	latest, older := oxi.LatestPackages(files)
	f.Groups = append(f.Groups, groups(len(latest), func(i int) (string, string) { return latest[i].Package.Code, latest[i].Path },
		len(older), func(i int) (string, string) { return older[i].Package.Code, older[i].Path })...)
	for _, l := range latest {
		if body, ps := transform.Package(l.Package, opt); body == nil && !transform.HasErrors(ps) {
			f.Past[l.Path] = true
		}
	}
}

// addRates notes the rate versions (a rate is never Ignore: the post still creates it).
func (f *Facts) addRates(files []oxi.RateFile) {
	latest, older := oxi.LatestRates(files)
	f.Groups = append(f.Groups, groups(len(latest), func(i int) (string, string) { return latest[i].Rate.Code, latest[i].Path },
		len(older), func(i int) (string, string) { return older[i].Rate.Code, older[i].Path })...)
}

// groups joins the newest file of each code with its older versions; codes with one version
// need no group.
func groups(nl int, latest func(int) (string, string), no int, older func(int) (string, string)) [][]string {
	byCode := map[string]int{}
	var out [][]string
	for i := range nl {
		code, path := latest(i)
		byCode[code] = len(out)
		out = append(out, []string{path})
	}
	for i := range no {
		code, path := older(i)
		if g, ok := byCode[code]; ok {
			out[g] = append(out[g], path)
		}
	}
	var multi [][]string
	for _, g := range out {
		if len(g) > 1 {
			multi = append(multi, g)
		}
	}
	return multi
}

// VersionField marks the issue VersionNotes adds to a version that is Failed because another
// version of its record has an error.
const VersionField = "version"

// VersionNotes adds, to each version of a record that has no error of its own while another
// version has one, a warning naming that version and its first error. Only the newest version
// of a rate or package is checked (it is the one posted), so an older one is Failed by its
// group without an issue of its own, and "another version has an error" said neither which
// version nor what (VPIRH DISC-AI, 2026-11-26).
func VersionNotes(issues []Issue, facts Facts) []Issue {
	norm := filepath.ToSlash
	first := map[string]Issue{} // file -> its first error
	for _, i := range issues {
		if i.Severity != transform.SeverityError || i.File == "" {
			continue
		}
		if _, ok := first[norm(i.File)]; !ok {
			first[norm(i.File)] = i
		}
	}
	var out []Issue
	for _, g := range facts.Groups {
		var bad Issue
		for _, f := range g {
			if i, ok := first[norm(f)]; ok {
				bad = i
				break
			}
		}
		if bad.File == "" {
			continue
		}
		for _, f := range g {
			if _, ok := first[norm(f)]; ok {
				continue
			}
			role := "an older version, not posted"
			if norm(f) == norm(g[0]) {
				role = "the newest version"
			}
			out = append(out, Issue{Entity: bad.Entity, File: f, SrcID: bad.SrcID, Field: VersionField, Severity: transform.SeverityWarning,
				Problem: role + "; version " + filepath.Base(bad.File) + " of " + bad.Entity + " " + bad.SrcID + " has an error: " + bad.Problem})
		}
	}
	return out
}

// FileOutcomes sorts the validated files: Failed when a file has an error, Ignore when it has
// nothing left to migrate and no error, Ready otherwise. All versions of one record get the
// outcome of the group (Failed if any is, else the newest's), so moving the newest never leaves
// an older version behind to be posted instead. An error that names no file (availability,
// catalogue) cannot be pinned on a file: then nothing is sorted and the result is nil.
func FileOutcomes(files []string, issues []Issue, facts Facts) map[string]string {
	norm := filepath.ToSlash
	out := map[string]string{}
	for _, f := range files {
		out[norm(f)] = FileReady
	}
	failed := map[string]bool{}
	for _, i := range issues {
		if i.Severity != transform.SeverityError {
			continue
		}
		if i.File == "" {
			return nil
		}
		failed[norm(i.File)] = true
	}
	for f := range out {
		switch {
		case facts.Changed[f]:
			out[f] = FileUpdate
		case failed[f]:
			out[f] = FileFailed
		case facts.Past[f]:
			out[f] = FileIgnore
		}
	}
	for _, g := range facts.Groups {
		o := out[norm(g[0])]
		for _, f := range g {
			if out[norm(f)] == FileFailed {
				o = FileFailed
			}
		}
		for _, f := range g {
			if _, ok := out[norm(f)]; ok {
				out[norm(f)] = o
			}
		}
	}
	return out
}
