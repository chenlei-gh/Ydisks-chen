-- +goose Up
-- 转卖工作台第五批：打通「行情样本 → 选品池 → 采购单」闭环、接通四层筛选规则、落库草稿写稿降级原因。
-- 金额一律以「分」为单位的整数保存；本批不新增任何平台请求，只读写本地事实。
-- 与 SQLite/MySQL 版的差异：主键用 BIGSERIAL；布尔列用 INTEGER 0/1（与 00001 口径一致，pgx 对原生 BOOLEAN 严格按 bool 读写）；
-- TEXT 列保留 DEFAULT ''；索引写在表定义之外；不写 CHECK（沿用 00065–00069 三方言一致口径，取值合法性由应用层校验）。
-- 本批不新增任何布尔列，避免在原生 BOOLEAN（00066）与 INTEGER（00069）之外引入第三种写法。

-- 采购单来源候选：0 表示无关联（手工建立或迁移前的历史行）。
-- 本列刻意不加外键：0 不是合法外键值，加外键会让手工采购单无法落库；
-- 同时候选可被删除而采购单是已成交的财务事实，不得因删候选而级联影响。
-- 归属校验由应用层负责：转采购时必须确认候选属于当前用户。
ALTER TABLE resale_purchases ADD COLUMN candidate_id BIGINT NOT NULL DEFAULT 0;
-- 按候选反查采购单：复盘筛选结论命中率与实际周转时使用。
CREATE INDEX idx_resale_purchases_candidate ON resale_purchases(candidate_id);

-- 写稿降级原因：AI 未配置或写稿失败时，草稿标题/描述由调用方兜底，本列记录降级事实供前端回显。
-- 空串表示未降级。内容来自外部错误，必须裁剪长度且绝不含任何凭证。
ALTER TABLE resale_drafts ADD COLUMN write_degraded_reason TEXT NOT NULL DEFAULT '';

-- 四层筛选规则落库：此前 market.go 硬编码 ScreeningRules{CostSettings: settings}，规则配置实际不可用。
-- 四张关键词表以 JSON 数组文本保存，NULL 表示不限制（与既有「不限制」行为一致）。
-- JSON 编解码在 adapter 层完成，解码失败必须报错，不得静默回退为空——否则护栏会被悄悄关掉。
ALTER TABLE resale_cost_settings ADD COLUMN allowed_categories_json TEXT;
ALTER TABLE resale_cost_settings ADD COLUMN banned_brand_keywords_json TEXT;
ALTER TABLE resale_cost_settings ADD COLUMN require_qualified_json TEXT;
ALTER TABLE resale_cost_settings ADD COLUMN virtual_keywords_json TEXT;
-- 买入价上限（分）：0 表示不限制。
ALTER TABLE resale_cost_settings ADD COLUMN max_buy_price_cents BIGINT NOT NULL DEFAULT 0;
-- 最低毛利（分）：0 表示只用默认目标毛利，不额外抬高最高可出价。
ALTER TABLE resale_cost_settings ADD COLUMN min_profit_cents BIGINT NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE resale_cost_settings DROP COLUMN min_profit_cents;
ALTER TABLE resale_cost_settings DROP COLUMN max_buy_price_cents;
ALTER TABLE resale_cost_settings DROP COLUMN virtual_keywords_json;
ALTER TABLE resale_cost_settings DROP COLUMN require_qualified_json;
ALTER TABLE resale_cost_settings DROP COLUMN banned_brand_keywords_json;
ALTER TABLE resale_cost_settings DROP COLUMN allowed_categories_json;
ALTER TABLE resale_drafts DROP COLUMN write_degraded_reason;
DROP INDEX IF EXISTS idx_resale_purchases_candidate;
ALTER TABLE resale_purchases DROP COLUMN candidate_id;
