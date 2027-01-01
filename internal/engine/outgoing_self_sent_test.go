package engine

import (
	"testing"
	"time"
)

// TestRecentSelfSentRegistryClassifyConsumesFIFO 验证同文多次登记后按先进先出消费，且未命中时返回 external。
func TestRecentSelfSentRegistryClassifyConsumesFIFO(t *testing.T) {
	// registry 是本测试独占的账号级登记表。
	registry := newRecentSelfSentRegistry()
	// first 是第一条登记（local）的撤销令牌。
	first := registry.record("chat-1@goofish", OutgoingOriginLocal, "  同文  ")
	// second 是第二条登记（automation）的撤销令牌。
	second := registry.record("chat-1", OutgoingOriginAutomation, "同文")
	if first == 0 || second == 0 || first == second {
		t.Fatalf("登记 token 无效: first=%d second=%d", first, second)
	}
	// got 是第一次消费登记得到的来源，必须为 local。
	if got := registry.classify("chat-1", "同文"); got != OutgoingOriginLocal {
		t.Fatalf("首次分类=%s，期望 local", got)
	}
	// got 是第二次消费登记得到的来源，必须为 automation。
	if got := registry.classify("chat-1", "同文"); got != OutgoingOriginAutomation {
		t.Fatalf("第二次分类=%s，期望 automation", got)
	}
	// got 是表空后分类得到的来源，必须回到 external。
	if got := registry.classify("chat-1", "同文"); got != OutgoingOriginExternal {
		t.Fatalf("表空后分类=%s，期望 external", got)
	}
	// 不同会话或不同正文不得互相命中。
	registry.record("chat-2", OutgoingOriginLocal, "独占")
	// got 是跨会话查询结果，必须为 external。
	if got := registry.classify("chat-3", "独占"); got != OutgoingOriginExternal {
		t.Fatalf("跨会话误命中=%s", got)
	}
	// got 是同会话同正文查询结果，必须命中 local。
	if got := registry.classify("chat-2", "独占"); got != OutgoingOriginLocal {
		t.Fatalf("同会话未命中=%s", got)
	}
}

// TestRecentSelfSentRegistryDiscardRemovesOnlyOwnToken 验证撤销只移除指定 token，不误删并发同文登记。
func TestRecentSelfSentRegistryDiscardRemovesOnlyOwnToken(t *testing.T) {
	// registry 是本测试独占的登记表。
	registry := newRecentSelfSentRegistry()
	// kept 是必须保留的登记令牌。
	kept := registry.record("chat", OutgoingOriginLocal, "同文")
	// dropped 是发送失败后要撤销的登记令牌。
	dropped := registry.record("chat", OutgoingOriginAutomation, "同文")
	registry.discard("chat", "同文", dropped)
	// 撤销后只剩 kept，分类结果必须是 local 而不是 automation。
	if got := registry.classify("chat", "同文"); got != OutgoingOriginLocal {
		t.Fatalf("撤销后分类=%s，期望保留的 local", got)
	}
	// 零 token 或不存在的 token 必须是空操作，不影响其他记录。
	registry.discard("chat", "同文", 0)
	registry.discard("chat", "同文", kept+999)
	// got 是空操作撤销后的分类结果，表空时必须返回 external。
	if got := registry.classify("chat", "同文"); got != OutgoingOriginExternal {
		t.Fatalf("空操作撤销后分类=%s，期望 external", got)
	}
}

// TestRecentSelfSentRegistryRejectsEmptyKeyAndNilReceiver 验证空键登记返回零 token，nil 登记表安全降级。
func TestRecentSelfSentRegistryRejectsEmptyKeyAndNilReceiver(t *testing.T) {
	// registry 是本测试独占的登记表。
	registry := newRecentSelfSentRegistry()
	// token 是空会话登记返回的令牌，期望为 0。
	if token := registry.record("", OutgoingOriginLocal, "文本"); token != 0 {
		t.Fatalf("空会话登记 token=%d，期望 0", token)
	}
	// token 是空白正文登记返回的令牌，期望为 0。
	if token := registry.record("chat", OutgoingOriginLocal, "   "); token != 0 {
		t.Fatalf("空白正文登记 token=%d，期望 0", token)
	}
	// var 声明的 nil 登记表必须安全返回 external 和零 token。
	var nilRegistry *recentSelfSentRegistry
	// token 是 nil 登记表返回的令牌，期望为 0。
	if token := nilRegistry.record("chat", OutgoingOriginLocal, "文本"); token != 0 {
		t.Fatalf("nil 登记表 token=%d，期望 0", token)
	}
	// got 是 nil 登记表的分类结果，期望为 external。
	if got := nilRegistry.classify("chat", "文本"); got != OutgoingOriginExternal {
		t.Fatalf("nil 登记表分类=%s，期望 external", got)
	}
	nilRegistry.discard("chat", "文本", 1)
}

// TestRecentSelfSentRegistryEvictsOldestAndPrunesExpired 验证登记表在上限和过期两个维度都保持有界。
func TestRecentSelfSentRegistryEvictsOldestAndPrunesExpired(t *testing.T) {
	// registry 是本测试独占的登记表。
	registry := newRecentSelfSentRegistry()
	// oldest 是最早登记的键，超限后必须被淘汰。
	registry.record("chat-0", OutgoingOriginLocal, "k0")
	// index 生成超过登记表容量上限的唯一正文序号。
	for index := 1; index <= maxRecentSelfSentEntries; index++ {
		// text 是当前循环生成的唯一正文，确保每个键互不相同。
		text := "k" + string(rune('A'+index%26)) + time.Duration(index).String()
		registry.record("chat-evict", OutgoingOriginLocal, text)
	}
	// got 是最早登记键在超限淘汰后的分类结果，期望为 external。
	if got := registry.classify("chat-0", "k0"); got != OutgoingOriginExternal {
		t.Fatalf("超限后最早键仍可命中=%s，期望被淘汰为 external", got)
	}
	// 手动把一条记录的时间回拨到保留窗口之前，验证下一次访问会把它清理掉。
	registry.record("chat-old", OutgoingOriginLocal, "old")
	registry.mu.Lock()
	// key 是回拨目标键；直接改写 at 模拟时间流逝，不依赖 sleep。
	key := selfSentKey{chatID: "chat-old", text: "old"}
	registry.entries[key][0].at = time.Now().Add(-recentSelfSentRetention - time.Second)
	registry.mu.Unlock()
	// got 是过期记录被清理后的分类结果，期望为 external。
	if got := registry.classify("chat-old", "old"); got != OutgoingOriginExternal {
		t.Fatalf("过期记录仍命中=%s，期望 external", got)
	}
}
