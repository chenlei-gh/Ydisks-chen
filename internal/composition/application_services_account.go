package composition

import (
	"fmt"

	"xianyu-go/internal/adapter"
	accountapp "xianyu-go/internal/application/account"
	automationapp "xianyu-go/internal/application/automation"
)

// accountServices 聚合账号域应用服务；组合根按账号域一次构造，transport 只消费只读引用。
type accountServiceSet struct {
	// platformCredentials 将账号凭证读取限制在消费者定义的只读应用端口。
	platformCredentials *accountapp.PlatformCredentialService
	// accountProfile 编排平台资料刷新与非敏感摘要持久化。
	accountProfile *accountapp.ProfileService
	// accountLongLogin 承载平台调用、Cookie 快照合并和凭证写回。
	accountLongLogin *accountapp.LongLoginService
	// accountSettings 提供账号设置、登录信息、启停和暂停用例。
	accountSettings *accountapp.SettingsService
	// accountSummaries 提供账号摘要、所有权和管理员账号列表用例。
	accountSummaries *accountapp.SummaryService
	// accountRuntime 提供凭证写回后的运行时同步与状态快照用例。
	accountRuntime *accountapp.RuntimeService
	// accountDelete 负责停止 fencing 和归属复核后的持久化删除。
	accountDelete *accountapp.DeleteService
	// loginAudit 负责登录方式归一化、账号启用和审计日志写入。
	loginAudit *accountapp.LoginAuditService
	// accountLogin 组合手动 Cookie 与二维码登录用例，只在组合层持有适配器细节。
	accountLogin *accountLoginService
	// credentialWake 负责凭证恢复后的自动化任务唤醒。
	credentialWake *automationapp.CredentialWakeService
}

// buildAccountServices 构造账号域应用服务集合：凭证、资料、长登录、设置、摘要、运行时、删除、审计与登录编排。
// 明文 Cookie 只存在于请求范围的写入端口中，不进入任何长期服务状态；构造失败时返回零值集合与可展示原因。
func buildAccountServices(dependencies Dependencies) (accountServiceSet, error) {
	// accountProfile 保存账号资料刷新用例的构造结果。
	// accountRepository 提供账号登录、资料摘要和删除共用的数据库适配器。
	accountRepository := dependencies.AccountDependencies.NewAccountLoginRepository()
	// platformCredentials 将账号凭证读取限制在消费者定义的只读应用端口。
	platformCredentials, platformCredentialsErr := accountapp.NewPlatformCredentialService(accountRepository)
	if platformCredentialsErr != nil {
		return accountServiceSet{}, fmt.Errorf("构造平台凭证服务失败: %w", platformCredentialsErr)
	}
	// cookieWriterFactory 将明文 Cookie 封装在 adapter 的请求范围实例中，Server 不持有凭证仓储。
	cookieWriterFactory := func(cookies string) accountapp.CookieWriter {
		return adapter.NewAccountCookieWriter(accountRepository, platformCredentials, cookies, dependencies.Logger)
	}
	// cookieUpdaterFactory 将既有账号的明文 Cookie 封装在 adapter 的请求范围实例中。
	cookieUpdaterFactory := func(cookies string) accountapp.CookieUpdater {
		return adapter.NewAccountCookieWriter(accountRepository, platformCredentials, cookies, dependencies.Logger)
	}
	// sessionRecovery 统一适配平台 Session 失效分类、诊断日志和账号运行时恢复。
	sessionRecovery := dependencies.SessionRecovery
	// accountProfile 由应用层服务编排平台资料刷新与非敏感摘要持久化。
	accountProfile, profileErr := accountapp.NewProfileService(accountRepository, adapter.NewAccountProfilePort(accountRepository, dependencies.MTopClient, dependencies.UpdateRunningCookie, sessionRecovery, dependencies.Logger))
	if profileErr != nil {
		return accountServiceSet{}, fmt.Errorf("构造账号资料服务失败: %w", profileErr)
	}
	// accountLongLogin 由适配器承载平台调用、Cookie 快照合并和凭证写回。
	accountLongLogin, longLoginErr := accountapp.NewLongLoginService(
		accountRepository,
		adapter.NewLongLoginAdapter(accountRepository, dependencies.LongLoginClient, dependencies.UpdateRunningCookie, dependencies.Logger),
	)
	if longLoginErr != nil {
		return accountServiceSet{}, fmt.Errorf("构造账号长登录服务失败: %w", longLoginErr)
	}
	// settingsRuntime 将运行时启停绑定到协调器 Context，避免把请求 Context 错误当成账号实例生命周期。
	settingsRuntime := accountapp.SettingsRuntime(settingsRuntimeTransport{manager: dependencies.Manager, lifecycleContext: dependencies.LifecycleContext})
	// accountSettings、accountSettingsErr 保存账号设置应用服务及其装配错误。
	accountSettings, accountSettingsErr := accountapp.NewSettingsService(dependencies.AccountDependencies.NewAccountSettingsRepository(), settingsRuntime)
	if accountSettingsErr != nil {
		return accountServiceSet{}, fmt.Errorf("构造账号设置服务失败: %w", accountSettingsErr)
	}
	// accountSummaryRepository 保存普通用户与管理员共用的摘要查询适配器。
	accountSummaryRepository := dependencies.AccountDependencies.NewAccountSummaryRepository()
	// accountSummaries、accountSummariesErr 保存账号摘要应用服务及其构造错误。
	accountSummaries, accountSummariesErr := accountapp.NewSummaryService(accountSummaryRepository, accountSummaryRepository)
	if accountSummariesErr != nil {
		return accountServiceSet{}, fmt.Errorf("构造账号摘要服务失败: %w", accountSummariesErr)
	}
	// credentialWake 负责将凭证恢复后的任务唤醒写入收口到适配器。
	// automationDependencies 提供自动化、默认回复和关键词用例的显式适配器工厂。
	automationDependencies := dependencies.AutomationDependencies
	if automationDependencies == nil {
		return accountServiceSet{}, fmt.Errorf("自动化专用依赖未装配")
	}
	// credentialWake、credentialWakeErr 保存凭证恢复后的自动化唤醒应用服务及装配错误。
	credentialWake, credentialWakeErr := automationapp.NewCredentialWakeService(automationDependencies.NewAutomationCredentialWakeRepository())
	if credentialWakeErr != nil {
		return accountServiceSet{}, fmt.Errorf("构造凭证恢复唤醒服务失败: %w", credentialWakeErr)
	}
	// accountRuntime 将 Manager 与凭证恢复后的自动化唤醒收口到账号应用端口。
	accountRuntime := accountapp.NewRuntimeService(adapter.NewAccountRuntimePort(dependencies.Manager), credentialWake)
	// loginSuccess 负责登录成功后的资料刷新和启用账号运行时重启，避免 Server 持有业务编排。
	loginSuccess := accountapp.NewLoginSuccessService(accountRepository, accountProfile, accountRepository, accountRuntime, func(message string, err error) {
		if dependencies.Logger != nil {
			dependencies.Logger.Warn(message, "err", err)
		}
	})
	// loginAudit 负责登录方式、账号启用和审计日志写入，生命周期适配器只组合应用端口。
	loginAudit := accountapp.NewLoginAuditService(dependencies.AccountDependencies.NewAccountLoginAuditRepository())
	// loginLifecycle 将手动登录与扫码登录的成功后续动作收口到 adapter，不再反向持有 Server。
	loginLifecycle := adapter.NewAccountLoginLifecycle(loginAudit, loginSuccess, dependencies.Logger)
	// deleteRuntime 是可选的账号运行时端口；显式保持 nil，避免把 nil *Manager 装入非空接口后触发 panic。
	var deleteRuntime accountapp.DeleteRuntime
	if dependencies.Manager != nil {
		deleteRuntime = dependencies.Manager
	}
	// accountDelete 是账号删除用例的构造结果，运行时端口可为空以兼容无 Manager 的测试 Server。
	accountDelete, deleteErr := accountapp.NewDeleteService(accountRepository, deleteRuntime)
	if deleteErr != nil {
		return accountServiceSet{}, fmt.Errorf("构造账号删除服务失败: %w", deleteErr)
	}
	// accountLoginCreate 是手动 Cookie 登录应用服务的构造结果。
	accountLoginCreate, accountLoginCreateErr := accountapp.NewLoginService(loginLifecycle)
	if accountLoginCreateErr != nil {
		return accountServiceSet{}, fmt.Errorf("构造账号登录创建服务失败: %w", accountLoginCreateErr)
	}
	// accountQRLogin 是扫码成功凭证持久化应用服务的构造结果；零值测试 Server 暂不装配数据库端口。
	var accountQRLogin *accountapp.QRLoginService
	if dependencies.AccountDependencies != nil {
		// accountQRLoginErr 保存扫码应用服务装配失败原因。
		var accountQRLoginErr error
		accountQRLogin, accountQRLoginErr = accountapp.NewQRLoginService(dependencies.AccountDependencies.NewQRLoginRepository(), loginLifecycle)
		if accountQRLoginErr != nil {
			return accountServiceSet{}, fmt.Errorf("构造扫码登录服务失败: %w", accountQRLoginErr)
		}
	}
	// qrSessionRegistry 将扫码会话所有权、过期回收和幂等结果放在应用边界内。
	qrSessionRegistry := accountapp.NewQRLoginSessionRegistry()
	return accountServiceSet{
		platformCredentials: platformCredentials,
		accountProfile:      accountProfile,
		accountLongLogin:    accountLongLogin,
		accountSettings:     accountSettings,
		accountSummaries:    accountSummaries,
		accountRuntime:      accountRuntime,
		accountDelete:       accountDelete,
		loginAudit:          loginAudit,
		accountLogin:        &accountLoginService{cookieWriterFactory: cookieWriterFactory, cookieUpdaterFactory: cookieUpdaterFactory, sessionPort: accountRepository, createApplication: accountLoginCreate, qrApplication: accountQRLogin, qrSessions: qrSessionRegistry},
		credentialWake:      credentialWake,
	}, nil
}
