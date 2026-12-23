package server

import (
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
)

// TestNewResaleParsedCandidateResponseNormalizesNilCollections 验证零值解析结果转换出的响应集合字段不是 null。
// OpenAPI 把 confidence 定为 object、notes 定为 array，两者都不接受 null：一旦输出 null，
// 前端渲染与契约校验会同时失败，因此「尚未解析」也必须归一化为空对象与空数组。
func TestNewResaleParsedCandidateResponseNormalizesNilCollections(t *testing.T) {
	// response 是零值解析结果转换出的响应 DTO。
	response := newResaleParsedCandidateResponse(resaleapp.ParsedCandidate{})
	if response.Confidence == nil || len(response.Confidence) != 0 {
		t.Fatalf("零值解析结果的置信度必须是空对象而不是 null: %#v", response.Confidence)
	}
	if response.Notes == nil || len(response.Notes) != 0 {
		t.Fatalf("零值解析结果的待核对提示必须是空数组而不是 null: %#v", response.Notes)
	}
	// 金额为零必须输出 "0.00" 而不是空串：空串会让前端把「无法识别」误当成未知字段而跳过展示。
	if response.AskPrice != "0.00" || response.AskShipping != "0.00" {
		t.Fatalf("零值金额必须输出 0.00: ask=%q shipping=%q", response.AskPrice, response.AskShipping)
	}
}

// TestNewResaleParsedCandidateResponseKeepsParsedCollections 验证已有解析内容时集合字段与金额原样转换。
// 归一化只能补 nil，不能覆盖调用方给出的值：置信度与待核对提示是人工核对解析结果的唯一依据。
func TestNewResaleParsedCandidateResponseKeepsParsedCollections(t *testing.T) {
	// parsed 是带置信度、提示与要价的解析结果。
	parsed := resaleapp.ParsedCandidate{
		AskPriceCents:    19900,
		AskShippingCents: 1200,
		Confidence:       map[string]string{"brand": "high"},
		Notes:            []string{"成色需人工核对"},
	}
	// response 是该解析结果转换出的响应 DTO。
	response := newResaleParsedCandidateResponse(parsed)
	if len(response.Confidence) != 1 || response.Confidence["brand"] != "high" {
		t.Fatalf("置信度必须原样保留: %#v", response.Confidence)
	}
	if len(response.Notes) != 1 || response.Notes[0] != "成色需人工核对" {
		t.Fatalf("待核对提示必须原样保留: %#v", response.Notes)
	}
	if response.AskPrice != "199.00" || response.AskShipping != "12.00" {
		t.Fatalf("金额必须按分转元并保留两位小数: ask=%q shipping=%q", response.AskPrice, response.AskShipping)
	}
}

// TestNewResaleScreeningResultResponseNormalizesNilWarnings 验证零值筛选结论转换出的响应集合字段不是 null。
// warnings 在 OpenAPI 里是 array：不补空数组就会输出 null，前端据此渲染的警示列表会直接崩在 null 上。
func TestNewResaleScreeningResultResponseNormalizesNilWarnings(t *testing.T) {
	// response 是零值筛选结论转换出的响应 DTO。
	response := newResaleScreeningResultResponse(resaleapp.ScreeningResult{})
	if response.Warnings == nil || len(response.Warnings) != 0 {
		t.Fatalf("零值筛选结论的警示必须是空数组而不是 null: %#v", response.Warnings)
	}
	if response.Layers == nil || len(response.Layers) != 0 {
		t.Fatalf("零值筛选结论的留痕必须是空数组而不是 null: %#v", response.Layers)
	}
	// 未校准的零值结论不得产出任何金额：零值预期售价一旦被当成可信价格，就会反解出错误的高可出价。
	if response.ExpectedPrice != "0.00" || response.MaxBid != "0.00" ||
		response.EstimatedProfit != "0.00" || response.ProfitPerDay != "0.00" {
		t.Fatalf("零值筛选结论不得产出金额: %+v", response)
	}
	if response.Calibrated || response.PressureDays != 0 || response.Decision != "" {
		t.Fatalf("零值筛选结论不得标记已校准或给出压货天数: %+v", response)
	}
}

// TestNewResaleScreeningResultResponseKeepsLayersAndWarnings 验证已有留痕与警示时两者完整转换。
// 留痕顺序与警示文案是筛选结论可复核的前提：转换过程不得丢层、不得改文案，也不得把负金额格式化成错误文本。
func TestNewResaleScreeningResultResponseKeepsLayersAndWarnings(t *testing.T) {
	// result 是带两层留痕与一条警示的筛选结论；max_bid 层的负金额用于验证负数格式化。
	result := resaleapp.ScreeningResult{
		Decision: "watch",
		Layers: []resaleapp.LayerResult{
			{Layer: "hard_filter", Passed: true, Reason: "未命中硬性拒绝条件", ValueCents: 0},
			{Layer: "max_bid", Passed: false, Reason: "按预期售价连零元买入都无法覆盖成本", ValueCents: -1500},
		},
		Warnings: []string{"预期售价未校准"},
	}
	// response 是该筛选结论转换出的响应 DTO。
	response := newResaleScreeningResultResponse(result)
	if len(response.Layers) != 2 || response.Layers[0].Layer != "hard_filter" || response.Layers[1].Layer != "max_bid" {
		t.Fatalf("留痕层必须按原顺序完整转换: %+v", response.Layers)
	}
	if response.Layers[0].Value != "0.00" || response.Layers[1].Value != "-15.00" {
		t.Fatalf("留痕金额必须按分转元并正确处理负数: %q %q", response.Layers[0].Value, response.Layers[1].Value)
	}
	if len(response.Warnings) != 1 || response.Warnings[0] != "预期售价未校准" {
		t.Fatalf("警示必须原样保留: %#v", response.Warnings)
	}
	if response.Decision != "watch" {
		t.Fatalf("筛选结论必须原样保留: %q", response.Decision)
	}
}
