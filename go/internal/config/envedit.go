package config

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Connection keys a user may set from the desktop UI (phase 9). Secret ones are write-only:
// their values are never read back to the screen.
var (
	EditableKeys = []string{keyURL, keyClientID, keyClientSecret, keyAppKey, keyEnterpriseID, keyHotelID, keyScope, keyAIAPIKey}
	secretKeys   = map[string]bool{keyClientID: true, keyClientSecret: true, keyAppKey: true, keyAIAPIKey: true}
)

// AIAPIKey reads the AI assistant's Claude API key from the .env file at path ("" when not set).
// The value goes to the Claude API client only: never to the screen, a log or the store.
func AIAPIKey(path string) (Secret, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("env file: %w", err)
	}
	vars, err := parseEnv(bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	return Secret(vars[keyAIAPIKey]), nil
}

// EnvStatus is what may be shown about a .env file: the plain connection values and, for the
// credentials, only whether they are set (hard rule 3). Fields are in sorted key order.
type EnvStatus struct {
	AllowProduction bool            `json:"allowProduction"`
	EnterpriseID    string          `json:"enterpriseId"`
	Exists          bool            `json:"exists"`
	HotelID         string          `json:"hotelId"`
	Host            string          `json:"host"`
	Path            string          `json:"path"`     // the .env file read, as an absolute path
	Problems        []string        `json:"problems"` // validation problems (no values)
	Scope           string          `json:"scope"`
	Set             map[string]bool `json:"set"` // every editable key -> has a value
	UAT             bool            `json:"uat"` // the host ends in oc-test.com
	URL             string          `json:"url"`
}

// ReadEnvStatus describes the .env file at path without exposing a credential.
func ReadEnvStatus(path string) (EnvStatus, error) {
	s := EnvStatus{Set: map[string]bool{}, Problems: []string{}, Path: path}
	if abs, err := filepath.Abs(path); err == nil {
		s.Path = abs
	}
	for _, k := range EditableKeys {
		s.Set[k] = false
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, fmt.Errorf("env file: %w", err)
	}
	s.Exists = true
	vars, err := parseEnv(bytes.NewReader(raw))
	if err != nil {
		s.Problems = append(s.Problems, err.Error())
		return s, nil
	}
	for _, k := range EditableKeys {
		s.Set[k] = vars[k] != ""
	}
	s.URL = strings.TrimRight(vars[keyURL], "/")
	if u, err := url.Parse(s.URL); err == nil {
		s.Host = u.Hostname()
	}
	s.UAT = strings.HasSuffix(s.Host, uatSuffix)
	s.HotelID, s.EnterpriseID, s.Scope = vars[keyHotelID], vars[keyEnterpriseID], vars[keyScope]
	if _, _, err := fromVars(vars); err != nil {
		for _, line := range strings.Split(err.Error(), "\n") {
			s.Problems = append(s.Problems, line)
		}
	}
	cfg, _, _ := fromVars(vars)
	s.AllowProduction = cfg.AllowProduction
	return s, nil
}

// UpdateEnv sets the given connection keys in the .env file at path (created when missing)
// and keeps every other line, comment and order as it is. Empty values are skipped (the key
// stays as it was). Errors name keys only, never values.
func UpdateEnv(path string, values map[string]string) error {
	allowed := map[string]bool{}
	for _, k := range EditableKeys {
		allowed[k] = true
	}
	set := map[string]string{}
	for k, v := range values {
		if !allowed[k] {
			return fmt.Errorf("%s cannot be set from the desktop app", k)
		}
		if v = strings.TrimSpace(v); v == "" {
			continue
		}
		q, err := quoteEnv(v)
		if err != nil {
			return fmt.Errorf("%s: %w", k, err)
		}
		set[k] = q
	}
	if len(set) == 0 {
		return nil
	}

	return writeKeys(path, set)
}

// SetAllowProduction writes ALLOW_PRODUCTION=true into the .env file at path (created when
// missing), keeping every other line. Only the desktop app's "Production system" box of a new
// -PRD hotel calls it (decisions.md 2026-11-07 (10)); UpdateEnv refuses the key.
func SetAllowProduction(path string) error {
	return writeKeys(path, map[string]string{keyAllowProd: "true"})
}

// writeKeys sets already quoted values in the .env file at path and keeps every other line,
// comment and order as it is.
func writeKeys(path string, set map[string]string) error {
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("env file: %w", err)
	}
	var lines []string
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	done := map[string]bool{}
	for i, line := range lines {
		trimmed := strings.TrimPrefix(strings.TrimSpace(line), "\xef\xbb\xbf")
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		key, _, ok := strings.Cut(trimmed, "=")
		key = strings.TrimSpace(key)
		if q, want := set[key]; ok && want {
			lines[i] = key + "=" + q
			done[key] = true
		}
	}
	var added []string
	for k := range set {
		if !done[k] {
			added = append(added, k)
		}
	}
	sort.Strings(added)
	for _, k := range added {
		lines = append(lines, k+"="+set[k])
	}
	out := strings.Join(lines, "\n") + "\n"
	if _, err := parseEnv(strings.NewReader(out)); err != nil {
		return fmt.Errorf("env file would not read back: %w", err)
	}

	// Written next to the file and renamed, so a crash never leaves half a .env behind.
	tmp, err := os.CreateTemp(filepath.Dir(path), ".env-*.tmp")
	if err != nil {
		return fmt.Errorf("env file: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(out); err != nil {
		tmp.Close()
		return fmt.Errorf("env file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("env file: %w", err)
	}
	os.Chmod(tmp.Name(), 0o600)
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("env file: %w", err)
	}
	return nil
}

// quoteEnv writes a value so parseEnv reads it back unchanged.
func quoteEnv(v string) (string, error) {
	if strings.ContainsAny(v, "\r\n") {
		return "", errors.New("value must be one line")
	}
	if !strings.ContainsAny(v, " #'\"") {
		return v, nil
	}
	if !strings.Contains(v, `"`) {
		return `"` + v + `"`, nil
	}
	if !strings.Contains(v, "'") {
		return "'" + v + "'", nil
	}
	return "", errors.New("value holds both kinds of quotes")
}

// IsSecretKey tells whether a key's value must never be shown.
func IsSecretKey(k string) bool { return secretKeys[k] }

// Names of the .env keys the desktop app's hotel screens check (phase 20b).
const (
	KeyURL     = keyURL
	KeyHotelID = keyHotelID
)
