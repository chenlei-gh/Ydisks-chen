-- +goose Up
-- 转卖工作台第二批：选品池候选。
-- 使用者粘贴整段原文入库，AI 解析结果以 JSON 文本原样保存，供四层筛选读取要价、成色与类目。
-- 金额一律以「分」为单位的整数保存；parsed_json 只保存解析出的商品字段，绝不含任何账号凭证。
-- 与 SQLite/MySQL 版的差异：主键用 BIGSERIAL；TEXT 列保留 DEFAULT ''；索引与外键分开写在表定义之外。

-- 选品池候选：选品是人的行为，因此按用户归属而不是按账号归属；
-- 候选不随账号删除而丢失，用户被删除时才级联清理。
-- decision 的取值（buy/watch/pass 或空串）由应用层 candidateDecisions 校验，
-- 本迁移不加 CHECK：MySQL 方言按 00065/00066 惯例不写 CHECK，只在两处方言加会让三方言行为分叉。
CREATE TABLE resale_candidates (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL,
    raw_text TEXT NOT NULL DEFAULT '',
    parsed_json TEXT NOT NULL DEFAULT '',
    decision TEXT NOT NULL DEFAULT '',
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0,
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);
-- 列表按「用户 + 创建时间倒序」读取，索引覆盖该排序避免全表扫描。
CREATE INDEX idx_resale_candidates_user_created ON resale_candidates(user_id, created_at_unix);

-- +goose Down
DROP INDEX idx_resale_candidates_user_created;
DROP TABLE resale_candidates;
