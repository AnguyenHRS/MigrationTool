package ohip

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestGetBlockStatusCodesType: each status keeps its configured room status type in Group, the
// availability balance's source for which blocks deduct (UAT HRSSG answer shape, 2026-11-09).
func TestGetBlockStatusCodesType(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/blk/config/v1/blockStatusCodes/nextStatusCodes" {
			t.Errorf("request %s %s", r.Method, r.URL)
		}
		fmt.Fprint(w, `{"blockStatusCodeMasterList":[
			{"status":{"code":"DEF","description":"Definite"},"roomStatusType":"DeductInv","defaultReservationType":{"code":"GDEF"}},
			{"status":{"code":"ACT","description":"Actual"},"roomStatusType":"Actual"},
			{"status":{"code":"TEN","description":"Tentative"},"roomStatusType":"NonDeductInv"},
			{"status":{"code":"XXX","description":"No type"}}]}`)
	}))
	defer srv.Close()
	items, err := newTestClient(t, srv.URL, stubTokens{}).GetBlockStatusCodes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, it := range items {
		got[it.Code] = it.Group
	}
	if len(items) != 4 || got["DEF"] != "DeductInv" || got["ACT"] != "Actual" || got["TEN"] != "NonDeductInv" || got["XXX"] != "" {
		t.Errorf("items %+v", items)
	}
}
