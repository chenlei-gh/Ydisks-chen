package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/httpapi"
)

// listedItemStubPort 是同时具备老商品接入、老商品改价与采购单读取能力的转卖端口替身。
//
// 内嵌的 ResalePort 刻意保持 nil：两个被测 Handler 只会调用 GetPurchase、AdoptListedItem 与
// RepriceListedItem 三个方法，其余转卖用例在本次契约测试里绝不会被触达，因此不需要构造完整实现，
// 任何越界调用都会立刻以空接口方法调用崩溃而不是静默通过。
// 三个方法各自带计数字段，处理顺序断言完全依赖这些计数：谁被调用过、调用了几次、收到了什么入参。
// 替身不持有任何平台客户端，接入与改价都零平台请求，也不会重试。
type listedItemStubPort struct {
	// ResalePort 提供替身未显式实现的其余转卖用例；保持 nil 表示调用即视为测试失败。
	ResalePort
	// getPurchaseCalls 记录采购单读取方法被调用的次数；端口断言必须排在它之前。
	getPurchaseCalls int
	// purchase 是采购单读取方法返回的采购单事实。
	purchase resaleapp.Purchase
	// getPurchaseErr 是采购单读取方法返回的失败原因；nil 表示读取成功。
	getPurchaseErr error
	// adoptCalls 记录接入方法被调用的次数；账号归属校验失败时它必须为 0。
	adoptCalls int
	// adoptInput 记录最近一次接入调用收到的应用层入参，用于核对金额换算与归属用户。
	adoptInput resaleapp.AdoptListedItemInput
	// adoptResult 是接入方法返回的结果。
	adoptResult resaleapp.AdoptListedItemResult
	// adoptErr 是接入方法返回的失败原因；nil 表示接入成功。
	adoptErr error
	// repriceCalls 记录改价方法被调用的次数；一次用户操作最多对应一次改价调用。
	repriceCalls int
	// repriceUserID 记录最近一次改价调用收到的会话用户主键。
	repriceUserID int64
	// repricePurchaseID 记录最近一次改价调用收到的采购单主键。
	repricePurchaseID int64
	// repricePriceCents 记录最近一次改价调用收到的改价目标，单位为分。
	repricePriceCents int64
	// repriceResult 是改价方法返回的结果。
	repriceResult resaleapp.DraftRepriceResult
	// repriceErr 是改价方法返回的失败原因；nil 表示应用层未报错。
	repriceErr error
}

// GetPurchase 记录读取次数后返回预设采购单与预设失败原因。
// ctx、userID 与 purchaseID 由 Handler 原样传入，本替身不发起任何数据库或平台请求。
// 返回值依次是预设采购单与预设失败原因。
func (p *listedItemStubPort) GetPurchase(_ context.Context, _, _ int64) (resaleapp.Purchase, error) {
	p.getPurchaseCalls++
	return p.purchase, p.getPurchaseErr
}

// AdoptListedItem 记录调用次数与入参后返回预设接入结果。
// ctx 由 Handler 原样传入；input 是传输层已完成金额换算与归属填充的应用层入参。
// 返回值依次是预设接入结果与预设失败原因。
func (p *listedItemStubPort) AdoptListedItem(_ context.Context, input resaleapp.AdoptListedItemInput) (resaleapp.AdoptListedItemResult, error) {
	p.adoptCalls++
	p.adoptInput = input
	return p.adoptResult, p.adoptErr
}

// RepriceListedItem 记录调用次数与三个定位参数后返回预设改价结果。
// ctx 由 Handler 原样传入；userID 是会话用户，purchaseID 是采购单主键，newPriceCents 是改价目标（单位：分）。
// 返回值依次是预设改价结果与预设失败原因；本替身不发起任何平台请求，也绝不重试。
func (p *listedItemStubPort) RepriceListedItem(_ context.Context, userID, purchaseID, newPriceCents int64) (resaleapp.DraftRepriceResult, error) {
	p.repriceCalls++
	p.repriceUserID = userID
	p.repricePurchaseID = purchaseID
	p.repricePriceCents = newPriceCents
	return p.repriceResult, p.repriceErr
}

// AddCandidateWithImages 显式拒绝附图录入：本替身没有图片读取端口，任何调用都视为测试失败。
//
// 项目治理要求 nil 嵌入的替身必须显式补实现而不是靠方法提升满足编译：
// 附图录入一旦被意外调用就说明被测 Handler 越界，nil 嵌入会让它静默通过而不是立刻失败。
func (p *listedItemStubPort) AddCandidateWithImages(_ context.Context, _ int64, _ string, _ []int64) (resaleapp.CandidateWithDuplicates, error) {
	panic("listedItemStubPort 不得被调用附图候选录入")
}

// listedItemPurchaseOnlyPort 是只具备采购单读取能力的转卖端口替身。
//
// 它刻意不实现接入与改价两个方法：真实组合根未装配老商品能力时，传输层的窄端口断言必须失败并落固定文案，
// 而不是先读采购单再在方法调用处崩溃。计数字段因此必须始终保持 0，一旦被调用就说明处理顺序被调换。
type listedItemPurchaseOnlyPort struct {
	// ResalePort 提供替身未显式实现的其余转卖用例；保持 nil 表示调用即视为测试失败。
	ResalePort
	// getPurchaseCalls 记录采购单读取方法被调用的次数；端口断言必须让它保持 0。
	getPurchaseCalls int
	// purchase 是采购单读取方法返回的采购单事实。
	purchase resaleapp.Purchase
	// getPurchaseErr 是采购单读取方法返回的失败原因。
	getPurchaseErr error
}

// GetPurchase 记录读取次数后返回预设采购单与预设失败原因。
// ctx、userID 与 purchaseID 由 Handler 原样传入，本替身不发起任何数据库或平台请求。
// 返回值依次是预设采购单与预设失败原因。
func (p *listedItemPurchaseOnlyPort) GetPurchase(_ context.Context, _, _ int64) (resaleapp.Purchase, error) {
	p.getPurchaseCalls++
	return p.purchase, p.getPurchaseErr
}

// AddCandidateWithImages 显式拒绝附图录入：本替身只验证采购单读取与端口断言，不得被候选录入触达。
//
// 理由与 listedItemStubPort 相同：nil 嵌入会让越界调用静默通过，显式实现才能把它变成立刻失败。
func (p *listedItemPurchaseOnlyPort) AddCandidateWithImages(_ context.Context, _ int64, _ string, _ []int64) (resaleapp.CandidateWithDuplicates, error) {
	panic("listedItemPurchaseOnlyPort 不得被调用附图候选录入")
}

// listedItemPurchaseFixture 构造改价路径可用的采购单事实：已上架、带平台商品标识、上架账号属于管理员。
// purchaseID 是采购单主键；返回值是可安全通过状态与归属校验的采购单事实。
func listedItemPurchaseFixture(purchaseID int64) resaleapp.Purchase {
	return resaleapp.Purchase{
		ID: purchaseID, UserID: 1, Title: "二手显示器", Category: "数码",
		Status: "listed", ListedCookieID: "acc1", ListedItemID: "item-listed-1",
	}
}

// decodeListedItemErrorEnvelope 校验状态码并解码统一错误信封。
// t 是当前用例；recorder 是被测 Handler 的响应；wantStatus 是期望状态码。
// 返回值是解码后的信封键值，供调用方逐字核对文案。
func decodeListedItemErrorEnvelope(t *testing.T, recorder *httptest.ResponseRecorder, wantStatus int) map[string]any {
	t.Helper()
	if recorder.Code != wantStatus {
		t.Fatalf("状态码不符合预期: status=%d want=%d body=%s", recorder.Code, wantStatus, recorder.Body.String())
	}
	// envelope 保存解码后的统一错误信封。
	var envelope map[string]any
	// decodeErr 保存 Unmarshal 调用的失败原因。
	if decodeErr := json.Unmarshal(recorder.Body.Bytes(), &envelope); decodeErr != nil {
		t.Fatalf("解码统一错误信封失败: %v body=%s", decodeErr, recorder.Body.String())
	}
	// code、codeOK 分别是信封里的机器可读错误码与它是否存在。
	code, codeOK := envelope["code"].(string)
	if !codeOK || code == "" {
		t.Fatalf("统一错误信封必须携带非空 code: body=%s", recorder.Body.String())
	}
	// messageOK 记录信封里的面向用户文案是否存在；逐字文案核对由调用方完成。
	messageOK := false
	// messageValue 是信封里面向用户文案字段的原始取值。
	if messageValue, isString := envelope["message"].(string); isString && messageValue != "" {
		messageOK = true
	}
	if !messageOK {
		t.Fatalf("统一错误信封必须携带非空 message: body=%s", recorder.Body.String())
	}
	return envelope
}

// assertListedItemErrorMessage 校验状态码与逐字文案，并确认响应体不回显被包装的原始错误文本。
// t 是当前用例；recorder 是被测 Handler 的响应；wantStatus 是期望状态码；wantMessage 是期望的逐字文案；
// leakedFragments 是绝不允许出现在响应体里的原始错误片段。
func assertListedItemErrorMessage(t *testing.T, recorder *httptest.ResponseRecorder, wantStatus int, wantMessage string, leakedFragments ...string) {
	t.Helper()
	// envelope 保存解码后的统一错误信封。
	envelope := decodeListedItemErrorEnvelope(t, recorder, wantStatus)
	if envelope["message"] != wantMessage {
		t.Fatalf("错误文案必须逐字等于固定文案: got=%v want=%q body=%s", envelope["message"], wantMessage, recorder.Body.String())
	}
	// body 是当前响应体文本，用于原始错误片段泄漏检查。
	body := recorder.Body.String()
	// fragment 是当前检查的原始错误片段。
	for _, fragment := range leakedFragments {
		if strings.Contains(body, fragment) {
			t.Fatalf("响应体不得回显原始错误片段 %q: body=%s", fragment, body)
		}
	}
}

// assertListedItemJSONFields 校验响应 JSON 的字段名集合与契约逐字一致，多一个或少一个都算失败。
// t 是当前用例；recorder 是被测 Handler 的响应；wantStatus 是期望状态码；wantFields 是契约要求的全部字段名。
// 返回值是解码后的原始字段集合，保留原始 JSON 以便逐字核对空数组。
func assertListedItemJSONFields(t *testing.T, recorder *httptest.ResponseRecorder, wantStatus int, wantFields ...string) map[string]json.RawMessage {
	t.Helper()
	if recorder.Code != wantStatus {
		t.Fatalf("状态码不符合预期: status=%d want=%d body=%s", recorder.Code, wantStatus, recorder.Body.String())
	}
	// fields 保存解码后的原始字段集合。
	fields := map[string]json.RawMessage{}
	// decodeErr 保存 Unmarshal 调用的失败原因。
	if decodeErr := json.Unmarshal(recorder.Body.Bytes(), &fields); decodeErr != nil {
		t.Fatalf("解码响应字段失败: %v body=%s", decodeErr, recorder.Body.String())
	}
	if len(fields) != len(wantFields) {
		t.Fatalf("响应字段数量必须与契约一致: got=%d want=%d body=%s", len(fields), len(wantFields), recorder.Body.String())
	}
	// name 是当前核对的契约字段名。
	for _, name := range wantFields {
		// exists 记录当前契约字段名是否出现在响应里。
		if _, exists := fields[name]; !exists {
			t.Fatalf("响应缺少契约字段 %q: body=%s", name, recorder.Body.String())
		}
	}
	return fields
}

// TestRepriceResaleListedItemReadsPurchaseBeforePrice 验证采购单读取排在金额解析之前。
//
// 采购单不存在时该请求在语义上就是「目标不存在」，无论请求体里的金额文本是否可解析都必须落 404。
// 一旦金额解析抢先落 400，调用方就会去修一个根本不存在的目标的金额格式，而真正该修的是采购单定位。
func TestRepriceResaleListedItemReadsPurchaseBeforePrice(t *testing.T) {
	// srv、_、cleanup 分别是测试 HTTP 服务、数据库与资源释放函数。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// stub 是接管全部转卖调用的端口替身；采购单读取固定失败。
	stub := &listedItemStubPort{getPurchaseErr: resaleapp.ErrPurchaseNotFound}
	srv.applications.resale = stub
	// recorder 保存改价 Handler 的 HTTP 响应。
	recorder := httptest.NewRecorder()
	// request 是金额文本不可解析但已二次确认的改价请求。
	request := resaleDirectRequest(http.MethodPost, "/api/v1/resale/purchases/404/reprice",
		strings.NewReader(`{"price":"abc","confirm":true}`), map[string]string{"purchase_id": "404"}, true)
	srv.repriceResaleListedItem(recorder, request)
	assertListedItemErrorMessage(t, recorder, http.StatusNotFound, "采购单不存在", "金额格式错误")
	if stub.getPurchaseCalls != 1 {
		t.Fatalf("采购单读取必须恰好发生一次: calls=%d", stub.getPurchaseCalls)
	}
	if stub.repriceCalls != 0 {
		t.Fatalf("采购单不存在时不得发起改价调用: calls=%d", stub.repriceCalls)
	}
}

// TestRepriceResaleListedItemChecksPortBeforeReadingPurchase 验证端口断言排在读采购单之前。
//
// 应用端口未装配老商品能力时它就是缺少方法的动态类型，先读采购单会在随后的方法调用处崩溃，
// 而崩溃会逃逸成契约里不存在的 500。因此端口断言必须先失败并落 502 固定文案，采购单读取一次都不能发生。
func TestRepriceResaleListedItemChecksPortBeforeReadingPurchase(t *testing.T) {
	// srv、_、cleanup 分别是测试 HTTP 服务、数据库与资源释放函数。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// stub 是刻意缺少老商品接入与改价能力的端口替身；它本身仍可读采购单。
	stub := &listedItemPurchaseOnlyPort{purchase: listedItemPurchaseFixture(7)}
	srv.applications.resale = stub
	// recorder 保存改价 Handler 的 HTTP 响应。
	recorder := httptest.NewRecorder()
	// request 是金额与二次确认都合法的改价请求。
	request := resaleDirectRequest(http.MethodPost, "/api/v1/resale/purchases/7/reprice",
		strings.NewReader(`{"price":"150.00","confirm":true}`), map[string]string{"purchase_id": "7"}, true)
	srv.repriceResaleListedItem(recorder, request)
	assertListedItemErrorMessage(t, recorder, http.StatusBadGateway, resaleListedRepricePortMissingMessage)
	if stub.getPurchaseCalls != 0 {
		t.Fatalf("端口未装配时不得读取采购单: calls=%d", stub.getPurchaseCalls)
	}
}

// TestAdoptResaleListedItemPortMissingIsInternalError 验证接入能力未装配时落 500 固定文案。
//
// 接入全程零平台请求，因此不存在「上游不可用」这一档：端口缺失属于服务端装配问题，只能落 500，
// 落 502 会让前端提示稍后重试，而装配问题重试毫无意义。
func TestAdoptResaleListedItemPortMissingIsInternalError(t *testing.T) {
	// srv、_、cleanup 分别是测试 HTTP 服务、数据库与资源释放函数。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// stub 是刻意缺少老商品接入与改价能力的端口替身。
	stub := &listedItemPurchaseOnlyPort{}
	srv.applications.resale = stub
	// recorder 保存接入 Handler 的 HTTP 响应。
	recorder := httptest.NewRecorder()
	// request 是归属当前用户且已确认发货门禁变更的接入请求。
	request := resaleDirectRequest(http.MethodPost, "/api/v1/resale/listed-items/adoptions",
		strings.NewReader(`{"cookie_id":"acc1","item_id":"item-listed-1","buy_price":"100.00","confirm_physical_shipment":true}`), nil, true)
	srv.adoptResaleListedItem(recorder, request)
	assertListedItemErrorMessage(t, recorder, http.StatusInternalServerError, resaleAdoptionPortMissingMessage)
	if stub.getPurchaseCalls != 0 {
		t.Fatalf("接入端点不得读取采购单: calls=%d", stub.getPurchaseCalls)
	}
}

// TestAdoptResaleListedItemChecksOwnershipBeforeApplication 验证账号归属校验排在应用层调用之前。
//
// 归属校验一旦后置，调用方就能拿别人的账号为自己的商品建单，让别人的发货门禁判定被悄悄改写。
// 因此越权请求必须零应用层调用，且响应不得带出任何采购单事实。
func TestAdoptResaleListedItemChecksOwnershipBeforeApplication(t *testing.T) {
	// srv、store、cleanup 分别是测试 HTTP 服务、数据库仓储聚合入口与资源释放函数。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 是夹具写入使用的无取消上下文。
	ctx := context.Background()
	// created、createErr 保存第二个用户的创建结果与失败原因。
	created, createErr := store.Users.Create(ctx, "listed-item-other", "listed-item-other@example.com", "memberpw")
	if createErr != nil || !created {
		t.Fatalf("创建第二个用户失败: ok=%v err=%v", created, createErr)
	}
	// other、otherErr 保存第二个用户与读取失败原因。
	other, otherErr := store.Users.GetByUsername(ctx, "listed-item-other")
	if otherErr != nil {
		t.Fatalf("读取第二个用户失败: %v", otherErr)
	}
	// saveErr 保存为第二个用户建立账号的失败原因。
	if saveErr := store.Cookies.Save(ctx, "acc-listed-other", "placeholder-cookie-value", other.ID); saveErr != nil {
		t.Fatalf("创建他人账号失败: %v", saveErr)
	}
	// stub 是接管全部转卖调用的端口替身。
	stub := &listedItemStubPort{}
	srv.applications.resale = stub
	// recorder 保存接入 Handler 的 HTTP 响应。
	recorder := httptest.NewRecorder()
	// request 是指向他人账号的接入请求。
	request := resaleDirectRequest(http.MethodPost, "/api/v1/resale/listed-items/adoptions",
		strings.NewReader(`{"cookie_id":"acc-listed-other","item_id":"item-listed-1","buy_price":"100.00","confirm_physical_shipment":true}`), nil, true)
	srv.adoptResaleListedItem(recorder, request)
	assertListedItemErrorMessage(t, recorder, http.StatusForbidden, "无权限操作该账号")
	if stub.adoptCalls != 0 {
		t.Fatalf("归属校验失败时不得调用应用层接入: calls=%d", stub.adoptCalls)
	}
}

// TestRepriceResaleListedItemRejectsUnconfirmedRequest 验证缺少二次确认时落 400 且零改价调用。
//
// 改价会真实降低平台在售价格，缺少确认就执行等于允许一次隐式触发的真实降价。
func TestRepriceResaleListedItemRejectsUnconfirmedRequest(t *testing.T) {
	// srv、_、cleanup 分别是测试 HTTP 服务、数据库与资源释放函数。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// stub 是接管全部转卖调用的端口替身；采购单存在且上架账号属于当前用户。
	stub := &listedItemStubPort{purchase: listedItemPurchaseFixture(7)}
	srv.applications.resale = stub
	// recorder 保存改价 Handler 的 HTTP 响应。
	recorder := httptest.NewRecorder()
	// request 是缺少二次确认的改价请求。
	request := resaleDirectRequest(http.MethodPost, "/api/v1/resale/purchases/7/reprice",
		strings.NewReader(`{"price":"150.00","confirm":false}`), map[string]string{"purchase_id": "7"}, true)
	srv.repriceResaleListedItem(recorder, request)
	assertListedItemErrorMessage(t, recorder, http.StatusBadRequest, "改价必须二次确认")
	if stub.repriceCalls != 0 {
		t.Fatalf("缺少二次确认时不得发起改价调用: calls=%d", stub.repriceCalls)
	}
}

// TestRepriceResaleListedItemKeepsSuccessWhenAuditWriteFails 验证平台已确认生效时即使审计失败也返回 200。
//
// 判据是生效价非零且错误链里没有不确定哨兵。把「已生效」翻成错误状态码会让使用者以为价格没改而再点一次，
// 从而对同一件商品发出第二次真实降价；审计缺失只能在原因里显式告知需要补记，不能改变成功语义。
func TestRepriceResaleListedItemKeepsSuccessWhenAuditWriteFails(t *testing.T) {
	// srv、_、cleanup 分别是测试 HTTP 服务、数据库与资源释放函数。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// stub 是接管全部转卖调用的端口替身；平台已确认生效但审计写入失败。
	stub := &listedItemStubPort{purchase: listedItemPurchaseFixture(7), repriceErr: errors.New("写入改价审计事件失败")}
	stub.repriceResult = resaleapp.DraftRepriceResult{
		BeforePriceCents: 16900, AppliedPriceCents: 15000, FloorPriceCents: 11000, Reason: "平台已确认降价",
	}
	srv.applications.resale = stub
	// recorder 保存改价 Handler 的 HTTP 响应。
	recorder := httptest.NewRecorder()
	// request 是已二次确认的改价请求。
	request := resaleDirectRequest(http.MethodPost, "/api/v1/resale/purchases/7/reprice",
		strings.NewReader(`{"price":"150.00","confirm":true}`), map[string]string{"purchase_id": "7"}, true)
	srv.repriceResaleListedItem(recorder, request)
	assertListedItemJSONFields(t, recorder, http.StatusOK,
		"purchase_id", "before_price", "applied_price", "floor_price", "skipped", "reason")
	// response 保存解码后的老商品改价响应 DTO。
	var response resaleListedItemRepriceResponse
	// decodeErr 保存 Unmarshal 调用的失败原因。
	if decodeErr := json.Unmarshal(recorder.Body.Bytes(), &response); decodeErr != nil {
		t.Fatalf("解码老商品改价响应失败: %v body=%s", decodeErr, recorder.Body.String())
	}
	if response.PurchaseID != 7 || response.BeforePrice != "169.00" || response.AppliedPrice != "150.00" ||
		response.FloorPrice != "110.00" || response.Skipped {
		t.Fatalf("改价成功响应不符合预期: %+v", response)
	}
	if response.Reason != "平台已确认降价"+resaleRepriceAuditMissingSuffix {
		t.Fatalf("审计缺失时原因必须追加补记说明: reason=%q", response.Reason)
	}
	if stub.repriceCalls != 1 || stub.repricePriceCents != 15000 || stub.repricePurchaseID != 7 || stub.repriceUserID != 1 {
		t.Fatalf("一次改价操作必须恰好对应一次改价调用: calls=%d target=%d purchase=%d user=%d",
			stub.repriceCalls, stub.repricePriceCents, stub.repricePurchaseID, stub.repriceUserID)
	}
}

// TestRepriceResaleListedItemRejectsUncertainPlatformResult 验证生效价非零但错误链含不确定哨兵时落 409。
//
// 不确定意味着平台可能已执行也可能没执行，永久禁止自动重放；把它当成功会让使用者以为价格已降到位。
func TestRepriceResaleListedItemRejectsUncertainPlatformResult(t *testing.T) {
	// srv、_、cleanup 分别是测试 HTTP 服务、数据库与资源释放函数。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// stub 是接管全部转卖调用的端口替身；生效价非零但错误链带不确定哨兵。
	stub := &listedItemStubPort{purchase: listedItemPurchaseFixture(7),
		repriceErr: fmt.Errorf("%w：平台未给出改价前售价", resaleapp.ErrRepriceUncertain)}
	stub.repriceResult = resaleapp.DraftRepriceResult{
		AppliedPriceCents: 15000, FloorPriceCents: 11000, Reason: "平台改价结果不确定，永久禁止自动重放",
	}
	srv.applications.resale = stub
	// recorder 保存改价 Handler 的 HTTP 响应。
	recorder := httptest.NewRecorder()
	// request 是已二次确认的改价请求。
	request := resaleDirectRequest(http.MethodPost, "/api/v1/resale/purchases/7/reprice",
		strings.NewReader(`{"price":"150.00","confirm":true}`), map[string]string{"purchase_id": "7"}, true)
	srv.repriceResaleListedItem(recorder, request)
	assertListedItemErrorMessage(t, recorder, http.StatusConflict, "改价结果不确定，需人工核对", "平台未给出改价前售价")
}

// TestRepriceResaleListedItemFallsBackWhenNoAppliedPrice 验证既没报错也没确认生效价时兜底返回 502。
//
// 兜底按失败处理而不是成功：把「没确认生效」翻成成功会让使用者以为价格已经降下来，
// 从而对同一件商品再点一次并发出第二次真实降价。
func TestRepriceResaleListedItemFallsBackWhenNoAppliedPrice(t *testing.T) {
	// srv、_、cleanup 分别是测试 HTTP 服务、数据库与资源释放函数。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// stub 是接管全部转卖调用的端口替身；应用层既没报错也没给出生效价。
	stub := &listedItemStubPort{purchase: listedItemPurchaseFixture(7)}
	stub.repriceResult = resaleapp.DraftRepriceResult{FloorPriceCents: 11000, Reason: "平台未确认生效"}
	srv.applications.resale = stub
	// recorder 保存改价 Handler 的 HTTP 响应。
	recorder := httptest.NewRecorder()
	// request 是已二次确认的改价请求。
	request := resaleDirectRequest(http.MethodPost, "/api/v1/resale/purchases/7/reprice",
		strings.NewReader(`{"price":"150.00","confirm":true}`), map[string]string{"purchase_id": "7"}, true)
	srv.repriceResaleListedItem(recorder, request)
	assertListedItemErrorMessage(t, recorder, http.StatusBadGateway, resaleRepriceFailureMessage)
	if stub.repriceCalls != 1 {
		t.Fatalf("兜底分支必须恰好对应一次改价调用: calls=%d", stub.repriceCalls)
	}
}

// TestRepriceResaleListedItemRejectsMalformedRequests 验证改价端点在发起改价之前拦下格式类输入。
//
// 路径主键非法、请求体损坏与金额不可解析都必须零改价调用：这三类输入一旦走到应用层，
// 要么拿着零值主键去查库，要么把一次注定无效的改价请求发出去。
func TestRepriceResaleListedItemRejectsMalformedRequests(t *testing.T) {
	// cases 保存改价端点必须在发起改价之前拒绝的格式类输入。
	cases := []struct {
		// name 是当前输入的名称。
		name string
		// body 是当前输入使用的请求体文本。
		body string
		// purchaseID 是当前输入使用的路径主键文本。
		purchaseID string
		// wantMessage 是期望的逐字文案。
		wantMessage string
	}{
		{name: "invalid path id", body: `{"price":"150.00","confirm":true}`, purchaseID: "0", wantMessage: "采购单标识无效"},
		{name: "malformed body", body: `{"price":`, purchaseID: "7", wantMessage: "请求格式错误"},
		{name: "unparsable price", body: `{"price":"abc","confirm":true}`, purchaseID: "7", wantMessage: "金额格式错误"},
	}
	// current 是当前遍历到的格式类输入。
	for _, current := range cases {
		t.Run(current.name, func(t *testing.T) {
			// srv、_、cleanup 分别是测试 HTTP 服务、数据库与资源释放函数。
			srv, _, cleanup := newTestServer(t)
			defer cleanup()
			// stub 是接管全部转卖调用的端口替身；采购单存在且上架账号属于当前用户。
			stub := &listedItemStubPort{purchase: listedItemPurchaseFixture(7)}
			srv.applications.resale = stub
			// recorder 保存改价 Handler 的 HTTP 响应。
			recorder := httptest.NewRecorder()
			// request 是当前格式类输入对应的改价请求。
			request := resaleDirectRequest(http.MethodPost, "/api/v1/resale/purchases/"+current.purchaseID+"/reprice",
				strings.NewReader(current.body), map[string]string{"purchase_id": current.purchaseID}, true)
			srv.repriceResaleListedItem(recorder, request)
			assertListedItemErrorMessage(t, recorder, http.StatusBadRequest, current.wantMessage)
			if stub.repriceCalls != 0 {
				t.Fatalf("格式类输入不得发起改价调用: calls=%d", stub.repriceCalls)
			}
		})
	}
}

// TestAdoptResaleListedItemRejectsUnparsableMoney 验证接入金额不可解析时落 400 且零应用层调用。
//
// 金额解析失败原因可能来自底层整数转换，绝不能原样回显：底层文本与使用者无关，
// 也会让调用方误以为换个数字格式再试就能通过格式校验。
func TestAdoptResaleListedItemRejectsUnparsableMoney(t *testing.T) {
	// srv、_、cleanup 分别是测试 HTTP 服务、数据库与资源释放函数。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// stub 是接管全部转卖调用的端口替身。
	stub := &listedItemStubPort{}
	srv.applications.resale = stub
	// recorder 保存接入 Handler 的 HTTP 响应。
	recorder := httptest.NewRecorder()
	// request 是买入价文本不可解析但归属与发货门禁确认都合法的接入请求。
	request := resaleDirectRequest(http.MethodPost, "/api/v1/resale/listed-items/adoptions",
		strings.NewReader(`{"cookie_id":"acc1","item_id":"item-listed-1","buy_price":"abc","confirm_physical_shipment":true}`), nil, true)
	srv.adoptResaleListedItem(recorder, request)
	assertListedItemErrorMessage(t, recorder, http.StatusBadRequest, resaleAdoptionMoneyMessage)
	if stub.adoptCalls != 0 {
		t.Fatalf("金额不可解析时不得调用应用层接入: calls=%d", stub.adoptCalls)
	}
}

// TestAdoptResaleListedItemRejectsMalformedBody 验证接入请求体损坏时落 400 且零应用层调用。
//
// 请求体损坏时应用层会拿到零值 DTO：没有账号与商品标识的接入请求要么落到「标识不能为空」，
// 要么让归属校验拿着空账号去查库，两条路径都不该被走到。
func TestAdoptResaleListedItemRejectsMalformedBody(t *testing.T) {
	// srv、_、cleanup 分别是测试 HTTP 服务、数据库与资源释放函数。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// stub 是接管全部转卖调用的端口替身。
	stub := &listedItemStubPort{}
	srv.applications.resale = stub
	// recorder 保存接入 Handler 的 HTTP 响应。
	recorder := httptest.NewRecorder()
	// request 是请求体被截断的接入请求。
	request := resaleDirectRequest(http.MethodPost, "/api/v1/resale/listed-items/adoptions",
		strings.NewReader(`{"cookie_id":`), nil, true)
	srv.adoptResaleListedItem(recorder, request)
	assertListedItemErrorMessage(t, recorder, http.StatusBadRequest, "请求格式错误")
	if stub.adoptCalls != 0 {
		t.Fatalf("请求体损坏时不得调用应用层接入: calls=%d", stub.adoptCalls)
	}
}

// TestAdoptResaleListedItemReturnsCreatedWithContractFields 验证接入成功落 201 且响应字段与 DTO 逐字一致。
//
// 声明列表为空值时必须序列化成空数组而不是 null：null 会让前端把「没有需要展示的声明」
// 误判成「字段缺失」，进而渲染出与事实相反的提示。
func TestAdoptResaleListedItemReturnsCreatedWithContractFields(t *testing.T) {
	// srv、_、cleanup 分别是测试 HTTP 服务、数据库与资源释放函数。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// stub 是接管全部转卖调用的端口替身；接入成功且声明列表为空值。
	stub := &listedItemStubPort{}
	stub.adoptResult = resaleapp.AdoptListedItemResult{
		Purchase: listedItemPurchaseFixture(77), KnowledgeSyncAvailable: false, Notices: nil,
		SaleRegistrationAvailable: true, ShipmentGateChanged: true,
	}
	srv.applications.resale = stub
	// recorder 保存接入 Handler 的 HTTP 响应。
	recorder := httptest.NewRecorder()
	// request 是归属当前用户、已确认发货门禁变更且金额可解析的接入请求。
	request := resaleDirectRequest(http.MethodPost, "/api/v1/resale/listed-items/adoptions",
		strings.NewReader(`{"cookie_id":"acc1","item_id":"item-listed-1","title":"二手显示器","buy_price":"100.00","buy_shipping":"10.00","confirm_physical_shipment":true}`), nil, true)
	srv.adoptResaleListedItem(recorder, request)
	// fields 保存接入成功响应的原始字段集合，用于逐字核对字段名与空数组。
	fields := assertListedItemJSONFields(t, recorder, http.StatusCreated,
		"purchase", "knowledge_sync_available", "sale_registration_available", "shipment_gate_changed", "notices")
	if string(fields["notices"]) != "[]" {
		t.Fatalf("声明列表为空值时必须序列化成空数组而不是 null: notices=%s", string(fields["notices"]))
	}
	// response 保存解码后的接入响应 DTO。
	var response resaleListedItemAdoptionResponse
	// decodeErr 保存 Unmarshal 调用的失败原因。
	if decodeErr := json.Unmarshal(recorder.Body.Bytes(), &response); decodeErr != nil {
		t.Fatalf("解码接入响应失败: %v body=%s", decodeErr, recorder.Body.String())
	}
	if response.Purchase.ID != 77 || response.Purchase.FloorPrice != "0.00" || response.KnowledgeSyncAvailable ||
		!response.SaleRegistrationAvailable || !response.ShipmentGateChanged || len(response.Notices) != 0 {
		t.Fatalf("接入成功响应不符合预期: %+v", response)
	}
	if stub.adoptCalls != 1 || stub.adoptInput.UserID != 1 || stub.adoptInput.CookieID != "acc1" ||
		stub.adoptInput.ItemID != "item-listed-1" || stub.adoptInput.Title != "二手显示器" ||
		stub.adoptInput.BuyPriceCents != 10000 || stub.adoptInput.BuyShippingCents != 1000 ||
		!stub.adoptInput.ConfirmPhysicalShipment {
		t.Fatalf("接入入参换算不符合预期: %+v", stub.adoptInput)
	}
}

// TestResaleListedItemHandlersContract 用端口替身覆盖老商品接入与老商品改价两个成功响应契约并登记 operationId。
//
// 本场景直接调用 Handler 而不是走完整 Router：真实应用层会为改价发起平台写请求，用替身才能保证契约断言
// 零平台请求、零 AI token、零真实价格改动。两个响应都必须通过 OpenAPI 响应校验并登记 operationId，
// 否则成功覆盖门禁会把这两个 operation 判为缺少真实成功场景。
func TestResaleListedItemHandlersContract(t *testing.T) {
	// srv、_、cleanup 分别是测试 HTTP 服务、当前场景无需读取的存储与资源释放函数。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// stub 是接管全部转卖调用的端口替身：接入成功并带一条必须展示的中文声明，改价由平台确认生效。
	stub := &listedItemStubPort{purchase: listedItemPurchaseFixture(7)}
	stub.adoptResult = resaleapp.AdoptListedItemResult{
		Purchase: listedItemPurchaseFixture(77), KnowledgeSyncAvailable: false,
		SaleRegistrationAvailable: true, ShipmentGateChanged: true,
		Notices: []string{"老商品下架后采购单不会自动变更状态，需要手动置为已放弃"},
	}
	stub.repriceResult = resaleapp.DraftRepriceResult{
		BeforePriceCents: 16900, AppliedPriceCents: 15000, FloorPriceCents: 11000,
		Reason: "平台已确认降价",
	}
	srv.applications.resale = stub
	// adoptRecorder 捕获接入 Handler 的真实响应。
	adoptRecorder := httptest.NewRecorder()
	// adoptRequest 是归属当前用户、已确认发货门禁变更且金额可解析的接入请求。
	adoptRequest := resaleDirectRequest(http.MethodPost, "/api/v1/resale/listed-items/adoptions",
		strings.NewReader(`{"cookie_id":"acc1","item_id":"item-listed-1","title":"二手显示器","buy_price":"100.00","buy_shipping":"10.00","confirm_physical_shipment":true}`), nil, true)
	srv.adoptResaleListedItem(adoptRecorder, adoptRequest)
	assertOpenAPIRecordedSuccessResponse(t, adoptRequest, adoptRecorder)
	assertNoCredentialLeak(t, adoptRecorder.Body.String())
	// repriceRecorder 捕获老商品改价 Handler 的真实响应。
	repriceRecorder := httptest.NewRecorder()
	// repriceRequest 是已二次确认、目标价可解析且路径带采购单主键的改价请求。
	repriceRequest := resaleDirectRequest(http.MethodPost, "/api/v1/resale/purchases/7/reprice",
		strings.NewReader(`{"price":"150.00","confirm":true}`), map[string]string{"purchase_id": "7"}, true)
	srv.repriceResaleListedItem(repriceRecorder, repriceRequest)
	assertOpenAPIRecordedSuccessResponse(t, repriceRequest, repriceRecorder)
	assertNoCredentialLeak(t, repriceRecorder.Body.String())
	if stub.adoptCalls != 1 || stub.repriceCalls != 1 {
		t.Fatalf("两个端点必须各调用端口一次: adopt=%d reprice=%d", stub.adoptCalls, stub.repriceCalls)
	}
}

// TestRepriceResaleListedItemKeepsZeroBeforePriceWithoutSnapshot 验证未取得可信平台快照时改前价格式化为 "0.00"。
//
// "0.00" 表示未取得可信快照而不等于零元：把未取得与零元混为一谈会让前端显示一个从未存在过的价格。
func TestRepriceResaleListedItemKeepsZeroBeforePriceWithoutSnapshot(t *testing.T) {
	// srv、_、cleanup 分别是测试 HTTP 服务、数据库与资源释放函数。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// stub 是接管全部转卖调用的端口替身；生效价非零但写前快照缺失。
	stub := &listedItemStubPort{purchase: listedItemPurchaseFixture(7)}
	stub.repriceResult = resaleapp.DraftRepriceResult{
		AppliedPriceCents: 15000, FloorPriceCents: 11000, Reason: "平台已确认降价",
	}
	srv.applications.resale = stub
	// recorder 保存改价 Handler 的 HTTP 响应。
	recorder := httptest.NewRecorder()
	// request 是已二次确认的改价请求。
	request := resaleDirectRequest(http.MethodPost, "/api/v1/resale/purchases/7/reprice",
		strings.NewReader(`{"price":"150.00","confirm":true}`), map[string]string{"purchase_id": "7"}, true)
	srv.repriceResaleListedItem(recorder, request)
	assertListedItemJSONFields(t, recorder, http.StatusOK,
		"purchase_id", "before_price", "applied_price", "floor_price", "skipped", "reason")
	// response 保存解码后的老商品改价响应 DTO。
	var response resaleListedItemRepriceResponse
	// decodeErr 保存 Unmarshal 调用的失败原因。
	if decodeErr := json.Unmarshal(recorder.Body.Bytes(), &response); decodeErr != nil {
		t.Fatalf("解码老商品改价响应失败: %v body=%s", decodeErr, recorder.Body.String())
	}
	if response.BeforePrice != "0.00" || response.AppliedPrice != "150.00" || response.FloorPrice != "110.00" {
		t.Fatalf("未取得写前快照时金额格式化不符合预期: %+v", response)
	}
}

// TestNewResaleListedItemRepriceResponseFormatsSkippedResult 验证被本地闸门拦下时两个价格都格式化为 "0.00"。
//
// 本地闸门拦下意味着平台零写请求，改前价与生效价都没有可信来源；把它们格式化成非零值
// 等于向调用方暗示平台上存在一个本次调用从未读到过的价格。
func TestNewResaleListedItemRepriceResponseFormatsSkippedResult(t *testing.T) {
	// skipped 是被本地闸门拦下、平台零写请求的改价结果。
	skipped := resaleapp.DraftRepriceResult{
		Skipped: true, FloorPriceCents: 11000, Reason: "改价目标低于冻结底价，未发起平台改价",
	}
	// response 是转换后的老商品改价响应 DTO。
	response := newResaleListedItemRepriceResponse(7, skipped)
	if response.PurchaseID != 7 || response.BeforePrice != "0.00" || response.AppliedPrice != "0.00" ||
		response.FloorPrice != "110.00" || !response.Skipped || response.Reason != skipped.Reason {
		t.Fatalf("本地闸门拦下时金额格式化不符合预期: %+v", response)
	}
}

// TestListedItemHandlersRejectAnonymousRequests 验证两个 Handler 在缺少会话时返回 401 且不触碰应用层。
//
// 直接调用 Handler 时认证中间件不在链上，因此这条防线必须由每个 Handler 自己把住：
// 改价会真实降低平台在售价格，接入会改写他人账号的发货门禁判定，未认证请求一个字节都不许拿到。
func TestListedItemHandlersRejectAnonymousRequests(t *testing.T) {
	// srv、_、cleanup 分别是测试 HTTP 服务、数据库与资源释放函数。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// stub 是接管全部转卖调用的端口替身。
	stub := &listedItemStubPort{}
	srv.applications.resale = stub
	// adoptRecorder 保存接入 Handler 的 HTTP 响应。
	adoptRecorder := httptest.NewRecorder()
	srv.adoptResaleListedItem(adoptRecorder, resaleDirectRequest(http.MethodPost, "/api/v1/resale/listed-items/adoptions",
		strings.NewReader(`{"cookie_id":"acc1","item_id":"item-listed-1","confirm_physical_shipment":true}`), nil, false))
	assertListedItemErrorMessage(t, adoptRecorder, http.StatusUnauthorized, "未授权访问")
	// repriceRecorder 保存改价 Handler 的 HTTP 响应。
	repriceRecorder := httptest.NewRecorder()
	srv.repriceResaleListedItem(repriceRecorder, resaleDirectRequest(http.MethodPost, "/api/v1/resale/purchases/7/reprice",
		strings.NewReader(`{"price":"150.00","confirm":true}`), map[string]string{"purchase_id": "7"}, false))
	assertListedItemErrorMessage(t, repriceRecorder, http.StatusUnauthorized, "未授权访问")
	if stub.adoptCalls != 0 || stub.repriceCalls != 0 || stub.getPurchaseCalls != 0 {
		t.Fatalf("匿名请求不得触碰应用层: adopt=%d reprice=%d get=%d", stub.adoptCalls, stub.repriceCalls, stub.getPurchaseCalls)
	}
}

// TestListedItemPortRejectsUnwiredApplications 验证端口断言在未装配与 nil 接口时安全降级。
//
// 断言看的是动态类型：nil 接口与缺少方法的具体类型都必须失败且不 panic，
// 由调用方落固定文案的错误，而不是让一次类型断言失败演变成进程崩溃。
func TestListedItemPortRejectsUnwiredApplications(t *testing.T) {
	// missingPort、missingOK 是 nil 应用端口的断言结果与断言出的窄端口。
	missingPort, missingOK := listedItemPort(nil)
	if missingOK || missingPort != nil {
		t.Fatalf("nil 应用端口必须断言失败且不返回端口: ok=%v port=%v", missingOK, missingPort)
	}
	// purchaseOnly 是只具备采购单读取能力的端口替身。
	purchaseOnly := &listedItemPurchaseOnlyPort{}
	// purchaseOnlyPort、purchaseOnlyOK 是该替身的断言结果与断言出的窄端口。
	purchaseOnlyPort, purchaseOnlyOK := listedItemPort(purchaseOnly)
	if purchaseOnlyOK || purchaseOnlyPort != nil {
		t.Fatalf("缺少老商品能力的端口必须断言失败: ok=%v port=%v", purchaseOnlyOK, purchaseOnlyPort)
	}
	// wired 是同时具备接入与改价能力的端口替身。
	wired := &listedItemStubPort{}
	// wiredPort、wiredOK 是该替身的断言结果与断言出的窄端口。
	wiredPort, wiredOK := listedItemPort(wired)
	if !wiredOK || wiredPort == nil {
		t.Fatalf("完整端口必须断言成功: ok=%v port=%v", wiredOK, wiredPort)
	}
}

// TestListedItemErrorEnvelopeCarriesContractCode 验证统一错误信封的 code 与状态码口径一致。
//
// 契约只要求 code 与 message 两个必填字段：前端靠 code 做稳定分支，靠 message 做展示，
// 两者缺一或口径漂移都会让同一类失败在不同端点上被渲染成不同提示。
func TestListedItemErrorEnvelopeCarriesContractCode(t *testing.T) {
	// statuses 保存本任务涉及的全部错误状态码。
	statuses := []int{
		http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound,
		http.StatusConflict, http.StatusTooManyRequests, http.StatusBadGateway, http.StatusInternalServerError,
	}
	// status 是当前核对的 HTTP 状态码。
	for _, status := range statuses {
		// recorder 保存当前状态码分支的 HTTP 响应。
		recorder := httptest.NewRecorder()
		// request 是只用于取请求追踪标识的本地请求。
		request := resaleDirectRequest(http.MethodPost, "/api/v1/resale/listed-items/adoptions", nil, nil, true)
		writeErrRequest(recorder, request, status, "固定文案")
		// envelope 保存解码后的统一错误信封。
		envelope := decodeListedItemErrorEnvelope(t, recorder, status)
		if envelope["code"] != httpapi.CodeForStatus(status) {
			t.Fatalf("错误码必须与状态码口径一致: status=%d code=%v want=%q", status, envelope["code"], httpapi.CodeForStatus(status))
		}
		if envelope["message"] != "固定文案" {
			t.Fatalf("错误文案必须原样透出: status=%d message=%v", status, envelope["message"])
		}
	}
}

// TestWriteResaleAdoptionErrorUsesFixedMessages 验证接入端点各分支返回固定文案且不回显原始错误文本。
//
// 接入链路上游会用 fmt.Errorf 包装仓储错误，原样回显会把表名、列名与驱动错误文本带给客户端；
// 409 在语义上是「请求合法但当前事实不允许接入」，既不是输入格式问题也不是服务端故障。
func TestWriteResaleAdoptionErrorUsesFixedMessages(t *testing.T) {
	// cases 保存接入错误映射的全部可观察分支。
	cases := []struct {
		// name 是当前分支的名称。
		name string
		// err 是当前分支的应用层失败原因。
		err error
		// wantStatus 是期望状态码。
		wantStatus int
		// wantMessage 是期望的逐字文案。
		wantMessage string
		// leaked 是绝不允许出现在响应体里的原始错误片段。
		leaked []string
	}{
		{name: "validation", err: &resaleapp.ValidationError{Message: "账号与商品标识不能为空"}, wantStatus: http.StatusBadRequest, wantMessage: "账号与商品标识不能为空"},
		{name: "physical shipment unconfirmed", err: resaleapp.ErrPhysicalShipmentUnconfirmed, wantStatus: http.StatusConflict, wantMessage: "接入后该商品所有订单都需要登记快递单号，请先确认", leaked: []string{"未确认发货单号门禁行为变更"}},
		{name: "already adopted wrapped", err: fmt.Errorf("查询采购单失败: %w", resaleapp.ErrListedItemAlreadyAdopted), wantStatus: http.StatusConflict, wantMessage: "该商品已接入转卖工作台", leaked: []string{"查询采购单失败"}},
		{name: "item not found", err: resaleapp.ErrListedItemNotFound, wantStatus: http.StatusConflict, wantMessage: "本地在售商品不存在或已下架"},
		{name: "multi spec", err: resaleapp.ErrListedItemMultiSpec, wantStatus: http.StatusConflict, wantMessage: "多规格商品不支持接入"},
		{name: "port missing", err: resaleapp.ErrListedItemPortMissing, wantStatus: http.StatusInternalServerError, wantMessage: resaleAdoptionPortMissingMessage, leaked: []string{"老商品接入依赖端口未接入"}},
		{name: "unclassified", err: errors.New("SQL: no such table: resale_purchases"), wantStatus: http.StatusInternalServerError, wantMessage: resaleAdoptionFailureMessage, leaked: []string{"resale_purchases", "no such table"}},
	}
	// current 是当前遍历到的映射分支。
	for _, current := range cases {
		t.Run(current.name, func(t *testing.T) {
			// recorder 保存当前分支的 HTTP 响应。
			recorder := httptest.NewRecorder()
			// request 是接入端点的本地请求，只用于取请求追踪标识。
			request := resaleDirectRequest(http.MethodPost, "/api/v1/resale/listed-items/adoptions", nil, nil, true)
			writeResaleAdoptionError(recorder, request, current.err)
			assertListedItemErrorMessage(t, recorder, current.wantStatus, current.wantMessage, current.leaked...)
		})
	}
}

// TestWriteResaleListedRepriceErrorUsesFixedMessages 验证老商品改价各分支返回固定文案且不回显原始错误文本。
//
// 改价必然依赖上游平台，平台不可用、平台拒绝、凭证不可用与本地收口失败都属于「上游结果不可用」，
// 因此刻意不提供 500 分支；平台原始报错既可能含账号相关内部标识，也会让使用者误以为重试几次就好。
func TestWriteResaleListedRepriceErrorUsesFixedMessages(t *testing.T) {
	// localGate 是平台侧本地闸门事实；它决定 409 响应里透出的具体拦截原因。
	localGate := &resaleapp.RepriceLocalGateError{Kind: resaleapp.RepriceGateNotOnSale, BeforePriceCents: 16900}
	// gateErr 是平台侧本地闸门错误链：哨兵、闸门事实与平台原始错误三者并存。
	gateErr := errors.Join(resaleapp.ErrRepriceLocalGate, localGate, errors.New("platform-raw-gate-text"))
	// cases 保存老商品改价错误映射的全部可观察分支。
	cases := []struct {
		// name 是当前分支的名称。
		name string
		// err 是当前分支的应用层失败原因。
		err error
		// wantStatus 是期望状态码。
		wantStatus int
		// wantMessage 是期望的逐字文案。
		wantMessage string
		// leaked 是绝不允许出现在响应体里的原始错误片段。
		leaked []string
	}{
		{name: "validation", err: &resaleapp.ValidationError{Message: "改价目标金额必须为正，单位为分"}, wantStatus: http.StatusBadRequest, wantMessage: "改价目标金额必须为正，单位为分"},
		{name: "purchase not found", err: resaleapp.ErrPurchaseNotFound, wantStatus: http.StatusNotFound, wantMessage: "采购单不存在"},
		{name: "purchase not listed", err: resaleapp.ErrListedPurchaseNotListed, wantStatus: http.StatusConflict, wantMessage: "采购单已不在已上架状态，不能改价"},
		{name: "item id missing", err: resaleapp.ErrListedItemIDMissing, wantStatus: http.StatusConflict, wantMessage: "采购单缺少平台商品标识，不能改价"},
		{name: "invalid floor", err: resaleapp.ErrListedRepriceInvalidFloor, wantStatus: http.StatusConflict, wantMessage: "冻结底价无效，无法确认成本下限，不能改价", leaked: []string{"冻结底价无效，不能改价"}},
		{name: "floor breach", err: resaleapp.ErrRepriceFloorBreach, wantStatus: http.StatusConflict, wantMessage: "改价目标跌破冻结底价"},
		{name: "not decrease", err: resaleapp.ErrRepriceNotDecrease, wantStatus: http.StatusConflict, wantMessage: "改价目标不低于平台当前售价，本批只做降价"},
		{name: "circuit open", err: resaleapp.ErrRepriceCircuitOpen, wantStatus: http.StatusConflict, wantMessage: "改价已熔断，需人工核对后恢复"},
		{name: "uncertain", err: resaleapp.ErrRepriceUncertain, wantStatus: http.StatusConflict, wantMessage: "改价结果不确定，需人工核对"},
		{name: "platform local gate", err: gateErr, wantStatus: http.StatusConflict, wantMessage: "平台侧本地闸门拦下改价（平台零写请求，价格未变）：商品当前不是在售状态", leaked: []string{"platform-raw-gate-text", "改价在平台侧本地闸门被拦下"}},
		{name: "no floor", err: resaleapp.ErrNoFloor, wantStatus: http.StatusConflict, wantMessage: "无关联采购单，无法确认成本下限，不能改价", leaked: []string{"该商品没有关联采购单"}},
		{name: "rate limited", err: resaleapp.ErrRepriceRateLimited, wantStatus: http.StatusTooManyRequests, wantMessage: "改价频率受限，请稍后再试"},
		{name: "unclassified", err: errors.New("mtop RGV587 risk verification"), wantStatus: http.StatusBadGateway, wantMessage: resaleRepriceFailureMessage, leaked: []string{"RGV587"}},
		{name: "not decrease wins over uncertain", err: errors.Join(resaleapp.ErrRepriceNotDecrease, resaleapp.ErrRepriceUncertain), wantStatus: http.StatusConflict, wantMessage: "改价目标不低于平台当前售价，本批只做降价"},
	}
	// current 是当前遍历到的映射分支。
	for _, current := range cases {
		t.Run(current.name, func(t *testing.T) {
			// recorder 保存当前分支的 HTTP 响应。
			recorder := httptest.NewRecorder()
			// request 是改价端点的本地请求，只用于取请求追踪标识。
			request := resaleDirectRequest(http.MethodPost, "/api/v1/resale/purchases/7/reprice", nil,
				map[string]string{"purchase_id": "7"}, true)
			writeResaleListedRepriceError(recorder, request, current.err)
			assertListedItemErrorMessage(t, recorder, current.wantStatus, current.wantMessage, current.leaked...)
		})
	}
}
