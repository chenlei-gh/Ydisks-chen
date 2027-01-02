package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// Store 聚合各 repository，供上层（HTTP server、account supervisor 等）统一持有。
type Store struct {
	DB                *sql.DB
	Dialect           Dialect
	Users             *Users
	Sessions          *Sessions
	Cookies           *Cookies
	Items             *Items
	Cards             *Cards
	Automation        *AutomationRules
	DeliveryTemplates *DeliveryTemplateStore
	Orders            *Orders
	// OrderWrites 保存订单与商品基础信息跨仓储原子写入的窄 Unit of Work。
	OrderWrites      *OrderWriteUnitOfWork
	Reconciliations  *OrderReconciliations
	OrderRefreshJobs *OrderRefreshJobs
	Keywords         *Keywords
	DefaultReps      *DefaultReplies
	ItemReps         *ItemReplies
	// ItemGreetings 保存商品首次回复规则与按会话去重的投递记录。
	ItemGreetings *ItemGreetings
	// LibraryImages 保存本地资源库图片的元数据；图片字节位于上传根目录。
	LibraryImages *LibraryImages
	// ProductTemplates 保存可批量铺货的商品模板。
	ProductTemplates *ProductTemplates
	AIReply          *AIReply
	// AIUsage 保存模型调用的 Token、耗时和结果状态，不保存请求正文或 API Key。
	AIUsage *AIUsage
	// AIBudget 以原子事务维护账号级 AI 调用次数与耗时预算计数器。
	AIBudget *AIBudget
	// AIReversePricing 保存「先拍后砍」反向改订单价的终态决策审计；追加式，只新增不覆盖，
	// 同时是「单账号日上限」与「禁止自动重放同一报价」的权威数据源。
	AIReversePricing *AIReversePricingRuns
	// ItemAISettings 保存商品级 AI 启停覆盖与专属资料。
	ItemAISettings *ItemAISettings
	// AISalesState 保存卖家侧智能销售的按会话买家需求、顾虑与双方报价记忆，不存底价或密钥。
	AISalesState   *AISalesStateStore
	Notifications  *Notifications
	Settings       *SystemSettings
	UserSettings   *UserSettings
	WSMessages     *WSMessageStore
	PublishBatches *ItemPublishBatches
	// SinglePublishOperations 保存单商品发布的远端请求检查点，未知结果不得自动重发。
	SinglePublishOperations *SinglePublishOperations
	// ResalePurchases 保存转卖工作台的采购台账，含冻结的成本底价。
	ResalePurchases *ResalePurchases
	// ResaleCosts 保存转卖工作台的成本参数（平台费率、退货损耗、默认运费与毛利）。
	ResaleCosts *ResaleCostSettingsStore
	// ResaleMarket 保存转卖工作台的行情样本，用于校准预期售价。
	ResaleMarket *ResaleMarketSamples
	// ResaleCandidates 保存转卖工作台的选品池候选，含 AI 解析结果原文。
	ResaleCandidates *ResaleCandidates
	// ResaleInspections 保存转卖工作台的验货记录；追加式，只新增不覆盖。
	ResaleInspections *ResaleInspections
	// ResaleDrafts 保存转卖工作台的待上架草稿。
	ResaleDrafts *ResaleDrafts
	// ResaleSales 保存转卖工作台的销售单，记录每一件已上架货物的每一次成交。
	ResaleSales *ResaleSales
	// ResaleReturns 保存转卖工作台的退货对账记录；追加式，只新增不覆盖。
	ResaleReturns *ResaleReturns
	// ResaleReprice 保存转卖工作台的受控在售改价审计事件；追加式，只新增不覆盖，
	// 同时是「同账号最小间隔」「单账号单日上限」与「不确定结果熔断」的权威数据源。
	ResaleReprice *ResaleRepriceEvents
	// ResaleReconcileCases 保存转卖自动成交与退款退货的人工对账待办；未结案唯一键由 active_key 保证。
	ResaleReconcileCases *ResaleReconcileCases
	// ResaleSourcing 保存多货源商品记录与闲鱼直发商品映射。
	ResaleSourcing *ResaleSourcing
	// ResaleDropship 保存厂家直发待采购任务队列及联查视图。
	ResaleDropship *ResaleDropship
	// ResaleManagedReprice 保存转卖滞销托管降价策略、账号级持久熔断与本地只读事实查询；默认全局关闭。
	ResaleManagedReprice *ResaleManagedReprice
	// ResaleDailyBrief 保存每日经营简报的运行台账与本地只读指标聚合查询。
	ResaleDailyBrief *ResaleDailyBrief
	// ResaleDenoiseBatches 保存行情去噪中位数摘要批次（只追加幂等，不改写行情样本表）。
	ResaleDenoiseBatches *ResaleDenoiseBatches
	// ResaleAIUsage 保存转卖 AI（选品解析与上架写稿）的用户级用量账本；追加式，只新增不覆盖。
	// 它与账号级 AIUsage 刻意分成两张表：转卖用例只持有使用者身份、没有账号上下文，
	// 写账号级账本会因缺少 cookie_id 外键行而失败，账号级聚合也必须 JOIN cookies 才取得到数据。
	// 账本只保存提供商主机名、模型名、任务类型、Token 与耗时，绝不保存提示词、响应正文或 API Key。
	ResaleAIUsage *ResaleAIUsage
	// ResaleAIBudget 以原子事务维护转卖 AI 的用户级调用次数与耗时预算计数器。
	// 本批不装配预算闸门：全仓没有预算上限的配置来源，四个上限恒为 0 即恒不受限，装配即死代码。
	ResaleAIBudget *ResaleAIBudget
	// ResaleWrites 保存销售单、退货记录与采购单状态跨仓储原子写入的窄 Unit of Work。
	ResaleWrites *ResaleWriteUnitOfWork
	Tokens       *AccountTokens
	Renewal      *RenewalStore
	LoginLogs    *AccountLoginLogs
	RiskLogs     *RiskControlLogs
	// SecurityAudit 保存敏感配置访问审计记录。
	SecurityAudit *SecurityAuditLogs
	Chats         *ChatStore
	// ProactiveChat 保存主动开聊底座的幂等预留、频控熔断与审计仓储。
	ProactiveChat *ProactiveChatOutreach
	// BuyerAssistant 保存买家侧 AI 采购助手的按会话配置、预算安全阀参数与跟进状态。
	BuyerAssistant *BuyerAssistantStore
	// Recovery 保存账号级断线/休眠恢复进度与入站消息业务处理账本。
	Recovery     *RecoveryStore
	AccountTasks *AccountTaskStore
	Admin          *AdminQueries
	Analytics      *AnalyticsQueries

	credentialMu    sync.Mutex
	credentialLocks map[string]*credentialLockEntry
	// pricingModeMu 串行化 AI 议价与固定规则改价的互斥配置写入；锁内只允许短数据库事务，禁止外部 I/O。
	pricingModeMu sync.Mutex
}

// LockPricingMode 串行化当前进程内的互斥改价模式检查与写入。
func (s *Store) LockPricingMode() func() {
	if s == nil {
		return func() {}
	}
	s.pricingModeMu.Lock()
	return s.pricingModeMu.Unlock
}

// credentialLockEntry 保存单个账号凭证锁及当前排队/持有者数量。
type credentialLockEntry struct {
	// mu 串行化该账号的 Cookie、token 和 metadata 状态变更。
	mu sync.Mutex
	// refs 记录仍可能使用该 entry 的调用方数量，用于安全回收空闲锁。
	refs int
}

// NewStore 基于 *sql.DB 构造聚合 store。dialect 用于业务 SQL 方言分支。
func NewStore(db *sql.DB, dialect Dialect) *Store {
	// codec 保存用于敏感字段静态加密的编解码器，只传给允许处理秘密的仓储。
	codec := secretCodecFromEnvironment()
	// items、orders 保存 Store 内共享的商品和订单仓储；Unit of Work 必须复用它们以保持方言与连接池一致。
	items, orders := &Items{DB: db, Dialect: dialect}, &Orders{DB: db, Dialect: dialect}
	// resalePurchases 保存 Store 内共享的采购台账仓储；转卖 Unit of Work 必须复用它以保持方言与连接池一致。
	resalePurchases := &ResalePurchases{DB: db, Dialect: dialect}
	// resaleSales 保存 Store 内共享的销售单仓储；同一连接池上的写入才能与采购单状态同事务提交。
	resaleSales := &ResaleSales{DB: db, Dialect: dialect}
	// resaleReturns 保存 Store 内共享的退货对账仓储；退货与销售单标记必须落在同一个事务里。
	resaleReturns := &ResaleReturns{DB: db, Dialect: dialect}
	return &Store{
		DB:                      db,
		Dialect:                 dialect,
		Users:                   &Users{DB: db},
		Sessions:                &Sessions{DB: db, Dialect: dialect},
		Cookies:                 &Cookies{DB: db, Dialect: dialect, codec: codec},
		Items:                   items,
		Cards:                   &Cards{DB: db, Dialect: dialect, codec: codec},
		Automation:              &AutomationRules{DB: db, Dialect: dialect, codec: codec},
		DeliveryTemplates:       &DeliveryTemplateStore{DB: db, Dialect: dialect},
		Orders:                  orders,
		OrderWrites:             newOrderWriteUnitOfWork(db, orders, items),
		Reconciliations:         &OrderReconciliations{DB: db, Dialect: dialect},
		OrderRefreshJobs:        &OrderRefreshJobs{DB: db},
		Keywords:                &Keywords{DB: db, Dialect: dialect},
		DefaultReps:             &DefaultReplies{DB: db, Dialect: dialect},
		ItemReps:                &ItemReplies{DB: db, Dialect: dialect},
		ItemGreetings:           &ItemGreetings{DB: db, Dialect: dialect},
		LibraryImages:           &LibraryImages{DB: db, Dialect: dialect},
		ProductTemplates:        &ProductTemplates{DB: db, Dialect: dialect},
		AIReply:                 &AIReply{DB: db, Dialect: dialect, codec: codec},
		AIUsage:                 &AIUsage{DB: db},
		AIBudget:                &AIBudget{DB: db, Dialect: dialect},
		AIReversePricing:        &AIReversePricingRuns{DB: db, Dialect: dialect},
		ItemAISettings:          &ItemAISettings{DB: db, Dialect: dialect},
		AISalesState:            &AISalesStateStore{DB: db, Dialect: dialect},
		Notifications:           &Notifications{DB: db, Dialect: dialect, codec: codec},
		Settings:                &SystemSettings{DB: db, Dialect: dialect, codec: codec},
		UserSettings:            &UserSettings{DB: db, Dialect: dialect},
		WSMessages:              &WSMessageStore{DB: db},
		PublishBatches:          &ItemPublishBatches{DB: db},
		SinglePublishOperations: &SinglePublishOperations{DB: db},
		ResalePurchases:         resalePurchases,
		ResaleCosts:             &ResaleCostSettingsStore{DB: db, Dialect: dialect},
		ResaleMarket:            &ResaleMarketSamples{DB: db, Dialect: dialect},
		ResaleCandidates:        &ResaleCandidates{DB: db, Dialect: dialect},
		ResaleInspections:       &ResaleInspections{DB: db, Dialect: dialect},
		ResaleDrafts:            &ResaleDrafts{DB: db, Dialect: dialect},
		ResaleSales:             resaleSales,
		ResaleReturns:           resaleReturns,
		ResaleReprice:           &ResaleRepriceEvents{DB: db, Dialect: dialect},
		ResaleReconcileCases:    &ResaleReconcileCases{DB: db, Dialect: dialect},
		ResaleSourcing:          &ResaleSourcing{DB: db, Dialect: dialect},
		ResaleDropship:          &ResaleDropship{DB: db, Dialect: dialect},
		ResaleManagedReprice:    &ResaleManagedReprice{DB: db, Dialect: dialect},
		ResaleDailyBrief:        &ResaleDailyBrief{DB: db, Dialect: dialect},
		ResaleDenoiseBatches:    &ResaleDenoiseBatches{DB: db, Dialect: dialect},
		ResaleAIUsage:           &ResaleAIUsage{DB: db},
		ResaleAIBudget:          &ResaleAIBudget{DB: db, Dialect: dialect},
		ResaleWrites:            newResaleWriteUnitOfWork(db, resaleSales, resaleReturns, resalePurchases),
		Tokens:                  &AccountTokens{DB: db, Dialect: dialect, codec: codec},
		Renewal:                 &RenewalStore{DB: db, Dialect: dialect},
		LoginLogs:               &AccountLoginLogs{DB: db},
		RiskLogs:                &RiskControlLogs{DB: db, Dialect: dialect},
		SecurityAudit:           &SecurityAuditLogs{DB: db},
		Chats:                   &ChatStore{DB: db, Dialect: dialect},
		ProactiveChat:           &ProactiveChatOutreach{DB: db, Dialect: dialect},
		BuyerAssistant:          &BuyerAssistantStore{DB: db, Dialect: dialect},
		Recovery:                &RecoveryStore{DB: db, Dialect: dialect},
		AccountTasks:            &AccountTaskStore{DB: db, Dialect: dialect},
		Admin:                   &AdminQueries{DB: db},
		Analytics:               &AnalyticsQueries{DB: db},
		credentialLocks:         make(map[string]*credentialLockEntry),
	}
}

// ReadSensitiveSetting 读取指定用户可用的敏感系统设置，并在解密前写入不含秘密值的访问审计。
// userID 必须是正数；key 必须属于敏感设置白名单；action 和 resource 用于区分调用场景。
// 审计存储不可用或参数不合法时拒绝读取，避免未记录的秘密访问继续执行。
func (s *Store) ReadSensitiveSetting(ctx context.Context, userID int64, key, action, resource string) (string, error) {
	if s == nil || s.Settings == nil {
		return "", errors.New("敏感设置存储未初始化")
	}
	if userID <= 0 {
		return "", ErrInvalidUserID
	}
	key = strings.TrimSpace(key)
	if !IsSensitiveSettingKey(key) {
		return "", fmt.Errorf("设置 %q 不属于敏感设置白名单", key)
	}
	if strings.TrimSpace(action) == "" || strings.TrimSpace(resource) == "" {
		return "", errors.New("敏感设置审计上下文无效")
	}
	if s.SecurityAudit == nil {
		return "", errors.New("敏感设置访问审计未初始化")
	}
	// auditErr 表示敏感设置读取前写入访问审计时发生的错误。
	auditErr := s.SecurityAudit.Add(ctx, SecurityAuditLog{
		UserID: userID, Action: strings.TrimSpace(action), Resource: strings.TrimSpace(resource),
		Keys: []string{key}, Outcome: "accepted",
	})
	if auditErr != nil {
		return "", fmt.Errorf("记录敏感设置访问审计失败: %w", auditErr)
	}
	// value、readErr 保存审计成功后解密得到的设置值及读取错误；value 只返回给受控调用方。
	value, readErr := s.Settings.Get(ctx, key)
	if readErr != nil {
		return "", readErr
	}
	return value, nil
}

// ReadSensitiveSettingForAccount 按账号所有者读取敏感系统设置并记录访问审计。
// 账号所有者通过非敏感账号 ID 查询得到，调用方无需持有或传递登录 Cookie、密码等凭证字段。
func (s *Store) ReadSensitiveSettingForAccount(ctx context.Context, cookieID, key, action, resource string) (string, error) {
	if s == nil || s.Cookies == nil {
		return "", errors.New("账号凭证存储未初始化")
	}
	// ownerID、ownerErr 保存账号所有者查询结果；该查询只读取 user_id，不解密任何凭证。
	ownerID, ownerErr := s.Cookies.GetOwnerID(ctx, strings.TrimSpace(cookieID))
	if ownerErr != nil {
		return "", fmt.Errorf("读取敏感设置所属账号失败: %w", ownerErr)
	}
	return s.ReadSensitiveSetting(ctx, ownerID, key, action, resource)
}

// LockAccountCredentials serializes Cookie/token state transitions for one
// account across the IM runtime and renewal scheduler. The returned function
// must be called exactly once.
// LockAccountCredentials 封装锁账号Credentials业务协调。
func (s *Store) LockAccountCredentials(cookieID string) func() {
	if s == nil {
		return func() {}
	}
	s.credentialMu.Lock()
	if s.credentialLocks == nil {
		s.credentialLocks = make(map[string]*credentialLockEntry)
	}
	// entry 保存账号锁及其引用计数。
	entry := s.credentialLocks[cookieID]
	if entry == nil {
		entry = &credentialLockEntry{}
		s.credentialLocks[cookieID] = entry
	}
	entry.refs++
	s.credentialMu.Unlock()
	entry.mu.Lock()
	// unlocked 防止异常重复调用释放函数破坏锁和引用计数。
	unlocked := false
	// unlockMu 保护释放函数的幂等状态。
	var unlockMu sync.Mutex
	return func() {
		unlockMu.Lock()
		if unlocked {
			unlockMu.Unlock()
			return
		}
		unlocked = true
		unlockMu.Unlock()
		entry.mu.Unlock()
		s.credentialMu.Lock()
		entry.refs--
		if entry.refs == 0 && s.credentialLocks[cookieID] == entry {
			delete(s.credentialLocks, cookieID)
		}
		s.credentialMu.Unlock()
	}
}
