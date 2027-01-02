package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	settingsapp "xianyu-go/internal/application/settings"
)

// sourcing1688SettingsStub 是服务端契约测试使用的 1688 配置应用端口替身。
type sourcing1688SettingsStub struct {
	// status 保存当前模拟的脱敏配置状态。
	status settingsapp.Sourcing1688Status
	// lastUserID 记录最近一次调用方的用户 ID。
	lastUserID int64
	// lastSaveInput 记录最近一次保存入参。
	lastSaveInput settingsapp.Sourcing1688UpdateInput
	// lastTestInput 记录最近一次测试入参。
	lastTestInput settingsapp.Sourcing1688TestInput
	// testResult 保存预设的只读测试结果。
	testResult settingsapp.Sourcing1688TestResult
	// saveErr 保存预设的保存错误。
	saveErr error
	// testErr 保存预设的测试错误。
	testErr error
	// oauthStartResult 保存预设的发起授权结果。
	oauthStartResult settingsapp.Sourcing1688OAuthStartResult
	// oauthCompleteResult 保存预设的换票或续期结果。
	oauthCompleteResult settingsapp.Sourcing1688OAuthCompleteResult
	// oauthErr 保存预设的 OAuth 操作错误。
	oauthErr error
	// lastOAuthRedirect 记录最近一次发起授权传入的回调地址。
	lastOAuthRedirect string
	// lastOAuthComplete 记录最近一次换票或回调入参。
	lastOAuthComplete settingsapp.Sourcing1688OAuthCompleteInput
}

// GetStatus 返回预设脱敏状态并记录用户 ID。
func (s *sourcing1688SettingsStub) GetStatus(_ context.Context, userID int64) (settingsapp.Sourcing1688Status, error) {
	s.lastUserID = userID
	return s.status, nil
}

// Save 模拟保存或清空 1688 凭据，并按需附带即时测试结果。
func (s *sourcing1688SettingsStub) Save(_ context.Context, userID int64, input settingsapp.Sourcing1688UpdateInput) (settingsapp.Sourcing1688UpdateResult, error) {
	s.lastUserID = userID
	s.lastSaveInput = input
	if s.saveErr != nil {
		return settingsapp.Sourcing1688UpdateResult{}, s.saveErr
	}
	if input.Clear {
		s.status = settingsapp.Sourcing1688Status{GatewayURL: settingsapp.DefaultAlibaba1688GatewayURL}
		return settingsapp.Sourcing1688UpdateResult{Status: s.status}, nil
	}
	if input.AppKey != "" {
		s.status.AppKeyConfigured = true
	}
	if input.AppSecret != "" {
		s.status.AppSecretConfigured = true
	}
	if input.AccessToken != "" {
		s.status.AccessTokenConfigured = true
	}
	s.status.Configured = s.status.AppKeyConfigured && s.status.AppSecretConfigured && s.status.AccessTokenConfigured
	if input.GatewayURL != "" {
		s.status.GatewayURL = input.GatewayURL
	}
	// result 保存模拟更新结果。
	result := settingsapp.Sourcing1688UpdateResult{Status: s.status}
	if input.TestAfterSave && input.TestProductID != "" {
		// copyResult 克隆预设测试摘要避免别名污染。
		copyResult := s.testResult
		result.TestResult = &copyResult
	}
	return result, nil
}

// TestConnection 返回预设的脱敏只读探测结果或校验错误。
func (s *sourcing1688SettingsStub) TestConnection(_ context.Context, userID int64, input settingsapp.Sourcing1688TestInput) (settingsapp.Sourcing1688TestResult, error) {
	s.lastUserID = userID
	s.lastTestInput = input
	if s.testErr != nil {
		return settingsapp.Sourcing1688TestResult{}, s.testErr
	}
	return s.testResult, nil
}

// StartOAuth 返回预设的官方授权页地址并记录入参。
func (s *sourcing1688SettingsStub) StartOAuth(_ context.Context, userID int64, redirectURI string) (settingsapp.Sourcing1688OAuthStartResult, error) {
	s.lastUserID = userID
	s.lastOAuthRedirect = redirectURI
	if s.oauthErr != nil {
		return settingsapp.Sourcing1688OAuthStartResult{}, s.oauthErr
	}
	return s.oauthStartResult, nil
}

// CompleteOAuth 返回预设的换票结果并记录入参。
func (s *sourcing1688SettingsStub) CompleteOAuth(_ context.Context, userID int64, input settingsapp.Sourcing1688OAuthCompleteInput) (settingsapp.Sourcing1688OAuthCompleteResult, error) {
	s.lastUserID = userID
	s.lastOAuthComplete = input
	if s.oauthErr != nil {
		return settingsapp.Sourcing1688OAuthCompleteResult{}, s.oauthErr
	}
	return s.oauthCompleteResult, nil
}

// RefreshOAuth 返回预设的续期结果。
func (s *sourcing1688SettingsStub) RefreshOAuth(_ context.Context, userID int64) (settingsapp.Sourcing1688OAuthCompleteResult, error) {
	s.lastUserID = userID
	if s.oauthErr != nil {
		return settingsapp.Sourcing1688OAuthCompleteResult{}, s.oauthErr
	}
	return s.oauthCompleteResult, nil
}

// TestSourcing1688SettingsContract 验证管理员鉴权、OpenAPI 响应契约、no-store 响应头与无明文回显。
func TestSourcing1688SettingsContract(t *testing.T) {
	// srv、store、cleanup 提供真实路由与隔离数据库。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// stub 模拟 1688 凭据管理应用服务。
	stub := &sourcing1688SettingsStub{
		status: settingsapp.Sourcing1688Status{
			GatewayURL: settingsapp.DefaultAlibaba1688GatewayURL,
		},
		testResult: settingsapp.Sourcing1688TestResult{
			Success:    true,
			ProductID:  "123456789",
			Title:      "契约测试样品",
			PriceCents: 2580,
			SKUCount:   2,
			MOQ:        1,
			FetchedAt:  "2027-01-02T12:00:00Z",
		},
		oauthStartResult: settingsapp.Sourcing1688OAuthStartResult{
			AuthorizeURL: "https://auth.1688.com/oauth/authorize?client_id=test&site=1688&state=st-1",
			RedirectURI:  settingsapp.DefaultAlibaba1688OAuthRedirectURI,
			ExpiresAt:    "2027-01-02T12:10:00Z",
		},
		oauthCompleteResult: settingsapp.Sourcing1688OAuthCompleteResult{
			Status: settingsapp.Sourcing1688Status{
				AppKeyConfigured:       true,
				AppSecretConfigured:    true,
				AccessTokenConfigured:  true,
				RefreshTokenConfigured: true,
				Configured:             true,
				GatewayURL:             settingsapp.DefaultAlibaba1688GatewayURL,
				OAuthRedirectURI:       settingsapp.DefaultAlibaba1688OAuthRedirectURI,
				AccessTokenExpiresAt:   "2027-01-02T22:00:00Z",
				RefreshTokenExpiresAt:  "2027-07-01T12:00:00Z",
				OAuthMemberID:          "member-contract",
			},
			AccessTokenExpiresAt:  "2027-01-02T22:00:00Z",
			RefreshTokenExpiresAt: "2027-07-01T12:00:00Z",
			OAuthMemberID:         "member-contract",
		},
	}
	srv.applications.sourcing1688Settings = stub
	// handler 是包含鉴权中间件的真实路由。
	handler := srv.Router()

	// 未登录请求必须返回 401。
	// unauthReq 为未登录状态查询请求；unauthRec 记录响应结果。
	unauthReq := httptest.NewRequest(http.MethodGet, "/api/v1/settings/sourcing/1688", nil)
	// unauthRec 记录未登录请求的 HTTP 响应。
	unauthRec := httptest.NewRecorder()
	handler.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("未登录请求期望 401，实际: %d body=%s", unauthRec.Code, unauthRec.Body.String())
	}

	// 普通非管理员用户请求必须返回 403。
	if _, err := store.Users.Create(context.Background(), "normal_user", "normal@example.test", "pw123456"); err != nil {
		t.Fatal(err)
	}
	// normalLoginReq 为普通用户登录请求。
	normalLoginReq := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(`{"username":"normal_user","password":"pw123456"}`))
	// normalLoginRec 记录普通用户登录响应。
	normalLoginRec := httptest.NewRecorder()
	handler.ServeHTTP(normalLoginRec, normalLoginReq)
	// normalCookie 是普通用户的登录会话 Cookie。
	normalCookie := normalLoginRec.Result().Cookies()[0]
	// forbidReq 为普通用户越权访问 1688 设置的请求。
	forbidReq := httptest.NewRequest(http.MethodGet, "/api/v1/settings/sourcing/1688", nil)
	forbidReq.AddCookie(normalCookie)
	// forbidRec 记录越权访问响应。
	forbidRec := httptest.NewRecorder()
	handler.ServeHTTP(forbidRec, forbidReq)
	if forbidRec.Code != http.StatusForbidden {
		t.Fatalf("非管理员请求期望 403，实际: %d body=%s", forbidRec.Code, forbidRec.Body.String())
	}

	// adminCookie 是管理员登录会话 Cookie。
	adminCookie := loginHelper(t, handler)
	// perform 发送管理员请求并校验响应头、状态码与 OpenAPI 契约。
	perform := func(method, path, body string, wantStatus int) *httptest.ResponseRecorder {
		// req 为本次管理员测试请求。
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(adminCookie)
		// rec 记录本次测试请求的响应。
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != wantStatus {
			t.Fatalf("%s %s 期望状态 %d，实际 %d body=%s", method, path, wantStatus, rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s %s 缺少 Cache-Control: no-store，实际: %q", method, path, rec.Header().Get("Cache-Control"))
		}
		if wantStatus == http.StatusOK {
			assertOpenAPISuccessResponse(t, req, rec)
		}
		return rec
	}

	// 1. GET 脱敏状态。
	// getRec 保存 GET 状态接口响应。
	getRec := perform(http.MethodGet, "/api/v1/settings/sourcing/1688", "", http.StatusOK)
	// statusResp 接收解码后的脱敏状态响应。
	var statusResp sourcing1688StatusResponse
	// err 保存 GET 响应 JSON 解码错误。
	if err := json.Unmarshal(getRec.Body.Bytes(), &statusResp); err != nil {
		t.Fatalf("解析 GET 响应失败: %v", err)
	}
	if statusResp.Configured || statusResp.GatewayURL != settingsapp.DefaultAlibaba1688GatewayURL {
		t.Fatalf("初始脱敏状态不匹配: %+v", statusResp)
	}

	// 2. PUT 保存凭据并触发即时测试，验证响应体不包含任何明文秘密。
	putBody := `{"app_key":"plain-key-1","app_secret":"plain-secret-2","access_token":"plain-token-3","gateway_url":"https://gw.open.1688.com","test_product_id":"123456789","test_after_save":true}`
	// putRec 保存保存凭据并测试接口的响应。
	putRec := perform(http.MethodPut, "/api/v1/settings/sourcing/1688", putBody, http.StatusOK)
	if strings.Contains(putRec.Body.String(), "plain-key-1") || strings.Contains(putRec.Body.String(), "plain-secret-2") || strings.Contains(putRec.Body.String(), "plain-token-3") {
		t.Fatalf("PUT 响应体泄露了明文凭据: %s", putRec.Body.String())
	}
	if !stub.lastSaveInput.TestAfterSave || stub.lastSaveInput.TestProductID != "123456789" {
		t.Fatalf("保存入参未正确透传: %+v", stub.lastSaveInput)
	}

	// 3. POST 测试连接成功。
	// testRec 保存只读探测接口响应。
	testRec := perform(http.MethodPost, "/api/v1/settings/sourcing/1688/test", `{"product_id":"123456789"}`, http.StatusOK)
	// testResp 接收解码后的只读探测结果。
	var testResp sourcing1688TestResponse
	// err 保存 TEST 响应 JSON 解码错误。
	if err := json.Unmarshal(testRec.Body.Bytes(), &testResp); err != nil {
		t.Fatalf("解析 TEST 响应失败: %v", err)
	}
	if !testResp.Success || testResp.PriceCents != 2580 || testResp.SKUCount != 2 {
		t.Fatalf("TEST 成功响应不匹配: %+v", testResp)
	}

	// 4. 校验错误映射为 400。
	stub.testErr = fmt.Errorf("%w: 商品 ID 只能包含数字", settingsapp.ErrInvalidSourcing1688Config)
	perform(http.MethodPost, "/api/v1/settings/sourcing/1688/test", `{"product_id":"bad-id"}`, http.StatusBadRequest)
	stub.testErr = nil

	// 5. 清空凭据后状态回到未配置。
	// clearRec 保存清空凭据接口响应。
	clearRec := perform(http.MethodPut, "/api/v1/settings/sourcing/1688", `{"clear":true}`, http.StatusOK)
	// clearResp 接收解码后的清空响应。
	var clearResp sourcing1688UpdateResponse
	// err 保存清空响应 JSON 解码错误。
	if err := json.Unmarshal(clearRec.Body.Bytes(), &clearResp); err != nil {
		t.Fatalf("解析清空响应失败: %v", err)
	}
	if clearResp.Status.Configured {
		t.Fatalf("清空后期望 Configured=false，实际: %+v", clearResp.Status)
	}

	// 6. OAuth2 授权端点管理员鉴权（未登录 401、普通用户 403）与契约校验。
	// oauthUnauthReq 为未登录发起授权请求。
	oauthUnauthReq := httptest.NewRequest(http.MethodPost, "/api/v1/settings/sourcing/1688/oauth/start", strings.NewReader(`{}`))
	// oauthUnauthRec 记录未登录响应。
	oauthUnauthRec := httptest.NewRecorder()
	handler.ServeHTTP(oauthUnauthRec, oauthUnauthReq)
	if oauthUnauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("未登录 OAuth start 期望 401，实际: %d", oauthUnauthRec.Code)
	}
	// oauthForbidReq 为普通用户越权调用续期请求。
	oauthForbidReq := httptest.NewRequest(http.MethodPost, "/api/v1/settings/sourcing/1688/oauth/refresh", nil)
	oauthForbidReq.AddCookie(normalCookie)
	// oauthForbidRec 记录越权响应。
	oauthForbidRec := httptest.NewRecorder()
	handler.ServeHTTP(oauthForbidRec, oauthForbidReq)
	if oauthForbidRec.Code != http.StatusForbidden {
		t.Fatalf("非管理员 OAuth refresh 期望 403，实际: %d", oauthForbidRec.Code)
	}

	// startRec 保存发起授权响应。
	startRec := perform(http.MethodPost, "/api/v1/settings/sourcing/1688/oauth/start", `{"redirect_uri":"https://example.test/callback"}`, http.StatusOK)
	if !strings.Contains(startRec.Body.String(), "https://auth.1688.com/oauth/authorize") {
		t.Fatalf("OAuth start 未返回官方授权地址: %s", startRec.Body.String())
	}
	if stub.lastOAuthRedirect != "https://example.test/callback" {
		t.Fatalf("OAuth start 未透传回调地址: %q", stub.lastOAuthRedirect)
	}

	// exchangeRec 保存粘贴授权码换票响应，并断言不回显输入 code。
	exchangeRec := perform(http.MethodPost, "/api/v1/settings/sourcing/1688/oauth/exchange", `{"code_or_url":"secret-auth-code-xyz"}`, http.StatusOK)
	if strings.Contains(exchangeRec.Body.String(), "secret-auth-code-xyz") {
		t.Fatalf("OAuth exchange 响应泄露了授权码: %s", exchangeRec.Body.String())
	}
	if stub.lastOAuthComplete.RequireState || stub.lastOAuthComplete.CodeOrURL != "secret-auth-code-xyz" {
		t.Fatalf("OAuth exchange 入参不匹配: %+v", stub.lastOAuthComplete)
	}

	// refreshRec 保存手动续期响应。
	refreshRec := perform(http.MethodPost, "/api/v1/settings/sourcing/1688/oauth/refresh", "", http.StatusOK)
	if !strings.Contains(refreshRec.Body.String(), `"refresh_token_configured":true`) {
		t.Fatalf("OAuth refresh 未返回续期后状态: %s", refreshRec.Body.String())
	}

	// callbackReq 保存合法回调请求，预期返回 302 跳转回设置页并登记 OpenAPI 契约覆盖。
	callbackReq := httptest.NewRequest(http.MethodGet, "/api/v1/settings/sourcing/1688/oauth/callback?code=cb-code-secret&state=cb-state-1", nil)
	callbackReq.AddCookie(adminCookie)
	// callbackRec 记录回调重定向响应。
	callbackRec := httptest.NewRecorder()
	handler.ServeHTTP(callbackRec, callbackReq)
	assertOpenAPIExpectedStatusResponse(t, callbackReq, callbackRec, http.StatusFound)
	if callbackRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("OAuth callback 缺少 Cache-Control: no-store")
	}
	// loc 保存成功回调响应的 Location 跳转地址。
	if loc := callbackRec.Header().Get("Location"); loc != "/app/settings?oauth1688=ok" {
		t.Fatalf("OAuth callback 重定向目标不匹配: %q", loc)
	}
	if !stub.lastOAuthComplete.RequireState || stub.lastOAuthComplete.State != "cb-state-1" {
		t.Fatalf("OAuth callback 未强制校验 state: %+v", stub.lastOAuthComplete)
	}

	// 回调失败时仍应返回 302 且不泄露授权码或原始错误细节。
	stub.oauthErr = fmt.Errorf("%w: invalid cb-code-secret", settingsapp.ErrInvalidSourcing1688Config)
	// failCallbackReq 模拟 state 校验失败的回调请求。
	failCallbackReq := httptest.NewRequest(http.MethodGet, "/api/v1/settings/sourcing/1688/oauth/callback?code=cb-code-secret&state=bad", nil)
	failCallbackReq.AddCookie(adminCookie)
	// failCallbackRec 记录失败回调响应。
	failCallbackRec := httptest.NewRecorder()
	handler.ServeHTTP(failCallbackRec, failCallbackReq)
	stub.oauthErr = nil
	if failCallbackRec.Code != http.StatusFound {
		t.Fatalf("失败回调期望 302，实际: %d", failCallbackRec.Code)
	}
	// failLoc 保存失败回调响应的脱敏 Location 跳转地址。
	if failLoc := failCallbackRec.Header().Get("Location"); failLoc != "/app/settings?oauth1688=failed&reason=invalid_state" || strings.Contains(failLoc, "cb-code-secret") {
		t.Fatalf("失败回调重定向不安全或不匹配: %q", failLoc)
	}
}
