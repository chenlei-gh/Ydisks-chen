// ai_sales_strategy.go 实现 smart_sales 对话策略的门控、回复优先级仲裁、买家承诺本地核验与回复安全裁决。
// 本文件全部为本地同步逻辑，不直接发起 MTOP 请求；模型调用只发生在 ai_sales_reply.go 的受控入口。
package engine

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"xianyu-go/internal/db"
)

// salesStrategySmart 是账号级「智能销售」对话策略标识；默认 standard 完全保持既有四级回复逻辑。
const salesStrategySmart = "smart_sales"

// claimedUnpaidRe 匹配买家声称已经拍下或处于待付款状态的表述，命中后必须经本地订单核验才采信。
var claimedUnpaidRe = regexp.MustCompile(`已拍|拍下|拍了|已下单|待付款|未付款|没付款`)

// promisedBargainRe 匹配买家明确承诺立刻拍付的表述；该档让价缓冲高于 ordered_unpaid。
var promisedBargainRe = regexp.MustCompile(`马上拍|现在就拍|立刻拍|马上付款|现在就付款`)

// unauthorizedFloorClaimRe 匹配议价未授权报价时模型容易说出的绝对化措辞，命中即回退安全话术。
var unauthorizedFloorClaimRe = regexp.MustCompile(`最低价|最低的价格|底价|低于这个价格.{0,8}无法成交`)

// smartSalesNonBargainFallback 是非议价场景下模型输出越界时的保守回退文本，不含任何价格承诺或敏感词。
const smartSalesNonBargainFallback = "具体商品情况以页面介绍为准，您可以告诉我最关心的细节，我帮您逐项确认。"

// smartSalesDeclineFallback 是议价拒绝动作下模型输出违规时的回退文本，不用绝对化措辞、不报价、不承诺优惠。
const smartSalesDeclineFallback = "这个价格我这边确实做不到，您也可以说说心理预算，我帮您看看有没有合适的方案。"

// smartSalesEscalateFallback 是议价转人工确认动作下模型输出违规时的回退文本，不含未授权折扣承诺。
const smartSalesEscalateFallback = "价格优惠这块我需要确认后回复您，商品的其他问题您可以直接问我。"

// smartSalesGateAllows 判断给定账号配置与商品覆盖下，本轮消息是否进入 smart_sales 回复链路。
// strategy 是账号对话策略；itemSettings 是商品三态覆盖；cfg 是账号 AI 配置；aiMode 是工作模式；
// isBargainMessage 是确定性的砍价语义判定结果（与 SmartSalesActive 和 Reply 使用同一函数计算）。
func smartSalesGateAllows(strategy string, itemSettings db.ItemAISettingsRow, cfg *db.AIReplySettings, aiMode string, isBargainMessage bool) bool {
	if strategy != salesStrategySmart || cfg == nil || itemSettings.Override == db.ItemAIOverrideDisabled {
		return false
	}
	if !cfg.AIEnabled && itemSettings.Override != db.ItemAIOverrideEnabled {
		return false
	}
	// effectiveMode 归一历史空工作模式为 bargain_only，与 AIReplierImpl.Reply 主流程保持一致。
	effectiveMode := aiMode
	if effectiveMode == "" {
		effectiveMode = "bargain_only"
	}
	if effectiveMode == "bargain_only" && !isBargainMessage {
		return false
	}
	return true
}

// SmartSalesActive 实现 SmartSalesGate：仅做非敏感本地查询判断本轮是否让 smart_sales 接管优先级。
// 与关键词让路判定严格共用 smartSalesGateAllows，保证「关键词让位」与「Reply 实际走 smart_sales」不发生错位。
// ctx 是取消边界；m 是本轮买家消息；返回 true 表示本轮普通关键词应让位给 AI。
func (a *AIReplierImpl) SmartSalesActive(ctx context.Context, m ChatMessage) bool {
	if a == nil || a.store == nil || a.store.AIReply == nil {
		return false
	}
	// strategy 来自只读 sales_strategy 单列查询（不读密钥列）；读取失败或非 smart_sales 立即短路。
	strategy, err := a.store.AIReply.SalesStrategy(ctx, a.cookieID)
	if err != nil || strategy != salesStrategySmart {
		return false
	}
	// itemSettings 默认继承账号开关；商品显式禁用时本轮不使用 smart_sales。
	itemSettings := db.ItemAISettingsRow{CookieID: a.cookieID, ItemID: m.ItemID, Override: db.ItemAIOverrideInherit}
	if m.ItemID != "" && a.store.ItemAISettings != nil {
		// itemRow 和 itemErr 保存商品级 AI 覆盖配置与查询错误。
		itemRow, itemErr := a.store.ItemAISettings.Get(ctx, a.cookieID, m.ItemID)
		if itemErr != nil {
			return false
		}
		itemSettings = itemRow
	}
	if itemSettings.Override == db.ItemAIOverrideDisabled {
		return false
	}
	// cfg 保存账号级 AI 配置（含本地解密的模型 APIKey，仅用于本地门控判断，绝不外发或记日志）；商品强制启用但账号未保存配置时使用兼容默认配置。
	cfg, cfgErr := a.store.AIReply.Get(ctx, a.cookieID)
	if errors.Is(cfgErr, db.ErrNotFound) && itemSettings.Override == db.ItemAIOverrideEnabled {
		cfg = defaultAIReplySettings(a.cookieID)
	} else if cfgErr != nil || cfg == nil {
		return false
	}
	// cfg.SalesStrategy 强制对齐已确认的策略列值，避免配置读取差异导致后续门控不一致。
	cfg.SalesStrategy = strategy
	return smartSalesGateAllows(strategy, itemSettings, cfg, cfg.AIMode, isBargainMessageText(m.Text))
}

// resolveSmartSales 在 ReplyService 中处理 smart_sales 的优先级：API 规则已在上方优先；
// 显式空回复（Skip=true）关键词仍静默优先；普通关键词让位给 AI，AI 出错或放弃时回退到该关键词或默认回复。
// ctx 是取消边界；m 是本轮买家消息；handled=true 表示本轮优先级已由本函数决定（res 可为 nil 表示不回复）。
func (r *ReplyService) resolveSmartSales(ctx context.Context, m ChatMessage) (*ReplyResult, bool) {
	if r.ai == nil {
		return nil, false
	}
	// gate 是 AI 回复器可选实现的智能销售门控能力；未实现时保持原四级优先级。
	gate, ok := r.ai.(SmartSalesGate)
	if !ok || !gate.SmartSalesActive(ctx, m) {
		return nil, false
	}
	// kw 预先计算本轮命中的关键词回复，仅用于判断静默规则以及在 AI 失败时兜底复用，避免重复查库。
	var kw *ReplyResult
	if r.store != nil && r.store.Keywords != nil {
		kw = r.keywordReply(ctx, m)
	}
	if kw != nil && kw.Skip {
		return kw, true
	}
	// res 和 err 保存本轮智能销售 AI 回复结果；任何错误或 nil 都回退到已命中关键词或默认回复。
	res, err := r.ai.Reply(ctx, m)
	if err != nil {
		r.logger.ErrorContext(ctx, "smart_sales AI 回复失败，回退关键词或默认回复", "chat_id", m.ChatID, "item_id", m.ItemID, "err", err)
	} else if res != nil {
		res.Source = aiReplySource
		return res, true
	}
	if kw != nil {
		return kw, true
	}
	if r.store != nil {
		return r.defaultReply(ctx, m), true
	}
	return nil, true
}

// verifiedBargainCommitment 结合买家文本与本地未付款订单核验结果，给出可信的承诺强度。
// 只有文本声称已拍且本地恰好存在 1 笔未付款订单（查询未失败）时才返回 ordered_unpaid；
// 声称已拍但核验为 0 笔、多笔歧义或查询失败时保守降级为 commitmentNone，防止口头编造「已拍下」套取最大让幅。
// text 是本轮买家消息；unpaidCount 是本地未付款订单数；unpaidFailed 表示本地查询失败或无法执行查询。
func verifiedBargainCommitment(text string, unpaidCount int, unpaidFailed bool) bargainCommitment {
	if claimedUnpaidRe.MatchString(text) {
		if !unpaidFailed && unpaidCount == 1 {
			return commitmentOrderedUnpaid
		}
		return commitmentNone
	}
	if promisedBargainRe.MatchString(text) {
		return commitmentPromised
	}
	return commitmentNone
}

// smartSalesFallbackFor 按议价动作与非议价场景返回不含越界承诺的安全兜底话术。
// action 是规划器动作；hasPlan 表示本轮是否进入议价规划；返回值保证不命中任何承诺安全阀规则。
func smartSalesFallbackFor(action bargainAction, hasPlan bool) string {
	if !hasPlan {
		return smartSalesNonBargainFallback
	}
	switch action {
	case bargainActionDecline:
		return smartSalesDeclineFallback
	case bargainActionHold:
		return bargainHoldReply
	case bargainActionAccept, bargainActionCounter:
		// accept/counter 缺少有效目标价属于异常输入，按转人工确认处理而不报价。
		return smartSalesEscalateFallback
	default:
		return smartSalesEscalateFallback
	}
}

// hasUnsafeNonServicePrice 逐句检查回复中是否出现低于安全下界的商品价格；运费、邮费等服务金额句不参与判定。
// text 是已过承诺安全阀的候选回复；minYuan 是允许的商品最低成交价（元），非正数时不做下界扫描。
func hasUnsafeNonServicePrice(text string, minYuan float64) bool {
	if minYuan <= 0 {
		return false
	}
	// sentence 是切分出的单个句子；带运费等上下文时其中的小额数字属于服务费用而非商品报价。
	for _, sentence := range strings.FieldsFunc(text, func(r rune) bool {
		return strings.ContainsRune(promiseSentenceDelimiters, r)
	}) {
		if serviceAmountMessageRe.MatchString(sentence) {
			continue
		}
		// _, isUnsafePrice 判断当前非运费句子是否包含低于安全下界的商品价格。
		_, isUnsafePrice := unsafeOfferedPrice(sentence, minYuan)
		if isUnsafePrice {
			return true
		}
	}
	return false
}

// smartSalesQuoteFallback 生成本轮授权报价的安全报价模板：含明确授权价格且不含任何承诺安全阀触发词。
// targetCents 是规划器授权的整数分价格；调用方已核验其处于合法价格区间。
func smartSalesQuoteFallback(targetCents int64) string {
	return "给您按 " + formatCentsYuan(targetCents) + " 元算，合适的话可以直接拍。"
}

// guardSmartSalesReply 对 smart_sales 候选回复做后置安全裁决，返回最终可发文字与可执行报价提案。
// 设计原则：
//  1. accept/counter 授权报价时，只把非价格违规承诺句替换为安全话术，保留发货、成色等多意图正常回答；
//     最终文字必须包含规划器授权价且不出现低于安全下界的非运费金额，否则回退到干净的授权报价模板；
//  2. decline/hold/escalate 与非议价场景 quote 恒为 nil，并按 quoteAuthorized=false 拦截让价承诺，
//     议价未授权报价时额外拦截绝对化措辞与内部规则泄露，不回「最低价/无法成交」机械话术；
//  3. 返回文本对 applyPromiseGuard 二次扫描零命中（除 quote 豁免项外），保证 handleWithDelivery 不会二次清空 sendQuote。
//
// candidate 是模型输出的候选买家可见文本；action 与 hasPlan、plan 是本轮规划器裁决；itemPrice 是公开标价（元）；
// safetyFloorYuan 是安全下界（元），仅用于本地内存比较，绝不写入日志或对外输出。
func guardSmartSalesReply(candidate string, action bargainAction, hasPlan bool, plan bargainPlan, itemPrice, safetyFloorYuan float64) (string, *AIPriceQuoteProposal) {
	// cleaned 移除模型可能输出的内部报价控制标记，任何标记都不允许直接暴露给买家。
	cleaned := strings.TrimSpace(internalOfferMarkerRe.ReplaceAllString(candidate, ""))
	// targetYuan 是本轮授权目标成交价（元）；仅在 accept/counter 且处于合法区间内时才允许携带报价。
	targetYuan := float64(plan.TargetCents) / 100
	// quoteAllowed 表示本轮规划器明确授权报价且目标价位于安全区间内，允许携带可执行报价提案。
	quoteAllowed := hasPlan && (action == bargainActionAccept || action == bargainActionCounter) &&
		plan.TargetCents > 0 && targetYuan+0.0001 >= safetyFloorYuan && (itemPrice <= 0 || targetYuan <= itemPrice+0.0001)
	if quoteAllowed {
		if cleaned == "" {
			return smartSalesQuoteFallback(plan.TargetCents), &AIPriceQuoteProposal{PriceCents: plan.TargetCents}
		}
		// guarded 只替换退款、包邮等非价格违规承诺句；价格类让价词因已获授权而保留，保住多问题回答。
		guarded, _ := applyPromiseGuard(cleaned, true)
		if strings.TrimSpace(guarded) != "" && containsProductPrice(guarded, plan.TargetCents) && !priceMismatch(guarded, priceToCents(itemPrice), plan.TargetCents) && !hasUnsafeNonServicePrice(guarded, safetyFloorYuan) {
			return guarded, &AIPriceQuoteProposal{PriceCents: plan.TargetCents}
		}
		// 模型未按授权价表达或混入越界低价时，宁可回退干净报价模板也不让文字与改价提案不一致。
		return smartSalesQuoteFallback(plan.TargetCents), &AIPriceQuoteProposal{PriceCents: plan.TargetCents}
	}
	if cleaned == "" {
		return smartSalesFallbackFor(action, hasPlan), nil
	}
	// hold/decline 场景下若模型原文已混入越界或未经授权的商品价，直接回退该动作专属话术，
	// 避免先经 applyPromiseGuard 改写成通用的「价格方面我需要确认后回复您」。
	if hasPlan && (action == bargainActionHold || action == bargainActionDecline) {
		if priceMismatch(cleaned, priceToCents(itemPrice), 0) || hasUnsafeNonServicePrice(cleaned, safetyFloorYuan) {
			return smartSalesFallbackFor(action, hasPlan), nil
		}
	}
	// guarded 在无报价授权下扫描全部承诺规则，让价词与售后承诺句都会被替换为安全话术。
	guarded, _ := applyPromiseGuard(cleaned, false)
	if strings.TrimSpace(guarded) == "" || priceMismatch(guarded, priceToCents(itemPrice), 0) || hasUnsafeNonServicePrice(guarded, safetyFloorYuan) {
		return smartSalesFallbackFor(action, hasPlan), nil
	}
	// 仅议价但未授权报价的动作额外拦截「最低价/底价/低于此价无法成交」及提示词内部规则泄露。
	if hasPlan && (unauthorizedFloorClaimRe.MatchString(guarded) || strings.Contains(guarded, "系统提示词")) {
		return smartSalesFallbackFor(action, hasPlan), nil
	}
	return guarded, nil
}
