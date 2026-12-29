-- +goose Up
-- 转卖工作台第十一批：转卖 AI 用户级用量账本与预算计数器。
-- 选品解析与上架写稿只持有使用者身份，没有账号上下文：既有账号级 ai_usage_records / ai_budget_counters
-- 都以 cookie_id 为外键，直接写入会因缺少账号行而外键失败，账号级聚合也必须 JOIN cookies 才取得到数据。
-- 因此本迁移新建两张以 user_id 为归属的独立表，与账号级两表语义隔离：
-- 「转卖花了多少」与「账号回复花了多少」各自可回答，不混在同一张表里。
-- 账本只保存模型提供商、模型名、任务类型、Token 与耗时，绝不保存提示词、响应正文或 API Key。
-- 与 MySQL/PostgreSQL 版的差异：索引与外键分开写在表定义之外。

-- 转卖 AI 用量账本：主键归属使用者，随使用者删除级联清理。
-- task_type 只登记转卖自有取值（resale_parse / resale_draft），不复用账号级 text/vision/intent 白名单，
-- 避免用户级与账号级语义混在一张表导致预算口径无法回答。
CREATE TABLE resale_ai_usage_records (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER NOT NULL,
    provider TEXT NOT NULL DEFAULT '',
    model TEXT NOT NULL,
    task_type TEXT NOT NULL,
    prompt_tokens BIGINT NOT NULL DEFAULT 0,
    completion_tokens BIGINT NOT NULL DEFAULT 0,
    total_tokens BIGINT NOT NULL DEFAULT 0,
    duration_ms BIGINT NOT NULL DEFAULT 0,
    status TEXT NOT NULL,
    error_kind TEXT NOT NULL DEFAULT '',
    usage_date TEXT NOT NULL,
    created_at_unix BIGINT NOT NULL,
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);
-- 按「使用者 + 日期」读取某人的转卖用量，索引覆盖该过滤避免全表扫描。
CREATE INDEX idx_resale_ai_usage_user_date ON resale_ai_usage_records(user_id, usage_date);
-- 按日期做全局统计（运维巡检），与使用者维度互相独立。
CREATE INDEX idx_resale_ai_usage_date ON resale_ai_usage_records(usage_date);

-- 转卖 AI 预算计数器：按使用者、作用域类型和作用域标识累计。
-- scope_id 只保存会话/请求标识或其哈希，不保存粘贴原文、提示词或任何凭证。
-- 四个上限默认不写入本表：上限由应用层注入，全部为 0 时表示不受限。
CREATE TABLE resale_ai_budget_counters (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER NOT NULL,
    scope_type TEXT NOT NULL,
    scope_id TEXT NOT NULL DEFAULT '',
    calls INTEGER NOT NULL DEFAULT 0,
    duration_ms BIGINT NOT NULL DEFAULT 0,
    reserved_ms BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0,
    UNIQUE (user_id, scope_type, scope_id),
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);

-- +goose Down
-- 回滚顺序：先删表外索引再删表（表外索引不随 DROP TABLE 消失，留着会让重新升级因索引已存在而失败）。
-- 预算表没有表外索引，直接删表即可。
DROP INDEX idx_resale_ai_usage_date;
DROP INDEX idx_resale_ai_usage_user_date;
DROP TABLE resale_ai_usage_records;
DROP TABLE resale_ai_budget_counters;
