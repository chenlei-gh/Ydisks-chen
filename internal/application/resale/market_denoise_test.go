package resale

import (
	"context"
	"errors"
	"testing"
)

// fakeDenoiseParser 是内存版行情去噪模型端口。
// calls 记录调用次数，用于证明「一次用户操作最多一次模型请求，失败不重试」。
type fakeDenoiseParser struct {
	// calls 记录 DenoiseSamples 被调用的次数。
	calls int
	// verdicts 是成功时返回的判定；为 nil 时按入参样本逐条生成「全部保留」。
	verdicts []MarketSampleVerdict
	// err 非空时返回该错误，模拟模型未配置、上游失败或落地校验失败。
	err error
	// gotUserID 记录最近一次收到的用户主键。
	gotUserID int64
	// gotSampleIDs 记录最近一次收到的样本主键顺序，用于核对逐条对应。
	gotSampleIDs []int64
}

// DenoiseSamples 返回预设判定或预设错误，并记录调用次数与收到的样本顺序。
// _ 是调用上下文；userID 是发起去噪的用户；samples 是入参样本。
func (f *fakeDenoiseParser) DenoiseSamples(_ context.Context, userID int64, samples []MarketSample) ([]MarketSampleVerdict, error) {
	f.calls++
	f.gotUserID = userID
	f.gotSampleIDs = make([]int64, 0, len(samples))
	// sample 是当前遍历的入参样本。
	for _, sample := range samples {
		f.gotSampleIDs = append(f.gotSampleIDs, sample.ID)
	}
	if f.err != nil {
		return nil, f.err
	}
	if f.verdicts != nil {
		return f.verdicts, nil
	}
	// out 是按入参逐条生成的「全部保留」判定。
	out := make([]MarketSampleVerdict, 0, len(samples))
	// sample 是当前遍历的入参样本。
	for _, sample := range samples {
		out = append(out, MarketSampleVerdict{SampleID: sample.ID, Keep: true, Reason: "保留"})
	}
	return out, nil
}

// newDenoiseSamples 构造一批带主键的已落库样本，标题与价格由调用方指定。
// titles 是逐条标题；prices 是逐条在售价（分）；返回主键从 1 开始递增的样本列表。
func newDenoiseSamples(titles []string, prices []int64) []MarketSample {
	// samples 保存构造出的样本。
	samples := make([]MarketSample, 0, len(titles))
	// index 是当前样本下标。
	for index, title := range titles {
		// priceCents 是当前样本的在售价；下标越界时按 0 处理。
		priceCents := int64(0)
		if index < len(prices) {
			priceCents = prices[index]
		}
		samples = append(samples, MarketSample{
			ID:         int64(index + 1),
			UserID:     1,
			Keyword:    "iPhone 15",
			Title:      title,
			PriceCents: priceCents,
		})
	}
	return samples
}

// putDenoiseSamples 把样本登记进内存样本存储的指定关键词下。
// store 是内存样本存储；userID 是归属用户；keyword 是关键词；samples 是待登记样本。
func putDenoiseSamples(store *fakeMarketSampleStore, userID int64, keyword string, samples []MarketSample) {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.samples[marketStoreKey(userID, keyword)] = samples
}

// TestRuleDenoiseSamples 逐类断言确定性规则降级：命中噪声关键词即剔除并给出中文类别，其余保留。
func TestRuleDenoiseSamples(t *testing.T) {
	// cases 覆盖七类噪声与保留路径。
	cases := []struct {
		name       string
		title      string
		keyword    string
		priceCents int64
		wantKeep   bool
		wantReason string
	}{
		{name: "正常主机保留", title: "iPhone 15 128G 黑色", keyword: "iPhone 15", priceCents: 450000, wantKeep: true},
		{name: "缺价剔除", title: "iPhone 15 128G 黑色", keyword: "iPhone 15", priceCents: 0, wantKeep: false, wantReason: noiseNoPrice},
		{name: "负价按缺价剔除", title: "iPhone 15 128G", keyword: "iPhone 15", priceCents: -100, wantKeep: false, wantReason: noiseNoPrice},
		{name: "壳膜优先于配件", title: "iPhone 15 钢化膜 两片装", keyword: "iPhone 15", priceCents: 2000, wantKeep: false, wantReason: noiseCaseFilm},
		{name: "保护壳剔除", title: "苹果 iPhone 15 手机壳 透明", keyword: "iPhone 15", priceCents: 3000, wantKeep: false, wantReason: noiseCaseFilm},
		{name: "配件剔除", title: "iPhone 15 原装充电器 20W", keyword: "iPhone 15", priceCents: 12000, wantKeep: false, wantReason: noiseAccessory},
		{name: "数据线剔除", title: "iPhone 15 充电线 1 米", keyword: "iPhone 15", priceCents: 3000, wantKeep: false, wantReason: noiseAccessory},
		{name: "坏机剔除", title: "iPhone 15 不开机 仅自提", keyword: "iPhone 15", priceCents: 80000, wantKeep: false, wantReason: noiseBroken},
		{name: "坏机与配件同时命中按配件优先", title: "iPhone 15 不开机 当配件卖", keyword: "iPhone 15", priceCents: 80000, wantKeep: false, wantReason: noiseAccessory},
		{name: "碎屏剔除", title: "iPhone 15 碎屏 换过屏", keyword: "iPhone 15", priceCents: 150000, wantKeep: false, wantReason: noiseBroken},
		{name: "锁机剔除", title: "iPhone 15 有锁 无法退ID", keyword: "iPhone 15", priceCents: 200000, wantKeep: false, wantReason: noiseLocked},
		{name: "监管锁剔除", title: "iPhone 15 监管锁 便宜出", keyword: "iPhone 15", priceCents: 200000, wantKeep: false, wantReason: noiseLocked},
		{name: "求购贴剔除", title: "求购 iPhone 15 一台 有的联系", keyword: "iPhone 15", priceCents: 400000, wantKeep: false, wantReason: noiseWanted},
		{name: "回收贴剔除", title: "长期回收 iPhone 15 系列", keyword: "iPhone 15", priceCents: 400000, wantKeep: false, wantReason: noiseWanted},
		{name: "明显不匹配剔除", title: "保温杯 304 不锈钢 500ml", keyword: "iPhone 15", priceCents: 5000, wantKeep: false, wantReason: noiseMismatch},
		{name: "同款不同写法保留", title: "苹果 iPhone15 128G 国行", keyword: "iPhone 15", priceCents: 450000, wantKeep: true},
		{name: "空标题不判不匹配", title: "", keyword: "iPhone 15", priceCents: 450000, wantKeep: true},
		{name: "空关键词不判不匹配", title: "保温杯", keyword: "", priceCents: 5000, wantKeep: true},
		{name: "大写关键词不敏感匹配", title: "IPHONE 15 128G", keyword: "iPhone 15", priceCents: 450000, wantKeep: true},
	}
	// testCase 是当前遍历的用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// sample 是构造出的单条样本。
			sample := MarketSample{ID: 7, Title: testCase.title, Keyword: testCase.keyword, PriceCents: testCase.priceCents}
			// verdict 是规则降级给出的判定。
			verdict := ruleDenoiseSample(sample)
			if verdict.SampleID != sample.ID {
				t.Fatalf("判定主键必须取自样本, got %d want %d", verdict.SampleID, sample.ID)
			}
			if verdict.Keep != testCase.wantKeep {
				t.Fatalf("保留标记 = %v, want %v（理由 %q）", verdict.Keep, testCase.wantKeep, verdict.Reason)
			}
			if testCase.wantReason != "" && verdict.Reason != testCase.wantReason {
				t.Fatalf("理由 = %q, want %q", verdict.Reason, testCase.wantReason)
			}
			if testCase.wantKeep && verdict.Reason != "" {
				t.Fatalf("保留时理由应为空, got %q", verdict.Reason)
			}
		})
	}
}

// TestRuleDenoiseSamplesOrder 断言规则降级返回的判定与入参逐条对应、顺序一致。
func TestRuleDenoiseSamplesOrder(t *testing.T) {
	// samples 是乱序主键的样本列表。
	samples := []MarketSample{
		{ID: 30, Title: "iPhone 15 正常", Keyword: "iPhone 15", PriceCents: 450000},
		{ID: 10, Title: "iPhone 15 钢化膜", Keyword: "iPhone 15", PriceCents: 2000},
		{ID: 20, Title: "iPhone 15 正常", Keyword: "iPhone 15", PriceCents: 460000},
	}
	// verdicts 是规则降级结果。
	verdicts := ruleDenoiseSamples(samples)
	if len(verdicts) != len(samples) {
		t.Fatalf("判定条数 = %d, want %d", len(verdicts), len(samples))
	}
	// index 是当前核对的下标。
	for index, sample := range samples {
		if verdicts[index].SampleID != sample.ID {
			t.Fatalf("下标 %d 的主键 = %d, want %d", index, verdicts[index].SampleID, sample.ID)
		}
	}
	if !verdicts[0].Keep || verdicts[1].Keep || !verdicts[2].Keep {
		t.Fatalf("保留标记应逐条对应, got %v %v %v", verdicts[0].Keep, verdicts[1].Keep, verdicts[2].Keep)
	}
}

// TestKeywordMismatch 断言字符重叠近似的边界：重叠不足一半才判不匹配。
func TestKeywordMismatch(t *testing.T) {
	// cases 覆盖空输入、全重叠、半数重叠与零重叠。
	cases := []struct {
		name    string
		keyword string
		title   string
		want    bool
	}{
		{name: "空关键词不判不匹配", keyword: "", title: "任意标题", want: false},
		{name: "空标题不判不匹配", keyword: "iPhone 15", title: "", want: false},
		{name: "全空白关键词不判不匹配", keyword: "   ", title: "任意标题", want: false},
		{name: "完全重叠不判不匹配", keyword: "iPhone15", title: "iphone15 128g", want: false},
		{name: "半数重叠不判不匹配", keyword: "abcd", title: "ab", want: false},
		{name: "不足半数判不匹配", keyword: "abcd", title: "a", want: true},
		{name: "零重叠判不匹配", keyword: "保温杯", title: "手机壳", want: true},
		{name: "重复字符不抬高总数", keyword: "aaaab", title: "a", want: false},
	}
	// testCase 是当前遍历的用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// got 是实际判定。
			got := keywordMismatch(testCase.keyword, testCase.title)
			if got != testCase.want {
				t.Fatalf("keywordMismatch(%q, %q) = %v, want %v", testCase.keyword, testCase.title, got, testCase.want)
			}
		})
	}
}

// TestMarketDenoiseServiceUsesParser 断言模型可用时采信模型判定，且只调用一次模型端口、零平台请求。
func TestMarketDenoiseServiceUsesParser(t *testing.T) {
	// store 是内存样本存储。
	store := newFakeMarketSampleStore()
	// samples 是九条带主键的样本；剔除 1 条后仍剩 8 条，恰好满足区间最小样本门限。
	samples := newDenoiseSamples(
		[]string{"iPhone 15 128G", "iPhone 15 256G", "iPhone 15 128G 黑", "iPhone 15 256G 白", "iPhone 15 128G 蓝", "iPhone 15 256G 绿", "iPhone 15 128G 紫", "iPhone 15 256G 金", "iPhone 15 128G 银"},
		[]int64{450000, 460000, 470000, 480000, 490000, 500000, 510000, 520000, 530000},
	)
	putDenoiseSamples(store, 1, "iPhone 15", samples)
	// parser 是只剔除第 2 条的模型端口。
	parser := &fakeDenoiseParser{verdicts: []MarketSampleVerdict{
		{SampleID: 1, Keep: true, Reason: "保留"},
		{SampleID: 2, Keep: false, Reason: "不匹配配置"},
		{SampleID: 3, Keep: true, Reason: "保留"},
		{SampleID: 4, Keep: true, Reason: "保留"},
		{SampleID: 5, Keep: true, Reason: "保留"},
		{SampleID: 6, Keep: true, Reason: "保留"},
		{SampleID: 7, Keep: true, Reason: "保留"},
		{SampleID: 8, Keep: true, Reason: "保留"},
		{SampleID: 9, Keep: true, Reason: "保留"},
	}}
	// service 是被测服务。
	service, serviceErr := NewMarketDenoiseService(store, parser)
	if serviceErr != nil {
		t.Fatalf("构造服务失败: %v", serviceErr)
	}
	// result 是去噪结论。
	result, denoiseErr := service.DenoiseMarketSamples(context.Background(), 1, "iPhone 15", MaxMarketDenoiseSamples)
	if denoiseErr != nil {
		t.Fatalf("去噪失败: %v", denoiseErr)
	}
	if parser.calls != 1 {
		t.Fatalf("模型端口必须恰好调用一次, got %d", parser.calls)
	}
	if result.Degraded {
		t.Fatalf("模型可用时不得降级, got 原因 %q", result.DegradedReason)
	}
	if result.KeptCount != 8 || result.DroppedCount != 1 {
		t.Fatalf("保留/剔除条数 = %d/%d, want 8/1", result.KeptCount, result.DroppedCount)
	}
	if len(result.Results) != len(samples) {
		t.Fatalf("结论条数 = %d, want %d", len(result.Results), len(samples))
	}
	if result.Results[1].Keep || result.Results[1].Reason != "不匹配配置" {
		t.Fatalf("第 2 条应被剔除并保留模型理由, got keep=%v reason=%q", result.Results[1].Keep, result.Results[1].Reason)
	}
	// 平台请求零次：内存替身没有搜索端口，去噪服务也绝不调用搜索。
	if store.replaceCalls != 0 {
		t.Fatalf("去噪不得写库, got %d 次整批替换", store.replaceCalls)
	}
	if result.Band.Status != ConformalStatusOK {
		t.Fatalf("区间状态 = %q, want ok（原因 %q）", result.Band.Status, result.Band.Reason)
	}
	if len(result.Notes) != 0 {
		t.Fatalf("未降级时不应有说明, got %v", result.Notes)
	}
}

// TestMarketDenoiseServiceDegrades 断言四类降级路径都走确定性规则、只调用一次模型且带降级说明。
func TestMarketDenoiseServiceDegrades(t *testing.T) {
	// cases 覆盖端口缺失、调用失败、条数不符与主键错位。
	cases := []struct {
		name    string
		parser  MarketDenoiseParser
		wantErr bool
	}{
		{name: "模型端口为 nil 恒降级", parser: nil},
		{name: "模型调用失败降级", parser: &fakeDenoiseParser{err: errors.New("上游失败")}},
		{name: "判定条数不符降级", parser: &fakeDenoiseParser{verdicts: []MarketSampleVerdict{{SampleID: 1, Keep: true}}}},
		{
			name: "判定主键错位降级",
			parser: &fakeDenoiseParser{verdicts: []MarketSampleVerdict{
				{SampleID: 99, Keep: true}, {SampleID: 2, Keep: true}, {SampleID: 3, Keep: true},
				{SampleID: 4, Keep: true}, {SampleID: 5, Keep: true}, {SampleID: 6, Keep: true},
				{SampleID: 7, Keep: true}, {SampleID: 8, Keep: true},
			}},
		},
	}
	// testCase 是当前遍历的用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// store 是内存样本存储；标题带噪声关键词以便验证规则降级确实生效。
			store := newFakeMarketSampleStore()
			// samples 是八条样本，第二条标题含壳膜关键词。
			samples := newDenoiseSamples(
				[]string{"iPhone 15 128G", "iPhone 15 钢化膜", "iPhone 15 128G 黑", "iPhone 15 256G 白", "iPhone 15 128G 蓝", "iPhone 15 256G 绿", "iPhone 15 128G 紫", "iPhone 15 256G 金"},
				[]int64{450000, 2000, 470000, 480000, 490000, 500000, 510000, 520000},
			)
			putDenoiseSamples(store, 1, "iPhone 15", samples)
			// service 是被测服务。
			service, serviceErr := NewMarketDenoiseService(store, testCase.parser)
			if serviceErr != nil {
				t.Fatalf("构造服务失败: %v", serviceErr)
			}
			// result 是去噪结论。
			result, denoiseErr := service.DenoiseMarketSamples(context.Background(), 1, "iPhone 15", MaxMarketDenoiseSamples)
			if denoiseErr != nil {
				t.Fatalf("降级不得变成错误: %v", denoiseErr)
			}
			if !result.Degraded {
				t.Fatal("必须标记为降级")
			}
			if result.DegradedReason == "" {
				t.Fatal("降级必须给出原因")
			}
			if len(result.Notes) == 0 || result.Notes[0] != denoiseDegradedNote {
				t.Fatalf("必须带固定降级说明, got %v", result.Notes)
			}
			// 规则降级必须真的生效：钢化膜被剔除。
			if result.Results[1].Keep || result.Results[1].Reason != noiseCaseFilm {
				t.Fatalf("规则降级应剔除壳膜, got keep=%v reason=%q", result.Results[1].Keep, result.Results[1].Reason)
			}
			if result.DroppedCount != 1 || result.KeptCount != 7 {
				t.Fatalf("保留/剔除条数 = %d/%d, want 7/1", result.KeptCount, result.DroppedCount)
			}
			// 失败不重试：模型端口最多被调用一次。
			if parser, ok := testCase.parser.(*fakeDenoiseParser); ok && parser.calls > 1 {
				t.Fatalf("模型端口不得重试, got %d 次", parser.calls)
			}
		})
	}
}

// TestMarketDenoiseServiceValidatesInput 断言输入校验发生在读样本之前，且超限明确拒绝而不是静默截断。
func TestMarketDenoiseServiceValidatesInput(t *testing.T) {
	// cases 覆盖空关键词、超长关键词与超上限条数。
	cases := []struct {
		name    string
		keyword string
		limit   int
	}{
		{name: "空关键词", keyword: "   ", limit: MaxMarketDenoiseSamples},
		{name: "超长关键词", keyword: string(make([]rune, maxMarketKeywordRunes+1)), limit: MaxMarketDenoiseSamples},
		{name: "超单批上限", keyword: "iPhone 15", limit: MaxMarketDenoiseSamples + 1},
	}
	// testCase 是当前遍历的用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// store 是内存样本存储。
			store := newFakeMarketSampleStore()
			// parser 是模型端口；校验失败时不得被调用。
			parser := &fakeDenoiseParser{}
			// service 是被测服务。
			service, serviceErr := NewMarketDenoiseService(store, parser)
			if serviceErr != nil {
				t.Fatalf("构造服务失败: %v", serviceErr)
			}
			// _ 是去噪结果；此处只关心错误类型与调用次数。
			_, denoiseErr := service.DenoiseMarketSamples(context.Background(), 1, testCase.keyword, testCase.limit)
			// validationErr 是 errors.As 的输出指针；非 nil 表示确实是输入校验失败。
			var validationErr *ValidationError
			if !errors.As(denoiseErr, &validationErr) {
				t.Fatalf("应返回 ValidationError, got %v", denoiseErr)
			}
			if parser.calls != 0 {
				t.Fatalf("校验失败不得调用模型端口, got %d 次", parser.calls)
			}
			if store.gotListLimit != 0 {
				t.Fatalf("校验失败不得读取样本, got limit=%d", store.gotListLimit)
			}
		})
	}
}

// TestMarketDenoiseServiceDefaultLimit 断言 limit 非正时回落为单批上限而不是拒绝，
// 并且实际传给存储层的条数就是上限（不是 0 也不是无限）。
func TestMarketDenoiseServiceDefaultLimit(t *testing.T) {
	// cases 覆盖零与负数两种非正取值。
	cases := []struct {
		name  string
		limit int
	}{
		{name: "limit 为零回落上限", limit: 0},
		{name: "limit 为负回落上限", limit: -5},
	}
	// testCase 是当前遍历的用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// store 是内存样本存储。
			store := newFakeMarketSampleStore()
			putDenoiseSamples(store, 1, "iPhone 15", newDenoiseSamples(
				[]string{"iPhone 15 128G"},
				[]int64{450000},
			))
			// service 是被测服务。
			service, serviceErr := NewMarketDenoiseService(store, &fakeDenoiseParser{})
			if serviceErr != nil {
				t.Fatalf("构造服务失败: %v", serviceErr)
			}
			// _ 是去噪结果；此处只关心传给存储层的条数。
			if _, denoiseErr := service.DenoiseMarketSamples(context.Background(), 1, "iPhone 15", testCase.limit); denoiseErr != nil {
				t.Fatalf("非正 limit 不应报错: %v", denoiseErr)
			}
			if store.gotListLimit != MaxMarketDenoiseSamples {
				t.Fatalf("传给存储层的条数 = %d, want %d", store.gotListLimit, MaxMarketDenoiseSamples)
			}
		})
	}
}

// TestMarketDenoiseServiceEmptyAndErrors 断言无样本时直接返回、读库失败时必须报错而不是当成空结果。
func TestMarketDenoiseServiceEmptyAndErrors(t *testing.T) {
	t.Run("无样本时不调用模型", func(t *testing.T) {
		// store 是空样本存储。
		store := newFakeMarketSampleStore()
		// parser 是模型端口；无样本时不得被调用。
		parser := &fakeDenoiseParser{}
		// service 是被测服务。
		service, serviceErr := NewMarketDenoiseService(store, parser)
		if serviceErr != nil {
			t.Fatalf("构造服务失败: %v", serviceErr)
		}
		// result 是去噪结论。
		result, denoiseErr := service.DenoiseMarketSamples(context.Background(), 1, "iPhone 15", MaxMarketDenoiseSamples)
		if denoiseErr != nil {
			t.Fatalf("无样本不应报错: %v", denoiseErr)
		}
		if parser.calls != 0 {
			t.Fatalf("无样本不得调用模型端口, got %d 次", parser.calls)
		}
		if len(result.Results) != 0 || result.KeptCount != 0 || result.DroppedCount != 0 {
			t.Fatalf("无样本应给出空结论, got %+v", result)
		}
		if result.Band.Status != ConformalStatusAllNoise {
			t.Fatalf("无样本区间状态 = %q, want all_noise", result.Band.Status)
		}
	})

	t.Run("读库失败必须报错", func(t *testing.T) {
		// store 是读取失败的样本存储。
		store := newFakeMarketSampleStore()
		store.listErr = errors.New("读库失败")
		// service 是被测服务。
		service, serviceErr := NewMarketDenoiseService(store, &fakeDenoiseParser{})
		if serviceErr != nil {
			t.Fatalf("构造服务失败: %v", serviceErr)
		}
		// _ 是去噪结果；此处只关心读库失败不会被降级成空结果。
		_, denoiseErr := service.DenoiseMarketSamples(context.Background(), 1, "iPhone 15", MaxMarketDenoiseSamples)
		if denoiseErr == nil {
			t.Fatal("读库失败必须报错，不能当成没有样本")
		}
	})
}

// TestMarketDenoiseServiceNilGuards 断言构造期与运行期都拒绝半构造对象。
func TestMarketDenoiseServiceNilGuards(t *testing.T) {
	// err 是构造期传入 nil 样本仓储时的返回值；必须非 nil。
	if _, err := NewMarketDenoiseService(nil, nil); err == nil {
		t.Fatal("样本仓储为 nil 时必须返回错误")
	}
	// service 是未初始化的零值服务。
	var service *MarketDenoiseService
	// runErr 是零值服务调用去噪时的返回值；必须非 nil。
	if _, runErr := service.DenoiseMarketSamples(context.Background(), 1, "iPhone 15", MaxMarketDenoiseSamples); runErr == nil {
		t.Fatal("未初始化服务必须返回错误")
	}
}
