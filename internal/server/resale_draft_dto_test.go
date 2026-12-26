package server

import (
	"encoding/json"
	"strings"
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
)

// TestNewResaleDraftResponseNormalizesNilImages 验证零值草稿转换出的实拍图集合不是 null。
//
// OpenAPI 把 image_ids 定为 array：输出 null 会让前端渲染实拍图列表与契约校验同时失败，
// 因此「尚未上传实拍图」也必须归一化为空数组。
func TestNewResaleDraftResponseNormalizesNilImages(t *testing.T) {
	// response 是零值草稿转换出的响应 DTO。
	response := newResaleDraftResponse(resaleapp.Draft{})
	if response.ImageIDs == nil || len(response.ImageIDs) != 0 {
		t.Fatalf("零值草稿的实拍图集合必须是空数组而不是 null: %#v", response.ImageIDs)
	}
	if response.Location != nil {
		t.Fatalf("零值草稿不得伪造发货地: %+v", response.Location)
	}
	// 0 表示「从未下架」这一事实而不是 1970 年：前端按 0 隐藏下架时间，输出别的时间会让使用者误读。
	if response.DelistedAt != 0 {
		t.Fatalf("零值草稿的下架时间必须为 0: %+v", response)
	}
}

// TestNewResaleDraftResponseFormatsMoneyAndKeepsFacts 验证金额按分转元、其余字段原样转换。
//
// 金额一律输出两位小数的元文本：空串会让前端把「金额为零」误当成未知字段而跳过展示，
// 负数必须保留负号（筛选留痕里的负金额靠它表达「不可出价」）。
func TestNewResaleDraftResponseFormatsMoneyAndKeepsFacts(t *testing.T) {
	// draft 是带完整字段的草稿；金额覆盖整数分、零与负数三种形态。
	draft := resaleapp.Draft{
		ID: 5, PurchaseID: 3, ListedCookieID: "acc1", Title: "二手显示器", Description: "屏幕无划痕",
		PriceCents: 16900, OriginalPriceCents: 0, Quantity: 1, PostageMode: "fixed", PostageCents: 12,
		CatID: "cat-1", CatName: "数码", ChannelCatID: "chan-1", TBCatID: "tb-1",
		ImageIDs: []int64{31, 32}, Status: "published",
		PublishedItemID: "item-9", PublishedItemURL: "https://example.invalid/item-9",
		CreatedAtUnix: 1700000000, UpdatedAtUnix: 1700000002, DelistedAtUnix: 1700000400,
	}
	// response 是该草稿转换出的响应 DTO。
	response := newResaleDraftResponse(draft)
	if response.Price != "169.00" || response.OriginalPrice != "0.00" || response.Postage != "0.12" {
		t.Fatalf("金额必须按分转元并保留两位小数: price=%q original=%q postage=%q",
			response.Price, response.OriginalPrice, response.Postage)
	}
	if response.ID != 5 || response.PurchaseID != 3 || response.ListedCookieID != "acc1" {
		t.Fatalf("主键、归属采购单与上架账号必须原样保留: %+v", response)
	}
	if response.Title != "二手显示器" || response.Description != "屏幕无划痕" || response.Quantity != 1 || response.PostageMode != "fixed" {
		t.Fatalf("文案、库存与邮费模式必须原样保留: %+v", response)
	}
	if response.CatID != "cat-1" || response.CatName != "数码" || response.ChannelCatID != "chan-1" || response.TBCatID != "tb-1" {
		t.Fatalf("类目四字段必须原样保留: %+v", response)
	}
	if len(response.ImageIDs) != 2 || response.ImageIDs[0] != 31 || response.ImageIDs[1] != 32 {
		t.Fatalf("实拍图主键必须按原顺序保留: %#v", response.ImageIDs)
	}
	if response.Status != "published" || response.PublishedItemID != "item-9" ||
		response.PublishedItemURL != "https://example.invalid/item-9" {
		t.Fatalf("状态与发布结果必须原样保留: %+v", response)
	}
	if response.CreatedAt != 1700000000 || response.UpdatedAt != 1700000002 {
		t.Fatalf("创建与更新时间必须原样保留: %+v", response)
	}
	// 下架时间只由下架成功路径写入，转换层不得把它当作可推导字段重新计算或归零。
	if response.DelistedAt != 1700000400 {
		t.Fatalf("下架时间必须原样保留: %+v", response)
	}
}

// TestNewResaleDraftResponseFormatsNegativeMoney 验证负金额输出保留负号且不进位。
//
// 负金额只会出现在内部核算路径（底价反解失败时的留痕），一旦格式化把负号吞掉，
// 使用者会把「无法覆盖成本」误读成「可以零元买入」。
func TestNewResaleDraftResponseFormatsNegativeMoney(t *testing.T) {
	// response 是负金额草稿转换出的响应 DTO。
	response := newResaleDraftResponse(resaleapp.Draft{PriceCents: -1500})
	if response.Price != "-15.00" {
		t.Fatalf("负金额必须保留负号: %q", response.Price)
	}
}

// TestNewResaleDraftLocationResponseReturnsNilForMissingLocation 验证应用层发货地为 nil 时响应发货地保持 nil。
//
// 输出 null 而不是伪造一个全空发货地：全空发货地在前端会被渲染成「已选择发货地」，
// 使用者到发布时才被拒绝，而真正原因是他从没选过发货地。
func TestNewResaleDraftLocationResponseReturnsNilForMissingLocation(t *testing.T) {
	// location 是 nil 应用层发货地转换出的响应发货地；未选择发货地时必须保持 nil。
	if location := newResaleDraftLocationResponse(nil); location != nil {
		t.Fatalf("缺失发货地必须返回 nil: %+v", location)
	}
}

// TestNewResaleDraftLocationResponseKeepsEightFields 验证八字段发货地完整转换。
//
// 发货地是平台实物发布的硬性要求：任一字段丢失都会让发布时的校验与使用者在前端看到的位置不一致。
func TestNewResaleDraftLocationResponseKeepsEightFields(t *testing.T) {
	// location 是应用层八字段发货地；经纬度用非整数以验证不被取整。
	location := &resaleapp.DraftLocation{
		Area: "西湖区", City: "杭州市", DivisionID: "330106",
		Longitude: 120.1551, Latitude: 30.2741,
		POIID: "poi-1", POIName: "某小区", Province: "浙江省",
	}
	// response 是转换出的响应发货地。
	response := newResaleDraftLocationResponse(location)
	if response == nil {
		t.Fatal("已填发货地必须转换出非 nil 响应")
	}
	if response.Area != "西湖区" || response.City != "杭州市" || response.Province != "浙江省" || response.DivisionID != "330106" {
		t.Fatalf("行政区划字段必须原样保留: %+v", response)
	}
	if response.Longitude != 120.1551 || response.Latitude != 30.2741 {
		t.Fatalf("经纬度必须原样保留: %+v", response)
	}
	if response.POIID != "poi-1" || response.POIName != "某小区" {
		t.Fatalf("兴趣点字段必须原样保留: %+v", response)
	}
}

// TestNewResaleDraftResponsesReturnsEmptyArray 验证空输入与 nil 输入都返回非 nil 的空切片。
//
// 列表端点在「还没有任何草稿」时必须输出 []：输出 null 会被前端当成读取失败。
func TestNewResaleDraftResponsesReturnsEmptyArray(t *testing.T) {
	// fromNil 是 nil 输入转换出的响应切片。
	fromNil := newResaleDraftResponses(nil)
	if fromNil == nil || len(fromNil) != 0 {
		t.Fatalf("nil 输入必须返回非 nil 空数组: %#v", fromNil)
	}
	// fromEmpty 是空切片输入转换出的响应切片。
	fromEmpty := newResaleDraftResponses([]resaleapp.Draft{})
	if fromEmpty == nil || len(fromEmpty) != 0 {
		t.Fatalf("空切片输入必须返回非 nil 空数组: %#v", fromEmpty)
	}
}

// TestNewResaleDraftResponsesPreservesOrder 验证多条草稿按入参顺序转换且逐条归一化。
//
// 存储层按创建时间倒序返回，转换层重排会让使用者看到的草稿顺序与存储顺序不一致。
func TestNewResaleDraftResponsesPreservesOrder(t *testing.T) {
	// drafts 是按存储层顺序排列的两条草稿；第一条故意不带实拍图与发货地。
	drafts := []resaleapp.Draft{
		{ID: 8, Title: "较新的草稿"},
		{ID: 2, Title: "较旧的草稿", ImageIDs: []int64{41}, Location: &resaleapp.DraftLocation{City: "杭州市"}},
	}
	// responses 是转换出的响应切片。
	responses := newResaleDraftResponses(drafts)
	if len(responses) != 2 || responses[0].ID != 8 || responses[1].ID != 2 {
		t.Fatalf("草稿必须按入参顺序转换: %+v", responses)
	}
	if responses[0].ImageIDs == nil || len(responses[0].ImageIDs) != 0 || responses[0].Location != nil {
		t.Fatalf("未附图、未选发货地的草稿也必须归一化: %+v", responses[0])
	}
	if len(responses[1].ImageIDs) != 1 || responses[1].ImageIDs[0] != 41 || responses[1].Location == nil ||
		responses[1].Location.City != "杭州市" {
		t.Fatalf("已附图、已选发货地的草稿必须完整保留: %+v", responses[1])
	}
}

// TestResaleDraftRequestToDraftParsesMoney 验证三个金额字段按元解析为分，空串按零处理。
//
// 空串按零是刻意行为：原价与邮费允许留空表示「不展示原价」「包邮」，只有售价由应用层要求大于零。
func TestResaleDraftRequestToDraftParsesMoney(t *testing.T) {
	// req 是带三种金额形态的草稿请求：两位小数、整数元与空串。
	req := resaleDraftRequest{Price: "169.05", OriginalPrice: "200", Postage: ""}
	// draft、convertErr 保存转换结果与金额解析失败原因。
	draft, convertErr := req.toDraft(9, 4)
	if convertErr != nil {
		t.Fatalf("合法金额不得转换失败: %v", convertErr)
	}
	if draft.PriceCents != 16905 || draft.OriginalPriceCents != 20000 || draft.PostageCents != 0 {
		t.Fatalf("金额必须按元解析为分: price=%d original=%d postage=%d",
			draft.PriceCents, draft.OriginalPriceCents, draft.PostageCents)
	}
	if draft.UserID != 9 || draft.PurchaseID != 4 {
		t.Fatalf("归属用户与采购单主键必须来自 handler 参数: %+v", draft)
	}
}

// TestResaleDraftRequestToDraftRejectsMalformedMoney 验证任一金额字段格式错误都整体拒绝且给出可展示文案。
//
// 三个金额必须整体解析：只解析成功的那部分会让应用层拿到「售价合法、邮费为零」的半成品草稿，
// 使用者以为邮费没填，实际是格式写错了。
func TestResaleDraftRequestToDraftRejectsMalformedMoney(t *testing.T) {
	// cases 保存每个金额字段的非法取值与是否带货币符号前缀。
	cases := []struct {
		// name 是当前用例名称。
		name string
		// req 是当前待转换的草稿请求。
		req resaleDraftRequest
	}{
		{name: "price 非数字", req: resaleDraftRequest{Price: "abc"}},
		{name: "price 多小数点", req: resaleDraftRequest{Price: "1.2.3"}},
		{name: "price 三位小数", req: resaleDraftRequest{Price: "1.234"}},
		{name: "original_price 非数字", req: resaleDraftRequest{Price: "10.00", OriginalPrice: "abc"}},
		{name: "postage 非数字", req: resaleDraftRequest{Price: "10.00", Postage: "abc"}},
	}
	// current 是当前待验证的金额格式用例。
	for _, current := range cases {
		t.Run(current.name, func(t *testing.T) {
			// draft、convertErr 保存转换结果与失败原因。
			draft, convertErr := current.req.toDraft(1, 1)
			if convertErr == nil || convertErr.Error() != "金额格式错误" {
				t.Fatalf("非法金额必须返回固定文案: draft=%+v err=%v", draft, convertErr)
			}
			if draft.UserID != 0 || draft.PurchaseID != 0 || draft.PriceCents != 0 {
				t.Fatalf("转换失败时不得返回半成品草稿: %+v", draft)
			}
		})
	}
}

// TestResaleDraftRequestToDraftKeepsCurrencyPrefixAndSign 验证带货币符号与正负号的金额按平台展示形态解析。
//
// 售价常被使用者从商品页原样粘贴（带 ¥ 或 ￥）；解析失败会让他们以为价格本身不合法。
func TestResaleDraftRequestToDraftKeepsCurrencyPrefixAndSign(t *testing.T) {
	// req 是带货币符号的草稿请求。
	req := resaleDraftRequest{Price: "¥169.00", OriginalPrice: "￥200.00", Postage: "-1.00"}
	// draft、convertErr 保存转换结果与失败原因。
	draft, convertErr := req.toDraft(1, 1)
	if convertErr != nil {
		t.Fatalf("带货币符号的金额必须可解析: %v", convertErr)
	}
	if draft.PriceCents != 16900 || draft.OriginalPriceCents != 20000 || draft.PostageCents != -100 {
		t.Fatalf("货币符号与正负号必须被正确处理: price=%d original=%d postage=%d",
			draft.PriceCents, draft.OriginalPriceCents, draft.PostageCents)
	}
}

// TestResaleDraftRequestToDraftDoesNotValidateBusinessRules 验证转换层不做任何业务校验。
//
// 标题长度、类目齐全、邮费模式与发货地合法性全部交给应用层：传输层提前拒绝会让应用层被单独调用时
// （兜底任务、未来的非 HTTP 入口）失去同一套约束，也会让错误文案在两条路径上不一致。
func TestResaleDraftRequestToDraftDoesNotValidateBusinessRules(t *testing.T) {
	// req 是刻意违反多条业务规则的草稿请求：超长标题、非法邮费模式、库存超限、类目缺失、非法主键。
	req := resaleDraftRequest{
		Title: strings.Repeat("长", 300), Description: "描述", Price: "10.00",
		Quantity: 99, PostageMode: "invalid", Postage: "5.00",
		CatID: "", CatName: "", ChannelCatID: "", TBCatID: "",
		ImageIDs: []int64{0, -1},
		Location: &resaleDraftLocationRequest{DivisionID: "", Province: "", City: "", Longitude: 999, Latitude: -999},
	}
	// draft、convertErr 保存转换结果与失败原因。
	draft, convertErr := req.toDraft(1, 1)
	if convertErr != nil {
		t.Fatalf("转换层不得做业务校验: %v", convertErr)
	}
	if len([]rune(draft.Title)) != 300 || draft.Quantity != 99 || draft.PostageMode != "invalid" {
		t.Fatalf("超长标题、超限库存与非法邮费模式必须原样交给应用层: %+v", draft)
	}
	if draft.CatID != "" || draft.CatName != "" || draft.ChannelCatID != "" {
		t.Fatalf("缺失类目必须原样交给应用层: %+v", draft)
	}
	if len(draft.ImageIDs) != 2 || draft.ImageIDs[0] != 0 || draft.ImageIDs[1] != -1 {
		t.Fatalf("非法图片主键必须原样交给应用层: %#v", draft.ImageIDs)
	}
	if draft.Location == nil || draft.Location.Longitude != 999 || draft.Location.Latitude != -999 {
		t.Fatalf("非法发货地必须原样交给应用层: %+v", draft.Location)
	}
	// 主键、状态与时间戳都是服务端事实，转换层不得凭空产生。
	if draft.ID != 0 || draft.Status != "" || draft.CreatedAtUnix != 0 || draft.UpdatedAtUnix != 0 ||
		draft.PublishedItemID != "" || draft.PublishedItemURL != "" {
		t.Fatalf("转换层不得生成主键、状态、时间戳或发布结果: %+v", draft)
	}
}

// TestResaleDraftLocationRequestToDraftLocationHandlesNil 验证 nil 请求发货地返回 nil 而不是全空发货地。
//
// 「尚未选择」与「选了但字段全空」在应用层校验与发布门禁中的语义不同：
// 前者是「还没选」，后者会被当成一条填坏的发货地去校验，报出的错误文案完全不同。
func TestResaleDraftLocationRequestToDraftLocationHandlesNil(t *testing.T) {
	// missing 是 nil 请求发货地，代表使用者从未选择过发货地。
	var missing *resaleDraftLocationRequest
	// empty 是字段全空的请求发货地，代表使用者选了发货地但一个字段都没填。
	empty := &resaleDraftLocationRequest{}
	// location 是 nil 请求发货地转换出的应用层发货地；未选择必须保持 nil 以便与「填坏」区分。
	if location := missing.toDraftLocation(); location != nil {
		t.Fatalf("nil 请求发货地必须返回 nil: %+v", location)
	}
	// emptyLocation 是字段全空转换出的应用发货地。
	emptyLocation := empty.toDraftLocation()
	if emptyLocation == nil {
		t.Fatal("字段全空的请求发货地必须转换成非 nil 的全空发货地")
	}
	if emptyLocation.DivisionID != "" || emptyLocation.Province != "" || emptyLocation.City != "" ||
		emptyLocation.Longitude != 0 || emptyLocation.Latitude != 0 {
		t.Fatalf("全空发货地不得被转换层补值: %+v", emptyLocation)
	}
}

// TestResaleDraftLocationRequestToDraftLocationKeepsEightFields 验证请求发货地八字段直通。
func TestResaleDraftLocationRequestToDraftLocationKeepsEightFields(t *testing.T) {
	// req 是带完整八字段的请求发货地。
	req := &resaleDraftLocationRequest{
		Area: "西湖区", City: "杭州市", DivisionID: "330106",
		Longitude: 120.1551, Latitude: 30.2741,
		POIID: "poi-1", POIName: "某小区", Province: "浙江省",
	}
	// location 是转换出的应用发货地。
	location := req.toDraftLocation()
	if location == nil {
		t.Fatal("已填请求发货地必须转换成非 nil 应用发货地")
	}
	if location.Area != "西湖区" || location.City != "杭州市" || location.Province != "浙江省" || location.DivisionID != "330106" {
		t.Fatalf("行政区划字段必须原样保留: %+v", location)
	}
	if location.Longitude != 120.1551 || location.Latitude != 30.2741 {
		t.Fatalf("经纬度必须原样保留: %+v", location)
	}
	if location.POIID != "poi-1" || location.POIName != "某小区" {
		t.Fatalf("兴趣点字段必须原样保留: %+v", location)
	}
}

// TestResaleDraftResponseLocationSerializesAsNull 验证缺失发货地在 JSON 中输出 null 而不是全空对象。
//
// 这是响应契约的直接断言：OpenAPI 把 location 定为 nullable，只有真正的 null 才符合契约；
// 输出全空对象既违反契约，也会让前端误判为「已选择发货地」。
func TestResaleDraftResponseLocationSerializesAsNull(t *testing.T) {
	// response 是零值草稿转换出的响应 DTO。
	response := newResaleDraftResponse(resaleapp.Draft{})
	// encoded、encodeErr 保存 JSON 编码结果与失败原因。
	encoded, encodeErr := json.Marshal(response)
	if encodeErr != nil {
		t.Fatalf("响应 DTO 必须可编码: %v", encodeErr)
	}
	if !strings.Contains(string(encoded), `"location":null`) {
		t.Fatalf("缺失发货地必须输出 null: %s", encoded)
	}
	if !strings.Contains(string(encoded), `"image_ids":[]`) {
		t.Fatalf("未附图必须输出空数组: %s", encoded)
	}
}
