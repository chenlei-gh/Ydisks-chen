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
-- 与 SQLite/PostgreSQL 版的差异：主键用 BIGINT AUTO_INCREMENT；布尔列用 TINYINT(1)；
-- 索引写在表定义内（表内 KEY 随 DROP TABLE 自动消失，回滚不需要也不允许单独 DROP）；
-- TEXT 列不设默认值（MySQL 不允许）；orders 反查索引用列前缀，避免 utf8mb4 三列组合超出索引键长上限。

ALTER TABLE ai_reply_settings
    ADD COLUMN reverse_price_enabled TINYINT(1) NOT NULL DEFAULT 0;

CREATE TABLE ai_reverse_pricing_runs (
    id BIGINT AUTO_INCREMENT PRIMARY KEY,
    cookie_id VARCHAR(128) NOT NULL,
    quote_id BIGINT NOT NULL,
    chat_id VARCHAR(128) NOT NULL,
    buyer_id VARCHAR(128) NOT NULL,
    item_id VARCHAR(128) NOT NULL,
    order_id VARCHAR(128) NOT NULL,
    price_cents BIGINT NOT NULL,
    status VARCHAR(32) NOT NULL,
    error_message TEXT NOT NULL,
    created_at_unix BIGINT NOT NULL,
    UNIQUE KEY uq_ai_reverse_pricing_runs_quote (cookie_id, quote_id),
    KEY idx_ai_reverse_pricing_runs_account_time (cookie_id, created_at_unix)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- 未付款候选按「账号 + 买家 + 商品」反查；现状 buyer_id 没有任何索引，反查会退化为账号内全表扫描。
-- 三列都是 VARCHAR(255) utf8mb4，完整列长组合会顶到 InnoDB 索引键长上限，故取前缀；
-- 前缀索引仍可用于等值与 IN 匹配，完整列值由回表行校验，结果口径不变。
CREATE INDEX idx_orders_cookie_buyer_item ON orders(cookie_id(64), buyer_id(64), item_id(64));

-- +goose Down
-- 两个表内索引随 DROP TABLE 自动消失：单独 DROP 表内索引属多余，
-- 且当它是外键支撑索引时 MySQL 会以 Error 1553 拒绝，因此回滚只删表。
-- idx_orders_cookie_buyer_item 是表外 CREATE INDEX 创建的，MySQL 语法要求 DROP INDEX 必须带 ON <表名>。
DROP INDEX idx_orders_cookie_buyer_item ON orders;
DROP TABLE ai_reverse_pricing_runs;
ALTER TABLE ai_reply_settings DROP COLUMN reverse_price_enabled;
