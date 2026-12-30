package db

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"
)

// sampleResaleRepriceEvent 返回一条字段齐全的改价审计事件，便于逐字段核对读写一致性。
// userID 是事件归属用户；cookieID 是执行改价的账号；createdAtUnix 是事件时间（Unix 秒）；
// status 与 platformContacted 必须成对给出：skipped 表示本地闸门拦下、零平台请求，
// 其余三个状态都真正联系过平台。金额列单位为分，本层原样读写。
func sampleResaleRepriceEvent(userID int64, cookieID string, createdAtUnix int64, status string, platformContacted bool) ResaleRepriceEvent {
	return ResaleRepriceEvent{
		UserID:            userID,
		PurchaseID:        7,
		DraftID:           9,
		CookieID:          cookieID,
		ItemID:            "item-1",
		BeforePriceCents:  18000,
		AfterPriceCents:   16200,
		FloorPriceCents:   14457,
		Status:            status,
		Source:            "manual",
		PlatformContacted: platformContacted,
		Reason:            "超过压货天数，按冻结底价保护下降价",
		CreatedAtUnix:     createdAtUnix,
	}
}

// resaleRepriceIndexExists 判断 SQLite 库中是否存在指定名称的索引；供迁移升级与回滚两个方向断言。
func resaleRepriceIndexExists(t *testing.T, db *sql.DB, indexName string) bool {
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

// resaleRepriceMigrationVersion 是第八批受控在售改价迁移（00073）的编号；回滚与重升级都围绕该编号精确操作。
const resaleRepriceMigrationVersion = 73

// TestResaleRepriceMigrationUpDown 验证第八批迁移把审计表与两个索引落地、可干净回滚并能重新升级到该版本。
// 回滚必须连索引一起消失，否则重新升级会因为索引已存在而失败，从而掩盖迁移本身不可回滚的问题。
func TestResaleRepriceMigrationUpDown(t *testing.T) {
	// s、cleanup 是已完成全量迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// version、versionErr 保存当前迁移版本及读取错误；本测试只关心 00073 已应用，
	// 因此断言下限而不钉死等于，否则后续任何新增迁移都会让这条断言误报失败。
	version, versionErr := goose.GetDBVersion(s.DB)
	if versionErr != nil || version < resaleRepriceMigrationVersion {
		t.Fatalf("迁移版本应不低于 %d: version=%d err=%v", resaleRepriceMigrationVersion, version, versionErr)
	}

	// columns 是改价审计表必须落地的全部列名。
	columns := []string{
		"id", "user_id", "purchase_id", "draft_id", "cookie_id", "item_id",
		"before_price_cents", "after_price_cents", "floor_price_cents",
		"status", "platform_contacted", "reason", "created_at_unix",
	}
	// column 是当前待核对的列名。
	for _, column := range columns {
		if !columnExists(t, s.DB, "resale_reprice_events", column) {
			t.Fatalf("列缺失: resale_reprice_events.%s", column)
		}
	}
	// indexNames 是本迁移创建的两个索引名。
	indexNames := []string{"idx_resale_reprice_events_account_time", "idx_resale_reprice_events_user"}
	// indexName 是当前待核对的索引名。
	for _, indexName := range indexNames {
		if !resaleRepriceIndexExists(t, s.DB, indexName) {
			t.Fatalf("索引缺失: %s", indexName)
		}
	}

	// dialectErr 保存 Goose 方言设置错误；回滚与重新升级都通过 Goose 直接操作迁移目录。
	if dialectErr := goose.SetDialect("sqlite3"); dialectErr != nil {
		t.Fatalf("set goose dialect: %v", dialectErr)
	}
	goose.SetBaseFS(migrationsFS)
	// downErr 保存回滚到 00073 之前一个版本的错误。
	if downErr := goose.DownTo(s.DB, "migrations/sqlite", resaleRepriceMigrationVersion-1); downErr != nil {
		t.Fatalf("down 00073: %v", downErr)
	}
	if tableExists(t, s.DB, "resale_reprice_events") {
		t.Fatal("回滚后改价审计表应被删除")
	}
	// indexName 是回滚后待核对的索引名。
	for _, indexName := range indexNames {
		if resaleRepriceIndexExists(t, s.DB, indexName) {
			t.Fatalf("回滚后索引应被删除: %s", indexName)
		}
	}

	// upErr 保存重新升级到 00073 的错误。
	if upErr := goose.UpTo(s.DB, "migrations/sqlite", resaleRepriceMigrationVersion); upErr != nil {
		t.Fatalf("up 00073: %v", upErr)
	}
	if !tableExists(t, s.DB, "resale_reprice_events") {
		t.Fatal("重新升级后改价审计表应存在")
	}
	// column 是重新升级后待核对的列名。
	for _, column := range columns {
		if !columnExists(t, s.DB, "resale_reprice_events", column) {
			t.Fatalf("重新升级后列缺失: resale_reprice_events.%s", column)
		}
	}
	// indexName 是重新升级后待核对的索引名。
	for _, indexName := range indexNames {
		if !resaleRepriceIndexExists(t, s.DB, indexName) {
			t.Fatalf("重新升级后索引缺失: %s", indexName)
		}
	}
}

// TestResaleRepriceAppendRoundTripAndAutoincrement 验证追加返回自增主键、逐字段原样往返，
// 且「是否联系过平台」的布尔值在三方言列类型下统一归一为 Go bool（SQLite 列为 INTEGER 0/1）。
func TestResaleRepriceAppendRoundTripAndAutoincrement(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是事件归属用户。
	userID := seedResaleUser(t, s, "reprice-append")
	// events 是本仓储实例；方言取自 Store，与其它仓储共用同一条取主键路径。
	events := &ResaleRepriceEvents{DB: s.DB, Dialect: s.Dialect}

	// applied 是联系过平台并生效的事件。
	applied := sampleResaleRepriceEvent(userID, "acc1", 1700000100, "applied", true)
	// storedApplied、appendErr 保存写入后的副本与失败原因。
	storedApplied, appendErr := events.Append(ctx, applied)
	if appendErr != nil {
		t.Fatalf("Append applied: %v", appendErr)
	}
	if storedApplied.ID <= 0 {
		t.Fatalf("追加必须返回自增主键: id=%d", storedApplied.ID)
	}
	// wantApplied 是补上主键后的写入值，用于逐字段核对。
	wantApplied := applied
	wantApplied.ID = storedApplied.ID
	if storedApplied != wantApplied {
		t.Fatalf("追加返回的副本必须与入参逐字段一致:\n got=%+v\nwant=%+v", storedApplied, wantApplied)
	}

	// skipped 是被本地闸门拦下的事件；它零平台请求，因此 PlatformContacted 必须为 false。
	skipped := sampleResaleRepriceEvent(userID, "acc1", 1700000200, "skipped", false)
	// storedSkipped、skippedErr 保存写入后的副本与失败原因。
	storedSkipped, skippedErr := events.Append(ctx, skipped)
	if skippedErr != nil {
		t.Fatalf("Append skipped: %v", skippedErr)
	}
	// 自增主键必须严格递增：两条事件的主键不同才说明自增真正生效。
	if storedSkipped.ID <= storedApplied.ID {
		t.Fatalf("自增主键必须递增: applied=%d skipped=%d", storedApplied.ID, storedSkipped.ID)
	}

	// list、listErr 保存按时间倒序读回的事件与失败原因。
	list, listErr := events.ListByUser(ctx, userID, 10)
	if listErr != nil {
		t.Fatalf("ListByUser: %v", listErr)
	}
	if len(list) != 2 {
		t.Fatalf("应读回两条事件: %+v", list)
	}
	// newest、oldest 是按时间倒序读回的最新与最旧事件。
	newest, oldest := list[0], list[1]
	if newest.ID != storedSkipped.ID || oldest.ID != storedApplied.ID {
		t.Fatalf("列表必须按事件时间倒序: newest=%d oldest=%d", newest.ID, oldest.ID)
	}
	// 布尔列必须归一为 Go bool：true 与 false 两个方向都要读对，否则频率统计会数错方向。
	if !oldest.PlatformContacted || newest.PlatformContacted {
		t.Fatalf("布尔列往返错误: applied=%v skipped=%v", oldest.PlatformContacted, newest.PlatformContacted)
	}
	if oldest != wantApplied {
		t.Fatalf("读回值与写入值不一致:\n got=%+v\nwant=%+v", oldest, wantApplied)
	}
	// wantSkipped 是补上主键后的被拦下事件。
	wantSkipped := skipped
	wantSkipped.ID = storedSkipped.ID
	if newest != wantSkipped {
		t.Fatalf("被拦下事件读回值不一致:\n got=%+v\nwant=%+v", newest, wantSkipped)
	}
}

// TestResaleRepriceAppendRejectsMissingColumns 验证写入失败必须返回错误而不是静默丢弃审计事实。
// 审计缺失会让频率统计与熔断判断建立在不完整的历史上，因此失败必须可被调用方观察到。
func TestResaleRepriceAppendRejectsMissingColumns(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是事件归属用户。
	userID := seedResaleUser(t, s, "reprice-append-fail")
	// events 是本仓储实例。
	events := &ResaleRepriceEvents{DB: s.DB, Dialect: s.Dialect}
	// event 是本应写入的审计事件；写入前先把表改名，让 INSERT 必然失败。
	event := sampleResaleRepriceEvent(userID, "acc1", 1700000100, "applied", true)
	// renameErr 保存把审计表改名的错误；改名失败时本测试无法验证失败路径。
	if _, renameErr := s.DB.ExecContext(ctx, `ALTER TABLE resale_reprice_events RENAME TO resale_reprice_events_moved`); renameErr != nil {
		t.Fatalf("改名审计表: %v", renameErr)
	}
	// stored、appendErr 保存写入结果与失败原因；失败时返回值必须是零值副本。
	stored, appendErr := events.Append(ctx, event)
	if appendErr == nil {
		t.Fatalf("写入不存在的表必须返回错误: stored=%+v", stored)
	}
	if stored != (ResaleRepriceEvent{}) {
		t.Fatalf("写入失败不得返回带主键的副本: %+v", stored)
	}
	// renameBackErr 保存把表名改回的错误。
	if _, renameBackErr := s.DB.ExecContext(ctx, `ALTER TABLE resale_reprice_events_moved RENAME TO resale_reprice_events`); renameBackErr != nil {
		t.Fatalf("改回审计表名: %v", renameBackErr)
	}
}

// TestResaleRepriceCountPlatformContactsOnlyCountsContacted 验证计数只统计真正联系过平台的事件：
// skipped（本地闸门拦下、零平台请求）绝不能计入，否则频率闸门会把被拦下的尝试也算作平台压力。
func TestResaleRepriceCountPlatformContactsOnlyCountsContacted(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是事件归属用户。
	userID := seedResaleUser(t, s, "reprice-count-contacted")
	// events 是本仓储实例。
	events := &ResaleRepriceEvents{DB: s.DB, Dialect: s.Dialect}

	// seed 是按给定状态与联系标记写入一条事件的闭包；appendErr 保存写入失败原因。
	seed := func(cookieID string, createdAtUnix int64, status string, platformContacted bool) {
		t.Helper()
		// _, appendErr 保存写入结果与失败原因。
		if _, appendErr := events.Append(ctx, sampleResaleRepriceEvent(userID, cookieID, createdAtUnix, status, platformContacted)); appendErr != nil {
			t.Fatalf("写入 %s 事件: %v", status, appendErr)
		}
	}
	seed("acc1", 1700000100, "applied", true)
	seed("acc1", 1700000200, "rejected", true)
	seed("acc1", 1700000300, "uncertain", true)
	seed("acc1", 1700000400, "skipped", false)
	seed("acc1", 1700000500, "skipped", false)
	// 另一个账号的联系事件不得计入 acc1 的统计：频率闸门是账号级的。
	seed("acc2", 1700000600, "applied", true)

	// total、countErr 保存 acc1 在全窗口内的联系次数与失败原因。
	total, countErr := events.CountPlatformContactsSince(ctx, "acc1", 0)
	if countErr != nil {
		t.Fatalf("CountPlatformContactsSince: %v", countErr)
	}
	if total != 3 {
		t.Fatalf("只应统计真正联系过平台的三条事件，got %d", total)
	}
	// other、otherErr 保存另一个账号的联系次数与失败原因。
	other, otherErr := events.CountPlatformContactsSince(ctx, "acc2", 0)
	if otherErr != nil || other != 1 {
		t.Fatalf("账号隔离错误: other=%d err=%v", other, otherErr)
	}
}

// TestResaleRepriceCountPlatformContactsSinceBoundary 验证统计窗口的起点边界：
// 事件时间恰好等于 sinceUnix 的联系必须计入，早于 sinceUnix 的联系不得计入。
// 漏计边界会让单日上限被突破，多计边界会让合法的改价被永久限流。
func TestResaleRepriceCountPlatformContactsSinceBoundary(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是事件归属用户。
	userID := seedResaleUser(t, s, "reprice-count-boundary")
	// events 是本仓储实例。
	events := &ResaleRepriceEvents{DB: s.DB, Dialect: s.Dialect}

	// before 是早于窗口起点的联系事件。
	before := sampleResaleRepriceEvent(userID, "acc1", 1699999999, "applied", true)
	// onBoundary 是恰好落在窗口起点上的联系事件。
	onBoundary := sampleResaleRepriceEvent(userID, "acc1", 1700000000, "applied", true)
	// after 是晚于窗口起点的联系事件。
	after := sampleResaleRepriceEvent(userID, "acc1", 1700000001, "applied", true)
	// seed 是当前待写入的事件；appendErr 保存写入失败原因。
	for _, seed := range []ResaleRepriceEvent{before, onBoundary, after} {
		// _, appendErr 保存写入结果与失败原因。
		if _, appendErr := events.Append(ctx, seed); appendErr != nil {
			t.Fatalf("写入事件 %d: %v", seed.CreatedAtUnix, appendErr)
		}
	}

	// onStart、onStartErr 保存以 onBoundary 时间为起点的统计结果与失败原因。
	onStart, onStartErr := events.CountPlatformContactsSince(ctx, "acc1", 1700000000)
	if onStartErr != nil || onStart != 2 {
		t.Fatalf("起点边界必须计入且早于起点的不计入: total=%d err=%v", onStart, onStartErr)
	}
	// afterStart、afterStartErr 保存以 after 时间为起点的统计结果与失败原因。
	afterStart, afterStartErr := events.CountPlatformContactsSince(ctx, "acc1", 1700000001)
	if afterStartErr != nil || afterStart != 1 {
		t.Fatalf("只剩窗口内最晚的一条: total=%d err=%v", afterStart, afterStartErr)
	}
	// beforeStart、beforeStartErr 保存以 before 时间为起点的统计结果与失败原因。
	beforeStart, beforeStartErr := events.CountPlatformContactsSince(ctx, "acc1", 1699999999)
	if beforeStartErr != nil || beforeStart != 3 {
		t.Fatalf("起点更早时三条都应计入: total=%d err=%v", beforeStart, beforeStartErr)
	}
	// future、futureErr 保存起点晚于全部事件时的统计结果与失败原因。
	future, futureErr := events.CountPlatformContactsSince(ctx, "acc1", 1700009999)
	if futureErr != nil || future != 0 {
		t.Fatalf("窗口内无联系时必须为 0: total=%d err=%v", future, futureErr)
	}
}

// TestResaleRepriceLastPlatformContactAt 验证最近联系时间的三个口径：
// 无联系事实时返回 0（0 表示「没有联系事实」而不等于 1970 年）、有多个联系时返回最大时间、
// skipped 事件不参与（否则一次被拦下的尝试会把永久熔断悄悄复位）。
func TestResaleRepriceLastPlatformContactAt(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是事件归属用户。
	userID := seedResaleUser(t, s, "reprice-last-contact")
	// events 是本仓储实例。
	events := &ResaleRepriceEvents{DB: s.DB, Dialect: s.Dialect}

	// empty、emptyErr 保存无任何事件时的最近联系时间与失败原因。
	empty, emptyErr := events.LastPlatformContactAt(ctx, "acc1")
	if emptyErr != nil || empty != 0 {
		t.Fatalf("无联系事实必须返回 0: last=%d err=%v", empty, emptyErr)
	}

	// onlySkipped 是只有被拦下事件的账号；它从未联系过平台。
	onlySkipped := sampleResaleRepriceEvent(userID, "acc-skip", 1700000900, "skipped", false)
	// _, skippedErr 保存写入结果与失败原因。
	if _, skippedErr := events.Append(ctx, onlySkipped); skippedErr != nil {
		t.Fatalf("写入被拦下事件: %v", skippedErr)
	}
	// skipOnly、skipOnlyErr 保存只含被拦下事件时的最近联系时间与失败原因。
	skipOnly, skipOnlyErr := events.LastPlatformContactAt(ctx, "acc-skip")
	if skipOnlyErr != nil || skipOnly != 0 {
		t.Fatalf("被拦下事件不得充当联系事实: last=%d err=%v", skipOnly, skipOnlyErr)
	}

	// older 是较早的联系事件。
	older := sampleResaleRepriceEvent(userID, "acc1", 1700000100, "applied", true)
	// newest 是最晚的联系事件。
	newest := sampleResaleRepriceEvent(userID, "acc1", 1700000300, "rejected", true)
	// laterSkipped 是比最新联系更晚、但没有联系平台的事件。
	laterSkipped := sampleResaleRepriceEvent(userID, "acc1", 1700000500, "skipped", false)
	// seed 是当前待写入的事件；appendErr 保存写入失败原因。
	for _, seed := range []ResaleRepriceEvent{older, newest, laterSkipped} {
		// _, appendErr 保存写入结果与失败原因。
		if _, appendErr := events.Append(ctx, seed); appendErr != nil {
			t.Fatalf("写入事件 %d: %v", seed.CreatedAtUnix, appendErr)
		}
	}

	// last、lastErr 保存最近联系时间与失败原因。
	last, lastErr := events.LastPlatformContactAt(ctx, "acc1")
	if lastErr != nil || last != 1700000300 {
		t.Fatalf("必须返回最大的真正联系时间且忽略更晚的 skipped: last=%d err=%v", last, lastErr)
	}
	// other、otherErr 保存另一个账号的最近联系时间与失败原因。
	other, otherErr := events.LastPlatformContactAt(ctx, "acc2")
	if otherErr != nil || other != 0 {
		t.Fatalf("账号隔离错误: last=%d err=%v", other, otherErr)
	}
}

// TestResaleRepriceListByUserOrderingLimitAndIsolation 验证列表按时间倒序、limit 生效，
// 且跨用户严格隔离：用户 A 绝不能看到用户 B 的改价事件（事件含成交金额与账号标识）。
func TestResaleRepriceListByUserOrderingLimitAndIsolation(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// ownerID、otherID 是两条互不相干的归属用户。
	ownerID, otherID := seedResaleUser(t, s, "reprice-list-owner"), seedResaleUser(t, s, "reprice-list-other")
	// events 是本仓储实例。
	events := &ResaleRepriceEvents{DB: s.DB, Dialect: s.Dialect}

	// first、second、third 是同一用户名下时间递增的三条事件。
	first := sampleResaleRepriceEvent(ownerID, "acc1", 1700000100, "applied", true)
	// second 与 first 同秒写入，靠主键倒序保证稳定次序。
	second := sampleResaleRepriceEvent(ownerID, "acc1", 1700000100, "rejected", true)
	// third 是最晚的一条。
	third := sampleResaleRepriceEvent(ownerID, "acc1", 1700000300, "uncertain", true)
	// foreign 是另一个用户名下的事件。
	foreign := sampleResaleRepriceEvent(otherID, "acc9", 1700009999, "applied", true)
	// seed 是当前待写入的事件；appendErr 保存写入失败原因。
	for _, seed := range []ResaleRepriceEvent{first, second, third, foreign} {
		// _, appendErr 保存写入结果与失败原因。
		if _, appendErr := events.Append(ctx, seed); appendErr != nil {
			t.Fatalf("写入事件 %d: %v", seed.CreatedAtUnix, appendErr)
		}
	}

	// all、allErr 保存用户名下的全部事件与失败原因。
	all, allErr := events.ListByUser(ctx, ownerID, 10)
	if allErr != nil || len(all) != 3 {
		t.Fatalf("用户名下应有三条事件: %+v err=%v", all, allErr)
	}
	// 倒序：最晚的在前；同秒两条按主键倒序，后写入的在前。
	if all[0].CreatedAtUnix != 1700000300 || all[1].CreatedAtUnix != 1700000100 || all[2].CreatedAtUnix != 1700000100 {
		t.Fatalf("必须按事件时间倒序: %+v", all)
	}
	if all[1].ID <= all[2].ID {
		t.Fatalf("同秒事件必须按主键倒序: %d %d", all[1].ID, all[2].ID)
	}
	// listed 是当前遍历的事件；任何一条都不属于另一个用户，也不带另一个账号。
	for _, listed := range all {
		if listed.UserID != ownerID || listed.CookieID == "acc9" {
			t.Fatalf("跨用户泄漏: %+v", listed)
		}
	}

	// limited、limitedErr 保存 limit 生效后的结果与失败原因。
	limited, limitedErr := events.ListByUser(ctx, ownerID, 2)
	if limitedErr != nil || len(limited) != 2 {
		t.Fatalf("limit 必须生效: %+v err=%v", limited, limitedErr)
	}
	if limited[0].CreatedAtUnix != 1700000300 {
		t.Fatalf("limit 截断必须保留最新的事件: %+v", limited)
	}

	// other、otherErr 保存另一个用户名下的事件与失败原因。
	other, otherErr := events.ListByUser(ctx, otherID, 10)
	if otherErr != nil || len(other) != 1 || other[0].CookieID != "acc9" {
		t.Fatalf("另一个用户名下应只有它自己的事件: %+v err=%v", other, otherErr)
	}
}

// TestResaleRepriceListByUserDefaultLimit 验证 limit <= 0 时使用默认上限而不是返回全表，
// 且 limit 超过硬上限时被截断到硬上限。
// 默认上限与应用层熔断闸门的扫描窗口口径一致；返回全表会让一次列表查询撑爆内存。
// 写入量必须同时超过默认上限与硬上限，两条截断分支才都能被真正验证。
func TestResaleRepriceListByUserDefaultLimit(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是事件归属用户。
	userID := seedResaleUser(t, s, "reprice-default-limit")
	// events 是本仓储实例。
	events := &ResaleRepriceEvents{DB: s.DB, Dialect: s.Dialect}

	// total 是本次写入的事件条数；它比硬上限多 5 条，同时超过默认上限，
	// 因此 limit<=0 与 limit 过大两条分支都会被真正截断，而不是碰巧等于全表条数。
	total := resaleRepriceEventMaxLimit + 5
	// index 是当前写入的事件序号，同时作为事件时间，保证倒序可核对。
	for index := 0; index < total; index++ {
		// event 是当前待写入的事件；时间递增使最新的排在最前。
		event := sampleResaleRepriceEvent(userID, "acc1", int64(1700000000+index), "applied", true)
		// _, appendErr 保存写入结果与失败原因。
		if _, appendErr := events.Append(ctx, event); appendErr != nil {
			t.Fatalf("写入第 %d 条事件: %v", index, appendErr)
		}
	}

	// zero、zeroErr 保存 limit=0 时的结果与失败原因。
	zero, zeroErr := events.ListByUser(ctx, userID, 0)
	if zeroErr != nil || len(zero) != resaleRepriceEventDefaultLimit {
		t.Fatalf("limit=0 必须用默认上限 %d: got %d err=%v", resaleRepriceEventDefaultLimit, len(zero), zeroErr)
	}
	// negative、negativeErr 保存 limit 为负时的结果与失败原因。
	negative, negativeErr := events.ListByUser(ctx, userID, -1)
	if negativeErr != nil || len(negative) != resaleRepriceEventDefaultLimit {
		t.Fatalf("limit 为负必须用默认上限 %d: got %d err=%v", resaleRepriceEventDefaultLimit, len(negative), negativeErr)
	}
	// 默认上限必须保留最新的事件：倒序的第一条时间应当是最后写入的那条。
	if zero[0].CreatedAtUnix != int64(1700000000+total-1) {
		t.Fatalf("默认上限必须保留最新事件: %+v", zero[0])
	}
	// overMax、overMaxErr 保存 limit 超过硬上限时的结果与失败原因。
	overMax, overMaxErr := events.ListByUser(ctx, userID, resaleRepriceEventMaxLimit+100)
	if overMaxErr != nil || len(overMax) != resaleRepriceEventMaxLimit {
		t.Fatalf("limit 超过硬上限必须截断到 %d: got %d err=%v", resaleRepriceEventMaxLimit, len(overMax), overMaxErr)
	}
	// 硬上限同样必须保留最新的事件：被截断的是最旧的那些。
	if overMax[0].CreatedAtUnix != int64(1700000000+total-1) {
		t.Fatalf("硬上限截断必须保留最新事件: %+v", overMax[0])
	}
}

// TestResaleRepriceEmptyIdentifiersAreInert 验证空账号标识与非正用户标识既不报错也不泄漏：
// 空账号不可能有联系事实，非正用户标识不是任何真实用户的主键，两者都必须短路成零值而不是误读全表。
func TestResaleRepriceEmptyIdentifiersAreInert(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是事件归属用户。
	userID := seedResaleUser(t, s, "reprice-empty-ident")
	// events 是本仓储实例。
	events := &ResaleRepriceEvents{DB: s.DB, Dialect: s.Dialect}

	// event 是用户名下的一条联系事件；它证明库里确实有数据，空标识短路才不是「库里本来就空」。
	event := sampleResaleRepriceEvent(userID, "acc1", 1700000100, "applied", true)
	// _, appendErr 保存写入结果与失败原因。
	if _, appendErr := events.Append(ctx, event); appendErr != nil {
		t.Fatalf("写入事件: %v", appendErr)
	}

	// emptyCount、emptyCountErr 保存空账号标识的统计结果与失败原因。
	emptyCount, emptyCountErr := events.CountPlatformContactsSince(ctx, "", 0)
	if emptyCountErr != nil || emptyCount != 0 {
		t.Fatalf("空账号标识必须返回 0 且不报错: total=%d err=%v", emptyCount, emptyCountErr)
	}
	// emptyLast、emptyLastErr 保存空账号标识的最近联系时间与失败原因。
	emptyLast, emptyLastErr := events.LastPlatformContactAt(ctx, "")
	if emptyLastErr != nil || emptyLast != 0 {
		t.Fatalf("空账号标识必须返回 0 且不报错: last=%d err=%v", emptyLast, emptyLastErr)
	}
	// zeroUser、zeroUserErr 保存用户标识为 0 时的列表与失败原因。
	zeroUser, zeroUserErr := events.ListByUser(ctx, 0, 10)
	if zeroUserErr != nil || len(zeroUser) != 0 {
		t.Fatalf("用户标识为 0 必须返回空切片且不报错: %+v err=%v", zeroUser, zeroUserErr)
	}
	// negativeUser、negativeUserErr 保存用户标识为负时的列表与失败原因。
	negativeUser, negativeUserErr := events.ListByUser(ctx, -1, 10)
	if negativeUserErr != nil || len(negativeUser) != 0 {
		t.Fatalf("用户标识为负必须返回空切片且不报错: %+v err=%v", negativeUser, negativeUserErr)
	}
	// zeroUser 必须是空切片而不是 nil：序列化时 null 与空数组对前端是两种语义。
	if zeroUser == nil {
		t.Fatal("空结果必须是空切片而不是 nil")
	}
}

// TestResaleRepriceEventsHoldNoCredentials 验证审计表不存任何凭证、也不存商品标题或描述正文：
// 列清单里只允许出现标识与金额，reason 只能存中文原因摘要。
func TestResaleRepriceEventsHoldNoCredentials(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是事件归属用户。
	userID := seedResaleUser(t, s, "reprice-no-secret")
	// events 是本仓储实例。
	events := &ResaleRepriceEvents{DB: s.DB, Dialect: s.Dialect}
	// event 是一条带中文原因摘要的事件。
	event := sampleResaleRepriceEvent(userID, "acc1", 1700000100, "applied", true)
	// _, appendErr 保存写入结果与失败原因。
	if _, appendErr := events.Append(ctx, event); appendErr != nil {
		t.Fatalf("写入事件: %v", appendErr)
	}

	// forbidden 是绝不允许出现在本表的列名片段：凭证列与商品正文列。
	forbidden := []string{"cookie", "token", "password", "secret", "title", "description", "content"}
	// rows、columnsErr 保存本表的列名查询结果与失败原因。
	rows, columnsErr := s.DB.QueryContext(ctx, `SELECT name FROM pragma_table_info('resale_reprice_events')`)
	if columnsErr != nil {
		t.Fatalf("读取列名: %v", columnsErr)
	}
	defer rows.Close()
	// column 是当前读到的列名。
	for rows.Next() {
		// name 保存本表的单个列名。
		var name string
		// scanErr 保存列名扫描错误。
		if scanErr := rows.Scan(&name); scanErr != nil {
			t.Fatalf("扫描列名: %v", scanErr)
		}
		// lowered 是小写化的列名；cookie_id 与 item_id 是标识列，允许存在，
		// 因此必须排除这两个精确列名后再比对敏感片段。
		lowered := strings.ToLower(name)
		if lowered == "cookie_id" || lowered == "item_id" {
			continue
		}
		// fragment 是当前待比对的敏感片段。
		for _, fragment := range forbidden {
			if strings.Contains(lowered, fragment) {
				t.Fatalf("审计表不得出现凭证或商品正文列: %s", name)
			}
		}
	}
	// rowsErr 保存遍历结束后的游标错误，避免把中断的读取当成完整结果。
	if rowsErr := rows.Err(); rowsErr != nil {
		t.Fatalf("遍历列名: %v", rowsErr)
	}
}
