package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testSecret = "s3cr3t-value-xyz"
const testAppKey = "appkey-value-abc"

func validVars() map[string]string {
	return map[string]string{
		"OHIP_URL":           "https://tenant.hospitality-api.eu.ocs.oc-test.com",
		"OHIP_CLIENT_ID":     "client",
		"OHIP_CLIENT_SECRET": testSecret,
		"OHIP_APP_KEY":       testAppKey,
		"OHIP_ENTERPRISE_ID": "ENT123",
		"OHIP_HOTEL_ID":      "AJM",
	}
}

func TestParseEnv(t *testing.T) {
	in := "\xef\xbb\xbf# comment\n\nA=1\n B = two words \nC=\"quoted # not a comment\"\nD='single'\nE=val # trailing\nF=\n"
	got, err := parseEnv(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"A": "1", "B": "two words", "C": "quoted # not a comment", "D": "single", "E": "val", "F": ""}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestParseEnvErrorsHideValues(t *testing.T) {
	tests := []struct{ name, in, wantErr string }{
		{"no equals", "JUSTTEXT " + testSecret, "line 1"},
		{"duplicate", "A=1\nA=" + testSecret, "duplicate key A"},
		{"unterminated", "A=\"" + testSecret, "unterminated quote"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseEnv(strings.NewReader(tt.in))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
			if strings.Contains(err.Error(), testSecret) {
				t.Errorf("error leaks the value: %v", err)
			}
		})
	}
}

func TestFromVarsValidation(t *testing.T) {
	tests := []struct {
		name    string
		edit    func(map[string]string)
		wantErr []string // substrings; empty = valid
	}{
		{"valid", func(map[string]string) {}, nil},
		{"all missing", func(v map[string]string) {
			for k := range v {
				delete(v, k)
			}
		}, []string{"OHIP_URL is required", "OHIP_CLIENT_ID is required", "OHIP_CLIENT_SECRET is required",
			"OHIP_APP_KEY is required", "OHIP_ENTERPRISE_ID is required", "OHIP_HOTEL_ID is required"}},
		{"bad enterprise id", func(v map[string]string) { v["OHIP_ENTERPRISE_ID"] = "ent-123456" }, []string{"OHIP_ENTERPRISE_ID must be"}},
		{"bad ALLOW_PRODUCTION", func(v map[string]string) { v["ALLOW_PRODUCTION"] = "yes please" }, []string{"ALLOW_PRODUCTION must be true or false"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := validVars()
			tt.edit(v)
			_, _, err := fromVars(v)
			if len(tt.wantErr) == 0 {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, w := range tt.wantErr {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q does not contain %q", err, w)
				}
			}
		})
	}
}

func TestDefaultsAndTrim(t *testing.T) {
	v := validVars()
	v["OHIP_URL"] += "/"
	cfg, _, err := fromVars(v)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Scope != DefaultScope {
		t.Errorf("Scope = %q, want default", cfg.Scope)
	}
	if strings.HasSuffix(cfg.OHIPURL, "/") {
		t.Errorf("OHIPURL keeps trailing slash: %q", cfg.OHIPURL)
	}
	if cfg.AllowProduction {
		t.Error("AllowProduction should default to false")
	}
}

func TestUATHostRule(t *testing.T) {
	tests := []struct {
		url       string
		allowProd bool
		ok        bool
	}{
		{"https://tenant.hospitality-api.eu.ocs.oc-test.com", false, true},
		{"https://TENANT.OC-TEST.COM", false, true},
		{"https://oc-test.com", false, true},
		{"https://x.oc-test.com.:443", false, true},
		{"https://oc-test.com.evil.io", false, false},
		{"https://evil-oc-test.com", false, false},
		{"https://tenant.hospitality-api.eu.ocs.oraclecloud.com", false, false},
		{"https://tenant.hospitality-api.eu.ocs.oraclecloud.com", true, true},
		{"http://tenant.oc-test.com", false, false},
		{"http://tenant.oraclecloud.com", true, false}, // https is required even in production
		{"not a url", false, false},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s allow=%v", tt.url, tt.allowProd), func(t *testing.T) {
			err := checkHost(tt.url, tt.allowProd)
			if (err == nil) != tt.ok {
				t.Errorf("checkHost(%q, %v) = %v, want ok=%v", tt.url, tt.allowProd, err, tt.ok)
			}
		})
	}
}

func TestAllowProductionFromEnv(t *testing.T) {
	v := validVars()
	v["OHIP_URL"] = "https://tenant.oraclecloud.com"
	if _, _, err := fromVars(v); err == nil || !strings.Contains(err.Error(), "not a UAT host") {
		t.Fatalf("production host accepted without ALLOW_PRODUCTION: %v", err)
	}
	v["ALLOW_PRODUCTION"] = "true"
	if _, _, err := fromVars(v); err != nil {
		t.Fatalf("ALLOW_PRODUCTION=true still refused: %v", err)
	}
}

func TestSecretsNeverPrinted(t *testing.T) {
	cfg, _, err := fromVars(validVars())
	if err != nil {
		t.Fatal(err)
	}
	j, _ := json.Marshal(cfg)
	outputs := []string{
		fmt.Sprintf("%v", cfg), fmt.Sprintf("%+v", cfg), fmt.Sprintf("%#v", cfg),
		fmt.Sprint(cfg.ClientSecret), fmt.Sprintf("%s", cfg.AppKey), fmt.Sprintf("%q", cfg.ClientSecret),
		string(j),
	}
	for _, out := range outputs {
		if strings.Contains(out, testSecret) || strings.Contains(out, testAppKey) {
			t.Errorf("secret leaked: %s", out)
		}
	}
	if cfg.ClientSecret.Reveal() != testSecret {
		t.Error("Reveal must return the raw value")
	}
}

func TestIgnoredKeyWarnings(t *testing.T) {
	v := validVars()
	v["WORKERS"] = "4"
	v["RAISE_SELL_LIMITS"] = "true"
	v["OHIP_HOTELID"] = "typo"
	_, warnings, err := fromVars(v)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(warnings, "\n")
	for _, want := range []string{"RAISE_SELL_LIMITS, WORKERS", "unknown .env keys ignored: OHIP_HOTELID"} {
		if !strings.Contains(got, want) {
			t.Errorf("warnings %q do not contain %q", got, want)
		}
	}
}

func TestLoadFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	var b strings.Builder
	for k, v := range validVars() {
		fmt.Fprintf(&b, "%s=%s\n", k, v)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HotelID != "AJM" {
		t.Errorf("HotelID = %q", cfg.HotelID)
	}
	if _, _, err := Load(filepath.Join(dir, "missing.env")); err == nil {
		t.Error("missing file should be an error")
	}
}
