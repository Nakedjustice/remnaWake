package payments

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/Nakedjustice/remnaWake/internal/i18n"
	tg "github.com/Nakedjustice/remnaWake/internal/telegram"
)

// statsRevenueWindow bounds the confirmed-payments counter in /stats.
const statsRevenueWindow = 30 * 24 * time.Hour

// WebAdminStats is the shared statistics snapshot used by the bot report and
// the Mini App admin panel.
type WebAdminStats struct {
	UsersTotal           int    `json:"users_total"`
	UsersActive          int    `json:"users_active"`
	UsersExpiringSoon    int    `json:"users_expiring_soon"`
	UsersExpired         int    `json:"users_expired"`
	UsersLinked          int    `json:"users_linked"`
	PaymentsConfirmed30d int    `json:"payments_confirmed_30d"`
	PaymentsPending      int    `json:"payments_pending"`
	Revenue              int    `json:"revenue"` // confirmed subscription payments only
	RevenueLabel         string `json:"revenue_label"`
	GiftsRevenue         int    `json:"gifts_revenue"` // paid gifts (issued/redeemed)
	GiftsRevenueLabel    string `json:"gifts_revenue_label"`
	InvitesRevenue       int    `json:"invites_revenue"` // approved invites
	InvitesRevenueLabel  string `json:"invites_revenue_label"`
	TotalRevenue         int    `json:"total_revenue"` // payments + gifts + invites
	TotalRevenueLabel    string `json:"total_revenue_label"`
	GiftsPending         int    `json:"gifts_pending"`
	GiftsIssued          int    `json:"gifts_issued"`
	GiftsActivated       int    `json:"gifts_activated"`
	InvitesPending       int    `json:"invites_pending"`
	// Infrastructure cost, converted into the service currency. InfraUnconverted
	// counts servers whose currency has no available FX rate.
	InfraServers          int     `json:"infra_servers"`
	InfraMonthlyCost      float64 `json:"infra_monthly_cost"`
	InfraMonthlyCostLabel string  `json:"infra_monthly_cost_label"`
	InfraUnconverted      int     `json:"infra_unconverted"`
	NetProfit             int     `json:"net_profit"`
	NetProfitLabel        string  `json:"net_profit_label"`
}

func (s *Service) infraMonthlySummary(ctx context.Context) (serverCount int, monthly float64, unconverted int, err error) {
	base := s.baseCurrencyISO(ctx)
	servers, err := s.store.ListInfraServers(ctx)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("list infra servers: %w", err)
	}
	for i := range servers {
		if m, ok := s.serverMonthlyBase(ctx, base, &servers[i]); ok {
			monthly += m
		} else {
			unconverted++
		}
	}
	return len(servers), monthly, unconverted, nil
}

func (s *Service) profitLabel(amount int) string {
	switch {
	case amount > 0:
		return "+" + s.priceLabel(amount)
	case amount < 0:
		return "-" + s.priceLabel(-amount)
	default:
		return s.priceLabel(0)
	}
}

// userClass labels a panel user for the admin dashboard tiles and their
// drill-down lists. A user can belong to several cohorts at once (e.g. active,
// expiring soon and linked). The counts in AdminStatsData and the filtered
// lists in AdminListUsersByCohort are derived from this single classifier so a
// tile's number always equals the length of its drill-down list.
type userClass struct {
	active       bool
	expiringSoon bool
	expired      bool
	linked       bool
}

// classifyUser applies the cohort rules for one panel user as of now.
func classifyUser(u *Subscriber, now time.Time) userClass {
	c := userClass{linked: u.TelegramID != 0}
	pastExpiry := !u.ExpireAt.IsZero() && !u.ExpireAt.After(now)
	switch {
	case u.Status == "ACTIVE" && !pastExpiry:
		c.active = true
		if !u.ExpireAt.IsZero() && u.ExpireAt.Sub(now) <= 7*24*time.Hour {
			c.expiringSoon = true
		}
	case u.Status == "EXPIRED" || pastExpiry:
		c.expired = true
	}
	return c
}

// AdminStatsData returns the admin statistics snapshot for the Mini App and
// bot. The caller identity is always checked because Web API requests reach
// this method directly.
func (s *Service) adminStatsData(ctx context.Context) (*WebAdminStats, error) {
	subs, err := s.finder.ListAll(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: list users: %v", ErrPanelUnavailable, err)
	}

	now := s.now()
	out := &WebAdminStats{UsersTotal: len(subs)}
	for i := range subs {
		c := classifyUser(&subs[i], now)
		if c.linked {
			out.UsersLinked++
		}
		switch {
		case c.active:
			out.UsersActive++
			if c.expiringSoon {
				out.UsersExpiringSoon++
			}
		case c.expired:
			out.UsersExpired++
		}
	}

	st, err := s.store.ReadAdminStats(ctx, now.Add(-statsRevenueWindow))
	if err != nil {
		return nil, fmt.Errorf("read store stats: %w", err)
	}
	out.PaymentsConfirmed30d = st.PaymentsConfirmed
	out.PaymentsPending = st.PaymentsPending
	out.Revenue = st.Revenue
	out.RevenueLabel = s.priceLabel(st.Revenue)
	out.GiftsRevenue = st.GiftsRevenue
	out.GiftsRevenueLabel = s.priceLabel(st.GiftsRevenue)
	out.InvitesRevenue = st.InvitesRevenue
	out.InvitesRevenueLabel = s.priceLabel(st.InvitesRevenue)
	out.TotalRevenue = st.Revenue + st.GiftsRevenue + st.InvitesRevenue
	out.TotalRevenueLabel = s.priceLabel(out.TotalRevenue)
	out.GiftsPending = st.GiftsByStatus["pending"]
	out.GiftsIssued = st.GiftsByStatus["issued"]
	out.GiftsActivated = st.GiftsByStatus["redeemed"]
	out.InvitesPending = st.InvitesPending

	serverCount, monthly, unconverted, err := s.infraMonthlySummary(ctx)
	if err != nil {
		return nil, err
	}
	out.InfraServers = serverCount
	out.InfraUnconverted = unconverted
	out.InfraMonthlyCost = monthly
	out.InfraMonthlyCostLabel = s.baseMonthlyLabel(monthly)
	out.NetProfit = out.TotalRevenue - int(math.Round(monthly))
	out.NetProfitLabel = s.profitLabel(out.NetProfit)
	return out, nil
}

// sendAdminStats builds and sends the 📊 /stats report: panel user counts from
// the Remnawave API plus payment/gift/invite counters from the local store.
func (s *Service) sendAdminStats(ctx context.Context, chatID int64) {
	st, err := s.adminStatsData(ctx)
	if errors.Is(err, ErrPanelUnavailable) {
		s.logger.Error("stats: list users failed", "err", err.Error())
		_ = s.bot.SendPlain(ctx, chatID, i18n.T("Ошибка получения пользователей из панели."))
		return
	}
	if err != nil {
		s.logger.Error("stats: read store stats failed", "err", err.Error())
		_ = s.bot.SendPlain(ctx, chatID, i18n.T("Ошибка чтения статистики из базы."))
		return
	}

	var b strings.Builder
	b.WriteString(i18n.T("📊 Статистика\n\n"))
	b.WriteString(i18n.T("Пользователи панели:\n"))
	b.WriteString(fmt.Sprintf(i18n.T("• всего: %d\n"), st.UsersTotal))
	b.WriteString(fmt.Sprintf(i18n.T("• активных: %d\n"), st.UsersActive))
	b.WriteString(fmt.Sprintf(i18n.T("• истекают в ближайшие 7 дней: %d\n"), st.UsersExpiringSoon))
	b.WriteString(fmt.Sprintf(i18n.T("• истекших: %d\n"), st.UsersExpired))
	b.WriteString(fmt.Sprintf(i18n.T("• с привязанным Telegram: %d\n"), st.UsersLinked))
	b.WriteString(i18n.T("\nОплаты:\n"))
	b.WriteString(fmt.Sprintf(i18n.T("• подтверждено за 30 дней: %d (на %s)\n"), st.PaymentsConfirmed30d, st.RevenueLabel))
	b.WriteString(fmt.Sprintf(i18n.T("• ожидают подтверждения: %d\n"), st.PaymentsPending))
	b.WriteString(i18n.T("\nПодарочные коды:\n"))
	b.WriteString(fmt.Sprintf(i18n.T("• ожидают оплаты: %d\n"), st.GiftsPending))
	b.WriteString(fmt.Sprintf(i18n.T("• выданы (не активированы): %d\n"), st.GiftsIssued))
	b.WriteString(fmt.Sprintf(i18n.T("• активированы: %d\n"), st.GiftsActivated))
	b.WriteString(fmt.Sprintf(i18n.T("• доход за 30 дней: %s\n"), st.GiftsRevenueLabel))
	b.WriteString(i18n.T("\nПриглашения:\n"))
	b.WriteString(fmt.Sprintf(i18n.T("• ожидают одобрения: %d\n"), st.InvitesPending))
	b.WriteString(fmt.Sprintf(i18n.T("• доход за 30 дней: %s\n"), st.InvitesRevenueLabel))
	b.WriteString(fmt.Sprintf(i18n.T("\nВыручка за 30 дней (всего): %s"), st.TotalRevenueLabel))
	b.WriteString(i18n.T("\n\nИнфраструктура:\n"))
	b.WriteString(fmt.Sprintf(i18n.T("• серверов: %d\n"), st.InfraServers))
	b.WriteString(fmt.Sprintf(i18n.T("• расходы в месяц: %s"), st.InfraMonthlyCostLabel))
	if st.InfraUnconverted > 0 {
		b.WriteString(fmt.Sprintf(i18n.T("\n• без курса: %d"), st.InfraUnconverted))
	}
	b.WriteString(fmt.Sprintf(i18n.T("\n\nПрибыль за 30 дней (доход − расход): %s"), st.NetProfitLabel))

	kb := &tg.InlineKeyboardMarkup{
		InlineKeyboard: [][]tg.InlineKeyboardButton{
			{{Text: i18n.T("← Меню"), CallbackData: "adm:menu"}},
		},
	}
	_, _ = s.bot.SendPlainWithKeyboard(ctx, chatID, b.String(), kb)
}
