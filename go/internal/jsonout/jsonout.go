// Package jsonout encodes JSON the way docs/cli-contract.md requires: UTF-8 without HTML
// escaping ("&" stays "&"), 2-space indent, trailing newline. Map keys come out sorted;
// structs must declare their fields in sorted JSON-key order.
package jsonout

import (
	"bytes"
	"encoding/json"
)

// Marshal encodes v in the contract format.
func Marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil { // Encode adds the trailing newline
		return nil, err
	}
	return buf.Bytes(), nil
}
