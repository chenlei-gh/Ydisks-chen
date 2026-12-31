package composition

import (
	"context"
	"log/slog"
	"time"

	"xianyu-go/internal/adapter"
	resaleapp "xianyu-go/internal/application/resale"
)

// ResaleStaleAdvicePort 是组合层向 transport 投影的滞销调价与换题建议窄端口，与 server.ResaleStaleAdvicePort 结构化兼容。
type ResaleStaleAdvicePort interface {
	// StaleAdvice 返回指定采购单的分段阶梯调价建议、买家出价信号与擦亮状态（0 MTOP）。
	StaleAdvice(ctx context.Context, userID, purchaseID int64) (resaleapp.StaleAdviceResult, error)
	// CopyAdvice 返回指定采购单的换题标题与描述建议（0 MTOP，不提供写回）。
	CopyAdvice(ctx context.Context, userID, purchaseID int64) (resaleapp.CopyAdviceResult, error)
}

// ResaleManagedRepricePort 是组合层向 transport 投影的白名单托管降价窄端口，与 server.ResaleManagedRepricePort 结构化兼容。
type ResaleManagedRepricePort interface {
	// GetManagedSettings 读取全局托管开关与用户熔断记录列表。
	GetManagedSettings(ctx context.Context, userID int64) (resaleapp.ManagedSettings, error)
	// SetManagedEnabled 设置全局托管开关并返回最新设置视图。
	SetManagedEnabled(ctx context.Context, userID int64, enabled bool) (resaleapp.ManagedSettings, error)
	// ListManagedPolicies 返回用户全部白名单策略视图（含有效底价、熔断与擦亮状态）。
	ListManagedPolicies(ctx context.Context, userID int64) ([]resaleapp.ManagedPolicyView, error)
	// UpsertManagedPolicy 新增或更新单品白名单策略。
	UpsertManagedPolicy(ctx context.Context, userID int64, input resaleapp.ManagedPolicyUpsertInput) (resaleapp.ManagedPolicyView, error)
	// ResetManagedCircuit 人工确认复位指定账号的持久熔断记录。
	ResetManagedCircuit(ctx context.Context, userID int64, cookieID string) (resaleapp.ManagedCircuit, error)
	// RunManagedOnce 同步执行一轮托管检查（单轮最多一件商品进入平台改价链路）。
	RunManagedOnce(ctx context.Context, userID int64) (resaleapp.ManagedRunResult, error)
}

// buildResaleManagedRepriceServices 装配滞销调价/换题参谋与白名单托管降价服务。
// dependencies 是进程组合根依赖；services 是正在填充的应用服务集合。
// 参谋与托管均为可选增强：缺依赖或构造失败只记 Warn 并保持对应字段为 nil（HTTP 落 500），绝不阻断启动。
// 装配期只做本地对象构造，不解析 MTOP 客户端、不发起任何平台请求或文本模型请求。
func buildResaleManagedRepriceServices(dependencies Dependencies, services *Services) {
	// logger 记录可降级装配失败原因；组合根未显式注入日志器时退回进程默认日志器。
	logger := dependencies.Logger
	if logger == nil {
		logger = slog.Default()
	}
	if services == nil || dependencies.ResaleDependencies == nil {
		logger.Warn("滞销参谋与托管降价跳过装配：缺少服务容器或转卖依赖入口")
		return
	}
	// repo 同一实例承载托管策略/开关/熔断存储与采购、底价、参考价、擦亮、买家消息只读事实端口。
	repo := dependencies.ResaleDependencies.NewResaleManagedRepriceRepository()
	// samples 提供已落库行情样本的本地查询，阶梯公式只使用本地样本与买家信号。
	samples := dependencies.ResaleDependencies.NewResaleMarketRepository()
	// events 复用既有改价审计仓储，使托管与手动改价共享同一 platform_contacted 配额与审计表。
	events := dependencies.ResaleDependencies.NewResaleRepriceRepository()
	if repo == nil || samples == nil || events == nil {
		logger.Warn("滞销参谋与托管降价跳过装配：本地仓储适配器缺失")
		return
	}
	// clientProvider 延迟到真正执行平台改价时才解析 MTOP 客户端；工厂未注入时返回 nil 交运行期保守处理。
	clientProvider := func() adapter.MTOPClient {
		if dependencies.MTopClient == nil {
			return nil
		}
		return dependencies.MTopClient()
	}
	// repricer 复用受控在售改价适配器；未登录平台（MTopClient 为 nil）不影响设置与白名单本地 CRUD 装配。
	repricer := dependencies.ResaleDependencies.NewResaleRepricer(clientProvider)
	if repricer == nil {
		logger.Warn("托管降价跳过装配：改价执行适配器缺失")
		return
	}
	// clockFn 统一为两个应用服务提供 Unix 秒时钟。
	clockFn := func() int64 { return time.Now().Unix() }
	// textAI 封装滞销调价说明与换题草稿的单次文本模型调用及用量记账；未配置模型时由应用层规则回退。
	textAI := adapter.NewResaleStaleTextAI(
		dependencies.ResaleDependencies.NewResaleStaleAIConfigReader(),
		dependencies.ResaleDependencies.NewResaleAIUsage(),
	).WithResaleAIBudgetGate(dependencies.ResaleDependencies.NewResaleAIBudgetGate())

	// staleAdvice 是分段阶梯调价与换题文案参谋服务；两个能力共享同一个无状态服务实例。
	staleAdvice, staleErr := resaleapp.NewStaleAdviceService(repo, samples, repo, textAI, clockFn)
	if staleErr != nil {
		logger.Warn("滞销调价与换题参谋降级为未装配：服务构造失败", "error", staleErr)
	} else {
		services.resaleStaleAdvice = staleAdvice
	}

	// notifier 是托管降价通知适配器；未配置通知器时返回空接口，应用层安全跳过推送。
	notifier := adapter.NewResaleManagedRepriceNotifier(dependencies.Notifier)
	// managedReprice 是白名单托管降价服务；notifier 为 nil 时仍可正常构造。
	managedReprice, managedErr := resaleapp.NewManagedRepriceService(repo, repo, samples, repricer, events, notifier, clockFn) // managedErr 保存托管服务构造失败原因
	if managedErr != nil {
		logger.Warn("托管降价降级为未装配：服务构造失败", "error", managedErr)
	} else {
		services.resaleManagedReprice = managedReprice
	}
}
