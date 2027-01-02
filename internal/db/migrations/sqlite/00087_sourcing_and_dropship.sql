-- +goose Up
-- 多货源商品导入与厂家直发待采购队列三张表（Phase 1 + Phase 2 底座）：
-- 1. resale_source_offers 保存手动或半自动录入的上游货源商品元数据与风险标记，不含爬虫原文或平台凭证。
-- 2. resale_dropship_listings 将货源商品绑定到闲鱼商品 (cookie_id, item_id)，用于入队匹配与实物发货门禁拦截。
-- 3. resale_dropship_tasks 保存已付款订单的直发待采购状态机，不冗余存储收件人明文（展示时按 order_id 联查 orders）。
-- 与 MySQL/PostgreSQL 版的差异：自增主键使用 INTEGER PRIMARY KEY AUTOINCREMENT，索引建在表外，回滚按依赖逆序先删索引再删表。
-- 不加 CHECK 或级联外键，避免三方言行为分叉或商品/账号变更意外抹掉采购与发货审计事实。

CREATE TABLE resale_source_offers (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id BIGINT NOT NULL,
    platform VARCHAR(32) NOT NULL,
    source_item_id VARCHAR(128) NOT NULL,
    title VARCHAR(255) NOT NULL,
    source_url TEXT NOT NULL,
    cost_cents BIGINT NOT NULL DEFAULT 0,
    shipping_cents BIGINT NOT NULL DEFAULT 0,
    moq BIGINT NOT NULL DEFAULT 1,
    sku_json TEXT NOT NULL,
    image_ids_json TEXT NOT NULL,
    import_mode VARCHAR(32) NOT NULL DEFAULT 'manual',
    risk_flags_json TEXT NOT NULL,
    status VARCHAR(32) NOT NULL DEFAULT 'active',
    notes TEXT NOT NULL DEFAULT '',
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX idx_resale_source_offers_user_platform_item ON resale_source_offers(user_id, platform, source_item_id);
CREATE INDEX idx_resale_source_offers_user_updated ON resale_source_offers(user_id, updated_at_unix, id);

CREATE TABLE resale_dropship_listings (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id BIGINT NOT NULL,
    offer_id BIGINT NOT NULL,
    cookie_id VARCHAR(128) NOT NULL,
    item_id VARCHAR(128) NOT NULL,
    sku_label VARCHAR(255) NOT NULL DEFAULT '',
    sale_price_cents BIGINT NOT NULL DEFAULT 0,
    cost_cents BIGINT NOT NULL DEFAULT 0,
    shipping_cents BIGINT NOT NULL DEFAULT 0,
    enabled INTEGER NOT NULL DEFAULT 1,
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX idx_resale_dropship_listings_cookie_item ON resale_dropship_listings(cookie_id, item_id);
CREATE INDEX idx_resale_dropship_listings_user_offer ON resale_dropship_listings(user_id, offer_id, id);

CREATE TABLE resale_dropship_tasks (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id BIGINT NOT NULL,
    order_id VARCHAR(128) NOT NULL,
    offer_id BIGINT NOT NULL DEFAULT 0,
    listing_id BIGINT NOT NULL DEFAULT 0,
    cookie_id VARCHAR(128) NOT NULL,
    item_id VARCHAR(128) NOT NULL,
    sku_label VARCHAR(255) NOT NULL DEFAULT '',
    sale_price_cents BIGINT NOT NULL DEFAULT 0,
    cost_cents BIGINT NOT NULL DEFAULT 0,
    shipping_cents BIGINT NOT NULL DEFAULT 0,
    estimated_profit_cents BIGINT NOT NULL DEFAULT 0,
    upstream_order_id VARCHAR(128) NOT NULL DEFAULT '',
    status VARCHAR(32) NOT NULL DEFAULT 'pending_purchase',
    review_reason TEXT NOT NULL DEFAULT '',
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX idx_resale_dropship_tasks_order_id ON resale_dropship_tasks(order_id);
CREATE INDEX idx_resale_dropship_tasks_user_status_updated ON resale_dropship_tasks(user_id, status, updated_at_unix, id);

-- +goose Down
DROP INDEX idx_resale_dropship_tasks_user_status_updated;
DROP INDEX idx_resale_dropship_tasks_order_id;
DROP TABLE resale_dropship_tasks;
DROP INDEX idx_resale_dropship_listings_user_offer;
DROP INDEX idx_resale_dropship_listings_cookie_item;
DROP TABLE resale_dropship_listings;
DROP INDEX idx_resale_source_offers_user_updated;
DROP INDEX idx_resale_source_offers_user_platform_item;
DROP TABLE resale_source_offers;
