-- +goose Up
-- 转卖工作台第二批：行情样本。
-- 使用者手动触发一次全站行情搜索（一个关键词、一页结果）后整批落库，
-- 供按关键词或类目统计在售价中位数与在售分布，校准预期售价。
-- 金额一律以「分」为单位的整数保存，避免浮点入库漂移。
-- 与 SQLite/PostgreSQL 版的差异：金额非负由应用层保证，本方言不写 CHECK；
-- 布尔列用 TINYINT(1)；索引与外键写在表定义内；TEXT 列不设默认值。

-- 行情样本：搜索是人的行为，因此按用户归属而不是按账号归属；
-- 同一用户同一关键词只保留最近一次搜索结果，应用层按整批替换写入，不做追加。
CREATE TABLE resale_market_samples (
    id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    user_id BIGINT NOT NULL,
    keyword VARCHAR(255) NOT NULL,
    category VARCHAR(128) NOT NULL DEFAULT '',
    item_id VARCHAR(128) NOT NULL DEFAULT '',
    title VARCHAR(255) NOT NULL DEFAULT '',
    price_cents BIGINT NOT NULL DEFAULT 0,
    shipping_cents BIGINT NOT NULL DEFAULT 0,
    free_shipping TINYINT(1) NOT NULL DEFAULT 0,
    want_count INT NOT NULL DEFAULT 0,
    sold_count INT NOT NULL DEFAULT 0,
    condition_text TEXT NOT NULL,
    seller_id VARCHAR(128) NOT NULL DEFAULT '',
    detail_url VARCHAR(1024) NOT NULL DEFAULT '',
    image_url VARCHAR(1024) NOT NULL DEFAULT '',
    sampled_at_unix BIGINT NOT NULL DEFAULT 0,
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    KEY idx_resale_market_samples_keyword (user_id, keyword, sampled_at_unix),
    KEY idx_resale_market_samples_category (user_id, category),
    CONSTRAINT fk_resale_market_samples_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- +goose Down
DROP TABLE resale_market_samples;
