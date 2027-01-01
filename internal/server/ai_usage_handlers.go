package server

import (
	"errors"
	"net/http"

	settingsapp "xianyu-go/internal/application/settings"
)

// aiReplySettingsResponse 是账号 AI 回复设置接口的具名响应 DTO。
type aiReplySettingsResponse struct {
	// CookieID 是账号稳定标识；默认配置响应省略该字段。
	CookieID string `json:"cookie_id,omitempty"`
	// AIEnabled 表示账号 AI 回复是否启用。
	AIEnabled bool `json:"ai_enabled"`
	// AutoAdjustPriceEnabled 表示有效 AI 报价是否会触发真实订单改价。
	AutoAdjustPriceEnabled bool `json:"auto_adjust_price_enabled"`
	// ReversePriceEnabled 表示「先拍后砍」反向自动改订单价是否启用；它必须与 AutoAdjustPriceEnabled 同时为真才生效，
	// 且迁移默认值为关闭：未显式开启的账号不会在买家已拍下未付款时自动修改任何订单价格。
	ReversePriceEnabled bool `json:"reverse_price_enabled"`
	// MaxDiscountPercent 是允许的最大折扣比例。
	MaxDiscountPercent int `json:"max_discount_percent"`
	// MaxDiscountAmount 是允许的最大折扣金额。
	MaxDiscountAmount int `json:"max_discount_amount"`
	// MaxBargainRounds 是允许的最大砍价轮次。
	MaxBargainRounds int `json:"max_bargain_rounds"`
	// MaxCompletionTokens 是账号可选的最大输出 Token 数；0 表示不由应用层设置上限。
	MaxCompletionTokens int `json:"max_completion_tokens"`
	// CustomPrompts 是账号自定义提示词或客服规则。
	CustomPrompts string `json:"custom_prompts"`
	// AIMode 是 AI 工作模式。
	AIMode string `json:"ai_mode"`
	// SalesStrategy 是对话策略：standard 保持既有关键词与议价逻辑，smart_sales 启用受价格边界与本地事实约束的智能销售链路。
	SalesStrategy string `json:"sales_strategy"`
	// MaxCallsPerChat 是单个会话内允许的模型调用次数上限，0 表示不限制。
	MaxCallsPerChat int `json:"max_calls_per_chat"`
	// MaxCallsPerMessage 是单条买家消息允许的模型调用次数上限；0 表示不限制。
	MaxCallsPerMessage int `json:"max_calls_per_message"`
	// MaxDurationMSPerChat 是单个会话内允许的累计模型耗时上限（毫秒）；0 表示不限制。
	MaxDurationMSPerChat int64 `json:"max_duration_ms_per_chat"`
	// MaxDurationMSPerMessage 是单条买家消息允许的累计模型耗时上限（毫秒）；0 表示不限制。
	MaxDurationMSPerMessage int64 `json:"max_duration_ms_per_message"`
}

// aiUsageCostResponse 是一组用量的估算费用 DTO；金额单位为微元，单价为 0 时各项为 0。
type aiUsageCostResponse struct {
	// PromptMicros 是输入 Token 的估算费用（微元）。
	PromptMicros int64 `json:"prompt_micros"`
	// CompletionMicros 是输出 Token 的估算费用（微元）。
	CompletionMicros int64 `json:"completion_micros"`
	// TotalMicros 是输入与输出费用之和（微元）。
	TotalMicros int64 `json:"total_micros"`
}

// aiUsageItemResponse 是一条按日、模型和任务类型聚合的用量明细 DTO。
type aiUsageItemResponse struct {
	// Date 是该分组所属的日期（YYYY-MM-DD）。
	Date string `json:"date"`
	// Provider 是模型服务商标识。
	Provider string `json:"provider"`
	// Model 是实际调用的模型名称。
	Model string `json:"model"`
	// TaskType 是任务类型：text 为文本回复，vision 为图片理解，intent 为意图提取与会话异常分诊共用的模型调用。
	TaskType string `json:"task_type"`
	// Calls 是该分组的模型调用总次数。
	Calls int64 `json:"calls"`
	// FailedCalls 是该分组中失败的调用次数。
	FailedCalls int64 `json:"failed_calls"`
	// PromptTokens 是该分组消耗的输入 Token 总数。
	PromptTokens int64 `json:"prompt_tokens"`
	// CompletionTokens 是该分组消耗的输出 Token 总数。
	CompletionTokens int64 `json:"completion_tokens"`
	// TotalTokens 是该分组消耗的输入与输出 Token 之和。
	TotalTokens int64 `json:"total_tokens"`
	// DurationMS 是该分组的累计模型耗时（毫秒）。
	DurationMS int64 `json:"duration_ms"`
	// Cost 是该分组的估算费用。
	Cost aiUsageCostResponse `json:"cost"`
}

// aiUsageTotalsResponse 是查询窗口内全部用量明细的汇总 DTO。
type aiUsageTotalsResponse struct {
	// Calls 是全部明细的模型调用总次数。
	Calls int64 `json:"calls"`
	// FailedCalls 是全部明细中失败的调用次数。
	FailedCalls int64 `json:"failed_calls"`
	// PromptTokens 是全部明细消耗的输入 Token 总数。
	PromptTokens int64 `json:"prompt_tokens"`
	// CompletionTokens 是全部明细消耗的输出 Token 总数。
	CompletionTokens int64 `json:"completion_tokens"`
	// TotalTokens 是全部明细消耗的输入与输出 Token 之和。
	TotalTokens int64 `json:"total_tokens"`
	// DurationMS 是全部明细的累计模型耗时（毫秒）。
	DurationMS int64 `json:"duration_ms"`
}

// aiUsageReportResponse 是 AI 用量查询接口的具名响应 DTO。
type aiUsageReportResponse struct {
	// Items 是按日期、提供商、模型和任务类型排序的用量明细；没有数据时为空数组。
	Items []aiUsageItemResponse `json:"items"`
	// Totals 是全部明细的汇总。
	Totals aiUsageTotalsResponse `json:"totals"`
	// TotalCost 是全部明细的估算费用合计。
	TotalCost aiUsageCostResponse `json:"total_cost"`
	// StartDate 是实际查询的起始日期（YYYY-MM-DD）。
	StartDate string `json:"start_date"`
	// EndDate 是实际查询的结束日期（YYYY-MM-DD）。
	EndDate string `json:"end_date"`
}

// newAIUsageCostResponse 把应用层费用转换为传输 DTO。
func newAIUsageCostResponse(cost settingsapp.AIUsageCost) aiUsageCostResponse {
	return aiUsageCostResponse{PromptMicros: cost.PromptMicros, CompletionMicros: cost.CompletionMicros, TotalMicros: cost.TotalMicros}
}

// newAIUsageReportResponse 把应用层用量报告转换为传输 DTO；空明细输出空数组而非 null。
func newAIUsageReportResponse(report settingsapp.AIUsageReport) aiUsageReportResponse {
	// response 是最终返回的用量报告 DTO。
	response := aiUsageReportResponse{
		Items: make([]aiUsageItemResponse, 0, len(report.Items)), Totals: aiUsageTotalsResponse{
			Calls: report.Totals.Calls, FailedCalls: report.Totals.FailedCalls, PromptTokens: report.Totals.PromptTokens,
			CompletionTokens: report.Totals.CompletionTokens, TotalTokens: report.Totals.TotalTokens, DurationMS: report.Totals.DurationMS,
		},
		TotalCost: newAIUsageCostResponse(report.TotalCost), StartDate: report.StartDate, EndDate: report.EndDate,
	}
	// item 是当前遍历并转换的应用层用量明细。
	for _, item := range report.Items {
		response.Items = append(response.Items, aiUsageItemResponse{
			Date: item.Daily.Date, Provider: item.Daily.Provider, Model: item.Daily.Model, TaskType: item.Daily.TaskType,
			Calls: item.Daily.Calls, FailedCalls: item.Daily.FailedCalls, PromptTokens: item.Daily.PromptTokens,
			CompletionTokens: item.Daily.CompletionTokens, TotalTokens: item.Daily.TotalTokens, DurationMS: item.Daily.DurationMS,
			Cost: newAIUsageCostResponse(item.Cost),
		})
	}
	return response
}

// getAIUsage 返回当前登录用户账号在指定日期范围内的 AI 用量与估算费用。
// 该接口只返回聚合数据，不涉及任何提示词、回复正文或密钥；未登录返回 401，日期非法返回 400。
func (s *Server) getAIUsage(w http.ResponseWriter, r *http.Request) {
	// sess 是当前认证会话；未登录时直接拒绝。
	sess := authSess(r)
	if sess == nil {
		writeErr(w, http.StatusUnauthorized, "未授权访问")
		return
	}
	// query 是请求中的日期参数；空值交由应用层按默认窗口处理。
	query := r.URL.Query()
	// report、err 是应用层返回的用量报告及查询错误。
	report, err := s.settingsApplication().AIUsage(r.Context(), sess.UserID, query.Get("start_date"), query.Get("end_date"))
	if err != nil {
		if errors.Is(err, settingsapp.ErrInvalidAIUsageRange) {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, "查询失败")
		return
	}
	writeJSON(w, http.StatusOK, newAIUsageReportResponse(report))
}
