package adapter

import (
	"context"
	"errors"
	"strings"
	"time"

	notificationsapp "xianyu-go/internal/application/notifications"
	readinessapp "xianyu-go/internal/application/readiness"
	settingsapp "xianyu-go/internal/application/settings"
	"xianyu-go/internal/db"
)

// 开卖就绪自检读取系统设置时使用的键名；这四个键都不属于敏感白名单，因此可以按普通设置读取。
const (
	// readinessAIURLSettingKey 是 AI 服务地址的系统设置键。
	readinessAIURLSettingKey = "ai_api_url"
	// readinessAIModelSettingKey 是 AI 文本模型名称的系统设置键。
	readinessAIModelSettingKey = "ai_model"
	// readinessAIVisionModelSettingKey 是 AI 视觉模型名称的系统设置键。
	readinessAIVisionModelSettingKey = "ai_vision_model"
	// readinessAILightModelSettingKey 是 AI 轻量层模型名称的系统设置键。
	readinessAILightModelSettingKey = "ai_light_model"
	// readinessAIKeyConfiguredSettingKey 是脱敏系统设置替敏感键生成的已配置标记键；读取它只得到「true」而不触碰密钥明文。
	readinessAIKeyConfiguredSettingKey = "ai_api_key_configured"
)

// readinessRecentUsageDays 是自检展示 AI 用量的固定窗口天数（含今日）；口径与设置用例的默认窗口保持一致。
const readinessRecentUsageDays = 7

// readinessUsageDateLayout 是 AI 用量聚合使用的日期格式。
const readinessUsageDateLayout = "2006-01-02"

// readinessChannelService 是通知渠道深度检测所需的最小能力，由既有通知渠道应用服务满足。
// 本接口由本适配器（消费者）定义并保持最小，只声明自检真正调用的两个方法，避免把渠道 CRUD 表面带进自检。
type readinessChannelService interface {
	// ListChannels 返回指定用户的非敏感渠道摘要，不含渠道配置与任何凭证。
	ListChannels(ctx context.Context, userID int64) ([]notificationsapp.ChannelSummary, error)
	// TestChannel 校验渠道归属后真实发送一条固定格式测试通知；该调用会产生真实外部副作用。
	TestChannel(ctx context.Context, userID, channelID int64, now time.Time) error
}

// ReadinessDependencies 封装开卖就绪自检与草拟所需的全部窄适配器构造能力。
// 它只在 adapter 内部持有数据库入口，不向 Server 或应用层暴露数据库模型；
// 所有端口实现都只读取非敏感事实或已配置标记，严禁读取 Cookie、Token、密码、API 密钥与渠道配置明文。
type ReadinessDependencies struct {
	// store 是自检适配器共享的数据库入口，不向 Server 或应用层暴露。
	store *db.Store
	// settings 是系统设置读取入口，只用于读取非敏感设置键与敏感键的已配置标记。
	settings *SettingsRepository
	// settingsService 是既有设置应用服务；AI 连通性深度检测复用它的连接测试，不新建任何 AI 客户端。
	settingsService *settingsapp.Service
	// channels 是既有通知渠道应用服务的窄投影；缺失时通知渠道读取与深度检测都不可用。
	channels readinessChannelService
}

// NewReadinessDependencies 构造开卖就绪自检依赖；缺少数据库入口时立即返回错误，避免半构造对象被使用。
// store 是数据库聚合入口；settingsService 与 channelService 由组合根注入，缺失时对应的深度检测能力不可用。
// 两者都以具体指针类型入参并在装配前显式判空：把 nil 指针直接装进接口字段会形成 typed-nil，生产首次调用即 panic。
func NewReadinessDependencies(store *db.Store, settingsService *settingsapp.Service, channelService *notificationsapp.ChannelService) (*ReadinessDependencies, error) {
	if store == nil {
		return nil, errors.New("开卖就绪依赖 Store 不能为空")
	}
	// dependencies 保存构造好的自检依赖；两个可选依赖在判空后才装入接口字段。
	dependencies := &ReadinessDependencies{store: store, settings: NewSettingsRepository(store), settingsService: settingsService}
	if channelService != nil {
		dependencies.channels = channelService
	}
	return dependencies, nil
}

// NewAccountFacts 创建账号事实适配器；nil 接收者返回 nil 以便组合根统一判空。
func (d *ReadinessDependencies) NewAccountFacts() readinessapp.AccountFactsPort {
	if d == nil {
		return nil
	}
	return &ReadinessAccountFacts{store: d.store}
}

// NewAIConfigFacts 创建 AI 配置事实适配器；nil 接收者返回 nil 以便组合根统一判空。
func (d *ReadinessDependencies) NewAIConfigFacts() readinessapp.AIConfigFactsPort {
	if d == nil {
		return nil
	}
	return &ReadinessAIConfigFacts{settings: d.settings}
}

// NewAIConnectivity 创建 AI 连通性深度检测适配器；nil 接收者返回 nil 以便组合根统一判空。
func (d *ReadinessDependencies) NewAIConnectivity() readinessapp.AIConnectivityPort {
	if d == nil {
		return nil
	}
	return &ReadinessAIConnectivity{settings: d.settings, settingsService: d.settingsService}
}

// NewBudgetFacts 创建 AI 预算与用量事实适配器；nil 接收者返回 nil 以便组合根统一判空。
func (d *ReadinessDependencies) NewBudgetFacts() readinessapp.BudgetFactsPort {
	if d == nil {
		return nil
	}
	return &ReadinessBudgetFacts{store: d.store}
}

// NewNotificationFacts 创建通知渠道事实适配器；nil 接收者返回 nil 以便组合根统一判空。
func (d *ReadinessDependencies) NewNotificationFacts() readinessapp.NotificationFactsPort {
	if d == nil {
		return nil
	}
	return &ReadinessNotificationFacts{channels: d.channels}
}

// NewReplyFacts 创建话术现状事实适配器；nil 接收者返回 nil 以便组合根统一判空。
func (d *ReadinessDependencies) NewReplyFacts() readinessapp.ReplyFactsPort {
	if d == nil {
		return nil
	}
	return &ReadinessReplyFacts{store: d.store}
}

// NewDraftContext 创建草拟上下文适配器；nil 接收者返回 nil 以便组合根统一判空。
func (d *ReadinessDependencies) NewDraftContext() readinessapp.DraftContextPort {
	if d == nil {
		return nil
	}
	return &ReadinessDraftContext{store: d.store, settings: d.settings}
}

// NewShopContentDrafter 创建店铺话术草拟适配器；nil 接收者或数据库入口缺失时返回错误。
// 返回具体指针而不是接口：组合根必须先判空再装入接口字段，否则 nil 指针会形成 typed-nil，
// 让应用层的「草拟能力未装配」判断失效并在首次调用时 panic。
func (d *ReadinessDependencies) NewShopContentDrafter() (*ReadinessShopContentDrafter, error) {
	if d == nil || d.store == nil {
		return nil, errors.New("开卖就绪依赖未初始化")
	}
	return NewReadinessShopContentDrafterFromStore(d.store)
}

// ReadinessAccountFacts 把账号摘要、启用状态、续期计划与维护计划适配为自检账号事实。
// 本适配器只读取非敏感摘要与续期计划记录的结构性字段，严禁调用任何解密 Cookie 的数据库方法。
type ReadinessAccountFacts struct {
	// store 保存数据库聚合入口，仅在适配器内部使用。
	store *db.Store
}

// ListAccountFacts 返回指定用户名下全部账号的自检事实。
// ctx 绑定调用方取消信号；userID 是自检归属用户；返回值是不含任何凭证的账号事实切片。
func (r *ReadinessAccountFacts) ListAccountFacts(ctx context.Context, userID int64) ([]readinessapp.AccountFact, error) {
	if r == nil || r.store == nil || r.store.Cookies == nil {
		return nil, errors.New("开卖就绪账号事实适配器未初始化")
	}
	// summaries、summaryErr 保存非敏感账号摘要及查询错误。
	summaries, summaryErr := r.store.Cookies.ListSummaries(ctx, userID)
	if summaryErr != nil {
		return nil, normalizeReadinessError(summaryErr)
	}
	// facts 保存转换后的自检账号事实。
	facts := make([]readinessapp.AccountFact, 0, len(summaries))
	// summary 是当前转换的账号摘要。
	for _, summary := range summaries {
		// fact 是当前账号的自检事实骨架，启用状态、续期计划与维护计划随后补齐。
		fact := readinessapp.AccountFact{
			CookieID: summary.ID, AutoConfirm: summary.AutoConfirm,
			AutoConsign: summary.AutoConsign, AutoBargain: summary.AutoBargain,
		}
		// enabled、statusErr 保存账号启用状态及查询错误；账号确实存在时状态查询不会失败。
		enabled, statusErr := r.store.Cookies.Status(ctx, summary.ID)
		if statusErr != nil {
			return nil, normalizeReadinessError(statusErr)
		}
		fact.Enabled = enabled
		r.applySchedule(ctx, summary.ID, &fact)
		r.applyTaskSettings(ctx, summary.ID, &fact)
		facts = append(facts, fact)
	}
	return facts, nil
}

// applySchedule 把账号的 Cookie 续期计划记录补进自检事实；记录不存在只标记缺失，不视为读取失败。
// ctx 绑定调用方取消信号；cookieID 是账号标识；fact 是待补齐的自检事实指针。
func (r *ReadinessAccountFacts) applySchedule(ctx context.Context, cookieID string, fact *readinessapp.AccountFact) {
	if r.store.Renewal == nil {
		return
	}
	// schedule、scheduleErr 保存续期计划记录及查询错误；记录缺失时数据库返回 ErrNotFound。
	schedule, scheduleErr := r.store.Renewal.GetCookieRefreshSchedule(ctx, cookieID)
	if scheduleErr != nil || schedule == nil {
		return
	}
	fact.SchedulePresent = true
	fact.ScheduleDisabled = schedule.Disabled
	fact.ConsecutiveFailures = schedule.ConsecutiveFailures
	fact.ExpireAtUnix = schedule.ExpireAt
}

// applyTaskSettings 把账号的自动评价与商品擦亮计划补进自检事实；读取失败时保持默认关闭，不影响其它检查项。
// ctx 绑定调用方取消信号；cookieID 是账号标识；fact 是待补齐的自检事实指针。
func (r *ReadinessAccountFacts) applyTaskSettings(ctx context.Context, cookieID string, fact *readinessapp.AccountFact) {
	if r.store.AccountTasks == nil {
		return
	}
	// settings、settingsErr 保存账号任务设置及查询错误；无记录时数据库返回默认关闭。
	settings, settingsErr := r.store.AccountTasks.Get(ctx, cookieID)
	if settingsErr != nil {
		return
	}
	fact.AutoRateEnabled = settings.AutoRateEnabled
	fact.AutoPolishEnabled = settings.AutoPolishEnabled
}

// ReadinessAIConfigFacts 把系统设置适配为 AI 配置是否已配置的结论。
// 本适配器只读取非敏感设置键与敏感键的已配置标记，绝不读取 API 密钥明文，因此零 token、零出站请求。
type ReadinessAIConfigFacts struct {
	// settings 提供普通设置读取与脱敏设置读取能力。
	settings *SettingsRepository
}

// AIConfigFacts 返回当前生效的 AI 配置是否结论。
// ctx 绑定调用方取消信号；userID 是自检归属用户；返回值是不含地址、模型名与密钥明文的配置结论。
func (r *ReadinessAIConfigFacts) AIConfigFacts(ctx context.Context, userID int64) (readinessapp.AIConfigFact, error) {
	if r == nil || r.settings == nil {
		return readinessapp.AIConfigFact{}, errors.New("开卖就绪 AI 配置事实适配器未初始化")
	}
	if userID <= 0 {
		return readinessapp.AIConfigFact{}, errors.New("读取 AI 配置结论需要有效的用户身份")
	}
	// redacted、redactedErr 保存脱敏系统设置及查询错误；敏感键在这里只出现 *_configured 标记，不会被解密。
	redacted, redactedErr := r.settings.RedactedSystem(ctx)
	if redactedErr != nil {
		return readinessapp.AIConfigFact{}, redactedErr
	}
	// visionModel、visionErr 保存视觉模型名称及读取错误；该键是普通设置，读取它不会触发解密。
	visionModel, visionErr := r.settings.GetSystem(ctx, readinessAIVisionModelSettingKey)
	if visionErr != nil {
		return readinessapp.AIConfigFact{}, visionErr
	}
	return readinessapp.AIConfigFact{
		TextEndpointConfigured: strings.TrimSpace(redacted[readinessAIURLSettingKey]) != "",
		TextModelConfigured:    strings.TrimSpace(redacted[readinessAIModelSettingKey]) != "",
		TextKeyConfigured:      strings.TrimSpace(redacted[readinessAIKeyConfiguredSettingKey]) != "",
		VisionModelConfigured:  strings.TrimSpace(visionModel) != "",
	}, nil
}

// ReadinessAIConnectivity 复用既有设置应用服务的连接测试能力执行 AI 连通性深度检测。
// 本适配器不新建任何 AI 客户端，也不自行读取密钥；密钥读取与出站请求都由既有受控路径完成，
// 且连接测试不写用量账本，因此自检 ping 不会产生任何记账副作用。
type ReadinessAIConnectivity struct {
	// settings 提供模型名称读取能力，用于视觉模型深度检测显式指定模型。
	settings *SettingsRepository
	// settingsService 是既有设置应用服务；缺失时深度检测不可用。
	settingsService *settingsapp.Service
}

// PingText 发送一次最小对话验证文本模型可用性。
// 已配置轻量层模型时显式把它作为模型参数传给既有连接测试，使「轻量层模型名配错」这类配置问题
// 能在自检里暴露而不是被重型层的成功掩盖；未配置轻量层时仍传空串，由既有连接测试回退读管理员配置，
// 因此不会改写任何已保存的连接参数。
// ctx 绑定调用方取消信号；userID 是自检归属用户；返回值是固定语义的错误，错误文本不回显任何上游原文与凭证。
func (r *ReadinessAIConnectivity) PingText(ctx context.Context, userID int64) error {
	if r == nil || r.settingsService == nil || r.settings == nil {
		return errors.New("AI 文本模型深度检测未启用")
	}
	// lightModel、modelErr 保存轻量层模型名称及读取错误；该键是普通设置，读取它不会触发解密。
	lightModel, modelErr := r.settings.GetSystem(ctx, readinessAILightModelSettingKey)
	if modelErr != nil {
		return errors.New("读取 AI 轻量模型名称失败")
	}
	// _, pingErr 丢弃延迟与回复正文，只保留连通性结论；自检不记录任何模型输出。
	_, pingErr := r.settingsService.TestAIConnection(ctx, userID, "", "", strings.TrimSpace(lightModel))
	return normalizeReadinessPingError(pingErr)
}

// PingVision 发送一次最小对话验证视觉模型可用性。
// 视觉模型没有独立连通性入口，因此这里把视觉模型名称显式作为模型参数传给既有连接测试。
// ctx 绑定调用方取消信号；userID 是自检归属用户；返回值是固定语义的错误，错误文本不回显任何上游原文与凭证。
func (r *ReadinessAIConnectivity) PingVision(ctx context.Context, userID int64) error {
	if r == nil || r.settingsService == nil || r.settings == nil {
		return errors.New("AI 视觉模型深度检测未启用")
	}
	// visionModel、modelErr 保存视觉模型名称及读取错误。
	visionModel, modelErr := r.settings.GetSystem(ctx, readinessAIVisionModelSettingKey)
	if modelErr != nil {
		return errors.New("读取 AI 视觉模型名称失败")
	}
	if strings.TrimSpace(visionModel) == "" {
		return errors.New("尚未配置 AI 视觉模型名称，无法执行深度检测")
	}
	// _, pingErr 丢弃延迟与回复正文，只保留连通性结论；自检不记录任何模型输出。
	_, pingErr := r.settingsService.TestAIConnection(ctx, userID, "", "", visionModel)
	return normalizeReadinessPingError(pingErr)
}

// ReadinessBudgetFacts 把账号级 AI 预算护栏与近七日用量聚合适配为自检事实。
// 护栏来自账号 AI 设置的四个上限字段；用量口径固定为既有账号级 ai_usage_records 的按日聚合。
// 刻意不使用预算计数器：计数器需要具体 scope_id 且会被空闲清理，不能作为面板数据源。
type ReadinessBudgetFacts struct {
	// store 保存数据库聚合入口，仅在适配器内部使用。
	store *db.Store
}

// ListBudgetGuardrails 返回该用户名下全部账号的 AI 预算护栏配置。
// ctx 绑定调用方取消信号；userID 是自检归属用户；返回值是不含 API 密钥与模型名的护栏事实切片。
func (r *ReadinessBudgetFacts) ListBudgetGuardrails(ctx context.Context, userID int64) ([]readinessapp.AIBudgetFact, error) {
	if r == nil || r.store == nil || r.store.AIReply == nil {
		return nil, errors.New("开卖就绪预算事实适配器未初始化")
	}
	// records、queryErr 保存账号 AI 设置摘要及查询错误；该查询在数据库层就不含密钥与模型名称。
	records, queryErr := r.store.AIReply.ListForUser(ctx, userID)
	if queryErr != nil {
		return nil, queryErr
	}
	// facts 保存转换后的护栏事实。
	facts := make([]readinessapp.AIBudgetFact, 0, len(records))
	// record 是当前转换的账号 AI 设置摘要。
	for _, record := range records {
		facts = append(facts, readinessapp.AIBudgetFact{
			CookieID:                record.CookieID,
			MaxCallsPerChat:         record.MaxCallsPerChat,
			MaxCallsPerMessage:      record.MaxCallsPerMessage,
			MaxDurationMSPerChat:    record.MaxDurationMSPerChat,
			MaxDurationMSPerMessage: record.MaxDurationMSPerMessage,
		})
	}
	return facts, nil
}

// RecentUsage 返回该用户近七日的账号级 AI 用量聚合。
// 窗口固定为含今日的最近七天；只聚合调用次数、失败次数与 Token 合计，不读取提示词与回复正文。
// ctx 绑定调用方取消信号；userID 是自检归属用户；返回值是窗口内聚合事实。
func (r *ReadinessBudgetFacts) RecentUsage(ctx context.Context, userID int64) (readinessapp.UsageFact, error) {
	if r == nil || r.store == nil || r.store.AIUsage == nil {
		return readinessapp.UsageFact{}, errors.New("开卖就绪用量事实适配器未初始化")
	}
	// today 是本次聚合窗口的结束日期（UTC）。
	today := time.Now().UTC()
	// startDate 是含今日的最近七天窗口的起始日期文本；窗口长度由 readinessRecentUsageDays 固定。
	startDate := today.AddDate(0, 0, -(readinessRecentUsageDays - 1)).Format(readinessUsageDateLayout)
	// endDate 是同一窗口的结束日期文本，固定为今日（UTC）；两端都以 YYYY-MM-DD 交给数据库聚合。
	endDate := today.Format(readinessUsageDateLayout)
	// summaries、queryErr 保存按日聚合用量及查询错误。
	summaries, queryErr := r.store.AIUsage.DailySummaryForUser(ctx, userID, startDate, endDate)
	if queryErr != nil {
		return readinessapp.UsageFact{}, queryErr
	}
	// usage 是窗口内聚合结果，初始化时即带上窗口边界。
	usage := readinessapp.UsageFact{StartDate: startDate, EndDate: endDate}
	// summary 是当前累加的按日聚合分组。
	for _, summary := range summaries {
		usage.Calls += summary.Calls
		usage.FailedCalls += summary.FailedCalls
		usage.TotalTokens += summary.TotalTokens
	}
	return usage, nil
}

// ReadinessNotificationFacts 把既有通知渠道应用服务适配为自检通知事实。
// 本适配器只读取渠道摘要并触发显式测试发送，绝不读取或返回渠道配置与任何凭证。
type ReadinessNotificationFacts struct {
	// channels 是既有通知渠道应用服务的窄投影；缺失时渠道读取与深度检测都不可用。
	channels readinessChannelService
}

// ListChannelSummaries 返回该用户的非敏感渠道摘要。
// ctx 绑定调用方取消信号；userID 是自检归属用户；返回值是不含渠道配置与凭证的渠道事实切片。
func (r *ReadinessNotificationFacts) ListChannelSummaries(ctx context.Context, userID int64) ([]readinessapp.ChannelFact, error) {
	if r == nil || r.channels == nil {
		return nil, errors.New("开卖就绪通知事实适配器未初始化")
	}
	// summaries、listErr 保存既有渠道摘要及查询错误；摘要模型本身不含渠道配置字段。
	summaries, listErr := r.channels.ListChannels(ctx, userID)
	if listErr != nil {
		return nil, listErr
	}
	// facts 保存转换后的渠道事实。
	facts := make([]readinessapp.ChannelFact, 0, len(summaries))
	// summary 是当前转换的渠道摘要。
	for _, summary := range summaries {
		facts = append(facts, readinessapp.ChannelFact{ID: summary.ID, Name: summary.Name, Type: summary.Type, Enabled: summary.Enabled})
	}
	return facts, nil
}

// SendTestNotification 向该用户首个启用渠道真实发送一条固定格式测试通知。
// 该调用会产生真实外部副作用，因此只能由显式动作端点触发，快照读取永远不会代为执行。
// ctx 绑定调用方取消信号；userID 是自检归属用户；返回值是固定中文语义的错误，不回显任何上游原文与凭证。
func (r *ReadinessNotificationFacts) SendTestNotification(ctx context.Context, userID int64) error {
	if r == nil || r.channels == nil {
		return errors.New("通知渠道深度检测未启用")
	}
	// summaries、listErr 保存渠道摘要及查询错误。
	summaries, listErr := r.channels.ListChannels(ctx, userID)
	if listErr != nil {
		return errors.New("读取通知渠道失败，无法执行深度检测")
	}
	// targetID 是本次测试发送选定的启用渠道标识；零表示没有可用渠道。
	targetID := int64(0)
	// summary 是当前挑选的渠道摘要。
	for _, summary := range summaries {
		if summary.Enabled {
			targetID = summary.ID
			break
		}
	}
	if targetID <= 0 {
		return errors.New("没有处于启用状态的通知渠道，无法执行深度检测")
	}
	// sendErr 保存真实发送的失败原因；上游报错可能含收件地址等细节，因此一律改写为固定文案。
	if sendErr := r.channels.TestChannel(ctx, userID, targetID, time.Now()); sendErr != nil {
		return errors.New("通知渠道深度检测未通过，请检查渠道配置后重试")
	}
	return nil
}

// ReadinessReplyFacts 把关键词、默认回复、店铺规则与发货模板的现状适配为自检话术事实。
// 本适配器只返回计数，不返回任何话术正文，避免把既有配置带进自检响应。
type ReadinessReplyFacts struct {
	// store 保存数据库聚合入口，仅在适配器内部使用。
	store *db.Store
}

// ReplyFacts 返回该用户名下关键词、默认回复与店铺规则的配置现状计数。
// ctx 绑定调用方取消信号；userID 是自检归属用户；返回值是只含计数的现状事实。
func (r *ReadinessReplyFacts) ReplyFacts(ctx context.Context, userID int64) (readinessapp.ReplyFact, error) {
	if r == nil || r.store == nil || r.store.Cookies == nil || r.store.Keywords == nil || r.store.DefaultReps == nil || r.store.AIReply == nil {
		return readinessapp.ReplyFact{}, errors.New("开卖就绪话术事实适配器未初始化")
	}
	// cookieIDs、listErr 保存该用户名下全部账号标识及查询错误；只读取标识不读取任何凭证。
	cookieIDs, listErr := r.store.Cookies.ListOwnedIDs(ctx, userID)
	if listErr != nil {
		return readinessapp.ReplyFact{}, listErr
	}
	// records、recordsErr 保存该用户的账号 AI 设置摘要及查询错误；整个用例只读一次以避免按账号扇出查询。
	records, recordsErr := r.store.AIReply.ListForUser(ctx, userID)
	if recordsErr != nil {
		return readinessapp.ReplyFact{}, recordsErr
	}
	// shopRulesByCookie 保存每个账号的店铺规则正文；只用于判断是否非空，不进入返回结果。
	shopRulesByCookie := make(map[string]string, len(records))
	// record 是当前建立索引的账号 AI 设置摘要。
	for _, record := range records {
		shopRulesByCookie[record.CookieID] = record.CustomPrompts
	}
	// fact 是累加中的话术现状计数。
	fact := readinessapp.ReplyFact{}
	// cookieID 是当前统计的账号标识。
	for _, cookieID := range cookieIDs {
		// rows、rowsErr 保存该账号的关键词规则及查询错误。
		rows, rowsErr := r.store.Keywords.AllRows(ctx, cookieID)
		if rowsErr != nil {
			return readinessapp.ReplyFact{}, rowsErr
		}
		fact.KeywordCount += len(rows)
		if len(rows) > 0 {
			fact.AccountsWithKeyword++
		}
		fact.AccountsWithDefaultReply += r.hasDefaultReply(ctx, cookieID)
		if strings.TrimSpace(shopRulesByCookie[cookieID]) != "" {
			fact.AccountsWithShopRules++
		}
	}
	return fact, nil
}

// hasDefaultReply 判断账号是否配置了非空的默认回复正文。
// ctx 绑定调用方取消信号；cookieID 是账号标识；返回值是 1 表示有正文，0 表示未配置或读取失败。
func (r *ReadinessReplyFacts) hasDefaultReply(ctx context.Context, cookieID string) int {
	// reply、replyErr 保存默认回复配置及查询错误；未配置时数据库返回 ErrNotFound。
	reply, replyErr := r.store.DefaultReps.Get(ctx, cookieID)
	if replyErr != nil || reply == nil || strings.TrimSpace(reply.ReplyContent) == "" {
		return 0
	}
	return 1
}

// DeliveryTemplateCount 返回该用户未删除的发货模板数量。
// 发货模板是用户级归属而不是账号级，因此这里按用户统计。
// ctx 绑定调用方取消信号；userID 是自检归属用户；返回值是未删除的模板套数。
func (r *ReadinessReplyFacts) DeliveryTemplateCount(ctx context.Context, userID int64) (int, error) {
	if r == nil || r.store == nil || r.store.DeliveryTemplates == nil {
		return 0, errors.New("开卖就绪话术事实适配器未初始化")
	}
	// templates、listErr 保存该用户未删除的模板及查询错误。
	templates, listErr := r.store.DeliveryTemplates.ListForUser(ctx, userID)
	if listErr != nil {
		return 0, listErr
	}
	return len(templates), nil
}

// CategorySuggestions 返回本地聚合出的主营品类预填建议。
// 口径固定为契约指定的三个本地来源，按可信度从高到低依次是：上架草稿的闲鱼类目名称（平台类目）、
// 采购单的类目文本（使用者录入或由本地在售商品事实预填）、选品候选的 AI 归类类目（不保证与平台一致）。
// 三个来源各只做一次本地列表查询后在本方法内聚合，没有任何按行扇出的二次查询，也没有任何平台请求。
// 结果按来源优先级保序去重而不是排序：预填条数有上限，保序才能让上限截断时优先保留更可信的来源。
// 任一来源读取失败一律整体报错而不是跳过：静默跳过会让预填建议在数据损坏时看起来仍然完整。
// 该失败只影响预填建议，不影响任何检查项结论与就绪判定。
// ctx 绑定调用方取消信号；userID 是自检归属用户；返回值是去重后的类目文本切片，没有任何记录时返回空切片。
func (r *ReadinessReplyFacts) CategorySuggestions(ctx context.Context, userID int64) ([]string, error) {
	if r == nil || r.store == nil || r.store.ResaleDrafts == nil || r.store.ResalePurchases == nil || r.store.ResaleCandidates == nil {
		return nil, errors.New("开卖就绪话术事实适配器未初始化")
	}
	// collectors 是按可信度从高到低排列的三个类目来源；每个来源只做一次本地列表查询。
	collectors := []func(context.Context, int64) ([]string, error){
		r.draftCategories, r.purchaseCategories, r.candidateCategories,
	}
	// seen 保存已经收集过的类目文本，用于跨来源去重。
	seen := make(map[string]bool)
	// categories 保存按来源优先级收集到的类目预填建议；初始化为空切片让「没有建议」不变成 null。
	categories := []string{}
	// collect 是当前取数的类目来源。
	for _, collect := range collectors {
		// values、collectErr 保存该来源的原始类目文本与取数失败原因。
		values, collectErr := collect(ctx, userID)
		if collectErr != nil {
			return nil, collectErr
		}
		// value 是当前处理的原始类目文本。
		for _, value := range values {
			// trimmed 是去除首尾空白后的类目文本；空白类目不是有效预填项，重复类目只保留第一次出现的位置。
			trimmed := strings.TrimSpace(value)
			if trimmed == "" || seen[trimmed] {
				continue
			}
			seen[trimmed] = true
			categories = append(categories, trimmed)
		}
	}
	return categories, nil
}

// draftCategories 返回该用户上架草稿里的闲鱼类目名称。
// 草稿类目来自平台类目选择，是三个来源中最可信的一个；草稿列表查询自带硬上限，超出部分不参与预填。
// ctx 绑定调用方取消信号；userID 是自检归属用户；返回值是未去重的原始类目文本与查询失败原因。
func (r *ReadinessReplyFacts) draftCategories(ctx context.Context, userID int64) ([]string, error) {
	// drafts、listErr 保存该用户的草稿记录与查询错误。
	drafts, listErr := r.store.ResaleDrafts.List(ctx, userID)
	if listErr != nil {
		return nil, listErr
	}
	// categories 保存草稿里的类目名称，容量按草稿数预留。
	categories := make([]string, 0, len(drafts))
	// draft 是当前处理的草稿记录。
	for _, draft := range drafts {
		categories = append(categories, draft.CatName)
	}
	return categories, nil
}

// purchaseCategories 返回该用户采购单里的类目文本。
// 采购单类目由使用者录入或由本地在售商品事实预填，可信度次于草稿的平台类目名称。
// ctx 绑定调用方取消信号；userID 是自检归属用户；返回值是未去重的原始类目文本与查询失败原因。
func (r *ReadinessReplyFacts) purchaseCategories(ctx context.Context, userID int64) ([]string, error) {
	// purchases、listErr 保存该用户全部采购单与查询错误；状态传空串表示不按状态过滤。
	purchases, listErr := r.store.ResalePurchases.List(ctx, userID, "")
	if listErr != nil {
		return nil, listErr
	}
	// categories 保存采购单里的类目文本，容量按采购单数预留。
	categories := make([]string, 0, len(purchases))
	// purchase 是当前处理的采购单记录。
	for _, purchase := range purchases {
		categories = append(categories, purchase.Category)
	}
	return categories, nil
}

// candidateCategories 返回该用户选品候选里的 AI 归类类目。
// 候选类目由模型对粘贴原文归类得到，不保证与平台类目一致，因此排在三个来源的最后。
// 解析结果为空的候选表示尚未解析，直接贡献空文本并被聚合阶段丢弃；
// 解析结果损坏时必须返回错误而不是回退零值：零值会让预填建议在数据损坏时看起来仍然完整。
// ctx 绑定调用方取消信号；userID 是自检归属用户；返回值是未去重的原始类目文本与读取失败原因。
func (r *ReadinessReplyFacts) candidateCategories(ctx context.Context, userID int64) ([]string, error) {
	// candidates、listErr 保存该用户候选记录与查询错误。
	candidates, listErr := r.store.ResaleCandidates.List(ctx, userID)
	if listErr != nil {
		return nil, listErr
	}
	// categories 保存候选里的类目文本，容量按候选数预留。
	categories := make([]string, 0, len(candidates))
	// candidate 是当前处理的候选记录。
	for _, candidate := range candidates {
		// parsed、parseErr 保存还原后的解析结果与解码失败原因；解码在本包内只有这一个编解码点。
		parsed, parseErr := decodeResaleParsedCandidate(candidate.ParsedJSON)
		if parseErr != nil {
			return nil, parseErr
		}
		categories = append(categories, parsed.Category)
	}
	return categories, nil
}

// ReadinessDraftContext 读取草拟所需的账号归属结论与既有配置正文。
// 本适配器只返回存在性结论与已配置的话术正文，绝不读取或解密任何凭证。
type ReadinessDraftContext struct {
	// store 保存数据库聚合入口，仅在适配器内部使用。
	store *db.Store
	// settings 提供账号 AI 设置摘要读取能力；该路径不解密 API 密钥。
	settings *SettingsRepository
}

// AccountOwned 判断账号是否属于指定用户；只返回存在性结论。
// ctx 绑定调用方取消信号；userID 是草拟发起用户；cookieID 是账号标识；返回值是归属结论。
func (r *ReadinessDraftContext) AccountOwned(ctx context.Context, userID int64, cookieID string) (bool, error) {
	if r == nil || r.store == nil || r.store.Cookies == nil {
		return false, errors.New("开卖就绪草拟上下文适配器未初始化")
	}
	// owned、ownedErr 保存归属结论及查询错误；该查询只读取账号标识。
	owned, ownedErr := r.store.Cookies.ExistsOwned(ctx, userID, cookieID)
	if ownedErr != nil {
		return false, ownedErr
	}
	return owned, nil
}

// ExistingDefaultReply 返回该账号当前已配置的默认回复正文；未配置时返回空串。
// ctx 绑定调用方取消信号；userID 是草拟发起用户；cookieID 是账号标识；返回值是已配置正文或空串。
func (r *ReadinessDraftContext) ExistingDefaultReply(ctx context.Context, userID int64, cookieID string) (string, error) {
	if r == nil || r.store == nil || r.store.DefaultReps == nil {
		return "", errors.New("开卖就绪草拟上下文适配器未初始化")
	}
	// reply、replyErr 保存默认回复配置及查询错误；未配置时数据库返回 ErrNotFound，按空串处理。
	reply, replyErr := r.store.DefaultReps.Get(ctx, cookieID)
	if replyErr != nil {
		if errors.Is(replyErr, db.ErrNotFound) {
			return "", nil
		}
		return "", replyErr
	}
	if reply == nil {
		return "", nil
	}
	return reply.ReplyContent, nil
}

// ExistingShopRules 返回该账号当前已配置的店铺规则正文；未配置时返回空串。
// 店铺规则就是账号 AI 设置里的自定义提示词；本方法走用户范围摘要查询，不解密 API 密钥。
// ctx 绑定调用方取消信号；userID 是草拟发起用户；cookieID 是账号标识；返回值是已配置正文或空串。
func (r *ReadinessDraftContext) ExistingShopRules(ctx context.Context, userID int64, cookieID string) (string, error) {
	if r == nil || r.settings == nil {
		return "", errors.New("开卖就绪草拟上下文适配器未初始化")
	}
	// settings、lookupErr 保存账号 AI 设置摘要及查询错误；未配置时返回 ErrConfigNotFound，按空串处理。
	settings, lookupErr := r.settings.GetAIReply(ctx, userID, cookieID)
	if lookupErr != nil {
		if errors.Is(lookupErr, settingsapp.ErrConfigNotFound) {
			return "", nil
		}
		return "", lookupErr
	}
	return settings.CustomPrompts, nil
}

// normalizeReadinessError 把数据库所有权错误转换为自检用例的稳定错误语义。
// err 是数据库层返回的错误；返回值是自检用例可识别的权限错误或原样错误。
func normalizeReadinessError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, db.ErrForbidden) {
		return readinessapp.ErrForbidden
	}
	return err
}

// normalizeReadinessPingError 把 AI 连接测试的错误改写为固定中文文案。
// 上游错误可能包含地址、模型名与网络细节，因此自检层一律不回显原文，只保留权限拒绝语义。
// err 是连接测试返回的错误；返回值是不含上游原文的固定语义错误。
func normalizeReadinessPingError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, settingsapp.ErrForbidden) || errors.Is(err, settingsapp.ErrInvalidUser) {
		return readinessapp.ErrForbidden
	}
	return errors.New("AI 模型深度检测未通过，请检查 AI 服务地址、访问密钥与模型名称后重试")
}

// 编译期确认各适配器满足自检应用层定义的端口。
var (
	_ readinessapp.AccountFactsPort      = (*ReadinessAccountFacts)(nil)
	_ readinessapp.AIConfigFactsPort     = (*ReadinessAIConfigFacts)(nil)
	_ readinessapp.AIConnectivityPort    = (*ReadinessAIConnectivity)(nil)
	_ readinessapp.BudgetFactsPort       = (*ReadinessBudgetFacts)(nil)
	_ readinessapp.NotificationFactsPort = (*ReadinessNotificationFacts)(nil)
	_ readinessapp.ReplyFactsPort        = (*ReadinessReplyFacts)(nil)
	_ readinessapp.DraftContextPort      = (*ReadinessDraftContext)(nil)
)
