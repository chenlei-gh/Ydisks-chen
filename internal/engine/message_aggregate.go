package engine

import (
	"fmt"
	"log/slog"
	"strings"
	"unicode/utf8"
)

// ChatMessagePart 保存聚合窗口内单条原始消息的不可变明细，供下游按到达顺序复查。
// 它不携带 Cookie 等凭证；Raw 只引用原始解密帧，任何读取方都不得在锁外改写它。
type ChatMessagePart struct {
	// Text 是该条消息的买家文本；图片消息可能没有文本而为空串。
	Text string
	// MessageID 是该条消息的平台消息标识，用于预算作用域与已读上报定位。
	MessageID string
	// ObservedAt 是分发器接纳该条消息的 Unix 毫秒时间，单条内保持不变。
	ObservedAt int64
	// Raw 是该条消息解密后的完整帧，图片提取与协议复查只能读它。
	Raw map[string]any
}

// aggregateImagePlaceholderFormat 是窗口内含多张图片时追加的占位行模板：
// %d 是本窗口内除最新一张外未被读取的图片张数，用来禁止模型猜测未读取图片的内容。
const aggregateImagePlaceholderFormat = "[买家另发送了 %d 张图片，系统只读取最新一张]"

// windowRuneCount 统计一批消息文本的 rune 总数（不含换行分隔与图片占位行），
// 供聚合窗口上限判定使用；messages 是窗口内按到达顺序累积的消息，调用方必须持有聚合锁。
func windowRuneCount(messages []ChatMessage) int {
	// total 是窗口内已累积文本的 rune 累计值。
	total := 0
	// message 是当前遍历的一条窗口内消息。
	for _, message := range messages {
		total += utf8.RuneCountInString(message.Text)
	}
	return total
}

// takeAggregateBatch 从按到达顺序排列的候选消息中切出下一批可投递消息：
// 取满足条数与 rune 上限的最长前缀，至少返回一条，剩余部分留给下一轮，绝不丢弃任何消息。
// 调用方必须持有聚合锁，并且只能在此做纯内存切分。
func takeAggregateBatch(messages []ChatMessage) []ChatMessage {
	if len(messages) == 0 {
		return nil
	}
	// taken 是本批已经纳入的消息条数；第一条无条件纳入，保证超大单条也不会被丢弃。
	taken := 1
	// runes 是本批已纳入文本的 rune 累计值。
	runes := utf8.RuneCountInString(messages[0].Text)
	// 尚未到达条数上限且仍有候选时，继续尝试把下一条纳入本批。
	for taken < len(messages) && taken < MessageAggregateMaxParts {
		// nextRunes 是把下一条纳入本批后的 rune 累计值。
		nextRunes := runes + utf8.RuneCountInString(messages[taken].Text)
		if nextRunes > MessageAggregateMaxRunes {
			break
		}
		runes = nextRunes
		taken++
	}
	return messages[:taken]
}

// pickWindowField 按到达顺序确定窗口内某个身份字段的最终取值：取第一条非空值，
// 后续出现不同的非空值时记录 Warn 但仍以第一条为准。
// field 是诊断用字段名，chatID 用于定位会话；日志只输出字段名不输出字段值，避免泄露买家身份或凭证。
func pickWindowField(selected, candidate, field, chatID string, logger *slog.Logger) string {
	// trimmed 是候选值去除首尾空白后的形式；空值不参与一致性判断。
	trimmed := strings.TrimSpace(candidate)
	if trimmed == "" {
		return selected
	}
	if strings.TrimSpace(selected) == "" {
		return candidate
	}
	if strings.TrimSpace(selected) != trimmed && logger != nil {
		logger.Warn("聚合窗口内字段不一致，以第一条为准", "chat_id", chatID, "field", field)
	}
	return selected
}

// aggregateWindowMessages 把同一窗口内按到达顺序累积的消息合并成一条对外投递消息。
// 口径：文本按到达顺序以换行连接；MessageID 与 Raw 取最后一条（图片提取只读最新一张）；
// ObservedAt 取最早一条，保守避免聚合消息被判定为晚于会话删除动作；
// 发送者与商品标识取第一条非空值，窗口内不一致时记 Warn 并以第一条为准。
// logger 只用于记录字段不一致诊断；调用方必须持有聚合锁，且不得在此执行任何 I/O。
func aggregateWindowMessages(messages []ChatMessage, logger *slog.Logger) ChatMessage {
	// aggregate 是合并后的对外消息；第一条消息提供会话与账号等稳定身份。
	aggregate := messages[0]
	// parts 保存窗口内每条原始消息的明细，长度等于窗口内消息条数。
	parts := make([]ChatMessagePart, 0, len(messages))
	// texts 保存窗口内非空文本，用于按到达顺序拼接，避免图片消息产生空行。
	texts := make([]string, 0, len(messages))
	// earliest 是窗口内最早的接纳时间；0 视为最早，保持保守排序语义。
	earliest := messages[0].ObservedAt
	// imageCount 统计窗口内被平台标记为图片的消息条数。
	imageCount := 0
	// senderUserID、senderName、itemID、accountID、cookieStr 保存已选定的第一条非空身份字段。
	senderUserID, senderName, itemID, accountID, cookieStr := "", "", "", "", ""
	// message 是当前遍历的一条窗口内消息；index 是它在窗口内的到达序号。
	for index, message := range messages {
		parts = append(parts, ChatMessagePart{
			Text:       message.Text,
			MessageID:  message.MessageID,
			ObservedAt: message.ObservedAt,
			Raw:        message.Raw,
		})
		if strings.TrimSpace(message.Text) != "" {
			texts = append(texts, message.Text)
		}
		if index > 0 && message.ObservedAt < earliest {
			earliest = message.ObservedAt
		}
		if isBuyerImageMessage(message) {
			imageCount++
		}
		senderUserID = pickWindowField(senderUserID, message.SenderUserID, "sender_user_id", aggregate.ChatID, logger)
		senderName = pickWindowField(senderName, message.SenderName, "sender_name", aggregate.ChatID, logger)
		itemID = pickWindowField(itemID, message.ItemID, "item_id", aggregate.ChatID, logger)
		accountID = pickWindowField(accountID, message.AccountID, "account_id", aggregate.ChatID, logger)
		cookieStr = pickWindowField(cookieStr, message.CookieStr, "cookie", aggregate.ChatID, logger)
	}
	// last 是窗口内最后一条消息；MessageID 与 Raw 必须取它，保持图片与预算作用域口径。
	last := messages[len(messages)-1]
	aggregate.Text = strings.Join(texts, "\n")
	if imageCount > 1 {
		// placeholder 提示模型本窗口还有多少张图片未被读取，禁止猜测其内容。
		placeholder := fmt.Sprintf(aggregateImagePlaceholderFormat, imageCount-1)
		if aggregate.Text == "" {
			aggregate.Text = placeholder
		} else {
			aggregate.Text += "\n" + placeholder
		}
	}
	aggregate.MessageID = last.MessageID
	aggregate.Raw = last.Raw
	aggregate.ObservedAt = earliest
	aggregate.SenderUserID = senderUserID
	aggregate.SenderName = senderName
	aggregate.ItemID = itemID
	aggregate.AccountID = accountID
	aggregate.CookieStr = cookieStr
	aggregate.Parts = parts
	return aggregate
}
