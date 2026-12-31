package resale

import (
	"context"
	"fmt"
	"math"
	"sort"
)

// GetBOCPDObservation 查询指定关键词的低频在线高斯 BOCPD 变点观察结果。
// ctx 控制查询取消；userID 必须大于 0；keyword TrimSpace 后须非空且不超过 60 个字符；
// minDropBps 须在 [500, 5000] 内（越界返回 *ValidationError）。只读 DB，0 AI、0 MTOP。
func (s *AdvancedModelsService) GetBOCPDObservation(ctx context.Context, userID int64, keyword string, minDropBps int) (BOCPDResult, error) {
	if userID <= 0 {
		return BOCPDResult{}, invalid("用户身份无效")
	}
	// normalizedKeyword 是 TrimSpace 并通过长度校验的行情关键词。
	normalizedKeyword, err := normalizeMarketKeyword(keyword)
	if err != nil {
		return BOCPDResult{}, err
	}
	if minDropBps < BOCPDMinAllowedDropBps || minDropBps > BOCPDMaxAllowedDropBps {
		return BOCPDResult{}, invalid("min_drop_bps 须在 500 到 5000 之间")
	}
	// totalBatches 是精确历史批次数；rows 是最近至多 60 批且已按旧到新排列的窗口。
	totalBatches, rows, err := s.store.GetDenoiseBatchSeries(ctx, userID, normalizedKeyword)
	if err != nil {
		return BOCPDResult{}, err
	}
	// medians 仅提取价格中位数序列，保持仓储提供的旧到新时间顺序。
	medians := make([]int64, 0, len(rows))
	// row 是当前去噪批次点，函数不修改其内容。
	for _, row := range rows {
		medians = append(medians, row.MedianCents)
	}
	// result 是纯计算结果，服务层随后补齐关键词、门限与窗口元信息。
	result := ComputeLowFrequencyBOCPD(medians, minDropBps)
	result.Keyword = normalizedKeyword
	result.MinDropBps = minDropBps
	result.TotalBatches = totalBatches
	result.WindowBatchLimit = BOCPDMaxWindowBatches
	result.RequiredBatches = BOCPDMinBatches
	return result, nil
}

// ComputeLowFrequencyBOCPD 在给定中位数序列上运行精确在线高斯 BOCPD 与 14 批参考中位数双门限判断（纯函数，不改入参）。
// mediansCents 为按时间从旧到新排列的去噪中位数（单位分，非正值会被过滤）；minDropBps 为最小跌幅门限（<=0 回退默认 1500）；
// 返回包含后验变点概率、参考与最新中位数、跌幅及告警状态的 BOCPDResult。
func ComputeLowFrequencyBOCPD(mediansCents []int64, minDropBps int) BOCPDResult {
	if minDropBps <= 0 {
		minDropBps = BOCPDDefaultMinDropBps
	}
	// xs 是过滤后的有效中位数序列，分配新切片确保输入顺序与内容不被修改。
	xs := make([]int64, 0, len(mediansCents))
	// medianCents 是当前待过滤中位数，非正值与超过业务金额上限的值不参与计算。
	for _, medianCents := range mediansCents {
		if medianCents > 0 && medianCents <= maxScreeningAmountCents {
			xs = append(xs, medianCents)
		}
	}
	// observedCount 是有效批次数，不足 15 批时不运行高斯状态更新。
	observedCount := len(xs)
	// result 预先填写服务层与纯函数一致的门限元信息，所有分支均返回完整字段。
	result := BOCPDResult{MinDropBps: minDropBps, ObservedBatches: observedCount, WindowBatchLimit: BOCPDMaxWindowBatches, RequiredBatches: BOCPDMinBatches}
	if observedCount < BOCPDMinBatches {
		result.Status = "insufficient_batches"
		if observedCount > 0 {
			result.LatestMedianCents = xs[observedCount-1]
		}
		result.Reason = fmt.Sprintf("有效去噪批次 %d 批，未满 %d 批，暂不做变点判断", observedCount, BOCPDMinBatches)
		return result
	}
	// differences 保存相邻有效批次的一阶差分，用于稳健估计噪声尺度。
	differences := make([]float64, 0, observedCount-1)
	// index 是当前观测下标，从第二批开始与前一批做差。
	for index := 1; index < observedCount; index++ {
		differences = append(differences, float64(xs[index]-xs[index-1]))
	}
	// medianDifference 是一阶差分的中位数，作为差分位置中心。
	medianDifference := advModelMedianFloat(differences)
	// absoluteDeviations 是差分相对中位数的绝对偏差序列。
	absoluteDeviations := make([]float64, 0, len(differences))
	// difference 是当前一阶差分。
	for _, difference := range differences {
		absoluteDeviations = append(absoluteDeviations, math.Abs(difference-medianDifference))
	}
	// mad 是差分绝对偏差的中位数，1.4826 将其换算为正态分布一致估计。
	mad := advModelMedianFloat(absoluteDeviations)
	// minSigma 防止平稳序列噪声估计过小，最低 100 分或最新价的 1%。
	minSigma := math.Max(100.0, 0.01*float64(xs[observedCount-1]))
	// sigma 是后续高斯观测模型使用的稳健噪声标准差，单位分。
	sigma := math.Max(1.4826*mad, minSigma)
	// sigma2 是固定已知观测方差。
	sigma2 := sigma * sigma
	// mu0 是均值先验中心；kappa0 是先验等效观测数；hazard 是每批发生变点的固定概率。
	mu0, kappa0, hazard := float64(xs[0]), 10.0, 1.0/20.0
	// logHazard、logGrowth 分别是变点与 run 增长路径的对数先验权重。
	logHazard, logGrowth := math.Log(hazard), math.Log(1.0-hazard)
	// logP、runLengths、sumX 是 run 后验状态的对数概率、观测数与观测值总和，初始仅含空 run。
	logP, runLengths, sumX := []float64{0}, []int{0}, []float64{0}
	// batchMedian 是旧到新序列中当前有效中位数。
	for _, batchMedian := range xs {
		// x 是当前观测的浮点分值。
		x := float64(batchMedian)
		// stateCount 是更新前的 run 状态数。
		stateCount := len(logP)
		// logLikelihoods 保存每个旧 run 状态对当前观测的对数预测似然。
		logLikelihoods := make([]float64, stateCount)
		// stateIndex 是当前旧 run 状态下标。
		for stateIndex := 0; stateIndex < stateCount; stateIndex++ {
			// denominatorCount 是先验等效观测数与当前 run 已读观测数之和。
			denominatorCount := kappa0 + float64(runLengths[stateIndex])
			// muJ 是正态先验与当前 run 观测共同得到的后验均值中心。
			muJ := (kappa0*mu0 + sumX[stateIndex]) / denominatorCount
			// predictiveVariance 是包含均值不确定性的当前观测预测方差。
			predictiveVariance := sigma2 * (1 + 1/denominatorCount)
			// delta 是当前观测相对该 run 后验均值的偏差。
			delta := x - muJ
			logLikelihoods[stateIndex] = -0.5 * (math.Log(2*math.Pi*predictiveVariance) + delta*delta/predictiveVariance)
		}
		// changePredictiveVariance 是新 run 仅使用均值先验时的预测方差，不继承旧 run 的观测数或充分统计量。
		changePredictiveVariance := sigma2 * (1 + 1/kappa0)
		// changeDelta 是当前观测相对新 run 先验均值的偏差。
		changeDelta := x - mu0
		// changeLogLikelihood 是变点后新 run 的先验预测似然；若复用旧 run 似然，最新点变点后验会恒等于 hazard，双门限永远无法触发。
		changeLogLikelihood := -0.5 * (math.Log(2*math.Pi*changePredictiveVariance) + changeDelta*changeDelta/changePredictiveVariance)
		// changeTerms 保存所有旧 run 在当前点发生变点后的未归一化对数权重。
		changeTerms := make([]float64, stateCount)
		// nextLogP、nextRunLengths、nextSumX 是加入当前观测后的新平行状态切片。
		nextLogP, nextRunLengths, nextSumX := make([]float64, stateCount+1), make([]int, stateCount+1), make([]float64, stateCount+1)
		// stateIndex 是当前旧 run 状态，用于同时生成变点合并槽和一对一增长槽。
		for stateIndex := 0; stateIndex < stateCount; stateIndex++ {
			changeTerms[stateIndex] = logP[stateIndex] + logHazard + changeLogLikelihood
			nextLogP[stateIndex+1] = logP[stateIndex] + logGrowth + logLikelihoods[stateIndex]
			nextRunLengths[stateIndex+1] = runLengths[stateIndex] + 1
			nextSumX[stateIndex+1] = sumX[stateIndex] + x
		}
		// 所有变点路径当前 run 都只含 x 一个观测，因此可精确合并充分统计量。
		nextLogP[0] = advModelLogSumExp(changeTerms)
		nextRunLengths[0], nextSumX[0] = 1, x
		// logZ 是全部新状态的归一化常数。
		logZ := advModelLogSumExp(nextLogP)
		if math.IsNaN(logZ) || math.IsInf(logZ, 0) {
			// uniformLogP 是异常数值状态下的均匀后验，防御性重置统计量且保持切片长度一致。
			uniformLogP := math.Log(1 / float64(stateCount+1))
			nextRunLengths, nextSumX = make([]int, stateCount+1), make([]float64, stateCount+1)
			// stateIndex 是需要重置为均匀概率的状态下标。
			for stateIndex := range nextLogP {
				nextLogP[stateIndex] = uniformLogP
			}
		} else {
			// stateIndex 是需要减去归一化常数的状态下标。
			for stateIndex := range nextLogP {
				nextLogP[stateIndex] -= logZ
			}
		}
		logP, runLengths, sumX = nextLogP, nextRunLengths, nextSumX
	}
	// changeProb 是恰在最新观测发生变点的后验概率，索引 0 始终为最新变点合并槽。
	changeProb := math.Exp(logP[0])
	// changeProbBps 是四舍五入并钳制到合法区间的概率万分比。
	changeProbBps := int64(math.Round(changeProb * 10000))
	changeProbBps = min(int64(10000), max(int64(0), changeProbBps))
	// referenceStart 排除最新一批，只保留之前最近至多 14 批作为参考窗口。
	referenceStart := max(0, observedCount-1-BOCPDReferenceBatchCount)
	// referenceMedian 是参考窗口中位数，偶数批时取中间两值均值后四舍五入。
	referenceMedian := int64(math.Round(advModelMedianCents(xs[referenceStart : observedCount-1])))
	// latestMedian 是最新有效批次中位数。
	latestMedian := xs[observedCount-1]
	// dropBps 是最新价相对参考中位数的跌幅，上涨时保留负值。
	dropBps := int64(math.Round(float64(referenceMedian-latestMedian) * 10000.0 / float64(referenceMedian)))
	result.ChangeProbBps = changeProbBps
	result.ReferenceMedianCents = referenceMedian
	result.LatestMedianCents = latestMedian
	result.DropBps = dropBps
	result.Alert = changeProbBps >= BOCPDChangeAlertProbBps && dropBps >= int64(minDropBps)
	if result.Alert {
		result.Status = "alert"
		result.Reason = fmt.Sprintf("最新批次较参考中位数下跌 %.2f%%，变点概率 %.2f%%，达到提醒阈值；请人工复核旧样本，系统不会自动清空样本",
			float64(dropBps)/100.0, float64(changeProbBps)/100.0)
	} else {
		result.Status = "normal"
		result.Reason = fmt.Sprintf("未达到变点概率与跌幅双门限（当前跌幅 %.2f%%，变点概率 %.2f%%），系统只读观察，不改动历史样本",
			float64(dropBps)/100.0, float64(changeProbBps)/100.0)
	}
	return result
}

// advModelMedianFloat 返回浮点序列中位数，排序在副本上进行，空序列防御性返回 0。
// values 是待统计序列；奇数长度取中值，偶数长度取中间两值均值。
func advModelMedianFloat(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	// ordered 是输入的独立副本，排序不会修改调用方切片。
	ordered := append([]float64(nil), values...)
	sort.Float64s(ordered)
	// middle 是有序序列的中间下标。
	middle := len(ordered) / 2
	if len(ordered)%2 == 1 {
		return ordered[middle]
	}
	return (ordered[middle-1] + ordered[middle]) / 2
}

// advModelMedianCents 返回整数价格序列的浮点中位数，供偶数窗口均值四舍五入使用。
// values 是单位分的价格序列；返回中位数值，不修改入参。
func advModelMedianCents(values []int64) float64 {
	// converted 是价格序列的浮点副本。
	converted := make([]float64, 0, len(values))
	// value 是当前待转换的价格分。
	for _, value := range values {
		converted = append(converted, float64(value))
	}
	return advModelMedianFloat(converted)
}

// advModelLogSumExp 以最大对数权重平移计算数值稳定的对数概率和，空输入返回负无穷。
// values 是未归一化对数权重；返回 log(sum(exp(values)))。
func advModelLogSumExp(values []float64) float64 {
	if len(values) == 0 {
		return math.Inf(-1)
	}
	// maxLogWeight 是最大对数权重，用于避免 exp 上溢。
	maxLogWeight := values[0]
	// value 是当前参与最大值比较的对数权重。
	for _, value := range values[1:] {
		if value > maxLogWeight {
			maxLogWeight = value
		}
	}
	// scaledSum 是平移后的概率和。
	scaledSum := 0.0
	// value 是当前参与指数求和的对数权重。
	for _, value := range values {
		scaledSum += math.Exp(value - maxLogWeight)
	}
	return maxLogWeight + math.Log(scaledSum)
}
