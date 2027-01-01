-- +goose Up
-- 卖家侧 AI 销售策略（FishSales）第一批：账号级对话策略开关与按会话持久化的买家需求/顾虑记忆。
-- 与 SQLite/PostgreSQL 版的差异：自增主键用 BIGINT AUTO_INCREMENT；索引写在表定义内（回滚只 DROP TABLE）；
-- 四个 JSON 列表统一用带默认值的 VARCHAR(2000)，避开 MySQL TEXT 列不允许 DEFAULT 的限制。
-- sales_strategy 不加 CHECK，由应用层校验 standard / smart_sales，默认 standard 保持既有行为不变。
-- ai_sales_session_states 不存底价、密钥或 Cookie；本表不加 CHECK、不加外键。

ALTER TABLE ai_reply_settings
    ADD COLUMN sales_strategy VARCHAR(24) NOT NULL DEFAULT 'standard';

CREATE TABLE ai_sales_session_states (
    id BIGINT AUTO_INCREMENT PRIMARY KEY,
    cookie_id VARCHAR(128) NOT NULL,
    chat_id VARCHAR(128) NOT NULL,
    item_id VARCHAR(128) NOT NULL DEFAULT '',
    stage VARCHAR(32) NOT NULL DEFAULT '',
    buyer_needs_json VARCHAR(2000) NOT NULL DEFAULT '[]',
    concerns_json VARCHAR(2000) NOT NULL DEFAULT '[]',
    unresolved_questions_json VARCHAR(2000) NOT NULL DEFAULT '[]',
    confirmed_facts_json VARCHAR(2000) NOT NULL DEFAULT '[]',
    last_buyer_offer_cents BIGINT NOT NULL DEFAULT 0,
    last_our_offer_cents BIGINT NOT NULL DEFAULT 0,
    summary VARCHAR(2000) NOT NULL DEFAULT '',
    version BIGINT NOT NULL DEFAULT 1,
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0,
    UNIQUE KEY uk_ai_sales_session_state (cookie_id, chat_id, item_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- +goose Down
DROP TABLE ai_sales_session_states;
ALTER TABLE ai_reply_settings DROP COLUMN sales_strategy;
