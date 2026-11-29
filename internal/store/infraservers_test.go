package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func TestInfraServersCRUD(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	if got, err := st.ListInfraServers(ctx); err != nil || len(got) != 0 {
		t.Fatalf("empty list: got %v err %v", got, err)
	}

	due := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	id, err := st.CreateInfraServer(ctx, InfraServer{
		Name: "edge-1", Hoster: "Hetzner", Country: "DE", CPUCores: 4, RAMMB: 8192,
		Price: 30, Currency: "EUR", PeriodMonths: 3, NextDueAt: due, Notes: "primary",
	})
	if err != nil || id == 0 {
		t.Fatalf("create: id=%d err=%v", id, err)
	}
	// Additional servers append after existing ones in display order.
	if _, err := st.CreateInfraServer(ctx, InfraServer{Name: "spare", Currency: "USD", PeriodMonths: 1, Price: 5}); err != nil {
		t.Fatalf("create spare: %v", err)
	}

	list, err := st.ListInfraServers(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("list: %d err %v", len(list), err)
	}
	if list[0].Name != "edge-1" || list[1].Name != "spare" {
		t.Fatalf("order: %+v", list)
	}

	got, err := st.GetInfraServer(ctx, id)
	if err != nil || got == nil {
		t.Fatalf("get: %+v err %v", got, err)
	}
	if got.Hoster != "Hetzner" || got.RAMMB != 8192 || got.Currency != "EUR" ||
		got.PeriodMonths != 3 || !got.NextDueAt.Equal(due) || got.Notes != "primary" {
		t.Fatalf("got: %+v", got)
	}
	if missing, err := st.GetInfraServer(ctx, 9999); err != nil || missing != nil {
		t.Fatalf("missing: %+v err %v", missing, err)
	}

	// Reminder stage round-trips and an update resets it.
	if ok, err := st.SetInfraServerRemindedStage(ctx, id, 2); err != nil || !ok {
		t.Fatalf("set stage: %v %v", ok, err)
	}
	got, _ = st.GetInfraServer(ctx, id)
	if got.RemindedStage != 2 {
		t.Fatalf("stage = %d, want 2", got.RemindedStage)
	}
	got.Price = 33
	next := due.AddDate(0, 3, 0)
	got.NextDueAt = next
	if ok, err := st.UpdateInfraServer(ctx, *got); err != nil || !ok {
		t.Fatalf("update: %v %v", ok, err)
	}
	got, _ = st.GetInfraServer(ctx, id)
	if got.Price != 33 || got.RemindedStage != 0 || !got.NextDueAt.Equal(next) {
		t.Fatalf("after update: %+v", got)
	}

	if ok, err := st.DeleteInfraServer(ctx, id); err != nil || !ok {
		t.Fatalf("delete: %v %v", ok, err)
	}
	if ok, err := st.DeleteInfraServer(ctx, id); err != nil || ok {
		t.Fatalf("delete missing: %v %v", ok, err)
	}
}

func TestInfraServersReorderAndStableOrder(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	a, _ := st.CreateInfraServer(ctx, InfraServer{Name: "alpha", Currency: "USD", PeriodMonths: 1, NextDueAt: time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)})
	b, _ := st.CreateInfraServer(ctx, InfraServer{Name: "beta", Currency: "USD", PeriodMonths: 1, NextDueAt: time.Date(2026, 7, 5, 0, 0, 0, 0, time.UTC)})
	c, _ := st.CreateInfraServer(ctx, InfraServer{Name: "gamma", Currency: "USD", PeriodMonths: 1, NextDueAt: time.Date(2026, 7, 10, 0, 0, 0, 0, time.UTC)})

	if err := st.ReorderInfraServers(ctx, []int64{c, a, b}); err != nil {
		t.Fatalf("reorder: %v", err)
	}
	list, err := st.ListInfraServers(ctx)
	if err != nil || len(list) != 3 {
		t.Fatalf("list: %d err %v", len(list), err)
	}
	if list[0].ID != c || list[1].ID != a || list[2].ID != b {
		t.Fatalf("order after reorder = [%d %d %d], want [%d %d %d]", list[0].ID, list[1].ID, list[2].ID, c, a, b)
	}

	// Updating due date (e.g. marking paid) must not move the server in the list.
	first := list[0]
	first.NextDueAt = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	if ok, err := st.UpdateInfraServer(ctx, first); err != nil || !ok {
		t.Fatalf("update due: %v %v", ok, err)
	}
	list, _ = st.ListInfraServers(ctx)
	if list[0].ID != c || list[1].ID != a || list[2].ID != b {
		t.Fatalf("order changed after due update: [%d %d %d]", list[0].ID, list[1].ID, list[2].ID)
	}

	// Newly created servers append at the end, and partial reorders keep unlisted
	// servers after the explicitly ordered ones.
	d, _ := st.CreateInfraServer(ctx, InfraServer{Name: "delta", Currency: "USD", PeriodMonths: 1})
	list, _ = st.ListInfraServers(ctx)
	if list[3].ID != d {
		t.Fatalf("new server order = %d, want %d at index 3", list[3].ID, d)
	}
	if err := st.ReorderInfraServers(ctx, []int64{b, 999999, b}); err != nil {
		t.Fatalf("partial reorder: %v", err)
	}
	list, _ = st.ListInfraServers(ctx)
	if list[0].ID != b || list[1].ID != c || list[2].ID != a || list[3].ID != d {
		t.Fatalf("after partial reorder = [%d %d %d %d], want [%d %d %d %d]",
			list[0].ID, list[1].ID, list[2].ID, list[3].ID, b, c, a, d)
	}
}

func TestInfraServersSortOrderMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatalf("open legacy db: %v", err)
	}
	_, err = db.Exec(`
		CREATE TABLE infra_servers (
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
		  notes          TEXT NOT NULL DEFAULT '',
		  created_at     TEXT NOT NULL,
		  updated_at     TEXT NOT NULL
		);
		INSERT INTO infra_servers (name, next_due_at, created_at, updated_at) VALUES
		  ('no-due', NULL, '2026-06-01T00:00:00Z', '2026-06-01T00:00:00Z'),
		  ('later',  '2026-08-01T00:00:00Z', '2026-06-01T00:00:00Z', '2026-06-01T00:00:00Z'),
		  ('soon',   '2026-07-01T00:00:00Z', '2026-06-01T00:00:00Z', '2026-06-01T00:00:00Z');
	`)
	_ = db.Close()
	if err != nil {
		t.Fatalf("seed legacy db: %v", err)
	}

	st, err := New(path)
	if err != nil {
		t.Fatalf("migrate legacy db: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	list, err := st.ListInfraServers(context.Background())
	if err != nil || len(list) != 3 {
		t.Fatalf("list: %d err %v", len(list), err)
	}
	if list[0].Name != "soon" || list[1].Name != "later" || list[2].Name != "no-due" {
		t.Fatalf("migrated order = [%s %s %s], want [soon later no-due]", list[0].Name, list[1].Name, list[2].Name)
	}
	if list[0].SortOrder != 1 || list[1].SortOrder != 2 || list[2].SortOrder != 3 {
		t.Fatalf("migrated sort_orders = [%d %d %d], want [1 2 3]", list[0].SortOrder, list[1].SortOrder, list[2].SortOrder)
	}
}
