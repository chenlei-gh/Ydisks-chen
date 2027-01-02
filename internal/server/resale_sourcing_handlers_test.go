package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sourcingapp "xianyu-go/internal/application/sourcing"
	"xianyu-go/internal/auth"
	"xianyu-go/internal/db"
)

// resaleSourcingTestUserID 是本测试注入会话的模拟用户主键。
const resaleSourcingTestUserID int64 = 4242

// resaleSourcingPortStub 是货源与直发映射窄端口的测试替身，不访问数据库或外部平台。
type resaleSourcingPortStub struct {
	// providers 是平台清单方法的预置返回值。
	providers []sourcingapp.ProviderDescriptor
	// offer 是单条货源读写的预置返回模型。
	offer sourcingapp.Offer
	// offers 是货源列表方法的预置返回值。
	offers []sourcingapp.Offer
	// listing 是映射绑定方法的预置返回模型。
	listing sourcingapp.DropshipListing
	// listings 是映射列表方法的预置返回值。
	listings []sourcingapp.DropshipListing
	// err 是各方法返回的预置错误。
	err error
	// calls 记录任意方法被调用的总次数。
	calls int
	// lastUserID 记录最近一次收到的会话用户主键。
	lastUserID int64
	// lastOfferID 记录最近一次收到的货源主键。
	lastOfferID int64
	// lastLimit 记录最近一次收到的条数上限。
	lastLimit int
}

// ListProviders 返回预置平台清单并累计调用次数。
func (s *resaleSourcingPortStub) ListProviders() []sourcingapp.ProviderDescriptor {
	s.calls++
	return s.providers
}

// CreateOffer 记录归属用户与货源内容并返回预置结果。
// ctx 是请求上下文；userID 是会话用户主键；in 是货源创建参数。返回值依次是预置货源与预置错误。
func (s *resaleSourcingPortStub) CreateOffer(_ context.Context, userID int64, in sourcingapp.CreateOfferInput) (sourcingapp.Offer, error) {
	s.calls++
	s.lastUserID = userID
	// out 保存待返回的预置货源，若未预置标题则回显入参标题。
	out := s.offer
	if out.Title == "" {
		out.Title = in.Title
	}
	return out, s.err
}

// GetOffer 记录归属用户与货源主键并返回预置结果。
// ctx 是请求上下文；userID 是会话用户主键；offerID 是路径货源主键。返回值依次是预置货源与预置错误。
func (s *resaleSourcingPortStub) GetOffer(_ context.Context, userID, offerID int64) (sourcingapp.Offer, error) {
	s.calls++
	s.lastUserID = userID
	s.lastOfferID = offerID
	return s.offer, s.err
}

// ListOffers 记录归属用户与分页上限并返回预置列表。
// ctx 是请求上下文；userID 是会话用户主键；platform、status 是筛选条件；limit 是条数上限。返回值依次是预置列表与预置错误。
func (s *resaleSourcingPortStub) ListOffers(_ context.Context, userID int64, _, _ string, limit int) ([]sourcingapp.Offer, error) {
	s.calls++
	s.lastUserID = userID
	s.lastLimit = limit
	return s.offers, s.err
}

// UpdateOffer 记录归属用户、货源主键与更新参数并返回预置结果。
// ctx 是请求上下文；userID 是会话用户主键；offerID 是路径货源主键；in 是更新参数。返回值依次是预置货源与预置错误。
func (s *resaleSourcingPortStub) UpdateOffer(_ context.Context, userID, offerID int64, _ sourcingapp.UpdateOfferInput) (sourcingapp.Offer, error) {
	s.calls++
	s.lastUserID = userID
	s.lastOfferID = offerID
	return s.offer, s.err
}

// BindListing 记录归属用户、货源主键与绑定参数并返回预置映射。
// ctx 是请求上下文；userID 是会话用户主键；offerID 是路径货源主键；in 是绑定参数。返回值依次是预置映射与预置错误。
func (s *resaleSourcingPortStub) BindListing(_ context.Context, userID, offerID int64, _ sourcingapp.BindListingInput) (sourcingapp.DropshipListing, error) {
	s.calls++
	s.lastUserID = userID
	s.lastOfferID = offerID
	return s.listing, s.err
}

// ListDropshipListings 记录归属用户与货源筛选并返回预置映射列表。
// ctx 是请求上下文；userID 是会话用户主键；offerID 是可选货源筛选；limit 是条数上限。返回值依次是预置映射列表与预置错误。
func (s *resaleSourcingPortStub) ListDropshipListings(_ context.Context, userID, offerID int64, limit int) ([]sourcingapp.DropshipListing, error) {
	s.calls++
	s.lastUserID = userID
	s.lastOfferID = offerID
	s.lastLimit = limit
	return s.listings, s.err
}

// resaleDropshipPortStub 是直发待采购队列窄端口的测试替身，不访问数据库或外部平台。
type resaleDropshipPortStub struct {
	// syncResult 是同步方法的预置返回统计。
	syncResult sourcingapp.DropshipSyncResult
	// masked 是脱敏列表及状态切换方法的预置返回视图。
	masked sourcingapp.MaskedDropshipTaskView
	// tasks 是脱敏列表方法的预置返回值。
	tasks []sourcingapp.MaskedDropshipTaskView
	// detail 是详情方法的预置完整视图。
	detail sourcingapp.DropshipTaskDetailView
	// err 是各方法返回的预置错误。
	err error
	// calls 记录任意方法被调用的总次数。
	calls int
	// lastUserID 记录最近一次收到的会话用户主键。
	lastUserID int64
	// lastTaskID 记录最近一次收到的任务主键。
	lastTaskID int64
	// lastStatus 记录最近一次状态切换的目标状态。
	lastStatus string
	// lastUpstreamOrderID 记录最近一次登记的上游采购单号。
	lastUpstreamOrderID string
	// lastLimit 记录最近一次同步或列表方法收到的条数上限。
	lastLimit int
}

// SyncPendingOrders 记录归属用户与条数上限并返回预置同步统计。
// ctx 是请求上下文；userID 是会话用户主键；limit 是条数上限。返回值依次是预置同步结果与预置错误。
func (s *resaleDropshipPortStub) SyncPendingOrders(_ context.Context, userID int64, limit int) (sourcingapp.DropshipSyncResult, error) {
	s.calls++
	s.lastUserID = userID
	s.lastLimit = limit
	return s.syncResult, s.err
}

// ListTasksMasked 记录归属用户与状态筛选并返回预置脱敏列表。
// ctx 是请求上下文；userID 是会话用户主键；status 是状态筛选；limit 是条数上限。返回值依次是预置脱敏列表与预置错误。
func (s *resaleDropshipPortStub) ListTasksMasked(_ context.Context, userID int64, _ string, _ int) ([]sourcingapp.MaskedDropshipTaskView, error) {
	s.calls++
	s.lastUserID = userID
	return s.tasks, s.err
}

// GetTaskDetail 记录归属用户与任务主键并返回预置完整详情。
// ctx 是请求上下文；userID 是会话用户主键；taskID 是路径任务主键。返回值依次是预置完整详情与预置错误。
func (s *resaleDropshipPortStub) GetTaskDetail(_ context.Context, userID, taskID int64) (sourcingapp.DropshipTaskDetailView, error) {
	s.calls++
	s.lastUserID = userID
	s.lastTaskID = taskID
	return s.detail, s.err
}

// RegisterUpstreamOrder 记录归属用户、任务主键与上游单号并返回预置脱敏任务。
// ctx 是请求上下文；userID 是会话用户主键；taskID 是任务主键；upstreamOrderID 是上游单号；note 是备注。返回值依次是预置任务与预置错误。
func (s *resaleDropshipPortStub) RegisterUpstreamOrder(_ context.Context, userID, taskID int64, upstreamOrderID, _ string) (sourcingapp.MaskedDropshipTaskView, error) {
	s.calls++
	s.lastUserID = userID
	s.lastTaskID = taskID
	s.lastUpstreamOrderID = upstreamOrderID
	return s.masked, s.err
}

// ReviewTask 记录归属用户、任务主键与目标状态并返回预置脱敏任务。
// ctx 是请求上下文；userID 是会话用户主键；taskID 是任务主键；targetStatus 是目标状态；reason 是原因。返回值依次是预置任务与预置错误。
func (s *resaleDropshipPortStub) ReviewTask(_ context.Context, userID, taskID int64, targetStatus, _ string) (sourcingapp.MaskedDropshipTaskView, error) {
	s.calls++
	s.lastUserID = userID
	s.lastTaskID = taskID
	s.lastStatus = targetStatus
	return s.masked, s.err
}

// resaleSourcingOfferFixture 构造字段齐全的货源夹具，金额单位均为分。
func resaleSourcingOfferFixture() sourcingapp.Offer {
	return sourcingapp.Offer{
		ID: 11, UserID: resaleSourcingTestUserID, Platform: sourcingapp.Platform1688,
		SourceItemID: "offer-fixture-1", Title: "测试收纳箱货源", SourceURL: "https://detail.1688.com/offer/offer-fixture-1.html",
		CostCents: 1500, ShippingCents: 500, MOQ: 1, SKUs: []string{"大号", "小号"}, ImageIDs: []string{"img-local-1"},
		ImportMode: sourcingapp.ImportModeManual, RiskFlags: []string{}, Status: sourcingapp.OfferStatusActive,
		Notes: "人工核对过库存", CreatedAtUnix: 1798600000, UpdatedAtUnix: 1798600100,
	}
}

// resaleSourcingListingFixture 构造直发商品映射夹具。
func resaleSourcingListingFixture() sourcingapp.DropshipListing {
	return sourcingapp.DropshipListing{
		ID: 21, UserID: resaleSourcingTestUserID, OfferID: 11, CookieID: "acc-fixture", ItemID: "item-fixture",
		SKULabel: "大号", SalePriceCents: 3900, CostCents: 1500, ShippingCents: 500, Enabled: true,
		CreatedAtUnix: 1798600000, UpdatedAtUnix: 1798600100,
	}
}

// resaleSourcingTaskFixture 构造包含明文收件信息的内部完整任务夹具，用于验证列表绝不泄露明文。
func resaleSourcingTaskFixture() sourcingapp.DropshipTaskWithOrder {
	return sourcingapp.DropshipTaskWithOrder{
		Task: sourcingapp.DropshipTask{
			ID: 31, UserID: resaleSourcingTestUserID, OrderID: "order-fixture-1", OfferID: 11, ListingID: 21,
			CookieID: "acc-fixture", ItemID: "item-fixture", SKULabel: "大号", SalePriceCents: 3900,
			CostCents: 1500, ShippingCents: 500, EstimatedProfitCents: 1900, UpstreamOrderID: "",
			Status: sourcingapp.TaskStatusPendingPurchase, ReviewReason: "", CreatedAtUnix: 1798600000, UpdatedAtUnix: 1798600100,
		},
		OrderStatus: "pending_ship", ReceiverName: "张三三", ReceiverPhone: "13800138000",
		ReceiverAddr: "某路99号3栋502室", ReceiverCity: "杭州市", TrackingNo: "", Carrier: "",
	}
}

// resaleSourcingMaskedViewFixture 由完整内部夹具派生脱敏视图。
func resaleSourcingMaskedViewFixture() sourcingapp.MaskedDropshipTaskView {
	// full 保存内部完整任务夹具。
	full := resaleSourcingTaskFixture()
	return sourcingapp.MaskedDropshipTaskView{
		Task: full.Task, OrderStatus: full.OrderStatus,
		ReceiverNameMasked: "张*", ReceiverPhoneMasked: "****8000", ReceiverRegion: "杭州市",
		TrackingNo: full.TrackingNo, Carrier: full.Carrier,
	}
}

// resaleSourcingDetailViewFixture 由完整内部夹具派生详情视图。
func resaleSourcingDetailViewFixture() sourcingapp.DropshipTaskDetailView {
	// full 保存内部完整任务夹具。
	full := resaleSourcingTaskFixture()
	return sourcingapp.DropshipTaskDetailView(full)
}

// newResaleSourcingHandlerServer 构造只注入货源与直发队列两个可选端口的最小 Server。
// sourcingPort 是货源端口；dropshipPort 是直发队列端口。返回值是仅用于直接调用 handler 的最小 Server。
func newResaleSourcingHandlerServer(sourcingPort ResaleSourcingPort, dropshipPort ResaleDropshipPort) *Server {
	return &Server{applications: &ApplicationPorts{resaleSourcing: sourcingPort, resaleDropship: dropshipPort}}
}

// newResaleSourcingTestRequest 构造带可选会话和 chi 路径参数的直接调用请求。
// method 是 HTTP 方法；target 是真实请求路径；body 是 JSON 文本；params 是路径变量；authenticate 控制是否注入会话。
func newResaleSourcingTestRequest(method, target, body string, params map[string]string, authenticate bool) *http.Request {
	// req 保存注入了可选会话与路径参数的请求。
	req := newResaleAssistanceRequest(method, target, body, params, false)
	if authenticate {
		return req.WithContext(auth.WithSession(req.Context(), &db.Session{UserID: resaleSourcingTestUserID, Username: "sourcing-contract", IsAdmin: false}))
	}
	return req
}

// TestResaleSourcingAndDropshipHandlersContract 覆盖全部十二个成功响应的 OpenAPI 契约与敏感字段边界。
func TestResaleSourcingAndDropshipHandlersContract(t *testing.T) {
	// sourcingStub 预置货源与映射返回值。
	sourcingStub := &resaleSourcingPortStub{
		providers: sourcingapp.DefaultProviders(),
		offer:     resaleSourcingOfferFixture(),
		offers:    []sourcingapp.Offer{resaleSourcingOfferFixture()},
		listing:   resaleSourcingListingFixture(),
		listings:  []sourcingapp.DropshipListing{resaleSourcingListingFixture()},
	}
	// dropshipStub 预置脱敏列表、完整详情与同步统计返回值。
	dropshipStub := &resaleDropshipPortStub{
		syncResult: sourcingapp.DropshipSyncResult{ScannedCount: 3, CreatedCount: 2, SkippedCount: 1},
		masked:     resaleSourcingMaskedViewFixture(),
		tasks:      []sourcingapp.MaskedDropshipTaskView{resaleSourcingMaskedViewFixture()},
		detail:     resaleSourcingDetailViewFixture(),
	}
	// server 装配两个端口替身。
	server := newResaleSourcingHandlerServer(sourcingStub, dropshipStub)
	// offerParams 保存货源路径参数；taskParams 保存任务路径参数。
	offerParams := map[string]string{"offer_id": "11"}
	// taskParams 是测试请求使用的任务路径参数映射。
	taskParams := map[string]string{"task_id": "31"}

	// providersReq、providersRec 分别保存平台清单请求与响应记录器。
	providersReq := newResaleSourcingTestRequest(http.MethodGet, "/api/v1/resale/sourcing/providers", "", nil, true)
	// providersRec 是平台清单请求的响应记录器。
	providersRec := httptest.NewRecorder()
	server.listResaleSourcingProviders(providersRec, providersReq)
	assertOpenAPISuccessResponse(t, providersReq, providersRec)

	// listOffersReq、listOffersRec 分别保存货源列表请求与响应记录器。
	listOffersReq := newResaleSourcingTestRequest(http.MethodGet, "/api/v1/resale/sourcing/offers?limit=20", "", nil, true)
	// listOffersRec 是货源列表请求的响应记录器。
	listOffersRec := httptest.NewRecorder()
	server.listResaleSourcingOffers(listOffersRec, listOffersReq)
	assertOpenAPISuccessResponse(t, listOffersReq, listOffersRec)

	// createBody 是合法的手动货源导入请求体。
	createBody := `{"platform":"1688","source_item_id":"offer-fixture-1","title":"测试收纳箱货源","source_url":"https://detail.1688.com/offer/offer-fixture-1.html","cost_cents":1500,"shipping_cents":500,"image_ids":["img-local-1"]}`
	// createReq、createRec 分别保存创建请求与响应记录器。
	createReq := newResaleSourcingTestRequest(http.MethodPost, "/api/v1/resale/sourcing/offers", createBody, nil, true)
	// createRec 是货源创建请求的响应记录器。
	createRec := httptest.NewRecorder()
	server.createResaleSourcingOffer(createRec, createReq)
	assertOpenAPIExpectedStatusResponse(t, createReq, createRec, http.StatusCreated)

	// getOfferReq、getOfferRec 分别保存单条货源请求与响应记录器。
	getOfferReq := newResaleSourcingTestRequest(http.MethodGet, "/api/v1/resale/sourcing/offers/11", "", offerParams, true)
	// getOfferRec 是单条货源查询请求的响应记录器。
	getOfferRec := httptest.NewRecorder()
	server.getResaleSourcingOffer(getOfferRec, getOfferReq)
	assertOpenAPISuccessResponse(t, getOfferReq, getOfferRec)

	// patchReq、patchRec 分别保存局部更新请求与响应记录器。
	patchReq := newResaleSourcingTestRequest(http.MethodPatch, "/api/v1/resale/sourcing/offers/11", `{"cost_cents":1400}`, offerParams, true)
	// patchRec 是货源更新请求的响应记录器。
	patchRec := httptest.NewRecorder()
	server.patchResaleSourcingOffer(patchRec, patchReq)
	assertOpenAPISuccessResponse(t, patchReq, patchRec)

	// bindReq、bindRec 分别保存绑定请求与响应记录器。
	bindReq := newResaleSourcingTestRequest(http.MethodPost, "/api/v1/resale/sourcing/offers/11/bind-listing", `{"cookie_id":"acc-fixture","item_id":"item-fixture","sale_price_cents":3900}`, offerParams, true)
	// bindRec 是直发映射绑定请求的响应记录器。
	bindRec := httptest.NewRecorder()
	server.bindResaleSourcingOfferListing(bindRec, bindReq)
	assertOpenAPISuccessResponse(t, bindReq, bindRec)

	// listListingsReq、listListingsRec 分别保存直发映射列表请求与响应记录器。
	listListingsReq := newResaleSourcingTestRequest(http.MethodGet, "/api/v1/resale/dropship/listings?offer_id=11", "", nil, true)
	// listListingsRec 是直发映射列表请求的响应记录器。
	listListingsRec := httptest.NewRecorder()
	server.listResaleDropshipListings(listListingsRec, listListingsReq)
	assertOpenAPISuccessResponse(t, listListingsReq, listListingsRec)

	// listTasksReq、listTasksRec 分别保存脱敏任务列表请求与响应记录器。
	listTasksReq := newResaleSourcingTestRequest(http.MethodGet, "/api/v1/resale/dropship/tasks", "", nil, true)
	// listTasksRec 是脱敏任务列表请求的响应记录器。
	listTasksRec := httptest.NewRecorder()
	server.listResaleDropshipTasks(listTasksRec, listTasksReq)
	assertOpenAPISuccessResponse(t, listTasksReq, listTasksRec)
	// listBodyText 保存列表响应原文，用于断言明文收件字段完全不出现。
	listBodyText := listTasksRec.Body.String()
	// forbidden 是当前不允许出现在列表明文中的敏感片段。
	for _, forbidden := range []string{"张三三", "13800138000", "某路99号3栋502室", `"receiver_name"`, `"receiver_phone"`, `"receiver_address"`} {
		if strings.Contains(listBodyText, forbidden) {
			t.Fatalf("任务列表泄露了明文收件字段 %s: %s", forbidden, listBodyText)
		}
	}
	if !strings.Contains(listBodyText, "****8000") {
		t.Fatalf("任务列表应包含脱敏手机号: %s", listBodyText)
	}

	// syncReq、syncRec 分别保存本地同步请求与响应记录器。
	syncReq := newResaleSourcingTestRequest(http.MethodPost, "/api/v1/resale/dropship/tasks/sync?limit=50", "", nil, true)
	// syncRec 是本地待采购队列同步请求的响应记录器。
	syncRec := httptest.NewRecorder()
	server.syncResaleDropshipTasks(syncRec, syncReq)
	assertOpenAPISuccessResponse(t, syncReq, syncRec)

	// detailReq、detailRec 分别保存任务详情请求与响应记录器。
	detailReq := newResaleSourcingTestRequest(http.MethodGet, "/api/v1/resale/dropship/tasks/31", "", taskParams, true)
	// detailRec 是任务收件详情请求的响应记录器。
	detailRec := httptest.NewRecorder()
	server.getResaleDropshipTaskDetail(detailRec, detailReq)
	assertOpenAPISuccessResponse(t, detailReq, detailRec)
	if detailRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("详情响应必须设置 Cache-Control: no-store，实际=%q", detailRec.Header().Get("Cache-Control"))
	}
	if !strings.Contains(detailRec.Body.String(), "13800138000") {
		t.Fatalf("详情响应应返回完整收件电话供人工下单: %s", detailRec.Body.String())
	}

	// upstreamReq、upstreamRec 分别保存上游单号登记请求与响应记录器。
	upstreamReq := newResaleSourcingTestRequest(http.MethodPost, "/api/v1/resale/dropship/tasks/31/upstream-order", `{"upstream_order_id":"up-123","note":"已人工下单"}`, taskParams, true)
	// upstreamRec 是登记上游采购单号请求的响应记录器。
	upstreamRec := httptest.NewRecorder()
	server.registerResaleDropshipUpstreamOrder(upstreamRec, upstreamReq)
	assertOpenAPISuccessResponse(t, upstreamReq, upstreamRec)
	if dropshipStub.lastUpstreamOrderID != "up-123" || dropshipStub.lastTaskID != 31 {
		t.Fatalf("登记上游单号参数透传错误: taskID=%d upstream=%s", dropshipStub.lastTaskID, dropshipStub.lastUpstreamOrderID)
	}

	// reviewReq、reviewRec 分别保存人工核查请求与响应记录器。
	reviewReq := newResaleSourcingTestRequest(http.MethodPost, "/api/v1/resale/dropship/tasks/31/review", `{"status":"needs_review","reason":"上游涨价"}`, taskParams, true)
	// reviewRec 是人工核查状态切换请求的响应记录器。
	reviewRec := httptest.NewRecorder()
	server.reviewResaleDropshipTask(reviewRec, reviewReq)
	assertOpenAPISuccessResponse(t, reviewReq, reviewRec)
	if dropshipStub.lastStatus != "needs_review" {
		t.Fatalf("核查状态应透传 needs_review，实际=%s", dropshipStub.lastStatus)
	}

	if sourcingStub.lastUserID != resaleSourcingTestUserID || dropshipStub.lastUserID != resaleSourcingTestUserID {
		t.Fatalf("端口收到的用户身份必须来自登录会话: sourcing=%d dropship=%d", sourcingStub.lastUserID, dropshipStub.lastUserID)
	}
}

// TestResaleSourcingHandlersRejectAnonymous 验证 12 个端点匿名访问一律 401 且端口零调用。
func TestResaleSourcingHandlersRejectAnonymous(t *testing.T) {
	// sourcingStub 与 dropshipStub 保持零调用计数。
	sourcingStub := &resaleSourcingPortStub{}
	// dropshipStub 是直发待采购队列端口的测试替身。
	dropshipStub := &resaleDropshipPortStub{}
	// server 是注入了测试端口的最小 Server 实例。
	server := newResaleSourcingHandlerServer(sourcingStub, dropshipStub)
	// cases 枚举全部十二个端点。
	cases := []struct {
		// name 是子测试名。
		name string
		// hand 是直接调用的 handler。
		hand http.HandlerFunc
		// method 是请求方法。
		method string
		// target 是真实请求路径。
		target string
		// body 是请求体。
		body string
		// params 是路径参数。
		params map[string]string
	}{
		{name: "providers", hand: server.listResaleSourcingProviders, method: http.MethodGet, target: "/api/v1/resale/sourcing/providers"},
		{name: "offers-list", hand: server.listResaleSourcingOffers, method: http.MethodGet, target: "/api/v1/resale/sourcing/offers"},
		{name: "offers-create", hand: server.createResaleSourcingOffer, method: http.MethodPost, target: "/api/v1/resale/sourcing/offers", body: `{}`},
		{name: "offer-get", hand: server.getResaleSourcingOffer, method: http.MethodGet, target: "/api/v1/resale/sourcing/offers/11", params: map[string]string{"offer_id": "11"}},
		{name: "offer-patch", hand: server.patchResaleSourcingOffer, method: http.MethodPatch, target: "/api/v1/resale/sourcing/offers/11", body: `{}`, params: map[string]string{"offer_id": "11"}},
		{name: "offer-bind", hand: server.bindResaleSourcingOfferListing, method: http.MethodPost, target: "/api/v1/resale/sourcing/offers/11/bind-listing", body: `{}`, params: map[string]string{"offer_id": "11"}},
		{name: "listings", hand: server.listResaleDropshipListings, method: http.MethodGet, target: "/api/v1/resale/dropship/listings"},
		{name: "tasks", hand: server.listResaleDropshipTasks, method: http.MethodGet, target: "/api/v1/resale/dropship/tasks"},
		{name: "tasks-sync", hand: server.syncResaleDropshipTasks, method: http.MethodPost, target: "/api/v1/resale/dropship/tasks/sync"},
		{name: "task-detail", hand: server.getResaleDropshipTaskDetail, method: http.MethodGet, target: "/api/v1/resale/dropship/tasks/31", params: map[string]string{"task_id": "31"}},
		{name: "task-upstream", hand: server.registerResaleDropshipUpstreamOrder, method: http.MethodPost, target: "/api/v1/resale/dropship/tasks/31/upstream-order", body: `{}`, params: map[string]string{"task_id": "31"}},
		{name: "task-review", hand: server.reviewResaleDropshipTask, method: http.MethodPost, target: "/api/v1/resale/dropship/tasks/31/review", body: `{}`, params: map[string]string{"task_id": "31"}},
	}
	// item 是当前子测试用例。
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			// rec 捕获匿名请求响应。
			rec := httptest.NewRecorder()
			item.hand(rec, newResaleSourcingTestRequest(item.method, item.target, item.body, item.params, false))
			assertResaleAssistanceErrorEnvelope(t, rec, http.StatusUnauthorized)
		})
	}
	if sourcingStub.calls != 0 || dropshipStub.calls != 0 {
		t.Fatalf("匿名请求不应调用任何端口: sourcing=%d dropship=%d", sourcingStub.calls, dropshipStub.calls)
	}
}

// TestResaleSourcingHandlersPortMissing 验证端口未装配时 12 个端点均返回 500 统一错误信封。
func TestResaleSourcingHandlersPortMissing(t *testing.T) {
	// server 不注入任何端口替身。
	server := newResaleSourcingHandlerServer(nil, nil)
	// cases 枚举全部十二个端点。
	cases := []struct {
		// hand 是直接调用的 handler。
		hand http.HandlerFunc
		// method 是请求方法。
		method string
		// target 是真实请求路径。
		target string
		// body 是请求体。
		body string
		// params 是路径参数。
		params map[string]string
	}{
		{hand: server.listResaleSourcingProviders, method: http.MethodGet, target: "/api/v1/resale/sourcing/providers"},
		{hand: server.listResaleSourcingOffers, method: http.MethodGet, target: "/api/v1/resale/sourcing/offers"},
		{hand: server.createResaleSourcingOffer, method: http.MethodPost, target: "/api/v1/resale/sourcing/offers", body: `{"platform":"1688","source_item_id":"s1","title":"t","source_url":"https://detail.1688.com/offer/s1.html","image_ids":["img1"]}`},
		{hand: server.getResaleSourcingOffer, method: http.MethodGet, target: "/api/v1/resale/sourcing/offers/11", params: map[string]string{"offer_id": "11"}},
		{hand: server.patchResaleSourcingOffer, method: http.MethodPatch, target: "/api/v1/resale/sourcing/offers/11", body: `{}`, params: map[string]string{"offer_id": "11"}},
		{hand: server.bindResaleSourcingOfferListing, method: http.MethodPost, target: "/api/v1/resale/sourcing/offers/11/bind-listing", body: `{"cookie_id":"acc-fixture","item_id":"item-fixture"}`, params: map[string]string{"offer_id": "11"}},
		{hand: server.listResaleDropshipListings, method: http.MethodGet, target: "/api/v1/resale/dropship/listings"},
		{hand: server.listResaleDropshipTasks, method: http.MethodGet, target: "/api/v1/resale/dropship/tasks"},
		{hand: server.syncResaleDropshipTasks, method: http.MethodPost, target: "/api/v1/resale/dropship/tasks/sync"},
		{hand: server.getResaleDropshipTaskDetail, method: http.MethodGet, target: "/api/v1/resale/dropship/tasks/31", params: map[string]string{"task_id": "31"}},
		{hand: server.registerResaleDropshipUpstreamOrder, method: http.MethodPost, target: "/api/v1/resale/dropship/tasks/31/upstream-order", body: `{"upstream_order_id":"up-1"}`, params: map[string]string{"task_id": "31"}},
		{hand: server.reviewResaleDropshipTask, method: http.MethodPost, target: "/api/v1/resale/dropship/tasks/31/review", body: `{"status":"needs_review","reason":"r"}`, params: map[string]string{"task_id": "31"}},
	}
	// item 是当前子测试用例。
	for _, item := range cases {
		// rec 捕获端口缺失响应。
		rec := httptest.NewRecorder()
		item.hand(rec, newResaleSourcingTestRequest(item.method, item.target, item.body, item.params, true))
		assertResaleAssistanceErrorEnvelope(t, rec, http.StatusInternalServerError)
	}
}

// TestResaleSourcingHandlersValidationAndErrors 覆盖参数校验、严格 JSON 解码与应用错误状态码映射。
func TestResaleSourcingHandlersValidationAndErrors(t *testing.T) {
	// sourcingStub 与 dropshipStub 提供默认成功夹具。
	sourcingStub := &resaleSourcingPortStub{offer: resaleSourcingOfferFixture(), listing: resaleSourcingListingFixture()}
	// dropshipStub 是直发待采购队列端口的测试替身。
	dropshipStub := &resaleDropshipPortStub{masked: resaleSourcingMaskedViewFixture()}
	// server 是注入了测试端口的最小 Server 实例。
	server := newResaleSourcingHandlerServer(sourcingStub, dropshipStub)
	// offerParams 与 taskParams 分别是合法的货源与任务路径参数。
	offerParams := map[string]string{"offer_id": "11"}
	// taskParams 是测试请求使用的任务路径参数映射。
	taskParams := map[string]string{"task_id": "31"}

	// badRequests 枚举应返回 400 的参数与请求体错误场景。
	badRequests := []struct {
		// name 是场景名称。
		name string
		// hand 是直接调用的 handler。
		hand http.HandlerFunc
		// method 是请求方法。
		method string
		// target 是请求路径（含查询参数）。
		target string
		// body 是请求体。
		body string
		// params 是路径参数。
		params map[string]string
	}{
		{name: "limit 非数字", hand: server.listResaleSourcingOffers, method: http.MethodGet, target: "/api/v1/resale/sourcing/offers?limit=abc"},
		{name: "limit 为零", hand: server.listResaleDropshipTasks, method: http.MethodGet, target: "/api/v1/resale/dropship/tasks?limit=0"},
		{name: "offer_id 非正整数", hand: server.getResaleSourcingOffer, method: http.MethodGet, target: "/api/v1/resale/sourcing/offers/0", params: map[string]string{"offer_id": "0"}},
		{name: "offer_id 非数字", hand: server.patchResaleSourcingOffer, method: http.MethodPatch, target: "/api/v1/resale/sourcing/offers/abc", body: `{}`, params: map[string]string{"offer_id": "abc"}},
		{name: "task_id 非正整数", hand: server.getResaleDropshipTaskDetail, method: http.MethodGet, target: "/api/v1/resale/dropship/tasks/-1", params: map[string]string{"task_id": "-1"}},
		{name: "listings offer_id 非法", hand: server.listResaleDropshipListings, method: http.MethodGet, target: "/api/v1/resale/dropship/listings?offer_id=bad"},
		{name: "创建未知字段", hand: server.createResaleSourcingOffer, method: http.MethodPost, target: "/api/v1/resale/sourcing/offers", body: `{"platform":"1688","unknown_field":1}`},
		{name: "创建非法 JSON", hand: server.createResaleSourcingOffer, method: http.MethodPost, target: "/api/v1/resale/sourcing/offers", body: `{"platform":`},
		{name: "创建尾随多段 JSON", hand: server.createResaleSourcingOffer, method: http.MethodPost, target: "/api/v1/resale/sourcing/offers", body: `{"platform":"1688"}{}`},
		{name: "上游单号请求体非 JSON", hand: server.registerResaleDropshipUpstreamOrder, method: http.MethodPost, target: "/api/v1/resale/dropship/tasks/31/upstream-order", body: `not-json`, params: taskParams},
		{name: "核查请求体非 JSON", hand: server.reviewResaleDropshipTask, method: http.MethodPost, target: "/api/v1/resale/dropship/tasks/31/review", body: `[1]`, params: taskParams},
		{name: "绑定路径参数非法", hand: server.bindResaleSourcingOfferListing, method: http.MethodPost, target: "/api/v1/resale/sourcing/offers/bad/bind-listing", body: `{}`, params: map[string]string{"offer_id": "bad"}},
		{name: "列表映射 limit 非法", hand: server.listResaleDropshipListings, method: http.MethodGet, target: "/api/v1/resale/dropship/listings?limit=-2"},
		{name: "同步 limit 非法", hand: server.syncResaleDropshipTasks, method: http.MethodPost, target: "/api/v1/resale/dropship/tasks/sync?limit=xyz"},
		{name: "上游单号 task_id 非法", hand: server.registerResaleDropshipUpstreamOrder, method: http.MethodPost, target: "/api/v1/resale/dropship/tasks/abc/upstream-order", body: `{}`, params: map[string]string{"task_id": "abc"}},
		{name: "核查 task_id 非法", hand: server.reviewResaleDropshipTask, method: http.MethodPost, target: "/api/v1/resale/dropship/tasks/0/review", body: `{}`, params: map[string]string{"task_id": "0"}},
		{name: "核查路径参数缺省", hand: server.reviewResaleDropshipTask, method: http.MethodPost, target: "/api/v1/resale/dropship/tasks//review", body: `{}`, params: nil},
		{name: "绑定未知字段", hand: server.bindResaleSourcingOfferListing, method: http.MethodPost, target: "/api/v1/resale/sourcing/offers/11/bind-listing", body: `{"extra":true}`, params: offerParams},
	}
	// item 是当前 400 场景。
	for _, item := range badRequests {
		t.Run(item.name, func(t *testing.T) {
			// rec 捕获参数校验响应。
			rec := httptest.NewRecorder()
			item.hand(rec, newResaleSourcingTestRequest(item.method, item.target, item.body, item.params, true))
			assertResaleAssistanceErrorEnvelope(t, rec, http.StatusBadRequest)
		})
	}

	// errCases 覆盖应用层哨兵错误到 HTTP 状态码的映射。
	errCases := []struct {
		// name 是场景名称。
		name string
		// err 是端口返回的错误。
		err error
		// want 是期望 HTTP 状态码。
		want int
	}{
		{name: "校验失败 400", err: sourcingapp.ErrValidation, want: http.StatusBadRequest},
		{name: "不存在 404", err: sourcingapp.ErrNotFound, want: http.StatusNotFound},
		{name: "冲突 409", err: sourcingapp.ErrConflict, want: http.StatusConflict},
		{name: "内部故障 500", err: errors.New("internal db connection refused secret detail"), want: http.StatusInternalServerError},
	}
	// item 是当前错误映射场景。
	for _, item := range errCases {
		t.Run(item.name, func(t *testing.T) {
			sourcingStub.err = item.err
			dropshipStub.err = item.err
			// offerRec 捕获货源查询错误映射响应。
			offerRec := httptest.NewRecorder()
			server.getResaleSourcingOffer(offerRec, newResaleSourcingTestRequest(http.MethodGet, "/api/v1/resale/sourcing/offers/11", "", offerParams, true))
			// msg 保存错误信封对外文案，用于断言不泄露内部细节。
			msg := assertResaleAssistanceErrorEnvelope(t, offerRec, item.want)
			if strings.Contains(msg, "connection refused") {
				t.Fatalf("内部错误详情不得泄露给调用方: %s", msg)
			}
			// taskRec 捕获任务详情错误映射响应。
			taskRec := httptest.NewRecorder()
			server.getResaleDropshipTaskDetail(taskRec, newResaleSourcingTestRequest(http.MethodGet, "/api/v1/resale/dropship/tasks/31", "", taskParams, true))
			assertResaleAssistanceErrorEnvelope(t, taskRec, item.want)
		})
	}
	// 验证空列表与空平台切片序列化为 [] 而不是 null，避免违反 OpenAPI array 类型。
	sourcingStub.err = nil
	sourcingStub.offers = nil
	sourcingStub.listings = nil
	dropshipStub.err = nil
	dropshipStub.tasks = nil
	// target 是当前验证空列表序列化的接口路径。
	for _, target := range []string{"/api/v1/resale/sourcing/offers", "/api/v1/resale/dropship/listings", "/api/v1/resale/dropship/tasks"} {
		// rec 捕获空列表响应。
		rec := httptest.NewRecorder()
		switch target {
		case "/api/v1/resale/sourcing/offers":
			server.listResaleSourcingOffers(rec, newResaleSourcingTestRequest(http.MethodGet, target, "", nil, true))
		case "/api/v1/resale/dropship/listings":
			server.listResaleDropshipListings(rec, newResaleSourcingTestRequest(http.MethodGet, target, "", nil, true))
		default:
			server.listResaleDropshipTasks(rec, newResaleSourcingTestRequest(http.MethodGet, target, "", nil, true))
		}
		// decoded 保存反序列化后的通用 JSON 数组。
		var decoded []map[string]any
		// decodeErr 保存反序列化错误；若为 null 则 decoded 为 nil。
		if decodeErr := json.Unmarshal(rec.Body.Bytes(), &decoded); decodeErr != nil || decoded == nil {
			t.Fatalf("空列表必须序列化为 []: target=%s body=%s err=%v", target, rec.Body.String(), decodeErr)
		}
	}
}
