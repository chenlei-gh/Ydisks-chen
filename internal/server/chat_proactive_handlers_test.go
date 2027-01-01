package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	chatapp "xianyu-go/internal/application/chat"
)

// TestProactiveBlockDetails 验证阻断响应保留会话提示和标准等待时间。
func TestProactiveBlockDetails(t *testing.T) {
	// response 只捕获内存响应，不连接平台。
	response := httptest.NewRecorder()
	(&Server{}).writeProactiveChatError(response, httptest.NewRequest(http.MethodPost, "/", nil), "", "test-chat", &chatapp.ProactiveBlock{Kind: "session_expired", Seconds: 42})
	// body 保存统一错误包，核对既有和新增详情共存。
	body := response.Body.String()
	if response.Code != 429 || response.Header().Get("Retry-After") != "42" || !strings.Contains(body, `"retry_after_seconds":42`) || !strings.Contains(body, `"error_kind":"session_expired"`) || !strings.Contains(body, "test-chat") {
		t.Fatal("熔断响应详情不完整")
	}
}

// proactiveChatHandlerPort 在测试默认聊天端口上实现主动开聊扩展接口。
type proactiveChatHandlerPort struct {
	// contractChatPort 提供无关聊天端口的默认实现。
	contractChatPort
	// unavailable 模拟主动开聊底座未装配。
	unavailable bool
	// result 是主动开聊成功或幂等回放返回值。
	result chatapp.StartProactiveChatResult
	// err 是主动开聊预设错误。
	err error
}

// ProactiveChatAvailable 报告测试主动开聊底座是否就绪。
func (port *proactiveChatHandlerPort) ProactiveChatAvailable() bool { return !port.unavailable }

// StartProactiveChat 返回预设结果或错误。
func (port *proactiveChatHandlerPort) StartProactiveChat(context.Context, chatapp.StartProactiveChatInput) (chatapp.StartProactiveChatResult, error) {
	return port.result, port.err
}

// TestProactiveChatHandlerResponsesAndErrors 验证主动开聊端点的成功、幂等回放与统一错误包映射。
func TestProactiveChatHandlerResponsesAndErrors(t *testing.T) {
	// server、cleanup 分别是独立测试服务与资源释放函数。
	server, _, cleanup := newTestServer(t)
	defer cleanup()
	// handler 是挂载完整路由与认证中间件的 HTTP Router。
	handler := server.Router()
	// sessionCookie 是管理员登录认证 Cookie。
	sessionCookie := loginHelper(t, handler)
	// validBody 是合法的主动开聊 JSON 请求。
	validBody := `{"account_id":"acc1","item_id":"item-1","request_key":"req-1","text":"您好，请问还在吗"}`

	// cases 覆盖 201 成功、200 幂等回放及所有关键错误状态码。
	cases := []struct {
		name       string
		body       string
		port       *proactiveChatHandlerPort
		wantStatus int
		wantCode   string
		wantChatID string
	}{
		{
			name: "created reused",
			body: validBody,
			port: &proactiveChatHandlerPort{result: chatapp.StartProactiveChatResult{
				Record: chatapp.ProactiveOutreachRecord{
					ID: 1, AccountID: "acc1", ItemID: "item-1", SellerID: "seller-1",
					ChatID: "cid-1", RequestKey: "req-1", Status: chatapp.ProactiveStatusReused, MessageKey: "msg-1",
				},
				Reused:  true,
				Message: &chatapp.Message{AccountID: "acc1", ChatID: "cid-1", MessageKey: "msg-1", Direction: "outgoing", MessageType: "text", Content: "您好，请问还在吗", Status: "sent"},
			}},
			wantStatus: http.StatusCreated,
		},
		{
			name: "idempotent replay",
			body: validBody,
			port: &proactiveChatHandlerPort{result: chatapp.StartProactiveChatResult{
				Record: chatapp.ProactiveOutreachRecord{
					ID: 1, AccountID: "acc1", ItemID: "item-1", SellerID: "seller-1",
					ChatID: "cid-1", RequestKey: "req-1", Status: chatapp.ProactiveStatusReused,
				},
				Reused:           true,
				IdempotentReplay: true,
			}},
			wantStatus: http.StatusOK,
		},
		{name: "invalid json", body: "{", port: &proactiveChatHandlerPort{}, wantStatus: http.StatusBadRequest, wantCode: "chat_proactive_invalid"},
		{name: "unavailable service", body: validBody, port: &proactiveChatHandlerPort{unavailable: true}, wantStatus: http.StatusServiceUnavailable, wantCode: "chat_proactive_unavailable"},
		{name: "creator unavailable", body: validBody, port: &proactiveChatHandlerPort{err: chatapp.ErrSessionCreatorUnavailable}, wantStatus: http.StatusServiceUnavailable, wantCode: "chat_session_creator_unavailable"},
		{name: "forbidden account", body: validBody, port: &proactiveChatHandlerPort{err: chatapp.ErrProactiveForbidden}, wantStatus: http.StatusForbidden, wantCode: "chat_session_forbidden"},
		{name: "duplicate target", body: validBody, port: &proactiveChatHandlerPort{err: chatapp.ErrProactiveDuplicate}, wantStatus: http.StatusConflict, wantCode: "chat_proactive_duplicate"},
		{name: "rate limited", body: validBody, port: &proactiveChatHandlerPort{err: chatapp.ErrProactiveRateLimited}, wantStatus: http.StatusTooManyRequests, wantCode: "chat_proactive_rate_limited"},
		{name: "risk blocked", body: validBody, port: &proactiveChatHandlerPort{err: chatapp.ErrProactiveRiskBlocked}, wantStatus: http.StatusTooManyRequests, wantCode: "chat_proactive_risk_blocked"},
		{name: "send uncertain", body: validBody, port: &proactiveChatHandlerPort{err: chatapp.ErrSendUncertain}, wantStatus: http.StatusBadGateway, wantCode: "chat_proactive_send_uncertain"},
		{
			name: "send failed keeps chat_id in details",
			body: validBody,
			port: &proactiveChatHandlerPort{
				result: chatapp.StartProactiveChatResult{Record: chatapp.ProactiveOutreachRecord{ChatID: "cid-created-9"}},
				err:    chatapp.ErrSendRejected,
			},
			wantStatus: http.StatusBadGateway,
			wantCode:   "chat_proactive_send_failed",
			wantChatID: "cid-created-9",
		},
	}

	for _ /* tc 是当前验证的测试用例。 */, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server.applications.chat = tc.port
			// req 是构造的主动开聊 HTTP 请求。
			req := httptest.NewRequest(http.MethodPost, "/api/v1/chat/proactive", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			req.AddCookie(sessionCookie)
			// rec 用于捕获 handler 输出的 HTTP 响应。
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("状态码不符: got=%d want=%d body=%s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if tc.wantCode != "" {
				// payload 保存统一错误响应体。
				var payload struct {
					Code    string         `json:"code"`
					Details map[string]any `json:"details"`
				}
				// err 保存反序列化统一错误包时的错误。
				if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
					t.Fatalf("解析错误响应失败: %v body=%s", err, rec.Body.String())
				}
				if payload.Code != tc.wantCode {
					t.Fatalf("错误码不符: got=%q want=%q", payload.Code, tc.wantCode)
				}
				if tc.wantChatID != "" {
					// gotChatID 是从统一错误包 details 中提取的已创建会话标识。
					gotChatID, _ := payload.Details["chat_id"].(string)
					if gotChatID != tc.wantChatID {
						t.Fatalf("错误详情 chat_id 不符: got=%q want=%q details=%+v", gotChatID, tc.wantChatID, payload.Details)
					}
				}
			}
		})
	}
}

// proactiveRiskResetHandlerPort 模拟支持管理员解除熔断的聊天应用端口。
type proactiveRiskResetHandlerPort struct {
// contractChatPort 提供无关聊天端口默认实现。
contractChatPort
// clearedCount 是预设返回解除条数。
clearedCount int64
// err 是预设返回错误。
err error
// lastAccount 记录收到的账号标识。
lastAccount string
// auditCalls 记录审计写入次数。
auditCalls int
// auditOperatorID 记录最后一次审计传入的操作者用户标识。
auditOperatorID int64
// auditAccount 记录最后一次审计传入的账号标识。
auditAccount string
// auditClearedCount 记录最后一次审计传入的解除条数。
auditClearedCount int64
}

// ClearProactiveRiskBlock 记录账号标识并返回预设解除条数或错误。
func (port *proactiveRiskResetHandlerPort) ClearProactiveRiskBlock(_ context.Context, accountID string) (int64, error) {
port.lastAccount = accountID
return port.clearedCount, port.err
}

// RecordProactiveRiskBlockResetAudit 记录服务端转发的操作审计参数。
func (port *proactiveRiskResetHandlerPort) RecordProactiveRiskBlockResetAudit(_ context.Context, operatorUserID int64, accountID string, clearedCount int64) error {
port.auditCalls++
port.auditOperatorID = operatorUserID
port.auditAccount = accountID
port.auditClearedCount = clearedCount
return nil
}

// TestResetProactiveRiskBlockHandler 验证管理员解除熔断的鉴权、参数校验、响应体与错误映射。
func TestResetProactiveRiskBlockHandler(t *testing.T) {
// server、store、cleanup 创建独立测试服务与 SQLite 存储。
server, store, cleanup := newTestServer(t)
defer cleanup()
// handler 是完整路由器。
handler := server.Router()
// adminCookie 是管理员会话 Cookie。
adminCookie := loginHelper(t, handler)
// _, createErr 创建普通非管理员用户。
if _, createErr := store.Users.Create(context.Background(), "member-reset", "member-reset@example.invalid", "pw123456"); createErr != nil {
	t.Fatalf("创建普通用户失败: %v", createErr)
}
// loginReq 登录普通用户获取会话 Cookie。
loginReq := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(`{"username":"member-reset","password":"pw123456"}`))
// loginRec 记录登录响应。
loginRec := httptest.NewRecorder()
handler.ServeHTTP(loginRec, loginReq)
// memberCookie 是普通用户会话 Cookie。
memberCookie := loginRec.Result().Cookies()[0]

// unauthReq 验证未登录返回 401。
unauthReq := httptest.NewRequest(http.MethodPost, "/api/v1/admin/chat/proactive/blocks/acc1/reset", nil)
// unauthRec 记录未登录响应。
unauthRec := httptest.NewRecorder()
handler.ServeHTTP(unauthRec, unauthReq)
if unauthRec.Code != http.StatusUnauthorized {
	t.Fatalf("未登录应返回 401，got %d", unauthRec.Code)
}

// forbiddenReq 验证普通用户返回 403。
forbiddenReq := httptest.NewRequest(http.MethodPost, "/api/v1/admin/chat/proactive/blocks/acc1/reset", nil)
forbiddenReq.AddCookie(memberCookie)
// forbiddenRec 记录普通用户响应。
forbiddenRec := httptest.NewRecorder()
handler.ServeHTTP(forbiddenRec, forbiddenReq)
if forbiddenRec.Code != http.StatusForbidden {
	t.Fatalf("非管理员应返回 403，got %d", forbiddenRec.Code)
}

	server.applications.chat = nil
	// unavailReq 验证未装配支持解除能力的应用时返回 503。
	unavailReq := httptest.NewRequest(http.MethodPost, "/api/v1/admin/chat/proactive/blocks/acc1/reset", nil)
unavailReq.AddCookie(adminCookie)
// unavailRec 记录 503 响应。
unavailRec := httptest.NewRecorder()
handler.ServeHTTP(unavailRec, unavailReq)
if unavailRec.Code != http.StatusServiceUnavailable {
	t.Fatalf("服务未装配时应返回 503，got %d", unavailRec.Code)
}

// port 是注入成功结果的测试端口。
port := &proactiveRiskResetHandlerPort{clearedCount: 3}
server.applications.chat = port
// okReq 验证管理员调用成功返回 200 与具名 JSON 响应。
okReq := httptest.NewRequest(http.MethodPost, "/api/v1/admin/chat/proactive/blocks/acc1/reset", nil)
okReq.AddCookie(adminCookie)
// okRec 记录成功响应。
okRec := httptest.NewRecorder()
handler.ServeHTTP(okRec, okReq)
if okRec.Code != http.StatusOK || port.lastAccount != "acc1" {
	t.Fatalf("管理员解除熔断失败: status=%d account=%q body=%s", okRec.Code, port.lastAccount, okRec.Body.String())
}
	// okBody 保存反序列化后的响应字段。
	var okBody resetProactiveRiskBlockResponse
	// err 接收成功响应体的 JSON 解码错误。
	if err := json.Unmarshal(okRec.Body.Bytes(), &okBody); err != nil || okBody.AccountID != "acc1" || okBody.ClearedCount != 3 {
		t.Fatalf("解除熔断响应体不符合预期: body=%+v err=%v", okBody, err)
	}
	if port.auditCalls != 1 || port.auditOperatorID <= 0 || port.auditAccount != "acc1" || port.auditClearedCount != 3 {
		t.Fatalf("解除熔断未正确写入审计: calls=%d op=%d account=%q count=%d", port.auditCalls, port.auditOperatorID, port.auditAccount, port.auditClearedCount)
	}

// errCases 覆盖参数错误、服务不可用与内部错误映射。
errCases := []struct {
	// name 是用例名称。
	name string
	// err 是端口返回错误。
	err error
	// wantStatus 是期望 HTTP 状态码。
	wantStatus int
}{
	{name: "invalid", err: chatapp.ErrProactiveInvalid, wantStatus: http.StatusBadRequest},
	{name: "unavailable", err: chatapp.ErrProactiveUnavailable, wantStatus: http.StatusServiceUnavailable},
	{name: "internal", err: errors.New("db down"), wantStatus: http.StatusInternalServerError},
}
for _ /* tc 是当前错误映射场景。 */, tc := range errCases {
	t.Run(tc.name, func(t *testing.T) {
		port.err = tc.err
		// errReq 构造测试请求。
		errReq := httptest.NewRequest(http.MethodPost, "/api/v1/admin/chat/proactive/blocks/acc1/reset", nil)
		errReq.AddCookie(adminCookie)
		// errRec 记录响应状态码。
		errRec := httptest.NewRecorder()
		handler.ServeHTTP(errRec, errReq)
		if errRec.Code != tc.wantStatus {
			t.Fatalf("%s: got=%d want=%d body=%s", tc.name, errRec.Code, tc.wantStatus, errRec.Body.String())
		}
	})
}
}

// proactiveRiskAuditListHandlerPort 是管理员查询解除熔断审计列表 handler 的最小桩实现。
type proactiveRiskAuditListHandlerPort struct {
	// contractChatPort 提供无关聊天端口默认实现。
	contractChatPort
	// items 是预设返回的审计记录切片。
	items []chatapp.ProactiveRiskBlockAuditRecord
	// err 是预设返回的错误。
	err error
	// lastAccount 记录最近一次查询的账号标识。
	lastAccount string
	// lastLimit 记录最近一次查询传入的 limit。
	lastLimit int
}

// ListProactiveRiskBlockResetAudits 记录入参并返回预设审计记录或错误。
func (p *proactiveRiskAuditListHandlerPort) ListProactiveRiskBlockResetAudits(_ context.Context, accountID string, limit int) ([]chatapp.ProactiveRiskBlockAuditRecord, error) {
	p.lastAccount = accountID
	p.lastLimit = limit
	return p.items, p.err
}

// TestListProactiveRiskBlockAuditsHandler 验证管理员查询解除熔断审计的鉴权、参数校验、空数组序列化与错误映射。
func TestListProactiveRiskBlockAuditsHandler(t *testing.T) {
	// server、store、cleanup 创建独立测试服务与 SQLite 存储。
	server, store, cleanup := newTestServer(t)
	defer cleanup()
	// handler 是完整路由器。
	handler := server.Router()
	// adminCookie 是管理员会话 Cookie。
	adminCookie := loginHelper(t, handler)
	// _, createErr 创建普通非管理员用户。
	if _, createErr := store.Users.Create(context.Background(), "member-audit", "member-audit@example.invalid", "pw123456"); createErr != nil {
		t.Fatalf("创建普通用户失败: %v", createErr)
	}
	// loginReq 登录普通用户获取会话 Cookie。
	loginReq := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(`{"username":"member-audit","password":"pw123456"}`))
	// loginRec 记录登录响应。
	loginRec := httptest.NewRecorder()
	handler.ServeHTTP(loginRec, loginReq)
	// memberCookie 是普通用户会话 Cookie。
	memberCookie := loginRec.Result().Cookies()[0]

	// unauthReq 验证未登录返回 401。
	unauthReq := httptest.NewRequest(http.MethodGet, "/api/v1/admin/chat/proactive/blocks/acc1/audits", nil)
	// unauthRec 记录未登录响应。
	unauthRec := httptest.NewRecorder()
	handler.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("未登录应返回 401，实际 %d", unauthRec.Code)
	}

	// forbiddenReq 验证普通用户返回 403。
	forbiddenReq := httptest.NewRequest(http.MethodGet, "/api/v1/admin/chat/proactive/blocks/acc1/audits", nil)
	forbiddenReq.AddCookie(memberCookie)
	// forbiddenRec 记录普通用户响应。
	forbiddenRec := httptest.NewRecorder()
	handler.ServeHTTP(forbiddenRec, forbiddenReq)
	if forbiddenRec.Code != http.StatusForbidden {
		t.Fatalf("普通用户应返回 403，实际 %d", forbiddenRec.Code)
	}

	// badLimitReq 验证非法 limit 返回 400。
	for _ /* rawQuery 是当前待校验的非法 limit 查询串。 */, rawQuery := range []string{"?limit=0", "?limit=201", "?limit=abc"} {
		// badReq 是携带非法 limit 的请求。
		badReq := httptest.NewRequest(http.MethodGet, "/api/v1/admin/chat/proactive/blocks/acc1/audits"+rawQuery, nil)
		badReq.AddCookie(adminCookie)
		// badRec 记录非法参数响应。
		badRec := httptest.NewRecorder()
		handler.ServeHTTP(badRec, badReq)
		if badRec.Code != http.StatusBadRequest {
			t.Fatalf("非法 limit %s 应返回 400，实际 %d body=%s", rawQuery, badRec.Code, badRec.Body.String())
		}
	}

	server.applications.chat = nil
	// unavailReq 验证未装配审计查询端口时返回 503。
	unavailReq := httptest.NewRequest(http.MethodGet, "/api/v1/admin/chat/proactive/blocks/acc1/audits", nil)
	unavailReq.AddCookie(adminCookie)
	// unavailRec 记录 503 响应。
	unavailRec := httptest.NewRecorder()
	handler.ServeHTTP(unavailRec, unavailReq)
	if unavailRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("未启用端口应返回 503，实际 %d", unavailRec.Code)
	}

	// port 是测试审计查询桩。
	port := &proactiveRiskAuditListHandlerPort{}
	server.applications.chat = port
	// emptyReq 验证空结果返回 items:[] 且默认 limit 为 50。
	emptyReq := httptest.NewRequest(http.MethodGet, "/api/v1/admin/chat/proactive/blocks/acc1/audits", nil)
	emptyReq.AddCookie(adminCookie)
	// emptyRec 记录空列表响应。
	emptyRec := httptest.NewRecorder()
	handler.ServeHTTP(emptyRec, emptyReq)
	if emptyRec.Code != http.StatusOK || !strings.Contains(emptyRec.Body.String(), `"items":[]`) || port.lastLimit != 50 {
		t.Fatalf("空结果响应异常: code=%d limit=%d body=%s", emptyRec.Code, port.lastLimit, emptyRec.Body.String())
	}

	port.items = []chatapp.ProactiveRiskBlockAuditRecord{
		{ID: 7, OperatorUserID: 2, AccountID: "acc1", ClearedCount: 4, CreatedAtUnix: 1700001234},
	}
	// okReq 验证显式 limit 与字段映射。
	okReq := httptest.NewRequest(http.MethodGet, "/api/v1/admin/chat/proactive/blocks/acc1/audits?limit=15", nil)
	okReq.AddCookie(adminCookie)
	// okRec 记录成功响应。
	okRec := httptest.NewRecorder()
	handler.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK || port.lastAccount != "acc1" || port.lastLimit != 15 {
		t.Fatalf("成功响应参数异常: code=%d account=%q limit=%d body=%s", okRec.Code, port.lastAccount, port.lastLimit, okRec.Body.String())
	}
	// okBody 保存反序列化后的响应体。
	var okBody listProactiveRiskBlockAuditsResponse
	// decodeErr 保存 JSON 反序列化错误。
	if decodeErr := json.Unmarshal(okRec.Body.Bytes(), &okBody); decodeErr != nil || len(okBody.Items) != 1 || okBody.Items[0].ID != 7 || okBody.Items[0].ClearedCount != 4 {
		t.Fatalf("审计响应体异常: body=%+v err=%v", okBody, decodeErr)
	}

	// errCases 覆盖参数错误、服务不可用与内部错误映射。
	errCases := []struct {
		// name 是用例名称。
		name string
		// err 是端口返回的错误。
		err error
		// wantStatus 是期望 HTTP 状态码。
		wantStatus int
	}{
		{name: "invalid", err: chatapp.ErrProactiveInvalid, wantStatus: http.StatusBadRequest},
		{name: "unavailable", err: chatapp.ErrProactiveUnavailable, wantStatus: http.StatusServiceUnavailable},
		{name: "internal", err: errors.New("db down"), wantStatus: http.StatusInternalServerError},
	}
	for _ /* tc 是当前错误映射场景。 */, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			port.err = tc.err
			// errReq 构造测试请求。
			errReq := httptest.NewRequest(http.MethodGet, "/api/v1/admin/chat/proactive/blocks/acc1/audits", nil)
			errReq.AddCookie(adminCookie)
			// errRec 记录响应状态码。
			errRec := httptest.NewRecorder()
			handler.ServeHTTP(errRec, errReq)
			if errRec.Code != tc.wantStatus {
				t.Fatalf("%s: got=%d want=%d body=%s", tc.name, errRec.Code, tc.wantStatus, errRec.Body.String())
			}
		})
	}
}
