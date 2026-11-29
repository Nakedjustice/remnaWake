package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// InfraServer is one rented hosting server tracked for infrastructure-cost
// monitoring. Price is a whole number in the server's own Currency (ISO 4217);
// PeriodMonths is the billing period (1 = monthly, 3 = quarterly). NextDueAt is
// the next payment due date (zero = not set). RemindedStage dedups payment
// reminders: 0 none, 1 pre-due sent, 2 overdue sent.
type InfraServer struct {
	ID            int64
	Name          string
	Hoster        string
	Country       string
	CPUCores      int
	RAMMB         int
	Price         int
	Currency      string
	PeriodMonths  int
	NextDueAt     time.Time
	RemindedStage int
	SortOrder     int
	Notes         string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// infraDueArg renders NextDueAt for storage: NULL when unset, RFC3339 otherwise.
func infraDueArg(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return formatTime(t)
}

const infraServerColumns = `id, name, hoster, country, cpu_cores, ram_mb, price, currency,
	period_months, next_due_at, reminded_stage, sort_order, notes, created_at, updated_at`

// scanInfraServer reads one row in infraServerColumns order.
func scanInfraServer(sc rowScanner) (InfraServer, error) {
	var (
		srv          InfraServer
		due          sql.NullString
		created, upd string
	)
	if err := sc.Scan(&srv.ID, &srv.Name, &srv.Hoster, &srv.Country, &srv.CPUCores, &srv.RAMMB,
		&srv.Price, &srv.Currency, &srv.PeriodMonths, &due, &srv.RemindedStage, &srv.SortOrder, &srv.Notes,
		&created, &upd); err != nil {
		return InfraServer{}, err
	}
	if due.Valid {
		srv.NextDueAt, _ = parseTime(due.String)
	}
	srv.CreatedAt, _ = parseTime(created)
	srv.UpdatedAt, _ = parseTime(upd)
	return srv, nil
}

// CreateInfraServer inserts a new server and returns its id. When SortOrder is
// zero, the server is appended after the current highest sort_order.
func (s *Store) CreateInfraServer(ctx context.Context, srv InfraServer) (int64, error) {
	now := formatTime(time.Now())
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO infra_servers
		  (name, hoster, country, cpu_cores, ram_mb, price, currency, period_months, next_due_at, reminded_stage, sort_order, notes, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CASE WHEN ? > 0 THEN ? ELSE (SELECT COALESCE(MAX(sort_order), 0) + 1 FROM infra_servers) END, ?, ?, ?)
	`, srv.Name, srv.Hoster, srv.Country, srv.CPUCores, srv.RAMMB, srv.Price, srv.Currency,
		srv.PeriodMonths, infraDueArg(srv.NextDueAt), srv.RemindedStage, srv.SortOrder, srv.SortOrder, srv.Notes, now, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ListInfraServers returns every server in its saved display order, falling
// back to id for ties.
func (s *Store) ListInfraServers(ctx context.Context) ([]InfraServer, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+infraServerColumns+` FROM infra_servers
		ORDER BY sort_order ASC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanList(rows, scanInfraServer)
}

// GetInfraServer returns the server with id, or (nil, nil) when absent.
func (s *Store) GetInfraServer(ctx context.Context, id int64) (*InfraServer, error) {
	srv, err := scanInfraServer(s.db.QueryRowContext(ctx,
		`SELECT `+infraServerColumns+` FROM infra_servers WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &srv, nil
}

// UpdateInfraServer overwrites the editable fields of an existing server and
// resets reminded_stage to 0 (the due date or amount may have changed, so the
// reminder cycle re-arms). found is false when no row has the given id.
func (s *Store) UpdateInfraServer(ctx context.Context, srv InfraServer) (bool, error) {
	now := formatTime(time.Now())
	res, err := s.db.ExecContext(ctx, `
		UPDATE infra_servers SET
		  name = ?, hoster = ?, country = ?, cpu_cores = ?, ram_mb = ?, price = ?, currency = ?,
		  period_months = ?, next_due_at = ?, reminded_stage = 0, notes = ?, updated_at = ?
		WHERE id = ?
	`, srv.Name, srv.Hoster, srv.Country, srv.CPUCores, srv.RAMMB, srv.Price, srv.Currency,
		srv.PeriodMonths, infraDueArg(srv.NextDueAt), srv.Notes, now, srv.ID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// DeleteInfraServer removes a server. found is false when no row had the id.
func (s *Store) DeleteInfraServer(ctx context.Context, id int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM infra_servers WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// SetInfraServerRemindedStage records how far the payment-reminder cycle has
// progressed for a server (see InfraServer.RemindedStage).
func (s *Store) SetInfraServerRemindedStage(ctx context.Context, id int64, stage int) (bool, error) {
	now := formatTime(time.Now())
	res, err := s.db.ExecContext(ctx,
		`UPDATE infra_servers SET reminded_stage = ?, updated_at = ? WHERE id = ?`, stage, now, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ReorderInfraServers persists a custom display order for infrastructure
// servers. Existing servers listed in ids come first in that exact order; any
// remaining servers (for example created concurrently) follow in their prior
// order so nothing is dropped or reset to zero.
func (s *Store) ReorderInfraServers(ctx context.Context, ids []int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx, `SELECT id FROM infra_servers ORDER BY sort_order ASC, id ASC`)
	if err != nil {
		return err
	}
	existing, err := scanList(rows, func(r rowScanner) (int64, error) {
		var id int64
		return id, r.Scan(&id)
	})
	rows.Close()
	if err != nil {
		return err
	}

	present := make(map[int64]bool, len(existing))
	for _, id := range existing {
		present[id] = true
	}
	ordered := make([]int64, 0, len(existing))
	seen := make(map[int64]bool, len(existing))
	for _, id := range ids {
		if present[id] && !seen[id] {
			ordered = append(ordered, id)
			seen[id] = true
		}
	}
	for _, id := range existing {
		if !seen[id] {
			ordered = append(ordered, id)
		}
	}

	now := formatTime(time.Now())
	for i, id := range ordered {
		if _, err := tx.ExecContext(ctx,
			`UPDATE infra_servers SET sort_order = ?, updated_at = ? WHERE id = ?`, i+1, now, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
