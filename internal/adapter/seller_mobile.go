package adapter

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	chatapp "xianyu-go/internal/application/chat"
	"xianyu-go/internal/db"
)

// EnvSellerMobileTakeoverEnabled 是控制卖家手机人工消息是否自动接管会话的环境变量名；默认关闭。
const EnvSellerMobileTakeoverEnabled = "SELLER_MOBILE_TAKEOVER_ENABLED"

// sellerMobileContextTimeout 限制单条卖家手机消息的 AI 历史写入与接管切换的最长数据库等待时间。
// 它是独立于 WebSocket 接收循环的有界预算，避免慢查询拖住后续消息分发。
const sellerMobileContextTimeout = 5 * time.Second

// SellerMobileTakeoverEnabledFromEnv 读取 SELLER_MOBILE_TAKEOVER_ENABLED；未设置或无法识别时默认关闭。
// 只有显式的 1/true/yes/on（大小写不敏感）才开启自动人工接管，避免误配置导致 AI 回复被意外暂停。
// 环境变量只允许在适配器层读取；应用服务和数据库层不得直接访问进程环境。
func SellerMobileTakeoverEnabledFromEnv() bool {
	// raw 是环境变量原始文本，未设置时为空。
	raw := strings.ToLower(strings.TrimSpace(os.Getenv(EnvSellerMobileTakeoverEnabled)))
	switch raw {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// sellerContextSession 是卖家侧 AI 上下文写入所需的已校验会话作用域。
// 它只包含非敏感标识：本地用户主键用于归属校验，其余字段用于定位 ai_conversations 的作用域。
type sellerContextSession struct {
	// ownerID 是账号所属的本地用户主键，只读取自 cookies.user_id，不解密任何凭证。
	ownerID int64
	// buyerID 是本地会话记录的平台买家标识。
	buyerID string
	// itemID 是本地会话绑定的商品标识。
	itemID string
}

// resolveSellerContextSession 解析并校验一条卖家侧出站消息的 AI 上下文写入作用域。
// ctx 是调用方给定的有界上下文；accountID 是本地账号标识；chatID 是平台会话标识。
// 返回的 ok 为 false 表示该消息不应写入卖家 AI 上下文（账号不存在、会话不存在、买家角色或商品/对端缺失），此时 err 为 nil。
// 只有真正的查询失败才同时返回 err；本方法不读取或解密 Cookie、Token。
func (a *Adapter) resolveSellerContextSession(ctx context.Context, accountID, chatID string) (sellerContextSession, bool, error) {
	if a == nil || a.store == nil || a.store.AIReply == nil || a.store.Cookies == nil || a.store.Chats == nil {
		return sellerContextSession{}, false, chatapp.ErrSellerMobileContextUnavailable
	}
	if strings.TrimSpace(accountID) == "" || strings.TrimSpace(chatID) == "" {
		return sellerContextSession{}, false, nil
	}
	// recordCtx 为本次数据库访问提供独立的有界窗口，不继承接收循环的无限生命周期。
	recordCtx, cancel := context.WithTimeout(ctx, sellerMobileContextTimeout)
	defer cancel()
	// ownerID 是账号所属的本地用户主键；只读取 user_id，不解密 Cookie、Token 或登录秘密。
	ownerID, ownerErr := a.store.Cookies.GetOwnerID(recordCtx, accountID)
	if ownerErr != nil {
		if errors.Is(ownerErr, db.ErrNotFound) {
			return sellerContextSession{}, false, nil
		}
		return sellerContextSession{}, false, ownerErr
	}
	// storedSession 是本地权威会话事实，用于校验商品、对端身份和角色；找不到会话时无法安全写入历史。
	storedSession, sessionErr := a.store.Chats.FindSession(recordCtx, ownerID, accountID, chatID)
	if errors.Is(sessionErr, db.ErrNotFound) {
		return sellerContextSession{}, false, nil
	}
	if sessionErr != nil {
		return sellerContextSession{}, false, sessionErr
	}
	if storedSession == nil {
		return sellerContextSession{}, false, nil
	}
	// 买家角色的会话由独立的采购助手状态机管理；卖家侧出站消息不得写入卖家 AI 上下文，也不得触发卖家侧人工接管。
	if strings.TrimSpace(storedSession.AccountRole) == "buyer" {
		return sellerContextSession{}, false, nil
	}
	// 商品或对端身份缺失时无法定位 AI 历史的作用域，按既有 Web 人工回复的规则拒绝写入。
	if storedSession.ItemID == "" || storedSession.BuyerID == "" {
		return sellerContextSession{}, false, nil
	}
	return sellerContextSession{ownerID: ownerID, buyerID: storedSession.BuyerID, itemID: storedSession.ItemID}, true, nil
}

// RecordSellerMobileReply 把一条已确认来源为卖家手机的人工文字回复写入 AI 会话历史，并按配置切换人工接管。
// reply 是引擎已完成来源分类的自身回显；写入失败只返回错误供告警，绝不改变已经由平台确认的发送结果。
// 接管只在 SELLER_MOBILE_TAKEOVER_ENABLED 显式开启且会话仍处于自动回复时执行；买家协会会话和缺失会话不写入、不接管。
func (a *Adapter) RecordSellerMobileReply(ctx context.Context, reply chatapp.SellerMobileReply) error {
	// text 是去除首尾空白后的人工回复正文；空文本不是有效的人工回复。
	text := strings.TrimSpace(reply.Text)
	if text == "" {
		return nil
	}
	// scope 是已通过归属、角色和商品校验的写入作用域；ok 为 false 时静默跳过。
	scope, ok, err := a.resolveSellerContextSession(ctx, reply.AccountID, reply.ChatID)
	if err != nil || !ok {
		return err
	}
	// recordCtx 为历史追加与随后的模式切换提供同一个有界窗口。
	recordCtx, cancel := context.WithTimeout(ctx, sellerMobileContextTimeout)
	defer cancel()
	// historyErr 保存 AI 历史追加错误；失败只返回给调用方记告警，不影响消息本身的状态。
	if historyErr := a.store.AIReply.AddSellerMobileConversation(recordCtx, reply.AccountID, reply.ChatID, scope.buyerID, scope.itemID, text); historyErr != nil {
		return historyErr
	}
	if !a.sellerMobileTakeover {
		return nil
	}
	// 接管只在会话仍处于 auto 时执行；已是 manual 的会话不重复递增 reply_gate_version，避免打断用户显式恢复自动的操作。
	// allowed、modeErr 保存当前是否允许自动回复；查询失败时保持关闭接管，不猜测会话状态。
	allowed, modeErr := a.store.Chats.IsAutoReplyAllowed(recordCtx, reply.AccountID, reply.ChatID)
	if modeErr != nil {
		return modeErr
	}
	if !allowed {
		return nil
	}
	return a.store.Chats.SetAutoReplyMode(recordCtx, scope.ownerID, reply.AccountID, reply.ChatID, "manual")
}

// recordAutomationReplySummary 把一条本进程自动化出站消息的安全摘要写入 AI 会话历史，绝不写入原文。
// 自动化发卡或发货模板的原文可能含卡密等敏感内容，因此这里只写入固定摘要。
// accountID 和 chatID 定位作用域；买家协会会话和缺失会话不写入。返回的错误同样只用于告警。
func (a *Adapter) recordAutomationReplySummary(ctx context.Context, accountID, chatID string) error {
	// scope 是已通过归属、角色和商品校验的写入作用域；ok 为 false 时静默跳过。
	scope, ok, err := a.resolveSellerContextSession(ctx, accountID, chatID)
	if err != nil || !ok {
		return err
	}
	// recordCtx 为摘要追加提供独立的有界窗口。
	recordCtx, cancel := context.WithTimeout(ctx, sellerMobileContextTimeout)
	defer cancel()
	return a.store.AIReply.AddAutomationConversationSummary(recordCtx, accountID, chatID, scope.buyerID, scope.itemID)
}

// logSellerMobileContextFailure 以脱敏方式记录卖家手机上下文写入失败；不记录消息正文、凭证或 Token。
// accountID 和 chatID 只用于关联告警；err 是需要告警的失败原因。
func (a *Adapter) logSellerMobileContextFailure(accountID, chatID string, err error) {
	if a == nil || a.logger == nil || err == nil {
		return
	}
	a.logger.Warn("记录卖家手机人工回复到 AI 上下文失败", "account", accountID, "chat_id", chatID, "err", err)
}

// logAutomationSummaryFailure 以脱敏方式记录自动化摘要写入失败；不记录消息正文。
// accountID 和 chatID 只用于关联告警；err 是需要告警的失败原因。
func (a *Adapter) logAutomationSummaryFailure(accountID, chatID string, err error) {
	if a == nil || a.logger == nil || err == nil {
		return
	}
	a.logger.Warn("记录自动化出站消息摘要到 AI 上下文失败", "account", accountID, "chat_id", chatID, "err", err)
}
