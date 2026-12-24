-- +goose Up
-- 转卖工作台第三批：订单快递单号、验货记录、上架草稿。
-- 金额一律以「分」为单位的整数保存；图片只保存图片库主键，不保存外链 URL，也不保存图片字节。
-- 发货地八字段整体存成 location_json 文本列：本仓库此前没有任何经纬度列，
-- 沿用 00028 item_publish_batches.location_json 的 JSON 文本先例，避免首次引入三方言浮点列类型分叉；
-- 该列的编解码由 adapter 负责，db 层不解释字段含义。
-- 与 SQLite/PostgreSQL 版的差异：布尔列用 TINYINT(1)（与 00001 口径一致）；索引与外键写在表定义内；
-- TEXT 列不设默认值（MySQL 不允许）。

-- 订单快递单号与承运商：使用者手动填写的物流事实，门禁据此判断实物订单能否自动确认发货。
ALTER TABLE orders ADD COLUMN tracking_no VARCHAR(64) NOT NULL DEFAULT '';
ALTER TABLE orders ADD COLUMN carrier VARCHAR(64) NOT NULL DEFAULT '';

-- 验货记录：追加式事实记录，重复验货只能新增行，覆盖会毁掉证据；门禁读最新一条的结论。
-- 结论取值（pass/fail）由应用层校验，本方言不写 CHECK。
CREATE TABLE resale_inspections (
    id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    user_id BIGINT NOT NULL,
    purchase_id BIGINT NOT NULL,
    result VARCHAR(32) NOT NULL DEFAULT '',
    unboxed TINYINT(1) NOT NULL DEFAULT 0,
    accessories TEXT NOT NULL,
    serial_no VARCHAR(128) NOT NULL DEFAULT '',
    flaw_note TEXT NOT NULL,
    image_ids_json TEXT NOT NULL,
    inspected_at_unix BIGINT NOT NULL DEFAULT 0,
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    KEY idx_resale_inspections_purchase (purchase_id, id),
    CONSTRAINT fk_resale_inspections_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
    CONSTRAINT fk_resale_inspections_purchase FOREIGN KEY (purchase_id) REFERENCES resale_purchases(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- 上架草稿：验货通过后生成，人工审核后复用既有单品发布上架；草稿本身不触发任何平台请求。
-- 草稿状态只有 draft（可编辑）、published（已上架，锁定）、uncertain（远端结果不确定，永久禁止自动重放），
-- 取值由应用层校验，本方言不写 CHECK。
CREATE TABLE resale_drafts (
    id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    user_id BIGINT NOT NULL,
    purchase_id BIGINT NOT NULL,
    listed_cookie_id VARCHAR(128) NOT NULL DEFAULT '',
    title VARCHAR(255) NOT NULL DEFAULT '',
    description TEXT NOT NULL,
    price_cents BIGINT NOT NULL DEFAULT 0,
    original_price_cents BIGINT NOT NULL DEFAULT 0,
    quantity INT NOT NULL DEFAULT 1,
    postage_mode VARCHAR(32) NOT NULL DEFAULT '',
    postage_cents BIGINT NOT NULL DEFAULT 0,
    location_json TEXT NOT NULL,
    cat_id VARCHAR(128) NOT NULL DEFAULT '',
    cat_name VARCHAR(128) NOT NULL DEFAULT '',
    channel_category_id VARCHAR(128) NOT NULL DEFAULT '',
    tb_category_id VARCHAR(128) NOT NULL DEFAULT '',
    image_ids_json TEXT NOT NULL,
    status VARCHAR(32) NOT NULL DEFAULT 'draft',
    published_item_id VARCHAR(128) NOT NULL DEFAULT '',
    published_item_url VARCHAR(1024) NOT NULL DEFAULT '',
    created_at_unix BIGINT NOT NULL DEFAULT 0,
    updated_at_unix BIGINT NOT NULL DEFAULT 0,
    KEY idx_resale_drafts_user_created (user_id, created_at_unix),
    KEY idx_resale_drafts_purchase (purchase_id),
    CONSTRAINT fk_resale_drafts_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
    CONSTRAINT fk_resale_drafts_purchase FOREIGN KEY (purchase_id) REFERENCES resale_purchases(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- +goose Down
DROP TABLE resale_drafts;
DROP TABLE resale_inspections;
ALTER TABLE orders DROP COLUMN carrier;
ALTER TABLE orders DROP COLUMN tracking_no;
