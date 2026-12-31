package resale

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
)

// 行情去噪的固定取值。
// 规则降级与模型判定共用同一份噪声类别文案，保证使用者在两种模式下看到一致的口径。
const (
	// maxDenoiseSampleTitleRunes 是规则降级参与关键词匹配时截取的标题长度上限（按 Unicode 字符计）。
	// 标题过长时只截取前段：噪声关键词集中在标题开头，截断能防止单条超长标题拖慢整批匹配。
	maxDenoiseSampleTitleRunes = 120
	// denoiseDegradedNote 是规则降级生效时固定追加的说明，使用者必须知道这次不是模型判定。
	denoiseDegradedNote = "模型去噪不可用，已按确定性规则降级判定，请人工复核剔除项"
)

// 行情样本噪声类别常量；与模型提示词中的类别一一对应，规则降级与模型判定共用。
const (
	// noiseAccessory 表示只卖配件（充电器、数据线、支架等非主机商品）。
	noiseAccessory = "配件"
	// noiseCaseFilm 表示只卖保护壳或贴膜。
	noiseCaseFilm = "壳膜"
	// noiseBroken 表示故障机（不开机、进水、碎屏、主板故障等）。
	noiseBroken = "坏机"
	// noiseLocked 表示有锁设备（ID 锁、监管锁、账号锁等）。
	noiseLocked = "锁机"
	// noiseWanted 表示求购、回收类非在售信息。
	noiseWanted = "求购贴"
	// noiseMismatch 表示标题配置与关键词明显不符。
	noiseMismatch = "不匹配配置"
	// noiseNoPrice 表示价格缺失或不是有效价格。
	noiseNoPrice = "缺价"
)

// denoiseRule 是单条确定性噪声规则：命中任一关键词即判为该类别噪声。
// 关键词表是闭集：增减关键词必须同步改测试，规则降级不允许随模型输出漂移。
type denoiseRule struct {
	// category 是命中后写入理由的噪声类别常量。
	category string
	// keywords 是命中即剔除的关键词表，匹配语义为标题子串包含（大小写不敏感）。
	keywords []string
}

// denoiseRules 是规则降级使用的确定性噪声规则表，顺序即判定优先级。
// 顺序刻意如此：配件与壳膜先于坏机，避免「原装充电器坏机」这类标题被误判成主机坏机。
var denoiseRules = []denoiseRule{
	{category: noiseCaseFilm, keywords: []string{"保护壳", "手机壳", "钢化膜", "贴膜", "壳膜", "模型壳", "背壳", "保护套"}},
	{category: noiseAccessory, keywords: []string{"充电器", "充电线", "数据线", "耳机", "支架", "电池", "排线", "配件", "数据线盒", "充电头", "适配器", "内存卡", "储存卡"}},
	{category: noiseBroken, keywords: []string{"坏机", "不开机", "进水", "碎屏", "爆屏", "主板故障", "主板坏", "无法开机", "故障机", "黑屏", "花屏"}},
	{category: noiseLocked, keywords: []string{"有锁", "id锁", "id 锁", "监管锁", "账号锁", "无法退id", "无法退 id", "退不了id", "不退id", "绕过"}},
	{category: noiseWanted, keywords: []string{"求购", "回收", "急收", "收购", "求一台", "求个", "收一台", "长期收", "高价收"}},
}

// DenoiseSampleResult 是单条样本的去噪结论，供前端逐条展示保留与剔除理由。
type DenoiseSampleResult struct {
	// Sample 是原始已落库样本，原样返回便于前端直接展示标题与价格；不含任何凭证。
	Sample MarketSample
	// Keep 表示该样本是否保留为有效行情样本。
	Keep bool
	// Reason 是中文判定理由；Keep 为 false 时写明噪声类别，Keep 为 true 时为空串。
	Reason string
}

// MarketDenoiseResult 是一次行情去噪的完整结论。
// 本结果只读已落库样本、零平台请求，不改写 resale_market_samples，不改任何既有统计语义；
// 组合根装配可选快照 sink 时仅额外向独立只追加摘要表记录中位数批次。
type MarketDenoiseResult struct {
	// Keyword 是规范化后的关键词。
	Keyword string
	// Results 是与本次入参样本逐条对应的去噪结论，顺序与入参一致。
	Results []DenoiseSampleResult
	// KeptCount 是保留为有效行情的样本条数。
	KeptCount int
	// DroppedCount 是作为噪声剔除的样本条数。
	DroppedCount int
	// Degraded 表示本次是否走了确定性规则降级（模型未配置或调用失败）。
	Degraded bool
	// DegradedReason 是降级原因的中文说明；未降级时为空串。
	DegradedReason string
	// Band 是基于去噪后有效样本计算的单批保守经验分位区间。
	// Status 非 ok 时 LowerCents/UpperCents 为 0，调用方不得采信下界。
	Band ConformalPriceBand
	// Notes 是固定追加的说明（例如降级提示），前端必须展示。
	Notes []string
}

// MarketDenoiseService 编排行情样本去噪：读取已落库样本、调用模型端口、失败时规则降级、计算保守区间。
//
// MarketDenoiseSnapshot 是一次非空样本去噪完成后可选写入独立批次表的中位数摘要，不含标题或明细。
type MarketDenoiseSnapshot struct {
	// UserID 是触发去噪的本地用户主键。
	UserID int64
	// Keyword 是规范化后的行情关键词。
	Keyword string
	// SampleCount 是本次参与去噪的样本总条数。
	SampleCount int64
	// KeptCount 是本次判定保留的样本条数。
	KeptCount int64
	// MedianCents 是保留且价格有效样本的整数中位数，单位分。
	MedianCents int64
	// SampledAtUnix 是参与去噪样本中的最大 SampledAtUnix（Unix 秒），用作批次幂等键。
	SampledAtUnix int64
	// Degraded 表示本次去噪是否发生规则降级。
	Degraded bool
}

// MarketDenoiseSnapshotSink 是可选的去噪批次摘要追加端口；实现方负责按最新采样时间幂等去重。
type MarketDenoiseSnapshotSink interface {
	// AppendDenoiseSnapshot 将一次去噪批次的中位数摘要追加到独立表；重复批次应静默忽略。
	AppendDenoiseSnapshot(ctx context.Context, snapshot MarketDenoiseSnapshot) error
}

// 边界说明：
//  1. 零平台请求：只读已落库样本，不调用 SearchMarket，不改 ReplaceKeywordSamples 与 StatsByKeyword。
//  2. 不改写 resale_market_samples：本服务不写 resale_market_samples；仅在装配 snapshots 时对非空样本次写独立只追加批次摘要。
//  3. 单次操作最多一次模型请求：不循环、不批量、不并发、不重试；模型失败即降级，不重放。
type MarketDenoiseService struct {
	// samples 读取已落库行情样本。
	samples MarketSampleStore
	// parser 调用管理员配置的模型完成去噪；nil 表示未配置，恒走规则降级。
	parser MarketDenoiseParser
	// snapshots 是可选的去噪批次摘要写入端口；nil 表示不记录历史批次。
	snapshots MarketDenoiseSnapshotSink
}

// NewMarketDenoiseService 构造行情去噪服务。
// samples 为 nil 时返回错误；parser 允许为 nil（表示模型未配置，恒走确定性规则降级），但会在结果里显式标注降级。
func NewMarketDenoiseService(samples MarketSampleStore, parser MarketDenoiseParser) (*MarketDenoiseService, error) {
	if samples == nil {
		return nil, errors.New("行情去噪依赖样本仓储端口不能为空")
	}
	return &MarketDenoiseService{samples: samples, parser: parser}, nil
}

// WithSnapshotSink 装配可选的去噪批次摘要写入端口并返回原服务；nil 接收者返回 nil。
func (s *MarketDenoiseService) WithSnapshotSink(sink MarketDenoiseSnapshotSink) *MarketDenoiseService {
	if s == nil {
		return nil
	}
	s.snapshots = sink
	return s
}

// DenoiseMarketSamples 读取该用户该关键词的已落库样本并给出逐条保留/剔除结论。
//
// 平台请求硬约束：本方法零平台请求——只调用 ListByKeyword 读本地样本，绝不触发搜索或翻页。
// 模型请求硬约束：parser 非 nil 时最多调用一次 DenoiseSamples；失败即降级为确定性规则，不重试、不重放。
//
// limit 会被收敛到 MaxMarketDenoiseSamples 以内：超限时直接拒绝而不是静默截断，
// 静默截断会让使用者以为剩余样本也已被评估。
// keyword 为空或超长返回 ValidationError，且不读取任何样本。
func (s *MarketDenoiseService) DenoiseMarketSamples(ctx context.Context, userID int64, keyword string, limit int) (MarketDenoiseResult, error) {
	if s == nil || s.samples == nil {
		return MarketDenoiseResult{}, errors.New("行情去噪服务未初始化")
	}
	// normalizedKeyword、keywordErr 保存规范化并通过校验的关键词与校验失败原因。
	normalizedKeyword, keywordErr := normalizeMarketKeyword(keyword)
	if keywordErr != nil {
		return MarketDenoiseResult{}, keywordErr
	}
	if limit <= 0 {
		limit = MaxMarketDenoiseSamples
	}
	if limit > MaxMarketDenoiseSamples {
		return MarketDenoiseResult{}, invalid(fmt.Sprintf("单次行情去噪最多 %d 条样本", MaxMarketDenoiseSamples))
	}

	// samples、listErr 保存已落库样本与读取失败原因；读取失败必须报错而不是降级成空结果，
	// 否则使用者会把「读库失败」误读成「没有样本」。
	samples, listErr := s.samples.ListByKeyword(ctx, userID, normalizedKeyword, limit)
	if listErr != nil {
		return MarketDenoiseResult{}, listErr
	}

	// result 是本次去噪结论；样本为空时直接返回全部计数为零的结果，不调用模型。
	result := MarketDenoiseResult{
		Keyword: normalizedKeyword,
		Results: make([]DenoiseSampleResult, 0, len(samples)),
		Notes:   make([]string, 0, 2),
	}
	if len(samples) == 0 {
		result.Band = ComputeConformalPriceBand(nil)
		return result, nil
	}

	// verdicts、degraded、degradedReason 保存逐条判定与是否降级及原因。
	verdicts, degraded, degradedReason := s.resolveVerdicts(ctx, userID, samples)
	result.Degraded = degraded
	result.DegradedReason = degradedReason
	if degraded {
		result.Notes = append(result.Notes, denoiseDegradedNote)
	}

	// keptPrices 保存保留为有效行情的在售价，用于计算保守区间。
	keptPrices := make([]int64, 0, len(samples))
	// index 是当前遍历的样本下标；verdicts 与 samples 按下标一一对应。
	for index, sample := range samples {
		// verdict 是该样本对应的判定；resolveVerdicts 保证长度与 samples 一致。
		verdict := verdicts[index]
		result.Results = append(result.Results, DenoiseSampleResult{
			Sample: sample,
			Keep:   verdict.Keep,
			Reason: verdict.Reason,
		})
		if verdict.Keep {
			result.KeptCount++
			// 只有价格为正的保留样本参与区间计算；非正价格由 ComputeConformalPriceBand 内部排除，
			// 这里仍然追加是为了让「保留但缺价」不改变 KeptCount 的语义。
			keptPrices = append(keptPrices, sample.PriceCents)
		} else {
			result.DroppedCount++
		}
	}
	result.Band = ComputeConformalPriceBand(keptPrices)
	s.recordDenoiseSnapshotSafe(ctx, userID, result)
	return result, nil
}

// recordDenoiseSnapshotSafe 在非空样本去噪成功返回前同步写入一次独立批次摘要；失败仅 Warn 不影响去噪结果。
func (s *MarketDenoiseService) recordDenoiseSnapshotSafe(ctx context.Context, userID int64, result MarketDenoiseResult) {
	if s == nil || s.snapshots == nil {
		return
	}
	// keptValidPrices 保存保留且价格位于 (0, maxScreeningAmountCents] 的样本价格（单位分）。
	keptValidPrices := make([]int64, 0, len(result.Results))
	// maxSampledAt 是参与去噪的全部样本中的最大 SampledAtUnix。
	var maxSampledAt int64
	// item 是当前循环的单条去噪结论。
	for _, item := range result.Results {
		if item.Sample.SampledAtUnix > maxSampledAt {
			maxSampledAt = item.Sample.SampledAtUnix
		}
		if item.Keep && item.Sample.PriceCents > 0 && item.Sample.PriceCents <= maxScreeningAmountCents {
			keptValidPrices = append(keptValidPrices, item.Sample.PriceCents)
		}
	}
	if len(keptValidPrices) == 0 || maxSampledAt <= 0 {
		return
	}
	sort.Slice(keptValidPrices, func(i, j int) bool { return keptValidPrices[i] < keptValidPrices[j] })
	// medianCents 是整数中位数（奇数取中值，偶数取中间两值平均）。
	var medianCents int64
	// mid 是排序后价格切片的中间下标。
	mid := len(keptValidPrices) / 2
	if len(keptValidPrices)%2 == 1 {
		medianCents = keptValidPrices[mid]
	} else {
		medianCents = (keptValidPrices[mid-1] + keptValidPrices[mid]) / 2
	}
	if medianCents <= 0 {
		return
	}
	// appendErr 保存只追加批次表写入失败原因；去噪结果已完成，不因摘要失败而报错。
	if appendErr := s.snapshots.AppendDenoiseSnapshot(ctx, MarketDenoiseSnapshot{
		UserID:        userID,
		Keyword:       result.Keyword,
		SampleCount:   int64(len(result.Results)),
		KeptCount:     int64(result.KeptCount),
		MedianCents:   medianCents,
		SampledAtUnix: maxSampledAt,
		Degraded:      result.Degraded,
	}); appendErr != nil {
		slog.Default().Warn("行情去噪批次摘要写入失败，已忽略不影响去噪结果", "keyword", result.Keyword)
	}
}

// resolveVerdicts 返回与 samples 逐条对应的判定，并在模型不可用时走确定性规则降级。
// 返回值依次是判定列表、是否降级、降级原因；判定列表长度恒等于 len(samples)。
//
// 降级条件（任一命中即降级，且只降级一次、不重试）：
//  1. parser 为 nil（组合根未装配，视觉/文本模型未配置）；
//  2. 模型调用返回任何错误（含配置读取失败、上游失败、落地校验失败）。
//
// 模型返回的判定必须与入参逐条对应且顺序一致，否则按降级处理：
// 模型漏判或多判都不能被悄悄采纳——那会让「保留」与「剔除」的条数与展示对不上。
func (s *MarketDenoiseService) resolveVerdicts(ctx context.Context, userID int64, samples []MarketSample) ([]MarketSampleVerdict, bool, string) {
	if s.parser == nil {
		return ruleDenoiseSamples(samples), true, "未配置行情去噪模型"
	}
	// verdicts、callErr 保存模型判定与调用失败原因。
	verdicts, callErr := s.parser.DenoiseSamples(ctx, userID, samples)
	if callErr != nil {
		return ruleDenoiseSamples(samples), true, "模型去噪调用失败，已按确定性规则降级"
	}
	if len(verdicts) != len(samples) {
		return ruleDenoiseSamples(samples), true, "模型判定条数与样本不一致，已按确定性规则降级"
	}
	// 逐条核对主键与顺序：模型只要有一条对不上就整体降级，绝不按位置强行套用判定。
	// index 是当前核对的样本下标。
	for index, sample := range samples {
		if verdicts[index].SampleID != sample.ID {
			return ruleDenoiseSamples(samples), true, "模型判定与样本不对应，已按确定性规则降级"
		}
	}
	return verdicts, false, ""
}

// ruleDenoiseSamples 用确定性关键词规则给每条样本判定保留或剔除。
// samples 是已落库样本；返回值与 samples 逐条对应、顺序一致。
//
// 规则口径（与模型提示词的噪声类别一致，但完全不依赖模型）：
//  1. 价格非正 → 缺价剔除；
//  2. 标题命中噪声关键词表 → 按优先级取第一个命中的类别剔除；
//  3. 标题与关键词明显不符 → 不匹配配置剔除（仅当关键词有可比对的型号片段时判定）；
//  4. 其余一律保留。
//
// 规则降级刻意保守：只在命中明确噪声信号时剔除，宁可漏剔也不误剔有效行情样本。
func ruleDenoiseSamples(samples []MarketSample) []MarketSampleVerdict {
	// verdicts 保存与入参逐条对应的判定，容量按入参数量预留。
	verdicts := make([]MarketSampleVerdict, 0, len(samples))
	// sample 是当前判定的样本。
	for _, sample := range samples {
		verdicts = append(verdicts, ruleDenoiseSample(sample))
	}
	return verdicts
}

// ruleDenoiseSample 给单条样本做确定性噪声判定。
// sample 是已落库样本；返回值是该样本的保留/剔除判定与中文理由。
func ruleDenoiseSample(sample MarketSample) MarketSampleVerdict {
	// verdict 是待填充的判定，主键一律取自样本本身，规则降级不伪造主键。
	verdict := MarketSampleVerdict{SampleID: sample.ID, Keep: true}

	// 价格非正说明平台未给出有效在售价，无法参与任何分位计算，先剔除。
	if sample.PriceCents <= 0 {
		verdict.Keep = false
		verdict.Reason = noiseNoPrice
		return verdict
	}

	// title 是参与匹配的标题：转小写并截取前段，关键词表按小写子串匹配。
	title := strings.ToLower(clipVisionRunes(strings.TrimSpace(sample.Title), maxDenoiseSampleTitleRunes))
	// rule 是当前比对的噪声规则。
	for _, rule := range denoiseRules {
		// keyword 是当前比对的关键词。
		for _, keyword := range rule.keywords {
			if strings.Contains(title, keyword) {
				verdict.Keep = false
				verdict.Reason = rule.category
				return verdict
			}
		}
	}

	// 关键词与标题完全无关时判为不匹配配置：只在关键词非空且标题非空、且两者毫无公共片段时剔除。
	if keywordMismatch(strings.ToLower(strings.TrimSpace(sample.Keyword)), title) {
		verdict.Keep = false
		verdict.Reason = noiseMismatch
		return verdict
	}

	verdict.Reason = ""
	return verdict
}

// keywordMismatch 判断标题是否与搜索关键词明显不符。
// keyword 是转小写并去空白后的搜索关键词；title 是转小写并截断后的标题。
//
// 判定方式：统计关键词的去重非空白字符中有多少个出现在标题里，
// 重叠字符数不足一半（present×2 < total）时判为不匹配。
// 这是一个确定性的字符重叠近似，不是语义匹配：同款不同写法（如「iPhone 15」与「苹果 iPhone15 128G」）
// 重叠率接近 100% 不会被误剔，而明显不相干的标题（如关键词「保温杯」配标题「手机壳」）重叠率为 0 会被剔除。
// 阈值刻意偏保守：宁可漏剔不匹配样本，也不误剔同款不同写法的有效行情样本。
func keywordMismatch(keyword, title string) bool {
	if keyword == "" || title == "" {
		return false
	}
	// seen 保存关键词中已统计过的去重字符，避免重复字符抬高总数。
	seen := make(map[rune]struct{}, len(keyword))
	// total 是关键词去重后的非空白字符总数。
	total := 0
	// present 是其中出现在标题里的字符数。
	present := 0
	// char 是当前遍历的关键词字符。
	for _, char := range keyword {
		if char == ' ' || char == '\t' || char == '\n' || char == '\r' {
			continue
		}
		// duplicated 表示该字符已在关键词中统计过；重复字符不抬高总数，否则「aaaab」这类关键词会显得很容昜命中。
		if _, duplicated := seen[char]; duplicated {
			continue
		}
		seen[char] = struct{}{}
		total++
		if strings.ContainsRune(title, char) {
			present++
		}
	}
	// 关键词全是空白时不构成任何证据，按不判不匹配处理。
	if total == 0 {
		return false
	}
	// 重叠不足一半才判为不匹配；乘法代替除法避免浮点。
	return present*2 < total
}
