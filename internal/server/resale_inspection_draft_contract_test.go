package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"xianyu-go/internal/xianyu/mtop"
)

// TestResaleInspectionAndDraftHandlersContract 覆盖验货记录与上架草稿十个端点的真实成功响应契约。
//
// 本场景必须在同一个真实 Router 上把十个端点全部跑到 2xx：验货门禁与草稿发布是同一条业务链，
// 拆开验证会让「最新验货结论决定能否上架」这条唯一口径失去端到端证据。
// 平台替身覆盖草稿发布与单件下架两个方法：草稿发布必须走既有单品发布与操作账本，
// 下架能力不在 mtop.Client 接口内，必须由替身单独实现才能通过适配器的按需类型断言；
// 两个方法都返回平台商品事实且不回写 Cookie，因此本场景全程不写入任何账号凭证。
func TestResaleInspectionAndDraftHandlersContract(t *testing.T) {
	t.Setenv("XIANYU_UPLOAD_DIR", t.TempDir())
	// srv、_、cleanup 分别是测试 HTTP 服务、无需直接读取的存储和资源释放函数。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// handler 是完整路由树；session 是管理员会话。
	handler := srv.Router()
	// session 保存 loginHelper 的返回结果。
	session := loginHelper(t, handler)

	// 实拍图必须先进入图片库：验货记录与草稿都只保存图片库主键，发布时才按主键读取字节并校验归属。
	// uploadBody、uploadContentType 分别是 multipart 请求体与对应的内容类型。
	uploadBody, uploadContentType := libraryUploadBody(t, map[string][]byte{"shot.png": libraryPNG})
	// uploaded 保存图片上传响应。
	uploaded := libraryRequest(t, handler, session, http.MethodPost, "/api/v1/library/images", uploadContentType, uploadBody)
	// upload 保存上传响应体的反序列化结果。
	var upload libraryImageUploadResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(uploaded.Body.Bytes(), &upload); err != nil || uploaded.Code != http.StatusOK {
		t.Fatalf("upload image status=%d body=%s", uploaded.Code, uploaded.Body.String())
	}
	// imageID 是本次上传成功的实拍图主键；上传失败时保持 0，后续验货与发布门禁都会拒绝。
	var imageID int64
	// result 是当前遍历到的单文件上传结果。
	for _, result := range upload.Results {
		if result.Image != nil {
			imageID = result.Image.ID
		}
	}
	if imageID == 0 {
		t.Fatalf("上传实拍图必须返回图片库主键: %+v", upload)
	}

	// 采购单是验货与草稿的归属前提：买入价 100 元、买入运费 10 元，状态为待验货。
	purchaseBody := `{"source_item_id":"src-1","source_url":"https://example.invalid/item","title":"二手显示器","category":"数码",` +
		`"condition_note":"屏幕无划痕","accessories":"原装线材","buy_price":"100.00","buy_shipping":"10.00",` +
		`"sell_shipping":"0.00","target_profit":"0.00","expected_price":"169.00","status":"pending_inspect",` +
		`"listed_cookie_id":"","listed_item_id":"","bought_at":1700000000}`
	// created 保存采购单创建响应。
	created := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/purchases", []byte(purchaseBody))
	// purchase 保存新建采购单响应。
	var purchase resalePurchaseResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(created.Body.Bytes(), &purchase); err != nil || created.Code != http.StatusCreated || purchase.ID == 0 {
		t.Fatalf("create purchase status=%d body=%s", created.Code, created.Body.String())
	}
	// purchasePath 是目标采购单路径。
	purchasePath := "/api/v1/resale/purchases/" + itoa(purchase.ID)

	// 未验货时最新验货必须返回 404：门禁依赖「没有记录等于未通过」，绝不能伪造一条空记录。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodGet, purchasePath+"/inspections/latest", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("未验货时最新验货 status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 追加一条通过的验货记录：结论通过、已拆封、附实拍图，验货时间由调用方显式给出。
	inspectionBody := `{"result":"pass","unboxed":true,"accessories":"原装线材","serial_no":"SN-1","flaw_note":"无",` +
		`"image_ids":[` + itoa(imageID) + `],"inspected_at":1700000100}`
	// added 保存验货记录创建响应。
	added := resaleRequest(t, handler, session, http.MethodPost, purchasePath+"/inspections", []byte(inspectionBody))
	// inspection 保存落库后的验货记录。
	var inspection resaleInspectionResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(added.Body.Bytes(), &inspection); err != nil || added.Code != http.StatusCreated || inspection.ID == 0 {
		t.Fatalf("add inspection status=%d body=%s", added.Code, added.Body.String())
	}
	if inspection.Result != "pass" || inspection.PurchaseID != purchase.ID || inspection.InspectedAt != 1700000100 ||
		len(inspection.ImageIDs) != 1 || inspection.ImageIDs[0] != imageID {
		t.Fatalf("验货记录落库结果不符合预期: %+v", inspection)
	}

	// 验货列表与最新一条都必须返回刚写入的同一条记录：门禁只读最新一条，两处读取必须同源。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodGet, purchasePath+"/inspections", nil); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"serial_no":"SN-1"`) {
		t.Fatalf("list inspections status=%d body=%s", rec.Code, rec.Body.String())
	}
	// latest 保存最新验货记录响应。
	latest := resaleRequest(t, handler, session, http.MethodGet, purchasePath+"/inspections/latest", nil)
	// latestInspection 保存最新验货记录响应体的反序列化结果。
	var latestInspection resaleInspectionResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(latest.Body.Bytes(), &latestInspection); err != nil || latest.Code != http.StatusOK ||
		latestInspection.ID != inspection.ID {
		t.Fatalf("latest inspection status=%d body=%s", latest.Code, latest.Body.String())
	}

	// 草稿请求体必须一次给齐上架所需的全部事实：类目三字段、发货地八字段与实拍图，
	// 发布时不允许临时补齐，因此草稿阶段缺失就等于永远发不出去。
	draftBody := `{"listed_cookie_id":"acc1","title":"二手显示器","description":"屏幕无划痕，配件齐全","price":"169.00",` +
		`"original_price":"0.00","quantity":1,"postage_mode":"free","postage":"0.00",` +
		`"location":{"area":"西湖区","city":"杭州市","division_id":"330106","longitude":120.1551,"latitude":30.2741,` +
		`"poi_id":"poi-1","poi_name":"某小区","province":"浙江省"},` +
		`"cat_id":"5001","cat_name":"数码","channel_cat_id":"6001","tb_cat_id":"7001","image_ids":[` + itoa(imageID) + `]}`
	// draftCreated 保存草稿创建响应。
	draftCreated := resaleRequest(t, handler, session, http.MethodPost, purchasePath+"/drafts", []byte(draftBody))
	// draft 保存落库后的草稿。
	var draft resaleDraftResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(draftCreated.Body.Bytes(), &draft); err != nil || draftCreated.Code != http.StatusCreated || draft.ID == 0 {
		t.Fatalf("create draft status=%d body=%s", draftCreated.Code, draftCreated.Body.String())
	}
	if draft.Status != "draft" || draft.Price != "169.00" || draft.Quantity != 1 || draft.PostageMode != "free" ||
		draft.Location == nil || len(draft.ImageIDs) != 1 || draft.PurchaseID != purchase.ID {
		t.Fatalf("草稿落库结果不符合预期: %+v", draft)
	}
	// draftPath 是目标草稿路径。
	draftPath := "/api/v1/resale/drafts/" + itoa(draft.ID)

	// 草稿列表与单条读取都必须能拿到刚生成的草稿。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/drafts", nil); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"title":"二手显示器"`) {
		t.Fatalf("list drafts status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodGet, draftPath, nil); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"cat_id":"5001"`) {
		t.Fatalf("get draft status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 编辑只改售价：采购单归属、状态、创建时间与发布结果都是既有事实，编辑不得改动它们。
	updatedBody := strings.Replace(draftBody, `"price":"169.00"`, `"price":"179.00"`, 1)
	// updated 保存草稿编辑响应。
	updated := resaleRequest(t, handler, session, http.MethodPut, draftPath, []byte(updatedBody))
	// updatedDraft 保存编辑后的草稿。
	var updatedDraft resaleDraftResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(updated.Body.Bytes(), &updatedDraft); err != nil || updated.Code != http.StatusOK {
		t.Fatalf("update draft status=%d body=%s", updated.Code, updated.Body.String())
	}
	if updatedDraft.Price != "179.00" || updatedDraft.ID != draft.ID || updatedDraft.PurchaseID != purchase.ID ||
		updatedDraft.Status != "draft" || updatedDraft.CreatedAt != draft.CreatedAt {
		t.Fatalf("草稿编辑结果不符合预期: %+v", updatedDraft)
	}

	// 平台替身必须同时具备发布与下架能力：发布要返回平台商品标识，否则账本会把结果判为不确定并让草稿永久禁止重放；
	// 下架要返回空凭证，否则适配器会把「平台下发的新凭证」当成事实写回测试数据库。
	// stub 保存本次发布与下架共用的平台替身。
	stub := &stubDraftPublishDownShelfMTop{
		stubPublishMTop: &stubPublishMTop{publish: func(context.Context, string, mtop.PublishItemRequest) (*mtop.PublishItemResult, error) {
			return &mtop.PublishItemResult{
				ItemID: "resale-item-1", ItemURL: "https://example.invalid/item/resale-item-1", Title: "二手显示器",
			}, nil
		}},
		downShelf: func(context.Context, string, string) (*mtop.ItemDownShelfResult, error) {
			return &mtop.ItemDownShelfResult{}, nil
		},
	}
	setTestMTop(srv, stub)
	// 发布不接受请求体：发布内容全部来自已落库的草稿，调用方不得在发布时临时改价或改类目。
	// published 保存草稿发布响应。
	published := resaleRequest(t, handler, session, http.MethodPost, draftPath+"/publish", nil)
	// publishedDraft 保存发布后的草稿。
	var publishedDraft resaleDraftResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(published.Body.Bytes(), &publishedDraft); err != nil || published.Code != http.StatusOK {
		t.Fatalf("publish draft status=%d body=%s", published.Code, published.Body.String())
	}
	if publishedDraft.Status != "published" || publishedDraft.PublishedItemID != "resale-item-1" ||
		publishedDraft.PublishedItemURL != "https://example.invalid/item/resale-item-1" {
		t.Fatalf("草稿发布结果不符合预期: %+v", publishedDraft)
	}
	// 已上架草稿必须锁定：再次编辑与删除都要返回 409，不能改写已发布内容。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPut, draftPath, []byte(updatedBody)); rec.Code != http.StatusConflict {
		t.Fatalf("编辑已上架草稿 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodDelete, draftPath, nil); rec.Code != http.StatusConflict {
		t.Fatalf("删除已上架草稿 status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 缺少二次确认时应用层必须拒绝执行：下架会真实改变平台在售状态，因此不允许隐式触发，
	// 且这次拒绝必须发生在任何平台请求之前——发出去再拒绝等于让使用者在不知情时改动平台状态。
	// unconfirmed 保存缺少二次确认时的下架响应。
	unconfirmed := resaleRequest(t, handler, session, http.MethodPost, draftPath+"/delist", []byte(`{"confirm":false}`))
	if unconfirmed.Code != http.StatusBadRequest || !strings.Contains(unconfirmed.Body.String(), "下架必须二次确认") {
		t.Fatalf("缺少二次确认必须返回 400: status=%d body=%s", unconfirmed.Code, unconfirmed.Body.String())
	}
	if stub.downShelfCalls != 0 {
		t.Fatalf("缺少二次确认时不得发起平台下架请求: calls=%d", stub.downShelfCalls)
	}

	// 二次确认后的下架必须恰好对应一次平台请求，并在同一个响应里给出可核对的下架事实。
	// delisted 保存下架响应。
	delisted := resaleRequest(t, handler, session, http.MethodPost, draftPath+"/delist", []byte(`{"confirm":true}`))
	// delistedDraft 保存下架后的草稿。
	var delistedDraft resaleDraftResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(delisted.Body.Bytes(), &delistedDraft); err != nil || delisted.Code != http.StatusOK {
		t.Fatalf("delist draft status=%d body=%s", delisted.Code, delisted.Body.String())
	}
	if delistedDraft.Status != "delisted" || delistedDraft.DelistedAt <= 0 || delistedDraft.PublishedItemID != "resale-item-1" {
		t.Fatalf("草稿下架结果不符合预期: %+v", delistedDraft)
	}
	if stub.downShelfCalls != 1 {
		t.Fatalf("一次下架操作必须恰好对应一次平台请求: calls=%d", stub.downShelfCalls)
	}

	// 下架必须把采购单置为已放弃，同时保留全部已发生事实：压货时长复盘与发货单号门禁仍然依赖它们，
	// 清空上架时间或上架商品标识会让「这件货曾经上架过」这段历史无法复核。
	// purchaseAfter 保存下架后的采购单响应。
	purchaseAfter := resaleRequest(t, handler, session, http.MethodGet, purchasePath, nil)
	// abandonedPurchase 保存下架后的采购单。
	var abandonedPurchase resalePurchaseResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(purchaseAfter.Body.Bytes(), &abandonedPurchase); err != nil || purchaseAfter.Code != http.StatusOK {
		t.Fatalf("get purchase after delist status=%d body=%s", purchaseAfter.Code, purchaseAfter.Body.String())
	}
	if abandonedPurchase.Status != "abandoned" || abandonedPurchase.ListedItemID != "resale-item-1" ||
		abandonedPurchase.ListedCookieID != "acc1" || abandonedPurchase.ListedAt <= 0 {
		t.Fatalf("下架后的采购单必须已放弃且保留上架事实: %+v", abandonedPurchase)
	}

	// 已下架草稿必须锁定：重复下架返回 409，且不得再发出第二次平台请求。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPost, draftPath+"/delist", []byte(`{"confirm":true}`)); rec.Code != http.StatusConflict {
		t.Fatalf("重复下架必须返回 409: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if stub.downShelfCalls != 1 {
		t.Fatalf("重复下架不得再发起平台请求: calls=%d", stub.downShelfCalls)
	}

	// 草稿生成不校验采购单状态：同一采购单在首次上架后仍可再生成草稿，用于换账号或改价后重新上架。
	// secondCreated 保存第二个草稿的创建响应。
	secondCreated := resaleRequest(t, handler, session, http.MethodPost, purchasePath+"/drafts", []byte(draftBody))
	// secondDraft 保存第二个草稿。
	var secondDraft resaleDraftResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(secondCreated.Body.Bytes(), &secondDraft); err != nil || secondCreated.Code != http.StatusCreated ||
		secondDraft.ID == 0 || secondDraft.ID == draft.ID {
		t.Fatalf("create second draft status=%d body=%s", secondCreated.Code, secondCreated.Body.String())
	}
	// secondDraftPath 是第二个草稿的路径。
	secondDraftPath := "/api/v1/resale/drafts/" + itoa(secondDraft.ID)
	// 删除可编辑草稿必须返回成功标记，而不是空响应体。
	// deleted 保存草稿删除响应。
	deleted := resaleRequest(t, handler, session, http.MethodDelete, secondDraftPath, nil)
	if deleted.Code != http.StatusOK || !strings.Contains(deleted.Body.String(), `"success":true`) {
		t.Fatalf("delete draft status=%d body=%s", deleted.Code, deleted.Body.String())
	}
	// 删除后不得再读到该草稿：重复读取必须返回 404 而不是静默成功。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodGet, secondDraftPath, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("删除后读取草稿 status=%d body=%s", rec.Code, rec.Body.String())
	}
}

// stubDraftPublishDownShelfMTop 是同时具备草稿发布与单件下架能力的平台替身。
//
// 内嵌既有发布替身是为了原样继承 BeforePublish 闸门与发布返回，不复制第二份发布逻辑；
// 下架能力刻意不加进 mtop.Client 接口，因此必须单独实现 DownShelfItem 才能通过适配器的类型断言，
// 否则适配器会把成功路径判成「当前平台客户端不支持单件商品下架」并对外返回 502。
type stubDraftPublishDownShelfMTop struct {
	// stubPublishMTop 提供发布能力与 mtop.Client 的其余方法。
	*stubPublishMTop
	// downShelf 返回一次下架调用的结果；nil 结果表示平台已确认商品不再在售。
	downShelf func(context.Context, string, string) (*mtop.ItemDownShelfResult, error)
	// downShelfCalls 记录下架方法被调用的次数；一次用户操作必须恰好对应一次平台请求。
	downShelfCalls int
}

// DownShelfItem 记录调用次数并返回下架替身结果。
// cookiesStr 只在适配器与平台之间流转，禁止写入日志、错误或断言消息。
func (s *stubDraftPublishDownShelfMTop) DownShelfItem(ctx context.Context, cookiesStr, itemID string) (*mtop.ItemDownShelfResult, error) {
	s.downShelfCalls++
	return s.downShelf(ctx, cookiesStr, itemID)
}
