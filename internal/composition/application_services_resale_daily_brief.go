package composition

import (
	"context"
	"log/slog"

	"xianyu-go/internal/adapter"
	accountapp "xianyu-go/internal/application/account"
	lifecycleapp "xianyu-go/internal/application/lifecycle"
	resaleapp "xianyu-go/internal/application/resale"
)

// ResaleDailyBriefPort 是组合层向 transport 投影的每日经营简报窄端口，与 server.ResaleDailyBriefPort 结构化兼容。
type ResaleDailyBriefPort interface {
	// GetDailyBriefSettings 读取指定用户的每日简报开关与推送时间设置（0 MTOP）。
	GetDailyBriefSettings(ctx context.Context, userID int64) (resaleapp.DailyBriefSettings, error)
	// UpdateDailyBriefSettings 校验并保存指定用户的每日简报开关与推送时间设置（0 MTOP）。
	UpdateDailyBriefSettings(ctx context.Context, userID int64, settings resaleapp.DailyBriefSettings) (resaleapp.DailyBriefSettings, error)
	// ListDailyBriefRuns 按倒序返回指定用户最近的简报运行记录，limit 合法范围为 1 到 50（0 MTOP）。
	ListDailyBriefRuns(ctx context.Context, userID int64, limit int) ([]resaleapp.DailyBriefRun, error)
	// PreviewDailyBrief 按当前本地事实计算一次简报预览，不写运行表也不发送通知；useAI 为 true 时至多 1 次文本模型调用。
	PreviewDailyBrief(ctx context.Context, userID int64, useAI bool) (resaleapp.DailyBriefResult, error)
	// SendDailyBrief 立即生成并持久化一次手动简报，落库成功后投递到用户启用的通知渠道；文本模型至多调用 1 次。
	SendDailyBrief(ctx context.Context, userID int64) (resaleapp.DailyBriefResult, error)
}

// ResaleAdvancedModelsPort 是组合层向 transport 投影的进阶只读观察模型窄端口，与 server.ResaleAdvancedModelsPort 结构化兼容。
type ResaleAdvancedModelsPort interface {
	// GetAdvancedModelsSnapshot 返回 JS 价差、MVT 流动性切换与分数凯利三模型的只读观察快照（0 MTOP、0 AI）。
	GetAdvancedModelsSnapshot(ctx context.Context, userID int64) (resaleapp.AdvancedModelsSnapshot, error)
	// GetBOCPDObservation 返回指定关键词与跌幅门限下的低频贝叶斯在线变点观察结果（0 MTOP、0 AI）。
	GetBOCPDObservation(ctx context.Context, userID int64, keyword string, minDropBps int) (resaleapp.BOCPDResult, error)
}

// ResaleBriefTransportPorts 聚合每日经营简报与进阶只读观察模型的 HTTP 窄端口；未装配时两个接口均严格为 nil。
type ResaleBriefTransportPorts struct {
	// ResaleDailyBrief 是每日经营简报窄端口；未装配时为纯 nil 接口。
	ResaleDailyBrief ResaleDailyBriefPort
	// ResaleAdvancedModels 是进阶只读观察模型窄端口；未装配时为纯 nil 接口。
	ResaleAdvancedModels ResaleAdvancedModelsPort
}

// buildResaleDailyBriefRuntimeStates 把账号运行时服务适配为简报指标读取的非敏感运行时状态映射端口。
// runtimeService 为 nil 时返回 nil 端口，应用层据此省略运行时在线状态统计而不报错。
func buildResaleDailyBriefRuntimeStates(runtimeService *accountapp.RuntimeService) resaleapp.RuntimeStatesFunc {
	if runtimeService == nil {
		return nil
	}
	return func(ctx context.Context) (map[string]string, error) {
		// statuses、err 分别是账号 ID 到运行时状态结构体的快照映射及其读取错误；只提取非敏感的 State 字段。
		statuses, err := runtimeService.RuntimeStatuses(ctx)
		if err != nil {
			return nil, err
		}
		// states 是账号 ID 到运行时状态名的精简映射，供简报聚合在线/异常账号计数。
		states := make(map[string]string, len(statuses))
		for accountID, status := range statuses { // accountID 是账号主键字符串；status 是该账号的运行时状态快照。
			states[accountID] = status.State
		}
		return states, nil
	}
}

// buildResaleDailyBriefServices 装配每日经营简报与进阶只读观察模型服务。
// dependencies 是进程组合根依赖；services 是正在填充的应用服务集合。
// 两个能力均为可选增强：缺容器、缺转卖依赖或构造失败只记 Warn 并保持端口与生命周期组件为纯 nil，绝不阻断启动。
// 装配期只构造本地对象，不解析 MTOP 客户端、不发起平台请求或文本模型请求。
func buildResaleDailyBriefServices(dependencies Dependencies, services *Services) {
	// logger 记录可降级装配失败原因；组合根未显式注入日志器时退回进程默认日志器。
	logger := dependencies.Logger
	if logger == nil {
		logger = slog.Default()
	}
	if services == nil || dependencies.ResaleDependencies == nil {
		logger.Warn("每日经营简报与进阶模型跳过装配：缺少服务容器或转卖依赖入口")
		return
	}
	// repo 同一实例同时实现 DailyBriefStore 与 AdvancedModelsStore 两个窄存储接口。
	repo := dependencies.ResaleDependencies.NewResaleBriefRepository()
	// costRepo 复用转卖台账仓储的成本参数读写能力，供简报毛利参数与进阶模型凯利参数读取。
	costRepo := dependencies.ResaleDependencies.NewResaleRepository()
	if repo == nil || costRepo == nil {
		logger.Warn("每日经营简报与进阶模型跳过装配：本地仓储适配器缺失")
		return
	}
	// storePort 是日简存储窄接口，显式用已判非 nil 的具体仓储赋值以杜绝 typed-nil。
	var storePort resaleapp.DailyBriefStore = repo
	// advancedStorePort 是进阶模型存储窄接口，与日简共用同一实例。
	var advancedStorePort resaleapp.AdvancedModelsStore = repo
	// costsPort 是成本参数读取窄接口，显式判非 nil 后赋值。
	var costsPort resaleapp.CostSettingsRepository = costRepo

	// briefTextAIImpl 是自带用量账本的简报点评文本模型适配器；未配置 AI 时由应用层回退规则文案。
	briefTextAIImpl := dependencies.ResaleDependencies.NewResaleBriefTextAI().WithResaleAIBudgetGate(dependencies.ResaleDependencies.NewResaleAIBudgetGate())
	// textAIPort 是判 nil 后的文本模型接口；具体指针为 nil 时保持纯 nil 接口。
	var textAIPort resaleapp.DailyBriefTextAI
	if briefTextAIImpl != nil {
		textAIPort = briefTextAIImpl
	}
	// briefNotifierImpl 是简报通知适配器；底层 Notifier 为 nil 时适配器内部返回 (0, nil) 不阻断落库。
	briefNotifierImpl := adapter.NewResaleDailyBriefNotifier(dependencies.Notifier)
	// notifierPort 是判 nil 后的通知接口。
	var notifierPort resaleapp.DailyBriefNotifier
	if briefNotifierImpl != nil {
		notifierPort = briefNotifierImpl
	}
	// runtimeStates 把 Services 上已装配的账号运行时服务映射为非敏感状态端口；未装配时为 nil。
	runtimeStates := buildResaleDailyBriefRuntimeStates(services.accountRuntime)

	// dailyBriefSvc、briefErr 分别是每日简报服务及其构造错误；构造成功后同时充当 HTTP 端口与生命周期组件。
	dailyBriefSvc, briefErr := resaleapp.NewDailyBriefService(storePort, costsPort, textAIPort, notifierPort, runtimeStates, nil)
	if briefErr != nil {
		logger.Warn("每日经营简报降级为未装配：服务构造失败", "error", briefErr)
		return
	}
	// advancedSvc、advancedErr 分别是进阶只读模型服务及其构造错误。
	advancedSvc, advancedErr := resaleapp.NewAdvancedModelsService(advancedStorePort, costsPort, nil)
	if advancedErr != nil {
		logger.Warn("进阶观察模型降级为未装配：服务构造失败", "error", advancedErr)
		return
	}
	// 两个服务均构造成功后一次性写入端口聚合与生命周期组件，避免任何半装配中间状态对外可见。
	// dailyBriefPort 是简报 HTTP 窄端口接口形态，底层为已构造成功的具体服务。
	var dailyBriefPort ResaleDailyBriefPort = dailyBriefSvc
	// advancedPort 是进阶模型 HTTP 窄端口接口形态。
	var advancedPort ResaleAdvancedModelsPort = advancedSvc
	// workerComponent 是简报定时扫描器的生命周期组件接口形态。
	var workerComponent lifecycleapp.Component = dailyBriefSvc
	services.resaleBriefPorts = ResaleBriefTransportPorts{
		ResaleDailyBrief:     dailyBriefPort,
		ResaleAdvancedModels: advancedPort,
	}
	services.resaleBriefWorker = workerComponent
}
