package license

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"oxi2ohip/internal/config"
)

// FileName is the licence file, kept in the hotel folder next to its .env.
const FileName = "license.key"

// FilePath is the licence file of the hotel whose .env is at envPath.
func FilePath(envPath string) string { return filepath.Join(filepath.Dir(envPath), FileName) }

// Gate opens the tool for one command: it reads the hotel's licence file and checks it
// against the hotel code in the .env, this machine and the date. The zero value is not
// useful; use Default.
type Gate struct {
	PublicKey ed25519.PublicKey
	SeenPath  string // where the latest time seen is kept per licence ("" = not kept)
	Now       func() time.Time
	Machine   func() (string, error)
}

// Default is the gate of this build: the public key built in and the user's config folder.
func Default() Gate {
	seen := ""
	if dir, err := os.UserConfigDir(); err == nil {
		seen = filepath.Join(dir, "oxi2ohip", "license-seen.json")
	}
	return Gate{PublicKey: builtInKey(), SeenPath: seen, Now: time.Now, Machine: MachineCode}
}

// Open checks the licence of the hotel whose .env is at envPath. On success the returned
// close records the latest time seen (the clock now, or a later OPERA Cloud Date); the caller
// runs it when the command ends, so a run under way finishes past the end date and the next
// command is refused.
func (g Gate) Open(envPath string) (Status, func(), error) {
	noop := func() {}
	raw, err := os.ReadFile(FilePath(envPath))
	if errors.Is(err, os.ErrNotExist) {
		return Status{}, noop, &CheckError{"no licence for this hotel: enter the licence code on the Connect screen (machine code " + g.machineOrBlank() + ")"}
	}
	if err != nil {
		return Status{}, noop, fmt.Errorf("licence file: %w", err)
	}
	return g.check(string(raw), envPath)
}

// Install checks code like Open would and, when it fits this hotel and machine, writes it to
// the hotel's licence file. A code whose period has not started or has ended is refused.
func (g Gate) Install(envPath, code string) (Status, error) {
	st, _, err := g.check(code, envPath)
	if err != nil {
		return st, err
	}
	if err := os.WriteFile(FilePath(envPath), []byte(code+"\n"), 0o600); err != nil {
		return st, fmt.Errorf("save the licence: %w", err)
	}
	return st, nil
}

func (g Gate) check(code, envPath string) (Status, func(), error) {
	noop := func() {}
	l, err := Decode(code, g.PublicKey)
	if err != nil {
		return Status{}, noop, err
	}
	env, err := config.ReadEnvStatus(envPath)
	if err != nil {
		return Status{}, noop, err
	}
	machine, err := g.Machine()
	if err != nil {
		return Status{}, noop, fmt.Errorf("machine code: %w", err)
	}
	now := g.Now()
	seen := g.loadSeen(l.ID)
	st, err := Check(l, env.HotelID, machine, now, seen)
	if err != nil {
		return st, noop, err
	}
	return st, func() { g.recordSeen(l.ID, latest(g.Now(), ServerTime())) }, nil
}

func (g Gate) machineOrBlank() string {
	if g.Machine == nil {
		return "unknown"
	}
	m, err := g.Machine()
	if err != nil {
		return "unknown"
	}
	return m
}

// seenFile maps licence ID -> latest time seen (RFC 3339). Losing it only loses the clock check.
func (g Gate) readSeen() map[string]string {
	m := map[string]string{}
	if g.SeenPath == "" {
		return m
	}
	if b, err := os.ReadFile(g.SeenPath); err == nil {
		json.Unmarshal(b, &m)
	}
	return m
}

func (g Gate) loadSeen(id string) time.Time {
	t, _ := time.Parse(time.RFC3339, g.readSeen()[id])
	return t
}

func (g Gate) recordSeen(id string, t time.Time) {
	if g.SeenPath == "" || t.IsZero() {
		return
	}
	m := g.readSeen()
	if old, err := time.Parse(time.RFC3339, m[id]); err == nil && !t.After(old) {
		return
	}
	m[id] = t.UTC().Format(time.RFC3339)
	b, _ := json.MarshalIndent(m, "", "  ")
	if os.MkdirAll(filepath.Dir(g.SeenPath), 0o700) == nil {
		os.WriteFile(g.SeenPath, b, 0o600)
	}
}

func latest(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// The latest Date header OPERA Cloud sent in this process: Oracle's clock, which the PC's
// clock cannot move.
var (
	serverMu  sync.Mutex
	serverMax time.Time
)

// ObserveServer keeps t when it is later than any server time seen so far.
func ObserveServer(t time.Time) {
	serverMu.Lock()
	defer serverMu.Unlock()
	if t.After(serverMax) {
		serverMax = t
	}
}

// ServerTime is the latest server time seen in this process (zero when none).
func ServerTime() time.Time {
	serverMu.Lock()
	defer serverMu.Unlock()
	return serverMax
}

// ServerDate wraps a transport so every answer's Date header is observed.
func ServerDate(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return serverDate{base}
}

type serverDate struct{ base http.RoundTripper }

func (s serverDate) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := s.base.RoundTrip(req)
	if resp != nil {
		if t, perr := http.ParseTime(resp.Header.Get("Date")); perr == nil {
			ObserveServer(t)
		}
	}
	return resp, err
}
