-- +goose Up
-- 转卖工作台第一批：采购台账与成本参数。
-- 金额一律以「分」为单位的整数保存，比例一律以「万分比」整数保存，避免浮点入库漂移。

-- 采购台账：记录使用者自己付款买入的每一件货；买入是人工行为，因此按用户归属而不是按账号归属。
CREATE TABLE resale_purchases (
    id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    user_id BIGINT NOT NULL,
    source_item_id VARCHAR(128) NOT NULL DEFAULT '',
    source_url VARCHAR(1024) NOT NULL DEFAULT '',
    title VARCHAR(255) NOT NULL DEFAULT '',
    category VARCHAR(128) NOT NULL DEFAULT '',
    condition_note TEXT NOT NULL,
    accessories TEXT NOT NULL,
    buy_price_cents BIGINT NOT NULL DEFAULT 0,
    buy_shipping_cents BIGINT NOT NULL DEFAULT 0,
    sell_shipping_cents BIGINT NOT NULL DEFAULT 0,
    target_profit_cents BIGINT NOT NULL DEFAULT 0,
    expected_price_cents BIGINT NOT NULL DEFAULT 0,
    floor_price_cents BIGINT NOT NULL DEFAULT 0,
    status VARCHAR(32) NOT NULL DEFAULT 'pending_inspect',
    listed_cookie_id VARCHAR(128) NOT NULL DEFAULT '',
    listed_item_id VARCHAR(128) NOT NULL DEFAULT '',
    bought_at_unix BIGINT NOT NULL DEFAULT 0,
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0,
    KEY idx_resale_purchases_user_status (user_id, status),
    KEY idx_resale_purchases_listed (listed_cookie_id, listed_item_id),
    CONSTRAINT fk_resale_purchases_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- 成本参数：每个用户一行；费率之和必须小于 100%，否则底价公式无解，应用层负责拒绝并给出提示。
CREATE TABLE resale_cost_settings (
    user_id BIGINT NOT NULL PRIMARY KEY,
    platform_fee_bps INT NOT NULL DEFAULT 0,
    return_loss_bps INT NOT NULL DEFAULT 0,
    default_sell_shipping_cents BIGINT NOT NULL DEFAULT 0,
    default_target_profit_cents BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0,
    CONSTRAINT fk_resale_cost_settings_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- +goose Down
DROP TABLE resale_cost_settings;
DROP TABLE resale_purchases;
