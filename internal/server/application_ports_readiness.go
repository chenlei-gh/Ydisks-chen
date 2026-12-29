package server

import (
	"context"

	readinessapp "xianyu-go/internal/application/readiness"
)

// ReadinessPort 定义开卖就绪自检与店铺话术草拟的传输层端口。
//
// 本接口由传输层（消费者）定义并保持最小：只声明三个 handler 真正调用的方法，
// 组合根交付的 *readinessapp.Service 同时满足它。快照只读本地事实，零平台请求、零 token、零外部副作用；
// 深度检测与草拟才会真实消耗 token 或真实发出通知，因此两者只能由显式动作端点触发。
//
// 三个方法一律按用户归属：userID 由认证会话提供，绝不从请求体读取，
// 否则调用方可以冒充他人读取账号与配置事实，或用别人的账号消耗 AI 预算。
type ReadinessPort interface {
	// Snapshot 读取当前自检快照；不重跑任何检查，因此调用它不会消耗预算也不会发出通知。
	// ctx 绑定调用方取消信号；userID 是自检归属用户，必须为正数；
	// 返回值是十七项结论聚合出的快照，以及应用层错误（参数无效、权限拒绝、依赖未装配）。
	Snapshot(ctx context.Context, userID int64) (readinessapp.Snapshot, error)
	// RunChecks 显式执行使用者勾选的深度自检项；每次调用都可能真实消耗 token 或真实发出通知。
	// ctx 绑定调用方取消信号；userID 是自检归属用户；keys 是待执行的动作键切片，
	// 为空或含未登记动作键时应用层整体拒绝且不执行任何检查；
	// 返回值是本次实际执行的结论与整次请求的失败原因；单项失败只写进该项结论，不把已跑出的结果整体翻成错误。
	RunChecks(ctx context.Context, userID int64, keys []string) (readinessapp.RunResult, error)
	// DraftShopContent 按主营品类调用一次模型生成四类店铺话术建议；只返回建议，绝不写入任何配置。
	// ctx 绑定调用方取消信号；userID 是草拟发起用户；cookieID 定位账号级配置归属；category 是使用者输入的主营品类；
	// 返回值是合并既有配置事实后的草拟结果；账号不归属时应用层保证零模型调用。
	DraftShopContent(ctx context.Context, userID int64, cookieID, category string) (readinessapp.Draft, error)
}

// 编译期确认应用层用例满足传输层端口；两者方法签名逐字一致，组合根只需交付同一个服务实例。
var _ ReadinessPort = (*readinessapp.Service)(nil)
