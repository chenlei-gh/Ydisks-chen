package resale

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// advRepeatMedians 构造由同一有效中位数组成的批次序列，避免测试手写冗长字面量。
func advRepeatMedians(count int, medianCents int64) []int64 {
	// medians 是旧到新的固定价格序列。
	medians := make([]int64, count)
	// index 是当前批次下标。
	for index := range medians {
		medians[index] = medianCents
	}
	return medians
}

// TestLowFrequencyBOCPDBatchThresholdFilteringAndInput 验证 14/15 批边界、无效中位数过滤、默认门限与入参不可变。
func TestLowFrequencyBOCPDBatchThresholdFilteringAndInput(t *testing.T) {
	// fourteen 含 14 个有效批次和三个无效批次，过滤后仍不足 15 批。
	fourteen := advRepeatMedians(14, 10000)
	fourteen = append(fourteen, 0, -100, maxScreeningAmountCents+1)
	// original 是完整输入副本，计算不得原地过滤或排序。
	original := append([]int64(nil), fourteen...)
	// insufficient 是有效批次不足结果。
	insufficient := ComputeLowFrequencyBOCPD(fourteen, 1500)
	if !reflect.DeepEqual(fourteen, original) {
		t.Fatalf("BOCPD 纯函数修改了入参")
	}
	if insufficient.Status != "insufficient_batches" || insufficient.ObservedBatches != 14 || insufficient.LatestMedianCents != 10000 || insufficient.ChangeProbBps != 0 || insufficient.Alert {
		t.Fatalf("14 批或过滤结果错误: %+v", insufficient)
	}
	// wantReason 是精确的有效批次数说明。
	wantReason := fmt.Sprintf("有效去噪批次 %d 批，未满 %d 批，暂不做变点判断", 14, BOCPDMinBatches)
	if insufficient.Reason != wantReason {
		t.Fatalf("批次不足文案错误: got=%q want=%q", insufficient.Reason, wantReason)
	}
	// fifteen 是 15 个有效平稳批次，必须进入完整计算。
	fifteen := advRepeatMedians(15, 10000)
	// calculated 的状态只能是 normal 或 alert，且 ObservedBatches 为 15。
	calculated := ComputeLowFrequencyBOCPD(fifteen, 1500)
	if calculated.ObservedBatches != 15 || (calculated.Status != "normal" && calculated.Status != "alert") {
		t.Fatalf("15 批必须进入计算: %+v", calculated)
	}
	// defaulted 验证纯函数对非正门限使用 1500 bps 默认值。
	defaulted := ComputeLowFrequencyBOCPD(fifteen, 0)
	if defaulted.MinDropBps != BOCPDDefaultMinDropBps || defaulted.WindowBatchLimit != BOCPDMaxWindowBatches || defaulted.RequiredBatches != BOCPDMinBatches {
		t.Fatalf("默认门限或窗口元信息错误: %+v", defaulted)
	}
}

// TestLowFrequencyBOCPDDualThresholds 分别验证仅跌幅不足、仅概率不足以及双达标告警。
func TestLowFrequencyBOCPDDualThresholds(t *testing.T) {
	// dropOnlyInput 的前 14 批稳定为 10000 分，最新 8501 分形成 14.99% 跌幅，低于 15% 门限。
	dropOnlyInput := append(advRepeatMedians(14, 10000), 8501)
	// dropOnly 的变点概率达到门限，但跌幅不足，绝不能告警。
	dropOnly := ComputeLowFrequencyBOCPD(dropOnlyInput, 1500)
	if dropOnly.ChangeProbBps < BOCPDChangeAlertProbBps || dropOnly.DropBps >= 1500 || dropOnly.Alert || dropOnly.Status != "normal" {
		t.Fatalf("跌幅不足必须阻断告警: %+v", dropOnly)
	}
	// probabilityOnlyInput 使用高噪声序列，最新批跌幅达到 20%，但最新点变点概率低于 50%。
	probabilityOnlyInput := []int64{10000, 15000, 8000, 14000, 9000, 13000, 9500, 12000, 9800, 11000, 9700, 10500, 9900, 10000, 8000}
	// probabilityOnly 验证概率不足独立阻断告警。
	probabilityOnly := ComputeLowFrequencyBOCPD(probabilityOnlyInput, 1500)
	if probabilityOnly.ChangeProbBps >= BOCPDChangeAlertProbBps || probabilityOnly.DropBps < 1500 || probabilityOnly.Alert || probabilityOnly.Status != "normal" {
		t.Fatalf("概率不足必须阻断告警: %+v", probabilityOnly)
	}
	// alertInput 的前 14 批稳定高位，最新批从 10000 分断崖到 1000 分。
	alertInput := append(advRepeatMedians(14, 10000), 1000)
	// alertResult 必须同时满足 90% 跌幅与高变点概率。
	alertResult := ComputeLowFrequencyBOCPD(alertInput, 1500)
	if !alertResult.Alert || alertResult.Status != "alert" || alertResult.ChangeProbBps < BOCPDChangeAlertProbBps || alertResult.DropBps != 9000 {
		t.Fatalf("双达标序列必须产生 alert: %+v", alertResult)
	}
	// percentSummary 同时包含两个按 %.2f%% 格式化的实际数值。
	percentSummary := fmt.Sprintf("下跌 %.2f%%，变点概率 %.2f%%", float64(alertResult.DropBps)/100.0, float64(alertResult.ChangeProbBps)/100.0)
	if !strings.Contains(alertResult.Reason, percentSummary) {
		t.Fatalf("alert 文案缺少两个两位小数百分比: %q", alertResult.Reason)
	}
}

// TestLowFrequencyBOCPDRisingAndReferenceWindow 验证上涨负跌幅与参考窗口排除最新批及更早离群批。
func TestLowFrequencyBOCPDRisingAndReferenceWindow(t *testing.T) {
	// risingInput 的最新批高于参考中位数，跌幅必须保留负值。
	risingInput := append(advRepeatMedians(14, 10000), 11000)
	// rising 是上涨场景结果。
	rising := ComputeLowFrequencyBOCPD(risingInput, 1500)
	if rising.DropBps >= 0 || rising.ReferenceMedianCents != 10000 || rising.LatestMedianCents != 11000 || rising.Alert {
		t.Fatalf("上涨跌幅或双门限结果错误: %+v", rising)
	}
	// base 共 20 批，索引 4 是参考窗口之外的离群批，索引 5..18 是最近 14 批参考窗口，索引 19 是最新批。
	base := advRepeatMedians(20, 10000)
	base[4] = 50000
	base[19] = 9000
	// changedOutlier 仅改变参考窗口之外的离群值，参考中位数不得变化。
	changedOutlier := append([]int64(nil), base...)
	changedOutlier[4] = 1
	// baseResult 与 outlierResult 用于隔离参考窗口边界。
	baseResult := ComputeLowFrequencyBOCPD(base, 1500)
	// outlierResult 是只改变参考窗口之外离群批后的计算结果。
	outlierResult := ComputeLowFrequencyBOCPD(changedOutlier, 1500)
	if baseResult.ReferenceMedianCents != 10000 || outlierResult.ReferenceMedianCents != baseResult.ReferenceMedianCents {
		t.Fatalf("更早离群批不得进入最近 14 批参考窗口: base=%+v outlier=%+v", baseResult, outlierResult)
	}
	// changedLatest 仅改变最新批，参考中位数仍应保持不变。
	changedLatest := append([]int64(nil), base...)
	changedLatest[19] = 8000
	// latestResult 验证最新批被排除在参考区间之外。
	latestResult := ComputeLowFrequencyBOCPD(changedLatest, 1500)
	if latestResult.ReferenceMedianCents != baseResult.ReferenceMedianCents {
		t.Fatalf("最新批不得进入参考中位数: base=%d latest=%d", baseResult.ReferenceMedianCents, latestResult.ReferenceMedianCents)
	}
	// changedReference 将参考窗口内 14 批全部改为 11000 分，参考中位数必须随之变化。
	changedReference := append([]int64(nil), base...)
	// index 遍历参考窗口下标 5..18。
	for index := 5; index <= 18; index++ {
		changedReference[index] = 11000
	}
	// referenceResult 验证窗口内变化会真实影响参考值。
	referenceResult := ComputeLowFrequencyBOCPD(changedReference, 1500)
	if referenceResult.ReferenceMedianCents != 11000 {
		t.Fatalf("参考窗口内变化未反映到中位数: %+v", referenceResult)
	}
}

// TestGetBOCPDObservationValidationAndMetadata 验证服务层用户、关键词、门限校验与查询元信息回填。
func TestGetBOCPDObservationValidationAndMetadata(t *testing.T) {
	// store 返回 15 个平稳批次和 88 批精确历史总数。
	store := &fakeAdvStore{denoiseRows: make([]DenoiseBatchPoint, 15), denoiseTotal: 88}
	// index 为每个去噪批次填充有效中位数。
	for index := range store.denoiseRows {
		store.denoiseRows[index].MedianCents = 10000
	}
	// service 是只读 BOCPD 查询服务。
	service := advNewTestService(t, store, &fakeBriefCosts{})
	// validDrops 覆盖服务允许的 500 与 5000 两个边界。
	validDrops := []int{BOCPDMinAllowedDropBps, BOCPDMaxAllowedDropBps}
	// minDropBps 是当前合法门限。
	for _, minDropBps := range validDrops {
		// result 是服务层回填关键词和窗口元信息后的结果。
		result, err := service.GetBOCPDObservation(context.Background(), 1, " 手机 ", minDropBps)
		if err != nil {
			t.Fatalf("合法门限 %d 查询失败: %v", minDropBps, err)
		}
		if result.Keyword != "手机" || result.MinDropBps != minDropBps || result.TotalBatches != 88 || result.WindowBatchLimit != BOCPDMaxWindowBatches || result.RequiredBatches != BOCPDMinBatches || result.ObservedBatches != 15 {
			t.Fatalf("BOCPD 元信息回填错误: %+v", result)
		}
	}
	if store.denoiseCalls != 2 || store.lastKeyword != "手机" {
		t.Fatalf("规范化关键词查询次数或内容错误: calls=%d keyword=%q", store.denoiseCalls, store.lastKeyword)
	}
	// invalidDrops 覆盖 499 与 5001 两个越界门限。
	invalidDrops := []int{499, 5001}
	// minDropBps 是当前非法门限，校验失败不得新增查询。
	for _, minDropBps := range invalidDrops {
		// err 是非法跌幅门限应产生的参数校验错误。
		_, err := service.GetBOCPDObservation(context.Background(), 1, "手机", minDropBps)
		briefAssertValidation(t, err)
		if err.Error() != "min_drop_bps 须在 500 到 5000 之间" {
			t.Fatalf("门限校验文案错误: %s", err)
		}
	}
	// invalidKeywords 覆盖 TrimSpace 后为空与 61 rune 超长关键词。
	invalidKeywords := []string{"  ", strings.Repeat("关", 61)}
	// keyword 是当前非法关键词。
	for _, keyword := range invalidKeywords {
		// err 是空关键词或超长关键词应产生的参数校验错误。
		_, err := service.GetBOCPDObservation(context.Background(), 1, keyword, 1500)
		briefAssertValidation(t, err)
	}
	// err 是非正用户身份应产生的参数校验错误。
	_, err := service.GetBOCPDObservation(context.Background(), 0, "手机", 1500)
	briefAssertValidation(t, err)
	if store.denoiseCalls != 2 {
		t.Fatalf("非法输入不得查询去噪序列: %d", store.denoiseCalls)
	}
}
