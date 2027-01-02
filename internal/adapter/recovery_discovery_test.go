package adapter

import (
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/db"
)

// TestRecoveryDiscoveryWindowBoundaries 验证发现窗口按缺口加余量扩大并夹在基础窗口与上限之间，且只在真实缺口超出上限时标记截断。
func TestRecoveryDiscoveryWindowBoundaries(t *testing.T) {
	// now 是固定的窗口计算基准时刻。
	now := time.Unix(1700000000, 0)
	// base 是 30 分钟自动回复时效窗口。
	base := 30 * time.Minute
	// gapCases 覆盖无锚点、仅 WS 健康锚点、对账锚点、小缺口、4 小时缺口、超长缺口、未来锚点与对账优先于健康锚点。
	gapCases := []struct {
		// name 是用例名称。
		name string
		// checkpoint 是模拟的持久化进度。
		checkpoint db.AccountRecoveryState
		// want 是期望的发现窗口。
		want time.Duration
		// wantCapped 是期望的截断标记：仅真实缺口加余量超过上限时为 true。
		wantCapped bool
	}{
		{"无锚点退回基础窗口", db.AccountRecoveryState{}, base, false},
		{"仅 WS 健康锚点作为回退", db.AccountRecoveryState{LastWSHealthyAtUnix: now.Add(-4 * time.Hour).Unix()}, 4*time.Hour + recoveryDiscoveryGapBuffer, false},
		{"对账锚点优先于健康锚点", db.AccountRecoveryState{LastWSHealthyAtUnix: now.Add(-1 * time.Hour).Unix(), LastMessageReconciledAtUnix: now.Add(-4 * time.Hour).Unix()}, 4*time.Hour + recoveryDiscoveryGapBuffer, false},
		{"小缺口不超过基础窗口", db.AccountRecoveryState{LastMessageReconciledAtUnix: now.Add(-10 * time.Minute).Unix()}, base, false},
		{"恰好等于基础窗口的缺口加余量", db.AccountRecoveryState{LastMessageReconciledAtUnix: now.Add(-25 * time.Minute).Unix()}, base, false},
		{"恰好等于上限的缺口不截断", db.AccountRecoveryState{LastMessageReconciledAtUnix: now.Add(-12*time.Hour + recoveryDiscoveryGapBuffer).Unix()}, 12 * time.Hour, false},
		{"超长缺口封顶 12 小时并标记截断", db.AccountRecoveryState{LastMessageReconciledAtUnix: now.Add(-20 * time.Hour).Unix()}, 12 * time.Hour, true},
		{"未来锚点视为无缺口", db.AccountRecoveryState{LastMessageReconciledAtUnix: now.Add(2 * time.Hour).Unix()}, base, false},
	}
	// tc 是当前验证的窗口用例。
	for _, tc := range gapCases {
		// got、capped 是实际计算出的发现窗口与截断标记。
		got, capped := recoveryDiscoveryWindow(base, tc.checkpoint, now)
		if got != tc.want || capped != tc.wantCapped {
			t.Fatalf("%s: 期望发现窗口 %v 截断=%v，实际 %v 截断=%v", tc.name, tc.want, tc.wantCapped, got, capped)
		}
	}
	// zeroGot、zeroCapped 验证非正 base 应退回默认 30 分钟，且仍允许被缺口扩大。
	zeroGot, zeroCapped := recoveryDiscoveryWindow(0, db.AccountRecoveryState{LastMessageReconciledAtUnix: now.Add(-4 * time.Hour).Unix()}, now)
	if zeroGot != 4*time.Hour+recoveryDiscoveryGapBuffer || zeroCapped {
		t.Fatalf("非正 base 应回退默认值并按缺口扩大且不截断，实际 %v 截断=%v", zeroGot, zeroCapped)
	}
	// negGot、negCapped 验证非正 base 且无锚点应恰好为默认 30 分钟。
	negGot, negCapped := recoveryDiscoveryWindow(-time.Minute, db.AccountRecoveryState{}, now)
	if negGot != time.Duration(defaultRecoveryWindowMinutes)*time.Minute || negCapped {
		t.Fatalf("非正 base 无锚点应退回默认窗口，实际 %v 截断=%v", negGot, negCapped)
	}
}

// TestRecoveryDiscoveryWindowNeverShrinksLargeBase 验证自动回复时效配置超过 12 小时时，发现窗口上限以配置为准，绝不缩到比可回复范围更小。
func TestRecoveryDiscoveryWindowNeverShrinksLargeBase(t *testing.T) {
	// now 是固定的窗口计算基准时刻。
	now := time.Unix(1700000000, 0)
	// largeBase 是超过 12 小时硬上限的自动回复时效配置。
	largeBase := 20 * time.Hour
	// checkpoint 模拟 30 小时的超长断线缺口。
	checkpoint := db.AccountRecoveryState{LastMessageReconciledAtUnix: now.Add(-30 * time.Hour).Unix()}
	// got、capped 是实际发现窗口与截断标记：应恰好等于 largeBase 而不是 12 小时。
	got, capped := recoveryDiscoveryWindow(largeBase, checkpoint, now)
	if got != largeBase || !capped {
		t.Fatalf("base 超过 12h 时发现窗口应以 base 为上限且标记截断，实际 %v 截断=%v", got, capped)
	}
	// smallGapGot、smallGapCapped 验证缺口小于 largeBase 时仍退回 largeBase，发现范围永不小于可回复范围。
	smallGapGot, smallGapCapped := recoveryDiscoveryWindow(largeBase, db.AccountRecoveryState{LastMessageReconciledAtUnix: now.Add(-2 * time.Hour).Unix()}, now)
	if smallGapGot != largeBase || smallGapCapped {
		t.Fatalf("小缺口下发现窗口不得小于 base，实际 %v 截断=%v", smallGapGot, smallGapCapped)
	}
	// withinGot、withinCapped 验证缺口超过默认上限但仍在显式时效内时，保留完整配置且不误报截断。
	withinGot, withinCapped := recoveryDiscoveryWindow(largeBase, db.AccountRecoveryState{LastMessageReconciledAtUnix: now.Add(-15 * time.Hour).Unix()}, now)
	if withinGot != largeBase || withinCapped {
		t.Fatalf("缺口介于 12h 与 base 之间时应保留 base 且不截断，实际 %v 截断=%v", withinGot, withinCapped)
	}
}

// TestRecoveryDomainLogStatus 验证域日志状态分类覆盖未调度、取消、跳过、取消导致失败与沿用域状态。
func TestRecoveryDomainLogStatus(t *testing.T) {
	// cases 覆盖所有分类分支。
	cases := []struct {
		// name 是用例名称。
		name string
		// enabled、requested 表示域是否启用与是否被请求。
		enabled bool
		// requested 表示本轮是否请求执行该域。
		requested bool
		// outcome 是模拟的域执行结果。
		outcome domainOutcome
		// cancelled 表示收口时上下文是否已取消。
		cancelled bool
		// want 是期望的日志状态分类。
		want string
	}{
		{"未启用", false, true, domainOutcome{}, false, recoveryLogNotScheduled},
		{"未请求", true, false, domainOutcome{}, false, recoveryLogNotScheduled},
		{"请求但未执行且未取消", true, true, domainOutcome{}, false, recoveryLogSkipped},
		{"请求但未执行且已取消", true, true, domainOutcome{}, true, recoveryLogCancelled},
		{"中断且已取消", true, true, domainOutcome{executed: true, status: db.RecoveryStatusPartial, interrupted: true}, true, recoveryLogCancelled},
		{"中断但未取消表示代次接管", true, true, domainOutcome{executed: true, status: db.RecoveryStatusPartial, interrupted: true}, false, recoveryLogSkipped},
		{"取消导致的失败", true, true, domainOutcome{executed: true, status: db.RecoveryStatusFailed}, true, recoveryLogCancelled},
		{"未取消的真实失败沿用域状态", true, true, domainOutcome{executed: true, status: db.RecoveryStatusFailed}, false, db.RecoveryStatusFailed},
		{"成功沿用域状态", true, true, domainOutcome{executed: true, status: db.RecoveryStatusOK}, false, db.RecoveryStatusOK},
		{"部分完成沿用域状态", true, true, domainOutcome{executed: true, status: db.RecoveryStatusPartial}, false, db.RecoveryStatusPartial},
		{"风控暂停沿用域状态", true, true, domainOutcome{executed: true, status: db.RecoveryStatusRiskPaused}, false, db.RecoveryStatusRiskPaused},
		{"登录失效沿用域状态", true, true, domainOutcome{executed: true, status: db.RecoveryStatusAuthExpired}, false, db.RecoveryStatusAuthExpired},
	}
	// tc 是当前验证的分类用例。
	for _, tc := range cases {
		// got 是实际的日志状态分类。
		got := recoveryDomainLogStatus(tc.enabled, tc.requested, tc.outcome, tc.cancelled)
		if got != tc.want {
			t.Fatalf("%s: 期望 %q，实际 %q", tc.name, tc.want, got)
		}
	}
}

// TestTruncateRecoveryNotice 验证脱敏提示按字符截断并追加省略号。
func TestTruncateRecoveryNotice(t *testing.T) {
	// short 是未超过上限的短文本。
	short := "断线恢复发现 2 个会话共 3 条消息"
	// shortGot 是短文本的截断结果，应保持原样。
	shortGot := truncateRecoveryNotice(short)
	if shortGot != short {
		t.Fatalf("短文本不应被截断，实际 %q", shortGot)
	}
	// long 是明显超过上限的长文本。
	long := strings.Repeat("测", maxRecoveryNoticeRunes+50)
	// got 是截断后的文本。
	got := truncateRecoveryNotice(long)
	// runes 是截断后文本的字符切片。
	runes := []rune(got)
	if len(runes) != maxRecoveryNoticeRunes+1 || !strings.HasSuffix(got, "…") {
		t.Fatalf("长文本应截断到上限并追加省略号，实际长度 %d 后缀 %q", len(runes), runes[len(runes)-1:])
	}
	// exact 是恰好等于上限的文本，不应追加省略号。
	exact := strings.Repeat("a", maxRecoveryNoticeRunes)
	// exactGot 是恰好等于上限文本的截断结果。
	exactGot := truncateRecoveryNotice(exact)
	if exactGot != exact {
		t.Fatalf("恰好等于上限的文本不应截断，实际长度 %d", len([]rune(exactGot)))
	}
}
