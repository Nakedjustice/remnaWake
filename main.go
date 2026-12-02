package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Nakedjustice/remnaWake/internal/autoupdate"
	"github.com/Nakedjustice/remnaWake/internal/config"
	"github.com/Nakedjustice/remnaWake/internal/forex"
	"github.com/Nakedjustice/remnaWake/internal/i18n"
	"github.com/Nakedjustice/remnaWake/internal/notify"
	"github.com/Nakedjustice/remnaWake/internal/payments"
	"github.com/Nakedjustice/remnaWake/internal/platega"
	"github.com/Nakedjustice/remnaWake/internal/remnawave"
	"github.com/Nakedjustice/remnaWake/internal/scheduler"
	"github.com/Nakedjustice/remnaWake/internal/store"
	tgbot "github.com/Nakedjustice/remnaWake/internal/telegram"
	"github.com/Nakedjustice/remnaWake/internal/webapp"
	"github.com/Nakedjustice/remnaWake/internal/xraychecker"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--healthcheck" {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := runHealthcheck(ctx, os.Getenv, &http.Client{Timeout: 3 * time.Second})
		cancel()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	bootLogger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.Load()
	if err != nil {
		bootLogger.Error("config load failed", "err", err.Error())
		os.Exit(1)
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(logger)
	i18n.SetLang(cfg.Lang)

	logger.Info("config loaded",
		"remnawave_host", redactURL(cfg.Remnawave.BaseURL),
		"telegram_endpoint", "api.telegram.org",
		"timezone", cfg.Scheduler.Timezone,
		"run_at", cfg.Scheduler.RunAt,
		"dry_run", cfg.DryRun,
		"run_on_start", cfg.RunOnStart,
		"payment_notifications_enabled", len(cfg.Telegram.AdminIDs) > 0,
		"webapp_enabled", cfg.WebApp.Enabled(),
		"expiry_days", cfg.ExpiryDays,
		"winback_enabled", cfg.Winback.Enabled,
		"winback_days", cfg.Winback.Days,
		"lang", string(cfg.Lang),
	)

	rwClient, err := remnawave.NewClient(cfg.Remnawave.BaseURL, cfg.Remnawave.APIToken, cfg.HTTP.Timeout)
	if err != nil {
		logger.Error("remnawave client init failed", "err", err.Error())
		os.Exit(1)
	}

	bot := tgbot.NewBot(cfg.Telegram.BotToken, cfg.Telegram.ParseMode, cfg.HTTP.Timeout)

	db, err := store.New(cfg.DBPath)
	if err != nil {
		logger.Error("store init failed", "err", err.Error(), "db_path", cfg.DBPath)
		os.Exit(1)
	}
	defer db.Close()

	finder := newRWFinder(rwClient)
	creator := rwCreator{c: rwClient, cache: finder.users}
	pay := payments.New(db, bot, rwExtender{c: rwClient, cache: finder.users}, creator, rwUpdater{c: rwClient, cache: finder.users}, finder, rwRegistrar{c: rwClient, cache: finder.users}, creator, cfg.Telegram.AdminIDs, cfg.Currency, cfg.DryRun, logger)
	// Live FX rates power infrastructure-cost conversion; best-effort, with
	// admin-entered manual rates as the fallback when the source is unreachable.
	pay.SetForex(forex.NewClient())
	// Self-service device slots: the panel's HWID endpoints are always there, so
	// this is wired unconditionally; a nil manager would simply hide the screen.
	pay.SetDeviceManager(rwDeviceManager{rwClient})
	if cfg.Platega.Enabled() {
		method, _ := cfg.Platega.MethodCode() // already validated in config.Load
		plClient := platega.New(cfg.Platega.MerchantID, cfg.Platega.Secret, cfg.HTTP.Timeout)
		pay.SetPlatega(plategaGateway{plClient}, method, cfg.Platega.Currency, cfg.Platega.ReturnURL)
		logger.Info("platega gateway configured", "method", cfg.Platega.Method, "currency", cfg.Platega.Currency)
	}
	if cfg.Stars.Available() {
		pay.SetTelegramStars(cfg.Stars.Rate)
		logger.Info("telegram stars provider configured", "rate", cfg.Stars.Rate)
	}
	// Trial and referral are runtime-toggleable: the env values seed the initial
	// defaults, but a persisted admin override (bot or mini app) wins thereafter.
	pay.InitTrialConfig(payments.TrialConfig{
		Enabled: cfg.Trial.Enabled, Days: cfg.Trial.Days, TrafficLimitGB: cfg.Trial.TrafficLimitGB,
		HwidDeviceLimit: cfg.Trial.HwidDeviceLimit, SquadUUID: cfg.Trial.SquadUUID,
		RequireApproval: cfg.Trial.RequireApproval,
	})
	pay.InitReferral(cfg.Referral.Enabled, cfg.Referral.InviterDays, cfg.Referral.InviteeDays)
	pay.InitBackupConfig(cfg.Backup.Enabled, cfg.Backup.IntervalDays)
	pay.InitExpiryDays(cfg.ExpiryDays)
	var winbackDays []int
	if cfg.Winback.Enabled {
		winbackDays = cfg.Winback.Days
	}
	svc := notify.NewService(rwClient, bot, pay, db, db, logger, cfg.DryRun, winbackDays)
	svc.SetExpiryDaysFunc(pay.ExpiryDays)
	// Reminders may only go out around RUN_AT. Otherwise a RUN_ON_START sweep
	// after an off-hour restart pages everyone at the restart time (e.g. 00:09)
	// instead of the configured hour. TZ and RUN_AT are already validated in
	// config.Load, so these parses succeed; on the off chance they don't, the
	// window stays unset (always-send) rather than blocking reminders entirely.
	if loc, err := time.LoadLocation(cfg.Scheduler.Timezone); err != nil {
		logger.Warn("send window not set: bad timezone", "err", err.Error())
	} else if runAt, err := time.Parse("15:04", cfg.Scheduler.RunAt); err != nil {
		logger.Warn("send window not set: bad run_at", "err", err.Error())
	} else {
		svc.SetSendWindow(loc, runAt.Hour(), runAt.Minute(), time.Hour)
	}

	rootCtx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	pay.SetShutdownContext(rootCtx)
	var bgWG sync.WaitGroup
	goTracked := func(fn func()) {
		bgWG.Add(1)
		go func() {
			defer bgWG.Done()
			fn()
		}()
	}

	if me, err := bot.GetMe(rootCtx); err != nil {
		logger.Warn("getMe failed, gift deep links will fall back to raw codes", "err", err.Error())
	} else {
		pay.SetBotUsername(me.Username)
	}

	if len(cfg.Telegram.AdminIDs) > 0 {
		if err := bot.SetMyCommands(rootCtx, userBotCommands()); err != nil {
			logger.Warn("set bot commands failed", "err", err.Error())
		}
		for _, adminID := range cfg.Telegram.AdminIDs {
			if err := bot.SetMyCommandsForChat(rootCtx, adminID, adminBotCommands()); err != nil {
				logger.Warn("set admin bot commands failed", "err", err.Error(), "admin_id", adminID)
			}
		}
		goTracked(func() { pollTelegramCallbacks(rootCtx, bot, pay, logger) })

		if cfg.AutoUpdate.Enabled {
			if cfg.AutoUpdate.WatchtowerConfigured() {
				wt := autoupdate.NewWatchtower(cfg.AutoUpdate.WatchtowerURL, cfg.AutoUpdate.WatchtowerToken)
				pay.SetUpdateTrigger(wt.Trigger)
			}
			checker := autoupdate.NewChecker(
				autoupdate.NewDigestFetcher(), db, pay,
				cfg.AutoUpdate.Image, cfg.AutoUpdate.CheckInterval, logger)
			checker.LoadPersistedInterval(rootCtx)
			pay.SetUpdateChecker(checker)
			logger.Info("autoupdate enabled", "image", cfg.AutoUpdate.Image,
				"interval", checker.Interval().String(),
				"watchtower", cfg.AutoUpdate.WatchtowerConfigured())
			goTracked(func() { checker.Run(rootCtx) })
		}

		if cfg.XrayChecker.Enabled() {
			xc := xraychecker.NewClient(cfg.XrayChecker.URL, cfg.XrayChecker.Username, cfg.XrayChecker.Password, cfg.HTTP.Timeout)
			pay.SetXrayChecker(xrayCheckerAdapter{xc})
			mon := xraychecker.NewMonitor(xc, db, pay, cfg.XrayChecker.PollInterval, logger)
			logger.Info("xray checker enabled", "url", cfg.XrayChecker.URL,
				"interval", cfg.XrayChecker.PollInterval.String())
			goTracked(func() { mon.Run(rootCtx) })
		}
		// The dashboard link is independent of metrics polling: admins can open the
		// checker's own web UI even when the bot does not poll its /metrics.
		if cfg.XrayChecker.PublicURL != "" {
			pay.SetCheckerURL(cfg.XrayChecker.PublicURL)
			logger.Info("xray checker dashboard link enabled", "url", cfg.XrayChecker.PublicURL)
		}
	}

	if cfg.WebApp.Enabled() {
		pay.SetWebAppURL(cfg.WebApp.PublicURL)
		if err := bot.SetChatMenuButton(rootCtx, i18n.T("Кабинет"), cfg.WebApp.PublicURL); err != nil {
			logger.Warn("set chat menu button failed", "err", err.Error())
		}
	} else {
		// The menu button persists on Telegram's side; drop a stale Mini App
		// button left over from a run with WEBAPP_URL set.
		if err := bot.ResetChatMenuButton(rootCtx); err != nil {
			logger.Warn("reset chat menu button failed", "err", err.Error())
		}
	}

	// The HTTP server hosts the Mini App and the Platega webhook. Start it when
	// either is enabled; the /platega/callback route is always registered but
	// only acts when Platega is configured.
	if cfg.WebApp.Enabled() || cfg.Platega.Enabled() {
		srv := webapp.NewServer(pay, pay, pay, cfg.Telegram.BotToken, logger)
		srv.SetHealthCheck(db.Ping)
		goTracked(func() {
			if err := srv.Run(rootCtx, cfg.WebApp.Listen); err != nil {
				logger.Error("http server failed", "err", err.Error())
			}
		})
	}

	if cfg.Platega.Enabled() || cfg.Stars.Available() {
		goTracked(func() { runPaymentReconciler(rootCtx, pay) })
	}

	if cfg.RunOnStart {
		goTracked(func() {
			runCtx, runCancel := context.WithTimeout(rootCtx, 5*time.Minute)
			defer runCancel()
			svc.Run(runCtx)
		})
	}

	job := scheduler.New(func(ctx context.Context) {
		_ = svc.Run(ctx)
		// Refresh FX rates regardless of dry-run (read-only, best-effort).
		if err := pay.RefreshInfraFxRates(ctx); err != nil {
			logger.Warn("infra fx refresh failed", "err", err.Error())
		}
		if cfg.DryRun {
			logger.Info("infra reminders and gift cleanup skipped (dry run)")
			return
		}
		pay.RunInfraPaymentReminders(ctx)
		pay.RunTrafficExtensionResets(ctx)
		pay.RunPendingCleanup(ctx)
		pay.RunScheduledBackup(ctx)
		if n, err := db.DeleteResolvedGiftCodes(ctx); err != nil {
			logger.Error("gift cleanup failed", "err", err.Error())
		} else if n > 0 {
			logger.Info("gift cleanup done", "deleted", n)
		}
		if n, err := db.DeleteOldNotifications(ctx, time.Now().AddDate(0, 0, -90)); err != nil {
			logger.Error("notification cleanup failed", "err", err.Error())
		} else if n > 0 {
			logger.Info("notification cleanup done", "deleted", n)
		}
		if n, err := db.DeleteOldAdminAudit(ctx, time.Now().AddDate(0, 0, -180)); err != nil {
			logger.Error("audit cleanup failed", "err", err.Error())
		} else if n > 0 {
			logger.Info("audit cleanup done", "deleted", n)
		}
	}, logger, cfg.Scheduler.Timezone, cfg.Scheduler.RunAt)
	sched, err := job.Start(rootCtx)
	if err != nil {
		logger.Error("scheduler start failed", "err", err.Error())
		os.Exit(1)
	}

	<-rootCtx.Done()
	logger.Info("shutdown signal received, draining background tasks")
	_ = sched.Shutdown()
	done := make(chan struct{})
	go func() {
		bgWG.Wait()
		pay.Wait()
		close(done)
	}()
	select {
	case <-done:
		logger.Info("shutdown complete")
	case <-time.After(10 * time.Second):
		logger.Warn("shutdown drain timed out, exiting")
	}
}

func runPaymentReconciler(ctx context.Context, pay *payments.Service) {
	ticker := time.NewTicker(3 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runCtx, cancel := context.WithTimeout(ctx, time.Minute)
			pay.RunPendingPaymentReconcile(runCtx)
			cancel()
		}
	}
}

func redactURL(raw string) string {
	if len(raw) == 0 {
		return ""
	}
	if len(raw) > 40 {
		return raw[:37] + "..."
	}
	return raw
}

func pollTelegramCallbacks(ctx context.Context, bot *tgbot.Bot, pay *payments.Service, logger *slog.Logger) {
	logger.Info("telegram callback polling started")
	defer logger.Info("telegram callback polling stopped")

	var offset int64
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		updates, err := bot.GetUpdates(ctx, offset, tgbot.LongPollSeconds)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			logger.Error("telegram get updates failed", "err", err.Error())
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
			continue
		}

		// Advance the offset for the whole batch first: the next getUpdates is what
		// confirms these updates to Telegram, and dispatchUpdates below does not
		// return until every one of them has been handled.
		for i := range updates {
			if updates[i].UpdateID >= offset {
				offset = updates[i].UpdateID + 1
			}
		}
		dispatchUpdates(ctx, updates, func(ctx context.Context, u tgbot.Update) {
			handleUpdate(ctx, bot, pay, logger, u)
		})
	}
}

// handleUpdate routes one Telegram update. It is called from dispatchUpdates,
// so several may run at once — but never two for the same chat, which is what
// the per-chat conversation state on payments.Service relies on.
func handleUpdate(ctx context.Context, bot *tgbot.Bot, pay *payments.Service, logger *slog.Logger, u tgbot.Update) {
	if u.PreCheckoutQuery != nil {
		if pay.HandlePreCheckout(ctx, u.PreCheckoutQuery) {
			return
		}
		logger.Debug("ignored pre-checkout query", "payload", u.PreCheckoutQuery.InvoicePayload)
		return
	}
	if u.CallbackQuery != nil {
		if pay.HandleCallback(ctx, u.CallbackQuery) {
			return
		}
		logger.Debug("ignored telegram callback", "data", u.CallbackQuery.Data)
		return
	}
	m := u.Message
	if m == nil {
		return
	}
	if m.SuccessfulPayment != nil && pay.HandleSuccessfulPayment(ctx, m) {
		return
	}
	if len(m.Photo) > 0 && pay.HandlePhoto(ctx, m) {
		return
	}
	if m.Document != nil && pay.HandleDocument(ctx, m) {
		return
	}
	if m.Text == "" {
		return
	}
	text := strings.TrimSpace(m.Text)
	if text == "/start" || strings.HasPrefix(text, "/start ") {
		handleStart(ctx, bot, pay, logger, m, text)
		return
	}
	if pay.HandleBlockedRegistrationMessage(ctx, m) {
		return
	}
	if text == "/me" || text == "/cabinet" || tgbot.IsCabinetButton(text) {
		if pay.SendCabinet(ctx, m.Chat.ID) {
			return
		}
	}
	if handleCommand(ctx, pay, m, text) {
		return
	}
	if pay.HandleText(ctx, m) {
		return
	}
	pay.HandleAdminCommand(ctx, m)
}

// handleStart serves /start: gift and referral deep links first, then the
// welcome message and the main reply keyboard.
func handleStart(ctx context.Context, bot *tgbot.Bot, pay *payments.Service, logger *slog.Logger, m *tgbot.Message, text string) {
	if pay.GuardNewTelegramUser(ctx, m.From) {
		return
	}
	payload := strings.TrimSpace(strings.TrimPrefix(text, "/start"))
	if code, ok := strings.CutPrefix(payload, "gift_"); ok && code != "" {
		logger.Info("received gift deep link", "chat_id", m.Chat.ID)
		pay.StartGiftRedemption(ctx, m.Chat.ID, code)
		return
	}
	if id, ok := strings.CutPrefix(payload, "ref_"); ok && id != "" {
		logger.Info("received referral deep link", "chat_id", m.Chat.ID)
		pay.StartReferral(ctx, m.Chat.ID, id)
		// Fall through to the normal welcome + reply keyboard so the
		// referred user still sees the start screen and trial offer.
	}
	logger.Info("received /start command", "chat_id", m.Chat.ID)
	if err := bot.SendWelcome(ctx, m.Chat.ID, pay.TrialOffered()); err != nil {
		logger.Error("send welcome message failed", "err", err.Error(), "chat_id", m.Chat.ID)
	}
	if err := bot.SendPlainWithReplyKeyboard(ctx, m.Chat.ID,
		fmt.Sprintf(i18n.T("Кнопка «%s» теперь всегда под полем ввода 👇"), tgbot.CabinetButtonLabel()), tgbot.MainReplyKeyboard()); err != nil {
		logger.Error("send reply keyboard failed", "err", err.Error(), "chat_id", m.Chat.ID)
	}
}

// handleCommand routes the bot's slash commands. Returning true means the
// message was fully handled; false lets the text fall through to the
// conversational handlers.
func handleCommand(ctx context.Context, pay *payments.Service, m *tgbot.Message, text string) bool {
	switch text {
	case "/menu", "/help":
		pay.SendMenu(ctx, m.Chat.ID)
		return true
	case "/devices":
		return pay.SendDevices(ctx, m.Chat.ID)
	case "/tariff":
		pay.SendTariffs(ctx, m.Chat.ID)
		return true
	case "/gift":
		return pay.StartGiftCodeFlow(ctx, m)
	case "/mygifts":
		pay.SendMyGifts(ctx, m.Chat.ID)
		return true
	case "/invite":
		return pay.StartInviteFlow(ctx, m)
	case "/register":
		return pay.StartRegisterFlow(ctx, m)
	case "/trial":
		return pay.StartTrialFlow(ctx, m)
	case "/support":
		return pay.StartSupport(ctx, m.Chat.ID)
	}
	return false
}

// adminBotCommands returns the command menu for the admin chat (user commands + /admin).
func adminBotCommands() []tgbot.BotCommand {
	return append(userBotCommands(),
		tgbot.BotCommand{Command: "admin", Description: i18n.T("Панель администратора")},
		tgbot.BotCommand{Command: "stats", Description: i18n.T("Статистика")},
		tgbot.BotCommand{Command: "audit", Description: i18n.T("Журнал действий")},
		tgbot.BotCommand{Command: "backup", Description: i18n.T("Резервная копия базы данных")},
		tgbot.BotCommand{Command: "checkupdates", Description: i18n.T("Проверить обновления")},
		tgbot.BotCommand{Command: "setupdateinterval", Description: i18n.T("Интервал проверки обновлений")},
	)
}

// userBotCommands is the command menu shown to users (the "Menu" button and the
// "/" autocomplete list).
func userBotCommands() []tgbot.BotCommand {
	return []tgbot.BotCommand{
		{Command: "me", Description: i18n.T("Личный кабинет")},
		{Command: "menu", Description: i18n.T("Открыть меню")},
		{Command: "devices", Description: i18n.T("Мои устройства")},
		{Command: "trial", Description: i18n.T("Активировать пробный период")},
		{Command: "tariff", Description: i18n.T("Посмотреть тарифы")},
		{Command: "gift", Description: i18n.T("Подарить подписку")},
		{Command: "mygifts", Description: i18n.T("Мои подарочные подписки")},
		{Command: "invite", Description: i18n.T("Пригласить нового пользователя")},
		{Command: "register", Description: i18n.T("Привязать свой Telegram к профилю")},
		{Command: "support", Description: i18n.T("Связаться с поддержкой")},
		{Command: "cancel", Description: i18n.T("Отменить текущее действие")},
		{Command: "help", Description: i18n.T("Помощь")},
		{Command: "start", Description: i18n.T("О боте")},
	}
}

// rwFinder adapts *remnawave.Client to payments.Finder, converting User -> Subscriber.
// ListAll goes through a short-lived snapshot; the single-user lookups always
// hit the panel, because they back flows that act on what they read.
type rwFinder struct {
	c     *remnawave.Client
	users *panelUserCache
}

func newRWFinder(c *remnawave.Client) rwFinder {
	f := rwFinder{c: c}
	f.users = newPanelUserCache(f.listAllFromPanel, panelUserCacheTTL)
	return f
}

func mapSubscribers(us []remnawave.User) []payments.Subscriber {
	out := make([]payments.Subscriber, 0, len(us))
	for i := range us {
		out = append(out, toSubscriber(us[i]))
	}
	return out
}

func subscriberPtr(u *remnawave.User) *payments.Subscriber {
	if u == nil {
		return nil
	}
	s := toSubscriber(*u)
	return &s
}

func (f rwFinder) FindByTelegramID(ctx context.Context, telegramID int64) ([]payments.Subscriber, error) {
	us, err := f.c.GetUserByTelegramID(ctx, telegramID)
	if err != nil {
		return nil, err
	}
	return mapSubscribers(us), nil
}

func (f rwFinder) FindByUsername(ctx context.Context, username string) (*payments.Subscriber, error) {
	u, err := f.c.GetUserByUsername(ctx, username)
	if err != nil {
		return nil, err
	}
	return subscriberPtr(u), nil
}

func (f rwFinder) FindByShortUUID(ctx context.Context, shortUUID string) (*payments.Subscriber, error) {
	u, err := f.c.GetUserByShortUUID(ctx, shortUUID)
	if err != nil {
		return nil, err
	}
	return subscriberPtr(u), nil
}

func (f rwFinder) ListAll(ctx context.Context) ([]payments.Subscriber, error) {
	return f.users.list(ctx)
}

func (f rwFinder) listAllFromPanel(ctx context.Context) ([]payments.Subscriber, error) {
	us, err := f.c.GetUsers(ctx)
	if err != nil {
		return nil, err
	}
	return mapSubscribers(us), nil
}

// rwExtender adapts *remnawave.Client to payments.Extender and invalidates the
// panel user snapshot whenever a subscription is extended.
type rwExtender struct {
	c     *remnawave.Client
	cache *panelUserCache
}

func (e rwExtender) ExtendSubscription(ctx context.Context, userID int64, newExpireAt time.Time) error {
	if err := e.c.ExtendSubscription(ctx, userID, newExpireAt); err != nil {
		return err
	}
	e.cache.invalidate()
	return nil
}

// rwCreator adapts *remnawave.Client to payments.Creator and
// payments.SquadLister.
type rwCreator struct {
	c     *remnawave.Client
	cache *panelUserCache
}

func (f rwCreator) CreateUser(ctx context.Context, spec payments.CreateUserSpec) (*payments.CreatedUser, error) {
	u, err := f.c.CreateUser(ctx, remnawave.CreateUserSpec{
		Username:             spec.Username,
		ExpireAt:             spec.ExpireAt,
		SquadUUIDs:           spec.SquadUUIDs,
		TrafficLimitBytes:    spec.TrafficLimitBytes,
		TrafficLimitStrategy: spec.TrafficLimitStrategy,
		HwidDeviceLimit:      spec.HwidDeviceLimit,
		Tag:                  spec.Tag,
	})
	if err != nil {
		return nil, err
	}
	f.cache.invalidate()
	return &payments.CreatedUser{ID: u.ID, Username: u.Username, SubscriptionURL: u.SubscriptionURL}, nil
}

func (f rwCreator) GetInternalSquads(ctx context.Context) ([]payments.InternalSquad, error) {
	squads, err := f.c.GetInternalSquads(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]payments.InternalSquad, 0, len(squads))
	for _, sq := range squads {
		out = append(out, payments.InternalSquad{UUID: sq.UUID, Name: sq.Name})
	}
	return out, nil
}

// rwDeviceManager adapts *remnawave.Client to payments.DeviceManager,
// converting remnawave.HwidDevice to the payments-local Device and translating
// the panel's 404 into payments.ErrDeviceNotFound, so the payments package never
// needs to know the remnawave package exists.
type rwDeviceManager struct{ c *remnawave.Client }

func (d rwDeviceManager) ListDevices(ctx context.Context, userID int64) ([]payments.Device, error) {
	devices, err := d.c.GetHwidDevices(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]payments.Device, 0, len(devices))
	for _, dev := range devices {
		out = append(out, payments.Device{
			HWID:        dev.HWID,
			Platform:    dev.Platform,
			OSVersion:   dev.OSVersion,
			DeviceModel: dev.DeviceModel,
			CreatedAt:   dev.CreatedAt,
		})
	}
	return out, nil
}

func (d rwDeviceManager) DeleteDevice(ctx context.Context, userID int64, hwid string) error {
	_, err := d.c.DeleteHwidDevice(ctx, userID, hwid)
	if errors.Is(err, remnawave.ErrHwidDeviceNotFound) {
		return payments.ErrDeviceNotFound
	}
	return err
}

// rwRegistrar adapts *remnawave.Client to payments.Registrar.
type rwRegistrar struct {
	c     *remnawave.Client
	cache *panelUserCache
}

func (r rwRegistrar) SetTelegramID(ctx context.Context, userID, telegramID int64) error {
	if err := r.c.SetTelegramID(ctx, userID, telegramID); err != nil {
		return err
	}
	r.cache.invalidate()
	return nil
}

// rwUpdater adapts *remnawave.Client to payments.UserUpdater, converting the
// payments-local UserPatch to remnawave.UserPatch.
type rwUpdater struct {
	c     *remnawave.Client
	cache *panelUserCache
}

func (u rwUpdater) UpdateUser(ctx context.Context, userID int64, patch payments.UserPatch) error {
	if err := u.c.UpdateUser(ctx, userID, remnawave.UserPatch{
		ExpireAt:             patch.ExpireAt,
		HwidDeviceLimit:      patch.HwidDeviceLimit,
		TrafficLimitBytes:    patch.TrafficLimitBytes,
		TrafficLimitStrategy: patch.TrafficLimitStrategy,
		Status:               patch.Status,
		ActiveInternalSquads: patch.ActiveInternalSquads,
		Tag:                  patch.Tag,
	}); err != nil {
		return err
	}
	u.cache.invalidate()
	return nil
}

func (u rwUpdater) ResetUserTraffic(ctx context.Context, userID int64) error {
	if err := u.c.ResetUserTraffic(ctx, userID); err != nil {
		return err
	}
	u.cache.invalidate()
	return nil
}

// plategaGateway adapts *platega.Client to payments.PlategaGateway, flattening
// the Transaction struct into the primitive returns the payments package wants.
type plategaGateway struct{ c *platega.Client }

func (g plategaGateway) CreateTransaction(ctx context.Context, method int, amount float64, currency, desc, returnURL, payload string) (string, string, error) {
	tx, err := g.c.CreateTransaction(ctx, method, amount, currency, desc, returnURL, payload)
	if err != nil {
		return "", "", err
	}
	return tx.ID, tx.Redirect, nil
}

func (g plategaGateway) GetTransaction(ctx context.Context, id string) (string, error) {
	tx, err := g.c.GetTransaction(ctx, id)
	if err != nil {
		return "", err
	}
	return tx.Status, nil
}

// xrayCheckerAdapter adapts *xraychecker.Client to payments.XrayChecker,
// converting xraychecker.ProxyStatus to the payments-local ProxyStatus so the
// payments package stays decoupled from the xraychecker package.
type xrayCheckerAdapter struct{ c *xraychecker.Client }

func (a xrayCheckerAdapter) Status(ctx context.Context) ([]payments.ProxyStatus, error) {
	statuses, err := a.c.Status(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]payments.ProxyStatus, 0, len(statuses))
	for _, p := range statuses {
		out = append(out, payments.ProxyStatus{
			Name: p.Name, Protocol: p.Protocol, Address: p.Address, SubName: p.SubName,
			Up: p.Up, LatencyMs: p.LatencyMs,
		})
	}
	return out, nil
}

func toSubscriber(u remnawave.User) payments.Subscriber {
	var tgID int64
	if u.TelegramID != nil {
		tgID = *u.TelegramID
	}
	squadUUIDs := make([]string, 0, len(u.ActiveInternalSquads))
	squadNames := make([]string, 0, len(u.ActiveInternalSquads))
	for _, sq := range u.ActiveInternalSquads {
		squadUUIDs = append(squadUUIDs, sq.UUID)
		squadNames = append(squadNames, sq.Name)
	}
	return payments.Subscriber{
		RemnawaveID:          u.ID,
		Username:             u.Username,
		TelegramID:           tgID,
		ExpireAt:             u.ExpireAt,
		Status:               string(u.Status),
		SubscriptionURL:      u.SubscriptionURL,
		HwidDeviceLimit:      u.HwidDeviceLimit,
		TrafficLimitBytes:    u.TrafficLimitBytes,
		UsedTrafficBytes:     u.UserTraffic.UsedTrafficBytes,
		TrafficLimitStrategy: u.TrafficLimitStrategy,
		SquadUUIDs:           squadUUIDs,
		SquadNames:           squadNames,
	}
}

func runHealthcheck(ctx context.Context, getenv func(string) string, httpClient *http.Client) error {
	webURL := strings.TrimSpace(getenv("WEBAPP_URL"))
	plategaOn := strings.TrimSpace(getenv("PLATEGA_MERCHANT_ID")) != "" && strings.TrimSpace(getenv("PLATEGA_SECRET")) != ""
	if webURL != "" || plategaOn {
		listen := strings.TrimSpace(getenv("WEBAPP_LISTEN"))
		if listen == "" {
			listen = ":8080"
		}
		target := healthcheckURL(listen)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return fmt.Errorf("healthcheck request: %w", err)
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			return fmt.Errorf("healthcheck http: %w", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("healthcheck status %d", resp.StatusCode)
		}
		return nil
	}

	dbPath := strings.TrimSpace(getenv("DB_PATH"))
	if dbPath == "" {
		dbPath = "/data/bot.db"
	}
	db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro&_pragma=busy_timeout(2000)")
	if err != nil {
		return fmt.Errorf("healthcheck open db: %w", err)
	}
	defer db.Close()
	if err := db.PingContext(ctx); err != nil {
		return fmt.Errorf("healthcheck ping db: %w", err)
	}
	return nil
}

func healthcheckURL(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil || port == "" {
		return "http://127.0.0.1:8080/healthz"
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/healthz"
}
