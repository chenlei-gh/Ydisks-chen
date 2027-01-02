package composition

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"

	"xianyu-go/internal/adapter"
	"xianyu-go/internal/application/sourcing"
	"xianyu-go/internal/db"
)

// TestBuildResaleSourcingServicesGuardsMissingInputs 验证依赖缺失时保持纯 nil 接口，杜绝 typed-nil。
func TestBuildResaleSourcingServicesGuardsMissingInputs(t *testing.T) {
	// 空参数调用不得 panic。
	buildResaleSourcingServices(Dependencies{}, nil)
	// nilDepsServices 是未注入 ResaleDependencies 的空服务容器。
	nilDepsServices := &Services{}
	buildResaleSourcingServices(Dependencies{}, nilDepsServices)
	if nilDepsServices.resaleSourcing != nil || nilDepsServices.resaleDropship != nil {
		t.Fatal("缺少 ResaleDependencies 时货源与直发队列服务必须为 nil")
	}
	// ports 是空服务容器投影出的传输端口集合。
	ports := nilDepsServices.TransportPorts()
	if ports.ResaleSourcing != nil || ports.ResaleDropship != nil {
		t.Fatalf("未装配服务时投影端口必须严格为 nil 接口，实际 sourcing=%v dropship=%v", ports.ResaleSourcing, ports.ResaleDropship)
	}
}

// TestBuildResaleSourcingServicesAssemblesWithSQLiteStore 验证真实 SQLite Store 下服务可装配并执行基本用例。
func TestBuildResaleSourcingServicesAssemblesWithSQLiteStore(t *testing.T) {
	// ctx 是数据库打开与业务调用使用的上下文。
	ctx := context.Background()
	// sqlDB、dialect、openErr 分别是临时 SQLite 连接、方言与迁移打开结果。
	sqlDB, dialect, openErr := db.Open(ctx, filepath.Join(t.TempDir(), "resale-sourcing-composition.db"))
	if openErr != nil {
		t.Fatal(openErr)
	}
	defer func() { _ = sqlDB.Close() }()
	// store 是迁移完成后的仓储聚合入口。
	store := db.NewStore(sqlDB, dialect)
	// resaleDeps 是基于真实 Store 构造的转卖适配器工厂。
	resaleDeps, depsErr := adapter.NewResaleDependencies(store)
	if depsErr != nil {
		t.Fatalf("NewResaleDependencies: %v", depsErr)
	}
	// services 是待填充的应用服务容器。
	services := &Services{}
	buildResaleSourcingServices(Dependencies{ResaleDependencies: resaleDeps, Logger: slog.Default()}, services)
	if services.resaleSourcing == nil || services.resaleDropship == nil {
		t.Fatal("真实 Store 下货源与直发队列服务应成功装配")
	}
	// ports 是投影给传输层的端口接口集合。
	ports := services.TransportPorts()
	if ports.ResaleSourcing == nil || ports.ResaleDropship == nil {
		t.Fatal("装配后传输层端口不应为 nil")
	}
	// providers 是装配后返回的平台清单。
	providers := ports.ResaleSourcing.ListProviders()
	if len(providers) != 3 {
		t.Fatalf("平台清单应包含 3 个预留平台，实际=%d", len(providers))
	}
	// _, createErr 验证无图片货源仍被应用层拦截（不触达外部平台）。
	if _, createErr := ports.ResaleSourcing.CreateOffer(ctx, 1, sourcing.CreateOfferInput{
		Platform: sourcing.Platform1688, SourceItemID: "offer-compose-1", Title: "测试货源",
		SourceURL: "https://detail.1688.com/offer/offer-compose-1.html",
	}); createErr == nil {
		t.Fatal("缺少本地图片 ID 的货源必须被应用层拒绝")
	}
	// syncResult、syncErr 验证空库下本地同步零外部请求且正常返回。
	syncResult, syncErr := ports.ResaleDropship.SyncPendingOrders(ctx, 1, 20)
	if syncErr != nil || syncResult.CreatedCount != 0 {
		t.Fatalf("空库同步应返回零新建: result=%+v err=%v", syncResult, syncErr)
	}

	// nilLoggerServices 验证不传 Logger 时使用 slog.Default() 仍能正常装配。
	nilLoggerServices := &Services{}
	buildResaleSourcingServices(Dependencies{ResaleDependencies: resaleDeps}, nilLoggerServices)
	if nilLoggerServices.resaleSourcing == nil || nilLoggerServices.resaleDropship == nil {
		t.Fatal("Logger 为 nil 时也应成功装配货源与直发服务")
	}

	// partialStore 缺少 ResaleSourcing 子仓储，使适配器工厂返回 nil 仓储以覆盖跳过装配分支。
	partialStore := db.NewStore(store.DB, store.Dialect)
	partialStore.ResaleSourcing = nil
	// partialDeps 基于不完整 Store 构造的转卖依赖工厂。
	partialDeps, partialDepsErr := adapter.NewResaleDependencies(partialStore)
	if partialDepsErr != nil {
		t.Fatalf("NewResaleDependencies(partialStore): %v", partialDepsErr)
	}
	// partialServices 保存缺少底层仓储时的装配结果。
	partialServices := &Services{}
	buildResaleSourcingServices(Dependencies{ResaleDependencies: partialDeps}, partialServices)
	if partialServices.resaleSourcing != nil || partialServices.resaleDropship != nil {
		t.Fatal("仓储适配器为 nil 时不得装配半成品服务")
	}
}
