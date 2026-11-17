package tools

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func storeEnv(t *testing.T) Env {
	t.Helper()
	env := testEnv(t)
	env.StorePath = filepath.Join(t.TempDir(), "store.db")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(env.StorePath))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{`CREATE TABLE jobs (id INTEGER, status TEXT, cardNumber TEXT)`, `INSERT INTO jobs VALUES (1,'failed','4111111111111111'),(2,'ok','x'),(3,'ok','y')`, `PRAGMA user_version=3`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return env
}

// TestQueryStore: SELECT works (limit, hidden card column); anything else is refused and the store is unchanged.
func TestQueryStore(t *testing.T) {
	env := storeEnv(t)
	out, err := call(t, env, "query_store", `{"sql":"SELECT * FROM jobs ORDER BY id","limit":"2"}`)
	if err != nil || !strings.Contains(out, `"more": true`) || strings.Contains(out, "4111") || !strings.Contains(out, "hidden") {
		t.Fatalf("%s %v", out, err)
	}
	for _, q := range []string{"DELETE FROM jobs", "SELECT 1; DROP TABLE jobs", "PRAGMA user_version=9", "INSERT INTO jobs VALUES (9,'a','b')"} {
		if _, err := call(t, env, "query_store", `{"sql":`+jsonString(q)+`}`); err == nil {
			t.Errorf("%q accepted", q)
		}
	}
	out, _ = call(t, env, "query_store", `{"sql":"SELECT count(*) AS n FROM jobs"}`)
	if !strings.Contains(out, "3") {
		t.Errorf("store changed: %s", out)
	}
	if out, err := call(t, env, "list_store_tables", `{}`); err != nil || !strings.Contains(out, "jobs") || !strings.Contains(out, `"schemaVersion": 3`) {
		t.Errorf("%s %v", out, err)
	}
}
