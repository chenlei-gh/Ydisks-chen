package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"unicode/utf8"
)

const (
	// ItemAIOverrideInherit 表示商品沿用账号级 AI 启停状态。
	ItemAIOverrideInherit = "inherit"
	// ItemAIOverrideEnabled 表示商品强制启用 AI 回复。
	ItemAIOverrideEnabled = "enabled"
	// ItemAIOverrideDisabled 表示商品强制停用 AI 回复。
	ItemAIOverrideDisabled = "disabled"
	// ItemAIContextMaxRunes 是商品专属资料允许保存的最大 Unicode 字符数。
	// 人工区与系统区共用同一上限：两区都会被注入同一条 AI 提示词，放宽任一区都会让提示词体积失控。
	ItemAIContextMaxRunes = 12000
)

// ItemAISettingsRow 保存单个账号商品的 AI 启停覆盖和两区专属资料。
// 人工区与系统区在物理上同属一行、在业务上严格隔离：人工保存只写人工区，上架同步只写系统区。
// 任一方向越界都会让使用者维护的资料被系统事实覆盖，或让成本类数值经提示词泄漏给买家。
type ItemAISettingsRow struct {
	// CookieID 是商品所属账号标识。
	CookieID string
	// ItemID 是账号范围内的平台商品标识。
	ItemID string
	// Override 是 inherit、enabled 或 disabled 三态覆盖值。
	Override string
	// Context 是人工区：使用者在商品页维护的商品专属资料，不包含账号凭证。
	Context string
	// SyncedContext 是系统区：上架成功后由同步流程写入的公开商品事实。
	// 只允许包含可对买家披露的事实，绝不允许包含成本、底价或毛利等经营数值。
	SyncedContext string
	// ContextManualLocked 表示人工区是否已被人工接管（人工保存过非空资料即为真）。
	// 它只表达「人工区归人工」，不改变 Override 三态，也不阻止系统区继续同步。
	ContextManualLocked bool
	// SyncedAtUnix 是系统区最近一次同步时间（Unix 秒）；0 表示从未同步，不等于 1970 年。
	SyncedAtUnix int64
}

// ItemAISettings 提供商品级 AI 配置的独立持久化能力。
type ItemAISettings struct {
	// DB 是仓储使用的数据库连接池。
	DB *sql.DB
	// Dialect 决定三方言 UPSERT 语法。
	Dialect Dialect
}

// Get 读取账号商品的 AI 配置；没有独立记录时返回 inherit、空人工区、空系统区与零同步时间。
//
// ctx 是调用方上下文，取消时读取中止；cookieID、itemID 是账号与商品标识。
// 返回值是配置行与读取错误。没有任何记录不是错误：查询无行时返回预置的继承语义行并给出 nil 错误，
// 该契约由 internal/server 的版本化契约测试守护，不得改成返回 sql.ErrNoRows。
func (settings *ItemAISettings) Get(ctx context.Context, cookieID, itemID string) (ItemAISettingsRow, error) {
	// row 保存数据库返回值，并预置无记录时的继承语义；两区与同步时间保持零值，
	// 因为没有记录就意味着「既没有人工资料，也没有同步事实」。
	row := ItemAISettingsRow{CookieID: cookieID, ItemID: itemID, Override: ItemAIOverrideInherit}
	// queryErr 保存配置查询或扫描错误。
	queryErr := settings.DB.QueryRowContext(ctx,
		`SELECT cookie_id, item_id, ai_override, item_context, synced_context, context_manual_locked, synced_at_unix
		 FROM item_ai_settings WHERE cookie_id=? AND item_id=?`, cookieID, itemID).Scan(
		&row.CookieID, &row.ItemID, &row.Override, &row.Context,
		&row.SyncedContext, &row.ContextManualLocked, &row.SyncedAtUnix)
	if errors.Is(queryErr, sql.ErrNoRows) {
		return row, nil
	}
	if queryErr != nil {
		return ItemAISettingsRow{}, queryErr
	}
	return row, nil
}

// Upsert 创建或更新账号商品的 AI 配置，只服务人工保存路径，并在进入数据库前复核三态值和资料长度。
//
// ctx 是调用方上下文；row 是待保存的人工配置，其中 CookieID、ItemID、Override、Context 与
// ContextManualLocked 会被写入。返回值是写入错误。
//
// 系统区不可达是本方法的硬约束：row.SyncedContext 与 row.SyncedAtUnix 被刻意忽略，
// 系统区与同步时间固定写入空串与 0，冲突更新子句里也不含这两列。
// 因此人工保存既不会覆盖上架同步写入的事实，也不会因为调用方误填字段而污染系统区。
//
// INSERT 列清单必须显式包含系统区三列：MySQL 的 synced_context 没有 DEFAULT（TEXT 列不允许 DEFAULT），
// 省略该列会在严格模式下报 Error 1364，让一次普通保存直接失败。
func (settings *ItemAISettings) Upsert(ctx context.Context, row ItemAISettingsRow) error {
	if !validItemAIOverride(row.Override) {
		return fmt.Errorf("无效的商品 AI 覆盖值 %q", row.Override)
	}
	if !utf8.ValidString(row.Context) {
		return errors.New("商品 AI 资料必须是有效 Unicode 文本")
	}
	if utf8.RuneCountInString(row.Context) > ItemAIContextMaxRunes {
		return fmt.Errorf("商品 AI 资料不能超过 %d 个 Unicode 字符", ItemAIContextMaxRunes)
	}
	// statement 使用统一占位符，并按数据库方言生成冲突更新子句。
	// context_manual_locked 参与冲突更新：它是人工区状态而不是系统区数据，
	// 已存在的记录必须能被后续人工保存重新置位，否则「人工接管」在系统同步先建行之后就永远无法表达。
	statement := `INSERT INTO item_ai_settings (cookie_id, item_id, ai_override, item_context, synced_context, context_manual_locked, synced_at_unix, updated_at)
		VALUES (?,?,?,?,'',?,0,CURRENT_TIMESTAMP)` + dialectUpsert(settings.Dialect, []string{"cookie_id", "item_id"}, map[string]string{
		"ai_override":           "EXCLUDED.ai_override",
		"item_context":          "EXCLUDED.item_context",
		"context_manual_locked": "EXCLUDED.context_manual_locked",
		"updated_at":            "CURRENT_TIMESTAMP",
	})
	// execErr 保存插入或更新配置时的数据库错误。
	_, execErr := settings.DB.ExecContext(ctx, statement, row.CookieID, row.ItemID, row.Override, row.Context, row.ContextManualLocked)
	return execErr
}

// UpsertSyncedFacts 只写系统区与同步时间，绝不触碰人工区与三态覆盖。
//
// ctx 是调用方上下文；cookieID、itemID 是账号与商品标识；
// syncedContext 是待写入系统区的公开商品事实；syncedAtUnix 是同步时间（Unix 秒）。
// 返回值是写入错误。
//
// 记录不存在时按最小事实插入：ai_override 取 inherit、人工区取空串、人工接管标记取假。
// 冲突更新子句只包含系统区与同步时间，因此本方法对已存在的人工资料与三态覆盖零影响。
// 系统区与人工区共用同一套长度与编码校验：两区都会被注入同一条 AI 提示词。
func (settings *ItemAISettings) UpsertSyncedFacts(ctx context.Context, cookieID, itemID, syncedContext string, syncedAtUnix int64) error {
	if !utf8.ValidString(syncedContext) {
		return errors.New("商品 AI 系统区资料必须是有效 Unicode 文本")
	}
	if utf8.RuneCountInString(syncedContext) > ItemAIContextMaxRunes {
		return fmt.Errorf("商品 AI 系统区资料不能超过 %d 个 Unicode 字符", ItemAIContextMaxRunes)
	}
	// statement 使用统一占位符，并按数据库方言生成冲突更新子句。
	// 冲突更新子句刻意不含 ai_override、item_context 与 context_manual_locked：
	// 系统同步永远不得改写人工区的任何状态。
	// 人工接管标记按参数绑定为 Go false 而不是字面量 0：PostgreSQL 的该列是原生 BOOLEAN，
	// 整数 0 无法隐式赋值给 boolean（会报 column is of type boolean but expression is of type integer），
	// 而 SQLite 的 INTEGER 与 MySQL 的 TINYINT(1) 都接受 bool 绑定，三方言因此共用同一份语句。
	statement := `INSERT INTO item_ai_settings (cookie_id, item_id, ai_override, item_context, synced_context, context_manual_locked, synced_at_unix, updated_at)
		VALUES (?,?,?,'',?,?,?,CURRENT_TIMESTAMP)` + dialectUpsert(settings.Dialect, []string{"cookie_id", "item_id"}, map[string]string{
		"synced_context": "EXCLUDED.synced_context",
		"synced_at_unix": "EXCLUDED.synced_at_unix",
		"updated_at":     "CURRENT_TIMESTAMP",
	})
	// execErr 保存插入或更新系统区时的数据库错误。
	_, execErr := settings.DB.ExecContext(ctx, statement, cookieID, itemID, ItemAIOverrideInherit, syncedContext, false, syncedAtUnix)
	return execErr
}

// Delete 删除账号商品的独立 AI 配置，使后续读取恢复默认继承语义。
func (settings *ItemAISettings) Delete(ctx context.Context, cookieID, itemID string) error {
	// execErr 保存删除配置时的数据库错误；不存在记录按幂等成功处理。
	_, execErr := settings.DB.ExecContext(ctx, `DELETE FROM item_ai_settings WHERE cookie_id=? AND item_id=?`, cookieID, itemID)
	return execErr
}

// validItemAIOverride 判断覆盖值是否属于持久化契约允许的三态集合。
func validItemAIOverride(override string) bool {
	return override == ItemAIOverrideInherit || override == ItemAIOverrideEnabled || override == ItemAIOverrideDisabled
}
