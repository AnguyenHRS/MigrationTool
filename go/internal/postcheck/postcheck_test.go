package postcheck

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/ohip"
)

func sp(s string) *string { return &s }
func ip(i int) *int       { return &i }

// full is a settings file with every field set to a value the lists below hold.
func full() config.Settings {
	return config.Settings{
		CashierID:                ip(24),
		MigrationPaymentMethod:   sp("DF"),
		MigrationTransactionCode: sp("9000"),
		DueOutRatePlanCode:       sp("CUTOFF"),
		DefaultPaymentMethod:     sp("CA"),
		DefaultLanguage:          sp("EN"),
		V5IDKeywordType:          sp("HRSHK_V5"),
	}
}

func lists() Lists {
	return Lists{Codes: map[string]map[string]string{
		ListCashiers:         {"24": "MIGRATION", "3": "FRONT"},
		ListPaymentMethods:   {"CA": "Cash", "DF": "Deposit forward"},
		ListTransactionCodes: {"9000": "Migration charge"},
		ListRatePlans:        {"CUTOFF": ""},
		ListKeywordTypes:     {"HRSHK_V5": "V5 ID"},
		ListLanguageCodes:    {"E": "", "EN": "English"},
	}, Errors: map[string]string{}}
}

func byKey(fs []Field) map[string]Field {
	m := map[string]Field{}
	for _, f := range fs {
		m[f.Key] = f
	}
	return m
}

func TestPostingSettingsCheck(t *testing.T) {
	keys := []string{"cashierId", "migrationPaymentMethod", "migrationTransactionCode", "dueOutRatePlanCode", "defaultPaymentMethod", "defaultLanguage", "v5IdKeywordType"}

	t.Run("all in OPERA Cloud", func(t *testing.T) {
		got := Check(full(), lists())
		if len(got) != len(keys) {
			t.Fatalf("%d fields, want %d", len(got), len(keys))
		}
		for i, f := range got {
			if f.Key != keys[i] || f.Status != StatusOK || f.Fix != "" {
				t.Errorf("field %d = %+v, want %s ok", i, f, keys[i])
			}
		}
		if m := byKey(got)["cashierId"].Message; m != "in OPERA Cloud: MIGRATION" {
			t.Errorf("cashier message %q", m)
		}
		if HasNotInCloud(got) {
			t.Error("HasNotInCloud true")
		}
	})

	// One wrong value per field: only that field is notInCloud, with the hotel's codes in the fix.
	wrong := []struct {
		key  string
		set  func(*config.Settings)
		list string
	}{
		{"cashierId", func(s *config.Settings) { s.CashierID = ip(99) }, "24 MIGRATION"},
		{"migrationPaymentMethod", func(s *config.Settings) { s.MigrationPaymentMethod = sp("XX") }, "CA, DF"},
		{"migrationTransactionCode", func(s *config.Settings) { s.MigrationTransactionCode = sp("1") }, "9000"},
		{"dueOutRatePlanCode", func(s *config.Settings) { s.DueOutRatePlanCode = sp("NOPE") }, "CUTOFF"},
		{"defaultPaymentMethod", func(s *config.Settings) { s.DefaultPaymentMethod = sp("VA") }, "CA, DF"},
		{"defaultLanguage", func(s *config.Settings) { s.DefaultLanguage = sp("FR") }, "E, EN"},
		{"v5IdKeywordType", func(s *config.Settings) { s.V5IDKeywordType = sp("OTHER") }, "HRSHK_V5"},
	}
	for _, w := range wrong {
		t.Run("wrong "+w.key, func(t *testing.T) {
			s := full()
			w.set(&s)
			got := Check(s, lists())
			for _, f := range got {
				if f.Key != w.key {
					if f.Status != StatusOK {
						t.Errorf("%s = %s, want ok", f.Key, f.Status)
					}
					continue
				}
				if f.Status != StatusNotInCloud || !strings.Contains(f.Message, f.Value+" is not one of") || !strings.Contains(f.Fix, w.list) {
					t.Errorf("%+v", f)
				}
			}
			if !HasNotInCloud(got) {
				t.Error("HasNotInCloud false")
			}
		})
	}

	t.Run("empty values say what is not sent", func(t *testing.T) {
		got := Check(config.Settings{CashierID: ip(0)}, Lists{})
		want := map[string]string{
			"cashierId":                "ledger lines are not posted",
			"migrationPaymentMethod":   "deposits and guest-ledger credits are not posted",
			"migrationTransactionCode": "guest-ledger charges are not posted",
			"dueOutRatePlanCode":       "are skipped",
			"defaultPaymentMethod":     "is an error",
			"defaultLanguage":          "address language is empty in V5 is an error",
			"v5IdKeywordType":          "no V5 ID keyword",
		}
		for _, f := range got {
			if f.Status != StatusEmpty || f.Value != "" || !strings.HasPrefix(f.Message, "not set: ") || !strings.Contains(f.Message, want[f.Key]) {
				t.Errorf("%+v", f)
			}
		}
		if len(Needed(config.Settings{})) != 0 {
			t.Error("empty settings need a list")
		}
	})

	t.Run("a list that cannot be read", func(t *testing.T) {
		l := lists()
		delete(l.Codes, ListPaymentMethods)
		l.Errors[ListPaymentMethods] = "HTTP 500"
		got := byKey(Check(full(), l))
		for _, k := range []string{"migrationPaymentMethod", "defaultPaymentMethod"} {
			if f := got[k]; f.Status != StatusUnread || !strings.Contains(f.Message, "payment methods could not be read") || !strings.Contains(f.Message, "HTTP 500") {
				t.Errorf("%+v", f)
			}
		}
		if got["cashierId"].Status != StatusOK {
			t.Errorf("cashier %+v", got["cashierId"])
		}
		if HasNotInCloud(Check(full(), l)) {
			t.Error("an unread list counts as not in OPERA Cloud")
		}
	})

	t.Run("needed lists", func(t *testing.T) {
		s := config.Settings{MigrationPaymentMethod: sp("DF"), DefaultPaymentMethod: sp("CA"), CashierID: ip(24)}
		if got := strings.Join(Needed(s), ","); got != "cashiers,paymentMethods" {
			t.Errorf("Needed = %s", got)
		}
	})

	t.Run("long list is cut in the fix", func(t *testing.T) {
		l := lists()
		for i := range 20 {
			l.Codes[ListTransactionCodes][fmt.Sprintf("T%02d", i)] = ""
		}
		s := full()
		s.MigrationTransactionCode = sp("X")
		f := byKey(Check(s, l))["migrationTransactionCode"]
		if !strings.Contains(f.Fix, "and 9 more") {
			t.Errorf("fix %q", f.Fix)
		}
	})
}

type stubTokens struct{}

func (stubTokens) Token(context.Context) (string, error) { return "tok", nil }

// fakeCloud serves the five lists; a path in fail answers 500.
func fakeCloud(t *testing.T, fail string) (*ohip.Client, *[]string) {
	t.Helper()
	var mu sync.Mutex
	var paths []string
	lov := func(items string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			paths = append(paths, r.Method+" "+r.URL.Path)
			mu.Unlock()
			if r.URL.Path == fail {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			fmt.Fprint(w, items)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/lov/v1/listOfValues/Cashiers", lov(`{"listOfValues":{"items":[{"code":"07","description":"MIGRATION"},{"code":"ADMIN","description":"not a number"},{"code":"24","description":"NIGHT"},{"code":"30","description":"OLD","active":false}]}}`))
	mux.HandleFunc("/lov/v1/listOfValues/hotels/AJM/paymentMethods", lov(`{"listOfValues":{"items":[{"code":"CA","description":"Cash"}]}}`))
	mux.HandleFunc("/lov/v1/listOfValues/hotels/AJM/transactionCodes", lov(`{"listOfValues":{"items":[{"code":"9000"}]}}`))
	mux.HandleFunc("/lov/v1/listOfValues/hotels/AJM/ratePlans", lov(`{"listOfValues":{"items":[{"code":"CUTOFF"}]}}`))
	mux.HandleFunc("/lov/v1/listOfValues/LanguageCodes", lov(`{"listOfValues":{"items":[{"code":"EN","description":"English"}]}}`))
	mux.HandleFunc("/crm/config/v1/keywordTypes", lov(`{"keywordTypes":[{"code":"HRSHK_V5","description":{"defaultText":"V5 ID"}}]}`))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	hc := &http.Client{Transport: ohip.ReadOnly(nil)}
	c, err := ohip.New(config.Config{OHIPURL: srv.URL, AppKey: "k", HotelID: "AJM"}, stubTokens{}, hc)
	if err != nil {
		t.Fatal(err)
	}
	return c, &paths
}

func TestCashierInCloud(t *testing.T) {
	c, paths := fakeCloud(t, "")
	tests := []struct {
		id   int
		want string
	}{
		{7, StatusOK},          // listed as "07"
		{24, StatusOK},         // listed as "24"
		{30, StatusNotInCloud}, // inactive: the LOV reader drops it
		{99, StatusNotInCloud},
	}
	for _, tc := range tests {
		s := config.Settings{CashierID: ip(tc.id)}
		l := Load(context.Background(), c, Needed(s))
		f := byKey(Check(s, l))["cashierId"]
		if f.Status != tc.want {
			t.Errorf("cashier %d: %+v, want %s", tc.id, f, tc.want)
		}
		if tc.want == StatusNotInCloud && (!strings.Contains(f.Fix, "7 MIGRATION, 24 NIGHT") || strings.Contains(f.Fix, "ADMIN")) {
			t.Errorf("cashier %d fix %q", tc.id, f.Fix)
		}
	}
	for _, p := range *paths {
		if p != "GET /lov/v1/listOfValues/Cashiers" {
			t.Errorf("unexpected call %s", p)
		}
	}

	t.Run("cashier list not readable", func(t *testing.T) {
		c, _ := fakeCloud(t, "/lov/v1/listOfValues/Cashiers")
		s := full()
		l := Load(context.Background(), c, Needed(s))
		got := byKey(Check(s, l))
		if got["cashierId"].Status != StatusUnread {
			t.Errorf("cashier %+v", got["cashierId"])
		}
		// The other lists are read all the same.
		for _, k := range []string{"migrationTransactionCode", "dueOutRatePlanCode", "defaultPaymentMethod", "defaultLanguage", "v5IdKeywordType"} {
			if got[k].Status != StatusOK {
				t.Errorf("%s %+v", k, got[k])
			}
		}
		if got["migrationPaymentMethod"].Status != StatusNotInCloud { // DF is not in the fake list
			t.Errorf("payment method %+v", got["migrationPaymentMethod"])
		}
	})
}

// An interface cashier is not attached to a user, so getListOfValues Cashiers lacks it; the
// settings' cashier is then looked up by ID with getCashiers (decisions.md 2026-11-30,
// PDXSIN-PRD 9997). The list itself is read for the hotel (parameterName=HotelCode).
func TestInterfaceCashier(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	mux := http.NewServeMux()
	mux.HandleFunc("/lov/v1/listOfValues/Cashiers", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, "lov "+r.URL.RawQuery)
		mu.Unlock()
		fmt.Fprint(w, `{"listOfValues":{"items":[{"code":"101","description":"HRS SUPPORT"}]}}`)
	})
	mux.HandleFunc("/fof/config/v1/cashierDetails/cashiers", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, "getCashiers "+r.URL.RawQuery)
		mu.Unlock()
		switch r.URL.Query().Get("cashierIDs") {
		case "9997":
			fmt.Fprint(w, `{"cashiers":[{"cashierId":9997,"name":"PDXSIN - OHIP Cashier","cashierType":"InterfaceCashier"}]}`)
		case "9996": // reserved for another hotel
			fmt.Fprint(w, `{"cashiers":[{"cashierId":9996,"name":"OTHER","reservedResort":"XYZ"}]}`)
		case "9995":
			fmt.Fprint(w, `{"cashiers":[{"cashierId":9995,"name":"OLD","inactive":true}]}`)
		case "500":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			fmt.Fprint(w, `{"cashiers":[]}`)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c, err := ohip.New(config.Config{OHIPURL: srv.URL, AppKey: "k", HotelID: "AJM"}, stubTokens{}, &http.Client{Transport: ohip.ReadOnly(nil)})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		id        int
		want, msg string
		lookup    bool
	}{
		{101, StatusOK, "HRS SUPPORT", false}, // in the list: no lookup
		{9997, StatusOK, "PDXSIN - OHIP Cashier (InterfaceCashier)", true},
		{9996, StatusNotInCloud, "not one of", true},
		{9995, StatusNotInCloud, "not one of", true},
		{42, StatusNotInCloud, "not one of", true},
		{500, StatusUnread, "cashier 500", true},
	}
	for _, tc := range tests {
		calls = nil
		s := config.Settings{CashierID: ip(tc.id)}
		l := Load(context.Background(), c, Needed(s))
		AddCashier(context.Background(), c, s, &l)
		f := byKey(Check(s, l))["cashierId"]
		if f.Status != tc.want || !strings.Contains(f.Message, tc.msg) {
			t.Errorf("cashier %d: %+v, want %s %q", tc.id, f, tc.want, tc.msg)
		}
		if len(calls) == 0 || calls[0] != "lov parameterName=HotelCode&parameterValue=AJM" {
			t.Errorf("cashier %d: list call %v", tc.id, calls)
		}
		if got := len(calls) == 2; got != tc.lookup {
			t.Errorf("cashier %d: calls %v, lookup want %v", tc.id, calls, tc.lookup)
		}
	}
}
