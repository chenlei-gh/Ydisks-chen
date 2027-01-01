-- +goose Up
-- 管理员解除主动开聊风控熔断操作审计表：只追加记录操作者、目标账号、解除条数与时间，严禁存储 Cookie、Token 或其他凭据。
-- 与 MySQL/PostgreSQL 版的差异：自增主键用 INTEGER PRIMARY KEY AUTOINCREMENT；索引写在表定义之外，回滚先删索引再删表。
-- 本表不加 CHECK、不加外键，避免三方言行为分叉或账号归档级联抹掉审计记录。

-- proactive_risk_block_audits 记录每次管理员手动解除主动开聊熔断的不可变审计条目。
CREATE TABLE proactive_risk_block_audits (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    operator_user_id BIGINT NOT NULL,
    cookie_id VARCHAR(128) NOT NULL,
    cleared_count BIGINT NOT NULL DEFAULT 0,
    created_at_unix BIGINT NOT NULL DEFAULT 0
);
CREATE INDEX idx_proactive_risk_audit_cookie_created ON proactive_risk_block_audits(cookie_id, created_at_unix, id);

-- +goose Down
DROP INDEX idx_proactive_risk_audit_cookie_created;
DROP TABLE proactive_risk_block_audits;
