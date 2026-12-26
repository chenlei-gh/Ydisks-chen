-- +goose Up
-- 转卖工作台第六批：受控单品下架。
-- 给上架草稿补一个「平台下架完成时间」，让「已发布 → 已下架」成为可持久化、可回显的草稿事实，
-- 而不是只靠状态字符串推断。本列只由下架成功路径写入，任何其他路径都不得改写它。
-- 与 SQLite/PostgreSQL 版的差异：MySQL 的 DROP COLUMN 语法与另两方言一致，本批不涉及 TEXT 默认值限制，
-- 因此本批三方言语句完全相同。

-- 下架完成时间（Unix 秒）：**0 表示从未下架，不等于 1970 年**。
-- 平台返回成功后才写入，平台结果不确定时不写入（此时草稿进入 uncertain，由人工核对后再处理）。
-- 本批不新增索引、不加 CHECK：下架是人工单件操作，量级极小，索引只会拖慢写入；
-- 非负由应用层保证，按 00065–00069 惯例 MySQL 方言不写 CHECK。
ALTER TABLE resale_drafts ADD COLUMN delisted_at_unix BIGINT NOT NULL DEFAULT 0;

-- +goose Down
-- 本批无新索引，因此不需要 DROP INDEX。
ALTER TABLE resale_drafts DROP COLUMN delisted_at_unix;
