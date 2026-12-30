package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
)

// resaleReconcilePortStub 是对账窄端口的测试替身，只实现五个 handler 真正调用的四个方法。
// 它不持有任何数据库或平台客户端，因此契约断言零落库、零平台请求。
// 每个方法各自带计数字段：处理顺序断言（401 / 400 / 端口缺失必须先于端口调用）完全依赖这些计数。
type resaleReconcilePortStub struct {
	// enabled 是读取开关方法返回的预置状态。
	enabled bool
	// enabledErr 是读取开关方法模拟的存储错误；nil 表示读取成功。
	enabledErr error
	// getEnabledCalls 记录读取开关方法被调用的次数。
	getEnabledCalls int
	// setEnabledErr 是写入开关方法模拟的存储错误；nil 表示写入成功。
	setEnabledErr error
	// setEnabledCalls 记录写入开关方法被调用的次数。
	setEnabledCalls int
	// gotSetEnabled 记录最近一次写入开关收到的目标状态，用于证明请求体布尔值被原样传入端口。
	gotSetEnabled bool
	// cases 是列表方法返回的预置待办集合；nil 用来验证空结果序列化为 []。
	cases []resaleapp.ReconcileCase
	// casesErr 是列表方法模拟的应用错误；nil 表示读取成功。
	casesErr error
	// listCalls 记录列表方法被调用的次数。
	listCalls int
	// gotStatusFilter 记录最近一次列表收到的状态过滤，用于证明默认值与白名单透传。
	gotStatusFilter string
	// updatedCase 是结案方法返回的预置最新待办。
	updatedCase resaleapp.ReconcileCase
	// updateErr 是结案方法模拟的应用错误；nil 表示更新成功。
	updateErr error
	// updateCalls 记录结案方法被调用的次数。
	updateCalls int
	// gotCaseID 记录最近一次结案收到的待办主键，用于证明路径参数被原样传入端口。
	gotCaseID int64
	// gotTargetStatus 记录最近一次结案收到的目标终态，用于证明请求体字段被原样传入端口。
	gotTargetStatus string
	// gotUserID 记录最近一次任意方法收到的归属用户主键，用于证明 userID 来自会话而不是请求体。
	gotUserID int64
}

// GetReconcileEnabled 记录调用次数与归属用户后返回预置开关状态。
// ctx 由 handler 原样传入；userID 是会话用户。返回值依次是预置状态与预置失败原因。
func (s *resaleReconcilePortStub) GetReconcileEnabled(_ context.Context, userID int64) (bool, error) {
	s.getEnabledCalls++
	s.gotUserID = userID
	return s.enabled, s.enabledErr
}

// SetReconcileEnabled 记录调用次数、归属用户与目标状态后返回预置写入结果。
// ctx 由 handler 原样传入；userID 是会话用户，enabled 是请求体显式提交的布尔值。
func (s *resaleReconcilePortStub) SetReconcileEnabled(_ context.Context, userID int64, enabled bool) error {
	s.setEnabledCalls++
	s.gotUserID = userID
	s.gotSetEnabled = enabled
	return s.setEnabledErr
}

// ListReconcileCases 记录调用次数、归属用户与状态过滤后返回预置待办集合。
// ctx 由 handler 原样传入；userID 是会话用户，statusFilter 是入口归一后的状态过滤。
func (s *resaleReconcilePortStub) ListReconcileCases(_ context.Context, userID int64, statusFilter string) ([]resaleapp.ReconcileCase, error) {
	s.listCalls++
	s.gotUserID = userID
	s.gotStatusFilter = statusFilter
	return s.cases, s.casesErr
}

// SetReconcileCaseStatus 记录调用次数与三个定位入参后返回预置的最新待办。
// ctx 由 handler 原样传入；userID 是会话用户，caseID 是路径里的待办主键，status 是请求体提交的目标终态。
func (s *resaleReconcilePortStub) SetReconcileCaseStatus(_ context.Context, userID, caseID int64, status string) (resaleapp.ReconcileCase, error) {
	s.updateCalls++
	s.gotUserID = userID
	s.gotCaseID = caseID
	s.gotTargetStatus = status
	return s.updatedCase, s.updateErr
}

// resaleDraftPricingSummaryPortStub 是生效价汇总窄端口的测试替身。
// 它不读取任何草稿或改价审计，契约断言零落库、零平台请求。
type resaleDraftPricingSummaryPortStub struct {
	// summaries 是汇总方法返回的预置集合；nil 用来验证空结果序列化为 []。
	summaries []resaleapp.DraftPricingSummary
	// summariesErr 是汇总方法模拟的存储错误；nil 表示读取成功。
	summariesErr error
	// calls 记录汇总方法被调用的次数。
	calls int
	// gotUserID 记录最近一次收到的归属用户主键，用于证明 userID 来自会话。
	gotUserID int64
}

// ListDraftPricingSummaries 记录调用次数与归属用户后返回预置汇总集合。
// ctx 由 handler 原样传入；userID 是会话用户。返回值依次是预置集合与预置失败原因。
func (s *resaleDraftPricingSummaryPortStub) ListDraftPricingSummaries(_ context.Context, userID int64) ([]resaleapp.DraftPricingSummary, error) {
	s.calls++
	s.gotUserID = userID
	return s.summaries, s.summariesErr
}

// newResaleReconcileHandlerServer 构造只装配对账与生效价汇总两个可选端口的最小 Server。
// reconcile 与 summary 为 nil 时模拟对应能力未接入；返回值不启动监听，仅供 handler 直接调用，
// 其余端口一律留空，五个 handler 不应触碰它们。
func newResaleReconcileHandlerServer(reconcile ResaleReconcilePort, summary ResaleDraftPricingSummaryPort) *Server {
	// server 是仅注入两个可选端口的最小 Server；能力未接入时端口字段保持 nil 接口。
	server := &Server{applications: &ApplicationPorts{resaleReconcile: reconcile, draftPricingSummary: summary}}
	return server
}

// resaleReconcileCaseFixture 返回一条字段齐全的对账待办，金额 12800 分对应响应 "128.00"。
// ActiveKey 刻意非空：响应必须不含 active_key，夹具用来证明内部去重键不会泄露到传输层。
func resaleReconcileCaseFixture() resaleapp.ReconcileCase {
	return resaleapp.ReconcileCase{
		ID:            1,
		UserID:        resaleAssistanceTestUserID,
		CaseType:      resaleapp.ReconcileCaseTypeAutoSale,
		OrderID:       "ORDER123",
		CookieID:      "acc1",
		ItemID:        "ITEM123",
		PurchaseID:    10,
		SaleID:        0,
		OrderStatus:   "pending_ship",
		AmountCents:   12800,
		Reason:        "同账号同商品存在多条在售采购单，无法唯一匹配",
		Status:        resaleapp.ReconcileCaseStatusPending,
		ActiveKey:     "1:auto_sale_review:ORDER123",
		CreatedAtUnix: 1798600000,
		UpdatedAtUnix: 1798600000,
	}
}

// resaleDraftPricingSummaryFixture 返回一条字段齐全的草稿生效价汇总。
// 原价 19900 分、生效价 18900 分分别对应响应 "199.00" 与 "189.00"。
func resaleDraftPricingSummaryFixture() resaleapp.DraftPricingSummary {
	return resaleapp.DraftPricingSummary{
		DraftID:             7,
		OriginalPriceCents:  19900,
		EffectivePriceCents: 18900,
		RepriceCount:        2,
		UncertainCount:      0,
	}
}

// TestResaleReconcileHandlersContract 用端口替身覆盖对账与生效价汇总五个成功响应契约并登记 operationId。
//
// 本场景直接调用 handler 而不是走完整 Router：真实应用层会读取订单与采购单事实，
// 用替身才能保证契约断言零落库、零平台请求。五个响应都必须通过 OpenAPI 响应校验并登记 operationId，
// 否则成功覆盖门禁会判它们缺少真实成功场景。路径参数必须写成真实值，模板字面量匹配不到任何 operation。
func TestResaleReconcileHandlersContract(t *testing.T) {
	// resolvedFixture 是结案成功后的最新待办：状态已置 resolved，更新时间晚于创建时间。
	resolvedFixture := resaleReconcileCaseFixture()
	resolvedFixture.Status = resaleapp.ReconcileCaseStatusResolved
	resolvedFixture.UpdatedAtUnix = 1798600100
	// stub 是预置了四个对账方法结果的对账端口替身。
	stub := &resaleReconcilePortStub{
		enabled:     true,
		cases:       []resaleapp.ReconcileCase{resaleReconcileCaseFixture()},
		updatedCase: resolvedFixture,
	}
	// summaryStub 是预置了一条汇总的生效价端口替身。
	summaryStub := &resaleDraftPricingSummaryPortStub{summaries: []resaleapp.DraftPricingSummary{resaleDraftPricingSummaryFixture()}}
	// server 是只装配两个替身的最小 Server。
	server := newResaleReconcileHandlerServer(stub, summaryStub)

	// getSettingsRecorder 捕获读取开关 handler 的真实响应。
	getSettingsRecorder := httptest.NewRecorder()
	// getSettingsRequest 不带请求体；开关按会话用户读取。
	getSettingsRequest := newResaleAssistanceRequest(http.MethodGet, "/api/v1/resale/reconcile/settings", "", nil, true)
	server.getResaleReconcileSettings(getSettingsRecorder, getSettingsRequest)
	assertOpenAPISuccessResponse(t, getSettingsRequest, getSettingsRecorder)
	// getSettingsPayload 是解码后的开关响应。
	var getSettingsPayload resaleReconcileSettingsResponse
	// getSettingsDecodeErr 保存响应解码失败原因。
	if getSettingsDecodeErr := json.Unmarshal(getSettingsRecorder.Body.Bytes(), &getSettingsPayload); getSettingsDecodeErr != nil {
		t.Fatalf("开关响应无法解码: %v", getSettingsDecodeErr)
	}
	if !getSettingsPayload.Enabled {
		t.Fatalf("开关响应应回显预置的开启状态: body=%s", getSettingsRecorder.Body.String())
	}

	// putSettingsRecorder 捕获写入开关 handler 的真实响应。
	putSettingsRecorder := httptest.NewRecorder()
	// putSettingsRequest 显式提交 enabled=true。
	putSettingsRequest := newResaleAssistanceRequest(http.MethodPut, "/api/v1/resale/reconcile/settings", `{"enabled":true}`, nil, true)
	server.putResaleReconcileSettings(putSettingsRecorder, putSettingsRequest)
	assertOpenAPISuccessResponse(t, putSettingsRequest, putSettingsRecorder)
	// putSettingsPayload 是解码后的开关写入响应。
	var putSettingsPayload resaleReconcileSettingsResponse
	// putSettingsDecodeErr 保存响应解码失败原因。
	if putSettingsDecodeErr := json.Unmarshal(putSettingsRecorder.Body.Bytes(), &putSettingsPayload); putSettingsDecodeErr != nil {
		t.Fatalf("开关写入响应无法解码: %v", putSettingsDecodeErr)
	}
	if !putSettingsPayload.Enabled || !stub.gotSetEnabled {
		t.Fatalf("开关写入必须回显提交值并原样传入端口: body=%s got=%v", putSettingsRecorder.Body.String(), stub.gotSetEnabled)
	}

	// casesRecorder 捕获待办列表 handler 的真实响应。
	casesRecorder := httptest.NewRecorder()
	// casesRequest 刻意不带 status 查询参数，用来证明默认过滤为 pending。
	casesRequest := newResaleAssistanceRequest(http.MethodGet, "/api/v1/resale/reconcile/cases", "", nil, true)
	server.listResaleReconcileCases(casesRecorder, casesRequest)
	assertOpenAPISuccessResponse(t, casesRequest, casesRecorder)
	if stub.gotStatusFilter != resaleapp.ReconcileCaseStatusPending {
		t.Fatalf("缺省状态过滤应为 pending，实际=%s", stub.gotStatusFilter)
	}
	// casesPayload 按原始 JSON 字段解码，用来同时断言金额文本与 active_key 缺席。
	var casesPayload []map[string]json.RawMessage
	// casesDecodeErr 保存响应解码失败原因。
	if casesDecodeErr := json.Unmarshal(casesRecorder.Body.Bytes(), &casesPayload); casesDecodeErr != nil {
		t.Fatalf("待办列表响应无法解码: %v", casesDecodeErr)
	}
	if len(casesPayload) != 1 {
		t.Fatalf("待办列表应恰有一条: body=%s", casesRecorder.Body.String())
	}
	if string(casesPayload[0]["amount"]) != `"128.00"` {
		t.Fatalf("金额应为元字符串 128.00: body=%s", casesRecorder.Body.String())
	}
	// activeKeyRaw、activeKeyExists 分别是内部去重键的原始文本与是否出现；出现即说明敏感内部字段泄露。
	if activeKeyRaw, activeKeyExists := casesPayload[0]["active_key"]; activeKeyExists {
		t.Fatalf("响应不得包含 active_key: %s", string(activeKeyRaw))
	}

	// statusRecorder 捕获结案 handler 的真实响应。
	statusRecorder := httptest.NewRecorder()
	// statusRequest 定位真实待办路径并提交 resolved 终态。
	statusRequest := newResaleAssistanceRequest(http.MethodPut, "/api/v1/resale/reconcile/cases/1/status", `{"status":"resolved"}`,
		map[string]string{"case_id": "1"}, true)
	server.putResaleReconcileCaseStatus(statusRecorder, statusRequest)
	assertOpenAPISuccessResponse(t, statusRequest, statusRecorder)
	if stub.gotCaseID != 1 || stub.gotTargetStatus != resaleapp.ReconcileCaseStatusResolved {
		t.Fatalf("结案入参应原样传入端口: caseID=%d status=%s", stub.gotCaseID, stub.gotTargetStatus)
	}
	// statusPayload 是解码后的结案响应。
	var statusPayload resaleReconcileCaseResponse
	// statusDecodeErr 保存响应解码失败原因。
	if statusDecodeErr := json.Unmarshal(statusRecorder.Body.Bytes(), &statusPayload); statusDecodeErr != nil {
		t.Fatalf("结案响应无法解码: %v", statusDecodeErr)
	}
	if statusPayload.Status != resaleapp.ReconcileCaseStatusResolved || statusPayload.UpdatedAt != 1798600100 {
		t.Fatalf("结案响应应返回最新待办事实: body=%s", statusRecorder.Body.String())
	}

	// summaryRecorder 捕获生效价汇总 handler 的真实响应。
	summaryRecorder := httptest.NewRecorder()
	// summaryRequest 不带请求体；汇总按会话用户读取。
	summaryRequest := newResaleAssistanceRequest(http.MethodGet, "/api/v1/resale/drafts/pricing-summary", "", nil, true)
	server.getResaleDraftPricingSummary(summaryRecorder, summaryRequest)
	assertOpenAPISuccessResponse(t, summaryRequest, summaryRecorder)
	// summaryPayload 是解码后的汇总数组。
	var summaryPayload []resaleDraftPricingSummaryResponse
	// summaryDecodeErr 保存响应解码失败原因。
	if summaryDecodeErr := json.Unmarshal(summaryRecorder.Body.Bytes(), &summaryPayload); summaryDecodeErr != nil {
		t.Fatalf("汇总响应无法解码: %v", summaryDecodeErr)
	}
	if len(summaryPayload) != 1 || summaryPayload[0].OriginalPrice != "199.00" || summaryPayload[0].EffectivePrice != "189.00" ||
		summaryPayload[0].RepriceCount != 2 || summaryPayload[0].UncertainCount != 0 || summaryPayload[0].DraftID != 7 {
		t.Fatalf("汇总响应字段与夹具不符: body=%s", summaryRecorder.Body.String())
	}

	if stub.getEnabledCalls != 1 || stub.setEnabledCalls != 1 || stub.listCalls != 1 || stub.updateCalls != 1 || summaryStub.calls != 1 {
		t.Fatalf("五个端点必须各调用端口恰好一次: get=%d set=%d list=%d update=%d summary=%d",
			stub.getEnabledCalls, stub.setEnabledCalls, stub.listCalls, stub.updateCalls, summaryStub.calls)
	}
	if stub.gotUserID != resaleAssistanceTestUserID || summaryStub.gotUserID != resaleAssistanceTestUserID {
		t.Fatalf("归属用户必须来自会话: reconcile=%d summary=%d", stub.gotUserID, summaryStub.gotUserID)
	}
}

// TestResaleReconcileHandlersRejectAnonymousRequests 验证五个端点在缺少会话时一律 401 且端口零调用。
// 五个能力都按用户归属：没有会话就没有业务身份，该分支必须先于任何端口调用。
func TestResaleReconcileHandlersRejectAnonymousRequests(t *testing.T) {
	// stub 与 summaryStub 是端口替身；401 分支必须在触碰端口之前返回，计数器必须全部保持 0。
	stub := &resaleReconcilePortStub{cases: []resaleapp.ReconcileCase{resaleReconcileCaseFixture()}, updatedCase: resaleReconcileCaseFixture()}
	// summaryStub 是生效价汇总替身。
	summaryStub := &resaleDraftPricingSummaryPortStub{summaries: []resaleapp.DraftPricingSummary{resaleDraftPricingSummaryFixture()}}
	// server 是装配了两个替身的最小 Server。
	server := newResaleReconcileHandlerServer(stub, summaryStub)
	// cases 保存五个端点的请求构造参数；请求体全部合法，用来证明 401 与请求体内容无关。
	cases := []struct {
		// name 是子测试名称。
		name string
		// hand 是待直接调用的 handler。
		hand http.HandlerFunc
		// method 是请求方法。
		method string
		// target 是构造请求使用的真实路径。
		target string
		// body 是合法形状的请求体文本；GET 端点留空。
		body string
		// params 是需要注入的路径变量；无路径参数的端点为 nil。
		params map[string]string
	}{
		{name: "读取开关", hand: server.getResaleReconcileSettings, method: http.MethodGet, target: "/api/v1/resale/reconcile/settings"},
		{name: "写入开关", hand: server.putResaleReconcileSettings, method: http.MethodPut, target: "/api/v1/resale/reconcile/settings", body: `{"enabled":true}`},
		{name: "待办列表", hand: server.listResaleReconcileCases, method: http.MethodGet, target: "/api/v1/resale/reconcile/cases"},
		{name: "结案待办", hand: server.putResaleReconcileCaseStatus, method: http.MethodPut, target: "/api/v1/resale/reconcile/cases/1/status", body: `{"status":"resolved"}`, params: map[string]string{"case_id": "1"}},
		{name: "生效价汇总", hand: server.getResaleDraftPricingSummary, method: http.MethodGet, target: "/api/v1/resale/drafts/pricing-summary"},
	}
	// testCase 是当前子测试。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			testCase.hand(recorder, newResaleAssistanceRequest(testCase.method, testCase.target, testCase.body, testCase.params, false))
			// message 是从统一错误信封解出的对外文案，缺失会话时必须是固定的未授权提示。
			if message := assertResaleAssistanceErrorEnvelope(t, recorder, http.StatusUnauthorized); message != resaleAssistanceUnauthorizedMessage {
				t.Fatalf("401 文案不符: %s", message)
			}
		})
	}
	if stub.getEnabledCalls != 0 || stub.setEnabledCalls != 0 || stub.listCalls != 0 || stub.updateCalls != 0 || summaryStub.calls != 0 {
		t.Fatalf("缺失会话时端口不应被调用: get=%d set=%d list=%d update=%d summary=%d",
			stub.getEnabledCalls, stub.setEnabledCalls, stub.listCalls, stub.updateCalls, summaryStub.calls)
	}
}

// TestResaleReconcilePortsMissing 验证两个可选能力未装配时五个端点各自落 500 固定文案而不是 panic。
// 对账与汇总都只读本地事实、零上游依赖，端口缺失属于本地装配问题，因此统一 500 而不是 502。
func TestResaleReconcilePortsMissing(t *testing.T) {
	// server 是未注入任何可选端口的最小 Server。
	server := newResaleReconcileHandlerServer(nil, nil)
	// cases 保存五个端点各自的请求构造参数与期望文案；端口判空排在参数校验之后，因此请求必须完全合法。
	cases := []struct {
		// name 是子测试名称。
		name string
		// hand 是待直接调用的 handler。
		hand http.HandlerFunc
		// method 是请求方法。
		method string
		// target 是构造请求使用的真实路径。
		target string
		// body 是合法形状的请求体文本；GET 端点留空。
		body string
		// params 是需要注入的路径变量；无路径参数的端点为 nil。
		params map[string]string
		// wantMessage 是期望的固定中文文案。
		wantMessage string
	}{
		{name: "读取开关", hand: server.getResaleReconcileSettings, method: http.MethodGet, target: "/api/v1/resale/reconcile/settings", wantMessage: resaleReconcilePortMissingMessage},
		{name: "写入开关", hand: server.putResaleReconcileSettings, method: http.MethodPut, target: "/api/v1/resale/reconcile/settings", body: `{"enabled":true}`, wantMessage: resaleReconcilePortMissingMessage},
		{name: "待办列表", hand: server.listResaleReconcileCases, method: http.MethodGet, target: "/api/v1/resale/reconcile/cases", wantMessage: resaleReconcilePortMissingMessage},
		{name: "结案待办", hand: server.putResaleReconcileCaseStatus, method: http.MethodPut, target: "/api/v1/resale/reconcile/cases/1/status", body: `{"status":"resolved"}`, params: map[string]string{"case_id": "1"}, wantMessage: resaleReconcilePortMissingMessage},
		{name: "生效价汇总", hand: server.getResaleDraftPricingSummary, method: http.MethodGet, target: "/api/v1/resale/drafts/pricing-summary", wantMessage: resaleDraftPricingSummaryPortMissingMessage},
	}
	// testCase 是当前子测试。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			testCase.hand(recorder, newResaleAssistanceRequest(testCase.method, testCase.target, testCase.body, testCase.params, true))
			// message 是从统一错误信封解出的对外文案，必须等于该端点声明的固定提示。
			if message := assertResaleAssistanceErrorEnvelope(t, recorder, http.StatusInternalServerError); message != testCase.wantMessage {
				t.Fatalf("端口缺失文案不符: %s", message)
			}
		})
	}
}

// TestResaleReconcileSettingsPutRejectsMalformedBody 验证开关写入端点的严格解码与 enabled 判空。
// 坏 JSON、未知字段、多段 JSON、类型错误一律 400；enabled 缺失或为 null 也 400；全部零写入。
func TestResaleReconcileSettingsPutRejectsMalformedBody(t *testing.T) {
	// cases 保存各种非法请求体与期望文案。
	cases := []struct {
		// name 是子测试名称。
		name string
		// body 是提交的请求体文本。
		body string
		// wantMessage 是期望的固定中文文案。
		wantMessage string
	}{
		{name: "坏JSON", body: "not-json", wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "缺enabled", body: `{}`, wantMessage: resaleReconcileMissingEnabledMessage},
		{name: "enabled为null", body: `{"enabled":null}`, wantMessage: resaleReconcileMissingEnabledMessage},
		{name: "类型错误", body: `{"enabled":"yes"}`, wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "未知字段", body: `{"enabled":true,"extra":1}`, wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "多段JSON", body: `{"enabled":true}{"enabled":false}`, wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "尾随垃圾", body: `{"enabled":true} trailing`, wantMessage: resaleAssistanceMalformedBodyMessage},
	}
	// testCase 是当前子测试。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// stub 是端口替身；非法请求体必须在触碰端口之前返回。
			stub := &resaleReconcilePortStub{}
			// server 是只装配该替身的最小 Server。
			server := newResaleReconcileHandlerServer(stub, nil)
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			server.putResaleReconcileSettings(recorder, newResaleAssistanceRequest(http.MethodPut, "/api/v1/resale/reconcile/settings", testCase.body, nil, true))
			// message 是从统一错误信封解出的对外文案。
			if message := assertResaleAssistanceErrorEnvelope(t, recorder, http.StatusBadRequest); message != testCase.wantMessage {
				t.Fatalf("400 文案不符: %s", message)
			}
			if stub.setEnabledCalls != 0 {
				t.Fatalf("非法请求体不应触发写入: calls=%d", stub.setEnabledCalls)
			}
		})
	}
}

// TestResaleReconcileSettingsStorageErrors 验证开关读写失败时落 500 固定文案且不泄露底层错误文本。
func TestResaleReconcileSettingsStorageErrors(t *testing.T) {
	// stub 是预置了读写失败的端口替身；错误原文是绝不能外泄的底层文本探针。
	stub := &resaleReconcilePortStub{
		enabledErr:    errors.New(resaleAssistanceLeakProbeText),
		setEnabledErr: errors.New(resaleAssistanceLeakProbeText),
	}
	// server 是只装配该替身的最小 Server。
	server := newResaleReconcileHandlerServer(stub, nil)
	// getRecorder 捕获读取开关的失败响应。
	getRecorder := httptest.NewRecorder()
	server.getResaleReconcileSettings(getRecorder, newResaleAssistanceRequest(http.MethodGet, "/api/v1/resale/reconcile/settings", "", nil, true))
	// getMessage 是读取失败的对外文案。
	if getMessage := assertResaleAssistanceErrorEnvelope(t, getRecorder, http.StatusInternalServerError); getMessage != resaleReconcileSettingsReadErrorMessage {
		t.Fatalf("读取失败文案不符: %s", getMessage)
	}
	if strings.Contains(getRecorder.Body.String(), resaleAssistanceLeakProbeText) {
		t.Fatalf("读取失败响应泄露底层文本: %s", getRecorder.Body.String())
	}
	// putRecorder 捕获写入开关的失败响应。
	putRecorder := httptest.NewRecorder()
	server.putResaleReconcileSettings(putRecorder, newResaleAssistanceRequest(http.MethodPut, "/api/v1/resale/reconcile/settings", `{"enabled":true}`, nil, true))
	// putMessage 是写入失败的对外文案。
	if putMessage := assertResaleAssistanceErrorEnvelope(t, putRecorder, http.StatusInternalServerError); putMessage != resaleReconcileSettingsWriteErrorMessage {
		t.Fatalf("写入失败文案不符: %s", putMessage)
	}
	if strings.Contains(putRecorder.Body.String(), resaleAssistanceLeakProbeText) {
		t.Fatalf("写入失败响应泄露底层文本: %s", putRecorder.Body.String())
	}
}

// TestResaleReconcileSettingsPutEchoesSubmittedValue 验证写入成功后直接回显提交值而不是二次读取存储。
// 替身预置的存量状态与提交值刻意相反：响应必须等于提交值，证明没有多余的存储读取。
func TestResaleReconcileSettingsPutEchoesSubmittedValue(t *testing.T) {
	// stub 预置存量为开启，本次提交关闭。
	stub := &resaleReconcilePortStub{enabled: true}
	// server 是只装配该替身的最小 Server。
	server := newResaleReconcileHandlerServer(stub, nil)
	// recorder 捕获写入响应。
	recorder := httptest.NewRecorder()
	server.putResaleReconcileSettings(recorder, newResaleAssistanceRequest(http.MethodPut, "/api/v1/resale/reconcile/settings", `{"enabled":false}`, nil, true))
	// payload 是解码后的开关响应。
	var payload resaleReconcileSettingsResponse
	// decodeErr 保存响应解码失败原因。
	if decodeErr := json.Unmarshal(recorder.Body.Bytes(), &payload); decodeErr != nil {
		t.Fatalf("开关响应无法解码: %v", decodeErr)
	}
	if recorder.Code != http.StatusOK || payload.Enabled || stub.gotSetEnabled || stub.getEnabledCalls != 0 {
		t.Fatalf("写入成功应回显提交的 false 且零二次读取: code=%d body=%s get=%d", recorder.Code, recorder.Body.String(), stub.getEnabledCalls)
	}
}

// TestResaleReconcileCasesListValidationAndErrors 验证待办列表的状态白名单、默认值透传与错误映射。
func TestResaleReconcileCasesListValidationAndErrors(t *testing.T) {
	// filters 保存合法状态过滤与期望透传值；空串必须归一为 pending。
	filters := []struct {
		// query 是 URL 查询参数原始值。
		query string
		// want 是期望传入端口的归一过滤值。
		want string
	}{
		{query: "", want: resaleapp.ReconcileCaseStatusPending},
		{query: "pending", want: resaleapp.ReconcileCaseStatusPending},
		{query: "resolved", want: resaleapp.ReconcileCaseStatusResolved},
		{query: "dismissed", want: resaleapp.ReconcileCaseStatusDismissed},
		{query: "all", want: "all"},
	}
	// filter 是当前合法过滤子测试。
	for _, filter := range filters {
		t.Run("过滤"+filter.query, func(t *testing.T) {
			// stub 刻意返回 nil 集合，用来同时证明空结果序列化为 [] 而不是 null。
			stub := &resaleReconcilePortStub{}
			// server 是只装配该替身的最小 Server。
			server := newResaleReconcileHandlerServer(stub, nil)
			// recorder 捕获列表响应。
			recorder := httptest.NewRecorder()
			// target 按当前过滤拼接查询参数；空过滤不带参数。
			target := "/api/v1/resale/reconcile/cases"
			if filter.query != "" {
				target += "?status=" + filter.query
			}
			server.listResaleReconcileCases(recorder, newResaleAssistanceRequest(http.MethodGet, target, "", nil, true))
			if recorder.Code != http.StatusOK {
				t.Fatalf("合法过滤应 200: code=%d body=%s", recorder.Code, recorder.Body.String())
			}
			if strings.TrimSpace(recorder.Body.String()) != "[]" {
				t.Fatalf("空结果必须序列化为 [] 而不是 null: body=%s", recorder.Body.String())
			}
			if stub.gotStatusFilter != filter.want {
				t.Fatalf("状态过滤透传不符: want=%s got=%s", filter.want, stub.gotStatusFilter)
			}
		})
	}

	// bogusStub 是端口替身；非法过滤必须在触碰端口之前返回。
	bogusStub := &resaleReconcilePortStub{}
	// bogusServer 是只装配该替身的最小 Server。
	bogusServer := newResaleReconcileHandlerServer(bogusStub, nil)
	// bogusRecorder 捕获非法过滤的响应。
	bogusRecorder := httptest.NewRecorder()
	bogusServer.listResaleReconcileCases(bogusRecorder, newResaleAssistanceRequest(http.MethodGet, "/api/v1/resale/reconcile/cases?status=bogus", "", nil, true))
	// bogusMessage 是非法过滤的对外文案。
	if bogusMessage := assertResaleAssistanceErrorEnvelope(t, bogusRecorder, http.StatusBadRequest); bogusMessage != resaleReconcileInvalidStatusFilterMessage {
		t.Fatalf("非法过滤文案不符: %s", bogusMessage)
	}
	if bogusStub.listCalls != 0 {
		t.Fatalf("非法过滤不应触碰端口: calls=%d", bogusStub.listCalls)
	}

	// failStub 预置存储读取失败；错误原文是绝不能外泄的底层文本探针。
	failStub := &resaleReconcilePortStub{casesErr: errors.New(resaleAssistanceLeakProbeText)}
	// failServer 是只装配该替身的最小 Server。
	failServer := newResaleReconcileHandlerServer(failStub, nil)
	// failRecorder 捕获读取失败的响应。
	failRecorder := httptest.NewRecorder()
	failServer.listResaleReconcileCases(failRecorder, newResaleAssistanceRequest(http.MethodGet, "/api/v1/resale/reconcile/cases", "", nil, true))
	// failMessage 是读取失败的对外文案。
	if failMessage := assertResaleAssistanceErrorEnvelope(t, failRecorder, http.StatusInternalServerError); failMessage != resaleReconcileCasesReadErrorMessage {
		t.Fatalf("读取失败文案不符: %s", failMessage)
	}
	if strings.Contains(failRecorder.Body.String(), resaleAssistanceLeakProbeText) {
		t.Fatalf("读取失败响应泄露底层文本: %s", failRecorder.Body.String())
	}

	// validationStub 预置应用层校验失败，用来证明防御性 400 兜底仍然生效。
	validationStub := &resaleReconcilePortStub{casesErr: &resaleapp.ValidationError{Message: "非法的对账状态过滤"}}
	// validationServer 是只装配该替身的最小 Server。
	validationServer := newResaleReconcileHandlerServer(validationStub, nil)
	// validationRecorder 捕获校验失败的响应。
	validationRecorder := httptest.NewRecorder()
	validationServer.listResaleReconcileCases(validationRecorder, newResaleAssistanceRequest(http.MethodGet, "/api/v1/resale/reconcile/cases", "", nil, true))
	// validationMessage 是校验失败的对外文案，必须原样展示应用层提示。
	if validationMessage := assertResaleAssistanceErrorEnvelope(t, validationRecorder, http.StatusBadRequest); validationMessage != "非法的对账状态过滤" {
		t.Fatalf("校验失败文案不符: %s", validationMessage)
	}
}

// TestResaleReconcileCaseStatusRejectsInvalidInput 验证结案端点的路径主键与请求体严格校验。
// 非法主键、坏 JSON、缺字段、未知字段、多段 JSON 与非终态一律 400 且零更新。
func TestResaleReconcileCaseStatusRejectsInvalidInput(t *testing.T) {
	// cases 保存各种非法输入组合与期望文案。
	cases := []struct {
		// name 是子测试名称。
		name string
		// caseID 是注入的路径变量原始文本。
		caseID string
		// body 是提交的请求体文本。
		body string
		// wantMessage 是期望的固定中文文案。
		wantMessage string
	}{
		{name: "主键非数字", caseID: "abc", body: `{"status":"resolved"}`, wantMessage: resaleReconcileInvalidCaseIDMessage},
		{name: "主键为零", caseID: "0", body: `{"status":"resolved"}`, wantMessage: resaleReconcileInvalidCaseIDMessage},
		{name: "主键为负", caseID: "-1", body: `{"status":"resolved"}`, wantMessage: resaleReconcileInvalidCaseIDMessage},
		{name: "坏JSON", caseID: "1", body: "not-json", wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "缺status", caseID: "1", body: `{}`, wantMessage: resaleReconcileInvalidTargetStatusMessage},
		{name: "非终态pending", caseID: "1", body: `{"status":"pending"}`, wantMessage: resaleReconcileInvalidTargetStatusMessage},
		{name: "未知字段", caseID: "1", body: `{"status":"resolved","extra":1}`, wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "多段JSON", caseID: "1", body: `{"status":"resolved"}{"status":"dismissed"}`, wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "类型错误", caseID: "1", body: `{"status":123}`, wantMessage: resaleAssistanceMalformedBodyMessage},
	}
	// testCase 是当前子测试。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// stub 是端口替身；非法输入必须在触碰端口之前返回。
			stub := &resaleReconcilePortStub{}
			// server 是只装配该替身的最小 Server。
			server := newResaleReconcileHandlerServer(stub, nil)
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			// target 与注入的路径变量必须写同一个值，保持请求自洽。
			target := "/api/v1/resale/reconcile/cases/" + testCase.caseID + "/status"
			server.putResaleReconcileCaseStatus(recorder, newResaleAssistanceRequest(http.MethodPut, target, testCase.body,
				map[string]string{"case_id": testCase.caseID}, true))
			// message 是从统一错误信封解出的对外文案。
			if message := assertResaleAssistanceErrorEnvelope(t, recorder, http.StatusBadRequest); message != testCase.wantMessage {
				t.Fatalf("400 文案不符: %s", message)
			}
			if stub.updateCalls != 0 {
				t.Fatalf("非法输入不应触发更新: calls=%d", stub.updateCalls)
			}
		})
	}
}

// TestResaleReconcileCaseStatusErrorMapping 验证结案端点的应用错误映射：不存在 404、校验 400、其余 500。
// 跨用户与不存在统一 404 固定文案；存储原始报错绝不外泄。
func TestResaleReconcileCaseStatusErrorMapping(t *testing.T) {
	// cases 保存三种应用错误与期望状态码、文案。
	cases := []struct {
		// name 是子测试名称。
		name string
		// err 是替身预置的应用错误。
		err error
		// wantStatus 是期望的 HTTP 状态码。
		wantStatus int
		// wantMessage 是期望的对外文案。
		wantMessage string
	}{
		{name: "不存在或跨用户", err: resaleapp.ErrReconcileCaseNotFound, wantStatus: http.StatusNotFound, wantMessage: resaleReconcileCaseNotFoundMessage},
		{name: "应用校验失败", err: &resaleapp.ValidationError{Message: "对账待办已结案"}, wantStatus: http.StatusBadRequest, wantMessage: "对账待办已结案"},
		{name: "存储失败", err: errors.New(resaleAssistanceLeakProbeText), wantStatus: http.StatusInternalServerError, wantMessage: resaleReconcileCaseUpdateErrorMessage},
	}
	// testCase 是当前子测试。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// stub 预置当前应用错误。
			stub := &resaleReconcilePortStub{updateErr: testCase.err}
			// server 是只装配该替身的最小 Server。
			server := newResaleReconcileHandlerServer(stub, nil)
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			server.putResaleReconcileCaseStatus(recorder, newResaleAssistanceRequest(http.MethodPut, "/api/v1/resale/reconcile/cases/1/status", `{"status":"resolved"}`,
				map[string]string{"case_id": "1"}, true))
			// message 是从统一错误信封解出的对外文案。
			if message := assertResaleAssistanceErrorEnvelope(t, recorder, testCase.wantStatus); message != testCase.wantMessage {
				t.Fatalf("错误映射文案不符: %s", message)
			}
			if strings.Contains(recorder.Body.String(), resaleAssistanceLeakProbeText) {
				t.Fatalf("错误响应泄露底层文本: %s", recorder.Body.String())
			}
		})
	}
}

// TestResaleDraftPricingSummaryStorageErrors 验证生效价汇总读取失败落 500 固定文案、空结果序列化为 []。
func TestResaleDraftPricingSummaryStorageErrors(t *testing.T) {
	// failStub 预置存储读取失败；错误原文是绝不能外泄的底层文本探针。
	failStub := &resaleDraftPricingSummaryPortStub{summariesErr: errors.New(resaleAssistanceLeakProbeText)}
	// failServer 是只装配该替身的最小 Server。
	failServer := newResaleReconcileHandlerServer(nil, failStub)
	// failRecorder 捕获读取失败的响应。
	failRecorder := httptest.NewRecorder()
	failServer.getResaleDraftPricingSummary(failRecorder, newResaleAssistanceRequest(http.MethodGet, "/api/v1/resale/drafts/pricing-summary", "", nil, true))
	// failMessage 是读取失败的对外文案。
	if failMessage := assertResaleAssistanceErrorEnvelope(t, failRecorder, http.StatusInternalServerError); failMessage != resaleDraftPricingSummaryReadErrorMessage {
		t.Fatalf("读取失败文案不符: %s", failMessage)
	}
	if strings.Contains(failRecorder.Body.String(), resaleAssistanceLeakProbeText) {
		t.Fatalf("读取失败响应泄露底层文本: %s", failRecorder.Body.String())
	}
	// emptyStub 刻意返回 nil 集合，用来证明空结果序列化为 [] 而不是 null。
	emptyStub := &resaleDraftPricingSummaryPortStub{}
	// emptyServer 是只装配该替身的最小 Server。
	emptyServer := newResaleReconcileHandlerServer(nil, emptyStub)
	// emptyRecorder 捕获空汇总的响应。
	emptyRecorder := httptest.NewRecorder()
	emptyServer.getResaleDraftPricingSummary(emptyRecorder, newResaleAssistanceRequest(http.MethodGet, "/api/v1/resale/drafts/pricing-summary", "", nil, true))
	if emptyRecorder.Code != http.StatusOK || strings.TrimSpace(emptyRecorder.Body.String()) != "[]" {
		t.Fatalf("空汇总必须 200 且序列化为 []: code=%d body=%s", emptyRecorder.Code, emptyRecorder.Body.String())
	}
}
