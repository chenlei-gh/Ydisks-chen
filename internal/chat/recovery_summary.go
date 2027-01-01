package chat

import (
	"fmt"
	"strings"

	"xianyu-go/internal/db"
)

// ConversationSummary 表示从平台会话列表分页响应中提取的非敏感恢复对账摘要，不包含消息正文。
type ConversationSummary struct {
	// ChatID 是去掉 @goofish 后缀的会话标识。
	ChatID string
	// PeerID 是会话对方用户标识（已排除平台通知壳）。
	PeerID string
	// ItemID 是会话关联的商品标识。
	ItemID string
	// LastMessageID 是会话最新一条消息的平台稳定消息 ID。
	LastMessageID string
	// LastMessageSenderID 是会话最新一条消息的发送方用户标识。
	LastMessageSenderID string
	// LastMessageAt 是会话最新一条消息的 Unix 毫秒时间戳。
	LastMessageAt int64
	// ModifyTime 是平台会话最近变更的 Unix 毫秒时间戳。
	ModifyTime int64
	// UnreadCount 是平台返回的会话未读红点数（负数已归一为 0）。
	UnreadCount int
}

// ParseConversationSummaries 从 listNewestPagination 的原始 body 中提取可见会话摘要。
// 该函数只做内存解析，不写库、不返回消息正文，供断线重连补偿筛选候选会话。
func ParseConversationSummaries(myID string, body map[string]any) []ConversationSummary {
	if len(body) == 0 {
		return nil
	}
	// normalizedMyID 去除当前账号 ID 的空白与 @ 后缀，用于区分己方与对方。
	normalizedMyID := normalizeGoofishPeerID(myID)
	// items 是平台会话列表原始条目。
	items, _ := body["userConvs"].([]any)
	// summaries 保存过滤后的有效会话摘要。
	summaries := make([]ConversationSummary, 0, len(items))
	// item 是当前遍历到的会话列表项。
	for _, item := range items {
		// wrapper 是当前项的原始 map 结构。
		wrapper, _ := item.(map[string]any)
		// conv 指向真实单聊会话包裹层。
		conv := wrapper
		// nested、ok 兼容平台外层再包一层 singleChatUserConversation 的结构。
		if nested, ok := wrapper["singleChatUserConversation"].(map[string]any); ok {
			conv = nested
		}
		// visible、exists 标记平台会话是否可见；隐藏会话不参与补偿。
		if visible, exists := conv["visible"]; exists && int64Value(visible) == 0 {
			continue
		}
		// single 是会话基础信息节点。
		single, _ := conv["singleChatConversation"].(map[string]any)
		// cid 是去掉 @ 后缀的会话 ID。
		cid := normalizeGoofishPeerID(cleanNilString(single["cid"]))
		// first 是会话双方中的第一个用户 ID。
		first := normalizeGoofishPeerID(cleanNilString(single["pairFirst"]))
		// second 是会话双方中的第二个用户 ID。
		second := normalizeGoofishPeerID(cleanNilString(single["pairSecond"]))
		// ext 是会话扩展字段（含商品与通知来源）。
		ext := mapValue(single["extension"])
		if second == "0" && cleanNilString(ext["extUserId"]) != "1400" {
			continue
		}
		// peerID 确定会话对方用户 ID；忽略闲小蜜（1400）等平台系统通知壳。
		peerID := first
		if normalizedMyID != "" && first == normalizedMyID {
			peerID = second
		}
		if peerID == "0" {
			peerID = cleanNilString(ext["extUserId"])
		}
		if cid == "" || peerID == "" || peerID == "0" || peerID == "1400" {
			continue
		}
		// lastWrap 是最新消息外层包裹对象。
		lastWrap, _ := conv["lastMessage"].(map[string]any)
		// last 是最新消息实际内容对象。
		last, _ := lastWrap["message"].(map[string]any)
		if len(last) == 0 {
			continue
		}
		// lastExtension 是最新消息扩展字段，包含 senderUserId。
		lastExtension := mapValue(last["extension"])
		// modifyTime 是会话最后修改时间（Unix 毫秒）。
		modifyTime := int64Value(conv["modifyTime"])
		// lastMessageAt 是最新消息发送时间（Unix 毫秒）。
		lastMessageAt := int64Value(last["createAt"])
		if lastMessageAt <= 0 {
			lastMessageAt = modifyTime
		}
		// unreadCount 对平台红点做非负归一。
		unreadCount := int(int64Value(conv["redPoint"]))
		if unreadCount < 0 {
			unreadCount = 0
		}
		summaries = append(summaries, ConversationSummary{
			ChatID:              cid,
			PeerID:              peerID,
			ItemID:              cleanNilString(ext["itemId"]),
			LastMessageID:       cleanNilString(last["messageId"]),
			LastMessageSenderID: normalizeGoofishPeerID(cleanNilString(lastExtension["senderUserId"])),
			LastMessageAt:       lastMessageAt,
			ModifyTime:          modifyTime,
			UnreadCount:         unreadCount,
		})
	}
	return summaries
}

// ExtractHistoryMessages 将平台聊天历史页响应解析为按时间从旧到新排列的消息列表，不直接落库。
// 补偿协调器可用它识别窗口内尚未回复的连续买家消息。
func ExtractHistoryMessages(accountID, chatID, myID string, body map[string]any) []db.ChatMessage {
	// models 是平台返回的消息数组（通常按时间倒序）。
	models, _ := body["userMessageModels"].([]any)
	if len(models) == 0 {
		return nil
	}
	// normalizedChatID 去除会话 ID 的 @ 后缀。
	normalizedChatID := normalizeGoofishPeerID(chatID)
	// result 保存解析成功且按从旧到新顺序排列的消息。
	result := make([]db.ChatMessage, 0, len(models))
	// index 从数组末尾向前遍历，使输出符合时间升序。
	for index := len(models) - 1; index >= 0; index-- {
		// model 是当前消息包装对象。
		model, _ := models[index].(map[string]any)
		// msg、ok 是复用既有历史解析逻辑得到的消息结构体与成功标志。
		msg, ok := parseHistoryMessage(accountID, normalizedChatID, myID, model)
		if !ok {
			continue
		}
		result = append(result, msg)
	}
	return result
}

// normalizeGoofishPeerID 去除首尾空白、占位符和 @goofish 类域后缀。
func normalizeGoofishPeerID(raw string) string {
	// trimmed 保存去空白后的原始值。
	trimmed := strings.TrimSpace(fmt.Sprint(raw))
	if trimmed == "" || trimmed == "<nil>" {
		return ""
	}
	return strings.TrimSpace(strings.Split(trimmed, "@")[0])
}
