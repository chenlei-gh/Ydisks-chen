package resale

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// advModelReadonlyWarning 是所有进阶快照末尾固定披露的只读边界，防止结果被理解为自动改价或清样指令。
const advModelReadonlyWarning = "进阶模型当前为只读观察，不会自动修改 max_buy_price_cents 过滤、初始让价阶梯、商品售价、下架状态或清空行情样本"

// AdvancedModelsService 负责按 30 单硬门槛组装进阶统计模型只读快照，以及查询低频 BOCPD 观察。
// 本服务只读本地 DB，不发起任何平台请求、模型调用或业务写操作。
type AdvancedModelsService struct {
	// store 是进阶模型只读数据访问端口，必需非 nil。
	store AdvancedModelsStore
	// costs 是成本参数仓储，用于读取费率、默认运费与硬上限；必需非 nil。
	costs CostSettingsRepository
	// clockFn 返回当前 Unix 秒供 KM 右删失观测计算使用；为 nil 时回落 time.Now().Unix。
	clockFn func() int64
}

// NewAdvancedModelsService 构造进阶模型只读服务并校验必需端口。
// store、costs 必须非 nil；clockFn 为 nil 时回落 time.Now().Unix。
func NewAdvancedModelsService(store AdvancedModelsStore, costs CostSettingsRepository, clockFn func() int64) (*AdvancedModelsService, error) {
	if store == nil || costs == nil {
		return nil, errors.New("进阶模型存储或成本参数端口未装配")
	}
	if clockFn == nil {
		clockFn = time.Now().Unix
	}
	return &AdvancedModelsService{store: store, costs: costs, clockFn: clockFn}, nil
}

// GetAdvancedModelsSnapshot 返回当前用户 30 单门槛下的 JS、MVT、凯利只读快照。
// ctx 控制查询取消；userID 必须大于 0（否则返回 *ValidationError）；未达 30 笔未退货成交时三模型全 locked 且 Items 非 nil 空切片。
func (s *AdvancedModelsService) GetAdvancedModelsSnapshot(ctx context.Context, userID int64) (AdvancedModelsSnapshot, error) {
	if userID <= 0 {
		return AdvancedModelsSnapshot{}, invalid("用户身份无效")
	}
	// unreturnedSales 是该用户未退货成交总数，决定全部进阶观察是否解锁。
	unreturnedSales, err := s.store.CountUnreturnedSales(ctx, userID)
	if err != nil {
		return AdvancedModelsSnapshot{}, err
	}
	if unreturnedSales < AdvancedModelMinUnreturnedSales {
		// lockedReason 明确当前样本量与 30 笔解锁条件，三个模型共享同一门槛说明。
		lockedReason := fmt.Sprintf("未退货成交仅 %d 笔，满 30 笔后解锁进阶模型观察", unreturnedSales)
		return AdvancedModelsSnapshot{
			UnreturnedSales: unreturnedSales, RequiredSales: AdvancedModelMinUnreturnedSales,
			GateReached: false, Truncated: false, Warnings: []string{advModelReadonlyWarning},
			JamesStein: JSModelResult{Status: "locked", Reason: lockedReason, Items: []JSCategoryItem{}},
			MVT:        MVTModelResult{Status: "locked", Reason: lockedReason, SwitchCostCents: 0, Items: []MVTSignalItem{}},
			Kelly:      KellyModelResult{Status: "locked", Reason: lockedReason, HardCapCents: 0, HardCapConfigured: false, Items: []KellyCategoryItem{}},
		}, nil
	}
	// nowUnix 是本次 KM 右删失与在售压货天数的统一统计时刻。
	nowUnix := s.clockFn()
	// settings 提供费率、默认卖出运费和凯利硬上限；未保存成本设置时使用零值默认。
	settings, err := s.costs.GetCostSettings(ctx, userID)
	if errors.Is(err, ErrCostSettingsNotFound) {
		settings = CostSettings{UserID: userID}
	} else if err != nil {
		return AdvancedModelsSnapshot{}, err
	}
	// kmRows 是已售与右删失两个分支各自的 capped 流动性观测。
	kmRows, err := s.store.ListLiquidityObservations(ctx, userID, nowUnix)
	if err != nil {
		return AdvancedModelsSnapshot{}, err
	}
	// concessionRows 是品类让幅样本；totalAllSales 是该用户含退货的全部成交行数。
	concessionRows, totalAllSales, err := s.store.ListCategoryConcessionSamples(ctx, userID, AdvancedModelConcessionSampleLimit)
	if err != nil {
		return AdvancedModelsSnapshot{}, err
	}
	// profitRows 是 MVT 与凯利共享的未退货资金利润样本。
	profitRows, err := s.store.ListSoldProfitSamples(ctx, userID, AdvancedModelProfitSampleLimit)
	if err != nil {
		return AdvancedModelsSnapshot{}, err
	}
	// listedRows 是上架最早的在售候选；totalListed 是全部在售候选总数。
	listedRows, totalListed, err := s.store.ListListedCandidatesForMVT(ctx, userID, nowUnix, AdvancedModelListedCandidateLimit)
	if err != nil {
		return AdvancedModelsSnapshot{}, err
	}
	// truncated 表示任一明细窗口命中读取上限，提醒用户模型并非全量历史计算。
	truncated := (len(concessionRows) == AdvancedModelConcessionSampleLimit && totalAllSales > int64(AdvancedModelConcessionSampleLimit)) ||
		len(profitRows) == AdvancedModelProfitSampleLimit || int64(len(listedRows)) < totalListed
	// warnings 按未分类、KM 窗口、明细截断、只读声明的固定顺序累积。
	warnings := make([]string, 0, 4)
	// hasEmptyCategory 表示让幅样本中是否存在 TrimSpace 后为空的类目。
	hasEmptyCategory := false
	// sample 是当前检查类目的成交让幅样本，只读取不修改。
	for _, sample := range concessionRows {
		if strings.TrimSpace(sample.Category) == "" {
			hasEmptyCategory = true
			break
		}
	}
	if hasEmptyCategory {
		warnings = append(warnings, "部分成交缺少类目，未纳入品类级收缩与仓位分组")
	}
	// soldObservations、censoredObservations 分别统计 KM 已售与右删失分支是否达到 500 条窗口边界。
	soldObservations, censoredObservations := 0, 0
	// row 是当前 KM 观测，已售与删失分别计数。
	for _, row := range kmRows {
		if row.Censored {
			censoredObservations++
		} else {
			soldObservations++
		}
	}
	if int64(soldObservations) >= AdvancedModelLiquidityBranchLimit || int64(censoredObservations) >= AdvancedModelLiquidityBranchLimit {
		warnings = append(warnings, "周转观测取自最近最多 500 笔已售及 500 条右删失观测，非全量历史")
	}
	if truncated {
		warnings = append(warnings, "部分明细样本已达单次读取上限，模型结果基于已截取样本计算")
	}
	warnings = append(warnings, advModelReadonlyWarning)
	return AdvancedModelsSnapshot{
		UnreturnedSales: unreturnedSales, RequiredSales: AdvancedModelMinUnreturnedSales,
		GateReached: true, Truncated: truncated, Warnings: warnings,
		JamesStein: ComputeCategoryJSObservations(concessionRows, kmRows),
		MVT:        ComputeMVTSignals(nowUnix, kmRows, profitRows, listedRows, settings),
		Kelly:      ComputeFractionalKelly(profitRows, settings),
	}, nil
}

// advModelJSGroup 聚合一个非空类目的全部成交计数、退货计数与有效让幅观测。
type advModelJSGroup struct {
	// category 是 TrimSpace 后的分组键，保证首尾空白不同写法归为一组。
	category string
	// totalSales 是该组全部样本行数，包含退货和无效金额行。
	totalSales int64
	// returnedCount 是该组已标记退货的成交行数。
	returnedCount int64
	// concessions 是有效成交相对期望价的让幅万分比，允许为负。
	concessions []float64
}

// ComputeCategoryJSObservations 计算品类让幅的经验贝叶斯正部 James-Stein 收缩与 KM 辅助字段（纯函数，不门控、不改入参）。
// samples 是成交让幅样本；kmRows 是流动性观测；返回按类目字典序排列的 JSModelResult（Items 恒非 nil）。
func ComputeCategoryJSObservations(samples []CategorySaleSample, kmRows []LiquidityRow) JSModelResult {
	// groups 以归一类目为键保存聚合，指针值避免频繁复制可变观测切片。
	groups := make(map[string]*advModelJSGroup)
	// sample 是当前成交样本；函数只读取其字段，不改写调用方切片。
	for _, sample := range samples {
		// category 是 TrimSpace 后的类目键，空类目不参与品类级收缩。
		category := strings.TrimSpace(sample.Category)
		if category == "" {
			continue
		}
		// group 是当前类目的聚合；首次出现时创建非 nil 让幅切片。
		group := groups[category]
		if group == nil {
			group = &advModelJSGroup{category: category, concessions: []float64{}}
			groups[category] = group
		}
		group.totalSales++
		if sample.Returned {
			group.returnedCount++
		}
		if sample.ExpectedPriceCents > 0 && sample.ExpectedPriceCents <= maxScreeningAmountCents &&
			sample.AmountCents > 0 && sample.AmountCents <= maxScreeningAmountCents {
			// concession 是实际成交相对期望价的让幅，负值保留高于期望价成交的事实。
			concession := (float64(sample.ExpectedPriceCents) - float64(sample.AmountCents)) * 10000.0 / float64(sample.ExpectedPriceCents)
			group.concessions = append(group.concessions, concession)
		}
	}
	// keys 只收集至少一条有效让幅的类目，并排序保证输出稳定。
	keys := make([]string, 0, len(groups))
	// category 是当前候选类目键。
	for category, group := range groups {
		if len(group.concessions) > 0 {
			keys = append(keys, category)
		}
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		return JSModelResult{Status: "insufficient_category_samples", Reason: "暂无同时具备有效成交价与期望价的非空类目成交样本", Items: []JSCategoryItem{}}
	}
	if len(keys) == 1 {
		// group 是唯一有效类目；K=1 时没有类目间先验，只展示原始让幅。
		group := groups[keys[0]]
		// rawMean 是该组有效让幅的算术平均值。
		rawMean := advModelMean(group.concessions)
		// rawBps 是四舍五入后的原始让幅，收缩值必须与其完全相等。
		rawBps := int64(math.Round(rawMean))
		return JSModelResult{
			Status: "insufficient_categories", Reason: "有效让幅类目不足 2 个，无法估计类目间先验分布，展示原始让幅",
			Items: []JSCategoryItem{advModelJSItem(group, rawBps, rawBps, kmRows)},
		}
	}
	// means、variances 分别保存每组让幅均值与样本方差，键与 keys 一致。
	means, variances := make(map[string]float64, len(keys)), make(map[string]float64, len(keys))
	// ssWithin 汇总组内离差平方和；dfPool 汇总各组 n-1 自由度。
	ssWithin, dfPool := 0.0, 0
	// category 是正在计算组内统计量的类目键。
	for _, category := range keys {
		// concessions 是当前组的有效让幅观测。
		concessions := groups[category].concessions
		// mean 是当前组让幅均值。
		mean := advModelMean(concessions)
		means[category] = mean
		// sumSquares 是当前组相对均值的离差平方和。
		sumSquares := 0.0
		// concession 是当前组的一条让幅观测。
		for _, concession := range concessions {
			// delta 是单条观测相对组均值的偏差。
			delta := concession - mean
			sumSquares += delta * delta
		}
		if len(concessions) >= 2 {
			variances[category] = sumSquares / float64(len(concessions)-1)
			ssWithin += sumSquares
			dfPool += len(concessions) - 1
		} else {
			variances[category] = 0
		}
	}
	// pooledVariance 是合并组内方差；全同值或无可用自由度时使用 1.0 下限防除零。
	pooledVariance := 1.0
	if dfPool > 0 && ssWithin/float64(dfPool) > 0 {
		pooledVariance = ssWithin / float64(dfPool)
	}
	// samplingVariances 保存每组均值的抽样方差，最低为 1.0 bps²。
	samplingVariances := make(map[string]float64, len(keys))
	// varianceBarSum 是抽样方差之和；precisionSum 与 weightedMeanSum 用于精度加权先验均值。
	varianceBarSum, precisionSum, weightedMeanSum := 0.0, 0.0, 0.0
	// category 是正在计算抽样方差与精度权重的类目键。
	for _, category := range keys {
		// group 是当前组，单样本组直接采用合并组内方差。
		group := groups[category]
		if len(group.concessions) == 1 {
			variances[category] = pooledVariance
		}
		// samplingVariance 是组均值方差，至少为 1.0 防止无限精度权重。
		samplingVariance := math.Max(variances[category]/float64(len(group.concessions)), 1.0)
		samplingVariances[category] = samplingVariance
		varianceBarSum += samplingVariance
		precisionSum += 1.0 / samplingVariance
		weightedMeanSum += means[category] / samplingVariance
	}
	// varianceBar 是各组抽样方差的算术平均；priorMean 是精度加权的类目间先验均值。
	varianceBar, priorMean := varianceBarSum/float64(len(keys)), weightedMeanSum/precisionSum
	// betweenQ 按路线图定义汇总各组均值相对先验均值的离差平方。
	betweenQ := 0.0
	// category 是当前参与组间离差计算的类目键。
	for _, category := range keys {
		// delta 是组均值与精度加权先验均值的偏差。
		delta := means[category] - priorMean
		betweenQ += delta * delta
	}
	// shrinkWeight 是正部 James-Stein 收缩权重，Q 极小时保持 0 防止数值放大。
	shrinkWeight := 0.0
	if betweenQ > 1e-12 {
		shrinkWeight = math.Min(1.0, math.Max(0.0, float64(len(keys)-3)*varianceBar/betweenQ))
	}
	// items 按已排序类目生成最终收缩结果，容量一次分配避免重复扩容。
	items := make([]JSCategoryItem, 0, len(keys))
	// category 是当前输出类目键。
	for _, category := range keys {
		// group 是当前类目的全部聚合计数与有效让幅观测。
		group := groups[category]
		// rawMean 是当前组未做类目间收缩的让幅均值。
		rawMean := means[category]
		// shrunkMean 是按统一正部权重向精度加权先验收缩后的均值。
		shrunkMean := (1.0-shrinkWeight)*rawMean + shrinkWeight*priorMean
		items = append(items, advModelJSItem(group, int64(math.Round(rawMean)), int64(math.Round(shrunkMean)), kmRows))
	}
	return JSModelResult{
		Status: "ready", Reason: "正部 James-Stein 收缩已按组间精度加权计算",
		ShrinkWeightBps: int64(math.Round(shrinkWeight * 10000)), PriorMeanConcessionBps: int64(math.Round(priorMean)), Items: items,
	}
}

// advModelMean 计算非空浮点观测的算术平均值，空调用防御性返回 0。
// values 是待平均的观测；返回算术平均值，不修改入参。
func advModelMean(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	// sum 是全部观测之和。
	sum := 0.0
	// value 是当前参与求和的观测。
	for _, value := range values {
		sum += value
	}
	return sum / float64(len(values))
}

// advModelJSItem 将组内计数、让幅结果与 KM 字段组装为单行 JS 观察。
// group 是品类聚合；rawBps 与 shrunkBps 分别为原始与收缩让幅；kmRows 提供流动性观测。
func advModelJSItem(group *advModelJSGroup, rawBps, shrunkBps int64, kmRows []LiquidityRow) JSCategoryItem {
	// survival 是同一 TrimSpace 类目的 KM 生存统计，整数结果在 DTO 边界转为 int64。
	survival := liquiditySurvivalByCategory(kmRows, group.category)
	return JSCategoryItem{
		Category: group.category, SampleCount: len(group.concessions), TotalSales: group.totalSales,
		RawConcessionBps: rawBps, ShrunkConcessionBps: shrunkBps,
		ReturnRateBps:    int64(math.Round(float64(group.returnedCount) * 10000 / float64(group.totalSales))),
		MedianDaysToSell: int64(survival.MedianDaysToSell), MedianReached: survival.MedianReached,
		SellProb30DaysBps: int64(survival.SellProb30DaysBps),
	}
}

// ComputeMVTSignals 计算边际价值止损（出清再投资 vs 继续持有 7 日）信号（纯函数，不门控、不改入参）。
// nowUnix 为当前 Unix 秒；kmRows 为流动性观测；profitSamples 为未退货利润样本；listed 为在售候选；settings 为成本设置；返回 MVTModelResult（Items 恒非 nil）。
func ComputeMVTSignals(nowUnix int64, kmRows []LiquidityRow, profitSamples []SoldProfitSample, listed []ListedCandidateRow, settings CostSettings) MVTModelResult {
	// result 预先初始化非 nil 明细，所有样本不足分支都返回空切片。
	result := MVTModelResult{Items: []MVTSignalItem{}}
	// holdSecondsSum 与 turnoverCount 分别累计有效已售耗时秒数和观测条数。
	holdSecondsSum, turnoverCount := int64(0), 0
	// row 是当前 KM 观测，只纳入非删失且耗时为正的实际售出事件。
	for _, row := range kmRows {
		if !row.Censored && row.ElapsedSeconds > 0 {
			holdSecondsSum += row.ElapsedSeconds
			turnoverCount++
		}
	}
	if turnoverCount == 0 {
		result.Status = "insufficient_turnover"
		result.Reason = "暂无未退货成交的有效持有耗时观测，无法计算全店资金周转率"
		return result
	}
	// avgHoldSeconds 是全店已售样本平均持有秒数，后续日收益换算保留浮点精度。
	avgHoldSeconds := float64(holdSecondsSum) / float64(turnoverCount)
	result.AvgHoldSeconds = int64(math.Round(avgHoldSeconds))
	result.TurnoverSampleCount = turnoverCount
	// netSum、capitalSum、capitalCount 分别累计有效样本预估净利、买入资金与样本条数，金额单位分。
	netSum, capitalSum, capitalCount := int64(0), int64(0), 0
	// sample 是当前未退货利润样本，资金非正的样本不进入基准收益计算。
	for _, sample := range profitSamples {
		// capital 是买入价与买入运费之和，表示该笔成交实际占用的资金。
		capital := sample.BuyPriceCents + sample.BuyShippingCents
		if capital <= 0 {
			continue
		}
		// profit 是复用统一利润口径计算的样本净利，默认卖出运费只在原值为 0 时兜底。
		profit := CalculateProfit(ProfitInput{
			SaleAmountCents: sample.AmountCents, BuyPriceCents: sample.BuyPriceCents, BuyShippingCents: sample.BuyShippingCents,
			SellShippingCents: advModelEffectiveSellShip(sample.SellShippingCents, settings),
			PlatformFeeBps:    settings.PlatformFeeBps, ReturnLossBps: settings.ReturnLossBps, ActualLossCents: 0,
		})
		netSum += profit.EstimatedNetCents
		capitalSum += capital
		capitalCount++
	}
	result.ProfitSampleCount = capitalCount
	if capitalCount == 0 || capitalSum <= 0 {
		result.Status = "insufficient_turnover"
		result.Reason = "缺少有效买入资金成本样本，无法计算资金日收益率基准"
		return result
	}
	// avgCapital、avgNet 分别是有效样本的平均占用资金与平均预估净利，单位分。
	avgCapital, avgNet := float64(capitalSum)/float64(capitalCount), float64(netSum)/float64(capitalCount)
	// shopDailyReturnBps 按平均持有期换算全店资金日收益率，允许负值如实进入再投资估算。
	shopDailyReturnBps := int64(math.Round((avgNet / avgCapital) * (float64(secondsPerDay) / avgHoldSeconds) * 10000.0))
	result.Status = "ready"
	result.ShopDailyReturnBps = shopDailyReturnBps
	result.SwitchCostCents = AdvancedModelMVTDefaultSwitchCostCents
	// item 是当前在售候选，服务层已限制最多 50 条，纯函数只顺序处理内存切片。
	for _, item := range listed {
		// pressureDays 是上架整天数，当前时间早于上架时间时防御性归 0。
		pressureDays := 0
		if nowUnix >= item.ListedAtUnix {
			pressureDays = int(floorDivide(nowUnix-item.ListedAtUnix, secondsPerDay))
		}
		// category 是 TrimSpace 后的 KM 匹配类目；空类目不伪造售出概率。
		category := strings.TrimSpace(item.Category)
		// km7dBps 是该类目 7 日累计售出概率，无类目或无观测时为 0。
		km7dBps := int64(0)
		if category != "" {
			km7dBps = int64(liquiditySurvivalByCategory(kmRows, category).SellProb7DaysBps)
		}
		// clearPrice 优先采用成本保护底价，未配置时回退期望价。
		clearPrice := item.FloorPriceCents
		if clearPrice <= 0 {
			clearPrice = item.ExpectedPriceCents
		}
		// reinvestCapital 是出清后可再投入资金，买入资金未知时回退出清价。
		reinvestCapital := item.BuyPriceCents + item.BuyShippingCents
		if reinvestCapital <= 0 {
			reinvestCapital = clearPrice
		}
		if reinvestCapital <= 0 {
			reinvestCapital = 0
		}
		// signal 先填身份、截断标题、压货天数和 KM 概率，金额字段随后按出清价可用性计算。
		signal := MVTSignalItem{
			PurchaseID: item.PurchaseID, Title: clipVisionRunes(strings.TrimSpace(item.Title), 80), Category: category,
			PressureDays: pressureDays, KM7DaySellProbBps: km7dBps,
		}
		if clearPrice <= 0 {
			signal.Action = "hold"
			signal.Reason = "缺少有效底价与期望价，无法估算出清回款，建议保留观察"
			result.Items = append(result.Items, signal)
			continue
		}
		signal.ClearPriceCents = clearPrice
		// effectiveSellShip 是当前候选实际使用的卖出运费，0 时才采用默认运费。
		effectiveSellShip := advModelEffectiveSellShip(item.SellShippingCents, settings)
		// clearProfit 是按出清价立即成交后的预估净回款。
		clearProfit := CalculateProfit(ProfitInput{
			SaleAmountCents: clearPrice, BuyPriceCents: item.BuyPriceCents, BuyShippingCents: item.BuyShippingCents,
			SellShippingCents: effectiveSellShip, PlatformFeeBps: settings.PlatformFeeBps, ReturnLossBps: settings.ReturnLossBps,
		})
		signal.ClearProceedsCents = clearProfit.EstimatedNetCents
		// expectedPrice 是继续持有时的期望成交价，缺失时退回已确定的出清价。
		expectedPrice := item.ExpectedPriceCents
		if expectedPrice <= 0 {
			expectedPrice = clearPrice
		}
		// expectedProfit 是继续持有并按期望价成交后的预估净利。
		expectedProfit := CalculateProfit(ProfitInput{
			SaleAmountCents: expectedPrice, BuyPriceCents: item.BuyPriceCents, BuyShippingCents: item.BuyShippingCents,
			SellShippingCents: effectiveSellShip, PlatformFeeBps: settings.PlatformFeeBps, ReturnLossBps: settings.ReturnLossBps,
		})
		signal.ExpectedNetCents = expectedProfit.EstimatedNetCents
		signal.ExpectedHold7dProfitCents = int64(math.Round(float64(signal.ExpectedNetCents) * (float64(km7dBps) / 10000.0)))
		signal.LiquidateReinvest7dGainCents = int64(math.Round(float64(reinvestCapital)*(float64(shopDailyReturnBps)/10000.0)*float64(AdvancedModelMVTHorizonDays))) - AdvancedModelMVTDefaultSwitchCostCents
		signal.MarginalAdvantageCents = signal.LiquidateReinvest7dGainCents - signal.ExpectedHold7dProfitCents
		if signal.MarginalAdvantageCents > 0 {
			signal.Action = "liquidate"
			signal.Reason = fmt.Sprintf("出清再投资扣除切换成本后，比继续持有 7 日期望多 %s 元，建议人工复核出清", FormatCents(signal.MarginalAdvantageCents))
		} else {
			signal.Action = "hold"
			signal.Reason = fmt.Sprintf("继续持有 7 日期望收益不低于出清再投资净收益，边际差额 %s 元，建议保留观察", FormatCents(signal.MarginalAdvantageCents))
		}
		result.Items = append(result.Items, signal)
	}
	return result
}

// advModelEffectiveSellShip 应用默认卖出运费兜底规则，非零原值（包括异常负值）保持原样供统一利润口径处理。
// sellShippingCents 是样本卖出运费；settings 提供默认运费；返回实际参与利润计算的运费分。
func advModelEffectiveSellShip(sellShippingCents int64, settings CostSettings) int64 {
	if sellShippingCents != 0 {
		return sellShippingCents
	}
	return max(int64(0), settings.DefaultSellShippingCents)
}

// ComputeFractionalKelly 计算各品类 0.25 分数凯利仓位比例与建议单笔硬上限（纯函数，不门控、不改入参）。
// profitSamples 为未退货利润样本；settings 为成本设置；返回 KellyModelResult（Items 恒非 nil，FractionKellyBps 封顶 2500）。
func ComputeFractionalKelly(profitSamples []SoldProfitSample, settings CostSettings) KellyModelResult {
	// hardCap 是用户已配置的正数单笔买入硬上限，非正配置统一视为未配置。
	hardCap := settings.MaxBuyPriceCents
	if hardCap <= 0 {
		hardCap = 0
	}
	// result 先保存硬上限事实与非 nil 明细，是否存在 ready 品类随后决定顶层状态。
	result := KellyModelResult{HardCapConfigured: hardCap > 0, HardCapCents: hardCap, Items: []KellyCategoryItem{}}
	// returnsByCategory 以 TrimSpace 类目分组保存有效单笔资金收益率。
	returnsByCategory := make(map[string][]float64)
	// sample 是当前利润样本；空类目和非正买入资金不参与凯利分组。
	for _, sample := range profitSamples {
		// category 是归一类目键，首尾空白不同写法归为一组。
		category := strings.TrimSpace(sample.Category)
		// capital 是该笔成交的买入资金占用，必须为正才能计算收益率。
		capital := sample.BuyPriceCents + sample.BuyShippingCents
		if category == "" || capital <= 0 {
			continue
		}
		// profit 使用与 MVT 相同的净利口径，保证资金模型之间不存在第二套费用算法。
		profit := CalculateProfit(ProfitInput{
			SaleAmountCents: sample.AmountCents, BuyPriceCents: sample.BuyPriceCents, BuyShippingCents: sample.BuyShippingCents,
			SellShippingCents: advModelEffectiveSellShip(sample.SellShippingCents, settings),
			PlatformFeeBps:    settings.PlatformFeeBps, ReturnLossBps: settings.ReturnLossBps, ActualLossCents: 0,
		})
		// sampleReturn 是单笔预估净利相对买入资金的无量纲收益率。
		sampleReturn := float64(profit.EstimatedNetCents) / float64(capital)
		returnsByCategory[category] = append(returnsByCategory[category], sampleReturn)
	}
	// categories 是有效类目键，排序保证输出稳定。
	categories := make([]string, 0, len(returnsByCategory))
	// category 是当前待收集类目键。
	for category := range returnsByCategory {
		categories = append(categories, category)
	}
	sort.Strings(categories)
	// hasReadyCategory 标记是否至少一个品类具有不少于两笔有效资金样本。
	hasReadyCategory := false
	// category 是当前输出凯利观察的类目键。
	for _, category := range categories {
		// returns 是当前品类的单笔收益率序列。
		returns := returnsByCategory[category]
		if len(returns) < 2 {
			result.Items = append(result.Items, KellyCategoryItem{
				Category: category, Status: "insufficient_category_samples", SampleCount: len(returns),
				HardCapCents: hardCap, SuggestedCapCents: hardCap, Reason: "该品类有效资金样本不足 2 笔，不压低既有硬上限",
			})
			continue
		}
		hasReadyCategory = true
		// mu 是该品类单笔收益率的算术平均值。
		mu := advModelMean(returns)
		// squaredDeviationSum 是样本收益率相对均值的离差平方和。
		squaredDeviationSum := 0.0
		// sampleReturn 是当前参与方差计算的单笔收益率。
		for _, sampleReturn := range returns {
			// delta 是单笔收益率相对品类均值的偏差。
			delta := sampleReturn - mu
			squaredDeviationSum += delta * delta
		}
		// variance 是 n-1 自由度的样本方差，低样本量下避免低估不确定性。
		variance := squaredDeviationSum / float64(len(returns)-1)
		// varEff 使用 0.0025 方差下限，对应收益率标准差下限 5%。
		varEff := math.Max(variance, advancedModelKellyMinVariance)
		// fFull 是正期望收益相对有效方差的全凯利仓位比例，负值夹到 0 表示不做负向杠杆仓位。
		fFull := math.Max(0.0, mu/varEff)
		// fFrac 取 0.25 倍分数凯利比例并封顶在 25%，下限保持 0 防负仓位。
		fFrac := math.Min(0.25, math.Max(0.0, 0.25*fFull))
		// item 是该品类的凯利比例观察，硬上限字段逐行重复便于前端表格直接读取。
		item := KellyCategoryItem{
			Category: category, Status: "ready", SampleCount: len(returns),
			MeanReturnBps: int64(math.Round(mu * 10000)), VolatilityBps: int64(math.Round(math.Sqrt(varEff) * 10000)),
			FractionKellyBps: int64(math.Round(fFrac * 10000)), HardCapCents: hardCap,
		}
		if hardCap > 0 {
			item.SuggestedCapCents = int64(math.Round(float64(hardCap) * fFrac))
			item.Reason = "按分数凯利比例给出单笔仓位观察，建议值不超过既有硬上限"
		} else {
			item.Reason = "未配置单笔硬上限 max_buy_price_cents，仅展示凯利比例观察值"
		}
		result.Items = append(result.Items, item)
	}
	if hasReadyCategory {
		result.Status = "ready"
	} else {
		result.Status = "insufficient_category_samples"
		result.Reason = "各品类有效资金样本均不足 2 笔，暂不给出凯利仓位上限"
	}
	return result
}
