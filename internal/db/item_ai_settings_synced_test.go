package db

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// newSyncedFactsStore 构造带账号外键的隔离 SQLite 存储，用于商品 AI 两区读写测试。
// item_ai_settings 对 cookies 有外键约束，因此必须先种出账号，否则写入会被外键拦下。
func newSyncedFactsStore(t *testing.T) (*Store, func()) {
	t.Helper()
	// database、openErr 是隔离的 SQLite 连接与打开失败原因。
	database, _, openErr := Open(context.Background(), filepath.Join(t.TempDir(), "item-ai-synced.db"))
	if openErr != nil {
		t.Fatalf("Open: %v", openErr)
	}
	// store 是商品 AI 配置持久层测试使用的仓储聚合。
	store := NewStore(database, DialectSQLite)
	// ctx 是种账号数据时使用的上下文。
	ctx := context.Background()
	// createErr 保存种出账号所有者用户的失败原因；item_ai_settings 对 cookies 有外键，没有账号就写不进配置。
	if _, createErr := store.Users.Create(ctx, "synced-owner", "synced@example.com", "password"); createErr != nil {
		t.Fatalf("创建测试用户: %v", createErr)
	}
	// owner、ownerErr 是测试账号所有者及其查询错误。
	owner, ownerErr := store.Users.GetByUsername(ctx, "synced-owner")
	if ownerErr != nil {
		t.Fatalf("读取测试用户: %v", ownerErr)
	}
	// saveErr 保存种出外键父行账号的失败原因。
	if saveErr := store.Cookies.Save(ctx, "synced-account", "unb=1", owner.ID); saveErr != nil {
		t.Fatalf("保存测试账号: %v", saveErr)
	}
	// cleanup 是测试结束时的释放函数，关闭隔离 SQLite 连接以免临时目录残留句柄。
	cleanup := func() { database.Close() }
	return store, cleanup
}

// TestItemAISettingsSyncedFactsRoundTrip 验证系统区三列能被写入并读回，且无记录时仍返回继承语义与零值。
func TestItemAISettingsSyncedFactsRoundTrip(t *testing.T) {
	// store、cleanup 是隔离的 SQLite 存储及其释放函数。
	store, cleanup := newSyncedFactsStore(t)
	defer cleanup()
	// ctx 是本测试共用的上下文。
	ctx := context.Background()

	// missing、missingErr 是从未写过任何记录时的读取结果；无记录必须不是错误。
	missing, missingErr := store.ItemAISettings.Get(ctx, "synced-account", "item-1")
	if missingErr != nil {
		t.Fatalf("无记录读取必须成功: %v", missingErr)
	}
	if missing.Override != ItemAIOverrideInherit || missing.Context != "" || missing.SyncedContext != "" ||
		missing.ContextManualLocked || missing.SyncedAtUnix != 0 {
		t.Fatalf("无记录必须返回继承语义与零值: %+v", missing)
	}

	// syncedErr 保存写入系统区的失败原因。
	if syncedErr := store.ItemAISettings.UpsertSyncedFacts(ctx, "synced-account", "item-1", "验货结论：已通过", 1700000000); syncedErr != nil {
		t.Fatalf("写入系统区: %v", syncedErr)
	}
	// synced 是写入系统区后读回的配置。
	synced, syncedReadErr := store.ItemAISettings.Get(ctx, "synced-account", "item-1")
	if syncedReadErr != nil {
		t.Fatalf("读取系统区: %v", syncedReadErr)
	}
	if synced.SyncedContext != "验货结论：已通过" || synced.SyncedAtUnix != 1700000000 {
		t.Fatalf("系统区写入必须可读回: %+v", synced)
	}
	// 系统同步建行时不得伪造人工区事实：人工区为空、覆盖为继承、未接管。
	if synced.Override != ItemAIOverrideInherit || synced.Context != "" || synced.ContextManualLocked {
		t.Fatalf("系统同步不得写入人工区: %+v", synced)
	}
}

// TestItemAISettingsManualUpsertNeverOverwritesSyncedFacts 验证人工保存不覆盖系统区，
// 且人工区与接管标记可以独立更新。
func TestItemAISettingsManualUpsertNeverOverwritesSyncedFacts(t *testing.T) {
	// store、cleanup 是隔离的 SQLite 存储及其释放函数。
	store, cleanup := newSyncedFactsStore(t)
	defer cleanup()
	// ctx 是本测试共用的上下文。
	ctx := context.Background()

	// syncedErr 保存先写入系统区的失败原因；系统区先建行才能证明人工保存不会覆盖它。
	if syncedErr := store.ItemAISettings.UpsertSyncedFacts(ctx, "synced-account", "item-2", "系统事实", 1700000001); syncedErr != nil {
		t.Fatalf("写入系统区: %v", syncedErr)
	}
	// upsertErr 保存人工保存的失败原因；入参刻意带上非空系统区，验证它不会落库。
	upsertErr := store.ItemAISettings.Upsert(ctx, ItemAISettingsRow{
		CookieID: "synced-account", ItemID: "item-2", Override: ItemAIOverrideEnabled,
		Context: "人工资料", SyncedContext: "调用方伪造的系统事实", ContextManualLocked: true, SyncedAtUnix: 999,
	})
	if upsertErr != nil {
		t.Fatalf("人工保存: %v", upsertErr)
	}
	// saved 是人工保存后读回的配置。
	saved, savedErr := store.ItemAISettings.Get(ctx, "synced-account", "item-2")
	if savedErr != nil {
		t.Fatalf("读取人工保存结果: %v", savedErr)
	}
	if saved.Context != "人工资料" || saved.Override != ItemAIOverrideEnabled || !saved.ContextManualLocked {
		t.Fatalf("人工区与接管标记必须被保存: %+v", saved)
	}
	if saved.SyncedContext != "系统事实" || saved.SyncedAtUnix != 1700000001 {
		t.Fatalf("人工保存不得覆盖系统区: %+v", saved)
	}
}

// TestItemAISettingsSyncedFactsNeverTouchManualArea 验证系统同步不碰人工区与三态覆盖。
func TestItemAISettingsSyncedFactsNeverTouchManualArea(t *testing.T) {
	// store、cleanup 是隔离的 SQLite 存储及其释放函数。
	store, cleanup := newSyncedFactsStore(t)
	defer cleanup()
	// ctx 是本测试共用的上下文。
	ctx := context.Background()

	// manualErr 保存先做人工保存的失败原因。
	manualErr := store.ItemAISettings.Upsert(ctx, ItemAISettingsRow{
		CookieID: "synced-account", ItemID: "item-3", Override: ItemAIOverrideDisabled,
		Context: "人工资料保留", ContextManualLocked: true,
	})
	if manualErr != nil {
		t.Fatalf("人工保存: %v", manualErr)
	}
	// syncedErr 保存随后写入系统区的失败原因。
	if syncedErr := store.ItemAISettings.UpsertSyncedFacts(ctx, "synced-account", "item-3", "新的系统事实", 1700000002); syncedErr != nil {
		t.Fatalf("写入系统区: %v", syncedErr)
	}
	// after 是系统同步后读回的配置。
	after, afterErr := store.ItemAISettings.Get(ctx, "synced-account", "item-3")
	if afterErr != nil {
		t.Fatalf("读取同步后配置: %v", afterErr)
	}
	if after.Context != "人工资料保留" || after.Override != ItemAIOverrideDisabled || !after.ContextManualLocked {
		t.Fatalf("系统同步不得触碰人工区与三态: %+v", after)
	}
	if after.SyncedContext != "新的系统事实" || after.SyncedAtUnix != 1700000002 {
		t.Fatalf("系统区必须被更新: %+v", after)
	}
}

// TestItemAISettingsSyncedFactsRejectsInvalidInput 验证系统区与人工区共用同一套编码与长度校验。
func TestItemAISettingsSyncedFactsRejectsInvalidInput(t *testing.T) {
	// store、cleanup 是隔离的 SQLite 存储及其释放函数。
	store, cleanup := newSyncedFactsStore(t)
	defer cleanup()
	// ctx 是本测试共用的上下文。
	ctx := context.Background()

	// invalidErr 保存非法 Unicode 系统区的写入错误，必须在触达数据库前被拒绝。
	if invalidErr := store.ItemAISettings.UpsertSyncedFacts(ctx, "synced-account", "item-4", "坏\xff字节", 1); invalidErr == nil {
		t.Fatal("非法 Unicode 系统区必须被拒绝")
	}
	// longErr 保存超长系统区的写入错误。
	if longErr := store.ItemAISettings.UpsertSyncedFacts(ctx, "synced-account", "item-4", strings.Repeat("中", ItemAIContextMaxRunes+1), 1); longErr == nil {
		t.Fatal("超长系统区必须被拒绝")
	}
	// boundaryErr 保存恰好等于上限的系统区写入错误；边界值必须被接受。
	if boundaryErr := store.ItemAISettings.UpsertSyncedFacts(ctx, "synced-account", "item-4", strings.Repeat("中", ItemAIContextMaxRunes), 1); boundaryErr != nil {
		t.Fatalf("恰好上限的系统区必须被接受: %v", boundaryErr)
	}
	// rejected 是被拒绝的两次写入都没有落库时的读取结果。
	rejected, rejectedErr := store.ItemAISettings.Get(ctx, "synced-account", "item-4")
	if rejectedErr != nil {
		t.Fatalf("读取被拒绝后的配置: %v", rejectedErr)
	}
	if rejected.SyncedAtUnix != 1 || rejected.SyncedContext != strings.Repeat("中", ItemAIContextMaxRunes) {
		t.Fatalf("被拒绝的写入不得留下部分事实: %+v", rejected.SyncedAtUnix)
	}
}

// TestItemAISettingsSyncedFactsMigrationColumns 验证 00074 迁移为三方言都补齐了系统区三列。
func TestItemAISettingsSyncedFactsMigrationColumns(t *testing.T) {
	// store、cleanup 是隔离的 SQLite 存储及其释放函数；Open 已执行全量迁移。
	store, cleanup := newSyncedFactsStore(t)
	defer cleanup()
	// column 是当前逐列确认迁移是否已生效的系统区列名。
	for _, column := range []string{"synced_context", "context_manual_locked", "synced_at_unix"} {
		if !columnExists(t, store.DB, "item_ai_settings", column) {
			t.Fatalf("item_ai_settings 缺少列 %s", column)
		}
	}
}
