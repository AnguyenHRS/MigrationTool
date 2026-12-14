// Package extract runs the read-only Oracle extract of the V5 database: the business date, then
// the future reservations, in-house reservations and block grid. Each result goes to probe.db
// and to a CSV with today's headers (Future_Reservation.csv, Inhouse.csv, Blocks_Inventory.csv),
// so the migration tool reads it unchanged.
//
// Read-only by construction: every query must be a single SELECT (or WITH) statement, checked
// before it runs; the queries run in a read-only transaction that is always rolled back; a
// timeout and a row limit protect the live database. Only allowed columns are kept, so guest
// and payment columns never reach the CSV or probe.db, even when a hotel's own SQL selects them.
package extract

import (
	"context"
	"database/sql"
	"embed"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"oxi2ohip/internal/probe/store"
	"oxi2ohip/internal/v5extract"
)

//go:embed sql/*.sql
var builtin embed.FS

// Kind is one extract.
type Kind string

const (
	Future     Kind = "future"
	Inhouse    Kind = "inhouse"
	Block      Kind = "block"
	BlockCount Kind = "blockcount" // active blocks in ALLOTMENT$HEADER (user's count query); no CSV
)

// Kinds in the order they run.
var Kinds = []Kind{Future, Inhouse, Block, BlockCount}

// FileName is the CSV name the migration tool knows each extract by.
func (k Kind) FileName() string {
	switch k {
	case Future:
		return "Future_Reservation.csv"
	case Inhouse:
		return "Inhouse.csv"
	case Block:
		return "Blocks_Inventory.csv"
	}
	return string(k) + ".csv"
}

// ParseKinds reads a comma-separated list such as "future,inhouse,block".
func ParseKinds(s string) ([]Kind, error) {
	if strings.TrimSpace(s) == "" {
		return Kinds, nil
	}
	var out []Kind
	for _, p := range strings.Split(s, ",") {
		k := Kind(strings.ToLower(strings.TrimSpace(p)))
		switch k {
		case Future, Inhouse, Block, BlockCount:
			out = append(out, k)
		default:
			return nil, fmt.Errorf("unknown extract %q (future, inhouse, block or blockcount)", p)
		}
	}
	return out, nil
}

// reservationColumns are the columns kept from a reservation extract: the stay, count and share
// columns v5extract reads, plus the status and amount columns of today's CSV. No guest column.
var reservationColumns = []string{"RESORT", "RESV_NAME_ID", "CONFIRMATION_NO", "COMPUTED_RESV_STATUS", "RESV_STATUS",
	"ARRIVAL", "DEPARTURE", "ADULTS", "CHILDREN", "SHARE_AMOUNT", "RATE_CODE", "BLOCK_CODE", "ROOM_CATEGORY_LABEL",
	"BOOKED_ROOM_CATEGORY_LABEL", "ROOM", "SHARE_ID", "SHARE_YN", "SHARED_YN", "OC_RESV_NAME_ID", "OC_CONFIRM_NO"}

// blockColumns are the ALLOTMENT_DETAIL columns of today's Blocks_Inventory.csv; PICKUP_* columns
// are kept too.
var blockColumns = []string{"ALLOTMENT_HEADER_ID", "ALLOTMENT_DETAIL_ID", "RESORT", "ALLOTMENT_CODE", "ROOM_CATEGORY",
	"ALLOTMENT_DATE", "TO_SELL", "SOLD", "RELEASED", "BALANCE", "RATE_AMOUNT_1", "RATE_AMOUNT_2", "RATE_AMOUNT_3",
	"RATE_AMOUNT_4", "BEGIN_DATE", "END_DATE"}

var blockRequired = []string{"ALLOTMENT_CODE", "ROOM_CATEGORY", "ALLOTMENT_DATE"}

func allowed(k Kind, col string) bool {
	list := reservationColumns
	if k == Block {
		if strings.HasPrefix(col, "PICKUP_") {
			return true
		}
		list = blockColumns
	}
	for _, c := range list {
		if c == col {
			return true
		}
	}
	return false
}

func required(k Kind) []string {
	if k == Block {
		return blockRequired
	}
	return v5extract.Columns
}

// Dialect holds what differs between Oracle and the SQLite stand-in the tests use.
type Dialect struct {
	// ReadOnly is run first in the transaction to make it read-only.
	ReadOnly string
	// Date is how the business date is bound (Oracle compares DATE columns with a time.Time).
	Date func(day time.Time) any
	// Init, when set, runs once on the session before the transaction (pms_p.initialize).
	Init     string
	InitArgs []any
}

// Oracle is the V5 database.
func Oracle() Dialect {
	return Dialect{ReadOnly: "SET TRANSACTION READ ONLY", Date: func(d time.Time) any { return d }}
}

// Options of one extract run.
type Options struct {
	Resort   string
	Kinds    []Kind
	QueryDir string // .sql files that replace the built-in ones (same names)
	OutDir   string
	History  bool
	Timeout  time.Duration
	RowLimit int
	Dialect  Dialect
	Now      func() time.Time
	// BlockExclude are the booking statuses the block count leaves out (PROBE_BLOCK_EXCLUDE).
	BlockExclude []string
}

// Result of one kind.
type Result struct {
	Kind    Kind
	RunID   int64
	Rows    int
	CSV     string
	Dropped []string // columns the query returned that are not kept
	Err     error
}

// Run reads the business date, then each kind. A failed kind is recorded with its error and the
// others still run; the business date failing stops everything (no date is guessed).
func Run(ctx context.Context, src *sql.DB, db *store.DB, o Options) (string, []Result, error) {
	if o.Resort == "" {
		return "", nil, errors.New("no resort (PROBE_RESORT)")
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Timeout <= 0 {
		o.Timeout = 5 * time.Minute
	}
	conn, err := src.Conn(ctx)
	if err != nil {
		return "", nil, fmt.Errorf("connect: %w", err)
	}
	defer conn.Close()
	// pms_p.initialize sets the hotel for the whole session (user, 2026-12-14), so it runs on
	// this connection before the read-only transaction starts (SET TRANSACTION must be the
	// first statement of a transaction).
	if o.Dialect.Init != "" {
		if _, err := conn.ExecContext(ctx, o.Dialect.Init, o.Dialect.InitArgs...); err != nil {
			return "", nil, fmt.Errorf("session context (pms_p.initialize): %w", err)
		}
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return "", nil, err
	}
	// Never committed: the transaction only reads.
	defer tx.Rollback()
	if o.Dialect.ReadOnly != "" {
		if _, err := tx.ExecContext(ctx, o.Dialect.ReadOnly); err != nil {
			return "", nil, fmt.Errorf("read-only transaction: %w", err)
		}
	}
	day, err := businessDate(ctx, tx, o)
	if err != nil {
		return "", nil, fmt.Errorf("business date: %w", err)
	}
	bdate := day.Format(time.DateOnly)
	var results []Result
	for _, k := range o.Kinds {
		r := runKind(ctx, tx, db, o, k, day)
		results = append(results, r)
	}
	return bdate, results, nil
}

func businessDate(ctx context.Context, tx *sql.Tx, o Options) (time.Time, error) {
	q, err := query(o.QueryDir, "businessdate")
	if err != nil {
		return time.Time{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()
	rows, err := selectRows(ctx, tx, q, o, time.Time{})
	if err != nil {
		return time.Time{}, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return time.Time{}, err
		}
		return time.Time{}, fmt.Errorf("no open business date for resort %s", o.Resort)
	}
	var v any
	if err := rows.Scan(&v); err != nil {
		return time.Time{}, err
	}
	if rows.Next() {
		return time.Time{}, fmt.Errorf("more than one open business date for resort %s", o.Resort)
	}
	s := text(v)
	d, err := v5extract.Date(s, false)
	if err != nil {
		return time.Time{}, err
	}
	return time.Parse(time.DateOnly, d)
}

func runKind(ctx context.Context, tx *sql.Tx, db *store.DB, o Options, k Kind, day time.Time) Result {
	res := Result{Kind: k}
	runID, err := startRun(ctx, db, o.Resort, day.Format(time.DateOnly), k)
	if err != nil {
		res.Err = err
		return res
	}
	res.RunID = runID
	if k == BlockCount {
		res.Rows, res.Err = count(ctx, tx, o, day)
		if ferr := finishRun(ctx, db, runID, res); ferr != nil && res.Err == nil {
			res.Err = ferr
		}
		return res
	}
	cols, rows, dropped, err := read(ctx, tx, o, k, day)
	res.Dropped = dropped
	if err == nil {
		res.Rows = len(rows)
		res.CSV, err = writeCSV(o, k, day, cols, rows)
	}
	if err == nil {
		err = saveRows(ctx, db, runID, k, cols, rows)
	}
	if err == nil && k != Block && len(rows) > 0 {
		// Self-check: the migration tool's own reader must accept what was written.
		if _, lerr := v5extract.Load(res.CSV); lerr != nil {
			err = fmt.Errorf("the tool's reader refuses the CSV: %w", lerr)
		}
	}
	res.Err = err
	if ferr := finishRun(ctx, db, runID, res); ferr != nil && res.Err == nil {
		res.Err = ferr
	}
	return res
}

// read runs one query and keeps the allowed columns, as text.
func read(ctx context.Context, tx *sql.Tx, o Options, k Kind, day time.Time) ([]string, [][]string, []string, error) {
	q, err := query(o.QueryDir, string(k))
	if err != nil {
		return nil, nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()
	rows, err := selectRows(ctx, tx, q, o, day)
	if err != nil {
		return nil, nil, nil, err
	}
	defer rows.Close()
	names, err := rows.Columns()
	if err != nil {
		return nil, nil, nil, err
	}
	var keep []int
	var cols, dropped []string
	for i, n := range names {
		n = strings.ToUpper(strings.TrimSpace(n))
		if allowed(k, n) {
			keep, cols = append(keep, i), append(cols, n)
		} else {
			dropped = append(dropped, n)
		}
	}
	if missing := missingColumns(cols, required(k)); len(missing) > 0 {
		return nil, nil, dropped, fmt.Errorf("the %s query lacks column(s) %s", k, strings.Join(missing, ", "))
	}
	vals := make([]any, len(names))
	ptrs := make([]any, len(names))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	var out [][]string
	for rows.Next() {
		if o.RowLimit > 0 && len(out) >= o.RowLimit {
			return nil, nil, dropped, fmt.Errorf("the %s query returned more than %d rows (PROBE_ROW_LIMIT)", k, o.RowLimit)
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, nil, dropped, err
		}
		rec := make([]string, len(keep))
		for j, i := range keep {
			rec[j] = text(vals[i])
		}
		out = append(out, rec)
	}
	return cols, out, dropped, rows.Err()
}

// count runs the block count query (one row, one number).
func count(ctx context.Context, tx *sql.Tx, o Options, day time.Time) (int, error) {
	q, err := query(o.QueryDir, string(BlockCount))
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()
	rows, err := selectRows(ctx, tx, q, o, day)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return 0, err
		}
		return 0, errors.New("the block count query returned no row")
	}
	var v any
	if err := rows.Scan(&v); err != nil {
		return 0, err
	}
	n, err := strconv.ParseFloat(text(v), 64)
	if err != nil || n < 0 || n != float64(int64(n)) {
		return 0, fmt.Errorf("the block count query returned %q, not a count", text(v))
	}
	return int(n), rows.Err()
}

func missingColumns(have, want []string) []string {
	set := map[string]bool{}
	for _, h := range have {
		set[h] = true
	}
	var missing []string
	for _, w := range want {
		if !set[w] {
			missing = append(missing, w)
		}
	}
	return missing
}

var bindRe = regexp.MustCompile(`:([A-Za-z_][A-Za-z0-9_]*)`)

// selectRows checks the query is read-only and binds only the names it uses (Oracle refuses an
// unused bind).
func selectRows(ctx context.Context, tx *sql.Tx, q string, o Options, day time.Time) (*sql.Rows, error) {
	q, err := expandExclude(q, o.BlockExclude)
	if err != nil {
		return nil, err
	}
	q, err = ReadOnlySQL(q)
	if err != nil {
		return nil, err
	}
	var args []any
	seen := map[string]bool{}
	for _, m := range bindRe.FindAllStringSubmatch(stripLiterals(q), -1) {
		name := strings.ToLower(m[1])
		if seen[name] {
			continue
		}
		seen[name] = true
		switch name {
		case "resort":
			args = append(args, sql.Named(m[1], o.Resort))
		case "business_date":
			var v any = day.Format(time.DateOnly)
			if o.Dialect.Date != nil {
				v = o.Dialect.Date(day)
			}
			args = append(args, sql.Named(m[1], v))
		default:
			return nil, fmt.Errorf("unknown bind :%s (only :resort and :business_date)", m[1])
		}
	}
	return tx.QueryContext(ctx, q, args...)
}

var (
	excludeRe  = regexp.MustCompile(`(?i):block_exclude\b`)
	statusCode = regexp.MustCompile(`^[A-Z0-9_-]{1,20}$`)
)

// expandExclude writes the hotel's block statuses (PROBE_BLOCK_EXCLUDE) into the query as
// quoted literals where it says :block_exclude; Oracle cannot bind a list. Only status-code
// characters are accepted, so nothing else can reach the SQL.
func expandExclude(q string, codes []string) (string, error) {
	if !excludeRe.MatchString(stripLiterals(q)) {
		return q, nil
	}
	if len(codes) == 0 {
		return "", errors.New("PROBE_BLOCK_EXCLUDE is not set: the block statuses to leave out (e.g. CXL,LOS,DEN)")
	}
	quoted := make([]string, len(codes))
	for i, c := range codes {
		if !statusCode.MatchString(c) {
			return "", fmt.Errorf("block status %q is not a status code", c)
		}
		quoted[i] = "'" + c + "'"
	}
	return excludeRe.ReplaceAllString(q, strings.Join(quoted, ", ")), nil
}

var (
	lineComment  = regexp.MustCompile(`--[^\n]*`)
	blockComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	literal      = regexp.MustCompile(`'(?:[^']|'')*'`)
	forbidden    = regexp.MustCompile(`(?i)\b(INSERT|UPDATE|DELETE|MERGE|DROP|ALTER|CREATE|GRANT|REVOKE|TRUNCATE|EXEC|EXECUTE|BEGIN|DECLARE|CALL|COMMIT|ROLLBACK|LOCK|RENAME|COMMENT|PURGE|FLASHBACK)\b`)
	forUpdate    = regexp.MustCompile(`(?i)\bFOR\s+UPDATE\b`)
	startsSelect = regexp.MustCompile(`(?i)^(SELECT|WITH)\b`)
)

func stripLiterals(q string) string { return literal.ReplaceAllString(q, "''") }

// ReadOnlySQL accepts one SELECT or WITH statement and returns it without comments and the
// trailing semicolon; anything that could write is refused before it reaches the database.
func ReadOnlySQL(q string) (string, error) {
	q = blockComment.ReplaceAllString(q, " ")
	q = lineComment.ReplaceAllString(q, " ")
	q = strings.TrimSpace(q)
	q = strings.TrimSpace(strings.TrimSuffix(q, ";"))
	bare := stripLiterals(q)
	switch {
	case q == "":
		return "", errors.New("empty query")
	case strings.Contains(bare, ";"):
		return "", errors.New("one statement per query file")
	case !startsSelect.MatchString(q):
		return "", errors.New("a query must start with SELECT or WITH")
	case forUpdate.MatchString(bare):
		return "", errors.New("FOR UPDATE locks rows: not allowed")
	}
	if m := forbidden.FindString(bare); m != "" {
		return "", fmt.Errorf("%s is not allowed in a read-only query", strings.ToUpper(m))
	}
	return q, nil
}

// query returns the SQL of a name: the hotel's own file when PROBE_QUERY_DIR has it, else the
// built-in one.
func query(dir, name string) (string, error) {
	if dir != "" {
		b, err := os.ReadFile(filepath.Join(dir, name+".sql"))
		if err == nil {
			return string(b), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	b, err := builtin.ReadFile("sql/" + name + ".sql")
	if err != nil {
		return "", fmt.Errorf("no query %s", name)
	}
	return string(b), nil
}

// BuiltinSQL returns a built-in query file, for `probe sql` (to copy and adapt).
func BuiltinSQL(name string) (string, error) { return query("", name) }

// text writes a database value the way today's CSVs hold it; dates as YYYY-MM-DD, which the
// tool's reader accepts.
func text(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case time.Time:
		if x.Hour() == 0 && x.Minute() == 0 && x.Second() == 0 {
			return x.Format(time.DateOnly)
		}
		return x.Format("2006-01-02 15:04:05")
	case []byte:
		return strings.TrimSpace(string(x))
	case string:
		return strings.TrimSpace(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'f', -1, 32)
	default:
		return strings.TrimSpace(fmt.Sprint(x))
	}
}

// writeCSV writes the stable file the tool reads, through a temporary file so a reader never
// sees half a file, and a dated copy in history/.
func writeCSV(o Options, k Kind, day time.Time, cols []string, rows [][]string) (string, error) {
	if err := os.MkdirAll(o.OutDir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(o.OutDir, k.FileName())
	if err := writeFile(path, cols, rows); err != nil {
		return "", err
	}
	if o.History {
		hist := filepath.Join(o.OutDir, "history")
		if err := os.MkdirAll(hist, 0o755); err != nil {
			return "", err
		}
		name := day.Format("20060102") + "_" + o.Now().Format("150405") + "_" + k.FileName()
		if err := writeFile(filepath.Join(hist, name), cols, rows); err != nil {
			return "", err
		}
	}
	return path, nil
}

func writeFile(path string, cols []string, rows [][]string) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".probe-*.csv")
	if err != nil {
		return err
	}
	w := csv.NewWriter(tmp)
	if err := w.Write(cols); err == nil {
		err = w.WriteAll(rows)
	}
	w.Flush()
	err = errors.Join(w.Error(), tmp.Close())
	if err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

func startRun(ctx context.Context, db *store.DB, resort, bdate string, k Kind) (int64, error) {
	res, err := db.ExecContext(ctx, `INSERT INTO extract_run (started_at, resort, business_date, kind) VALUES (?, ?, ?, ?)`,
		store.Now(), resort, bdate, string(k))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func finishRun(ctx context.Context, db *store.DB, id int64, r Result) error {
	msg := ""
	if r.Err != nil {
		msg = r.Err.Error()
	}
	_, err := db.ExecContext(ctx, `UPDATE extract_run SET finished_at = ?, row_count = ?, csv_path = ?, error = ? WHERE id = ?`,
		store.Now(), r.Rows, r.CSV, msg, id)
	return err
}

func saveRows(ctx context.Context, db *store.DB, runID int64, k Kind, cols []string, rows [][]string) error {
	idx := map[string]int{}
	for i, c := range cols {
		idx[c] = i
	}
	get := func(rec []string, names ...string) string {
		for _, n := range names {
			if i, ok := idx[n]; ok && rec[i] != "" {
				return rec[i]
			}
		}
		return ""
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, rec := range rows {
		if k == Block {
			all := map[string]string{}
			for i, c := range cols {
				all[c] = rec[i]
			}
			js, _ := json.Marshal(all)
			day, _ := v5extract.Date(get(rec, "ALLOTMENT_DATE"), false)
			_, err = tx.ExecContext(ctx, `INSERT INTO extract_block_night (run_id, allotment_code, room_category,
				allotment_date, to_sell, sold, row_json) VALUES (?, ?, ?, ?, ?, ?, ?)`,
				runID, get(rec, "ALLOTMENT_CODE"), get(rec, "ROOM_CATEGORY"), day, get(rec, "TO_SELL"), get(rec, "SOLD"), string(js))
		} else {
			arr, _ := v5extract.Date(get(rec, "ARRIVAL"), false)
			dep, _ := v5extract.Date(get(rec, "DEPARTURE"), false)
			_, err = tx.ExecContext(ctx, `INSERT INTO extract_reservation (run_id, confirmation_no, resv_name_id,
				resv_status, arrival, departure, rate_code, block_code, room_type, booked_room_type, room, share_id,
				shared_yn, adults, children) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				runID, get(rec, "CONFIRMATION_NO"), get(rec, "RESV_NAME_ID"), strings.ToUpper(get(rec, "RESV_STATUS")),
				arr, dep, get(rec, "RATE_CODE"), get(rec, "BLOCK_CODE"), get(rec, "ROOM_CATEGORY_LABEL"),
				get(rec, "BOOKED_ROOM_CATEGORY_LABEL"), get(rec, "ROOM"), get(rec, "SHARE_ID"),
				strings.ToUpper(get(rec, "SHARED_YN", "SHARE_YN")), get(rec, "ADULTS"), get(rec, "CHILDREN"))
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}
