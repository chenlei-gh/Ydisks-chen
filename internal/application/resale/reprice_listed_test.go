package resale

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// 老商品改价用例的固定错误：每条错误对应平台阶段的一种失败形态，分类结果决定本次尝试能否被再次自动重放。
var (
	// errListedRepriceCredentialUnavailable 是模拟账号凭证不可用的固定错误；凭证读取发生在平台请求发出之前，
	// 平台什么都没收到，因此它绝不能被翻译成不确定，使用者补齐凭证后必须还能再次尝试。
	errListedRepriceCredentialUnavailable = errors.New("模拟老商品改价账号凭证不可用")
	// errListedRepricePlatformUnavailable 是模拟平台改价服务不可用的固定错误；适配器会把它与不确定哨兵一起返回，
	// 应用层必须据此永久禁止自动重放。
	errListedRepricePlatformUnavailable = errors.New("模拟老商品改价平台服务不可用")
)

// callListedReprice 对夹具里的老商品发起一次改价调用。
// t 是当前测试句柄；fixture 是已上架夹具；purchaseID 是被改价采购单的主键；targetCents 是改价目标，单位为分。
// 返回值依次是改价结果与失败原因。
func callListedReprice(t *testing.T, fixture *repriceFixture, purchaseID, targetCents int64) (DraftRepriceResult, error) {
	t.Helper()
	return fixture.service.RepriceListedItem(context.Background(), repriceFixtureUserID, purchaseID, targetCents)
}

// markListedPurchaseStatus 直接改写夹具采购单的状态，用于构造非已上架的闸门形态。
// fixture 是已上架夹具；status 是要写入的采购单状态。
func markListedPurchaseStatus(fixture *repriceFixture, status string) {
	// stored 是夹具里主键为 1 的采购单；夹具构造阶段必然写入它。
	stored := fixture.purchases.purchases[repriceFixturePurchaseID]
	stored.Status = status
	fixture.purchases.purchases[repriceFixturePurchaseID] = stored
}

// markListedPurchaseItemID 直接改写夹具采购单的平台商品标识，用于构造缺少商品标识的闸门形态。
// fixture 是已上架夹具；itemID 是要写入的平台商品标识。
func markListedPurchaseItemID(fixture *repriceFixture, itemID string) {
	// stored 是夹具里主键为 1 的采购单；夹具构造阶段必然写入它。
	stored := fixture.purchases.purchases[repriceFixturePurchaseID]
	stored.ListedItemID = itemID
	fixture.purchases.purchases[repriceFixturePurchaseID] = stored
}

// seedDraftContactEvents 预置 count 条草稿改价来源的联系事件，用来证明草稿改价与老商品改价共用同一份账号配额。
// t 是当前测试句柄；fixture 是已上架夹具；count 是预置条数；cookieID 是这些事件归属的账号标识。
func seedDraftContactEvents(t *testing.T, fixture *repriceFixture, count int, cookieID string) {
	t.Helper()
	// index 是当前预置事件的下标；逐条向前间隔 60 秒，最新一条距今 600 秒，落在最小间隔之外且全部在单日窗口内。
	for index := 0; index < count; index++ {
		fixture.seedEvent(t, RepriceEvent{
			UserID: repriceFixtureUserID, PurchaseID: repriceFixturePurchaseID, DraftID: repriceFixtureDraftID,
			CookieID: cookieID, ItemID: repriceFixtureItemID,
			Status: RepriceStatusApplied, PlatformContacted: true,
			CreatedAtUnix: repriceFixtureNowUnix - 600 - int64(index)*60,
		})
	}
}

// assertListedRepriceAudit 断言最近一条审计来自老商品改价：草稿主键必须为 0，状态与联系平台标记必须符合期望。
// t 是当前测试句柄；fixture 是已上架夹具；wantStatus 是期望的审计状态；wantContacted 是期望的联系平台标记。
// 返回值是最近一条审计事件，供调用方继续核对价格、底价与摘要字段。
func assertListedRepriceAudit(t *testing.T, fixture *repriceFixture, wantStatus string, wantContacted bool) RepriceEvent {
	t.Helper()
	// event 是最近追加的审计事件。
	event := fixture.lastEvent(t)
	if event.DraftID != 0 {
		t.Fatalf("老商品改价的审计草稿主键必须为 0: %+v", event)
	}
	if event.Status != wantStatus || event.PlatformContacted != wantContacted {
		t.Fatalf("审计状态=%s 联系平台=%t，期望 %s / %t: %+v", event.Status, event.PlatformContacted, wantStatus, wantContacted, event)
	}
	if event.UserID != repriceFixtureUserID {
		t.Fatalf("审计必须按发起用户归属: %+v", event)
	}
	return event
}

// assertListedRepriceSkipped 断言本地闸门拦下时平台零请求、结果标记为被拦下且两个价格都保持 0。
// t 是当前测试句柄；fixture 是已上架夹具；result 是本次改价结果。
func assertListedRepriceSkipped(t *testing.T, fixture *repriceFixture, result DraftRepriceResult) {
	t.Helper()
	fixture.assertNoPlatformCall(t)
	if !result.Skipped {
		t.Fatalf("本地闸门拦下时结果必须标记为被拦下: %+v", result)
	}
	if result.AppliedPriceCents != 0 || result.BeforePriceCents != 0 {
		t.Fatalf("本地闸门拦下时两个价格都必须保持 0: %+v", result)
	}
	assertListedRepriceAudit(t, fixture, RepriceStatusSkipped, false)
}

// TestRepriceListedItemRejectsEveryLocalGateBeforePlatformRequest 验证老商品改价的每一道本地闸门都在发起平台请求之前拦下：
// 平台改价端口调用计数必须为 0，被拦下的尝试写 skipped 审计且草稿主键为 0。
func TestRepriceListedItemRejectsEveryLocalGateBeforePlatformRequest(t *testing.T) {
	// cases 保存全部必须在平台请求之前被拦下的闸门形态。
	cases := []struct {
		// name 是子测试名，对应闸门形态的中文说明。
		name string
		// purchaseID 是本次调用定位采购单用的主键；用偏移值可以构造「采购单不存在」。
		purchaseID int64
		// targetCents 是本次调用的改价目标，单位为分。
		targetCents int64
		// prepare 把夹具改写成该闸门形态；无需改写时为 nil。
		prepare func(t *testing.T, fixture *repriceFixture)
		// wantErr 是期望通过 errors.Is 命中的哨兵。
		wantErr error
	}{
		{
			name: "采购单不存在", purchaseID: repriceFixturePurchaseID + 9000,
			targetCents: repriceFixtureTargetPriceCents, wantErr: ErrPurchaseNotFound,
		},
		{
			name: "采购单读取失败", purchaseID: repriceFixturePurchaseID,
			targetCents: repriceFixtureTargetPriceCents, wantErr: errFakePurchaseStorage,
			// prepare 让采购台账读取直接失败，模拟仓储故障。
			prepare: func(_ *testing.T, fixture *repriceFixture) { fixture.purchases.getErr = errFakePurchaseStorage },
		},
		{
			name: "采购单已售出", purchaseID: repriceFixturePurchaseID,
			targetCents: repriceFixtureTargetPriceCents, wantErr: ErrListedPurchaseNotListed,
			// prepare 把采购单改写成已售出；已成交的采购单不再对应可改价的在售商品。
			prepare: func(_ *testing.T, fixture *repriceFixture) { markListedPurchaseStatus(fixture, "sold") },
		},
		{
			name: "采购单已退货", purchaseID: repriceFixturePurchaseID,
			targetCents: repriceFixtureTargetPriceCents, wantErr: ErrListedPurchaseNotListed,
			// prepare 把采购单改写成已退货；已退货的采购单不再对应可改价的在售商品。
			prepare: func(_ *testing.T, fixture *repriceFixture) { markListedPurchaseStatus(fixture, "returned") },
		},
		{
			name: "采购单已放弃", purchaseID: repriceFixturePurchaseID,
			targetCents: repriceFixtureTargetPriceCents, wantErr: ErrListedPurchaseNotListed,
			// prepare 把采购单改写成已放弃；已放弃的采购单不再对应可改价的在售商品。
			prepare: func(_ *testing.T, fixture *repriceFixture) { markListedPurchaseStatus(fixture, "abandoned") },
		},
		{
			name: "缺少平台商品标识", purchaseID: repriceFixturePurchaseID,
			targetCents: repriceFixtureTargetPriceCents, wantErr: ErrListedItemIDMissing,
			// prepare 清空平台商品标识；缺失时绝不降级为按标题猜商品。
			prepare: func(_ *testing.T, fixture *repriceFixture) { markListedPurchaseItemID(fixture, "") },
		},
		{
			name: "平台商品标识只有空白", purchaseID: repriceFixturePurchaseID,
			targetCents: repriceFixtureTargetPriceCents, wantErr: ErrListedItemIDMissing,
			// prepare 把平台商品标识写成纯空白；去空白后为空同样无法定位平台商品。
			prepare: func(_ *testing.T, fixture *repriceFixture) { markListedPurchaseItemID(fixture, "   ") },
		},
		{
			name: "冻结底价读取失败", purchaseID: repriceFixturePurchaseID,
			targetCents: repriceFixtureTargetPriceCents, wantErr: errRepriceFloorReadFailed,
			// prepare 让底价端口整体失败，模拟反查故障；它与无关联采购单语义不同。
			prepare: func(_ *testing.T, fixture *repriceFixture) { fixture.floors.err = errRepriceFloorReadFailed },
		},
		{
			name: "无关联采购单", purchaseID: repriceFixturePurchaseID,
			targetCents: repriceFixtureTargetPriceCents, wantErr: ErrNoFloor,
			// prepare 删掉该商品的底价记录，使反查落空；成本下限未知时改价一律拒绝。
			prepare: func(_ *testing.T, fixture *repriceFixture) {
				delete(fixture.floors.floors, floorKey(repriceFixtureCookieID, repriceFixtureItemID))
			},
		},
		{
			name: "冻结底价为零", purchaseID: repriceFixturePurchaseID,
			targetCents: repriceFixtureTargetPriceCents, wantErr: ErrListedRepriceInvalidFloor,
			// prepare 把底价改成零；零底价意味着命中的行没有成本事实，不能当作没有下限。
			prepare: func(_ *testing.T, fixture *repriceFixture) {
				fixture.floors.floors[floorKey(repriceFixtureCookieID, repriceFixtureItemID)] = 0
			},
		},
		{
			name: "冻结底价为负", purchaseID: repriceFixturePurchaseID,
			targetCents: repriceFixtureTargetPriceCents, wantErr: ErrListedRepriceInvalidFloor,
			// prepare 把底价改成负值；非正底价同样无法当作有效成本下限。
			prepare: func(_ *testing.T, fixture *repriceFixture) {
				fixture.floors.floors[floorKey(repriceFixtureCookieID, repriceFixtureItemID)] = -1
			},
		},
		{
			name: "改价目标跌破冻结底价", purchaseID: repriceFixturePurchaseID,
			targetCents: repriceFixtureFloorPriceCents - 1, wantErr: ErrRepriceFloorBreach,
		},
		{
			name: "距上次平台联系不足最小间隔", purchaseID: repriceFixturePurchaseID,
			targetCents: repriceFixtureTargetPriceCents, wantErr: ErrRepriceRateLimited,
			// prepare 预置一条距今不足最小间隔的草稿改价联系事件；频率按账号聚合，老商品改价必须被同一份配额拦下。
			prepare: func(t *testing.T, fixture *repriceFixture) {
				fixture.seedEvent(t, RepriceEvent{
					UserID: repriceFixtureUserID, PurchaseID: repriceFixturePurchaseID, DraftID: repriceFixtureDraftID,
					CookieID: repriceFixtureCookieID, ItemID: repriceFixtureItemID,
					Status: RepriceStatusApplied, PlatformContacted: true,
					CreatedAtUnix: repriceFixtureNowUnix - (RepriceMinIntervalSeconds - 1),
				})
			},
		},
		{
			name: "单日平台改价次数已达上限", purchaseID: repriceFixturePurchaseID,
			targetCents: repriceFixtureTargetPriceCents, wantErr: ErrRepriceRateLimited,
			// prepare 预置满单日上限的草稿改价联系事件；两种来源共用同一份单日配额。
			prepare: func(t *testing.T, fixture *repriceFixture) {
				seedDraftContactEvents(t, fixture, RepriceDailyCap, repriceFixtureCookieID)
			},
		},
		{
			name: "最近联系时间读取失败", purchaseID: repriceFixturePurchaseID,
			targetCents: repriceFixtureTargetPriceCents, wantErr: errRepriceAuditReadFailed,
			// prepare 让最近联系时间读取失败；读不到间隔依据时少发一次请求永远更安全。
			prepare: func(_ *testing.T, fixture *repriceFixture) { fixture.events.lastContactErr = errRepriceAuditReadFailed },
		},
		{
			name: "单日次数统计失败", purchaseID: repriceFixturePurchaseID,
			targetCents: repriceFixtureTargetPriceCents, wantErr: errRepriceAuditReadFailed,
			// prepare 让单日次数统计失败；无法确认是否超限时一律拒绝。
			prepare: func(_ *testing.T, fixture *repriceFixture) { fixture.events.countErr = errRepriceAuditReadFailed },
		},
		{
			name: "熔断：该账号最近一次改价结果不确定", purchaseID: repriceFixturePurchaseID,
			targetCents: repriceFixtureTargetPriceCents, wantErr: ErrRepriceCircuitOpen,
			// prepare 预置该账号最近一次不确定结果；熔断是永久状态，本批不提供自动恢复路径。
			prepare: func(t *testing.T, fixture *repriceFixture) {
				fixture.seedEvent(t, RepriceEvent{
					UserID: repriceFixtureUserID, PurchaseID: repriceFixturePurchaseID, DraftID: repriceFixtureDraftID,
					CookieID: repriceFixtureCookieID, ItemID: repriceFixtureItemID,
					Status: RepriceStatusUncertain, PlatformContacted: true, CreatedAtUnix: repriceFixtureNowUnix - 600,
				})
			},
		},
		{
			name: "熔断：审计列表读取失败", purchaseID: repriceFixturePurchaseID,
			targetCents: repriceFixtureTargetPriceCents, wantErr: ErrRepriceCircuitOpen,
			// prepare 让审计列表读取失败；无法证明该账号最近一次平台结果时按熔断处理。
			prepare: func(_ *testing.T, fixture *repriceFixture) { fixture.events.listErr = errRepriceAuditReadFailed },
		},
		{
			name: "熔断：审计窗口饱和且找不到本账号联系记录", purchaseID: repriceFixturePurchaseID,
			targetCents: repriceFixtureTargetPriceCents, wantErr: ErrRepriceCircuitOpen,
			// prepare 预置满一个审计窗口的其他账号联系事件；更早的历史可能含本账号的不确定结果。
			prepare: func(t *testing.T, fixture *repriceFixture) {
				// index 是当前预置事件的下标。
				for index := 0; index < repriceCircuitScanLimit; index++ {
					fixture.seedEvent(t, RepriceEvent{
						UserID: repriceFixtureUserID, CookieID: repriceFixtureOtherCookieID, ItemID: repriceFixtureItemID,
						Status: RepriceStatusApplied, PlatformContacted: true,
						CreatedAtUnix: repriceFixtureNowUnix - 600 - int64(index)*60,
					})
				}
			},
		},
	}
	// gateCase 是当前遍历到的闸门形态。
	for _, gateCase := range cases {
		// t.Run 的匿名函数在独立子测试里执行单个闸门形态：重建夹具、发起一次改价并断言平台零请求。
		t.Run(gateCase.name, func(t *testing.T) {
			// fixture 是已上架夹具；每次迭代重建，避免上一次调用的审计影响本次判定。
			fixture := newRepriceFixture(t)
			if gateCase.prepare != nil {
				gateCase.prepare(t, fixture)
			}
			// result、repriceErr 分别是改价结果与失败原因。
			result, repriceErr := callListedReprice(t, fixture, gateCase.purchaseID, gateCase.targetCents)
			if !errors.Is(repriceErr, gateCase.wantErr) {
				t.Fatalf("必须命中期望哨兵 %v: %v", gateCase.wantErr, repriceErr)
			}
			assertListedRepriceSkipped(t, fixture, result)
		})
	}
}

// TestRepriceListedItemRejectsNonPositiveTarget 验证改价目标非正时返回可直接展示的输入校验错误，平台零请求。
func TestRepriceListedItemRejectsNonPositiveTarget(t *testing.T) {
	// targets 保存全部必须被拒绝的改价目标，单位为分。
	targets := []int64{0, -1}
	// target 是当前遍历到的改价目标。
	for _, target := range targets {
		// t.Run 的匿名函数在独立子测试里验证单个非法目标；每次迭代重建夹具，避免上一次调用的审计影响本次判定。
		t.Run(FormatCents(target), func(t *testing.T) {
			// fixture 是已上架夹具。
			fixture := newRepriceFixture(t)
			// result、repriceErr 分别是改价结果与失败原因。
			result, repriceErr := callListedReprice(t, fixture, repriceFixturePurchaseID, target)
			// validationErr 保存错误链中的输入校验错误。
			var validationErr *ValidationError
			if !errors.As(repriceErr, &validationErr) {
				t.Fatalf("非正改价目标必须返回输入校验错误: %v", repriceErr)
			}
			assertListedRepriceSkipped(t, fixture, result)
		})
	}
}

// TestRepriceListedItemRejectsWithoutRepricer 验证组合根未接入改价能力时返回明确错误「改价能力未接入」，
// 平台零请求并写 skipped 审计。
func TestRepriceListedItemRejectsWithoutRepricer(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	// service、serviceErr 是摘掉改价端口后的服务及其构造错误；注入时钟是固定读数的匿名函数，保证时间基准确定。
	service, serviceErr := NewRepriceService(fixture.drafts, fixture.purchases, fixture.floors, fixture.events, nil, func() int64 { return repriceFixtureNowUnix })
	if serviceErr != nil {
		t.Fatalf("NewRepriceService: %v", serviceErr)
	}
	// result、repriceErr 分别是改价结果与失败原因。
	result, repriceErr := service.RepriceListedItem(context.Background(), repriceFixtureUserID, repriceFixturePurchaseID, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, errRepriceNotWired) || !strings.Contains(repriceErr.Error(), "改价能力未接入") {
		t.Fatalf("未接入改价能力必须返回明确错误: %v", repriceErr)
	}
	assertListedRepriceSkipped(t, fixture, result)
}

// TestRepriceListedItemRejectsNilService 验证服务未装配时在触碰任何状态之前早退：
// nil 接收者调用注入时钟会崩溃，而崩溃会逃逸成改价端点契约里不存在的 500。
func TestRepriceListedItemRejectsNilService(t *testing.T) {
	// nilService 是未装配的受控改价服务。
	var nilService *RepriceService
	// result、repriceErr 分别是改价结果与失败原因。
	result, repriceErr := nilService.RepriceListedItem(context.Background(), repriceFixtureUserID, repriceFixturePurchaseID, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, errRepriceNotWired) {
		t.Fatalf("未装配服务必须返回明确错误: %v", repriceErr)
	}
	if result != (DraftRepriceResult{}) {
		t.Fatalf("未装配服务不得返回任何改价事实: %+v", result)
	}
}

// TestRepriceListedItemKeepsUnconfirmedFactsOutOfAudit 验证审计只记录已确认的事实：
// 采购单未确认时不得写入账号、商品标识与底价；采购单已确认但底价未确认时底价必须留 0。
func TestRepriceListedItemKeepsUnconfirmedFactsOutOfAudit(t *testing.T) {
	// missingFixture 是采购单不存在的夹具。
	missingFixture := newRepriceFixture(t)
	// _, missingErr 保存采购单不存在时的失败原因。
	_, missingErr := callListedReprice(t, missingFixture, repriceFixturePurchaseID+9000, repriceFixtureTargetPriceCents)
	if !errors.Is(missingErr, ErrPurchaseNotFound) {
		t.Fatalf("采购单不存在必须命中 ErrPurchaseNotFound: %v", missingErr)
	}
	missingFixture.assertNoPlatformCall(t)
	// missingEvent 是采购单不存在时的审计事件。
	missingEvent := assertListedRepriceAudit(t, missingFixture, RepriceStatusSkipped, false)
	if missingEvent.CookieID != "" || missingEvent.ItemID != "" || missingEvent.FloorPriceCents != 0 {
		t.Fatalf("采购单未确认时审计不得写入未确认事实: %+v", missingEvent)
	}
	if missingEvent.PurchaseID != repriceFixturePurchaseID+9000 {
		t.Fatalf("审计必须记录调用方给出的采购单主键用于定位: %+v", missingEvent)
	}

	// floorFixture 是查不到关联采购单的夹具；采购单已确认但成本下限未知。
	floorFixture := newRepriceFixture(t)
	delete(floorFixture.floors.floors, floorKey(repriceFixtureCookieID, repriceFixtureItemID))
	// _, floorErr 保存无关联采购单时的失败原因。
	_, floorErr := callListedReprice(t, floorFixture, repriceFixturePurchaseID, repriceFixtureTargetPriceCents)
	if !errors.Is(floorErr, ErrNoFloor) {
		t.Fatalf("无关联采购单必须命中 ErrNoFloor: %v", floorErr)
	}
	floorFixture.assertNoPlatformCall(t)
	// floorEvent 是无关联采购单时的审计事件。
	floorEvent := assertListedRepriceAudit(t, floorFixture, RepriceStatusSkipped, false)
	if floorEvent.CookieID != repriceFixtureCookieID || floorEvent.ItemID != repriceFixtureItemID {
		t.Fatalf("采购单已确认时审计必须如实记录账号与商品标识: %+v", floorEvent)
	}
	if floorEvent.FloorPriceCents != 0 {
		t.Fatalf("底价未确认时审计不得写入底价: %+v", floorEvent)
	}
	if !strings.Contains(floorEvent.Reason, "无关联采购单") {
		t.Fatalf("审计原因必须说明无关联采购单: %q", floorEvent.Reason)
	}
}

// TestRepriceListedItemAllowsPriceEqualToFloor 验证改价目标恰好等于冻结底价时允许执行：
// 底价是下限而不是禁区，等于不算跌破。
func TestRepriceListedItemAllowsPriceEqualToFloor(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	fixture.repricer.result = DraftRepriceResult{
		BeforePriceCents: repriceFixtureCurrentPriceCents, AppliedPriceCents: repriceFixtureFloorPriceCents,
	}
	// result、repriceErr 分别是改价结果与失败原因；目标价恰好等于冻结底价。
	result, repriceErr := callListedReprice(t, fixture, repriceFixturePurchaseID, repriceFixtureFloorPriceCents)
	if repriceErr != nil {
		t.Fatalf("等于底价必须允许执行: %v", repriceErr)
	}
	if fixture.repricer.calls != 1 || result.AppliedPriceCents != repriceFixtureFloorPriceCents {
		t.Fatalf("等于底价必须恰好发起一次平台改价并生效: calls=%d result=%+v", fixture.repricer.calls, result)
	}
}

// TestRepriceListedItemAllowsBoundaryFrequency 验证频率闸门的两条放行边界：
// 距上次联系恰好等于最小间隔、单日次数仍低于上限时都允许执行，闸门不是一律拒绝。
func TestRepriceListedItemAllowsBoundaryFrequency(t *testing.T) {
	// intervalFixture 是距上次联系恰好等于最小间隔的夹具。
	intervalFixture := newRepriceFixture(t)
	intervalFixture.seedEvent(t, RepriceEvent{
		UserID: repriceFixtureUserID, PurchaseID: repriceFixturePurchaseID, DraftID: repriceFixtureDraftID,
		CookieID: repriceFixtureCookieID, ItemID: repriceFixtureItemID,
		Status: RepriceStatusApplied, PlatformContacted: true,
		CreatedAtUnix: repriceFixtureNowUnix - RepriceMinIntervalSeconds,
	})
	// _, intervalErr 保存恰好等于最小间隔时的失败原因。
	_, intervalErr := callListedReprice(t, intervalFixture, repriceFixturePurchaseID, repriceFixtureTargetPriceCents)
	if intervalErr != nil {
		t.Fatalf("恰好等于最小间隔必须允许执行: %v", intervalErr)
	}
	if intervalFixture.repricer.calls != 1 {
		t.Fatalf("允许执行时必须恰好一次平台改价: %d", intervalFixture.repricer.calls)
	}

	// capFixture 是单日次数仍低于上限的夹具。
	capFixture := newRepriceFixture(t)
	seedDraftContactEvents(t, capFixture, RepriceDailyCap-1, repriceFixtureCookieID)
	// _, capErr 保存低于日上限时的失败原因。
	_, capErr := callListedReprice(t, capFixture, repriceFixturePurchaseID, repriceFixtureTargetPriceCents)
	if capErr != nil {
		t.Fatalf("低于日上限必须允许执行: %v", capErr)
	}
	if capFixture.repricer.calls != 1 {
		t.Fatalf("允许执行时必须恰好一次平台改价: %d", capFixture.repricer.calls)
	}
}

// TestRepriceListedItemClassifiesPlatformFailures 验证平台阶段的每种失败都落到正确的分类：
// 平台明确拒绝与凭证不可用允许修正条件后再次尝试，平台不可用与上下文已取消必须永久禁止自动重放，
// 平台侧本地闸门拦下时如实记录写前平台快照售价且不得置不确定。
func TestRepriceListedItemClassifiesPlatformFailures(t *testing.T) {
	// cases 保存平台阶段必须被正确分类的失败形态。
	cases := []struct {
		// name 是子测试名，对应失败形态的中文说明。
		name string
		// platformErr 是平台改价端口返回的错误。
		platformErr error
		// cancelContext 表示是否在调用之前取消上下文。
		cancelContext bool
		// wantErr 是该形态必须命中的哨兵。
		wantErr error
		// wantUncertain 表示该形态是否必须命中不确定哨兵。
		wantUncertain bool
		// wantBeforePriceCents 是期望记入结果与审计的写前平台快照售价，单位为分。
		wantBeforePriceCents int64
		// wantReasonFragment 是审计摘要必须包含的中文片段。
		wantReasonFragment string
	}{
		{
			name: "平台明确拒绝", platformErr: errRepricePlatformRejected, wantErr: errRepricePlatformRejected,
			wantBeforePriceCents: 0, wantReasonFragment: "平台明确拒绝改价或未收到请求",
		},
		{
			name: "凭证不可用", platformErr: errListedRepriceCredentialUnavailable, wantErr: errListedRepriceCredentialUnavailable,
			wantBeforePriceCents: 0, wantReasonFragment: "平台明确拒绝改价或未收到请求",
		},
		{
			name: "平台不可用", platformErr: fmt.Errorf("%w：%w", ErrRepriceUncertain, errListedRepricePlatformUnavailable),
			wantErr: errListedRepricePlatformUnavailable, wantUncertain: true,
			wantBeforePriceCents: 0, wantReasonFragment: "平台改价结果不确定",
		},
		{
			name: "上下文已取消", platformErr: errRepricePlatformZeroRequest, cancelContext: true,
			wantErr: errRepricePlatformZeroRequest, wantUncertain: true,
			wantBeforePriceCents: 0, wantReasonFragment: "平台改价结果不确定",
		},
		{
			name: "平台侧本地闸门只降不涨",
			platformErr: errors.Join(ErrRepriceLocalGate, &RepriceLocalGateError{
				Kind: RepriceGateNotDecrease, BeforePriceCents: repriceFixtureCurrentPriceCents,
			}),
			wantErr: ErrRepriceLocalGate, wantBeforePriceCents: repriceFixtureCurrentPriceCents,
			wantReasonFragment: "平台当前售价不高于改价目标",
		},
	}
	// failureCase 是当前遍历到的失败形态。
	for _, failureCase := range cases {
		// t.Run 的匿名函数在独立子测试里验证单个失败形态的分类；每次迭代重建夹具，避免上一次调用的审计影响本次判定。
		t.Run(failureCase.name, func(t *testing.T) {
			// fixture 是已上架夹具。
			fixture := newRepriceFixture(t)
			fixture.repricer.err = failureCase.platformErr
			// ctx、cancel 分别是本次调用使用的上下文与取消函数。
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if failureCase.cancelContext {
				cancel()
			}
			// result、repriceErr 分别是改价结果与失败原因。
			result, repriceErr := fixture.service.RepriceListedItem(ctx, repriceFixtureUserID, repriceFixturePurchaseID, repriceFixtureTargetPriceCents)
			if !errors.Is(repriceErr, failureCase.wantErr) {
				t.Fatalf("必须命中期望哨兵 %v: %v", failureCase.wantErr, repriceErr)
			}
			if errors.Is(repriceErr, ErrRepriceUncertain) != failureCase.wantUncertain {
				t.Fatalf("不确定分类不符合期望 want=%t: %v", failureCase.wantUncertain, repriceErr)
			}
			if fixture.repricer.calls != 1 {
				t.Fatalf("平台阶段必须恰好一次平台请求且不重试: %d", fixture.repricer.calls)
			}
			if result.AppliedPriceCents != 0 {
				t.Fatalf("写请求未生效时生效价必须保持 0: %+v", result)
			}
			if result.BeforePriceCents != failureCase.wantBeforePriceCents {
				t.Fatalf("写前平台快照售价必须如实记录 want=%d: %+v", failureCase.wantBeforePriceCents, result)
			}
			// wantStatus 是该形态期望的审计状态：不确定形态写 uncertain，其余写 rejected。
			wantStatus := RepriceStatusRejected
			if failureCase.wantUncertain {
				wantStatus = RepriceStatusUncertain
			}
			// event 是本次尝试的审计事件。
			event := assertListedRepriceAudit(t, fixture, wantStatus, true)
			if event.BeforePriceCents != failureCase.wantBeforePriceCents || event.AfterPriceCents != 0 {
				t.Fatalf("审计价格必须与结果一致: %+v", event)
			}
			if !strings.Contains(event.Reason, failureCase.wantReasonFragment) {
				t.Fatalf("审计摘要必须含 %q: %q", failureCase.wantReasonFragment, event.Reason)
			}
		})
	}
}

// TestRepriceListedItemMarksUncertainWhenResultVerificationFails 验证平台返回成功但三项核对任一不成立时绝不谎报 applied：
// 必须带不确定哨兵，审计写 uncertain，且传输层的成功判据必须为假。
func TestRepriceListedItemMarksUncertainWhenResultVerificationFails(t *testing.T) {
	// cases 保存平台返回成功但无法证明按要求降价的形态。
	cases := []struct {
		// name 是子测试名，对应核对失败的中文说明。
		name string
		// platformResult 是平台改价端口返回的结果。
		platformResult DraftRepriceResult
		// targetCents 是本次调用的改价目标，单位为分。
		targetCents int64
		// wantErr 是该形态必须额外命中的哨兵；nil 时只校验不确定哨兵。
		wantErr error
		// wantAuditBeforeCents 是审计必须记录的写前平台快照售价，单位为分。
		wantAuditBeforeCents int64
		// wantAuditAfterCents 是审计必须记录的生效售价，单位为分。
		wantAuditAfterCents int64
	}{
		{
			name: "写前售价缺失", platformResult: DraftRepriceResult{AppliedPriceCents: repriceFixtureTargetPriceCents},
			targetCents: repriceFixtureTargetPriceCents, wantErr: ErrRepriceBeforePriceMissing,
			wantAuditBeforeCents: 0, wantAuditAfterCents: repriceFixtureTargetPriceCents,
		},
		{
			name: "写前售价为负", platformResult: DraftRepriceResult{BeforePriceCents: -1, AppliedPriceCents: repriceFixtureTargetPriceCents},
			targetCents: repriceFixtureTargetPriceCents, wantErr: ErrRepriceBeforePriceMissing,
			wantAuditBeforeCents: 0, wantAuditAfterCents: repriceFixtureTargetPriceCents,
		},
		{
			name: "价格漂移：目标等于写前售价",
			platformResult: DraftRepriceResult{
				BeforePriceCents: repriceFixtureTargetPriceCents, AppliedPriceCents: repriceFixtureTargetPriceCents,
			},
			targetCents: repriceFixtureTargetPriceCents, wantErr: ErrRepriceNotDecrease,
			wantAuditBeforeCents: repriceFixtureTargetPriceCents, wantAuditAfterCents: repriceFixtureTargetPriceCents,
		},
		{
			name: "价格漂移：目标高于写前售价",
			platformResult: DraftRepriceResult{
				BeforePriceCents: repriceFixtureTargetPriceCents - 100, AppliedPriceCents: repriceFixtureTargetPriceCents,
			},
			targetCents: repriceFixtureTargetPriceCents, wantErr: ErrRepriceNotDecrease,
			wantAuditBeforeCents: repriceFixtureTargetPriceCents - 100, wantAuditAfterCents: repriceFixtureTargetPriceCents,
		},
		{
			name: "生效价与目标不一致",
			platformResult: DraftRepriceResult{
				BeforePriceCents: repriceFixtureCurrentPriceCents, AppliedPriceCents: repriceFixtureTargetPriceCents + 100,
			},
			targetCents:          repriceFixtureTargetPriceCents,
			wantAuditBeforeCents: repriceFixtureCurrentPriceCents, wantAuditAfterCents: repriceFixtureTargetPriceCents + 100,
		},
		{
			name: "生效价缺失", platformResult: DraftRepriceResult{BeforePriceCents: repriceFixtureCurrentPriceCents},
			targetCents:          repriceFixtureTargetPriceCents,
			wantAuditBeforeCents: repriceFixtureCurrentPriceCents, wantAuditAfterCents: 0,
		},
	}
	// verifyCase 是当前遍历到的核对失败形态。
	for _, verifyCase := range cases {
		// t.Run 的匿名函数在独立子测试里验证单个核对失败形态；每次迭代重建夹具，避免上一次调用的审计影响本次判定。
		t.Run(verifyCase.name, func(t *testing.T) {
			// fixture 是已上架夹具。
			fixture := newRepriceFixture(t)
			fixture.repricer.result = verifyCase.platformResult
			// result、repriceErr 分别是改价结果与失败原因。
			result, repriceErr := callListedReprice(t, fixture, repriceFixturePurchaseID, verifyCase.targetCents)
			if !errors.Is(repriceErr, ErrRepriceUncertain) {
				t.Fatalf("无法证明按要求降价时必须命中不确定哨兵: %v", repriceErr)
			}
			if verifyCase.wantErr != nil && !errors.Is(repriceErr, verifyCase.wantErr) {
				t.Fatalf("必须同时命中具体原因哨兵 %v: %v", verifyCase.wantErr, repriceErr)
			}
			if fixture.repricer.calls != 1 {
				t.Fatalf("核对失败不得触发平台重试: %d", fixture.repricer.calls)
			}
			// applied 是传输层的成功判据；它必须为假，否则使用者会以为价格已改而再点一次。
			applied := !errors.Is(repriceErr, ErrRepriceUncertain) && result.AppliedPriceCents > 0
			if applied {
				t.Fatalf("未确认生效时不得被判为成功: %+v", result)
			}
			// event 是本次尝试的审计事件；它绝不能是 applied。
			event := assertListedRepriceAudit(t, fixture, RepriceStatusUncertain, true)
			if event.BeforePriceCents != verifyCase.wantAuditBeforeCents || event.AfterPriceCents != verifyCase.wantAuditAfterCents {
				t.Fatalf("审计必须如实记录平台快照价格: %+v", event)
			}
			if result.FloorPriceCents != repriceFixtureFloorPriceCents {
				t.Fatalf("底价必须以本地闸门确认的值为准: %+v", result)
			}
		})
	}
}

// TestRepriceListedItemAppliesAndWritesCompleteAudit 验证成功路径恰好发起一次平台改价：平台入参只携带采购单上的已上架事实
// 且草稿主键固定为 0，结果与审计字段完整，审计摘要不含账号标识与商品标题正文。
func TestRepriceListedItemAppliesAndWritesCompleteAudit(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	// result、repriceErr 分别是改价结果与失败原因。
	result, repriceErr := callListedReprice(t, fixture, repriceFixturePurchaseID, repriceFixtureTargetPriceCents)
	if repriceErr != nil {
		t.Fatalf("成功路径不应报错: %v", repriceErr)
	}
	if fixture.repricer.calls != 1 {
		t.Fatalf("一次改价必须只对应一次平台请求: %d", fixture.repricer.calls)
	}
	// wantInput 是平台端口必须收到的四个事实：账号与商品标识只能来自采购单上的已上架事实，草稿主键固定为 0。
	wantInput := DraftRepriceInput{
		UserID: repriceFixtureUserID, CookieID: repriceFixtureCookieID, DraftID: 0, ItemID: repriceFixtureItemID,
	}
	if fixture.repricer.gotInput != wantInput || fixture.repricer.gotNewPriceCents != repriceFixtureTargetPriceCents {
		t.Fatalf("平台入参=%+v 目标=%d，期望 %+v 目标=%d",
			fixture.repricer.gotInput, fixture.repricer.gotNewPriceCents, wantInput, repriceFixtureTargetPriceCents)
	}
	if result.Skipped || result.BeforePriceCents != repriceFixtureCurrentPriceCents ||
		result.AppliedPriceCents != repriceFixtureTargetPriceCents ||
		result.FloorPriceCents != repriceFixtureFloorPriceCents || result.Reason == "" {
		t.Fatalf("成功结果字段不完整: %+v", result)
	}
	// event 是本次改价的审计事件。
	event := assertListedRepriceAudit(t, fixture, RepriceStatusApplied, true)
	if event.ID == 0 || event.PurchaseID != repriceFixturePurchaseID || event.CookieID != repriceFixtureCookieID ||
		event.ItemID != repriceFixtureItemID || event.BeforePriceCents != repriceFixtureCurrentPriceCents ||
		event.AfterPriceCents != repriceFixtureTargetPriceCents ||
		event.FloorPriceCents != repriceFixtureFloorPriceCents || event.CreatedAtUnix != repriceFixtureNowUnix {
		t.Fatalf("成功审计字段不完整: %+v", event)
	}
	if strings.Contains(event.Reason, repriceFixtureCookieID) || strings.Contains(event.Reason, repriceFixtureDraftTitle) {
		t.Fatalf("审计摘要不得含账号标识或商品标题正文: %q", event.Reason)
	}
}

// TestRepriceListedItemWritesZeroDraftIDOnEveryStatus 验证四条审计状态都写草稿主键 0：老商品没有草稿，
// 审计列不允许为空，0 就是老商品来源的唯一标识；平台入参同样不得伪造一条不存在的草稿。
func TestRepriceListedItemWritesZeroDraftIDOnEveryStatus(t *testing.T) {
	// cases 保存四条审计状态各自对应的平台端口形态。
	cases := []struct {
		// name 是子测试名，对应审计状态的中文说明。
		name string
		// platformErr 非空时让平台端口返回该错误。
		platformErr error
		// platformResult 是平台端口成功时返回的结果。
		platformResult DraftRepriceResult
		// gateBroken 表示是否先把采购单改写成非已上架，让本地闸门拦下。
		gateBroken bool
		// wantStatus 是期望的审计状态。
		wantStatus string
		// wantPlatformCalls 是期望的平台端口调用次数。
		wantPlatformCalls int
	}{
		{
			name: "本地闸门拦下", gateBroken: true,
			wantStatus: RepriceStatusSkipped, wantPlatformCalls: 0,
		},
		{
			name: "平台已确认生效",
			platformResult: DraftRepriceResult{
				BeforePriceCents: repriceFixtureCurrentPriceCents, AppliedPriceCents: repriceFixtureTargetPriceCents,
			},
			wantStatus: RepriceStatusApplied, wantPlatformCalls: 1,
		},
		{
			name: "平台明确拒绝", platformErr: errRepricePlatformRejected,
			wantStatus: RepriceStatusRejected, wantPlatformCalls: 1,
		},
		{
			name:        "平台结果不确定",
			platformErr: fmt.Errorf("%w：%w", ErrRepriceUncertain, errListedRepricePlatformUnavailable),
			wantStatus:  RepriceStatusUncertain, wantPlatformCalls: 1,
		},
	}
	// statusCase 是当前遍历到的审计状态形态。
	for _, statusCase := range cases {
		// t.Run 的匿名函数在独立子测试里验证单个审计状态；每次迭代重建夹具，避免上一次调用的审计影响本次判定。
		t.Run(statusCase.name, func(t *testing.T) {
			// fixture 是已上架夹具。
			fixture := newRepriceFixture(t)
			if statusCase.gateBroken {
				markListedPurchaseStatus(fixture, "sold")
			}
			fixture.repricer.err = statusCase.platformErr
			fixture.repricer.result = statusCase.platformResult
			// _, repriceErr 保存改价失败原因；本用例只关心审计来源标识与调用次数。
			_, repriceErr := callListedReprice(t, fixture, repriceFixturePurchaseID, repriceFixtureTargetPriceCents)
			if repriceErr == nil && statusCase.wantStatus != RepriceStatusApplied {
				t.Fatalf("非生效路径必须返回错误: %v", repriceErr)
			}
			if fixture.repricer.calls != statusCase.wantPlatformCalls {
				t.Fatalf("平台端口调用次数=%d，期望 %d", fixture.repricer.calls, statusCase.wantPlatformCalls)
			}
			// event 是本次尝试的审计事件；草稿主键必须为 0。
			event := assertListedRepriceAudit(t, fixture, statusCase.wantStatus, statusCase.wantPlatformCalls > 0)
			if event.DraftID != 0 {
				t.Fatalf("老商品改价的审计草稿主键必须为 0: %+v", event)
			}
			if statusCase.wantPlatformCalls > 0 && fixture.repricer.gotInput.DraftID != 0 {
				t.Fatalf("平台入参不得伪造草稿主键: %+v", fixture.repricer.gotInput)
			}
		})
	}
}

// TestRepriceListedItemSharesFrequencyQuotaWithDraftReprice 验证草稿改价与老商品改价共用同一份账号配额：
// 频率统计按账号标识聚合，因此同账号下已存在的草稿改价事件必须计入老商品改价的间隔与单日上限判定。
func TestRepriceListedItemSharesFrequencyQuotaWithDraftReprice(t *testing.T) {
	// intervalFixture 是同账号刚做过一次草稿改价的夹具。
	intervalFixture := newRepriceFixture(t)
	intervalFixture.seedEvent(t, RepriceEvent{
		UserID: repriceFixtureUserID, PurchaseID: repriceFixturePurchaseID, DraftID: repriceFixtureDraftID,
		CookieID: repriceFixtureCookieID, ItemID: repriceFixtureItemID,
		Status: RepriceStatusApplied, PlatformContacted: true,
		CreatedAtUnix: repriceFixtureNowUnix - (RepriceMinIntervalSeconds - 1),
	})
	// intervalResult、intervalErr 分别是间隔不足时的改价结果与失败原因。
	intervalResult, intervalErr := callListedReprice(t, intervalFixture, repriceFixturePurchaseID, repriceFixtureTargetPriceCents)
	if !errors.Is(intervalErr, ErrRepriceRateLimited) {
		t.Fatalf("草稿改价留下的联系记录必须计入老商品改价的最小间隔: %v", intervalErr)
	}
	assertListedRepriceSkipped(t, intervalFixture, intervalResult)

	// capFixture 是同账号单日草稿改价次数已达上限的夹具。
	capFixture := newRepriceFixture(t)
	seedDraftContactEvents(t, capFixture, RepriceDailyCap, repriceFixtureCookieID)
	// capResult、capErr 分别是达到日上限时的改价结果与失败原因。
	capResult, capErr := callListedReprice(t, capFixture, repriceFixturePurchaseID, repriceFixtureTargetPriceCents)
	if !errors.Is(capErr, ErrRepriceRateLimited) {
		t.Fatalf("草稿改价留下的联系次数必须计入老商品改价的单日上限: %v", capErr)
	}
	assertListedRepriceSkipped(t, capFixture, capResult)

	// otherFixture 是另一个账号刚做过草稿改价的夹具；配额按账号聚合，其他账号不得占用本账号配额。
	otherFixture := newRepriceFixture(t)
	otherFixture.seedEvent(t, RepriceEvent{
		UserID: repriceFixtureUserID, PurchaseID: repriceFixturePurchaseID, DraftID: repriceFixtureDraftID,
		CookieID: repriceFixtureOtherCookieID, ItemID: repriceFixtureItemID,
		Status: RepriceStatusApplied, PlatformContacted: true,
		CreatedAtUnix: repriceFixtureNowUnix - (RepriceMinIntervalSeconds - 1),
	})
	// _, otherErr 保存其他账号有联系记录时的失败原因。
	_, otherErr := callListedReprice(t, otherFixture, repriceFixturePurchaseID, repriceFixtureTargetPriceCents)
	if otherErr != nil {
		t.Fatalf("其他账号的联系记录不得占用本账号配额: %v", otherErr)
	}
	if otherFixture.repricer.calls != 1 {
		t.Fatalf("允许执行时必须恰好一次平台改价: %d", otherFixture.repricer.calls)
	}
}

// TestRepriceListedItemSharesCircuitWithDraftReprice 验证熔断状态同样按账号聚合：
// 同账号最近一次草稿改价结果不确定时，老商品改价也必须被熔断拦下，平台零请求。
func TestRepriceListedItemSharesCircuitWithDraftReprice(t *testing.T) {
	// fixture 是同账号最近一次草稿改价结果不确定的夹具。
	fixture := newRepriceFixture(t)
	fixture.seedEvent(t, RepriceEvent{
		UserID: repriceFixtureUserID, PurchaseID: repriceFixturePurchaseID, DraftID: repriceFixtureDraftID,
		CookieID: repriceFixtureCookieID, ItemID: repriceFixtureItemID,
		Status: RepriceStatusUncertain, PlatformContacted: true, CreatedAtUnix: repriceFixtureNowUnix - 600,
	})
	// result、repriceErr 分别是改价结果与失败原因。
	result, repriceErr := callListedReprice(t, fixture, repriceFixturePurchaseID, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, ErrRepriceCircuitOpen) {
		t.Fatalf("草稿改价留下的不确定结果必须熔断老商品改价: %v", repriceErr)
	}
	assertListedRepriceSkipped(t, fixture, result)
}

// TestRepriceListedItemAuditFailureKeepsAppliedSuccess 验证审计写入失败不翻转已生效的成功结果：
// 平台已确认生效时结果仍是成功结果，错误里只带审计失败信息，且不触发任何平台重试。
// 把已生效翻成失败会让使用者再点一次，从而对同一件商品发出第二次真实降价。
func TestRepriceListedItemAuditFailureKeepsAppliedSuccess(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	fixture.events.appendErr = errRepriceAuditWriteFailed
	// result、repriceErr 分别是改价结果与失败原因。
	result, repriceErr := callListedReprice(t, fixture, repriceFixturePurchaseID, repriceFixtureTargetPriceCents)
	if result.Skipped || result.AppliedPriceCents != repriceFixtureTargetPriceCents {
		t.Fatalf("审计失败不得改变成功结果: %+v", result)
	}
	if !errors.Is(repriceErr, errRepriceAuditWriteFailed) {
		t.Fatalf("审计失败必须通过错误告知调用方: %v", repriceErr)
	}
	if errors.Is(repriceErr, ErrRepriceUncertain) {
		t.Fatalf("审计失败不得把成功翻转成不确定: %v", repriceErr)
	}
	// applied 是传输层的成功判据；平台已确认生效时它必须为真。
	applied := !errors.Is(repriceErr, ErrRepriceUncertain) && result.AppliedPriceCents > 0
	if !applied {
		t.Fatalf("平台已确认生效时必须仍然按成功处理: %+v err=%v", result, repriceErr)
	}
	if fixture.repricer.calls != 1 {
		t.Fatalf("审计失败不得触发平台重试: %d", fixture.repricer.calls)
	}
}

// TestRepriceListedItemAuditFailureKeepsClassification 验证审计写入失败不改变已确定的分类：
// 不确定仍然是普通不确定，普通拒绝不会翻转成不确定，两个哨兵都能被 errors.Is 命中。
func TestRepriceListedItemAuditFailureKeepsClassification(t *testing.T) {
	// uncertainFixture 是平台结果不确定且审计写入失败的夹具。
	uncertainFixture := newRepriceFixture(t)
	uncertainFixture.repricer.err = fmt.Errorf("%w：%w", ErrRepriceUncertain, errListedRepricePlatformUnavailable)
	uncertainFixture.events.appendErr = errRepriceAuditWriteFailed
	// _, uncertainErr 保存不确定路径的失败原因。
	_, uncertainErr := callListedReprice(t, uncertainFixture, repriceFixturePurchaseID, repriceFixtureTargetPriceCents)
	if !errors.Is(uncertainErr, ErrRepriceUncertain) || !errors.Is(uncertainErr, errRepriceAuditWriteFailed) {
		t.Fatalf("审计失败不得改变不确定分类且必须保留审计失败信息: %v", uncertainErr)
	}
	if uncertainFixture.repricer.calls != 1 {
		t.Fatalf("审计失败不得触发平台重试: %d", uncertainFixture.repricer.calls)
	}

	// rejectedFixture 是平台明确拒绝且审计写入失败的夹具。
	rejectedFixture := newRepriceFixture(t)
	rejectedFixture.repricer.err = errRepricePlatformRejected
	rejectedFixture.events.appendErr = errRepriceAuditWriteFailed
	// _, rejectedErr 保存拒绝路径的失败原因。
	_, rejectedErr := callListedReprice(t, rejectedFixture, repriceFixturePurchaseID, repriceFixtureTargetPriceCents)
	if !errors.Is(rejectedErr, errRepricePlatformRejected) || !errors.Is(rejectedErr, errRepriceAuditWriteFailed) {
		t.Fatalf("必须同时保留平台拒绝错误与审计失败信息: %v", rejectedErr)
	}
	if errors.Is(rejectedErr, ErrRepriceUncertain) {
		t.Fatalf("审计失败不得把普通拒绝翻转成不确定: %v", rejectedErr)
	}
}

// TestRepriceListedItemCallsPlatformExactlyOnce 验证成功、拒绝与不确定三条路径都恰好发起一次平台请求、
// 恰好写一条审计，没有任何重试。
func TestRepriceListedItemCallsPlatformExactlyOnce(t *testing.T) {
	// modes 保存三条必须恰好一次平台请求的结果形态。
	modes := []struct {
		// name 是子测试名。
		name string
		// platformErr 非空时让平台端口返回该错误。
		platformErr error
	}{
		{name: "成功"},
		{name: "平台明确拒绝", platformErr: errRepricePlatformRejected},
		{name: "平台结果不确定", platformErr: fmt.Errorf("%w：%w", ErrRepriceUncertain, errListedRepricePlatformUnavailable)},
	}
	// mode 是当前遍历到的结果形态。
	for _, mode := range modes {
		// t.Run 的匿名函数在独立子测试里验证单个结果形态；每次迭代重建夹具，避免上一次调用的审计影响本次判定。
		t.Run(mode.name, func(t *testing.T) {
			// fixture 是已上架夹具。
			fixture := newRepriceFixture(t)
			fixture.repricer.err = mode.platformErr
			// beforeAppendCalls 是本次调用之前的审计追加次数。
			beforeAppendCalls := fixture.events.appendCalls
			// 本用例只关心平台请求与审计写入次数，因此刻意丢弃改价结果与错误。
			_, _ = callListedReprice(t, fixture, repriceFixturePurchaseID, repriceFixtureTargetPriceCents)
			if fixture.repricer.calls != 1 {
				t.Fatalf("必须恰好一次平台请求: %d", fixture.repricer.calls)
			}
			if fixture.events.appendCalls != beforeAppendCalls+1 {
				t.Fatalf("必须恰好写一条审计: %d", fixture.events.appendCalls-beforeAppendCalls)
			}
		})
	}
}

// TestRepriceListedItemUsesInjectedClock 验证时间完全来自注入时钟：改写注入时钟后审计时间戳随之改变，
// 且频率闸门以注入时钟而不是系统时钟判定间隔。
func TestRepriceListedItemUsesInjectedClock(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	// movedUnix 是把注入时钟拨到的新时刻（Unix 秒）；与夹具默认时刻不同才能证明时间戳来自注入时钟。
	movedUnix := repriceFixtureNowUnix + 987654
	*fixture.nowUnix = movedUnix
	fixture.seedEvent(t, RepriceEvent{
		UserID: repriceFixtureUserID, PurchaseID: repriceFixturePurchaseID, DraftID: repriceFixtureDraftID,
		CookieID: repriceFixtureCookieID, ItemID: repriceFixtureItemID,
		Status: RepriceStatusApplied, PlatformContacted: true,
		CreatedAtUnix: movedUnix - (RepriceMinIntervalSeconds - 1),
	})
	// result、repriceErr 分别是改价结果与失败原因；按注入时钟距上次联系不足最小间隔，必须被频率闸门拦下。
	result, repriceErr := callListedReprice(t, fixture, repriceFixturePurchaseID, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, ErrRepriceRateLimited) {
		t.Fatalf("频率闸门必须按注入时钟判定: %v", repriceErr)
	}
	assertListedRepriceSkipped(t, fixture, result)
	// event 是本次被拦下尝试的审计事件；时间戳必须等于注入时钟读数。
	event := fixture.lastEvent(t)
	if event.CreatedAtUnix != movedUnix {
		t.Fatalf("审计时间戳必须来自注入时钟: %d", event.CreatedAtUnix)
	}
}
