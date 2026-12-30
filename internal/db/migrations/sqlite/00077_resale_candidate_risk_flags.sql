-- +goose Up
-- 转卖工作台第十二批：卖家原文红旗信号持久化。
-- 红旗是「需要人工复核的提醒」而不是真伪结论：命中只说明原文出现该类措辞，卖家完全可能是在如实描述。
-- 红旗由应用层纯 Go 确定性规则从候选原文算出，**不依赖任何模型**，因此未配置 AI 时使用者仍能拿到避坑提醒。
-- 本批零平台请求：红旗只读已入库的原文，不发起任何网络调用。
-- 与 MySQL/PostgreSQL 版的差异：列类型用 TEXT 并保留 DEFAULT '[]'；本批不新增索引，因此没有方言间的索引形态差异。

-- 红旗列表的 JSON 文本：数组元素形状为 {rule_id, name, excerpt}，摘录必须是候选原文的连续子串。
-- **空数组必须写成 '[]' 而不是空串或 NULL**：响应契约要求 risk_flags 恒为数组，
-- 让历史行默认就是合法 JSON 可省掉适配器对「既非空串也非合法 JSON」的第三种分支。
-- 该列只保存规则元数据与原文摘录，绝不写入任何账号凭证、提示词或模型生成内容。
ALTER TABLE resale_candidates ADD COLUMN risk_flags_json TEXT NOT NULL DEFAULT '[]';

-- +goose Down
-- 本批无新索引，因此不需要 DROP INDEX。
ALTER TABLE resale_candidates DROP COLUMN risk_flags_json;
