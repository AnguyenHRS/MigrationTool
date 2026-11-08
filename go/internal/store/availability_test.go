package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"strconv"
	"testing"
)

// TestAvailabilityMigrationV6: a version 5 store opens as version 6 with its read-back kept and
// no availability yet; read-only, the version 5 store has no availability and is not changed.
func TestAvailabilityMigrationV6(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "store.db")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{schema, migrationV2, migrationV3, migrationV4, migrationV5, `PRAGMA user_version = 5`,
		`INSERT INTO readback (dst_id, arrival, status, read_at) VALUES ('5001','2026-12-01','Reserved','2026-11-08T00:00:00Z')`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	if a, err := ro.CloudAvailabilities(ctx); err != nil || a != nil {
		t.Errorf("v5 availability %v %v", a, err)
	}
	ro.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if st.version != 6 {
		t.Errorf("version %d", st.version)
	}
	if rb, err := st.Readbacks(ctx); err != nil || len(rb) != 1 {
		t.Errorf("read-back lost: %v %v", rb, err)
	}
	if a, err := st.CloudAvailabilities(ctx); err != nil || len(a) != 0 {
		t.Errorf("new availability %v %v", a, err)
	}
}

// TestReplaceAvailabilityRange: a Refresh replaces every room type of its nights only, and
// records its range with the business date.
func TestReplaceAvailabilityRange(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	first := []CloudAvailability{
		{Night: "2026-12-01", RoomType: "KGB", Available: 5},
		{Night: "2026-12-02", RoomType: "KGB", Available: 4},
		{Night: "2026-12-02", RoomType: "OLD", Available: 1},
		{Night: "2026-12-03", RoomType: "KGB", Available: 3},
	}
	if err := st.ReplaceAvailability(ctx, "2026-12-01", "2026-12-03", "r1", "2026-11-30", first); err != nil {
		t.Fatal(err)
	}
	second := []CloudAvailability{{Night: "2026-12-02", RoomType: "KGB", Available: -1}}
	if err := st.ReplaceAvailability(ctx, "2026-12-02", "2026-12-02", "r2", "2026-12-01", second); err != nil {
		t.Fatal(err)
	}
	got, err := st.CloudAvailabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"2026-12-01 KGB 5", "2026-12-02 KGB -1", "2026-12-03 KGB 3"}
	if len(got) != len(want) {
		t.Fatalf("rows %+v", got)
	}
	for i, g := range got {
		if s := g.Night + " " + g.RoomType + " " + strconv.Itoa(g.Available); s != want[i] || g.ReadAt == "" {
			t.Errorf("row %d = %q (%s), want %q", i, s, g.ReadAt, want[i])
		}
	}
	ranges, err := st.AvailabilityRanges(ctx)
	if err != nil || len(ranges) != 2 || ranges[1].Run != "r2" || ranges[1].BusinessDate != "2026-12-01" || ranges[0].From != "2026-12-01" {
		t.Errorf("ranges %+v %v", ranges, err)
	}
}
