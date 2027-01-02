package sourcing

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// TaskStatusPendingPurchase 表示已付款待人工去上游采购。
	TaskStatusPendingPurchase = "pending_purchase"
	// TaskStatusUpstreamOrdered 表示已人工登记上游采购单号。
	TaskStatusUpstreamOrdered = "upstream_ordered"
	// TaskStatusUpstreamShipped 表示上游已回填运单号（预留给 Phase 3）。
	TaskStatusUpstreamShipped = "upstream_shipped"
	// TaskStatusShippedOnXianyu 表示闲鱼端已完成发货（预留给 Phase 3）。
	TaskStatusShippedOnXianyu = "shipped_on_xianyu"
	// TaskStatusNeedsReview 表示涨价、缺货、SKU 异常或退款等需人工核查状态。
	TaskStatusNeedsReview = "needs_review"
	// TaskStatusCancelled 表示任务已取消，不再继续采购或发货。
	TaskStatusCancelled = "cancelled"
)

// allowedDropshipTransitions 定义直发任务允许的严格状态迁移表。
// 禁止跳过上游下单或从已发货/已取消终态逆向篡改。
var allowedDropshipTransitions = map[string]map[string]bool{
	TaskStatusPendingPurchase: {
		TaskStatusUpstreamOrdered: true,
		TaskStatusNeedsReview:     true,
		TaskStatusCancelled:       true,
	},
	TaskStatusUpstreamOrdered: {
		TaskStatusUpstreamShipped: true,
		TaskStatusNeedsReview:     true,
		TaskStatusCancelled:       true,
	},
	TaskStatusUpstreamShipped: {
		TaskStatusShippedOnXianyu: true,
		TaskStatusNeedsReview:     true,
	},
	TaskStatusNeedsReview: {
		TaskStatusPendingPurchase: true,
		TaskStatusCancelled:       true,
	},
}

// DropshipTask 保存直发待采购任务本体（不含收件人明文）。
type DropshipTask struct {
	// ID 是任务主键。
	ID int64
	// UserID 是所属用户主键。
	UserID int64
	// OrderID 是关联的闲鱼平台订单号。
	OrderID string
	// OfferID 是关联货源主键。
	OfferID int64
	// ListingID 是直发映射主键。
	ListingID int64
	// CookieID 是闲鱼卖家账号标识。
	CookieID string
	// ItemID 是闲鱼商品标识。
	ItemID string
	// SKULabel 是命中的规格标签快照。
	SKULabel string
	// SalePriceCents 是闲鱼售价快照（分）。
	SalePriceCents int64
	// CostCents 是货源进价快照（分）。
	CostCents int64
	// ShippingCents 是上游运费快照（分）。
	ShippingCents int64
	// EstimatedProfitCents 是预估毛利（分）。
	EstimatedProfitCents int64
	// UpstreamOrderID 是人工登记的上游采购单号。
	UpstreamOrderID string
	// Status 是当前任务状态。
	Status string
	// ReviewReason 是转人工核查或取消原因。
	ReviewReason string
	// CreatedAtUnix 是任务创建时间（Unix 秒）。
	CreatedAtUnix int64
	// UpdatedAtUnix 是任务更新时间（Unix 秒）。
	UpdatedAtUnix int64
}

// DropshipTaskWithOrder 是仓储层联查 orders 后返回的内部完整视图，禁止直接用于列表输出或日志打印。
type DropshipTaskWithOrder struct {
	// Task 是任务本体。
	Task DropshipTask
	// OrderStatus 是订单表当前状态。
	OrderStatus string
	// ReceiverName 是收件人姓名原文。
	ReceiverName string
	// ReceiverPhone 是收件人手机号原文。
	ReceiverPhone string
	// ReceiverAddr 是收件人详细地址原文。
	ReceiverAddr string
	// ReceiverCity 是收件人所在城市。
	ReceiverCity string
	// TrackingNo 是订单快递单号。
	TrackingNo string
	// Carrier 是订单承运商。
	Carrier string
}

// MaskedDropshipTaskView 是列表接口专用的脱敏视图，绝不包含完整收件人姓名、电话和详细地址。
type MaskedDropshipTaskView struct {
	// Task 是任务本体。
	Task DropshipTask
	// OrderStatus 是关联订单状态。
	OrderStatus string
	// ReceiverNameMasked 是脱敏后的收件人姓名（仅保留首字）。
	ReceiverNameMasked string
	// ReceiverPhoneMasked 是脱敏后的手机号（仅保留后四位）。
	ReceiverPhoneMasked string
	// ReceiverRegion 是粗粒度地址信息（仅城市，不返回详细门牌）。
	ReceiverRegion string
	// TrackingNo 是快递单号。
	TrackingNo string
	// Carrier 是快递公司。
	Carrier string
}

// DropshipTaskDetailView 是单条详情接口返回的视图，仅在归属校验通过并写入脱敏审计日志后返回。
type DropshipTaskDetailView struct {
	// Task 是任务本体。
	Task DropshipTask
	// OrderStatus 是关联订单状态。
	OrderStatus string
	// ReceiverName 是收件人姓名。
	ReceiverName string
	// ReceiverPhone 是收件人电话。
	ReceiverPhone string
	// ReceiverAddr 是收件人详细地址。
	ReceiverAddr string
	// ReceiverCity 是收件人城市。
	ReceiverCity string
	// TrackingNo 是快递单号。
	TrackingNo string
	// Carrier 是快递公司。
	Carrier string
}

// DropshipSyncResult 汇总一次本地待采购队列同步的结果（零外部请求）。
type DropshipSyncResult struct {
	// ScannedCount 是本次扫描到的待入队候选订单数。
	ScannedCount int
	// CreatedCount 是本次实际新创建的直发任务数。
	CreatedCount int
	// SkippedCount 是因并发重复或已存在而跳过的订单数。
	SkippedCount int
}

// DropshipRepository 是直发任务服务依赖的最小持久化窄接口。
type DropshipRepository interface {
	// ListPendingShipOrdersForUser 查询该用户下命中启用直发映射且尚未建任务的 pending_ship 订单。
	ListPendingShipOrdersForUser(ctx context.Context, userID int64, limit int) ([]DropshipTask, error)
	// CreateTaskIdempotent 按 order_id 幂等创建任务。
	CreateTaskIdempotent(ctx context.Context, task DropshipTask) (DropshipTask, bool, error)
	// ListTasksWithOrder 按用户查询任务与关联订单只读字段。
	ListTasksWithOrder(ctx context.Context, userID int64, status string, limit int) ([]DropshipTaskWithOrder, error)
	// GetTaskWithOrder 按用户和任务 ID 查询任务详情与关联订单只读字段。
	GetTaskWithOrder(ctx context.Context, userID, taskID int64) (DropshipTaskWithOrder, error)
	// UpdateTaskStatus 按预期旧状态原子更新任务状态、上游单号与原因。
	UpdateTaskStatus(ctx context.Context, userID, taskID int64, expectedStatus, newStatus, upstreamOrderID, reviewReason string, updatedAtUnix int64) (DropshipTaskWithOrder, error)
}

// DetailAccessAuditor 记录用户查看直发任务完整收件信息的安全审计事件（严禁记录收件明文）。
type DetailAccessAuditor interface {
	// RecordDropshipDetailView 记录不含收件人姓名/手机号/详细地址的查看事件。
	RecordDropshipDetailView(ctx context.Context, userID, taskID int64, orderID string)
}

// DropshipService 封装直发待采购队列同步、脱敏列表、审计详情与人工状态流转用例。
// 本服务不包含任何自动下单、自动扣款或外部 HTTP 爬虫能力。
type DropshipService struct {
	// repo 是直发任务持久化窄端口。
	repo DropshipRepository
	// auditor 是可选的详情访问审计记录器。
	auditor DetailAccessAuditor
	// now 返回当前 Unix 秒，便于测试注入固定时钟。
	now func() int64
}

// NewDropshipService 构造直发任务应用服务。
func NewDropshipService(repo DropshipRepository, auditor DetailAccessAuditor, now func() int64) *DropshipService {
	if now == nil {
		now = func() int64 { return time.Now().Unix() }
	}
	return &DropshipService{
		repo:    repo,
		auditor: auditor,
		now:     now,
	}
}

// SyncPendingOrders 从本地 orders 中幂等同步匹配启用直发映射的 pending_ship 订单（零外部请求）。
func (s *DropshipService) SyncPendingOrders(ctx context.Context, userID int64, limit int) (DropshipSyncResult, error) {
	if s == nil || s.repo == nil {
		return DropshipSyncResult{}, fmt.Errorf("%w: 直发服务未初始化", ErrValidation)
	}
	if userID <= 0 {
		return DropshipSyncResult{}, fmt.Errorf("%w: 用户身份无效", ErrValidation)
	}
	// candidates、err 保存本地待入队订单快照。
	candidates, err := s.repo.ListPendingShipOrdersForUser(ctx, userID, limit)
	if err != nil {
		return DropshipSyncResult{}, err
	}
	// nowUnix 为本批入队任务的时间戳。
	nowUnix := s.now()
	// result 汇总扫描、新建和跳过数量。
	result := DropshipSyncResult{ScannedCount: len(candidates)}
	// item 是当前遍历到的任务或列表项。
	for _, item := range candidates {
		item.CreatedAtUnix = nowUnix
		item.UpdatedAtUnix = nowUnix
		item.Status = TaskStatusPendingPurchase
		// _, created、createErr 保存幂等入队结果。
		_, created, createErr := s.repo.CreateTaskIdempotent(ctx, item)
		if createErr != nil {
			return result, createErr
		}
		if created {
			result.CreatedCount++
		} else {
			result.SkippedCount++
		}
	}
	return result, nil
}

// ListTasksMasked 按用户查询脱敏后的直发待采购任务列表。
func (s *DropshipService) ListTasksMasked(ctx context.Context, userID int64, status string, limit int) ([]MaskedDropshipTaskView, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("%w: 用户身份无效", ErrValidation)
	}
	// cleanStatus 保存归一化后的状态过滤值。
	cleanStatus := strings.ToLower(strings.TrimSpace(status))
	if cleanStatus != "" && !isValidDropshipStatus(cleanStatus) {
		return nil, fmt.Errorf("%w: 不支持的任务状态 %q", ErrValidation, status)
	}
	// rows、err 保存联查结果与错误。
	rows, err := s.repo.ListTasksWithOrder(ctx, userID, cleanStatus, limit)
	if err != nil {
		return nil, err
	}
	// out 保存脱敏视图列表，保证非 nil。
	out := make([]MaskedDropshipTaskView, 0, len(rows))
	// row 是当前遍历到的持久化记录行。
	for _, row := range rows {
		out = append(out, MaskedDropshipTaskView{
			Task:                row.Task,
			OrderStatus:         row.OrderStatus,
			ReceiverNameMasked:  MaskReceiverName(row.ReceiverName),
			ReceiverPhoneMasked: MaskReceiverPhone(row.ReceiverPhone),
			ReceiverRegion:      MaskReceiverRegion(row.ReceiverCity, row.ReceiverAddr),
			TrackingNo:          row.TrackingNo,
			Carrier:             row.Carrier,
		})
	}
	return out, nil
}

// GetTaskDetail 校验归属并返回完整收件信息，同时触发不含收件明文的安全审计记录。
func (s *DropshipService) GetTaskDetail(ctx context.Context, userID, taskID int64) (DropshipTaskDetailView, error) {
	if userID <= 0 || taskID <= 0 {
		return DropshipTaskDetailView{}, fmt.Errorf("%w: 参数无效", ErrValidation)
	}
	// row、err 保存归属校验后的详情记录。
	row, err := s.repo.GetTaskWithOrder(ctx, userID, taskID)
	if err != nil {
		return DropshipTaskDetailView{}, err
	}
	if s.auditor != nil {
		s.auditor.RecordDropshipDetailView(ctx, userID, row.Task.ID, row.Task.OrderID)
	}
	return DropshipTaskDetailView(row), nil
}

// RegisterUpstreamOrder 由人工在外部平台完成采购后登记上游采购单号，推进任务到 upstream_ordered。
func (s *DropshipService) RegisterUpstreamOrder(ctx context.Context, userID, taskID int64, upstreamOrderID, note string) (MaskedDropshipTaskView, error) {
	if userID <= 0 || taskID <= 0 {
		return MaskedDropshipTaskView{}, fmt.Errorf("%w: 参数无效", ErrValidation)
	}
	// cleanOrderID 保存去空白后的上游采购单号。
	cleanOrderID := strings.TrimSpace(upstreamOrderID)
	if cleanOrderID == "" {
		return MaskedDropshipTaskView{}, fmt.Errorf("%w: 上游采购单号不能为空", ErrValidation)
	}
	// existing、getErr 保存当前任务状态。
	existing, getErr := s.repo.GetTaskWithOrder(ctx, userID, taskID)
	if getErr != nil {
		return MaskedDropshipTaskView{}, getErr
	}
	if !CanTransitionDropshipStatus(existing.Task.Status, TaskStatusUpstreamOrdered) {
		return MaskedDropshipTaskView{}, fmt.Errorf("%w: 当前状态 %s 不允许登记上游单号", ErrConflict, existing.Task.Status)
	}
	// reason 保存可选备注（非空时覆盖，否则清空之前的核查说明）。
	reason := strings.TrimSpace(note)
	// updated、updErr 保存状态更新结果。
	updated, updErr := s.repo.UpdateTaskStatus(ctx, userID, taskID, existing.Task.Status, TaskStatusUpstreamOrdered, cleanOrderID, reason, s.now())
	if updErr != nil {
		return MaskedDropshipTaskView{}, updErr
	}
	return maskTaskRow(updated), nil
}

// ReviewTask 人工将任务转入 needs_review、cancelled 或从 needs_review 恢复为 pending_purchase。
func (s *DropshipService) ReviewTask(ctx context.Context, userID, taskID int64, targetStatus, reason string) (MaskedDropshipTaskView, error) {
	if userID <= 0 || taskID <= 0 {
		return MaskedDropshipTaskView{}, fmt.Errorf("%w: 参数无效", ErrValidation)
	}
	// cleanTarget 保存归一化后的目标状态。
	cleanTarget := strings.ToLower(strings.TrimSpace(targetStatus))
	if cleanTarget != TaskStatusNeedsReview && cleanTarget != TaskStatusCancelled && cleanTarget != TaskStatusPendingPurchase {
		return MaskedDropshipTaskView{}, fmt.Errorf("%w: 核查接口仅支持 needs_review、cancelled 或 pending_purchase", ErrValidation)
	}
	// cleanReason 保存去空白后的操作原因。
	cleanReason := strings.TrimSpace(reason)
	if cleanReason == "" {
		return MaskedDropshipTaskView{}, fmt.Errorf("%w: 请填写原因说明", ErrValidation)
	}
	// existing、getErr 保存当前任务状态。
	existing, getErr := s.repo.GetTaskWithOrder(ctx, userID, taskID)
	if getErr != nil {
		return MaskedDropshipTaskView{}, getErr
	}
	if !CanTransitionDropshipStatus(existing.Task.Status, cleanTarget) {
		return MaskedDropshipTaskView{}, fmt.Errorf("%w: 不允许从 %s 切换到 %s", ErrConflict, existing.Task.Status, cleanTarget)
	}
	// updated、updErr 保存状态更新结果。
	updated, updErr := s.repo.UpdateTaskStatus(ctx, userID, taskID, existing.Task.Status, cleanTarget, existing.Task.UpstreamOrderID, cleanReason, s.now())
	if updErr != nil {
		return MaskedDropshipTaskView{}, updErr
	}
	return maskTaskRow(updated), nil
}

// CanTransitionDropshipStatus 判断直发任务状态迁移是否合法。
func CanTransitionDropshipStatus(from, to string) bool {
	// targets 保存源状态允许的目标状态集合。
	targets, ok := allowedDropshipTransitions[strings.TrimSpace(from)]
	if !ok {
		return false
	}
	return targets[strings.TrimSpace(to)]
}

// isValidDropshipStatus 判断状态字符串是否属于直发状态枚举。
func isValidDropshipStatus(status string) bool {
	switch status {
	case TaskStatusPendingPurchase, TaskStatusUpstreamOrdered, TaskStatusUpstreamShipped,
		TaskStatusShippedOnXianyu, TaskStatusNeedsReview, TaskStatusCancelled:
		return true
	default:
		return false
	}
}

// MaskReceiverName 对收件人姓名脱敏，仅保留首个 Unicode 字符。
func MaskReceiverName(name string) string {
	// trimmed 保存去空白后的姓名。
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return ""
	}
	// r 为姓名首字符。
	r, _ := utf8.DecodeRuneInString(trimmed)
	return string(r) + "**"
}

// MaskReceiverPhone 对收件人电话脱敏，仅保留后四位数字。
func MaskReceiverPhone(phone string) string {
	// trimmed 保存去空白后的电话号码。
	trimmed := strings.TrimSpace(phone)
	if trimmed == "" {
		return ""
	}
	if len(trimmed) <= 4 {
		return "****"
	}
	return "****" + trimmed[len(trimmed)-4:]
}

// MaskReceiverRegion 返回仅包含城市粒度的收件区域；城市为空但存在详细地址时仅提示「仅详情可见」。
func MaskReceiverRegion(city, fullAddr string) string {
	// cleanCity 保存去空白后的城市名称。
	cleanCity := strings.TrimSpace(city)
	if cleanCity != "" {
		return cleanCity
	}
	if strings.TrimSpace(fullAddr) != "" {
		return "仅详情可见"
	}
	return ""
}

// maskTaskRow 把联查完整行转换为列表专用脱敏视图。
func maskTaskRow(row DropshipTaskWithOrder) MaskedDropshipTaskView {
	return MaskedDropshipTaskView{
		Task:                row.Task,
		OrderStatus:         row.OrderStatus,
		ReceiverNameMasked:  MaskReceiverName(row.ReceiverName),
		ReceiverPhoneMasked: MaskReceiverPhone(row.ReceiverPhone),
		ReceiverRegion:      MaskReceiverRegion(row.ReceiverCity, row.ReceiverAddr),
		TrackingNo:          row.TrackingNo,
		Carrier:             row.Carrier,
	}
}
