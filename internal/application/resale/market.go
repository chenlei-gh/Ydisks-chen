package resale

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// maxMarketKeywordRunes 是行情搜索关键词长度上限（按 Unicode 字符计）。
	// 与平台侧上限保持一致：适配器把请求交给平台客户端时超长会被拒绝，应用层提前拦截可以省掉一次注定失败的平台请求。
	// 本包不得 import 平台客户端包，因此独立定义该常量；调整时必须与平台侧上限同步。
	maxMarketKeywordRunes = 60
	// maxScreeningTitleRunes 是候选解析结果没有品牌与型号时，从原文截取作为标题的长度上限（按 Unicode 字符计）。
	// 标题参与品牌、需资质与虚拟类关键词匹配，过长会放大匹配开销，也会让筛选留痕难以阅读。
	maxScreeningTitleRunes = 120
	// maxScreenBatchCandidates 是单批筛选允许的最大候选条数。
	// 筛选全程本地计算，条数上限只为防止一次请求里对成百上千条候选反复读取行情统计；
	// 超出时直接拒绝而不是静默截断：截断会让使用者误以为剩余候选也已被评估。
	maxScreenBatchCandidates = 100
	// maxMarketStatsProbes 是单条候选筛选时最多尝试的行情关键词个数。
	// 行情统计读的是本地已落库样本，不是平台请求，因此多探几个拼写不会放大平台频率；
	// 仍设硬上限，防止解析结果异常时退化成无界查询。
	maxMarketStatsProbes = 3
)

// MarketSample 是行情样本的应用模型；金额单位一律为分。
// 一条样本对应平台搜索结果中的一个在售商品，只保留选品需要的非敏感字段，不含任何账号凭证。
type MarketSample struct {
	// ID 是样本主键；平台刚返回的样本还没有主键，落库后由 MarketService 按 ReplaceKeywordSamples 的返回值回填。
	// 搜索响应里的样本必然已落库，因此该主键必须非零：前端「录入候选池」靠它按主键定位使用者点选的那一条。
	ID int64
	// UserID 是样本所属用户；搜索是人工行为，因此按用户归属而不是按账号归属。
	UserID int64
	// Keyword 是触发本次搜索的关键词；同一用户同一关键词只保留最近一次搜索结果。
	Keyword string
	// Category 是类目文本；平台给不出类目时为空串，留待人工或 AI 补齐。
	Category string
	// ItemID 是平台商品标识，平台未返回时为空串。
	ItemID string
	// Title 是商品标题；平台裁剪时允许为空。
	Title string
	// PriceCents 是在售价，单位为分；0 表示平台未给出价格，统计时会排除。
	PriceCents int64
	// ShippingCents 是运费，单位为分；与 FreeShipping 同时为 0 表示包邮。
	ShippingCents int64
	// FreeShipping 表示是否包邮。
	FreeShipping bool
	// WantCount 是「想要」人数，反映在售商品的热度。
	WantCount int
	// SoldCount 是已售数量，反映该关键词下的成交活跃度。
	SoldCount int
	// ConditionText 是平台成色文本，例如「全新」「几乎全新」。
	ConditionText string
	// SellerID 是卖家公开标识，仅用于人工核对，不含任何卖家隐私或凭证。
	SellerID string
	// DetailURL 是商品详情页地址，仅作为人工核对依据，不参与任何自动化流程。
	DetailURL string
	// ImageURL 是商品主图地址。
	ImageURL string
	// SampledAtUnix 是采样时间（Unix 秒），由应用层统一写成本次搜索的发起时刻。
	SampledAtUnix int64
	// CreatedAtUnix 是样本入库时间（Unix 秒）。
	CreatedAtUnix int64
}

// MarketStats 是行情统计的应用模型，直接复用 screening.go 的同名类型：
// 它与四层筛选第二层期望售价估算所需的行情参照同名同义，存储层统计结果可原样传给 Screen，无需任何转换。
// SampleCount 为 0 表示「暂无行情」，此时 Screen 走未校准路径而不是报错。

// MarketSearchPage 是单页行情搜索的应用模型。
type MarketSearchPage struct {
	// Samples 是本页命中的在售商品；平台返回空页时为空切片。
	Samples []MarketSample
	// Page 是本页页码，从 1 开始；本批次固定只取第 1 页。
	Page int
	// HasMore 表示平台是否还有后续页。
	// 该标记仅供前端展示「还有更多结果」，调用方永不据此自动翻页：手动、单页、不轮询是本批次的硬约束。
	HasMore bool
	// TotalCount 是平台给出的命中总数，仅用于展示；平台不给时为 0。
	TotalCount int
	// TotalCountProvided 表示平台是否真的给出了命中总数。
	// 必须与 TotalCount 同源：只有平台候选字段存在且可解析时才为 true，
	// 因此 totalCount=0 且本字段为 true 才是「平台确实说命中 0 条」，
	// 而本字段为 false 时的 0 只代表「平台未提供」，展示层不得把它渲染成「命中 0 条」。
	TotalCountProvided bool
}

// MarketSearcher 是行情搜索平台端口（消费者定义，最小）。
// 实现方负责把账号标识换成平台凭证并发起请求；凭证不得出现在返回样本、错误信息或日志里。
// 遇到风控或会话过期时，实现方必须立即中止并返回错误：应用层不重试，也不会因为重试而放大请求频率。
type MarketSearcher interface {
	// SearchMarketItems 用账号凭证搜索一次；一次调用最多对应一次平台请求，实现方不得循环或并发。
	// accountID 是账号标识而不是凭证，适配器负责按它取出登录状态。
	SearchMarketItems(ctx context.Context, accountID, keyword string, page int) (MarketSearchPage, error)
}

// MarketSampleStore 是行情样本持久化端口。
type MarketSampleStore interface {
	// ReplaceKeywordSamples 用本次搜索结果整批替换该用户该关键词的旧样本，返回新样本主键列表。
	// 主键按入参顺序与 samples 一一对应（ids[i] 属于 samples[i]），搜索响应据此带上可用的样本主键；
	// 失败时返回 nil 列表。实现方不得原地改写入参切片：归属与时间补全由本层负责，写入方不得篡改。
	ReplaceKeywordSamples(ctx context.Context, userID int64, keyword string, samples []MarketSample) ([]int64, error)
	// ListByKeyword 按采样时间倒序返回该用户该关键词的样本；limit 小于等于 0 时由存储层取默认值。
	ListByKeyword(ctx context.Context, userID int64, keyword string, limit int) ([]MarketSample, error)
	// ListCategories 返回该用户已有样本的去重类目列表，供前端筛选。
	ListCategories(ctx context.Context, userID int64) ([]string, error)
	// StatsByKeyword 聚合该用户该关键词的行情统计；没有样本时返回零值统计而不是错误。
	StatsByKeyword(ctx context.Context, userID int64, keyword string) (MarketStats, error)
	// StatsByCategory 聚合该用户该类目的行情统计；没有样本时返回零值统计而不是错误。
	StatsByCategory(ctx context.Context, userID int64, category string) (MarketStats, error)
	// Get 按用户隔离读取单条样本；不存在或不属于该用户时返回 ErrMarketSampleNotFound。
	// 供「样本 → 候选池」闭环按主键定位使用者点选的那一条；按关键词整批拉取无法定位到具体样本。
	Get(ctx context.Context, userID, id int64) (MarketSample, error)
}

// MarketSearchResult 是一次手动行情搜索的完整结果。
type MarketSearchResult struct {
	// Keyword 是规范化后的搜索关键词。
	Keyword string
	// Samples 是本次搜索落库的在售商品，归属用户、关键词、采样时间与落库主键已补全。
	Samples []MarketSample
	// Stats 是落库后重新聚合的行情统计，保证展示的统计与库里样本一致。
	Stats MarketStats
	// TotalCount 是平台给出的命中总数，仅用于展示。
	TotalCount int
	// TotalCountProvided 表示平台是否真的给出了命中总数；为 false 时 TotalCount 的 0 只代表「平台未提供」。
	TotalCountProvided bool
	// HasMore 表示平台是否还有后续页，仅用于展示；应用层不会据此翻页。
	HasMore bool
}

// MarketService 编排手动行情搜索与样本统计；单次搜索严格对应一次平台请求。
// 服务本身不解释平台错误：风控中止、会话过期等由适配器层负责，应用层只做参数校验、落库与统计。
type MarketService struct {
	// searcher 是行情搜索平台端口。
	searcher MarketSearcher
	// samples 是行情样本持久化端口。
	samples MarketSampleStore
	// now 返回当前 Unix 秒，用于写入采样时间与入库时间。
	now clock
}

// NewMarketService 构造行情服务并校验必需端口；任一端口为 nil 都返回错误，避免半构造对象被使用。
func NewMarketService(searcher MarketSearcher, samples MarketSampleStore) (*MarketService, error) {
	if searcher == nil || samples == nil {
		return nil, errors.New("行情服务依赖端口不能为空")
	}
	// now 默认取系统时钟；秒级足够满足行情采样时间粒度。
	return &MarketService{searcher: searcher, samples: samples, now: func() int64 { return time.Now().Unix() }}, nil
}

// SearchMarket 执行一次手动行情搜索：校验参数、请求一页平台结果、整批落库并返回最新统计。
//
// 平台请求次数硬约束：无论平台返回多少样本，本方法只调用一次 SearchMarketItems，且页码固定为 1。
// 路线图约束是「手动、单页、不轮询」：翻页、轮询与自动重试都会放大平台请求频率，
// 因此 HasMore 只透传给前端展示，绝不在本方法里触发第二次请求。
//
// 落库后必须把主键回填到返回的样本上：返回的样本就是本次落库的那一批，
// 不带主键的话前端「录入候选池」只能拿到 0，而按关键词重新列表既不能保证顺序对齐
// （同批样本采样时间相同，排序退化为写入顺序倒序），也不能保证 item_id 唯一，无法可靠定位点选的那一条。
// 主键数量与样本数量不一致属于端口契约被破坏，必须报错而不是静默返回缺主键的结果。
//
// keyword 为空或超过长度上限、accountID 为空时返回 ValidationError，并且不会发起任何平台请求。
// 平台错误原样返回：不重试、不包装成「稍后重试」，风控中止由适配器层负责。
func (s *MarketService) SearchMarket(ctx context.Context, userID int64, accountID, keyword string) (MarketSearchResult, error) {
	// normalizedKeyword、keywordErr 保存规范化并通过校验的关键词与校验失败原因。
	normalizedKeyword, keywordErr := normalizeMarketKeyword(keyword)
	if keywordErr != nil {
		return MarketSearchResult{}, keywordErr
	}
	// normalizedAccountID 是去除首尾空白后的账号标识；为空时无法发起请求，直接拒绝。
	normalizedAccountID := strings.TrimSpace(accountID)
	if normalizedAccountID == "" {
		return MarketSearchResult{}, invalid("账号标识不能为空")
	}

	// page 是本次搜索的页码；固定为 1，本批次不提供翻页能力。
	page, searchErr := s.searcher.SearchMarketItems(ctx, normalizedAccountID, normalizedKeyword, 1)
	if searchErr != nil {
		return MarketSearchResult{}, searchErr
	}

	// now 是本次搜索的发起时刻；采样时间与入库时间共用它，保证同一批样本时间戳一致。
	now := s.now()
	// stored 是补全归属与时间后的样本；逐条补全而不是依赖平台给出的归属，避免夹带跨用户数据。
	stored := make([]MarketSample, 0, len(page.Samples))
	// sample 是当前补全的样本。
	for _, sample := range page.Samples {
		// 归属用户与关键词一律以入参为准：平台结果里没有这两个字段，也不允许样本自带值覆盖。
		sample.UserID = userID
		sample.Keyword = normalizedKeyword
		// 采样时间统一写成本次搜索发起时刻：平台时间戳不带时区且可能缺失，
		// 用发起时刻才能让「最近一次搜索」在统计与展示上口径一致。
		sample.SampledAtUnix = now
		sample.CreatedAtUnix = now
		// 落库前主键一律清零：平台结果不应自带主键，自带值也不得覆盖库内自增主键。
		sample.ID = 0
		stored = append(stored, sample)
	}
	// ids、replaceErr 保存整批替换返回的新样本主键与失败原因；替换失败时不得继续返回统计，
	// 否则展示的统计与库里样本不一致。
	ids, replaceErr := s.samples.ReplaceKeywordSamples(ctx, userID, normalizedKeyword, stored)
	if replaceErr != nil {
		return MarketSearchResult{}, replaceErr
	}
	// 主键数量必须与样本数量一一对应；对不上说明端口实现有缺陷，此时宁可报错也不能返回缺主键的样本。
	if len(ids) != len(stored) {
		return MarketSearchResult{}, fmt.Errorf("行情样本落库主键数量不一致：样本 %d 条，主键 %d 个", len(stored), len(ids))
	}
	// index 是当前回填主键的样本下标。
	for index := range stored {
		stored[index].ID = ids[index]
	}
	// stats、statsErr 保存落库后重新聚合的统计与失败原因。
	stats, statsErr := s.samples.StatsByKeyword(ctx, userID, normalizedKeyword)
	if statsErr != nil {
		return MarketSearchResult{}, statsErr
	}
	return MarketSearchResult{
		Keyword:            normalizedKeyword,
		Samples:            stored,
		Stats:              stats,
		TotalCount:         page.TotalCount,
		TotalCountProvided: page.TotalCountProvided,
		HasMore:            page.HasMore,
	}, nil
}

// ListSamples 返回该用户该关键词已落库的行情样本；keyword 为空时返回 ValidationError。
// limit 小于等于 0 时原样传给存储层，由存储层套用默认值与硬上限。
func (s *MarketService) ListSamples(ctx context.Context, userID int64, keyword string, limit int) ([]MarketSample, error) {
	// normalizedKeyword、keywordErr 保存规范化并通过校验的关键词与校验失败原因。
	normalizedKeyword, keywordErr := normalizeMarketKeyword(keyword)
	if keywordErr != nil {
		return nil, keywordErr
	}
	return s.samples.ListByKeyword(ctx, userID, normalizedKeyword, limit)
}

// ListCategories 返回该用户已有样本的去重类目列表，供前端筛选。
func (s *MarketService) ListCategories(ctx context.Context, userID int64) ([]string, error) {
	return s.samples.ListCategories(ctx, userID)
}

// StatsByKeyword 返回该用户该关键词的行情统计。
// 这里只做去空白规范化而不校验非空：统计端口对查不到的关键词返回零值统计，
// 调用方（含内部编排）需要的是「没有行情」这个事实，而不是一次输入错误。
func (s *MarketService) StatsByKeyword(ctx context.Context, userID int64, keyword string) (MarketStats, error) {
	return s.samples.StatsByKeyword(ctx, userID, strings.TrimSpace(keyword))
}

// StatsByCategory 返回该用户该类目的行情统计；同样只做去空白规范化，查不到时返回零值统计。
func (s *MarketService) StatsByCategory(ctx context.Context, userID int64, category string) (MarketStats, error) {
	return s.samples.StatsByCategory(ctx, userID, strings.TrimSpace(category))
}

// normalizeMarketKeyword 去除首尾空白并校验行情搜索关键词；返回可直接用于请求与落库的文本。
// 校验必须发生在任何平台请求之前：空关键词与超长关键词都会让平台返回无意义结果或直接拒绝，
// 提前拦截等于省掉一次注定失败的平台请求。
func normalizeMarketKeyword(keyword string) (string, error) {
	// normalized 是去除首尾空白后的关键词。
	normalized := strings.TrimSpace(keyword)
	if normalized == "" {
		return "", invalid("搜索关键词不能为空")
	}
	if utf8.RuneCountInString(normalized) > maxMarketKeywordRunes {
		return "", invalid(fmt.Sprintf("搜索关键词不超过 %d 个字符", maxMarketKeywordRunes))
	}
	return normalized, nil
}

// ScreeningService 编排候选商品的四层筛选；全程本地计算，不产生任何平台请求。
// 行情统计读取的是已落库样本，流动性参照按类目读已售耗时明细，筛选规则全部取自用户保存的成本参数（见 ScreenCandidate 说明）。
type ScreeningService struct {
	// candidates 是选品池持久化端口。
	candidates CandidateRepository
	// costs 是成本参数持久化端口。
	costs CostSettingsRepository
	// samples 是行情样本持久化端口，只用于读取已落库统计。
	samples MarketSampleStore
	// liquidity 按类目读取已售耗时统计；没有同类已售数据时返回零值，筛选行为与无数据源时完全一致。
	liquidity LiquidityStatsReader
	// now 返回当前 Unix 秒，用于写回候选的更新时间。
	now clock
}

// NewScreeningService 构造筛选服务并校验必需端口；任一端口为 nil 都返回错误，避免半构造对象被使用。
func NewScreeningService(candidates CandidateRepository, costs CostSettingsRepository, samples MarketSampleStore, liquidity LiquidityStatsReader) (*ScreeningService, error) {
	if candidates == nil || costs == nil || samples == nil || liquidity == nil {
		return nil, errors.New("筛选服务依赖端口不能为空")
	}
	// now 默认取系统时钟；秒级足够满足候选更新时间粒度。
	return &ScreeningService{
		candidates: candidates,
		costs:      costs,
		samples:    samples,
		liquidity:  liquidity,
		now:        func() int64 { return time.Now().Unix() },
	}, nil
}

// ScreenCandidate 对单条候选执行四层筛选，把结论写回候选并返回完整留痕。
//
// 行情：按从候选解析结果推出的商品关键词读取已落库行情（见 resolveMarketStats）；
// 推不出可比关键词或该关键词没有样本时传零值统计，让 Screen 走「未校准」路径。
// 未校准必须被显式标记，绝不用类目或别的关键词行情顶替：那会给出自信但错误的预期售价，
// 再反解出错误的最高可出价，比诚实的「未校准」危险得多。
//
// 流动性：按候选类目读取本账号已售采购单的「上架到售出天数」中位数；没有同类已售数据时传零值，
// 候选仍走「流动性未知」路径，行为与没有数据源时完全一致。读取失败必须报错，不得静默降级。
//
// 规则：全部取自用户保存的成本参数——类目白名单、买入上限、三张关键词表、压货阈值与最低毛利，
// 空集合与 0 一律表示不限制。规则校验在保存成本参数时完成，本方法只负责组装。
//
// 结论写回：按第 1 步读到的完整候选只改 Decision 与 UpdatedAtUnix 再整体覆盖，
// 原文与解析结果保持原样，不会因为筛选而被改写。
func (s *ScreeningService) ScreenCandidate(ctx context.Context, userID, candidateID int64) (ScreeningResult, error) {
	// candidate、getErr 保存待筛选的候选与读取失败原因；不存在或不属于该用户时原样返回 ErrCandidateNotFound。
	candidate, getErr := s.candidates.Get(ctx, userID, candidateID)
	if getErr != nil {
		return ScreeningResult{}, getErr
	}
	// settings、settingsErr 保存用户成本参数与读取失败原因；从未保存过时回落到零值默认。
	settings, settingsErr := s.costs.GetCostSettings(ctx, userID)
	if errors.Is(settingsErr, ErrCostSettingsNotFound) {
		settings = CostSettings{UserID: userID}
	} else if settingsErr != nil {
		return ScreeningResult{}, settingsErr
	}
	// stats、matchedKeyword、statsErr 保存行情参照、命中样本的关键词与读取失败原因。
	stats, matchedKeyword, statsErr := s.resolveMarketStats(ctx, userID, candidate.Parsed)
	if statsErr != nil {
		return ScreeningResult{}, statsErr
	}
	// rules 是按用户保存的成本参数组装出的四层筛选规则；空集合与 0 表示不限制。
	rules := ScreeningRules{
		AllowedCategories:   settings.AllowedCategories,
		MaxBuyPriceCents:    settings.MaxBuyPriceCents,
		BannedBrandKeywords: settings.BannedBrandKeywords,
		RequireQualified:    settings.RequireQualified,
		VirtualKeywords:     settings.VirtualKeywords,
		CostSettings:        settings,
		MaxPressureDays:     settings.PressureDays,
		MinProfitCents:      settings.MinProfitCents,
	}
	// liquidity、liquidityErr 保存该候选类目的流动性参照与读取失败原因。
	liquidity, liquidityErr := s.liquidity.LiquidityStatsByCategory(ctx, userID, candidate.Parsed.Category)
	if liquidityErr != nil {
		return ScreeningResult{}, liquidityErr
	}
	// result 是四层筛选结论；流动性为零值表示本账号无同类已售数据，该层走「流动性未知」路径。
	result := Screen(screeningCandidateFrom(candidate), stats, liquidity, rules)
	// 命中行情时追加校准来源说明：使用者必须知道预期售价是拿哪一次搜索的行情算出来的，
	// 否则无法判断这个价格是否可信，也无法知道该去搜什么词来补行情。
	if result.Calibrated && matchedKeyword != "" {
		result.Warnings = append(result.Warnings, fmt.Sprintf("预期售价已按关键词「%s」的行情校准", matchedKeyword))
	}

	candidate.Decision = result.Decision
	candidate.UpdatedAtUnix = s.now()
	// updateErr 保存结论写回的失败原因；写回失败必须报错，否则调用方会以为结论已持久化。
	if updateErr := s.candidates.Update(ctx, candidate); updateErr != nil {
		return ScreeningResult{}, updateErr
	}
	return result, nil
}

// resolveMarketStats 按候选解析结果推出的商品关键词读取已落库行情统计。
//
// 关键词是行情样本落库时的事实（使用者亲手搜的词），而类目是 AI 对原文的自由归类：
// 两者命名空间天然对不上，且类目粒度远粗于具体商品（「手机」的中位数不等于某款手机的售价），
// 因此校准一律按关键词进行，类目只用于展示与人工筛选。
//
// 按 screeningMarketKeywords 给出的拼写顺序逐个查询本地样本，命中第一个有样本的关键词即返回；
// 全部没有样本时返回零值统计，由 Screen 走「未校准」路径。
// userID 是候选归属用户；parsed 是候选解析结果；返回值依次是行情统计、命中的关键词与读取失败原因。
func (s *ScreeningService) resolveMarketStats(ctx context.Context, userID int64, parsed ParsedCandidate) (MarketStats, string, error) {
	// keyword 是当前尝试的关键词拼写。
	for _, keyword := range screeningMarketKeywords(parsed) {
		// stats、statsErr 保存该关键词的行情统计与读取失败原因；读取失败必须报错，不能静默降级为未校准。
		stats, statsErr := s.samples.StatsByKeyword(ctx, userID, keyword)
		if statsErr != nil {
			return MarketStats{}, "", statsErr
		}
		if stats.SampleCount > 0 {
			return stats, keyword, nil
		}
	}
	return MarketStats{}, "", nil
}

// screeningMarketKeywords 从解析结果推出用于查行情的关键词拼写，按可比性从强到弱排列。
//
// 只有型号能定位到具体商品，因此型号为空时直接返回空切片：只拿品牌去查会把同品牌所有商品
// 混成一个中位数，与按类目校准是同一个错误。品牌只用来收紧范围，不单独作为关键词。
// 多个拼写是为容忍使用者搜索时带不带空格：关键词在库里是精确匹配，猜错拼写只会查不到行情，
// 而行情读取是本地查询、不产生平台请求，因此多试几个拼写没有任何频率代价。
// parsed 是候选解析结果；返回值是最多 maxMarketStatsProbes 个关键词拼写。
func screeningMarketKeywords(parsed ParsedCandidate) []string {
	// model 是去除首尾空白后的型号；它是定位具体商品的最低要求。
	model := strings.TrimSpace(parsed.Model)
	if model == "" {
		return nil
	}
	// brand 是去除首尾空白后的品牌；为空时只按型号查。
	brand := strings.TrimSpace(parsed.Brand)
	if brand == "" {
		return []string{model}
	}
	// keywords 是带品牌的两种拼写加纯型号，按可比性从强到弱排列。
	keywords := []string{brand + " " + model, brand + model, model}
	return keywords[:min(len(keywords), maxMarketStatsProbes)]
}

// ScreeningEntry 把一条筛选结论与它所属的候选主键绑在一起。
//
// ScreeningResult 刻意不带主键（它是纯函数 Screen 的输出，形状不随调用方式变化），
// 因此批量结果一旦按日均毛利重排，调用方就再也对不回具体候选——排序丢主键就是这么来的。
// 本类型只做绑定，不改变 ScreeningResult 的任何字段，排序与展示都直接读 Result。
type ScreeningEntry struct {
	// CandidateID 是该结论所属的候选主键；调用方靠它把结论对应回具体候选。
	CandidateID int64
	// Result 是该候选的四层筛选结论与留痕，形状与单条筛选完全一致。
	Result ScreeningResult
}

// RankEntries 按「毛利 ÷ 压货天数」降序排列带主键的筛选条目。
//
// 排序口径与 RankResults 完全一致（可比较条目按日均毛利降序，不可比较条目一律置尾并保持原相对顺序），
// 但比较的是 Result.ProfitPerDayCents，因此重排后 CandidateID 仍随结论一起移动，不会丢失对应关系。
// entries 是待排序的条目切片；返回值是新切片，排序只作用于副本，不修改调用方传入的切片，nil 输入返回空切片。
func RankEntries(entries []ScreeningEntry) []ScreeningEntry {
	// ranked 是输入的浅拷贝，避免纯函数改写调用方数据。
	ranked := make([]ScreeningEntry, len(entries))
	copy(ranked, entries)
	// less 是稳定排序比较器：可比较条目按日均毛利降序，不可比较条目一律排在其后并保持原相对顺序。
	sort.SliceStable(ranked, func(left, right int) bool {
		// leftValue、rightValue 分别是左右条目的日均毛利；0 表示不可比较（无历史成交或压货天数未知）。
		leftValue, rightValue := ranked[left].Result.ProfitPerDayCents, ranked[right].Result.ProfitPerDayCents
		// leftComparable、rightComparable 分别表示左右条目是否可比较。
		leftComparable, rightComparable := leftValue != 0, rightValue != 0
		if leftComparable != rightComparable {
			return leftComparable
		}
		if !leftComparable {
			return false
		}
		return leftValue > rightValue
	})
	return ranked
}

// ScreenBatchEntries 逐条筛选候选并按日均毛利排序返回带主键的条目；任一候选不存在时立即返回错误。
//
// 与 ScreenBatch 的唯一差别是每条结论都带着候选主键，因此重排之后调用方仍能把结论对应回具体候选。
// 硬上限、遇错即停、幂等与「全程本地计算、零平台请求」等行为与 ScreenBatch 完全一致，不另开一套语义。
//
// 硬上限 maxScreenBatchCandidates 条，超出返回 ValidationError 且不触碰任何候选。
func (s *ScreeningService) ScreenBatchEntries(ctx context.Context, userID int64, candidateIDs []int64) ([]ScreeningEntry, error) {
	if len(candidateIDs) > maxScreenBatchCandidates {
		return nil, invalid(fmt.Sprintf("单批筛选最多 %d 条候选", maxScreenBatchCandidates))
	}
	// entries 保存按入参顺序筛选出的带主键条目；初始化为空切片，让「空批量」序列化为空数组而不是 null。
	entries := make([]ScreeningEntry, 0, len(candidateIDs))
	// candidateID 是当前待筛选的候选主键。
	for _, candidateID := range candidateIDs {
		// result、screenErr 保存单条筛选结论与失败原因。
		result, screenErr := s.ScreenCandidate(ctx, userID, candidateID)
		if screenErr != nil {
			return nil, screenErr
		}
		entries = append(entries, ScreeningEntry{CandidateID: candidateID, Result: result})
	}
	// 排序只作用于副本，不影响调用方传入的候选 id 顺序。
	return RankEntries(entries), nil
}

// ScreenBatch 逐条筛选候选并按日均毛利排序返回；任一候选不存在时立即返回错误。
//
// 遇到 ErrCandidateNotFound 立即中断而不是跳过：调用方给错了 id 时静默跳过会让人误以为
// 剩余候选都已被评估，错误必须暴露到调用方。
//
// 硬上限 maxScreenBatchCandidates 条，超出返回 ValidationError 且不触碰任何候选。
// 批量筛选会写回候选，对同一 id 重复筛选是幂等的：结论由同样的输入重新算出，不会累积副作用。
//
// 本方法返回的结论不带候选主键，重排后无法对应回具体候选，因此不对外暴露为 HTTP 用例；
// 需要按主键对应结论的调用方必须改用 ScreenBatchEntries。
func (s *ScreeningService) ScreenBatch(ctx context.Context, userID int64, candidateIDs []int64) ([]ScreeningResult, error) {
	if len(candidateIDs) > maxScreenBatchCandidates {
		return nil, invalid(fmt.Sprintf("单批筛选最多 %d 条候选", maxScreenBatchCandidates))
	}
	// results 保存按入参顺序筛选出的结论；初始化为空切片，让「空批量」序列化为空数组而不是 null。
	results := make([]ScreeningResult, 0, len(candidateIDs))
	// candidateID 是当前待筛选的候选主键。
	for _, candidateID := range candidateIDs {
		// result、screenErr 保存单条筛选结论与失败原因。
		result, screenErr := s.ScreenCandidate(ctx, userID, candidateID)
		if screenErr != nil {
			return nil, screenErr
		}
		results = append(results, result)
	}
	// 排序只作用于副本，不影响调用方传入的候选 id 顺序。
	return RankResults(results), nil
}

// screeningCandidateFrom 把选品池候选映射为四层筛选的输入。
//
// 标题优先用「品牌 + 型号」拼接：品牌黑名单与需资质关键词按标题匹配，
// 用解析出的品牌型号比用整段原文更准；两者都为空时回落到原文前 maxScreeningTitleRunes 个字符，保证标题非空。
// 描述固定用整段原文：虚拟与服务类关键词需要扫描卖家全部措辞，截断会漏判。
// 其余字段直接取自解析结果，本函数不做任何真伪或真实成色判断。
func screeningCandidateFrom(candidate Candidate) ScreeningCandidate {
	// parsed 是候选的解析结果；解析降级时各字段为零值。
	parsed := candidate.Parsed
	// title 是「品牌 + 型号」去空白后的拼接结果。
	title := strings.TrimSpace(parsed.Brand + " " + parsed.Model)
	if title == "" {
		title = clipCandidateRunes(candidate.RawText, maxScreeningTitleRunes)
	}
	return ScreeningCandidate{
		Title:            title,
		Description:      candidate.RawText,
		Category:         parsed.Category,
		Brand:            parsed.Brand,
		Model:            parsed.Model,
		Condition:        parsed.Condition,
		Accessories:      parsed.Accessories,
		AskPriceCents:    parsed.AskPriceCents,
		AskShippingCents: parsed.AskShippingCents,
		FreeShipping:     parsed.FreeShipping,
	}
}
