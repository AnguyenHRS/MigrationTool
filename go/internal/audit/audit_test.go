package audit

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func openTest(t *testing.T, path, storeID string) *DB {
	t.Helper()
	a, warning, err := Open(path, storeID, SyncNormal)
	if err != nil {
		t.Fatal(err)
	}
	if warning != "" {
		t.Logf("warning: %s", warning)
	}
	t.Cleanup(func() { a.Close() })
	return a
}

func entry(run, entity, id, step string, body string) Entry {
	return Entry{CallID: "call-" + id + "-" + step, Run: run, Entity: entity, SrcID: id, Step: step,
		Operation: "op" + step, Method: "POST", Path: "/x/" + id, HTTPStatus: 201, DstID: "9" + id,
		SentAt: time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC), Body: []byte(body)}
}

func readAll(t *testing.T, a *DB, f Filter) []Row {
	t.Helper()
	var out []Row
	if err := a.Rows(context.Background(), f, func(r Row) error { out = append(out, r); return nil }); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAuditRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	a := openTest(t, path, "store-1")
	ctx := context.Background()
	if err := a.StartRun(ctx, "run-1", "maphash"); err != nil {
		t.Fatal(err)
	}
	w := NewWriter(a, WriterOptions{Batch: 2})
	w.Add(entry("run-1", "profile", "100", "create", `{"name":"A"}`))
	w.Add(entry("run-1", "reservation", "200", "create", `{"card":"{{token:200:1111}}"}`))
	w.Add(entry("run-1", "reservation", "200", "routing", `{"r":1}`))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	rows := readAll(t, a, Filter{Entity: "reservation", SrcID: "200"})
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	r := rows[0]
	if r.Step != "create" || string(r.Body) != `{"card":"{{token:200:1111}}"}` || r.MappingHash != "maphash" ||
		r.CallID != "call-200-create" || r.DstID != "9200" || r.HTTPStatus != 201 || r.BodyHash != BodyHash(r.Body) {
		t.Fatalf("row = %+v", r)
	}
	if rows[1].Step != "routing" {
		t.Fatalf("order: %s", rows[1].Step)
	}
	if got := len(readAll(t, a, Filter{Run: "run-1"})); got != 3 {
		t.Fatalf("run rows = %d, want 3", got)
	}
	if err := a.QuickCheck(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestAuditOtherStoreSetAside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	a, _, err := Open(path, "store-1", SyncNormal)
	if err != nil {
		t.Fatal(err)
	}
	w := NewWriter(a, WriterOptions{})
	w.Add(entry("run-1", "profile", "1", "create", `{}`))
	w.Close()
	a.Close()

	// The same store opens it again and keeps the rows.
	b, warning, err := Open(path, "store-1", SyncNormal)
	if err != nil || warning != "" {
		t.Fatalf("same store: %v %q", err, warning)
	}
	if n, _ := b.Count(context.Background()); n != 1 {
		t.Fatalf("same store rows = %d", n)
	}
	b.Close()

	// Another store never adds to it: set aside, a new file started.
	c, warning, err := Open(path, "store-2", SyncNormal)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if !strings.Contains(warning, "another job store") {
		t.Fatalf("warning = %q", warning)
	}
	if n, _ := c.Count(context.Background()); n != 0 {
		t.Fatalf("new file rows = %d", n)
	}
	matches, _ := filepath.Glob(path + ".aside-*")
	if len(matches) == 0 {
		t.Fatal("old audit.db not set aside")
	}
}

func TestAuditOpenNeedsStoreID(t *testing.T) {
	if _, _, err := Open(filepath.Join(t.TempDir(), FileName), "", SyncNormal); err == nil {
		t.Fatal("opened without a store ID")
	}
}

func TestAuditScrub(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"placeholder kept", `{"n":"{{card:200:1111}}"}`, `{"n":"{{card:200:1111}}"}`},
		{"token removed", `{"t":"tok_ABCDEF123"}`, `{"t":"[token]"}`},
		{"visa test number masked", `{"n":"4111111111111111"}`, `{"n":"XXXXXXXXXXXX1111"}`},
		{"spaced card masked", `{"n":"4111 1111 1111 1111"}`, `{"n":"XXXXXXXXXXXX1111"}`},
		{"long id not a card kept", `{"id":"1234567890123"}`, `{"id":"1234567890123"}`},
		{"phone kept", `{"p":"+65 6123 4567"}`, `{"p":"+65 6123 4567"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := string(Scrub([]byte(tt.in), []string{"tok_ABCDEF123"}))
			if got != tt.want {
				t.Fatalf("Scrub(%s) = %s, want %s", tt.in, got, tt.want)
			}
		})
	}
}

func TestAuditWriterBatches(t *testing.T) {
	a := openTest(t, filepath.Join(t.TempDir(), FileName), "s")
	// Below the batch size, the flush timer commits.
	w := NewWriter(a, WriterOptions{Batch: 100, Flush: 20 * time.Millisecond})
	w.Add(entry("r", "profile", "1", "create", `{}`))
	deadline := time.Now().Add(2 * time.Second)
	for {
		if n, _ := a.Count(context.Background()); n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timer flush did not commit")
		}
		time.Sleep(10 * time.Millisecond)
	}
	for i := 0; i < 250; i++ {
		w.Add(entry("r", "profile", "p"+string(rune('a'+i%26))+time.Now().Format("150405.000000"), "create", `{}`))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if n, _ := a.Count(context.Background()); n != 251 {
		t.Fatalf("count = %d, want 251", n)
	}
}

func TestAuditWriteErrorWarnsOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	a := openTest(t, path, "s")
	if _, err := a.db.Exec(`DROP TABLE sent`); err != nil { // every insert now fails
		t.Fatal(err)
	}
	var warnings []string
	w := NewWriter(a, WriterOptions{Batch: 1, Warn: func(s string) { warnings = append(warnings, s) }})
	w.Add(entry("run-x", "profile", "1", "create", `{}`))
	w.Add(entry("run-x", "profile", "2", "create", `{}`))
	if err := w.Close(); err == nil {
		t.Fatal("Close reported no error")
	}
	if len(warnings) != 1 || w.Failed() != 2 {
		t.Fatalf("warnings = %v, failed = %d", warnings, w.Failed())
	}
	var incomplete int
	if err := a.db.QueryRow(`SELECT incomplete FROM runs WHERE run = 'run-x'`).Scan(&incomplete); err != nil || incomplete != 1 {
		t.Fatalf("run not marked incomplete: %v %d", err, incomplete)
	}
}

func TestHashDir(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.json"), []byte(`{"a":1}`), 0o644)
	h1 := HashDir(dir)
	os.WriteFile(filepath.Join(dir, "a.json"), []byte(`{"a":2}`), 0o644)
	if h1 == "" || h1 == HashDir(dir) {
		t.Fatal("hash does not follow the mapping content")
	}
	if HashDir(filepath.Join(dir, "none")) != "" {
		t.Fatal("missing folder should hash to empty")
	}
}
