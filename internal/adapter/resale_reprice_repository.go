package adapter

import (
	"context"
	"errors"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// ResaleRepriceRepository 把改价审计与频率统计数据库仓储适配为应用层 RepriceRepository 端口。
//
// 本适配器只做模型转换：两层字段同名同义，金额单位在两层都是分，转换过程不做任何算术，
// 也不填充任何默认值——审计是频率统计与熔断判断的权威依据，任何「帮忙补零」都会让统计失真。
// 追加式仓储不会返回不存在错误，因此数据库错误一律原样返回，不做语义映射。
type ResaleRepriceRepository struct {
	// store 提供改价审计表访问，不向应用层或传输层暴露数据库入口。
	store *db.Store
}

// NewResaleRepriceRepository 创建改价审计与频率统计仓储适配器。
// store 缺失时仍会构造成功，由 validate 在每个方法入口拒绝，避免半构造对象被误用。
func NewResaleRepriceRepository(store *db.Store) *ResaleRepriceRepository {
	return &ResaleRepriceRepository{store: store}
}

// validate 确认依赖已装配；未装配时所有方法都必须拒绝而不是触碰数据库。
// 返回值是装配校验的失败原因，装配完整时为 nil。
func (r *ResaleRepriceRepository) validate() error {
	if r == nil || r.store == nil || r.store.ResaleReprice == nil {
		return errors.New("改价审计数据库适配器未初始化")
	}
	return nil
}

// resaleRepriceEventRow 把应用层改价审计事件转换为数据库行；取值合法性由应用层校验，本适配器原样透传。
// event 是应用层审计事件；返回值是可直接入库的数据库审计行。
func resaleRepriceEventRow(event resaleapp.RepriceEvent) db.ResaleRepriceEvent {
	return db.ResaleRepriceEvent{
		ID:                event.ID,
		UserID:            event.UserID,
		PurchaseID:        event.PurchaseID,
		DraftID:           event.DraftID,
		CookieID:          event.CookieID,
		ItemID:            event.ItemID,
		BeforePriceCents:  event.BeforePriceCents,
		AfterPriceCents:   event.AfterPriceCents,
		FloorPriceCents:   event.FloorPriceCents,
		Status:            event.Status,
		Source:            event.Source,
		PlatformContacted: event.PlatformContacted,
		Reason:            event.Reason,
		CreatedAtUnix:     event.CreatedAtUnix,
	}
}

// resaleRepriceEventModel 把数据库改价审计行转换为应用层事件。
// row 是数据库审计行；返回值是应用层审计事件，金额单位保持为分；历史空来源归一为 manual。
func resaleRepriceEventModel(row db.ResaleRepriceEvent) resaleapp.RepriceEvent {
	// source 是归一后的来源编码；历史空值归一为手动改价。
	source := row.Source
	if source == "" {
		source = resaleapp.RepriceSourceManual
	}
	return resaleapp.RepriceEvent{
		ID:                row.ID,
		UserID:            row.UserID,
		PurchaseID:        row.PurchaseID,
		DraftID:           row.DraftID,
		CookieID:          row.CookieID,
		ItemID:            row.ItemID,
		BeforePriceCents:  row.BeforePriceCents,
		AfterPriceCents:   row.AfterPriceCents,
		FloorPriceCents:   row.FloorPriceCents,
		Status:            row.Status,
		Source:            source,
		PlatformContacted: row.PlatformContacted,
		Reason:            row.Reason,
		CreatedAtUnix:     row.CreatedAtUnix,
	}
}

// AppendRepriceEvent 追加一条改价审计事件并返回带主键的副本。
// ctx 是调用方上下文，取消时写入中止；event 是待追加的审计事实，其主键字段被持久层忽略。
// 返回值是补上自增主键的副本与写入失败原因；写入失败必须如实返回，不得静默丢弃审计事实。
func (r *ResaleRepriceRepository) AppendRepriceEvent(ctx context.Context, event resaleapp.RepriceEvent) (resaleapp.RepriceEvent, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return resaleapp.RepriceEvent{}, err
	}
	// stored、appendErr 保存写入后的副本与失败原因。
	stored, appendErr := r.store.ResaleReprice.Append(ctx, resaleRepriceEventRow(event))
	if appendErr != nil {
		return resaleapp.RepriceEvent{}, appendErr
	}
	return resaleRepriceEventModel(stored), nil
}

// CountPlatformContactsSince 统计该账号自 sinceUnix 起真正联系过平台的改价次数。
// ctx 是调用方上下文；cookieID 是被统计的账号标识；sinceUnix 是统计窗口起点（Unix 秒，含边界）。
// 返回值是该窗口内联系过平台的事件条数与查询失败原因；被本地闸门拦下的事件不计入。
func (r *ResaleRepriceRepository) CountPlatformContactsSince(ctx context.Context, cookieID string, sinceUnix int64) (int, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return 0, err
	}
	return r.store.ResaleReprice.CountPlatformContactsSince(ctx, cookieID, sinceUnix)
}

// LastPlatformContactAt 返回该账号最近一次真正联系平台的时间。
// ctx 是调用方上下文；cookieID 是被查询的账号标识。
// 返回值是最近联系时间（Unix 秒）与查询失败原因；从未联系过时为 0，表示没有联系事实而不是 1970 年。
func (r *ResaleRepriceRepository) LastPlatformContactAt(ctx context.Context, cookieID string) (int64, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return 0, err
	}
	return r.store.ResaleReprice.LastPlatformContactAt(ctx, cookieID)
}

// ListRepriceEvents 按事件时间倒序返回用户名下的改价审计事件。
// ctx 是调用方上下文；userID 是事件归属用户，不同用户互相看不到对方的改价历史；
// limit 是期望条数，非正时由持久层使用默认上限，超过硬上限时由持久层截断。
// 返回值是转换后的应用层事件切片与查询失败原因；没有事件时返回空切片而不是 nil。
func (r *ResaleRepriceRepository) ListRepriceEvents(ctx context.Context, userID int64, limit int) ([]resaleapp.RepriceEvent, error) {
	// err 保存装配校验的失败原因。
	if err := r.validate(); err != nil {
		return nil, err
	}
	// rows、listErr 保存数据库审计行与读取失败原因。
	rows, listErr := r.store.ResaleReprice.ListByUser(ctx, userID, limit)
	if listErr != nil {
		return nil, listErr
	}
	// events 保存转换后的应用层事件；初始化为空切片，让「没有事件」序列化为空数组而不是 null。
	events := make([]resaleapp.RepriceEvent, 0, len(rows))
	// row 是当前待转换的数据库审计行。
	for _, row := range rows {
		events = append(events, resaleRepriceEventModel(row))
	}
	return events, nil
}

// 编译期确认适配器满足应用层端口。
var _ resaleapp.RepriceRepository = (*ResaleRepriceRepository)(nil)
