// Package issuer makes V5OC licence codes (phase 30b): the key pair, issuing a code with the
// private key, checking a code and the log of every code issued. The CLI (cmd/licgen) and the
// GUI (cmd/licgen-gui) both use it, so they make the same code for the same input.
//
// The key folder (default %USERPROFILE%\.v5oc-license) holds private.key, public.key and
// issued.csv. It must stay outside the repository: whoever has private.key can make licences.
package issuer

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"oxi2ohip/internal/license"
)

// File names in the key folder.
const (
	PrivateFile = "private.key"
	PublicFile  = "public.key"
	LogFile     = "issued.csv"
)

// DefaultDir is the key folder: LICGEN_DIR when set, else .v5oc-license in the user's home.
func DefaultDir() (string, error) {
	if d := os.Getenv("LICGEN_DIR"); d != "" {
		return d, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".v5oc-license"), nil
}

// Keygen makes a new key pair in dir and returns the public key as hex. It never replaces an
// existing private key: codes already given out would stop working with a new build.
func Keygen(dir string) (string, error) {
	priv := filepath.Join(dir, PrivateFile)
	if _, err := os.Stat(priv); err == nil {
		return "", fmt.Errorf("%s already exists; a new key would make every licence issued so far invalid", priv)
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(priv, []byte(hex.EncodeToString(key)+"\n"), 0o600); err != nil {
		return "", err
	}
	pubHex := hex.EncodeToString(pub)
	if err := os.WriteFile(filepath.Join(dir, PublicFile), []byte(pubHex+"\n"), 0o644); err != nil {
		return "", err
	}
	return pubHex, nil
}

func readHex(path string, size int) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%s not found: run `licgen keygen` first", path)
	}
	if err != nil {
		return nil, err
	}
	b, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(b) != size {
		return nil, fmt.Errorf("%s is not a key made by licgen", path)
	}
	return b, nil
}

// PublicKey reads the public key of dir.
func PublicKey(dir string) (ed25519.PublicKey, error) {
	b, err := readHex(filepath.Join(dir, PublicFile), ed25519.PublicKeySize)
	return ed25519.PublicKey(b), err
}

func privateKey(dir string) (ed25519.PrivateKey, error) {
	b, err := readHex(filepath.Join(dir, PrivateFile), ed25519.PrivateKeySize)
	if err != nil {
		return nil, err
	}
	key := ed25519.PrivateKey(b)
	// The two files must belong together, or the app would refuse every code issued.
	pub, err := PublicKey(dir)
	if err != nil {
		return nil, err
	}
	if !pub.Equal(key.Public()) {
		return nil, fmt.Errorf("%s and %s are not one key pair", PrivateFile, PublicFile)
	}
	return key, nil
}

// Request is what the user types to issue a licence.
type Request struct {
	Customer string `json:"customer"`
	Hotel    string `json:"hotel"`
	Machine  string `json:"machine"`
	From     string `json:"from"`
	To       string `json:"to"`
}

// Issued is one row of the log.
type Issued struct {
	ID       string `json:"id"`
	Issued   string `json:"issued"`
	Customer string `json:"customer"`
	Hotel    string `json:"hotel"`
	Machine  string `json:"machine"`
	From     string `json:"from"`
	To       string `json:"to"`
	Code     string `json:"code"`
}

var logHeader = []string{"id", "issued", "customer", "hotel", "machine", "from", "to", "code"}

func (i Issued) row() []string {
	return []string{i.ID, i.Issued, i.Customer, i.Hotel, i.Machine, i.From, i.To, i.Code}
}

// Issue signs a licence for r, writes it to the log and returns it. The ID is
// L-<issue date>-<number of that day>.
func Issue(dir string, r Request, now time.Time) (Issued, error) {
	key, err := privateKey(dir)
	if err != nil {
		return Issued{}, err
	}
	rows, err := List(dir)
	if err != nil {
		return Issued{}, err
	}
	today := now.Format(license.DateFormat)
	n := 1
	for _, row := range rows {
		if row.Issued == today {
			n++
		}
	}
	l := license.Licence{
		V:        1,
		ID:       fmt.Sprintf("L-%s-%03d", now.Format("20060102"), n),
		Customer: strings.TrimSpace(r.Customer),
		Hotel:    strings.ToUpper(strings.TrimSpace(r.Hotel)),
		Machine:  strings.ToUpper(strings.TrimSpace(r.Machine)),
		From:     strings.TrimSpace(r.From),
		To:       strings.TrimSpace(r.To),
		Issued:   today,
	}
	code, err := license.Encode(l, key)
	if err != nil {
		return Issued{}, err
	}
	out := Issued{ID: l.ID, Issued: l.Issued, Customer: l.Customer, Hotel: l.Hotel, Machine: l.Machine, From: l.From, To: l.To, Code: code}
	if err := appendLog(dir, out, len(rows) == 0); err != nil {
		return Issued{}, fmt.Errorf("licence made but not logged: %w", err)
	}
	return out, nil
}

func appendLog(dir string, i Issued, header bool) error {
	path := filepath.Join(dir, LogFile)
	if _, err := os.Stat(path); err != nil {
		header = true
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	w := csv.NewWriter(f)
	if header {
		w.Write(logHeader)
	}
	w.Write(i.row())
	w.Flush()
	if err := w.Error(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// List reads the log, oldest first (empty when nothing was issued yet).
func List(dir string) ([]Issued, error) {
	f, err := os.Open(filepath.Join(dir, LogFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.FieldsPerRecord = len(logHeader)
	var out []Issued
	for first := true; ; first = false {
		rec, err := r.Read()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", LogFile, err)
		}
		if first && rec[0] == logHeader[0] {
			continue
		}
		out = append(out, Issued{rec[0], rec[1], rec[2], rec[3], rec[4], rec[5], rec[6], rec[7]})
	}
}

// Verify checks code with the public key of dir and returns what it grants.
func Verify(dir, code string) (license.Licence, error) {
	pub, err := PublicKey(dir)
	if err != nil {
		return license.Licence{}, err
	}
	return license.Decode(code, pub)
}

// AppKey tells how the app's built-in key relates to the key of dir: "match", "none" (the
// app has no key yet) or "other" (codes from here would be refused by this build).
func AppKey(dir string) string {
	pub, err := PublicKey(dir)
	switch {
	case license.BuiltInKeyHex() == "":
		return "none"
	case err == nil && hex.EncodeToString(pub) == license.BuiltInKeyHex():
		return "match"
	}
	return "other"
}
