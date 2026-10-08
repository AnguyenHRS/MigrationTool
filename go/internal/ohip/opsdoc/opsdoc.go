// Package opsdoc reads the operation list in docs/ohip-operations.md, the only source of
// truth for which OHIP operations are generated (cmd/specconv) and checked (gen tests).
package opsdoc

import (
	"bufio"
	"fmt"
	"io"
	"sort"
	"strings"
)

// Op is one operation ID listed in docs/ohip-operations.md, with the row text it came
// from so the method and path written in the doc can be checked against the spec.
type Op struct {
	Spec string
	ID   string
	Row  string
	Line int
}

// Parse reads every markdown table that has a "Spec" and an "Operation ID" column.
// One cell may hold several IDs separated by commas. Tables without both columns (Auth,
// headers) are ignored.
func Parse(r io.Reader) ([]Op, error) {
	var ops []Op
	specCol, idCol := -1, -1
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "|") {
			specCol, idCol = -1, -1 // a table ends at the first non-table line
			continue
		}
		cells := splitRow(line)
		if isSeparator(cells) {
			continue
		}
		if specCol < 0 && idCol < 0 {
			specCol, idCol = indexOf(cells, "Spec"), indexOf(cells, "Operation ID")
			if specCol < 0 || idCol < 0 {
				specCol, idCol = -2, -2 // header of a table we do not read
			}
			continue
		}
		if specCol < 0 {
			continue
		}
		if len(cells) <= specCol || len(cells) <= idCol {
			return nil, fmt.Errorf("line %d: row has %d cells, expected at least %d", n, len(cells), max(specCol, idCol)+1)
		}
		spec, idCell := cells[specCol], cells[idCol]
		if strings.Contains(idCell, "(verify)") {
			return nil, fmt.Errorf("line %d: operation ID still marked (verify): %q", n, idCell)
		}
		for _, id := range strings.Split(idCell, ",") {
			id = strings.TrimSpace(id)
			if id == "" || strings.ContainsAny(id, " ()/") {
				return nil, fmt.Errorf("line %d: invalid operation ID %q", n, id)
			}
			ops = append(ops, Op{Spec: spec, ID: id, Row: line, Line: n})
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(ops) == 0 {
		return nil, fmt.Errorf("no operation IDs found")
	}
	return ops, nil
}

// BySpec groups the operation IDs per spec name and rejects an ID listed twice in one spec.
func BySpec(ops []Op) (map[string][]Op, error) {
	out := map[string][]Op{}
	seen := map[string]int{}
	for _, op := range ops {
		key := op.Spec + "/" + op.ID
		if prev, ok := seen[key]; ok {
			return nil, fmt.Errorf("line %d: %s %s already listed on line %d", op.Line, op.Spec, op.ID, prev)
		}
		seen[key] = op.Line
		out[op.Spec] = append(out[op.Spec], op)
	}
	for _, list := range out {
		sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	}
	return out, nil
}

func splitRow(line string) []string {
	line = strings.TrimSuffix(strings.TrimPrefix(line, "|"), "|")
	cells := strings.Split(line, "|")
	for i := range cells {
		cells[i] = strings.TrimSpace(cells[i])
	}
	return cells
}

func isSeparator(cells []string) bool {
	for _, c := range cells {
		if strings.Trim(c, "-: ") != "" {
			return false
		}
	}
	return true
}

func indexOf(cells []string, name string) int {
	for i, c := range cells {
		if c == name {
			return i
		}
	}
	return -1
}
