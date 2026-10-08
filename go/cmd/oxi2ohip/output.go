package main

import (
	"encoding/json"
	"io"
)

// writeJSON prints v as the contract requires: sorted keys (encoding/json sorts map keys),
// 2-space indent, trailing newline. Structs must declare fields in sorted order.
func writeJSON(w io.Writer, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}
