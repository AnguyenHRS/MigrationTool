package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// The keyword type of the V5 ID stamp in use (phase 48, user 2026-11-28): the store records the
// type its profiles were stamped with (table meta, key stamp_type). Changing setting
// v5IdKeywordType while profiles are stamped with another type is refused: the stamp search
// would no longer find them, and every one would be created again. Removing the stamps (Remove
// keywords, phase 22c) or a new job store lifts it.

// StampType is the stamp type recorded by the last post that stamped; "" when none (or in a
// store older than version 14).
func (s *Store) StampType(ctx context.Context) (string, error) {
	if s.version < 14 {
		return "", nil
	}
	var t string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'stamp_type'`).Scan(&t)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("job store stamp type: %w", err)
	}
	return t, nil
}

// SetStampType records the stamp type of a post.
func (s *Store) SetStampType(ctx context.Context, t string) error {
	if err := s.writable(); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES ('stamp_type', ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, t)
	if err != nil {
		return fmt.Errorf("job store stamp type: %w", err)
	}
	return nil
}

// StampedProfiles counts the profiles that may carry the recorded stamp: done profile creates
// whose stamp was not removed (no done stampRemoval job).
func (s *Store) StampedProfiles(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs p WHERE p.entity = ? AND p.step = ? AND p.status = 'done'
		AND NOT EXISTS (SELECT 1 FROM jobs r WHERE r.entity = ? AND r.src_id = p.src_id AND r.step = ? AND r.status = 'done')`,
		EntityProfile, StepCreate, EntityStampRemoval, StepRemove).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("job store stamped profiles: %w", err)
	}
	return n, nil
}

// StampTypeChange returns why the store refuses stamp type next ("" = allowed): profiles are
// stamped with another type. old is the type to compare when the store recorded none (the
// settings before the change; "" = unknown). Switching the stamp off is allowed: it searches
// nothing, and switching the same type back on finds the profiles again.
func (s *Store) StampTypeChange(ctx context.Context, old, next string) (string, error) {
	rec, err := s.StampType(ctx)
	if err != nil {
		return "", err
	}
	if rec != "" {
		old = rec
	}
	old, next = strings.TrimSpace(old), strings.TrimSpace(next)
	if old == "" || next == "" || strings.EqualFold(old, next) {
		return "", nil
	}
	n, err := s.StampedProfiles(ctx)
	if err != nil || n == 0 {
		return "", err
	}
	return fmt.Sprintf("%d profiles are stamped with %s; changing the type would create them again (remove the keywords in Post migration utilities first, or use a new job store)", n, old), nil
}
