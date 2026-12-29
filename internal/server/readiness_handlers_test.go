package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	readinessapp "xianyu-go/internal/application/readiness"
	"xianyu-go/internal/auth"
	"xianyu-go/internal/db"
)

// readinessHandlerTestUserID 是 handler 测试统一使用的登录用户主键；它不对应任何真实用户。
const readinessHandlerTestUserID int64 = 7

// readinessHandlerTestCookieID 是 handler 测试统一使用的账号标识；它不对应任何真实账号。
const readinessHandlerTestCookieID = "cid"

// readinessHandlerTestCategory 是 handler 测试统一使用的占位主营品类。
const readinessHandlerTestCategory = "数码配件"

// readinessPortStub 是开卖就绪窄端口的测试替身，记录调用次数与入参。
// 它只实现 handler 真正调用的三个方法，因此能验证端口没有被额外能力依赖。
type readinessPortStub struct {
	// snapshot 是快照调用返回的应用层结果。
	snapshot readinessapp.Snapshot
	// snapshotErr 是快照调用模拟的应用错误。
	snapshotErr error
	// runResult 是深度检测调用返回的应用层结果。
	runResult readinessapp.RunResult
	// runErr 是深度检测调用模拟的应用错误。
	runErr error
	// draft 是草拟调用返回的应用层结果。
	draft readinessapp.Draft
	// draftErr 是草拟调用模拟的应用错误。
	draftErr error
	// snapshotCalls 记录快照方法被调用的次数；断言「零执行」时必须为 0。
	snapshotCalls int
	// runCalls 记录深度检测方法被调用的次数；断言「零执行」时必须为 0。
	runCalls int
	// draftCalls 记录草拟方法被调用的次数；断言「零模型调用」时必须为 0。
	draftCalls int
	// gotUserID 记录最近一次收到的归属用户主键，用于验证 handler 按会话用户而不是请求体传入。
	gotUserID int64
	// gotKeys 记录最近一次收到的动作键切片。
	gotKeys []string
	// gotCookieID 记录最近一次收到的账号标识，用于验证归一后的值被传入应用层。
	gotCookieID string
	// gotCategory 记录最近一次收到的主营品类，用于验证归一后的值被传入应用层。
	gotCategory string
}

// Snapshot 返回预置的快照结果并记录调用。
func (s *readinessPortStub) Snapshot(_ context.Context, userID int64) (readinessapp.Snapshot, error) {
	s.snapshotCalls++
	s.gotUserID = userID
	return s.snapshot, s.snapshotErr
}

// RunChecks 返回预置的深度检测结果并记录调用与入参。
func (s *readinessPortStub) RunChecks(_ context.Context, userID int64, keys []string) (readinessapp.RunResult, error) {
	s.runCalls++
	s.gotUserID = userID
	s.gotKeys = keys
	return s.runResult, s.runErr
}

// DraftShopContent 返回预置的草拟结果并记录调用与入参。
func (s *readinessPortStub) DraftShopContent(_ context.Context, userID int64, cookieID, category string) (readinessapp.Draft, error) {
	s.draftCalls++
	s.gotUserID = userID
	s.gotCookieID = cookieID
	s.gotCategory = category
	return s.draft, s.draftErr
}

// newReadinessHandlerServer 构造只装配了开卖就绪端口的 Server。
// port 为 nil 时模拟能力未接入；返回值是不启动监听、仅供 handler 直接调用的 Server。
func newReadinessHandlerServer(port ReadinessPort) *Server {
	// server 是仅注入开卖就绪端口的最小 Server；其余端口留空，handler 不应触碰它们。
	server := &Server{applications: &ApplicationPorts{readiness: port}}
	return server
}

// newReadinessRequest 构造带管理员会话的请求；authenticate 为假时模拟缺失会话。
// method 与 path 决定请求方法与路径；body 是请求体文本；
// 返回值是已注入会话上下文（authenticate 为真）或未注入（为假）的请求。
func newReadinessRequest(method, path, body string, authenticate bool) *http.Request {
	// request 是尚未注入会话的原始请求。
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if !authenticate {
		return request
	}
	// ctx 是注入管理员会话后的请求上下文；handler 只读用户主键与管理员标记。
	ctx := auth.WithSession(request.Context(), &db.Session{UserID: readinessHandlerTestUserID, IsAdmin: true})
	return request.WithContext(ctx)
}

// decodeReadinessErrorMessage 读取统一错误信封里的中文文案。
// t 是当前测试；recorder 是 handler 写出的响应记录器；返回值是错误信封里的 message 字段。
func decodeReadinessErrorMessage(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()
	// payload 是解码后的错误信封；契约只要求 code 与 message 必填。
	var payload struct {
		// Code 是机器可读错误码。
		Code string `json:"code"`
		// Message 是面向使用者的中文文案。
		Message string `json:"message"`
	}
	// decodeErr 保存解码失败原因。
	if decodeErr := json.Unmarshal(recorder.Body.Bytes(), &payload); decodeErr != nil {
		t.Fatalf("错误信封无法解码: %v body=%s", decodeErr, recorder.Body.String())
	}
	if payload.Code == "" {
		t.Fatalf("错误信封缺少 code: body=%s", recorder.Body.String())
	}
	return payload.Message
}

// healthyReadinessSnapshot 返回一个三项计数都非零的最小快照，供成功路径断言使用。
func healthyReadinessSnapshot() readinessapp.Snapshot {
	return readinessapp.Snapshot{
		GeneratedAtUnix: 1700000000, Ready: false,
		BlockingCount: 1, WarningCount: 0, NotRunCount: 3,
		Checks: []readinessapp.CheckItem{{
			Key: readinessapp.CheckAITextConnectivity, Title: "AI 文本模型连通性", Group: readinessapp.GroupAI,
			Status: readinessapp.StatusNotRun, Detail: "尚未执行", ActionKey: readinessapp.ActionAITextPing, Blocking: true,
		}},
		CategorySuggestions: []string{readinessHandlerTestCategory},
	}
}

// TestGetReadinessSnapshotSuccess 验证快照成功路径返回 200 且端口按会话用户被调用一次。
func TestGetReadinessSnapshotSuccess(t *testing.T) {
	// stub 是预置了快照结果的端口替身。
	stub := &readinessPortStub{snapshot: healthyReadinessSnapshot()}
	// server 是只装配该替身的最小 Server。
	server := newReadinessHandlerServer(stub)
	// recorder 捕获 handler 响应。
	recorder := httptest.NewRecorder()
	server.getReadinessSnapshot(recorder, newReadinessRequest(http.MethodGet, "/api/v1/readiness/snapshot", "", true))
	if recorder.Code != http.StatusOK {
		t.Fatalf("快照成功路径状态码应为 200，实际=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if stub.snapshotCalls != 1 || stub.gotUserID != readinessHandlerTestUserID {
		t.Fatalf("快照端口调用不符: calls=%d user=%d", stub.snapshotCalls, stub.gotUserID)
	}
	// payload 是解码后的快照响应；用契约字段名断言而不是绑定回同一个类型。
	var payload map[string]any
	// decodeErr 保存解码失败原因。
	if decodeErr := json.Unmarshal(recorder.Body.Bytes(), &payload); decodeErr != nil {
		t.Fatalf("快照响应无法解码: %v", decodeErr)
	}
	if payload["ready"] != false || payload["not_run_count"] != float64(3) {
		t.Fatalf("快照响应字段不符: %v", payload)
	}
}

// TestGetReadinessSnapshotUnauthorized 验证缺失会话时落 401 且端口零调用。
func TestGetReadinessSnapshotUnauthorized(t *testing.T) {
	// stub 是端口替身；401 分支必须在触碰端口之前返回。
	stub := &readinessPortStub{snapshot: healthyReadinessSnapshot()}
	// server 是只装配该替身的最小 Server。
	server := newReadinessHandlerServer(stub)
	// recorder 捕获 handler 响应。
	recorder := httptest.NewRecorder()
	server.getReadinessSnapshot(recorder, newReadinessRequest(http.MethodGet, "/api/v1/readiness/snapshot", "", false))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("缺失会话状态码应为 401，实际=%d", recorder.Code)
	}
	if stub.snapshotCalls != 0 {
		t.Fatalf("缺失会话时端口不应被调用，实际调用=%d", stub.snapshotCalls)
	}
	// message 是从错误信封解出的对外文案，缺失会话时必须是固定的未授权提示。
	if message := decodeReadinessErrorMessage(t, recorder); message != readinessUnauthorizedMessage {
		t.Fatalf("401 文案不符: %s", message)
	}
}

// TestGetReadinessSnapshotErrorMapping 验证快照端点对应用错误的状态码映射。
func TestGetReadinessSnapshotErrorMapping(t *testing.T) {
	// cases 保存应用错误到期望状态码与期望文案的对应关系；400/403/500 三条路径都必须真实可达。
	cases := []struct {
		// name 是子测试名称。
		name string
		// err 是端口返回的应用错误。
		err error
		// wantStatus 是期望的 HTTP 状态码。
		wantStatus int
		// wantMessage 是期望的固定中文文案。
		wantMessage string
	}{
		{"参数无效", readinessapp.ErrInvalidRequest, http.StatusBadRequest, readinessInvalidRequestMessage},
		{"权限拒绝", readinessapp.ErrForbidden, http.StatusForbidden, readinessForbiddenMessage},
		{"依赖未装配", readinessapp.ErrUnavailable, http.StatusInternalServerError, readinessUnavailableMessage},
		{"未分类失败", errors.New("底层仓储文本不得外泄"), http.StatusInternalServerError, readinessSnapshotFailureMessage},
	}
	// testCase 是当前子测试。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// stub 是预置了该错误的端口替身。
			stub := &readinessPortStub{snapshotErr: testCase.err}
			// server 是只装配该替身的最小 Server。
			server := newReadinessHandlerServer(stub)
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			server.getReadinessSnapshot(recorder, newReadinessRequest(http.MethodGet, "/api/v1/readiness/snapshot", "", true))
			if recorder.Code != testCase.wantStatus {
				t.Fatalf("状态码应为 %d，实际=%d", testCase.wantStatus, recorder.Code)
			}
			// message 是从错误信封解出的对外文案，必须等于该用例声明的固定中文文案。
			if message := decodeReadinessErrorMessage(t, recorder); message != testCase.wantMessage {
				t.Fatalf("文案应为 %s，实际=%s", testCase.wantMessage, message)
			}
			if strings.Contains(recorder.Body.String(), "底层仓储文本不得外泄") {
				t.Fatalf("错误响应回显了底层文本: %s", recorder.Body.String())
			}
		})
	}
}

// TestGetReadinessSnapshotPortMissing 验证能力未接入时落 500 而不是 panic。
func TestGetReadinessSnapshotPortMissing(t *testing.T) {
	// server 是未注入开卖就绪端口的最小 Server。
	server := newReadinessHandlerServer(nil)
	// recorder 捕获 handler 响应。
	recorder := httptest.NewRecorder()
	server.getReadinessSnapshot(recorder, newReadinessRequest(http.MethodGet, "/api/v1/readiness/snapshot", "", true))
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("端口缺失状态码应为 500，实际=%d", recorder.Code)
	}
	// message 是从错误信封解出的对外文案；端口缺失时必须是固定提示，不得泄露装配细节。
	if message := decodeReadinessErrorMessage(t, recorder); message != readinessPortMissingMessage {
		t.Fatalf("端口缺失文案不符: %s", message)
	}
}

// TestPostReadinessChecksSuccess 验证深度检测成功路径透传动作键并返回 200。
func TestPostReadinessChecksSuccess(t *testing.T) {
	// stub 是预置了执行结果的端口替身；单项失败写进结论而不是翻成错误状态。
	stub := &readinessPortStub{runResult: readinessapp.RunResult{
		RanAtUnix: 1700000002,
		Checks: []readinessapp.CheckItem{{
			Key: readinessapp.CheckAITextConnectivity, Title: "AI 文本模型连通性", Group: readinessapp.GroupAI,
			Status: readinessapp.StatusFail, Detail: "深度检测未通过，请检查该项对应的服务配置后重试",
			ActionKey: readinessapp.ActionAITextPing, Blocking: true,
		}},
	}}
	// server 是只装配该替身的最小 Server。
	server := newReadinessHandlerServer(stub)
	// recorder 捕获 handler 响应。
	recorder := httptest.NewRecorder()
	// body 是只含一个已登记动作键的请求体。
	body := `{"keys":["` + readinessapp.ActionAITextPing + `"]}`
	server.postReadinessChecks(recorder, newReadinessRequest(http.MethodPost, "/api/v1/readiness/checks", body, true))
	if recorder.Code != http.StatusOK {
		t.Fatalf("深度检测成功路径状态码应为 200，实际=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if stub.runCalls != 1 || len(stub.gotKeys) != 1 || stub.gotKeys[0] != readinessapp.ActionAITextPing {
		t.Fatalf("深度检测端口入参不符: calls=%d keys=%v", stub.runCalls, stub.gotKeys)
	}
	// payload 是解码后的深度检测响应。
	var payload map[string]any
	// decodeErr 保存解码失败原因。
	if decodeErr := json.Unmarshal(recorder.Body.Bytes(), &payload); decodeErr != nil {
		t.Fatalf("深度检测响应无法解码: %v", decodeErr)
	}
	// checks 是响应里的结论数组；单项失败必须以 200 加 fail 状态呈现，而不是整次请求失败。
	checks, isArray := payload["checks"].([]any)
	if !isArray || len(checks) != 1 {
		t.Fatalf("结论数组不符: %v", payload["checks"])
	}
	// item 是解码后的单项结论。
	item, isObject := checks[0].(map[string]any)
	if !isObject || item["status"] != readinessapp.StatusFail {
		t.Fatalf("单项失败未被写入结论: %v", checks[0])
	}
}

// TestPostReadinessChecksRejectsMalformedRequests 验证请求体无法解析时 400 且端口零调用。
func TestPostReadinessChecksRejectsMalformedRequests(t *testing.T) {
	// cases 保存无法解析的请求体与期望文案；这类请求在解码阶段就被拦下，绝不能执行任何检测。
	cases := []struct {
		// name 是子测试名称。
		name string
		// body 是请求体文本。
		body string
		// wantMessage 是期望的固定中文文案。
		wantMessage string
	}{
		{"请求体截断", `{"keys":`, readinessMalformedBodyMessage},
		{"动作键类型错误", `{"keys":"ai_text_ping"}`, readinessMalformedBodyMessage},
		{"请求体包含多个值", `{"keys":[]}{"keys":[]}`, readinessMalformedBodyMessage},
	}
	// testCase 是当前子测试。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// stub 是端口替身；格式错误绝不能让它被调用。
			stub := &readinessPortStub{}
			// server 是只装配该替身的最小 Server。
			server := newReadinessHandlerServer(stub)
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			server.postReadinessChecks(recorder, newReadinessRequest(http.MethodPost, "/api/v1/readiness/checks", testCase.body, true))
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("格式错误状态码应为 400，实际=%d body=%s", recorder.Code, recorder.Body.String())
			}
			if stub.runCalls != 0 {
				t.Fatalf("格式错误不应执行任何检测，实际调用=%d", stub.runCalls)
			}
			// message 是从错误信封解出的对外文案；请求体不可解析时一律是固定文案，不回显解码细节。
			if message := decodeReadinessErrorMessage(t, recorder); message != testCase.wantMessage {
				t.Fatalf("文案应为 %s，实际=%s", testCase.wantMessage, message)
			}
		})
	}
}

// TestPostReadinessChecksForwardsKeysVerbatim 验证 handler 不替应用层过滤、判重或补默认动作键。
// 空数组、未知动作键与检查项标识都必须原样到达端口：合法性判定属于应用层，
// 传输层一旦自行过滤就会与应用层校验规则分叉，让「未登记动作键整体拒绝」变成静默丢弃。
func TestPostReadinessChecksForwardsKeysVerbatim(t *testing.T) {
	// cases 保存应当原样透传的动作键切片。
	cases := []struct {
		// name 是子测试名称。
		name string
		// body 是请求体文本。
		body string
		// wantKeys 是期望到达端口的动作键切片；nil 表示期望端口收到空切片。
		wantKeys []string
	}{
		{"缺少 keys 字段", `{}`, nil},
		{"空动作键数组", `{"keys":[]}`, nil},
		{"未知动作键", `{"keys":["unknown_action"]}`, []string{"unknown_action"}},
		{"检查项标识不是动作键", `{"keys":["` + readinessapp.CheckAccountPresent + `"]}`, []string{readinessapp.CheckAccountPresent}},
		{"混入未知动作键", `{"keys":["` + readinessapp.ActionAITextPing + `","unknown_action"]}`, []string{readinessapp.ActionAITextPing, "unknown_action"}},
	}
	// testCase 是当前子测试。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// stub 是预置了空执行结果的端口替身；本用例只关心入参是否被改写。
			stub := &readinessPortStub{runResult: readinessapp.RunResult{RanAtUnix: 1}}
			// server 是只装配该替身的最小 Server。
			server := newReadinessHandlerServer(stub)
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			server.postReadinessChecks(recorder, newReadinessRequest(http.MethodPost, "/api/v1/readiness/checks", testCase.body, true))
			if stub.runCalls != 1 {
				t.Fatalf("端口应被调用一次，实际=%d", stub.runCalls)
			}
			if len(stub.gotKeys) != len(testCase.wantKeys) {
				t.Fatalf("动作键数量被改写: 期望=%d 实际=%d", len(testCase.wantKeys), len(stub.gotKeys))
			}
			// index 是当前比对的动作键下标。
			for index := range testCase.wantKeys {
				if stub.gotKeys[index] != testCase.wantKeys[index] {
					t.Fatalf("动作键被改写: 期望=%v 实际=%v", testCase.wantKeys, stub.gotKeys)
				}
			}
			// 端口未被改写时按预置结果返回 200；本用例不校验应用层的合法性判定。
			if recorder.Code != http.StatusOK {
				t.Fatalf("透传用例状态码应为 200，实际=%d", recorder.Code)
			}
		})
	}
}

// TestPostReadinessChecksErrorMapping 验证深度检测端点对应用错误的状态码映射。
func TestPostReadinessChecksErrorMapping(t *testing.T) {
	// cases 保存应用错误到期望状态码与期望文案的对应关系；400/403/500 三条路径都必须真实可达。
	cases := []struct {
		// name 是子测试名称。
		name string
		// err 是端口返回的应用错误。
		err error
		// wantStatus 是期望的 HTTP 状态码。
		wantStatus int
		// wantMessage 是期望的固定中文文案。
		wantMessage string
	}{
		{"参数无效", readinessapp.ErrInvalidRequest, http.StatusBadRequest, readinessInvalidRequestMessage},
		{"未登记动作键", readinessapp.ErrUnknownCheckKey, http.StatusBadRequest, readinessUnknownActionKeyMessage},
		{"权限拒绝", readinessapp.ErrForbidden, http.StatusForbidden, readinessForbiddenMessage},
		{"依赖未装配", readinessapp.ErrUnavailable, http.StatusInternalServerError, readinessUnavailableMessage},
		{"未分类失败", errors.New("上游原始报错不得外泄"), http.StatusInternalServerError, readinessCheckRunFailureMessage},
	}
	// testCase 是当前子测试。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// stub 是预置了该错误的端口替身。
			stub := &readinessPortStub{runErr: testCase.err}
			// server 是只装配该替身的最小 Server。
			server := newReadinessHandlerServer(stub)
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			// body 是合法形状的请求体；错误来自应用层而不是请求体。
			body := `{"keys":["` + readinessapp.ActionAITextPing + `"]}`
			server.postReadinessChecks(recorder, newReadinessRequest(http.MethodPost, "/api/v1/readiness/checks", body, true))
			if recorder.Code != testCase.wantStatus {
				t.Fatalf("状态码应为 %d，实际=%d", testCase.wantStatus, recorder.Code)
			}
			// message 是从错误信封解出的对外文案，必须等于该用例声明的固定中文文案。
			if message := decodeReadinessErrorMessage(t, recorder); message != testCase.wantMessage {
				t.Fatalf("文案应为 %s，实际=%s", testCase.wantMessage, message)
			}
			if strings.Contains(recorder.Body.String(), "上游原始报错不得外泄") {
				t.Fatalf("错误响应回显了上游文本: %s", recorder.Body.String())
			}
		})
	}
}

// TestPostReadinessChecksUnauthorized 验证缺失会话时落 401 且端口零调用。
func TestPostReadinessChecksUnauthorized(t *testing.T) {
	// stub 是端口替身；401 分支必须在触碰端口之前返回。
	stub := &readinessPortStub{}
	// server 是只装配该替身的最小 Server。
	server := newReadinessHandlerServer(stub)
	// recorder 捕获 handler 响应。
	recorder := httptest.NewRecorder()
	// body 是合法形状的请求体，用来确认 401 与请求体内容无关。
	body := `{"keys":["` + readinessapp.ActionAITextPing + `"]}`
	server.postReadinessChecks(recorder, newReadinessRequest(http.MethodPost, "/api/v1/readiness/checks", body, false))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("缺失会话状态码应为 401，实际=%d", recorder.Code)
	}
	if stub.runCalls != 0 {
		t.Fatalf("缺失会话时端口不应被调用，实际调用=%d", stub.runCalls)
	}
}

// TestPostReadinessChecksPortMissing 验证能力未接入时落 500 而不是 panic。
func TestPostReadinessChecksPortMissing(t *testing.T) {
	// server 是未注入开卖就绪端口的最小 Server。
	server := newReadinessHandlerServer(nil)
	// recorder 捕获 handler 响应。
	recorder := httptest.NewRecorder()
	// body 是合法形状的请求体，用来确认端口缺失与请求体内容无关。
	body := `{"keys":["` + readinessapp.ActionAITextPing + `"]}`
	server.postReadinessChecks(recorder, newReadinessRequest(http.MethodPost, "/api/v1/readiness/checks", body, true))
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("端口缺失状态码应为 500，实际=%d", recorder.Code)
	}
	// message 是从错误信封解出的对外文案；端口缺失时必须是固定提示，不得泄露装配细节。
	if message := decodeReadinessErrorMessage(t, recorder); message != readinessPortMissingMessage {
		t.Fatalf("端口缺失文案不符: %s", message)
	}
}

// TestPostReadinessDraftsSuccess 验证草拟成功路径归一入参并返回完整响应。
func TestPostReadinessDraftsSuccess(t *testing.T) {
	// stub 是预置了草拟结果的端口替身；既有配置正文必须原样进入响应。
	stub := &readinessPortStub{draft: readinessapp.Draft{
		Category:             readinessHandlerTestCategory,
		Keywords:             []readinessapp.DraftKeyword{{Keyword: "包邮吗", Reply: "本店商品均包邮"}},
		DefaultReply:         "草拟默认回复",
		ExistingDefaultReply: "既有默认回复",
		DeliveryTemplates:    []readinessapp.DraftDeliveryTemplate{{Name: "常规发货说明", Messages: []string{"感谢购买"}}},
		ShopRules:            "草拟店铺规则",
		ExistingShopRules:    "既有店铺规则",
		Notices:              []string{"本次结果只是草拟建议"},
	}}
	// server 是只装配该替身的最小 Server。
	server := newReadinessHandlerServer(stub)
	// recorder 捕获 handler 响应。
	recorder := httptest.NewRecorder()
	// body 里的账号标识与品类都带首尾空白，用来确认 handler 归一后再传给应用层。
	body := `{"cookie_id":"  ` + readinessHandlerTestCookieID + `  ","category":"  ` + readinessHandlerTestCategory + `  "}`
	server.postReadinessDrafts(recorder, newReadinessRequest(http.MethodPost, "/api/v1/readiness/drafts", body, true))
	if recorder.Code != http.StatusOK {
		t.Fatalf("草拟成功路径状态码应为 200，实际=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if stub.draftCalls != 1 || stub.gotUserID != readinessHandlerTestUserID {
		t.Fatalf("草拟端口调用不符: calls=%d user=%d", stub.draftCalls, stub.gotUserID)
	}
	if stub.gotCookieID != readinessHandlerTestCookieID || stub.gotCategory != readinessHandlerTestCategory {
		t.Fatalf("草拟入参未归一: cookie=%q category=%q", stub.gotCookieID, stub.gotCategory)
	}
	// payload 是解码后的草拟响应。
	var payload map[string]any
	// decodeErr 保存解码失败原因。
	if decodeErr := json.Unmarshal(recorder.Body.Bytes(), &payload); decodeErr != nil {
		t.Fatalf("草拟响应无法解码: %v", decodeErr)
	}
	if payload["existing_default_reply"] != "既有默认回复" || payload["existing_shop_rules"] != "既有店铺规则" {
		t.Fatalf("既有配置正文丢失: %v", payload)
	}
}

// TestPostReadinessDraftsRejectsEmptyFields 验证缺账号或缺品类时 400 且端口零调用。
func TestPostReadinessDraftsRejectsEmptyFields(t *testing.T) {
	// cases 保存非法请求体与期望文案；空白值绝不能退化成默认品类去消耗模型调用。
	cases := []struct {
		// name 是子测试名称。
		name string
		// body 是请求体文本。
		body string
		// wantMessage 是期望的固定中文文案。
		wantMessage string
	}{
		{"缺少账号标识", `{"category":"` + readinessHandlerTestCategory + `"}`, readinessDraftEmptyCookieIDMessage},
		{"账号标识全空白", `{"cookie_id":"   ","category":"` + readinessHandlerTestCategory + `"}`, readinessDraftEmptyCookieIDMessage},
		{"缺少主营品类", `{"cookie_id":"` + readinessHandlerTestCookieID + `"}`, readinessDraftEmptyCategoryMessage},
		{"主营品类全空白", `{"cookie_id":"` + readinessHandlerTestCookieID + `","category":"  "}`, readinessDraftEmptyCategoryMessage},
	}
	// testCase 是当前子测试。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// stub 是端口替身；参数无效绝不能让它被调用。
			stub := &readinessPortStub{}
			// server 是只装配该替身的最小 Server。
			server := newReadinessHandlerServer(stub)
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			server.postReadinessDrafts(recorder, newReadinessRequest(http.MethodPost, "/api/v1/readiness/drafts", testCase.body, true))
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("非法请求状态码应为 400，实际=%d body=%s", recorder.Code, recorder.Body.String())
			}
			if stub.draftCalls != 0 {
				t.Fatalf("非法请求不应调用模型，实际调用=%d", stub.draftCalls)
			}
			// message 是从错误信封解出的对外文案；参数无效时必须按入参缺失种类给出固定提示。
			if message := decodeReadinessErrorMessage(t, recorder); message != testCase.wantMessage {
				t.Fatalf("文案应为 %s，实际=%s", testCase.wantMessage, message)
			}
		})
	}
}

// TestPostReadinessDraftsRejectsMalformedBody 验证请求体不可解析时 400 且端口零调用。
func TestPostReadinessDraftsRejectsMalformedBody(t *testing.T) {
	// stub 是端口替身；格式错误绝不能让它被调用。
	stub := &readinessPortStub{}
	// server 是只装配该替身的最小 Server。
	server := newReadinessHandlerServer(stub)
	// recorder 捕获 handler 响应。
	recorder := httptest.NewRecorder()
	server.postReadinessDrafts(recorder, newReadinessRequest(http.MethodPost, "/api/v1/readiness/drafts", `{"cookie_id":`, true))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("格式错误状态码应为 400，实际=%d", recorder.Code)
	}
	if stub.draftCalls != 0 {
		t.Fatalf("格式错误不应调用模型，实际调用=%d", stub.draftCalls)
	}
	// message 是从错误信封解出的对外文案；请求体不可解析时一律是固定文案，不回显解码细节。
	if message := decodeReadinessErrorMessage(t, recorder); message != readinessMalformedBodyMessage {
		t.Fatalf("格式错误文案不符: %s", message)
	}
}

// TestPostReadinessDraftsErrorMapping 验证草拟端点对应用错误的状态码映射。
func TestPostReadinessDraftsErrorMapping(t *testing.T) {
	// cases 保存应用错误到期望状态码与期望文案的对应关系；400/403/404/500/502 五条路径都必须真实可达。
	cases := []struct {
		// name 是子测试名称。
		name string
		// err 是端口返回的应用错误。
		err error
		// wantStatus 是期望的 HTTP 状态码。
		wantStatus int
		// wantMessage 是期望的固定中文文案。
		wantMessage string
	}{
		{"参数无效", readinessapp.ErrInvalidRequest, http.StatusBadRequest, readinessInvalidRequestMessage},
		{"权限拒绝", readinessapp.ErrForbidden, http.StatusForbidden, readinessForbiddenMessage},
		{"账号不归属", readinessapp.ErrAccountNotFound, http.StatusNotFound, readinessAccountNotFoundMessage},
		{"依赖未装配", readinessapp.ErrUnavailable, http.StatusInternalServerError, readinessUnavailableMessage},
		{"上游不可用", readinessapp.ErrDraftUnavailable, http.StatusBadGateway, readinessDraftUpstreamMessage},
		{"未分类失败", errors.New("既有话术读取失败细节不得外泄"), http.StatusInternalServerError, readinessDraftFailureMessage},
	}
	// testCase 是当前子测试。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// stub 是预置了该错误的端口替身。
			stub := &readinessPortStub{draftErr: testCase.err}
			// server 是只装配该替身的最小 Server。
			server := newReadinessHandlerServer(stub)
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			// body 是合法形状的请求体；错误来自应用层而不是请求体。
			body := `{"cookie_id":"` + readinessHandlerTestCookieID + `","category":"` + readinessHandlerTestCategory + `"}`
			server.postReadinessDrafts(recorder, newReadinessRequest(http.MethodPost, "/api/v1/readiness/drafts", body, true))
			if recorder.Code != testCase.wantStatus {
				t.Fatalf("状态码应为 %d，实际=%d", testCase.wantStatus, recorder.Code)
			}
			// message 是从错误信封解出的对外文案，必须等于该用例声明的固定中文文案。
			if message := decodeReadinessErrorMessage(t, recorder); message != testCase.wantMessage {
				t.Fatalf("文案应为 %s，实际=%s", testCase.wantMessage, message)
			}
			if strings.Contains(recorder.Body.String(), "既有话术读取失败细节不得外泄") {
				t.Fatalf("错误响应回显了底层文本: %s", recorder.Body.String())
			}
		})
	}
}

// TestPostReadinessDraftsUnauthorized 验证缺失会话时落 401 且端口零调用。
func TestPostReadinessDraftsUnauthorized(t *testing.T) {
	// stub 是端口替身；401 分支必须在触碰端口之前返回。
	stub := &readinessPortStub{}
	// server 是只装配该替身的最小 Server。
	server := newReadinessHandlerServer(stub)
	// recorder 捕获 handler 响应。
	recorder := httptest.NewRecorder()
	// body 是合法形状的请求体，用来确认 401 与请求体内容无关。
	body := `{"cookie_id":"` + readinessHandlerTestCookieID + `","category":"` + readinessHandlerTestCategory + `"}`
	server.postReadinessDrafts(recorder, newReadinessRequest(http.MethodPost, "/api/v1/readiness/drafts", body, false))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("缺失会话状态码应为 401，实际=%d", recorder.Code)
	}
	if stub.draftCalls != 0 {
		t.Fatalf("缺失会话时端口不应被调用，实际调用=%d", stub.draftCalls)
	}
}

// TestReadinessHandlersContract 用端口替身覆盖开卖就绪三个成功响应契约并登记 operationId。
//
// 本场景直接调用 Handler 并使用端口替身：真实应用层会让深度检测消耗 AI token 并真实发出通知，
// 草拟端点会真实调用一次模型。用替身才能保证契约断言零 token、零通知、零模型调用、零平台请求。
// 三个响应都必须通过 OpenAPI 响应校验并登记 operationId，否则成功覆盖门禁会判它们缺少真实成功场景。
func TestReadinessHandlersContract(t *testing.T) {
	// stub 是预置了快照、深度检测与草拟结果的端口替身；三个方法都不触达任何真实上游服务。
	stub := &readinessPortStub{
		snapshot: healthyReadinessSnapshot(),
		runResult: readinessapp.RunResult{
			RanAtUnix: 1700000002,
			Checks: []readinessapp.CheckItem{{
				Key: readinessapp.CheckAITextConnectivity, Title: "AI 文本模型连通性", Group: readinessapp.GroupAI,
				Status: readinessapp.StatusPass, Detail: "深度检测通过", ActionKey: readinessapp.ActionAITextPing, Blocking: true,
			}},
		},
		draft: readinessapp.Draft{
			Category:             readinessHandlerTestCategory,
			Keywords:             []readinessapp.DraftKeyword{{Keyword: "包邮吗", Reply: "本店商品均包邮"}},
			DefaultReply:         "草拟默认回复",
			ExistingDefaultReply: "既有默认回复",
			DeliveryTemplates:    []readinessapp.DraftDeliveryTemplate{{Name: "常规发货说明", Messages: []string{"感谢购买"}}},
			ShopRules:            "草拟店铺规则",
			ExistingShopRules:    "既有店铺规则",
			Notices:              []string{"本次结果只是草拟建议，后端不会写入任何配置"},
		},
	}
	// server 是只装配该替身的最小 Server。
	server := newReadinessHandlerServer(stub)
	// snapshotRecorder 捕获快照 Handler 的真实响应。
	snapshotRecorder := httptest.NewRecorder()
	// snapshotRequest 是带管理员会话的快照读取请求；读取快照零平台请求、零 token、零外部副作用。
	snapshotRequest := newReadinessRequest(http.MethodGet, "/api/v1/readiness/snapshot", "", true)
	server.getReadinessSnapshot(snapshotRecorder, snapshotRequest)
	assertOpenAPIRecordedSuccessResponse(t, snapshotRequest, snapshotRecorder)
	// checksRecorder 捕获深度检测 Handler 的真实响应。
	checksRecorder := httptest.NewRecorder()
	// checksRequest 只带一个已登记动作键；替身不会因此真实消耗 token 或真实发出通知。
	checksRequest := newReadinessRequest(http.MethodPost, "/api/v1/readiness/checks",
		`{"keys":["`+readinessapp.ActionAITextPing+`"]}`, true)
	server.postReadinessChecks(checksRecorder, checksRequest)
	assertOpenAPIRecordedSuccessResponse(t, checksRequest, checksRecorder)
	// draftRecorder 捕获草拟 Handler 的真实响应。
	draftRecorder := httptest.NewRecorder()
	// draftRequest 的账号标识与主营品类都非空；替身不做归属校验，因此本场景零模型调用。
	draftRequest := newReadinessRequest(http.MethodPost, "/api/v1/readiness/drafts",
		`{"cookie_id":"`+readinessHandlerTestCookieID+`","category":"`+readinessHandlerTestCategory+`"}`, true)
	server.postReadinessDrafts(draftRecorder, draftRequest)
	assertOpenAPIRecordedSuccessResponse(t, draftRequest, draftRecorder)
	if stub.snapshotCalls != 1 || stub.runCalls != 1 || stub.draftCalls != 1 {
		t.Fatalf("三个端点必须各调用端口一次: snapshot=%d checks=%d drafts=%d",
			stub.snapshotCalls, stub.runCalls, stub.draftCalls)
	}
}

// TestPostReadinessDraftsPortMissing 验证能力未接入时落 502 而不是 panic。
func TestPostReadinessDraftsPortMissing(t *testing.T) {
	// server 是未注入开卖就绪端口的最小 Server。
	server := newReadinessHandlerServer(nil)
	// recorder 捕获 handler 响应。
	recorder := httptest.NewRecorder()
	// body 是合法形状的请求体，用来确认端口缺失与请求体内容无关。
	body := `{"cookie_id":"` + readinessHandlerTestCookieID + `","category":"` + readinessHandlerTestCategory + `"}`
	server.postReadinessDrafts(recorder, newReadinessRequest(http.MethodPost, "/api/v1/readiness/drafts", body, true))
	if recorder.Code != http.StatusBadGateway {
		t.Fatalf("端口缺失状态码应为 502，实际=%d", recorder.Code)
	}
	// message 是从错误信封解出的对外文案；草拟能力缺失时必须是固定提示，不得泄露装配细节。
	if message := decodeReadinessErrorMessage(t, recorder); message != readinessDraftPortMissingMessage {
		t.Fatalf("端口缺失文案不符: %s", message)
	}
}
