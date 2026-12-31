package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	chatapp "xianyu-go/internal/application/chat"
)

const (
	// EnvProactiveSessionCreatorURL 是本机浏览器破冰服务的根地址环境变量名；默认空表示不启用新建会话。
	EnvProactiveSessionCreatorURL = "PROACTIVE_SESSION_CREATOR_URL"
	// EnvProactiveSessionCreatorAPIKey 是调用本机浏览器破冰服务的可选 Bearer API Key 环境变量名。
	EnvProactiveSessionCreatorAPIKey = "PROACTIVE_SESSION_CREATOR_API_KEY"
	// defaultSessionCreatorTimeout 是单次调用本机浏览器破冰服务的 HTTP 超时上限。
	defaultSessionCreatorTimeout = 30 * time.Second
	// maxSessionCreatorResponseBytes 限制破冰服务响应体读取上限，防止异常响应耗尽内存。
	maxSessionCreatorResponseBytes int64 = 64 * 1024
	// sessionCreatorErrorAuthRequired 表示破冰服务检测到登录失效或登录弹窗。
	sessionCreatorErrorAuthRequired = "auth_required"
	// sessionCreatorErrorRiskRequired 表示破冰服务检测到滑块或安全验证。
	sessionCreatorErrorRiskRequired = "risk_required"
)

var (
	// ErrSessionCreatorAuthRequired 表示破冰服务需要重新登录；同时包装 ErrProactiveRiskBlocked 触发熔断。
	ErrSessionCreatorAuthRequired = errors.New("本机破冰服务需要重新登录")
	// ErrSessionCreatorRiskRequired 表示破冰服务触发安全验证；同时包装 ErrProactiveRiskBlocked 触发熔断。
	ErrSessionCreatorRiskRequired = errors.New("本机破冰服务触发安全验证")
	// ErrSessionCreatorUnavailable 表示破冰服务暂不可用或响应无效；不触发账号级风控熔断。
	ErrSessionCreatorUnavailable = errors.New("本机破冰服务不可用")
	// ErrSessionCreatorInvalidConfig 表示破冰服务地址或配置不符合回环安全约束。
	ErrSessionCreatorInvalidConfig = errors.New("本机破冰服务配置无效")
)

// HTTPSessionCreatorConfig 保存通用 HTTP 会话创建器的已校验运行配置。
type HTTPSessionCreatorConfig struct {
	// BaseURL 是本机破冰服务根地址，必须使用 http/https 且指向回环地址。
	BaseURL string
	// APIKey 是可选的 Bearer 鉴权密钥；不会写入日志或错误文本。
	APIKey string
	// HTTPClient 是可选的 HTTP 客户端；为空时使用 30 秒超时默认客户端。
	HTTPClient *http.Client
}

// HTTPSessionCreator 通过本机回环 HTTP 接口调用独立浏览器破冰服务实现 chatapp.SessionCreator。
type HTTPSessionCreator struct {
	// endpoint 是归一化后的 POST /create-session 目标地址。
	endpoint string
	// apiKey 是可选 Bearer 鉴权密钥，仅用于设置请求头。
	apiKey string
	// client 是带有超时上限的 HTTP 客户端。
	client *http.Client
}

// sessionCreatorRequest 定义发往本机破冰服务的 JSON 请求体。
type sessionCreatorRequest struct {
	// AccountID 是发起主动开聊的执行账号标识。
	AccountID string `json:"account_id"`
	// ItemID 是目标商品标识。
	ItemID string `json:"item_id"`
	// SellerID 是目标卖家平台标识（已去掉 @goofish 后缀）。
	SellerID string `json:"seller_id"`
}

// sessionCreatorResponse 定义本机破冰服务返回的 JSON 响应体。
type sessionCreatorResponse struct {
	// ChatID 是新建成功时返回的闲鱼会话标识。
	ChatID string `json:"chat_id"`
	// ErrorCode 是失败时的标准化错误码（auth_required/risk_required/unavailable）。
	ErrorCode string `json:"error_code"`
	// Message 是失败时的非敏感说明文本。
	Message string `json:"message"`
}

// NewHTTPSessionCreatorFromEnv 读取环境变量构造 HTTP 会话创建器；未设置地址时返回 nil, nil。
func NewHTTPSessionCreatorFromEnv() (chatapp.SessionCreator, error) {
	// rawURL 是环境变量中配置的破冰服务根地址。
	rawURL := strings.TrimSpace(os.Getenv(EnvProactiveSessionCreatorURL))
	if rawURL == "" {
		return nil, nil
	}
	// apiKey 是环境变量中配置的可选 Bearer 鉴权密钥。
	apiKey := strings.TrimSpace(os.Getenv(EnvProactiveSessionCreatorAPIKey))
	return NewHTTPSessionCreator(HTTPSessionCreatorConfig{
		BaseURL: rawURL,
		APIKey:  apiKey,
	})
}

// NewHTTPSessionCreator 校验回环地址约束并创建 HTTP 会话创建器。
func NewHTTPSessionCreator(cfg HTTPSessionCreatorConfig) (*HTTPSessionCreator, error) {
	// endpoint、err 保存回环校验和路径拼接后的完整请求地址。
	endpoint, err := validateLoopbackSessionCreatorURL(cfg.BaseURL)
	if err != nil {
		return nil, err
	}
	// client 使用调用方注入的客户端或默认 30 秒超时客户端。
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultSessionCreatorTimeout}
	}
	return &HTTPSessionCreator{
		endpoint: endpoint,
		apiKey:   strings.TrimSpace(cfg.APIKey),
		client:   client,
	}, nil
}

// validateLoopbackSessionCreatorURL 校验破冰服务根地址仅允许本机回环地址，防止 SSRF 或凭据外泄。
func validateLoopbackSessionCreatorURL(rawURL string) (string, error) {
	// trimmed 是去除首尾空白的待校验 URL。
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", fmt.Errorf("%w: 地址为空", ErrSessionCreatorInvalidConfig)
	}
	// parsed、err 保存 URL 解析结果。
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("%w: 地址格式无效", ErrSessionCreatorInvalidConfig)
	}
	// scheme 是小写化后的协议名，仅允许 http 或 https。
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("%w: 仅支持 http/https 协议", ErrSessionCreatorInvalidConfig)
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("%w: 地址不允许包含用户信息、查询参数或锚点", ErrSessionCreatorInvalidConfig)
	}
	// host 是不含端口的主机名或 IP 文本。
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if !isLoopbackCreatorHost(host) {
		return "", fmt.Errorf("%w: 仅允许回环地址 127.0.0.1 / localhost / ::1", ErrSessionCreatorInvalidConfig)
	}
	// basePath 去除末尾斜杠后再拼接固定路径 /create-session。
	basePath := strings.TrimRight(parsed.Path, "/")
	parsed.Path = basePath + "/create-session"
	return parsed.String(), nil
}

// isLoopbackCreatorHost 严格判定主机名是否为 localhost 或回环 IP，拒绝类似 127.0.0.1.evil.com 的伪装域名。
func isLoopbackCreatorHost(host string) bool {
	if host == "localhost" {
		return true
	}
	// ip 是将主机名解析为 IP 后的结果；非 IP 字符串直接拒绝。
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// CreateSession 调用本机破冰服务创建主动聊天会话，并统一去掉返回 chat_id 的 @goofish 后缀。
func (c *HTTPSessionCreator) CreateSession(ctx context.Context, accountID, itemID, sellerID string) (string, error) {
	if c == nil || c.client == nil || c.endpoint == "" {
		return "", ErrSessionCreatorUnavailable
	}
	// payload 是发往破冰服务的最小非敏感请求体。
	payload := sessionCreatorRequest{
		AccountID: strings.TrimSpace(accountID),
		ItemID:    strings.TrimSpace(itemID),
		SellerID:  normalizeProactiveAdapterGoofishID(sellerID),
	}
	// body、marshalErr 保存请求体 JSON 序列化结果。
	body, marshalErr := json.Marshal(payload)
	if marshalErr != nil {
		return "", fmt.Errorf("%w: 请求序列化失败", ErrSessionCreatorUnavailable)
	}
	// req、reqErr 保存带上下文的 HTTP POST 请求。
	req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if reqErr != nil {
		return "", fmt.Errorf("%w: 创建请求失败", ErrSessionCreatorUnavailable)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	// resp、doErr 保存调用本机破冰服务的响应结果。
	resp, doErr := c.client.Do(req)
	if doErr != nil {
		return "", fmt.Errorf("%w: 调用失败: %v", ErrSessionCreatorUnavailable, doErr)
	}
	defer resp.Body.Close()
	// rawBody、readErr 保存受大小限制的响应体字节。
	rawBody, readErr := io.ReadAll(io.LimitReader(resp.Body, maxSessionCreatorResponseBytes))
	if readErr != nil {
		return "", fmt.Errorf("%w: 读取响应失败", ErrSessionCreatorUnavailable)
	}
	return parseSessionCreatorResponse(resp.StatusCode, rawBody)
}

// parseSessionCreatorResponse 解析破冰服务 HTTP 状态码与 JSON 体，将 auth_required/risk_required 映射为熔断错误。
func parseSessionCreatorResponse(statusCode int, rawBody []byte) (string, error) {
	// decoded 保存解析后的响应字段。
	var decoded sessionCreatorResponse
	// decodeErr 保存 JSON 解码错误。
	decodeErr := json.Unmarshal(rawBody, &decoded)
	if statusCode == http.StatusOK {
		if decodeErr != nil {
			return "", fmt.Errorf("%w: 响应 JSON 格式无效", ErrSessionCreatorUnavailable)
		}
		if decoded.ErrorCode != "" {
			return "", mapSessionCreatorError(decoded.ErrorCode, decoded.Message, statusCode)
		}
		// chatID 是去掉 @goofish 后缀后的会话标识。
		chatID := normalizeProactiveAdapterGoofishID(decoded.ChatID)
		if chatID == "" {
			return "", fmt.Errorf("%w: 返回的 chat_id 为空", ErrSessionCreatorUnavailable)
		}
		return chatID, nil
	}
	if decodeErr == nil && decoded.ErrorCode != "" {
		return "", mapSessionCreatorError(decoded.ErrorCode, decoded.Message, statusCode)
	}
	return "", fmt.Errorf("%w: HTTP %d", ErrSessionCreatorUnavailable, statusCode)
}

// mapSessionCreatorError 根据标准化 error_code 返回是否触发账号风控熔断的包装错误。
func mapSessionCreatorError(code, message string, statusCode int) error {
	// normalizedCode 是小写归一化后的错误码。
	normalizedCode := strings.ToLower(strings.TrimSpace(code))
	// safeMsg 是截断且去除换行后的非敏感说明文本。
	safeMsg := sanitizeSessionCreatorMessage(message)
	switch normalizedCode {
	case sessionCreatorErrorAuthRequired:
		return formatSessionCreatorError(fmt.Errorf("%w: %w", chatapp.ErrProactiveRiskBlocked, ErrSessionCreatorAuthRequired), safeMsg)
	case sessionCreatorErrorRiskRequired:
		return formatSessionCreatorError(fmt.Errorf("%w: %w", chatapp.ErrProactiveRiskBlocked, ErrSessionCreatorRiskRequired), safeMsg)
	default:
		if safeMsg != "" {
			return fmt.Errorf("%w: %s", ErrSessionCreatorUnavailable, safeMsg)
		}
		return fmt.Errorf("%w: HTTP %d", ErrSessionCreatorUnavailable, statusCode)
	}
}

// formatSessionCreatorError 把可选的安全错误说明附加到目标哨兵错误之后。
func formatSessionCreatorError(base error, safeMsg string) error {
	if safeMsg == "" {
		return base
	}
	return fmt.Errorf("%w: %s", base, safeMsg)
}

// sanitizeSessionCreatorMessage 裁剪并单行化来自外部本机进程的错误说明，防止日志污染。
func sanitizeSessionCreatorMessage(raw string) string {
	// trimmed 是去除首尾空白及换行后的文本。
	trimmed := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(raw, "\r", " "), "\n", " "))
	// runes 是按字符数截断后的切片，避免截断 UTF-8 多字节字符。
	runes := []rune(trimmed)
	if len(runes) > 200 {
		return string(runes[:200])
	}
	return trimmed
}
