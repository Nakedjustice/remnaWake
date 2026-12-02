# Changelog

## Unreleased

### Added

- **Net profit statistics:** Added net profit calculation (`Revenue − Expenses`) across `/stats`, payment analytics (`WebAdminStats` / `WebPaymentAnalytics`), and the Mini App Statistics view.
- **Admin audit log:** Added persistent `admin_audit_log` recording for `RunAdminOp` actions (with 180-day retention), `/audit` command, `adm:audit` callback view, `GET /api/admin/audit` endpoint, and Mini App `Журнал действий` tab.
- **Proactive traffic consumption alerts:** Notify users at 80% and 95% of their active traffic reset cycle with a quick `📊 Докупить трафик` action button, with an independent per-user **Traffic warnings** (`traffic_muted`) toggle in the bot `🔔 Уведомления` card and Mini App Settings.
- **Segmented broadcasts & live cancellation:** Added audience segments (`All`, `Active`, `Expiring ≤ 7 d.`, `Expired` with multi-profile priority), recipient count preview, and live stop controls (`adm:bc_seg:*`, `adm:bc_stop`, `GET /api/admin/broadcast/status`, `POST /api/admin/broadcast/cancel`) in both Telegram bot and Mini App.
- **Configurable pre-expiry reminders (`EXPIRY_DAYS`):** Support configuring pre-expiry reminder days via `EXPIRY_DAYS` environment variable and runtime Mini App Settings (`POST /api/admin/expiry-days`) with persisted override.
- **Telegram Stars refund & post-charge recovery:** Added `↩️ Вернуть Stars` (`stars_refund:<id>`, Telegram Bot API `refundStarPayment`, audited as `stars.refund`) and post-charge admin failure alerts with retry (`ok:<id>`) and refund buttons.
- **Background payment reconciler:** Added a 3-minute reconciliation loop (`RunPendingPaymentReconcile`) that automatically retries fulfillment for paid Platega orders (≤ 24 h) and charged Telegram Stars requests.
- **Health checks & container probing:** Added `Store.Ping`, `GET /healthz`, `--healthcheck` CLI probe (HTTP with read-only SQLite fallback), and Docker `healthcheck:` configuration in `docker-compose.yml`.
- **Interactive `install.sh` TUI & language switcher:** Added an arrow-key interactive control panel with live container status card, maintenance menu, live RU/EN language toggle (`T` / `REMNAWAKE_UI_LANG`), and automatic fallback to the classic numbered menu (`REMNAWAKE_CLASSIC_MENU=1`, `REMNAWAKE_NO_TTY=1`, or non-TTY).

### Changed

- **Scheduled backups as `.zip` archives:** Database backups are now packaged as `.zip` archives; `install.sh restore` now extracts `.zip` backups while validating the SQLite database header.
- **Installer (`install.sh`) alignment:** Added `.env` configuration and validation for `EXPIRY_DAYS`, `TRIAL_REQUIRE_APPROVAL`, `DB_BACKUP_ENABLED`, and `DB_BACKUP_INTERVAL_DAYS`, plus a `bot healthcheck` check in `install.sh doctor`; updated `README.md`, `README.ru.md`, `install_script_test.go`, and `scripts/install-smoke.sh`.
- **Database hygiene & graceful shutdown:** Added automatic expiration of stale `pending` payment requests (24 h for Platega/unpaid Stars, 7 d for P2P, never touching charged Stars), 90-day pruning of `sent_notifications`, and graceful shutdown draining (`SetShutdownContext`, cancellable broadcast worker, 10 s drain of background tasks and payment operations).
- **Mini App localization & stable API error codes:** Standardized stable API error codes across Mini App endpoints and completed UI/Action Center localization.
- **Remnawave API resiliency:** Added automatic retries (up to 3 attempts with backoff) for transient `GET` failures (`429`, `502`, `503`, `504`, network errors) without retrying mutations or `401`/`404`.

### Security

- **HTTP security headers:** Added `Content-Security-Policy`, `X-Content-Type-Options: nosniff`, `Referrer-Policy`, and `Permissions-Policy` to webapp responses (omitting `X-Frame-Options` to keep Telegram Web Mini App framing working).
- **Token-bucket rate limiting:** Added per-IP/user rate limiting (`internal/webapp/ratelimit.go`) returning HTTP `429` (`rate_limited`) on `POST /platega/callback` (30/min, burst 10) and sensitive user endpoints (`/api/register`, `/api/gift/redeem`, `/api/receipt`, `/api/trial`, `/api/platega/check`: 12/min, burst 5).

### Fixed

- Confirmed subscription downgrades now reset current Remnawave traffic usage to zero after applying the new plan limits, while preserving active traffic-extension allowances.
- Traffic-extension purchases no longer hide the latest subscription purchase during plan-change detection.
- Bot and Mini App downgrade confirmations now disclose the immediate limit change and traffic reset before payment.
- Mini App tariff changes now use visible in-page Continue and Cancel controls instead of a native confirmation dialog that could leave the Pay button unresponsive.
- Serialized payment request confirmation (`confirmPaymentRequest`) to prevent concurrent double-fulfillment and refreshed live `ExpireAt` from Remnawave before computing extensions.
- Invalidated `panelUserCache` on panel-mutating admin/payment operations so follow-up views reflect updated user state immediately.
- Added panic recovery (`defer recover()`) in `dispatchUpdates` so an unhandled update panic does not crash the bot process.
- Configured SQLite with `SetMaxOpenConns(1)`, `PRAGMA synchronous=NORMAL`, and `PRAGMA temp_store=MEMORY` to prevent `SQLITE_BUSY` contention.
- Returned HTTP `502` on transient Platega webhook processing errors so Platega retries delivery instead of dropping paid callbacks.

### Build

- Added `.dockerignore` to keep local secrets, caches, databases, and build artifacts out of Docker build contexts.
- Enabled race detector (`go test -race ./...`) in `.github/workflows/ci.yml`.
