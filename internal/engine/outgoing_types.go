package engine

import (
	"context"
	"fmt"
	"strings"
)

// OutgoingChatMessage 描述一条成功发出的聊天消息观察。
// 它同时供自动化回显确认和聊天历史旁路落库使用；持久化错误不能改写已经由发送层判定的外部结果。
type OutgoingChatMessage struct {
	// AccountID 是发出该消息的本地账号标识。
	AccountID string
	// ChatID 是目标平台会话标识。
	ChatID string
	// BuyerID 是会话对端用户标识。
	BuyerID string
	// Text 是文本消息正文；非文本消息可为空。
	Text string
	// RequestID 是发送请求使用的 mid；只有发送响应回调携带该值时才用于精确唤醒对应等待器。
	RequestID string
	// MessageKey 是用于幂等去重的消息键。
	MessageKey string
	// MessageType 是出站消息的展示类型；空值兼容历史文本观察。
	MessageType string
	// Content 是非文本消息的规范展示正文；文本观察可继续使用 Text。
	Content string
	// ObservedAt 是本进程确认平台消息或接纳跨端回显的 Unix 毫秒时间，用于和本地会话删除排序。
	ObservedAt int64
	// Origin 标识出站消息的来源分类，供下游旁路决定是否写入 AI 上下文或触发人工接管：
	// local 表示本进程 Web 人工或 AI 回复（已有独立历史写入路径，不得重复写入），
	// automation 表示本进程自动化发卡或模板（只能写安全摘要），
	// external 表示卖家在官方手机等外部客户端发出的人工消息（可按开关写入历史并接管），
	// 空值表示历史调用方未分类，下游必须按不写入、不接管处理。
	Origin string
	// DirectObservation 为 true 表示这条观察来自本进程发送路径在平台确认后的直接旁路，而非 WebSocket 回显。
	// 同一条本进程消息通常会被直接旁路和推送回显各观察一次；下游据此保证自动化摘要只写一次，
	// 并保证只有回显观察（false）才可能被当作卖家手机人工消息。
	DirectObservation bool
	// PlatformCreatedAt 是平台为该消息记录的创建 Unix 毫秒时间；0 表示平台未提供或无法解析。
	// 它只用于区分实时回显与历史回放，不参与持久化，也不得用于覆盖本地 ObservedAt。
	PlatformCreatedAt int64
}

// 出站消息来源分类常量。它们只用于本进程内的旁路观察，不持久化、不进入平台报文。
const (
	// OutgoingOriginLocal 表示本进程发出的 Web 人工回复或 AI 自动回复。
	OutgoingOriginLocal = "local"
	// OutgoingOriginAutomation 表示本进程自动化中心发出的发卡或发货模板消息。
	OutgoingOriginAutomation = "automation"
	// OutgoingOriginExternal 表示卖家在官方手机等外部客户端发出、经 WebSocket 回显被本进程观察到的消息。
	OutgoingOriginExternal = "external"
	// OutgoingOriginHistoryReplay 表示重连或同步时重复到达的历史回显，不得触发任何上下文写入或接管。
	OutgoingOriginHistoryReplay = "history_replay"
)

// outgoingChatHandler 用于通知可选业务适配器接收出站聊天观察。
type outgoingChatHandler interface {
	// HandleOutgoingChatMessage 处理一条出站聊天消息观察；返回错误只记告警，不影响主发送或接收循环。
	HandleOutgoingChatMessage(ctx context.Context, message OutgoingChatMessage) error
}

// extractPlatformMessageCreatedAtMillis 把平台消息信封中的创建时间字段归一化为 Unix 毫秒。
// m1 是已解密的消息信封主体；平台字段 5 可能是秒或毫秒的数字串，缺省或无法解析时返回 0。
// 本函数只做纯解析，不读取时钟以外的任何外部状态。
func extractPlatformMessageCreatedAtMillis(m1 map[string]any) int64 {
	if m1 == nil {
		return 0
	}
	// raw 是字段 5 的原始文本；平台可能以数字或字符串形式返回。
	raw := strings.TrimSpace(toString(m1["5"]))
	if raw == "" || raw == "<nil>" {
		return 0
	}
	// parsed 是十进制解析后的时间值；解析失败说明平台使用了非数字格式，直接视为缺失。
	var parsed int64
	// err 保存十进制时间戳解析错误，解析失败时按缺失处理。
	if _, err := fmt.Sscanf(raw, "%d", &parsed); err != nil || parsed <= 0 {
		return 0
	}
	// 十位及以下按秒处理，更大值按毫秒处理；与闲鱼 MTOP 时间字段的通用约定一致。
	if parsed < 100000000000 {
		parsed *= 1000
	}
	return parsed
}
