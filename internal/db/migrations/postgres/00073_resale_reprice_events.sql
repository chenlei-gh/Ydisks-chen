-- +goose Up
-- 转卖工作台第八批：受控在售改价的审计与频率统计表。
-- 超过压货天数自动降价时，每一次尝试（含被本地闸门拦下的）都必须留下一条审计事实：
-- 审计既是人工核对的依据，也是「同一账号两次平台改价的最小间隔」与「单账号单日上限」的权威数据源。
-- 频率闸门只统计真正联系过平台的事件，因此 platform_contacted 必须逐条如实记录，绝不能事后推断。
-- 与 SQLite/MySQL 版的差异：主键用 BIGSERIAL；布尔列用原生 BOOLEAN（仓储层按 bool 绑定与扫描，
-- 查询条件同样绑定 bool 而不是整数，否则 PostgreSQL 会因类型不匹配报错）；索引写在表定义之外。
-- 本批不加 CHECK、不加唯一约束、不加外键：
--   CHECK 会让三方言行为分叉，金额非负与 status 取值一律由应用层保证；
--   唯一约束会禁止同一商品多次改价，而受控降价本来就允许同一件货反复降；
--   外键会让「前置事实未确认」的审计行（purchase_id / draft_id 为 0）无法落库，
--   也会让删除用户时级联抹掉必须留存的审计事实。

-- 改价审计事件：追加式，只新增不覆盖。
-- cookie_id / item_id 只存平台标识本身，绝不存 Cookie、Token、签名或任何账号凭证。
-- 本表不存商品标题与描述正文，只存标识与金额，事件本身因此不含商品内容。
-- before_price_cents / after_price_cents / floor_price_cents 单位一律为分；
-- 0 表示「未取得可信事实」，不等于零元。
-- status 取值 applied / rejected / uncertain / skipped；取值合法性由应用层校验。
-- platform_contacted 表示本次尝试是否真的向平台发出了请求；skipped 为 false。
-- reason 是中文原因摘要，禁止含任何账号凭证或商品标题正文；空串表示调用方未给出原因。
-- created_at_unix 由应用层按注入时钟写入，本层不改写。
CREATE TABLE resale_reprice_events (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL,
    purchase_id BIGINT NOT NULL,
    draft_id BIGINT NOT NULL,
    cookie_id VARCHAR(128) NOT NULL,
    item_id VARCHAR(128) NOT NULL,
    before_price_cents BIGINT NOT NULL,
    after_price_cents BIGINT NOT NULL,
    floor_price_cents BIGINT NOT NULL,
    status VARCHAR(32) NOT NULL,
    platform_contacted BOOLEAN NOT NULL DEFAULT FALSE,
    reason VARCHAR(255) NOT NULL DEFAULT '',
    created_at_unix BIGINT NOT NULL
);
-- 频率统计按「账号 + 事件时间」扫描：最小间隔与单日上限都只数真正联系过平台的事件。
CREATE INDEX idx_resale_reprice_events_account_time ON resale_reprice_events(cookie_id, created_at_unix);
-- 审计列表按「用户 + 事件时间倒序」读取，索引覆盖该排序避免全表扫描。
CREATE INDEX idx_resale_reprice_events_user ON resale_reprice_events(user_id, created_at_unix);

-- +goose Down
-- 本批只新增一张表与两个表外索引，因此回滚先删索引再删表。
DROP INDEX IF EXISTS idx_resale_reprice_events_user;
DROP INDEX IF EXISTS idx_resale_reprice_events_account_time;
DROP TABLE resale_reprice_events;
