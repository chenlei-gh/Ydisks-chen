-- +goose Up
-- 转卖工作台第十一批：转卖 AI 用户级用量账本与预算计数器。
-- 选品解析与上架写稿只持有使用者身份，没有账号上下文：既有账号级 ai_usage_records / ai_budget_counters
-- 都以 cookie_id 为外键，直接写入会因缺少账号行而外键失败，账号级聚合也必须 JOIN cookies 才取得到数据。
-- 因此本迁移新建两张以 user_id 为归属的独立表，与账号级两表语义隔离：
-- 「转卖花了多少」与「账号回复花了多少」各自可回答，不混在同一张表里。
-- 账本只保存模型提供商、模型名、任务类型、Token 与耗时，绝不保存提示词、响应正文或 API Key。
-- 与 SQLite/PostgreSQL 版的差异：索引与外键写在表定义内；本表没有 TEXT 列，因此不涉及 MySQL 的 TEXT 默认值限制。

-- 转卖 AI 用量账本：主键归属使用者，随使用者删除级联清理。
-- task_type 只登记转卖自有取值（resale_parse / resale_draft），不复用账号级 text/vision/intent 白名单，
-- 避免用户级与账号级语义混在一张表导致预算口径无法回答。
CREATE TABLE resale_ai_usage_records (
    id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    user_id BIGINT NOT NULL,
    provider VARCHAR(255) NOT NULL DEFAULT '',
    model VARCHAR(255) NOT NULL,
    task_type VARCHAR(16) NOT NULL,
    prompt_tokens BIGINT NOT NULL DEFAULT 0,
    completion_tokens BIGINT NOT NULL DEFAULT 0,
    total_tokens BIGINT NOT NULL DEFAULT 0,
    duration_ms BIGINT NOT NULL DEFAULT 0,
    status VARCHAR(16) NOT NULL,
    error_kind VARCHAR(64) NOT NULL DEFAULT '',
    usage_date CHAR(10) NOT NULL,
    created_at_unix BIGINT NOT NULL,
    INDEX idx_resale_ai_usage_user_date (user_id, usage_date),
    INDEX idx_resale_ai_usage_date (usage_date),
    CONSTRAINT fk_resale_ai_usage_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- 转卖 AI 预算计数器：按使用者、作用域类型和作用域标识累计。
-- scope_id 只保存会话/请求标识或其哈希，不保存粘贴原文、提示词或任何凭证。
-- 四个上限默认不写入本表：上限由应用层注入，全部为 0 时表示不受限。
CREATE TABLE resale_ai_budget_counters (
    id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    user_id BIGINT NOT NULL,
    scope_type VARCHAR(16) NOT NULL,
    scope_id VARCHAR(128) NOT NULL DEFAULT '',
    calls INT NOT NULL DEFAULT 0,
    duration_ms BIGINT NOT NULL DEFAULT 0,
    reserved_ms BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0,
    UNIQUE KEY uk_resale_ai_budget_scope (user_id, scope_type, scope_id),
    CONSTRAINT fk_resale_ai_budget_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- +goose Down
-- 本方言索引写在表定义内，随 DROP TABLE 一起消失，Down 段不得单独 DROP INDEX：
-- idx_resale_ai_usage_user_date 与 uk_resale_ai_budget_scope 都以 user_id 为首列，
-- 是两个外键的唯一支撑索引，MySQL 会以 Error 1553 拒绝单独删除它们（该错误使本迁移在 MySQL 上无法回滚）。
DROP TABLE resale_ai_usage_records;
DROP TABLE resale_ai_budget_counters;
