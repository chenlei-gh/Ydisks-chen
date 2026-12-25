-- +goose Up
-- 转卖工作台第七批：双向残值区间。
-- 给选品池候选补一个「人工录入的回收底价」，与行情中位价并列展示，让使用者同时看到卖出侧预期与最坏情况残值。
-- 本批零平台请求：底价完全由使用者录入，系统不做任何估算、推断或跨平台抓取。
-- 与 SQLite/PostgreSQL 版的差异：来源说明用 VARCHAR(64) NOT NULL DEFAULT ''。
-- MySQL 不允许 TEXT 列带 DEFAULT（会报 Error 1101），因此本方言用 VARCHAR，与 00065 的 status、00066 的 keyword 同口径。

-- 回收底价（分）：**0 表示未录入，不等于零元**。零元回收底价在业务上无意义（真要免费处理就不必录入），
-- 因此 0 一律解释为「未录入」，前端必须显示「未录入回收底价」而不是「0.00 元」。
-- 非负由应用层校验，本迁移不加 CHECK：MySQL 方言按 00065–00069 惯例不写 CHECK，只在两处方言加会让三方言行为分叉。
ALTER TABLE resale_candidates ADD COLUMN resale_floor_cents BIGINT NOT NULL DEFAULT 0;
-- 底价来源说明：记录使用者凭什么给出这个残值（线下询价、经验值、保值认知等），空串表示未录入。
-- 长度上限 64 与应用层裁剪上限一致；内容来自使用者自由输入，绝不含任何账号凭证。
ALTER TABLE resale_candidates ADD COLUMN resale_floor_source VARCHAR(64) NOT NULL DEFAULT '';

-- +goose Down
-- 本批无新索引，因此不需要 DROP INDEX；列按 Up 的相反顺序删除。
ALTER TABLE resale_candidates DROP COLUMN resale_floor_source;
ALTER TABLE resale_candidates DROP COLUMN resale_floor_cents;
