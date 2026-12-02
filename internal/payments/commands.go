package payments

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/Nakedjustice/remnaWake/internal/i18n"
	"github.com/Nakedjustice/remnaWake/internal/store"
	tg "github.com/Nakedjustice/remnaWake/internal/telegram"
)

func (s *Service) HandleAdminCommand(ctx context.Context, m *tg.Message) bool {
	if m == nil || !s.isEnabled() || !s.isAdmin(m.Chat.ID) {
		return false
	}
	chatID := m.Chat.ID
	if s.consumeAdminInput(ctx, m) {
		return true
	}
	fields := strings.Fields(m.Text)
	if len(fields) == 0 {
		return false
	}
	switch fields[0] {
	case "/admin":
		s.SendAdminMenu(ctx, chatID)
		return true
	case "/pending":
		s.sendPendingSummary(ctx, chatID)
		return true
	case "/tariffs":
		s.cmdListTariffs(ctx, chatID)
		return true
	case "/settariff":
		s.cmdSetTariff(ctx, chatID, fields)
		return true
	case "/deltariff":
		s.cmdDelTariff(ctx, chatID, fields)
		return true
	case "/traffic":
		s.cmdListTrafficExtensions(ctx, chatID)
		return true
	case "/settraffic":
		s.cmdSetTrafficExtension(ctx, chatID, fields)
		return true
	case "/deltraffic":
		s.cmdDelTrafficExtension(ctx, chatID, fields)
		return true
	case "/setrequisites":
		s.cmdSetRequisites(ctx, chatID)
		return true
	case "/requisites":
		s.cmdShowRequisites(ctx, chatID)
		return true
	case "/stats":
		s.sendAdminStats(ctx, chatID)
		return true
	case "/audit":
		s.sendAdminAuditLog(ctx, chatID)
		return true
	case "/backup":
		s.cmdBackup(ctx, chatID)
		return true
	case "/checkupdates":
		s.manualUpdateCheck(ctx, chatID)
		return true
	case "/setupdateinterval":
		if len(fields) == 2 {
			return s.consumeUpdateInterval(ctx, chatID, fields[1])
		}
		s.startUpdateIntervalInput(ctx, chatID)
		return true
	default:
		return false
	}
}

func (s *Service) cmdSetRequisites(ctx context.Context, chatID int64) {
	s.setAdminInputStep(chatID, adminInputRequisites)
	_ = s.bot.SendPlain(ctx, chatID, i18n.T("Отправьте текст реквизитов следующим сообщением."))
}

func (s *Service) cmdShowRequisites(ctx context.Context, chatID int64) {
	s.mu.Lock()
	req := s.requisites
	s.mu.Unlock()
	if req == "" {
		_ = s.bot.SendPlain(ctx, chatID, i18n.T("Реквизиты не заданы."))
		return
	}
	_ = s.bot.SendPlain(ctx, chatID, i18n.T("Реквизиты для оплаты:\n\n")+req)
}

func (s *Service) consumeAdminInput(ctx context.Context, m *tg.Message) bool {
	chatID := m.Chat.ID
	s.mu.Lock()
	state := s.adminInput[chatID]
	s.mu.Unlock()
	if state.step == adminInputNone {
		return false
	}
	text := strings.TrimSpace(m.Text)
	if text == "" || strings.HasPrefix(text, "/") {
		return false
	}
	switch state.step {
	case adminInputRequisites:
		return s.consumeRequisitesText(ctx, chatID, text)
	case adminInputTariffMonths:
		return s.consumeTariffMonths(ctx, chatID, text)
	case adminInputTariffPrice:
		return s.consumeTariffPrice(ctx, chatID, text)
	case adminInputBroadcast:
		return s.consumeBroadcastText(ctx, chatID, text)
	case adminInputUserLookup:
		return s.consumeUserLookup(ctx, chatID, text)
	case adminInputUserHwid:
		return s.consumeUserHwid(ctx, chatID, text)
	case adminInputUserTraffic:
		return s.consumeUserTraffic(ctx, chatID, text)
	case adminInputUserExpiry:
		return s.consumeUserExpiry(ctx, chatID, text)
	case adminInputTrialDays:
		return s.consumeTrialDays(ctx, chatID, text)
	case adminInputTrialTraffic:
		return s.consumeTrialLimit(ctx, chatID, text, true)
	case adminInputTrialHwid:
		return s.consumeTrialLimit(ctx, chatID, text, false)
	case adminInputReferralInviter:
		return s.consumeReferralBonus(ctx, chatID, text, true)
	case adminInputReferralInvitee:
		return s.consumeReferralBonus(ctx, chatID, text, false)
	case adminInputSupportReply:
		return s.consumeSupportReply(ctx, chatID, text)
	case adminInputSupportTicketReply:
		return s.consumeSupportTicketReply(ctx, chatID, text)
	case adminInputUpdateInterval:
		return s.consumeUpdateInterval(ctx, chatID, text)
	case adminInputRegistrationGuardPattern:
		return s.consumeRegistrationGuardPattern(ctx, chatID, text)
	case adminInputBackupInterval:
		return s.consumeBackupInterval(ctx, chatID, text)
	}
	return false
}

// consumeBroadcastText stores the broadcast draft and asks for confirmation.
// The step goes back to adminInputNone so further chat is not intercepted; the
// draft stays in pendingBroadcast until the admin presses a confirm button.
func (s *Service) consumeBroadcastText(ctx context.Context, chatID int64, text string) bool {
	seg := BroadcastSegmentAll
	s.mutateAdminInput(chatID, func(st *adminInputState) {
		st.step = adminInputNone
		st.pendingBroadcast = text
		if st.pendingBroadcastSegment != "" {
			seg = st.pendingBroadcastSegment
		} else {
			st.pendingBroadcastSegment = BroadcastSegmentAll
		}
	})
	s.sendBroadcastPreview(ctx, chatID, 0, text, seg)
	return true
}

func (s *Service) sendBroadcastPreview(ctx context.Context, chatID, editMsgID int64, text, segment string) {
	seg, ok := normalizeBroadcastSegment(segment)
	if !ok {
		seg = BroadcastSegmentAll
	}
	var counts *WebBroadcastCounts
	if s.finder != nil {
		if subs, err := s.finder.ListAll(ctx); err == nil {
			c := broadcastAudienceCounts(subs, s.now())
			counts = &c
		}
	}

	segmentBtnLabel := func(target string, n int, hasCounts bool) string {
		prefix := ""
		if target == seg {
			prefix = "• "
		}
		name := broadcastSegmentLabel(target)
		if hasCounts {
			return fmt.Sprintf("%s%s (%d)", prefix, name, n)
		}
		return prefix + name
	}
	hasCounts := counts != nil
	var c WebBroadcastCounts
	if counts != nil {
		c = *counts
	}

	audienceLine := broadcastSegmentLabel(seg)
	if counts != nil {
		var recipientCount int
		switch seg {
		case BroadcastSegmentActive:
			recipientCount = c.Active
		case BroadcastSegmentExpiring:
			recipientCount = c.Expiring
		case BroadcastSegmentExpired:
			recipientCount = c.Expired
		default:
			recipientCount = c.All
		}
		audienceLine = fmt.Sprintf(i18n.T("%s (%d чел.)"), broadcastSegmentLabel(seg), recipientCount)
	}

	kb := &tg.InlineKeyboardMarkup{
		InlineKeyboard: [][]tg.InlineKeyboardButton{
			{
				{Text: i18n.T("✅ Отправить"), CallbackData: "adm:bc_send"},
				{Text: i18n.T("❌ Отмена"), CallbackData: "adm:bc_cancel"},
			},
			{
				{Text: segmentBtnLabel(BroadcastSegmentAll, c.All, hasCounts), CallbackData: "adm:bc_seg:all"},
				{Text: segmentBtnLabel(BroadcastSegmentActive, c.Active, hasCounts), CallbackData: "adm:bc_seg:active"},
			},
			{
				{Text: segmentBtnLabel(BroadcastSegmentExpiring, c.Expiring, hasCounts), CallbackData: "adm:bc_seg:expiring"},
				{Text: segmentBtnLabel(BroadcastSegmentExpired, c.Expired, hasCounts), CallbackData: "adm:bc_seg:expired"},
			},
		},
	}
	msg := i18n.T("Текст рассылки:\n\n") + text + fmt.Sprintf(i18n.T("\n\nАудитория: %s\nЗапустить рассылку?"), audienceLine)
	if editMsgID > 0 {
		_ = s.bot.EditMessageText(ctx, chatID, editMsgID, msg, kb)
		return
	}
	_, _ = s.bot.SendPlainWithKeyboard(ctx, chatID, msg, kb)
}

func (s *Service) consumeRequisitesText(ctx context.Context, chatID int64, text string) bool {
	if err := s.store.UpsertSetting(ctx, requisitesKey, text); err != nil {
		s.logger.Error("save requisites failed", "err", err.Error())
		s.clearAdminInput(chatID)
		_ = s.bot.SendPlain(ctx, chatID, i18n.T("Ошибка сохранения реквизитов."))
		return true
	}
	s.mu.Lock()
	s.requisites = text
	delete(s.adminInput, chatID)
	s.mu.Unlock()
	_ = s.bot.SendPlain(ctx, chatID, i18n.T("Реквизиты сохранены."))
	return true
}

func (s *Service) consumeTariffMonths(ctx context.Context, chatID int64, text string) bool {
	months, err := strconv.Atoi(text)
	if err != nil || months < 1 {
		_ = s.bot.SendPlain(ctx, chatID, i18n.T("Введите целое число ≥ 1. Пример: 3"))
		return true
	}
	s.mutateAdminInput(chatID, func(st *adminInputState) {
		st.pendingMonths = months
		st.step = adminInputTariffPrice
	})
	_ = s.bot.SendPlain(ctx, chatID, i18n.T("Введите цену (целое ≥ 0):"))
	return true
}

func (s *Service) consumeTariffPrice(ctx context.Context, chatID int64, text string) bool {
	price, err := strconv.Atoi(text)
	if err != nil || price < 0 {
		_ = s.bot.SendPlain(ctx, chatID, i18n.T("Введите целое число ≥ 0. Пример: 500"))
		return true
	}
	months := s.popAdminInput(chatID).pendingMonths
	if err := s.store.UpsertTariff(ctx, store.PlanStandard, months, price); err != nil {
		s.logger.Error("upsert tariff failed", "err", err.Error())
		_ = s.bot.SendPlain(ctx, chatID, i18n.T("Ошибка сохранения тарифа."))
		return true
	}
	_ = s.bot.SendPlain(ctx, chatID, fmt.Sprintf(i18n.T("Тариф сохранён: %d мес. — %s"), months, s.priceLabel(price)))
	return true
}

func (s *Service) cmdListTariffs(ctx context.Context, chatID int64) {
	text, any, err := s.formatTariffListing(ctx)
	if err != nil {
		s.logger.Error("list tariffs failed", "err", err.Error())
		_ = s.bot.SendPlain(ctx, chatID, i18n.T("Ошибка чтения тарифов."))
		return
	}
	if !any {
		_ = s.bot.SendPlain(ctx, chatID, i18n.T("Тарифы не заданы. Добавьте: /settariff <месяцев> <цена>"))
		return
	}
	_ = s.bot.SendPlain(ctx, chatID, text)
}

func (s *Service) cmdSetTariff(ctx context.Context, chatID int64, fields []string) {
	if len(fields) != 3 {
		_ = s.bot.SendPlain(ctx, chatID, i18n.T("Использование: /settariff <месяцев> <цена>"))
		return
	}
	months, err1 := strconv.Atoi(fields[1])
	price, err2 := strconv.Atoi(fields[2])
	if err1 != nil || err2 != nil || months < 1 || price < 0 {
		_ = s.bot.SendPlain(ctx, chatID, i18n.T("Месяцев — целое ≥ 1, цена — целое ≥ 0. Пример: /settariff 3 450"))
		return
	}
	if err := s.store.UpsertTariff(ctx, store.PlanStandard, months, price); err != nil {
		s.logger.Error("upsert tariff failed", "err", err.Error())
		_ = s.bot.SendPlain(ctx, chatID, i18n.T("Ошибка сохранения тарифа."))
		return
	}
	_ = s.bot.SendPlain(ctx, chatID, fmt.Sprintf(i18n.T("Тариф сохранён: %d мес. — %s"), months, s.priceLabel(price)))
}

func (s *Service) SendAdminMenu(ctx context.Context, chatID int64) {
	shotLabel := i18n.T("📸 Чек об оплате: выкл")
	if s.getRequireScreenshot() {
		shotLabel = i18n.T("📸 Чек об оплате: вкл")
	}
	rows := [][]tg.InlineKeyboardButton{
		{{Text: i18n.T("🚨 Центр действий"), CallbackData: "adm:pending"}},
		{{Text: i18n.T("📊 Статистика"), CallbackData: "adm:stats"}},
		{{Text: i18n.T("📋 Журнал действий"), CallbackData: "adm:audit"}},
		{{Text: i18n.T("📦 Создать резервную копию"), CallbackData: "adm:backup"}},
		{{Text: i18n.T("📋 Посмотреть тарифы"), CallbackData: "adm:tariffs"}},
		{{Text: i18n.T("➕ Добавить тариф"), CallbackData: "adm:addtariff"}},
		{{Text: i18n.T("❌ Удалить тариф"), CallbackData: "adm:del_list"}},
		{{Text: i18n.T("📊 Докупка трафика"), CallbackData: "adm:traffic_ext"}},
		{{Text: i18n.T("💳 Посмотреть реквизиты"), CallbackData: "adm:req"}},
		{{Text: i18n.T("🎁 Подарочные коды"), CallbackData: "adm:gifts"}},
		{{Text: i18n.T("🛟 Обращения"), CallbackData: "adm:sup"}},
		{{Text: i18n.T("✏️ Изменить реквизиты"), CallbackData: "adm:setreq"}},
		{{Text: shotLabel, CallbackData: "adm:shot_toggle"}},
		{{Text: i18n.T("🛡 Антискам-паттерны"), CallbackData: "adm:guard"}},
		{{Text: i18n.T("🛡 Сквад по умолчанию"), CallbackData: "adm:squad"}},
		{{Text: i18n.T("👤 Управление пользователем"), CallbackData: "adm:user"}},
		{{Text: i18n.T("🔄 Сброс трафика (новые)"), CallbackData: "adm:treset"}},
		{{Text: i18n.T("🎁 Пробный период"), CallbackData: "adm:trial"}},
		{{Text: i18n.T("🎉 Реферальная программа"), CallbackData: "adm:referral"}},
		{{Text: i18n.T("🔄 Обновления бота"), CallbackData: "adm:upd"}},
		{{Text: i18n.T("💾 Резервные копии"), CallbackData: "adm:backup_settings"}},
		{{Text: i18n.T("📢 Рассылка всем"), CallbackData: "adm:bcast"}},
	}
	// The payment-provider picker is only meaningful when at least one automatic
	// provider (Platega or Telegram Stars) is configured beyond the default P2P.
	if s.plategaConfigured() || s.starsConfigured() {
		rows = append(rows, []tg.InlineKeyboardButton{
			{Text: i18n.T("💳 Способы оплаты"), CallbackData: "adm:providers"},
		})
	}
	// Proxy health is only shown when an xray-checker sidecar is wired in.
	if s.xrayCheckerConfigured() {
		rows = append(rows, []tg.InlineKeyboardButton{
			{Text: i18n.T("🩺 Состояние прокси"), CallbackData: "adm:checker"},
		})
	}
	// The full web dashboard link is independent of metrics polling.
	if url := s.getCheckerURL(); url != "" {
		rows = append(rows, []tg.InlineKeyboardButton{
			{Text: i18n.T("🌐 Веб-панель прокси"), URL: url},
		})
	}
	_, _ = s.bot.SendPlainWithKeyboard(ctx, chatID, i18n.T("Меню администратора"),
		&tg.InlineKeyboardMarkup{InlineKeyboard: rows})
}

func (s *Service) cmdDelTariff(ctx context.Context, chatID int64, fields []string) {
	if len(fields) != 2 {
		_ = s.bot.SendPlain(ctx, chatID, i18n.T("Использование: /deltariff <месяцев>"))
		return
	}
	months, err := strconv.Atoi(fields[1])
	if err != nil || months < 1 {
		_ = s.bot.SendPlain(ctx, chatID, i18n.T("Месяцев — целое ≥ 1. Пример: /deltariff 3"))
		return
	}
	deleted, err := s.store.DeleteTariff(ctx, store.PlanStandard, months)
	if err != nil {
		s.logger.Error("delete tariff failed", "err", err.Error())
		_ = s.bot.SendPlain(ctx, chatID, i18n.T("Ошибка удаления тарифа."))
		return
	}
	if !deleted {
		_ = s.bot.SendPlain(ctx, chatID, fmt.Sprintf(i18n.T("Тариф на %d мес. не найден."), months))
		return
	}
	_ = s.bot.SendPlain(ctx, chatID, fmt.Sprintf(i18n.T("Тариф на %d мес. удалён."), months))
}

func (s *Service) cmdListTrafficExtensions(ctx context.Context, chatID int64) {
	opts, err := s.store.ListTrafficExtensionOptions(ctx)
	if err != nil {
		s.logger.Error("list traffic extensions failed", "err", err.Error())
		_ = s.bot.SendPlain(ctx, chatID, i18n.T("Ошибка чтения опций трафика."))
		return
	}
	if len(opts) == 0 {
		_ = s.bot.SendPlain(ctx, chatID, i18n.T("Опции докупки трафика не заданы. Добавьте: /settraffic <GB> <цена>"))
		return
	}
	var b strings.Builder
	b.WriteString(i18n.T("Опции докупки трафика:\n"))
	for _, o := range opts {
		b.WriteString(fmt.Sprintf(i18n.T("+%d ГБ — %s\n"), o.TrafficGB, s.priceLabel(o.Price)))
	}
	_ = s.bot.SendPlain(ctx, chatID, strings.TrimRight(b.String(), "\n"))
}

func (s *Service) cmdSetTrafficExtension(ctx context.Context, chatID int64, fields []string) {
	if len(fields) != 3 {
		_ = s.bot.SendPlain(ctx, chatID, i18n.T("Использование: /settraffic <GB> <цена>"))
		return
	}
	gb, err1 := strconv.Atoi(fields[1])
	price, err2 := strconv.Atoi(fields[2])
	if err1 != nil || err2 != nil || gb < 1 || price < 1 {
		_ = s.bot.SendPlain(ctx, chatID, i18n.T("GB и цена — целые ≥ 1. Пример: /settraffic 50 300"))
		return
	}
	if err := s.store.UpsertTrafficExtensionOption(ctx, gb, price); err != nil {
		s.logger.Error("upsert traffic extension failed", "err", err.Error())
		_ = s.bot.SendPlain(ctx, chatID, i18n.T("Ошибка сохранения опции трафика."))
		return
	}
	_ = s.bot.SendPlain(ctx, chatID, fmt.Sprintf(i18n.T("Опция сохранена: +%d ГБ — %s"), gb, s.priceLabel(price)))
}

func (s *Service) cmdDelTrafficExtension(ctx context.Context, chatID int64, fields []string) {
	if len(fields) != 2 {
		_ = s.bot.SendPlain(ctx, chatID, i18n.T("Использование: /deltraffic <GB>"))
		return
	}
	gb, err := strconv.Atoi(fields[1])
	if err != nil || gb < 1 {
		_ = s.bot.SendPlain(ctx, chatID, i18n.T("GB — целое ≥ 1. Пример: /deltraffic 50"))
		return
	}
	deleted, err := s.store.DeleteTrafficExtensionOption(ctx, gb)
	if err != nil {
		s.logger.Error("delete traffic extension failed", "err", err.Error())
		_ = s.bot.SendPlain(ctx, chatID, i18n.T("Ошибка удаления опции трафика."))
		return
	}
	if !deleted {
		_ = s.bot.SendPlain(ctx, chatID, fmt.Sprintf(i18n.T("Опция +%d ГБ не найдена."), gb))
		return
	}
	_ = s.bot.SendPlain(ctx, chatID, fmt.Sprintf(i18n.T("Опция +%d ГБ удалена."), gb))
}
