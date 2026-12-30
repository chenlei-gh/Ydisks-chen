package resale

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
)

// reconcileTestNowUnix 是对账测试使用的固定 Unix 秒，保证待办时间断言确定。
const reconcileTestNowUnix = int64(123456)

// fakeReconcileCaseStore 是内存版人工待办仓储，支持未结案去重与并发创建结果模拟。
type fakeReconcileCaseStore struct {
	// records 按主键保存已创建或预置的待办。
	records map[int64]ReconcileCase
	// nextID 是下一条实际创建待办使用的主键。
	nextID int64
	// getErr、pendingErr、createErr、listErr、updateErr 分别模拟五类仓储故障。
	getErr, pendingErr, createErr, listErr, updateErr error
	// pendingCase 是未结案查询命中时返回的预置待办。
	pendingCase ReconcileCase
	// pendingFound 表示未结案查询是否命中 pendingCase。
	pendingFound bool
	// createDuplicate 表示创建因并发唯一约束冲突而返回 created=false。
	createDuplicate bool
	// listRows 是列表查询预置结果；nil 用于验证服务归一为空切片。
	listRows []ReconcileCase
	// getCalls、pendingCalls、createCalls、listCalls、updateCalls 分别记录五个方法的调用次数。
	getCalls, pendingCalls, createCalls, listCalls, updateCalls int
	// lastActiveKey 是最近一次未结案查询收到的去重键。
	lastActiveKey string
	// lastListStatus、lastListLimit 是最近一次列表查询收到的状态与条数上限。
	lastListStatus string
	lastListLimit  int
	// lastUpdateTarget、lastUpdateNow 是最近一次状态更新收到的目标状态与 Unix 秒。
	lastUpdateTarget string
	lastUpdateNow    int64
}

// newFakeReconcileCaseStore 创建空待办仓储，首个主键从 1 开始。
func newFakeReconcileCaseStore() *fakeReconcileCaseStore {
	return &fakeReconcileCaseStore{records: map[int64]ReconcileCase{}, nextID: 1}
}

// GetReconcileCase 按主键读取预置待办；不存在时返回统一未找到哨兵。
func (f *fakeReconcileCaseStore) GetReconcileCase(_ context.Context, _, id int64) (ReconcileCase, error) {
	f.getCalls++
	if f.getErr != nil {
		return ReconcileCase{}, f.getErr
	}
	// saved、ok 保存预置待办及是否命中。
	saved, ok := f.records[id]
	if !ok {
		return ReconcileCase{}, ErrReconcileCaseNotFound
	}
	return saved, nil
}

// GetPendingByActiveKey 返回预置未结案待办；activeKey 记录下来供去重键断言。
func (f *fakeReconcileCaseStore) GetPendingByActiveKey(_ context.Context, _ int64, activeKey string) (ReconcileCase, error) {
	f.pendingCalls++
	f.lastActiveKey = activeKey
	if f.pendingErr != nil {
		return ReconcileCase{}, f.pendingErr
	}
	if !f.pendingFound {
		return ReconcileCase{}, ErrReconcileCaseNotFound
	}
	return f.pendingCase, nil
}

// CreateReconcileCase 保存新待办并返回 created=true，或按预置模拟并发冲突而不创建。
func (f *fakeReconcileCaseStore) CreateReconcileCase(_ context.Context, c ReconcileCase) (ReconcileCase, bool, error) {
	f.createCalls++
	if f.createErr != nil {
		return ReconcileCase{}, false, f.createErr
	}
	if f.createDuplicate {
		return f.pendingCase, false, nil
	}
	c.ID = f.nextID
	f.nextID++
	f.records[c.ID] = c
	return c, true, nil
}

// ListReconcileCases 返回预置列表，并记录服务传入的状态过滤与硬上限。
func (f *fakeReconcileCaseStore) ListReconcileCases(_ context.Context, _ int64, status string, limit int) ([]ReconcileCase, error) {
	f.listCalls++
	f.lastListStatus = status
	f.lastListLimit = limit
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.listRows, nil
}

// UpdateReconcileCaseStatus 更新预置待办状态与时间；不存在时返回统一未找到哨兵。
func (f *fakeReconcileCaseStore) UpdateReconcileCaseStatus(_ context.Context, _, id int64, status string, nowUnix int64) (ReconcileCase, error) {
	f.updateCalls++
	f.lastUpdateTarget = status
	f.lastUpdateNow = nowUnix
	if f.updateErr != nil {
		return ReconcileCase{}, f.updateErr
	}
	// saved、ok 保存预置待办及是否命中。
	saved, ok := f.records[id]
	if !ok {
		return ReconcileCase{}, ErrReconcileCaseNotFound
	}
	saved.Status = status
	saved.UpdatedAtUnix = nowUnix
	f.records[id] = saved
	return saved, nil
}

// fakeReconcileOrderReader 是内存版订单读取端口，分别记录销售单与候选订单查询。
type fakeReconcileOrderReader struct {
	// sale、saleErr 是 GetByOrderID 的预置销售单与故障。
	sale    Sale
	saleErr error
	// candidate、candidateErr 是 GetCandidateOrder 的预置候选与故障。
	candidate    SaleCandidate
	candidateErr error
	// getByOrderCalls、getCandidateCalls 分别记录两个读取方法的调用次数。
	getByOrderCalls, getCandidateCalls int
	// getByOrderIDs、candidateOrderIDs 按调用顺序记录订单标识。
	getByOrderIDs, candidateOrderIDs []string
}

// GetCandidateOrder 返回预置候选订单，并记录本次读取的订单标识。
func (f *fakeReconcileOrderReader) GetCandidateOrder(_ context.Context, _ int64, orderID string) (SaleCandidate, error) {
	f.getCandidateCalls++
	f.candidateOrderIDs = append(f.candidateOrderIDs, orderID)
	if f.candidateErr != nil {
		return SaleCandidate{}, f.candidateErr
	}
	return f.candidate, nil
}

// GetByOrderID 返回预置销售单，并记录本次读取的订单标识。
func (f *fakeReconcileOrderReader) GetByOrderID(_ context.Context, _ int64, orderID string) (Sale, error) {
	f.getByOrderCalls++
	f.getByOrderIDs = append(f.getByOrderIDs, orderID)
	if f.saleErr != nil {
		return Sale{}, f.saleErr
	}
	return f.sale, nil
}

// fakeReconcileListedLookup 是内存版在售采购单查询端口。
type fakeReconcileListedLookup struct {
	// purchaseIDs 是预置在售采购单主键，长度决定零条、唯一或歧义分支。
	purchaseIDs []int64
	// err 模拟在售候选读取故障。
	err error
	// calls 记录查询次数。
	calls int
	// gotCookieID、gotItemID 记录最近一次查询的账号与商品连接键。
	gotCookieID, gotItemID string
	// gotLimit 记录最近一次查询收到的候选条数上限。
	gotLimit int
}

// ListListedPurchaseIDs 返回预置主键并记录连接键与上限；ctx 与 userID 由真实实现负责取消和归属隔离。
func (f *fakeReconcileListedLookup) ListListedPurchaseIDs(_ context.Context, _ int64, cookieID, itemID string, limit int) ([]int64, error) {
	f.calls++
	f.gotCookieID = cookieID
	f.gotItemID = itemID
	f.gotLimit = limit
	if f.err != nil {
		return nil, f.err
	}
	return f.purchaseIDs, nil
}

// fakeReconcileSettingsStore 是内存版自动对账开关仓储。
type fakeReconcileSettingsStore struct {
	// value 是当前设置原始值。
	value string
	// getErr、setErr 分别模拟读取与保存故障。
	getErr, setErr error
	// getCalls、setCalls 分别记录读取与保存次数。
	getCalls, setCalls int
	// gotKey 记录最近一次访问的设置键。
	gotKey string
	// setValue 记录最近一次成功保存的原始值。
	setValue string
}

// GetReconcileSetting 返回当前原始设置值，并记录访问键。
func (f *fakeReconcileSettingsStore) GetReconcileSetting(_ context.Context, _ int64, key string) (string, error) {
	f.getCalls++
	f.gotKey = key
	if f.getErr != nil {
		return "", f.getErr
	}
	return f.value, nil
}

// SetReconcileSetting 保存原始设置值；注入故障时不改变当前值。
func (f *fakeReconcileSettingsStore) SetReconcileSetting(_ context.Context, _ int64, key, value string) error {
	f.setCalls++
	f.gotKey = key
	if f.setErr != nil {
		return f.setErr
	}
	f.value = value
	f.setValue = value
	return nil
}

// fakeReconcileSaleRegistrar 是内存版成交登记端口，记录采购单与登记输入。
type fakeReconcileSaleRegistrar struct {
	// err 模拟成交登记结果。
	err error
	// calls 记录登记次数。
	calls int
	// purchaseIDs 按调用顺序记录目标采购单主键。
	purchaseIDs []int64
	// inputs 按调用顺序记录销售单登记输入。
	inputs []Sale
}

// RegisterSale 返回预置结果；成功时只返回最小销售单，调用方无需使用其字段。
func (f *fakeReconcileSaleRegistrar) RegisterSale(_ context.Context, _, purchaseID int64, input Sale) (Sale, error) {
	f.calls++
	f.purchaseIDs = append(f.purchaseIDs, purchaseID)
	f.inputs = append(f.inputs, input)
	if f.err != nil {
		return Sale{}, f.err
	}
	return Sale{ID: 1, OrderID: input.OrderID, PurchaseID: purchaseID}, nil
}

// fakeReconcileNotifier 是内存版对账通知端口。
type fakeReconcileNotifier struct {
	// err 模拟通知渠道故障。
	err error
	// notifications 按调用顺序保存通知内容。
	notifications []ReconcileNotification
}

// NotifyReconcileCase 记录通知并返回预置故障，便于验证通知失败不影响待办。
func (f *fakeReconcileNotifier) NotifyReconcileCase(_ context.Context, n ReconcileNotification) error {
	f.notifications = append(f.notifications, n)
	if f.err != nil {
		return f.err
	}
	return nil
}

// reconcileTestFixture 聚合对账服务与全部内存依赖。
type reconcileTestFixture struct {
	// service 是待测对账服务。
	service *ReconcileService
	// cases 是人工待办仓储。
	cases *fakeReconcileCaseStore
	// orders 是订单与销售单读取端口。
	orders *fakeReconcileOrderReader
	// listed 是在售采购单查询端口。
	listed *fakeReconcileListedLookup
	// settings 是用户开关仓储。
	settings *fakeReconcileSettingsStore
	// sales 是成交登记端口。
	sales *fakeReconcileSaleRegistrar
	// notifier 是人工核对通知端口。
	notifier *fakeReconcileNotifier
}

// newReconcileTestFixture 构造默认开启、唯一在售、金额数量合法的自动成交成功夹具。
func newReconcileTestFixture(t *testing.T) reconcileTestFixture {
	t.Helper()
	// cases 是记录待办去重、创建与状态更新的内存仓储。
	cases := newFakeReconcileCaseStore()
	// orders 预置未登记销售单与合法单件候选订单，并记录本地事实读取顺序。
	orders := &fakeReconcileOrderReader{
		saleErr:   ErrSaleNotFound,
		candidate: SaleCandidate{CookieID: "cookie-1", ItemID: "item-1", Quantity: "1", AmountCents: 1000, AmountValid: true},
	}
	// listed 默认只返回采购单 11，使正常订单能够唯一匹配并自动登记。
	listed := &fakeReconcileListedLookup{purchaseIDs: []int64{11}}
	// settings 默认开启自动对账，单个用例可改为关闭或注入读取故障。
	settings := &fakeReconcileSettingsStore{value: "true"}
	// sales 记录成交登记次数、目标采购单与输入，默认返回成功。
	sales := &fakeReconcileSaleRegistrar{}
	// notifier 收集首次人工待办通知，默认通知成功。
	notifier := &fakeReconcileNotifier{}
	// logger 丢弃预期告警，避免批量故障分支测试污染测试输出。
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	// service、err 保存服务与构造失败原因；固定时钟保证待办时间可断言。
	service, err := NewReconcileService(cases, orders, listed, settings, sales, notifier, func() int64 { return reconcileTestNowUnix }, logger)
	if err != nil {
		t.Fatalf("NewReconcileService: %v", err)
	}
	return reconcileTestFixture{service: service, cases: cases, orders: orders, listed: listed, settings: settings, sales: sales, notifier: notifier}
}

// reconcileAutoObservation 返回一笔从 processing 进入待发货的默认订单事实。
func reconcileAutoObservation() []OrderStatusObservation {
	return []OrderStatusObservation{{OrderID: "order-1", FromStatus: "processing", ToStatus: "pending_ship"}}
}

// reconcileConstructorPorts 聚合构造器必需接口，便于逐项注入真正的 nil 接口。
type reconcileConstructorPorts struct {
	// cases 是人工待办端口。
	cases ReconcileCaseStore
	// orders 是订单读取端口。
	orders ReconcileOrderReader
	// listed 是在售采购单端口。
	listed ReconcileListedLookup
	// settings 是设置读写端口。
	settings ReconcileSettingsStore
	// sales 是成交登记端口。
	sales ReconcileSaleRegistrar
}

// newReconcileConstructorPorts 返回一组全部有效的构造器依赖。
func newReconcileConstructorPorts() reconcileConstructorPorts {
	return reconcileConstructorPorts{
		cases:  newFakeReconcileCaseStore(),
		orders: &fakeReconcileOrderReader{}, listed: &fakeReconcileListedLookup{},
		settings: &fakeReconcileSettingsStore{}, sales: &fakeReconcileSaleRegistrar{},
	}
}

// TestNewReconcileServiceRejectsNilRequiredPorts 验证五个必需端口任一为 nil 都构造失败。
func TestNewReconcileServiceRejectsNilRequiredPorts(t *testing.T) {
	// nilPorts 是五个必需端口字段名，逐项置空可避免 typed-nil 绕过接口判空。
	nilPorts := []string{"cases", "orders", "listed", "settings", "sales"}
	// nilPort 是当前要置空的依赖字段名。
	for _, nilPort := range nilPorts {
		// 子测试上下文 t 用于分别报告缺失端口。
		t.Run(nilPort, func(t *testing.T) {
			// ports 是一组新的有效依赖。
			ports := newReconcileConstructorPorts()
			switch nilPort {
			case "cases":
				ports.cases = nil
			case "orders":
				ports.orders = nil
			case "listed":
				ports.listed = nil
			case "settings":
				ports.settings = nil
			case "sales":
				ports.sales = nil
			}
			// service、err 保存构造结果与预期失败原因。
			service, err := NewReconcileService(ports.cases, ports.orders, ports.listed, ports.settings, ports.sales, nil, nil, nil)
			if err == nil || service != nil {
				t.Fatalf("必需端口为空必须失败: service=%v err=%v", service, err)
			}
		})
	}
}

// TestNewReconcileServiceDefaultsAndNilNotifier 验证可选通知、默认时钟与默认日志器可安全工作。
func TestNewReconcileServiceDefaultsAndNilNotifier(t *testing.T) {
	// f 提供完整内存依赖，但本测试显式传入 nil notifier、now 与 logger。
	f := newReconcileTestFixture(t)
	// service、err 保存使用默认可选参数构造的服务与失败原因。
	service, err := NewReconcileService(f.cases, f.orders, f.listed, f.settings, f.sales, nil, nil, nil)
	if err != nil {
		t.Fatalf("NewReconcileService: %v", err)
	}
	f.orders.candidate.Quantity = "2"
	service.ObserveCommittedOrders(context.Background(), 1, reconcileAutoObservation())
	if len(f.cases.records) != 1 {
		t.Fatalf("nil notifier 不得阻止人工待办落库: %+v", f.cases.records)
	}
	// saved 是实际落库待办，默认系统时钟必须写入正 Unix 秒。
	saved := f.cases.records[1]
	if saved.CreatedAtUnix <= 0 || saved.UpdatedAtUnix != saved.CreatedAtUnix {
		t.Fatalf("默认时钟未正确写入待办时间: %+v", saved)
	}
}

// TestReconcileSettingsReadWrite 验证开关读取、显式保存与设置键。
func TestReconcileSettingsReadWrite(t *testing.T) {
	// f 是默认开启的对账夹具。
	f := newReconcileTestFixture(t)
	// enabled、err 保存首次读取结果与失败原因。
	enabled, err := f.service.GetReconcileEnabled(context.Background(), 1)
	if err != nil || !enabled || f.settings.gotKey != reconcileSettingsKey {
		t.Fatalf("开启值必须严格读取为 true: enabled=%v err=%v key=%q", enabled, err, f.settings.gotKey)
	}
	// setErr 保存关闭开关时的写入故障。
	setErr := f.service.SetReconcileEnabled(context.Background(), 1, false)
	if setErr != nil || f.settings.setValue != "false" {
		t.Fatalf("关闭开关必须显式写入 false: value=%q err=%v", f.settings.setValue, setErr)
	}
	// enabled、err 保存关闭后的读取结果。
	enabled, err = f.service.GetReconcileEnabled(context.Background(), 1)
	if err != nil || enabled {
		t.Fatalf("false 不得被读取为开启: enabled=%v err=%v", enabled, err)
	}
	// setErr 保存重新开启开关时的写入故障。
	setErr = f.service.SetReconcileEnabled(context.Background(), 1, true)
	if setErr != nil || f.settings.setValue != "true" {
		t.Fatalf("开启开关必须写入 true: value=%q err=%v", f.settings.setValue, setErr)
	}
}

// TestReconcileSettingsFailuresPropagate 验证开关读写故障均原样返回。
func TestReconcileSettingsFailuresPropagate(t *testing.T) {
	// f 是默认对账夹具。
	f := newReconcileTestFixture(t)
	// readErr 是模拟的设置读取故障。
	readErr := errors.New("模拟对账设置读取失败")
	f.settings.getErr = readErr
	// enabled、err 保存故障下的读取结果。
	enabled, err := f.service.GetReconcileEnabled(context.Background(), 1)
	if enabled || !errors.Is(err, readErr) {
		t.Fatalf("设置读取故障必须原样上抛且返回关闭: enabled=%v err=%v", enabled, err)
	}
	// writeErr 是模拟的设置保存故障。
	writeErr := errors.New("模拟对账设置保存失败")
	f.settings.setErr = writeErr
	// err 保存设置写入故障。
	err = f.service.SetReconcileEnabled(context.Background(), 1, true)
	if !errors.Is(err, writeErr) {
		t.Fatalf("设置写入故障必须原样上抛: %v", err)
	}
}

// TestListReconcileCasesValidatesAndNormalizes 验证状态白名单、默认过滤、查询上限与空切片归一。
func TestListReconcileCasesValidatesAndNormalizes(t *testing.T) {
	// cases 覆盖空过滤与全部四种合法状态。
	cases := []struct {
		// input 是调用方传入的状态过滤。
		input string
		// want 是应传给仓储的状态过滤。
		want string
	}{
		{input: "", want: ReconcileCaseStatusPending},
		{input: ReconcileCaseStatusPending, want: ReconcileCaseStatusPending},
		{input: ReconcileCaseStatusResolved, want: ReconcileCaseStatusResolved},
		{input: ReconcileCaseStatusDismissed, want: ReconcileCaseStatusDismissed},
		{input: "all", want: "all"},
	}
	// testCase 是当前遍历的状态过滤组合。
	for _, testCase := range cases {
		// f 是每个过滤组合独立使用的对账夹具。
		f := newReconcileTestFixture(t)
		// rows、err 保存列表结果与查询失败原因。
		rows, err := f.service.ListReconcileCases(context.Background(), 1, testCase.input)
		if err != nil || rows == nil || len(rows) != 0 {
			t.Fatalf("合法过滤应返回非 nil 空切片: input=%q rows=%+v err=%v", testCase.input, rows, err)
		}
		if f.cases.lastListStatus != testCase.want || f.cases.lastListLimit != 200 {
			t.Fatalf("状态或上限透传异常: status=%q limit=%d", f.cases.lastListStatus, f.cases.lastListLimit)
		}
	}
	// f 用于非法过滤与仓储故障断言。
	f := newReconcileTestFixture(t)
	// invalidErr 保存非法状态过滤的校验错误。
	_, invalidErr := f.service.ListReconcileCases(context.Background(), 1, "unknown")
	// validationErr 用于确认非法过滤会映射为输入校验错误。
	var validationErr *ValidationError
	if !errors.As(invalidErr, &validationErr) || f.cases.listCalls != 0 {
		t.Fatalf("非法过滤必须返回 ValidationError 且不查仓储: err=%v calls=%d", invalidErr, f.cases.listCalls)
	}
	// f.cases.listRows 预置一条非空结果，验证服务不会改写仓储返回的待办内容。
	f.cases.listRows = []ReconcileCase{{ID: 7, Status: ReconcileCaseStatusResolved}}
	// listedRows、listedErr 保存非空列表的透传结果与读取失败原因。
	listedRows, listedErr := f.service.ListReconcileCases(context.Background(), 1, "all")
	if listedErr != nil || len(listedRows) != 1 || listedRows[0].ID != 7 {
		t.Fatalf("非空待办列表必须原样返回: rows=%+v err=%v", listedRows, listedErr)
	}
	// readErr 是模拟的列表仓储故障。
	readErr := errors.New("模拟对账待办列表读取失败")
	f.cases.listErr = readErr
	// err 保存列表查询故障。
	_, err := f.service.ListReconcileCases(context.Background(), 1, "all")
	if !errors.Is(err, readErr) {
		t.Fatalf("列表仓储故障必须原样上抛: %v", err)
	}
}

// TestSetReconcileCaseStatusValidationAndReadErrors 验证状态收口前的输入与读取错误。
func TestSetReconcileCaseStatusValidationAndReadErrors(t *testing.T) {
	// f 是默认对账夹具。
	f := newReconcileTestFixture(t)
	// invalidIDErr 保存非正主键的校验错误。
	_, invalidIDErr := f.service.SetReconcileCaseStatus(context.Background(), 1, 0, ReconcileCaseStatusResolved)
	// invalidTargetErr 保存非法目标状态的校验错误。
	_, invalidTargetErr := f.service.SetReconcileCaseStatus(context.Background(), 1, 1, ReconcileCaseStatusPending)
	// validationErr 用于确认两种错误均为输入校验错误。
	var validationErr *ValidationError
	if !errors.As(invalidIDErr, &validationErr) || !errors.As(invalidTargetErr, &validationErr) || f.cases.getCalls != 0 {
		t.Fatalf("非法主键或目标状态必须在读取前拒绝: id=%v target=%v calls=%d", invalidIDErr, invalidTargetErr, f.cases.getCalls)
	}
	// notFoundErr 保存不存在待办的读取结果。
	_, notFoundErr := f.service.SetReconcileCaseStatus(context.Background(), 1, 99, ReconcileCaseStatusResolved)
	if !errors.Is(notFoundErr, ErrReconcileCaseNotFound) {
		t.Fatalf("未找到哨兵必须保持可识别: %v", notFoundErr)
	}
	// readErr 是模拟的待办读取故障。
	readErr := errors.New("模拟对账待办读取失败")
	f.cases.getErr = readErr
	// err 保存读取故障。
	_, err := f.service.SetReconcileCaseStatus(context.Background(), 1, 1, ReconcileCaseStatusResolved)
	if !errors.Is(err, readErr) {
		t.Fatalf("待办读取故障必须原样上抛: %v", err)
	}
}

// TestSetReconcileCaseStatusIdempotentAndUpdates 验证同状态不更新时间，不同状态按注入时钟收口。
func TestSetReconcileCaseStatusIdempotentAndUpdates(t *testing.T) {
	// f 预置一条已解决待办用于严格幂等断言。
	f := newReconcileTestFixture(t)
	f.cases.records[1] = ReconcileCase{ID: 1, UserID: 1, Status: ReconcileCaseStatusResolved, UpdatedAtUnix: 10}
	// existing、err 保存重复解决后的待办与失败原因。
	existing, err := f.service.SetReconcileCaseStatus(context.Background(), 1, 1, ReconcileCaseStatusResolved)
	if err != nil || existing.UpdatedAtUnix != 10 || f.cases.updateCalls != 0 {
		t.Fatalf("重复设置同状态不得更新时间或写库: existing=%+v err=%v calls=%d", existing, err, f.cases.updateCalls)
	}
	// updated、err 保存改为忽略后的待办与失败原因。
	updated, err := f.service.SetReconcileCaseStatus(context.Background(), 1, 1, ReconcileCaseStatusDismissed)
	if err != nil || updated.Status != ReconcileCaseStatusDismissed || updated.UpdatedAtUnix != reconcileTestNowUnix {
		t.Fatalf("不同目标状态必须按注入时钟更新: updated=%+v err=%v", updated, err)
	}
	if f.cases.lastUpdateTarget != ReconcileCaseStatusDismissed || f.cases.lastUpdateNow != reconcileTestNowUnix {
		t.Fatalf("更新参数透传异常: target=%q now=%d", f.cases.lastUpdateTarget, f.cases.lastUpdateNow)
	}
	// writeErr 是模拟的状态更新故障。
	writeErr := errors.New("模拟对账待办状态更新失败")
	f.cases.updateErr = writeErr
	// err 保存状态更新故障。
	_, err = f.service.SetReconcileCaseStatus(context.Background(), 1, 1, ReconcileCaseStatusResolved)
	if !errors.Is(err, writeErr) {
		t.Fatalf("状态更新故障必须原样上抛: %v", err)
	}
}

// TestMergeReconcileObservations 验证空订单跳过、首条非空原状态、最后新状态、净无变化与升序。
func TestMergeReconcileObservations(t *testing.T) {
	// changes 同时包含空订单、重复订单、净无变化与新建单空原状态。
	changes := []OrderStatusObservation{
		{OrderID: "", FromStatus: "processing", ToStatus: "pending_ship"},
		{OrderID: "order-b", FromStatus: "", ToStatus: "processing"},
		{OrderID: "order-a", FromStatus: "", ToStatus: "pending_ship"},
		{OrderID: "order-c", FromStatus: "pending_ship", ToStatus: "pending_ship"},
		{OrderID: "order-b", FromStatus: "pending_ship", ToStatus: "shipped"},
		{OrderID: "order-b", FromStatus: "completed", ToStatus: "completed"},
	}
	// merged、truncated 保存合并结果与截断标记。
	merged, truncated := mergeReconcileObservations(changes)
	if truncated || len(merged) != 2 || merged[0].OrderID != "order-a" || merged[1].OrderID != "order-b" {
		t.Fatalf("合并结果必须升序且跳过净无变化: merged=%+v truncated=%v", merged, truncated)
	}
	if merged[0].FromStatus != "" || merged[0].ToStatus != "pending_ship" {
		t.Fatalf("新建单空原状态不得被当成净无变化: %+v", merged[0])
	}
	if merged[1].FromStatus != "pending_ship" || merged[1].ToStatus != "completed" {
		t.Fatalf("必须保留首条非空原状态与最后新状态: %+v", merged[1])
	}
}

// TestReconcileObserveCommittedOrdersGuardsFailClosed 验证无效用户、空批、开关故障与关闭均无订单副作用。
func TestReconcileObserveCommittedOrdersGuardsFailClosed(t *testing.T) {
	// f 是默认对账夹具。
	f := newReconcileTestFixture(t)
	f.service.ObserveCommittedOrders(context.Background(), 0, reconcileAutoObservation())
	f.service.ObserveCommittedOrders(context.Background(), 1, nil)
	if f.settings.getCalls != 0 || f.orders.getByOrderCalls != 0 {
		t.Fatalf("无效用户或空批不得读取开关或订单: settings=%d orders=%d", f.settings.getCalls, f.orders.getByOrderCalls)
	}
	// readErr 是模拟的开关读取故障。
	readErr := errors.New("模拟开关读取失败")
	f.settings.getErr = readErr
	f.service.ObserveCommittedOrders(context.Background(), 1, reconcileAutoObservation())
	if f.settings.getCalls != 1 || f.orders.getByOrderCalls != 0 {
		t.Fatalf("开关读取故障必须 fail-closed: settings=%d orders=%d", f.settings.getCalls, f.orders.getByOrderCalls)
	}
	// f 重新构造后验证显式关闭开关。
	f = newReconcileTestFixture(t)
	f.settings.value = "false"
	f.service.ObserveCommittedOrders(context.Background(), 1, reconcileAutoObservation())
	if f.settings.getCalls != 1 || f.orders.getByOrderCalls != 0 || f.sales.calls != 0 {
		t.Fatalf("关闭开关必须零订单副作用: settings=%d orders=%d sales=%d", f.settings.getCalls, f.orders.getByOrderCalls, f.sales.calls)
	}
}
