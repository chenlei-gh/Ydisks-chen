package resale

import (
	"context"
	"errors"
)

// 托管降价哨兵错误：供 transport 按 errors.Is 映射为稳定的 404 或 409 状态码，文案不含凭证与平台原始响应。
var (
	// ErrManagedRunInProgress 表示同一进程内已有一轮托管降价正在执行，并发重入请求映射为 409。
	ErrManagedRunInProgress = errors.New("托管改价正在执行，请稍后查看结果")
	// ErrManagedPolicyNotFound 表示指定采购单不存在白名单托管策略或策略不属于当前用户。
	ErrManagedPolicyNotFound = errors.New("托管降价策略不存在")
	// ErrManagedCookieNotFound 表示指定账号不存在或不属于当前用户。
	ErrManagedCookieNotFound = errors.New("托管账号不存在或不属于当前用户")
	// ErrManagedCircuitNotFound 表示指定账号没有熔断记录，无法执行复位。
	ErrManagedCircuitNotFound = errors.New("该账号暂无托管熔断记录")
)

// ManagedPolicy 是用户为单个在售实物商品配置的托管降价白名单策略；金额单位一律为分。
type ManagedPolicy struct {
	// ID 是策略主键，新建前为 0。
	ID int64
	// UserID 是策略归属用户，所有读写必须按该字段隔离。
	UserID int64
	// PurchaseID 是关联采购单主键；同一用户同一采购单最多一条策略。
	PurchaseID int64
	// CookieID 是托管执行账号标识；只能取自采购单当前上架账号。
	CookieID string
	// ItemID 是平台商品标识；只能取自采购单当前上架商品标识。
	ItemID string
	// MinPriceCents 是用户配置的单品最低托管价（分）；执行时仍与实时冻结底价取较大者。
	MinPriceCents int64
	// MaxSingleDropBps 是单次最大降幅（万分比，范围 1..500，硬上限 5%）。
	MaxSingleDropBps int64
	// MinIntervalDays 是同一商品两次托管改价的最小间隔天数（1..30）。
	MinIntervalDays int64
	// Enabled 是单品托管开关；重存策略不得绕过已熔断账号的熔断状态。
	Enabled bool
	// CreatedAtUnix 是首次创建时间（Unix 秒），更新时保留原值。
	CreatedAtUnix int64
	// UpdatedAtUnix 是最近更新时间（Unix 秒）。
	UpdatedAtUnix int64
}

// ManagedPolicyView 是策略连同采购单、参考价、有效底价、熔断与擦亮状态组装后的应用层读模型；金额单位为分。
type ManagedPolicyView struct {
	// Policy 是白名单策略本体字段。
	Policy ManagedPolicy
	// Title 是采购单标题，仅供所属用户面板识别，不写入改价审计。
	Title string
	// PurchaseStatus 是采购单当前状态；托管只允许 listed。
	PurchaseStatus string
	// ListedCookieID 是采购单当前记录的上架账号标识，用于核对策略快照防漂移。
	ListedCookieID string
	// ListedItemID 是采购单当前记录的平台商品标识，用于核对策略快照防漂移。
	ListedItemID string
	// FloorPriceCents 是采购单当前记录的冻结成本底价（分）。
	FloorPriceCents int64
	// ExpectedPriceCents 是采购单预期售价（分），作为本地参考价末级回退。
	ExpectedPriceCents int64
	// ReferencePriceCents 是本地参考价（分）：最新 applied 生效价 → published 草稿价 → expected_price_cents，可能为 0。
	ReferencePriceCents int64
	// CircuitOpen 表示该策略执行账号当前是否处于持久熔断状态，由应用层组装时按账号查询填入。
	CircuitOpen bool
	// PolishEnabled 表示该策略执行账号是否开启自动擦亮，由应用层组装时只读查询填入。
	PolishEnabled bool
	// LastPolishAt 是最近自动擦亮时间（Unix 秒），未擦亮为 0。
	LastPolishAt int64
	// LastPolishDate 是最近自动擦亮日期文本，未擦亮为空串。
	LastPolishDate string
	// EffectiveFloorCents 是实际生效的托管下限 max(FloorPriceCents, Policy.MinPriceCents)，单位为分。
	EffectiveFloorCents int64
}

// ManagedCircuit 是账号级持久熔断记录；熔断只能由人工显式确认复位，进程重启不自动恢复。
type ManagedCircuit struct {
	// ID 是熔断记录主键。
	ID int64
	// UserID 是归属用户。
	UserID int64
	// CookieID 是被熔断的账号标识（非凭证本身）。
	CookieID string
	// CircuitOpen 为 true 表示该账号托管处于熔断状态。
	CircuitOpen bool
	// Reason 是触发熔断的固定安全中文原因，不含凭证或平台原始错误。
	Reason string
	// TriggerPurchaseID 是触发熔断时的采购单主键；无则为 0。
	TriggerPurchaseID int64
	// TrippedAtUnix 是最近触发熔断的时间（Unix 秒）；人工复位后保留用于审计。
	TrippedAtUnix int64
	// ResetAtUnix 是最近人工复位时间（Unix 秒）；0 表示从未复位或本次熔断后尚未复位。
	ResetAtUnix int64
	// UpdatedAtUnix 是最近更新时间（Unix 秒）。
	UpdatedAtUnix int64
}

// ManagedSettings 是托管降价全局开关与当前用户全部熔断记录的聚合视图。
type ManagedSettings struct {
	// Enabled 是全局托管开关；严格读取设置值 == "true" 才为 true，默认关闭。
	Enabled bool
	// Circuits 是当前用户的熔断记录列表（含已复位历史行），非 nil 切片。
	Circuits []ManagedCircuit
}

// ManagedPolicyUpsertInput 是新增或更新白名单策略的应用层入参；金额单位为分。
type ManagedPolicyUpsertInput struct {
	// PurchaseID 是目标采购单主键，必须为正且属于当前用户。
	PurchaseID int64
	// MinPriceCents 是单品最低托管价（分），必须 >0 且不低于实时冻结底价。
	MinPriceCents int64
	// MaxSingleDropBps 是单次最大降幅（万分比），必须在 [1,500] 内。
	MaxSingleDropBps int64
	// MinIntervalDays 是同一商品最小改价间隔天数，必须在 [1,30] 内。
	MinIntervalDays int64
	// Enabled 是保存后的单品开关状态。
	Enabled bool
}

// ManagedRunResult 是单轮托管检查的结果；单轮最多把一个候选推进到平台改价阶段，其余候选只做本地跳过统计。
type ManagedRunResult struct {
	// StartedAt 是本轮开始时间（Unix 秒），取自注入时钟。
	StartedAt int64
	// FinishedAt 是本轮结束时间（Unix 秒），取自注入时钟。
	FinishedAt int64
	// Attempted 表示本轮是否实际调用了平台改价端口。
	Attempted bool
	// ScannedPolicies 是本轮读取到的已启用白名单策略条数（上限 ManagedMaxCandidatesPerRun）。
	ScannedPolicies int
	// SkippedLocal 是本轮因本地护栏不满足而跳过的候选计数；选中候选后的剩余策略不做无意义遍历。
	SkippedLocal int
	// PolicyID 是本轮选中策略的主键；未选中为 0。
	PolicyID int64
	// PurchaseID 是本轮选中采购单主键；未选中为 0。
	PurchaseID int64
	// CookieID 是本轮选中账号标识；未选中为空串。
	CookieID string
	// ItemID 是本轮选中平台商品标识；未选中为空串。
	ItemID string
	// Status 是本轮结果状态，取值为 applied、rejected、uncertain 或 skipped。
	Status string
	// TargetPriceCents 是本轮计算并提交（或计划提交）的目标价（分）；未选中为 0。
	TargetPriceCents int64
	// BeforePriceCents 是审计确认的平台改前价（分）；不可信或未执行时为 0。
	BeforePriceCents int64
	// AfterPriceCents 是审计确认的平台生效价（分）；未确认生效时为 0。
	AfterPriceCents int64
	// Reason 是固定安全中文原因说明，不含凭证、平台原始报文或商品标题。
	Reason string
	// CircuitTripped 表示本轮是否触发（或确认已处于）账号熔断。
	CircuitTripped bool
	// Notified 表示通知适配器是否已受理通知提交（notifier 非 nil 且返回 nil）；不承诺外部渠道最终送达。
	Notified bool
}

// ManagedAppliedNotice 是托管改价确认生效后发送给使用者的通知载荷；金额单位为分。
type ManagedAppliedNotice struct {
	// UserID 是接收通知的使用者主键。
	UserID int64
	// PurchaseID 是关联采购单主键。
	PurchaseID int64
	// CookieID 是执行改价的账号标识。
	CookieID string
	// ItemID 是平台商品标识。
	ItemID string
	// BeforePriceCents 是平台确认改前价（分）。
	BeforePriceCents int64
	// AfterPriceCents 是平台确认生效价（分）。
	AfterPriceCents int64
	// AppliedAtUnix 是改价生效时间（Unix 秒）。
	AppliedAtUnix int64
}

// ManagedCircuitNotice 是托管账号首次熔断时发送的「需要人工处理」通知载荷。
type ManagedCircuitNotice struct {
	// UserID 是接收通知的使用者主键。
	UserID int64
	// CookieID 是被熔断的账号标识。
	CookieID string
	// Reason 是固定安全中文熔断原因。
	Reason string
	// TriggerPurchaseID 是触发熔断的采购单主键。
	TriggerPurchaseID int64
	// TrippedAtUnix 是熔断触发时间（Unix 秒），供通知幂等键去重。
	TrippedAtUnix int64
}

// CopyFacts 是换题建议读取的本地商品文案事实；SyncedContext 只取 item_ai_settings.synced_context，绝不读取 item_context。
type CopyFacts struct {
	// Title 是 item_info 当前商品标题。
	Title string
	// Description 是 item_info 当前商品描述。
	Description string
	// SyncedContext 是已同步到 AI 系统区的商品事实文本，不含人工私有笔记。
	SyncedContext string
}

// ManagedPolicyReader 是按用户与采购单读取策略联表视图的最小端口；无策略时返回 ErrManagedPolicyNotFound。
type ManagedPolicyReader interface {
	// GetManagedPolicyWithPurchase 读取指定用户某采购单的策略视图。
	// ctx 是查询上下文；userID 限定归属；purchaseID 是采购单主键。不存在时返回 ErrManagedPolicyNotFound。
	GetManagedPolicyWithPurchase(ctx context.Context, userID, purchaseID int64) (ManagedPolicyView, error)
}

// ManagedRepriceStore 是托管降价服务需要的持久化窄端口，由 adapter 仓储实现；全部方法只访问本地数据库与设置表。
type ManagedRepriceStore interface {
	ManagedPolicyReader
	// GetManagedSetting 读取用户级设置值；无记录返回空串与 nil 错误。ctx 是上下文；userID 限定归属；key 是设置键。
	GetManagedSetting(ctx context.Context, userID int64, key string) (string, error)
	// SetManagedSetting 写入用户级设置值。ctx 是上下文；userID 限定归属；key 是设置键；value 是设置值。
	SetManagedSetting(ctx context.Context, userID int64, key, value string) error
	// ListManagedPoliciesWithPurchase 联表列出策略视图；enabledOnly 过滤启用项，limit 收敛到 [1,200]，返回非 nil 切片（按 ID 升序）。
	ListManagedPoliciesWithPurchase(ctx context.Context, userID int64, enabledOnly bool, limit int) ([]ManagedPolicyView, error)
	// UpsertManagedPolicyRow 按 (user_id, purchase_id) 幂等写入策略并返回真实 ID 与保留的 CreatedAtUnix；nowUnix 为当前时间（Unix 秒）。
	UpsertManagedPolicyRow(ctx context.Context, policy ManagedPolicy, nowUnix int64) (ManagedPolicy, error)
	// SetManagedPolicyEnabled 单独更新某条策略的单品开关；ctx、userID、purchaseID、enabled、nowUnix 语义同字段名。
	SetManagedPolicyEnabled(ctx context.Context, userID, purchaseID int64, enabled bool, nowUnix int64) error
	// ListManagedCircuits 返回该用户全部熔断记录（按 cookie_id 升序，非 nil 切片）。
	ListManagedCircuits(ctx context.Context, userID int64) ([]ManagedCircuit, error)
	// GetManagedCircuit 读取指定账号的熔断记录；第二个返回值表示记录是否存在，无记录时返回 (零值, false, nil)。
	GetManagedCircuit(ctx context.Context, userID int64, cookieID string) (ManagedCircuit, bool, error)
	// TripManagedCircuit 写入或更新账号熔断为打开状态并返回落库后的记录；circuit 携带本次熔断事实。
	TripManagedCircuit(ctx context.Context, circuit ManagedCircuit) (ManagedCircuit, error)
	// ResetManagedCircuit 人工复位指定账号熔断（保留 reason 与 tripped_at）；无记录返回 ErrManagedCircuitNotFound。
	ResetManagedCircuit(ctx context.Context, userID int64, cookieID string, nowUnix int64) (ManagedCircuit, error)
	// CookieOwnedByUser 只查 cookies 存在性判断账号是否归属 userID，绝不读取或解密 Cookie 明文。
	CookieOwnedByUser(ctx context.Context, userID int64, cookieID string) (bool, error)
}

// StaleAdviceFactsReader 是调价参谋与托管预筛共享的本地事实只读端口，零平台请求。
type StaleAdviceFactsReader interface {
	// GetPurchase 按用户与主键读取采购单；不存在返回 ErrPurchaseNotFound。
	GetPurchase(ctx context.Context, userID, purchaseID int64) (Purchase, error)
	// FloorByListedItem 按上架账号与商品实时反查冻结底价；无有效底价返回 ErrNoFloor。
	FloorByListedItem(ctx context.Context, cookieID, itemID string) (int64, error)
	// GetReferencePriceAndLastContact 按三级回退计算本地参考价并读取该商品最近平台联系 Unix 秒。
	GetReferencePriceAndLastContact(ctx context.Context, userID int64, cookieID, itemID string, purchaseID int64, expectedPriceCents int64) (refPriceCents int64, lastContactAtUnix int64, err error)
	// ListAccountPolish 只读查询账号擦亮状态；账号不存在或不属该用户返回 ErrManagedCookieNotFound。
	ListAccountPolish(ctx context.Context, userID int64, cookieID string) (PolishStatus, error)
	// ListBuyerMessages 返回该商品最近 limit 条买家消息文本（role='user'，新到旧，非 nil 切片）。
	ListBuyerMessages(ctx context.Context, userID int64, cookieID, itemID string, limit int) ([]string, error)
	// GetCopyFacts 读取商品标题、描述与已同步上下文；账号不属该用户返回 ErrManagedCookieNotFound。
	GetCopyFacts(ctx context.Context, userID int64, cookieID, itemID string) (CopyFacts, error)
	// LatestInspection 返回最近一次验货记录；无记录返回 ErrInspectionNotFound，由应用层忽略按零值继续。
	LatestInspection(ctx context.Context, userID, purchaseID int64) (Inspection, error)
}

// ManagedRepriceNotifier 是托管改价结果与熔断事件的通知窄端口；实现方必须保证通知失败不阻断审计落库。
type ManagedRepriceNotifier interface {
	// NotifyManagedApplied 推送一次托管改价已生效告知；notice 携带非敏感价格与标识事实。
	NotifyManagedApplied(ctx context.Context, notice ManagedAppliedNotice) error
	// NotifyManagedCircuit 推送「需要人工处理」账号熔断告警；notice 携带固定安全中文原因。
	NotifyManagedCircuit(ctx context.Context, notice ManagedCircuitNotice) error
}

// StaleAdviceTextAI 是调价说明与换题文案的可选文本模型端口；返回文本必须由 Go 后置规则复核后才可采用。
type StaleAdviceTextAI interface {
	// GenerateStaleSummary 根据已脱敏阶梯与信号生成简短调价说明；input 绝不携带成本底价标签或买入价。
	GenerateStaleSummary(ctx context.Context, userID int64, input StaleSummaryPrompt) (string, error)
	// GenerateCopyAdvice 根据真实商品事实与买家提问生成标题与自由描述草稿；瑕疵区块由 Go 固定拼接。
	GenerateCopyAdvice(ctx context.Context, userID int64, input CopyPrompt) (CopyDraftText, error)
}
