package resale

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	itemapp "xianyu-go/internal/application/items"
)

// fakeItemKnowledgeSyncer 是可编程的知识库同步端口替身，用于验证白名单内容与失败语义。
type fakeItemKnowledgeSyncer struct {
	// mu 保护全部字段。
	mu sync.Mutex
	// err 非空时同步返回该错误，用于验证同步失败不影响发布成功。
	err error
	// calls 记录同步被调用的次数，用于证明发布成功路径恰好同步一次、失败路径零次。
	calls int
	// gotCookieID、gotItemID 记录最近一次收到的账号与商品标识，用于确认同步目标来自上架事实。
	gotCookieID, gotItemID string
	// gotFacts 记录最近一次收到的同步文本，用于断言白名单内容。
	gotFacts string
	// gotSyncedAtUnix 记录最近一次收到的同步时间，用于确认它来自服务时钟。
	gotSyncedAtUnix int64
}

// SyncItemFacts 记录收到的参数并按预设返回错误。
func (f *fakeItemKnowledgeSyncer) SyncItemFacts(_ context.Context, cookieID, itemID, facts string, syncedAtUnix int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.gotCookieID, f.gotItemID, f.gotFacts, f.gotSyncedAtUnix = cookieID, itemID, facts, syncedAtUnix
	return f.err
}

// flakyInspectionRepository 在放行若干次最新验货读取后开始报错，
// 用于验证「同步阶段查不到验货记录时跳过同步且不报错」。
type flakyInspectionRepository struct {
	// inner 是被包装的内存版验货仓储。
	inner *fakeInspectionRepository
	// mu 保护 latestCalls。
	mu sync.Mutex
	// latestCalls 记录 Latest 被调用的次数。
	latestCalls int
	// failLatestFrom 是从第几次 Latest 调用起返回「无验货记录」；0 表示永不失败。
	failLatestFrom int
}

// List 透传给被包装的仓储。
func (f *flakyInspectionRepository) List(ctx context.Context, userID, purchaseID int64) ([]Inspection, error) {
	return f.inner.List(ctx, userID, purchaseID)
}

// Create 透传给被包装的仓储。
func (f *flakyInspectionRepository) Create(ctx context.Context, inspection Inspection) (int64, error) {
	return f.inner.Create(ctx, inspection)
}

// Latest 在达到失败阈值后返回 ErrInspectionNotFound，否则透传给被包装的仓储。
func (f *flakyInspectionRepository) Latest(ctx context.Context, userID, purchaseID int64) (Inspection, error) {
	f.mu.Lock()
	f.latestCalls++
	// current 是本次调用在计数序列中的序号，从 1 开始。
	current := f.latestCalls
	// failFrom 是本替身当前生效的失败阈值快照。
	failFrom := f.failLatestFrom
	f.mu.Unlock()
	if failFrom > 0 && current >= failFrom {
		return Inspection{}, ErrInspectionNotFound
	}
	return f.inner.Latest(ctx, userID, purchaseID)
}

// knowledgeSyncFixture 汇总同步用例需要的依赖与已上架事实。
type knowledgeSyncFixture struct {
	// service 是被测草稿服务。
	service *DraftService
	// draftID 是夹具中已上架草稿的主键。
	draftID int64
	// nowUnix 是夹具可控的服务时钟。
	nowUnix *int64
}

// newKnowledgeSyncFixture 构造一条真实走过「生成草稿 → 发布上架」的夹具。
// t 是当前测试句柄；syncer 是待注入的同步端口；postageMode 与 postageCents 决定草稿邮费形态。
func newKnowledgeSyncFixture(t *testing.T, syncer ItemKnowledgeSyncer, postageMode string, postageCents int64) *knowledgeSyncFixture {
	t.Helper()
	// purchases、inspections、drafts 分别是内存版采购台账、验货与草稿仓储。
	purchases, inspections, drafts := newFakePurchaseRepository(), newFakeInspectionRepository(), newFakeDraftRepository()
	// purchaseID、createErr 保存夹具采购单主键与写入失败原因；成色写在采购单上，验货记录里没有成色。
	purchaseID, createErr := purchases.Create(context.Background(), Purchase{
		UserID: 1, Title: "二手显示器", Category: "数码", ConditionNote: "屏幕无划痕", Accessories: "原装线",
		BuyPriceCents: 10000, TargetProfitCents: 3000, FloorPriceCents: 12345, Status: "pending_inspect",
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
	publisher := &fakeDraftPublisher{result: DraftPublishResult{ItemID: "item-sync-1", ItemURL: "https://example.test/item/sync-1"}}
	// service、serviceErr 是草稿服务及其构造错误。
	service, serviceErr := NewDraftService(drafts, purchases, inspectionService, nil, publisher, nil, syncer)
	if serviceErr != nil {
		t.Fatalf("NewDraftService: %v", serviceErr)
	}
	// nowUnix 是夹具可控的服务时钟。
	nowUnix := int64(1700000000)
	// replaceNow 把服务时钟换成夹具固定值，让同步时间与草稿时间戳可断言；闭包捕获上方变量，测试改写它即可推进时间。
	service.now = func() int64 { return nowUnix }
	// ctx 是夹具构造阶段使用的上下文。
	ctx := context.Background()
	// input 是套用指定邮费形态后的草稿输入。
	input := validDraftInput()
	input.PostageMode, input.PostageCents = postageMode, postageCents
	// created、createErr 保存草稿生成结果与失败原因。
	created, createErr := service.CreateDraft(ctx, 1, purchaseID, input)
	if createErr != nil {
		t.Fatalf("CreateDraft: %v", createErr)
	}
	return &knowledgeSyncFixture{service: service, draftID: created.ID, nowUnix: &nowUnix}
}

// TestPublishDraftSyncsWhitelistedFactsOnly 验证同步内容严格落在白名单内，且不含任何经营数值。
func TestPublishDraftSyncsWhitelistedFactsOnly(t *testing.T) {
	// syncer 是记录同步内容的端口替身。
	syncer := &fakeItemKnowledgeSyncer{}
	// fixture 是走完发布收口的夹具。
	fixture := newKnowledgeSyncFixture(t, syncer, "fixed", 1200)
	// published、publishErr 保存发布结果与失败原因。
	published, publishErr := fixture.service.PublishDraft(context.Background(), 1, fixture.draftID)
	if publishErr != nil {
		t.Fatalf("PublishDraft: %v", publishErr)
	}
	if published.Status != draftStatusPublished {
		t.Fatalf("发布后草稿必须已上架: %+v", published)
	}
	if syncer.calls != 1 {
		t.Fatalf("发布成功必须恰好同步一次: calls=%d", syncer.calls)
	}
	if syncer.gotCookieID != "acc1" || syncer.gotItemID != "item-sync-1" {
		t.Fatalf("同步目标必须来自上架事实: cookie=%q item=%q", syncer.gotCookieID, syncer.gotItemID)
	}
	if syncer.gotSyncedAtUnix != *fixture.nowUnix {
		t.Fatalf("同步时间必须来自服务时钟: %d", syncer.gotSyncedAtUnix)
	}
	// facts 是同步写入知识库系统区的文本。
	facts := syncer.gotFacts
	// want 是当前逐项确认必须出现的白名单事实。
	for _, want := range []string{"验货结论：已通过", "成色：屏幕无划痕", "瑕疵：边框一处磕碰", "配件：原装充电器", "邮费：12.00 元", "发货地：浙江省杭州市西湖区"} {
		if !strings.Contains(facts, want) {
			t.Fatalf("同步内容缺少白名单事实 %q: %q", want, facts)
		}
	}
	// banned 是当前逐项确认绝对不能出现的经营数值与字段名；它们会经提示词泄漏给买家。
	for _, banned := range []string{"成本", "底价", "毛利", "买入价", "进价", "利润", "10000", "12345", "3000"} {
		if strings.Contains(facts, banned) {
			t.Fatalf("同步内容出现被禁止的经营数值 %q: %q", banned, facts)
		}
	}
}

// TestPublishDraftSucceedsWhenKnowledgeSyncFails 验证同步失败不改变发布成功结果，也不置不确定。
func TestPublishDraftSucceedsWhenKnowledgeSyncFails(t *testing.T) {
	// syncer 是恒定失败的同步端口。
	syncer := &fakeItemKnowledgeSyncer{err: errors.New("知识库写入失败")}
	// fixture 是走完发布收口的夹具。
	fixture := newKnowledgeSyncFixture(t, syncer, "free", 0)
	// published、publishErr 保存发布结果与失败原因；同步失败绝不能把成功改成失败。
	published, publishErr := fixture.service.PublishDraft(context.Background(), 1, fixture.draftID)
	if publishErr != nil {
		t.Fatalf("同步失败不得影响发布成功: %v", publishErr)
	}
	if errors.Is(publishErr, ErrDraftPublishUncertain) || published.Status != draftStatusPublished {
		t.Fatalf("同步失败不得置不确定或改变状态: %+v", published)
	}
	if syncer.calls != 1 {
		t.Fatalf("同步必须被尝试一次: calls=%d", syncer.calls)
	}
}

// TestPublishDraftSkipsSyncWithoutSyncer 验证未接入同步端口时发布照常成功。
func TestPublishDraftSkipsSyncWithoutSyncer(t *testing.T) {
	// fixture 是未注入同步端口的夹具。
	fixture := newKnowledgeSyncFixture(t, nil, "free", 0)
	// published、publishErr 保存发布结果与失败原因。
	published, publishErr := fixture.service.PublishDraft(context.Background(), 1, fixture.draftID)
	if publishErr != nil || published.Status != draftStatusPublished {
		t.Fatalf("未接入同步端口时发布必须成功: %+v err=%v", published, publishErr)
	}
}

// TestPublishDraftSkipsSyncWhenInspectionVanishes 验证同步阶段查不到验货记录时跳过同步且不报错。
func TestPublishDraftSkipsSyncWhenInspectionVanishes(t *testing.T) {
	// purchases、inspections、drafts 分别是内存版采购台账、验货与草稿仓储。
	purchases, inspections, drafts := newFakePurchaseRepository(), newFakeInspectionRepository(), newFakeDraftRepository()
	// purchaseID、createErr 保存夹具采购单主键与写入失败原因。
	purchaseID, createErr := purchases.Create(context.Background(), Purchase{
		UserID: 1, Title: "二手显示器", Category: "数码", ConditionNote: "屏幕无划痕", Status: "pending_inspect",
	})
	if createErr != nil {
		t.Fatalf("创建夹具采购单: %v", createErr)
	}
	// passErr 保存写入通过结论验货记录的失败原因；上架门禁要求最新结论为通过。
	if _, passErr := inspections.Create(context.Background(), Inspection{
		UserID: 1, PurchaseID: purchaseID, Result: inspectionResultPass, FlawNote: "边框一处磕碰", ImageIDs: []int64{1},
	}); passErr != nil {
		t.Fatalf("写入夹具验货记录: %v", passErr)
	}
	// flaky 是从第三次最新验货读取起返回「无记录」的包装仓储：
	// 第一次是草稿生成门禁，第二次是发布门禁，第三次才是发布成功后的同步阶段。
	flaky := &flakyInspectionRepository{inner: inspections, failLatestFrom: 3}
	// syncer 是记录同步内容的端口替身。
	syncer := &fakeItemKnowledgeSyncer{}
	// publisher 是返回固定商品标识的发布端口。
	publisher := &fakeDraftPublisher{result: DraftPublishResult{ItemID: "item-sync-2"}}
	// service、serviceErr 是草稿服务及其构造错误。
	service, serviceErr := NewDraftService(drafts, purchases, mustInspectionService(t, flaky, purchases), nil, publisher, nil, syncer)
	if serviceErr != nil {
		t.Fatalf("NewDraftService: %v", serviceErr)
	}
	// created、createErr 保存草稿生成结果与失败原因。
	created, createErr := service.CreateDraft(context.Background(), 1, purchaseID, validDraftInput())
	if createErr != nil {
		t.Fatalf("CreateDraft: %v", createErr)
	}
	// published、publishErr 保存发布结果与失败原因；同步阶段读不到验货记录不得报错。
	published, publishErr := service.PublishDraft(context.Background(), 1, created.ID)
	if publishErr != nil || published.Status != draftStatusPublished {
		t.Fatalf("同步阶段缺少验货记录不得影响发布: %+v err=%v", published, publishErr)
	}
	if syncer.calls != 0 {
		t.Fatalf("查不到验货记录时必须跳过同步: calls=%d", syncer.calls)
	}
}

// itemAISettingsRepositoryStub 是商品级 AI 配置应用端口的内存替身，用于验证两区隔离与删除条件。
type itemAISettingsRepositoryStub struct {
	// mu 保护全部字段。
	mu sync.Mutex
	// settings 是当前已落库的配置；零值表示没有记录。
	settings itemapp.ItemAISettings
	// hasRecord 表示是否存在独立记录。
	hasRecord bool
	// saved 是最近一次人工保存收到的配置。
	saved itemapp.ItemAISettings
	// upsertCalls、syncCalls、deleteCalls 分别记录三类写入的次数。
	upsertCalls, syncCalls, deleteCalls int
}

// AccountOwned 恒定返回账号归属成立。
func (s *itemAISettingsRepositoryStub) AccountOwned(context.Context, int64, string) (bool, error) {
	return true, nil
}

// ItemExists 恒定返回商品存在。
func (s *itemAISettingsRepositoryStub) ItemExists(context.Context, string, string) (bool, error) {
	return true, nil
}

// Get 返回当前配置；没有记录时返回继承语义与空系统区。
func (s *itemAISettingsRepositoryStub) Get(context.Context, string, string) (itemapp.ItemAISettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.hasRecord {
		return itemapp.ItemAISettings{Override: itemapp.ItemAIOverrideInherit}, nil
	}
	return s.settings, nil
}

// Upsert 记录人工保存内容并只落人工区与三态；系统区与同步时间保持原样，
// 与真实数据库仓储「人工保存永不覆盖系统区」的语义一致。
func (s *itemAISettingsRepositoryStub) Upsert(_ context.Context, settings itemapp.ItemAISettings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.upsertCalls++
	s.saved = settings
	s.settings.CookieID = settings.CookieID
	s.settings.ItemID = settings.ItemID
	s.settings.Override = settings.Override
	s.settings.Context = settings.Context
	s.settings.ContextManualLocked = settings.ContextManualLocked
	s.hasRecord = true
	return nil
}

// UpsertSyncedFacts 只写系统区与同步时间，人工区与三态覆盖保持原样。
func (s *itemAISettingsRepositoryStub) UpsertSyncedFacts(_ context.Context, _, _, syncedContext string, syncedAtUnix int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncCalls++
	s.settings.SyncedContext = syncedContext
	s.settings.SyncedAtUnix = syncedAtUnix
	s.hasRecord = true
	return nil
}

// Delete 记录删除动作并清空配置。
func (s *itemAISettingsRepositoryStub) Delete(context.Context, string, string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deleteCalls++
	s.settings = itemapp.ItemAISettings{}
	s.hasRecord = false
	return nil
}

// TestItemAISettingsSaveKeepsRecordWhenSyncedAreaNotEmpty 验证系统区非空时人工清空不会物理删除记录。
func TestItemAISettingsSaveKeepsRecordWhenSyncedAreaNotEmpty(t *testing.T) {
	// repository 是带系统区事实的内存替身。
	repository := &itemAISettingsRepositoryStub{
		hasRecord: true,
		settings: itemapp.ItemAISettings{
			CookieID: "acc1", ItemID: "item-1", Override: itemapp.ItemAIOverrideInherit,
			SyncedContext: "验货结论：已通过", SyncedAtUnix: 1700000000,
		},
	}
	// service、serviceErr 是商品级 AI 配置应用服务及其构造错误。
	service, serviceErr := itemapp.NewItemAISettingsService(repository)
	if serviceErr != nil {
		t.Fatalf("NewItemAISettingsService: %v", serviceErr)
	}
	// saveErr 保存人工把配置改回「继承 + 空人工区」时的错误。
	saveErr := service.Save(context.Background(), 1, itemapp.ItemAISettings{
		CookieID: "acc1", ItemID: "item-1", Override: itemapp.ItemAIOverrideInherit, Context: "",
	})
	if saveErr != nil {
		t.Fatalf("Save: %v", saveErr)
	}
	if repository.deleteCalls != 0 || repository.upsertCalls != 1 {
		t.Fatalf("系统区非空时不得物理删除: delete=%d upsert=%d", repository.deleteCalls, repository.upsertCalls)
	}
	if repository.saved.SyncedContext != "" || repository.saved.SyncedAtUnix != 0 {
		t.Fatalf("人工保存不得携带系统区内容: %+v", repository.saved)
	}
	if repository.settings.SyncedContext != "验货结论：已通过" {
		t.Fatalf("人工保存不得覆盖系统区: %+v", repository.settings)
	}
}

// TestItemAISettingsSaveDeletesOnlyWhenBothAreasEmpty 验证两区都空且为继承时才物理删除。
func TestItemAISettingsSaveDeletesOnlyWhenBothAreasEmpty(t *testing.T) {
	// repository 是没有任何系统区事实的内存替身。
	repository := &itemAISettingsRepositoryStub{
		hasRecord: true,
		settings:  itemapp.ItemAISettings{CookieID: "acc1", ItemID: "item-1", Override: itemapp.ItemAIOverrideInherit},
	}
	// service、serviceErr 是商品级 AI 配置应用服务及其构造错误。
	service, serviceErr := itemapp.NewItemAISettingsService(repository)
	if serviceErr != nil {
		t.Fatalf("NewItemAISettingsService: %v", serviceErr)
	}
	// saveErr 保存人工把配置改回默认时的错误。
	saveErr := service.Save(context.Background(), 1, itemapp.ItemAISettings{
		CookieID: "acc1", ItemID: "item-1", Override: itemapp.ItemAIOverrideInherit, Context: "",
	})
	if saveErr != nil {
		t.Fatalf("Save: %v", saveErr)
	}
	if repository.deleteCalls != 1 || repository.upsertCalls != 0 {
		t.Fatalf("两区都空必须物理删除: delete=%d upsert=%d", repository.deleteCalls, repository.upsertCalls)
	}
}

// TestItemAISettingsManualSaveLocksContextAndSystemSyncKeepsIt 验证人工接管标记只升不降，
// 且系统同步不写人工区。
func TestItemAISettingsManualSaveLocksContextAndSystemSyncKeepsIt(t *testing.T) {
	// repository 是空的内存替身。
	repository := &itemAISettingsRepositoryStub{}
	// service、serviceErr 是商品级 AI 配置应用服务及其构造错误。
	service, serviceErr := itemapp.NewItemAISettingsService(repository)
	if serviceErr != nil {
		t.Fatalf("NewItemAISettingsService: %v", serviceErr)
	}
	// saveErr 保存人工首次保存非空资料的错误。
	saveErr := service.Save(context.Background(), 1, itemapp.ItemAISettings{
		CookieID: "acc1", ItemID: "item-1", Override: itemapp.ItemAIOverrideEnabled, Context: "人工资料",
	})
	if saveErr != nil {
		t.Fatalf("Save: %v", saveErr)
	}
	if !repository.saved.ContextManualLocked {
		t.Fatalf("人工保存非空资料必须置接管标记: %+v", repository.saved)
	}
	// syncErr 保存随后写入系统区的错误。
	if syncErr := repository.UpsertSyncedFacts(context.Background(), "acc1", "item-1", "系统事实", 1700000001); syncErr != nil {
		t.Fatalf("UpsertSyncedFacts: %v", syncErr)
	}
	if repository.settings.Context != "人工资料" || !repository.settings.ContextManualLocked ||
		repository.settings.Override != itemapp.ItemAIOverrideEnabled {
		t.Fatalf("系统同步不得触碰人工区与三态: %+v", repository.settings)
	}
	if repository.settings.SyncedContext != "系统事实" {
		t.Fatalf("系统区必须被写入: %+v", repository.settings)
	}
	// clearErr 保存人工清空资料但保留继承时的错误；接管标记必须保持为真。
	clearErr := service.Save(context.Background(), 1, itemapp.ItemAISettings{
		CookieID: "acc1", ItemID: "item-1", Override: itemapp.ItemAIOverrideInherit, Context: "",
	})
	if clearErr != nil {
		t.Fatalf("Save: %v", clearErr)
	}
	if !repository.saved.ContextManualLocked {
		t.Fatalf("接管标记只升不降: %+v", repository.saved)
	}
}
