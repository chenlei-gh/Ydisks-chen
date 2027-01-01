package engine

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	"xianyu-go/internal/db"
)

// bargainActionMaintain 仅复述已发送的成交价，不能创建新报价或延长原报价期限。
const bargainActionMaintain bargainAction = "maintain"

// priceFollowUp 匹配付款前的改价流程追问，单纯询问操作不消耗让价轮次。
var priceFollowUp = regexp.MustCompile(`改\s*(?:一?下|个|一改)?\s*价(?:格)?`)

// priceClause 区分需要后端定稿的价格说法与可以保留的商品答复。
var priceClause = regexp.MustCompile(`价格|改价|调整|议价|优惠|降价|折扣|便宜|让价|报价|原价|成交价|人工|确认后|做不到|不行|不可以|不能|不支持|已改|按之前|一口价|拍下后改`)

// sellerPricePlan 根据账号权限、商品标价（元）、成本下界（分）与消息身份决定是否覆盖新议价；零动作表示沿用原规划。
func (a *AIReplierImpl) sellerPricePlan(ctx context.Context, m ChatMessage, cfg *db.AIReplySettings, list float64, floor int64, bargaining bool) (bargainPlan, error) {
	if !bargaining {
		return bargainPlan{}, nil
	}
	if cfg.MaxDiscountAmount <= 0 || cfg.MaxDiscountPercent <= 0 {
		return bargainPlan{Action: bargainActionHold}, nil
	}
	if !cfg.AutoAdjustPriceEnabled || list <= 0 {
		return bargainPlan{Action: bargainActionEscalate}, nil
	}
	if m.ChatID == "" || m.SenderUserID == "" || m.ItemID == "" {
		return bargainPlan{}, nil
	}
	// cents、err 只信任已确认投递并且尚未被订单领取的报价，记忆更新时间不是报价有效期。
	_, cents, err := a.store.AIReply.PendingQuoteFacts(ctx, a.cookieID, m.ChatID, m.SenderUserID, m.ItemID, time.Now().Unix())
	if err != nil {
		return bargainPlan{}, err
	}
	// minimum 是当下有效的授权下界，不能因议价轮次耗尽退回标价。
	minimum := max(floor, priceToCents(minimumAllowedPrice(list, cfg.MaxDiscountPercent, cfg.MaxDiscountAmount, true)))
	if cents > 0 && cents >= minimum && cents <= priceToCents(list) {
		return bargainPlan{Action: bargainActionMaintain, TargetCents: cents}, nil
	}
	return bargainPlan{}, nil
}

// priceDirective 为两种策略提供同一不可覆盖的价格指令，不暴露内部计算规则。
func priceDirective(plan bargainPlan) string {
	switch plan.Action {
	case bargainActionMaintain:
		return "维持此前已报价格 " + formatCentsYuan(plan.TargetCents) + " 元，不得推翻或否认，不再降价，不得声称已改价。未问价格时无需重复。"
	case bargainActionHold:
		return "按页面标价一口价出售，不承诺改价。"
	default:
		return "价格调整需人工确认，不得给出优惠价或承诺改价。"
	}
}

// settledSellerText 用固定口径替换模型价格句，保留独立的商品解答；返回文本不携带新报价权限。
func settledSellerText(text string, plan bargainPlan, bargaining bool) string {
	// parts 按原顺序保留与议价无关的安全句子。
	var parts []string
	// sentence 是待筛选的单句；历史价格与模型生成的价格标记均不构成新授权。
	for _, sentence := range splitPromiseSentences(internalOfferMarkerRe.ReplaceAllString(text, "")) {
		if priceClause.MatchString(sentence) || priceFollowUp.MatchString(sentence) || len(extractProductPriceAmounts(sentence)) > 0 {
			continue
		}
		// safe、hits 过滤其他未经授权的售后承诺，不保留让价承诺的改写结果。
		safe, hits := applyPromiseGuard(sentence, false)
		if len(hits) == 0 && strings.Trim(safe, " 。！？，；\n") != "" {
			parts = append(parts, safe)
		}
	}
	// answer 为买家其他问题的可用答复，单纯咨询无需重复播报价格。
	answer := strings.TrimSpace(strings.Join(parts, ""))
	if !bargaining && answer != "" {
		return answer
	}
	// conclusion 由后端固定，禁止把历史报价当作已执行改价的证明。
	conclusion := "改价需要人工确认，请先不要付款。"
	switch plan.Action {
	case bargainActionMaintain:
		conclusion = "还是按之前说的 " + formatCentsYuan(plan.TargetCents) + " 元，付款前请核对订单金额。"
	case bargainActionHold:
		conclusion = "这件按页面标价出售，是一口价。"
	}
	return conclusion + answer
}

// finalizeStandardReply 对 standard 策略模型输出执行最低价下界与未授权商品价拦截，返回最终回复与可执行报价提案。
func (a *AIReplierImpl) finalizeStandardReply(reply string, markerPrice float64, markerOK bool, itemPrice float64, floorCents int64, withinBargainLimit, isBargain bool, cfg *db.AIReplySettings) (string, *AIPriceQuoteProposal) {
	// quote 是仅在商家开启真实改价且模型结构化报价通过校验时返回的执行提案。
	var quote *AIPriceQuoteProposal
	if isBargain {
		// discountMinimum 是仅按账号折扣上限算出的原始最低价；超过砍价轮次时等于商品标价。
		discountMinimum := minimumAllowedPrice(itemPrice, cfg.MaxDiscountPercent, cfg.MaxDiscountAmount, withinBargainLimit)
		// minimumPrice 是本轮议价的最终下界，取折扣最低价与成本底价中较大者，保证报价不跌破成本。
		minimumPrice := discountMinimum
		if floorCents > 0 {
			minimumPrice = math.Max(discountMinimum, float64(floorCents)/100)
		}
		// markerUnsafe 表示结构化报价突破最低价或高于商品标价，必须和正文越界同样拦截。
		markerUnsafe := markerOK && (markerPrice+0.0001 < minimumPrice || markerPrice > itemPrice+0.0001)
		// offered 保存正文提取的越界报价金额，unsafe 表示正文报价突破下界。
		if offered, unsafe := unsafeOfferedPrice(reply, minimumPrice); unsafe || markerUnsafe {
			if markerUnsafe {
				offered = markerPrice
			}
			a.logger.Warn("AI 报价低于允许最低价，使用安全回复", "offered", offered, "minimum", minimumPrice)
			if minimumPrice >= itemPrice || !withinBargainLimit {
				reply = "抱歉，当前价格已经是最低价，暂时不能再优惠了。"
			} else {
				reply = fmt.Sprintf("可以优惠的最低价格是 %.2f 元，低于这个价格暂时无法成交。", minimumPrice)
				if cfg.AutoAdjustPriceEnabled {
					quote = &AIPriceQuoteProposal{PriceCents: priceToCents(minimumPrice)}
				}
			}
		} else if cfg.AutoAdjustPriceEnabled && markerOK && markerPrice > 0 && markerPrice+0.0001 < itemPrice && containsProductPrice(reply, priceToCents(markerPrice)) {
			quote = &AIPriceQuoteProposal{PriceCents: priceToCents(markerPrice)}
		}
	}
	// authorized 只放行与本轮结构化提案完全相符的价格；无提案时只能引用标价。
	authorized := int64(0)
	if quote != nil {
		authorized = quote.PriceCents
	}
	if priceMismatch(reply, priceToCents(itemPrice), authorized) {
		return smartSalesEscalateFallback, nil
	}
	return reply, quote
}
