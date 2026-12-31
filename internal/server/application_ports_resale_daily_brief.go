package server

import (
	"context"

	resaleapp "xianyu-go/internal/application/resale"
)

// ResaleDailyBriefPort 是 HTTP transport 消费的每日经营简报窄端口，由 *resaleapp.DailyBriefService 实现。
type ResaleDailyBriefPort interface {
	// GetDailyBriefSettings 读取指定用户的每日简报开关与推送时间设置。
	GetDailyBriefSettings(ctx context.Context, userID int64) (resaleapp.DailyBriefSettings, error)
	// UpdateDailyBriefSettings 校验并保存指定用户的每日简报开关与推送时间设置。
	UpdateDailyBriefSettings(ctx context.Context, userID int64, settings resaleapp.DailyBriefSettings) (resaleapp.DailyBriefSettings, error)
	// ListDailyBriefRuns 按倒序返回指定用户最近的简报运行记录，limit 合法范围为 1 到 50。
	ListDailyBriefRuns(ctx context.Context, userID int64, limit int) ([]resaleapp.DailyBriefRun, error)
	// PreviewDailyBrief 按当前事实计算一次简报预览，不写运行表也不发送通知。
	PreviewDailyBrief(ctx context.Context, userID int64, useAI bool) (resaleapp.DailyBriefResult, error)
	// SendDailyBrief 立即生成并持久化一次手动简报，落库成功后投递到用户启用的通知渠道。
	SendDailyBrief(ctx context.Context, userID int64) (resaleapp.DailyBriefResult, error)
}

// ResaleAdvancedModelsPort 是 HTTP transport 消费的进阶只读观察模型窄端口，由 *resaleapp.AdvancedModelsService 实现。
type ResaleAdvancedModelsPort interface {
	// GetAdvancedModelsSnapshot 返回 JS 价差、MVT 流动性切换与分数凯利三模型的只读观察快照。
	GetAdvancedModelsSnapshot(ctx context.Context, userID int64) (resaleapp.AdvancedModelsSnapshot, error)
	// GetBOCPDObservation 返回指定关键词与跌幅门限下的低频贝叶斯在线变点观察结果。
	GetBOCPDObservation(ctx context.Context, userID int64, keyword string, minDropBps int) (resaleapp.BOCPDResult, error)
}
