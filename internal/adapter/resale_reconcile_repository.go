package adapter

import (
	"context"
	"errors"
	"fmt"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// 编译期断言：对账仓储必须同时满足应用层四个窄端口，任何一个方法签名漂移都会在编译期暴露。
var (
	// _ 确认对账待办读写端口已被完整实现。
	_ resaleapp.ReconcileCaseStore = (*ResaleReconcileRepository)(nil)
	// _ 确认在售采购单唯一匹配查询端口已被完整实现。
	_ resaleapp.ReconcileListedLookup = (*ResaleReconcileRepository)(nil)
	// _ 确认对账开关设置读写端口已被完整实现。
	_ resaleapp.ReconcileSettingsStore = (*ResaleReconcileRepository)(nil)
	// _ 确认草稿生效价汇总读取端口已被完整实现。
	_ resaleapp.DraftPricingSummaryReader = (*ResaleReconcileRepository)(nil)
)

// ResaleReconcileRepository 把对账待办、在售采购单查询、用户开关与草稿改价汇总的数据库访问
// 适配为应用层窄端口。它只做模型转换与不存在错误映射，不解释业务规则，也不发起任何平台请求。
// store 在构造后只读，各方法不持有跨调用可变状态，因此并发调用是安全的。
type ResaleReconcileRepository struct {
	// store 提供对账相关表访问，不向应用层或传输层暴露。
	store *db.Store
}

// NewResaleReconcileRepository 创建对账仓储适配器。
// store 缺失时仍会构造成功，由 validate 在每个方法入口拒绝，避免半构造对象被误用。
func NewResaleReconcileRepository(store *db.Store) *ResaleReconcileRepository {
	return &ResaleReconcileRepository{store: store}
}

// NewResaleReconcileRepository 创建对账仓储适配器；nil 接收者或数据库入口缺失时返回 nil，
// 以便组合根统一判空后把对账能力降级为「未接入」而不是阻断启动。
func (d *ResaleDependencies) NewResaleReconcileRepository() *ResaleReconcileRepository {
	if d == nil || d.store == nil {
		return nil
	}
	return NewResaleReconcileRepository(d.store)
}

// validate 确认对账核心依赖已装配；未装配时所有方法都必须拒绝而不是触碰数据库。
// 在售采购单、用户设置与改价审计属于可选子仓储，由各自方法在入口单独判空。
func (r *ResaleReconcileRepository) validate() error {
	if r == nil || r.store == nil || r.store.ResaleReconcileCases == nil {
		return errors.New("对账待办数据库适配器未初始化")
	}
	return nil
}

// resaleReconcileCaseModel 把数据库对账待办行转换为应用层待办模型。
// row 是数据库待办行；金额单位保持为分，ActiveKey 原样透传（结案后为空串），绝不进入 HTTP DTO。
func resaleReconcileCaseModel(row db.ResaleReconcileCase) resaleapp.ReconcileCase {
	return resaleapp.ReconcileCase{
		ID:            row.ID,
		UserID:        row.UserID,
		CaseType:      row.CaseType,
		OrderID:       row.OrderID,
		CookieID:      row.CookieID,
		ItemID:        row.ItemID,
		PurchaseID:    row.PurchaseID,
		SaleID:        row.SaleID,
		OrderStatus:   row.OrderStatus,
		AmountCents:   row.AmountCents,
		Reason:        row.Reason,
		Status:        row.Status,
		ActiveKey:     row.ActiveKey,
		CreatedAtUnix: row.CreatedAtUnix,
		UpdatedAtUnix: row.UpdatedAtUnix,
	}
}

// resaleReconcileCaseRow 把应用层待办模型转换为数据库行；取值合法性由应用层校验，本适配器原样透传。
// c 是应用层待办模型；返回值是可直接入库的数据库待办行。
func resaleReconcileCaseRow(c resaleapp.ReconcileCase) db.ResaleReconcileCase {
	return db.ResaleReconcileCase{
		ID:            c.ID,
		UserID:        c.UserID,
		CaseType:      c.CaseType,
		OrderID:       c.OrderID,
		CookieID:      c.CookieID,
		ItemID:        c.ItemID,
		PurchaseID:    c.PurchaseID,
		SaleID:        c.SaleID,
		OrderStatus:   c.OrderStatus,
		AmountCents:   c.AmountCents,
		Reason:        c.Reason,
		Status:        c.Status,
		ActiveKey:     c.ActiveKey,
		CreatedAtUnix: c.CreatedAtUnix,
		UpdatedAtUnix: c.UpdatedAtUnix,
	}
}

// mapResaleReconcileError 把数据库不存在错误转换为应用层待办不存在；其余错误原样返回。
// 连接失败等基础设施错误不能被误映射成「没有待办」，否则对账面板会把读取故障当成零待办。
func mapResaleReconcileError(err error) error {
	if errors.Is(err, db.ErrNotFound) {
		return resaleapp.ErrReconcileCaseNotFound
	}
	return err
}

// GetReconcileCase 按用户隔离读取单条对账待办。
// ctx 控制查询取消；userID 是归属用户，id 是待办主键。
// 不存在或不属于该用户时返回 resaleapp.ErrReconcileCaseNotFound，其余数据库错误原样返回。
func (r *ResaleReconcileRepository) GetReconcileCase(ctx context.Context, userID, id int64) (resaleapp.ReconcileCase, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.ReconcileCase{}, err
	}
	// row、queryErr 保存数据库待办行与查询失败原因。
	row, queryErr := r.store.ResaleReconcileCases.Get(ctx, userID, id)
	if queryErr != nil {
		return resaleapp.ReconcileCase{}, mapResaleReconcileError(queryErr)
	}
	return resaleReconcileCaseModel(*row), nil
}

// GetPendingByActiveKey 按未结案去重键读取该用户的 pending 待办。
// ctx 控制查询取消；userID 是归属用户，activeKey 是未结案去重键。
// 没有未结案记录时返回 resaleapp.ErrReconcileCaseNotFound，供应用层判断是否需要新建待办。
func (r *ResaleReconcileRepository) GetPendingByActiveKey(ctx context.Context, userID int64, activeKey string) (resaleapp.ReconcileCase, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.ReconcileCase{}, err
	}
	// row、queryErr 保存数据库待办行与查询失败原因。
	row, queryErr := r.store.ResaleReconcileCases.GetPendingByActiveKey(ctx, userID, activeKey)
	if queryErr != nil {
		return resaleapp.ReconcileCase{}, mapResaleReconcileError(queryErr)
	}
	return resaleReconcileCaseModel(*row), nil
}

// CreateReconcileCase 幂等创建一条对账待办并返回落库结果与是否实际新建。
// ctx 控制写入取消；c 是应用层待办模型。
// 入参未给状态时补 pending；pending 且未给去重键时按「用户:类别:订单」补键，
// 保证同一订单同一类别最多一条未结案待办；并发冲突由数据库唯一索引兜底。
func (r *ResaleReconcileRepository) CreateReconcileCase(ctx context.Context, c resaleapp.ReconcileCase) (resaleapp.ReconcileCase, bool, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.ReconcileCase{}, false, err
	}
	// row 是转换后的数据库待办行，随后补齐缺省状态与去重键。
	row := resaleReconcileCaseRow(c)
	if row.Status == "" {
		row.Status = resaleapp.ReconcileCaseStatusPending
	}
	if row.ActiveKey == "" && row.Status == resaleapp.ReconcileCaseStatusPending {
		row.ActiveKey = fmt.Sprintf("%d:%s:%s", row.UserID, row.CaseType, row.OrderID)
	}
	// saved、created、createErr 保存落库后的待办、是否本次新建与写入失败原因。
	saved, created, createErr := r.store.ResaleReconcileCases.Create(ctx, row)
	if createErr != nil {
		return resaleapp.ReconcileCase{}, false, createErr
	}
	return resaleReconcileCaseModel(*saved), created, nil
}

// ListReconcileCases 按状态过滤列出该用户的对账待办。
// ctx 控制查询取消；userID 是归属用户，status 是状态过滤（空串按 pending，all 不过滤），limit 是最大条数。
// 返回值恒为非 nil 切片，让「没有待办」序列化为空数组而不是 null。
func (r *ResaleReconcileRepository) ListReconcileCases(ctx context.Context, userID int64, status string, limit int) ([]resaleapp.ReconcileCase, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return nil, err
	}
	// rows、queryErr 保存数据库待办列表与查询失败原因。
	rows, queryErr := r.store.ResaleReconcileCases.List(ctx, userID, status, limit)
	if queryErr != nil {
		return nil, queryErr
	}
	// cases 保存转换后的应用层待办；初始化为空切片保证非 nil。
	cases := make([]resaleapp.ReconcileCase, 0, len(rows))
	// row 是当前待转换的数据库待办行。
	for _, row := range rows {
		cases = append(cases, resaleReconcileCaseModel(row))
	}
	return cases, nil
}

// UpdateReconcileCaseStatus 把待办更新为指定终态并释放未结案去重键。
// ctx 控制写入取消；userID 是归属用户，id 是待办主键，status 是目标终态，nowUnix 是结案时间（Unix 秒）。
// 不存在或不属于该用户时返回 resaleapp.ErrReconcileCaseNotFound；成功后返回重新读取的最新待办。
func (r *ResaleReconcileRepository) UpdateReconcileCaseStatus(ctx context.Context, userID, id int64, status string, nowUnix int64) (resaleapp.ReconcileCase, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.ReconcileCase{}, err
	}
	// row、updateErr 保存结案后回读的待办行与更新失败原因。
	row, updateErr := r.store.ResaleReconcileCases.UpdateStatus(ctx, userID, id, status, nowUnix)
	if updateErr != nil {
		return resaleapp.ReconcileCase{}, mapResaleReconcileError(updateErr)
	}
	return resaleReconcileCaseModel(*row), nil
}

// ListListedPurchaseIDs 返回同账号同商品仍处于 listed 状态的采购单主键，供唯一匹配判定。
// ctx 控制查询取消；userID、cookieID、itemID 三者必须同时命中；limit 由调用方固定为极小值。
// 返回值恒为非 nil 切片；采购单仓储未装配时返回中文错误而不是触碰数据库。
func (r *ResaleReconcileRepository) ListListedPurchaseIDs(ctx context.Context, userID int64, cookieID, itemID string, limit int) ([]int64, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return nil, err
	}
	if r.store.ResalePurchases == nil {
		return nil, errors.New("在售采购单查询数据库适配器未初始化")
	}
	return r.store.ResalePurchases.ListListedPurchaseIDs(ctx, userID, cookieID, itemID, limit)
}

// GetReconcileSetting 读取指定用户设置键的原始值；只有值严格等于 "true" 才表示开启。
// ctx 控制查询取消；userID 是归属用户，key 是设置键名。未写入过的键返回空串。
func (r *ResaleReconcileRepository) GetReconcileSetting(ctx context.Context, userID int64, key string) (string, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return "", err
	}
	if r.store.UserSettings == nil {
		return "", errors.New("用户设置数据库适配器未初始化")
	}
	return r.store.UserSettings.GetForUser(ctx, userID, key)
}

// SetReconcileSetting 保存指定用户设置键的原始值，不回溯修改任何历史待办。
// ctx 控制写入取消；userID 是归属用户，key 是设置键名，value 是待保存的原始值。
func (r *ResaleReconcileRepository) SetReconcileSetting(ctx context.Context, userID int64, key, value string) error {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return err
	}
	if r.store.UserSettings == nil {
		return errors.New("用户设置数据库适配器未初始化")
	}
	return r.store.UserSettings.SetForUser(ctx, userID, key, value)
}

// ListDraftPriceBaselines 返回该用户仍存在草稿的原发布价基线，金额单位为分。
// ctx 控制查询取消；userID 是归属用户。返回值恒为非 nil 切片；改价审计仓储未装配时返回中文错误。
func (r *ResaleReconcileRepository) ListDraftPriceBaselines(ctx context.Context, userID int64) ([]resaleapp.DraftPriceBaseline, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return nil, err
	}
	if r.store.ResaleReprice == nil {
		return nil, errors.New("改价审计数据库适配器未初始化")
	}
	// rows、queryErr 保存数据库草稿售价基线与查询失败原因。
	rows, queryErr := r.store.ResaleReprice.ListDraftPriceBaselines(ctx, userID)
	if queryErr != nil {
		return nil, queryErr
	}
	// baselines 保存转换后的应用层基线；初始化为空切片保证非 nil。
	baselines := make([]resaleapp.DraftPriceBaseline, 0, len(rows))
	// row 是当前待转换的数据库草稿售价基线。
	for _, row := range rows {
		baselines = append(baselines, resaleapp.DraftPriceBaseline{DraftID: row.DraftID, PriceCents: row.PriceCents})
	}
	return baselines, nil
}

// ListRecentDraftRepriceOutcomes 按时间倒序返回该用户近期已产生平台侧结果的改价记录。
// ctx 控制查询取消；userID 是归属用户，limit 限制最大读取条数。
// 返回值恒为非 nil 切片；只包含 applied 与 uncertain 两种结果，过滤口径由数据库层保证。
func (r *ResaleReconcileRepository) ListRecentDraftRepriceOutcomes(ctx context.Context, userID int64, limit int) ([]resaleapp.DraftRepriceOutcomeRow, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return nil, err
	}
	if r.store.ResaleReprice == nil {
		return nil, errors.New("改价审计数据库适配器未初始化")
	}
	// rows、queryErr 保存数据库改价结果与查询失败原因。
	rows, queryErr := r.store.ResaleReprice.ListRecentDraftRepriceOutcomes(ctx, userID, limit)
	if queryErr != nil {
		return nil, queryErr
	}
	// outcomes 保存转换后的应用层改价结果；初始化为空切片保证非 nil。
	outcomes := make([]resaleapp.DraftRepriceOutcomeRow, 0, len(rows))
	// row 是当前待转换的数据库改价结果。
	for _, row := range rows {
		outcomes = append(outcomes, resaleapp.DraftRepriceOutcomeRow{DraftID: row.DraftID, Status: row.Status, AfterPriceCents: row.AfterPriceCents})
	}
	return outcomes, nil
}
