package cli

import (
	"bytes"
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

// TestStoreLegacy: import takes the old tool's records (exit 0), a conflict gives exit 1 and
// names the record, export needs a store; bad arguments are usage errors.
func TestStoreLegacy(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "data.db")
	db, _ := sql.Open("sqlite", "file:"+filepath.ToSlash(old))
	if _, err := db.Exec(`
CREATE TABLE Profile (SrcId BIGINT not null primary key, DstId BIGINT, CreateDateTime DATETIME, UpdateDateTime DATETIME, CreateStatus TEXT, UpdateStatus TEXT, RawFileId TEXT);
CREATE TABLE Reservation (SrcId BIGINT not null primary key, DstId BIGINT, DstConfirmationId BIGINT, CreateDateTime DATETIME, UpdateDateTime DATETIME, CreateStatus TEXT, UpdateStatus TEXT, IsShared BOOL, CompleteCombineShare BOOL, HasRateAmountShare BOOL, RawFileId TEXT);
CREATE TABLE CombineShares (combineKeyId BIGINT not null, CombineSharesKey BIGINT);
CREATE TABLE Allotment (SrcId BIGINT not null primary key);
INSERT INTO Profile (SrcId, DstId, CreateStatus) VALUES (1, 101, 'Success');`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	st := filepath.Join(dir, "store.db")
	cmd := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := run(context.Background(), append([]string{"--store", st}, args...), &out, &errb)
		return code, out.String(), errb.String()
	}
	if code, _, _ := cmd("store"); code != exitError {
		t.Error("store without a subcommand")
	}
	if code, _, e := cmd("store", "export-legacy", old); code != exitError || !strings.Contains(e, "no job store") {
		t.Errorf("export without a store: %d %s", code, e)
	}
	code, out, e := cmd("store", "import-legacy", old)
	if code != exitOK || !strings.Contains(out, `"taken": 1`) {
		t.Fatalf("import: %d %s %s", code, out, e)
	}
	if code, out, _ := cmd("store", "export-legacy", old); code != exitOK || !strings.Contains(out, `"backup"`) || !strings.Contains(out, `"same": 1`) {
		t.Errorf("export: %d %s", code, out)
	}

	db, _ = sql.Open("sqlite", "file:"+filepath.ToSlash(old))
	db.Exec(`UPDATE Profile SET DstId = 102 WHERE SrcId = 1`)
	db.Close()
	if code, out, e := cmd("store", "import-legacy", old); code != exitProblems || !strings.Contains(out, `"oldTool": "102"`) || !strings.Contains(e, "different OPERA Cloud IDs") {
		t.Errorf("conflict: %d %s %s", code, out, e)
	}
}
