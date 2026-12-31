package db

import (
	"context"
	"math"
	"testing"
)

// TestResaleDailyBriefStoreWindowHalfOpenBoundary 是变异锚点测试：半开窗口边界、退货排除、成本未知、运费兜底、费率钳制与金额上限不溢出。
func TestResaleDailyBriefStoreWindowHalfOpenBoundary(t *testing.T) {
	// 子测试一：半开窗口边界与退货排除。
	t.Run("半开窗口与退货排除", func(t *testing.T) {
		// s、cleanup 是本子测试临时库与清理函数。
		s, cleanup := newTestDB(t)
		defer cleanup()
		// ctx 是读写上下文。
		ctx := context.Background()
		// uid 是归属用户。
		uid := seedResaleUser(t, s, "brief-window-owner")
		// start、end 是半开窗口边界。
		start, end := int64(100000), int64(200000)
		// purchaseID 是窗口内成交关联的采购单。
		purchaseID := seedBriefPurchase(t, s, briefPurchaseSeed{UserID: uid, Category: "数码", BuyPriceCents: 6000, BuyShippingCents: 100, SellShippingCents: 0})
		// 窗口起点成交计入。
		seedBriefSale(t, s, uid, purchaseID, "ord-start", 10000, start, false)
		// 窗口终点成交不计入（放大额确保越界变异必红）。
		seedBriefSale(t, s, uid, purchaseID, "ord-end", 999999, end, false)
		// 起点前一秒成交不计入。
		seedBriefSale(t, s, uid, purchaseID, "ord-before", 888888, start-1, false)
		// 窗口内已退货成交不计 SaleCount，但计 ReturnedSaleCount。
		seedBriefSale(t, s, uid, purchaseID, "ord-returned", 5000, start+10, true)
		// 窗口终点已退货成交同样不计 ReturnedSaleCount。
		seedBriefSale(t, s, uid, purchaseID, "ord-returned-end", 6000, end, true)
		// agg 是窗口聚合结果。
		agg, aggErr := s.ResaleDailyBrief.GetWindowSalesAggregate(ctx, uid, start, end, 200, 500, 500)
		if aggErr != nil {
			t.Fatalf("窗口聚合: %v", aggErr)
		}
		if agg.SaleCount != 1 {
			t.Fatalf("SaleCount 应为 1（仅起点未退货单）: %+v", agg)
		}
		// 毛利 = 10000 - 6000 - 100 - 200(默认运费) = 3700；平台费与预估损耗各 (10000*500)/10000 = 500。
		if agg.GrossCents != 3700 || agg.PlatformFeeCents != 500 || agg.ExpectedReturnLossCents != 500 || agg.UnknownCostSales != 0 {
			t.Fatalf("窗口聚合金额不符: %+v", agg)
		}
		// 退货损失按 occurred_at_unix 半开窗口：起点计入，终点与起点前一秒不计。
		seedBriefReturn(t, s, uid, purchaseID, 300, start)
		seedBriefReturn(t, s, uid, purchaseID, 777, end)
		seedBriefReturn(t, s, uid, purchaseID, 666, start-1)
		// lossCents、lossRows、returnedCount 是退货聚合三元组。
		lossCents, lossRows, returnedCount, retErr := s.ResaleDailyBrief.GetWindowReturnAggregate(ctx, uid, start, end)
		if retErr != nil {
			t.Fatalf("退货聚合: %v", retErr)
		}
		if lossCents != 300 || lossRows != 1 || returnedCount != 1 {
			t.Fatalf("退货聚合不符: loss=%d rows=%d returned=%d", lossCents, lossRows, returnedCount)
		}
	})

	// 子测试二：缺失与跨用户采购关联的成本未知口径。
	t.Run("缺失与跨用户采购成本未知", func(t *testing.T) {
		// s、cleanup 是本子测试临时库与清理函数。
		s, cleanup := newTestDB(t)
		defer cleanup()
		// ctx 是读写上下文。
		ctx := context.Background()
		// uid、otherUID 是两个本地用户。
		uid, otherUID := seedResaleUser(t, s, "brief-unknown-owner"), seedResaleUser(t, s, "brief-unknown-other")
		// start、end 是半开窗口边界。
		start, end := int64(100000), int64(200000)
		// otherPurchase 属于他人，跨用户 JOIN 取不到成本。
		otherPurchase := seedBriefPurchase(t, s, briefPurchaseSeed{UserID: otherUID, BuyPriceCents: 6000, BuyShippingCents: 100})
		// 跨用户采购关联的成交：成本按 0。
		seedBriefSale(t, s, uid, otherPurchase, "ord-cross", 10000, start+1, false)
		// 缺失采购关联的成交：成本按 0。
		seedBriefSaleWithoutPurchase(t, s, uid, "ord-missing", 20000, start+2)
		// agg 是窗口聚合结果。
		agg, aggErr := s.ResaleDailyBrief.GetWindowSalesAggregate(ctx, uid, start, end, 200, 500, 0)
		if aggErr != nil {
			t.Fatalf("窗口聚合: %v", aggErr)
		}
		// SaleCount=2，买入成本全 0，卖出运费用默认 200×2=400，毛利=30000-400=29600，平台费=500+1000=1500。
		if agg.SaleCount != 2 || agg.UnknownCostSales != 2 || agg.GrossCents != 29600 || agg.PlatformFeeCents != 1500 {
			t.Fatalf("成本未知聚合不符: %+v", agg)
		}
	})

	// 子测试三：卖出运费为 0 用默认兜底、非 0 用自身，负默认钳 0。
	t.Run("卖出运费兜底与自身值", func(t *testing.T) {
		// s、cleanup 是本子测试临时库与清理函数。
		s, cleanup := newTestDB(t)
		defer cleanup()
		// ctx 是读写上下文。
		ctx := context.Background()
		// uid 是归属用户。
		uid := seedResaleUser(t, s, "brief-ship-owner")
		// start、end 是半开窗口边界。
		start, end := int64(100000), int64(200000)
		// pZero 卖出运费为 0 触发默认兜底；pOwn 卖出运费非 0 用自身。
		pZero := seedBriefPurchase(t, s, briefPurchaseSeed{UserID: uid, SellShippingCents: 0})
		// pOwn 卖出运费非 0，聚合应使用其自身值而非默认兜底。
		pOwn := seedBriefPurchase(t, s, briefPurchaseSeed{UserID: uid, SellShippingCents: 350})
		// 两笔成交各挂一个采购单。
		seedBriefSale(t, s, uid, pZero, "ord-zero", 10000, start+1, false)
		seedBriefSale(t, s, uid, pOwn, "ord-own", 10000, start+2, false)
		// 默认运费 200：sellShipSum = 200 + 350 = 550，毛利 = 20000 - 550 = 19450。
		agg, aggErr := s.ResaleDailyBrief.GetWindowSalesAggregate(ctx, uid, start, end, 200, 0, 0)
		if aggErr != nil {
			t.Fatalf("窗口聚合: %v", aggErr)
		}
		if agg.GrossCents != 19450 {
			t.Fatalf("卖出运费兜底毛利不符: %+v", agg)
		}
		// 负默认运费钳 0：sellShipSum = 0 + 350 = 350，毛利 = 20000 - 350 = 19650。
		aggNeg, negErr := s.ResaleDailyBrief.GetWindowSalesAggregate(ctx, uid, start, end, -50, 0, 0)
		if negErr != nil || aggNeg.GrossCents != 19650 {
			t.Fatalf("负默认运费应钳 0: %+v err=%v", aggNeg, negErr)
		}
	})

	// 子测试四：费率负数钳 0、超万分比钳 10000。
	t.Run("费率钳制", func(t *testing.T) {
		// s、cleanup 是本子测试临时库与清理函数。
		s, cleanup := newTestDB(t)
		defer cleanup()
		// ctx 是读写上下文。
		ctx := context.Background()
		// uid 是归属用户。
		uid := seedResaleUser(t, s, "brief-bps-owner")
		// start、end 是半开窗口边界。
		start, end := int64(100000), int64(200000)
		// purchaseID 是成交关联采购单。
		purchaseID := seedBriefPurchase(t, s, briefPurchaseSeed{UserID: uid})
		// 一笔万元成交用于费率换算。
		seedBriefSale(t, s, uid, purchaseID, "ord-bps", 10000, start+1, false)
		// 负平台费钳 0、超上限预估损耗钳满额。
		agg, aggErr := s.ResaleDailyBrief.GetWindowSalesAggregate(ctx, uid, start, end, 0, -100, 20000)
		if aggErr != nil {
			t.Fatalf("窗口聚合: %v", aggErr)
		}
		if agg.PlatformFeeCents != 0 || agg.ExpectedReturnLossCents != 10000 {
			t.Fatalf("费率钳制不符: %+v", agg)
		}
		// 超上限平台费同样钳到满额。
		aggHigh, highErr := s.ResaleDailyBrief.GetWindowSalesAggregate(ctx, uid, start, end, 0, 20000, 0)
		if highErr != nil || aggHigh.PlatformFeeCents != 10000 {
			t.Fatalf("平台费超上限应钳 10000: %+v err=%v", aggHigh, highErr)
		}
	})

	// 子测试五：金额接近上限时先截断再计费，不溢出且结果正确。
	t.Run("金额上限不溢出", func(t *testing.T) {
		// s、cleanup 是本子测试临时库与清理函数。
		s, cleanup := newTestDB(t)
		defer cleanup()
		// ctx 是读写上下文。
		ctx := context.Background()
		// uid 是归属用户。
		uid := seedResaleUser(t, s, "brief-cap-owner")
		// start、end 是半开窗口边界。
		start, end := int64(100000), int64(200000)
		// amountCap 独立按 math.MaxInt64/10000 计算，不复用生产常量以便变异可见。
		amountCap := int64(math.MaxInt64) / 10000
		// 三笔成交各挂独立采购单（成本 0）：恰上限、超上限、零金额。
		pCap := seedBriefPurchase(t, s, briefPurchaseSeed{UserID: uid})
		// pOver 挂超上限金额成交，验证计费按上限截断。
		pOver := seedBriefPurchase(t, s, briefPurchaseSeed{UserID: uid})
		// pZero 挂零金额成交，验证零金额不产生平台费与损耗。
		pZero := seedBriefPurchase(t, s, briefPurchaseSeed{UserID: uid})
		// 恰上限、超上限与零金额三笔成交。
		seedBriefSale(t, s, uid, pCap, "ord-cap", amountCap, start+1, false)
		seedBriefSale(t, s, uid, pOver, "ord-over", amountCap+5000, start+2, false)
		seedBriefSale(t, s, uid, pZero, "ord-zero-amt", 0, start+3, false)
		// 满额费率下：恰上限与超上限都按 amountCap 计费，零金额不计费；合计 2*amountCap 不溢出。
		agg, aggErr := s.ResaleDailyBrief.GetWindowSalesAggregate(ctx, uid, start, end, 0, 10000, 10000)
		if aggErr != nil {
			t.Fatalf("窗口聚合: %v", aggErr)
		}
		if agg.SaleCount != 3 || agg.PlatformFeeCents != 2*amountCap || agg.ExpectedReturnLossCents != 2*amountCap {
			t.Fatalf("金额上限计费不符: %+v amountCap=%d", agg, amountCap)
		}
		// 毛利 = (amountCap + amountCap+5000 + 0) - 0 = 2*amountCap+5000。
		if agg.GrossCents != 2*amountCap+5000 {
			t.Fatalf("金额上限毛利不符: %+v", agg)
		}
	})
}

// TestResaleDailyBriefStorePressureCandidates 验证压货预筛的整天边界、状态/上架过滤、limit 截断、跨用户隔离与阈值钳制。
func TestResaleDailyBriefStorePressureCandidates(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是读写上下文。
	ctx := context.Background()
	// uid、otherUID 是两个本地用户。
	uid, otherUID := seedResaleUser(t, s, "brief-pressure-owner"), seedResaleUser(t, s, "brief-pressure-other")
	// now 是压货计算当前时间。
	now := int64(1_700_000_000)
	// thresholdDays=7 时入选门槛为 8 整天秒数（与 floorDivide>阈值 严格等价，刚好阈值整天不算压货）。
	thresholdDays := 7
	// minAge 是入选所需最小在售秒数。
	minAge := int64(thresholdDays+1) * 86400
	// 恰好阈值整天（7 天）不入选。
	seedBriefPurchase(t, s, briefPurchaseSeed{UserID: uid, Title: "刚好阈值", ListedAtUnix: now - int64(thresholdDays)*86400, ExpectedPriceCents: 5000, FloorPriceCents: 3000})
	// 门槛前一秒不入选。
	seedBriefPurchase(t, s, briefPurchaseSeed{UserID: uid, Title: "门槛前一秒", ListedAtUnix: now - (minAge - 1)})
	// 恰达门槛入选。
	idAt := seedBriefPurchase(t, s, briefPurchaseSeed{UserID: uid, Title: "恰达门槛", ListedAtUnix: now - minAge, ExpectedPriceCents: 6000, FloorPriceCents: 4000})
	// 超过门槛入选。
	seedBriefPurchase(t, s, briefPurchaseSeed{UserID: uid, Title: "超过门槛", ListedAtUnix: now - minAge - 100})
	// 未上架（listed_at=0）不入选。
	seedBriefPurchase(t, s, briefPurchaseSeed{UserID: uid, Title: "未上架", ListedAtUnix: 0})
	// 非 listed 状态不入选。
	seedBriefPurchase(t, s, briefPurchaseSeed{UserID: uid, Title: "已售", Status: "sold", ListedAtUnix: now - minAge - 200})
	// 他人采购不入选。
	seedBriefPurchase(t, s, briefPurchaseSeed{UserID: otherUID, Title: "他人", ListedAtUnix: now - minAge - 300})
	// total、items 是压货预筛总数与明细。
	total, items, err := s.ResaleDailyBrief.ListPressurePurchaseCandidates(ctx, uid, now, thresholdDays, 10)
	if err != nil {
		t.Fatalf("压货预筛: %v", err)
	}
	if total != 2 || len(items) != 2 {
		t.Fatalf("应恰 2 条入选: total=%d len=%d", total, len(items))
	}
	// 明细按上架最早排序：超过门槛（更早）在前，恰达门槛在后。
	if items[0].Title != "超过门槛" || items[1].PurchaseID != idAt {
		t.Fatalf("压货明细排序/内容不符: %+v", items)
	}
	if items[1].ExpectedPriceCents != 6000 || items[1].FloorPriceCents != 4000 {
		t.Fatalf("压货明细金额不符: %+v", items[1])
	}
	// limit=1 时明细截断但总数仍精确。
	totalLimited, limited, limitedErr := s.ResaleDailyBrief.ListPressurePurchaseCandidates(ctx, uid, now, thresholdDays, 1)
	if limitedErr != nil || totalLimited != 2 || len(limited) != 1 {
		t.Fatalf("limit 截断不符: total=%d len=%d err=%v", totalLimited, len(limited), limitedErr)
	}
	// thresholdDays<=0 返回 (0, 非 nil 空切片, nil) 且提前返回不执行 SQL。
	zeroTotal, zeroItems, zeroErr := s.ResaleDailyBrief.ListPressurePurchaseCandidates(ctx, uid, now, 0, 10)
	if zeroErr != nil || zeroTotal != 0 || zeroItems == nil || len(zeroItems) != 0 {
		t.Fatalf("阈值<=0 应返回空: total=%d items=%#v err=%v", zeroTotal, zeroItems, zeroErr)
	}
	// 跨用户隔离：他人恰 1 条入选。
	otherTotal, otherItems, otherErr := s.ResaleDailyBrief.ListPressurePurchaseCandidates(ctx, otherUID, now, thresholdDays, 10)
	if otherErr != nil || otherTotal != 1 || len(otherItems) != 1 {
		t.Fatalf("他人压货应恰 1 条: total=%d len=%d err=%v", otherTotal, len(otherItems), otherErr)
	}
	// 超大阈值钳制不溢出（200000 截为 100000），仍正常返回。
	_, _, clampErr := s.ResaleDailyBrief.ListPressurePurchaseCandidates(ctx, uid, now, 200000, 10)
	if clampErr != nil {
		t.Fatalf("超大阈值钳制不应报错: %v", clampErr)
	}
}

// TestResaleDailyBriefStoreTaggedConversations 验证意向会话去重、空 intent 排除、半开窗口边界与归属只按 cookies.user_id。
func TestResaleDailyBriefStoreTaggedConversations(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是读写上下文。
	ctx := context.Background()
	// uid、otherUID 是两个本地用户。
	uid, otherUID := seedResaleUser(t, s, "brief-conv-owner"), seedResaleUser(t, s, "brief-conv-other")
	// start、end 是半开窗口边界。
	start, end := int64(100000), int64(200000)
	// 两个账号属 uid，一个属他人。
	seedBriefCookie(t, s, "conv-cookie-a", uid)
	seedBriefCookie(t, s, "conv-cookie-b", uid)
	seedBriefCookie(t, s, "conv-cookie-other", otherUID)
	// insertConv 造一条会话；intent 可空，created_at 用 UTC 字符串，buyerID 是平台买家标识（不参与本地归属）。
	insertConv := func(cookieID, chatID, buyerID string, intent any, createdAtUnix int64) {
		// 插入失败直接终止测试。
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO ai_conversations (cookie_id,chat_id,user_id,item_id,role,content,intent,created_at) VALUES (?,?,?,?,?,?,?,?)`,
			cookieID, chatID, buyerID, "item-1", "user", "内容", intent, briefTimestampUTC(createdAtUnix)); err != nil {
			t.Fatalf("插入会话: %v", err)
		}
	}
	// 同 (cookie,chat) 多条非空 intent 只计 1。
	insertConv("conv-cookie-a", "chat-1", "buyer-x", "buy", start+1)
	insertConv("conv-cookie-a", "chat-1", "buyer-x", "ask", start+2)
	// 另一 chat 计 1。
	insertConv("conv-cookie-a", "chat-2", "buyer-y", "buy", start+3)
	// 另一 cookie 的同名 chat 独立计 1。
	insertConv("conv-cookie-b", "chat-1", "buyer-z", "buy", start+4)
	// 空串与 NULL intent 不计。
	insertConv("conv-cookie-a", "chat-empty", "buyer-x", "", start+5)
	insertConv("conv-cookie-a", "chat-null", "buyer-x", nil, start+6)
	// 窗口终点与起点前一秒不计。
	insertConv("conv-cookie-a", "chat-end", "buyer-x", "buy", end)
	insertConv("conv-cookie-a", "chat-before", "buyer-x", "buy", start-1)
	// 他人 cookie 的会话不计入 uid。
	insertConv("conv-cookie-other", "chat-1", "buyer-x", "buy", start+7)
	// count 是 uid 窗口内去重会话数：chat-1(a)、chat-2(a)、chat-1(b) 共 3。
	count, err := s.ResaleDailyBrief.CountTaggedConversations(ctx, uid, start, end)
	if err != nil || count != 3 {
		t.Fatalf("去重会话数应为 3: count=%d err=%v", count, err)
	}
	// 把 chat-1(a) 的平台买家标识改成他人串，归属仍只按 cookies.user_id，计数不变。
	if _, updErr := s.DB.ExecContext(ctx, `UPDATE ai_conversations SET user_id=? WHERE cookie_id=? AND chat_id=?`, "999999", "conv-cookie-a", "chat-1"); updErr != nil {
		t.Fatalf("改写平台买家标识: %v", updErr)
	}
	// recount 确认平台买家标识不影响本地归属。
	recount, recountErr := s.ResaleDailyBrief.CountTaggedConversations(ctx, uid, start, end)
	if recountErr != nil || recount != 3 {
		t.Fatalf("平台买家标识不应影响归属: count=%d err=%v", recount, recountErr)
	}
}
