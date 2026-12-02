package payments

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Nakedjustice/remnaWake/internal/autoupdate"
	"github.com/Nakedjustice/remnaWake/internal/i18n"
	"github.com/Nakedjustice/remnaWake/internal/store"
	tg "github.com/Nakedjustice/remnaWake/internal/telegram"
)

// BotSender is the subset of *telegram.Bot that payments needs.
type BotSender interface {
	SendPlain(ctx context.Context, chatID int64, text string) error
	SendPlainWithKeyboard(ctx context.Context, chatID int64, text string, kb *tg.InlineKeyboardMarkup) (int64, error)
	SendFormattedWithKeyboard(ctx context.Context, chatID int64, text string, kb *tg.InlineKeyboardMarkup) (int64, error)
	SendPhoto(ctx context.Context, chatID int64, fileID, caption string, kb *tg.InlineKeyboardMarkup) (int64, error)
	SendDocument(ctx context.Context, chatID int64, fileID, caption string, kb *tg.InlineKeyboardMarkup) (int64, error)
	SendPhotoUpload(ctx context.Context, chatID int64, filename string, data []byte, caption string, kb *tg.InlineKeyboardMarkup) (int64, string, error)
	SendDocumentUpload(ctx context.Context, chatID int64, filename string, data []byte, caption string, kb *tg.InlineKeyboardMarkup) (int64, string, error)
	AnswerCallbackQuery(ctx context.Context, id, text string) error
	EditMessageReplyMarkup(ctx context.Context, chatID, messageID int64, kb *tg.InlineKeyboardMarkup) error
	EditMessageText(ctx context.Context, chatID, messageID int64, text string, kb *tg.InlineKeyboardMarkup) error
	SendInvoice(ctx context.Context, chatID int64, title, description, payload string, prices []tg.LabeledPrice) (int64, error)
	CreateInvoiceLink(ctx context.Context, title, description, payload string, prices []tg.LabeledPrice) (string, error)
	AnswerPreCheckoutQuery(ctx context.Context, queryID string, ok bool, errorMessage string) error
	RefundStarPayment(ctx context.Context, userID int64, telegramPaymentChargeID string) error
}

// Extender is the subset of *remnawave.Client that payments needs. Panel users
// are addressed by their numeric id — Remnawave v3 removed the uuid identity.
type Extender interface {
	ExtendSubscription(ctx context.Context, userID int64, newExpireAt time.Time) error
}

// CreatedUser is the minimal result returned after a new user is created.
type CreatedUser struct {
	ID              int64
	Username        string
	SubscriptionURL string
}

// CreateUserSpec contains every creation-time policy applied to a new profile.
type CreateUserSpec struct {
	Username             string
	ExpireAt             time.Time
	SquadUUIDs           []string
	TrafficLimitBytes    int64
	TrafficLimitStrategy string
	HwidDeviceLimit      int
	Tag                  string
}

// TrialConfig is the immutable snapshot used when offering and creating a
// trial profile. Zero traffic/HWID limits mean unlimited.
type TrialConfig struct {
	Enabled         bool
	Days            int
	TrafficLimitGB  int
	HwidDeviceLimit int
	SquadUUID       string
	// RequireApproval gates the trial behind an admin decision for new users
	// who arrived without a referral. Referred users (vouched for by an existing
	// subscriber) keep the instant trial even when this is on.
	RequireApproval bool
}

// Creator creates a new user in the remote panel with all limits applied in
// the initial request.
type Creator interface {
	CreateUser(ctx context.Context, spec CreateUserSpec) (*CreatedUser, error)
}

// UserPatch carries the manageable fields of an existing user. It mirrors
// remnawave.UserPatch but is kept payments-local so this package stays
// decoupled from the remnawave package; main.go adapts between the two. A nil
// pointer means "leave unchanged"; a set pointer is applied even when zero
// (0 = unlimited for HWID/traffic).
type UserPatch struct {
	ExpireAt             *time.Time
	HwidDeviceLimit      *int
	TrafficLimitBytes    *int64
	TrafficLimitStrategy *string
	Status               *string // ACTIVE | DISABLED
	ActiveInternalSquads *[]string
	// Tag: a pointer to the empty string clears the panel tag; a non-empty
	// value sets it.
	Tag *string
}

// UserUpdater patches the manageable fields of an existing panel user and
// resets its current traffic usage when a confirmed plan change requires it.
type UserUpdater interface {
	UpdateUser(ctx context.Context, userID int64, patch UserPatch) error
	ResetUserTraffic(ctx context.Context, userID int64) error
}

// TrafficResetStrategies is the canonical set of valid traffic-reset strategies.
var TrafficResetStrategies = []string{"NO_RESET", "DAY", "WEEK", "MONTH"}

// validTrafficResetStrategy reports whether s is a recognised reset strategy.
func validTrafficResetStrategy(s string) bool {
	for _, v := range TrafficResetStrategies {
		if v == s {
			return true
		}
	}
	return false
}

// InternalSquad is the minimal squad view the admin pickers need, kept
// payments-local so this package stays decoupled from the remnawave package.
type InternalSquad struct {
	UUID string
	Name string
}

// SquadLister fetches the panel's internal squads.
type SquadLister interface {
	GetInternalSquads(ctx context.Context) ([]InternalSquad, error)
}

// Registrar links an existing panel user to a Telegram ID.
type Registrar interface {
	SetTelegramID(ctx context.Context, userID, telegramID int64) error
}

// PlategaGateway is the subset of *platega.Client the payment flow needs. Kept
// payments-local (primitive returns) so this package stays decoupled from the
// platega package; main.go adapts the concrete client to it.
type PlategaGateway interface {
	// CreateTransaction opens a payment and returns its id and redirect URL.
	CreateTransaction(ctx context.Context, method int, amount float64, currency, desc, returnURL, payload string) (id, redirect string, err error)
	// GetTransaction returns the current status of a transaction ("CONFIRMED",
	// "PENDING", ...), used to verify webhook callbacks.
	GetTransaction(ctx context.Context, id string) (status string, err error)
}

// Payment providers. "p2p" is the manual admin-confirmed flow (default);
// "platega" is the automatic Platega gateway; "telegram_stars" is Telegram's
// native in-app Stars (XTR) currency. Several providers may be enabled at once;
// when more than one is enabled the user picks at pay time.
const (
	ProviderP2P           = "p2p"
	ProviderPlatega       = "platega"
	ProviderTelegramStars = "telegram_stars"
	// ProviderManual marks out-of-band payments recorded directly by an admin.
	// It is intentionally omitted from allProviders so it never appears as a
	// user-selectable checkout method.
	ProviderManual = "manual"
)

// allProviders is the canonical iteration/display order of payment providers.
var allProviders = []string{ProviderP2P, ProviderPlatega, ProviderTelegramStars}

// Subscriber is the minimal user view the gift flow needs, kept payments-local
// so this package stays decoupled from the remnawave package.
type Subscriber struct {
	RemnawaveID     int64
	Username        string
	TelegramID      int64
	ExpireAt        time.Time
	Status          string // panel status: ACTIVE / EXPIRED / DISABLED / LIMITED
	SubscriptionURL string

	// Manageable detail, populated by the single-user finders (FindByUsername /
	// FindByShortUUID) for the admin "Manage user" flow.
	HwidDeviceLimit      *int
	TrafficLimitBytes    int64
	UsedTrafficBytes     int64
	TrafficLimitStrategy string
	SquadUUIDs           []string
	SquadNames           []string
}

// Finder resolves a target subscriber by Telegram ID (may match several), by
// username or by subscription-link short UUID (at most one each), and can list
// every subscriber for broadcasts.
type Finder interface {
	FindByTelegramID(ctx context.Context, telegramID int64) ([]Subscriber, error)
	FindByUsername(ctx context.Context, username string) (*Subscriber, error)
	FindByShortUUID(ctx context.Context, shortUUID string) (*Subscriber, error)
	ListAll(ctx context.Context) ([]Subscriber, error)
}

type UpdateChecker interface {
	CheckNow(ctx context.Context) (autoupdate.CheckResult, error)
	Interval() time.Duration
	SetInterval(ctx context.Context, interval time.Duration) error
	Snapshot(ctx context.Context) (autoupdate.CheckSnapshot, error)
}

type adminInputStep int

const (
	adminInputNone adminInputStep = iota
	adminInputRequisites
	adminInputTariffMonths
	adminInputTariffPrice
	adminInputBroadcast
	adminInputUserLookup
	adminInputUserHwid
	adminInputUserTraffic
	adminInputUserExpiry
	adminInputTrialDays
	adminInputTrialTraffic
	adminInputTrialHwid
	adminInputReferralInviter
	adminInputReferralInvitee
	adminInputSupportReply
	adminInputUpdateInterval
	adminInputRegistrationGuardPattern
	adminInputBackupInterval
	adminInputSupportTicketReply
)

type adminInputState struct {
	step adminInputStep

	pendingMonths int
	// pendingBroadcast holds the broadcast text between the preview message and
	// the admin pressing the confirm button (step is back to adminInputNone by
	// then, so regular chat keeps working while the confirmation is pending).
	pendingBroadcast        string
	pendingBroadcastSegment string
	// supportTarget is the user Telegram ID an admin is replying to while step
	// is adminInputSupportReply (set when the admin taps the reply button on a
	// support notification).
	supportTarget int64
	// supportTicket is the ticket an admin is replying to while step is
	// adminInputSupportTicketReply (set from the inbox thread's reply button).
	// The id stays here rather than in the callback payload, which is capped at
	// 64 bytes.
	supportTicket int64
}

// mutateAdminInput updates a chat's pending admin-input state under the
// service lock, starting a fresh entry when the chat has none.
func (s *Service) mutateAdminInput(chatID int64, mutate func(st *adminInputState)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.adminInput[chatID]
	mutate(&st)
	s.adminInput[chatID] = st
}

// setAdminInputStep moves a chat's pending admin-input to the given step.
func (s *Service) setAdminInputStep(chatID int64, step adminInputStep) {
	s.mutateAdminInput(chatID, func(st *adminInputState) { st.step = step })
}

// popAdminInput returns a chat's pending admin-input state and clears it.
func (s *Service) popAdminInput(chatID int64) adminInputState {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.adminInput[chatID]
	delete(s.adminInput, chatID)
	return st
}

// clearAdminInput drops a chat's pending admin-input state.
func (s *Service) clearAdminInput(chatID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.adminInput, chatID)
}

type adminMsgRef struct {
	chatID    int64
	messageID int64
}

// adminMsgEntry holds every admin's copy of one request notification plus when
// it was recorded, so abandoned (never-actioned) entries can be evicted.
type adminMsgEntry struct {
	refs      []adminMsgRef
	createdAt time.Time
}

// adminMsgTTL is how long admin message refs are kept for a request nobody
// actions; after that the stale confirm buttons just stop being clearable.
const adminMsgTTL = 7 * 24 * time.Hour

// giftCodeState tracks a /gift purchase conversation: the buyer has been
// prompted with the tariff keyboard and we are awaiting their pick.
type giftCodeState struct {
	buyerName string
	buyerTGID int64
	createdAt time.Time
}

// redeemState tracks a gift-code redemption conversation after the recipient
// opened a deep link: either awaiting a profile choice (candidates) or a
// desired username for a new profile (awaitingUsername).
type redeemState struct {
	giftID           int64
	code             string
	months           int
	candidates       []Subscriber
	awaitingUsername bool
	createdAt        time.Time
}

const giftCodeTTL = 10 * time.Minute

// userCtlState remembers which panel user an admin is editing across the inline
// "Manage user" buttons, since the target does not fit cleanly in repeated
// callback data. Only the username is kept — every consumer re-resolves the
// live profile through findManagedUser. Evicted after userCtlTTL.
type userCtlState struct {
	username  string
	createdAt time.Time
}

const userCtlTTL = 10 * time.Minute

// payPhotoState tracks a renewal conversation that is waiting for the user to
// attach a payment screenshot (the screenshot requirement is on): the tariff
// is already picked, the request is created only once the photo arrives.
type payPhotoState struct {
	userID     int64 // remnawave user ID whose subscription is being renewed
	months     int
	price      int
	plan       string
	kind       string
	trafficGB  int
	baseBytes  int64
	createdAt  time.Time
}

const payPhotoTTL = 10 * time.Minute

type Service struct {
	store       *store.Store
	bot         BotSender
	extender    Extender
	creator     Creator
	registrar   Registrar
	userUpdater UserUpdater
	adminIDs    []int64
	currency    string
	dryRun      bool
	logger      *slog.Logger
	now         func() time.Time

	// Scheduled database backup. Environment values seed this runtime cache;
	// persisted admin settings take precedence and can update it safely.
	backupEnabled      bool
	backupIntervalDays int

	finder Finder
	squads SquadLister
	mu     sync.Mutex
	// broadcasting is set while a broadcast run is in flight; both transports
	// start one detached and would otherwise happily start a second.
	broadcasting     bool
	broadcastCancel  context.CancelFunc
	broadcastSegment string
	broadcastSent    int
	broadcastFailed  int
	broadcastTotal   int
	broadcastStopped bool
	// background tracks work that outlives the request that started it, so a
	// test (and, later, a graceful shutdown) can wait for it.
	background     sync.WaitGroup
	shutdownCtx    context.Context // protected by mu; cancels detached background tasks on shutdown
	confirmingReqs map[int64]bool  // protected by mu; prevents concurrent confirm of one request ID
	invites        map[int64]*inviteState
	registers  map[int64]*registerState
	giftCodes  map[int64]*giftCodeState
	redeems    map[int64]*redeemState
	payPhotos  map[int64]*payPhotoState
	userCtl    map[int64]*userCtlState // protected by mu; admin "Manage user" target

	// supportSessions tracks users who are in /support typing mode in the bot:
	// while set, their plain text is routed to the support conversation. The
	// flag is cleared by /cancel or by closing the chat. Persisting the
	// conversation lives in the store; this is only the bot-chat input mode.
	supportSessions map[int64]bool // protected by mu

	// supportCompose remembers which ticket the user's next chat message goes
	// to after they tapped "reply"/"new ticket" in the bot ticket list. It takes
	// precedence over supportSessions (which always rides the newest open
	// ticket) and is one-shot: the message that consumes it clears it.
	supportCompose map[int64]*supportComposeState // protected by mu

	botUsername string // protected by mu; empty = unknown, fall back to raw code
	webAppURL   string // protected by mu; empty = mini app disabled
	checkerURL  string // protected by mu; public xray-checker dashboard URL, empty = no link

	adminInput map[int64]adminInputState // protected by mu
	// payMsgs/inviteMsgs/giftMsgs map a request ID to the admin message copies
	// of its notification, so confirming/rejecting clears the button for every
	// admin. Entries are deleted on resolve; abandoned requests are evicted
	// after adminMsgTTL by putAdminMsgs.
	payMsgs      map[int64]adminMsgEntry // protected by mu
	inviteMsgs   map[int64]adminMsgEntry // protected by mu
	giftMsgs     map[int64]adminMsgEntry // protected by mu
	trialReqMsgs map[int64]adminMsgEntry // protected by mu
	requisites   string                  // protected by mu; empty = not set

	// requireScreenshot mirrors the persisted setting: when true the user must
	// attach a payment screenshot before the request reaches the admins.
	requireScreenshot bool // protected by mu

	// enabledProvidersSet mirrors the persisted set of enabled payment
	// providers. A provider only takes effect when it is also configured
	// (see providerAvailable); an empty effective set falls back to p2p.
	enabledProvidersSet map[string]bool // protected by mu

	// platega and its parameters are wired once at startup via SetPlatega when
	// Platega credentials are configured; nil = Platega unavailable.
	platega          PlategaGateway // protected by mu
	plategaMethod    int            // protected by mu
	plategaCurrency  string         // protected by mu
	plategaReturnURL string         // protected by mu

	// starsEnabled / starsRate are wired once at startup via SetTelegramStars
	// when Telegram Stars is configured. starsRate is how many price units equal
	// one Star; starsEnabled false = Stars unavailable.
	starsEnabled bool // protected by mu
	starsRate    int  // protected by mu

	// xrayChecker is wired once at startup via SetXrayChecker when an
	// xray-checker sidecar is configured; nil = proxy monitoring unavailable.
	xrayChecker XrayChecker // protected by mu

	// devices reads and frees the panel's HWID slots; wired once at startup via
	// SetDeviceManager. nil = the device screen is unavailable.
	devices DeviceManager // protected by mu
	// deviceSlots maps the short index in a dev:rev: payload back to the real
	// (profile, hwid) pair, per user. hwids are long and arbitrary, so they can
	// never travel in Telegram's 64-byte callback data.
	deviceSlots map[int64]*deviceSlotState // protected by mu

	// resolvedSquadUUID caches a successful by-name fallback lookup of the
	// default squad, so user creation doesn't hit the panel's squad listing
	// every time while no squad is explicitly selected. Protected by mu;
	// cleared when an admin selects a squad.
	resolvedSquadUUID string

	// defaultTrafficReset mirrors the persisted traffic-reset strategy applied to
	// newly created users (absent = NO_RESET). Protected by mu.
	defaultTrafficReset string

	// registrationGuardPatterns mirrors the admin-configured additions to the
	// fixed scam-registration patterns. Protected by mu.
	registrationGuardPatterns []string

	// updateTrigger applies an available bot update when an admin taps "Install
	// now" (typically a Watchtower HTTP-API call). nil = no one-tap install;
	// the button then shows manual instructions. Wired once at startup.
	updateTrigger func(context.Context) error
	// updateInProgress prevents repeated taps from starting overlapping update
	// checks. updateDelay gives the Telegram polling loop time to acknowledge the
	// callback offset before Watchtower replaces this process. Protected by mu.
	updateInProgress bool
	updateDelay      time.Duration
	updateChecker    UpdateChecker

	// trialConfigValue configures future one-time trial profiles. Protected by mu.
	trialConfigValue TrialConfig
	trials           map[int64]*trialState // protected by mu; per-chat trial conversation

	// referral* configure the invite-referral bonus, wired at startup via
	// SetReferral when REFERRAL_ENABLED. Protected by mu.
	referralEnabled     bool
	referralInviterDays int
	referralInviteeDays int
	expiryDays          []int // protected by mu; days before expiry to notify

	// forex fetches live FX rates for infrastructure-cost conversion; wired once
	// at startup via SetForex. nil = auto-fetch disabled (manual rates only).
	// Protected by mu.
	forex RateFetcher
}

// requisitesKey is the settings-table key under which payment requisites text
// is persisted.
const requisitesKey = "payment_requisites"

// requireScreenshotKey is the settings-table key for the "payment screenshot
// required" toggle ("1" = on, anything else / absent = off).
const requireScreenshotKey = "require_payment_screenshot"

// paymentProviderKey is the legacy settings-table key for the single active
// payment provider ("platega"; anything else / absent = "p2p"). Read once at
// startup to migrate to enabledProvidersKey; no longer written.
const paymentProviderKey = "payment_provider"

// enabledProvidersKey is the settings-table key holding the comma-separated set
// of enabled payment providers (e.g. "p2p,telegram_stars").
const enabledProvidersKey = "enabled_payment_providers"

// defaultSquadUUIDKey / defaultSquadNameKey are the settings-table keys for
// the admin-selected internal squad assigned to newly created users. The name
// is presentational only; the UUID is what is sent to the panel.
const (
	defaultSquadUUIDKey = "default_squad_uuid"
	defaultSquadNameKey = "default_squad_name"
)

// defaultTrafficResetKey is the settings-table key for the traffic-reset
// strategy applied to newly created users (absent = NO_RESET).
const defaultTrafficResetKey = "default_traffic_reset_strategy"

// registrationGuardPatternsKey stores the JSON array of operator-defined
// impersonation patterns. Built-in patterns stay in code so they cannot be
// accidentally removed through the admin menu.
const registrationGuardPatternsKey = "registration_guard_patterns"

const expiryDaysKey = "expiry_days"

// Settings-table keys for the runtime-toggleable free-trial and referral
// settings. Absent = use the env-provided default (see InitTrial / InitReferral).
const (
	trialEnabledKey         = "trial_enabled"
	trialDaysKey            = "trial_days"
	trialTrafficLimitGBKey  = "trial_traffic_limit_gb"
	trialHwidLimitKey       = "trial_hwid_device_limit"
	trialSquadUUIDKey       = "trial_squad_uuid"
	trialRequireApprovalKey = "trial_require_approval"
	referralEnabledKey      = "referral_enabled"
	referralInviterDaysKey  = "referral_inviter_days"
	referralInviteeDaysKey  = "referral_invitee_days"
)

func New(st *store.Store, bot BotSender, ext Extender, creator Creator, updater UserUpdater, finder Finder, registrar Registrar, squads SquadLister, adminIDs []int64, currency string, dryRun bool, logger *slog.Logger) *Service {
	s := &Service{
		store:              st,
		bot:                bot,
		extender:           ext,
		creator:            creator,
		userUpdater:        updater,
		registrar:          registrar,
		finder:             finder,
		squads:             squads,
		adminIDs:           adminIDs,
		currency:           currency,
		dryRun:             dryRun,
		logger:             logger,
		now:                time.Now,
		backupIntervalDays: 1,
		expiryDays:         []int{7, 3, 1},
		updateDelay:        time.Second,
		confirmingReqs:     make(map[int64]bool),
		invites:            make(map[int64]*inviteState),
		registers:          make(map[int64]*registerState),
		giftCodes:          make(map[int64]*giftCodeState),
		redeems:            make(map[int64]*redeemState),
		payPhotos:          make(map[int64]*payPhotoState),
		userCtl:            make(map[int64]*userCtlState),
		deviceSlots:        make(map[int64]*deviceSlotState),
		supportSessions:    make(map[int64]bool),
		supportCompose:     make(map[int64]*supportComposeState),
		adminInput:         make(map[int64]adminInputState),
		payMsgs:            make(map[int64]adminMsgEntry),
		inviteMsgs:         make(map[int64]adminMsgEntry),
		giftMsgs:           make(map[int64]adminMsgEntry),
		trialReqMsgs:       make(map[int64]adminMsgEntry),
		trials:             make(map[int64]*trialState),
	}
	// Load persisted payment requisites into the in-memory cache so the user
	// flow never needs a DB read on each button tap.
	if value, found, err := st.GetSetting(context.Background(), requisitesKey); err != nil {
		logger.Error("load requisites failed", "err", err.Error())
	} else if found {
		s.requisites = value
	}
	if value, found, err := st.GetSetting(context.Background(), requireScreenshotKey); err != nil {
		logger.Error("load screenshot setting failed", "err", err.Error())
	} else if found {
		s.requireScreenshot = value == "1"
	}
	s.enabledProvidersSet = s.loadEnabledProviders(context.Background())
	if value, found, err := st.GetSetting(context.Background(), defaultTrafficResetKey); err != nil {
		logger.Error("load default traffic reset setting failed", "err", err.Error())
	} else if found && validTrafficResetStrategy(value) {
		s.defaultTrafficReset = value
	}
	s.registrationGuardPatterns = s.loadRegistrationGuardPatterns(context.Background())
	return s
}

func defaultExpiryDaysSlice() []int {
	return []int{7, 3, 1}
}

func normalizeExpiryDays(days []int) ([]int, bool) {
	if len(days) == 0 || len(days) > 10 {
		return nil, false
	}
	seen := make(map[int]bool, len(days))
	out := make([]int, 0, len(days))
	for _, d := range days {
		if d < 1 || d > 365 {
			return nil, false
		}
		if seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	if len(out) == 0 {
		return nil, false
	}
	sort.Slice(out, func(i, j int) bool { return out[i] > out[j] })
	return out, true
}

func parseExpiryDaysCSV(raw string) ([]int, bool) {
	parts := strings.Split(raw, ",")
	days := make([]int, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, false
		}
		days = append(days, n)
	}
	return normalizeExpiryDays(days)
}

func formatExpiryDaysCSV(days []int) string {
	parts := make([]string, len(days))
	for i, d := range days {
		parts[i] = strconv.Itoa(d)
	}
	return strings.Join(parts, ",")
}

// InitExpiryDays seeds pre-expiry notification days from config defaults and
// lets a persisted admin override win across restarts.
func (s *Service) InitExpiryDays(defaults []int) {
	chosen := defaultExpiryDaysSlice()
	if norm, ok := normalizeExpiryDays(defaults); ok {
		chosen = norm
	}
	if raw, found, err := s.store.GetSetting(context.Background(), expiryDaysKey); err != nil {
		s.logger.Error("load expiry days setting failed", "err", err.Error())
	} else if found {
		if persisted, ok := parseExpiryDaysCSV(raw); ok {
			chosen = persisted
		}
	}
	s.mu.Lock()
	s.expiryDays = chosen
	s.mu.Unlock()
}

// ExpiryDays returns a snapshot of the configured pre-expiry notification days.
func (s *Service) ExpiryDays() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.expiryDays) == 0 {
		return defaultExpiryDaysSlice()
	}
	out := make([]int, len(s.expiryDays))
	copy(out, s.expiryDays)
	return out
}

func (s *Service) setExpiryDays(ctx context.Context, days []int) error {
	norm, ok := normalizeExpiryDays(days)
	if !ok {
		return ErrBadInput
	}
	if err := s.store.UpsertSetting(ctx, expiryDaysKey, formatExpiryDaysCSV(norm)); err != nil {
		return err
	}
	s.mu.Lock()
	s.expiryDays = norm
	s.mu.Unlock()
	return nil
}

// getDefaultTrafficReset returns the configured traffic-reset strategy for new
// users, defaulting to NO_RESET when none is set.
func (s *Service) getDefaultTrafficReset() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.defaultTrafficReset == "" {
		return "NO_RESET"
	}
	return s.defaultTrafficReset
}

// setDefaultTrafficReset validates and persists the traffic-reset strategy for
// newly created users, refreshing the in-memory cache.
func (s *Service) setDefaultTrafficReset(ctx context.Context, strategy string) error {
	if !validTrafficResetStrategy(strategy) {
		return ErrBadInput
	}
	if err := s.store.UpsertSetting(ctx, defaultTrafficResetKey, strategy); err != nil {
		return err
	}
	s.mu.Lock()
	s.defaultTrafficReset = strategy
	s.mu.Unlock()
	return nil
}

// loadEnabledProviders reads the persisted enabled-providers set, migrating from
// the legacy single-provider key when the new key is absent. Defaults to p2p.
func (s *Service) loadEnabledProviders(ctx context.Context) map[string]bool {
	if value, found, err := s.store.GetSetting(ctx, enabledProvidersKey); err != nil {
		s.logger.Error("load enabled providers setting failed", "err", err.Error())
	} else if found {
		return parseProviderSet(value)
	}
	// Migrate from the legacy single-provider setting.
	if value, found, err := s.store.GetSetting(ctx, paymentProviderKey); err != nil {
		s.logger.Error("load payment provider setting failed", "err", err.Error())
	} else if found && value == ProviderPlatega {
		return map[string]bool{ProviderPlatega: true}
	}
	return map[string]bool{ProviderP2P: true}
}

// parseProviderSet parses a comma-separated provider list into a set, keeping
// only recognised provider names.
func parseProviderSet(value string) map[string]bool {
	set := make(map[string]bool)
	for _, name := range strings.Split(value, ",") {
		name = strings.TrimSpace(name)
		switch name {
		case ProviderP2P, ProviderPlatega, ProviderTelegramStars:
			set[name] = true
		}
	}
	if len(set) == 0 {
		set[ProviderP2P] = true
	}
	return set
}

// SetPlatega wires the Platega gateway and its parameters. Called once at
// startup when Platega credentials are configured; until then Platega is
// unavailable and the active provider stays p2p regardless of the setting.
func (s *Service) SetPlatega(gw PlategaGateway, method int, currency, returnURL string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.platega = gw
	s.plategaMethod = method
	s.plategaCurrency = currency
	s.plategaReturnURL = returnURL
}

// SetTelegramStars enables the native Telegram Stars provider with the given
// price-to-Stars conversion rate. Called once at startup when Stars is
// configured; until then Stars is unavailable regardless of the enabled set.
func (s *Service) SetTelegramStars(rate int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.starsEnabled = true
	s.starsRate = rate
}

// InitTrial loads the persisted free-trial settings into the in-memory cache,
// falling back to the env-provided defaults when nothing is stored yet. An admin
// override (via the bot or mini app) is persisted and takes precedence on the
// next start. Called once at startup, unconditionally.
func (s *Service) InitTrial(envEnabled bool, envDays int) {
	s.InitTrialConfig(TrialConfig{Enabled: envEnabled, Days: envDays, TrafficLimitGB: 10, HwidDeviceLimit: 1})
}

// InitTrialConfig loads persisted settings over deployment-provided defaults.
func (s *Service) InitTrialConfig(env TrialConfig) {
	ctx := context.Background()
	cfg := TrialConfig{
		Enabled:         env.Enabled,
		Days:            env.Days,
		TrafficLimitGB:  env.TrafficLimitGB,
		HwidDeviceLimit: env.HwidDeviceLimit,
		SquadUUID:       strings.TrimSpace(env.SquadUUID),
		RequireApproval: env.RequireApproval,
	}
	if v, found, err := s.store.GetSetting(ctx, trialEnabledKey); err != nil {
		s.logger.Error("load trial enabled setting failed", "err", err.Error())
	} else if found {
		cfg.Enabled = v == "1"
	}
	if v, found, err := s.store.GetSetting(ctx, trialDaysKey); err != nil {
		s.logger.Error("load trial days setting failed", "err", err.Error())
	} else if found {
		if n, perr := strconv.Atoi(v); perr == nil && n >= 1 {
			cfg.Days = n
		}
	}
	cfg.TrafficLimitGB = s.loadNonNegativeTrialSetting(ctx, trialTrafficLimitGBKey, cfg.TrafficLimitGB)
	cfg.HwidDeviceLimit = s.loadNonNegativeTrialSetting(ctx, trialHwidLimitKey, cfg.HwidDeviceLimit)
	if v, found, err := s.store.GetSetting(ctx, trialSquadUUIDKey); err != nil {
		s.logger.Error("load trial squad setting failed", "err", err.Error())
	} else if found {
		cfg.SquadUUID = strings.TrimSpace(v)
	}
	if v, found, err := s.store.GetSetting(ctx, trialRequireApprovalKey); err != nil {
		s.logger.Error("load trial approval setting failed", "err", err.Error())
	} else if found {
		cfg.RequireApproval = v == "1"
	}
	if cfg.Days < 1 {
		cfg.Days = 1
	}
	if cfg.TrafficLimitGB < 0 {
		cfg.TrafficLimitGB = 0
	}
	if cfg.HwidDeviceLimit < 0 {
		cfg.HwidDeviceLimit = 0
	}
	s.mu.Lock()
	s.trialConfigValue = cfg
	s.mu.Unlock()
}

func (s *Service) loadNonNegativeTrialSetting(ctx context.Context, key string, fallback int) int {
	v, found, err := s.store.GetSetting(ctx, key)
	if err != nil {
		s.logger.Error("load trial setting failed", "key", key, "err", err.Error())
		return fallback
	}
	if !found {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return fallback
	}
	return n
}

// trialConfig returns a snapshot safe to use throughout one claim attempt.
func (s *Service) trialConfig() TrialConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.trialConfigValue
}

// setTrialConfig validates and atomically persists all free-trial settings.
func (s *Service) setTrialConfig(ctx context.Context, cfg TrialConfig) error {
	return s.persistTrialConfig(ctx, cfg, true)
}

func (s *Service) persistTrialConfig(ctx context.Context, cfg TrialConfig, validateSquad bool) error {
	cfg.SquadUUID = strings.TrimSpace(cfg.SquadUUID)
	if cfg.Days < 1 || cfg.TrafficLimitGB < 0 || cfg.HwidDeviceLimit < 0 {
		return ErrBadInput
	}
	if validateSquad && cfg.SquadUUID != "" {
		if s.squads == nil {
			return ErrPanelUnavailable
		}
		squads, err := s.squads.GetInternalSquads(ctx)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrPanelUnavailable, err)
		}
		found := false
		for _, squad := range squads {
			if squad.UUID == cfg.SquadUUID {
				found = true
				break
			}
		}
		if !found {
			return ErrBadInput
		}
	}
	if err := s.store.UpsertSettings(ctx, map[string]string{
		trialEnabledKey:         boolSetting(cfg.Enabled),
		trialDaysKey:            strconv.Itoa(cfg.Days),
		trialTrafficLimitGBKey:  strconv.Itoa(cfg.TrafficLimitGB),
		trialHwidLimitKey:       strconv.Itoa(cfg.HwidDeviceLimit),
		trialSquadUUIDKey:       cfg.SquadUUID,
		trialRequireApprovalKey: boolSetting(cfg.RequireApproval),
	}); err != nil {
		return err
	}
	s.mu.Lock()
	s.trialConfigValue = cfg
	s.mu.Unlock()
	return nil
}

func (s *Service) setTrialEnabled(ctx context.Context, on bool) error {
	cfg := s.trialConfig()
	cfg.Enabled = on
	return s.persistTrialConfig(ctx, cfg, false)
}

func (s *Service) setTrialApproval(ctx context.Context, on bool) error {
	cfg := s.trialConfig()
	cfg.RequireApproval = on
	return s.persistTrialConfig(ctx, cfg, false)
}

func (s *Service) setTrialDays(ctx context.Context, days int) error {
	cfg := s.trialConfig()
	cfg.Days = days
	return s.persistTrialConfig(ctx, cfg, false)
}

func (s *Service) setTrialTrafficLimit(ctx context.Context, limitGB int) error {
	cfg := s.trialConfig()
	cfg.TrafficLimitGB = limitGB
	return s.persistTrialConfig(ctx, cfg, false)
}

func (s *Service) setTrialHwidLimit(ctx context.Context, limit int) error {
	cfg := s.trialConfig()
	cfg.HwidDeviceLimit = limit
	return s.persistTrialConfig(ctx, cfg, false)
}

func (s *Service) setTrialSquad(ctx context.Context, uuid string) error {
	cfg := s.trialConfig()
	cfg.SquadUUID = uuid
	return s.setTrialConfig(ctx, cfg)
}

// InitReferral loads the persisted referral settings into the in-memory cache,
// falling back to the env-provided defaults when nothing is stored yet. Called
// once at startup, unconditionally.
func (s *Service) InitReferral(envEnabled bool, envInviter, envInvitee int) {
	ctx := context.Background()
	enabled := envEnabled
	if v, found, err := s.store.GetSetting(ctx, referralEnabledKey); err != nil {
		s.logger.Error("load referral enabled setting failed", "err", err.Error())
	} else if found {
		enabled = v == "1"
	}
	inviter := loadDaysSetting(s, ctx, referralInviterDaysKey, envInviter)
	invitee := loadDaysSetting(s, ctx, referralInviteeDaysKey, envInvitee)
	s.mu.Lock()
	s.referralEnabled = enabled
	s.referralInviterDays = inviter
	s.referralInviteeDays = invitee
	s.mu.Unlock()
}

// referralConfig returns whether referral bonuses are enabled and the inviter
// and invitee bonus day counts.
func (s *Service) referralConfig() (enabled bool, inviterDays, inviteeDays int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.referralEnabled, s.referralInviterDays, s.referralInviteeDays
}

// setReferralEnabled persists the referral on/off flag and refreshes the cache.
// Enabling with both bonuses at zero is rejected (it would reward nothing).
func (s *Service) setReferralEnabled(ctx context.Context, on bool) error {
	if on {
		_, inviter, invitee := s.referralConfig()
		if inviter == 0 && invitee == 0 {
			return ErrBadInput
		}
	}
	if err := s.store.UpsertSetting(ctx, referralEnabledKey, boolSetting(on)); err != nil {
		return err
	}
	s.mu.Lock()
	s.referralEnabled = on
	s.mu.Unlock()
	return nil
}

// setReferralDays validates and persists both referral bonus amounts.
func (s *Service) setReferralDays(ctx context.Context, inviter, invitee int) error {
	if inviter < 0 || invitee < 0 {
		return ErrBadInput
	}
	if err := s.store.UpsertSetting(ctx, referralInviterDaysKey, strconv.Itoa(inviter)); err != nil {
		return err
	}
	if err := s.store.UpsertSetting(ctx, referralInviteeDaysKey, strconv.Itoa(invitee)); err != nil {
		return err
	}
	s.mu.Lock()
	s.referralInviterDays = inviter
	s.referralInviteeDays = invitee
	s.mu.Unlock()
	return nil
}

// loadDaysSetting reads a non-negative integer setting, returning def when the
// key is absent or unparseable.
func loadDaysSetting(s *Service, ctx context.Context, key string, def int) int {
	v, found, err := s.store.GetSetting(ctx, key)
	if err != nil {
		s.logger.Error("load days setting failed", "key", key, "err", err.Error())
		return def
	}
	if !found {
		return def
	}
	if n, perr := strconv.Atoi(v); perr == nil && n >= 0 {
		return n
	}
	return def
}

// boolSetting renders a boolean as the "1"/"0" string used in the settings table.
func boolSetting(on bool) string {
	if on {
		return "1"
	}
	return "0"
}

// plategaConfigured reports whether a Platega gateway is wired in.
func (s *Service) plategaConfigured() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.platega != nil
}

// starsConfigured reports whether the Telegram Stars provider is wired in.
func (s *Service) starsConfigured() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.starsEnabled
}

// providerAvailable reports whether a provider is configured and may be offered.
// p2p is always available; platega and telegram_stars require wiring at startup.
func (s *Service) providerAvailable(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch name {
	case ProviderP2P:
		return true
	case ProviderPlatega:
		return s.platega != nil
	case ProviderTelegramStars:
		return s.starsEnabled
	default:
		return false
	}
}

// enabledProviders returns the effective list of enabled providers (those that
// are both selected and configured), in canonical order. Falls back to ["p2p"]
// when nothing is effectively enabled.
func (s *Service) enabledProviders() []string {
	s.mu.Lock()
	set := s.enabledProvidersSet
	plategaOK := s.platega != nil
	starsOK := s.starsEnabled
	s.mu.Unlock()

	available := func(name string) bool {
		switch name {
		case ProviderP2P:
			return true
		case ProviderPlatega:
			return plategaOK
		case ProviderTelegramStars:
			return starsOK
		default:
			return false
		}
	}

	out := make([]string, 0, len(allProviders))
	for _, name := range allProviders {
		if set[name] && available(name) {
			out = append(out, name)
		}
	}
	if len(out) == 0 {
		return []string{ProviderP2P}
	}
	return out
}

// isProviderEnabled reports whether a provider is in the persisted enabled set
// (independent of configuration), used to render the admin picker state.
func (s *Service) isProviderEnabled(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.enabledProvidersSet[name]
}

// setProviderEnabled adds or removes a provider from the enabled set and
// persists it. Enabling an unconfigured provider, or disabling the last
// effectively-enabled one, is rejected with ErrBadInput.
func (s *Service) setProviderEnabled(ctx context.Context, name string, on bool) error {
	switch name {
	case ProviderP2P, ProviderPlatega, ProviderTelegramStars:
	default:
		return ErrBadInput
	}
	if on && !s.providerAvailable(name) {
		return ErrBadInput
	}
	if !on {
		// Refuse to disable the last effectively-enabled provider.
		remaining := s.enabledProviders()
		if len(remaining) == 1 && remaining[0] == name {
			return ErrBadInput
		}
	}

	s.mu.Lock()
	if s.enabledProvidersSet == nil {
		s.enabledProvidersSet = make(map[string]bool)
	}
	if on {
		s.enabledProvidersSet[name] = true
	} else {
		delete(s.enabledProvidersSet, name)
	}
	serialized := serializeProviderSet(s.enabledProvidersSet)
	s.mu.Unlock()

	if err := s.store.UpsertSetting(ctx, enabledProvidersKey, serialized); err != nil {
		return err
	}
	return nil
}

// serializeProviderSet renders the enabled-providers set as a comma-separated
// list in canonical order.
func serializeProviderSet(set map[string]bool) string {
	ordered := make([]string, 0, len(set))
	for _, name := range allProviders {
		if set[name] {
			ordered = append(ordered, name)
		}
	}
	return strings.Join(ordered, ",")
}

// SetBotUsername stores the bot's own username (from getMe) used to build
// t.me deep links for gift codes. Safe to leave unset: flows fall back to
// sending the raw code with manual instructions.
func (s *Service) SetBotUsername(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.botUsername = name
}

// SetWebAppURL stores the public Mini App URL; when set, the cabinet keyboard
// gains a button that opens the mini app.
func (s *Service) SetWebAppURL(url string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.webAppURL = url
}

func (s *Service) getWebAppURL() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.webAppURL
}

// SetCheckerURL stores the public URL of the xray-checker web dashboard; when
// set, admins get a button (in the menu and on the proxy-health card) that opens
// it, and the Mini App proxy-health tab links to it.
func (s *Service) SetCheckerURL(url string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.checkerURL = url
}

func (s *Service) getCheckerURL() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checkerURL
}

func (s *Service) getBotUsername() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.botUsername
}

func (s *Service) isAdmin(id int64) bool {
	for _, a := range s.adminIDs {
		if a == id {
			return true
		}
	}
	return false
}

func (s *Service) isEnabled() bool {
	return len(s.adminIDs) > 0
}

// PaymentButton returns the single «Оплатить» keyboard, or nil when the
// payment flow is disabled (no admin configured).
func (s *Service) PaymentButton(userID int64) *tg.InlineKeyboardMarkup {
	if !s.isEnabled() {
		return nil
	}
	return &tg.InlineKeyboardMarkup{
		InlineKeyboard: [][]tg.InlineKeyboardButton{
			{{Text: i18n.T("Оплатить"), CallbackData: fmt.Sprintf("pay:%d", userID)}},
		},
	}
}

// RememberUser persists the user snapshot captured when a notification is sent.
func (s *Service) RememberUser(ctx context.Context, u store.NotifiedUser) error {
	return s.store.UpsertNotifiedUser(ctx, u)
}

// putAdminMsgs stores the admin message refs for id in m, first evicting
// entries older than adminMsgTTL.
func (s *Service) putAdminMsgs(m map[int64]adminMsgEntry, id int64, refs []adminMsgRef) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for k, e := range m {
		if now.Sub(e.createdAt) > adminMsgTTL {
			delete(m, k)
		}
	}
	m[id] = adminMsgEntry{refs: refs, createdAt: now}
}

// takeAdminMsgs removes and returns the admin message refs stored for id.
func (s *Service) takeAdminMsgs(m map[int64]adminMsgEntry, id int64) []adminMsgRef {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := m[id]
	delete(m, id)
	return e.refs
}

// notifyAdminsWithKeyboard DMs every admin a keyboard message and remembers
// the sent refs under id in m so resolving can clear the buttons in all admin
// chats. label names the failures in the log.
func (s *Service) notifyAdminsWithKeyboard(ctx context.Context, m map[int64]adminMsgEntry, id int64, text string, kb *tg.InlineKeyboardMarkup, label string) {
	var refs []adminMsgRef
	for _, adminID := range s.adminIDs {
		msgID, err := s.bot.SendPlainWithKeyboard(ctx, adminID, text, kb)
		if err != nil {
			s.logger.Error(label, "admin_id", adminID, "err", err.Error())
			continue
		}
		refs = append(refs, adminMsgRef{chatID: adminID, messageID: msgID})
	}
	s.putAdminMsgs(m, id, refs)
}

// clearAdminButtons removes the keyboards from every remembered admin message
// for id in m, then forgets the stored refs. label names the failures in the log.
func (s *Service) clearAdminButtons(ctx context.Context, m map[int64]adminMsgEntry, id int64, label string) {
	for _, ref := range s.takeAdminMsgs(m, id) {
		if err := s.bot.EditMessageReplyMarkup(ctx, ref.chatID, ref.messageID, nil); err != nil {
			s.logger.Warn(label, "chat_id", ref.chatID, "err", err.Error())
		}
	}
}

// beginConfirmRequest claims reqID for confirmation so two concurrent callers
// cannot both mutate the panel for the same pending payment request.
func (s *Service) beginConfirmRequest(reqID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.confirmingReqs == nil {
		s.confirmingReqs = make(map[int64]bool)
	}
	if s.confirmingReqs[reqID] {
		return false
	}
	s.confirmingReqs[reqID] = true
	return true
}

func (s *Service) endConfirmRequest(reqID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.confirmingReqs, reqID)
}

// SetShutdownContext wires the process lifetime context used to cancel detached
// background work (such as long-running broadcasts) during graceful shutdown.
func (s *Service) SetShutdownContext(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.shutdownCtx = ctx
}

func (s *Service) backgroundContext() context.Context {
	s.mu.Lock()
	ctx := s.shutdownCtx
	s.mu.Unlock()
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// Wait blocks until detached background operations (e.g. broadcasts) finish.
func (s *Service) Wait() {
	s.background.Wait()
}

const (
	staleOnlinePaymentTTL = 24 * time.Hour
	staleP2PPaymentTTL    = 7 * 24 * time.Hour
)

// RunPendingCleanup rejects abandoned pending payment requests that have
// exceeded their provider TTL (24h for unpaid online checkouts, 7d for P2P).
// Charged Telegram Stars requests are preserved indefinitely for manual/auto recovery.
func (s *Service) RunPendingCleanup(ctx context.Context) {
	if s.dryRun {
		s.logger.Info("pending payment cleanup skipped (dry run)")
		return
	}
	now := s.now()
	var total int64
	for _, spec := range []struct {
		provider string
		ttl      time.Duration
	}{
		{ProviderPlatega, staleOnlinePaymentTTL},
		{ProviderTelegramStars, staleOnlinePaymentTTL},
		{ProviderP2P, staleP2PPaymentTTL},
	} {
		n, err := s.store.ExpireStalePendingPaymentRequests(ctx, spec.provider, now.Add(-spec.ttl), now)
		if err != nil {
			s.logger.Error("pending cleanup failed", "provider", spec.provider, "err", err.Error())
			continue
		}
		total += n
	}
	if total > 0 {
		s.logger.Info("pending cleanup done", "expired", total)
	}
}

func (s *Service) priceLabel(price int) string {
	return fmt.Sprintf("%d%s", price, s.currency)
}
