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
	"strings"
	"sync"
	"sync/atomic"
)

// maxMCPResponseBytes 限制单次上游 MCP 响应体及单个 SSE 事件的读取上限，防止异常响应耗尽内存。
const maxMCPResponseBytes int64 = 1024 * 1024

// shareResult 保存一次成功调用 MCP 创建分享链后的结构化结果。
type shareResult struct {
	// Content 是直接发送给买家的完整发货文本。
	Content string `json:"content"`
	// ShareURL 是提取到的分享链接地址；纯文本透传时可能为空。
	ShareURL string `json:"share_url,omitempty"`
	// ExtractCode 是提取到的提取码；无提取码或纯文本透传时可能为空。
	ExtractCode string `json:"extract_code,omitempty"`
}

// mcpClient 封装通过 JSON-RPC 2.0 调用上游 MCP tools/call 的客户端，并持有可选的 SSE 长连接与 fsid 缓存。
type mcpClient struct {
	// cfg 保存上游地址、传输模式、工具名、参数映射与字段提取规则。
	cfg Config
	// authToken 保存启动时从环境变量读取的上游明文认证令牌，仅限出站请求头使用，禁止日志与 JSON 序列化。
	authToken string
	// httpClient 是 Streamable HTTP 与老式 SSE POST 共用的出站客户端，单次调用由 Context 限时。
	httpClient *http.Client
	// legacySSE 在 auto 检测到 /sse 或 transport=sse 时持有长连接，Close 必须最终释放它。
	legacySSE *legacySSETransport
	// nextID 为每次 JSON-RPC 调用生成递增请求序号，供 SSE 流按 id 匹配响应。
	nextID atomic.Int64
	// fsidMu 只保护 fsidCache 与 fsidOrder，外部 MCP 调用期间不得持锁。
	fsidMu sync.Mutex
	// fsidCache 保存规范化网盘路径到数字 fsid 的内存映射，进程重启后自动重建。
	fsidCache map[string]string
	// fsidOrder 按首次写入顺序记录缓存键，达到容量上限时淘汰最旧条目。
	fsidOrder []string
}

// newMCPClient 使用 cfg、环境变量令牌和可选 HTTP 客户端创建 MCP 客户端；httpClient 为 nil 时使用带超时的默认客户端。
func newMCPClient(cfg Config, authToken string, httpClient *http.Client) *mcpClient {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: cfg.requestTimeout()}
	}
	// client 初始化原子序号与有界 fsid 缓存，长连接按需建立而不在构造阶段阻塞启动。
	client := &mcpClient{
		cfg:        cfg,
		authToken:  authToken,
		httpClient: httpClient,
		fsidCache:  make(map[string]string),
	}
	if cfg.useLegacySSE() {
		client.legacySSE = newLegacySSETransport(cfg, authToken, httpClient)
	}
	return client
}

// Close 释放老式 SSE 连接、唤醒 pending 调用并等待读取 goroutine 退出；Streamable HTTP 模式无需额外操作，可重复调用。
func (c *mcpClient) Close() {
	if c.legacySSE != nil {
		c.legacySSE.Close()
	}
}

// jsonRPCRequest 是标准 MCP JSON-RPC 2.0 请求信封。
type jsonRPCRequest struct {
	// JSONRPC 固定为 "2.0"。
	JSONRPC string `json:"jsonrpc"`
	// ID 是用于匹配请求与响应的唯一序号。
	ID int64 `json:"id"`
	// Method 是目标 MCP 方法名，这里固定为 tools/call。
	Method string `json:"method"`
	// Params 是 tools/call 的工具名与参数对象。
	Params mcpCallParams `json:"params"`
}

// mcpCallParams 是 MCP tools/call 方法的参数体。
type mcpCallParams struct {
	// Name 是目标 MCP 工具名称。
	Name string `json:"name"`
	// Arguments 是传递给工具的参数键值映射。
	Arguments map[string]any `json:"arguments"`
}

// jsonRPCResponse 是 MCP 服务端返回的 JSON-RPC 2.0 响应信封。
type jsonRPCResponse struct {
	// ID 保留数字或字符串形式的响应 id，供老式 SSE 与 pending 请求精确匹配。
	ID json.RawMessage `json:"id"`
	// Result 保存工具调用成功时的返回负载。
	Result json.RawMessage `json:"result"`
	// Error 保存 JSON-RPC 协议层错误对象。
	Error *jsonRPCError `json:"error"`
}

// jsonRPCError 描述 MCP JSON-RPC 协议层错误详情。
type jsonRPCError struct {
	// Code 是协议错误码。
	Code int `json:"code"`
	// Message 是上游错误说明；/probe 不回显该字段，避免潜在敏感信息外泄。
	Message string `json:"message"`
}

// mcpToolResult 描述 MCP tools/call 返回的结果结构。
type mcpToolResult struct {
	// Content 是 MCP 工具返回的文本或内容片段列表。
	Content []mcpContentPart `json:"content"`
	// StructuredContent 是可选的结构化返回对象，数字使用 json.Number 避免 fsid 精度损失。
	StructuredContent map[string]any `json:"structuredContent"`
	// IsError 表示工具执行失败。
	IsError bool `json:"isError"`
}

// mcpContentPart 描述 MCP 工具返回内容数组中的单个片段。
type mcpContentPart struct {
	// Type 是片段类型（例如 text）。
	Type string `json:"type"`
	// Text 是文本片段内容。
	Text string `json:"text"`
}

// CreateShareLink 保留原调用签名，以全局默认分享参数为 remotePath 指向的白名单文件创建分享链接。
func (c *mcpClient) CreateShareLink(ctx context.Context, remotePath string) (shareResult, error) {
	return c.CreateShareLinkWithOptions(ctx, remotePath, ItemShareOverride{})
}

// CreateShareLinkWithOptions 按条目覆盖参数创建分享链接；ctx 控制每次上游调用，错误表示未获得可确认的成功结果。
func (c *mcpClient) CreateShareLinkWithOptions(ctx context.Context, remotePath string, override ItemShareOverride) (shareResult, error) {
	// args、effectivePWD 保存最终工具参数和本次实际提取码，供响应缺少 pwd 字段时补全发货文本。
	args, effectivePWD, argsErr := c.buildShareArguments(ctx, remotePath, override)
	if argsErr != nil {
		return shareResult{}, argsErr
	}
	// toolResp 保存分享工具的协议层与内容层已校验结果。
	toolResp, callErr := c.callTool(ctx, c.cfg.MCPTool, args)
	if callErr != nil {
		return shareResult{}, callErr
	}
	// result、parseErr 保存从结构化对象或 JSON 文本提取的分享结果与解析错误。
	result, parseErr := c.parseShareResult(toolResp)
	if parseErr != nil {
		return shareResult{}, parseErr
	}
	if result.ShareURL != "" && result.ExtractCode == "" && effectivePWD != "" {
		result.ExtractCode = effectivePWD
		result.Content += "\n提取码：" + effectivePWD
	}
	return result, nil
}

// callTool 为 name 工具生成唯一 JSON-RPC id，经当前传输发送 arguments，并把响应解码为已检查错误的工具结果。
func (c *mcpClient) callTool(ctx context.Context, name string, arguments map[string]any) (mcpToolResult, error) {
	// callCtx 限定单次工具调用的建连、POST 与响应等待总预算，cancel 在返回时释放计时器。
	callCtx, cancel := context.WithTimeout(ctx, c.cfg.requestTimeout())
	defer cancel()
	// reqPayload 是待发送的 JSON-RPC 2.0 请求结构体。
	reqPayload := jsonRPCRequest{
		JSONRPC: "2.0",
		ID:      c.nextID.Add(1),
		Method:  "tools/call",
		Params:  mcpCallParams{Name: name, Arguments: arguments},
	}
	// rpcResp 保存当前传输返回的 JSON-RPC 响应信封。
	var rpcResp jsonRPCResponse
	// rpcErr 保存建连、请求发送、响应读取或协议解析产生的错误。
	var rpcErr error
	if c.legacySSE != nil {
		rpcResp, rpcErr = c.legacySSE.Call(callCtx, reqPayload)
	} else {
		rpcResp, rpcErr = c.callStreamableHTTP(callCtx, reqPayload)
	}
	if rpcErr != nil {
		return mcpToolResult{}, rpcErr
	}
	if rpcResp.Error != nil {
		return mcpToolResult{}, fmt.Errorf("MCP 协议错误(%d): %s", rpcResp.Error.Code, strings.TrimSpace(rpcResp.Error.Message))
	}
	if len(rpcResp.Result) == 0 {
		return mcpToolResult{}, errors.New("MCP 响应缺少 result 字段")
	}
	// toolResp 保存 MCP tools/call 结果对象。
	var toolResp mcpToolResult
	// decodeErr 保存 result 解码错误，UseNumber 确保大整数 fsid 不经过 float64。
	if decodeErr := decodeJSONWithNumbers(rpcResp.Result, &toolResp); decodeErr != nil {
		return mcpToolResult{}, fmt.Errorf("解析 MCP result 字段失败: %w", decodeErr)
	}
	if toolResp.IsError {
		// errText 保存工具返回的可读错误摘要。
		errText := collectMCPText(toolResp.Content)
		if errText == "" {
			errText = "未知工具错误"
		}
		return mcpToolResult{}, fmt.Errorf("MCP 工具执行失败: %s", errText)
	}
	return toolResp, nil
}

// callStreamableHTTP 通过原有 Streamable HTTP 端点发送单个请求，并兼容 application/json 与一次性 text/event-stream 响应。
func (c *mcpClient) callStreamableHTTP(ctx context.Context, reqPayload jsonRPCRequest) (jsonRPCResponse, error) {
	// bodyBytes 是序列化后的 JSON 请求字节。
	bodyBytes, marshalErr := json.Marshal(reqPayload)
	if marshalErr != nil {
		return jsonRPCResponse{}, fmt.Errorf("编码 MCP 请求失败: %w", marshalErr)
	}
	// httpReq 是发往上游 MCP 端点的 HTTP POST 请求。
	httpReq, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.MCPURL, bytes.NewReader(bodyBytes))
	if reqErr != nil {
		return jsonRPCResponse{}, fmt.Errorf("构造 MCP HTTP 请求失败: %w", reqErr)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json, text/event-stream")
	applyMCPAuth(httpReq, c.cfg, c.authToken)
	// resp 是上游 MCP 服务返回的 HTTP 响应。
	resp, doErr := c.httpClient.Do(httpReq)
	if doErr != nil {
		return jsonRPCResponse{}, fmt.Errorf("请求上游 MCP 服务失败: %w", doErr)
	}
	defer resp.Body.Close()
	// rawBody 是按上限读取后的上游响应体字节。
	rawBody, readErr := io.ReadAll(io.LimitReader(resp.Body, maxMCPResponseBytes+1))
	if readErr != nil {
		return jsonRPCResponse{}, fmt.Errorf("读取上游 MCP 响应失败: %w", readErr)
	}
	if int64(len(rawBody)) > maxMCPResponseBytes {
		return jsonRPCResponse{}, errors.New("上游 MCP 响应超过大小上限")
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return jsonRPCResponse{}, fmt.Errorf("上游 MCP 返回异常状态码: %d", resp.StatusCode)
	}
	// rpcBytes 保存从纯 JSON 或 SSE 流中提取出的 JSON-RPC 负载。
	rpcBytes, extractErr := extractJSONRPCPayload(resp.Header.Get("Content-Type"), rawBody)
	if extractErr != nil {
		return jsonRPCResponse{}, extractErr
	}
	// rpcResp 保存解析后的 JSON-RPC 响应信封。
	var rpcResp jsonRPCResponse
	// unmarshalErr 保存 JSON-RPC 响应信封反序列化错误。
	if unmarshalErr := json.Unmarshal(rpcBytes, &rpcResp); unmarshalErr != nil {
		return jsonRPCResponse{}, fmt.Errorf("解析 MCP JSON-RPC 响应失败: %w", unmarshalErr)
	}
	return rpcResp, nil
}

// applyMCPAuth 把配置的认证前缀与明文令牌写入单个出站请求；令牌不进入日志、错误摘要或桥接响应。
func applyMCPAuth(req *http.Request, cfg Config, authToken string) {
	if authToken == "" {
		return
	}
	// prefix 是配置的认证前缀文本，允许为空串以传递裸令牌。
	prefix := ""
	if cfg.MCPAuthPrefix != nil {
		prefix = *cfg.MCPAuthPrefix
	}
	req.Header.Set(cfg.MCPAuthHeader, prefix+authToken)
}

// decodeJSONWithNumbers 把 data 解码到 target，并让嵌套动态对象中的 JSON 数字保留为 json.Number。
func decodeJSONWithNumbers(data []byte, target any) error {
	// decoder 使用精确数字模式，避免超过 2^53 的网盘 fsid 被 float64 舍入。
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	return decoder.Decode(target)
}

// extractJSONRPCPayload 从 application/json 或 text/event-stream 响应中提取 JSON-RPC 数据行。
func extractJSONRPCPayload(contentType string, raw []byte) ([]byte, error) {
	if !strings.Contains(strings.ToLower(contentType), "text/event-stream") {
		return raw, nil
	}
	// scanner 按行读取 SSE 事件流并拼接单个事件的 data 行。
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 0, 16*1024), int(maxMCPResponseBytes))
	// dataLines 暂存当前 SSE 事件的 data 字段行。
	var dataLines []string
	// lastPayload 保存最后一个非空事件负载，兼容服务端先发心跳/日志再发最终响应。
	var lastPayload []byte
	for scanner.Scan() {
		// line 是去掉行尾换行符后的原始 SSE 文本行。
		line := strings.TrimRight(scanner.Text(), "\r")
		if line == "" {
			if len(dataLines) > 0 {
				// joined 是当前事件合并后的 JSON 数据文本。
				joined := strings.TrimSpace(strings.Join(dataLines, "\n"))
				if joined != "" && joined != "[DONE]" {
					lastPayload = []byte(joined)
				}
				dataLines = dataLines[:0]
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	// scanErr 保存 SSE 事件流逐行扫描错误。
	if scanErr := scanner.Err(); scanErr != nil {
		return nil, fmt.Errorf("解析 MCP SSE 响应失败: %w", scanErr)
	}
	if len(dataLines) > 0 {
		// tailJoined 处理流末尾没有空行分隔的最后一个事件。
		tailJoined := strings.TrimSpace(strings.Join(dataLines, "\n"))
		if tailJoined != "" && tailJoined != "[DONE]" {
			lastPayload = []byte(tailJoined)
		}
	}
	if len(lastPayload) == 0 {
		return nil, errors.New("MCP SSE 响应未包含有效的 data 负载")
	}
	return lastPayload, nil
}

// collectMCPText 合并 MCP content 数组中的全部文本片段。
func collectMCPText(parts []mcpContentPart) string {
	// texts 暂存非空的文本内容片段。
	var texts []string
	// part 是当前遍历的内容片段。
	for _, part := range parts {
		if part.Type == "" || part.Type == "text" {
			// trimmed 是去除空白后的片段文本。
			trimmed := strings.TrimSpace(part.Text)
			if trimmed != "" {
				texts = append(texts, trimmed)
			}
		}
	}
	return strings.Join(texts, "\n")
}

// parseShareResult 将 MCP 返回的结构化对象或 JSON 文本归一化为分享链接与提取码结果。
func (c *mcpClient) parseShareResult(toolResp mcpToolResult) (shareResult, error) {
	// candidateMap 是优先解析出的结构化字段对象。
	var candidateMap map[string]any
	if len(toolResp.StructuredContent) > 0 {
		candidateMap = toolResp.StructuredContent
	}
	// textBody 是合并后的工具文本响应。
	textBody := collectMCPText(toolResp.Content)
	if candidateMap == nil && textBody != "" {
		// parsed 保存尝试把纯文本按 JSON 解码后的对象。
		var parsed map[string]any
		if json.Unmarshal([]byte(textBody), &parsed) == nil {
			candidateMap = parsed
		}
	}
	if candidateMap != nil {
		// linkKeys 是分享链接字段的查找顺序列表。
		linkKeys := candidateFieldKeys(c.cfg.LinkField, []string{"link", "share_url", "shareUrl", "url", "shorturl"})
		// codeKeys 是提取码字段的查找顺序列表。
		codeKeys := candidateFieldKeys(c.cfg.CodeField, []string{"pwd", "extract_code", "extractCode", "code", "password"})
		// shareURL 保存递归查找到的分享链接地址。
		shareURL := lookupStringField(candidateMap, linkKeys)
		// extractCode 保存递归查找到的提取码文本。
		extractCode := lookupStringField(candidateMap, codeKeys)
		if shareURL != "" {
			// content 是最终下发给买家的格式化发货文本。
			content := "链接：" + shareURL
			if extractCode != "" {
				content += "\n提取码：" + extractCode
			}
			return shareResult{Content: content, ShareURL: shareURL, ExtractCode: extractCode}, nil
		}
	}
	if c.cfg.AllowPlaintextFallback && textBody != "" {
		return shareResult{Content: textBody}, nil
	}
	return shareResult{}, errors.New("MCP 响应中未找到分享链接字段")
}

// candidateFieldKeys 将显式配置的字段名置顶，并追加不重复的默认候选键。
func candidateFieldKeys(preferred string, defaults []string) []string {
	// keys 保存最终去重后的候选键顺序切片。
	var keys []string
	if preferred != "" {
		keys = append(keys, preferred)
	}
	// item 是默认候选字段名。
	for _, item := range defaults {
		if item != preferred {
			keys = append(keys, item)
		}
	}
	return keys
}

// lookupStringField 在嵌套 map 中按候选键顺序查找首个非空字符串值。
func lookupStringField(data map[string]any, keys []string) string {
	// key 是当前尝试匹配的字段名。
	for _, key := range keys {
		// raw、exists 保存当前键的原始值及存在标记。
		if raw, exists := data[key]; exists {
			// value、ok 保存断言为字符串后的字段值及类型匹配结果。
			if value, ok := raw.(string); ok {
				// trimmed 保存去除首尾空白后的候选值。
				if trimmed := strings.TrimSpace(value); trimmed != "" {
					return trimmed
				}
			}
		}
	}
	// value 是当前遍历的子字段值，用于向下进入一层或两层 data/result 包裹对象。
	for _, value := range data {
		// nested、ok 保存断言为子对象后的嵌套 map 及类型匹配结果。
		if nested, ok := value.(map[string]any); ok {
			// found 保存从嵌套子对象递归查找到的首个非空字符串。
			if found := lookupStringField(nested, keys); found != "" {
				return found
			}
		}
	}
	return ""
}
