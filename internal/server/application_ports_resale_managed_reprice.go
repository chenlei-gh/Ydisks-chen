package server

import (
	"context"

	resaleapp "xianyu-go/internal/application/resale"
)

// ResaleStaleAdvicePort 是 HTTP transport 消费的滞销调价参谋与换题建议窄端口，由 *resaleapp.StaleAdviceService 实现。
type ResaleStaleAdvicePort interface {
	// StaleAdvice 返回指定采购单的分段阶梯调价建议、买家出价信号与擦亮状态（0 MTOP）。
	StaleAdvice(ctx context.Context, userID, purchaseID int64) (resaleapp.StaleAdviceResult, error)
	// CopyAdvice 返回指定采购单的换题标题与描述建议（0 MTOP，不提供写回）。
	CopyAdvice(ctx context.Context, userID, purchaseID int64) (resaleapp.CopyAdviceResult, error)
}

// ResaleManagedRepricePort 是 HTTP transport 消费的白名单托管降价窄端口，由 *resaleapp.ManagedRepriceService 实现。
type ResaleManagedRepricePort interface {
	// GetManagedSettings 读取全局托管开关与用户熔断记录列表。
	GetManagedSettings(ctx context.Context, userID int64) (resaleapp.ManagedSettings, error)
	// SetManagedEnabled 设置全局托管开关并返回最新设置视图。
	SetManagedEnabled(ctx context.Context, userID int64, enabled bool) (resaleapp.ManagedSettings, error)
	// ListManagedPolicies 返回用户全部白名单策略视图（含有效底价、熔断与擦亮状态）。
	ListManagedPolicies(ctx context.Context, userID int64) ([]resaleapp.ManagedPolicyView, error)
	// UpsertManagedPolicy 新增或更新单品白名单策略。
	UpsertManagedPolicy(ctx context.Context, userID int64, input resaleapp.ManagedPolicyUpsertInput) (resaleapp.ManagedPolicyView, error)
	// ResetManagedCircuit 人工确认复位指定账号的持久熔断记录。
	ResetManagedCircuit(ctx context.Context, userID int64, cookieID string) (resaleapp.ManagedCircuit, error)
	// RunManagedOnce 同步执行一轮托管检查（单轮最多一件商品进入平台改价链路）。
	RunManagedOnce(ctx context.Context, userID int64) (resaleapp.ManagedRunResult, error)
}
