package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "probe.env")
	os.WriteFile(path, []byte("\xef\xbb\xbf# probe\nPROBE_RESORT=HRSSG\nPROBE_ORACLE_HOST=v5db\nPROBE_ORACLE_SERVICE=opera\n"+
		"PROBE_ORACLE_USER=probe_ro\nPROBE_ORACLE_PASSWORD='p#ss word'\nPROBE_ALLOW=10.0.0.5, 192.168.1.0/24\n"+
		"PROBE_WATCH_EVERY=10s # every ten seconds\n"), 0o644)
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Resort != "HRSSG" || c.OraclePort != 1521 || c.WatchEvery != 10*time.Second || len(c.Allow) != 2 {
		t.Errorf("config %+v", c)
	}
	if c.OraclePassword.Reveal() != "p#ss word" {
		t.Error("quoted password not read")
	}
	if strings.Contains(strings.ToLower(fmtConfig(c)), "p#ss") {
		t.Error("the password prints")
	}
	if err := c.OracleReady(); err != nil {
		t.Error(err)
	}
}

func fmtConfig(c Config) string {
	return strings.Join([]string{c.OraclePassword.String(), c.OperaAppPassword.String()}, " ")
}

func TestLoadErrorsNameTheKeyOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "probe.env")
	os.WriteFile(path, []byte("PROBE_ORACLE_PORT=secret-looking-value\n"), 0o644)
	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "PROBE_ORACLE_PORT") || strings.Contains(err.Error(), "secret-looking-value") {
		t.Errorf("error %v", err)
	}
	c := Defaults()
	c.OracleInit = "pms_p"
	if err := c.OracleReady(); err == nil || !strings.Contains(err.Error(), "PROBE_OPERA_APP_USER") {
		t.Errorf("missing settings error %v", err)
	}
}
