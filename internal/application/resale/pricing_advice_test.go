package resale

import (
	"context"
	"errors"
	"testing"
)

// newAdviceLedger 构造一个带采购单与成本参数的采购台账服务。
// purchases 是预先写入的采购单；settings 是预先写入的成本参数（nil 表示从未保存过）。
// 返回台账服务与内存仓储，供断言读取次数。
func newAdviceLedger(t *testing.T, purchases []Purchase, settings *CostSettings) (*Service, *fakePurchaseRepository, *fakeCostSettingsRepository) {
	t.Helper()
	// repo 是内存版采购单仓储。
	repo := newFakePurchaseRepository()
	// costs 是内存版成本参数仓储。
	costs := newFakeCostSettingsRepository()
	// purchase 是当前写入的采购单。
	for _, purchase := range purchases {
		repo.purchases[purchase.ID] = purchase
	}
	if settings != nil {
		costs.settings[settings.UserID] = *settings
	}
	// service 是采购台账服务。
	service, serviceErr := NewService(repo, costs)
	if serviceErr != nil {
		t.Fatalf("构造采购台账服务失败: %v", serviceErr)
	}
	return service, repo, costs
}

// TestAdviceForPurchaseUsesFrozenFloor 断言已冻结底价被直接采信，且三档建议都不低于底价。
func TestAdviceForPurchaseUsesFrozenFloor(t *testing.T) {
	// purchase 是已冻结底价的采购单；预期售价低于底价，必须被抬到底价。
	purchase := Purchase{
		ID: 1, UserID: 1, Title: "iPhone 15 128G",
		BuyPriceCents: 300000, BuyShippingCents: 0, SellShippingCents: 0, TargetProfitCents: 0,
		ExpectedPriceCents: 100000, FloorPriceCents: 360000, Status: "pending_inspect",
	}
	// settings 刻意设成与冻结底价不一致的参数，验证冻结值不会被当前参数覆盖。
	settings := &CostSettings{UserID: 1, PlatformFeeBps: 500, ReturnLossBps: 300, DefaultSellShippingCents: 1000, DefaultTargetProfitCents: 5000}
	// ledger、_、_ 分别是台账服务与两个内存仓储。
	ledger, _, _ := newAdviceLedger(t, []Purchase{purchase}, settings)
	// service 是被测定价建议服务；不接行情仓储。
	service, serviceErr := NewPricingAdviceService(ledger, nil)
	if serviceErr != nil {
		t.Fatalf("构造定价建议服务失败: %v", serviceErr)
	}
	// advice 是定价建议。
	advice, adviceErr := service.AdviceForPurchase(context.Background(), 1, 1)
	if adviceErr != nil {
		t.Fatalf("定价建议失败: %v", adviceErr)
	}
	if advice.FloorCents != 360000 {
		t.Fatalf("底价应采信冻结值 360000, got %d", advice.FloorCents)
	}
	if advice.TargetPriceCents < advice.FloorCents {
		t.Fatalf("心理成交价 %d 不得低于底价 %d", advice.TargetPriceCents, advice.FloorCents)
	}
	if advice.ListPriceCents < advice.FloorCents {
		t.Fatalf("挂牌价 %d 不得低于底价 %d", advice.ListPriceCents, advice.FloorCents)
	}
	if advice.ListPriceCents <= advice.TargetPriceCents {
		t.Fatalf("挂牌价 %d 应高于心理成交价 %d（含砍价缓冲）", advice.ListPriceCents, advice.TargetPriceCents)
	}
	if advice.PurchaseID != 1 {
		t.Fatalf("建议主键 = %d, want 1", advice.PurchaseID)
	}
	// 未接行情仓储时必须明确说明，而不是静默给出 0 区间。
	if advice.BandStatus != ConformalStatusInsufficient {
		t.Fatalf("无行情仓储时区间状态 = %q, want insufficient", advice.BandStatus)
	}
	if advice.MarketLowerCents != 0 || advice.MarketUpperCents != 0 {
		t.Fatalf("拒答时行情金额必须为 0, got lower=%d upper=%d", advice.MarketLowerCents, advice.MarketUpperCents)
	}
	if len(advice.Notes) == 0 {
		t.Fatal("必须说明行情不可用")
	}
}

// TestAdviceForPurchaseBargainBuffer 断言挂牌价按固定砍价缓冲比例计算。
func TestAdviceForPurchaseBargainBuffer(t *testing.T) {
	// purchase 是预期售价远高于底价的采购单。
	purchase := Purchase{
		ID: 2, UserID: 1, Title: "iPhone 15 128G",
		BuyPriceCents: 100000, ExpectedPriceCents: 500000, FloorPriceCents: 200000, Status: "pending_inspect",
	}
	// ledger 是台账服务。
	ledger, _, _ := newAdviceLedger(t, []Purchase{purchase}, nil)
	// service 是被测服务。
	service, serviceErr := NewPricingAdviceService(ledger, nil)
	if serviceErr != nil {
		t.Fatalf("构造定价建议服务失败: %v", serviceErr)
	}
	// advice 是定价建议。
	advice, adviceErr := service.AdviceForPurchase(context.Background(), 1, 2)
	if adviceErr != nil {
		t.Fatalf("定价建议失败: %v", adviceErr)
	}
	if advice.TargetPriceCents != 500000 {
		t.Fatalf("心理成交价应取预期售价 500000, got %d", advice.TargetPriceCents)
	}
	// 挂牌价 = 500000 + 500000×1000/10000 = 550000。
	if advice.ListPriceCents != 550000 {
		t.Fatalf("挂牌价 = %d, want 550000", advice.ListPriceCents)
	}
}

// TestAdviceForPurchaseUsesMarketBand 断言有可用行情时心理成交价取预期售价与保守下界中较高者。
func TestAdviceForPurchaseUsesMarketBand(t *testing.T) {
	// purchase 是预期售价偏低的采购单，保守下界应把它抬起来。
	purchase := Purchase{
		ID: 3, UserID: 1, Title: "iPhone 15",
		BuyPriceCents: 100000, ExpectedPriceCents: 100000, FloorPriceCents: 150000, Status: "pending_inspect",
	}
	// ledger 是台账服务。
	ledger, _, _ := newAdviceLedger(t, []Purchase{purchase}, nil)
	// store 是内存样本存储；八条样本价格集中在 600000 附近，区间可采信且下界高于预期售价。
	store := newFakeMarketSampleStore()
	putDenoiseSamples(store, 1, "iPhone 15", newDenoiseSamples(
		[]string{"iPhone 15 128G", "iPhone 15 256G", "iPhone 15 128G 黑", "iPhone 15 256G 白", "iPhone 15 128G 蓝", "iPhone 15 256G 绿", "iPhone 15 128G 紫", "iPhone 15 256G 金"},
		[]int64{600000, 610000, 620000, 630000, 640000, 650000, 660000, 670000},
	))
	// service 是被测服务。
	service, serviceErr := NewPricingAdviceService(ledger, store)
	if serviceErr != nil {
		t.Fatalf("构造定价建议服务失败: %v", serviceErr)
	}
	// advice 是定价建议。
	advice, adviceErr := service.AdviceForPurchase(context.Background(), 1, 3)
	if adviceErr != nil {
		t.Fatalf("定价建议失败: %v", adviceErr)
	}
	if advice.BandStatus != ConformalStatusOK {
		t.Fatalf("区间状态 = %q, want ok（说明 %v）", advice.BandStatus, advice.Notes)
	}
	if advice.MarketLowerCents != 600000 {
		t.Fatalf("保守下界 = %d, want 600000", advice.MarketLowerCents)
	}
	// 心理成交价取预期售价 100000 与下界 600000 中较高者。
	if advice.TargetPriceCents != 600000 {
		t.Fatalf("心理成交价 = %d, want 600000", advice.TargetPriceCents)
	}
	if advice.ListPriceCents != 660000 {
		t.Fatalf("挂牌价 = %d, want 660000", advice.ListPriceCents)
	}
	// 平台请求零次：只读已落库样本。
	if store.replaceCalls != 0 {
		t.Fatalf("定价建议不得写库, got %d 次整批替换", store.replaceCalls)
	}
}

// TestAdviceForPurchaseRecomputesFloor 断言未冻结底价时按当前成本参数重算，费率无效时明确拒绝。
func TestAdviceForPurchaseRecomputesFloor(t *testing.T) {
	t.Run("未冻结底价按当前参数重算", func(t *testing.T) {
		// purchase 是底价为 0 的采购单。
		purchase := Purchase{
			ID: 4, UserID: 1, Title: "iPhone 15",
			BuyPriceCents: 300000, BuyShippingCents: 10000, SellShippingCents: 0, TargetProfitCents: 0,
			ExpectedPriceCents: 0, FloorPriceCents: 0, Status: "pending_inspect",
		}
		// settings 是成本参数；卖出运费与目标毛利走默认值。
		settings := &CostSettings{UserID: 1, PlatformFeeBps: 500, ReturnLossBps: 500, DefaultSellShippingCents: 1200, DefaultTargetProfitCents: 30000}
		// ledger 是台账服务。
		ledger, _, _ := newAdviceLedger(t, []Purchase{purchase}, settings)
		// service 是被测服务。
		service, serviceErr := NewPricingAdviceService(ledger, nil)
		if serviceErr != nil {
			t.Fatalf("构造定价建议服务失败: %v", serviceErr)
		}
		// advice 是定价建议。
		advice, adviceErr := service.AdviceForPurchase(context.Background(), 1, 4)
		if adviceErr != nil {
			t.Fatalf("定价建议失败: %v", adviceErr)
		}
		// 期望底价 = ceil((300000+10000+1200+30000)×10000 ÷ (10000−1000)) = ceil(341200×10000/9000) = 379112。
		if advice.FloorCents != 379112 {
			t.Fatalf("重算底价 = %d, want 379112", advice.FloorCents)
		}
		if advice.TargetPriceCents < advice.FloorCents || advice.ListPriceCents < advice.FloorCents {
			t.Fatalf("三档不得低于底价, got floor=%d target=%d list=%d", advice.FloorCents, advice.TargetPriceCents, advice.ListPriceCents)
		}
	})

	t.Run("费率之和达到百分之百时拒绝", func(t *testing.T) {
		// purchase 是底价为 0 的采购单，必须重算才能暴露费率问题。
		purchase := Purchase{ID: 5, UserID: 1, Title: "iPhone 15", BuyPriceCents: 300000, Status: "pending_inspect"}
		// settings 的费率之和恰好等于 10000，底价方程无解。
		settings := &CostSettings{UserID: 1, PlatformFeeBps: 5000, ReturnLossBps: 5000}
		// ledger 是台账服务。
		ledger, _, _ := newAdviceLedger(t, []Purchase{purchase}, settings)
		// service 是被测服务。
		service, serviceErr := NewPricingAdviceService(ledger, nil)
		if serviceErr != nil {
			t.Fatalf("构造定价建议服务失败: %v", serviceErr)
		}
		// _ 是建议结果；此处只关心错误类型。
		_, adviceErr := service.AdviceForPurchase(context.Background(), 1, 5)
		// validationErr 是 errors.As 的输出指针；非 nil 表示确实是输入校验失败。
		var validationErr *ValidationError
		if !errors.As(adviceErr, &validationErr) {
			t.Fatalf("费率无效应返回 ValidationError, got %v", adviceErr)
		}
	})

	t.Run("已冻结底价不受无效费率影响", func(t *testing.T) {
		// purchase 是已冻结底价的采购单；费率无效不应影响它。
		purchase := Purchase{ID: 6, UserID: 1, Title: "iPhone 15", BuyPriceCents: 300000, FloorPriceCents: 360000, Status: "pending_inspect"}
		// settings 的费率之和达到 10000，但本单不需要重算。
		settings := &CostSettings{UserID: 1, PlatformFeeBps: 5000, ReturnLossBps: 5000}
		// ledger 是台账服务。
		ledger, _, _ := newAdviceLedger(t, []Purchase{purchase}, settings)
		// service 是被测服务。
		service, serviceErr := NewPricingAdviceService(ledger, nil)
		if serviceErr != nil {
			t.Fatalf("构造定价建议服务失败: %v", serviceErr)
		}
		// advice 是定价建议。
		advice, adviceErr := service.AdviceForPurchase(context.Background(), 1, 6)
		if adviceErr != nil {
			t.Fatalf("已冻结底价不应受费率影响: %v", adviceErr)
		}
		if advice.FloorCents != 360000 {
			t.Fatalf("底价 = %d, want 360000", advice.FloorCents)
		}
	})
}

// TestAdviceForPurchaseErrors 断言归属校验、成本参数读取失败与未初始化守卫。
func TestAdviceForPurchaseErrors(t *testing.T) {
	t.Run("采购单不存在返回哨兵且不读行情", func(t *testing.T) {
		// ledger 是空台账服务。
		ledger, _, _ := newAdviceLedger(t, nil, nil)
		// store 是内存样本存储。
		store := newFakeMarketSampleStore()
		// service 是被测服务。
		service, serviceErr := NewPricingAdviceService(ledger, store)
		if serviceErr != nil {
			t.Fatalf("构造定价建议服务失败: %v", serviceErr)
		}
		// _ 是建议结果；此处只关心哨兵。
		_, adviceErr := service.AdviceForPurchase(context.Background(), 1, 999)
		if !errors.Is(adviceErr, ErrPurchaseNotFound) {
			t.Fatalf("应返回 ErrPurchaseNotFound, got %v", adviceErr)
		}
		if store.gotListLimit != 0 {
			t.Fatalf("采购单不存在时不得读取行情样本, got limit=%d", store.gotListLimit)
		}
	})

	t.Run("跨用户采购单不可见", func(t *testing.T) {
		// purchase 属于用户 2。
		purchase := Purchase{ID: 7, UserID: 2, Title: "iPhone 15", BuyPriceCents: 300000, FloorPriceCents: 360000}
		// ledger 是台账服务。
		ledger, _, _ := newAdviceLedger(t, []Purchase{purchase}, nil)
		// service 是被测服务。
		service, serviceErr := NewPricingAdviceService(ledger, nil)
		if serviceErr != nil {
			t.Fatalf("构造定价建议服务失败: %v", serviceErr)
		}
		// _ 是建议结果；用户 1 读不到用户 2 的采购单。
		_, adviceErr := service.AdviceForPurchase(context.Background(), 1, 7)
		if !errors.Is(adviceErr, ErrPurchaseNotFound) {
			t.Fatalf("跨用户读取应返回 ErrPurchaseNotFound, got %v", adviceErr)
		}
	})

	t.Run("成本参数读取失败必须报错", func(t *testing.T) {
		// purchase 是底价为 0 的采购单，因此必须读取成本参数。
		purchase := Purchase{ID: 8, UserID: 1, Title: "iPhone 15", BuyPriceCents: 300000}
		// ledger、_、costs 分别是台账服务与两个仓储。
		ledger, _, costs := newAdviceLedger(t, []Purchase{purchase}, nil)
		costs.getErr = errors.New("读库失败")
		// service 是被测服务。
		service, serviceErr := NewPricingAdviceService(ledger, nil)
		if serviceErr != nil {
			t.Fatalf("构造定价建议服务失败: %v", serviceErr)
		}
		// _ 是建议结果；此处只关心读库失败不会被当成零费率。
		_, adviceErr := service.AdviceForPurchase(context.Background(), 1, 8)
		if adviceErr == nil {
			t.Fatal("成本参数读取失败必须报错，不能按零费率放行")
		}
	})

	t.Run("未初始化守卫", func(t *testing.T) {
		// constructErr 是构造期传入 nil 台账服务时的返回值；必须非 nil。
		if _, constructErr := NewPricingAdviceService(nil, nil); constructErr == nil {
			t.Fatal("台账服务为 nil 时必须返回错误")
		}
		// service 是未初始化的零值服务。
		var service *PricingAdviceService
		// runErr 是零值服务调用定价建议时的返回值；必须非 nil。
		if _, runErr := service.AdviceForPurchase(context.Background(), 1, 1); runErr == nil {
			t.Fatal("未初始化服务必须返回错误")
		}
	})
}

// TestAdviceForPurchaseMarketDegraded 断言行情读取失败与空标题都退化为「无可用行情」而不是报错。
func TestAdviceForPurchaseMarketDegraded(t *testing.T) {
	// cases 覆盖读库失败与空标题。
	cases := []struct {
		name     string
		title    string
		listErr  error
		wantNote bool
	}{
		{name: "行情读取失败", title: "iPhone 15", listErr: errors.New("读库失败"), wantNote: true},
		{name: "空标题无法定位关键词", title: "   ", wantNote: true},
	}
	// testCase 是当前遍历的用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// purchase 是待测采购单。
			purchase := Purchase{
				ID: 9, UserID: 1, Title: testCase.title,
				BuyPriceCents: 300000, FloorPriceCents: 360000, ExpectedPriceCents: 400000, Status: "pending_inspect",
			}
			// ledger 是台账服务。
			ledger, _, _ := newAdviceLedger(t, []Purchase{purchase}, nil)
			// store 是内存样本存储。
			store := newFakeMarketSampleStore()
			store.listErr = testCase.listErr
			// service 是被测服务。
			service, serviceErr := NewPricingAdviceService(ledger, store)
			if serviceErr != nil {
				t.Fatalf("构造定价建议服务失败: %v", serviceErr)
			}
			// advice 是定价建议。
			advice, adviceErr := service.AdviceForPurchase(context.Background(), 1, 9)
			if adviceErr != nil {
				t.Fatalf("行情不可用不得变成错误: %v", adviceErr)
			}
			if advice.BandStatus != ConformalStatusInsufficient {
				t.Fatalf("区间状态 = %q, want insufficient", advice.BandStatus)
			}
			if advice.MarketLowerCents != 0 {
				t.Fatalf("无可用行情时下界必须为 0, got %d", advice.MarketLowerCents)
			}
			if testCase.wantNote && len(advice.Notes) == 0 {
				t.Fatal("必须说明行情不可用原因")
			}
			// 三档建议仍然必须不低于底价。
			if advice.TargetPriceCents < advice.FloorCents || advice.ListPriceCents < advice.FloorCents {
				t.Fatalf("三档不得低于底价, got floor=%d target=%d list=%d", advice.FloorCents, advice.TargetPriceCents, advice.ListPriceCents)
			}
		})
	}
}
