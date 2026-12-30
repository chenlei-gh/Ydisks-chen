package resale

import (
	"math"
	"testing"
)

// TestNearestRankIndex 逐档断言最近秩下标：整数向下取整、不外推、下标永远落在已有样本上。
// 该口径必须与存储层行情统计（internal/db/resale_market.go 的 buildResaleMarketStats）逐字一致，
// 任何改动都会让「保守下界」与「展示的 P25/P75」对不上。
func TestNearestRankIndex(t *testing.T) {
	// cases 覆盖边界与常见分位。
	cases := []struct {
		name    string
		count   int
		percent int
		want    int
	}{
		{name: "单样本取 10 分位落在唯一样本", count: 1, percent: 10, want: 0},
		{name: "单样本取 90 分位落在唯一样本", count: 1, percent: 90, want: 0},
		{name: "两样本取 10 分位向下取整到首项", count: 2, percent: 10, want: 0},
		{name: "两样本取 90 分位向下取整到首项", count: 2, percent: 90, want: 0},
		{name: "十样本取 10 分位向下取整", count: 10, percent: 10, want: 0},
		{name: "十样本取 90 分位向下取整不外推", count: 10, percent: 90, want: 8},
		{name: "十一样本取 10 分位", count: 11, percent: 10, want: 1},
		{name: "十一样本取 90 分位", count: 11, percent: 90, want: 9},
		{name: "八样本取 10 分位", count: 8, percent: 10, want: 0},
		{name: "八样本取 90 分位", count: 8, percent: 90, want: 6},
		{name: "零分位恒为首项", count: 8, percent: 0, want: 0},
		{name: "百分位恒为末项", count: 8, percent: 100, want: 7},
		{name: "超百分位钳到末项", count: 8, percent: 150, want: 7},
		// 负分位要真正进入钳位分支：Go 整数除法向零截断，(7×−5)/100 = 0 不会为负，
		// 必须乘积 ≤ −100 才会得到负下标。
		{name: "负分位小值向零截断不进入钳位", count: 8, percent: -5, want: 0},
		{name: "负分位真负值钳到首项", count: 8, percent: -20, want: 0},
		{name: "负分位极大值钳到首项", count: 8, percent: -100, want: 0},
		{name: "三十样本取 10 分位", count: 30, percent: 10, want: 2},
		{name: "三十样本取 90 分位", count: 30, percent: 90, want: 26},
	}
	// testCase 是当前遍历的用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// got 是实际下标。
			got := nearestRankIndex(testCase.count, testCase.percent)
			if got != testCase.want {
				t.Fatalf("nearestRankIndex(%d, %d) = %d, want %d", testCase.count, testCase.percent, got, testCase.want)
			}
		})
	}
}

// TestComputeConformalPriceBandOK 断言样本量与宽度都满足门限时给出确定性的整数区间，
// 并逐档核对与存储层一致的中位数口径。
func TestComputeConformalPriceBandOK(t *testing.T) {
	// cases 覆盖奇数样本、偶数样本、恰好等于门限与恰好等于宽度上限。
	cases := []struct {
		name         string
		prices       []int64
		wantStatus   string
		wantLower    int64
		wantUpper    int64
		wantMedian   int64
		wantSamples  int
		wantRelWidth int
	}{
		{
			name:         "八样本恰好达到最小样本门限",
			prices:       []int64{10000, 11000, 12000, 13000, 14000, 15000, 16000, 17000},
			wantStatus:   ConformalStatusOK,
			wantLower:    10000,
			wantUpper:    16000,
			wantMedian:   13500,
			wantSamples:  8,
			wantRelWidth: int(floorDivide(6000*basisPointsPerUnit, 13500)),
		},
		{
			name:         "九样本奇数中位数取正中间",
			prices:       []int64{10000, 11000, 12000, 13000, 14000, 15000, 16000, 17000, 18000},
			wantStatus:   ConformalStatusOK,
			wantLower:    10000,
			wantUpper:    17000,
			wantMedian:   14000,
			wantSamples:  9,
			wantRelWidth: int(floorDivide(7000*basisPointsPerUnit, 14000)),
		},
		{
			name:         "乱序输入先升序再取分位",
			prices:       []int64{17000, 10000, 15000, 12000, 16000, 11000, 14000, 13000},
			wantStatus:   ConformalStatusOK,
			wantLower:    10000,
			wantUpper:    16000,
			wantMedian:   13500,
			wantSamples:  8,
			wantRelWidth: int(floorDivide(6000*basisPointsPerUnit, 13500)),
		},
		{
			name:         "全部相同价格给出零宽区间",
			prices:       []int64{20000, 20000, 20000, 20000, 20000, 20000, 20000, 20000},
			wantStatus:   ConformalStatusOK,
			wantLower:    20000,
			wantUpper:    20000,
			wantMedian:   20000,
			wantSamples:  8,
			wantRelWidth: 0,
		},
		{
			name:         "非正价格被排除后仍满足门限",
			prices:       []int64{0, -100, 10000, 11000, 12000, 13000, 14000, 15000, 16000, 17000},
			wantStatus:   ConformalStatusOK,
			wantLower:    10000,
			wantUpper:    16000,
			wantMedian:   13500,
			wantSamples:  8,
			wantRelWidth: int(floorDivide(6000*basisPointsPerUnit, 13500)),
		},
	}
	// testCase 是当前遍历的用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// band 是实际区间结果。
			band := ComputeConformalPriceBand(testCase.prices)
			if band.Status != testCase.wantStatus {
				t.Fatalf("状态 = %q, want %q（原因 %q）", band.Status, testCase.wantStatus, band.Reason)
			}
			if band.ValidSamples != testCase.wantSamples {
				t.Fatalf("有效样本数 = %d, want %d", band.ValidSamples, testCase.wantSamples)
			}
			if band.LowerCents != testCase.wantLower {
				t.Fatalf("下界 = %d, want %d", band.LowerCents, testCase.wantLower)
			}
			if band.UpperCents != testCase.wantUpper {
				t.Fatalf("上界 = %d, want %d", band.UpperCents, testCase.wantUpper)
			}
			if band.MedianCents != testCase.wantMedian {
				t.Fatalf("中位数 = %d, want %d", band.MedianCents, testCase.wantMedian)
			}
			if band.RelativeWidthBps != testCase.wantRelWidth {
				t.Fatalf("相对宽度 = %d, want %d", band.RelativeWidthBps, testCase.wantRelWidth)
			}
			if band.Reason != "" {
				t.Fatalf("OK 状态不应带拒答原因, got %q", band.Reason)
			}
		})
	}
}

// TestComputeConformalPriceBandRejects 断言四类确定性拒答，并核对拒答时绝不留下可采信的下界。
func TestComputeConformalPriceBandRejects(t *testing.T) {
	// cases 覆盖全噪声、样本不足、区间过宽与超大金额溢出。
	cases := []struct {
		name        string
		prices      []int64
		wantStatus  string
		wantSamples int
	}{
		{name: "空输入判为全噪声", prices: nil, wantStatus: ConformalStatusAllNoise, wantSamples: 0},
		{name: "全部非正价格判为全噪声", prices: []int64{0, -1, -100}, wantStatus: ConformalStatusAllNoise, wantSamples: 0},
		{name: "七样本不足门限", prices: []int64{10000, 11000, 12000, 13000, 14000, 15000, 16000}, wantStatus: ConformalStatusInsufficient, wantSamples: 7},
		{name: "单样本不足门限", prices: []int64{10000}, wantStatus: ConformalStatusInsufficient, wantSamples: 1},
		{
			name:        "区间过宽按低置信拒答",
			prices:      []int64{1000, 2000, 3000, 4000, 50000, 60000, 70000, 80000},
			wantStatus:  ConformalStatusLowConfidence,
			wantSamples: 8,
		},
		{
			name:        "超安全上限金额按低置信拒答",
			prices:      []int64{1, 2, 3, 4, math.MaxInt64 / 4, math.MaxInt64 / 4, math.MaxInt64 / 4, math.MaxInt64 / 4},
			wantStatus:  ConformalStatusLowConfidence,
			wantSamples: 8,
		},
		{
			// 奇数样本路径：只有上界超上限也必须拒答（相对宽度要乘基数，下界小上界大同样会溢出）。
			name:        "奇数样本上界超上限拒答",
			prices:      []int64{1, 2, 3, 4, 5, 6, 7, 8, maxScreeningAmountCents + 1},
			wantStatus:  ConformalStatusLowConfidence,
			wantSamples: 9,
		},
		{
			// 九样本下上界下标为 (9−1)×90/100 = 7，下标 8 是末项；
			// 下界下标为 (9−1)×10/100 = 0，因此下界超上限同样可触发。
			name:        "奇数样本下界超上限拒答",
			prices:      []int64{maxScreeningAmountCents + 1, 2, 3, 4, 5, 6, 7, 8, 9},
			wantStatus:  ConformalStatusLowConfidence,
			wantSamples: 9,
		},
	}
	// testCase 是当前遍历的用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// band 是实际区间结果。
			band := ComputeConformalPriceBand(testCase.prices)
			if band.Status != testCase.wantStatus {
				t.Fatalf("状态 = %q, want %q", band.Status, testCase.wantStatus)
			}
			if band.ValidSamples != testCase.wantSamples {
				t.Fatalf("有效样本数 = %d, want %d", band.ValidSamples, testCase.wantSamples)
			}
			// 拒答时金额必须清零：残留一个不可采信的下界会让调用方误用。
			if band.LowerCents != 0 || band.UpperCents != 0 || band.MedianCents != 0 {
				t.Fatalf("拒答时金额必须清零, got lower=%d upper=%d median=%d", band.LowerCents, band.UpperCents, band.MedianCents)
			}
			if band.Reason == "" {
				t.Fatal("拒答必须给出中文原因")
			}
		})
	}
}

// TestComputeConformalPriceBandKeepsInputOrder 断言函数不修改入参切片，调用方可以安全复用入参顺序。
// 存储层统计是原地排序，本函数因为要先过滤非正价格所以改为内部拷贝，两者口径不同必须靠测试锁定。
func TestComputeConformalPriceBandKeepsInputOrder(t *testing.T) {
	// prices 是乱序输入，wanted 是调用前的快照。
	prices := []int64{17000, 10000, 15000, 12000, 16000, 11000, 14000, 13000}
	// wanted 是入参的深拷贝，用于事后比对。
	wanted := append([]int64(nil), prices...)
	// _ 是本次区间结果；此处只关心入参是否被改动。
	_ = ComputeConformalPriceBand(prices)
	// index 是当前比对的入参下标。
	for index := range prices {
		if prices[index] != wanted[index] {
			t.Fatalf("入参不得被改动, got %v want %v", prices, wanted)
		}
	}
}

// TestComputeConformalPriceBandBoundaryWidth 断言相对宽度恰好等于门限时仍然采信，明显超过门限即拒答。
//
// 八样本下上界下标为 (8−1)×90/100 = 6（最近秩向下取整，不取末项），
// 因此构造为：valid[0] 为下界、valid[6] 为上界、中间六项围绕 14000 使中位数稳定为 14000。
func TestComputeConformalPriceBandBoundaryWidth(t *testing.T) {
	// prices 的下标 0 是下界、下标 6 是上界；下标 3、4 是参与中位数的中间两项，均为 14000。
	prices := []int64{10000, 14000, 14000, 14000, 14000, 14000, 21200, 99999}
	// band 是实际区间结果。
	band := ComputeConformalPriceBand(prices)
	// 中位数 = (14000+14000)/2 = 14000；宽度 = valid[6] − valid[0] = 21200 − 10000 = 11200；
	// 相对宽度 = 11200×10000/14000 = 8000 bps，恰好等于门限。
	if band.Status != ConformalStatusOK {
		t.Fatalf("相对宽度恰等于门限应采信, got %q（原因 %q，相对宽度 %d）", band.Status, band.Reason, band.RelativeWidthBps)
	}
	if band.RelativeWidthBps != conformalMaxRelativeWidthBps {
		t.Fatalf("相对宽度 = %d, want %d", band.RelativeWidthBps, conformalMaxRelativeWidthBps)
	}
	if band.UpperCents != 21200 {
		t.Fatalf("上界应取下标 6 的 21200（不外推），got %d", band.UpperCents)
	}

	// 把上界抬到明显超过门限的取值，验证拒答。
	prices[6] = 24000
	// widened 是放宽上界后的区间结果。
	widened := ComputeConformalPriceBand(prices)
	if widened.Status != ConformalStatusLowConfidence {
		t.Fatalf("超过门限应按低置信拒答, got %q（相对宽度 %d）", widened.Status, widened.RelativeWidthBps)
	}
	if widened.LowerCents != 0 || widened.UpperCents != 0 {
		t.Fatalf("拒答时金额必须清零, got lower=%d upper=%d", widened.LowerCents, widened.UpperCents)
	}
}

// TestComputeConformalPriceBandMedianOverflow 断言偶数样本的中间两项超出安全上限时确定性拒答，
// 而不是让求和溢出回绕成一个看似精确的错误中位数。
func TestComputeConformalPriceBandMedianOverflow(t *testing.T) {
	// huge 是超出 maxScreeningAmountCents 的金额；八样本中下标 3、4 是参与中位数的中间两项。
	huge := maxScreeningAmountCents + 1
	// prices 是构造出的八样本输入；下标 3 与 4 均为超大金额，中位数求和会溢出。
	prices := []int64{1, 2, 3, huge, huge, huge, huge, huge}
	// band 是实际区间结果。
	band := ComputeConformalPriceBand(prices)
	if band.Status != ConformalStatusLowConfidence {
		t.Fatalf("中间两项超上限应按低置信拒答, got %q", band.Status)
	}
	if band.MedianCents != 0 || band.LowerCents != 0 || band.UpperCents != 0 {
		t.Fatalf("拒答时金额必须清零, got lower=%d upper=%d median=%d", band.LowerCents, band.UpperCents, band.MedianCents)
	}
}
