package composition

import (
	readinessapp "xianyu-go/internal/application/readiness"
)

// buildReadinessService 构造开卖就绪自检与店铺话术草拟应用服务，任何失败都降级为 nil。
//
// 降级范围包括：自检适配器工厂缺失（组合根未接入自检用例）、必需端口缺失导致构造失败、草拟适配器构造失败。
// 三种情况都只让自检三个端点落固定文案，不阻断进程启动：自检是可增强项，
// 让「自检不可用」拖垮整个进程会让使用者连商品、订单与自动化都用不了。
//
// 返回值必须是具体指针而不是端口接口：调用方按 == nil 识别「能力未接入」，
// 而 nil 指针装进接口后不等于 nil，传输层的兜底会失效并在首次调用时 panic。
//
// 草拟端口必须先判空再装入接口字段，理由与返回值相同：应用层靠 s.drafter == nil 识别草拟能力未装配，
// 把 nil 指针装进接口会让这个判断失效，账号归属校验后的首次模型调用直接空指针崩溃。
func buildReadinessService(dependencies Dependencies) *readinessapp.Service {
	// readinessDependencies 是自检适配器工厂；nil 表示组合根未接入自检用例。
	readinessDependencies := dependencies.ReadinessDependencies
	if readinessDependencies == nil {
		return nil
	}
	// drafter、drafterErr 分别是店铺话术草拟适配器及其构造错误；构造失败只让草拟端点不可用，快照与深度检测照常。
	drafter, drafterErr := readinessDependencies.NewShopContentDrafter()
	// drafterPort 是判空后才装入的草拟端口；保持 nil 接口表示草拟能力未装配。
	var drafterPort readinessapp.ShopContentDrafterPort
	if drafterErr == nil && drafter != nil {
		drafterPort = drafter
	}
	// service、serviceErr 分别是自检应用服务及其构造错误；六个必需端口任一缺失时应用层返回 ErrUnavailable。
	service, serviceErr := readinessapp.NewService(
		readinessDependencies.NewAccountFacts(),
		readinessDependencies.NewAIConfigFacts(),
		readinessDependencies.NewAIConnectivity(),
		readinessDependencies.NewBudgetFacts(),
		readinessDependencies.NewNotificationFacts(),
		readinessDependencies.NewReplyFacts(),
		readinessDependencies.NewDraftContext(),
		drafterPort,
	)
	if serviceErr != nil {
		return nil
	}
	return service
}
