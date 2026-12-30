package resale

import (
	"context"
	"errors"
	"fmt"
)

// ensurePendingCase 幂等创建人工待办；只有实际新建成功且通知端口存在时才发送首次提醒。
func (s *ReconcileService) ensurePendingCase(ctx context.Context, candidate ReconcileCase, action string) {
	// activeKey 是用户、待办类别与订单组成的未结案去重键，结案记录不参与本次去重。
	activeKey := fmt.Sprintf("%d:%s:%s", candidate.UserID, candidate.CaseType, candidate.OrderID)
	// _, pendingErr 保存未结案查询结果与失败原因；已有待办时直接返回以节省写入与通知。
	_, pendingErr := s.cases.GetPendingByActiveKey(ctx, candidate.UserID, activeKey)
	if pendingErr == nil {
		return
	}
	if !errors.Is(pendingErr, ErrReconcileCaseNotFound) {
		s.logger.Warn("对账待办去重查询失败，已跳过创建", "order_id", candidate.OrderID, "error", pendingErr)
		return
	}
	candidate.Status = ReconcileCaseStatusPending
	candidate.ActiveKey = activeKey
	candidate.Reason = clipReconcileReason(candidate.Reason)
	// nowUnix 是本次新建的统一创建与更新时间，避免同一记录出现两个不同秒值。
	nowUnix := s.now()
	candidate.CreatedAtUnix = nowUnix
	candidate.UpdatedAtUnix = nowUnix
	// saved、created、createErr 保存持久化结果、是否实际创建与写入失败原因。
	saved, created, createErr := s.cases.CreateReconcileCase(ctx, candidate)
	if createErr != nil {
		s.logger.Warn("创建对账待办失败", "order_id", candidate.OrderID, "error", createErr)
		return
	}
	if !created || s.notifier == nil {
		return
	}
	// notification 使用保存后的待办主键派生幂等键，确保重试不会重复提醒。
	notification := ReconcileNotification{
		CookieID: saved.CookieID, OrderID: saved.OrderID, ItemID: saved.ItemID,
		Action: action, Reason: saved.Reason, IdempotencyKey: fmt.Sprintf("resale-reconcile-case-%d", saved.ID),
	}
	// notifyErr 保存通知失败原因；待办已经落库，通知故障只记录日志而不反向撤销。
	notifyErr := s.notifier.NotifyReconcileCase(ctx, notification)
	if notifyErr != nil {
		s.logger.Warn("发送对账待办通知失败", "order_id", saved.OrderID, "error", notifyErr)
	}
}

// clipReconcileReason 按 Unicode 字符截断人工待办原因，避免多字节中文被字节截断破坏编码。
func clipReconcileReason(reason string) string {
	// runes 是原因的 Unicode 字符序列，长度语义与持久层字符上限一致。
	runes := []rune(reason)
	if len(runes) <= maxReconcileReasonRunes {
		return reason
	}
	return string(runes[:maxReconcileReasonRunes])
}
