package payments

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Nakedjustice/remnaWake/internal/i18n"
	"github.com/Nakedjustice/remnaWake/internal/textutil"
	tg "github.com/Nakedjustice/remnaWake/internal/telegram"
)

const (
	webAdminAuditLimit = 50
	botAdminAuditLimit = 20
)

// WebAdminAuditEntry is one row of the admin audit log returned to the Mini App.
type WebAdminAuditEntry struct {
	ID        int64  `json:"id"`
	ActorID   int64  `json:"actor_id"`
	Op        string `json:"op"`
	Summary   string `json:"summary,omitempty"`
	CreatedAt string `json:"created_at"`
}

var readOnlyAdminOps = map[string]bool{
	"panel.get":             true,
	"action_center.get":     true,
	"stats.get":             true,
	"analytics.get":         true,
	"proxy_health.get":      true,
	"payments.report":       true,
	"squads.list":           true,
	"users.list":            true,
	"user.find":             true,
	"servers.list":          true,
	"fx.list":               true,
	"updates.check":         true,
	"support.conversations": true,
	"support.thread":        true,
	"support.tickets":       true,
	"support.ticket.thread": true,
	"audit.list":            true,
	"broadcast.status":      true,
}

func isAuditedAdminOp(name string) bool {
	return !readOnlyAdminOps[name]
}

// auditSummary builds a concise, secret-free description of an admin op's input.
func auditSummary(in any) string {
	switch p := in.(type) {
	case nil:
		return ""
	case *AdminIDInput:
		return fmt.Sprintf("id=%d", p.ID)
	case *AdminReorderInput:
		return fmt.Sprintf("count=%d", len(p.IDs))
	case *AdminManualPaymentInput:
		return fmt.Sprintf("user=%s months=%d price=%d", p.Username, p.Months, p.Price)
	case *AdminTariffInput:
		plan := p.Plan
		if plan == "" {
			plan = "standard"
		}
		return fmt.Sprintf("plan=%s months=%d price=%d", plan, p.Months, p.Price)
	case *AdminTariffDeleteInput:
		plan := p.Plan
		if plan == "" {
			plan = "standard"
		}
		return fmt.Sprintf("plan=%s months=%d", plan, p.Months)
	case *AdminTrafficExtInput:
		return fmt.Sprintf("gb=%d price=%d", p.TrafficGB, p.Price)
	case *AdminTrafficExtDeleteInput:
		return fmt.Sprintf("gb=%d", p.TrafficGB)
	case *WebAdminPlan:
		return fmt.Sprintf("code=%s", p.Code)
	case *AdminPlanDeleteInput:
		return fmt.Sprintf("code=%s", p.Code)
	case *AdminTextInput:
		return fmt.Sprintf("len=%d", len([]rune(strings.TrimSpace(p.Text))))
	case *AdminToggleInput:
		return fmt.Sprintf("enabled=%t", p.Enabled)
	case *AdminProviderInput:
		return fmt.Sprintf("%s=%t", p.Provider, p.Enabled)
	case *AdminUUIDInput:
		return fmt.Sprintf("uuid=%s", p.UUID)
	case *AdminStrategyInput:
		return fmt.Sprintf("strategy=%s", p.Strategy)
	case *AdminTrialInput:
		return fmt.Sprintf("enabled=%t days=%d", p.Enabled, p.Days)
	case *AdminReferralInput:
		return fmt.Sprintf("enabled=%t inviter=%d invitee=%d", p.Enabled, p.InviterDays, p.InviteeDays)
	case *AdminBackupScheduleInput:
		return fmt.Sprintf("enabled=%t days=%d", p.Enabled, p.IntervalDays)
	case *AdminExpiryDaysInput:
		return fmt.Sprintf("days=%v", p.Days)
	case *AdminIntervalInput:
		return fmt.Sprintf("interval=%s", p.Interval)
	case *AdminPatternInput:
		return fmt.Sprintf("pattern=%s", textutil.Truncate(p.Pattern, 32))
	case *AdminUnblockInput:
		return fmt.Sprintf("tg=%d", p.TelegramID)
	case *AdminBroadcastInput:
		seg := p.Segment
		if seg == "" {
			seg = BroadcastSegmentAll
		}
		return fmt.Sprintf("seg=%s len=%d", seg, len([]rune(strings.TrimSpace(p.Message))))
	case *WebUserUpdate:
		return fmt.Sprintf("user=%s", p.Username)
	case *WebInfraServerInput:
		if p.ID > 0 {
			return fmt.Sprintf("id=%d name=%s", p.ID, textutil.Truncate(p.Name, 32))
		}
		return fmt.Sprintf("name=%s", textutil.Truncate(p.Name, 32))
	case *AdminFxRateInput:
		return fmt.Sprintf("%s=%.4f", p.Currency, p.Rate)
	case *AdminCurrencyInput:
		return fmt.Sprintf("base=%s", p.Currency)
	case *AdminProxyNotifInput:
		return fmt.Sprintf("%s muted=%t", textutil.Truncate(p.Name, 32), p.Muted)
	case *AdminSupportSendInput:
		return fmt.Sprintf("tg=%d", p.UserID)
	case *AdminTicketInput:
		return fmt.Sprintf("ticket=%d", p.TicketID)
	case *AdminTicketReplyInput:
		return fmt.Sprintf("ticket=%d", p.TicketID)
	default:
		return ""
	}
}

func (s *Service) adminAuditList(ctx context.Context, limit int) ([]WebAdminAuditEntry, error) {
	rows, err := s.store.ListAdminAudit(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("list admin audit: %w", err)
	}
	out := make([]WebAdminAuditEntry, 0, len(rows))
	for _, r := range rows {
		out = append(out, WebAdminAuditEntry{
			ID:        r.ID,
			ActorID:   r.ActorID,
			Op:        r.Op,
			Summary:   r.Summary,
			CreatedAt: r.CreatedAt.UTC().Format(time.RFC3339),
		})
	}
	return out, nil
}

func (s *Service) sendAdminAuditLog(ctx context.Context, chatID int64) {
	entries, err := s.store.ListAdminAudit(ctx, botAdminAuditLimit)
	if err != nil {
		s.logger.Error("audit: list failed", "err", err.Error())
		_ = s.bot.SendPlain(ctx, chatID, i18n.T("Не удалось загрузить журнал действий."))
		return
	}
	var b strings.Builder
	b.WriteString(i18n.T("📋 Журнал действий администраторов"))
	if len(entries) == 0 {
		b.WriteString("\n\n" + i18n.T("Записей пока нет."))
	} else {
		b.WriteString("\n")
		for _, e := range entries {
			line := fmt.Sprintf("\n• %s · %s", e.CreatedAt.Format("02.01 15:04"), e.Op)
			if e.Summary != "" {
				line += " (" + e.Summary + ")"
			}
			line += fmt.Sprintf(" · TG %d", e.ActorID)
			b.WriteString(line)
		}
	}
	kb := &tg.InlineKeyboardMarkup{
		InlineKeyboard: [][]tg.InlineKeyboardButton{
			{{Text: i18n.T("← Меню"), CallbackData: "adm:menu"}},
		},
	}
	_, _ = s.bot.SendPlainWithKeyboard(ctx, chatID, b.String(), kb)
}
