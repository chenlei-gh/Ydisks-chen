-- +goose Up
-- 转卖工作台第三批：订单快递单号、验货记录、上架草稿。
-- 金额一律以「分」为单位的整数保存；图片只保存图片库主键，不保存外链 URL，也不保存图片字节。
-- 发货地八字段整体存成 location_json 文本列：本仓库此前没有任何经纬度列，
-- 沿用 00028 item_publish_batches.location_json 的 JSON 文本先例，避免首次引入三方言浮点列类型分叉；
-- 该列的编解码由 adapter 负责，db 层不解释字段含义。
-- 与 SQLite/MySQL 版的差异：主键用 BIGSERIAL；布尔列用 INTEGER 0/1（与 00001 口径一致，pgx 对原生 BOOLEAN 严格按 bool 读写）；
-- TEXT 列保留 DEFAULT ''；索引与外键分开写在表定义之外。

-- 订单快递单号与承运商：使用者手动填写的物流事实，门禁据此判断实物订单能否自动确认发货。
ALTER TABLE orders ADD COLUMN tracking_no TEXT NOT NULL DEFAULT '';
ALTER TABLE orders ADD COLUMN carrier TEXT NOT NULL DEFAULT '';

-- 验货记录：追加式事实记录，重复验货只能新增行，覆盖会毁掉证据；门禁读最新一条的结论。
-- 结论取值（pass/fail）由应用层校验，本迁移不加 CHECK：
-- MySQL 方言按 00065/00066/00067 惯例不写 CHECK，只在两处方言加会让三方言行为分叉。
CREATE TABLE resale_inspections (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL,
    purchase_id BIGINT NOT NULL,
    result TEXT NOT NULL DEFAULT '',
    unboxed INTEGER NOT NULL DEFAULT 0,
    accessories TEXT NOT NULL DEFAULT '',
    serial_no TEXT NOT NULL DEFAULT '',
    flaw_note TEXT NOT NULL DEFAULT '',
    image_ids_json TEXT NOT NULL DEFAULT '',
    inspected_at_unix BIGINT NOT NULL DEFAULT 0,
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
    FOREIGN KEY (purchase_id) REFERENCES resale_purchases(id) ON DELETE CASCADE
);
-- 门禁与草稿生成都要读「某采购单最新一条验货」，索引覆盖 (purchase_id, id) 让该读取不必全表扫描。
CREATE INDEX idx_resale_inspections_purchase ON resale_inspections(purchase_id, id);

-- 上架草稿：验货通过后生成，人工审核后复用既有单品发布上架；草稿本身不触发任何平台请求。
-- 草稿状态只有 draft（可编辑）、published（已上架，锁定）、uncertain（远端结果不确定，永久禁止自动重放），
-- 取值由应用层校验，本迁移不加 CHECK。
CREATE TABLE resale_drafts (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL,
    purchase_id BIGINT NOT NULL,
    listed_cookie_id TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    price_cents BIGINT NOT NULL DEFAULT 0,
    original_price_cents BIGINT NOT NULL DEFAULT 0,
    quantity INTEGER NOT NULL DEFAULT 1,
    postage_mode TEXT NOT NULL DEFAULT '',
    postage_cents BIGINT NOT NULL DEFAULT 0,
    location_json TEXT NOT NULL DEFAULT '',
    cat_id TEXT NOT NULL DEFAULT '',
    cat_name TEXT NOT NULL DEFAULT '',
    channel_category_id TEXT NOT NULL DEFAULT '',
    tb_category_id TEXT NOT NULL DEFAULT '',
    image_ids_json TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'draft',
    published_item_id TEXT NOT NULL DEFAULT '',
    published_item_url TEXT NOT NULL DEFAULT '',
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0,
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
    FOREIGN KEY (purchase_id) REFERENCES resale_purchases(id) ON DELETE CASCADE
);
-- 列表按「用户 + 创建时间倒序」读取，索引覆盖该排序避免全表扫描。
CREATE INDEX idx_resale_drafts_user_created ON resale_drafts(user_id, created_at_unix);
-- 按采购单反查草稿（生成前判断是否已有草稿、发布后收口采购单上架信息）。
CREATE INDEX idx_resale_drafts_purchase ON resale_drafts(purchase_id);

-- +goose Down
DROP INDEX idx_resale_drafts_purchase;
DROP INDEX idx_resale_drafts_user_created;
DROP TABLE resale_drafts;
DROP INDEX idx_resale_inspections_purchase;
DROP TABLE resale_inspections;
ALTER TABLE orders DROP COLUMN carrier;
ALTER TABLE orders DROP COLUMN tracking_no;
