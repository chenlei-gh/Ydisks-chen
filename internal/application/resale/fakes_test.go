package resale

import (
	"context"
	"errors"
	"sort"
	"sync"
)

// fakePurchaseRepository 是内存版采购台账仓储，用于在不落库的情况下验证服务编排。
type fakePurchaseRepository struct {
	// mu 保护全部字段。
	mu sync.Mutex
	// purchases 按主键保存采购单。
	purchases map[int64]Purchase
	// nextID 是下一个自增主键。
	nextID int64
	// listErr、getErr、createErr、updateErr、deleteErr 分别模拟各方法故障。
	listErr, getErr, createErr, updateErr, deleteErr error
	// gotListStatus 记录最近一次 List 收到的状态过滤值，用于验证 trim 后的传参。
	gotListStatus string
	// updateCalls 记录 Update 被调用的次数，用于确认未通过校验时不会写库。
	updateCalls int
	// createCalls 记录 Create 被调用的次数，用于确认未通过校验时不会写库。
	createCalls int
}

// newFakePurchaseRepository 创建空仓储。
func newFakePurchaseRepository() *fakePurchaseRepository {
	return &fakePurchaseRepository{purchases: map[int64]Purchase{}, nextID: 1}
}

// List 返回用户名下的采购单；status 非空时只返回该状态，排序与数据库实现保持一致。
func (f *fakePurchaseRepository) List(_ context.Context, userID int64, status string) ([]Purchase, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gotListStatus = status
	if f.listErr != nil {
		return nil, f.listErr
	}
	// out 保存命中过滤条件的采购单。
	out := make([]Purchase, 0, len(f.purchases))
	// purchase 是遍历 f.purchases 时的当前元素。
	for _, purchase := range f.purchases {
		if purchase.UserID == userID && (status == "" || purchase.Status == status) {
			out = append(out, purchase)
		}
	}
	// 按买入时间倒序、主键倒序，与数据库 ORDER BY 保持一致。
	sort.Slice(out, func(i, j int) bool {
		if out[i].BoughtAtUnix != out[j].BoughtAtUnix {
			return out[i].BoughtAtUnix > out[j].BoughtAtUnix
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// Get 读取用户名下的单条采购单；不存在或不属于该用户时返回 ErrPurchaseNotFound。
func (f *fakePurchaseRepository) Get(_ context.Context, userID, id int64) (Purchase, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return Purchase{}, f.getErr
	}
	// purchase、ok 保存查询结果及其是否存在。
	purchase, ok := f.purchases[id]
	if !ok || purchase.UserID != userID {
		return Purchase{}, ErrPurchaseNotFound
	}
	return purchase, nil
}

// Create 写入新采购单并返回主键。
func (f *fakePurchaseRepository) Create(_ context.Context, purchase Purchase) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.createCalls++
	if f.createErr != nil {
		return 0, f.createErr
	}
	purchase.ID = f.nextID
	f.nextID++
	f.purchases[purchase.ID] = purchase
	return purchase.ID, nil
}

// Update 覆盖采购单；不存在或不属于该用户时返回 ErrPurchaseNotFound。
func (f *fakePurchaseRepository) Update(_ context.Context, purchase Purchase) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updateCalls++
	if f.updateErr != nil {
		return f.updateErr
	}
	// existing、ok 保存原记录及其是否存在。
	existing, ok := f.purchases[purchase.ID]
	if !ok || existing.UserID != purchase.UserID {
		return ErrPurchaseNotFound
	}
	f.purchases[purchase.ID] = purchase
	return nil
}

// Delete 删除采购单；不存在或不属于该用户时返回 ErrPurchaseNotFound。
func (f *fakePurchaseRepository) Delete(_ context.Context, userID, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deleteErr != nil {
		return f.deleteErr
	}
	// existing、ok 保存原记录及其是否存在。
	existing, ok := f.purchases[id]
	if !ok || existing.UserID != userID {
		return ErrPurchaseNotFound
	}
	delete(f.purchases, id)
	return nil
}

// fakeCostSettingsRepository 是内存版成本参数仓储。
type fakeCostSettingsRepository struct {
	// mu 保护全部字段。
	mu sync.Mutex
	// settings 按用户保存成本参数。
	settings map[int64]CostSettings
	// getErr、upsertErr 分别模拟读取与写入故障。
	getErr, upsertErr error
	// upsertCalls 记录 Upsert 被调用的次数，用于确认未通过校验时不会写库。
	upsertCalls int
}

// newFakeCostSettingsRepository 创建空仓储。
func newFakeCostSettingsRepository() *fakeCostSettingsRepository {
	return &fakeCostSettingsRepository{settings: map[int64]CostSettings{}}
}

// GetCostSettings 读取用户成本参数；从未保存过时返回 ErrCostSettingsNotFound。
func (f *fakeCostSettingsRepository) GetCostSettings(_ context.Context, userID int64) (CostSettings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return CostSettings{}, f.getErr
	}
	// settings、ok 保存查询结果及其是否存在。
	settings, ok := f.settings[userID]
	if !ok {
		return CostSettings{}, ErrCostSettingsNotFound
	}
	return settings, nil
}

// UpsertCostSettings 按用户写入或覆盖成本参数。
func (f *fakeCostSettingsRepository) UpsertCostSettings(_ context.Context, settings CostSettings) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.upsertCalls++
	if f.upsertErr != nil {
		return f.upsertErr
	}
	f.settings[settings.UserID] = settings
	return nil
}

// fakeFloorReader 是内存版底价读取端口。
type fakeFloorReader struct {
	// mu 保护全部字段。
	mu sync.Mutex
	// floors 按「上架账号 + 商品标识」保存冻结底价。
	floors map[string]int64
	// err 非空时所有查询返回该错误。
	err error
	// calls 记录查询次数，用于确认空参数不会触达仓储。
	calls int
}

// newFakeFloorReader 创建空读取端口。
func newFakeFloorReader() *fakeFloorReader {
	return &fakeFloorReader{floors: map[string]int64{}}
}

// floorKey 拼出「上架账号 + 商品标识」的内存键。
func floorKey(cookieID, itemID string) string { return cookieID + "\x00" + itemID }

// FloorByListedItem 返回冻结底价；未命中时返回 ErrNoFloor。
func (f *fakeFloorReader) FloorByListedItem(_ context.Context, cookieID, itemID string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return 0, f.err
	}
	// floorCents、ok 保存查询结果及其是否存在。
	floorCents, ok := f.floors[floorKey(cookieID, itemID)]
	if !ok {
		return 0, ErrNoFloor
	}
	return floorCents, nil
}

// errCostSettingsReadFailed 是模拟成本参数读取故障的固定错误。
var errCostSettingsReadFailed = errors.New("模拟成本参数读取失败")

// fakeSaleRepository 是内存版销售单仓储；候选订单按连接键从内存订单表返回。
type fakeSaleRepository struct {
	// mu 保护全部字段。
	mu sync.Mutex
	// sales 按主键保存销售单。
	sales map[int64]Sale
	// orders 按订单标识保存候选订单事实。
	orders map[string]SaleCandidate
	// nextID 是下一个自增主键。
	nextID int64
	// listErr、getErr、candidatesErr、candidateErr 分别模拟各读取故障。
	listErr, getErr, candidatesErr, candidateErr error
	// candidateCalls 记录候选订单读取次数，用于确认未上架的采购单不会触达仓储。
	candidateCalls int
	// gotCandidateCookieID、gotCandidateItemID 记录最近一次候选查询收到的连接键。
	gotCandidateCookieID, gotCandidateItemID string
}

// newFakeSaleRepository 创建空销售单仓储。
func newFakeSaleRepository() *fakeSaleRepository {
	return &fakeSaleRepository{sales: map[int64]Sale{}, orders: map[string]SaleCandidate{}, nextID: 1}
}

// ListCandidates 按连接键返回候选订单，并按订单标识标记是否已登记过销售单。
func (f *fakeSaleRepository) ListCandidates(_ context.Context, userID int64, cookieID, itemID string) ([]SaleCandidate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.candidateCalls++
	f.gotCandidateCookieID, f.gotCandidateItemID = cookieID, itemID
	if f.candidatesErr != nil {
		return nil, f.candidatesErr
	}
	// out 保存命中连接键的候选订单。
	out := make([]SaleCandidate, 0, len(f.orders))
	// candidate 是遍历 f.orders 时的当前元素。
	for _, candidate := range f.orders {
		if candidate.CookieID != cookieID || candidate.ItemID != itemID {
			continue
		}
		candidate.AlreadyRegistered = f.registeredByOrderLocked(userID, candidate.OrderID)
		out = append(out, candidate)
	}
	// 按订单标识倒序，保证测试断言有稳定次序。
	sort.Slice(out, func(left, right int) bool { return out[left].OrderID > out[right].OrderID })
	return out, nil
}

// GetCandidateOrder 读取单条订单事实；不存在时返回 ErrOrderNotFound。
func (f *fakeSaleRepository) GetCandidateOrder(_ context.Context, _ int64, orderID string) (SaleCandidate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.candidateErr != nil {
		return SaleCandidate{}, f.candidateErr
	}
	// candidate、ok 保存查询结果及其是否存在。
	candidate, ok := f.orders[orderID]
	if !ok {
		return SaleCandidate{}, ErrOrderNotFound
	}
	return candidate, nil
}

// List 按成交时间倒序、主键倒序返回该用户的销售单，与数据库排序保持一致。
func (f *fakeSaleRepository) List(_ context.Context, userID int64) ([]Sale, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	// out 保存命中归属条件的销售单。
	out := make([]Sale, 0, len(f.sales))
	// sale 是遍历 f.sales 时的当前元素。
	for _, sale := range f.sales {
		if sale.UserID == userID {
			out = append(out, sale)
		}
	}
	sortSalesDesc(out)
	return out, nil
}

// ListByPurchase 按成交时间倒序、主键倒序返回该采购单名下的销售单。
func (f *fakeSaleRepository) ListByPurchase(_ context.Context, userID, purchaseID int64) ([]Sale, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	// out 保存命中归属条件的销售单。
	out := make([]Sale, 0, len(f.sales))
	// sale 是遍历 f.sales 时的当前元素。
	for _, sale := range f.sales {
		if sale.UserID == userID && sale.PurchaseID == purchaseID {
			out = append(out, sale)
		}
	}
	sortSalesDesc(out)
	return out, nil
}

// Get 读取用户名下的单条销售单；不存在或不属于该用户时返回 ErrSaleNotFound。
func (f *fakeSaleRepository) Get(_ context.Context, userID, id int64) (Sale, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return Sale{}, f.getErr
	}
	// sale、ok 保存查询结果及其是否存在。
	sale, ok := f.sales[id]
	if !ok || sale.UserID != userID {
		return Sale{}, ErrSaleNotFound
	}
	return sale, nil
}

// GetByOrderID 按订单标识读取销售单；该用户尚未登记该订单时返回 ErrSaleNotFound。
func (f *fakeSaleRepository) GetByOrderID(_ context.Context, userID int64, orderID string) (Sale, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return Sale{}, f.getErr
	}
	// sale 是遍历 f.sales 时的当前元素。
	for _, sale := range f.sales {
		if sale.UserID == userID && sale.OrderID == orderID {
			return sale, nil
		}
	}
	return Sale{}, ErrSaleNotFound
}

// registeredByOrderLocked 判断指定订单是否已被该用户登记；调用方必须已持有互斥锁。
func (f *fakeSaleRepository) registeredByOrderLocked(userID int64, orderID string) bool {
	// sale 是遍历 f.sales 时的当前元素。
	for _, sale := range f.sales {
		if sale.UserID == userID && sale.OrderID == orderID {
			return true
		}
	}
	return false
}

// sortSalesDesc 按成交时间倒序、主键倒序排列销售单，与数据库 ORDER BY 保持一致。
func sortSalesDesc(sales []Sale) {
	sort.Slice(sales, func(left, right int) bool {
		if sales[left].SoldAtUnix != sales[right].SoldAtUnix {
			return sales[left].SoldAtUnix > sales[right].SoldAtUnix
		}
		return sales[left].ID > sales[right].ID
	})
}

// fakeReturnRepository 是内存版退货对账仓储，刻意不提供更新与删除方法，与真实端口保持同一约束。
type fakeReturnRepository struct {
	// mu 保护全部字段。
	mu sync.Mutex
	// returns 按主键保存退货记录。
	returns map[int64]Return
	// nextID 是下一个自增主键。
	nextID int64
	// listErr、getErr 分别模拟列表与单条读取故障。
	listErr, getErr error
}

// newFakeReturnRepository 创建空退货仓储。
func newFakeReturnRepository() *fakeReturnRepository {
	return &fakeReturnRepository{returns: map[int64]Return{}, nextID: 1}
}

// ListByPurchase 按发生时间倒序、主键倒序返回该采购单名下的退货记录。
func (f *fakeReturnRepository) ListByPurchase(_ context.Context, userID, purchaseID int64) ([]Return, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	// out 保存命中归属条件的退货记录。
	out := make([]Return, 0, len(f.returns))
	// record 是遍历 f.returns 时的当前元素。
	for _, record := range f.returns {
		if record.UserID == userID && record.PurchaseID == purchaseID {
			out = append(out, record)
		}
	}
	sortReturnsDesc(out)
	return out, nil
}

// ListByUser 按发生时间倒序、主键倒序返回该用户名下的退货记录。
func (f *fakeReturnRepository) ListByUser(_ context.Context, userID int64) ([]Return, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	// out 保存命中归属条件的退货记录。
	out := make([]Return, 0, len(f.returns))
	// record 是遍历 f.returns 时的当前元素。
	for _, record := range f.returns {
		if record.UserID == userID {
			out = append(out, record)
		}
	}
	sortReturnsDesc(out)
	return out, nil
}

// Get 读取用户名下的单条退货记录；不存在或不属于该用户时返回 ErrReturnNotFound。
func (f *fakeReturnRepository) Get(_ context.Context, userID, id int64) (Return, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return Return{}, f.getErr
	}
	// record、ok 保存查询结果及其是否存在。
	record, ok := f.returns[id]
	if !ok || record.UserID != userID {
		return Return{}, ErrReturnNotFound
	}
	return record, nil
}

// sortReturnsDesc 按发生时间倒序、主键倒序排列退货记录，与数据库 ORDER BY 保持一致。
func sortReturnsDesc(records []Return) {
	sort.Slice(records, func(left, right int) bool {
		if records[left].OccurredAtUnix != records[right].OccurredAtUnix {
			return records[left].OccurredAtUnix > records[right].OccurredAtUnix
		}
		return records[left].ID > records[right].ID
	})
}

// fakeResaleWriter 是内存版转卖写入事务；写入直接落到注入的三个内存仓储上，语义与真实 UoW 一致。
type fakeResaleWriter struct {
	// mu 保护全部字段。
	mu sync.Mutex
	// sales、returns、purchases 是事务写入落地的三个内存仓储。
	sales *fakeSaleRepository
	// returns 保存退货记录。
	returns *fakeReturnRepository
	// purchases 保存采购单。
	purchases *fakePurchaseRepository
	// createSaleErr、markReturnedErr、createReturnErr、updateStatusErr 分别模拟四个窄方法的故障。
	createSaleErr, markReturnedErr, createReturnErr, updateStatusErr error
	// createSaleCalls、markReturnedCalls、createReturnCalls、updateStatusCalls 记录各方法调用次数。
	createSaleCalls, markReturnedCalls, createReturnCalls, updateStatusCalls int
	// gotPurchaseStatus 记录最近一次采购单状态写入的值。
	gotPurchaseStatus string
	// rollbackOnError 表示工作函数返回错误时是否回滚已写入的数据，用于验证原子性。
	rollbackOnError bool
}

// newFakeResaleWriter 创建内存版写入事务。
func newFakeResaleWriter(sales *fakeSaleRepository, returns *fakeReturnRepository, purchases *fakePurchaseRepository) *fakeResaleWriter {
	return &fakeResaleWriter{sales: sales, returns: returns, purchases: purchases, rollbackOnError: true}
}

// WithTransaction 执行工作函数；工作函数返回错误且开启回滚时恢复写入前的状态，用于验证原子性。
func (f *fakeResaleWriter) WithTransaction(_ context.Context, work func(ResaleWriter) error) error {
	if work == nil {
		return errors.New("转卖写入事务工作函数不能为空")
	}
	f.mu.Lock()
	// salesSnapshot 保存事务开始前的销售单集合，用于工作函数失败时整体回滚。
	salesSnapshot := copySales(f.sales.sales)
	// returnsSnapshot 保存事务开始前的退货记录集合，用于工作函数失败时整体回滚。
	returnsSnapshot := copyReturns(f.returns.returns)
	// purchaseSnapshot 保存事务开始前的采购单集合，用于工作函数失败时整体回滚。
	purchaseSnapshot := copyPurchases(f.purchases.purchases)
	f.mu.Unlock()
	// workErr 保存工作函数的错误。
	workErr := work(f)
	if workErr == nil {
		return nil
	}
	if f.rollbackOnError {
		f.mu.Lock()
		f.sales.sales = salesSnapshot
		f.returns.returns = returnsSnapshot
		f.purchases.purchases = purchaseSnapshot
		f.mu.Unlock()
	}
	return workErr
}

// CreateSale 写入销售单并返回主键；订单已登记时返回 ErrSaleAlreadyExists，模拟唯一索引冲突。
func (f *fakeResaleWriter) CreateSale(_ context.Context, sale Sale) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.createSaleCalls++
	if f.createSaleErr != nil {
		return 0, f.createSaleErr
	}
	// existing 表示该订单是否已被登记；真实实现由唯一索引拦截，这里按同一语义判定。
	if f.sales.registeredByOrderLocked(sale.UserID, sale.OrderID) {
		return 0, ErrSaleAlreadyExists
	}
	sale.ID = f.sales.nextID
	f.sales.nextID++
	f.sales.sales[sale.ID] = sale
	return sale.ID, nil
}

// MarkSaleReturned 把销售单标记为已退货；记录不存在或归属不符时返回 ErrSaleNotFound。
func (f *fakeResaleWriter) MarkSaleReturned(_ context.Context, userID, purchaseID, saleID int64, updatedAtUnix int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.markReturnedCalls++
	if f.markReturnedErr != nil {
		return f.markReturnedErr
	}
	// existing、ok 保存原记录及其是否存在。
	existing, ok := f.sales.sales[saleID]
	if !ok || existing.UserID != userID || existing.PurchaseID != purchaseID {
		return ErrSaleNotFound
	}
	// 只改退货标记与更新时间：成交金额与成交时间是历史事实，退货不得改写。
	existing.Returned = true
	existing.UpdatedAtUnix = updatedAtUnix
	f.sales.sales[saleID] = existing
	return nil
}

// CreateReturn 写入退货记录并返回主键。
func (f *fakeResaleWriter) CreateReturn(_ context.Context, record Return) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.createReturnCalls++
	if f.createReturnErr != nil {
		return 0, f.createReturnErr
	}
	record.ID = f.returns.nextID
	f.returns.nextID++
	f.returns.returns[record.ID] = record
	return record.ID, nil
}

// UpdatePurchaseStatus 只更新采购单状态与更新时间；记录不存在或归属不符时返回 ErrPurchaseNotFound。
func (f *fakeResaleWriter) UpdatePurchaseStatus(_ context.Context, userID, purchaseID int64, status string, updatedAtUnix int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updateStatusCalls++
	f.gotPurchaseStatus = status
	if f.updateStatusErr != nil {
		return f.updateStatusErr
	}
	// existing、ok 保存原记录及其是否存在。
	existing, ok := f.purchases.purchases[purchaseID]
	if !ok || existing.UserID != userID {
		return ErrPurchaseNotFound
	}
	// 只改状态与更新时间：全字段覆盖会重算并覆盖冻结底价，也容易丢上架时间。
	existing.Status = status
	existing.UpdatedAtUnix = updatedAtUnix
	f.purchases.purchases[purchaseID] = existing
	return nil
}

// copySales 复制销售单映射，用于事务失败时回滚。
func copySales(source map[int64]Sale) map[int64]Sale {
	// copied 是与来源同容量的新映射。
	copied := make(map[int64]Sale, len(source))
	// id、sale 是遍历 source 时的键值对。
	for id, sale := range source {
		copied[id] = sale
	}
	return copied
}

// copyReturns 复制退货记录映射，用于事务失败时回滚。
func copyReturns(source map[int64]Return) map[int64]Return {
	// copied 是与来源同容量的新映射。
	copied := make(map[int64]Return, len(source))
	// id、record 是遍历 source 时的键值对。
	for id, record := range source {
		copied[id] = record
	}
	return copied
}

// copyPurchases 复制采购单映射，用于事务失败时回滚。
func copyPurchases(source map[int64]Purchase) map[int64]Purchase {
	// copied 是与来源同容量的新映射。
	copied := make(map[int64]Purchase, len(source))
	// id、purchase 是遍历 source 时的键值对。
	for id, purchase := range source {
		copied[id] = purchase
	}
	return copied
}

// fakeLiquidityReader 是内存版已售耗时明细读取端口。
type fakeLiquidityReader struct {
	// mu 保护全部字段。
	mu sync.Mutex
	// rows 是按用户保存的耗时明细。
	rows map[int64][]LiquidityRow
	// err 非空时旧版已售明细读取返回该错误，新版观测故障由 observationErr 独立注入。
	err error
	// calls 记录旧版已售明细读取次数，用于确认兼容入口的调用情况。
	calls int
	// observationRows 是新版观测入口返回的售出与右删失明细，不自动回落到 rows。
	observationRows []LiquidityRow
	// observationErr 非空时仅新版观测读取返回该错误。
	observationErr error
	// observationCalls 记录新版观测读取次数，用于确认毛利服务已切换到含删失口径。
	observationCalls int
}

// newFakeLiquidityReader 创建空读取端口。
func newFakeLiquidityReader() *fakeLiquidityReader {
	return &fakeLiquidityReader{rows: map[int64][]LiquidityRow{}}
}

// ListLiquidityElapsedSeconds 返回该用户的耗时明细；没有数据时返回空切片。
func (f *fakeLiquidityReader) ListLiquidityElapsedSeconds(_ context.Context, userID int64) ([]LiquidityRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return f.rows[userID], nil
}

// ListLiquidityObservations 返回预置的售出与右删失观测；nowUnix 已由服务传给端口，替身只记录读取次数。
func (f *fakeLiquidityReader) ListLiquidityObservations(_ context.Context, _ int64, _ int64) ([]LiquidityRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.observationCalls++
	if f.observationErr != nil {
		return nil, f.observationErr
	}
	return f.observationRows, nil
}

// fakeLiquidityStatsReader 是内存版类目流动性读取端口，供筛选服务测试直接注入。
type fakeLiquidityStatsReader struct {
	// mu 保护全部字段。
	mu sync.Mutex
	// stats 按「用户 + 类目」保存流动性参照。
	stats map[string]LiquidityStats
	// err 非空时所有读取返回该错误。
	err error
	// calls 记录读取次数。
	calls int
	// gotCategory 记录最近一次收到的类目，用于验证按候选类目读取。
	gotCategory string
}

// newFakeLiquidityStatsReader 创建空读取端口。
func newFakeLiquidityStatsReader() *fakeLiquidityStatsReader {
	return &fakeLiquidityStatsReader{stats: map[string]LiquidityStats{}}
}

// liquidityStatsKey 拼出「用户 + 类目」的内存键。
func liquidityStatsKey(userID int64, category string) string {
	return string(rune(userID)) + "\x00" + category
}

// LiquidityStatsByCategory 返回该类目的流动性参照；未预置时返回零值。
func (f *fakeLiquidityStatsReader) LiquidityStatsByCategory(_ context.Context, userID int64, category string) (LiquidityStats, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.gotCategory = category
	if f.err != nil {
		return LiquidityStats{}, f.err
	}
	return f.stats[liquidityStatsKey(userID, category)], nil
}

// fakeInspectionImageOwnership 是内存版验货图片归属判定端口。
// 刻意按主键集合判定缺失而不是按返回行数判定：真实仓储对重复主键会返回重复行，
// 只比长度会把「有重复且有缺失」误判成全部归属，因此替身必须锁死这条口径。
type fakeInspectionImageOwnership struct {
	// mu 保护全部字段。
	mu sync.Mutex
	// owned 保存该用户名下已存在的图片主键集合。
	owned map[int64]struct{}
	// err 模拟归属判定的底层故障（例如读库失败）。
	err error
	// calls 记录 OwnsImages 被调用的次数，用于确认无附图时不产生归属查询。
	calls int
	// gotImageIDs 记录最近一次收到的图片主键，用于确认调用方已先去重。
	gotImageIDs []int64
}

// newFakeInspectionImageOwnership 创建全部图片主键都归属该用户的判定端口。
func newFakeInspectionImageOwnership() *fakeInspectionImageOwnership {
	return &fakeInspectionImageOwnership{owned: map[int64]struct{}{}}
}

// newFakeInspectionImageOwnershipWith 创建只认定指定主键归属的判定端口。
func newFakeInspectionImageOwnershipWith(imageIDs ...int64) *fakeInspectionImageOwnership {
	// ownership 是待填充的判定端口。
	ownership := newFakeInspectionImageOwnership()
	// imageID 是当前加入归属集合的图片主键。
	for _, imageID := range imageIDs {
		ownership.owned[imageID] = struct{}{}
	}
	return ownership
}

// OwnsImages 判定入参主键是否全部在该用户的归属集合内；任一缺失返回 ErrImageNotFound。
func (f *fakeInspectionImageOwnership) OwnsImages(_ context.Context, _ int64, imageIDs []int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.gotImageIDs = append([]int64(nil), imageIDs...)
	if f.err != nil {
		return f.err
	}
	// imageID 是当前核对的图片主键；按集合判定，重复主键不会掩盖缺失。
	for _, imageID := range imageIDs {
		// _, ok 表示该主键是否在该用户的归属集合内。
		if _, ok := f.owned[imageID]; !ok {
			return ErrImageNotFound
		}
	}
	return nil
}
