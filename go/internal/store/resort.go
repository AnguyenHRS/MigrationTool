package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// The V5 resort of the store's exports (phase 50, user 2026-11-29): chain hotels are exported
// one at a time and copied into their hotel folder by hand, so an export can land in the wrong
// folder. The first post records the resort of its files (table meta, key v5_resort) and
// validate warns when a later export has another one. It is a record only: there is no V5 →
// OPERA Cloud hotel mapping, the folder gives the hotel.

// V5Resort is the resort recorded by the store's first post; "" when none (never posted with
// this build, or a store older than version 14).
func (s *Store) V5Resort(ctx context.Context) (string, error) {
	if s.version < 14 {
		return "", nil
	}
	var r string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'v5_resort'`).Scan(&r)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("job store V5 resort: %w", err)
	}
	return r, nil
}

// NoteV5Resort records the resort of a post when the store has none yet: the first post's
// resort stays, a later one never replaces it. An empty resort records nothing.
func (s *Store) NoteV5Resort(ctx context.Context, resort string) error {
	resort = strings.TrimSpace(resort)
	if resort == "" {
		return nil
	}
	if err := s.writable(); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES ('v5_resort', ?) ON CONFLICT (key) DO NOTHING`, resort); err != nil {
		return fmt.Errorf("job store V5 resort: %w", err)
	}
	return nil
}
