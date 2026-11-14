// Package csvin reads the V5 report exports (CSV) of the utilities: columns are found by
// header name, so their order is free and extra columns are kept but not needed.
package csvin

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// Row is one data line of the file.
type Row struct {
	Line   int // line number in the file, for problem messages
	values []string
	col    map[string]int
}

// Get is the trimmed value of a column; "" when the file has no such column.
func (r Row) Get(column string) string {
	i, ok := r.col[column]
	if !ok || i >= len(r.values) {
		return ""
	}
	return strings.TrimSpace(r.values[i])
}

// Load reads the file at path; see Read.
func Load(path string, required []string) ([]Row, error) {
	return LoadAliased(path, required, nil)
}

// LoadAliased reads the file at path; see ReadAliased.
func LoadAliased(path string, required []string, aliases map[string]string) ([]Row, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	rows, err := ReadAliased(f, required, aliases)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return rows, nil
}

// Read parses a CSV file whose header holds every required column. Blank lines are skipped;
// a line with another number of fields than the header is an error.
func Read(r io.Reader, required []string) ([]Row, error) {
	return ReadAliased(r, required, nil)
}

// ReadAliased is Read where a header named in aliases (key in upper case, the header compared
// without case) is read as the column it names, so a V5 report's own header (Name_ID) finds
// the template's column (NAME_ID). Two headers that name the same column are an error.
func ReadAliased(r io.Reader, required []string, aliases map[string]string) ([]Row, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1 // checked per row below, with our own message
	header, err := cr.Read()
	if errors.Is(err, io.EOF) {
		return nil, errors.New("empty file, expected header " + strings.Join(required, ","))
	}
	if err != nil {
		return nil, csvError(err)
	}
	col, err := columnIndex(header, required, aliases)
	if err != nil {
		return nil, err
	}
	var rows []Row
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			return rows, nil
		}
		if err != nil {
			return nil, csvError(err)
		}
		line, _ := cr.FieldPos(0)
		if len(rec) == 1 && strings.TrimSpace(rec[0]) == "" {
			continue // blank line
		}
		if len(rec) != len(header) {
			return nil, fmt.Errorf("line %d: %d fields, header has %d", line, len(rec), len(header))
		}
		rows = append(rows, Row{Line: line, values: rec, col: col})
	}
}

func columnIndex(header, required []string, aliases map[string]string) (map[string]int, error) {
	col := map[string]int{}
	for i, h := range header {
		h = strings.TrimSpace(strings.TrimPrefix(h, "\xef\xbb\xbf")) // Excel writes a BOM
		if name, ok := aliases[strings.ToUpper(h)]; ok {
			h = name
		}
		if _, dup := col[h]; dup {
			return nil, fmt.Errorf("header: column %q twice", h)
		}
		col[h] = i
	}
	for _, c := range required {
		if _, ok := col[c]; !ok {
			return nil, fmt.Errorf("header: column %q missing, expected %s", c, strings.Join(required, ","))
		}
	}
	return col, nil
}

// csvError keeps the position of a CSV syntax error and drops the record content.
func csvError(err error) error {
	var pe *csv.ParseError
	if errors.As(err, &pe) {
		return fmt.Errorf("line %d: %v", pe.Line, pe.Err)
	}
	return err
}
