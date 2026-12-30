-- +goose Up
-- 转卖工作台第十二批：卖家原文红旗信号持久化。
-- 红旗是「需要人工复核的提醒」而不是真伪结论：命中只说明原文出现该类措辞，卖家完全可能是在如实描述。
-- 红旗由应用层纯 Go 确定性规则从候选原文算出，**不依赖任何模型**，因此未配置 AI 时使用者仍能拿到避坑提醒。
-- 本批零平台请求：红旗只读已入库的原文，不发起任何网络调用。
-- 与 SQLite/PostgreSQL 版的差异：列类型用 LONGTEXT 且**不带 DEFAULT**。
-- MySQL 不允许 TEXT 系列列带 DEFAULT（会报 Error 1101），因此本方言按 00001 的 parsed_json、00006 的 images_json
-- 惯例写 LONGTEXT NOT NULL；历史行由 ALTER 隐式补成空串，由适配器层归一为空数组。

-- 红旗列表的 JSON 文本：数组元素形状为 {rule_id, name, excerpt}，摘录必须是候选原文的连续子串。
-- 该列只保存规则元数据与原文摘录，绝不写入任何账号凭证、提示词或模型生成内容。
ALTER TABLE resale_candidates ADD COLUMN risk_flags_json LONGTEXT NOT NULL;

-- +goose Down
-- 本批无新索引，因此不需要 DROP INDEX。
ALTER TABLE resale_candidates DROP COLUMN risk_flags_json;
