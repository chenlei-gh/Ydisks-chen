package resale

import (
	"context"
	"errors"
	"strconv"
	"strings"
)

// enrichManagedPolicyView 补齐单条策略的持久熔断、只读擦亮与有效底价。
// ctx 是本地查询上下文；userID 限定账号归属；view 是联表读取的策略视图；返回值是补齐后的视图或首个不可容忍查询错误。
func (s *ManagedRepriceService) enrichManagedPolicyView(ctx context.Context, userID int64, view ManagedPolicyView) (ManagedPolicyView, error) {
	// 有效底价始终取采购冻结底价与用户最低托管价的较大者，即使账号字段为空也要计算。
	view.EffectiveFloorCents = view.FloorPriceCents
	if view.Policy.MinPriceCents > view.EffectiveFloorCents {
		view.EffectiveFloorCents = view.Policy.MinPriceCents
	}
	if view.Policy.CookieID == "" {
		view.CircuitOpen = false
		return view, nil
	}
	// circuit、found、circuitErr 分别保存账号熔断记录、记录是否存在与查询结果。
	circuit, found, circuitErr := s.store.GetManagedCircuit(ctx, userID, view.Policy.CookieID)
	if circuitErr != nil {
		return ManagedPolicyView{}, circuitErr
	}
	view.CircuitOpen = found && circuit.CircuitOpen
	// 查询前先清空联表视图可能带入的旧值，确保账号消失时容忍分支仍严格返回零值擦亮状态。
	view.PolishEnabled = false
	view.LastPolishAt = 0
	view.LastPolishDate = ""
	// polish、polishErr 保存账号擦亮只读状态与查询结果；账号在联表后被删除时按零值展示。
	polish, polishErr := s.facts.ListAccountPolish(ctx, userID, view.Policy.CookieID)
	if polishErr != nil && !errors.Is(polishErr, ErrManagedCookieNotFound) {
		return ManagedPolicyView{}, polishErr
	}
	if polishErr == nil {
		view.PolishEnabled = polish.Enabled
		view.LastPolishAt = polish.LastPolishAt
		view.LastPolishDate = polish.LastPolishDate
	}
	return view, nil
}

// runManagedOnce 在已取得运行标志与超时上下文后执行单轮托管。
// ctx 是 90 秒派生上下文；userID 限定全部读写归属；startedAt 是本轮开始 Unix 秒。
// 返回值严格区分本地跳过、四闸门拒绝、生效与不确定；不确定分支立即熔断并终止，单轮最多选择一个候选。
func (s *ManagedRepriceService) runManagedOnce(ctx context.Context, userID int64, startedAt int64) (ManagedRunResult, error) {
	// enabledValue 是全局开关原始值，读取失败时返回零值结果与原始错误。
	enabledValue, err := s.store.GetManagedSetting(ctx, userID, managedGlobalSettingKey)
	if err != nil {
		return ManagedRunResult{}, err
	}
	if enabledValue != "true" {
		return ManagedRunResult{StartedAt: startedAt, FinishedAt: s.now(), Status: RepriceStatusSkipped, Reason: "全局托管开关未开启"}, nil
	}
	// result 是本轮累积结果；selectManagedCandidate 返回前未进入平台，保持 skipped 与 Attempted=false。
	result := ManagedRunResult{StartedAt: startedAt, Status: RepriceStatusSkipped}
	// selected、targetCents、found、candidateErr 保存本轮唯一选中候选、目标价、是否选中与预筛读取错误。
	selected, targetCents, found, candidateErr := s.selectManagedCandidate(ctx, userID, &result)
	if candidateErr != nil {
		return ManagedRunResult{}, candidateErr
	}
	if !found {
		result.FinishedAt = s.now()
		result.Reason = "本轮无可执行候选（本地护栏均未通过）"
		return result, nil
	}
	result.PolicyID = selected.Policy.ID
	result.PurchaseID = selected.Policy.PurchaseID
	result.CookieID = selected.Policy.CookieID
	result.ItemID = selected.Policy.ItemID
	result.TargetPriceCents = targetCents
	// freshFloorCents、recheckOK 是平台前最终复核得到的最新底价与通过状态；失败不得改挑下一候选。
	freshFloorCents, recheckOK := s.recheckManagedCandidate(ctx, userID, selected.Policy, targetCents)
	if !recheckOK {
		result.SkippedLocal++
		result.FinishedAt = s.now()
		result.Reason = "平台改价前本地复核未通过，本轮保守结束（未发起平台写请求）"
		return result, nil
	}
	result.Attempted = true
	// input 是唯一一次平台改价端口入参，后台节流与单次降幅硬上限必须显式传递。
	input := DraftRepriceInput{
		UserID: userID, CookieID: selected.Policy.CookieID, DraftID: 0, ItemID: selected.Policy.ItemID,
		Source: RepriceSourceManaged, BackgroundPacing: true, MaxSingleDropBps: selected.Policy.MaxSingleDropBps,
	}
	// platformResult、platformErr 是唯一一次 RepriceDraft 调用的返回值，后续只做 A/B/C 分类不重试。
	platformResult, platformErr := s.repricer.RepriceDraft(ctx, input, targetCents)
	// event 是三类平台结果共用的审计底座，未确认价格字段由分类分支显式填充。
	event := RepriceEvent{
		UserID: userID, PurchaseID: selected.Policy.PurchaseID, DraftID: 0,
		CookieID: selected.Policy.CookieID, ItemID: selected.Policy.ItemID,
		FloorPriceCents: freshFloorCents, Source: RepriceSourceManaged,
		PlatformContacted: true, CreatedAtUnix: s.now(),
	}
	if platformErr == nil && !platformResult.Skipped && platformResult.BeforePriceCents > 0 &&
		platformResult.AppliedPriceCents == targetCents && platformResult.BeforePriceCents > targetCents {
		return s.handleManagedApplied(ctx, userID, result, platformResult, &event)
	}
	// gateErr 是平台侧四道本地商品闸门错误；只有该类型能进入 rejected，裸平台错误一律不确定。
	var gateErr *RepriceLocalGateError
	if platformErr != nil && errors.As(platformErr, &gateErr) && gateErr != nil {
		return s.handleManagedRejected(ctx, userID, result, gateErr, &event)
	}
	return s.handleManagedUncertain(ctx, userID, result, &event)
}

// selectManagedCandidate 按 ID 升序预筛已启用策略并只返回首个通过全部本地护栏的候选。
// ctx 是本地查询上下文；userID 限定归属；result 用于累加 ScannedPolicies 与 SkippedLocal。
// 返回值依次为选中视图、目标价（分）、是否选中与策略列表查询错误；选中即停止，不遍历后续候选。
func (s *ManagedRepriceService) selectManagedCandidate(ctx context.Context, userID int64, result *ManagedRunResult) (ManagedPolicyView, int64, bool, error) {
	// views 是本轮最多 20 条已启用策略，按 ID 升序预筛，选中首个即停止。
	views, err := s.store.ListManagedPoliciesWithPurchase(ctx, userID, true, ManagedMaxCandidatesPerRun)
	if err != nil {
		return ManagedPolicyView{}, 0, false, err
	}
	result.ScannedPolicies = len(views)
	// view 是当前候选，只遍历到首个可执行候选为止。
	for _, view := range views {
		// targetCents、ok 保存当前候选的本地目标价与全部护栏是否通过。
		targetCents, ok := s.evaluateManagedCandidate(ctx, userID, view)
		if !ok {
			result.SkippedLocal++
			continue
		}
		return view, targetCents, true, nil
	}
	return ManagedPolicyView{}, 0, false, nil
}

// evaluateManagedCandidate 判定单个候选是否通过身份、熔断、底价、配额、商品间隔与本地目标价护栏。
// ctx 是本地查询上下文；userID 限定归属；view 是候选策略视图。
// 返回值依次为目标价（分）与是否通过；任何读取失败都保守返回 false，绝不调用 AI 或平台。
func (s *ManagedRepriceService) evaluateManagedCandidate(ctx context.Context, userID int64, view ManagedPolicyView) (int64, bool) {
	if !view.Policy.Enabled || view.PurchaseStatus != "listed" ||
		view.Policy.CookieID == "" || view.Policy.ItemID == "" ||
		view.Policy.CookieID != view.ListedCookieID || view.Policy.ItemID != view.ListedItemID {
		return 0, false
	}
	if s.managedCircuitBlocked(ctx, userID, view.Policy.CookieID) {
		return 0, false
	}
	// freshFloorCents、floorErr 保存该商品实时冻结底价与查询结果，任何异常都保守跳过。
	freshFloorCents, floorErr := s.facts.FloorByListedItem(ctx, view.Policy.CookieID, view.Policy.ItemID)
	if floorErr != nil || freshFloorCents <= 0 {
		return 0, false
	}
	// hardFloorCents 是实时冻结底价与策略最低价的较大者。
	hardFloorCents := freshFloorCents
	if view.Policy.MinPriceCents > hardFloorCents {
		hardFloorCents = view.Policy.MinPriceCents
	}
	// nowUnix 是该候选共享配额与商品间隔判定使用的统一 Unix 秒。
	nowUnix := s.now()
	if !s.managedQuotaAllows(ctx, view.Policy.CookieID, nowUnix) {
		return 0, false
	}
	// refCents、lastContact、refErr 保存三级回退参考价、商品最近平台联系时间与读取结果。
	refCents, lastContact, refErr := s.facts.GetReferencePriceAndLastContact(ctx, userID, view.Policy.CookieID, view.Policy.ItemID, view.Policy.PurchaseID, view.ExpectedPriceCents)
	if refErr != nil || refCents <= hardFloorCents || refCents > maxReasonableSampleCents {
		return 0, false
	}
	if lastContact > 0 && nowUnix-lastContact < view.Policy.MinIntervalDays*86400 {
		return 0, false
	}
	// candidateTarget、targetOK 是纯本地阶梯与单次降幅公式计算出的目标及可用性，全程不调用 AI。
	candidateTarget, targetOK := s.computeManagedCandidateTarget(ctx, userID, view, refCents, hardFloorCents)
	return candidateTarget, targetOK && candidateTarget > 0
}

// handleManagedApplied 处理平台改价已生效并经回读确认的 A 类结果，写入审计并按需发送应用通知。
// ctx 是审计与通知上下文；userID 限定归属；result 是已选中候选的本轮结果副本；platformResult 是平台成功返回；
// event 是待填充状态的审计事件。返回值是更新后的本轮结果（审计失败时同时返回原始错误）。
func (s *ManagedRepriceService) handleManagedApplied(ctx context.Context, userID int64, result ManagedRunResult, platformResult DraftRepriceResult, event *RepriceEvent) (ManagedRunResult, error) {
	event.Status = RepriceStatusApplied
	event.BeforePriceCents = platformResult.BeforePriceCents
	event.AfterPriceCents = platformResult.AppliedPriceCents
	event.Reason = "托管改价已生效并经回读确认"
	// appendErr 是审计追加失败；此时平台已执行，必须保底熔断并返回 500 语义。
	_, appendErr := s.events.AppendRepriceEvent(ctx, *event)
	if appendErr != nil {
		s.tripManagedCircuitSafe(ctx, userID, result.CookieID, "托管改价审计写入失败，已保守熔断账号", result.PurchaseID, s.now())
		return result, appendErr
	}
	result.Status = RepriceStatusApplied
	result.BeforePriceCents = platformResult.BeforePriceCents
	result.AfterPriceCents = platformResult.AppliedPriceCents
	result.FinishedAt = s.now()
	result.Reason = event.Reason
	if s.notifier != nil {
		// notifyErr 只决定通知是否受理，不改写已生效改价与审计事实。
		notifyErr := s.notifier.NotifyManagedApplied(ctx, ManagedAppliedNotice{
			UserID: userID, PurchaseID: result.PurchaseID, CookieID: result.CookieID,
			ItemID: result.ItemID, BeforePriceCents: platformResult.BeforePriceCents,
			AfterPriceCents: platformResult.AppliedPriceCents, AppliedAtUnix: s.now(),
		})
		result.Notified = notifyErr == nil
	}
	return result, nil
}

// handleManagedRejected 处理四道本地商品闸门拒绝的 B 类结果，写入拒绝审计并按需暂停单品托管，绝不熔断账号。
// ctx 是本地写入上下文；userID 限定归属；result 是本轮结果副本；gateErr 是本地闸门错误；
// event 是待填充状态的审计事件。返回值是更新后的本轮结果与可能的审计/暂停写入错误。
func (s *ManagedRepriceService) handleManagedRejected(ctx context.Context, userID int64, result ManagedRunResult, gateErr *RepriceLocalGateError, event *RepriceEvent) (ManagedRunResult, error) {
	// reason 只使用 Kind 的固定中文标签，不拼 Detail 或外部错误原文。
	reason := gateErr.Kind.Label()
	// pausePolicy 表示虚拟类目、多规格与非在售三类商品事实是否要求自动暂停单品托管。
	pausePolicy := gateErr.Kind == RepriceGateVirtualCategory || gateErr.Kind == RepriceGateMultiSKU || gateErr.Kind == RepriceGateNotOnSale
	if pausePolicy {
		reason += "；已自动暂停该单品托管"
	}
	event.Status = RepriceStatusRejected
	event.BeforePriceCents = gateErr.BeforePriceCents
	event.AfterPriceCents = 0
	event.Reason = reason
	// appendErr 是拒绝审计写入失败；无法留下平台联系证据时必须保底熔断。
	_, appendErr := s.events.AppendRepriceEvent(ctx, *event)
	if appendErr != nil {
		s.tripManagedCircuitSafe(ctx, userID, result.CookieID, "托管拒绝审计写入失败，已保守熔断账号", result.PurchaseID, s.now())
		return result, appendErr
	}
	if pausePolicy {
		// disableErr 是单品自动暂停写入失败原因，失败时必须保底熔断并返回 500 语义。
		disableErr := s.store.SetManagedPolicyEnabled(ctx, userID, result.PurchaseID, false, s.now())
		if disableErr != nil {
			s.tripManagedCircuitSafe(ctx, userID, result.CookieID, "托管单品自动暂停失败，已保守熔断账号", result.PurchaseID, s.now())
			return result, disableErr
		}
	}
	result.Status = RepriceStatusRejected
	result.BeforePriceCents = gateErr.BeforePriceCents
	result.AfterPriceCents = 0
	result.CircuitTripped = false
	result.FinishedAt = s.now()
	result.Reason = reason
	return result, nil
}

// handleManagedUncertain 处理 C 类不确定结果：写不确定审计、持久加进程内双熔断、发人工处理通知并立即结束本轮。
// ctx 是本地写入与通知上下文；userID 限定归属；result 是本轮结果副本；event 是待填充状态的审计事件。
// 返回值是更新后的本轮结果与可能的审计写入错误；绝不改挑下一候选。
func (s *ManagedRepriceService) handleManagedUncertain(ctx context.Context, userID int64, result ManagedRunResult, event *RepriceEvent) (ManagedRunResult, error) {
	// uncertainReason 是所有非四闸门异常与成功核对不符共用的固定安全原因，不含外部错误与账号标识。
	uncertainReason := "托管改价结果非本地商品闸门拒绝或回读不一致，已按不确定保守熔断账号，请人工核对商品价格"
	event.Status = RepriceStatusUncertain
	event.BeforePriceCents = 0
	event.AfterPriceCents = 0
	event.Reason = uncertainReason
	// appendErr 是不确定审计写入失败；仍须同时尝试持久熔断并写入进程内兜底后返回原始错误。
	_, appendErr := s.events.AppendRepriceEvent(ctx, *event)
	if appendErr != nil {
		s.tripManagedCircuitSafe(ctx, userID, result.CookieID, uncertainReason, result.PurchaseID, s.now())
		return result, appendErr
	}
	// trippedAt 是本次熔断的统一触发 Unix 秒，供持久记录与通知幂等键共用。
	trippedAt := s.now()
	// trippedCircuit、tripErr 保存持久化后的熔断记录与结果；写库失败不得重新开放执行。
	trippedCircuit, tripErr := s.store.TripManagedCircuit(ctx, ManagedCircuit{
		UserID: userID, CookieID: result.CookieID, CircuitOpen: true,
		Reason: uncertainReason, TriggerPurchaseID: result.PurchaseID, TrippedAtUnix: trippedAt,
	})
	result.Status = RepriceStatusUncertain
	result.CircuitTripped = true
	result.BeforePriceCents = 0
	result.AfterPriceCents = 0
	result.Reason = uncertainReason
	// noticeAt 是通知使用的熔断时间，持久行给出非零时间时优先采用。
	noticeAt := trippedAt
	if tripErr != nil {
		s.localTrips.Store(managedLocalTripKey(userID, result.CookieID), trippedAt)
		result.Reason = uncertainReason + "；熔断持久化失败，已进程内熔断需人工检查数据库"
	} else if trippedCircuit.TrippedAtUnix != 0 {
		noticeAt = trippedCircuit.TrippedAtUnix
	}
	if s.notifier != nil {
		// notifyErr 只影响 Notified；进入平台前已确认未熔断，因此本次属于首次熔断并需要人工处理通知。
		notifyErr := s.notifier.NotifyManagedCircuit(ctx, ManagedCircuitNotice{
			UserID: userID, CookieID: result.CookieID, Reason: uncertainReason,
			TriggerPurchaseID: result.PurchaseID, TrippedAtUnix: noticeAt,
		})
		result.Notified = notifyErr == nil
	}
	result.FinishedAt = s.now()
	return result, nil
}

// managedLocalTripKey 生成进程内熔断兜底键。
// userID 是归属用户；cookieID 是账号标识；返回值用竖线分隔，避免跨用户或跨账号串状态。
func managedLocalTripKey(userID int64, cookieID string) string {
	return strconv.FormatInt(userID, 10) + "|" + cookieID
}

// managedCircuitBlocked 同时检查进程内兜底熔断与持久熔断。
// ctx 是本地查询上下文；userID 限定归属；cookieID 是候选账号；查询失败或任一熔断打开都返回 true。
func (s *ManagedRepriceService) managedCircuitBlocked(ctx context.Context, userID int64, cookieID string) bool {
	// localOpen 表示本进程是否已有数据库写失败后的 fail-closed 标记。
	_, localOpen := s.localTrips.Load(managedLocalTripKey(userID, cookieID))
	if localOpen {
		return true
	}
	// circuit、found、err 保存持久熔断记录、存在性与查询结果，读取失败按阻断处理。
	circuit, found, err := s.store.GetManagedCircuit(ctx, userID, cookieID)
	if err != nil {
		return true
	}
	return found && circuit.CircuitOpen
}

// managedQuotaAllows 复核账号共享的 120 秒与日 10 次平台联系配额。
// ctx 是本地查询上下文；cookieID 是候选账号；nowUnix 是本次判定统一 Unix 秒。
// 返回值仅在两次查询都成功且最小间隔、日上限同时满足时为 true。
func (s *ManagedRepriceService) managedQuotaAllows(ctx context.Context, cookieID string, nowUnix int64) bool {
	// lastAt、lastErr 保存该账号最近平台联系时间与查询结果。
	lastAt, lastErr := s.events.LastPlatformContactAt(ctx, cookieID)
	// contactCount、countErr 保存近 86400 秒平台联系次数与统计结果。
	contactCount, countErr := s.events.CountPlatformContactsSince(ctx, cookieID, nowUnix-86400)
	if lastErr != nil || countErr != nil {
		return false
	}
	if lastAt > 0 && nowUnix-lastAt < RepriceMinIntervalSeconds {
		return false
	}
	return contactCount < RepriceDailyCap
}

// computeManagedCandidateTarget 用本地样本与买家信号计算候选目标价。
// ctx 是本地查询上下文；userID 限定归属；view 是候选策略视图；refCents 是参考价；hardFloorCents 是有效底价。
// 返回值依次为目标价（分）与是否可执行，任何本地读取失败或无安全目标都返回 false，绝不调用 AI。
func (s *ManagedRepriceService) computeManagedCandidateTarget(ctx context.Context, userID int64, view ManagedPolicyView, refCents, hardFloorCents int64) (int64, bool) {
	// keyword 是采购标题截断后的本地样本检索词，空关键词不读样本表。
	keyword := clipVisionRunes(strings.TrimSpace(view.Title), maxMarketKeywordRunes)
	// marketSamples 是非 nil 原始样本切片，冷启动直接使用空切片。
	marketSamples := []MarketSample{}
	if keyword != "" {
		// listedSamples、listErr 保存本地样本与读取结果，失败时保守跳过当前候选。
		listedSamples, listErr := s.samples.ListByKeyword(ctx, userID, keyword, MaxMarketDenoiseSamples*2)
		if listErr != nil {
			return 0, false
		}
		marketSamples = listedSamples
	}
	// buyerMessages、messageErr 保存最近买家消息与读取结果，空列表只表示没有出价信号。
	buyerMessages, messageErr := s.facts.ListBuyerMessages(ctx, userID, view.Policy.CookieID, view.Policy.ItemID, 30)
	if messageErr != nil {
		return 0, false
	}
	// prices 是清洗后的有效行情价格。
	prices := cleanStaleSamples(marketSamples, keyword, view.Policy.ItemID)
	// buyerMaxOfferCents 是四类强锚点提取的最高可靠买家出价（分）。
	buyerMaxOfferCents := extractBuyerMaxOffer(buyerMessages)
	// rungs 是与人工参谋共用公式得到的阶梯，不使用摘要模型也不生成任何文案。
	_, _, rungs := computeLadderRungs(refCents, hardFloorCents, prices, buyerMaxOfferCents)
	// targetCents 是首档期望、最小步长、单次最大降幅与硬底价共同约束后的目标。
	targetCents := ComputeManagedTarget(refCents, hardFloorCents, view.Policy.MaxSingleDropBps, rungs)
	return targetCents, targetCents > 0
}

// recheckManagedCandidate 在唯一平台调用前复核五项本地安全事实。
// ctx 是本地查询上下文；userID 限定归属；policy 是已选策略；targetCents 是待提交目标价（分）。
// 返回值依次为最新冻结底价与是否全部通过，任何失败都必须保守结束本轮。
func (s *ManagedRepriceService) recheckManagedCandidate(ctx context.Context, userID int64, policy ManagedPolicy, targetCents int64) (int64, bool) {
	// enabledValue、enabledErr 保存全局开关复核值与读取结果。
	enabledValue, enabledErr := s.store.GetManagedSetting(ctx, userID, managedGlobalSettingKey)
	if enabledErr != nil || enabledValue != "true" {
		return 0, false
	}
	if s.managedCircuitBlocked(ctx, userID, policy.CookieID) {
		return 0, false
	}
	// purchase、purchaseErr 保存采购单最新身份快照与读取结果。
	purchase, purchaseErr := s.facts.GetPurchase(ctx, userID, policy.PurchaseID)
	if purchaseErr != nil || purchase.Status != "listed" ||
		purchase.ListedCookieID != policy.CookieID || purchase.ListedItemID != policy.ItemID {
		return 0, false
	}
	// freshFloorCents、floorErr 保存平台前再次反查的冻结底价与结果。
	freshFloorCents, floorErr := s.facts.FloorByListedItem(ctx, policy.CookieID, policy.ItemID)
	if floorErr != nil || freshFloorCents <= 0 {
		return 0, false
	}
	// hardFloorCents 是最新冻结底价与策略最低价的较大者。
	hardFloorCents := freshFloorCents
	if policy.MinPriceCents > hardFloorCents {
		hardFloorCents = policy.MinPriceCents
	}
	if targetCents < hardFloorCents {
		return 0, false
	}
	if !s.managedQuotaAllows(ctx, policy.CookieID, s.now()) {
		return 0, false
	}
	return freshFloorCents, true
}

// tripManagedCircuitSafe 在审计或暂停写入灾难性失败后尽力持久熔断并无条件写入进程内兜底。
// ctx 是本地写入上下文；userID 限定归属；cookieID 是账号标识；reason 是固定安全原因；
// purchaseID 是触发采购单；trippedAt 是触发 Unix 秒。原始业务错误由调用方返回，本函数不覆盖它。
func (s *ManagedRepriceService) tripManagedCircuitSafe(ctx context.Context, userID int64, cookieID, reason string, purchaseID, trippedAt int64) {
	// 无论持久化是否成功都写本地标记；忽略次要熔断错误以保留首个审计或暂停失败作为返回值。
	_, _ = s.store.TripManagedCircuit(ctx, ManagedCircuit{
		UserID: userID, CookieID: cookieID, CircuitOpen: true,
		Reason: reason, TriggerPurchaseID: purchaseID, TrippedAtUnix: trippedAt,
	})
	s.localTrips.Store(managedLocalTripKey(userID, cookieID), trippedAt)
}
