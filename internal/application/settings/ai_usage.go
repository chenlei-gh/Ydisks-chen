package settings

import (
	"context"
	"errors"
	"math/big"
	"strconv"
	"strings"
	"time"
)

// AI 单价与用量查询的系统设置键及默认窗口。

const (
	// AIPromptPriceKey 是每百万输入 Token 单价（微元）的系统设置键。
	AIPromptPriceKey = "ai_prompt_price_micros_per_million"
	// AICompletionPriceKey 是每百万输出 Token 单价（微元）的系统设置键。
	AICompletionPriceKey = "ai_completion_price_micros_per_million"
	// aiUsageDefaultRangeDays 是未指定日期时默认查询的最近天数（含今天）。
	aiUsageDefaultRangeDays = 7
	// aiUsageMaxRangeDays 是单次用量查询允许的最大日期跨度，防止一次聚合过多数据。
	aiUsageMaxRangeDays = 366
	// aiPricePerMillion 是单价换算的分母：单价以"每百万 Token 的微元"表示。
	aiPricePerMillion = int64(1_000_000)
)

// ErrInvalidAIUsageRange 表示用量查询日期范围缺失、格式错误或跨度过大。
var ErrInvalidAIUsageRange = errors.New("AI 用量日期范围无效")

// AIUsageCost 是按单价估算的 Token 费用（微元）；单价为 0 时各项均为 0。
type AIUsageCost struct {
	// PromptMicros 是输入 Token 的估算费用（微元）。
	PromptMicros int64
	// CompletionMicros 是输出 Token 的估算费用（微元）。
	CompletionMicros int64
	// TotalMicros 是输入与输出费用之和（微元）。
	TotalMicros int64
}

// AIUsageItem 是一条按日、模型和任务类型聚合的用量及其估算费用。
type AIUsageItem struct {
	// Daily 是该分组的原始聚合数据。
	Daily AIUsageDaily
	// Cost 是该分组按当前单价估算的费用。
	Cost AIUsageCost
}

// AIUsageReport 是一次用量查询的完整结果：明细、汇总与查询窗口。
type AIUsageReport struct {
	// Items 是按日期、提供商、模型和任务类型排序的用量明细。
	Items []AIUsageItem
	// Totals 是全部明细的调用、Token、耗时汇总。
	Totals AIUsageDaily
	// TotalCost 是全部明细的估算费用合计。
	TotalCost AIUsageCost
	// StartDate 是实际查询的起始日期（YYYY-MM-DD）。
	StartDate string
	// EndDate 是实际查询的结束日期（YYYY-MM-DD）。
	EndDate string
}

// AIUsage 查询当前用户账号的 AI 用量并按系统单价估算费用；日期为空时默认最近 7 天。
// 该用例只返回聚合数据，不读取或输出任何提示词、回复正文或 API 密钥。
func (s *Service) AIUsage(ctx context.Context, userID int64, startDate, endDate string) (AIUsageReport, error) {
	// err 表示设置 Port 未装配或用户身份无效。
	if err := s.validateUser(userID); err != nil {
		return AIUsageReport{}, err
	}
	// normalizedStart、normalizedErr 是规范化后的起始日期及校验错误。
	normalizedStart, normalizedEnd, err := normalizeAIUsageRange(startDate, endDate, time.Now().UTC())
	if err != nil {
		return AIUsageReport{}, err
	}
	// rows、err 保存数据库层的按日聚合用量及查询错误。
	rows, err := s.repository.DailyAIUsage(ctx, userID, normalizedStart, normalizedEnd)
	if err != nil {
		return AIUsageReport{}, err
	}
	// promptPrice、completionPrice 是每百万 Token 的微元单价，读取失败时按 0 处理。
	promptPrice, promptErr := s.aiPrice(ctx, AIPromptPriceKey)
	if promptErr != nil {
		return AIUsageReport{}, promptErr
	}
	// completionPrice、completionErr 是每百万输出 Token 的微元单价及读取该单价设置的错误。
	completionPrice, completionErr := s.aiPrice(ctx, AICompletionPriceKey)
	if completionErr != nil {
		return AIUsageReport{}, completionErr
	}
	// report 是最终返回的用量报告，明细逐条换算费用并累加到汇总。
	report := AIUsageReport{Items: make([]AIUsageItem, 0, len(rows)), StartDate: normalizedStart, EndDate: normalizedEnd}
	// row 是当前换算费用并累加的聚合用量。
	for _, row := range rows {
		// cost 是当前分组按单价估算的费用。
		cost := EstimateAIUsageCost(row, promptPrice, completionPrice)
		report.Items = append(report.Items, AIUsageItem{Daily: row, Cost: cost})
		report.Totals.Calls += row.Calls
		report.Totals.FailedCalls += row.FailedCalls
		report.Totals.PromptTokens += row.PromptTokens
		report.Totals.CompletionTokens += row.CompletionTokens
		report.Totals.TotalTokens += row.TotalTokens
		report.Totals.DurationMS += row.DurationMS
		report.TotalCost.PromptMicros += cost.PromptMicros
		report.TotalCost.CompletionMicros += cost.CompletionMicros
		report.TotalCost.TotalMicros += cost.TotalMicros
	}
	return report, nil
}

// EstimateAIUsageCost 用整数运算估算一组用量的费用（微元），避免浮点误差；单价为 0 时结果为 0。
func EstimateAIUsageCost(row AIUsageDaily, promptPriceMicros, completionPriceMicros int64) AIUsageCost {
	// promptTokens 是以 big.Int 表示的输入 Token 数，防止乘法溢出。
	promptTokens := new(big.Int).SetInt64(row.PromptTokens)
	// completionTokens 是以 big.Int 表示的输出 Token 数，防止乘法溢出。
	completionTokens := new(big.Int).SetInt64(row.CompletionTokens)
	// promptMicros 是输入费用：tokens × 单价 / 一百万，向下取整。
	promptMicros := new(big.Int).Div(new(big.Int).Mul(promptTokens, big.NewInt(promptPriceMicros)), big.NewInt(aiPricePerMillion))
	// completionMicros 是输出费用：tokens × 单价 / 一百万，向下取整。
	completionMicros := new(big.Int).Div(new(big.Int).Mul(completionTokens, big.NewInt(completionPriceMicros)), big.NewInt(aiPricePerMillion))
	// totalMicros 是输入与输出费用之和。
	totalMicros := new(big.Int).Add(promptMicros, completionMicros)
	// maxMicros 是 int64 可表示的最大费用，超出时封顶以避免溢出为负数。
	maxMicros := big.NewInt(int64(1<<63 - 1))
	if totalMicros.Cmp(maxMicros) > 0 {
		totalMicros = maxMicros
	}
	return AIUsageCost{
		PromptMicros:     clampAIInt64(promptMicros),
		CompletionMicros: clampAIInt64(completionMicros),
		TotalMicros:      totalMicros.Int64(),
	}
}

// clampAIInt64 把 big.Int 封顶到 int64 范围，防止异常大的 Token 数导致费用字段溢出。
func clampAIInt64(value *big.Int) int64 {
	// maxInt64 是 int64 可表示的最大值。
	maxInt64 := big.NewInt(int64(1<<63 - 1))
	if value.Cmp(maxInt64) > 0 {
		return maxInt64.Int64()
	}
	return value.Int64()
}

// aiPrice 读取并解析一项 AI 单价系统设置；缺失或为空时按 0 处理，非法数值返回错误。
func (s *Service) aiPrice(ctx context.Context, key string) (int64, error) {
	// raw、err 保存单价原始字符串及读取错误。
	raw, err := s.repository.GetSystem(ctx, key)
	if err != nil {
		return 0, err
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	// price 是解析后的非负整数单价；parseErr 表示原始值不是合法整数。
	price, parseErr := strconv.ParseInt(raw, 10, 64)
	if parseErr != nil || price < 0 {
		return 0, errors.New("AI 单价必须是非负整数")
	}
	return price, nil
}

// normalizeAIUsageRange 规范化用量查询日期：起止都为空时取最近 7 天；只给一端时按单日或补齐。
func normalizeAIUsageRange(startDate, endDate string, now time.Time) (string, string, error) {
	startDate = strings.TrimSpace(startDate)
	endDate = strings.TrimSpace(endDate)
	if startDate == "" && endDate == "" {
		// today 是当前 UTC 日期；默认窗口为含今天的最近 7 天。
		today := now.Format("2006-01-02")
		// defaultStart 是今天往前推 6 天的起始日期。
		defaultStart := now.AddDate(0, 0, -(aiUsageDefaultRangeDays - 1)).Format("2006-01-02")
		return defaultStart, today, nil
	}
	if startDate == "" {
		startDate = endDate
	}
	if endDate == "" {
		endDate = startDate
	}
	// start、startErr 是解析后的起始日期及格式错误。
	start, startErr := time.Parse("2006-01-02", startDate)
	if startErr != nil || start.Format("2006-01-02") != startDate {
		return "", "", ErrInvalidAIUsageRange
	}
	// end、endErr 是解析后的结束日期及格式错误。
	end, endErr := time.Parse("2006-01-02", endDate)
	if endErr != nil || end.Format("2006-01-02") != endDate {
		return "", "", ErrInvalidAIUsageRange
	}
	if start.After(end) {
		return "", "", ErrInvalidAIUsageRange
	}
	if end.Sub(start) > aiUsageMaxRangeDays*24*time.Hour {
		return "", "", ErrInvalidAIUsageRange
	}
	return startDate, endDate, nil
}
