# Chat and Account Automation Guide

[中文](在线聊天与账号自动任务.zh-CN) | English

## Online chat

Open Chat to see an account tab at the top. Each account has an isolated conversation list and message state. The lower area uses a standard two-column layout: conversations on the left and the current message window on the right.

Chat supports:

- Contact, avatar, nickname, user ID, product summary, and unread count; conversations are ordered by the last Xianyu message.
- Local cache is read first when opening a conversation, then the Xianyu history API fills missing messages. Older messages and more historical contacts can be loaded at the bottom.
- Text, Xianyu text emojis, and image sending (paste, choose a local file, or pick from the image library); received voice messages can be played in the window. Video sending from the management console is not supported, so no video button is shown.
- Sender labels for the other party and the account owner, with corresponding avatars. Conversations and live messages are isolated between accounts.
- Real-time events through `/api/v1/chat/ws`. After refresh or reconnect, history API data and the local database remain authoritative; the UI does not rely only on messages received while a WebSocket was open.

### Conversation actions

- **Send item**: pick an item card (switch between the buyer's items and your account's items, with search) and send it straight into the chat.
- **Message status**: your messages show sending, failed (with retry), sent-unread and read by the other side.
- **Delete conversation**: clears the chat messages with that buyer from this machine and hides the conversation. Orders, automation and AI memory are untouched, and the conversation reappears when the buyer writes again.
- The search box ("搜索用户、商品或消息") finds users, items or message text, and a toggle switches between all conversations and unread only; paste or choose images to send (up to 10 MB).

### Official-message recognition

Transaction cards and platform notices must not be handled as ordinary buyer messages. The current protocol metadata rules are:

- `contentType=14`: platform notice;
- `contentType=25`: review reminder after confirmation of receipt;
- `contentType=26`: transaction card;
- sender user ID `1400`: Xianyu’s assistant;
- “new message received”: official-notice placeholder content;
- “Please give them a review~” or its tilde variant: review-reminder summary.

Recognized messages do not enter keyword, default, or AI reply chains. They appear as centered system cards. Empty conversation shells returned by contact pagination are not imported, preventing contacts that only show “No messages yet”.

If a nickname or avatar is missing, click refresh in the conversation list. The system assistant uses its platform avatar and fixed name; do not treat a transaction-card title as a buyer nickname.

## Automatic reviews

Go to Account Management → Automatic Reviews and Daily Refresh. This is an account-level switch, not separate copy per buyer:

1. Enable Automatic Reviews (the dialog is titled "账号自动任务").
2. Enter one uniform positive-review message, up to 500 characters (the default text is "不错的买家，交易愉快"; it cannot be saved with an empty message while enabled).
3. After saving, the backend continuously scans pending-review orders.
4. Each order is processed idempotently by transaction order ID; handled orders are not reviewed twice.

The dialog shows the latest scan time. This is not a daily task. Use Review Now for a one-time scan or rely on the continuous scanner. It does not run when the account is disabled or paused.

## Daily listing refresh

Daily Refresh is also account-level but differs from automatic reviews:

- Execution time uses Beijing Time.
- Each account runs at most once per day.
- The default time is `03:00`; adjust it in `HH:mm` format.
- The backend reads the product list and refreshes products one by one, currently up to 20 products per page and 20 pages.
- Refresh Now triggers a manual run, but idempotency skips it when that account has already succeeded today.
- The page shows the last completion time, and after a manual run a summary of discovered items, successes, failures, and skips.

Partial failures record their reasons and become retryable. Do not infer that every product succeeded from the button response; inspect the run result.

## Boundary with transaction automation

Automatic Reviews/Daily Refresh handles account-level tasks. Automation handles order and chat triggers:

- paid delivery;
- price change for unpaid orders;
- review gifts;
- review reminders;
- keyword replies, default replies, and AI replies;
- delivery templates, which are limited to paid delivery and review gifts.

Official system messages are for platform-event recognition only and should not be configured as ordinary buyer keyword triggers.

## Quick replies and buyer notes

- **Quick replies:** saved per account (up to 50). Click one in the chat side panel to send it through the normal reliable-send path; your unsent draft is kept. Add text or image quick replies, or delete them, from the same panel (deleting asks for confirmation).
- **Buyer notes:** when chatting with a confirmed buyer, the chat header shows the note (or "Add user note"). Click it to open a dialog to read and edit the full note (up to 2000 characters). The entry is hidden when the other party is a seller.
- **Unread alert:** a global unread indicator and browser-title flashing notify you of new messages; browser notifications play a sound by default, switchable via "New-message browser notification sound" under System Settings → Basic Settings (this browser only).

## Proactive outreach (buyer side)

Use `POST /api/v1/chat/proactive` to send the first inquiry/greeting message to a seller or an existing conversation (send follow-up messages through the normal `POST /api/v1/chat/messages` endpoint):

- **Session creator:** when `PROACTIVE_SESSION_CREATOR_URL` is empty, the server uses its built-in Playwright isolated browser context (reusing the account's stored Cookie, controlled by `PROACTIVE_BROWSER_CREATOR_ENABLED` and `PROACTIVE_BROWSER_TIMEOUT_SECONDS`). Optionally, point it to the loopback HTTP service in `tools/proactive-session-creator`.
- **Exact entry & ID normalization:** prefers an exact "聊一聊" button match and extracts `chat_id` from page navigation, new tabs/popups, and WebSocket frames; both `chat_id` and `seller_id` strip the `@goofish` suffix.
- **Role isolation & idempotency:** contacting your own listed item is blocked; reusing an existing session verifies the peer ID matches the target seller; new/saved proactive sessions persist `account_role=buyer` and switch to manual mode so seller AI auto-replies never trigger. Attempts are tracked in `proactive_chat_outreach` and deduplicated by `(user_id, request_key)`.
- **Graded circuit breakers:** account-level breakers and rate limits run before any platform call; passing `seller_id` skips the item-detail lookup. Transient `RGV587` throttling triggers a short cooldown, while genuine security verification or expired sessions persist a 24-hour `blocked_risk` breaker returning remaining cooldown seconds until automatic expiry.
- **Redacted diagnostics:** step logs record only stage duration, remaining budget, page host/path, clicked button text, WebSocket `lwp` paths, and error categories—never Cookies, tokens, query values, or frame bodies.

## Independent buyer AI procurement assistant

For buyer-side conversations (`account_role=buyer`), use `GET /api/v1/chat/buyer-assistant` and `PUT /api/v1/chat/buyer-assistant` to manage a standalone procurement assistant isolated from seller auto-reply rules:

- Configures `goal_prompt`, `focus_points`, `budget_cents`, `allow_inquiry`, `allow_offer`, `max_rounds`, `min_interval_ms`, and `ttl_hours`, while persisting quoted prices and confirmed facts.
- Yields automatically when mobile-app manual intervention or a pause state is detected.
