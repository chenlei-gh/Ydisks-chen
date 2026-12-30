package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/auth"
	"xianyu-go/internal/db"
	"xianyu-go/internal/httpapi"
)

// resaleAssistanceTestUserID 是转卖辅助 handler 测试统一使用的登录用户主键；它不对应任何真实用户，
// 只用来证明四个能力传给端口的归属用户来自认证会话而不是请求体。
const resaleAssistanceTestUserID int64 = 1

// resaleAssistanceTestPurchaseID 是契约与错误映射用例统一使用的采购单主键；
// 请求 URL 与注入的路径变量必须写同一个真实值，否则 OpenAPI 路由匹配不会命中任何 operation。
const resaleAssistanceTestPurchaseID int64 = 1

// resaleAssistanceTestImageID 是视觉预填与面单 OCR 用例统一提交的图片库主键；
// 四个能力都不接受外链 URL，图片一律按图片库主键提交。
const resaleAssistanceTestImageID int64 = 1

// resaleAssistanceTestKeyword 是行情去噪用例使用的关键词；它必须与样本夹具里的关键词一致，
// 否则响应里回传的关键词与逐条结论对不上。
const resaleAssistanceTestKeyword = "iPhone 15"

// resaleAssistanceTestLimit 是行情去噪用例提交的单批条数上限；必须落在应用层单批硬上限之内。
const resaleAssistanceTestLimit = 1

// resaleAssistanceLeakProbeText 是端口替身模拟的底层失败原文；它绝不能出现在任何对外响应里。
// 上游原始报错可能带出服务地址、模型名与请求体片段，因此四个错误映射函数都必须改写成固定中文文案。
const resaleAssistanceLeakProbeText = "底层仓储文本不得外泄"

// resaleAssistancePortStub 是转卖辅助窄端口的测试替身，只实现四个 handler 真正调用的方法。
// 它不持有任何模型客户端、图片仓储或样本仓储，因此四个能力在测试里都是零模型调用、零平台请求、零落库。
// 每个方法各自带计数字段：处理顺序断言（401 / 400 / 端口缺失必须先于端口调用）完全依赖这些计数，
// 计数一旦非零就说明 handler 在应当提前返回的分支上继续触碰了应用层。
type resaleAssistancePortStub struct {
	// prefill 是验货视觉预填方法返回的应用层建议。
	prefill resaleapp.InspectionVisionPrefill
	// prefillErr 是验货视觉预填方法模拟的应用错误；nil 表示调用成功。
	prefillErr error
	// prefillCalls 记录验货视觉预填方法被调用的次数。
	prefillCalls int
	// ocr 是面单 OCR 方法返回的应用层建议。
	ocr resaleapp.ShippingLabelOCR
	// ocrErr 是面单 OCR 方法模拟的应用错误；nil 表示调用成功。
	ocrErr error
	// ocrCalls 记录面单 OCR 方法被调用的次数。
	ocrCalls int
	// denoise 是行情去噪方法返回的应用层结论。
	denoise resaleapp.MarketDenoiseResult
	// denoiseErr 是行情去噪方法模拟的应用错误；nil 表示调用成功。
	denoiseErr error
	// denoiseCalls 记录行情去噪方法被调用的次数。
	denoiseCalls int
	// advice 是三档定价建议方法返回的应用层建议。
	advice resaleapp.PricingAdvice
	// adviceErr 是三档定价建议方法模拟的应用错误；nil 表示调用成功。
	adviceErr error
	// adviceCalls 记录三档定价建议方法被调用的次数。
	adviceCalls int
	// gotUserID 记录最近一次收到的归属用户主键，用于证明 userID 来自会话而不是请求体。
	gotUserID int64
	// gotPurchaseID 记录最近一次收到的采购单主键，用于证明路径参数被原样传入端口。
	gotPurchaseID int64
	// gotImageIDs 记录最近一次收到的图片库主键集合，用于证明请求体字段被原样传入端口。
	gotImageIDs []int64
	// gotKeyword 记录最近一次收到的去噪关键词，用于证明请求体字段被原样传入端口。
	gotKeyword string
	// gotLimit 记录最近一次收到的去噪样本条数上限，用于证明请求体字段被原样传入端口。
	gotLimit int
}

// PrefillInspection 记录调用次数与三个定位入参后返回预置的预填建议。
// ctx 由 handler 原样传入；userID 是会话用户，purchaseID 是路径里的采购单主键，imageIDs 是请求体提交的图片库主键。
// 返回值依次是预置建议与预置失败原因；本替身零图片读取、零模型调用、零落库，也不重试。
func (s *resaleAssistancePortStub) PrefillInspection(_ context.Context, userID, purchaseID int64, imageIDs []int64) (resaleapp.InspectionVisionPrefill, error) {
	s.prefillCalls++
	s.gotUserID = userID
	s.gotPurchaseID = purchaseID
	s.gotImageIDs = imageIDs
	return s.prefill, s.prefillErr
}

// RecognizeShippingLabel 记录调用次数与两个入参后返回预置的面单识别建议。
// ctx 由 handler 原样传入；userID 是会话用户，imageIDs 是请求体提交的图片库主键。
// 返回值依次是预置建议与预置失败原因；本替身不读写任何订单，也不改任何发货门禁。
func (s *resaleAssistancePortStub) RecognizeShippingLabel(_ context.Context, userID int64, imageIDs []int64) (resaleapp.ShippingLabelOCR, error) {
	s.ocrCalls++
	s.gotUserID = userID
	s.gotImageIDs = imageIDs
	return s.ocr, s.ocrErr
}

// DenoiseMarketSamples 记录调用次数与三个入参后返回预置的去噪结论。
// ctx 由 handler 原样传入；userID 是归属用户，keyword 是搜索关键词，limit 是本次参与去噪的样本条数上限。
// 返回值依次是预置结论与预置失败原因；本替身零平台请求，不触发任何搜索或翻页。
func (s *resaleAssistancePortStub) DenoiseMarketSamples(_ context.Context, userID int64, keyword string, limit int) (resaleapp.MarketDenoiseResult, error) {
	s.denoiseCalls++
	s.gotUserID = userID
	s.gotKeyword = keyword
	s.gotLimit = limit
	return s.denoise, s.denoiseErr
}

// AdviceForPurchase 记录调用次数与两个定位入参后返回预置的三档定价建议。
// ctx 由 handler 原样传入；userID 是会话用户，purchaseID 是路径里的采购单主键。
// 返回值依次是预置建议与预置失败原因；本替身不改价、不落库，也不发起任何平台请求。
func (s *resaleAssistancePortStub) AdviceForPurchase(_ context.Context, userID, purchaseID int64) (resaleapp.PricingAdvice, error) {
	s.adviceCalls++
	s.gotUserID = userID
	s.gotPurchaseID = purchaseID
	return s.advice, s.adviceErr
}

// newResaleAssistanceHandlerServer 构造只装配了转卖辅助端口的 Server。
// port 为 nil 时模拟四个可选增强能力未接入；返回值是不启动监听、仅供 handler 直接调用的最小 Server，
// 其余端口一律留空，四个 handler 不应触碰它们。
func newResaleAssistanceHandlerServer(port ResaleAssistancePort) *Server {
	// server 是仅注入转卖辅助端口的最小 Server；能力未接入时端口字段保持 nil 接口。
	server := &Server{applications: &ApplicationPorts{resaleAssistance: port}}
	return server
}

// newResaleAssistanceRequest 构造供单个转卖辅助 handler 直接调用的请求，并按需补上认证会话与路径变量。
// 直接调用 handler 时既没有认证中间件也没有路由匹配，这两样必须显式补齐；
// method 与 target 决定请求方法与真实 URL，路径参数必须写真实值而不是模板字面量，
// 否则 OpenAPI 路由器匹配不到任何 operation；body 是请求体文本；
// params 非空时注入 chi 路由上下文；authenticate 为假时模拟缺失会话。
func newResaleAssistanceRequest(method, target, body string, params map[string]string, authenticate bool) *http.Request {
	// request 是尚未注入会话与路径变量的原始请求。
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	// requestContext 是逐层补齐会话与路径变量后的请求上下文。
	requestContext := request.Context()
	if authenticate {
		requestContext = auth.WithSession(requestContext, &db.Session{UserID: resaleAssistanceTestUserID, Username: "admin", IsAdmin: true})
	}
	if len(params) > 0 {
		// routeContext 保存路由匹配阶段本应写入的路径变量。
		routeContext := chi.NewRouteContext()
		// name、value 分别是当前路径变量的名称与取值。
		for name, value := range params {
			routeContext.URLParams.Add(name, value)
		}
		requestContext = context.WithValue(requestContext, chi.RouteCtxKey, routeContext)
	}
	return request.WithContext(requestContext)
}

// assertResaleAssistanceErrorEnvelope 断言响应体是统一错误信封并返回其中的中文文案。
// t 是当前测试；recorder 是 handler 写出的响应记录器；wantStatus 是期望的 HTTP 状态码。
// 统一信封的 code 必须由状态码经 httpapi.CodeForStatus 推导，且不得出现 detail / msg / error / success 这类别名。
func assertResaleAssistanceErrorEnvelope(t *testing.T, recorder *httptest.ResponseRecorder, wantStatus int) string {
	t.Helper()
	if recorder.Code != wantStatus {
		t.Fatalf("状态码应为 %d，实际=%d body=%s", wantStatus, recorder.Code, recorder.Body.String())
	}
	// payload 是解码后的统一错误信封。
	var payload map[string]any
	// decodeErr 保存解码失败原因。
	if decodeErr := json.Unmarshal(recorder.Body.Bytes(), &payload); decodeErr != nil {
		t.Fatalf("错误信封无法解码: %v body=%s", decodeErr, recorder.Body.String())
	}
	// wantCode 是该状态码对应的稳定机器可读错误码。
	wantCode := httpapi.CodeForStatus(wantStatus)
	if payload["code"] != wantCode {
		t.Fatalf("错误信封 code 应为 %s，实际=%v body=%s", wantCode, payload["code"], recorder.Body.String())
	}
	// message 是面向使用者的中文文案，必须存在且非空。
	message, isString := payload["message"].(string)
	if !isString || message == "" {
		t.Fatalf("错误信封缺少 message: body=%s", recorder.Body.String())
	}
	// alias 是统一错误信封禁止出现的兼容别名。
	for _, alias := range []string{"detail", "msg", "error", "success"} {
		// exists 表示该兼容别名是否仍出现在统一错误信封里；出现即说明写入路径退化到旧别名。
		if _, exists := payload[alias]; exists {
			t.Fatalf("错误信封出现了被禁止的别名字段 %s: body=%s", alias, recorder.Body.String())
		}
	}
	return message
}

// assertResaleAssistanceRawField 断言响应 JSON 里指定字段的原始文本恰好等于期望的归一化字面量。
// t 是当前测试；body 是 handler 写出的响应字节；field 是待检查的字段名；want 是期望的原始 JSON 文本。
// 用原始文本而不是解码后的值：解码会把 JSON null 变成 nil 接口值，与「字段缺失」难以区分。
func assertResaleAssistanceRawField(t *testing.T, body []byte, field, want string) {
	t.Helper()
	// rawFields 保存响应里每个字段的原始 JSON 文本。
	rawFields := map[string]json.RawMessage{}
	// decodeErr 保存解码失败原因。
	if decodeErr := json.Unmarshal(body, &rawFields); decodeErr != nil {
		t.Fatalf("响应无法解码: %v body=%s", decodeErr, string(body))
	}
	// raw、exists 分别是该字段的原始 JSON 文本与该字段是否存在。
	raw, exists := rawFields[field]
	if !exists {
		t.Fatalf("响应缺少字段 %s: %s", field, string(body))
	}
	if string(raw) != want {
		t.Fatalf("字段 %s 归一化结果应为 %s，实际=%s body=%s", field, want, string(raw), string(body))
	}
}

// resaleAssistanceMarketSampleFixture 返回一条字段齐全的已落库行情样本。
// 主键必须为正：响应里的样本必然已落库，前端「录入候选池」靠主键定位使用者点选的那一条；
// 金额单位为分，运费为 0 且 FreeShipping 为真表示包邮。
func resaleAssistanceMarketSampleFixture() resaleapp.MarketSample {
	// sample 是本次去噪响应里原样回传的单条已落库样本，不含任何卖家凭证。
	sample := resaleapp.MarketSample{
		ID: 101, UserID: resaleAssistanceTestUserID, Keyword: resaleAssistanceTestKeyword,
		Category: "手机", ItemID: "item-101", Title: "iPhone 15 128G 国行",
		PriceCents: 450000, ShippingCents: 0, FreeShipping: true,
		WantCount: 12, SoldCount: 3, ConditionText: "几乎全新",
		SellerID: "seller-101", DetailURL: "https://example.invalid/items/101",
		ImageURL:      "https://example.invalid/items/101.png",
		SampledAtUnix: 1700000000, CreatedAtUnix: 1700000001,
	}
	return sample
}

// resaleAssistanceBandFixture 返回一个状态为 ok 的保守经验分位区间。
// 状态取值只能是 ok / insufficient / low_confidence / all_noise，契约用 enum 约束，其它取值会让响应校验失败；
// 只有 ok 状态下三个金额才有意义，相对宽度必须落在应用层可接受的最大相对宽度之内。
func resaleAssistanceBandFixture() resaleapp.ConformalPriceBand {
	// band 是基于去噪后有效样本计算出的单批保守区间，金额单位为分。
	band := resaleapp.ConformalPriceBand{
		Status:           resaleapp.ConformalStatusOK,
		ValidSamples:     8,
		LowerCents:       430000,
		UpperCents:       470000,
		MedianCents:      450000,
		RelativeWidthBps: 888,
	}
	return band
}

// resaleAssistancePrefillFixture 返回一份带合法置信标记的验货视觉预填建议。
// 置信标记取值只能是 high / medium / low：契约用 enum 约束，任何其它取值都会让响应校验失败；
// IsPrefillSuggestion 为真表示它永远只是预填建议，不构成验货结论。
func resaleAssistancePrefillFixture() resaleapp.InspectionVisionPrefill {
	// prefill 是端口替身返回的预填建议，不含任何通过或不通过字段。
	prefill := resaleapp.InspectionVisionPrefill{
		Appearance:          "机身背面可见一处划痕",
		SuspectedDefects:    "屏幕右上角疑似划痕",
		Accessories:         "包装盒、充电线",
		SerialNo:            "F2LZN0ABCD",
		Confidence:          map[string]string{"appearance": "high", "suspected_defects": "medium", "serial_no": "low"},
		Notes:               []string{"序列号需人工抄录核对"},
		IsPrefillSuggestion: true,
	}
	return prefill
}

// resaleAssistanceOCRFixture 返回一份带合法置信标记的面单识别建议。
// 置信标记取值只能是 high / medium / low；IsSuggestion 为真表示它只回填表单草稿，
// 永远不是已提交的发货事实，也不解除任何发货门禁。
func resaleAssistanceOCRFixture() resaleapp.ShippingLabelOCR {
	// ocr 是端口替身返回的面单识别建议，不含任何已提交或已确认字段。
	ocr := resaleapp.ShippingLabelOCR{
		TrackingNo:   "SF1234567890",
		Carrier:      "顺丰速运",
		Confidence:   map[string]string{"tracking_no": "high", "carrier": "medium"},
		Notes:        []string{"单号末位可能识别有误，请人工核对"},
		IsSuggestion: true,
	}
	return ocr
}

// resaleAssistanceDenoiseFixture 返回一份至少含一条逐条结论的行情去噪结果。
// Results 至少一条且样本字段齐全：空结果会让「与入参逐条对应」这条响应契约失去可校验的形状；
// KeptCount 与 DroppedCount 必须与 Results 逐条对应。
func resaleAssistanceDenoiseFixture() resaleapp.MarketDenoiseResult {
	// result 是端口替身返回的去噪结论；未降级时 DegradedReason 为空串。
	result := resaleapp.MarketDenoiseResult{
		Keyword: resaleAssistanceTestKeyword,
		Results: []resaleapp.DenoiseSampleResult{{
			Sample: resaleAssistanceMarketSampleFixture(),
			Keep:   true,
			Reason: "",
		}},
		KeptCount:      1,
		DroppedCount:   0,
		Degraded:       false,
		DegradedReason: "",
		Band:           resaleAssistanceBandFixture(),
		Notes:          []string{"去噪结论仅供人工复核"},
	}
	return result
}

// resaleAssistanceAdviceFixture 返回一份行情区间状态为 ok 的三档定价建议。
// BandStatus 取值只能是 ok / insufficient / low_confidence / all_noise；任何一档都不得低于冻结底价。
func resaleAssistanceAdviceFixture() resaleapp.PricingAdvice {
	// advice 是端口替身返回的三档建议，金额单位一律为分。
	advice := resaleapp.PricingAdvice{
		PurchaseID:       resaleAssistanceTestPurchaseID,
		FloorCents:       400000,
		ListPriceCents:   495000,
		TargetPriceCents: 450000,
		MarketLowerCents: 430000,
		MarketUpperCents: 470000,
		BandStatus:       resaleapp.ConformalStatusOK,
		Notes:            []string{"挂牌价已预留砍价缓冲"},
	}
	return advice
}

// TestResaleAssistanceHandlersContract 用端口替身覆盖转卖辅助四个成功响应契约并登记 operationId。
//
// 本场景直接调用 handler 而不是走完整 Router：真实应用层会读取图片字节并调用管理员配置的上游视觉模型，
// 用替身才能保证契约断言零模型调用、零 token、零平台请求、零落库。
// 四个响应都必须通过 OpenAPI 响应校验并登记 operationId，否则成功覆盖门禁会判它们缺少真实成功场景。
// 路径参数必须写成真实值：契约校验内部用 OpenAPI 路由器匹配请求，模板字面量匹配不到任何 operation。
func TestResaleAssistanceHandlersContract(t *testing.T) {
	// stub 是预置了四个能力结果的端口替身；四个方法都不触达任何真实上游服务。
	stub := &resaleAssistancePortStub{
		prefill: resaleAssistancePrefillFixture(),
		ocr:     resaleAssistanceOCRFixture(),
		denoise: resaleAssistanceDenoiseFixture(),
		advice:  resaleAssistanceAdviceFixture(),
	}
	// server 是只装配该替身的最小 Server。
	server := newResaleAssistanceHandlerServer(stub)
	// prefillRecorder 捕获验货视觉预填 handler 的真实响应。
	prefillRecorder := httptest.NewRecorder()
	// prefillRequest 提交一张图片库主键并定位真实采购单路径；替身不读取图片，因此零模型调用。
	prefillRequest := newResaleAssistanceRequest(http.MethodPost,
		"/api/v1/resale/purchases/1/inspections/prefill-vision", `{"image_ids":[1]}`,
		map[string]string{"purchase_id": "1"}, true)
	server.prefillResaleInspectionVision(prefillRecorder, prefillRequest)
	assertOpenAPIRecordedSuccessResponse(t, prefillRequest, prefillRecorder)
	// ocrRecorder 捕获面单 OCR handler 的真实响应。
	ocrRecorder := httptest.NewRecorder()
	// ocrRequest 只提交图片库主键，不带运单号或承运商；替身不读写任何订单。
	ocrRequest := newResaleAssistanceRequest(http.MethodPost,
		"/api/v1/resale/shipping-labels/ocr", `{"image_ids":[1]}`, nil, true)
	server.recognizeResaleShippingLabel(ocrRecorder, ocrRequest)
	assertOpenAPIRecordedSuccessResponse(t, ocrRequest, ocrRecorder)
	// denoiseRecorder 捕获行情去噪 handler 的真实响应。
	denoiseRecorder := httptest.NewRecorder()
	// denoiseRequest 只按关键词读已落库样本；替身零平台请求，不触发任何搜索或翻页。
	denoiseRequest := newResaleAssistanceRequest(http.MethodPost,
		"/api/v1/resale/market/samples/denoise", `{"keyword":"iPhone 15","limit":1}`, nil, true)
	server.denoiseResaleMarketSamples(denoiseRecorder, denoiseRequest)
	assertOpenAPIRecordedSuccessResponse(t, denoiseRequest, denoiseRecorder)
	// adviceRecorder 捕获三档定价建议 handler 的真实响应。
	adviceRecorder := httptest.NewRecorder()
	// adviceRequest 刻意提交不合法 JSON：该端点的全部输入只有路径里的采购单主键，
	// 刻意不解析请求体，因此调用方无法通过请求体覆盖任何金额；本用例把这条设计锁成可执行断言。
	adviceRequest := newResaleAssistanceRequest(http.MethodPost,
		"/api/v1/resale/purchases/1/pricing-advice", "not-json",
		map[string]string{"purchase_id": "1"}, true)
	server.adviseResalePricing(adviceRecorder, adviceRequest)
	assertOpenAPIRecordedSuccessResponse(t, adviceRequest, adviceRecorder)
	if stub.prefillCalls != 1 || stub.ocrCalls != 1 || stub.denoiseCalls != 1 || stub.adviceCalls != 1 {
		t.Fatalf("四个端点必须各调用端口恰好一次: prefill=%d ocr=%d denoise=%d advice=%d",
			stub.prefillCalls, stub.ocrCalls, stub.denoiseCalls, stub.adviceCalls)
	}
}

// TestResaleAssistancePortsMissing 验证四个可选增强能力未装配时各自落固定状态码而不是 panic。
//
// 四个状态码刻意互不相同：视觉预填与面单 OCR 必然依赖管理员配置的上游视觉模型，能力不可用与上游不可用
// 对前端是同一种「本次没拿到结果」的状态，因此归入 502；去噪与定价只读本地事实、零上游依赖，
// 端口缺失的真实原因是本地装配问题，报成网关错误会误导排查方向，因此落 500。
func TestResaleAssistancePortsMissing(t *testing.T) {
	// server 是未注入转卖辅助端口的最小 Server。
	server := newResaleAssistanceHandlerServer(nil)
	// cases 保存四个端点各自的请求构造参数与期望状态码；端口判空排在请求体解析之后，因此请求体必须是合法 JSON。
	cases := []struct {
		// name 是子测试名称。
		name string
		// hand 是待直接调用的 handler。
		hand http.HandlerFunc
		// target 是构造请求使用的真实路径。
		target string
		// body 是请求体文本；定价建议端点不解析请求体，因此留空。
		body string
		// params 是需要注入的路径变量；无路径参数的端点为 nil。
		params map[string]string
		// wantStatus 是期望的 HTTP 状态码。
		wantStatus int
		// wantMessage 是期望的固定中文文案。
		wantMessage string
	}{
		{
			name: "验货视觉预填", hand: server.prefillResaleInspectionVision,
			target: "/api/v1/resale/purchases/1/inspections/prefill-vision", body: `{"image_ids":[1]}`,
			params:     map[string]string{"purchase_id": "1"},
			wantStatus: http.StatusBadGateway, wantMessage: resaleVisionPrefillPortMissingMessage,
		},
		{
			name: "面单 OCR", hand: server.recognizeResaleShippingLabel,
			target: "/api/v1/resale/shipping-labels/ocr", body: `{"image_ids":[1]}`,
			params:     nil,
			wantStatus: http.StatusBadGateway, wantMessage: resaleShippingLabelOCRPortMissingMessage,
		},
		{
			name: "行情去噪", hand: server.denoiseResaleMarketSamples,
			target: "/api/v1/resale/market/samples/denoise", body: `{"keyword":"iPhone 15","limit":1}`,
			params:     nil,
			wantStatus: http.StatusInternalServerError, wantMessage: resaleMarketDenoisePortMissingMessage,
		},
		{
			name: "三档定价建议", hand: server.adviseResalePricing,
			target: "/api/v1/resale/purchases/1/pricing-advice", body: "",
			params:     map[string]string{"purchase_id": "1"},
			wantStatus: http.StatusInternalServerError, wantMessage: resalePricingAdvicePortMissingMessage,
		},
	}
	// testCase 是当前子测试。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			testCase.hand(recorder, newResaleAssistanceRequest(http.MethodPost, testCase.target, testCase.body, testCase.params, true))
			// message 是从统一错误信封解出的对外文案，必须等于该端点声明的固定提示。
			if message := assertResaleAssistanceErrorEnvelope(t, recorder, testCase.wantStatus); message != testCase.wantMessage {
				t.Fatalf("端口缺失文案不符: %s", message)
			}
		})
	}
}

// TestResaleAssistanceHandlersRejectAnonymousRequests 验证四个端点在缺少会话时一律 401 且端口零调用。
//
// 四个能力都按用户归属：没有会话就没有业务身份，该分支必须先于任何端口调用与任何图片、采购单读取，
// 否则未认证请求可以用别人的预算消耗模型调用，或探测某个采购单与图片是否存在。
func TestResaleAssistanceHandlersRejectAnonymousRequests(t *testing.T) {
	// stub 是端口替身；401 分支必须在触碰端口之前返回，四个计数器必须全部保持 0。
	stub := &resaleAssistancePortStub{
		prefill: resaleAssistancePrefillFixture(),
		ocr:     resaleAssistanceOCRFixture(),
		denoise: resaleAssistanceDenoiseFixture(),
		advice:  resaleAssistanceAdviceFixture(),
	}
	// server 是只装配该替身的最小 Server。
	server := newResaleAssistanceHandlerServer(stub)
	// cases 保存四个端点的请求构造参数；请求体全部合法，用来证明 401 与请求体内容无关。
	cases := []struct {
		// name 是子测试名称。
		name string
		// hand 是待直接调用的 handler。
		hand http.HandlerFunc
		// target 是构造请求使用的真实路径。
		target string
		// body 是合法形状的请求体文本。
		body string
		// params 是需要注入的路径变量；无路径参数的端点为 nil。
		params map[string]string
	}{
		{
			name: "验货视觉预填", hand: server.prefillResaleInspectionVision,
			target: "/api/v1/resale/purchases/1/inspections/prefill-vision", body: `{"image_ids":[1]}`,
			params: map[string]string{"purchase_id": "1"},
		},
		{
			name: "面单 OCR", hand: server.recognizeResaleShippingLabel,
			target: "/api/v1/resale/shipping-labels/ocr", body: `{"image_ids":[1]}`,
			params: nil,
		},
		{
			name: "行情去噪", hand: server.denoiseResaleMarketSamples,
			target: "/api/v1/resale/market/samples/denoise", body: `{"keyword":"iPhone 15","limit":1}`,
			params: nil,
		},
		{
			name: "三档定价建议", hand: server.adviseResalePricing,
			target: "/api/v1/resale/purchases/1/pricing-advice", body: `{"floor_cents":1}`,
			params: map[string]string{"purchase_id": "1"},
		},
	}
	// testCase 是当前子测试。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			testCase.hand(recorder, newResaleAssistanceRequest(http.MethodPost, testCase.target, testCase.body, testCase.params, false))
			// message 是从统一错误信封解出的对外文案，缺失会话时必须是固定的未授权提示。
			if message := assertResaleAssistanceErrorEnvelope(t, recorder, http.StatusUnauthorized); message != resaleAssistanceUnauthorizedMessage {
				t.Fatalf("401 文案不符: %s", message)
			}
		})
	}
	if stub.prefillCalls != 0 || stub.ocrCalls != 0 || stub.denoiseCalls != 0 || stub.adviceCalls != 0 {
		t.Fatalf("缺失会话时端口不应被调用: prefill=%d ocr=%d denoise=%d advice=%d",
			stub.prefillCalls, stub.ocrCalls, stub.denoiseCalls, stub.adviceCalls)
	}
}

// TestResaleVisionPrefillErrorMapping 验证验货视觉预填端点自己的错误映射函数。
//
// 映射口径：输入校验失败 400；图片不存在或不归属 404；采购单不存在或不归属 404；其余一律 502。
// 本端点必然经过一次上游视觉模型调用，未配置视觉模型、配置读取失败、上游超时或响应不合规都属于「上游没给出可用结果」。
func TestResaleVisionPrefillErrorMapping(t *testing.T) {
	// cases 保存应用错误到期望状态码与期望文案的对应关系；四条分支都必须真实可达。
	cases := []struct {
		// name 是子测试名称。
		name string
		// err 是端口返回的应用错误。
		err error
		// wantStatus 是期望的 HTTP 状态码。
		wantStatus int
		// wantMessage 是期望的对外中文文案。
		wantMessage string
	}{
		{"输入校验失败", &resaleapp.ValidationError{Message: "验货图片至少提供一张图片"}, http.StatusBadRequest, "验货图片至少提供一张图片"},
		{"图片不存在", resaleapp.ErrImageNotFound, http.StatusNotFound, "图片不存在"},
		{"采购单不存在", resaleapp.ErrPurchaseNotFound, http.StatusNotFound, "采购单不存在"},
		{"未分类失败", errors.New(resaleAssistanceLeakProbeText), http.StatusBadGateway, "验货视觉预填失败，请稍后重试"},
	}
	// testCase 是当前子测试。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// stub 是预置了该错误的端口替身。
			stub := &resaleAssistancePortStub{prefillErr: testCase.err}
			// server 是只装配该替身的最小 Server。
			server := newResaleAssistanceHandlerServer(stub)
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			server.prefillResaleInspectionVision(recorder, newResaleAssistanceRequest(http.MethodPost,
				"/api/v1/resale/purchases/1/inspections/prefill-vision", `{"image_ids":[1]}`,
				map[string]string{"purchase_id": "1"}, true))
			// message 是从统一错误信封解出的对外文案，必须等于该分支声明的固定文案。
			if message := assertResaleAssistanceErrorEnvelope(t, recorder, testCase.wantStatus); message != testCase.wantMessage {
				t.Fatalf("文案应为 %s，实际=%s", testCase.wantMessage, message)
			}
			if strings.Contains(recorder.Body.String(), resaleAssistanceLeakProbeText) {
				t.Fatalf("错误响应回显了底层文本: %s", recorder.Body.String())
			}
			if stub.prefillCalls != 1 {
				t.Fatalf("错误映射分支必须恰好调用端口一次，实际=%d", stub.prefillCalls)
			}
		})
	}
}

// TestResaleShippingLabelOCRErrorMapping 验证面单 OCR 端点自己的错误映射函数。
//
// 映射口径与视觉预填一致（400 / 404 / 502），但本端点没有采购单定位，因此不存在「采购单不存在」这条 404 分支：
// 采购单哨兵必须落到 502，否则调用方会误以为本端点也按采购单归属校验。
func TestResaleShippingLabelOCRErrorMapping(t *testing.T) {
	// cases 保存应用错误到期望状态码与期望文案的对应关系；采购单哨兵那一行专门锁定「无采购单 404 分支」。
	cases := []struct {
		// name 是子测试名称。
		name string
		// err 是端口返回的应用错误。
		err error
		// wantStatus 是期望的 HTTP 状态码。
		wantStatus int
		// wantMessage 是期望的对外中文文案。
		wantMessage string
	}{
		{"输入校验失败", &resaleapp.ValidationError{Message: "面单图片至少提供一张图片"}, http.StatusBadRequest, "面单图片至少提供一张图片"},
		{"图片不存在", resaleapp.ErrImageNotFound, http.StatusNotFound, "图片不存在"},
		{"采购单哨兵无 404 分支", resaleapp.ErrPurchaseNotFound, http.StatusBadGateway, "面单识别失败，请稍后重试"},
		{"未分类失败", errors.New(resaleAssistanceLeakProbeText), http.StatusBadGateway, "面单识别失败，请稍后重试"},
	}
	// testCase 是当前子测试。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// stub 是预置了该错误的端口替身。
			stub := &resaleAssistancePortStub{ocrErr: testCase.err}
			// server 是只装配该替身的最小 Server。
			server := newResaleAssistanceHandlerServer(stub)
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			server.recognizeResaleShippingLabel(recorder, newResaleAssistanceRequest(http.MethodPost,
				"/api/v1/resale/shipping-labels/ocr", `{"image_ids":[1]}`, nil, true))
			// message 是从统一错误信封解出的对外文案，必须等于该分支声明的固定文案。
			if message := assertResaleAssistanceErrorEnvelope(t, recorder, testCase.wantStatus); message != testCase.wantMessage {
				t.Fatalf("文案应为 %s，实际=%s", testCase.wantMessage, message)
			}
			if strings.Contains(recorder.Body.String(), resaleAssistanceLeakProbeText) {
				t.Fatalf("错误响应回显了底层文本: %s", recorder.Body.String())
			}
			if stub.ocrCalls != 1 {
				t.Fatalf("错误映射分支必须恰好调用端口一次，实际=%d", stub.ocrCalls)
			}
		})
	}
}

// TestResaleMarketDenoiseErrorMapping 验证行情去噪端点自己的错误映射函数。
//
// 映射口径只有两条：输入校验失败 400（关键词为空或超长、limit 超出单批硬上限）；其余一律 502。
// 本端点零平台请求，但读库失败可能发生在样本仓储或模型端口，归入 502 能把「本地读取失败」与「参数非法」明确区分开。
func TestResaleMarketDenoiseErrorMapping(t *testing.T) {
	// cases 保存应用错误到期望状态码与期望文案的对应关系；本端点刻意没有任何 404 分支。
	cases := []struct {
		// name 是子测试名称。
		name string
		// err 是端口返回的应用错误。
		err error
		// wantStatus 是期望的 HTTP 状态码。
		wantStatus int
		// wantMessage 是期望的对外中文文案。
		wantMessage string
	}{
		{"输入校验失败", &resaleapp.ValidationError{Message: "单次行情去噪最多 30 条样本"}, http.StatusBadRequest, "单次行情去噪最多 30 条样本"},
		{"图片哨兵无 404 分支", resaleapp.ErrImageNotFound, http.StatusBadGateway, "行情去噪校准失败，请稍后重试"},
		{"未分类失败", errors.New(resaleAssistanceLeakProbeText), http.StatusBadGateway, "行情去噪校准失败，请稍后重试"},
	}
	// testCase 是当前子测试。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// stub 是预置了该错误的端口替身。
			stub := &resaleAssistancePortStub{denoiseErr: testCase.err}
			// server 是只装配该替身的最小 Server。
			server := newResaleAssistanceHandlerServer(stub)
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			server.denoiseResaleMarketSamples(recorder, newResaleAssistanceRequest(http.MethodPost,
				"/api/v1/resale/market/samples/denoise", `{"keyword":"iPhone 15","limit":1}`, nil, true))
			// message 是从统一错误信封解出的对外文案，必须等于该分支声明的固定文案。
			if message := assertResaleAssistanceErrorEnvelope(t, recorder, testCase.wantStatus); message != testCase.wantMessage {
				t.Fatalf("文案应为 %s，实际=%s", testCase.wantMessage, message)
			}
			if strings.Contains(recorder.Body.String(), resaleAssistanceLeakProbeText) {
				t.Fatalf("错误响应回显了底层文本: %s", recorder.Body.String())
			}
			if stub.denoiseCalls != 1 {
				t.Fatalf("错误映射分支必须恰好调用端口一次，实际=%d", stub.denoiseCalls)
			}
		})
	}
}

// TestResalePricingAdviceErrorMapping 验证三档定价建议端点自己的错误映射函数。
//
// 映射口径：输入校验失败 400（成本参数无效，费率之和达到或超过 100% 时底价方程无解）；
// 采购单不存在或不归属 404；其余一律 502。本端点零平台请求、不改价、不落库。
func TestResalePricingAdviceErrorMapping(t *testing.T) {
	// cases 保存应用错误到期望状态码与期望文案的对应关系；本端点刻意没有图片 404 分支。
	cases := []struct {
		// name 是子测试名称。
		name string
		// err 是端口返回的应用错误。
		err error
		// wantStatus 是期望的 HTTP 状态码。
		wantStatus int
		// wantMessage 是期望的对外中文文案。
		wantMessage string
	}{
		{"输入校验失败", &resaleapp.ValidationError{Message: "成本参数无效：平台服务费率与退货损耗率之和必须小于 100%"}, http.StatusBadRequest, "成本参数无效：平台服务费率与退货损耗率之和必须小于 100%"},
		{"采购单不存在", resaleapp.ErrPurchaseNotFound, http.StatusNotFound, "采购单不存在"},
		{"图片哨兵无 404 分支", resaleapp.ErrImageNotFound, http.StatusBadGateway, "三档定价建议生成失败，请稍后重试"},
		{"未分类失败", errors.New(resaleAssistanceLeakProbeText), http.StatusBadGateway, "三档定价建议生成失败，请稍后重试"},
	}
	// testCase 是当前子测试。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// stub 是预置了该错误的端口替身。
			stub := &resaleAssistancePortStub{adviceErr: testCase.err}
			// server 是只装配该替身的最小 Server。
			server := newResaleAssistanceHandlerServer(stub)
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			server.adviseResalePricing(recorder, newResaleAssistanceRequest(http.MethodPost,
				"/api/v1/resale/purchases/1/pricing-advice", "", map[string]string{"purchase_id": "1"}, true))
			// message 是从统一错误信封解出的对外文案，必须等于该分支声明的固定文案。
			if message := assertResaleAssistanceErrorEnvelope(t, recorder, testCase.wantStatus); message != testCase.wantMessage {
				t.Fatalf("文案应为 %s，实际=%s", testCase.wantMessage, message)
			}
			if strings.Contains(recorder.Body.String(), resaleAssistanceLeakProbeText) {
				t.Fatalf("错误响应回显了底层文本: %s", recorder.Body.String())
			}
			if stub.adviceCalls != 1 {
				t.Fatalf("错误映射分支必须恰好调用端口一次，实际=%d", stub.adviceCalls)
			}
		})
	}
}

// TestResaleAssistanceHandlersRejectMalformedBody 验证三个解析请求体的端点在请求体损坏时返回 400 且端口零调用。
//
// 请求体损坏时应用层会拿到零值 DTO：视觉预填与面单 OCR 会因此读到空图片集合，去噪会因此读到空关键词，
// 三者都必须先被传输层拦下，绝不允许把一次注定无效的模型调用或样本读取发出去。
// 定价建议端点刻意不解析请求体，因此不在本用例范围内。
func TestResaleAssistanceHandlersRejectMalformedBody(t *testing.T) {
	// stub 是端口替身；400 分支必须在触碰端口之前返回，四个计数器必须全部保持 0。
	stub := &resaleAssistancePortStub{}
	// server 是只装配该替身的最小 Server。
	server := newResaleAssistanceHandlerServer(stub)
	// cases 保存三个解析请求体的端点及其路径变量。
	cases := []struct {
		// name 是子测试名称。
		name string
		// hand 是待直接调用的 handler。
		hand http.HandlerFunc
		// target 是构造请求使用的真实路径。
		target string
		// params 是需要注入的路径变量；无路径参数的端点为 nil。
		params map[string]string
	}{
		{
			name: "验货视觉预填", hand: server.prefillResaleInspectionVision,
			target: "/api/v1/resale/purchases/1/inspections/prefill-vision",
			params: map[string]string{"purchase_id": "1"},
		},
		{
			name: "面单 OCR", hand: server.recognizeResaleShippingLabel,
			target: "/api/v1/resale/shipping-labels/ocr",
			params: nil,
		},
		{
			name: "行情去噪", hand: server.denoiseResaleMarketSamples,
			target: "/api/v1/resale/market/samples/denoise",
			params: nil,
		},
	}
	// testCase 是当前子测试。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			testCase.hand(recorder, newResaleAssistanceRequest(http.MethodPost, testCase.target, "not-json", testCase.params, true))
			// message 是从统一错误信封解出的对外文案，必须是固定的请求格式错误提示，不得回显解码器细节。
			if message := assertResaleAssistanceErrorEnvelope(t, recorder, http.StatusBadRequest); message != resaleAssistanceMalformedBodyMessage {
				t.Fatalf("畸形请求体文案不符: %s", message)
			}
		})
	}
	if stub.prefillCalls != 0 || stub.ocrCalls != 0 || stub.denoiseCalls != 0 || stub.adviceCalls != 0 {
		t.Fatalf("畸形请求体时端口不应被调用: prefill=%d ocr=%d denoise=%d advice=%d",
			stub.prefillCalls, stub.ocrCalls, stub.denoiseCalls, stub.adviceCalls)
	}
}

// TestResaleAssistanceHandlersRejectInvalidPurchaseID 验证两个带采购单路径的端点在主键非法时返回 400 且端口零调用。
//
// 主键非法时应用层会拿着零值主键去查库：既可能误读到别人的采购单，也可能在视觉预填里把图片读一遍，
// 因此传输层必须在触碰端口之前拦下。
func TestResaleAssistanceHandlersRejectInvalidPurchaseID(t *testing.T) {
	// stub 是端口替身；400 分支必须在触碰端口之前返回，四个计数器必须全部保持 0。
	stub := &resaleAssistancePortStub{}
	// server 是只装配该替身的最小 Server。
	server := newResaleAssistanceHandlerServer(stub)
	// cases 保存两个带采购单路径的端点。
	cases := []struct {
		// name 是子测试名称。
		name string
		// hand 是待直接调用的 handler。
		hand http.HandlerFunc
		// target 是构造请求使用的真实路径，路径里同样写非法主键。
		target string
		// body 是合法形状的请求体文本；定价建议端点不解析请求体，因此留空。
		body string
	}{
		{
			name: "验货视觉预填", hand: server.prefillResaleInspectionVision,
			target: "/api/v1/resale/purchases/abc/inspections/prefill-vision", body: `{"image_ids":[1]}`,
		},
		{
			name: "三档定价建议", hand: server.adviseResalePricing,
			target: "/api/v1/resale/purchases/abc/pricing-advice", body: "",
		},
	}
	// testCase 是当前子测试。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			testCase.hand(recorder, newResaleAssistanceRequest(http.MethodPost, testCase.target, testCase.body,
				map[string]string{"purchase_id": "abc"}, true))
			// message 是从统一错误信封解出的对外文案，必须是固定的采购单标识无效提示。
			if message := assertResaleAssistanceErrorEnvelope(t, recorder, http.StatusBadRequest); message != "采购单标识无效" {
				t.Fatalf("非法路径主键文案不符: %s", message)
			}
		})
	}
	if stub.prefillCalls != 0 || stub.ocrCalls != 0 || stub.denoiseCalls != 0 || stub.adviceCalls != 0 {
		t.Fatalf("非法路径主键时端口不应被调用: prefill=%d ocr=%d denoise=%d advice=%d",
			stub.prefillCalls, stub.ocrCalls, stub.denoiseCalls, stub.adviceCalls)
	}
}

// TestResaleAssistanceResponsesNormalizeNilCollections 验证应用层返回 nil 集合时响应 JSON 归一化为 {} 与 []。
//
// 应用层已把集合收敛为非 nil，但传输层仍必须兜底：一旦 null 泄漏到 array / object 契约，
// 前端会把它当成「没有数据」而与「字段缺失」混淆，OpenAPI 响应校验也会直接失败。
func TestResaleAssistanceResponsesNormalizeNilCollections(t *testing.T) {
	// stub 刻意让四个结果的 Confidence、Notes 与 Results 全部保持 nil，只保留必须非空的标量与建议标记。
	stub := &resaleAssistancePortStub{
		prefill: resaleapp.InspectionVisionPrefill{IsPrefillSuggestion: true},
		ocr:     resaleapp.ShippingLabelOCR{IsSuggestion: true},
		denoise: resaleapp.MarketDenoiseResult{Keyword: resaleAssistanceTestKeyword, Band: resaleAssistanceBandFixture()},
		advice:  resaleapp.PricingAdvice{PurchaseID: resaleAssistanceTestPurchaseID, BandStatus: resaleapp.ConformalStatusOK},
	}
	// server 是只装配该替身的最小 Server。
	server := newResaleAssistanceHandlerServer(stub)
	// prefillRecorder 捕获验货视觉预填 handler 的响应。
	prefillRecorder := httptest.NewRecorder()
	server.prefillResaleInspectionVision(prefillRecorder, newResaleAssistanceRequest(http.MethodPost,
		"/api/v1/resale/purchases/1/inspections/prefill-vision", `{"image_ids":[1]}`,
		map[string]string{"purchase_id": "1"}, true))
	if prefillRecorder.Code != http.StatusOK {
		t.Fatalf("验货视觉预填归一化用例状态码应为 200，实际=%d body=%s", prefillRecorder.Code, prefillRecorder.Body.String())
	}
	assertResaleAssistanceRawField(t, prefillRecorder.Body.Bytes(), "confidence", "{}")
	assertResaleAssistanceRawField(t, prefillRecorder.Body.Bytes(), "notes", "[]")
	// ocrRecorder 捕获面单 OCR handler 的响应。
	ocrRecorder := httptest.NewRecorder()
	server.recognizeResaleShippingLabel(ocrRecorder, newResaleAssistanceRequest(http.MethodPost,
		"/api/v1/resale/shipping-labels/ocr", `{"image_ids":[1]}`, nil, true))
	if ocrRecorder.Code != http.StatusOK {
		t.Fatalf("面单 OCR 归一化用例状态码应为 200，实际=%d body=%s", ocrRecorder.Code, ocrRecorder.Body.String())
	}
	assertResaleAssistanceRawField(t, ocrRecorder.Body.Bytes(), "confidence", "{}")
	assertResaleAssistanceRawField(t, ocrRecorder.Body.Bytes(), "notes", "[]")
	// denoiseRecorder 捕获行情去噪 handler 的响应。
	denoiseRecorder := httptest.NewRecorder()
	server.denoiseResaleMarketSamples(denoiseRecorder, newResaleAssistanceRequest(http.MethodPost,
		"/api/v1/resale/market/samples/denoise", `{"keyword":"iPhone 15","limit":1}`, nil, true))
	if denoiseRecorder.Code != http.StatusOK {
		t.Fatalf("行情去噪归一化用例状态码应为 200，实际=%d body=%s", denoiseRecorder.Code, denoiseRecorder.Body.String())
	}
	assertResaleAssistanceRawField(t, denoiseRecorder.Body.Bytes(), "results", "[]")
	assertResaleAssistanceRawField(t, denoiseRecorder.Body.Bytes(), "notes", "[]")
	// adviceRecorder 捕获三档定价建议 handler 的响应。
	adviceRecorder := httptest.NewRecorder()
	server.adviseResalePricing(adviceRecorder, newResaleAssistanceRequest(http.MethodPost,
		"/api/v1/resale/purchases/1/pricing-advice", "", map[string]string{"purchase_id": "1"}, true))
	if adviceRecorder.Code != http.StatusOK {
		t.Fatalf("三档定价建议归一化用例状态码应为 200，实际=%d body=%s", adviceRecorder.Code, adviceRecorder.Body.String())
	}
	assertResaleAssistanceRawField(t, adviceRecorder.Body.Bytes(), "notes", "[]")
}

// TestResaleAssistanceHandlersUseSessionUserID 验证四个端点传给端口的归属用户主键来自认证会话。
//
// userID 绝不能从请求体读取：否则调用方可以冒充他人读取采购单与图片事实，或用别人的预算消耗模型调用。
// 本用例刻意在请求体里塞入一个与 session 不同的 user_id，证明它被完全忽略；同时核对路径主键、
// 图片主键、关键词与条数上限被原样传入端口，没有被传输层改写。
func TestResaleAssistanceHandlersUseSessionUserID(t *testing.T) {
	// stub 是预置了四个能力结果的端口替身；每次调用都会覆盖最近一次收到的入参。
	stub := &resaleAssistancePortStub{
		prefill: resaleAssistancePrefillFixture(),
		ocr:     resaleAssistanceOCRFixture(),
		denoise: resaleAssistanceDenoiseFixture(),
		advice:  resaleAssistanceAdviceFixture(),
	}
	// server 是只装配该替身的最小 Server。
	server := newResaleAssistanceHandlerServer(stub)
	// prefillRecorder 捕获验货视觉预填 handler 的响应。
	prefillRecorder := httptest.NewRecorder()
	server.prefillResaleInspectionVision(prefillRecorder, newResaleAssistanceRequest(http.MethodPost,
		"/api/v1/resale/purchases/1/inspections/prefill-vision", `{"image_ids":[1],"user_id":999}`,
		map[string]string{"purchase_id": "1"}, true))
	if prefillRecorder.Code != http.StatusOK {
		t.Fatalf("验货视觉预填状态码应为 200，实际=%d body=%s", prefillRecorder.Code, prefillRecorder.Body.String())
	}
	if stub.gotUserID != resaleAssistanceTestUserID || stub.gotPurchaseID != resaleAssistanceTestPurchaseID {
		t.Fatalf("视觉预填归属入参不符: user=%d purchase=%d", stub.gotUserID, stub.gotPurchaseID)
	}
	if len(stub.gotImageIDs) != 1 || stub.gotImageIDs[0] != resaleAssistanceTestImageID {
		t.Fatalf("视觉预填图片主键不符: %v", stub.gotImageIDs)
	}
	// ocrRecorder 捕获面单 OCR handler 的响应。
	ocrRecorder := httptest.NewRecorder()
	server.recognizeResaleShippingLabel(ocrRecorder, newResaleAssistanceRequest(http.MethodPost,
		"/api/v1/resale/shipping-labels/ocr", `{"image_ids":[1],"user_id":999}`, nil, true))
	if ocrRecorder.Code != http.StatusOK {
		t.Fatalf("面单 OCR 状态码应为 200，实际=%d body=%s", ocrRecorder.Code, ocrRecorder.Body.String())
	}
	if stub.gotUserID != resaleAssistanceTestUserID {
		t.Fatalf("面单 OCR 归属用户不符: user=%d", stub.gotUserID)
	}
	if len(stub.gotImageIDs) != 1 || stub.gotImageIDs[0] != resaleAssistanceTestImageID {
		t.Fatalf("面单 OCR 图片主键不符: %v", stub.gotImageIDs)
	}
	// denoiseRecorder 捕获行情去噪 handler 的响应。
	denoiseRecorder := httptest.NewRecorder()
	server.denoiseResaleMarketSamples(denoiseRecorder, newResaleAssistanceRequest(http.MethodPost,
		"/api/v1/resale/market/samples/denoise", `{"keyword":"iPhone 15","limit":1,"user_id":999}`, nil, true))
	if denoiseRecorder.Code != http.StatusOK {
		t.Fatalf("行情去噪状态码应为 200，实际=%d body=%s", denoiseRecorder.Code, denoiseRecorder.Body.String())
	}
	if stub.gotUserID != resaleAssistanceTestUserID {
		t.Fatalf("行情去噪归属用户不符: user=%d", stub.gotUserID)
	}
	if stub.gotKeyword != resaleAssistanceTestKeyword || stub.gotLimit != resaleAssistanceTestLimit {
		t.Fatalf("行情去噪入参不符: keyword=%s limit=%d", stub.gotKeyword, stub.gotLimit)
	}
	// adviceRecorder 捕获三档定价建议 handler 的响应。
	adviceRecorder := httptest.NewRecorder()
	server.adviseResalePricing(adviceRecorder, newResaleAssistanceRequest(http.MethodPost,
		"/api/v1/resale/purchases/1/pricing-advice", `{"user_id":999}`,
		map[string]string{"purchase_id": "1"}, true))
	if adviceRecorder.Code != http.StatusOK {
		t.Fatalf("三档定价建议状态码应为 200，实际=%d body=%s", adviceRecorder.Code, adviceRecorder.Body.String())
	}
	if stub.gotUserID != resaleAssistanceTestUserID || stub.gotPurchaseID != resaleAssistanceTestPurchaseID {
		t.Fatalf("定价建议归属入参不符: user=%d purchase=%d", stub.gotUserID, stub.gotPurchaseID)
	}
}
