package tools

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	_ "modernc.org/sqlite" // the job store's pure Go driver
)

// Job store viewing: the agent reads the store with one SELECT at a time, on a read-only
// connection (mode=ro and query_only), capped in rows. It cannot write the store.

const (
	maxStoreRows     = 500
	defaultStoreRows = 100
)

// openStoreRO opens the job store read-only without creating or migrating anything.
func openStoreRO(env Env) (*sql.DB, error) {
	if env.StorePath == "" {
		return nil, errors.New("no job store is set")
	}
	if _, err := os.Stat(env.StorePath); err != nil {
		return nil, fmt.Errorf("no job store yet at %s", env.StorePath)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(env.StorePath)+"?mode=ro&_pragma=busy_timeout(5000)&_pragma=query_only(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func listStoreTables(ctx context.Context, env Env, _ map[string]any) (string, error) {
	db, err := openStoreRO(env)
	if err != nil {
		return "", err
	}
	defer db.Close()
	var version int
	db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version)
	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		return "", err
	}
	var names []string
	for rows.Next() {
		var n string
		rows.Scan(&n)
		names = append(names, n)
	}
	rows.Close()
	tables := map[string][]string{}
	for _, n := range names {
		cr, err := db.QueryContext(ctx, `SELECT name, type FROM pragma_table_info(?)`, n)
		if err != nil {
			return "", err
		}
		for cr.Next() {
			var c, t string
			cr.Scan(&c, &t)
			tables[n] = append(tables[n], c+" "+t)
		}
		cr.Close()
	}
	b, _ := json.MarshalIndent(map[string]any{"schemaVersion": version, "tables": tables}, "", "  ")
	return string(b), nil
}

// A single statement that starts with SELECT or WITH; the read-only connection is the real guard.
var selectOnly = regexp.MustCompile(`(?is)^\s*(select|with)\b`)

func queryStore(ctx context.Context, env Env, in map[string]any) (string, error) {
	q := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(s(in, "sql")), ";"))
	if !selectOnly.MatchString(q) || strings.Contains(q, ";") {
		return "", errors.New("one SELECT statement only")
	}
	limit := defaultStoreRows
	if v := s(in, "limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return "", errors.New("limit must be a number from 1 to 500")
		}
		limit = min(n, maxStoreRows)
	}
	db, err := openStoreRO(env)
	if err != nil {
		return "", err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, q)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	var out []map[string]any
	more := false
	for rows.Next() {
		if len(out) == limit {
			more = true
			break
		}
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return "", err
		}
		row := map[string]any{}
		for i, c := range cols {
			v := vals[i]
			if bs, ok := v.([]byte); ok {
				v = string(bs)
			}
			if strings.Contains(strings.ToLower(c), "card") {
				v = "«hidden: card column»"
			}
			row[c] = v
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	b, _ := json.MarshalIndent(map[string]any{"columns": cols, "rows": out, "more": more}, "", "  ")
	return string(b), nil
}
