package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// 简报运行状态常量；与 resale_daily_brief_runs.status 列取值一致。
const (
	// BriefRunStatusRunning 表示本次简报已认领、正在生成或等待落库通知。
	BriefRunStatusRunning = "running"
	// BriefRunStatusSucceeded 表示本次简报正文已成功生成并落库；当日同 run_key 永不重跑。
	BriefRunStatusSucceeded = "succeeded"
	// BriefRunStatusFailed 表示本次简报在指标读取或落库阶段失败，可按租约间隔重试。
	BriefRunStatusFailed = "failed"
)

// resaleDailyBriefColumns 是 resale_daily_brief_runs 固定 23 列 SELECT 顺序；所有行扫描必须严格对齐。
// 顺序：id, user_id, run_key, run_date, trigger_source, status, window_start_unix, window_end_unix,
// seven_day_start_unix, seven_day_end_unix, text_source, title, body, metrics_json, ai_note,
// channel_count, notified, error_kind, attempt_count, started_at_unix, finished_at_unix, created_at_unix, updated_at_unix。
const resaleDailyBriefColumns = `id, user_id, run_key, run_date, trigger_source, status, window_start_unix, window_end_unix, seven_day_start_unix, seven_day_end_unix, text_source, title, body, metrics_json, ai_note, channel_count, notified, error_kind, attempt_count, started_at_unix, finished_at_unix, created_at_unix, updated_at_unix`

// briefMaxAttemptsPerDay 是同一 run_key 单日自动尝试上限（含首次与 stale 接管）；达到后当日不再认领。
const briefMaxAttemptsPerDay int64 = 3

// briefRetryIntervalSeconds 是失败重试与 stale running 接管的最小租约间隔（秒）；时钟回拨同样视为未过期。
const briefRetryIntervalSeconds int64 = 600

// briefMaxScreeningAmountCents 是单笔金额计费前的安全上限（分）；先截断再乘费率，避免 SQL 乘法溢出。
const briefMaxScreeningAmountCents int64 = math.MaxInt64 / 10000

// salesWindowWhereSQL 是窗口内未退货成交的公共过滤条件；COUNT 与 SUM 聚合共用同一常量，保证口径唯一。
const salesWindowWhereSQL = "s.returned=0 AND s.sold_at_unix>=? AND s.sold_at_unix<?"

// briefBpsScaledSumSQL 是按万分比费率对单笔金额先截断再计费的求和表达式；平台费与预估退货损耗共用。
// 占位符顺序：金额上限、费率、金额上限、金额上限、费率。
const briefBpsScaledSumSQL = `COALESCE(SUM(CASE WHEN s.amount_cents > 0 AND s.amount_cents <= ? THEN (s.amount_cents * ?) / 10000 WHEN s.amount_cents > ? THEN ( ? * ? ) / 10000 ELSE 0 END), 0)`

// briefConflictRereadAttempts 是插入冲突回滚后非事务重读的最大次数；WAL 下胜者可能尚未提交，需要有界等待。
const briefConflictRereadAttempts = 100

// briefRunInsertSQL 是台账除自增 id 外 22 列的插入语句；定时认领与手动创建共用，占位符顺序与 insertBriefRunRow 参数一致。
const briefRunInsertSQL = `INSERT INTO resale_daily_brief_runs (user_id, run_key, run_date, trigger_source, status, window_start_unix, window_end_unix, seven_day_start_unix, seven_day_end_unix, text_source, title, body, metrics_json, ai_note, channel_count, notified, error_kind, attempt_count, started_at_unix, finished_at_unix, created_at_unix, updated_at_unix) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`

// ResaleDailyBrief 提供每日经营简报运行台账读写与本地只读指标聚合。
type ResaleDailyBrief struct {
	// DB 是数据库连接池，由 Store 在构造时注入。
	DB *sql.DB
	// Dialect 是数据库方言，用于生成安全引号与跨方言兼容 SQL。
	Dialect Dialect
}

// ResaleDailyBriefRun 是一条每日简报运行台账记录，对应 resale_daily_brief_runs 的 23 列。
type ResaleDailyBriefRun struct {
	// ID 是自增主键。
	ID int64
	// UserID 是运行归属的本地用户主键。
	UserID int64
	// RunKey 是同一用户内唯一的运行幂等键（定时 daily:YYYY-MM-DD，手动 manual:<hex>）。
	RunKey string
	// RunDate 是东八区触发日期，格式 YYYY-MM-DD。
	RunDate string
	// TriggerSource 是触发来源：scheduled、manual 或 preview。
	TriggerSource string
	// Status 是运行状态：running、succeeded 或 failed。
	Status string
	// WindowStartUnix 是昨日窗口起点（含），Unix 秒。
	WindowStartUnix int64
	// WindowEndUnix 是昨日窗口终点（不含），Unix 秒。
	WindowEndUnix int64
	// SevenDayStartUnix 是近 7 日窗口起点（含），Unix 秒。
	SevenDayStartUnix int64
	// SevenDayEndUnix 是近 7 日窗口终点（不含），Unix 秒。
	SevenDayEndUnix int64
	// TextSource 是正文点评来源：ai 或 rule。
	TextSource string
	// Title 是简报标题。
	Title string
	// Body 是简报纯文本正文。
	Body string
	// MetricsJSON 是本次生成的聚合指标 JSON 文本。
	MetricsJSON string
	// AINote 是 AI 点评降级或合规说明；正常 AI 文本或无需说明时为空串。
	AINote string
	// ChannelCount 是本次入队通知的目标渠道数。
	ChannelCount int64
	// Notified 表示是否至少有 1 个渠道成功提交入队。
	Notified bool
	// ErrorKind 是失败分类闭集标签；非 failed 状态为空串。
	ErrorKind string
	// AttemptCount 是该 run_key 已累计的尝试次数。
	AttemptCount int64
	// StartedAtUnix 是本轮开始时间，Unix 秒；用于 10 分钟租约判定。
	StartedAtUnix int64
	// FinishedAtUnix 是本轮结束时间，Unix 秒；未结束为 0。
	FinishedAtUnix int64
	// CreatedAtUnix 是行创建时间，Unix 秒。
	CreatedAtUnix int64
	// UpdatedAtUnix 是行最后更新时间，Unix 秒。
	UpdatedAtUnix int64
}

// ResaleBriefSalesAggregate 是窗口内未退货成交的毛利与扣费聚合；金额单位为分。
type ResaleBriefSalesAggregate struct {
	// SaleCount 是窗口内未退货成交单数（含缺失采购关联的成交）。
	SaleCount int64
	// GrossCents 是窗口毛利合计：成交额减买入价、买入运费与有效卖出运费。
	GrossCents int64
	// PlatformFeeCents 是按安全费率计算的平台服务费合计（分）。
	PlatformFeeCents int64
	// ExpectedReturnLossCents 是按安全费率计算的预估退货损耗合计（分）。
	ExpectedReturnLossCents int64
	// UnknownCostSales 是缺失采购台账关联的成交单数。
	UnknownCostSales int64
}

// PressureCandidateRow 是压货候选采购单预筛行；金额单位为分。
type PressureCandidateRow struct {
	// PurchaseID 是采购单主键。
	PurchaseID int64
	// Title 是采购单商品标题。
	Title string
	// ListedAtUnix 是上架时间，Unix 秒。
	ListedAtUnix int64
	// ExpectedPriceCents 是期望出售价，分。
	ExpectedPriceCents int64
	// FloorPriceCents 是成本保护底价，分。
	FloorPriceCents int64
}

// BriefReconcileRow 是一条待人工核对的对账记录行。
type BriefReconcileRow struct {
	// ID 是对账记录主键。
	ID int64
	// CaseType 是对账差异类型编码。
	CaseType string
	// OrderID 是平台订单号。
	OrderID string
	// AmountCents 是对账差异或涉及金额，单位分。
	AmountCents int64
	// Reason 是对账原因文本。
	Reason string
	// UpdatedAtUnix 是记录最后更新时间，Unix 秒。
	UpdatedAtUnix int64
}

// ResaleBriefAIUsageRow 是窗口内 AI 用量与近 7 日去噪降级批次聚合。
type ResaleBriefAIUsageRow struct {
	// ResaleCalls 是窗口内转卖 AI 调用次数。
	ResaleCalls int64
	// ResaleFailedCalls 是窗口内转卖 AI 失败次数。
	ResaleFailedCalls int64
	// ResaleTotalTokens 是窗口内转卖 AI 总 token 数。
	ResaleTotalTokens int64
	// AccountCalls 是窗口内账号级 AI 调用次数。
	AccountCalls int64
	// AccountFailedCalls 是窗口内账号级 AI 失败次数。
	AccountFailedCalls int64
	// AccountTotalTokens 是窗口内账号级 AI 总 token 数。
	AccountTotalTokens int64
	// DenoiseDegradedBatches 是按 [sevenDayStartUnix, windowEndUnix) 统计的去噪规则降级批次数。
	DenoiseDegradedBatches int64
}

// ResaleCategorySaleSampleRow 是 James-Stein 品类让幅收缩使用的单笔成交样本。
type ResaleCategorySaleSampleRow struct {
	// Category 是关联采购单类目（未关联时为空串）。
	Category string
	// AmountCents 是实际成交金额，单位分。
	AmountCents int64
	// ExpectedPriceCents 是期望售价，单位分。
	ExpectedPriceCents int64
	// Returned 表示该成交是否已标记退货。
	Returned bool
}

// ResaleSoldProfitSampleRow 是未退货成交的单品利润与资金占用样本。
type ResaleSoldProfitSampleRow struct {
	// Category 是关联采购单类目（未关联时为空串）。
	Category string
	// AmountCents 是成交金额，单位分。
	AmountCents int64
	// BuyPriceCents 是买入单价，单位分。
	BuyPriceCents int64
	// BuyShippingCents 是买入运费，单位分。
	BuyShippingCents int64
	// SellShippingCents 是卖出运费，单位分；0 表示使用默认兜底。
	SellShippingCents int64
}

// ResaleListedCandidateRow 是 MVT 观察使用的当前在售候选采购单行。
type ResaleListedCandidateRow struct {
	// PurchaseID 是采购单主键。
	PurchaseID int64
	// Title 是商品标题。
	Title string
	// Category 是类目文本。
	Category string
	// ListedAtUnix 是上架时间，Unix 秒。
	ListedAtUnix int64
	// ExpectedPriceCents 是期望售价，单位分。
	ExpectedPriceCents int64
	// FloorPriceCents 是底价，单位分。
	FloorPriceCents int64
	// BuyPriceCents 是买入单价，单位分。
	BuyPriceCents int64
	// BuyShippingCents 是买入运费，单位分。
	BuyShippingCents int64
	// SellShippingCents 是卖出运费，单位分。
	SellShippingCents int64
}

// ClaimScheduledBriefRun 在事务内按原子条件认领指定 (userID, runKey) 的定时简报任务。
// 已成功行永不重跑；未结束或失败行须同时满足 attempt_count<3 且距 started_at_unix 已过 600 秒。
// 注意：已成功状态判断行必须独立成行且全文件唯一，供变异测试锚定。
func (d *ResaleDailyBrief) ClaimScheduledBriefRun(ctx context.Context, userID int64, runKey, runDate string, nowUnix int64) (ResaleDailyBriefRun, bool, error) {
	// tx 是认领事务：SELECT 与条件 UPDATE 同事务执行，跨方言并发由 CAS 条件兜底。
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return ResaleDailyBriefRun{}, false, err
	}
	defer tx.Rollback()
	// row 是从数据库扫描出的既有简报台账行，用于判断防重状态与租约是否过期。
	var row ResaleDailyBriefRun
	// scanErr 是既有行扫描结果；sql.ErrNoRows 表示该 run_key 尚未建行，走新建分支。
	scanErr := scanResaleDailyBriefRun(tx.QueryRowContext(ctx, `SELECT `+resaleDailyBriefColumns+` FROM resale_daily_brief_runs WHERE user_id=? AND run_key=?`, userID, runKey), &row)
	if errors.Is(scanErr, sql.ErrNoRows) {
		// created 是按定时首跑口径初始化的新台账行；窗口与正文留空待生成阶段回填。
		created := ResaleDailyBriefRun{
			UserID: userID, RunKey: runKey, RunDate: runDate,
			TriggerSource: "scheduled", Status: BriefRunStatusRunning,
			TextSource: "rule", MetricsJSON: "{}",
			AttemptCount: 1, StartedAtUnix: nowUnix, CreatedAtUnix: nowUnix, UpdatedAtUnix: nowUnix,
		}
		// newID、insertErr 是新行自增主键与插入失败原因；并发冲突时回滚改走非事务重读。
		newID, insertErr := insertBriefRunRow(ctx, tx, d.Dialect, created)
		if insertErr != nil {
			if !isBriefClaimConflict(insertErr) {
				return ResaleDailyBriefRun{}, false, insertErr
			}
			// rollbackErr 是冲突后回滚本事务的结果；事务已结束视为正常。
			if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
				return ResaleDailyBriefRun{}, false, rollbackErr
			}
			// existing、readErr 是重读到的胜者行与读取失败原因；读到即放弃本次认领。
			existing, readErr := d.rereadBriefRunAfterConflict(ctx, userID, runKey)
			if readErr != nil {
				return ResaleDailyBriefRun{}, false, readErr
			}
			return existing, false, nil
		}
		created.ID = newID
		// commitErr 是新建行落库提交结果；提交失败不能宣称认领成功。
		if commitErr := tx.Commit(); commitErr != nil {
			return ResaleDailyBriefRun{}, false, commitErr
		}
		return created, true, nil
	}
	if scanErr != nil {
		return ResaleDailyBriefRun{}, false, scanErr
	}
	// 已成功当日永不重跑：只读返回既有行，不触发任何更新。
	if row.Status == BriefRunStatusSucceeded {
		return commitBriefClaimReadOnly(tx, row)
	}
	// 当日自动尝试总数已达上限（含 stale running），不再认领。
	if row.AttemptCount >= briefMaxAttemptsPerDay {
		return commitBriefClaimReadOnly(tx, row)
	}
	// 租约或重试间隔未过 10 分钟（时钟回拨同样视为未过期），拒绝认领。
	if nowUnix-row.StartedAtUnix < briefRetryIntervalSeconds {
		return commitBriefClaimReadOnly(tx, row)
	}
	// res、updateErr 是 CAS 接管更新结果；WHERE 条件保证 succeeded、次数上限与租约在并发下仍不被突破。
	res, updateErr := tx.ExecContext(ctx, `UPDATE resale_daily_brief_runs SET status='running', started_at_unix=?, finished_at_unix=0, updated_at_unix=?, attempt_count=attempt_count+1, error_kind='' WHERE id=? AND status<>'succeeded' AND attempt_count<? AND started_at_unix<=?`, nowUnix, nowUnix, row.ID, briefMaxAttemptsPerDay, nowUnix-briefRetryIntervalSeconds)
	if updateErr != nil {
		return ResaleDailyBriefRun{}, false, updateErr
	}
	// affected、affectedErr 是 CAS 命中行数；为 0 说明并发对手已抢先更新，本次放弃认领。
	affected, affectedErr := res.RowsAffected()
	if affectedErr != nil {
		return ResaleDailyBriefRun{}, false, affectedErr
	}
	// commitErr 是 CAS 分支提交结果；无论是否命中都必须结束事务。
	if commitErr := tx.Commit(); commitErr != nil {
		return ResaleDailyBriefRun{}, false, commitErr
	}
	if affected != 1 {
		return row, false, nil
	}
	row.Status = BriefRunStatusRunning
	row.StartedAtUnix = nowUnix
	row.FinishedAtUnix = 0
	row.UpdatedAtUnix = nowUnix
	row.AttemptCount++
	row.ErrorKind = ""
	return row, true, nil
}

// CreateManualBriefRun 直接插入一条手动触发的 running 简报行并返回带主键的记录。
func (d *ResaleDailyBrief) CreateManualBriefRun(ctx context.Context, run ResaleDailyBriefRun) (ResaleDailyBriefRun, error) {
	run.Status = BriefRunStatusRunning
	run.AttemptCount = 1
	if run.TriggerSource == "" {
		run.TriggerSource = "manual"
	}
	if run.TextSource == "" {
		run.TextSource = "rule"
	}
	if run.MetricsJSON == "" {
		run.MetricsJSON = "{}"
	}
	// id、err 是新行自增主键与插入失败原因；手动行不查旧行、不受每日尝试上限约束。
	id, err := insertBriefRunRow(ctx, d.DB, d.Dialect, run)
	if err != nil {
		return ResaleDailyBriefRun{}, err
	}
	run.ID = id
	return run, nil
}

// CompleteBriefRun 把 running 行原子更新为 succeeded 并写入正文、指标 JSON 与窗口边界；非 running 行返回错误。
func (d *ResaleDailyBrief) CompleteBriefRun(ctx context.Context, runID int64, title, body, textSource, aiNote, metricsJSON string, windowStartUnix, windowEndUnix, sevenDayStartUnix, sevenDayEndUnix, finishedAtUnix int64) error {
	// res、err 是条件更新结果；WHERE status='running' 防止覆盖已成功或已失败行。
	res, err := d.DB.ExecContext(ctx, `UPDATE resale_daily_brief_runs SET status='succeeded', title=?, body=?, text_source=?, ai_note=?, metrics_json=?, window_start_unix=?, window_end_unix=?, seven_day_start_unix=?, seven_day_end_unix=?, finished_at_unix=?, updated_at_unix=?, error_kind='' WHERE id=? AND status='running'`, title, body, textSource, aiNote, metricsJSON, windowStartUnix, windowEndUnix, sevenDayStartUnix, sevenDayEndUnix, finishedAtUnix, finishedAtUnix, runID)
	if err != nil {
		return err
	}
	// affected、affectedErr 是命中行数；必须恰为 1，否则说明行不存在或已不在 running 状态。
	affected, affectedErr := res.RowsAffected()
	if affectedErr != nil {
		return affectedErr
	}
	if affected != 1 {
		return fmt.Errorf("complete brief run %d: expected 1 running row updated, got %d", runID, affected)
	}
	return nil
}

// UpdateBriefRunNotification 回写已落库简报的通知渠道数与是否已入队标记。
func (d *ResaleDailyBrief) UpdateBriefRunNotification(ctx context.Context, runID int64, channelCount int64, notified bool, updatedAtUnix int64) error {
	// err 是通知标记回写失败原因；上层只记日志不改 succeeded 状态。
	_, err := d.DB.ExecContext(ctx, `UPDATE resale_daily_brief_runs SET channel_count=?, notified=?, updated_at_unix=? WHERE id=?`, channelCount, notified, updatedAtUnix, runID)
	return err
}

// FailBriefRun 仅把仍处于 running 的行更新为 failed；绝不覆盖已 succeeded 的行。
func (d *ResaleDailyBrief) FailBriefRun(ctx context.Context, runID int64, errorKind string, finishedAtUnix int64) error {
	// err 是失败态写入结果；WHERE status='running' 保证已成功行不被覆盖，0 行命中不视为错误。
	_, err := d.DB.ExecContext(ctx, `UPDATE resale_daily_brief_runs SET status='failed', error_kind=?, finished_at_unix=?, updated_at_unix=? WHERE id=? AND status='running'`, errorKind, finishedAtUnix, finishedAtUnix, runID)
	return err
}

// ListBriefRuns 按主键倒序返回该用户最近 limit 条简报记录（非 nil 切片）。
func (d *ResaleDailyBrief) ListBriefRuns(ctx context.Context, userID int64, limit int) ([]ResaleDailyBriefRun, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	// rows、err 是按主键倒序的台账查询结果集。
	rows, err := d.DB.QueryContext(ctx, `SELECT `+resaleDailyBriefColumns+` FROM resale_daily_brief_runs WHERE user_id=? ORDER BY id DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// runs 初始化为非 nil 切片，保证无记录时上层序列化为空数组。
	runs := make([]ResaleDailyBriefRun, 0, limit)
	for rows.Next() {
		// run 承接当前扫描出的台账行。
		var run ResaleDailyBriefRun
		// scanErr 是当前行 23 列扫描失败原因。
		if scanErr := scanResaleDailyBriefRun(rows, &run); scanErr != nil {
			return nil, scanErr
		}
		runs = append(runs, run)
	}
	// iterErr 是迭代过程中被延迟暴露的查询错误。
	if iterErr := rows.Err(); iterErr != nil {
		return nil, iterErr
	}
	return runs, nil
}

// GetWindowSalesAggregate 在 [startUnix, endUnix) 半开窗口内聚合未退货成交毛利、平台费与预估退货损耗。
// 窗口未退货与半开时间条件必须提取为同一常量并全文件只出现一次，供 COUNT 与 SUM 复用及变异测试锚定。
func (d *ResaleDailyBrief) GetWindowSalesAggregate(ctx context.Context, userID, startUnix, endUnix, defaultSellShippingCents int64, platformFeeBps, returnLossBps int) (ResaleBriefSalesAggregate, error) {
	// safeFeeBps、safeReturnBps 是钳到 [0,10000] 的安全费率，防止负费率或超万分比口径进入 SQL。
	safeFeeBps, safeReturnBps := clampBriefBps(platformFeeBps), clampBriefBps(returnLossBps)
	// defaultShip 是卖出运费兜底值；负数按 0 处理，避免毛利被负运费虚增。
	defaultShip := defaultSellShippingCents
	if defaultShip < 0 {
		defaultShip = 0
	}
	// aggSQL 的占位符顺序：SELECT 列表中的兜底运费与两组计费参数在前，WHERE 的用户与窗口边界在后。
	aggSQL := `SELECT COUNT(*), COALESCE(SUM(s.amount_cents),0), COALESCE(SUM(COALESCE(p.buy_price_cents,0)),0), COALESCE(SUM(COALESCE(p.buy_shipping_cents,0)),0), COALESCE(SUM(CASE WHEN COALESCE(p.sell_shipping_cents,0)<>0 THEN p.sell_shipping_cents ELSE ? END),0), COUNT(p.id), ` + briefBpsScaledSumSQL + `, ` + briefBpsScaledSumSQL + ` FROM resale_sales s LEFT JOIN resale_purchases p ON p.id=s.purchase_id AND p.user_id=s.user_id WHERE s.user_id=? AND ` + salesWindowWhereSQL
	// saleCount、saleSum、buySum、buyShipSum、sellShipSum、knownPurchaseCount、feeSum、returnLossSum 承接 SQL 聚合中间量；毛利在 Go 内做跨列减法。
	var saleCount, saleSum, buySum, buyShipSum, sellShipSum, knownPurchaseCount, feeSum, returnLossSum int64
	// err 是聚合查询失败原因，非空时直接返回给上层触发失败处理。
	err := d.DB.QueryRowContext(ctx, aggSQL, defaultShip, briefMaxScreeningAmountCents, safeFeeBps, briefMaxScreeningAmountCents, briefMaxScreeningAmountCents, safeFeeBps,
		briefMaxScreeningAmountCents, safeReturnBps, briefMaxScreeningAmountCents, briefMaxScreeningAmountCents, safeReturnBps, userID, startUnix, endUnix).Scan(&saleCount, &saleSum, &buySum, &buyShipSum, &sellShipSum, &knownPurchaseCount, &feeSum, &returnLossSum)
	if err != nil {
		return ResaleBriefSalesAggregate{}, err
	}
	return ResaleBriefSalesAggregate{
		SaleCount:               saleCount,
		GrossCents:              saleSum - buySum - buyShipSum - sellShipSum,
		PlatformFeeCents:        feeSum,
		ExpectedReturnLossCents: returnLossSum,
		UnknownCostSales:        saleCount - knownPurchaseCount,
	}, nil
}

// GetWindowReturnAggregate 返回窗口内实际退货损失金额、退货记录行数，以及窗口内成交且当前标记 returned=1 的单数。
func (d *ResaleDailyBrief) GetWindowReturnAggregate(ctx context.Context, userID, startUnix, endUnix int64) (lossCents, lossRows, returnedSaleCount int64, err error) {
	// lossErr 是退货损失聚合失败原因；全部退货记录都计入实际损失，不按 kind 过滤。
	if lossErr := d.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(actual_loss_cents),0), COUNT(*) FROM resale_returns WHERE user_id=? AND occurred_at_unix>=? AND occurred_at_unix<?`, userID, startUnix, endUnix).Scan(&lossCents, &lossRows); lossErr != nil {
		return 0, 0, 0, lossErr
	}
	// countErr 是窗口内已标记退货成交计数查询失败原因。
	if countErr := d.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_sales WHERE user_id=? AND returned=1 AND sold_at_unix>=? AND sold_at_unix<?`, userID, startUnix, endUnix).Scan(&returnedSaleCount); countErr != nil {
		return 0, 0, 0, countErr
	}
	return lossCents, lossRows, returnedSaleCount, nil
}

// ListPressurePurchaseCandidates 返回在售时长严格大于 thresholdDays 整天的候选总数与按上架最早排序的前 limit 条。
func (d *ResaleDailyBrief) ListPressurePurchaseCandidates(ctx context.Context, userID, nowUnix int64, thresholdDays, limit int) (int64, []PressureCandidateRow, error) {
	if thresholdDays <= 0 || limit <= 0 {
		return 0, []PressureCandidateRow{}, nil
	}
	if thresholdDays > 100000 {
		thresholdDays = 100000
	}
	if limit > 100 {
		limit = 100
	}
	// whereSQL 是压货预筛条件：在售、有上架时间且在售秒数严格超过阈值整天（用 +1 天秒数实现严格大于）。
	whereSQL := "user_id=? AND status='listed' AND listed_at_unix>0 AND (? - listed_at_unix) >= ?"
	// minAgeSeconds 是入选所需的最小在售秒数；thresholdDays 已钳制，乘法不会溢出。
	minAgeSeconds := int64(thresholdDays+1) * 86400
	// total 是同条件精确总数，供上层判断明细是否截断。
	var total int64
	// countErr 是总数查询失败原因。
	if countErr := d.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_purchases WHERE `+whereSQL, userID, nowUnix, minAgeSeconds).Scan(&total); countErr != nil {
		return 0, nil, countErr
	}
	// rows、queryErr 是按上架最早排序的明细结果集。
	rows, queryErr := d.DB.QueryContext(ctx, `SELECT id, COALESCE(title,''), listed_at_unix, COALESCE(expected_price_cents,0), COALESCE(floor_price_cents,0) FROM resale_purchases WHERE `+whereSQL+` ORDER BY listed_at_unix ASC, id ASC LIMIT ?`, userID, nowUnix, minAgeSeconds, limit)
	if queryErr != nil {
		return 0, nil, queryErr
	}
	defer rows.Close()
	// items 初始化为非 nil 切片。
	items := make([]PressureCandidateRow, 0, limit)
	for rows.Next() {
		// item 承接当前压货候选行。
		var item PressureCandidateRow
		// scanErr 是当前行扫描失败原因。
		if scanErr := rows.Scan(&item.PurchaseID, &item.Title, &item.ListedAtUnix, &item.ExpectedPriceCents, &item.FloorPriceCents); scanErr != nil {
			return 0, nil, scanErr
		}
		items = append(items, item)
	}
	// iterErr 是迭代中延迟暴露的查询错误。
	if iterErr := rows.Err(); iterErr != nil {
		return 0, nil, iterErr
	}
	return total, items, nil
}

// GetReconcileSummary 返回该用户 status='pending' 的对账总数与按 updated_at_unix DESC, id DESC 排序的前 limit 条。
func (d *ResaleDailyBrief) GetReconcileSummary(ctx context.Context, userID int64, limit int) (int64, []BriefReconcileRow, error) {
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	// total 是待核对精确总数。
	var total int64
	// countErr 是总数查询失败原因。
	if countErr := d.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_reconcile_cases WHERE user_id=? AND status='pending'`, userID).Scan(&total); countErr != nil {
		return 0, nil, countErr
	}
	// rows、queryErr 是按最近更新倒序的对账明细结果集。
	rows, queryErr := d.DB.QueryContext(ctx, `SELECT id, COALESCE(case_type,''), COALESCE(order_id,''), COALESCE(amount_cents,0), COALESCE(reason,''), updated_at_unix FROM resale_reconcile_cases WHERE user_id=? AND status='pending' ORDER BY updated_at_unix DESC, id DESC LIMIT ?`, userID, limit)
	if queryErr != nil {
		return 0, nil, queryErr
	}
	defer rows.Close()
	// items 初始化为非 nil 切片。
	items := make([]BriefReconcileRow, 0, limit)
	for rows.Next() {
		// item 承接当前对账待办行。
		var item BriefReconcileRow
		// scanErr 是当前行扫描失败原因。
		if scanErr := rows.Scan(&item.ID, &item.CaseType, &item.OrderID, &item.AmountCents, &item.Reason, &item.UpdatedAtUnix); scanErr != nil {
			return 0, nil, scanErr
		}
		items = append(items, item)
	}
	// iterErr 是迭代中延迟暴露的查询错误。
	if iterErr := rows.Err(); iterErr != nil {
		return 0, nil, iterErr
	}
	return total, items, nil
}

// CountAutomationIssues 返回该用户归属账号下 needs_review 且规则未删除的运行数与 dead_letter 任务数。
func (d *ResaleDailyBrief) CountAutomationIssues(ctx context.Context, userID int64) (int64, int64, error) {
	// needsReview 是待人工处理运行数；口径与 automation_recovery.go ListIssues 完全一致。
	var needsReview int64
	// reviewErr 是待人工运行计数查询失败原因。
	if reviewErr := d.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM automation_runs ar JOIN cookies c ON c.id=ar.cookie_id LEFT JOIN automation_rules r ON r.id=ar.rule_id WHERE c.user_id=? AND ar.status='needs_review' AND r.deleted_at IS NULL`, userID).Scan(&needsReview); reviewErr != nil {
		return 0, 0, reviewErr
	}
	// deadLetter 是死信任务数。
	var deadLetter int64
	// deadErr 是死信任务计数查询失败原因。
	if deadErr := d.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM automation_pending_tasks apt JOIN cookies c ON c.id=apt.cookie_id WHERE c.user_id=? AND apt.status='dead_letter'`, userID).Scan(&deadLetter); deadErr != nil {
		return 0, 0, deadErr
	}
	return needsReview, deadLetter, nil
}

// GetAIUsageSummary 统计 [windowStartUnix, windowEndUnix) 内转卖与账号 AI 用量，以及 [sevenDayStartUnix, windowEndUnix) 去噪降级批次数。
func (d *ResaleDailyBrief) GetAIUsageSummary(ctx context.Context, userID, windowStartUnix, windowEndUnix, sevenDayStartUnix int64) (ResaleBriefAIUsageRow, error) {
	// out 承接三段聚合结果。
	var out ResaleBriefAIUsageRow
	// resaleErr 是转卖 AI 用量聚合失败原因。
	if resaleErr := d.DB.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(CASE WHEN status='failed' THEN 1 ELSE 0 END),0), COALESCE(SUM(total_tokens),0) FROM resale_ai_usage_records WHERE user_id=? AND created_at_unix>=? AND created_at_unix<?`, userID, windowStartUnix, windowEndUnix).Scan(&out.ResaleCalls, &out.ResaleFailedCalls, &out.ResaleTotalTokens); resaleErr != nil {
		return ResaleBriefAIUsageRow{}, resaleErr
	}
	// accountErr 是账号 AI 用量聚合失败原因；归属只按 JOIN cookies.user_id。
	if accountErr := d.DB.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(CASE WHEN ar.status='failed' THEN 1 ELSE 0 END),0), COALESCE(SUM(ar.total_tokens),0) FROM ai_usage_records ar JOIN cookies c ON c.id=ar.cookie_id WHERE c.user_id=? AND ar.created_at_unix>=? AND ar.created_at_unix<?`, userID, windowStartUnix, windowEndUnix).Scan(&out.AccountCalls, &out.AccountFailedCalls, &out.AccountTotalTokens); accountErr != nil {
		return ResaleBriefAIUsageRow{}, accountErr
	}
	// degradedErr 是去噪降级批次计数失败原因；degraded 绑 Go true 由驱动适配三方言布尔列。
	if degradedErr := d.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_market_denoise_batches WHERE user_id=? AND created_at_unix>=? AND created_at_unix<? AND degraded=?`, userID, sevenDayStartUnix, windowEndUnix, true).Scan(&out.DenoiseDegradedBatches); degradedErr != nil {
		return ResaleBriefAIUsageRow{}, degradedErr
	}
	return out, nil
}

// CountTaggedConversations 统计窗口内非空 intent 的去重 (cookie_id, chat_id) 会话数；归属只按 JOIN cookies.user_id。
func (d *ResaleDailyBrief) CountTaggedConversations(ctx context.Context, userID, startUnix, endUnix int64) (int64, error) {
	// count 是去重会话数；created_at 为 UTC 字符串，与 CURRENT_TIMESTAMP 存储格式逐字符可比。
	var count int64
	// err 是会话计数查询失败原因；严禁用 conv.user_id（平台买家标识）过滤本地用户。
	err := d.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM (SELECT 1 FROM ai_conversations conv JOIN cookies c ON c.id=conv.cookie_id AND c.user_id=? WHERE COALESCE(conv.intent,'')<>'' AND conv.created_at >= ? AND conv.created_at < ? GROUP BY conv.cookie_id, conv.chat_id) t`, userID, briefTimestampUTC(startUnix), briefTimestampUTC(endUnix)).Scan(&count)
	if err != nil {
		return 0, err
	}
	return count, nil
}

// GetAccountHealthBase 返回账号总数、启用数、禁用数与排序后的启用账号 ID 列表（绝不读取 Cookie 值）。
func (d *ResaleDailyBrief) GetAccountHealthBase(ctx context.Context, userID int64) (total, enabled, disabled int64, enabledCookieIDs []string, err error) {
	// rows、queryErr 是账号 ID 与启用标记的只读查询结果；绝不 SELECT value 等凭证列。
	rows, queryErr := d.DB.QueryContext(ctx, `SELECT c.id, cs.enabled FROM cookies c LEFT JOIN cookie_status cs ON cs.cookie_id=c.id WHERE c.user_id=? ORDER BY c.id ASC`, userID)
	if queryErr != nil {
		return 0, 0, 0, nil, queryErr
	}
	defer rows.Close()
	// enabledIDs 初始化为非 nil 切片，按 c.id 升序收集启用账号。
	enabledIDs := make([]string, 0)
	for rows.Next() {
		// cookieID 是当前账号主键（TEXT）。
		var cookieID string
		// enabledVal 是 cookie_status.enabled 的可空整型扫描值；无状态行视为启用。
		var enabledVal sql.NullInt64
		// scanErr 是当前行扫描失败原因。
		if scanErr := rows.Scan(&cookieID, &enabledVal); scanErr != nil {
			return 0, 0, 0, nil, scanErr
		}
		total++
		if !enabledVal.Valid || enabledVal.Int64 != 0 {
			enabled++
			enabledIDs = append(enabledIDs, cookieID)
		} else {
			disabled++
		}
	}
	// iterErr 是迭代中延迟暴露的查询错误。
	if iterErr := rows.Err(); iterErr != nil {
		return 0, 0, 0, nil, iterErr
	}
	return total, enabled, disabled, enabledIDs, nil
}

// CountUnreturnedSales 返回该用户 resale_sales 中 returned=0 的精确成交总数。
func (d *ResaleDailyBrief) CountUnreturnedSales(ctx context.Context, userID int64) (int64, error) {
	// count 是未退货成交总数。
	var count int64
	// err 是计数查询失败原因。
	err := d.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_sales WHERE user_id=? AND returned=0`, userID).Scan(&count)
	if err != nil {
		return 0, err
	}
	return count, nil
}

// ListCategoryConcessionSamples 按成交时间倒序返回前 limit 条成交样本，以及该用户全部成交行精确总数 totalAllSales。
func (d *ResaleDailyBrief) ListCategoryConcessionSamples(ctx context.Context, userID int64, limit int) ([]ResaleCategorySaleSampleRow, int64, error) {
	// totalAllSales 是该用户全部成交行精确总数（含退货与缺失采购关联）。
	var totalAllSales int64
	// countErr 是总数查询失败原因。
	if countErr := d.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_sales WHERE user_id=?`, userID).Scan(&totalAllSales); countErr != nil {
		return nil, 0, countErr
	}
	if limit <= 0 {
		return []ResaleCategorySaleSampleRow{}, totalAllSales, nil
	}
	if limit > 20000 {
		limit = 20000
	}
	// rows、queryErr 是按成交时间倒序的样本结果集。
	rows, queryErr := d.DB.QueryContext(ctx, `SELECT COALESCE(p.category,''), s.amount_cents, COALESCE(p.expected_price_cents,0), s.returned FROM resale_sales s LEFT JOIN resale_purchases p ON p.id=s.purchase_id AND p.user_id=s.user_id WHERE s.user_id=? ORDER BY s.sold_at_unix DESC, s.id DESC LIMIT ?`, userID, limit)
	if queryErr != nil {
		return nil, 0, queryErr
	}
	defer rows.Close()
	// samples 初始化为非 nil 切片。
	samples := make([]ResaleCategorySaleSampleRow, 0, limit)
	for rows.Next() {
		// sample 承接当前成交样本；returned 先扫整型再转布尔。
		var sample ResaleCategorySaleSampleRow
		// returnedInt 是数据库 0/1 退货标记。
		var returnedInt int64
		// scanErr 是当前行扫描失败原因。
		if scanErr := rows.Scan(&sample.Category, &sample.AmountCents, &sample.ExpectedPriceCents, &returnedInt); scanErr != nil {
			return nil, 0, scanErr
		}
		sample.Returned = returnedInt != 0
		samples = append(samples, sample)
	}
	// iterErr 是迭代中延迟暴露的查询错误。
	if iterErr := rows.Err(); iterErr != nil {
		return nil, 0, iterErr
	}
	return samples, totalAllSales, nil
}

// ListSoldProfitSamples 按成交时间倒序返回前 limit 条未退货成交的利润样本（非 nil 切片）。
func (d *ResaleDailyBrief) ListSoldProfitSamples(ctx context.Context, userID int64, limit int) ([]ResaleSoldProfitSampleRow, error) {
	if limit <= 0 {
		return []ResaleSoldProfitSampleRow{}, nil
	}
	if limit > 2000 {
		limit = 2000
	}
	// rows、queryErr 是未退货成交利润样本结果集。
	rows, queryErr := d.DB.QueryContext(ctx, `SELECT COALESCE(p.category,''), s.amount_cents, COALESCE(p.buy_price_cents,0), COALESCE(p.buy_shipping_cents,0), COALESCE(p.sell_shipping_cents,0) FROM resale_sales s LEFT JOIN resale_purchases p ON p.id=s.purchase_id AND p.user_id=s.user_id WHERE s.user_id=? AND s.returned=0 ORDER BY s.sold_at_unix DESC, s.id DESC LIMIT ?`, userID, limit)
	if queryErr != nil {
		return nil, queryErr
	}
	defer rows.Close()
	// samples 初始化为非 nil 切片。
	samples := make([]ResaleSoldProfitSampleRow, 0, limit)
	for rows.Next() {
		// sample 承接当前利润样本行。
		var sample ResaleSoldProfitSampleRow
		// scanErr 是当前行扫描失败原因。
		if scanErr := rows.Scan(&sample.Category, &sample.AmountCents, &sample.BuyPriceCents, &sample.BuyShippingCents, &sample.SellShippingCents); scanErr != nil {
			return nil, scanErr
		}
		samples = append(samples, sample)
	}
	// iterErr 是迭代中延迟暴露的查询错误。
	if iterErr := rows.Err(); iterErr != nil {
		return nil, iterErr
	}
	return samples, nil
}

// ListListedCandidatesForMVT 返回当前 status='listed' 且 listed_at_unix>0 的在售总数与前 limit 条（按上架最早排序）。
func (d *ResaleDailyBrief) ListListedCandidatesForMVT(ctx context.Context, userID, nowUnix int64, limit int) ([]ResaleListedCandidateRow, int64, error) {
	// nowUnix 保留给调用方窗口语义；本查询按当前在售快照口径，不额外用它过滤。
	_ = nowUnix
	// totalListed 是同条件在售精确总数。
	var totalListed int64
	// countErr 是总数查询失败原因。
	if countErr := d.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resale_purchases WHERE user_id=? AND status='listed' AND listed_at_unix>0`, userID).Scan(&totalListed); countErr != nil {
		return nil, 0, countErr
	}
	if limit <= 0 {
		return []ResaleListedCandidateRow{}, totalListed, nil
	}
	if limit > 50 {
		limit = 50
	}
	// rows、queryErr 是按上架最早排序的在售候选结果集。
	rows, queryErr := d.DB.QueryContext(ctx, `SELECT id, COALESCE(title,''), COALESCE(category,''), listed_at_unix, COALESCE(expected_price_cents,0), COALESCE(floor_price_cents,0), COALESCE(buy_price_cents,0), COALESCE(buy_shipping_cents,0), COALESCE(sell_shipping_cents,0) FROM resale_purchases WHERE user_id=? AND status='listed' AND listed_at_unix>0 ORDER BY listed_at_unix ASC, id ASC LIMIT ?`, userID, limit)
	if queryErr != nil {
		return nil, 0, queryErr
	}
	defer rows.Close()
	// items 初始化为非 nil 切片。
	items := make([]ResaleListedCandidateRow, 0, limit)
	for rows.Next() {
		// item 承接当前在售候选行。
		var item ResaleListedCandidateRow
		// scanErr 是当前行扫描失败原因。
		if scanErr := rows.Scan(&item.PurchaseID, &item.Title, &item.Category, &item.ListedAtUnix, &item.ExpectedPriceCents, &item.FloorPriceCents, &item.BuyPriceCents, &item.BuyShippingCents, &item.SellShippingCents); scanErr != nil {
			return nil, 0, scanErr
		}
		items = append(items, item)
	}
	// iterErr 是迭代中延迟暴露的查询错误。
	if iterErr := rows.Err(); iterErr != nil {
		return nil, 0, iterErr
	}
	return items, totalListed, nil
}

// briefTimestampUTC 将 Unix 秒转为 UTC 时间字符串，供与 TIMESTAMP 默认 CURRENT_TIMESTAMP 存储格式比较。
func briefTimestampUTC(ts int64) string {
	return time.Unix(ts, 0).UTC().Format("2006-01-02 15:04:05")
}

// insertBriefRunRow 按 22 列固定顺序插入一条台账行并回填自增主键；exec 可以是事务或连接池。
func insertBriefRunRow(ctx context.Context, exec DBTX, dialect Dialect, run ResaleDailyBriefRun) (int64, error) {
	return insertReturningID(ctx, exec, dialect, briefRunInsertSQL, run.UserID, run.RunKey, run.RunDate, run.TriggerSource, run.Status, run.WindowStartUnix, run.WindowEndUnix, run.SevenDayStartUnix, run.SevenDayEndUnix,
		run.TextSource, run.Title, run.Body, run.MetricsJSON, run.AINote, run.ChannelCount, run.Notified, run.ErrorKind, run.AttemptCount, run.StartedAtUnix, run.FinishedAtUnix, run.CreatedAtUnix, run.UpdatedAtUnix)
}

// scanResaleDailyBriefRun 按 resaleDailyBriefColumns 的 23 列固定顺序扫描一行台账；notified 直接扫入 bool 由驱动归一三方言布尔。
func scanResaleDailyBriefRun(scanner interface{ Scan(...any) error }, run *ResaleDailyBriefRun) error {
	return scanner.Scan(&run.ID, &run.UserID, &run.RunKey, &run.RunDate, &run.TriggerSource, &run.Status, &run.WindowStartUnix, &run.WindowEndUnix, &run.SevenDayStartUnix, &run.SevenDayEndUnix,
		&run.TextSource, &run.Title, &run.Body, &run.MetricsJSON, &run.AINote, &run.ChannelCount, &run.Notified, &run.ErrorKind, &run.AttemptCount, &run.StartedAtUnix, &run.FinishedAtUnix, &run.CreatedAtUnix, &run.UpdatedAtUnix)
}

// commitBriefClaimReadOnly 提交只读拒绝分支的事务并返回既有行；提交失败时返回错误防止泄漏事务。
func commitBriefClaimReadOnly(tx *sql.Tx, row ResaleDailyBriefRun) (ResaleDailyBriefRun, bool, error) {
	// err 是只读事务提交结果；失败时不能返回认领结果。
	if err := tx.Commit(); err != nil {
		return ResaleDailyBriefRun{}, false, err
	}
	return row, false, nil
}

// clampBriefBps 把万分比费率钳到 [0,10000]；负数按 0、超上限按满额，保证 SQL 计费不产生负费或超额。
func clampBriefBps(bps int) int64 {
	if bps < 0 {
		return 0
	}
	if bps > 10000 {
		return 10000
	}
	return int64(bps)
}

// isBriefClaimConflict 判断插入失败是否属于并发唯一冲突或 SQLite 写锁竞争；这两类都应回滚后非事务重读胜者行。
func isBriefClaimConflict(err error) bool {
	if err == nil {
		return false
	}
	// msg 是驱动返回的错误文本；三方言唯一冲突与 SQLite 锁错误措辞各异，只能按子串归一。
	msg := err.Error()
	// marker 是当前待匹配的冲突或锁错误特征子串。
	for _, marker := range []string{"UNIQUE constraint failed", "Duplicate entry", "duplicate key", "database is locked", "SQLITE_BUSY"} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

// rereadBriefRunAfterConflict 在插入冲突回滚后非事务重读胜者行；WAL 下胜者可能尚未提交，
// 因此对 sql.ErrNoRows 做有界重试，其它错误或 ctx 取消立即返回。
func (d *ResaleDailyBrief) rereadBriefRunAfterConflict(ctx context.Context, userID int64, runKey string) (ResaleDailyBriefRun, error) {
	// row 承接重读到的胜者台账行。
	var row ResaleDailyBriefRun
	// err 记录最近一次重读结果；循环结束后作为最终失败原因返回。
	var err error
	// attempt 是当前重读尝试序号，上限防止胜者始终未提交时无限等待。
	for attempt := 0; attempt < briefConflictRereadAttempts; attempt++ {
		err = scanResaleDailyBriefRun(d.DB.QueryRowContext(ctx, `SELECT `+resaleDailyBriefColumns+` FROM resale_daily_brief_runs WHERE user_id=? AND run_key=?`, userID, runKey), &row)
		if err == nil {
			return row, nil
		}
		if !errors.Is(err, sql.ErrNoRows) || ctx.Err() != nil {
			return ResaleDailyBriefRun{}, err
		}
		time.Sleep(10 * time.Millisecond)
	}
	return ResaleDailyBriefRun{}, err
}
