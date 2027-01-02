package db

import (
	"context"
	"errors"
	"testing"
)

// seedSourcingUser 在隔离测试库中插入一个指定主键的虚拟用户，用于满足 cookies 表外键约束。
// ctx 控制写入生命周期，userID 为预分配的用户主键，username 为虚构登录名；返回插入错误。
func seedSourcingUser(ctx context.Context, store *Store, userID int64, username string) error {
	// _, err 保存用户插入结果与错误。
	_, err := store.DB.ExecContext(ctx,
		`INSERT INTO users (id, username, email, password_hash) VALUES (?, ?, ?, ?)`,
		userID, username, username+"@example.com", "hash")
	return err
}

// seedSourcingCookie 插入一个归属指定用户的虚拟闲鱼账号，满足 orders 表外键约束。
// ctx 控制写入生命周期，store 为隔离测试库，cookieID 为虚构账号标识，userID 为归属用户主键；返回插入错误。
func seedSourcingCookie(ctx context.Context, store *Store, cookieID string, userID int64) error {
	// _, err 保存账号插入结果与错误。
	_, err := store.DB.ExecContext(ctx,
		`INSERT INTO cookies (id, value, user_id) VALUES (?, ?, ?)`,
		cookieID, "dummy-cookie", userID)
	return err
}

// seedSourcingOrder 插入一条处于指定状态的虚拟订单，用于验证候选筛选与任务联查。
// ctx 控制写入生命周期，store 为隔离测试库；orderID、itemID、cookieID 为虚构标识，
// status 为订单状态，receiverCity 为虚构城市名；返回插入错误。
func seedSourcingOrder(ctx context.Context, store *Store, orderID, itemID, cookieID, status, receiverCity string) error {
	// _, err 保存订单插入结果与错误。
	_, err := store.DB.ExecContext(ctx,
		`INSERT INTO orders (order_id, item_id, cookie_id, order_status, receiver_name, receiver_phone, receiver_address, receiver_city)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		orderID, itemID, cookieID, status, "李四", "13800000000", "虚构路1号", receiverCity)
	return err
}

// newResaleListingFixture 构造一条直发映射入参，字段取值均为虚构测试数据。
// userID 为映射归属用户，offerID 为关联货源主键，cookieID 与 itemID 定位闲鱼商品，
// sale、cost、shipping 分别为售价、进价与运费快照（单位：分），enabled 表示是否启用。
func newResaleListingFixture(userID, offerID int64, cookieID, itemID string, sale, cost, shipping int64, enabled bool) ResaleDropshipListing {
	return ResaleDropshipListing{
		UserID:         userID,
		OfferID:        offerID,
		CookieID:       cookieID,
		ItemID:         itemID,
		SKULabel:       "默认规格",
		SalePriceCents: sale,
		CostCents:      cost,
		ShippingCents:  shipping,
		Enabled:        enabled,
	}
}

// TestResaleSourcingNormalizeLimitBoundaries 验证列表条数归一化在缺省、越界与常规三种输入下的返回值。
func TestResaleSourcingNormalizeLimitBoundaries(t *testing.T) {
	// cases 列出输入条数与期望归一化结果，覆盖缺省、负数、上限内与超上限。
	cases := []struct {
		// in 是调用方传入的原始条数上限。
		in int
		// want 是期望应用到 SQL 的归一化条数。
		want int
	}{
		{in: 0, want: resaleSourcingDefaultLimit},
		{in: -5, want: resaleSourcingDefaultLimit},
		{in: 1, want: 1},
		{in: 150, want: 150},
		{in: resaleSourcingMaxLimit, want: resaleSourcingMaxLimit},
		{in: resaleSourcingMaxLimit + 1, want: resaleSourcingMaxLimit},
		{in: 99999, want: resaleSourcingMaxLimit},
	}
	// tc 是当前待校验的归一化用例。
	for _, tc := range cases {
		// got 是实际归一化后的条数。
		if got := normalizeSourcingLimit(tc.in); got != tc.want {
			t.Errorf("normalizeSourcingLimit(%d)=%d，期望 %d", tc.in, got, tc.want)
		}
	}
}

// TestResaleSourcingListOffersFiltersAndLimit 验证货源列表在无过滤、按状态过滤与条数截断下的返回结果。
func TestResaleSourcingListOffersFiltersAndLimit(t *testing.T) {
	// store、cleanup 保存隔离 SQLite 测试库与释放回调。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 为本次数据库测试的根上下文。
	ctx := context.Background()

	// activeA 是用户 1 在 1688 平台的启用货源。
	activeA, _ := store.ResaleSourcing.CreateOffer(ctx, ResaleSourceOffer{
		UserID: 1, Platform: "1688", SourceItemID: "la-1", Title: "启用货源A", SourceURL: "https://detail.1688.com/offer/1.html",
		CreatedAtUnix: 1700000000, UpdatedAtUnix: 1700000100,
	})
	// archivedB 是用户 1 在 1688 平台的归档货源。
	archivedB, _ := store.ResaleSourcing.CreateOffer(ctx, ResaleSourceOffer{
		UserID: 1, Platform: "1688", SourceItemID: "lb-2", Title: "归档货源B", SourceURL: "https://detail.1688.com/offer/2.html",
		Status: "archived", CreatedAtUnix: 1700000000, UpdatedAtUnix: 1700000200,
	})
	// otherC 是用户 2 的货源，用于验证用户隔离。
	_, otherCErr := store.ResaleSourcing.CreateOffer(ctx, ResaleSourceOffer{
		UserID: 2, Platform: "1688", SourceItemID: "lc-3", Title: "他人货源C", SourceURL: "https://detail.1688.com/offer/3.html",
		CreatedAtUnix: 1700000000, UpdatedAtUnix: 1700000300,
	})
	if otherCErr != nil {
		t.Fatalf("插入他人货源失败: %v", otherCErr)
	}

	// all 是不带平台与状态过滤时用户 1 的货源列表，应包含启用与归档两条。
	all, allErr := store.ResaleSourcing.ListOffers(ctx, 1, "", "", 10)
	if allErr != nil {
		t.Fatalf("ListOffers 无过滤失败: %v", allErr)
	}
	if len(all) != 2 {
		t.Fatalf("无过滤应返回 2 条，实际 %d", len(all))
	}
	// all 按 updated_at_unix 倒序，最近更新的归档货源应排在首位。
	if all[0].ID != archivedB.ID || all[1].ID != activeA.ID {
		t.Fatalf("无过滤排序不符合更新时间倒序: first=%d second=%d", all[0].ID, all[1].ID)
	}

	// archivedList 是仅按归档状态过滤的结果，应只含归档货源。
	archivedList, archivedErr := store.ResaleSourcing.ListOffers(ctx, 1, "", "archived", 10)
	if archivedErr != nil {
		t.Fatalf("ListOffers 归档过滤失败: %v", archivedErr)
	}
	if len(archivedList) != 1 || archivedList[0].ID != archivedB.ID {
		t.Fatalf("归档过滤应只返回归档货源，实际 len=%d", len(archivedList))
	}

	// limited 是 limit=1 时的截断结果，应只保留最近更新的一条。
	limited, limitedErr := store.ResaleSourcing.ListOffers(ctx, 1, "", "", 1)
	if limitedErr != nil {
		t.Fatalf("ListOffers limit=1 失败: %v", limitedErr)
	}
	if len(limited) != 1 || limited[0].ID != archivedB.ID {
		t.Fatalf("limit=1 应只返回最近更新的一条，实际 len=%d", len(limited))
	}

	// isolated 是用户 2 视角的列表，不应看到用户 1 的货源。
	isolated, isolatedErr := store.ResaleSourcing.ListOffers(ctx, 2, "", "", 10)
	if isolatedErr != nil {
		t.Fatalf("ListOffers 用户 2 失败: %v", isolatedErr)
	}
	if len(isolated) != 1 || isolated[0].UserID != 2 {
		t.Fatalf("用户 2 应只看到自己的货源，实际 len=%d", len(isolated))
	}

	// zeroLimit 是 limit=0 时套用默认上限的结果，应返回用户 1 的全部两条。
	zeroLimit, zeroLimitErr := store.ResaleSourcing.ListOffers(ctx, 1, "", "", 0)
	if zeroLimitErr != nil || len(zeroLimit) != 2 {
		t.Fatalf("limit=0 应套用默认上限返回 2 条，实际 len=%d err=%v", len(zeroLimit), zeroLimitErr)
	}

	// padded 是平台与状态带首尾空白时的过滤结果，空白应被裁剪后仍能命中。
	padded, paddedErr := store.ResaleSourcing.ListOffers(ctx, 1, " 1688 ", " archived ", 10)
	if paddedErr != nil || len(padded) != 1 || padded[0].ID != archivedB.ID {
		t.Fatalf("带空白过滤值应被裁剪后命中归档货源，实际 len=%d err=%v", len(padded), paddedErr)
	}
}

// TestResaleSourcingUpdateOfferFullFieldsAndNotFound 验证货源全字段更新回读，以及不存在或跨用户时返回 ErrNotFound。
func TestResaleSourcingUpdateOfferFullFieldsAndNotFound(t *testing.T) {
	// store、cleanup 保存隔离 SQLite 测试库与释放回调。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 为本次数据库测试的根上下文。
	ctx := context.Background()

	// created 是待全量更新的初始货源。
	created, createErr := store.ResaleSourcing.CreateOffer(ctx, ResaleSourceOffer{
		UserID: 1, Platform: "pdd_wholesale", SourceItemID: "uf-1", Title: "初始标题", SourceURL: "https://mobile.yangkeduo.com/goods/1.html",
		CostCents: 100, ShippingCents: 200, MOQ: 1, Notes: "初始备注",
	})
	if createErr != nil {
		t.Fatalf("CreateOffer 失败: %v", createErr)
	}

	// toUpdate 是覆盖全部可更新字段后的货源快照，含状态、备注、图片与风险标记。
	toUpdate := *created
	toUpdate.Title = "全量更新标题"
	toUpdate.SourceURL = "https://mobile.yangkeduo.com/goods/1-updated.html"
	toUpdate.CostCents = 1234
	toUpdate.ShippingCents = 567
	toUpdate.MOQ = 9
	toUpdate.SKUJSON = `["红色","蓝色"]`
	toUpdate.ImageIDsJSON = `["img-a","img-b"]`
	toUpdate.RiskFlagsJSON = `["brand"]`
	toUpdate.Status = "archived"
	toUpdate.Notes = "全量更新备注"
	toUpdate.UpdatedAtUnix = 1700009999

	// updated 是全量更新后回读的货源记录。
	updated, updateErr := store.ResaleSourcing.UpdateOffer(ctx, toUpdate)
	if updateErr != nil {
		t.Fatalf("UpdateOffer 失败: %v", updateErr)
	}
	if updated.Title != toUpdate.Title || updated.SourceURL != toUpdate.SourceURL ||
		updated.CostCents != 1234 || updated.ShippingCents != 567 || updated.MOQ != 9 ||
		updated.SKUJSON != toUpdate.SKUJSON || updated.ImageIDsJSON != toUpdate.ImageIDsJSON ||
		updated.RiskFlagsJSON != toUpdate.RiskFlagsJSON || updated.Status != "archived" ||
		updated.Notes != toUpdate.Notes || updated.UpdatedAtUnix != 1700009999 {
		t.Fatalf("全量更新后字段不符合预期: %+v", updated)
	}

	// noTimeUpdate 验证 updated_at_unix 缺省为 0 时由仓储自动填充为当前时间。
	noTimeUpdate := toUpdate
	noTimeUpdate.UpdatedAtUnix = 0
	// autoTime 是缺省时间戳更新后回读的记录。
	autoTime, autoTimeErr := store.ResaleSourcing.UpdateOffer(ctx, noTimeUpdate)
	if autoTimeErr != nil {
		t.Fatalf("缺省时间戳 UpdateOffer 失败: %v", autoTimeErr)
	}
	if autoTime.UpdatedAtUnix <= 0 {
		t.Fatalf("缺省时间戳应被自动填充为正数，实际 %d", autoTime.UpdatedAtUnix)
	}

	// missing 是主键不存在时的更新入参。
	missing := toUpdate
	missing.ID = 99999
	// _, missingErr 验证更新不存在的货源返回 ErrNotFound。
	if _, missingErr := store.ResaleSourcing.UpdateOffer(ctx, missing); !errors.Is(missingErr, ErrNotFound) {
		t.Fatalf("更新不存在货源应返回 ErrNotFound，实际 %v", missingErr)
	}

	// crossUser 是把归属用户改为他人后的更新入参。
	crossUser := toUpdate
	crossUser.UserID = 2
	// _, crossErr 验证跨用户更新返回 ErrNotFound 而不泄露记录存在性。
	if _, crossErr := store.ResaleSourcing.UpdateOffer(ctx, crossUser); !errors.Is(crossErr, ErrNotFound) {
		t.Fatalf("跨用户更新应返回 ErrNotFound，实际 %v", crossErr)
	}
}

// TestResaleSourcingGetEnabledDropshipListingStates 验证启用映射命中、停用与不存在映射返回 ErrNotFound。
func TestResaleSourcingGetEnabledDropshipListingStates(t *testing.T) {
	// store、cleanup 保存隔离 SQLite 测试库与释放回调。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 为本次数据库测试的根上下文。
	ctx := context.Background()

	// offer 是直发映射关联的货源。
	offer, offerErr := store.ResaleSourcing.CreateOffer(ctx, ResaleSourceOffer{
		UserID: 1, Platform: "1688", SourceItemID: "gl-1", Title: "门禁货源", SourceURL: "https://detail.1688.com/offer/9.html",
	})
	if offerErr != nil {
		t.Fatalf("CreateOffer 失败: %v", offerErr)
	}
	// enabledListing 是启用中的直发映射。
	enabledListing, enabledErr := store.ResaleSourcing.UpsertDropshipListing(ctx, newResaleListingFixture(1, offer.ID, "acc-g", "item-g", 1990, 500, 100, true))
	if enabledErr != nil {
		t.Fatalf("UpsertDropshipListing 失败: %v", enabledErr)
	}
	// disabledListing 是另一条已停用的直发映射。
	_, disabledErr := store.ResaleSourcing.UpsertDropshipListing(ctx, newResaleListingFixture(1, offer.ID, "acc-g", "item-g-off", 1990, 500, 100, false))
	if disabledErr != nil {
		t.Fatalf("插入停用映射失败: %v", disabledErr)
	}

	// hit 是按启用映射的账号与商品查询到的记录。
	hit, hitErr := store.ResaleSourcing.GetEnabledDropshipListing(ctx, "acc-g", "item-g")
	if hitErr != nil {
		t.Fatalf("GetEnabledDropshipListing 命中失败: %v", hitErr)
	}
	if hit.ID != enabledListing.ID || !hit.Enabled || hit.UserID != 1 {
		t.Fatalf("启用映射命中结果不符合预期: %+v", hit)
	}

	// _, disabledHitErr 验证已停用的映射按启用条件查询时返回 ErrNotFound。
	if _, disabledHitErr := store.ResaleSourcing.GetEnabledDropshipListing(ctx, "acc-g", "item-g-off"); !errors.Is(disabledHitErr, ErrNotFound) {
		t.Fatalf("停用映射应返回 ErrNotFound，实际 %v", disabledHitErr)
	}

	// _, missingErr 验证完全不存在的映射返回 ErrNotFound。
	if _, missingErr := store.ResaleSourcing.GetEnabledDropshipListing(ctx, "acc-none", "item-none"); !errors.Is(missingErr, ErrNotFound) {
		t.Fatalf("不存在映射应返回 ErrNotFound，实际 %v", missingErr)
	}
}

// TestResaleSourcingListDropshipListingsFilters 验证直发映射列表在无货源过滤、按货源过滤、用户隔离与条数截断下的结果。
func TestResaleSourcingListDropshipListingsFilters(t *testing.T) {
	// store、cleanup 保存隔离 SQLite 测试库与释放回调。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 为本次数据库测试的根上下文。
	ctx := context.Background()

	// offerX 是用于分组映射的货源 X。
	offerX, offerXErr := store.ResaleSourcing.CreateOffer(ctx, ResaleSourceOffer{
		UserID: 1, Platform: "1688", SourceItemID: "lx-1", Title: "货源X", SourceURL: "https://detail.1688.com/offer/10.html",
	})
	if offerXErr != nil {
		t.Fatalf("创建货源 X 失败: %v", offerXErr)
	}
	// offerY 是用于分组映射的货源 Y。
	offerY, offerYErr := store.ResaleSourcing.CreateOffer(ctx, ResaleSourceOffer{
		UserID: 1, Platform: "1688", SourceItemID: "ly-2", Title: "货源Y", SourceURL: "https://detail.1688.com/offer/11.html",
	})
	if offerYErr != nil {
		t.Fatalf("创建货源 Y 失败: %v", offerYErr)
	}

	// listings 依次写入三条映射：用户 1 绑货源 X、用户 1 绑货源 Y、用户 2 绑货源 Y。
	listings := []struct {
		// fixture 是当前待写入的直发映射入参。
		fixture ResaleDropshipListing
		// updatedAt 是该映射的更新时间，用于验证倒序排列。
		updatedAt int64
	}{
		{fixture: newResaleListingFixture(1, offerX.ID, "acc-x1", "item-x1", 1000, 300, 100, true), updatedAt: 1700000100},
		{fixture: newResaleListingFixture(1, offerY.ID, "acc-y1", "item-y1", 2000, 400, 100, true), updatedAt: 1700000300},
		{fixture: newResaleListingFixture(2, offerY.ID, "acc-y2", "item-y2", 3000, 500, 100, true), updatedAt: 1700000200},
	}
	// entry 是当前待写入的映射条目及其更新时间。
	for _, entry := range listings {
		// toInsert 是写入前补齐更新时间的映射入参。
		toInsert := entry.fixture
		toInsert.UpdatedAtUnix = entry.updatedAt
		// _, insertErr 保存当前映射的插入错误。
		if _, insertErr := store.ResaleSourcing.UpsertDropshipListing(ctx, toInsert); insertErr != nil {
			t.Fatalf("插入直发映射失败: %v", insertErr)
		}
	}

	// all 是用户 1 不带货源过滤的映射列表，应返回两条且按更新时间倒序。
	all, allErr := store.ResaleSourcing.ListDropshipListings(ctx, 1, 0, 10)
	if allErr != nil {
		t.Fatalf("ListDropshipListings 无过滤失败: %v", allErr)
	}
	if len(all) != 2 {
		t.Fatalf("用户 1 应有 2 条映射，实际 %d", len(all))
	}
	if all[0].ItemID != "item-y1" || all[1].ItemID != "item-x1" {
		t.Fatalf("映射列表应按更新时间倒序，实际 first=%s second=%s", all[0].ItemID, all[1].ItemID)
	}

	// byOffer 是仅按货源 X 过滤的结果，应只含一条映射。
	byOffer, byOfferErr := store.ResaleSourcing.ListDropshipListings(ctx, 1, offerX.ID, 10)
	if byOfferErr != nil {
		t.Fatalf("ListDropshipListings 按货源过滤失败: %v", byOfferErr)
	}
	if len(byOffer) != 1 || byOffer[0].OfferID != offerX.ID {
		t.Fatalf("按货源 X 过滤应只返回 1 条，实际 len=%d", len(byOffer))
	}

	// isolated 是用户 2 视角的列表，应只看到自己的一条映射。
	isolated, isolatedErr := store.ResaleSourcing.ListDropshipListings(ctx, 2, 0, 10)
	if isolatedErr != nil {
		t.Fatalf("ListDropshipListings 用户 2 失败: %v", isolatedErr)
	}
	if len(isolated) != 1 || isolated[0].UserID != 2 {
		t.Fatalf("用户 2 应只看到自己的 1 条映射，实际 len=%d", len(isolated))
	}

	// limited 是 limit=1 时的截断结果，应只保留最近更新的一条。
	limited, limitedErr := store.ResaleSourcing.ListDropshipListings(ctx, 1, 0, 1)
	if limitedErr != nil {
		t.Fatalf("ListDropshipListings limit=1 失败: %v", limitedErr)
	}
	if len(limited) != 1 || limited[0].ItemID != "item-y1" {
		t.Fatalf("limit=1 应只返回最近更新的 1 条，实际 len=%d", len(limited))
	}

	// empty 是不存在任何映射的用户 3 视角，应返回空列表而非 nil。
	empty, emptyErr := store.ResaleSourcing.ListDropshipListings(ctx, 3, 0, 10)
	if emptyErr != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("无映射用户应返回空列表，实际 len=%d err=%v", len(empty), emptyErr)
	}
}

// TestResaleDropshipCreateTaskDefaultsAndConflict 验证任务创建的默认值填充，以及同订单号跨用户创建时返回 ErrSourcingConflict。
func TestResaleDropshipCreateTaskDefaultsAndConflict(t *testing.T) {
	// store、cleanup 保存隔离 SQLite 测试库与释放回调。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 为本次数据库测试的根上下文。
	ctx := context.Background()

	// defaults 是时间戳与状态全部缺省的待创建任务。
	defaults := ResaleDropshipTask{
		UserID: 1, OrderID: "ord-default", CookieID: "acc-default", ItemID: "item-default",
		SKULabel: "默认规格", SalePriceCents: 1500, CostCents: 600, ShippingCents: 100,
	}
	// created、isCreated、createErr 验证首次创建成功且被标记为新建。
	created, isCreated, createErr := store.ResaleDropship.CreateTaskIdempotent(ctx, defaults)
	if createErr != nil || !isCreated {
		t.Fatalf("首次 CreateTaskIdempotent 失败: created=%v err=%v", isCreated, createErr)
	}
	if created.CreatedAtUnix <= 0 || created.UpdatedAtUnix <= 0 {
		t.Fatalf("缺省时间戳应被填充为正数，实际 created=%d updated=%d", created.CreatedAtUnix, created.UpdatedAtUnix)
	}
	if created.Status != "pending_purchase" {
		t.Fatalf("缺省状态应填充为 pending_purchase，实际 %q", created.Status)
	}

	// explicit 是显式指定时间戳与状态的任务，验证不会被默认值覆盖。
	explicit := ResaleDropshipTask{
		UserID: 1, OrderID: "ord-explicit", CookieID: "acc-default", ItemID: "item-default",
		SKULabel: "默认规格", SalePriceCents: 1500, CostCents: 600, ShippingCents: 100,
		Status: "upstream_ordered", CreatedAtUnix: 1700000000, UpdatedAtUnix: 1700000001,
	}
	// explicitCreated、explicitIsNew、explicitErr 保存显式值任务的创建结果。
	explicitCreated, explicitIsNew, explicitErr := store.ResaleDropship.CreateTaskIdempotent(ctx, explicit)
	if explicitErr != nil || !explicitIsNew {
		t.Fatalf("显式值 CreateTaskIdempotent 失败: created=%v err=%v", explicitIsNew, explicitErr)
	}
	if explicitCreated.Status != "upstream_ordered" || explicitCreated.CreatedAtUnix != 1700000000 || explicitCreated.UpdatedAtUnix != 1700000001 {
		t.Fatalf("显式时间戳与状态不应被覆盖，实际 %+v", explicitCreated)
	}

	// replay 是同用户重复创建的入参，应返回已有任务且 created=false。
	replay := defaults
	replay.SKULabel = "被忽略的改动"
	// replayed、replayIsNew、replayErr 验证幂等回放不覆盖已落库任务。
	replayed, replayIsNew, replayErr := store.ResaleDropship.CreateTaskIdempotent(ctx, replay)
	if replayErr != nil || replayIsNew {
		t.Fatalf("重复创建应返回已有任务: created=%v err=%v", replayIsNew, replayErr)
	}
	if replayed.ID != created.ID || replayed.SKULabel != "默认规格" {
		t.Fatalf("幂等回放不应覆盖原任务快照: %+v", replayed)
	}

	// crossUser 是另一用户尝试用相同订单号创建任务的入参。
	crossUser := defaults
	crossUser.UserID = 2
	// _, _, crossIsNew、crossErr 验证跨用户同订单号创建返回 ErrSourcingConflict。
	_, crossIsNew, crossErr := store.ResaleDropship.CreateTaskIdempotent(ctx, crossUser)
	if !errors.Is(crossErr, ErrSourcingConflict) {
		t.Fatalf("跨用户同订单号应返回 ErrSourcingConflict，实际 %v", crossErr)
	}
	if crossIsNew {
		t.Fatal("跨用户冲突不应标记为新建")
	}
}

// TestResaleDropshipGetTaskWithOrderLookups 验证按主键与按订单号两种查询方式，以及跨用户与不存在时返回 ErrNotFound。
func TestResaleDropshipGetTaskWithOrderLookups(t *testing.T) {
	// store、cleanup 保存隔离 SQLite 测试库与释放回调。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 为本次数据库测试的根上下文。
	ctx := context.Background()

	// userErr 插入任务归属用户以满足 cookies 外键约束。
	if userErr := seedSourcingUser(ctx, store, 1, "owner"); userErr != nil {
		t.Fatalf("插入用户失败: %v", userErr)
	}
	// cookieErr 插入订单归属账号以满足 orders 外键约束。
	if cookieErr := seedSourcingCookie(ctx, store, "acc-lk", 1); cookieErr != nil {
		t.Fatalf("插入账号失败: %v", cookieErr)
	}
	// orderErr 插入一条待发货订单用于联查收件字段。
	if orderErr := seedSourcingOrder(ctx, store, "ord-lk", "item-lk", "acc-lk", "pending_ship", "苏州市"); orderErr != nil {
		t.Fatalf("插入订单失败: %v", orderErr)
	}

	// created 是用户 1 的直发任务，关联上述订单。
	created, isCreated, createErr := store.ResaleDropship.CreateTaskIdempotent(ctx, ResaleDropshipTask{
		UserID: 1, OrderID: "ord-lk", CookieID: "acc-lk", ItemID: "item-lk", SKULabel: "白色",
		SalePriceCents: 1800, CostCents: 700, ShippingCents: 100,
	})
	if createErr != nil || !isCreated {
		t.Fatalf("CreateTaskIdempotent 失败: created=%v err=%v", isCreated, createErr)
	}

	// byID 是按主键查询到的任务及联查订单字段。
	byID, byIDErr := store.ResaleDropship.GetTaskWithOrder(ctx, 1, created.ID, "")
	if byIDErr != nil {
		t.Fatalf("按主键 GetTaskWithOrder 失败: %v", byIDErr)
	}
	if byID.Task.ID != created.ID || byID.OrderStatus != "pending_ship" || byID.ReceiverCity != "苏州市" {
		t.Fatalf("按主键查询联查字段不符合预期: %+v", byID)
	}

	// byOrder 是 taskID=0 时按订单号查询到的任务。
	byOrder, byOrderErr := store.ResaleDropship.GetTaskWithOrder(ctx, 1, 0, " ord-lk ")
	if byOrderErr != nil {
		t.Fatalf("按订单号 GetTaskWithOrder 失败: %v", byOrderErr)
	}
	if byOrder.Task.ID != created.ID {
		t.Fatalf("按订单号应命中同一任务，实际 id=%d", byOrder.Task.ID)
	}

	// _, crossErr 验证其他用户按主键查询返回 ErrNotFound。
	if _, crossErr := store.ResaleDropship.GetTaskWithOrder(ctx, 2, created.ID, ""); !errors.Is(crossErr, ErrNotFound) {
		t.Fatalf("跨用户按主键查询应返回 ErrNotFound，实际 %v", crossErr)
	}

	// _, missingIDErr 验证不存在的主键返回 ErrNotFound。
	if _, missingIDErr := store.ResaleDropship.GetTaskWithOrder(ctx, 1, 99999, ""); !errors.Is(missingIDErr, ErrNotFound) {
		t.Fatalf("不存在主键应返回 ErrNotFound，实际 %v", missingIDErr)
	}

	// _, missingOrderErr 验证不存在的订单号返回 ErrNotFound。
	if _, missingOrderErr := store.ResaleDropship.GetTaskWithOrder(ctx, 1, 0, "ord-none"); !errors.Is(missingOrderErr, ErrNotFound) {
		t.Fatalf("不存在订单号应返回 ErrNotFound，实际 %v", missingOrderErr)
	}
}

// TestResaleDropshipListTasksWithOrderFilters 验证任务列表在无状态过滤、按状态过滤、用户隔离、排序与条数截断下的结果。
func TestResaleDropshipListTasksWithOrderFilters(t *testing.T) {
	// store、cleanup 保存隔离 SQLite 测试库与释放回调。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 为本次数据库测试的根上下文。
	ctx := context.Background()

	// userErr 插入任务归属用户以满足 cookies 外键约束。
	if userErr := seedSourcingUser(ctx, store, 1, "list-owner"); userErr != nil {
		t.Fatalf("插入用户失败: %v", userErr)
	}
	// cookieErr 插入订单归属账号以满足 orders 外键约束。
	if cookieErr := seedSourcingCookie(ctx, store, "acc-ls", 1); cookieErr != nil {
		t.Fatalf("插入账号失败: %v", cookieErr)
	}

	// seeds 列出三条任务入参：用户 1 的待采购、用户 1 的已取消、用户 2 的待采购。
	seeds := []struct {
		// task 是当前待创建的直发任务入参。
		task ResaleDropshipTask
		// status 是创建后将推进到的目标状态。
		status string
		// updatedAt 是推进状态时写入的更新时间，用于验证倒序排列。
		updatedAt int64
	}{
		{task: ResaleDropshipTask{UserID: 1, OrderID: "ord-ls-1", CookieID: "acc-ls", ItemID: "item-ls-1", SalePriceCents: 1000, CostCents: 400, ShippingCents: 100, Status: "pending_purchase", CreatedAtUnix: 1700000000, UpdatedAtUnix: 1700000000}, status: "pending_purchase", updatedAt: 1700000100},
		{task: ResaleDropshipTask{UserID: 1, OrderID: "ord-ls-2", CookieID: "acc-ls", ItemID: "item-ls-2", SalePriceCents: 2000, CostCents: 800, ShippingCents: 100, Status: "pending_purchase", CreatedAtUnix: 1700000000, UpdatedAtUnix: 1700000000}, status: "cancelled", updatedAt: 1700000300},
		{task: ResaleDropshipTask{UserID: 2, OrderID: "ord-ls-3", CookieID: "acc-ls", ItemID: "item-ls-3", SalePriceCents: 3000, CostCents: 1200, ShippingCents: 100, Status: "pending_purchase", CreatedAtUnix: 1700000000, UpdatedAtUnix: 1700000000}, status: "pending_purchase", updatedAt: 1700000200},
	}
	// seed 是当前待创建并推进状态的任务条目。
	for _, seed := range seeds {
		// orderErr 为当前任务补一条关联订单，保证联查字段非空。
		if orderErr := seedSourcingOrder(ctx, store, seed.task.OrderID, seed.task.ItemID, seed.task.CookieID, "pending_ship", "南京市"); orderErr != nil {
			t.Fatalf("插入订单 %s 失败: %v", seed.task.OrderID, orderErr)
		}
		// created、isCreated、createErr 保存当前任务的创建结果。
		created, isCreated, createErr := store.ResaleDropship.CreateTaskIdempotent(ctx, seed.task)
		if createErr != nil || !isCreated {
			t.Fatalf("创建任务 %s 失败: created=%v err=%v", seed.task.OrderID, isCreated, createErr)
		}
		// 若目标状态与初始不同，则通过状态推进写入不同的更新时间以验证排序。
		if seed.status != "pending_purchase" {
			// _, updateErr 保存推进当前任务状态的错误。
			if _, updateErr := store.ResaleDropship.UpdateTaskStatus(ctx, seed.task.UserID, created.ID, "pending_purchase", seed.status, "", "测试推进", seed.updatedAt); updateErr != nil {
				t.Fatalf("推进任务 %s 状态失败: %v", seed.task.OrderID, updateErr)
			}
		}
	}

	// all 是用户 1 不带状态过滤的任务列表，应包含待采购与已取消两条且按更新时间倒序。
	all, allErr := store.ResaleDropship.ListTasksWithOrder(ctx, 1, "", 10)
	if allErr != nil {
		t.Fatalf("ListTasksWithOrder 无过滤失败: %v", allErr)
	}
	if len(all) != 2 {
		t.Fatalf("用户 1 应有 2 条任务，实际 %d", len(all))
	}
	if all[0].Task.OrderID != "ord-ls-2" || all[1].Task.OrderID != "ord-ls-1" {
		t.Fatalf("任务列表应按更新时间倒序，实际 first=%s second=%s", all[0].Task.OrderID, all[1].Task.OrderID)
	}
	if all[0].ReceiverCity != "南京市" || all[0].OrderStatus != "pending_ship" {
		t.Fatalf("任务列表应联查出订单字段: %+v", all[0])
	}

	// pending 是仅按 pending_purchase 过滤的结果，应只含一条。
	pending, pendingErr := store.ResaleDropship.ListTasksWithOrder(ctx, 1, "pending_purchase", 10)
	if pendingErr != nil {
		t.Fatalf("ListTasksWithOrder 待采购过滤失败: %v", pendingErr)
	}
	if len(pending) != 1 || pending[0].Task.OrderID != "ord-ls-1" {
		t.Fatalf("待采购过滤应只返回 1 条，实际 len=%d", len(pending))
	}

	// cancelled 是仅按 cancelled 过滤的结果，应只含一条。
	cancelled, cancelledErr := store.ResaleDropship.ListTasksWithOrder(ctx, 1, " cancelled ", 10)
	if cancelledErr != nil {
		t.Fatalf("ListTasksWithOrder 已取消过滤失败: %v", cancelledErr)
	}
	if len(cancelled) != 1 || cancelled[0].Task.OrderID != "ord-ls-2" {
		t.Fatalf("已取消过滤应只返回 1 条，实际 len=%d", len(cancelled))
	}

	// isolated 是用户 2 视角的列表，应只看到自己的一条任务。
	isolated, isolatedErr := store.ResaleDropship.ListTasksWithOrder(ctx, 2, "", 10)
	if isolatedErr != nil {
		t.Fatalf("ListTasksWithOrder 用户 2 失败: %v", isolatedErr)
	}
	if len(isolated) != 1 || isolated[0].Task.UserID != 2 {
		t.Fatalf("用户 2 应只看到自己的 1 条任务，实际 len=%d", len(isolated))
	}

	// limited 是 limit=1 时的截断结果，应只保留最近更新的一条。
	limited, limitedErr := store.ResaleDropship.ListTasksWithOrder(ctx, 1, "", 1)
	if limitedErr != nil {
		t.Fatalf("ListTasksWithOrder limit=1 失败: %v", limitedErr)
	}
	if len(limited) != 1 || limited[0].Task.OrderID != "ord-ls-2" {
		t.Fatalf("limit=1 应只返回最近更新的 1 条，实际 len=%d", len(limited))
	}

	// empty 是无任务用户 3 的列表，应返回空列表而非 nil。
	empty, emptyErr := store.ResaleDropship.ListTasksWithOrder(ctx, 3, "", 10)
	if emptyErr != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("无任务用户应返回空列表，实际 len=%d err=%v", len(empty), emptyErr)
	}
}

// TestResaleDropshipUpdateTaskStatusAutoTimeAndNotFound 验证状态推进缺省时间自动填充，以及任务不存在或跨用户时返回 ErrNotFound。
func TestResaleDropshipUpdateTaskStatusAutoTimeAndNotFound(t *testing.T) {
	// store、cleanup 保存隔离 SQLite 测试库与释放回调。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 为本次数据库测试的根上下文。
	ctx := context.Background()

	// created 是待推进状态的直发任务。
	created, isCreated, createErr := store.ResaleDropship.CreateTaskIdempotent(ctx, ResaleDropshipTask{
		UserID: 1, OrderID: "ord-ut", CookieID: "acc-ut", ItemID: "item-ut", SKULabel: "黑色",
		SalePriceCents: 2500, CostCents: 1000, ShippingCents: 200, Status: "pending_purchase",
		CreatedAtUnix: 1700000000, UpdatedAtUnix: 1700000000,
	})
	if createErr != nil || !isCreated {
		t.Fatalf("CreateTaskIdempotent 失败: created=%v err=%v", isCreated, createErr)
	}

	// moved 是 updatedAtUnix 传 0 时推进到 upstream_ordered 的任务，更新时间应由仓储自动填充。
	moved, moveErr := store.ResaleDropship.UpdateTaskStatus(ctx, 1, created.ID, "pending_purchase", "upstream_ordered", "UP-2024-001", "", 0)
	if moveErr != nil {
		t.Fatalf("缺省时间戳 UpdateTaskStatus 失败: %v", moveErr)
	}
	if moved.Task.Status != "upstream_ordered" || moved.Task.UpstreamOrderID != "UP-2024-001" {
		t.Fatalf("推进后状态或上游单号不符合预期: %+v", moved.Task)
	}
	if moved.Task.UpdatedAtUnix <= 0 {
		t.Fatalf("缺省更新时间应被自动填充为正数，实际 %d", moved.Task.UpdatedAtUnix)
	}

	// reviewed 是推进到 needs_review 并写入核查原因的任务。
	reviewed, reviewErr := store.ResaleDropship.UpdateTaskStatus(ctx, 1, created.ID, "upstream_ordered", "needs_review", "UP-2024-001", "地址异常需人工核对", 1700000500)
	if reviewErr != nil {
		t.Fatalf("推进 needs_review 失败: %v", reviewErr)
	}
	if reviewed.Task.Status != "needs_review" || reviewed.Task.ReviewReason != "地址异常需人工核对" || reviewed.Task.UpdatedAtUnix != 1700000500 {
		t.Fatalf("推进 needs_review 后字段不符合预期: %+v", reviewed.Task)
	}

	// _, conflictErr 验证预期状态与当前不一致时返回 ErrSourcingConflict。
	if _, conflictErr := store.ResaleDropship.UpdateTaskStatus(ctx, 1, created.ID, "pending_purchase", "cancelled", "", "", 1700000600); !errors.Is(conflictErr, ErrSourcingConflict) {
		t.Fatalf("过期预期状态应返回 ErrSourcingConflict，实际 %v", conflictErr)
	}

	// _, missingErr 验证任务主键不存在时返回 ErrNotFound。
	if _, missingErr := store.ResaleDropship.UpdateTaskStatus(ctx, 1, 99999, "pending_purchase", "cancelled", "", "", 1700000600); !errors.Is(missingErr, ErrNotFound) {
		t.Fatalf("不存在任务应返回 ErrNotFound，实际 %v", missingErr)
	}

	// _, crossErr 验证其他用户推进该任务时返回 ErrNotFound，不泄露任务存在性。
	if _, crossErr := store.ResaleDropship.UpdateTaskStatus(ctx, 2, created.ID, "needs_review", "cancelled", "", "", 1700000600); !errors.Is(crossErr, ErrNotFound) {
		t.Fatalf("跨用户推进应返回 ErrNotFound，实际 %v", crossErr)
	}
}

// TestResaleDropshipListPendingShipOrdersExclusions 验证待入队候选会排除非待发货订单、停用映射、他人映射与已有任务订单，并受条数上限截断。
func TestResaleDropshipListPendingShipOrdersExclusions(t *testing.T) {
	// store、cleanup 保存隔离 SQLite 测试库与释放回调。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 为本次数据库测试的根上下文。
	ctx := context.Background()

	// user1Err 插入映射归属用户 1。
	if user1Err := seedSourcingUser(ctx, store, 1, "ps-owner"); user1Err != nil {
		t.Fatalf("插入用户 1 失败: %v", user1Err)
	}
	// user2Err 插入映射归属用户 2，用于验证映射级别的用户隔离。
	if user2Err := seedSourcingUser(ctx, store, 2, "ps-other"); user2Err != nil {
		t.Fatalf("插入用户 2 失败: %v", user2Err)
	}
	// cookieErr 插入订单归属账号，账号归属用户 1。
	if cookieErr := seedSourcingCookie(ctx, store, "acc-ps", 1); cookieErr != nil {
		t.Fatalf("插入账号失败: %v", cookieErr)
	}

	// offer 是所有直发映射共用的货源。
	offer, offerErr := store.ResaleSourcing.CreateOffer(ctx, ResaleSourceOffer{
		UserID: 1, Platform: "1688", SourceItemID: "ps-1", Title: "候选货源", SourceURL: "https://detail.1688.com/offer/20.html",
	})
	if offerErr != nil {
		t.Fatalf("CreateOffer 失败: %v", offerErr)
	}

	// mappings 列出待写入的直发映射：用户 1 启用、用户 1 停用、用户 2 启用。
	mappings := []struct {
		// fixture 是当前待写入的直发映射入参。
		fixture ResaleDropshipListing
		// itemID 是该映射绑定的闲鱼商品标识。
		itemID string
	}{
		{fixture: newResaleListingFixture(1, offer.ID, "acc-ps", "item-on", 1000, 300, 100, true), itemID: "item-on"},
		{fixture: newResaleListingFixture(1, offer.ID, "acc-ps", "item-off", 1000, 300, 100, false), itemID: "item-off"},
		{fixture: newResaleListingFixture(2, offer.ID, "acc-ps", "item-other", 1000, 300, 100, true), itemID: "item-other"},
	}
	// mapping 是当前待写入的映射条目。
	for _, mapping := range mappings {
		// _, bindErr 保存当前映射的绑定错误。
		if _, bindErr := store.ResaleSourcing.UpsertDropshipListing(ctx, mapping.fixture); bindErr != nil {
			t.Fatalf("绑定映射 %s 失败: %v", mapping.itemID, bindErr)
		}
	}

	// orders 列出待插入的订单：三条候选、一条非待发货、一条已有任务。
	orders := []struct {
		// orderID 是虚构订单号。
		orderID string
		// itemID 是订单对应的闲鱼商品标识。
		itemID string
		// status 是订单状态。
		status string
	}{
		{orderID: "ord-ps-a", itemID: "item-on", status: "pending_ship"},
		{orderID: "ord-ps-b", itemID: "item-on", status: "pending_ship"},
		{orderID: "ord-ps-c", itemID: "item-on", status: "pending_ship"},
		{orderID: "ord-ps-shipped", itemID: "item-on", status: "shipped"},
		{orderID: "ord-ps-done", itemID: "item-on", status: "completed"},
		{orderID: "ord-ps-off", itemID: "item-off", status: "pending_ship"},
		{orderID: "ord-ps-other", itemID: "item-other", status: "pending_ship"},
	}
	// order 是当前待插入的订单条目。
	for _, order := range orders {
		// orderErr 保存当前订单的插入错误。
		if orderErr := seedSourcingOrder(ctx, store, order.orderID, order.itemID, "acc-ps", order.status, "杭州市"); orderErr != nil {
			t.Fatalf("插入订单 %s 失败: %v", order.orderID, orderErr)
		}
	}

	// 先为 ord-ps-a 建立任务，验证已入队订单不再出现在候选中。
	// taskCreated、taskIsNew、taskErr 保存已有任务的创建结果。
	taskCreated, taskIsNew, taskErr := store.ResaleDropship.CreateTaskIdempotent(ctx, ResaleDropshipTask{
		UserID: 1, OrderID: "ord-ps-a", CookieID: "acc-ps", ItemID: "item-on", SKULabel: "默认规格",
		SalePriceCents: 1000, CostCents: 300, ShippingCents: 100, Status: "pending_purchase",
		CreatedAtUnix: 1700000000, UpdatedAtUnix: 1700000000,
	})
	if taskErr != nil || !taskIsNew {
		t.Fatalf("为 ord-ps-a 创建任务失败: created=%v err=%v", taskIsNew, taskErr)
	}
	_ = taskCreated

	// candidates 是用户 1 的待入队候选，应只含 ord-ps-b 与 ord-ps-c 两条。
	candidates, candErr := store.ResaleDropship.ListPendingShipOrdersForUser(ctx, 1, 20)
	if candErr != nil {
		t.Fatalf("ListPendingShipOrdersForUser 失败: %v", candErr)
	}
	if len(candidates) != 2 {
		t.Fatalf("用户 1 应只有 2 条候选，实际 %d: %+v", len(candidates), candidates)
	}
	// candidates 按 order_id 升序排列，预估毛利为售价减进价减运费。
	if candidates[0].OrderID != "ord-ps-b" || candidates[1].OrderID != "ord-ps-c" {
		t.Fatalf("候选应按订单号升序，实际 first=%s second=%s", candidates[0].OrderID, candidates[1].OrderID)
	}
	if candidates[0].EstimatedProfitCents != 600 || candidates[0].Status != "pending_purchase" || candidates[0].ListingID <= 0 {
		t.Fatalf("候选快照字段不符合预期: %+v", candidates[0])
	}

	// otherCandidates 是用户 2 的候选，应只命中其名下映射对应的 ord-ps-other。
	otherCandidates, otherErr := store.ResaleDropship.ListPendingShipOrdersForUser(ctx, 2, 20)
	if otherErr != nil {
		t.Fatalf("用户 2 ListPendingShipOrdersForUser 失败: %v", otherErr)
	}
	if len(otherCandidates) != 1 || otherCandidates[0].OrderID != "ord-ps-other" {
		t.Fatalf("用户 2 应只看到自己映射对应的 1 条候选，实际 len=%d", len(otherCandidates))
	}

	// limited 是 limit=1 时的截断结果，应只保留订单号最小的一条。
	limited, limitedErr := store.ResaleDropship.ListPendingShipOrdersForUser(ctx, 1, 1)
	if limitedErr != nil {
		t.Fatalf("limit=1 ListPendingShipOrdersForUser 失败: %v", limitedErr)
	}
	if len(limited) != 1 || limited[0].OrderID != "ord-ps-b" {
		t.Fatalf("limit=1 应只保留订单号最小的 1 条，实际 len=%d", len(limited))
	}

	// noMappingUser 是没有任何映射的用户 3 视角，应返回空列表而非 nil。
	noMappingUser, noMappingErr := store.ResaleDropship.ListPendingShipOrdersForUser(ctx, 3, 20)
	if noMappingErr != nil || noMappingUser == nil || len(noMappingUser) != 0 {
		t.Fatalf("无映射用户应返回空列表，实际 len=%d err=%v", len(noMappingUser), noMappingErr)
	}
}

// TestResaleSourcingClosedDBReturnsErrors 验证货源仓储在数据库连接关闭后所有读写入口均返回非 nil 错误而非静默成功。
func TestResaleSourcingClosedDBReturnsErrors(t *testing.T) {
	// store、cleanup 保存隔离 SQLite 测试库与释放回调；本测试会主动关闭连接。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 为本次数据库测试的根上下文。
	ctx := context.Background()
	// closeErr 关闭连接池以模拟数据库不可用；重复关闭在 cleanup 中是安全操作。
	if closeErr := store.DB.Close(); closeErr != nil {
		t.Fatalf("关闭测试库失败: %v", closeErr)
	}

	// checks 列出每个应返回错误的调用名称与执行闭包。
	checks := []struct {
		// name 是当前被测方法的可读名称。
		name string
		// call 执行被测方法并返回其错误。
		call func() error
	}{
		{name: "CreateOffer", call: func() error {
			// _, err 保存新建货源的错误。
			_, err := store.ResaleSourcing.CreateOffer(ctx, ResaleSourceOffer{UserID: 1, Platform: "1688", SourceItemID: "closed", Title: "关闭库", SourceURL: "https://detail.1688.com/offer/0.html"})
			return err
		}},
		{name: "GetOffer", call: func() error {
			// _, err 保存读取货源的错误。
			_, err := store.ResaleSourcing.GetOffer(ctx, 1, 1)
			return err
		}},
		{name: "ListOffers", call: func() error {
			// _, err 保存列出货源的错误。
			_, err := store.ResaleSourcing.ListOffers(ctx, 1, "", "", 10)
			return err
		}},
		{name: "UpdateOffer", call: func() error {
			// _, err 保存更新货源的错误。
			_, err := store.ResaleSourcing.UpdateOffer(ctx, ResaleSourceOffer{ID: 1, UserID: 1, Title: "关闭库", SourceURL: "https://detail.1688.com/offer/0.html"})
			return err
		}},
		{name: "UpsertDropshipListing", call: func() error {
			// _, err 保存绑定直发映射的错误。
			_, err := store.ResaleSourcing.UpsertDropshipListing(ctx, newResaleListingFixture(1, 1, "acc-closed", "item-closed", 1000, 300, 100, true))
			return err
		}},
		{name: "GetEnabledDropshipListing", call: func() error {
			// _, err 保存读取启用映射的错误。
			_, err := store.ResaleSourcing.GetEnabledDropshipListing(ctx, "acc-closed", "item-closed")
			return err
		}},
		{name: "ListDropshipListings", call: func() error {
			// _, err 保存列出直发映射的错误。
			_, err := store.ResaleSourcing.ListDropshipListings(ctx, 1, 0, 10)
			return err
		}},
	}
	// check 是当前待执行的关闭库错误校验项。
	for _, check := range checks {
		// err 是当前被测方法返回的错误。
		if err := check.call(); err == nil {
			t.Errorf("%s 在数据库关闭后应返回错误，实际 nil", check.name)
		}
	}
}

// TestResaleDropshipClosedDBReturnsErrors 验证直发任务仓储在数据库连接关闭后所有读写入口均返回非 nil 错误而非静默成功。
func TestResaleDropshipClosedDBReturnsErrors(t *testing.T) {
	// store、cleanup 保存隔离 SQLite 测试库与释放回调；本测试会主动关闭连接。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 为本次数据库测试的根上下文。
	ctx := context.Background()
	// closeErr 关闭连接池以模拟数据库不可用；重复关闭在 cleanup 中是安全操作。
	if closeErr := store.DB.Close(); closeErr != nil {
		t.Fatalf("关闭测试库失败: %v", closeErr)
	}

	// checks 列出每个应返回错误的调用名称与执行闭包。
	checks := []struct {
		// name 是当前被测方法的可读名称。
		name string
		// call 执行被测方法并返回其错误。
		call func() error
	}{
		{name: "HasEnabledDropshipListing", call: func() error {
			// _, err 保存门禁查询的错误。
			_, err := store.ResaleDropship.HasEnabledDropshipListing(ctx, "acc-closed", "item-closed")
			return err
		}},
		{name: "CreateTaskIdempotent", call: func() error {
			// _, _, err 保存幂等创建任务的错误。
			_, _, err := store.ResaleDropship.CreateTaskIdempotent(ctx, ResaleDropshipTask{UserID: 1, OrderID: "ord-closed", CookieID: "acc-closed", ItemID: "item-closed"})
			return err
		}},
		{name: "GetTaskWithOrder", call: func() error {
			// _, err 保存按主键读取任务的错误。
			_, err := store.ResaleDropship.GetTaskWithOrder(ctx, 1, 1, "")
			return err
		}},
		{name: "GetTaskWithOrderByOrderID", call: func() error {
			// _, err 保存按订单号读取任务的错误。
			_, err := store.ResaleDropship.GetTaskWithOrder(ctx, 1, 0, "ord-closed")
			return err
		}},
		{name: "ListTasksWithOrder", call: func() error {
			// _, err 保存列出任务的错误。
			_, err := store.ResaleDropship.ListTasksWithOrder(ctx, 1, "", 10)
			return err
		}},
		{name: "ListTasksWithOrderStatus", call: func() error {
			// _, err 保存按状态列出任务的错误。
			_, err := store.ResaleDropship.ListTasksWithOrder(ctx, 1, "pending_purchase", 10)
			return err
		}},
		{name: "UpdateTaskStatus", call: func() error {
			// _, err 保存推进任务状态的错误。
			_, err := store.ResaleDropship.UpdateTaskStatus(ctx, 1, 1, "pending_purchase", "cancelled", "", "", 0)
			return err
		}},
		{name: "ListPendingShipOrdersForUser", call: func() error {
			// _, err 保存查询待入队候选的错误。
			_, err := store.ResaleDropship.ListPendingShipOrdersForUser(ctx, 1, 10)
			return err
		}},
	}
	// check 是当前待执行的关闭库错误校验项。
	for _, check := range checks {
		// err 是当前被测方法返回的错误。
		if err := check.call(); err == nil {
			t.Errorf("%s 在数据库关闭后应返回错误，实际 nil", check.name)
		}
	}
}

// TestResaleSourcingScanErrorPaths 验证货源仓储在遇到类型不匹配的脏数据时返回扫描错误，而非静默返回错误结果。
// SQLite 不强制列类型，因此可用原生 SQL 向整型列写入文本来确定性触发驱动层的类型转换失败。
func TestResaleSourcingScanErrorPaths(t *testing.T) {
	// store、cleanup 保存隔离 SQLite 测试库与释放回调。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 为本次数据库测试的根上下文。
	ctx := context.Background()

	// dirtyErr 向货源表的整型列写入文本脏数据，模拟外部写入或迁移残留导致的类型不一致。
	_, dirtyErr := store.DB.ExecContext(ctx,
		`INSERT INTO resale_source_offers
		 (user_id, platform, source_item_id, title, source_url, cost_cents, sku_json, image_ids_json, risk_flags_json)
		 VALUES (1, '1688', 'dirty-1', '脏数据货源', 'https://detail.1688.com/offer/40.html', 'not-a-number', '[]', '[]', '[]')`)
	if dirtyErr != nil {
		t.Fatalf("写入脏数据货源失败: %v", dirtyErr)
	}

	// _, listErr 验证列出货源时整型列无法扫描会返回错误。
	if _, listErr := store.ResaleSourcing.ListOffers(ctx, 1, "", "", 10); listErr == nil {
		t.Fatal("ListOffers 遇到类型不匹配的脏数据应返回扫描错误，实际 nil")
	}
	// _, getErr 验证按主键读取货源时同样返回扫描错误。
	if _, getErr := store.ResaleSourcing.GetOffer(ctx, 1, 1); getErr == nil {
		t.Fatal("GetOffer 遇到类型不匹配的脏数据应返回扫描错误，实际 nil")
	}
}

// TestResaleSourcingDropshipListingScanErrorPaths 验证直发映射的读取与绑定在遇到类型不匹配的脏数据时返回扫描错误。
// SQLite 不强制列类型，因此可用原生 SQL 向启用标记列写入文本来确定性触发驱动层的类型转换失败。
func TestResaleSourcingDropshipListingScanErrorPaths(t *testing.T) {
	// store、cleanup 保存隔离 SQLite 测试库与释放回调。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 为本次数据库测试的根上下文。
	ctx := context.Background()

	// dirtyErr 向直发映射表的启用标记列写入文本脏数据。
	_, dirtyErr := store.DB.ExecContext(ctx,
		`INSERT INTO resale_dropship_listings
		 (user_id, offer_id, cookie_id, item_id, sku_label, enabled, created_at_unix, updated_at_unix)
		 VALUES (1, 1, 'acc-dirty', 'item-dirty', '脏数据规格', 'not-a-bool', 1700000000, 1700000000)`)
	if dirtyErr != nil {
		t.Fatalf("写入脏数据映射失败: %v", dirtyErr)
	}

	// _, listErr 验证列出直发映射时启用标记无法扫描会返回错误。
	if _, listErr := store.ResaleSourcing.ListDropshipListings(ctx, 1, 0, 10); listErr == nil {
		t.Fatal("ListDropshipListings 遇到类型不匹配的脏数据应返回扫描错误，实际 nil")
	}
	// _, getErr 验证按账号与商品读取启用映射时同样返回扫描错误。
	if _, getErr := store.ResaleSourcing.GetEnabledDropshipListing(ctx, "acc-dirty", "item-dirty"); getErr == nil {
		t.Fatal("GetEnabledDropshipListing 遇到类型不匹配的脏数据应返回扫描错误，实际 nil")
	}
	// _, upsertErr 验证绑定映射前预检既有记录时，扫描失败会中止绑定并返回错误。
	if _, upsertErr := store.ResaleSourcing.UpsertDropshipListing(ctx, newResaleListingFixture(1, 1, "acc-dirty", "item-dirty", 1000, 300, 100, true)); upsertErr == nil {
		t.Fatal("UpsertDropshipListing 预检脏数据应返回扫描错误，实际 nil")
	}
}

// TestResaleDropshipScanErrorPaths 验证直发任务仓储在遇到类型不匹配的脏数据时返回扫描错误。
// SQLite 不强制列类型，因此可用原生 SQL 向金额快照列写入文本来确定性触发驱动层的类型转换失败。
func TestResaleDropshipScanErrorPaths(t *testing.T) {
	// store、cleanup 保存隔离 SQLite 测试库与释放回调。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 为本次数据库测试的根上下文。
	ctx := context.Background()

	// userErr 插入任务归属用户以满足 cookies 外键约束。
	if userErr := seedSourcingUser(ctx, store, 1, "dirty-owner"); userErr != nil {
		t.Fatalf("插入用户失败: %v", userErr)
	}
	// cookieErr 插入订单归属账号以满足 orders 外键约束。
	if cookieErr := seedSourcingCookie(ctx, store, "acc-dirty-task", 1); cookieErr != nil {
		t.Fatalf("插入账号失败: %v", cookieErr)
	}
	// offer 是直发映射关联的货源。
	offer, offerErr := store.ResaleSourcing.CreateOffer(ctx, ResaleSourceOffer{
		UserID: 1, Platform: "1688", SourceItemID: "dirty-task-1", Title: "脏数据任务货源", SourceURL: "https://detail.1688.com/offer/41.html",
	})
	if offerErr != nil {
		t.Fatalf("CreateOffer 失败: %v", offerErr)
	}
	// _, bindErr 绑定一条启用的直发映射，供候选查询联表命中。
	if _, bindErr := store.ResaleSourcing.UpsertDropshipListing(ctx, newResaleListingFixture(1, offer.ID, "acc-dirty-task", "item-dirty-task", 1000, 300, 100, true)); bindErr != nil {
		t.Fatalf("UpsertDropshipListing 失败: %v", bindErr)
	}
	// orderErr 插入一条待发货订单，使候选查询能联表到映射。
	if orderErr := seedSourcingOrder(ctx, store, "ord-dirty", "item-dirty-task", "acc-dirty-task", "pending_ship", "无锡市"); orderErr != nil {
		t.Fatalf("插入订单失败: %v", orderErr)
	}

	// taskErr 向任务表的金额快照列写入文本脏数据，模拟历史数据或外部写入导致的类型不一致。
	_, taskErr := store.DB.ExecContext(ctx,
		`INSERT INTO resale_dropship_tasks
		 (user_id, order_id, cookie_id, item_id, sku_label, sale_price_cents, status, created_at_unix, updated_at_unix)
		 VALUES (1, 'ord-dirty-task', 'acc-dirty-task', 'item-dirty-task', '脏数据规格', 'not-a-number', 'pending_purchase', 1700000000, 1700000000)`)
	if taskErr != nil {
		t.Fatalf("写入脏数据任务失败: %v", taskErr)
	}

	// _, listErr 验证列出任务时金额列无法扫描会返回错误。
	if _, listErr := store.ResaleDropship.ListTasksWithOrder(ctx, 1, "", 10); listErr == nil {
		t.Fatal("ListTasksWithOrder 遇到类型不匹配的脏数据应返回扫描错误，实际 nil")
	}
	// _, getErr 验证按主键读取任务时同样返回扫描错误。
	if _, getErr := store.ResaleDropship.GetTaskWithOrder(ctx, 1, 1, ""); getErr == nil {
		t.Fatal("GetTaskWithOrder 遇到类型不匹配的脏数据应返回扫描错误，实际 nil")
	}
	// _, _, createErr 验证幂等创建任务前预检既有记录时，扫描失败会中止创建并返回错误。
	if _, _, createErr := store.ResaleDropship.CreateTaskIdempotent(ctx, ResaleDropshipTask{
		UserID: 1, OrderID: "ord-dirty-task", CookieID: "acc-dirty-task", ItemID: "item-dirty-task",
	}); createErr == nil {
		t.Fatal("CreateTaskIdempotent 预检脏数据应返回扫描错误，实际 nil")
	}

	// listingErr 把映射表的售价列改为文本，验证候选查询联表扫描失败时返回错误。
	_, listingErr := store.DB.ExecContext(ctx,
		`UPDATE resale_dropship_listings SET sale_price_cents='not-a-number' WHERE cookie_id='acc-dirty-task' AND item_id='item-dirty-task'`)
	if listingErr != nil {
		t.Fatalf("改写映射脏数据失败: %v", listingErr)
	}
	// _, pendingErr 验证待入队候选联表扫描金额失败时返回错误。
	if _, pendingErr := store.ResaleDropship.ListPendingShipOrdersForUser(ctx, 1, 10); pendingErr == nil {
		t.Fatal("ListPendingShipOrdersForUser 遇到类型不匹配的脏数据应返回扫描错误，实际 nil")
	}
}

// TestResaleDropshipCreateTaskInsertConflictReplay 验证任务插入撞唯一键时回查已有任务的冲突处理分支。
// 真实的冲突来自并发写入，难以稳定复现；这里用插入前触发器中止并复现唯一键冲突错误文本，
// 以确定性驱动“预检未命中但插入失败”的同一代码路径。
func TestResaleDropshipCreateTaskInsertConflictReplay(t *testing.T) {
	// store、cleanup 保存隔离 SQLite 测试库与释放回调。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 为本次数据库测试的根上下文。
	ctx := context.Background()

	// triggerErr 创建插入前触发器，对新订单号中止插入并返回与 SQLite 唯一键冲突一致的错误文本。
	_, triggerErr := store.DB.ExecContext(ctx,
		`CREATE TRIGGER trg_dropship_task_conflict BEFORE INSERT ON resale_dropship_tasks
		 WHEN NEW.order_id='ord-trigger'
		 BEGIN SELECT RAISE(ABORT, 'UNIQUE constraint failed: resale_dropship_tasks.order_id'); END`)
	if triggerErr != nil {
		t.Fatalf("创建冲突触发器失败: %v", triggerErr)
	}

	// _, isCreated、conflictErr 验证插入被中止时返回原始插入错误，且不会被误判为新建成功。
	_, isCreated, conflictErr := store.ResaleDropship.CreateTaskIdempotent(ctx, ResaleDropshipTask{
		UserID: 1, OrderID: "ord-trigger", CookieID: "acc-trigger", ItemID: "item-trigger",
	})
	if conflictErr == nil {
		t.Fatal("触发器中止插入时 CreateTaskIdempotent 应返回错误，实际 nil")
	}
	if isCreated {
		t.Fatal("插入失败不应标记为新建")
	}
	if !isUniqueViolation(conflictErr) {
		t.Fatalf("预期返回可被识别为唯一键冲突的错误，实际 %v", conflictErr)
	}
}
