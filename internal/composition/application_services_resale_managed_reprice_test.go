package composition

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"xianyu-go/internal/adapter"
	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// TestBuildResaleManagedRepriceServicesGuardsMissingInputs 验证缺少容器或转卖依赖时跳过装配且不产生 typed-nil 端口。
func TestBuildResaleManagedRepriceServicesGuardsMissingInputs(t *testing.T) {
	// 直接以 nil 服务容器调用验证防御分支不会 panic。
	buildResaleManagedRepriceServices(Dependencies{}, nil)

	// emptyServices 是未注入任何依赖的空服务容器，其 TransportPorts 两个新端口必须严格为 nil 接口。
	emptyServices := &Services{}
	// emptyPorts 是空服务容器投影出的传输端口集合。
	if emptyPorts := emptyServices.TransportPorts(); emptyPorts.ResaleStaleAdvice != nil || emptyPorts.ResaleManagedReprice != nil {
		t.Fatal("空 Services 投影出的参谋与托管端口必须严格为 nil")
	}

	// missingDepsServices 验证缺少 ResaleDependencies 时字段保持 nil 且不装箱。
	missingDepsServices := &Services{}
	buildResaleManagedRepriceServices(Dependencies{}, missingDepsServices)
	if missingDepsServices.resaleStaleAdvice != nil || missingDepsServices.resaleManagedReprice != nil {
		t.Fatal("缺少 ResaleDependencies 时不应装配参谋或托管服务")
	}
	// missingPorts 是缺依赖装配后的传输端口集合，用于校验无 typed-nil。
	if missingPorts := missingDepsServices.TransportPorts(); missingPorts.ResaleStaleAdvice != nil || missingPorts.ResaleManagedReprice != nil {
		t.Fatal("缺依赖装配后 TransportPorts 的两个接口必须严格 == nil")
	}

	// onlyManagedServices 验证仅装配托管服务时参谋端口仍为纯 nil 接口而托管端口非 nil。
	onlyManagedServices := &Services{resaleManagedReprice: &resaleapp.ManagedRepriceService{}}
	// onlyManagedPorts 是仅托管就绪时的端口投影。
	onlyManagedPorts := onlyManagedServices.TransportPorts()
	if onlyManagedPorts.ResaleStaleAdvice != nil || onlyManagedPorts.ResaleManagedReprice == nil {
		t.Fatal("仅托管就绪时参谋端口必须为 nil 且托管端口非 nil")
	}
}

// TestBuildResaleManagedRepriceServicesAssemblesWithSQLiteStore 用真实临时 SQLite 验证完整装配与本地只读端口可用，且装配期零平台调用。
func TestBuildResaleManagedRepriceServicesAssemblesWithSQLiteStore(t *testing.T) {
	// ctx 是打开临时库与读取托管默认设置的上下文。
	ctx := context.Background()
	// sqlDB、dialect、openErr 分别是临时 SQLite 连接、方言和迁移打开结果。
	sqlDB, dialect, openErr := db.Open(ctx, filepath.Join(t.TempDir(), "resale-managed-composition.db"))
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
	// platformFactoryCalls 记录 MTOP 客户端工厂被解析的次数；装配与本地设置读取都必须保持 0。
	platformFactoryCalls := 0
	// services 是待填充的应用服务集合；MTopClient 工厂返回 nil 模拟未登录平台场景。
	services := &Services{}
	buildResaleManagedRepriceServices(Dependencies{
		ResaleDependencies: resaleDeps,
		MTopClient: func() adapter.MTOPClient {
			platformFactoryCalls++
			return nil
		},
	}, services)

	if services.resaleStaleAdvice == nil || services.resaleManagedReprice == nil {
		t.Fatal("真实 Store 下参谋与托管服务都必须装配成功（MTopClient 为 nil 不阻断本地能力）")
	}
	// ports 是装配成功后的传输端口集合，同时校验结构化兼容 server 窄端口。
	ports := services.TransportPorts()
	if ports.ResaleStaleAdvice == nil || ports.ResaleManagedReprice == nil {
		t.Fatal("装配成功后 TransportPorts 的两个窄端口都必须非 nil")
	}
	// settings 通过投影端口读取默认全局开关与熔断列表，验证 0 MTOP 本地 CRUD 可用。
	settings, settingsErr := ports.ResaleManagedReprice.GetManagedSettings(ctx, 1)
	if settingsErr != nil || settings.Enabled || settings.Circuits == nil {
		t.Fatalf("默认托管设置应为 Enabled=false、非 nil Circuits 且无错误，实际 settings=%+v err=%v", settings, settingsErr)
	}
	// policies 通过投影端口读取空白名单列表，应为非 nil 空切片。
	policies, policiesErr := ports.ResaleManagedReprice.ListManagedPolicies(ctx, 1)
	if policiesErr != nil || policies == nil || len(policies) != 0 {
		t.Fatalf("空库白名单应为非 nil 空切片，实际 policies=%v err=%v", policies, policiesErr)
	}
	if platformFactoryCalls != 0 {
		t.Fatalf("装配与本地设置读取不得解析 MTOP 客户端，实际调用 %d 次", platformFactoryCalls)
	}
}

// TestApplicationServicesLineCountWithinLimit 守护 application_services.go 行数不超过 780 行上限。
func TestApplicationServicesLineCountWithinLimit(t *testing.T) {
	// raw 是 application_services.go 的原始字节内容。
	raw, readErr := os.ReadFile("application_services.go")
	if readErr != nil {
		t.Fatalf("读取 application_services.go 失败: %v", readErr)
	}
	// lineCount 按换行符计数文件行数。
	lineCount := len(strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n"))
	if lineCount > 780 {
		t.Fatalf("application_services.go 行数必须 <=780，实际 %d", lineCount)
	}
}
