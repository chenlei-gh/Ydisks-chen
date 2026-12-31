package resale

import (
	"context"
	"encoding/hex"
	"strings"
	"testing"
)

// TestAIBudgetSessionLifecycle 验证预算会话标识的生成、幂等保留与只读读取语义。
func TestAIBudgetSessionLifecycle(t *testing.T) {
	// emptyGot 验证未写入会话标识的上下文读取结果为空串。
	if got := AIBudgetSessionID(context.TODO()); got != "" {
		t.Fatalf("empty context session = %q, want empty", got)
	}
	// got 保存从对应上下文读取到的预算会话标识结果，供断言校验。
	if got := AIBudgetSessionID(context.Background()); got != "" {
		t.Fatalf("empty context session = %q, want empty", got)
	}
	// first 是首次写入后的上下文，第二次写入必须复用同一标识以便跨降级路径累计同一份预算。
	first := WithAIBudgetSession(context.Background())
	// id 是首次生成的小写十六进制会话标识。
	id := AIBudgetSessionID(first)
	if len(id) != 32 || strings.ToLower(id) != id {
		t.Fatalf("session id = %q, want 32 lowercase hex chars", id)
	}
	// err 保存十六进制解码错误，非空表示生成的会话标识不是合法 hex。
	if _, err := hex.DecodeString(id); err != nil {
		t.Fatalf("session id is not hex: %v", err)
	}
	// second 再次调用 WithAIBudgetSession 后标识必须保持不变。
	second := WithAIBudgetSession(first)
	// got 保存从对应上下文读取到的预算会话标识结果，供断言校验。
	if got := AIBudgetSessionID(second); got != id {
		t.Fatalf("idempotent session id = %q, want %q", got, id)
	}
	// third 是独立业务操作的新会话，随机标识必须与 first 不同。
	third := WithAIBudgetSession(context.Background())
	// got 保存从对应上下文读取到的预算会话标识结果，供断言校验。
	if got := AIBudgetSessionID(third); got == "" || got == id {
		t.Fatalf("independent session id = %q, must differ from %q", got, id)
	}
	// todoCtx 验证 context.TODO 输入同样生成有效的预算会话标识。
	todoCtx := WithAIBudgetSession(context.TODO())
	// todoID 保存从 context.TODO 派生上下文读取到的会话标识。
	if got := AIBudgetSessionID(todoCtx); len(got) != 32 {
		t.Fatalf("session from todo context = %q, want 32 hex chars", got)
	}
}
