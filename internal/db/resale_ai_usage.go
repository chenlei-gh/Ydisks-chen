package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// 转卖 AI 用量任务类型常量；取值与 resale_ai_usage_records.task_type 列一致，字符数不得超过列上限 16。
// 这些取值刻意与账号级的 text/vision/intent 白名单分开：账号级账本按账号归属，转卖账本按使用者归属，
// 混用同一套取值会让「转卖花了多少」与「账号回复花了多少」在聚合时无法区分。
const (
	// ResaleAIUsageTaskParse 是选品解析（把粘贴原文结构化为候选字段）的用量任务类型。
	ResaleAIUsageTaskParse = "resale_parse"
	// ResaleAIUsageTaskDraft 是上架写稿（把采购与验货事实整理成标题与描述）的用量任务类型。
	ResaleAIUsageTaskDraft = "resale_draft"
	// ResaleAIUsageTaskVision 是视觉链路（多模态选品、验货视觉预填与面单 OCR）的用量任务类型。
	ResaleAIUsageTaskVision = "resale_vision"
	// ResaleAIUsageTaskOcr 是快递面单 OCR 的用量任务类型；与视觉任务分开统计，便于单独看 OCR 成本。
	ResaleAIUsageTaskOcr = "resale_ocr"
	// ResaleAIUsageTaskDenoise 是行情样本 AI 去噪的用量任务类型。
	ResaleAIUsageTaskDenoise = "resale_denoise"
	// ResaleAIUsageTaskStaleTip 是滞销提示（托管降价的滞销事实解读与话术建议）的用量任务类型。
	ResaleAIUsageTaskStaleTip = "resale_stale_tip"
	// ResaleAIUsageTaskRetitle 是滞销换题（为滞销商品重写标题描述）的用量任务类型；与上架写稿分开统计。
	ResaleAIUsageTaskRetitle = "resale_retitle"
	// ResaleAIUsageTaskBrief 是每日经营简报 AI 点评的用量任务类型（12 字符，不超过 16 字符列宽）。
	ResaleAIUsageTaskBrief = "resale_brief"
)

// ResaleAIUsageRecord 是一次转卖 AI 模型请求的用量摘要，不包含提示词、响应正文或凭证。
type ResaleAIUsageRecord struct {
	// UserID 是发起本次模型请求的使用者主键；必须为正数，账本按使用者归属而不是账号归属。
	UserID int64
	// Provider 是模型服务的主机名；只保存主机名，不保存完整地址、路径或凭证。
	Provider string
	// Model 是本次实际使用的模型名称；轻量层与重型层可能不同，必须记录实际发出的那个。
	Model string
	// TaskType 是本次调用的用途，只能是本包登记的八种转卖任务类型之一。
	TaskType string
	// PromptTokens 是本次请求消耗的输入 token 数；上游不返回用量时为 0。
	PromptTokens int
	// CompletionTokens 是本次请求生成的输出 token 数；上游不返回用量时为 0。
	CompletionTokens int
	// TotalTokens 是本次请求的合计 token 数；上游不返回用量时为 0。
	TotalTokens int
	// DurationMS 是本次请求从发出到收到响应的耗时（毫秒），用于预算结算与耗时统计。
	DurationMS int64
	// Status 是本次调用的结果，只能是 success 或 failed。
	Status string
	// ErrorKind 是失败时的受控分类标签；成功时为空串，绝不保存原始错误文本。
	ErrorKind string
}

// isResaleAIUsageTaskType 判断任务类型是否属于本包登记的转卖任务类型闭集。
// taskType 是已裁剪首尾空白的任务类型取值；只接受本文件声明的八个常量，
// 账号级的 text/intent 等取值必须被拒绝，避免两类账本口径混用。
func isResaleAIUsageTaskType(taskType string) bool {
	switch taskType {
	case ResaleAIUsageTaskParse, ResaleAIUsageTaskDraft, ResaleAIUsageTaskVision,
		ResaleAIUsageTaskOcr, ResaleAIUsageTaskDenoise,
		ResaleAIUsageTaskStaleTip, ResaleAIUsageTaskRetitle, ResaleAIUsageTaskBrief:
		return true
	default:
		return false
	}
}

// ResaleAIUsageDailySummary 是某使用者在某日、某模型和某任务类型下的转卖 AI 聚合用量。
type ResaleAIUsageDailySummary struct {
	// Date 是用量日期，格式为 YYYY-MM-DD，按 UTC 归属。
	Date string
	// Provider 是模型服务主机名。
	Provider string
	// Model 是实际使用的模型名称。
	Model string
	// TaskType 是转卖用途，取值为本包登记的八种转卖任务类型之一。
	TaskType string
	// Calls 是该分组的调用总次数（含失败）。
	Calls int64
	// FailedCalls 是该分组中失败的调用次数。
	FailedCalls int64
	// PromptTokens 是该分组的输入 token 合计。
	PromptTokens int64
	// CompletionTokens 是该分组的输出 token 合计。
	CompletionTokens int64
	// TotalTokens 是该分组的 token 合计。
	TotalTokens int64
	// DurationMS 是该分组的耗时合计（毫秒）。
	DurationMS int64
}

// ResaleAIUsage 保存转卖 AI 模型请求的最小用量账本，按使用者归属，不涉及任何账号上下文。
type ResaleAIUsage struct {
	// DB 是本账本使用的数据库连接池；由组合根装配，方法在未装配时必须拒绝而不是触碰数据库。
	DB *sql.DB
}

// Record 记录一次转卖模型请求；错误信息只保存受控分类，绝不保存原始错误文本、提示词或响应正文。
// UserID 必须为正数、Model 必须非空、TaskType 必须属于转卖自有取值、Status 必须是 success 或 failed，
// 数值列不得为负；任一不满足都直接拒绝，避免账本出现无法归属或无法统计的行。
// 写入时间按 UTC 取值：跨时区部署时同一自然日的用量仍落在同一个 usage_date。
func (u *ResaleAIUsage) Record(ctx context.Context, record ResaleAIUsageRecord) error {
	if u == nil || u.DB == nil {
		return errors.New("转卖 AI 用量存储未初始化")
	}
	record.Provider = strings.TrimSpace(record.Provider)
	record.Model = strings.TrimSpace(record.Model)
	record.TaskType = strings.TrimSpace(record.TaskType)
	if record.UserID <= 0 || record.Model == "" {
		return errors.New("转卖 AI 用量记录缺少使用者或模型")
	}
	// 任务类型白名单与本包登记的转卖取值一致；新增取值必须同时更新迁移列宽（16 字符）与本处校验。
	if !isResaleAIUsageTaskType(record.TaskType) {
		return errors.New("转卖 AI 用量任务类型无效")
	}
	if record.Status != "success" && record.Status != "failed" {
		return errors.New("转卖 AI 用量状态无效")
	}
	if record.PromptTokens < 0 || record.CompletionTokens < 0 || record.TotalTokens < 0 || record.DurationMS < 0 {
		return errors.New("转卖 AI 用量数值不能为负数")
	}
	// now 是本次用量记录采用的 UTC 时间；usage_date 与 created_at_unix 都由它派生，保证同日归属一致。
	now := time.Now().UTC()
	// err 是本次用量账本插入操作的数据库错误。
	_, err := u.DB.ExecContext(ctx, `
		INSERT INTO resale_ai_usage_records
		(user_id,provider,model,task_type,prompt_tokens,completion_tokens,total_tokens,duration_ms,status,error_kind,usage_date,created_at_unix)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		record.UserID, record.Provider, record.Model, record.TaskType, record.PromptTokens,
		record.CompletionTokens, record.TotalTokens, record.DurationMS, record.Status,
		strings.TrimSpace(record.ErrorKind), now.Format("2006-01-02"), now.Unix())
	return err
}

// DailySummaryForUser 返回该使用者在日期范围内的转卖 AI 聚合用量，日期范围包含起止两天。
// 只按 user_id 过滤，不需要也不允许 JOIN cookies：转卖用例没有账号上下文，账号级聚合对本账本取不到数据。
func (u *ResaleAIUsage) DailySummaryForUser(ctx context.Context, userID int64, startDate, endDate string) ([]ResaleAIUsageDailySummary, error) {
	if u == nil || u.DB == nil {
		return nil, errors.New("转卖 AI 用量存储未初始化")
	}
	if userID <= 0 {
		return nil, ErrInvalidUserID
	}
	if !validAIUsageDate(startDate) || !validAIUsageDate(endDate) || startDate > endDate {
		return nil, errors.New("转卖 AI 用量日期范围无效")
	}
	// rows 和 err 分别保存该使用者的用量聚合查询结果集及查询错误。
	rows, err := u.DB.QueryContext(ctx, `
		SELECT u.usage_date,u.provider,u.model,u.task_type,COUNT(*),
		       SUM(CASE WHEN u.status='failed' THEN 1 ELSE 0 END),
		       SUM(u.prompt_tokens),SUM(u.completion_tokens),SUM(u.total_tokens),SUM(u.duration_ms)
		  FROM resale_ai_usage_records u
		 WHERE u.user_id=? AND u.usage_date>=? AND u.usage_date<=?
		 GROUP BY u.usage_date,u.provider,u.model,u.task_type
		 ORDER BY u.usage_date,u.provider,u.model,u.task_type`, userID, startDate, endDate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// summaries 保存该使用者日期范围内的分组用量汇总。
	var summaries []ResaleAIUsageDailySummary
	for rows.Next() { // 每次迭代处理一个分组汇总行。
		// summary 保存当前数据库结果行对应的用量汇总。
		var summary ResaleAIUsageDailySummary
		// err 是当前用量汇总行的字段扫描错误。
		if err := rows.Scan(&summary.Date, &summary.Provider, &summary.Model, &summary.TaskType,
			&summary.Calls, &summary.FailedCalls, &summary.PromptTokens, &summary.CompletionTokens,
			&summary.TotalTokens, &summary.DurationMS); err != nil {
			return nil, err
		}
		summaries = append(summaries, summary)
	}
	return summaries, rows.Err()
}
