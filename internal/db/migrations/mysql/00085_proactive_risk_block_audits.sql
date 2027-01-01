-- +goose Up
-- 管理员解除主动开聊风控熔断操作审计表：只追加记录操作者、目标账号、解除条数与时间，严禁存储 Cookie、Token 或其他凭据。
-- 与 SQLite/PostgreSQL 版的差异：自增主键用 BIGINT AUTO_INCREMENT；索引写在表定义内（回滚只 DROP TABLE）。
-- 本表不加 CHECK、不加外键，避免三方言行为分叉或账号归档级联抹掉审计记录。

-- proactive_risk_block_audits 记录每次管理员手动解除主动开聊熔断的不可变审计条目。
CREATE TABLE proactive_risk_block_audits (
    id BIGINT AUTO_INCREMENT PRIMARY KEY,
    operator_user_id BIGINT NOT NULL,
    cookie_id VARCHAR(128) NOT NULL,
    cleared_count BIGINT NOT NULL DEFAULT 0,
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    KEY idx_proactive_risk_audit_cookie_created (cookie_id, created_at_unix, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- +goose Down
DROP TABLE proactive_risk_block_audits;
