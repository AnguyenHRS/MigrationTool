package main

import (
	"io"

	"oxi2ohip/internal/jsonout"
)

// writeJSON prints v as the contract requires (see package jsonout).
func writeJSON(w io.Writer, v any) error {
	b, err := jsonout.Marshal(v)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}
