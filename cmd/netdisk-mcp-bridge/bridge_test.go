package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestLoadConfigValidation 覆盖配置文件校验与安全默认值归一化。
func TestLoadConfigValidation(t *testing.T) {
	// tmpDir 保存临时测试配置文件目录。
	tmpDir := t.TempDir()
	// validPath 是包含最小必需字段的合法配置文件路径。
	validPath := filepath.Join(tmpDir, "valid.json")
	// validJSON 是合法配置内容。
	validJSON := `{
		"mcp_url": "https://example.invalid/mcp",
		"mcp_tool": "share_create",
		"mcp_path_arg": "path",
		"mcp_period_arg": "period",
		"item_path_map": {"item-1": "/ppt/a.zip"}
	}`
	// writeErr 保存写入合法测试配置文件时的错误。
	if writeErr := os.WriteFile(validPath, []byte(validJSON), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	// cfg、loadErr 保存加载后的配置与错误。
	cfg, loadErr := loadConfig(validPath)
	if loadErr != nil {
		t.Fatalf("合法配置加载失败: %v", loadErr)
	}
	if cfg.ListenAddr != defaultListenAddr || cfg.SharePeriodDays != defaultSharePeriodDays || cfg.MCPAuthHeader != "Authorization" {
		t.Fatalf("默认值未正确补齐: %+v", cfg)
	}
	// invalidPath 是缺少白名单映射的非法配置文件路径。
	invalidPath := filepath.Join(tmpDir, "invalid.json")
	// invalidJSON 是非法配置内容。
	invalidJSON := `{"mcp_url":"https://example.invalid/mcp","mcp_tool":"t","mcp_path_arg":"path"}`
	// writeErr 保存写入非法测试配置文件时的错误。
	if writeErr := os.WriteFile(invalidPath, []byte(invalidJSON), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	// err 保存缺少白名单时返回的校验错误。
	if _, err := loadConfig(invalidPath); err == nil {
		t.Fatal("缺少 item_path_map 的配置必须被拒绝")
	}
}

// TestMCPClientJSONAndSSEResponse 验证 JSON-RPC 2.0 在纯 JSON 与 SSE 两种响应下都能解析分享链与提取码。
func TestMCPClientJSONAndSSEResponse(t *testing.T) {
	// sseMode 控制模拟 MCP 服务端返回纯 JSON 还是 text/event-stream。
	var sseMode atomic.Bool
	// capturedAuth 记录收到的上游认证头值。
	var capturedAuth atomic.Value
	// mockServer 模拟兼容 MCP Streamable HTTP 协议的上游服务。
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedAuth.Store(r.Header.Get("Authorization"))
		// req 保存解码出的 JSON-RPC 请求。
		var req jsonRPCRequest
		// decodeErr 保存模拟服务端解码请求体时的错误。
		if decodeErr := json.NewDecoder(r.Body).Decode(&req); decodeErr != nil {
			t.Errorf("解码模拟 MCP 请求失败: %v", decodeErr)
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if req.Method != "tools/call" || req.Params.Name != "create_share" {
			t.Errorf("MCP 调用方法或工具名异常: %+v", req)
		}
		if req.Params.Arguments["path"] != "/ppt/year-end.zip" || req.Params.Arguments["period"] != float64(7) {
			t.Errorf("MCP 调用参数异常: %+v", req.Params.Arguments)
		}
		if sseMode.Load() {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"{\\\"data\\\":{\\\"share_url\\\":\\\"https://pan.example.invalid/s/sse1\\\",\\\"pwd\\\":\\\"ab12\\\"}}\"}]}}\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"structuredContent":{"link":"https://pan.example.invalid/s/json1","extract_code":"xy89"}}}`))
	}))
	defer mockServer.Close()

	// cfg 是面向模拟 MCP 服务的测试配置。
	cfg := Config{
		MCPURL:           mockServer.URL,
		MCPTool:          "create_share",
		MCPPathArg:       "path",
		MCPPeriodArg:     "period",
		SharePeriodDays:  7,
		MinIntervalMS:    1,
		RequestTimeoutMS: 5000,
		FailureThreshold: 3,
		CooldownMS:       60000,
		ItemPathMap:      map[string]string{"item-1": "/ppt/year-end.zip"},
	}
	// err 保存测试配置归一化错误。
	if err := cfg.normalizeAndValidate(); err != nil {
		t.Fatal(err)
	}
	// client 是待测 MCP 客户端。
	client := newMCPClient(cfg, "secret-token", mockServer.Client())

	// jsonRes、jsonErr 保存纯 JSON 响应调用结果。
	jsonRes, jsonErr := client.CreateShareLink(context.Background(), "/ppt/year-end.zip")
	if jsonErr != nil {
		t.Fatalf("JSON 响应解析失败: %v", jsonErr)
	}
	if jsonRes.ShareURL != "https://pan.example.invalid/s/json1" || jsonRes.ExtractCode != "xy89" {
		t.Fatalf("JSON 提取字段不符: %+v", jsonRes)
	}
	if !strings.Contains(jsonRes.Content, "链接：https://pan.example.invalid/s/json1") || !strings.Contains(jsonRes.Content, "提取码：xy89") {
		t.Fatalf("发货文本格式不符: %q", jsonRes.Content)
	}
	// gotAuth 保存模拟服务端实际收到的 Authorization 请求头。
	if gotAuth, _ := capturedAuth.Load().(string); gotAuth != "Bearer secret-token" {
		t.Fatalf("认证头传递异常: %q", gotAuth)
	}

	sseMode.Store(true)
	// sseRes、sseErr 保存 SSE 响应调用结果。
	sseRes, sseErr := client.CreateShareLink(context.Background(), "/ppt/year-end.zip")
	if sseErr != nil {
		t.Fatalf("SSE 响应解析失败: %v", sseErr)
	}
	if sseRes.ShareURL != "https://pan.example.invalid/s/sse1" || sseRes.ExtractCode != "ab12" {
		t.Fatalf("SSE 提取字段不符: %+v", sseRes)
	}
}

// TestMCPClientErrors 验证协议错误、isError 与缺少链接字段时显式失败。
func TestMCPClientErrors(t *testing.T) {
	// responseBody 是当前测试子场景返回的响应正文。
	var responseBody string
	// mockServer 按场景返回错误响应。
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(responseBody))
	}))
	defer mockServer.Close()

	// cfg 是测试配置。
	cfg := Config{
		MCPURL:      mockServer.URL,
		MCPTool:     "create_share",
		MCPPathArg:  "path",
		ItemPathMap: map[string]string{"i": "/p"},
	}
	// err 保存错误场景测试配置归一化结果。
	if err := cfg.normalizeAndValidate(); err != nil {
		t.Fatal(err)
	}
	// client 是待测 MCP 客户端。
	client := newMCPClient(cfg, "", mockServer.Client())

	// cases 定义三种典型上游异常响应。
	cases := []struct {
		// name 是用例名称。
		name string
		// body 是服务端返回正文。
		body string
		// wantSubstr 是预期包含的错误关键词。
		wantSubstr string
	}{
		{name: "协议错误", body: `{"jsonrpc":"2.0","error":{"code":-32000,"message":"rate limited"}}`, wantSubstr: "rate limited"},
		{name: "工具执行失败", body: `{"jsonrpc":"2.0","result":{"isError":true,"content":[{"type":"text","text":"permission denied"}]}}`, wantSubstr: "permission denied"},
		{name: "缺少分享链接", body: `{"jsonrpc":"2.0","result":{"content":[{"type":"text","text":"{\"ok\":true}"}]}}`, wantSubstr: "未找到分享链接"},
	}
	// item 是当前遍历的错误用例。
	for _, item := range cases {
		responseBody = item.body
		// _, err 保存调用错误。
		if _, err := client.CreateShareLink(context.Background(), "/p"); err == nil || !strings.Contains(err.Error(), item.wantSubstr) {
			t.Fatalf("%s: got=%v want包含 %q", item.name, err, item.wantSubstr)
		}
	}
}

// fakeShareCreator 是用于测试鉴权、幂等、并发去重、节流与熔断的内存桩。
type fakeShareCreator struct {
	// mu 保护 calls 与 paths 记录。
	mu sync.Mutex
	// calls 记录上游被真实调用的次数。
	calls int
	// paths 按顺序记录上游收到的文件路径。
	paths []string
	// fn 自定义每次调用行为。
	fn func(ctx context.Context, path string) (shareResult, error)
}

// CreateShareLink 记录调用并执行注入的桩行为。
func (f *fakeShareCreator) CreateShareLink(ctx context.Context, remotePath string) (shareResult, error) {
	f.mu.Lock()
	f.calls++
	f.paths = append(f.paths, remotePath)
	// fn 保存加锁期间快照的自定义桩回调，避免锁内执行测试回调。
	fn := f.fn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, remotePath)
	}
	return shareResult{Content: "链接：https://pan.example.invalid/s/ok\n提取码：1234", ShareURL: "https://pan.example.invalid/s/ok", ExtractCode: "1234"}, nil
}

// TestBridgeAuthAllowlistIdempotencyAndPersistence 验证鉴权、白名单、幂等缓存与重启恢复。
func TestBridgeAuthAllowlistIdempotencyAndPersistence(t *testing.T) {
	// stateFile 是测试使用的持久化幂等文件路径。
	stateFile := filepath.Join(t.TempDir(), "state.json")
	// cfg 是桥接测试配置。
	cfg := Config{
		MCPURL:           "https://example.invalid/mcp",
		MCPTool:          "share_create",
		MCPPathArg:       "path",
		StateFile:        stateFile,
		MinIntervalMS:    1000,
		FailureThreshold: 2,
		CooldownMS:       60000,
		ItemPathMap: map[string]string{
			"item-1":     "/ppt/default.zip",
			"item-1:pro": "/ppt/pro.zip",
		},
	}
	// err 保存桥接测试配置归一化结果。
	if err := cfg.normalizeAndValidate(); err != nil {
		t.Fatal(err)
	}
	// fake 是记录调用次数的假创建器。
	fake := &fakeShareCreator{}
	// server 是首个桥接实例。
	server, err := newBridgeServer(cfg, "local-key", fake)
	if err != nil {
		t.Fatal(err)
	}
	// slept 保存桥接调用等待函数的时长记录。
	var slept []time.Duration
	server.sleep = func(_ context.Context, d time.Duration) error {
		slept = append(slept, d)
		return nil
	}
	// handler 是待测 HTTP 路由处理器。
	handler := server.Handler()

	// healthRec 检查无需鉴权的健康检查接口。
	healthRec := httptest.NewRecorder()
	handler.ServeHTTP(healthRec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if healthRec.Code != http.StatusOK {
		t.Fatalf("健康检查失败: code=%d", healthRec.Code)
	}

	// unauthRec 验证缺少令牌被 401 拒绝。
	unauthRec := httptest.NewRecorder()
	handler.ServeHTTP(unauthRec, httptest.NewRequest(http.MethodPost, "/deliver", bytes.NewBufferString(`{"item_id":"item-1","idempotency_key":"k1"}`)))
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("无令牌请求应返回 401: got=%d", unauthRec.Code)
	}

	// unmappedReq 验证未在白名单的商品被 404 拒绝。
	unmappedReq := httptest.NewRequest(http.MethodPost, "/deliver", bytes.NewBufferString(`{"item_id":"unknown","idempotency_key":"k2"}`))
	unmappedReq.Header.Set("Authorization", "Bearer local-key")
	// unmappedRec 保存未映射商品的响应。
	unmappedRec := httptest.NewRecorder()
	handler.ServeHTTP(unmappedRec, unmappedReq)
	if unmappedRec.Code != http.StatusNotFound {
		t.Fatalf("未映射商品应返回 404: got=%d", unmappedRec.Code)
	}

	// firstReq 命中带规格复合键 "item-1:pro"。
	firstReq := httptest.NewRequest(http.MethodPost, "/deliver", bytes.NewBufferString(`{"order_id":"o1","item_id":"item-1","spec_value":"pro","idempotency_key":"k-pro"}`))
	firstReq.Header.Set("Authorization", "Bearer local-key")
	// firstRec 保存首次发货响应。
	firstRec := httptest.NewRecorder()
	handler.ServeHTTP(firstRec, firstReq)
	if firstRec.Code != http.StatusOK {
		t.Fatalf("首次发货失败: code=%d body=%s", firstRec.Code, firstRec.Body.String())
	}
	// firstResp 保存解码后的首次响应。
	var firstResp deliverResponse
	// err 保存首次发货响应 JSON 解码错误。
	if err := json.Unmarshal(firstRec.Body.Bytes(), &firstResp); err != nil {
		t.Fatal(err)
	}
	if firstResp.IdempotentHit || !strings.Contains(firstResp.Content, "https://pan.example.invalid/s/ok") {
		t.Fatalf("首次响应字段异常: %+v", firstResp)
	}
	if fake.calls != 1 || fake.paths[0] != "/ppt/pro.zip" {
		t.Fatalf("未命中规格复合键映射: calls=%d paths=%v", fake.calls, fake.paths)
	}

	// restarted 模拟进程重启后重新加载 stateFile。
	restarted, err := newBridgeServer(cfg, "local-key", fake)
	if err != nil {
		t.Fatal(err)
	}
	// retryReq 使用同一幂等键再次请求。
	retryReq := httptest.NewRequest(http.MethodPost, "/deliver", bytes.NewBufferString(`{"order_id":"o1","item_id":"item-1","spec_value":"pro","idempotency_key":"k-pro"}`))
	retryReq.Header.Set("Authorization", "Bearer local-key")
	// retryRec 保存重启后命中持久化幂等缓存的响应。
	retryRec := httptest.NewRecorder()
	restarted.Handler().ServeHTTP(retryRec, retryReq)
	if retryRec.Code != http.StatusOK {
		t.Fatalf("重启后幂等请求失败: code=%d", retryRec.Code)
	}
	// retryResp 保存重启后响应对象。
	var retryResp deliverResponse
	// err 保存重启后响应 JSON 解码错误。
	if err := json.Unmarshal(retryRec.Body.Bytes(), &retryResp); err != nil {
		t.Fatal(err)
	}
	if !retryResp.IdempotentHit || retryResp.Content != firstResp.Content || fake.calls != 1 {
		t.Fatalf("重启后未命中幂等缓存: resp=%+v calls=%d", retryResp, fake.calls)
	}
	if len(slept) != 1 || slept[0] != 0 {
		t.Fatalf("首次请求不应发生多余等待: %v", slept)
	}
}

// TestBridgeConcurrentDedupAndCircuitBreaker 验证同键并发去重、节流等待与连续失败熔断。
func TestBridgeConcurrentDedupAndCircuitBreaker(t *testing.T) {
	// cfg 设置失败阈值为 2、最小间隔 500ms 以便验证熔断与节流。
	cfg := Config{
		MCPURL:           "https://example.invalid/mcp",
		MCPTool:          "share_create",
		MCPPathArg:       "path",
		MinIntervalMS:    500,
		FailureThreshold: 2,
		CooldownMS:       60000,
		ItemPathMap:      map[string]string{"item-1": "/ppt/a.zip"},
	}
	// err 保存并发去重测试配置归一化结果。
	if err := cfg.normalizeAndValidate(); err != nil {
		t.Fatal(err)
	}
	// release 阻塞首个上游调用以制造真实并发同键竞争。
	release := make(chan struct{})
	// started 通知测试首个上游请求已进入执行。
	started := make(chan struct{}, 1)
	// fake 控制上游按需返回成功或失败。
	fake := &fakeShareCreator{fn: func(_ context.Context, _ string) (shareResult, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return shareResult{Content: "链接：https://pan.example.invalid/s/dedup"}, nil
	}}
	// server 是待测桥接实例。
	server, err := newBridgeServer(cfg, "", fake)
	if err != nil {
		t.Fatal(err)
	}
	// baseTime 是受控测试时钟起点。
	baseTime := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	server.now = func() time.Time { return baseTime }
	// waitRecorded 保存节流等待时间记录。
	var waitRecorded []time.Duration
	// waitMu 保护 waitRecorded 切片并发写入。
	var waitMu sync.Mutex
	server.sleep = func(_ context.Context, d time.Duration) error {
		waitMu.Lock()
		waitRecorded = append(waitRecorded, d)
		waitMu.Unlock()
		return nil
	}

	// wg 等待两条并发同键请求结束。
	var wg sync.WaitGroup
	// results 保存两条并发请求的成功结果。
	results := make([]shareResult, 2)
	// errs 保存两条并发请求的错误。
	errs := make([]error, 2)
	// idx 是并发请求序号。
	for idx := range 2 {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			// res、_, callErr 保存当前协程结果。
			res, _, callErr := server.deliverIdempotent(context.Background(), "same-key", "/ppt/a.zip")
			results[slot] = res
			errs[slot] = callErr
		}(idx)
	}
	<-started
	// 放行上游请求前稍作等待确保第二条已挂在 inflight 表上。
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || fake.calls != 1 {
		t.Fatalf("并发同键请求未去重: calls=%d errs=%v", fake.calls, errs)
	}
	if results[0].Content != results[1].Content {
		t.Fatalf("并发同键请求结果不一致: %+v vs %+v", results[0], results[1])
	}

	// 切换上游持续失败以触发 2 次阈值熔断，并验证第 2 次触发了节流等待。
	fake.fn = func(_ context.Context, _ string) (shareResult, error) {
		return shareResult{}, errors.New("upstream risk limit")
	}
	// callErr 保存第一次失败尝试返回的错误。
	if _, _, callErr := server.deliverIdempotent(context.Background(), "fail-1", "/ppt/a.zip"); callErr == nil {
		t.Fatal("第一次失败调用应返回错误")
	}
	// callErr 保存第二次失败尝试返回的错误。
	if _, _, callErr := server.deliverIdempotent(context.Background(), "fail-2", "/ppt/a.zip"); callErr == nil {
		t.Fatal("第二次失败调用应返回错误并打开熔断")
	}
	// callErr 保存熔断打开后返回的哨兵错误。
	if _, _, callErr := server.deliverIdempotent(context.Background(), "fail-3", "/ppt/a.zip"); !errors.Is(callErr, errCircuitOpen) {
		t.Fatalf("熔断打开后应返回 errCircuitOpen: got=%v", callErr)
	}
	if fake.calls != 3 {
		t.Fatalf("熔断后不应继续穿透上游: calls=%d", fake.calls)
	}
	waitMu.Lock()
	// hasThrottleWait 检查后续调用是否确实计算了 500ms 节流等待。
	hasThrottleWait := false
	// d 是记录的单次节流时长。
	for _, d := range waitRecorded {
		if d == 500*time.Millisecond {
			hasThrottleWait = true
		}
	}
	waitMu.Unlock()
	if !hasThrottleWait {
		t.Fatalf("未观察到预期节流等待 500ms: %v", waitRecorded)
	}
}

// TestLegacyStreamableConfigAndPWDValidation 验证旧路径配置仍可不提供 pwd，同时非法默认 pwd 会在启动前被拒绝。
func TestLegacyStreamableConfigAndPWDValidation(t *testing.T) {
	// cfg 使用升级前的字段集合，只显式选择 streamable_http，不引入任何 fsid 新配置。
	cfg := Config{
		Transport:    transportStreamableHTTP,
		MCPURL:       "https://example.invalid/sse",
		MCPTool:      "share_create",
		MCPPathArg:   "path",
		MCPPeriodArg: "period",
		ItemPathMap:  map[string]string{"item": "/docs/a.zip"},
	}
	// normalizeErr 保存旧配置默认值补齐与传输校验结果。
	if normalizeErr := cfg.normalizeAndValidate(); normalizeErr != nil {
		t.Fatal(normalizeErr)
	}
	if cfg.useLegacySSE() {
		t.Fatal("显式 streamable_http 必须保留旧传输，即使地址路径以 /sse 结尾")
	}
	// client 仅用于本地参数组装，不会向 example.invalid 发起网络请求。
	client := newMCPClient(cfg, "", nil)
	// args、pwd、err 保存旧路径模式的实际参数、空提取码和组装错误。
	args, pwd, err := client.buildShareArguments(context.Background(), "/docs/a.zip", ItemShareOverride{})
	if err != nil || pwd != "" {
		t.Fatalf("旧路径配置不应强制要求 pwd: pwd=%q err=%v", pwd, err)
	}
	if args["path"] != "/docs/a.zip" || args["period"] != defaultSharePeriodDays {
		t.Fatalf("旧路径或默认 period 行为发生变化: %+v", args)
	}
	// exists 表示旧配置没有启用 fsid 模式时是否意外产生 fsid_list。
	if _, exists := args["fsid_list"]; exists {
		t.Fatalf("旧路径配置不应发送 fsid_list: %+v", args)
	}
	// invalidConfig 复制旧配置并写入含特殊符号的非法提取码。
	invalidConfig := cfg
	invalidConfig.SharePWD = "ab!2"
	// invalidErr 保存启动前严格 pwd 校验应返回的错误。
	if invalidErr := invalidConfig.normalizeAndValidate(); invalidErr == nil {
		t.Fatal("非法 share_pwd 必须在配置校验阶段被拒绝")
	}
}
