package resale

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// TestDailyBriefWindowsEastEightBoundaries 验证跨月、跨年与 UTC 深夜映射到东八区后的完整自然日窗口。
func TestDailyBriefWindowsEastEightBoundaries(t *testing.T) {
	// cases 覆盖二月末跨月、上年末跨年和 UTC 前一日下午对应东八区次日凌晨的边界。
	cases := []struct {
		// name 是子测试名称。
		name string
		// now 是触发时刻，使用显式 UTC 或固定东八区时间。
		now time.Time
		// runDate、statDate 是期望触发日和统计日。
		runDate, statDate string
		// yesterdayStart、sevenDayStart、windowEnd 是期望窗口边界日期（东八区零点）。
		yesterdayStart, sevenDayStart, windowEnd string
	}{
		{name: "跨二月末", now: time.Date(2025, 3, 1, 0, 30, 0, 0, dailyBriefLocation), runDate: "2025-03-01", statDate: "2025-02-28", yesterdayStart: "2025-02-28", sevenDayStart: "2025-02-22", windowEnd: "2025-03-01"},
		{name: "跨年", now: time.Date(2026, 1, 1, 8, 0, 0, 0, dailyBriefLocation), runDate: "2026-01-01", statDate: "2025-12-31", yesterdayStart: "2025-12-31", sevenDayStart: "2025-12-25", windowEnd: "2026-01-01"},
		{name: "UTC深夜边界", now: time.Date(2026, 2, 28, 16, 30, 0, 0, time.UTC), runDate: "2026-03-01", statDate: "2026-02-28", yesterdayStart: "2026-02-28", sevenDayStart: "2026-02-22", windowEnd: "2026-03-01"},
	}
	// testCase 是当前窗口边界用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// startY、endY、start7、end7 是实际半开窗口边界；runDate 是实际触发日。
			startY, endY, start7, end7, runDate := DailyBriefWindows(testCase.now.Unix())

			// parseBoundary 将 YYYY-MM-DD 解析为东八区零点，供三个边界独立对拍。
			parseBoundary := func(value string) int64 {
				// parsed 是布局解析出的日期时刻，布局只含日期且时区明确。
				parsed, err := time.ParseInLocation("2006-01-02", value, dailyBriefLocation)
				if err != nil {
					t.Fatalf("测试日期解析失败: %v", err)
				}
				return parsed.Unix()
			}
			if startY != parseBoundary(testCase.yesterdayStart) || endY != parseBoundary(testCase.windowEnd) || start7 != parseBoundary(testCase.sevenDayStart) || end7 != parseBoundary(testCase.windowEnd) {
				t.Fatalf("窗口边界错误: got=(%d,%d,%d,%d)", startY, endY, start7, end7)
			}
			if runDate != testCase.runDate {
				t.Fatalf("RunDate 错误: got=%s want=%s", runDate, testCase.runDate)
			}
			// statDate 是服务层从昨日起点格式化的统计日，应与其他输入一致。
			statDate := time.Unix(startY, 0).In(dailyBriefLocation).Format("2006-01-02")
			if statDate != testCase.statDate {
				t.Fatalf("StatDate 错误: got=%s want=%s", statDate, testCase.statDate)
			}
		})
	}
}

// TestBuildRuleCommentaryPrioritiesAndLength 验证压货与待办优先级、正负收益模板以及长度和禁词约束。
func TestBuildRuleCommentaryPrioritiesAndLength(t *testing.T) {
	// metrics 同时包含压货和三类待办，应优先完整呈现这两类高优先建议。
	metrics := DailyBriefMetrics{PressureEnabled: true, PressureCount: 4, ReconcilePendingCount: 2, AutomationNeedsReviewCount: 3, AutomationDeadLetterCount: 1}
	metrics.Yesterday.SaleCount = 5
	metrics.Last7Days.ActualNetCents = 12345
	// text 是高压待办场景的规则点评。
	text := buildRuleCommentary(metrics)
	if !strings.Contains(text, "4 件采购单") || !strings.Contains(text, "待核对 2 件") || !strings.Contains(text, "123.45") {
		t.Fatalf("高优先级建议或金额缺失: %s", text)
	}
	if utf8.RuneCountInString(text) > DailyBriefCommentaryMaxRunes || utf8.RuneCountInString(text) < 100 {
		t.Fatalf("规则点评长度应在 100–400 rune: %d", utf8.RuneCountInString(text))
	}
	// forbidden 是规则模板绝不能输出的外链或引流子串。
	forbidden := []string{"http", "微信", "vx", "qq"}
	// term 是当前禁词。
	for _, term := range forbidden {
		if strings.Contains(strings.ToLower(text), term) {
			t.Fatalf("规则点评含禁词 %q: %s", term, text)
		}
	}
	// negativeMetrics 没有高压待办且实际净利为负，应进入经营承压与成本复核模板。
	negativeMetrics := DailyBriefMetrics{}
	negativeMetrics.Last7Days.ActualNetCents = -100
	// negativeText 是负收益场景点评。
	negativeText := buildRuleCommentary(negativeMetrics)
	if !strings.Contains(negativeText, "净利承压或持平") || !strings.Contains(negativeText, "昨日成交 0 单") {
		t.Fatalf("负收益模板错误: %s", negativeText)
	}
	// zeroMetrics 验证零收益同样进入承压或持平分支。
	zeroMetrics := DailyBriefMetrics{}
	// zeroText 是零收益场景点评。
	zeroText := buildRuleCommentary(zeroMetrics)
	if !strings.Contains(zeroText, "净利承压或持平") {
		t.Fatalf("零收益模板错误: %s", zeroText)
	}
}

// TestBuildBriefCommentaryPromptExcludesSensitiveDetails 验证 AI 输入只含聚合数值且每行不超过 200 rune。
func TestBuildBriefCommentaryPromptExcludesSensitiveDetails(t *testing.T) {
	// metrics 在正文明细中注入敏感标识与原因，这些字段绝不能进入提示词。
	metrics := DailyBriefMetrics{
		StatDate:       "2026-05-28",
		PressureItems:  []BriefPressureItem{{PurchaseID: 998877, Title: "秘密商品标题", Reason: "秘密压货原因"}},
		ReconcileItems: []BriefReconcileItem{{OrderID: "SECRET-ORDER", CaseType: "refund", Reason: "秘密核对原因"}},
	}
	metrics.Yesterday.GrossCents = 1234
	metrics.Accounts.RuntimeNote = "账号运行时端口未装配，未读取实时在线状态"
	// prompt 是实际模型输入。
	prompt := buildBriefCommentaryPrompt(metrics)
	if prompt.StatDate != metrics.StatDate || prompt.SummaryLines == nil || len(prompt.SummaryLines) == 0 {
		t.Fatalf("提示词元信息或摘要行为空: %+v", prompt)
	}
	// joined 拼接所有摘要行，便于一次性检查敏感子串。
	joined := strings.Join(prompt.SummaryLines, "\n")
	// sensitiveTerms 是注入的标题、采购单号、订单号与自由文本原因。
	sensitiveTerms := []string{"秘密商品标题", "998877", "SECRET-ORDER", "秘密核对原因"}
	// sensitive 是当前敏感子串。
	for _, sensitive := range sensitiveTerms {
		if strings.Contains(joined, sensitive) {
			t.Fatalf("提示词泄露敏感明细 %q: %s", sensitive, joined)
		}
	}
	if !strings.Contains(joined, "12.34") || strings.Contains(joined, "1234 元") {
		t.Fatalf("金额分必须经过 FormatCents 转元: %s", joined)
	}
	// line 是当前摘要行，逐条检查 rune 上限。
	for _, line := range prompt.SummaryLines {
		if utf8.RuneCountInString(line) > DailyBriefPromptSummaryMaxRunes {
			t.Fatalf("摘要行超过 200 rune: %d", utf8.RuneCountInString(line))
		}
	}
}

// TestRenderBriefBodyUsesSevenSectionsAndLimitsDetails 验证正文七段结构、尾注与最多三条明细。
func TestRenderBriefBodyUsesSevenSectionsAndLimitsDetails(t *testing.T) {
	// metrics 构造四条压货与四条对账明细，正文只能展示前三条。
	metrics := DailyBriefMetrics{StatDate: "2026-05-28", FloorIntentNote: DailyBriefFloorIntentNote}
	metrics.PressureItems = []BriefPressureItem{{PurchaseID: 1}, {PurchaseID: 2}, {PurchaseID: 3}, {PurchaseID: 4}}
	metrics.ReconcileItems = []BriefReconcileItem{{CaseType: "a"}, {CaseType: "b"}, {CaseType: "c"}, {CaseType: "d"}}
	// title、body 是固定模板渲染结果。
	title, body := renderBriefBody(metrics, "关注采购成本。")
	if title != "统计日 2026-05-28" {
		t.Fatalf("标题错误: %s", title)
	}
	// sections 是必须出现的业务段落标题。
	sections := []string{"【昨日经营】", "【近7日经营】", "【待办与风险】", "【账号与AI用量】", "【经营点评与关注建议】", "【尾注】", "窗口说明"}
	// section 是当前检查段落。
	for _, section := range sections {
		if !strings.Contains(body, section) {
			t.Fatalf("正文缺少段落 %s: %s", section, body)
		}
	}
	if strings.Contains(body, "采购单 #4") || strings.Contains(body, "类型 d") {
		t.Fatalf("正文明细不得超过三条: %s", body)
	}
	if !strings.Contains(body, DailyBriefAIBudgetNote) || !strings.Contains(body, DailyBriefFloorIntentNote) {
		t.Fatalf("固定尾注缺失: %s", body)
	}
}

// TestGenerateBriefCommentaryComplianceAndFallback 覆盖 AI 合规、错误降级、合法文本和零调用分支。
func TestGenerateBriefCommentaryComplianceAndFallback(t *testing.T) {
	// invalidTexts 覆盖空串、401 rune、外链、私下引流和大小写混合变体。
	invalidTexts := []string{"", "   ", strings.Repeat("长", 401), "见 http://bad", "见 https://bad", "见 wWw.bad", "加微信", "加 Vx", "加 QQ"}
	// invalidText 是当前非法模型输出。
	for _, invalidText := range invalidTexts {
		// ai 是返回当前非法文本的模型替身。
		ai := &fakeBriefTextAI{text: invalidText}
		// service 只装配 AI 端口，规则点评不需要其它端口。
		service := &DailyBriefService{textAI: ai}
		// text、source、note 是合规决策结果。
		text, source, note := service.generateCommentary(context.Background(), 1, DailyBriefMetrics{}, true)
		if source != BriefTextSourceRule || note != "AI 点评未通过合规校验，已改用规则说明" || !strings.Contains(text, "近 7 日") {
			t.Fatalf("非法 AI 文本未按预期回退: input=%q source=%s note=%s", invalidText, source, note)
		}
		if ai.calls != 1 {
			t.Fatalf("允许 AI 时每次只能调用一次: %d", ai.calls)
		}
	}
	// sensitiveError 是含敏感原文的模型错误，不能进入 AINote。
	sensitiveError := errors.New("secret-token-http://internal")
	// errorAI 是错误回退模型。
	errorAI := &fakeBriefTextAI{err: sensitiveError}
	// errorService 是装配错误模型的服务。
	errorService := &DailyBriefService{textAI: errorAI}
	// _, source、note 只需检查来源和受控错误说明。
	_, source, note := errorService.generateCommentary(context.Background(), 1, DailyBriefMetrics{}, true)
	if source != BriefTextSourceRule || note != "模型调用失败，已使用规则说明" || strings.Contains(note, "secret-token") {
		t.Fatalf("模型错误降级泄露或来源错误: source=%s note=%s", source, note)
	}
	// validAI 返回合法点评并带首尾空白。
	validAI := &fakeBriefTextAI{text: "  关注周转并复核成本。  "}
	// validService 是合法 AI 场景服务。
	validService := &DailyBriefService{textAI: validAI}
	// text、source、note 验证 TrimSpace 和 ai 来源。
	text, source, note := validService.generateCommentary(context.Background(), 1, DailyBriefMetrics{}, true)
	if text != "关注周转并复核成本。" || source != BriefTextSourceAI || note != "" {
		t.Fatalf("合法 AI 文本处理错误: %q %s %q", text, source, note)
	}
	// noCallAI 统计未启用和未装配场景的调用次数。
	noCallAI := &fakeBriefTextAI{text: "不应调用"}
	// disabledService 是 useAI=false 的服务。
	disabledService := &DailyBriefService{textAI: noCallAI}
	// _, disabledSource、disabledNote 检查未启用预览的固定降级说明。
	_, disabledSource, disabledNote := disabledService.generateCommentary(context.Background(), 1, DailyBriefMetrics{}, false)
	if disabledSource != BriefTextSourceRule || disabledNote != "预览未启用 AI 点评，使用规则说明" || noCallAI.calls != 0 {
		t.Fatalf("useAI=false 不应调用模型: source=%s note=%s calls=%d", disabledSource, disabledNote, noCallAI.calls)
	}
	// nilAIService 是 AI 端口未装配服务。
	nilAIService := &DailyBriefService{}
	// _, nilSource、nilNote 检查未装配降级说明。
	_, nilSource, nilNote := nilAIService.generateCommentary(context.Background(), 1, DailyBriefMetrics{}, true)
	if nilSource != BriefTextSourceRule || nilNote != "AI 点评端口未装配，已使用规则说明" || noCallAI.calls != 0 {
		t.Fatalf("nil AI 分支错误: source=%s note=%s", nilSource, nilNote)
	}
}
