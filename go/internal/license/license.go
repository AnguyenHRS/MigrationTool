// Package license checks the tool's licence (phase 30a, decisions.md 2026-11-20): a code signed
// with Ed25519 by the generator (licgen, phase 30b) that names one OPERA Cloud hotel code, one
// machine and a period of dates. The app holds only the public key, so a code cannot be made or
// changed without the generator's private key.
package license

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Prefix starts every licence code; the digit is the format version.
const Prefix = "V5OC1-"

// DateFormat is the format of From, To and Issued.
const DateFormat = "2006-01-02"

// WarnDays: the app and CLI warn when this many days or fewer are left (user, 2026-11-20).
const WarnDays = 3

// Licence is what a code grants. It is signed as its JSON, so field names never change.
type Licence struct {
	V        int    `json:"v"`
	ID       string `json:"id"`       // the generator's number for this licence
	Customer string `json:"customer"` // shown on the Connect screen
	Hotel    string `json:"hotel"`    // OPERA Cloud hotel code, as OHIP_HOTEL_ID
	Machine  string `json:"machine"`  // MachineCode of the PC
	From     string `json:"from"`     // first day, inclusive
	To       string `json:"to"`       // last day, inclusive
	Issued   string `json:"issued"`
}

// Errors of Decode and Check. Their text names the reason, never the code.
var (
	ErrFormat    = errors.New("the licence code is not valid")
	ErrSignature = errors.New("the licence code is not genuine or was changed")
	ErrNoKey     = errors.New("this build has no licence key")
)

var machineRe = regexp.MustCompile(`^[A-Z2-7]{4}(-[A-Z2-7]{4}){3}$`)

// Validate checks the fields, so a code with a bad date or an empty hotel is never issued.
func (l Licence) Validate() error {
	var errs []error
	if l.V != 1 {
		errs = append(errs, fmt.Errorf("version %d is not supported", l.V))
	}
	if strings.TrimSpace(l.ID) == "" {
		errs = append(errs, errors.New("id is empty"))
	}
	if strings.TrimSpace(l.Hotel) == "" {
		errs = append(errs, errors.New("hotel is empty"))
	}
	if !machineRe.MatchString(l.Machine) {
		errs = append(errs, errors.New("machine code must look like XXXX-XXXX-XXXX-XXXX"))
	}
	from, err1 := time.Parse(DateFormat, l.From)
	to, err2 := time.Parse(DateFormat, l.To)
	if err1 != nil || err2 != nil {
		errs = append(errs, errors.New("from and to must be dates YYYY-MM-DD"))
	} else if to.Before(from) {
		errs = append(errs, errors.New("to is before from"))
	}
	if _, err := time.Parse(DateFormat, l.Issued); err != nil {
		errs = append(errs, errors.New("issued must be a date YYYY-MM-DD"))
	}
	return errors.Join(errs...)
}

// Encode signs l and returns its code. Only the generator holds priv.
func Encode(l Licence, priv ed25519.PrivateKey) (string, error) {
	if err := l.Validate(); err != nil {
		return "", err
	}
	if len(priv) != ed25519.PrivateKeySize {
		return "", errors.New("the private key is not an Ed25519 key")
	}
	payload, err := json.Marshal(l)
	if err != nil {
		return "", err
	}
	sig := ed25519.Sign(priv, payload)
	return Prefix + base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// Decode checks the signature of code and returns its licence. Spaces and line breaks are
// ignored, as a pasted code may be wrapped.
func Decode(code string, pub ed25519.PublicKey) (Licence, error) {
	if len(pub) != ed25519.PublicKeySize {
		return Licence{}, ErrNoKey
	}
	code = strings.Join(strings.Fields(code), "")
	body, ok := strings.CutPrefix(code, Prefix)
	if !ok {
		return Licence{}, ErrFormat
	}
	p64, s64, ok := strings.Cut(body, ".")
	if !ok {
		return Licence{}, ErrFormat
	}
	payload, err1 := base64.RawURLEncoding.DecodeString(p64)
	sig, err2 := base64.RawURLEncoding.DecodeString(s64)
	if err1 != nil || err2 != nil || len(sig) != ed25519.SignatureSize {
		return Licence{}, ErrFormat
	}
	if !ed25519.Verify(pub, payload, sig) {
		return Licence{}, ErrSignature
	}
	var l Licence
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&l); err != nil {
		return Licence{}, ErrFormat
	}
	if err := l.Validate(); err != nil {
		return Licence{}, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	return l, nil
}

// Status is what the app and CLI show of a licence. It never holds the code.
type Status struct {
	ID       string `json:"id"`
	Customer string `json:"customer"`
	Hotel    string `json:"hotel"`
	From     string `json:"from"`
	To       string `json:"to"`
	DaysLeft int    `json:"daysLeft"` // days after today up to To; 0 = the last day
	Warn     bool   `json:"warn"`     // DaysLeft <= WarnDays
}

// CheckError is a licence that does not open the tool here; Reason is shown to the user.
type CheckError struct {
	Reason string
}

func (e *CheckError) Error() string { return e.Reason }

// clockSlack: the PC clock may be this much behind the latest time seen before (time zones,
// a small clock correction) without counting as turned back.
const clockSlack = 26 * time.Hour

// Check tells whether l opens the tool for hotel on machine at now. seen is the latest time
// the tool saw before (local clock or OPERA Cloud's Date header); a clock behind it was
// turned back.
func Check(l Licence, hotel, machine string, now, seen time.Time) (Status, error) {
	st := Status{ID: l.ID, Customer: l.Customer, Hotel: l.Hotel, From: l.From, To: l.To}
	if !strings.EqualFold(strings.TrimSpace(hotel), strings.TrimSpace(l.Hotel)) {
		if strings.TrimSpace(hotel) == "" {
			return st, &CheckError{"the hotel's .env has no OHIP_HOTEL_ID; the licence is for hotel " + l.Hotel}
		}
		return st, &CheckError{fmt.Sprintf("the licence is for hotel %s, not %s", l.Hotel, hotel)}
	}
	if l.Machine != machine {
		return st, &CheckError{"the licence is for another machine (this machine: " + machine + ")"}
	}
	from, _ := time.ParseInLocation(DateFormat, l.From, now.Location())
	to, _ := time.ParseInLocation(DateFormat, l.To, now.Location())
	ended := &CheckError{"the licence for hotel " + l.Hotel + " ended on " + l.To}
	// A day seen after the end (OPERA Cloud's date) ends it, whatever the PC clock says.
	if !seen.IsZero() && day(seen.In(now.Location())).After(to.AddDate(0, 0, 1)) {
		return st, ended
	}
	if !seen.IsZero() && now.Before(seen.Add(-clockSlack)) {
		return st, &CheckError{fmt.Sprintf("the PC date %s is behind the last date the tool saw (%s); set the clock right",
			now.Format(DateFormat), seen.Format(DateFormat))}
	}
	today := day(now)
	if today.Before(from) {
		return st, &CheckError{"the licence starts on " + l.From}
	}
	if today.After(to) {
		return st, ended
	}
	st.DaysLeft = int(to.Sub(today).Hours()/24 + 0.5)
	st.Warn = st.DaysLeft <= WarnDays
	return st, nil
}

// Warning is the line shown when a licence is close to its end ("" when not).
func (s Status) Warning() string {
	if !s.Warn {
		return ""
	}
	switch s.DaysLeft {
	case 0:
		return "the licence ends today (" + s.To + ")"
	case 1:
		return "the licence ends tomorrow (" + s.To + ")"
	}
	return fmt.Sprintf("the licence ends in %d days, on %s", s.DaysLeft, s.To)
}

func day(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}
