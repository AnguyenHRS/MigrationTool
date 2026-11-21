package excelmap

import (
	"archive/zip"
	"bytes"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

func sample() []Block {
	return []Block{
		{
			File: "LanguageMappings", Default: "E",
			Rows:  []Row{{V5: "E", MappedTo: "E"}, {V5: "0001", Description: "leading zeros stay text", MappedTo: ""}},
			Cloud: []Code{{Code: "E", Description: "English", Cell: "F11"}, {Code: "D", Description: "German", Cell: "F12"}}, // Cell: where Read finds it
		},
		{File: "HotelPreferencesPairMapping", Disabled: true, Rows: []Row{{V5: "SPE|NS", MappedTo: "SMOKING|NS"}}},
	}
}

// TestRoundTrip: what Write puts in the template, Read gets back (codes stay text).
func TestRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	if err := Write(&buf, Meta{MappingFolder: "runs/NewMapping", Created: "2026-10-24"}, sample()); err != nil {
		t.Fatal(err)
	}
	got, problems, err := Read(bytes.NewReader(buf.Bytes()))
	if err != nil || len(problems) > 0 {
		t.Fatal(err, problems)
	}
	if !reflect.DeepEqual(got, sample()) {
		t.Errorf("read back\n%+v\nwant\n%+v", got, sample())
	}
}

// TestMacroEnabled: the template is an .xlsm holding the VBA project and the Check mapping button.
func TestMacroEnabled(t *testing.T) {
	var buf bytes.Buffer
	if err := Write(&buf, Meta{}, sample()); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	parts := map[string]string{}
	for _, f := range z.File {
		r, _ := f.Open()
		b, _ := io.ReadAll(r)
		r.Close()
		parts[f.Name] = string(b)
	}
	if parts["xl/vbaProject.bin"] == "" || !strings.Contains(parts["[Content_Types].xml"], "macroEnabled") {
		t.Error("no VBA project or not macro-enabled")
	}
	found := false
	for name, body := range parts {
		if strings.HasPrefix(name, "xl/drawings/") && strings.Contains(body, "CheckMapping") {
			found = true
		}
	}
	if !found {
		t.Error("no Check mapping button")
	}
}

// TestMappedToDropDown: Mapped to and the default value offer the block's list of new codes; a
// block without a list has no drop-down.
func TestMappedToDropDown(t *testing.T) {
	var buf bytes.Buffer
	if err := Write(&buf, Meta{}, sample()); err != nil {
		t.Fatal(err)
	}
	f, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	dvs, err := f.GetDataValidations(Sheet)
	if err != nil || len(dvs) != 1 {
		t.Fatalf("validations %+v %v", dvs, err)
	}
	// The language block starts in column B: Mapped to is D, the list F11:F12 (two cloud codes).
	if dvs[0].Sqref != "D7 D11:D213" || dvs[0].Formula1 != "$F$11:$F$12" || dvs[0].Type != "list" {
		t.Errorf("drop-down %+v", dvs[0])
	}
}

// TestReadProblems: a V5 code mapped to two codes (a conflict) is reported and not imported, a
// repeat with the same target is harmless, a bad Disable value is reported; a workbook that is
// not a template is refused.
func TestReadProblems(t *testing.T) {
	var buf bytes.Buffer
	b := sample()[:1]
	b[0].Rows = append(b[0].Rows, Row{V5: "E", MappedTo: "D"}, Row{V5: "0001", MappedTo: "0001"})
	if err := Write(&buf, Meta{}, b); err != nil {
		t.Fatal(err)
	}
	f, _ := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
	f.SetCellStr(Sheet, "D8", "maybe")
	var out bytes.Buffer
	f.Path = "x.xlsm"
	f.WriteTo(&out)
	blocks, problems, err := Read(bytes.NewReader(out.Bytes()))
	if err != nil || len(problems) != 2 || problems[0].Cell != "D8" || problems[1].Cell != "B13" || !strings.Contains(problems[1].Problem, "conflict: V5 code E is mapped to E and to D") {
		t.Errorf("problems %+v %v", problems, err)
	}
	if len(blocks) != 1 || len(blocks[0].Rows) != 1 || blocks[0].Rows[0].V5 != "0001" {
		t.Errorf("rows %+v: the conflicting code must be left out, the harmless repeat kept once", blocks)
	}

	plain := excelize.NewFile()
	plain.SetCellStr("Sheet1", "A1", "hello")
	var p bytes.Buffer
	plain.WriteTo(&p)
	if _, _, err := Read(bytes.NewReader(p.Bytes())); err == nil {
		t.Error("a plain workbook was read as a template")
	}
}
