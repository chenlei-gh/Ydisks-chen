# Resale Workbench & Models

[中文](转卖工作台.zh-CN) | English

This page covers the Daily Brief page in the resale workbench and the four advanced statistical models (James-Stein category concession, MVT marginal-value stop-loss, fractional Kelly capital control, and BOCPD market change-point detection). All of them read only from the local database: they never change prices, delist items, clear market samples, or trigger any MTOP platform request. For operations, backup, and recovery see [Resale Operations, Backup & Recovery](Resale-Operations).

## Page entry and menu location

Daily Brief sits in the resale section of the sidebar at `/app/resale-daily-brief`. The page has two panels: the daily brief panel (settings, run history, preview, manual send) and the advanced models panel (the 30-order gate progress, three statistical models, and the BOCPD query). Opening the page only reads settings, run history, and the advanced-models snapshot; it never previews, sends, or queries BOCPD automatically. Preview, send, and BOCPD all require a button click.

## Daily brief metrics

### Time windows

All windows are computed in UTC+8 (China Standard Time) regardless of the server `TZ`.

- The yesterday window is the half-open range from yesterday 00:00 to today 00:00; the statistics day `stat_date` is yesterday's date.
- The 7-day window covers the last 7 complete calendar days and excludes the unfinished portion of today.

### Amount fields

| Field | Meaning |
| --- | --- |
| `gross` | Gross profit = sale amount − purchase price − inbound shipping − outbound shipping; may be negative. |
| `platform_fee` | Platform service fee computed per sale from the fee rate in cost settings. |
| `expected_return_loss` | Expected return loss computed from the expected return rate in cost settings. |
| `estimated_net` | Estimated net = gross − platform fee − expected return loss. |
| `window_return_loss` | Actual return loss that occurred inside the window, taken from the returns ledger. |
| `actual_net` | Actual net = gross − platform fee − actual return loss inside the window. |

The actual net never adds the expected return loss on top; the two measures are independent and must not be mixed. Sales without a linked purchase record count toward gross with a purchase price of 0 and are also reported in `unknown_cost_sales` for manual review. Sales flagged as returned are excluded from the sale count and reported in `returned_sale_count`.

### Pressure, to-dos, and accounts

- Pressure hints are enabled only when the pressure-days threshold in cost settings is greater than 0, and an item must have been listed for strictly more whole days than the threshold; exactly the threshold does not count.
- The reconcile count comes from ledger records in `pending` state; the brief also counts automation runs in `needs_review` and `dead_letter`.
- The intent conversation count is only the number of distinct conversations with a non-empty intent tag inside the yesterday window, provided as a reference. The system does not persist floor prices or high-intent scores, so it never outputs a list of floor-price high-intent buyers.
- Account online state comes from the runtime status port; when the port is not wired or the read fails, the brief states explicitly that online counts were not included. Real-time offline alerts still use the `account_offline` event; the brief does not replace them.

### AI commentary and limits

- The model is called only when AI is enabled (scheduled and manual sends enable it by default; preview can opt in), at most once per brief. A failure falls back to deterministic rule-based commentary and does not mark the brief itself as failed.
- The prompt sent to the model contains only aggregated numeric summaries; it never contains product titles, purchase or order IDs, buyer identifiers, chat text, Cookies, or secrets.
- Returned text that is empty, longer than 400 characters, or contains `http://`, `https://`, `www.`, `微信`, `vx`, or `qq` is rejected by the compliance check and the rule-based commentary is used instead.
- Pre-request rejections and soft intercepts from the AI budget are not persisted separately, so the AI failure count in the brief reflects model call failures only, not budget intercepts; resale AI budget circuit breaking is active according to user settings (all four default limits are `0`, meaning unlimited). Budget rejections happen before the model HTTP request is sent, consume no tokens, and are not written to the `resale_ai_usage_records` model usage ledger, so brief readers see rule-based fallback commentary rather than a budget error.
- Resale AI budget limits are stored in the existing `user_settings` table and can be written as non-negative integer strings via `PUT /api/v1/settings/user/{key}` (`0`, a missing key, or an empty string means unlimited for that dimension):

| Budget setting key | Scope and unit | Default |
| --- | --- | --- |
| `resale_ai_max_calls_per_session` | Maximum model calls per user session; the same intake shares one session counter when vision parsing falls back to text-only parsing | `0` (unlimited) |
| `resale_ai_max_calls_per_request` | Maximum model calls per request identifier; each model invocation uses its own request identifier | `0` (unlimited) |
| `resale_ai_max_duration_ms_per_session` | Maximum cumulative model call duration per user session, in milliseconds | `0` (unlimited) |
| `resale_ai_max_duration_ms_per_request` | Maximum cumulative model call duration per request identifier, in milliseconds | `0` (unlimited) |

- Invalid values (negative numbers, decimals, non-numeric text, or integer overflow) are treated as `0` and only log the key name without echoing the raw value; failure to read user settings fails closed and falls back to rule-based commentary. Idle budget counter rows older than 30 days with no in-flight reservation are pruned by the existing 24-hour audit sweep without extra platform calls.

## Settings and scheduling

| Setting key | Description |
| --- | --- |
| `resale_daily_brief_enabled` | Enabled only when the value is `"true"`; off by default. |
| `resale_daily_brief_time` | Daily send time in UTC+8, format `HH:MM`, default `09:00`; an invalid legacy value falls back to `09:00`. |

- The scheduler scans every minute and once immediately at startup so that a missed time is caught up; one scan handles at most 50 enabled users, and a single user's generation times out after 45 seconds.
- The scheduled `run_key` is `daily:` plus the date (for example `daily:2026-12-31`); a manual send uses `manual:` plus 32 random hex characters; a preview is not persisted and its `run_key` is fixed to `preview`.
- Scheduled runs try at most 3 times per user per day, with at least 600 seconds between retries or lease takeovers; a run that succeeded today is never re-run.
- Manual sends are not limited by the 3-per-day cap but share a single-instance mutex with preview and scheduled runs; a conflict returns HTTP 409.
- The brief is persisted as `succeeded` before the notification is submitted. A notification failure never changes the brief to failed.
- `notified` and `channel_count` have queue-acceptance semantics: `notified=true` as soon as more than 0 channels were successfully submitted to the notification queue; it does not mean the push was read or finally delivered by a third-party platform.
- The notification event type is `resale_daily_brief` (shown as "转卖每日简报" in the UI). It is delivered only to the user's own enabled channels that subscribe to it; it does not depend on account bindings and is not switched on automatically with transaction notifications. See [Notification Events](Notification-Events).

### Run status and failure kinds

| Field | Values |
| --- | --- |
| `status` | `running`, `succeeded`, `failed`; preview uses the transient value `preview`. |
| `trigger_source` | `scheduled`, `manual`, `preview`. |
| `text_source` | `ai` or `rule`. |
| `error_kind` | `store_error`, `ai_timeout`, `timeout`, `canceled`, `render_error`. `ai_timeout` is registered only for closed-set completeness; an AI failure falls back to rule-based commentary and never fails the whole brief. |

The "manual intervention required" notification and the brief notification do not replace each other: the former targets a single automation run that needs attention, the latter is a daily summary.

## API endpoints

All amount fields are yuan strings with two decimals; time fields are Unix seconds without the `_unix` suffix.

| Method | Path | Description |
| --- | --- | --- |
| GET | `/api/v1/resale/daily-brief/settings` | Read brief settings. |
| PUT | `/api/v1/resale/daily-brief/settings` | Save brief settings; both `enabled` and `time` are required. |
| GET | `/api/v1/resale/daily-brief/runs` | Run history; `limit` is 1 to 50, default 20. |
| POST | `/api/v1/resale/daily-brief/preview` | Preview the brief with optional `use_ai`; nothing is persisted or sent. |
| POST | `/api/v1/resale/daily-brief/send` | Send manually; persists and submits the notification. |
| GET | `/api/v1/resale/advanced-models/snapshot` | Advanced models snapshot. |
| GET | `/api/v1/resale/advanced-models/bocpd` | BOCPD change-point observation; `keyword` is required and `min_drop_bps` is 500 to 5000, default 1500. |

## Advanced statistical models

### Shared 30-order gate

James-Stein, MVT, and Kelly unlock only after 30 unreturned sales; below that all three have status `locked` and empty item arrays. The page shows the gate progress (current unreturned sales / 30). BOCPD uses its own denoise-batch gate and is not subject to the 30-order limit.

### James-Stein category concession shrinkage

- Concession = (expected price − actual sale price) / expected price in bps; a negative value means the item sold above the expected price. Only sales where both the sale price and the expected price are valid positive amounts count as concession samples.
- The model applies empirical-Bayes shrinkage per category: with fewer than 2 valid categories it shows raw concession, and the shrinkage coefficient is automatically 0 when too few categories exist.
- It also reports the category's 30-day sell probability, median days to sell, and return rate for cross-reference. Turnover observations read at most 500 rows per branch; when that cap is hit the page notes that the history is not complete.

### MVT marginal-value stop-loss observation

The model compares two 7-day outcomes: liquidating now at the clearance reference price (floor price first, otherwise expected price) and reinvesting the proceeds at the shop-wide average capital return rate minus a default switching friction cost of 3 yuan, versus holding for 7 days with the expected net discounted by the 7-day sell probability. A positive difference yields `liquidate`; otherwise `hold`. Missing turnover or capital samples yield `insufficient_turnover`. The signal is read-only and never changes prices or delists items.

### Fractional Kelly capital control observation

Per category the model computes the mean and variance of per-item estimated net return (with a variance floor to avoid small-sample amplification), takes 0.25 of the full Kelly fraction, and caps it at 25% of the hard cap. Negative expected return yields 0. A category with fewer than 2 valid samples does not lower the existing hard cap; when `max_buy_price_cents` is not configured only the ratio is shown and the suggested amount is 0.

### BOCPD market change-point observation

- The data source is the denoise batches a user accumulates by manually running the existing market denoise feature, stored in the append-only table `resale_market_denoise_batches`; the raw sample table `resale_market_samples` is never rewritten. There is no background scheduled denoise job, so batches accumulate only through continued use of the denoise feature.
- At least 15 valid batches are required before any change-point judgement; below that the status is `insufficient_batches`. At most the most recent 60 batches are read.
- Dual threshold: the latest batch's change-point posterior must be at least 50%, and the latest median must have dropped by at least `min_drop_bps` (default 1500 bps, i.e. 15%) against the reference median (the median of the 14 batches before the latest one). Only then is the status `alert`; otherwise `normal`.
- An alert only asks for manual review; the system never clears or replaces samples automatically.

### Truncation and read-only statement

Category concession details read at most 20000 rows, profit samples 2000, and MVT listed candidates 50 (oldest listing first). When a cap is hit `truncated=true` and `warnings` explains it. Every model's `warnings` ends with a fixed read-only statement: it will not automatically change the `max_buy_price_cents` filter, the initial concession ladder, product prices, listing state, or market samples.

## Immutable business rules

1. Bargain free-shipping and auto-delivery order: on "我已小刀，待刀成" the system only consults the account's independent auto free-shipping switch and must never send cards, send delivery templates, or confirm shipment; on "我已成功小刀，待发货" it sends cards or templates under the post-payment rules, and only after a successful card send does it confirm shipment under the auto-confirm-shipment switch. Fallback jobs never run ahead and never call the free-shipping API.
2. Physical shipment gate: the system offers no real logistics shipping interface (platform requests always carry `NewUnconsign: true`, see `internal/xianyu/mtop/consign.go`) and never confirms shipment with logistics online; the existing behavior of manually entering a tracking number is unchanged.
3. Read-only boundary: the brief, the four advanced models, and BOCPD read only from the local database; they do not change prices, the `max_buy_price_cents` filter, or the initial concession ladder, do not delist items, and do not clear market samples.
4. Zero new platform requests: every metric and model queries local SQLite/MySQL/PostgreSQL with 0 MTOP calls, 0 outbound WebSocket messages, and 0 platform price changes, delistings, or searches.

### Existing guardrails for managed repricing

Unlike the read-only models on this page, resale managed repricing does call the platform to change prices, so it has its own guardrails: the global switch `resale_managed_reprice_enabled` is off by default; only explicitly whitelisted policies run; at most 20 policies are pre-screened per round and at most 1 candidate enters the platform chain per round; floor-price protection applies and the write quota is shared with manual repricing; platform failures trip a per-account circuit breaker that is persisted, and an in-process fallback still blocks when the breaker cannot be persisted. AI only gives advice in the managed chain and never writes prices back automatically.

## Tested boundaries of delisting

- The `downshelf` endpoint was coded on 2026-12-26 but was not tested with a real account at that time; its session-related parameters are hard-coded (see `internal/xianyu/mtop/downshelf.go`), and only a real account can answer whether they pass risk control.
- On 2026-12-27 a user ran the full "publish → reprice → delist" chain on their Linux instance with a standard physical product; delisting succeeded with no residue. This is a user-confirmed test and the raw capture was not committed.
- Risk-control boundaries and abnormal business codes for delisting are still treated conservatively, and this does not establish that delisting is generally usable in production. Before the first real-account delisting, delist a low-value test item to confirm the platform accepts the request.
