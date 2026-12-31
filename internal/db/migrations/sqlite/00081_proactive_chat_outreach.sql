-- +goose Up
-- 主动开聊底座：记录对陌生卖家发起首条消息的幂等键、目标防重、频控配额与风控熔断审计。
-- 本表按 (user_id, request_key) 唯一幂等；不存消息正文、Cookie 或任何凭证，只存标识与分类错误码。
-- 与 MySQL/PostgreSQL 版的差异：自增主键用 INTEGER PRIMARY KEY AUTOINCREMENT；索引写在表定义之外，回滚先删索引再删表。
-- 本表不加 CHECK、不加外键：避免三方言行为分叉或归档级联抹掉频控审计记录。

-- 主动开聊审计与频控记录表：reserved 占位，sent/reused 表示已发出或复用已有会话发出，blocked_risk 触发账号级风控熔断窗口。
CREATE TABLE proactive_chat_outreach (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id BIGINT NOT NULL,
    cookie_id VARCHAR(128) NOT NULL,
    item_id VARCHAR(128) NOT NULL,
    seller_id VARCHAR(128) NOT NULL DEFAULT '',
    chat_id VARCHAR(128) NOT NULL DEFAULT '',
    request_key VARCHAR(128) NOT NULL,
    status VARCHAR(24) NOT NULL,
    message_key VARCHAR(128) NOT NULL DEFAULT '',
    error_kind VARCHAR(64) NOT NULL DEFAULT '',
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX uk_proactive_chat_user_request_key ON proactive_chat_outreach(user_id, request_key);
CREATE INDEX idx_proactive_chat_cookie_created ON proactive_chat_outreach(cookie_id, created_at_unix, id);
CREATE INDEX idx_proactive_chat_cookie_target ON proactive_chat_outreach(cookie_id, item_id, seller_id, status);

-- +goose Down
DROP INDEX idx_proactive_chat_cookie_target;
DROP INDEX idx_proactive_chat_cookie_created;
DROP INDEX uk_proactive_chat_user_request_key;
DROP TABLE proactive_chat_outreach;
