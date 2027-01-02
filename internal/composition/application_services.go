// Package composition 是进程唯一的跨层装配根。
package composition

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"xianyu-go/internal/account"
	"xianyu-go/internal/adapter"
	accountapp "xianyu-go/internal/application/account"
	adminapp "xianyu-go/internal/application/admin"
	analyticsapp "xianyu-go/internal/application/analytics"
	automationapp "xianyu-go/internal/application/automation"
	cardsapp "xianyu-go/internal/application/cards"
	chatapp "xianyu-go/internal/application/chat"
	defaultreplyapp "xianyu-go/internal/application/defaultreply"
	deliveryapp "xianyu-go/internal/application/deliverytemplate"
	itemgreetingapp "xianyu-go/internal/application/itemgreeting"
	itemapp "xianyu-go/internal/application/items"
	keywordsapp "xianyu-go/internal/application/keywords"
	libraryapp "xianyu-go/internal/application/library"
	lifecycleapp "xianyu-go/internal/application/lifecycle"
	logsapp "xianyu-go/internal/application/logs"
	notificationsapp "xianyu-go/internal/application/notifications"
	orderapp "xianyu-go/internal/application/orders"
	readinessapp "xianyu-go/internal/application/readiness"
	recoveryapp "xianyu-go/internal/application/recovery"
	resaleapp "xianyu-go/internal/application/resale"
	settingsapp "xianyu-go/internal/application/settings"
	sourcingapp "xianyu-go/internal/application/sourcing"
	"xianyu-go/internal/automation"
	"xianyu-go/internal/chat"
	"xianyu-go/internal/notify"
)

const (
	// refreshOrderChunkSize 限制单次订单刷新在应用层处理的账号数量。
	refreshOrderChunkSize = 100
	// publishBatchLease 是发布 worker 对单批次持有租约的最长时间。
	publishBatchLease = 5 * time.Minute
)

// Services 聚合组合根已完成构造的应用服务与后台组件。
// 它只由 composition 创建，随后通过 server.Dependencies 的最小 Port 交给 HTTP transport。
type Services struct {
	// lifecycleContext 返回进程协调器拥有的 worker 根 Context；HTTP transport 只能通过组合层适配器使用它。
	lifecycleContext func() context.Context
	// qrLogin 是二维码平台协议的组合层私有实例，只通过 HTTP 用例 Port 暴露。
	qrLogin adapter.QRLoginService
	// platformCredentials 负责按需读取平台凭证窄视图并执行归属复核。
	platformCredentials *accountapp.PlatformCredentialService
	// orders 是订单 HTTP 适配器；业务服务集合由应用层统一构造。
	orders *orderapp.ServiceSet
	// orderRefreshJobs 是订单刷新任务创建、取消、恢复和 worker 生命周期应用服务。
	orderRefreshJobs *orderapp.RefreshJobService
	// orderReconciliationRecovery 是订单补偿扫描器的应用层生命周期协调器。
	orderReconciliationRecovery *orderapp.ReconciliationRecoveryCoordinator
	// itemSinglePublish 是仅负责单商品发布用例的纯应用服务。
	itemSinglePublish *itemapp.Service
	// itemBatchCoordinator 是商品批量发布 worker、恢复扫描和关闭等待的生命周期拥有者。
	itemBatchCoordinator *itemapp.BatchWorkerCoordinator
	// itemBatchPreview 是商品批量发布表格预检应用服务。
	itemBatchPreview *itemapp.BatchPreviewService
	// itemBatchManagement 是商品批次查询、取消和重试应用服务。
	itemBatchManagement *itemapp.BatchManagementService
	// itemCategoryRecommendation 是商品类目推荐应用服务。
	itemCategoryRecommendation *itemapp.CategoryRecommendationService
	// itemBatchPreviewPersistence 是预检结果持久化应用服务。
	itemBatchPreviewPersistence *itemapp.BatchPreviewPersistenceService
	// itemBatchLocalPublish 是远端发布成功后的本地商品与规则收口服务。
	itemBatchLocalPublish *itemapp.BatchLocalPublishService
	// itemSync 是商品全量和分页同步应用服务。
	itemSync *itemapp.SyncService
	// itemCatalog 是商品列表和详情读取应用服务。
	itemCatalog *itemapp.CatalogService
	// itemCatalogMutation 是商品创建、更新、删除和交付开关应用服务。
	itemCatalogMutation *itemapp.CatalogMutationService
	// itemAISettings 是商品级 AI 配置应用服务。
	itemAISettings *itemapp.ItemAISettingsService
	// accountLogin 是账号登录应用服务。
	accountLogin *accountLoginService
	// authentication 是用户会话、密码校验和登录凭据应用服务。
	authentication *accountapp.AuthenticationService
	// loginAudit 是登录成功审计应用服务，负责方式归一化和账号启用编排。
	loginAudit *accountapp.LoginAuditService
	// passwordLogin 是密码登录策略应用服务；当前只返回关闭策略，不保存登录秘密或会话。
	passwordLogin *accountapp.PasswordLoginService
	// accountDelete 是账号删除应用服务，负责停止 fencing 和归属复核后的持久化删除。
	accountDelete *accountapp.DeleteService
	// accountProfile 是账号资料刷新应用服务。
	accountProfile *accountapp.ProfileService
	// accountLongLogin 是账号长登录设置应用服务。
	accountLongLogin *accountapp.LongLoginService
	// accountSettings 是账号设置、登录信息、启停和暂停应用服务。
	accountSettings *accountapp.SettingsService
	// accountRuntime 是账号凭证写回后的运行时同步与状态快照应用服务。
	accountRuntime *accountapp.RuntimeService
	// accountSummaries 是账号摘要、所有权和管理员账号列表应用服务。
	accountSummaries *accountapp.SummaryService
	// accountTasks 是账号任务设置、历史和手动执行应用服务。
	accountTasks *automationapp.Service
	// credentialWake 是凭证恢复后唤醒自动化任务的应用服务。
	credentialWake *automationapp.CredentialWakeService
	// chat 是聊天历史查询应用服务，负责用户归属和分页编排。
	chat *chatapp.Service
	// uncertainNotifications 是通知不确定状态运维查询应用服务。
	uncertainNotifications *notificationsapp.Service
	// notificationChannels 是通知渠道 CRUD 与账号绑定应用服务。
	notificationChannels *notificationsapp.ChannelService
	// analytics 是订单分析应用服务。
	analytics *analyticsapp.Service
	// automationIssues 是自动化异常查询与人工处理应用服务。
	automationIssues *automationapp.IssueService
	// automationAudit 是规则日志（自动化行为审计）分页查询应用服务。
	automationAudit *automationapp.AuditService
	// automationRules 是自动化规则校验、分页和持久化应用服务。
	automationRules *automationapp.RuleService
	// deliveryTemplates 是发货模板 CRUD 应用服务。
	deliveryTemplates *deliveryapp.Service
	// cards 是卡券 CRUD、输入校验和所有权编排应用服务。
	cards *cardsapp.Service
	// apiCardTester 是卡券 API 测试请求端口。
	apiCardTester cardsapp.APIRequestTester
	// publishAutomationRules 是批量发布成功后幂等准备自动化规则的应用服务。
	publishAutomationRules *automationapp.PublishRuleService
	// defaultReplies 是默认回复配置与投递记录应用服务。
	defaultReplies *defaultreplyapp.Service
	// itemGreetings 是商品首次回复规则应用服务。
	itemGreetings *itemgreetingapp.Service
	// library 是本地资源库（图片库、商品模板、模板发布预检）应用服务。
	library *libraryapp.Service
	// resale 是转卖采购台账、成本参数与底价查询应用服务集合。
	resale *resaleapp.ServiceSet
	// knowledgeResync 是商品 AI 知识库一键重同步应用服务；nil 表示未接入商品用例，重同步能力不可用。
	knowledgeResync *resaleapp.KnowledgeResyncService
	// keywords 是关键词规则与指定商品回复应用服务。
	keywords *keywordsapp.Service
	// settings 是系统、用户和账号 AI 设置应用服务。
	settings *settingsapp.Service
	// sourcing1688Settings 是管理员专用的 1688 凭据与连接测试应用服务。
	sourcing1688Settings *settingsapp.Sourcing1688Service
	// admin 是管理员用户管理与全局统计应用服务。
	admin *adminapp.Service
	// runtimeLogs 是管理员运行日志查询用例。
	runtimeLogs *logsapp.Service
	// readiness 是开卖就绪自检与店铺话术草拟应用服务；nil 表示自检能力未装配，快照与草拟端点落固定文案。
	readiness *readinessapp.Service
	// recovery 是恢复进度展示、异常账本核对与手动触发应用服务；nil 表示未装配。
	recovery *recoveryapp.Service
	// resaleAssistance 是转卖辅助能力（验货视觉预填、面单 OCR、行情去噪校准、三档定价建议）聚合；
	// nil 表示四个能力都未接入，四个端点各自返回「能力未接入」。
	resaleAssistance *ResaleAssistanceServices
	// resaleReconcile 是自动成交与退款对账应用服务；nil 表示未装配，HTTP 端点落 500 且不触发后台对账。
	resaleReconcile *resaleapp.ReconcileService
	// resaleSourcing 是多货源导入与直发商品映射服务；nil 表示未装配，HTTP 端点落 500。
	resaleSourcing *sourcingapp.SourcingService
	// resaleDropship 是厂家直发待采购队列服务；nil 表示未装配，HTTP 端点落 500。
	resaleDropship *sourcingapp.DropshipService
	// draftPricingSummary 是草稿生效价汇总应用服务；nil 表示未装配。
	draftPricingSummary *resaleapp.DraftPricingSummaryService
	// resaleStaleAdvice 是滞销调价与换题参谋服务；nil 表示未装配。
	resaleStaleAdvice *resaleapp.StaleAdviceService
	// resaleManagedReprice 是白名单托管降价服务；nil 表示未装配。
	resaleManagedReprice *resaleapp.ManagedRepriceService
	// resaleBriefPorts 是转卖简报与进阶模型 HTTP 端口聚合。
	resaleBriefPorts ResaleBriefTransportPorts
	// resaleBriefWorker 是转卖每日简报定时生命周期组件，未装配时为 nil。
	resaleBriefWorker lifecycleapp.Component
}

// LifecycleContext 返回已启动协调器拥有的进程生命周期 Context，供组合层 transport adapter 注册后台 worker。
func (services *Services) LifecycleContext() context.Context {
	if services == nil || services.lifecycleContext == nil {
		return nil
	}
	return services.lifecycleContext()
}

// Dependencies 是进程组合根构造应用服务所需的不可变依赖集合。
// 它不包含 HTTP Server；服务只能使用窄仓储工厂、运行时端口和受控回调。
type Dependencies struct {
	// OrderDependencies 创建订单用例的持久化与运行时适配器。
	OrderDependencies *adapter.OrderDependencies
	// AccountDependencies 创建账号、认证和登录审计用例的持久化适配器。
	AccountDependencies *adapter.AccountDependencies
	// ItemDependencies 创建商品同步、发布和批量 worker 用例的适配器。
	ItemDependencies *adapter.ItemDependencies
	// ResaleDependencies 创建转卖采购台账与成本参数用例的持久化适配器。
	ResaleDependencies *adapter.ResaleDependencies
	// ChatDependencies 创建聊天发送应用服务。
	ChatDependencies *adapter.ChatDependencies
	// ChatApplication 是组合根预先装配的消息页面聊天应用服务；生产自动回复与人工消息共用它。
	ChatApplication *chatapp.Service
	// AutomationDependencies 创建自动化唤醒和发布后规则用例。
	AutomationDependencies *adapter.AutomationDependencies
	// TransportApplications 保存已由组合根装配的其余应用服务。
	TransportApplications *adapter.TransportApplicationServices
	// OrderReconciliationRecovery 保存订单补偿扫描生命周期服务。
	OrderReconciliationRecovery *orderapp.ReconciliationRecoveryCoordinator
	// Manager 提供账号运行时应用端口。
	Manager *account.Manager
	// Automation 提供订单手动发货应用端口。
	Automation *automation.Center
	// OrderDetails 统一自动发货与订单刷新对订单详情接口的限流和同订单去重。
	OrderDetails *adapter.OrderDetailCoordinator
	// Notifier 提供订单通知应用端口。
	Notifier *notify.Notifier
	// Chat 提供聊天领域事件服务。
	Chat *chat.Service
	// Logger 记录不含秘密的后台任务诊断。
	Logger *slog.Logger
	// MTopClient 返回当前平台 MTOP 客户端。
	MTopClient func() adapter.MTOPClient
	// LongLoginClient 返回当前平台长登录客户端。
	LongLoginClient func() adapter.LongLoginClient
	// QRLogin 提供二维码生成、轮询和风控完成的底层平台能力。
	QRLogin adapter.QRLoginService
	// UpdateRunningCookie 同步平台响应 Cookie 到账号运行时。
	UpdateRunningCookie func(context.Context, string, string)
	// SessionRecovery 处理平台会话失效后的账号恢复。
	SessionRecovery adapter.SessionRecoveryHandler
	// LifecycleContext 返回进程协调器拥有的应用生命周期 Context。
	LifecycleContext func() context.Context
	// ReadinessDependencies 创建开卖就绪自检与草拟用例的持久化适配器；nil 表示自检能力未接入。
	ReadinessDependencies *adapter.ReadinessDependencies
	// RecoveryService 是可选的恢复进度展示与人工核对应用服务；nil 表示未接入。
	RecoveryService *recoveryapp.Service
}

// settingsRuntimeTransport 将账号运行时控制投影给设置用例，并确保启用或 Cookie 重启永远使用进程生命周期 Context。
type settingsRuntimeTransport struct {
	// manager 是账号运行实例和停止 fencing 的唯一拥有者。
	manager *account.Manager
	// lifecycleContext 返回协调器已启动后的进程根 Context，不能由 HTTP 请求提供。
	lifecycleContext func() context.Context
}

// Restart 使用进程生命周期 Context 重新创建账号实例，避免请求断开后留下半完成转换。
func (transport settingsRuntimeTransport) Restart(_ context.Context, accountID string) error {
	// lifecycleCtx 是当前进程拥有的运行实例 Context；nil 表示组合根未正确启动。
	lifecycleCtx := context.Context(nil)
	if transport.lifecycleContext != nil {
		lifecycleCtx = transport.lifecycleContext()
	}
	if lifecycleCtx == nil {
		return errors.New("账号运行时生命周期 Context 未初始化")
	}
	return transport.manager.Restart(lifecycleCtx, accountID)
}

// BeginStopping 建立账号停止 fencing，阻止其他运行时入口在停用转换中重新启动实例。
func (transport settingsRuntimeTransport) BeginStopping(accountID string) bool {
	return transport.manager.BeginStopping(accountID)
}

// EndStopping 释放本次设置转换建立的账号停止 fencing。
func (transport settingsRuntimeTransport) EndStopping(accountID string) {
	transport.manager.EndStopping(accountID)
}

// StopContext 在 HTTP 关闭预算内停止账号实例，并将错误回传给设置用例映射为可重试冲突。
func (transport settingsRuntimeTransport) StopContext(ctx context.Context, accountID string) error {
	return transport.manager.StopContext(ctx, accountID)
}

// LifecycleComponents 返回由组合根登记的应用 worker 生命周期组件。
// 组件只暴露 Start/Close 端口，启动顺序与进程取消责任由 cmd 的协调器拥有。
func (services *Services) LifecycleComponents() []lifecycleapp.NamedComponent {
	if services == nil {
		return nil
	}
	// components 保存按应用依赖登记的 worker 生命周期组件。
	components := make([]lifecycleapp.NamedComponent, 0, 3)
	if services.orderRefreshJobs != nil {
		// service 保存订单刷新恢复与 worker 生命周期应用服务。
		service := services.orderRefreshJobs
		components = append(components, lifecycleapp.NamedComponent{
			Name: "order-refresh-recovery",
			Component: lifecycleapp.FuncComponent{
				StartFunc: service.StartRecovery,
				CloseFunc: service.Close,
			},
		})
	}
	if services.itemBatchCoordinator != nil {
		// coordinator 保存批量发布 worker 与恢复扫描生命周期协调器。
		coordinator := services.itemBatchCoordinator
		components = append(components, lifecycleapp.NamedComponent{
			Name: "publish-batch-workers",
			Component: lifecycleapp.FuncComponent{
				StartFunc: coordinator.StartRecovery,
				CloseFunc: coordinator.Close,
			},
		})
	}
	if services.orderReconciliationRecovery != nil {
		// coordinator 保存订单补偿扫描生命周期协调器。
		coordinator := services.orderReconciliationRecovery
		components = append(components, lifecycleapp.NamedComponent{
			Name: "order-reconciliation-recovery",
			Component: lifecycleapp.FuncComponent{
				StartFunc: coordinator.Start,
				CloseFunc: coordinator.Close,
			},
		})
	}
	// 每日简报定时扫描器只在装配成功时登记，由生命周期协调器统一 Start/Close。
	if services.resaleBriefWorker != nil {
		components = append(components, lifecycleapp.NamedComponent{Name: "resale-daily-brief", Component: services.resaleBriefWorker})
	}
	return components
}

// UpdateRunningCookie 将平台响应中的 Cookie 变化同步到账号运行时并唤醒受影响任务。
func (services *Services) UpdateRunningCookie(ctx context.Context, accountID, value string) error {
	if services == nil || services.accountRuntime == nil {
		return nil
	}
	return services.accountRuntime.UpdateCookie(ctx, accountID, value)
}

// RefreshRuntimeAccount 在账号运行实例首次连接闲鱼消息服务后同步该账号订单。
// 该入口只供进程组合期注入的运行时回调使用，不是 HTTP 用户接口；订单服务内部仍会以非敏感账号归属复核用户范围。
func (services *Services) RefreshRuntimeAccount(ctx context.Context, accountID string) error {
	if services == nil || services.orders == nil || services.orders.Refresh == nil {
		return errors.New("订单运行时同步服务未初始化")
	}
	// refreshErr 保存订单同步失败原因；同步摘要已通过持久化完成，无需在连接回调中返回给 HTTP。
	_, refreshErr := services.orders.Refresh.RefreshRuntimeAccount(ctx, accountID)
	return refreshErr
}

// RefreshRuntimeAccountFirstPage 在账号重连或休眠恢复后仅同步最新一页已售订单（不做缺失订单软删除）。
func (services *Services) RefreshRuntimeAccountFirstPage(ctx context.Context, accountID string) error {
	if services == nil || services.orders == nil || services.orders.Refresh == nil {
		return errors.New("订单运行时同步服务未初始化")
	}
	// refreshErr 保存单页增量订单同步失败原因；不向 HTTP 暴露内部细节。
	_, refreshErr := services.orders.Refresh.RefreshRuntimeAccountFirstPage(ctx, accountID)
	return refreshErr
}

// RecoverExpiredCredential 将已确认的会话失效转交给账号运行时恢复。
func (services *Services) RecoverExpiredCredential(ctx context.Context, accountID string) bool {
	return services != nil && services.accountRuntime != nil && services.accountRuntime.RecoverExpiredCredential(ctx, accountID)
}

// AccountLogin 是 transport 消费 Cookie 与二维码登录用例所需的最小组合层 Port。
type AccountLogin interface {
	CreateCookie(context.Context, string, string, int64, string) error
	UpdateCookie(context.Context, string, string, int64, string, int64) error
	PersistQRLoginSuccess(context.Context, int64, string, map[string]any, string) (CookieLoginResult, error)
	RegisterQRSession(string, int64, time.Time)
	AuthorizeQRSession(string, int64) error
	CleanupQRSessions(time.Time) []string
}

// TransportPorts 是组合层向 transport 投影层交付的只读应用服务快照。
type TransportPorts struct {
	Orders                      *orderapp.ServiceSet
	OrderRefreshJobs            *orderapp.RefreshJobService
	ItemSinglePublish           *itemapp.Service
	ItemBatchPreview            *itemapp.BatchPreviewService
	ItemBatchManagement         *itemapp.BatchManagementService
	ItemCategoryRecommendation  *itemapp.CategoryRecommendationService
	ItemBatchPreviewPersistence *itemapp.BatchPreviewPersistenceService
	ItemBatchLocalPublish       *itemapp.BatchLocalPublishService
	ItemSync                    *itemapp.SyncService
	ItemCatalog                 *itemapp.CatalogService
	ItemCatalogMutation         *itemapp.CatalogMutationService
	ItemAISettings              *itemapp.ItemAISettingsService
	AccountLogin                AccountLogin
	QRLogin                     adapter.QRLoginService
	PlatformCredentials         *accountapp.PlatformCredentialService
	Authentication              *accountapp.AuthenticationService
	LoginAudit                  *accountapp.LoginAuditService
	PasswordLogin               *accountapp.PasswordLoginService
	AccountDelete               *accountapp.DeleteService
	AccountProfile              *accountapp.ProfileService
	AccountLongLogin            *accountapp.LongLoginService
	AccountSettings             *accountapp.SettingsService
	AccountRuntime              *accountapp.RuntimeService
	AccountSummaries            *accountapp.SummaryService
	AccountTasks                *automationapp.Service
	Chat                        *chatapp.Service
	UncertainNotifications      *notificationsapp.Service
	NotificationChannels        *notificationsapp.ChannelService
	Analytics                   *analyticsapp.Service
	AutomationIssues            *automationapp.IssueService
	AutomationAudit             *automationapp.AuditService
	AutomationRules             *automationapp.RuleService
	DeliveryTemplates           *deliveryapp.Service
	Cards                       *cardsapp.Service
	// APICardTester 是卡券 API 测试请求应用端口。
	APICardTester          cardsapp.APIRequestTester
	PublishAutomationRules *automationapp.PublishRuleService
	DefaultReplies         *defaultreplyapp.Service
	ItemGreetings          *itemgreetingapp.Service
	// Library 是本地资源库应用服务。
	Library *libraryapp.Service
	// Resale 是转卖采购台账与成本参数应用服务集合。
	Resale   *resaleapp.ServiceSet
	Keywords *keywordsapp.Service
	Settings *settingsapp.Service
	Admin    *adminapp.Service
	// RuntimeLogs 是管理员运行日志查询用例。
	RuntimeLogs *logsapp.Service
	// KnowledgeResync 是商品 AI 知识库一键重同步端口；追加在结构体末尾是为了不切断上方字段的列对齐段。
	// 字段类型刻意声明为接口而非具体指针：nil 指针装进接口会形成 typed-nil，调用方无法用 == nil 识别能力缺失。
	KnowledgeResync ItemKnowledgeResyncPort
	// Readiness 是开卖就绪自检与店铺话术草拟端口；同样追加在末尾以保持上方字段的列对齐段完整。
	// 字段类型刻意声明为接口而非具体指针，理由与 KnowledgeResync 相同：nil 指针装进接口会形成 typed-nil，
	// 而传输层靠 == nil 识别「能力未接入」并落固定文案。
	Readiness ReadinessPort
	// ResaleAssistance 是转卖辅助能力端口；同样追加在末尾以保持上方字段的列对齐段完整。
	// 字段类型刻意声明为接口而非具体指针，理由与 Readiness 相同。
	ResaleAssistance ResaleAssistancePort
	// ResaleReconcile 是自动成交与退款对账窄端口；用接口承接避免 typed-nil。
	ResaleReconcile ResaleReconcilePort
	// ResaleSourcing 是多货源导入与直发映射窄端口；用接口承接避免 typed-nil。
	ResaleSourcing ResaleSourcingPort
	// ResaleDropship 是直发待采购队列窄端口；用接口承接避免 typed-nil。
	ResaleDropship ResaleDropshipPort
	// DraftPricingSummary 是草稿生效价汇总窄端口；用接口承接避免 typed-nil。
	DraftPricingSummary ResaleDraftPricingSummaryPort
	// ResaleStaleAdvice 是滞销调价与换题参谋窄端口；用接口承接避免 typed-nil。
	ResaleStaleAdvice ResaleStaleAdvicePort
	// ResaleManagedReprice 是白名单托管降价窄端口；用接口承接避免 typed-nil。
	ResaleManagedReprice ResaleManagedRepricePort
	// ResaleBriefTransportPorts 聚合每日简报与进阶只读模型窄端口；未装配时为 nil。
	ResaleBriefTransportPorts
	// Recovery 是恢复进度展示与人工核对窄端口；用接口承接避免 typed-nil。
	Recovery RecoveryPort
	// Sourcing1688Settings 是管理员专用的 1688 凭据与连接测试窄端口；用接口承接避免 typed-nil。
	Sourcing1688Settings Sourcing1688SettingsPort
}

// Sourcing1688SettingsPort 是组合层向 transport 投影的 1688 凭据、OAuth 授权与连接测试窄端口。
type Sourcing1688SettingsPort interface {
	// GetStatus 审计后返回 1688 凭据脱敏配置状态。
	GetStatus(ctx context.Context, userID int64) (settingsapp.Sourcing1688Status, error)
	// Save 保存或清空 1688 凭据并按需执行只读验证。
	Save(ctx context.Context, userID int64, input settingsapp.Sourcing1688UpdateInput) (settingsapp.Sourcing1688UpdateResult, error)
	// TestConnection 执行一次只读 1688 商品详情探测。
	TestConnection(ctx context.Context, userID int64, input settingsapp.Sourcing1688TestInput) (settingsapp.Sourcing1688TestResult, error)
	// StartOAuth 生成绑定一次性防 CSRF state 的官方授权页链接。
	StartOAuth(ctx context.Context, userID int64, redirectURI string) (settingsapp.Sourcing1688OAuthStartResult, error)
	// CompleteOAuth 解析授权码、校验 state 并完成令牌换取与加密落库。
	CompleteOAuth(ctx context.Context, userID int64, input settingsapp.Sourcing1688OAuthCompleteInput) (settingsapp.Sourcing1688OAuthCompleteResult, error)
	// RefreshOAuth 使用已保存的 RefreshToken 手动续期访问令牌。
	RefreshOAuth(ctx context.Context, userID int64) (settingsapp.Sourcing1688OAuthCompleteResult, error)
}

// ResaleReconcilePort 是组合层向 transport 投影的自动成交与退款对账窄端口，与 server.ResaleReconcilePort 结构化兼容。
type ResaleReconcilePort interface {
	// GetReconcileEnabled 读取指定用户的自动对账开关。
	GetReconcileEnabled(ctx context.Context, userID int64) (bool, error)
	// SetReconcileEnabled 写入指定用户的自动对账开关。
	SetReconcileEnabled(ctx context.Context, userID int64, enabled bool) error
	// ListReconcileCases 按状态过滤返回指定用户的对账待办。
	ListReconcileCases(ctx context.Context, userID int64, statusFilter string) ([]resaleapp.ReconcileCase, error)
	// SetReconcileCaseStatus 将指定待办置为 resolved 或 dismissed。
	SetReconcileCaseStatus(ctx context.Context, userID, caseID int64, status string) (resaleapp.ReconcileCase, error)
}

// ResaleDraftPricingSummaryPort 是组合层向 transport 投影的草稿生效价汇总窄端口，与 server 侧同名端口结构化兼容。
type ResaleDraftPricingSummaryPort interface {
	// ListDraftPricingSummaries 返回指定用户有过改价的草稿生效价汇总。
	ListDraftPricingSummaries(ctx context.Context, userID int64) ([]resaleapp.DraftPricingSummary, error)
}

// ResaleAssistancePort 是组合层向 transport 投影的转卖辅助能力窄端口。
// 它只声明 transport 真正调用的那四个方法，避免 composition 核心反向依赖 internal/server；
// Server 侧另有自己的消费者接口，两者按结构化子类型互相满足。
type ResaleAssistancePort interface {
	// PrefillInspection 为指定采购单生成验货视觉预填建议；只返回建议，不写库、不改验货门禁。
	PrefillInspection(ctx context.Context, userID, purchaseID int64, imageIDs []int64) (resaleapp.InspectionVisionPrefill, error)
	// RecognizeShippingLabel 识别面单图片中的运单号与承运商建议；只返回表单建议，不读写订单、不改发货门禁。
	RecognizeShippingLabel(ctx context.Context, userID int64, imageIDs []int64) (resaleapp.ShippingLabelOCR, error)
	// DenoiseMarketSamples 读取已落库样本并给出逐条保留/剔除结论与保守区间；零平台请求、不落库。
	DenoiseMarketSamples(ctx context.Context, userID int64, keyword string, limit int) (resaleapp.MarketDenoiseResult, error)
	// AdviceForPurchase 返回单张采购单的三档定价建议；零平台请求、不改价、不落库。
	AdviceForPurchase(ctx context.Context, userID, purchaseID int64) (resaleapp.PricingAdvice, error)
}

// ReadinessPort 是组合层向 transport 投影的开卖就绪自检与店铺话术草拟窄端口。
// 它只声明 transport 真正调用的那三个方法，避免 composition 核心反向依赖 internal/server；
// Server 侧另有自己的消费者接口，两者按结构化子类型互相满足。
type ReadinessPort interface {
	// Snapshot 读取当前自检快照；不重跑任何检查，因此零平台请求、零 token、零外部副作用。
	Snapshot(ctx context.Context, userID int64) (readinessapp.Snapshot, error)
	// RunChecks 显式执行使用者勾选的深度自检项；每次调用都可能真实消耗 token 或真实发出通知。
	RunChecks(ctx context.Context, userID int64, keys []string) (readinessapp.RunResult, error)
	// DraftShopContent 按主营品类调用一次模型生成四类店铺话术建议；只返回建议，绝不写入任何配置。
	DraftShopContent(ctx context.Context, userID int64, cookieID, category string) (readinessapp.Draft, error)
}

// ItemKnowledgeResyncPort 是组合层向 transport 投影的商品 AI 知识库一键重同步窄端口。
// 它只声明 transport 真正调用的那一个方法，避免 composition 核心反向依赖 internal/server。
// 本端口只在组合层内部使用：Server 侧另有自己的消费者接口，两者按结构化子类型互相满足。
type ItemKnowledgeResyncPort interface {
	// ResyncItemFacts 重新同步指定上架商品的公开事实到知识库系统区，返回写入的系统区正文与同步时间（Unix 秒）。
	ResyncItemFacts(ctx context.Context, userID int64, cookieID, itemID string) (string, int64, error)
}

// TransportPorts 返回已完成构造的只读服务引用；调用方不得在运行期替换任何字段。
func (services *Services) TransportPorts() TransportPorts {
	if services == nil {
		return TransportPorts{}
	}
	// knowledgeResyncPort 是投影后的重同步端口；底层服务为 nil 时必须保持 nil 接口，
	// 否则 nil 指针会被装进接口形成 typed-nil，transport 侧的 nil 兜底会失效并在首次调用时 panic。
	var knowledgeResyncPort ItemKnowledgeResyncPort
	if services.knowledgeResync != nil {
		knowledgeResyncPort = services.knowledgeResync
	}
	// readinessPort 是投影后的自检端口；底层服务为 nil 时必须保持 nil 接口，理由与 knowledgeResyncPort 相同。
	var readinessPort ReadinessPort
	if services.readiness != nil {
		readinessPort = services.readiness
	}
	// resaleAssistancePort 是投影后的转卖辅助能力端口；底层聚合为 nil 时必须保持 nil 接口，理由与 readinessPort 相同。
	var resaleAssistancePort ResaleAssistancePort
	if services.resaleAssistance != nil {
		resaleAssistancePort = services.resaleAssistance
	}
	// resaleReconcilePort 是显式判 nil 后再装入接口的对账端口，杜绝 typed-nil。
	var resaleReconcilePort ResaleReconcilePort
	if services.resaleReconcile != nil {
		resaleReconcilePort = services.resaleReconcile
	}
	// resaleSourcingPort 是显式判 nil 后再装入接口的货源端口，杜绝 typed-nil。
	var resaleSourcingPort ResaleSourcingPort
	if services.resaleSourcing != nil {
		resaleSourcingPort = services.resaleSourcing
	}
	// resaleDropshipPort 是显式判 nil 后再装入接口的直发队列端口，杜绝 typed-nil。
	var resaleDropshipPort ResaleDropshipPort
	if services.resaleDropship != nil {
		resaleDropshipPort = services.resaleDropship
	}
	// draftPricingSummaryPort 是显式判 nil 后再装入接口的草稿生效价汇总端口，同样杜绝 typed-nil。
	var draftPricingSummaryPort ResaleDraftPricingSummaryPort
	if services.draftPricingSummary != nil {
		draftPricingSummaryPort = services.draftPricingSummary
	}
	// resaleStaleAdvicePort 是显式判 nil 后再装入接口的参谋端口，杜绝 typed-nil。
	var resaleStaleAdvicePort ResaleStaleAdvicePort
	if services.resaleStaleAdvice != nil {
		resaleStaleAdvicePort = services.resaleStaleAdvice
	}
	// resaleManagedRepricePort 是显式判 nil 后再装入接口的托管端口，同样杜绝 typed-nil。
	var resaleManagedRepricePort ResaleManagedRepricePort
	if services.resaleManagedReprice != nil {
		resaleManagedRepricePort = services.resaleManagedReprice
	}
	// recoveryPort 是显式判 nil 后再装入接口的恢复后台端口，杜绝 typed-nil。
	var recoveryPort RecoveryPort
	if services.recovery != nil {
		recoveryPort = services.recovery
	}
	// sourcing1688SettingsPort 是显式判 nil 后再装入接口的 1688 设置端口，杜绝 typed-nil。
	var sourcing1688SettingsPort Sourcing1688SettingsPort
	if services.sourcing1688Settings != nil {
		sourcing1688SettingsPort = services.sourcing1688Settings
	}
	return TransportPorts{
		Orders: services.orders, OrderRefreshJobs: services.orderRefreshJobs, ItemSinglePublish: services.itemSinglePublish,
		ItemBatchPreview: services.itemBatchPreview, ItemBatchManagement: services.itemBatchManagement,
		ItemCategoryRecommendation: services.itemCategoryRecommendation, ItemBatchPreviewPersistence: services.itemBatchPreviewPersistence,
		ItemBatchLocalPublish: services.itemBatchLocalPublish, ItemSync: services.itemSync, ItemCatalog: services.itemCatalog,
		ItemCatalogMutation: services.itemCatalogMutation, ItemAISettings: services.itemAISettings, AccountLogin: services.accountLogin, QRLogin: services.qrLogin,
		PlatformCredentials: services.platformCredentials, Authentication: services.authentication, LoginAudit: services.loginAudit,
		PasswordLogin: services.passwordLogin, AccountDelete: services.accountDelete, AccountProfile: services.accountProfile,
		AccountLongLogin: services.accountLongLogin, AccountSettings: services.accountSettings, AccountRuntime: services.accountRuntime,
		AccountSummaries: services.accountSummaries, AccountTasks: services.accountTasks, Chat: services.chat,
		UncertainNotifications: services.uncertainNotifications, NotificationChannels: services.notificationChannels,
		Analytics: services.analytics, AutomationIssues: services.automationIssues, AutomationAudit: services.automationAudit, AutomationRules: services.automationRules, DeliveryTemplates: services.deliveryTemplates,
		Cards: services.cards, APICardTester: services.apiCardTester, PublishAutomationRules: services.publishAutomationRules, DefaultReplies: services.defaultReplies, ItemGreetings: services.itemGreetings, Library: services.library,
		Keywords: services.keywords, Settings: services.settings, Admin: services.admin, RuntimeLogs: services.runtimeLogs, Resale: services.resale, KnowledgeResync: knowledgeResyncPort,
		Readiness: readinessPort, ResaleAssistance: resaleAssistancePort,
		ResaleReconcile: resaleReconcilePort, ResaleSourcing: resaleSourcingPort, ResaleDropship: resaleDropshipPort, DraftPricingSummary: draftPricingSummaryPort, ResaleStaleAdvice: resaleStaleAdvicePort, ResaleManagedReprice: resaleManagedRepricePort, ResaleBriefTransportPorts: services.resaleBriefPorts,
		Recovery: recoveryPort, Sourcing1688Settings: sourcing1688SettingsPort,
	}
}

// New 由进程组合根装配全部应用服务，并在启动前拒绝半初始化依赖。
func New(dependencies Dependencies) (*Services, error) {
	if dependencies.OrderDependencies == nil || dependencies.AccountDependencies == nil || dependencies.ItemDependencies == nil || dependencies.ResaleDependencies == nil || dependencies.ChatDependencies == nil || dependencies.AutomationDependencies == nil || dependencies.TransportApplications == nil || dependencies.OrderReconciliationRecovery == nil || dependencies.Manager == nil || dependencies.MTopClient == nil || dependencies.LongLoginClient == nil || dependencies.QRLogin == nil || dependencies.UpdateRunningCookie == nil || dependencies.LifecycleContext == nil {
		return nil, fmt.Errorf("应用服务组合依赖不完整")
	}
	// transportValidationErr 表示组合根预构造的 transport-facing 服务集合是否存在半初始化字段。
	if transportValidationErr := dependencies.TransportApplications.Validate(); transportValidationErr != nil {
		return nil, fmt.Errorf("transport 应用服务无效: %w", transportValidationErr)
	}
	// orderServices、orderRefreshJobs、orderBuildErr 分别是订单用例集合、刷新任务门面及其构造错误。
	orderServices, orderRefreshJobs, orderBuildErr := buildOrderServices(dependencies)
	if orderBuildErr != nil {
		return nil, orderBuildErr
	}
	// accountServices、accountBuildErr 分别是账号域应用服务集合及其构造错误。
	accountServices, accountBuildErr := buildAccountServices(dependencies)
	if accountBuildErr != nil {
		return nil, accountBuildErr
	}
	// sessionRecovery 统一适配平台 Session 失效分类、诊断日志和账号运行时恢复。
	sessionRecovery := dependencies.SessionRecovery
	// automationDependencies 提供自动化、默认回复和关键词用例的显式适配器工厂。
	automationDependencies := dependencies.AutomationDependencies
	// batchServices、batchServicesErr 分别是批量发布服务集合及其组合期错误。
	batchServices, batchServicesErr := buildItemBatchServices(dependencies, sessionRecovery, automationDependencies)
	if batchServicesErr != nil {
		return nil, batchServicesErr
	}
	// catalogServices、libraryService、catalogErr 分别是商品目录服务集合、本地资源库服务及其组合期错误。
	catalogServices, libraryService, catalogErr := buildCatalogAndLibrary(dependencies, sessionRecovery, batchServices.preview)
	if catalogErr != nil {
		return nil, catalogErr
	}
	// resaleService、resaleErr 分别是转卖采购台账服务集合及其构造错误；
	// 草稿发布需要图片库读图与单品发布能力，因此必须放在商品目录与资源库构造完成之后。
	resaleService, resaleErr := buildResaleService(dependencies, libraryService, catalogServices.singlePublish)
	if resaleErr != nil {
		return nil, resaleErr
	}
	// services 是完成构造后只读注入 Server 的应用服务集合。
	services := &Services{
		library:                     libraryService,
		resale:                      resaleService,
		lifecycleContext:            dependencies.LifecycleContext,
		qrLogin:                     dependencies.QRLogin,
		platformCredentials:         accountServices.platformCredentials,
		orders:                      orderServices,
		orderRefreshJobs:            orderRefreshJobs,
		orderReconciliationRecovery: dependencies.OrderReconciliationRecovery,
		itemSinglePublish:           catalogServices.singlePublish,
		itemBatchCoordinator:        batchServices.coordinator,
		itemBatchPreview:            batchServices.preview,
		itemBatchManagement:         batchServices.management,
		itemCategoryRecommendation:  catalogServices.categoryRecommendation,
		itemBatchPreviewPersistence: catalogServices.previewPersistence,
		itemBatchLocalPublish:       batchServices.localPublish,
		itemSync: itemapp.NewSyncService(dependencies.ItemDependencies.NewItemSyncRepository(dependencies.MTopClient, dependencies.Logger, dependencies.UpdateRunningCookie, func(ctx context.Context, cookieID string, err error) {
			if sessionRecovery != nil {
				sessionRecovery(ctx, cookieID, err)
			}
		})),
		itemCatalog:            catalogServices.catalog,
		itemCatalogMutation:    catalogServices.mutation,
		itemAISettings:         catalogServices.aiSettings,
		accountLogin:           accountServices.accountLogin,
		authentication:         nil,
		loginAudit:             accountServices.loginAudit,
		passwordLogin:          accountapp.NewPasswordLoginService(),
		accountDelete:          accountServices.accountDelete,
		accountProfile:         accountServices.accountProfile,
		accountLongLogin:       accountServices.accountLongLogin,
		accountSettings:        accountServices.accountSettings,
		accountRuntime:         accountServices.accountRuntime,
		accountSummaries:       accountServices.accountSummaries,
		accountTasks:           dependencies.TransportApplications.AccountTasks,
		credentialWake:         accountServices.credentialWake,
		chat:                   buildChatApplication(dependencies),
		uncertainNotifications: dependencies.TransportApplications.UncertainNotifications,
		notificationChannels:   dependencies.TransportApplications.NotificationChannels,
		analytics:              dependencies.TransportApplications.Analytics,
		automationRules:        dependencies.TransportApplications.AutomationRules,
		deliveryTemplates:      dependencies.TransportApplications.DeliveryTemplates,
		cards:                  dependencies.TransportApplications.Cards,
		apiCardTester:          dependencies.TransportApplications.APICardTester,
		publishAutomationRules: dependencies.TransportApplications.PublishAutomationRules,
		automationIssues:       dependencies.TransportApplications.AutomationIssues,
		automationAudit:        dependencies.TransportApplications.AutomationAudit,
		defaultReplies:         dependencies.TransportApplications.DefaultReplies,
		itemGreetings:          dependencies.TransportApplications.ItemGreetings,
		keywords:               dependencies.TransportApplications.Keywords,
		settings:               dependencies.TransportApplications.Settings,
		sourcing1688Settings:   dependencies.TransportApplications.Sourcing1688Settings,
		admin:                  dependencies.TransportApplications.Admin,
		runtimeLogs:            dependencies.TransportApplications.RuntimeLogs,
	}
	// authentication、authenticationErr 分别是认证应用服务及其构造错误。
	authentication, authenticationErr := accountapp.NewAuthenticationService(dependencies.AccountDependencies.NewAuthenticationRepository())
	if authenticationErr != nil {
		return nil, authenticationErr
	}
	services.authentication = authentication
	// knowledgeResync、knowledgeResyncErr 分别是知识库重同步服务及其构造错误；
	// 它只消费 dependencies 上的转卖与商品工厂，不依赖本函数前面已构造的任何服务，因此放在收尾处装配。
	knowledgeResync, knowledgeResyncErr := buildKnowledgeResyncService(dependencies)
	if knowledgeResyncErr != nil {
		return nil, knowledgeResyncErr
	}
	services.knowledgeResync = knowledgeResync
	// readiness 是开卖就绪自检与店铺话术草拟服务；它只消费 dependencies 上的自检工厂，
	// 不依赖本函数前面已构造的任何服务，因此同样放在收尾处装配。
	// 自检是可选增强：装配失败只让自检端点落固定文案，不阻断进程启动。
	readinessService := buildReadinessService(dependencies)
	services.readiness = readinessService
	// resaleAssistance 是转卖辅助能力聚合；它按同一组依赖工厂重新构造适配器，不复用 buildResaleService 的局部实例。
	// 四个能力都是可选增强：装配失败只让对应端点返回「能力未接入」，不阻断进程启动。
	services.resaleAssistance = buildResaleAssistanceService(dependencies, libraryService)
	buildResaleReconcileServices(dependencies, services)
	buildResaleSourcingServices(dependencies, services)
	buildResaleManagedRepriceServices(dependencies, services) // 装配滞销调价/换题参谋与白名单托管降价（可选降级，不阻断启动）
	// 装配每日经营简报与进阶只读模型（可选降级，不阻断启动）。
	buildResaleDailyBriefServices(dependencies, services)
	services.recovery = dependencies.RecoveryService
	return services, nil
}

// buildChatApplication 复用运行时组合根预先创建的聊天应用；旧测试构造路径仍按原依赖现场创建。
func buildChatApplication(dependencies Dependencies) *chatapp.Service {
	if dependencies.ChatApplication != nil {
		return dependencies.ChatApplication
	}
	return dependencies.ChatDependencies.NewChatSendingApplication(dependencies.Chat, dependencies.Manager, dependencies.MTopClient)
}

// buildOrderServices 构造订单用例集合及其刷新 worker 门面，并把后台诊断限制在组合根。
func buildOrderServices(dependencies Dependencies) (*orderapp.ServiceSet, *orderapp.RefreshJobService, error) {
	// orderRepository 保存订单应用服务共享的基础设施适配器。
	orderRepository := dependencies.OrderDependencies.NewOrderRepository()
	// orderReconciliation 保存订单补偿写入应用 Port 的数据库适配器。
	orderReconciliation := dependencies.OrderDependencies.NewOrderReconciliationRepository()
	// chatRefreshCallback 保存订单同步未匹配会话时按需刷新联系人缓存的组合回调。
	chatRefreshCallback := adapter.NewChatConversationRefreshCallback(adapter.NewChatRefreshProvider(dependencies.Chat, dependencies.Manager))
	// orderRuntime 保存订单服务共享的运行时能力适配器。
	// 订单详情协调器由 RuntimeBundle 在自动发货与订单刷新启动前共同固定，避免两条路径绕过彼此的限流。
	orderRuntime := adapter.NewOrderRuntimeAdapterWithOrderDetails(dependencies.OrderDependencies, dependencies.Manager, dependencies.Automation, dependencies.Notifier, dependencies.MTopClient, dependencies.UpdateRunningCookie, dependencies.SessionRecovery, dependencies.Logger, orderReconciliation, dependencies.OrderDetails, chatRefreshCallback)
	// orderServices 保存应用层统一构造的订单业务服务集合。
	orderServices := orderapp.NewServiceSet(orderRepository, orderRepository, orderRuntime, orderRuntime, dependencies.OrderDependencies.NewOrderRefreshJobRepository(), refreshOrderChunkSize)
	// orderRefreshRunner 是订单刷新后台 worker 与恢复扫描的生命周期拥有者。
	orderRefreshRunner, orderRefreshRunnerErr := orderapp.NewRefreshJobRunner(
		orderServices.RefreshJobs,
		orderServices.Refresh,
		orderapp.RefreshJobRunnerOptions{
			OnWorkerError: func(jobID string, err error) {
				if dependencies.Logger != nil {
					dependencies.Logger.Warn("订单刷新后台任务结束", "job_id", jobID, "err", err)
				}
			},
			OnRecoveryError: func(err error) {
				if dependencies.Logger != nil {
					dependencies.Logger.Warn("扫描订单刷新恢复任务失败", "err", err)
				}
			},
		},
	)
	if orderRefreshRunnerErr != nil {
		return nil, nil, fmt.Errorf("构造订单刷新运行器失败: %w", orderRefreshRunnerErr)
	}
	// orderRefreshJobs 是订单刷新任务应用 facade，封装归属、租约和 worker 启动编排。
	orderRefreshJobs, orderRefreshJobsErr := orderapp.NewRefreshJobService(orderServices.RefreshJobs, orderServices.Refresh, orderRefreshRunner, orderapp.RefreshJobServiceOptions{})
	if orderRefreshJobsErr != nil {
		return nil, nil, fmt.Errorf("构造订单刷新应用服务失败: %w", orderRefreshJobsErr)
	}
	return orderServices, orderRefreshJobs, nil
}
