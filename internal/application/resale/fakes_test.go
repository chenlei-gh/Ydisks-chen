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
