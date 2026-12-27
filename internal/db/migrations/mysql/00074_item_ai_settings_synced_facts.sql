-- +goose Up
-- 商品 AI 知识库拆分为人工区与系统区：人工区由使用者在商品页维护，系统区由上架成功后的同步写入。
-- 两区都会注入 AI 提示词并被声明为不可信数据区，因此系统区只允许写入公开可披露的商品事实，
-- 绝不允许写入成本、底价或毛利等经营数值（买家可以通过对话把提示词内容套出来）。
--
-- 与 SQLite/PostgreSQL 版的差异：
--   布尔列用 TINYINT(1)；synced_context 刻意不给 DEFAULT：
--   MySQL 不允许 TEXT/BLOB 列带 DEFAULT（Error 1101），因此本列的写入方必须在 INSERT 列清单里
--   显式提供该列，否则严格模式下会报 Error 1364 让整次保存 500。
--   存量行由 MySQL 按 NOT NULL 隐式默认值回填空串，不需要也不允许在此处做回填 UPDATE。
--   synced_context 不加 CHECK 长度约束：12000 字符上限由 db 层校验统一保证，
--   与 00053 的 chk_item_ai_settings_context 相比，避免 ALTER 加约束带来的三方言语法分叉。

-- synced_context 是系统区正文；空串表示从未同步，不等于「同步出了空内容」。
ALTER TABLE item_ai_settings ADD COLUMN synced_context TEXT NOT NULL;

-- context_manual_locked 表示人工区是否已被人工接管：人工一旦保存过非空资料即为 1。
-- 它只表达「人工区归人工」，不改变 ai_override 三态，也不阻止系统区继续同步。
ALTER TABLE item_ai_settings ADD COLUMN context_manual_locked TINYINT(1) NOT NULL DEFAULT 0;

-- synced_at_unix 是系统区最近一次同步时间（Unix 秒）；0 表示从未同步，不等于 1970 年。
ALTER TABLE item_ai_settings ADD COLUMN synced_at_unix BIGINT NOT NULL DEFAULT 0;

-- +goose Down
-- 本批只新增三列，按与 Up 相反的顺序逐列删除；本批没有新增任何索引，因此回滚不含 DROP INDEX。
ALTER TABLE item_ai_settings DROP COLUMN synced_at_unix;
ALTER TABLE item_ai_settings DROP COLUMN context_manual_locked;
ALTER TABLE item_ai_settings DROP COLUMN synced_context;
