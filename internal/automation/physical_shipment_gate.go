package automation

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"xianyu-go/internal/db"
)

// physicalShipmentGateAction 是发货单号门禁拦下订单时写入人工处理通知的动作名称。
const physicalShipmentGateAction = "实物订单自动确认发货"

// physicalShipmentGateKeyPrefix 是门禁通知幂等键的固定前缀；同一账号同一订单重复触发只告警一次，禁止引入随机值。
const physicalShipmentGateKeyPrefix = "physical-tracking:"

// ensurePhysicalOrderHasTrackingNo 在调用平台确认发货接口前拦截转卖实物订单，防止误调虚拟发货接口 consign.dummy。
// 判定口径：只有订单商品关联了转卖采购单才视为实物，虚拟卡密订单不可能命中采购单，因此虚拟链路行为完全不变。
// 「无法核实」一律拦下转人工、绝不放行：仓储未初始化、订单读取报错、采购单查询报错都属于这一类。
// 已知的非实物状态一律放行：订单确定不存在、订单缺少账号或商品标识、未命中任何采购单。
// 当前仓库尚未接入带快递公司与运单号的真实实物发货 MTOP 接口，因此已命中采购单的实物单无论是否登记快递单号均拦下转人工。
// 被拦下时不修改订单状态、不修改运行状态机，只返回包装 errActionNotPerformed 的哨兵错误。
func (e *automationActionExecutor) ensurePhysicalOrderHasTrackingNo(ctx context.Context, task Task) error {
	// reason 保存拦下原因；空串表示订单可以继续自动确认发货。
	reason := e.physicalShipmentBlockReason(ctx, task)
	if reason == "" {
		return nil
	}
	e.notifyPhysicalShipmentBlocked(ctx, task, reason)
	return fmt.Errorf("%w: %s", errActionNotPerformed, reason)
}

// physicalShipmentBlockReason 计算实物订单门禁的拦下原因；返回空串表示可以继续自动确认发货。
// 订单归属账号与商品标识一律取自本地订单事实，不信任任务快照里的 ItemID，避免恢复路径带着过期标识误判。
func (e *automationActionExecutor) physicalShipmentBlockReason(ctx context.Context, task Task) string {
	// store 及其两个仓储缺失时无法核实订单性质，按「无法核实」拦下而不是放行。
	if e.store == nil || e.store.Orders == nil || e.store.ResalePurchases == nil {
		return "无法核实订单是否属于转卖实物：仓储未初始化"
	}
	// order、orderErr 保存按订单号读取到的本地订单事实及读取错误。
	order, orderErr := e.store.Orders.Get(ctx, task.OrderID)
	// 订单确定不存在时放行：不存在任何转卖采购单可能关联它，因此不属于可判定的实物订单。
	// 付款发货链路允许在缺少预存本地订单时由幂等收口补写发货事实，门禁不得改写这个既有行为。
	if errors.Is(orderErr, db.ErrNotFound) {
		return ""
	}
	if orderErr != nil || order == nil {
		// readDetail 保存订单读取失败的原始原因，仅用于人工处理通知，不含任何凭证。
		readDetail := "订单读取结果为空"
		if orderErr != nil {
			readDetail = orderErr.Error()
		}
		return fmt.Sprintf("无法核实订单是否属于转卖实物：读取订单失败（%s）", readDetail)
	}
	// cookieID 是订单事实里的上架账号标识。
	// 任一为空时该订单不可能命中任何转卖采购单（存在性查询对空串恒为假），因此不属于可判定的实物订单，直接放行。
	// 不得把「标识缺失」当作「无法核实」拦下：付款发货链路允许在缺少预存本地订单时由幂等收口补写发货事实。
	cookieID := strings.TrimSpace(order.CookieID)
	// itemID 是订单事实里的平台商品标识，用于反查转卖采购单。
	itemID := strings.TrimSpace(order.ItemID)
	if cookieID == "" || itemID == "" {
		return ""
	}
	// physical、existsErr 保存订单商品是否关联转卖采购单及查询错误。
	physical, existsErr := e.store.ResalePurchases.ExistsByListedItem(ctx, cookieID, itemID)
	if existsErr != nil {
		return fmt.Sprintf("无法核实订单是否属于转卖实物：查询转卖采购单失败（%s）", existsErr.Error())
	}
	if !physical {
		return ""
	}
	// trackingNo 是使用者手动登记的快递单号；空白（含纯空格）视为尚未登记。
	// 无论是否已登记单号，只要尚未接入真实实物物流发货 MTOP 接口，都必须拦下转人工，杜绝误调虚拟发货 consign.dummy。
	if strings.TrimSpace(order.TrackingNo) == "" {
		return "转卖实物订单尚未登记快递单号，且暂未接入实物物流发货接口，已停止自动确认发货，请前往闲鱼端手动发货"
	}
	return "转卖实物订单虽已登记快递单号，但暂未接入实物物流发货接口，已停止自动确认发货（避免误调虚拟发货），请前往闲鱼端手动发货"
}

// notifyPhysicalShipmentBlocked 发送发货单号门禁的人工处理通知；通知闭包未装配时只拦下、不 panic。
func (e *automationActionExecutor) notifyPhysicalShipmentBlocked(ctx context.Context, task Task, reason string) {
	if e.notifyManualIntervention == nil {
		return
	}
	// notifyCtx 保证动作上下文取消后人工处理通知仍有独立的入队预算。
	notifyCtx, notifyCancel := newAutomationRunCompensationContext(ctx)
	defer notifyCancel()
	e.notifyManualIntervention(notifyCtx, task, physicalShipmentGateAction, reason, physicalShipmentGateKeyPrefix+task.AccountID+":"+task.OrderID)
}
