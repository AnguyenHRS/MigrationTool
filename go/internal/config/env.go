package config

import (
	"bufio"
	"fmt"
	"io"
	"strings"
)

// Secret holds a credential. Every way fmt or encoding/json can print it yields "***",
// so a Config can be logged or dumped without leaking it (hard rule 3).
// Use Reveal only where the raw value goes on the wire.
type Secret string

func (Secret) String() string               { return "***" }
func (Secret) GoString() string             { return `"***"` }
func (Secret) MarshalJSON() ([]byte, error) { return []byte(`"***"`), nil }
func (Secret) MarshalText() ([]byte, error) { return []byte("***"), nil }
func (s Secret) Reveal() string             { return string(s) }
func (s Secret) IsEmpty() bool              { return s == "" }

// parseEnv reads KEY=VALUE lines. Blank lines and lines starting with # are skipped.
// Values may be wrapped in single or double quotes; an unquoted value ends at " #".
// Errors name the line number and key only, never the value, because values can be secrets.
func parseEnv(r io.Reader) (map[string]string, error) {
	vars := map[string]string{}
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if n == 1 {
			line = strings.TrimPrefix(line, "\xef\xbb\xbf") // UTF-8 BOM, as Notepad writes it
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" {
			return nil, fmt.Errorf("line %d: expected KEY=VALUE", n)
		}
		if _, dup := vars[key]; dup {
			return nil, fmt.Errorf("line %d: duplicate key %s", n, key)
		}
		v, err := unquote(strings.TrimSpace(value))
		if err != nil {
			return nil, fmt.Errorf("line %d (%s): %w", n, key, err)
		}
		vars[key] = v
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return vars, nil
}

func unquote(v string) (string, error) {
	if v == "" {
		return "", nil
	}
	if q := v[0]; q == '"' || q == '\'' {
		end := strings.IndexByte(v[1:], q)
		if end < 0 {
			return "", fmt.Errorf("unterminated quote")
		}
		return v[1 : end+1], nil
	}
	if i := strings.Index(v, " #"); i >= 0 {
		v = strings.TrimSpace(v[:i])
	}
	return v, nil
}
