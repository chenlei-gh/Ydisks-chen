-- +goose Up
-- item_info 增加 postage_mode 列记录商品邮费模式（''=未标记/未知、none=无需邮寄、free=包邮、fixed=固定邮费、distance=按距离计费）。
-- 严格安全确认发货门禁据此判定非明确 none 的商品不得调用虚拟确认发货接口 consign.dummy。
ALTER TABLE item_info ADD COLUMN postage_mode VARCHAR(16) NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE item_info DROP COLUMN postage_mode;
