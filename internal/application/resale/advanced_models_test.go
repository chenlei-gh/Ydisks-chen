package resale

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// advNewTestService 构造固定时钟的进阶模型只读服务，成本与明细端口均由测试内存替身提供。
func advNewTestService(t *testing.T, store *fakeAdvStore, costs *fakeBriefCosts) *AdvancedModelsService {
	t.Helper()
	// service 是固定业务时刻的只读服务；err 只表示必需端口是否完成装配。
	service, err := NewAdvancedModelsService(store, costs, func() int64 { return fakeBriefNowUnix })
	if err != nil {
		t.Fatalf("构造进阶模型服务失败: %v", err)
	}
	return service
}

// advConcession 用一万元期望价构造整数 bps 让幅样本，便于测试独立手算而不复用实现 helper。
func advConcession(category string, concessionBps int64) CategorySaleSample {
	return CategorySaleSample{Category: category, ExpectedPriceCents: 10000, AmountCents: 10000 - concessionBps}
}

// TestAdvancedModelsGateLockedBelowThirty 验证 29 单硬门槛下三模型 locked、空数组和零明细读取，并验证 30 单解锁。
func TestAdvancedModelsGateLockedBelowThirty(t *testing.T) {
	// lockedStore 只有 29 笔未退货成交，任何明细接口都不应被调用。
	lockedStore := &fakeAdvStore{unreturnedSales: 29}
	// lockedService 的 costs 也不应在锁定分支读取。
	lockedService := advNewTestService(t, lockedStore, &fakeBriefCosts{})
	// snapshot 是门槛以下的只读快照。
	snapshot, err := lockedService.GetAdvancedModelsSnapshot(context.Background(), 1)
	if err != nil {
		t.Fatalf("锁定快照读取失败: %v", err)
	}
	if snapshot.GateReached || snapshot.UnreturnedSales != 29 || snapshot.RequiredSales != AdvancedModelMinUnreturnedSales || snapshot.Truncated {
		t.Fatalf("门槛字段错误: %+v", snapshot)
	}
	// lockedReason 是三个模型共享的精确锁定说明。
	lockedReason := "未退货成交仅 29 笔，满 30 笔后解锁进阶模型观察"
	if snapshot.JamesStein.Status != "locked" || snapshot.MVT.Status != "locked" || snapshot.Kelly.Status != "locked" {
		t.Fatalf("29 单必须锁定三个模型: %+v", snapshot)
	}
	if snapshot.JamesStein.Reason != lockedReason || snapshot.MVT.Reason != lockedReason || snapshot.Kelly.Reason != lockedReason {
		t.Fatalf("锁定说明错误: JS=%q MVT=%q Kelly=%q", snapshot.JamesStein.Reason, snapshot.MVT.Reason, snapshot.Kelly.Reason)
	}
	if snapshot.JamesStein.Items == nil || len(snapshot.JamesStein.Items) != 0 || snapshot.MVT.Items == nil || len(snapshot.MVT.Items) != 0 || snapshot.Kelly.Items == nil || len(snapshot.Kelly.Items) != 0 {
		t.Fatalf("锁定模型 Items 必须为非 nil 空切片: %+v", snapshot)
	}
	if snapshot.MVT.SwitchCostCents != 0 || snapshot.Kelly.HardCapConfigured || snapshot.Kelly.HardCapCents != 0 {
		t.Fatalf("锁定分支不得产生派生金额或配置: %+v", snapshot)
	}
	if lockedStore.liquidityCalls != 0 || lockedStore.concessionCalls != 0 || lockedStore.profitCalls != 0 || lockedStore.listedCalls != 0 {
		t.Fatalf("锁定分支不得读取任何明细: km=%d concession=%d profit=%d listed=%d", lockedStore.liquidityCalls, lockedStore.concessionCalls, lockedStore.profitCalls, lockedStore.listedCalls)
	}
	if len(snapshot.Warnings) != 1 || snapshot.Warnings[0] != advModelReadonlyWarning {
		t.Fatalf("锁定分支只保留固定只读声明: %v", snapshot.Warnings)
	}
	// payload 验证 JSON 中三个 items 都编码为 [] 而不是 null。
	payload, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatalf("快照 JSON 序列化失败: %v", err)
	}
	// normalizedPayload 统一 DTO 默认字段名的大小写，只用于核对三个 items 均为空数组。
	normalizedPayload := bytes.ToLower(payload)
	if bytes.Count(normalizedPayload, []byte("\"items\":[]")) != 3 || bytes.Contains(normalizedPayload, []byte("\"items\":null")) {
		t.Fatalf("锁定 Items JSON 必须为三个空数组: %s", payload)
	}
	// unlockedStore 达到 30 笔，四个明细接口应各读取一次。
	unlockedStore := &fakeAdvStore{unreturnedSales: 30}
	// unlockedService 使用成本未配置回退，验证不会阻塞解锁。
	unlockedService := advNewTestService(t, unlockedStore, &fakeBriefCosts{})
	// unlocked 是达门槛后的快照。
	unlocked, err := unlockedService.GetAdvancedModelsSnapshot(context.Background(), 1)
	if err != nil || !unlocked.GateReached || unlocked.UnreturnedSales != 30 {
		t.Fatalf("30 单必须解锁: snapshot=%+v err=%v", unlocked, err)
	}
	if unlockedStore.liquidityCalls != 1 || unlockedStore.concessionCalls != 1 || unlockedStore.profitCalls != 1 || unlockedStore.listedCalls != 1 {
		t.Fatalf("解锁后四个明细接口应各调用一次: km=%d concession=%d profit=%d listed=%d", unlockedStore.liquidityCalls, unlockedStore.concessionCalls, unlockedStore.profitCalls, unlockedStore.listedCalls)
	}
	// invalidService 复用只读端口验证用户身份输入。
	invalidService := advNewTestService(t, &fakeAdvStore{}, &fakeBriefCosts{})
	_, err = invalidService.GetAdvancedModelsSnapshot(context.Background(), 0)
	briefAssertValidation(t, err)
	// countErr 验证门槛查询错误原样向上传递。
	countErr := errors.New("count-secret")
	// failingStore 只注入门槛计数故障。
	failingStore := &fakeAdvStore{countErr: countErr}
	// failingService 是门槛读取失败服务。
	failingService := advNewTestService(t, failingStore, &fakeBriefCosts{})
	if _, err = failingService.GetAdvancedModelsSnapshot(context.Background(), 1); !errors.Is(err, countErr) {
		t.Fatalf("门槛查询错误应原样返回: %v", err)
	}
}

// TestAdvancedModelsWarningsOrderAndTruncation 验证空类目、KM 窗口、截断与只读声明的固定顺序。
func TestAdvancedModelsWarningsOrderAndTruncation(t *testing.T) {
	// store 同时满足空类目、500 条已售 KM 观测与在售样本截断。
	store := &fakeAdvStore{
		unreturnedSales: 30,
		concessionRows:  []CategorySaleSample{{Category: " "}, advConcession("手机", 1000)},
		listedRows:      []ListedCandidateRow{},
		totalListed:     1,
		kmRows:          make([]LiquidityRow, AdvancedModelLiquidityBranchLimit),
	}
	// service 是组合 warning 场景服务。
	service := advNewTestService(t, store, &fakeBriefCosts{})
	// snapshot 是完整 warning 顺序结果。
	snapshot, err := service.GetAdvancedModelsSnapshot(context.Background(), 1)
	if err != nil {
		t.Fatalf("组合 warning 快照失败: %v", err)
	}
	// wantWarnings 是路线图规定的未分类、KM、截断、只读声明顺序。
	wantWarnings := []string{
		"部分成交缺少类目，未纳入品类级收缩与仓位分组",
		"周转观测取自最近最多 500 笔已售及 500 条右删失观测，非全量历史",
		"部分明细样本已达单次读取上限，模型结果基于已截取样本计算",
		advModelReadonlyWarning,
	}
	if !snapshot.Truncated || !reflect.DeepEqual(snapshot.Warnings, wantWarnings) {
		t.Fatalf("warning 顺序或截断标志错误: truncated=%t warnings=%v", snapshot.Truncated, snapshot.Warnings)
	}
}

// TestAdvancedModelsEachTruncationSource 分别验证让幅、利润与在售三种读取上限独立触发 Truncated。
func TestAdvancedModelsEachTruncationSource(t *testing.T) {
	// cases 通过工厂为每个子测试构造只命中一种截断条件的仓储。
	cases := []struct {
		// name 是截断来源名称。
		name string
		// newStore 构造未退货成交已达门槛且仅一种窗口截断的仓储。
		newStore func() *fakeAdvStore
	}{
		{name: "让幅样本", newStore: func() *fakeAdvStore {
			// rows 恰好达到 20000 行读取上限。
			rows := make([]CategorySaleSample, AdvancedModelConcessionSampleLimit)
			return &fakeAdvStore{unreturnedSales: 30, concessionRows: rows, totalAllSales: AdvancedModelConcessionSampleLimit + 1}
		}},
		{name: "利润样本", newStore: func() *fakeAdvStore {
			// rows 恰好达到 2000 行读取上限，无需额外总数即可判定截断。
			rows := make([]SoldProfitSample, AdvancedModelProfitSampleLimit)
			return &fakeAdvStore{unreturnedSales: 30, profitRows: rows}
		}},
		{name: "在售候选", newStore: func() *fakeAdvStore {
			return &fakeAdvStore{unreturnedSales: 30, listedRows: []ListedCandidateRow{{PurchaseID: 1}}, totalListed: 2}
		}},
	}
	// testCase 是当前独立截断来源。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// store 仅包含当前截断条件。
			store := testCase.newStore()
			// service 是当前截断来源服务。
			service := advNewTestService(t, store, &fakeBriefCosts{})
			// snapshot 是读取上限观察结果。
			snapshot, err := service.GetAdvancedModelsSnapshot(context.Background(), 1)
			if err != nil || !snapshot.Truncated {
				t.Fatalf("当前来源必须触发 Truncated: snapshot=%+v err=%v", snapshot, err)
			}
			if !strings.Contains(strings.Join(snapshot.Warnings, "\n"), "部分明细样本已达单次读取上限") {
				t.Fatalf("截断 warning 缺失: %v", snapshot.Warnings)
			}
		})
	}
}

// TestCategoryJSZeroAndOneCategory 验证 K=0、K=1、有效样本过滤、退货率、KM 字段与入参不可变。
func TestCategoryJSZeroAndOneCategory(t *testing.T) {
	// zero 是没有任何有效让幅类目的结果。
	zero := ComputeCategoryJSObservations([]CategorySaleSample{{Category: " ", ExpectedPriceCents: 100, AmountCents: 90}, {Category: "手机"}}, nil)
	if zero.Status != "insufficient_category_samples" || zero.Items == nil || len(zero.Items) != 0 || zero.ShrinkWeightBps != 0 {
		t.Fatalf("K=0 结果错误: %+v", zero)
	}
	// samples 包含一条有效让幅和四条仅计总数或退货率的无效金额行。
	samples := []CategorySaleSample{
		advConcession(" 手机 ", 1000),
		{Category: "手机", Returned: true},
		{Category: "手机", ExpectedPriceCents: 0, AmountCents: 100},
		{Category: "手机", ExpectedPriceCents: 100, AmountCents: 0},
		{Category: "手机", ExpectedPriceCents: maxScreeningAmountCents + 1, AmountCents: 100},
	}
	// original 是输入深拷贝，用于验证纯函数没有原地改写。
	original := append([]CategorySaleSample(nil), samples...)
	// kmRows 在两起实际售出事件中于第 1 天达到 0.5 生存率。
	kmRows := []LiquidityRow{{Category: "手机", ElapsedSeconds: secondsPerDay}, {Category: "手机", ElapsedSeconds: 40 * secondsPerDay}}
	// result 是唯一有效类目的原始让幅展示。
	result := ComputeCategoryJSObservations(samples, kmRows)
	if !reflect.DeepEqual(samples, original) {
		t.Fatalf("JS 纯函数修改了入参: got=%v want=%v", samples, original)
	}
	if result.Status != "insufficient_categories" || result.ShrinkWeightBps != 0 || result.PriorMeanConcessionBps != 0 || len(result.Items) != 1 {
		t.Fatalf("K=1 顶层结果错误: %+v", result)
	}
	// item 是唯一类目的手算对拍结果。
	item := result.Items[0]
	if item.Category != "手机" || item.SampleCount != 1 || item.TotalSales != 5 || item.ReturnRateBps != 2000 {
		t.Fatalf("K=1 计数或类目归一错误: %+v", item)
	}
	if item.RawConcessionBps != 1000 || item.ShrunkConcessionBps != item.RawConcessionBps {
		t.Fatalf("K=1 不应进行类目间收缩: %+v", item)
	}
	if item.MedianDaysToSell != 1 || !item.MedianReached || item.SellProb30DaysBps != 5000 {
		t.Fatalf("K=1 KM 字段必须如实填入: %+v", item)
	}
}

// TestCategoryJSSingleSampleUsesPooledVariance 独立手算 n=1 与 n=3 两组的合并方差和精度加权先验。
func TestCategoryJSSingleSampleUsesPooledVariance(t *testing.T) {
	// samples 的 A 组均值为 0；B 组 900、1000、1100 的均值为 1000，样本方差为 10000。
	samples := []CategorySaleSample{advConcession("A", 0), advConcession("B", 900), advConcession("B", 1000), advConcession("B", 1100)}
	// result 的 K=2 因而 c=0，但单样本组采用 sp2=10000，手算先验均值为 750。
	result := ComputeCategoryJSObservations(samples, nil)
	if result.Status != "ready" || result.ShrinkWeightBps != 0 || result.PriorMeanConcessionBps != 750 {
		t.Fatalf("单样本组未按 sp2 参与精度加权: %+v", result)
	}
	if len(result.Items) != 2 || result.Items[0].Category != "A" || result.Items[1].Category != "B" {
		t.Fatalf("类目输出必须按字典序: %+v", result.Items)
	}
	// item 在 c=0 时原始与收缩让幅必须逐项相等。
	for _, item := range result.Items {
		if item.RawConcessionBps != item.ShrunkConcessionBps {
			t.Fatalf("K=2 的 c 必须为 0: %+v", item)
		}
	}
}

// TestCategoryJSThreeCategoriesAndZeroVariance 验证 K=3 的零收缩以及全零组内方差的一单位下限。
func TestCategoryJSThreeCategoriesAndZeroVariance(t *testing.T) {
	// samples 的三个类目各自组内完全相等，sp2 必须回退 1.0 且不能除零。
	samples := []CategorySaleSample{
		advConcession("C", 3000), advConcession("C", 3000),
		advConcession("A", 1000), advConcession("A", 1000),
		advConcession("B", 2000), advConcession("B", 2000),
	}
	// result 的手算 v_i=1、mu=2000，K-3=0 因而 c=0。
	result := ComputeCategoryJSObservations(samples, nil)
	if result.Status != "ready" || result.ShrinkWeightBps != 0 || result.PriorMeanConcessionBps != 2000 || len(result.Items) != 3 {
		t.Fatalf("K=3 或全零方差下限计算错误: %+v", result)
	}
	// index 同时检查字典序与 c=0 下收缩值不变。
	for index, item := range result.Items {
		// wantCategory 是字典序第 index 个类目。
		wantCategory := []string{"A", "B", "C"}[index]
		if item.Category != wantCategory || item.RawConcessionBps != item.ShrunkConcessionBps {
			t.Fatalf("K=3 排序或零收缩错误: %+v", result.Items)
		}
	}
}

// TestCategoryJSPositiveShrinkAndUpperClamp 验证 K=4 的正部权重手算与接近相同均值时的 100% 上限。
func TestCategoryJSPositiveShrinkAndUpperClamp(t *testing.T) {
	// samples 的均值为 0、1、2、3 bps，v_i=1、mu=1.5、Q=5，手算 c=0.2。
	samples := []CategorySaleSample{advConcession("D", 3), advConcession("B", 1), advConcession("A", 0), advConcession("C", 2)}
	// result 应输出 2000 bps 收缩权重，先验均值四舍五入为 2。
	result := ComputeCategoryJSObservations(samples, nil)
	if result.ShrinkWeightBps != 2000 || result.PriorMeanConcessionBps != 2 || len(result.Items) != 4 {
		t.Fatalf("K=4 正部收缩手算不符: %+v", result)
	}
	// expectedRaw 是字典序类目的原始均值序列。
	expectedRaw := []int64{0, 1, 2, 3}
	// index 是当前类目下标，c=0.2 时各项收缩后四舍五入仍分别为 0、1、2、3。
	for index, item := range result.Items {
		if item.RawConcessionBps != expectedRaw[index] || item.ShrunkConcessionBps != expectedRaw[index] {
			t.Fatalf("K=4 部分收缩结果错误: %+v", result.Items)
		}
	}
	// closeMeans 使用十万元期望价构造 0、0.1、0.2、0.3 bps 均值，Q=0.05，原始 c=20 必须夹到 1。
	closeMeans := []CategorySaleSample{
		{Category: "A", ExpectedPriceCents: 100000, AmountCents: 100000},
		{Category: "B", ExpectedPriceCents: 100000, AmountCents: 99999},
		{Category: "C", ExpectedPriceCents: 100000, AmountCents: 99998},
		{Category: "D", ExpectedPriceCents: 100000, AmountCents: 99997},
	}
	// clamped 验证 c 不超过 1，且完全收缩到同一个先验均值。
	clamped := ComputeCategoryJSObservations(closeMeans, nil)
	if clamped.ShrinkWeightBps != 10000 || clamped.ShrinkWeightBps < 0 || clamped.ShrinkWeightBps > 10000 {
		t.Fatalf("K=4 收缩权重上限错误: %+v", clamped)
	}
	// item 在 c=1 时必须全部等于四舍五入后的先验均值。
	for _, item := range clamped.Items {
		if item.ShrunkConcessionBps != clamped.PriorMeanConcessionBps {
			t.Fatalf("c=1 时所有类目应收缩到先验均值: %+v", clamped.Items)
		}
	}
}
