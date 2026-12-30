-- +goose Up
-- 转卖工作台第十四批：滞销托管降价策略白名单、账号级持久熔断，以及改价审计来源列。
-- 默认全局关闭；熔断只由人工确认复位，进程重启绝不自动恢复。
-- 与 SQLite/PostgreSQL 版的差异：自增主键用 BIGINT AUTO_INCREMENT；布尔列用 TINYINT(1)；
-- 索引写在表定义内（回滚只 DROP TABLE，不单独 DROP 表内索引）。
-- 本批新增表不加 CHECK、不加外键，理由与 SQLite 版一致。

-- 改价审计来源：manual 为既有手动改价，managed 为托管单轮改价；存量行默认 manual。
ALTER TABLE resale_reprice_events ADD COLUMN source VARCHAR(16) NOT NULL DEFAULT 'manual';

-- 托管降价白名单策略：每个用户每个采购单最多一条策略；金额单位一律为分。
CREATE TABLE resale_managed_policies (
    id BIGINT AUTO_INCREMENT PRIMARY KEY,
    user_id BIGINT NOT NULL,
    purchase_id BIGINT NOT NULL,
    cookie_id VARCHAR(128) NOT NULL DEFAULT '',
    item_id VARCHAR(128) NOT NULL DEFAULT '',
    min_price_cents BIGINT NOT NULL DEFAULT 0,
    max_single_drop_bps BIGINT NOT NULL DEFAULT 300,
    min_interval_days BIGINT NOT NULL DEFAULT 3,
    enabled TINYINT(1) NOT NULL DEFAULT 0,
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0,
    UNIQUE KEY uk_resale_managed_policy_user_purchase (user_id, purchase_id),
    KEY idx_resale_managed_policy_user_enabled (user_id, enabled, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- 托管降价账号级持久熔断：每个用户每个账号最多一行；circuit_open 非零即熔断。
CREATE TABLE resale_managed_circuits (
    id BIGINT AUTO_INCREMENT PRIMARY KEY,
    user_id BIGINT NOT NULL,
    cookie_id VARCHAR(128) NOT NULL,
    circuit_open TINYINT(1) NOT NULL DEFAULT 0,
    reason VARCHAR(255) NOT NULL DEFAULT '',
    trigger_purchase_id BIGINT NOT NULL DEFAULT 0,
    tripped_at_unix BIGINT NOT NULL DEFAULT 0,
    reset_at_unix BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0,
    UNIQUE KEY uk_resale_managed_circuit_user_cookie (user_id, cookie_id),
    KEY idx_resale_managed_circuit_user (user_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- +goose Down
DROP TABLE resale_managed_circuits;
DROP TABLE resale_managed_policies;
ALTER TABLE resale_reprice_events DROP COLUMN source;
