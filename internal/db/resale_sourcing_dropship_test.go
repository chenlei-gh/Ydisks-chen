package db

import (
	"context"
	"errors"
	"testing"
)

// TestResaleSourcingOffersAndListingsCRUD 验证货源商品去重、用户隔离与直发映射幂等绑定。
func TestResaleSourcingOffersAndListingsCRUD(t *testing.T) {
	// store、cleanup 保存隔离 SQLite 测试库与释放回调。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 为本次数据库测试的根上下文。
	ctx := context.Background()

	// created、createErr 保存首次插入的货源记录与错误。
	created, createErr := store.ResaleSourcing.CreateOffer(ctx, ResaleSourceOffer{
		UserID:        1,
		Platform:      "1688",
		SourceItemID:  "offer-100",
		Title:         "蓝牙耳机保护壳",
		SourceURL:     "https://detail.1688.com/offer/100.html",
		CostCents:     850,
		ShippingCents: 300,
		MOQ:           2,
		SKUJSON:       `["透明","黑色"]`,
		ImageIDsJSON:  `["img-1"]`,
		ImportMode:    "manual",
		RiskFlagsJSON: `[]`,
		Notes:         "测试货源",
	})
	if createErr != nil {
		t.Fatalf("CreateOffer 失败: %v", createErr)
	}
	if created.ID <= 0 {
		t.Fatalf("预期返回正数主键，实际 %d", created.ID)
	}

	// _, dupErr 验证同用户同平台同上游商品标识冲突时返回 ErrSourcingConflict。
	if _, dupErr := store.ResaleSourcing.CreateOffer(ctx, ResaleSourceOffer{
		UserID:       1,
		Platform:     "1688",
		SourceItemID: "offer-100",
		Title:        "重复货源",
		SourceURL:    "https://detail.1688.com/offer/100.html",
	}); !errors.Is(dupErr, ErrSourcingConflict) {
		t.Fatalf("预期 ErrSourcingConflict，实际 %v", dupErr)
	}

	// _, crossErr 验证跨用户读取货源必须返回 ErrNotFound。
	if _, crossErr := store.ResaleSourcing.GetOffer(ctx, 2, created.ID); !errors.Is(crossErr, ErrNotFound) {
		t.Fatalf("预期跨用户读取返回 ErrNotFound，实际 %v", crossErr)
	}

	// updated、updateErr 验证按用户更新货源成功。
	created.Title = "蓝牙耳机保护壳-升级版"
	created.CostCents = 900
	// updateErr 是模拟局部更新失败或成功的错误。
	// updated 是局部更新后的货源记录。
	updated, updateErr := store.ResaleSourcing.UpdateOffer(ctx, *created)
	if updateErr != nil {
		t.Fatalf("UpdateOffer 失败: %v", updateErr)
	}
	if updated.Title != "蓝牙耳机保护壳-升级版" || updated.CostCents != 900 {
		t.Fatalf("更新后字段不符合预期: %+v", updated)
	}

	// list、listErr 验证按平台过滤列表返回正确记录。
	list, listErr := store.ResaleSourcing.ListOffers(ctx, 1, "1688", "active", 10)
	if listErr != nil || len(list) != 1 {
		t.Fatalf("ListOffers 失败或条数错误: len=%d err=%v", len(list), listErr)
	}

	// listing、bindErr 验证首次绑定直发映射。
	listing, bindErr := store.ResaleSourcing.UpsertDropshipListing(ctx, ResaleDropshipListing{
		UserID:         1,
		OfferID:        created.ID,
		CookieID:       "acc-1",
		ItemID:         "item-1",
		SKULabel:       "黑色",
		SalePriceCents: 2990,
		CostCents:      900,
		ShippingCents:  300,
		Enabled:        true,
	})
	if bindErr != nil {
		t.Fatalf("UpsertDropshipListing 失败: %v", bindErr)
	}

	// _, crossBindErr 验证跨用户不能覆盖已有直发映射。
	if _, crossBindErr := store.ResaleSourcing.UpsertDropshipListing(ctx, ResaleDropshipListing{
		UserID:   2,
		OfferID:  created.ID,
		CookieID: "acc-1",
		ItemID:   "item-1",
		Enabled:  true,
	}); !errors.Is(crossBindErr, ErrSourcingConflict) {
		t.Fatalf("预期跨用户绑定返回 ErrSourcingConflict，实际 %v", crossBindErr)
	}

	// hit、hitErr 验证启用中直发映射可被门禁查询命中。
	hit, hitErr := store.ResaleDropship.HasEnabledDropshipListing(ctx, "acc-1", "item-1")
	if hitErr != nil || !hit {
		t.Fatalf("预期命中启用直发映射: hit=%v err=%v", hit, hitErr)
	}

	// rebind、rebindErr 验证同用户停用直发映射后门禁不再命中。
	listing.Enabled = false
	// rebind 是重复绑定测试返回的映射记录。
	// rebindErr 是重复绑定或跨账号绑定返回的错误。
	rebind, rebindErr := store.ResaleSourcing.UpsertDropshipListing(ctx, *listing)
	if rebindErr != nil || rebind.ID != listing.ID {
		t.Fatalf("停用直发映射失败: %+v err=%v", rebind, rebindErr)
	}
	// hitAfterDisable、hitAfterErr 保存停用后的查询结果。
	hitAfterDisable, hitAfterErr := store.ResaleDropship.HasEnabledDropshipListing(ctx, "acc-1", "item-1")
	if hitAfterErr != nil || hitAfterDisable {
		t.Fatalf("预期停用后不命中: hit=%v err=%v", hitAfterDisable, hitAfterErr)
	}
}

// TestResaleDropshipTaskLifecycleAndOrderJoin 验证直发任务入队候选筛选、幂等性、状态冲突检测与联查订单字段。
func TestResaleDropshipTaskLifecycleAndOrderJoin(t *testing.T) {
	// store、cleanup 保存隔离 SQLite 测试库与释放回调。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 为本次数据库测试的根上下文。
	ctx := context.Background()

	// userErr 先插入所属用户满足 cookies 外键约束。
	if _, userErr := store.DB.ExecContext(ctx,
		`INSERT INTO users (id, username, email, password_hash) VALUES (1, "u1", "u1@example.com", "hash")`); userErr != nil {
		t.Fatalf("插入用户失败: %v", userErr)
	}
	// cookieErr 插入测试账号满足 orders 外键约束。
	if _, cookieErr := store.DB.ExecContext(ctx,
		`INSERT INTO cookies (id, value, user_id) VALUES (?, ?, ?)`,
		"acc-ds", "dummy-cookie", 1); cookieErr != nil {
		t.Fatalf("插入账号失败: %v", cookieErr)
	}
	// orderErr 插入待发货测试订单与已付款收件字段（不存入任务表）。
	if _, orderErr := store.DB.ExecContext(ctx,
		`INSERT INTO orders (order_id, item_id, cookie_id, order_status, receiver_name, receiver_phone, receiver_address, receiver_city)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		"ord-1", "item-ds", "acc-ds", "pending_ship", "张三", "13800138000", "某某街道100号", "杭州市"); orderErr != nil {
		t.Fatalf("插入订单失败: %v", orderErr)
	}
	// offer、offerErr 创建直发货源。
	offer, offerErr := store.ResaleSourcing.CreateOffer(ctx, ResaleSourceOffer{
		UserID:        1,
		Platform:      "1688",
		SourceItemID:  "ds-1",
		Title:         "手机支架",
		SourceURL:     "https://detail.1688.com/offer/200.html",
		CostCents:     500,
		ShippingCents: 200,
		ImageIDsJSON:  `["img-2"]`,
	})
	if offerErr != nil {
		t.Fatalf("CreateOffer 失败: %v", offerErr)
	}
	// _, bindErr 绑定启用中的直发映射。
	if _, bindErr := store.ResaleSourcing.UpsertDropshipListing(ctx, ResaleDropshipListing{
		UserID:         1,
		OfferID:        offer.ID,
		CookieID:       "acc-ds",
		ItemID:         "item-ds",
		SKULabel:       "银色",
		SalePriceCents: 1990,
		CostCents:      500,
		ShippingCents:  200,
		Enabled:        true,
	}); bindErr != nil {
		t.Fatalf("UpsertDropshipListing 失败: %v", bindErr)
	}

	// candidates、candErr 验证候选查询命中 pending_ship 订单且预估毛利正确。
	candidates, candErr := store.ResaleDropship.ListPendingShipOrdersForUser(ctx, 1, 20)
	if candErr != nil || len(candidates) != 1 {
		t.Fatalf("ListPendingShipOrdersForUser 失败: len=%d err=%v", len(candidates), candErr)
	}
	if candidates[0].EstimatedProfitCents != 1290 {
		t.Fatalf("预期预估毛利 1290 分，实际 %d", candidates[0].EstimatedProfitCents)
	}

	// task1、created1、err1 首次幂等入队。
	task1, created1, err1 := store.ResaleDropship.CreateTaskIdempotent(ctx, candidates[0])
	if err1 != nil || !created1 {
		t.Fatalf("首次 CreateTaskIdempotent 失败: created=%v err=%v", created1, err1)
	}
	// task2、created2、err2 重复入队应返回已有任务且 created=false。
	task2, created2, err2 := store.ResaleDropship.CreateTaskIdempotent(ctx, candidates[0])
	if err2 != nil || created2 || task2.ID != task1.ID {
		t.Fatalf("重复 CreateTaskIdempotent 不符合预期: id=%d created=%v err=%v", task2.ID, created2, err2)
	}

	// moved、moveErr 将任务推进到 upstream_ordered。
	moved, moveErr := store.ResaleDropship.UpdateTaskStatus(ctx, 1, task1.ID, "pending_purchase", "upstream_ordered", "1688-999", "", 1700001000)
	if moveErr != nil {
		t.Fatalf("UpdateTaskStatus 失败: %v", moveErr)
	}
	if moved.Task.Status != "upstream_ordered" || moved.Task.UpstreamOrderID != "1688-999" || moved.ReceiverCity != "杭州市" {
		t.Fatalf("推进状态或联查字段异常: %+v", moved)
	}

	// _, conflictErr 使用过期预期状态再次更新必须返回 ErrSourcingConflict。
	if _, conflictErr := store.ResaleDropship.UpdateTaskStatus(ctx, 1, task1.ID, "pending_purchase", "cancelled", "", "测试冲突", 1700001100); !errors.Is(conflictErr, ErrSourcingConflict) {
		t.Fatalf("预期状态冲突返回 ErrSourcingConflict，实际 %v", conflictErr)
	}

	// listAfter、listErr 验证已建任务的订单不再出现在待入队候选里。
	listAfter, listErr := store.ResaleDropship.ListPendingShipOrdersForUser(ctx, 1, 20)
	if listErr != nil || len(listAfter) != 0 {
		t.Fatalf("预期已入队订单不再重复出现: len=%d err=%v", len(listAfter), listErr)
	}
}
