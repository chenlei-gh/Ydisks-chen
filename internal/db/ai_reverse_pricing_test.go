package db

import (
	"context"
	"database/sql"
	"testing"

	"github.com/pressly/goose/v3"
)

// aiReversePricingMigrationVersion 是「先拍后砍」反向改价迁移（00075）的编号；
// 回滚与重升级都围绕该编号精确操作，因此常量与迁移文件名必须保持一致。
const aiReversePricingMigrationVersion = 75

// sampleAIReversePricingRun 返回一条字段齐全的反向改价审计事实，便于逐字段核对读写一致性。
// cookieID 是执行账号；quoteID 是被消费的 AI 报价主键；createdAtUnix 是决策时间（Unix 秒）；
// status 取 adjusted / failed / needs_review / skipped 之一，本层只做原样读写，不校验取值合法性。
// 价格列单位为分；priceCents 为 0 表示本次没有向平台提交任何目标价。
func sampleAIReversePricingRun(cookieID string, quoteID, createdAtUnix int64, status string) AIReversePricingRun {
	return AIReversePricingRun{
		CookieID:      cookieID,
		QuoteID:       quoteID,
		ChatID:        "chat-1",
		BuyerID:       "buyer-1",
		ItemID:        "item-1",
		OrderID:       "order-1",
		PriceCents:    9900,
		Status:        status,
		ErrorMessage:  "测试原因摘要",
		CreatedAtUnix: createdAtUnix,
	}
}

// TestAIReversePricingMigrationUpDown 验证迁移把增量开关列、审计表与三个索引落地，可干净回滚并能重新升级。
// 回滚必须连索引一起消失，否则重新升级会因为索引已存在而失败，从而掩盖迁移本身不可回滚的问题。
func TestAIReversePricingMigrationUpDown(t *testing.T) {
	// s、cleanup 是已完成全量迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// version、versionErr 保存当前迁移版本及读取错误；本测试只关心 00075 已应用，
	// 因此断言下限而不钉死等于，否则后续任何新增迁移都会让这条断言误报失败。
	version, versionErr := goose.GetDBVersion(s.DB)
	if versionErr != nil || version < aiReversePricingMigrationVersion {
		t.Fatalf("迁移版本应不低于 %d: version=%d err=%v", aiReversePricingMigrationVersion, version, versionErr)
	}

	// columns 是反向改价审计表必须落地的全部列名。
	columns := []string{
		"id", "cookie_id", "quote_id", "chat_id", "buyer_id", "item_id",
		"order_id", "price_cents", "status", "error_message", "created_at_unix",
	}
	// column 是当前待核对的列名。
	for _, column := range columns {
		if !columnExists(t, s.DB, "ai_reverse_pricing_runs", column) {
			t.Fatalf("列缺失: ai_reverse_pricing_runs.%s", column)
		}
	}
	if !columnExists(t, s.DB, "ai_reply_settings", "reverse_price_enabled") {
		t.Fatal("增量开关列缺失: ai_reply_settings.reverse_price_enabled")
	}
	// indexNames 是本迁移创建的三个索引名；候选反查索引在 orders 表上，其余两个在审计表上。
	indexNames := []string{
		"uq_ai_reverse_pricing_runs_quote",
		"idx_ai_reverse_pricing_runs_account_time",
		"idx_orders_cookie_buyer_item",
	}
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
	// downErr 保存回滚到 00075 之前一个版本的错误。
	if downErr := goose.DownTo(s.DB, "migrations/sqlite", aiReversePricingMigrationVersion-1); downErr != nil {
		t.Fatalf("down 00075: %v", downErr)
	}
	if tableExists(t, s.DB, "ai_reverse_pricing_runs") {
		t.Fatal("回滚后反向改价审计表应被删除")
	}
	if columnExists(t, s.DB, "ai_reply_settings", "reverse_price_enabled") {
		t.Fatal("回滚后增量开关列应被删除")
	}
	// indexName 是回滚后待核对的索引名。
	for _, indexName := range indexNames {
		if resaleRepriceIndexExists(t, s.DB, indexName) {
			t.Fatalf("回滚后索引应被删除: %s", indexName)
		}
	}

	// upErr 保存重新升级到 00075 的错误。
	if upErr := goose.UpTo(s.DB, "migrations/sqlite", aiReversePricingMigrationVersion); upErr != nil {
		t.Fatalf("up 00075: %v", upErr)
	}
	if !tableExists(t, s.DB, "ai_reverse_pricing_runs") {
		t.Fatal("重新升级后反向改价审计表应存在")
	}
	if !columnExists(t, s.DB, "ai_reply_settings", "reverse_price_enabled") {
		t.Fatal("重新升级后增量开关列应存在")
	}
	// column 是重新升级后待核对的列名。
	for _, column := range columns {
		if !columnExists(t, s.DB, "ai_reverse_pricing_runs", column) {
			t.Fatalf("重新升级后列缺失: ai_reverse_pricing_runs.%s", column)
		}
	}
	// indexName 是重新升级后待核对的索引名。
	for _, indexName := range indexNames {
		if !resaleRepriceIndexExists(t, s.DB, indexName) {
			t.Fatalf("重新升级后索引缺失: %s", indexName)
		}
	}
}

// TestAIReversePricingAppendRoundTripAndAutoincrement 验证追加返回自增主键、其余字段逐项原样往返。
// 审计是日上限的权威数据源，任何字段被本层改写都会让频率闸门与人工核对依据失真。
func TestAIReversePricingAppendRoundTripAndAutoincrement(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// runs 是本仓储实例；方言取自 Store，与其它仓储共用同一条取主键路径。
	runs := &AIReversePricingRuns{DB: s.DB, Dialect: s.Dialect}

	// adjusted 是联系过平台并生效的决策。
	adjusted := sampleAIReversePricingRun("acc1", 11, 1700000100, "adjusted")
	// storedAdjusted、appendErr 保存写入后的副本与失败原因。
	storedAdjusted, appendErr := runs.Append(ctx, adjusted)
	if appendErr != nil {
		t.Fatalf("Append adjusted: %v", appendErr)
	}
	if storedAdjusted.ID <= 0 {
		t.Fatalf("追加必须返回自增主键: id=%d", storedAdjusted.ID)
	}
	// wantAdjusted 是补上主键后的写入值，用于逐字段核对。
	wantAdjusted := adjusted
	wantAdjusted.ID = storedAdjusted.ID
	if storedAdjusted != wantAdjusted {
		t.Fatalf("追加返回的副本必须与入参逐字段一致:\n got=%+v\nwant=%+v", storedAdjusted, wantAdjusted)
	}

	// skipped 是被本地闸门拦下的决策；它零平台请求，因此 PriceCents 必须保持调用方给定的值。
	skipped := sampleAIReversePricingRun("acc1", 12, 1700000200, "skipped")
	skipped.OrderID = ""
	skipped.PriceCents = 0
	skipped.ErrorMessage = ""
	// storedSkipped、skippedErr 保存写入后的副本与失败原因。
	storedSkipped, skippedErr := runs.Append(ctx, skipped)
	if skippedErr != nil {
		t.Fatalf("Append skipped: %v", skippedErr)
	}
	// 自增主键必须严格递增：两条记录的主键不同才说明自增真正生效。
	if storedSkipped.ID <= storedAdjusted.ID {
		t.Fatalf("自增主键必须递增: adjusted=%d skipped=%d", storedAdjusted.ID, storedSkipped.ID)
	}

	// list、listErr 保存按时间倒序读回的记录与失败原因。
	list, listErr := runs.ListByCookie(ctx, "acc1", 10)
	if listErr != nil {
		t.Fatalf("ListByCookie: %v", listErr)
	}
	if len(list) != 2 {
		t.Fatalf("应读回两条记录: %+v", list)
	}
	// newest、oldest 是按时间倒序读回的最新与最旧记录。
	newest, oldest := list[0], list[1]
	if newest.ID != storedSkipped.ID || oldest.ID != storedAdjusted.ID {
		t.Fatalf("列表必须按决策时间倒序: newest=%d oldest=%d", newest.ID, oldest.ID)
	}
	if oldest != wantAdjusted {
		t.Fatalf("读回值与写入值不一致:\n got=%+v\nwant=%+v", oldest, wantAdjusted)
	}
	// wantSkipped 是补上主键后的被拦下记录。
	wantSkipped := skipped
	wantSkipped.ID = storedSkipped.ID
	if newest != wantSkipped {
		t.Fatalf("被拦下记录读回值不一致:\n got=%+v\nwant=%+v", newest, wantSkipped)
	}
}

// TestAIReversePricingAppendRejectsDuplicateQuote 验证 (cookie_id, quote_id) 唯一约束把同一报价的第二次决策显式拒绝。
// 静默覆盖会抹掉第一次结论，静默忽略会让日上限少算一次真实决策，因此两种都不允许。
func TestAIReversePricingAppendRejectsDuplicateQuote(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// runs 是本仓储实例。
	runs := &AIReversePricingRuns{DB: s.DB, Dialect: s.Dialect}

	// first 是首次决策；它必须写入成功，否则后续冲突断言没有对照物。
	first := sampleAIReversePricingRun("acc1", 21, 1700000100, "skipped")
	// firstErr 是首次追加的写入错误；写入失败时冲突断言没有对照物。
	if _, firstErr := runs.Append(ctx, first); firstErr != nil {
		t.Fatalf("首次追加必须成功: %v", firstErr)
	}

	// duplicate 是同账号同报价的第二次决策，状态与原因刻意不同以证明旧记录没有被改写。
	duplicate := sampleAIReversePricingRun("acc1", 21, 1700000200, "adjusted")
	duplicate.PriceCents = 1
	// storedDuplicate、duplicateErr 保存冲突写入的结果与失败原因。
	storedDuplicate, duplicateErr := runs.Append(ctx, duplicate)
	if duplicateErr == nil {
		t.Fatalf("同账号同报价的第二次决策必须报错: stored=%+v", storedDuplicate)
	}
	if storedDuplicate != (AIReversePricingRun{}) {
		t.Fatalf("写入失败不得返回带主键的副本: %+v", storedDuplicate)
	}

	// kept、keptErr 保存首次决策的读回结果；它必须原样保留，证明冲突写入没有覆盖旧记录。
	kept, keptErr := runs.FindByQuote(ctx, "acc1", 21)
	if keptErr != nil || kept == nil {
		t.Fatalf("首次决策必须仍可读回: kept=%+v err=%v", kept, keptErr)
	}
	if kept.Status != "skipped" || kept.PriceCents != 9900 || kept.CreatedAtUnix != 1700000100 {
		t.Fatalf("冲突写入不得改写已有决策: %+v", kept)
	}

	// otherAccount 是另一账号下同报价主键的决策；唯一约束只约束同一账号，因此它必须允许写入。
	otherAccount := sampleAIReversePricingRun("acc2", 21, 1700000300, "adjusted")
	// otherErr 是另一账号决策的写入错误；非空说明唯一约束被错误地扩大到跨账号范围。
	if _, otherErr := runs.Append(ctx, otherAccount); otherErr != nil {
		t.Fatalf("不同账号的同报价主键必须允许写入: %v", otherErr)
	}
}

// TestAIReversePricingAppendRejectsMissingTable 验证写入失败必须返回错误而不是静默丢弃审计事实。
// 审计缺失会让日上限统计建立在不完整的历史上，因此失败必须可被调用方观察到。
func TestAIReversePricingAppendRejectsMissingTable(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// runs 是本仓储实例。
	runs := &AIReversePricingRuns{DB: s.DB, Dialect: s.Dialect}
	// run 是本应写入的审计事实；写入前先把表改名，让 INSERT 必然失败。
	run := sampleAIReversePricingRun("acc1", 31, 1700000100, "adjusted")
	// renameErr 保存把审计表改名的错误；改名失败时本测试无法验证失败路径。
	if _, renameErr := s.DB.ExecContext(ctx, `ALTER TABLE ai_reverse_pricing_runs RENAME TO ai_reverse_pricing_runs_moved`); renameErr != nil {
		t.Fatalf("改名审计表: %v", renameErr)
	}
	// stored、appendErr 保存写入结果与失败原因；失败时返回值必须是零值副本。
	stored, appendErr := runs.Append(ctx, run)
	if appendErr == nil {
		t.Fatalf("写入不存在的表必须返回错误: stored=%+v", stored)
	}
	if stored != (AIReversePricingRun{}) {
		t.Fatalf("写入失败不得返回带主键的副本: %+v", stored)
	}
	// renameBackErr 保存把表名改回的错误；改回失败会让本包后续测试看到残缺库。
	if _, renameBackErr := s.DB.ExecContext(ctx, `ALTER TABLE ai_reverse_pricing_runs_moved RENAME TO ai_reverse_pricing_runs`); renameBackErr != nil {
		t.Fatalf("改回审计表名: %v", renameBackErr)
	}
}

// TestAIReversePricingCountSinceWindowAndBoundary 验证日上限统计口径：含窗口起点、含被闸门拦下的 skipped、跨账号隔离。
// 漏计起点边界会让单日上限被突破；漏计 skipped 会让反复被拦下的尝试在闸门层面永远不计数。
func TestAIReversePricingCountSinceWindowAndBoundary(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// runs 是本仓储实例。
	runs := &AIReversePricingRuns{DB: s.DB, Dialect: s.Dialect}

	// seeds 是三条同账号决策；状态刻意混合，证明统计口径不按状态筛选。
	seeds := []AIReversePricingRun{
		sampleAIReversePricingRun("acc1", 41, 1700000100, "adjusted"),
		sampleAIReversePricingRun("acc1", 42, 1700000200, "skipped"),
		sampleAIReversePricingRun("acc1", 43, 1700000300, "needs_review"),
	}
	// seed 是当前待写入的决策。
	for _, seed := range seeds {
		// seedErr 是当前这条决策的写入错误；任一条写不进去都会让统计口径断言失真。
		if _, seedErr := runs.Append(ctx, seed); seedErr != nil {
			t.Fatalf("写入决策 %d: %v", seed.QuoteID, seedErr)
		}
	}
	// otherAccount 是另一账号的决策；它必须被统计口径排除，否则跨账号会互相消耗额度。
	otherAccount := sampleAIReversePricingRun("acc2", 44, 1700000200, "adjusted")
	// otherErr 是另一账号决策的写入错误；它必须为空，跨账号隔离断言才有对照物。
	if _, otherErr := runs.Append(ctx, otherAccount); otherErr != nil {
		t.Fatalf("写入另一账号决策: %v", otherErr)
	}

	// cases 覆盖窗口起点边界、窗口外、窗口内全量与空账号四类统计口径。
	cases := []struct {
		// name 是用例名称。
		name string
		// cookieID 是被统计的账号。
		cookieID string
		// sinceUnix 是统计窗口起点（Unix 秒，含边界）。
		sinceUnix int64
		// want 是期望条数。
		want int
	}{
		{"起点边界计入", "acc1", 1700000200, 2},
		{"起点之后", "acc1", 1700000201, 1},
		{"窗口内全量", "acc1", 0, 3},
		{"窗口起点晚于全部记录", "acc1", 1700000301, 0},
		{"另一账号独立统计", "acc2", 0, 1},
		{"空账号短路", "", 0, 0},
	}
	// testCase 是当前待验证的统计口径。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// total、countErr 保存统计结果与数据库错误。
			total, countErr := runs.CountSince(ctx, testCase.cookieID, testCase.sinceUnix)
			if countErr != nil {
				t.Fatalf("统计失败: %v", countErr)
			}
			if total != testCase.want {
				t.Fatalf("统计条数=%d，期望 %d（cookie=%q since=%d）", total, testCase.want, testCase.cookieID, testCase.sinceUnix)
			}
		})
	}
}

// TestAIReversePricingFindByQuoteIsolation 验证按报价读回终态决策的完整性、跨账号隔离与无效入参短路。
// 审计记录含成交金额，跨账号读取等于泄漏经营数据；「尚未决策」必须与「查询失败」区分开。
func TestAIReversePricingFindByQuoteIsolation(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// runs 是本仓储实例。
	runs := &AIReversePricingRuns{DB: s.DB, Dialect: s.Dialect}

	// run 是唯一被写入的决策。
	run := sampleAIReversePricingRun("acc1", 51, 1700000100, "needs_review")
	// stored、appendErr 保存写入后的副本与失败原因。
	stored, appendErr := runs.Append(ctx, run)
	if appendErr != nil {
		t.Fatalf("写入决策: %v", appendErr)
	}

	// found、foundErr 保存读回结果；它必须与写入值逐字段一致。
	found, foundErr := runs.FindByQuote(ctx, "acc1", 51)
	if foundErr != nil || found == nil {
		t.Fatalf("已决策的报价必须可读回: found=%+v err=%v", found, foundErr)
	}
	if *found != stored {
		t.Fatalf("读回值与写入值不一致:\n got=%+v\nwant=%+v", *found, stored)
	}

	// missing、missingErr 保存未决策报价的读回结果；无决策不是错误。
	missing, missingErr := runs.FindByQuote(ctx, "acc1", 52)
	if missingErr != nil || missing != nil {
		t.Fatalf("未决策的报价必须返回 nil 且不报错: missing=%+v err=%v", missing, missingErr)
	}
	// foreign、foreignErr 保存跨账号读回结果；它必须看不到另一账号的成交金额。
	foreign, foreignErr := runs.FindByQuote(ctx, "acc2", 51)
	if foreignErr != nil || foreign != nil {
		t.Fatalf("跨账号不得读到他人决策: foreign=%+v err=%v", foreign, foreignErr)
	}
	// emptyCookie、emptyCookieErr 保存空账号入参的读回结果。
	emptyCookie, emptyCookieErr := runs.FindByQuote(ctx, "", 51)
	if emptyCookieErr != nil || emptyCookie != nil {
		t.Fatalf("空账号必须短路: got=%+v err=%v", emptyCookie, emptyCookieErr)
	}
	// zeroQuote、zeroQuoteErr 保存非正报价主键的读回结果。
	zeroQuote, zeroQuoteErr := runs.FindByQuote(ctx, "acc1", 0)
	if zeroQuoteErr != nil || zeroQuote != nil {
		t.Fatalf("非正报价主键必须短路: got=%+v err=%v", zeroQuote, zeroQuoteErr)
	}
}

// TestAIReversePricingListByCookieOrderingAndLimits 验证列表按决策时间倒序（同秒按主键倒序）并遵守默认与硬上限。
// 无记录必须返回空切片而不是 nil；跨账号记录不得出现在结果里。
func TestAIReversePricingListByCookieOrderingAndLimits(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// runs 是本仓储实例。
	runs := &AIReversePricingRuns{DB: s.DB, Dialect: s.Dialect}

	// empty、emptyErr 保存无记录时的列表结果；它必须是空切片而不是 nil。
	empty, emptyErr := runs.ListByCookie(ctx, "acc1", 10)
	if emptyErr != nil {
		t.Fatalf("无记录不应报错: %v", emptyErr)
	}
	if empty == nil || len(empty) != 0 {
		t.Fatalf("无记录必须返回空切片而不是 nil: %+v", empty)
	}
	// emptyCookie、emptyCookieErr 保存空账号入参的列表结果。
	emptyCookie, emptyCookieErr := runs.ListByCookie(ctx, "", 10)
	if emptyCookieErr != nil || emptyCookie == nil || len(emptyCookie) != 0 {
		t.Fatalf("空账号必须短路成空切片: got=%+v err=%v", emptyCookie, emptyCookieErr)
	}

	// older 是窗口内最早的一条同账号决策。
	older := sampleAIReversePricingRun("acc1", 61, 1700000100, "adjusted")
	// newer 是决策时间最晚的一条同账号决策。
	newer := sampleAIReversePricingRun("acc1", 62, 1700000200, "failed")
	// sameSecond 与 newer 决策时间完全相同，用于验证同秒按主键倒序。
	sameSecond := sampleAIReversePricingRun("acc1", 63, 1700000200, "skipped")
	// seed 是当前待写入的决策。
	for _, seed := range []AIReversePricingRun{older, newer, sameSecond} {
		// seedErr 是当前这条决策的写入错误；任一条写不进去都会让次序断言失真。
		if _, seedErr := runs.Append(ctx, seed); seedErr != nil {
			t.Fatalf("写入决策 %d: %v", seed.QuoteID, seedErr)
		}
	}
	// foreign 是另一账号的决策；它不得出现在 acc1 的列表里。
	foreign := sampleAIReversePricingRun("acc2", 64, 1700000300, "adjusted")
	// foreignErr 是另一账号决策的写入错误；非空时跨账号过滤断言没有对照物。
	if _, foreignErr := runs.Append(ctx, foreign); foreignErr != nil {
		t.Fatalf("写入另一账号决策: %v", foreignErr)
	}

	// list、listErr 保存按时间倒序读回的记录与失败原因。
	list, listErr := runs.ListByCookie(ctx, "acc1", 10)
	if listErr != nil {
		t.Fatalf("ListByCookie: %v", listErr)
	}
	if len(list) != 3 {
		t.Fatalf("列表条数=%d，期望 3（跨账号记录必须被过滤）: %+v", len(list), list)
	}
	// wantQuoteIDs 是期望的稳定次序：先按决策时间倒序，同秒按主键倒序。
	wantQuoteIDs := []int64{63, 62, 61}
	// index 是当前核对到的记录序号。
	for index, wantQuoteID := range wantQuoteIDs {
		if list[index].QuoteID != wantQuoteID {
			t.Fatalf("列表次序异常：第 %d 条 quote_id=%d，期望 %d", index, list[index].QuoteID, wantQuoteID)
		}
	}
}

// TestAIReversePricingListByCookieDefaultAndMaxLimit 验证 limit <= 0 用默认上限、超过硬上限被截断，且截断保留最新记录。
// 返回全表会让一次列表查询撑爆内存；被截断的必须是最旧的记录，否则人工核对会看不到最近的决策。
func TestAIReversePricingListByCookieDefaultAndMaxLimit(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// runs 是本仓储实例。
	runs := &AIReversePricingRuns{DB: s.DB, Dialect: s.Dialect}

	// total 是本次批量写入的记录条数；它比硬上限多 5 条，同时超过默认上限，
	// 因此 limit<=0 与 limit 过大两条分支都会被真正截断，而不是碰巧等于全表条数。
	total := aiReversePricingRunMaxLimit + 5
	// tx 是批量写入共用的事务；批量预置走裸 SQL 是为了避免逐条走取主键路径拖慢测试。
	tx, txErr := s.DB.BeginTx(ctx, nil)
	if txErr != nil {
		t.Fatalf("开启批量事务: %v", txErr)
	}
	// index 是当前写入的记录序号，同时作为决策时间，保证倒序可核对。
	for index := 0; index < total; index++ {
		// insertErr 保存单条写入错误。
		if _, insertErr := tx.ExecContext(ctx,
			`INSERT INTO ai_reverse_pricing_runs
			 (cookie_id, quote_id, chat_id, buyer_id, item_id, order_id, price_cents, status, error_message, created_at_unix)
			 VALUES (?,?,?,?,?,?,?,?,?,?)`,
			"acc1", int64(1000+index), "chat", "buyer", "item", "order", 100, "adjusted", "", int64(1700000000+index)); insertErr != nil {
			t.Fatalf("批量写入第 %d 条: %v", index, insertErr)
		}
	}
	// commitErr 保存批量事务提交错误。
	if commitErr := tx.Commit(); commitErr != nil {
		t.Fatalf("提交批量事务: %v", commitErr)
	}

	// zero、zeroErr 保存 limit=0 时的结果与失败原因。
	zero, zeroErr := runs.ListByCookie(ctx, "acc1", 0)
	if zeroErr != nil || len(zero) != aiReversePricingRunDefaultLimit {
		t.Fatalf("limit=0 必须用默认上限 %d: got %d err=%v", aiReversePricingRunDefaultLimit, len(zero), zeroErr)
	}
	// negative、negativeErr 保存 limit 为负时的结果与失败原因。
	negative, negativeErr := runs.ListByCookie(ctx, "acc1", -1)
	if negativeErr != nil || len(negative) != aiReversePricingRunDefaultLimit {
		t.Fatalf("limit 为负必须用默认上限 %d: got %d err=%v", aiReversePricingRunDefaultLimit, len(negative), negativeErr)
	}
	// overMax、overMaxErr 保存 limit 超过硬上限时的结果与失败原因。
	overMax, overMaxErr := runs.ListByCookie(ctx, "acc1", aiReversePricingRunMaxLimit+100)
	if overMaxErr != nil || len(overMax) != aiReversePricingRunMaxLimit {
		t.Fatalf("limit 超过硬上限必须截断到 %d: got %d err=%v", aiReversePricingRunMaxLimit, len(overMax), overMaxErr)
	}
	// wantNewest 是最后写入的记录主键；两次截断都必须把它排在最前。
	wantNewest := int64(1000 + total - 1)
	if zero[0].QuoteID != wantNewest || overMax[0].QuoteID != wantNewest {
		t.Fatalf("截断必须保留最新决策: zero=%d overMax=%d want=%d", zero[0].QuoteID, overMax[0].QuoteID, wantNewest)
	}
	// two、twoErr 保存显式小 limit 的结果与失败原因。
	two, twoErr := runs.ListByCookie(ctx, "acc1", 2)
	if twoErr != nil || len(two) != 2 {
		t.Fatalf("显式 limit 必须生效: got %d err=%v", len(two), twoErr)
	}
}

// TestAIReversePricingEnabledRoundTrip 验证独立反向改价开关的默认值、写入、冲突更新与列表读回。
// 开关默认必须为关闭：未显式开启的账号一律不接管任何事件。
func TestAIReversePricingEnabledRoundTrip(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// adminID、cookieID 是账号夹具；配置表有账号外键，必须先有账号行。
	adminID, cookieID := seedAccount(t, s)

	// before、beforeErr 保存没有配置行时的开关读回；它必须按关闭处理且不报错。
	before, beforeErr := s.AIReply.ReversePricingEnabled(ctx, cookieID)
	if beforeErr != nil || before {
		t.Fatalf("没有配置行必须按关闭处理: enabled=%v err=%v", before, beforeErr)
	}

	// enabledSettings 是显式开启反向改价的配置；ai_mode 必须给出，否则违反既有 CHECK 约束。
	enabledSettings := AIReplySettings{AIEnabled: true, AutoAdjustPriceEnabled: true, ReversePriceEnabled: true, AIMode: "bargain_only"}
	// upsertErr 保存配置写入错误。
	if upsertErr := s.AIReply.UpsertSettings(ctx, cookieID, enabledSettings); upsertErr != nil {
		t.Fatalf("写入开启配置: %v", upsertErr)
	}
	// enabled、enabledErr 保存开启后的开关读回。
	enabled, enabledErr := s.AIReply.ReversePricingEnabled(ctx, cookieID)
	if enabledErr != nil || !enabled {
		t.Fatalf("开启后必须读回 true: enabled=%v err=%v", enabled, enabledErr)
	}
	// got、gotErr 保存完整配置读回；Get 必须同时还原三个开关。
	got, gotErr := s.AIReply.Get(ctx, cookieID)
	if gotErr != nil {
		t.Fatalf("Get: %v", gotErr)
	}
	if !got.AIEnabled || !got.AutoAdjustPriceEnabled || !got.ReversePriceEnabled {
		t.Fatalf("Get 必须还原三个开关: %+v", got)
	}

	// disabledSettings 是关闭反向改价的配置；它必须覆盖已有行而不是新增一行。
	disabledSettings := AIReplySettings{AIEnabled: true, AutoAdjustPriceEnabled: true, ReversePriceEnabled: false, AIMode: "bargain_only"}
	// disableErr 保存冲突更新错误。
	if disableErr := s.AIReply.UpsertSettings(ctx, cookieID, disabledSettings); disableErr != nil {
		t.Fatalf("关闭反向改价: %v", disableErr)
	}
	// disabled、disabledErr 保存关闭后的开关读回。
	disabled, disabledErr := s.AIReply.ReversePricingEnabled(ctx, cookieID)
	if disabledErr != nil || disabled {
		t.Fatalf("关闭后必须读回 false: enabled=%v err=%v", disabled, disabledErr)
	}
	// gotDisabled、gotDisabledErr 保存关闭后的完整配置读回。
	gotDisabled, gotDisabledErr := s.AIReply.Get(ctx, cookieID)
	if gotDisabledErr != nil || gotDisabled.ReversePriceEnabled {
		t.Fatalf("Get 必须读回关闭状态: %+v err=%v", gotDisabled, gotDisabledErr)
	}

	// list、listErr 保存按用户隔离的配置列表；它必须包含反向开关且不含模型密钥。
	list, listErr := s.AIReply.ListForUser(ctx, adminID)
	if listErr != nil {
		t.Fatalf("ListForUser: %v", listErr)
	}
	if len(list) != 1 {
		t.Fatalf("配置列表条数=%d，期望 1: %+v", len(list), list)
	}
	if list[0].CookieID != cookieID || list[0].ReversePriceEnabled {
		t.Fatalf("列表必须包含反向开关当前值: %+v", list[0])
	}
	if list[0].APIKey != "" || list[0].ModelName != "" || list[0].BaseURL != "" {
		t.Fatalf("列表不得包含模型密钥或模型配置: %+v", list[0])
	}
}

// TestAIReversePricingLatestPendingQuoteIDIsReadOnly 验证只读解析可用报价：匹配四维事实与有效期，且不修改任何报价状态。
// 候选歧义或触达日上限时报价必须保持 pending 交由后续评估，提前领取会永久消耗报价。
func TestAIReversePricingLatestPendingQuoteIDIsReadOnly(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// _, cookieID 是账号夹具；报价表有账号外键，必须先有账号行。
	_, cookieID := seedAccount(t, s)
	// now 是判定有效期用的当前 Unix 秒。
	now := int64(1700000000)

	// none、noneErr 保存没有报价时的解析结果；无报价不是错误。
	none, noneErr := s.AIReply.LatestPendingQuoteID(ctx, cookieID, "chat-1", "buyer-1", "item-1", now)
	if noneErr != nil || none != 0 {
		t.Fatalf("没有报价必须返回 0 且不报错: id=%d err=%v", none, noneErr)
	}

	// quote 是有效报价；有效期刻意晚于 now。
	quote := AIBargainQuote{CookieID: cookieID, ChatID: "chat-1", BuyerID: "buyer-1", ItemID: "item-1", PriceCents: 9900}
	// replaceErr 保存报价写入错误。
	if replaceErr := s.AIReply.ReplacePendingQuote(ctx, quote, now+600); replaceErr != nil {
		t.Fatalf("写入有效报价: %v", replaceErr)
	}
	// quoteID、quoteErr 保存解析出的报价主键。
	quoteID, quoteErr := s.AIReply.LatestPendingQuoteID(ctx, cookieID, "chat-1", "buyer-1", "item-1", now)
	if quoteErr != nil || quoteID <= 0 {
		t.Fatalf("有效报价必须可解析: id=%d err=%v", quoteID, quoteErr)
	}

	// status、statusErr 保存报价当前状态；只读解析不得把它改成 processing 或 expired。
	status, statusErr := aiReversePricingQuoteStatus(ctx, s.DB, quoteID)
	if statusErr != nil {
		t.Fatalf("读取报价状态: %v", statusErr)
	}
	if status != "pending" {
		t.Fatalf("只读解析不得修改报价状态: status=%q", status)
	}

	// expired、expiredErr 保存过期报价的解析结果；过期报价不进入可用集合。
	expired, expiredErr := s.AIReply.LatestPendingQuoteID(ctx, cookieID, "chat-1", "buyer-1", "item-1", now+601)
	if expiredErr != nil || expired != 0 {
		t.Fatalf("过期报价不得被解析: id=%d err=%v", expired, expiredErr)
	}
	// otherChat、otherChatErr 保存会话不匹配的解析结果。
	otherChat, otherChatErr := s.AIReply.LatestPendingQuoteID(ctx, cookieID, "chat-2", "buyer-1", "item-1", now)
	if otherChatErr != nil || otherChat != 0 {
		t.Fatalf("会话不匹配不得命中: id=%d err=%v", otherChat, otherChatErr)
	}
	// otherBuyer、otherBuyerErr 保存买家不匹配的解析结果。
	otherBuyer, otherBuyerErr := s.AIReply.LatestPendingQuoteID(ctx, cookieID, "chat-1", "buyer-2", "item-1", now)
	if otherBuyerErr != nil || otherBuyer != 0 {
		t.Fatalf("买家不匹配不得命中: id=%d err=%v", otherBuyer, otherBuyerErr)
	}
	// otherItem、otherItemErr 保存商品不匹配的解析结果。
	otherItem, otherItemErr := s.AIReply.LatestPendingQuoteID(ctx, cookieID, "chat-1", "buyer-1", "item-2", now)
	if otherItemErr != nil || otherItem != 0 {
		t.Fatalf("商品不匹配不得命中: id=%d err=%v", otherItem, otherItemErr)
	}
	// otherAccount、otherAccountErr 保存账号不匹配的解析结果。
	otherAccount, otherAccountErr := s.AIReply.LatestPendingQuoteID(ctx, "acc2", "chat-1", "buyer-1", "item-1", now)
	if otherAccountErr != nil || otherAccount != 0 {
		t.Fatalf("账号不匹配不得命中: id=%d err=%v", otherAccount, otherAccountErr)
	}

	// replaced 是同一买家商品下的新报价；写入会把旧报价置为 superseded，最新一条必须胜出。
	replaced := AIBargainQuote{CookieID: cookieID, ChatID: "chat-1", BuyerID: "buyer-1", ItemID: "item-1", PriceCents: 8800}
	// replaceAgainErr 保存第二次报价写入错误。
	if replaceAgainErr := s.AIReply.ReplacePendingQuote(ctx, replaced, now+600); replaceAgainErr != nil {
		t.Fatalf("写入新报价: %v", replaceAgainErr)
	}
	// latest、latestErr 保存最新报价主键；它必须不同于第一次解析到的报价。
	latest, latestErr := s.AIReply.LatestPendingQuoteID(ctx, cookieID, "chat-1", "buyer-1", "item-1", now)
	if latestErr != nil || latest == 0 || latest == quoteID {
		t.Fatalf("必须解析到最新报价: latest=%d first=%d err=%v", latest, quoteID, latestErr)
	}
}

// aiReversePricingQuoteStatus 读取指定报价的当前状态文本，专供「只读解析不得改写报价」的断言使用。
// ctx 是调用方上下文；database 是已完成全量迁移的临时库连接；quoteID 是被检查的报价主键。
// 返回值是报价当前状态文本与查询错误；报价不存在时错误为 sql.ErrNoRows，由调用方断言。
func aiReversePricingQuoteStatus(ctx context.Context, database *sql.DB, quoteID int64) (string, error) {
	// status 保存报价当前状态文本。
	var status string
	// err 保存状态查询错误；查询无行时原样返回 sql.ErrNoRows，不在本函数内归一。
	err := database.QueryRowContext(ctx, `SELECT status FROM ai_bargain_quotes WHERE id=?`, quoteID).Scan(&status)
	return status, err
}
