package resale

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"time"
)

// aiBudgetSessionContextKey 是转卖 AI 预算会话标识在 context 中的私有键类型，避免与其它包的键冲突。
type aiBudgetSessionContextKey struct{}

// WithAIBudgetSession 为一次转卖 AI 业务操作写入预算会话标识。
// 若 ctx 已携带非空会话标识则原样返回，保证同一次业务操作（如视觉解析降级回纯文本）共享同一个会话预算；
// 否则生成 32 位小写十六进制随机标识，绝不包含用户原文、提示词或任何凭证。
func WithAIBudgetSession(ctx context.Context) context.Context {
	// base 保证 nil 上下文输入不会引发空指针恐慌。
	base := ctx
	if base == nil {
		base = context.Background()
	}
	if AIBudgetSessionID(base) != "" {
		return base
	}
	// bytes 保存 16 字节随机熵，编码后恰为 32 位小写十六进制字符。
	bytes := make([]byte, 16)
	// err 保存 rand.Read 写入随机字节时的错误状态，非空时启用时间戳摘要兜底。
	if _, err := rand.Read(bytes); err != nil {
		// sum 在系统随机源不可用时以纳秒时间戳的 SHA-256 摘要兜底，保证标识非空且不可逆。
		sum := sha256.Sum256([]byte(strconv.FormatInt(time.Now().UnixNano(), 10)))
		return context.WithValue(base, aiBudgetSessionContextKey{}, hex.EncodeToString(sum[:16]))
	}
	return context.WithValue(base, aiBudgetSessionContextKey{}, hex.EncodeToString(bytes))
}

// AIBudgetSessionID 读取 ctx 中携带的转卖 AI 预算会话标识；未写入或类型不符时返回空串。
func AIBudgetSessionID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	// value 是私有键对应的会话标识字符串。
	value, ok := ctx.Value(aiBudgetSessionContextKey{}).(string)
	if !ok {
		return ""
	}
	return value
}
