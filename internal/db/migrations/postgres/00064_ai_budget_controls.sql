-- +goose Up
-- 账号级 AI 调用预算：0 表示不限制；按会话和按消息分别限制模型调用次数与累计耗时。
ALTER TABLE ai_reply_settings ADD COLUMN max_calls_per_chat INTEGER NOT NULL DEFAULT 0 CHECK (max_calls_per_chat >= 0);
ALTER TABLE ai_reply_settings ADD COLUMN max_calls_per_message INTEGER NOT NULL DEFAULT 0 CHECK (max_calls_per_message >= 0);
ALTER TABLE ai_reply_settings ADD COLUMN max_duration_ms_per_chat BIGINT NOT NULL DEFAULT 0 CHECK (max_duration_ms_per_chat >= 0);
ALTER TABLE ai_reply_settings ADD COLUMN max_duration_ms_per_message BIGINT NOT NULL DEFAULT 0 CHECK (max_duration_ms_per_message >= 0);

-- 预算计数器按账号、作用域类型和作用域标识累计；scope_id 只保存会话/消息标识或其哈希，不保存消息原文。
CREATE TABLE ai_budget_counters (
    id BIGSERIAL PRIMARY KEY,
    cookie_id VARCHAR(128) NOT NULL,
    scope_type VARCHAR(16) NOT NULL,
    scope_id VARCHAR(128) NOT NULL DEFAULT '',
    calls INTEGER NOT NULL DEFAULT 0,
    duration_ms BIGINT NOT NULL DEFAULT 0,
    reserved_ms BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0,
    UNIQUE (cookie_id, scope_type, scope_id),
    FOREIGN KEY (cookie_id) REFERENCES cookies(id) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE ai_budget_counters;
ALTER TABLE ai_reply_settings DROP COLUMN max_duration_ms_per_message;
ALTER TABLE ai_reply_settings DROP COLUMN max_duration_ms_per_chat;
ALTER TABLE ai_reply_settings DROP COLUMN max_calls_per_message;
ALTER TABLE ai_reply_settings DROP COLUMN max_calls_per_chat;
