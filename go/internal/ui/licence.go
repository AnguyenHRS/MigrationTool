package ui

import (
	"errors"
	"strings"

	"oxi2ohip/internal/cli"
	"oxi2ohip/internal/license"
)

// The licence in the app (phase 30c). The CLI refuses every command without a licence (30a);
// the app also has functions that run no command (mapping editor, Excel, file moves, the AI
// assistant, settings), so every bound function that does work starts with a.licensed(). The
// Connect screen shows the licence block (Licence, InstallLicence), which works without one.
// TestEveryMethodGated keeps each new bound function to that rule.

// licenceInstall checks a code and saves it in the hotel folder. Only tests replace it.
var licenceInstall = func(envPath, code string) (license.Status, error) {
	return license.Default().Install(envPath, code)
}

// machineCode is this PC's machine code. Only tests replace it.
var machineCode = license.MachineCode

// LicenceState is what the Connect screen shows of the selected hotel's licence. It never holds
// the licence code.
type LicenceState struct {
	Machine string          `json:"machine"` // this PC's machine code, for the licence request
	Open    bool            `json:"open"`    // the licence opens the tool for this hotel now
	Reason  string          `json:"reason"`  // why not ("" when open)
	Status  *license.Status `json:"status,omitempty"`
	Warning string          `json:"warning"` // the 3-day line ("" when not close to the end)
}

// licenceEnv is the .env whose hotel the licence must name: the selected hotel's.
func (a *App) licenceEnv() (string, error) {
	a.mu.Lock()
	on, h, env := a.hotelsOn, a.hotel, a.paths.Env
	a.mu.Unlock()
	if on && h == nil {
		return "", errors.New("no hotel selected: pick or add a hotel on Home")
	}
	return a.abs(env), nil
}

// licensed refuses the call when the selected hotel's licence does not open the tool here. It
// records the latest time seen like a finished CLI command does.
func (a *App) licensed() error {
	env, err := a.licenceEnv()
	if err != nil {
		return err
	}
	_, done, err := cli.LicenceGate(env)
	if err != nil {
		return errors.New("licence: " + err.Error())
	}
	done()
	return nil
}

// Licence is the selected hotel's licence for the Connect screen; it works without a licence.
func (a *App) Licence() LicenceState {
	st := LicenceState{Machine: a.machine()}
	env, err := a.licenceEnv()
	if err != nil {
		st.Reason = err.Error()
		return st
	}
	s, done, err := cli.LicenceGate(env)
	return licenceState(st, s, done, err)
}

// InstallLicence checks a licence code and, when it fits the selected hotel and this PC, saves
// it in the hotel folder. The code is never logged or returned.
func (a *App) InstallLicence(code string) (LicenceState, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return a.Licence(), errors.New("enter the licence code")
	}
	env, err := a.licenceEnv()
	if err != nil {
		return a.Licence(), err
	}
	if _, err := licenceInstall(env, code); err != nil {
		return a.Licence(), errors.New("licence not installed: " + err.Error())
	}
	return a.Licence(), nil
}

func (a *App) machine() string {
	m, err := machineCode()
	if err != nil {
		return "unknown (" + err.Error() + ")"
	}
	return m
}

// licenceState fills st from one gate check. A refused licence that still decoded (another
// hotel, ended) keeps its status, so the screen can say which licence it is.
func licenceState(st LicenceState, s license.Status, done func(), err error) LicenceState {
	if s.ID != "" {
		st.Status = &s
	}
	if err != nil {
		st.Reason = err.Error()
		return st
	}
	done()
	st.Open = true
	st.Warning = s.Warning()
	return st
}
