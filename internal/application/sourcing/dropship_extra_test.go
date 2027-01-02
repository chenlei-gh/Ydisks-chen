package sourcing

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// extraDropshipRepo 为直发仓储的五个依赖方法提供错误注入，并记录同步任务与状态过滤参数。
type extraDropshipRepo struct {
	// DropshipRepository 保存成功路径委托的内层内存仓储。
	DropshipRepository
	// listPendingErr 非空时模拟本地待发货订单查询失败。
	listPendingErr error
	// createTaskErr 非空时模拟任务幂等写入失败。
	createTaskErr error
	// createResults 按调用顺序指定幂等创建是否真正新增，用于混合统计。
	createResults []bool
	// createdTasks 保存脚本化创建收到的任务快照，不写入外部系统。
	createdTasks []DropshipTask
	// listTasksErr 非空时模拟任务与订单联查失败。
	listTasksErr error
	// getTaskErr 非空时模拟单任务详情查询失败。
	getTaskErr error
	// updateTaskErr 非空时模拟状态原子更新失败。
	updateTaskErr error
	// lastListStatus 保存服务传给仓储的归一化状态过滤值。
	lastListStatus string
}

// ListPendingShipOrdersForUser 在注入错误时拦截候选查询，否则返回内层仓储的本地订单快照。
func (r *extraDropshipRepo) ListPendingShipOrdersForUser(ctx context.Context, userID int64, limit int) ([]DropshipTask, error) {
	if r.listPendingErr != nil {
		return nil, r.listPendingErr
	}
	return r.DropshipRepository.ListPendingShipOrdersForUser(ctx, userID, limit)
}

// CreateTaskIdempotent 支持按脚本返回新增或重复结果，并捕获服务写入的任务字段。
func (r *extraDropshipRepo) CreateTaskIdempotent(ctx context.Context, task DropshipTask) (DropshipTask, bool, error) {
	if r.createTaskErr != nil {
		return DropshipTask{}, false, r.createTaskErr
	}
	if len(r.createResults) > 0 {
		// resultIndex 使用已捕获调用数定位当前脚本结果。
		resultIndex := len(r.createdTasks)
		r.createdTasks = append(r.createdTasks, task)
		// created 表示本次幂等写入是否新增任务。
		created := r.createResults[resultIndex]
		return task, created, nil
	}
	return r.DropshipRepository.CreateTaskIdempotent(ctx, task)
}

// ListTasksWithOrder 记录状态过滤值，在注入错误时失败，否则执行内层联查。
func (r *extraDropshipRepo) ListTasksWithOrder(ctx context.Context, userID int64, status string, limit int) ([]DropshipTaskWithOrder, error) {
	r.lastListStatus = status
	if r.listTasksErr != nil {
		return nil, r.listTasksErr
	}
	return r.DropshipRepository.ListTasksWithOrder(ctx, userID, status, limit)
}

// GetTaskWithOrder 在注入错误时拦截详情查询，否则按用户和任务主键读取内层记录。
func (r *extraDropshipRepo) GetTaskWithOrder(ctx context.Context, userID, taskID int64) (DropshipTaskWithOrder, error) {
	if r.getTaskErr != nil {
		return DropshipTaskWithOrder{}, r.getTaskErr
	}
	return r.DropshipRepository.GetTaskWithOrder(ctx, userID, taskID)
}

// UpdateTaskStatus 在注入错误时拦截原子状态更新，否则委托内层仓储检查预期旧状态并写入。
func (r *extraDropshipRepo) UpdateTaskStatus(ctx context.Context, userID, taskID int64, expectedStatus, newStatus, upstreamOrderID, reviewReason string, updatedAtUnix int64) (DropshipTaskWithOrder, error) {
	if r.updateTaskErr != nil {
		return DropshipTaskWithOrder{}, r.updateTaskErr
	}
	return r.DropshipRepository.UpdateTaskStatus(ctx, userID, taskID, expectedStatus, newStatus, upstreamOrderID, reviewReason, updatedAtUnix)
}

// extraTaskRow 返回一条包含虚构收件信息的任务联查记录，状态由具体状态机用例指定。
func extraTaskRow(status string) DropshipTaskWithOrder {
	return DropshipTaskWithOrder{
		Task: DropshipTask{
			ID:                   1,
			UserID:               1,
			OrderID:              "order-1",
			OfferID:              1,
			ListingID:            1,
			CookieID:             "acc-1",
			ItemID:               "item-1",
			SKULabel:             "白色",
			SalePriceCents:       5000,
			CostCents:            1000,
			ShippingCents:        200,
			EstimatedProfitCents: 3800,
			UpstreamOrderID:      "UP-OLD",
			Status:               status,
			CreatedAtUnix:        1600000000,
			UpdatedAtUnix:        1600000000,
		},
		OrderStatus:   "pending_ship",
		ReceiverName:  "张伟",
		ReceiverPhone: "13900000000",
		ReceiverAddr:  "西湖区某路88号",
		ReceiverCity:  "杭州市",
		TrackingNo:    "TRACK-1",
		Carrier:       "测试快递",
	}
}

// TestDropshipSyncPendingOrdersExtra 覆盖默认时钟、同步前置校验、两类仓储错误和混合幂等统计。
func TestDropshipSyncPendingOrdersExtra(t *testing.T) {
	// defaultSvc 使用 nil 时钟构造，用于执行生产默认 time.Now 分支。
	defaultSvc := NewDropshipService(newFakeDropshipRepo(), nil, nil)
	if defaultSvc.now == nil || defaultSvc.now() <= 0 {
		t.Fatalf("默认时钟应返回有效 Unix 秒")
	}
	// ctx 为同步用例提供根上下文。
	ctx := context.Background()
	// nilSvc 是故意缺失实例的接收者，用于验证未初始化保护。
	var nilSvc *DropshipService
	// err 保存当前同步调用的校验或仓储错误。
	_, err := nilSvc.SyncPendingOrders(ctx, 1, 10)
	extraRequireError(t, err, ErrValidation)
	// fixedNow 为本批任务创建和更新时间提供固定 Unix 秒。
	fixedNow := func() int64 { return 1700001000 }
	// svc 先以 nil 仓储构造，验证必需依赖缺失分支。
	svc := NewDropshipService(nil, nil, fixedNow)
	_, err = svc.SyncPendingOrders(ctx, 1, 10)
	extraRequireError(t, err, ErrValidation)
	svc = NewDropshipService(newFakeDropshipRepo(), nil, fixedNow)
	_, err = svc.SyncPendingOrders(ctx, 0, 10)
	extraRequireError(t, err, ErrValidation)

	// emptyResult 验证没有候选订单时循环跳过并返回零值统计。
	emptyResult, err := svc.SyncPendingOrders(ctx, 1, 10)
	if err != nil || emptyResult != (DropshipSyncResult{}) {
		t.Fatalf("空候选同步应返回零统计: result=%+v err=%v", emptyResult, err)
	}

	// listSentinel 标识待发货订单查询失败。
	listSentinel := errors.New("list pending orders failure")
	// listRepo 只注入候选订单查询错误。
	listRepo := &extraDropshipRepo{DropshipRepository: newFakeDropshipRepo(), listPendingErr: listSentinel}
	svc = NewDropshipService(listRepo, nil, fixedNow)
	_, err = svc.SyncPendingOrders(ctx, 1, 10)
	extraRequireError(t, err, listSentinel)

	// createBase 保存一条待同步候选，用于验证创建失败时的扫描计数。
	createBase := newFakeDropshipRepo()
	createBase.candidates = []DropshipTask{{UserID: 1, OrderID: "order-create-error"}}
	// createSentinel 标识幂等创建任务失败。
	createSentinel := errors.New("create dropship task failure")
	// createRepo 在首个任务创建阶段注入错误。
	createRepo := &extraDropshipRepo{DropshipRepository: createBase, createTaskErr: createSentinel}
	svc = NewDropshipService(createRepo, nil, fixedNow)
	// failedResult 应保留已扫描一项但尚未新增或跳过的部分统计。
	failedResult, err := svc.SyncPendingOrders(ctx, 1, 10)
	extraRequireError(t, err, createSentinel)
	if failedResult.ScannedCount != 1 || failedResult.CreatedCount != 0 || failedResult.SkippedCount != 0 {
		t.Fatalf("创建失败时的部分统计异常: %+v", failedResult)
	}

	// mixedBase 保存三项候选，脚本依次返回新增、重复、新增。
	mixedBase := newFakeDropshipRepo()
	mixedBase.candidates = []DropshipTask{
		{UserID: 1, OrderID: "order-1"},
		{UserID: 1, OrderID: "order-2"},
		{UserID: 1, OrderID: "order-3"},
	}
	// mixedRepo 捕获每项任务并返回预设幂等结果。
	mixedRepo := &extraDropshipRepo{DropshipRepository: mixedBase, createResults: []bool{true, false, true}}
	svc = NewDropshipService(mixedRepo, nil, fixedNow)
	// mixedResult 汇总新增两项、重复跳过一项的同步结果。
	mixedResult, err := svc.SyncPendingOrders(ctx, 1, 10)
	if err != nil || mixedResult.ScannedCount != 3 || mixedResult.CreatedCount != 2 || mixedResult.SkippedCount != 1 {
		t.Fatalf("混合幂等统计异常: result=%+v err=%v", mixedResult, err)
	}
	if len(mixedRepo.createdTasks) != 3 {
		t.Fatalf("应调用三次幂等创建，实际 %d", len(mixedRepo.createdTasks))
	}
	// task 是本轮同步交给仓储的单个候选任务快照。
	for _, task := range mixedRepo.createdTasks {
		if task.Status != TaskStatusPendingPurchase || task.CreatedAtUnix != 1700001000 || task.UpdatedAtUnix != 1700001000 {
			t.Errorf("同步任务状态或时间未初始化: %+v", task)
		}
	}
}

// TestDropshipListTasksMaskedExtra 覆盖状态过滤、联查错误、空列表以及三种收件区域脱敏。
func TestDropshipListTasksMaskedExtra(t *testing.T) {
	// base 保存三条不同脱敏场景的本人任务。
	base := newFakeDropshipRepo()
	// cityRow 使用城市、多字中文姓名和正常虚构手机号。
	cityRow := extraTaskRow(TaskStatusNeedsReview)
	base.tasks[1] = cityRow
	// addressOnlyRow 不提供城市但保留详细地址，姓名和电话也走其他脱敏分支。
	addressOnlyRow := extraTaskRow(TaskStatusUpstreamShipped)
	addressOnlyRow.Task.ID = 2
	addressOnlyRow.Task.OrderID = "order-2"
	addressOnlyRow.ReceiverName = "Alice"
	addressOnlyRow.ReceiverPhone = "1234"
	addressOnlyRow.ReceiverCity = ""
	base.tasks[2] = addressOnlyRow
	// emptyReceiverRow 的收件字段均为空，验证列表仍返回稳定空字符串。
	emptyReceiverRow := extraTaskRow(TaskStatusShippedOnXianyu)
	emptyReceiverRow.Task.ID = 3
	emptyReceiverRow.Task.OrderID = "order-3"
	emptyReceiverRow.ReceiverName = " "
	emptyReceiverRow.ReceiverPhone = ""
	emptyReceiverRow.ReceiverCity = " "
	emptyReceiverRow.ReceiverAddr = " "
	base.tasks[3] = emptyReceiverRow
	// repo 记录每次传给内层仓储的状态过滤值。
	repo := &extraDropshipRepo{DropshipRepository: base}
	// svc 是连接脚本化仓储的脱敏列表服务。
	svc := NewDropshipService(repo, nil, nil)
	// ctx 为列表查询提供根上下文。
	ctx := context.Background()
	// err 保存当前参数或仓储错误。
	_, err := svc.ListTasksMasked(ctx, 0, "", 10)
	extraRequireError(t, err, ErrValidation)
	_, err = svc.ListTasksMasked(ctx, 1, "unknown", 10)
	extraRequireError(t, err, ErrValidation)

	// validStatuses 覆盖列表允许但需要单独验证的三种状态。
	validStatuses := []string{TaskStatusNeedsReview, TaskStatusUpstreamShipped, TaskStatusShippedOnXianyu}
	// status 是当前待归一化并查询的合法任务状态。
	for _, status := range validStatuses {
		// views 保存当前状态过滤后的脱敏列表；listErr 保存联查错误。
		views, listErr := svc.ListTasksMasked(ctx, 1, " "+strings.ToUpper(status)+" ", 10)
		if listErr != nil || len(views) != 1 || repo.lastListStatus != status {
			t.Errorf("合法状态 %s 过滤异常: views=%+v storedStatus=%q err=%v", status, views, repo.lastListStatus, listErr)
		}
	}

	// allViews 保存不按状态过滤的三条脱敏结果。
	allViews, err := svc.ListTasksMasked(ctx, 1, "", 10)
	if err != nil || len(allViews) != 3 {
		t.Fatalf("脱敏列表查询失败: views=%+v err=%v", allViews, err)
	}
	// viewsByID 以任务主键索引结果，避免依赖 map 遍历顺序。
	viewsByID := make(map[int64]MaskedDropshipTaskView, len(allViews))
	// view 是当前待加入索引的脱敏任务视图。
	for _, view := range allViews {
		viewsByID[view.Task.ID] = view
	}
	if viewsByID[1].ReceiverNameMasked != "张**" || viewsByID[1].ReceiverPhoneMasked != "****0000" || viewsByID[1].ReceiverRegion != "杭州市" {
		t.Errorf("城市完整的收件信息脱敏异常: %+v", viewsByID[1])
	}
	if viewsByID[2].ReceiverNameMasked != "A**" || viewsByID[2].ReceiverPhoneMasked != "****" || viewsByID[2].ReceiverRegion != "仅详情可见" {
		t.Errorf("仅详细地址场景的脱敏异常: %+v", viewsByID[2])
	}
	if viewsByID[3].ReceiverNameMasked != "" || viewsByID[3].ReceiverPhoneMasked != "" || viewsByID[3].ReceiverRegion != "" {
		t.Errorf("空收件信息应保持空脱敏结果: %+v", viewsByID[3])
	}
	// emptyViews 验证没有匹配记录时返回非 nil 空切片。
	emptyViews, err := svc.ListTasksMasked(ctx, 3, "", 10)
	if err != nil || emptyViews == nil || len(emptyViews) != 0 {
		t.Fatalf("空任务列表应返回非 nil 空切片: views=%#v err=%v", emptyViews, err)
	}

	// listSentinel 标识任务与订单联查失败。
	listSentinel := errors.New("list masked tasks failure")
	repo.listTasksErr = listSentinel
	_, err = svc.ListTasksMasked(ctx, 1, "", 10)
	extraRequireError(t, err, listSentinel)
}

// TestDropshipGetTaskDetailExtra 验证详情参数、仓储错误、可选审计以及完整字段映射。
func TestDropshipGetTaskDetailExtra(t *testing.T) {
	// base 保存一条本人任务详情。
	base := newFakeDropshipRepo()
	base.tasks[1] = extraTaskRow(TaskStatusPendingPurchase)
	// svc 不配置审计器，用于覆盖 auditor 为 nil 的合法详情路径。
	svc := NewDropshipService(base, nil, nil)
	// ctx 为详情查询提供根上下文。
	ctx := context.Background()
	// err 保存当前详情查询错误。
	_, err := svc.GetTaskDetail(ctx, 0, 1)
	extraRequireError(t, err, ErrValidation)
	_, err = svc.GetTaskDetail(ctx, 1, 0)
	extraRequireError(t, err, ErrValidation)
	// detail 保存未配置审计器时仍正常返回的完整详情。
	detail, err := svc.GetTaskDetail(ctx, 1, 1)
	if err != nil || detail.Task.ID != 1 || detail.ReceiverName != "张伟" || detail.ReceiverPhone != "13900000000" || detail.ReceiverAddr != "西湖区某路88号" || detail.TrackingNo != "TRACK-1" {
		t.Fatalf("无审计器详情返回异常: detail=%+v err=%v", detail, err)
	}

	// auditor 记录成功详情的非敏感审计事件。
	auditor := &fakeAuditor{}
	svc = NewDropshipService(base, auditor, nil)
	detail, err = svc.GetTaskDetail(ctx, 1, 1)
	if err != nil || len(auditor.events) != 1 || auditor.events[0] != "order-1" {
		t.Fatalf("详情审计应记录一次订单标识: events=%v err=%v", auditor.events, err)
	}

	// getSentinel 标识详情仓储查询失败。
	getSentinel := errors.New("get task detail failure")
	// failingRepo 只注入单任务查询错误。
	failingRepo := &extraDropshipRepo{DropshipRepository: base, getTaskErr: getSentinel}
	svc = NewDropshipService(failingRepo, auditor, nil)
	_, err = svc.GetTaskDetail(ctx, 1, 1)
	extraRequireError(t, err, getSentinel)
	if len(auditor.events) != 1 {
		t.Fatalf("查询失败不应追加详情审计: %v", auditor.events)
	}
}

// TestRegisterUpstreamOrderExtra 覆盖上游单号登记的状态门禁、错误透传、字段清洗与脱敏结果。
func TestRegisterUpstreamOrderExtra(t *testing.T) {
	// base 保存可登记和已取消的两条任务。
	base := newFakeDropshipRepo()
	base.tasks[1] = extraTaskRow(TaskStatusPendingPurchase)
	// cancelledRow 是终态任务，不允许再登记上游采购单号。
	cancelledRow := extraTaskRow(TaskStatusCancelled)
	cancelledRow.Task.ID = 2
	cancelledRow.Task.OrderID = "order-cancelled"
	base.tasks[2] = cancelledRow
	// fixedNow 为上游登记后的更新时间提供固定值。
	fixedNow := func() int64 { return 1700001100 }
	// svc 是连接内存状态仓储的登记服务。
	svc := NewDropshipService(base, nil, fixedNow)
	// ctx 为登记调用提供根上下文。
	ctx := context.Background()
	// err 保存当前登记校验或仓储错误。
	_, err := svc.RegisterUpstreamOrder(ctx, 0, 1, "UP-NEW", "")
	extraRequireError(t, err, ErrValidation)
	_, err = svc.RegisterUpstreamOrder(ctx, 1, 0, "UP-NEW", "")
	extraRequireError(t, err, ErrValidation)
	_, err = svc.RegisterUpstreamOrder(ctx, 1, 1, "  ", "")
	extraRequireError(t, err, ErrValidation)
	_, err = svc.RegisterUpstreamOrder(ctx, 1, 2, "UP-NEW", "")
	extraRequireError(t, err, ErrConflict)

	// getSentinel 标识登记前查询当前状态失败。
	getSentinel := errors.New("register get task failure")
	// getRepo 只注入登记前详情查询错误。
	getRepo := &extraDropshipRepo{DropshipRepository: base, getTaskErr: getSentinel}
	svc = NewDropshipService(getRepo, nil, fixedNow)
	_, err = svc.RegisterUpstreamOrder(ctx, 1, 1, "UP-NEW", "")
	extraRequireError(t, err, getSentinel)

	// updateSentinel 标识状态机校验通过后的原子更新失败。
	updateSentinel := errors.New("register update task failure")
	// updateRepo 允许读取任务，但拦截上游单号状态更新。
	updateRepo := &extraDropshipRepo{DropshipRepository: base, updateTaskErr: updateSentinel}
	svc = NewDropshipService(updateRepo, nil, fixedNow)
	_, err = svc.RegisterUpstreamOrder(ctx, 1, 1, "UP-NEW", "")
	extraRequireError(t, err, updateSentinel)

	svc = NewDropshipService(base, nil, fixedNow)
	// registered 保存登记成功后的脱敏任务视图。
	registered, err := svc.RegisterUpstreamOrder(ctx, 1, 1, " UP-NEW ", " 已人工下单 ")
	if err != nil {
		t.Fatalf("登记上游单号失败: %v", err)
	}
	if registered.Task.Status != TaskStatusUpstreamOrdered || registered.Task.UpstreamOrderID != "UP-NEW" || registered.Task.ReviewReason != "已人工下单" || registered.Task.UpdatedAtUnix != 1700001100 {
		t.Fatalf("登记后的状态、单号、备注或时间异常: %+v", registered.Task)
	}
	if registered.ReceiverNameMasked != "张**" || registered.ReceiverPhoneMasked != "****0000" || registered.ReceiverRegion != "杭州市" || registered.TrackingNo != "TRACK-1" || registered.Carrier != "测试快递" {
		t.Fatalf("登记成功结果未正确脱敏或映射物流字段: %+v", registered)
	}
}

// TestReviewTaskExtra 覆盖人工核查目标限制、原因必填、状态门禁、更新失败和取消成功路径。
func TestReviewTaskExtra(t *testing.T) {
	// base 保存待采购和已取消任务，用于成功与非法迁移场景。
	base := newFakeDropshipRepo()
	base.tasks[1] = extraTaskRow(TaskStatusPendingPurchase)
	// cancelledRow 是禁止恢复核查的终态任务。
	cancelledRow := extraTaskRow(TaskStatusCancelled)
	cancelledRow.Task.ID = 2
	cancelledRow.Task.OrderID = "order-cancelled"
	base.tasks[2] = cancelledRow
	// fixedNow 为人工状态更新时间提供固定值。
	fixedNow := func() int64 { return 1700001200 }
	// svc 是连接内存状态仓储的人工核查服务。
	svc := NewDropshipService(base, nil, fixedNow)
	// ctx 为核查调用提供根上下文。
	ctx := context.Background()
	// err 保存当前核查校验或仓储错误。
	_, err := svc.ReviewTask(ctx, 0, 1, TaskStatusCancelled, "原因")
	extraRequireError(t, err, ErrValidation)
	_, err = svc.ReviewTask(ctx, 1, 0, TaskStatusCancelled, "原因")
	extraRequireError(t, err, ErrValidation)
	_, err = svc.ReviewTask(ctx, 1, 1, TaskStatusUpstreamShipped, "原因")
	extraRequireError(t, err, ErrValidation)
	_, err = svc.ReviewTask(ctx, 1, 1, TaskStatusCancelled, "  ")
	extraRequireError(t, err, ErrValidation)
	_, err = svc.ReviewTask(ctx, 1, 2, TaskStatusNeedsReview, "尝试恢复终态")
	extraRequireError(t, err, ErrConflict)

	// getSentinel 标识核查前查询当前状态失败。
	getSentinel := errors.New("review get task failure")
	// getRepo 只注入核查前详情查询错误。
	getRepo := &extraDropshipRepo{DropshipRepository: base, getTaskErr: getSentinel}
	svc = NewDropshipService(getRepo, nil, fixedNow)
	_, err = svc.ReviewTask(ctx, 1, 1, TaskStatusCancelled, "原因")
	extraRequireError(t, err, getSentinel)

	// updateSentinel 标识状态迁移合法但仓储原子更新失败。
	updateSentinel := errors.New("review update task failure")
	// updateRepo 允许读取待采购任务，但拦截核查状态写入。
	updateRepo := &extraDropshipRepo{DropshipRepository: base, updateTaskErr: updateSentinel}
	svc = NewDropshipService(updateRepo, nil, fixedNow)
	_, err = svc.ReviewTask(ctx, 1, 1, TaskStatusCancelled, "原因")
	extraRequireError(t, err, updateSentinel)

	svc = NewDropshipService(base, nil, fixedNow)
	// reviewed 保存目标状态大小写和空白归一化后的取消结果。
	reviewed, err := svc.ReviewTask(ctx, 1, 1, " CANCELLED ", " 人工取消 ")
	if err != nil {
		t.Fatalf("人工取消任务失败: %v", err)
	}
	if reviewed.Task.Status != TaskStatusCancelled || reviewed.Task.ReviewReason != "人工取消" || reviewed.Task.UpstreamOrderID != "UP-OLD" || reviewed.Task.UpdatedAtUnix != 1700001200 {
		t.Fatalf("取消后的状态、原因、上游单号或时间异常: %+v", reviewed.Task)
	}
	if reviewed.ReceiverNameMasked != "张**" || reviewed.ReceiverPhoneMasked != "****0000" || reviewed.ReceiverRegion != "杭州市" {
		t.Fatalf("核查成功结果未正确脱敏: %+v", reviewed)
	}
}

// TestDropshipStatusHelpersExtra 覆盖完整状态迁移表、未知状态和六个合法状态枚举。
func TestDropshipStatusHelpersExtra(t *testing.T) {
	// transitionTests 逐项保存允许、拒绝及首尾空白归一化的状态对。
	transitionTests := []struct {
		// name 标识当前状态迁移场景。
		name string
		// from 是迁移前任务状态。
		from string
		// to 是请求迁移到的目标状态。
		to string
		// want 是状态机是否允许迁移的预期结果。
		want bool
	}{
		{name: "待采购到已下单", from: TaskStatusPendingPurchase, to: TaskStatusUpstreamOrdered, want: true},
		{name: "待采购到待核查", from: TaskStatusPendingPurchase, to: TaskStatusNeedsReview, want: true},
		{name: "待采购到已取消", from: TaskStatusPendingPurchase, to: TaskStatusCancelled, want: true},
		{name: "已下单到上游发货", from: TaskStatusUpstreamOrdered, to: TaskStatusUpstreamShipped, want: true},
		{name: "已下单到待核查", from: TaskStatusUpstreamOrdered, to: TaskStatusNeedsReview, want: true},
		{name: "已下单到已取消", from: TaskStatusUpstreamOrdered, to: TaskStatusCancelled, want: true},
		{name: "上游发货到闲鱼发货", from: TaskStatusUpstreamShipped, to: TaskStatusShippedOnXianyu, want: true},
		{name: "上游发货到待核查", from: TaskStatusUpstreamShipped, to: TaskStatusNeedsReview, want: true},
		{name: "待核查恢复待采购", from: TaskStatusNeedsReview, to: TaskStatusPendingPurchase, want: true},
		{name: "待核查到已取消", from: TaskStatusNeedsReview, to: TaskStatusCancelled, want: true},
		{name: "状态对去空白", from: " pending_purchase ", to: " upstream_ordered ", want: true},
		{name: "取消终态不可逆", from: TaskStatusCancelled, to: TaskStatusUpstreamOrdered, want: false},
		{name: "闲鱼发货终态不可逆", from: TaskStatusShippedOnXianyu, to: TaskStatusNeedsReview, want: false},
		{name: "未知源状态", from: "unknown", to: TaskStatusPendingPurchase, want: false},
		{name: "未知目标状态", from: TaskStatusPendingPurchase, to: "unknown", want: false},
		{name: "禁止跳级", from: TaskStatusPendingPurchase, to: TaskStatusUpstreamShipped, want: false},
		{name: "状态大小写不归一化", from: " PENDING_PURCHASE ", to: TaskStatusUpstreamOrdered, want: false},
	}
	// testCase 保存当前待判断的源状态和目标状态。
	for _, testCase := range transitionTests {
		// got 保存状态机判定结果。
		got := CanTransitionDropshipStatus(testCase.from, testCase.to)
		if got != testCase.want {
			t.Errorf("%s: CanTransitionDropshipStatus(%q, %q)=%v，期望 %v", testCase.name, testCase.from, testCase.to, got, testCase.want)
		}
	}

	// validStatuses 列出状态枚举的全部六个合法值。
	validStatuses := []string{
		TaskStatusPendingPurchase,
		TaskStatusUpstreamOrdered,
		TaskStatusUpstreamShipped,
		TaskStatusShippedOnXianyu,
		TaskStatusNeedsReview,
		TaskStatusCancelled,
	}
	// status 是当前必须被识别为合法的状态枚举。
	for _, status := range validStatuses {
		if !isValidDropshipStatus(status) {
			t.Errorf("合法状态未通过校验: %q", status)
		}
	}
	// invalidStatuses 保存空值、未知值以及不应自动清洗的状态文本。
	invalidStatuses := []string{"", "unknown", " PENDING_PURCHASE ", TaskStatusPendingPurchase + " "}
	// status 是当前必须被拒绝的非法状态文本。
	for _, status := range invalidStatuses {
		if isValidDropshipStatus(status) {
			t.Errorf("非法状态不应通过校验: %q", status)
		}
	}
}

// TestReceiverMaskHelpersExtra 覆盖姓名、电话和区域脱敏的全部确定性输入分支。
func TestReceiverMaskHelpersExtra(t *testing.T) {
	// nameTests 保存空姓名、多字中文姓名和英文姓名的脱敏预期。
	nameTests := []struct {
		// input 是可能带首尾空白的收件人姓名。
		input string
		// want 是仅保留首个 Unicode 字符后的脱敏文本。
		want string
	}{
		{input: "", want: ""},
		{input: "  ", want: ""},
		{input: " 张伟 ", want: "张**"},
		{input: "Alice", want: "A**"},
	}
	// testCase 保存当前姓名输入与脱敏预期。
	for _, testCase := range nameTests {
		// got 保存当前姓名仅保留首字符后的脱敏结果。
		if got := MaskReceiverName(testCase.input); got != testCase.want {
			t.Errorf("MaskReceiverName(%q)=%q，期望 %q", testCase.input, got, testCase.want)
		}
	}

	// phoneTests 保存空电话、短号码和正常虚构手机号的脱敏预期。
	phoneTests := []struct {
		// input 是可能带首尾空白的收件人电话。
		input string
		// want 是仅保留后四位或全部遮蔽后的脱敏文本。
		want string
	}{
		{input: "", want: ""},
		{input: " ", want: ""},
		{input: "12", want: "****"},
		{input: "1234", want: "****"},
		{input: " 13900000000 ", want: "****0000"},
	}
	// testCase 保存当前电话输入与脱敏预期。
	for _, testCase := range phoneTests {
		// got 保存当前电话仅保留后四位或全部遮蔽后的结果。
		if got := MaskReceiverPhone(testCase.input); got != testCase.want {
			t.Errorf("MaskReceiverPhone(%q)=%q，期望 %q", testCase.input, got, testCase.want)
		}
	}

	// regionTests 保存城市优先、仅详细地址和完全为空三种区域输出。
	regionTests := []struct {
		// city 是可选的粗粒度城市名称。
		city string
		// fullAddr 是不得直接出现在脱敏列表中的详细地址。
		fullAddr string
		// want 是允许暴露的城市或固定提示文本。
		want string
	}{
		{city: " 杭州市 ", fullAddr: "详细门牌", want: "杭州市"},
		{city: " ", fullAddr: "详细门牌", want: "仅详情可见"},
		{city: "", fullAddr: " ", want: ""},
	}
	// testCase 保存当前城市与详细地址组合及脱敏预期。
	for _, testCase := range regionTests {
		// got 保存当前地址组合允许暴露的城市或固定提示。
		if got := MaskReceiverRegion(testCase.city, testCase.fullAddr); got != testCase.want {
			t.Errorf("MaskReceiverRegion(%q, %q)=%q，期望 %q", testCase.city, testCase.fullAddr, got, testCase.want)
		}
	}

	// row 用于直接验证内部脱敏映射保留任务、订单和物流字段。
	row := extraTaskRow(TaskStatusPendingPurchase)
	// masked 保存内部完整联查行转换后的列表专用视图。
	masked := maskTaskRow(row)
	if !reflect.DeepEqual(masked.Task, row.Task) || masked.OrderStatus != row.OrderStatus || masked.TrackingNo != row.TrackingNo || masked.Carrier != row.Carrier {
		t.Fatalf("maskTaskRow 非敏感字段映射异常: %+v", masked)
	}
}
