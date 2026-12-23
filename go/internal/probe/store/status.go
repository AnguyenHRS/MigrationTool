package store

import (
	"context"
	"database/sql"
)

// Status is what `probe status` and GET /status show. It holds counts and dates only, never XML.
type Status struct {
	Messages       int            `json:"messages"`
	MessagesByType map[string]int `json:"messagesByType"`
	Repeats        int            `json:"repeats"`
	ParseErrors    int            `json:"parseErrors"`
	LastMessageAt  string         `json:"lastMessageAt,omitempty"`
	Records        map[string]int `json:"records"` // newest message per V5 record, by kind
	BusinessDate   string         `json:"businessDate,omitempty"`
	LastExtracts   []ExtractRun   `json:"lastExtracts"`
	LastCheckAt    string         `json:"lastCheckAt,omitempty"`
	LastCheckGaps  int            `json:"lastCheckGaps"`
	GapsByKind     map[string]int `json:"gapsByKind,omitempty"`
}

// ExtractRun is one Oracle extract of one kind.
type ExtractRun struct {
	ID           int64  `json:"id"`
	Kind         string `json:"kind"`
	StartedAt    string `json:"startedAt"`
	BusinessDate string `json:"businessDate"`
	Rows         int    `json:"rows"`
	CSV          string `json:"csv,omitempty"`
	Error        string `json:"error,omitempty"`
}

// Status reads the counts.
func (d *DB) Status(ctx context.Context) (Status, error) {
	st := Status{MessagesByType: map[string]int{}, Records: map[string]int{}, GapsByKind: map[string]int{}}
	var last sql.NullString
	if err := d.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(repeats), 0),
		COALESCE(SUM(parse_error <> ''), 0), MAX(received_at) FROM oxi_message`).Scan(&st.Messages, &st.Repeats, &st.ParseErrors, &last); err != nil {
		return st, err
	}
	st.LastMessageAt = last.String
	if err := countInto(ctx, d.DB, `SELECT CASE WHEN kind <> '' THEN kind ELSE lower(message_type) END, COUNT(*) FROM oxi_message GROUP BY 1`, st.MessagesByType); err != nil {
		return st, err
	}
	if err := countInto(ctx, d.DB, `SELECT kind, COUNT(*) FROM oxi_latest GROUP BY kind`, st.Records); err != nil {
		return st, err
	}
	runs, err := d.LastExtracts(ctx)
	if err != nil {
		return st, err
	}
	st.LastExtracts = runs
	for _, r := range runs {
		if r.Error == "" && r.BusinessDate > st.BusinessDate {
			st.BusinessDate = r.BusinessDate
		}
	}
	var checkID sql.NullInt64
	var at sql.NullString
	err = d.QueryRowContext(ctx, `SELECT id, at, gaps FROM check_run ORDER BY id DESC LIMIT 1`).Scan(&checkID, &at, &st.LastCheckGaps)
	if err != nil && err != sql.ErrNoRows {
		return st, err
	}
	st.LastCheckAt = at.String
	if checkID.Valid {
		if err := countInto(ctx, d.DB, `SELECT kind || ' ' || gap, COUNT(*) FROM sync_gap WHERE check_id = ? GROUP BY 1`, st.GapsByKind, checkID.Int64); err != nil {
			return st, err
		}
	}
	return st, nil
}

// LastExtracts is the newest run of each extract kind.
func (d *DB) LastExtracts(ctx context.Context) ([]ExtractRun, error) {
	rows, err := d.QueryContext(ctx, `SELECT id, kind, started_at, business_date, row_count, csv_path, error
		FROM extract_run WHERE id IN (SELECT MAX(id) FROM extract_run GROUP BY kind) ORDER BY kind`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ExtractRun
	for rows.Next() {
		var r ExtractRun
		if err := rows.Scan(&r.ID, &r.Kind, &r.StartedAt, &r.BusinessDate, &r.Rows, &r.CSV, &r.Error); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LastGoodExtract is the newest run of a kind that finished without an error (0 when none).
func (d *DB) LastGoodExtract(ctx context.Context, kind string) (ExtractRun, error) {
	var r ExtractRun
	err := d.QueryRowContext(ctx, `SELECT id, kind, started_at, business_date, row_count, csv_path, error FROM extract_run
		WHERE kind = ? AND error = '' AND finished_at <> '' ORDER BY id DESC LIMIT 1`, kind).
		Scan(&r.ID, &r.Kind, &r.StartedAt, &r.BusinessDate, &r.Rows, &r.CSV, &r.Error)
	if err == sql.ErrNoRows {
		return ExtractRun{}, nil
	}
	return r, err
}

func countInto(ctx context.Context, db *sql.DB, q string, dst map[string]int, args ...any) error {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return err
		}
		dst[k] = n
	}
	return rows.Err()
}
