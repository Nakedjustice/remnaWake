package payments

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tg "github.com/Nakedjustice/remnaWake/internal/telegram"
)

func TestRunAdminOpRecordsAuditForSuccessfulMutationsOnly(t *testing.T) {
	svc, _, _, st := newTestService(t)
	ctx := context.Background()
	now := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }
	svc.finder = &fakeFinder{}

	// Read-only ops must NOT create audit entries.
	if _, err := svc.RunAdminOp(ctx, adminTG, "stats.get", nil); err != nil {
		t.Fatalf("stats.get: %v", err)
	}
	if _, err := svc.RunAdminOp(ctx, adminTG, "audit.list", nil); err != nil {
		t.Fatalf("audit.list: %v", err)
	}

	// Failed ops (unauthorized or validation error) must NOT create audit entries.
	if _, err := svc.RunAdminOp(ctx, 9999, "tariff.set", &AdminTariffInput{Months: 1, Price: 150}); !errors.Is(err, ErrNotAdmin) {
		t.Fatalf("non-admin: %v", err)
	}
	if _, err := svc.RunAdminOp(ctx, adminTG, "tariff.set", &AdminTariffInput{Months: 0, Price: 150}); !errors.Is(err, ErrBadInput) {
		t.Fatalf("invalid tariff: %v", err)
	}

	// Successful mutating op creates an audit entry.
	if _, err := svc.RunAdminOp(ctx, adminTG, "tariff.set", &AdminTariffInput{Months: 3, Price: 450}); err != nil {
		t.Fatalf("tariff.set: %v", err)
	}
	if _, err := svc.RunAdminOp(ctx, adminTG, "screenshot.set", &AdminToggleInput{Enabled: true}); err != nil {
		t.Fatalf("screenshot.set: %v", err)
	}

	entries, err := st.ListAdminAudit(ctx, 50)
	if err != nil {
		t.Fatalf("ListAdminAudit: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("audit entries = %d (%+v), want 2", len(entries), entries)
	}
	if entries[0].Op != "screenshot.set" || !strings.Contains(entries[0].Summary, "enabled=true") {
		t.Fatalf("newest entry = %+v", entries[0])
	}
	if entries[1].Op != "tariff.set" || !strings.Contains(entries[1].Summary, "months=3") || !strings.Contains(entries[1].Summary, "price=450") {
		t.Fatalf("second entry = %+v", entries[1])
	}

	// audit.list DTO returns the same entries and does not append itself.
	listed, err := runOp[[]WebAdminAuditEntry](t, ctx, svc, adminTG, "audit.list", nil)
	if err != nil {
		t.Fatalf("audit.list DTO: %v", err)
	}
	if len(listed) != 2 || listed[0].ActorID != adminTG {
		t.Fatalf("listed = %+v", listed)
	}
}

func TestAdminAuditCommandAndMenuCallback(t *testing.T) {
	svc, bot, _, st := newTestService(t)
	ctx := context.Background()
	if err := st.RecordAdminAudit(ctx, adminTG, "provider.set", "platega=true", time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}

	if !svc.HandleAdminCommand(ctx, msg(adminTG, "/audit")) {
		t.Fatal("/audit should be handled for admin")
	}
	if len(bot.sent) != 1 || !strings.Contains(bot.sent[0].Text, "provider.set") || !strings.Contains(bot.sent[0].Text, "platega=true") {
		t.Fatalf("unexpected /audit output: %+v", bot.sent)
	}

	bot.sent = nil
	if !svc.HandleCallback(ctx, &tg.CallbackQuery{ID: "cb", From: tg.User{ID: adminTG}, Data: "adm:audit"}) {
		t.Fatal("adm:audit should be handled")
	}
	if len(bot.sent) != 1 || !strings.Contains(bot.sent[0].Text, "provider.set") {
		t.Fatalf("unexpected adm:audit output: %+v", bot.sent)
	}
}
