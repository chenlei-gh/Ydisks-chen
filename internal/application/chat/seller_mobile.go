package chat

import "errors"

// ErrSellerMobileContextUnavailable 表示卖家手机人工消息的 AI 上下文写入所需的持久化端口尚未装配。
var ErrSellerMobileContextUnavailable = errors.New("卖家手机消息上下文记录服务未启用")

// SellerMobileReply 是一条已确认由卖家在官方手机客户端发出、需要进入 AI 上下文的人工文字回复。
// 它只携带非敏感的会话标识和消息正文，不含凭证、Cookie 或 Token。
type SellerMobileReply struct {
	// AccountID 是消息所属的本地账号标识（cookie_id）。
	AccountID string
	// ChatID 是已去除闲鱼协议后缀的平台会话标识。
	ChatID string
	// BuyerID 是平台侧买家标识；它可能是本地会话尚未确认的对端身份，写入历史时以本地会话为准。
	BuyerID string
	// Text 是已去除首尾空白的人工回复正文。
	Text string
	// MessageKey 是平台为该消息分配的 PNM 标识，只用于日志关联，不写入 AI 历史。
	MessageKey string
}
