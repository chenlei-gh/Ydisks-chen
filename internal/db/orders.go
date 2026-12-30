package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// orderAmountPattern 用于本次流程后续判断的订单AmountPattern
var orderAmountPattern = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?$`)

// groupedOrderAmountPattern 用于本次流程后续判断的grouped订单AmountPattern
var groupedOrderAmountPattern = regexp.MustCompile(`^[0-9]{1,3}(?:,[0-9]{3})+(?:\.[0-9]+)?$`)

// ErrOrderConflict 用于本次流程后续判断的Err订单Conflict
var ErrOrderConflict = errors.New("订单被并发更新，请重试")

// maxOrderUpsertRetries 限制单次订单写入在乐观锁竞争下的总尝试次数，避免持续竞争无限占用请求协程。
const maxOrderUpsertRetries = 8

// maxOrderUpsertRetryDelay 限制同一订单竞争时的单次退避时长；上限保持写入恢复及时，同时打破无间隔重试造成的活锁。
const maxOrderUpsertRetryDelay = 16 * time.Millisecond

// Order 对应 orders 表。
type Order struct {
	OrderID             string
	ItemID              string
	BuyerID             string
	SpecName            string
	SpecValue           string
	Quantity            string
	Amount              string
	OrderStatus         string
	CookieID            string
	IsBargain           int
	ReceiverName        string
	ReceiverPhone       string
	ReceiverAddr        string
	ReceiverCity        string
	Version             int
	ChatID              string
	SystemShipped       bool
	PaidAt              string
	ShippedAt           string
	CompletedAt         string
	BuyerReviewedAt     string
	LastReviewRequestAt string
	ReviewRequestCount  int
	CreatedAt           string
	UpdatedAt           string
	// TrackingNo 是使用者手动填写的快递单号；空串表示尚未填写。
	// 自动化确认发货门禁据此判断实物订单能否自动确认发货：未填单号的实物订单必须拦下转人工。
	TrackingNo string
	// Carrier 是承运商名称文本，例如「顺丰」；空串表示尚未填写，仅供人工核对，不参与门禁判定。
	Carrier string
}

// Orders 订单操作。
type Orders struct {
	DB      *sql.DB
	Dialect Dialect
	// AfterCommit 在订单写入事务提交成功后同步触发一次，携带本次真正落库的状态变化。
	// 它由启动期赋值一次后只读：每次提交都会读取该字段，回调实现必须自行保证并发安全。
	// 回调 panic 被隔离、ctx 已取消时直接跳过，因此通知失败不会影响已经提交的订单事实。
	AfterCommit func(ctx context.Context, changes []OrderStatusChange)
}

// OrderPatch 区分“字段未提供”(nil)与“显式清空”(指向空字符串)。
type OrderPatch struct {
	OrderStatus, ItemID, BuyerID, SpecName, SpecValue *string
	Quantity, Amount, ReceiverName, ReceiverPhone     *string
	ReceiverAddr, ReceiverCity, ChatID                *string
	SystemShipped                                     *bool
	// TrackingNo 是快递单号补丁；nil 表示本次更新不涉及该字段，指向空串表示显式清空。
	TrackingNo *string
	// Carrier 是承运商补丁；nil 表示本次更新不涉及该字段，指向空串表示显式清空。
	Carrier *string
}

// sqlExecer 用于本次流程后续判断的sqlExecer
type sqlExecer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// sqlQueryExecer 用于本次流程后续判断的sql查询Execer
type sqlQueryExecer interface {
	sqlExecer
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// Patch 按请求中实际出现的字段更新订单，允许显式清空字符串字段。
func (o *Orders) Patch(ctx context.Context, orderID string, patch OrderPatch) error {
	return patchOrder(ctx, o.DB, orderID, patch)
}

// PatchTx 封装PatchTx业务协调。
func (o *Orders) PatchTx(ctx context.Context, tx *sql.Tx, orderID string, patch OrderPatch) error {
	return patchOrder(ctx, tx, orderID, patch)
}

// patchOrder 封装patch订单业务协调。
func patchOrder(ctx context.Context, execer sqlExecer, orderID string, patch OrderPatch) error {
	if patch.Amount != nil {
		// normalized、ok 用于本次流程后续判断的normalized、ok
		normalized, ok := NormalizeOrderAmount(*patch.Amount)
		if !ok {
			return errors.New("订单金额必须是普通格式的非负有限数字")
		}
		patch.Amount = &normalized
	}
	// set 用于本次流程后续判断的set
	set := []string{}
	// args 用于本次流程后续判断的args
	args := []any{}
	// addString 用于本次流程后续判断的addString
	addString := func(column string, value *string) {
		if value != nil {
			set = append(set, column+"=?")
			args = append(args, *value)
		}
	}
	addString("order_status", patch.OrderStatus)
	addString("item_id", patch.ItemID)
	addString("buyer_id", patch.BuyerID)
	addString("spec_name", patch.SpecName)
	addString("spec_value", patch.SpecValue)
	addString("quantity", patch.Quantity)
	addString("amount", patch.Amount)
	addString("receiver_name", patch.ReceiverName)
	addString("receiver_phone", patch.ReceiverPhone)
	addString("receiver_address", patch.ReceiverAddr)
	addString("receiver_city", patch.ReceiverCity)
	addString("chat_id", patch.ChatID)
	addString("tracking_no", patch.TrackingNo)
	addString("carrier", patch.Carrier)
	if patch.SystemShipped != nil {
		set = append(set, "system_shipped=?")
		args = append(args, boolToInt(*patch.SystemShipped))
	}
	if len(set) == 0 {
		return nil
	}
	set = append(set, "updated_at=CURRENT_TIMESTAMP")
	args = append(args, orderID)
	// err 用于本次流程后续判断的err
	_, err := execer.ExecContext(ctx, `UPDATE orders SET `+joinSet(set)+` WHERE order_id=?`, args...)
	return err
}

// Upsert 插入或更新订单。仅更新提供的非零字段（INSERT OR IGNORE 占位 + 动态 UPDATE）。
// version 参与乐观锁，保证 WebSocket、浏览器同步和 HTTP 并发更新不会绕过状态防倒退规则。
// 写入成功后在本方法内同步触发 AfterCommit：只有自开事务的方法才拥有提交时点。
func (o *Orders) Upsert(ctx context.Context, orderID string, opts OrderUpsertOpts) error {
	// change、changed、err 保存本次写入对应的状态变化事实、状态是否真的被推进以及写入错误。
	change, changed, err := upsertOrderChange(ctx, o.DB, o.Dialect, orderID, opts)
	if err != nil {
		return err
	}
	// changes 保存提交后需要通知的状态变化；状态未推进时保持为空切片，回调不会触发。
	changes := []OrderStatusChange{}
	if changed {
		changes = append(changes, change)
	}
	o.notifyAfterCommit(ctx, changes)
	return nil
}

// UpsertTx 在调用方事务内插入或更新订单。
func (o *Orders) UpsertTx(ctx context.Context, tx *sql.Tx, orderID string, opts OrderUpsertOpts) error {
	return upsertOrder(ctx, tx, o.Dialect, orderID, opts)
}

// BatchOrderUpsert 描述订单刷新批量 UPSERT 的一行数据。
type BatchOrderUpsert struct {
	// OrderID 是订单业务标识。
	OrderID string
	// Options 是订单可选字段集合；空字符串字段不会覆盖已有值。
	Options OrderUpsertOpts
}

// UpsertMany 为 o 的订单仓储逐条执行归属与版本 CAS；ctx 控制取消，rows 任一失败会回滚整批并返回错误。
// 整批提交成功后同步触发一次 AfterCommit；回滚或提交失败都不触发，通知只在事实真正落库后发生。
func (o *Orders) UpsertMany(ctx context.Context, rows []BatchOrderUpsert) error {
	if len(rows) == 0 {
		return nil
	}
	// tx、err 保存整批共用的事务及开启错误，防止后续订单冲突留下半批数据。
	tx, err := o.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// changes、writeErr 保存本批真正推进状态的变更集合与写入错误，任何单条冲突都必须使事务失败。
	changes, writeErr := upsertManyOrdersChanges(ctx, tx, o.Dialect, rows)
	if writeErr != nil {
		return writeErr
	}
	// commitErr 保存整批提交错误；提交失败时不得把未落库的变化通知给下游。
	if commitErr := tx.Commit(); commitErr != nil {
		return commitErr
	}
	o.notifyAfterCommit(ctx, changes)
	return nil
}

// UpsertManyTx 使用 o 的方言在 tx 内逐单写入 rows；ctx 控制取消，错误由调用方负责回滚事务。
func (o *Orders) UpsertManyTx(ctx context.Context, tx *sql.Tx, rows []BatchOrderUpsert) error {
	return upsertManyOrders(ctx, tx, o.Dialect, rows)
}

// upsertManyOrders 在调用方事务中逐单复用版本与归属 CAS；任一冲突必须返回错误，由调用方回滚整批。
// ctx 控制 SQL 与有界重试；execer 是事务执行器，dialect 决定占位插入语法，rows 保持原输入顺序。
func upsertManyOrders(ctx context.Context, execer sqlQueryExecer, dialect Dialect, rows []BatchOrderUpsert) error {
	// changes、err 保存本批真正推进状态的变更集合与写入错误；调用方只关心错误。
	_, err := upsertManyOrdersChanges(ctx, execer, dialect, rows)
	return err
}

// upsertManyOrdersChanges 在调用方事务中逐单写入并收集真正推进状态的变更。
// 返回的变更集合只在事务成功提交后才有意义，调用方负责回滚时丢弃它；空集合表示本批没有状态推进。
func upsertManyOrdersChanges(ctx context.Context, execer sqlQueryExecer, dialect Dialect, rows []BatchOrderUpsert) ([]OrderStatusChange, error) {
	// seen 在写入前拒绝同批重复订单，保持原有批量输入契约。
	seen := make(map[string]struct{}, len(rows))
	// row 是当前验证订单；先验证整批以避免无效输入产生中间写入。
	for _, row := range rows {
		if strings.TrimSpace(row.OrderID) == "" {
			return nil, errors.New("order_id 不能为空")
		}
		// exists 表示当前标识已出现，同号重复输入必须明确失败。
		if _, exists := seen[row.OrderID]; exists {
			return nil, fmt.Errorf("批量订单包含重复 order_id: %s", row.OrderID)
		}
		seen[row.OrderID] = struct{}{}
		if row.Options.Amount != "" {
			// valid 表示金额符合通用订单金额规则。
			if _, valid := NormalizeOrderAmount(row.Options.Amount); !valid {
				return nil, errors.New("订单金额必须是普通格式的非负有限数字")
			}
		}
	}
	// changes 保存本批真正推进状态的变更；初始化为空切片，让「没有状态推进」也返回非 nil。
	changes := []OrderStatusChange{}
	// row 是当前被事务保护的订单，任何写入失败都向批量调用方传播。
	for _, row := range rows {
		// 历史批量只合并订单详情和已明确匹配的会话，不写系统履约状态；未匹配会话的空值不会覆盖旧值。
		row.Options.SystemShipped = nil
		// 空状态不覆盖已有状态；占位插入为新订单提供 unknown。
		if row.Options.OrderStatus == "unknown" {
			row.Options.OrderStatus = ""
		}
		// 历史批量写入只推进砍价标记，显式 false 也不清除已有 true。
		if row.Options.IsBargain != nil && !*row.Options.IsBargain {
			row.Options.IsBargain = nil
		}
		// change、changed、err 是单条 CAS 写入的结果；失败不能忽略而将整批计为成功。
		change, changed, err := upsertOrderChange(ctx, execer, dialect, row.OrderID, row.Options)
		if err != nil {
			return nil, err
		}
		if changed {
			changes = append(changes, change)
		}
	}
	return changes, nil
}

// SoftDelete 将订单标记为逻辑删除，保留历史数据供审计和后续恢复。
func (o *Orders) SoftDelete(ctx context.Context, orderID string) (bool, error) {
	// result、err 用于本次流程后续判断的result、err
	result, err := o.DB.ExecContext(ctx,
		`UPDATE orders SET deleted_at=CURRENT_TIMESTAMP, updated_at=CURRENT_TIMESTAMP
		  WHERE order_id=? AND deleted_at IS NULL`, orderID)
	if err != nil {
		return false, err
	}
	// changed、err 用于本次流程后续判断的changed、err
	changed, err := result.RowsAffected()
	return changed > 0, err
}

// upsertOrder 写入一条订单并以版本列防止并发更新覆盖状态推进。
// ctx 控制数据库操作及竞争退避；同一版本竞争会在有界、可取消的等待后重读并重试，超出次数返回 ErrOrderConflict。
// execer 为连接池或调用方事务，dialect 决定插入语法；orderID 标识订单，opts 仅合并提供字段，跨账号返回 ErrForbidden。
func upsertOrder(ctx context.Context, execer sqlQueryExecer, dialect Dialect, orderID string, opts OrderUpsertOpts) error {
	// _, _, err 丢弃状态变化事实：写入发生在调用方事务内时，何时通知由事务所有者决定。
	_, _, err := upsertOrderChange(ctx, execer, dialect, orderID, opts)
	return err
}

// upsertOrderChange 承载 upsertOrder 的写入本体，并额外返回本次写入对应的状态变化事实。
// 第二个返回值表示状态是否真的被推进：只有 CAS 命中一行且归一化前后状态不同时才为 true，
// 无字段可写、状态被防倒退规则清空或 CAS 零命中都不算变化，调用方据此决定是否通知下游。
func upsertOrderChange(ctx context.Context, execer sqlQueryExecer, dialect Dialect, orderID string, opts OrderUpsertOpts) (OrderStatusChange, bool, error) {
	// change 保存本次写入对应的状态变化事实；仅在状态真正推进时才交给提交后回调。
	var change OrderStatusChange
	if orderID == "" {
		return change, false, errors.New("order_id 不能为空")
	}
	opts.ItemID = strings.TrimSpace(opts.ItemID)
	if opts.Amount != "" {
		// normalized、ok 保存无货币符号的金额及合法性，拒绝非有限值与歧义格式。
		normalized, ok := NormalizeOrderAmount(opts.Amount)
		if !ok {
			return change, false, errors.New("订单金额必须是普通格式的非负有限数字")
		}
		opts.Amount = normalized
	}
	// err 保存初始占位插入失败；主键冲突不授权覆盖，仍须经过下方归属和版本检查。
	_, err := execer.ExecContext(ctx,
		dialectInsertIgnorePrefix(dialect)+` INTO orders (order_id, item_id, buyer_id, cookie_id, order_status, version)
		 VALUES (?, ?, ?, ?, 'unknown', 1)`+dialectInsertIgnore(dialect, []string{"order_id"}),
		orderID, opts.ItemID, opts.BuyerID, opts.CookieID)
	if err != nil {
		return change, false, err
	}

	for // attempt 是本次有界 CAS 尝试序号，最后一次失败不再退避。
	attempt := 0; attempt < maxOrderUpsertRetries; attempt++ {
		// existingCookie、existingStatus、deletedAt 保存当前归属、阶段和软删除标记，分别约束写入身份、状态推进和恢复。
		var existingCookie, existingStatus, deletedAt sql.NullString
		// version 是读取快照的版本，必须与实际 UPDATE 时的版本匹配。
		var version int
		if // err 保存占位插入后的快照读取失败，失败时不执行猜测性更新。
		err := execer.QueryRowContext(ctx,
			`SELECT cookie_id,order_status,version,deleted_at FROM orders WHERE order_id=?`, orderID).
			Scan(&existingCookie, &existingStatus, &version, &deletedAt); err != nil {
			return change, false, err
		}
		if opts.CookieID != "" && existingCookie.Valid && existingCookie.String != "" && existingCookie.String != opts.CookieID {
			return change, false, ErrForbidden
		}

		// current 是过滤状态倒退后的候选字段，不修改调用方传入的 opts。
		current := opts
		if current.OrderStatus != "" && !shouldUpdateOrderStatus(existingStatus.String, current.OrderStatus, current.PlatformSnapshot) {
			current.OrderStatus = ""
		}
		// set、args 保存本次合并字段和参数，最终追加旧版本及旧账号作原子写入条件。
		set, args := orderUpsertAssignments(current)
		if deletedAt.Valid && deletedAt.String != "" {
			set = append(set, "deleted_at=NULL")
		}
		if len(set) == 0 {
			return change, false, nil
		}
		set = append(set, "version=version+1", "updated_at=CURRENT_TIMESTAMP")
		args = append(args, orderID, version, existingCookie.String)
		// res、err 保存带旧账号和版本条件的 UPDATE 结果，不能仅依赖前置 SELECT 授权。
		res, err := execer.ExecContext(ctx,
			`UPDATE orders SET `+joinSet(set)+` WHERE order_id=? AND version=? AND COALESCE(cookie_id,'')=?`, args...)
		if err != nil {
			return change, false, err
		}
		// n、rowsErr 保存实际 CAS 命中行数及驱动错误；零行必须重读归属，不能当作写入成功。
		n, rowsErr := res.RowsAffected()
		if rowsErr != nil {
			return change, false, rowsErr
		}
		if n == 1 {
			// fromStatus、toStatus 分别是写入前后状态的归一化结果，回调方无需再处理数字码与历史别名。
			fromStatus, toStatus := NormalizeOrderStatus(existingStatus.String), NormalizeOrderStatus(current.OrderStatus)
			// cookieID 是本次写入后订单的账号标识：调用方提供了账号就用它，否则沿用库内已有归属。
			cookieID := existingCookie.String
			if opts.CookieID != "" {
				cookieID = opts.CookieID
			}
			change = OrderStatusChange{OrderID: orderID, CookieID: cookieID, FromStatus: fromStatus, ToStatus: toStatus}
			// statusChanged 表示本次 UPDATE 确实把状态改成了另一个归一化值；被防倒退规则清空的状态不算变化。
			statusChanged := current.OrderStatus != "" && fromStatus != toStatus
			return change, statusChanged, nil
		}
		if attempt+1 < maxOrderUpsertRetries {
			// retryErr 保存等待下一次乐观锁读取期间的取消错误；调用方取消后不得继续占用数据库连接。
			retryErr := waitOrderUpsertRetry(ctx, attempt)
			if retryErr != nil {
				return change, false, retryErr
			}
		}
	}
	return change, false, ErrOrderConflict
}

// waitOrderUpsertRetry 在订单版本比较失败后执行有上限的指数退避。
// ctx 由 Upsert 调用方拥有；返回其取消或截止错误，成功返回 nil 供调用方重新读取最新版本。
func waitOrderUpsertRetry(ctx context.Context, attempt int) error {
	// delay 保存本次冲突后的等待时间，避免两个写入协程立即重复读取同一旧版本。
	delay := orderUpsertRetryDelay(attempt)
	// timer 负责在退避到期后唤醒当前调用；函数返回前停止计时器以释放运行时资源。
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// orderUpsertRetryDelay 根据已经失败的次数计算下一次订单乐观锁重试的等待时间。
// attempt 小于零按首次失败处理；返回值不超过 maxOrderUpsertRetryDelay，避免高竞争时产生不可接受的请求延迟。
func orderUpsertRetryDelay(attempt int) time.Duration {
	if attempt < 0 {
		attempt = 0
	}
	// delay 保存以 1ms 为起点的指数退避时间；超过上限时统一使用上限，防止位移计算放大等待。
	delay := time.Millisecond << min(attempt, 4)
	if delay > maxOrderUpsertRetryDelay {
		return maxOrderUpsertRetryDelay
	}
	return delay
}

// orderUpsertAssignments 封装订单UpsertAssignments业务协调。
func orderUpsertAssignments(opts OrderUpsertOpts) ([]string, []any) {
	// set 用于本次流程后续判断的set
	set := []string{}
	// args 用于本次流程后续判断的args
	args := []any{}
	// add 用于本次流程后续判断的add
	add := func(column string, value any, present bool) {
		if present {
			set = append(set, column+"=?")
			args = append(args, value)
		}
	}
	if opts.SystemShipped != nil {
		add("system_shipped", boolToInt(*opts.SystemShipped), true)
	}
	if opts.IsBargain != nil {
		add("is_bargain", boolToInt(*opts.IsBargain), true)
	}
	add("chat_id", opts.ChatID, opts.ChatID != "")
	add("item_id", opts.ItemID, opts.ItemID != "")
	add("buyer_id", opts.BuyerID, opts.BuyerID != "")
	add("cookie_id", opts.CookieID, opts.CookieID != "")
	add("created_at", opts.CreatedAt, opts.CreatedAt != "")
	add("order_status", opts.OrderStatus, opts.OrderStatus != "")
	add("spec_name", opts.SpecName, opts.SpecName != "")
	add("spec_value", opts.SpecValue, opts.SpecValue != "")
	add("quantity", opts.Quantity, opts.Quantity != "")
	add("amount", opts.Amount, opts.Amount != "")
	add("receiver_name", opts.ReceiverName, opts.ReceiverName != "")
	add("receiver_phone", opts.ReceiverPhone, opts.ReceiverPhone != "")
	add("receiver_address", opts.ReceiverAddr, opts.ReceiverAddr != "")
	add("receiver_city", opts.ReceiverCity, opts.ReceiverCity != "")
	return set, args
}

// NormalizeOrderAmount 把货币符号和千位分隔符规范为数据库及统计接口共同使用的十进制格式。
func NormalizeOrderAmount(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "¥") {
		raw = strings.TrimSpace(strings.TrimPrefix(raw, "¥"))
	} else if strings.HasPrefix(raw, "￥") {
		raw = strings.TrimSpace(strings.TrimPrefix(raw, "￥"))
	}
	if raw == "" {
		return "", true
	}
	if strings.Contains(raw, ",") {
		if !groupedOrderAmountPattern.MatchString(raw) {
			return "", false
		}
		raw = strings.ReplaceAll(raw, ",", "")
	} else if !orderAmountPattern.MatchString(raw) {
		return "", false
	}
	// value、err 用于本次流程后续判断的value、err
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsInf(value, 0) || math.IsNaN(value) {
		return "", false
	}
	return raw, true
}

// shouldUpdateOrderStatus 判断 incoming 能否覆盖 current，防止延迟或重复的事件把订单阶段回退。
// platformSnapshot 表示 incoming 是刚从闲鱼订单列表或详情读取的平台当前状态：只有它能让“退款中”回到
// “待发货”（买家在发货前撤回退款），也只有它能把“已取消”改成“退款中”或“已完成”；WebSocket 等事件
// 来源可能迟到，不能做这两类改写。其余阶段倒退对两类来源一律拦截，避免旧快照重新触发自动发货。
func shouldUpdateOrderStatus(current, incoming string, platformSnapshot bool) bool {
	current = NormalizeOrderStatus(current)
	incoming = NormalizeOrderStatus(incoming)
	if current == incoming || current == "unknown" {
		return true
	}
	if current == "refunding" && incoming == "pending_ship" {
		return platformSnapshot
	}
	if current == "cancelled" && (incoming == "refunding" || incoming == "completed") {
		return platformSnapshot
	}
	// early 用于本次流程后续判断的early
	early := incoming == "processing" || incoming == "paid" || incoming == "pending_ship"
	// advanced 用于本次流程后续判断的advanced
	// 部分发货状态与付款门禁（paidDeliveryBlockedReason）语义一致：已有发货副作用，迟到的待发货事件不得回退并再次触发发卡。
	advanced := current == "shipped" || current == "completed" || current == "refunding" || current == "cancelled" ||
		current == "partial_success" || current == "partial_pending_finalize"
	if early && advanced {
		return false
	}
	if incoming == "shipped" && (current == "completed" || current == "cancelled") {
		return false
	}
	return true
}

// OrderUpsertOpts Upsert 的可选字段。
type OrderUpsertOpts struct {
	ItemID   string
	BuyerID  string
	CookieID string
	// CreatedAt 是平台订单创建时间；为空时不覆盖数据库已有时间。
	CreatedAt     string
	OrderStatus   string
	SpecName      string
	SpecValue     string
	Quantity      string
	Amount        string
	ReceiverName  string
	ReceiverPhone string
	ReceiverAddr  string
	ReceiverCity  string
	ChatID        string
	IsBargain     *bool
	SystemShipped *bool
	// PlatformSnapshot 表示 OrderStatus 是刚从闲鱼订单列表或详情读取的平台当前状态，而非可能迟到的事件推断；
	// 只有平台快照能把“退款中”恢复为“待发货”或改写已取消订单，规则见 shouldUpdateOrderStatus。
	PlatformSnapshot bool
}

// maxOrderBatchLookupSize 限制批量订单查询的 IN 参数数量，兼容 SQLite 参数上限。
const maxOrderBatchLookupSize = 500

// FindByIDs 为 o 的兼容调用方批量读取未删除 orderIDs；ctx 控制取消，调用方负责授权，返回按订单索引的结果或错误。
func (o *Orders) FindByIDs(ctx context.Context, orderIDs []string) (map[string]*Order, error) {
	return o.findByIDs(ctx, nil, orderIDs)
}

// FindByIDsForAccount 为 o 的账号查询在 SQL 内限制 cookieID，避免预检与完整读取间的归属变化泄漏收货信息。
// ctx 控制取消；orderIDs 去重分片读取，返回未删除且仍属于指定账号的订单或错误，空账号也不会取消过滤。
func (o *Orders) FindByIDsForAccount(ctx context.Context, cookieID string, orderIDs []string) (map[string]*Order, error) {
	return o.findByIDs(ctx, &cookieID, orderIDs)
}

// findByIDs 为 o 共用批量扫描；ctx 控制取消，accountFilter 为 nil 仅供原兼容方法，非 nil 必须在 SQL 内限制归属。
// orderIDs 是待查标识；结果不包含软删除订单，任何查询或扫描错误向调用方传播。
func (o *Orders) findByIDs(ctx context.Context, accountFilter *string, orderIDs []string) (map[string]*Order, error) {
	// result 保存按订单标识索引的本地订单。
	result := make(map[string]*Order, len(orderIDs))
	// normalizedIDs 保存去重后的非空订单标识。
	normalizedIDs := make([]string, 0, len(orderIDs))
	// seen 保存已经加入查询的订单标识。
	seen := make(map[string]struct{}, len(orderIDs))
	// orderID 是当前待规范化的订单标识。
	for _, orderID := range orderIDs {
		orderID = strings.TrimSpace(orderID)
		if orderID == "" {
			continue
		}
		// exists 表示当前订单标识是否已经加入批量查询。
		if _, exists := seen[orderID]; exists {
			continue
		}
		seen[orderID] = struct{}{}
		normalizedIDs = append(normalizedIDs, orderID)
	}
	// start 是当前批量查询的起始下标。
	for start := 0; start < len(normalizedIDs); start += maxOrderBatchLookupSize {
		// end 保存当前批量查询的结束下标。
		end := start + maxOrderBatchLookupSize
		if end > len(normalizedIDs) {
			end = len(normalizedIDs)
		}
		// batchIDs 保存当前批量查询的订单标识。
		batchIDs := normalizedIDs[start:end]
		// placeholders 保存当前查询的占位符。
		placeholders := make([]string, len(batchIDs))
		// args 保存当前查询的订单标识参数。
		args := make([]any, len(batchIDs))
		// index、orderID 保存当前查询参数的下标和订单标识。
		for index, orderID := range batchIDs {
			placeholders[index] = "?"
			args[index] = orderID
		}
		// query 保存当前批量订单查询 SQL。
		query := `SELECT order_id,item_id,buyer_id,quantity,amount,order_status,cookie_id,is_bargain,
		        receiver_name,receiver_phone,receiver_address,receiver_city,created_at,tracking_no,carrier
		 FROM orders WHERE order_id IN (` + strings.Join(placeholders, ",") + `) AND deleted_at IS NULL`
		if accountFilter != nil {
			query += ` AND cookie_id=?`
			args = append(args, *accountFilter)
		}
		// rows 保存当前批量订单查询结果集。
		rows, err := o.DB.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		// rowOrder 保存当前结果集扫描出的订单。
		for rows.Next() {
			// orderIDValue、itemID、buyerID、quantity、amount、status、cookieID、receiverName、receiverPhone、receiverAddr、receiverCity、createdAt、trackingNo、carrier 保存可空订单文本字段。
			var orderIDValue, itemID, buyerID, quantity, amount, status, cookieID, receiverName, receiverPhone, receiverAddr, receiverCity, createdAt, trackingNo, carrier sql.NullString
			// isBargain 保存当前订单砍价标记。
			var isBargain sql.NullInt64
			// scanErr 保存当前订单行扫描错误。
			if scanErr := rows.Scan(&orderIDValue, &itemID, &buyerID, &quantity, &amount, &status, &cookieID, &isBargain, &receiverName, &receiverPhone, &receiverAddr, &receiverCity, &createdAt, &trackingNo, &carrier); scanErr != nil {
				_ = rows.Close()
				return nil, scanErr
			}
			// rowOrder 保存当前结果集扫描出的订单。
			rowOrder := &Order{OrderID: orderIDValue.String, ItemID: itemID.String, BuyerID: buyerID.String, Quantity: quantity.String, Amount: amount.String, OrderStatus: status.String, CookieID: cookieID.String, IsBargain: int(isBargain.Int64), ReceiverName: receiverName.String, ReceiverPhone: receiverPhone.String, ReceiverAddr: receiverAddr.String, ReceiverCity: receiverCity.String, CreatedAt: createdAt.String, TrackingNo: trackingNo.String, Carrier: carrier.String}
			result[rowOrder.OrderID] = rowOrder
		}
		// rowsErr 保存当前批量订单结果集遍历错误。
		rowsErr := rows.Err()
		_ = rows.Close()
		if rowsErr != nil {
			return nil, rowsErr
		}
	}
	return result, nil
}

// Get 按 order_id 查询。
func (o *Orders) Get(ctx context.Context, orderID string) (*Order, error) {
	// ord 用于本次流程后续判断的ord
	var ord Order
	// isBargain、version、sysShipped 用于本次流程后续判断的isBargain、version、sysShipped
	var isBargain, version, sysShipped int
	// itemID、buyerID、specName、specValue、qty、amount、status、cookieID、receiverName、receiverPhone、receiverAddr、receiverCity、chatID、paidAt、shippedAt、completedAt、buyerReviewedAt、lastReviewRequestAt、createdAt、updatedAt、trackingNo、carrier 保存商品ID、buyerID、specName、specValue、qty、amount、status、cookieID、receiverName、receiverPhone、receiverAddr、receiverCity、chatID、paidAt、shippedAt、completedAt、buyerReviewedAt、lastReview请求At、createdAt、updatedAt、快递单号、承运商，供当前处理流程使用
	var itemID, buyerID, specName, specValue, qty, amount, status, cookieID, receiverName, receiverPhone, receiverAddr, receiverCity, chatID, paidAt, shippedAt, completedAt, buyerReviewedAt, lastReviewRequestAt, createdAt, updatedAt, trackingNo, carrier sql.NullString
	// err 用于本次流程后续判断的err
	err := o.DB.QueryRowContext(ctx,
		`SELECT order_id, item_id, buyer_id, spec_name, spec_value, quantity, amount,
		        order_status, cookie_id, is_bargain, receiver_name, receiver_phone, receiver_address,
		        receiver_city, version, chat_id, system_shipped,
		        COALESCE(paid_at,''),COALESCE(shipped_at,''),COALESCE(completed_at,''),
		        COALESCE(buyer_reviewed_at,''),COALESCE(last_review_request_at,''),review_request_count,
		        created_at, updated_at, tracking_no, carrier
		 FROM orders WHERE order_id=? AND deleted_at IS NULL`, orderID).Scan(
		&ord.OrderID, &itemID, &buyerID, &specName, &specValue, &qty, &amount,
		&status, &cookieID, &isBargain, &receiverName, &receiverPhone, &receiverAddr,
		&receiverCity, &version, &chatID, &sysShipped, &paidAt, &shippedAt, &completedAt,
		&buyerReviewedAt, &lastReviewRequestAt, &ord.ReviewRequestCount, &createdAt, &updatedAt,
		&trackingNo, &carrier)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	ord.ItemID = itemID.String
	ord.BuyerID = buyerID.String
	ord.SpecName = specName.String
	ord.SpecValue = specValue.String
	ord.Quantity = qty.String
	ord.Amount = amount.String
	ord.OrderStatus = status.String
	ord.CookieID = cookieID.String
	ord.IsBargain = isBargain
	ord.ReceiverName = receiverName.String
	ord.ReceiverPhone = receiverPhone.String
	ord.ReceiverAddr = receiverAddr.String
	ord.ReceiverCity = receiverCity.String
	ord.Version = version
	ord.ChatID = chatID.String
	ord.SystemShipped = sysShipped != 0
	ord.PaidAt = paidAt.String
	ord.ShippedAt = shippedAt.String
	ord.CompletedAt = completedAt.String
	ord.BuyerReviewedAt = buyerReviewedAt.String
	ord.LastReviewRequestAt = lastReviewRequestAt.String
	ord.CreatedAt = createdAt.String
	ord.UpdatedAt = updatedAt.String
	ord.TrackingNo = trackingNo.String
	ord.Carrier = carrier.String
	return &ord, nil
}

// boolToInt 封装boolToInt业务协调。
func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// joinSet 封装joinSet业务协调。
func joinSet(parts []string) string {
	// out 用于本次流程后续判断的out
	out := ""
	// i、p 表示当前遍历过程中的i、p
	for i, p := range parts {
		if i > 0 {
			out += ", "
		}
		out += p
	}
	return out
}
