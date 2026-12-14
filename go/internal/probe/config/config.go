// Package config loads the probe's settings from its env file (probe.env, given with --env).
// Secrets (the Oracle password, the OPERA application password) are config.Secret values, so
// they never print. Errors name the key, never the value.
package config

import (
	"bufio"
	"fmt"
	"io"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	tool "oxi2ohip/internal/config"
)

// Config is the probe's settings. Empty optional values switch a feature off.
type Config struct {
	DB     string // probe.db path
	Resort string // V5 resort code, e.g. HRSSG

	// Oracle (read-only user).
	OracleHost, OracleService, OracleUser string
	OraclePort                            int
	OraclePassword                        tool.Secret
	// OracleInit "pms_p" (default) runs pms_p.initialize(app user, app password, hotel ID) once
	// per session before any query; the V5 views return the hotel's rows only after it (user,
	// 2026-12-14: the hotels run exec pms_p.initialize(<reports user>, <password>, <hotel ID>)). The hotel ID is
	// PROBE_RESORT. "none" skips it.
	OracleInit       string
	OperaAppUser     string
	OperaAppPassword tool.Secret
	QueryDir         string        // folder of .sql files that replace the built-in ones
	QueryTimeout     time.Duration // per query
	RowLimit         int           // per query; more rows is an error
	ExtractDir       string        // CSV output folder
	ExtractHistory   bool          // also keep a dated copy of each CSV
	// BlockExclude are the ALLOTMENT$HEADER booking statuses left out of the block count: the
	// allotments the hotel does not migrate, a per-hotel setting (user 2026-12-14: CXL, LOS, DEN at one hotel; LOS, CITY, MERC, CXLD, REFU,
	// WAIT at another).
	BlockExclude []string

	// OXI capture.
	Listen     string         // host:port of the HTTP listener
	Allow      []netip.Prefix // allowed client addresses; empty = loopback only
	TLSCert    string
	TLSKey     string
	BridgeDir  string        // folder bridge: write each new message as a (masked) file here
	WatchDir   string        // folder watch: the OXI export folder, read only
	WatchEvery time.Duration // folder watch interval
}

// Defaults are used when a key is absent.
func Defaults() Config {
	return Config{
		DB: "probe.db", OraclePort: 1521, OracleInit: "pms_p", QueryTimeout: 5 * time.Minute, RowLimit: 500000,
		ExtractDir: "extracts", ExtractHistory: true, Listen: "127.0.0.1:8099", WatchEvery: 30 * time.Second,
	}
}

// Load reads an env file. An empty path gives the defaults.
func Load(path string) (Config, error) {
	c := Defaults()
	if path == "" {
		return c, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return c, err
	}
	defer f.Close()
	vars, err := parse(f)
	if err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if err := c.apply(vars); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

func (c *Config) apply(v map[string]string) error {
	str := func(key string, dst *string) {
		if s, ok := v[key]; ok {
			*dst = s
		}
	}
	str("PROBE_DB", &c.DB)
	str("PROBE_RESORT", &c.Resort)
	str("PROBE_ORACLE_HOST", &c.OracleHost)
	str("PROBE_ORACLE_SERVICE", &c.OracleService)
	str("PROBE_ORACLE_USER", &c.OracleUser)
	str("PROBE_ORACLE_INIT", &c.OracleInit)
	str("PROBE_OPERA_APP_USER", &c.OperaAppUser)
	str("PROBE_QUERY_DIR", &c.QueryDir)
	str("PROBE_EXTRACT_DIR", &c.ExtractDir)
	str("PROBE_LISTEN", &c.Listen)
	str("PROBE_TLS_CERT", &c.TLSCert)
	str("PROBE_TLS_KEY", &c.TLSKey)
	str("PROBE_BRIDGE_DIR", &c.BridgeDir)
	str("PROBE_WATCH_DIR", &c.WatchDir)
	c.OraclePassword = tool.Secret(v["PROBE_ORACLE_PASSWORD"])
	c.OperaAppPassword = tool.Secret(v["PROBE_OPERA_APP_PASSWORD"])
	if s, ok := v["PROBE_ORACLE_PORT"]; ok {
		n, err := strconv.Atoi(s)
		if err != nil || n <= 0 || n > 65535 {
			return fmt.Errorf("PROBE_ORACLE_PORT: not a port number")
		}
		c.OraclePort = n
	}
	if s, ok := v["PROBE_ROW_LIMIT"]; ok {
		n, err := strconv.Atoi(s)
		if err != nil || n <= 0 {
			return fmt.Errorf("PROBE_ROW_LIMIT: not a positive number")
		}
		c.RowLimit = n
	}
	for key, dst := range map[string]*time.Duration{"PROBE_QUERY_TIMEOUT": &c.QueryTimeout, "PROBE_WATCH_EVERY": &c.WatchEvery} {
		if s, ok := v[key]; ok {
			d, err := time.ParseDuration(s)
			if err != nil || d <= 0 {
				return fmt.Errorf("%s: not a duration such as 30s or 5m", key)
			}
			*dst = d
		}
	}
	if s, ok := v["PROBE_EXTRACT_HISTORY"]; ok {
		b, err := strconv.ParseBool(s)
		if err != nil {
			return fmt.Errorf("PROBE_EXTRACT_HISTORY: true or false")
		}
		c.ExtractHistory = b
	}
	if s := strings.TrimSpace(v["PROBE_ALLOW"]); s != "" {
		for _, part := range strings.Split(s, ",") {
			part = strings.TrimSpace(part)
			if !strings.Contains(part, "/") {
				a, err := netip.ParseAddr(part)
				if err != nil {
					return fmt.Errorf("PROBE_ALLOW: %q is not an address or CIDR", part)
				}
				c.Allow = append(c.Allow, netip.PrefixFrom(a, a.BitLen()))
				continue
			}
			p, err := netip.ParsePrefix(part)
			if err != nil {
				return fmt.Errorf("PROBE_ALLOW: %q is not an address or CIDR", part)
			}
			c.Allow = append(c.Allow, p)
		}
	}
	if s := strings.TrimSpace(v["PROBE_BLOCK_EXCLUDE"]); s != "" {
		for _, part := range strings.Split(s, ",") {
			part = strings.ToUpper(strings.Trim(strings.TrimSpace(part), "'"))
			if !statusCode.MatchString(part) {
				return fmt.Errorf("PROBE_BLOCK_EXCLUDE: %q is not a status code (letters, digits, _ or -)", part)
			}
			c.BlockExclude = append(c.BlockExclude, part)
		}
	}
	switch c.OracleInit {
	case "none", "pms_p":
	default:
		return fmt.Errorf("PROBE_ORACLE_INIT: none or pms_p")
	}
	if (c.TLSCert == "") != (c.TLSKey == "") {
		return fmt.Errorf("PROBE_TLS_CERT and PROBE_TLS_KEY go together")
	}
	return nil
}

// statusCode is what a block booking status may hold; the codes go into the count query as
// literals, so nothing else is accepted.
var statusCode = regexp.MustCompile(`^[A-Z0-9_-]{1,20}$`)

// OracleReady tells what is missing to connect to Oracle.
func (c Config) OracleReady() error {
	var missing []string
	for k, v := range map[string]string{"PROBE_ORACLE_HOST": c.OracleHost, "PROBE_ORACLE_SERVICE": c.OracleService,
		"PROBE_ORACLE_USER": c.OracleUser, "PROBE_RESORT": c.Resort} {
		if v == "" {
			missing = append(missing, k)
		}
	}
	if c.OraclePassword.IsEmpty() {
		missing = append(missing, "PROBE_ORACLE_PASSWORD")
	}
	if c.OracleInit == "pms_p" && (c.OperaAppUser == "" || c.OperaAppPassword.IsEmpty()) {
		missing = append(missing, "PROBE_OPERA_APP_USER/PROBE_OPERA_APP_PASSWORD")
	}
	slices.Sort(missing)
	if len(missing) > 0 {
		return fmt.Errorf("missing setting(s): %s", strings.Join(missing, ", "))
	}
	return nil
}

// parse reads KEY=VALUE lines like the tool's .env reader (blank and # lines skipped, quotes
// allowed, " #" starts a comment on an unquoted value).
func parse(r io.Reader) (map[string]string, error) {
	vars := map[string]string{}
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if n == 1 {
			line = strings.TrimPrefix(line, "\xef\xbb\xbf")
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
		value = strings.TrimSpace(value)
		if value != "" && (value[0] == '"' || value[0] == '\'') {
			end := strings.IndexByte(value[1:], value[0])
			if end < 0 {
				return nil, fmt.Errorf("line %d (%s): unterminated quote", n, key)
			}
			value = value[1 : end+1]
		} else if i := strings.Index(value, " #"); i >= 0 {
			value = strings.TrimSpace(value[:i])
		}
		vars[key] = value
	}
	return vars, sc.Err()
}
