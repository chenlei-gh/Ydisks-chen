package db

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

// b13AfterCommitRecorder 收集提交后回调收到的全部批次，供断言触发次数与内容。
type b13AfterCommitRecorder struct {
	// batches 保存回调每次触发收到的变更批次；一次触发对应一个元素。
	batches [][]OrderStatusChange
}

// record 追加一次回调收到的变更批次；回调在写入方同一协程内同步执行，因此不需要额外加锁。
func (recorder *b13AfterCommitRecorder) record(changes []OrderStatusChange) {
	recorder.batches = append(recorder.batches, changes)
}

// b13InstallRecorder 把记录器挂到 store 共享的订单仓储上并返回它。
// store.Orders 与 store.OrderWrites 复用同一个 *Orders 指针，因此挂一次即覆盖两条写入路径。
func b13InstallRecorder(store *Store) *b13AfterCommitRecorder {
	// recorder 是本次测试专用的回调记录器。
	recorder := &b13AfterCommitRecorder{}
	store.Orders.AfterCommit = func(ctx context.Context, changes []OrderStatusChange) {
		recorder.record(changes)
	}
	return recorder
}

// TestB13OrdersUpsertNotifiesAfterCommitWithNormalizedStatuses 验证自开事务的 Upsert 在提交后触发回调，
// 且 FromStatus/ToStatus 已归一、CookieID 取本次写入的账号。
func TestB13OrdersUpsertNotifiesAfterCommitWithNormalizedStatuses(t *testing.T) {
	// store、cleanup 是独立 SQLite 仓储与关闭函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本测试所有数据库操作共享的非取消上下文。
	ctx := context.Background()
	// _, cookieID 提供一个已建立归属关系的账号标识。
	_, cookieID := seedAccount(t, store)
	// recorder 收集提交后回调收到的批次。
	recorder := b13InstallRecorder(store)

	// createdErr 保存新建订单的写入错误；平台别名 paid 必须归一为 pending_ship。
	createdErr := store.Orders.Upsert(ctx, "b13-upsert-create", OrderUpsertOpts{CookieID: cookieID, OrderStatus: "paid"})
	if createdErr != nil {
		t.Fatalf("新建订单失败: %v", createdErr)
	}
	if len(recorder.batches) != 1 || len(recorder.batches[0]) != 1 {
		t.Fatalf("新建应触发一次且带一条变化，实际批次=%#v", recorder.batches)
	}
	// created 是新建订单产生的变化事实。
	created := recorder.batches[0][0]
	if created.OrderID != "b13-upsert-create" || created.CookieID != cookieID {
		t.Fatalf("新建变化的订单或账号错误: %#v", created)
	}
	if created.FromStatus != "unknown" || created.ToStatus != "pending_ship" {
		t.Fatalf("新建变化状态未归一: from=%q to=%q", created.FromStatus, created.ToStatus)
	}

	// advancedErr 保存推进订单阶段的写入错误；平台数字码 3 必须归一为 shipped。
	advancedErr := store.Orders.Upsert(ctx, "b13-upsert-create", OrderUpsertOpts{OrderStatus: "3"})
	if advancedErr != nil {
		t.Fatalf("推进订单阶段失败: %v", advancedErr)
	}
	if len(recorder.batches) != 2 || len(recorder.batches[1]) != 1 {
		t.Fatalf("状态推进应再触发一次，实际批次=%#v", recorder.batches)
	}
	// advanced 是状态推进产生的变化事实；本次未提供账号，必须沿用库内已有归属。
	advanced := recorder.batches[1][0]
	if advanced.FromStatus != "pending_ship" || advanced.ToStatus != "shipped" {
		t.Fatalf("推进变化状态未归一: from=%q to=%q", advanced.FromStatus, advanced.ToStatus)
	}
	if advanced.CookieID != cookieID {
		t.Fatalf("未提供账号时应沿用库内归属，实际=%q 期望=%q", advanced.CookieID, cookieID)
	}
}

// TestB13OrdersUpsertSkipsNotifyWhenStatusUnchanged 验证状态没有真正推进时不触发回调。
func TestB13OrdersUpsertSkipsNotifyWhenStatusUnchanged(t *testing.T) {
	// store、cleanup 是独立 SQLite 仓储与关闭函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本测试所有数据库操作共享的非取消上下文。
	ctx := context.Background()
	// _, cookieID 提供一个已建立归属关系的账号标识。
	_, cookieID := seedAccount(t, store)
	// recorder 收集提交后回调收到的批次。
	recorder := b13InstallRecorder(store)

	// firstErr 保存首次写入错误；该次写入会把状态从 unknown 推进到 pending_ship。
	firstErr := store.Orders.Upsert(ctx, "b13-upsert-same", OrderUpsertOpts{CookieID: cookieID, OrderStatus: "pending_ship"})
	if firstErr != nil {
		t.Fatalf("首次写入失败: %v", firstErr)
	}
	// sameErr 保存重复写入错误；同一状态的重复写入归一后相同，不构成状态变化。
	sameErr := store.Orders.Upsert(ctx, "b13-upsert-same", OrderUpsertOpts{CookieID: cookieID, OrderStatus: "paid"})
	if sameErr != nil {
		t.Fatalf("重复写入失败: %v", sameErr)
	}
	// patchErr 保存补字段写入错误；空状态写入只补字段，不推进状态。
	patchErr := store.Orders.Upsert(ctx, "b13-upsert-same", OrderUpsertOpts{Amount: "9.90"})
	if patchErr != nil {
		t.Fatalf("补字段写入失败: %v", patchErr)
	}
	if len(recorder.batches) != 1 {
		t.Fatalf("状态未推进时不应再触发，实际批次=%#v", recorder.batches)
	}
}

// TestB13OrdersUpsertManyNotifiesOnceAfterCommit 验证整批写入提交后只触发一次回调，
// 且失败批次（回滚）不触发。
func TestB13OrdersUpsertManyNotifiesOnceAfterCommit(t *testing.T) {
	// store、cleanup 是独立 SQLite 仓储与关闭函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本测试所有数据库操作共享的非取消上下文。
	ctx := context.Background()
	// _, cookieID 提供一个已建立归属关系的账号标识。
	_, cookieID := seedAccount(t, store)
	// recorder 收集提交后回调收到的批次。
	recorder := b13InstallRecorder(store)

	// rows 是首批写入的三条新订单。
	rows := []BatchOrderUpsert{
		{OrderID: "b13-many-1", Options: OrderUpsertOpts{CookieID: cookieID, OrderStatus: "paid"}},
		{OrderID: "b13-many-2", Options: OrderUpsertOpts{CookieID: cookieID, OrderStatus: "paid"}},
		{OrderID: "b13-many-3", Options: OrderUpsertOpts{CookieID: cookieID, OrderStatus: "paid"}},
	}
	// batchErr 保存首批批量写入错误。
	batchErr := store.Orders.UpsertMany(ctx, rows)
	if batchErr != nil {
		t.Fatalf("批量写入失败: %v", batchErr)
	}
	if len(recorder.batches) != 1 || len(recorder.batches[0]) != 3 {
		t.Fatalf("整批应只触发一次且带三条变化，实际批次=%#v", recorder.batches)
	}

	// advanceRows 只推进其中两条，另一条保持不变。
	advanceRows := []BatchOrderUpsert{
		{OrderID: "b13-many-1", Options: OrderUpsertOpts{CookieID: cookieID, OrderStatus: "3"}},
		{OrderID: "b13-many-2", Options: OrderUpsertOpts{CookieID: cookieID, OrderStatus: "3"}},
		{OrderID: "b13-many-3", Options: OrderUpsertOpts{CookieID: cookieID, OrderStatus: "pending_ship"}},
	}
	// advanceErr 保存批量推进错误。
	advanceErr := store.Orders.UpsertMany(ctx, advanceRows)
	if advanceErr != nil {
		t.Fatalf("批量推进失败: %v", advanceErr)
	}
	if len(recorder.batches) != 2 || len(recorder.batches[1]) != 2 {
		t.Fatalf("只有真正推进状态的两条应被通知，实际批次=%#v", recorder.batches)
	}

	// conflictRows 中的第二条与第一条账号冲突，整批必须回滚且不触发回调。
	conflictRows := []BatchOrderUpsert{
		{OrderID: "b13-many-1", Options: OrderUpsertOpts{CookieID: cookieID, OrderStatus: "4"}},
		{OrderID: "b13-many-2", Options: OrderUpsertOpts{CookieID: "b13-foreign-account", OrderStatus: "4"}},
	}
	// conflictErr 保存跨账号批量写入的错误，必须是 ErrForbidden。
	conflictErr := store.Orders.UpsertMany(ctx, conflictRows)
	if !errors.Is(conflictErr, ErrForbidden) {
		t.Fatalf("跨账号批量写入应返回 ErrForbidden，实际=%v", conflictErr)
	}
	if len(recorder.batches) != 2 {
		t.Fatalf("回滚批次不得触发回调，实际批次=%#v", recorder.batches)
	}
}

// TestB13OrdersUpsertTxDoesNotNotify 验证调用方事务内的写入绝不自行触发回调。
func TestB13OrdersUpsertTxDoesNotNotify(t *testing.T) {
	// store、cleanup 是独立 SQLite 仓储与关闭函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本测试所有数据库操作共享的非取消上下文。
	ctx := context.Background()
	// _, cookieID 提供一个已建立归属关系的账号标识。
	_, cookieID := seedAccount(t, store)
	// recorder 收集提交后回调收到的批次。
	recorder := b13InstallRecorder(store)

	// tx、beginErr 保存调用方自开的事务与开启错误。
	tx, beginErr := store.DB.BeginTx(ctx, nil)
	if beginErr != nil {
		t.Fatalf("开启事务失败: %v", beginErr)
	}
	// singleErr 保存事务内单条写入错误。
	singleErr := store.Orders.UpsertTx(ctx, tx, "b13-tx-1", OrderUpsertOpts{CookieID: cookieID, OrderStatus: "paid"})
	if singleErr != nil {
		t.Fatalf("事务内单条写入失败: %v", singleErr)
	}
	// batchRows 是同一事务内的批量写入。
	batchRows := []BatchOrderUpsert{{OrderID: "b13-tx-2", Options: OrderUpsertOpts{CookieID: cookieID, OrderStatus: "paid"}}}
	// batchErr 保存事务内批量写入错误。
	batchErr := store.Orders.UpsertManyTx(ctx, tx, batchRows)
	if batchErr != nil {
		t.Fatalf("事务内批量写入失败: %v", batchErr)
	}
	// commitErr 保存调用方事务的提交错误。
	commitErr := tx.Commit()
	if commitErr != nil {
		t.Fatalf("提交事务失败: %v", commitErr)
	}
	if len(recorder.batches) != 0 {
		t.Fatalf("事务内写入不得自行触发回调，实际批次=%#v", recorder.batches)
	}
}

// TestB13OrderWriteUnitOfWorkNotifiesOnlyAfterCommit 验证 Unit of Work 只在提交成功后触发一次回调，
// 回滚与工作函数报错都不触发。
func TestB13OrderWriteUnitOfWorkNotifiesOnlyAfterCommit(t *testing.T) {
	// store、cleanup 是独立 SQLite 仓储与关闭函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本测试所有数据库操作共享的非取消上下文。
	ctx := context.Background()
	// _, cookieID 提供一个已建立归属关系的账号标识。
	_, cookieID := seedAccount(t, store)
	// recorder 收集提交后回调收到的批次。
	recorder := b13InstallRecorder(store)

	// rollbackErr 是工作函数主动返回的错误，用于验证回滚路径不通知。
	rollbackErr := errors.New("强制回滚")
	// txErr 保存回滚事务对调用方返回的错误。
	txErr := store.OrderWrites.WithTransaction(ctx, func(writer *OrderWriteTransaction) error {
		// orderErr 保存事务内单条订单写入错误。
		orderErr := writer.UpsertOrder(ctx, "b13-uow-rollback", OrderUpsertOpts{CookieID: cookieID, OrderStatus: "paid"})
		if orderErr != nil {
			return orderErr
		}
		return rollbackErr
	})
	if !errors.Is(txErr, rollbackErr) {
		t.Fatalf("回滚事务应返回工作函数错误，实际=%v", txErr)
	}
	if len(recorder.batches) != 0 {
		t.Fatalf("回滚事务不得触发回调，实际批次=%#v", recorder.batches)
	}

	// commitErr 保存同时写入单条与批量后的事务提交错误。
	commitErr := store.OrderWrites.WithTransaction(ctx, func(writer *OrderWriteTransaction) error {
		// orderErr 保存事务内单条订单写入错误。
		orderErr := writer.UpsertOrder(ctx, "b13-uow-commit-1", OrderUpsertOpts{CookieID: cookieID, OrderStatus: "paid"})
		if orderErr != nil {
			return orderErr
		}
		// batchRows 是同一事务内的批量写入，其状态变化必须与单条合并到同一次通知里。
		batchRows := []BatchOrderUpsert{{OrderID: "b13-uow-commit-2", Options: OrderUpsertOpts{CookieID: cookieID, OrderStatus: "paid"}}}
		return writer.UpsertOrders(ctx, batchRows)
	})
	if commitErr != nil {
		t.Fatalf("提交事务失败: %v", commitErr)
	}
	if len(recorder.batches) != 1 || len(recorder.batches[0]) != 2 {
		t.Fatalf("提交成功后应触发一次且合并两条变化，实际批次=%#v", recorder.batches)
	}
	// merged 是提交后一次性通知的两条变化。
	merged := recorder.batches[0]
	if merged[0].OrderID != "b13-uow-commit-1" || merged[1].OrderID != "b13-uow-commit-2" {
		t.Fatalf("合并顺序应保持写入顺序，实际=%#v", merged)
	}
}

// TestB13NotifyAfterCommitDeduplicatesKeepingLastChange 验证按订单去重保留最后一条，
// 且结果顺序锁定为各订单首次出现的位置。
func TestB13NotifyAfterCommitDeduplicatesKeepingLastChange(t *testing.T) {
	// orders 只需要回调字段：通知路径不触碰数据库。
	orders := &Orders{}
	// received 保存回调实际收到的变更。
	var received []OrderStatusChange
	orders.AfterCommit = func(ctx context.Context, changes []OrderStatusChange) {
		received = changes
	}
	// changes 中订单 a 出现两次，去重后必须保留后出现的那条。
	changes := []OrderStatusChange{
		{OrderID: "a", CookieID: "acc", FromStatus: "unknown", ToStatus: "pending_ship"},
		{OrderID: "b", CookieID: "acc", FromStatus: "unknown", ToStatus: "pending_ship"},
		{OrderID: "a", CookieID: "acc", FromStatus: "pending_ship", ToStatus: "shipped"},
	}
	orders.notifyAfterCommit(context.Background(), changes)
	if len(received) != 2 {
		t.Fatalf("去重后应剩两条，实际=%#v", received)
	}
	if received[0].OrderID != "a" || received[0].ToStatus != "shipped" {
		t.Fatalf("应保留 a 的最后一次变化且排在首次出现位置，实际=%#v", received)
	}
	if received[1].OrderID != "b" {
		t.Fatalf("b 应保持首次出现位置，实际=%#v", received)
	}
}

// TestB13NotifyAfterCommitTruncatesToHardLimit 验证去重后超过硬上限时截断到 200 条并保持顺序。
func TestB13NotifyAfterCommitTruncatesToHardLimit(t *testing.T) {
	// orders 只需要回调字段：通知路径不触碰数据库。
	orders := &Orders{}
	// received 保存回调实际收到的变更。
	var received []OrderStatusChange
	orders.AfterCommit = func(ctx context.Context, changes []OrderStatusChange) {
		received = changes
	}
	// changes 构造 250 条互不相同的订单变化，超过硬上限。
	changes := make([]OrderStatusChange, 0, 250)
	// index 是当前构造的序号，用于生成互不相同的订单标识。
	for index := 0; index < 250; index++ {
		changes = append(changes, OrderStatusChange{
			OrderID:    fmt.Sprintf("b13-limit-%03d", index),
			CookieID:   "acc",
			FromStatus: "unknown",
			ToStatus:   "pending_ship",
		})
	}
	orders.notifyAfterCommit(context.Background(), changes)
	if len(received) != 200 {
		t.Fatalf("应截断到 200 条，实际=%d", len(received))
	}
	if received[0].OrderID != "b13-limit-000" || received[199].OrderID != "b13-limit-199" {
		t.Fatalf("截断应保持输入顺序，实际首=%q 尾=%q", received[0].OrderID, received[199].OrderID)
	}
}

// TestB13NotifyAfterCommitIsolatesCallbackPanic 验证回调 panic 不会打挂已经成功的写入方。
func TestB13NotifyAfterCommitIsolatesCallbackPanic(t *testing.T) {
	// store、cleanup 是独立 SQLite 仓储与关闭函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本测试所有数据库操作共享的非取消上下文。
	ctx := context.Background()
	// _, cookieID 提供一个已建立归属关系的账号标识。
	_, cookieID := seedAccount(t, store)
	store.Orders.AfterCommit = func(ctx context.Context, changes []OrderStatusChange) {
		panic("回调故意 panic")
	}

	// err 必须为 nil：通知是提交后的旁路，失败不得影响已落库的订单事实。
	err := store.Orders.Upsert(ctx, "b13-panic", OrderUpsertOpts{CookieID: cookieID, OrderStatus: "paid"})
	if err != nil {
		t.Fatalf("回调 panic 不得向外传播，实际=%v", err)
	}
	// order、getErr 保存 panic 之后读回的订单，用于确认写入确实已经落库。
	order, getErr := store.Orders.Get(ctx, "b13-panic")
	if getErr != nil || order.OrderStatus != "paid" {
		t.Fatalf("回调 panic 后订单应已落库: order=%+v err=%v", order, getErr)
	}
}

// TestB13NotifyAfterCommitSkipsCancelledContext 验证 ctx 已取消时直接跳过通知，留给下一次同步补齐。
func TestB13NotifyAfterCommitSkipsCancelledContext(t *testing.T) {
	// orders 只需要回调字段：通知路径不触碰数据库。
	orders := &Orders{}
	// recorder 收集回调是否被触发。
	recorder := &b13AfterCommitRecorder{}
	orders.AfterCommit = func(ctx context.Context, changes []OrderStatusChange) {
		recorder.record(changes)
	}
	// cancelled 是已经取消的上下文。
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	// changes 是一条本应被通知的变化。
	changes := []OrderStatusChange{{OrderID: "b13-cancelled", FromStatus: "unknown", ToStatus: "pending_ship"}}
	orders.notifyAfterCommit(cancelled, changes)
	if len(recorder.batches) != 0 {
		t.Fatalf("ctx 已取消时不得触发回调，实际批次=%#v", recorder.batches)
	}
	// nil ctx 退化为 Background，仍应正常通知。
	orders.notifyAfterCommit(nil, changes) //nolint:staticcheck // 刻意验证空 Context 退化为 Background 的防御分支。
	if len(recorder.batches) != 1 || len(recorder.batches[0]) != 1 {
		t.Fatalf("nil ctx 应退化为 Background 并触发一次，实际批次=%#v", recorder.batches)
	}
}

// TestB13NotifyAfterCommitToleratesNilCallbackAndEmptyChanges 验证 nil 回调、空变更与 nil 接收者都不 panic。
func TestB13NotifyAfterCommitToleratesNilCallbackAndEmptyChanges(t *testing.T) {
	// recorder 收集回调是否被触发。
	recorder := &b13AfterCommitRecorder{}
	// noCallback 是没有挂回调的订单仓储。
	noCallback := &Orders{}
	// changes 是一条本应被通知的变化。
	changes := []OrderStatusChange{{OrderID: "b13-nil", FromStatus: "unknown", ToStatus: "pending_ship"}}
	noCallback.notifyAfterCommit(context.Background(), changes)

	// withCallback 是挂了回调但收到空变更的订单仓储。
	withCallback := &Orders{AfterCommit: func(ctx context.Context, changes []OrderStatusChange) {
		recorder.record(changes)
	}}
	withCallback.notifyAfterCommit(context.Background(), nil)
	withCallback.notifyAfterCommit(context.Background(), []OrderStatusChange{})
	if len(recorder.batches) != 0 {
		t.Fatalf("空变更不得触发回调，实际批次=%#v", recorder.batches)
	}

	// nilOrders 是 nil 接收者，通知路径必须在方法入口直接返回。
	var nilOrders *Orders
	nilOrders.notifyAfterCommit(context.Background(), changes)
}
