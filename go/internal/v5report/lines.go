// Package v5report reads the V5 ledger reports a hotel prints (AR Detailed Aging, Deposit Ledger,
// Guest Ledger) so the ledger migration can be compared with them (phase 16f). The PDFs draw
// each column as its own text block, so the table is rebuilt from the glyph positions: glyphs on
// one baseline make a line, and a gap between glyphs starts a new cell. Names are never kept:
// the parsers read only keys, dates and amounts.
package v5report

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/ledongthuc/pdf"
)

// Glyph is one piece of text drawn on a page (x, y from the bottom left; w its advance).
type Glyph struct {
	X, Y, W float64
	S       string
}

// Cell is a run of glyphs with no gap: one table cell.
type Cell struct {
	X, End float64
	Text   string
	// marks are where its glyphs start, so a cell that runs into the next column can be split
	// there (a truncated name printed right up to its account or confirmation number).
	marks []mark
}

// mark is one glyph's start: its x and its byte offset in the cell's Text.
type mark struct {
	x   float64
	off int
}

// splitAt cuts the cell at the glyph that starts nearest x (within column): the text before it
// and the text from it on, both trimmed; ok is false when no glyph starts there or a side is empty.
func (c Cell) splitAt(x float64) (left, right Cell, ok bool) {
	at := -1
	for i, m := range c.marks {
		if m.off > 0 && math.Abs(m.x-x) <= column && (at < 0 || math.Abs(m.x-x) < math.Abs(c.marks[at].x-x)) {
			at = i
		}
	}
	if at < 0 {
		return Cell{}, Cell{}, false
	}
	m := c.marks[at]
	l, r := strings.TrimSpace(c.Text[:m.off]), strings.TrimSpace(c.Text[m.off:])
	if l == "" || r == "" {
		return Cell{}, Cell{}, false
	}
	left = Cell{X: c.X, End: m.x, Text: l, marks: c.marks[:at]}
	right = Cell{X: m.x, End: c.End, Text: r}
	for _, n := range c.marks[at:] {
		right.marks = append(right.marks, mark{n.x, n.off - m.off})
	}
	return left, right, true
}

// Line is the cells on one baseline of a page, left to right.
type Line struct {
	Page  int
	Y     float64
	Cells []Cell
}

const (
	// sameLine is how far two glyphs' baselines may differ on one line. Report rows are 12 to 15
	// points apart, a superscript or rounding a fraction of a point.
	sameLine = 2
	// cellGap is the space between glyphs that starts a new cell: inside a cell the next glyph
	// starts where the last one ends (spaces are glyphs too), columns are 10 points or more apart.
	cellGap = 3
)

// Lines rebuilds the lines of one page from its glyphs, top to bottom.
func Lines(page int, gs []Glyph) []Line {
	type group struct {
		y  float64
		gs []Glyph
	}
	var groups []*group
	for _, g := range gs {
		var hit *group
		for _, l := range groups {
			if math.Abs(l.y-g.Y) < sameLine {
				hit = l
				break
			}
		}
		if hit == nil {
			hit = &group{y: g.Y}
			groups = append(groups, hit)
		}
		hit.gs = append(hit.gs, g)
	}
	sort.SliceStable(groups, func(a, b int) bool { return groups[a].y > groups[b].y })
	out := make([]Line, 0, len(groups))
	for _, l := range groups {
		sort.SliceStable(l.gs, func(a, b int) bool { return l.gs[a].X < l.gs[b].X })
		line := Line{Page: page, Y: l.y}
		var b strings.Builder
		var cur *Cell
		flush := func() {
			if cur != nil {
				raw := b.String()
				lead := len(raw) - len(strings.TrimLeft(raw, " 	"))
				if cur.Text = strings.TrimSpace(raw); cur.Text != "" {
					var ms []mark
					for _, m := range cur.marks {
						if off := m.off - lead; off >= 0 && off < len(cur.Text) {
							ms = append(ms, mark{m.x, off})
						}
					}
					cur.marks = ms
					line.Cells = append(line.Cells, *cur)
				}
			}
			b.Reset()
		}
		for _, g := range l.gs {
			if cur == nil || g.X-cur.End > cellGap {
				flush()
				cur = &Cell{X: g.X}
			}
			cur.marks = append(cur.marks, mark{g.X, b.Len()})
			b.WriteString(g.S)
			cur.End = math.Max(cur.End, g.X+g.W)
		}
		flush()
		if len(line.Cells) > 0 {
			out = append(out, line)
		}
	}
	return out
}

// Read reads the lines of every page of a PDF report.
func Read(path string) (lines []Line, err error) {
	// The PDF library panics on some damaged files; a damaged report is an error, not a crash.
	defer func() {
		if p := recover(); p != nil {
			lines, err = nil, fmt.Errorf("%s: not a readable PDF (%v)", path, p)
		}
	}()
	f, r, err := pdf.Open(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	defer f.Close()
	for i := 1; i <= r.NumPage(); i++ {
		p := r.Page(i)
		if p.V.IsNull() {
			continue
		}
		var gs []Glyph
		for _, t := range p.Content().Text {
			gs = append(gs, Glyph{X: t.X, Y: t.Y, W: t.W, S: t.S})
		}
		lines = append(lines, Lines(i, gs)...)
	}
	if len(lines) == 0 {
		return nil, fmt.Errorf("%s: no text found (a scanned report cannot be read)", path)
	}
	return lines, nil
}
