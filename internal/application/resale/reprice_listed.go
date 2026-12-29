package resale

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// 老商品改价的错误哨兵：三个哨兵都表示「本地事实不成立，本次调用零平台请求」，
// 因此传输层可以一律按 409 处理，而不需要把它们拆成输入错误或上游故障。
// 导出而不是沿用草稿改价的未导出哨兵：传输层只能对导出哨兵做 errors.Is，
// 未导出哨兵在传输层会退化成「无法区分的普通失败」。
var (
	// ErrListedPurchaseNotListed 表示目标采购单当前不处于已上架状态；
	// 已售出、已退货或已放弃的采购单不再对应一件可改价的在售商品，强行改价会把已成交的事实改回「还在卖」。
	ErrListedPurchaseNotListed = errors.New("采购单已不在已上架状态，不能改价")
	// ErrListedItemIDMissing 表示采购单缺少上架后的平台商品标识；
	// 该标识是定位平台商品的唯一依据，缺失时绝不降级为「按标题猜商品」，猜错等于给别人的在售商品改价。
	ErrListedItemIDMissing = errors.New("采购单缺少平台商品标识，不能改价")
	// ErrListedRepriceInvalidFloor 表示反查到的冻结底价非正，无法当作有效成本下限；
	// 零或负底价意味着命中的行没有成本事实，把它当成「没有下限」会让降价直接击穿成本。
	ErrListedRepriceInvalidFloor = errors.New("冻结底价无效，不能改价")
)

// listedRepriceFacts 汇总一次老商品改价在本地阶段已经确认的事实，供审计事件与平台入参复用。
//
// 老商品没有上架草稿，因此本结构刻意不含任何草稿字段：草稿改价的 repriceFacts 从草稿取采购单主键、
// 上架账号与平台商品标识，而老商品这三项全部来自采购单本身，复用 repriceFacts 会把草稿事实带进老商品路径。
// 闸门提前失败时字段只填到失败那一刻为止：审计只记录已确认的事实，未确认的一律留零值，
// 绝不把猜测写进审计（例如采购单读取失败时不得写入任何账号或商品标识）。
type listedRepriceFacts struct {
	// userID 是发起改价的用户；审计按它隔离，闸门全程不需要重新读取。
	userID int64
	// purchaseID 是被改价采购单的主键；它来自调用方给出的定位参数，即使采购单读取失败也已知，用于审计定位。
	purchaseID int64
	// nowUnix 是本次调用使用的注入时钟读数（Unix 秒）；审计时间戳与频率闸门共用同一个值。
	nowUnix int64
	// purchase 是通过归属与状态门禁的采购单；闸门提前失败时为零值。
	purchase Purchase
	// floorPriceCents 是当时生效的冻结底价，单位为分；底价未确认时为 0。
	floorPriceCents int64
}

// RepriceListedItem 对一件已接入的老商品执行一次受控降价。
//
// 门禁顺序不可调整（先本地事实、后平台请求）：采购单必须存在且属于该用户，必须仍处于已上架状态，
// 必须带平台商品标识，改价目标必须为正，冻结底价必须存在且不被跌破，频率与熔断闸门必须放行，
// 最后才允许发起恰好一次平台改价请求。顺序一旦调换，就会出现「已经向平台发出请求但本地前置事实不成立」
// 的不可收口状态：底价未知时改价等于放弃成本下限，频率闸门后置等于把风控暴露在已经发出去的请求上。
//
// 与草稿改价共用同一套频率配额与熔断状态：频率统计与熔断判定都按账号标识聚合，
// 两种来源的审计事件落在同一张表里，因此配额天然互通。绝不为老商品另建一套配额——
// 另建配额等于给同一账号开出第二条平台请求通道，会把单账号请求密度直接翻倍。
// 两种来源只靠审计事件的草稿主键区分：老商品写 0，草稿写真实主键。
//
// 平台阶段只调用一次改价端口，绝不重试：平台是否已执行只由这次调用的返回值唯一决定，
// 审计写入失败不得改变分类（见 finish）。
func (s *RepriceService) RepriceListedItem(ctx context.Context, userID, purchaseID, newPriceCents int64) (DraftRepriceResult, error) {
	// 服务未装配时直接拒绝：nil 接收者调用注入时钟会崩溃，而崩溃会逃逸成 500，
	// 改价端点的契约里没有 500，因此必须在触碰任何状态之前早退。
	if s == nil {
		return DraftRepriceResult{}, errRepriceNotWired
	}
	// nowUnix 是本次调用使用的注入时钟读数（Unix 秒）；审计时间戳与频率闸门共用它，
	// 避免同一次调用里出现两个不同的时间基准。
	nowUnix := s.now()
	// facts、reason、gateErr 分别是本地闸门确认的事实、审计原因摘要与拒绝错误。
	facts, reason, gateErr := s.checkListedGates(ctx, userID, purchaseID, newPriceCents, nowUnix)
	if gateErr != nil {
		// skipped 保存被本地闸门拦下的结果；平台零请求，因此 Skipped 为 true。
		skipped := DraftRepriceResult{Skipped: true, FloorPriceCents: facts.floorPriceCents, Reason: reason}
		// event 是本次被拦下尝试的审计事件；它没有联系平台，因此 PlatformContacted 为 false。
		event := newListedRepriceEvent(facts, RepriceStatusSkipped, false, 0, 0, reason)
		return s.finish(ctx, event, skipped, gateErr)
	}
	return s.repriceListedOnPlatform(ctx, facts, newPriceCents)
}

// checkListedGates 依次执行老商品改价的全部本地闸门，零平台请求。
// ctx 是调用方上下文；userID、purchaseID 定位采购单；newPriceCents 是改价目标，单位为分；
// nowUnix 是注入时钟读数（Unix 秒）。
// 返回值依次是已确认的事实、审计用的中文原因摘要与拒绝错误；闸门全部通过时错误为 nil。
//
// 顺序不可调整：越靠前的闸门越便宜、越不可能产生副作用，越靠后的闸门越接近平台请求。
// 底价闸门必须在频率闸门之前：底价未知时连「该不该联系平台」都不该讨论。
// 频率闸门必须在熔断闸门之前：熔断是永久状态，频率是瞬时状态，先判瞬时状态可以避免
// 每次超限都去扫描审计列表。
//
// 本函数不校验上架账号是否为空：上架账号为空时底价反查必然落空并按「无关联采购单」拒绝，
// 效果同样是零平台请求，因此不为它单独增加一道闸门，避免闸门集合与草稿改价分叉。
func (s *RepriceService) checkListedGates(ctx context.Context, userID, purchaseID, newPriceCents, nowUnix int64) (listedRepriceFacts, string, error) {
	// facts 保存已确认的事实，闸门提前失败时只填到失败那一刻为止。
	facts := listedRepriceFacts{userID: userID, purchaseID: purchaseID, nowUnix: nowUnix}
	// purchase、purchaseErr 保存采购单读取结果与失败原因；归属由仓储在读取时一并判定。
	purchase, purchaseErr := s.purchases.Get(ctx, userID, purchaseID)
	if purchaseErr != nil {
		return facts, "采购单不存在或读取失败，未发起平台改价", purchaseErr
	}
	facts.purchase = purchase
	// 采购单必须仍处于已上架状态：已售出、已退货或已放弃的采购单不再对应一个可改价的在售商品，
	// 此时强行改价会把已经成交的事实改成「还在卖」。
	if purchase.Status != "listed" {
		return facts, "采购单已不在已上架状态，不再对应可改价的在售商品，未发起平台改价", ErrListedPurchaseNotListed
	}
	// 商品标识是定位平台商品的唯一依据；缺失时绝不降级为「按标题猜商品」，
	// 猜错商品等于给别人的在售商品改价。
	if strings.TrimSpace(purchase.ListedItemID) == "" {
		return facts, "采购单缺少平台商品标识，拒绝按标题猜测商品，未发起平台改价", ErrListedItemIDMissing
	}
	// 改价目标必须是正金额，单位为分；非正金额没有业务含义，传到平台只会变成异常请求。
	if newPriceCents <= 0 {
		return facts, "改价目标金额必须为正，单位为分，未发起平台改价", invalid("改价目标金额必须为正，单位为分")
	}
	// floorCents、floorErr 保存按上架账号与商品标识反查到的冻结底价与失败原因。
	// 底价一律走底价端口而不是直接读采购单上的底价列：端口是成本下限的唯一权威来源，
	// 它只认仍可能成交的采购单，与草稿改价、议价护栏共用同一条口径。
	floorCents, floorErr := s.floors.FloorByListedItem(ctx, purchase.ListedCookieID, purchase.ListedItemID)
	if floorErr != nil {
		// 底价未知时一律拒绝改价：没有成本下限就降价，等于用未知成本做亏损决策。
		if errors.Is(floorErr, ErrNoFloor) {
			return facts, "无关联采购单，无法确认成本下限", fmt.Errorf("%w，无法确认成本下限", ErrNoFloor)
		}
		return facts, "冻结底价读取失败，无法确认成本下限", floorErr
	}
	// 底价非正同样视为未知：零底价意味着反查命中了一条没有成本事实的行，不能当作「没有下限」。
	if floorCents <= 0 {
		return facts, "冻结底价无效，无法确认成本下限", ErrListedRepriceInvalidFloor
	}
	facts.floorPriceCents = floorCents
	// 底价是下限而不是禁区：等于底价不算跌破，低于底价必须拒绝。
	if newPriceCents < floorCents {
		return facts, "改价目标低于冻结底价，未发起平台改价", ErrRepriceFloorBreach
	}
	// frequencyReason、frequencyErr 保存频率闸门给出的拒绝原因摘要与拒绝错误。
	frequencyReason, frequencyErr := s.checkListedFrequency(ctx, purchase.ListedCookieID, nowUnix)
	if frequencyErr != nil {
		return facts, frequencyReason, frequencyErr
	}
	// circuitOpen、circuitReason 表示该账号是否处于熔断状态以及熔断原因。
	circuitOpen, circuitReason := s.repriceCircuitOpen(ctx, userID, purchase.ListedCookieID)
	if circuitOpen {
		return facts, circuitReason, ErrRepriceCircuitOpen
	}
	if s.repricer == nil {
		return facts, "改价能力未接入，未发起平台改价", errRepriceNotWired
	}
	return facts, "", nil
}

// checkListedFrequency 执行账号级频率闸门，零平台请求。
// ctx 是调用方上下文；cookieID 是执行改价的账号标识；nowUnix 是注入时钟读数（Unix 秒）。
// 返回值依次是拒绝时的中文原因摘要与拒绝错误；放行时两者分别为空串与 nil。
//
// 频率按账号聚合而不是按来源聚合：草稿改价与老商品改价共用同一份配额，
// 因此老商品路径绝不能另设计数器，否则同一账号可以借两种来源把平台请求密度翻倍。
// 读不到最近联系时间或统计结果时一律拒绝：少发一次请求永远比多发一次安全。
func (s *RepriceService) checkListedFrequency(ctx context.Context, cookieID string, nowUnix int64) (string, error) {
	// lastContactAt、lastContactErr 保存该账号最近一次真正联系平台的时间与读取失败原因。
	lastContactAt, lastContactErr := s.events.LastPlatformContactAt(ctx, cookieID)
	if lastContactErr != nil {
		return "读取该账号最近一次平台联系时间失败，无法确认频率间隔，未发起平台改价", lastContactErr
	}
	if lastContactAt > 0 && nowUnix-lastContactAt < RepriceMinIntervalSeconds {
		return "距上次平台改价不足最小间隔，未发起平台改价", ErrRepriceRateLimited
	}
	// contactsToday、countErr 保存该账号近一天真正联系过平台的次数与统计失败原因。
	contactsToday, countErr := s.events.CountPlatformContactsSince(ctx, cookieID, nowUnix-secondsPerDay)
	if countErr != nil {
		return "统计该账号单日平台改价次数失败，无法确认是否超限，未发起平台改价", countErr
	}
	if contactsToday >= RepriceDailyCap {
		return "单账号单日平台改价次数已达上限，未发起平台改价", ErrRepriceRateLimited
	}
	return "", nil
}

// repriceListedOnPlatform 发起恰好一次平台改价并按结果分类写审计。
// ctx 是调用方上下文；facts 是本地闸门已确认的事实；newPriceCents 是改价目标，单位为分。
// 返回值是改价结果与分类后的错误；平台成功但三项核对任一不成立时按不确定处理。
//
// 平台入参的草稿主键固定传 0：老商品没有草稿，端口只用它做审计定位，传真实值等于伪造一条不存在的草稿。
// 账号与商品标识只能来自采购单上的已上架事实，不得由调用方改写。
func (s *RepriceService) repriceListedOnPlatform(ctx context.Context, facts listedRepriceFacts, newPriceCents int64) (DraftRepriceResult, error) {
	// input 是平台改价端口入参。
	input := DraftRepriceInput{
		UserID:   facts.userID,
		CookieID: facts.purchase.ListedCookieID,
		DraftID:  0,
		ItemID:   facts.purchase.ListedItemID,
	}
	// platformResult、platformErr 分别是平台改价结果与失败原因；
	// 一次调用只发起一次平台请求，这里绝不重试，重试会把一次改价变成多次平台写入。
	platformResult, platformErr := s.repricer.RepriceDraft(ctx, input, newPriceCents)
	if platformErr != nil {
		return s.finishListedPlatformError(ctx, facts, platformErr)
	}
	return s.finishListedPlatformResult(ctx, facts, newPriceCents, platformResult)
}

// finishListedPlatformError 按平台报错分类写审计并返回结果。
// ctx 是调用方上下文；facts 是本地闸门已确认的事实；platformErr 是平台改价端口返回的错误。
// 返回值是改价结果与分类后的错误。
//
// 分类只有两种：不确定与普通拒绝。不确定一旦成立就永久禁止自动重放，普通拒绝允许修正条件后再次尝试，
// 因此两者绝不能互相翻转。调用方上下文已取消或超时时一律按不确定处理：取消可能发生在请求发出之后，
// 只有人工核对才能证明平台状态。
func (s *RepriceService) finishListedPlatformError(ctx context.Context, facts listedRepriceFacts, platformErr error) (DraftRepriceResult, error) {
	if errors.Is(platformErr, ErrRepriceUncertain) || ctx.Err() != nil {
		// uncertainErr 是包装后的不确定错误；一旦置不确定就永久禁止自动重放。
		uncertainErr := fmt.Errorf("%w：%w", ErrRepriceUncertain, platformErr)
		// uncertain 保存不确定结果；平台价格快照不可信，因此两个价格一律留 0。
		uncertain := DraftRepriceResult{FloorPriceCents: facts.floorPriceCents, Reason: "平台改价结果不确定，永久禁止自动重放，需人工核对"}
		// event 是本次不确定尝试的审计事件；平台可能已收到请求，因此 PlatformContacted 为 true。
		event := newListedRepriceEvent(facts, RepriceStatusUncertain, true, 0, 0, uncertain.Reason)
		return s.finish(ctx, event, uncertain, uncertainErr)
	}
	// 平台明确拒绝或可证明平台未收到请求：价格未变，不置不确定，使用者修正条件后可以再次尝试。
	// 该分支仍然记为联系过平台：宁可多计一次联系次数，也不能少计而突破频率上限。
	// 平台侧本地闸门（虚拟类目、多规格、非在售、只降不涨）已经把写前平台快照售价带在错误链上，
	// 必须如实记入审计：平台层零写请求，这个价格就是本次尝试之前平台上的实际售价。
	// 普通平台拒绝与端口未给出快照时两个价格都留 0：那时没有任何可信的平台快照价格。
	// gateErr 是平台侧本地闸门事实；不属于四道闸门时 errors.As 落空，改前价留 0。
	var gateErr *RepriceLocalGateError
	// beforePriceCents 是写请求发出前平台快照里的实际售价，单位为分；未取得时为 0。
	beforePriceCents := int64(0)
	// rejectedReason 是本次被拒绝尝试的中文原因摘要；平台侧本地闸门优先使用其安全原因。
	rejectedReason := "平台明确拒绝改价或未收到请求，价格未变，可修正后再次尝试"
	if errors.As(platformErr, &gateErr) {
		beforePriceCents = gateErr.BeforePriceCents
		rejectedReason = gateErr.Error()
	}
	// rejected 保存被拒绝结果；生效价一律留 0：写请求未发出，价格确实没有生效。
	rejected := DraftRepriceResult{
		BeforePriceCents: beforePriceCents, FloorPriceCents: facts.floorPriceCents, Reason: rejectedReason,
	}
	// event 是本次被拒绝尝试的审计事件；它已经进入平台阶段，因此 PlatformContacted 为 true。
	event := newListedRepriceEvent(facts, RepriceStatusRejected, true, rejected.BeforePriceCents, 0, rejected.Reason)
	return s.finish(ctx, event, rejected, platformErr)
}

// finishListedPlatformResult 按平台成功返回的结果核对三项事实并写审计。
// ctx 是调用方上下文；facts 是本地闸门已确认的事实；newPriceCents 是改价目标，单位为分；
// platformResult 是平台改价端口返回的结果。
// 返回值是改价结果与分类后的错误；只有三项核对全部成立才记为已生效。
//
// 核对顺序不可调整：先看端口是否给出写前售价，再看平台是否真的降价，最后看生效价是否等于目标价。
// 任何一步不成立都不能记为 applied：applied 意味着「平台已确认按要求降价并生效」，
// 记错会让后续的频率统计与熔断判断建立在虚假事实上。
func (s *RepriceService) finishListedPlatformResult(ctx context.Context, facts listedRepriceFacts, newPriceCents int64, platformResult DraftRepriceResult) (DraftRepriceResult, error) {
	// 端口没给出写前平台快照售价时无法核对方向：既不能证明本次是降价，也不能证明平台没被改高。
	// 按不确定处理而不是默认相信结果，否则一个违约的端口就能让任意涨价被记成 applied。
	if platformResult.BeforePriceCents <= 0 {
		// missingErr 同时命中不确定与缺少写前售价两个哨兵：调用方既能按不确定禁止重放，也能看出具体原因。
		missingErr := fmt.Errorf("%w：%w", ErrRepriceUncertain, ErrRepriceBeforePriceMissing)
		// missing 保存缺少写前售价的结果；平台已确认执行，因此生效价如实记录，写前价留 0 表示未取得。
		missing := DraftRepriceResult{
			AppliedPriceCents: platformResult.AppliedPriceCents,
			FloorPriceCents:   facts.floorPriceCents, Reason: "平台未给出改价前售价，无法核对是否降价，需人工核对",
		}
		// event 是缺少写前售价的审计事件；平台已确认执行，因此 PlatformContacted 为 true。
		event := newListedRepriceEvent(facts, RepriceStatusUncertain, true, 0, missing.AppliedPriceCents, missing.Reason)
		return s.finish(ctx, event, missing, missingErr)
	}
	// 端口违约：平台层本应在写请求发出前拦下目标价不低于快照售价的情况（零写请求），
	// 走到这里说明写请求已经发出，平台可能已把价格改高。本批不做自动回滚改价，只能标记不确定交人工核对。
	if newPriceCents >= platformResult.BeforePriceCents {
		// notDecreaseErr 同时命中不确定与未降价两个哨兵：调用方既能按不确定禁止重放，也能看出具体原因。
		notDecreaseErr := fmt.Errorf("%w：%w", ErrRepriceUncertain, ErrRepriceNotDecrease)
		// drifted 保存价格漂移结果：平台快照是真实事实，如实记入结果与审计供人工核对。
		drifted := DraftRepriceResult{
			BeforePriceCents: platformResult.BeforePriceCents, AppliedPriceCents: platformResult.AppliedPriceCents,
			FloorPriceCents: facts.floorPriceCents, Reason: "平台当前售价已不高于改价目标，本批只做降价，需人工核对",
		}
		// event 是价格漂移的审计事件；平台已确认执行，因此两个价格都如实记录。
		event := newListedRepriceEvent(facts, RepriceStatusUncertain, true, drifted.BeforePriceCents, drifted.AppliedPriceCents, drifted.Reason)
		return s.finish(ctx, event, drifted, notDecreaseErr)
	}
	// 平台确认成功但生效价不等于目标价：无法证明平台按要求改价，同样只能人工核对。
	// 生效价非正意味着端口没给出回读确认值，同样属于无法核对，不能当作降价成功。
	if platformResult.AppliedPriceCents != newPriceCents {
		// mismatchErr 是包装后的不确定错误；生效价与目标价不一致意味着平台行为不可解释。
		mismatchErr := fmt.Errorf("%w：平台生效价 %s 元与改价目标 %s 元不一致", ErrRepriceUncertain,
			FormatCents(platformResult.AppliedPriceCents), FormatCents(newPriceCents))
		// mismatched 保存生效价不一致的结果：平台快照是真实事实，如实记入结果与审计。
		mismatched := DraftRepriceResult{
			BeforePriceCents: platformResult.BeforePriceCents, AppliedPriceCents: platformResult.AppliedPriceCents,
			FloorPriceCents: facts.floorPriceCents, Reason: "平台生效价与改价目标不一致，需人工核对",
		}
		// event 是生效价不一致的审计事件；平台已确认执行，因此两个价格都如实记录。
		event := newListedRepriceEvent(facts, RepriceStatusUncertain, true, mismatched.BeforePriceCents, mismatched.AppliedPriceCents, mismatched.Reason)
		return s.finish(ctx, event, mismatched, mismatchErr)
	}
	// applied 保存改价生效结果；底价以本地闸门确认的值为准，端口返回值不得覆盖它。
	applied := DraftRepriceResult{
		BeforePriceCents: platformResult.BeforePriceCents, AppliedPriceCents: platformResult.AppliedPriceCents,
		FloorPriceCents: facts.floorPriceCents, Reason: "平台已确认改价生效",
	}
	// event 是改价生效的审计事件；平台已确认执行，因此 PlatformContacted 为 true。
	event := newListedRepriceEvent(facts, RepriceStatusApplied, true, applied.BeforePriceCents, applied.AppliedPriceCents, applied.Reason)
	return s.finish(ctx, event, applied, nil)
}

// newListedRepriceEvent 用已确认的事实构造审计事件；未确认的字段一律留零值。
// facts 是本地闸门确认的事实；status 是审计状态；platformContacted 表示是否真正联系过平台；
// beforeCents、afterCents 是平台实际售价，单位为分，未取得可信快照时传 0；
// reason 是中文原因摘要，禁止含凭证与商品标题正文；返回值是待追加的审计事件。
//
// 草稿主键固定写 0：审计列不允许为空，0 就是老商品来源的唯一标识。
// 它只用于区分来源，不参与频率与熔断判定——那两项按账号标识聚合，两种来源天然共用同一份配额。
func newListedRepriceEvent(facts listedRepriceFacts, status string, platformContacted bool, beforeCents, afterCents int64, reason string) RepriceEvent {
	return RepriceEvent{
		UserID:            facts.userID,
		PurchaseID:        facts.purchaseID,
		DraftID:           0,
		CookieID:          facts.purchase.ListedCookieID,
		ItemID:            facts.purchase.ListedItemID,
		BeforePriceCents:  beforeCents,
		AfterPriceCents:   afterCents,
		FloorPriceCents:   facts.floorPriceCents,
		Status:            status,
		PlatformContacted: platformContacted,
		Reason:            reason,
		CreatedAtUnix:     facts.nowUnix,
	}
}
