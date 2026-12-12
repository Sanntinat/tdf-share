package pgstore

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Sanntinat/tdf-share/backend/internal/audit"
)

// Audit implements audit.Store on the audit_events table.
type Audit struct{ db *DB }

// Audit returns the audit log.
func (db *DB) Audit() *Audit { return &Audit{db} }

const auditColumns = `id, time, action, actor, actor_id, file_id, file_name, file_owner, outcome, remote_ip, details, prev_hash, hash`

// Record implements audit.Logger. Inserts are serialized with a
// transaction-scoped advisory lock so every row links to the previous one,
// and IDs have no gaps (a gap would look like a deleted row).
func (a *Audit) Record(ctx context.Context, e audit.Event) error {
	e = audit.Normalize(e)
	err := pgx.BeginFunc(ctx, a.db.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", int64(auditLock)); err != nil {
			return err
		}
		var (
			lastID int64
			prev   string
		)
		err := tx.QueryRow(ctx, "SELECT id, hash FROM audit_events ORDER BY id DESC LIMIT 1").Scan(&lastID, &prev)
		if err != nil && !isNoRows(err) {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO audit_events (`+auditColumns+`)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
			lastID+1, e.Time, string(e.Action), e.Actor, e.ActorID, e.FileID, e.FileName, e.FileOwner,
			e.Outcome, e.RemoteIP, e.Details, prev, audit.Chain(prev, e))
		return err
	})
	if err != nil {
		return fmt.Errorf("record audit event: %w", err)
	}
	return nil
}

// Query implements audit.Store.
func (a *Audit) Query(ctx context.Context, f audit.Filter) ([]audit.Record, error) {
	if f.Limit <= 0 {
		f.Limit = audit.DefaultLimit
	}
	f.Limit = min(f.Limit, audit.MaxLimit)

	var (
		where []string
		args  []any
	)
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args))))
	}
	if len(f.Actions) > 0 {
		actions := make([]string, len(f.Actions))
		for i, act := range f.Actions {
			actions[i] = string(act)
		}
		add("action = ANY(?)", actions)
	}
	if f.Actor != "" {
		add("actor = ?", f.Actor)
	}
	if f.FileID != "" {
		add("file_id = ?", f.FileID)
	}
	if f.Outcome != "" {
		add("outcome = ?", f.Outcome)
	}
	if !f.Since.IsZero() {
		add("time >= ?", f.Since)
	}
	if !f.Until.IsZero() {
		add("time < ?", f.Until)
	}
	if f.Before > 0 {
		add("id < ?", f.Before)
	}
	if f.VisibleTo != "" {
		add("(actor_id = ? OR file_owner = ?)", f.VisibleTo)
	}
	q := `SELECT ` + auditColumns + ` FROM audit_events`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	args = append(args, f.Limit)
	q += " ORDER BY id DESC LIMIT $" + strconv.Itoa(len(args))

	rows, err := a.db.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("query audit log: %w", err)
	}
	return pgx.CollectRows(rows, scanRecord)
}

// Verify implements audit.Store. It streams the table in ID order, so it
// works on logs that don't fit in memory.
func (a *Audit) Verify(ctx context.Context) (audit.Verification, error) {
	rows, err := a.db.pool.Query(ctx, `SELECT `+auditColumns+` FROM audit_events ORDER BY id`)
	if err != nil {
		return audit.Verification{}, fmt.Errorf("verify audit log: %w", err)
	}
	defer rows.Close()
	var scanErr error
	v := audit.VerifyChain(func(yield func(audit.Record) bool) {
		for rows.Next() {
			r, err := scanRecord(rows)
			if err != nil {
				scanErr = err
				return
			}
			if !yield(r) {
				return
			}
		}
	})
	if scanErr != nil {
		return v, scanErr
	}
	if err := rows.Err(); err != nil {
		return v, fmt.Errorf("verify audit log: %w", err)
	}
	return v, nil
}

func scanRecord(row pgx.CollectableRow) (audit.Record, error) {
	var (
		r      audit.Record
		action string
		t      time.Time
	)
	err := row.Scan(&r.ID, &t, &action, &r.Actor, &r.ActorID, &r.FileID, &r.FileName, &r.FileOwner,
		&r.Outcome, &r.RemoteIP, &r.Details, &r.PrevHash, &r.Hash)
	if err != nil {
		return r, fmt.Errorf("scan audit event: %w", err)
	}
	r.Time = t.UTC()
	r.Action = audit.Action(action)
	return r, nil
}
