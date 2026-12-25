package resale

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ErrMarketSampleNotFound 表示行情样本不存在或不属于当前用户。
var ErrMarketSampleNotFound = errors.New("行情样本不存在")

// PipelineService 打通「行情样本 → 选品池 → 采购单」闭环，全程零平台请求。
//
// 它不新增任何解析或计价能力，只做两件事：把一条已落库样本转成选品池候选（复用既有 AI 解析），
// 以及把一条候选的解析结果预填成采购单（复用既有底价冻结口径）。
// 两条用例都不绕过既有服务：候选仍由 CandidateService 落库，采购单仍由 Service 冻结底价，
// 因此不会出现第二套解析路径或第二套计价口径。
type PipelineService struct {
	// ledger 是采购台账服务，提供采购单创建与底价冻结的唯一入口。
	ledger *Service
	// candidates 是选品池服务，提供候选录入与 AI 解析编排。
	candidates *CandidateService
	// samples 是行情样本持久化端口，只用于按主键读取单条样本。
	samples MarketSampleStore
}

// NewPipelineService 构造闭环服务并校验必需依赖；任一依赖为 nil 都返回错误，避免半构造对象被使用。
func NewPipelineService(ledger *Service, candidates *CandidateService, samples MarketSampleStore) (*PipelineService, error) {
	if ledger == nil || candidates == nil || samples == nil {
		return nil, errors.New("转卖闭环依赖端口不能为空")
	}
	return &PipelineService{ledger: ledger, candidates: candidates, samples: samples}, nil
}

// PromoteSampleToCandidate 把一条已落库行情样本录入选品池并返回新候选。
//
// 本用例零平台请求：样本内容全部来自本地库，不发起任何搜索。
// 样本原文按固定顺序拼装成一段可读文本后交给 CandidateService，由既有 AI 解析拆成结构化字段；
// 本方法不做任何解析，也不判断真伪或真实成色。
// 样本不存在或不属于该用户时返回 ErrMarketSampleNotFound。
func (s *PipelineService) PromoteSampleToCandidate(ctx context.Context, userID, sampleID int64) (Candidate, error) {
	// sample、getErr 保存样本与读取失败原因；读取失败必须原样上抛，不得降级成空原文。
	sample, getErr := s.samples.Get(ctx, userID, sampleID)
	if errors.Is(getErr, ErrMarketSampleNotFound) {
		return Candidate{}, ErrMarketSampleNotFound
	}
	if getErr != nil {
		return Candidate{}, getErr
	}
	// rawText 是拼装后的候选原文；它必须非空，否则候选服务会拒绝录入。
	rawText := buildSampleRawText(sample)
	if strings.TrimSpace(rawText) == "" {
		return Candidate{}, invalid("该行情样本没有可用于录入候选池的内容")
	}
	return s.candidates.AddCandidate(ctx, userID, rawText)
}

// CreatePurchaseFromCandidate 由一条候选的解析结果预填并创建采购单。
//
// 预填字段全部来自候选解析结果：来源商品标识与链接、标题、类目、成色、配件、卖家要价与运费。
// overrides 只能覆盖上述八个可编辑字段；BuyPriceCents 与 BuyShippingCents 为 0 时才使用预填值，
// 这样调用方可以显式把买入价改成实际谈成的价格，而不是被卖家要价绑死。
// 归属用户、主键、来源候选、状态、上架账号、上架商品与上架时间都是服务端事实，
// 即使调用方在 overrides 里填了也一律丢弃：新建的采购单不可能已经上架或已售出，
// 让它们透传会让一条尚未验货的记录直接跳过验货与上架门禁。
// 底价仍由 Service.CreatePurchase 按当前成本参数冻结，本方法不参与任何计价。
// 候选不存在或不属于该用户时返回 ErrCandidateNotFound。
func (s *PipelineService) CreatePurchaseFromCandidate(ctx context.Context, userID, candidateID int64, overrides Purchase) (Purchase, error) {
	// candidate、getErr 保存候选与读取失败原因。
	candidate, getErr := s.candidates.GetCandidate(ctx, userID, candidateID)
	if getErr != nil {
		return Purchase{}, getErr
	}
	// purchase 是只取八个可编辑字段的覆盖值；其余字段保持零值，由服务端事实决定。
	purchase := Purchase{
		SourceItemID:     firstNonEmpty(overrides.SourceItemID, candidate.Parsed.SourceItemID),
		SourceURL:        firstNonEmpty(overrides.SourceURL, candidate.Parsed.SourceURL),
		Title:            firstNonEmpty(overrides.Title, candidateTitleFrom(candidate)),
		Category:         firstNonEmpty(overrides.Category, candidate.Parsed.Category),
		ConditionNote:    firstNonEmpty(overrides.ConditionNote, candidate.Parsed.Condition),
		Accessories:      firstNonEmpty(overrides.Accessories, candidate.Parsed.Accessories),
		BuyPriceCents:    overrides.BuyPriceCents,
		BuyShippingCents: overrides.BuyShippingCents,
	}
	// 归属用户与来源候选是服务端事实：前者来自登录会话，后者来自路径主键。
	purchase.UserID = userID
	purchase.CandidateID = candidate.ID
	if purchase.BuyPriceCents == 0 {
		purchase.BuyPriceCents = candidate.Parsed.AskPriceCents
	}
	if purchase.BuyShippingCents == 0 {
		purchase.BuyShippingCents = candidate.Parsed.AskShippingCents
	}
	return s.ledger.CreatePurchase(ctx, purchase)
}

// buildSampleRawText 把一条行情样本拼装成选品池候选原文。
//
// 拼装顺序固定为标题、在售价、运费、成色、类目、商品链接：AI 解析按整段文本抽取字段，
// 稳定顺序让同一商品多次录入得到一致的解析结果。只摘录样本已有字段，不补写任何原文没有的结论。
// 运费声明不计入实质内容：标题、在售价、成色、类目、商品链接全空的样本得到空串，
// 由调用方返回校验错误而不是把一条没有内容的记录录进选品池。
// sample 是待拼装的行情样本；返回值是可直接交给候选服务的原文。
func buildSampleRawText(sample MarketSample) string {
	// title 是去除首尾空白后的样本标题。
	title := strings.TrimSpace(sample.Title)
	// condition 是去除首尾空白后的成色描述。
	condition := strings.TrimSpace(sample.ConditionText)
	// category 是去除首尾空白后的类目名称。
	category := strings.TrimSpace(sample.Category)
	// detailURL 是去除首尾空白后的商品链接。
	detailURL := strings.TrimSpace(sample.DetailURL)
	// hasContent 表示样本是否至少有一个实质字段。运费声明不计入：一条只有「运费未知」的记录
	// 不携带任何商品信息，录进选品池只会让使用者看到一条空候选。
	hasContent := title != "" || sample.PriceCents > 0 || condition != "" || category != "" || detailURL != ""
	if !hasContent {
		return ""
	}
	// lines 保存按固定顺序拼装的各个段落；空字段直接跳过，避免出现「成色：」这类空标签干扰解析。
	lines := make([]string, 0, 6)
	if title != "" {
		lines = append(lines, "标题："+title)
	}
	// 在售价行；0 表示平台未给出价格，此时不写价格行，避免被解析成「免费」。
	if sample.PriceCents > 0 {
		lines = append(lines, fmt.Sprintf("在售价：%s 元", FormatCents(sample.PriceCents)))
	}
	// 运费行三种情形必须严格区分，绝不能合并：
	// 平台显式包邮才能写「包邮」；运费未知必须写「运费未知，待人工核对」，
	// 否则 AI 会把它解析成 0 元运费并按预填值写进采购单，虚增毛利；
	// 只有平台给出了可解析金额才写具体金额。
	switch {
	case sample.FreeShipping:
		lines = append(lines, "运费：包邮")
	case sample.ShippingCents > 0:
		lines = append(lines, fmt.Sprintf("运费：%s 元", FormatCents(sample.ShippingCents)))
	default:
		lines = append(lines, "运费：运费未知，待人工核对")
	}
	if condition != "" {
		lines = append(lines, "成色："+condition)
	}
	if category != "" {
		lines = append(lines, "类目："+category)
	}
	if detailURL != "" {
		lines = append(lines, "商品链接："+detailURL)
	}
	return strings.Join(lines, "\n")
}

// candidateTitleFrom 推出采购单标题：优先用「品牌 + 型号」，两者都为空时回落到候选原文。
// 原文可能是一整段聊天记录，直接当标题会超长，因此按 maxTitleRunes 截断。
// 先各自去除首尾空白再拼接：直接拼「品牌 」+「 型号」会得到中间带多个空格的标题。
// candidate 是来源候选；返回值是去除首尾空白后的标题。
func candidateTitleFrom(candidate Candidate) string {
	// brand 是去除首尾空白后的品牌。
	brand := strings.TrimSpace(candidate.Parsed.Brand)
	// model 是去除首尾空白后的型号。
	model := strings.TrimSpace(candidate.Parsed.Model)
	// composed 是「品牌 + 型号」拼接结果；两者都为空时为空白串。
	composed := strings.TrimSpace(brand + " " + model)
	if composed != "" {
		return composed
	}
	return strings.TrimSpace(clipCandidateRunes(candidate.RawText, maxTitleRunes))
}

// firstNonEmpty 返回第一个去除首尾空白后非空的文本；全为空时返回空串。
// preferred 是调用方显式传入的值；fallback 是预填值；返回值优先采用调用方。
func firstNonEmpty(preferred, fallback string) string {
	// trimmed 是去除首尾空白后的调用方值。
	if trimmed := strings.TrimSpace(preferred); trimmed != "" {
		return trimmed
	}
	return strings.TrimSpace(fallback)
}
