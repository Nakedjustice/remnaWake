package store

import (
	"context"
	"time"
)

const maxAdminAuditLimit = 200

// AdminAuditEntry is one persisted administrative mutation record.
type AdminAuditEntry struct {
	ID        int64
	ActorID   int64
	Op        string
	Summary   string
	CreatedAt time.Time
}

// RecordAdminAudit appends an audit entry for a completed admin mutation.
func (s *Store) RecordAdminAudit(ctx context.Context, actorID int64, op, summary string, at time.Time) error {
	if at.IsZero() {
		at = time.Now()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO admin_audit_log (actor_id, op, summary, created_at)
		VALUES (?, ?, ?, ?)
	`, actorID, op, summary, formatTime(at))
	return err
}

// ListAdminAudit returns the most recent audit entries (newest first), bounded
// to [1, maxAdminAuditLimit].
func (s *Store) ListAdminAudit(ctx context.Context, limit int) ([]AdminAuditEntry, error) {
	if limit < 1 {
		limit = 50
	}
	if limit > maxAdminAuditLimit {
		limit = maxAdminAuditLimit
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, actor_id, op, summary, created_at
		FROM admin_audit_log
		ORDER BY id DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanList(rows, func(sc rowScanner) (AdminAuditEntry, error) {
		var (
			e         AdminAuditEntry
			createdAt string
		)
		if err := sc.Scan(&e.ID, &e.ActorID, &e.Op, &e.Summary, &createdAt); err != nil {
			return AdminAuditEntry{}, err
		}
		e.CreatedAt, _ = parseTime(createdAt)
		return e, nil
	})
}

// DeleteOldAdminAudit prunes audit records older than olderThan.
func (s *Store) DeleteOldAdminAudit(ctx context.Context, olderThan time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `
		DELETE FROM admin_audit_log WHERE created_at < ?
	`, formatTime(olderThan))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
