package store

import (
	"context"
	"testing"
	"time"
)

func TestAdminAuditLogRecordListLimitAndRetention(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	base := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)

	if err := st.RecordAdminAudit(ctx, 1000, "tariff.set", "plan=standard 1m=150", base.AddDate(0, 0, -200)); err != nil {
		t.Fatalf("record old: %v", err)
	}
	if err := st.RecordAdminAudit(ctx, 1000, "request.confirm", "id=5", base); err != nil {
		t.Fatalf("record recent 1: %v", err)
	}
	if err := st.RecordAdminAudit(ctx, 2000, "user.update", "user=alice", base.Add(time.Minute)); err != nil {
		t.Fatalf("record recent 2: %v", err)
	}

	entries, err := st.ListAdminAudit(ctx, 2)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("len(entries) = %d, want 2", len(entries))
	}
	if entries[0].ActorID != 2000 || entries[0].Op != "user.update" || entries[0].Summary != "user=alice" {
		t.Fatalf("newest entry = %+v", entries[0])
	}
	if entries[1].ActorID != 1000 || entries[1].Op != "request.confirm" {
		t.Fatalf("second entry = %+v", entries[1])
	}

	deleted, err := st.DeleteOldAdminAudit(ctx, base.AddDate(0, 0, -180))
	if err != nil || deleted != 1 {
		t.Fatalf("DeleteOldAdminAudit = %d err=%v, want 1", deleted, err)
	}
	all, err := st.ListAdminAudit(ctx, 50)
	if err != nil || len(all) != 2 {
		t.Fatalf("remaining entries = %d err=%v, want 2", len(all), err)
	}
}
