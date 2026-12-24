package db

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"
)

// resaleSalesReturnsMigrationVersion 是第四批迁移（00069）的编号；回滚与重升级都围绕该编号精确操作。
const resaleSalesReturnsMigrationVersion = 69

// resaleSalesReturnsIndexExists 判断 SQLite 库中是否存在指定名称的索引；供迁移升级与回滚两个方向断言。
func resaleSalesReturnsIndexExists(t *testing.T, db *sql.DB, indexName string) bool {
	t.Helper()
	// name 保存查询到的索引名；查询无行时表示索引不存在。
	var name string
	// err 保存索引查询错误；查不到索引不是测试失败，由调用方断言。
	err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type='index' AND name=?`, indexName).Scan(&name)
	if err != nil {
		return false
	}
	return name == indexName
}

// assertResaleSalesReturnsSchema 断言第四批迁移在 SQLite 库中的表、列与索引是否处于已应用状态。
// present 为 true 时断言全部存在，为 false 时断言全部消失，用于升级与回滚两个方向的核对。
func assertResaleSalesReturnsSchema(t *testing.T, db *sql.DB, present bool) {
	t.Helper()
	// tables 是本批新建的两张表名。
	tables := []string{"resale_sales", "resale_returns"}
	// table 是当前待核对的表名。
	for _, table := range tables {
		if tableExists(t, db, table) != present {
			t.Fatalf("表 %s 的存在状态应为 %v", table, present)
		}
	}
	// indexNames 是本批创建的全部索引名；订单联合索引随本批一起创建与回滚。
	indexNames := []string{
		"idx_resale_sales_user_sold", "idx_resale_sales_purchase", "uk_resale_sales_order",
		"idx_resale_returns_purchase", "idx_orders_cookie_item",
	}
	// indexName 是当前待核对的索引名。
	for _, indexName := range indexNames {
		if resaleSalesReturnsIndexExists(t, db, indexName) != present {
			t.Fatalf("索引 %s 的存在状态应为 %v", indexName, present)
		}
	}
	// addedColumns 是本批在既有表上新增的两列，用「表名.列名」表达。
	addedColumns := []string{"resale_purchases.listed_at_unix", "resale_cost_settings.pressure_days"}
	// added 是当前待核对的新增列。
	for _, added := range addedColumns {
		// tableName、columnName 是拆分出的表名与列名。
		tableName, columnName, _ := strings.Cut(added, ".")
		if columnExists(t, db, tableName, columnName) != present {
			t.Fatalf("列 %s 的存在状态应为 %v", added, present)
		}
	}
	if !present {
		return
	}
	// salesColumns 是销售单表必须落地的全部列名。
	salesColumns := []string{
		"id", "user_id", "purchase_id", "order_id", "cookie_id", "item_id", "amount_cents", "quantity",
		"order_status", "returned", "sold_at_unix", "created_at_unix", "updated_at_unix",
	}
	// column 是当前待核对的销售单表列名。
	for _, column := range salesColumns {
		if !columnExists(t, db, "resale_sales", column) {
			t.Fatalf("列缺失: resale_sales.%s", column)
		}
	}
	// returnsColumns 是退货对账表必须落地的全部列名。
	returnsColumns := []string{
		"id", "user_id", "purchase_id", "sale_id", "kind", "responsibility", "refund_cents",
		"actual_loss_cents", "note", "occurred_at_unix", "created_at_unix",
	}
	// column 是当前待核对的退货对账表列名。
	for _, column := range returnsColumns {
		if !columnExists(t, db, "resale_returns", column) {
			t.Fatalf("列缺失: resale_returns.%s", column)
		}
	}
}

// TestResaleSalesReturnsMigrationUpDown 验证第四批迁移可执行、可干净回滚并能重新升级到该版本。
func TestResaleSalesReturnsMigrationUpDown(t *testing.T) {
	// s、cleanup 是已完成全量迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// version、versionErr 保存当前迁移版本及读取错误；本测试只关心 00069 已应用，
	// 因此断言下限而不钉死等于，否则后续任何新增迁移都会让这条断言误报失败。
	version, versionErr := goose.GetDBVersion(s.DB)
	if versionErr != nil || version < resaleSalesReturnsMigrationVersion {
		t.Fatalf("迁移版本应不低于 %d: version=%d err=%v", resaleSalesReturnsMigrationVersion, version, versionErr)
	}
	assertResaleSalesReturnsSchema(t, s.DB, true)

	// dialectErr 保存 Goose 方言设置错误；回滚与重新升级都通过 Goose 直接操作迁移目录。
	if dialectErr := goose.SetDialect("sqlite3"); dialectErr != nil {
		t.Fatalf("set goose dialect: %v", dialectErr)
	}
	goose.SetBaseFS(migrationsFS)
	// downErr 保存回滚到 00069 之前一个版本的错误。
	if downErr := goose.DownTo(s.DB, "migrations/sqlite", resaleSalesReturnsMigrationVersion-1); downErr != nil {
		t.Fatalf("down 00069: %v", downErr)
	}
	assertResaleSalesReturnsSchema(t, s.DB, false)

	// upErr 保存重新升级到 00069 的错误。
	if upErr := goose.UpTo(s.DB, "migrations/sqlite", resaleSalesReturnsMigrationVersion); upErr != nil {
		t.Fatalf("up 00069: %v", upErr)
	}
	assertResaleSalesReturnsSchema(t, s.DB, true)
}

// resaleReturnForeignKeyColumns 读取 resale_returns 上声明的全部外键来源列名。
// 迁移刻意不给 sale_id 加外键：买入退款没有销售单，而 0 不是合法外键值，加外键会让买入退款无法落库。
func resaleReturnForeignKeyColumns(t *testing.T, db *sql.DB) []string {
	t.Helper()
	// rows、queryErr 保存外键元数据查询结果与查询错误。
	rows, queryErr := db.Query(`SELECT "from" FROM pragma_foreign_key_list('resale_returns')`)
	if queryErr != nil {
		t.Fatalf("pragma_foreign_key_list: %v", queryErr)
	}
	defer rows.Close()
	// columns 保存读取到的外键来源列名。
	columns := []string{}
	for rows.Next() {
		// column 保存当前行的外键来源列名。
		var column string
		// scanErr 保存扫描当前行的失败原因。
		if scanErr := rows.Scan(&column); scanErr != nil {
			t.Fatalf("扫描外键来源列: %v", scanErr)
		}
		columns = append(columns, column)
	}
	// rowsErr 保存遍历结束后的游标错误，避免把中断的读取当成完整清单。
	if rowsErr := rows.Err(); rowsErr != nil {
		t.Fatalf("遍历外键元数据: %v", rowsErr)
	}
	return columns
}

// TestResaleReturnsSaleIDHasNoForeignKey 验证退货对账表的外键只有归属用户与采购单，
// 并且买入退款（sale_id=0）与指向不存在销售单的记录都能落库——sale_id 加外键会让买入退款无法写入。
func TestResaleReturnsSaleIDHasNoForeignKey(t *testing.T) {
	// s、cleanup 是已完成全量迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是退货记录归属用户。
	userID := seedResaleUser(t, s, "resale-returns-fk")
	// purchaseID、purchaseErr 保存采购单主键与写入失败原因。
	purchaseID, purchaseErr := s.ResalePurchases.Create(ctx, sampleResalePurchase(userID))
	if purchaseErr != nil {
		t.Fatalf("写入采购单: %v", purchaseErr)
	}

	// foreignKeys 保存退货对账表上声明的全部外键来源列名。
	foreignKeys := resaleReturnForeignKeyColumns(t, s.DB)
	// sorted 保存按列名排序后的外键来源列，避免依赖 pragma 的返回顺序。
	sorted := slices.Clone(foreignKeys)
	slices.Sort(sorted)
	// expected 是迁移刻意保留的两条外键来源列：归属用户与采购单。
	expected := []string{"purchase_id", "user_id"}
	if !slices.Equal(sorted, expected) {
		t.Fatalf("退货对账表的外键来源列必须恰好是 %v（sale_id 刻意不加外键），got %v", expected, sorted)
	}

	// buyRefund 是买入退款记录：没有销售单可指，sale_id 必须为 0。
	buyRefund := sampleResaleReturn(userID, purchaseID, 0, "buy_refund", 1700000500)
	// buyRefundID、buyRefundErr 保存买入退款主键与写入失败原因；列上若误加外键这里会直接失败。
	buyRefundID, buyRefundErr := s.ResaleReturns.Create(ctx, buyRefund)
	if buyRefundErr != nil || buyRefundID <= 0 {
		t.Fatalf("买入退款（sale_id=0）必须能落库: id=%d err=%v", buyRefundID, buyRefundErr)
	}
	// gotRefund、gotRefundErr 保存读回的买入退款与失败原因；sale_id 必须原样保持 0。
	gotRefund, gotRefundErr := s.ResaleReturns.Get(ctx, userID, buyRefundID)
	if gotRefundErr != nil || gotRefund.SaleID != 0 || gotRefund.Kind != "buy_refund" {
		t.Fatalf("买入退款读回不符: %+v err=%v", gotRefund, gotRefundErr)
	}

	// dangling 是指向不存在销售单主键的退货记录；sale_id 上没有外键，因此它同样必须能落库。
	dangling := sampleResaleReturn(userID, purchaseID, purchaseID+999999, "sell_return", 1700000600)
	// danglingID、danglingErr 保存悬空销售单退货的主键与写入失败原因。
	danglingID, danglingErr := s.ResaleReturns.Create(ctx, dangling)
	if danglingErr != nil || danglingID <= 0 {
		t.Fatalf("sale_id 刻意不加外键，指向不存在的销售单也必须能落库: id=%d err=%v", danglingID, danglingErr)
	}
	// gotDangling、gotDanglingErr 保存读回的悬空退货与失败原因；sale_id 必须原样保留而不是被清零。
	gotDangling, gotDanglingErr := s.ResaleReturns.Get(ctx, userID, danglingID)
	if gotDanglingErr != nil || gotDangling.SaleID != dangling.SaleID {
		t.Fatalf("悬空销售单退货读回不符: %+v err=%v", gotDangling, gotDanglingErr)
	}
}

// TestResaleSalesReturnsMigrationFilesAligned 核对三份方言脚本的结构一致。
// 本机没有外部数据库时 MySQL/PostgreSQL 无法实测迁移，这里只做脚本文本核对，不能替代真实 up/down 证据。
func TestResaleSalesReturnsMigrationFilesAligned(t *testing.T) {
	// dialects 是本批迁移的三份方言脚本子目录名。
	dialects := []string{"sqlite", "mysql", "postgres"}
	// dialect 是当前待核对的方言子目录名。
	for _, dialect := range dialects {
		// path 是当前方言的迁移脚本在嵌入文件系统中的路径。
		path := "migrations/" + dialect + "/00069_resale_sales_returns.sql"
		// content、readErr 保存脚本原文与读取错误。
		content, readErr := migrationsFS.ReadFile(path)
		if readErr != nil {
			t.Fatalf("读取 %s 失败: %v", path, readErr)
		}
		// script 是脚本正文字符串。
		script := string(content)
		// required 是三方言脚本都必须出现的结构片段；Down 段只断言三方言写法完全一致的语句。
		required := []string{
			"CREATE TABLE resale_sales",
			"CREATE TABLE resale_returns",
			"CREATE INDEX idx_orders_cookie_item ON orders(cookie_id, item_id)",
			"DROP TABLE resale_returns",
			"DROP TABLE resale_sales",
			"ALTER TABLE resale_cost_settings DROP COLUMN pressure_days",
			"ALTER TABLE resale_purchases DROP COLUMN listed_at_unix",
		}
		// fragment 是当前待核对的结构片段。
		for _, fragment := range required {
			if !strings.Contains(script, fragment) {
				t.Fatalf("%s 缺少结构片段: %s", path, fragment)
			}
		}
		if strings.Contains(script, "FOREIGN KEY (sale_id)") {
			t.Fatalf("%s 不得给 sale_id 加外键：买入退款 sale_id=0 必须能落库", path)
		}
	}
}

// assertResaleSalesReturnsSchemaForDialect 断言第四批迁移的表与新增列在当前方言下是否处于已应用状态。
// 索引存在性只在本文件 SQLite 专用断言里核对；这里只查各方言都有的 information_schema 元数据。
func assertResaleSalesReturnsSchemaForDialect(t *testing.T, db *sql.DB, dialect Dialect, present bool) {
	t.Helper()
	// tables 是本批新建的两张表名。
	tables := []string{"resale_sales", "resale_returns"}
	// table 是当前待核对的表名。
	for _, table := range tables {
		if tableExistsForDialect(t, db, dialect, table) != present {
			t.Fatalf("表 %s 的存在状态应为 %v", table, present)
		}
	}
	// addedColumns 是本批在既有表上新增的两列，用「表名.列名」表达。
	addedColumns := []string{"resale_purchases.listed_at_unix", "resale_cost_settings.pressure_days"}
	// added 是当前待核对的新增列。
	for _, added := range addedColumns {
		// tableName、columnName 是拆分出的表名与列名。
		tableName, columnName, _ := strings.Cut(added, ".")
		if columnExistsForDialect(t, db, dialect, tableName, columnName) != present {
			t.Fatalf("列 %s 的存在状态应为 %v", added, present)
		}
	}
}

// TestMultiDB_ResaleSalesReturnsMigrationUpDown 在可用方言上验证第四批迁移可执行、可干净回滚并能重新升级。
// MySQL/PostgreSQL 目标由环境变量提供；未提供时只跑 SQLite，不能据此宣称外部方言实测通过。
func TestMultiDB_ResaleSalesReturnsMigrationUpDown(t *testing.T) {
	// target 是当前方言的隔离测试目标。
	for _, target := range allTestTargets(t) {
		// target 保存当前子测试闭包独占的目标副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// subdir、gooseDialect 是当前方言的迁移子目录与 Goose 方言名。
			subdir, gooseDialect := migrationTestSubdir(t, target.dialect)
			// dialectErr 保存 Goose 方言设置错误。
			if dialectErr := goose.SetDialect(gooseDialect); dialectErr != nil {
				t.Fatalf("set goose dialect: %v", dialectErr)
			}
			goose.SetBaseFS(migrationsFS)
			// version、versionErr 保存当前迁移版本及读取错误；只断言第四批已应用，不钉死等于。
			version, versionErr := goose.GetDBVersion(target.store.DB)
			if versionErr != nil || version < resaleSalesReturnsMigrationVersion {
				t.Fatalf("迁移版本应不低于 %d: version=%d err=%v", resaleSalesReturnsMigrationVersion, version, versionErr)
			}
			assertResaleSalesReturnsSchemaForDialect(t, target.store.DB, target.dialect, true)

			// downErr 保存回滚到第四批之前一个版本的错误。
			if downErr := goose.DownTo(target.store.DB, "migrations/"+subdir, resaleSalesReturnsMigrationVersion-1); downErr != nil {
				t.Fatalf("down 00069: %v", downErr)
			}
			assertResaleSalesReturnsSchemaForDialect(t, target.store.DB, target.dialect, false)

			// upErr 保存重新升级到第四批的错误。
			if upErr := goose.UpTo(target.store.DB, "migrations/"+subdir, resaleSalesReturnsMigrationVersion); upErr != nil {
				t.Fatalf("up 00069: %v", upErr)
			}
			assertResaleSalesReturnsSchemaForDialect(t, target.store.DB, target.dialect, true)
		})
	}
}
