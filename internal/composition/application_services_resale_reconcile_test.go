package composition

import (
	"context"
	"path/filepath"
	"testing"

	"xianyu-go/internal/adapter"
	"xianyu-go/internal/db"
)

// TestBuildResaleReconcileServicesGuardsMissingInputs 验证缺少服务容器或转卖依赖入口时跳过装配且不产生 typed-nil 端口。
func TestBuildResaleReconcileServicesGuardsMissingInputs(t *testing.T) {
	// nilServicesSafe 通过直接调用验证 nil 服务容器不会 panic；一旦 panic 测试框架会立即失败。
	buildResaleReconcileServices(Dependencies{}, nil)

	// emptyServices 是没有装配任何业务服务的空容器。
	emptyServices := &Services{}
	// emptyPorts 是空服务容器投影出的 HTTP 传输端口集合。
	emptyPorts := emptyServices.TransportPorts()
	if emptyPorts.ResaleReconcile != nil || emptyPorts.DraftPricingSummary != nil {
		t.Fatalf("未装配服务的端口必须为 nil 接口，实际得到对账=%v 汇总=%v", emptyPorts.ResaleReconcile, emptyPorts.DraftPricingSummary)
	}

	// missingDepsServices 只验证缺少 ResaleDependencies 时的降级分支。
	missingDepsServices := &Services{}
	buildResaleReconcileServices(Dependencies{}, missingDepsServices)
	if missingDepsServices.resaleReconcile != nil || missingDepsServices.draftPricingSummary != nil {
		t.Fatal("缺少转卖依赖时不应装配对账或生效价汇总服务")
	}
	// missingDepsPorts 是缺依赖装配后的传输端口集合，用于校验无 typed-nil。
	missingDepsPorts := missingDepsServices.TransportPorts()
	if missingDepsPorts.ResaleReconcile != nil || missingDepsPorts.DraftPricingSummary != nil {
		t.Fatal("缺少转卖依赖时装配后的接口端口必须严格为 nil")
	}
}

// TestBuildResaleReconcileServicesAssemblesWithSQLiteStore 用真实临时 SQLite 验证两个服务、端口投影与提交后钩子的完整接线。
func TestBuildResaleReconcileServicesAssemblesWithSQLiteStore(t *testing.T) {
	// ctx 是打开临时库与读取默认设置使用的上下文。
	ctx := context.Background()
	// sqlDB、dialect、openErr 分别是临时 SQLite 连接、方言和迁移打开结果。
	sqlDB, dialect, openErr := db.Open(ctx, filepath.Join(t.TempDir(), "resale-reconcile-composition.db"))
	if openErr != nil {
		t.Fatal(openErr)
	}
	defer func() { _ = sqlDB.Close() }()
	// store 是迁移完成后的仓储入口；共享 Orders 实例将被安装 AfterCommit 钩子。
	store := db.NewStore(sqlDB, dialect)
	if store.Orders.AfterCommit != nil {
		t.Fatal("装配前 Orders.AfterCommit 应为空")
	}
	// resaleDeps 是基于真实 Store 构造的转卖适配器工厂。
	resaleDeps, depsErr := adapter.NewResaleDependencies(store)
	if depsErr != nil {
		t.Fatalf("NewResaleDependencies: %v", depsErr)
	}
	// services 是待填充的应用服务集合。
	services := &Services{}
	buildResaleReconcileServices(Dependencies{ResaleDependencies: resaleDeps}, services)

	if services.resaleReconcile == nil || services.draftPricingSummary == nil {
		t.Fatal("真实 Store 下对账与生效价汇总服务都必须装配成功")
	}
	if store.Orders.AfterCommit == nil {
		t.Fatal("对账服务装配成功后必须安装 Orders.AfterCommit 观测钩子")
	}
	// ports 是装配成功后的传输端口集合，用于通过真实 SQLite 读取默认开关与空汇总。
	ports := services.TransportPorts()
	if ports.ResaleReconcile == nil || ports.DraftPricingSummary == nil {
		t.Fatal("装配成功后 TransportPorts 的两个窄端口都必须非 nil")
	}
	// enabled、enabledErr 验证默认关闭开关可通过投影端口真实读取本地 KV。
	enabled, enabledErr := ports.ResaleReconcile.GetReconcileEnabled(ctx, 1)
	if enabledErr != nil || enabled {
		t.Fatalf("默认自动对账开关应为 false 且无错误，实际 enabled=%v err=%v", enabled, enabledErr)
	}
	// summaries、summaryErr 验证生效价汇总端口在空库上返回非 nil 空列表。
	summaries, summaryErr := ports.DraftPricingSummary.ListDraftPricingSummaries(ctx, 1)
	if summaryErr != nil || len(summaries) != 0 {
		t.Fatalf("空库生效价汇总应为空列表且无错误，实际 len=%d err=%v", len(summaries), summaryErr)
	}
}
