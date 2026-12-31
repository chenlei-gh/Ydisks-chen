package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// legacySSEFixture 是可控的本地老式 SSE MCP 服务，测试通过通道决定何时回传哪条响应。
type legacySSEFixture struct {
	// server 提供 /sse 长连接与 /messages POST 两个同源端点。
	server *httptest.Server
	// endpoint 是服务端在 endpoint 事件中下发的原始地址文本。
	endpoint string
	// closeAfterMessage 控制每条响应后是否主动关闭当前 SSE 流，用于重连测试。
	closeAfterMessage bool
	// events 携带待写入 SSE 流的 JSON-RPC 响应，由测试 goroutine 发送、SSE handler 接收。
	events chan string
	// requests 携带 endpoint 收到的 JSON-RPC 请求，由 POST handler 发送、测试接收。
	requests chan jsonRPCRequest
	// streamDone 在每条 SSE handler 退出后收到一个信号，用于验证连接清理。
	streamDone chan struct{}
	// connections 统计实际建立的 SSE 连接数，验证复连而非重复并发建连。
	connections atomic.Int64
	// lastSession 保存最近一次 POST 的 session 查询参数，验证相对 endpoint 的查询串未丢失。
	lastSession atomic.Value
	// blockPOST 在消息请求解码后阻止响应，用于验证 Close 能取消仍在网络等待中的 POST。
	blockPOST bool
	// postDone 在阻塞 POST 的服务端 Context 结束后关闭，证明取消已传播到假服务。
	postDone chan struct{}
}

// newLegacySSEFixture 启动指定 endpoint 与断流行为的本地假服务，并在测试结束时关闭全部 HTTP 资源。
func newLegacySSEFixture(t *testing.T, endpoint string, closeAfterMessage bool) *legacySSEFixture {
	t.Helper()
	// fixture 初始化有界通道，避免假服务 handler 因测试暂未接收而永久阻塞。
	fixture := &legacySSEFixture{
		endpoint:          endpoint,
		closeAfterMessage: closeAfterMessage,
		events:            make(chan string, 16),
		requests:          make(chan jsonRPCRequest, 16),
		streamDone:        make(chan struct{}, 8),
		postDone:          make(chan struct{}),
	}
	// mux 将长连接和消息 POST 分派到各自的并发安全假处理器。
	mux := http.NewServeMux()
	mux.HandleFunc("/sse", fixture.handleSSE)
	mux.HandleFunc("/messages", fixture.handleMessage)
	fixture.server = httptest.NewServer(mux)
	t.Cleanup(fixture.server.Close)
	return fixture
}

// handleSSE 下发 endpoint 后转发 events 中的 message，并在请求 Context 取消时退出长连接。
func (f *legacySSEFixture) handleSSE(w http.ResponseWriter, r *http.Request) {
	f.connections.Add(1)
	// 退出通知只写入带缓冲通道，测试未立即读取也不会阻塞 handler 清理。
	defer func() { f.streamDone <- struct{}{} }()
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	// flusher、ok 保存 ResponseWriter 的立即推送能力与接口匹配结果。
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	// 先发送相对或绝对 endpoint，客户端必须完成解析与同源校验后才能 POST。
	_, _ = fmt.Fprintf(w, "event: endpoint\ndata: %s\n\n", f.endpoint)
	flusher.Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		// payload 是测试指定的一条 JSON-RPC 响应，不经过假服务额外改写。
		case payload := <-f.events:
			_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", payload)
			flusher.Flush()
			if f.closeAfterMessage {
				return
			}
		}
	}
}

// handleMessage 解码 endpoint POST 请求、记录 session 查询参数并返回 202，响应由 SSE 流异步给出。
func (f *legacySSEFixture) handleMessage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	f.lastSession.Store(r.URL.Query().Get("session"))
	// request 保存待测客户端发送的 JSON-RPC 请求。
	var request jsonRPCRequest
	// decodeErr 保存假服务读取请求体的 JSON 错误。
	if decodeErr := json.NewDecoder(r.Body).Decode(&request); decodeErr != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	f.requests <- request
	if f.blockPOST {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
			// 超时兜底只防止回归失败时 httptest 清理永久等待，不作为测试通过条件。
		}
		close(f.postDone)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// awaitSSERequest 在 2 秒内读取一条 POST 请求，超时表示建连或 endpoint 流程未按协议完成。
func awaitSSERequest(t *testing.T, fixture *legacySSEFixture) jsonRPCRequest {
	t.Helper()
	select {
	// request 是假 endpoint 已完整解码的 JSON-RPC 请求。
	case request := <-fixture.requests:
		return request
	case <-time.After(2 * time.Second):
		t.Fatal("等待 SSE 消息 POST 超时")
		return jsonRPCRequest{}
	}
}

// sendSSEResponse 向假流写入指定请求 id 的原始 result，测试可自由控制响应顺序。
func sendSSEResponse(t *testing.T, fixture *legacySSEFixture, requestID int64, result string) {
	t.Helper()
	// payload 是保持请求 id 的 JSON-RPC 响应，result 由调用方按场景构造。
	payload := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":%s}`, requestID, result)
	select {
	case fixture.events <- payload:
	case <-time.After(2 * time.Second):
		t.Fatal("写入假 SSE 响应超时")
	}
}

// sendSSEShare 向指定请求返回含 link 的结构化分享结果，驱动完整 CreateShareLink 调用结束。
func sendSSEShare(t *testing.T, fixture *legacySSEFixture, requestID int64, link string) {
	t.Helper()
	// result 使用 JSON 字符串转义构造链接字段，避免测试地址中的特殊字符破坏报文。
	result := fmt.Sprintf(`{"structuredContent":{"link":%q}}`, link)
	sendSSEResponse(t, fixture, requestID, result)
}

// legacyShareCallResult 保存异步分享调用的结果，便于测试先控制上游响应再读取返回值。
type legacyShareCallResult struct {
	// result 是调用成功时提取的分享内容。
	result shareResult
	// err 是调用取消、建连失败或协议错误的返回原因。
	err error
}

// newLegacyTestClient 创建并校验使用假 SSE 地址的客户端配置，authToken 仅用于本地认证头断言。
func newLegacyTestClient(t *testing.T, fixture *legacySSEFixture, transport string) *mcpClient {
	t.Helper()
	// cfg 使用 auto 或显式 sse 模式，路径分享参数与旧配置保持一致。
	cfg := Config{
		Transport:        transport,
		MCPURL:           fixture.server.URL + "/sse",
		MCPTool:          "create_share",
		MCPPathArg:       "path",
		MCPPeriodArg:     "period",
		SharePeriodDays:  7,
		RequestTimeoutMS: 1000,
		ItemPathMap:      map[string]string{"item": "/docs/a.zip"},
	}
	// normalizeErr 保存测试配置校验错误。
	if normalizeErr := cfg.normalizeAndValidate(); normalizeErr != nil {
		t.Fatal(normalizeErr)
	}
	// client 使用假服务客户端的连接池，长连接仍由被测传输独立持有。
	client := newMCPClient(cfg, "secret-token", fixture.server.Client())
	t.Cleanup(client.Close)
	return client
}

// awaitLegacyStreamEnd 等待假 SSE handler 退出，证明 Close 或服务端断流已传播到 HTTP 层。
func awaitLegacyStreamEnd(t *testing.T, fixture *legacySSEFixture) {
	t.Helper()
	select {
	case <-fixture.streamDone:
	case <-time.After(2 * time.Second):
		t.Fatal("等待 SSE 连接退出超时")
	}
}

// TestLegacySSEEndpointPostAndClose 覆盖 auto 检测、相对 endpoint 解析、POST 回传、查询串保留与关闭清理。
func TestLegacySSEEndpointPostAndClose(t *testing.T) {
	// fixture 使用带 session 的相对 endpoint，验证 ResolveReference 不丢失消息会话。
	fixture := newLegacySSEFixture(t, "/messages?session=abc", false)
	// client 的 /sse 路径应在 auto 模式下选择老式长连接。
	client := newLegacyTestClient(t, fixture, transportAuto)
	if client.legacySSE == nil {
		t.Fatal("auto 模式未识别 /sse 地址")
	}
	// callDone 接收被 POST/流响应控制的异步分享结果。
	callDone := make(chan legacyShareCallResult, 1)
	// 当前 goroutine 只执行一次分享调用，并把结果写回带缓冲通道供主测试协程断言。
	go func() {
		// result、err 保存完整 SSE 分享调用的结果与错误。
		result, err := client.CreateShareLink(context.Background(), "/docs/a.zip")
		callDone <- legacyShareCallResult{result: result, err: err}
	}()
	// request 是客户端经 endpoint 发来的首条 tools/call 请求。
	request := awaitSSERequest(t, fixture)
	if request.ID != 1 || request.Params.Name != "create_share" || request.Params.Arguments["path"] != "/docs/a.zip" {
		t.Fatalf("SSE POST 请求内容异常: %+v", request)
	}
	// session、_ 保存 POST 实际收到的会话查询参数与类型断言结果。
	if session, _ := fixture.lastSession.Load().(string); session != "abc" {
		t.Fatalf("相对 endpoint 的 session 查询参数丢失: %q", session)
	}
	sendSSEShare(t, fixture, request.ID, "https://pan.example.invalid/s/sse-ok")
	select {
	// call 保存完整调用的成功结果。
	case call := <-callDone:
		if call.err != nil || call.result.ShareURL != "https://pan.example.invalid/s/sse-ok" {
			t.Fatalf("SSE 分享调用失败: result=%+v err=%v", call.result, call.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("等待 SSE 分享结果超时")
	}
	client.Close()
	awaitLegacyStreamEnd(t, fixture)
	if fixture.connections.Load() != 1 {
		t.Fatalf("单次会话应只建立一条 SSE 连接: %d", fixture.connections.Load())
	}
}

// TestLegacySSERejectsCrossOriginEndpoint 验证 endpoint 指向其他主机时在建连阶段失败且不会发送消息 POST。
func TestLegacySSERejectsCrossOriginEndpoint(t *testing.T) {
	// fixture 返回绝对跨域地址，模拟被篡改或恶意的 endpoint 事件。
	fixture := newLegacySSEFixture(t, "http://example.invalid/messages", false)
	// client 使用显式 sse，确保测试不依赖 auto 路径判断。
	client := newLegacyTestClient(t, fixture, transportSSE)
	// err 保存同源安全校验返回的错误。
	if _, err := client.CreateShareLink(context.Background(), "/docs/a.zip"); err == nil || !strings.Contains(err.Error(), "跨源") {
		t.Fatalf("跨源 endpoint 必须被拒绝: %v", err)
	}
	select {
	// request 是不应出现的跨源建连后 POST。
	case request := <-fixture.requests:
		t.Fatalf("跨源 endpoint 不应收到 POST: %+v", request)
	default:
	}
	client.Close()
	awaitLegacyStreamEnd(t, fixture)
}

// TestLegacySSEContextCancelRemovesPending 验证已 POST 请求在 Context 取消后立即返回并从 pending map 删除。
func TestLegacySSEContextCancelRemovesPending(t *testing.T) {
	// fixture 保持长连接但不主动回传响应，以制造 pending 等待。
	fixture := newLegacySSEFixture(t, "/messages", false)
	// client 是被测共享传输客户端。
	client := newLegacyTestClient(t, fixture, transportSSE)
	// callCtx、cancel 控制单次调用生命周期，不代表关闭整个共享 SSE 会话。
	callCtx, cancel := context.WithCancel(context.Background())
	// callDone 接收取消后的调用终态。
	callDone := make(chan legacyShareCallResult, 1)
	// 当前 goroutine 执行会被取消的分享调用，响应通道容量防止测试退出时阻塞。
	go func() {
		// result、err 保存取消路径的空调用结果与 Context 错误。
		result, err := client.CreateShareLink(callCtx, "/docs/a.zip")
		callDone <- legacyShareCallResult{result: result, err: err}
	}()
	_ = awaitSSERequest(t, fixture)
	cancel()
	select {
	// call 保存取消后的返回结果。
	case call := <-callDone:
		if call.err == nil || !strings.Contains(call.err.Error(), "context canceled") {
			t.Fatalf("取消后应返回 context canceled: %v", call.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Context 取消后调用未返回")
	}
	client.legacySSE.mu.Lock()
	// pendingCount 是取消清理后的等待请求数，必须为 0。
	pendingCount := len(client.legacySSE.pending)
	client.legacySSE.mu.Unlock()
	if pendingCount != 0 {
		t.Fatalf("取消后遗留 %d 个 pending 请求", pendingCount)
	}
	client.Close()
	awaitLegacyStreamEnd(t, fixture)
}

// TestLegacySSECloseUnblocksPending 验证 Close 会唤醒尚未收到响应的调用并等待长连接退出。
func TestLegacySSECloseUnblocksPending(t *testing.T) {
	// fixture 不发送工具响应，使调用持续处于 pending。
	fixture := newLegacySSEFixture(t, "/messages", false)
	// client 在测试 Cleanup 中还会重复 Close，用于覆盖幂等性。
	client := newLegacyTestClient(t, fixture, transportSSE)
	// callDone 接收 Close 导致的失败终态。
	callDone := make(chan legacyShareCallResult, 1)
	// 当前 goroutine 执行将被客户端关闭中断的调用。
	go func() {
		// result、err 保存 Close 后的调用结果与关闭错误。
		result, err := client.CreateShareLink(context.Background(), "/docs/a.zip")
		callDone <- legacyShareCallResult{result: result, err: err}
	}()
	_ = awaitSSERequest(t, fixture)
	client.Close()
	select {
	// call 保存 Close 唤醒的错误结果。
	case call := <-callDone:
		if call.err == nil {
			t.Fatal("Close 后 pending 调用必须返回错误")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close 未唤醒 pending 调用")
	}
	awaitLegacyStreamEnd(t, fixture)
}

// TestLegacySSECloseCancelsBlockedPOST 验证 Close 不只唤醒流等待者，也会取消尚未返回的 endpoint POST。
func TestLegacySSECloseCancelsBlockedPOST(t *testing.T) {
	// fixture 在完整读取 POST 后保持响应未决，制造 Close 与网络等待的并发边界。
	fixture := newLegacySSEFixture(t, "/messages", false)
	fixture.blockPOST = true
	// client 使用显式 SSE，Close 应同时关闭长连接和消息请求 Context。
	client := newLegacyTestClient(t, fixture, transportSSE)
	// callDone 接收被 Close 中断的分享调用终态。
	callDone := make(chan legacyShareCallResult, 1)
	// 当前 goroutine 在 endpoint POST 等待期间被客户端关闭打断。
	go func() {
		// result、err 保存阻塞 POST 被关闭后的空调用结果与错误。
		result, err := client.CreateShareLink(context.Background(), "/docs/a.zip")
		callDone <- legacyShareCallResult{result: result, err: err}
	}()
	_ = awaitSSERequest(t, fixture)
	client.Close()
	select {
	// call 保存 Close 传播到阻塞 POST 后的错误结果。
	case call := <-callDone:
		if call.err == nil {
			t.Fatal("Close 后阻塞 POST 必须返回错误")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close 未取消阻塞中的 endpoint POST")
	}
	select {
	case <-fixture.postDone:
	case <-time.After(2 * time.Second):
		t.Fatal("阻塞 POST 的取消未传播到假服务")
	}
	awaitLegacyStreamEnd(t, fixture)
}

// TestLegacySSEPreCanceledContextDoesNotConnect 验证已取消调用不会建立 SSE 流或发送消息。
func TestLegacySSEPreCanceledContextDoesNotConnect(t *testing.T) {
	// fixture 不应收到任何连接，否则说明调用前取消检查失效。
	fixture := newLegacySSEFixture(t, "/messages", false)
	// client 直接调用底层传输以隔离工具参数与超时包装。
	client := newLegacyTestClient(t, fixture, transportSSE)
	// callCtx 在调用前取消，cancel 立即释放该测试 Context 资源。
	callCtx, cancel := context.WithCancel(context.Background())
	cancel()
	// callErr 保存预先取消的请求错误，必须原样返回 context.Canceled。
	_, callErr := client.legacySSE.Call(callCtx, jsonRPCRequest{JSONRPC: "2.0", ID: 999, Method: "tools/call", Params: mcpCallParams{Name: "create_share", Arguments: map[string]any{}}})
	if callErr != context.Canceled {
		t.Fatalf("预先取消的调用错误异常: %v", callErr)
	}
	if fixture.connections.Load() != 0 {
		t.Fatalf("预先取消的调用建立了 %d 条 SSE 连接", fixture.connections.Load())
	}
	client.Close()
}

// TestLegacySSEReconnectsAfterStreamClose 验证断流清理完成后下一次调用建立新会话，不自动重放旧请求。
func TestLegacySSEReconnectsAfterStreamClose(t *testing.T) {
	// fixture 每条响应后关闭流，强制第二次分享使用新连接。
	fixture := newLegacySSEFixture(t, "/messages", true)
	// client 复用同一实例验证按需重连。
	client := newLegacyTestClient(t, fixture, transportSSE)
	// firstDone 接收第一次成功分享结果。
	firstDone := make(chan legacyShareCallResult, 1)
	// 当前 goroutine 执行第一条会在响应后断流的分享请求。
	go func() {
		// result、err 保存第一条分享请求的结果与错误。
		result, err := client.CreateShareLink(context.Background(), "/docs/a.zip")
		firstDone <- legacyShareCallResult{result: result, err: err}
	}()
	// firstRequest 是第一条 SSE 会话收到的 POST。
	firstRequest := awaitSSERequest(t, fixture)
	sendSSEShare(t, fixture, firstRequest.ID, "https://pan.example.invalid/s/first")
	select {
	// call 保存第一条请求成功结果。
	case call := <-firstDone:
		if call.err != nil {
			t.Fatal(call.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("第一次 SSE 分享超时")
	}
	awaitLegacyStreamEnd(t, fixture)
	// deadline 限制等待客户端读取 goroutine 完成断流清理的时间。
	deadline := time.Now().Add(2 * time.Second)
	for {
		client.legacySSE.mu.Lock()
		// disconnected 表示旧 session 已清空，可以安全发起下一次重连。
		disconnected := client.legacySSE.session == nil
		client.legacySSE.mu.Unlock()
		if disconnected {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("旧 SSE session 未及时清理")
		}
		time.Sleep(5 * time.Millisecond)
	}
	// secondDone 接收重连后的第二次分享结果。
	secondDone := make(chan legacyShareCallResult, 1)
	// 当前 goroutine 执行第二条必须走新 SSE 会话的分享请求。
	go func() {
		// result、err 保存重连后的分享结果与错误。
		result, err := client.CreateShareLink(context.Background(), "/docs/a.zip")
		secondDone <- legacyShareCallResult{result: result, err: err}
	}()
	// secondRequest 是新会话收到的独立 POST，不重用第一次请求 id。
	secondRequest := awaitSSERequest(t, fixture)
	if secondRequest.ID == firstRequest.ID {
		t.Fatal("重连后 JSON-RPC 请求 id 不应重复")
	}
	sendSSEShare(t, fixture, secondRequest.ID, "https://pan.example.invalid/s/second")
	select {
	// call 保存第二次成功结果。
	case call := <-secondDone:
		if call.err != nil || call.result.ShareURL != "https://pan.example.invalid/s/second" {
			t.Fatalf("重连后的分享失败: result=%+v err=%v", call.result, call.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("第二次 SSE 分享超时")
	}
	if fixture.connections.Load() != 2 {
		t.Fatalf("断流后应建立第二条连接: %d", fixture.connections.Load())
	}
	client.Close()
	awaitLegacyStreamEnd(t, fixture)
}

// legacyRPCCallResult 保存直接传输调用的响应，用于乱序事件 id 匹配断言。
type legacyRPCCallResult struct {
	// response 是 pending 通道实际收到的 JSON-RPC 响应。
	response jsonRPCResponse
	// err 是传输调用失败原因。
	err error
}

// TestLegacySSEResponsesMatchRequestID 并发发送两个请求后逆序回传，验证响应不会按到达顺序错配。
func TestLegacySSEResponsesMatchRequestID(t *testing.T) {
	// fixture 保持一条流并允许测试逆序写入两个响应。
	fixture := newLegacySSEFixture(t, "/messages", false)
	// client 直接暴露底层 legacySSE.Call 以固定两个请求 id。
	client := newLegacyTestClient(t, fixture, transportSSE)
	// callDone 收集两次并发调用的响应。
	callDone := make(chan legacyRPCCallResult, 2)
	// requestID 是当前并发调用固定使用的 JSON-RPC 序号。
	for _, requestID := range []int64{101, 102} {
		// 每个 goroutine 调用独立 id，Params 使用空工具参数仅验证传输匹配。
		go func(id int64) {
			// response、err 保存当前 id 的传输调用结果。
			response, err := client.legacySSE.Call(context.Background(), jsonRPCRequest{
				JSONRPC: "2.0",
				ID:      id,
				Method:  "tools/call",
				Params:  mcpCallParams{Name: "create_share", Arguments: map[string]any{}},
			})
			callDone <- legacyRPCCallResult{response: response, err: err}
		}(requestID)
	}
	// firstRequest、secondRequest 按 POST 到达顺序读取，后续故意逆序回传；secondRequest 是第二个独立请求的信封。
	firstRequest := awaitSSERequest(t, fixture)
	// secondRequest 是第二个独立 POST 的请求信封，用于逆序回传响应。
	secondRequest := awaitSSERequest(t, fixture)
	sendSSEResponse(t, fixture, secondRequest.ID, `{"marker":"second"}`)
	sendSSEResponse(t, fixture, firstRequest.ID, `{"marker":"first"}`)
	// expectedMarkers 以请求 id 为键记录每个调用必须收到的 result 标记。
	expectedMarkers := map[int64]string{firstRequest.ID: "first", secondRequest.ID: "second"}
	// received 表示已收集的并发调用数量。
	for received := 0; received < 2; received++ {
		select {
		// call 保存任一已完成调用的响应。
		case call := <-callDone:
			if call.err != nil {
				t.Fatal(call.err)
			}
			// responseID、ok 保存响应 id 的数字转换结果与匹配标记。
			responseID, ok := legacyResponseID(call.response.ID)
			if !ok || !strings.Contains(string(call.response.Result), expectedMarkers[responseID]) {
				t.Fatalf("响应按 id 匹配错误: id=%d result=%s", responseID, call.response.Result)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("等待乱序 SSE 响应超时")
		}
	}
	client.Close()
	awaitLegacyStreamEnd(t, fixture)
}
