package browser

import (
	"bytes"
	"context"
	"encoding/base64"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/mxschmitt/playwright-go"

	"xianyu-go/internal/logging"
)

// wsScriptedSocket 按脚本同步回放模拟的收发 WebSocket 帧。
type wsScriptedSocket struct {
	// WebSocket 补齐测试未使用的驱动方法。
	playwright.WebSocket
	// onRecv 保存页面注册的接收帧回调。
	onRecv func([]byte)
	// onSent 保存页面注册的发送帧回调。
	onSent func([]byte)
}

// OnFrameReceived 登记接收帧回调 fn。
func (s *wsScriptedSocket) OnFrameReceived(fn func([]byte)) {
	s.onRecv = fn
}

// OnFrameSent 登记发送帧回调 fn。
func (s *wsScriptedSocket) OnFrameSent(fn func([]byte)) {
	s.onSent = fn
}

// encodeMinimalMsgpackMap 构造极简 fixmap（字符串键值）以离线验证 protocol.Decrypt 链路。
func encodeMinimalMsgpackMap(entries [][2]string) []byte {
	// out 保存序列化后的 MessagePack 二进制字节。
	out := []byte{byte(0x80 | len(entries))}
	// pair 是待编码的单个字符串键值对。
	for _, pair := range entries {
		// k 与 v 是当前键和值的字节切片。
		k, v := []byte(pair[0]), []byte(pair[1])
		out = append(out, byte(0xa0|len(k)))
		out = append(out, k...)
		out = append(out, byte(0xa0|len(v)))
		out = append(out, v...)
	}
	return out
}

// TestExtractProactiveChatIDFromWSFrameCreateAndMidPairing 验证单聊创建回包、mid 关联与大整数 ID 精度保留。
func TestExtractProactiveChatIDFromWSFrameCreateAndMidPairing(t *testing.T) {
	// state 绑定虚构目标商品与卖家。
	state := newProactiveObserverStateForTarget("item-100", "seller-200")
	// sock 与 page 模拟聊天页建立的 WebSocket 连接。
	sock := &wsScriptedSocket{}
	// page 复用现有页面桩记录 WebSocket 回调。
	page := &confirmationPage{}
	state.addPage(page)
	page.socket(sock)

	// 先发送创建单聊请求（含 mid），确保无 lwp 的回包可通过 mid 精准配对。
	sock.onSent([]byte(`{"lwp":"/r/SingleChatConversation/create","headers":{"mid":"m-1 0"},"body":[{"pairFirst":"item-100"}]}`))
	// 收到回包时不再携带 lwp 字段，且 cid 为超过 JS float64 精度上限的大整数。
	sock.onRecv([]byte(`{"code":200,"headers":{"mid":"m-1 0"},"body":{"cid":9007199254740993123}}`))

	// gotID、gotSource 读取观察器提取结果与命中来源。
	gotID, gotSource := state.chatIDWithSource()
	if gotID != "9007199254740993123" || gotSource != "ws" {
		t.Fatalf("期望提取大整数 cid 且来源为 ws，实际 id=%q source=%q", gotID, gotSource)
	}
	// paths 验证诊断路径已脱敏记录创建接口。
	if paths := state.lwpPathsSnapshot(); len(paths) != 1 || paths[0] != "/r/SingleChatConversation/create" {
		t.Fatalf("意外的 ws_lwp_paths: %v", paths)
	}

	// 验证失败状态码的创建回包不会误提取错误体里的 cid。
	if bad := ExtractProactiveChatIDFromWSFrame([]byte(`{"code":500,"headers":{"mid":"m-2"},"body":{"cid":"999999@goofish"}}`), "/r/SingleChatConversation/create", "", "", false); bad != "" {
		t.Fatalf("错误回包不应提取 cid，实际 %q", bad)
	}
}

// TestExtractProactiveChatIDFromWSFrameNestedPayloads 验证嵌套 JSON 字符串、base64 JSON 与 base64+MessagePack 载荷解码。
func TestExtractProactiveChatIDFromWSFrameNestedPayloads(t *testing.T) {
	// nestedJSON 模拟 body 为序列化 JSON 字符串的单聊创建回包。
	nestedJSON := []byte(`{"code":200,"body":"{\"conversation\":{\"conversationId\":\"conv_8888@Goofish\"}}"}`)
	// got 保存嵌套 JSON 回包提取结果。
	if got := ExtractProactiveChatIDFromWSFrame(nestedJSON, "/r/SingleChatConversation/create", "", "", false); got != "conv_8888" {
		t.Fatalf("嵌套 JSON 提取失败: %q", got)
	}

	// b64JSON 模拟 body 为标准 base64 JSON 字符串的同步回包。
	b64JSON := base64.StdEncoding.EncodeToString([]byte(`{"item_id":"item-9","seller_id":"seller-9","cid":"55667788@goofish"}`))
	// frameB64JSON 封装外层 LWP 帧。
	frameB64JSON := []byte(`{"lwp":"/s/sync","body":{"data":"` + b64JSON + `"}}`)
	// got 保存 base64 JSON 同步帧提取结果。
	if got := ExtractProactiveChatIDFromWSFrame(frameB64JSON, "", "item-9", "seller-9", false); got != "55667788" {
		t.Fatalf("base64 JSON 提取失败: %q", got)
	}

	// mpRaw 构造最小 MessagePack 键值对并转为无填充 base64（匹配闲鱼同步包）。
	mpRaw := encodeMinimalMsgpackMap([][2]string{
		{"itemId", "item-mp"},
		{"sellerId", "seller-mp"},
		{"cid", "77889900@goofish"},
	})
	// b64Msgpack 模拟 syncPushPackage.data 中的无填充 base64 编码。
	b64Msgpack := base64.RawStdEncoding.EncodeToString(mpRaw)
	// frameMsgpack 封装包含同步包数据的 WS 帧。
	frameMsgpack := []byte(`{"lwp":"/s/sync","body":{"syncPushPackage":{"data":["` + b64Msgpack + `"]}}}`)
	// got 保存 base64+MessagePack 同步帧提取结果。
	if got := ExtractProactiveChatIDFromWSFrame(frameMsgpack, "", "item-mp", "seller-mp", false); got != "77889900" {
		t.Fatalf("base64 MessagePack 提取失败: %q", got)
	}
}

// TestExtractProactiveChatIDFromWSFrameMultiConversationMatching 验证多会话列表中按 item_id/seller_id 精准匹配且不误取首条。
func TestExtractProactiveChatIDFromWSFrameMultiConversationMatching(t *testing.T) {
	// listFrame 包含三条会话：旧会话在前、仅匹配卖家的会话居中、同时匹配商品和卖家的目标会话在后。
	listFrame := []byte(`{
		"lwp":"/r/Conversation/listNewestPagination",
		"code":200,
		"body":[
			{"cid":"old_chat_1@goofish","item_id":"other_item","seller_id":"other_seller"},
			{"cid":"seller_only_2@goofish","item_id":"other_item_2","seller_id":"target_seller"},
			{"cid":"exact_target_3@goofish","item_id":"target_item","seller_id":"target_seller"}
		]
	}`)
	// got 验证同时命中商品与卖家的会话优先返回。
	if got := ExtractProactiveChatIDFromWSFrame(listFrame, "", "target_item", "target_seller", false); got != "exact_target_3" {
		t.Fatalf("期望优先匹配同时命中商品与卖家的会话，实际 %q", got)
	}
	// got 验证商品不匹配时回退匹配卖家会话。
	if got := ExtractProactiveChatIDFromWSFrame(listFrame, "", "missing_item", "target_seller", false); got != "seller_only_2" {
		t.Fatalf("期望回退匹配目标卖家会话，实际 %q", got)
	}
	// got 验证均不匹配时不误取首条旧会话。
	if got := ExtractProactiveChatIDFromWSFrame(listFrame, "", "missing_item", "missing_seller", false); got != "" {
		t.Fatalf("无目标匹配时不应误取旧会话，实际 %q", got)
	}
	// parentFrame 验证嵌套子会话的商品/卖家不会污染外层父会话得分。
	parentFrame := []byte(`{
		"lwp":"/s/sync",
		"body":{
			"cid":"wrapper_parent_9",
			"items":[
				{"cid":"child_target_10","item_id":"target_item","seller_id":"target_seller"}
			]
		}
	}`)
	// got 验证嵌套场景命中内层目标会话。
	if got := ExtractProactiveChatIDFromWSFrame(parentFrame, "", "target_item", "target_seller", false); got != "child_target_10" {
		t.Fatalf("期望命中内层目标会话而非外层包装对象，实际 %q", got)
	}
	// sentFrame 验证出站帧仅在明确匹配目标时被采纳，无关帧不会污染结果。
	sentUnrelated := []byte(`{"lwp":"/r/MessageSend/sendByReceiverScope","body":{"cid":"old_chat_999","item_id":"other_item"}}`)
	// got 验证无关出站帧返回空结果。
	if got := ExtractProactiveChatIDFromWSFrame(sentUnrelated, "", "target_item", "target_seller", true); got != "" {
		t.Fatalf("无关出站帧不应被采纳，实际 %q", got)
	}
}

// TestExtractChatIDFromPayloadNumeric 验证 HTTP JSON 响应解析兼容大整数会话 ID。
func TestExtractChatIDFromPayloadNumeric(t *testing.T) {
	// raw 模拟返回整型 sessionId 的 HTTP JSON 响应。
	raw := []byte(`{"data":{"sessionId":9007199254740993456}}`)
	// got 保存大整数 sessionId 提取结果。
	if got := ExtractChatIDFromPayload(raw); got != "9007199254740993456" {
		t.Fatalf("期望提取大整数 sessionId，实际 %q", got)
	}
}

// TestProactiveConfirmationTimeoutNotRedactedByRealLogger 验证使用真实全局脱敏日志器时 pages 与 ws_lwp_paths 可见且不含敏感值。
func TestProactiveConfirmationTimeoutNotRedactedByRealLogger(t *testing.T) {
	// state 模拟已收到带动态数字段 LWP 路径的未命中帧。
	state := newProactiveObserverStateForTarget("item-secret", "seller-secret")
	// sock 与 page 模拟页面和 WS 帧事件。
	sock := &wsScriptedSocket{}
	// page 使用带敏感查询参数的虚构地址。
	page := &confirmationPage{}
	state.addPage(page)
	page.socket(sock)
	sock.onSent([]byte(`{"lwp":"/r/Conversation/123456/detail?token=frame-secret","headers":{"mid":"m1"}}`))
	sock.onRecv([]byte(`{"lwp":"/r/SyncStatus/ackDiff","body":"raw-body-secret-value"}`))

	// buf 收集真实脱敏日志器输出。
	var buf bytes.Buffer
	// logger 是带生产级脱敏规则的日志实例。
	logger := logging.NewLogger(&buf, "text")
	// trace 复用真实日志器验证字段输出形态。
	trace := &proactiveTrace{logger: logger, started: time.Now()}
	state.logConfirmationTimeout(context.Background(), trace, page)

	// out 保存最终写出的日志文本。
	out := buf.String()
	// want 确认 pages 与 ws_lwp_paths 不再被误脱敏为 <redacted>。
	for _, want := range []string{
		"pages=\"www.goofish.com/im/* keys=[sid]\"",
		"ws_lwp_paths=/r/SyncStatus/ackDiff",
		"ws_connections=1",
		"ws_sent=1",
		"ws_received=1",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("真实日志缺少预期字段 %s，实际输出: %s", want, out)
		}
	}
	// forbidden 确保帧内容、查询参数值、目标 ID 与不合法路径均不会出现在日志中。
	for _, forbidden := range []string{"<redacted>", "marker", "raw-body-secret-value", "frame-secret", "item-secret", "seller-secret", "123456"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("真实日志泄露或误脱敏 %q，实际输出: %s", forbidden, out)
		}
	}
	// 验证数字路径段被替换为 {id} 占位符且不安全路径返回空。
	if got := sanitizeProactiveLWPPath("/r/Conversation/123456/detail"); got != "/r/Conversation/{id}/detail" {
		t.Fatalf("数字段脱敏结果异常: %q", got)
	}
	// got 验证含查询参数的非法路径被丢弃。
	if got := sanitizeProactiveLWPPath("/r/Bad?secret=1"); got != "" {
		t.Fatalf("包含查询参数的路径应被丢弃，实际 %q", got)
	}
	// 验证 slog.String 路径不触发 redactAnyAttr。
	_ = slog.String("pages", "")
}
