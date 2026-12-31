package composition

import (
	"context"
	"path/filepath"
	"testing"

	"xianyu-go/internal/adapter"
	accountapp "xianyu-go/internal/application/account"
	lifecycleapp "xianyu-go/internal/application/lifecycle"
	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// findLifecycleComponent 按名称在生命周期组件列表中查找对应条目，未命中时返回 nil 指针。
func findLifecycleComponent(components []lifecycleapp.NamedComponent, name string) *lifecycleapp.NamedComponent {
	for index := range components { // index 是生命周期组件切片中待检查元素的下标。
		// entry 是当前检查的生命周期组件条目引用，仅在当前切片生命周期内有效。
		entry := &components[index]
		if entry.Name == name {
			return entry
		}
	}
	return nil
}

// TestBuildResaleDailyBriefServicesGuardsMissingInputs 验证缺容器或缺转卖依赖时跳过装配且不产生 typed-nil 端口或 worker。
func TestBuildResaleDailyBriefServicesGuardsMissingInputs(t *testing.T) {
	// 直接以 nil 服务容器调用验证防御分支不会 panic。
	buildResaleDailyBriefServices(Dependencies{}, nil)

	// nilBuilderServices 验证运行时状态适配在 nil RuntimeService 下返回纯 nil 端口。
	if buildResaleDailyBriefRuntimeStates(nil) != nil {
		t.Fatal("RuntimeService 为 nil 时运行状态端口必须为纯 nil")
	}

	// missingDepsServices 是未注入 ResaleDependencies 的空服务容器，两个简报端口与 worker 必须严格为 nil。
	missingDepsServices := &Services{}
	buildResaleDailyBriefServices(Dependencies{}, missingDepsServices)
	if missingDepsServices.resaleBriefPorts.ResaleDailyBrief != nil || missingDepsServices.resaleBriefPorts.ResaleAdvancedModels != nil {
		t.Fatal("缺少 ResaleDependencies 时两个简报接口必须严格 == nil")
	}
	if missingDepsServices.resaleBriefWorker != nil {
		t.Fatal("缺少 ResaleDependencies 时 resaleBriefWorker 必须为 nil")
	}
	// missingPorts 是缺依赖装配后的投影端口，用于确认嵌入字段也不会装箱 typed-nil。
	missingPorts := missingDepsServices.TransportPorts()
	if missingPorts.ResaleDailyBrief != nil || missingPorts.ResaleAdvancedModels != nil {
		t.Fatal("缺依赖装配后 TransportPorts 的两个简报接口必须严格 == nil")
	}
	if findLifecycleComponent(missingDepsServices.LifecycleComponents(), "resale-daily-brief") != nil {
		t.Fatal("未装配 worker 时 LifecycleComponents 不得包含 resale-daily-brief")
	}
}

// TestBuildResaleDailyBriefServicesAssemblesWithSQLiteStore 用真实临时 SQLite 验证完整装配、去噪 sink 接线与零平台调用生命周期。
func TestBuildResaleDailyBriefServicesAssemblesWithSQLiteStore(t *testing.T) {
	// ctx 是打开临时库、装配服务与启停 worker 的根上下文。
	ctx := context.Background()
	// sqlDB、dialect、openErr 分别是临时 SQLite 连接、方言与迁移打开结果。
	sqlDB, dialect, openErr := db.Open(ctx, filepath.Join(t.TempDir(), "resale-brief-composition.db"))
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
	// platformFactoryCalls 记录 MTOP 客户端工厂被解析的次数；装配、简报本地调用与启停都必须保持 0。
	platformFactoryCalls := 0
	// services 是待填充的应用服务集合；挂载真实 accountRuntime 以验证运行时状态闭包映射。
	services := &Services{
		accountRuntime: accountapp.NewRuntimeService(nil, nil),
	}
	// 预构造带快照写入器的行情去噪服务，验证组合根 sink 挂载后摘要能幂等落入批次表。
	assistanceServices := buildResaleAssistanceService(Dependencies{ResaleDependencies: resaleDeps}, nil)
	if assistanceServices == nil || assistanceServices.marketDenoise == nil {
		t.Fatal("真实 Store 下行情去噪服务应可装配")
	}

	// dependencies 是传给简报装配器的组合根依赖，Notifier 为 nil 时验证降级通知不阻断落库。
	dependencies := Dependencies{
		ResaleDependencies: resaleDeps,
		MTopClient: func() adapter.MTOPClient {
			platformFactoryCalls++
			return nil
		},
	}
	buildResaleDailyBriefServices(dependencies, services)

	// ports 是装配成功后的传输端口集合；两接口非 nil 且由 server_dependencies.go 编译期校验结构化兼容。
	ports := services.TransportPorts()
	if ports.ResaleDailyBrief == nil || ports.ResaleAdvancedModels == nil {
		t.Fatal("装配成功后 TransportPorts 的两个简报接口都必须非 nil")
	}
	if services.resaleBriefWorker == nil {
		t.Fatal("装配成功后 resaleBriefWorker 必须非 nil")
	}
	// component 是按名称查到的生命周期组件；名称必须为 resale-daily-brief 且底层 Component 非 nil。
	component := findLifecycleComponent(services.LifecycleComponents(), "resale-daily-brief")
	if component == nil || component.Component == nil {
		t.Fatal("LifecycleComponents 必须包含非 nil 的 resale-daily-brief 组件")
	}

	// settings 通过端口读取默认简报设置，应为默认关闭且时间字段合法。
	settings, settingsErr := ports.ResaleDailyBrief.GetDailyBriefSettings(ctx, 1)
	if settingsErr != nil || settings.Enabled {
		t.Fatalf("默认简报设置应为 Enabled=false 且无错误，实际 settings=%+v err=%v", settings, settingsErr)
	}
	// preview 以 useAI=false 读取规则预览：空库正常返回且不写运行表、不发 AI 请求。
	preview, previewErr := ports.ResaleDailyBrief.PreviewDailyBrief(ctx, 1, false)
	if previewErr != nil || preview.Run.TextSource != resaleapp.BriefTextSourceRule {
		t.Fatalf("空库 useAI=false 预览应走规则文案且无错误，实际 source=%s err=%v", preview.Run.TextSource, previewErr)
	}
	// snapshot 读取进阶模型三模型快照，空库下三模型均应处于未解锁门槛状态且 Warnings 非 nil。
	snapshot, snapshotErr := ports.ResaleAdvancedModels.GetAdvancedModelsSnapshot(ctx, 1)
	if snapshotErr != nil || snapshot.GateReached || snapshot.Warnings == nil {
		t.Fatalf("空库进阶模型快照应未达门槛且 Warnings 非 nil，实际 snapshot=%+v err=%v", snapshot, snapshotErr)
	}
	// bocpd 对未达批数门槛的关键词只读本地批次表，应返回 insufficient_batches 且不发平台请求。
	bocpd, bocpdErr := ports.ResaleAdvancedModels.GetBOCPDObservation(ctx, 1, "保温杯", 500)
	if bocpdErr != nil || bocpd.Status != "insufficient_batches" {
		t.Fatalf("空库 BOCPD 查询应返回 insufficient_batches 且无错误，实际 result=%+v err=%v", bocpd, bocpdErr)
	}
	// statesFn 是已装配 accountRuntime 时生成的运行状态映射闭包；RuntimePort 为 nil 时返回空 map 且无错误。
	statesFn := buildResaleDailyBriefRuntimeStates(services.accountRuntime)
	if statesFn == nil {
		t.Fatal("非 nil accountRuntime 应生成非 nil 运行状态闭包")
	}
	// states、statesErr 分别是闭包返回的账号状态映射与读取错误。
	states, statesErr := statesFn(ctx)
	if statesErr != nil || states == nil {
		t.Fatalf("运行状态闭包应返回非 nil map 且无错误，实际 states=%v err=%v", states, statesErr)
	}
	// 空库行情去噪只读本地样本表且已挂载快照写入器；0 样本不写批次也不触发任何平台请求。
	if _, denoiseErr := assistanceServices.DenoiseMarketSamples(ctx, 1, "保温杯", 30); denoiseErr != nil {
		t.Fatalf("空库行情去噪读取失败: %v", denoiseErr)
	}

	// Start 后立即 Close 验证 Start 幂等与 Close 幂等；空库启用用户为 0，立即扫描秒回。
	if startErr := component.Component.Start(ctx); startErr != nil {
		t.Fatalf("启动简报 worker 失败: %v", startErr)
	}
	// startAgainErr 保存重复调用 Start 的返回值，用于验证幂等性。
	if startAgainErr := component.Component.Start(ctx); startAgainErr != nil {
		t.Fatalf("重复启动简报 worker 应幂等成功: %v", startAgainErr)
	}
	// closeErr 保存首次关闭 worker 的返回错误。
	if closeErr := component.Component.Close(ctx); closeErr != nil {
		t.Fatalf("关闭简报 worker 失败: %v", closeErr)
	}
	// closeAgainErr 保存重复调用 Close 的返回值，用于验证幂等性。
	if closeAgainErr := component.Component.Close(ctx); closeAgainErr != nil {
		t.Fatalf("重复关闭简报 worker 应幂等成功: %v", closeAgainErr)
	}
	if platformFactoryCalls != 0 {
		t.Fatalf("装配、本地简报/进阶查询与 worker 启停不得解析 MTOP 客户端，实际调用 %d 次", platformFactoryCalls)
	}
}
