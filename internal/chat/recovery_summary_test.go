package chat

import (
	"encoding/base64"
	"encoding/json"
	"testing"
)

// TestParseConversationSummaries 验证可见会话摘要提取、@goofish 去后缀、通知壳及隐藏会话过滤。
func TestParseConversationSummaries(t *testing.T) {
	// body 构造覆盖正常嵌套会话、隐藏会话、空壳会话、闲小蜜会话和负数红点的响应。
	body := map[string]any{
		"userConvs": []any{
			map[string]any{
				"singleChatUserConversation": map[string]any{
					"visible":    int64(1),
					"modifyTime": int64(1700000002000),
					"redPoint":   int64(2),
					"singleChatConversation": map[string]any{
						"cid":        "chat-1@goofish",
						"pairFirst":  "seller-1@goofish",
						"pairSecond": "buyer-1@goofish",
						"extension": map[string]any{
							"itemId": "item-100",
						},
					},
					"lastMessage": map[string]any{
						"message": map[string]any{
							"messageId": "msg-2",
							"createAt":  int64(1700000001500),
							"extension": map[string]any{
								"senderUserId": "buyer-1@goofish",
							},
						},
					},
				},
			},
			map[string]any{
				"visible": int64(0),
				"singleChatConversation": map[string]any{
					"cid":        "chat-hidden@goofish",
					"pairFirst":  "seller-1@goofish",
					"pairSecond": "buyer-2@goofish",
				},
				"lastMessage": map[string]any{
					"message": map[string]any{"messageId": "msg-h"},
				},
			},
			map[string]any{
				"singleChatConversation": map[string]any{
					"cid":        "chat-empty@goofish",
					"pairFirst":  "seller-1@goofish",
					"pairSecond": "buyer-3@goofish",
				},
				"lastMessage": map[string]any{},
			},
			map[string]any{
				"singleChatConversation": map[string]any{
					"cid":        "chat-sys@goofish",
					"pairFirst":  "seller-1@goofish",
					"pairSecond": "0",
					"extension":  map[string]any{"extUserId": "1400"},
				},
				"lastMessage": map[string]any{
					"message": map[string]any{"messageId": "msg-sys"},
				},
			},
			map[string]any{
				"modifyTime": int64(1700000000000),
				"redPoint":   int64(-3),
				"singleChatConversation": map[string]any{
					"cid":        "chat-2",
					"pairFirst":  "buyer-4@goofish",
					"pairSecond": "seller-1@goofish",
					"extension":  map[string]any{"itemId": "item-200"},
				},
				"lastMessage": map[string]any{
					"message": map[string]any{
						"messageId": "msg-9",
						"extension": map[string]any{"senderUserId": "seller-1@goofish"},
					},
				},
			},
		},
	}

	// summaries 是解析得到的可见普通会话摘要。
	summaries := ParseConversationSummaries("seller-1", body)
	if len(summaries) != 2 {
		t.Fatalf("期望 2 条摘要，实际得到 %d: %+v", len(summaries), summaries)
	}
	if summaries[0].ChatID != "chat-1" || summaries[0].PeerID != "buyer-1" || summaries[0].ItemID != "item-100" {
		t.Fatalf("首条摘要标识不符: %+v", summaries[0])
	}
	if summaries[0].LastMessageID != "msg-2" || summaries[0].LastMessageSenderID != "buyer-1" || summaries[0].LastMessageAt != 1700000001500 || summaries[0].UnreadCount != 2 {
		t.Fatalf("首条摘要消息元数据不符: %+v", summaries[0])
	}
	if summaries[1].ChatID != "chat-2" || summaries[1].PeerID != "buyer-4" || summaries[1].LastMessageSenderID != "seller-1" || summaries[1].LastMessageAt != 1700000000000 || summaries[1].UnreadCount != 0 {
		t.Fatalf("第二条摘要不符: %+v", summaries[1])
	}
}

// TestExtractHistoryMessagesOrdersChronologically 验证历史消息按从旧到新顺序返回并正确识别收发方向。
func TestExtractHistoryMessagesOrdersChronologically(t *testing.T) {
	// encodeText 构造闲鱼历史接口使用的 base64 自定义文本载荷。
	encodeText := func(text string) string {
		// raw 保存序列化后的 JSON 字节。
		raw, _ := json.Marshal(map[string]any{"text": map[string]any{"text": text}})
		return base64.StdEncoding.EncodeToString(raw)
	}
	// body 模拟平台倒序返回两条消息（新消息在前）。
	body := map[string]any{
		"userMessageModels": []any{
			map[string]any{
				"message": map[string]any{
					"messageId": "m-new",
					"createAt":  int64(2000),
					"extension": map[string]any{"senderUserId": "seller-1@goofish"},
					"content":   map[string]any{"custom": map[string]any{"data": encodeText("好的")}},
				},
			},
			map[string]any{
				"message": map[string]any{
					"messageId": "m-old",
					"createAt":  int64(1000),
					"extension": map[string]any{"senderUserId": "buyer-1@goofish"},
					"content":   map[string]any{"custom": map[string]any{"data": encodeText("还在吗")}},
				},
			},
		},
	}

	// msgs 是按时间升序返回的消息列表。
	msgs := ExtractHistoryMessages("acc-1", "chat-1@goofish", "seller-1", body)
	if len(msgs) != 2 {
		t.Fatalf("期望 2 条消息，实际得到 %d", len(msgs))
	}
	if msgs[0].MessageKey != "m-old" || msgs[0].Direction != "incoming" || msgs[0].ChatID != "chat-1" {
		t.Fatalf("首条旧消息解析错误: %+v", msgs[0])
	}
	if msgs[1].MessageKey != "m-new" || msgs[1].Direction != "outgoing" {
		t.Fatalf("第二条新消息解析错误: %+v", msgs[1])
	}
}
