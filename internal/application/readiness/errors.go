// Package readiness 提供开卖就绪自检与 AI 草拟店铺话术的纯应用层用例。
//
// 本包只依赖消费者定义的窄 Port，不感知 HTTP、数据库模型、平台客户端或具体网络实现，
// 因此整个包不 import 任何 xianyu-go/internal 子包。全部自检项只读取本地事实，
// 零平台请求；会消耗 AI token 或产生真实外部副作用的检查项在快照里恒为 not_run，
// 只能由显式动作端点触发。
package readiness

import "errors"

var (
	// ErrInvalidRequest 表示调用方给出的用户标识、动作键或草拟参数不满足用例前置条件；
	// transport 层必须把它映射为 400，且不得在此时执行任何检查或模型调用。
	ErrInvalidRequest = errors.New("开卖就绪自检请求参数无效")
	// ErrUnknownCheckKey 表示显式深度检测请求包含未登记的动作键；
	// transport 层必须把它映射为 400，且不得在此时执行任何检查。
	ErrUnknownCheckKey = errors.New("开卖就绪自检动作键未知")
	// ErrAccountNotFound 表示草拟目标账号不存在或不属于当前用户；
	// transport 层必须把它映射为 404，且本用例保证此时零模型调用。
	ErrAccountNotFound = errors.New("开卖就绪草拟账号不存在")
	// ErrForbidden 表示当前用户无权执行该自检或草拟动作；transport 层必须把它映射为 403。
	ErrForbidden = errors.New("无权执行开卖就绪自检")
	// ErrDraftUnavailable 表示 AI 上游不可用、返回无法解析或草拟结果未通过归一校验；
	// transport 层必须把它映射为 502，且响应文案由 transport 固定，不回显任何上游原文。
	ErrDraftUnavailable = errors.New("开卖就绪草拟不可用")
	// ErrUnavailable 表示自检或草拟所需的依赖尚未装配；transport 层必须把它映射为 500。
	ErrUnavailable = errors.New("开卖就绪自检服务未启用")
)
