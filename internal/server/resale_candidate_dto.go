package server

import (
	resaleapp "xianyu-go/internal/application/resale"
)

// resaleParsedCandidateResponse 是 AI 从整段粘贴文本中拆出的结构化字段响应 DTO。
// 本 DTO 不含任何真伪或真实成色结论：condition 与 accessories 只是卖家原文摘录，置信度低的字段必须人工核对。
type resaleParsedCandidateResponse struct {
	// Category 是类目文本，来自模型对原文的归类，不保证与平台类目一致。
	Category string `json:"category"`
	// Brand 是品牌文本；原文未提及时为空串。
	Brand string `json:"brand"`
	// Model 是型号文本；原文未提及时为空串。
	Model string `json:"model"`
	// Condition 是成色原文摘录，只保留卖家措辞。
	Condition string `json:"condition"`
	// Accessories 是配件清单原文摘录。
	Accessories string `json:"accessories"`
	// FreeShipping 表示卖家是否标注包邮；无法识别时为 false，必须人工核对。
	FreeShipping bool `json:"free_shipping"`
	// AskPrice 是卖家要价，单位为元；"0.00" 表示无法识别，不代表免费。
	AskPrice string `json:"ask_price"`
	// AskShipping 是卖家收取的运费，单位为元；包邮或无法识别时为 "0.00"。
	AskShipping string `json:"ask_shipping"`
	// SourceItemID 是文本中出现的商品 ID；无法识别时为空串。
	SourceItemID string `json:"source_item_id"`
	// SourceURL 是文本中出现的商品链接，仅作人工核对依据。
	SourceURL string `json:"source_url"`
	// Confidence 是字段名到置信度的映射，取值 high / medium / low；尚未解析时为空对象。
	Confidence map[string]string `json:"confidence"`
	// Notes 是待人工核对提示，例如解析降级原因、图文一致性、字段缺失；尚未解析时为空数组。
	Notes []string `json:"notes"`
}

// resaleRiskFlagResponse 是单条卖家原文红旗信号的响应 DTO。
// 红旗是「请人工复核」的提醒，不是真伪结论也不是验货替代品；excerpt 恒为 raw_text 的连续子串，
// 列表页可用它反查原文做一致性核对。
type resaleRiskFlagResponse struct {
	// RuleID 是命中规则的稳定标识，前端可据此做稳定文案与去重。
	RuleID string `json:"rule_id"`
	// Name 是红旗类别的中文名称，例如「高运费陷阱」。
	Name string `json:"name"`
	// Excerpt 是命中的原文摘录（不超过 120 字符），原样来自 raw_text，不改写、不由模型生成。
	Excerpt string `json:"excerpt"`
}

// resaleCandidateResponse 是选品池中的一条候选记录响应 DTO。
// raw_text 是候选的唯一事实来源；解析结果只是辅助，解析降级时字段保持零值并在 notes 里标注。
type resaleCandidateResponse struct {
	// ID 是候选主键。
	ID int64 `json:"id"`
	// RawText 是使用者粘贴的整段原文（卖家标题、描述、聊天记录、截图文字），是候选的唯一事实来源。
	RawText string `json:"raw_text"`
	// Parsed 是 AI 解析结果；解析降级时只保留提示。
	Parsed resaleParsedCandidateResponse `json:"parsed"`
	// Decision 是最新筛选结论，取值 buy / watch / pass；未筛选时为空串。
	Decision string `json:"decision"`
	// ResaleFloorCents 是使用者人工录入的回收底价，单位为分；0 表示未录入，不等于零元。
	ResaleFloorCents int64 `json:"resale_floor_cents"`
	// ResaleFloorSource 是回收底价的来源说明；空串表示未录入。
	ResaleFloorSource string `json:"resale_floor_source"`
	// RiskFlags 是卖家原文命中的红旗信号；无红旗时恒为空数组。
	RiskFlags []resaleRiskFlagResponse `json:"risk_flags"`
	// DuplicateOf 是与本候选构成重复的既有候选主键；只录入响应会填充，列表与单条响应恒为空数组。
	// 重复提示不是持久化字段：不落库、不阻断录入，仅强提醒使用者。
	DuplicateOf []int64 `json:"duplicate_of"`
	// CreatedAt 是记录创建时间（Unix 秒）。
	CreatedAt int64 `json:"created_at"`
	// UpdatedAt 是最近更新时间（Unix 秒）。
	UpdatedAt int64 `json:"updated_at"`
}

// resaleCandidateCreateRequest 是录入候选的请求 DTO。
// 只接收整段原文与实拍图主键：结构化字段一律由服务端解析产出，调用方不得直接指定，避免与原文不一致。
type resaleCandidateCreateRequest struct {
	// RawText 是使用者粘贴的整段原文；附图时允许为空，纯文本录入时去除首尾空白后不能为空。
	RawText string `json:"raw_text"`
	// ImageIDs 是参与多模态解析的实拍图图片库主键集合；省略或空数组表示纯文本录入。
	// 图片不存在或不属于当前用户时整个请求落 404 且不写入任何数据。
	ImageIDs []int64 `json:"image_ids"`
}

// resaleCandidateDecisionRequest 是记录筛选结论的请求 DTO。
// 结论取值由应用层校验，非法值返回 400 且不触碰持久化。
type resaleCandidateDecisionRequest struct {
	// Decision 是筛选结论，取值 buy / watch / pass；空串表示清空结论。
	Decision string `json:"decision"`
}

// resaleFloorRequest 是记录回收底价的请求 DTO。
// 金额以分为单位的整数提交，避免浮点解析带来的舍入歧义；非负与长度上限由应用层校验。
type resaleFloorRequest struct {
	// FloorCents 是人工录入的回收底价，单位为分；0 表示清空底价。
	FloorCents int64 `json:"floor_cents"`
	// Source 是底价来源说明（线下询价、经验值等）；可留空，超长时由应用层截断。
	Source string `json:"source"`
}

// resaleScreeningLayerResponse 是四层筛选中单层留痕的响应 DTO。
type resaleScreeningLayerResponse struct {
	// Layer 是层名：hard_filter / expected_price / max_bid / liquidity。
	Layer string `json:"layer"`
	// Passed 表示该层是否通过。
	Passed bool `json:"passed"`
	// Reason 是可直接展示的中文判定理由。
	Reason string `json:"reason"`
	// Value 是该层算出的关键金额，单位为元；"0.00" 表示该层未产出，负值表示按预期售价连零元买入都无法覆盖成本。
	Value string `json:"value"`
}

// resaleScreeningResultResponse 是单条候选四层筛选的完整结论响应 DTO。
// 结论已写回候选；未校准（calibrated=false）时前端必须显式标记，不得把预期售价当作可信价格。
type resaleScreeningResultResponse struct {
	// Decision 是最终建议，取值 buy / watch / pass。
	Decision string `json:"decision"`
	// Layers 是四层留痕，顺序固定为硬过滤、预期售价、最高可出价、流动性。
	Layers []resaleScreeningLayerResponse `json:"layers"`
	// ExpectedPrice 是估出的预期售价，单位为元；未校准时为 "0.00"。
	ExpectedPrice string `json:"expected_price"`
	// Calibrated 表示预期售价是否有行情校准；false 时前端必须标记未校准。
	Calibrated bool `json:"calibrated"`
	// MaxBid 是最高可出价，单位为元；无法覆盖成本时为 "0.00"。
	MaxBid string `json:"max_bid"`
	// EstimatedProfit 是按最高可出价或卖家要价买入时的预估毛利，单位为元，可为负。
	EstimatedProfit string `json:"estimated_profit"`
	// ProfitPerDay 是毛利 ÷ 压货天数，单位为元/天；压货天数未知时为 "0.00"。
	ProfitPerDay string `json:"profit_per_day"`
	// PressureDays 是预估压货天数；未知时为 0。
	PressureDays int `json:"pressure_days"`
	// Warnings 是可直接展示的中文警示（未校准、无历史成交、成色存疑等）；无警示时为空数组。
	Warnings []string `json:"warnings"`
}

// resaleCandidateScreenBatchRequest 是批量筛选候选的请求 DTO。
// 候选主键由调用方显式给出：服务端不猜「全部候选」，否则一次请求就能扫完整个选品池，
// 与应用层单批硬上限的意图相悖。
type resaleCandidateScreenBatchRequest struct {
	// CandidateIDs 是待筛选的候选主键列表；省略或空数组表示不筛选任何候选，合法且返回空数组。
	CandidateIDs []int64 `json:"candidate_ids"`
}

// resaleCandidateScreeningEntryResponse 把一条筛选结论与它所属的候选主键绑定后返回。
// 批量结果已按日均毛利重排，主键是调用方把结论对应回具体候选的唯一依据。
type resaleCandidateScreeningEntryResponse struct {
	// CandidateID 是该结论所属的候选主键。
	CandidateID int64 `json:"candidate_id"`
	// Result 是该候选的四层筛选结论与留痕，形状与单条筛选端点完全一致。
	Result resaleScreeningResultResponse `json:"result"`
}

// newResaleParsedCandidateResponse 把应用层解析结果转换为响应 DTO。
// Confidence 与 Notes 在「尚未解析」时为 nil，必须归一化为空对象与空数组，否则响应 JSON 会输出 null 而不符合 array/object 契约。
func newResaleParsedCandidateResponse(parsed resaleapp.ParsedCandidate) resaleParsedCandidateResponse {
	// confidence 保存非 nil 的置信度映射；nil 输入归一化为空对象。
	confidence := parsed.Confidence
	if confidence == nil {
		confidence = map[string]string{}
	}
	// notes 保存非 nil 的待核对提示；nil 输入归一化为空数组。
	notes := parsed.Notes
	if notes == nil {
		notes = []string{}
	}
	return resaleParsedCandidateResponse{
		Category: parsed.Category, Brand: parsed.Brand, Model: parsed.Model,
		Condition: parsed.Condition, Accessories: parsed.Accessories, FreeShipping: parsed.FreeShipping,
		AskPrice: resaleapp.FormatCents(parsed.AskPriceCents), AskShipping: resaleapp.FormatCents(parsed.AskShippingCents),
		SourceItemID: parsed.SourceItemID, SourceURL: parsed.SourceURL,
		Confidence: confidence, Notes: notes,
	}
}

// newResaleRiskFlagResponses 把应用层红旗列表转换为响应 DTO 切片；空结果必须返回 [] 而不是 null。
func newResaleRiskFlagResponses(flags []resaleapp.CandidateRiskFlag) []resaleRiskFlagResponse {
	// out 预分配与入参等长的切片，保证空结果仍是非 nil 的空数组。
	out := make([]resaleRiskFlagResponse, 0, len(flags))
	// flag 是当前待转换的红旗。
	for _, flag := range flags {
		out = append(out, resaleRiskFlagResponse{RuleID: flag.RuleID, Name: flag.Name, Excerpt: flag.Excerpt})
	}
	return out
}

// newResaleCandidateResponse 把应用层候选转换为响应 DTO；归属用户由会话决定，因此不返回 user_id。
// 重复提示只在录入响应里有意义：列表与单条响应恒返回空数组，避免逐条触发全池重复比对。
func newResaleCandidateResponse(candidate resaleapp.Candidate) resaleCandidateResponse {
	return newResaleCandidateResponseWithDuplicates(candidate, nil)
}

// newResaleCandidateResponseWithDuplicates 把应用层候选与重复提示一起转换为响应 DTO。
// duplicateOf 为 nil 时归一化为空数组，保证响应 JSON 恒为 [] 而不是 null。
func newResaleCandidateResponseWithDuplicates(candidate resaleapp.Candidate, duplicateOf []int64) resaleCandidateResponse {
	// duplicates 保存非 nil 的重复候选主键；nil 输入归一化为空数组。
	duplicates := duplicateOf
	if duplicates == nil {
		duplicates = []int64{}
	}
	return resaleCandidateResponse{
		ID: candidate.ID, RawText: candidate.RawText, Parsed: newResaleParsedCandidateResponse(candidate.Parsed),
		Decision:          candidate.Decision,
		ResaleFloorCents:  candidate.ResaleFloorCents,
		ResaleFloorSource: candidate.ResaleFloorSource,
		RiskFlags:         newResaleRiskFlagResponses(candidate.RiskFlags),
		DuplicateOf:       duplicates,
		CreatedAt:         candidate.CreatedAtUnix, UpdatedAt: candidate.UpdatedAtUnix,
	}
}

// newResaleCandidateResponses 把应用层候选切片转换为响应 DTO 切片；空结果必须返回 [] 而不是 null。
func newResaleCandidateResponses(candidates []resaleapp.Candidate) []resaleCandidateResponse {
	// out 预分配与入参等长的切片，保证空结果仍是非 nil 的空数组。
	out := make([]resaleCandidateResponse, 0, len(candidates))
	// candidate 是当前待转换的候选。
	for _, candidate := range candidates {
		out = append(out, newResaleCandidateResponse(candidate))
	}
	return out
}

// newResaleScreeningResultResponse 把应用层筛选结论转换为响应 DTO。
// 金额一律用 FormatCents：层留痕金额与预估毛利都可能为负，centsDecimal 对负数会输出错误文本。
// Layers 与 Warnings 在应用层保证非 nil，这里仍做归一化，避免未来应用层改动把 null 泄漏到契约。
func newResaleScreeningResultResponse(result resaleapp.ScreeningResult) resaleScreeningResultResponse {
	// layers 保存转换后的四层留痕；nil 输入归一化为空数组。
	layers := make([]resaleScreeningLayerResponse, 0, len(result.Layers))
	// layer 是当前待转换的单层留痕。
	for _, layer := range result.Layers {
		layers = append(layers, resaleScreeningLayerResponse{
			Layer: layer.Layer, Passed: layer.Passed, Reason: layer.Reason,
			Value: resaleapp.FormatCents(layer.ValueCents),
		})
	}
	// warnings 保存非 nil 的中文警示；nil 输入归一化为空数组。
	warnings := result.Warnings
	if warnings == nil {
		warnings = []string{}
	}
	return resaleScreeningResultResponse{
		Decision: result.Decision, Layers: layers,
		ExpectedPrice: resaleapp.FormatCents(result.ExpectedPriceCents), Calibrated: result.Calibrated,
		MaxBid: resaleapp.FormatCents(result.MaxBidCents), EstimatedProfit: resaleapp.FormatCents(result.EstimatedProfitCents),
		ProfitPerDay: resaleapp.FormatCents(result.ProfitPerDayCents), PressureDays: result.PressureDays,
		Warnings: warnings,
	}
}

// newResaleCandidateScreeningEntryResponses 把应用层带主键的筛选条目切片转换为响应 DTO 切片；空结果必须返回 [] 而不是 null。
func newResaleCandidateScreeningEntryResponses(entries []resaleapp.ScreeningEntry) []resaleCandidateScreeningEntryResponse {
	// out 预分配与入参等长的切片，保证空结果仍是非 nil 的空数组。
	out := make([]resaleCandidateScreeningEntryResponse, 0, len(entries))
	// entry 是当前待转换的带主键筛选条目。
	for _, entry := range entries {
		out = append(out, resaleCandidateScreeningEntryResponse{
			CandidateID: entry.CandidateID,
			Result:      newResaleScreeningResultResponse(entry.Result),
		})
	}
	return out
}
