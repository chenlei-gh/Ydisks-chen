package resale

import (
	"errors"
	"testing"
)

// TestFloorPriceCentsZeroRates 验证零费率时底价等于固定成本合计，不产生任何放大。
func TestFloorPriceCentsZeroRates(t *testing.T) {
	// cost 是不含任何费率的成本输入。
	cost := CostBreakdown{BuyPriceCents: 10000, BuyShippingCents: 500, SellShippingCents: 800, TargetProfitCents: 2000}
	// floorCents、err 保存算出的底价与失败原因。
	floorCents, err := FloorPriceCents(cost)
	if err != nil {
		t.Fatalf("零费率不应失败: %v", err)
	}
	// want 是固定成本合计，作为零费率下的期望底价。
	if want := int64(13300); floorCents != want {
		t.Fatalf("底价=%d want %d", floorCents, want)
	}
}

// TestFloorPriceCentsSolvesEquation 验证底价按「固定成本 ÷ (1 − 费率之和)」解出，而不是把费率加到成本上。
func TestFloorPriceCentsSolvesEquation(t *testing.T) {
	// cost 是固定成本 10000 分、平台费率 5%、退货损耗率 5% 的输入；期望底价 10000 ÷ 0.9 = 11111.11 → 11112。
	cost := CostBreakdown{BuyPriceCents: 10000, PlatformFeeBps: 500, ReturnLossBps: 500}
	// floorCents、err 保存算出的底价与失败原因。
	floorCents, err := FloorPriceCents(cost)
	if err != nil {
		t.Fatalf("含费率不应失败: %v", err)
	}
	if floorCents != 11112 {
		t.Fatalf("底价=%d want 11112", floorCents)
	}
	// net 是按底价成交后扣掉两种费率的净收入，必须不低于固定成本，证明方程成立。
	net := floorCents - floorCents*500/10000 - floorCents*500/10000
	if net < cost.fixedCostCents() {
		t.Fatalf("按底价成交净收入=%d 低于固定成本=%d", net, cost.fixedCostCents())
	}
}

// TestFloorPriceCentsRoundsUpToCent 验证非整除结果向上取整到分，保证成交价永不跌破成本线。
func TestFloorPriceCentsRoundsUpToCent(t *testing.T) {
	// cases 是「固定成本、费率之和、期望底价」的边界组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// fixedCents 是与售价无关的固定成本合计，单位为分。
		fixedCents int64
		// rateSumBps 是平台费率与退货损耗率之和，单位为万分比。
		rateSumBps int
		// wantCents 是向上取整后的期望底价，单位为分。
		wantCents int64
	}{
		{name: "恰好整除不上取", fixedCents: 9000, rateSumBps: 1000, wantCents: 10000},
		{name: "差一分必须上取", fixedCents: 9001, rateSumBps: 1000, wantCents: 10002},
		{name: "极小余数也要上取", fixedCents: 1, rateSumBps: 5000, wantCents: 2},
	}
	// testCase 是当前遍历的边界组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// floorCents、err 保存算出的底价与失败原因。
			floorCents, err := FloorPriceCents(CostBreakdown{BuyPriceCents: testCase.fixedCents, PlatformFeeBps: testCase.rateSumBps})
			if err != nil {
				t.Fatalf("不应失败: %v", err)
			}
			if floorCents != testCase.wantCents {
				t.Fatalf("底价=%d want %d", floorCents, testCase.wantCents)
			}
		})
	}
}

// TestFloorPriceCentsRejectsUnreachableRates 验证费率之和达到或超过 100% 时方程无解并返回 ErrInvalidRates。
func TestFloorPriceCentsRejectsUnreachableRates(t *testing.T) {
	// cases 是会使命题无解或输入非法的费率组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// cost 是待计算的成本输入。
		cost CostBreakdown
	}{
		{name: "费率之和恰好 100%", cost: CostBreakdown{BuyPriceCents: 1000, PlatformFeeBps: 6000, ReturnLossBps: 4000}},
		{name: "费率之和超过 100%", cost: CostBreakdown{BuyPriceCents: 1000, PlatformFeeBps: 7000, ReturnLossBps: 4000}},
		{name: "平台费率为负", cost: CostBreakdown{BuyPriceCents: 1000, PlatformFeeBps: -1}},
		{name: "退货损耗率为负", cost: CostBreakdown{BuyPriceCents: 1000, ReturnLossBps: -1}},
	}
	// testCase 是当前遍历的非法费率组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// floorCents、err 保存算出的底价与失败原因。
			floorCents, err := FloorPriceCents(testCase.cost)
			if !errors.Is(err, ErrInvalidRates) {
				t.Fatalf("应返回 ErrInvalidRates，got err=%v", err)
			}
			if floorCents != 0 {
				t.Fatalf("失败时底价必须为 0，got %d", floorCents)
			}
		})
	}
}

// TestFloorPriceCentsNonPositiveFixedCost 验证固定成本非正时返回 0 且不报错，避免除零与负底价。
func TestFloorPriceCentsNonPositiveFixedCost(t *testing.T) {
	// cases 是固定成本为零与为负的输入。
	cases := []struct {
		// name 是子测试名称。
		name string
		// cost 是待计算的成本输入。
		cost CostBreakdown
	}{
		{name: "全部为零", cost: CostBreakdown{}},
		{name: "负买入价抵消其他成本", cost: CostBreakdown{BuyPriceCents: -1000, SellShippingCents: 500}},
	}
	// testCase 是当前遍历的非正固定成本输入。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// floorCents、err 保存算出的底价与失败原因。
			floorCents, err := FloorPriceCents(testCase.cost)
			if err != nil {
				t.Fatalf("非正固定成本不应报错: %v", err)
			}
			if floorCents != 0 {
				t.Fatalf("底价=%d want 0", floorCents)
			}
		})
	}
}

// TestFloorPriceCentsLargeAmountsNoOverflow 验证大额成本在万分比放大后仍不溢出且结果正确。
func TestFloorPriceCentsLargeAmountsNoOverflow(t *testing.T) {
	// cost 模拟一笔高单价采购：固定成本 1 亿元（10^10 分），费率之和 30%。
	cost := CostBreakdown{BuyPriceCents: 10_000_000_000, PlatformFeeBps: 2000, ReturnLossBps: 1000}
	// floorCents、err 保存算出的底价与失败原因。
	floorCents, err := FloorPriceCents(cost)
	if err != nil {
		t.Fatalf("大额不应失败: %v", err)
	}
	// want 是 10^10 ÷ 0.7 向上取整的结果。
	if want := int64(14_285_714_286); floorCents != want {
		t.Fatalf("底价=%d want %d", floorCents, want)
	}
}

// TestEffectiveFloorCents 验证最终下界取折扣最低价与成本底价中较大者，成本底价为 0 时保持原折扣行为。
func TestEffectiveFloorCents(t *testing.T) {
	// cases 是「折扣最低价、成本底价、期望下界」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// discountFloorCents 是既有折扣规则算出的最低价，单位为分。
		discountFloorCents int64
		// costFloorCents 是本包算出的成本底价，单位为分；0 表示无关联采购单。
		costFloorCents int64
		// wantCents 是期望的最终议价下界，单位为分。
		wantCents int64
	}{
		{name: "成本底价更高时收紧", discountFloorCents: 8000, costFloorCents: 9500, wantCents: 9500},
		{name: "折扣最低价更高时保持折扣", discountFloorCents: 12000, costFloorCents: 9500, wantCents: 12000},
		{name: "两者相等", discountFloorCents: 9500, costFloorCents: 9500, wantCents: 9500},
		{name: "无关联采购单时行为不变", discountFloorCents: 8000, costFloorCents: 0, wantCents: 8000},
	}
	// testCase 是当前遍历的下界组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// got 是实际算出的最终下界。
			if got := EffectiveFloorCents(testCase.discountFloorCents, testCase.costFloorCents); got != testCase.wantCents {
				t.Fatalf("最终下界=%d want %d", got, testCase.wantCents)
			}
		})
	}
}

// TestCostBreakdownFixedCostCents 验证固定成本合计只累加与售价无关的四项。
func TestCostBreakdownFixedCostCents(t *testing.T) {
	// cost 是四项成本齐全、且带费率的输入；费率不参与固定成本合计。
	cost := CostBreakdown{
		BuyPriceCents: 10000, BuyShippingCents: 500, SellShippingCents: 800, TargetProfitCents: 2000,
		PlatformFeeBps: 500, ReturnLossBps: 300,
	}
	// got、want 分别是实际合计与期望合计，单位为分。
	got, want := cost.fixedCostCents(), int64(13300)
	if got != want {
		t.Fatalf("固定成本合计=%d want %d", got, want)
	}
}
