package cli

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/ohip"
)

type cashierTokens struct{}

func (cashierTokens) Token(context.Context) (string, error) { return "tok", nil }

// The ledger utilities accept an interface cashier: getListOfValues Cashiers lists only cashiers
// attached to a user, so the settings' cashier is looked up by ID with getCashiers
// (decisions.md 2026-11-30, PDXSIN-PRD 9997).
func TestPostingSetupInterfaceCashier(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /lov/v1/listOfValues/Cashiers", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("parameterName") != "HotelCode" || r.URL.Query().Get("parameterValue") != "AJM" {
			t.Errorf("cashier list not filtered on the hotel: %s", r.URL.RawQuery)
		}
		fmt.Fprint(w, `{"listOfValues":{"items":[{"code":"101","description":"HRS SUPPORT"}]}}`)
	})
	mux.HandleFunc("GET /fof/config/v1/cashierDetails/cashiers", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("cashierIDs") == "9997" {
			fmt.Fprint(w, `{"cashiers":[{"cashierId":9997,"name":"OHIP Cashier","cashierType":"InterfaceCashier"}]}`)
			return
		}
		fmt.Fprint(w, `{"cashiers":[]}`)
	})
	mux.HandleFunc("GET /lov/v1/listOfValues/hotels/AJM/paymentMethods", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"listOfValues":{"items":[{"code":"CA"}]}}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c, err := ohip.New(config.Config{OHIPURL: srv.URL, AppKey: "k", HotelID: "AJM"}, cashierTokens{}, &http.Client{Transport: ohip.ReadOnly(nil)})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id    int
		found bool
	}{{9997, true}, {42, false}, {101, true}} {
		path := filepath.Join(t.TempDir(), "settings.json")
		if err := os.WriteFile(path, []byte(fmt.Sprintf(`{"cashierId":%d}`, tc.id)), 0o600); err != nil {
			t.Fatal(err)
		}
		p, err := loadPostingSetup(context.Background(), c, path, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := p.Cashiers[tc.id]; ok != tc.found {
			t.Errorf("cashier %d: found %v, want %v (%v)", tc.id, ok, tc.found, p.Cashiers)
		}
	}
}
