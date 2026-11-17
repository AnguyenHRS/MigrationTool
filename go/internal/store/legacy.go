package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Sharing migration state with the old tool's data.db (decisions.md 2026-10-24): the old
// tool's create outcomes are taken into jobs, and the views (schema.go) give the rows to write
// back. Only IDs and statuses cross; no content.

// ImportOutcome is what taking over one old-tool record did.
type ImportOutcome string

const (
	ImportTaken    ImportOutcome = "taken"    // the store now holds the old tool's outcome
	ImportSame     ImportOutcome = "same"     // the store already had it (done with the same ID)
	ImportConflict ImportOutcome = "conflict" // done here with another cloud ID: nothing changed
	ImportKept     ImportOutcome = "kept"     // the store's own state goes further: nothing changed
)

// ImportCreate takes the old tool's create outcome for one record: done (with the cloud ID and,
// for reservations, the confirmation number), inflight (outcome unknown: the next post reads
// the cloud before it creates) or failed (tried again on the next post). A done job is never
// changed; a job here that is further along than the old outcome is kept.
func (s *Store) ImportCreate(ctx context.Context, entity, srcID string, status Status, dstID, confirmation, cause string) (ImportOutcome, error) {
	if s.readOnly {
		return "", errors.New("job store is read-only")
	}
	if status != Done && status != Inflight && status != Failed {
		return "", fmt.Errorf("import %s %s: status %s cannot be taken over", entity, srcID, status)
	}
	if status == Done && dstID == "" {
		return "", fmt.Errorf("import %s %s: done without a cloud ID", entity, srcID)
	}
	cur, ok, err := s.Get(ctx, entity, srcID, StepCreate)
	if err != nil {
		return "", err
	}
	switch {
	case ok && cur.Status == Done && status != Done:
		return ImportKept, nil // created here; the old tool's failed or unknown try changes nothing
	case ok && cur.Status == Done && cur.DstID == dstID:
		return ImportSame, nil
	case ok && cur.Status == Done:
		return ImportConflict, nil
	case ok && !takesOver(cur.Status, status):
		return ImportKept, nil
	}
	t := now()
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO jobs (entity, src_id, step, status, dst_id, last_error, updated_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (entity, src_id, step) DO UPDATE SET
			status = excluded.status, dst_id = excluded.dst_id, last_error = excluded.last_error,
			waiting_on = '', updated_at = excluded.updated_at`,
		entity, srcID, StepCreate, status, dstID, Scrub(cause), t, t); err != nil {
		return "", fmt.Errorf("import %s %s: %w", entity, srcID, err)
	}
	if confirmation != "" {
		if err := s.SetConfirmation(ctx, entity, srcID, confirmation); err != nil {
			return "", err
		}
	}
	return ImportTaken, nil
}

// takesOver reports whether the old tool's outcome moves a job here further: done always (a
// done job was handled before); unknown over pending, waiting and failed (the next post must
// read the cloud first); failed over pending only.
func takesOver(here, old Status) bool {
	switch old {
	case Done:
		return true
	case Inflight:
		return here == Pending || here == Waiting || here == Failed
	default:
		return here == Pending
	}
}

// LegacyRow is one record as the old tool's tables hold it, read from the store's views.
type LegacyRow struct {
	SrcID, DstID               string
	CreateDateTime             string // RFC 3339, as the store keeps it
	UpdateDateTime             string
	CreateStatus, UpdateStatus string // Success, Failed, Pending, Waiting, Unknown ("" for no later steps)
	DstConfirmationID          string // reservations
	// Share columns of reservations as the old tool fills them (phase 18a): false is written
	// as NULL. SharePartners are the leg's V5 share partners, one CombineShares row each.
	IsShared, CompleteCombineShare, HasRateAmountShare bool
	SharePartners                                      []string
}

// reservationSelect is the Reservation view's query for this store: a store older than version
// 8 has no mark column, so no combine job can be marked MarkShareBroken in it.
func (s *Store) reservationSelect() string {
	if s.version < 8 {
		return reservationSelect
	}
	return reservationSelectV11
}

// LegacyRows returns the records of one entity (EntityProfile or EntityReservation) as the old
// tool's Profile / Reservation tables hold them (the views of schema version 2).
func (s *Store) LegacyRows(ctx context.Context, entity string) ([]LegacyRow, error) {
	if s.version < 2 {
		return nil, errors.New("job store schema version 1: open it once with this tool to upgrade")
	}
	var q string
	switch entity {
	case EntityProfile:
		q = `SELECT SrcId, DstId, CreateDateTime, UpdateDateTime, CreateStatus, UpdateStatus, NULL, NULL, NULL, NULL, NULL FROM Profile`
	case EntityReservation:
		q = s.withShareLegs() + `SELECT SrcId, DstId, CreateDateTime, UpdateDateTime, CreateStatus, UpdateStatus, DstConfirmationId,
			IsShared, CompleteCombineShare, HasRateAmountShare, SrcCombineShares FROM (` + s.reservationSelect() + `)`
	default:
		return nil, fmt.Errorf("entity %s is not shared with the old tool", entity)
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY SrcId`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LegacyRow
	for rows.Next() {
		var r LegacyRow
		var dst, upd, us, conf, partners sql.NullString
		var shared, complete, rated sql.NullBool
		if err := rows.Scan(&r.SrcID, &dst, &r.CreateDateTime, &upd, &r.CreateStatus, &us, &conf, &shared, &complete, &rated, &partners); err != nil {
			return nil, err
		}
		r.DstID, r.UpdateDateTime, r.UpdateStatus, r.DstConfirmationID = dst.String, upd.String, us.String, conf.String
		r.IsShared, r.CompleteCombineShare, r.HasRateAmountShare = shared.Bool, complete.Bool, rated.Bool
		if partners.String != "" {
			r.SharePartners = strings.Split(partners.String, ",")
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CreateCount is the number of records of an entity (its create jobs).
func (s *Store) CreateCount(ctx context.Context, entity string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs WHERE entity = ? AND step = ?`, entity, StepCreate).Scan(&n)
	return n, err
}
