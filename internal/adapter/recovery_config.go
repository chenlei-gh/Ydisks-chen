package adapter

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	domainchat "xianyu-go/internal/chat"
	"xianyu-go/internal/db"
	"xianyu-go/internal/engine"
)

const (
	// defaultRecoveryWindowMinutes 是默认的消息补偿回溯窗口（分钟）。
	defaultRecoveryWindowMinutes = 30
	// defaultRecoveryOrderWindowHours 是默认的订单补偿参考窗口（小时）。
	defaultRecoveryOrderWindowHours = 24
	// defaultRecoveryCooldownSeconds 是同一账号两次恢复扫描之间的最小冷却间隔（秒）。
	defaultRecoveryCooldownSeconds = 120
	// defaultRecoverySettleSeconds 是 WS 上线后等待实时积压推流落地的静默窗口（秒）。
	defaultRecoverySettleSeconds = 5
	// defaultRecoveryMaxTransientRetries 是确定性临时只读故障的最大自动退避重试次数（不含首次尝试，且重连不重置）。
	defaultRecoveryMaxTransientRetries = 2
	// defaultRecoveryRetryBackoffSeconds 是临时只读故障首次退避等待的基础秒数。
	defaultRecoveryRetryBackoffSeconds = 15
	// maxRecoveryRetryBackoffSeconds 是临时只读故障指数退避的上限秒数。
	maxRecoveryRetryBackoffSeconds = 60
	// recoveryConversationPageLimit 是补偿拉取的单页活跃会话上限，禁止翻页风暴。
	recoveryConversationPageLimit = 20
	// recoveryHistoryPageLimit 是单个候选会话拉取的历史消息条数上限。
	recoveryHistoryPageLimit = 20
	// recoveryMaxLocalSessions 是本地“已入库未回复”扫描单轮最多检查的会话数。
	recoveryMaxLocalSessions = 10
	// recoveryMaxHistorySessions 是单轮最多串行调用 FetchChatHistory 的会话硬上限。
	recoveryMaxHistorySessions = 5
	// recoveryMaxBatchMessages 是单会话单轮最多提取并投递的连续未回复买家消息条数。
	recoveryMaxBatchMessages = 5
)

// RecoveryConfig 保存断线重连/休眠唤醒恢复协调器的全部运行时开关与限额。
type RecoveryConfig struct {
	// Enabled 是总开关，对应 RECONNECT_BACKFILL_ENABLED。
	Enabled bool
	// MessageEnabled 控制消息补偿，对应 RECONNECT_BACKFILL_MESSAGE_ENABLED。
	MessageEnabled bool
	// OrderEnabled 控制单页订单增量补偿，对应 RECONNECT_BACKFILL_ORDER_ENABLED。
	OrderEnabled bool
	// MessageWindow 是未读买家消息补偿回溯窗口，对应 RECONNECT_BACKFILL_WINDOW_MINUTES。
	MessageWindow time.Duration
	// OrderWindow 是订单补偿参考窗口，对应 RECONNECT_BACKFILL_ORDER_WINDOW_HOURS。
	OrderWindow time.Duration
	// Cooldown 是同账号恢复扫描冷却时长，对应 RECONNECT_BACKFILL_COOLDOWN_SECONDS。
	Cooldown time.Duration
	// SettleWait 是 WS 就绪后等待实时消息稳定的时长，对应 RECONNECT_BACKFILL_SETTLE_SECONDS。
	SettleWait time.Duration
	// MaxTransientRetries 是临时只读故障的最大自动退避重试次数；零或负值按默认值处理时由协调器统一解析。
	MaxTransientRetries int
	// RetryBackoff 是临时只读故障首次重试的基础退避时长，后续按指数翻倍并封顶 60 秒。
	RetryBackoff time.Duration
}

// LoadRecoveryConfigFromEnv 从环境变量加载恢复协调器配置，非法或缺失值回退到安全默认值。
func LoadRecoveryConfigFromEnv() RecoveryConfig {
	return RecoveryConfig{
		Enabled:             parseEnvBoolDefault("RECONNECT_BACKFILL_ENABLED", true),
		MessageEnabled:      parseEnvBoolDefault("RECONNECT_BACKFILL_MESSAGE_ENABLED", true),
		OrderEnabled:        parseEnvBoolDefault("RECONNECT_BACKFILL_ORDER_ENABLED", true),
		MessageWindow:       time.Duration(parseEnvPositiveIntDefault("RECONNECT_BACKFILL_WINDOW_MINUTES", defaultRecoveryWindowMinutes)) * time.Minute,
		OrderWindow:         time.Duration(parseEnvPositiveIntDefault("RECONNECT_BACKFILL_ORDER_WINDOW_HOURS", defaultRecoveryOrderWindowHours)) * time.Hour,
		Cooldown:            time.Duration(parseEnvNonNegativeIntDefault("RECONNECT_BACKFILL_COOLDOWN_SECONDS", defaultRecoveryCooldownSeconds)) * time.Second,
		SettleWait:          time.Duration(parseEnvNonNegativeIntDefault("RECONNECT_BACKFILL_SETTLE_SECONDS", defaultRecoverySettleSeconds)) * time.Second,
		MaxTransientRetries: defaultRecoveryMaxTransientRetries,
		RetryBackoff:        time.Duration(defaultRecoveryRetryBackoffSeconds) * time.Second,
	}
}

// RecoveryProgressStore 定义恢复协调器所需的最小恢复进度与会话消息查询接口。
type RecoveryProgressStore interface {
	// GetState 读取账号持久化恢复进度作为断线缺口估算锚点；不存在时返回零值且不报错。
	GetState(ctx context.Context, cookieID string) (db.AccountRecoveryState, error)
	// RecordWSHealthy 推进账号最近一次确认 WebSocket 健康的时间戳。
	RecordWSHealthy(ctx context.Context, cookieID string, healthyAtUnix int64) error
	// RecordMessageReconciled 推进账号消息补偿完成对账时间戳。
	RecordMessageReconciled(ctx context.Context, cookieID string, reconciledAtUnix, cursor int64) error
	// RecordOrderReconciled 推进账号订单增量补偿完成时间戳。
	RecordOrderReconciled(ctx context.Context, cookieID string, reconciledAtUnix int64, cursor string) error
	// RecordRecoveryOutcome 记录脱敏后的最近恢复状态与原因分类。
	RecordRecoveryOutcome(ctx context.Context, cookieID, status, reason string, nowUnix int64) error
	// ListRecentSellerAutoSessions 列出窗口内卖家侧自动回复候选会话。
	ListRecentSellerAutoSessions(ctx context.Context, cookieID string, sinceAtMs int64, limit int) ([]db.PendingReplySessionCandidate, error)
	// ListRecentSessionMessages 列出单会话最近的非系统消息（倒序）。
	ListRecentSessionMessages(ctx context.Context, cookieID, chatID string, limit int) ([]db.ChatMessage, error)
	// GetMessageStatuses 批量读取消息键在回复账本中的当前状态。
	GetMessageStatuses(ctx context.Context, cookieID string, messageKeys []string) (map[string]string, error)
	// MarkMessagesSkipped 将超过自动回复时效的补偿消息幂等登记为 skipped，返回实际登记行数。
	MarkMessagesSkipped(ctx context.Context, cookieID string, messages []db.ReplyLedgerSkip, reason string, nowUnix int64) (int, error)
}

// RecoverySessionRoleReader 提供会话持久化角色与人工接管模式只读查询。
type RecoverySessionRoleReader interface {
	// SessionRole 按账号、会话和商品快照读取持久化角色及 auto_reply_mode。
	SessionRole(ctx context.Context, cookieID, chatID, itemID string) (db.ChatSession, error)
}

// RecoveryAccountInstance 定义恢复协调器操作在线账号实例所需的最小能力集合。
type RecoveryAccountInstance interface {
	// AutomationReady 返回账号当前 WebSocket 是否已就绪且允许自动化操作。
	AutomationReady() bool
	// FetchChatConversations 拉取一页平台活跃会话。
	FetchChatConversations(ctx context.Context, cursor int64, limit int) (map[string]any, string, error)
	// FetchChatHistory 拉取指定会话的一页历史消息。
	FetchChatHistory(ctx context.Context, chatID string, cursor int64, limit int) (map[string]any, string, error)
	// HandleBackfillMessage 将补偿买家消息交给统一角色校验、账本与 AI 回复链路处理。
	HandleBackfillMessage(ctx context.Context, m engine.ChatMessage) (bool, error)
}

// RecoveryHistoryRecorder 定义将平台拉取的历史消息幂等落库的最小接口。
type RecoveryHistoryRecorder interface {
	// RecordHistoryPage 将单页平台历史消息解析并幂等写入 chat_messages。
	RecordHistoryPage(ctx context.Context, accountID, chatID, myID string, session db.ChatSession, body map[string]any) (domainchat.HistoryPage, error)
}

// RecoveryAccountLookup 按账号 ID 查找在线账号运行实例。
type RecoveryAccountLookup func(cookieID string) (RecoveryAccountInstance, bool)

// RecoveryOrderSyncFunc 执行单页增量订单同步（不得执行全量软删除）。
type RecoveryOrderSyncFunc func(ctx context.Context, cookieID string) error

// RecoveryAutomationWakeFunc 非阻塞唤醒自动化调度器执行待发货兜底与续跑扫描。
type RecoveryAutomationWakeFunc func()

// RecoveryAutomationAccountWakeFunc 按账号和订单恢复候选窗口非阻塞唤醒自动化调度器。
type RecoveryAutomationAccountWakeFunc func(cookieID string, orderWindow time.Duration)

// recoveryGenerationProvider 是可选的 WebSocket 连接代次读取接口，避免强制破坏旧测试替身。
type recoveryGenerationProvider interface {
	// ConnectionGeneration 返回单调递增的连接代次，每次注册新连接时递增。
	ConnectionGeneration() uint64
}

// RecoveryCoordinatorDependencies 汇总构造恢复协调器所需的全部依赖。
type RecoveryCoordinatorDependencies struct {
	// Config 是环境变量驱动的开关与限额。
	Config RecoveryConfig
	// Store 是恢复进度与账本查询仓储。
	Store RecoveryProgressStore
	// Roles 是会话角色与人工接管模式只读查询接口。
	Roles RecoverySessionRoleReader
	// History 是可选的历史消息落库服务（为空时仍可仅通过补偿消息投递）。
	History RecoveryHistoryRecorder
	// Lookup 按账号 ID 获取在线账号实例。
	Lookup RecoveryAccountLookup
	// SyncOrdersFirstPage 执行单页增量订单同步。
	SyncOrdersFirstPage RecoveryOrderSyncFunc
	// WakeAutomation 唤醒调度器扫描待发货与续跑任务（未配置 WakeAutomationForAccount 时使用）。
	WakeAutomation RecoveryAutomationWakeFunc
	// WakeAutomationForAccount 按账号与 OrderWindow 候选窗口唤醒调度器扫描待发货任务。
	WakeAutomationForAccount RecoveryAutomationAccountWakeFunc
	// Notifier 用于在非取消/非冷却的补偿失败时发出告警。
	Notifier notifyNotifier
	// Logger 是脱敏结构化日志器。
	Logger *slog.Logger
	// Now 提供可注入时钟函数以便离线单元测试确定性控制冷却与窗口。
	Now func() time.Time
}

// connectionGenerationOf 读取实例当前连接代次；未实现代次接口时返回 0。
func connectionGenerationOf(inst RecoveryAccountInstance) uint64 {
	if inst == nil {
		return 0
	}
	// provider、supported 检查实例是否提供连接代次。
	if provider, supported := inst.(recoveryGenerationProvider); supported {
		return provider.ConnectionGeneration()
	}
	return 0
}

// recoveryRetryBackoff 计算第 retriesUsed 次临时故障后的指数退避等待时长（retriesUsed 从 1 开始）。
func recoveryRetryBackoff(base time.Duration, retriesUsed int) time.Duration {
	if base <= 0 {
		base = time.Duration(defaultRecoveryRetryBackoffSeconds) * time.Second
	}
	// delay 保存指数放大后的退避时长。
	delay := base
	// maxDelay 封顶退避时间，防止长时间不重试。
	maxDelay := time.Duration(maxRecoveryRetryBackoffSeconds) * time.Second
	if base > maxDelay {
		maxDelay = base
	}
	// step 按 2^(retriesUsed-1) 翻倍。
	for step := 1; step < retriesUsed && delay < maxDelay; step++ {
		delay *= 2
	}
	if delay > maxDelay {
		delay = maxDelay
	}
	return delay
}

// platformSummaryHasNewerMessage 判断平台会话摘要是否包含比本地快照更新的消息（含同毫秒不同消息 ID）。
func platformSummaryHasNewerMessage(summary domainchat.ConversationSummary, newestMsgKey string, newestSentAtMs int64) bool {
	if summary.LastMessageAt > newestSentAtMs {
		return true
	}
	if summary.LastMessageAt == newestSentAtMs && summary.LastMessageID != "" && summary.LastMessageID != newestMsgKey {
		return true
	}
	return false
}

// isTransientRecoveryError 判断错误分类是否属于允许有界自动重试的临时只读失败。
func isTransientRecoveryError(errorKind string) bool {
	switch errorKind {
	case "conversation_list_failed", "history_fetch_failed", "order_first_page_failed":
		return true
	default:
		return false
	}
}

// isTerminalOrActiveLedgerStatus 判断账本状态是否已无需重复补投。
func isTerminalOrActiveLedgerStatus(status string) bool {
	switch status {
	case db.ReplyLedgerStatusProcessing,
		db.ReplyLedgerStatusSending,
		db.ReplyLedgerStatusSent,
		db.ReplyLedgerStatusSkipped,
		db.ReplyLedgerStatusSuperseded,
		db.ReplyLedgerStatusUncertain,
		db.ReplyLedgerStatusNeedsReview:
		return true
	default:
		return false
	}
}

// isRecoveryAuthExpiredErr 根据错误文本粗略识别登录会话失效类错误。
func isRecoveryAuthExpiredErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	// text 小写化后做关键字判断。
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "session_expired") ||
		strings.Contains(text, "fail_sys_session_expired") ||
		strings.Contains(text, "not login") ||
		strings.Contains(text, "token") && strings.Contains(text, "expired")
}

// normalizeRecoveryID 去除用户或会话 ID 的空白与 @goofish 后缀。
func normalizeRecoveryID(raw string) string {
	// trimmed 保存去空白后的文本。
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "<nil>" {
		return ""
	}
	return strings.TrimSpace(strings.Split(trimmed, "@")[0])
}

// parseEnvBoolDefault 解析布尔环境变量，未设置或无效时返回默认值。
func parseEnvBoolDefault(key string, fallback bool) bool {
	// raw 是环境变量原始文本。
	raw := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	switch raw {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

// parseEnvPositiveIntDefault 解析正整数环境变量，未设置或非正整数时返回默认值。
func parseEnvPositiveIntDefault(key string, fallback int) int {
	// raw 是环境变量原始文本。
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	// value、err 保存整数解析结果。
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}

// parseEnvNonNegativeIntDefault 解析非负整数环境变量，未设置或负数时返回默认值。
func parseEnvNonNegativeIntDefault(key string, fallback int) int {
	// raw 是环境变量原始文本。
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	// value、err 保存整数解析结果。
	value, err := strconv.Atoi(raw)
	if err != nil || value < 0 {
		return fallback
	}
	return value
}
