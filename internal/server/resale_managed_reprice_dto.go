package server

import (
	"errors"
	"regexp"
	"strconv"
	"strings"

	resaleapp "xianyu-go/internal/application/resale"
)

// resaleManagedMaxPriceCents 是单品最低托管价允许的上限（分），即 100 万元。
// 与应用层行情统计的合理金额上限同口径：超过该值的「价格」几乎必然是输入错误，
// 放行会让托管护栏在异常金额上计算降幅，因此传输层在解析阶段直接拒绝。
const resaleManagedMaxPriceCents int64 = 100000000

// resaleManagedPricePattern 锁定最低托管价的合法文本形状：1 到 9 位整数元，可选最多两位小数。
// 刻意不接受负号、货币符号、科学计数法与千分位：这些形状要么语义为负要么引入浮点歧义，
// 只有纯字符串拆位转分才能保证金额换算零浮点误差。
var resaleManagedPricePattern = regexp.MustCompile(`^\d{1,9}(\.\d{1,2})?$`)

// resaleManagedRepriceSettingsRequest 是托管降价全局开关写入请求 DTO。
// 请求体只承载目标开关状态，归属用户一律取自认证会话，绝不接收 user_id 字段。
type resaleManagedRepriceSettingsRequest struct {
	// Enabled 用指针区分「字段缺失」与「显式 false」：缺失返回 400，显式 false 表示关闭托管。
	Enabled *bool `json:"enabled"`
}

// resaleManagedPolicyUpsertRequest 是单品白名单策略新增或更新请求 DTO。
// 同一用户同一采购单最多一条策略，幂等语义由应用层保证；未知字段由严格解码器拒绝。
type resaleManagedPolicyUpsertRequest struct {
	// PurchaseID 是目标采购单主键，必须为正整数且属于当前用户；非正数在传输层直接拦截。
	PurchaseID int64 `json:"purchase_id"`
	// MinPrice 是单品最低托管价的元字符串（最多两位小数），服务端解析为分后再交给应用层。
	MinPrice string `json:"min_price"`
	// MaxSingleDropBps 是单次最大降幅（万分比）；范围 [1,500] 由应用层校验并返回可展示的校验文案。
	MaxSingleDropBps int64 `json:"max_single_drop_bps"`
	// MinIntervalDays 是同一商品两次托管改价的最小间隔天数；范围 [1,30] 由应用层校验。
	MinIntervalDays int64 `json:"min_interval_days"`
	// Enabled 用指针区分缺失与显式 false：缺失返回 400，显式 false 表示暂停该单品托管。
	Enabled *bool `json:"enabled"`
}

// resaleManagedCircuitResetRequest 是账号托管熔断人工复位请求 DTO。
// 熔断复位会恢复该账号的自动改价资格，属于人工意图操作，必须显式二次确认。
type resaleManagedCircuitResetRequest struct {
	// Confirm 用指针承接人工二次确认：必须非 nil 且为 true，缺失或 false 一律 400 且零写入。
	Confirm *bool `json:"confirm"`
}

// resaleManagedRunRequest 是三个无业务参数 POST（托管单轮、调价参谋、换题建议）共用的空对象守卫 DTO。
// 它不声明任何字段：配合 DisallowUnknownFields，空 body 与 {} 之外的任何字段都会被拒绝，
// 防止调用方误以为可以夹带 user_id、purchase_id 等业务参数影响执行目标。
type resaleManagedRunRequest struct{}

// resaleManagedCircuitResponse 是账号级托管熔断记录的响应 DTO。
// 只暴露账号标识与熔断状态事实，不含记录主键与归属用户等内部字段，也不含任何凭证。
type resaleManagedCircuitResponse struct {
	// CookieID 是熔断所属的平台账号标识（非凭证本身）。
	CookieID string `json:"cookie_id"`
	// CircuitOpen 为 true 表示该账号托管处于熔断状态，禁止自动改价。
	CircuitOpen bool `json:"circuit_open"`
	// Reason 是最近一次熔断或复位的固定安全中文原因摘要。
	Reason string `json:"reason"`
	// TriggerPurchaseID 是触发熔断的采购单主键；非采购单触发时为 0。
	TriggerPurchaseID int64 `json:"trigger_purchase_id"`
	// TrippedAt 是最近一次熔断时间（Unix 秒）；未熔断为 0，人工复位后保留用于审计。
	TrippedAt int64 `json:"tripped_at"`
	// ResetAt 是最近一次人工复位时间（Unix 秒）；未复位过为 0。
	ResetAt int64 `json:"reset_at"`
	// UpdatedAt 是熔断记录最近更新时间（Unix 秒）。
	UpdatedAt int64 `json:"updated_at"`
}

// resaleManagedRepriceSettingsResponse 是托管全局开关与账号熔断列表的聚合响应 DTO。
type resaleManagedRepriceSettingsResponse struct {
	// Enabled 是当前用户白名单托管降价全局开关；默认 false，关闭时单轮托管不发起任何改价。
	Enabled bool `json:"enabled"`
	// Circuits 是当前用户各账号的持久熔断状态列表（含已复位历史行），恒为非 nil 数组。
	Circuits []resaleManagedCircuitResponse `json:"circuits"`
}

// resaleManagedPolicyResponse 是单品白名单策略连同采购单事实的响应 DTO；金额一律为元字符串。
// 账号与商品标识取策略快照，标题与底价取采购单当前事实，供面板识别与核对漂移。
type resaleManagedPolicyResponse struct {
	// ID 是托管白名单策略主键。
	ID int64 `json:"id"`
	// PurchaseID 是关联采购单主键。
	PurchaseID int64 `json:"purchase_id"`
	// CookieID 是策略快照记录的商品所属平台账号标识。
	CookieID string `json:"cookie_id"`
	// ItemID 是策略快照记录的平台在售商品标识。
	ItemID string `json:"item_id"`
	// Title 是采购单商品标题，仅供所属用户面板识别。
	Title string `json:"title"`
	// MinPrice 是单品设定的最低托管价（元字符串，两位小数）。
	MinPrice string `json:"min_price"`
	// CurrentPrice 是三级回退参考价（元字符串）；无参考价时为 "0.00"。
	CurrentPrice string `json:"current_price"`
	// FloorPrice 是采购单当前冻结成本底价（元字符串）。
	FloorPrice string `json:"floor_price"`
	// EffectiveFloor 是有效底价 max(冻结成本底价, 单品最低托管价)（元字符串）。
	EffectiveFloor string `json:"effective_floor"`
	// MaxSingleDropBps 是单次最大降幅（万分比，范围 1–500）。
	MaxSingleDropBps int64 `json:"max_single_drop_bps"`
	// MinIntervalDays 是同一商品两次托管改价的最小间隔天数。
	MinIntervalDays int64 `json:"min_interval_days"`
	// Enabled 表示该单品是否已加入托管白名单并启用。
	Enabled bool `json:"enabled"`
	// CircuitOpen 表示该商品所属账号当前是否处于托管熔断状态。
	CircuitOpen bool `json:"circuit_open"`
	// PolishEnabled 表示所属账号是否已开启自动擦亮（只读展示，本功能不触发擦亮）。
	PolishEnabled bool `json:"polish_enabled"`
	// LastPolishAt 是最近擦亮时间（Unix 秒）；从未擦亮为 0。
	LastPolishAt int64 `json:"last_polish_at"`
	// LastPolishDate 是最近擦亮日期文本（YYYY-MM-DD）；无记录为空串。
	LastPolishDate string `json:"last_polish_date"`
	// CreatedAt 是策略首次创建时间（Unix 秒），更新时保留原值。
	CreatedAt int64 `json:"created_at"`
	// UpdatedAt 是策略最近更新时间（Unix 秒）。
	UpdatedAt int64 `json:"updated_at"`
}

// resaleManagedRunResponse 是单轮托管检查结果的响应 DTO；金额一律为元字符串。
// 单轮最多一件商品进入平台改价链路，未选中候选时标识与金额字段输出零值。
type resaleManagedRunResponse struct {
	// StartedAt 是本轮托管检查开始时间（Unix 秒）。
	StartedAt int64 `json:"started_at"`
	// FinishedAt 是本轮托管检查结束时间（Unix 秒）。
	FinishedAt int64 `json:"finished_at"`
	// Attempted 表示本轮是否真正进入平台改价链路；未选中或预筛跳过均为 false。
	Attempted bool `json:"attempted"`
	// ScannedPolicies 是本轮预筛检查过的启用白名单策略数量。
	ScannedPolicies int `json:"scanned_policies"`
	// SkippedLocal 是本轮因本地闸门跳过的启用策略数量。
	SkippedLocal int `json:"skipped_local"`
	// PolicyID 是本轮处理或最后尝试的策略主键；未选中为 0。
	PolicyID int64 `json:"policy_id"`
	// PurchaseID 是本轮处理或最后尝试的采购单主键；未选中为 0。
	PurchaseID int64 `json:"purchase_id"`
	// CookieID 是本轮处理商品的账号标识；未选中为空串。
	CookieID string `json:"cookie_id"`
	// ItemID 是本轮处理商品的平台标识；未选中为空串。
	ItemID string `json:"item_id"`
	// Status 是本轮结果状态：applied、rejected、uncertain 或 skipped，原样透传应用层编码。
	Status string `json:"status"`
	// TargetPrice 是本轮计算或计划执行的目标价（元字符串）；未计算为 "0.00"。
	TargetPrice string `json:"target_price"`
	// BeforePrice 是平台确认改价前售价（元字符串）；未确认或不确定为 "0.00"。
	BeforePrice string `json:"before_price"`
	// AfterPrice 是平台确认改价后售价（元字符串）；未确认或未生效为 "0.00"。
	AfterPrice string `json:"after_price"`
	// Reason 是本轮固定安全中文原因摘要，不含凭证或上游原始错误文本。
	Reason string `json:"reason"`
	// CircuitTripped 表示本轮是否触发了账号托管熔断（含进程内兜底熔断）。
	CircuitTripped bool `json:"circuit_tripped"`
	// Notified 表示本轮是否已向通知端口提交发送请求；不承诺外部渠道最终送达。
	Notified bool `json:"notified"`
}

// resaleStaleLadderRungResponse 是分段常数调价阶梯一档的响应 DTO。
type resaleStaleLadderRungResponse struct {
	// Level 是阶梯档位序号（1 起）。
	Level int `json:"level"`
	// AfterDays 是相对当前压货天数建议再等待的天数门槛（3、7、14）。
	AfterDays int `json:"after_days"`
	// TargetPrice 是本档建议目标价（元字符串），绝不低于有效底价。
	TargetPrice string `json:"target_price"`
	// DiscountBps 是相对参考价的目标累计降幅（万分比），非托管单次执行降幅。
	DiscountBps int64 `json:"discount_bps"`
	// FloorHit 表示本档是否已触底有效底价（触底即被底价钳位）。
	FloorHit bool `json:"floor_hit"`
}

// resaleStaleAdviceResponse 是滞销阶梯调价参谋的完整响应 DTO；金额一律为元字符串。
// 本端点零改价、零 MTOP，只输出建议与只读擦亮状态，供使用者人工决策。
type resaleStaleAdviceResponse struct {
	// PurchaseID 是采购单主键。
	PurchaseID int64 `json:"purchase_id"`
	// ReferencePrice 是本地参考价（元字符串）。
	ReferencePrice string `json:"reference_price"`
	// FloorPrice 是实时反查的冻结成本底价（元字符串）。
	FloorPrice string `json:"floor_price"`
	// EffectiveFloor 是有效底价 max(冻结成本底价, 单品最低托管价)（元字符串）。
	EffectiveFloor string `json:"effective_floor"`
	// AnchorPrice 是经买家出价软校准后的起算锚点价（元字符串）。
	AnchorPrice string `json:"anchor_price"`
	// SampleCount 是去噪后参与阶梯计算的有效行情样本数。
	SampleCount int `json:"sample_count"`
	// BuyerMaxOffer 是从本地买家真实消息提取的最高明确出价（元字符串）；未识别为 "0.00"。
	BuyerMaxOffer string `json:"buyer_max_offer"`
	// PressureDays 是当前已压货天数。
	PressureDays int `json:"pressure_days"`
	// Mode 是阶梯模式：robust_ladder 或 fallback_ladder，原样透传应用层编码。
	Mode string `json:"mode"`
	// CanReprice 表示当前参考价是否仍高于有效底价且存在可执行降价空间。
	CanReprice bool `json:"can_reprice"`
	// Rungs 是三档分段常数降价阶梯，恒为非 nil 数组；无降价空间时为空数组。
	Rungs []resaleStaleLadderRungResponse `json:"rungs"`
	// PolishEnabled 表示所属账号是否开启自动擦亮（只读展示，本页不触发擦亮）。
	PolishEnabled bool `json:"polish_enabled"`
	// LastPolishAt 是最近擦亮时间（Unix 秒）；从未擦亮为 0。
	LastPolishAt int64 `json:"last_polish_at"`
	// LastPolishDate 是最近擦亮日期文本；无记录为空串。
	LastPolishDate string `json:"last_polish_date"`
	// Summary 是可直接展示的调价建议说明，不含成本底价标签或凭证。
	Summary string `json:"summary"`
	// TextSource 是建议说明文本来源：ai 或 rule，原样透传应用层编码。
	TextSource string `json:"text_source"`
	// AINote 是 AI 降级或边界说明（固定中文类别，不含密钥或上游原始错误文本）；无特殊说明为空串。
	AINote string `json:"ai_note"`
}

// resaleCopyAdviceResponse 是换题文案建议的响应 DTO。
// 写回能力本批恒关闭：建议只能复制后人工到闲鱼修改，响应不携带任何可直接写回的入口字段。
type resaleCopyAdviceResponse struct {
	// PurchaseID 是采购单主键。
	PurchaseID int64 `json:"purchase_id"`
	// Title 是建议标题，供人工复制使用。
	Title string `json:"title"`
	// Description 是建议描述正文，逐字保留原瑕疵说明，供人工复制使用。
	Description string `json:"description"`
	// OriginalTitle 是商品当前上架原标题。
	OriginalTitle string `json:"original_title"`
	// OriginalFlaw 是必须原样保留的瑕疵事实文本；无验货瑕疵时为空串。
	OriginalFlaw string `json:"original_flaw"`
	// FlawPreserved 表示建议描述是否完整保留了原瑕疵说明（恒应为 true）。
	FlawPreserved bool `json:"flaw_preserved"`
	// TextSource 是整卡文本来源：ai 标题与描述均通过校验，rule 本地规则回退。
	TextSource string `json:"text_source"`
	// AINote 是 AI 降级说明（固定中文类别，不含密钥或原始报错）；无降级为空串。
	AINote string `json:"ai_note"`
	// WritebackAvailable 表示平台标题/描述写回是否开放；本批恒为 false（接口未实测）。
	WritebackAvailable bool `json:"writeback_available"`
	// BuyerTopicCount 是汇总进入提示词的买家高频提问主题条数。
	BuyerTopicCount int `json:"buyer_topic_count"`
}

// toResaleManagedCircuitResponse 把应用层熔断记录转换为响应 DTO。
// circuit 是应用层熔断记录；返回值只暴露账号标识与状态事实，记录主键与归属用户不外泄。
func toResaleManagedCircuitResponse(circuit resaleapp.ManagedCircuit) resaleManagedCircuitResponse {
	return resaleManagedCircuitResponse{
		CookieID:          circuit.CookieID,
		CircuitOpen:       circuit.CircuitOpen,
		Reason:            circuit.Reason,
		TriggerPurchaseID: circuit.TriggerPurchaseID,
		TrippedAt:         circuit.TrippedAtUnix,
		ResetAt:           circuit.ResetAtUnix,
		UpdatedAt:         circuit.UpdatedAtUnix,
	}
}

// toResaleManagedRepriceSettingsResponse 把应用层托管设置聚合转换为响应 DTO。
// settings 是全局开关与熔断列表；返回值的 circuits 恒为非 nil 切片，空结果序列化为 [] 而不是 null。
func toResaleManagedRepriceSettingsResponse(settings resaleapp.ManagedSettings) resaleManagedRepriceSettingsResponse {
	// circuits 预分配与入参等长的切片，保证无熔断记录时仍是非 nil 空数组。
	circuits := make([]resaleManagedCircuitResponse, 0, len(settings.Circuits))
	// circuit 是当前待转换的账号熔断记录。
	for _, circuit := range settings.Circuits {
		circuits = append(circuits, toResaleManagedCircuitResponse(circuit))
	}
	return resaleManagedRepriceSettingsResponse{Enabled: settings.Enabled, Circuits: circuits}
}

// toResaleManagedPolicyResponse 把应用层策略联表视图转换为响应 DTO。
// view 是策略连同采购单事实的读模型；金额一律经 resaleapp.FormatCents 由分换算为元字符串，
// 账号与商品标识取策略快照（Policy），标题与底价取采购单当前事实，供面板核对身份漂移。
func toResaleManagedPolicyResponse(view resaleapp.ManagedPolicyView) resaleManagedPolicyResponse {
	return resaleManagedPolicyResponse{
		ID:               view.Policy.ID,
		PurchaseID:       view.Policy.PurchaseID,
		CookieID:         view.Policy.CookieID,
		ItemID:           view.Policy.ItemID,
		Title:            view.Title,
		MinPrice:         resaleapp.FormatCents(view.Policy.MinPriceCents),
		CurrentPrice:     resaleapp.FormatCents(view.ReferencePriceCents),
		FloorPrice:       resaleapp.FormatCents(view.FloorPriceCents),
		EffectiveFloor:   resaleapp.FormatCents(view.EffectiveFloorCents),
		MaxSingleDropBps: view.Policy.MaxSingleDropBps,
		MinIntervalDays:  view.Policy.MinIntervalDays,
		Enabled:          view.Policy.Enabled,
		CircuitOpen:      view.CircuitOpen,
		PolishEnabled:    view.PolishEnabled,
		LastPolishAt:     view.LastPolishAt,
		LastPolishDate:   view.LastPolishDate,
		CreatedAt:        view.Policy.CreatedAtUnix,
		UpdatedAt:        view.Policy.UpdatedAtUnix,
	}
}

// toResaleManagedPolicyResponses 把应用层策略视图切片转换为响应 DTO 切片。
// views 是应用层策略视图；返回值是与入参等长的非 nil 切片，空结果序列化为 [] 而不是 null。
func toResaleManagedPolicyResponses(views []resaleapp.ManagedPolicyView) []resaleManagedPolicyResponse {
	// items 预分配与入参等长的切片，保证空结果仍是非 nil 空数组。
	items := make([]resaleManagedPolicyResponse, 0, len(views))
	// view 是当前待转换的策略联表视图。
	for _, view := range views {
		items = append(items, toResaleManagedPolicyResponse(view))
	}
	return items
}

// toResaleManagedRunResponse 把应用层单轮托管结果转换为响应 DTO。
// result 是单轮检查结果；三个金额字段经 resaleapp.FormatCents 换算为元字符串，
// status 与 reason 原样透传应用层的固定安全编码与中文摘要。
func toResaleManagedRunResponse(result resaleapp.ManagedRunResult) resaleManagedRunResponse {
	return resaleManagedRunResponse{
		StartedAt:       result.StartedAt,
		FinishedAt:      result.FinishedAt,
		Attempted:       result.Attempted,
		ScannedPolicies: result.ScannedPolicies,
		SkippedLocal:    result.SkippedLocal,
		PolicyID:        result.PolicyID,
		PurchaseID:      result.PurchaseID,
		CookieID:        result.CookieID,
		ItemID:          result.ItemID,
		Status:          result.Status,
		TargetPrice:     resaleapp.FormatCents(result.TargetPriceCents),
		BeforePrice:     resaleapp.FormatCents(result.BeforePriceCents),
		AfterPrice:      resaleapp.FormatCents(result.AfterPriceCents),
		Reason:          result.Reason,
		CircuitTripped:  result.CircuitTripped,
		Notified:        result.Notified,
	}
}

// toResaleStaleAdviceResponse 把应用层滞销调价参谋结果转换为响应 DTO。
// result 是完整参谋结果；金额一律经 resaleapp.FormatCents 换算为元字符串，
// mode 与 text_source 原样透传，rungs 恒为非 nil 切片（无降价空间时为空数组）。
func toResaleStaleAdviceResponse(result resaleapp.StaleAdviceResult) resaleStaleAdviceResponse {
	// rungs 预分配与入参等长的切片，保证无阶梯时序列化为 [] 而不是 null。
	rungs := make([]resaleStaleLadderRungResponse, 0, len(result.Rungs))
	// rung 是当前待转换的阶梯档位。
	for _, rung := range result.Rungs {
		rungs = append(rungs, resaleStaleLadderRungResponse{
			Level:       rung.Level,
			AfterDays:   rung.AfterDays,
			TargetPrice: resaleapp.FormatCents(rung.TargetPriceCents),
			DiscountBps: rung.DiscountBps,
			FloorHit:    rung.FloorHit,
		})
	}
	return resaleStaleAdviceResponse{
		PurchaseID:     result.PurchaseID,
		ReferencePrice: resaleapp.FormatCents(result.ReferencePriceCents),
		FloorPrice:     resaleapp.FormatCents(result.FloorPriceCents),
		EffectiveFloor: resaleapp.FormatCents(result.EffectiveFloorCents),
		AnchorPrice:    resaleapp.FormatCents(result.AnchorPriceCents),
		SampleCount:    result.SampleCount,
		BuyerMaxOffer:  resaleapp.FormatCents(result.BuyerMaxOfferCents),
		PressureDays:   result.PressureDays,
		Mode:           result.Mode,
		CanReprice:     result.CanReprice,
		Rungs:          rungs,
		PolishEnabled:  result.PolishEnabled,
		LastPolishAt:   result.LastPolishAt,
		LastPolishDate: result.LastPolishDate,
		Summary:        result.Summary,
		TextSource:     result.TextSource,
		AINote:         result.AINote,
	}
}

// toResaleCopyAdviceResponse 把应用层换题建议结果转换为响应 DTO。
// result 是换题建议结果；文本字段原样透传（瑕疵保留与违禁词校验已在应用层完成），
// writeback_available 原样输出应用层的恒 false 事实，传输层不提供任何写回入口。
func toResaleCopyAdviceResponse(result resaleapp.CopyAdviceResult) resaleCopyAdviceResponse {
	return resaleCopyAdviceResponse{
		PurchaseID:         result.PurchaseID,
		Title:              result.Title,
		Description:        result.Description,
		OriginalTitle:      result.OriginalTitle,
		OriginalFlaw:       result.OriginalFlaw,
		FlawPreserved:      result.FlawPreserved,
		TextSource:         result.TextSource,
		AINote:             result.AINote,
		WritebackAvailable: result.WritebackAvailable,
		BuyerTopicCount:    result.BuyerTopicCount,
	}
}

// parseResaleManagedPriceCents 把最低托管价的元字符串严格解析为分。
// raw 是调用方提交的金额文本；返回值是解析后的金额（单位：分）与解析失败原因。
// 规则：TrimSpace 后必须匹配 1..9 位整数元加可选最多两位小数，纯字符串拆位转分（零浮点），
// 结果必须大于 0 且不超过 resaleManagedMaxPriceCents；任何不满足都返回错误且金额为 0，
// 由 handler 统一映射为 400 固定文案，绝不回显调用方原始输入。
func parseResaleManagedPriceCents(raw string) (int64, error) {
	// trimmed 是去除首尾空白后的金额文本，正则校验与拆位换算都基于它执行。
	trimmed := strings.TrimSpace(raw)
	if !resaleManagedPricePattern.MatchString(trimmed) {
		return 0, errors.New("最低托管价格式无效")
	}
	// yuanText、fenText 分别是整数元部分与小数分部分文本；无小数点时分部分为空串。
	yuanText, fenText := trimmed, ""
	// dotIndex 是小数点位置；非负时把金额文本拆成元与分两段。
	if dotIndex := strings.IndexByte(trimmed, '.'); dotIndex >= 0 {
		yuanText, fenText = trimmed[:dotIndex], trimmed[dotIndex+1:]
	}
	// 小数部分不足两位时右侧补 0，保证「120.5」与「120.50」都换算为 12050 分。
	for len(fenText) < 2 {
		fenText += "0"
	}
	// yuan、yuanErr 保存整数元部分与解析失败原因；正则已限定最多 9 位数字，不会溢出 int64。
	yuan, yuanErr := strconv.ParseInt(yuanText, 10, 64)
	if yuanErr != nil {
		return 0, errors.New("最低托管价格式无效")
	}
	// fen、fenErr 保存补齐两位后的小数分部分与解析失败原因；取值范围 0..99。
	fen, fenErr := strconv.ParseInt(fenText, 10, 64)
	if fenErr != nil {
		return 0, errors.New("最低托管价格式无效")
	}
	// cents 是最终金额（分）：整数元乘 100 加小数分部分，全程整数运算无浮点误差。
	cents := yuan*100 + fen
	if cents <= 0 || cents > resaleManagedMaxPriceCents {
		return 0, errors.New("最低托管价必须大于 0 且不超过 100 万元")
	}
	return cents, nil
}
