package account

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"xianyu-go/internal/automation"
	"xianyu-go/internal/db"
	"xianyu-go/internal/engine"
)

// managerReversePricerStub 是测试用的反向改价端口实现，不会发起任何外部请求。
type managerReversePricerStub struct{}

// HandleAIReversePricing 实现 engine.AIReversePricer，直接返回未处理。
func (managerReversePricerStub) HandleAIReversePricing(context.Context, automation.Task) (bool, error) {
	return false, nil
}

// managerDeliveryStub 是测试用的回复发送端口实现。
type managerDeliveryStub struct{}

// SendReply 实现 engine.ReplyDelivery，返回未发送确认。
func (managerDeliveryStub) SendReply(context.Context, engine.ReplyMessage) (engine.ReplySendResult, error) {
	return engine.ReplySendResult{}, nil
}

// TestManagerRuntimePortsProvideReversePricer 验证 NewManagerWithRuntimePorts 在账号启动时调用 provider 取值，
// 且既有 NewManagerWithReplyDelivery（含变参 floorProvider）签名与行为保持兼容。
func TestManagerRuntimePortsProvideReversePricer(t *testing.T) {
	// ctx 是测试生命周期上下文。
	ctx := context.Background()
	// d 是打开的 SQLite 数据库连接池，用例结束时关闭；err 是打开或迁移失败原因。
	d, _, err := db.Open(ctx, filepath.Join(t.TempDir(), "mgr-rp.db"))
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	defer d.Close()
	// store 是靠测账号管理器使用的仓储集合，提供用户与 Cookie 表读写。
	store := db.NewStore(d, db.DialectSQLite)
	// ok 表示管理员用户是否首次创建成功；createErr 是创建过程的数据库错误。
	if ok, createErr := store.Users.Create(ctx, "mgr-admin", "mgr-admin@example.test", "pw-mgr-admin"); createErr != nil || !ok {
		t.Fatalf("创建用户失败: ok=%v err=%v", ok, createErr)
	}
	// logger 丢弃测试日志输出。
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	// providerCalls 统计反向改价 provider 被调用的次数。
	var providerCalls atomic.Int32
	// reversePricer 是非 nil 的替身端口。
	var reversePricer engine.AIReversePricer = managerReversePricerStub{}

	// compatMgr 验证旧构造函数在不传变参和传变参时均正常构造且不启用反向改价。
	compatMgr := NewManagerWithReplyDelivery(store, nil, logger, func() engine.ReplyDelivery { return managerDeliveryStub{} }, nil)
	if compatMgr == nil || compatMgr.reversePricerProvider != nil {
		t.Fatal("NewManagerWithReplyDelivery 不应隐式启用反向改价 provider")
	}
	// compatMgr2 验证不传 floorProvider 变参时旧构造器仍可正常使用。
	compatMgr2 := NewManagerWithReplyDelivery(store, nil, logger, nil)
	if compatMgr2 == nil || compatMgr2.floorProvider != nil || compatMgr2.reversePricerProvider != nil {
		t.Fatal("NewManagerWithReplyDelivery 无变参时可选 provider 应为 nil")
	}

	// mgr 是使用 NewManagerWithRuntimePorts 装配了反向改价 provider 的待测管理器。
	mgr := NewManagerWithRuntimePorts(store, nil, logger,
		func() engine.ReplyDelivery { return managerDeliveryStub{} },
		func() engine.FloorReader { return nil },
		func() engine.AIReversePricer {
			providerCalls.Add(1)
			return reversePricer
		})
	// cookieValue 使用无真实 Token 的本地假串；账号运行时启动失败或退出均在本测试断言范围内被 StopContext 收束。
	startErr := mgr.Start(ctx, "mgr-rp-acc", "unb=999; _m_h5_tk=fake_tk_;")
	if startErr != nil {
		t.Fatalf("Start 失败: %v", startErr)
	}
	// 轮询等待账号实例完成 engine.New 并登记，provider 在 engine.New 前同步执行。
	deadline := time.Now().Add(3 * time.Second)
	for providerCalls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if providerCalls.Load() != 1 {
		t.Fatalf("账号启动时应恰好调用一次反向改价 provider: calls=%d", providerCalls.Load())
	}
	// acc 是刚启动登记的账号运行实例；ok 表示该账号在管理器表中存在。
	acc, ok := mgr.GetInstance("mgr-rp-acc")
	if !ok || acc == nil {
		t.Fatal("账号实例应已登记")
	}
	// StopContext 收束该账号实例，不遗留后台 goroutine。
	stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = mgr.StopContext(stopCtx, "mgr-rp-acc")
	_ = mgr.StopAllContext(stopCtx)

	// nilProviderMgr 验证 reversePricerProvider 为 nil 时不 panic。
	nilProviderMgr := NewManagerWithRuntimePorts(store, nil, nil, nil, nil, nil)
	if nilProviderMgr == nil || nilProviderMgr.reversePricerProvider != nil {
		t.Fatal("nil reversePricerProvider 应原样保存为 nil")
	}
}
