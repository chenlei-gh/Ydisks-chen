package server

import (
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
)

// TestNewResaleInspectionResponseNormalizesNilImages 验证零值验货记录转换出的实拍图集合不是 null。
//
// OpenAPI 把 image_ids 定为 array：一旦输出 null，前端渲染实拍图列表与契约校验会同时失败，
// 因此「验货时没有附图」也必须归一化为空数组。
func TestNewResaleInspectionResponseNormalizesNilImages(t *testing.T) {
	// response 是零值验货记录转换出的响应 DTO。
	response := newResaleInspectionResponse(resaleapp.Inspection{})
	if response.ImageIDs == nil || len(response.ImageIDs) != 0 {
		t.Fatalf("零值验货记录的实拍图集合必须是空数组而不是 null: %#v", response.ImageIDs)
	}
}

// TestNewResaleInspectionResponseKeepsFacts 验证验货事实字段原样转换到响应 DTO。
//
// 验货记录是上架门禁的唯一依据：结论、是否拆封、配件、序列号与瑕疵说明任何一项被转换层丢字段或改值，
// 使用者看到的验货结论就会与门禁实际读到的记录不一致，人工核对也就失去意义。
func TestNewResaleInspectionResponseKeepsFacts(t *testing.T) {
	// inspection 是带完整事实字段的验货记录；实拍图故意给出两个主键以验证顺序保留。
	inspection := resaleapp.Inspection{
		ID: 7, PurchaseID: 3, Result: "pass", Unboxed: true,
		Accessories: "原装线材", SerialNo: "SN-2026", FlawNote: "边角轻微磨损",
		ImageIDs: []int64{11, 12}, InspectedAtUnix: 1700000000, CreatedAtUnix: 1700000001,
	}
	// response 是该验货记录转换出的响应 DTO。
	response := newResaleInspectionResponse(inspection)
	if response.ID != 7 || response.PurchaseID != 3 || response.Result != "pass" || !response.Unboxed {
		t.Fatalf("验货主键、归属与结论必须原样保留: %+v", response)
	}
	if response.Accessories != "原装线材" || response.SerialNo != "SN-2026" || response.FlawNote != "边角轻微磨损" {
		t.Fatalf("配件、序列号与瑕疵说明必须原样保留: %+v", response)
	}
	if len(response.ImageIDs) != 2 || response.ImageIDs[0] != 11 || response.ImageIDs[1] != 12 {
		t.Fatalf("实拍图主键必须按原顺序保留: %#v", response.ImageIDs)
	}
	if response.InspectedAt != 1700000000 || response.CreatedAt != 1700000001 {
		t.Fatalf("验货时间与写入时间必须原样保留: %+v", response)
	}
}

// TestNewResaleInspectionResponsesReturnsEmptyArray 验证空输入与 nil 输入都返回非 nil 的空切片。
//
// 列表端点在「该采购单还没有验货记录」时必须输出 []：输出 null 会让前端把「尚未验货」
// 误渲染成「读取失败」，使用者会去刷新页面而不是去录入验货。
func TestNewResaleInspectionResponsesReturnsEmptyArray(t *testing.T) {
	// fromNil 是 nil 输入转换出的响应切片。
	fromNil := newResaleInspectionResponses(nil)
	if fromNil == nil || len(fromNil) != 0 {
		t.Fatalf("nil 输入必须返回非 nil 空数组: %#v", fromNil)
	}
	// fromEmpty 是空切片输入转换出的响应切片。
	fromEmpty := newResaleInspectionResponses([]resaleapp.Inspection{})
	if fromEmpty == nil || len(fromEmpty) != 0 {
		t.Fatalf("空切片输入必须返回非 nil 空数组: %#v", fromEmpty)
	}
}

// TestNewResaleInspectionResponsesPreservesOrder 验证多条验货记录按入参顺序转换且逐条归一化。
//
// 顺序即时间线：追加式记录按写入顺序排列，最新一条排在最后；转换层重排会让「最新结论」判断与展示不一致。
func TestNewResaleInspectionResponsesPreservesOrder(t *testing.T) {
	// inspections 是按写入顺序排列的两条验货记录；第一条故意不带实拍图以验证逐条归一化。
	inspections := []resaleapp.Inspection{
		{ID: 1, PurchaseID: 3, Result: "fail"},
		{ID: 2, PurchaseID: 3, Result: "pass", ImageIDs: []int64{21}},
	}
	// responses 是转换出的响应切片。
	responses := newResaleInspectionResponses(inspections)
	if len(responses) != 2 || responses[0].ID != 1 || responses[1].ID != 2 {
		t.Fatalf("验货记录必须按入参顺序转换: %+v", responses)
	}
	if responses[0].ImageIDs == nil || len(responses[0].ImageIDs) != 0 {
		t.Fatalf("未附图的记录也必须归一化为空数组: %#v", responses[0].ImageIDs)
	}
	if len(responses[1].ImageIDs) != 1 || responses[1].ImageIDs[0] != 21 {
		t.Fatalf("已附图的记录必须保留主键: %#v", responses[1].ImageIDs)
	}
}

// TestResaleInspectionRequestToInspectionPassesFieldsThrough 验证请求 DTO 转换只做字段直通，不做任何校验。
//
// 拒绝规则必须只有一处：结论取值、文本长度与图片主键合法性全部由应用层校验。
// 传输层提前裁剪或提前拒绝，会让应用层被单独调用时（兜底任务、未来的非 HTTP 入口）失去同一套约束。
func TestResaleInspectionRequestToInspectionPassesFieldsThrough(t *testing.T) {
	// req 是携带全部字段的验货请求；结论与序列号故意带上非法取值与首尾空白以验证不做任何清洗。
	req := resaleInspectionRequest{
		Result: " unknown ", Unboxed: true, Accessories: "  原装线材  ",
		SerialNo: "  SN-1  ", FlawNote: "  边角磨损  ",
		ImageIDs: []int64{5, 0, -1}, InspectedAt: 1700000000,
	}
	// inspection 是转换出的应用层验货记录；归属用户与采购单主键只能来自 handler 传入的会话与路径。
	inspection := req.toInspection(9, 4)
	if inspection.UserID != 9 || inspection.PurchaseID != 4 {
		t.Fatalf("归属用户与采购单主键必须来自 handler 参数: %+v", inspection)
	}
	if inspection.Result != " unknown " || inspection.SerialNo != "  SN-1  " ||
		inspection.Accessories != "  原装线材  " || inspection.FlawNote != "  边角磨损  " {
		t.Fatalf("转换层不得裁剪或改写文本: %+v", inspection)
	}
	if !inspection.Unboxed || inspection.InspectedAtUnix != 1700000000 {
		t.Fatalf("拆封标记与验货时间必须直通: %+v", inspection)
	}
	if len(inspection.ImageIDs) != 3 || inspection.ImageIDs[0] != 5 || inspection.ImageIDs[1] != 0 || inspection.ImageIDs[2] != -1 {
		t.Fatalf("转换层不得过滤非法图片主键: %#v", inspection.ImageIDs)
	}
	// 主键与创建时间由应用层写入，转换层不得凭空产生。
	if inspection.ID != 0 || inspection.CreatedAtUnix != 0 {
		t.Fatalf("转换层不得生成主键或创建时间: %+v", inspection)
	}
}
