-- +goose Up
-- 断线重连、休眠唤醒与崩溃恢复：持久化账号级恢复进度与入站消息业务处理账本。
-- 本迁移不存储 Cookie、Token、消息正文或卡密；不加 CHECK 与外键，确保三方言行为一致。
-- 与 SQLite/PostgreSQL 版的差异：自增主键用 BIGINT AUTO_INCREMENT；索引写在表定义内（回滚只 DROP TABLE）。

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
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- incoming_reply_ledger 区分“消息存储幂等”与“业务处理幂等”，支撑实时推送与历史补偿共用同一原子领取入口。
-- 状态取值：pending / processing / sending / sent / skipped / superseded / failed / uncertain / needs_review。
CREATE TABLE incoming_reply_ledger (
    id BIGINT AUTO_INCREMENT PRIMARY KEY,
    cookie_id VARCHAR(128) NOT NULL,
    chat_id VARCHAR(128) NOT NULL,
    message_key VARCHAR(128) NOT NULL,
    item_id VARCHAR(128) NOT NULL DEFAULT '',
    sender_id VARCHAR(128) NOT NULL DEFAULT '',
    message_sent_at_ms BIGINT NOT NULL DEFAULT 0,
    source VARCHAR(24) NOT NULL DEFAULT '',
    status VARCHAR(24) NOT NULL,
    batch_key VARCHAR(128) NOT NULL DEFAULT '',
    attempt_count INT NOT NULL DEFAULT 0,
    error_kind VARCHAR(64) NOT NULL DEFAULT '',
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0,
    UNIQUE KEY uk_incoming_reply_ledger_msg (cookie_id, message_key),
    INDEX idx_incoming_reply_ledger_chat_status (cookie_id, chat_id, status, id),
    INDEX idx_incoming_reply_ledger_batch (cookie_id, batch_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- +goose Down
DROP TABLE incoming_reply_ledger;
DROP TABLE account_recovery_states;
