-- +goose Up
-- 转卖工作台第十五批：每日 AI 经营简报运行台账与行情去噪中位数摘要批次表。
-- 简报运行表按 (user_id, run_key) 唯一幂等；去噪批次表按 (user_id, keyword, latest_sampled_at_unix) 唯一幂等，只追加摘要，不存商品标题或正文明细。
-- 与 SQLite/PostgreSQL 版的差异：自增主键用 BIGINT AUTO_INCREMENT；布尔列用 TINYINT(1)；
-- 索引写在表定义内（回滚只 DROP TABLE，不单独 DROP 表内索引）。
-- 本批新增表不加 CHECK、不加外键，理由与 SQLite 版一致。

-- 每日简报运行记录：保存每次定时或手动生成的状态、窗口边界、正文与聚合指标 JSON；正文与 metrics_json 在 INSERT 时由代码显式写入。
CREATE TABLE resale_daily_brief_runs (
    id BIGINT AUTO_INCREMENT PRIMARY KEY,
    user_id BIGINT NOT NULL,
    run_key VARCHAR(64) NOT NULL,
    run_date VARCHAR(10) NOT NULL,
    trigger_source VARCHAR(16) NOT NULL,
    status VARCHAR(16) NOT NULL,
    window_start_unix BIGINT NOT NULL DEFAULT 0,
    window_end_unix BIGINT NOT NULL DEFAULT 0,
    seven_day_start_unix BIGINT NOT NULL DEFAULT 0,
    seven_day_end_unix BIGINT NOT NULL DEFAULT 0,
    text_source VARCHAR(8) NOT NULL DEFAULT 'rule',
    title VARCHAR(255) NOT NULL DEFAULT '',
    body TEXT NOT NULL,
    metrics_json TEXT NOT NULL,
    ai_note VARCHAR(255) NOT NULL DEFAULT '',
    channel_count BIGINT NOT NULL DEFAULT 0,
    notified TINYINT(1) NOT NULL DEFAULT 0,
    error_kind VARCHAR(64) NOT NULL DEFAULT '',
    attempt_count BIGINT NOT NULL DEFAULT 0,
    started_at_unix BIGINT NOT NULL DEFAULT 0,
    finished_at_unix BIGINT NOT NULL DEFAULT 0,
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0,
    UNIQUE KEY uk_resale_daily_brief_user_run_key (user_id, run_key),
    KEY idx_resale_daily_brief_user_created (user_id, created_at_unix, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- 行情去噪批次中位数摘要：只保存每次去噪的中位数、样本计数与降级标记，供低频 BOCPD 只读观察；绝不改写 resale_market_samples。
CREATE TABLE resale_market_denoise_batches (
    id BIGINT AUTO_INCREMENT PRIMARY KEY,
    user_id BIGINT NOT NULL,
    keyword VARCHAR(191) NOT NULL,
    sample_count BIGINT NOT NULL DEFAULT 0,
    kept_count BIGINT NOT NULL DEFAULT 0,
    median_cents BIGINT NOT NULL DEFAULT 0,
    latest_sampled_at_unix BIGINT NOT NULL DEFAULT 0,
    degraded TINYINT(1) NOT NULL DEFAULT 0,
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    UNIQUE KEY uk_resale_denoise_batch_unique (user_id, keyword, latest_sampled_at_unix),
    KEY idx_resale_denoise_batch_user_kw (user_id, keyword, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- +goose Down
DROP TABLE resale_market_denoise_batches;
DROP TABLE resale_daily_brief_runs;
