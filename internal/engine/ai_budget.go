package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"xianyu-go/internal/db"
)

// errAIBudgetExceeded 是引擎侧预算耗尽哨兵错误； transport 返回它以阻止模型请求发出。
var errAIBudgetExceeded = errors.New("AI 调用预算已耗尽")

// aiBudgetAttemptHook 是单次模型 HTTP 尝试的预算钩子；由 requestAICompletion 挂到请求 context，
// 由 aiRetryTransport 在每次实际发出请求前调用，保证透明重试同样消耗预算。
type aiBudgetAttemptHook interface {
	// BeforeAttempt 在请求发出前预留预算；返回非 nil 错误表示本次尝试不得发出。
	// 返回的 settle 必须在本次尝试结束后以实际耗时调用一次，用于释放预留并累计耗时。
	BeforeAttempt(ctx context.Context) (settle func(actualMS int64), err error)
}

// aiBudgetHookKey 是 context 中预算钩子的私有键类型，避免与其他包的键冲突。
type aiBudgetHookKey struct{}

// withAIBudgetHook 把预算钩子挂到请求 context，供 aiRetryTransport 在每次尝试前读取。
func withAIBudgetHook(ctx context.Context, hook aiBudgetAttemptHook) context.Context {
	return context.WithValue(ctx, aiBudgetHookKey{}, hook)
}

// aiBudgetHookFromContext 读取 context 中的预算钩子；不存在时返回 nil，表示本次请求不受预算约束。
func aiBudgetHookFromContext(ctx context.Context) aiBudgetAttemptHook {
	// hook 是 context 中可能存在的预算钩子。
	hook, _ := ctx.Value(aiBudgetHookKey{}).(aiBudgetAttemptHook)
	return hook
}

// aiBudgetHook 把账号预算限制与数据库计数器适配为单次尝试钩子。
type aiBudgetHook struct {
	// store 提供预算计数器的原子预留与结算。
	store *db.Store
	// logger 记录结算失败；nil 时使用默认日志器。
	logger *slog.Logger
	// cookieID 是产生本次模型调用的账号。
	cookieID string
	// chatScope、messageScope 是本次调用归属的会话与消息作用域。
	chatScope    db.AIBudgetScope
	messageScope db.AIBudgetScope
	// limits 是账号级预算上限，0 表示不限制。
	limits db.AIBudgetLimits
}

// newAIBudgetHook 根据账号配置和当前消息构造预算钩子；所有上限均为 0 时返回 nil 以保持旧行为。
func newAIBudgetHook(store *db.Store, logger *slog.Logger, cookieID string, cfg *db.AIReplySettings, m ChatMessage) aiBudgetAttemptHook {
	if store == nil || store.AIBudget == nil || cfg == nil {
		return nil
	}
	// limits 是从账号配置提取的预算上限。
	limits := db.AIBudgetLimits{
		MaxCallsPerChat: cfg.MaxCallsPerChat, MaxCallsPerMessage: cfg.MaxCallsPerMessage,
		MaxDurationMSPerChat: cfg.MaxDurationMSPerChat, MaxDurationMSPerMessage: cfg.MaxDurationMSPerMessage,
	}
	if limits.MaxCallsPerChat <= 0 && limits.MaxCallsPerMessage <= 0 && limits.MaxDurationMSPerChat <= 0 && limits.MaxDurationMSPerMessage <= 0 {
		return nil
	}
	// chatScope、messageScope 是根据消息标识（含空标识回退）得到的作用域。
	chatScope, messageScope := aiBudgetScopes(cookieID, m)
	return &aiBudgetHook{store: store, logger: logger, cookieID: cookieID, chatScope: chatScope, messageScope: messageScope, limits: limits}
}

// BeforeAttempt 在短事务内预留一次调用；预留失败时返回 errAIBudgetExceeded，由上层映射为静默降级。
func (h *aiBudgetHook) BeforeAttempt(ctx context.Context) (func(int64), error) {
	// reserveCtx 与模型请求共享取消信号，但预留本身只做本地数据库操作。
	reservation, err := h.store.AIBudget.Reserve(ctx, h.cookieID, h.chatScope, h.messageScope, h.limits)
	if err != nil {
		if errors.Is(err, db.ErrAIBudgetExceeded) {
			return nil, errAIBudgetExceeded
		}
		return nil, err
	}
	// once 保证同一尝试只结算一次，防止响应体 EOF 与 Close 重复触发。
	var once sync.Once
	return func(actualMS int64) {
		once.Do(func() {
			// settleCtx 与请求取消信号脱钩，确保已消耗的预算在请求被取消后仍能正确结算。
			settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer cancel()
			// settleErr 是预算结算失败原因；失败时预留保留，后续请求会被 fail-closed 拒绝。
			if settleErr := h.store.AIBudget.Settle(settleCtx, h.cookieID, *reservation, actualMS); settleErr != nil {
				h.warn("AI 预算结算失败，预留将保留", settleErr)
			}
		})
	}, nil
}

// warn 记录不含敏感内容的预算告警；logger 为 nil 时退回默认日志器。
func (h *aiBudgetHook) warn(message string, err error) {
	// logger 是实际使用的日志器，保证 nil 字段不会 panic。
	logger := h.logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.Warn(message, "account", h.cookieID, "error", err)
}

// aiBudgetScopes 计算当前消息的会话与消息作用域标识。
// 平台报文缺失 MessageID 或 ChatID 时不能跳过预算，否则会绕过硬上限；此时使用不可逆哈希作为回退作用域：
// 同一账号内相同文本的消息共享一个回退作用域，保证重复消息仍受预算约束，且数据库不保存原文。
func aiBudgetScopes(cookieID string, m ChatMessage) (db.AIBudgetScope, db.AIBudgetScope) {
	// chatID 是会话作用域标识；ChatID 为空时回退到账号级哈希作用域。
	chatID := m.ChatID
	if chatID == "" {
		chatID = "account:" + aiBudgetFallbackHash(cookieID)
	}
	// messageID 是消息作用域标识；MessageID 为空时回退到 ChatID+文本的哈希作用域。
	messageID := m.MessageID
	if messageID == "" {
		messageID = "fallback:" + aiBudgetFallbackHash(chatID+"\x00"+m.Text)
	}
	return db.AIBudgetScope{ScopeType: db.AIBudgetScopeChat, ScopeID: chatID},
		db.AIBudgetScope{ScopeType: db.AIBudgetScopeMessage, ScopeID: messageID}
}

// aiBudgetFallbackHash 返回输入的 SHA-256 十六进制摘要，用于在不保存原文的前提下生成稳定作用域标识。
func aiBudgetFallbackHash(input string) string {
	// digest 是输入的 SHA-256 摘要。
	digest := sha256.Sum256([]byte(input))
	return hex.EncodeToString(digest[:])
}

// aiBudgetSettlingBody 包装模型响应体，在读取到 EOF 或关闭时以实际耗时结算预算。
type aiBudgetSettlingBody struct {
	// rc 是底层响应体。
	rc io.ReadCloser
	// settle 是 BeforeAttempt 返回的结算函数。
	settle func(int64)
	// startedAt 是本次尝试开始时间，用于计算实际耗时。
	startedAt time.Time
	// once 保证结算只执行一次。
	once sync.Once
}

// Read 透传底层读取，并在遇到 EOF 时结算。
func (b *aiBudgetSettlingBody) Read(p []byte) (int, error) {
	// n、err 是底层读取结果。
	n, err := b.rc.Read(p)
	if err == io.EOF {
		b.finish()
	}
	return n, err
}

// Close 关闭底层响应体并结算；未读到 EOF 的提前关闭也必须结算。
func (b *aiBudgetSettlingBody) Close() error {
	b.finish()
	return b.rc.Close()
}

// finish 以实际耗时执行一次结算。
func (b *aiBudgetSettlingBody) finish() {
	b.once.Do(func() {
		b.settle(time.Since(b.startedAt).Milliseconds())
	})
}

// wrapAIBudgetAttempt 对一次底层传输执行"预留 → 请求 → 包装结算"流程。
// 预留失败时返回 errAIBudgetExceeded 且不发出请求；结算在响应体 EOF/Close 时触发，网络错误时立即触发。
func wrapAIBudgetAttempt(ctx context.Context, base http.RoundTripper, request *http.Request) (*http.Response, error) {
	// hook 是 context 中的预算钩子；nil 表示本次请求不受预算约束。
	hook := aiBudgetHookFromContext(ctx)
	if hook == nil {
		return base.RoundTrip(request)
	}
	// settle 是本次尝试的结算函数；err 是预留失败原因。
	settle, err := hook.BeforeAttempt(ctx)
	if err != nil {
		return nil, err
	}
	// startedAt 是实际请求的起始时间。
	startedAt := time.Now()
	// response、requestErr 是底层传输结果。
	response, requestErr := base.RoundTrip(request)
	if requestErr != nil || response == nil || response.Body == nil {
		settle(time.Since(startedAt).Milliseconds())
		return response, requestErr
	}
	response.Body = &aiBudgetSettlingBody{rc: response.Body, settle: settle, startedAt: startedAt}
	return response, nil
}
