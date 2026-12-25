package resale

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// pipelineFixture 聚合闭环服务测试所需的内存依赖。
type pipelineFixture struct {
	// service 是待测闭环服务。
	service *PipelineService
	// ledger 是采购台账服务，夹具固定了成本参数，让底价可断言。
	ledger *Service
	// candidates 是选品池服务，parser 为 nil 表示未配置 AI。
	candidates *CandidateService
	// candidateRepo 是内存选品池仓储，用于直接写入带解析结果的候选。
	candidateRepo *fakeCandidateRepository
	// samples 是内存行情样本仓储。
	samples *fakeMarketSampleStore
	// parser 是解析端口替身；未配置 AI 时为 nil。
	parser *fakeCandidateParser
}

// newPipelineFixture 构造闭环服务夹具；parser 为 nil 表示未配置 AI 的降级形态。
func newPipelineFixture(t *testing.T, parser *fakeCandidateParser) pipelineFixture {
	t.Helper()
	// ledger 保存台账夹具；成本参数已在夹具内固定为费率 5% + 损耗 3%。
	ledger := newLedgerFixture(t)
	// candidateRepo 是本次测试独占的内存选品池仓储。
	candidateRepo := newFakeCandidateRepository()
	// candidatePort 是待注入选品池服务的解析端口；nil 指针必须转成真正的 nil 接口，
	// 否则接口里装着一个非 nil 的指针，parseCandidate 的 nil 判断会失效。
	var candidatePort CandidateParser
	if parser != nil {
		candidatePort = parser
	}
	// candidates、candidateErr 保存选品池服务与构造失败原因。
	candidates, candidateErr := NewCandidateService(candidateRepo, candidatePort)
	if candidateErr != nil {
		t.Fatalf("NewCandidateService: %v", candidateErr)
	}
	candidates.now = func() int64 { return fixedNowUnix }
	// samples 是本次测试独占的内存样本仓储。
	samples := newFakeMarketSampleStore()
	// service、serviceErr 保存闭环服务与构造失败原因。
	service, serviceErr := NewPipelineService(ledger.service, candidates, samples)
	if serviceErr != nil {
		t.Fatalf("NewPipelineService: %v", serviceErr)
	}
	return pipelineFixture{
		service: service, ledger: ledger.service, candidates: candidates,
		candidateRepo: candidateRepo, samples: samples, parser: parser,
	}
}

// pipelineSample 返回一条字段齐全的行情样本；主键与归属由调用方指定。
func pipelineSample(userID, id int64) MarketSample {
	return MarketSample{
		ID: id, UserID: userID, Keyword: "耳机", Category: "手机数码",
		ItemID: "item-1", Title: "某品牌 X1 耳机", PriceCents: 19900,
		ShippingCents: 1200, FreeShipping: false, ConditionText: "95 新",
		DetailURL: "https://www.goofish.com/item-1",
	}
}

// TestNewPipelineServiceRejectsNilPorts 验证必需依赖缺失时构造失败，避免半构造对象被使用。
func TestNewPipelineServiceRejectsNilPorts(t *testing.T) {
	// ledger、candidates、samples 是一组可用于合法构造的内存依赖。
	ledger, candidates, samples := newLedgerFixture(t).service, newFakeCandidateService(t), newFakeMarketSampleStore()
	// cases 是三种依赖缺失组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// ledger、candidates、samples 是本次待传入的依赖。
		ledger     *Service
		candidates *CandidateService
		samples    MarketSampleStore
	}{
		{name: "缺少台账服务", candidates: candidates, samples: samples},
		{name: "缺少选品池服务", ledger: ledger, samples: samples},
		{name: "缺少样本端口", ledger: ledger, candidates: candidates},
	}
	// testCase 是当前遍历的依赖缺失组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// service、err 保存构造结果与失败原因。
			service, err := NewPipelineService(testCase.ledger, testCase.candidates, testCase.samples)
			if err == nil || service != nil {
				t.Fatalf("依赖缺失必须构造失败: service=%+v err=%v", service, err)
			}
		})
	}
}

// newFakeCandidateService 构造一个未配置 AI 的选品池服务，仅供依赖校验用例使用。
func newFakeCandidateService(t *testing.T) *CandidateService {
	t.Helper()
	// service、err 保存选品池服务与构造失败原因。
	service, err := NewCandidateService(newFakeCandidateRepository(), nil)
	if err != nil {
		t.Fatalf("NewCandidateService: %v", err)
	}
	return service
}

// TestPromoteSampleToCandidateUsesParsedFields 验证样本按主键读取后交给既有解析路径，
// 且原文按固定顺序拼装全部六个字段。
func TestPromoteSampleToCandidateUsesParsedFields(t *testing.T) {
	// parser 是返回字段齐全解析结果的替身。
	parser := &fakeCandidateParser{parsed: parsedCandidateSample()}
	// fixture 是本次测试的闭环夹具。
	fixture := newPipelineFixture(t, parser)
	// sample 是用户 1 名下主键为 7 的样本。
	sample := pipelineSample(1, 7)
	fixture.samples.putSample(1, sample)
	// ctx 是测试上下文。
	ctx := context.Background()

	// candidate、err 保存录入的候选与失败原因。
	candidate, err := fixture.service.PromoteSampleToCandidate(ctx, 1, 7)
	if err != nil || candidate.ID == 0 || candidate.UserID != 1 {
		t.Fatalf("样本录入候选池失败: %+v err=%v", candidate, err)
	}
	// 读取必须按用户隔离与主键透传，不能按关键词整批拉取。
	if fixture.samples.getCalls != 1 || fixture.samples.gotGetUserID != 1 || fixture.samples.gotGetID != 7 {
		t.Fatalf("必须按用户与主键读取一次: calls=%d user=%d id=%d",
			fixture.samples.getCalls, fixture.samples.gotGetUserID, fixture.samples.gotGetID)
	}
	// 解析端口收到的是拼装后的原文，且顺序固定为标题、在售价、运费、成色、类目、商品链接。
	wantLines := []string{
		"标题：某品牌 X1 耳机",
		"在售价：199.00 元",
		"运费：12.00 元",
		"成色：95 新",
		"类目：手机数码",
		"商品链接：https://www.goofish.com/item-1",
	}
	if parser.calls != 1 || parser.gotUserID != 1 || parser.gotRawText != strings.Join(wantLines, "\n") {
		t.Fatalf("解析端口收到的原文不符合预期:\n got=%q\nwant=%q", parser.gotRawText, strings.Join(wantLines, "\n"))
	}
	// 解析结果必须由选品池服务回写，闭环服务不得自己造第二套解析结果。
	if candidate.Parsed.Brand != "某品牌" || candidate.Parsed.AskPriceCents != 19900 {
		t.Fatalf("候选必须携带解析结果: %+v", candidate.Parsed)
	}
}

// TestPromoteSampleToCandidateKeepsDegradedParse 验证未配置 AI 时样本仍然入池并带降级提示：
// 闭环不新增解析路径，因此必须沿用选品池的降级语义而不是报错。
func TestPromoteSampleToCandidateKeepsDegradedParse(t *testing.T) {
	// fixture 是未配置 AI 的闭环夹具。
	fixture := newPipelineFixture(t, nil)
	fixture.samples.putSample(1, pipelineSample(1, 7))
	// ctx 是测试上下文。
	ctx := context.Background()

	// candidate、err 保存录入的候选与失败原因。
	candidate, err := fixture.service.PromoteSampleToCandidate(ctx, 1, 7)
	if err != nil || candidate.ID == 0 {
		t.Fatalf("解析降级不得让录入失败: %+v err=%v", candidate, err)
	}
	if len(candidate.Parsed.Notes) != 1 || candidate.Parsed.Notes[0] != noteUnconfiguredAI {
		t.Fatalf("未配置 AI 时必须带降级提示: %+v", candidate.Parsed.Notes)
	}
}

// TestPromoteSampleToCandidateRejectsMissingSample 验证样本不存在、跨用户与存储故障三种失败。
func TestPromoteSampleToCandidateRejectsMissingSample(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// t.Run 按子用例分别验证三种失败原因。
	t.Run("样本不存在", func(t *testing.T) {
		// fixture 是本次子测试的闭环夹具，库里没有任何样本。
		fixture := newPipelineFixture(t, nil)
		// _, err 保存录入失败原因。
		if _, err := fixture.service.PromoteSampleToCandidate(ctx, 1, 404); !errors.Is(err, ErrMarketSampleNotFound) {
			t.Fatalf("样本不存在必须返回 ErrMarketSampleNotFound: %v", err)
		}
	})
	t.Run("跨用户读不到别人的样本", func(t *testing.T) {
		// fixture 是本次子测试的闭环夹具；样本只登记在用户 2 名下。
		fixture := newPipelineFixture(t, nil)
		fixture.samples.putSample(2, pipelineSample(2, 7))
		// _, err 保存用户 1 读取用户 2 样本的失败原因。
		if _, err := fixture.service.PromoteSampleToCandidate(ctx, 1, 7); !errors.Is(err, ErrMarketSampleNotFound) {
			t.Fatalf("跨用户必须返回 ErrMarketSampleNotFound: %v", err)
		}
	})
	t.Run("存储故障必须原样上抛", func(t *testing.T) {
		// fixture 是本次子测试的闭环夹具。
		fixture := newPipelineFixture(t, nil)
		// storeErr 是模拟的存储层故障。
		storeErr := errors.New("样本存储不可用")
		fixture.samples.getErr = storeErr
		// _, err 保存录入失败原因。
		if _, err := fixture.service.PromoteSampleToCandidate(ctx, 1, 7); !errors.Is(err, storeErr) ||
			errors.Is(err, ErrMarketSampleNotFound) {
			t.Fatalf("存储故障必须原样上抛且不得伪装成不存在: %v", err)
		}
	})
}

// TestPromoteSampleToCandidateRejectsEmptySample 验证没有任何实质字段的样本返回校验错误，
// 不会把一条空记录录进选品池。
func TestPromoteSampleToCandidateRejectsEmptySample(t *testing.T) {
	// fixture 是本次测试的闭环夹具。
	fixture := newPipelineFixture(t, nil)
	// sample 是只有运费未知、没有任何商品信息的样本。
	fixture.samples.putSample(1, MarketSample{ID: 7, UserID: 1, Keyword: "耳机"})
	// ctx 是测试上下文。
	ctx := context.Background()

	// _, err 保存录入失败原因。
	_, err := fixture.service.PromoteSampleToCandidate(ctx, 1, 7)
	// validation 保存可直接展示给用户的校验失败原因。
	var validation *ValidationError
	if !errors.As(err, &validation) {
		t.Fatalf("空样本必须返回校验错误: %v", err)
	}
	// 校验失败不得写入选品池。
	if len(fixture.candidateRepo.candidates) != 0 {
		t.Fatalf("空样本不得落库: %+v", fixture.candidateRepo.candidates)
	}
}

// TestCreatePurchaseFromCandidatePrefillsParsedFields 验证全预填路径：
// 六个文本字段与两个金额都来自候选解析结果，来源候选主键落库，底价由台账服务冻结。
func TestCreatePurchaseFromCandidatePrefillsParsedFields(t *testing.T) {
	// fixture 是本次测试的闭环夹具。
	fixture := newPipelineFixture(t, &fakeCandidateParser{parsed: parsedCandidateSample()})
	// candidateID 是预先写入仓储的候选主键。
	candidateID := pipelineSeedCandidate(t, fixture, 1, parsedCandidateSample())
	// ctx 是测试上下文。
	ctx := context.Background()

	// purchase、err 保存预填后的采购单与失败原因。
	purchase, err := fixture.service.CreatePurchaseFromCandidate(ctx, 1, candidateID, Purchase{})
	if err != nil {
		t.Fatalf("由候选创建采购单失败: %v", err)
	}
	// 预填值必须逐字段等于候选解析结果。
	if purchase.SourceItemID != "item-9" || purchase.SourceURL != "https://example.test/item/9" ||
		purchase.Title != "某品牌 X1" || purchase.Category != "数码" ||
		purchase.ConditionNote != "卖家称九九新" || purchase.Accessories != "原装盒、充电线" {
		t.Fatalf("文本预填不符合预期: %+v", purchase)
	}
	if purchase.BuyPriceCents != 19900 || purchase.BuyShippingCents != 0 {
		t.Fatalf("金额预填不符合预期: buy=%d shipping=%d", purchase.BuyPriceCents, purchase.BuyShippingCents)
	}
	// 来源候选主键必须落库；状态默认待验货，上架相关字段保持未发生。
	if purchase.CandidateID != candidateID || purchase.Status != "pending_inspect" ||
		purchase.ListedCookieID != "" || purchase.ListedItemID != "" || purchase.ListedAtUnix != 0 {
		t.Fatalf("闭环建单不得伪造未发生的事实: %+v", purchase)
	}
	// 底价必须由台账服务按当前成本参数冻结：买入 199.00 + 运费 0 + 卖出运费 8.00 + 目标毛利 20.00，
	// 费率 5% + 损耗 3% → (19900+0+800+2000) / (1 - 0.08) = 24673.9 → 向上取整 24674 分。
	if purchase.FloorPriceCents != 24674 {
		t.Fatalf("底价必须由台账冻结: floor=%d", purchase.FloorPriceCents)
	}
}

// pipelineSeedCandidate 直接向仓储写入一条带解析结果的候选并返回主键。
// userID 是归属用户；parsed 是候选的解析结果。
func pipelineSeedCandidate(t *testing.T, fixture pipelineFixture, userID int64, parsed ParsedCandidate) int64 {
	t.Helper()
	// ctx 是测试上下文。
	ctx := context.Background()
	// candidate 是待写入的候选。
	candidate := Candidate{UserID: userID, RawText: "卖家标题：某品牌 X1 耳机 199 包邮", Parsed: parsed}
	// id、err 保存写入后的主键与失败原因。
	id, err := fixture.candidateRepo.Create(ctx, candidate)
	if err != nil {
		t.Fatalf("写入候选失败: %v", err)
	}
	return id
}

// TestCreatePurchaseFromCandidateAppliesOverrides 验证覆盖值优先级：
// 显式文本覆盖预填，买入价与买入运费为 0 时才用预填，显式改价时以覆盖值为准。
func TestCreatePurchaseFromCandidateAppliesOverrides(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// t.Run 按子用例分别验证两种覆盖路径。
	t.Run("文本覆盖且金额保持预填", func(t *testing.T) {
		// fixture 是本次子测试的闭环夹具。
		fixture := newPipelineFixture(t, nil)
		// candidateID 是预先写入仓储的候选主键。
		candidateID := pipelineSeedCandidate(t, fixture, 1, parsedCandidateSample())
		// overrides 是只覆盖标题与成色、金额留 0 的覆盖值。
		overrides := Purchase{Title: "  谈后标题  ", ConditionNote: "  实际成色  "}

		// purchase、err 保存覆盖后的采购单与失败原因。
		purchase, err := fixture.service.CreatePurchaseFromCandidate(ctx, 1, candidateID, overrides)
		if err != nil {
			t.Fatalf("由候选创建采购单失败: %v", err)
		}
		// 覆盖值必须去除首尾空白后生效，未覆盖字段仍然用预填。
		if purchase.Title != "谈后标题" || purchase.ConditionNote != "实际成色" ||
			purchase.Category != "数码" || purchase.Accessories != "原装盒、充电线" {
			t.Fatalf("覆盖与预填混合结果不符合预期: %+v", purchase)
		}
		if purchase.BuyPriceCents != 19900 {
			t.Fatalf("金额留 0 时必须采用预填: buy=%d", purchase.BuyPriceCents)
		}
	})
	t.Run("显式改价不被卖家要价绑死", func(t *testing.T) {
		// fixture 是本次子测试的闭环夹具。
		fixture := newPipelineFixture(t, nil)
		// candidateID 是预先写入仓储的候选主键。
		candidateID := pipelineSeedCandidate(t, fixture, 1, parsedCandidateSample())
		// overrides 是把买入价与运费改成实际谈成价格的覆盖值。
		overrides := Purchase{BuyPriceCents: 15000, BuyShippingCents: 600}

		// purchase、err 保存覆盖后的采购单与失败原因。
		purchase, err := fixture.service.CreatePurchaseFromCandidate(ctx, 1, candidateID, overrides)
		if err != nil {
			t.Fatalf("由候选创建采购单失败: %v", err)
		}
		if purchase.BuyPriceCents != 15000 || purchase.BuyShippingCents != 600 {
			t.Fatalf("显式金额必须覆盖预填: buy=%d shipping=%d", purchase.BuyPriceCents, purchase.BuyShippingCents)
		}
		// 底价必须按覆盖后的成本重算：(15000+600+800+2000)/(1-0.08) = 20000 分。
		if purchase.FloorPriceCents != 20000 {
			t.Fatalf("底价必须按覆盖后成本重算: floor=%d", purchase.FloorPriceCents)
		}
	})
	t.Run("非可编辑字段一律丢弃", func(t *testing.T) {
		// fixture 是本次子测试的闭环夹具。
		fixture := newPipelineFixture(t, nil)
		// candidateID 是预先写入仓储的候选主键。
		candidateID := pipelineSeedCandidate(t, fixture, 1, parsedCandidateSample())
		// overrides 刻意填入不属于八个可编辑字段的金额与时间。
		overrides := Purchase{SellShippingCents: 9999, TargetProfitCents: 9999, ExpectedPriceCents: 9999, BoughtAtUnix: 1700000000}

		// purchase、err 保存覆盖后的采购单与失败原因。
		purchase, err := fixture.service.CreatePurchaseFromCandidate(ctx, 1, candidateID, overrides)
		if err != nil {
			t.Fatalf("由候选创建采购单失败: %v", err)
		}
		// 卖出运费与目标毛利为 0 时台账沿用成本参数默认值；预期售价与买入时间不来自闭环。
		if purchase.SellShippingCents != 0 || purchase.TargetProfitCents != 0 ||
			purchase.ExpectedPriceCents != 0 || purchase.BoughtAtUnix != 0 {
			t.Fatalf("闭环只接受八个可编辑字段: %+v", purchase)
		}
	})
	t.Run("覆盖值不能伪造归属与来源候选", func(t *testing.T) {
		// fixture 是本次子测试的闭环夹具。
		fixture := newPipelineFixture(t, nil)
		// candidateID 是预先写入仓储的候选主键。
		candidateID := pipelineSeedCandidate(t, fixture, 1, parsedCandidateSample())
		// overrides 刻意伪造归属用户、主键、状态与上架事实。
		overrides := Purchase{ID: 999, UserID: 2, CandidateID: 888, Status: "sold", ListedCookieID: "acc9", ListedItemID: "item-9"}

		// purchase、err 保存覆盖后的采购单与失败原因。
		purchase, err := fixture.service.CreatePurchaseFromCandidate(ctx, 1, candidateID, overrides)
		if err != nil {
			t.Fatalf("由候选创建采购单失败: %v", err)
		}
		if purchase.UserID != 1 || purchase.ID == 999 || purchase.CandidateID != candidateID ||
			purchase.Status != "pending_inspect" || purchase.ListedCookieID != "" || purchase.ListedItemID != "" {
			t.Fatalf("覆盖值不得伪造归属、来源候选与未发生的事实: %+v", purchase)
		}
	})
}

// TestCreatePurchaseFromCandidateRejectsMissingCandidate 验证候选不存在与跨用户两种失败，
// 且失败时不得写入任何采购单。
func TestCreatePurchaseFromCandidateRejectsMissingCandidate(t *testing.T) {
	// fixture 是本次测试的闭环夹具。
	fixture := newPipelineFixture(t, nil)
	// candidateID 是只属于用户 2 的候选主键。
	candidateID := pipelineSeedCandidate(t, fixture, 2, parsedCandidateSample())
	// ctx 是测试上下文。
	ctx := context.Background()

	// _, err 保存候选不存在时的失败原因。
	if _, err := fixture.service.CreatePurchaseFromCandidate(ctx, 1, 404, Purchase{}); !errors.Is(err, ErrCandidateNotFound) {
		t.Fatalf("候选不存在必须返回 ErrCandidateNotFound: %v", err)
	}
	// _, err 保存跨用户读取时的失败原因。
	if _, err := fixture.service.CreatePurchaseFromCandidate(ctx, 1, candidateID, Purchase{}); !errors.Is(err, ErrCandidateNotFound) {
		t.Fatalf("跨用户必须返回 ErrCandidateNotFound: %v", err)
	}
}

// TestCreatePurchaseFromCandidateSurvivesUpdate 验证闭环建单后再编辑不会丢掉来源候选主键。
func TestCreatePurchaseFromCandidateSurvivesUpdate(t *testing.T) {
	// fixture 是本次测试的闭环夹具。
	fixture := newPipelineFixture(t, nil)
	// candidateID 是预先写入仓储的候选主键。
	candidateID := pipelineSeedCandidate(t, fixture, 1, parsedCandidateSample())
	// ctx 是测试上下文。
	ctx := context.Background()

	// created、createErr 保存闭环建单结果与失败原因。
	created, createErr := fixture.service.CreatePurchaseFromCandidate(ctx, 1, candidateID, Purchase{})
	if createErr != nil {
		t.Fatalf("由候选创建采购单失败: %v", createErr)
	}
	// edited 是调用方编辑后的采购单；它不携带来源候选主键。
	edited := created
	edited.CandidateID = 0
	edited.Title = "编辑后的标题"
	// updated、updateErr 保存编辑结果与失败原因。
	updated, updateErr := fixture.ledger.UpdatePurchase(ctx, edited)
	if updateErr != nil {
		t.Fatalf("编辑采购单失败: %v", updateErr)
	}
	if updated.CandidateID != candidateID {
		t.Fatalf("编辑必须继承来源候选主键: candidate_id=%d want=%d", updated.CandidateID, candidateID)
	}
}

// TestBuildSampleRawTextSeparatesShippingStates 验证三种运费情形必须严格区分：
// 平台显式包邮才写「包邮」，运费未知必须写「运费未知」，两者都不得混成同一个结论。
func TestBuildSampleRawTextSeparatesShippingStates(t *testing.T) {
	// cases 是「名称、样本、期望运费行」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// sample 是待拼装的样本。
		sample MarketSample
		// wantShipping 是期望的运费行。
		wantShipping string
	}{
		{name: "平台显式包邮", sample: MarketSample{Title: "耳机", FreeShipping: true}, wantShipping: "运费：包邮"},
		{name: "运费可解析", sample: MarketSample{Title: "耳机", ShippingCents: 1200}, wantShipping: "运费：12.00 元"},
		{name: "运费未知不得当作包邮", sample: MarketSample{Title: "耳机"}, wantShipping: "运费：运费未知，待人工核对"},
	}
	// testCase 是当前遍历的运费情形。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// rawText 是拼装后的原文。
			rawText := buildSampleRawText(testCase.sample)
			if !strings.Contains(rawText, testCase.wantShipping) {
				t.Fatalf("运费行不符合预期:\n got=%q\nwant=%q", rawText, testCase.wantShipping)
			}
		})
	}
}

// TestBuildSampleRawTextSkipsEmptyFields 验证空字段不产生空标签，价格为 0 不写价格行。
func TestBuildSampleRawTextSkipsEmptyFields(t *testing.T) {
	// rawText 是只有标题的样本拼装结果。
	rawText := buildSampleRawText(MarketSample{Title: "  某品牌 X1 耳机  "})
	// lines 是按行切分的原文。
	lines := strings.Split(rawText, "\n")
	if len(lines) != 2 || lines[0] != "标题：某品牌 X1 耳机" {
		t.Fatalf("空字段不得产生空标签: %q", rawText)
	}
	if strings.Contains(rawText, "在售价") || strings.Contains(rawText, "成色：") || strings.Contains(rawText, "类目：") {
		t.Fatalf("价格为 0 与空文本字段必须整行跳过: %q", rawText)
	}
}

// TestBuildSampleRawTextRejectsContentlessSample 验证没有实质内容的样本返回空串：
// 运费声明不携带商品信息，不足以让一条空记录进入选品池。
func TestBuildSampleRawTextRejectsContentlessSample(t *testing.T) {
	// cases 是「名称、样本」组合，覆盖全空与只有运费声明两种情形。
	cases := []struct {
		// name 是子测试名称。
		name string
		// sample 是待拼装的样本。
		sample MarketSample
	}{
		{name: "全空样本", sample: MarketSample{}},
		{name: "只有运费声明", sample: MarketSample{FreeShipping: true}},
		{name: "只有空白文本", sample: MarketSample{Title: "   ", Category: "\t"}},
	}
	// testCase 是当前遍历的空样本情形。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			if rawText := buildSampleRawText(testCase.sample); rawText != "" { // rawText 是拼装出的候选原文，空样本必须为空串。
				t.Fatalf("没有实质内容的样本必须返回空串: %q", rawText)
			}
		})
	}
}

// TestCandidateTitleFromPrefersBrandAndModel 验证标题优先用「品牌 + 型号」，两者都为空时回落到原文截断。
func TestCandidateTitleFromPrefersBrandAndModel(t *testing.T) {
	// composed 是带品牌与型号的候选。
	composed := candidateTitleFrom(Candidate{RawText: "卖家标题：某品牌 X1 耳机", Parsed: ParsedCandidate{Brand: " 某品牌 ", Model: " X1 "}})
	if composed != "某品牌 X1" {
		t.Fatalf("品牌与型号必须去空白后拼接: %q", composed)
	}
	// onlyBrand 是只有品牌的候选。
	if onlyBrand := candidateTitleFrom(Candidate{RawText: "原文", Parsed: ParsedCandidate{Brand: "某品牌"}}); onlyBrand != "某品牌" {
		t.Fatalf("只有品牌时不得拼出多余空白: %q", onlyBrand)
	}
	// fallback 是解析降级、品牌与型号全空的候选。
	fallback := candidateTitleFrom(Candidate{RawText: "  卖家标题：某品牌 X1 耳机  "})
	if fallback != "卖家标题：某品牌 X1 耳机" {
		t.Fatalf("回落原文必须去除首尾空白: %q", fallback)
	}
	// long 是原文超长的候选；回落标题必须按 maxTitleRunes 截断。
	long := candidateTitleFrom(Candidate{RawText: strings.Repeat("长", maxTitleRunes+50)})
	if len([]rune(long)) != maxTitleRunes {
		t.Fatalf("回落标题必须截断到 %d 个字符: got=%d", maxTitleRunes, len([]rune(long)))
	}
}

// TestFirstNonEmptyPrefersCallerValue 验证覆盖值优先级：调用方值非空白时优先，否则回落预填值。
func TestFirstNonEmptyPrefersCallerValue(t *testing.T) {
	// cases 是「调用方值、预填值、期望结果」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// preferred 是调用方显式传入的值。
		preferred string
		// fallback 是预填值。
		fallback string
		// want 是期望结果。
		want string
	}{
		{name: "调用方优先", preferred: "  覆盖  ", fallback: "预填", want: "覆盖"},
		{name: "空白调用方回落", preferred: "   ", fallback: "  预填  ", want: "预填"},
		{name: "空调用方回落", preferred: "", fallback: "预填", want: "预填"},
		{name: "两者皆空", preferred: " ", fallback: "", want: ""},
	}
	// testCase 是当前遍历的优先级组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			if got := firstNonEmpty(testCase.preferred, testCase.fallback); got != testCase.want { // got 是实际采用的文本。
				t.Fatalf("firstNonEmpty(%q, %q)=%q want %q", testCase.preferred, testCase.fallback, got, testCase.want)
			}
		})
	}
}
