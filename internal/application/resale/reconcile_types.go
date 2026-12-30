package resale

import "errors"

// 对账待办类别、状态与单批处理上限常量；状态合法性在应用层校验，数据库不加 CHECK 约束以保持三方言一致。
const (
	// ReconcileCaseTypeAutoSale 表示「唯一匹配自动成交需人工核对」待办类别。
	ReconcileCaseTypeAutoSale = "auto_sale_review"
	// ReconcileCaseTypeReturn 表示「订单进入退款/关闭流程需核对退货」待办类别。
	ReconcileCaseTypeReturn = "return_reconcile"
	// ReconcileCaseStatusPending 表示待人工核对的未结案状态。
	ReconcileCaseStatusPending = "pending"
	// ReconcileCaseStatusResolved 表示人工确认已处理完成的终态。
	ReconcileCaseStatusResolved = "resolved"
	// ReconcileCaseStatusDismissed 表示人工确认无需处理的终态。
	ReconcileCaseStatusDismissed = "dismissed"
	// MaxReconcileOrdersPerBatch 是单次订单状态提交后回调允许处理的去重订单数硬上限。
	MaxReconcileOrdersPerBatch = 200
)

// reconcileSettingsKey 是用户级自动成交对账开关在 user_settings 中的键名；值严格等于 "true" 才开启。
const reconcileSettingsKey = "resale_auto_reconcile_enabled"

// ErrReconcileCaseNotFound 表示对账待办不存在或不属于当前用户；HTTP 层映射为 404。
var ErrReconcileCaseNotFound = errors.New("对账待办不存在")

// OrderStatusObservation 描述一次已提交订单状态变化在应用层消费的最小事实；状态值已由数据库层归一。
type OrderStatusObservation struct {
	// OrderID 是本地订单标识。
	OrderID string
	// FromStatus 是本次事务提交前归一后的订单状态；同批合并取第一条非空值。
	FromStatus string
	// ToStatus 是本次事务提交后归一后的订单状态；同批合并取最后一条值。
	ToStatus string
}

// ReconcileCase 是一条持久化的人工对账待办；金额单位为分，不保存任何凭证。
type ReconcileCase struct {
	// ID 是待办主键，新建前为 0。
	ID int64
	// UserID 是待办所属用户主键；所有查询与更新均按该字段隔离。
	UserID int64
	// CaseType 是待办类别：auto_sale_review 或 return_reconcile。
	CaseType string
	// OrderID 是关联订单标识。
	OrderID string
	// CookieID 是订单所属账号标识（非凭证）。
	CookieID string
	// ItemID 是订单商品标识。
	ItemID string
	// PurchaseID 是关联采购单主键；无法唯一匹配或未知时为 0 或首条线索主键。
	PurchaseID int64
	// SaleID 是关联销售单主键；退款退货待办必填，自动成交待办通常为 0。
	SaleID int64
	// OrderStatus 是触发待办时的归一订单状态。
	OrderStatus string
	// AmountCents 是订单或销售单成交金额，单位为分。
	AmountCents int64
	// Reason 是中文原因摘要，不超过 255 个字符，不含凭证。
	Reason string
	// Status 是待办状态：pending / resolved / dismissed。
	Status string
	// ActiveKey 是未结案去重键（"<user_id>:<case_type>:<order_id>"），结案后为空串（DB 存 NULL）；绝不进 HTTP DTO。
	ActiveKey string
	// CreatedAtUnix 是待办创建时间（Unix 秒）。
	CreatedAtUnix int64
	// UpdatedAtUnix 是待办最近更新时间（Unix 秒）。
	UpdatedAtUnix int64
}

// ReconcileNotification 是首次创建待办时请求发送的人工核对提醒；不含任何凭证。
type ReconcileNotification struct {
	// CookieID 是关联账号标识，供通知渠道定位归属账号。
	CookieID string
	// OrderID 是关联订单标识。
	OrderID string
	// ItemID 是关联商品标识。
	ItemID string
	// Action 是固定中文动作提示（「核对自动成交结果」或「核对退款退货」）。
	Action string
	// Reason 是中文原因摘要。
	Reason string
	// IdempotencyKey 是通知幂等键（"resale-reconcile-case-<id>"），防止重复推送。
	IdempotencyKey string
}

// DraftPriceBaseline 是草稿原始发布价基线（单位：分），用于判断草稿是否仍存在及原始价格。
type DraftPriceBaseline struct {
	// DraftID 是上架草稿主键。
	DraftID int64
	// PriceCents 是草稿当前记录的原发布价，单位为分。
	PriceCents int64
}

// DraftRepriceOutcomeRow 是一条已产生平台侧结果的改价记录摘要（只含 applied / uncertain）。
type DraftRepriceOutcomeRow struct {
	// DraftID 是关联草稿主键（恒为正）。
	DraftID int64
	// Status 是改价结果状态：applied（确认生效）或 uncertain（结果不确定）。
	Status string
	// AfterPriceCents 是改价后价格，单位为分；applied 为确认生效价，uncertain 可能为未确认回读价或 0。
	AfterPriceCents int64
}

// DraftPricingSummary 是单条草稿的当前平台生效价与改价次数汇总；金额单位为分。
type DraftPricingSummary struct {
	// DraftID 是上架草稿主键。
	DraftID int64
	// OriginalPriceCents 是草稿原发布价，单位为分。
	OriginalPriceCents int64
	// EffectivePriceCents 是最新一条 applied 且 after_price_cents>0 的生效价，无则回落 OriginalPriceCents。
	EffectivePriceCents int64
	// RepriceCount 是已确认生效（applied）的改价次数。
	RepriceCount int
	// UncertainCount 是结果不确定（uncertain）的改价次数。
	UncertainCount int
}
