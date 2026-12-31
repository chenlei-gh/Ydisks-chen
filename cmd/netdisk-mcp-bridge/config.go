package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	// defaultListenAddr 是桥接服务的默认本机监听地址，避免意外暴露到局域网。
	defaultListenAddr = "127.0.0.1:59189"
	// defaultMinIntervalMS 是两次上游 MCP 创建分享链请求之间的最小间隔（毫秒）。
	defaultMinIntervalMS = 3000
	// defaultRequestTimeoutMS 是单次调用上游 MCP 服务的 HTTP 超时时间（毫秒）。
	defaultRequestTimeoutMS = 15000
	// defaultSharePeriodDays 是创建分享链接的默认有效天数；0 表示沿用兼容默认值。
	defaultSharePeriodDays = 7
	// defaultFailureThreshold 是熔断器打开前允许的连续上游失败次数。
	defaultFailureThreshold = 3
	// defaultCooldownMS 是熔断器打开后拒绝新上游请求的冷却时长（毫秒）。
	defaultCooldownMS = 60000
	// defaultMaxBodyBytes 是本机发货请求允许读取的最大 JSON 请求体字节数。
	defaultMaxBodyBytes int64 = 64 * 1024
	// defaultFSIDCacheSize 是网盘路径到 fsid 的内存缓存默认最大条目数。
	defaultFSIDCacheSize = 128
	// transportAuto 根据 MCP 地址路径自动选择老式 SSE 或 Streamable HTTP。
	transportAuto = "auto"
	// transportSSE 强制使用带 endpoint 事件的老式 SSE MCP 传输。
	transportSSE = "sse"
	// transportStreamableHTTP 强制使用原有 Streamable HTTP 单请求传输。
	transportStreamableHTTP = "streamable_http"
	// defaultFileListTool 是百度网盘按父目录列举文件的 MCP 工具名。
	defaultFileListTool = "file_list"
	// defaultFileSearchTool 是百度网盘按文件名搜索文件的 MCP 工具名。
	defaultFileSearchTool = "file_keyword_search"
	// defaultDirectoryArg 是 file_list 接收父目录网盘路径的参数名。
	defaultDirectoryArg = "dir"
	// defaultKeywordArg 是 file_keyword_search 接收文件名的参数名。
	defaultKeywordArg = "keyword"
)

// tokenExpiryValue 保留 token_expires_at 的原始文本形式，使配置同时接受 JSON 字符串与 Unix 秒数数字。
type tokenExpiryValue string

// UnmarshalJSON 把 ISO 8601 字符串或 Unix 秒数数字读入待校验文本；null 与空字符串均表示未配置到期时间。
func (v *tokenExpiryValue) UnmarshalJSON(data []byte) error {
	// trimmed 是去除 JSON 两侧空白后的原始值，不修改字符串内部的到期时间内容。
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*v = ""
		return nil
	}
	if trimmed[0] == '"' {
		// text 保存 JSON 字符串中的 RFC3339 时间或 Unix 秒数文本。
		var text string
		// decodeErr 保存到期时间字符串的 JSON 解码错误。
		if decodeErr := json.Unmarshal(trimmed, &text); decodeErr != nil {
			return fmt.Errorf("token_expires_at 字符串格式无效: %w", decodeErr)
		}
		*v = tokenExpiryValue(text)
		return nil
	}
	// number 保存未加引号的 Unix 秒数，避免先转 float64 损失大时间戳精度。
	var number json.Number
	// decodeErr 保存 Unix 秒数数字的 JSON 解码错误。
	if decodeErr := json.Unmarshal(trimmed, &number); decodeErr != nil {
		return fmt.Errorf("token_expires_at 必须是 ISO 8601 字符串或 Unix 秒数: %w", decodeErr)
	}
	*v = tokenExpiryValue(number.String())
	return nil
}

// ItemShareOverride 描述同一商品白名单键的可选分享参数；未设置字段继承全局默认值。
type ItemShareOverride struct {
	// FSID 是显式指定的百度网盘文件数字标识，非空时跳过 file_list 与 file_keyword_search。
	FSID string `json:"fsid"`
	// PWD 是该条目专用的四位提取码，非空时覆盖 share_pwd。
	PWD string `json:"pwd"`
	// Period 是该条目的有效天数；nil 继承默认值，0 表示不发送 period，正数表示显式覆盖。
	Period *int `json:"period"`
}

// Config 描述网盘 MCP HTTP 桥接服务的运行配置；外部地址、工具名与商品路径映射均由使用者显式提供。
type Config struct {
	// ListenAddr 是桥接 HTTP 服务监听地址，默认仅绑定 127.0.0.1。
	ListenAddr string `json:"listen_addr"`
	// BridgeAPIKeyEnv 是保存本机桥接访问令牌的环境变量名；留空时仅依赖本机回环隔离。
	BridgeAPIKeyEnv string `json:"bridge_api_key_env"`
	// StateFile 是幂等结果持久化 JSON 文件路径；留空时仅使用进程内存缓存。
	StateFile string `json:"state_file"`
	// Transport 选择 auto、sse 或 streamable_http；缺省 auto 会在路径以 /sse 结尾时使用老式 SSE。
	Transport string `json:"transport"`
	// MCPURL 是上游 MCP 服务端点，可为老式 /sse 地址或 Streamable HTTP 地址。
	MCPURL string `json:"mcp_url"`
	// MCPTool 是上游 MCP 中用于创建分享链接的 Tool 名称，须按官方工具清单填写。
	MCPTool string `json:"mcp_tool"`
	// MCPAuthEnv 是保存上游 MCP Bearer Token 的环境变量名；严禁把明文密钥写入配置文件。
	MCPAuthEnv string `json:"mcp_auth_env"`
	// MCPAuthHeader 是携带上游授权令牌的请求头名称，默认为 Authorization。
	MCPAuthHeader string `json:"mcp_auth_header"`
	// MCPAuthPrefix 是上游授权令牌前缀，默认为 "Bearer "；设为空串可发送裸令牌。
	MCPAuthPrefix *string `json:"mcp_auth_prefix"`
	// MCPPathArg 是旧式路径分享模式的文件路径参数名；启用 MCPFSIDArg 后不再发送该参数。
	MCPPathArg string `json:"mcp_path_arg"`
	// MCPFSIDArg 是百度分享工具接收 fsid JSON 数组字符串的参数名，通常为 fsid_list；留空保持旧路径模式。
	MCPFSIDArg string `json:"mcp_fsid_arg"`
	// MCPFileListTool 是路径解析 fsid 时调用的父目录列表工具名，fsid 模式默认为 file_list。
	MCPFileListTool string `json:"mcp_file_list_tool"`
	// MCPFileSearchTool 是列表未命中时调用的文件名搜索工具名，fsid 模式默认为 file_keyword_search。
	MCPFileSearchTool string `json:"mcp_file_search_tool"`
	// MCPDirectoryArg 是父目录列表工具的目录参数名，fsid 模式默认为 dir。
	MCPDirectoryArg string `json:"mcp_directory_arg"`
	// MCPKeywordArg 是文件搜索工具的关键词参数名，fsid 模式默认为 keyword。
	MCPKeywordArg string `json:"mcp_keyword_arg"`
	// MCPPeriodArg 是传给 MCP 工具的有效期天数参数名；旧模式留空时不发送，fsid 模式默认为 period。
	MCPPeriodArg string `json:"mcp_period_arg"`
	// MCPPwdArg 是分享工具的提取码参数名；旧模式留空时不发送，fsid 模式默认为 pwd。
	MCPPwdArg string `json:"mcp_pwd_arg"`
	// MCPExtraArgs 是每次分享合并的固定补充参数；显式 fsid_list 直接保留，条目 fsid 优先，pwd 与 period 仍按覆盖规则计算。
	MCPExtraArgs map[string]any `json:"mcp_extra_args"`
	// SharePeriodDays 是注入 MCPPeriodArg 的默认有效天数，保留旧配置中 0 自动取 7 天的行为。
	SharePeriodDays int `json:"share_period_days"`
	// DisableSharePeriod 禁止注入全局默认 period；条目显式 Period 仍可覆盖并发送。
	DisableSharePeriod bool `json:"disable_share_period"`
	// SharePWD 是默认四位提取码；fsid 模式下若条目未覆盖 pwd 则必须提供该值。
	SharePWD string `json:"share_pwd"`
	// ItemShareOverrides 以 item_path_map 相同的商品键配置 fsid、pwd 与 period 条目覆盖。
	ItemShareOverrides map[string]ItemShareOverride `json:"item_share_overrides"`
	// FSIDCacheSize 限制路径到 fsid 的 FIFO 内存缓存条目数，0 使用默认值 128。
	FSIDCacheSize int `json:"fsid_cache_size"`
	// TokenExpiresAt 保存上游 Token 到期时间，支持 RFC3339/ISO 8601 字符串或 Unix 秒数。
	TokenExpiresAt tokenExpiryValue `json:"token_expires_at"`
	// LinkField 是从 MCP 返回 JSON 中提取分享链接的字段名（为空时自动尝试常见候选键）。
	LinkField string `json:"link_field"`
	// CodeField 是从 MCP 返回 JSON 中提取提取码的字段名（为空时自动尝试常见候选键）。
	CodeField string `json:"code_field"`
	// MinIntervalMS 是上游 MCP 连续两次真实调用之间的最小间隔毫秒数。
	MinIntervalMS int `json:"min_interval_ms"`
	// RequestTimeoutMS 是单次上游 MCP 请求超时毫秒数。
	RequestTimeoutMS int `json:"request_timeout_ms"`
	// FailureThreshold 是触发熔断前的连续上游失败次数阈值。
	FailureThreshold int `json:"failure_threshold"`
	// CooldownMS 是熔断打开后的冷却毫秒数。
	CooldownMS int `json:"cooldown_ms"`
	// ItemPathMap 是闲鱼商品到网盘路径的显式白名单映射，键为 "item_id:spec_value" 或 "item_id"。
	ItemPathMap map[string]string `json:"item_path_map"`
	// AllowPlaintextFallback 表示上游仅返回纯文本而无结构化链接字段时，是否允许直接透传文本内容。
	AllowPlaintextFallback bool `json:"allow_plaintext_fallback"`
	// tokenExpiresAt 是校验后供健康检查使用的 UTC 到期时刻，不序列化且不含 Token 本体。
	tokenExpiresAt time.Time
}

// loadConfig 从 path 指定的 JSON 文件读取桥接配置，补齐安全默认值并返回校验后的配置或可读错误。
func loadConfig(path string) (Config, error) {
	// rawBytes 保存配置文件的原始字节内容。
	rawBytes, readErr := os.ReadFile(path)
	if readErr != nil {
		return Config{}, fmt.Errorf("读取配置文件失败: %w", readErr)
	}
	// cfg 保存反序列化后的桥接配置对象。
	var cfg Config
	// unmarshalErr 保存配置文件 JSON 解码错误；精确数字模式防止 mcp_extra_args 中的大 fsid 先经 float64 舍入。
	if unmarshalErr := decodeJSONWithNumbers(rawBytes, &cfg); unmarshalErr != nil {
		return Config{}, fmt.Errorf("解析配置 JSON 失败: %w", unmarshalErr)
	}
	// validateErr 保存配置字段归一化与校验错误。
	if validateErr := cfg.normalizeAndValidate(); validateErr != nil {
		return Config{}, validateErr
	}
	return cfg, nil
}

// normalizeAndValidate 归一化接收者配置的缺省字段，拒绝未知传输、非法提取码或不完整的 MCP 与白名单配置。
func (c *Config) normalizeAndValidate() error {
	c.ListenAddr = strings.TrimSpace(c.ListenAddr)
	if c.ListenAddr == "" {
		c.ListenAddr = defaultListenAddr
	}
	c.Transport = strings.ToLower(strings.TrimSpace(c.Transport))
	if c.Transport == "" {
		c.Transport = transportAuto
	}
	if c.Transport != transportAuto && c.Transport != transportSSE && c.Transport != transportStreamableHTTP {
		return errors.New("transport 仅支持 auto、sse 或 streamable_http")
	}
	c.MCPURL = strings.TrimSpace(c.MCPURL)
	if c.MCPURL == "" {
		return errors.New("mcp_url 不能为空")
	}
	// parsedURL 用于确认 mcp_url 是合法的 HTTP/HTTPS 地址。
	parsedURL, parseErr := url.Parse(c.MCPURL)
	if parseErr != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "" {
		return errors.New("mcp_url 必须是合法的 http 或 https 地址")
	}
	c.MCPTool = strings.TrimSpace(c.MCPTool)
	if c.MCPTool == "" {
		return errors.New("mcp_tool 不能为空")
	}
	c.MCPPathArg = strings.TrimSpace(c.MCPPathArg)
	c.MCPFSIDArg = strings.TrimSpace(c.MCPFSIDArg)
	if c.MCPPathArg == "" && c.MCPFSIDArg == "" {
		return errors.New("mcp_path_arg 与 mcp_fsid_arg 至少配置一项")
	}
	c.MCPFileListTool = strings.TrimSpace(c.MCPFileListTool)
	c.MCPFileSearchTool = strings.TrimSpace(c.MCPFileSearchTool)
	c.MCPDirectoryArg = strings.TrimSpace(c.MCPDirectoryArg)
	c.MCPKeywordArg = strings.TrimSpace(c.MCPKeywordArg)
	c.MCPPeriodArg = strings.TrimSpace(c.MCPPeriodArg)
	c.MCPPwdArg = strings.TrimSpace(c.MCPPwdArg)
	if c.MCPFSIDArg != "" {
		if c.MCPFileListTool == "" {
			c.MCPFileListTool = defaultFileListTool
		}
		if c.MCPFileSearchTool == "" {
			c.MCPFileSearchTool = defaultFileSearchTool
		}
		if c.MCPDirectoryArg == "" {
			c.MCPDirectoryArg = defaultDirectoryArg
		}
		if c.MCPKeywordArg == "" {
			c.MCPKeywordArg = defaultKeywordArg
		}
		if c.MCPPeriodArg == "" {
			c.MCPPeriodArg = "period"
		}
		if c.MCPPwdArg == "" {
			c.MCPPwdArg = "pwd"
		}
	}
	c.MCPAuthHeader = strings.TrimSpace(c.MCPAuthHeader)
	if c.MCPAuthHeader == "" {
		c.MCPAuthHeader = "Authorization"
	}
	if c.MCPAuthPrefix == nil {
		// defaultPrefix 是默认的 Bearer 认证前缀文本。
		defaultPrefix := "Bearer "
		c.MCPAuthPrefix = &defaultPrefix
	}
	if c.SharePeriodDays == 0 && c.MCPPeriodArg != "" {
		c.SharePeriodDays = defaultSharePeriodDays
	}
	if c.SharePeriodDays < 0 {
		return errors.New("share_period_days 不能为负数")
	}
	c.SharePWD = strings.TrimSpace(c.SharePWD)
	if c.SharePWD != "" && !validSharePWD(c.SharePWD) {
		return errors.New("share_pwd 必须是严格的 4 位字母或数字")
	}
	if c.FSIDCacheSize == 0 {
		c.FSIDCacheSize = defaultFSIDCacheSize
	}
	if c.FSIDCacheSize < 0 {
		return errors.New("fsid_cache_size 不能为负数")
	}
	// cleanedOverrides 保存去除键名与字段空白后的逐条目分享配置。
	cleanedOverrides := make(map[string]ItemShareOverride, len(c.ItemShareOverrides))
	// rawKey、override 分别表示配置中的商品键和该条目的分享覆盖参数。
	for rawKey, override := range c.ItemShareOverrides {
		// key 是归一化后的商品白名单键，须与 item_path_map 使用相同粒度。
		key := strings.TrimSpace(rawKey)
		if key == "" {
			return errors.New("item_share_overrides 不允许出现空商品键")
		}
		override.FSID = strings.TrimSpace(override.FSID)
		override.PWD = strings.TrimSpace(override.PWD)
		if override.FSID != "" && !validFSID(override.FSID) {
			return fmt.Errorf("item_share_overrides[%s].fsid 必须是数字字符串", key)
		}
		if override.PWD != "" && !validSharePWD(override.PWD) {
			return fmt.Errorf("item_share_overrides[%s].pwd 必须是严格的 4 位字母或数字", key)
		}
		if override.Period != nil && *override.Period < 0 {
			return fmt.Errorf("item_share_overrides[%s].period 不能为负数", key)
		}
		cleanedOverrides[key] = override
	}
	c.ItemShareOverrides = cleanedOverrides
	if c.MinIntervalMS <= 0 {
		c.MinIntervalMS = defaultMinIntervalMS
	}
	if c.RequestTimeoutMS <= 0 {
		c.RequestTimeoutMS = defaultRequestTimeoutMS
	}
	if c.FailureThreshold <= 0 {
		c.FailureThreshold = defaultFailureThreshold
	}
	if c.CooldownMS <= 0 {
		c.CooldownMS = defaultCooldownMS
	}
	if len(c.ItemPathMap) == 0 {
		return errors.New("item_path_map 至少需要配置一条白名单商品路径映射")
	}
	// cleanedMap 保存去除首尾空白后的白名单映射表。
	cleanedMap := make(map[string]string, len(c.ItemPathMap))
	// rawKey、rawPath 分别表示配置中的商品键与目标网盘路径。
	for rawKey, rawPath := range c.ItemPathMap {
		// key、targetPath 是归一化后的商品键和网盘路径。
		key, targetPath := strings.TrimSpace(rawKey), strings.TrimSpace(rawPath)
		if key == "" || targetPath == "" {
			return errors.New("item_path_map 不允许出现空键或空路径")
		}
		cleanedMap[key] = targetPath
	}
	c.ItemPathMap = cleanedMap
	c.BridgeAPIKeyEnv = strings.TrimSpace(c.BridgeAPIKeyEnv)
	c.MCPAuthEnv = strings.TrimSpace(c.MCPAuthEnv)
	c.StateFile = strings.TrimSpace(c.StateFile)
	c.LinkField = strings.TrimSpace(c.LinkField)
	c.CodeField = strings.TrimSpace(c.CodeField)
	c.tokenExpiresAt = time.Time{}
	// expiryText 是去除配置空白后的 Token 到期时间文本，不包含 Token 本体。
	expiryText := strings.TrimSpace(string(c.TokenExpiresAt))
	if expiryText != "" {
		// expiry、expiryErr 保存解析后的 UTC 到期时刻和格式校验错误。
		expiry, expiryErr := parseTokenExpiry(expiryText)
		if expiryErr != nil {
			return expiryErr
		}
		c.tokenExpiresAt = expiry
	}
	return nil
}

// validSharePWD 校验提取码是否恰好包含四个 ASCII 字母或数字，避免空格、符号和汉字进入百度分享参数。
func validSharePWD(value string) bool {
	if len(value) != 4 {
		return false
	}
	// char 是当前检查的提取码字节，仅允许 ASCII 字母与数字。
	for _, char := range []byte(value) {
		if (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') && (char < '0' || char > '9') {
			return false
		}
	}
	return true
}

// validFSID 校验显式 fsid 是否为非空十进制数字字符串，防止把路径或任意文本注入 fsid_list。
func validFSID(value string) bool {
	if value == "" {
		return false
	}
	// char 是当前检查的 fsid 字节，百度文件标识仅接受十进制数字。
	for _, char := range []byte(value) {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

// parseTokenExpiry 把 RFC3339/ISO 8601 文本或 Unix 秒数转换为 UTC 时刻，非法格式返回配置错误。
func parseTokenExpiry(value string) (time.Time, error) {
	// unixSeconds、numericErr 保存按 Unix 秒数解析的结果与错误；纯数字优先于日期格式。
	unixSeconds, numericErr := strconv.ParseInt(value, 10, 64)
	if numericErr == nil {
		return time.Unix(unixSeconds, 0).UTC(), nil
	}
	// parsed、parseErr 保存带时区的 ISO 8601 时间解析结果与错误。
	parsed, parseErr := time.Parse(time.RFC3339Nano, value)
	if parseErr != nil {
		return time.Time{}, errors.New("token_expires_at 必须是 RFC3339/ISO 8601 时间或 Unix 秒数")
	}
	return parsed.UTC(), nil
}

// useLegacySSE 根据传输显式取值及 auto 模式下的 /sse 路径后缀决定是否启用老式长连接。
func (c Config) useLegacySSE() bool {
	if c.Transport == transportSSE {
		return true
	}
	if c.Transport == transportStreamableHTTP {
		return false
	}
	// parsedURL 保存已经通过配置校验的 MCP 地址，用于只检查路径而忽略查询参数。
	parsedURL, parseErr := url.Parse(c.MCPURL)
	if parseErr != nil {
		return false
	}
	// cleanPath 是去除末尾斜杠并统一大小写后的路径，兼容 /sse 与 /sse/ 两种写法。
	cleanPath := strings.ToLower(strings.TrimRight(parsedURL.Path, "/"))
	return strings.HasSuffix(cleanPath, "/sse")
}

// minInterval 返回上游调用最小间隔的 time.Duration 表示。
func (c Config) minInterval() time.Duration {
	return time.Duration(c.MinIntervalMS) * time.Millisecond
}

// requestTimeout 返回单次上游 MCP 调用的 time.Duration 超时预算。
func (c Config) requestTimeout() time.Duration {
	return time.Duration(c.RequestTimeoutMS) * time.Millisecond
}

// cooldownDuration 返回熔断冷却时长的 time.Duration 表示。
func (c Config) cooldownDuration() time.Duration {
	return time.Duration(c.CooldownMS) * time.Millisecond
}

// resolveEnvSecret 从 envName 指定环境变量读取非空秘密值；变量名为空时返回空串且不报错，秘密不进入日志。
func resolveEnvSecret(envName string) (string, error) {
	if envName == "" {
		return "", nil
	}
	// value、exists 保存环境变量值及是否已定义。
	value, exists := os.LookupEnv(envName)
	// trimmed 是去除首尾空白后的令牌值。
	trimmed := strings.TrimSpace(value)
	if !exists || trimmed == "" {
		return "", fmt.Errorf("环境变量 %s 未设置或为空", envName)
	}
	return trimmed, nil
}
