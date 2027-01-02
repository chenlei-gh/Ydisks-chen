package automation

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"xianyu-go/internal/db"
)

// ErrVirtualShipmentBlocked 表示确认发货被统一实物发货门禁拦下，未调用平台虚拟确认发货接口 consign.dummy。
var ErrVirtualShipmentBlocked = errors.New("已拦截虚拟确认发货")

// physicalShipmentGateAction 是发货单号门禁拦下订单时写入人工处理通知的动作名称。
const physicalShipmentGateAction = "实物订单自动确认发货"

// physicalShipmentGateKeyPrefix 是门禁通知幂等键的固定前缀；同一账号同一订单重复触发只告警一次，禁止引入随机值。
const physicalShipmentGateKeyPrefix = "physical-tracking:"

// ensurePhysicalOrderHasTrackingNo 在调用平台确认发货接口前拦截转卖实物订单及非无需邮寄商品，防止误调虚拟发货接口 consign.dummy。
// 判定口径由 VirtualShipmentBlockReason 统一提供，供自动发货、人工「完整发货」和人工「仅修改发货状态」共用。
//
// 被拦下时不修改订单状态、不修改运行状态机，只返回包装 errActionNotPerformed 的哨兵错误。
func (e *automationActionExecutor) ensurePhysicalOrderHasTrackingNo(ctx context.Context, task Task) error {
	// reason 保存拦下原因；空串表示订单可以继续确认发货。
	reason := e.physicalShipmentBlockReason(ctx, task)
	if reason == "" {
		return nil
	}
	e.notifyPhysicalShipmentBlocked(ctx, task, reason)
	return fmt.Errorf("%w: %s", errActionNotPerformed, reason)
}

// physicalShipmentBlockReason 计算实物订单门禁的拦下原因；返回空串表示可以继续确认发货。
// 订单归属账号与商品标识一律取自本地订单事实，不信任任务快照里的 ItemID，避免恢复路径带着过期标识误判。
func (e *automationActionExecutor) physicalShipmentBlockReason(ctx context.Context, task Task) string {
	return VirtualShipmentBlockReason(ctx, e.store, task.AccountID, task.OrderID)
}

// VirtualShipmentBlockReason 统一校验订单是否允许调用平台虚拟确认发货接口 consign.dummy。
// 参数：
//   - ctx 用于约束本地订单、转卖采购单及商品事实查询生命周期；
//   - store 提供 Orders、ResalePurchases 与 Items 只读查询仓储；
//   - expectedCookieID 是调用方声明的账号标识；非空时必须与本地订单的 cookie_id 一致，防止跨账号错单误发；
//   - orderID 是待确认发货的平台订单号。
//
// 返回空串表示订单明确属于无需邮寄（postage_mode == "none"）且未关联转卖采购单的普通商品，允许走虚拟确认发货；
// 其余情况（转卖实物、非 none 或空邮费模式、缺少商品/订单、跨账号错配、读取失败或依赖未初始化）一律返回非空拦截原因。
func VirtualShipmentBlockReason(ctx context.Context, store *db.Store, expectedCookieID, orderID string) string {
	// store 及其三个依赖仓储缺失时无法核实订单性质，按「无法核实」拦下而不是放行。
	if store == nil || store.Orders == nil || store.ResalePurchases == nil || store.Items == nil {
		return "无法核实订单是否属于无需邮寄的虚拟商品：仓储未初始化"
	}
	// order、orderErr 保存按订单号读取到的本地订单事实及读取错误。
	order, orderErr := store.Orders.Get(ctx, orderID)
	// 订单不存在时无法核实是否属于无需邮寄的虚拟商品，严防误调虚拟确认发货接口，一律拦下转人工。
	if errors.Is(orderErr, db.ErrNotFound) {
		return "无法核实商品是否为无需邮寄的虚拟商品：本地订单不存在，已停止自动确认发货（避免误调虚拟发货），请先核实订单并前往闲鱼端手动发货"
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
	// 任一为空时无法反查转卖采购单或本地商品邮费模式，一律拦下转人工。
	cookieID := strings.TrimSpace(order.CookieID)
	// itemID 是订单事实里的平台商品标识，用于反查转卖采购单及本地商品邮费模式。
	itemID := strings.TrimSpace(order.ItemID)
	if cookieID == "" || itemID == "" {
		return "无法核实商品是否为无需邮寄的虚拟商品：订单缺少账号或商品标识，已停止自动确认发货（避免误调虚拟发货），请先核实订单并前往闲鱼端手动发货"
	}
	// expected 是去除空白后的调用方账号标识，用于阻止请求账号与订单归属账号不一致时误发。
	if expected := strings.TrimSpace(expectedCookieID); expected != "" && cookieID != expected {
		return "无法核实订单归属：订单账号与当前请求账号不一致，已停止确认发货（避免误调虚拟发货），请先核实订单"
	}
	// physical、existsErr 保存订单商品是否关联转卖采购单及查询错误。
	physical, existsErr := store.ResalePurchases.ExistsByListedItem(ctx, cookieID, itemID)
	if existsErr != nil {
		return fmt.Sprintf("无法核实订单是否属于转卖实物：查询转卖采购单失败（%s）", existsErr.Error())
	}
	if physical {
		// trackingNo 是使用者手动登记的快递单号；空白（含纯空格）视为尚未登记。
		// 无论是否已登记单号，只要尚未接入真实实物物流发货 MTOP 接口，都必须拦下转人工，杜绝误调虚拟发货 consign.dummy。
		if strings.TrimSpace(order.TrackingNo) == "" {
			return "转卖实物订单尚未登记快递单号，且暂未接入实物物流发货接口，已停止自动确认发货，请前往闲鱼端手动发货"
		}
		return "转卖实物订单虽已登记快递单号，但暂未接入实物物流发货接口，已停止自动确认发货（避免误调虚拟发货），请前往闲鱼端手动发货"
	}
	// 直发映射即使被误标为无需邮寄（postage_mode="none"），也绝不允许调用虚拟确认发货接口 consign.dummy。
	if store.ResaleDropship != nil {
		// dropship、dropshipErr 保存启用中直发映射查询结果与数据库错误。
		dropship, dropshipErr := store.ResaleDropship.HasEnabledDropshipListing(ctx, cookieID, itemID)
		if dropshipErr != nil {
			return fmt.Sprintf("无法核实订单是否属于厂家直发实物：查询直发映射失败（%s）", dropshipErr.Error())
		}
		if dropship {
			if strings.TrimSpace(order.TrackingNo) == "" {
				return "厂家直发订单尚未登记上游快递单号，已停止确认发货（避免误调虚拟发货），请先在直发待采购队列完成人工采购"
			}
			return "厂家直发订单暂未接入真实实物物流发货接口，已停止确认发货（避免误调虚拟发货），请前往闲鱼端手动发货"
		}
	}
	return itemPostageBlockReason(ctx, store.Items, cookieID, itemID)
}

// itemPostageBlockReason 核实普通订单商品的本地邮费模式；仅明确记录为 none（无需邮寄）才返回空串放行。
// items 为本地商品仓储，cookieID 与 itemID 共同定位待核实的商品记录。
func itemPostageBlockReason(ctx context.Context, items *db.Items, cookieID, itemID string) string {
	// item、itemErr 保存按 (cookieID, itemID) 读取到的本地商品记录及查询错误。
	item, itemErr := items.Get(ctx, cookieID, itemID)
	if errors.Is(itemErr, db.ErrNotFound) {
		return "无法核实商品是否为无需邮寄的虚拟商品：本地商品不存在，已停止自动确认发货（避免误调虚拟发货），请先在商品页同步并标记为「无需邮寄」或前往闲鱼端手动发货"
	}
	if itemErr != nil || item == nil {
		// readDetail 保存商品读取失败的原始原因，仅用于人工处理通知，不含任何凭证。
		readDetail := "商品读取结果为空"
		if itemErr != nil {
			readDetail = itemErr.Error()
		}
		return fmt.Sprintf("无法核实商品是否为无需邮寄的虚拟商品：读取本地商品失败（%s）", readDetail)
	}
	// postageMode 是去除空白后的本地商品邮费模式，严格匹配 none 才允许走虚拟确认发货接口。
	postageMode := strings.TrimSpace(item.PostageMode)
	if postageMode == "none" {
		return ""
	}
	if postageMode == "" {
		return "商品未标记邮费模式，无法确认是否无需邮寄，已停止自动确认发货（避免误调虚拟发货）；如确属虚拟商品，请在商品页手动标记为「无需邮寄」"
	}
	return fmt.Sprintf("商品邮费模式为 %s（非无需邮寄），疑似实物商品，已停止自动确认发货（避免误调虚拟发货），请前往闲鱼端手动发货", postageMode)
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
