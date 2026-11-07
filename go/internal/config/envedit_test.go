package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testEnv = `# connection
OHIP_URL=https://hgbu-test.oc-test.com/
OHIP_CLIENT_ID=client1
OHIP_CLIENT_SECRET=s3cret-value
# keep me
WORKERS=4
OHIP_ENTERPRISE_ID=ONYXSG
OHIP_HOTEL_ID=HRSSG
`

// TestReadEnvStatus: plain values are shown, credentials only as set or not.
func TestReadEnvStatus(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	os.WriteFile(path, []byte(testEnv), 0o600)
	s, err := ReadEnvStatus(path)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(s)
	if strings.Contains(string(raw), "s3cret") || strings.Contains(string(raw), "client1") {
		t.Fatalf("a credential reached the status: %s", raw)
	}
	if !filepath.IsAbs(s.Path) || filepath.Base(s.Path) != ".env" {
		t.Errorf("path %q", s.Path)
	}
	if !s.Exists || s.Host != "hgbu-test.oc-test.com" || !s.UAT || s.HotelID != "HRSSG" || !s.Set["OHIP_CLIENT_SECRET"] || s.Set["OHIP_APP_KEY"] {
		t.Errorf("status %s", raw)
	}
	if len(s.Problems) == 0 || !strings.Contains(strings.Join(s.Problems, ";"), "OHIP_APP_KEY") {
		t.Errorf("missing app key not reported: %v", s.Problems)
	}
	none, _ := ReadEnvStatus(filepath.Join(t.TempDir(), "none.env"))
	if none.Exists || none.Set["OHIP_URL"] {
		t.Errorf("missing file %+v", none)
	}
}

// TestUpdateEnv: only the given keys change, comments and other lines stay, new keys are
// appended, empty values leave a key alone, and the result reads back.
func TestUpdateEnv(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	os.WriteFile(path, []byte(testEnv), 0o600)
	err := UpdateEnv(path, map[string]string{"OHIP_CLIENT_SECRET": "new #secret", "OHIP_APP_KEY": "key1", "OHIP_HOTEL_ID": ""})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	want := strings.Replace(testEnv, "OHIP_CLIENT_SECRET=s3cret-value", `OHIP_CLIENT_SECRET="new #secret"`, 1) + "OHIP_APP_KEY=key1\n"
	if string(got) != want {
		t.Errorf("file\n%s\nwant\n%s", got, want)
	}
	cfg, _, err := Load(path)
	if err != nil || cfg.ClientSecret.Reveal() != "new #secret" || cfg.AppKey.Reveal() != "key1" || cfg.HotelID != "HRSSG" {
		t.Errorf("read back: %v", err)
	}

	err = UpdateEnv(path, map[string]string{"ALLOW_PRODUCTION": "true"})
	if err == nil || !strings.Contains(err.Error(), "ALLOW_PRODUCTION") {
		t.Errorf("production switch accepted from the app: %v", err)
	}
	err = UpdateEnv(path, map[string]string{"OHIP_APP_KEY": "a\"b'c"})
	if err == nil || strings.Contains(err.Error(), "a\"b") {
		t.Errorf("bad value: %v", err)
	}

	fresh := filepath.Join(t.TempDir(), ".env")
	if err := UpdateEnv(fresh, map[string]string{"OHIP_URL": "https://x.oc-test.com"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(fresh); string(b) != "OHIP_URL=https://x.oc-test.com\n" {
		t.Errorf("new file %q", b)
	}
}

// TestSetAllowProduction: the production lock is written (and only there) by SetAllowProduction,
// keeping the other lines; UpdateEnv refuses the key.
func TestSetAllowProduction(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	os.WriteFile(path, []byte("# hotel\nOHIP_HOTEL_ID=H\nALLOW_PRODUCTION=false\n"), 0o600)
	if err := UpdateEnv(path, map[string]string{keyAllowProd: "true"}); err == nil {
		t.Error("UpdateEnv wrote the production lock")
	}
	if err := SetAllowProduction(path); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "# hotel\nOHIP_HOTEL_ID=H\nALLOW_PRODUCTION=true\n" {
		t.Errorf("env %q", b)
	}
	fresh := filepath.Join(t.TempDir(), ".env")
	if err := SetAllowProduction(fresh); err != nil {
		t.Fatal(err)
	}
	if st, _ := ReadEnvStatus(fresh); !st.AllowProduction {
		t.Error("lock not read back")
	}
}
