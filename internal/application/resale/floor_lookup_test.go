package resale

import (
	"context"
	"errors"
	"testing"
)

// TestNewFloorLookupServiceRejectsNilPort 验证必需端口缺失时构造失败。
func TestNewFloorLookupServiceRejectsNilPort(t *testing.T) {
	// service、err 保存 NewFloorLookupService 的返回结果与失败原因。
	service, err := NewFloorLookupService(nil)
	if err == nil || service != nil {
		t.Fatalf("端口缺失必须失败，got service=%v err=%v", service, err)
	}
}

// TestFloorForItemReturnsFrozenFloor 验证命中关联采购单时返回冻结底价。
func TestFloorForItemReturnsFrozenFloor(t *testing.T) {
	// floors、service 保存内存读取端口与待测服务。
	floors := newFakeFloorReader()
	// service、err 保存 NewFloorLookupService 的返回结果与失败原因。
	service, err := NewFloorLookupService(floors)
	if err != nil {
		t.Fatalf("NewFloorLookupService: %v", err)
	}
	floors.floors[floorKey("acc1", "item-1")] = 14457
	// floorCents、ok 保存查询结果与是否生效。
	floorCents, ok := service.FloorForItem(context.Background(), "acc1", "item-1")
	if !ok || floorCents != 14457 {
		t.Fatalf("底价查询异常: floor=%d ok=%v", floorCents, ok)
	}
}

// TestFloorForItemSkipsEmptyIdentifiers 验证上架账号或商品标识为空时不触达仓储。
func TestFloorForItemSkipsEmptyIdentifiers(t *testing.T) {
	// floors、service 保存内存读取端口与待测服务。
	floors := newFakeFloorReader()
	// service、err 保存 NewFloorLookupService 的返回结果与失败原因。
	service, err := NewFloorLookupService(floors)
	if err != nil {
		t.Fatalf("NewFloorLookupService: %v", err)
	}
	// cases 是「上架账号、商品标识」两种空值组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// cookieID 是上架账号标识。
		cookieID string
		// itemID 是平台商品标识。
		itemID string
	}{
		{name: "账号为空", cookieID: "", itemID: "item-1"},
		{name: "商品为空", cookieID: "acc1", itemID: ""},
		{name: "两者都为空", cookieID: "", itemID: ""},
	}
	// testCase 是当前遍历的空值组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// floorCents、ok 保存查询结果与是否生效。
			floorCents, ok := service.FloorForItem(context.Background(), testCase.cookieID, testCase.itemID)
			if ok || floorCents != 0 {
				t.Fatalf("空标识不应生效: floor=%d ok=%v", floorCents, ok)
			}
			if floors.calls != 0 {
				t.Fatalf("空标识不应触达仓储，calls=%d", floors.calls)
			}
		})
	}
}

// TestFloorForItemKeepsDiscountBehaviourWhenUnlinked 验证无关联采购单、读取失败与非正底价都不收紧边界。
func TestFloorForItemKeepsDiscountBehaviourWhenUnlinked(t *testing.T) {
	// floors、service 保存内存读取端口与待测服务。
	floors := newFakeFloorReader()
	// service、err 保存 NewFloorLookupService 的返回结果与失败原因。
	service, err := NewFloorLookupService(floors)
	if err != nil {
		t.Fatalf("NewFloorLookupService: %v", err)
	}
	// ctx 是测试上下文。
	ctx := context.Background()
	// 未命中：没有关联采购单。
	// floorCents、ok 保存查询结果与是否生效。
	if floorCents, ok := service.FloorForItem(ctx, "acc1", "missing"); ok || floorCents != 0 {
		t.Fatalf("未命中不应生效: floor=%d ok=%v", floorCents, ok)
	}
	// 读取失败：仓储故障时不得凭零底价放行。
	floors.err = errors.New("模拟底价读取失败")
	// floorCents、ok 保存查询结果与是否生效。
	if floorCents, ok := service.FloorForItem(ctx, "acc1", "item-1"); ok || floorCents != 0 {
		t.Fatalf("读取失败不应生效: floor=%d ok=%v", floorCents, ok)
	}
	// 非正底价：历史数据里的 0 底价不得被当成有效下限。
	floors.err = nil
	floors.floors[floorKey("acc1", "item-zero")] = 0
	// floorCents、ok 保存查询结果与是否生效。
	if floorCents, ok := service.FloorForItem(ctx, "acc1", "item-zero"); ok || floorCents != 0 {
		t.Fatalf("零底价不应生效: floor=%d ok=%v", floorCents, ok)
	}
}

// TestNewServiceSetCombinesEveryService 验证组合入口同时暴露十一个服务的方法，且方法名互不遮蔽。
func TestNewServiceSetCombinesEveryService(t *testing.T) {
	// ledger 保存台账夹具；market、screening 分别保存行情与筛选夹具。
	ledger, market, screening := newLedgerFixture(t), newMarketFixture(t), newScreeningFixture(t, nil)
	// candidates、candidateErr 保存选品池服务与构造失败原因；parser 传 nil 表示未配置 AI 的降级形态。
	candidates, candidateErr := NewCandidateService(newFakeCandidateRepository(), nil)
	if candidateErr != nil {
		t.Fatalf("NewCandidateService: %v", candidateErr)
	}
	// floors、lookupErr 保存底价读取端口与构造结果。
	floors, lookupErr := NewFloorLookupService(newFakeFloorReader())
	if lookupErr != nil {
		t.Fatalf("NewFloorLookupService: %v", lookupErr)
	}
	// inspections、inspectionErr 保存验货服务与构造失败原因。
	inspections, inspectionErr := NewInspectionService(newFakeInspectionRepository(), newFakePurchaseRepository(), newFakeInspectionImageOwnership())
	if inspectionErr != nil {
		t.Fatalf("NewInspectionService: %v", inspectionErr)
	}
	// drafts、draftErr 保存上架草稿服务与构造失败原因；writer、publisher、delister 与 knowledgeSyncer 传 nil
	// 表示未接入 AI 写稿、平台发布、下架与知识库同步能力，本用例只关心底价查询口径。
	drafts, draftErr := NewDraftService(newFakeDraftRepository(), newFakePurchaseRepository(), inspections, nil, nil, nil, nil)
	if draftErr != nil {
		t.Fatalf("NewDraftService: %v", draftErr)
	}
	// saleRepo、returnRepo 是销售单与退货的内存仓储；两者共用台账仓储校验归属。
	saleRepo, returnRepo := newFakeSaleRepository(), newFakeReturnRepository()
	// writer 是内存版跨仓储写入事务；销售单、退货与采购单状态必须同事务落地。
	writer := newFakeResaleWriter(saleRepo, returnRepo, ledger.purchases)
	// sales、saleErr 保存销售单服务与构造失败原因。
	sales, saleErr := NewSaleService(saleRepo, ledger.purchases, writer)
	if saleErr != nil {
		t.Fatalf("NewSaleService: %v", saleErr)
	}
	// returns、returnErr 保存退货对账服务与构造失败原因。
	returns, returnErr := NewReturnService(returnRepo, ledger.purchases, saleRepo, writer)
	if returnErr != nil {
		t.Fatalf("NewReturnService: %v", returnErr)
	}
	// profits、profitErr 保存毛利服务与构造失败原因；流动性明细端口用空替身表示尚无历史成交。
	profits, profitErr := NewProfitService(ledger.purchases, saleRepo, returnRepo, ledger.costs, newFakeLiquidityReader())
	if profitErr != nil {
		t.Fatalf("NewProfitService: %v", profitErr)
	}
	// pipeline、pipelineErr 保存闭环服务与构造失败原因；它复用台账、选品池与行情样本三个既有依赖。
	pipeline, pipelineErr := NewPipelineService(ledger.service, candidates, market.samples)
	if pipelineErr != nil {
		t.Fatalf("NewPipelineService: %v", pipelineErr)
	}
	// set 是组合后的单一入口；受控改价服务在本用例不参与，因此显式传 nil（未装配）。
	set := NewServiceSet(ledger.service, floors, market.service, candidates, screening.service, inspections, drafts, sales, returns, profits, pipeline, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// saleList、saleListErr 保存通过组合入口读取销售单的结果与失败原因；尚无成交时必须是空切片而不是 nil。
	saleList, saleListErr := set.ListSales(ctx, 1)
	if saleListErr != nil || saleList == nil || len(saleList) != 0 {
		t.Fatalf("组合入口销售单列表异常: list=%+v err=%v", saleList, saleListErr)
	}
	// pressureList、pressureErr 保存通过组合入口读取压货提醒的结果与失败原因；阈值为 0 时必须是不报错的空列表。
	pressureList, pressureErr := set.ListPressures(ctx, 1)
	if pressureErr != nil || pressureList == nil || len(pressureList) != 0 {
		t.Fatalf("组合入口压货提醒异常: list=%+v err=%v", pressureList, pressureErr)
	}
	// _, returnErrFromSet 保存通过组合入口读取退货记录的失败原因；采购单不存在时必须是确定性的「不存在」。
	if _, returnErrFromSet := set.ListReturns(ctx, 1, 404); !errors.Is(returnErrFromSet, ErrPurchaseNotFound) {
		t.Fatalf("组合入口退货列表异常: %v", returnErrFromSet)
	}
	// created、err 保存通过组合入口创建采购单的结果与失败原因。
	created, err := set.CreatePurchase(ctx, validPurchase())
	if err != nil || created.FloorPriceCents != 14457 {
		t.Fatalf("组合入口台账方法异常: %+v err=%v", created, err)
	}
	// floorCents、ok 保存通过组合入口查询底价的结果与是否生效。
	if floorCents, ok := set.FloorForItem(ctx, "acc1", "item-1"); ok || floorCents != 0 {
		t.Fatalf("组合入口底价方法异常: floor=%d ok=%v", floorCents, ok)
	}
	// added、addErr 保存通过组合入口录入候选的结果与失败原因；未配置 AI 时必须走降级而不是报错。
	added, addErr := set.AddCandidate(ctx, 1, "卖家标题：某品牌 X1 199 包邮")
	if addErr != nil || added.ID == 0 || len(added.Parsed.Notes) != 1 || added.Parsed.Notes[0] != noteUnconfiguredAI {
		t.Fatalf("组合入口候选录入异常: %+v err=%v", added, addErr)
	}
	// _, screenErr 保存通过组合入口筛选候选的失败原因；候选由 AddCandidate 写入筛选服务的独立仓储，
	// 因此这里断言的是「候选不存在」这一确定性结果，用于证明 ScreenCandidate 没有被其他嵌入服务遮蔽。
	_, screenErr := set.ScreenCandidate(ctx, 1, added.ID)
	if !errors.Is(screenErr, ErrCandidateNotFound) {
		t.Fatalf("组合入口筛选方法异常: %v", screenErr)
	}
	// _, listErr 保存通过组合入口读取行情样本的失败原因；空关键词必须被应用层校验拒绝且不触达存储层。
	_, listErr := set.ListSamples(ctx, 1, "   ", 0)
	if listErr == nil {
		t.Fatal("组合入口行情样本列表异常：空关键词应被拒绝")
	}
	// _, searchErr 保存通过组合入口发起行情搜索的失败原因；账号标识为空必须在平台请求之前被拒绝。
	_, searchErr := set.SearchMarket(ctx, 1, "", "耳机")
	if searchErr == nil || market.searcher.calls != 0 {
		t.Fatalf("组合入口行情搜索方法异常: err=%v calls=%d", searchErr, market.searcher.calls)
	}
	// _, promoteErr 保存通过组合入口把样本录入选品池的失败原因；样本不存在必须是确定性的「不存在」，
	// 用于证明闭环服务的方法没有被其他嵌入服务遮蔽。
	if _, promoteErr := set.PromoteSampleToCandidate(ctx, 1, 404); !errors.Is(promoteErr, ErrMarketSampleNotFound) {
		t.Fatalf("组合入口闭环方法异常: %v", promoteErr)
	}
}

// TestNewServiceSetKeepsNilServicesUnset 验证任一服务为 nil 时对应字段保持未装配，
// 调用方得到空指针错误而不是静默成功：组合根漏装配必须暴露，不能被误认为服务可用。
func TestNewServiceSetKeepsNilServicesUnset(t *testing.T) {
	// ledger 保存台账夹具；market 保存行情夹具。
	ledger, market := newLedgerFixture(t), newMarketFixture(t)
	// set 是只装配了台账与行情两个服务的组合入口。
	set := NewServiceSet(ledger.service, nil, market.service, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	if set.Service != ledger.service || set.MarketService != market.service {
		t.Fatalf("已传入的服务必须原样装配: %+v", set)
	}
	if set.FloorLookupService != nil || set.CandidateService != nil || set.ScreeningService != nil ||
		set.InspectionService != nil || set.DraftService != nil ||
		set.SaleService != nil || set.ReturnService != nil || set.ProfitService != nil ||
		set.PipelineService != nil || set.RepriceService != nil {
		t.Fatalf("未传入的服务必须保持未装配: %+v", set)
	}
}
