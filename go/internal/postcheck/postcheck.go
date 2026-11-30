// Package postcheck checks the Migration postings settings (Connect, phase 23f) against
// OPERA Cloud's lists of values: each value is named in OPERA Cloud, not there, not set, or
// not checked because its list could not be read. The check blocks nothing; preflight and
// the utilities' checks still decide at the post (decisions.md 2026-11-14).
package postcheck

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/ohip"
)

// The lists the settings are checked against.
const (
	ListCashiers         = "cashiers"
	ListKeywordTypes     = "keywordTypes"
	ListLanguageCodes    = "languageCodes"
	ListPaymentMethods   = "paymentMethods"
	ListRatePlans        = "ratePlans"
	ListTransactionCodes = "transactionCodes"
)

// Statuses of a field.
const (
	StatusOK         = "ok"
	StatusNotInCloud = "notInCloud"
	StatusEmpty      = "empty"
	StatusUnread     = "unread"
)

// Field is the check of one setting. Fields are in sorted key order (JSON output).
type Field struct {
	Cloud   *[][]int `json:"cloud,omitempty"` // childBuckets only: OPERA Cloud's buckets
	Fix     string   `json:"fix,omitempty"`   // set for notInCloud, differs and notLoaded
	Key     string   `json:"key"`             // the settings key
	Label   string   `json:"label"`           // as on the Migration postings card
	List    string   `json:"list"`
	Message string   `json:"message"`
	Status  string   `json:"status"`
	Value   string   `json:"value"`
}

// Lists holds the codes read from OPERA Cloud (code -> description) and, for a list that could
// not be read, its reason. A list absent from both was not needed (all its fields empty).
type Lists struct {
	Codes  map[string]map[string]string
	Errors map[string]string
}

// field describes one setting: its list, and what is not sent while it is empty.
type field struct {
	key, label, list, empty string
	value                   func(config.Settings) string
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// fields is the card's order.
var fields = []field{
	{"cashierId", "Cashier ID", ListCashiers,
		"no cashier: deposit, guest and AR ledger lines are not posted",
		func(s config.Settings) string {
			if s.CashierID == nil || *s.CashierID == 0 {
				return ""
			}
			return strconv.Itoa(*s.CashierID)
		}},
	{"migrationPaymentMethod", "Deposit Payment Forward", ListPaymentMethods,
		"no payment method: deposits and guest-ledger credits are not posted",
		func(s config.Settings) string { return str(s.MigrationPaymentMethod) }},
	{"migrationTransactionCode", "Transaction code (charges)", ListTransactionCodes,
		"no transaction code: guest-ledger charges are not posted",
		func(s config.Settings) string { return str(s.MigrationTransactionCode) }},
	{"dueOutRatePlanCode", "Day-use rate (due-outs)", ListRatePlans,
		"no day-use rate: in-house stays departing on the business date are skipped",
		func(s config.Settings) string { return str(s.DueOutRatePlanCode) }},
	{"defaultPaymentMethod", "Default payment method (reservations)", ListPaymentMethods,
		"no default payment method: a reservation without one, or whose card is not posted, is an error",
		func(s config.Settings) string { return str(s.DefaultPaymentMethod) }},
	{"defaultLanguage", "Default language (profiles)", ListLanguageCodes,
		"no default language: a profile whose language or address language is empty in V5 is an error",
		func(s config.Settings) string { return str(s.DefaultLanguage) }},
	{"v5IdKeywordType", "Keyword Type", ListKeywordTypes,
		"no keyword type: profiles get no V5 ID keyword and the duplicate search does not look for one",
		func(s config.Settings) string { return str(s.V5IDKeywordType) }},
}

// listNames are the words used in the messages.
var listNames = map[string]string{
	ListCashiers:         "cashiers",
	ListKeywordTypes:     "keyword types",
	ListLanguageCodes:    "language codes",
	ListPaymentMethods:   "payment methods",
	ListRatePlans:        "rate plans",
	ListTransactionCodes: "transaction codes",
}

// Needed returns the lists the set values are checked against, sorted, so empty fields cost no call.
func Needed(s config.Settings) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range fields {
		if f.value(s) != "" && !seen[f.list] {
			seen[f.list] = true
			out = append(out, f.list)
		}
	}
	sort.Strings(out)
	return out
}

// Check is pure: the settings and the lists in, one Field per setting out.
func Check(s config.Settings, l Lists) []Field {
	out := make([]Field, 0, len(fields))
	for _, f := range fields {
		v := f.value(s)
		r := Field{Key: f.key, Label: f.label, List: f.list, Value: v}
		codes, read := l.Codes[f.list]
		switch {
		case v == "":
			r.Status, r.Message = StatusEmpty, "not set: "+f.empty
		case l.Errors[f.list] != "" || !read:
			reason := l.Errors[f.list]
			if reason == "" {
				reason = "not read"
			}
			r.Status = StatusUnread
			r.Message = fmt.Sprintf("not checked: the %s could not be read from OPERA Cloud (%s)", listNames[f.list], reason)
		default:
			if desc, ok := codes[v]; ok {
				r.Status, r.Message = StatusOK, "in OPERA Cloud"
				if desc != "" {
					r.Message += ": " + desc
				}
				break
			}
			r.Status = StatusNotInCloud
			r.Message = fmt.Sprintf("%s is not one of the hotel's %s in OPERA Cloud", v, listNames[f.list])
			r.Fix = fmt.Sprintf("Edit Migration postings and enter one of the hotel's %s (%s), or create %s in OPERA Cloud first.", listNames[f.list], sample(f.list, codes), v)
		}
		out = append(out, r)
	}
	return out
}

// sampleSize bounds the codes named in a fix: a hotel has hundreds of transaction codes.
const sampleSize = 12

func sample(list string, codes map[string]string) string {
	if len(codes) == 0 {
		return "OPERA Cloud has none"
	}
	keys := make([]string, 0, len(codes))
	for k := range codes {
		keys = append(keys, k)
	}
	if list == ListCashiers { // numeric order, with the cashier's name
		sort.Slice(keys, func(i, j int) bool { a, _ := strconv.Atoi(keys[i]); b, _ := strconv.Atoi(keys[j]); return a < b })
	} else {
		sort.Strings(keys)
	}
	more := 0
	if len(keys) > sampleSize {
		more, keys = len(keys)-sampleSize, keys[:sampleSize]
	}
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k
		if list == ListCashiers && codes[k] != "" {
			parts[i] += " " + codes[k]
		}
	}
	s := strings.Join(parts, ", ")
	if more > 0 {
		s += fmt.Sprintf(" and %d more", more)
	}
	return s
}

// HasNotInCloud tells whether a value is not in OPERA Cloud (the CLI's exit 1).
func HasNotInCloud(fs []Field) bool {
	for _, f := range fs {
		if f.Status == StatusNotInCloud {
			return true
		}
	}
	return false
}

// readers are the read-only calls of each list. The cashiers come from getListOfValues
// Cashiers filtered on HotelCode (unfiltered, OHIP returns another hotel's cashiers;
// decisions.md 2026-11-30), the list the ledger utilities check since phase 16c.
var readers = map[string]func(context.Context, *ohip.Client) ([]ohip.ListItem, error){
	ListCashiers: func(ctx context.Context, c *ohip.Client) ([]ohip.ListItem, error) {
		return c.GetListOfValuesFor(ctx, "Cashiers", "HotelCode", c.HotelID())
	},
	ListKeywordTypes: func(ctx context.Context, c *ohip.Client) ([]ohip.ListItem, error) {
		return c.GetKeywordTypes(ctx)
	},
	// The language list the catalogue reads (getListOfValues LanguageCodes).
	ListLanguageCodes: func(ctx context.Context, c *ohip.Client) ([]ohip.ListItem, error) {
		return c.GetListOfValues(ctx, "LanguageCodes")
	},
	ListPaymentMethods: func(ctx context.Context, c *ohip.Client) ([]ohip.ListItem, error) {
		return c.GetHotelLOV(ctx, "getPaymentMethodsLOV")
	},
	ListRatePlans: func(ctx context.Context, c *ohip.Client) ([]ohip.ListItem, error) {
		return c.GetHotelLOV(ctx, "getRatePlansLOV")
	},
	ListTransactionCodes: func(ctx context.Context, c *ohip.Client) ([]ohip.ListItem, error) {
		return c.GetHotelLOV(ctx, "getTransactionCodesLOV")
	},
}

// Load reads the given lists at once. A list that fails is kept in Errors with its reason
// and never stops the others.
func Load(ctx context.Context, c *ohip.Client, lists []string) Lists {
	l := Lists{Codes: map[string]map[string]string{}, Errors: map[string]string{}}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, name := range lists {
		read, ok := readers[name]
		if !ok {
			l.Errors[name] = "unknown list"
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			items, err := read(ctx, c)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				l.Errors[name] = err.Error()
				return
			}
			l.Codes[name] = codesOf(name, items)
		}()
	}
	wg.Wait()
	return l
}

// AddCashier looks up the settings' cashier by ID when the cashier list was read without it:
// that list holds only cashiers attached to a user, so an interface cashier is found only by
// getCashiers (decisions.md 2026-11-30). A failed lookup makes the cashier list unread, so the
// field says "not checked" instead of a wrong "not in OPERA Cloud".
func AddCashier(ctx context.Context, c *ohip.Client, s config.Settings, l *Lists) {
	codes, read := l.Codes[ListCashiers]
	if !read || s.CashierID == nil || *s.CashierID == 0 {
		return
	}
	id := strconv.Itoa(*s.CashierID)
	if _, ok := codes[id]; ok {
		return
	}
	it, ok, err := c.GetCashier(ctx, *s.CashierID)
	switch {
	case err != nil:
		delete(l.Codes, ListCashiers)
		l.Errors[ListCashiers] = "cashier " + id + ": " + err.Error()
	case ok:
		codes[id] = it.Description
	}
}

// codesOf indexes a list. Cashier IDs are numbers: "07" and "7" are the same cashier, and a
// code that is not a number can never match the numeric setting, so it is left out.
func codesOf(list string, items []ohip.ListItem) map[string]string {
	m := make(map[string]string, len(items))
	for _, it := range items {
		code := it.Code
		if list == ListCashiers {
			id, err := strconv.Atoi(strings.TrimSpace(code))
			if err != nil {
				continue
			}
			code = strconv.Itoa(id)
		}
		m[code] = it.Description
	}
	return m
}
