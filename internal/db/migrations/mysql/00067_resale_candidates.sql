-- +goose Up
-- 转卖工作台第二批：选品池候选。
-- 使用者粘贴整段原文入库，AI 解析结果以 JSON 文本原样保存，供四层筛选读取要价、成色与类目。
-- 金额一律以「分」为单位的整数保存；parsed_json 只保存解析出的商品字段，绝不含任何账号凭证。
-- 与 SQLite/PostgreSQL 版的差异：索引与外键写在表定义内；TEXT 列不设默认值（MySQL 不允许）；
-- 结论列用 VARCHAR(32)，与 00065 的 status 列保持同一方言口径。

-- 选品池候选：选品是人的行为，因此按用户归属而不是按账号归属；
-- 候选不随账号删除而丢失，用户被删除时才级联清理。
-- decision 的取值（buy/watch/pass 或空串）由应用层 candidateDecisions 校验，本方言不写 CHECK。
CREATE TABLE resale_candidates (
    id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    user_id BIGINT NOT NULL,
    raw_text TEXT NOT NULL,
    parsed_json TEXT NOT NULL,
    decision VARCHAR(32) NOT NULL DEFAULT '',
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0,
    KEY idx_resale_candidates_user_created (user_id, created_at_unix),
    CONSTRAINT fk_resale_candidates_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- +goose Down
-- 本方言索引写在表定义内，随 DROP TABLE 一起消失，Down 段不得单独 DROP INDEX：
-- idx_resale_candidates_user_created 以 user_id 为首列，是 fk_resale_candidates_user 的唯一支撑索引，
-- MySQL 会以 Error 1553 拒绝单独删除它（该错误使本迁移在 MySQL 上无法回滚）。
DROP TABLE resale_candidates;
