package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"oxi2ohip/internal/config"
)

// PostingSettings are the settings every migration posting uses (Connection screen, phase 16c):
// the OPERA Cloud cashier and the payment method (the hotel's "deposit forward" method, so
// migrated money can be traced), and the day-use rate of due-outs (phase 18g). 0 and "" = not
// set. Fields are in sorted key order.
type PostingSettings struct {
	CashierID       int    `json:"cashierId"`
	DueOutRate      string `json:"dueOutRatePlanCode"` // in-house stays departing on the business date; "" = Ignore
	PaymentMethod   string `json:"migrationPaymentMethod"`
	TransactionCode string `json:"migrationTransactionCode"` // charges (guest ledger)
}

// PostingSettings reads them from the settings file.
func (a *App) PostingSettings() (PostingSettings, error) {
	s, err := config.LoadSettings(a.abs(a.paths.Settings))
	if err != nil {
		return PostingSettings{}, err
	}
	var p PostingSettings
	if s.CashierID != nil {
		p.CashierID = *s.CashierID
	}
	if s.DueOutRatePlanCode != nil {
		p.DueOutRate = *s.DueOutRatePlanCode
	}
	if s.MigrationPaymentMethod != nil {
		p.PaymentMethod = *s.MigrationPaymentMethod
	}
	if s.MigrationTransactionCode != nil {
		p.TransactionCode = *s.MigrationTransactionCode
	}
	return p, nil
}

// SetPostingSettings writes them into the settings file, every other key kept as it is (the
// file is created when missing); an empty value removes its key. The result is read back with
// the strict settings loader, so a file the commands would refuse is never left behind.
func (a *App) SetPostingSettings(p PostingSettings) (PostingSettings, error) {
	if p.CashierID < 0 {
		return PostingSettings{}, errors.New("the cashier ID is a positive number")
	}
	p.PaymentMethod = strings.ToUpper(strings.TrimSpace(p.PaymentMethod))
	p.TransactionCode = strings.TrimSpace(p.TransactionCode)
	p.DueOutRate = strings.ToUpper(strings.TrimSpace(p.DueOutRate))
	path := a.abs(a.paths.Settings)
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return PostingSettings{}, err
	}
	keys := map[string]json.RawMessage{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &keys); err != nil {
			return PostingSettings{}, fmt.Errorf("settings %s: %w", a.paths.Settings, err)
		}
	}
	set := func(key string, v any, empty bool) {
		if empty {
			delete(keys, key)
			return
		}
		b, _ := json.Marshal(v)
		keys[key] = b
	}
	set("cashierId", p.CashierID, p.CashierID == 0)
	set("dueOutRatePlanCode", p.DueOutRate, p.DueOutRate == "")
	set("migrationPaymentMethod", p.PaymentMethod, p.PaymentMethod == "")
	set("migrationTransactionCode", p.TransactionCode, p.TransactionCode == "")
	out, err := json.MarshalIndent(keys, "", "  ")
	if err != nil {
		return PostingSettings{}, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return PostingSettings{}, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".settings-*.tmp")
	if err != nil {
		return PostingSettings{}, err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(out, '\n')); err != nil {
		tmp.Close()
		return PostingSettings{}, err
	}
	if err := tmp.Close(); err != nil {
		return PostingSettings{}, err
	}
	if _, err := config.LoadSettings(tmp.Name()); err != nil {
		return PostingSettings{}, fmt.Errorf("settings not saved: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return PostingSettings{}, err
	}
	return a.PostingSettings()
}
