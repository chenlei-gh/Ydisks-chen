package resale

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// delistFixtureListedAtUnix 是夹具的上架时刻；下架不得清空它，压货时长复盘以它为唯一权威起点。
const delistFixtureListedAtUnix = int64(1700000000)

// delistFixtureDelistedAtUnix 是下架用例把服务时钟拨到的时刻；与上架时刻不同才能证明时间戳来自服务时钟。
const delistFixtureDelistedAtUnix = int64(1700000500)

// delistFixtureListedItemID 是夹具发布成功后平台返回的商品标识。
const delistFixtureListedItemID = "item-9"

// delistFixtureListedItemURL 是夹具发布成功后平台返回的商品详情地址。
const delistFixtureListedItemURL = "https://example.test/item/9"

// delistFixturePurchaseCandidateID 是夹具采购单的来源候选主键；下架不得抹掉它，否则筛选命中率复盘口径失真。
const delistFixturePurchaseCandidateID = int64(42)

// delistFixturePurchaseFloorPriceCents 是夹具采购单的冻结底价；下架不得让它被底价公式重算覆盖。
const delistFixturePurchaseFloorPriceCents = int64(12345)

// fakeDraftDelister 是可编程的下架端口，用于验证门禁顺序、恰好一次平台调用与结果收口。
type fakeDraftDelister struct {
	// mu 保护全部字段。
	mu sync.Mutex
	// err 非空时下架返回该错误；包装 ErrDraftDelistUncertain 时表示平台可能已收到请求且结果未知。
	err error
	// calls 记录下架被调用的次数，用于证明门禁拒绝时平台零请求、成功路径恰好一次。
	calls int
	// gotInput 记录最近一次收到的下架入参，用于确认账号与商品标识来自已上架事实而不是调用方。
	gotInput DraftDelistInput
}

// DelistDraft 按预设返回结果并记录收到的入参。
// ctx 是调用方上下文，本替身不发起任何真实请求，因此刻意不使用它。
func (f *fakeDraftDelister) DelistDraft(_ context.Context, input DraftDelistInput) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.gotInput = input
	return f.err
}

// delistFixture 汇总下架用例需要的依赖与已上架事实，避免每个用例重复走一遍生成与发布。
type delistFixture struct {
	// service 是被测草稿服务。
	service *DraftService
	// drafts 是内存版草稿仓储。
	drafts *fakeDraftRepository
	// purchases 是内存版采购台账仓储。
	purchases *fakePurchaseRepository
	// delister 是可编程的下架端口。
	delister *fakeDraftDelister
	// purchaseID 是夹具采购单主键。
	purchaseID int64
	// draftID 是夹具中已上架草稿的主键。
	draftID int64
	// nowUnix 是夹具可控的服务时钟；用例通过改写它验证时间戳确实来自服务时钟而不是常量。
	nowUnix *int64
}

// newListedDraftFixture 构造一条真实走过「生成草稿 → 发布上架」的夹具，并返回已上架草稿的全部依赖。
// 夹具刻意不手工塞入已上架记录：只有真实发布路径才能证明下架前置事实与发布收口口径一致。
// t 是当前测试句柄；返回值的时钟可由用例改写。
func newListedDraftFixture(t *testing.T) *delistFixture {
	t.Helper()
	// purchases、inspections、drafts 分别是内存版采购台账、验货与草稿仓储。
	purchases, inspections, drafts := newFakePurchaseRepository(), newFakeInspectionRepository(), newFakeDraftRepository()
	// purchaseID、createErr 保存夹具采购单主键与写入失败原因；采购单刻意带上来源候选与冻结底价，
	// 用于证明下架不会抹掉这两个既有事实。
	purchaseID, createErr := purchases.Create(context.Background(), Purchase{
		UserID: 1, Title: "二手显示器", Category: "数码", ConditionNote: "屏幕无划痕", Accessories: "原装线",
		BuyPriceCents: 10000, Status: "pending_inspect",
		CandidateID: delistFixturePurchaseCandidateID, FloorPriceCents: delistFixturePurchaseFloorPriceCents,
	})
	if createErr != nil {
		t.Fatalf("创建夹具采购单: %v", createErr)
	}
	// inspectionService、inspectionErr 是验货服务及其构造错误。
	inspectionService, inspectionErr := NewInspectionService(inspections, purchases, newFakeInspectionImageOwnership())
	if inspectionErr != nil {
		t.Fatalf("NewInspectionService: %v", inspectionErr)
	}
	// _, passErr 保存写入通过结论验货记录的失败原因；上架门禁要求最新结论为通过。
	if _, passErr := inspections.Create(context.Background(), Inspection{
		UserID: 1, PurchaseID: purchaseID, Result: inspectionResultPass, Unboxed: true,
		Accessories: "原装充电器", SerialNo: "SN-1", FlawNote: "边框一处磕碰", ImageIDs: []int64{1},
	}); passErr != nil {
		t.Fatalf("写入夹具验货记录: %v", passErr)
	}
	// publisher 是返回固定商品标识的发布端口。
	publisher := &fakeDraftPublisher{result: DraftPublishResult{ItemID: delistFixtureListedItemID, ItemURL: delistFixtureListedItemURL}}
	// delister 是默认成功的下架端口；需要失败形态的用例会自行改写它的 err。
	delister := &fakeDraftDelister{}
	// service、serviceErr 是草稿服务及其构造错误；knowledgeSyncer 传 nil 表示本用例不装配知识库同步端口。
	service, serviceErr := NewDraftService(drafts, purchases, inspectionService, nil, publisher, delister, nil)
	if serviceErr != nil {
		t.Fatalf("NewDraftService: %v", serviceErr)
	}
	// nowUnix 是夹具可控的服务时钟；发布与下架都从它取值，初始为夹具上架时刻。
	nowUnix := delistFixtureListedAtUnix
	service.now = func() int64 { return nowUnix }
	// ctx 是夹具构造阶段使用的上下文。
	ctx := context.Background()
	// created、createErr 保存草稿生成结果与失败原因。
	created, createErr := service.CreateDraft(ctx, 1, purchaseID, validDraftInput())
	if createErr != nil {
		t.Fatalf("CreateDraft: %v", createErr)
	}
	// _, publishErr 保存发布失败原因；发布必须成功，否则夹具没有已上架事实可下架。
	if _, publishErr := service.PublishDraft(ctx, 1, created.ID); publishErr != nil {
		t.Fatalf("PublishDraft: %v", publishErr)
	}
	return &delistFixture{
		service: service, drafts: drafts, purchases: purchases, delister: delister,
		purchaseID: purchaseID, draftID: created.ID, nowUnix: &nowUnix,
	}
}

// delistGateCase 描述一种必须在下架端口被调用之前就被拒绝的门禁形态。
type delistGateCase struct {
	// name 是子形态名称，用作子测试名。
	name string
	// draftIDOffset 是相对夹具草稿主键的偏移；非 0 时用于构造不存在的草稿标识。
	draftIDOffset int64
	// draftStatus 非空时把夹具草稿改写成该状态。
	draftStatus string
	// purchaseStatus 非空时把夹具采购单改写成该状态。
	purchaseStatus string
	// draftReadErr 非空时让草稿仓储读取失败。
	draftReadErr error
	// purchaseReadErr 非空时让采购台账仓储读取失败。
	purchaseReadErr error
	// dropDelister 为 true 时把服务上的下架端口摘掉，模拟组合根未接入下架能力。
	dropDelister bool
	// confirm 是本次调用传入的二次确认事实。
	confirm bool
	// wantErr 是期望通过 errors.Is 命中的哨兵；为 nil 时只要求调用报错。
	wantErr error
	// wantMessage 是期望错误文本必须包含的片段；空串表示不核对文本。
	wantMessage string
}

// apply 按子形态改写夹具状态，并返回本次被下架的草稿主键。
// t 是当前测试句柄；fixture 是待改写的已上架夹具。
func (c delistGateCase) apply(t *testing.T, fixture *delistFixture) int64 {
	t.Helper()
	// ctx 是改写夹具状态使用的上下文。
	ctx := context.Background()
	if c.draftStatus != "" {
		// stored、getErr 保存夹具已上架草稿与读取失败原因。
		stored, getErr := fixture.drafts.Get(ctx, 1, fixture.draftID)
		if getErr != nil {
			t.Fatalf("读取夹具草稿: %v", getErr)
		}
		stored.Status = c.draftStatus
		// updateErr 保存改写草稿状态的失败原因。
		if updateErr := fixture.drafts.Update(ctx, stored); updateErr != nil {
			t.Fatalf("改写夹具草稿状态: %v", updateErr)
		}
	}
	if c.purchaseStatus != "" {
		// purchase、purchaseErr 保存夹具采购单与读取失败原因。
		purchase, purchaseErr := fixture.purchases.Get(ctx, 1, fixture.purchaseID)
		if purchaseErr != nil {
			t.Fatalf("读取夹具采购单: %v", purchaseErr)
		}
		purchase.Status = c.purchaseStatus
		// updateErr 保存改写采购单状态的失败原因。
		if updateErr := fixture.purchases.Update(ctx, purchase); updateErr != nil {
			t.Fatalf("改写夹具采购单状态: %v", updateErr)
		}
	}
	fixture.drafts.getErr = c.draftReadErr
	fixture.purchases.getErr = c.purchaseReadErr
	if c.dropDelister {
		fixture.service.delister = nil
	}
	return fixture.draftID + c.draftIDOffset
}

// TestDelistDraftRejectsEveryGateBeforePlatformRequest 验证下架门禁顺序：任何前置事实不成立时，
// 平台零请求、本地零写库。除「草稿已处于不确定状态」外，其余拒绝都必须让使用者修正条件后还能再次点击。
func TestDelistDraftRejectsEveryGateBeforePlatformRequest(t *testing.T) {
	// cases 保存全部必须在下架端口被调用之前就被拒绝的门禁形态。
	cases := []delistGateCase{
		{name: "草稿读取失败", draftReadErr: errFakeDraftStorage, confirm: true, wantErr: errFakeDraftStorage},
		{name: "草稿不存在", draftIDOffset: 9000, confirm: true, wantErr: ErrDraftNotFound},
		{name: "草稿远端结果不确定", draftStatus: draftStatusUncertain, confirm: true, wantErr: ErrDraftDelistUncertain},
		{name: "草稿仍可编辑", draftStatus: draftStatusDraft, confirm: true, wantErr: ErrDraftLocked},
		{name: "草稿已下架", draftStatus: draftStatusDelisted, confirm: true, wantErr: ErrDraftLocked},
		{name: "采购单读取失败", purchaseReadErr: errFakePurchaseStorage, confirm: true, wantErr: errFakePurchaseStorage},
		{name: "采购单已售出", purchaseStatus: "sold", confirm: true, wantErr: ErrDraftLocked},
		{name: "采购单已退货", purchaseStatus: "returned", confirm: true, wantErr: ErrDraftLocked},
		{name: "采购单已放弃", purchaseStatus: "abandoned", confirm: true, wantErr: ErrDraftLocked},
		{name: "未二次确认", confirm: false, wantMessage: "下架必须二次确认"},
		{name: "下架能力未接入", dropDelister: true, confirm: true, wantMessage: "下架能力未接入"},
	}
	// gateCase 是当前遍历到的门禁形态。
	for _, gateCase := range cases {
		// t.Run 以门禁形态名称为子测试名。
		t.Run(gateCase.name, func(t *testing.T) {
			// fixture 是真实走过发布路径的已上架夹具。
			fixture := newListedDraftFixture(t)
			// draftID 是本次被下架的草稿主键。
			draftID := gateCase.apply(t, fixture)
			// draftUpdatesBefore、purchaseUpdatesBefore 记录门禁调用前的写库次数，用于证明拒绝路径不写库。
			draftUpdatesBefore, purchaseUpdatesBefore := fixture.drafts.updateCalls, fixture.purchases.updateCalls
			// delisted、delistErr 分别是下架结果与失败原因；门禁拒绝必须报错且不得返回草稿。
			delisted, delistErr := fixture.service.DelistDraft(context.Background(), 1, draftID, gateCase.confirm)
			if delistErr == nil {
				t.Fatalf("门禁必须拒绝: %+v", delisted)
			}
			if delisted.ID != 0 {
				t.Fatalf("门禁拒绝不得返回草稿: %+v", delisted)
			}
			if gateCase.wantErr != nil && !errors.Is(delistErr, gateCase.wantErr) {
				t.Fatalf("错误必须命中期望哨兵: %v", delistErr)
			}
			if gateCase.wantMessage != "" && !strings.Contains(delistErr.Error(), gateCase.wantMessage) {
				t.Fatalf("错误文本必须包含 %q: %v", gateCase.wantMessage, delistErr)
			}
			if fixture.delister.calls != 0 {
				t.Fatalf("门禁拒绝时平台必须零请求: %d", fixture.delister.calls)
			}
			if fixture.drafts.updateCalls != draftUpdatesBefore || fixture.purchases.updateCalls != purchaseUpdatesBefore {
				t.Fatalf("门禁拒绝不得写库: drafts=%d purchases=%d", fixture.drafts.updateCalls, fixture.purchases.updateCalls)
			}
		})
	}
}

// TestDelistDraftRequiresExplicitConfirmation 验证下架必须由使用者显式二次确认：
// 未确认时返回可直接展示的输入校验错误（传输层据此回 400），且平台零请求、草稿保持已上架且无下架时间。
func TestDelistDraftRequiresExplicitConfirmation(t *testing.T) {
	// fixture 是真实走过发布路径的已上架夹具。
	fixture := newListedDraftFixture(t)
	// _, delistErr 保存未确认下架的失败原因。
	_, delistErr := fixture.service.DelistDraft(context.Background(), 1, fixture.draftID, false)
	// validationErr 保存错误链中的输入校验错误。
	var validationErr *ValidationError
	if !errors.As(delistErr, &validationErr) {
		t.Fatalf("未二次确认必须返回输入校验错误: %v", delistErr)
	}
	if fixture.delister.calls != 0 {
		t.Fatalf("未二次确认时平台必须零请求: %d", fixture.delister.calls)
	}
	// stored、getErr 保存未确认下架后的草稿与读取失败原因。
	stored, getErr := fixture.drafts.Get(context.Background(), 1, fixture.draftID)
	if getErr != nil {
		t.Fatalf("读取草稿: %v", getErr)
	}
	if stored.Status != draftStatusPublished || stored.DelistedAtUnix != 0 {
		t.Fatalf("未二次确认不得改动草稿: %+v", stored)
	}
}

// TestDelistDraftCallsPlatformOnceAndClosesBothRecords 验证下架成功路径恰好发起一次平台请求，
// 入参只携带账号与商品标识，草稿进入已下架并写入下架时间，采购单进入已放弃且保留全部既有事实。
func TestDelistDraftCallsPlatformOnceAndClosesBothRecords(t *testing.T) {
	// fixture 是真实走过发布路径的已上架夹具。
	fixture := newListedDraftFixture(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	// before、beforeErr 保存下架前的采购单与读取失败原因；用于逐字段核对既有事实未被抹掉。
	before, beforeErr := fixture.purchases.Get(ctx, 1, fixture.purchaseID)
	if beforeErr != nil {
		t.Fatalf("读取下架前采购单: %v", beforeErr)
	}
	// *fixture.nowUnix 把服务时钟拨到下架时刻；与上架时刻不同才能证明时间戳来自服务时钟。
	*fixture.nowUnix = delistFixtureDelistedAtUnix
	// delisted、delistErr 分别是下架结果与失败原因。
	delisted, delistErr := fixture.service.DelistDraft(ctx, 1, fixture.draftID, true)
	if delistErr != nil {
		t.Fatalf("下架成功路径不应报错: %v", delistErr)
	}
	if fixture.delister.calls != 1 {
		t.Fatalf("一次下架必须只对应一次平台请求: %d", fixture.delister.calls)
	}
	// wantInput 是下架端口必须收到的四个事实：账号与商品标识只能来自已上架事实，不得由调用方改写。
	wantInput := DraftDelistInput{UserID: 1, CookieID: "acc1", DraftID: fixture.draftID, ItemID: delistFixtureListedItemID}
	if fixture.delister.gotInput != wantInput {
		t.Fatalf("下架入参=%+v，期望 %+v", fixture.delister.gotInput, wantInput)
	}
	if delisted.Status != draftStatusDelisted || delisted.DelistedAtUnix != delistFixtureDelistedAtUnix ||
		delisted.UpdatedAtUnix != delistFixtureDelistedAtUnix {
		t.Fatalf("下架成功后草稿必须写入下架事实: %+v", delisted)
	}
	if delisted.PublishedItemID != delistFixtureListedItemID || delisted.PublishedItemURL != delistFixtureListedItemURL {
		t.Fatalf("下架不得抹掉发布结果: %+v", delisted)
	}
	// stored、storedErr 保存落库后的草稿与读取失败原因；返回值必须与落库结果逐字段一致。
	stored, storedErr := fixture.drafts.Get(ctx, 1, fixture.draftID)
	if storedErr != nil {
		t.Fatalf("读取下架后草稿: %v", storedErr)
	}
	if !reflect.DeepEqual(stored, delisted) {
		t.Fatalf("返回值必须等于落库结果: 返回=%+v 落库=%+v", delisted, stored)
	}
	// after、afterErr 保存下架后的采购单与读取失败原因。
	after, afterErr := fixture.purchases.Get(ctx, 1, fixture.purchaseID)
	if afterErr != nil {
		t.Fatalf("读取下架后采购单: %v", afterErr)
	}
	if after.Status != "abandoned" || after.UpdatedAtUnix != delistFixtureDelistedAtUnix {
		t.Fatalf("下架成功后采购单必须进入已放弃: %+v", after)
	}
	if after.ListedAtUnix != before.ListedAtUnix || after.ListedItemID != before.ListedItemID ||
		after.ListedCookieID != before.ListedCookieID || after.CandidateID != before.CandidateID ||
		after.FloorPriceCents != before.FloorPriceCents {
		t.Fatalf("下架不得抹掉采购单既有事实: 下架前=%+v 下架后=%+v", before, after)
	}
	if after.ListedAtUnix != delistFixtureListedAtUnix || after.CandidateID != delistFixturePurchaseCandidateID ||
		after.FloorPriceCents != delistFixturePurchaseFloorPriceCents {
		t.Fatalf("采购单既有事实必须保持夹具取值: %+v", after)
	}
}

// TestDelistDraftLocksAfterSuccess 验证下架成功后草稿锁定：再次下架、编辑与删除都必须被拒绝，
// 且平台不得因这些拒绝新增任何请求。
func TestDelistDraftLocksAfterSuccess(t *testing.T) {
	// fixture 是真实走过发布路径的已上架夹具。
	fixture := newListedDraftFixture(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	// _, firstErr 保存首次下架的失败原因；首次必须成功。
	if _, firstErr := fixture.service.DelistDraft(ctx, 1, fixture.draftID, true); firstErr != nil {
		t.Fatalf("首次下架必须成功: %v", firstErr)
	}
	// _, againErr 保存重复下架的失败原因；已下架草稿不得再次触达平台。
	if _, againErr := fixture.service.DelistDraft(ctx, 1, fixture.draftID, true); !errors.Is(againErr, ErrDraftLocked) {
		t.Fatalf("重复下架必须命中 ErrDraftLocked: %v", againErr)
	}
	if fixture.delister.calls != 1 {
		t.Fatalf("重复下架不得新增平台请求: %d", fixture.delister.calls)
	}
	// _, updateErr 保存编辑已下架草稿的失败原因。
	if _, updateErr := fixture.service.UpdateDraft(ctx, 1, fixture.draftID, validDraftInput()); !errors.Is(updateErr, ErrDraftLocked) {
		t.Fatalf("已下架草稿必须锁定编辑: %v", updateErr)
	}
	// deleteErr 保存删除已下架草稿的失败原因。
	if deleteErr := fixture.service.DeleteDraft(ctx, 1, fixture.draftID); !errors.Is(deleteErr, ErrDraftLocked) {
		t.Fatalf("已下架草稿必须锁定删除: %v", deleteErr)
	}
	// stored、getErr 保存锁定后的草稿与读取失败原因；下架事实必须仍然可读。
	stored, getErr := fixture.drafts.Get(ctx, 1, fixture.draftID)
	if getErr != nil {
		t.Fatalf("已下架草稿必须仍可读: %v", getErr)
	}
	if stored.Status != draftStatusDelisted || stored.DelistedAtUnix != delistFixtureListedAtUnix {
		t.Fatalf("锁定不得改动下架事实: %+v", stored)
	}
}

// TestDelistDraftMarksUncertainAndBlocksReplay 验证平台结果不确定时草稿进入不确定状态且永久禁止自动重放：
// 不得写入下架时间（无法证明商品已不在售），采购单必须保持已上架（不得把可能仍在售的货记成已放弃）。
func TestDelistDraftMarksUncertainAndBlocksReplay(t *testing.T) {
	// fixture 是真实走过发布路径的已上架夹具。
	fixture := newListedDraftFixture(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	// platformErr 是平台侧失败原因；下架端口把它与不确定哨兵一起交给应用层，
	// 用于证明应用层刻意只回传裸哨兵、不把平台原文带进错误链（平台文本可能含内部返回码与响应片段）。
	platformErr := errors.New("平台响应超时：FAIL_SYS_INTERNAL_片段")
	fixture.delister.err = errors.Join(ErrDraftDelistUncertain, platformErr)
	// before、beforeErr 保存下架前的采购单与读取失败原因。
	before, beforeErr := fixture.purchases.Get(ctx, 1, fixture.purchaseID)
	if beforeErr != nil {
		t.Fatalf("读取下架前采购单: %v", beforeErr)
	}
	// _, delistErr 保存下架失败原因；必须命中不确定哨兵。
	_, delistErr := fixture.service.DelistDraft(ctx, 1, fixture.draftID, true)
	if !errors.Is(delistErr, ErrDraftDelistUncertain) {
		t.Fatalf("必须回传不确定错误: %v", delistErr)
	}
	if delistErr != ErrDraftDelistUncertain {
		t.Fatalf("不确定错误必须是裸哨兵：平台原文不得进入应用层错误链: %v", delistErr)
	}
	if strings.Contains(delistErr.Error(), "FAIL_SYS_INTERNAL") {
		t.Fatalf("平台返回码与响应片段不得泄露到错误文本: %v", delistErr)
	}
	if fixture.delister.calls != 1 {
		t.Fatalf("不确定时不得重试平台请求: %d", fixture.delister.calls)
	}
	// stored、storedErr 保存标记后的草稿与读取失败原因。
	stored, storedErr := fixture.drafts.Get(ctx, 1, fixture.draftID)
	if storedErr != nil {
		t.Fatalf("读取草稿: %v", storedErr)
	}
	if stored.Status != draftStatusUncertain || stored.DelistedAtUnix != 0 {
		t.Fatalf("不确定状态不得写入下架时间: %+v", stored)
	}
	if stored.PublishedItemID != delistFixtureListedItemID {
		t.Fatalf("不确定状态不得抹掉发布结果: %+v", stored)
	}
	// after、afterErr 保存不确定后的采购单与读取失败原因；必须与下架前逐字段一致。
	after, afterErr := fixture.purchases.Get(ctx, 1, fixture.purchaseID)
	if afterErr != nil {
		t.Fatalf("读取采购单: %v", afterErr)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("不确定时不得改动采购单: 下架前=%+v 下架后=%+v", before, after)
	}
	// _, replayErr 保存重放下架的失败原因；不确定状态必须永久禁止自动重放。
	if _, replayErr := fixture.service.DelistDraft(ctx, 1, fixture.draftID, true); !errors.Is(replayErr, ErrDraftDelistUncertain) {
		t.Fatalf("不确定草稿必须禁止自动重放: %v", replayErr)
	}
	if fixture.delister.calls != 1 {
		t.Fatalf("重放不得新增平台请求: %d", fixture.delister.calls)
	}
}

// TestDelistDraftKeepsPublishedWhenPlatformProvesNothingHappened 验证平台明确拒绝或可证明零请求时，
// 草稿保持已上架、采购单保持已上架且不置不确定：使用者修正条件后必须还能再次点击。
func TestDelistDraftKeepsPublishedWhenPlatformProvesNothingHappened(t *testing.T) {
	// fixture 是真实走过发布路径的已上架夹具。
	fixture := newListedDraftFixture(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	// platformErr 是可证明平台未执行下架的普通失败原因；它刻意不包装不确定哨兵。
	platformErr := errors.New("平台明确拒绝：商品仍在售")
	fixture.delister.err = platformErr
	// before、beforeErr 保存下架前的采购单与读取失败原因。
	before, beforeErr := fixture.purchases.Get(ctx, 1, fixture.purchaseID)
	if beforeErr != nil {
		t.Fatalf("读取下架前采购单: %v", beforeErr)
	}
	// _, delistErr 保存下架失败原因；普通失败必须原样传播且不得升级为不确定。
	_, delistErr := fixture.service.DelistDraft(ctx, 1, fixture.draftID, true)
	if !errors.Is(delistErr, platformErr) {
		t.Fatalf("平台普通失败必须原样传播: %v", delistErr)
	}
	if errors.Is(delistErr, ErrDraftDelistUncertain) {
		t.Fatalf("可证明平台未执行时不得置不确定: %v", delistErr)
	}
	if fixture.delister.calls != 1 {
		t.Fatalf("平台拒绝不得重试: %d", fixture.delister.calls)
	}
	// stored、storedErr 保存失败后的草稿与读取失败原因。
	stored, storedErr := fixture.drafts.Get(ctx, 1, fixture.draftID)
	if storedErr != nil {
		t.Fatalf("读取草稿: %v", storedErr)
	}
	if stored.Status != draftStatusPublished || stored.DelistedAtUnix != 0 {
		t.Fatalf("平台拒绝不得锁定草稿或写入下架时间: %+v", stored)
	}
	// after、afterErr 保存失败后的采购单与读取失败原因；必须与下架前逐字段一致。
	after, afterErr := fixture.purchases.Get(ctx, 1, fixture.purchaseID)
	if afterErr != nil {
		t.Fatalf("读取采购单: %v", afterErr)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("平台拒绝不得改动采购单: 下架前=%+v 下架后=%+v", before, after)
	}
	// fixture.delister.err 清空后再次点击必须还能发起请求；这是「不得置不确定」的可观察后果。
	fixture.delister.err = nil
	// _, retryErr 保存修正条件后再次下架的失败原因；必须成功。
	if _, retryErr := fixture.service.DelistDraft(ctx, 1, fixture.draftID, true); retryErr != nil {
		t.Fatalf("修正条件后必须还能再次点击: %v", retryErr)
	}
	if fixture.delister.calls != 2 {
		t.Fatalf("再次点击必须新增一次平台请求: %d", fixture.delister.calls)
	}
}

// TestDelistDraftUncertainMarkFailureStillReportsUncertain 验证标记不确定本身失败时仍必须回传不确定错误：
// 否则调用方会以为可以安全重试并重复发起平台下架请求。
func TestDelistDraftUncertainMarkFailureStillReportsUncertain(t *testing.T) {
	// fixture 是真实走过发布路径的已上架夹具。
	fixture := newListedDraftFixture(t)
	fixture.delister.err = ErrDraftDelistUncertain
	fixture.drafts.updateErr = errFakeDraftStorage
	// _, delistErr 保存下架失败原因。
	_, delistErr := fixture.service.DelistDraft(context.Background(), 1, fixture.draftID, true)
	if !errors.Is(delistErr, ErrDraftDelistUncertain) {
		t.Fatalf("标记失败时必须仍然回传不确定错误: %v", delistErr)
	}
	if !strings.Contains(delistErr.Error(), "标记草稿状态失败") {
		t.Fatalf("错误消息必须说明标记失败: %v", delistErr)
	}
	if fixture.delister.calls != 1 {
		t.Fatalf("标记失败不得新增平台请求: %d", fixture.delister.calls)
	}
}

// TestDelistDraftLocalWriteFailuresAreRetryable 验证平台已确认下架后的本地收口失败返回可重试错误，
// 且绝不得被当成不确定：平台事实已经确定，本地写库故障不能把它改写成「无法证明」。
func TestDelistDraftLocalWriteFailuresAreRetryable(t *testing.T) {
	// cases 保存两种本地收口失败形态：草稿回写失败与采购单回写失败。
	cases := []struct {
		// name 是子形态名称，用作子测试名。
		name string
		// wantErr 是期望通过 errors.Is 命中的仓储故障。
		wantErr error
		// breakDraftWrites 为 true 时让草稿仓储回写失败。
		breakDraftWrites bool
		// breakPurchaseWrites 为 true 时让采购台账仓储回写失败。
		breakPurchaseWrites bool
		// wantDraftStatus 是收口失败后草稿必须处于的状态。
		wantDraftStatus string
	}{
		{name: "草稿回写失败", wantErr: errFakeDraftStorage, breakDraftWrites: true, wantDraftStatus: draftStatusPublished},
		{name: "采购单回写失败", wantErr: errFakePurchaseStorage, breakPurchaseWrites: true, wantDraftStatus: draftStatusDelisted},
	}
	// writeCase 是当前遍历到的收口失败形态。
	for _, writeCase := range cases {
		// t.Run 以收口失败形态名称为子测试名。
		t.Run(writeCase.name, func(t *testing.T) {
			// fixture 是真实走过发布路径的已上架夹具。
			fixture := newListedDraftFixture(t)
			// ctx 是测试上下文。
			ctx := context.Background()
			if writeCase.breakDraftWrites {
				fixture.drafts.updateErr = errFakeDraftStorage
			}
			if writeCase.breakPurchaseWrites {
				fixture.purchases.updateErr = errFakePurchaseStorage
			}
			// _, delistErr 保存下架失败原因；平台已成功，必须返回可安全重试错误。
			_, delistErr := fixture.service.DelistDraft(ctx, 1, fixture.draftID, true)
			if !errors.Is(delistErr, writeCase.wantErr) {
				t.Fatalf("收口失败必须如实传播仓储故障: %v", delistErr)
			}
			if !strings.Contains(delistErr.Error(), "可安全重试") {
				t.Fatalf("收口失败必须返回可安全重试错误: %v", delistErr)
			}
			if errors.Is(delistErr, ErrDraftDelistUncertain) {
				t.Fatalf("本地收口失败不得被标记为不确定: %v", delistErr)
			}
			if fixture.delister.calls != 1 {
				t.Fatalf("收口失败不得新增平台请求: %d", fixture.delister.calls)
			}
			// stored、storedErr 保存收口失败后的草稿与读取失败原因；状态必须与失败点一致。
			stored, storedErr := fixture.drafts.Get(ctx, 1, fixture.draftID)
			if storedErr != nil {
				t.Fatalf("读取草稿: %v", storedErr)
			}
			if stored.Status != writeCase.wantDraftStatus {
				t.Fatalf("草稿状态=%q，期望 %q: %+v", stored.Status, writeCase.wantDraftStatus, stored)
			}
		})
	}
}
