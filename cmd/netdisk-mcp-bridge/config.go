package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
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
	// defaultSharePeriodDays 是创建分享链接的默认有效天数；0 表示不强制注入该参数。
	defaultSharePeriodDays = 7
	// defaultFailureThreshold 是熔断器打开前允许的连续上游失败次数。
	defaultFailureThreshold = 3
	// defaultCooldownMS 是熔断器打开后拒绝新上游请求的冷却时长（毫秒）。
	defaultCooldownMS = 60000
	// defaultMaxBodyBytes 是本机发货请求允许读取的最大 JSON 请求体字节数。
	defaultMaxBodyBytes int64 = 64 * 1024
)

// Config 描述网盘 MCP HTTP 桥接服务的运行配置；所有外部地址、工具名与商品路径映射均由使用者显式提供，禁止内置未核实默认值。
type Config struct {
	// ListenAddr 是桥接 HTTP 服务监听地址，默认仅绑定 127.0.0.1。
	ListenAddr string `json:"listen_addr"`
	// BridgeAPIKeyEnv 是保存本机桥接访问令牌的环境变量名；留空时仅依赖本机回环隔离。
	BridgeAPIKeyEnv string `json:"bridge_api_key_env"`
	// StateFile 是幂等结果持久化 JSON 文件路径；留空时仅使用进程内存缓存。
	StateFile string `json:"state_file"`
	// MCPURL 是上游 MCP Streamable HTTP 服务端点（如百度网盘官方 MCP 网关地址）。
	MCPURL string `json:"mcp_url"`
	// MCPTool 是上游 MCP 中用于创建分享链接的 Tool 名称，须按官方工具清单填写。
	MCPTool string `json:"mcp_tool"`
	// MCPAuthEnv 是保存上游 MCP Bearer Token 的环境变量名；严禁把明文密钥写入配置文件。
	MCPAuthEnv string `json:"mcp_auth_env"`
	// MCPAuthHeader 是携带上游授权令牌的请求头名称，默认为 Authorization。
	MCPAuthHeader string `json:"mcp_auth_header"`
	// MCPAuthPrefix 是上游授权令牌前缀，默认为 "Bearer "；设为空串可发送裸令牌。
	MCPAuthPrefix *string `json:"mcp_auth_prefix"`
	// MCPPathArg 是传给 MCP 工具的文件路径参数名（例如 path）。
	MCPPathArg string `json:"mcp_path_arg"`
	// MCPPeriodArg 是传给 MCP 工具的有效期天数参数名；留空时不发送有效期参数。
	MCPPeriodArg string `json:"mcp_period_arg"`
	// MCPExtraArgs 是每次调用 MCP 工具时合并的固定补充参数（例如加密标志或提取码模式）。
	MCPExtraArgs map[string]any `json:"mcp_extra_args"`
	// SharePeriodDays 是注入 MCPPeriodArg 的默认有效天数。
	SharePeriodDays int `json:"share_period_days"`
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
}

// loadConfig 从指定 JSON 文件读取桥接配置，补齐安全默认值并完成严格校验。
func loadConfig(path string) (Config, error) {
	// rawBytes 保存配置文件的原始字节内容。
	rawBytes, readErr := os.ReadFile(path)
	if readErr != nil {
		return Config{}, fmt.Errorf("读取配置文件失败: %w", readErr)
	}
	// cfg 保存反序列化后的桥接配置对象。
	var cfg Config
	// unmarshalErr 保存配置文件 JSON 解码错误。
	if unmarshalErr := json.Unmarshal(rawBytes, &cfg); unmarshalErr != nil {
		return Config{}, fmt.Errorf("解析配置 JSON 失败: %w", unmarshalErr)
	}
	// validateErr 保存配置字段归一化与校验错误。
	if validateErr := cfg.normalizeAndValidate(); validateErr != nil {
		return Config{}, validateErr
	}
	return cfg, nil
}

// normalizeAndValidate 归一化缺省字段并拒绝不完整的 MCP 或白名单配置。
func (c *Config) normalizeAndValidate() error {
	c.ListenAddr = strings.TrimSpace(c.ListenAddr)
	if c.ListenAddr == "" {
		c.ListenAddr = defaultListenAddr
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
	if c.MCPPathArg == "" {
		return errors.New("mcp_path_arg 不能为空")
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
	c.MCPPeriodArg = strings.TrimSpace(c.MCPPeriodArg)
	if c.SharePeriodDays == 0 && c.MCPPeriodArg != "" {
		c.SharePeriodDays = defaultSharePeriodDays
	}
	if c.SharePeriodDays < 0 {
		return errors.New("share_period_days 不能为负数")
	}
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
	return nil
}

// minInterval 返回上游调用最小间隔的 time.Duration 表示。
func (c Config) minInterval() time.Duration {
	return time.Duration(c.MinIntervalMS) * time.Millisecond
}

// requestTimeout 返回上游 HTTP 超时的 time.Duration 表示。
func (c Config) requestTimeout() time.Duration {
	return time.Duration(c.RequestTimeoutMS) * time.Millisecond
}

// cooldownDuration 返回熔断冷却时长的 time.Duration 表示。
func (c Config) cooldownDuration() time.Duration {
	return time.Duration(c.CooldownMS) * time.Millisecond
}

// resolveEnvSecret 从指定环境变量读取非空秘密值；变量名为空时返回空串且不报错。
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
