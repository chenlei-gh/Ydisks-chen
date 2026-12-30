package adapter

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
)

// fakeResaleRepriceDetailClient 在改价替身之上补齐只读详情能力，用于托管路径的写前快照预检。
// 预检需要客户端同时实现 ItemEditPricer 与 ItemEditDetailer，因此本替身显式实现两个方法并分别计数。
type fakeResaleRepriceDetailClient struct {
	// fakeResaleRepriceClient 复用改价替身的全部字段与 EditItemPrice 实现。
	fakeResaleRepriceClient
	// detail 是模拟平台返回的可编辑详情快照；nil 表示平台没有给出快照指针。
	detail *mtop.ItemEditDetail
	// detailErr 是模拟平台返回的详情读取错误。
	detailErr error
	// detailCalls 记录详情读取次数，用于断言手动路径零读取、托管路径至多一次读取。
	detailCalls int
	// gotDetailCookies 记录详情读取收到的扁平凭证，仅用于确认凭证确实被交给平台调用。
	gotDetailCookies string
	// gotDetailItemID 记录详情读取收到的平台商品标识。
	gotDetailItemID string
	// gotDetailCtx 记录详情读取收到的请求上下文，供后台节流标记传递断言使用。
	gotDetailCtx context.Context
	// gotPriceCtx 记录改价调用收到的请求上下文，供后台节流标记传递断言使用。
	gotPriceCtx context.Context
	// beforeDetailReturn 是详情读取返回前的测试钩子；用于模拟读取期间并发流程改写凭证等时序，nil 表示不注入。
	beforeDetailReturn func(context.Context)
}

// EditItemDetail 返回预设快照并记录调用次数与入参。
// ctx 只用于记录，不参与断言输出；cookiesStr 只用于确认凭证被交给平台调用，禁止写入任何断言输出。
func (c *fakeResaleRepriceDetailClient) EditItemDetail(ctx context.Context, cookiesStr, itemID string) (*mtop.ItemEditDetail, error) {
	c.detailCalls++
	c.gotDetailCookies = cookiesStr
	c.gotDetailItemID = itemID
	c.gotDetailCtx = ctx
	if c.beforeDetailReturn != nil {
		c.beforeDetailReturn(ctx)
	}
	return c.detail, c.detailErr
}

// EditItemPrice 复用改价替身的行为，并额外记录改价调用收到的请求上下文。
// 三项业务入参原样交给嵌入替身处理；返回值是预设的改价结果与错误。
func (c *fakeResaleRepriceDetailClient) EditItemPrice(ctx context.Context, cookiesStr, itemID string, newPriceCents int64) (*mtop.ItemEditPriceResult, error) {
	c.gotPriceCtx = ctx
	return c.fakeResaleRepriceClient.EditItemPrice(ctx, cookiesStr, itemID, newPriceCents)
}

// unsupportedResaleRepriceDetailClient 只实现改价能力，刻意不提供只读详情能力。
// 托管预检需要该能力，断言失败时必须按零请求错误拒绝，绝不能包装成本地闸门。
type unsupportedResaleRepriceDetailClient struct {
	// fakeResaleRepriceClient 保留改价替身的全部字段；它不含详情读取方法，因此预检的能力断言必然失败。
	fakeResaleRepriceClient
}

// newTestResaleRepricerWithDetail 构造注入了详情+改价双能力替身的在售改价适配器。
// store 是测试数据库；client 是平台替身；返回值是待测适配器。
func newTestResaleRepricerWithDetail(store *db.Store, client MTOPClient) *ResaleRepricer {
	return NewResaleRepricer(store, func() MTOPClient { return client })
}

// resaleManagedRepriceTestInput 返回一份托管来源的改价入参，并打开后台节流与单次最大降幅预检。
// cookieID 与 itemID 分别对应测试库中已存在的账号与一件假想的在售商品；返回值是托管改价入参。
func resaleManagedRepriceTestInput(cookieID, itemID string, maxSingleDropBps int64) resaleapp.DraftRepriceInput {
	return resaleapp.DraftRepriceInput{
		UserID:           1,
		CookieID:         cookieID,
		ItemID:           itemID,
		Source:           resaleapp.RepriceSourceManaged,
		BackgroundPacing: true,
		MaxSingleDropBps: maxSingleDropBps,
	}
}

// TestResaleRepricerManagedPrecheckSkipsDetailForManualPath 验证手动路径（MaxSingleDropBps == 0）绝不读取平台详情。
// 手动路径的请求数必须保持「读快照 → 写编辑 → 回读确认」固定三次，预检只能属于托管路径。
func TestResaleRepricerManagedPrecheckSkipsDetailForManualPath(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// client 是双能力替身；即便具备读取能力，手动路径也不得调用它。
	client := &fakeResaleRepriceDetailClient{
		fakeResaleRepriceClient: fakeResaleRepriceClient{result: &mtop.ItemEditPriceResult{BeforePriceCents: 18000, AppliedPriceCents: 16200}},
		detail:                  &mtop.ItemEditDetail{ItemID: "item-1", ItemStatus: "0", PriceCents: 18000},
	}
	// repricer 是待测适配器。
	repricer := newTestResaleRepricerWithDetail(store, client)
	// input 是手动来源的改价入参；MaxSingleDropBps 为 0 即手动路径。
	input := resaleRepriceTestInput("cid", "item-1")

	// result、repriceErr 保存适配器的改价结果与失败原因。
	result, repriceErr := repricer.RepriceDraft(context.Background(), input, 16200)
	if repriceErr != nil {
		t.Fatalf("RepriceDraft: %v", repriceErr)
	}
	if client.detailCalls != 0 {
		t.Fatalf("手动路径不得额外读取平台详情，got %d 次", client.detailCalls)
	}
	if client.calls != 1 {
		t.Fatalf("手动路径必须恰好一次平台改价调用，got %d", client.calls)
	}
	if result.BeforePriceCents != 18000 || result.AppliedPriceCents != 16200 {
		t.Fatalf("平台价格必须原样透传: before=%d applied=%d", result.BeforePriceCents, result.AppliedPriceCents)
	}
}

// TestResaleRepricerManagedPrecheckPassesThenWritesOnce 验证托管预检全部通过时恰好读取一次、改价一次并正常透传结果。
// 预检通过不得改变写路径行为：结果仍只取自 EditItemPrice，底价字段仍留 0。
func TestResaleRepricerManagedPrecheckPassesThenWritesOnce(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// client 是双能力替身；快照现价 180 元、在售、实物单规格，目标价 162 元降幅 10%，在 30% 上限内。
	client := &fakeResaleRepriceDetailClient{
		fakeResaleRepriceClient: fakeResaleRepriceClient{result: &mtop.ItemEditPriceResult{BeforePriceCents: 18000, AppliedPriceCents: 16200}},
		detail:                  &mtop.ItemEditDetail{ItemID: "item-1", ItemStatus: "0", PriceCents: 18000},
	}
	// repricer 是待测适配器。
	repricer := newTestResaleRepricerWithDetail(store, client)

	// result、repriceErr 保存适配器的改价结果与失败原因。
	result, repriceErr := repricer.RepriceDraft(context.Background(), resaleManagedRepriceTestInput("cid", "item-1", 3000), 16200)
	if repriceErr != nil {
		t.Fatalf("RepriceDraft: %v", repriceErr)
	}
	if client.detailCalls != 1 {
		t.Fatalf("托管路径必须恰好一次只读详情预检，got %d", client.detailCalls)
	}
	if client.calls != 1 {
		t.Fatalf("预检通过后必须恰好一次平台改价调用，got %d", client.calls)
	}
	if client.gotDetailItemID != "item-1" || client.gotItemID != "item-1" {
		t.Fatalf("预检与改价必须收到同一商品标识: detail=%q price=%q", client.gotDetailItemID, client.gotItemID)
	}
	if !strings.Contains(client.gotDetailCookies, "unb=1") || !strings.Contains(client.gotCookies, "unb=1") {
		t.Fatalf("预检与改价都必须收到账号凭证")
	}
	if result.BeforePriceCents != 18000 || result.AppliedPriceCents != 16200 || result.FloorPriceCents != 0 {
		t.Fatalf("结果必须原样取自改价平台结果: %+v", result)
	}
	// 预检与改价必须共用同一份凭证快照派生的上下文，否则节流标记与 Cookie 会话会在两次请求之间漂移。
	if client.gotDetailCtx == nil || client.gotPriceCtx == nil {
		t.Fatalf("预检与改价都必须收到请求上下文")
	}
	if client.gotDetailCtx != client.gotPriceCtx {
		t.Fatalf("预检与改价必须共用同一请求上下文")
	}
}

// TestResaleRepricerManagedPrecheckGates 验证托管预检四道闸门各自命中时零写请求、错误分类正确且携带平台快照现价。
// 四道闸门是托管路径唯一允许「平台零写请求拒绝」的分类，其余一切异常都不得落到这里。
func TestResaleRepricerManagedPrecheckGates(t *testing.T) {
	// cases 是「名称、快照、目标价、降幅上限、期望闸门类型、期望 Detail 含文」组合，覆盖四道闸门与超降幅。
	cases := []struct {
		// name 是子测试名称。
		name string
		// detail 是模拟平台返回的快照。
		detail *mtop.ItemEditDetail
		// newPriceCents 是目标价（分）。
		newPriceCents int64
		// maxSingleDropBps 是单次最大降幅（万分比）。
		maxSingleDropBps int64
		// wantKind 是期望命中的闸门类型。
		wantKind resaleapp.RepriceLocalGateKind
		// wantDetailContains 是期望 Detail 包含的固定中文片段；空串表示不检查。
		wantDetailContains string
	}{
		{name: "虚拟类目", detail: &mtop.ItemEditDetail{ItemStatus: "0", PriceCents: 18000, IsVirtual: true}, newPriceCents: 16200, maxSingleDropBps: 3000, wantKind: resaleapp.RepriceGateVirtualCategory},
		{name: "多规格", detail: &mtop.ItemEditDetail{ItemStatus: "0", PriceCents: 18000, HasSKU: true}, newPriceCents: 16200, maxSingleDropBps: 3000, wantKind: resaleapp.RepriceGateMultiSKU},
		{name: "非在售", detail: &mtop.ItemEditDetail{ItemStatus: "1", PriceCents: 18000}, newPriceCents: 16200, maxSingleDropBps: 3000, wantKind: resaleapp.RepriceGateNotOnSale},
		{name: "目标价等于现价", detail: &mtop.ItemEditDetail{ItemStatus: "0", PriceCents: 18000}, newPriceCents: 18000, maxSingleDropBps: 3000, wantKind: resaleapp.RepriceGateNotDecrease},
		{name: "目标价高于现价", detail: &mtop.ItemEditDetail{ItemStatus: "0", PriceCents: 18000}, newPriceCents: 19000, maxSingleDropBps: 3000, wantKind: resaleapp.RepriceGateNotDecrease},
		{name: "超出单次最大降幅", detail: &mtop.ItemEditDetail{ItemStatus: "0", PriceCents: 18000}, newPriceCents: 12000, maxSingleDropBps: 3000, wantKind: resaleapp.RepriceGateNotDecrease, wantDetailContains: "单次最大降幅"},
	}
	// testCase 是当前遍历的闸门组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// store、cleanup 是测试数据库及其关闭函数。
			store, cleanup := newAdapterTestStore(t)
			defer cleanup()
			// client 是双能力替身；改价结果故意设为成功，用来证明写请求根本没有发出。
			client := &fakeResaleRepriceDetailClient{
				fakeResaleRepriceClient: fakeResaleRepriceClient{result: &mtop.ItemEditPriceResult{BeforePriceCents: 1, AppliedPriceCents: 1}},
				detail:                  testCase.detail,
			}
			// repricer 是待测适配器。
			repricer := newTestResaleRepricerWithDetail(store, client)

			// _、repriceErr 保存适配器的改价结果与失败原因。
			_, repriceErr := repricer.RepriceDraft(context.Background(), resaleManagedRepriceTestInput("cid", "item-1", testCase.maxSingleDropBps), testCase.newPriceCents)
			if repriceErr == nil {
				t.Fatalf("闸门命中必须返回错误")
			}
			if client.detailCalls != 1 {
				t.Fatalf("托管路径必须恰好一次只读详情预检，got %d", client.detailCalls)
			}
			if client.calls != 0 {
				t.Fatalf("闸门命中时写请求绝不能发出，got %d 次改价调用", client.calls)
			}
			if !errors.Is(repriceErr, resaleapp.ErrRepriceLocalGate) {
				t.Fatalf("必须携带本地闸门哨兵，got %v", repriceErr)
			}
			if !errors.Is(repriceErr, mtop.ErrItemEditNotSent) {
				t.Fatalf("必须携带平台零写请求标记，got %v", repriceErr)
			}
			if errors.Is(repriceErr, resaleapp.ErrRepriceUncertain) {
				t.Fatalf("四道闸门属于可证明的零写请求拒绝，不得包装成不确定，got %v", repriceErr)
			}
			// gateErr 是从错误链提取出的本地闸门事实。
			var gateErr *resaleapp.RepriceLocalGateError
			if !errors.As(repriceErr, &gateErr) {
				t.Fatalf("必须能提取本地闸门事实，got %v", repriceErr)
			}
			if gateErr.Kind != testCase.wantKind {
				t.Fatalf("闸门类型不符: got %q want %q", gateErr.Kind, testCase.wantKind)
			}
			if gateErr.BeforePriceCents != testCase.detail.PriceCents {
				t.Fatalf("闸门必须携带平台快照现价，got %d want %d", gateErr.BeforePriceCents, testCase.detail.PriceCents)
			}
			if testCase.wantDetailContains != "" && !strings.Contains(gateErr.Detail, testCase.wantDetailContains) {
				t.Fatalf("超幅拦截的 Detail 必须写明超出单次最大降幅，got %q", gateErr.Detail)
			}
		})
	}
}

// TestResaleRepricerManagedPrecheckGateOrderFollowsPlatform 验证同一快照同时命中多道闸门时按平台层顺序报告第一道。
// 顺序不一致会让使用者看到的拒绝原因与平台层真正拒绝的原因不同。
func TestResaleRepricerManagedPrecheckGateOrderFollowsPlatform(t *testing.T) {
	// detail 同时命中虚拟类目、多规格与非在售三道闸门；按平台层顺序必须报告虚拟类目。
	detail := &mtop.ItemEditDetail{ItemStatus: "1", PriceCents: 18000, HasSKU: true, IsVirtual: true}
	// gateErr 是预检闸门判定结果。
	gateErr := resaleRepricePrecheckGate(detail, 16200, 3000)
	// extracted 是提取出的闸门事实。
	var extracted *resaleapp.RepriceLocalGateError
	if !errors.As(gateErr, &extracted) || extracted.Kind != resaleapp.RepriceGateVirtualCategory {
		t.Fatalf("多闸门同时命中必须按平台顺序报告虚拟类目，got %v", gateErr)
	}
	// 去掉虚拟类目后必须报告多规格。
	detail.IsVirtual = false
	gateErr = resaleRepricePrecheckGate(detail, 16200, 3000)
	if !errors.As(gateErr, &extracted) || extracted.Kind != resaleapp.RepriceGateMultiSKU {
		t.Fatalf("多闸门同时命中必须按平台顺序报告多规格，got %v", gateErr)
	}
	// 去掉多规格后必须报告非在售。
	detail.HasSKU = false
	gateErr = resaleRepricePrecheckGate(detail, 16200, 3000)
	if !errors.As(gateErr, &extracted) || extracted.Kind != resaleapp.RepriceGateNotOnSale {
		t.Fatalf("多闸门同时命中必须按平台顺序报告非在售，got %v", gateErr)
	}
	// 非在售与涨价同时命中时必须报告非在售（它先于价格判定）。
	detail.ItemStatus = "0"
	detail.IsVirtual, detail.HasSKU = false, false
	detail.ItemStatus = "1"
	gateErr = resaleRepricePrecheckGate(detail, 19000, 3000)
	if !errors.As(gateErr, &extracted) || extracted.Kind != resaleapp.RepriceGateNotOnSale {
		t.Fatalf("非在售必须先于价格判定，got %v", gateErr)
	}
	// 恢复在售后，涨价必须报告只降不涨。
	detail.ItemStatus = "0"
	gateErr = resaleRepricePrecheckGate(detail, 19000, 3000)
	if !errors.As(gateErr, &extracted) || extracted.Kind != resaleapp.RepriceGateNotDecrease {
		t.Fatalf("在售商品涨价必须报告只降不涨，got %v", gateErr)
	}
}

// TestResaleRepricerManagedPrecheckNonGateFailures 验证非四道闸门的预检失败按零请求错误上报且不是本地闸门。
// 这三类失败（客户端无读取能力、快照为 nil、快照无有效现价）都必须让应用层熔断而不是停用单品。
func TestResaleRepricerManagedPrecheckNonGateFailures(t *testing.T) {
	// cases 是「名称、是否具备读取能力、快照、期望错误包含文本」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// unsupported 为 true 时使用不具备读取能力的替身。
		unsupported bool
		// detail 是模拟平台返回的快照。
		detail *mtop.ItemEditDetail
		// wantMessage 是期望错误包含的固定中文片段。
		wantMessage string
	}{
		{name: "客户端不支持读取详情", unsupported: true, wantMessage: "不支持读取在售商品详情"},
		{name: "平台未返回快照", detail: nil, wantMessage: "未获取到有效平台现价"},
		{name: "快照现价非正", detail: &mtop.ItemEditDetail{ItemStatus: "0", PriceCents: 0}, wantMessage: "未获取到有效平台现价"},
	}
	// testCase 是当前遍历的失败组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// store、cleanup 是测试数据库及其关闭函数。
			store, cleanup := newAdapterTestStore(t)
			defer cleanup()
			// repricer 是待测适配器；按用例决定注入双能力替身或无读取能力的替身。
			var repricer *ResaleRepricer
			if testCase.unsupported {
				repricer = newTestResaleRepricerWithDetail(store, &unsupportedResaleRepriceDetailClient{
					fakeResaleRepriceClient: fakeResaleRepriceClient{result: &mtop.ItemEditPriceResult{}},
				})
			} else {
				repricer = newTestResaleRepricerWithDetail(store, &fakeResaleRepriceDetailClient{
					fakeResaleRepriceClient: fakeResaleRepriceClient{result: &mtop.ItemEditPriceResult{}},
					detail:                  testCase.detail,
				})
			}

			// _、repriceErr 保存适配器的改价结果与失败原因。
			_, repriceErr := repricer.RepriceDraft(context.Background(), resaleManagedRepriceTestInput("cid", "item-1", 3000), 16200)
			if repriceErr == nil {
				t.Fatalf("预检失败必须返回错误")
			}
			if !errors.Is(repriceErr, mtop.ErrItemEditNotSent) {
				t.Fatalf("非闸门预检失败必须携带平台零写请求标记，got %v", repriceErr)
			}
			if errors.Is(repriceErr, resaleapp.ErrRepriceLocalGate) {
				t.Fatalf("非闸门预检失败不得包装成本地闸门，got %v", repriceErr)
			}
			// gateErr 用来确认错误链里不存在闸门事实。
			var gateErr *resaleapp.RepriceLocalGateError
			if errors.As(repriceErr, &gateErr) {
				t.Fatalf("非闸门预检失败不得携带闸门事实，got %v", gateErr)
			}
			if !strings.Contains(repriceErr.Error(), testCase.wantMessage) {
				t.Fatalf("错误文案不符: got %q want contains %q", repriceErr.Error(), testCase.wantMessage)
			}
		})
	}
}

// TestResaleRepricerManagedPrecheckMapsDetailError 验证详情读取失败时不发写请求，且错误按写路径同一映射函数翻译。
// 读取失败属于传输/平台异常，既不是本地闸门，也不得被翻译成「商品条件不成立」。
func TestResaleRepricerManagedPrecheckMapsDetailError(t *testing.T) {
	// cases 是「名称、平台详情错误、是否必须置不确定」组合，覆盖读取失败的三大分类。
	cases := []struct {
		// name 是子测试名称。
		name string
		// detailErr 是注入的平台详情错误。
		detailErr error
		// wantUncertain 表示是否必须被翻译成不确定哨兵。
		wantUncertain bool
	}{
		{name: "可证明平台未收到请求", detailErr: errors.Join(errors.New("商品详情请求未发出"), mtop.ErrItemEditNotSent), wantUncertain: false},
		{name: "平台明确拒绝", detailErr: mtop.ErrItemEditRejected, wantUncertain: false},
		{name: "传输失败", detailErr: errors.New("connection reset"), wantUncertain: true},
	}
	// testCase 是当前遍历的错误分类。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// store、cleanup 是测试数据库及其关闭函数。
			store, cleanup := newAdapterTestStore(t)
			defer cleanup()
			// client 是双能力替身；详情读取返回注入错误，改价结果故意设为成功以证明写请求未发出。
			client := &fakeResaleRepriceDetailClient{
				fakeResaleRepriceClient: fakeResaleRepriceClient{result: &mtop.ItemEditPriceResult{BeforePriceCents: 1, AppliedPriceCents: 1}},
				detailErr:               testCase.detailErr,
			}
			// repricer 是待测适配器。
			repricer := newTestResaleRepricerWithDetail(store, client)

			// _、repriceErr 保存适配器的改价结果与失败原因。
			_, repriceErr := repricer.RepriceDraft(context.Background(), resaleManagedRepriceTestInput("cid", "item-1", 3000), 16200)
			if repriceErr == nil {
				t.Fatalf("详情读取失败必须返回错误")
			}
			if client.detailCalls != 1 {
				t.Fatalf("托管路径必须恰好一次只读详情预检，got %d", client.detailCalls)
			}
			if client.calls != 0 {
				t.Fatalf("详情读取失败时写请求绝不能发出，got %d", client.calls)
			}
			if errors.Is(repriceErr, resaleapp.ErrRepriceLocalGate) {
				t.Fatalf("详情读取失败不得包装成本地闸门，got %v", repriceErr)
			}
			// 期望映射结果与写路径对同一错误完全一致。
			if want := mapResaleRepriceError(testCase.detailErr); fmt.Sprint(want) != fmt.Sprint(repriceErr) {
				t.Fatalf("详情读取错误必须按写路径同一映射翻译: got %v want %v", repriceErr, want)
			}
			// got 是不确定哨兵的命中结果，必须与用例期望一致。
			if got := errors.Is(repriceErr, resaleapp.ErrRepriceUncertain); got != testCase.wantUncertain {
				t.Fatalf("不确定分类不符: got %v want %v", got, testCase.wantUncertain)
			}
		})
	}
}

// TestResaleRepricerManagedPrecheckBoundaryDrop 验证单次最大降幅的边界恰好落在上限处放行、超出上限一分即拦截。
// 上限按 (现价 × 万分比) / 10000 纯整数向下取整，与定稿公式一致。
func TestResaleRepricerManagedPrecheckBoundaryDrop(t *testing.T) {
	// detail 是在售实物单规格快照，现价 10000 分，3% 上限对应 300 分。
	detail := &mtop.ItemEditDetail{ItemStatus: "0", PriceCents: 10000}
	// 恰好降到 9700 分等于上限，必须放行。
	if gateErr := resaleRepricePrecheckGate(detail, 9700, 300); gateErr != nil {
		t.Fatalf("恰好等于单次最大降幅必须放行，got %v", gateErr)
	}
	// 降到 9699 分超出一分，必须拦截。
	if gateErr := resaleRepricePrecheckGate(detail, 9699, 300); gateErr == nil {
		t.Fatalf("超出单次最大降幅一分也必须拦截")
	}
	// 降到 9999 分只降一分，必须放行。
	if gateErr := resaleRepricePrecheckGate(detail, 9999, 300); gateErr != nil {
		t.Fatalf("严格降价一分必须放行，got %v", gateErr)
	}
}

// TestResaleRepricerManagedPrecheckJoinsPersistFailure 验证预检失败时凭证写回失败只附加不翻转分类。
// 平台是否已执行改价由预检/写结果唯一决定，本地写库失败不能改变这个事实。
func TestResaleRepricerManagedPrecheckJoinsPersistFailure(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// client 是双能力替身；快照为虚拟类目命中闸门，改价不得被调用。
	client := &fakeResaleRepriceDetailClient{
		fakeResaleRepriceClient: fakeResaleRepriceClient{},
		detail:                  &mtop.ItemEditDetail{ItemStatus: "0", PriceCents: 18000, IsVirtual: true},
	}
	// repricer 是待测适配器。
	repricer := newTestResaleRepricerWithDetail(store, client)
	// ctx 是测试上下文；预检期间由钩子改写库内凭证，使写回复核发现指纹变化而失败。
	ctx := context.Background()
	// rotated 是写回前的凭证视图。
	rotated := readResaleRepriceCredential(t, store, "cid")
	// 在详情读取返回前并发改写凭证：此时 begin 已读取旧快照，persist 的指纹复核必然失败。
	// 若在调用前改写，begin 读到的就是新值，指纹复核会通过，无法覆盖「写回失败只附加不翻转」这条分支。
	client.beforeDetailReturn = func(context.Context) {
		// updateErr 是模拟并发流程改写凭证的失败原因。
		if updateErr := store.Cookies.UpdateRenewalCookie(ctx, rotated.ID, "unb=1; rotated="+testResaleRepriceRotatedMarker, rotated.MetadataJSON, 1); updateErr != nil {
			t.Fatalf("改写凭证失败: %v", updateErr)
		}
	}

	// _、repriceErr 保存适配器的改价结果与失败原因。
	_, repriceErr := repricer.RepriceDraft(ctx, resaleManagedRepriceTestInput("cid", "item-1", 3000), 16200)
	if repriceErr == nil {
		t.Fatalf("预检失败必须返回错误")
	}
	if !errors.Is(repriceErr, resaleapp.ErrRepriceLocalGate) {
		t.Fatalf("写回失败不得翻转本地闸门分类，got %v", repriceErr)
	}
	if !errors.Is(repriceErr, errChatCredentialChanged) {
		t.Fatalf("写回失败必须一并返回，got %v", repriceErr)
	}
	if strings.Contains(repriceErr.Error(), testResaleRepriceRotatedMarker) {
		t.Fatalf("错误信息不得包含凭证值")
	}
	if client.calls != 0 {
		t.Fatalf("闸门命中时写请求绝不能发出，got %d", client.calls)
	}
}

// TestResaleRepricerManagedPrecheckToleratesNilContext 验证 nil 上下文在托管与手动两条路径上都被兜底为 Background。
// 下游 Cookie 会话派生依赖非空上下文，nil 不得导致 panic。
func TestResaleRepricerManagedPrecheckToleratesNilContext(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// client 是双能力替身；快照正常，托管预检应通过并进入写请求。
	client := &fakeResaleRepriceDetailClient{
		fakeResaleRepriceClient: fakeResaleRepriceClient{result: &mtop.ItemEditPriceResult{BeforePriceCents: 18000, AppliedPriceCents: 16200}},
		detail:                  &mtop.ItemEditDetail{ItemStatus: "0", PriceCents: 18000},
	}
	// repricer 是待测适配器。
	repricer := newTestResaleRepricerWithDetail(store, client)

	// nilCtx 是刻意保持为 nil 的上下文变量，用于验证被测方法的空上下文兜底分支并避免字面量 nil 触发 SA1012。
	var nilCtx context.Context
	// result、repriceErr 保存托管路径的改价结果与失败原因；上下文传 nil。
	result, repriceErr := repricer.RepriceDraft(nilCtx, resaleManagedRepriceTestInput("cid", "item-1", 3000), 16200)
	if repriceErr != nil {
		t.Fatalf("nil 上下文必须被兜底而不是报错，got %v", repriceErr)
	}
	if client.detailCalls != 1 || client.calls != 1 {
		t.Fatalf("托管路径必须一次预检一次改价，got detail=%d price=%d", client.detailCalls, client.calls)
	}
	if result.AppliedPriceCents != 16200 {
		t.Fatalf("托管路径结果必须原样透传，got %+v", result)
	}
	// 第二次用手动路径与 nil 上下文确认兜底对两条路径一致。
	client.detailCalls, client.calls = 0, 0
	// manualResult、manualErr 保存手动路径的改价结果与失败原因。
	manualResult, manualErr := repricer.RepriceDraft(nilCtx, resaleRepriceTestInput("cid", "item-1"), 16200)
	if manualErr != nil {
		t.Fatalf("手动路径 nil 上下文必须被兜底，got %v", manualErr)
	}
	if client.detailCalls != 0 || client.calls != 1 {
		t.Fatalf("手动路径不得读取详情且必须恰好一次改价，got detail=%d price=%d", client.detailCalls, client.calls)
	}
	if manualResult.AppliedPriceCents != 16200 {
		t.Fatalf("手动路径结果必须原样透传，got %+v", manualResult)
	}
}
