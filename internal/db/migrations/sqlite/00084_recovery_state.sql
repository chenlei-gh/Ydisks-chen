-- +goose Up
-- 断线重连、休眠唤醒与崩溃恢复：持久化账号级恢复进度与入站消息业务处理账本。
-- 本迁移不存储 Cookie、Token、消息正文或卡密；不加 CHECK 与外键，确保三方言行为一致。
-- 与 MySQL/PostgreSQL 版的差异：自增主键用 INTEGER PRIMARY KEY AUTOINCREMENT；索引写在表定义之外，回滚先删索引再删表。

-- account_recovery_states 记录每个账号的 WS 健康时间、消息/订单对账进度与最近恢复状态分类。
CREATE TABLE account_recovery_states (
    cookie_id VARCHAR(128) PRIMARY KEY,
    last_ws_healthy_at_unix BIGINT NOT NULL DEFAULT 0,
    last_message_reconciled_at_unix BIGINT NOT NULL DEFAULT 0,
    last_order_reconciled_at_unix BIGINT NOT NULL DEFAULT 0,
    last_recovery_at_unix BIGINT NOT NULL DEFAULT 0,
    last_recovery_status VARCHAR(32) NOT NULL DEFAULT '',
    last_recovery_reason VARCHAR(255) NOT NULL DEFAULT '',
    last_message_cursor BIGINT NOT NULL DEFAULT 0,
    last_order_cursor VARCHAR(128) NOT NULL DEFAULT '',
    updated_at_unix BIGINT NOT NULL DEFAULT 0
);

-- incoming_reply_ledger 区分“消息存储幂等”与“业务处理幂等”，支撑实时推送与历史补偿共用同一原子领取入口。
-- 状态取值：pending / processing / sending / sent / skipped / superseded / failed / uncertain / needs_review。
CREATE TABLE incoming_reply_ledger (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    cookie_id VARCHAR(128) NOT NULL,
    chat_id VARCHAR(128) NOT NULL,
    message_key VARCHAR(128) NOT NULL,
    item_id VARCHAR(128) NOT NULL DEFAULT '',
    sender_id VARCHAR(128) NOT NULL DEFAULT '',
    message_sent_at_ms BIGINT NOT NULL DEFAULT 0,
    source VARCHAR(24) NOT NULL DEFAULT '',
    status VARCHAR(24) NOT NULL,
    batch_key VARCHAR(128) NOT NULL DEFAULT '',
    attempt_count INTEGER NOT NULL DEFAULT 0,
    error_kind VARCHAR(64) NOT NULL DEFAULT '',
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX uk_incoming_reply_ledger_msg ON incoming_reply_ledger(cookie_id, message_key);
CREATE INDEX idx_incoming_reply_ledger_chat_status ON incoming_reply_ledger(cookie_id, chat_id, status, id);
CREATE INDEX idx_incoming_reply_ledger_batch ON incoming_reply_ledger(cookie_id, batch_key);

-- +goose Down
DROP INDEX idx_incoming_reply_ledger_batch;
DROP INDEX idx_incoming_reply_ledger_chat_status;
DROP INDEX uk_incoming_reply_ledger_msg;
DROP TABLE incoming_reply_ledger;
DROP TABLE account_recovery_states;
