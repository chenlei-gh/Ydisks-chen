package engine

import (
	"context"

	"xianyu-go/internal/automation"
)

// AIReversePricer 是回复服务对自动化中心反向改价能力的窄依赖。
// 实现方（*automation.Center）内部负责双开关、报价唯一性、候选订单唯一性、节流与防重放判定；
// 调用方只做异步旁路触发，不读取其实现状态。
type AIReversePricer interface {
	// HandleAIReversePricing 评估一次「先拍后砍」反向改价请求；task 由调用方填充账号与会话/买家/商品四维事实。
	// handled 表示是否已做出终态决策，err 非空表示评估失败或外部动作结果需要人工核对。
	HandleAIReversePricing(ctx context.Context, task automation.Task) (bool, error)
}

// triggerAIReversePricing 在 AI 报价确认发送并已落库后异步触发一次反向改价旁路评估。
// 旁路任务经 beginTask 登记到账号生命周期，继承账号 runtimeCtx 并计入 activeTasks，
// 账号停止时 runtimeCtx 被取消且 waitContext 会等待 finish 执行完毕，绝不产生脱离账号生命周期的游离 goroutine。
func (r *ReplyService) triggerAIReversePricing(m ChatMessage) {
	if r == nil || r.reversePricer == nil || r.beginTask == nil {
		return
	}
	// taskCtx 是账号生命周期批准的运行上下文；finish 用于结束任务登记；accepted 表示当前是否仍接纳新任务。
	taskCtx, finish, accepted := r.beginTask()
	if !accepted {
		return
	}
	if taskCtx == nil || finish == nil {
		return
	}
	go func() {
		defer finish()
		// handled 表示本次旁路是否做出终态决策；当前仅用于标识调用完成，后续处理由编排内部收口。
		// reverseErr 保存旁路评估错误；只写告警日志，不回传给已完成的聊天回复。
		_, reverseErr := r.reversePricer.HandleAIReversePricing(taskCtx, automation.Task{
			Source:      "ws",
			AccountID:   r.cookieID,
			TriggerType: automation.TriggerAIQuoteSent,
			ChatID:      m.ChatID,
			ItemID:      m.ItemID,
			BuyerID:     m.SenderUserID,
		})
		if reverseErr != nil {
			r.logger.Warn("AI 反向改价旁路评估失败", "chat_id", m.ChatID, "item_id", m.ItemID, "err", reverseErr)
		}
	}()
}
