-- +goose Up
-- 「先拍后砍」反向自动改订单价（路线图 §9.3.1.1 F）：买家先拍下未付款、随后在聊天里谈拢价格，
-- 由系统回改那笔未付款订单的价格。本迁移只落地独立开关列、审计表与候选反查索引，
-- 不改变任何既有列的语义，也不触碰既有正向「拍下改价」路径。
--
-- reverse_price_enabled 与 auto_adjust_price_enabled 必须同时为真才生效，且默认关闭：
-- AdjustOrderPriceContext 尚未在真实未付款订单上实测，默认关闭是首笔实测留证前唯一安全的姿态。
-- 本开关刻意不进入 application/settings 与 adapter/settings_repository 的互斥改价模式体系：
-- 它是独立能力开关，关闭时既不接管任何事件，也不影响既有正向拍下改价行为。
--
-- ai_reverse_pricing_runs 是反向改价的审计留痕与「单账号日上限」的权威数据源：
-- 每一次终态决策（含被本地闸门拦下的）都必须留下一条记录。
-- (cookie_id, quote_id) 唯一：同一条 AI 报价只能产生一次终态决策，这是「禁止自动重放同一报价」的数据层保证。
-- 本表追加式、只新增不覆盖；任何改写都会让日上限统计与人工核对依据失效。
-- cookie_id / buyer_id / item_id / order_id 只存平台标识本身，绝不存 Cookie、Token、签名或任何账号凭证。
-- price_cents 单位为分；0 表示本次没有向平台提交任何目标价（不等于零元）。
-- status 取值 adjusted / failed / needs_review / skipped；取值合法性由应用层校验，本迁移不加 CHECK。
-- error_message 是中文原因摘要，禁止含任何账号凭证或商品标题正文；空串表示调用方未给出原因。
-- created_at_unix 由应用层按 UTC 时钟写入，本层不改写；日上限按该列统计。
--
-- 与 SQLite/MySQL 版的差异：主键用 BIGSERIAL；索引写在表定义之外；
-- 布尔列沿用 00034 的 INTEGER 0/1 口径（ai_reply_settings 既有列同为 INTEGER，避免同表混用两种布尔类型）。

ALTER TABLE ai_reply_settings
    ADD COLUMN reverse_price_enabled INTEGER NOT NULL DEFAULT 0;

CREATE TABLE ai_reverse_pricing_runs (
    id BIGSERIAL PRIMARY KEY,
    cookie_id TEXT NOT NULL,
    quote_id BIGINT NOT NULL,
    chat_id TEXT NOT NULL,
    buyer_id TEXT NOT NULL,
    item_id TEXT NOT NULL,
    order_id TEXT NOT NULL,
    price_cents BIGINT NOT NULL,
    status TEXT NOT NULL,
    error_message TEXT NOT NULL DEFAULT '',
    created_at_unix BIGINT NOT NULL
);

-- 同一条报价只能终态决策一次：唯一索引同时是「禁止自动重放同一报价」的数据层保证。
CREATE UNIQUE INDEX uq_ai_reverse_pricing_runs_quote ON ai_reverse_pricing_runs(cookie_id, quote_id);
-- 日上限按「账号 + 决策时间」统计，索引覆盖该扫描，避免随历史增长退化为全表扫描。
CREATE INDEX idx_ai_reverse_pricing_runs_account_time ON ai_reverse_pricing_runs(cookie_id, created_at_unix);
-- 未付款候选按「账号 + 买家 + 商品」反查；现状 buyer_id 没有任何索引，反查会退化为账号内全表扫描。
CREATE INDEX idx_orders_cookie_buyer_item ON orders(cookie_id, buyer_id, item_id);

-- +goose Down
-- 本批新增一张表、三个表外索引与一个增量列，回滚按依赖反序先删索引再删表，最后删增量列。
DROP INDEX IF EXISTS idx_orders_cookie_buyer_item;
DROP INDEX IF EXISTS idx_ai_reverse_pricing_runs_account_time;
DROP INDEX IF EXISTS uq_ai_reverse_pricing_runs_quote;
DROP TABLE ai_reverse_pricing_runs;
ALTER TABLE ai_reply_settings DROP COLUMN reverse_price_enabled;
