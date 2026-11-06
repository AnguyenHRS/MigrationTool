// Package v5reporttest writes tiny V5-like report PDFs for tests (masked data only).
package v5reporttest

import (
	"bytes"
	"fmt"
	"os"
	"strings"
)

// Text is one string drawn at x, y (points from the bottom left).
type Text struct {
	X, Y int
	S    string
}

// WritePDF writes a one-page PDF with each text in Courier 8. The font's widths are given, so a
// reader knows where each glyph ends, as in the reports V5 prints.
func WritePDF(path string, texts []Text) error {
	var content strings.Builder
	for _, t := range texts {
		s := strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`).Replace(t.S)
		fmt.Fprintf(&content, "BT /F1 8 Tf 1 0 0 1 %d %d Tm (%s) Tj ET\n", t.X, t.Y, s)
	}
	widths := strings.TrimSpace(strings.Repeat("600 ", 95))
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 600 800] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Courier /FirstChar 32 /LastChar 126 /Widths [" + widths + "] /Encoding /WinAnsiEncoding >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", content.Len(), content.String()),
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return os.WriteFile(path, b.Bytes(), 0o644)
}
