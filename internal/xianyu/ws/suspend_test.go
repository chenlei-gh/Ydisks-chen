package ws

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// TestClassifyWallClockJumpStripsMonotonic 验证墙钟跳跃判定会剥离单调时钟读数，避免休眠停表导致漏检。
func TestClassifyWallClockJumpStripsMonotonic(t *testing.T) {
	// base 是构造的单调时钟基准时间。
	base := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	// jumped 是模拟操作系统挂起 90 秒后墙钟已前进但未携带更长单调读数的时间。
	jumped := base.Add(90 * time.Second)
	// kind、delta 保存判定分类和耗时差。
	kind, delta := classifyWallClockJump(base, jumped, 60*time.Second)
	if kind != wallClockSuspended || delta != 90*time.Second {
		t.Fatalf("期望判定为休眠跳跃 90s，实际 kind=%v delta=%v", kind, delta)
	}
	// normalKind 保存正常前进 15 秒时的判定结果。
	normalKind, _ := classifyWallClockJump(base, base.Add(15*time.Second), 60*time.Second)
	if normalKind != wallClockNormal {
		t.Fatalf("正常 15 秒心跳不应判定为跳跃，实际 kind=%v", normalKind)
	}
	// backKind、backDelta 保存时间大幅回拨时的判定结果。
	backKind, backDelta := classifyWallClockJump(base, base.Add(-120*time.Second), 60*time.Second)
	if backKind != wallClockRollback || backDelta != -120*time.Second {
		t.Fatalf("大幅时间回拨应归类为 rollback，实际 kind=%v delta=%v", backKind, backDelta)
	}
}

// TestSuspendThresholdFromEnvAndMinimumFloor 验证环境变量解析及不低于两倍心跳间隔的保护下限。
func TestSuspendThresholdFromEnvAndMinimumFloor(t *testing.T) {
	t.Setenv(SuspendThresholdEnv, "45")
	// got 验证合法环境变量被解析为 45 秒。
	if got := SuspendThresholdFromEnv(); got != 45*time.Second {
		t.Fatalf("期望 45s，实际 %v", got)
	}
	t.Setenv(SuspendThresholdEnv, "invalid")
	// got 验证非法环境变量回退为默认阈值。
	if got := SuspendThresholdFromEnv(); got != DefaultSuspendThreshold {
		t.Fatalf("期望回退默认值 %v，实际 %v", DefaultSuspendThreshold, got)
	}
	// conn 构造指定较小阈值以验证最小两个心跳周期的钳位逻辑。
	conn := &Conn{suspendThreshold: 5 * time.Second}
	// got 验证过小阈值被钳位到两个心跳周期。
	if got := conn.suspendThresholdOrDefault(15 * time.Second); got != 30*time.Second {
		t.Fatalf("阈值应被保护到至少两倍心跳间隔 30s，实际 %v", got)
	}
}

// newLoopbackWSConn 启动仅绑定本机回环的模拟 WS 服务端并返回已连接的客户端 Conn。
func newLoopbackWSConn(t *testing.T) *Conn {
	t.Helper()
	// server 使用本地回环接收心跳帧并忽略回包，只用于测试客户端的心跳循环与断开行为。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// serverConn、acceptErr 接受 WebSocket 升级并持续读取直到连接被客户端关闭。
		serverConn, acceptErr := websocket.Accept(w, r, nil)
		if acceptErr != nil {
			return
		}
		defer func() { _ = serverConn.Close(websocket.StatusNormalClosure, "done") }()
		for {
			// readErr 在测试连接关闭或上下文取消时结束服务端读取循环。
			if _, _, readErr := serverConn.Read(r.Context()); readErr != nil {
				return
			}
		}
	}))
	t.Cleanup(server.Close)
	// wsURL 将 http:// 替换为 ws:// 供客户端连接。
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	// dialCtx、cancel 限制本地建连超时。
	dialCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// rawConn、_, dialErr 建立本地回环 WS 连接。
	rawConn, _, dialErr := websocket.Dial(dialCtx, wsURL, nil)
	if dialErr != nil {
		t.Fatalf("建立本地回环 WS 连接失败: %v", dialErr)
	}
	// conn 使用仓库内部包装器管理读泵与心跳。
	conn := newConn(rawConn, Config{}, nil)
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// TestHeartbeatLoopDetectsSuspendAndTriggersClose 验证 HeartbeatLoop 在墙钟向前跳跃超过阈值时返回 ErrSystemSuspended。
func TestHeartbeatLoopDetectsSuspendAndTriggersClose(t *testing.T) {
	// mu 保护可控墙钟 current。
	var mu sync.Mutex
	// current 记录可控时钟当前值。
	current := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	// calls 统计 tick 触发后的采样次数，第 2 次采样推进 120 秒模拟休眠唤醒。
	calls := 0
	// conn 构造真实本地回环 WS 连接。
	conn := newLoopbackWSConn(t)
	conn.suspendThreshold = 60 * time.Second
	conn.nowFunc = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if calls == 2 {
			current = current.Add(120 * time.Second)
		}
		return current
	}
	// ctx、cancel 限制测试最长等待时间。
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// err 保存心跳循环退出原因。
	err := conn.HeartbeatLoop(ctx, 20*time.Millisecond)
	if !errors.Is(err, ErrSystemSuspended) {
		t.Fatalf("期望返回 ErrSystemSuspended，实际 err=%v", err)
	}
}

// TestHeartbeatLoopHandlesClockRollbackWithoutDisconnect 验证大幅时间回拨会回调告警并重置基准，不直接按休眠断线。
func TestHeartbeatLoopHandlesClockRollbackWithoutDisconnect(t *testing.T) {
	// mu 保护可控墙钟与回调记录。
	var mu sync.Mutex
	// current 是可控墙钟起点。
	current := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	// calls 统计采样次数。
	calls := 0
	// rollbackCalled 记录是否触发时间回拨回调。
	rollbackCalled := false
	// ctx、cancel 用于收到回拨回调后主动结束循环。
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// conn 构造真实本地回环 WS 连接。
	conn := newLoopbackWSConn(t)
	conn.suspendThreshold = 60 * time.Second
	conn.nowFunc = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if calls == 2 {
			current = current.Add(-180 * time.Second)
		}
		return current
	}
	conn.onClockRollback = func(delta time.Duration) {
		mu.Lock()
		rollbackCalled = true
		mu.Unlock()
		cancel()
	}
	// err 应为测试主动 cancel 导致的 context.Canceled，而非 ErrSystemSuspended。
	err := conn.HeartbeatLoop(ctx, 20*time.Millisecond)
	mu.Lock()
	// seen 保存回调触发状态。
	seen := rollbackCalled
	mu.Unlock()
	if !seen {
		t.Fatalf("期望触发时间回拨回调")
	}
	if errors.Is(err, ErrSystemSuspended) {
		t.Fatalf("时间回拨不应误判为休眠断线: %v", err)
	}
}
