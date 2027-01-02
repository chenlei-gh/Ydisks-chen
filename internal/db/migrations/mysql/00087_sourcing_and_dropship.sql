-- +goose Up
-- 多货源商品导入与厂家直发待采购队列三张表（Phase 1 + Phase 2 底座）：
-- 1. resale_source_offers 保存手动或半自动录入的上游货源商品元数据与风险标记，不含爬虫原文或平台凭证。
-- 2. resale_dropship_listings 将货源商品绑定到闲鱼商品 (cookie_id, item_id)，用于入队匹配与实物发货门禁拦截。
-- 3. resale_dropship_tasks 保存已付款订单的直发待采购状态机，不冗余存储收件人明文（展示时按 order_id 联查 orders）。
-- 与 SQLite/PostgreSQL 版的差异：自增主键使用 BIGINT AUTO_INCREMENT，索引写在表定义内，回滚直接 DROP TABLE。
-- 不加 CHECK 或级联外键，避免三方言行为分叉或商品/账号变更意外抹掉采购与发货审计事实。

CREATE TABLE resale_source_offers (
    id BIGINT AUTO_INCREMENT PRIMARY KEY,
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
    notes TEXT NOT NULL,
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0,
    UNIQUE KEY idx_resale_source_offers_user_platform_item (user_id, platform, source_item_id),
    KEY idx_resale_source_offers_user_updated (user_id, updated_at_unix, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE resale_dropship_listings (
    id BIGINT AUTO_INCREMENT PRIMARY KEY,
    user_id BIGINT NOT NULL,
    offer_id BIGINT NOT NULL,
    cookie_id VARCHAR(128) NOT NULL,
    item_id VARCHAR(128) NOT NULL,
    sku_label VARCHAR(255) NOT NULL DEFAULT '',
    sale_price_cents BIGINT NOT NULL DEFAULT 0,
    cost_cents BIGINT NOT NULL DEFAULT 0,
    shipping_cents BIGINT NOT NULL DEFAULT 0,
    enabled TINYINT(1) NOT NULL DEFAULT 1,
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0,
    UNIQUE KEY idx_resale_dropship_listings_cookie_item (cookie_id, item_id),
    KEY idx_resale_dropship_listings_user_offer (user_id, offer_id, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE resale_dropship_tasks (
    id BIGINT AUTO_INCREMENT PRIMARY KEY,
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
    review_reason TEXT NOT NULL,
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0,
    UNIQUE KEY idx_resale_dropship_tasks_order_id (order_id),
    KEY idx_resale_dropship_tasks_user_status_updated (user_id, status, updated_at_unix, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- +goose Down
DROP TABLE resale_dropship_tasks;
DROP TABLE resale_dropship_listings;
DROP TABLE resale_source_offers;
