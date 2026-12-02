package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct {
	db *sql.DB
}

const schema = `
CREATE TABLE IF NOT EXISTS tariffs (
  plan       TEXT NOT NULL DEFAULT 'standard',
  months     INTEGER NOT NULL,
  price      INTEGER NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (plan, months)
);
CREATE TABLE IF NOT EXISTS traffic_extension_options (
  traffic_gb INTEGER PRIMARY KEY,
  price      INTEGER NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS plans (
  code         TEXT PRIMARY KEY,
  name         TEXT NOT NULL,
  tag          TEXT NOT NULL DEFAULT '',
  squad_uuid   TEXT NOT NULL DEFAULT '',
  traffic_gb   INTEGER NOT NULL DEFAULT 0,
  device_limit INTEGER NOT NULL DEFAULT 0,
  created_at   TEXT NOT NULL,
  updated_at   TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS notified_users (
  remnawave_user_id INTEGER PRIMARY KEY,
  uuid              TEXT NOT NULL,
  username          TEXT NOT NULL,
  telegram_id       INTEGER NOT NULL,
  expire_at         TEXT NOT NULL,
  updated_at        TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS payment_requests (
  id                INTEGER PRIMARY KEY AUTOINCREMENT,
  remnawave_user_id INTEGER NOT NULL,
  uuid              TEXT NOT NULL,
  username          TEXT NOT NULL,
  telegram_id       INTEGER NOT NULL,
  months            INTEGER NOT NULL,
  price             INTEGER NOT NULL,
  expire_at         TEXT NOT NULL,
  status            TEXT NOT NULL,
  created_at        TEXT NOT NULL,
  confirmed_at      TEXT,
  payer_telegram_id INTEGER NOT NULL DEFAULT 0,
  payer_username    TEXT NOT NULL DEFAULT '',
  screenshot_file_id TEXT NOT NULL DEFAULT '',
  screenshot_is_document INTEGER NOT NULL DEFAULT 0,
  provider           TEXT NOT NULL DEFAULT 'p2p',
  provider_txn_id    TEXT NOT NULL DEFAULT '',
  plan               TEXT NOT NULL DEFAULT 'standard',
  kind               TEXT NOT NULL DEFAULT 'subscription',
  traffic_gb         INTEGER NOT NULL DEFAULT 0,
  base_traffic_limit_bytes INTEGER NOT NULL DEFAULT 0,
  extra_traffic_bytes INTEGER NOT NULL DEFAULT 0,
  extension_expires_at TEXT,
  extension_restored_at TEXT
);
CREATE TABLE IF NOT EXISTS invite_requests (
  id                  INTEGER PRIMARY KEY AUTOINCREMENT,
  inviter_telegram_id INTEGER NOT NULL,
  inviter_username    TEXT NOT NULL DEFAULT '',
  new_username        TEXT NOT NULL,
  months              INTEGER NOT NULL DEFAULT 1,
  price               INTEGER NOT NULL DEFAULT 0,
  plan                TEXT NOT NULL DEFAULT 'standard',
  status              TEXT NOT NULL,
  created_at          TEXT NOT NULL,
  resolved_at         TEXT
);
-- Read on every cabinet open (chat and mini app), so it must not scan the table.
CREATE INDEX IF NOT EXISTS idx_invite_requests_inviter ON invite_requests(inviter_telegram_id);
CREATE TABLE IF NOT EXISTS trial_requests (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  telegram_id INTEGER NOT NULL,
  username    TEXT NOT NULL,
  status      TEXT NOT NULL,
  created_at  TEXT NOT NULL,
  resolved_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_trial_requests_status ON trial_requests(status);
CREATE TABLE IF NOT EXISTS gift_codes (
  id                   INTEGER PRIMARY KEY AUTOINCREMENT,
  code                 TEXT NOT NULL UNIQUE,
  buyer_telegram_id    INTEGER NOT NULL,
  buyer_username       TEXT NOT NULL DEFAULT '',
  months               INTEGER NOT NULL,
  price                INTEGER NOT NULL DEFAULT 0,
  plan                 TEXT NOT NULL DEFAULT 'standard',
  status               TEXT NOT NULL,
  redeemer_telegram_id INTEGER NOT NULL DEFAULT 0,
  redeemed_username    TEXT NOT NULL DEFAULT '',
  created_at           TEXT NOT NULL,
  issued_at            TEXT,
  resolved_at          TEXT
);
-- Same: "мои подарки" is part of every cabinet payload.
CREATE INDEX IF NOT EXISTS idx_gift_codes_buyer ON gift_codes(buyer_telegram_id);
CREATE TABLE IF NOT EXISTS settings (
  key        TEXT PRIMARY KEY,
  value      TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS sent_notifications (
  remnawave_user_id INTEGER NOT NULL,
  kind              TEXT NOT NULL,
  milestone         INTEGER NOT NULL,
  expire_at         TEXT NOT NULL,
  sent_at           TEXT NOT NULL,
  PRIMARY KEY (remnawave_user_id, kind, milestone, expire_at)
);
CREATE TABLE IF NOT EXISTS trial_claims (
  telegram_id INTEGER PRIMARY KEY,
  username    TEXT NOT NULL,
  claimed_at  TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS notification_prefs (
  telegram_id   INTEGER PRIMARY KEY,
  expiry_muted  INTEGER NOT NULL DEFAULT 0,
  winback_muted INTEGER NOT NULL DEFAULT 0,
  traffic_muted INTEGER NOT NULL DEFAULT 0,
  updated_at    TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS support_messages (
  id                 INTEGER PRIMARY KEY AUTOINCREMENT,
  user_telegram_id   INTEGER NOT NULL,
  user_username      TEXT NOT NULL DEFAULT '',
  from_admin         INTEGER NOT NULL,
  author_telegram_id INTEGER NOT NULL DEFAULT 0,
  text               TEXT NOT NULL,
  created_at         TEXT NOT NULL,
  read_by_user       INTEGER NOT NULL DEFAULT 0,
  read_by_admin      INTEGER NOT NULL DEFAULT 0,
  ticket_id          INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_support_user ON support_messages(user_telegram_id);
CREATE TABLE IF NOT EXISTS support_tickets (
  id               INTEGER PRIMARY KEY AUTOINCREMENT,
  user_telegram_id INTEGER NOT NULL,
  user_username    TEXT NOT NULL DEFAULT '',
  subject          TEXT NOT NULL DEFAULT '',
  status           TEXT NOT NULL DEFAULT 'open',
  created_at       TEXT NOT NULL,
  closed_at        TEXT,
  closed_by        TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_support_tickets_user ON support_tickets(user_telegram_id, status);
CREATE INDEX IF NOT EXISTS idx_support_tickets_status ON support_tickets(status);
CREATE TABLE IF NOT EXISTS referrals (
  referred_telegram_id INTEGER PRIMARY KEY,
  referrer_telegram_id INTEGER NOT NULL,
  status               TEXT NOT NULL DEFAULT 'pending',
  created_at           TEXT NOT NULL,
  credited_at          TEXT
);
CREATE INDEX IF NOT EXISTS idx_referrals_referrer ON referrals(referrer_telegram_id);
CREATE TABLE IF NOT EXISTS infra_servers (
  id             INTEGER PRIMARY KEY AUTOINCREMENT,
  name           TEXT NOT NULL,
  hoster         TEXT NOT NULL DEFAULT '',
  country        TEXT NOT NULL DEFAULT '',
  cpu_cores      INTEGER NOT NULL DEFAULT 0,
  ram_mb         INTEGER NOT NULL DEFAULT 0,
  price          INTEGER NOT NULL DEFAULT 0,
  currency       TEXT NOT NULL DEFAULT 'USD',
  period_months  INTEGER NOT NULL DEFAULT 1,
  next_due_at    TEXT,
  reminded_stage INTEGER NOT NULL DEFAULT 0,
  sort_order     INTEGER NOT NULL DEFAULT 0,
  notes          TEXT NOT NULL DEFAULT '',
  created_at     TEXT NOT NULL,
  updated_at     TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS fx_rates (
  currency        TEXT PRIMARY KEY,
  auto_rate       REAL,
  auto_updated_at TEXT,
  manual_rate     REAL,
  updated_at      TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS proxy_notif_muted (
  proxy_key  TEXT PRIMARY KEY,
  muted      INTEGER NOT NULL DEFAULT 1,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS registration_guards (
  telegram_id     INTEGER PRIMARY KEY,
  username        TEXT NOT NULL DEFAULT '',
  first_name      TEXT NOT NULL DEFAULT '',
  last_name       TEXT NOT NULL DEFAULT '',
  matched_pattern TEXT NOT NULL DEFAULT '',
  blocked         INTEGER NOT NULL DEFAULT 0,
  created_at      TEXT NOT NULL,
  updated_at      TEXT NOT NULL,
  unblocked_at    TEXT
);
CREATE TABLE IF NOT EXISTS admin_audit_log (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  actor_id   INTEGER NOT NULL,
  op         TEXT NOT NULL,
  summary    TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_admin_audit_log_created ON admin_audit_log(created_at DESC, id DESC);
`

// New opens (creating if needed) the SQLite database at path and applies migrations.
func New(path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
	}
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=temp_store(MEMORY)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	// SQLite allows a single writer at a time; capping the Go pool to one
	// connection serialises read/write transactions cleanly and prevents
	// SQLITE_BUSY errors when concurrent chat handlers and HTTP requests run.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	for _, m := range []struct {
		name string
		fn   func(*sql.DB) error
	}{
		{"payment request columns", ensurePaymentRequestColumns},
		{"tariffs plan column", ensureTariffPlanColumn},
		{"plan columns", ensurePlanColumns},
		{"traffic extension columns", ensureTrafficExtensionColumns},
		{"payment request indexes", ensurePaymentRequestIndexes},
		{"support tickets", ensureSupportTicketSchema},
		{"infra server columns", ensureInfraServerColumns},
		{"notification prefs columns", ensureNotificationPrefsColumns},
	} {
		if err := m.fn(db); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("migrate %s: %w", m.name, err)
		}
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// Ping verifies that the underlying SQLite connection responds.
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

func formatTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func parseTime(s string) (time.Time, error) { return time.Parse(time.RFC3339, s) }

// parseNullTime decodes an optional RFC3339 column; NULL and unparseable
// values yield nil.
func parseNullTime(ns sql.NullString) *time.Time {
	if !ns.Valid {
		return nil
	}
	if ts, e := parseTime(ns.String); e == nil {
		return &ts
	}
	return nil
}

// applyRequestTimes decodes the shared timestamp columns of a
// payment_requests row.
func applyRequestTimes(r *PaymentRequest, exp, created string, confirmed sql.NullString) {
	r.ExpireAt, _ = parseTime(exp)
	r.CreatedAt, _ = parseTime(created)
	r.ConfirmedAt = parseNullTime(confirmed)
}

// tableColumns returns the set of column names of table.
func tableColumns(db *sql.DB, table string) (map[string]bool, error) {
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return scanMap(rows, func(r rowScanner) (string, bool, error) {
		var (
			cid, notnull, pk int
			name, ctype      string
			dflt             sql.NullString
		)
		if err := r.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return name, false, err
		}
		return name, true, nil
	})
}

// columnDef is one additive column: name plus its ALTER TABLE definition.
type columnDef struct{ name, def string }

// ensureColumns adds every missing column to a table in order. Idempotent.
func ensureColumns(db *sql.DB, table string, cols ...columnDef) error {
	existing, err := tableColumns(db, table)
	if err != nil {
		return err
	}
	for _, c := range cols {
		if existing[c.name] {
			continue
		}
		if _, err := db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + c.name + ` ` + c.def); err != nil {
			return err
		}
	}
	return nil
}

// ensurePaymentRequestColumns adds the payer_* columns to payment_requests when
// an older database created the table without them. Idempotent.
func ensurePaymentRequestColumns(db *sql.DB) error {
	return ensureColumns(db, "payment_requests",
		columnDef{"payer_telegram_id", "INTEGER NOT NULL DEFAULT 0"},
		columnDef{"payer_username", "TEXT NOT NULL DEFAULT ''"},
		columnDef{"screenshot_file_id", "TEXT NOT NULL DEFAULT ''"},
		columnDef{"screenshot_is_document", "INTEGER NOT NULL DEFAULT 0"},
		columnDef{"provider", "TEXT NOT NULL DEFAULT 'p2p'"},
		columnDef{"provider_txn_id", "TEXT NOT NULL DEFAULT ''"},
	)
}

// ensureTariffPlanColumn rebuilds the tariffs table with the composite
// (plan, months) primary key when an older database still has months as the
// sole key. SQLite cannot alter a primary key in place, so the table is
// copied; existing rows become the 'standard' plan. Idempotent.
func ensureTariffPlanColumn(db *sql.DB) error {
	existing, err := tableColumns(db, "tariffs")
	if err != nil {
		return err
	}
	if existing["plan"] {
		return nil
	}

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`
		CREATE TABLE tariffs_new (
		  plan       TEXT NOT NULL DEFAULT 'standard',
		  months     INTEGER NOT NULL,
		  price      INTEGER NOT NULL,
		  created_at TEXT NOT NULL,
		  updated_at TEXT NOT NULL,
		  PRIMARY KEY (plan, months)
		)
	`); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		INSERT INTO tariffs_new (plan, months, price, created_at, updated_at)
		SELECT 'standard', months, price, created_at, updated_at FROM tariffs
	`); err != nil {
		return err
	}
	if _, err := tx.Exec(`DROP TABLE tariffs`); err != nil {
		return err
	}
	if _, err := tx.Exec(`ALTER TABLE tariffs_new RENAME TO tariffs`); err != nil {
		return err
	}
	return tx.Commit()
}

// ensurePlanColumns adds the plan column to the request tables when an older
// database created them without it. Idempotent.
func ensurePlanColumns(db *sql.DB) error {
	for _, table := range []string{"payment_requests", "invite_requests", "gift_codes"} {
		if err := ensureColumns(db, table, columnDef{"plan", "TEXT NOT NULL DEFAULT 'standard'"}); err != nil {
			return err
		}
	}
	return nil
}

func ensureTrafficExtensionColumns(db *sql.DB) error {
	return ensureColumns(db, "payment_requests",
		columnDef{"kind", "TEXT NOT NULL DEFAULT 'subscription'"},
		columnDef{"traffic_gb", "INTEGER NOT NULL DEFAULT 0"},
		columnDef{"base_traffic_limit_bytes", "INTEGER NOT NULL DEFAULT 0"},
		columnDef{"extra_traffic_bytes", "INTEGER NOT NULL DEFAULT 0"},
		columnDef{"extension_expires_at", "TEXT"},
		columnDef{"extension_restored_at", "TEXT"},
	)
}

func ensureNotificationPrefsColumns(db *sql.DB) error {
	return ensureColumns(db, "notification_prefs",
		columnDef{"traffic_muted", "INTEGER NOT NULL DEFAULT 0"},
	)
}

// ensureSupportTicketSchema adds the ticket_id column to support_messages when
// an older database created the table without it, then adopts any pre-ticket
// rows into one open legacy ticket per user. Idempotent: after the first run no
// ticket_id = 0 rows remain, so re-running changes nothing. Nothing is deleted.
func ensureSupportTicketSchema(db *sql.DB) error {
	existing, err := tableColumns(db, "support_messages")
	if err != nil {
		return err
	}
	if !existing["ticket_id"] {
		if _, err := db.Exec(`ALTER TABLE support_messages ADD COLUMN ticket_id INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	// The index lives here, not in the schema const: on a legacy database the
	// table exists without ticket_id until the ALTER above runs, so a schema
	// const index on that column would fail store.New.
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_support_messages_ticket ON support_messages(ticket_id)`); err != nil {
		return err
	}

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	rows, err := tx.Query(`
		SELECT o.user_telegram_id,
		       COALESCE((SELECT user_username FROM support_messages
		                 WHERE user_telegram_id = o.user_telegram_id AND ticket_id = 0 AND user_username != ''
		                 ORDER BY id DESC LIMIT 1), ''),
		       MIN(o.created_at)
		FROM support_messages o
		WHERE o.ticket_id = 0
		GROUP BY o.user_telegram_id
	`)
	if err != nil {
		return err
	}
	type orphan struct {
		user      int64
		username  string
		createdAt string
	}
	var orphans []orphan
	for rows.Next() {
		var o orphan
		if err := rows.Scan(&o.user, &o.username, &o.createdAt); err != nil {
			rows.Close()
			return err
		}
		orphans = append(orphans, o)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if len(orphans) == 0 {
		return tx.Commit()
	}
	for _, o := range orphans {
		res, err := tx.Exec(`
			INSERT INTO support_tickets (user_telegram_id, user_username, subject, status, created_at)
			VALUES (?, ?, '', 'open', ?)`, o.user, o.username, o.createdAt)
		if err != nil {
			return err
		}
		ticketID, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE support_messages SET ticket_id = ? WHERE user_telegram_id = ? AND ticket_id = 0`, ticketID, o.user); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func ensurePaymentRequestIndexes(db *sql.DB) error {
	// The two uuid-keyed indexes are dropped rather than kept: Remnawave v3
	// removed the panel uuid, so the column is now written empty and an index
	// over it would only cost write throughput. Dropping an index is reversible
	// — a rollback to a v2 build recreates them from its own migration.
	_, err := db.Exec(`
		CREATE INDEX IF NOT EXISTS idx_payment_requests_created_at ON payment_requests(created_at);
		CREATE INDEX IF NOT EXISTS idx_payment_requests_status_resolved ON payment_requests(status, confirmed_at);
		CREATE INDEX IF NOT EXISTS idx_payment_requests_user_status_resolved ON payment_requests(remnawave_user_id, status, confirmed_at);
		CREATE INDEX IF NOT EXISTS idx_payment_requests_provider ON payment_requests(provider);
		CREATE INDEX IF NOT EXISTS idx_payment_requests_provider_txn ON payment_requests(provider_txn_id);
		CREATE INDEX IF NOT EXISTS idx_payment_requests_traffic_active_user ON payment_requests(remnawave_user_id, kind, status, extension_expires_at, extension_restored_at);
		DROP INDEX IF EXISTS idx_payment_requests_uuid_status_resolved;
		DROP INDEX IF EXISTS idx_payment_requests_traffic_active;
	`)
	return err
}

// ensureInfraServerColumns adds the sort_order column to infra_servers when an
// older database created the table without it, backfilling existing rows in
// their previous due-date order so the list freezes in place instead of jumping.
func ensureInfraServerColumns(db *sql.DB) error {
	existing, err := tableColumns(db, "infra_servers")
	if err != nil {
		return err
	}
	if existing["sort_order"] {
		return nil
	}
	if _, err := db.Exec(`ALTER TABLE infra_servers ADD COLUMN sort_order INTEGER NOT NULL DEFAULT 0`); err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT id FROM infra_servers ORDER BY (next_due_at IS NULL), next_due_at ASC, id ASC`)
	if err != nil {
		return err
	}
	ids, err := scanList(rows, func(r rowScanner) (int64, error) {
		var id int64
		return id, r.Scan(&id)
	})
	rows.Close()
	if err != nil {
		return err
	}
	for i, id := range ids {
		if _, err := tx.Exec(`UPDATE infra_servers SET sort_order = ? WHERE id = ?`, i+1, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
