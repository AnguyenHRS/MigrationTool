package xmledit

import (
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
)

// utf8View returns the file as encoding/xml can read it, and a function that turns an offset in
// that view back into an offset in raw. Some exports declare UTF-8 but hold Windows-1252 bytes
// (ü, 0xA0 in HRSSG names); the parser reads those as Windows-1252 (oxi.DecodeExport), so
// locating does too. Edits still go to the raw bytes, so the file keeps its encoding.
func utf8View(raw []byte) ([]byte, func(int) int) {
	if utf8.Valid(raw) {
		return raw, func(i int) int { return i }
	}
	view := make([]byte, 0, len(raw)+len(raw)/8)
	toRaw := make([]int, 0, cap(view)+1)
	for i, b := range raw {
		before := len(view)
		if b < utf8.RuneSelf {
			view = append(view, b)
		} else {
			view = utf8.AppendRune(view, charmap.Windows1252.DecodeByte(b))
		}
		for range len(view) - before {
			toRaw = append(toRaw, i)
		}
	}
	toRaw = append(toRaw, len(raw))
	return view, func(i int) int { return toRaw[i] }
}
