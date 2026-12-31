package main

import (
	"bytes"

	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// newProbeTestBridge 创建带可选本机鉴权的真实 MCP 客户端与桥接服务，上游由本地假服务提供。
func newProbeTestBridge(t *testing.T, responder func(request jsonRPCRequest) jsonRPCResponse, apiKey string) (*bridgeServer, *fakeStreamableServer) {
	t.Helper()
	// fixture 负责记录 user_info/get_quota 请求，测试可据此确认未授权探测不会访问上游。
	fixture := newFakeStreamableServer(t, responder)
	// cfg 使用旧路径分享配置，探测功能不应强制要求 fsid 或 pwd 配置。
	cfg := Config{
		MCPURL:           fixture.server.URL,
		MCPTool:          "share_create",
		MCPPathArg:       "path",
		RequestTimeoutMS: 2000,
		ItemPathMap:      map[string]string{"item": "/docs/a.zip"},
	}
	// normalizeErr 保存探测测试配置的校验错误。
	if normalizeErr := cfg.normalizeAndValidate(); normalizeErr != nil {
		t.Fatal(normalizeErr)
	}
	// client 是实际执行两个上游工具调用的 MCP 客户端。
	client := newMCPClient(cfg, "secret-token", fixture.server.Client())
	t.Cleanup(client.Close)
	// bridge 是被测 HTTP 服务，apiKey 只存在于请求鉴权比较路径。
	bridge, bridgeErr := newBridgeServer(cfg, apiKey, client)
	if bridgeErr != nil {
		t.Fatal(bridgeErr)
	}
	return bridge, fixture
}

// TestProbeAuthSuccessFailureAndRedaction 验证探测鉴权、两项工具状态、容量提取和上游秘密不回显。
func TestProbeAuthSuccessFailureAndRedaction(t *testing.T) {
	// failUserInfo 控制第二轮探测让 user_info 返回带秘密的工具错误，验证错误摘要被固定脱敏。
	var failUserInfo atomic.Bool
	// responder 模拟用户信息、容量和失败三种上游响应，所有秘密只存在于假服务内部。
	responder := func(request jsonRPCRequest) jsonRPCResponse {
		switch request.Params.Name {
		case "user_info":
			if failUserInfo.Load() {
				return fakeToolResponse(t, mcpToolResult{
					IsError: true,
					Content: []mcpContentPart{{Type: "text", Text: "secret-token Cookie=secret-cookie"}},
				})
			}
			return fakeToolResponse(t, fakeStructuredResult(map[string]any{
				"username": "alice",
				"token":    "secret-token",
				"cookie":   "secret-cookie",
			}))
		case "get_quota":
			return fakeToolResponse(t, fakeStructuredResult(map[string]any{
				"total":     json.Number("1000"),
				"used":      json.Number("250"),
				"remaining": json.Number("750"),
				"cookie":    "secret-cookie",
			}))
		default:
			return jsonRPCResponse{Error: &jsonRPCError{Code: -32601, Message: "unexpected tool"}}
		}
	}
	// bridge 与 fixture 共同验证鉴权失败时不会产生任何上游请求。
	bridge, fixture := newProbeTestBridge(t, responder, "local-key")
	// unauthRec 保存未携带 Bearer 令牌的探测响应。
	unauthRec := httptest.NewRecorder()
	bridge.Handler().ServeHTTP(unauthRec, httptest.NewRequest(http.MethodPost, "/probe", nil))
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("未授权 /probe 应返回 401: %d", unauthRec.Code)
	}
	if len(fixture.snapshotRequests()) != 0 {
		t.Fatal("未授权 /probe 不应调用上游工具")
	}
	// authorizedRequest 构造带本机桥接密钥的探测请求，密钥不会写入上游响应。
	authorizedRequest := func() *http.Request {
		// request 是每次独立的 POST /probe 请求，避免复用 Body 或 Context 状态。
		request := httptest.NewRequest(http.MethodPost, "/probe", nil)
		request.Header.Set("Authorization", "Bearer local-key")
		return request
	}
	// successRec 保存 user_info 与 get_quota 均成功时的安全摘要。
	successRec := httptest.NewRecorder()
	bridge.Handler().ServeHTTP(successRec, authorizedRequest())
	if successRec.Code != http.StatusOK {
		t.Fatalf("成功 /probe 状态码错误: %d body=%s", successRec.Code, successRec.Body.String())
	}
	// successBody 是只读响应文本，用于检查敏感值没有透传。
	successBody := successRec.Body.String()
	if strings.Contains(successBody, "secret-token") || strings.Contains(successBody, "secret-cookie") || strings.Contains(successBody, "alice") {
		t.Fatalf("/probe 泄漏了上游秘密或用户名: %s", successBody)
	}
	// success 保存成功响应的布尔状态和数字容量字段。
	var success probeResponse
	// decodeErr 保存成功响应 JSON 解码错误。
	if decodeErr := json.Unmarshal(successRec.Body.Bytes(), &success); decodeErr != nil {
		t.Fatal(decodeErr)
	}
	if success.Status != "ok" || !success.UserInfoOK || !success.GetQuotaOK || success.QuotaTotalBytes == nil || *success.QuotaTotalBytes != 1000 || success.QuotaUsedBytes == nil || *success.QuotaUsedBytes != 250 || success.QuotaRemainingBytes == nil || *success.QuotaRemainingBytes != 750 {
		t.Fatalf("成功 /probe 摘要字段错误: %+v", success)
	}
	// 第二轮只让 user_info 失败，get_quota 仍必须执行以返回部分可用状态。
	failUserInfo.Store(true)
	// failureRec 保存上游失败时的脱敏响应。
	failureRec := httptest.NewRecorder()
	bridge.Handler().ServeHTTP(failureRec, authorizedRequest())
	if failureRec.Code != http.StatusBadGateway {
		t.Fatalf("失败 /probe 状态码错误: %d", failureRec.Code)
	}
	// failureBody 不应包含上游工具错误中的 Token、Cookie 或原始说明。
	failureBody := failureRec.Body.String()
	if strings.Contains(failureBody, "secret-token") || strings.Contains(failureBody, "secret-cookie") || strings.Contains(failureBody, "Cookie=") {
		t.Fatalf("失败 /probe 泄漏了上游错误秘密: %s", failureBody)
	}
	// failure 保存失败响应，验证两个工具均被尝试且状态分别记录。
	var failure probeResponse
	// failureDecodeErr 保存失败响应 JSON 解码错误。
	if failureDecodeErr := json.Unmarshal(failureRec.Body.Bytes(), &failure); failureDecodeErr != nil {
		t.Fatal(failureDecodeErr)
	}
	if failure.Status != "unavailable" || failure.UserInfoOK || !failure.GetQuotaOK || failure.Error == "" {
		t.Fatalf("失败 /probe 状态或部分结果错误: %+v", failure)
	}
	// requests 应包含两轮成功/失败探测的四个上游调用。
	requests := fixture.snapshotRequests()
	if len(requests) != 4 || requests[2].Params.Name != "user_info" || requests[3].Params.Name != "get_quota" {
		t.Fatalf("探测工具调用次数或顺序错误: %+v", requests)
	}
}

// TestHealthTokenExpiryStatuses 覆盖未配置、正常、七天内即将过期和已过期四种健康状态。
func TestHealthTokenExpiryStatuses(t *testing.T) {
	// currentNow 固定健康检查时钟，避免剩余秒数断言受真实时间流逝影响。
	currentNow := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	// cases 以到期偏移描述四种运维状态，未配置用 configured=false 区分。
	cases := []struct {
		// name 是测试场景名称。
		name string
		// configured 表示是否写入 token_expires_at。
		configured bool
		// offset 是到期时刻相对 currentNow 的偏移量。
		offset time.Duration
		// wantStatus 是预期的 token_status 枚举值。
		wantStatus string
		// wantSoon 表示有效 Token 是否应触发七天内提醒。
		wantSoon bool
	}{
		{name: "未配置", configured: false, wantStatus: "not_configured"},
		{name: "正常", configured: true, offset: 8 * 24 * time.Hour, wantStatus: "valid"},
		{name: "即将过期", configured: true, offset: 7 * 24 * time.Hour, wantStatus: "expiring_soon", wantSoon: true},
		{name: "已过期", configured: true, offset: -90 * time.Second, wantStatus: "expired"},
	}
	// item 是当前到期状态用例。
	for _, item := range cases {
		// subtest 让每个状态拥有独立桥接实例和缓存，避免熔断或状态串扰。
		t.Run(item.name, func(t *testing.T) {
			// cfg 使用最小旧配置，Token 到期字段按用例可选写入。
			cfg := Config{
				MCPURL:      "https://example.invalid/mcp",
				MCPTool:     "share_create",
				MCPPathArg:  "path",
				ItemPathMap: map[string]string{"item": "/docs/a.zip"},
			}
			if item.configured {
				cfg.TokenExpiresAt = tokenExpiryValue(currentNow.Add(item.offset).Format(time.RFC3339))
			}
			// normalizeErr 保存到期时间解析与配置校验错误。
			if normalizeErr := cfg.normalizeAndValidate(); normalizeErr != nil {
				t.Fatal(normalizeErr)
			}
			// server 只需要健康检查，不需要真实上游创建器调用。
			server, serverErr := newBridgeServer(cfg, "", &fakeShareCreator{})
			if serverErr != nil {
				t.Fatal(serverErr)
			}
			// 健康检查回调返回固定时刻，保证状态与剩余秒数使用同一基准。
			server.now = func() time.Time { return currentNow }
			// recorder 保存当前用例的 /health 响应。
			recorder := httptest.NewRecorder()
			server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/health", nil))
			if recorder.Code != http.StatusOK {
				t.Fatalf("健康检查状态码错误: %d", recorder.Code)
			}
			// response 保存健康 JSON 的到期提醒字段。
			var response healthResponse
			// decodeErr 保存健康响应解码错误。
			if decodeErr := json.Unmarshal(recorder.Body.Bytes(), &response); decodeErr != nil {
				t.Fatal(decodeErr)
			}
			if response.TokenStatus != item.wantStatus || response.TokenExpiringSoon != item.wantSoon {
				t.Fatalf("Token 状态错误: got=%+v wantStatus=%s wantSoon=%v", response, item.wantStatus, item.wantSoon)
			}
			if !item.configured {
				if response.TokenExpiresAt != "" || response.TokenRemainingSeconds != nil {
					t.Fatalf("未配置 Token 不应返回到期字段: %+v", response)
				}
				return
			}
			// wantExpiry 是按 RFC3339 UTC 输出的预期到期时间。
			wantExpiry := currentNow.Add(item.offset).UTC().Format(time.RFC3339)
			if response.TokenExpiresAt != wantExpiry || response.TokenRemainingSeconds == nil {
				t.Fatalf("到期时间或剩余秒数字段缺失: %+v", response)
			}
			// wantRemaining 是固定的整秒偏移，已过期场景也保留负数。
			wantRemaining := int64(item.offset.Seconds())
			if *response.TokenRemainingSeconds != wantRemaining {
				t.Fatalf("剩余秒数错误: got=%d want=%d", *response.TokenRemainingSeconds, wantRemaining)
			}
		})
	}
}

// TestProbeDoesNotUseRequestBodySecrets 确认探测不需要请求体，也不会把请求体内容当作上游参数或响应。
func TestProbeDoesNotUseRequestBodySecrets(t *testing.T) {
	// responder 只返回不含秘密的成功用户与容量结果。
	responder := func(request jsonRPCRequest) jsonRPCResponse {
		if request.Params.Name == "user_info" || request.Params.Name == "get_quota" {
			return fakeToolResponse(t, fakeStructuredResult(map[string]any{"ok": true}))
		}
		return jsonRPCResponse{Error: &jsonRPCError{Code: -32601, Message: "unexpected tool"}}
	}
	// bridge 使用无本机鉴权配置，验证请求体秘密不会被探测接口反射。
	bridge, _ := newProbeTestBridge(t, responder, "")
	// body 含有模拟秘密，探测接口应忽略它而不是反射到响应。
	body := []byte(`{"token":"request-secret","cookie":"request-cookie"}`)
	// request 是带有多余 JSON 正文的 POST /probe，接口不需要也不解析该正文。
	request := httptest.NewRequest(http.MethodPost, "/probe", bytes.NewReader(body))
	// recorder 保存忽略请求体后的安全响应。
	recorder := httptest.NewRecorder()
	bridge.Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || strings.Contains(recorder.Body.String(), "request-secret") || strings.Contains(recorder.Body.String(), "request-cookie") {
		t.Fatalf("探测请求体被错误使用或回显: code=%d body=%s", recorder.Code, recorder.Body.String())
	}

}
