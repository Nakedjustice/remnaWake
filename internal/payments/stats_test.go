package payments

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Nakedjustice/remnaWake/internal/store"
)

func TestAdminStatsDataCountsPanelUsers(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	now := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }
	svc.finder = &fakeFinder{all: []Subscriber{
		{Status: "ACTIVE", ExpireAt: now.Add(3 * 24 * time.Hour), TelegramID: 11},
		{Status: "ACTIVE", ExpireAt: now.Add(30 * 24 * time.Hour)},
		{Status: "EXPIRED", ExpireAt: now.Add(-24 * time.Hour), TelegramID: 12},
		{Status: "ACTIVE", ExpireAt: now.Add(-24 * time.Hour)},
	}}

	got, err := runOp[*WebAdminStats](t, context.Background(), svc, 1000, "stats.get", nil)
	if err != nil {
		t.Fatalf("AdminStatsData: %v", err)
	}
	if got.UsersTotal != 4 || got.UsersActive != 2 || got.UsersExpiringSoon != 1 || got.UsersExpired != 2 || got.UsersLinked != 2 {
		t.Fatalf("unexpected user counters: %+v", got)
	}
	if got.PaymentsConfirmed30d != 0 || got.PaymentsPending != 0 || got.Revenue != 0 || got.RevenueLabel != "0₽" {
		t.Fatalf("unexpected empty payment counters: %+v", got)
	}
	if got.GiftsRevenue != 0 || got.InvitesRevenue != 0 || got.TotalRevenue != 0 || got.TotalRevenueLabel != "0₽" {
		t.Fatalf("unexpected empty revenue breakdown: %+v", got)
	}
}

func TestAdminStatsDataRejectsNonAdmin(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	if _, err := runOp[*WebAdminStats](t, context.Background(), svc, 2222, "stats.get", nil); !errors.Is(err, ErrNotAdmin) {
		t.Fatalf("error = %v, want ErrNotAdmin", err)
	}
}

func TestAdminStatsDataAndCommandComputeNetProfit(t *testing.T) {
	svc, bot, _, st := newTestService(t)
	ctx := context.Background()
	now := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }
	svc.finder = &fakeFinder{}

	if _, err := st.CreateInfraServer(ctx, store.InfraServer{
		Name: "eu-1", Price: 300, Currency: "RUB", PeriodMonths: 1,
	}); err != nil {
		t.Fatalf("create server: %v", err)
	}

	// Case 1: expenses only -> negative net profit
	got, err := runOp[*WebAdminStats](t, ctx, svc, adminTG, "stats.get", nil)
	if err != nil {
		t.Fatalf("stats.get (loss): %v", err)
	}
	if got.NetProfit != -300 || got.NetProfitLabel != "-300₽" {
		t.Fatalf("loss profit = %d (%q), want -300 (-300₽)", got.NetProfit, got.NetProfitLabel)
	}

	// Case 2: revenue exceeds expenses -> positive net profit
	id, err := st.CreatePaymentRequest(ctx, store.PaymentRequest{
		RemnawaveID: 1, Username: "alice", TelegramID: userTG,
		Months: 1, Price: 750, ExpireAt: now.AddDate(0, 1, 0), Provider: ProviderP2P,
	})
	if err != nil {
		t.Fatalf("create payment: %v", err)
	}
	if _, err := st.ConfirmPaymentRequest(ctx, id, now); err != nil {
		t.Fatalf("confirm payment: %v", err)
	}
	got, err = runOp[*WebAdminStats](t, ctx, svc, adminTG, "stats.get", nil)
	if err != nil {
		t.Fatalf("stats.get (profit): %v", err)
	}
	if got.NetProfit != 450 || got.NetProfitLabel != "+450₽" {
		t.Fatalf("positive profit = %d (%q), want 450 (+450₽)", got.NetProfit, got.NetProfitLabel)
	}

	bot.sent = nil
	svc.sendAdminStats(ctx, adminTG)
	if len(bot.sent) != 1 || !strings.Contains(bot.sent[0].Text, "+450₽") {
		t.Fatalf("/stats message missing net profit: %+v", bot.sent)
	}
}
