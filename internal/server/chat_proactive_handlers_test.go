package server

import (
	"context"
	"encoding/json"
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
