// ai_intent.go 是 FishBargain 三段式议价的第一段：买家意图与报价提取器。
//
// 它用一次轻量模型调用把买家口语化表达拆成结构化意图，替代脆弱正则作为主判断；
// 但它是可降级组件：超时、预算耗尽、JSON 解析失败或类别非法时，一律确定性回退到
// 既有正则 isBargainMessageText 与 lowestBuyerOfferCents，绝不让意图提取失败阻断成交。
//
// 本文件每次调用最多产生一次模型请求（intentCallsPerAggregation 硬上限），
// 且必须复用 requestAICompletion 的预算钩子与用量记账，不得绕过。
// 本文件属于轻量层用例：模型名由 ai_model_route.go 的层路由决定（ai_light_model 优先，回退 ai_model）。
package engine

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"

	"xianyu-go/internal/db"
)

// intentCallsPerAggregation 是一次聚合回复允许的意图提取模型调用硬上限。
// 它独立于账号预算配置生效：账号未配置任何预算时预算钩子为 nil，此时本常量是唯一防线。
// 计数在 extractBuyerIntent 内逐次核对（见 intentBudgetExceeded），
// 且意图提取的模型请求一律打上 withAINoRetry 标记，使「一次调用」严格等于「一次 HTTP 尝试」。
const intentCallsPerAggregation = 1

// aiTaskTypeIntent 是意图提取与异常分诊共用的用量任务类型。
const aiTaskTypeIntent = "intent"

// buyerIntent 表示买家消息的意图类别。
type buyerIntent string

const (
	// intentInquiry 表示普通询价（问价格、问成色细节），不涉及成交价谈判。
	intentInquiry buyerIntent = "inquiry"
	// intentBargain 表示口语砍价或明确出价。
	intentBargain buyerIntent = "bargain"
	// intentDefect 表示询问瑕疵、成色或配件。
	intentDefect buyerIntent = "defect"
	// intentShipping 表示询问包邮、运费或发货时间。
	intentShipping buyerIntent = "shipping"
	// intentOrderedUnpaid 表示买家已拍下但未付款、等待改价。
	intentOrderedUnpaid buyerIntent = "ordered_unpaid"
	// intentDispute 表示售后争议、退货威胁或平台介入。
	intentDispute buyerIntent = "dispute"
	// intentOffPlatform 表示引导加微信或站外交易，疑似诈骗或引流。
	intentOffPlatform buyerIntent = "off_platform"
	// intentChat 表示普通咨询或寒暄。
	intentChat buyerIntent = "chat"
)

// buyerIntentResult 是意图提取器的结构化输出。
type buyerIntentResult struct {
	// Intent 是识别出的意图类别。
	Intent buyerIntent
	// OfferCents 是买家明确给出的成交价（整数分）；0 表示没有明确出价。
	OfferCents int64
	// Commitment 是买家承诺强度，由模型判定后归一到本文件定义的三档。
	Commitment bargainCommitment
	// Degraded 表示本次结果来自确定性回退而非模型，调用方据此不得信任非议价意图的扩展语义。
	Degraded bool
}

// intentModelPayload 是模型按约定返回的 JSON 结构。
type intentModelPayload struct {
	// Intent 是意图类别字符串，必须是本文件登记的八类之一。
	Intent string `json:"intent"`
	// OfferYuan 是买家明确出价的元金额；缺失或非正数表示没有出价。
	OfferYuan float64 `json:"offer_yuan"`
	// Commitment 是承诺强度字符串，取值为 none、promised 或 ordered_unpaid。
	Commitment string `json:"commitment"`
}

// intentExtractionPrompt 是意图提取的系统提示词。
// 它只要求模型做分类与数字提取，不涉及任何价格策略、底价或授权判断——那些一律由规划器裁决。
const intentExtractionPrompt = `你是闲鱼买家的消息意图分类器。只做分类与数字提取，不做回复、不做价格判断。

把买家消息归入以下八类之一，输出严格的 JSON，不要输出任何其他文字：
- inquiry：普通询价
- bargain：口语砍价或明确出价
- defect：询问瑕疵、成色或配件
- shipping：询问包邮、运费或发货时间
- ordered_unpaid：已拍下但未付款、等待改价
- dispute：售后争议、退货威胁或平台介入
- off_platform：引导加微信或站外交易
- chat：普通咨询或寒暄

JSON 格式：{"intent":"类别","offer_yuan":数字或0,"commitment":"none|promised|ordered_unpaid"}

commitment 判定规则：
- ordered_unpaid：买家明确说已拍下、已下单但还没付款。
- promised：买家明确承诺现在付款或马上拍下。
- none：其他情况，包括只问价、只砍价但没有承诺。

offer_yuan 判定规则：
- 只提取商品成交价出价；运费、邮费、补运费金额一律填 0。
- 没有明确出价时填 0。`

// isKnownBuyerIntent 判断模型返回的意图类别是否在本文件登记的八类之内。
func isKnownBuyerIntent(intent buyerIntent) bool {
	switch intent {
	case intentInquiry, intentBargain, intentDefect, intentShipping,
		intentOrderedUnpaid, intentDispute, intentOffPlatform, intentChat:
		return true
	default:
		return false
	}
}

// normalizeCommitment 把模型返回的承诺字符串归一到本文件定义的三档；非法取值一律按最保守档处理。
func normalizeCommitment(raw string) bargainCommitment {
	// normalized 是去除首尾空白并转小写后的承诺字符串。
	normalized := strings.ToLower(strings.TrimSpace(raw))
	switch bargainCommitment(normalized) {
	case commitmentPromised:
		return commitmentPromised
	case commitmentOrderedUnpaid:
		return commitmentOrderedUnpaid
	default:
		return commitmentNone
	}
}

// fallbackBuyerIntent 是意图提取不可用时的确定性回退结果。
// 议价判定与出价提取都沿用既有正则，保证降级后的行为与接入意图提取之前逐字节一致。
// text 是聚合后的买家消息文本。
func fallbackBuyerIntent(text string) buyerIntentResult {
	// bargain 表示确定性正则是否判定为成交价议价。
	bargain := isBargainMessageText(text)
	// intent 是回退后的意图类别；仅能区分议价与普通咨询。
	intent := intentChat
	if bargain {
		intent = intentBargain
	}
	return buyerIntentResult{
		Intent:     intent,
		OfferCents: lowestBuyerOfferCents(text),
		Commitment: commitmentNone,
		Degraded:   true,
	}
}

// parseBuyerIntentPayload 解析模型返回的意图 JSON。
// 解析失败、意图类别非法、承诺取值非法或出价为负数时返回 ok=false，调用方必须走确定性回退。
// raw 是模型原始输出；返回值分别是归一化后的结果与是否解析成功。
func parseBuyerIntentPayload(raw string) (buyerIntentResult, bool) {
	// trimmed 是去除首尾空白后的模型输出；模型可能包裹代码块围栏，这里一并剥离。
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimPrefix(trimmed, "```json")
	trimmed = strings.TrimPrefix(trimmed, "```")
	trimmed = strings.TrimSuffix(trimmed, "```")
	trimmed = strings.TrimSpace(trimmed)
	if trimmed == "" {
		return buyerIntentResult{}, false
	}
	// payload 是解码后的模型 JSON；非法 JSON 或多余字段都视为解析失败。
	var payload intentModelPayload
	// err 保存 JSON 解码失败的原因；解码失败一律视为解析失败并交由调用方走确定性回退，不做猜测性修复。
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
		return buyerIntentResult{}, false
	}
	// intent 是归一化后的意图类别；非法类别一律拒绝而不是猜测。
	intent := buyerIntent(strings.ToLower(strings.TrimSpace(payload.Intent)))
	if !isKnownBuyerIntent(intent) {
		return buyerIntentResult{}, false
	}
	// offerCents 是把模型给出的元金额换算成的整数分；非正数或非法值一律按没有出价处理。
	offerCents := int64(0)
	if payload.OfferYuan > 0 && payload.OfferYuan < 1_000_000 {
		offerCents = int64(payload.OfferYuan*100 + 0.5)
	}
	return buyerIntentResult{
		Intent:     intent,
		OfferCents: offerCents,
		Commitment: normalizeCommitment(payload.Commitment),
		Degraded:   false,
	}, true
}

// intentBudgetKey 是 context 中意图提取调用计数的私有键类型，避免与其他包的键冲突。
type intentBudgetKey struct{}

// intentBudgetCounter 记录同一次聚合回复内已消耗的意图提取模型调用次数。
// 计数放在 context 上而非调用方参数，使「同一聚合内任何路径再次调用」都能被强制拦截，
// 不依赖调用方是否如实传参。
type intentBudgetCounter struct {
	// used 是已实际发出的意图提取模型调用次数。
	used atomic.Int32
}

// withIntentBudget 为本次聚合回复挂上意图提取调用计数器；重复挂载时复用已有计数器。
// ctx 是本次聚合回复的取消边界；返回值是带计数器的派生上下文。
func withIntentBudget(ctx context.Context) context.Context {
	// exists 表示当前上下文是否已挂载计数器；已挂载时直接复用，避免同一聚合被重复计数清零。
	if _, exists := ctx.Value(intentBudgetKey{}).(*intentBudgetCounter); exists {
		return ctx
	}
	return context.WithValue(ctx, intentBudgetKey{}, &intentBudgetCounter{})
}

// consumeIntentBudget 占用一次意图提取额度并返回是否仍然允许调用。
// ctx 是本次聚合回复的取消边界；已到硬上限时返回 false，调用方必须直接走确定性回退。
func consumeIntentBudget(ctx context.Context) bool {
	// counter 是 context 中的意图提取计数器；未挂载时按不受限处理，由调用方参数守卫兵底。
	counter, ok := ctx.Value(intentBudgetKey{}).(*intentBudgetCounter)
	if !ok || counter == nil {
		return true
	}
	return counter.used.Add(1) <= intentCallsPerAggregation
}

// extractBuyerIntent 执行一次意图提取模型调用；任何失败都确定性回退到正则判定。
// 该方法每次调用最多发出 intentCallsPerAggregation 次模型请求：先由调用方传入的 alreadyUsed 计数守卫，
// 再由 context 上的聚合计数器强制拦截同一聚合内的重复调用，并经 requestAICompletionRouted 复用预算钩子与用量记账
// （任务类型为 intent）。预算耗尽返回 nil 响应时同样走回退。
// 本方法属于轻量层用例：优先使用 ai_light_model，未配置时回退 ai_model；已配置但调用失败时不得静默改用重型模型。
// ctx 是本次议价的取消边界；m 是聚合后的买家消息；aiCfg 是模型连接配置；
// cfg 提供预算上限配置；alreadyUsed 是本次聚合回复已消耗的意图提取调用次数，
// 调用方必须传入本次聚合内的实际已用次数，防止同一聚合被重复调用。
func (a *AIReplierImpl) extractBuyerIntent(ctx context.Context, m ChatMessage, aiCfg *globalAIConfig, cfg *db.AIReplySettings, alreadyUsed int) buyerIntentResult {
	// 硬上限守卫：本次聚合的意图提取调用次数已到上限时不再发出任何模型请求，直接走确定性回退。
	if alreadyUsed >= intentCallsPerAggregation || !consumeIntentBudget(ctx) {
		a.logger.Warn("意图提取调用次数已达本次聚合硬上限，回退正则判定", "chat_id", m.ChatID)
		return fallbackBuyerIntent(m.Text)
	}
	// history 是意图提取专用的最小历史：只带最近若干条对话，帮助识别「已拍下未付款」这类跨轮事实。
	history, _, _, err := a.conversationContext(ctx, m)
	if err != nil {
		a.logger.Warn("读取意图提取上下文失败，回退正则判定", "reason", err)
		return fallbackBuyerIntent(m.Text)
	}
	history = boundAIConversationHistory(history, m.Text)
	// lightModel、lightErr 分别是本次应覆盖的轻量层模型名与读取设置失败的原因。
	// 读取失败属于配置链路问题：不得静默改用重型模型（否则使用者以为轻量层在生效、实际一直按贵模型计费），
	// 因此直接走确定性回退。
	lightModel, lightErr := a.lightModelOverride(ctx)
	if lightErr != nil {
		a.logger.Warn("读取轻量层模型配置失败，回退正则判定", "reason", lightErr)
		return fallbackBuyerIntent(m.Text)
	}
	// route 是本次意图提取生效的层选择；轻量层未配置时文本层逐字等于重型层模型名。
	route := resolveLightModelRoute(aiCfg, lightModel)
	// resp 是意图提取的模型响应；requestErr 是调用失败原因。
	// 任务类型固定为 intent，且禁止传输层重试：一次调用严格对应一次 HTTP 尝试。
	// 轻量模型已配置但调用失败时同样不得静默改用重型模型，直接走确定性回退并由自检暴露。
	resp, requestErr := a.requestAICompletionRouted(ctx, m, aiCfg, route, history, intentExtractionPrompt, cfg.MaxCompletionTokens, cfg, aiTaskTypeIntent, true)
	if requestErr != nil || resp == nil || len(resp.Choices) == 0 {
		if requestErr != nil {
			a.logger.Warn("意图提取调用失败，回退正则判定", "reason", requestErr, "model", route.textModel)
		}
		return fallbackBuyerIntent(m.Text)
	}
	// result、ok 分别是解析后的意图结果与解析是否成功。
	result, ok := parseBuyerIntentPayload(resp.Choices[0].Message.Content)
	if !ok {
		a.logger.Warn("意图提取返回无法解析，回退正则判定")
		return fallbackBuyerIntent(m.Text)
	}
	// 议价判定必须同时通过确定性正则复核：模型不能把明显不含价格意图的消息判成砍价，
	// 也不能在正则明确命中议价词时把消息判成非议价而漏掉成交机会。
	regexBargain := isBargainMessageText(m.Text)
	if result.Intent == intentBargain && !regexBargain {
		a.logger.Warn("意图提取判为砍价但正则未命中，按非议价处理", "chat_id", m.ChatID)
		result.Intent = intentChat
		result.OfferCents = 0
	}
	if regexBargain && result.Intent != intentBargain {
		a.logger.Warn("意图提取漏判砍价，回退正则判定", "chat_id", m.ChatID, "intent", string(result.Intent))
		return fallbackBuyerIntent(m.Text)
	}
	// 出价取模型提取值与确定性提取值中的较低者，防止模型虚报买家出价而提前泄露让价空间。
	regexOffer := lowestBuyerOfferCents(m.Text)
	if regexOffer > 0 && (result.OfferCents == 0 || regexOffer < result.OfferCents) {
		result.OfferCents = regexOffer
	}
	return result
}
