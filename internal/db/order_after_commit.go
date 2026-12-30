package db

import "context"

// OrderStatusChange 描述一条已经成功提交的订单状态变化事实，供提交后回调驱动下游对账。
// 两个状态字段一律是 NormalizeOrderStatus 归一后的文本：回调方无需再处理平台数字码与历史别名。
type OrderStatusChange struct {
	// OrderID 是发生状态变化的订单标识，取本次写入实际落库的 order_id。
	OrderID string
	// CookieID 是该订单的账号标识；本次写入未提供账号时沿用库内已有归属。
	CookieID string
	// FromStatus 是写入前库内状态的归一化结果；新建订单由占位插入写成 unknown。
	FromStatus string
	// ToStatus 是本次实际写入状态的归一化结果；被防倒退规则拦下时不会产生变化。
	ToStatus string
}

// orderAfterCommitMaxChanges 限制单次提交后回调最多携带的变更条数。
// 一次全量同步可能推进上千条订单，全部交给回调会把对账开销放大到与同步同量级；
// 超出部分留待后续同步补齐，本层不做截断以外的任何补偿。
const orderAfterCommitMaxChanges = 200

// notifyAfterCommit 在订单写入已经提交后同步触发 AfterCommit 回调。
// ctx 为 nil 时退化为 Background；ctx 已取消时直接跳过，把变化留给下一次订单同步补齐。
// 回调 panic 被隔离：通知是提交后的旁路，绝不能打挂已经成功的写入方。
func (o *Orders) notifyAfterCommit(ctx context.Context, changes []OrderStatusChange) {
	if o == nil || o.AfterCommit == nil || len(changes) == 0 {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return
	}
	// deduped 保存按订单去重并截断后的变更，顺序为各订单首次出现的位置。
	deduped := dedupeOrderStatusChanges(changes)
	// 回调 panic 的返回值在此显式丢弃：通知失败不影响已经提交的事实。
	defer func() { _ = recover() }()
	o.AfterCommit(ctx, deduped)
}

// dedupeOrderStatusChanges 按订单标识去重，同一订单只保留最后一次出现的变化。
// 结果顺序是各订单标识首次出现的位置，保证同一批输入得到确定性的回调顺序；
// 去重后仍超过 orderAfterCommitMaxChanges 时按该顺序硬截断。
func dedupeOrderStatusChanges(changes []OrderStatusChange) []OrderStatusChange {
	// latest 保存每个订单标识最后一次出现的变化。
	latest := make(map[string]OrderStatusChange, len(changes))
	// order 保存去重后仍需保留的订单标识，顺序为各标识首次出现的位置。
	order := make([]string, 0, len(changes))
	// change 是当前遍历到的状态变化。
	for _, change := range changes {
		// known 表示该订单标识已经登记过位置，重复出现只覆盖值、不改变位置。
		if _, known := latest[change.OrderID]; !known {
			order = append(order, change.OrderID)
		}
		latest[change.OrderID] = change
	}
	if len(order) > orderAfterCommitMaxChanges {
		order = order[:orderAfterCommitMaxChanges]
	}
	// deduped 保存去重截断后的结果；初始化为空切片让回调拿到非 nil 值。
	deduped := make([]OrderStatusChange, 0, len(order))
	// orderID 是当前待回填的订单标识。
	for _, orderID := range order {
		deduped = append(deduped, latest[orderID])
	}
	return deduped
}
