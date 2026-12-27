package resale

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
)

// 改价夹具常量：全部使用固定值，保证测试不依赖真实时间与真实平台。
const (
	// repriceFixtureNowUnix 是夹具的注入时钟读数（Unix 秒）；所有时间断言都以它为基准。
	repriceFixtureNowUnix = int64(1700000000)
	// repriceFixtureUserID 是夹具发起改价的用户标识。
	repriceFixtureUserID = int64(1)
	// repriceFixtureOtherUserID 是另一个用户标识，用于验证审计按用户隔离。
	repriceFixtureOtherUserID = int64(2)
	// repriceFixtureOtherCookieID 是另一个账号标识，用于验证熔断与频率按账号判定。
	repriceFixtureOtherCookieID = "acc2"
	// repriceFixtureCookieID 是夹具执行改价的账号标识。
	repriceFixtureCookieID = "acc1"
	// repriceFixtureItemID 是夹具已上架商品的平台标识。
	repriceFixtureItemID = "item-1"
	// repriceFixturePurchaseID 是夹具采购单主键。
	repriceFixturePurchaseID = int64(1)
	// repriceFixtureDraftID 是夹具草稿主键。
	repriceFixtureDraftID = int64(1)
	// repriceFixtureFloorPriceCents 是夹具的冻结底价，单位为分。
	repriceFixtureFloorPriceCents = int64(12000)
	// repriceFixtureCurrentPriceCents 是夹具平台当前售价，单位为分。
	repriceFixtureCurrentPriceCents = int64(18000)
	// repriceFixtureTargetPriceCents 是夹具的合法改价目标，单位为分；高于底价、低于平台售价。
	repriceFixtureTargetPriceCents = int64(15000)
	// repriceFixtureDraftTitle 是夹具草稿标题；审计原因禁止出现它，用于验证摘要不含商品正文。
	repriceFixtureDraftTitle = "二手显示器 27 寸"
)

// errRepricePlatformRejected 是平台明确拒绝改价时的固定错误；价格未变，不置不确定。
var errRepricePlatformRejected = errors.New("平台明确拒绝改价")

// errRepricePlatformZeroRequest 是可证明平台未收到请求时的固定错误；价格未变，不置不确定。
var errRepricePlatformZeroRequest = errors.New("平台未收到改价请求")

// errRepriceAuditWriteFailed 是模拟审计写入故障的固定错误。
var errRepriceAuditWriteFailed = errors.New("模拟改价审计写入失败")

// errRepriceAuditReadFailed 是模拟审计读取故障的固定错误。
var errRepriceAuditReadFailed = errors.New("模拟改价审计读取失败")

// errRepriceFloorReadFailed 是模拟底价反查故障的固定错误；它与 ErrNoFloor 语义不同。
var errRepriceFloorReadFailed = errors.New("模拟冻结底价读取失败")

// fakeRepriceRepository 是内存版改价审计与频率统计仓储：频率与最近联系时间都从已追加的审计事实真实计算，
// 这样预置事件就能驱动频率、熔断与用户隔离三类场景，而不需要另造一套计数开关。
type fakeRepriceRepository struct {
	// mu 保护全部字段。
	mu sync.Mutex
	// events 按追加顺序保存审计事件。
	events []RepriceEvent
	// nextID 是下一个自增主键。
	nextID int64
	// appendErr、listErr、lastContactErr、countErr 分别模拟追加、列表读取、最近联系时间与次数统计的故障。
	appendErr, listErr, lastContactErr, countErr error
	// appendCalls 记录追加审计被调用的次数，用于证明每次调用都恰好写一条审计。
	appendCalls int
	// gotLimit 记录最近一次读取列表收到的条数上限，用于验证上限原样透传给持久层。
	gotLimit int
}

// newFakeRepriceRepository 创建空的改价审计仓储。
func newFakeRepriceRepository() *fakeRepriceRepository {
	return &fakeRepriceRepository{nextID: 1}
}

// AppendRepriceEvent 追加一条审计事件并返回带主键的副本；appendErr 非空时模拟写入失败且不落库。
// ctx 是调用方上下文，本替身不发起真实请求，因此刻意不使用它。
func (f *fakeRepriceRepository) AppendRepriceEvent(_ context.Context, event RepriceEvent) (RepriceEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.appendCalls++
	if f.appendErr != nil {
		return RepriceEvent{}, f.appendErr
	}
	event.ID = f.nextID
	f.nextID++
	f.events = append(f.events, event)
	return event, nil
}

// CountPlatformContactsSince 统计该账号自 sinceUnix 起真正联系过平台的改价次数。
// ctx 是调用方上下文；cookieID 是被统计的账号标识；sinceUnix 是统计窗口起点（Unix 秒）。
func (f *fakeRepriceRepository) CountPlatformContactsSince(_ context.Context, cookieID string, sinceUnix int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.countErr != nil {
		return 0, f.countErr
	}
	// count 保存命中的联系次数。
	count := 0
	// event 是遍历审计事件时的当前元素。
	for _, event := range f.events {
		if event.CookieID == cookieID && event.PlatformContacted && event.CreatedAtUnix >= sinceUnix {
			count++
		}
	}
	return count, nil
}

// LastPlatformContactAt 返回该账号最近一次真正联系平台的时间（Unix 秒）；从未联系过返回 0。
// ctx 是调用方上下文；cookieID 是被查询的账号标识。
func (f *fakeRepriceRepository) LastPlatformContactAt(_ context.Context, cookieID string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lastContactErr != nil {
		return 0, f.lastContactErr
	}
	// latest 保存已找到的最大联系时间（Unix 秒）。
	latest := int64(0)
	// event 是遍历审计事件时的当前元素。
	for _, event := range f.events {
		if event.CookieID == cookieID && event.PlatformContacted && event.CreatedAtUnix > latest {
			latest = event.CreatedAtUnix
		}
	}
	return latest, nil
}

// ListRepriceEvents 按时间倒序返回用户名下的改价事件；limit 大于 0 时截断到该条数。
// ctx 是调用方上下文；userID 是归属用户；limit 是条数上限。
func (f *fakeRepriceRepository) ListRepriceEvents(_ context.Context, userID int64, limit int) ([]RepriceEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gotLimit = limit
	if f.listErr != nil {
		return nil, f.listErr
	}
	// out 保存归属该用户的事件；按追加顺序的反向返回，等价于按时间倒序。
	out := make([]RepriceEvent, 0, len(f.events))
	// index 是从最新事件开始倒序遍历的下标。
	for index := len(f.events) - 1; index >= 0; index-- {
		if f.events[index].UserID != userID {
			continue
		}
		out = append(out, f.events[index])
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

// fakeDraftRepricer 是可编程的平台改价端口，用于验证门禁顺序、恰好一次平台调用与结果分类。
type fakeDraftRepricer struct {
	// mu 保护全部字段。
	mu sync.Mutex
	// result 是改价成功时返回的平台结果。
	result DraftRepriceResult
	// err 非空时改价返回该错误；包装 ErrRepriceUncertain 时表示平台可能已收到请求且结果未知。
	err error
	// calls 记录改价被调用的次数，用于证明门禁拒绝时平台零请求、平台阶段恰好一次且无重试。
	calls int
	// gotInput 记录最近一次收到的改价入参，用于确认账号与商品标识来自已上架事实而不是调用方。
	gotInput DraftRepriceInput
	// gotNewPriceCents 记录最近一次收到的改价目标，单位为分。
	gotNewPriceCents int64
}

// RepriceDraft 按预设返回结果或错误，并记录收到的入参与改价目标。
// ctx 是调用方上下文；input 是改价入参；newPriceCents 是改价目标，单位为分。
func (f *fakeDraftRepricer) RepriceDraft(_ context.Context, input DraftRepriceInput, newPriceCents int64) (DraftRepriceResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.gotInput = input
	f.gotNewPriceCents = newPriceCents
	if f.err != nil {
		return DraftRepriceResult{}, f.err
	}
	return f.result, nil
}

// repriceFixture 汇总改价用例需要的依赖与已上架事实。
type repriceFixture struct {
	// service 是被测受控改价服务。
	service *RepriceService
	// drafts 是内存版草稿仓储。
	drafts *fakeDraftRepository
	// purchases 是内存版采购台账仓储。
	purchases *fakePurchaseRepository
	// floors 是内存版底价读取端口。
	floors *fakeFloorReader
	// events 是内存版改价审计仓储。
	events *fakeRepriceRepository
	// repricer 是可编程的平台改价端口。
	repricer *fakeDraftRepricer
	// nowUnix 是夹具可控的注入时钟；用例通过改写它验证时间确实来自注入时钟而不是系统时钟。
	nowUnix *int64
}

// newRepriceFixture 构造一条已上架草稿对应的在售商品夹具，并返回改价服务的全部依赖。
// 夹具直接写入已上架事实：改价只读草稿与采购单的状态，不依赖发布路径的收口细节。
// t 是当前测试句柄；返回值的时钟可由用例改写。
func newRepriceFixture(t *testing.T) *repriceFixture {
	t.Helper()
	// drafts、purchases、floors、events 分别是内存版草稿、采购台账、底价与改价审计仓储。
	drafts, purchases, floors, events := newFakeDraftRepository(), newFakePurchaseRepository(), newFakeFloorReader(), newFakeRepriceRepository()
	// ctx 是夹具构造阶段使用的上下文。
	ctx := context.Background()
	// _, purchaseErr 保存写入夹具采购单的失败原因；采购单必须处于已上架状态才允许改价。
	if _, purchaseErr := purchases.Create(ctx, Purchase{
		UserID: repriceFixtureUserID, Title: "二手显示器", Category: "数码",
		Status: "listed", ListedCookieID: repriceFixtureCookieID, ListedItemID: repriceFixtureItemID,
		ListedAtUnix: repriceFixtureNowUnix - secondsPerDay, FloorPriceCents: repriceFixtureFloorPriceCents,
	}); purchaseErr != nil {
		t.Fatalf("创建夹具采购单: %v", purchaseErr)
	}
	// _, draftErr 保存写入夹具草稿的失败原因；草稿必须处于已上架状态且带平台商品标识。
	if _, draftErr := drafts.Create(ctx, Draft{
		UserID: repriceFixtureUserID, PurchaseID: repriceFixturePurchaseID,
		ListedCookieID: repriceFixtureCookieID, Title: repriceFixtureDraftTitle,
		PriceCents: repriceFixtureCurrentPriceCents, Status: draftStatusPublished,
		PublishedItemID: repriceFixtureItemID, CreatedAtUnix: repriceFixtureNowUnix - secondsPerDay,
	}); draftErr != nil {
		t.Fatalf("创建夹具草稿: %v", draftErr)
	}
	floors.floors[floorKey(repriceFixtureCookieID, repriceFixtureItemID)] = repriceFixtureFloorPriceCents
	// repricer 是默认成功的平台改价端口；需要其他形态的用例会自行改写它的 result 与 err。
	repricer := &fakeDraftRepricer{result: DraftRepriceResult{
		BeforePriceCents: repriceFixtureCurrentPriceCents, AppliedPriceCents: repriceFixtureTargetPriceCents,
	}}
	// nowUnix 是夹具可控的注入时钟读数（Unix 秒）。
	nowUnix := repriceFixtureNowUnix
	// service、serviceErr 是受控改价服务及其构造错误。
	service, serviceErr := NewRepriceService(drafts, purchases, floors, events, repricer, func() int64 { return nowUnix })
	if serviceErr != nil {
		t.Fatalf("NewRepriceService: %v", serviceErr)
	}
	return &repriceFixture{
		service: service, drafts: drafts, purchases: purchases, floors: floors,
		events: events, repricer: repricer, nowUnix: &nowUnix,
	}
}

// seedEvent 预置一条审计事件，用于构造频率、熔断与用户隔离场景。
// t 是当前测试句柄；event 是待预置的事件，主键由仓储按追加顺序生成。
func (f *repriceFixture) seedEvent(t *testing.T, event RepriceEvent) {
	t.Helper()
	// _, appendErr 保存预置审计事件的失败原因。
	if _, appendErr := f.events.AppendRepriceEvent(context.Background(), event); appendErr != nil {
		t.Fatalf("预置审计事件: %v", appendErr)
	}
}

// seedContactEvents 预置 count 条真正联系过平台且状态为 applied 的审计事件。
// 时间分布保证最新一条距今 600 秒（仍在最小间隔之外），且全部落在单日窗口内。
// t 是当前测试句柄；count 是预置条数。
func (f *repriceFixture) seedContactEvents(t *testing.T, count int) {
	t.Helper()
	// index 是当前预置事件的下标；逐条向前间隔 60 秒，避免最新一条触发频率闸门。
	for index := 0; index < count; index++ {
		f.seedEvent(t, RepriceEvent{
			UserID: repriceFixtureUserID, CookieID: repriceFixtureCookieID, ItemID: repriceFixtureItemID,
			Status: RepriceStatusApplied, PlatformContacted: true,
			CreatedAtUnix: repriceFixtureNowUnix - 600 - int64(index)*60,
		})
	}
}

// lastEvent 返回最近追加的审计事件；没有任何事件时让测试失败。
// t 是当前测试句柄。
func (f *repriceFixture) lastEvent(t *testing.T) RepriceEvent {
	t.Helper()
	f.events.mu.Lock()
	defer f.events.mu.Unlock()
	if len(f.events.events) == 0 {
		t.Fatal("每次调用都必须写一条审计事件")
	}
	return f.events.events[len(f.events.events)-1]
}

// assertNoPlatformCall 断言本地闸门拒绝时平台零请求。
// t 是当前测试句柄。
func (f *repriceFixture) assertNoPlatformCall(t *testing.T) {
	t.Helper()
	if f.repricer.calls != 0 {
		t.Fatalf("本地闸门拒绝时平台必须零请求: %d", f.repricer.calls)
	}
}

// assertSkippedAudit 断言最近一条审计是被本地闸门拦下的 skipped 事件。
// t 是当前测试句柄。
func (f *repriceFixture) assertSkippedAudit(t *testing.T) {
	t.Helper()
	// event 是最近追加的审计事件。
	event := f.lastEvent(t)
	if event.Status != RepriceStatusSkipped || event.PlatformContacted {
		t.Fatalf("本地闸门拒绝必须写 skipped 审计且不联系平台: %+v", event)
	}
}

// reprice 是对夹具发起一次合法改价的简写，返回结果与错误。
// t 是当前测试句柄；targetCents 是改价目标，单位为分。
func (f *repriceFixture) reprice(t *testing.T, targetCents int64) (DraftRepriceResult, error) {
	t.Helper()
	return f.service.RepriceDraft(context.Background(), repriceFixtureUserID, repriceFixtureDraftID, targetCents)
}

// TestRepriceDraftRejectsMissingDraft 验证草稿不存在或不属于该用户时返回 ErrDraftNotFound，
// 平台零请求，且审计不写入任何尚未确认的账号或商品标识。
func TestRepriceDraftRejectsMissingDraft(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	// _, repriceErr 保存改价失败原因；使用不存在的草稿主键。
	_, repriceErr := fixture.service.RepriceDraft(context.Background(), repriceFixtureUserID, repriceFixtureDraftID+9000, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, ErrDraftNotFound) {
		t.Fatalf("必须命中 ErrDraftNotFound: %v", repriceErr)
	}
	fixture.assertNoPlatformCall(t)
	fixture.assertSkippedAudit(t)
	// event 是本次被拦下尝试的审计事件；草稿未确认，因此不得写入账号、商品标识与底价。
	event := fixture.lastEvent(t)
	if event.CookieID != "" || event.ItemID != "" || event.PurchaseID != 0 || event.FloorPriceCents != 0 {
		t.Fatalf("草稿未确认时审计不得写入未确认事实: %+v", event)
	}
}

// TestRepriceDraftRejectsNonPublishedDraftStatus 验证草稿状态不是已上架时一律拒绝：
// 不确定状态单独命中 ErrRepriceDraftUncertain，可编辑与已下架命中 ErrDraftLocked。
func TestRepriceDraftRejectsNonPublishedDraftStatus(t *testing.T) {
	// cases 保存全部必须被拒绝的草稿状态与期望命中的哨兵。
	cases := []struct {
		// status 是把夹具草稿改写成的状态。
		status string
		// wantErr 是期望通过 errors.Is 命中的哨兵。
		wantErr error
	}{
		{status: draftStatusDraft, wantErr: ErrDraftLocked},
		{status: draftStatusDelisted, wantErr: ErrDraftLocked},
		{status: draftStatusUncertain, wantErr: ErrRepriceDraftUncertain},
	}
	// statusCase 是当前遍历到的草稿状态形态。
	for _, statusCase := range cases {
		// t.Run 以草稿状态为子测试名。
		t.Run(statusCase.status, func(t *testing.T) {
			// fixture 是已上架夹具。
			fixture := newRepriceFixture(t)
			// stored、getErr 保存夹具草稿与读取失败原因。
			stored, getErr := fixture.drafts.Get(context.Background(), repriceFixtureUserID, repriceFixtureDraftID)
			if getErr != nil {
				t.Fatalf("读取夹具草稿: %v", getErr)
			}
			stored.Status = statusCase.status
			// updateErr 保存改写草稿状态的失败原因。
			if updateErr := fixture.drafts.Update(context.Background(), stored); updateErr != nil {
				t.Fatalf("改写夹具草稿状态: %v", updateErr)
			}
			// _, repriceErr 保存改价失败原因。
			_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
			if !errors.Is(repriceErr, statusCase.wantErr) {
				t.Fatalf("必须命中期望哨兵 %v: %v", statusCase.wantErr, repriceErr)
			}
			fixture.assertNoPlatformCall(t)
			fixture.assertSkippedAudit(t)
		})
	}
}

// TestRepriceDraftRejectsDraftReadFailure 验证草稿读取失败时原样返回读取错误，平台零请求。
func TestRepriceDraftRejectsDraftReadFailure(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	fixture.drafts.getErr = errFakeDraftStorage
	// _, repriceErr 保存改价失败原因。
	_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, errFakeDraftStorage) {
		t.Fatalf("草稿读取失败必须原样返回: %v", repriceErr)
	}
	fixture.assertNoPlatformCall(t)
	fixture.assertSkippedAudit(t)
}

// TestRepriceDraftRejectsPurchaseNotListed 验证采购单不再处于已上架状态时拒绝改价：
// 已售出、已退货或已放弃的采购单不再对应一个可改价的在售商品。
func TestRepriceDraftRejectsPurchaseNotListed(t *testing.T) {
	// statuses 保存全部必须被拒绝的采购单状态。
	statuses := []string{"sold", "returned", "abandoned"}
	// status 是当前遍历到的采购单状态。
	for _, status := range statuses {
		// t.Run 以采购单状态为子测试名。
		t.Run(status, func(t *testing.T) {
			// fixture 是已上架夹具。
			fixture := newRepriceFixture(t)
			// stored、getErr 保存夹具采购单与读取失败原因。
			stored, getErr := fixture.purchases.Get(context.Background(), repriceFixtureUserID, repriceFixturePurchaseID)
			if getErr != nil {
				t.Fatalf("读取夹具采购单: %v", getErr)
			}
			stored.Status = status
			// updateErr 保存改写采购单状态的失败原因。
			if updateErr := fixture.purchases.Update(context.Background(), stored); updateErr != nil {
				t.Fatalf("改写夹具采购单状态: %v", updateErr)
			}
			// _, repriceErr 保存改价失败原因。
			_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
			if !errors.Is(repriceErr, ErrDraftLocked) {
				t.Fatalf("采购单非已上架必须命中 ErrDraftLocked: %v", repriceErr)
			}
			fixture.assertNoPlatformCall(t)
			fixture.assertSkippedAudit(t)
		})
	}
}

// TestRepriceDraftRejectsPurchaseReadFailure 验证采购单读取失败时原样返回读取错误，平台零请求。
func TestRepriceDraftRejectsPurchaseReadFailure(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	fixture.purchases.getErr = errFakePurchaseStorage
	// _, repriceErr 保存改价失败原因。
	_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, errFakePurchaseStorage) {
		t.Fatalf("采购单读取失败必须原样返回: %v", repriceErr)
	}
	fixture.assertNoPlatformCall(t)
	fixture.assertSkippedAudit(t)
}

// TestRepriceDraftRejectsMissingItemID 验证草稿缺少平台商品标识时拒绝改价，
// 绝不降级为「按标题猜商品」。
func TestRepriceDraftRejectsMissingItemID(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	// stored、getErr 保存夹具草稿与读取失败原因。
	stored, getErr := fixture.drafts.Get(context.Background(), repriceFixtureUserID, repriceFixtureDraftID)
	if getErr != nil {
		t.Fatalf("读取夹具草稿: %v", getErr)
	}
	stored.PublishedItemID = ""
	// updateErr 保存改写草稿的失败原因。
	if updateErr := fixture.drafts.Update(context.Background(), stored); updateErr != nil {
		t.Fatalf("改写夹具草稿: %v", updateErr)
	}
	// _, repriceErr 保存改价失败原因。
	_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, errRepriceMissingItemID) {
		t.Fatalf("缺少商品标识必须被拒绝: %v", repriceErr)
	}
	fixture.assertNoPlatformCall(t)
	fixture.assertSkippedAudit(t)
}

// TestRepriceDraftRejectsNonPositivePrice 验证改价目标非正时返回可直接展示的输入校验错误，平台零请求。
func TestRepriceDraftRejectsNonPositivePrice(t *testing.T) {
	// targets 保存全部必须被拒绝的改价目标，单位为分。
	targets := []int64{0, -1}
	// target 是当前遍历到的改价目标。
	for _, target := range targets {
		// t.Run 以改价目标的展示文本为子测试名。
		t.Run(FormatCents(target), func(t *testing.T) {
			// fixture 是已上架夹具。
			fixture := newRepriceFixture(t)
			// _, repriceErr 保存改价失败原因。
			_, repriceErr := fixture.reprice(t, target)
			// validationErr 保存错误链中的输入校验错误。
			var validationErr *ValidationError
			if !errors.As(repriceErr, &validationErr) {
				t.Fatalf("非正改价目标必须返回输入校验错误: %v", repriceErr)
			}
			fixture.assertNoPlatformCall(t)
			fixture.assertSkippedAudit(t)
		})
	}
}

// TestRepriceDraftRejectsMissingFloor 验证查不到冻结底价时拒绝改价并写 skipped 审计：
// 底价未知时改价等于放弃成本下限，审计原因必须说明无关联采购单。
func TestRepriceDraftRejectsMissingFloor(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	delete(fixture.floors.floors, floorKey(repriceFixtureCookieID, repriceFixtureItemID))
	// _, repriceErr 保存改价失败原因。
	_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, ErrNoFloor) {
		t.Fatalf("无关联采购单必须命中 ErrNoFloor: %v", repriceErr)
	}
	fixture.assertNoPlatformCall(t)
	fixture.assertSkippedAudit(t)
	// event 是本次被拦下尝试的审计事件；底价未确认，因此底价字段必须为 0。
	event := fixture.lastEvent(t)
	if event.FloorPriceCents != 0 {
		t.Fatalf("底价未知时审计不得写入底价: %+v", event)
	}
	if !strings.Contains(event.Reason, "无关联采购单") {
		t.Fatalf("审计原因必须说明无关联采购单: %q", event.Reason)
	}
}

// TestRepriceDraftRejectsFloorReadFailure 验证底价反查故障时拒绝改价，平台零请求。
func TestRepriceDraftRejectsFloorReadFailure(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	fixture.floors.err = errRepriceFloorReadFailed
	// _, repriceErr 保存改价失败原因。
	_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, errRepriceFloorReadFailed) {
		t.Fatalf("底价读取失败必须原样返回: %v", repriceErr)
	}
	fixture.assertNoPlatformCall(t)
	fixture.assertSkippedAudit(t)
}

// TestRepriceDraftRejectsNonPositiveFloor 验证反查到底价非正时拒绝改价：
// 零底价意味着命中的行没有成本事实，不能当作「没有下限」。
func TestRepriceDraftRejectsNonPositiveFloor(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	fixture.floors.floors[floorKey(repriceFixtureCookieID, repriceFixtureItemID)] = 0
	// _, repriceErr 保存改价失败原因。
	_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, errRepriceInvalidFloor) {
		t.Fatalf("无效底价必须被拒绝: %v", repriceErr)
	}
	fixture.assertNoPlatformCall(t)
	fixture.assertSkippedAudit(t)
}

// TestRepriceDraftRejectsFloorBreach 验证改价目标低于冻结底价时返回 ErrRepriceFloorBreach，
// 平台零请求，审计如实记录当时生效的底价。
func TestRepriceDraftRejectsFloorBreach(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	// _, repriceErr 保存改价失败原因；目标价比底价低 1 分。
	_, repriceErr := fixture.reprice(t, repriceFixtureFloorPriceCents-1)
	if !errors.Is(repriceErr, ErrRepriceFloorBreach) {
		t.Fatalf("跌破底价必须命中 ErrRepriceFloorBreach: %v", repriceErr)
	}
	fixture.assertNoPlatformCall(t)
	fixture.assertSkippedAudit(t)
	// event 是本次被拦下尝试的审计事件；底价已确认，因此必须如实记录。
	event := fixture.lastEvent(t)
	if event.FloorPriceCents != repriceFixtureFloorPriceCents {
		t.Fatalf("跌破底价的审计必须记录生效底价: %+v", event)
	}
}

// TestRepriceDraftAllowsPriceEqualToFloor 验证改价目标恰好等于冻结底价时允许执行：
// 底价是下限而不是禁区，等于不算跌破。
func TestRepriceDraftAllowsPriceEqualToFloor(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	fixture.repricer.result = DraftRepriceResult{
		BeforePriceCents: repriceFixtureCurrentPriceCents, AppliedPriceCents: repriceFixtureFloorPriceCents,
	}
	// result、repriceErr 分别是改价结果与失败原因。
	result, repriceErr := fixture.reprice(t, repriceFixtureFloorPriceCents)
	if repriceErr != nil {
		t.Fatalf("等于底价必须允许执行: %v", repriceErr)
	}
	if fixture.repricer.calls != 1 || result.AppliedPriceCents != repriceFixtureFloorPriceCents {
		t.Fatalf("等于底价必须恰好发起一次平台改价并生效: calls=%d result=%+v", fixture.repricer.calls, result)
	}
}

// TestRepriceDraftRateLimitedWithinMinInterval 验证距上次平台联系不足最小间隔时返回 ErrRepriceRateLimited，
// 平台零请求并写 skipped 审计。
func TestRepriceDraftRateLimitedWithinMinInterval(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	fixture.seedEvent(t, RepriceEvent{
		UserID: repriceFixtureUserID, CookieID: repriceFixtureCookieID, ItemID: repriceFixtureItemID,
		Status: RepriceStatusApplied, PlatformContacted: true,
		CreatedAtUnix: repriceFixtureNowUnix - (RepriceMinIntervalSeconds - 1),
	})
	// _, repriceErr 保存改价失败原因。
	_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, ErrRepriceRateLimited) {
		t.Fatalf("间隔不足必须命中 ErrRepriceRateLimited: %v", repriceErr)
	}
	fixture.assertNoPlatformCall(t)
	fixture.assertSkippedAudit(t)
}

// TestRepriceDraftAllowsExactlyMinInterval 验证距上次平台联系恰好等于最小间隔时允许执行。
func TestRepriceDraftAllowsExactlyMinInterval(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	fixture.seedEvent(t, RepriceEvent{
		UserID: repriceFixtureUserID, CookieID: repriceFixtureCookieID, ItemID: repriceFixtureItemID,
		Status: RepriceStatusApplied, PlatformContacted: true,
		CreatedAtUnix: repriceFixtureNowUnix - RepriceMinIntervalSeconds,
	})
	// _, repriceErr 保存改价失败原因。
	_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if repriceErr != nil {
		t.Fatalf("恰好等于最小间隔必须允许执行: %v", repriceErr)
	}
	if fixture.repricer.calls != 1 {
		t.Fatalf("允许执行时必须恰好一次平台改价: %d", fixture.repricer.calls)
	}
}

// TestRepriceDraftRateLimitedAtDailyCap 验证单账号单日平台改价次数已达上限时返回 ErrRepriceRateLimited，
// 平台零请求并写 skipped 审计。
func TestRepriceDraftRateLimitedAtDailyCap(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	fixture.seedContactEvents(t, RepriceDailyCap)
	// _, repriceErr 保存改价失败原因。
	_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, ErrRepriceRateLimited) {
		t.Fatalf("达到日上限必须命中 ErrRepriceRateLimited: %v", repriceErr)
	}
	fixture.assertNoPlatformCall(t)
	fixture.assertSkippedAudit(t)
}

// TestRepriceDraftAllowsBelowDailyCap 验证单账号单日平台改价次数仍低于上限时允许执行。
func TestRepriceDraftAllowsBelowDailyCap(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	fixture.seedContactEvents(t, RepriceDailyCap-1)
	// _, repriceErr 保存改价失败原因。
	_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if repriceErr != nil {
		t.Fatalf("低于日上限必须允许执行: %v", repriceErr)
	}
	if fixture.repricer.calls != 1 {
		t.Fatalf("允许执行时必须恰好一次平台改价: %d", fixture.repricer.calls)
	}
}

// TestRepriceDraftRejectsWhenFrequencyStatsUnreadable 验证读不到频率统计时拒绝改价：
// 少发一次请求永远比多发一次安全。
func TestRepriceDraftRejectsWhenFrequencyStatsUnreadable(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	fixture.events.lastContactErr = errRepriceAuditReadFailed
	// _, repriceErr 保存最近联系时间读取失败时的失败原因。
	_, lastErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if !errors.Is(lastErr, errRepriceAuditReadFailed) {
		t.Fatalf("最近联系时间读取失败必须原样返回: %v", lastErr)
	}
	fixture.assertNoPlatformCall(t)
	// countFixture 是只让单日次数统计失败的夹具。
	countFixture := newRepriceFixture(t)
	countFixture.events.countErr = errRepriceAuditReadFailed
	// _, countErr 保存单日次数统计失败时的失败原因。
	_, countErr := countFixture.reprice(t, repriceFixtureTargetPriceCents)
	if !errors.Is(countErr, errRepriceAuditReadFailed) {
		t.Fatalf("单日次数统计失败必须原样返回: %v", countErr)
	}
	countFixture.assertNoPlatformCall(t)
}

// TestRepriceDraftCircuitOpenOnUncertainLastEvent 验证该账号最近一次改价结果不确定时熔断，
// 平台零请求并写 skipped 审计；本批不提供自动恢复路径。
func TestRepriceDraftCircuitOpenOnUncertainLastEvent(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	fixture.seedEvent(t, RepriceEvent{
		UserID: repriceFixtureUserID, CookieID: repriceFixtureCookieID, ItemID: repriceFixtureItemID,
		Status: RepriceStatusUncertain, PlatformContacted: true, CreatedAtUnix: repriceFixtureNowUnix - 600,
	})
	// _, repriceErr 保存改价失败原因。
	_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, ErrRepriceCircuitOpen) {
		t.Fatalf("不确定结果必须触发熔断: %v", repriceErr)
	}
	fixture.assertNoPlatformCall(t)
	fixture.assertSkippedAudit(t)
}

// TestRepriceDraftSkippedEventsDoNotResetCircuit 验证被拦下的尝试写入的 skipped 事件不会复位熔断：
// skipped 不联系平台，不能充当「该账号最近一次平台结果」。
func TestRepriceDraftSkippedEventsDoNotResetCircuit(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	fixture.seedEvent(t, RepriceEvent{
		UserID: repriceFixtureUserID, CookieID: repriceFixtureCookieID, ItemID: repriceFixtureItemID,
		Status: RepriceStatusUncertain, PlatformContacted: true, CreatedAtUnix: repriceFixtureNowUnix - 600,
	})
	// _, firstErr 保存第一次调用的失败原因；第一次调用被熔断拦下并写入 skipped 事件。
	_, firstErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if !errors.Is(firstErr, ErrRepriceCircuitOpen) {
		t.Fatalf("第一次调用必须被熔断拦下: %v", firstErr)
	}
	// 把注入时钟拨到最小间隔之后，排除频率闸门对第二次调用的影响。
	*fixture.nowUnix = repriceFixtureNowUnix + RepriceMinIntervalSeconds
	// _, secondErr 保存第二次调用的失败原因；skipped 事件不得复位熔断。
	_, secondErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if !errors.Is(secondErr, ErrRepriceCircuitOpen) {
		t.Fatalf("skipped 事件不得复位熔断: %v", secondErr)
	}
	fixture.assertNoPlatformCall(t)
}

// TestRepriceDraftCircuitIsPerAccount 验证熔断只针对出问题的账号：另一个账号的联系事件不影响本账号。
func TestRepriceDraftCircuitIsPerAccount(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	fixture.seedEvent(t, RepriceEvent{
		UserID: repriceFixtureUserID, CookieID: repriceFixtureOtherCookieID, ItemID: repriceFixtureItemID,
		Status: RepriceStatusUncertain, PlatformContacted: true, CreatedAtUnix: repriceFixtureNowUnix - 600,
	})
	// _, repriceErr 保存改价失败原因；本账号从未联系过平台，不应被其他账号的熔断影响。
	_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if repriceErr != nil {
		t.Fatalf("其他账号的不确定结果不得熔断本账号: %v", repriceErr)
	}
	if fixture.repricer.calls != 1 {
		t.Fatalf("允许执行时必须恰好一次平台改价: %d", fixture.repricer.calls)
	}
}

// TestRepriceDraftCircuitClosedWhenAuditUnreadable 验证读不到审计列表时按熔断处理（fail-closed）：
// 无法证明该账号最近一次平台结果就不放行。
func TestRepriceDraftCircuitClosedWhenAuditUnreadable(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	fixture.events.listErr = errRepriceAuditReadFailed
	// _, repriceErr 保存改价失败原因。
	_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, ErrRepriceCircuitOpen) {
		t.Fatalf("审计读取失败必须按熔断处理: %v", repriceErr)
	}
	fixture.assertNoPlatformCall(t)
	fixture.assertSkippedAudit(t)
}

// TestRepriceDraftCircuitClosedWhenAuditWindowSaturated 验证审计窗口饱和却找不到该账号的联系记录时按熔断处理：
// 更早的历史可能包含不确定结果，无法证明安全就拒绝。
func TestRepriceDraftCircuitClosedWhenAuditWindowSaturated(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	// index 是当前预置事件的下标；预置满一个审计窗口的其他账号联系事件。
	for index := 0; index < repriceCircuitScanLimit; index++ {
		fixture.seedEvent(t, RepriceEvent{
			UserID: repriceFixtureUserID, CookieID: repriceFixtureOtherCookieID, ItemID: repriceFixtureItemID,
			Status: RepriceStatusApplied, PlatformContacted: true,
			CreatedAtUnix: repriceFixtureNowUnix - 600 - int64(index)*60,
		})
	}
	// _, repriceErr 保存改价失败原因。
	_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, ErrRepriceCircuitOpen) {
		t.Fatalf("窗口饱和且找不到联系记录必须按熔断处理: %v", repriceErr)
	}
	fixture.assertNoPlatformCall(t)
}

// TestRepriceDraftAppliesAndWritesCompleteAudit 验证成功路径恰好发起一次平台改价，
// 平台入参只携带已上架事实，结果与审计字段完整，审计标记联系过平台且摘要不含账号与商品正文。
func TestRepriceDraftAppliesAndWritesCompleteAudit(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	// result、repriceErr 分别是改价结果与失败原因。
	result, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if repriceErr != nil {
		t.Fatalf("成功路径不应报错: %v", repriceErr)
	}
	if fixture.repricer.calls != 1 {
		t.Fatalf("一次改价必须只对应一次平台请求: %d", fixture.repricer.calls)
	}
	// wantInput 是平台端口必须收到的四个事实：账号与商品标识只能来自已上架事实，不得由调用方改写。
	wantInput := DraftRepriceInput{
		UserID: repriceFixtureUserID, CookieID: repriceFixtureCookieID,
		DraftID: repriceFixtureDraftID, ItemID: repriceFixtureItemID,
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
	event := fixture.lastEvent(t)
	if event.ID == 0 || event.Status != RepriceStatusApplied || !event.PlatformContacted ||
		event.UserID != repriceFixtureUserID || event.PurchaseID != repriceFixturePurchaseID ||
		event.DraftID != repriceFixtureDraftID || event.CookieID != repriceFixtureCookieID ||
		event.ItemID != repriceFixtureItemID || event.BeforePriceCents != repriceFixtureCurrentPriceCents ||
		event.AfterPriceCents != repriceFixtureTargetPriceCents ||
		event.FloorPriceCents != repriceFixtureFloorPriceCents || event.CreatedAtUnix != repriceFixtureNowUnix {
		t.Fatalf("成功审计字段不完整: %+v", event)
	}
	if strings.Contains(event.Reason, repriceFixtureCookieID) || strings.Contains(event.Reason, repriceFixtureDraftTitle) {
		t.Fatalf("审计摘要不得含账号标识或商品标题正文: %q", event.Reason)
	}
}

// TestRepriceDraftRejectsPlatformRefusal 验证平台明确拒绝时原样返回普通错误（不置不确定）并写 rejected 审计，
// 使用者修正条件后可以再次尝试。
func TestRepriceDraftRejectsPlatformRefusal(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	fixture.repricer.err = errRepricePlatformRejected
	// _, repriceErr 保存改价失败原因。
	_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, errRepricePlatformRejected) {
		t.Fatalf("必须原样返回平台拒绝错误: %v", repriceErr)
	}
	if errors.Is(repriceErr, ErrRepriceUncertain) {
		t.Fatalf("平台明确拒绝不得置不确定: %v", repriceErr)
	}
	if fixture.repricer.calls != 1 {
		t.Fatalf("拒绝路径必须恰好一次平台请求: %d", fixture.repricer.calls)
	}
	// event 是本次被拒绝尝试的审计事件；平台价格未变，因此两个价格都必须是 0。
	event := fixture.lastEvent(t)
	if event.Status != RepriceStatusRejected || !event.PlatformContacted ||
		event.BeforePriceCents != 0 || event.AfterPriceCents != 0 {
		t.Fatalf("平台拒绝必须写 rejected 审计且价格未变: %+v", event)
	}
}

// TestRepriceDraftRejectsPlatformZeroRequest 验证可证明平台未收到请求的失败同样按普通错误处理：
// 不置不确定、允许再次尝试，但仍然计入联系次数以守住频率上限。
func TestRepriceDraftRejectsPlatformZeroRequest(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	fixture.repricer.err = errRepricePlatformZeroRequest
	// _, repriceErr 保存改价失败原因。
	_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, errRepricePlatformZeroRequest) {
		t.Fatalf("必须原样返回平台零请求错误: %v", repriceErr)
	}
	if errors.Is(repriceErr, ErrRepriceUncertain) {
		t.Fatalf("平台零请求不得置不确定: %v", repriceErr)
	}
	// event 是本次被拒绝尝试的审计事件。
	event := fixture.lastEvent(t)
	if event.Status != RepriceStatusRejected || !event.PlatformContacted {
		t.Fatalf("平台零请求必须写 rejected 审计且计入联系次数: %+v", event)
	}
	// contacts、countErr 保存该账号近一天的联系次数与统计失败原因。
	contacts, countErr := fixture.events.CountPlatformContactsSince(context.Background(), repriceFixtureCookieID, repriceFixtureNowUnix-secondsPerDay)
	if countErr != nil || contacts != 1 {
		t.Fatalf("被拒绝的尝试必须计入联系次数: contacts=%d err=%v", contacts, countErr)
	}
}

// TestRepriceDraftMarksUncertainOnUncertainFailure 验证平台结果不确定时命中 ErrRepriceUncertain 并写 uncertain 审计；
// 后续调用在最小间隔过后仍然被熔断永久拦下，平台零新增请求。
func TestRepriceDraftMarksUncertainOnUncertainFailure(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	fixture.repricer.err = fmt.Errorf("平台响应无法解析: %w", ErrRepriceUncertain)
	// _, repriceErr 保存改价失败原因。
	_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, ErrRepriceUncertain) {
		t.Fatalf("必须命中 ErrRepriceUncertain: %v", repriceErr)
	}
	if fixture.repricer.calls != 1 {
		t.Fatalf("不确定路径必须恰好一次平台请求: %d", fixture.repricer.calls)
	}
	// event 是本次不确定尝试的审计事件；平台快照不可信，因此两个价格都必须是 0。
	event := fixture.lastEvent(t)
	if event.Status != RepriceStatusUncertain || !event.PlatformContacted ||
		event.BeforePriceCents != 0 || event.AfterPriceCents != 0 {
		t.Fatalf("不确定必须写 uncertain 审计且不写入不可信快照: %+v", event)
	}
	// 把注入时钟拨到最小间隔之后，证明拦下第二次调用的是熔断而不是频率闸门。
	*fixture.nowUnix = repriceFixtureNowUnix + RepriceMinIntervalSeconds
	// _, secondErr 保存第二次调用的失败原因；不确定结果必须永久熔断，平台零新增请求。
	_, secondErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if !errors.Is(secondErr, ErrRepriceCircuitOpen) {
		t.Fatalf("不确定结果必须永久熔断: %v", secondErr)
	}
	if fixture.repricer.calls != 1 {
		t.Fatalf("熔断后不得新增平台请求: %d", fixture.repricer.calls)
	}
}

// TestRepriceDraftTreatsCanceledContextAsUncertain 验证调用方上下文已取消时不采信端口的「零请求」声明：
// 取消可能发生在请求发出之后，只能按不确定处理。
func TestRepriceDraftTreatsCanceledContextAsUncertain(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	fixture.repricer.err = errRepricePlatformZeroRequest
	// ctx、cancel 分别是已取消的上下文与取消函数。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// _, repriceErr 保存改价失败原因。
	_, repriceErr := fixture.service.RepriceDraft(ctx, repriceFixtureUserID, repriceFixtureDraftID, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, ErrRepriceUncertain) {
		t.Fatalf("上下文已取消时必须按不确定处理: %v", repriceErr)
	}
	// event 是本次不确定尝试的审计事件。
	event := fixture.lastEvent(t)
	if event.Status != RepriceStatusUncertain || !event.PlatformContacted {
		t.Fatalf("上下文已取消必须写 uncertain 审计: %+v", event)
	}
}

// TestRepriceDraftMarksUncertainWhenTargetNotBelowPlatformPrice 验证平台快照售价已不高于改价目标时按不确定处理：
// 端口契约要求平台层在写请求发出前拦下这种情况，走到这里说明写请求已发出，平台可能已把价格改高，
// 本批不做自动回滚改价，只能交人工核对。
func TestRepriceDraftMarksUncertainWhenTargetNotBelowPlatformPrice(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	fixture.repricer.result = DraftRepriceResult{
		BeforePriceCents: repriceFixtureTargetPriceCents, AppliedPriceCents: repriceFixtureTargetPriceCents,
	}
	// _, repriceErr 保存改价失败原因。
	_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, ErrRepriceUncertain) || !errors.Is(repriceErr, ErrRepriceNotDecrease) {
		t.Fatalf("未降价必须同时命中不确定与未降价哨兵: %v", repriceErr)
	}
	// event 是价格漂移的审计事件；平台已确认执行，因此两个价格都如实记录。
	event := fixture.lastEvent(t)
	if event.Status != RepriceStatusUncertain || !event.PlatformContacted ||
		event.BeforePriceCents != repriceFixtureTargetPriceCents ||
		event.AfterPriceCents != repriceFixtureTargetPriceCents {
		t.Fatalf("价格漂移必须写 uncertain 审计并如实记录平台快照: %+v", event)
	}
}

// TestRepriceDraftMarksUncertainWhenBeforePriceMissing 验证端口没给出写前平台快照售价时按不确定处理：
// 缺少写前售价就无法区分「降价成功」与「平台售价已被改高」，绝不能默认相信结果而记成 applied。
func TestRepriceDraftMarksUncertainWhenBeforePriceMissing(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	// 端口违约：只给出生效价，写前售价留 0。
	fixture.repricer.result = DraftRepriceResult{AppliedPriceCents: repriceFixtureTargetPriceCents}
	// _, repriceErr 保存改价失败原因。
	_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, ErrRepriceUncertain) || !errors.Is(repriceErr, ErrRepriceBeforePriceMissing) {
		t.Fatalf("缺少写前售价必须同时命中不确定与缺少写前售价哨兵: %v", repriceErr)
	}
	// event 是缺少写前售价的审计事件；写前价留 0 表示未取得，生效价如实记录。
	event := fixture.lastEvent(t)
	if event.Status != RepriceStatusUncertain || !event.PlatformContacted ||
		event.BeforePriceCents != 0 || event.AfterPriceCents != repriceFixtureTargetPriceCents {
		t.Fatalf("缺少写前售价必须写 uncertain 审计且写前价留 0: %+v", event)
	}
}

// TestRepriceDraftRejectsNonPositiveBeforePrice 验证端口给出非正写前售价时同样按不确定处理：
// 负或零都不是可信的平台快照售价，不能用它判定方向。
func TestRepriceDraftRejectsNonPositiveBeforePrice(t *testing.T) {
	// beforeCents 是端口返回的不可信写前售价，单位为分。
	beforeCents := []int64{0, -1}
	// want 是当前遍历到的不可信写前售价。
	for _, want := range beforeCents {
		// fixture 每次迭代重建：上一次调用已联系过平台，复用夹具会被频率闸门拦下而测不到本分支。
		fixture := newRepriceFixture(t)
		fixture.repricer.result = DraftRepriceResult{BeforePriceCents: want, AppliedPriceCents: repriceFixtureTargetPriceCents}
		// _, repriceErr 保存改价失败原因。
		_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
		if !errors.Is(repriceErr, ErrRepriceBeforePriceMissing) {
			t.Fatalf("写前售价 %d 必须命中缺少写前售价哨兵: %v", want, repriceErr)
		}
	}
}

// TestRepriceDraftMarksUncertainOnAppliedPriceMismatch 验证平台确认成功但生效价不等于改价目标时按不确定处理：
// 无法证明平台按要求改价，applied 意味着「平台已确认新价格生效」，记错会让后续判断建立在虚假事实上。
func TestRepriceDraftMarksUncertainOnAppliedPriceMismatch(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	// driftedCents 是平台实际生效价，单位为分；与改价目标相差 100 分。
	driftedCents := repriceFixtureTargetPriceCents + 100
	fixture.repricer.result = DraftRepriceResult{
		BeforePriceCents: repriceFixtureCurrentPriceCents, AppliedPriceCents: driftedCents,
	}
	// _, repriceErr 保存改价失败原因。
	_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, ErrRepriceUncertain) {
		t.Fatalf("生效价不一致必须命中 ErrRepriceUncertain: %v", repriceErr)
	}
	// event 是生效价不一致的审计事件；平台已确认执行，因此两个价格都如实记录。
	event := fixture.lastEvent(t)
	if event.Status != RepriceStatusUncertain || !event.PlatformContacted ||
		event.BeforePriceCents != repriceFixtureCurrentPriceCents || event.AfterPriceCents != driftedCents {
		t.Fatalf("生效价不一致必须写 uncertain 审计并如实记录平台快照: %+v", event)
	}
}

// TestRepriceDraftAuditFailureDoesNotFlipSuccess 验证审计写入失败不翻转成功结果：
// 平台已确认生效时结果仍是成功结果，错误里只带审计失败信息，且不触发任何重试。
func TestRepriceDraftAuditFailureDoesNotFlipSuccess(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	fixture.events.appendErr = errRepriceAuditWriteFailed
	// result、repriceErr 分别是改价结果与失败原因。
	result, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if result.Skipped || result.AppliedPriceCents != repriceFixtureTargetPriceCents {
		t.Fatalf("审计失败不得改变成功结果: %+v", result)
	}
	if !errors.Is(repriceErr, errRepriceAuditWriteFailed) {
		t.Fatalf("审计失败必须通过错误告知调用方: %v", repriceErr)
	}
	if errors.Is(repriceErr, ErrRepriceUncertain) {
		t.Fatalf("审计失败不得把成功翻转成不确定: %v", repriceErr)
	}
	if fixture.repricer.calls != 1 {
		t.Fatalf("审计失败不得触发平台重试: %d", fixture.repricer.calls)
	}
}

// TestRepriceDraftAuditFailureDoesNotFlipUncertain 验证审计写入失败不改变不确定分类：
// 平台是否已执行只由平台调用结果唯一决定。
func TestRepriceDraftAuditFailureDoesNotFlipUncertain(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	fixture.repricer.err = fmt.Errorf("平台会话失效: %w", ErrRepriceUncertain)
	fixture.events.appendErr = errRepriceAuditWriteFailed
	// _, repriceErr 保存改价失败原因。
	_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, ErrRepriceUncertain) {
		t.Fatalf("审计失败不得改变不确定分类: %v", repriceErr)
	}
	if !errors.Is(repriceErr, errRepriceAuditWriteFailed) {
		t.Fatalf("审计失败必须作为附加信息保留: %v", repriceErr)
	}
	if fixture.repricer.calls != 1 {
		t.Fatalf("审计失败不得触发平台重试: %d", fixture.repricer.calls)
	}
}

// TestRepriceDraftAuditFailureDoesNotFlipRejection 验证审计写入失败不把普通拒绝翻转成不确定。
func TestRepriceDraftAuditFailureDoesNotFlipRejection(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	fixture.repricer.err = errRepricePlatformRejected
	fixture.events.appendErr = errRepriceAuditWriteFailed
	// _, repriceErr 保存改价失败原因。
	_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, errRepricePlatformRejected) {
		t.Fatalf("必须保留平台拒绝错误: %v", repriceErr)
	}
	if errors.Is(repriceErr, ErrRepriceUncertain) {
		t.Fatalf("审计失败不得把普通拒绝翻转成不确定: %v", repriceErr)
	}
}

// TestRepriceDraftRejectsWithoutRepricer 验证组合根未接入改价能力时返回明确错误「改价能力未接入」，
// 平台零请求并写 skipped 审计。
func TestRepriceDraftRejectsWithoutRepricer(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	// service、serviceErr 是摘掉改价端口后的服务及其构造错误。
	service, serviceErr := NewRepriceService(fixture.drafts, fixture.purchases, fixture.floors, fixture.events, nil, func() int64 { return repriceFixtureNowUnix })
	if serviceErr != nil {
		t.Fatalf("NewRepriceService: %v", serviceErr)
	}
	// _, repriceErr 保存改价失败原因。
	_, repriceErr := service.RepriceDraft(context.Background(), repriceFixtureUserID, repriceFixtureDraftID, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, errRepriceNotWired) || !strings.Contains(repriceErr.Error(), "改价能力未接入") {
		t.Fatalf("未接入改价能力必须返回明确错误: %v", repriceErr)
	}
	fixture.assertNoPlatformCall(t)
	fixture.assertSkippedAudit(t)
}

// TestNewRepriceServiceRejectsNilDependencies 验证构造器拒绝任一 nil 必需依赖，绝不半构造。
func TestNewRepriceServiceRejectsNilDependencies(t *testing.T) {
	// fixture 是已上架夹具，用于提供合法的非 nil 依赖。
	fixture := newRepriceFixture(t)
	// now 是合法的注入时钟。
	now := func() int64 { return repriceFixtureNowUnix }
	// cases 保存全部必须被构造器拒绝的依赖缺失形态。
	cases := []struct {
		// name 是子测试名。
		name string
		// build 按该形态构造服务，返回构造结果与错误。
		build func() (*RepriceService, error)
	}{
		{name: "草稿仓储为空", build: func() (*RepriceService, error) {
			return NewRepriceService(nil, fixture.purchases, fixture.floors, fixture.events, fixture.repricer, now)
		}},
		{name: "采购台账仓储为空", build: func() (*RepriceService, error) {
			return NewRepriceService(fixture.drafts, nil, fixture.floors, fixture.events, fixture.repricer, now)
		}},
		{name: "底价读取端口为空", build: func() (*RepriceService, error) {
			return NewRepriceService(fixture.drafts, fixture.purchases, nil, fixture.events, fixture.repricer, now)
		}},
		{name: "改价审计仓储为空", build: func() (*RepriceService, error) {
			return NewRepriceService(fixture.drafts, fixture.purchases, fixture.floors, nil, fixture.repricer, now)
		}},
		{name: "注入时钟为空", build: func() (*RepriceService, error) {
			return NewRepriceService(fixture.drafts, fixture.purchases, fixture.floors, fixture.events, fixture.repricer, nil)
		}},
	}
	// nilCase 是当前遍历到的依赖缺失形态。
	for _, nilCase := range cases {
		// t.Run 以依赖缺失形态为子测试名。
		t.Run(nilCase.name, func(t *testing.T) {
			// service、buildErr 分别是构造结果与构造错误。
			service, buildErr := nilCase.build()
			if buildErr == nil || service != nil {
				t.Fatalf("nil 依赖必须被拒绝且不得半构造: service=%+v err=%v", service, buildErr)
			}
		})
	}
}

// TestRepriceDraftCallsPlatformExactlyOnce 验证成功、拒绝与不确定三条路径都恰好发起一次平台请求、
// 恰好写一条审计，没有任何重试。
func TestRepriceDraftCallsPlatformExactlyOnce(t *testing.T) {
	// modes 保存三条必须恰好一次平台请求的结果形态。
	modes := []struct {
		// name 是子测试名。
		name string
		// err 非空时让平台端口返回该错误。
		err error
	}{
		{name: "成功"},
		{name: "平台明确拒绝", err: errRepricePlatformRejected},
		{name: "平台结果不确定", err: fmt.Errorf("平台系统错误: %w", ErrRepriceUncertain)},
	}
	// mode 是当前遍历到的结果形态。
	for _, mode := range modes {
		// t.Run 以结果形态为子测试名。
		t.Run(mode.name, func(t *testing.T) {
			// fixture 是已上架夹具。
			fixture := newRepriceFixture(t)
			fixture.repricer.err = mode.err
			// 本用例只关心平台请求与审计写入次数，因此刻意丢弃改价结果与错误。
			_, _ = fixture.reprice(t, repriceFixtureTargetPriceCents)
			if fixture.repricer.calls != 1 {
				t.Fatalf("必须恰好一次平台请求: %d", fixture.repricer.calls)
			}
			if fixture.events.appendCalls != 1 {
				t.Fatalf("必须恰好写一条审计: %d", fixture.events.appendCalls)
			}
		})
	}
}

// TestListRepriceEventsIsolatesUsers 验证审计列表按用户隔离，且条数上限原样透传给持久层。
func TestListRepriceEventsIsolatesUsers(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	fixture.seedEvent(t, RepriceEvent{
		UserID: repriceFixtureUserID, CookieID: repriceFixtureCookieID, ItemID: repriceFixtureItemID,
		Status: RepriceStatusApplied, PlatformContacted: true, CreatedAtUnix: repriceFixtureNowUnix - 300,
	})
	fixture.seedEvent(t, RepriceEvent{
		UserID: repriceFixtureOtherUserID, CookieID: repriceFixtureOtherCookieID, ItemID: repriceFixtureItemID,
		Status: RepriceStatusApplied, PlatformContacted: true, CreatedAtUnix: repriceFixtureNowUnix - 200,
	})
	// events、listErr 保存当前用户的审计事件与读取失败原因。
	events, listErr := fixture.service.ListRepriceEvents(context.Background(), repriceFixtureUserID, 50)
	if listErr != nil {
		t.Fatalf("读取审计列表: %v", listErr)
	}
	if len(events) != 1 || events[0].UserID != repriceFixtureUserID || events[0].CookieID != repriceFixtureCookieID {
		t.Fatalf("审计列表必须按用户隔离: %+v", events)
	}
	// otherEvents、otherErr 保存另一个用户的审计事件与读取失败原因。
	otherEvents, otherErr := fixture.service.ListRepriceEvents(context.Background(), repriceFixtureOtherUserID, 50)
	if otherErr != nil {
		t.Fatalf("读取另一个用户的审计列表: %v", otherErr)
	}
	if len(otherEvents) != 1 || otherEvents[0].CookieID != repriceFixtureOtherCookieID {
		t.Fatalf("另一个用户只能看到自己的审计: %+v", otherEvents)
	}
	if fixture.events.gotLimit != 50 {
		t.Fatalf("条数上限必须原样透传: %d", fixture.events.gotLimit)
	}
}

// TestRepriceDraftUsesInjectedClock 验证时间完全来自注入时钟：改写注入时钟后审计时间戳随之改变，
// 且频率闸门以注入时钟而不是系统时钟判定间隔。
func TestRepriceDraftUsesInjectedClock(t *testing.T) {
	// fixture 是已上架夹具。
	fixture := newRepriceFixture(t)
	// movedUnix 是把注入时钟拨到的新时刻（Unix 秒）；与夹具默认时刻不同才能证明时间戳来自注入时钟。
	movedUnix := repriceFixtureNowUnix + 987654
	*fixture.nowUnix = movedUnix
	fixture.seedEvent(t, RepriceEvent{
		UserID: repriceFixtureUserID, CookieID: repriceFixtureCookieID, ItemID: repriceFixtureItemID,
		Status: RepriceStatusApplied, PlatformContacted: true,
		CreatedAtUnix: movedUnix - (RepriceMinIntervalSeconds - 1),
	})
	// _, repriceErr 保存改价失败原因；按注入时钟距上次联系不足最小间隔，必须被频率闸门拦下。
	_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
	if !errors.Is(repriceErr, ErrRepriceRateLimited) {
		t.Fatalf("频率闸门必须按注入时钟判定: %v", repriceErr)
	}
	fixture.assertNoPlatformCall(t)
	// event 是本次被拦下尝试的审计事件；时间戳必须等于注入时钟读数。
	event := fixture.lastEvent(t)
	if event.CreatedAtUnix != movedUnix {
		t.Fatalf("审计时间戳必须来自注入时钟: %d", event.CreatedAtUnix)
	}
}

// TestRepriceDraftRecordsGateBeforePrice 验证平台侧本地闸门拦下时审计如实记录写前平台快照售价。
// 平台层零写请求，因此快照售价就是本次尝试之前平台上的实际售价；把它记成 0 会让审计里唯一的价格事实丢失。
// 生效价必须保持 0：写请求未发出，价格确实没有生效。
func TestRepriceDraftRecordsGateBeforePrice(t *testing.T) {
	// cases 覆盖四道快照闸门；wantKind 是期望的应用层闸门类型。
	cases := []struct {
		// name 是当前闸门的名称。
		name string
		// kind 是当前闸门的应用层类型。
		kind RepriceLocalGateKind
	}{
		{name: "虚拟类目", kind: RepriceGateVirtualCategory},
		{name: "多规格", kind: RepriceGateMultiSKU},
		{name: "非在售", kind: RepriceGateNotOnSale},
		{name: "只降不涨", kind: RepriceGateNotDecrease},
	}
	// testCase 是当前闸门形态。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// fixture 是已上架夹具。
			fixture := newRepriceFixture(t)
			// gateErr 是端口返回的平台侧本地闸门错误；改前价取夹具平台当前售价以验证它原样进审计。
			gateErr := &RepriceLocalGateError{Kind: testCase.kind, BeforePriceCents: repriceFixtureCurrentPriceCents, Detail: "类目名命中虚拟或服务类关键词"}
			fixture.repricer.err = errors.Join(ErrRepriceLocalGate, gateErr)
			// _, repriceErr 保存改价失败原因。
			_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
			if !errors.Is(repriceErr, ErrRepriceLocalGate) {
				t.Fatalf("必须命中本地闸门哨兵: %v", repriceErr)
			}
			if errors.Is(repriceErr, ErrRepriceUncertain) {
				t.Fatalf("本地闸门不得置不确定：平台零写请求，修正后可以再次尝试: %v", repriceErr)
			}
			if fixture.repricer.calls != 1 {
				t.Fatalf("闸门路径必须恰好一次平台请求: %d", fixture.repricer.calls)
			}
			// event 是本次被拦下尝试的审计事件。
			event := fixture.lastEvent(t)
			if event.Status != RepriceStatusRejected || !event.PlatformContacted {
				t.Fatalf("闸门拦下必须写 rejected 审计且计入联系次数: %+v", event)
			}
			if event.BeforePriceCents != repriceFixtureCurrentPriceCents {
				t.Errorf("审计改前价必须是写前平台快照售价 %d（单位：分），实际=%d", repriceFixtureCurrentPriceCents, event.BeforePriceCents)
			}
			if event.AfterPriceCents != 0 {
				t.Errorf("写请求未发出，生效价必须保持 0，实际=%d", event.AfterPriceCents)
			}
			// 审计原因必须换成闸门的具体安全原因，而不是笼统的「平台明确拒绝改价或未收到请求」。
			if !strings.Contains(event.Reason, testCase.kind.Label()) {
				t.Errorf("审计原因必须含闸门类型说明 %q，实际=%q", testCase.kind.Label(), event.Reason)
			}
			if event.Reason == "平台明确拒绝改价或未收到请求，价格未变，可修正后再次尝试" {
				t.Errorf("闸门拦下不得退回笼统拒绝文案: %q", event.Reason)
			}
			// 审计原因禁止含商品标题正文。
			if strings.Contains(event.Reason, repriceFixtureDraftTitle) {
				t.Errorf("审计原因不得含商品标题正文: %q", event.Reason)
			}
		})
	}
}

// TestRepriceDraftKeepsZeroPricesWithoutGateError 验证普通平台拒绝与裸零请求仍把两个价格都记成 0。
// 这两条路径没有任何可信的平台快照价格：把改前价记成目标价或本地价会让审计凭空多出一条价格事实。
func TestRepriceDraftKeepsZeroPricesWithoutGateError(t *testing.T) {
	// cases 覆盖两条非闸门拒绝路径。
	cases := []struct {
		// name 是当前路径的名称。
		name string
		// platformErr 是该路径注入的端口错误。
		platformErr error
	}{
		{name: "平台明确拒绝", platformErr: errRepricePlatformRejected},
		{name: "裸零请求", platformErr: errRepricePlatformZeroRequest},
	}
	// testCase 是当前路径。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// fixture 是已上架夹具。
			fixture := newRepriceFixture(t)
			fixture.repricer.err = testCase.platformErr
			// _, repriceErr 保存改价失败原因。
			_, repriceErr := fixture.reprice(t, repriceFixtureTargetPriceCents)
			if !errors.Is(repriceErr, testCase.platformErr) {
				t.Fatalf("必须原样返回端口错误: %v", repriceErr)
			}
			if errors.Is(repriceErr, ErrRepriceLocalGate) {
				t.Fatalf("非闸门拒绝不得被误报成本地闸门: %v", repriceErr)
			}
			// event 是本次被拒绝尝试的审计事件；没有任何可信平台快照，两个价格都必须是 0。
			event := fixture.lastEvent(t)
			if event.Status != RepriceStatusRejected || !event.PlatformContacted ||
				event.BeforePriceCents != 0 || event.AfterPriceCents != 0 {
				t.Fatalf("非闸门拒绝必须写 rejected 审计且两个价格都为 0: %+v", event)
			}
			if event.Reason != "平台明确拒绝改价或未收到请求，价格未变，可修正后再次尝试" {
				t.Errorf("非闸门拒绝必须保留笼统拒绝文案，实际=%q", event.Reason)
			}
		})
	}
}

// TestRepriceLocalGateErrorTextIsClosedSet 验证闸门错误文本只由类型闭集与安全补充说明构成。
// 未知类型必须退回通用说明而不是原样返回内部标识字符串：类型字符串是内部标识，不应该出现在使用者可见的文案里。
func TestRepriceLocalGateErrorTextIsClosedSet(t *testing.T) {
	// cases 覆盖四个已知类型与一个未知类型。
	cases := []struct {
		// name 是当前类型的名称。
		name string
		// kind 是当前闸门类型取值。
		kind RepriceLocalGateKind
		// detail 是安全补充说明。
		detail string
		// wantLabel 是期望出现的固定中文说明。
		wantLabel string
	}{
		{name: "虚拟类目", kind: RepriceGateVirtualCategory, detail: "类目名命中虚拟或服务类关键词", wantLabel: "无法确认为实物类目"},
		{name: "多规格", kind: RepriceGateMultiSKU, wantLabel: "多规格商品不支持在售改价"},
		{name: "非在售", kind: RepriceGateNotOnSale, wantLabel: "商品当前不是在售状态"},
		{name: "只降不涨", kind: RepriceGateNotDecrease, wantLabel: "平台当前售价不高于改价目标，本批只做降价"},
		{name: "未知类型", kind: RepriceLocalGateKind("platform_internal_kind_7"), wantLabel: "平台侧本地闸门拦下改价"},
	}
	// testCase 是当前类型。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// gateErr 是当前类型的闸门错误。
			gateErr := &RepriceLocalGateError{Kind: testCase.kind, BeforePriceCents: 19800, Detail: testCase.detail}
			// text 是使用者可见的错误文本。
			text := gateErr.Error()
			if !strings.Contains(text, testCase.wantLabel) {
				t.Errorf("错误文本应含固定说明 %q，实际=%q", testCase.wantLabel, text)
			}
			// 内部类型标识不得出现在使用者可见文本里。
			if strings.Contains(text, string(testCase.kind)) {
				t.Errorf("错误文本不得含内部类型标识 %q: %q", testCase.kind, text)
			}
			// 闸门拦下必须明确说明平台零写请求且价格未变，避免使用者误以为需要重试。
			if !strings.Contains(text, "平台零写请求") || !strings.Contains(text, "价格未变") {
				t.Errorf("错误文本必须说明平台零写请求且价格未变: %q", text)
			}
			// 安全补充说明为空时不得出现多余的分隔符。
			if testCase.detail == "" && strings.Contains(text, "；") {
				t.Errorf("无补充说明时不得出现分隔符: %q", text)
			}
		})
	}
}
