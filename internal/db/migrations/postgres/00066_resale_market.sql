-- +goose Up
-- 转卖工作台第二批：行情样本。
-- 使用者手动触发一次全站行情搜索（一个关键词、一页结果）后整批落库，
-- 供按关键词或类目统计在售价中位数与在售分布，校准预期售价。
-- 金额一律以「分」为单位的整数保存，避免浮点入库漂移。
-- 与 SQLite/MySQL 版的差异：布尔列用原生 BOOLEAN，仓储层按 bool 绑定与扫描。

-- 行情样本：搜索是人的行为，因此按用户归属而不是按账号归属；
-- 同一用户同一关键词只保留最近一次搜索结果，应用层按整批替换写入，不做追加。
CREATE TABLE resale_market_samples (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL,
    keyword VARCHAR(255) NOT NULL,
    category VARCHAR(128) NOT NULL DEFAULT '',
    item_id VARCHAR(128) NOT NULL DEFAULT '',
    title VARCHAR(255) NOT NULL DEFAULT '',
    price_cents BIGINT NOT NULL DEFAULT 0 CHECK (price_cents >= 0),
    shipping_cents BIGINT NOT NULL DEFAULT 0 CHECK (shipping_cents >= 0),
    free_shipping BOOLEAN NOT NULL DEFAULT FALSE,
    want_count INTEGER NOT NULL DEFAULT 0,
    sold_count INTEGER NOT NULL DEFAULT 0,
    condition_text TEXT NOT NULL DEFAULT '',
    seller_id VARCHAR(128) NOT NULL DEFAULT '',
    detail_url VARCHAR(1024) NOT NULL DEFAULT '',
    image_url VARCHAR(1024) NOT NULL DEFAULT '',
    sampled_at_unix BIGINT NOT NULL DEFAULT 0,
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);
CREATE INDEX idx_resale_market_samples_keyword ON resale_market_samples(user_id, keyword, sampled_at_unix);
CREATE INDEX idx_resale_market_samples_category ON resale_market_samples(user_id, category);

-- +goose Down
DROP INDEX idx_resale_market_samples_category;
DROP INDEX idx_resale_market_samples_keyword;
DROP TABLE resale_market_samples;
