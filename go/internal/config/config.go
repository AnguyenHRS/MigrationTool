// Package config loads the connection settings from .env and the behaviour settings from
// settings.json, and refuses non-UAT hosts unless production is explicitly allowed.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// DefaultScope is the OAuth scope OHIP expects for client_credentials.
const DefaultScope = "urn:opc:hgbu:ws:__myscopes__"

// uatSuffix identifies UAT gateways (docs/decisions.md, hard rule 7).
const uatSuffix = "oc-test.com"

// enterpriseIDPattern comes from the enterpriseId header in security/v1/publishedoauth.json.
var enterpriseIDPattern = regexp.MustCompile(`^[A-Z0-9]{1,8}$`)

// Config is the connection configuration. Fields are exported so fmt reaches the
// Secret String methods; fmt prints unexported fields raw.
type Config struct {
	OHIPURL         string // base URL without trailing slash
	ClientID        string
	ClientSecret    Secret
	AppKey          Secret
	EnterpriseID    string
	HotelID         string
	Scope           string
	AllowProduction bool
}

const (
	keyURL          = "OHIP_URL"
	keyClientID     = "OHIP_CLIENT_ID"
	keyClientSecret = "OHIP_CLIENT_SECRET"
	keyAppKey       = "OHIP_APP_KEY"
	keyEnterpriseID = "OHIP_ENTERPRISE_ID"
	keyHotelID      = "OHIP_HOTEL_ID"
	keyScope        = "OHIP_SCOPE"
	keyAllowProd    = "ALLOW_PRODUCTION"
	keyAIAPIKey     = "AI_API_KEY" // Claude API key of the AI assistant (phase 10); never printed
)

var connectionKeys = map[string]bool{
	keyURL: true, keyClientID: true, keyClientSecret: true, keyAppKey: true,
	keyEnterpriseID: true, keyHotelID: true, keyScope: true, keyAllowProd: true,
	keyAIAPIKey: true, // not an OHIP key, but known: no "ignored key" warning
}

// behaviourKeys appear in .env.example, but behaviour lives in settings.json
// (docs/cli-contract.md), so they are ignored with a warning rather than silently.
var behaviourKeys = map[string]bool{
	"DEFAULT_RATE_PLAN_CODE": true, "CHILD_BUCKETS": true, "PSEUDO_ROOM_TYPES": true,
	"RAISE_SELL_LIMITS": true, "SELL_LIMIT_STEP": true, "MIGRATE_AR_NUMBERS": true,
	"AR_DEFAULT_TYPE": true, "SKIP_SYSTEM_COMMENTS": true, "WORKERS": true,
}

// Load reads and validates the .env file at path. Warnings are non-fatal notes for the
// user (ignored keys); the error lists every validation problem at once.
func Load(path string) (Config, []string, error) {
	f, err := os.Open(path)
	if err != nil {
		return Config{}, nil, fmt.Errorf("open env file: %w", err)
	}
	defer f.Close()
	vars, err := parseEnv(f)
	if err != nil {
		return Config{}, nil, fmt.Errorf("env file %s: %w", path, err)
	}
	cfg, warnings, err := fromVars(vars)
	if err != nil {
		return Config{}, warnings, fmt.Errorf("env file %s: %w", path, err)
	}
	return cfg, warnings, nil
}

func fromVars(vars map[string]string) (Config, []string, error) {
	cfg := Config{
		OHIPURL:      strings.TrimRight(vars[keyURL], "/"),
		ClientID:     vars[keyClientID],
		ClientSecret: Secret(vars[keyClientSecret]),
		AppKey:       Secret(vars[keyAppKey]),
		EnterpriseID: vars[keyEnterpriseID],
		HotelID:      vars[keyHotelID],
		Scope:        vars[keyScope],
	}
	if cfg.Scope == "" {
		cfg.Scope = DefaultScope
	}

	var errs []error
	if v := vars[keyAllowProd]; v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s must be true or false", keyAllowProd))
		}
		cfg.AllowProduction = b
	}
	if err := cfg.Validate(); err != nil {
		errs = append(errs, err)
	}
	return cfg, ignoredKeyWarnings(vars), errors.Join(errs...)
}

func ignoredKeyWarnings(vars map[string]string) []string {
	var behaviour, unknown []string
	for k := range vars {
		switch {
		case connectionKeys[k]:
		case behaviourKeys[k]:
			behaviour = append(behaviour, k)
		default:
			unknown = append(unknown, k)
		}
	}
	sort.Strings(behaviour)
	sort.Strings(unknown)
	var w []string
	if len(behaviour) > 0 {
		w = append(w, "ignored .env keys (behaviour belongs in settings.json): "+strings.Join(behaviour, ", "))
	}
	if len(unknown) > 0 {
		w = append(w, "unknown .env keys ignored: "+strings.Join(unknown, ", "))
	}
	return w
}

// Validate reports every problem at once so the user can fix the file in one pass.
func (c Config) Validate() error {
	var errs []error
	required := []struct {
		key   string
		empty bool
	}{
		{keyURL, c.OHIPURL == ""},
		{keyClientID, c.ClientID == ""},
		{keyClientSecret, c.ClientSecret.IsEmpty()},
		{keyAppKey, c.AppKey.IsEmpty()},
		{keyEnterpriseID, c.EnterpriseID == ""},
		{keyHotelID, c.HotelID == ""},
	}
	for _, r := range required {
		if r.empty {
			errs = append(errs, fmt.Errorf("%s is required", r.key))
		}
	}
	if c.EnterpriseID != "" && !enterpriseIDPattern.MatchString(c.EnterpriseID) {
		errs = append(errs, fmt.Errorf("%s must be 1-8 characters A-Z or 0-9", keyEnterpriseID))
	}
	if c.OHIPURL != "" {
		if err := checkHost(c.OHIPURL, c.AllowProduction); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// checkHost enforces https and the UAT rule.
func checkHost(raw string, allowProduction bool) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("%s is not a valid URL", keyURL)
	}
	if u.Scheme != "https" {
		return fmt.Errorf("%s must use https", keyURL)
	}
	if allowProduction || IsUATHost(u.Hostname()) {
		return nil
	}
	return fmt.Errorf("%s host %q is not a UAT host (must end in %s); set %s=true to allow it",
		keyURL, u.Hostname(), uatSuffix, keyAllowProd)
}

// IsUATHost reports whether host is oc-test.com or a subdomain of it. Matching on a label
// boundary refuses look-alikes such as "evil-oc-test.com" and "oc-test.com.evil.io".
func IsUATHost(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(host), ".")
	return h == uatSuffix || strings.HasSuffix(h, "."+uatSuffix)
}
