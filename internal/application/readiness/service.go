package readiness

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Service 是开卖就绪自检与 AI 草拟店铺话术的应用层用例实现。
// 本结构只持有消费者定义的窄 Port，不持有数据库句柄、平台客户端或 HTTP 对象，
// 因此可以脱离运行环境用假端口完成全部确定性测试。
type Service struct {
	// accounts 读取账号级非敏感自检事实，含启用状态、门禁开关、续期计划与维护计划。
	accounts AccountFactsPort
	// aiConfig 读取 AI 连接配置是否已配置的结论，零 token、零出站请求。
	aiConfig AIConfigFactsPort
	// aiConnectivity 执行 AI 连通性深度检测；每次调用都真实消耗 token，只能由显式动作触发。
	aiConnectivity AIConnectivityPort
	// budget 读取账号级 AI 预算护栏与近七日用量聚合。
	budget BudgetFactsPort
	// notifications 读取通知渠道摘要并执行显式测试发送。
	notifications NotificationFactsPort
	// replies 读取话术现状计数、发货模板套数与主营品类预填建议。
	replies ReplyFactsPort
	// draftContext 读取草拟所需的账号归属结论与既有配置正文。
	draftContext DraftContextPort
	// drafter 调用一次模型生成四类店铺话术建议；只返回建议，绝不写入任何配置。
	drafter ShopContentDrafterPort
}

// NewService 构造开卖就绪自检用例；accounts、aiConfig、budget、notifications、replies、
// draftContext 六个端口是快照与草拟的必需依赖，aiConnectivity 与 drafter 只服务显式动作端点。
// 返回值是已装配的用例；任一必需端口为 nil 时返回 ErrUnavailable，装配失败不得留下半可用对象。
func NewService(
	accounts AccountFactsPort,
	aiConfig AIConfigFactsPort,
	aiConnectivity AIConnectivityPort,
	budget BudgetFactsPort,
	notifications NotificationFactsPort,
	replies ReplyFactsPort,
	draftContext DraftContextPort,
	drafter ShopContentDrafterPort,
) (*Service, error) {
	if accounts == nil || aiConfig == nil || budget == nil || notifications == nil || replies == nil || draftContext == nil {
		return nil, ErrUnavailable
	}
	return &Service{
		accounts:       accounts,
		aiConfig:       aiConfig,
		aiConnectivity: aiConnectivity,
		budget:         budget,
		notifications:  notifications,
		replies:        replies,
		draftContext:   draftContext,
		drafter:        drafter,
	}, nil
}

// Snapshot 读取当前自检快照；不重跑任何检查，零平台请求、零 AI token、零外部副作用。
// ctx 绑定调用方取消信号；userID 是自检归属用户；
// 返回值是十七项结论聚合出的快照；参数无效返回 ErrInvalidRequest，权限拒绝返回 ErrForbidden。
func (s *Service) Snapshot(ctx context.Context, userID int64) (Snapshot, error) {
	if userID <= 0 {
		return Snapshot{}, ErrInvalidRequest
	}
	if s == nil || s.accounts == nil || s.aiConfig == nil || s.budget == nil || s.notifications == nil || s.replies == nil {
		return Snapshot{}, ErrUnavailable
	}
	// bundle 是本次读取到的全部本地事实与各自的读取结果。
	bundle := s.loadFacts(ctx, userID)
	// denied 是端口报告的权限拒绝；权限拒绝属于整次请求失败而不是单项检查失败。
	if denied := bundle.hardError(); denied != nil {
		return Snapshot{}, denied
	}
	return summarize(bundle, evaluate(bundle)), nil
}

// RunChecks 显式执行指定的深度自检项。
// keys 为空或含未知动作键时返回校验错误且不执行任何检查；单项失败只写进该项结论，已跑出的结果必须保留。
// ctx 绑定调用方取消信号；userID 是自检归属用户；keys 是待执行的动作键切片；
// 返回值是本次实际执行的结论；参数无效返回 ErrInvalidRequest，未知动作键返回 ErrUnknownCheckKey，
// 深度检测端口未装配返回 ErrUnavailable。
func (s *Service) RunChecks(ctx context.Context, userID int64, keys []string) (RunResult, error) {
	if userID <= 0 || len(keys) == 0 {
		return RunResult{}, ErrInvalidRequest
	}
	// actions 是去重后保持原顺序的合法动作键切片；校验失败时直接返回，不执行任何检查。
	actions, actionErr := normalizeActionKeys(keys)
	if actionErr != nil {
		return RunResult{}, actionErr
	}
	if s == nil || s.aiConnectivity == nil || s.notifications == nil {
		return RunResult{}, ErrUnavailable
	}
	// result 是本次执行结果；结论顺序与去重后的动作键顺序一致。
	result := RunResult{RanAtUnix: time.Now().Unix(), Checks: make([]CheckItem, 0, len(actions))}
	// action 是当前执行的动作键。
	for _, action := range actions {
		result.Checks = append(result.Checks, s.runAction(ctx, userID, action))
	}
	return result, nil
}

// normalizeActionKeys 把请求动作键去重并校验是否为已登记的动作键。
// keys 是请求给出的原始动作键切片；返回值是去重后保持原顺序的合法动作键，
// 以及第一个未知动作键触发的 ErrUnknownCheckKey（全部合法时为 nil）。
func normalizeActionKeys(keys []string) ([]string, error) {
	// actions 保存去重后保持原顺序的合法动作键。
	actions := make([]string, 0, len(keys))
	// seen 保存已经接受过的动作键，用于去重。
	seen := make(map[string]bool, len(keys))
	// key 是当前校验的请求动作键。
	for _, key := range keys {
		if !isKnownActionKey(key) {
			return nil, ErrUnknownCheckKey
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		actions = append(actions, key)
	}
	return actions, nil
}

// isKnownActionKey 判断一个字符串是否为已登记的深度检测动作键。
// key 是待判断的字符串；返回值表示它是否恰好等于三个动作键之一（检查项标识不是动作键）。
func isKnownActionKey(key string) bool {
	return key == ActionAITextPing || key == ActionAIVisionPing || key == ActionNotificationChannelSendTest
}

// runAction 执行单个深度检测动作并把结果写成结论。
// 单项失败只写进该结论的 status 与固定中文说明，绝不把已跑出的结果整体翻成错误状态。
// ctx 绑定调用方取消信号；userID 是自检归属用户；action 是已校验的合法动作键；
// 返回值是本次动作对应的检查项结论。
func (s *Service) runAction(ctx context.Context, userID int64, action string) CheckItem {
	// execute 是按动作键分派的深度检测执行器；未知动作键不会走到这里。
	var execute func() error
	switch action {
	case ActionAITextPing:
		execute = func() error { return s.aiConnectivity.PingText(ctx, userID) }
	case ActionAIVisionPing:
		execute = func() error { return s.aiConnectivity.PingVision(ctx, userID) }
	case ActionNotificationChannelSendTest:
		execute = func() error { return s.notifications.SendTestNotification(ctx, userID) }
	default:
		return checkItem("unknown", "未登记的深度检测动作", GroupAI, StatusFail, "该动作键没有对应的深度检测实现", "", false)
	}
	// executeErr 是本次深度检测的失败原因；非 nil 时只写进该项结论，不把已跑出的结果整体翻成错误状态。
	executeErr := execute()
	if executeErr != nil {
		return actionFailureItem(action, executeErr)
	}
	return actionSuccessItem(action)
}

// actionFailureItem 生成深度检测失败结论；说明固定为中文，不回显任何上游原始报错与凭证。
// action 是已校验的合法动作键；cause 是深度检测返回的错误，只用于区分权限拒绝；
// 返回值是状态为 fail 的检查项结论。
func actionFailureItem(action string, cause error) CheckItem {
	// key、title、group、blocking 是该动作键对应的检查项固定属性。
	key, title, group, blocking := actionItemIdentity(action)
	if errors.Is(cause, ErrForbidden) {
		return checkItem(key, title, group, StatusFail, "当前用户无权执行该深度检测", action, blocking)
	}
	return checkItem(key, title, group, StatusFail, "深度检测未通过，请检查该项对应的服务配置后重试", action, blocking)
}

// actionSuccessItem 生成深度检测通过结论。
// action 是已校验的合法动作键；返回值是状态为 pass 的检查项结论。
func actionSuccessItem(action string) CheckItem {
	// key、title、group、blocking 是该动作键对应的检查项固定属性。
	key, title, group, blocking := actionItemIdentity(action)
	return checkItem(key, title, group, StatusPass, fmt.Sprintf("本次深度检测已通过：%s", title), action, blocking)
}

// actionItemIdentity 返回动作键对应的检查项稳定标识、中文名称、分组与阻塞属性。
// action 是已校验的合法动作键；返回值依次是检查项标识、中文名称、分组名称与是否阻塞开卖。
func actionItemIdentity(action string) (string, string, string, bool) {
	switch action {
	case ActionAITextPing:
		return CheckAITextConnectivity, "AI 文本模型连通性", GroupAI, true
	case ActionAIVisionPing:
		return CheckAIVisionConnectivity, "AI 视觉模型连通性", GroupAI, false
	case ActionNotificationChannelSendTest:
		return CheckNotificationChannelTest, "通知渠道真实可达", GroupNotification, false
	default:
		return "unknown", "未登记的深度检测动作", GroupAI, false
	}
}
