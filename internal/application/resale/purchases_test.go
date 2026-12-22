package resale

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// ledgerFixture 聚合采购台账服务测试所需的内存依赖。
type ledgerFixture struct {
	// service 是待测服务，now 已替换为确定性时钟。
	service *Service
	// purchases 是内存采购单仓储。
	purchases *fakePurchaseRepository
	// costs 是内存成本参数仓储。
	costs *fakeCostSettingsRepository
}

// fixedNowUnix 是测试使用的确定性当前时间（Unix 秒）。
const fixedNowUnix = int64(1_800_000_000)

// newLedgerFixture 构造夹具，并预置用户 1 的成本参数。
func newLedgerFixture(t *testing.T) ledgerFixture {
	t.Helper()
	// purchases、costs 是两个内存仓储替身。
	purchases, costs := newFakePurchaseRepository(), newFakeCostSettingsRepository()
	costs.settings[1] = CostSettings{UserID: 1, PlatformFeeBps: 500, ReturnLossBps: 300, DefaultSellShippingCents: 800, DefaultTargetProfitCents: 2000}
	// service、err 保存 NewService 的返回结果与失败原因。
	service, err := NewService(purchases, costs)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	// now 固定为 fixedNowUnix，让创建与更新时间可断言。
	service.now = func() int64 { return fixedNowUnix }
	return ledgerFixture{service: service, purchases: purchases, costs: costs}
}

// validPurchase 返回一条可通过校验的采购单输入（买入价 10000 分，运费与毛利沿用默认）。
func validPurchase() Purchase {
	return Purchase{
		UserID: 1, SourceItemID: " src-item ", SourceURL: " https://example.test/item ", Title: "  二手显示器  ",
		Category: "  数码  ", ConditionNote: "  屏幕无划痕  ", Accessories: "  原装线  ",
		BuyPriceCents: 10000, BuyShippingCents: 500,
	}
}

// TestNewServiceRejectsNilPorts 验证必需端口缺失时构造失败，避免半构造对象被使用。
func TestNewServiceRejectsNilPorts(t *testing.T) {
	// cases 是「采购单端口、成本端口」两种缺失组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// purchases 是待传入的采购单端口。
		purchases PurchaseRepository
		// costs 是待传入的成本参数端口。
		costs CostSettingsRepository
	}{
		{name: "缺少采购单端口", purchases: nil, costs: newFakeCostSettingsRepository()},
		{name: "缺少成本参数端口", purchases: newFakePurchaseRepository(), costs: nil},
	}
	// testCase 是当前遍历的端口缺失组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// service、err 保存 NewService 的返回结果与失败原因。
			service, err := NewService(testCase.purchases, testCase.costs)
			if err == nil || service != nil {
				t.Fatalf("端口缺失必须失败，got service=%v err=%v", service, err)
			}
		})
	}
}

// TestCreatePurchaseNormalizesAndFreezesFloor 验证文本 trim、默认运费与毛利回落、底价冻结与时间戳写入。
func TestCreatePurchaseNormalizesAndFreezesFloor(t *testing.T) {
	// f 保存夹具，ctx 是测试上下文。
	f, ctx := newLedgerFixture(t), context.Background()
	// created、err 保存创建结果与失败原因。
	created, err := f.service.CreatePurchase(ctx, validPurchase())
	if err != nil {
		t.Fatalf("CreatePurchase: %v", err)
	}
	if created.ID == 0 {
		t.Fatal("创建后必须返回主键")
	}
	if created.Title != "二手显示器" || created.Category != "数码" || created.SourceItemID != "src-item" ||
		created.SourceURL != "https://example.test/item" || created.ConditionNote != "屏幕无划痕" || created.Accessories != "原装线" {
		t.Fatalf("文本未去除首尾空白: %+v", created)
	}
	if created.Status != "pending_inspect" {
		t.Fatalf("缺省状态应为 pending_inspect，got %q", created.Status)
	}
	// 固定成本 = 10000 + 500 + 800（默认卖出运费） + 2000（默认目标毛利） = 13300；费率之和 800 bps，底价 = 13300 ÷ 0.92 = 14456.52 → 14457。
	if created.FloorPriceCents != 14457 {
		t.Fatalf("冻结底价=%d want 14457", created.FloorPriceCents)
	}
	if created.SellShippingCents != 0 || created.TargetProfitCents != 0 {
		t.Fatalf("单条未覆盖时必须保留 0（沿用默认），got 运费=%d 毛利=%d", created.SellShippingCents, created.TargetProfitCents)
	}
	if created.CreatedAtUnix != fixedNowUnix || created.UpdatedAtUnix != fixedNowUnix {
		t.Fatalf("时间戳未按当前时钟写入: created=%d updated=%d", created.CreatedAtUnix, created.UpdatedAtUnix)
	}
}

// TestCreatePurchaseUsesPerPurchaseOverrides 验证单条覆盖卖出运费与目标毛利时不回落默认值。
func TestCreatePurchaseUsesPerPurchaseOverrides(t *testing.T) {
	// f 保存夹具，ctx 是测试上下文。
	f, ctx := newLedgerFixture(t), context.Background()
	// input 在合法输入基础上覆盖卖出运费与目标毛利。
	input := validPurchase()
	input.SellShippingCents, input.TargetProfitCents = 1500, 5000
	// created、err 保存创建结果与失败原因。
	created, err := f.service.CreatePurchase(ctx, input)
	if err != nil {
		t.Fatalf("CreatePurchase: %v", err)
	}
	// 固定成本 = 10000 + 500 + 1500 + 5000 = 17000；底价 = 17000 ÷ 0.92 = 18478.26 → 18479。
	if created.FloorPriceCents != 18479 {
		t.Fatalf("覆盖后底价=%d want 18479", created.FloorPriceCents)
	}
	if created.SellShippingCents != 1500 || created.TargetProfitCents != 5000 {
		t.Fatalf("单条覆盖值未保留: 运费=%d 毛利=%d", created.SellShippingCents, created.TargetProfitCents)
	}
}

// TestCreatePurchaseFreezesFloorIgnoringCallerValue 验证调用方传入的底价被服务覆盖，不能绕过成本线。
func TestCreatePurchaseFreezesFloorIgnoringCallerValue(t *testing.T) {
	// f 保存夹具，ctx 是测试上下文。
	f, ctx := newLedgerFixture(t), context.Background()
	// input 故意带一个偏低的底价，验证服务不会采信。
	input := validPurchase()
	input.FloorPriceCents = 1
	// created、err 保存创建结果与失败原因。
	created, err := f.service.CreatePurchase(ctx, input)
	if err != nil {
		t.Fatalf("CreatePurchase: %v", err)
	}
	if created.FloorPriceCents != 14457 {
		t.Fatalf("底价必须由服务冻结，got %d want 14457", created.FloorPriceCents)
	}
}

// TestCreatePurchaseValidation 验证各字段校验分支都会拒绝并且不写库。
func TestCreatePurchaseValidation(t *testing.T) {
	// cases 是「名称、输入改写、期望提示片段」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// mutate 是对合法输入的改写。
		mutate func(*Purchase)
		// wantMessage 是期望的错误提示片段。
		wantMessage string
	}{
		{name: "标题为空", mutate: func(p *Purchase) { p.Title = "   " }, wantMessage: "商品标题必填"},
		{name: "标题超长", mutate: func(p *Purchase) { p.Title = strings.Repeat("字", maxTitleRunes+1) }, wantMessage: "商品标题不超过"},
		{name: "类目超长", mutate: func(p *Purchase) { p.Category = strings.Repeat("字", maxCategoryRunes+1) }, wantMessage: "类目不超过"},
		{name: "原商品标识超长", mutate: func(p *Purchase) { p.SourceItemID = strings.Repeat("a", maxSourceItemIDRunes+1) }, wantMessage: "原商品标识不超过"},
		{name: "原商品链接超长", mutate: func(p *Purchase) { p.SourceURL = strings.Repeat("a", maxSourceURLRunes+1) }, wantMessage: "原商品链接不超过"},
		{name: "成色备注超长", mutate: func(p *Purchase) { p.ConditionNote = strings.Repeat("字", maxNoteRunes+1) }, wantMessage: "成色备注不超过"},
		{name: "配件清单超长", mutate: func(p *Purchase) { p.Accessories = strings.Repeat("字", maxNoteRunes+1) }, wantMessage: "配件清单不超过"},
		{name: "上架账号超长", mutate: func(p *Purchase) { p.ListedCookieID = strings.Repeat("a", maxListedIDRunes+1) }, wantMessage: "上架账号标识不超过"},
		{name: "上架商品超长", mutate: func(p *Purchase) { p.ListedItemID = strings.Repeat("a", maxListedIDRunes+1) }, wantMessage: "上架商品标识不超过"},
		{name: "买入价为负", mutate: func(p *Purchase) { p.BuyPriceCents = -1 }, wantMessage: "金额不能为负数"},
		{name: "买入运费为负", mutate: func(p *Purchase) { p.BuyShippingCents = -1 }, wantMessage: "金额不能为负数"},
		{name: "卖出运费为负", mutate: func(p *Purchase) { p.SellShippingCents = -1 }, wantMessage: "金额不能为负数"},
		{name: "目标毛利为负", mutate: func(p *Purchase) { p.TargetProfitCents = -1 }, wantMessage: "金额不能为负数"},
		{name: "预期售价为负", mutate: func(p *Purchase) { p.ExpectedPriceCents = -1 }, wantMessage: "金额不能为负数"},
		{name: "买入时间为负", mutate: func(p *Purchase) { p.BoughtAtUnix = -1 }, wantMessage: "买入时间不能为负数"},
		{name: "状态非法", mutate: func(p *Purchase) { p.Status = "unknown" }, wantMessage: "采购单状态无效"},
	}
	// testCase 是当前遍历的校验分支。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// f 保存本子测试独占的夹具，避免共享写库状态。
			f := newLedgerFixture(t)
			// input 是套用改写后的输入。
			input := validPurchase()
			testCase.mutate(&input)
			// created、err 保存创建结果与失败原因。
			created, err := f.service.CreatePurchase(context.Background(), input)
			if err == nil {
				t.Fatalf("应拒绝，got %+v", created)
			}
			// validation 保存错误的具体类型断言结果。
			var validation *ValidationError
			if !errors.As(err, &validation) || !strings.Contains(err.Error(), testCase.wantMessage) {
				t.Fatalf("错误类型或提示不符: err=%v want 片段 %q", err, testCase.wantMessage)
			}
			if f.purchases.createCalls != 0 {
				t.Fatalf("校验失败不应写库，createCalls=%d", f.purchases.createCalls)
			}
		})
	}
}

// TestCreatePurchaseAcceptsAllStatuses 验证六个合法状态都可写入。
func TestCreatePurchaseAcceptsAllStatuses(t *testing.T) {
	// f 保存夹具，ctx 是测试上下文。
	f, ctx := newLedgerFixture(t), context.Background()
	// status 是当前遍历的合法状态。
	for status := range purchaseStatuses {
		// input 是套用当前状态的输入。
		input := validPurchase()
		input.Status = status
		// created、err 保存创建结果与失败原因。
		created, err := f.service.CreatePurchase(ctx, input)
		if err != nil {
			t.Fatalf("状态 %q 应被接受: %v", status, err)
		}
		if created.Status != status {
			t.Fatalf("状态被改写: got %q want %q", created.Status, status)
		}
	}
}

// TestCreatePurchaseRejectsUnreachableCostRates 验证成本参数费率之和达 100% 时拒绝保存采购单。
func TestCreatePurchaseRejectsUnreachableCostRates(t *testing.T) {
	// f 保存夹具。
	f := newLedgerFixture(t)
	f.costs.settings[1] = CostSettings{UserID: 1, PlatformFeeBps: 6000, ReturnLossBps: 4000}
	// created、err 保存创建结果与失败原因。
	created, err := f.service.CreatePurchase(context.Background(), validPurchase())
	if err == nil {
		t.Fatalf("费率无解时应拒绝，got %+v", created)
	}
	if !strings.Contains(err.Error(), "必须小于 100%") {
		t.Fatalf("提示不符: %v", err)
	}
	if f.purchases.createCalls != 0 {
		t.Fatalf("校验失败不应写库，createCalls=%d", f.purchases.createCalls)
	}
}

// TestCreatePurchaseFailsWhenCostSettingsUnreadable 验证成本参数读取失败时不按零费率放行。
func TestCreatePurchaseFailsWhenCostSettingsUnreadable(t *testing.T) {
	// f 保存夹具。
	f := newLedgerFixture(t)
	f.costs.getErr = errCostSettingsReadFailed
	// created、err 保存创建结果与失败原因。
	created, err := f.service.CreatePurchase(context.Background(), validPurchase())
	if !errors.Is(err, errCostSettingsReadFailed) {
		t.Fatalf("应传播读取失败，got %+v err=%v", created, err)
	}
	if f.purchases.createCalls != 0 {
		t.Fatalf("读取失败不应写库，createCalls=%d", f.purchases.createCalls)
	}
}

// TestCreatePurchasePropagatesRepositoryError 验证仓储写入失败时原样传播且不静默成功。
func TestCreatePurchasePropagatesRepositoryError(t *testing.T) {
	// f 保存夹具。
	f := newLedgerFixture(t)
	// writeErr 是模拟的写入故障。
	writeErr := errors.New("模拟写入失败")
	f.purchases.createErr = writeErr
	// created、err 保存创建结果与失败原因。
	created, err := f.service.CreatePurchase(context.Background(), validPurchase())
	if !errors.Is(err, writeErr) || created.ID != 0 {
		t.Fatalf("应传播写入失败，got %+v err=%v", created, err)
	}
}

// TestUpdatePurchaseKeepsCreatedAtAndRecomputesFloor 验证更新保留创建时间、重算底价并刷新更新时间。
func TestUpdatePurchaseKeepsCreatedAtAndRecomputesFloor(t *testing.T) {
	// f 保存夹具，ctx 是测试上下文。
	f, ctx := newLedgerFixture(t), context.Background()
	// created、err 保存创建结果与失败原因。
	created, err := f.service.CreatePurchase(ctx, validPurchase())
	if err != nil {
		t.Fatalf("CreatePurchase: %v", err)
	}
	// update 在已创建记录上抬高买入价并设置上架信息。
	update := created
	update.BuyPriceCents = 12000
	update.Status = "listed"
	update.ListedCookieID, update.ListedItemID = "acc1", "item-1"
	// updated、err 保存更新结果与失败原因。
	updated, err := f.service.UpdatePurchase(ctx, update)
	if err != nil {
		t.Fatalf("UpdatePurchase: %v", err)
	}
	if updated.CreatedAtUnix != created.CreatedAtUnix {
		t.Fatalf("创建时间被改写: got %d want %d", updated.CreatedAtUnix, created.CreatedAtUnix)
	}
	// 固定成本 = 12000 + 500 + 800 + 2000 = 15300；底价 = 15300 ÷ 0.92 = 16630.43 → 16631。
	if updated.FloorPriceCents != 16631 {
		t.Fatalf("更新后底价=%d want 16631", updated.FloorPriceCents)
	}
	if updated.Status != "listed" || updated.ListedCookieID != "acc1" || updated.ListedItemID != "item-1" {
		t.Fatalf("更新字段未落库: %+v", updated)
	}
}

// TestUpdatePurchaseRejectsUnknownRecord 验证更新不存在的采购单返回 ErrPurchaseNotFound 且不写库。
func TestUpdatePurchaseRejectsUnknownRecord(t *testing.T) {
	// f 保存夹具。
	f := newLedgerFixture(t)
	// input 是指向不存在主键的输入。
	input := validPurchase()
	input.ID = 404
	// updated、err 保存更新结果与失败原因。
	updated, err := f.service.UpdatePurchase(context.Background(), input)
	if !errors.Is(err, ErrPurchaseNotFound) || updated.ID != 0 {
		t.Fatalf("应返回 ErrPurchaseNotFound，got %+v err=%v", updated, err)
	}
	if f.purchases.updateCalls != 0 {
		t.Fatalf("记录不存在不应写库，updateCalls=%d", f.purchases.updateCalls)
	}
}

// TestUpdatePurchaseRejectsForeignRecord 验证不能更新其他用户的采购单。
func TestUpdatePurchaseRejectsForeignRecord(t *testing.T) {
	// f 保存夹具，ctx 是测试上下文。
	f, ctx := newLedgerFixture(t), context.Background()
	// created、err 保存创建结果与失败原因。
	created, err := f.service.CreatePurchase(ctx, validPurchase())
	if err != nil {
		t.Fatalf("CreatePurchase: %v", err)
	}
	// foreign 是把归属换成用户 2 的更新输入。
	foreign := created
	foreign.UserID = 2
	// updated、err 保存更新结果与失败原因。
	updated, err := f.service.UpdatePurchase(ctx, foreign)
	if !errors.Is(err, ErrPurchaseNotFound) || updated.ID != 0 {
		t.Fatalf("跨用户更新应返回 ErrPurchaseNotFound，got %+v err=%v", updated, err)
	}
}

// TestUpdatePurchasePropagatesRepositoryError 验证仓储更新失败时原样传播。
func TestUpdatePurchasePropagatesRepositoryError(t *testing.T) {
	// f 保存夹具，ctx 是测试上下文。
	f, ctx := newLedgerFixture(t), context.Background()
	// created、err 保存创建结果与失败原因。
	created, err := f.service.CreatePurchase(ctx, validPurchase())
	if err != nil {
		t.Fatalf("CreatePurchase: %v", err)
	}
	// writeErr 是模拟的写入故障。
	writeErr := errors.New("模拟更新失败")
	f.purchases.updateErr = writeErr
	// updated、err 保存更新结果与失败原因。
	updated, err := f.service.UpdatePurchase(ctx, created)
	if !errors.Is(err, writeErr) || updated.ID != 0 {
		t.Fatalf("应传播写入失败，got %+v err=%v", updated, err)
	}
}

// TestGetAndDeletePurchase 验证按用户隔离的读取与删除，以及不存在时的错误。
func TestGetAndDeletePurchase(t *testing.T) {
	// f 保存夹具，ctx 是测试上下文。
	f, ctx := newLedgerFixture(t), context.Background()
	// created、err 保存创建结果与失败原因。
	created, err := f.service.CreatePurchase(ctx, validPurchase())
	if err != nil {
		t.Fatalf("CreatePurchase: %v", err)
	}
	// got、getErr 保存读取结果与失败原因。
	got, getErr := f.service.GetPurchase(ctx, 1, created.ID)
	if getErr != nil || got.ID != created.ID {
		t.Fatalf("GetPurchase: %+v err=%v", got, getErr)
	}
	// other、otherErr 保存跨用户读取结果与失败原因。
	if _, otherErr := f.service.GetPurchase(ctx, 2, created.ID); !errors.Is(otherErr, ErrPurchaseNotFound) {
		t.Fatalf("跨用户读取应返回 ErrPurchaseNotFound，got err=%v", otherErr)
	}
	// missing、missingErr 保存不存在主键的读取结果与失败原因。
	if _, missingErr := f.service.GetPurchase(ctx, 1, 999); !errors.Is(missingErr, ErrPurchaseNotFound) {
		t.Fatalf("不存在主键应返回 ErrPurchaseNotFound，got err=%v", missingErr)
	}
	// deleteErr 保存跨用户删除的失败原因。
	if deleteErr := f.service.DeletePurchase(ctx, 2, created.ID); !errors.Is(deleteErr, ErrPurchaseNotFound) {
		t.Fatalf("跨用户删除应返回 ErrPurchaseNotFound，got err=%v", deleteErr)
	}
	// deleteErr 保存归属用户删除的失败原因。
	if deleteErr := f.service.DeletePurchase(ctx, 1, created.ID); deleteErr != nil {
		t.Fatalf("DeletePurchase: %v", deleteErr)
	}
	// afterErr 保存删除后读取的失败原因。
	if _, afterErr := f.service.GetPurchase(ctx, 1, created.ID); !errors.Is(afterErr, ErrPurchaseNotFound) {
		t.Fatalf("删除后读取应返回 ErrPurchaseNotFound，got err=%v", afterErr)
	}
}

// TestListPurchasesValidatesStatusAndTrims 验证状态过滤值先 trim 再校验与传参。
func TestListPurchasesValidatesStatusAndTrims(t *testing.T) {
	// f 保存夹具，ctx 是测试上下文。
	f, ctx := newLedgerFixture(t), context.Background()
	// listed 是已上架的采购单。
	listed := validPurchase()
	listed.Status = "listed"
	// pending 是默认待验货的采购单。
	pending := validPurchase()
	// created、err 保存第一条创建结果与失败原因。
	if _, err := f.service.CreatePurchase(ctx, listed); err != nil {
		t.Fatalf("CreatePurchase(listed): %v", err)
	}
	// second、secondErr 保存第二条创建结果与失败原因。
	if second, secondErr := f.service.CreatePurchase(ctx, pending); secondErr != nil || second.Status != "pending_inspect" {
		t.Fatalf("CreatePurchase(pending): %+v err=%v", second, secondErr)
	}
	// all、allErr 保存不过滤时的列表与失败原因。
	all, allErr := f.service.ListPurchases(ctx, 1, "")
	if allErr != nil || len(all) != 2 || f.purchases.gotListStatus != "" {
		t.Fatalf("不过滤列表异常: len=%d status=%q err=%v", len(all), f.purchases.gotListStatus, allErr)
	}
	// filtered、filteredErr 保存按状态过滤的列表与失败原因。
	filtered, filteredErr := f.service.ListPurchases(ctx, 1, "  listed  ")
	if filteredErr != nil || len(filtered) != 1 || filtered[0].Status != "listed" {
		t.Fatalf("过滤列表异常: %+v err=%v", filtered, filteredErr)
	}
	if f.purchases.gotListStatus != "listed" {
		t.Fatalf("过滤值应先 trim 再传仓储，got %q", f.purchases.gotListStatus)
	}
	// other、otherErr 保存跨用户列表与失败原因。
	other, otherErr := f.service.ListPurchases(ctx, 2, "")
	if otherErr != nil || len(other) != 0 {
		t.Fatalf("跨用户列表应为空: %+v err=%v", other, otherErr)
	}
	// bad、badErr 保存非法状态过滤的列表与失败原因。
	if _, badErr := f.service.ListPurchases(ctx, 1, "unknown"); badErr == nil || !strings.Contains(badErr.Error(), "采购单状态无效") {
		t.Fatalf("非法状态过滤应拒绝，got err=%v", badErr)
	}
}

// TestListPurchasesPropagatesRepositoryError 验证仓储列表失败时原样传播。
func TestListPurchasesPropagatesRepositoryError(t *testing.T) {
	// f 保存夹具。
	f := newLedgerFixture(t)
	// readErr 是模拟的读取故障。
	readErr := errors.New("模拟列表失败")
	f.purchases.listErr = readErr
	// list、err 保存列表结果与失败原因。
	list, err := f.service.ListPurchases(context.Background(), 1, "")
	if !errors.Is(err, readErr) || list != nil {
		t.Fatalf("应传播读取失败，got %+v err=%v", list, err)
	}
}

// TestGetCostSettingsFallsBackToZeroDefaults 验证从未保存过参数时返回零值默认而不是错误。
func TestGetCostSettingsFallsBackToZeroDefaults(t *testing.T) {
	// f 保存夹具。
	f := newLedgerFixture(t)
	// settings、err 保存读取结果与失败原因。
	settings, err := f.service.GetCostSettings(context.Background(), 42)
	if err != nil {
		t.Fatalf("未设置参数不应报错: %v", err)
	}
	if settings.UserID != 42 || settings.PlatformFeeBps != 0 || settings.ReturnLossBps != 0 ||
		settings.DefaultSellShippingCents != 0 || settings.DefaultTargetProfitCents != 0 {
		t.Fatalf("应返回零值默认: %+v", settings)
	}
}

// TestGetCostSettingsPropagatesReadFailure 验证读取故障原样传播，不被当成「未设置」。
func TestGetCostSettingsPropagatesReadFailure(t *testing.T) {
	// f 保存夹具。
	f := newLedgerFixture(t)
	f.costs.getErr = errCostSettingsReadFailed
	// settings、err 保存读取结果与失败原因。
	settings, err := f.service.GetCostSettings(context.Background(), 1)
	if !errors.Is(err, errCostSettingsReadFailed) || settings.UserID != 0 {
		t.Fatalf("应传播读取失败，got %+v err=%v", settings, err)
	}
}

// TestSaveCostSettingsRoundTrip 验证保存后能读回，并写入更新时间。
func TestSaveCostSettingsRoundTrip(t *testing.T) {
	// f 保存夹具。
	f := newLedgerFixture(t)
	// saved、err 保存保存结果与失败原因。
	saved, err := f.service.SaveCostSettings(context.Background(), CostSettings{
		UserID: 7, PlatformFeeBps: 600, ReturnLossBps: 200, DefaultSellShippingCents: 1200, DefaultTargetProfitCents: 3000,
	})
	if err != nil {
		t.Fatalf("SaveCostSettings: %v", err)
	}
	if saved.UserID != 7 || saved.PlatformFeeBps != 600 || saved.ReturnLossBps != 200 ||
		saved.DefaultSellShippingCents != 1200 || saved.DefaultTargetProfitCents != 3000 {
		t.Fatalf("读回值不符: %+v", saved)
	}
	if saved.UpdatedAtUnix != fixedNowUnix {
		t.Fatalf("更新时间=%d want %d", saved.UpdatedAtUnix, fixedNowUnix)
	}
}

// TestSaveCostSettingsValidation 验证成本参数各校验分支都会拒绝并且不写库。
func TestSaveCostSettingsValidation(t *testing.T) {
	// cases 是「名称、输入、期望提示片段」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// input 是待校验的成本参数。
		input CostSettings
		// wantMessage 是期望的错误提示片段。
		wantMessage string
	}{
		{name: "平台费率为负", input: CostSettings{UserID: 1, PlatformFeeBps: -1}, wantMessage: "费率不能为负数"},
		{name: "退货损耗率为负", input: CostSettings{UserID: 1, ReturnLossBps: -1}, wantMessage: "费率不能为负数"},
		{name: "费率之和恰好 100%", input: CostSettings{UserID: 1, PlatformFeeBps: 6000, ReturnLossBps: 4000}, wantMessage: "必须小于 100%"},
		{name: "费率之和超过 100%", input: CostSettings{UserID: 1, PlatformFeeBps: 8000, ReturnLossBps: 4000}, wantMessage: "必须小于 100%"},
		{name: "默认运费为负", input: CostSettings{UserID: 1, DefaultSellShippingCents: -1}, wantMessage: "默认运费与目标毛利不能为负数"},
		{name: "默认毛利为负", input: CostSettings{UserID: 1, DefaultTargetProfitCents: -1}, wantMessage: "默认运费与目标毛利不能为负数"},
	}
	// testCase 是当前遍历的校验分支。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// f 保存本子测试独占的夹具。
			f := newLedgerFixture(t)
			// saved、err 保存保存结果与失败原因。
			saved, err := f.service.SaveCostSettings(context.Background(), testCase.input)
			if err == nil || !strings.Contains(err.Error(), testCase.wantMessage) {
				t.Fatalf("应拒绝并提示 %q，got %+v err=%v", testCase.wantMessage, saved, err)
			}
			if f.costs.upsertCalls != 0 {
				t.Fatalf("校验失败不应写库，upsertCalls=%d", f.costs.upsertCalls)
			}
		})
	}
}

// TestSaveCostSettingsPropagatesWriteFailure 验证写入故障原样传播。
func TestSaveCostSettingsPropagatesWriteFailure(t *testing.T) {
	// f 保存夹具。
	f := newLedgerFixture(t)
	// writeErr 是模拟的写入故障。
	writeErr := errors.New("模拟成本参数写入失败")
	f.costs.upsertErr = writeErr
	// saved、err 保存保存结果与失败原因。
	saved, err := f.service.SaveCostSettings(context.Background(), CostSettings{UserID: 1, PlatformFeeBps: 100})
	if !errors.Is(err, writeErr) || saved.UserID != 0 {
		t.Fatalf("应传播写入失败，got %+v err=%v", saved, err)
	}
}

// TestSaveCostSettingsThenFreezeUsesNewRates 验证底价随成本参数变化，但已冻结的采购单不漂移。
func TestSaveCostSettingsThenFreezeUsesNewRates(t *testing.T) {
	// f 保存夹具，ctx 是测试上下文。
	f, ctx := newLedgerFixture(t), context.Background()
	// created、err 保存按旧费率创建的采购单。
	created, err := f.service.CreatePurchase(ctx, validPurchase())
	if err != nil {
		t.Fatalf("CreatePurchase: %v", err)
	}
	// saved、saveErr 保存把费率改为零的结果。
	if _, saveErr := f.service.SaveCostSettings(ctx, CostSettings{UserID: 1}); saveErr != nil {
		t.Fatalf("SaveCostSettings: %v", saveErr)
	}
	// frozen、frozenErr 保存旧记录的读取结果，底价必须保持不变。
	frozen, frozenErr := f.service.GetPurchase(ctx, 1, created.ID)
	if frozenErr != nil || frozen.FloorPriceCents != created.FloorPriceCents {
		t.Fatalf("已冻结底价不应随参数漂移: %+v err=%v", frozen, frozenErr)
	}
	// next 是新参数下创建的采购单；零值参数同时清空了默认运费与默认毛利，固定成本只剩买入价 10000 + 买入运费 500 = 10500。
	next, nextErr := f.service.CreatePurchase(ctx, validPurchase())
	if nextErr != nil {
		t.Fatalf("CreatePurchase(新参数): %v", nextErr)
	}
	if next.FloorPriceCents != 10500 {
		t.Fatalf("新参数下底价=%d want 10500", next.FloorPriceCents)
	}
}
