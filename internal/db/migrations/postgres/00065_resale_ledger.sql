-- +goose Up
-- 转卖工作台第一批：采购台账与成本参数。
-- 金额一律以「分」为单位的整数保存，比例一律以「万分比」整数保存，避免浮点入库漂移。

-- 采购台账：记录使用者自己付款买入的每一件货；买入是人工行为，因此按用户归属而不是按账号归属。
CREATE TABLE resale_purchases (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL,
    source_item_id VARCHAR(128) NOT NULL DEFAULT '',
    source_url VARCHAR(1024) NOT NULL DEFAULT '',
    title VARCHAR(255) NOT NULL DEFAULT '',
    category VARCHAR(128) NOT NULL DEFAULT '',
    condition_note TEXT NOT NULL DEFAULT '',
    accessories TEXT NOT NULL DEFAULT '',
    buy_price_cents BIGINT NOT NULL DEFAULT 0 CHECK (buy_price_cents >= 0),
    buy_shipping_cents BIGINT NOT NULL DEFAULT 0 CHECK (buy_shipping_cents >= 0),
    sell_shipping_cents BIGINT NOT NULL DEFAULT 0 CHECK (sell_shipping_cents >= 0),
    target_profit_cents BIGINT NOT NULL DEFAULT 0 CHECK (target_profit_cents >= 0),
    expected_price_cents BIGINT NOT NULL DEFAULT 0 CHECK (expected_price_cents >= 0),
    floor_price_cents BIGINT NOT NULL DEFAULT 0 CHECK (floor_price_cents >= 0),
    status VARCHAR(32) NOT NULL DEFAULT 'pending_inspect'
        CHECK (status IN ('pending_inspect', 'inspected', 'listed', 'sold', 'returned', 'abandoned')),
    listed_cookie_id VARCHAR(128) NOT NULL DEFAULT '',
    listed_item_id VARCHAR(128) NOT NULL DEFAULT '',
    bought_at_unix BIGINT NOT NULL DEFAULT 0,
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0,
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);
CREATE INDEX idx_resale_purchases_user_status ON resale_purchases(user_id, status);
CREATE INDEX idx_resale_purchases_listed ON resale_purchases(listed_cookie_id, listed_item_id);

-- 成本参数：每个用户一行；费率之和必须小于 100%，否则底价公式无解，应用层负责拒绝并给出提示。
CREATE TABLE resale_cost_settings (
    user_id BIGINT PRIMARY KEY,
    platform_fee_bps INTEGER NOT NULL DEFAULT 0 CHECK (platform_fee_bps >= 0),
    return_loss_bps INTEGER NOT NULL DEFAULT 0 CHECK (return_loss_bps >= 0),
    default_sell_shipping_cents BIGINT NOT NULL DEFAULT 0 CHECK (default_sell_shipping_cents >= 0),
    default_target_profit_cents BIGINT NOT NULL DEFAULT 0 CHECK (default_target_profit_cents >= 0),
    updated_at_unix BIGINT NOT NULL DEFAULT 0,
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE resale_cost_settings;
DROP INDEX idx_resale_purchases_listed;
DROP INDEX idx_resale_purchases_user_status;
DROP TABLE resale_purchases;
