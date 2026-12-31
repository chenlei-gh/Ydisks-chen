package adapter

import (
	"context"
	"errors"
	"regexp"
	"strings"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// resaleBriefTimePattern 是简报推送时间的合法格式（HH:MM，24 小时制）；
// 用户设置值只有完整匹配该正则才被采用，脏值一律回退应用层默认时间，避免调度器解析失败。
var resaleBriefTimePattern = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// ResaleBriefRepository 把应用层每日简报持久化端口与进阶模型只读端口适配到 internal/db 既有仓储。
// 本适配器只做委托与 Row struct ↔ 应用层 struct 的按名映射，不写任何 SQL，也不做业务判断；
// 所有切片返回值保证非 nil，让「无数据」序列化为空数组而不是 null。
type ResaleBriefRepository struct {
	// store 是数据库入口；各方法按需取其中的窄仓储，缺失时返回明确错误而不是空指针崩溃。
	store *db.Store
}

// NewResaleBriefRepository 创建每日简报与进阶模型共用的仓储适配器。
// store 是组合根构造的数据库入口；为 nil 时仍构造成功，由各方法入口的装配校验拒绝。
func NewResaleBriefRepository(store *db.Store) *ResaleBriefRepository {
	return &ResaleBriefRepository{store: store}
}

// validate 确认适配器与数据库入口已装配；未装配时所有方法都必须拒绝而不是触碰数据库。
// 返回值是装配校验的失败原因，装配完整时为 nil。
func (r *ResaleBriefRepository) validate() error {
	if r == nil || r.store == nil {
		return errors.New("每日简报仓储适配器未初始化")
	}
	return nil
}

// dailyBrief 返回已校验装配的简报台账仓储；适配器或台账仓储缺失时返回明确错误。
func (r *ResaleBriefRepository) dailyBrief() (*db.ResaleDailyBrief, error) {
	// validateErr 保存装配校验的失败原因。
	if validateErr := r.validate(); validateErr != nil {
		return nil, validateErr
	}
	if r.store.ResaleDailyBrief == nil {
		return nil, errors.New("每日简报台账仓储未初始化")
	}
	return r.store.ResaleDailyBrief, nil
}

// userSettings 返回已校验装配的用户设置仓储；适配器或设置仓储缺失时返回明确错误。
func (r *ResaleBriefRepository) userSettings() (*db.UserSettings, error) {
	// validateErr 保存装配校验的失败原因。
	if validateErr := r.validate(); validateErr != nil {
		return nil, validateErr
	}
	if r.store.UserSettings == nil {
		return nil, errors.New("用户设置仓储未初始化")
	}
	return r.store.UserSettings, nil
}

// GetDailyBriefSettings 读取用户简报开关与推送时间；无记录返回默认 {false, "09:00"}。
// 开关值恰为 "true" 才视为开启；时间值只有完整匹配 HH:MM 正则才采用，脏值（含空串）回退默认时间。
func (r *ResaleBriefRepository) GetDailyBriefSettings(ctx context.Context, userID int64) (resaleapp.DailyBriefSettings, error) {
	// settings、settingsErr 保存用户设置仓储与装配校验失败原因。
	settings, settingsErr := r.userSettings()
	if settingsErr != nil {
		return resaleapp.DailyBriefSettings{}, settingsErr
	}
	if userID <= 0 {
		return resaleapp.DailyBriefSettings{}, errors.New("读取简报设置需要有效的用户身份")
	}
	// enabledValue、enabledErr 保存开关设置原始值与读取失败原因；缺键时仓储返回空串。
	enabledValue, enabledErr := settings.GetForUser(ctx, userID, resaleapp.UserSettingDailyBriefEnabled)
	if enabledErr != nil {
		return resaleapp.DailyBriefSettings{}, enabledErr
	}
	// timeValue、timeErr 保存推送时间原始值与读取失败原因。
	timeValue, timeErr := settings.GetForUser(ctx, userID, resaleapp.UserSettingDailyBriefTime)
	if timeErr != nil {
		return resaleapp.DailyBriefSettings{}, timeErr
	}
	// result 是待返回的设置；开关只认字面 "true"，时间先落默认值再按正则决定是否采用存储值。
	result := resaleapp.DailyBriefSettings{Enabled: enabledValue == "true", Time: resaleapp.DailyBriefDefaultTime}
	if resaleBriefTimePattern.MatchString(timeValue) {
		result.Time = timeValue
	}
	return result, nil
}

// SaveDailyBriefSettings 覆盖写入用户简报开关与时间两个键；开关存 "true"/"false"，
// 时间存裁剪首尾空白后的值，空串兜底写默认时间，保证后续读取不会遇到空时间。
func (r *ResaleBriefRepository) SaveDailyBriefSettings(ctx context.Context, userID int64, settings resaleapp.DailyBriefSettings) error {
	// store、settingsErr 保存用户设置仓储与装配校验失败原因。
	store, settingsErr := r.userSettings()
	if settingsErr != nil {
		return settingsErr
	}
	if userID <= 0 {
		return errors.New("保存简报设置需要有效的用户身份")
	}
	// enabledValue 是开关的持久化字面值；只允许 "true" 与 "false" 两种取值。
	enabledValue := "false"
	if settings.Enabled {
		enabledValue = "true"
	}
	// timeValue 是裁剪后的推送时间；空串兜底默认时间，避免写入无法调度的空值。
	timeValue := strings.TrimSpace(settings.Time)
	if timeValue == "" {
		timeValue = resaleapp.DailyBriefDefaultTime
	}
	// enabledErr 保存开关写入失败原因；失败立即返回，不再写时间键。
	if enabledErr := store.SetForUser(ctx, userID, resaleapp.UserSettingDailyBriefEnabled, enabledValue); enabledErr != nil {
		return enabledErr
	}
	return store.SetForUser(ctx, userID, resaleapp.UserSettingDailyBriefTime, timeValue)
}

// ClaimScheduledBriefRun 原子认领指定用户与 runKey 的定时运行；委托台账仓储的同名方法并映射行类型。
func (r *ResaleBriefRepository) ClaimScheduledBriefRun(ctx context.Context, userID int64, runKey, runDate string, nowUnix int64) (resaleapp.DailyBriefRun, bool, error) {
	// brief、briefErr 保存简报台账仓储与装配校验失败原因。
	brief, briefErr := r.dailyBrief()
	if briefErr != nil {
		return resaleapp.DailyBriefRun{}, false, briefErr
	}
	// row、claimed、claimErr 保存认领结果行、是否认领成功与失败原因。
	row, claimed, claimErr := brief.ClaimScheduledBriefRun(ctx, userID, runKey, runDate, nowUnix)
	if claimErr != nil {
		return resaleapp.DailyBriefRun{}, false, claimErr
	}
	return resaleBriefRunFromRow(row), claimed, nil
}

// CreateManualBriefRun 插入一条手动触发的 running 运行行；先把应用层运行参数映射为台账行，落库后再映射回应用层类型。
func (r *ResaleBriefRepository) CreateManualBriefRun(ctx context.Context, run resaleapp.DailyBriefRun) (resaleapp.DailyBriefRun, error) {
	// brief、briefErr 保存简报台账仓储与装配校验失败原因。
	brief, briefErr := r.dailyBrief()
	if briefErr != nil {
		return resaleapp.DailyBriefRun{}, briefErr
	}
	// created、createErr 保存落库后的完整台账行与插入失败原因。
	created, createErr := brief.CreateManualBriefRun(ctx, resaleBriefRunToRow(run))
	if createErr != nil {
		return resaleapp.DailyBriefRun{}, createErr
	}
	return resaleBriefRunFromRow(created), nil
}

// CompleteBriefRun 把 running 行更新为 succeeded 并写入正文与指标 JSON；参数语义与台账仓储完全一致，直接委托。
func (r *ResaleBriefRepository) CompleteBriefRun(ctx context.Context, runID int64, title, body, textSource, aiNote, metricsJSON string, windowStartUnix, windowEndUnix, sevenDayStartUnix, sevenDayEndUnix, finishedAtUnix int64) error {
	// brief、briefErr 保存简报台账仓储与装配校验失败原因。
	brief, briefErr := r.dailyBrief()
	if briefErr != nil {
		return briefErr
	}
	return brief.CompleteBriefRun(ctx, runID, title, body, textSource, aiNote, metricsJSON, windowStartUnix, windowEndUnix, sevenDayStartUnix, sevenDayEndUnix, finishedAtUnix)
}

// UpdateBriefRunNotification 回写通知入队渠道数与是否已通知标记；直接委托台账仓储。
func (r *ResaleBriefRepository) UpdateBriefRunNotification(ctx context.Context, runID int64, channelCount int64, notified bool, updatedAtUnix int64) error {
	// brief、briefErr 保存简报台账仓储与装配校验失败原因。
	brief, briefErr := r.dailyBrief()
	if briefErr != nil {
		return briefErr
	}
	return brief.UpdateBriefRunNotification(ctx, runID, channelCount, notified, updatedAtUnix)
}

// FailBriefRun 仅把仍为 running 的行置为 failed 并记录受控 errorKind；直接委托台账仓储。
func (r *ResaleBriefRepository) FailBriefRun(ctx context.Context, runID int64, errorKind string, finishedAtUnix int64) error {
	// brief、briefErr 保存简报台账仓储与装配校验失败原因。
	brief, briefErr := r.dailyBrief()
	if briefErr != nil {
		return briefErr
	}
	return brief.FailBriefRun(ctx, runID, errorKind, finishedAtUnix)
}

// ListBriefRuns 按主键倒序返回该用户最近 limit 条运行记录；返回值保证非 nil 切片。
func (r *ResaleBriefRepository) ListBriefRuns(ctx context.Context, userID int64, limit int) ([]resaleapp.DailyBriefRun, error) {
	// brief、briefErr 保存简报台账仓储与装配校验失败原因。
	brief, briefErr := r.dailyBrief()
	if briefErr != nil {
		return nil, briefErr
	}
	// rows、listErr 保存台账行切片与查询失败原因。
	rows, listErr := brief.ListBriefRuns(ctx, userID, limit)
	if listErr != nil {
		return nil, listErr
	}
	// runs 是映射后的应用层运行记录；初始化为空切片保证无数据时非 nil。
	runs := make([]resaleapp.DailyBriefRun, 0, len(rows))
	// row 是当前待映射的台账运行行。
	for _, row := range rows {
		runs = append(runs, resaleBriefRunFromRow(row))
	}
	return runs, nil
}

// ListDailyBriefEnabledUserIDs 返回开启每日简报的用户主键列表；DB 层已钳制 limit 到 [1,50]，此处保证返回非 nil。
func (r *ResaleBriefRepository) ListDailyBriefEnabledUserIDs(ctx context.Context, limit int) ([]int64, error) {
	// settings、settingsErr 保存用户设置仓储与装配校验失败原因。
	settings, settingsErr := r.userSettings()
	if settingsErr != nil {
		return nil, settingsErr
	}
	// ids、listErr 保存开启用户主键列表与查询失败原因。
	ids, listErr := settings.ListEnabledDailyBriefUserIDs(ctx, limit)
	if listErr != nil {
		return nil, listErr
	}
	if ids == nil {
		return make([]int64, 0), nil
	}
	return ids, nil
}

// GetWindowSalesAggregate 统计半开窗口内未退货成交毛利与扣费聚合；委托台账仓储并按名映射聚合字段。
func (r *ResaleBriefRepository) GetWindowSalesAggregate(ctx context.Context, userID, startUnix, endUnix, defaultSellShippingCents int64, platformFeeBps, returnLossBps int) (resaleapp.BriefSalesAggregate, error) {
	// brief、briefErr 保存简报台账仓储与装配校验失败原因。
	brief, briefErr := r.dailyBrief()
	if briefErr != nil {
		return resaleapp.BriefSalesAggregate{}, briefErr
	}
	// row、aggErr 保存数据库聚合行与查询失败原因。
	row, aggErr := brief.GetWindowSalesAggregate(ctx, userID, startUnix, endUnix, defaultSellShippingCents, platformFeeBps, returnLossBps)
	if aggErr != nil {
		return resaleapp.BriefSalesAggregate{}, aggErr
	}
	return resaleapp.BriefSalesAggregate{
		SaleCount:               row.SaleCount,
		GrossCents:              row.GrossCents,
		PlatformFeeCents:        row.PlatformFeeCents,
		ExpectedReturnLossCents: row.ExpectedReturnLossCents,
		UnknownCostSales:        row.UnknownCostSales,
	}, nil
}

// GetWindowReturnAggregate 返回窗口内实际退货损失金额、退货行数与已标记退货的成交单数；签名一致，直接委托。
func (r *ResaleBriefRepository) GetWindowReturnAggregate(ctx context.Context, userID, startUnix, endUnix int64) (int64, int64, int64, error) {
	// brief、briefErr 保存简报台账仓储与装配校验失败原因。
	brief, briefErr := r.dailyBrief()
	if briefErr != nil {
		return 0, 0, 0, briefErr
	}
	return brief.GetWindowReturnAggregate(ctx, userID, startUnix, endUnix)
}

// ListPressurePurchaseCandidates 返回压货在售单精确总数与前 limit 条候选；映射候选行并保证切片非 nil。
func (r *ResaleBriefRepository) ListPressurePurchaseCandidates(ctx context.Context, userID, nowUnix int64, thresholdDays, limit int) (int64, []resaleapp.PressureCandidateRow, error) {
	// brief、briefErr 保存简报台账仓储与装配校验失败原因。
	brief, briefErr := r.dailyBrief()
	if briefErr != nil {
		return 0, nil, briefErr
	}
	// total、rows、listErr 保存精确总数、数据库候选行与查询失败原因。
	total, rows, listErr := brief.ListPressurePurchaseCandidates(ctx, userID, nowUnix, thresholdDays, limit)
	if listErr != nil {
		return 0, nil, listErr
	}
	// candidates 是映射后的应用层候选；初始化为空切片保证无数据时非 nil。
	candidates := make([]resaleapp.PressureCandidateRow, 0, len(rows))
	// row 是当前待映射的数据库压货候选行。
	for _, row := range rows {
		candidates = append(candidates, resaleapp.PressureCandidateRow{
			PurchaseID:         row.PurchaseID,
			Title:              row.Title,
			ListedAtUnix:       row.ListedAtUnix,
			ExpectedPriceCents: row.ExpectedPriceCents,
			FloorPriceCents:    row.FloorPriceCents,
		})
	}
	return total, candidates, nil
}

// GetReconcileSummary 返回待核对对账精确总数与前 limit 条明细；映射明细行并保证切片非 nil。
func (r *ResaleBriefRepository) GetReconcileSummary(ctx context.Context, userID int64, limit int) (int64, []resaleapp.BriefReconcileItem, error) {
	// brief、briefErr 保存简报台账仓储与装配校验失败原因。
	brief, briefErr := r.dailyBrief()
	if briefErr != nil {
		return 0, nil, briefErr
	}
	// total、rows、listErr 保存精确总数、数据库对账行与查询失败原因。
	total, rows, listErr := brief.GetReconcileSummary(ctx, userID, limit)
	if listErr != nil {
		return 0, nil, listErr
	}
	// items 是映射后的应用层对账明细；初始化为空切片保证无数据时非 nil。
	items := make([]resaleapp.BriefReconcileItem, 0, len(rows))
	// row 是当前待映射的数据库对账行。
	for _, row := range rows {
		items = append(items, resaleapp.BriefReconcileItem{
			ID:            row.ID,
			CaseType:      row.CaseType,
			OrderID:       row.OrderID,
			AmountCents:   row.AmountCents,
			Reason:        row.Reason,
			UpdatedAtUnix: row.UpdatedAtUnix,
		})
	}
	return total, items, nil
}

// CountAutomationIssues 返回该用户名下 needs_review 运行数与 dead_letter 任务数；签名一致，直接委托。
func (r *ResaleBriefRepository) CountAutomationIssues(ctx context.Context, userID int64) (int64, int64, error) {
	// brief、briefErr 保存简报台账仓储与装配校验失败原因。
	brief, briefErr := r.dailyBrief()
	if briefErr != nil {
		return 0, 0, briefErr
	}
	return brief.CountAutomationIssues(ctx, userID)
}

// GetAIUsageSummary 统计窗口 AI 用量与近 7 日去噪降级批次数；委托台账仓储并按名映射聚合字段。
func (r *ResaleBriefRepository) GetAIUsageSummary(ctx context.Context, userID, windowStartUnix, windowEndUnix, sevenDayStartUnix int64) (resaleapp.BriefAIUsageAggregate, error) {
	// brief、briefErr 保存简报台账仓储与装配校验失败原因。
	brief, briefErr := r.dailyBrief()
	if briefErr != nil {
		return resaleapp.BriefAIUsageAggregate{}, briefErr
	}
	// row、aggErr 保存数据库用量聚合行与查询失败原因。
	row, aggErr := brief.GetAIUsageSummary(ctx, userID, windowStartUnix, windowEndUnix, sevenDayStartUnix)
	if aggErr != nil {
		return resaleapp.BriefAIUsageAggregate{}, aggErr
	}
	return resaleapp.BriefAIUsageAggregate{
		ResaleCalls:            row.ResaleCalls,
		ResaleFailedCalls:      row.ResaleFailedCalls,
		ResaleTotalTokens:      row.ResaleTotalTokens,
		AccountCalls:           row.AccountCalls,
		AccountFailedCalls:     row.AccountFailedCalls,
		AccountTotalTokens:     row.AccountTotalTokens,
		DenoiseDegradedBatches: row.DenoiseDegradedBatches,
	}, nil
}

// CountTaggedConversations 统计窗口内有非空 intent 的去重会话数；签名一致，直接委托。
func (r *ResaleBriefRepository) CountTaggedConversations(ctx context.Context, userID, startUnix, endUnix int64) (int64, error) {
	// brief、briefErr 保存简报台账仓储与装配校验失败原因。
	brief, briefErr := r.dailyBrief()
	if briefErr != nil {
		return 0, briefErr
	}
	return brief.CountTaggedConversations(ctx, userID, startUnix, endUnix)
}

// GetAccountHealthBase 返回账号总数、启用数、禁用数与升序启用账号标识列表；保证列表非 nil 且不含凭证。
func (r *ResaleBriefRepository) GetAccountHealthBase(ctx context.Context, userID int64) (int64, int64, int64, []string, error) {
	// brief、briefErr 保存简报台账仓储与装配校验失败原因。
	brief, briefErr := r.dailyBrief()
	if briefErr != nil {
		return 0, 0, 0, nil, briefErr
	}
	// total、enabled、disabled、ids、healthErr 保存账号健康基础计数、启用账号标识列表与查询失败原因。
	total, enabled, disabled, ids, healthErr := brief.GetAccountHealthBase(ctx, userID)
	if healthErr != nil {
		return 0, 0, 0, nil, healthErr
	}
	if ids == nil {
		ids = make([]string, 0)
	}
	return total, enabled, disabled, ids, nil
}

// resaleBriefRunFromRow 把台账运行行按字段名映射为应用层运行记录；两侧字段顺序不同，必须逐字段按名赋值。
func resaleBriefRunFromRow(row db.ResaleDailyBriefRun) resaleapp.DailyBriefRun {
	return resaleapp.DailyBriefRun{
		ID:                row.ID,
		UserID:            row.UserID,
		RunKey:            row.RunKey,
		RunDate:           row.RunDate,
		TriggerSource:     row.TriggerSource,
		Status:            row.Status,
		WindowStartUnix:   row.WindowStartUnix,
		WindowEndUnix:     row.WindowEndUnix,
		SevenDayStartUnix: row.SevenDayStartUnix,
		SevenDayEndUnix:   row.SevenDayEndUnix,
		TextSource:        row.TextSource,
		Title:             row.Title,
		Body:              row.Body,
		MetricsJSON:       row.MetricsJSON,
		AINote:            row.AINote,
		ChannelCount:      row.ChannelCount,
		Notified:          row.Notified,
		ErrorKind:         row.ErrorKind,
		AttemptCount:      row.AttemptCount,
		StartedAtUnix:     row.StartedAtUnix,
		FinishedAtUnix:    row.FinishedAtUnix,
		CreatedAtUnix:     row.CreatedAtUnix,
		UpdatedAtUnix:     row.UpdatedAtUnix,
	}
}

// resaleBriefRunToRow 把应用层手动运行参数按字段名映射为台账插入行；主键与时间戳由 DB 层落库时回填。
func resaleBriefRunToRow(run resaleapp.DailyBriefRun) db.ResaleDailyBriefRun {
	return db.ResaleDailyBriefRun{
		ID:                run.ID,
		UserID:            run.UserID,
		RunKey:            run.RunKey,
		RunDate:           run.RunDate,
		TriggerSource:     run.TriggerSource,
		Status:            run.Status,
		WindowStartUnix:   run.WindowStartUnix,
		WindowEndUnix:     run.WindowEndUnix,
		SevenDayStartUnix: run.SevenDayStartUnix,
		SevenDayEndUnix:   run.SevenDayEndUnix,
		TextSource:        run.TextSource,
		Title:             run.Title,
		Body:              run.Body,
		MetricsJSON:       run.MetricsJSON,
		AINote:            run.AINote,
		ChannelCount:      run.ChannelCount,
		Notified:          run.Notified,
		ErrorKind:         run.ErrorKind,
		AttemptCount:      run.AttemptCount,
		StartedAtUnix:     run.StartedAtUnix,
		FinishedAtUnix:    run.FinishedAtUnix,
		CreatedAtUnix:     run.CreatedAtUnix,
		UpdatedAtUnix:     run.UpdatedAtUnix,
	}
}

// 编译期确认适配器满足应用层每日简报持久化端口。
var _ resaleapp.DailyBriefStore = (*ResaleBriefRepository)(nil)
