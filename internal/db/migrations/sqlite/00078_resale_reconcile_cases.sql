-- +goose Up
-- 转卖工作台第十三批：自动成交与退款退货的人工核对待办表。
-- 只在用户显式开启自动对账开关后由本地已提交订单状态变化产生；默认关闭且不回溯历史订单。
-- 与 MySQL/PostgreSQL 版的差异：主键用 INTEGER PRIMARY KEY AUTOINCREMENT；索引写在表定义之外。
-- 本批不加 CHECK、不加外键：
--   CHECK 会让三方言行为分叉，status 与 case_type 取值合法性一律由应用层校验；
--   外键会让采购单或销售单后续归档/删除时级联抹掉必须留存的人工核对依据。
-- 唯一约束仅加在可空的 active_key 上（uk_resale_reconcile_active）：
--   未结案时 active_key = "<user_id>:<case_type>:<order_id>"，保证同一订单同一待办类别最多一条 pending；
--   人工结案后 active_key 置 NULL，三方言唯一索引均允许多个 NULL，从而释放后续新待办的唯一键。

-- 对账待办：只记录标识、金额（分）与中文原因摘要，绝不保存 Cookie、Token 或平台凭证。
-- cookie_id / item_id 只存平台标识本身；purchase_id / sale_id 为 0 表示尚无对应本地单据。
-- active_key 可空且无默认值：pending 时非空，resolved / dismissed 时置 NULL。
-- reason 为中文原因摘要（不超过 255 个字符），不含凭证或商品正文。
CREATE TABLE resale_reconcile_cases (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id BIGINT NOT NULL,
    case_type VARCHAR(32) NOT NULL,
    order_id VARCHAR(128) NOT NULL,
    cookie_id VARCHAR(128) NOT NULL DEFAULT '',
    item_id VARCHAR(128) NOT NULL DEFAULT '',
    purchase_id BIGINT NOT NULL DEFAULT 0,
    sale_id BIGINT NOT NULL DEFAULT 0,
    order_status VARCHAR(32) NOT NULL DEFAULT '',
    amount_cents BIGINT NOT NULL DEFAULT 0,
    reason VARCHAR(255) NOT NULL DEFAULT '',
    status VARCHAR(16) NOT NULL DEFAULT 'pending',
    active_key VARCHAR(191) NULL,
    created_at_unix BIGINT NOT NULL,
    updated_at_unix BIGINT NOT NULL
);
-- 同一未结案业务键只允许一条 pending 待办；结案置 NULL 后由三方言唯一索引自动放行新待办。
CREATE UNIQUE INDEX uk_resale_reconcile_active ON resale_reconcile_cases(active_key);
-- 面板按「用户 + 状态 + 最近更新时间倒序」读取，索引覆盖该过滤与排序避免全表扫描。
CREATE INDEX idx_resale_reconcile_user_status ON resale_reconcile_cases(user_id, status, updated_at_unix);

-- +goose Down
-- 本批只新增一张表与两个表外索引，因此回滚先删索引再删表。
DROP INDEX idx_resale_reconcile_user_status;
DROP INDEX uk_resale_reconcile_active;
DROP TABLE resale_reconcile_cases;
