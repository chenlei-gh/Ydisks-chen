package main

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
)

// mcpProber 定义桥接服务可选的上游连通性探测能力，旧测试桩无需实现该接口。
type mcpProber interface {
	// Probe 调用 user_info 与 get_quota，返回只含可用状态和数字配额的脱敏结果。
	Probe(ctx context.Context) (probeResponse, error)
}

// probeResponse 是 POST /probe 的安全响应，不包含上游原始文本、用户名、Token、Cookie 或请求头。
type probeResponse struct {
	// Status 为 ok 表示两个工具均成功，否则为 unavailable。
	Status string `json:"status"`
	// UserInfoOK 表示 user_info 工具是否在协议层与工具层均成功。
	UserInfoOK bool `json:"user_info_ok"`
	// GetQuotaOK 表示 get_quota 工具是否在协议层与工具层均成功。
	GetQuotaOK bool `json:"get_quota_ok"`
	// QuotaTotalBytes 是可选的网盘总容量字节数，仅从数字字段提取。
	QuotaTotalBytes *int64 `json:"quota_total_bytes,omitempty"`
	// QuotaUsedBytes 是可选的已用容量字节数，仅从数字字段提取。
	QuotaUsedBytes *int64 `json:"quota_used_bytes,omitempty"`
	// QuotaRemainingBytes 是可选的剩余容量字节数，仅从数字字段提取。
	QuotaRemainingBytes *int64 `json:"quota_remaining_bytes,omitempty"`
	// Error 是不含上游原始错误的固定脱敏提示，成功时省略。
	Error string `json:"error,omitempty"`
}

// Probe 顺序调用 user_info 与 get_quota，确保两项都被检查；任何失败只返回固定错误，防止秘密经上游错误文本泄漏。
func (c *mcpClient) Probe(ctx context.Context) (probeResponse, error) {
	// response 初始化为不可用状态，只有两项工具都成功后才改为 ok。
	response := probeResponse{Status: "unavailable"}
	// userErr 保存 user_info 的调用结果，响应正文不会进入桥接响应。
	_, userErr := c.callTool(ctx, "user_info", map[string]any{})
	response.UserInfoOK = userErr == nil
	// quotaResp、quotaErr 保存 get_quota 的工具结果与调用错误。
	quotaResp, quotaErr := c.callTool(ctx, "get_quota", map[string]any{})
	response.GetQuotaOK = quotaErr == nil
	if quotaErr == nil {
		// quotaData、dataErr 保存配额工具的结构化对象与 JSON 提取错误；缺少数字字段不影响可用性判定。
		quotaData, dataErr := toolResultData(quotaResp)
		if dataErr == nil {
			// total、totalOK 保存递归提取的总容量字节数及命中标记。
			if total, totalOK := lookupNumericField(quotaData, []string{"total_bytes", "totalBytes", "total", "quota"}); totalOK {
				response.QuotaTotalBytes = &total
			}
			// used、usedOK 保存递归提取的已用容量字节数及命中标记。
			if used, usedOK := lookupNumericField(quotaData, []string{"used_bytes", "usedBytes", "used"}); usedOK {
				response.QuotaUsedBytes = &used
			}
			// remaining、remainingOK 保存递归提取的剩余容量字节数及命中标记。
			if remaining, remainingOK := lookupNumericField(quotaData, []string{"remaining_bytes", "remainingBytes", "remaining", "free_bytes", "freeBytes", "free", "avail"}); remainingOK {
				response.QuotaRemainingBytes = &remaining
			}
		}
	}
	if userErr != nil || quotaErr != nil {
		response.Error = "上游 MCP 连通性探测失败"
		return response, errors.New(response.Error)
	}
	response.Status = "ok"
	return response, nil
}

// lookupNumericField 在 data 的直接或嵌套对象中按 keys 顺序查找首个非负整数字段，数组也会递归检查。
func lookupNumericField(data any, keys []string) (int64, bool) {
	// typed 保存当前配额 JSON 值的对象或数组类型，标量由上层读取而不在此直接匹配。
	switch typed := data.(type) {
	case map[string]any:
		// key 是当前尝试的配额字段名。
		for _, key := range keys {
			// raw、exists 保存当前对象的候选字段值与存在标记。
			if raw, exists := typed[key]; exists {
				// number、ok 保存候选值转换出的整数及格式匹配结果。
				if number, ok := numericInt64(raw); ok {
					return number, true
				}
			}
		}
		// nested 是当前对象中仍可能包含配额字段的子值。
		for _, nested := range typed {
			// number、ok 保存从子对象递归找到的配额数字与命中标记。
			if number, ok := lookupNumericField(nested, keys); ok {
				return number, true
			}
		}
	case []any:
		// nested 是当前数组中的配额包裹对象。
		for _, nested := range typed {
			// number、ok 保存从数组元素递归找到的配额数字与命中标记。
			if number, ok := lookupNumericField(nested, keys); ok {
				return number, true
			}
		}
	}
	return 0, false
}

// numericInt64 把 JSON 数字、十进制字符串或有限整数 float64 转为 int64，拒绝负数、小数与溢出值。
func numericInt64(value any) (int64, bool) {
	// typed 保存配额字段的实际 JSON 类型，以选择精确整数转换路径。
	switch typed := value.(type) {
	case json.Number:
		// number、err 保存精确 JSON 数字的 int64 解析结果与格式错误。
		number, err := strconv.ParseInt(typed.String(), 10, 64)
		if err == nil && number >= 0 {
			return number, true
		}
	case string:
		// number、err 保存十进制字符串的 int64 解析结果与格式错误。
		number, err := strconv.ParseInt(typed, 10, 64)
		if err == nil && number >= 0 {
			return number, true
		}
	case float64:
		// number 保存浮点值转换后的整数，转换前先检查非负、整数与 int64 上界。
		number := int64(typed)
		if typed >= 0 && float64(number) == typed && number >= 0 {
			return number, true
		}
	}
	return 0, false
}
