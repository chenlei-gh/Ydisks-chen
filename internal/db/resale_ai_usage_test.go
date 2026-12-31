package db

import (
	"context"
	"fmt"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/pressly/goose/v3"
)

// resaleAIUsageMigrationVersion 是第十一批转卖 AI 用户级账本与预算计数器迁移（00076）的编号。
// 回滚与重升级都围绕该编号精确操作；版本断言只钉下限，避免后续任何新增迁移让这条断言误报失败。
const resaleAIUsageMigrationVersion = 76

// resaleAIUsageTableColumns 是转卖用量账本必须落地的全部列名；缺任何一列都会让记账或聚合直接失败。
var resaleAIUsageTableColumns = []string{
	"id", "user_id", "provider", "model", "task_type",
	"prompt_tokens", "completion_tokens", "total_tokens", "duration_ms",
	"status", "error_kind", "usage_date", "created_at_unix",
}

// resaleAIBudgetTableColumns 是转卖预算计数器必须落地的全部列名；缺列会让预留与结算无法原子扣减。
var resaleAIBudgetTableColumns = []string{
	"id", "user_id", "scope_type", "scope_id",
	"calls", "duration_ms", "reserved_ms", "updated_at_unix",
}

// resaleAIUsageIndexNames 是本迁移在 SQLite 与 PostgreSQL 上创建的两个表外索引名；
// MySQL 把同样两个索引写在表定义内，因此索引存在性只在 SQLite 上核对。
var resaleAIUsageIndexNames = []string{"idx_resale_ai_usage_user_date", "idx_resale_ai_usage_date"}

// TestResaleAIUsageMigrationUpDown 验证 00076 把两张用户级表与两个索引落地、可干净回滚并能重新升级到该版本。
// 回滚必须连表外索引一起消失，否则重新升级会因为索引已存在而失败，从而掩盖迁移本身不可回滚的问题。
func TestResaleAIUsageMigrationUpDown(t *testing.T) {
	// s、cleanup 是已完成全量迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// version、versionErr 保存当前迁移版本及读取错误；本测试只关心 00076 已应用。
	version, versionErr := goose.GetDBVersion(s.DB)
	if versionErr != nil || version < resaleAIUsageMigrationVersion {
		t.Fatalf("迁移版本应不低于 %d: version=%d err=%v", resaleAIUsageMigrationVersion, version, versionErr)
	}

	// column 是当前待核对的账本列名。
	for _, column := range resaleAIUsageTableColumns {
		if !columnExists(t, s.DB, "resale_ai_usage_records", column) {
			t.Fatalf("列缺失: resale_ai_usage_records.%s", column)
		}
	}
	// column 是当前待核对的预算计数器列名。
	for _, column := range resaleAIBudgetTableColumns {
		if !columnExists(t, s.DB, "resale_ai_budget_counters", column) {
			t.Fatalf("列缺失: resale_ai_budget_counters.%s", column)
		}
	}
	// indexName 是当前待核对的索引名。
	for _, indexName := range resaleAIUsageIndexNames {
		if !resaleRepriceIndexExists(t, s.DB, indexName) {
			t.Fatalf("索引缺失: %s", indexName)
		}
	}

	// dialectErr 保存 Goose 方言设置错误；回滚与重新升级都通过 Goose 直接操作迁移目录。
	if dialectErr := goose.SetDialect("sqlite3"); dialectErr != nil {
		t.Fatalf("set goose dialect: %v", dialectErr)
	}
	goose.SetBaseFS(migrationsFS)
	// downErr 保存回滚到 00076 之前一个版本的错误。
	if downErr := goose.DownTo(s.DB, "migrations/sqlite", resaleAIUsageMigrationVersion-1); downErr != nil {
		t.Fatalf("down 00076: %v", downErr)
	}
	if tableExists(t, s.DB, "resale_ai_usage_records") {
		t.Fatal("回滚后转卖用量账本应被删除")
	}
	if tableExists(t, s.DB, "resale_ai_budget_counters") {
		t.Fatal("回滚后转卖预算计数器应被删除")
	}
	// indexName 是回滚后待核对的索引名。
	for _, indexName := range resaleAIUsageIndexNames {
		if resaleRepriceIndexExists(t, s.DB, indexName) {
			t.Fatalf("回滚后索引应被删除: %s", indexName)
		}
	}

	// upErr 保存重新升级到 00076 的错误。
	if upErr := goose.UpTo(s.DB, "migrations/sqlite", resaleAIUsageMigrationVersion); upErr != nil {
		t.Fatalf("up 00076: %v", upErr)
	}
	if !tableExists(t, s.DB, "resale_ai_usage_records") {
		t.Fatal("重新升级后转卖用量账本应存在")
	}
	if !tableExists(t, s.DB, "resale_ai_budget_counters") {
		t.Fatal("重新升级后转卖预算计数器应存在")
	}
	// column 是重新升级后待核对的账本列名。
	for _, column := range resaleAIUsageTableColumns {
		if !columnExists(t, s.DB, "resale_ai_usage_records", column) {
			t.Fatalf("重新升级后列缺失: resale_ai_usage_records.%s", column)
		}
	}
	// indexName 是重新升级后待核对的索引名。
	for _, indexName := range resaleAIUsageIndexNames {
		if !resaleRepriceIndexExists(t, s.DB, indexName) {
			t.Fatalf("重新升级后索引缺失: %s", indexName)
		}
	}
}

// TestResaleAIUsageRecordsAndAggregatesByUser 验证用户级记账、按模型与任务分组聚合，以及跨使用者隔离。
// 转卖账本按 user_id 归属：聚合不得 JOIN cookies（转卖用例没有账号上下文），也不得读到其他使用者的行。
// 本测试全程不创建任何账号行，用量仍必须可写入、可聚合——这正是不能复用账号级两表的直接证据。
func TestResaleAIUsageRecordsAndAggregatesByUser(t *testing.T) {
	// target 是当前数据库方言对应的测试资源集合。
	for _, target := range allTestTargets(t) {
		// target 是当前子测试独立持有的数据库测试资源副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是当前用量测试使用的请求上下文。
			ctx := context.Background()
			// suffix 保证每个方言测试创建的使用者名称唯一。
			suffix := fmt.Sprintf("%d", time.Now().UnixNano())
			// ownerID 是产生转卖模型调用的使用者主键。
			ownerID := seedTargetUser(t, target.store, target.name+"_resale_usage_owner_"+suffix)
			// otherID 是用于验证跨使用者隔离的另一个使用者主键。
			otherID := seedTargetUser(t, target.store, target.name+"_resale_usage_other_"+suffix)
			// ledger 是直接指向当前测试连接池的转卖用量账本；Store 未装配该仓储，测试必须自行构造。
			ledger := &ResaleAIUsage{DB: target.store.DB}

			// parseRecord 是选品解析的一次成功调用；模型名两侧带空白，用于验证写入前会裁剪空白。
			parseRecord := ResaleAIUsageRecord{
				UserID: ownerID, Provider: " ai.example.test ", Model: " light-model ",
				TaskType:     ResaleAIUsageTaskParse,
				PromptTokens: 100, CompletionTokens: 40, TotalTokens: 140, DurationMS: 350, Status: "success",
			}
			// err 是写入选品解析用量时返回的数据库错误。
			if err := ledger.Record(ctx, parseRecord); err != nil {
				t.Fatalf("记录解析用量: %v", err)
			}
			// draftRecord 是上架写稿的一次失败调用；失败也必须记账，且不得伪造 Token 消耗。
			draftRecord := ResaleAIUsageRecord{
				UserID: ownerID, Provider: "ai.example.test", Model: "heavy-model",
				TaskType:   ResaleAIUsageTaskDraft,
				DurationMS: 80, Status: "failed", ErrorKind: " request_error ",
			}
			// err 是写入上架写稿失败用量时返回的数据库错误。
			if err := ledger.Record(ctx, draftRecord); err != nil {
				t.Fatalf("记录写稿失败用量: %v", err)
			}
			// otherRecord 是另一个使用者的用量，用于验证聚合不会跨使用者泄露。
			otherRecord := ResaleAIUsageRecord{
				UserID: otherID, Provider: "other.example.test", Model: "other-model",
				TaskType:     ResaleAIUsageTaskParse,
				PromptTokens: 900, CompletionTokens: 100, TotalTokens: 1000, Status: "success",
			}
			// err 是写入隔离使用者用量时返回的数据库错误。
			if err := ledger.Record(ctx, otherRecord); err != nil {
				t.Fatalf("记录另一使用者用量: %v", err)
			}

			// today 是按 UTC 生成的用量日期，查询边界与账本日期采用同一时区。
			today := time.Now().UTC().Format("2006-01-02")
			// summaries、summaryErr 分别保存当前使用者的日用量汇总及查询错误。
			summaries, summaryErr := ledger.DailySummaryForUser(ctx, ownerID, today, today)
			if summaryErr != nil {
				t.Fatalf("查询日用量: %v", summaryErr)
			}
			if len(summaries) != 2 {
				t.Fatalf("应得到两个模型/任务分组: %+v", summaries)
			}
			// sawParse、sawDraft 标记结果中是否分别包含解析与写稿分组。
			var sawParse, sawDraft bool
			// summary 是当前正在核对的模型任务分组用量。
			for _, summary := range summaries {
				if summary.Provider != "ai.example.test" {
					t.Fatalf("跨使用者泄露或地址未裁剪: %+v", summary)
				}
				if summary.Date != today {
					t.Fatalf("用量日期应按 UTC 归属今天: %+v", summary)
				}
				switch summary.TaskType {
				case ResaleAIUsageTaskParse:
					sawParse = true
					if summary.Model != "light-model" {
						t.Fatalf("模型名写入前必须裁剪空白: %+v", summary)
					}
					if summary.Calls != 1 || summary.FailedCalls != 0 || summary.PromptTokens != 100 ||
						summary.CompletionTokens != 40 || summary.TotalTokens != 140 || summary.DurationMS != 350 {
						t.Fatalf("解析用量聚合不符: %+v", summary)
					}
				case ResaleAIUsageTaskDraft:
					sawDraft = true
					if summary.Calls != 1 || summary.FailedCalls != 1 || summary.TotalTokens != 0 || summary.DurationMS != 80 {
						t.Fatalf("写稿失败用量聚合不符: %+v", summary)
					}
				default:
					t.Fatalf("出现非转卖任务类型: %+v", summary)
				}
			}
			if !sawParse || !sawDraft {
				t.Fatalf("缺少解析或写稿分组: %+v", summaries)
			}

			// otherSummaries、otherErr 分别保存另一使用者的日用量汇总及查询错误。
			otherSummaries, otherErr := ledger.DailySummaryForUser(ctx, otherID, today, today)
			if otherErr != nil {
				t.Fatalf("查询另一使用者日用量: %v", otherErr)
			}
			if len(otherSummaries) != 1 || otherSummaries[0].Provider != "other.example.test" {
				t.Fatalf("另一使用者聚合必须只含自己的行: %+v", otherSummaries)
			}

			// emptySummaries、emptyErr 分别保存日期范围之外（昨天）的汇总及查询错误。
			emptySummaries, emptyErr := ledger.DailySummaryForUser(ctx, ownerID, "2000-01-01", "2000-01-02")
			if emptyErr != nil {
				t.Fatalf("查询空日期范围: %v", emptyErr)
			}
			if len(emptySummaries) != 0 {
				t.Fatalf("范围外日期不应返回任何分组: %+v", emptySummaries)
			}
		})
	}
}

// TestResaleAIUsageRecordRejectsInvalidInput 验证账本拒绝一切无法归属或无法统计的记录。
// 缺少使用者、缺少模型、任务类型不属于转卖自有取值、状态非法或数值为负都必须直接拒绝，
// 否则「转卖花了多少」会被无法归属或无法解释的行污染，预算口径也就无从回答。
func TestResaleAIUsageRecordRejectsInvalidInput(t *testing.T) {
	// s、cleanup 是已完成全量迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是当前校验测试使用的请求上下文。
	ctx := context.Background()
	// userID 是本测试用于构造合法记录的使用者主键。
	userID := seedResaleUser(t, s, "resale-usage-invalid")
	// ledger 是直接指向临时库连接池的转卖用量账本。
	ledger := &ResaleAIUsage{DB: s.DB}
	// valid 是各字段都合法的基线记录；后续每个用例只改动一个字段，失败原因因此唯一可解释。
	valid := ResaleAIUsageRecord{
		UserID: userID, Provider: "ai.example.test", Model: "light-model", TaskType: ResaleAIUsageTaskParse,
		PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15, DurationMS: 120, Status: "success",
	}
	// err 是基线记录本身的写入错误；基线必须可写入，否则后续拒绝断言没有对照。
	if err := ledger.Record(ctx, valid); err != nil {
		t.Fatalf("基线记录必须可写入: %v", err)
	}

	// missingUser 是缺少使用者的记录：账本按使用者归属，缺少归属的行无法参与任何聚合。
	missingUser := valid
	missingUser.UserID = 0
	// err 是缺少使用者时账本返回的校验错误。
	if err := ledger.Record(ctx, missingUser); err == nil {
		t.Fatal("缺少使用者必须被拒绝")
	}

	// blankModel 是模型名仅为空白字符的记录；空白模型无法解释为「实际用了哪个模型」。
	blankModel := valid
	blankModel.Model = "   "
	// err 是模型名为空白时账本返回的校验错误。
	if err := ledger.Record(ctx, blankModel); err == nil {
		t.Fatal("空白模型名必须被拒绝")
	}

	// accountTask 是复用账号级任务类型的记录；账号级与用户级语义不得混在同一张表里。
	accountTask := valid
	accountTask.TaskType = "text"
	// err 是任务类型不属于转卖自有取值时账本返回的校验错误。
	if err := ledger.Record(ctx, accountTask); err == nil {
		t.Fatal("账号级任务类型必须被拒绝")
	}

	// blankTask 是任务类型为空的记录。
	blankTask := valid
	blankTask.TaskType = ""
	// err 是任务类型为空时账本返回的校验错误。
	if err := ledger.Record(ctx, blankTask); err == nil {
		t.Fatal("空任务类型必须被拒绝")
	}

	// badStatus 是状态既不是 success 也不是 failed 的记录。
	badStatus := valid
	badStatus.Status = "pending"
	// err 是状态非法时账本返回的校验错误。
	if err := ledger.Record(ctx, badStatus); err == nil {
		t.Fatal("非法状态必须被拒绝")
	}

	// negativeTokens 是 Token 为负数的记录；负数会让聚合结果失真。
	negativeTokens := valid
	negativeTokens.PromptTokens = -1
	// err 是 Token 为负时账本返回的校验错误。
	if err := ledger.Record(ctx, negativeTokens); err == nil {
		t.Fatal("负 Token 必须被拒绝")
	}

	// negativeDuration 是耗时为负数的记录；负耗时会让预算结算把额度算回去。
	negativeDuration := valid
	negativeDuration.DurationMS = -5
	// err 是耗时为负时账本返回的校验错误。
	if err := ledger.Record(ctx, negativeDuration); err == nil {
		t.Fatal("负耗时必须被拒绝")
	}

	// nilLedger 是未装配的账本实例；生产装配缺失时必须拒绝而不是触碰数据库。
	var nilLedger *ResaleAIUsage
	// err 是未装配账本返回的初始化错误。
	if err := nilLedger.Record(ctx, valid); err == nil {
		t.Fatal("未装配账本必须拒绝写入")
	}
	// emptyLedger 是连接池为空的账本实例。
	emptyLedger := &ResaleAIUsage{}
	// err 是连接池为空时账本返回的初始化错误。
	if err := emptyLedger.Record(ctx, valid); err == nil {
		t.Fatal("连接池为空的账本必须拒绝写入")
	}
}

// TestResaleAIUsageSummaryRejectsInvalidScope 验证聚合查询拒绝未装配、非法使用者与非法日期范围。
// 日期范围必须严格采用 YYYY-MM-DD 且起点不晚于终点，否则聚合会静默返回不完整的窗口。
func TestResaleAIUsageSummaryRejectsInvalidScope(t *testing.T) {
	// s、cleanup 是已完成全量迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是当前校验测试使用的请求上下文。
	ctx := context.Background()
	// ledger 是直接指向临时库连接池的转卖用量账本。
	ledger := &ResaleAIUsage{DB: s.DB}
	// nilLedger 是未装配的账本实例。
	var nilLedger *ResaleAIUsage
	// err 是未装配账本执行聚合时返回的初始化错误。
	if _, err := nilLedger.DailySummaryForUser(ctx, 1, "2026-01-01", "2026-01-02"); err == nil {
		t.Fatal("未装配账本必须拒绝聚合")
	}
	// err 是使用者标识非正时聚合返回的参数校验错误。
	if _, err := ledger.DailySummaryForUser(ctx, 0, "2026-01-01", "2026-01-02"); err != ErrInvalidUserID {
		t.Fatalf("使用者标识非正必须返回 ErrInvalidUserID, got %v", err)
	}
	// err 是起点日期格式非法时聚合返回的校验错误。
	if _, err := ledger.DailySummaryForUser(ctx, 1, "2026/01/01", "2026-01-02"); err == nil {
		t.Fatal("起点日期格式非法必须被拒绝")
	}
	// err 是终点日期为不存在的日历日期时聚合返回的校验错误。
	if _, err := ledger.DailySummaryForUser(ctx, 1, "2026-01-01", "2026-02-30"); err == nil {
		t.Fatal("不存在的日历日期必须被拒绝")
	}
	// err 是起点晚于终点时聚合返回的校验错误。
	if _, err := ledger.DailySummaryForUser(ctx, 1, "2026-01-03", "2026-01-02"); err == nil {
		t.Fatal("起点晚于终点必须被拒绝")
	}
}

// TestMultiDB_ResaleAIUserTablesCascadeOnUserDelete 验证删除使用者会级联清理两张用户级表。
// 函数名以 TestMultiDB_ 开头，使 CI 的 make test-multidb（只跑 ^TestMultiDB_）会在 MySQL 与 PostgreSQL 上执行它。
// 残留行会让已注销使用者继续占用预算额度并留在用量账本里，因此外键必须真正生效。
func TestMultiDB_ResaleAIUserTablesCascadeOnUserDelete(t *testing.T) {
	// target 是当前数据库方言对应的测试资源集合。
	for _, target := range allTestTargets(t) {
		// target 是当前子测试独立持有的数据库测试资源副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是当前级联测试使用的请求上下文。
			ctx := context.Background()
			// suffix 保证每个方言测试创建的使用者名称唯一。
			suffix := fmt.Sprintf("%d", time.Now().UnixNano())
			// userID 是本测试即将被删除的使用者主键。
			userID := seedTargetUser(t, target.store, target.name+"_resale_cascade_"+suffix)
			// ledger 是直接指向当前测试连接池的转卖用量账本。
			ledger := &ResaleAIUsage{DB: target.store.DB}
			// budget 是直接指向当前测试连接池的转卖预算仓储；方言必须显式传入，保证「不存在则创建」语句形态正确。
			budget := &ResaleAIBudget{DB: target.store.DB, Dialect: target.dialect}
			// err 是写入一条用量记录的错误。
			if err := ledger.Record(ctx, ResaleAIUsageRecord{
				UserID: userID, Provider: "ai.example.test", Model: "light-model",
				TaskType: ResaleAIUsageTaskParse, Status: "success",
			}); err != nil {
				t.Fatalf("记录用量: %v", err)
			}
			// sessionScope 是本次预留使用的会话级作用域，用于验证同会话内的并发上限。
			sessionScope := ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeSession, ScopeID: "cascade-session"}
			// requestScope 是本次预留使用的单次请求作用域，与会话作用域共同构成两级配额。
			requestScope := ResaleAIBudgetScope{ScopeType: ResaleAIBudgetScopeRequest, ScopeID: "cascade-request"}
			// err 是为该使用者预留一次预算的错误；预留成功后两张表都必须有该使用者的行。
			if _, err := budget.Reserve(ctx, userID, sessionScope, requestScope, ResaleAIBudgetLimits{}); err != nil {
				t.Fatalf("预留预算: %v", err)
			}

			// deleteErr 保存删除归属使用者以触发外键级联的错误。
			if _, deleteErr := target.store.DB.ExecContext(ctx, `DELETE FROM users WHERE id=?`, userID); deleteErr != nil {
				t.Fatalf("删除使用者: %v", deleteErr)
			}
			// usageCount、budgetCount 保存级联后的残留行数。
			var usageCount, budgetCount int
			// usageErr 保存用量账本残留计数的查询错误。
			usageErr := target.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_ai_usage_records WHERE user_id=?`, userID).Scan(&usageCount)
			// budgetErr 保存预算计数器残留计数的查询错误。
			budgetErr := target.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_ai_budget_counters WHERE user_id=?`, userID).Scan(&budgetCount)
			// 级联清理必须两个表都生效，任一计数查询失败都直接终止。
			if usageErr != nil || budgetErr != nil {
				t.Fatalf("统计残留行数失败: usageErr=%v budgetErr=%v", usageErr, budgetErr)
			}
			if usageCount != 0 || budgetCount != 0 {
				t.Fatalf("删除使用者后应级联清理: usage=%d budget=%d", usageCount, budgetCount)
			}
		})
	}
}

// TestResaleAIUsageVisionOcrDenoiseTaskTypes 验证第十二批新增的视觉、OCR 与去噪任务类型可记账、可聚合，且列宽不越界。
// 三类任务必须各自独立成组，便于分别核算多模态选品/预填、面单识别与行情去噪的模型成本；
// 同时账号级的 text 等取值仍必须被拒绝，常量写进 CHAR/VARCHAR(16) 列前必须先校验字符数。
func TestResaleAIUsageVisionOcrDenoiseTaskTypes(t *testing.T) {
	// s、cleanup 是已完成全量迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是当前用量测试使用的请求上下文。
	ctx := context.Background()
	// userID 是产生本组转卖任务调用的使用者主键。
	userID := seedResaleUser(t, s, "resale-usage-vision-ocr-denoise")
	// ledger 是直接指向临时库连接池的转卖用量账本。
	ledger := &ResaleAIUsage{DB: s.DB}

	// newTasks 是本测试覆盖的三种新任务类型，顺序固定用于按序断言聚合分组。
	newTasks := []string{ResaleAIUsageTaskVision, ResaleAIUsageTaskOcr, ResaleAIUsageTaskDenoise}
	// taskType 是当前循环正在核对的任务类型常量。
	for _, taskType := range newTasks {
		if len(taskType) > 16 {
			t.Fatalf("任务类型超出 16 字符列宽: %q (%d)", taskType, len(taskType))
		}
		if !isResaleAIUsageTaskType(taskType) {
			t.Fatalf("任务类型应在白名单内: %q", taskType)
		}
	}
	// 三个新常量两两不等且均不同于既有取值，避免聚合时被合并到同一分组。
	if ResaleAIUsageTaskVision == ResaleAIUsageTaskOcr || ResaleAIUsageTaskVision == ResaleAIUsageTaskDenoise || ResaleAIUsageTaskOcr == ResaleAIUsageTaskDenoise {
		t.Fatalf("新增任务类型常量必须互不相同: vision=%q ocr=%q denoise=%q", ResaleAIUsageTaskVision, ResaleAIUsageTaskOcr, ResaleAIUsageTaskDenoise)
	}
	// rejectedTasks 是不得进入转卖账本的取值：账号级任务类型、空串与未知取值都必须拒绝。
	rejectedTasks := []string{"text", "", "unknown_task"}
	// taskType 是当前循环正在核对是否被拒绝的任务类型。
	for _, taskType := range rejectedTasks {
		if isResaleAIUsageTaskType(taskType) {
			t.Fatalf("非法任务类型不应通过白名单: %q", taskType)
		}
		// err 是写入非法任务类型时账本返回的校验错误。
		if err := ledger.Record(ctx, ResaleAIUsageRecord{
			UserID: userID, Provider: "ai.example.test", Model: "vision-model", TaskType: taskType, Status: "success",
		}); err == nil {
			t.Fatalf("非法任务类型必须被拒绝写入: %q", taskType)
		}
	}

	// taskType 是本次循环写入并随后核对的任务类型。
	for _, taskType := range newTasks {
		// err 是写入该任务类型的一条成功用量记录时的数据库错误。
		if err := ledger.Record(ctx, ResaleAIUsageRecord{
			UserID: userID, Provider: "ai.example.test", Model: "vision-model", TaskType: taskType,
			PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15, DurationMS: 20, Status: "success",
		}); err != nil {
			t.Fatalf("记录 %s 用量: %v", taskType, err)
		}
	}

	// today 是按 UTC 生成的用量日期，查询边界与账本日期采用同一时区。
	today := time.Now().UTC().Format("2006-01-02")
	// summaries、summaryErr 分别保存日用量汇总及查询错误。
	summaries, summaryErr := ledger.DailySummaryForUser(ctx, userID, today, today)
	if summaryErr != nil {
		t.Fatalf("查询日用量: %v", summaryErr)
	}
	if len(summaries) != len(newTasks) {
		t.Fatalf("应得到 %d 个任务分组: %+v", len(newTasks), summaries)
	}
	// seen 记录聚合结果中已经出现的任务类型，用于确认三类任务都各自成组且不串组。
	seen := map[string]bool{}
	// summary 是当前正在核对的任务分组用量。
	for _, summary := range summaries {
		if summary.Model != "vision-model" || summary.Calls != 1 || summary.FailedCalls != 0 || summary.TotalTokens != 15 {
			t.Fatalf("用量聚合不符: %+v", summary)
		}
		if summary.TaskType != ResaleAIUsageTaskVision && summary.TaskType != ResaleAIUsageTaskOcr && summary.TaskType != ResaleAIUsageTaskDenoise {
			t.Fatalf("出现非预期任务类型分组: %+v", summary)
		}
		seen[summary.TaskType] = true
	}
	// taskType 是当前核对是否出现在聚合结果中的新任务类型。
	for _, taskType := range newTasks {
		if !seen[taskType] {
			t.Fatalf("聚合结果缺少任务分组 %s: %+v", taskType, summaries)
		}
	}
}

// TestResaleAIUsageStaleTipRetitleTaskTypes 验证第十四批新增的滞销提示与滞销换题任务类型可记账、可聚合，且列宽不越界。
// 两类任务必须与既有五种取值互不相同，避免托管降价成本被并入其它分组；
// 账号级取值与未知取值仍必须被拒绝，常量写入 VARCHAR(16) 列前必须同时校验字节数与字符数。
func TestResaleAIUsageStaleTipRetitleTaskTypes(t *testing.T) {
	// s、cleanup 是已完成全量迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是当前用量测试使用的请求上下文。
	ctx := context.Background()
	// userID 是产生本组转卖任务调用的使用者主键。
	userID := seedResaleUser(t, s, "resale-usage-stale-tip-retitle")
	// ledger 是直接指向临时库连接池的转卖用量账本。
	ledger := &ResaleAIUsage{DB: s.DB}

	// newTasks 是本测试覆盖的两种新任务类型，顺序固定用于按序断言聚合分组。
	newTasks := []string{ResaleAIUsageTaskStaleTip, ResaleAIUsageTaskRetitle}
	// taskType 是当前循环正在核对的任务类型常量。
	for _, taskType := range newTasks {
		if len(taskType) > 16 || utf8.RuneCountInString(taskType) > 16 {
			t.Fatalf("任务类型超出 16 字符列宽: %q (bytes=%d runes=%d)", taskType, len(taskType), utf8.RuneCountInString(taskType))
		}
		if !isResaleAIUsageTaskType(taskType) {
			t.Fatalf("任务类型应在白名单内: %q", taskType)
		}
	}
	// 两个新常量不得与既有五种取值重复，避免聚合时被合并到同一分组。
	// existingTasks 是本批之前已登记的全部转卖任务类型，用于确认新旧取值互斥。
	existingTasks := []string{ResaleAIUsageTaskParse, ResaleAIUsageTaskDraft, ResaleAIUsageTaskVision, ResaleAIUsageTaskOcr, ResaleAIUsageTaskDenoise}
	// taskType 是当前正在与既有取值比对的新任务类型。
	for _, taskType := range newTasks {
		// existing 是当前参与互斥比对的既有任务类型。
		for _, existing := range existingTasks {
			if taskType == existing {
				t.Fatalf("新增任务类型与既有取值重复: %q", taskType)
			}
		}
	}
	if ResaleAIUsageTaskStaleTip == ResaleAIUsageTaskRetitle {
		t.Fatalf("新增任务类型常量必须互不相同: staleTip=%q retitle=%q", ResaleAIUsageTaskStaleTip, ResaleAIUsageTaskRetitle)
	}
	// rejectedTasks 是不得进入转卖账本的取值：账号级任务类型、空串与未知取值都必须拒绝。
	rejectedTasks := []string{"text", "vision", "", "resale_unknown"}
	// taskType 是当前循环正在核对是否被拒绝的任务类型。
	for _, taskType := range rejectedTasks {
		if isResaleAIUsageTaskType(taskType) {
			t.Fatalf("非法任务类型不应通过白名单: %q", taskType)
		}
		// err 是写入非法任务类型时账本返回的校验错误。
		if err := ledger.Record(ctx, ResaleAIUsageRecord{
			UserID: userID, Provider: "ai.example.test", Model: "managed-model", TaskType: taskType, Status: "success",
		}); err == nil {
			t.Fatalf("非法任务类型必须被拒绝写入: %q", taskType)
		}
	}

	// taskType 是本次循环写入并随后核对的任务类型。
	for _, taskType := range newTasks {
		// err 是写入该任务类型的一条成功用量记录时的数据库错误。
		if err := ledger.Record(ctx, ResaleAIUsageRecord{
			UserID: userID, Provider: "ai.example.test", Model: "managed-model", TaskType: taskType,
			PromptTokens: 12, CompletionTokens: 6, TotalTokens: 18, DurationMS: 25, Status: "success",
		}); err != nil {
			t.Fatalf("记录 %s 用量: %v", taskType, err)
		}
	}

	// today 是按 UTC 生成的用量日期，查询边界与账本日期采用同一时区。
	today := time.Now().UTC().Format("2006-01-02")
	// summaries、summaryErr 分别保存日用量汇总及查询错误。
	summaries, summaryErr := ledger.DailySummaryForUser(ctx, userID, today, today)
	if summaryErr != nil {
		t.Fatalf("查询日用量: %v", summaryErr)
	}
	if len(summaries) != len(newTasks) {
		t.Fatalf("应得到 %d 个任务分组: %+v", len(newTasks), summaries)
	}
	// seen 记录聚合结果中已经出现的任务类型，用于确认两类新任务都各自成组且不串组。
	seen := map[string]bool{}
	// summary 是当前正在核对的任务分组用量。
	for _, summary := range summaries {
		if summary.Model != "managed-model" || summary.Calls != 1 || summary.FailedCalls != 0 || summary.TotalTokens != 18 {
			t.Fatalf("用量聚合不符: %+v", summary)
		}
		if summary.TaskType != ResaleAIUsageTaskStaleTip && summary.TaskType != ResaleAIUsageTaskRetitle {
			t.Fatalf("出现非预期任务类型分组: %+v", summary)
		}
		seen[summary.TaskType] = true
	}
	// taskType 是当前核对是否出现在聚合结果中的新任务类型。
	for _, taskType := range newTasks {
		if !seen[taskType] {
			t.Fatalf("聚合结果缺少任务分组 %s: %+v", taskType, summaries)
		}
	}
}

// TestResaleAIUsageBriefTaskType 验证第十五批新增每日简报任务类型 resale_brief 可正常入账，账号级 text 类型仍被拒绝。
func TestResaleAIUsageBriefTaskType(t *testing.T) {
	// s、cleanup 是已完成迁移的临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本测试读写上下文。
	ctx := context.Background()
	// userID 是发起简报模型调用的本地用户主键。
	userID := seedResaleUser(t, s, "brief-usage-owner")

	// briefRec 是一条任务类型为每日简报的转卖 AI 用量记录。
	briefRec := ResaleAIUsageRecord{
		UserID: userID, Provider: "ai.example.test", Model: "brief-model",
		TaskType: ResaleAIUsageTaskBrief, PromptTokens: 100, CompletionTokens: 30, TotalTokens: 130,
		DurationMS: 1200, Status: "success",
	}
	// ledger 是转卖 AI 用量账本仓储。
	ledger := s.ResaleAIUsage
	// 简报任务类型应被账本白名单接受。
	if err := ledger.Record(ctx, briefRec); err != nil {
		t.Fatalf("记录 resale_brief 用量: %v", err)
	}
	// accountTask 是把账号级任务类型 text 写入转卖账本的记录，必须被白名单拒绝。
	accountTask := briefRec
	accountTask.TaskType = "text"
	// 账号级任务类型应被拒绝，此处检查预期内的非 nil 错误。
	if err := ledger.Record(ctx, accountTask); err == nil {
		t.Fatal("账号级任务类型 text 不应写入转卖账本")
	}
}
