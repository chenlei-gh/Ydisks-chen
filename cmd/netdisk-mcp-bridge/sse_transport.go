package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// errLegacySSEClosed 表示客户端已主动关闭，后续调用不得再建立长连接或注册 pending 请求。
var errLegacySSEClosed = errors.New("老式 SSE MCP 客户端已关闭")

// legacySSEAttempt 表示一次由所有等待者共享的 SSE 建连尝试。
type legacySSEAttempt struct {
	// done 在收到合法同源 endpoint 或建连失败后关闭，关闭者仅为 runAttempt 所在 goroutine。
	done chan struct{}
	// err 保存建连失败原因，写入先于 done 关闭，等待方在 done 关闭后读取。
	err error
}

// legacySSESession 保存一条已收到 endpoint 事件且可接受 POST 的 SSE 会话。
type legacySSESession struct {
	// endpoint 是基于原始 sseURL 解析并通过同源校验的消息 POST 地址，会话期间不可变。
	endpoint *url.URL
}

// legacySSEReply 是读取 goroutine 投递给单个 pending 调用的响应或断流错误。
type legacySSEReply struct {
	// response 保存按请求 id 匹配到的 JSON-RPC 响应。
	response jsonRPCResponse
	// err 表示连接在响应到达前断开或客户端关闭，此时 response 无效。
	err error
}

// legacySSETransport 实现百度官方老式 SSE MCP：长连接接收事件，独立 POST 发送 JSON-RPC 请求。
type legacySSETransport struct {
	// cfg 保存 sseURL、认证头与建连超时配置。
	cfg Config
	// authToken 是仅限 GET/POST 出站请求头使用的明文上游令牌，禁止写入日志或响应。
	authToken string
	// postClient 发送 endpoint 消息请求并禁止跨源重定向，单次调用由请求 Context 限时。
	postClient *http.Client
	// streamClient 建立无整体超时的长连接，但响应头与 endpoint 等待阶段有独立建连预算。
	streamClient *http.Client
	// lifecycleCtx 由传输实例持有，Close 取消后会终止全部流请求与建连等待。
	lifecycleCtx context.Context
	// cancel 是 lifecycleCtx 的唯一取消函数，由 Close 幂等调用。
	cancel context.CancelFunc

	// mu 保护 session、attempt、pending 与 closed；锁内不执行网络 I/O 或等待 goroutine。
	mu sync.Mutex
	// session 是当前可接收 POST 的会话，断流后先置 nil，下一次调用再触发重连。
	session *legacySSESession
	// attempt 合并并发首次调用的建连过程，避免创建多条 SSE 长连接。
	attempt *legacySSEAttempt
	// pending 保存 JSON-RPC 数字 id 到一次性响应通道的映射，通道容量均为 1。
	pending map[int64]chan legacySSEReply
	// closed 在 Close 开始后置 true，确保不会在 Wait 期间新增 goroutine。
	closed bool
	// closeOnce 保证取消、pending 清理与 goroutine 等待只执行一次。
	closeOnce sync.Once
	// wg 等待建连/读取 goroutine 退出；Add 在 mu 内完成，Close 先置 closed 再 Wait。
	wg sync.WaitGroup
}

// newLegacySSETransport 创建按需连接的老式 SSE 传输；baseClient 提供连接池与 TLS 配置，生命周期由 Close 管理。
func newLegacySSETransport(cfg Config, authToken string, baseClient *http.Client) *legacySSETransport {
	// lifecycleCtx 是所有 SSE 流的根上下文，与单个工具调用 Context 解耦，避免首个调用结束后误断共享流。
	lifecycleCtx, cancel := context.WithCancel(context.Background())
	// streamClient 复用 baseClient 的传输配置但取消整体 Timeout，防止长连接在固定时长后被强制中断。
	streamClient := cloneLegacyHTTPClient(baseClient)
	streamClient.Timeout = 0
	if baseClient.Transport == nil {
		// defaultTransport 克隆默认连接池并设置响应头超时，避免建连阶段无限等待。
		defaultTransport := http.DefaultTransport.(*http.Transport).Clone()
		defaultTransport.ResponseHeaderTimeout = cfg.requestTimeout()
		streamClient.Transport = defaultTransport
		// baseTransport、ok 保存可克隆的原 HTTP 传输与类型匹配结果；transportClone 是独立连接池副本，避免修改调用方 Transport。
	} else if baseTransport, ok := baseClient.Transport.(*http.Transport); ok {
		// transportClone 是独立的连接池副本，设置响应头超时不会改变调用方传入的 Transport。
		transportClone := baseTransport.Clone()
		transportClone.ResponseHeaderTimeout = cfg.requestTimeout()
		streamClient.Transport = transportClone
	}
	return &legacySSETransport{
		cfg:          cfg,
		authToken:    authToken,
		postClient:   cloneLegacyHTTPClient(baseClient),
		streamClient: streamClient,
		lifecycleCtx: lifecycleCtx,
		cancel:       cancel,
		pending:      make(map[int64]chan legacySSEReply),
	}
}

// cloneLegacyHTTPClient 克隆 base 并拒绝重定向，防止自定义认证头被转发到重定向后的其他源。
func cloneLegacyHTTPClient(base *http.Client) *http.Client {
	// cloned 是独立的客户端浅拷贝，Jar 与 Transport 仍按 http.Client 并发约定共享。
	cloned := *base
	// 该回调忽略候选重定向请求与历史请求，直接返回最后一个 3xx 响应供状态码校验拒绝。
	cloned.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &cloned
}

// ensureSession 返回当前会话，或合并等待一次建连；ctx 只取消当前等待者，不取消其他调用共享的连接。
func (t *legacySSETransport) ensureSession(ctx context.Context) (*legacySSESession, error) {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil, errLegacySSEClosed
	}
	if t.session != nil {
		// session 是当前已就绪会话的不可变快照，解锁后可安全读取 endpoint。
		session := t.session
		t.mu.Unlock()
		return session, nil
	}
	// attempt 保存正在进行的共享建连尝试；为空时由当前调用登记一次新尝试。
	attempt := t.attempt
	if attempt == nil {
		attempt = &legacySSEAttempt{done: make(chan struct{})}
		t.attempt = attempt
		t.wg.Add(1)
		// runAttempt 由传输实例拥有，建连预算和 lifecycleCtx 保证退出，Close 通过 wg 回收。
		go t.runAttempt(attempt)
	}
	t.mu.Unlock()

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-t.lifecycleCtx.Done():
		return nil, errLegacySSEClosed
	case <-attempt.done:
	}
	t.mu.Lock()
	// session、attemptErr 分别保存建连完成后的当前会话与失败原因。
	session, attemptErr := t.session, attempt.err
	t.mu.Unlock()
	if attemptErr != nil {
		return nil, attemptErr
	}
	if session == nil {
		return nil, errors.New("SSE 建连完成但会话已断开")
	}
	return session, nil
}

// runAttempt 执行一次有界建连并持续读取 SSE；goroutine 由传输实例启动，退出前唤醒等待者并清理断流 pending。
func (t *legacySSETransport) runAttempt(attempt *legacySSEAttempt) {
	defer t.wg.Done()
	// streamCtx 同时受 lifecycleCtx 与建连计时器控制，endpoint 到达后停止计时器但保留长连接。
	streamCtx, streamCancel := context.WithCancel(t.lifecycleCtx)
	defer streamCancel()
	// endpointTimer 在响应头或 endpoint 事件迟迟不到时取消流请求，避免建连 goroutine 永久挂起。
	endpointTimer := time.AfterFunc(t.cfg.requestTimeout(), streamCancel)
	defer endpointTimer.Stop()
	// resp、openErr 保存 SSE GET 的响应与建连错误。
	resp, openErr := t.openStream(streamCtx)
	if openErr != nil {
		t.finishAttempt(attempt, openErr)
		return
	}
	defer resp.Body.Close()
	// session、readErr 保存已发布会话及流读取终态；session 为 nil 表示未收到合法 endpoint。
	session, readErr := t.consumeStream(resp.Body, attempt, endpointTimer)
	if readErr == nil {
		readErr = errors.New("SSE 流已断开")
	}
	t.finishAttempt(attempt, readErr)
	if session != nil {
		t.disconnectSession(session, readErr)
	}
}

// openStream 通过 ctx 发起带认证的 SSE GET，校验 2xx 与 text/event-stream 后返回由调用方关闭的响应。
func (t *legacySSETransport) openStream(ctx context.Context) (*http.Response, error) {
	// req 是建立长连接的 GET 请求，使用原始 sseURL 而不携带 endpoint 参数。
	req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, t.cfg.MCPURL, nil)
	if reqErr != nil {
		return nil, fmt.Errorf("构造 SSE 建连请求失败: %w", reqErr)
	}
	req.Header.Set("Accept", "text/event-stream")
	applyMCPAuth(req, t.cfg, t.authToken)
	// resp、doErr 保存上游 SSE 响应与网络错误。
	resp, doErr := t.streamClient.Do(req)
	if doErr != nil {
		return nil, fmt.Errorf("建立 SSE 长连接失败: %w", doErr)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		resp.Body.Close()
		return nil, fmt.Errorf("SSE 建连返回异常状态码: %d", resp.StatusCode)
	}
	// contentType 是忽略大小写后检查的响应媒体类型，允许 charset 等附加参数。
	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	if !strings.Contains(contentType, "text/event-stream") {
		resp.Body.Close()
		return nil, errors.New("SSE 建连响应 Content-Type 不是 text/event-stream")
	}
	return resp, nil
}

// consumeStream 逐行读取 body，收到同源 endpoint 后发布会话并停止 endpointTimer，message 事件按 id 分发给 pending。
func (t *legacySSETransport) consumeStream(body io.Reader, attempt *legacySSEAttempt, endpointTimer *time.Timer) (*legacySSESession, error) {
	// scanner 限制单行事件字段最大 1 MiB，避免异常服务耗尽内存。
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 16*1024), int(maxMCPResponseBytes))
	// eventName 保存当前事件类型，空值按 SSE 规范视为 message。
	var eventName string
	// dataLines 保存同一事件的全部 data 行，空行时分发并清空。
	var dataLines []string
	// session 保存本次连接已发布的会话，重复 endpoint 事件不会替换消息地址。
	var session *legacySSESession
	for scanner.Scan() {
		// line 是去除可选回车后的单行 SSE 字段。
		line := strings.TrimRight(scanner.Text(), "\r")
		if line == "" {
			// nextSession、eventErr 保存事件处理后的会话状态和协议错误。
			nextSession, eventErr := t.handleEvent(eventName, dataLines, session, attempt, endpointTimer)
			if eventErr != nil {
				return session, eventErr
			}
			session = nextSession
			eventName = ""
			dataLines = dataLines[:0]
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		if strings.HasPrefix(line, "event:") {
			eventName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			continue
		}
		if strings.HasPrefix(line, "data:") {
			dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			// joinedSize 估算当前事件数据大小，多行 data 同样受单事件上限约束。
			joinedSize := 0
			// dataLine 是当前累计大小检查所遍历的 data 行。
			for _, dataLine := range dataLines {
				joinedSize += len(dataLine) + 1
			}
			if joinedSize > int(maxMCPResponseBytes) {
				return session, errors.New("SSE 单事件数据超过大小上限")
			}
		}
	}
	// scanErr 保存流读取或 Scanner 超限错误。
	if scanErr := scanner.Err(); scanErr != nil {
		return session, fmt.Errorf("读取 SSE 流失败: %w", scanErr)
	}
	if session == nil {
		return nil, errors.New("SSE 流在收到 endpoint 事件前关闭")
	}
	return session, errors.New("SSE 流已断开")
}

// handleEvent 处理一个完整 SSE 事件，返回当前有效会话；endpoint 解析失败或客户端关闭会终止本次连接。
func (t *legacySSETransport) handleEvent(eventName string, dataLines []string, current *legacySSESession, attempt *legacySSEAttempt, endpointTimer *time.Timer) (*legacySSESession, error) {
	if len(dataLines) == 0 {
		return current, nil
	}
	// data 是按 SSE 规范用换行拼接的事件负载。
	data := strings.TrimSpace(strings.Join(dataLines, "\n"))
	if data == "" {
		return current, nil
	}
	if eventName == "" {
		eventName = "message"
	}
	switch eventName {
	case "endpoint":
		if current != nil {
			return current, nil
		}
		// endpoint、resolveErr 保存相对地址解析、同源校验后的 POST 地址与错误。
		endpoint, resolveErr := resolveLegacyEndpoint(t.cfg.MCPURL, data)
		if resolveErr != nil {
			return current, resolveErr
		}
		// nextSession 是即将对所有并发调用可见的新会话。
		nextSession := &legacySSESession{endpoint: endpoint}
		if !t.publishSession(attempt, nextSession) {
			return current, errLegacySSEClosed
		}
		// 建连已经成功，停止只用于 endpoint 等待的计时器，不得让原超时中断后续长连接。
		endpointTimer.Stop()
		return nextSession, nil
	case "message":
		if current != nil {
			t.dispatchMessage([]byte(data))
		}
	}
	return current, nil
}

// publishSession 把 endpoint 就绪会话原子发布给等待者并关闭 attempt.done；返回 false 表示传输已关闭或尝试已失效。
func (t *legacySSETransport) publishSession(attempt *legacySSEAttempt, session *legacySSESession) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.attempt != attempt {
		return false
	}
	t.session = session
	t.attempt = nil
	attempt.err = nil
	close(attempt.done)
	return true
}

// finishAttempt 在 endpoint 尚未发布时结束建连并传播 err；若 publishSession 已完成则不做任何操作。
func (t *legacySSETransport) finishAttempt(attempt *legacySSEAttempt, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.attempt != attempt {
		return
	}
	if err == nil {
		err = errors.New("SSE 建连未获得 endpoint")
	}
	attempt.err = err
	t.attempt = nil
	close(attempt.done)
}

// resolveLegacyEndpoint 基于原始 sseURL 解析 endpoint 相对地址，并拒绝跨源、用户信息或非 HTTP(S) 目标以防 SSRF。
func resolveLegacyEndpoint(sseURL string, endpointData string) (*url.URL, error) {
	// base、baseErr 保存原始 SSE 地址及其解析错误。
	base, baseErr := url.Parse(sseURL)
	if baseErr != nil {
		return nil, fmt.Errorf("解析 SSE 基础地址失败: %w", baseErr)
	}
	// reference、referenceErr 保存 endpoint 事件中的相对或绝对地址及解析错误。
	reference, referenceErr := url.Parse(strings.TrimSpace(endpointData))
	if referenceErr != nil {
		return nil, fmt.Errorf("解析 SSE endpoint 地址失败: %w", referenceErr)
	}
	// resolved 是按 RFC URL 规则得到的最终消息 POST 地址。
	resolved := base.ResolveReference(reference)
	if resolved.User != nil || (resolved.Scheme != "http" && resolved.Scheme != "https") || resolved.Host == "" {
		return nil, errors.New("SSE endpoint 必须使用不含用户信息的 HTTP/HTTPS 地址")
	}
	if !sameURLOrigin(base, resolved) {
		return nil, errors.New("SSE endpoint 跨源，已按 SSRF 防护规则拒绝")
	}
	return resolved, nil
}

// sameURLOrigin 比较 scheme、主机名与有效端口；省略的 80/443 默认端口与显式写法视为同源。
func sameURLOrigin(first *url.URL, second *url.URL) bool {
	return strings.EqualFold(first.Scheme, second.Scheme) &&
		strings.EqualFold(first.Hostname(), second.Hostname()) &&
		canonicalURLPort(first) == canonicalURLPort(second)
}

// canonicalURLPort 返回地址的显式端口或协议默认端口，用于同源比较而不修改请求地址。
func canonicalURLPort(value *url.URL) string {
	// port 保存地址显式携带的端口，存在时不使用协议默认值。
	if port := value.Port(); port != "" {
		return port
	}
	if strings.EqualFold(value.Scheme, "https") {
		return "443"
	}
	if strings.EqualFold(value.Scheme, "http") {
		return "80"
	}
	return ""
}

// Call 注册 request.ID 的 pending 通道，POST 到当前会话 endpoint，并从共享 SSE 流等待匹配响应；ctx 取消后移除 pending。
func (t *legacySSETransport) Call(ctx context.Context, request jsonRPCRequest) (jsonRPCResponse, error) {
	// ctxErr 表示调用开始前已经结束的 Context，此时不得启动建连或登记后台状态。
	if ctxErr := ctx.Err(); ctxErr != nil {
		return jsonRPCResponse{}, ctxErr
	}
	// bodyBytes 保存 POST 的 JSON-RPC 请求体，先编码可避免在无效负载上建立连接。
	bodyBytes, marshalErr := json.Marshal(request)
	if marshalErr != nil {
		return jsonRPCResponse{}, fmt.Errorf("编码 MCP 请求失败: %w", marshalErr)
	}
	// session、sessionErr 保存可 POST 的当前会话与建连错误。
	session, sessionErr := t.ensureSession(ctx)
	if sessionErr != nil {
		return jsonRPCResponse{}, sessionErr
	}
	// replyCh 是容量为 1 的一次性响应通道，读取 goroutine 发送后不再使用该通道。
	replyCh := make(chan legacySSEReply, 1)
	t.mu.Lock()
	if t.closed || t.session != session {
		t.mu.Unlock()
		return jsonRPCResponse{}, errors.New("SSE 会话在注册请求前已断开")
	}
	// exists 表示相同 id 已在等待响应，拒绝重复注册以避免响应错配。
	if _, exists := t.pending[request.ID]; exists {
		t.mu.Unlock()
		return jsonRPCResponse{}, fmt.Errorf("SSE pending 请求 id 重复: %d", request.ID)
	}
	t.pending[request.ID] = replyCh
	t.mu.Unlock()
	// 该清理回调只删除仍属于当前调用的 pending 项，避免取消与响应竞争时误删新请求。
	defer func() {
		t.mu.Lock()
		// current、exists 保存该 id 当前登记的等待通道与存在标记，仅允许删除本调用自己的通道。
		if current, exists := t.pending[request.ID]; exists && current == replyCh {
			delete(t.pending, request.ID)
		}
		t.mu.Unlock()
	}()

	// postCtx 同时继承调用方取消与传输关闭信号，postCancel 在调用结束时释放 AfterFunc 关联资源。
	postCtx, postCancel := context.WithCancel(ctx)
	// stopCloseCancel 解绑 lifecycleCtx 的关闭回调；Close 发生时回调会取消仍在网络等待中的 POST。
	stopCloseCancel := context.AfterFunc(t.lifecycleCtx, postCancel)
	defer func() {
		stopCloseCancel()
		postCancel()
	}()
	// postErr 表示 JSON-RPC 请求未能成功交付给 endpoint，此时不会继续等待流响应。
	if postErr := t.postMessage(postCtx, session.endpoint, bodyBytes); postErr != nil {
		return jsonRPCResponse{}, postErr
	}
	select {
	case <-ctx.Done():
		return jsonRPCResponse{}, ctx.Err()
	case <-t.lifecycleCtx.Done():
		return jsonRPCResponse{}, errLegacySSEClosed
	// reply 保存读取 goroutine 按 request.ID 投递的唯一结果。
	case reply := <-replyCh:
		if reply.err != nil {
			return jsonRPCResponse{}, reply.err
		}
		return reply.response, nil
	}
}

// postMessage 向同源 endpoint 发送 JSON-RPC 请求；任意 2xx 均表示已接收，工具响应只从 SSE 流读取。
func (t *legacySSETransport) postMessage(ctx context.Context, endpoint *url.URL, body []byte) error {
	// req 是带调用方取消语义的独立消息 POST 请求。
	req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(body))
	if reqErr != nil {
		return fmt.Errorf("构造 SSE 消息 POST 请求失败: %w", reqErr)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	applyMCPAuth(req, t.cfg, t.authToken)
	// resp、doErr 保存 endpoint 接收结果与网络错误。
	resp, doErr := t.postClient.Do(req)
	if doErr != nil {
		return fmt.Errorf("发送 SSE 消息 POST 失败: %w", doErr)
	}
	defer resp.Body.Close()
	// 仅少量排空响应以复用连接，endpoint 的正文不是 JSON-RPC 工具响应。
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("SSE 消息 POST 返回异常状态码: %d", resp.StatusCode)
	}
	return nil
}

// dispatchMessage 解码一条 message 数据，按数字或字符串形式的 id 找到 pending 并投递响应；未知 id 与通知直接忽略。
func (t *legacySSETransport) dispatchMessage(data []byte) {
	// response 保存从事件 data 解码的 JSON-RPC 响应信封。
	var response jsonRPCResponse
	// decodeErr 保存非 JSON 事件的解析错误，心跳或无关事件不会中断长连接。
	if decodeErr := json.Unmarshal(data, &response); decodeErr != nil {
		return
	}
	// requestID、ok 保存归一化后的数字响应 id 与匹配可用性。
	requestID, ok := legacyResponseID(response.ID)
	if !ok {
		return
	}
	t.mu.Lock()
	// replyCh、exists 保存该 id 对应的一次性等待通道及存在标记。
	replyCh, exists := t.pending[requestID]
	if exists {
		delete(t.pending, requestID)
	}
	t.mu.Unlock()
	if exists {
		replyCh <- legacySSEReply{response: response}
	}
}

// legacyResponseID 把 JSON-RPC 数字或十进制字符串 id 归一化为 pending 使用的 int64，其他类型返回 false。
func legacyResponseID(raw json.RawMessage) (int64, bool) {
	// numericID 保存直接按 JSON 整数解码的响应 id。
	var numericID int64
	if len(raw) > 0 && json.Unmarshal(raw, &numericID) == nil {
		return numericID, true
	}
	// textID 保存兼容服务端使用字符串包装的十进制响应 id。
	var textID string
	if len(raw) > 0 && json.Unmarshal(raw, &textID) == nil {
		// parsedID、parseErr 保存字符串 id 的十进制转换结果与错误。
		parsedID, parseErr := strconv.ParseInt(textID, 10, 64)
		if parseErr == nil {
			return parsedID, true
		}
	}
	return 0, false
}

// disconnectSession 仅清理仍为 current 的会话，并以 err 终止全部尚未收到响应的 pending 请求，禁止自动重放 POST。
func (t *legacySSETransport) disconnectSession(current *legacySSESession, err error) {
	t.mu.Lock()
	if t.session == current {
		t.session = nil
	}
	// pending 保存待终止请求快照，清空映射后解锁再发送，避免持锁执行回调。
	pending := t.pending
	t.pending = make(map[int64]chan legacySSEReply)
	t.mu.Unlock()
	// replyCh 是当前被断流中断的等待通道，发送错误后由调用方自行决定是否重试。
	for _, replyCh := range pending {
		replyCh <- legacySSEReply{err: err}
	}
}

// Close 幂等取消长连接、唤醒 pending 并等待读取 goroutine 退出，返回后不会再有该传输拥有的后台任务。
func (t *legacySSETransport) Close() {
	// closeOnce 内的回调只执行一次，先标记 closed 再取消根上下文，确保 Wait 与 Add 不会竞争。
	t.closeOnce.Do(func() {
		t.mu.Lock()
		t.closed = true
		t.mu.Unlock()
		t.cancel()
		t.failPending(errLegacySSEClosed)
		t.wg.Wait()
	})
}

// failPending 清空并终止当前全部等待者；发送在锁外进行，容量为 1 的通道保证读取 goroutine 不会阻塞。
func (t *legacySSETransport) failPending(err error) {
	t.mu.Lock()
	// pending 保存本次需要终止的等待者快照。
	pending := t.pending
	t.pending = make(map[int64]chan legacySSEReply)
	t.mu.Unlock()
	// replyCh 是当前因客户端关闭而终止的响应通道。
	for _, replyCh := range pending {
		replyCh <- legacySSEReply{err: err}
	}
}
