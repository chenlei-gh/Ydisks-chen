package adapter

import (
	"context"
	"fmt"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/engine"
)

const (
	// recoveryDiscoveryGapBuffer 是在最近可靠成功进度估算缺口之上额外回溯的余量，用于吸收进度落库与消息到达之间的时钟偏差。
	recoveryDiscoveryGapBuffer = 5 * time.Minute
	// maxRecoveryDiscoveryWindow 是消息发现回溯窗口的硬上限，防止超长离线把单轮扫描范围放大到不可控。
	maxRecoveryDiscoveryWindow = 12 * time.Hour
	// maxRecoveryNoticeRunes 是单条脱敏人工检查提示允许的最大字符数，超出部分截断以保证通知可读且不携带多余细节。
	maxRecoveryNoticeRunes = 200
	// recoveryNoticeTimeLayout 是脱敏提示中时间范围使用的本地时间格式，只到分钟以减少无关精度。
	recoveryNoticeTimeLayout = "2006-01-02 15:04"
)

// recoveryDomainLogStatusLabel 枚举补偿摘要日志中每个域可能出现的状态分类，便于检索与统计。
const (
	// recoveryLogNotScheduled 表示该域本轮未被启用或未被请求执行。
	recoveryLogNotScheduled = "not_scheduled"
	// recoveryLogCancelled 表示该域因上下文取消而未开始或中途终止。
	recoveryLogCancelled = "cancelled"
	// recoveryLogSkipped 表示该域被请求但未实际执行，或因连接代次变化被新代次接管而放弃本轮结果。
	recoveryLogSkipped = "skipped"
)

// recoveryDiscoveryWindow 根据最近可靠成功进度估算断线缺口，返回本轮消息发现回溯窗口以及该窗口是否被上限截断：
// 缺口加 5 分钟余量后夹在 [base, cap] 之间，cap 取 12h 与 base 中较大者；没有可用锚点、缺口非正或时钟回拨时退回 base（即自动回复时效窗口）。
// base 为配置的自动回复时效窗口，同时作为发现窗口的下限与上限下限，保证发现范围永不小于可回复范围，
// 也不会在 base 大于 12h 时把发现范围缩到比可回复范围更小。capped 为 true 表示真实缺口已超出扫描上限，更早的消息本轮不会被扫描。
func recoveryDiscoveryWindow(base time.Duration, checkpoint db.AccountRecoveryState, now time.Time) (time.Duration, bool) {
	if base <= 0 {
		base = time.Duration(defaultRecoveryWindowMinutes) * time.Minute
	}
	// cap 是发现窗口上限；自动回复时效配置超过 12h 时必须以配置为准，否则发现范围会小于可回复范围。
	cap := maxRecoveryDiscoveryWindow
	if base > cap {
		cap = base
	}
	// anchorUnix 优先取最近消息对账成功时间，其次取最近 WS 健康时间；两者皆无则视为无可信缺口。
	anchorUnix := checkpoint.LastMessageReconciledAtUnix
	if anchorUnix <= 0 {
		anchorUnix = checkpoint.LastWSHealthyAtUnix
	}
	if anchorUnix <= 0 {
		return base, false
	}
	// gap 是当前时刻与锚点之间的断线缺口；非正值意味着进度已覆盖到当前，无需扩大发现范围。
	gap := now.Sub(time.Unix(anchorUnix, 0))
	if gap <= 0 {
		return base, false
	}
	// discovery 是加入余量后的候选发现窗口。
	discovery := gap + recoveryDiscoveryGapBuffer
	if discovery < base {
		return base, false
	}
	if discovery > cap {
		return cap, true
	}
	return discovery, false
}

// loadRecoveryCheckpoint 读取账号持久化恢复进度作为缺口估算锚点；仓储缺失或读取失败时返回零值并退回基础窗口，不阻断本轮恢复。
// 必须在 RecordWSHealthy 之前调用，否则回退锚点会被本轮刷新为“现在”而丢失真实断线缺口。
func (c *RecoveryCoordinator) loadRecoveryCheckpoint(ctx context.Context, cookieID string) db.AccountRecoveryState {
	if c == nil || c.deps.Store == nil {
		return db.AccountRecoveryState{}
	}
	// checkpoint、err 读取进度快照；错误只记录脱敏分类，不输出可能携带敏感信息的原始报错。
	checkpoint, err := c.deps.Store.GetState(ctx, cookieID)
	if err != nil {
		c.logger.Warn("读取账号恢复进度失败，退回基础发现窗口", "account", cookieID, "error_kind", "checkpoint_read_error")
		return db.AccountRecoveryState{}
	}
	return checkpoint
}

// recoveryDomainLogStatus 把单个补偿域的执行结果映射为摘要日志使用的独立状态分类：
// 未启用或未请求为 not_scheduled；未执行或被中断时按是否取消分为 cancelled / skipped；
// 已执行但因取消导致失败记为 cancelled；其余直接沿用域状态（ok / partial / failed / risk_paused / auth_expired）。
// cancelled 由调用方传入 ctx.Err() != nil，用于区分“用户或生命周期取消”与“连接代次变化被接管”两类中断。
func recoveryDomainLogStatus(enabled, requested bool, outcome domainOutcome, cancelled bool) string {
	if !enabled || !requested {
		return recoveryLogNotScheduled
	}
	if !outcome.executed || outcome.interrupted {
		if cancelled {
			return recoveryLogCancelled
		}
		return recoveryLogSkipped
	}
	if cancelled && outcome.status == db.RecoveryStatusFailed {
		return recoveryLogCancelled
	}
	return outcome.status
}

// truncateRecoveryNotice 按 rune 截断脱敏提示正文到上限，并在截断时追加省略号，避免多字节字符被切坏或通知过长。
func truncateRecoveryNotice(text string) string {
	// runes 保存提示正文的字符切片。
	runes := []rune(text)
	if len(runes) <= maxRecoveryNoticeRunes {
		return text
	}
	return string(runes[:maxRecoveryNoticeRunes]) + "…"
}

// notifyDiscoveryCapped 在发现窗口被上限截断时发送一条脱敏提示：真实断线缺口超过单轮可扫描范围，更早的消息本轮不会被扫描，
// 需要人工核对。连接已断开、已取消或代次变化时静默跳过，避免旧任务干扰新连接。正文只含回溯小时数，不含任何会话或消息细节。
func (c *RecoveryCoordinator) notifyDiscoveryCapped(ctx context.Context, cookieID string, runGen uint64, inst RecoveryAccountInstance, window time.Duration) {
	if c.deps.Notifier == nil || ctx.Err() != nil || inst == nil || !inst.AutomationReady() || c.isGenerationReplaced(cookieID, inst, runGen) {
		return
	}
	// hours 是发现窗口截断到整小时后的回溯范围，向下取整保证不夸大实际扫描范围。
	hours := int(window / time.Hour)
	// body 只说明扫描范围与未覆盖事实，不携带会话、买家、商品标识或消息正文。
	body := fmt.Sprintf("断线时间超过单轮可扫描范围，本次仅回溯最近 %d 小时的消息，更早的消息未被扫描，请人工核对。", hours)
	c.deps.Notifier.NotifyAccountAlert(cookieID, engine.AlertLevelWarn, "恢复发现超长断线，部分历史消息未扫描", truncateRecoveryNotice(body))
}
