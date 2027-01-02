package engine

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"xianyu-go/internal/xianyu/mtop"
)

// 本文件验证普通网络故障的可取消分段等待与运行间隔异常采样诊断，全部使用确定性假时钟，
// 不访问真实平台、网络或外部数据库；任何用例都不得依赖真实休眠时长来判定结果。

// newGapTestLogger 构造写入内存缓冲区的文本日志器，返回日志器与缓冲区以便断言诊断内容。
func newGapTestLogger() (*slog.Logger, *bytes.Buffer) {
	// buf 收集采样器输出的全部日志文本，便于用例检查脱敏与阶段归因。
	var buf bytes.Buffer
	// logger 只输出 Warn 及以上级别，与采样诊断的输出级别一致。
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	return logger, &buf
}

// newGapMonitorWithFakeClock 用假时钟构造诊断器并缩短分段上限；segment 是本用例希望的单段时长。
func newGapMonitorWithFakeClock(t *testing.T, clock gapClock, segment time.Duration) (*reconnectGapMonitor, *bytes.Buffer) {
	t.Helper()
	// logger、buf 是本用例专用的内存日志器及其缓冲区。
	logger, buf := newGapTestLogger()
	// m 是待验证的诊断器；采样周期保持生产值，以免在分段等待用例中触发后台采样。
	m := newReconnectGapMonitorWithClock(clock, logger, "gap-test")
	m.segment = segment
	return m, buf
}

// TestReconnectGapWaitEndsImmediatelyAfterWallClockJumpForward 验证 445 秒挂起：等待期间墙钟前跳越过截止时刻后，
// 分段等待必须在下一段开始前立即结束，而不是按单调时钟继续睡满原始退避。
func TestReconnectGapWaitEndsImmediatelyAfterWallClockJumpForward(t *testing.T) {
	// base 是等待起点的墙钟。
	base := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	// started 是真实时间起点，用于让单调读数跟随实际流逝时间。
	started := time.Now()
	// reads 统计墙钟读取次数，首次读取返回起点，之后的读取模拟系统休眠 445 秒后唤醒。
	reads := 0
	// mu 保护 reads，避免采样器与等待并发读取时产生数据竞争。
	var mu sync.Mutex
	// clock 返回确定性墙钟与跟随真实时间的单调读数。
	clock := gapClock{
		wall: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			reads++
			if reads == 1 {
				return base
			}
			return base.Add(445 * time.Second)
		},
		mono: func() time.Duration { return time.Since(started) },
	}
	// m 是分段上限为 20 秒的诊断器，与生产值一致。
	m, _ := newGapMonitorWithFakeClock(t, clock, 20*time.Second)
	// ctx 的超时远大于用例预期耗时；若等待未及时结束，用例将以超时失败。
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// began 用于断言等待在墙钟前跳后立刻返回。
	began := time.Now()
	// err 是等待的返回值，墙钟到期应正常结束而不是报错。
	err := m.wait(ctx, 2*time.Minute)
	if err != nil {
		t.Fatalf("墙钟越过截止时刻后应正常结束等待: err=%v", err)
	}
	// elapsed 是等待实际耗时，必须远小于原始退避。
	elapsed := time.Since(began)
	if elapsed > time.Second {
		t.Fatalf("墙钟前跳后等待应立即结束，实际耗时 %v", elapsed)
	}
}

// TestReconnectGapWaitRollbackIsCappedByMonotonicDuration 验证墙钟回拨不会延长等待：
// 墙钟一直落后于截止时刻时，等待以单调时长 d 为上限按时结束。
func TestReconnectGapWaitRollbackIsCappedByMonotonicDuration(t *testing.T) {
	// started 是单调读数的真实起点。
	started := time.Now()
	// rolledBack 是回拨后的墙钟，永远早于截止时刻。
	rolledBack := time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)
	// clock 返回固定回拨的墙钟与跟随真实时间的单调读数。
	clock := gapClock{
		wall: func() time.Time { return rolledBack },
		mono: func() time.Duration { return time.Since(started) },
	}
	// m 是分段上限为 30ms 的诊断器，使回拨场景下也能多段推进。
	m, _ := newGapMonitorWithFakeClock(t, clock, 30*time.Millisecond)
	// ctx 的超时远大于 d；若等待被回拨的墙钟无限延长，用例将以超时失败。
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// began 用于断言等待约在 d 附近结束。
	began := time.Now()
	// err 是等待的返回值，单调时长到达后应正常结束。
	err := m.wait(ctx, 80*time.Millisecond)
	if err != nil {
		t.Fatalf("回拨场景下等待应以单调时长为上限正常结束: err=%v", err)
	}
	// elapsed 是等待实际耗时，不得被回拨的墙钟拉长到秒级。
	elapsed := time.Since(began)
	if elapsed >= time.Second {
		t.Fatalf("墙钟回拨不得延长等待，实际耗时 %v", elapsed)
	}
}

// TestReconnectGapWaitRollbackStillCancelable 验证墙钟回拨期间等待仍能被 Context 取消，
// 并把取消原因原样返回给连接循环。
func TestReconnectGapWaitRollbackStillCancelable(t *testing.T) {
	// started 是单调读数的真实起点。
	started := time.Now()
	// rolledBack 是回拨后的墙钟，永远早于截止时刻。
	rolledBack := time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)
	// clock 返回固定回拨的墙钟与跟随真实时间的单调读数。
	clock := gapClock{
		wall: func() time.Time { return rolledBack },
		mono: func() time.Duration { return time.Since(started) },
	}
	// m 是分段上限为 30ms 的诊断器。
	m, _ := newGapMonitorWithFakeClock(t, clock, 30*time.Millisecond)
	// ctx、cancel 在 40ms 后取消等待，早于 d 结束。
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	// err 是等待的返回值，取消时应返回 Context 错误。
	err := m.wait(ctx, time.Minute)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("回拨期间取消等待应返回 Context 错误: err=%v", err)
	}
}

// TestReconnectGapWaitIsSplitIntoSegments 验证退避确实被拆成多段：每段结束都会重新读取墙钟与单调读数，
// 墙钟读取次数因此多于一次性等待。
func TestReconnectGapWaitIsSplitIntoSegments(t *testing.T) {
	// base 是固定不变的墙钟。
	base := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	// started 让单调读数跟随真实时间。
	started := time.Now()
	// reads 统计墙钟读取次数。
	reads := 0
	// mu 保护 reads。
	var mu sync.Mutex
	// clock 返回固定墙钟与跟随真实时间的单调读数。
	clock := gapClock{
		wall: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			reads++
			return base
		},
		mono: func() time.Duration { return time.Since(started) },
	}
	// m 是分段上限为 30ms 的诊断器。
	m, _ := newGapMonitorWithFakeClock(t, clock, 30*time.Millisecond)
	// err 是等待的返回值，应正常结束。
	err := m.wait(context.Background(), 90*time.Millisecond)
	if err != nil {
		t.Fatalf("分段等待应正常结束: err=%v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	// 起点读取 1 次，之后每段至少再读 1 次，90ms 分成 3 段应不少于 4 次读取。
	if reads < 4 {
		t.Fatalf("等待应拆成多段并逐段重新检查墙钟，实际读取 %d 次", reads)
	}
}

// TestReconnectGapSampleOnlyLogsAnomaly 验证采样诊断只在墙钟与单调增量差超过阈值时记录，
// 正常间隔不产生日志，记录只含阶段与时长差且不含任何凭证。
func TestReconnectGapSampleOnlyLogsAnomaly(t *testing.T) {
	// base 是墙钟起点。
	base := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	// wallNow 是可由用例推进的墙钟读数。
	wallNow := base
	// monoNow 是可由用例推进的单调读数。
	monoNow := time.Duration(0)
	// clock 返回由用例显式推进的墙钟与单调读数。
	clock := gapClock{
		wall: func() time.Time { return wallNow },
		mono: func() time.Duration { return monoNow },
	}
	// logger、buf 是本用例专用的内存日志器及其缓冲区。
	logger, buf := newGapTestLogger()
	// m 是待验证的诊断器，阈值保持生产值 1 秒。
	m := newReconnectGapMonitorWithClock(clock, logger, "gap-sample")
	// 先切到在线阶段并建立采样基准：此后所有间隔都归因到 online。
	m.setStage(gapStageOnline)
	if buf.Len() != 0 {
		t.Fatalf("首次采样不应记录异常: %s", buf.String())
	}
	// 正常增量：墙钟与单调同步推进 15 秒，不记录。
	wallNow = base.Add(15 * time.Second)
	monoNow = 15 * time.Second
	m.sample()
	if buf.Len() != 0 {
		t.Fatalf("正常增量不应记录异常: %s", buf.String())
	}
	// 异常增量：墙钟相对上一基准多走 446 秒（休眠 446 秒后唤醒），必须记录并归因到 online 阶段。
	buf.Reset()
	wallNow = base.Add(15 * time.Second).Add(446 * time.Second)
	monoNow = 30 * time.Second
	m.sample()
	// line 是采样器输出的日志文本；墙钟增量 446 秒、单调增量 15 秒、漂移 431 秒。
	line := buf.String()
	if !strings.Contains(line, "账号连接运行间隔异常") || !strings.Contains(line, "stage=online") || !strings.Contains(line, "wall_ms=446000") || !strings.Contains(line, "mono_ms=15000") || !strings.Contains(line, "drift_ms=431000") {
		t.Fatalf("异常间隔应记录阶段与漂移时长: %s", line)
	}
	// secret 依次是诊断记录中绝不允许出现的凭证片段。
	for _, secret := range []string{"unb=", "cookie", "token", "_m_h5_tk"} {
		if strings.Contains(strings.ToLower(line), secret) {
			t.Fatalf("诊断记录不得包含凭证信息 %q: %s", secret, line)
		}
	}
}

// TestReconnectGapMonitorLifecycle 验证采样器的启动、幂等停止、停止后重启与重复启动拒绝，
// 确保同一账号多次 Run 都能得到采样器，且不会留下无人 Join 的 goroutine。
func TestReconnectGapMonitorLifecycle(t *testing.T) {
	// started 是单调读数的真实起点。
	started := time.Now()
	// clock 返回固定墙钟与跟随真实时间的单调读数。
	clock := gapClock{
		wall: func() time.Time { return time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC) },
		mono: func() time.Duration { return time.Since(started) },
	}
	// m 是采样周期缩短到 5ms 的诊断器，便于快速验证生命周期。
	m := newReconnectGapMonitorWithClock(clock, nil, "gap-lifecycle")
	m.sampleInterval = 5 * time.Millisecond
	// 未启动时 stop 是空操作，返回 true，且不得妨碍后续启动。
	if !m.stop(context.Background()) {
		t.Fatal("未启动时停止应返回 true")
	}
	// ctx、cancel 是采样器继承的运行上下文。
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if !m.start(ctx) || m.start(ctx) {
		t.Fatal("采样器只允许同时运行一个")
	}
	if !m.stop(context.Background()) {
		t.Fatal("首次停止应等待采样器退出")
	}
	if !m.stop(context.Background()) {
		t.Fatal("重复停止应幂等返回 true")
	}
	// 停止后再次启动模拟同一账号外层 ctx 取消后重新 Run，必须能重新得到采样器。
	if !m.start(ctx) {
		t.Fatal("停止后再次 Run 应能重新启动采样器")
	}
	if !m.stop(context.Background()) {
		t.Fatal("重启后的采样器应能被停止并 Join")
	}
	// missingParent 模拟未提供生命周期上下文的零值调用方，不应创建无法取消的后台任务。
	var missingParent context.Context
	if m.start(missingParent) {
		t.Fatal("nil Context 不得启动采样器")
	}
}

// suspendGapClock 模拟系统休眠：墙钟在单调读数达到 suspendAt 后一次性前跳 suspendFor，
// 其余时间与单调读数保持一致，用于验证协调器在唤醒后立即结束退避。
type suspendGapClock struct {
	// started 是真实时间起点，用于计算单调读数。
	started time.Time
	// suspendAt 是触发墙钟前跳的单调读数阈值。
	suspendAt time.Duration
	// suspendFor 是墙钟一次性前跳的幅度。
	suspendFor time.Duration
}

// wall 返回模拟墙钟：单调读数达到 suspendAt 后在基准上叠加 suspendFor。
func (c suspendGapClock) wall() time.Time {
	// elapsed 是自起点以来的真实流逝时间，充当单调读数。
	elapsed := time.Since(c.started)
	// result 是当前模拟墙钟，先按单调读数推进。
	result := c.started.Round(0).Add(elapsed)
	if elapsed >= c.suspendAt {
		result = result.Add(c.suspendFor)
	}
	return result
}

// mono 返回自起点以来的真实流逝时间，作为不受墙钟修改影响的单调读数。
func (c suspendGapClock) mono() time.Duration {
	return time.Since(c.started)
}

// clock 把休眠假时钟包装成 gapClock 的函数字段形式，供诊断器读取。
func (c suspendGapClock) clock() gapClock {
	return gapClock{wall: c.wall, mono: c.mono}
}

// newSuspendGapClock 构造在 suspendAt 后让墙钟前跳 suspendFor 的假时钟。
func newSuspendGapClock(suspendAt, suspendFor time.Duration) gapClock {
	return suspendGapClock{started: time.Now(), suspendAt: suspendAt, suspendFor: suspendFor}.clock()
}

// TestReconnectGapDialBackoffEndsAfterSuspend 验证普通网络拨号失败后的退避在系统休眠唤醒后立即结束，
// 而不是按原始退避时长继续等待。
func TestReconnectGapDialBackoffEndsAfterSuspend(t *testing.T) {
	// acc、cleanup 提供只使用内存状态的账号与清理函数。
	acc, _, _, cleanup := newRunAccount(t, &fakeRunMtop{token: "tok-1"})
	defer cleanup()
	acc.dialRetryDelayFn = func(int) time.Duration { return time.Minute }
	// logger、buf 是注入协调器的内存日志器，用于观察采样诊断输出。
	logger, buf := newGapTestLogger()
	acc.logger = logger
	// m 使用休眠假时钟并把分段缩短到 20ms，使墙钟在约 20ms 后前跳 445 秒。
	m := newReconnectGapMonitorWithClock(newSuspendGapClock(20*time.Millisecond, 445*time.Second), logger, "cid")
	m.segment = 20 * time.Millisecond
	// coordinator 是注入了休眠假时钟诊断器的被测协调器。
	coordinator := &connectionCoordinator{account: acc, gap: m}
	// began 用于断言退避在唤醒后立即结束。
	began := time.Now()
	// err 是拨号失败处理的返回值，休眠唤醒后应正常结束。
	err := coordinator.handleWSOpenFailure(context.Background(), errFakeDial)
	if err != nil {
		t.Fatalf("休眠唤醒后拨号退避应正常结束: err=%v", err)
	}
	// elapsed 是退避实际耗时，必须远小于 1 分钟的原始退避。
	elapsed := time.Since(began)
	if elapsed >= 5*time.Second {
		t.Fatalf("休眠唤醒后退避应立即结束，实际耗时 %v", elapsed)
	}
	// 休眠前跳应被采样诊断捕获并归因到等待阶段，证明诊断覆盖了退避全过程。
	if !strings.Contains(buf.String(), "stage=wait") {
		t.Fatalf("休眠前跳应产生等待阶段的运行间隔诊断: %s", buf.String())
	}
}

// TestReconnectGapTokenFailuresDistinguishOrdinaryNetwork 验证普通网络类 Token 失败使用分段等待并延迟到
// 连续第 3 次才去重通知；MTOP Token 过期与风控验证保持原有完整退避与即时告警。
func TestReconnectGapTokenFailuresDistinguishOrdinaryNetwork(t *testing.T) {
	// ordinaryErr 是请求超时类普通网络错误。
	ordinaryErr := context.DeadlineExceeded
	t.Run("ordinary", func(t *testing.T) {
		// handler 记录离线通知，用于验证前两次静默与第 3 次去重通知。
		handler := &retryNotificationHandler{}
		// account 只使用内存状态，不访问真实账号或网络。
		account := New(Config{CookieID: "gap-ordinary", Handler: handler})
		// coordinator 是使用生产退避路径的被测协调器。
		coordinator := &connectionCoordinator{account: account}
		// wantEvents 是每次失败后累计的通知条数。
		wantEvents := []int{0, 0, 1, 1}
		// attempt 是当前失败序号（从 0 开始）。
		for attempt := range wantEvents {
			// ctx、cancel 把每次退避压缩为短取消窗口。
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
			// retry、err 是等待被取消后的返回结果，不能返回原始故障来永久停止账号。
			retry, err := coordinator.handleTokenAcquisitionFailure(ctx, &fakeWSConn{}, ordinaryErr)
			cancel()
			if retry || !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("普通网络 Token 失败应等待可取消退避: retry=%v err=%v", retry, err)
			}
			if len(handler.events) != wantEvents[attempt] {
				t.Fatalf("第 %d 次普通网络 Token 失败后通知条数应为 %d: %+v", attempt+1, wantEvents[attempt], handler.events)
			}
		}
		// failures 是连续 Token 失败计数，必须完整保留而不是被静默门槛清零。
		failures := 0
		account.mu.Lock()
		failures = account.tokenFetchFailures
		account.mu.Unlock()
		if failures != len(wantEvents) || account.RuntimeStatus().State != RuntimeReconnecting {
			t.Fatalf("失败计数与运行状态应保留: failures=%d status=%+v", failures, account.RuntimeStatus())
		}
	})
	t.Run("non-network", func(t *testing.T) {
		// handler 记录非网络失败的即时通知。
		handler := &retryNotificationHandler{}
		// account 只使用内存状态。
		account := New(Config{CookieID: "gap-api", Handler: handler})
		// coordinator 是使用生产退避路径的被测协调器。
		coordinator := &connectionCoordinator{account: account}
		// apiErr 是 MTOP Token 过期错误，不属于普通网络故障，不得缩短退避。
		apiErr := &mtop.MTopResponseError{API: "token", Kind: mtop.MTopErrorTokenExpired, HTTPStatus: 200}
		// ctx 的 300ms 预算远小于 1 分钟退避；若退避被分段等待缩短，将提前返回 nil。
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		// retry、err 是非网络失败后的返回结果，退避不得被缩短。
		retry, err := coordinator.handleTokenAcquisitionFailure(ctx, &fakeWSConn{}, apiErr)
		if retry || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("非网络 Token 失败不得缩短退避: retry=%v err=%v", retry, err)
		}
		if len(handler.events) != 1 || handler.events[0].kind != EventAccountOffline {
			t.Fatalf("非网络 Token 失败首次即应去重通知: %+v", handler.events)
		}
	})
	t.Run("risk", func(t *testing.T) {
		// handler 记录风控告警。
		handler := &retryNotificationHandler{}
		// account 只使用内存状态。
		account := New(Config{CookieID: "gap-risk", Handler: handler})
		// coordinator 是使用生产退避路径的被测协调器。
		coordinator := &connectionCoordinator{account: account}
		// riskErr 是平台要求安全验证的风控错误，必须立即终止而不进入退避。
		riskErr := &mtop.RiskVerificationError{API: "token", Ret: []string{"FAIL_SYS_USER_VALIDATE::安全校验"}}
		// began 用于断言风控路径不会进入任何等待。
		began := time.Now()
		// retry、err 是风控失败后的返回结果，应携带原始风控错误立即终止。
		retry, err := coordinator.handleTokenAcquisitionFailure(context.Background(), &fakeWSConn{}, riskErr)
		if retry || !errors.Is(err, riskErr) {
			t.Fatalf("风控验证应立即终止: retry=%v err=%v", retry, err)
		}
		// elapsed 是风控路径实际耗时，不得进入退避等待。
		elapsed := time.Since(began)
		if elapsed > time.Second {
			t.Fatalf("风控验证不应等待，实际耗时 %v", elapsed)
		}
		// 既有行为：setRuntimeError 在转入验证状态时也会发一条风控告警，与显式告警各自独立去重。
		// 本用例只要求风控告警即时发出且不混入其他类别，不改变既有重复告警行为。
		if len(handler.events) == 0 {
			t.Fatal("风控验证应即时告警")
		}
		// event 是本次产生的每一条告警，类别必须是风控验证。
		for _, event := range handler.events {
			if event.kind != EventSecurityVerification {
				t.Fatalf("风控路径不应混入其他告警类别: %+v", handler.events)
			}
		}
	})
}

// TestReconnectGapKeepsSingleConnectionDuringBackoff 验证分段等待不会并发发起第二条连接：
// 退避期间拨号器只会被调用一次。
func TestReconnectGapKeepsSingleConnectionDuringBackoff(t *testing.T) {
	// acc、cleanup 提供只使用内存状态的账号与清理函数。
	acc, _, _, cleanup := newRunAccount(t, &fakeRunMtop{token: "tok-1"})
	defer cleanup()
	// dialer 第一次返回网络错误，之后返回一条保持阻塞的健康连接。
	dialer := &fakeDialer{results: []dialResult{
		{err: errFakeDial},
		{conn: &fakeWSConn{recvBlock: true, closeCh: make(chan struct{})}},
	}}
	acc.wsDialer = dialer
	acc.dialRetryDelayFn = func(int) time.Duration { return 150 * time.Millisecond }
	// ctx、cancel 控制 Run 生命周期。
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// runDone 接收 Run 的返回值。
	runDone := make(chan error, 1)
	go func() { runDone <- acc.Run(ctx) }()
	// 等待第一次拨号失败进入退避。
	waitForDialerCalls(t, dialer, 1)
	time.Sleep(40 * time.Millisecond)
	// calls 是退避中段的拨号次数快照，必须仍为 1。
	calls := 0
	dialer.mu.Lock()
	calls = dialer.calls
	dialer.mu.Unlock()
	if calls != 1 {
		t.Fatalf("退避期间不得并发发起第二条连接: calls=%d", calls)
	}
	waitForDialerCalls(t, dialer, 2)
	cancel()
	// err 是 Run 随 Context 取消退出后的返回值。
	err := <-runDone
	if err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("Run 应随 Context 取消退出: err=%v", err)
	}
}

// waitForDialerCalls 阻塞等待拨号器被调用至少 want 次，超时则使测试失败。
func waitForDialerCalls(t *testing.T, d *fakeDialer, want int) {
	t.Helper()
	// deadline 是等待上限，防止 Run 异常时测试永久挂起。
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		// calls 是当前拨号次数快照。
		calls := 0
		d.mu.Lock()
		calls = d.calls
		d.mu.Unlock()
		if calls >= want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("等待拨号器调用 %d 次超时", want)
}
