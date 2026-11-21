// Package excelmap writes the mapping files into an Excel template for a hotel to fill, and
// reads the filled workbook back (decisions.md 2026-10-24). The layout follows "HRS Migration
// Mappings Aug 2025": one sheet, one block of columns per mapping file, side by side:
//
//	row 6   title: the mapping file name (without .json)
//	row 7   Default value  -> its value under "Mapped to"
//	row 8   Disable        -> Y under "Mapped to" (migrateAsIs)
//	row 10  Old Code | Description | Mapped to | Status | List of new codes | Description
//	row 11+ one V5 code per row; the cloud list runs down the last two columns
//
// The workbook is macro-enabled: the Check mapping button runs CheckMapping.bas (embedded as
// vbaProject.bin, built with build-vba.ps1), which fills the Status column.
package excelmap

import (
	_ "embed"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/xuri/excelize/v2"
)

//go:embed vbaProject.bin
var vbaProject []byte

// Sheet is the template's only sheet; the macro looks it up by this name.
const Sheet = "Mapping"

const (
	titleRow   = 6
	defaultRow = 7
	disableRow = 8
	headerRow  = 10
	firstRow   = 11
	firstCol   = 2 // column B; column A holds the instructions
	blockWidth = 6
	stride     = blockWidth + 1 // one empty column between blocks
)

var header = []string{"Old Code", "Description", "Mapped to", "Status", "List of new codes", "Description"}

// Block is one mapping file in the workbook.
type Block struct {
	File     string // mapping file name without .json
	Default  string // defaultValue
	Disabled bool   // migrateAsIs
	Rows     []Row
	Cloud    []Code // the file's cloud list (empty: no catalogue snapshot)
}

// Row is one V5 code and what it is mapped to ("" in the workbook: the same code on import).
type Row struct {
	V5          string
	Description string
	MappedTo    string
}

// Code is one code of a cloud list.
type Code struct {
	Code        string
	Description string
	Cell        string // where Read found it ("" when written)
}

// Problem is a cell the import cannot use. Fields are in sorted key order.
type Problem struct {
	Cell    string `json:"cell"`
	File    string `json:"file"`
	Problem string `json:"problem"`
}

// Meta is what the template says about where it came from.
type Meta struct {
	MappingFolder string
	ExportFolder  string // "" when no export was loaded
	Created       string // YYYY-MM-DD
}

func cell(col, row int) string {
	name, _ := excelize.CoordinatesToCellName(col, row)
	return name
}

// Write builds the macro-enabled template (.xlsm) and writes it to w.
func Write(w io.Writer, meta Meta, blocks []Block) error {
	f := excelize.NewFile()
	defer f.Close()
	if err := f.SetSheetName("Sheet1", Sheet); err != nil {
		return err
	}
	// The embedded VBA project was saved with Excel's default code names; the workbook must use
	// the same ones or Excel drops the macro.
	codeName := "ThisWorkbook"
	if err := f.SetWorkbookProps(&excelize.WorkbookPropsOptions{CodeName: &codeName}); err != nil {
		return err
	}
	sheetCode := "Sheet1"
	if err := f.SetSheetProps(Sheet, &excelize.SheetPropsOptions{CodeName: &sheetCode}); err != nil {
		return err
	}
	if err := f.AddVBAProject(vbaProject); err != nil {
		return err
	}
	st, err := newStyles(f)
	if err != nil {
		return err
	}

	export := "none loaded (only the codes already in the mapping files are listed)"
	if meta.ExportFolder != "" {
		export = meta.ExportFolder
	}
	intro := [][2]string{
		{"A1", "oxi2ohip mapping template"},
		{"A2", fmt.Sprintf("Mapping folder: %s   |   V5 export: %s   |   created %s", meta.MappingFolder, export, meta.Created)},
		{"A3", "Step 1: for each V5 code (Old Code), fill \"Mapped to\" with a code of the \"List of new codes\". Empty = the OPERA Cloud code of the same name."},
		{"A4", "Step 2: enable macros and click Check mapping: Mapped / checked = fine, Not found / TBA = still to map."},
		{"A5", "Step 3: in oxi2ohip, Mapping > Import mapping Excel. Do not rename the block titles (row 6) or move the headers (row 10)."},
	}
	for _, t := range intro {
		if err := f.SetCellStr(Sheet, t[0], t[1]); err != nil {
			return err
		}
	}
	if err := f.SetCellStyle(Sheet, "A1", "A1", st.title); err != nil {
		return err
	}
	if err := f.AddFormControl(Sheet, excelize.FormControl{
		Cell: "M1", Type: excelize.FormControlButton, Macro: "CheckMapping", Text: "Check mapping", Width: 140, Height: 30,
	}); err != nil {
		return err
	}

	for i, b := range blocks {
		if err := writeBlock(f, st, firstCol+i*stride, b); err != nil {
			return fmt.Errorf("%s: %w", b.File, err)
		}
	}
	if err := f.SetPanes(Sheet, &excelize.Panes{Freeze: true, YSplit: headerRow, TopLeftCell: cell(1, firstRow), ActivePane: "bottomLeft"}); err != nil {
		return err
	}
	f.Path = "template.xlsm" // the extension makes WriteTo store the macro-enabled content type
	_, err = f.WriteTo(w)
	return err
}

type styles struct{ title, block, label, v5, oc, status, text int }

func newStyles(f *excelize.File) (styles, error) {
	var s styles
	var err error
	mk := func(st *excelize.Style) int {
		if err != nil {
			return 0
		}
		var id int
		id, err = f.NewStyle(st)
		return id
	}
	text := "@" // codes stay text: Excel must not turn 0001 or 1E5 into numbers
	fill := func(c string) excelize.Fill { return excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{c}} }
	border := []excelize.Border{{Type: "left", Color: "BFBFBF", Style: 1}, {Type: "right", Color: "BFBFBF", Style: 1}, {Type: "top", Color: "BFBFBF", Style: 1}, {Type: "bottom", Color: "BFBFBF", Style: 1}}
	s.title = mk(&excelize.Style{Font: &excelize.Font{Bold: true, Size: 14}})
	s.block = mk(&excelize.Style{Font: &excelize.Font{Bold: true, Color: "FFFFFF"}, Fill: fill("1D47A8")})
	s.label = mk(&excelize.Style{Font: &excelize.Font{Italic: true, Color: "595959"}, CustomNumFmt: &text})
	s.v5 = mk(&excelize.Style{Font: &excelize.Font{Bold: true, Color: "6B5300"}, Fill: fill("FFF3C4"), Border: border})
	s.oc = mk(&excelize.Style{Font: &excelize.Font{Bold: true, Color: "1D47A8"}, Fill: fill("E3ECFF"), Border: border})
	s.status = mk(&excelize.Style{Font: &excelize.Font{Bold: true}, Fill: fill("EDEDED"), Border: border})
	s.text = mk(&excelize.Style{CustomNumFmt: &text})
	return s, err
}

func writeBlock(f *excelize.File, st styles, c int, b Block) error {
	set := func(col, row int, v string) error { return f.SetCellStr(Sheet, cell(col, row), v) }
	title := b.File
	if len(b.Cloud) == 0 {
		title += "   (no list of new codes: load the cloud lists first)"
	}
	if err := set(c, titleRow, title); err != nil {
		return err
	}
	if err := f.SetCellStyle(Sheet, cell(c, titleRow), cell(c+blockWidth-1, titleRow), st.block); err != nil {
		return err
	}
	disabled := ""
	if b.Disabled {
		disabled = "Y"
	}
	for _, v := range []struct {
		row          int
		label, value string
	}{{defaultRow, "Default value", b.Default}, {disableRow, "Disable", disabled}} {
		if err := set(c, v.row, v.label); err != nil {
			return err
		}
		if err := set(c+2, v.row, v.value); err != nil {
			return err
		}
		if err := f.SetCellStyle(Sheet, cell(c, v.row), cell(c+1, v.row), st.label); err != nil {
			return err
		}
	}
	for i, h := range header {
		if err := set(c+i, headerRow, h); err != nil {
			return err
		}
	}
	for _, span := range [][3]int{{c, c + 1, st.v5}, {c + 2, c + 2, st.oc}, {c + 3, c + 3, st.status}, {c + 4, c + 5, st.oc}} {
		if err := f.SetCellStyle(Sheet, cell(span[0], headerRow), cell(span[1], headerRow), span[2]); err != nil {
			return err
		}
	}
	last := firstRow + max(len(b.Rows), len(b.Cloud)) + 200 // room for codes the hotel adds
	if err := f.SetCellStyle(Sheet, cell(c, defaultRow), cell(c+blockWidth-1, last), st.text); err != nil {
		return err
	}
	for i, r := range b.Rows {
		for k, v := range []string{r.V5, r.Description, r.MappedTo} {
			if err := set(c+k, firstRow+i, v); err != nil {
				return err
			}
		}
	}
	for i, code := range b.Cloud {
		if err := set(c+4, firstRow+i, code.Code); err != nil {
			return err
		}
		if err := set(c+5, firstRow+i, code.Description); err != nil {
			return err
		}
	}
	if len(b.Cloud) > 0 {
		// Mapped to (and the default value) pick from the block's list of new codes. A warning,
		// not a stop: a code the hotel is still creating in OPERA Cloud can be typed in, and Check
		// mapping marks it Not found.
		dv := excelize.NewDataValidation(true)
		dv.SetSqref(cell(c+2, defaultRow))
		dv.SetSqref(cell(c+2, firstRow) + ":" + cell(c+2, last))
		abs := func(col, row int) string {
			n, _ := excelize.ColumnNumberToName(col)
			return fmt.Sprintf("$%s$%d", n, row)
		}
		dv.SetSqrefDropList(abs(c+4, firstRow) + ":" + abs(c+4, firstRow+len(b.Cloud)-1))
		dv.SetError(excelize.DataValidationErrorStyleWarning, "Not in the list of new codes", "This code is not in the OPERA Cloud list of this block. Keep it only if it will be created in OPERA Cloud.")
		if err := f.AddDataValidation(Sheet, dv); err != nil {
			return err
		}
	}
	widths := []float64{16, 22, 16, 11, 18, 28}
	for i, wd := range widths {
		col, _ := excelize.ColumnNumberToName(c + i)
		if err := f.SetColWidth(Sheet, col, col, wd); err != nil {
			return err
		}
	}
	gap, _ := excelize.ColumnNumberToName(c + blockWidth)
	return f.SetColWidth(Sheet, gap, gap, 3)
}

// target is the OPERA Cloud code a row sends its V5 code to: Mapped to, or the same code.
func target(r Row) string {
	if r.MappedTo == "" {
		return r.V5
	}
	return r.MappedTo
}

// Read reads a filled template: every block with an "Old Code" header in row 10. The block's
// file name is its title up to the first blank (Write adds a note after it). Problems are cells
// the import cannot use; the caller checks the file names against its mapping folder.
func Read(r io.Reader) ([]Block, []Problem, error) {
	f, err := excelize.OpenReader(r)
	if err != nil {
		return nil, nil, fmt.Errorf("not an Excel workbook: %w", err)
	}
	defer f.Close()
	sheet := Sheet
	if idx, _ := f.GetSheetIndex(Sheet); idx < 0 {
		sheet = f.GetSheetName(0)
	}
	rows, err := f.GetRows(sheet, excelize.Options{RawCellValue: true})
	if err != nil {
		return nil, nil, err
	}
	at := func(row, col int) string { // 1-based, as the layout constants
		if row-1 >= len(rows) || col-1 >= len(rows[row-1]) {
			return ""
		}
		return strings.TrimSpace(rows[row-1][col-1])
	}
	var blocks []Block
	var problems []Problem
	if headerRow > len(rows) {
		return nil, nil, fmt.Errorf("sheet %s has no header row %d: not an oxi2ohip mapping template", sheet, headerRow)
	}
	for c := 1; c <= len(rows[headerRow-1]); c++ {
		if at(headerRow, c) != header[0] {
			continue
		}
		name, _, _ := strings.Cut(at(titleRow, c), " ")
		name = strings.TrimSuffix(name, ".json")
		b := Block{File: name, Default: at(defaultRow, c+2)}
		if name == "" {
			problems = append(problems, Problem{Cell: cell(c, titleRow), Problem: "block without a mapping file name in its title"})
			continue
		}
		switch strings.ToUpper(at(disableRow, c+2)) {
		case "Y", "YES", "TRUE", "X":
			b.Disabled = true
		case "", "N", "NO", "FALSE":
		default:
			problems = append(problems, Problem{Cell: cell(c+2, disableRow), File: name, Problem: "Disable must be Y or empty, not " + at(disableRow, c+2)})
		}
		// A V5 code on two rows going to two different codes (empty Mapped to = the same code) is
		// a conflict, as Check mapping marks it: the code is not imported. A repeat with the same
		// target changes nothing.
		first := map[string]int{} // V5 code -> its first row
		clash := map[string]bool{}
		for row := firstRow; row <= len(rows); row++ {
			if code := at(row, c+4); code != "" {
				b.Cloud = append(b.Cloud, Code{Code: code, Description: at(row, c+5), Cell: cell(c+4, row)})
			}
			v5 := at(row, c)
			if v5 == "" {
				continue
			}
			r := Row{V5: v5, Description: at(row, c+1), MappedTo: at(row, c+2)}
			at0, dup := first[v5]
			if !dup {
				first[v5] = len(b.Rows)
				b.Rows = append(b.Rows, r)
				continue
			}
			if was := b.Rows[at0]; target(was) != target(r) && !clash[v5] {
				clash[v5] = true
				problems = append(problems, Problem{Cell: cell(c, row), File: name,
					Problem: fmt.Sprintf("conflict: V5 code %s is mapped to %s and to %s; not imported", v5, target(was), target(r))})
			}
		}
		b.Rows = slices.DeleteFunc(b.Rows, func(r Row) bool { return clash[r.V5] })
		blocks = append(blocks, b)
	}
	if len(blocks) == 0 && len(problems) == 0 {
		return nil, nil, fmt.Errorf("sheet %s has no \"Old Code\" header in row %d: not an oxi2ohip mapping template", sheet, headerRow)
	}
	return blocks, problems, nil
}
