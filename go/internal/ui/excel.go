package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/cli"
	"oxi2ohip/internal/excelmap"
	"oxi2ohip/internal/mapping"
)

// Mapping Excel exchange (decisions.md 2026-10-24): the Mapping screen writes the mapping files
// into a macro-enabled template for the hotel to fill, and imports the filled workbook back.

// SaveFile opens a save dialog for an Excel workbook (empty result when cancelled).
func (a *App) SaveFile(title, name string) (string, error) {
	if err := a.licensed(); err != nil {
		return "", err
	}
	if a.PickSaveFile == nil {
		return "", errors.New("no file dialog")
	}
	return a.PickSaveFile(title, a.runsDir(), name, "excel")
}

// SaveCSV opens a save dialog for a CSV file (empty result when cancelled), in the folder of
// current when given (phase 24b: the Update missing data template and the lines not sent).
func (a *App) SaveCSV(title, name, current string) (string, error) {
	if err := a.licensed(); err != nil {
		return "", err
	}
	if a.PickSaveFile == nil {
		return "", errors.New("no file dialog")
	}
	dir := a.runsDir()
	if current != "" {
		dir = filepath.Dir(a.abs(current))
	}
	return a.PickSaveFile(title, dir, name, "csv")
}

// OpenFile opens a file dialog (empty result when cancelled): kind "excel" for a mapping
// workbook, "db" for the old tool's data.db.
func (a *App) OpenFile(title, kind string) (string, error) {
	if err := a.licensed(); err != nil {
		return "", err
	}
	if a.PickOpenFile == nil {
		return "", errors.New("no file dialog")
	}
	return a.PickOpenFile(title, a.runsDir(), kind)
}

// CreateMappingTemplate writes the chosen mapping files (names with .json) of the current folder
// into the template at path: each one's V5 codes and what they are mapped to, the export's codes the file does not list yet
// (when exportFolder is set; Mapped to left empty = the same code), its default value and
// Disable, and its cloud list from the catalogue snapshot. Mapped to holds only codes of that
// cloud list (when the block has one). HotelPreferencesToGroupMapping is
// left out: saving the pair file keeps it in step.
func (a *App) CreateMappingTemplate(path string, names []string, exportFolder string, subfolders bool) (string, error) {
	if err := a.licensed(); err != nil {
		return "", err
	}
	if path == "" {
		return "", errors.New("no file chosen")
	}
	if len(names) == 0 {
		return "", errors.New("no mapping file chosen")
	}
	if !strings.EqualFold(filepath.Ext(path), ".xlsm") {
		path += ".xlsm" // the macro needs a macro-enabled workbook
	}
	var exported map[string][]cli.ExportCode
	if exportFolder != "" {
		r, err := a.command(context.Background(), nil, codesArgs(a.abs(exportFolder), subfolders)...)
		if err != nil {
			return "", err
		}
		if r.ExitCode != cli.ExitOK || json.Unmarshal(r.Output, &exported) != nil {
			return "", fmt.Errorf("the export could not be read: %s", lastLine(r.Log))
		}
	}
	files, err := a.MappingFiles()
	if err != nil {
		return "", err
	}
	var cat *catalogue.Catalogue
	if a.paths.Catalogue != "" {
		cat, _ = catalogue.Read(a.abs(a.paths.Catalogue)) // no snapshot: blocks without a cloud list
	}
	var blocks []excelmap.Block
	for _, f := range files {
		name := strings.TrimSuffix(f.Name, ".json")
		if name == mapping.PreferenceToGroupFile || !slices.Contains(names, f.Name) {
			continue
		}
		p, err := a.mappingPath(f.Name)
		if err != nil {
			continue
		}
		d, err := readDoc(p)
		if err != nil {
			return "", fmt.Errorf("%s: %w", f.Name, err)
		}
		b := excelmap.Block{File: name, Default: d.DefaultValue, Disabled: d.MigrateAsIs}
		inCloud := map[string]bool{}
		if cat != nil {
			for _, it := range cat.Items(name) {
				desc := it.Description
				if it.Group != "" && name == mapping.PreferencePairFile {
					desc = it.Group + ": " + desc
				}
				b.Cloud = append(b.Cloud, excelmap.Code{Code: it.Code, Description: desc})
				inCloud[it.Code] = true
			}
		}
		// The Global override's "OPERA Cloud codes" are Y and N; its rows are GROUP|CODE keys.
		if name == mapping.PreferenceGlobalFile {
			b.Cloud = []excelmap.Code{{Code: "Y", Description: "global (all properties)"}, {Code: "N", Description: "this hotel only"}}
			inCloud = map[string]bool{"Y": true, "N": true}
		}
		// The same for the default value: "DEFAULT" (the original tool's placeholder) or any other
		// code not in the list is left empty for the hotel to fill.
		if len(b.Cloud) > 0 && !inCloud[b.Default] {
			b.Default = ""
		}
		listed := map[string]bool{}
		for _, e := range d.Collection {
			// A code that is not in the block's OPERA Cloud list is a generated suggestion (often
			// the V5 code itself), not a real code: Mapped to is left empty so Check mapping shows
			// the row as still to map (TBA), and the hotel picks a code from the list.
			mappedTo := e.Cloud
			if len(b.Cloud) > 0 && !inCloud[mappedTo] {
				mappedTo = ""
			}
			for _, v := range e.V5 {
				if !listed[v] {
					listed[v] = true
					b.Rows = append(b.Rows, excelmap.Row{V5: v, MappedTo: mappedTo})
				}
			}
		}
		for _, c := range exported[f.Name] {
			if !listed[c.Code] {
				listed[c.Code] = true
				b.Rows = append(b.Rows, excelmap.Row{V5: c.Code})
			}
		}
		sort.SliceStable(b.Rows, func(i, j int) bool { return b.Rows[i].V5 < b.Rows[j].V5 })
		blocks = append(blocks, b)
	}
	var buf bytes.Buffer
	meta := excelmap.Meta{MappingFolder: a.paths.Mapping, ExportFolder: exportFolder, Created: time.Now().Format(time.DateOnly)}
	if err := excelmap.Write(&buf, meta, blocks); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// ImportChange is what importing a workbook changes in one mapping file. Fields are in sorted
// key order.
type ImportChange struct {
	Added           int    `json:"added"`   // V5 codes new to the file
	Changed         int    `json:"changed"` // V5 codes now mapped to another OPERA Cloud code
	DefaultChanged  bool   `json:"defaultChanged"`
	DisabledChanged bool   `json:"disabledChanged"`
	File            string `json:"file"`
	Same            int    `json:"same"` // rows that change nothing
}

// ImportResult is the preview (or the outcome) of an import. Fields are in sorted key order.
type ImportResult struct {
	Changes  []ImportChange     `json:"changes"`  // files with something to change
	Files    []string           `json:"files"`    // the mapping files the workbook holds: only these are imported
	Problems []excelmap.Problem `json:"problems"` // cells not imported
	Warnings []excelmap.Problem `json:"warnings"` // imported, but worth a look: List of new codes not in OPERA Cloud
}

// ImportMappingExcel reads a filled template. Only the mapping files the workbook holds are
// touched (a template may hold a few files only). Per mapping file, each row maps its V5 code to
// "Mapped to", or to the OPERA Cloud code of the same name when that is empty; the default value
// and Disable come from their rows; codes the workbook does not list stay as they are. Without
// apply nothing is written (preview); with apply each changed file is saved like an edit (its
// layout kept; the pair file updates HotelPreferencesToGroupMapping). The shared mapping/ folder
// is refused.
func (a *App) ImportMappingExcel(path string, apply bool) (ImportResult, error) {
	if err := a.licensed(); err != nil {
		return ImportResult{}, err
	}
	out := ImportResult{Changes: []ImportChange{}, Files: []string{}, Problems: []excelmap.Problem{}, Warnings: []excelmap.Problem{}}
	if apply && a.isShared() {
		return out, errors.New("the shared mapping/ folder is read-only; make a working copy first")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return out, err
	}
	blocks, problems, err := excelmap.Read(bytes.NewReader(data))
	if err != nil {
		return out, err
	}
	out.Problems = append(out.Problems, problems...)
	files, err := a.MappingFiles()
	if err != nil {
		return out, err
	}
	var cat *catalogue.Catalogue
	if a.paths.Catalogue != "" {
		cat, _ = catalogue.Read(a.abs(a.paths.Catalogue)) // no snapshot: the lists are not checked
	}
	for _, b := range blocks {
		name := b.File + ".json"
		out.Files = append(out.Files, name)
		if w, ok := newCodesWarning(cat, b); ok {
			out.Warnings = append(out.Warnings, w)
		}
		if !slices.ContainsFunc(files, func(f MappingFile) bool { return f.Name == name }) {
			out.Problems = append(out.Problems, excelmap.Problem{File: b.File, Problem: "no mapping file " + name + " in " + a.paths.Mapping + "; block not imported"})
			continue
		}
		p, _ := a.mappingPath(name)
		d, err := readDoc(p)
		if err != nil {
			return out, fmt.Errorf("%s: %w", name, err)
		}
		ch, edited := importBlock(d, b)
		if ch.Added+ch.Changed == 0 && !ch.DefaultChanged && !ch.DisabledChanged {
			continue
		}
		ch.File = name
		out.Changes = append(out.Changes, ch)
		if apply {
			if _, err := a.SaveMapping(name, edited); err != nil {
				return out, fmt.Errorf("%s: %w", name, err)
			}
		}
	}
	return out, nil
}

// newCodesWarning checks a block's "List of new codes" against the saved OPERA Cloud list: the
// hotel may type codes there that OPERA Cloud does not have yet (user, 2026-11-21). A row mapped
// to one would import and then show as Not found, so the import warns, shortly, once per block.
// Nothing is said when the snapshot lacks the block's list (a missing code proves nothing then).
func newCodesWarning(cat *catalogue.Catalogue, b excelmap.Block) (excelmap.Problem, bool) {
	name := b.File + ".json"
	if cat == nil || !cat.KnowsList(name) {
		return excelmap.Problem{}, false
	}
	inCloud := cat.InCloud(name)
	var missing []string
	cellOf := ""
	for _, c := range b.Cloud {
		if !inCloud(c.Code) && !slices.Contains(missing, c.Code) {
			if cellOf == "" {
				cellOf = c.Cell
			}
			missing = append(missing, c.Code)
		}
	}
	if len(missing) == 0 {
		return excelmap.Problem{}, false
	}
	shown := missing
	more := ""
	if len(shown) > 5 {
		shown, more = shown[:5], fmt.Sprintf(" and %d more", len(missing)-5)
	}
	code := "code"
	if len(missing) > 1 {
		code = "codes"
	}
	return excelmap.Problem{Cell: cellOf, File: b.File, Problem: fmt.Sprintf("List of new codes: %d %s not in OPERA Cloud (%s%s)", len(missing), code, strings.Join(shown, ", "), more)}, true
}

// importBlock applies one block to a copy of the file's content and counts what changes.
func importBlock(d *mapping.Doc, b excelmap.Block) (ImportChange, mapping.Doc) {
	edited := mapping.Doc{DefaultValue: b.Default, MigrateAsIs: b.Disabled}
	now := map[string]string{} // V5 code -> its OPERA Cloud code in the file
	for _, e := range d.Collection {
		edited.Collection = append(edited.Collection, mapping.Entry{Cloud: e.Cloud, V5: slices.Clone(e.V5)})
		for _, v := range e.V5 {
			if _, ok := now[v]; !ok {
				now[v] = e.Cloud
			}
		}
	}
	ch := ImportChange{DefaultChanged: b.Default != d.DefaultValue, DisabledChanged: b.Disabled != d.MigrateAsIs}
	for _, r := range b.Rows {
		target := r.MappedTo
		if target == "" {
			target = r.V5 // empty Mapped to: the same code (user decision)
		}
		was, listed := now[r.V5]
		switch {
		case listed && was == target:
			ch.Same++
			continue
		case listed:
			ch.Changed++
		default:
			ch.Added++
		}
		for i := range edited.Collection {
			edited.Collection[i].V5 = slices.DeleteFunc(edited.Collection[i].V5, func(c string) bool { return c == r.V5 })
		}
		at := slices.IndexFunc(edited.Collection, func(e mapping.Entry) bool { return e.Cloud == target })
		if at < 0 {
			edited.Collection = append(edited.Collection, mapping.Entry{Cloud: target})
			at = len(edited.Collection) - 1
		}
		edited.Collection[at].V5 = append(edited.Collection[at].V5, r.V5)
		now[r.V5] = target
	}
	return ch, edited
}

func lastLine(lines []string) string {
	if len(lines) == 0 {
		return "no output"
	}
	return lines[len(lines)-1]
}
