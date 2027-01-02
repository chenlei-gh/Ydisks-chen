package adapter

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	sourcingapp "xianyu-go/internal/application/sourcing"
	"xianyu-go/internal/db"
)

// newResaleSourcingRepoFixture 打开隔离的临时 SQLite 库并装配适配器仓储。
func newResaleSourcingRepoFixture(t *testing.T, logger *slog.Logger) (*ResaleSourcingRepository, *db.Store, *slog.Logger) {
	t.Helper()
	// ctx 用于打开测试数据库。
	ctx := context.Background()
	// sqlDB、dialect、openErr 保存临时数据库连接、方言与打开错误。
	sqlDB, dialect, openErr := db.Open(ctx, filepath.Join(t.TempDir(), "sourcing-adapter.db"))
	if openErr != nil {
		t.Fatalf("打开临时 SQLite 失败: %v", openErr)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	// store 是完成迁移后的仓储聚合入口。
	store := db.NewStore(sqlDB, dialect)
	// deps、depsErr 保存转卖依赖工厂与构造错误。
	deps, depsErr := NewResaleDependencies(store)
	if depsErr != nil {
		t.Fatalf("NewResaleDependencies 失败: %v", depsErr)
	}
	// logBuf 保存审计日志输出，便于断言脱敏边界。
	logBuf := &bytes.Buffer{}
	// effectiveLogger 优先使用调用方传入的 logger，否则写入内存缓冲。
	effectiveLogger := logger
	if effectiveLogger == nil {
		effectiveLogger = slog.New(slog.NewTextHandler(logBuf, nil))
	}
	return deps.NewResaleSourcingRepository(effectiveLogger), store, effectiveLogger
}

// seedResaleSourcingAdapterFixtures 写入用户、测试账号和两笔待发货订单夹具。
func seedResaleSourcingAdapterFixtures(t *testing.T, store *db.Store) {
	t.Helper()
	// ctx 用于写入基础夹具。
	ctx := context.Background()
	// userErr 写入用户 101 满足外键约束。
	if _, userErr := store.DB.ExecContext(ctx,
		`INSERT INTO users (id, username, email, password_hash) VALUES (101, 'seller-a', 'seller-a@example.test', 'hash')`); userErr != nil {
		t.Fatalf("插入用户失败: %v", userErr)
	}
	// userTwoErr 写入第二个用户用于跨用户冲突与隔离验证。
	if _, userTwoErr := store.DB.ExecContext(ctx,
		`INSERT INTO users (id, username, email, password_hash) VALUES (102, 'seller-b', 'seller-b@example.test', 'hash')`); userTwoErr != nil {
		t.Fatalf("插入第二用户失败: %v", userTwoErr)
	}
	// cookieErr 写入用户 101 名下的测试账号。
	if _, cookieErr := store.DB.ExecContext(ctx,
		`INSERT INTO cookies (id, value, user_id) VALUES ('acc-src-1', 'placeholder-value', 101)`); cookieErr != nil {
		t.Fatalf("插入账号失败: %v", cookieErr)
	}
	// orderOneErr 写入第一笔已付款待发货订单。
	if _, orderOneErr := store.DB.ExecContext(ctx,
		`INSERT INTO orders (order_id, item_id, cookie_id, order_status, receiver_name, receiver_phone, receiver_address, receiver_city)
		 VALUES ('ord-src-1', 'item-src-1', 'acc-src-1', 'pending_ship', '测试收件人甲', '13900000001', '测试街道1号', '测试市')`); orderOneErr != nil {
		t.Fatalf("插入订单一失败: %v", orderOneErr)
	}
	// orderTwoErr 写入第二笔已付款待发货订单。
	if _, orderTwoErr := store.DB.ExecContext(ctx,
		`INSERT INTO orders (order_id, item_id, cookie_id, order_status, receiver_name, receiver_phone, receiver_address, receiver_city)
		 VALUES ('ord-src-2', 'item-src-2', 'acc-src-1', 'pending_ship', '测试收件人乙', '13900000002', '测试街道2号', '测试市')`); orderTwoErr != nil {
		t.Fatalf("插入订单二失败: %v", orderTwoErr)
	}
}

// sampleAdapterOffer 构造字段完整的应用层货源输入夹具。
func sampleAdapterOffer(userID int64, sourceItemID string) sourcingapp.Offer {
	return sourcingapp.Offer{
		UserID: userID, Platform: sourcingapp.Platform1688, SourceItemID: sourceItemID,
		Title: "虚拟测试收纳盒货源", SourceURL: "https://detail.1688.com/offer/" + sourceItemID + ".html",
		CostCents: 1200, ShippingCents: 400, MOQ: 2, SKUs: []string{"白色", "灰色"},
		ImageIDs: []string{"img-src-1"}, ImportMode: sourcingapp.ImportModeManual, RiskFlags: []string{"brand_review"},
		Status: sourcingapp.OfferStatusActive, Notes: "适配器测试夹具",
	}
}

// TestResaleSourcingRepositoryConstructionAndErrorMapping 验证构造守卫与哨兵错误映射。
func TestResaleSourcingRepositoryConstructionAndErrorMapping(t *testing.T) {
	// nilDeps 是空指针接收者。
	var nilDeps *ResaleDependencies
	if nilDeps.NewResaleSourcingRepository(nil) != nil {
		t.Fatal("nil ResaleDependencies 必须返回 nil 仓储")
	}
	// depsNilStore 的 store 字段为 nil。
	depsNilStore := &ResaleDependencies{}
	if depsNilStore.NewResaleSourcingRepository(nil) != nil {
		t.Fatal("nil store 必须返回 nil 仓储")
	}
	// repo、store、_ 是真实装配的适配器与底层 Store。
	repo, store, _ := newResaleSourcingRepoFixture(t, slog.Default())
	// nilLoggerDeps 用于验证 nil logger 回退到 slog.Default()。
	nilLoggerDeps := &ResaleDependencies{store: store}
	// repoDefaultLogger 是未传 logger 时构造的仓储。
	repoDefaultLogger := nilLoggerDeps.NewResaleSourcingRepository(nil)
	if repoDefaultLogger == nil || repoDefaultLogger.logger == nil || repo.logger == nil {
		t.Fatal("有效 store 下仓储与 logger 均不应为 nil")
	}
	// incompleteStore 缺少 ResaleSourcing 仓储（新建实例避免复制内嵌互斥锁）。
	incompleteStore := db.NewStore(store.DB, store.Dialect)
	incompleteStore.ResaleSourcing = nil
	if (&ResaleDependencies{store: incompleteStore}).NewResaleSourcingRepository(nil) != nil {
		t.Fatal("缺少 ResaleSourcing 时必须返回 nil")
	}
	// incompleteDropshipStore 缺少 ResaleDropship 仓储。
	incompleteDropshipStore := db.NewStore(store.DB, store.Dialect)
	incompleteDropshipStore.ResaleDropship = nil
	if (&ResaleDependencies{store: incompleteDropshipStore}).NewResaleSourcingRepository(nil) != nil {
		t.Fatal("缺少 ResaleDropship 时必须返回 nil")
	}

	if !errors.Is(mapSourcingDBError(db.ErrNotFound), sourcingapp.ErrNotFound) {
		t.Fatal("db.ErrNotFound 应映射为应用层 ErrNotFound")
	}
	if !errors.Is(mapSourcingDBError(db.ErrSourcingConflict), sourcingapp.ErrConflict) {
		t.Fatal("db.ErrSourcingConflict 应映射为应用层 ErrConflict")
	}
	// rawErr 是非哨兵错误，必须原样透传。
	rawErr := context.Canceled
	if !errors.Is(mapSourcingDBError(rawErr), context.Canceled) {
		t.Fatal("非哨兵错误应原样透传")
	}
	// 转换函数对坏 JSON 与完整联查字段的处理。
	converted := toAppOffer(db.ResaleSourceOffer{
		ID: 9, UserID: 101, Platform: "1688", SourceItemID: "s-9", SKUJSON: "not-json", ImageIDsJSON: "", RiskFlagsJSON: `["a",""]`,
	})
	if converted.ID != 9 || converted.SKUs == nil || converted.ImageIDs == nil || len(converted.RiskFlags) != 1 {
		t.Fatalf("toAppOffer 异常 JSON 回退不符合预期: %+v", converted)
	}
	// dbOffer 验证应用层模型转回数据库模型时切片被编码为非空 JSON 数组。
	dbOffer := toDBOffer(sourcingapp.Offer{SKUs: []string{"红"}, ImageIDs: nil, RiskFlags: nil})
	if dbOffer.SKUJSON != `["红"]` || dbOffer.ImageIDsJSON != "[]" || dbOffer.RiskFlagsJSON != "[]" {
		t.Fatalf("toDBOffer JSON 编码不符合预期: %+v", dbOffer)
	}
	// taskPair 验证任务联查视图转换保留收件字段供内部详情使用。
	taskPair := toAppTaskWithOrder(db.ResaleDropshipTaskWithOrder{
		Task: db.ResaleDropshipTask{ID: 5, OrderID: "o-5"}, OrderStatus: "pending_ship",
		ReceiverName: "测试姓名", ReceiverPhone: "13900000009", ReceiverAddr: "测试地址", ReceiverCity: "测试城",
		TrackingNo: "SF0001", Carrier: "SF",
	})
	if taskPair.Task.ID != 5 || taskPair.ReceiverPhone != "13900000009" || taskPair.Carrier != "SF" {
		t.Fatalf("toAppTaskWithOrder 字段丢失: %+v", taskPair)
	}
}

// TestResaleSourcingRepositoryOfferAndListingFlow 验证货源与直发映射桥接的成功与冲突/未找到路径。
func TestResaleSourcingRepositoryOfferAndListingFlow(t *testing.T) {
	// repo、store、_ 保存真实仓储与底层 Store。
	repo, store, _ := newResaleSourcingRepoFixture(t, slog.Default())
	seedResaleSourcingAdapterFixtures(t, store)
	// ctx 为业务调用上下文。
	ctx := context.Background()
	// canceledCtx 用于触发底层数据库非哨兵错误分支。
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()

	// input 是待创建的货源模型。
	input := sampleAdapterOffer(101, "1688-item-1")
	// created、err 保存首次创建结果。
	created, err := repo.CreateOffer(ctx, input)
	if err != nil || created.ID <= 0 || len(created.SKUs) != 2 || created.SKUs[0] != "白色" {
		t.Fatalf("CreateOffer 失败: %+v err=%v", created, err)
	}
	// _, dupErr 验证重复上游商品映射为 ErrConflict。
	if _, dupErr := repo.CreateOffer(ctx, input); !errors.Is(dupErr, sourcingapp.ErrConflict) {
		t.Fatalf("重复货源应返回 ErrConflict，实际 %v", dupErr)
	}
	// _, createCanceledErr 验证非哨兵底层错误透传。
	if _, createCanceledErr := repo.CreateOffer(canceledCtx, sampleAdapterOffer(101, "1688-item-canceled")); !errors.Is(createCanceledErr, context.Canceled) {
		t.Fatalf("CreateOffer 取消上下文应透传 context.Canceled，实际 %v", createCanceledErr)
	}

	// got、getErr 验证按用户查询命中。
	got, getErr := repo.GetOffer(ctx, 101, created.ID)
	if getErr != nil || got.SourceItemID != "1688-item-1" {
		t.Fatalf("GetOffer 失败: %+v err=%v", got, getErr)
	}
	// _, crossGetErr 验证跨用户读取映射为 ErrNotFound。
	if _, crossGetErr := repo.GetOffer(ctx, 102, created.ID); !errors.Is(crossGetErr, sourcingapp.ErrNotFound) {
		t.Fatalf("跨用户读取应返回 ErrNotFound，实际 %v", crossGetErr)
	}
	// _, getCanceledErr 验证 GetOffer 通用错误透传。
	if _, getCanceledErr := repo.GetOffer(canceledCtx, 101, created.ID); !errors.Is(getCanceledErr, context.Canceled) {
		t.Fatalf("GetOffer 取消上下文应透传 context.Canceled，实际 %v", getCanceledErr)
	}

	// list、listErr 验证列表非空且按平台过滤生效。
	list, listErr := repo.ListOffers(ctx, 101, "1688", "active", 10)
	if listErr != nil || len(list) != 1 || list[0].ID != created.ID {
		t.Fatalf("ListOffers 失败: %+v err=%v", list, listErr)
	}
	// emptyList、emptyErr 验证无匹配时返回非 nil 空切片。
	emptyList, emptyErr := repo.ListOffers(ctx, 101, "pdd_wholesale", "", 10)
	if emptyErr != nil || emptyList == nil || len(emptyList) != 0 {
		t.Fatalf("空列表应为非 nil 空切片: %#v err=%v", emptyList, emptyErr)
	}
	// _, listCanceledErr 验证 ListOffers 通用错误透传。
	if _, listCanceledErr := repo.ListOffers(canceledCtx, 101, "", "", 10); !errors.Is(listCanceledErr, context.Canceled) {
		t.Fatalf("ListOffers 取消上下文应透传 context.Canceled，实际 %v", listCanceledErr)
	}

	// updateInput 修改标题与价格后更新。
	updateInput := got
	updateInput.Title = "更新后的收纳盒"
	updateInput.CostCents = 1350
	// updated、updateErr 保存更新结果。
	updated, updateErr := repo.UpdateOffer(ctx, updateInput)
	if updateErr != nil || updated.Title != "更新后的收纳盒" || updated.CostCents != 1350 {
		t.Fatalf("UpdateOffer 失败: %+v err=%v", updated, updateErr)
	}
	// missingUpdate := updateInput 后改主键为不存在 ID。
	missingUpdate := updateInput
	missingUpdate.ID = 999999
	// missingUpdateErr 保存更新不存在货源返回的错误。
	_, missingUpdateErr := repo.UpdateOffer(ctx, missingUpdate)
	if !errors.Is(missingUpdateErr, sourcingapp.ErrNotFound) {
		t.Fatalf("更新不存在货源应返回 ErrNotFound，实际 %v", missingUpdateErr)
	}
	// _, updateCanceledErr 验证 UpdateOffer 通用错误透传。
	if _, updateCanceledErr := repo.UpdateOffer(canceledCtx, updateInput); !errors.Is(updateCanceledErr, context.Canceled) {
		t.Fatalf("UpdateOffer 取消上下文应透传 context.Canceled，实际 %v", updateCanceledErr)
	}

	// listingInput 绑定第一个闲鱼商品。
	listingInput := sourcingapp.DropshipListing{
		UserID: 101, OfferID: created.ID, CookieID: "acc-src-1", ItemID: "item-src-1",
		SKULabel: "白色", SalePriceCents: 2900, CostCents: 1350, ShippingCents: 400, Enabled: true,
	}
	// bound、bindingErr 保存首次绑定结果。
	bound, bindingErr := repo.UpsertDropshipListing(ctx, listingInput)
	if bindingErr != nil || bound.ID <= 0 || !bound.Enabled {
		t.Fatalf("UpsertDropshipListing 失败: %+v err=%v", bound, bindingErr)
	}
	// crossListing 由其他用户绑定同一闲鱼商品，必须触发冲突。
	crossListing := listingInput
	crossListing.UserID = 102
	// crossBindErr 保存跨用户绑定返回的错误。
	_, crossBindErr := repo.UpsertDropshipListing(ctx, crossListing)
	if !errors.Is(crossBindErr, sourcingapp.ErrConflict) {
		t.Fatalf("跨用户绑定应返回 ErrConflict，实际 %v", crossBindErr)
	}
	// _, bindCanceledErr 验证 UpsertDropshipListing 通用错误透传。
	if _, bindCanceledErr := repo.UpsertDropshipListing(canceledCtx, listingInput); !errors.Is(bindCanceledErr, context.Canceled) {
		t.Fatalf("UpsertDropshipListing 取消上下文应透传 context.Canceled，实际 %v", bindCanceledErr)
	}

	// listings、listingsErr 验证按货源 ID 过滤映射列表。
	listings, listingsErr := repo.ListDropshipListings(ctx, 101, created.ID, 10)
	if listingsErr != nil || len(listings) != 1 || listings[0].ID != bound.ID {
		t.Fatalf("ListDropshipListings 失败: %+v err=%v", listings, listingsErr)
	}
	// _, listingsCanceledErr 验证 ListDropshipListings 通用错误透传。
	if _, listingsCanceledErr := repo.ListDropshipListings(canceledCtx, 101, 0, 10); !errors.Is(listingsCanceledErr, context.Canceled) {
		t.Fatalf("ListDropshipListings 取消上下文应透传 context.Canceled，实际 %v", listingsCanceledErr)
	}
}

// TestResaleSourcingRepositoryDropshipTaskFlow 验证直发任务入队候选、幂等创建、状态机与联查桥接。
func TestResaleSourcingRepositoryDropshipTaskFlow(t *testing.T) {
	// repo、store、_ 保存真实仓储与底层 Store。
	repo, store, _ := newResaleSourcingRepoFixture(t, slog.Default())
	seedResaleSourcingAdapterFixtures(t, store)
	// ctx 为业务调用上下文。
	ctx := context.Background()
	// canceledCtx 用于触发底层数据库非哨兵错误分支。
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()

	// offer、offerErr 创建被绑定的货源。
	offer, offerErr := repo.CreateOffer(ctx, sampleAdapterOffer(101, "1688-task-1"))
	if offerErr != nil {
		t.Fatalf("准备货源失败: %v", offerErr)
	}
	// itemID 是循环绑定的闲鱼商品标识。
	for _, itemID := range []string{"item-src-1", "item-src-2"} {
		// bindErr 保存当前商品的映射写入错误。
		_, bindErr := repo.UpsertDropshipListing(ctx, sourcingapp.DropshipListing{
			UserID: 101, OfferID: offer.ID, CookieID: "acc-src-1", ItemID: itemID,
			SKULabel: "白色", SalePriceCents: 2900, CostCents: 1200, ShippingCents: 400, Enabled: true,
		})
		if bindErr != nil {
			t.Fatalf("准备映射失败: %v", bindErr)
		}
	}

	// pending、pendingErr 查询两笔候选订单并校验预估毛利。
	pending, pendingErr := repo.ListPendingShipOrdersForUser(ctx, 101, 10)
	if pendingErr != nil || len(pending) != 2 || pending[0].EstimatedProfitCents != 1300 {
		t.Fatalf("ListPendingShipOrdersForUser 失败: %+v err=%v", pending, pendingErr)
	}
	// _, pendingCanceledErr 验证候选查询通用错误透传。
	if _, pendingCanceledErr := repo.ListPendingShipOrdersForUser(canceledCtx, 101, 10); !errors.Is(pendingCanceledErr, context.Canceled) {
		t.Fatalf("ListPendingShipOrdersForUser 取消上下文应透传 context.Canceled，实际 %v", pendingCanceledErr)
	}

	// taskInput 由首个候选生成入队参数。
	taskInput := pending[0]
	// createdTask、createdFlag、createTaskErr 保存首次入队结果。
	createdTask, createdFlag, createTaskErr := repo.CreateTaskIdempotent(ctx, taskInput)
	if createTaskErr != nil || !createdFlag || createdTask.ID <= 0 || createdTask.Status != sourcingapp.TaskStatusPendingPurchase {
		t.Fatalf("CreateTaskIdempotent 首次入队失败: %+v flag=%v err=%v", createdTask, createdFlag, createTaskErr)
	}
	// replayTask、replayFlag、replayErr 验证同用户重复入队幂等返回原任务。
	replayTask, replayFlag, replayErr := repo.CreateTaskIdempotent(ctx, taskInput)
	if replayErr != nil || replayFlag || replayTask.ID != createdTask.ID {
		t.Fatalf("CreateTaskIdempotent 重复入队不幂等: %+v flag=%v err=%v", replayTask, replayFlag, replayErr)
	}
	// crossTask 用其他用户占用同一订单号。
	crossTask := taskInput
	crossTask.UserID = 102
	// crossTaskErr 保存跨用户同订单号入队返回的错误。
	_, _, crossTaskErr := repo.CreateTaskIdempotent(ctx, crossTask)
	if !errors.Is(crossTaskErr, sourcingapp.ErrConflict) {
		t.Fatalf("跨用户同订单入队应返回 ErrConflict，实际 %v", crossTaskErr)
	}
	// _, _, createTaskCanceledErr 验证入队通用错误透传。
	if _, _, createTaskCanceledErr := repo.CreateTaskIdempotent(canceledCtx, pending[1]); !errors.Is(createTaskCanceledErr, context.Canceled) {
		t.Fatalf("CreateTaskIdempotent 取消上下文应透传 context.Canceled，实际 %v", createTaskCanceledErr)
	}

	// tasks、tasksErr 验证联查列表带订单状态与收件信息。
	tasks, tasksErr := repo.ListTasksWithOrder(ctx, 101, "pending_purchase", 10)
	if tasksErr != nil || len(tasks) != 1 || tasks[0].OrderStatus != "pending_ship" || tasks[0].ReceiverCity != "测试市" {
		t.Fatalf("ListTasksWithOrder 失败: %+v err=%v", tasks, tasksErr)
	}
	// _, tasksCanceledErr 验证联查列表通用错误透传。
	if _, tasksCanceledErr := repo.ListTasksWithOrder(canceledCtx, 101, "", 10); !errors.Is(tasksCanceledErr, context.Canceled) {
		t.Fatalf("ListTasksWithOrder 取消上下文应透传 context.Canceled，实际 %v", tasksCanceledErr)
	}

	// detail、detailErr 验证按用户隔离读取任务详情。
	detail, detailErr := repo.GetTaskWithOrder(ctx, 101, createdTask.ID)
	if detailErr != nil || detail.Task.OrderID != createdTask.OrderID {
		t.Fatalf("GetTaskWithOrder 失败: %+v err=%v", detail, detailErr)
	}
	// _, crossDetailErr 验证跨用户详情返回 ErrNotFound。
	if _, crossDetailErr := repo.GetTaskWithOrder(ctx, 102, createdTask.ID); !errors.Is(crossDetailErr, sourcingapp.ErrNotFound) {
		t.Fatalf("跨用户详情应返回 ErrNotFound，实际 %v", crossDetailErr)
	}
	// _, detailCanceledErr 验证详情查询通用错误透传。
	if _, detailCanceledErr := repo.GetTaskWithOrder(canceledCtx, 101, createdTask.ID); !errors.Is(detailCanceledErr, context.Canceled) {
		t.Fatalf("GetTaskWithOrder 取消上下文应透传 context.Canceled，实际 %v", detailCanceledErr)
	}

	// updatedTask、updateStatusErr 验证从 pending_purchase 推进到 upstream_ordered。
	updatedTask, updateStatusErr := repo.UpdateTaskStatus(ctx, 101, createdTask.ID, sourcingapp.TaskStatusPendingPurchase, sourcingapp.TaskStatusUpstreamOrdered, "up-test-01", "", 1798700000)
	if updateStatusErr != nil || updatedTask.Task.Status != sourcingapp.TaskStatusUpstreamOrdered || updatedTask.Task.UpstreamOrderID != "up-test-01" {
		t.Fatalf("UpdateTaskStatus 成功路径失败: %+v err=%v", updatedTask, updateStatusErr)
	}
	// _, conflictStatusErr 验证旧状态不匹配返回 ErrConflict。
	if _, conflictStatusErr := repo.UpdateTaskStatus(ctx, 101, createdTask.ID, sourcingapp.TaskStatusPendingPurchase, sourcingapp.TaskStatusCancelled, "", "", 1798700001); !errors.Is(conflictStatusErr, sourcingapp.ErrConflict) {
		t.Fatalf("状态不匹配应返回 ErrConflict，实际 %v", conflictStatusErr)
	}
	// _, missingStatusErr 验证不存在任务返回 ErrNotFound。
	if _, missingStatusErr := repo.UpdateTaskStatus(ctx, 101, 999999, sourcingapp.TaskStatusPendingPurchase, sourcingapp.TaskStatusCancelled, "", "", 1798700002); !errors.Is(missingStatusErr, sourcingapp.ErrNotFound) {
		t.Fatalf("不存在任务状态更新应返回 ErrNotFound，实际 %v", missingStatusErr)
	}
	// _, statusCanceledErr 验证状态更新通用错误透传。
	if _, statusCanceledErr := repo.UpdateTaskStatus(canceledCtx, 101, createdTask.ID, sourcingapp.TaskStatusUpstreamOrdered, sourcingapp.TaskStatusNeedsReview, "", "测试", 0); !errors.Is(statusCanceledErr, context.Canceled) {
		t.Fatalf("UpdateTaskStatus 取消上下文应透传 context.Canceled，实际 %v", statusCanceledErr)
	}
}

// TestResaleSourcingRepositoryOwnsAccountAndAudit 验证账号归属校验不读 Cookie 明文及审计日志脱敏。
func TestResaleSourcingRepositoryOwnsAccountAndAudit(t *testing.T) {
	// logBuf 收集审计日志文本。
	logBuf := &bytes.Buffer{}
	// logger 输出文本格式日志到内存缓冲。
	logger := slog.New(slog.NewTextHandler(logBuf, nil))
	// repo、store、_ 保存真实仓储与底层 Store。
	repo, store, _ := newResaleSourcingRepoFixture(t, logger)
	seedResaleSourcingAdapterFixtures(t, store)
	// ctx 为业务调用上下文。
	ctx := context.Background()

	// nilRepo 验证 nil 接收者安全短路。
	var nilRepo *ResaleSourcingRepository
	// nilOwned、nilRepoErr 保存 nil 仓储接收者查询的归属结果与错误。
	nilOwned, nilRepoErr := nilRepo.OwnsAccount(ctx, 101, "acc-src-1")
	if nilOwned || nilRepoErr != nil {
		t.Fatalf("nil 仓储 OwnsAccount 应返回 false,nil: owned=%v err=%v", nilOwned, nilRepoErr)
	}
	nilRepo.RecordDropshipDetailView(ctx, 101, 1, "ord-src-1")

	// noCookiesStore 缺少 Cookies 仓储时同样短路返回 false,nil。
	noCookiesStore := db.NewStore(store.DB, store.Dialect)
	noCookiesStore.Cookies = nil
	// noCookieOwned、noCookieErr 保存缺少 Cookies 仓储时的查询结果与错误。
	noCookieOwned, noCookieErr := (&ResaleSourcingRepository{store: noCookiesStore}).OwnsAccount(ctx, 101, "acc-src-1")
	if noCookieOwned || noCookieErr != nil {
		t.Fatalf("缺少 Cookies 仓储时应返回 false,nil: owned=%v err=%v", noCookieOwned, noCookieErr)
	}

	// owned、ownErr 验证所有者本人返回 true。
	owned, ownErr := repo.OwnsAccount(ctx, 101, "acc-src-1")
	if ownErr != nil || !owned {
		t.Fatalf("本人账号应返回 true: owned=%v err=%v", owned, ownErr)
	}
	// stranger、strangerErr 验证其他用户返回 false。
	stranger, strangerErr := repo.OwnsAccount(ctx, 102, "acc-src-1")
	if strangerErr != nil || stranger {
		t.Fatalf("非本人账号应返回 false: owned=%v err=%v", stranger, strangerErr)
	}
	// missingAccount、missingAccountErr 验证不存在账号返回 false,nil。
	missingAccount, missingAccountErr := repo.OwnsAccount(ctx, 101, "acc-missing")
	if missingAccountErr != nil || missingAccount {
		t.Fatalf("不存在账号应返回 false,nil: owned=%v err=%v", missingAccount, missingAccountErr)
	}
	// canceledCtx 触发底层查询非 ErrNotFound 错误。
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	// canceledOwned、canceledErr 保存取消上下文下归属查询的结果与错误。
	canceledOwned, canceledErr := repo.OwnsAccount(canceledCtx, 101, "acc-src-1")
	if canceledOwned || !errors.Is(canceledErr, context.Canceled) {
		t.Fatalf("取消上下文应透传非哨兵错误: owned=%v err=%v", canceledOwned, canceledErr)
	}

	// nilLoggerRepo 验证 logger 为空时审计方法安全跳过。
	(&ResaleSourcingRepository{store: store}).RecordDropshipDetailView(ctx, 101, 31, "ord-src-1")
	repo.RecordDropshipDetailView(ctx, 101, 31, "ord-src-1")
	// logText 保存审计日志内容用于断言字段与脱敏。
	logText := logBuf.String()
	if !strings.Contains(logText, "user_id=101") || !strings.Contains(logText, "task_id=31") || !strings.Contains(logText, "order_id=ord-src-1") {
		t.Fatalf("审计日志缺少必要标识字段: %s", logText)
	}
	if strings.Contains(logText, "placeholder-value") || strings.Contains(logText, "13900000001") {
		t.Fatalf("审计日志不得包含凭据或收件电话: %s", logText)
	}
}
