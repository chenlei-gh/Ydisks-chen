-- +goose Up
-- 转卖工作台第四批：销售单、退货对账、上架时间与压货阈值。
-- 金额一律以「分」为单位的整数保存；本批不新增任何平台请求，只读写本地事实。
-- 与 SQLite/MySQL 版的差异：主键用 BIGSERIAL；布尔列用 INTEGER 0/1（与 00001 口径一致，pgx 对原生 BOOLEAN 严格按 bool 读写）；
-- TEXT 列保留 DEFAULT ''；索引写在表定义之外。

-- 上架时间：压货天数必须从上架算起，而不是从创建时间算起。
-- 0 表示未上架或迁移前上架的历史行，一律不计入压货，也不得按 created_at_unix 顶替。
ALTER TABLE resale_purchases ADD COLUMN listed_at_unix BIGINT NOT NULL DEFAULT 0;

-- 压货天数阈值：0 表示不提醒；阈值只用于提示，系统不调用任何改价接口。
ALTER TABLE resale_cost_settings ADD COLUMN pressure_days INTEGER NOT NULL DEFAULT 0;

-- 销售单：按 orders.(cookie_id,item_id) 与采购单的上架账号、上架商品关联。
-- 采购单与销售单是一对多（同一件货可能退货后重新上架再成交），因此不把销售单压成采购单的一列。
-- order_id 必填且唯一：同一笔订单只能登记一条销售单，防止重复记账。
-- amount_cents 是成交金额，单位为分；quantity 保留订单数量原文，不参与任何算术。
-- returned 标记该销售单是否已发生卖出退货；毛利口径只统计未退货的成交。
CREATE TABLE resale_sales (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL,
    purchase_id BIGINT NOT NULL,
    order_id TEXT NOT NULL,
    cookie_id TEXT NOT NULL DEFAULT '',
    item_id TEXT NOT NULL DEFAULT '',
    amount_cents BIGINT NOT NULL DEFAULT 0,
    quantity TEXT NOT NULL DEFAULT '',
    order_status TEXT NOT NULL DEFAULT '',
    returned INTEGER NOT NULL DEFAULT 0,
    sold_at_unix BIGINT NOT NULL DEFAULT 0,
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0,
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
    FOREIGN KEY (purchase_id) REFERENCES resale_purchases(id) ON DELETE CASCADE
);
-- 看板按时间读取销售单，索引覆盖「用户 + 成交时间」。
CREATE INDEX idx_resale_sales_user_sold ON resale_sales(user_id, sold_at_unix);
-- 按采购单反查销售单（登记前判断是否已售、毛利核算按采购单聚合）。
CREATE INDEX idx_resale_sales_purchase ON resale_sales(purchase_id);
-- 同一笔订单只能登记一条销售单。
CREATE UNIQUE INDEX uk_resale_sales_order ON resale_sales(order_id);

-- 退货对账：卖出退货与买入退款都落到同一件货上，因此以 purchase_id 为归属键，允许同一采购单多条记录。
-- sale_id 在卖出退货时指向销售单主键，买入退款时为 0；本列刻意不加外键——
-- 买入退款没有销售单，而 0 不是合法外键值，加外键会让买入退款无法落库。
-- 列类型必须与 resale_sales.id 一致（整数），否则按销售单关联要靠隐式类型转换，
-- 也会与本仓库「0 表示未填写」的既有惯例（bought_at_unix / inspected_at_unix / listed_at_unix）分叉。
-- kind 取值 sell_return / buy_refund；responsibility 取值 seller / buyer / carrier / platform；
-- 取值合法性由应用层校验，本迁移不加 CHECK（沿用 00065–00068 三方言一致口径）。
-- actual_loss_cents 由使用者填写：图片与文本判断不出货损，系统不得替使用者编造损失额。
CREATE TABLE resale_returns (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL,
    purchase_id BIGINT NOT NULL,
    sale_id BIGINT NOT NULL DEFAULT 0,
    kind TEXT NOT NULL DEFAULT '',
    responsibility TEXT NOT NULL DEFAULT '',
    refund_cents BIGINT NOT NULL DEFAULT 0,
    actual_loss_cents BIGINT NOT NULL DEFAULT 0,
    note TEXT NOT NULL DEFAULT '',
    occurred_at_unix BIGINT NOT NULL DEFAULT 0,
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
    FOREIGN KEY (purchase_id) REFERENCES resale_purchases(id) ON DELETE CASCADE
);
-- 同一件货的退货对账按采购单读取。
CREATE INDEX idx_resale_returns_purchase ON resale_returns(purchase_id);

-- 候选订单按上架账号与上架商品本地反查；现有索引只覆盖 cookie_id，按商品反查会退化为扫描。
CREATE INDEX idx_orders_cookie_item ON orders(cookie_id, item_id);

-- +goose Down
DROP INDEX IF EXISTS idx_orders_cookie_item;
DROP INDEX IF EXISTS idx_resale_returns_purchase;
DROP TABLE resale_returns;
DROP INDEX IF EXISTS uk_resale_sales_order;
DROP INDEX IF EXISTS idx_resale_sales_purchase;
DROP INDEX IF EXISTS idx_resale_sales_user_sold;
DROP TABLE resale_sales;
ALTER TABLE resale_cost_settings DROP COLUMN pressure_days;
ALTER TABLE resale_purchases DROP COLUMN listed_at_unix;
