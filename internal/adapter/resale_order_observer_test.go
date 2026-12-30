package adapter

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
	"xianyu-go/internal/notify"
)

// adapterReconcileQuietLogger 返回丢弃全部输出的日志器，避免可降级告警污染测试输出。
// 返回值是只写 io.Discard 的日志器，供分派函数记录跳过与隔离告警。
func adapterReconcileQuietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// adapterReconcileOwnerResolver 是按账号标识返回预置归属的替身，用于精确控制不存在、查询失败与调用次数。
// 它不触碰数据库，因此可以在不写 cookies 表的前提下验证分组、缓存与跳过行为。
type adapterReconcileOwnerResolver struct {
	// owners 预置账号到归属用户的映射；缺失键表示账号不存在。
	owners map[string]int64
	// errs 预置账号到查询错误的映射；命中时优先返回该错误而不是归属。
	errs map[string]error
	// calls 记录每个账号被解析的次数，用于验证同批次内只查询一次。
	calls map[string]int
}

// GetOwnerID 返回预置归属并累计调用次数。
// ctx 由分派函数传入，本替身不检查取消；cookieID 是被解析的账号标识。
// 预置错误优先返回；账号未预置时返回 db.ErrNotFound，模拟账号已被删除。
func (f *adapterReconcileOwnerResolver) GetOwnerID(ctx context.Context, cookieID string) (int64, error) {
	f.calls[cookieID]++
	// presetErr、hasErr 保存该账号预置的查询错误与是否命中。
	if presetErr, hasErr := f.errs[cookieID]; hasErr {
		return 0, presetErr
	}
	// owner、exists 保存预置归属与该账号是否存在。
	owner, exists := f.owners[cookieID]
	if !exists {
		return 0, db.ErrNotFound
	}
	return owner, nil
}

// adapterReconcileExpiringResolver 是等到运行上下文到期后才返回错误的替身。
// 它用于确定性触发「归属查询失败且运行上下文已出错时立即终止本批」分支，无需依赖真实数据库故障。
type adapterReconcileExpiringResolver struct {
	// seen 按顺序记录被解析的账号标识，用于验证超时后不再继续解析后续订单。
	seen []string
}

// GetOwnerID 阻塞到运行上下文到期后返回超时错误。
// ctx 是分派函数派生的带独立超时的运行上下文；cookieID 是被解析的账号标识。
// 返回值恒为 0 与错误，使分派函数进入「上下文已出错则终止本批」路径。
func (f *adapterReconcileExpiringResolver) GetOwnerID(ctx context.Context, cookieID string) (int64, error) {
	f.seen = append(f.seen, cookieID)
	<-ctx.Done()
	return 0, errors.New("归属查询超时")
}

// adapterReconcileObservationBatch 记录一次观察者调用的归属用户、状态观察与调用时刻的上下文快照。
// 它让测试既能断言分组与顺序，也能断言传入的上下文具备独立超时且未被父级取消。
// 上下文状态必须在调用内部快照：分派函数返回时会 defer cancel 释放运行上下文，事后读取 Err 恒为已取消。
type adapterReconcileObservationBatch struct {
	// userID 是本次调用的归属用户。
	userID int64
	// observations 是本次调用携带的状态观察，顺序必须与提交顺序一致。
	observations []resaleapp.OrderStatusObservation
	// deadline 是调用时刻运行上下文的截止时间。
	deadline time.Time
	// hasDeadline 表示调用时刻运行上下文是否设置了截止时间。
	hasDeadline bool
	// errAtCall 是调用时刻运行上下文的取消状态，nil 表示当时仍可执行。
	errAtCall error
}

// adapterReconcileRecordBatch 在观察者调用时刻快照运行上下文的超时与取消状态。
// ctx 是分派函数传入的运行上下文；userID 是归属用户；changes 是本次状态观察。
// 返回值是可直接断言的分派记录，避免测试在上下文释放后误判为已取消。
func adapterReconcileRecordBatch(ctx context.Context, userID int64, changes []resaleapp.OrderStatusObservation) adapterReconcileObservationBatch {
	// deadline、hasDeadline 保存调用时刻的截止时间与是否设置。
	deadline, hasDeadline := ctx.Deadline()
	return adapterReconcileObservationBatch{
		userID: userID, observations: changes,
		deadline: deadline, hasDeadline: hasDeadline, errAtCall: ctx.Err(),
	}
}

// TestDispatchCommittedOrderChangesGroupsByOwner 验证多用户升序分组、同账号缓存与各类无效归属跳过。
// 跨用户匹配会把别人的订单算进自己的对账，因此空账号、不存在账号与非正归属都必须静默跳过。
func TestDispatchCommittedOrderChangesGroupsByOwner(t *testing.T) {
	// resolver 预置两个真实用户、一个零归属、一个负归属，并留一个未预置账号模拟已删除。
	resolver := &adapterReconcileOwnerResolver{
		owners: map[string]int64{"acc-b": 2, "acc-a": 1, "acc-zero": 0, "acc-neg": -3},
		errs:   map[string]error{},
		calls:  map[string]int{},
	}
	// batches 按调用顺序记录每次观察者分派。
	batches := make([]adapterReconcileObservationBatch, 0)
	// observer 只记录分派事实，不执行任何业务处理。
	observer := func(ctx context.Context, userID int64, changes []resaleapp.OrderStatusObservation) {
		batches = append(batches, adapterReconcileRecordBatch(ctx, userID, changes))
	}
	// changes 是本批已提交状态变化，含同账号重复、空账号、不存在账号与非正归属。
	changes := []db.OrderStatusChange{
		{OrderID: "o1", CookieID: "acc-b", FromStatus: "paid", ToStatus: "shipped"},
		{OrderID: "o2", CookieID: "acc-a", FromStatus: "paid", ToStatus: "shipped"},
		{OrderID: "o3", CookieID: "acc-b", FromStatus: "shipped", ToStatus: "done"},
		{OrderID: "o4", CookieID: "", FromStatus: "paid", ToStatus: "shipped"},
		{OrderID: "o5", CookieID: "acc-gone", FromStatus: "paid", ToStatus: "shipped"},
		{OrderID: "o6", CookieID: "acc-zero", FromStatus: "paid", ToStatus: "shipped"},
		{OrderID: "o7", CookieID: "acc-neg", FromStatus: "paid", ToStatus: "shipped"},
		{OrderID: "o8", CookieID: "acc-gone", FromStatus: "shipped", ToStatus: "done"},
	}
	dispatchCommittedOrderChanges(context.Background(), resolver, adapterReconcileQuietLogger(), observer, changes)
	if len(batches) != 2 {
		t.Fatalf("应只向两个真实用户分派，got %d 批", len(batches))
	}
	if batches[0].userID != 1 || batches[1].userID != 2 {
		t.Fatalf("用户必须按主键升序调用，got %d、%d", batches[0].userID, batches[1].userID)
	}
	if len(batches[0].observations) != 1 || batches[0].observations[0].OrderID != "o2" {
		t.Fatalf("用户 1 应只收到 o2，got %+v", batches[0].observations)
	}
	if len(batches[1].observations) != 2 || batches[1].observations[0].OrderID != "o1" || batches[1].observations[1].OrderID != "o3" {
		t.Fatalf("用户 2 应按提交顺序收到 o1、o3，got %+v", batches[1].observations)
	}
	if batches[1].observations[0].FromStatus != "paid" || batches[1].observations[0].ToStatus != "shipped" {
		t.Fatalf("状态变化必须原样透传，got %+v", batches[1].observations[0])
	}
	if resolver.calls["acc-b"] != 1 {
		t.Fatalf("同账号本批只应解析一次，got %d", resolver.calls["acc-b"])
	}
	if resolver.calls["acc-gone"] != 1 {
		t.Fatalf("不存在账号的结论也应缓存，got %d", resolver.calls["acc-gone"])
	}
	if resolver.calls[""] != 0 {
		t.Fatalf("空账号不得触发归属查询，got %d", resolver.calls[""])
	}
	if !batches[0].hasDeadline || batches[0].errAtCall != nil {
		t.Fatalf("运行上下文必须带独立超时且调用时刻未取消，deadline=%v has=%v err=%v", batches[0].deadline, batches[0].hasDeadline, batches[0].errAtCall)
	}
}

// TestDispatchCommittedOrderChangesSkipsResolverErrorsAndContinues 验证普通归属查询失败只跳过该单，不影响其余订单。
// 连接抖动属于可降级故障，绝不能让整批对账观测丢失；同时不得把失败账号缓存成「无归属」。
func TestDispatchCommittedOrderChangesSkipsResolverErrorsAndContinues(t *testing.T) {
	// resolver 预置一个查询失败账号与一个正常账号。
	resolver := &adapterReconcileOwnerResolver{
		owners: map[string]int64{"acc-ok": 1},
		errs:   map[string]error{"acc-bad": errors.New("归属查询连接中断")},
		calls:  map[string]int{},
	}
	// batches 按调用顺序记录每次观察者分派。
	batches := make([]adapterReconcileObservationBatch, 0)
	// observer 只记录分派事实。
	observer := func(ctx context.Context, userID int64, changes []resaleapp.OrderStatusObservation) {
		batches = append(batches, adapterReconcileRecordBatch(ctx, userID, changes))
	}
	// changes 含两次失败账号与一次正常账号，验证失败不缓存且正常单继续处理。
	changes := []db.OrderStatusChange{
		{OrderID: "o1", CookieID: "acc-bad", FromStatus: "paid", ToStatus: "shipped"},
		{OrderID: "o2", CookieID: "acc-ok", FromStatus: "paid", ToStatus: "shipped"},
		{OrderID: "o3", CookieID: "acc-bad", FromStatus: "shipped", ToStatus: "done"},
	}
	dispatchCommittedOrderChanges(context.Background(), resolver, adapterReconcileQuietLogger(), observer, changes)
	if len(batches) != 1 || batches[0].userID != 1 || len(batches[0].observations) != 1 || batches[0].observations[0].OrderID != "o2" {
		t.Fatalf("失败账号应跳过且正常单继续，got %+v", batches)
	}
	if resolver.calls["acc-bad"] != 2 {
		t.Fatalf("普通查询失败不得缓存为无归属，应重试解析，got %d", resolver.calls["acc-bad"])
	}
}

// TestDispatchCommittedOrderChangesStopsBatchWhenRunContextExpires 验证运行上下文到期后立即终止本批。
// 独立超时是提交后同步路径的硬预算，到期后继续解析只会拖长订单写入方的等待。
func TestDispatchCommittedOrderChangesStopsBatchWhenRunContextExpires(t *testing.T) {
	// resolver 等到运行上下文到期才返回错误，确定性触发终止分支。
	resolver := &adapterReconcileExpiringResolver{}
	// called 记录被分派的用户；到期后不应有任何分派。
	called := make([]int64, 0)
	// observer 只记录被调用的用户。
	observer := func(ctx context.Context, userID int64, changes []resaleapp.OrderStatusObservation) {
		called = append(called, userID)
	}
	// changes 首单触发超时，次单用于验证不再继续解析。
	changes := []db.OrderStatusChange{
		{OrderID: "o1", CookieID: "acc-slow", FromStatus: "paid", ToStatus: "shipped"},
		{OrderID: "o2", CookieID: "acc-next", FromStatus: "paid", ToStatus: "shipped"},
	}
	dispatchCommittedOrderChanges(context.Background(), resolver, adapterReconcileQuietLogger(), observer, changes)
	if len(called) != 0 {
		t.Fatalf("运行上下文到期后不得分派，got %+v", called)
	}
	if len(resolver.seen) != 1 || resolver.seen[0] != "acc-slow" {
		t.Fatalf("到期后必须终止本批，不再解析后续账号，got %+v", resolver.seen)
	}
}

// TestDispatchCommittedOrderChangesDetachesParentCancellation 验证父上下文取消或缺失时仍按独立超时执行。
// 外层提交通知可能携带即将到期的上下文，WithoutCancel 保证对账观测不被连带取消，同时保留确定时间预算。
func TestDispatchCommittedOrderChangesDetachesParentCancellation(t *testing.T) {
	// cancelledCtx、cancel 是已取消的父上下文与其释放函数。
	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	// cases 是「名称、父上下文」组合，覆盖已取消与缺失两种父级。
	cases := []struct {
		// name 是子测试名称。
		name string
		// parent 是传入分派函数的父上下文，允许为 nil。
		parent context.Context
	}{
		{name: "父上下文已取消", parent: cancelledCtx},
		{name: "父上下文缺失", parent: nil},
	}
	// testCase 是当前遍历的父上下文组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// resolver 预置单一归属。
			resolver := &adapterReconcileOwnerResolver{
				owners: map[string]int64{"acc-a": 1},
				errs:   map[string]error{},
				calls:  map[string]int{},
			}
			// batches 记录观察者收到的运行上下文。
			batches := make([]adapterReconcileObservationBatch, 0)
			// observer 只记录分派事实。
			observer := func(ctx context.Context, userID int64, changes []resaleapp.OrderStatusObservation) {
				batches = append(batches, adapterReconcileRecordBatch(ctx, userID, changes))
			}
			// changes 是单条已提交状态变化。
			changes := []db.OrderStatusChange{{OrderID: "o1", CookieID: "acc-a", FromStatus: "paid", ToStatus: "shipped"}}
			dispatchCommittedOrderChanges(testCase.parent, resolver, adapterReconcileQuietLogger(), observer, changes)
			if len(batches) != 1 {
				t.Fatalf("父级取消或缺失不得阻断分派，got %d 批", len(batches))
			}
			if !batches[0].hasDeadline || batches[0].errAtCall != nil {
				t.Fatalf("运行上下文必须脱离父级取消并带独立超时，has=%v err=%v", batches[0].hasDeadline, batches[0].errAtCall)
			}
			// remaining 是调用时刻运行上下文的剩余预算，必须落在独立超时窗口内。
			remaining := time.Until(batches[0].deadline)
			if remaining <= 0 || remaining > resaleReconcileObserverTimeout {
				t.Fatalf("独立超时预算异常，remaining=%v", remaining)
			}
		})
	}
}

// TestDispatchCommittedOrderChangesIsolatesObserverPanic 验证单个用户观察者 panic 不影响其余用户且不外抛。
// 订单写入已经提交，回调异常绝不能回抛给写入方，也不能让后续用户的对账观测丢失。
func TestDispatchCommittedOrderChangesIsolatesObserverPanic(t *testing.T) {
	// resolver 预置两个用户，调用顺序为升序。
	resolver := &adapterReconcileOwnerResolver{
		owners: map[string]int64{"acc-1": 1, "acc-2": 2},
		errs:   map[string]error{},
		calls:  map[string]int{},
	}
	// called 按顺序记录成功进入观察者的用户。
	called := make([]int64, 0)
	// observer 在用户 1 上 panic，用于验证隔离后用户 2 仍被调用。
	observer := func(ctx context.Context, userID int64, changes []resaleapp.OrderStatusObservation) {
		called = append(called, userID)
		if userID == 1 {
			panic("对账观察者异常")
		}
	}
	// changes 是两个用户各一条状态变化。
	changes := []db.OrderStatusChange{
		{OrderID: "o1", CookieID: "acc-1", FromStatus: "paid", ToStatus: "shipped"},
		{OrderID: "o2", CookieID: "acc-2", FromStatus: "paid", ToStatus: "shipped"},
	}
	dispatchCommittedOrderChanges(context.Background(), resolver, adapterReconcileQuietLogger(), observer, changes)
	if len(called) != 2 || called[0] != 1 || called[1] != 2 {
		t.Fatalf("用户 1 panic 后用户 2 必须继续处理，got %+v", called)
	}
}

// TestDispatchCommittedOrderChangesNoopInputs 验证缺失替身、缺失观察者、空批次与缺失日志器时安全返回。
// 这些是启动期装配不完整或本批无状态变化的正常路径，不得 panic 也不得触发任何归属查询。
func TestDispatchCommittedOrderChangesNoopInputs(t *testing.T) {
	// resolver 是可用替身，用于确认无输入时不产生任何解析调用。
	resolver := &adapterReconcileOwnerResolver{
		owners: map[string]int64{"acc-a": 1},
		errs:   map[string]error{},
		calls:  map[string]int{},
	}
	// observer 记录是否被调用；本测试期望始终不被调用。
	called := false
	// observerFn 只标记被调用事实。
	observerFn := func(ctx context.Context, userID int64, changes []resaleapp.OrderStatusObservation) {
		called = true
	}
	// changes 是单条有效状态变化，供缺失替身/观察者用例复用。
	changes := []db.OrderStatusChange{{OrderID: "o1", CookieID: "acc-a", FromStatus: "paid", ToStatus: "shipped"}}
	dispatchCommittedOrderChanges(context.Background(), nil, adapterReconcileQuietLogger(), observerFn, changes)
	dispatchCommittedOrderChanges(context.Background(), resolver, adapterReconcileQuietLogger(), nil, changes)
	dispatchCommittedOrderChanges(context.Background(), resolver, adapterReconcileQuietLogger(), observerFn, nil)
	dispatchCommittedOrderChanges(context.Background(), resolver, nil, observerFn, nil)
	if called {
		t.Fatal("缺失替身、缺失观察者或空批次都不得分派")
	}
	if len(resolver.calls) != 0 {
		t.Fatalf("无有效输入时不得触发归属查询，got %+v", resolver.calls)
	}
}

// TestInstallOrderStatusObserverGuards 验证装配不完整或 observer 缺失时不安装任何钩子。
// 无法解析归属的回调只会带来跨用户风险，因此宁可完全不安装，也不安装一个半可用的钩子。
func TestInstallOrderStatusObserverGuards(t *testing.T) {
	// observer 是有效回调，用于缺失装配用例。
	observer := func(ctx context.Context, userID int64, changes []resaleapp.OrderStatusObservation) {}
	// nilDeps 是空指针依赖，安装必须安全返回。
	var nilDeps *ResaleDependencies
	nilDeps.InstallOrderStatusObserver(observer)
	// emptyDeps 是缺少数据库入口的依赖。
	emptyDeps := &ResaleDependencies{}
	emptyDeps.InstallOrderStatusObserver(observer)
	// noOrdersDeps 是缺少订单仓储的依赖。
	noOrdersDeps := &ResaleDependencies{store: &db.Store{}}
	noOrdersDeps.InstallOrderStatusObserver(observer)
	// noCookiesStore 是只装配订单仓储、缺少账号仓储的数据库入口。
	noCookiesStore := &db.Store{Orders: &db.Orders{}}
	// noCookiesDeps 是缺少账号仓储的依赖；无法解析归属时不得安装。
	noCookiesDeps := &ResaleDependencies{store: noCookiesStore}
	noCookiesDeps.InstallOrderStatusObserver(observer)
	if noCookiesStore.Orders.AfterCommit != nil {
		t.Fatal("缺少账号仓储时不得安装钩子")
	}
	// store、cleanup 是临时 SQLite 入口与释放函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// deps、depsErr 保存有效依赖与构造失败原因。
	deps, depsErr := NewResaleDependencies(store)
	if depsErr != nil {
		t.Fatalf("构造转卖依赖失败: %v", depsErr)
	}
	deps.InstallOrderStatusObserver(nil)
	if store.Orders.AfterCommit != nil {
		t.Fatal("observer 为 nil 时不得安装钩子")
	}
}

// TestInstallOrderStatusObserverBridgesCommittedChanges 验证安装后真实账号归属被正确解析并按用户分组。
// 这是提交后对账观测的端到端桥接：钩子必须用数据库真实归属，未知账号与空账号一律跳过。
func TestInstallOrderStatusObserverBridgesCommittedChanges(t *testing.T) {
	// store、cleanup 是临时 SQLite 入口与释放函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// admin、adminErr 保存夹具预置用户与读取失败原因。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatalf("读取夹具用户失败: %v", adminErr)
	}
	// otherCreateErr 保存第二用户创建失败原因。
	if _, otherCreateErr := store.Users.Create(ctx, "user2", "u2@e.com", "pw"); otherCreateErr != nil {
		t.Fatalf("创建第二用户失败: %v", otherCreateErr)
	}
	// other、otherErr 保存第二用户与读取失败原因。
	other, otherErr := store.Users.GetByUsername(ctx, "user2")
	if otherErr != nil {
		t.Fatalf("读取第二用户失败: %v", otherErr)
	}
	adapterSeedOwnedCookie(t, store, "acc-u1", admin.ID)
	adapterSeedOwnedCookie(t, store, "acc-u2", other.ID)
	// deps、depsErr 保存有效依赖与构造失败原因。
	deps, depsErr := NewResaleDependencies(store)
	if depsErr != nil {
		t.Fatalf("构造转卖依赖失败: %v", depsErr)
	}
	// batches 按调用顺序记录每次分派。
	batches := make([]adapterReconcileObservationBatch, 0)
	// observer 只记录分派事实。
	observer := func(ctx context.Context, userID int64, changes []resaleapp.OrderStatusObservation) {
		batches = append(batches, adapterReconcileRecordBatch(ctx, userID, changes))
	}
	deps.InstallOrderStatusObserver(observer)
	if store.Orders.AfterCommit == nil {
		t.Fatal("有效装配应安装提交后钩子")
	}
	// changes 含两个真实账号、一个未知账号与一个空账号。
	changes := []db.OrderStatusChange{
		{OrderID: "o1", CookieID: "acc-u2", FromStatus: "paid", ToStatus: "shipped"},
		{OrderID: "o2", CookieID: "acc-u1", FromStatus: "paid", ToStatus: "shipped"},
		{OrderID: "o3", CookieID: "acc-unknown", FromStatus: "paid", ToStatus: "shipped"},
		{OrderID: "o4", CookieID: "", FromStatus: "paid", ToStatus: "shipped"},
	}
	store.Orders.AfterCommit(ctx, changes)
	if len(batches) != 2 {
		t.Fatalf("应只向两个真实归属用户分派，got %+v", batches)
	}
	if batches[0].userID != admin.ID || batches[1].userID != other.ID {
		t.Fatalf("用户必须按主键升序调用，got %d、%d", batches[0].userID, batches[1].userID)
	}
	if len(batches[0].observations) != 1 || batches[0].observations[0].OrderID != "o2" {
		t.Fatalf("用户 1 应只收到自己的 o2，got %+v", batches[0].observations)
	}
	if len(batches[1].observations) != 1 || batches[1].observations[0].OrderID != "o1" {
		t.Fatalf("用户 2 应只收到自己的 o1，got %+v", batches[1].observations)
	}
}

// adapterReconcileNotifyRepository 是通知窄仓储替身，只记录入队事实，其余方法返回零值。
// 它让测试无需启动 outbox worker 或访问外部渠道即可验证提醒类别与幂等键。
type adapterReconcileNotifyRepository struct {
	// channels 是账号绑定的通知渠道，订阅配置由用例指定。
	channels []db.NotificationChannel
	// enqueued 记录每次入队的 outbox 记录。
	enqueued []db.NotificationOutboxInput
	// enqueueErr 预置入队失败原因，用于验证通知失败不外抛。
	enqueueErr error
}

// AccountChannels 返回预置渠道，模拟账号已绑定的通知渠道。
func (f *adapterReconcileNotifyRepository) AccountChannels(ctx context.Context, cookieID string) ([]db.NotificationChannel, error) {
	return f.channels, nil
}

// EnqueueOutbox 记录待发送记录并返回预置错误，模拟持久化成功或失败。
func (f *adapterReconcileNotifyRepository) EnqueueOutbox(ctx context.Context, messages []db.NotificationOutboxInput) error {
	f.enqueued = append(f.enqueued, messages...)
	return f.enqueueErr
}

// ClaimOutbox 是替身占位实现，本测试不启动 worker，恒返回空批次。
func (f *adapterReconcileNotifyRepository) ClaimOutbox(ctx context.Context, workerToken string, now time.Time, limit int) ([]db.NotificationOutboxMessage, error) {
	return nil, nil
}

// GetChannel 是替身占位实现，本测试不读取渠道完整配置，恒返回 nil。
func (f *adapterReconcileNotifyRepository) GetChannel(ctx context.Context, channelID int64) (*db.NotificationChannel, error) {
	return nil, nil
}

// CompleteOutbox 是替身占位实现，本测试不确认发送完成，恒返回 false。
func (f *adapterReconcileNotifyRepository) CompleteOutbox(ctx context.Context, messageID int64, workerToken string) (bool, error) {
	return false, nil
}

// MarkOutboxUncertain 是替身占位实现，本测试不隔离不确定消息，恒返回 false。
func (f *adapterReconcileNotifyRepository) MarkOutboxUncertain(ctx context.Context, messageID int64, workerToken, lastError string) (bool, error) {
	return false, nil
}

// RetryOutbox 是替身占位实现，本测试不写重试状态，恒返回 false。
func (f *adapterReconcileNotifyRepository) RetryOutbox(ctx context.Context, messageID int64, workerToken, lastError string, nextAttemptAt int64, permanent bool) (bool, error) {
	return false, nil
}

// GetSetting 是替身占位实现，本测试不读取系统设置，恒返回空串。
func (f *adapterReconcileNotifyRepository) GetSetting(ctx context.Context, key string) (string, error) {
	return "", nil
}

// TestResaleReconcileNotifierDegradesWhenMissing 验证通知器未接入时提醒静默降级。
// 提醒是可降级旁路，绝不能因为缺少通知能力而阻断对账待办创建。
func TestResaleReconcileNotifierDegradesWhenMissing(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// notification 是一条有效提醒事实。
	notification := resaleapp.ReconcileNotification{CookieID: "cid", OrderID: "order-1", ItemID: "item-1", Action: "自动成交核对", Reason: "金额与采购单不一致", IdempotencyKey: "reconcile:1"}
	// nilAdapter 是空指针适配器，调用必须安全返回 nil。
	var nilAdapter *ResaleReconcileNotifier
	// nilErr 是空指针适配器的提醒返回错误，必须为 nil。
	if err := nilAdapter.NotifyReconcileCase(ctx, notification); err != nil {
		t.Fatalf("空指针适配器应返回 nil，got %v", err)
	}
	// emptyAdapter 是内部通知器缺失的适配器。
	emptyAdapter := NewResaleReconcileNotifier(nil)
	// emptyErr 是内部通知器缺失时的提醒返回错误，必须为 nil。
	if err := emptyAdapter.NotifyReconcileCase(ctx, notification); err != nil {
		t.Fatalf("内部通知器缺失应返回 nil，got %v", err)
	}
}

// TestResaleReconcileNotifierEnqueuesManualIntervention 验证提醒以人工处理类别入队并原样保留幂等键。
// 同时覆盖只订阅原「付款后自动化」类别的渠道仍能兼容收到提醒，且入队失败不外抛。
func TestResaleReconcileNotifierEnqueuesManualIntervention(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// notification 是一条有效提醒事实，幂等键由待办主键派生。
	notification := resaleapp.ReconcileNotification{CookieID: "cid", OrderID: "order-1", ItemID: "item-1", Action: "自动成交核对", Reason: "金额与采购单不一致", IdempotencyKey: "reconcile:1"}
	// cases 是「名称、渠道订阅配置、是否预置入队失败」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// eventTypes 是渠道订阅配置原文。
		eventTypes string
		// enqueueErr 是预置的入队失败原因，nil 表示入队成功。
		enqueueErr error
		// wantEnqueued 是期望的入队记录条数。
		wantEnqueued int
	}{
		{name: "订阅人工处理类别", eventTypes: `["manual_intervention_required"]`, wantEnqueued: 1},
		{name: "兼容原付款自动化订阅", eventTypes: `["automation_order_paid"]`, wantEnqueued: 1},
		{name: "未订阅任何相关类别", eventTypes: `["account_alert"]`, wantEnqueued: 0},
		{name: "入队失败不外抛", eventTypes: `["manual_intervention_required"]`, enqueueErr: errors.New("outbox 写入失败"), wantEnqueued: 1},
	}
	// testCase 是当前遍历的订阅组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// repository 是预置单一渠道的通知仓储替身。
			repository := &adapterReconcileNotifyRepository{
				channels:   []db.NotificationChannel{{ID: 9, Name: "测试渠道", Type: "webhook", Config: "{}", EventTypes: testCase.eventTypes, UserID: 1}},
				enqueueErr: testCase.enqueueErr,
			}
			// adapter 是被测通知适配器。
			adapter := NewResaleReconcileNotifier(notify.NewWithRepository("cid", repository, adapterReconcileQuietLogger()))
			// err 是提醒调用返回的错误；可降级失败必须为 nil。
			err := adapter.NotifyReconcileCase(ctx, notification)
			if err != nil {
				t.Fatalf("提醒失败必须降级为 nil，got %v", err)
			}
			if len(repository.enqueued) != testCase.wantEnqueued {
				t.Fatalf("入队条数不符，got %d want %d", len(repository.enqueued), testCase.wantEnqueued)
			}
			if testCase.wantEnqueued == 0 {
				return
			}
			// message 是唯一入队记录，用于核对类别、渠道与幂等键。
			message := repository.enqueued[0]
			if message.EventType != notify.EventManualInterventionRequired {
				t.Fatalf("提醒必须使用人工处理独立类别，got %q", message.EventType)
			}
			if message.IdempotencyKey != notification.IdempotencyKey || message.ChannelID != 9 {
				t.Fatalf("幂等键与渠道必须原样保留，got %+v", message)
			}
		})
	}
}

// TestResaleReconcileNotifierWithStoreNoChannels 验证真实通知器在没有绑定渠道时安全返回。
// 这是默认部署形态：用户尚未配置任何通知渠道，提醒不得 panic 也不得阻断待办创建。
func TestResaleReconcileNotifierWithStoreNoChannels(t *testing.T) {
	// store、cleanup 是临时 SQLite 入口与释放函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// adapter 是接入真实通知器但没有绑定渠道的适配器。
	adapter := NewResaleReconcileNotifier(notify.New("cid", store, nil))
	// notification 是一条有效提醒事实。
	notification := resaleapp.ReconcileNotification{CookieID: "cid", OrderID: "order-1", ItemID: "item-1", Action: "自动成交核对", Reason: "金额与采购单不一致", IdempotencyKey: "reconcile:1"}
	// noChannelErr 是无绑定渠道时的提醒返回错误，必须为 nil。
	if err := adapter.NotifyReconcileCase(context.Background(), notification); err != nil {
		t.Fatalf("无渠道时提醒应返回 nil，got %v", err)
	}
}
