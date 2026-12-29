package resale

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
)

// 老商品接入用例的固定输入：全部使用确定性常量，保证断言不依赖真实时间与真实平台。
const (
	// adoptFixtureUserID 是发起接入的用户标识；采购单按用户归属。
	adoptFixtureUserID = int64(1)
	// adoptFixtureOtherUserID 是另一个用户标识，用于验证查重端口按用户过滤。
	adoptFixtureOtherUserID = int64(2)
	// adoptFixtureCookieID 是接入用例商品归属的账号标识，同时是去空白后的权威值。
	adoptFixtureCookieID = "acc-adopt"
	// adoptFixtureItemID 是接入用例的平台商品标识，同时是去空白后的权威值。
	adoptFixtureItemID = "item-adopt"
	// adoptFixtureNowUnix 是接入用例注入的固定时钟读数（Unix 秒）；上架时间断言以它为唯一基准。
	adoptFixtureNowUnix = int64(1_760_000_000)
	// adoptFixtureFactTitle 是预置的本地在售商品标题原文，刻意带首尾空白以验证预填会去除空白。
	adoptFixtureFactTitle = "  二手微单相机  "
	// adoptFixtureFactCategory 是预置的本地在售商品类目原文（平台类目标识而非类目名称），刻意带首尾空白。
	adoptFixtureFactCategory = "  cat-2048  "
	// adoptFixtureExplicitTitle 是调用方显式给出的采购单标题，用于验证它优先于本地商品标题。
	adoptFixtureExplicitTitle = "  人工改写的标题  "
	// adoptFixtureExplicitCategory 是调用方显式给出的类目文本，用于验证它优先于本地商品类目。
	adoptFixtureExplicitCategory = "  人工改写的类目  "
	// adoptFixtureExplicitFloorCents 是调用方显式指定的冻结底价，单位为分；它必须原样落库。
	adoptFixtureExplicitFloorCents = int64(12345)
	// adoptPlatformFeeBps 是接入夹具预置的平台服务费率，单位为万分比。
	adoptPlatformFeeBps = 500
	// adoptReturnLossBps 是接入夹具预置的退货损耗率，单位为万分比。
	adoptReturnLossBps = 300
	// adoptDefaultSellShippingCents 是接入夹具预置的默认卖出运费，单位为分。
	adoptDefaultSellShippingCents = int64(800)
	// adoptDefaultTargetProfitCents 是接入夹具预置的默认目标毛利，单位为分。
	adoptDefaultTargetProfitCents = int64(2000)
	// adoptBuyPriceCents 是接入用例的买入价，单位为分。
	adoptBuyPriceCents = int64(9900)
	// adoptBuyShippingCents 是接入用例的买入运费，单位为分。
	adoptBuyShippingCents = int64(123)
	// adoptSellShippingCents 是接入用例显式给出的卖出运费，单位为分。
	adoptSellShippingCents = int64(457)
	// adoptTargetProfitCents 是接入用例显式给出的目标毛利，单位为分。
	adoptTargetProfitCents = int64(89)
	// adoptDerivedFloorCents 是显式给出运费与毛利时按底价公式解出的最低售价（向上取整），单位为分；
	// 固定成本 10569 分除以 0.92 得到 11488.04…，向下取整会得到 11488，因此该值能证明上取整确实生效。
	adoptDerivedFloorCents = int64(11489)
	// adoptDefaultDerivedFloorCents 是运费与毛利留零、沿用成本参数默认值时解出的最低售价（向上取整），单位为分；
	// 固定成本 12823 分除以 0.92 得到 13938.04…，同样除不尽。
	adoptDefaultDerivedFloorCents = int64(13939)
)

// adoptPurchaseRepository 在既有内存采购台账仓储之上补齐接入必需的两个窄端口。
// 被嵌入的仓储只实现 PurchaseRepository，缺端口时接入必须拒绝；本类型只增加端口与端口侧可观测状态，
// 采购单的写入与计数仍然完全复用既有替身，因此零写入断言与其它台账用例共用同一套计数字段。
type adoptPurchaseRepository struct {
	// fakePurchaseRepository 提供采购台账持久化端口的五个方法，并持有 createCalls 等写入计数。
	*fakePurchaseRepository
	// portMu 保护本结构新增的全部端口状态；它与被嵌入仓储自己的互斥锁互不嵌套，两把锁从不同时持有。
	portMu sync.Mutex
	// candidates 按「用户 + 上架账号 + 商品标识」预置查重命中的候选采购单；缺键表示该用户没有接入过。
	candidates map[string][]ListedPurchase
	// facts 按「上架账号 + 商品标识」预置本地在售商品事实；缺键即视为商品不存在或已软删。
	facts map[string]ListedItemFact
	// findErr、factErr 非空时分别模拟查重端口与商品事实端口的读取故障。
	findErr, factErr error
	// findCalls、factCalls 分别记录查重端口与商品事实端口被调用的次数，用于验证门禁顺序与零端口调用。
	findCalls, factCalls int
	// gotFindUserID 记录最近一次查重收到的用户标识，用于确认查重带 user 过滤。
	gotFindUserID int64
	// gotFindCookieID、gotFindItemID 记录最近一次查重收到的账号与商品标识，用于确认去空白后的传参。
	gotFindCookieID, gotFindItemID string
	// gotFactCookieID、gotFactItemID 记录最近一次商品事实读取收到的账号与商品标识。
	gotFactCookieID, gotFactItemID string
}

// newAdoptPurchaseRepository 创建补齐两个窄端口的内存采购台账仓储。
// 返回值同时满足采购台账持久化端口、查重端口与商品事实端口，可直接交给 NewService。
func newAdoptPurchaseRepository() *adoptPurchaseRepository {
	return &adoptPurchaseRepository{
		fakePurchaseRepository: newFakePurchaseRepository(),
		candidates:             map[string][]ListedPurchase{},
		facts:                  map[string]ListedItemFact{},
	}
}

// FindByListedItem 按「用户 + 上架账号 + 商品标识」返回预置的候选采购单。
// ctx 是调用方上下文，本替身不发起任何平台或数据库请求，因此刻意不使用它；
// userID、cookieID、itemID 是接入用例的定位条件；返回值是候选采购单与失败原因。
func (f *adoptPurchaseRepository) FindByListedItem(_ context.Context, userID int64, cookieID, itemID string) ([]ListedPurchase, error) {
	f.portMu.Lock()
	defer f.portMu.Unlock()
	f.findCalls++
	f.gotFindUserID, f.gotFindCookieID, f.gotFindItemID = userID, cookieID, itemID
	if f.findErr != nil {
		return nil, f.findErr
	}
	// candidates 是按三元定位条件命中的预置候选；缺键返回空切片，让「没有候选」与「查询失败」在调用方一侧保持可区分。
	candidates := f.candidates[adoptCandidateKey(userID, cookieID, itemID)]
	if candidates == nil {
		return []ListedPurchase{}, nil
	}
	return candidates, nil
}

// GetListedItemFact 按「上架账号 + 商品标识」返回预置的本地在售商品事实。
// ctx 是调用方上下文，本替身不发起任何平台或数据库请求，因此刻意不使用它；
// cookieID、itemID 是定位条件；返回值是窄商品事实与失败原因，缺键时按「不存在或已软删」返回哨兵。
func (f *adoptPurchaseRepository) GetListedItemFact(_ context.Context, cookieID, itemID string) (ListedItemFact, error) {
	f.portMu.Lock()
	defer f.portMu.Unlock()
	f.factCalls++
	f.gotFactCookieID, f.gotFactItemID = cookieID, itemID
	if f.factErr != nil {
		return ListedItemFact{}, f.factErr
	}
	// fact、ok 是按连接键命中的本地在售商品事实及其是否存在。
	fact, ok := f.facts[floorKey(cookieID, itemID)]
	if !ok {
		return ListedItemFact{}, ErrListedItemNotFound
	}
	return fact, nil
}

// adoptCandidateKey 拼出「用户 + 上架账号 + 商品标识」的内存键，与查重端口的三元定位条件一一对应。
// userID 是采购单归属用户；cookieID、itemID 是去空白后的上架账号与平台商品标识；返回值只用于内存查表。
func adoptCandidateKey(userID int64, cookieID, itemID string) string {
	return fmt.Sprintf("%d\x00%s\x00%s", userID, cookieID, itemID)
}

// adoptFinderOnlyRepository 只实现查重端口、刻意不实现商品事实端口，用于验证端口断言的另一半。
type adoptFinderOnlyRepository struct {
	// fakePurchaseRepository 提供采购台账持久化端口的五个方法，并持有写入计数。
	*fakePurchaseRepository
}

// FindByListedItem 恒返回空候选，让接入在查重通过后必然卡在缺失的商品事实端口上。
// ctx、userID、cookieID、itemID 都不参与判定，本替身只用于证明端口断言缺一不可。
func (f *adoptFinderOnlyRepository) FindByListedItem(_ context.Context, _ int64, _, _ string) ([]ListedPurchase, error) {
	return []ListedPurchase{}, nil
}

// adoptCatalogOnlyRepository 只实现商品事实端口、刻意不实现查重端口，用于验证端口断言的另一半。
type adoptCatalogOnlyRepository struct {
	// fakePurchaseRepository 提供采购台账持久化端口的五个方法，并持有写入计数。
	*fakePurchaseRepository
}

// GetListedItemFact 恒返回一条可接入的本地在售商品事实，让接入在商品事实通过后必然卡在缺失的查重端口上。
// ctx、cookieID、itemID 都不参与判定，本替身只用于证明端口断言缺一不可。
func (f *adoptCatalogOnlyRepository) GetListedItemFact(_ context.Context, _, _ string) (ListedItemFact, error) {
	return ListedItemFact{Title: adoptFixtureFactTitle, Category: adoptFixtureFactCategory}, nil
}

// adoptFixture 聚合老商品接入用例所需的内存依赖。
type adoptFixture struct {
	// service 是被测采购台账服务；它的时钟已替换为确定性读数。
	service *Service
	// repo 是补齐了两个窄端口的内存采购台账仓储。
	repo *adoptPurchaseRepository
	// costs 是内存成本参数仓储。
	costs *fakeCostSettingsRepository
}

// newAdoptFixture 构造接入夹具：预置用户成本参数与一条正常的本地在售商品事实。
// t 是当前测试句柄；返回值里的服务时钟已固定为 adoptFixtureNowUnix，上架时间因此可断言。
func newAdoptFixture(t *testing.T) adoptFixture {
	t.Helper()
	// repo 是本次用例独占的接入专用采购台账仓储。
	repo := newAdoptPurchaseRepository()
	repo.facts[floorKey(adoptFixtureCookieID, adoptFixtureItemID)] = ListedItemFact{
		Title: adoptFixtureFactTitle, Category: adoptFixtureFactCategory,
	}
	// costs 是本次用例独占的内存成本参数仓储。
	costs := newFakeCostSettingsRepository()
	costs.settings[adoptFixtureUserID] = CostSettings{
		UserID:                   adoptFixtureUserID,
		PlatformFeeBps:           adoptPlatformFeeBps,
		ReturnLossBps:            adoptReturnLossBps,
		DefaultSellShippingCents: adoptDefaultSellShippingCents,
		DefaultTargetProfitCents: adoptDefaultTargetProfitCents,
	}
	// service、serviceErr 是 NewService 的返回结果与失败原因。
	service, serviceErr := NewService(repo, costs)
	if serviceErr != nil {
		t.Fatalf("NewService: %v", serviceErr)
	}
	// now 固定为 adoptFixtureNowUnix，让上架时间、创建时间与更新时间共用同一个可断言基准。
	service.now = func() int64 { return adoptFixtureNowUnix }
	return adoptFixture{service: service, repo: repo, costs: costs}
}

// newAdoptServiceWithoutPorts 构造一个采购台账仓储上没有装配任何接入窄端口的服务。
// t 是当前测试句柄；返回值依次是服务与它持有的裸内存采购台账仓储，后者用于零写入断言。
func newAdoptServiceWithoutPorts(t *testing.T) (*Service, *fakePurchaseRepository) {
	t.Helper()
	// purchases 是本次用例独占的裸内存采购台账仓储；它刻意不实现查重端口与商品事实端口。
	purchases := newFakePurchaseRepository()
	// costs 是本次用例独占的内存成本参数仓储。
	costs := newFakeCostSettingsRepository()
	// service、serviceErr 是 NewService 的返回结果与失败原因。
	service, serviceErr := NewService(purchases, costs)
	if serviceErr != nil {
		t.Fatalf("NewService: %v", serviceErr)
	}
	// now 固定为 adoptFixtureNowUnix，保证门禁顺序用例不受系统时钟影响。
	service.now = func() int64 { return adoptFixtureNowUnix }
	return service, purchases
}

// newAdoptServiceWithFinderOnly 构造一个只装配了查重端口、缺商品事实端口的服务。
// t 是当前测试句柄；返回值依次是服务与它持有的裸内存采购台账仓储，后者用于零写入断言。
func newAdoptServiceWithFinderOnly(t *testing.T) (*Service, *fakePurchaseRepository) {
	t.Helper()
	// repo 是只实现查重端口的采购台账仓储。
	repo := &adoptFinderOnlyRepository{fakePurchaseRepository: newFakePurchaseRepository()}
	// costs 是本次用例独占的内存成本参数仓储。
	costs := newFakeCostSettingsRepository()
	// service、serviceErr 是 NewService 的返回结果与失败原因。
	service, serviceErr := NewService(repo, costs)
	if serviceErr != nil {
		t.Fatalf("NewService: %v", serviceErr)
	}
	// now 固定为 adoptFixtureNowUnix，保证端口断言用例不受系统时钟影响。
	service.now = func() int64 { return adoptFixtureNowUnix }
	return service, repo.fakePurchaseRepository
}

// newAdoptServiceWithCatalogOnly 构造一个只装配了商品事实端口、缺查重端口的服务。
// t 是当前测试句柄；返回值依次是服务与它持有的裸内存采购台账仓储，后者用于零写入断言。
func newAdoptServiceWithCatalogOnly(t *testing.T) (*Service, *fakePurchaseRepository) {
	t.Helper()
	// repo 是只实现商品事实端口的采购台账仓储。
	repo := &adoptCatalogOnlyRepository{fakePurchaseRepository: newFakePurchaseRepository()}
	// costs 是本次用例独占的内存成本参数仓储。
	costs := newFakeCostSettingsRepository()
	// service、serviceErr 是 NewService 的返回结果与失败原因。
	service, serviceErr := NewService(repo, costs)
	if serviceErr != nil {
		t.Fatalf("NewService: %v", serviceErr)
	}
	// now 固定为 adoptFixtureNowUnix，保证端口断言用例不受系统时钟影响。
	service.now = func() int64 { return adoptFixtureNowUnix }
	return service, repo.fakePurchaseRepository
}

// adoptInput 返回一份可通过全部门禁的接入入参；各用例在此基础上做最小改写。
// 返回值的发货门禁二次确认已开启，账号与商品标识均为去空白后的权威值，底价留零以走推导分支。
func adoptInput() AdoptListedItemInput {
	return AdoptListedItemInput{
		UserID:                  adoptFixtureUserID,
		CookieID:                adoptFixtureCookieID,
		ItemID:                  adoptFixtureItemID,
		ConditionNote:           "  成色九成新  ",
		Accessories:             "  原装电池一块  ",
		BuyPriceCents:           adoptBuyPriceCents,
		BuyShippingCents:        adoptBuyShippingCents,
		SellShippingCents:       adoptSellShippingCents,
		TargetProfitCents:       adoptTargetProfitCents,
		BoughtAtUnix:            adoptFixtureNowUnix - secondsPerDay,
		ConfirmPhysicalShipment: true,
	}
}

// lookupPurchase 在持有仓储互斥锁的前提下读取已落库的一行采购单。
// id 是采购单主键；返回值依次是该行采购单与它是否存在，供成功路径断言响应确实是回读结果。
func (f *adoptPurchaseRepository) lookupPurchase(id int64) (Purchase, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	// purchase、ok 是按主键命中的已落库采购单及其是否存在。
	purchase, ok := f.purchases[id]
	return purchase, ok
}

// assertAdoptZeroWrites 断言一次接入没有产生任何采购台账写入。
// t 是当前测试句柄；repo 是被测服务实际持有的内存采购台账仓储。
// 断言同时看写入调用计数与已落库行数：接入只允许一次 Create，任何拒绝分支两者都必须为零，
// 而接入绝不允许走全字段 Update（它会按成本公式重算并覆盖冻结底价）。
func assertAdoptZeroWrites(t *testing.T, repo *fakePurchaseRepository) {
	t.Helper()
	repo.mu.Lock()
	defer repo.mu.Unlock()
	if repo.createCalls != 0 || repo.updateCalls != 0 {
		t.Fatalf("拒绝分支必须零写入: createCalls=%d updateCalls=%d", repo.createCalls, repo.updateCalls)
	}
	if len(repo.purchases) != 0 {
		t.Fatalf("拒绝分支不得留下采购单行: %d", len(repo.purchases))
	}
}

// assertAdoptPortsUntouched 断言一次接入没有触达查重端口与商品事实端口。
// t 是当前测试句柄；repo 是补齐了两个窄端口的内存采购台账仓储。
func assertAdoptPortsUntouched(t *testing.T, repo *adoptPurchaseRepository) {
	t.Helper()
	repo.portMu.Lock()
	defer repo.portMu.Unlock()
	if repo.findCalls != 0 || repo.factCalls != 0 {
		t.Fatalf("门禁拒绝时不得触达任何端口: findCalls=%d factCalls=%d", repo.findCalls, repo.factCalls)
	}
}

// TestAdoptListedItemCreatesListedPurchase 验证正常接入建单：状态直接写已上架、上架时间等于注入时钟读数、
// 来源候选与原商品标识留零值与空串，并如实返回门禁变更标志与中文声明。
func TestAdoptListedItemCreatesListedPurchase(t *testing.T) {
	// f 是夹具，ctx 是测试上下文。
	f, ctx := newAdoptFixture(t), context.Background()
	// result、err 是接入结果与失败原因。
	result, err := f.service.AdoptListedItem(ctx, adoptInput())
	if err != nil {
		t.Fatalf("AdoptListedItem: %v", err)
	}
	// created 是回读后的采购单；响应里的每一列都必须是落库事实而不是构造值。
	created := result.Purchase
	if created.ID == 0 {
		t.Fatal("接入必须返回新采购单主键")
	}
	if created.Status != "listed" {
		t.Fatalf("接入必须直接写已上架状态: got %q", created.Status)
	}
	if created.ListedAtUnix != adoptFixtureNowUnix {
		t.Fatalf("上架时间必须等于注入时钟读数: got %d want %d", created.ListedAtUnix, adoptFixtureNowUnix)
	}
	if created.ListedAtUnix == 0 {
		t.Fatal("上架时间不得留零：压货提醒以它为唯一权威起点")
	}
	if created.CreatedAtUnix != adoptFixtureNowUnix || created.UpdatedAtUnix != adoptFixtureNowUnix {
		t.Fatalf("创建与更新时间必须与上架时间同源: created=%d updated=%d", created.CreatedAtUnix, created.UpdatedAtUnix)
	}
	if created.SourceItemID != "" || created.SourceURL != "" || created.CandidateID != 0 {
		t.Fatalf("接入没有筛选来源与上家商品事实，这三列必须留零值与空串: %+v", created)
	}
	if created.ExpectedPriceCents != 0 {
		t.Fatalf("接入不写预期售价: %d", created.ExpectedPriceCents)
	}
	if created.ListedCookieID != adoptFixtureCookieID || created.ListedItemID != adoptFixtureItemID {
		t.Fatalf("上架账号与商品标识必须来自入参: %+v", created)
	}
	if created.ConditionNote != "成色九成新" || created.Accessories != "原装电池一块" {
		t.Fatalf("成色备注与配件清单必须去除首尾空白后落库: %+v", created)
	}
	if created.BoughtAtUnix != adoptFixtureNowUnix-secondsPerDay {
		t.Fatalf("买入时间必须原样落库: %d", created.BoughtAtUnix)
	}
	if result.KnowledgeSyncAvailable || !result.SaleRegistrationAvailable || !result.ShipmentGateChanged {
		t.Fatalf("能力与门禁标志不符合接入事实: %+v", result)
	}
	if len(result.Notices) != 4 {
		t.Fatalf("必须返回四条中文声明: %+v", result.Notices)
	}
	// noticesText 是把全部声明拼成的文本，用于确认下架不自动变更与知识同步不可用这两条事实确实被声明。
	noticesText := strings.Join(result.Notices, "\n")
	if !strings.Contains(noticesText, "下架") || !strings.Contains(noticesText, "知识库同步不可用") {
		t.Fatalf("声明必须如实覆盖下架与知识同步事实: %q", noticesText)
	}
	// 成功路径在持锁前读取写入调用计数：这两个计数只在成功接入时为非零，断言锁外读不会与任何写入方竞争。
	if f.repo.createCalls != 1 || f.repo.updateCalls != 0 {
		t.Fatalf("接入只允许一次 Create 且绝不允许全字段 Update: createCalls=%d updateCalls=%d", f.repo.createCalls, f.repo.updateCalls)
	}
	if f.repo.findCalls != 1 || f.repo.factCalls != 1 {
		t.Fatalf("一次成功接入只查重一次、读商品事实一次: findCalls=%d factCalls=%d", f.repo.findCalls, f.repo.factCalls)
	}
	// stored、storedOK 是仓储里实际落库的那一行及其是否存在，用于确认响应确实是回读结果。
	stored, storedOK := f.repo.lookupPurchase(created.ID)
	if !storedOK {
		t.Fatalf("接入必须落库一行采购单: id=%d", created.ID)
	}
	if stored.ListedAtUnix != created.ListedAtUnix || stored.FloorPriceCents != created.FloorPriceCents || stored.Status != created.Status {
		t.Fatalf("响应必须是回读的落库事实: stored=%+v created=%+v", stored, created)
	}
}

// TestAdoptListedItemRejectsUnconfirmedShipmentGate 验证未确认发货门禁变更时最先拒绝，零端口调用、零写入。
func TestAdoptListedItemRejectsUnconfirmedShipmentGate(t *testing.T) {
	// f 是夹具，ctx 是测试上下文。
	f, ctx := newAdoptFixture(t), context.Background()
	// input 是关闭了发货门禁二次确认的接入入参。
	input := adoptInput()
	input.ConfirmPhysicalShipment = false
	// result、err 是接入结果与失败原因。
	result, err := f.service.AdoptListedItem(ctx, input)
	if !errors.Is(err, ErrPhysicalShipmentUnconfirmed) {
		t.Fatalf("未确认发货门禁必须拒绝: result=%+v err=%v", result, err)
	}
	if result.Purchase.ID != 0 {
		t.Fatalf("拒绝时不得返回采购单: %+v", result.Purchase)
	}
	assertAdoptPortsUntouched(t, f.repo)
	assertAdoptZeroWrites(t, f.repo.fakePurchaseRepository)
}

// TestAdoptListedItemRejectsUnconfirmedBeforePortAssertion 验证发货门禁二次确认先于端口断言：
// 即使采购台账仓储上没有装配接入窄端口，未确认时也必须返回发货门禁哨兵而不是端口缺失。
func TestAdoptListedItemRejectsUnconfirmedBeforePortAssertion(t *testing.T) {
	// service、purchases 是没有任何接入窄端口的服务与它持有的裸内存采购台账仓储。
	service, purchases := newAdoptServiceWithoutPorts(t)
	// input 是关闭了发货门禁二次确认的接入入参。
	input := adoptInput()
	input.ConfirmPhysicalShipment = false
	// result、err 是接入结果与失败原因。
	result, err := service.AdoptListedItem(context.Background(), input)
	if !errors.Is(err, ErrPhysicalShipmentUnconfirmed) {
		t.Fatalf("发货门禁必须最先校验: result=%+v err=%v", result, err)
	}
	assertAdoptZeroWrites(t, purchases)
}

// TestAdoptListedItemRejectsAlreadyAdopted 验证查重命中时拒绝、零写入，且命中后不再读取商品事实。
func TestAdoptListedItemRejectsAlreadyAdopted(t *testing.T) {
	// f 是夹具，ctx 是测试上下文。
	f, ctx := newAdoptFixture(t), context.Background()
	f.repo.candidates[adoptCandidateKey(adoptFixtureUserID, adoptFixtureCookieID, adoptFixtureItemID)] = []ListedPurchase{
		{ID: 42, ConditionNote: "台账里已存在的成色备注"},
	}
	// result、err 是接入结果与失败原因。
	result, err := f.service.AdoptListedItem(ctx, adoptInput())
	if !errors.Is(err, ErrListedItemAlreadyAdopted) {
		t.Fatalf("查重命中必须拒绝: result=%+v err=%v", result, err)
	}
	if result.Purchase.ID != 0 {
		t.Fatalf("拒绝时不得返回采购单: %+v", result.Purchase)
	}
	if f.repo.findCalls != 1 {
		t.Fatalf("查重端口必须恰好调用一次: %d", f.repo.findCalls)
	}
	if f.repo.factCalls != 0 {
		t.Fatalf("查重命中后不得再读商品事实: %d", f.repo.factCalls)
	}
	assertAdoptZeroWrites(t, f.repo.fakePurchaseRepository)
}

// TestAdoptListedItemIgnoresOtherUsersCandidates 验证查重端口按用户过滤：他人名下的接入记录不得阻塞本用户接入。
func TestAdoptListedItemIgnoresOtherUsersCandidates(t *testing.T) {
	// f 是夹具，ctx 是测试上下文。
	f, ctx := newAdoptFixture(t), context.Background()
	f.repo.candidates[adoptCandidateKey(adoptFixtureOtherUserID, adoptFixtureCookieID, adoptFixtureItemID)] = []ListedPurchase{
		{ID: 7, ConditionNote: "他人名下的成色备注"},
	}
	// result、err 是接入结果与失败原因。
	result, err := f.service.AdoptListedItem(ctx, adoptInput())
	if err != nil {
		t.Fatalf("他人名下候选不得阻塞本用户接入: %v", err)
	}
	if result.Purchase.Status != "listed" {
		t.Fatalf("接入必须成功建单: %+v", result.Purchase)
	}
	if f.repo.gotFindUserID != adoptFixtureUserID {
		t.Fatalf("查重必须带用户过滤: %d", f.repo.gotFindUserID)
	}
}

// TestAdoptListedItemRejectsMissingListedItem 验证商品不存在或已软删时拒绝且零写入，
// 并验证端口包装后的不存在错误同样收敛到同一个哨兵。
func TestAdoptListedItemRejectsMissingListedItem(t *testing.T) {
	// cases 是「缺键、端口直接返回哨兵、端口返回包装后的哨兵」三种不存在形态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// prepare 是对夹具商品事实端口的准备动作。
		prepare func(*adoptPurchaseRepository)
	}{
		{
			name: "缺键视为不存在",
			// prepare 删除预置事实，让端口按「不存在或已软删」返回哨兵。
			prepare: func(repo *adoptPurchaseRepository) {
				delete(repo.facts, floorKey(adoptFixtureCookieID, adoptFixtureItemID))
			},
		},
		{
			name: "端口直接返回哨兵",
			// prepare 让端口直接返回不存在哨兵。
			prepare: func(repo *adoptPurchaseRepository) { repo.factErr = ErrListedItemNotFound },
		},
		{
			name: "端口返回包装哨兵",
			// prepare 让端口返回被包装过的不存在哨兵，验证接入按错误链收敛而不是按字面比较。
			prepare: func(repo *adoptPurchaseRepository) {
				repo.factErr = fmt.Errorf("读取本地商品失败: %w", ErrListedItemNotFound)
			},
		},
	}
	// testCase 是当前遍历的不存在形态。
	for _, testCase := range cases {
		// testCase 是当前子测试独占的用例副本。
		testCase := testCase
		// 子测试闭包独占一个夹具，避免不同形态共享写库状态。
		t.Run(testCase.name, func(t *testing.T) {
			// f 是本子测试独占的夹具。
			f := newAdoptFixture(t)
			testCase.prepare(f.repo)
			// result、err 是接入结果与失败原因。
			result, err := f.service.AdoptListedItem(context.Background(), adoptInput())
			if !errors.Is(err, ErrListedItemNotFound) {
				t.Fatalf("商品不存在必须拒绝: result=%+v err=%v", result, err)
			}
			assertAdoptZeroWrites(t, f.repo.fakePurchaseRepository)
		})
	}
}

// TestAdoptListedItemRejectsMultiSpecItem 验证多规格商品被拒绝且零写入。
func TestAdoptListedItemRejectsMultiSpecItem(t *testing.T) {
	// f 是夹具，ctx 是测试上下文。
	f, ctx := newAdoptFixture(t), context.Background()
	f.repo.facts[floorKey(adoptFixtureCookieID, adoptFixtureItemID)] = ListedItemFact{
		Title: adoptFixtureFactTitle, Category: adoptFixtureFactCategory, IsMultiSpec: true,
	}
	// result、err 是接入结果与失败原因。
	result, err := f.service.AdoptListedItem(ctx, adoptInput())
	if !errors.Is(err, ErrListedItemMultiSpec) {
		t.Fatalf("多规格商品必须拒绝: result=%+v err=%v", result, err)
	}
	if result.Purchase.ID != 0 {
		t.Fatalf("拒绝时不得返回采购单: %+v", result.Purchase)
	}
	assertAdoptZeroWrites(t, f.repo.fakePurchaseRepository)
}

// TestAdoptListedItemPropagatesFinderFailure 验证查重端口失败时原样上抛，不得伪装成「没有接入过」。
func TestAdoptListedItemPropagatesFinderFailure(t *testing.T) {
	// f 是夹具。
	f := newAdoptFixture(t)
	// findErr 是模拟的查重读取故障。
	findErr := errors.New("模拟查重读取失败")
	f.repo.findErr = findErr
	// result、err 是接入结果与失败原因。
	result, err := f.service.AdoptListedItem(context.Background(), adoptInput())
	if !errors.Is(err, findErr) {
		t.Fatalf("查重失败必须原样上抛: result=%+v err=%v", result, err)
	}
	if f.repo.factCalls != 0 {
		t.Fatalf("查重失败后不得再读商品事实: %d", f.repo.factCalls)
	}
	assertAdoptZeroWrites(t, f.repo.fakePurchaseRepository)
}

// TestAdoptListedItemPropagatesFactReadFailure 验证商品事实端口的其他失败原样上抛，不得收敛成商品不存在。
func TestAdoptListedItemPropagatesFactReadFailure(t *testing.T) {
	// f 是夹具。
	f := newAdoptFixture(t)
	// readErr 是模拟的商品事实读取故障；它与不存在哨兵语义不同，必须原样上抛。
	readErr := errors.New("模拟本地商品读取失败")
	f.repo.factErr = readErr
	// result、err 是接入结果与失败原因。
	result, err := f.service.AdoptListedItem(context.Background(), adoptInput())
	if !errors.Is(err, readErr) || errors.Is(err, ErrListedItemNotFound) {
		t.Fatalf("读取故障必须原样上抛: result=%+v err=%v", result, err)
	}
	assertAdoptZeroWrites(t, f.repo.fakePurchaseRepository)
}

// TestAdoptListedItemPrefillsTitleAndCategory 验证标题与类目缺省时由本地商品事实预填，显式给出时以入参为准。
func TestAdoptListedItemPrefillsTitleAndCategory(t *testing.T) {
	// cases 是「缺省预填、显式优先」两种文本来源形态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// title、category 是调用方给出的标题与类目文本。
		title, category string
		// wantTitle、wantCategory 是落库后应看到的标题与类目文本。
		wantTitle, wantCategory string
	}{
		{
			name: "缺省时由本地商品事实预填", title: "   ", category: "  ",
			wantTitle: "二手微单相机", wantCategory: "cat-2048",
		},
		{
			name: "显式文本优先于本地商品事实", title: adoptFixtureExplicitTitle, category: adoptFixtureExplicitCategory,
			wantTitle: "人工改写的标题", wantCategory: "人工改写的类目",
		},
	}
	// testCase 是当前遍历的文本来源形态。
	for _, testCase := range cases {
		// testCase 是当前子测试独占的用例副本。
		testCase := testCase
		// 子测试闭包独占一个夹具，避免不同形态共享写库状态。
		t.Run(testCase.name, func(t *testing.T) {
			// f 是本子测试独占的夹具。
			f := newAdoptFixture(t)
			// input 是套用当前文本来源的接入入参。
			input := adoptInput()
			input.Title, input.Category = testCase.title, testCase.category
			// result、err 是接入结果与失败原因。
			result, err := f.service.AdoptListedItem(context.Background(), input)
			if err != nil {
				t.Fatalf("AdoptListedItem: %v", err)
			}
			if result.Purchase.Title != testCase.wantTitle || result.Purchase.Category != testCase.wantCategory {
				t.Fatalf("标题与类目来源不符: got title=%q category=%q want title=%q category=%q",
					result.Purchase.Title, result.Purchase.Category, testCase.wantTitle, testCase.wantCategory)
			}
		})
	}
}

// TestAdoptListedItemKeepsExplicitFloorPrice 验证人工显式指定的冻结底价原样落库、不被成本公式覆盖，
// 且该路径不读取成本参数。
func TestAdoptListedItemKeepsExplicitFloorPrice(t *testing.T) {
	// f 是夹具，ctx 是测试上下文。
	f, ctx := newAdoptFixture(t), context.Background()
	// 成本参数读取被替换为故障：显式底价路径若仍读成本参数就必然失败，因此本用例同时证明它没有走推导分支。
	f.costs.getErr = errCostSettingsReadFailed
	// input 是带人工底价的接入入参。
	input := adoptInput()
	input.FloorPriceCents = adoptFixtureExplicitFloorCents
	// result、err 是接入结果与失败原因。
	result, err := f.service.AdoptListedItem(ctx, input)
	if err != nil {
		t.Fatalf("显式底价不得触发成本参数读取: %v", err)
	}
	if result.Purchase.FloorPriceCents != adoptFixtureExplicitFloorCents {
		t.Fatalf("人工底价必须原样落库: got %d want %d", result.Purchase.FloorPriceCents, adoptFixtureExplicitFloorCents)
	}
	if result.Purchase.FloorPriceCents == adoptDerivedFloorCents {
		t.Fatalf("人工底价不得被成本公式覆盖: %d", result.Purchase.FloorPriceCents)
	}
}

// TestAdoptListedItemDerivesFloorPriceWithCeiling 验证底价留空时按底价公式推导并向上取整，
// 且单条运费与毛利为 0 时沿用成本参数默认值。
func TestAdoptListedItemDerivesFloorPriceWithCeiling(t *testing.T) {
	// cases 是「单条显式给出运费与毛利、单条留零沿用默认」两种成本组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// sellShippingCents、targetProfitCents 是本单给出的卖出运费与目标毛利，单位为分；为 0 表示沿用默认。
		sellShippingCents, targetProfitCents int64
		// wantFloorCents 是按底价公式推导并向上取整后的最低售价，单位为分。
		wantFloorCents int64
	}{
		{
			name: "单条显式给出运费与毛利", sellShippingCents: adoptSellShippingCents, targetProfitCents: adoptTargetProfitCents,
			wantFloorCents: adoptDerivedFloorCents,
		},
		{
			name: "单条留零沿用成本参数默认值", sellShippingCents: 0, targetProfitCents: 0,
			wantFloorCents: adoptDefaultDerivedFloorCents,
		},
	}
	// testCase 是当前遍历的成本组合。
	for _, testCase := range cases {
		// testCase 是当前子测试独占的用例副本。
		testCase := testCase
		// 子测试闭包独占一个夹具，避免不同成本组合共享写库状态。
		t.Run(testCase.name, func(t *testing.T) {
			// f 是本子测试独占的夹具。
			f := newAdoptFixture(t)
			// input 是套用当前成本组合的接入入参。
			input := adoptInput()
			input.SellShippingCents, input.TargetProfitCents = testCase.sellShippingCents, testCase.targetProfitCents
			// result、err 是接入结果与失败原因。
			result, err := f.service.AdoptListedItem(context.Background(), input)
			if err != nil {
				t.Fatalf("AdoptListedItem: %v", err)
			}
			// floorCents 是落库的冻结底价，单位为分。
			floorCents := result.Purchase.FloorPriceCents
			if floorCents != testCase.wantFloorCents {
				t.Fatalf("推导底价不符: got %d want %d", floorCents, testCase.wantFloorCents)
			}
			// fixedCents 是本次接入按生效成本汇总的固定成本合计，单位为分。
			fixedCents := adoptBuyPriceCents + adoptBuyShippingCents + testCase.sellShippingCents + testCase.targetProfitCents
			if testCase.sellShippingCents == 0 {
				fixedCents += adoptDefaultSellShippingCents
			}
			if testCase.targetProfitCents == 0 {
				fixedCents += adoptDefaultTargetProfitCents
			}
			// denominatorBps 是售价中不被两种费率吃掉的万分比份额。
			denominatorBps := int64(basisPointsPerUnit - adoptPlatformFeeBps - adoptReturnLossBps)
			// 固定成本放大到万分比刻度后必须除不尽：本用例的成本组合刻意产生小数，上取整才真正生效。
			if (fixedCents*basisPointsPerUnit)%denominatorBps == 0 {
				t.Fatalf("本用例必须覆盖除不尽的小数成本组合: fixed=%d", fixedCents)
			}
			// 向上取整的最小性：当前底价必须刚好覆盖固定成本，而少一分钱就覆盖不住。
			if floorCents*denominatorBps < fixedCents*basisPointsPerUnit {
				t.Fatalf("底价低于成本线: floor=%d fixed=%d", floorCents, fixedCents)
			}
			if (floorCents-1)*denominatorBps >= fixedCents*basisPointsPerUnit {
				t.Fatalf("底价未向上取整: floor=%d fixed=%d", floorCents, fixedCents)
			}
		})
	}
}

// TestAdoptListedItemRejectsMissingPorts 验证采购台账仓储缺少任一接入窄端口时拒绝且零写入。
func TestAdoptListedItemRejectsMissingPorts(t *testing.T) {
	// cases 是「两个端口都缺、只缺商品事实端口、只缺查重端口」三种装配形态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// build 构造一个持有待测采购台账仓储的服务，并返回该仓储以供零写入断言。
		build func(*testing.T) (*Service, *fakePurchaseRepository)
	}{
		{
			name: "两个端口都缺",
			// build 构造没有任何接入窄端口的服务。
			build: func(t *testing.T) (*Service, *fakePurchaseRepository) { return newAdoptServiceWithoutPorts(t) },
		},
		{
			name: "只缺商品事实端口",
			// build 构造只实现查重端口的服务。
			build: func(t *testing.T) (*Service, *fakePurchaseRepository) { return newAdoptServiceWithFinderOnly(t) },
		},
		{
			name: "只缺查重端口",
			// build 构造只实现商品事实端口的服务。
			build: func(t *testing.T) (*Service, *fakePurchaseRepository) { return newAdoptServiceWithCatalogOnly(t) },
		},
	}
	// testCase 是当前遍历的装配形态。
	for _, testCase := range cases {
		// testCase 是当前子测试独占的用例副本。
		testCase := testCase
		// 子测试闭包独占一套依赖，避免不同装配形态共享写库状态。
		t.Run(testCase.name, func(t *testing.T) {
			// service、purchases 是本子测试独占的服务与它持有的采购台账仓储。
			service, purchases := testCase.build(t)
			// result、err 是接入结果与失败原因。
			result, err := service.AdoptListedItem(context.Background(), adoptInput())
			if !errors.Is(err, ErrListedItemPortMissing) {
				t.Fatalf("端口缺失必须拒绝: result=%+v err=%v", result, err)
			}
			if result.Purchase.ID != 0 {
				t.Fatalf("拒绝时不得返回采购单: %+v", result.Purchase)
			}
			assertAdoptZeroWrites(t, purchases)
		})
	}
}

// TestAdoptListedItemRejectsNilService 验证服务未装配时拒绝接入。
func TestAdoptListedItemRejectsNilService(t *testing.T) {
	// nilService 是未装配的采购台账服务；它不持有任何端口，因此本分支在结构上就不可能写库。
	var nilService *Service
	// result、err 是接入结果与失败原因。
	result, err := nilService.AdoptListedItem(context.Background(), adoptInput())
	if !errors.Is(err, ErrListedItemPortMissing) {
		t.Fatalf("服务未装配必须拒绝: result=%+v err=%v", result, err)
	}
	if result.Purchase.ID != 0 {
		t.Fatalf("拒绝时不得返回采购单: %+v", result.Purchase)
	}
}

// TestAdoptListedItemRejectsBlankIdentifiers 验证用户、账号与商品标识无效时在校验阶段拒绝，
// 零端口调用、零写入。
func TestAdoptListedItemRejectsBlankIdentifiers(t *testing.T) {
	// cases 是「用户标识为零、用户标识为负、账号空白、商品空白」四种无效定位形态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// userID 是待校验的用户标识。
		userID int64
		// cookieID、itemID 是待校验的账号与商品标识。
		cookieID, itemID string
	}{
		{name: "用户标识为零", userID: 0, cookieID: adoptFixtureCookieID, itemID: adoptFixtureItemID},
		{name: "用户标识为负", userID: -1, cookieID: adoptFixtureCookieID, itemID: adoptFixtureItemID},
		{name: "账号标识为空白", userID: adoptFixtureUserID, cookieID: "   ", itemID: adoptFixtureItemID},
		{name: "商品标识为空白", userID: adoptFixtureUserID, cookieID: adoptFixtureCookieID, itemID: "\t\n "},
	}
	// testCase 是当前遍历的无效定位形态。
	for _, testCase := range cases {
		// testCase 是当前子测试独占的用例副本。
		testCase := testCase
		// 子测试闭包独占一个夹具，避免不同形态共享写库状态。
		t.Run(testCase.name, func(t *testing.T) {
			// f 是本子测试独占的夹具。
			f := newAdoptFixture(t)
			// input 是套用当前无效定位条件的接入入参。
			input := adoptInput()
			input.UserID, input.CookieID, input.ItemID = testCase.userID, testCase.cookieID, testCase.itemID
			// result、err 是接入结果与失败原因。
			result, err := f.service.AdoptListedItem(context.Background(), input)
			// validation 是错误的具体类型断言结果。
			var validation *ValidationError
			if !errors.As(err, &validation) || !strings.Contains(err.Error(), "账号与商品标识不能为空") {
				t.Fatalf("必须返回标识校验错误: result=%+v err=%v", result, err)
			}
			assertAdoptPortsUntouched(t, f.repo)
			assertAdoptZeroWrites(t, f.repo.fakePurchaseRepository)
		})
	}
}

// TestAdoptListedItemValidatesBeforePortAssertion 验证标识校验先于端口断言：
// 仓储上没有接入窄端口时，非法标识仍然必须返回校验错误而不是端口缺失。
func TestAdoptListedItemValidatesBeforePortAssertion(t *testing.T) {
	// service、purchases 是没有任何接入窄端口的服务与它持有的裸内存采购台账仓储。
	service, purchases := newAdoptServiceWithoutPorts(t)
	// input 是账号标识为空白的接入入参。
	input := adoptInput()
	input.CookieID = "   "
	// result、err 是接入结果与失败原因。
	result, err := service.AdoptListedItem(context.Background(), input)
	// validation 是错误的具体类型断言结果。
	var validation *ValidationError
	if !errors.As(err, &validation) || errors.Is(err, ErrListedItemPortMissing) {
		t.Fatalf("标识校验必须先于端口断言: result=%+v err=%v", result, err)
	}
	assertAdoptZeroWrites(t, purchases)
}

// TestAdoptListedItemTrimsIdentifiers 验证账号与商品标识去除首尾空白后传给两个端口并落库。
func TestAdoptListedItemTrimsIdentifiers(t *testing.T) {
	// f 是夹具，ctx 是测试上下文。
	f, ctx := newAdoptFixture(t), context.Background()
	// input 是账号与商品标识都带首尾空白的接入入参。
	input := adoptInput()
	input.CookieID = "  " + adoptFixtureCookieID + "  "
	input.ItemID = "\t" + adoptFixtureItemID + " "
	// result、err 是接入结果与失败原因。
	result, err := f.service.AdoptListedItem(ctx, input)
	if err != nil {
		t.Fatalf("去除空白后必须能正常接入: %v", err)
	}
	if result.Purchase.ListedCookieID != adoptFixtureCookieID || result.Purchase.ListedItemID != adoptFixtureItemID {
		t.Fatalf("落库标识必须去除空白: %+v", result.Purchase)
	}
	if f.repo.gotFindCookieID != adoptFixtureCookieID || f.repo.gotFindItemID != adoptFixtureItemID {
		t.Fatalf("查重端口必须收到去除空白后的标识: %q %q", f.repo.gotFindCookieID, f.repo.gotFindItemID)
	}
	if f.repo.gotFactCookieID != adoptFixtureCookieID || f.repo.gotFactItemID != adoptFixtureItemID {
		t.Fatalf("商品事实端口必须收到去除空白后的标识: %q %q", f.repo.gotFactCookieID, f.repo.gotFactItemID)
	}
}

// TestAdoptListedItemRejectsBlankTitleWithoutFactTitle 验证入参与本地商品事实都没有标题时按字段校验拒绝且零写入。
func TestAdoptListedItemRejectsBlankTitleWithoutFactTitle(t *testing.T) {
	// f 是夹具，ctx 是测试上下文。
	f, ctx := newAdoptFixture(t), context.Background()
	f.repo.facts[floorKey(adoptFixtureCookieID, adoptFixtureItemID)] = ListedItemFact{Category: adoptFixtureFactCategory}
	// result、err 是接入结果与失败原因。
	result, err := f.service.AdoptListedItem(ctx, adoptInput())
	// validation 是错误的具体类型断言结果。
	var validation *ValidationError
	if !errors.As(err, &validation) || !strings.Contains(err.Error(), "商品标题必填") {
		t.Fatalf("无标题必须按字段校验拒绝: result=%+v err=%v", result, err)
	}
	assertAdoptZeroWrites(t, f.repo.fakePurchaseRepository)
}

// TestAdoptListedItemRejectsNegativeFloorPrice 验证显式底价为负时拒绝且零写入。
func TestAdoptListedItemRejectsNegativeFloorPrice(t *testing.T) {
	// f 是夹具，ctx 是测试上下文。
	f, ctx := newAdoptFixture(t), context.Background()
	// input 是显式底价为负的接入入参。
	input := adoptInput()
	input.FloorPriceCents = -1
	// result、err 是接入结果与失败原因。
	result, err := f.service.AdoptListedItem(ctx, input)
	// validation 是错误的具体类型断言结果。
	var validation *ValidationError
	if !errors.As(err, &validation) || !strings.Contains(err.Error(), "冻结底价不能为负数") {
		t.Fatalf("负底价必须拒绝: result=%+v err=%v", result, err)
	}
	assertAdoptZeroWrites(t, f.repo.fakePurchaseRepository)
}

// TestAdoptListedItemRejectsNonPositiveDerivedFloor 验证成本全为零导致推导底价不为正时拒绝且零写入。
func TestAdoptListedItemRejectsNonPositiveDerivedFloor(t *testing.T) {
	// f 是夹具，ctx 是测试上下文。
	f, ctx := newAdoptFixture(t), context.Background()
	f.costs.settings[adoptFixtureUserID] = CostSettings{
		UserID: adoptFixtureUserID, PlatformFeeBps: adoptPlatformFeeBps, ReturnLossBps: adoptReturnLossBps,
	}
	// input 是买入价、运费与毛利全部为零且未显式指定底价的接入入参。
	input := adoptInput()
	input.BuyPriceCents, input.BuyShippingCents, input.SellShippingCents, input.TargetProfitCents = 0, 0, 0, 0
	// result、err 是接入结果与失败原因。
	result, err := f.service.AdoptListedItem(ctx, input)
	// validation 是错误的具体类型断言结果。
	var validation *ValidationError
	if !errors.As(err, &validation) || !strings.Contains(err.Error(), "冻结底价必须为正") {
		t.Fatalf("推导底价不为正必须拒绝: result=%+v err=%v", result, err)
	}
	assertAdoptZeroWrites(t, f.repo.fakePurchaseRepository)
}

// TestAdoptListedItemRejectsUnreachableCostRates 验证费率之和达到 100% 时拒绝且零写入。
func TestAdoptListedItemRejectsUnreachableCostRates(t *testing.T) {
	// f 是夹具，ctx 是测试上下文。
	f, ctx := newAdoptFixture(t), context.Background()
	f.costs.settings[adoptFixtureUserID] = CostSettings{UserID: adoptFixtureUserID, PlatformFeeBps: 6000, ReturnLossBps: 4000}
	// result、err 是接入结果与失败原因。
	result, err := f.service.AdoptListedItem(ctx, adoptInput())
	// validation 是错误的具体类型断言结果。
	var validation *ValidationError
	if !errors.As(err, &validation) || !strings.Contains(err.Error(), "必须小于 100%") {
		t.Fatalf("费率无解必须拒绝: result=%+v err=%v", result, err)
	}
	assertAdoptZeroWrites(t, f.repo.fakePurchaseRepository)
}

// TestAdoptListedItemPropagatesCostSettingsFailure 验证推导底价时成本参数读取失败必须上抛，不得按零费率放行。
func TestAdoptListedItemPropagatesCostSettingsFailure(t *testing.T) {
	// f 是夹具，ctx 是测试上下文。
	f, ctx := newAdoptFixture(t), context.Background()
	f.costs.getErr = errCostSettingsReadFailed
	// result、err 是接入结果与失败原因。
	result, err := f.service.AdoptListedItem(ctx, adoptInput())
	if !errors.Is(err, errCostSettingsReadFailed) {
		t.Fatalf("成本参数读取失败必须上抛: result=%+v err=%v", result, err)
	}
	assertAdoptZeroWrites(t, f.repo.fakePurchaseRepository)
}

// TestAdoptListedItemPropagatesCreateFailure 验证采购台账写入失败时原样上抛且不伪装成功。
func TestAdoptListedItemPropagatesCreateFailure(t *testing.T) {
	// f 是夹具，ctx 是测试上下文。
	f, ctx := newAdoptFixture(t), context.Background()
	// writeErr 是模拟的采购台账写入故障。
	writeErr := errors.New("模拟采购单写入失败")
	f.repo.createErr = writeErr
	// result、err 是接入结果与失败原因。
	result, err := f.service.AdoptListedItem(ctx, adoptInput())
	if !errors.Is(err, writeErr) || result.Purchase.ID != 0 {
		t.Fatalf("写入失败必须原样上抛: result=%+v err=%v", result, err)
	}
}

// TestAdoptNoticesAreNotShared 验证每次调用都返回独立切片，一个调用方的改写不会污染另一个调用方。
func TestAdoptNoticesAreNotShared(t *testing.T) {
	// first、second 是两次调用各自拿到的声明切片。
	first, second := adoptNotices(), adoptNotices()
	if len(first) == 0 || len(second) != len(first) {
		t.Fatalf("两次调用必须返回同样长度的声明: %d %d", len(first), len(second))
	}
	// original 是改写前的首条声明原文。
	original := first[0]
	first[0] = "被调用方改写的文本"
	if second[0] != original {
		t.Fatalf("声明切片不得共享底层数组: %q", second[0])
	}
}
