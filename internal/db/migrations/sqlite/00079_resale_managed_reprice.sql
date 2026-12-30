-- +goose Up
-- 转卖工作台第十四批：滞销托管降价策略白名单、账号级持久熔断，以及改价审计来源列。
-- 默认全局关闭；熔断只由人工确认复位，进程重启绝不自动恢复。
-- 与 MySQL/PostgreSQL 版的差异：自增主键用 INTEGER PRIMARY KEY AUTOINCREMENT；布尔列用 INTEGER 0/1；
-- 索引写在表定义之外，回滚先删索引再删表。
-- 本批新增表不加 CHECK、不加外键：CHECK 会让三方言行为分叉，外键会让采购单或账号归档时级联抹掉必须留存的熔断与策略审计依据。

-- 改价审计来源：manual 为既有手动改价，managed 为托管单轮改价；存量行默认 manual。
ALTER TABLE resale_reprice_events ADD COLUMN source VARCHAR(16) NOT NULL DEFAULT 'manual';

-- 托管降价白名单策略：每个用户每个采购单最多一条策略；金额单位一律为分。
-- min_price_cents 由应用层保证不低于写入时的冻结成本底价；执行时仍每次取 max(实时底价, min_price_cents)。
CREATE TABLE resale_managed_policies (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id BIGINT NOT NULL,
    purchase_id BIGINT NOT NULL,
    cookie_id VARCHAR(128) NOT NULL DEFAULT '',
    item_id VARCHAR(128) NOT NULL DEFAULT '',
    min_price_cents BIGINT NOT NULL DEFAULT 0,
    max_single_drop_bps BIGINT NOT NULL DEFAULT 300,
    min_interval_days BIGINT NOT NULL DEFAULT 3,
    enabled INTEGER NOT NULL DEFAULT 0,
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX uk_resale_managed_policy_user_purchase ON resale_managed_policies(user_id, purchase_id);
CREATE INDEX idx_resale_managed_policy_user_enabled ON resale_managed_policies(user_id, enabled, id);

-- 托管降价账号级持久熔断：每个用户每个账号最多一行；circuit_open 非零即熔断。
-- 复位只把 circuit_open 置 0 并记录 reset_at_unix，保留 reason 与 tripped_at_unix 供事后审计。
CREATE TABLE resale_managed_circuits (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id BIGINT NOT NULL,
    cookie_id VARCHAR(128) NOT NULL,
    circuit_open INTEGER NOT NULL DEFAULT 0,
    reason VARCHAR(255) NOT NULL DEFAULT '',
    trigger_purchase_id BIGINT NOT NULL DEFAULT 0,
    tripped_at_unix BIGINT NOT NULL DEFAULT 0,
    reset_at_unix BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX uk_resale_managed_circuit_user_cookie ON resale_managed_circuits(user_id, cookie_id);
CREATE INDEX idx_resale_managed_circuit_user ON resale_managed_circuits(user_id);

-- +goose Down
DROP INDEX idx_resale_managed_circuit_user;
DROP INDEX uk_resale_managed_circuit_user_cookie;
DROP TABLE resale_managed_circuits;
DROP INDEX idx_resale_managed_policy_user_enabled;
DROP INDEX uk_resale_managed_policy_user_purchase;
DROP TABLE resale_managed_policies;
ALTER TABLE resale_reprice_events DROP COLUMN source;
