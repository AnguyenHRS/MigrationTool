package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/config"
	"oxi2ohip/internal/fsutil"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/transform"
)

// PostingSettings are the settings every migration posting uses (Connection screen, phase 16c):
// the OPERA Cloud cashier and the payment method (the hotel's "deposit forward" method, so
// migrated money can be traced), the day-use rate of due-outs (phase 18g), the payment method
// of reservations without one or whose card is not posted, and whether card numbers from the
// export are posted (phase 18i). 0 and "" = not set. Fields are in sorted key order.
type PostingSettings struct {
	CashierID            int    `json:"cashierId"`
	DefaultLanguage      string `json:"defaultLanguage"`      // empty person or address language in V5 (phase 23i)
	DefaultPaymentMethod string `json:"defaultPaymentMethod"` // no payment method in V5, or the card is not posted
	DueOutRate           string `json:"dueOutRatePlanCode"`   // in-house stays departing on the business date; "" = Ignore
	PaymentMethod        string `json:"migrationPaymentMethod"`
	TransactionCode      string `json:"migrationTransactionCode"` // charges (guest ledger)
	// PostCardNumbers is read here; only SetPostCardNumbers changes it (with the day code).
	PostCardNumbers bool `json:"postCardNumbers"`
	// V5IDKeywordType is the keyword type of the V5 profile ID on every profile (phase 22b);
	// "" = off.
	V5IDKeywordType string `json:"v5IdKeywordType"`
	// SharerOwnPMSID (phase 35e): a reservation whose PMSID is another reservation's (the
	// export copied the main leg's onto a sharer) is sent with its own ID. Off by default.
	SharerOwnPMSID bool `json:"sharerOwnPMSID"`
	// RetiredRoomTypes (phase 40l) are the V5 room types this hotel no longer sells (setting
	// retiredRoomTypes, phase 40h): left out of the rates. Each hotel keeps its own list, typed
	// here instead of in the settings file. Empty = none (the key is removed).
	RetiredRoomTypes []string `json:"retiredRoomTypes"`
}

// today is the system date the day code is computed from; tests replace it.
var today = time.Now

// PostingSettings reads them from the settings file.
func (a *App) PostingSettings() (PostingSettings, error) {
	if err := a.licensed(); err != nil {
		return PostingSettings{}, err
	}
	s, err := config.LoadSettings(a.abs(a.paths.Settings))
	if err != nil {
		return PostingSettings{}, err
	}
	var p PostingSettings
	if s.CashierID != nil {
		p.CashierID = *s.CashierID
	}
	if s.DefaultLanguage != nil {
		p.DefaultLanguage = *s.DefaultLanguage
	}
	if s.DefaultPaymentMethod != nil {
		p.DefaultPaymentMethod = *s.DefaultPaymentMethod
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
	p.PostCardNumbers = s.PostCardNumbers
	p.SharerOwnPMSID = s.SharerOwnPMSID
	if s.V5IDKeywordType != nil {
		p.V5IDKeywordType = *s.V5IDKeywordType
	}
	p.RetiredRoomTypes = append([]string{}, s.RetiredRoomTypes...) // never null for the screen
	return p, nil
}

// cleanRoomTypes trims and upper-cases the typed room types and drops empty and repeated ones,
// keeping the order they were typed in.
func cleanRoomTypes(in []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, c := range in {
		c = strings.ToUpper(strings.TrimSpace(c))
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	return out
}

// checkRetired refuses a retired room type that the hotel still has: one OPERA Cloud's
// snapshot lists or the room type mapping maps. The rates would refuse it anyway (rate.go
// retiredSplit); saying so at save time keeps a typo from failing every rate with that room.
// Without a snapshot only the mapping is checked.
func (a *App) checkRetired(codes []string, useDefault bool) error {
	if len(codes) == 0 {
		return nil
	}
	set, err := mapping.Load(a.abs(a.paths.Mapping))
	if err != nil {
		return err
	}
	var cat *catalogue.Catalogue
	if a.paths.Catalogue != "" {
		cat, _ = catalogue.Read(a.abs(a.paths.Catalogue)) // no snapshot: the mapping alone
	}
	res := transform.Resolver{Mapping: set, Catalogue: cat, UseDefault: useDefault}
	var live []string
	for _, c := range codes {
		if cloud, err := res.Code(roomTypesMapping, c); err == nil {
			live = append(live, c+" (OPERA Cloud "+cloud+")")
		}
	}
	if len(live) > 0 {
		return fmt.Errorf("not saved: still room types of this hotel: %s; remove them from the retired room types, or from the room type mapping", strings.Join(live, ", "))
	}
	return nil
}

// roomTypesMapping is the mapping file of room types (transform's mapRoomType).
const roomTypesMapping = "RoomTypesMapping"

// SetPostingSettings writes them into the settings file, every other key kept as it is (the
// file is created when missing); an empty value removes its key. postCardNumbers is left as
// it is: SetPostCardNumbers changes it.
func (a *App) SetPostingSettings(p PostingSettings) (PostingSettings, error) {
	if err := a.licensed(); err != nil {
		return PostingSettings{}, err
	}
	if p.CashierID < 0 {
		return PostingSettings{}, errors.New("the cashier ID is a positive number")
	}
	p.PaymentMethod = strings.ToUpper(strings.TrimSpace(p.PaymentMethod))
	p.DefaultPaymentMethod = strings.ToUpper(strings.TrimSpace(p.DefaultPaymentMethod))
	p.DefaultLanguage = strings.ToUpper(strings.TrimSpace(p.DefaultLanguage))
	p.TransactionCode = strings.TrimSpace(p.TransactionCode)
	p.DueOutRate = strings.ToUpper(strings.TrimSpace(p.DueOutRate))
	p.V5IDKeywordType = strings.ToUpper(strings.TrimSpace(p.V5IDKeywordType))
	p.RetiredRoomTypes = cleanRoomTypes(p.RetiredRoomTypes)
	s, err := config.LoadSettings(a.abs(a.paths.Settings))
	if err != nil {
		return PostingSettings{}, err
	}
	if err := a.checkRetired(p.RetiredRoomTypes, s.UseDefaultMappingValue); err != nil {
		return PostingSettings{}, err
	}
	err = a.updateSettings(func(set func(key string, v any, empty bool)) {
		set("cashierId", p.CashierID, p.CashierID == 0)
		set("defaultLanguage", p.DefaultLanguage, p.DefaultLanguage == "")
		set("defaultPaymentMethod", p.DefaultPaymentMethod, p.DefaultPaymentMethod == "")
		set("dueOutRatePlanCode", p.DueOutRate, p.DueOutRate == "")
		set("migrationPaymentMethod", p.PaymentMethod, p.PaymentMethod == "")
		set("migrationTransactionCode", p.TransactionCode, p.TransactionCode == "")
		set("v5IdKeywordType", p.V5IDKeywordType, p.V5IDKeywordType == "")
		set("sharerOwnPMSID", true, !p.SharerOwnPMSID) // off = key removed (the default)
		set("retiredRoomTypes", p.RetiredRoomTypes, len(p.RetiredRoomTypes) == 0)
	})
	if err != nil {
		return PostingSettings{}, err
	}
	return a.PostingSettings()
}

// CheckPostingSettings checks the saved posting settings against OPERA Cloud's lists of values
// (`settings check`, phase 23f; read-only). Step 1 runs it once the connection test passed and
// after a save of the Migration postings card. It blocks nothing: exit 1 only names the values
// that are not in OPERA Cloud. OPERA Cloud's child buckets it reads are saved when they changed
// (phase 26a, syncChildBuckets).
func (a *App) CheckPostingSettings() (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	r, err := a.command(context.Background(), nil, "settings", "check")
	if err != nil {
		return r, err
	}
	return a.syncChildBuckets(r), nil
}

// SetPostCardNumbers switches the setting postCardNumbers (decisions.md 2026-10-31). Switching
// it on asks for the day code, computed from the system date (year + month×3 + day×2), so
// card numbers are not posted by a click alone; switching it off needs no code. A wrong code
// changes nothing, and the right code is never shown.
func (a *App) SetPostCardNumbers(on bool, code string) (PostingSettings, error) {
	if err := a.licensed(); err != nil {
		return PostingSettings{}, err
	}
	if on && config.CheckDayCode(code, today()) != nil {
		return PostingSettings{}, errors.New("the code is not right; card numbers stay off")
	}
	err := a.updateSettings(func(set func(key string, v any, empty bool)) {
		set("postCardNumbers", true, !on)
	})
	if err != nil {
		return PostingSettings{}, err
	}
	return a.PostingSettings()
}

// updateSettings changes keys of the settings file, every other key kept as it is (the file is
// created when missing); set with empty true removes the key. The result is read back with the
// strict settings loader, so a file the commands would refuse is never left behind.
func (a *App) updateSettings(change func(set func(key string, v any, empty bool))) error {
	path := a.abs(a.paths.Settings)
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	keys := map[string]json.RawMessage{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &keys); err != nil {
			return fmt.Errorf("settings %s: %w", a.paths.Settings, err)
		}
	}
	change(func(key string, v any, empty bool) {
		if empty {
			delete(keys, key)
			return
		}
		b, _ := json.Marshal(v)
		keys[key] = b
	})
	out, err := json.MarshalIndent(keys, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteAtomicChecked(path, append(out, '\n'), 0o644, func(tmp string) error {
		if _, err := config.LoadSettings(tmp); err != nil {
			return fmt.Errorf("settings not saved: %w", err)
		}
		return nil
	})
}
