package composition

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"xianyu-go/internal/adapter"
	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// newResaleCompositionFixture 构造转卖装配测试所需的临时 SQLite 仓储入口与转卖适配器工厂。
// 返回值依次是仓储入口、转卖适配器工厂与清理函数；清理函数必须在本函数返回后由调用方 defer 执行。
// 迁移在 db.Open 内完成，因此新表（行情样本、选品池候选）在夹具里已经可用。
func newResaleCompositionFixture(t *testing.T) (*db.Store, *adapter.ResaleDependencies, func()) {
	t.Helper()
	// ctx 是打开数据库与迁移使用的上下文。
	ctx := context.Background()
	// sqlDB、dialect、openErr 分别是临时库连接、方言及打开错误。
	sqlDB, dialect, openErr := db.Open(ctx, filepath.Join(t.TempDir(), "resale-composition.db"))
	if openErr != nil {
		t.Fatal(openErr)
	}
	// store 是绑定迁移后数据库的仓储入口。
	store := db.NewStore(sqlDB, dialect)
	// deps、depsErr 是转卖适配器工厂及其构造错误。
	deps, depsErr := adapter.NewResaleDependencies(store)
	if depsErr != nil {
		t.Fatalf("NewResaleDependencies: %v", depsErr)
	}
	// cleanup 是关闭临时库连接的清理函数；关闭错误无可挽回，忽略。
	return store, deps, func() { _ = sqlDB.Close() }
}

// TestBuildResaleServiceAssemblesWithoutPlatformCalls 验证转卖服务集合的七个应用服务全部装配，
// 且装配过程绝不调用平台客户端工厂：行情搜索只能在使用者触发时发起一次平台请求，
// 装配期构造适配器、读取配置或写入审计都不允许碰到平台。
// 图片库与单品发布服务均传 nil：发布能力降级为缺失，但验货与草稿两个服务必须照常装配。
func TestBuildResaleServiceAssemblesWithoutPlatformCalls(t *testing.T) {
	// _, deps、cleanup 分别是未使用的仓储入口、转卖适配器工厂与清理函数。
	_, deps, cleanup := newResaleCompositionFixture(t)
	defer cleanup()
	// clientCalls 记录平台客户端工厂被调用的次数；装配期间必须保持 0。
	clientCalls := 0
	// dependencies 是只提供转卖装配所需两项依赖的组合依赖。
	dependencies := Dependencies{
		ResaleDependencies: deps,
		MTopClient: func() adapter.MTOPClient {
			clientCalls++
			return nil
		},
	}
	// set、buildErr 是转卖服务集合及其构造错误。
	set, buildErr := buildResaleService(dependencies, nil, nil)
	if buildErr != nil {
		t.Fatalf("buildResaleService: %v", buildErr)
	}
	if set.Service == nil || set.FloorLookupService == nil || set.MarketService == nil || set.CandidateService == nil ||
		set.ScreeningService == nil || set.InspectionService == nil || set.DraftService == nil {
		t.Fatalf("七个服务必须全部装配: %+v", set)
	}
	if clientCalls != 0 {
		t.Fatalf("装配不得调用平台客户端工厂: calls=%d", clientCalls)
	}
}

// TestBuildResaleServiceRunsEveryUseCaseOnRealDatabase 验证真实装配下的端到端行为：
// 采购单创建冻结底价、候选录入在未配置 AI 密钥时降级保留原文、筛选写回结论、行情统计返回零值、
// 行情搜索在平台请求之前被参数校验拒绝，且读取敏感 AI 配置留下访问审计、全流程零平台请求。
func TestBuildResaleServiceRunsEveryUseCaseOnRealDatabase(t *testing.T) {
	// store、deps、cleanup 分别是临时库仓储入口、转卖适配器工厂与清理函数。
	store, deps, cleanup := newResaleCompositionFixture(t)
	defer cleanup()
	// ctx 是所有用例共用的上下文。
	ctx := context.Background()
	// _, createErr 保存创建归属用户的失败原因；候选与采购单都按用户归属，必须先有真实用户。
	if _, createErr := store.Users.Create(ctx, "resale-composition", "resale@example.test", "pw"); createErr != nil {
		t.Fatalf("创建用户: %v", createErr)
	}
	// user、userErr 是刚创建的用户与读取失败原因。
	user, userErr := store.Users.GetByUsername(ctx, "resale-composition")
	if userErr != nil || user == nil {
		t.Fatalf("读取用户: %v", userErr)
	}
	// clientCalls 记录平台客户端工厂被调用的次数；本测试全程不得发起任何平台请求。
	clientCalls := 0
	// set、buildErr 是转卖服务集合及其构造错误。
	set, buildErr := buildResaleService(Dependencies{
		ResaleDependencies: deps,
		MTopClient: func() adapter.MTOPClient {
			clientCalls++
			return nil
		},
	}, nil, nil)
	if buildErr != nil {
		t.Fatalf("buildResaleService: %v", buildErr)
	}

	// purchase、purchaseErr 保存创建的采购单与失败原因；买入价与运费给出后底价必须由成本参数冻结。
	purchase, purchaseErr := set.CreatePurchase(ctx, resaleapp.Purchase{
		UserID: user.ID, Title: "二手显示器", BuyPriceCents: 10000, BuyShippingCents: 500,
	})
	if purchaseErr != nil || purchase.FloorPriceCents <= 0 {
		t.Fatalf("采购单必须创建并冻结正数底价: %+v err=%v", purchase, purchaseErr)
	}

	// candidate、addErr 保存录入的候选与失败原因。
	candidate, addErr := set.AddCandidate(ctx, user.ID, "  卖家标题：某品牌 X1 199 包邮  ")
	if addErr != nil {
		t.Fatalf("AddCandidate: %v", addErr)
	}
	if candidate.RawText != "卖家标题：某品牌 X1 199 包邮" {
		t.Fatalf("原文必须去除首尾空白后入库: %q", candidate.RawText)
	}
	// 迁移预置的 AI 密钥为空：解析必须降级为人工填写提示，而不是让录入失败，也不是静默发出模型请求。
	if len(candidate.Parsed.Notes) != 1 || !strings.HasPrefix(candidate.Parsed.Notes[0], "AI 解析失败：") {
		t.Fatalf("未配置 AI 密钥时必须降级保留原文并给出提示: %+v", candidate.Parsed.Notes)
	}

	// result、screenErr 保存筛选结论与失败原因；候选没有行情且要价未知，只能降级为观察。
	result, screenErr := set.ScreenCandidate(ctx, user.ID, candidate.ID)
	if screenErr != nil {
		t.Fatalf("ScreenCandidate: %v", screenErr)
	}
	if result.Decision != resaleapp.DecisionWatch || len(result.Layers) != 4 || result.Calibrated {
		t.Fatalf("未校准候选必须判为观察并保留四层留痕: %+v", result)
	}
	// stored、storedErr 保存读回的候选；筛选只能改写结论与更新时间，不得改写原文与解析结果。
	stored, storedErr := set.GetCandidate(ctx, user.ID, candidate.ID)
	if storedErr != nil || stored.Decision != resaleapp.DecisionWatch || stored.RawText != candidate.RawText {
		t.Fatalf("筛选必须写回结论且保留原文: %+v err=%v", stored, storedErr)
	}

	// stats、statsErr 保存尚无样本的关键词统计；没有行情必须返回零值统计而不是错误。
	stats, statsErr := set.StatsByKeyword(ctx, user.ID, "耳机")
	if statsErr != nil || stats.SampleCount != 0 {
		t.Fatalf("无样本关键词必须返回零值统计: %+v err=%v", stats, statsErr)
	}

	// _, searchErr 保存账号标识为空时的搜索失败原因；校验必须发生在平台请求之前。
	_, searchErr := set.SearchMarket(ctx, user.ID, "", "耳机")
	if searchErr == nil {
		t.Fatal("账号标识为空的行情搜索必须被拒绝")
	}

	// audits、auditErr 保存该用户的敏感访问审计；读取 AI 密钥前必须先落审计，且审计不含密钥值。
	audits, auditErr := store.SecurityAudit.ListByUser(ctx, user.ID, 10)
	if auditErr != nil {
		t.Fatalf("读取审计: %v", auditErr)
	}
	if len(audits) != 1 || audits[0].Action != "settings.use" || audits[0].Resource != "resale_candidate_parse" ||
		len(audits[0].Keys) != 1 || audits[0].Keys[0] != "ai_api_key" {
		t.Fatalf("读取 AI 密钥必须留下单条审计且只记录键名: %+v", audits)
	}

	if clientCalls != 0 {
		t.Fatalf("本用例全程不得发起平台请求: calls=%d", clientCalls)
	}
}

// TestBuildResaleServiceRejectsMissingDependencies 验证组合根在转卖适配器工厂缺失时拒绝装配，
// 且 AI 配置读取器缺失时把解析器与写稿器都降级为 nil：解析与写稿能力缺失不能让整个转卖工作台不可用。
func TestBuildResaleServiceRejectsMissingDependencies(t *testing.T) {
	// _, deps、cleanup 分别是未使用的仓储入口、转卖适配器工厂与清理函数。
	_, deps, cleanup := newResaleCompositionFixture(t)
	defer cleanup()
	// set、buildErr 是缺少转卖适配器工厂时的构造结果与错误。
	set, buildErr := buildResaleService(Dependencies{}, nil, nil)
	if buildErr == nil || set != nil {
		t.Fatalf("缺少转卖适配器工厂必须拒绝装配: set=%v err=%v", set, buildErr)
	}
	// missingParser 是依赖缺失时的解析器；必须降级为 nil 而不是构造半初始化对象。
	if missingParser := buildResaleCandidateParser(Dependencies{}); missingParser != nil {
		t.Fatal("缺少 AI 配置读取器时解析器必须降级为 nil")
	}
	// configuredParser 是依赖完整时的解析器；必须成功装配。
	if configuredParser := buildResaleCandidateParser(Dependencies{ResaleDependencies: deps}); configuredParser == nil {
		t.Fatal("依赖完整时解析器必须装配")
	}
	// missingWriter 是依赖缺失时的写稿器；必须降级为 nil 且不得是带类型的 nil 指针。
	if missingWriter := buildResaleAIDraftWriter(Dependencies{}); missingWriter != nil {
		t.Fatal("缺少 AI 配置读取器时写稿器必须降级为 nil")
	}
	// configuredWriter 是依赖完整时的写稿器；必须成功装配。
	if configuredWriter := buildResaleAIDraftWriter(Dependencies{ResaleDependencies: deps}); configuredWriter == nil {
		t.Fatal("依赖完整时写稿器必须装配")
	}
	// missingPublisher 是图片库与单品发布服务都缺失时的发布适配器；必须降级为 nil。
	if missingPublisher := buildResaleDraftPublisher(Dependencies{ResaleDependencies: deps}, nil, nil); missingPublisher != nil {
		t.Fatal("缺少图片库或单品发布服务时发布适配器必须降级为 nil")
	}
}
