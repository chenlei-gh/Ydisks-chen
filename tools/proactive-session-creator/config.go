package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	// envListenAddr 是破冰小服务监听地址环境变量名，默认值强制绑定回环地址。
	envListenAddr = "LISTEN_ADDR"
	// envAPIKey 是调用方访问 POST /create-session 所需的 Bearer API Key 环境变量名。
	envAPIKey = "PROACTIVE_SESSION_CREATOR_API_KEY"
	// envBrowserProfileDir 是本机已登录闲鱼持久化浏览器用户数据目录环境变量名。
	envBrowserProfileDir = "BROWSER_PROFILE_DIR"
	// envHeadless 控制 Chromium 是否以无头模式运行，默认 true。
	envHeadless = "HEADLESS"
	// envActionTimeoutSeconds 控制单次打开商品页并点击聊一聊的超时秒数。
	envActionTimeoutSeconds = "ACTION_TIMEOUT_SECONDS"
	// envPlaywrightDriverDir 是可选的本地 Playwright Go driver 根目录环境变量名。
	envPlaywrightDriverDir = "PLAYWRIGHT_DRIVER_DIR"
	// envChromiumExecutablePath 是可选的本地 Chromium 可执行文件路径环境变量名。
	envChromiumExecutablePath = "CHROMIUM_EXECUTABLE_PATH"
	// defaultListenAddr 是破冰小服务默认监听地址，仅接受本机回环流量。
	defaultListenAddr = "127.0.0.1:59191"
	// defaultActionTimeout 是单次破冰操作的默认超时上限，低于主系统 30s HTTP 超时。
	defaultActionTimeout = 25 * time.Second
	// minActionTimeoutSeconds 是允许配置的最小操作超时秒数。
	minActionTimeoutSeconds = 5
	// maxActionTimeoutSeconds 是允许配置的最大操作超时秒数。
	maxActionTimeoutSeconds = 60
	// maxRequestBodyBytes 是 POST /create-session 请求体大小上限。
	maxRequestBodyBytes int64 = 64 * 1024
)

// Config 保存破冰小服务运行所需的非仓库配置，全部由环境变量注入。
type Config struct {
	// ListenAddr 是经过回环地址校验的监听地址。
	ListenAddr string
	// APIKey 是可选的 Bearer 鉴权密钥；为空时允许仅本机无密钥调用（不推荐）。
	APIKey string
	// BrowserProfileDir 是持久化浏览器用户数据目录的绝对路径。
	BrowserProfileDir string
	// Headless 指示 Chromium 是否以无头模式启动。
	Headless bool
	// ActionTimeout 是单次破冰动作的超时预算。
	ActionTimeout time.Duration
	// PlaywrightDriverDir 是可选的 Playwright driver 路径。
	PlaywrightDriverDir string
	// ChromiumExecutablePath 是可选的 Chromium 可执行文件路径。
	ChromiumExecutablePath string
}

// loadConfigFromEnv 从环境变量加载并校验破冰小服务配置，不会写入或回显任何密钥。
func loadConfigFromEnv() (Config, error) {
	// rawAddr 是监听地址原始配置，未设置时回退默认回环端口。
	rawAddr := strings.TrimSpace(os.Getenv(envListenAddr))
	if rawAddr == "" {
		rawAddr = defaultListenAddr
	}
	// err 保存监听地址是否符合本机回环约束的校验结果。
	if err := validateLoopbackListenAddr(rawAddr); err != nil {
		return Config{}, err
	}
	// profileDir 是归一化后的持久化浏览器目录绝对路径。
	profileDir, profileErr := resolveOptionalAbsDir(strings.TrimSpace(os.Getenv(envBrowserProfileDir)))
	if profileErr != nil {
		return Config{}, profileErr
	}
	// headless 表示是否以无头模式运行浏览器。
	headless, headlessErr := parseBoolEnv(os.Getenv(envHeadless), true)
	if headlessErr != nil {
		return Config{}, fmt.Errorf("%s 配置无效: %w", envHeadless, headlessErr)
	}
	// actionTimeout 是单次破冰浏览器操作的超时上限。
	actionTimeout, timeoutErr := parseTimeoutSecondsEnv(os.Getenv(envActionTimeoutSeconds), defaultActionTimeout)
	if timeoutErr != nil {
		return Config{}, fmt.Errorf("%s 配置无效: %w", envActionTimeoutSeconds, timeoutErr)
	}
	return Config{
		ListenAddr:             rawAddr,
		APIKey:                 strings.TrimSpace(os.Getenv(envAPIKey)),
		BrowserProfileDir:      profileDir,
		Headless:               headless,
		ActionTimeout:          actionTimeout,
		PlaywrightDriverDir:    strings.TrimSpace(os.Getenv(envPlaywrightDriverDir)),
		ChromiumExecutablePath: strings.TrimSpace(os.Getenv(envChromiumExecutablePath)),
	}, nil
}

// validateLoopbackListenAddr 强制要求监听地址为本机回环地址，防止意外暴露已登录浏览器控制口。
func validateLoopbackListenAddr(addr string) error {
	// host、port、err 保存 host:port 拆分结果。
	host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return fmt.Errorf("%s 必须是 host:port 格式: %w", envListenAddr, err)
	}
	// portNum、portErr 保存端口号解析结果。
	portNum, portErr := strconv.Atoi(port)
	if portErr != nil || portNum <= 0 || portNum > 65535 {
		return fmt.Errorf("%s 端口号无效", envListenAddr)
	}
	// lowerHost 是小写化后的主机名。
	lowerHost := strings.ToLower(strings.TrimSpace(host))
	if lowerHost == "localhost" {
		return nil
	}
	// ip 是尝试解析主机名得到的 IP；拒绝空主机、0.0.0.0 或非回环地址。
	ip := net.ParseIP(lowerHost)
	if ip == nil || !ip.IsLoopback() {
		return errors.New("LISTEN_ADDR 仅允许回环地址 127.0.0.1 / localhost / ::1")
	}
	return nil
}

// resolveOptionalAbsDir 将非空目录路径转为绝对路径，满足 Playwright LaunchPersistentContext 的要求。
func resolveOptionalAbsDir(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	// absPath、err 保存目录绝对路径解析结果。
	absPath, err := filepath.Abs(raw)
	if err != nil {
		return "", fmt.Errorf("%s 解析绝对路径失败: %w", envBrowserProfileDir, err)
	}
	return absPath, nil
}

// parseBoolEnv 解析布尔环境变量；空字符串使用默认值。
func parseBoolEnv(raw string, defaultVal bool) (bool, error) {
	// trimmed 是去除空白后的原始布尔值文本。
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultVal, nil
	}
	return strconv.ParseBool(trimmed)
}

// parseTimeoutSecondsEnv 解析秒级超时环境变量并限制在安全范围内。
func parseTimeoutSecondsEnv(raw string, defaultVal time.Duration) (time.Duration, error) {
	// trimmed 是去除空白后的秒数文本。
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultVal, nil
	}
	// seconds、err 保存秒数整数解析结果。
	seconds, err := strconv.Atoi(trimmed)
	if err != nil || seconds < minActionTimeoutSeconds || seconds > maxActionTimeoutSeconds {
		return 0, fmt.Errorf("超时秒数必须位于 %d-%d 之间", minActionTimeoutSeconds, maxActionTimeoutSeconds)
	}
	return time.Duration(seconds) * time.Second, nil
}
