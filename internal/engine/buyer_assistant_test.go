package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"xianyu-go/internal/db"
)

// buyerAssistantFixture 聚合单个采购助手测试所需的隔离依赖，全部账号、会话与商品数据均为虚构。
type buyerAssistantFixture struct {
	// store 是本用例独享的临时 SQLite 仓储。
	store *db.Store
	// assistant 是被测的买家侧采购助手实例。
	assistant *BuyerAssistant
	// delivery 记录平台确认发送文本的假投递端口。
	delivery *fakeBuyerDelivery
	// notifier 记录全部脱敏通知的假通知器。
	notifier *fakeBuyerNotifier
	// logs 收集被测助手写出的日志文本。
	logs *buyerSyncBuffer
	// transport 拦截全部模型 HTTP 请求的假传输层。
	transport *buyerMockTransport
	// cfg 是 SaveActive 返回的初始配置快照，后续代数断言以其 Generation 为准。
	cfg db.BuyerAssistantSession
	// userID 是测试管理员的本地用户 ID。
	userID int64
}

// newBuyerAssistantFixture 构造隔离夹具：虚构买家账号 buyer-acc（unb=10001）、buyer 会话 chat-1、
// 商品 item-1、对端卖家 seller-9，并把模型 HTTP 客户端替换为保留预算钩子链的本地 mock。
// budgetCents 为心理预算分值，allowOffer 为出价授权，maxRounds 为轮次上限，minIntervalMS 为最小发送间隔毫秒。
func newBuyerAssistantFixture(t *testing.T, budgetCents int64, allowOffer bool, maxRounds, minIntervalMS int) *buyerAssistantFixture {
	t.Helper()
	// store 与 cleanup 是临时数据库及其关闭函数。
	store, cleanup := newAIStore(t)
	t.Cleanup(cleanup)
	// ctx 是本用例全部数据库操作共用的上下文。
	ctx := context.Background()
	// admin 与 adminErr 读取夹具管理员，用于账号外键归属。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatalf("读取管理员失败: %v", adminErr)
	}
	// cookieErr 保存虚构买家账号 Cookie 的落库结果。
	if cookieErr := store.Cookies.Save(ctx, "buyer-acc", "unb=10001", admin.ID); cookieErr != nil {
		t.Fatalf("保存买家账号失败: %v", cookieErr)
	}
	// key/value 是全局模型配置键值对；URL 与模型名刻意不含数字，避免干扰预算泄露断言。
	for key, value := range map[string]string{
		"ai_api_key": "sk-test-fake",
		"ai_api_url": "https://ai.example.test/v1",
		"ai_model":   "buyer-test-model",
	} {
		// setErr 保存单条全局设置的写入结果。
		if setErr := store.Settings.Set(ctx, key, value); setErr != nil {
			t.Fatalf("写入设置 %s 失败: %v", key, setErr)
		}
	}
	// sessionSQL 种入 buyer 角色会话；buyer_id 历史列即 SessionContext.PeerUserID 的来源。
	const sessionSQL = `INSERT INTO chat_sessions
		(cookie_id,chat_id,buyer_id,buyer_user_id,seller_user_id,item_id,role_item_id,role_source,account_role,auto_reply_mode,item_title)
		VALUES ('buyer-acc','chat-1','seller-9','10001','seller-9','item-1','item-1','proactive_outreach','buyer','manual','测试商品')`
	// sessionErr 保存会话种入结果。
	if _, sessionErr := store.DB.ExecContext(ctx, sessionSQL); sessionErr != nil {
		t.Fatalf("种入买家会话失败: %v", sessionErr)
	}
	// transport 默认返回合法 reply 决策，子用例可覆盖 respond 注入错误。
	transport := &buyerMockTransport{}
	transport.respond = func(call int) (*http.Response, error) {
		return buyerModelResponse(buyerDecisionContent(t, buyerAssistantDecision{
			Action: "reply", ReplyText: "好的，想了解成色如何", Summary: "沟通中",
		})), nil
	}
	// oldClient 与 oldDelay 保存被替换的包级全局变量，测试结束必须恢复，避免污染其他用例。
	oldClient, oldDelay := newBuyerAssistantAIHTTPClient, buyerAssistantAIRetryDelay
	newBuyerAssistantAIHTTPClient = func(baseURL string) (*http.Client, error) {
		return &http.Client{Transport: &aiRetryTransport{base: transport}}, nil
	}
	buyerAssistantAIRetryDelay = time.Millisecond
	t.Cleanup(func() {
		newBuyerAssistantAIHTTPClient, buyerAssistantAIRetryDelay = oldClient, oldDelay
	})
	// delivery 默认确认文字发送成功。
	delivery := &fakeBuyerDelivery{result: ReplySendResult{TextSent: true}}
	// notifier 记录全部通知供脱敏与次数断言。
	notifier := &fakeBuyerNotifier{}
	// logs 是并发安全的日志缓冲。
	logs := &buyerSyncBuffer{}
	// logger 把被测助手日志写入缓冲，供预算泄露断言。
	logger := slog.New(slog.NewTextHandler(logs, nil))
	// assistant 绑定虚构账号与假端口；currentCookie 固定返回自身 unb=10001。
	assistant := NewBuyerAssistant("buyer-acc", store, func() string { return "unb=10001" }, delivery, notifier, logger)
	// cfg 与 saveErr 是显式开启采购助手的持久化结果。
	cfg, saveErr := store.BuyerAssistant.SaveActive(ctx, db.BuyerAssistantSaveInput{
		UserID:        admin.ID,
		CookieID:      "buyer-acc",
		ChatID:        "chat-1",
		ItemID:        "item-1",
		PeerUserID:    "seller-9",
		GoalPrompt:    "了解成色",
		FocusPoints:   "电池",
		BudgetCents:   budgetCents,
		AllowInquiry:  true,
		AllowOffer:    allowOffer,
		MaxRounds:     maxRounds,
		MinIntervalMS: minIntervalMS,
		TTLHours:      24,
		NowUnix:       time.Now().Unix(),
	})
	if saveErr != nil {
		t.Fatalf("开启采购助手失败: %v", saveErr)
	}
	return &buyerAssistantFixture{
		store: store, assistant: assistant, delivery: delivery, notifier: notifier,
		logs: logs, transport: transport, cfg: cfg, userID: admin.ID,
	}
}

// incoming 构造一条来自虚构卖家 seller-9 的入站消息；messageID 决定幂等键，text 为消息正文。
func (f *buyerAssistantFixture) incoming(messageID, text string) ChatMessage {
	return ChatMessage{
		AccountID:    "buyer-acc",
		CookieStr:    "unb=10001",
		ChatID:       "chat-1",
		SenderUserID: "seller-9",
		Text:         text,
		MessageID:    messageID,
		ItemID:       "item-1",
	}
}

// runIncoming 同步执行一次入站处理；HandleIncoming 约定所有分支均返回 nil。
func (f *buyerAssistantFixture) runIncoming(t *testing.T, m ChatMessage) {
	t.Helper()
	// err 是入站处理返回值，约定恒为 nil。
	if err := f.assistant.HandleIncoming(context.Background(), m); err != nil {
		t.Fatalf("HandleIncoming 返回意外错误: %v", err)
	}
}

// current 重读最新配置快照，供状态机断言。
func (f *buyerAssistantFixture) current(t *testing.T) db.BuyerAssistantSession {
	t.Helper()
	// cfg 与 err 是最新配置读取结果。
	cfg, err := f.store.BuyerAssistant.Get(context.Background(), "buyer-acc", "chat-1")
	if err != nil {
		t.Fatalf("读取采购配置失败: %v", err)
	}
	return cfg
}

// buyerMockTransport 拦截全部模型 HTTP 请求：记录次数与请求体，并按 respond 返回注入结果。
type buyerMockTransport struct {
	// mu 保护 calls 与 bodies，允许模型请求在独立 goroutine 中到达。
	mu sync.Mutex
	// calls 是底层 RoundTrip 被调用的累计次数。
	calls int
	// bodies 按到达顺序保存每次请求体原文，供预算泄露断言。
	bodies []string
	// respond 按调用序号（从 1 起）返回响应或错误；nil 时返回固定错误。
	respond func(call int) (*http.Response, error)
}

// RoundTrip 读取并记录请求体后调用注入的响应函数；请求体无需还原，服务端不会二次读取。
func (m *buyerMockTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// body 与 readErr 是请求体原文；读取失败按空体记录。
	body, readErr := io.ReadAll(req.Body)
	if readErr != nil {
		body = nil
	}
	m.mu.Lock()
	m.calls++
	// call 是本次请求的序号快照。
	call := m.calls
	m.bodies = append(m.bodies, string(body))
	// respond 是当前注入的响应函数快照。
	respond := m.respond
	m.mu.Unlock()
	if respond == nil {
		return nil, errors.New("测试未注入模型响应")
	}
	return respond(call)
}

// callCount 返回底层请求累计次数。
func (m *buyerMockTransport) callCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls
}

// allBodies 返回全部请求体原文的副本，避免外部修改内部切片。
func (m *buyerMockTransport) allBodies() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	// copied 是请求体记录的只读副本。
	copied := make([]string, len(m.bodies))
	copy(copied, m.bodies)
	return copied
}

// buyerModelResponse 构造 OpenAI 兼容的 HTTP 200 响应，content 为模型决策原文。
func buyerModelResponse(content string) *http.Response {
	// payload 是聊天补全响应结构，只含一个 assistant 候选。
	payload := map[string]any{
		"choices": []any{map[string]any{
			"message": map[string]any{"role": "assistant", "content": content},
		}},
	}
	// data 是序列化后的响应体；该固定结构必然可序列化，忽略错误。
	data, _ := json.Marshal(payload)
	// header 标记 JSON 内容类型，供 SDK 正常解析。
	header := make(http.Header)
	header.Set("Content-Type", "application/json")
	return &http.Response{StatusCode: http.StatusOK, Header: header, Body: io.NopCloser(bytes.NewReader(data))}
}

// buyerDecisionContent 把结构化决策序列化为模型应返回的 JSON 文本，字段名以生产结构体 tag 为准。
func buyerDecisionContent(t *testing.T, decision buyerAssistantDecision) string {
	t.Helper()
	// data 与 err 是决策 JSON 序列化结果。
	data, err := json.Marshal(decision)
	if err != nil {
		t.Fatalf("序列化决策失败: %v", err)
	}
	return string(data)
}

// fakeBuyerDelivery 是核验发送假端口：必须先执行 verify，复核失败时不记录任何已发文本。
type fakeBuyerDelivery struct {
	// mu 保护发送记录与结果配置，防止并发断言竞争。
	mu sync.Mutex
	// sentTexts 仅记录平台确认成功（TextSent 且无错误）的文本。
	sentTexts []string
	// verifyCalls 是 verify 被调用的累计次数。
	verifyCalls int
	// result 是注入的平台投递结果。
	result ReplySendResult
	// sendErr 是注入的发送错误。
	sendErr error
}

// SendVerifiedText 先调用 verify 复核会话状态；复核失败直接返回错误且不记录文本。
func (f *fakeBuyerDelivery) SendVerifiedText(ctx context.Context, message ReplyMessage, verify func(context.Context) error) (ReplySendResult, error) {
	f.mu.Lock()
	f.verifyCalls++
	f.mu.Unlock()
	// verifyErr 是会话锁内复核结果；非空说明配置已暂停或代数已变。
	if verifyErr := verify(ctx); verifyErr != nil {
		return ReplySendResult{}, verifyErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sendErr == nil && f.result.TextSent {
		f.sentTexts = append(f.sentTexts, message.Text)
	}
	return f.result, f.sendErr
}

// setOutcome 注入平台投递结果与错误，供发送分类子用例使用。
func (f *fakeBuyerDelivery) setOutcome(result ReplySendResult, sendErr error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.result, f.sendErr = result, sendErr
}

// texts 返回已确认发送文本的副本。
func (f *fakeBuyerDelivery) texts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	// copied 是发送记录的只读副本。
	copied := make([]string, len(f.sentTexts))
	copy(copied, f.sentTexts)
	return copied
}

// verifyCount 返回 verify 累计调用次数。
func (f *fakeBuyerDelivery) verifyCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.verifyCalls
}

// buyerNotification 是一条脱敏通知的只读快照。
type buyerNotification struct {
	// kind 是通知事件分类码。
	kind string
	// title 是通知标题。
	title string
	// body 是通知正文。
	body string
	// key 是通知幂等键。
	key string
}

// fakeBuyerNotifier 记录采购助手发出的全部通知，供分类、次数与脱敏断言。
type fakeBuyerNotifier struct {
	// mu 保护通知记录，允许通知在独立 goroutine 中到达。
	mu sync.Mutex
	// records 按到达顺序保存通知快照。
	records []buyerNotification
}

// NotifyBuyerAssistant 记录一条通知；accountID 固定为虚构账号，不参与断言。
func (f *fakeBuyerNotifier) NotifyBuyerAssistant(ctx context.Context, accountID, kind, title, body, idempotencyKey string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.records = append(f.records, buyerNotification{kind: kind, title: title, body: body, key: idempotencyKey})
}

// snapshot 返回全部通知记录的副本。
func (f *fakeBuyerNotifier) snapshot() []buyerNotification {
	f.mu.Lock()
	defer f.mu.Unlock()
	// copied 是通知记录的只读副本。
	copied := make([]buyerNotification, len(f.records))
	copy(copied, f.records)
	return copied
}

// buyerSyncBuffer 是并发安全的日志缓冲，供 -race 下断言日志文本。
type buyerSyncBuffer struct {
	// mu 保护底层缓冲的读写。
	mu sync.Mutex
	// buf 是实际日志字节缓冲。
	buf bytes.Buffer
}

// Write 追加日志字节并返回写入长度。
func (b *buyerSyncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// String 返回当前全部日志文本。
func (b *buyerSyncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestBuyerAssistantAdmissionGates 验证准入门：会话缺失、角色不符、配置缺失、已暂停、已过期均不调用模型、不发送文本。
func TestBuyerAssistantAdmissionGates(t *testing.T) {
	// cases 枚举各准入拦截场景、数据库前置操作与期望状态。
	cases := []struct {
		// name 是子用例名称。
		name string
		// prepare 在入站前改写数据库制造拦截条件。
		prepare func(t *testing.T, f *buyerAssistantFixture)
		// wantStatus 是入站后期望的配置状态。
		wantStatus string
		// wantReason 是入站后期望的暂停原因，空串表示不应改写。
		wantReason string
		// wantNotifyKind 是期望发出的通知分类，空串表示不应有通知。
		wantNotifyKind string
		// wantConfigMissing 为真时期望配置行已被删除，不再读取状态。
		wantConfigMissing bool
	}{
		{
			name: "会话记录缺失",
			prepare: func(t *testing.T, f *buyerAssistantFixture) {
				// execErr 保存删除会话行的结果。
				if _, execErr := f.store.DB.ExecContext(context.Background(), `DELETE FROM chat_sessions WHERE cookie_id='buyer-acc' AND chat_id='chat-1'`); execErr != nil {
					t.Fatalf("删除会话失败: %v", execErr)
				}
			},
			wantStatus: db.BuyerAssistantStatusActive,
		},
		{
			name: "角色为unknown",
			prepare: func(t *testing.T, f *buyerAssistantFixture) {
				// execErr 保存角色改写的结果。
				if _, execErr := f.store.DB.ExecContext(context.Background(), `UPDATE chat_sessions SET account_role='unknown' WHERE cookie_id='buyer-acc' AND chat_id='chat-1'`); execErr != nil {
					t.Fatalf("改写角色失败: %v", execErr)
				}
			},
			wantStatus: db.BuyerAssistantStatusActive,
		},
		{
			name: "角色为seller",
			prepare: func(t *testing.T, f *buyerAssistantFixture) {
				// execErr 保存角色改写的结果。
				if _, execErr := f.store.DB.ExecContext(context.Background(), `UPDATE chat_sessions SET account_role='seller' WHERE cookie_id='buyer-acc' AND chat_id='chat-1'`); execErr != nil {
					t.Fatalf("改写角色失败: %v", execErr)
				}
			},
			wantStatus: db.BuyerAssistantStatusActive,
		},
		{
			name: "采购配置缺失",
			prepare: func(t *testing.T, f *buyerAssistantFixture) {
				// execErr 保存删除配置行的结果。
				if _, execErr := f.store.DB.ExecContext(context.Background(), `DELETE FROM buyer_assistant_sessions WHERE cookie_id='buyer-acc' AND chat_id='chat-1'`); execErr != nil {
					t.Fatalf("删除配置失败: %v", execErr)
				}
			},
			wantConfigMissing: true,
		},
		{
			name: "配置已暂停",
			prepare: func(t *testing.T, f *buyerAssistantFixture) {
				// changed 与 pauseErr 是人工接管暂停的写入结果。
				changed, pauseErr := f.store.BuyerAssistant.PauseBuyerAssistantManual(context.Background(), "buyer-acc", "chat-1", "manual_takeover", time.Now().Unix())
				if pauseErr != nil || !changed {
					t.Fatalf("预置暂停失败: changed=%v err=%v", changed, pauseErr)
				}
			},
			wantStatus: db.BuyerAssistantStatusPaused,
			wantReason: "manual_takeover",
		},
		{
			name: "配置已过期",
			prepare: func(t *testing.T, f *buyerAssistantFixture) {
				// execErr 保存把有效期改写为过去时间的结果。
				if _, execErr := f.store.DB.ExecContext(context.Background(), `UPDATE buyer_assistant_sessions SET expires_at_unix=? WHERE cookie_id='buyer-acc' AND chat_id='chat-1'`, time.Now().Unix()-10); execErr != nil {
					t.Fatalf("改写有效期失败: %v", execErr)
				}
			},
			wantStatus:     db.BuyerAssistantStatusPaused,
			wantReason:     "expired",
			wantNotifyKind: "expired",
		},
	}
	// tc 是当前准入场景用例。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// f 是每个子用例独享的隔离夹具。
			f := newBuyerAssistantFixture(t, 150000, true, 8, 0)
			tc.prepare(t, f)
			f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
			// got 是底层模型 HTTP 请求的累计次数。
			if got := f.transport.callCount(); got != 0 {
				t.Fatalf("准入拦截后不应调用模型，实际 %d 次", got)
			}
			// got 是平台确认发送的文本条数。
			if got := len(f.delivery.texts()); got != 0 {
				t.Fatalf("准入拦截后不应发送文本，实际 %d 条", got)
			}
			if tc.wantConfigMissing {
				// getErr 期望为 ErrNotFound，证明配置行确实缺失。
				if _, getErr := f.store.BuyerAssistant.Get(context.Background(), "buyer-acc", "chat-1"); !errors.Is(getErr, db.ErrNotFound) {
					t.Fatalf("期望配置缺失，实际错误: %v", getErr)
				}
			} else {
				// cfg 是入站后的最新配置。
				cfg := f.current(t)
				if cfg.Status != tc.wantStatus || cfg.PauseReason != tc.wantReason {
					t.Fatalf("状态不符: status=%s reason=%s，期望 status=%s reason=%s", cfg.Status, cfg.PauseReason, tc.wantStatus, tc.wantReason)
				}
			}
			// records 是全部通知快照。
			records := f.notifier.snapshot()
			if tc.wantNotifyKind == "" {
				if len(records) != 0 {
					t.Fatalf("该场景不应发通知，实际 %d 条", len(records))
				}
			} else if len(records) != 1 || records[0].kind != tc.wantNotifyKind {
				t.Fatalf("通知不符: %+v，期望分类 %s", records, tc.wantNotifyKind)
			}
		})
	}
}

// TestBuyerAssistantNormalReplyAndFactRedaction 验证正常 reply：平台发送一次、轮次递增、事实合并入库且预算数字被脱敏。
func TestBuyerAssistantNormalReplyAndFactRedaction(t *testing.T) {
	// f 使用 150000 分（1500 元）预算验证事实脱敏。
	f := newBuyerAssistantFixture(t, 150000, false, 8, 0)
	// decision 含两条携带预算数字的事实，入库前必须被替换为脱敏标记。
	decision := buyerAssistantDecision{
		Action:         "reply",
		ReplyText:      "好的，想了解成色如何",
		ConfirmedFacts: []string{"卖家说成色九成新", "预算 1500 元", "预算150000"},
		Summary:        "沟通中",
	}
	f.transport.respond = func(call int) (*http.Response, error) {
		return buyerModelResponse(buyerDecisionContent(t, decision)), nil
	}
	f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
	// sent 是平台确认发送的文本列表。
	sent := f.delivery.texts()
	if len(sent) != 1 || sent[0] != "好的，想了解成色如何" {
		t.Fatalf("发送文本不符: %v", sent)
	}
	// got 是底层模型 HTTP 请求的累计次数。
	if got := f.transport.callCount(); got != 1 {
		t.Fatalf("模型应恰好调用 1 次，实际 %d 次", got)
	}
	// cfg 是发送后的最新配置。
	cfg := f.current(t)
	if cfg.Status != db.BuyerAssistantStatusActive || cfg.UsedRounds != 1 || cfg.LastReplyAtMS <= 0 || cfg.LastInboundKey != "msg-1" {
		t.Fatalf("发送后状态不符: %+v", cfg)
	}
	if !strings.Contains(cfg.ConfirmedFactsJSON, "卖家说成色九成新") || !strings.Contains(cfg.ConfirmedFactsJSON, "[已隐藏]") {
		t.Fatalf("事实合并或脱敏标记缺失: %s", cfg.ConfirmedFactsJSON)
	}
	if strings.Contains(cfg.ConfirmedFactsJSON, "1500") {
		t.Fatalf("入库事实仍含预算数字: %s", cfg.ConfirmedFactsJSON)
	}
	// body 是单次模型请求体原文；预算数字绝不允许进入 Prompt。
	for _, body := range f.transport.allBodies() {
		if strings.Contains(body, "150000") || strings.Contains(body, "1500") {
			t.Fatalf("模型请求体泄露预算数字: %s", body)
		}
	}
}

// TestBuyerAssistantBudgetNeverLeaks 验证预算分值与元金额绝不进入模型请求体、日志与通知。
// 预算固定 177700 分（1777 元）：系统提示词固定文案不含 1777，可安全做字符串包含断言。
func TestBuyerAssistantBudgetNeverLeaks(t *testing.T) {
	// f 使用 177700 分预算并开启出价授权。
	f := newBuyerAssistantFixture(t, 177700, true, 8, 0)
	// round1 是正常 reply 决策。
	round1 := buyerAssistantDecision{Action: "reply", ReplyText: "好的，想了解成色如何", ConfirmedFacts: []string{"成色九成新"}, Summary: "沟通中"}
	// round2 是携带预算元金额的违规回复，触发 budget_leak_blocked 暂停与通知。
	round2 := buyerAssistantDecision{Action: "reply", ReplyText: "我的预算是 1777 元", Summary: "沟通中"}
	f.transport.respond = func(call int) (*http.Response, error) {
		if call == 1 {
			return buyerModelResponse(buyerDecisionContent(t, round1)), nil
		}
		return buyerModelResponse(buyerDecisionContent(t, round2)), nil
	}
	f.runIncoming(t, f.incoming("msg-1", "成色怎么样"))
	f.runIncoming(t, f.incoming("msg-2", "最低多少能出"))
	// cfg 验证第二轮被安全阀暂停。
	cfg := f.current(t)
	if cfg.Status != db.BuyerAssistantStatusPaused || cfg.PauseReason != "budget_leak_blocked" {
		t.Fatalf("第二轮应被预算泄露安全阀暂停: %+v", cfg)
	}
	// got 是平台确认发送的文本条数。
	if got := len(f.delivery.texts()); got != 1 {
		t.Fatalf("仅第一轮允许发送，实际 %d 条", got)
	}
	// assertNoBudget 检查任意文本不含预算分值 177700 与元金额 1777。
	assertNoBudget := func(text, where string) {
		if strings.Contains(text, "177700") || strings.Contains(text, "1777") {
			t.Fatalf("%s 泄露预算数字: %s", where, text)
		}
	}
	// body 是每次模型请求体原文。
	for _, body := range f.transport.allBodies() {
		assertNoBudget(body, "模型请求体")
	}
	assertNoBudget(f.logs.String(), "日志输出")
	// record 是每条通知快照。
	for _, record := range f.notifier.snapshot() {
		assertNoBudget(record.title, "通知标题")
		assertNoBudget(record.body, "通知正文")
		assertNoBudget(record.key, "通知幂等键")
	}
}
