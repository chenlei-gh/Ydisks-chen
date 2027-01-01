-- +goose Up
-- 买家侧 AI 采购助手：按 (cookie_id, chat_id) 保存显式开启的跟进目标、预算约束、记忆与人工接管状态。
-- 与 SQLite/MySQL 版的差异：自增主键用 BIGSERIAL；索引写在表定义之外。
-- 本表不加 CHECK、不加外键，理由与 SQLite 版一致。

CREATE TABLE buyer_assistant_sessions (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL,
    cookie_id VARCHAR(128) NOT NULL,
    chat_id VARCHAR(128) NOT NULL,
    item_id VARCHAR(128) NOT NULL DEFAULT '',
    peer_user_id VARCHAR(128) NOT NULL DEFAULT '',
    status VARCHAR(24) NOT NULL DEFAULT 'paused',
    pause_reason VARCHAR(64) NOT NULL DEFAULT '',
    goal_prompt VARCHAR(1000) NOT NULL DEFAULT '',
    focus_points VARCHAR(1000) NOT NULL DEFAULT '',
    budget_cents BIGINT NOT NULL DEFAULT 0,
    allow_inquiry INTEGER NOT NULL DEFAULT 1,
    allow_offer INTEGER NOT NULL DEFAULT 0,
    max_rounds INTEGER NOT NULL DEFAULT 8,
    used_rounds INTEGER NOT NULL DEFAULT 0,
    min_interval_ms INTEGER NOT NULL DEFAULT 10000,
    expires_at_unix BIGINT NOT NULL DEFAULT 0,
    quoted_price_cents BIGINT NOT NULL DEFAULT 0,
    confirmed_facts_json VARCHAR(4000) NOT NULL DEFAULT '[]',
    summary VARCHAR(2000) NOT NULL DEFAULT '',
    last_inbound_key VARCHAR(128) NOT NULL DEFAULT '',
    last_reply_at_ms BIGINT NOT NULL DEFAULT 0,
    generation BIGINT NOT NULL DEFAULT 1,
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX uk_buyer_assistant_session ON buyer_assistant_sessions(cookie_id, chat_id);
CREATE INDEX idx_buyer_assistant_status ON buyer_assistant_sessions(status, updated_at_unix);

-- +goose Down
DROP INDEX IF EXISTS idx_buyer_assistant_status;
DROP INDEX IF EXISTS uk_buyer_assistant_session;
DROP TABLE buyer_assistant_sessions;
