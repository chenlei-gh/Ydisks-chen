// resale_managed_reprice_repository.go 把转卖托管降价的持久化窄端口适配到数据库仓储与既有转卖适配器。
//
// 本文件只做三件事：类型转换（db 行模型 ↔ 应用层模型）、错误哨兵映射（db.ErrNotFound → 应用层 404 哨兵）
// 与纯委托；所有 SQL 都在 internal/db 内，这里不 import database/sql、不出现任何 SQL 字符串字面量。
// 同一个仓储实例同时实现 ManagedRepriceStore 与 StaleAdviceFactsReader，供应用层在本地零平台请求的前提下
// 完成策略白名单 CRUD、账号级持久熔断与滞销调价参谋所需的事实读取。
package adapter

import (
	"context"
	"errors"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// 编译期断言：确保本仓储同时满足托管降价存储端口与调价参谋事实端口，缺方法时在编译期即暴露。
var (
	// _ 约束仓储实现托管降价存储端口（含内嵌的策略只读端口）。
	_ resaleapp.ManagedRepriceStore = (*ResaleManagedRepriceRepository)(nil)
	// _ 约束仓储实现调价参谋与托管预筛共享的本地事实只读端口。
	_ resaleapp.StaleAdviceFactsReader = (*ResaleManagedRepriceRepository)(nil)
)

// ResaleManagedRepriceRepository 是托管降价策略、持久熔断、用户设置与本地只读事实的适配器仓储。
// 所有方法都按 userID 隔离数据；不缓存任何状态，每次调用都直接访问底层仓储，因此可被多个应用服务共享。
type ResaleManagedRepriceRepository struct {
	// store 是共享数据库入口；策略/熔断/事实走 store.ResaleManagedReprice，设置走 store.UserSettings，
	// 采购单/底价/验货复用既有适配器仓储，本字段为 nil 时所有方法都返回错误而不触碰数据库。
	store *db.Store
}

// NewResaleManagedRepriceRepository 构造托管降价适配器仓储。
// store 为 nil 或未装配 ResaleManagedReprice 表入口时返回 nil，供组合根以 nil 判定「托管能力未装配」。
func NewResaleManagedRepriceRepository(store *db.Store) *ResaleManagedRepriceRepository {
	if store == nil || store.ResaleManagedReprice == nil {
		return nil
	}
	return &ResaleManagedRepriceRepository{store: store}
}

// NewResaleManagedRepriceRepository 由转卖依赖集合构造托管降价适配器仓储。
// d 为 nil、底层 store 为 nil 或未装配 ResaleManagedReprice 表入口时返回 nil，不触发 panic。
func (d *ResaleDependencies) NewResaleManagedRepriceRepository() *ResaleManagedRepriceRepository {
	if d == nil || d.store == nil || d.store.ResaleManagedReprice == nil {
		return nil
	}
	return NewResaleManagedRepriceRepository(d.store)
}

// managedRepriceContext 把可能为 nil 的上下文兜底为 Background，避免 nil ctx 直接打到驱动层 panic。
// ctx 是调用方传入的上下文；返回值是可直接用于数据库调用的非 nil 上下文。
func managedRepriceContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// validate 检查仓储是否已装配底层表入口。
// 返回值在仓储为 nil 指针、store 为 nil 或 ResaleManagedReprice 表入口缺失时为非 nil 错误。
func (r *ResaleManagedRepriceRepository) validate() error {
	if r == nil || r.store == nil || r.store.ResaleManagedReprice == nil {
		return errors.New("托管降价仓储未初始化")
	}
	return nil
}

// toResaleManagedPolicy 把数据库策略行转换为应用层策略模型，逐字段复制以保证 ID 与时间戳不丢失。
// row 是数据库读回的策略行；返回值是字段完全对应的应用层策略。
func toResaleManagedPolicy(row db.ResaleManagedPolicy) resaleapp.ManagedPolicy {
	return resaleapp.ManagedPolicy{
		ID: row.ID, UserID: row.UserID, PurchaseID: row.PurchaseID,
		CookieID: row.CookieID, ItemID: row.ItemID,
		MinPriceCents: row.MinPriceCents, MaxSingleDropBps: row.MaxSingleDropBps, MinIntervalDays: row.MinIntervalDays,
		Enabled: row.Enabled, CreatedAtUnix: row.CreatedAtUnix, UpdatedAtUnix: row.UpdatedAtUnix,
	}
}

// toDBResaleManagedPolicy 把应用层策略模型转换为数据库策略行，供 upsert 写入使用。
// policy 是应用层策略；返回值是字段完全对应的数据库行。
func toDBResaleManagedPolicy(policy resaleapp.ManagedPolicy) db.ResaleManagedPolicy {
	return db.ResaleManagedPolicy{
		ID: policy.ID, UserID: policy.UserID, PurchaseID: policy.PurchaseID,
		CookieID: policy.CookieID, ItemID: policy.ItemID,
		MinPriceCents: policy.MinPriceCents, MaxSingleDropBps: policy.MaxSingleDropBps, MinIntervalDays: policy.MinIntervalDays,
		Enabled: policy.Enabled, CreatedAtUnix: policy.CreatedAtUnix, UpdatedAtUnix: policy.UpdatedAtUnix,
	}
}

// toResaleManagedPolicyView 把数据库策略联表视图转换为应用层读模型。
// 采购事实字段（标题、状态、上架账号/商品、底价、预期价、参考价）逐字段复制；
// 熔断与擦亮状态（CircuitOpen/PolishEnabled/LastPolishAt/LastPolishDate）由应用层组装时另行补齐，此处保持零值；
// EffectiveFloorCents 同样由应用层按 max(FloorPriceCents, Policy.MinPriceCents) 计算，这里不重复算术。
// row 是数据库读回的联表视图；返回值是对应的应用层读模型。
func toResaleManagedPolicyView(row db.ResaleManagedPolicyView) resaleapp.ManagedPolicyView {
	return resaleapp.ManagedPolicyView{
		Policy:              toResaleManagedPolicy(row.Policy),
		Title:               row.Title,
		PurchaseStatus:      row.PurchaseStatus,
		ListedCookieID:      row.ListedCookieID,
		ListedItemID:        row.ListedItemID,
		FloorPriceCents:     row.FloorPriceCents,
		ExpectedPriceCents:  row.ExpectedPriceCents,
		ReferencePriceCents: row.ReferencePriceCents,
	}
}

// toResaleManagedCircuit 把数据库熔断行转换为应用层熔断模型，逐字段复制以保留审计所需的触发与复位时间。
// row 是数据库读回的熔断行；返回值是字段完全对应的应用层熔断记录。
func toResaleManagedCircuit(row db.ResaleManagedCircuit) resaleapp.ManagedCircuit {
	return resaleapp.ManagedCircuit{
		ID: row.ID, UserID: row.UserID, CookieID: row.CookieID, CircuitOpen: row.CircuitOpen,
		Reason: row.Reason, TriggerPurchaseID: row.TriggerPurchaseID,
		TrippedAtUnix: row.TrippedAtUnix, ResetAtUnix: row.ResetAtUnix, UpdatedAtUnix: row.UpdatedAtUnix,
	}
}

// toDBResaleManagedCircuit 把应用层熔断记录转换为数据库熔断行，供熔断写入使用。
// circuit 是应用层熔断事实；返回值是字段完全对应的数据库行。
func toDBResaleManagedCircuit(circuit resaleapp.ManagedCircuit) db.ResaleManagedCircuit {
	return db.ResaleManagedCircuit{
		ID: circuit.ID, UserID: circuit.UserID, CookieID: circuit.CookieID, CircuitOpen: circuit.CircuitOpen,
		Reason: circuit.Reason, TriggerPurchaseID: circuit.TriggerPurchaseID,
		TrippedAtUnix: circuit.TrippedAtUnix, ResetAtUnix: circuit.ResetAtUnix, UpdatedAtUnix: circuit.UpdatedAtUnix,
	}
}

// mapManagedRepriceNotFoundError 把数据库「无行」哨兵映射为调用方指定的应用层哨兵，其它错误原样透传。
// err 是底层仓储返回的错误；notFound 是该方法语义对应的应用层 404 哨兵（如策略/账号/熔断不存在）。
// 返回值是映射后的错误：底层为 db.ErrNotFound 时返回 notFound，否则返回原错误。
func mapManagedRepriceNotFoundError(err, notFound error) error {
	if errors.Is(err, db.ErrNotFound) {
		return notFound
	}
	return err
}

// GetManagedSetting 读取用户级设置值；没有记录时返回空串与 nil 错误而不是报错。
// ctx 是查询上下文；userID 限定归属；key 是设置键。返回值是设置值（无记录为空串）与查询错误。
func (r *ResaleManagedRepriceRepository) GetManagedSetting(ctx context.Context, userID int64, key string) (string, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return "", err
	}
	// 底层 UserSettings.GetForUser 无记录时本就返回空串与 nil；这里仍兜底捕获 db.ErrNotFound，
	// 防止未来底层改为返回哨兵时把「未设置」误判为 404。
	value, err := r.store.UserSettings.GetForUser(managedRepriceContext(ctx), userID, key)
	if errors.Is(err, db.ErrNotFound) {
		return "", nil
	}
	return value, err
}

// SetManagedSetting 写入或覆盖用户级设置值。
// ctx 是写入上下文；userID 限定归属；key 与 value 分别是设置键与设置值。返回值是写入错误。
func (r *ResaleManagedRepriceRepository) SetManagedSetting(ctx context.Context, userID int64, key, value string) error {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return err
	}
	return r.store.UserSettings.SetForUser(managedRepriceContext(ctx), userID, key, value)
}

// ListManagedPoliciesWithPurchase 联表列出当前用户的策略视图，按策略 ID 升序，返回非 nil 切片。
// enabledOnly 为 true 时只返回已启用的策略；limit 收敛到 [1,200]，由底层仓储负责截断。
// ctx 是查询上下文；userID 限定归属。返回值是策略视图列表与查询错误。
func (r *ResaleManagedRepriceRepository) ListManagedPoliciesWithPurchase(ctx context.Context, userID int64, enabledOnly bool, limit int) ([]resaleapp.ManagedPolicyView, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return nil, err
	}
	// rows、err 保存底层联表查询的策略视图行与查询错误。
	rows, err := r.store.ResaleManagedReprice.ListPoliciesWithPurchase(managedRepriceContext(ctx), userID, enabledOnly, limit)
	if err != nil {
		return nil, err
	}
	// views 初始化为空切片，保证「没有策略」序列化为空数组而不是 null。
	views := make([]resaleapp.ManagedPolicyView, 0, len(rows))
	// index 是当前遍历的行下标，row 是对应的数据库视图行。
	for index := range rows {
		// row 是当前待转换的数据库策略联表视图行。
		row := rows[index]
		views = append(views, toResaleManagedPolicyView(row))
	}
	return views, nil
}

// GetManagedPolicyWithPurchase 读取指定用户某采购单的策略联表视图。
// ctx 是查询上下文；userID 限定归属；purchaseID 是采购单主键。
// 返回值是策略视图与错误；策略不存在或不属于该用户时返回 ErrManagedPolicyNotFound。
func (r *ResaleManagedRepriceRepository) GetManagedPolicyWithPurchase(ctx context.Context, userID, purchaseID int64) (resaleapp.ManagedPolicyView, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.ManagedPolicyView{}, err
	}
	// row、err 保存底层读回的单条策略联表视图与查询错误。
	row, err := r.store.ResaleManagedReprice.GetPolicyWithPurchase(managedRepriceContext(ctx), userID, purchaseID)
	if err != nil {
		return resaleapp.ManagedPolicyView{}, mapManagedRepriceNotFoundError(err, resaleapp.ErrManagedPolicyNotFound)
	}
	return toResaleManagedPolicyView(row), nil
}

// UpsertManagedPolicyRow 按 (user_id, purchase_id) 幂等写入策略并返回落库后的真实主键与时间戳。
// 底层 upsert 的更新路径不会覆盖 created_at_unix，因此新建时必须由本方法补上创建时间：
// policy.CreatedAtUnix <= 0 视为新建并置为 nowUnix；UpdatedAtUnix 一律置为 nowUnix。
// ctx 是写入上下文；policy 是待写入的应用层策略；nowUnix 是当前时间（Unix 秒）。
// 返回值是落库后的策略与写入错误。
func (r *ResaleManagedRepriceRepository) UpsertManagedPolicyRow(ctx context.Context, policy resaleapp.ManagedPolicy, nowUnix int64) (resaleapp.ManagedPolicy, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.ManagedPolicy{}, err
	}
	// row 是待写入的数据库行；创建时间只在缺失时补齐，更新时沿用原值。
	row := toDBResaleManagedPolicy(policy)
	if row.CreatedAtUnix <= 0 {
		row.CreatedAtUnix = nowUnix
	}
	row.UpdatedAtUnix = nowUnix
	// stored、err 保存底层 upsert 落库后读回的策略行与写入错误。
	stored, err := r.store.ResaleManagedReprice.UpsertPolicy(managedRepriceContext(ctx), row)
	if err != nil {
		return resaleapp.ManagedPolicy{}, err
	}
	return toResaleManagedPolicy(stored), nil
}

// SetManagedPolicyEnabled 单独更新某条策略的单品开关并刷新更新时间，不影响熔断状态。
// ctx 是写入上下文；userID 限定归属；purchaseID 定位策略；enabled 是目标开关状态；nowUnix 是当前时间（Unix 秒）。
// 返回值是写入错误；策略不存在或不属于该用户时返回 ErrManagedPolicyNotFound。
func (r *ResaleManagedRepriceRepository) SetManagedPolicyEnabled(ctx context.Context, userID, purchaseID int64, enabled bool, nowUnix int64) error {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return err
	}
	return mapManagedRepriceNotFoundError(
		r.store.ResaleManagedReprice.SetPolicyEnabled(managedRepriceContext(ctx), userID, purchaseID, enabled, nowUnix),
		resaleapp.ErrManagedPolicyNotFound)
}

// ListManagedCircuits 返回当前用户的全部熔断记录（含已复位的历史行），按账号标识升序，返回非 nil 切片。
// ctx 是查询上下文；userID 限定归属。返回值是熔断记录列表与查询错误。
func (r *ResaleManagedRepriceRepository) ListManagedCircuits(ctx context.Context, userID int64) ([]resaleapp.ManagedCircuit, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return nil, err
	}
	// rows、err 保存底层按账号升序读回的熔断行与查询错误。
	rows, err := r.store.ResaleManagedReprice.ListCircuits(managedRepriceContext(ctx), userID)
	if err != nil {
		return nil, err
	}
	// circuits 初始化为空切片，保证「没有熔断记录」序列化为空数组而不是 null。
	circuits := make([]resaleapp.ManagedCircuit, 0, len(rows))
	// index 是当前遍历的行下标。
	for index := range rows {
		// row 是当前待转换的数据库熔断行。
		row := rows[index]
		circuits = append(circuits, toResaleManagedCircuit(row))
	}
	return circuits, nil
}

// GetManagedCircuit 读取指定账号的熔断记录；没有记录时返回 (零值, false, nil) 而不是报错。
// ctx 是查询上下文；userID 限定归属；cookieID 是账号标识。
// 返回值是熔断记录、记录是否存在与查询错误；底层查询出错时原样透传。
func (r *ResaleManagedRepriceRepository) GetManagedCircuit(ctx context.Context, userID int64, cookieID string) (resaleapp.ManagedCircuit, bool, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.ManagedCircuit{}, false, err
	}
	// row、found、err 保存底层读回的熔断行、是否存在与查询错误。
	row, found, err := r.store.ResaleManagedReprice.GetCircuit(managedRepriceContext(ctx), userID, cookieID)
	if err != nil || !found {
		return resaleapp.ManagedCircuit{}, false, err
	}
	return toResaleManagedCircuit(row), true, nil
}

// TripManagedCircuit 写入或更新账号熔断为打开状态，并返回落库后的完整熔断记录。
// ctx 是写入上下文；circuit 携带本次熔断事实（用户、账号、原因、触发采购单、触发时间）。
// 返回值是落库后的熔断记录与写入错误。
func (r *ResaleManagedRepriceRepository) TripManagedCircuit(ctx context.Context, circuit resaleapp.ManagedCircuit) (resaleapp.ManagedCircuit, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.ManagedCircuit{}, err
	}
	// stored、err 保存底层写入后读回的完整熔断行与写入错误。
	stored, err := r.store.ResaleManagedReprice.TripCircuit(managedRepriceContext(ctx), toDBResaleManagedCircuit(circuit))
	if err != nil {
		return resaleapp.ManagedCircuit{}, err
	}
	return toResaleManagedCircuit(stored), nil
}

// ResetManagedCircuit 人工复位指定账号熔断：关闭熔断并记录复位时间，保留原因与触发时间供审计。
// ctx 是写入上下文；userID 限定归属；cookieID 是账号标识；nowUnix 是复位时间（Unix 秒）。
// 返回值是复位后的熔断记录与错误；该账号从未熔断过时返回 ErrManagedCircuitNotFound。
func (r *ResaleManagedRepriceRepository) ResetManagedCircuit(ctx context.Context, userID int64, cookieID string, nowUnix int64) (resaleapp.ManagedCircuit, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.ManagedCircuit{}, err
	}
	// row、err 保存底层复位后读回的熔断行与复位错误。
	row, err := r.store.ResaleManagedReprice.ResetCircuit(managedRepriceContext(ctx), userID, cookieID, nowUnix)
	if err != nil {
		return resaleapp.ManagedCircuit{}, mapManagedRepriceNotFoundError(err, resaleapp.ErrManagedCircuitNotFound)
	}
	return toResaleManagedCircuit(row), nil
}

// CookieOwnedByUser 只查账号存在性判断 cookieID 是否归属 userID，绝不读取或解密 Cookie 明文。
// ctx 是查询上下文；userID 是归属用户；cookieID 是账号标识。返回值是归属判断结果与查询错误。
func (r *ResaleManagedRepriceRepository) CookieOwnedByUser(ctx context.Context, userID int64, cookieID string) (bool, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return false, err
	}
	return r.store.ResaleManagedReprice.CookieOwnedByUser(managedRepriceContext(ctx), userID, cookieID)
}

// GetPurchase 按用户与主键读取采购单，委托既有台账适配器（已把 db.ErrNotFound 映射为 ErrPurchaseNotFound）。
// ctx 是查询上下文；userID 限定归属；purchaseID 是采购单主键。返回值是采购单与错误。
func (r *ResaleManagedRepriceRepository) GetPurchase(ctx context.Context, userID, purchaseID int64) (resaleapp.Purchase, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.Purchase{}, err
	}
	return NewResaleRepository(r.store).Get(managedRepriceContext(ctx), userID, purchaseID)
}

// FloorByListedItem 按上架账号与商品实时反查冻结底价，委托既有台账适配器（未命中已映射为 ErrNoFloor）。
// ctx 是查询上下文；cookieID 与 itemID 分别是上架账号与平台商品标识。返回值是底价（分）与错误。
func (r *ResaleManagedRepriceRepository) FloorByListedItem(ctx context.Context, cookieID, itemID string) (int64, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return 0, err
	}
	return NewResaleRepository(r.store).FloorByListedItem(managedRepriceContext(ctx), cookieID, itemID)
}

// GetReferencePriceAndLastContact 按三级回退计算本地参考价并读取该商品最近一次平台联系时间。
// ctx 是查询上下文；userID 限定归属；cookieID 与 itemID 定位商品；purchaseID 与 expectedPriceCents 参与草稿与预期价回退。
// 返回值依次是参考价（分）、最近平台联系 Unix 秒（无则 0）与查询错误。
func (r *ResaleManagedRepriceRepository) GetReferencePriceAndLastContact(ctx context.Context, userID int64, cookieID, itemID string, purchaseID int64, expectedPriceCents int64) (int64, int64, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return 0, 0, err
	}
	return r.store.ResaleManagedReprice.GetReferenceAndLastContact(managedRepriceContext(ctx), userID, cookieID, itemID, purchaseID, expectedPriceCents)
}

// ListAccountPolish 只读查询账号自动擦亮状态与最近擦亮时间，绝不触发任何擦亮执行。
// ctx 是查询上下文；userID 限定归属；cookieID 是账号标识。
// 返回值是擦亮状态与错误；账号不存在或不属于该用户时返回 ErrManagedCookieNotFound。
func (r *ResaleManagedRepriceRepository) ListAccountPolish(ctx context.Context, userID int64, cookieID string) (resaleapp.PolishStatus, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.PolishStatus{}, err
	}
	// enabled、lastPolishAt、lastPolishDate、err 保存底层读回的擦亮开关、最近擦亮时间、日期文本与查询错误。
	enabled, lastPolishAt, lastPolishDate, err := r.store.ResaleManagedReprice.GetPolishStatus(managedRepriceContext(ctx), userID, cookieID)
	if err != nil {
		return resaleapp.PolishStatus{}, mapManagedRepriceNotFoundError(err, resaleapp.ErrManagedCookieNotFound)
	}
	return resaleapp.PolishStatus{Enabled: enabled, LastPolishAt: lastPolishAt, LastPolishDate: lastPolishDate}, nil
}

// ListBuyerMessages 返回该商品最近 limit 条买家消息文本（仅 role='user' 的非空内容，新到旧），返回非 nil 切片。
// ctx 是查询上下文；userID 限定账号归属；cookieID 与 itemID 定位商品会话；limit 由底层收敛到 [1,50]。
// 返回值是买家消息列表与查询错误。
func (r *ResaleManagedRepriceRepository) ListBuyerMessages(ctx context.Context, userID int64, cookieID, itemID string, limit int) ([]string, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return nil, err
	}
	// messages、err 保存底层读回的买家消息列表与查询错误。
	messages, err := r.store.ResaleManagedReprice.ListBuyerMessages(managedRepriceContext(ctx), userID, cookieID, itemID, limit)
	if err != nil {
		return nil, err
	}
	if messages == nil {
		return []string{}, nil
	}
	return messages, nil
}

// GetCopyFacts 读取商品标题、描述与已同步到系统区的商品事实；绝不读取人工私有笔记区。
// ctx 是查询上下文；userID 限定归属；cookieID 与 itemID 定位商品。
// 返回值是文案事实与错误；账号不存在或不属于该用户时返回 ErrManagedCookieNotFound。
func (r *ResaleManagedRepriceRepository) GetCopyFacts(ctx context.Context, userID int64, cookieID, itemID string) (resaleapp.CopyFacts, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.CopyFacts{}, err
	}
	// title、description、syncedContext、err 保存底层读回的商品标题、描述、同步上下文与查询错误。
	title, description, syncedContext, err := r.store.ResaleManagedReprice.GetCopyFacts(managedRepriceContext(ctx), userID, cookieID, itemID)
	if err != nil {
		return resaleapp.CopyFacts{}, mapManagedRepriceNotFoundError(err, resaleapp.ErrManagedCookieNotFound)
	}
	return resaleapp.CopyFacts{Title: title, Description: description, SyncedContext: syncedContext}, nil
}

// LatestInspection 返回采购单最近一次验货记录，委托既有验货适配器（无记录已映射为 ErrInspectionNotFound）。
// ctx 是查询上下文；userID 限定归属；purchaseID 是采购单主键。返回值是验货记录与错误。
func (r *ResaleManagedRepriceRepository) LatestInspection(ctx context.Context, userID, purchaseID int64) (resaleapp.Inspection, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.Inspection{}, err
	}
	return NewResaleInspectionRepository(r.store).Latest(managedRepriceContext(ctx), userID, purchaseID)
}
