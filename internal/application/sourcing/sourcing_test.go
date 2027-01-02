package sourcing

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fakeSourcingRepo 是内存实现的货源仓储，供应用层单元测试使用。
type fakeSourcingRepo struct {
	// nextOfferID 分配自增货源主键。
	nextOfferID int64
	// offers 保存已录入货源。
	offers map[int64]Offer
	// listings 保存已绑定映射。
	listings map[string]DropshipListing
}

// newFakeSourcingRepo 构造空内存货源仓储。
func newFakeSourcingRepo() *fakeSourcingRepo {
	return &fakeSourcingRepo{
		nextOfferID: 1,
		offers:      make(map[int64]Offer),
		listings:    make(map[string]DropshipListing),
	}
}

// CreateOffer 写入货源并检测同用户同平台同上游商品冲突。
func (f *fakeSourcingRepo) CreateOffer(_ context.Context, offer Offer) (Offer, error) {
	// existing 是仓储中已存在的记录或复用的已有映射。
	for _, existing := range f.offers {
		if existing.UserID == offer.UserID && existing.Platform == offer.Platform && existing.SourceItemID == offer.SourceItemID {
			return Offer{}, ErrConflict
		}
	}
	offer.ID = f.nextOfferID
	f.nextOfferID++
	f.offers[offer.ID] = offer
	return offer, nil
}

// GetOffer 按用户隔离读取货源。
func (f *fakeSourcingRepo) GetOffer(_ context.Context, userID, offerID int64) (Offer, error) {
	// item、ok 保存查找到的货源。
	item, ok := f.offers[offerID]
	if !ok || item.UserID != userID {
		return Offer{}, ErrNotFound
	}
	return item, nil
}

// ListOffers 按用户和过滤条件返回货源列表。
func (f *fakeSourcingRepo) ListOffers(_ context.Context, userID int64, platform, status string, _ int) ([]Offer, error) {
	// out 保存匹配条目。
	out := make([]Offer, 0)
	// item 是当前遍历到的任务或列表项。
	for _, item := range f.offers {
		if item.UserID != userID {
			continue
		}
		if platform != "" && item.Platform != platform {
			continue
		}
		if status != "" && item.Status != status {
			continue
		}
		out = append(out, item)
	}
	return out, nil
}

// UpdateOffer 按用户隔离更新货源。
func (f *fakeSourcingRepo) UpdateOffer(_ context.Context, offer Offer) (Offer, error) {
	// item、ok 保存既有货源。
	item, ok := f.offers[offer.ID]
	if !ok || item.UserID != offer.UserID {
		return Offer{}, ErrNotFound
	}
	f.offers[offer.ID] = offer
	return offer, nil
}

// UpsertDropshipListing 幂等更新直发映射并拦截跨用户覆盖。
func (f *fakeSourcingRepo) UpsertDropshipListing(_ context.Context, listing DropshipListing) (DropshipListing, error) {
	// key 为账号与商品组合键。
	key := listing.CookieID + ":" + listing.ItemID
	// existing 是仓储中已存在的记录或复用的已有映射。
	// ok 表示是否查询到了已存在的记录。
	if existing, ok := f.listings[key]; ok {
		if existing.UserID != listing.UserID {
			return DropshipListing{}, ErrConflict
		}
		listing.ID = existing.ID
	} else {
		listing.ID = int64(len(f.listings) + 1)
	}
	f.listings[key] = listing
	return listing, nil
}

// ListDropshipListings 按用户和货源筛选直发映射。
func (f *fakeSourcingRepo) ListDropshipListings(_ context.Context, userID, offerID int64, _ int) ([]DropshipListing, error) {
	// out 保存匹配条目。
	out := make([]DropshipListing, 0)
	// item 是当前遍历到的任务或列表项。
	for _, item := range f.listings {
		if item.UserID != userID {
			continue
		}
		if offerID > 0 && item.OfferID != offerID {
			continue
		}
		out = append(out, item)
	}
	return out, nil
}

// fakeOwnerChecker 固定返回预设的账号归属集合。
type fakeOwnerChecker struct {
	// owned 保存 userID:cookieID 归属关系。
	owned map[string]bool
}

// OwnsAccount 判断目标账号是否归属该用户。
func (c fakeOwnerChecker) OwnsAccount(_ context.Context, userID int64, cookieID string) (bool, error) {
	return c.owned[cookieID] && userID == 1, nil
}

// fakeDropshipRepo 是内存直发任务仓储。
type fakeDropshipRepo struct {
	// candidates 保存待同步订单。
	candidates []DropshipTask
	// tasks 保存已入队任务。
	tasks map[int64]DropshipTaskWithOrder
}

// newFakeDropshipRepo 构造内存直发任务仓储。
func newFakeDropshipRepo() *fakeDropshipRepo {
	return &fakeDropshipRepo{
		tasks: make(map[int64]DropshipTaskWithOrder),
	}
}

// ListPendingShipOrdersForUser 返回待同步候选订单。
func (r *fakeDropshipRepo) ListPendingShipOrdersForUser(_ context.Context, _ int64, _ int) ([]DropshipTask, error) {
	return append([]DropshipTask(nil), r.candidates...), nil
}

// CreateTaskIdempotent 按 order_id 幂等建任务。
func (r *fakeDropshipRepo) CreateTaskIdempotent(_ context.Context, task DropshipTask) (DropshipTask, bool, error) {
	// existing 是仓储中已存在的记录或复用的已有映射。
	for _, existing := range r.tasks {
		if existing.Task.OrderID == task.OrderID {
			return existing.Task, false, nil
		}
	}
	task.ID = int64(len(r.tasks) + 1)
	r.tasks[task.ID] = DropshipTaskWithOrder{
		Task:          task,
		OrderStatus:   "pending_ship",
		ReceiverName:  "张伟",
		ReceiverPhone: "13912345678",
		ReceiverAddr:  "西湖区某路88号",
		ReceiverCity:  "杭州市",
	}
	return task, true, nil
}

// ListTasksWithOrder 返回该用户的所有任务。
func (r *fakeDropshipRepo) ListTasksWithOrder(_ context.Context, userID int64, status string, _ int) ([]DropshipTaskWithOrder, error) {
	// out 保存匹配的任务列表。
	out := make([]DropshipTaskWithOrder, 0)
	// item 是当前遍历到的任务或列表项。
	for _, item := range r.tasks {
		if item.Task.UserID != userID {
			continue
		}
		if status != "" && item.Task.Status != status {
			continue
		}
		out = append(out, item)
	}
	return out, nil
}

// GetTaskWithOrder 按用户隔离获取单个任务。
func (r *fakeDropshipRepo) GetTaskWithOrder(_ context.Context, userID, taskID int64) (DropshipTaskWithOrder, error) {
	// item、ok 保存查找到的任务。
	item, ok := r.tasks[taskID]
	if !ok || item.Task.UserID != userID {
		return DropshipTaskWithOrder{}, ErrNotFound
	}
	return item, nil
}

// UpdateTaskStatus 原子更新任务状态。
func (r *fakeDropshipRepo) UpdateTaskStatus(_ context.Context, userID, taskID int64, expectedStatus, newStatus, upstreamOrderID, reviewReason string, updatedAtUnix int64) (DropshipTaskWithOrder, error) {
	// item、ok 保存查找到的任务。
	item, ok := r.tasks[taskID]
	if !ok || item.Task.UserID != userID {
		return DropshipTaskWithOrder{}, ErrNotFound
	}
	if item.Task.Status != expectedStatus {
		return DropshipTaskWithOrder{}, ErrConflict
	}
	item.Task.Status = newStatus
	item.Task.UpstreamOrderID = upstreamOrderID
	item.Task.ReviewReason = reviewReason
	item.Task.UpdatedAtUnix = updatedAtUnix
	r.tasks[taskID] = item
	return item, nil
}

// fakeAuditor 记录详情查看审计事件，用于断言调用次数且不传明文。
type fakeAuditor struct {
	// events 保存触发的审计记录摘要。
	events []string
}

// RecordDropshipDetailView 追加审计标识事件。
func (a *fakeAuditor) RecordDropshipDetailView(_ context.Context, userID, taskID int64, orderID string) {
	a.events = append(a.events, orderID)
	_ = userID
	_ = taskID
}

// TestSourcingServiceValidationRiskAndBinding 覆盖无图拒绝、非法协议、风险词标记、跨用户隔离和直发绑定。
func TestSourcingServiceValidationRiskAndBinding(t *testing.T) {
	// repo、owners、svc 构建测试用货源服务。
	repo := newFakeSourcingRepo()
	// owners 是用于校验闲鱼账号归属当前用户的窄接口实现。
	owners := fakeOwnerChecker{owned: map[string]bool{"acc-1": true}}
	// svc 是使用注入仓储与归属校验器构造的货源或直发测试服务实例。
	svc := NewSourcingService(repo, owners, func() int64 { return 1700000000 })
	// ctx 为本次用例根上下文。
	ctx := context.Background()

	// _, noImgErr 验证没有本地图片时拒绝录入。
	if _, noImgErr := svc.CreateOffer(ctx, 1, CreateOfferInput{
		Platform:     Platform1688,
		SourceItemID: "123",
		Title:        "普通水杯",
		SourceURL:    "https://detail.1688.com/offer/123.html",
		CostCents:    500,
	}); !errors.Is(noImgErr, ErrValidation) {
		t.Fatalf("无图录入应返回 ErrValidation，实际 %v", noImgErr)
	}

	// _, badURLErr 验证非 http/https 链接被拒绝。
	if _, badURLErr := svc.CreateOffer(ctx, 1, CreateOfferInput{
		Platform:     Platform1688,
		SourceItemID: "124",
		Title:        "普通水杯",
		SourceURL:    "javascript:alert(1)",
		ImageIDs:     []string{"img-1"},
	}); !errors.Is(badURLErr, ErrValidation) {
		t.Fatalf("非法协议链接应返回 ErrValidation，实际 %v", badURLErr)
	}

	// created、createErr 验证含风险词的货源成功入库并打上标记。
	created, createErr := svc.CreateOffer(ctx, 1, CreateOfferInput{
		Platform:      Platform1688,
		SourceItemID:  "125",
		Title:         "热门同款保温杯 预售",
		SourceURL:     "https://detail.1688.com/offer/125.html",
		CostCents:     1200,
		ShippingCents: 400,
		ImageIDs:      []string{"img-1", "img-1"},
		SKUs:          []string{"白色", "黑色"},
		ImportMode:    ImportModeSemiAuto,
	})
	if createErr != nil {
		t.Fatalf("CreateOffer 失败: %v", createErr)
	}
	if len(created.ImageIDs) != 1 || len(created.RiskFlags) < 2 {
		t.Fatalf("去重或风险词标记异常: images=%v flags=%v", created.ImageIDs, created.RiskFlags)
	}

	// _, badOwnerErr 验证绑定他人账号返回 ErrNotFound。
	if _, badOwnerErr := svc.BindListing(ctx, 1, created.ID, BindListingInput{
		CookieID:       "acc-other",
		ItemID:         "item-1",
		SalePriceCents: 3990,
	}); !errors.Is(badOwnerErr, ErrNotFound) {
		t.Fatalf("绑定非本人账号应返回 ErrNotFound，实际 %v", badOwnerErr)
	}

	// listing、bindErr 验证正常绑定继承货源成本与运费快照。
	listing, bindErr := svc.BindListing(ctx, 1, created.ID, BindListingInput{
		CookieID:       "acc-1",
		ItemID:         "item-1",
		SKULabel:       "白色",
		SalePriceCents: 3990,
	})
	if bindErr != nil {
		t.Fatalf("BindListing 失败: %v", bindErr)
	}
	if listing.CostCents != 1200 || listing.ShippingCents != 400 || !listing.Enabled {
		t.Fatalf("直发映射默认值异常: %+v", listing)
	}
}

// TestDropshipServiceSyncMaskAuditAndStateMachine 覆盖幂等同步、列表脱敏、详情审计及非法状态迁移拦截。
func TestDropshipServiceSyncMaskAuditAndStateMachine(t *testing.T) {
	// repo、auditor、svc 构建测试用直发任务服务。
	repo := newFakeDropshipRepo()
	repo.candidates = []DropshipTask{{
		UserID:               1,
		OrderID:              "ord-100",
		OfferID:              1,
		ListingID:            1,
		CookieID:             "acc-1",
		ItemID:               "item-1",
		SalePriceCents:       2990,
		CostCents:            900,
		ShippingCents:        300,
		EstimatedProfitCents: 1790,
	}}
	// auditor 是记录详情查看访问审计的测试替身或实现。
	auditor := &fakeAuditor{}
	// svc 是使用注入仓储与归属校验器构造的货源或直发测试服务实例。
	svc := NewDropshipService(repo, auditor, func() int64 { return 1700000100 })
	// ctx 为本次用例根上下文。
	ctx := context.Background()

	// first、err1 首次同步创建 1 条。
	first, err1 := svc.SyncPendingOrders(ctx, 1, 10)
	if err1 != nil || first.CreatedCount != 1 || first.SkippedCount != 0 {
		t.Fatalf("首次同步异常: %+v err=%v", first, err1)
	}
	// second、err2 再次同步幂等跳过。
	second, err2 := svc.SyncPendingOrders(ctx, 1, 10)
	if err2 != nil || second.CreatedCount != 0 || second.SkippedCount != 1 {
		t.Fatalf("重复同步应跳过: %+v err=%v", second, err2)
	}

	// maskedList、listErr 验证列表严格脱敏，不包含真实姓名、手机号和门牌。
	maskedList, listErr := svc.ListTasksMasked(ctx, 1, "", 10)
	if listErr != nil || len(maskedList) != 1 {
		t.Fatalf("ListTasksMasked 失败: len=%d err=%v", len(maskedList), listErr)
	}
	// item 为脱敏后的首条任务。
	item := maskedList[0]
	if item.ReceiverNameMasked != "张**" || item.ReceiverPhoneMasked != "****5678" || item.ReceiverRegion != "杭州市" {
		t.Fatalf("脱敏格式不符合预期: %+v", item)
	}
	if strings.Contains(item.ReceiverRegion, "西湖区") {
		t.Fatalf("列表返回了详细地址: %+v", item)
	}

	// _, crossErr 验证跨用户无法查看任务详情也不写入审计。
	if _, crossErr := svc.GetTaskDetail(ctx, 2, item.Task.ID); !errors.Is(crossErr, ErrNotFound) {
		t.Fatalf("跨用户详情应返回 ErrNotFound，实际 %v", crossErr)
	}
	if len(auditor.events) != 0 {
		t.Fatalf("跨用户失败查询不应写入审计")
	}

	// detail、detailErr 验证本人详情返回完整收件信息并记审计。
	detail, detailErr := svc.GetTaskDetail(ctx, 1, item.Task.ID)
	if detailErr != nil || detail.ReceiverPhone != "13912345678" || len(auditor.events) != 1 {
		t.Fatalf("GetTaskDetail 或审计异常: %+v events=%v err=%v", detail, auditor.events, detailErr)
	}

	// ordered、ordErr 登记上游采购单号推进到 upstream_ordered。
	ordered, ordErr := svc.RegisterUpstreamOrder(ctx, 1, item.Task.ID, "UP-888", "已人工下单")
	if ordErr != nil || ordered.Task.Status != TaskStatusUpstreamOrdered || ordered.Task.UpstreamOrderID != "UP-888" {
		t.Fatalf("RegisterUpstreamOrder 失败: %+v err=%v", ordered, ordErr)
	}

	// _, badBackErr 验证已下单任务不能直接用核查接口回退到 pending_purchase。
	if _, badBackErr := svc.ReviewTask(ctx, 1, item.Task.ID, TaskStatusPendingPurchase, "尝试非法回退"); !errors.Is(badBackErr, ErrConflict) {
		t.Fatalf("非法回退应返回 ErrConflict，实际 %v", badBackErr)
	}

	// reviewed、revErr 正常转入 needs_review 并再恢复 pending_purchase。
	reviewed, revErr := svc.ReviewTask(ctx, 1, item.Task.ID, TaskStatusNeedsReview, "上游涨价待确认")
	if revErr != nil || reviewed.Task.Status != TaskStatusNeedsReview {
		t.Fatalf("转入 needs_review 失败: %+v err=%v", reviewed, revErr)
	}
	// restored、resErr 人工确认后恢复待采购。
	restored, resErr := svc.ReviewTask(ctx, 1, item.Task.ID, TaskStatusPendingPurchase, "确认接受新价格")
	if resErr != nil || restored.Task.Status != TaskStatusPendingPurchase {
		t.Fatalf("恢复 pending_purchase 失败: %+v err=%v", restored, resErr)
	}
}
