package ohip

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestProfileKeywords: keywords are read with getProfile (fetchInstructions Keyword, the hotel)
// and added with a PUT to /crm/v1/profiles/{id}; a 4xx is definite.
func TestProfileKeywords(t *testing.T) {
	var got []*http.Request
	var posted []byte
	put := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r)
		if r.Method == http.MethodPut {
			posted, _ = io.ReadAll(r.Body)
			w.WriteHeader(put)
			io.WriteString(w, `{"links":[]}`)
			return
		}
		io.WriteString(w, `{"profileDetails":{"keywords":{"keyword":[{"keywordDetail":{"newKeyword":"T_SUNSERIES"},"type":"MASTER_ACCOUNT","keyword":"T_SUNSERIES"}],"hasMore":false,"totalResults":1}}}`)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})
	have, err := c.ProfileKeywords(context.Background(), "7832567")
	if err != nil || len(have) != 1 || have[0] != (KeywordKey{Type: "MASTER_ACCOUNT", Keyword: "T_SUNSERIES"}) {
		t.Errorf("have %v err %v", have, err)
	}
	q := got[0].URL.Query()
	if got[0].URL.Path != "/crm/v1/profiles/7832567" || q.Get("hotelId") != "AJM" || len(q["fetchInstructions"]) != 2 {
		t.Errorf("GET %s", got[0].URL)
	}
	if err := c.AddProfileKeywords(context.Background(), "7832567", []byte(`{"profileDetails":{}}`)); err != nil {
		t.Error(err)
	}
	if got[1].Method != http.MethodPut || got[1].URL.Path != "/crm/v1/profiles/7832567" || string(posted) != `{"profileDetails":{}}` {
		t.Errorf("%s %s %s", got[1].Method, got[1].URL.Path, posted)
	}
	put = 400
	if err := c.AddProfileKeywords(context.Background(), "7832567", []byte(`{}`)); err == nil || !Definite(err) {
		t.Errorf("400 must be a definite error: %v", err)
	}
}
