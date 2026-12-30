package resale

import (
	"slices"
)

// 单批样本共形保守区间的固定阈值。
// 全部用整数表达：样本数、相对区间宽度与分位水平都是写死常量，改动必须同时改测试。
const (
	// conformalMinValidSamples 是给出区间所需的最小有效样本数。
	// 低于该条数时经验分位几乎没有覆盖保证，直接拒答比给一个看似精确的区间更诚实。
	conformalMinValidSamples = 8
	// conformalLowerQuantilePercent 是保守下界取的经验分位水平（百分比）。
	// 取 10 而不是 25：选品估价与残值保底只采信下界，越低的分位越保守。
	conformalLowerQuantilePercent = 10
	// conformalUpperQuantilePercent 是上界取的经验分位水平（百分比）。
	// 上界只用于展示区间宽度与相对宽度判断，不参与任何保底计算。
	conformalUpperQuantilePercent = 90
	// conformalMaxRelativeWidthBps 是可接受的最大相对区间宽度，单位为万分比。
	// 区间过宽说明这批在售价彼此差异极大（同款不同成色/配件混在一起），此时给下界会误导使用者，按低置信拒答。
	conformalMaxRelativeWidthBps = 8000
)

// 共形保守区间的确定性结论取值。
const (
	// ConformalStatusOK 表示样本量与区间宽度都满足门限，可以采信下界。
	ConformalStatusOK = "ok"
	// ConformalStatusInsufficient 表示有效样本不足，拒绝给出区间。
	ConformalStatusInsufficient = "insufficient"
	// ConformalStatusLowConfidence 表示区间相对宽度过大，按低置信拒答。
	ConformalStatusLowConfidence = "low_confidence"
	// ConformalStatusAllNoise 表示剔除噪声后没有任何有效样本，确定性拒答。
	ConformalStatusAllNoise = "all_noise"
)

// ConformalPriceBand 是单批有限样本的经验分位区间结果。
//
// 方法边界（必须随结果一起展示给使用者，不得在文案里省略）：
// 这是「单批有限样本经验分位近似」——只对本次已落库的这一批在售价做最近秩分位，
// 不是时间序列共形预测，不是在线共形，也不是 COAD（arXiv:2405.07038）原算法。
// 样本来自同一次手动单页搜索的整批替换结果，因此不存在跨批分布漂移校正。
type ConformalPriceBand struct {
	// Status 是确定性结论取值；只有 ConformalStatusOK 时 LowerCents 与 UpperCents 才有意义。
	Status string
	// ValidSamples 是参与分位计算的有效样本条数（价格为正且未被剔除）。
	ValidSamples int
	// LowerCents 是保守下界，单位为分；非 OK 状态时为 0。
	// 选品保守估价与残值保底只允许采信该值。
	LowerCents int64
	// UpperCents 是上界，单位为分；非 OK 状态时为 0。仅用于展示与宽度判断，不参与保底。
	UpperCents int64
	// MedianCents 是同一批有效样本的中位数，单位为分；非 OK 状态时为 0。口径与行情统计一致。
	MedianCents int64
	// RelativeWidthBps 是区间相对宽度，单位为万分比，按 (上界 − 下界) ÷ 中位数 向下取整。
	// 中位数为 0 时该字段为 0，调用方不得把它当成「宽度为零」。
	RelativeWidthBps int
	// Reason 是拒答时的中文原因；OK 状态时为空串。
	Reason string
}

// ComputeConformalPriceBand 用单批有限样本计算保守经验分位区间。
//
// 分位口径与存储层行情统计完全一致（internal/db/resale_market.go 的 buildResaleMarketStats）：
// 样本升序排序后，用最近秩 (count−1)×p/100 整数向下取整到已有样本下标，
// 不外推、不线性插值、不使用浮点。三方言与存储层因此给出逐位相同的结果。
//
// prices 是本次参与计算的在售价（单位为分）。函数先把价格为正的样本拷入内部切片再排序，
// **不修改入参切片**，调用方可以安全复用入参顺序。
// 非正价格没有业务含义（平台未给出或畸形），直接排除且不计入 ValidSamples。
//
// 返回值永不返回错误：样本不足、区间过宽、中位数异常与全噪声都是确定性拒答结论，
// 由调用方按 Status 渲染固定中文文案，而不是当成异常上抛。
func ComputeConformalPriceBand(prices []int64) ConformalPriceBand {
	// valid 是价格为正的有效样本；非正价格没有业务含义（平台未给出或畸形），直接排除而不是当成 0 参与分位。
	valid := make([]int64, 0, len(prices))
	// priceCents 是当前遍历的在售价。
	for _, priceCents := range prices {
		if priceCents > 0 {
			valid = append(valid, priceCents)
		}
	}
	// count 是有效样本条数。
	count := len(valid)
	if count == 0 {
		return ConformalPriceBand{
			Status: ConformalStatusAllNoise,
			Reason: "剔除噪声后没有有效在售价样本，无法给出保守区间",
		}
	}
	if count < conformalMinValidSamples {
		return ConformalPriceBand{
			Status:       ConformalStatusInsufficient,
			ValidSamples: count,
			Reason:       "有效样本不足，经验分位没有覆盖保证，拒绝给出保守区间",
		}
	}

	slices.Sort(valid)
	// lowerCents 是最近秩下界，单位为分；选品保守估价与残值保底只允许采信它。
	lowerCents := valid[nearestRankIndex(count, conformalLowerQuantilePercent)]
	// upperCents 是最近秩上界，单位为分；只用于展示与宽度判断，不参与保底。
	upperCents := valid[nearestRankIndex(count, conformalUpperQuantilePercent)]
	// 安全上限：相对宽度要乘以万分比基数，金额超出 maxScreeningAmountCents 时会溢出回绕成负数，
	// 进而被误判为「区间很窄」。因此只要参与分位与中位数的任一金额超出上限就确定性拒答，
	// 而不是静默给出错误精度。valid 已全部为正，中位数必然为正，无需再防非正。
	if upperCents > maxScreeningAmountCents || lowerCents > maxScreeningAmountCents {
		return ConformalPriceBand{
			Status:       ConformalStatusLowConfidence,
			ValidSamples: count,
			Reason:       "在售价金额超出可计算范围，按低置信拒答",
		}
	}
	// medianCents 是中位数：奇数个取正中间，偶数个取中间两项的向下取整平均，与存储层口径逐字一致。
	medianCents := valid[count/2]
	if count%2 == 0 {
		// middleLow、middleHigh 是参与平均的中间两项；均不超上限（排序后介于下界与上界之间），求和不会溢出。
		middleLow, middleHigh := valid[count/2-1], valid[count/2]
		medianCents = (middleLow + middleHigh) / 2
	}

	// band 是通过样本量门限后的区间结果；RelativeWidthBps 在下面按中位数是否为零分别计算。
	band := ConformalPriceBand{
		Status:       ConformalStatusOK,
		ValidSamples: count,
		LowerCents:   lowerCents,
		UpperCents:   upperCents,
		MedianCents:  medianCents,
	}
	// widthCents 是区间绝对宽度，单位为分；上界不小于下界由排序保证，
	// 且上下界都已确认不超上限，因此宽度与后续乘基数都不会溢出。
	widthCents := upperCents - lowerCents
	// relativeWidthBps 是相对宽度，单位为万分比，向下取整。
	band.RelativeWidthBps = int(floorDivide(widthCents*basisPointsPerUnit, medianCents))
	if band.RelativeWidthBps > conformalMaxRelativeWidthBps {
		band.Status = ConformalStatusLowConfidence
		band.Reason = "在售价分布过于分散，区间过宽，按低置信拒答"
		// 拒答时清空金额：保留一个不可采信的下界会让调用方误用。
		band.LowerCents, band.UpperCents, band.MedianCents = 0, 0, 0
		return band
	}
	return band
}

// nearestRankIndex 按最近秩法返回分位下标：(count−1)×percent/100 整数向下取整。
// count 是已排序样本条数，必须为正；percent 是分位水平（0–100），超出范围时钳到合法下标。
// 不外推、不线性插值：下标永远落在已有样本上，因此分位值必然是某个真实在售价。
func nearestRankIndex(count, percent int) int {
	// index 是向下取整后的分位下标；count 为正且 percent 合法时 index 必然落在 [0, count−1]。
	index := (count - 1) * percent / 100
	if index > count-1 {
		return count - 1
	}
	if index < 0 {
		return 0
	}
	return index
}
