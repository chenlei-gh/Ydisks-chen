package db

import (
	"testing"

	"github.com/pressly/goose/v3"
)

// resaleBriefMigrationVersion 是第十五批每日简报与去噪批次摘要迁移（00080）的编号。
const resaleBriefMigrationVersion = 80

// TestResaleBriefMigrationUpDown 验证迁移 00080 两张新表、全部列与四个索引可回滚到 79 并重新升级恢复。
func TestResaleBriefMigrationUpDown(t *testing.T) {
	// s、cleanup 是已完成全量迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// version、versionErr 保存当前迁移版本及读取错误；只断言下限，不钉死等于。
	version, versionErr := goose.GetDBVersion(s.DB)
	if versionErr != nil || version < resaleBriefMigrationVersion {
		t.Fatalf("迁移版本应不低于 %d: version=%d err=%v", resaleBriefMigrationVersion, version, versionErr)
	}

	// runColumns 是每日简报运行台账表必须落地的全部 23 列。
	runColumns := []string{
		"id", "user_id", "run_key", "run_date", "trigger_source", "status",
		"window_start_unix", "window_end_unix", "seven_day_start_unix", "seven_day_end_unix",
		"text_source", "title", "body", "metrics_json", "ai_note",
		"channel_count", "notified", "error_kind", "attempt_count",
		"started_at_unix", "finished_at_unix", "created_at_unix", "updated_at_unix",
	}
	// batchColumns 是去噪批次摘要表必须落地的全部 9 列。
	batchColumns := []string{
		"id", "user_id", "keyword", "sample_count", "kept_count",
		"median_cents", "latest_sampled_at_unix", "degraded", "created_at_unix",
	}
	// indexNames 是迁移创建的全部四个索引名（含两个唯一索引）。
	indexNames := []string{
		"uk_resale_daily_brief_user_run_key", "idx_resale_daily_brief_user_created",
		"uk_resale_denoise_batch_unique", "idx_resale_denoise_batch_user_kw",
	}

	// column 是当前待核对的存在性列名；升级态两张表所有列都必须存在。
	for _, column := range runColumns {
		if !columnExists(t, s.DB, "resale_daily_brief_runs", column) {
			t.Fatalf("升级后列缺失: resale_daily_brief_runs.%s", column)
		}
	}
	// column 是当前待核对的去噪摘要表列名。
	for _, column := range batchColumns {
		if !columnExists(t, s.DB, "resale_market_denoise_batches", column) {
			t.Fatalf("升级后列缺失: resale_market_denoise_batches.%s", column)
		}
	}
	// indexName 是当前待核对的索引名。
	for _, indexName := range indexNames {
		if !resaleRepriceIndexExists(t, s.DB, indexName) {
			t.Fatalf("升级后索引缺失: %s", indexName)
		}
	}

	// dialectErr 保存 Goose 方言设置错误；回滚与重新升级都通过 Goose 直接操作迁移目录。
	if dialectErr := goose.SetDialect("sqlite3"); dialectErr != nil {
		t.Fatalf("set goose dialect: %v", dialectErr)
	}
	goose.SetBaseFS(migrationsFS)
	// downErr 保存回滚到 00079 的错误。
	if downErr := goose.DownTo(s.DB, "migrations/sqlite", resaleBriefMigrationVersion-1); downErr != nil {
		t.Fatalf("down 00080: %v", downErr)
	}
	if tableExists(t, s.DB, "resale_daily_brief_runs") || tableExists(t, s.DB, "resale_market_denoise_batches") {
		t.Fatal("回滚到 79 后两张第十五批新表应被删除")
	}
	// indexName 是回滚后待核对已消失的索引名。
	for _, indexName := range indexNames {
		if resaleRepriceIndexExists(t, s.DB, indexName) {
			t.Fatalf("回滚后索引应被删除: %s", indexName)
		}
	}

	// upErr 保存重新升级到 00080 的错误。
	if upErr := goose.UpTo(s.DB, "migrations/sqlite", resaleBriefMigrationVersion); upErr != nil {
		t.Fatalf("up 00080: %v", upErr)
	}
	if !tableExists(t, s.DB, "resale_daily_brief_runs") || !tableExists(t, s.DB, "resale_market_denoise_batches") {
		t.Fatal("重新升级后两张第十五批新表应存在")
	}
	// column 是重新升级后待复核的简报列名。
	for _, column := range runColumns {
		if !columnExists(t, s.DB, "resale_daily_brief_runs", column) {
			t.Fatalf("重新升级后列缺失: resale_daily_brief_runs.%s", column)
		}
	}
	// column 是重新升级后待复核的去噪批次列名。
	for _, column := range batchColumns {
		if !columnExists(t, s.DB, "resale_market_denoise_batches", column) {
			t.Fatalf("重新升级后列缺失: resale_market_denoise_batches.%s", column)
		}
	}
	// indexName 是重新升级后待复核的索引名。
	for _, indexName := range indexNames {
		if !resaleRepriceIndexExists(t, s.DB, indexName) {
			t.Fatalf("重新升级后索引缺失: %s", indexName)
		}
	}
}
