package composition

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/adapter"
	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// newResaleCompositionFixture 构造转卖装配测试所需的临时 SQLite 仓储入口、转卖适配器工厂与商品适配器工厂。
// 返回值依次是仓储入口、转卖适配器工厂、商品适配器工厂与清理函数；清理函数必须在本函数返回后由调用方 defer 执行。
// 迁移在 db.Open 内完成，因此新表（行情样本、选品池候选）在夹具里已经可用。
// 商品适配器工厂是必需的：验货图片归属判定依赖图片元数据仓储，缺少它时验货服务会拒绝装配。
func newResaleCompositionFixture(t *testing.T) (*db.Store, *adapter.ResaleDependencies, *adapter.ItemDependencies, func()) {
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
	// itemDeps、itemDepsErr 是商品适配器工厂及其构造错误。
	itemDeps, itemDepsErr := adapter.NewItemDependencies(store)
	if itemDepsErr != nil {
		t.Fatalf("NewItemDependencies: %v", itemDepsErr)
	}
	// cleanup 是关闭临时库连接的清理函数；关闭错误无可挽回，忽略。
	return store, deps, itemDeps, func() { _ = sqlDB.Close() }
}

// TestBuildResaleServiceAssemblesWithoutPlatformCalls 验证转卖服务集合的十二个应用服务全部装配，
// 且装配过程绝不调用平台客户端工厂：行情搜索只能在使用者触发时发起一次平台请求，
// 装配期构造适配器、读取配置或写入审计都不允许碰到平台。
// 图片库与单品发布服务均传 nil：发布能力降级为缺失，但验货与草稿两个服务必须照常装配。
// 销售单、退货与毛利三个服务是第四批新增的必需能力，没有降级形态，因此也必须全部装配。
// 转卖闭环服务是第五批新增的必需能力：它只读写本地数据，同样没有降级形态。
// 受控在售改价服务是第八批新增的必需能力：平台改价适配器在本用例降级为 nil（平台客户端工厂返回 nil），
// 但改价服务本身与改价审计仓储必须照常装配，否则频率闸门与熔断判断没有数据来源。
func TestBuildResaleServiceAssemblesWithoutPlatformCalls(t *testing.T) {
	// _, deps、itemDeps、cleanup 分别是未使用的仓储入口、转卖适配器工厂、商品适配器工厂与清理函数。
	_, deps, itemDeps, cleanup := newResaleCompositionFixture(t)
	defer cleanup()
	// clientCalls 记录平台客户端工厂被调用的次数；装配期间必须保持 0。
	clientCalls := 0
	// dependencies 是只提供转卖装配所需三项依赖的组合依赖。
	dependencies := Dependencies{
		ResaleDependencies: deps,
		ItemDependencies:   itemDeps,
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
		set.ScreeningService == nil || set.InspectionService == nil || set.DraftService == nil ||
		set.SaleService == nil || set.ReturnService == nil || set.ProfitService == nil || set.PipelineService == nil ||
		set.RepriceService == nil {
		t.Fatalf("十二个服务必须全部装配: %+v", set)
	}
	if clientCalls != 0 {
		t.Fatalf("装配不得调用平台客户端工厂: calls=%d", clientCalls)
	}
}

// TestBuildResaleServiceRunsEveryUseCaseOnRealDatabase 验证真实装配下的端到端行为：
// 采购单创建冻结底价、候选录入在未配置 AI 密钥时降级保留原文、筛选写回结论、行情统计返回零值、
// 行情搜索在平台请求之前被参数校验拒绝，且读取敏感 AI 配置留下访问审计、全流程零平台请求。
func TestBuildResaleServiceRunsEveryUseCaseOnRealDatabase(t *testing.T) {
	// store、deps、itemDeps、cleanup 分别是临时库仓储入口、转卖适配器工厂、商品适配器工厂与清理函数。
	store, deps, itemDeps, cleanup := newResaleCompositionFixture(t)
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
		ItemDependencies:   itemDeps,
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
	// _, deps、itemDeps、cleanup 分别是未使用的仓储入口、转卖适配器工厂、商品适配器工厂与清理函数。
	_, deps, itemDeps, cleanup := newResaleCompositionFixture(t)
	defer cleanup()
	// set、buildErr 是缺少转卖适配器工厂时的构造结果与错误。
	set, buildErr := buildResaleService(Dependencies{}, nil, nil)
	if buildErr == nil || set != nil {
		t.Fatalf("缺少转卖适配器工厂必须拒绝装配: set=%v err=%v", set, buildErr)
	}
	// missingOwnership 是商品依赖缺失时的验货图片归属判定；必须降级为 nil 而不是放行任意图片主键。
	if missingOwnership := buildResaleInspectionImageOwnership(Dependencies{}); missingOwnership != nil {
		t.Fatal("缺少商品依赖时验货图片归属判定必须降级为 nil")
	}
	// configuredOwnership 是依赖完整时的验货图片归属判定；必须成功装配。
	if configuredOwnership := buildResaleInspectionImageOwnership(Dependencies{ResaleDependencies: deps, ItemDependencies: itemDeps}); configuredOwnership == nil {
		t.Fatal("依赖完整时验货图片归属判定必须装配")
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

// TestBuildResaleServiceRunsFourthBatchOnRealDatabase 验证真实装配下的第四批端到端行为：
// 候选订单读取、成交登记（事务内同时改采购单状态）、退货对账、毛利看板与压货提醒全部走通，
// 且全程零平台请求——第四批只读本地订单与采购单事实，不得发起任何 MTOP 调用。
//
// 数值口径（费率 1% / 退货损耗 2% / 默认卖出运费 0）：
//   - 毛利 = 成交金额 − 买入价 − 买入运费 − 卖出运费
//   - 预估净利 = 毛利 − 平台服务费 − 退货损耗预期值
//   - 实际净利 = 毛利 − 平台服务费 − 实际损失（与退货损耗预期值并列，不叠加）
func TestBuildResaleServiceRunsFourthBatchOnRealDatabase(t *testing.T) {
	// store、deps、itemDeps、cleanup 分别是临时库仓储入口、转卖适配器工厂、商品适配器工厂与清理函数。
	store, deps, itemDeps, cleanup := newResaleCompositionFixture(t)
	defer cleanup()
	// ctx 是所有用例共用的上下文。
	ctx := context.Background()
	// _, createErr 保存创建归属用户的失败原因；采购单与销售单都按用户归属，必须先有真实用户。
	if _, createErr := store.Users.Create(ctx, "resale-fourth", "resale-fourth@example.test", "pw"); createErr != nil {
		t.Fatalf("创建用户: %v", createErr)
	}
	// user、userErr 是刚创建的用户与读取失败原因。
	user, userErr := store.Users.GetByUsername(ctx, "resale-fourth")
	if userErr != nil || user == nil {
		t.Fatalf("读取用户: %v", userErr)
	}
	// clientCalls 记录平台客户端工厂被调用的次数；第四批全程不得发起任何平台请求。
	clientCalls := 0
	// set、buildErr 是转卖服务集合及其构造错误。
	set, buildErr := buildResaleService(Dependencies{
		ResaleDependencies: deps,
		ItemDependencies:   itemDeps,
		MTopClient: func() adapter.MTOPClient {
			clientCalls++
			return nil
		},
	}, nil, nil)
	if buildErr != nil {
		t.Fatalf("buildResaleService: %v", buildErr)
	}

	// settings、settingsErr 保存成本参数与失败原因；压货阈值必须大于 0，否则提醒整体关闭返回空列表。
	settings, settingsErr := set.SaveCostSettings(ctx, resaleapp.CostSettings{
		UserID: user.ID, PlatformFeeBps: 100, ReturnLossBps: 200,
		DefaultSellShippingCents: 0, DefaultTargetProfitCents: 0, PressureDays: 7,
	})
	if settingsErr != nil || settings.PressureDays != 7 {
		t.Fatalf("成本参数必须保存并带回压货阈值: %+v err=%v", settings, settingsErr)
	}

	// cookieErr 保存创建上架账号的失败原因；账号行只能经 Cookies.CreateOwned 写入。
	if cookieErr := store.Cookies.CreateOwned(ctx, "acc-fourth", "cv=acc-fourth", user.ID); cookieErr != nil {
		t.Fatalf("创建账号: %v", cookieErr)
	}

	// purchase、purchaseErr 保存创建的采购单与失败原因。
	purchase, purchaseErr := set.CreatePurchase(ctx, resaleapp.Purchase{
		UserID: user.ID, Title: "二手显卡", Category: "数码",
		BuyPriceCents: 10000, BuyShippingCents: 500, ExpectedPriceCents: 18000,
	})
	if purchaseErr != nil {
		t.Fatalf("创建采购单: %v", purchaseErr)
	}
	// listed、listedErr 保存改为已上架的采购单与失败原因；上架连接键是反查候选订单的唯一依据。
	listed, listedErr := set.UpdatePurchase(ctx, resaleapp.Purchase{
		ID: purchase.ID, UserID: user.ID, Title: purchase.Title, Category: purchase.Category,
		BuyPriceCents: purchase.BuyPriceCents, BuyShippingCents: purchase.BuyShippingCents,
		ExpectedPriceCents: purchase.ExpectedPriceCents, Status: "listed",
		ListedCookieID: "acc-fourth", ListedItemID: "item-fourth",
	})
	if listedErr != nil || listed.Status != "listed" || listed.ListedCookieID != "acc-fourth" {
		t.Fatalf("采购单必须改为已上架并带连接键: %+v err=%v", listed, listedErr)
	}
	// 上架时间只能由上架草稿发布成功时回写；本用例不走发布，因此恒为 0（不计入压货，也不计入流动性）。
	if listed.ListedAtUnix != 0 {
		t.Fatalf("未经发布回写的采购单上架时间必须为 0: %d", listed.ListedAtUnix)
	}

	// paidOrderID、unpaidOrderID、dirtyOrderID 分别是可登记、未付款与金额超精度的订单标识。
	paidOrderID, unpaidOrderID, dirtyOrderID := "order-paid", "order-unpaid", "order-dirty"
	// _, seedErr 保存写入订单事实的失败原因；测试文件可直接写 orders 行，账号行必须走 CreateOwned。
	if _, seedErr := store.DB.ExecContext(ctx,
		`INSERT INTO orders (order_id, cookie_id, item_id, buyer_id, amount, quantity, order_status, paid_at, created_at)
		 VALUES (?,?,?,?,?,?,?,?,?)`,
		paidOrderID, "acc-fourth", "item-fourth", "buyer-1", "¥180.00", "1", "2",
		"2026-01-01 00:00:00", "2026-01-01 00:00:00"); seedErr != nil {
		t.Fatalf("写入已付款订单: %v", seedErr)
	}
	// _, unpaidSeedErr 保存写入未付款订单的失败原因；状态码 1 归一为 processing。
	if _, unpaidSeedErr := store.DB.ExecContext(ctx,
		`INSERT INTO orders (order_id, cookie_id, item_id, buyer_id, amount, quantity, order_status, paid_at, created_at)
		 VALUES (?,?,?,?,?,?,?,?,?)`,
		unpaidOrderID, "acc-fourth", "item-fourth", "buyer-2", "¥180.00", "1", "1",
		"2026-01-02 00:00:00", "2026-01-02 00:00:00"); unpaidSeedErr != nil {
		t.Fatalf("写入未付款订单: %v", unpaidSeedErr)
	}
	// _, dirtySeedErr 保存写入脏金额订单的失败原因；三位小数超出「分」精度，必须标记不可登记。
	if _, dirtySeedErr := store.DB.ExecContext(ctx,
		`INSERT INTO orders (order_id, cookie_id, item_id, buyer_id, amount, quantity, order_status, paid_at, created_at)
		 VALUES (?,?,?,?,?,?,?,?,?)`,
		dirtyOrderID, "acc-fourth", "item-fourth", "buyer-3", "180.005", "1", "2",
		"2026-01-03 00:00:00", "2026-01-03 00:00:00"); dirtySeedErr != nil {
		t.Fatalf("写入脏金额订单: %v", dirtySeedErr)
	}

	// candidates、candidatesErr 保存候选订单列表与失败原因；按创建时间倒序排列。
	candidates, candidatesErr := set.ListSaleCandidates(ctx, user.ID, purchase.ID)
	if candidatesErr != nil || len(candidates) != 3 {
		t.Fatalf("候选列表应返回三条: %+v err=%v", candidates, candidatesErr)
	}
	// candidateByID 按订单标识索引候选，便于按名字断言而不依赖排序位置。
	candidateByID := make(map[string]resaleapp.SaleCandidate, len(candidates))
	// candidate 是当前遍历的候选订单。
	for _, candidate := range candidates {
		candidateByID[candidate.OrderID] = candidate
	}
	// paid 是可登记的候选；金额已由适配器换算为分，状态已归一为 pending_ship。
	paid := candidateByID[paidOrderID]
	if !paid.AmountValid || paid.AmountCents != 18000 || paid.OrderStatus != "pending_ship" || paid.AlreadyRegistered {
		t.Fatalf("可登记候选口径不符: %+v", paid)
	}
	// dirty 是金额超精度的候选；必须标记不可登记且金额恒为 0，绝不出现「有效但为 0」。
	dirty := candidateByID[dirtyOrderID]
	if dirty.AmountValid || dirty.AmountCents != 0 || dirty.Amount != "180.005" {
		t.Fatalf("脏金额候选必须标记不可登记并保留原文: %+v", dirty)
	}

	// _, unpaidErr 保存登记未付款订单的失败原因；必须按业务事实冲突拒绝（ErrOrderNotPaid），不得写入。
	if _, unpaidErr := set.RegisterSale(ctx, user.ID, purchase.ID, resaleapp.Sale{OrderID: unpaidOrderID}); !errors.Is(unpaidErr, resaleapp.ErrOrderNotPaid) {
		t.Fatalf("未付款订单必须拒绝登记: %v", unpaidErr)
	}
	// _, dirtySaleErr 保存登记脏金额订单的失败原因；必须按输入校验失败拒绝，不得写入 0 元成交。
	if _, dirtySaleErr := set.RegisterSale(ctx, user.ID, purchase.ID, resaleapp.Sale{OrderID: dirtyOrderID}); dirtySaleErr == nil {
		t.Fatal("金额不可解析的订单必须拒绝登记")
	}
	// stillListed、stillListedErr 保存两次拒绝之后的采购单；任何一次拒绝都不得留下半条写入。
	stillListed, stillListedErr := set.GetPurchase(ctx, user.ID, purchase.ID)
	if stillListedErr != nil || stillListed.Status != "listed" {
		t.Fatalf("被拒绝的登记不得改动采购单状态: %+v err=%v", stillListed, stillListedErr)
	}

	// soldAtUnix 是本用例固定的成交时间（2026-01-15 UTC），让月份聚合结果稳定可断言。
	soldAtUnix := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC).Unix()
	// sale、saleErr 保存登记成功的销售单与失败原因。
	sale, saleErr := set.RegisterSale(ctx, user.ID, purchase.ID, resaleapp.Sale{OrderID: paidOrderID, SoldAtUnix: soldAtUnix})
	if saleErr != nil || sale.ID <= 0 || sale.AmountCents != 18000 || sale.Quantity != "1" {
		t.Fatalf("成交登记必须写入订单事实: %+v err=%v", sale, saleErr)
	}
	// sold、soldErr 保存登记后的采购单；写销售单与改采购单状态必须在同一事务内提交。
	sold, soldErr := set.GetPurchase(ctx, user.ID, purchase.ID)
	if soldErr != nil || sold.Status != "sold" {
		t.Fatalf("成交登记必须同时把采购单改为已售: %+v err=%v", sold, soldErr)
	}
	// 已登记过成交的订单仍然出现在候选里并带 AlreadyRegistered 标记：前端据此禁用而不是隐藏，
	// 隐藏会让使用者以为订单丢了。
	registeredCandidates, registeredCandidatesErr := set.ListSaleCandidates(ctx, user.ID, purchase.ID)
	if registeredCandidatesErr != nil || len(registeredCandidates) != 3 {
		t.Fatalf("已售采购单仍必须列出候选: %+v err=%v", registeredCandidates, registeredCandidatesErr)
	}
	// registeredPaid 是已登记订单的候选；金额与状态事实不得因已登记而被改写。
	registeredPaid := candidateByIDFrom(registeredCandidates, paidOrderID)
	if !registeredPaid.AlreadyRegistered || !registeredPaid.AmountValid || registeredPaid.AmountCents != 18000 {
		t.Fatalf("已登记订单必须带标记且保留订单事实: %+v", registeredPaid)
	}
	// _, duplicateOnSoldErr 保存对已售采购单重复登记的失败原因；状态校验先于订单核对生效，
	// 因此这里拿到的是输入校验失败而不是唯一索引冲突——两者的先后顺序由 RegisterSale 固定，不得调整。
	if _, duplicateOnSoldErr := set.RegisterSale(ctx, user.ID, purchase.ID, resaleapp.Sale{OrderID: paidOrderID}); duplicateOnSoldErr == nil {
		t.Fatal("已售采购单不得再次登记成交")
	}

	// duplicatePurchase、duplicatePurchaseErr 保存第二张已上架采购单与失败原因；
	// 唯一索引路径需要一张仍处于已上架状态的采购单才能走到写事务。
	duplicatePurchase, duplicatePurchaseErr := set.CreatePurchase(ctx, resaleapp.Purchase{
		UserID: user.ID, Title: "第二件显卡", Category: "数码",
		BuyPriceCents: 10000, BuyShippingCents: 500, ExpectedPriceCents: 18000,
	})
	if duplicatePurchaseErr != nil {
		t.Fatalf("创建第二张采购单: %v", duplicatePurchaseErr)
	}
	// _, duplicateListedErr 保存把第二张采购单改为已上架的失败原因；连接键与首张相同，
	// 因此同一笔订单对它来说仍然是合法候选。
	if _, duplicateListedErr := set.UpdatePurchase(ctx, resaleapp.Purchase{
		ID: duplicatePurchase.ID, UserID: user.ID, Title: duplicatePurchase.Title, Category: duplicatePurchase.Category,
		BuyPriceCents: duplicatePurchase.BuyPriceCents, BuyShippingCents: duplicatePurchase.BuyShippingCents,
		ExpectedPriceCents: duplicatePurchase.ExpectedPriceCents, Status: "listed",
		ListedCookieID: "acc-fourth", ListedItemID: "item-fourth",
	}); duplicateListedErr != nil {
		t.Fatalf("第二张采购单改为已上架: %v", duplicateListedErr)
	}
	// _, duplicateErr 保存重复登记同一订单的失败原因；采购单状态、连接键、订单状态与金额全部通过后，
	// 必须由订单标识唯一索引拦截成「已登记过销售单」，且不留半条写入。
	if _, duplicateErr := set.RegisterSale(ctx, user.ID, duplicatePurchase.ID, resaleapp.Sale{OrderID: paidOrderID}); !errors.Is(duplicateErr, resaleapp.ErrSaleAlreadyExists) {
		t.Fatalf("同一订单重复登记必须由唯一索引拒绝: %v", duplicateErr)
	}
	// duplicateStillListed、duplicateStillListedErr 保存被唯一索引拒绝后的第二张采购单；
	// 事务回滚后它必须仍是已上架，且名下不得多出任何销售单。
	duplicateStillListed, duplicateStillListedErr := set.GetPurchase(ctx, user.ID, duplicatePurchase.ID)
	if duplicateStillListedErr != nil || duplicateStillListed.Status != "listed" {
		t.Fatalf("被唯一索引拒绝的登记不得改动采购单状态: %+v err=%v", duplicateStillListed, duplicateStillListedErr)
	}
	// duplicateSales、duplicateSalesErr 保存第二张采购单名下的销售单与失败原因；回滚后必须为空。
	duplicateSales, duplicateSalesErr := set.ListSalesByPurchase(ctx, user.ID, duplicatePurchase.ID)
	if duplicateSalesErr != nil || len(duplicateSales) != 0 {
		t.Fatalf("被唯一索引拒绝的登记不得留下销售单: %+v err=%v", duplicateSales, duplicateSalesErr)
	}

	// sales、salesErr 保存该用户名下的销售单列表与失败原因；被拒绝的第二张采购单不得让列表变成两条。
	sales, salesErr := set.ListSales(ctx, user.ID)
	if salesErr != nil || len(sales) != 1 || sales[0].ID != sale.ID || sales[0].Returned {
		t.Fatalf("销售单列表必须只有一条且未退货: %+v err=%v", sales, salesErr)
	}
	// salesByPurchase、salesByPurchaseErr 保存首张采购单名下的销售单与失败原因。
	salesByPurchase, salesByPurchaseErr := set.ListSalesByPurchase(ctx, user.ID, purchase.ID)
	if salesByPurchaseErr != nil || len(salesByPurchase) != 1 || salesByPurchase[0].ID != sale.ID {
		t.Fatalf("按采购单反查销售单必须只有一条: %+v err=%v", salesByPurchase, salesByPurchaseErr)
	}

	// summaryBefore、summaryBeforeErr 保存退货前的毛利看板与失败原因。
	summaryBefore, summaryBeforeErr := set.SummarizeProfits(ctx, user.ID)
	if summaryBeforeErr != nil {
		t.Fatalf("毛利看板: %v", summaryBeforeErr)
	}
	// 毛利 = 18000 − 10000 − 500 − 0 = 7500；平台服务费 = floor(18000×100/10000) = 180；
	// 退货损耗预期值 = floor(18000×200/10000) = 360；预估净利 = 7500 − 180 − 360 = 6960。
	if summaryBefore.Totals.SaleCount != 1 || summaryBefore.Totals.GrossCents != 7500 ||
		summaryBefore.Totals.PlatformFeeCents != 180 || summaryBefore.Totals.ReturnLossCents != 360 ||
		summaryBefore.Totals.EstimatedNetCents != 6960 || summaryBefore.Totals.ActualLossCents != 0 ||
		summaryBefore.Totals.ActualNetCents != 7320 {
		t.Fatalf("退货前毛利口径不符: %+v", summaryBefore.Totals)
	}
	if summaryBefore.Truncated || len(summaryBefore.Warnings) != 0 {
		t.Fatalf("未截断且成本可读时不得带警示: %+v", summaryBefore)
	}
	// byMonth 必须按成交月份（UTC）聚合出 2026-01，且不含实际损失。
	if len(summaryBefore.ByMonth) != 1 || summaryBefore.ByMonth[0].Month != "2026-01" ||
		summaryBefore.ByMonth[0].GrossCents != 7500 || summaryBefore.ByMonth[0].EstimatedNetCents != 6960 {
		t.Fatalf("按月聚合口径不符: %+v", summaryBefore.ByMonth)
	}
	// byCategory 必须只有「数码」一类，且批次成本可读。
	if len(summaryBefore.ByCategory) != 1 || summaryBefore.ByCategory[0].Category != "数码" {
		t.Fatalf("按类目聚合口径不符: %+v", summaryBefore.ByCategory)
	}
	if len(summaryBefore.ByPurchase) != 1 || summaryBefore.ByPurchase[0].PurchaseID != purchase.ID ||
		!summaryBefore.ByPurchase[0].CostKnown || summaryBefore.ByPurchase[0].Title != purchase.Title {
		t.Fatalf("按批次聚合口径不符: %+v", summaryBefore.ByPurchase)
	}

	// record、recordErr 保存登记的卖出退货与失败原因；实际损失由使用者填写，系统原样接受。
	record, recordErr := set.AddReturn(ctx, user.ID, purchase.ID, resaleapp.Return{
		SaleID: sale.ID, Kind: "sell_return", Responsibility: "carrier",
		RefundCents: 18000, ActualLossCents: 1500, Note: "运输途中损坏",
		OccurredAtUnix: soldAtUnix + 86400,
	})
	if recordErr != nil || record.ID <= 0 || record.ActualLossCents != 1500 {
		t.Fatalf("退货对账必须写入并保留使用者填写的实际损失: %+v err=%v", record, recordErr)
	}
	// _, repeatErr 保存对同一销售单重复登记退货的失败原因；重复登记会让同一笔损失被扣两次。
	if _, repeatErr := set.AddReturn(ctx, user.ID, purchase.ID, resaleapp.Return{
		SaleID: sale.ID, Kind: "sell_return", Responsibility: "carrier", ActualLossCents: 1500,
	}); repeatErr == nil {
		t.Fatal("同一销售单重复登记退货必须拒绝")
	}
	// returns、returnsErr 保存该采购单名下的退货记录与失败原因。
	returns, returnsErr := set.ListReturns(ctx, user.ID, purchase.ID)
	if returnsErr != nil || len(returns) != 1 || returns[0].ID != record.ID {
		t.Fatalf("退货列表必须只有一条: %+v err=%v", returns, returnsErr)
	}
	// returnedSales、returnedSalesErr 保存退货后的销售单；卖出退货只标记销售单，不改采购单状态。
	returnedSales, returnedSalesErr := set.ListSales(ctx, user.ID)
	if returnedSalesErr != nil || len(returnedSales) != 1 || !returnedSales[0].Returned {
		t.Fatalf("卖出退货必须标记销售单: %+v err=%v", returnedSales, returnedSalesErr)
	}
	// afterReturn、afterReturnErr 保存退货后的采购单；货回到我手上，采购单仍是已售可重新上架。
	afterReturn, afterReturnErr := set.GetPurchase(ctx, user.ID, purchase.ID)
	if afterReturnErr != nil || afterReturn.Status != "sold" {
		t.Fatalf("卖出退货不得改采购单状态: %+v err=%v", afterReturn, afterReturnErr)
	}

	// summaryAfter、summaryAfterErr 保存退货后的毛利看板与失败原因。
	summaryAfter, summaryAfterErr := set.SummarizeProfits(ctx, user.ID)
	if summaryAfterErr != nil {
		t.Fatalf("退货后毛利看板: %v", summaryAfterErr)
	}
	// 已退货的成交不代表正常毛利，必须整笔排除；实际损失 1500 全部计入且不与退货损耗预期值叠加。
	if summaryAfter.Totals.SaleCount != 0 || summaryAfter.Totals.GrossCents != 0 ||
		summaryAfter.Totals.EstimatedNetCents != 0 || summaryAfter.Totals.ActualLossCents != 1500 ||
		summaryAfter.Totals.ActualNetCents != -1500 {
		t.Fatalf("退货后毛利口径不符: %+v", summaryAfter.Totals)
	}
	// 退货损失按采购单归属：批次行仍必须存在且成本可读。
	if len(summaryAfter.ByPurchase) != 1 || summaryAfter.ByPurchase[0].PurchaseID != purchase.ID ||
		summaryAfter.ByPurchase[0].Totals.ActualLossCents != 1500 {
		t.Fatalf("退货损失必须按采购单归属: %+v", summaryAfter.ByPurchase)
	}

	// pressures、pressuresErr 保存压货提醒与失败原因；本采购单已售且上架时间为 0，一律不提醒。
	pressures, pressuresErr := set.ListPressures(ctx, user.ID)
	if pressuresErr != nil || pressures == nil || len(pressures) != 0 {
		t.Fatalf("已售且未上架的采购单不得提醒压货: %+v err=%v", pressures, pressuresErr)
	}

	// liquidity、liquidityErr 保存类目流动性参照与失败原因；上架时间为 0 的行必须排除，返回零值。
	liquidity, liquidityErr := set.LiquidityStatsByCategory(ctx, user.ID, "数码")
	if liquidityErr != nil || liquidity.SoldCount != 0 || liquidity.MedianDaysToSell != 0 {
		t.Fatalf("上架时间缺失的成交不得纳入流动性: %+v err=%v", liquidity, liquidityErr)
	}

	if clientCalls != 0 {
		t.Fatalf("第四批全程不得发起平台请求: calls=%d", clientCalls)
	}
}

// TestBuildResaleServiceFourthBatchIsolatesUsers 验证第四批三个服务按用户隔离：
// 别人的采购单读不到候选、登记不了成交、列不出退货，看板也看不到别人的成交与损失。
func TestBuildResaleServiceFourthBatchIsolatesUsers(t *testing.T) {
	// store、deps、itemDeps、cleanup 分别是临时库仓储入口、转卖适配器工厂、商品适配器工厂与清理函数。
	store, deps, itemDeps, cleanup := newResaleCompositionFixture(t)
	defer cleanup()
	// ctx 是所有用例共用的上下文。
	ctx := context.Background()
	// _, ownerCreateErr 保存创建归属用户的失败原因。
	if _, ownerCreateErr := store.Users.Create(ctx, "resale-iso-owner", "resale-iso-owner@example.test", "pw"); ownerCreateErr != nil {
		t.Fatalf("创建归属用户: %v", ownerCreateErr)
	}
	// _, otherCreateErr 保存创建他人用户的失败原因。
	if _, otherCreateErr := store.Users.Create(ctx, "resale-iso-other", "resale-iso-other@example.test", "pw"); otherCreateErr != nil {
		t.Fatalf("创建他人用户: %v", otherCreateErr)
	}
	// owner、ownerErr 分别是归属用户与读取失败原因。
	owner, ownerErr := store.Users.GetByUsername(ctx, "resale-iso-owner")
	if ownerErr != nil || owner == nil {
		t.Fatalf("读取归属用户: %v", ownerErr)
	}
	// other、otherErr 分别是他人用户与读取失败原因。
	other, otherErr := store.Users.GetByUsername(ctx, "resale-iso-other")
	if otherErr != nil || other == nil {
		t.Fatalf("读取他人用户: %v", otherErr)
	}
	// clientCalls 记录平台客户端工厂被调用的次数；本用例全程不得发起任何平台请求。
	clientCalls := 0
	// set、buildErr 是转卖服务集合及其构造错误。
	set, buildErr := buildResaleService(Dependencies{
		ResaleDependencies: deps,
		ItemDependencies:   itemDeps,
		MTopClient: func() adapter.MTOPClient {
			clientCalls++
			return nil
		},
	}, nil, nil)
	if buildErr != nil {
		t.Fatalf("buildResaleService: %v", buildErr)
	}

	// cookieErr 保存创建上架账号的失败原因。
	if cookieErr := store.Cookies.CreateOwned(ctx, "acc-iso", "cv=acc-iso", owner.ID); cookieErr != nil {
		t.Fatalf("创建账号: %v", cookieErr)
	}
	// purchase、purchaseErr 保存归属用户的采购单与失败原因。
	purchase, purchaseErr := set.CreatePurchase(ctx, resaleapp.Purchase{
		UserID: owner.ID, Title: "二手手机", Category: "数码", BuyPriceCents: 80000,
	})
	if purchaseErr != nil {
		t.Fatalf("创建采购单: %v", purchaseErr)
	}
	// _, listedErr 保存改为已上架的失败原因。
	if _, listedErr := set.UpdatePurchase(ctx, resaleapp.Purchase{
		ID: purchase.ID, UserID: owner.ID, Title: purchase.Title, Category: purchase.Category,
		BuyPriceCents: purchase.BuyPriceCents, Status: "listed",
		ListedCookieID: "acc-iso", ListedItemID: "item-iso",
	}); listedErr != nil {
		t.Fatalf("采购单改为已上架: %v", listedErr)
	}
	// _, seedErr 保存写入订单事实的失败原因。
	if _, seedErr := store.DB.ExecContext(ctx,
		`INSERT INTO orders (order_id, cookie_id, item_id, buyer_id, amount, quantity, order_status, paid_at, created_at)
		 VALUES (?,?,?,?,?,?,?,?,?)`,
		"order-iso", "acc-iso", "item-iso", "buyer-iso", "¥900.00", "1", "2",
		"2026-02-01 00:00:00", "2026-02-01 00:00:00"); seedErr != nil {
		t.Fatalf("写入订单: %v", seedErr)
	}

	// _, candidatesErr 保存他人读取候选的失败原因；别人的采购单必须读不到，不得泄漏订单事实。
	if _, candidatesErr := set.ListSaleCandidates(ctx, other.ID, purchase.ID); !errors.Is(candidatesErr, resaleapp.ErrPurchaseNotFound) {
		t.Fatalf("他人不得读取候选订单: %v", candidatesErr)
	}
	// _, registerErr 保存他人登记成交的失败原因；归属校验必须发生在写事务之前。
	if _, registerErr := set.RegisterSale(ctx, other.ID, purchase.ID, resaleapp.Sale{OrderID: "order-iso"}); !errors.Is(registerErr, resaleapp.ErrPurchaseNotFound) {
		t.Fatalf("他人不得登记成交: %v", registerErr)
	}
	// _, returnsErr 保存他人列出退货的失败原因。
	if _, returnsErr := set.ListReturns(ctx, other.ID, purchase.ID); !errors.Is(returnsErr, resaleapp.ErrPurchaseNotFound) {
		t.Fatalf("他人不得列出退货记录: %v", returnsErr)
	}
	// otherSales、otherSalesErr 保存他人名下的销售单与失败原因；必须是空切片而不是 nil。
	otherSales, otherSalesErr := set.ListSales(ctx, other.ID)
	if otherSalesErr != nil || otherSales == nil || len(otherSales) != 0 {
		t.Fatalf("他人名下不得有销售单: %+v err=%v", otherSales, otherSalesErr)
	}
	// otherSummary、otherSummaryErr 保存他人的毛利看板与失败原因；不得看到归属用户的任何成交。
	otherSummary, otherSummaryErr := set.SummarizeProfits(ctx, other.ID)
	if otherSummaryErr != nil || otherSummary.Totals.SaleCount != 0 || len(otherSummary.ByPurchase) != 0 {
		t.Fatalf("他人看板不得看到归属用户的成交: %+v err=%v", otherSummary, otherSummaryErr)
	}

	// sale、saleErr 保存归属用户登记成功的销售单与失败原因。
	sale, saleErr := set.RegisterSale(ctx, owner.ID, purchase.ID, resaleapp.Sale{OrderID: "order-iso"})
	if saleErr != nil || sale.ID <= 0 {
		t.Fatalf("归属用户必须能登记成交: %+v err=%v", sale, saleErr)
	}
	// _, otherReturnErr 保存他人对归属用户销售单登记退货的失败原因。
	if _, otherReturnErr := set.AddReturn(ctx, other.ID, purchase.ID, resaleapp.Return{
		SaleID: sale.ID, Kind: "sell_return", Responsibility: "seller", ActualLossCents: 100,
	}); !errors.Is(otherReturnErr, resaleapp.ErrPurchaseNotFound) {
		t.Fatalf("他人不得对归属用户的销售单登记退货: %v", otherReturnErr)
	}
	// ownerSales、ownerSalesErr 保存归属用户名下的销售单与失败原因；被拒绝的他人操作不得留下任何痕迹。
	ownerSales, ownerSalesErr := set.ListSales(ctx, owner.ID)
	if ownerSalesErr != nil || len(ownerSales) != 1 || ownerSales[0].Returned {
		t.Fatalf("被拒绝的他人操作不得污染归属用户数据: %+v err=%v", ownerSales, ownerSalesErr)
	}

	if clientCalls != 0 {
		t.Fatalf("本用例全程不得发起平台请求: calls=%d", clientCalls)
	}
}

// TestBuildResaleServicePressuresListedPurchase 验证压货提醒的完整链路：
// 已上架未售且上架时间非 0 的采购单按压货天数降序给出建议价，建议价不得跌破冻结底价；
// 阈值设为 0 时整体关闭提醒并返回空列表。
func TestBuildResaleServicePressuresListedPurchase(t *testing.T) {
	// store、deps、itemDeps、cleanup 分别是临时库仓储入口、转卖适配器工厂、商品适配器工厂与清理函数。
	store, deps, itemDeps, cleanup := newResaleCompositionFixture(t)
	defer cleanup()
	// ctx 是所有用例共用的上下文。
	ctx := context.Background()
	// _, createErr 保存创建归属用户的失败原因。
	if _, createErr := store.Users.Create(ctx, "resale-pressure", "resale-pressure@example.test", "pw"); createErr != nil {
		t.Fatalf("创建用户: %v", createErr)
	}
	// user、userErr 是刚创建的用户与读取失败原因。
	user, userErr := store.Users.GetByUsername(ctx, "resale-pressure")
	if userErr != nil || user == nil {
		t.Fatalf("读取用户: %v", userErr)
	}
	// clientCalls 记录平台客户端工厂被调用的次数；压货提醒只读本地事实，不得发起平台请求。
	clientCalls := 0
	// set、buildErr 是转卖服务集合及其构造错误。
	set, buildErr := buildResaleService(Dependencies{
		ResaleDependencies: deps,
		ItemDependencies:   itemDeps,
		MTopClient: func() adapter.MTOPClient {
			clientCalls++
			return nil
		},
	}, nil, nil)
	if buildErr != nil {
		t.Fatalf("buildResaleService: %v", buildErr)
	}

	// nowUnix 是本用例的「当前时间」基准；上架时间按天数回推，让压货天数稳定可断言。
	nowUnix := time.Now().Unix()
	// pressureDays 是压货阈值（天）；上架时间超过它才会提醒。
	const pressureDays = 7
	// _, settingsErr 保存成本参数的失败原因。
	if _, settingsErr := set.SaveCostSettings(ctx, resaleapp.CostSettings{
		UserID: user.ID, PlatformFeeBps: 100, ReturnLossBps: 200, PressureDays: pressureDays,
	}); settingsErr != nil {
		t.Fatalf("保存成本参数: %v", settingsErr)
	}

	// staleListedAt 是压货 20 天的上架时间（Unix 秒）。
	staleListedAt := nowUnix - 20*86400
	// freshListedAt 是压货 3 天的上架时间（Unix 秒）；未超阈值，不得出现在提醒列表里。
	freshListedAt := nowUnix - 3*86400
	// staleID、freshID 分别是两张采购单的主键；上架时间只能由发布回写，因此用适配器直接落库。
	staleID, staleErr := deps.NewResaleRepository().Create(ctx, resaleapp.Purchase{
		UserID: user.ID, Title: "压货显示器", Category: "数码",
		BuyPriceCents: 10000, BuyShippingCents: 500, ExpectedPriceCents: 18000, FloorPriceCents: 12000,
		Status: "listed", ListedCookieID: "acc-pressure", ListedItemID: "item-stale",
		ListedAtUnix: staleListedAt, BoughtAtUnix: staleListedAt - 86400,
	})
	if staleErr != nil || staleID <= 0 {
		t.Fatalf("写入压货采购单: id=%d err=%v", staleID, staleErr)
	}
	// freshID 是未超阈值的采购单主键；它不得出现在提醒列表里。
	freshID, freshErr := deps.NewResaleRepository().Create(ctx, resaleapp.Purchase{
		UserID: user.ID, Title: "新上架耳机", Category: "数码",
		BuyPriceCents: 3000, ExpectedPriceCents: 6000, FloorPriceCents: 3500,
		Status: "listed", ListedCookieID: "acc-pressure", ListedItemID: "item-fresh",
		ListedAtUnix: freshListedAt, BoughtAtUnix: freshListedAt - 86400,
	})
	if freshErr != nil || freshID <= 0 {
		t.Fatalf("写入新上架采购单: id=%d err=%v", freshID, freshErr)
	}

	// pressures、pressuresErr 保存压货提醒与失败原因。
	pressures, pressuresErr := set.ListPressures(ctx, user.ID)
	if pressuresErr != nil || len(pressures) != 1 {
		t.Fatalf("只有超阈值的采购单需要提醒: %+v err=%v", pressures, pressuresErr)
	}
	// pressure 是唯一一条提醒；建议价不得跌破冻结底价，也不得超过预期售价。
	pressure := pressures[0]
	if pressure.PurchaseID != staleID || pressure.ListedAtUnix != staleListedAt ||
		pressure.Advice.ThresholdDays != pressureDays {
		t.Fatalf("提醒必须指向超阈值采购单并带上架事实: %+v", pressure)
	}
	if pressure.Advice.PressureDays < pressureDays || pressure.Advice.OverDays <= 0 {
		t.Fatalf("压货天数必须超过阈值: %+v", pressure.Advice)
	}
	if pressure.Advice.SuggestedPriceCents < pressure.Advice.FloorPriceCents ||
		pressure.Advice.SuggestedPriceCents > pressure.Advice.ExpectedPriceCents {
		t.Fatalf("建议价必须落在冻结底价与预期售价之间: %+v", pressure.Advice)
	}
	if pressure.Advice.ActualDropCents != pressure.Advice.ExpectedPriceCents-pressure.Advice.SuggestedPriceCents {
		t.Fatalf("下探幅度必须等于预期售价减建议价: %+v", pressure.Advice)
	}
	if pressure.Advice.Reason == "" {
		t.Fatalf("提醒必须带可展示说明: %+v", pressure.Advice)
	}

	// _, disabledErr 保存关闭提醒的失败原因；阈值设为 0 表示使用者关闭提醒。
	if _, disabledErr := set.SaveCostSettings(ctx, resaleapp.CostSettings{
		UserID: user.ID, PlatformFeeBps: 100, ReturnLossBps: 200, PressureDays: 0,
	}); disabledErr != nil {
		t.Fatalf("关闭压货提醒: %v", disabledErr)
	}
	// disabled、disabledErr2 保存关闭后的提醒列表与失败原因；必须返回空列表而不是错误。
	disabled, disabledListErr := set.ListPressures(ctx, user.ID)
	if disabledListErr != nil || disabled == nil || len(disabled) != 0 {
		t.Fatalf("阈值为 0 时必须整体关闭提醒并返回空列表: %+v err=%v", disabled, disabledListErr)
	}

	if clientCalls != 0 {
		t.Fatalf("压货提醒不得发起平台请求: calls=%d", clientCalls)
	}
}

// TestBuildResaleServiceLiquidityFromSoldPurchases 验证类目流动性来自已售采购单的「上架到售出」天数：
// 当天成交必须算 1 天（不得被误判为流动性未知），已退货与上架时间缺失的成交一律排除。
func TestBuildResaleServiceLiquidityFromSoldPurchases(t *testing.T) {
	// store、deps、itemDeps、cleanup 分别是临时库仓储入口、转卖适配器工厂、商品适配器工厂与清理函数。
	store, deps, itemDeps, cleanup := newResaleCompositionFixture(t)
	defer cleanup()
	// ctx 是所有用例共用的上下文。
	ctx := context.Background()
	// _, createErr 保存创建归属用户的失败原因。
	if _, createErr := store.Users.Create(ctx, "resale-liquidity", "resale-liquidity@example.test", "pw"); createErr != nil {
		t.Fatalf("创建用户: %v", createErr)
	}
	// user、userErr 是刚创建的用户与读取失败原因。
	user, userErr := store.Users.GetByUsername(ctx, "resale-liquidity")
	if userErr != nil || user == nil {
		t.Fatalf("读取用户: %v", userErr)
	}
	// clientCalls 记录平台客户端工厂被调用的次数；流动性只读本地成交事实，不得发起平台请求。
	clientCalls := 0
	// set、buildErr 是转卖服务集合及其构造错误。
	set, buildErr := buildResaleService(Dependencies{
		ResaleDependencies: deps,
		ItemDependencies:   itemDeps,
		MTopClient: func() adapter.MTOPClient {
			clientCalls++
			return nil
		},
	}, nil, nil)
	if buildErr != nil {
		t.Fatalf("buildResaleService: %v", buildErr)
	}

	// listedAt 是本用例的基准上架时间（Unix 秒）；成交时间按秒差回推，让中位数稳定可断言。
	listedAt := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC).Unix()
	// repository 是采购台账适配器；上架时间只能由发布回写，因此用适配器直接落库。
	repository := deps.NewResaleRepository()
	// sameDayID 是当天秒成交的采购单主键；它必须让中位数至少为 1 天。
	sameDayID, sameDayErr := repository.Create(ctx, resaleapp.Purchase{
		UserID: user.ID, Title: "当天成交的相机", Category: "数码",
		BuyPriceCents: 20000, ExpectedPriceCents: 26000, FloorPriceCents: 21000,
		Status: "listed", ListedCookieID: "acc-liq", ListedItemID: "item-sameday",
		ListedAtUnix: listedAt, BoughtAtUnix: listedAt - 86400,
	})
	if sameDayErr != nil || sameDayID <= 0 {
		t.Fatalf("写入当天成交采购单: id=%d err=%v", sameDayID, sameDayErr)
	}
	// returnedID 是已退货成交的采购单主键；退货成交不代表正常周转，必须排除。
	returnedID, returnedCreateErr := repository.Create(ctx, resaleapp.Purchase{
		UserID: user.ID, Title: "已退货的平板", Category: "数码",
		BuyPriceCents: 30000, ExpectedPriceCents: 38000, FloorPriceCents: 31000,
		Status: "listed", ListedCookieID: "acc-liq", ListedItemID: "item-returned",
		ListedAtUnix: listedAt, BoughtAtUnix: listedAt - 86400,
	})
	if returnedCreateErr != nil || returnedID <= 0 {
		t.Fatalf("写入已退货采购单: id=%d err=%v", returnedID, returnedCreateErr)
	}
	// unlistedID 是上架时间为 0 的历史采购单主键；上架时间缺失则天数不可信，必须排除。
	unlistedID, unlistedErr := repository.Create(ctx, resaleapp.Purchase{
		UserID: user.ID, Title: "迁移前上架的路由器", Category: "数码",
		BuyPriceCents: 5000, ExpectedPriceCents: 8000, FloorPriceCents: 5500,
		Status: "listed", ListedCookieID: "acc-liq", ListedItemID: "item-unlisted",
	})
	if unlistedErr != nil || unlistedID <= 0 {
		t.Fatalf("写入无上架时间采购单: id=%d err=%v", unlistedID, unlistedErr)
	}

	// _, soldErr 保存把当天成交采购单改为已售的失败原因；流动性只看已上架到已售的成交。
	if _, soldErr := set.UpdatePurchase(ctx, resaleapp.Purchase{
		ID: sameDayID, UserID: user.ID, Title: "当天成交的相机", Category: "数码",
		BuyPriceCents: 20000, ExpectedPriceCents: 26000, Status: "sold",
		ListedCookieID: "acc-liq", ListedItemID: "item-sameday",
	}); soldErr != nil {
		t.Fatalf("当天成交采购单改为已售: %v", soldErr)
	}
	// _, returnedSoldErr 保存把已退货采购单改为已售的失败原因。
	if _, returnedSoldErr := set.UpdatePurchase(ctx, resaleapp.Purchase{
		ID: returnedID, UserID: user.ID, Title: "已退货的平板", Category: "数码",
		BuyPriceCents: 30000, ExpectedPriceCents: 38000, Status: "sold",
		ListedCookieID: "acc-liq", ListedItemID: "item-returned",
	}); returnedSoldErr != nil {
		t.Fatalf("已退货采购单改为已售: %v", returnedSoldErr)
	}
	// _, unlistedSoldErr 保存把无上架时间采购单改为已售的失败原因。
	if _, unlistedSoldErr := set.UpdatePurchase(ctx, resaleapp.Purchase{
		ID: unlistedID, UserID: user.ID, Title: "迁移前上架的路由器", Category: "数码",
		BuyPriceCents: 5000, ExpectedPriceCents: 8000, Status: "sold",
		ListedCookieID: "acc-liq", ListedItemID: "item-unlisted",
	}); unlistedSoldErr != nil {
		t.Fatalf("无上架时间采购单改为已售: %v", unlistedSoldErr)
	}

	// sales、salesErr 保存该用户名下的销售单与失败原因。
	sales, salesErr := set.ListSales(ctx, user.ID)
	if salesErr != nil || len(sales) != 0 {
		t.Fatalf("尚未登记成交时销售单必须为空: %+v err=%v", sales, salesErr)
	}

	// _, seedSaleErr 保存写入当天成交销售单的失败原因；成交时间与上架时间同日（秒差为 3600）。
	// 本用例不走登记流程，直接落库以精确控制成交时间与退货标记。
	if _, seedSaleErr := writeResaleCompositionSale(ctx, store, resaleapp.Sale{
		UserID: user.ID, PurchaseID: sameDayID, OrderID: "order-liq-sameday",
		CookieID: "acc-liq", ItemID: "item-sameday", AmountCents: 26000, Quantity: "1",
		OrderStatus: "completed", SoldAtUnix: listedAt + 3600,
	}); seedSaleErr != nil {
		t.Fatalf("写入当天成交销售单: %v", seedSaleErr)
	}
	// _, seedReturnedErr 保存写入已退货销售单的失败原因；该行必须被流动性排除。
	if _, seedReturnedErr := writeResaleCompositionSale(ctx, store, resaleapp.Sale{
		UserID: user.ID, PurchaseID: returnedID, OrderID: "order-liq-returned",
		CookieID: "acc-liq", ItemID: "item-returned", AmountCents: 38000, Quantity: "1",
		OrderStatus: "completed", Returned: true, SoldAtUnix: listedAt + 30*86400,
	}); seedReturnedErr != nil {
		t.Fatalf("写入已退货销售单: %v", seedReturnedErr)
	}
	// _, seedUnlistedErr 保存写入无上架时间销售单的失败原因；该行天数不可信，必须被排除。
	if _, seedUnlistedErr := writeResaleCompositionSale(ctx, store, resaleapp.Sale{
		UserID: user.ID, PurchaseID: unlistedID, OrderID: "order-liq-unlisted",
		CookieID: "acc-liq", ItemID: "item-unlisted", AmountCents: 8000, Quantity: "1",
		OrderStatus: "completed", SoldAtUnix: listedAt + 60*86400,
	}); seedUnlistedErr != nil {
		t.Fatalf("写入无上架时间销售单: %v", seedUnlistedErr)
	}
	// stats、statsErr 保存「数码」类目的流动性参照与失败原因。
	stats, statsErr := set.LiquidityStatsByCategory(ctx, user.ID, "数码")
	if statsErr != nil {
		t.Fatalf("读取流动性: %v", statsErr)
	}
	// 只剩当天成交一条有效明细：已退货与无上架时间的成交必须被排除。
	if stats.SoldCount != 1 {
		t.Fatalf("已退货与无上架时间的成交必须排除: %+v", stats)
	}
	// 当天成交（不足一天）必须算作 1 天：直接传 0 会被第四层判为流动性未知。
	if stats.MedianDaysToSell != 1 {
		t.Fatalf("当天成交必须算作 1 天: %+v", stats)
	}

	// blankStats、blankStatsErr 保存空类目的流动性参照与失败原因；无法证明归属，不得纳入任何类目。
	blankStats, blankStatsErr := set.LiquidityStatsByCategory(ctx, user.ID, "")
	if blankStatsErr != nil || blankStats.SoldCount != 0 || blankStats.MedianDaysToSell != 0 {
		t.Fatalf("空类目必须返回零值: %+v err=%v", blankStats, blankStatsErr)
	}
	// otherStats、otherStatsErr 保存不存在类目的流动性参照与失败原因；必须返回零值而不是错误。
	otherStats, otherStatsErr := set.LiquidityStatsByCategory(ctx, user.ID, "家电")
	if otherStatsErr != nil || otherStats.SoldCount != 0 || otherStats.MedianDaysToSell != 0 {
		t.Fatalf("无同类成交必须返回零值: %+v err=%v", otherStats, otherStatsErr)
	}

	if clientCalls != 0 {
		t.Fatalf("流动性不得发起平台请求: calls=%d", clientCalls)
	}
}

// candidateByIDFrom 按订单标识从候选列表里取出单条候选；找不到时返回零值，由调用方断言字段时自行发现。
// candidates 是候选列表；orderID 是要取的订单标识；返回值是该订单的候选事实。
func candidateByIDFrom(candidates []resaleapp.SaleCandidate, orderID string) resaleapp.SaleCandidate {
	// candidate 是当前遍历的候选订单。
	for _, candidate := range candidates {
		if candidate.OrderID == orderID {
			return candidate
		}
	}
	return resaleapp.SaleCandidate{}
}

// writeResaleCompositionSale 直接写入一条销售单事实并返回主键。
// 登记成交走的是「订单必须存在于本地 orders 表」的前置校验；本辅助只用于需要精确控制
// 成交时间、上架时间与退货标记的流动性用例，因此直接落库，不经过订单表。
// ctx 是写入使用的上下文；sale 是待落库的销售单事实，创建与更新时间由调用方保证为非零。
func writeResaleCompositionSale(ctx context.Context, store *db.Store, sale resaleapp.Sale) (int64, error) {
	// normalized 是补全创建与更新时间的销售单副本；这两个时间只用于展示，不参与流动性计算。
	normalized := sale
	if normalized.CreatedAtUnix == 0 {
		normalized.CreatedAtUnix = normalized.SoldAtUnix
	}
	if normalized.UpdatedAtUnix == 0 {
		normalized.UpdatedAtUnix = normalized.SoldAtUnix
	}
	// returnedInt 是退货标记的整数形态；SQLite 布尔列用 0/1 表示。
	returnedInt := 0
	if normalized.Returned {
		returnedInt = 1
	}
	// id、execErr 保存新销售单主键与写入错误。
	id, execErr := store.DB.ExecContext(ctx,
		`INSERT INTO resale_sales (user_id, purchase_id, order_id, cookie_id, item_id, amount_cents, quantity,
		 order_status, returned, sold_at_unix, created_at_unix, updated_at_unix)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		normalized.UserID, normalized.PurchaseID, normalized.OrderID, normalized.CookieID, normalized.ItemID,
		normalized.AmountCents, normalized.Quantity, normalized.OrderStatus, returnedInt,
		normalized.SoldAtUnix, normalized.CreatedAtUnix, normalized.UpdatedAtUnix)
	if execErr != nil {
		return 0, execErr
	}
	// lastID、lastErr 保存 SQLite 自增主键与读取失败原因。
	lastID, lastErr := id.LastInsertId()
	if lastErr != nil {
		return 0, lastErr
	}
	return lastID, nil
}
