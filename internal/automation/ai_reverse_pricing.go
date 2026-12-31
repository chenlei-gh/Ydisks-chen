package automation

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
)

// reversePricingDailyLimit 是单个账号在统计窗口内允许产生的反向改价终态决策上限。
// 上限按「决策条数」而不是「平台请求次数」计：被本地闸门拦下的 skipped 决策同样占用额度，
// 否则一次反复被拦下的尝试可以在闸门层面永远不计数，调用方就能无限制地反复查询候选订单。
const reversePricingDailyLimit = 5

// reversePricingDailyWindow 是日上限的统计窗口长度；采用滚动 24 小时而不是自然日，
// 避免跨零点瞬间出现两倍额度的突发平台请求。
const reversePricingDailyWindow = 24 * time.Hour

// reversePricingActionLabel 是反向改价人工处理通知的环节名称，刻意区别于正向路径的「AI 自动改价」，
// 让用户在同一条通知列表里能分清是哪条链路停下来需要人工介入。
const reversePricingActionLabel = "AI 反向改价"

// reversePricingPlatformAmountLimitCents 是平台单个订单金额上限（1 亿分），与正向路径的数量折算边界保持同一口径。
const reversePricingPlatformAmountLimitCents = 100000000

// reversePricingPacingContext 在发起反向改价平台请求前给上下文打上后台批量节流标记。
// 自动化现有改价路径经由 openShipmentConsignSession 从传入上下文派生 MTOP 请求上下文，
// 因此在这里包裹即可让 AdjustOrderPriceContext 走 5 秒账号级间隔，而不是默认的 2 秒。
// 它是包级变量只为让测试注入记录型替身、断言编排确实包裹了后台节流；生产装配不得替换它。
var reversePricingPacingContext = func(ctx context.Context) context.Context {
	return mtop.WithBackgroundPacing(ctx)
}

// reversePricingAmbiguousKey 生成「候选订单歧义」人工处理通知的稳定幂等键。
// accountID、chatID、quoteID 共同定位是哪一次聊天谈拢的价格在哪一个账号上无法唯一定位订单；
// 前缀与正向路径的 manual-intervention:ai-pricing 完全不同，两条链路的告警互不覆盖。
func reversePricingAmbiguousKey(accountID, chatID string, quoteID int64) string {
	return fmt.Sprintf("manual-intervention:reverse-pricing-ambiguous:%s:%s:%d", accountID, chatID, quoteID)
}

// reversePricingUncertainKey 生成「改价结果不确定」人工处理通知的稳定幂等键。
// accountID 与 quoteID 足以定位同一次决策；同一条报价只会产生一次终态决策，因此该键天然不重复。
func reversePricingUncertainKey(accountID string, quoteID int64) string {
	return fmt.Sprintf("manual-intervention:reverse-pricing-uncertain:%s:%d", accountID, quoteID)
}

// notifyReversePricingManualIntervention 在反向改价需要人工介入时发送独立的人工处理通知。
//
// ctx 是调用方上下文（调用方已用 newAutomationRunCompensationContext 保证取消后仍能入队）；
// task 提供账号、订单、商品、买家和会话事实；reason 是不含凭证明文的中文原因；
// idempotencyKey 由调用方按场景生成，前缀与正向 AI 改价路径的 manual-intervention:ai-pricing 完全不同，
// 因此两条链路的告警不会互相覆盖或互相去重。
// 本方法无返回值：通知是尽力而为的辅助告警，通知失败不得回滚已经落库的审计与报价终态。
func (c *Center) notifyReversePricingManualIntervention(ctx context.Context, task Task, reason, idempotencyKey string) {
	c.notifications.notifyManualIntervention(ctx, task, reversePricingActionLabel, reason, idempotencyKey)
}

// reversePricingAudit 返回反向改价审计仓储。
// 仓储由组合根挂在 Store 上，上层只经由这个窄入口读写审计事实，不得触碰裸连接；
// 返回 nil 表示聚合未装配该仓储（仅可能出现在裁剪过的测试夹具里），调用方必须按不可用处理而不是 panic。
func (c *Center) reversePricingAudit() *db.AIReversePricingRuns {
	if c == nil || c.store == nil {
		return nil
	}
	return c.store.AIReversePricing
}

// reversePricingAllowed 读取并判定反向改价的双开关。
//
// ctx 是调用方上下文；accountID 是被判定的账号标识。
// 返回值表示两个开关是否同时为真；读取失败时返回 false 与错误，调用方绝不能把读取失败当成开启放行。
//
// 判定口径：reverse_price_enabled 与 auto_adjust_price_enabled 必须同时为真。
// ai_enabled 刻意不参与判定：它是 AI 议价与固定规则改价之间的互斥维度，
// 把反向改价绑上去会让本能力在商家没有开启 AI 议价时无法独立启用，也会与既有互斥体系纠缠。
// 反向改价默认关闭：迁移把 reverse_price_enabled 的默认值落为关闭，未显式开启的账号一律不接管任何事件。
func (c *Center) reversePricingAllowed(ctx context.Context, accountID string) (bool, error) {
	// autoAdjustEnabled 是账号的真实自动改价开关；反向改价必须与它同时为真，单独开启反向开关不会改任何订单价格。
	_, autoAdjustEnabled, modeErr := c.store.AIReply.PricingMode(ctx, accountID)
	if modeErr != nil {
		return false, fmt.Errorf("读取自动改价开关: %w", modeErr)
	}
	if !autoAdjustEnabled {
		return false, nil
	}
	// reverseEnabled 是独立的反向改价开关；迁移默认值为关闭，没有配置行的账号同样按关闭处理。
	reverseEnabled, reverseErr := c.store.AIReply.ReversePricingEnabled(ctx, accountID)
	if reverseErr != nil {
		return false, fmt.Errorf("读取反向改价开关: %w", reverseErr)
	}
	return reverseEnabled, nil
}

// recordReversePricingSkip 记录一次「被本地闸门拦下」的跳过决策，并按需推送人工处理通知。
//
// ctx 是调用方上下文；task 是本次事件事实（订单号可能为空，表示没有锁定任何订单）；
// run 是待追加的审计事实，status 固定为 skipped、price_cents 固定为 0，表示本次没有向平台提交任何目标价；
// reason 是中文原因摘要；idempotencyKey 为空串时只写审计不推送通知，非空时按该键推送一次人工处理通知。
// 返回值固定为 true（本次事件已被反向改价链路做出终态决策）与可能的审计写入错误。
//
// 跳过决策不领取也不收口报价：报价保持 pending，正向拍下改价路径不受影响。
// 但审计的 (cookie_id, quote_id) 唯一约束会永久占用该报价，因此同一条报价不会被反向改价再次评估，
// 这正是「禁止自动重放同一报价」的数据层保证；审计写入失败必须显式报错，不得静默吞掉。
func (c *Center) recordReversePricingSkip(ctx context.Context, task Task, run db.AIReversePricingRun, reason, idempotencyKey string) (bool, error) {
	// settleCtx 保证事件上下文取消后审计与通知仍有独立的收口预算，不会留下「已决策但无留痕」的空洞。
	settleCtx, settleCancel := newAutomationRunCompensationContext(ctx)
	defer settleCancel()
	// auditErr 是审计追加错误；它必须暴露出来，否则日上限会少算一次真实决策。
	_, auditErr := c.reversePricingAudit().Append(settleCtx, run)
	if auditErr != nil {
		return true, fmt.Errorf("记录反向改价跳过审计: %w", auditErr)
	}
	if idempotencyKey != "" {
		c.notifyReversePricingManualIntervention(settleCtx, task, reason, idempotencyKey)
	}
	return true, nil
}

// settleReversePricing 收口一次已经联系过平台的反向改价决策。
//
// ctx 是调用方上下文；task 是带候选订单事实的事件；accountID 是执行账号；
// quote 是已原子领取并绑定到候选订单的报价；candidate 是唯一候选订单；priceCents 是实际提交给平台的目标总价（分）；
// status 与 errorMessage 是本次决策的终态及不含凭证明文的原因摘要；adjustErr 是平台改价的最终结果；nowUnix 是决策时间。
// 返回值固定为 true（本次事件已被反向改价链路消费）与需要上抛的错误。
//
// 收口顺序不可调换：先写审计（日上限的权威数据源），再收口报价终态，最后按需推送人工处理通知。
// 审计先写保证即使报价收口失败或进程中断，本次决策也已经在频率闸门里留下痕迹。
// 结果不确定一律收敛为 needs_review 并推送独立前缀的人工处理通知，禁止任何形式的自动重放。
func (c *Center) settleReversePricing(ctx context.Context, task Task, accountID string, quote *db.AIBargainQuote, candidate db.OrderRow, priceCents int64, status, errorMessage string, adjustErr error, nowUnix int64) (bool, error) {
	// settleCtx 保证事件上下文取消后审计、报价收口和通知仍有独立的收口预算。
	settleCtx, settleCancel := newAutomationRunCompensationContext(ctx)
	defer settleCancel()
	// run 是本次决策的审计事实；order_id 取唯一候选订单号，price_cents 是实际提交给平台的目标总价。
	run := db.AIReversePricingRun{
		CookieID:      accountID,
		QuoteID:       quote.ID,
		ChatID:        quote.ChatID,
		BuyerID:       quote.BuyerID,
		ItemID:        quote.ItemID,
		OrderID:       candidate.OrderID,
		PriceCents:    priceCents,
		Status:        status,
		ErrorMessage:  errorMessage,
		CreatedAtUnix: nowUnix,
	}
	// auditErr 是审计追加错误；写入失败必须上抛，否则日上限会少算一次真实决策。
	_, auditErr := c.reversePricingAudit().Append(settleCtx, run)
	if auditErr != nil {
		c.logger.Error("反向改价审计写入失败", "account", accountID, "quote_id", quote.ID, "order_id", candidate.OrderID, "err", auditErr)
	}
	// finishErr 是报价终态保存错误；它决定远端已成功时是否必须升级为人工核对。
	finishErr := c.store.AIReply.FinishQuote(settleCtx, quote.ID, status, errorMessage)
	if finishErr != nil {
		if adjustErr == nil && status == "adjusted" {
			// 平台已明确改价成功但本地无法确认，必须提醒用户核对订单价格，并按结果未知上抛，禁止自动重放。
			c.notifyReversePricingManualIntervention(settleCtx, task, "闲鱼已完成反向改价，但本地状态保存失败，请核对订单价格", reversePricingUncertainKey(accountID, quote.ID))
			return true, uncertainAction(fmt.Errorf("闲鱼已完成反向改价，但本地状态保存失败: %w", finishErr))
		}
		if status == "needs_review" {
			c.notifyReversePricingManualIntervention(settleCtx, task, "反向改价结果不确定且本地状态保存失败，请核对订单价格", reversePricingUncertainKey(accountID, quote.ID))
		}
		return true, errors.Join(adjustErr, fmt.Errorf("保存反向改价报价状态: %w", finishErr), auditErr)
	}
	if status == "needs_review" {
		c.notifyReversePricingManualIntervention(settleCtx, task, "反向改价结果不确定，平台可能已改价，请核对订单价格", reversePricingUncertainKey(accountID, quote.ID))
	}
	if auditErr != nil {
		if status == "adjusted" {
			// 平台已明确改价成功但本次决策没有留下审计：日上限会少算一次真实触达，必须提醒用户并禁止自动重放。
			c.notifyReversePricingManualIntervention(settleCtx, task, "闲鱼已完成反向改价，但本次决策的审计记录写入失败，请核对订单价格", reversePricingUncertainKey(accountID, quote.ID))
			return true, uncertainAction(fmt.Errorf("闲鱼已完成反向改价，但审计记录写入失败: %w", auditErr))
		}
		return true, errors.Join(adjustErr, auditErr)
	}
	if adjustErr != nil {
		return true, adjustErr
	}
	c.logger.Info("反向改价已应用到未付款订单", "account", accountID, "order_id", candidate.OrderID, "quote_id", quote.ID, "price_cents", priceCents)
	return true, nil
}

// HandleAIReversePricing 处理一次「先拍后砍」反向自动改订单价请求。
//
// ctx 是调用方上下文；task 提供账号、会话、买家、商品四维事实，订单号不作为输入，
// 它由「同一买家 + 同一商品」的未付款候选唯一性决定。
// 返回值 handled 为 true 表示本次事件已被反向改价链路做出终态决策，调用方不得再执行其他改价动作；
// handled 为 false 表示反向改价完全没有参与（开关关闭、事实不足、无报价、无候选、报价已被其它订单领取），调用方继续原有流程。
//
// 默认关闭：reverse_price_enabled 与 auto_adjust_price_enabled 任一为假都直接返回 false，既不接管事件也不写审计。
//
// 平台请求频率红线：一次调用最多发起一次平台改价，绝不循环、绝不批量、绝不按候选扇出。
// 候选多于一笔时不猜单，直接转人工；候选为零时不执行、不写审计、不消费报价。
// 真正联系平台前必须经由 reversePricingPacingContext 包裹上下文，使 MTOP 走后台批量节流（账号级 5 秒间隔）。
// 风控验证、登录会话失效、Token 无法恢复或结果不确定一律收敛为 needs_review 并推送人工处理通知，禁止自动重放。
//
// 本方法由 engine 回复服务在 AI 报价确认发送并落库后异步旁路调用，仅接受 TriggerAIQuoteSent 触发；不进入 handleTask。
func (c *Center) HandleAIReversePricing(ctx context.Context, task Task) (bool, error) {
	if c == nil || c.store == nil || c.store.AIReply == nil || c.store.Orders == nil || c.store.AIReversePricing == nil || c.logger == nil {
		return false, nil
	}
	// 白名单守卫：非报价发送事件（如订单创建、已付款、待刀成系统提示）一律不触发反向改价，避免与既有事件流重复改价。
	if task.TriggerType != TriggerAIQuoteSent {
		return false, nil
	}
	// accountID、chatID、buyerID、itemID 分别是账号、会话、买家、商品标识；四个值都先清理空白，避免历史事件里的空格让匹配落空。
	accountID, chatID, buyerID, itemID := strings.TrimSpace(task.AccountID), strings.TrimSpace(task.ChatID), strings.TrimSpace(task.BuyerID), strings.TrimSpace(task.ItemID)
	if accountID == "" || chatID == "" || buyerID == "" || itemID == "" {
		return false, nil
	}
	// allowed 表示双开关是否同时为真；allowErr 非空表示开关读取失败，绝不能按开启放行。
	allowed, allowErr := c.reversePricingAllowed(ctx, accountID)
	if allowErr != nil {
		return false, allowErr
	}
	if !allowed {
		return false, nil
	}
	// nowUnix 是本次决策使用的 UTC 时间戳，同时用于报价有效期判定、审计时间列和日上限窗口起点。
	nowUnix := time.Now().UTC().Unix()
	// quoteID 是该会话当前可用于反向改价的最新待领取报价主键；零表示没有可消费的报价。
	quoteID, quoteErr := c.store.AIReply.LatestPendingQuoteID(ctx, accountID, chatID, buyerID, itemID, nowUnix)
	if quoteErr != nil {
		return false, fmt.Errorf("读取反向改价可用报价: %w", quoteErr)
	}
	if quoteID == 0 {
		c.logger.Debug("会话没有可用于反向改价的有效报价，不执行", "account", accountID, "chat_id", chatID, "item_id", itemID)
		return false, nil
	}
	// decided 是该报价已经产生的终态决策；非空表示本报价已被评估过，重复事件必须直接停止。
	// 这一步是「禁止自动重放同一报价」的应用层预检：没有它，反复制约的候选查询会反复尝试写审计并撞上唯一约束。
	decided, decidedErr := c.reversePricingAudit().FindByQuote(ctx, accountID, quoteID)
	if decidedErr != nil {
		return false, fmt.Errorf("查询反向改价报价决策: %w", decidedErr)
	}
	if decided != nil {
		c.logger.Debug("该 AI 报价已产生反向改价终态决策，忽略重复事件", "account", accountID, "quote_id", quoteID, "status", decided.Status)
		return false, nil
	}
	// candidates 是同一买家在同一商品下的全部未付款订单；仓储层刻意不做任何截断，多候选必须全部返回。
	candidates, candidateErr := c.store.Orders.FindUnpaidByBuyerAndItem(ctx, accountID, buyerID, itemID)
	if candidateErr != nil {
		return false, fmt.Errorf("查询反向改价未付款候选订单: %w", candidateErr)
	}
	if len(candidates) == 0 {
		// 候选为零时不写审计、不消费报价：报价仍可能在订单出现后被重新评估，写审计会永久消耗它的唯一性。
		c.logger.Debug("没有未付款候选订单，反向改价不执行", "account", accountID, "chat_id", chatID, "item_id", itemID, "quote_id", quoteID)
		return false, nil
	}
	if len(candidates) > 1 {
		// ambiguousRun 是歧义决策的审计事实；order_id 留空表示本次没有锁定任何订单，price_cents 为 0 表示没有向平台提交任何目标价。
		ambiguousRun := db.AIReversePricingRun{
			CookieID:      accountID,
			QuoteID:       quoteID,
			ChatID:        chatID,
			BuyerID:       buyerID,
			ItemID:        itemID,
			Status:        "skipped",
			ErrorMessage:  "同一买家在该商品下存在多笔未付款订单，无法唯一定位改价目标",
			CreatedAtUnix: nowUnix,
		}
		// ambiguousReason 是推送给用户的中文原因；只给出候选笔数，不回显任何订单正文或账号凭证。
		ambiguousReason := fmt.Sprintf("同一买家在该商品下存在 %d 笔未付款订单，无法唯一定位改价目标，请人工确认后处理", len(candidates))
		return c.recordReversePricingSkip(ctx, task, ambiguousRun, ambiguousReason, reversePricingAmbiguousKey(accountID, chatID, quoteID))
	}
	// candidate 是唯一候选订单；只有恰好一笔时才允许继续，多候选已在上方转人工。
	candidate := candidates[0]
	// sinceUnix 是日上限统计窗口的起点（Unix 秒，含边界），即当前时间往前推一个滚动窗口长度。
	sinceUnix := time.Unix(nowUnix, 0).UTC().Add(-reversePricingDailyWindow).Unix()
	// used 是该窗口内已经产生的反向改价决策条数；countErr 是统计查询错误，统计失败时不得继续执行。
	used, countErr := c.reversePricingAudit().CountSince(ctx, accountID, sinceUnix)
	if countErr != nil {
		return false, fmt.Errorf("统计账号反向改价日上限: %w", countErr)
	}
	if used >= reversePricingDailyLimit {
		// limitedRun 是触达日上限的跳过审计；order_id 记录本来会被改价的那笔订单，便于人工核对。
		limitedRun := db.AIReversePricingRun{
			CookieID:      accountID,
			QuoteID:       quoteID,
			ChatID:        chatID,
			BuyerID:       buyerID,
			ItemID:        itemID,
			OrderID:       candidate.OrderID,
			Status:        "skipped",
			ErrorMessage:  "账号反向改价日上限已用尽，本次不执行",
			CreatedAtUnix: nowUnix,
		}
		c.logger.Warn("账号反向改价日上限已用尽，本次不执行", "account", accountID, "order_id", candidate.OrderID, "quote_id", quoteID, "used", used, "limit", reversePricingDailyLimit)
		// 触达日上限只写审计与日志，不推送人工处理通知：这是可预期的频率保护，重复告警会淹没真正需要人工介入的歧义与不确定结果。
		return c.recordReversePricingSkip(ctx, task, limitedRun, "", "")
	}
	// quote 是原子领取后绑定到唯一候选订单的报价；领取同时把同一账号下其它订单的重复消费挡在门外。
	quote, claimErr := c.store.AIReply.ClaimPendingQuote(ctx, accountID, chatID, buyerID, itemID, candidate.OrderID, nowUnix)
	if errors.Is(claimErr, db.ErrAIBargainQuoteAlreadyClaimed) {
		c.logger.Debug("候选订单已绑定过 AI 报价，反向改价不接管", "account", accountID, "order_id", candidate.OrderID)
		return false, nil
	}
	if claimErr != nil {
		return false, fmt.Errorf("领取反向改价报价: %w", claimErr)
	}
	if quote == nil {
		c.logger.Debug("反向改价报价已被并发领取或已过期，不执行", "account", accountID, "order_id", candidate.OrderID)
		return false, nil
	}
	// priceTask 是补上唯一候选订单事实后的任务快照；改价动作与后续通知都以它为输入，订单号不再依赖调用方事件。
	// 审计一律以领取到的 quote.ID 为准而不是预检读到的 quoteID：若两者因并发插入而不一致，
	// 报价已被领取并绑定到本订单的那一条才是本次决策真正消费的报价。
	priceTask := task
	priceTask.OrderID = candidate.OrderID
	priceTask.Quantity = candidate.Quantity
	// targetPriceCents 是报价单价按候选订单购买数量折算后的目标总价，单位为分。
	targetPriceCents := quote.PriceCents
	// quantity 是候选订单事实中的购买数量；缺失或非法时按单件处理。
	quantity := parsePositiveInt(candidate.Quantity)
	if quantity > 1 {
		if quote.PriceCents > reversePricingPlatformAmountLimitCents/int64(quantity) {
			// overflowErr 是金额越界时的明确未执行错误；平台一个请求都没发出，因此不属于结果不确定。
			overflowErr := fmt.Errorf("%w: AI 报价按订单数量折算后超出允许金额", errActionNotPerformed)
			return c.settleReversePricing(ctx, priceTask, accountID, quote, candidate, 0, "failed", "AI 报价按订单数量折算后超出允许金额", overflowErr, nowUnix)
		}
		targetPriceCents *= int64(quantity)
	}
	// pacedCtx 是打上后台批量节流标记的请求上下文；openShipmentConsignSession 从它派生 MTOP 请求上下文，因此标记对改价请求生效。
	pacedCtx := reversePricingPacingContext(ctx)
	// adjustErr 是包含凭证恢复、暂时性平台繁忙重试和不确定结果分类后的最终改价结果；一次调用最多走到这里一次。
	adjustErr := c.actions.adjustOrderPriceWithRetry(pacedCtx, priceTask, targetPriceCents)
	// status、errorMessage 是本次决策的终态及不含凭证明文的原因摘要。
	status, errorMessage := "adjusted", ""
	if adjustErr != nil {
		status, errorMessage = "failed", adjustErr.Error()
		// uncertain 表示请求可能已经被平台执行，禁止自动重试并交由人工核对。
		var uncertain *uncertainActionError
		if errors.As(adjustErr, &uncertain) {
			status = "needs_review"
		}
		// 风控验证、登录会话失效和 Token 无法恢复都意味着账号当前不应再向平台发出请求，同样必须收敛为人工核对。
		if isPlatformBlockErr(adjustErr) {
			status = "needs_review"
		}
	}
	return c.settleReversePricing(ctx, priceTask, accountID, quote, candidate, targetPriceCents, status, errorMessage, adjustErr, nowUnix)
}
