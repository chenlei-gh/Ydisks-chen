package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// AIReversePricingRun 是一次「先拍后砍」反向自动改订单价的终态决策审计事实；金额单位一律为分。
//
// 本表既是人工核对的审计留痕，也是「单账号日上限」的权威数据源，因此追加式写入、只新增不覆盖：
// 任何改写都会让日上限统计与人工核对依据失效。
// 记录绝不包含账号 Cookie、Token、签名等任何凭证，也不包含商品标题与描述正文，只存标识与金额。
//
// (CookieID, QuoteID) 唯一：同一条 AI 报价只能产生一次终态决策，这是「禁止自动重放同一报价」的数据层保证。
// 重复写入必须显式报错而不是静默覆盖或静默忽略，否则第二次决策会无声抹掉第一次的结论。
type AIReversePricingRun struct {
	// ID 是审计记录主键，追加前为 0。
	ID int64
	// CookieID 是执行反向改价的账号标识。
	CookieID string
	// QuoteID 是本次决策消费的 AI 报价主键；它与 CookieID 共同构成唯一约束，防止同一报价被重放。
	QuoteID int64
	// ChatID 是产生该报价的会话标识；候选歧义时用于人工定位是哪一次聊天谈拢的价格。
	ChatID string
	// BuyerID 是买家标识，只存平台标识本身。
	BuyerID string
	// ItemID 是商品标识，只存平台标识本身。
	ItemID string
	// OrderID 是本次决策作用到的订单标识；候选歧义或无候选时为空串，表示没有锁定任何订单。
	OrderID string
	// PriceCents 是本次向平台提交的目标总价，单位为分；0 表示本次没有向平台提交任何目标价（不等于零元）。
	PriceCents int64
	// Status 是本次决策的终态，取值 adjusted / failed / needs_review / skipped；取值合法性由应用层校验。
	Status string
	// ErrorMessage 是中文原因摘要，禁止含任何账号凭证或商品标题正文；空串表示调用方未给出原因。
	ErrorMessage string
	// CreatedAtUnix 是决策时间（Unix 秒），由应用层按 UTC 时钟写入，本层不改写；日上限按该列统计。
	CreatedAtUnix int64
}

// AIReversePricingRuns 是反向改价的审计留痕与日上限统计仓储。
type AIReversePricingRuns struct {
	// DB 是共享数据库连接池。
	DB *sql.DB
	// Dialect 是当前数据库方言，用于获取自增主键（PostgreSQL 走 RETURNING id）。
	// 它必须与其它仓储一起注入：本仓储与转卖改价审计共用同一条取主键路径，
	// 单独靠驱动类型断言会与 insertReturningID 的方言判定产生两套口径。
	Dialect Dialect
}

// aiReversePricingRunColumns 是读取反向改价审计记录时统一使用的列清单。
// 列顺序必须与 scanAIReversePricingRun 的扫描顺序完全一致，改动时两处同步。
const aiReversePricingRunColumns = `id,cookie_id,quote_id,chat_id,buyer_id,item_id,order_id,` +
	`price_cents,status,error_message,created_at_unix`

// aiReversePricingRunDefaultLimit 是调用方未给出有效条数时返回的记录条数。
// 日上限为每账号每天 5 次，200 条足以覆盖数周内的全部决策，供人工核对与测试断言使用。
const aiReversePricingRunDefaultLimit = 200

// aiReversePricingRunMaxLimit 是单次列表查询允许返回的硬上限，防止一次拉取过多记录撑爆内存。
// 超出时直接截断为该上限而不是报错；被截断的部分由调用方在响应里显式标记，不允许静默丢数据。
const aiReversePricingRunMaxLimit = 1000

// scanAIReversePricingRun 把一行查询结果读入反向改价审计模型。
// scanner 同时兼容 *sql.Row 与 *sql.Rows，便于单条读取与列表遍历复用同一份列顺序。
// 返回值是扫描出的记录与扫描错误（列类型或空值不匹配时错误非空）。
func scanAIReversePricingRun(scanner interface{ Scan(...any) error }) (AIReversePricingRun, error) {
	// run 保存当前扫描出的反向改价审计记录。
	var run AIReversePricingRun
	// err 保存扫描该行时遇到的列类型或空值错误。
	err := scanner.Scan(&run.ID, &run.CookieID, &run.QuoteID, &run.ChatID, &run.BuyerID, &run.ItemID,
		&run.OrderID, &run.PriceCents, &run.Status, &run.ErrorMessage, &run.CreatedAtUnix)
	return run, err
}

// Append 追加一条反向改价审计记录并返回带自增主键的副本。
//
// ctx 是调用方上下文，取消时写入中止且不留下半条记录；run 是待追加的审计事实，其 ID 字段被忽略。
// 返回值是补上自增主键的副本，其余字段与入参完全一致。
//
// 本方法使用纯 INSERT，不使用任何 UPSERT 或「冲突即忽略」语法：
// (cookie_id, quote_id) 冲突意味着同一条报价被第二次终态决策，调用方必须立刻知道，
// 静默覆盖会抹掉第一次结论，静默忽略会让日上限统计少算一次真实决策。
// 取主键统一走仓库既有的 insertReturningID：PostgreSQL 用 INSERT ... RETURNING id，
// SQLite 与 MySQL 用 LastInsertId；本仓储不自行按驱动类型分流。
func (r *AIReversePricingRuns) Append(ctx context.Context, run AIReversePricingRun) (AIReversePricingRun, error) {
	// id、insertErr 保存新写入记录的自增主键与写入错误；写入失败必须如实返回，不得吞掉审计事实。
	id, insertErr := insertReturningID(ctx, r.DB, r.Dialect,
		`INSERT INTO ai_reverse_pricing_runs
		 (cookie_id, quote_id, chat_id, buyer_id, item_id, order_id, price_cents, status, error_message, created_at_unix)
		 VALUES (?,?,?,?,?,?,?,?,?,?)`,
		run.CookieID, run.QuoteID, run.ChatID, run.BuyerID, run.ItemID, run.OrderID,
		run.PriceCents, run.Status, run.ErrorMessage, run.CreatedAtUnix)
	if insertErr != nil {
		return AIReversePricingRun{}, fmt.Errorf("追加反向改价审计记录失败: %w", insertErr)
	}
	// stored 是补上主键后的副本；入参其余字段一律原样保留，本层不改写调用方给定的审计事实。
	stored := run
	stored.ID = id
	return stored, nil
}

// FindByQuote 读取指定账号下某条 AI 报价已经产生的终态决策。
//
// ctx 是调用方上下文；cookieID 是决策归属账号；quoteID 是 AI 报价主键。
// 返回值是该报价的终态决策记录；该报价还没有任何决策时返回 nil 且不报错。
//
// 本方法是「禁止自动重放同一报价」在应用层的预检：同一条报价只能产生一次终态决策，
// 重复到达的事件（例如反复命中日上限）必须先查到已有决策并直接停止，
// 而不是再次写入审计撞上 (cookie_id, quote_id) 唯一约束。
// 归属必须带 cookie_id 过滤：审计记录含成交金额，跨账号读取等于泄漏经营数据。
func (r *AIReversePricingRuns) FindByQuote(ctx context.Context, cookieID string, quoteID int64) (*AIReversePricingRun, error) {
	if cookieID == "" || quoteID <= 0 {
		return nil, nil
	}
	// run 保存查询到的终态决策；查询无行时 scanErr 为 sql.ErrNoRows，调用方应理解为「尚未决策」。
	run, scanErr := scanAIReversePricingRun(r.DB.QueryRowContext(ctx,
		`SELECT `+aiReversePricingRunColumns+` FROM ai_reverse_pricing_runs
		 WHERE cookie_id=? AND quote_id=?`, cookieID, quoteID))
	if errors.Is(scanErr, sql.ErrNoRows) {
		return nil, nil
	}
	if scanErr != nil {
		return nil, fmt.Errorf("查询反向改价报价决策失败: %w", scanErr)
	}
	return &run, nil
}

// CountSince 统计该账号自 sinceUnix 起已经产生的反向改价决策条数。
//
// ctx 是调用方上下文；cookieID 是被统计的账号标识；sinceUnix 是统计窗口起点（Unix 秒，含边界）。
// 返回值是该窗口内的记录条数。
//
// 统计口径是「全部终态决策」而不是「真正联系过平台的决策」：
// 日上限的作用是限制账号每天被本能力触达的次数，被本地闸门拦下的 skipped 决策同样消耗一次额度，
// 否则一次反复被拦下的尝试会在闸门层面永远不计数，调用方就能无限制地反复查询候选订单。
// 边界等于 sinceUnix 的记录计入：调用方用「当前时间减一天」作为起点，恰好落在起点上的决策属于
// 窗口内，漏计会让单日上限被突破。
// cookieID 为空串时返回 0 且不报错：空账号不可能有任何决策事实，短路返回避免无谓查询。
func (r *AIReversePricingRuns) CountSince(ctx context.Context, cookieID string, sinceUnix int64) (int, error) {
	if cookieID == "" {
		return 0, nil
	}
	// total 保存窗口内的决策记录条数。
	var total int
	// err 保存统计查询的数据库错误。
	err := r.DB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM ai_reverse_pricing_runs
		 WHERE cookie_id=? AND created_at_unix>=?`,
		cookieID, sinceUnix).Scan(&total)
	if err != nil {
		return 0, fmt.Errorf("统计账号反向改价决策次数失败: %w", err)
	}
	return total, nil
}

// ListByCookie 按时间倒序返回指定账号的反向改价审计记录，limit <= 0 时用默认上限。
//
// ctx 是调用方上下文；cookieID 是记录归属账号；limit 是期望条数，小于等于 0 时使用默认上限，
// 超过硬上限时截断到硬上限。
// 返回值按决策时间倒序排列，同秒写入时按主键倒序保证稳定次序；没有记录时返回空切片而不是 nil。
//
// 归属必须带 cookie_id 过滤且在 SQL 内完成：审计记录含成交金额与账号标识，跨账号泄漏等于泄漏经营数据。
// cookieID 为空串时返回空切片且不报错：空账号不可能有任何决策事实，短路返回避免误读全表。
func (r *AIReversePricingRuns) ListByCookie(ctx context.Context, cookieID string, limit int) ([]AIReversePricingRun, error) {
	if cookieID == "" {
		return []AIReversePricingRun{}, nil
	}
	// boundedLimit 是收敛后的返回条数：未指定时用默认值，过大时压到硬上限。
	boundedLimit := aiReversePricingRunDefaultLimit
	if limit > 0 {
		boundedLimit = limit
	}
	if boundedLimit > aiReversePricingRunMaxLimit {
		boundedLimit = aiReversePricingRunMaxLimit
	}
	// rows、err 保存按决策时间倒序的查询结果与数据库错误。
	rows, err := r.DB.QueryContext(ctx,
		`SELECT `+aiReversePricingRunColumns+` FROM ai_reverse_pricing_runs
		 WHERE cookie_id=? ORDER BY created_at_unix DESC, id DESC LIMIT ?`,
		cookieID, boundedLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// runs 保存读取到的审计记录；初始化为空切片，让「没有记录」序列化为空数组而不是 null。
	runs := []AIReversePricingRun{}
	for rows.Next() {
		// run、scanErr 保存当前行及其扫描错误。
		run, scanErr := scanAIReversePricingRun(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		runs = append(runs, run)
	}
	// rowsErr 保存遍历结束后的游标错误，避免把中断的读取当成完整结果。
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	return runs, nil
}
