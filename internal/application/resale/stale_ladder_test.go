package resale

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

// fakeStaleNowUnix 是滞销与换题测试共用的固定当前 Unix 秒，保证压货天数与摘要完全确定。
const fakeStaleNowUnix int64 = 2000000

// fakeStaleFacts 是可编排读取顺序与故障的本地事实替身，不产生任何平台请求。
type fakeStaleFacts struct {
	// purchase 是默认采购单事实。
	purchase Purchase
	// purchaseValues 非空时按调用顺序提供采购单，最后一次之后重复末值。
	purchaseValues []Purchase
	// purchaseErr 是默认采购单读取故障。
	purchaseErr error
	// purchaseErrs 非空时按调用顺序提供采购单故障。
	purchaseErrs []error
	// purchaseCalls 记录采购单读取次数。
	purchaseCalls int
	// floorCents 是默认冻结底价（分）。
	floorCents int64
	// floorValues 非空时按调用顺序提供冻结底价。
	floorValues []int64
	// floorErr 是默认底价读取故障。
	floorErr error
	// floorErrs 非空时按调用顺序提供底价读取故障。
	floorErrs []error
	// floorCalls 记录底价读取次数。
	floorCalls int
	// referenceCents 是本地参考价（分）。
	referenceCents int64
	// lastContactUnix 是商品最近平台联系 Unix 秒。
	lastContactUnix int64
	// referenceErr 是参考价查询故障。
	referenceErr error
	// polish 是账号擦亮只读快照。
	polish PolishStatus
	// polishErr 是擦亮状态查询故障。
	polishErr error
	// polishCalls 记录擦亮状态查询次数。
	polishCalls int
	// buyerMessages 是最近买家消息。
	buyerMessages []string
	// buyerMessagesErr 是买家消息读取故障。
	buyerMessagesErr error
	// buyerMessageLimit 记录最近一次买家消息查询上限。
	buyerMessageLimit int
	// copyFacts 是商品换题公开事实。
	copyFacts CopyFacts
	// copyFactsErr 是换题事实读取故障。
	copyFactsErr error
	// inspection 是最近验货事实。
	inspection Inspection
	// inspectionErr 是验货读取故障。
	inspectionErr error
	// privateItemContext 是只存在于替身中的人工私有笔记哨兵，GetCopyFacts 永远不会返回它。
	privateItemContext string
}

// GetPurchase 返回按调用次序编排的采购单；ctx、userID、purchaseID 只代表调用上下文与归属定位，不由替身持久化。
func (f *fakeStaleFacts) GetPurchase(_ context.Context, _, _ int64) (Purchase, error) {
	f.purchaseCalls++
	// purchase 是本次调用应返回的采购单快照。
	purchase := f.purchase
	if len(f.purchaseValues) > 0 {
		// callIndex 将超出序列的调用收敛到最后一项。
		callIndex := min(f.purchaseCalls-1, len(f.purchaseValues)-1)
		purchase = f.purchaseValues[callIndex]
	}
	// err 是本次调用应返回的读取故障。
	err := f.purchaseErr
	if len(f.purchaseErrs) > 0 {
		// callIndex 将超出故障序列的调用收敛到最后一项。
		callIndex := min(f.purchaseCalls-1, len(f.purchaseErrs)-1)
		err = f.purchaseErrs[callIndex]
	}
	return purchase, err
}

// FloorByListedItem 返回按调用次序编排的冻结底价；cookieID 与 itemID 是平台身份定位参数。
func (f *fakeStaleFacts) FloorByListedItem(_ context.Context, _, _ string) (int64, error) {
	f.floorCalls++
	// floorCents 是本次调用应返回的冻结底价（分）。
	floorCents := f.floorCents
	if len(f.floorValues) > 0 {
		// callIndex 将超出序列的调用收敛到最后一项。
		callIndex := min(f.floorCalls-1, len(f.floorValues)-1)
		floorCents = f.floorValues[callIndex]
	}
	// err 是本次调用应返回的读取故障。
	err := f.floorErr
	if len(f.floorErrs) > 0 {
		// callIndex 将超出故障序列的调用收敛到最后一项。
		callIndex := min(f.floorCalls-1, len(f.floorErrs)-1)
		err = f.floorErrs[callIndex]
	}
	return floorCents, err
}

// GetReferencePriceAndLastContact 返回固定参考价与商品最近联系时间；全部身份参数仅用于匹配真实端口签名。
func (f *fakeStaleFacts) GetReferencePriceAndLastContact(_ context.Context, _ int64, _, _ string, _, _ int64) (int64, int64, error) {
	return f.referenceCents, f.lastContactUnix, f.referenceErr
}

// ListAccountPolish 返回只读擦亮快照；cookieID 是账号标识，userID 限定归属。
func (f *fakeStaleFacts) ListAccountPolish(_ context.Context, _ int64, _ string) (PolishStatus, error) {
	f.polishCalls++
	return f.polish, f.polishErr
}

// ListBuyerMessages 返回买家消息副本；limit 是本次查询的原始消息上限。
func (f *fakeStaleFacts) ListBuyerMessages(_ context.Context, _ int64, _, _ string, limit int) ([]string, error) {
	f.buyerMessageLimit = limit
	// messages 是独立副本，避免调用方整理文本时改写替身夹具。
	messages := append([]string(nil), f.buyerMessages...)
	return messages, f.buyerMessagesErr
}

// GetCopyFacts 只返回公开换题事实，故意忽略 privateItemContext；cookieID 与 itemID 是商品定位参数。
func (f *fakeStaleFacts) GetCopyFacts(_ context.Context, _ int64, _, _ string) (CopyFacts, error) {
	return f.copyFacts, f.copyFactsErr
}

// LatestInspection 返回最近验货事实；purchaseID 是采购单主键，userID 限定归属。
func (f *fakeStaleFacts) LatestInspection(_ context.Context, _, _ int64) (Inspection, error) {
	return f.inspection, f.inspectionErr
}

// fakeStaleSamples 是只读列表可编排的行情样本仓储替身，其余写与统计方法均保持零副作用。
type fakeStaleSamples struct {
	// samples 是 ListByKeyword 返回的原始样本。
	samples []MarketSample
	// listErr 是样本查询故障。
	listErr error
	// listCalls 记录样本查询次数。
	listCalls int
	// gotKeyword 记录最近一次检索词。
	gotKeyword string
	// gotLimit 记录最近一次检索上限。
	gotLimit int
}

// ReplaceKeywordSamples 不在滞销只读用例中写样本；samples 是调用方提供的原始样本。
func (f *fakeStaleSamples) ReplaceKeywordSamples(_ context.Context, _ int64, _ string, _ []MarketSample) ([]int64, error) {
	return []int64{}, nil
}

// ListByKeyword 返回样本副本；keyword 是检索词，limit 是本地读取硬上限。
func (f *fakeStaleSamples) ListByKeyword(_ context.Context, _ int64, keyword string, limit int) ([]MarketSample, error) {
	f.listCalls++
	f.gotKeyword = keyword
	f.gotLimit = limit
	// samples 是独立切片，防止服务清洗时修改测试输入。
	samples := append([]MarketSample(nil), f.samples...)
	return samples, f.listErr
}

// ListCategories 返回非 nil 空类目列表，不参与本切片断言。
func (f *fakeStaleSamples) ListCategories(_ context.Context, _ int64) ([]string, error) {
	return []string{}, nil
}

// StatsByKeyword 返回零值统计；keyword 是调用方检索词。
func (f *fakeStaleSamples) StatsByKeyword(_ context.Context, _ int64, _ string) (MarketStats, error) {
	return MarketStats{}, nil
}

// StatsByCategory 返回零值统计；category 是调用方类目。
func (f *fakeStaleSamples) StatsByCategory(_ context.Context, _ int64, _ string) (MarketStats, error) {
	return MarketStats{}, nil
}

// Get 返回零值样本；id 是样本主键，userID 限定归属。
func (f *fakeStaleSamples) Get(_ context.Context, _, _ int64) (MarketSample, error) {
	return MarketSample{}, nil
}

// fakeStalePolicies 是单个策略联表读取替身。
type fakeStalePolicies struct {
	// view 是命中的策略视图。
	view ManagedPolicyView
	// err 是无策略哨兵或查询故障。
	err error
	// calls 记录策略查询次数。
	calls int
}

// GetManagedPolicyWithPurchase 返回固定策略视图；purchaseID 是采购单主键，userID 限定归属。
func (f *fakeStalePolicies) GetManagedPolicyWithPurchase(_ context.Context, _, _ int64) (ManagedPolicyView, error) {
	f.calls++
	return f.view, f.err
}

// fakeStaleTextAI 捕获两类模型输入并返回预设文本，不发起网络请求。
type fakeStaleTextAI struct {
	// summary 是预设调价摘要。
	summary string
	// summaryErr 是摘要模型故障。
	summaryErr error
	// summaryCalls 记录摘要模型调用次数。
	summaryCalls int
	// summaryPrompt 保存最近一次摘要输入供脱敏断言。
	summaryPrompt StaleSummaryPrompt
	// copyDraft 是预设换题草稿。
	copyDraft CopyDraftText
	// copyErr 是换题模型故障。
	copyErr error
	// copyCalls 记录换题模型调用次数。
	copyCalls int
	// copyPrompt 保存最近一次换题输入供字段与隐私断言。
	copyPrompt CopyPrompt
}

// GenerateStaleSummary 捕获脱敏阶梯输入；input 是不含成本底价的摘要提示，userID 限定归属。
func (f *fakeStaleTextAI) GenerateStaleSummary(_ context.Context, _ int64, input StaleSummaryPrompt) (string, error) {
	f.summaryCalls++
	f.summaryPrompt = input
	return f.summary, f.summaryErr
}

// GenerateCopyAdvice 捕获公开商品事实；input 是不含人工私有笔记的换题提示，userID 限定归属。
func (f *fakeStaleTextAI) GenerateCopyAdvice(_ context.Context, _ int64, input CopyPrompt) (CopyDraftText, error) {
	f.copyCalls++
	f.copyPrompt = input
	return f.copyDraft, f.copyErr
}

// fakeStaleFixture 聚合滞销与换题测试的服务及全部可观测替身。
type fakeStaleFixture struct {
	// service 是被测滞销与换题服务。
	service *StaleAdviceService
	// facts 是本地事实替身。
	facts *fakeStaleFacts
	// samples 是行情样本替身。
	samples *fakeStaleSamples
	// policies 是策略读取替身。
	policies *fakeStalePolicies
	// textAI 是可选文本模型替身。
	textAI *fakeStaleTextAI
}

// newFakeStaleFixture 创建一套合法在售冷启动夹具；t 用于标记测试辅助函数，textAI 允许为 nil 表示未配置模型。
func newFakeStaleFixture(t *testing.T, textAI *fakeStaleTextAI) *fakeStaleFixture {
	t.Helper()
	// facts 默认提供合法 listed 身份、正底价与一万分参考价。
	facts := &fakeStaleFacts{
		purchase:   Purchase{ID: 11, UserID: 7, Title: "智能手机", Category: "手机", ConditionNote: "九成新", Accessories: "原装线", Status: "listed", ListedCookieID: "cookie-1", ListedItemID: "item-1", ExpectedPriceCents: 10000, ListedAtUnix: fakeStaleNowUnix - 5*86400},
		floorCents: 6000, referenceCents: 10000,
		polish:     PolishStatus{Enabled: true, LastPolishAt: 12345, LastPolishDate: "2026-12-30"},
		copyFacts:  CopyFacts{Title: "平台旧标题", Description: "平台旧描述", SyncedContext: "已同步商品事实"},
		inspection: Inspection{Result: "pass", Unboxed: true, Accessories: "验货配件", SerialNo: "SERIAL-1", FlawNote: "边框有一处划痕"},
	}
	// samples 默认无有效行情，走固定比例回退阶梯。
	samples := &fakeStaleSamples{}
	// policies 默认返回无策略哨兵，不抬高有效底价。
	policies := &fakeStalePolicies{err: ErrManagedPolicyNotFound}
	// textAIPort 避免把 nil 具体替身指针转换成非 nil 接口，确保未配置模型时走规则分支。
	var textAIPort StaleAdviceTextAI
	if textAI != nil {
		textAIPort = textAI
	}
	// service 使用固定时钟，保证压货五天与所有时间字段可重复。
	service, err := NewStaleAdviceService(facts, samples, policies, textAIPort, func() int64 { return fakeStaleNowUnix })
	if err != nil {
		t.Fatalf("构造滞销测试服务失败: %v", err)
	}
	return &fakeStaleFixture{service: service, facts: facts, samples: samples, policies: policies, textAI: textAI}
}

// TestCleanStaleSamples 验证自有商品、非法价格、噪声与不匹配样本按顺序剔除，空关键词只在样本副本上补全。
func TestCleanStaleSamples(t *testing.T) {
	// samples 同时放置各类脏样本与两条有效样本，第二条有效样本的 Keyword 为空。
	samples := []MarketSample{
		{ItemID: "self", Keyword: "手机", Title: "智能手机", PriceCents: 10000},
		{ItemID: "zero", Keyword: "手机", Title: "智能手机", PriceCents: 0},
		{ItemID: "negative", Keyword: "手机", Title: "智能手机", PriceCents: -1},
		{ItemID: "overflow", Keyword: "手机", Title: "智能手机", PriceCents: maxReasonableSampleCents + 1},
		{ItemID: "noise", Keyword: "手机", Title: "手机壳", PriceCents: 9000},
		{ItemID: "mismatch", Keyword: "手机", Title: "保温杯", PriceCents: 9000},
		{ItemID: "keep-1", Keyword: "手机", Title: "智能手机", PriceCents: 10000},
		{ItemID: "keep-2", Title: "智能手机", PriceCents: maxReasonableSampleCents},
	}
	// got 是按原存储顺序保留的样本价格。
	got := cleanStaleSamples(samples, "手机", "self")
	// want 是两条有效样本的原始顺序。
	want := []int64{10000, maxReasonableSampleCents}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("样本清洗结果不符: got=%v want=%v", got, want)
	}
	if samples[7].Keyword != "" {
		t.Fatal("清洗不得在入参切片上补写关键词")
	}
}

// TestCleanStaleSamplesCapsAtThirty 验证有效样本超过三十条时仅保留前三十条，且空输入返回非 nil 切片。
func TestCleanStaleSamplesCapsAtThirty(t *testing.T) {
	// samples 构造四十条完全有效的同关键词样本。
	samples := make([]MarketSample, 0, 40)
	// index 是当前样本序号，同时形成可辨认的递增价格。
	for index := 0; index < 40; index++ {
		samples = append(samples, MarketSample{Keyword: "手机", Title: "智能手机", PriceCents: int64(10000 + index)})
	}
	// got 是截断后的有效价格。
	got := cleanStaleSamples(samples, "手机", "")
	if len(got) != MaxMarketDenoiseSamples || got[0] != 10000 || got[29] != 10029 {
		t.Fatalf("样本三十条上限或顺序不符: len=%d got=%v", len(got), got)
	}
	// empty 必须是非 nil 空切片，满足序列化契约。
	empty := cleanStaleSamples(nil, "手机", "")
	if empty == nil || len(empty) != 0 {
		t.Fatalf("空清洗结果必须非 nil: %#v", empty)
	}
}

// TestComputeLadderRungsModesAndFormulas 验证 n=0、n=7、n=8 双模式、锚点校准及鲁棒公式的精确整数结果。
func TestComputeLadderRungsModesAndFormulas(t *testing.T) {
	// sevenPrices 是七条中位数为一万元分的回退样本。
	sevenPrices := []int64{7000, 8000, 9000, 10000, 11000, 12000, 13000}
	// uniformRobust 是八条同价样本，sigma 收敛到 100 分。
	uniformRobust := []int64{10000, 10000, 10000, 10000, 10000, 10000, 10000, 10000}
	// tests 覆盖冷启动、买家校准、鲁棒离散扣减与低锚点 base 限制。
	tests := []struct {
		// name 是子测试名称。
		name string
		// prices 是已清洗样本价格。
		prices []int64
		// buyerMax 是买家最高出价（分）。
		buyerMax int64
		// wantMode 是预期模式编码。
		wantMode string
		// wantAnchor 是预期校准锚点（分）。
		wantAnchor int64
		// wantPrices 是预期三档目标价。
		wantPrices []int64
	}{
		{name: "零样本冷启动", prices: nil, wantMode: StaleModeFallback, wantAnchor: 10000, wantPrices: []int64{9800, 9550, 9250}},
		{name: "零样本买家中点校准", prices: nil, buyerMax: 6000, wantMode: StaleModeFallback, wantAnchor: 8000, wantPrices: []int64{9800, 9550, 9250}},
		{name: "七样本回退且校准锚点", prices: sevenPrices, buyerMax: 8000, wantMode: StaleModeFallback, wantAnchor: 9000, wantPrices: []int64{9800, 9550, 9250}},
		{name: "八样本鲁棒精确公式", prices: uniformRobust, wantMode: StaleModeRobust, wantAnchor: 10000, wantPrices: []int64{9890, 9720, 9440}},
		{name: "低锚点受三倍sigma约束", prices: []int64{8000, 8000, 8000, 8000, 8000, 8000, 8000, 8000}, wantMode: StaleModeRobust, wantAnchor: 8000, wantPrices: []int64{9590, 9420, 9140}},
	}
	// testCase 是当前公式场景。
	for _, testCase := range tests {
		// t.Run 以公式场景名称运行独立子测试。
		t.Run(testCase.name, func(t *testing.T) {
			// mode、anchor、rungs 是纯函数返回的模式、校准锚点与阶梯。
			mode, anchor, rungs := computeLadderRungs(10000, 5000, testCase.prices, testCase.buyerMax)
			if mode != testCase.wantMode || anchor != testCase.wantAnchor {
				t.Fatalf("模式或锚点不符: mode=%q anchor=%d", mode, anchor)
			}
			// gotPrices 提取实际目标价便于逐值比较。
			gotPrices := make([]int64, 0, len(rungs))
			// rung 是当前输出档位。
			for _, rung := range rungs {
				gotPrices = append(gotPrices, rung.TargetPriceCents)
			}
			if !reflect.DeepEqual(gotPrices, testCase.wantPrices) {
				t.Fatalf("阶梯目标价不符: got=%v want=%v", gotPrices, testCase.wantPrices)
			}
			if rungs[0].AfterDays != 3 || rungs[1].AfterDays != 7 || rungs[2].AfterDays != 14 {
				t.Fatalf("档位等待天数不符: %+v", rungs)
			}
			// index、rung 是当前输出档位下标与档位事实，用于核对原阶梯序号。
			for index, rung := range rungs {
				if rung.Level != index+1 {
					t.Fatalf("档位序号必须保留原序号: %+v", rungs)
				}
			}
		})
	}
}

// TestComputeLadderRungsEvenMedianAndLowAnchorGuard 验证偶数中位数、MAD 与 sigma 过大时 lowAnchor 仅下降一分。
func TestComputeLadderRungsEvenMedianAndLowAnchorGuard(t *testing.T) {
	// prices 的偶数中位数为 5050，MAD 为 4950，换算 sigma 为 7334，触发防乘法下溢分支。
	prices := []int64{100, 100, 100, 100, 10000, 10000, 10000, 10000}
	// mode、anchor、rungs 保存鲁棒公式结果。
	mode, anchor, rungs := computeLadderRungs(10000, 1, prices, 0)
	if mode != StaleModeRobust || anchor != 5050 {
		t.Fatalf("偶数中位数或模式不符: mode=%q anchor=%d", mode, anchor)
	}
	if len(rungs) == 0 || rungs[0].TargetPriceCents != 5547 {
		t.Fatalf("lowAnchor 防下溢公式不符: %+v", rungs)
	}
}

// TestComputeLadderRungsFloorAndNoSpace 验证有效底价钳位、FloorHit、单调性与无空间时非 nil 空阶梯。
func TestComputeLadderRungsFloorAndNoSpace(t *testing.T) {
	// mode、anchor、rungs 计算有效底价 9600 分时的三档结果。
	mode, anchor, rungs := computeLadderRungs(10000, 9600, nil, 0)
	if mode != StaleModeFallback || anchor != 10000 || len(rungs) != 3 {
		t.Fatalf("底价场景基本结果不符: mode=%q anchor=%d rungs=%+v", mode, anchor, rungs)
	}
	// wantPrices 与 wantDiscounts 是精确钳位后的价格和累计降幅。
	wantPrices, wantDiscounts := []int64{9800, 9600, 9600}, []int64{200, 400, 400}
	// index 是当前档位下标。
	for index := range rungs {
		if rungs[index].TargetPriceCents != wantPrices[index] || rungs[index].DiscountBps != wantDiscounts[index] {
			t.Fatalf("底价钳位或降幅不符: %+v", rungs)
		}
		if index > 0 && rungs[index].TargetPriceCents > rungs[index-1].TargetPriceCents {
			t.Fatalf("目标价必须单调非递增: %+v", rungs)
		}
	}
	if rungs[0].FloorHit || !rungs[1].FloorHit || !rungs[2].FloorHit {
		t.Fatalf("FloorHit 必须只标记原始候选跌破底价的档位: %+v", rungs)
	}
	// nearFloorRungs 验证最小步长靠近底价时收紧为剩余空间。
	_, _, nearFloorRungs := computeLadderRungs(10000, 9990, nil, 0)
	if len(nearFloorRungs) != 3 || nearFloorRungs[0].TargetPriceCents != 9990 || nearFloorRungs[0].DiscountBps != 10 {
		t.Fatalf("近底价最小步长不符: %+v", nearFloorRungs)
	}
	// blockedRungs 是参考价等于有效底价时的非 nil 空结果。
	_, _, blockedRungs := computeLadderRungs(10000, 10000, nil, 0)
	if blockedRungs == nil || len(blockedRungs) != 0 {
		t.Fatalf("无空间阶梯必须是非 nil 空切片: %#v", blockedRungs)
	}
}

// TestComputeManagedTargetExactBoundaries 验证托管目标价的空阶梯回退、bps 归一、底价钳位与无安全空间。
func TestComputeManagedTargetExactBoundaries(t *testing.T) {
	// tests 的期望严格对应定稿中的整数公式，不用浮点近似。
	tests := []struct {
		// name 是子测试名称。
		name string
		// ref 是参考价（分）。
		ref int64
		// floor 是硬底价（分）。
		floor int64
		// bps 是单次降幅参数。
		bps int64
		// rungs 是首档期望来源。
		rungs []LadderRung
		// want 是精确目标价。
		want int64
	}{
		{name: "空阶梯按最小步长与3 percent", ref: 10000, floor: 8000, bps: 300, want: 9700},
		{name: "首档高于单次下限取单次下限", ref: 10000, floor: 8000, bps: 300, rungs: []LadderRung{{TargetPriceCents: 9800}}, want: 9700},
		{name: "bps500", ref: 10000, floor: 8000, bps: 500, rungs: []LadderRung{{TargetPriceCents: 9800}}, want: 9500},
		{name: "bps1按定稿公式", ref: 10000, floor: 8000, bps: 1, rungs: []LadderRung{{TargetPriceCents: 9800}}, want: 9800},
		{name: "bps0归一500", ref: 10000, floor: 8000, bps: 0, rungs: []LadderRung{{TargetPriceCents: 9800}}, want: 9500},
		{name: "bps501归一500", ref: 10000, floor: 8000, bps: 501, rungs: []LadderRung{{TargetPriceCents: 9800}}, want: 9500},
		{name: "负bps归一500", ref: 10000, floor: 8000, bps: -1, rungs: []LadderRung{{TargetPriceCents: 9800}}, want: 9500},
		{name: "目标跌破底价后托底", ref: 10000, floor: 9750, bps: 500, rungs: []LadderRung{{TargetPriceCents: 9000}}, want: 9750},
		{name: "非法首档回退最小步长", ref: 10000, floor: 8000, bps: 500, rungs: []LadderRung{{TargetPriceCents: 10000}}, want: 9500},
		{name: "参考价等于底价无空间", ref: 10000, floor: 10000, bps: 300, want: 0},
		{name: "参考价非正无空间", ref: 0, floor: 1, bps: 300, want: 0},
		{name: "底价非正无空间", ref: 10000, floor: 0, bps: 300, want: 0},
	}
	// testCase 是当前目标价边界。
	for _, testCase := range tests {
		// t.Run 以边界名称运行独立子测试。
		t.Run(testCase.name, func(t *testing.T) {
			// got 是纯函数实际目标价。
			got := ComputeManagedTarget(testCase.ref, testCase.floor, testCase.bps, testCase.rungs)
			if got != testCase.want {
				t.Fatalf("托管目标价不符: got=%d want=%d", got, testCase.want)
			}
			if got != 0 && (got < testCase.floor || got >= testCase.ref) {
				t.Fatalf("有效目标价必须位于硬底价与参考价之间: got=%d", got)
			}
		})
	}
}

// TestExtractBuyerMaxOfferStrongAnchors 验证四类强锚点、小数转分、单条与全局最大值以及全部反例。
func TestExtractBuyerMaxOfferStrongAnchors(t *testing.T) {
	// positiveCases 覆盖四种正则和两位以内小数。
	positiveCases := map[string]int64{
		"¥180": 18000, "￥180.50": 18050, "180元出": 18000, "180.5元带走": 18050,
		"出价180": 18000, "预算大概180元": 18000, "180元左右": 18000, "180块以内": 18000,
	}
	// message、want 分别是当前正例文本与预期分值。
	for message, want := range positiveCases {
		// got 是单条消息的最高可靠出价。
		got := extractBuyerMaxOffer([]string{message})
		if got != want {
			t.Errorf("强锚点金额不符: message=%q got=%d want=%d", message, got, want)
		}
	}
	// negativeMessages 均不含强锚点，不得把差额、年份、年限或电话号码当作报价。
	negativeMessages := []string{"便宜50", "便宜50块", "用了3年", "2023款", "微信13800138000"}
	// message 是当前反例文本。
	for _, message := range negativeMessages {
		// got 是反例消息提取出的最高报价，强锚点缺失时必须为零。
		if got := extractBuyerMaxOffer([]string{message}); got != 0 {
			t.Errorf("反例不得产生出价: message=%q got=%d", message, got)
		}
	}
	// combined 同时包含低价、高价与超上限金额，全局只取合法最高价。
	combined := []string{"出价100，也可以¥180", "180.5元带走", "出价100000", "出价100000.01"}
	// got 是组合消息中的最高合法报价，超上限金额不得参与竞争。
	if got := extractBuyerMaxOffer(combined); got != 10000000 {
		t.Fatalf("全局最高价与十万分上限不符: got=%d", got)
	}
	// got 是单一超上限报价的提取结果，可靠信号边界外必须归零。
	if got := extractBuyerMaxOffer([]string{"出价100000.01"}); got != 0 {
		t.Fatalf("超过十万元分的报价必须剔除: got=%d", got)
	}
}

// TestCollectBuyerQuestionsLimits 验证只读前二十条原始消息、单条八十字符、累计一千二百字符与非 nil 空结果。
func TestCollectBuyerQuestionsLimits(t *testing.T) {
	// longMessages 含二十条各 100 字符的消息，预算只允许前十五条完整纳入。
	longMessages := make([]string, 0, 20)
	// index 是当前原始消息序号。
	for index := 0; index < 20; index++ {
		longMessages = append(longMessages, strings.Repeat("问", 100))
	}
	// got 是按八十字符截断后再受总预算约束的提问。
	got := collectBuyerQuestions(longMessages)
	if len(got) != 15 {
		t.Fatalf("一千二百字符预算应保留十五条: len=%d", len(got))
	}
	// usedRunes 是最终问题累计字符数。
	usedRunes := 0
	// question 是当前整理后的提问。
	for _, question := range got {
		if utf8.RuneCountInString(question) != 80 {
			t.Fatalf("单条提问必须截到八十字符: %d", utf8.RuneCountInString(question))
		}
		usedRunes += utf8.RuneCountInString(question)
	}
	if usedRunes != 1200 {
		t.Fatalf("累计提问预算不符: %d", usedRunes)
	}
	// rawLimitMessages 前二十条只有第一条非空，第二十一条不得被补足进来。
	rawLimitMessages := make([]string, 21)
	rawLimitMessages[0] = " 第一条提问 "
	rawLimitMessages[20] = "第二十一条不得读取"
	// limited 是严格限定原始前二十条后的结果。
	limited := collectBuyerQuestions(rawLimitMessages)
	if !reflect.DeepEqual(limited, []string{"第一条提问"}) {
		t.Fatalf("原始前二十条边界不符: %#v", limited)
	}
	// empty 必须是非 nil 空切片。
	empty := collectBuyerQuestions(nil)
	if empty == nil || len(empty) != 0 {
		t.Fatalf("空提问结果必须非 nil: %#v", empty)
	}
}

// TestStaleAdviceColdStartAndPolicyFloor 验证冷启动输出、擦亮只读、压货天数与已存策略抬高有效底价。
func TestStaleAdviceColdStartAndPolicyFloor(t *testing.T) {
	// fixture 是未配置文本模型的冷启动夹具。
	fixture := newFakeStaleFixture(t, nil)
	fixture.facts.buyerMessages = []string{"出价98", "还能便宜吗"}
	// result、err 保存建议结果与调用故障。
	// nilCtx 是刻意保持为 nil 的上下文变量，用于验证被测方法的空上下文兜底分支并避免字面量 nil 触发 SA1012。
	var nilCtx context.Context
	// result、err 保存空上下文下滞销阶梯建议的结果与错误。
	result, err := fixture.service.StaleAdvice(nilCtx, 7, 11)
	if err != nil {
		t.Fatalf("冷启动建议失败: %v", err)
	}
	if result.Mode != StaleModeFallback || result.SampleCount != 0 || result.AnchorPriceCents != 9900 || result.BuyerMaxOfferCents != 9800 {
		t.Fatalf("冷启动信号不符: %+v", result)
	}
	if result.PressureDays != 5 || !result.PolishEnabled || result.LastPolishAt != 12345 || result.LastPolishDate != "2026-12-30" {
		t.Fatalf("压货或擦亮只读字段不符: %+v", result)
	}
	if !result.CanReprice || result.TextSource != AdviceTextSourceRule || result.AINote != "未配置文本模型，已使用规则说明" {
		t.Fatalf("规则降级状态不符: %+v", result)
	}
	if fixture.facts.polishCalls != 1 || fixture.samples.gotLimit != 60 || fixture.facts.buyerMessageLimit != 30 {
		t.Fatalf("本地只读查询次数或上限不符: polish=%d sampleLimit=%d messageLimit=%d", fixture.facts.polishCalls, fixture.samples.gotLimit, fixture.facts.buyerMessageLimit)
	}
	if !strings.Contains(result.Summary, "98.00") {
		t.Fatalf("白名单内买家出价应写入规则摘要: %q", result.Summary)
	}
	// raisedFixture 验证最低托管价高于冻结底价时，后两档被钳到 9600 分。
	raisedFixture := newFakeStaleFixture(t, nil)
	raisedFixture.policies.err = nil
	raisedFixture.policies.view.Policy.MinPriceCents = 9600
	raisedFixture.policies.view.Policy.MaxSingleDropBps = 999
	// raised、raisedErr 保存策略抬高后的建议。
	raised, raisedErr := raisedFixture.service.StaleAdvice(context.Background(), 7, 11)
	if raisedErr != nil {
		t.Fatalf("策略联动建议失败: %v", raisedErr)
	}
	if raised.EffectiveFloorCents != 9600 || raised.Rungs[1].TargetPriceCents != 9600 || !raised.Rungs[1].FloorHit {
		t.Fatalf("策略最低价未抬高有效底价: %+v", raised)
	}
}

// TestStaleAdviceRuleSummaryHidesOutsideBuyerOffer 验证买家出价不在白名单时规则摘要只描述信号而不暴露具体金额。
func TestStaleAdviceRuleSummaryHidesOutsideBuyerOffer(t *testing.T) {
	// fixture 的买家出价为 8000 分，不属于参考价或回退档位目标价。
	fixture := newFakeStaleFixture(t, nil)
	fixture.facts.buyerMessages = []string{"出价80"}
	// result、err 保存规则摘要结果。
	result, err := fixture.service.StaleAdvice(context.Background(), 7, 11)
	if err != nil {
		t.Fatalf("规则建议失败: %v", err)
	}
	if !strings.Contains(result.Summary, "参考近期买家出价信号校准") || strings.Contains(result.Summary, "80.00") {
		t.Fatalf("白名单外出价不得写入摘要: %q", result.Summary)
	}
}

// TestStaleAdvicePreflightErrors 验证采购单、身份、底价、策略及本地只读端口错误全部按序透传。
func TestStaleAdvicePreflightErrors(t *testing.T) {
	// sentinel 是用于区分普通存储故障的固定错误。
	sentinel := errors.New("本地读取失败")
	// tests 每项只改变一个前置事实或端口故障。
	tests := []struct {
		// name 是子测试名称。
		name string
		// prepare 在独立夹具上注入当前故障。
		prepare func(*fakeStaleFixture)
		// want 是必须透传或映射出的哨兵。
		want error
	}{
		{name: "采购单不存在", prepare: func(f *fakeStaleFixture) { f.facts.purchaseErr = ErrPurchaseNotFound }, want: ErrPurchaseNotFound},
		{name: "非listed", prepare: func(f *fakeStaleFixture) { f.facts.purchase.Status = "sold" }, want: ErrListedPurchaseNotListed},
		{name: "空上架账号", prepare: func(f *fakeStaleFixture) { f.facts.purchase.ListedCookieID = " " }, want: ErrListedPurchaseNotListed},
		{name: "空商品标识", prepare: func(f *fakeStaleFixture) { f.facts.purchase.ListedItemID = " " }, want: ErrListedItemIDMissing},
		{name: "无底价", prepare: func(f *fakeStaleFixture) { f.facts.floorErr = ErrNoFloor }, want: ErrNoFloor},
		{name: "底价非正", prepare: func(f *fakeStaleFixture) { f.facts.floorCents = 0 }, want: ErrListedRepriceInvalidFloor},
		{name: "策略查询失败", prepare: func(f *fakeStaleFixture) { f.policies.err = sentinel }, want: sentinel},
		{name: "参考价查询失败", prepare: func(f *fakeStaleFixture) { f.facts.referenceErr = sentinel }, want: sentinel},
		{name: "擦亮查询失败", prepare: func(f *fakeStaleFixture) { f.facts.polishErr = sentinel }, want: sentinel},
		{name: "样本查询失败", prepare: func(f *fakeStaleFixture) { f.samples.listErr = sentinel }, want: sentinel},
		{name: "买家消息查询失败", prepare: func(f *fakeStaleFixture) { f.facts.buyerMessagesErr = sentinel }, want: sentinel},
	}
	// testCase 是当前前置错误场景。
	for _, testCase := range tests {
		// t.Run 以错误名称运行独立子测试。
		t.Run(testCase.name, func(t *testing.T) {
			// fixture 是本场景独占夹具，避免故障串扰。
			fixture := newFakeStaleFixture(t, &fakeStaleTextAI{})
			testCase.prepare(fixture)
			// err 是服务应透传的错误。
			_, err := fixture.service.StaleAdvice(context.Background(), 7, 11)
			if !errors.Is(err, testCase.want) {
				t.Fatalf("前置错误不符: got=%v want=%v", err, testCase.want)
			}
			if fixture.textAI.summaryCalls != 0 {
				t.Fatal("任何前置失败都不得调用文本模型")
			}
		})
	}
}

// TestStaleAdviceBlankTitleAndReferenceCap 验证空标题不读样本以及异常大参考价防御截断。
func TestStaleAdviceBlankTitleAndReferenceCap(t *testing.T) {
	// blankFixture 使用空白标题，不应调用样本仓储。
	blankFixture := newFakeStaleFixture(t, nil)
	blankFixture.facts.purchase.Title = " \t\n "
	// blankResult、blankErr 保存空关键词建议。
	blankResult, blankErr := blankFixture.service.StaleAdvice(context.Background(), 7, 11)
	if blankErr != nil {
		t.Fatalf("空标题建议失败: %v", blankErr)
	}
	if blankFixture.samples.listCalls != 0 || blankResult.SampleCount != 0 || blankResult.Mode != StaleModeFallback {
		t.Fatalf("空关键词必须直接走零样本回退: calls=%d result=%+v", blankFixture.samples.listCalls, blankResult)
	}
	// cappedFixture 注入超过合理上限的参考价，输出与公式必须使用截断值。
	cappedFixture := newFakeStaleFixture(t, nil)
	cappedFixture.facts.referenceCents = maxReasonableSampleCents + 12345
	// cappedResult、cappedErr 保存参考价截断结果。
	cappedResult, cappedErr := cappedFixture.service.StaleAdvice(context.Background(), 7, 11)
	if cappedErr != nil {
		t.Fatalf("大参考价建议失败: %v", cappedErr)
	}
	if cappedResult.ReferencePriceCents != maxReasonableSampleCents {
		t.Fatalf("参考价未截断: %d", cappedResult.ReferencePriceCents)
	}
}

// TestStaleAdviceNoSafeSpaceSkipsAI 验证参考价不高于有效底价或非正时返回 200 语义、非 nil 空阶梯且不调用 AI。
func TestStaleAdviceNoSafeSpaceSkipsAI(t *testing.T) {
	// tests 覆盖等于底价、低于底价与参考价非正三种形态。
	tests := []struct {
		// name 是子测试名称。
		name string
		// referenceCents 是注入参考价。
		referenceCents int64
		// floorCents 是注入冻结底价。
		floorCents int64
	}{
		{name: "等于底价", referenceCents: 6000, floorCents: 6000},
		{name: "低于底价", referenceCents: 5000, floorCents: 6000},
		{name: "参考价非正", referenceCents: 0, floorCents: 6000},
	}
	// testCase 是当前无安全空间场景。
	for _, testCase := range tests {
		// t.Run 以无空间原因运行独立子测试。
		t.Run(testCase.name, func(t *testing.T) {
			// textAI 记录模型是否被错误调用。
			textAI := &fakeStaleTextAI{}
			// fixture 是独立无空间夹具。
			fixture := newFakeStaleFixture(t, textAI)
			fixture.facts.referenceCents = testCase.referenceCents
			fixture.facts.floorCents = testCase.floorCents
			// result、err 保存无空间结果。
			result, err := fixture.service.StaleAdvice(context.Background(), 7, 11)
			if err != nil {
				t.Fatalf("无安全空间必须返回 nil error: %v", err)
			}
			if result.CanReprice || result.Rungs == nil || len(result.Rungs) != 0 || result.TextSource != AdviceTextSourceRule {
				t.Fatalf("无空间结果契约不符: %+v", result)
			}
			if textAI.summaryCalls != 0 || result.AINote != "参考价未高于有效底价，未调用模型" {
				t.Fatalf("无空间不得调用模型: calls=%d note=%q", textAI.summaryCalls, result.AINote)
			}
		})
	}
}

// TestStaleAdviceAIWhitelistAndPromptPrivacy 验证白名单通过、空金额集、越界金额、非目标底价、超长与敏感错误回退。
func TestStaleAdviceAIWhitelistAndPromptPrivacy(t *testing.T) {
	// secretAIError 是绝不能进入用户结果的模拟敏感错误原文。
	secretAIError := errors.New("SECRET_AI_TOKEN_AND_INTERNAL_URL")
	// tests 每项定义一个模型输出或故障及预期文本来源。
	tests := []struct {
		// name 是子测试名称。
		name string
		// summary 是模型原始摘要。
		summary string
		// aiErr 是模型调用故障。
		aiErr error
		// wantSource 是预期摘要来源。
		wantSource string
	}{
		{name: "参考价与档位价通过", summary: "建议 98 元，保留参考价 100 元", wantSource: AdviceTextSourceAI},
		{name: "无金额文本回退", summary: "建议尽快出售", wantSource: AdviceTextSourceRule},
		{name: "白名单外金额回退", summary: "建议 97 元", wantSource: AdviceTextSourceRule},
		{name: "非目标价底价回退", summary: "可以参考 61.23 元", wantSource: AdviceTextSourceRule},
		{name: "超六百字符回退", summary: strings.Repeat("好", 601) + " 98 元", wantSource: AdviceTextSourceRule},
		{name: "模型敏感错误回退", summary: "", aiErr: secretAIError, wantSource: AdviceTextSourceRule},
	}
	// testCase 是当前白名单场景。
	for _, testCase := range tests {
		// t.Run 以白名单场景名称运行独立子测试。
		t.Run(testCase.name, func(t *testing.T) {
			// textAI 返回当前模型文本并捕获提示词。
			textAI := &fakeStaleTextAI{summary: testCase.summary, summaryErr: testCase.aiErr}
			// fixture 使用一个不会成为档位目标价的 6123 分底价。
			fixture := newFakeStaleFixture(t, textAI)
			fixture.facts.floorCents = 6123
			// result、err 保存摘要采用或回退结果。
			result, err := fixture.service.StaleAdvice(context.Background(), 7, 11)
			if err != nil {
				t.Fatalf("模型异常不得让建议失败: %v", err)
			}
			if result.TextSource != testCase.wantSource {
				t.Fatalf("摘要来源不符: got=%q want=%q summary=%q", result.TextSource, testCase.wantSource, result.Summary)
			}
			if strings.Contains(result.AINote, secretAIError.Error()) || strings.Contains(result.Summary, secretAIError.Error()) {
				t.Fatal("模型原始敏感错误不得进入摘要或 AINote")
			}
			// promptJSON 是捕获提示词的序列化形式，用于字段名与数值双重防泄漏断言。
			promptJSON, marshalErr := json.Marshal(textAI.summaryPrompt)
			if marshalErr != nil {
				t.Fatalf("序列化摘要提示失败: %v", marshalErr)
			}
			// promptText 是便于子串检查的提示词文本。
			promptText := string(promptJSON)
			// forbidden 是提示词中禁止出现的字段标签与成本语义。
			for _, forbidden := range []string{"floor", "buy_price", "cost", "Floor", "BuyPrice", "Cost", "底价", "成本", "买入价", "利润", "6123"} {
				if strings.Contains(promptText, forbidden) {
					t.Fatalf("摘要提示词包含禁止字段或底价数值 %q: %s", forbidden, promptText)
				}
			}
			if textAI.summaryCalls != 1 {
				t.Fatalf("每次建议最多调用一次模型: %d", textAI.summaryCalls)
			}
			if textAI.summaryPrompt.BuyerQuestions == nil || !reflect.DeepEqual(textAI.summaryPrompt.AllowedPricesCents, []int64{10000, 9800, 9550, 9250}) {
				t.Fatalf("摘要白名单或提问切片契约不符: %+v", textAI.summaryPrompt)
			}
			if testCase.wantSource == AdviceTextSourceRule {
				if !summaryPricesAllowed(result.Summary, textAI.summaryPrompt.AllowedPricesCents) {
					t.Fatalf("规则摘要自身也必须通过价格白名单: %q", result.Summary)
				}
			}
		})
	}
}

// TestSummaryPricesAllowedRejectsEmptyWhitelistAndBlankText 验证空白摘要与空金额集合始终被拒绝。
func TestSummaryPricesAllowedRejectsEmptyWhitelistAndBlankText(t *testing.T) {
	if summaryPricesAllowed("建议 98 元", []int64{}) {
		t.Fatal("空白名单不得放行任何模型金额")
	}
	if summaryPricesAllowed("  ", []int64{9800}) {
		t.Fatal("空白摘要不得通过白名单")
	}
}

// TestNewStaleAdviceServiceValidation 验证必填端口拒绝、可选模型与默认时钟回退。
func TestNewStaleAdviceServiceValidation(t *testing.T) {
	// fixture 提供全部合法依赖。
	fixture := newFakeStaleFixture(t, nil)
	// service、err 保存缺失采购事实端口时的构造结果与校验错误。
	if service, err := NewStaleAdviceService(nil, fixture.samples, fixture.policies, nil, nil); err == nil || service != nil {
		t.Fatalf("nil facts 必须拒绝: service=%v err=%v", service, err)
	}
	// service、err 保存缺失市场样本端口时的构造结果与校验错误。
	if service, err := NewStaleAdviceService(fixture.facts, nil, fixture.policies, nil, nil); err == nil || service != nil {
		t.Fatalf("nil samples 必须拒绝: service=%v err=%v", service, err)
	}
	// service、err 保存缺失策略端口时的构造结果与校验错误。
	if service, err := NewStaleAdviceService(fixture.facts, fixture.samples, nil, nil, nil); err == nil || service != nil {
		t.Fatalf("nil policies 必须拒绝: service=%v err=%v", service, err)
	}
	// service、err 验证 nil 文本模型与 nil 时钟均可构造。
	service, err := NewStaleAdviceService(fixture.facts, fixture.samples, fixture.policies, nil, nil)
	if err != nil || service == nil || service.now == nil || service.now() <= 0 {
		t.Fatalf("默认时钟或可选模型回退不符: service=%v err=%v", service, err)
	}
}
