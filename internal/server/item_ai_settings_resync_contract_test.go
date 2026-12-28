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

	accountapp "xianyu-go/internal/application/account"
	itemapp "xianyu-go/internal/application/items"
	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/auth"
	"xianyu-go/internal/db"
)

// resyncTestUserID 是契约测试固定使用的登录用户主键；所有 Port 替身都按它判断归属。
const resyncTestUserID int64 = 7

// resyncTestCookieID 是契约测试固定使用的上架账号标识。
const resyncTestCookieID = "acc1"

// resyncTestItemID 是契约测试固定使用的平台商品标识。
const resyncTestItemID = "item-resync"

// resyncTestPath 是重同步端点的真实版本化路径；契约断言依赖它匹配 OpenAPI operation。
const resyncTestPath = "/api/v1/items/acc1/item-resync/ai-settings/resync"

// errResyncTestInternal 模拟底层仓储或知识库写入失败；其原文绝不允许出现在任何响应体中。
var errResyncTestInternal = errors.New("知识库写入失败：sql: no such table item_ai_settings at /var/lib/ydisks/data.db")

// fakeItemKnowledgeResyncPort 是重同步 Port 的确定性替身：只回放预设结果，不触碰数据库或平台。
type fakeItemKnowledgeResyncPort struct {
	// facts 是成功路径返回的系统区正文；本端点不透传它，只用于确认替身确实被调用。
	facts string
	// syncedAtUnix 是成功路径返回的同步时间（Unix 秒）。
	syncedAtUnix int64
	// err 是本次调用要返回的应用层错误；nil 表示重同步成功。
	err error
	// calls 记录本替身被调用的次数，用于证明授权失败路径不会越权调用重同步。
	calls int
	// seenUserID 保存最近一次调用收到的用户主键，用于验证授权口径没有被替换。
	seenUserID int64
}

// ResyncItemFacts 回放预设的重同步结果，并记录调用参数供契约断言使用。
// 本方法不接收也不返回任何凭证：重同步只写知识库系统区，端口签名里不存在敏感字段。
func (fake *fakeItemKnowledgeResyncPort) ResyncItemFacts(_ context.Context, userID int64, _ string, _ string) (string, int64, error) {
	fake.calls++
	fake.seenUserID = userID
	return fake.facts, fake.syncedAtUnix, fake.err
}

// fakeItemAISettingsPort 是商品 AI 配置 Port 的确定性替身：只回放预设的完整配置或错误。
type fakeItemAISettingsPort struct {
	// settings 是 Get 返回的完整配置；重同步成功后必须由它重新读出，而不是由重同步返回值拼装。
	settings itemapp.ItemAISettings
	// err 是 Get 要返回的应用层错误；nil 表示读取成功。
	err error
	// getCalls 记录读取次数，用于证明成功响应确实来自重同步之后的重新读取。
	getCalls int
}

// Get 回放预设的完整商品 AI 配置。
func (fake *fakeItemAISettingsPort) Get(_ context.Context, _ int64, _ string, _ string) (itemapp.ItemAISettings, error) {
	fake.getCalls++
	return fake.settings, fake.err
}

// Save 在本契约测试中不允许被调用：重同步端点只写系统区，绝不能触碰人工保存路径。
func (fake *fakeItemAISettingsPort) Save(_ context.Context, _ int64, _ itemapp.ItemAISettings) error {
	return errors.New("重同步端点禁止调用人工区保存")
}

// fakeAccountSummaryPort 是账号归属 Port 的确定性替身：只用于让 requireCookieOwnership 走通或拒绝。
type fakeAccountSummaryPort struct {
	// ownershipErr 是 RequireOwnership 要返回的错误；nil 表示当前会话拥有该账号。
	ownershipErr error
}

// ListOwnedIDs 在本契约测试中不参与授权判断，返回空集合即可。
func (fake fakeAccountSummaryPort) ListOwnedIDs(context.Context, int64) ([]string, error) {
	return nil, nil
}

// ListSummaries 在本契约测试中不参与授权判断，返回空集合即可。
func (fake fakeAccountSummaryPort) ListSummaries(context.Context, int64) ([]accountapp.AccountSummary, error) {
	return nil, nil
}

// GetOwnedSummary 在本契约测试中不参与授权判断，返回零值摘要即可。
func (fake fakeAccountSummaryPort) GetOwnedSummary(context.Context, int64, string) (accountapp.AccountSummary, error) {
	return accountapp.AccountSummary{}, nil
}

// ExistsOwned 在本契约测试中不参与授权判断，恒返回假。
func (fake fakeAccountSummaryPort) ExistsOwned(context.Context, int64, string) (bool, error) {
	return false, nil
}

// StatusOwned 在本契约测试中不参与授权判断，恒返回假。
func (fake fakeAccountSummaryPort) StatusOwned(context.Context, int64, string) (bool, error) {
	return false, nil
}

// RequireOwnership 回放预设的账号归属结果；它只读所有权元数据，不解密任何凭证。
func (fake fakeAccountSummaryPort) RequireOwnership(context.Context, int64, string) error {
	return fake.ownershipErr
}

// ListAdminSummaries 在本契约测试中不参与授权判断，返回空集合即可。
func (fake fakeAccountSummaryPort) ListAdminSummaries(context.Context) ([]accountapp.AdminAccountSummary, error) {
	return nil, nil
}

// newResyncContractServer 构造只挂载重同步端点的最小 transport，不连接数据库也不启动监听。
// 中间件链与生产一致（认证中间件 + RequireAuth），因此未注入会话的请求会被真实拒绝。
func newResyncContractServer(t *testing.T, ownership fakeAccountSummaryPort, resync *fakeItemKnowledgeResyncPort, settings *fakeItemAISettingsPort) http.Handler {
	t.Helper()
	// input 是仅注入本契约所需 Port 的快照；其余 Port 保持零值，本端点不会读取它们。
	input := ApplicationPortsInput{AccountSummaries: ownership, ItemAISettings: settings}
	if resync != nil {
		// 组合根未接入商品用例时保持零值，用于验证能力缺失的兜底分支。
		input.ItemKnowledgeResync = resync
	}
	// srv 是仅注入上述 Port 的 transport 实例。
	srv := &Server{applications: NewApplicationPorts(input)}
	// router 是仅暴露重同步端点的 chi 路由树，路径参数解析与生产挂载方式完全一致。
	router := chi.NewRouter()
	router.Group(func(r chi.Router) {
		r.Use(auth.RequireAuth)
		r.Post("/api/v1/items/{cookie_id}/{item_id}/ai-settings/resync", srv.resyncItemAISettings)
	})
	return router
}

// newResyncContractRequest 构造带认证会话的重同步请求；会话直接注入上下文，不依赖 Cookie 解析。
func newResyncContractRequest() *http.Request {
	// request 是无请求体的重同步请求；本端点不接受任何输入，只由路径参数定位商品。
	request := httptest.NewRequest(http.MethodPost, resyncTestPath, nil)
	// session 是认证中间件等价注入的会话，仅包含用户主键与登录名，不含任何凭证。
	session := &db.Session{SessionID: "resync-contract", UserID: resyncTestUserID, Username: "contract"}
	return request.WithContext(auth.WithSession(request.Context(), session))
}

// TestItemKnowledgeResyncReturnsCompleteSettings 验证重同步成功后返回重新读取的完整配置 DTO，而不是只有系统区文本。
func TestItemKnowledgeResyncReturnsCompleteSettings(t *testing.T) {
	// resync 是成功路径的重同步替身，写入的系统区正文与同步时间都由它给出。
	resync := &fakeItemKnowledgeResyncPort{facts: "验货结论：已通过", syncedAtUnix: 1700000000}
	// settings 是重同步落库后重新读取的完整配置：人工区与接管标记必须原样保留。
	settings := &fakeItemAISettingsPort{settings: itemapp.ItemAISettings{
		CookieID:            resyncTestCookieID,
		ItemID:              resyncTestItemID,
		Override:            "enabled",
		Context:             "24 小时内发货",
		SyncedContext:       "验货结论：已通过",
		ContextManualLocked: true,
		SyncedAtUnix:        1700000000,
	}}
	// handler 是仅挂载重同步端点的最小路由树。
	handler := newResyncContractServer(t, fakeAccountSummaryPort{}, resync, settings)
	// request 是带认证会话的重同步请求。
	request := newResyncContractRequest()
	// recorder 捕获真实 handler 的完整响应。
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	assertOpenAPISuccessResponse(t, request, recorder)
	// response 是重同步成功后返回的完整商品 AI 配置 DTO。
	var response itemAISettingsResponse
	// decodeErr 是响应 JSON 反序列化失败的原因。
	if decodeErr := json.Unmarshal(recorder.Body.Bytes(), &response); decodeErr != nil {
		t.Fatalf("解码重同步响应失败: %v", decodeErr)
	}
	if response.CookieID != resyncTestCookieID || response.ItemID != resyncTestItemID {
		t.Fatalf("重同步响应定位信息异常: %+v", response)
	}
	if response.AIOverride != "enabled" || response.ItemContext != "24 小时内发货" || !response.ContextManualLocked {
		t.Fatalf("重同步不得改动人工区与接管标记: %+v", response)
	}
	if response.SyncedContext != "验货结论：已通过" || response.SyncedAtUnix != 1700000000 {
		t.Fatalf("重同步响应系统区异常: %+v", response)
	}
	if resync.calls != 1 || resync.seenUserID != resyncTestUserID || settings.getCalls != 1 {
		t.Fatalf("重同步调用口径异常: calls=%d userID=%d getCalls=%d", resync.calls, resync.seenUserID, settings.getCalls)
	}
}

// TestItemKnowledgeResyncMapsApplicationErrors 验证重同步链路的每个稳定应用错误都映射到契约声明的状态码。
func TestItemKnowledgeResyncMapsApplicationErrors(t *testing.T) {
	// cases 覆盖任务书要求的全部稳定错误映射；wantStatus 必须与 OpenAPI 已声明状态一致。
	cases := []struct {
		// name 是当前错误映射场景名称。
		name string
		// resyncErr 是重同步 Port 返回的应用层错误。
		resyncErr error
		// wantStatus 是该错误必须映射的 HTTP 状态码。
		wantStatus int
	}{
		{name: "无关联采购单", resyncErr: resaleapp.ErrKnowledgeResyncNoListedPurchase, wantStatus: http.StatusNotFound},
		{name: "无验货记录", resyncErr: resaleapp.ErrInspectionNotFound, wantStatus: http.StatusConflict},
		{name: "验货未通过", resyncErr: resaleapp.ErrInspectionNotPassed, wantStatus: http.StatusConflict},
		{name: "草稿不存在", resyncErr: resaleapp.ErrDraftNotFound, wantStatus: http.StatusNotFound},
		{name: "商品配置越权", resyncErr: itemapp.ErrItemAISettingsForbidden, wantStatus: http.StatusForbidden},
		{name: "商品不存在", resyncErr: itemapp.ErrItemAISettingsItemNotFound, wantStatus: http.StatusNotFound},
	}
	// testCase 是当前执行的错误映射场景。
	for _, testCase := range cases {
		// testCase 保存当前场景实例，避免子测试闭包捕获循环变量。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// resync 是返回预设错误的重同步替身。
			resync := &fakeItemKnowledgeResyncPort{err: testCase.resyncErr}
			// settings 是本场景不得被读取的配置替身；失败路径不允许再读一次配置。
			settings := &fakeItemAISettingsPort{}
			// handler 是仅挂载重同步端点的最小路由树。
			handler := newResyncContractServer(t, fakeAccountSummaryPort{}, resync, settings)
			// request 是带认证会话的重同步请求。
			request := newResyncContractRequest()
			// recorder 捕获真实 handler 的失败响应。
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			if recorder.Code != testCase.wantStatus {
				t.Fatalf("状态码错误: got=%d want=%d body=%s", recorder.Code, testCase.wantStatus, recorder.Body.String())
			}
			assertOpenAPIResponse(t, request, recorder)
			if settings.getCalls != 0 {
				t.Fatalf("失败路径不得重新读取商品配置: getCalls=%d", settings.getCalls)
			}
		})
	}
}

// TestItemKnowledgeResyncRejectsForeignAccount 验证账号越权由既有归属校验拒绝，且不会调用重同步能力。
func TestItemKnowledgeResyncRejectsForeignAccount(t *testing.T) {
	// resync 是本场景绝不允许被调用的重同步替身。
	resync := &fakeItemKnowledgeResyncPort{}
	// settings 是本场景绝不允许被读取的配置替身。
	settings := &fakeItemAISettingsPort{}
	// handler 的归属 Port 恒返回越权错误，复用 requireCookieOwnership 的既有授权口径。
	handler := newResyncContractServer(t, fakeAccountSummaryPort{ownershipErr: accountapp.ErrForbidden}, resync, settings)
	// request 是带认证会话的重同步请求。
	request := newResyncContractRequest()
	// recorder 捕获越权响应。
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("越权必须返回 403: status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	assertOpenAPIResponse(t, request, recorder)
	if resync.calls != 0 || settings.getCalls != 0 {
		t.Fatalf("越权请求不得触达业务能力: calls=%d getCalls=%d", resync.calls, settings.getCalls)
	}
}

// TestItemKnowledgeResyncHidesInternalFailure 验证内部错误统一返回固定文案，绝不把底层失败细节透给客户端。
func TestItemKnowledgeResyncHidesInternalFailure(t *testing.T) {
	// resync 是返回底层仓储错误的重同步替身。
	resync := &fakeItemKnowledgeResyncPort{err: errResyncTestInternal}
	// settings 是本场景不得被读取的配置替身。
	settings := &fakeItemAISettingsPort{}
	// handler 是仅挂载重同步端点的最小路由树。
	handler := newResyncContractServer(t, fakeAccountSummaryPort{}, resync, settings)
	// request 是带认证会话的重同步请求。
	request := newResyncContractRequest()
	// recorder 捕获内部错误响应。
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("内部错误必须返回 500: status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	assertOpenAPIResponse(t, request, recorder)
	// body 是本次失败响应的原始文本，用于确认底层细节没有泄露。
	body := recorder.Body.String()
	if !strings.Contains(body, "商品知识库重同步失败") {
		t.Fatalf("500 响应必须使用固定文案: %s", body)
	}
	if strings.Contains(body, "sql") || strings.Contains(body, "item_ai_settings") || strings.Contains(body, "/var/lib/ydisks") {
		t.Fatalf("500 响应泄露底层错误细节: %s", body)
	}
}

// TestItemKnowledgeResyncRejectsUnauthenticated 验证缺少会话时由认证中间件拒绝，不触达任何业务能力。
func TestItemKnowledgeResyncRejectsUnauthenticated(t *testing.T) {
	// resync 是本场景绝不允许被调用的重同步替身。
	resync := &fakeItemKnowledgeResyncPort{}
	// settings 是本场景绝不允许被读取的配置替身。
	settings := &fakeItemAISettingsPort{}
	// handler 是仅挂载重同步端点的最小路由树。
	handler := newResyncContractServer(t, fakeAccountSummaryPort{}, resync, settings)
	// request 是刻意不注入会话的重同步请求。
	request := httptest.NewRequest(http.MethodPost, resyncTestPath, nil)
	// recorder 捕获未认证响应。
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("未认证必须返回 401: status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	assertOpenAPIResponse(t, request, recorder)
	if resync.calls != 0 || settings.getCalls != 0 {
		t.Fatalf("未认证请求不得触达业务能力: calls=%d getCalls=%d", resync.calls, settings.getCalls)
	}
}

// TestItemKnowledgeResyncWithoutPortReturnsFixedFailure 验证组合根未接入重同步能力时返回固定 500 且不 panic。
func TestItemKnowledgeResyncWithoutPortReturnsFixedFailure(t *testing.T) {
	// settings 是本场景不得被读取的配置替身；能力缺失时不允许绕过重同步直接读配置。
	settings := &fakeItemAISettingsPort{}
	// handler 的重同步 Port 保持零值，模拟组合根未接入商品用例的降级态。
	handler := newResyncContractServer(t, fakeAccountSummaryPort{}, nil, settings)
	// request 是带认证会话的重同步请求。
	request := newResyncContractRequest()
	// recorder 捕获能力缺失响应。
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("能力缺失必须返回 500: status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	assertOpenAPIResponse(t, request, recorder)
	if !strings.Contains(recorder.Body.String(), "商品知识库重同步失败") {
		t.Fatalf("能力缺失响应必须使用固定文案: %s", recorder.Body.String())
	}
	if settings.getCalls != 0 {
		t.Fatalf("能力缺失时不得读取商品配置: getCalls=%d", settings.getCalls)
	}
}
