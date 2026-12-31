package resale

import (
	"fmt"
	"strings"
	"time"
)

// dailyBriefLocation 是每日简报业务日界固定使用的东八区时区，不受服务器 TZ 环境变量影响。
var dailyBriefLocation = time.FixedZone("Asia/Shanghai", 8*3600)

// DailyBriefWindows 计算东八区昨日与最近 7 个完整自然日的半开 Unix 秒窗口 [start, end) 及触发日期。
// nowUnix 是触发时刻的 Unix 秒；返回昨日窗口 [startYesterday, endYesterday)、近 7 日窗口 [start7d, end7d)
// 以及东八区触发日 runDate（格式 YYYY-MM-DD）；纯函数，不读取系统时钟。
func DailyBriefWindows(nowUnix int64) (startYesterday, endYesterday, start7d, end7d int64, runDate string) {
	// now 是触发时刻在东八区的本地化时间。
	now := time.Unix(nowUnix, 0).In(dailyBriefLocation)
	// todayStart 是东八区当日 00:00:00 对应的时刻。
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, dailyBriefLocation)
	// yStart、yEnd 分别是昨日窗口的起止时刻。
	yStart, yEnd := todayStart.AddDate(0, 0, -1), todayStart
	// w7Start 是最近 7 个完整自然日窗口的起点（7 天前的 00:00:00），终点同为今日 00:00:00。
	w7Start := todayStart.AddDate(0, 0, -7)
	return yStart.Unix(), yEnd.Unix(), w7Start.Unix(), todayStart.Unix(), todayStart.Format("2006-01-02")
}

// buildRuleCommentary 生成确定性的 2–3 句中文经营建议（无外部输入、无外链与引流词）。
// metrics 是已组装的结构化指标；优先级依次为：存在压货 → 存在待核对或自动化人工/死信待办 → 近 7 日实际净利正负与昨日成交。
func buildRuleCommentary(metrics DailyBriefMetrics) string {
	// sentences 按业务优先级收集两到三句建议，避免压货与待办同时存在时输出冗长段落。
	sentences := make([]string, 0, 3)
	if metrics.PressureEnabled && metrics.PressureCount > 0 {
		// pressureSentence 优先提示需要人工复核的超阈值压货件数，不给出任何自动改价承诺。
		pressureSentence := fmt.Sprintf("当前有 %d 件采购单已超过压货阈值，建议优先核对周转天数与成本保护底价，再人工决定是否调整。", metrics.PressureCount)
		sentences = append(sentences, pressureSentence)
	}
	// pendingTotal 汇总待核对、待人工与死信三类需要使用者收口的事项。
	pendingTotal := metrics.ReconcilePendingCount + metrics.AutomationNeedsReviewCount + metrics.AutomationDeadLetterCount
	if pendingTotal > 0 {
		// pendingSentence 分项展示待办规模，提示先核对账务再处理异常自动化任务。
		pendingSentence := fmt.Sprintf("当前待核对 %d 件、自动化待人工 %d 件、死信 %d 件，请先核对账务并人工收口异常任务。",
			metrics.ReconcilePendingCount, metrics.AutomationNeedsReviewCount, metrics.AutomationDeadLetterCount)
		sentences = append(sentences, pendingSentence)
	}
	if len(sentences) == 0 {
		// overviewSentence 在没有高压待办时补足经营复盘建议，确保规则点评至少两句。
		overviewSentence := fmt.Sprintf("昨日成交 %d 单，建议保持采购、成交与退货台账的每日复核。", metrics.Yesterday.SaleCount)
		sentences = append(sentences, overviewSentence)
	}
	if metrics.Last7Days.ActualNetCents > 0 {
		// positiveSentence 同时给出七日盈利事实与昨日成交规模，继续关注周转而非盲目扩张。
		positiveSentence := fmt.Sprintf("近 7 日实际净收益为 %s 元，昨日成交 %d 单；经营净收益为正，继续关注周转与压货。",
			FormatCents(metrics.Last7Days.ActualNetCents), metrics.Yesterday.SaleCount)
		sentences = append(sentences, positiveSentence)
	} else {
		// pressureNetSentence 对零或负收益给出成本与退货损耗复核建议，不掩盖经营压力。
		pressureNetSentence := fmt.Sprintf("近 7 日实际净收益为 %s 元，昨日成交 %d 单；近 7 日实际净利承压或持平，建议复核采购成本与退货损耗。",
			FormatCents(metrics.Last7Days.ActualNetCents), metrics.Yesterday.SaleCount)
		sentences = append(sentences, pressureNetSentence)
	}
	return strings.Join(sentences, "\n")
}

// buildBriefCommentaryPrompt 从结构化指标构造仅含聚合数值摘要行的模型输入（严禁包含标题、单号、原因或买家标识）。
// metrics 是已组装的结构化指标；返回统计日与摘要行列表（单条摘要行截断到 DailyBriefPromptSummaryMaxRunes 字符内）。
func buildBriefCommentaryPrompt(metrics DailyBriefMetrics) BriefCommentaryPrompt {
	// accountRuntimeLine 只描述账号运行状态聚合计数或受控不可用说明，不包含账号标识。
	accountRuntimeLine := fmt.Sprintf("在线 %d，凭证失效 %d，其它状态 %d", metrics.Accounts.AccountOnline,
		metrics.Accounts.AccountAuthExpired, metrics.Accounts.AccountRuntimeOther)
	if !metrics.Accounts.RuntimeAvailable {
		accountRuntimeLine = metrics.Accounts.RuntimeNote
	}
	// rawLines 是第 2–5 段对应的聚合摘要，金额均由分转换为元，绝不拼接任何明细标识或自由文本原因。
	rawLines := []string{
		fmt.Sprintf("昨日：成交 %d 单，毛利 %s 元，平台费 %s 元，预估净利 %s 元，实际退货损失 %s 元，实际净利 %s 元，退货标记 %d 单，成本未知 %d 单",
			metrics.Yesterday.SaleCount, FormatCents(metrics.Yesterday.GrossCents), FormatCents(metrics.Yesterday.PlatformFeeCents),
			FormatCents(metrics.Yesterday.EstimatedNetCents), FormatCents(metrics.Yesterday.WindowReturnLossCents),
			FormatCents(metrics.Yesterday.ActualNetCents), metrics.Yesterday.ReturnedSaleCount, metrics.Yesterday.UnknownCostSales),
		fmt.Sprintf("近 7 日：成交 %d 单，毛利 %s 元，平台费 %s 元，预估净利 %s 元，实际退货损失 %s 元，实际净利 %s 元",
			metrics.Last7Days.SaleCount, FormatCents(metrics.Last7Days.GrossCents), FormatCents(metrics.Last7Days.PlatformFeeCents),
			FormatCents(metrics.Last7Days.EstimatedNetCents), FormatCents(metrics.Last7Days.WindowReturnLossCents), FormatCents(metrics.Last7Days.ActualNetCents)),
		fmt.Sprintf("待办：压货开关 %t，阈值 %d 天，超阈值 %d 件；待核对 %d 件；自动化待人工 %d 件，死信 %d 件",
			metrics.PressureEnabled, metrics.PressureThresholdDays, metrics.PressureCount, metrics.ReconcilePendingCount,
			metrics.AutomationNeedsReviewCount, metrics.AutomationDeadLetterCount),

		fmt.Sprintf("账号：总数 %d，启用 %d，禁用 %d；%s", metrics.Accounts.AccountTotal, metrics.Accounts.AccountEnabled,
			metrics.Accounts.AccountDisabled, accountRuntimeLine),
		fmt.Sprintf("昨日 AI：转卖调用 %d 次、失败 %d 次、token %d；账号调用 %d 次、失败 %d 次、token %d",
			metrics.Yesterday.ResaleCalls, metrics.Yesterday.ResaleFailedCalls, metrics.Yesterday.ResaleTotalTokens,
			metrics.Yesterday.AccountCalls, metrics.Yesterday.AccountFailedCalls, metrics.Yesterday.AccountTotalTokens),
		fmt.Sprintf("近 7 日 AI：转卖调用 %d 次、失败 %d 次、token %d；账号调用 %d 次、失败 %d 次、token %d；去噪降级 %d 批",
			metrics.Last7Days.ResaleCalls, metrics.Last7Days.ResaleFailedCalls, metrics.Last7Days.ResaleTotalTokens,
			metrics.Last7Days.AccountCalls, metrics.Last7Days.AccountFailedCalls, metrics.Last7Days.AccountTotalTokens, metrics.DenoiseDegradedBatches7d),
	}
	// summaryLines 保存逐条截断后的非 nil 聚合摘要，避免异常长值进入模型上下文。
	summaryLines := make([]string, 0, len(rawLines))
	// line 是当前待截断的聚合摘要文本。
	for _, line := range rawLines {
		summaryLines = append(summaryLines, clipVisionRunes(line, DailyBriefPromptSummaryMaxRunes))
	}
	return BriefCommentaryPrompt{StatDate: metrics.StatDate, SummaryLines: summaryLines}
}

// renderBriefBody 按固定七段结构渲染纯文本简报正文；全部数字来自 metrics，点评文本只来自已通过校验的入参。
// metrics 是结构化指标；commentary 是已生成或回退后的点评文本；返回简报标题（"统计日 "+StatDate）与完整正文。
func renderBriefBody(metrics DailyBriefMetrics, commentary string) (title, body string) {
	// builder 按七段固定结构累积正文，避免多次拼接产生额外大字符串。
	var builder strings.Builder
	fmt.Fprintf(&builder, "转卖每日经营与待办简报（统计日 %s）\n", metrics.StatDate)
	fmt.Fprintf(&builder, "【昨日经营】\n成交 %d 单；毛利 %s 元；平台服务费 %s 元；预估净利 %s 元；窗口实际退货损失 %s 元；实际净利 %s 元；已退货标记成交 %d 单；成本未知 %d 单。\n",
		metrics.Yesterday.SaleCount, FormatCents(metrics.Yesterday.GrossCents), FormatCents(metrics.Yesterday.PlatformFeeCents),
		FormatCents(metrics.Yesterday.EstimatedNetCents), FormatCents(metrics.Yesterday.WindowReturnLossCents),
		FormatCents(metrics.Yesterday.ActualNetCents), metrics.Yesterday.ReturnedSaleCount, metrics.Yesterday.UnknownCostSales)
	fmt.Fprintf(&builder, "【近7日经营】\n成交 %d 单；毛利 %s 元；预估净利 %s 元；实际退货损失 %s 元；实际净利 %s 元。\n",
		metrics.Last7Days.SaleCount, FormatCents(metrics.Last7Days.GrossCents), FormatCents(metrics.Last7Days.EstimatedNetCents),
		FormatCents(metrics.Last7Days.WindowReturnLossCents), FormatCents(metrics.Last7Days.ActualNetCents))
	// pressureStatus 是面向使用者的压货开关中文状态。
	pressureStatus := "关"
	if metrics.PressureEnabled {
		pressureStatus = "开"
	}
	fmt.Fprintf(&builder, "【待办与风险】\n压货提醒：%s；阈值 %d 天；超阈值 %d 件。\n", pressureStatus, metrics.PressureThresholdDays, metrics.PressureCount)
	// pressureLimit 限定正文最多展示三条压货摘要，完整聚合计数不受影响。
	pressureLimit := min(3, len(metrics.PressureItems))
	// pressureIndex 是当前展示的压货明细下标，仅用于正文序号。
	for pressureIndex := 0; pressureIndex < pressureLimit; pressureIndex++ {
		// item 是当前压货采购单摘要，采购单号仅供本人核对，不进入 AI 提示词。
		item := metrics.PressureItems[pressureIndex]
		fmt.Fprintf(&builder, "第%d条：采购单 #%d，压货 %d 天，建议参考价 %s 元。\n", pressureIndex+1, item.PurchaseID, item.PressureDays, FormatCents(item.SuggestedPriceCents))
	}
	fmt.Fprintf(&builder, "待核对 %d 件；自动化待人工 %d 件；死信任务 %d 件。\n", metrics.ReconcilePendingCount,
		metrics.AutomationNeedsReviewCount, metrics.AutomationDeadLetterCount)
	// reconcileLimit 限定正文最多展示三条对账类型与金额，避免正文被明细淹没。
	reconcileLimit := min(3, len(metrics.ReconcileItems))
	// reconcileIndex 是当前展示的对账明细下标。
	for reconcileIndex := 0; reconcileIndex < reconcileLimit; reconcileIndex++ {
		// item 是当前对账摘要，正文只展示类型与金额，不扩散订单号和原因。
		item := metrics.ReconcileItems[reconcileIndex]
		fmt.Fprintf(&builder, "第%d条：类型 %s，金额 %s 元。\n", reconcileIndex+1, item.CaseType, FormatCents(item.AmountCents))
	}
	fmt.Fprintf(&builder, "【账号与AI用量】\n账号总数 %d，启用 %d，禁用 %d。\n", metrics.Accounts.AccountTotal, metrics.Accounts.AccountEnabled, metrics.Accounts.AccountDisabled)
	if metrics.Accounts.RuntimeAvailable {
		fmt.Fprintf(&builder, "运行时：在线 %d，凭证失效 %d，其它状态 %d。\n", metrics.Accounts.AccountOnline,
			metrics.Accounts.AccountAuthExpired, metrics.Accounts.AccountRuntimeOther)
	} else {
		fmt.Fprintf(&builder, "运行时：%s。\n", metrics.Accounts.RuntimeNote)
	}
	fmt.Fprintf(&builder, "昨日转卖 AI：调用 %d，失败 %d，token %d；账号 AI：调用 %d，失败 %d，token %d。\n",
		metrics.Yesterday.ResaleCalls, metrics.Yesterday.ResaleFailedCalls, metrics.Yesterday.ResaleTotalTokens,
		metrics.Yesterday.AccountCalls, metrics.Yesterday.AccountFailedCalls, metrics.Yesterday.AccountTotalTokens)
	fmt.Fprintf(&builder, "近 7 日转卖 AI：调用 %d，失败 %d，token %d；账号 AI：调用 %d，失败 %d，token %d；去噪降级 %d 批。\n",
		metrics.Last7Days.ResaleCalls, metrics.Last7Days.ResaleFailedCalls, metrics.Last7Days.ResaleTotalTokens,
		metrics.Last7Days.AccountCalls, metrics.Last7Days.AccountFailedCalls, metrics.Last7Days.AccountTotalTokens, metrics.DenoiseDegradedBatches7d)
	fmt.Fprintf(&builder, "【经营点评与关注建议】\n%s\n", commentary)
	fmt.Fprintf(&builder, "【尾注】\n%s；昨日意向标记去重会话 %d 个。\n%s\n", metrics.FloorIntentNote, metrics.TaggedConversationCount, DailyBriefAIBudgetNote)
	fmt.Fprintf(&builder, "窗口说明：昨日 [%d, %d)，近 7 日 [%d, %d)（均为 Unix 秒，左闭右开）。",
		metrics.WindowStartUnix, metrics.WindowEndUnix, metrics.SevenDayStartUnix, metrics.SevenDayEndUnix)
	return "统计日 " + metrics.StatDate, builder.String()
}
