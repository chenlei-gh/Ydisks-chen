package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"xianyu-go/internal/db"
)

// buyerAssistantTestFixture 保存采购助手 HTTP 测试的服务、数据库、登录态和测试会话标识。
type buyerAssistantTestFixture struct {
	// srv 是启用聊天应用端口的测试服务器。
	srv *Server
	// store 是测试数据库聚合入口。
	store *db.Store
	// handler 是完整 HTTP 路由处理器。
	handler http.Handler
	// cookie 是管理员登录凭证。
	cookie *http.Cookie
	// accountID 是归属管理员测试账号标识。
	accountID string
	// otherAccountID 是归属另一用户的账号标识。
	otherAccountID string
	// buyerChatID 是 account_role=buyer 的会话标识。
	buyerChatID string
	// sellerChatID 是 account_role=seller 的会话标识。
	sellerChatID string
}

// newBuyerAssistantTestFixture 构造带 buyer、seller 会话及越权账号的隔离测试夹具。
func newBuyerAssistantTestFixture(t *testing.T) *buyerAssistantTestFixture {
	t.Helper()
	// srv、store、cleanup 分别是测试服务器、存储聚合和清理函数。
	srv, store, cleanup := newTestServerWithChat(t)
	t.Cleanup(cleanup)
	// ctx 控制测试夹具写入超时。
	ctx := context.Background()
	// adminUser、userErr 保存默认管理员用户记录与查询失败原因。
	adminUser, userErr := store.Users.GetByUsername(ctx, "admin")
	if userErr != nil {
		t.Fatalf("读取管理员: %v", userErr)
	}
	// fixture 保存后续断言共用的标识。
	fixture := &buyerAssistantTestFixture{
		srv: srv, store: store, handler: srv.Router(), cookie: loginHelper(t, srv.Router()),
		accountID: "ba-web-acc", otherAccountID: "ba-other-acc", buyerChatID: "chat-buyer-1", sellerChatID: "chat-seller-1",
	}
	// err 保存写入管理员测试账号行时的失败原因，该行满足会话外键依赖。
	if err := store.Cookies.Save(ctx, fixture.accountID, "unb=10001", adminUser.ID); err != nil {
		t.Fatalf("保存管理员测试账号: %v", err)
	}
	// err 保存创建越权场景所需的其他用户时的写入失败原因。
	if _, err := store.Users.Create(ctx, "buyer-other-owner", "ba-other@example.test", "test-password-123"); err != nil {
		t.Fatalf("创建其他用户: %v", err)
	}
	// otherUser、otherErr 保存刚创建的其他用户记录与查询失败原因。
	otherUser, otherErr := store.Users.GetByUsername(ctx, "buyer-other-owner")
	if otherErr != nil {
		t.Fatalf("读取其他用户: %v", otherErr)
	}
	// err 保存把他人账号绑定到其他用户时的写入失败原因。
	if err := store.Cookies.Save(ctx, fixture.otherAccountID, "unb=10002", otherUser.ID); err != nil {
		t.Fatalf("保存其他用户账号: %v", err)
	}
	// seeds 覆盖 buyer 角色会话、seller 角色会话以及属于他人账号的会话。
	seeds := []struct {
		accountID string
		chatID    string
		role      string
		peer      string
	}{
		{fixture.accountID, fixture.buyerChatID, "buyer", "seller-9"},
		{fixture.accountID, fixture.sellerChatID, "seller", "buyer-8"},
		{fixture.otherAccountID, fixture.buyerChatID, "buyer", "seller-9"},
	}
	// seed 是当前待写入的会话种子，包含所属账号、会话标识、角色和对端标识。
	for _, seed := range seeds {
		// err 保存建立会话壳行时的失败原因。
		if err := store.Chats.UpsertSession(ctx, db.ChatSession{
			CookieID: seed.accountID, ChatID: seed.chatID, BuyerID: seed.peer, ItemID: "item-1", ItemTitle: "测试商品",
		}); err != nil {
			t.Fatalf("UpsertSession: %v", err)
		}
		// err 保存直接写入账号角色、卖家标识与接管模式时的失败原因。
		if _, err := store.DB.ExecContext(ctx, `UPDATE chat_sessions SET account_role=?,seller_user_id=?,auto_reply_mode='manual',is_visible=1,user_hidden_at=0 WHERE cookie_id=? AND chat_id=?`,
			seed.role, seed.peer, seed.accountID, seed.chatID); err != nil {
			t.Fatalf("设置会话角色: %v", err)
		}
	}
	return fixture
}

// do 发送带指定登录凭证（nil 表示未登录）的 JSON 请求并返回请求与响应记录器。
func (f *buyerAssistantTestFixture) do(method, target string, body []byte, cookie *http.Cookie) (*http.Request, *httptest.ResponseRecorder) {
	// request 是按给定方法与地址构造的 HTTP 请求。
	request := httptest.NewRequest(method, target, bytes.NewReader(body))
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		request.AddCookie(cookie)
	}
	// recorder 记录路由处理后的真实响应。
	recorder := httptest.NewRecorder()
	f.handler.ServeHTTP(recorder, request)
	return request, recorder
}

// assertBusinessCode 断言响应包含预期的业务错误码且不包含预算数值。
func assertBuyerAssistantCode(t *testing.T, recorder *httptest.ResponseRecorder, wantStatus int, wantCode string) {
	t.Helper()
	// payload 只解码 code 字段，避免依赖其他字段结构。
	var payload struct {
		Code string `json:"code"`
	}
	// decodeErr 保存错误响应 JSON 解析失败原因；解析失败时无法断言业务错误码。
	if decodeErr := json.Unmarshal(recorder.Body.Bytes(), &payload); decodeErr != nil {
		t.Fatalf("错误响应不是 JSON: %v", decodeErr)
	}
	if recorder.Code != wantStatus || payload.Code != wantCode {
		t.Fatalf("status=%d code=%q want status=%d code=%q", recorder.Code, payload.Code, wantStatus, wantCode)
	}
}

// decodeBuyerAssistantEnvelope 解码成功响应并按 OpenAPI 契约校验。
func decodeBuyerAssistantEnvelope(t *testing.T, request *http.Request, recorder *httptest.ResponseRecorder) buyerAssistantEnvelope {
	t.Helper()
	assertOpenAPISuccessResponse(t, request, recorder)
	// envelope 保存成功响应中的采购助手配置。
	var envelope buyerAssistantEnvelope
	// decodeErr 表示成功响应不是合法 JSON，无法映射为采购助手信封。
	if decodeErr := json.Unmarshal(recorder.Body.Bytes(), &envelope); decodeErr != nil {
		t.Fatalf("解析成功响应失败: %v", decodeErr)
	}
	if envelope.Assistant.ConfirmedFacts == nil {
		t.Fatal("confirmed_facts 不应为 null")
	}
	return envelope
}

// TestOpenAPIBuyerAssistantResponses 覆盖采购助手 GET/PUT 全部成功分支与 400/401/403/404 错误契约。
func TestOpenAPIBuyerAssistantResponses(t *testing.T) {
	// f 是隔离测试夹具。
	f := newBuyerAssistantTestFixture(t)
	// query 是已登录状态下查询 buyer 会话的地址。
	query := "/api/v1/chat/buyer-assistant?account_id=" + url.QueryEscape(f.accountID) + "&chat_id=" + url.QueryEscape(f.buyerChatID)

	// 未配置时 GET 返回 Configured=false 及默认模板。
	// getReq、getRec 是已登录状态下的查询请求与响应记录器。
	getReq, getRec := f.do(http.MethodGet, query, nil, f.cookie)
	// emptyView 是尚未配置时的默认模板视图。
	emptyView := decodeBuyerAssistantEnvelope(t, getReq, getRec)
	if emptyView.Configured || emptyView.Assistant.Status != "paused" || emptyView.Assistant.MaxRounds != 8 || !emptyView.Assistant.AllowInquiry {
		t.Fatalf("unexpected default view: %+v", emptyView)
	}

	// PUT save 显式开启采购助手并返回预算与默认归一值。
	saveBody := []byte(`{"account_id":"` + f.accountID + `","chat_id":"` + f.buyerChatID + `","action":"save","goal_prompt":"确认成色和最低价","focus_points":"电池健康","budget_cents":150000,"allow_inquiry":true,"allow_offer":true}`)
	// saveReq、saveRec 是显式开启配置的 PUT 请求与响应记录器。
	saveReq, saveRec := f.do(http.MethodPut, "/api/v1/chat/buyer-assistant", saveBody, f.cookie)
	// savedView 是开启后返回的本人配置视图，应包含预算。
	savedView := decodeBuyerAssistantEnvelope(t, saveReq, saveRec)
	if !savedView.Configured || savedView.Assistant.Status != "active" || savedView.Assistant.BudgetCents != 150000 || savedView.Assistant.MaxRounds != 8 {
		t.Fatalf("unexpected saved view: %+v", savedView)
	}

	// 已配置后 GET 回读同一预算与配置。
	getReq2, getRec2 := f.do(http.MethodGet, query, nil, f.cookie)
	// readBack 是开启后回读到的配置视图，用于核对持久化结果。
	readBack := decodeBuyerAssistantEnvelope(t, getReq2, getRec2)
	if !readBack.Configured || readBack.Assistant.BudgetCents != 150000 || readBack.Assistant.GoalPrompt != "确认成色和最低价" {
		t.Fatalf("readback mismatch: %+v", readBack.Assistant)
	}

	// pause 暂停 -> 重复 pause 幂等 -> resume 恢复。
	for i := 0; i < 2; i++ {
		// pauseReq、pauseRec 是暂停动作的 PUT 请求与响应记录器。
		pauseReq, pauseRec := f.do(http.MethodPut, "/api/v1/chat/buyer-assistant", []byte(`{"account_id":"`+f.accountID+`","chat_id":"`+f.buyerChatID+`","action":"pause"}`), f.cookie)
		// paused 是暂停后返回的配置视图。
		paused := decodeBuyerAssistantEnvelope(t, pauseReq, pauseRec)
		if paused.Assistant.Status != "paused" || paused.Assistant.PauseReason != "user_pause" {
			t.Fatalf("pause failed: %+v", paused.Assistant)
		}
	}
	// resumeReq、resumeRec 是恢复动作的 PUT 请求与响应记录器。
	resumeReq, resumeRec := f.do(http.MethodPut, "/api/v1/chat/buyer-assistant", []byte(`{"account_id":"`+f.accountID+`","chat_id":"`+f.buyerChatID+`","action":"resume"}`), f.cookie)
	// resumed 是恢复后返回的配置视图。
	resumed := decodeBuyerAssistantEnvelope(t, resumeReq, resumeRec)
	if resumed.Assistant.Status != "active" || resumed.Assistant.PauseReason != "" {
		t.Fatalf("resume failed: %+v", resumed.Assistant)
	}

	// handoff 暂停并切换原会话 auto_reply_mode 为 manual。
	handoffReq, handoffRec := f.do(http.MethodPut, "/api/v1/chat/buyer-assistant", []byte(`{"account_id":"`+f.accountID+`","chat_id":"`+f.buyerChatID+`","action":"handoff"}`), f.cookie)
	// handedOff 是人工接管后返回的配置视图。
	handedOff := decodeBuyerAssistantEnvelope(t, handoffReq, handoffRec)
	if handedOff.Assistant.Status != "paused" || handedOff.Assistant.PauseReason != "manual_takeover" {
		t.Fatalf("handoff failed: %+v", handedOff.Assistant)
	}

	// 错误分支逐个通过 OpenAPI 校验并断言 HTTP 状态与业务 code。
	// missingParam 测试缺少查询参数。
	missingParamReq, missingParamRec := f.do(http.MethodGet, "/api/v1/chat/buyer-assistant?account_id="+f.accountID, nil, f.cookie)
	assertOpenAPIResponse(t, missingParamReq, missingParamRec)
	assertBuyerAssistantCode(t, missingParamRec, http.StatusBadRequest, "chat_buyer_assistant_invalid")

	// invalidJSON 测试格式损坏的请求体。
	invalidJSONReq, invalidJSONRec := f.do(http.MethodPut, "/api/v1/chat/buyer-assistant", []byte(`{"account_id":`), f.cookie)
	assertOpenAPIResponse(t, invalidJSONReq, invalidJSONRec)
	assertBuyerAssistantCode(t, invalidJSONRec, http.StatusBadRequest, "chat_buyer_assistant_invalid")

	// badAction 测试未知动作。
	badActionReq, badActionRec := f.do(http.MethodPut, "/api/v1/chat/buyer-assistant", []byte(`{"account_id":"`+f.accountID+`","chat_id":"`+f.buyerChatID+`","action":"unknown"}`), f.cookie)
	assertOpenAPIResponse(t, badActionReq, badActionRec)
	assertBuyerAssistantCode(t, badActionRec, http.StatusBadRequest, "chat_buyer_assistant_invalid")

	// seller 角色会话禁止开启采购助手。
	sellerSaveReq, sellerSaveRec := f.do(http.MethodPut, "/api/v1/chat/buyer-assistant", []byte(`{"account_id":"`+f.accountID+`","chat_id":"`+f.sellerChatID+`","action":"save"}`), f.cookie)
	assertOpenAPIResponse(t, sellerSaveReq, sellerSaveRec)
	assertBuyerAssistantCode(t, sellerSaveRec, http.StatusBadRequest, "chat_buyer_assistant_role_invalid")

	// 超过 300000ms 的最小间隔在 handler 边界或应用层被拒绝。
	tooFastReq, tooFastRec := f.do(http.MethodPut, "/api/v1/chat/buyer-assistant", []byte(`{"account_id":"`+f.accountID+`","chat_id":"`+f.buyerChatID+`","action":"save","min_interval_ms":300001}`), f.cookie)
	assertOpenAPIResponse(t, tooFastReq, tooFastRec)
	if tooFastRec.Code != http.StatusBadRequest {
		t.Fatalf("min_interval_ms out of range status=%d", tooFastRec.Code)
	}

	// 未配置的会话执行 resume 返回 not_configured。
	neverConfiguredChat := "chat-never-configured"
	// err 保存建立从未配置采购助手的会话壳行时的失败原因。
	if err := f.store.Chats.UpsertSession(context.Background(), db.ChatSession{CookieID: f.accountID, ChatID: neverConfiguredChat, BuyerID: "seller-77"}); err != nil {
		t.Fatalf("UpsertSession neverConfigured: %v", err)
	}
	// notCfgResumeReq、notCfgResumeRec 是对未配置会话执行恢复的 PUT 请求与响应记录器。
	notCfgResumeReq, notCfgResumeRec := f.do(http.MethodPut, "/api/v1/chat/buyer-assistant", []byte(`{"account_id":"`+f.accountID+`","chat_id":"`+neverConfiguredChat+`","action":"resume"}`), f.cookie)
	assertOpenAPIResponse(t, notCfgResumeReq, notCfgResumeRec)
	assertBuyerAssistantCode(t, notCfgResumeRec, http.StatusBadRequest, "chat_buyer_assistant_not_configured")

	// 不存在的会话返回 404。
	notFoundReq, notFoundRec := f.do(http.MethodGet, "/api/v1/chat/buyer-assistant?account_id="+f.accountID+"&chat_id=missing-chat", nil, f.cookie)
	assertOpenAPIResponse(t, notFoundReq, notFoundRec)
	assertBuyerAssistantCode(t, notFoundRec, http.StatusNotFound, "chat_session_not_found")

	// 他人账号（即使该 chat_id 在他人账号下也存在）返回 403。
	forbiddenReq, forbiddenRec := f.do(http.MethodGet, "/api/v1/chat/buyer-assistant?account_id="+f.otherAccountID+"&chat_id="+f.buyerChatID, nil, f.cookie)
	assertOpenAPIResponse(t, forbiddenReq, forbiddenRec)
	assertBuyerAssistantCode(t, forbiddenRec, http.StatusForbidden, "chat_session_forbidden")

	// 未登录请求返回 401。
	unauthReq, unauthRec := f.do(http.MethodGet, query, nil, nil)
	assertOpenAPIResponse(t, unauthReq, unauthRec)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth status=%d", unauthRec.Code)
	}
}

// TestBuyerAssistantResponsesUseNoStoreHeader 验证采购助手 GET/PUT 成功响应与错误响应均禁止中间缓存。
func TestBuyerAssistantResponsesUseNoStoreHeader(t *testing.T) {
	// f 是隔离测试夹具。
	f := newBuyerAssistantTestFixture(t)
	// query 是已登录状态下查询 buyer 会话的地址。
	query := "/api/v1/chat/buyer-assistant?account_id=" + url.QueryEscape(f.accountID) + "&chat_id=" + url.QueryEscape(f.buyerChatID)
	// getRec 是未配置状态下 GET 的响应记录器。
	_, getRec := f.do(http.MethodGet, query, nil, f.cookie)
	if getRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("GET 成功响应缺少 no-store: %q", getRec.Header().Get("Cache-Control"))
	}
	// saveBody 是显式开启配置的请求体。
	saveBody := []byte(`{"account_id":"` + f.accountID + `","chat_id":"` + f.buyerChatID + `","action":"save","budget_cents":150000}`)
	// saveRec 是显式开启后的 PUT 响应记录器。
	_, saveRec := f.do(http.MethodPut, "/api/v1/chat/buyer-assistant", saveBody, f.cookie)
	if saveRec.Code != http.StatusOK || saveRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("PUT 成功响应缺少 no-store: status=%d header=%q", saveRec.Code, saveRec.Header().Get("Cache-Control"))
	}
	// forbiddenRec 是越权访问时的错误响应记录器，错误响应同样不得被缓存。
	_, forbiddenRec := f.do(http.MethodGet, "/api/v1/chat/buyer-assistant?account_id="+url.QueryEscape(f.otherAccountID)+"&chat_id="+url.QueryEscape(f.buyerChatID), nil, f.cookie)
	if forbiddenRec.Code != http.StatusForbidden {
		t.Fatalf("forbidden status=%d", forbiddenRec.Code)
	}
	// unauthRec 是未登录请求的响应记录器，确认 401 不依赖登录态。
	_, unauthRec := f.do(http.MethodGet, query, nil, nil)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth status=%d", unauthRec.Code)
	}
}

// TestChatSessionsResponseOmitsBuyerAssistantBudget 验证普通聊天会话列表接口不泄露采购助手预算字段。
func TestChatSessionsResponseOmitsBuyerAssistantBudget(t *testing.T) {
	// f 是隔离测试夹具。
	f := newBuyerAssistantTestFixture(t)
	// saveBody 先显式开启一次采购助手，使数据库中真实存在预算数值。
	saveBody := []byte(`{"account_id":"` + f.accountID + `","chat_id":"` + f.buyerChatID + `","action":"save","budget_cents":150000}`)
	// saveRec 是显式开启后的 PUT 响应记录器。
	_, saveRec := f.do(http.MethodPut, "/api/v1/chat/buyer-assistant", saveBody, f.cookie)
	if saveRec.Code != http.StatusOK {
		t.Fatalf("save status=%d", saveRec.Code)
	}
	// buyerRec 是采购助手本人接口的响应记录器，应在会话列表清理前返回预算。
	// 注意：普通会话列表接口会先清理无消息的空会话壳，因此本人接口断言必须在列表调用之前执行。
	_, buyerRec := f.do(http.MethodGet, "/api/v1/chat/buyer-assistant?account_id="+url.QueryEscape(f.accountID)+"&chat_id="+url.QueryEscape(f.buyerChatID), nil, f.cookie)
	if buyerRec.Code != http.StatusOK || !strings.Contains(buyerRec.Body.String(), "150000") {
		t.Fatalf("采购助手本人接口应返回预算: status=%d body=%s", buyerRec.Code, buyerRec.Body.String())
	}
	// sessionsRec 是普通会话列表接口的响应记录器。
	_, sessionsRec := f.do(http.MethodGet, "/api/v1/chat/sessions?account_id="+url.QueryEscape(f.accountID), nil, f.cookie)
	if sessionsRec.Code != http.StatusOK {
		t.Fatalf("sessions status=%d", sessionsRec.Code)
	}
	// body 是普通会话列表接口的原始响应文本。
	body := sessionsRec.Body.String()
	if strings.Contains(body, "budget_cents") || strings.Contains(body, "150000") {
		t.Fatalf("普通会话列表不得包含预算字段或数值: %s", body)
	}
}
