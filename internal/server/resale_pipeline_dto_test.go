package server

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
)

// TestNonNilStringsNormalizesNil 验证关键词表归一化只补 nil、不改已有内容。
//
// OpenAPI 把四张筛选关键词表都定为 array：一旦输出 null，前端渲染与契约校验会同时失败。
// 归一化必须只把 nil 变成空数组，绝不能去重、排序或丢项——关键词表的顺序与内容是使用者设好的护栏。
func TestNonNilStringsNormalizesNil(t *testing.T) {
	// cases 是「名称、输入、期望长度」组合，覆盖 nil、空切片与有值三种输入。
	cases := []struct {
		// name 是子测试名称。
		name string
		// values 是待归一化的关键词表输入。
		values []string
		// wantLen 是归一化后期望的元素个数。
		wantLen int
	}{
		{name: "nil 归一化为空数组", values: nil, wantLen: 0},
		{name: "空切片保持空数组", values: []string{}, wantLen: 0},
		{name: "有值时原样保留", values: []string{"手机数码", "电脑整机", "手机数码"}, wantLen: 3},
	}
	// testCase 是当前遍历的输入组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// got 是归一化后的关键词表。
			got := nonNilStrings(testCase.values)
			if got == nil {
				t.Fatal("归一化结果不得为 nil：输出 null 会违反 OpenAPI array 契约")
			}
			if len(got) != testCase.wantLen {
				t.Fatalf("归一化不得增删元素: got=%#v wantLen=%d", got, testCase.wantLen)
			}
		})
	}
	// 顺序与重复项必须原样保留：归一化只负责补 nil，不承担任何去重或排序职责。
	// kept 是有值输入归一化后的结果。
	kept := nonNilStrings([]string{"手机数码", "电脑整机", "手机数码"})
	if kept[0] != "手机数码" || kept[1] != "电脑整机" || kept[2] != "手机数码" {
		t.Fatalf("归一化不得改变顺序或去重: %#v", kept)
	}
}

// TestNewResaleCostSettingsResponseNormalizesNilTables 验证从未保存过的成本参数响应里四张筛选表都是空数组。
//
// 四张表在库里可能是 NULL 或空串，解码后是 nil；响应必须补成 []，
// 否则前端会把 null 当成「规则加载失败」，而实际语义是「不限制」。
func TestNewResaleCostSettingsResponseNormalizesNilTables(t *testing.T) {
	// response 是零值成本参数转换出的响应 DTO。
	response := newResaleCostSettingsResponse(resaleapp.CostSettings{})
	if response.AllowedCategories == nil || response.BannedBrandKeywords == nil ||
		response.RequireQualified == nil || response.VirtualKeywords == nil {
		t.Fatalf("四张筛选表都必须是空数组而不是 null: %+v", response)
	}
	// 两个新增金额必须输出 "0.00"：空串会让前端把「不限制」误当成未知字段而跳过展示。
	if response.MaxBuyPrice != "0.00" || response.MinProfit != "0.00" {
		t.Fatalf("零值买入上限与最低毛利必须输出 0.00: max=%q min=%q", response.MaxBuyPrice, response.MinProfit)
	}
	// encoded、encodeErr 保存 JSON 编码结果与编码失败原因；这里直接断言响应文本形状。
	encoded, encodeErr := json.Marshal(response)
	if encodeErr != nil {
		t.Fatalf("响应 DTO 必须可编码: %v", encodeErr)
	}
	if strings.Contains(string(encoded), "null") {
		t.Fatalf("响应里不得出现 null: %s", encoded)
	}
}

// TestNewResaleCostSettingsResponseKeepsScreeningRules 验证四张筛选表与两个新增金额逐字段保真。
//
// 这六项是四层筛选的全部使用者护栏：白名单决定能买什么类目、黑名单与需资质决定不能买什么、
// 虚拟商品表决定哪些商品根本不该碰、买入上限与最低毛利决定价格边界。响应丢任何一项都会让使用者误判护栏已生效。
func TestNewResaleCostSettingsResponseKeepsScreeningRules(t *testing.T) {
	// settings 是六项筛选规则全部有值的成本参数。
	settings := resaleapp.CostSettings{
		UserID: 7, PlatformFeeBps: 100, ReturnLossBps: 200,
		DefaultSellShippingCents: 1000, DefaultTargetProfitCents: 2000, PressureDays: 30,
		AllowedCategories:   []string{"手机数码", "电脑整机"},
		BannedBrandKeywords: []string{"高仿", "组装"},
		RequireQualified:    []string{"医疗器械", "食品"},
		VirtualKeywords:     []string{"代充", "点卡"},
		MaxBuyPriceCents:    50000,
		MinProfitCents:      3000,
		UpdatedAtUnix:       1700000000,
	}
	// response 是该成本参数转换出的响应 DTO。
	response := newResaleCostSettingsResponse(settings)
	if response.PlatformFeeBps != 100 || response.ReturnLossBps != 200 || response.PressureDays != 30 {
		t.Fatalf("费率与压货天数必须原样保留: %+v", response)
	}
	if response.DefaultSellShipping != "10.00" || response.DefaultTargetProfit != "20.00" {
		t.Fatalf("默认运费与目标毛利必须按分转元: shipping=%q profit=%q",
			response.DefaultSellShipping, response.DefaultTargetProfit)
	}
	if response.MaxBuyPrice != "500.00" || response.MinProfit != "30.00" {
		t.Fatalf("买入上限与最低毛利必须按分转元: max=%q min=%q", response.MaxBuyPrice, response.MinProfit)
	}
	// 四张表必须按原顺序逐条保留，顺序变化会让使用者核对护栏时对不上号。
	if len(response.AllowedCategories) != 2 || response.AllowedCategories[0] != "手机数码" || response.AllowedCategories[1] != "电脑整机" {
		t.Fatalf("类目白名单必须按原顺序保留: %#v", response.AllowedCategories)
	}
	if len(response.BannedBrandKeywords) != 2 || response.BannedBrandKeywords[0] != "高仿" {
		t.Fatalf("品牌黑名单必须按原顺序保留: %#v", response.BannedBrandKeywords)
	}
	if len(response.RequireQualified) != 2 || response.RequireQualified[0] != "医疗器械" {
		t.Fatalf("需资质关键词必须按原顺序保留: %#v", response.RequireQualified)
	}
	if len(response.VirtualKeywords) != 2 || response.VirtualKeywords[0] != "代充" {
		t.Fatalf("虚拟商品关键词必须按原顺序保留: %#v", response.VirtualKeywords)
	}
	if response.UpdatedAt != 1700000000 {
		t.Fatalf("更新时间必须原样保留: %d", response.UpdatedAt)
	}
}

// TestResaleCostSettingsRequestToCostSettingsParsesScreeningFields 验证保存请求里六项筛选规则正确转换。
//
// 金额在传输层是元文本、在应用层是分整数：买入上限与最低毛利必须在这里完成换算，
// 换算错了会让护栏差 100 倍地生效或失效。四张表原样透传，条数与长度校验只由应用层负责。
func TestResaleCostSettingsRequestToCostSettingsParsesScreeningFields(t *testing.T) {
	// req 是六项筛选规则全部有值的保存请求。
	req := resaleCostSettingsRequest{
		PlatformFeeBps: 150, ReturnLossBps: 250,
		DefaultSellShipping: "12.50", DefaultTargetProfit: "35.00", PressureDays: 14,
		AllowedCategories:   []string{"手机数码"},
		BannedBrandKeywords: []string{"高仿"},
		RequireQualified:    []string{"医疗器械"},
		VirtualKeywords:     []string{"代充"},
		MaxBuyPrice:         "500.00",
		MinProfit:           "30.00",
	}
	// settings、convertErr 保存转换结果与失败原因。
	settings, convertErr := req.toCostSettings(42)
	if convertErr != nil {
		t.Fatalf("转换不得失败: %v", convertErr)
	}
	// 归属用户必须来自入参而不是请求体：请求体不接受 user_id，越权只能靠会话决定。
	if settings.UserID != 42 {
		t.Fatalf("归属用户必须由会话决定: %d", settings.UserID)
	}
	if settings.PlatformFeeBps != 150 || settings.ReturnLossBps != 250 || settings.PressureDays != 14 {
		t.Fatalf("费率与压货天数必须原样保留: %+v", settings)
	}
	if settings.DefaultSellShippingCents != 1250 || settings.DefaultTargetProfitCents != 3500 {
		t.Fatalf("默认运费与目标毛利必须按元转分: shipping=%d profit=%d",
			settings.DefaultSellShippingCents, settings.DefaultTargetProfitCents)
	}
	if settings.MaxBuyPriceCents != 50000 || settings.MinProfitCents != 3000 {
		t.Fatalf("买入上限与最低毛利必须按元转分: max=%d min=%d",
			settings.MaxBuyPriceCents, settings.MinProfitCents)
	}
	if len(settings.AllowedCategories) != 1 || settings.AllowedCategories[0] != "手机数码" ||
		len(settings.BannedBrandKeywords) != 1 || len(settings.RequireQualified) != 1 || len(settings.VirtualKeywords) != 1 {
		t.Fatalf("四张筛选表必须原样透传: %+v", settings)
	}
	// 更新时间是服务端事实：转换层不得凭空产生，否则调用方能伪造「刚保存过」的时间戳。
	if settings.UpdatedAtUnix != 0 {
		t.Fatalf("转换层不得生成更新时间: %d", settings.UpdatedAtUnix)
	}
}

// TestResaleCostSettingsRequestToCostSettingsTreatsEmptyScreeningMoneyAsUnlimited 验证空串金额落成 0 而不是报错。
//
// 买入上限与最低毛利的 0 在应用层表示「不限制」：使用者没填就是不想设这道护栏，
// 把空串当成格式错误会让「不限制」这个合法选择无法表达。
func TestResaleCostSettingsRequestToCostSettingsTreatsEmptyScreeningMoneyAsUnlimited(t *testing.T) {
	// req 是只填费率、两个新增金额留空的保存请求。
	req := resaleCostSettingsRequest{PlatformFeeBps: 100, DefaultSellShipping: "", DefaultTargetProfit: "", MaxBuyPrice: "", MinProfit: ""}
	// settings、convertErr 保存转换结果与失败原因。
	settings, convertErr := req.toCostSettings(1)
	if convertErr != nil {
		t.Fatalf("空串金额必须被接受为不限制: %v", convertErr)
	}
	if settings.MaxBuyPriceCents != 0 || settings.MinProfitCents != 0 ||
		settings.DefaultSellShippingCents != 0 || settings.DefaultTargetProfitCents != 0 {
		t.Fatalf("空串金额必须落成 0: %+v", settings)
	}
}

// TestResaleCostSettingsRequestToCostSettingsRejectsMalformedScreeningMoney 验证两个新增金额格式错误时整次转换失败。
//
// 金额解析失败必须整次拒绝而不是只跳过该字段：部分写入会让使用者以为护栏已生效，实际没有。
func TestResaleCostSettingsRequestToCostSettingsRejectsMalformedScreeningMoney(t *testing.T) {
	// cases 是「名称、买入上限、最低毛利」组合；每一行都只有一项金额是坏值。
	cases := []struct {
		// name 是子测试名称。
		name string
		// maxBuyPrice 是请求里的买入上限文本。
		maxBuyPrice string
		// minProfit 是请求里的最低毛利文本。
		minProfit string
	}{
		{name: "买入上限不是数字", maxBuyPrice: "abc", minProfit: "30.00"},
		{name: "买入上限三位小数", maxBuyPrice: "1.234", minProfit: "30.00"},
		{name: "最低毛利不是数字", maxBuyPrice: "500.00", minProfit: "abc"},
		{name: "最低毛利三位小数", maxBuyPrice: "500.00", minProfit: "1.234"},
	}
	// testCase 是当前遍历的坏值组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// req 是本次待转换的保存请求；其余字段固定合法，以便确认失败只由坏金额引起。
			req := resaleCostSettingsRequest{
				PlatformFeeBps: 100, DefaultSellShipping: "10.00", DefaultTargetProfit: "20.00",
				MaxBuyPrice: testCase.maxBuyPrice, MinProfit: testCase.minProfit,
			}
			// settings、convertErr 保存转换结果与失败原因。
			settings, convertErr := req.toCostSettings(1)
			if convertErr == nil {
				t.Fatalf("坏金额必须整次拒绝: %+v", settings)
			}
			if convertErr.Error() != "金额格式错误" {
				t.Fatalf("金额错误文案必须统一: %v", convertErr)
			}
			// 失败时不得返回半构造的参数对象，避免调用方误用。
			if !reflect.DeepEqual(settings, resaleapp.CostSettings{}) {
				t.Fatalf("转换失败时不得返回半构造参数: %+v", settings)
			}
		})
	}
}

// TestResalePurchaseFromCandidateRequestToPurchaseOverridesEmptyBody 验证空请求体被转换成全零覆盖值。
//
// 空体是「直接转采购」这一最常见路径的默认输入：应用层据此判定全部采用候选解析结果的预填值。
// 转换层不得把空体当成错误，也不得凭空补任何字段。
func TestResalePurchaseFromCandidateRequestToPurchaseOverridesEmptyBody(t *testing.T) {
	// overrides、convertErr 保存零值请求转换出的覆盖值与失败原因。
	overrides, convertErr := resalePurchaseFromCandidateRequest{}.toPurchaseOverrides()
	if convertErr != nil {
		t.Fatalf("空请求体必须被接受: %v", convertErr)
	}
	if overrides != (resaleapp.Purchase{}) {
		t.Fatalf("空请求体必须转换成全零覆盖值: %+v", overrides)
	}
}

// TestResalePurchaseFromCandidateRequestToPurchaseOverridesKeepsOnlyEditableFields 验证覆盖值只承载可编辑字段。
//
// 状态、上架账号、上架商品、来源候选与主键都是服务端事实：请求体里带这些字段也绝不能进覆盖值，
// 否则「直接转采购」会伪造出「已上架」或「已售出」的采购单，账本与毛利看板会因此失真。
func TestResalePurchaseFromCandidateRequestToPurchaseOverridesKeepsOnlyEditableFields(t *testing.T) {
	// req 是八个可编辑字段全部有值的覆盖请求。
	req := resalePurchaseFromCandidateRequest{
		SourceItemID: "src-9", SourceURL: "https://example.invalid/item/9",
		Title: "谈后标题", Category: "手机数码", ConditionNote: "95 新", Accessories: "原装线",
		BuyPrice: "88.00", BuyShipping: "6.50",
	}
	// overrides、convertErr 保存转换出的覆盖值与失败原因。
	overrides, convertErr := req.toPurchaseOverrides()
	if convertErr != nil {
		t.Fatalf("转换不得失败: %v", convertErr)
	}
	if overrides.SourceItemID != "src-9" || overrides.SourceURL != "https://example.invalid/item/9" ||
		overrides.Title != "谈后标题" || overrides.Category != "手机数码" ||
		overrides.ConditionNote != "95 新" || overrides.Accessories != "原装线" {
		t.Fatalf("六个文本字段必须原样保留: %+v", overrides)
	}
	if overrides.BuyPriceCents != 8800 || overrides.BuyShippingCents != 650 {
		t.Fatalf("两个金额必须按元转分: buy=%d shipping=%d", overrides.BuyPriceCents, overrides.BuyShippingCents)
	}
	// 以下字段全部是服务端事实，覆盖值里必须保持零值。
	if overrides.ID != 0 || overrides.UserID != 0 || overrides.Status != "" ||
		overrides.ListedCookieID != "" || overrides.ListedItemID != "" || overrides.CandidateID != 0 ||
		overrides.BoughtAtUnix != 0 || overrides.ListedAtUnix != 0 ||
		overrides.FloorPriceCents != 0 || overrides.SellShippingCents != 0 ||
		overrides.TargetProfitCents != 0 || overrides.ExpectedPriceCents != 0 ||
		overrides.CreatedAtUnix != 0 || overrides.UpdatedAtUnix != 0 {
		t.Fatalf("服务端事实字段必须保持零值: %+v", overrides)
	}
}

// TestResalePurchaseFromCandidateRequestToPurchaseOverridesRejectsMalformedMoney 验证覆盖金额格式错误时整次转换失败。
//
// 买入价是采购单的成本基数：解析失败必须整次拒绝，否则会用 0 元成本建出一张底价完全错误的采购单。
func TestResalePurchaseFromCandidateRequestToPurchaseOverridesRejectsMalformedMoney(t *testing.T) {
	// cases 是「名称、买入价、买入运费」组合；每一行都只有一项金额是坏值。
	cases := []struct {
		// name 是子测试名称。
		name string
		// buyPrice 是请求里的买入价文本。
		buyPrice string
		// buyShipping 是请求里的买入运费文本。
		buyShipping string
	}{
		{name: "买入价不是数字", buyPrice: "abc", buyShipping: "0.00"},
		{name: "买入价三位小数", buyPrice: "1.234", buyShipping: "0.00"},
		{name: "买入运费不是数字", buyPrice: "88.00", buyShipping: "abc"},
		{name: "买入运费三位小数", buyPrice: "88.00", buyShipping: "1.234"},
	}
	// testCase 是当前遍历的坏值组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// req 是本次待转换的覆盖请求。
			req := resalePurchaseFromCandidateRequest{Title: "谈后标题", BuyPrice: testCase.buyPrice, BuyShipping: testCase.buyShipping}
			// overrides、convertErr 保存转换结果与失败原因。
			overrides, convertErr := req.toPurchaseOverrides()
			if convertErr == nil || convertErr.Error() != "金额格式错误" {
				t.Fatalf("坏金额必须整次拒绝并给出统一文案: %+v err=%v", overrides, convertErr)
			}
			if overrides != (resaleapp.Purchase{}) {
				t.Fatalf("转换失败时不得返回半构造覆盖值: %+v", overrides)
			}
		})
	}
}

// TestNewResalePurchaseResponseKeepsCandidateID 验证来源候选主键随采购单响应回显。
//
// candidate_id 是筛选命中率与周转复盘的唯一线索：0 表示手工建立或迁移前的历史行，
// 响应必须原样回显而不做「有则填、无则省略」，否则前端无法区分「没有来源」与「字段缺失」。
func TestNewResalePurchaseResponseKeepsCandidateID(t *testing.T) {
	// fromCandidate 是闭环建出的采购单，来源候选为 7。
	fromCandidate := newResalePurchaseResponse(resaleapp.Purchase{ID: 11, CandidateID: 7, BuyPriceCents: 8800})
	if fromCandidate.CandidateID != 7 {
		t.Fatalf("来源候选主键必须回显: %d", fromCandidate.CandidateID)
	}
	// manual 是手工建立的采购单，来源候选为 0。
	manual := newResalePurchaseResponse(resaleapp.Purchase{ID: 12})
	if manual.CandidateID != 0 {
		t.Fatalf("手工建立的采购单来源候选必须为 0: %d", manual.CandidateID)
	}
	// encoded、encodeErr 保存 JSON 编码结果与编码失败原因；字段必须始终出现在响应里。
	encoded, encodeErr := json.Marshal(manual)
	if encodeErr != nil {
		t.Fatalf("响应 DTO 必须可编码: %v", encodeErr)
	}
	if !strings.Contains(string(encoded), `"candidate_id":0`) {
		t.Fatalf("candidate_id 必须始终出现在响应里: %s", encoded)
	}
}

// TestNewResaleDraftResponseKeepsWriteDegradedReason 验证写稿降级原因随草稿响应回显。
//
// 降级原因是使用者判断「这份文案不是 AI 写的、必须人工审核」的唯一依据：
// 响应丢它会让使用者按 AI 文案直接发布，兜底模板里的占位内容会因此被当成商品描述发出去。
func TestNewResaleDraftResponseKeepsWriteDegradedReason(t *testing.T) {
	// degraded 是带降级原因的草稿；原因含中文与标点，必须逐字回显。
	degraded := newResaleDraftResponse(resaleapp.Draft{ID: 3, WriteDegradedReason: "未配置 AI，标题与描述来自确定性模板，需人工审核"})
	if degraded.WriteDegradedReason != "未配置 AI，标题与描述来自确定性模板，需人工审核" {
		t.Fatalf("降级原因必须逐字回显: %q", degraded.WriteDegradedReason)
	}
	// clean 是未降级的草稿；原因必须是空串而不是省略。
	clean := newResaleDraftResponse(resaleapp.Draft{ID: 4})
	if clean.WriteDegradedReason != "" {
		t.Fatalf("未降级时原因必须为空串: %q", clean.WriteDegradedReason)
	}
	// encoded、encodeErr 保存 JSON 编码结果与编码失败原因；字段必须始终出现在响应里。
	encoded, encodeErr := json.Marshal(clean)
	if encodeErr != nil {
		t.Fatalf("响应 DTO 必须可编码: %v", encodeErr)
	}
	if !strings.Contains(string(encoded), `"write_degraded_reason":""`) {
		t.Fatalf("write_degraded_reason 必须始终出现在响应里: %s", encoded)
	}
}
