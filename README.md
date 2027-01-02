<p align="center">
  <img src="docs/img/slogan.png" alt="闲鱼智控" width="540" />
</p>

# 闲鱼智控 (Xianyu Smart Control)

A self-hosted Xianyu multi-account management, messaging, AI sales/procurement, automated-delivery, and resale operations system built with Go and React.

![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)
![React](https://img.shields.io/badge/React-19-61DAFB?logo=react&logoColor=black)
![PostgreSQL](https://img.shields.io/badge/PostgreSQL-17-4169E1?logo=postgresql&logoColor=white)
[![Release](https://github.com/chenlei-gh/Ydisks-chen/actions/workflows/release.yml/badge.svg)](https://github.com/chenlei-gh/Ydisks-chen/actions/workflows/release.yml)

English documentation · [Online Manual](https://xianyu.ydisks.com/manual/en/) · [中文 README](README.zh-CN.md) · [English Wiki](docs/wiki/Home.md) ·
[中文 Wiki](docs/wiki/Home.zh-CN.md) · [Contributing](CONTRIBUTING.md) ·
[Security policy](SECURITY.md) · [Code of Conduct](CODE_OF_CONDUCT.md) · [License](#license)

The [English Wiki](docs/wiki/Home.md) is the default operational guide. The [Chinese Wiki](docs/wiki/Home.zh-CN.md)
is available for the primary Chinese-speaking Xianyu community.

> [!IMPORTANT]
> This project is for personal technical learning and research only. It has no official authorization from Xianyu
> or Alibaba.
>
> This is an unofficial community tool and has no affiliation, partnership, or authorization relationship with Xianyu,
> Alibaba Group, or their affiliates.
>
> Use it only in compliance with applicable law, platform rules, and the scope of your account authorization. Users
> are solely responsible for all consequences of using this code; the author assumes no responsibility.
>
> If the platform requests that this project be taken down, it may be deleted or archived at any time.
>
> Do not restart the program frequently while accounts are logged in. Every restart requests login credentials from
> Xianyu, and repeated requests may trigger risk controls.

## Overview

**闲鱼智控** (formerly Ydisks Xianyu Helper) is a self-hosted operations console for Xianyu sellers and small resale teams. Built around a Go
backend, a React 19 / Vite console, and Playwright/Chromium integration, it combines multi-account runtimes, instant
messaging, proactive buyer-side outreach, AI sales and procurement assistants, orders, products, card inventory,
delivery templates, automation rules, resale intelligence, recovery reconciliation, runtime logs, and exception
notifications in a single deployment.

The Go client handles QR login, Cookie renewal, paced MTOP calls, and the WebSocket messaging path. Chromium is used
for browser-dependent capabilities such as browser fingerprints, token CAPTCHA handling, and built-in proactive
session creation.

### Use cases

- Unified online status, messaging, and recovery reconciliation across multiple Xianyu accounts
- Automated delivery of digital goods, redemption codes, links, images, and API-backed payloads (including the optional `cmd/netdisk-mcp-bridge` helper)
- Paid delivery, staged bargain free shipping, review gifts, overdue review reminders, and unpaid-order price changes
- Proactive outreach to Xianyu sellers with risk circuit breakers, per-account buyer-role isolation, and an independent buyer-side AI procurement assistant
- Controlled AI customer service (`standard` and `smart_sales` strategies) with bargain-round inheritance, promise guards, and mobile-app manual-takeover detection
- Product and order synchronization, list-based single- or multi-variant detection and publishing, CSV/XLSX/TSV bulk listing with optional ZIP images, and resale operations workflows

## Features

| Module | Capabilities |
| --- | --- |
| Account management | Multi-account start/stop, QR login, profile refresh, online status, login audit, notes, and independent auto free-shipping switches. |
| Credential renewal | Scheduled Cookie/token renewal, WebSocket credential updates, cooldowns, failure disabling, and risk-control circuit breakers. |
| Instant messaging | Account-isolated chat, history, Xianyu emoji, text/images, official system-message recognition, keyword replies (multiple expressions, contains/regex, multi-product scope), default replies, and one-reply limits. |
| Proactive outreach | Start chats with sellers from the Chat page ("主动开聊" modal) or `POST /api/v1/chat/proactive` using the built-in Playwright browser session creator (reusing logged-in account Cookies in isolated contexts) or an optional loopback HTTP creator (`tools/proactive-session-creator`). Includes exact "聊一聊" button matching with order-page fast-fail, `detail_busy` browser fallback for `seller_id` extraction, WebSocket frame `chat_id` extraction, `@goofish` ID normalization, self-item guards, `account_role=buyer` + manual-mode persistence, graded RGV587/24h `blocked_risk` circuit breakers returning remaining cooldown seconds, and admin reset via `POST /api/v1/admin/chat/proactive/blocks/{account_id}/reset`. |
| Seller AI & `smart_sales` | OpenAI-compatible APIs, model discovery, end-to-end connection testing, Bargaining Only / Full Service / `smart_sales` strategies, follow-up price-change intent detection, `last_our_offer` inheritance across rounds, unified fixed-price and disabled-auto-price-adjust behavior, `promise_guard` checks, and mobile-app manual reply context (plus optional automatic takeover via `SELLER_MOBILE_TAKEOVER_ENABLED`, default off). |
| Buyer AI assistant | Independent buyer-side AI procurement assistant isolated from seller auto-reply rules, respecting `account_role=buyer` and mobile-app manual takeover. |
| Automation center | Unpaid-order price changes, paid delivery, staged bargain free shipping, review gifts, review reminders, checkpoint recovery, manual-intervention notifications, and idempotency guards. |
| Reconnect & wake recovery | WebSocket heartbeat wall-clock jump detection (preventing zombie connections after host sleep), asynchronous recovery coordinator, missed-message backfill, single-page order incremental reconciliation, idempotent reply ledger, and persisted progress (`00084_recovery_state.sql` across SQLite/MySQL/PostgreSQL). |
| Runtime logs & recovery UI | Live runtime log stream with level/source/keyword filters, pause/clear/auto-scroll, plus a **Recovery & Reconciliation** tab backed by `/api/v1/recovery/**` showing per-account progress, ledger statistics, manual scan triggers, and non-terminal manual resolution (`mark_sent` / `mark_skipped` / `allow_retry`). |
| Account tasks | Event-driven automatic reviews based on locally recorded buyer-confirmed-receipt events, daily product refresh, manual triggers, execution history, and idempotency protection. |
| Card inventory & templates | Text, batch cards, images, and API delivery (with optional `cmd/netdisk-mcp-bridge` SSE/extraction-code bridge); ordered multi-message delivery templates with order, buyer, card, and custom variables. |
| Product management | Synchronization, manual association, list-card `isSKU`-based single- or multi-variant detection (missing or `false` means single-variant), publishing, image ordering, category lookup, and bulk listing. |
| Orders | Synchronization, editing, platform delivery, card resending, shipment confirmation, and exception handling. |
| Resale operations | Market monitoring and denoised calibration, multimodal inspection, shipping-label OCR, candidate sourcing, draft publishing, automated sale reconciliation, stale-inventory price advice and managed price drops, daily operating briefs, AI tiered routing and budget breakers, legacy-item onboarding, and sell-readiness checks. |
| Resource library | Reusable image assets and knowledge-base resources used by publishing, templates, and AI assistance. |
| Notifications | Bark, DingTalk, Feishu, WeCom, Telegram, email, and custom Webhooks, including dedicated `needs_review` manual-intervention alerts. |
| Storage, API & security | SQLite/MySQL/PostgreSQL with embedded Goose migrations, `api/openapi.yaml` single-source contract for `/api/v1/**`, generated read-only TypeScript types, AES-256-GCM encryption for sensitive fields, log redaction, and outbound-address validation. |

## Architecture

```mermaid
flowchart LR
    UI["React 19 Console (app -> features -> shared)"] --> API["Go / chi /api/v1 + OpenAPI"]
    API --> App["internal/application (use cases & UoW)"]
    App --> Store["internal/db (SQLite / MySQL / PostgreSQL)"]
    App --> Adapter["internal/adapter (wiring & coordinators)"]
    Adapter --> Manager["internal/account (supervisor)"]
    Manager --> Engine["internal/engine (runtime, AI, ledger)"]
    Engine --> WS["internal/xianyu/ws (heartbeat & frames)"]
    Engine --> MTOP["internal/xianyu/mtop (paced client)"]
    Adapter --> Recovery["Recovery Coordinator (backfill & reconcile)"]
    Adapter --> Automation["internal/automation (delivery & scheduler)"]
    Automation --> Notify["internal/notify (channels)"]
    Adapter -. "browser / proactive session" .-> Chromium["internal/browser (Playwright / Chromium)"]
    Adapter -. "optional HTTP creator" .-> Creator["tools/proactive-session-creator"]
```

Core directories:

- `api/openapi.yaml`: authoritative HTTP contract source for `/api/v1/**` and `/health` (generates `frontend/shared/api-contract/generated/schema.ts`)
- `cmd/`: `server`, `browser-install`, `tray`, `init-admin`, `dbverify`, `dbseed`, `netdisk-mcp-bridge`, and `spike`
- `internal/composition`: the single production composition root
- `internal/application`: use-case orchestration, ownership checks, transactions, and compensation (including `chat`, `orders`, `recovery`, and resale flows)
- `internal/adapter`: wiring layer implementing engine, automation, recovery coordinator, and proactive session-creator adapters
- `internal/xianyu`: login protocol, Cookies, paced MTOP client (`mtop/pacer.go`), WebSocket client and suspend detection (`ws/suspend.go`), and message decoding
- `internal/engine`: per-account lifecycle, message handling, `smart_sales` & `promise_guard`, buyer/seller isolation, outgoing message coordination, and reply ledger
- `internal/automation`: paid delivery, bargain free shipping, review gifts, reminders, scheduler, and checkpoint recovery
- `internal/browser`: Playwright/Chromium automation, browser fingerprints, proactive session creation (`proactive_session.go`), and production-frozen slider CAPTCHA handling
- `internal/db`: multi-dialect repositories, AES-256-GCM encryption at rest, recovery state/admin queries, and embedded Goose migrations
- `internal/server`: chi HTTP/SPA transport, authentication, `/api/v1/**` handlers, and embedded frontend build (`internal/webui/static/`)
- `internal/chat`, `internal/reconciliation`, `internal/orderspec`, `internal/money`, `internal/deliverytemplate`, `internal/keywordmatch`, `internal/logging`, `internal/logsafe`, `internal/netguard`, `internal/auth`, `internal/httpapi`, `internal/uploadroot`, `internal/version`: focused domain and infrastructure packages
- `frontend/app/features/`: `accounts`, `cards`, `chat`, `dashboard`, `delivery-templates`, `items`, `library`, `logs` (includes Recovery & Reconciliation), `notifications`, `orders`, `readiness`, `resale`, `rules`, `sales`, `session`, `settings`, `system`
- `tools/`: `architecturecheck`, `apicheck`, `commentlint`, `docscheck`, `migrationcheck`, `smoke`, `release`, `iconconv`, and optional `proactive-session-creator`

## Key operational & protocol rules

The repository enforces several strict invariants documented in `AGENTS.md` and `docs/`:

- **Low-frequency MTOP pacing**: All outbound MTOP calls pass through `internal/xianyu/mtop/pacer.go` (per-account spacing >= 2s plus jitter; background batch tasks >= 5s). Risk-control errors (`RGV587`), session expiration, or exhausted tokens abort the current batch immediately.
- **Staged bargain & delivery order**: WebSocket system messages drive state transitions. Automatic free shipping runs only at "bargain pending" when enabled; delivery runs only after "bargain succeeded, pending ship"; shipment confirmation runs only after delivery succeeds. Fallback tasks never invoke free shipping or jump ahead of WebSocket stages.
- **Empty `cardList` compatibility**: A successful product-list response that omits `cardList` means no items are on sale and is handled as an empty list, not an error.
- **Frozen slider CAPTCHA logic**: The slider CAPTCHA implementation and tests listed in `docs/slider-captcha-frozen-spec.md` are production-frozen unless explicitly authorized.
- **Sensitive-data boundaries**: Logs, runtime recovery views, notifications, API errors, and tests must never expose plaintext Cookies, Tokens, passwords, or private message bodies.

## Screenshots

![Account management](docs/img/preview_account.png)

![Instant messaging](docs/img/preview_im.png)

![Automation](docs/img/preview_auto.png)

## Quick start

### Docker Compose (recommended)

Docker Compose supports Linux x86_64, Linux ARM64, and Apple Silicon. Docker Engine or Docker Desktop and Docker
Compose v2 are required.

~~~bash
git clone https://github.com/chenlei-gh/Ydisks-chen.git
cd Ydisks-chen
cp .env.example .env
~~~

Set at least `POSTGRES_DB`, `POSTGRES_USER`, `POSTGRES_PASSWORD`, `DATABASE_URL`, `XIANYU_DATA_KEY`, and
`XIANYU_ADMIN_PASSWORD` in `.env`:

~~~dotenv
POSTGRES_DB=xianyu
POSTGRES_USER=xianyu
POSTGRES_PASSWORD=replace-with-a-strong-password
DATABASE_URL=postgres://xianyu:url-encoded-password@postgres:5432/xianyu?sslmode=disable
XIANYU_DATA_KEY=replace-with-a-long-lived-random-key
XIANYU_ADMIN_PASSWORD=replace-with-an-admin-password
~~~

Generate random values with:

~~~bash
openssl rand -hex 24
openssl rand -base64 48
~~~

Start the application and PostgreSQL:

~~~bash
docker compose up -d
~~~

Open `http://localhost:59188` and sign in as `admin` with the configured administrator password. The Compose file uses
persistent PostgreSQL, application-data, and browser-data volumes. Back up the database and `.env` before upgrading.

### Run from source

Requirements: **Go 1.26.4+**, **Node.js 24+** with npm, Chromium system dependencies, and optionally SQLite.

~~~bash
git clone https://github.com/chenlei-gh/Ydisks-chen.git
cd Ydisks-chen
npm --prefix frontend ci
npm --prefix frontend run build
go run ./cmd/server -db data/xianyu_data.db -addr 127.0.0.1:59188
~~~

When the database has no administrator, the first visit shows the initialization form. For headless or operational
environments:

~~~bash
go run ./cmd/server -init-admin -db data/xianyu_data.db -admin-password 'replace-with-a-strong-password'
~~~

The frontend is embedded at build time through Go `go:embed`. Restart the Go service after rebuilding it.

### Desktop packages

Desktop packages contain `xianyu-server` (backend + bundled Chromium/Playwright runtime) and `xianyu-tray` (Windows
tray or macOS menu bar). Users do not need to download a separate browser.

| Platform | Service | Controller | Data and logs |
| --- | --- | --- | --- |
| Windows | `YdisksXianyuHelper` Windows Service | `xianyu-tray.exe` | `C:\ProgramData\YdisksXianyuHelper` |
| macOS | `com.ydisks.xianyu-helper.server` LaunchAgent | `Ydisks闲鱼助手.app` menu-bar program | `~/Library/Application Support/YdisksXianyuHelper` and `~/Library/Logs/YdisksXianyuHelper` |
| Linux | `ydisks-xianyu-helper.service` systemd unit | No desktop tray | `/var/lib/ydisks-xianyu-helper` and `/var/log/ydisks-xianyu-helper` |

Local macOS arm64 packaging:

~~~bash
npm ci --prefix frontend
npm run build --prefix frontend
mkdir -p dist/macos/arm64
go build -trimpath -ldflags='-s -w' -o dist/macos/arm64/xianyu-server ./cmd/server
go build -trimpath -ldflags='-s -w' -o dist/macos/arm64/browser-install ./cmd/browser-install
go build -trimpath -ldflags='-s -w' -o dist/macos/arm64/xianyu-tray ./cmd/tray
packaging/macos/build-pkg.sh 0.0.0-local "$PWD/dist/macos" arm64
~~~

Use `amd64` for Intel macOS. Without a signing identity, the output is an unsigned `.pkg`. Formal releases build all
native architectures (Windows, macOS arm64/amd64, Linux amd64/arm64), verify Chromium launch and `/health`, wait for
`production-release` approval, and publish packages, `SHA256SUMS`, Docker manifests, and a GitHub Release.

## First use

1. Sign in as administrator at `http://127.0.0.1:59188`.
2. In **Account Management**, scan the QR code with the Xianyu app and complete any official verification flow.
3. Wait until the account is online, then synchronize products and orders.
4. Create delivery content in **Card Inventory** (or configure `cmd/netdisk-mcp-bridge` for API-backed netdisk delivery).
5. Configure **Automation**, **Delivery Templates**, **Reply Rules**, and **AI Settings** (including `smart_sales` or buyer-assistant policies where applicable).
6. Use **Chat** to inspect history, send messages, or run proactive seller outreach.
7. Use **Runtime Logs -> Recovery & Reconciliation** to monitor WebSocket health, backfill progress, trigger manual recovery scans, and resolve `needs_review` / `uncertain` / `failed` ledger entries.
8. Configure notification channels (including manual-intervention alerts) and account tasks as needed.

The Go client currently supports QR login only. Do not share Cookies, passwords, QR codes, or verification URLs.

## Configuration

Database connection precedence:

~~~text
DATABASE_URL > -db-url > -db
~~~

### Core environment variables

| Variable | Default | Description |
| --- | --- | --- |
| `DATABASE_URL` | Empty | SQLite, MySQL, or PostgreSQL connection URL. |
| `XIANYU_DATA_KEY` | Empty | Long-lived encryption key for Cookies, passwords, tokens, AI, SMTP, and notification credentials. |
| `XIANYU_ADMIN_PASSWORD` | Empty | Docker Compose non-interactive administrator initialization. |
| `XIANYU_UPLOAD_DIR` | `data/uploads` | Bulk-listing uploads and temporary resources. |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn`, or `error`. |
| `LOG_FORMAT` | `text` | `text` or `json`. |
| `TZ` | System timezone; `Asia/Shanghai` in Docker | Container and log timezone. |

### Browser & CAPTCHA environment variables

| Variable | Default | Description |
| --- | --- | --- |
| `BROWSER_HEADLESS` | Per-account; `true` in Docker | Force headless Chromium on or off. |
| `PLAYWRIGHT_DRIVER_PATH` | Auto-discovered | Playwright driver directory. |
| `PLAYWRIGHT_BROWSERS_PATH` | Auto-discovered; `/ms-playwright` in Docker | Chromium runtime directory. |
| `PLAYWRIGHT_NODEJS_PATH` | Auto-discovered | Node.js executable used by Playwright. |
| `PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH` | Auto-discovered | External Chromium executable when required. |
| `PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD` | `false` in source; `true` in Docker | Skip browser download. |
| `PLAYWRIGHT_BROWSER_INSTALLER` | Auto-discovered | Optional path to the `browser-install` helper binary. |
| `CAPTCHA_BROWSER_PROXY` | Empty | Credential-free `http(s)`, `socks4`, or `socks5` proxy for token CAPTCHA Chromium. |
| `CAPTCHA_IGNORE_CERT_ERRORS` | `false` | Use `true` only in a controlled TLS-inspection environment. |

### Proactive outreach & recovery environment variables

| Variable | Default | Description |
| --- | --- | --- |
| `PROACTIVE_BROWSER_CREATOR_ENABLED` | `true` | Enable the built-in Playwright `SessionCreator` when `PROACTIVE_SESSION_CREATOR_URL` is not set. |
| `PROACTIVE_BROWSER_TIMEOUT_SECONDS` | `40` | Total timeout budget for built-in proactive session creation (valid range: `1`–`90` seconds). |
| `PROACTIVE_SESSION_CREATOR_URL` | Empty | Optional loopback-only (`127.0.0.1` / `localhost`) HTTP URL for `tools/proactive-session-creator`. |
| `PROACTIVE_SESSION_CREATOR_API_KEY` | Empty | Optional Bearer API Key sent to the external HTTP session creator. |
| `SELLER_MOBILE_TAKEOVER_ENABLED` | `false` | When explicitly set to `1`/`true`/`yes`/`on`, seller-side manual mobile-app replies automatically switch the conversation to manual takeover. |
| `RECONNECT_BACKFILL_ENABLED` | `true` | Master switch for WebSocket reconnect / wake-up recovery coordinator. |
| `RECONNECT_BACKFILL_MESSAGE_ENABLED` | `true` | Enable missed-message backfill scanning after WS registration. |
| `RECONNECT_BACKFILL_ORDER_ENABLED` | `true` | Enable single-page order incremental reconciliation after WS registration. |
| `RECONNECT_BACKFILL_WINDOW_MINUTES` | `30` | Auto-reply age limit in minutes. Discovery can look back to the previous checkpoint plus 5 minutes, capped at 12 hours or the configured limit if longer. Older candidates are for manual review only. Per-scan limits still apply. |
| `RECONNECT_BACKFILL_ORDER_WINDOW_HOURS` | `24` | Reference lookback window in hours for order reconciliation. |
| `RECONNECT_BACKFILL_COOLDOWN_SECONDS` | `120` | Minimum cooldown in seconds between two recovery scans for the same account. |
| `RECONNECT_BACKFILL_SETTLE_SECONDS` | `5` | Wait period in seconds after WS registration before scanning so live pushed messages land first. |
| `XIANYU_PENDING_SHIP_CATCHUP` | Enabled | Set to `0` to stop pending-shipment catch-up and checkpoint-resume scans. |
| `XIANYU_CONTINUE_AFTER_UNCERTAIN` | Enabled | Set to `0` to keep the circuit breaker closed after an uncertain message action. |

Docker Compose also supports `COMPOSE_PROJECT_NAME`, `POSTGRES_IMAGE`, `POSTGRES_DB`, `POSTGRES_USER`,
`POSTGRES_PASSWORD`, `XIANYU_IMAGE`, `XIANYU_BIND_ADDRESS`, and `XIANYU_HTTP_PORT`. Pin `XIANYU_IMAGE` to a release
or SHA tag in production.

Main CLI flags: `-db`, `-db-url`, `-addr`, `-web`, `-workdir`, `-playwright-runtime-root`, `-playwright-driver-dir`,
`-playwright-browser-dir`, `-data-key-file`, `-secure`, `-no-browser`, `-log-level`, `-log-format`, `-v`,
`-init-admin`, `-ensure-admin`, `-admin-email`, `-admin-password`, `-service`, and `-version`. See the
[Deployment and Database Wiki](docs/wiki/Deployment-and-Database.md) for detailed tables and examples.

## Optional companion tools

- **`cmd/netdisk-mcp-bridge`**: Optional MCP/SSE bridge with extraction-code handling for API-backed netdisk delivery cards. See [`cmd/netdisk-mcp-bridge/README.md`](cmd/netdisk-mcp-bridge/README.md).
- **`tools/proactive-session-creator`**: Optional standalone loopback HTTP browser service (`127.0.0.1:59191`) for proactive session creation if you prefer isolating browser profiles from the main server. See [`tools/proactive-session-creator/README.md`](tools/proactive-session-creator/README.md).

## Docker operations

The default multi-architecture GHCR image is configured in `compose.yml`; override it with `XIANYU_IMAGE` if needed.

~~~bash
docker compose up -d
docker compose ps
curl -fsS http://127.0.0.1:59188/health
docker compose logs --tail=200 app
~~~

Update after backing up:

~~~bash
docker compose pull app
docker compose up -d
docker compose logs --tail=100 app
~~~

PostgreSQL backup:

~~~bash
set -a
. ./.env
set +a
docker compose exec -T postgres pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" \
  > "xianyu-$(date +%Y%m%d-%H%M%S).sql"
~~~

`docker compose down` retains volumes; avoid `down -v` in production. Use Caddy, Nginx, Traefik, or a cloud load
balancer for HTTPS and enable `-secure`.

## Development

Local dev servers:

~~~bash
go run ./cmd/server -db data/xianyu_data.db -addr :59188
npm --prefix frontend ci
npm --prefix frontend run dev   # http://localhost:3000 -> proxies to :59188
make frontend                   # rebuild into internal/webui/static/
make build                      # build ./cmd/server
~~~

Quality gates and checks (from `Makefile`):

~~~bash
make fmt               # go fmt ./...
make architecture      # tools/architecturecheck
make api-generate      # regenerate frontend/shared/api-contract/generated/schema.ts from api/openapi.yaml
make api-check         # OpenAPI drift, route parity, and contract scenario tests
make docs-check        # tools/docscheck (validates docs/wiki against code facts)
make migration-check   # tools/migrationcheck (SQLite / MySQL / PostgreSQL parity)
make comments          # Go and TS/TSX semantic Chinese comment check
make vet               # go vet ./...
make lint              # golangci-lint run ./...
make test              # go test ./...
make test-server-race  # server lifecycle & credential concurrency -race subset
make test-multidb      # strict SQLite/MySQL/PostgreSQL test (requires TEST_MYSQL_URL and TEST_POSTGRES_URL)
make smoke             # real binary health, init, login, core list, SPA, and graceful shutdown
make cover             # Go statement coverage
make cover-browser     # Chromium integration coverage (RUN_BROWSER_INTEGRATION=1)
make cover-frontend    # React/Vite V8 coverage
make check             # fmt + architecture + api-check + docs-check + migration-check + vet + lint + test + comments

npm --prefix frontend run typecheck
npm --prefix frontend test
npm --prefix frontend run build
./scripts/docker-full-test.sh
~~~

Use Node.js 24 when running `vitest` (`jsdom` dependencies require modern `require(esm)` support). Always use local
fixtures, `httptest`, mock accounts, and local browser pages in tests — never real credentials.

## Troubleshooting

### Administrator initialization

Open the management page after starting the service. If no administrator exists, set and confirm a password of at
least eight characters. Docker Compose requires a non-empty `XIANYU_ADMIN_PASSWORD`. Headless or password-reset
environments can use:

~~~bash
go run ./cmd/server -init-admin -db data/xianyu_data.db -admin-password 'new-password'
~~~

### PostgreSQL connection

Confirm that `POSTGRES_DB`, `POSTGRES_USER`, `POSTGRES_PASSWORD`, and `DATABASE_URL` match. The Compose hostname is
`postgres`, not `localhost`. URL-encode special password characters (`@`, `:`, `/`, `#`).

### Chromium or Playwright

Prefer the project image or standalone desktop package, which bundle the matching driver and Chromium runtime. Source
runs need access to download the driver and browser, or set `PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH` and
`PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1`. Containers need sufficient shared memory and a writable `browser_data` volume.

### Offline accounts, proactive circuit breakers, or security verification

Check Account Management status, renewal logs, and **Runtime Logs -> Recovery & Reconciliation**. Complete official
verification in the Xianyu app. Transient `RGV587` throttling triggers a short cooldown (and falls back to reading
`seller_id` in the built-in browser when `seller_id` is omitted), whereas real verification or session failures trigger
a persisted 24-hour `blocked_risk` circuit breaker on proactive outreach (responses include the remaining cooldown
seconds until automatic expiry; administrators can also clear it early via `POST /api/v1/admin/chat/proactive/blocks/{account_id}/reset`
or the Chat modal button). Do not run one account simultaneously in multiple instances.

### Lost `XIANYU_DATA_KEY`

Encrypted credentials cannot be decrypted without the original key. Restore the key from backup; if unrecoverable,
log in again and re-enter protected secrets.

## Security recommendations

- Expose the management console only through HTTPS and restrict trusted source IPs.
- Use separate strong credentials for administrator, database, GHCR, AI, SMTP, and notification services.
- Keep `XIANYU_DATA_KEY` fixed and back it up offline alongside database backups.
- Never commit `.env`, database files, Cookies, QR codes, logs, browser profiles, API keys, or Webhook tokens.
- Pin version or SHA image tags in production and test database restoration.
- Report vulnerabilities privately through [SECURITY.md](SECURITY.md).

## Contributing

Read [CONTRIBUTING.md](CONTRIBUTING.md) before opening an Issue or Pull Request. Chinese is the primary community
language, and English contributions are welcome. Follow the [Code of Conduct](CODE_OF_CONDUCT.md) and `AGENTS.md`.

Before submitting, run `make check` and frontend tests (including `api:check` and `typecheck` when contracts or UI
change), keep all new code commented in Chinese per `docs/architecture/comment-standard.md`, and remove any real
account, Cookie, order, card, key, or local-path data.

## License

Licensed under the [Apache License 2.0](LICENSE). Preserve [NOTICE](NOTICE) and all applicable license notices when
distributing original or derivative works, and clearly mark modified files.

## Disclaimer

This project provides technical research and self-hosted management capabilities. It does not guarantee compatibility
with future Xianyu changes, account risk-control decisions, business continuity, or data integrity. Users are solely
responsible for legal compliance, platform compliance, account authorization, backups, account restrictions,
transaction disputes, data loss, and all other consequences. Do not use it for spam, fraud, unauthorized access,
bypassing platform restrictions, or illegal activity.
