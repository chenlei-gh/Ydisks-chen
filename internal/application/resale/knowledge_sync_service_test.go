package resale

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
)

// resyncLatestPurchaseID 是重同步用例里主键最大的候选采购单；重同步必须选中它，与端口返回顺序无关。
const resyncLatestPurchaseID = int64(9)

// resyncOlderPurchaseID 是重同步用例里主键较小的候选采购单；它绝不能被选中。
const resyncOlderPurchaseID = int64(7)

// resyncFixedNowUnix 是重同步用例注入的固定同步时间（Unix 秒），用于证明同步时间来自注入时钟而不是系统时间。
const resyncFixedNowUnix = int64(1717171717)

// resyncListedCookieID 是重同步用例使用的上架账号标识。
const resyncListedCookieID = "acc-resync"

// resyncListedItemID 是重同步用例使用的平台商品标识。
const resyncListedItemID = "item-resync-1"

// resyncBuyPriceCentsText 是采购单买入金额（单位为分）的十进制文本；它绝不允许出现在知识库正文里。
const resyncBuyPriceCentsText = "10000"

// resyncLatestConditionNote 是主键最大候选的成色备注原文，属于可对买家披露的白名单事实。
const resyncLatestConditionNote = "屏幕无划痕"

// resyncOlderConditionNote 是主键较小候选的成色备注原文；它出现在正文里就说明选错了采购单。
const resyncOlderConditionNote = "旧候选成色"

// resyncPurchaseFinderStub 是知识库重同步的采购单反查端口替身：按预设返回候选或错误，并记录收到的定位条件。
type resyncPurchaseFinderStub struct {
	// mu 保护全部字段。
	mu sync.Mutex
	// candidates 是反查返回的候选采购单；顺序刻意不保证主键倒序，用于证明服务不依赖端口返回次序。
	candidates []ListedPurchase
	// err 非空时反查直接返回该错误，用于验证反查失败不会被伪装成「没有关联采购单」。
	err error
	// calls 记录反查被调用的次数，用于证明无效输入不会触碰数据库。
	calls int
	// gotUserID 记录最近一次收到的发起者主键，用于确认反查确实带 user 过滤。
	gotUserID int64
	// gotCookieID 记录最近一次收到的上架账号标识，用于确认去空白后的传参。
	gotCookieID string
	// gotItemID 记录最近一次收到的平台商品标识，用于确认去空白后的传参。
	gotItemID string
}

// FindByListedItem 记录收到的定位条件，并按预设返回候选采购单或反查错误。
func (f *resyncPurchaseFinderStub) FindByListedItem(_ context.Context, userID int64, cookieID, itemID string) ([]ListedPurchase, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.gotUserID, f.gotCookieID, f.gotItemID = userID, cookieID, itemID
	if f.err != nil {
		return nil, f.err
	}
	return f.candidates, nil
}

// resyncDraftFinderStub 是知识库重同步的已上架草稿反查端口替身：按预设返回草稿或错误，并记录收到的定位条件。
type resyncDraftFinderStub struct {
	// mu 保护全部字段。
	mu sync.Mutex
	// draft 是反查返回的已上架草稿；零值表示调用方必须同时设置 err。
	draft Draft
	// err 非空时反查直接返回该错误，用于验证 ErrDraftNotFound 原样上抛。
	err error
	// calls 记录反查被调用的次数。
	calls int
	// gotUserID 记录最近一次收到的发起者主键，用于确认草稿反查同样带 user 过滤。
	gotUserID int64
	// gotCookieID 记录最近一次收到的上架账号标识。
	gotCookieID string
	// gotItemID 记录最近一次收到的平台商品标识。
	gotItemID string
}

// FindPublishedByItem 记录收到的定位条件，并按预设返回已上架草稿或反查错误。
func (f *resyncDraftFinderStub) FindPublishedByItem(_ context.Context, userID int64, cookieID, itemID string) (Draft, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.gotUserID, f.gotCookieID, f.gotItemID = userID, cookieID, itemID
	if f.err != nil {
		return Draft{}, f.err
	}
	return f.draft, nil
}

// resyncRecordingInspections 包装内存版验货仓储并记录门禁收到的采购单主键，用于断言重同步选中哪一笔候选。
type resyncRecordingInspections struct {
	// inner 是被包装的内存版验货仓储。
	inner *fakeInspectionRepository
	// mu 保护 gotPurchaseID。
	mu sync.Mutex
	// gotPurchaseID 记录最近一次「最新验货」读取收到的采购单主键。
	gotPurchaseID int64
}

// List 透传给被包装的验货仓储。
func (f *resyncRecordingInspections) List(ctx context.Context, userID, purchaseID int64) ([]Inspection, error) {
	return f.inner.List(ctx, userID, purchaseID)
}

// Create 透传给被包装的验货仓储。
func (f *resyncRecordingInspections) Create(ctx context.Context, inspection Inspection) (int64, error) {
	return f.inner.Create(ctx, inspection)
}

// Latest 记录收到的采购单主键后透传给被包装的验货仓储；门禁口径仍由应用层唯一方法负责。
func (f *resyncRecordingInspections) Latest(ctx context.Context, userID, purchaseID int64) (Inspection, error) {
	f.mu.Lock()
	f.gotPurchaseID = purchaseID
	f.mu.Unlock()
	return f.inner.Latest(ctx, userID, purchaseID)
}

// resyncFixture 汇总重同步用例所需的端口替身与被测服务。
type resyncFixture struct {
	// service 是被测的知识库重同步服务。
	service *KnowledgeResyncService
	// purchases 是采购单反查端口替身。
	purchases *resyncPurchaseFinderStub
	// drafts 是已上架草稿反查端口替身。
	drafts *resyncDraftFinderStub
	// inspections 是记录门禁采购单主键的验货仓储替身。
	inspections *resyncRecordingInspections
	// syncer 是知识库系统区写入端口替身。
	syncer *fakeItemKnowledgeSyncer
}

// resyncListedDraft 返回一条邮费与发货地齐全的已上架草稿；邮费金额单位为分。
func resyncListedDraft() Draft {
	return Draft{
		UserID: 1, PurchaseID: resyncLatestPurchaseID, ListedCookieID: resyncListedCookieID,
		Title: "二手显示器 27 寸", PostageMode: "fixed", PostageCents: 1200,
		Location: validDraftLocation(), Status: draftStatusPublished, PublishedItemID: resyncListedItemID,
	}
}

// newResyncFixture 构造重同步用例的端口替身与被测服务；验货记录由调用方按需补写。
// t 是当前测试句柄；candidates 是反查端口返回的候选采购单，返回顺序不做任何保证。
func newResyncFixture(t *testing.T, candidates []ListedPurchase) *resyncFixture {
	t.Helper()
	// purchases 是采购单反查端口替身。
	purchases := &resyncPurchaseFinderStub{candidates: candidates}
	// drafts 是已上架草稿反查端口替身；默认返回一条邮费与发货地齐全的已上架草稿。
	drafts := &resyncDraftFinderStub{draft: resyncListedDraft()}
	// inner 是内存版验货仓储；重同步只读最新一条结论，不会写入任何记录。
	inner := newFakeInspectionRepository()
	// inspections 是记录门禁采购单主键的验货仓储替身。
	inspections := &resyncRecordingInspections{inner: inner}
	// ledger 是验货服务构造必需的采购台账端口；门禁只读验货仓储，不会经它触碰数据库。
	ledger := newFakePurchaseRepository()
	// inspectionService 是提供唯一门禁口径的验货服务。
	inspectionService := mustInspectionService(t, inspections, ledger)
	// syncer 是知识库系统区写入端口替身。
	syncer := &fakeItemKnowledgeSyncer{}
	// service、serviceErr 是被测重同步服务及其构造错误；时钟注入固定值以便确定性断言同步时间。
	service, serviceErr := NewKnowledgeResyncService(purchases, drafts, inspectionService, syncer, func() int64 { return resyncFixedNowUnix })
	if serviceErr != nil {
		t.Fatalf("NewKnowledgeResyncService: %v", serviceErr)
	}
	return &resyncFixture{service: service, purchases: purchases, drafts: drafts, inspections: inspections, syncer: syncer}
}

// seedResyncInspection 为指定采购单写入一条验货记录；result 是验货结论，flawNote 与 accessories 是可披露事实原文。
// t 是当前测试句柄；fixture 是重同步夹具；purchaseID 是被验货的采购单主键。
func seedResyncInspection(t *testing.T, fixture *resyncFixture, purchaseID int64, result, flawNote, accessories string) {
	t.Helper()
	// _, createErr 保存写入验货记录的失败原因；写入失败时夹具不成立，必须立即终止。
	if _, createErr := fixture.inspections.inner.Create(context.Background(), Inspection{
		UserID: 1, PurchaseID: purchaseID, Result: result, FlawNote: flawNote, Accessories: accessories,
	}); createErr != nil {
		t.Fatalf("写入验货记录: %v", createErr)
	}
}

// TestResyncItemFactsWritesWhitelistedFactsOnly 验证正常重同步只写入六项白名单事实，
// 且正文绝不含成本、底价、毛利、买入价、目标毛利任何字段名与买入金额数值——正文会被注入 AI 提示词，买家可以套出。
func TestResyncItemFactsWritesWhitelistedFactsOnly(t *testing.T) {
	// fixture 是带单笔候选采购单的夹具。
	fixture := newResyncFixture(t, []ListedPurchase{{ID: resyncLatestPurchaseID, ConditionNote: resyncLatestConditionNote}})
	// 为主键最大的候选写入通过结论的验货记录；瑕疵与配件是唯一允许进入正文的验货事实。
	seedResyncInspection(t, fixture, resyncLatestPurchaseID, inspectionResultPass, "边框一处磕碰", "原装充电器")
	// facts、syncedAt、err 分别是本次重同步写回的正文、同步时间（Unix 秒）与失败原因；账号标识刻意带首尾空白以验证去空白传参。
	facts, syncedAt, err := fixture.service.ResyncItemFacts(context.Background(), 1, "  "+resyncListedCookieID+"  ", " "+resyncListedItemID+" ")
	if err != nil {
		t.Fatalf("ResyncItemFacts: %v", err)
	}
	if syncedAt != resyncFixedNowUnix {
		t.Fatalf("同步时间必须来自注入时钟: %d", syncedAt)
	}
	if fixture.syncer.calls != 1 || fixture.syncer.gotFacts != facts {
		t.Fatalf("必须恰好写入一次且写入正文与返回值一致: calls=%d", fixture.syncer.calls)
	}
	if fixture.syncer.gotCookieID != resyncListedCookieID || fixture.syncer.gotItemID != resyncListedItemID {
		t.Fatalf("写入目标必须是去空白后的上架事实: cookie=%q item=%q", fixture.syncer.gotCookieID, fixture.syncer.gotItemID)
	}
	if fixture.purchases.calls != 1 || fixture.purchases.gotUserID != 1 ||
		fixture.purchases.gotCookieID != resyncListedCookieID || fixture.purchases.gotItemID != resyncListedItemID {
		t.Fatalf("采购单反查必须恰好一次且带 user 过滤与去空白标识: %+v", fixture.purchases)
	}
	if fixture.drafts.calls != 1 || fixture.drafts.gotUserID != 1 ||
		fixture.drafts.gotCookieID != resyncListedCookieID || fixture.drafts.gotItemID != resyncListedItemID {
		t.Fatalf("草稿反查必须恰好一次且带 user 过滤与去空白标识: %+v", fixture.drafts)
	}
	// want 是当前逐项确认必须出现的白名单事实。
	for _, want := range []string{"验货结论：已通过", "成色：" + resyncLatestConditionNote, "瑕疵：边框一处磕碰", "配件：原装充电器", "邮费：12.00 元", "发货地：浙江省杭州市西湖区"} {
		if !strings.Contains(facts, want) {
			t.Fatalf("正文缺少白名单事实 %q: %q", want, facts)
		}
	}
	// banned 是绝不允许出现在正文里的经营字段名与买入金额文本。
	for _, banned := range []string{"成本", "底价", "毛利", "买入价", "目标毛利", resyncBuyPriceCentsText} {
		if strings.Contains(facts, banned) {
			t.Fatalf("正文出现被禁止的经营信息 %q: %q", banned, facts)
		}
	}
}

// TestResyncItemFactsRejectsEmptyCandidates 验证上架商品没有关联任何仍可能成交的采购单时以专用哨兵拒绝，且不写入知识库。
func TestResyncItemFactsRejectsEmptyCandidates(t *testing.T) {
	// fixture 是没有任何候选采购单的夹具。
	fixture := newResyncFixture(t, nil)
	// _, _, err 保存本次重同步的失败原因。
	_, _, err := fixture.service.ResyncItemFacts(context.Background(), 1, resyncListedCookieID, resyncListedItemID)
	if !errors.Is(err, ErrKnowledgeResyncNoListedPurchase) {
		t.Fatalf("没有关联采购单必须返回 ErrKnowledgeResyncNoListedPurchase: %v", err)
	}
	if fixture.syncer.calls != 0 {
		t.Fatalf("拒绝时不得写入知识库: calls=%d", fixture.syncer.calls)
	}
}

// TestResyncItemFactsPicksLargestPurchaseID 验证多笔候选时取主键最大的一笔，与端口返回次序无关。
func TestResyncItemFactsPicksLargestPurchaseID(t *testing.T) {
	// fixture 是候选按主键升序返回的夹具；主键最大的候选排在最后，用于证明服务不依赖端口次序。
	fixture := newResyncFixture(t, []ListedPurchase{
		{ID: resyncOlderPurchaseID, ConditionNote: resyncOlderConditionNote},
		{ID: resyncLatestPurchaseID, ConditionNote: resyncLatestConditionNote},
	})
	// 主键较小的候选写不通过结论：一旦服务选错就会命中 ErrInspectionNotPassed 而不是成功。
	seedResyncInspection(t, fixture, resyncOlderPurchaseID, "fail", "旧单瑕疵", "旧单配件")
	// 主键最大的候选写通过结论。
	seedResyncInspection(t, fixture, resyncLatestPurchaseID, inspectionResultPass, "边框一处磕碰", "原装充电器")
	// facts、_, err 分别是本次重同步写回的正文与失败原因。
	facts, _, err := fixture.service.ResyncItemFacts(context.Background(), 1, resyncListedCookieID, resyncListedItemID)
	if err != nil {
		t.Fatalf("ResyncItemFacts: %v", err)
	}
	if fixture.inspections.gotPurchaseID != resyncLatestPurchaseID {
		t.Fatalf("门禁必须复核主键最大的候选: got=%d", fixture.inspections.gotPurchaseID)
	}
	if !strings.Contains(facts, "成色："+resyncLatestConditionNote) || strings.Contains(facts, resyncOlderConditionNote) {
		t.Fatalf("正文必须来自主键最大的候选: %q", facts)
	}
}

// TestResyncItemFactsRejectsUnpassedInspection 验证最新验货结论不是通过时原样返回门禁哨兵，且不写入知识库。
func TestResyncItemFactsRejectsUnpassedInspection(t *testing.T) {
	// fixture 是带单笔候选采购单的夹具。
	fixture := newResyncFixture(t, []ListedPurchase{{ID: resyncLatestPurchaseID, ConditionNote: resyncLatestConditionNote}})
	// 最新结论写为不通过。
	seedResyncInspection(t, fixture, resyncLatestPurchaseID, "fail", "边框一处磕碰", "原装充电器")
	// _, _, err 保存本次重同步的失败原因；门禁哨兵必须原样上抛，由上层映射为 409。
	_, _, err := fixture.service.ResyncItemFacts(context.Background(), 1, resyncListedCookieID, resyncListedItemID)
	if !errors.Is(err, ErrInspectionNotPassed) {
		t.Fatalf("最新结论未通过必须返回 ErrInspectionNotPassed: %v", err)
	}
	if fixture.syncer.calls != 0 {
		t.Fatalf("门禁拒绝时不得写入知识库: calls=%d", fixture.syncer.calls)
	}
}

// TestResyncItemFactsRejectsMissingInspection 验证采购单名下没有任何验货记录时原样返回「尚无验货记录」哨兵。
func TestResyncItemFactsRejectsMissingInspection(t *testing.T) {
	// fixture 是带单笔候选但没有任何验货记录的夹具。
	fixture := newResyncFixture(t, []ListedPurchase{{ID: resyncLatestPurchaseID, ConditionNote: resyncLatestConditionNote}})
	// _, _, err 保存本次重同步的失败原因；内存验货仓储在无记录时返回 ErrInspectionNotFound。
	_, _, err := fixture.service.ResyncItemFacts(context.Background(), 1, resyncListedCookieID, resyncListedItemID)
	if !errors.Is(err, ErrInspectionNotFound) {
		t.Fatalf("无验货记录必须返回 ErrInspectionNotFound: %v", err)
	}
	if fixture.syncer.calls != 0 {
		t.Fatalf("无验货记录时不得写入知识库: calls=%d", fixture.syncer.calls)
	}
}

// TestResyncItemFactsPropagatesDraftNotFound 验证上架商品没有已上架草稿时原样返回草稿不存在哨兵。
func TestResyncItemFactsPropagatesDraftNotFound(t *testing.T) {
	// fixture 是带单笔候选采购单的夹具。
	fixture := newResyncFixture(t, []ListedPurchase{{ID: resyncLatestPurchaseID, ConditionNote: resyncLatestConditionNote}})
	// 门禁放行，确保失败一定来自草稿反查而不是验货。
	seedResyncInspection(t, fixture, resyncLatestPurchaseID, inspectionResultPass, "边框一处磕碰", "原装充电器")
	fixture.drafts.err = ErrDraftNotFound
	// _, _, err 保存本次重同步的失败原因。
	_, _, err := fixture.service.ResyncItemFacts(context.Background(), 1, resyncListedCookieID, resyncListedItemID)
	if !errors.Is(err, ErrDraftNotFound) {
		t.Fatalf("没有已上架草稿必须返回 ErrDraftNotFound: %v", err)
	}
	if fixture.syncer.calls != 0 {
		t.Fatalf("草稿缺失时不得写入知识库: calls=%d", fixture.syncer.calls)
	}
}

// TestResyncItemFactsRejectsInvalidUser 验证用户主键非正或上架标识为空白时直接拒绝，且不触碰数据库与知识库。
func TestResyncItemFactsRejectsInvalidUser(t *testing.T) {
	// fixture 是带单笔候选采购单的夹具；候选存在才能证明拒绝来自输入校验而不是查不到数据。
	fixture := newResyncFixture(t, []ListedPurchase{{ID: resyncLatestPurchaseID, ConditionNote: resyncLatestConditionNote}})
	// cases 保存每个非法输入组合；userID 是发起者主键，cookieID 与 itemID 是上架定位标识。
	cases := []struct {
		// userID 是本次调用的发起者主键。
		userID int64
		// cookieID 是本次调用的上架账号标识。
		cookieID string
		// itemID 是本次调用的平台商品标识。
		itemID string
	}{
		{userID: 0, cookieID: resyncListedCookieID, itemID: resyncListedItemID},
		{userID: -1, cookieID: resyncListedCookieID, itemID: resyncListedItemID},
		{userID: 1, cookieID: "   ", itemID: resyncListedItemID},
		{userID: 1, cookieID: resyncListedCookieID, itemID: "   "},
	}
	// current 是当前遍历到的非法输入组合。
	for _, current := range cases {
		// _, _, err 保存本次重同步的失败原因。
		_, _, err := fixture.service.ResyncItemFacts(context.Background(), current.userID, current.cookieID, current.itemID)
		if !errors.Is(err, ErrKnowledgeResyncNoListedPurchase) {
			t.Fatalf("非法输入必须拒绝: %+v err=%v", current, err)
		}
	}
	if fixture.purchases.calls != 0 || fixture.syncer.calls != 0 {
		t.Fatalf("非法输入不得反查数据库或写入知识库: purchases=%d syncer=%d", fixture.purchases.calls, fixture.syncer.calls)
	}
}

// TestResyncItemFactsPropagatesSyncFailure 验证知识库系统区写入失败时错误原样上抛，且不返回正文与同步时间。
func TestResyncItemFactsPropagatesSyncFailure(t *testing.T) {
	// fixture 是带单笔候选采购单的夹具。
	fixture := newResyncFixture(t, []ListedPurchase{{ID: resyncLatestPurchaseID, ConditionNote: resyncLatestConditionNote}})
	// 门禁放行，确保失败一定来自知识库写入。
	seedResyncInspection(t, fixture, resyncLatestPurchaseID, inspectionResultPass, "边框一处磕碰", "原装充电器")
	// syncErr 是预设的知识库写入失败原因；它必须原样上抛而不是被包装成业务哨兵。
	syncErr := errors.New("知识库写入失败")
	fixture.syncer.err = syncErr
	// facts、syncedAt、err 分别是本次重同步的正文、同步时间与失败原因。
	facts, syncedAt, err := fixture.service.ResyncItemFacts(context.Background(), 1, resyncListedCookieID, resyncListedItemID)
	if !errors.Is(err, syncErr) {
		t.Fatalf("写入失败必须原样上抛: %v", err)
	}
	if facts != "" || syncedAt != 0 {
		t.Fatalf("写入失败时不得返回正文与同步时间: facts=%q syncedAt=%d", facts, syncedAt)
	}
}

// TestResyncItemFactsPropagatesFinderFailure 验证采购单反查失败时错误原样上抛，不得被伪装成「没有关联采购单」。
func TestResyncItemFactsPropagatesFinderFailure(t *testing.T) {
	// fixture 是带单笔候选采购单的夹具。
	fixture := newResyncFixture(t, []ListedPurchase{{ID: resyncLatestPurchaseID, ConditionNote: resyncLatestConditionNote}})
	// findErr 是预设的反查失败原因；数据库故障与「查不到」在调用方一侧必须可区分。
	findErr := errors.New("采购单反查失败")
	fixture.purchases.err = findErr
	// _, _, err 保存本次重同步的失败原因。
	_, _, err := fixture.service.ResyncItemFacts(context.Background(), 1, resyncListedCookieID, resyncListedItemID)
	if !errors.Is(err, findErr) || errors.Is(err, ErrKnowledgeResyncNoListedPurchase) {
		t.Fatalf("反查失败必须原样上抛: %v", err)
	}
}

// TestNewKnowledgeResyncServiceRejectsMissingPorts 验证任一必需端口缺失时构造函数拒绝，且未注入时钟时不影响构造。
func TestNewKnowledgeResyncServiceRejectsMissingPorts(t *testing.T) {
	// purchases、drafts、inspections、syncer 是一组可用的端口替身，用于逐个置空验证必需性。
	purchases := &resyncPurchaseFinderStub{}
	// drafts 是可用的已上架草稿反查端口替身。
	drafts := &resyncDraftFinderStub{draft: resyncListedDraft()}
	// inspections 是可用的验货服务；它提供唯一门禁口径，缺失时重同步不得半装配。
	inspections := mustInspectionService(t, newFakeInspectionRepository(), newFakePurchaseRepository())
	// syncer 是可用的知识库系统区写入端口替身。
	syncer := &fakeItemKnowledgeSyncer{}
	// service、err 保存缺少采购单反查端口时的构造结果与错误。
	service, err := NewKnowledgeResyncService(nil, drafts, inspections, syncer, nil)
	if err == nil || service != nil {
		t.Fatalf("缺少采购单反查端口必须拒绝构造: service=%v err=%v", service, err)
	}
	// service、err 保存缺少草稿反查端口时的构造结果与错误。
	service, err = NewKnowledgeResyncService(purchases, nil, inspections, syncer, nil)
	if err == nil || service != nil {
		t.Fatalf("缺少草稿反查端口必须拒绝构造: service=%v err=%v", service, err)
	}
	// service、err 保存缺少验货服务时的构造结果与错误。
	service, err = NewKnowledgeResyncService(purchases, drafts, nil, syncer, nil)
	if err == nil || service != nil {
		t.Fatalf("缺少验货服务必须拒绝构造: service=%v err=%v", service, err)
	}
	// service、err 保存缺少知识库写入端口时的构造结果与错误。
	service, err = NewKnowledgeResyncService(purchases, drafts, inspections, nil, nil)
	if err == nil || service != nil {
		t.Fatalf("缺少知识库写入端口必须拒绝构造: service=%v err=%v", service, err)
	}
	// service、err 保存端口齐全但未注入时钟时的构造结果与错误；时钟允许缺省，构造必须成功。
	service, err = NewKnowledgeResyncService(purchases, drafts, inspections, syncer, nil)
	if err != nil || service == nil {
		t.Fatalf("端口齐全时必须构造成功: service=%v err=%v", service, err)
	}
}
