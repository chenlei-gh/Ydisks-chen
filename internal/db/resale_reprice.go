package db

import (
	"context"
	"database/sql"
	"fmt"
)

// ResaleRepriceEvent 是一次改价尝试的审计事实；金额单位一律为分。
//
// 本表既是人工核对的审计留痕，也是「同一账号两次平台改价的最小间隔」与「单账号单日上限」的
// 权威数据源，因此追加式写入、只新增不覆盖：任何改写都会让频率统计与熔断判断失去依据。
// 事件绝不包含账号 Cookie、Token、签名等任何凭证，也不包含商品标题与描述正文，只存标识与金额。
type ResaleRepriceEvent struct {
	// ID 是审计事件主键，追加前为 0。
	ID int64
	// UserID 是发起改价的用户标识；审计列表按该字段隔离，不同用户互相看不到对方的改价历史。
	UserID int64
	// PurchaseID 是关联采购单主键；前置事实未确认时为 0，不得写入猜测值。
	PurchaseID int64
	// DraftID 是关联上架草稿主键，仅用于审计定位。
	DraftID int64
	// CookieID 是执行改价的账号标识；前置事实未确认时为空串。
	CookieID string
	// ItemID 是平台商品标识；前置事实未确认时为空串。
	ItemID string
	// BeforePriceCents 是改价前平台实际售价，单位为分；没有可信平台快照时为 0（不等于零元）。
	BeforePriceCents int64
	// AfterPriceCents 是改价后平台实际生效售价（分）：`applied` 为确认生效价；`skipped`/`rejected` 为 0；`uncertain` 可能带未确认回读价或 0。
	AfterPriceCents int64
	// FloorPriceCents 是当时生效的冻结底价，单位为分；底价未确认时为 0。
	FloorPriceCents int64
	// Status 是本次尝试的状态，取值 applied / rejected / uncertain / skipped；取值合法性由应用层校验。
	Status string
	// Source 是改价来源（manual 手动 / managed 托管）；空串在写入与读取时统一归一为 manual，兼容存量与既有手动路径。
	Source string
	// PlatformContacted 表示本次尝试是否真的向平台发出了请求；本地闸门拦下（skipped）时为 false。
	PlatformContacted bool
	// Reason 是中文原因摘要，禁止含任何账号凭证或商品标题正文；空串表示调用方未给出原因。
	Reason string
	// CreatedAtUnix 是事件时间（Unix 秒），由应用层按注入时钟写入，本层不改写。
	CreatedAtUnix int64
}

// ResaleRepriceEvents 是改价审计与频率统计仓储。
type ResaleRepriceEvents struct {
	// DB 是共享数据库连接池。
	DB *sql.DB
	// Dialect 是当前数据库方言，用于获取自增主键（PostgreSQL 走 RETURNING id）。
	// 它必须由组合根与其它仓储一起注入：本仓储与转卖其它仓储共用同一条取主键路径，
	// 单独靠驱动类型断言会与 insertReturningID 的方言判定产生两套口径。
	Dialect Dialect
}

// resaleRepriceEventColumns 是读取改价事件时统一使用的列清单。
// 列顺序必须与 scanResaleRepriceEvent 的扫描顺序完全一致，改动时两处同步。
const resaleRepriceEventColumns = `id,user_id,purchase_id,draft_id,cookie_id,item_id,` +
	`before_price_cents,after_price_cents,floor_price_cents,status,source,platform_contacted,reason,created_at_unix`

// resaleRepriceEventDefaultLimit 是调用方未给出有效条数时返回的事件条数。
// 与应用层熔断闸门的扫描窗口口径一致（单账号单日上限为 10 次，200 条足以覆盖数周内的全部尝试）；
// 窗口饱和会被应用层判为「无法确认安全」，因此默认值不得小于该窗口。
const resaleRepriceEventDefaultLimit = 200

// resaleRepriceEventMaxLimit 是单次列表查询允许返回的硬上限，防止一次拉取过多记录撑爆内存。
// 超出 `limit` 或该硬上限的部分直接截断不返回；接口响应为裸数组，不携带 `truncated`/`has_more` 标记，调用方不得假定已取全量。
const resaleRepriceEventMaxLimit = 1000

// scanResaleRepriceEvent 把一行查询结果读入改价事件模型。
// scanner 同时兼容 *sql.Row 与 *sql.Rows，便于单条读取与列表遍历复用同一份列顺序。
// 是否联系过平台的列按 bool 扫描：SQLite 的 INTEGER 0/1、MySQL 的 TINYINT(1) 与 PostgreSQL 的
// 原生 BOOLEAN 都由 database/sql 的转换层统一归一为 Go bool，三方言因此共用同一份扫描代码。
// 返回值是扫描出的事件与扫描错误（列类型或空值不匹配时错误非空）。
func scanResaleRepriceEvent(scanner interface{ Scan(...any) error }) (ResaleRepriceEvent, error) {
	// event 保存当前扫描出的改价事件。
	var event ResaleRepriceEvent
	// err 保存扫描该行时遇到的列类型或空值错误。
	err := scanner.Scan(&event.ID, &event.UserID, &event.PurchaseID, &event.DraftID,
		&event.CookieID, &event.ItemID, &event.BeforePriceCents, &event.AfterPriceCents,
		&event.FloorPriceCents, &event.Status, &event.Source, &event.PlatformContacted, &event.Reason, &event.CreatedAtUnix)
	return event, err
}

// Append 追加一条改价审计事件并返回带自增主键的副本。
//
// ctx 是调用方上下文，取消时写入中止且不留下半条记录；event 是待追加的审计事实，其 ID 字段被忽略。
// 返回值是补上自增主键的副本，其余字段与入参完全一致。
//
// 写入失败必须返回错误，不得静默丢弃审计事实：调用方据此把「审计缺失」附加到已确定的改价结果上。
// 取主键统一走仓库既有的 insertReturningID：PostgreSQL 用 INSERT ... RETURNING id，
// SQLite 与 MySQL 用 LastInsertId。本仓储不自行按驱动类型分流，避免与其它仓储的方言判定出现两套口径。
func (r *ResaleRepriceEvents) Append(ctx context.Context, event ResaleRepriceEvent) (ResaleRepriceEvent, error) {
	// source 是归一后的改价来源；空串按历史与手动路径约定归为 manual。
	source := event.Source
	if source == "" {
		source = "manual"
	}
	// id、insertErr 保存新写入事件的自增主键与写入错误；写入失败必须如实返回，不得吞掉审计事实。
	id, insertErr := insertReturningID(ctx, r.DB, r.Dialect,
		`INSERT INTO resale_reprice_events
		 (user_id, purchase_id, draft_id, cookie_id, item_id, before_price_cents, after_price_cents,
		  floor_price_cents, status, source, platform_contacted, reason, created_at_unix)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		event.UserID, event.PurchaseID, event.DraftID, event.CookieID, event.ItemID,
		event.BeforePriceCents, event.AfterPriceCents, event.FloorPriceCents, event.Status, source,
		event.PlatformContacted, event.Reason, event.CreatedAtUnix)
	if insertErr != nil {
		return ResaleRepriceEvent{}, fmt.Errorf("追加改价审计事件失败: %w", insertErr)
	}
	// stored 是补上主键后的副本；入参其余字段一律原样保留，本层不改写调用方给定的审计事实。
	stored := event
	stored.ID = id
	stored.Source = source
	return stored, nil
}

// CountPlatformContactsSince 统计该账号自 sinceUnix 起真正联系过平台的改价次数。
//
// ctx 是调用方上下文；cookieID 是被统计的账号标识；sinceUnix 是统计窗口起点（Unix 秒，含边界）。
// 返回值是该窗口内 platform_contacted 为真的事件条数。
//
// 只有真正联系过平台的事件计入：本地闸门拦下（skipped，platform_contacted 为 false）的事件
// 没有发出任何平台请求，计入会让频率闸门把「被拦下的尝试」也算作平台压力。
// 边界等于 sinceUnix 的事件计入：调用方用「当前时间减一天」作为起点，恰好落在起点上的联系属于
// 窗口内，漏计会让单日上限被突破。
// cookieID 为空串时返回 0 且不报错：空账号不可能有任何联系事实，短路返回避免无谓查询。
func (r *ResaleRepriceEvents) CountPlatformContactsSince(ctx context.Context, cookieID string, sinceUnix int64) (int, error) {
	if cookieID == "" {
		return 0, nil
	}
	// total 保存窗口内真正联系过平台的事件条数。
	var total int
	// err 保存统计查询的数据库错误；条件绑定 bool 而不是整数，PostgreSQL 的原生 BOOLEAN 列不接受整数比较。
	err := r.DB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM resale_reprice_events
		 WHERE cookie_id=? AND platform_contacted=? AND created_at_unix>=?`,
		cookieID, true, sinceUnix).Scan(&total)
	if err != nil {
		return 0, fmt.Errorf("统计账号平台联系次数失败: %w", err)
	}
	return total, nil
}

// LastPlatformContactAt 返回该账号最近一次真正联系平台的时间（Unix 秒）。
//
// ctx 是调用方上下文；cookieID 是被查询的账号标识。
// 返回值是最大事件时间；从未联系过时返回 0，0 表示「没有联系事实」而不等于 1970 年。
//
// 只看 platform_contacted 为真的事件：skipped 事件不联系平台，若把它计入「最近一次联系」，
// 一次被本地闸门拦下的尝试就会把已经永久熔断的账号悄悄复位。
// cookieID 为空串时返回 0 且不报错：空账号不可能有任何联系事实。
func (r *ResaleRepriceEvents) LastPlatformContactAt(ctx context.Context, cookieID string) (int64, error) {
	if cookieID == "" {
		return 0, nil
	}
	// lastContactAt 保存最近一次联系时间；查询无行时保持 0，即「没有联系事实」。
	var lastContactAt int64
	// err 保存查询的数据库错误；条件绑定 bool 以兼容 PostgreSQL 的原生 BOOLEAN 列。
	err := r.DB.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(created_at_unix),0) FROM resale_reprice_events
		 WHERE cookie_id=? AND platform_contacted=?`,
		cookieID, true).Scan(&lastContactAt)
	if err != nil {
		return 0, fmt.Errorf("读取账号最近平台联系时间失败: %w", err)
	}
	return lastContactAt, nil
}

// ListByUser 按时间倒序返回用户名下的改价事件，limit <= 0 时用默认上限。
//
// ctx 是调用方上下文；userID 是事件归属用户；limit 是期望条数，小于等于 0 时使用默认上限，
// 超过硬上限时截断到硬上限。
// 返回值按事件时间倒序排列，同秒写入时按主键倒序保证稳定次序；没有事件时返回空切片而不是 nil。
//
// 归属必须带 user_id 过滤且在 SQL 内完成：审计事件含成交金额与账号标识，跨用户泄漏等于泄漏经营数据。
// userID 非正时返回空切片且不报错：0 与负数都不是任何真实用户的主键，短路返回避免误读全表。
func (r *ResaleRepriceEvents) ListByUser(ctx context.Context, userID int64, limit int) ([]ResaleRepriceEvent, error) {
	if userID <= 0 {
		return []ResaleRepriceEvent{}, nil
	}
	// boundedLimit 是收敛后的返回条数：未指定时用默认值，过大时压到硬上限。
	boundedLimit := resaleRepriceEventDefaultLimit
	if limit > 0 {
		boundedLimit = limit
	}
	if boundedLimit > resaleRepriceEventMaxLimit {
		boundedLimit = resaleRepriceEventMaxLimit
	}
	// rows、err 保存按事件时间倒序的查询结果与数据库错误。
	rows, err := r.DB.QueryContext(ctx,
		`SELECT `+resaleRepriceEventColumns+` FROM resale_reprice_events
		 WHERE user_id=? ORDER BY created_at_unix DESC, id DESC LIMIT ?`,
		userID, boundedLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// events 保存读取到的改价事件；初始化为空切片，让「没有事件」序列化为空数组而不是 null。
	events := []ResaleRepriceEvent{}
	for rows.Next() {
		// event、scanErr 保存当前行及其扫描错误。
		event, scanErr := scanResaleRepriceEvent(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		events = append(events, event)
	}
	// rowsErr 保存遍历结束后的游标错误，避免把中断的读取当成完整结果。
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	return events, nil
}
