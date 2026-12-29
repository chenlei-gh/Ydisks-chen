package server

import (
	"encoding/json"
	"testing"

	readinessapp "xianyu-go/internal/application/readiness"
)

// readinessDTOTestCategory 是 DTO 转换测试统一使用的占位主营品类；它不对应任何真实店铺经营信息。
const readinessDTOTestCategory = " 数码配件 "

// readinessDTOTestKeyword 是 DTO 转换测试使用的占位触发关键词。
const readinessDTOTestKeyword = "包邮吗"

// readinessDTOTestReply 是 DTO 转换测试使用的占位回复正文。
const readinessDTOTestReply = "本店商品均包邮"

// readinessDTOTestTemplateName 是 DTO 转换测试使用的占位发货模板名称。
const readinessDTOTestTemplateName = "常规发货说明"

// readinessDTOTestTemplateMessage 是 DTO 转换测试使用的占位发货模板消息。
const readinessDTOTestTemplateMessage = "感谢购买，请注意查收"

// decodeReadinessDTOJSON 把 DTO 序列化成通用结构，供字段名与空数组断言使用。
// t 是当前测试；value 是待序列化的 DTO；返回值是解码后的通用 JSON 对象。
func decodeReadinessDTOJSON(t *testing.T, value any) map[string]any {
	t.Helper()
	// encoded、marshalErr 保存序列化结果与失败原因；序列化失败说明 DTO 含不可 JSON 化的字段。
	encoded, marshalErr := json.Marshal(value)
	if marshalErr != nil {
		t.Fatalf("序列化 DTO 失败: %v", marshalErr)
	}
	// decoded 保存解码后的通用对象；用通用结构断言是为了检查字段名而不是绑定回同一个类型。
	decoded := map[string]any{}
	// unmarshalErr 保存解码失败原因。
	if unmarshalErr := json.Unmarshal(encoded, &decoded); unmarshalErr != nil {
		t.Fatalf("解码 DTO 失败: %v", unmarshalErr)
	}
	return decoded
}

// requireReadinessArray 断言指定字段存在且序列化为 JSON 数组而不是 null。
// t 是当前测试；decoded 是解码后的通用对象；field 是待断言的字段名。
func requireReadinessArray(t *testing.T, decoded map[string]any, field string) []any {
	t.Helper()
	// raw 是该字段解码后的原始值。
	raw, present := decoded[field]
	if !present {
		t.Fatalf("响应缺少字段 %s", field)
	}
	// items 是该字段解码后的数组；契约要求 array 类型，null 会让前端取值直接失败。
	items, isArray := raw.([]any)
	if !isArray {
		t.Fatalf("字段 %s 必须是数组而不是 %T", field, raw)
	}
	return items
}

// TestNormalizeReadinessStatusKeepsContractEnum 验证状态收敛只放行契约枚举内的四个取值。
func TestNormalizeReadinessStatusKeepsContractEnum(t *testing.T) {
	// accepted 保存必须原样放行的四个契约取值。
	accepted := []string{readinessapp.StatusPass, readinessapp.StatusWarn, readinessapp.StatusFail, readinessapp.StatusNotRun}
	// status 是当前校验的契约内取值。
	for _, status := range accepted {
		// got 是收敛后的状态；契约内取值必须保持不变，否则前端会读到与枚举不符的状态。
		if got := normalizeReadinessStatus(status); got != status {
			t.Fatalf("契约内状态被改写: 输入=%s 输出=%s", status, got)
		}
	}
	// rejected 保存契约外的取值，包括空串、未知文本与大小写变体。
	rejected := []string{"", "PASS", "unknown", "ok", "not-run"}
	// status 是当前校验的契约外取值。
	for _, status := range rejected {
		// got 是收敛后的状态；未登记取值既不能声称通过也不能声称阻塞开卖，因此必须落 not_run。
		if got := normalizeReadinessStatus(status); got != readinessapp.StatusNotRun {
			t.Fatalf("契约外状态未被收敛: 输入=%q 输出=%s", status, got)
		}
	}
}

// TestNewReadinessCheckItemMapsAllContractFields 验证单项结论逐字段对应契约字段名。
func TestNewReadinessCheckItemMapsAllContractFields(t *testing.T) {
	// item 是转换后的单项 DTO；输入刻意带上全部七个字段，以便确认没有一个字段被漏掉。
	item := newReadinessCheckItem(readinessapp.CheckItem{
		Key: readinessapp.CheckAITextConnectivity, Title: "AI 文本模型连通性", Group: readinessapp.GroupAI,
		Status: readinessapp.StatusNotRun, Detail: "尚未执行", ActionKey: readinessapp.ActionAITextPing, Blocking: true,
	})
	// decoded 是解码后的通用对象；用它断言 JSON 字段名与契约一致。
	decoded := decodeReadinessDTOJSON(t, item)
	// expected 保存契约字段名到期望值的对应关系；契约要求这七个字段全部必填。
	expected := map[string]any{
		"key": readinessapp.CheckAITextConnectivity, "title": "AI 文本模型连通性", "group": readinessapp.GroupAI,
		"status": readinessapp.StatusNotRun, "blocking": true, "detail": "尚未执行", "action_key": readinessapp.ActionAITextPing,
	}
	// field 是当前校验的契约字段名；want 是该字段的期望值。
	for field, want := range expected {
		// got 是该字段解码后的实际值。
		got, present := decoded[field]
		if !present {
			t.Fatalf("单项结论缺少契约字段 %s", field)
		}
		if got != want {
			t.Fatalf("单项结论字段 %s 不符: 期望=%v 实际=%v", field, want, got)
		}
	}
	// unexpected 保存契约外的字段；多出字段会让前端按未知字段渲染，属于契约漂移。
	for field := range decoded {
		// _, allowed 表示该字段是否属于契约字段集合。
		if _, allowed := expected[field]; !allowed {
			t.Fatalf("单项结论出现契约外字段 %s", field)
		}
	}
}

// TestNewReadinessCheckItemsNeverReturnsNil 验证空结论切片必须序列化为空数组而不是 null。
func TestNewReadinessCheckItemsNeverReturnsNil(t *testing.T) {
	// items 是空输入转换后的切片；nil 切片会被 JSON 编码成 null，违反契约的 array 类型。
	items := newReadinessCheckItems(nil)
	if items == nil {
		t.Fatal("空结论切片转换结果为 nil，会序列化成 null")
	}
	if len(items) != 0 {
		t.Fatalf("空结论切片转换结果长度应为 0，实际=%d", len(items))
	}
}

// TestNewReadinessSnapshotResponseMapsCountsWithoutRecounting 验证快照三个计数直接取应用层结果。
func TestNewReadinessSnapshotResponseMapsCountsWithoutRecounting(t *testing.T) {
	// snapshot 是应用层快照；三个计数刻意与 checks 的实际分布不一致，
	// 用来确认传输层没有重新统计——重算会让快照读数与应用层判定在边界情况下分叉。
	snapshot := readinessapp.Snapshot{
		GeneratedAtUnix: 1700000000, Ready: false,
		BlockingCount: 3, WarningCount: 5, NotRunCount: 7,
		Checks:              []readinessapp.CheckItem{{Key: readinessapp.CheckAccountPresent, Status: readinessapp.StatusPass}},
		CategorySuggestions: nil,
	}
	// response 是转换后的快照响应。
	response := newReadinessSnapshotResponse(snapshot)
	if response.GeneratedAt != 1700000000 || response.Ready {
		t.Fatalf("快照基础字段被改写: generated_at=%d ready=%v", response.GeneratedAt, response.Ready)
	}
	if response.BlockingCount != 3 || response.WarningCount != 5 || response.NotRunCount != 7 {
		t.Fatalf("快照计数被重算: blocking=%d warning=%d not_run=%d", response.BlockingCount, response.WarningCount, response.NotRunCount)
	}
	// decoded 是解码后的通用对象；用它断言契约字段名与空数组形状。
	decoded := decodeReadinessDTOJSON(t, response)
	// categories 是品类建议数组；应用层给 nil 时必须落空数组。
	categories := requireReadinessArray(t, decoded, "category_suggestions")
	if len(categories) != 0 {
		t.Fatalf("空品类建议应序列化为空数组，实际长度=%d", len(categories))
	}
	// checks 是结论数组；这里只断言它是数组且保留了应用层给出的那一项。
	checks := requireReadinessArray(t, decoded, "checks")
	if len(checks) != 1 {
		t.Fatalf("结论数组长度应为 1，实际=%d", len(checks))
	}
	// requiredFields 是契约要求快照响应必须存在的全部字段。
	requiredFields := []string{"generated_at", "ready", "blocking_count", "warning_count", "not_run_count", "checks", "category_suggestions"}
	// field 是当前校验的契约字段名。
	for _, field := range requiredFields {
		// _, present 表示该字段是否存在。
		if _, present := decoded[field]; !present {
			t.Fatalf("快照响应缺少契约字段 %s", field)
		}
	}
}

// TestNewReadinessCheckRunResponseKeepsOrderAndEmptyArray 验证深度检测结果保序且空结果为数组。
func TestNewReadinessCheckRunResponseKeepsOrderAndEmptyArray(t *testing.T) {
	// result 是应用层执行结果；两项顺序刻意与键名排序不同，用来确认传输层没有重排。
	result := readinessapp.RunResult{
		RanAtUnix: 1700000001,
		Checks: []readinessapp.CheckItem{
			{Key: readinessapp.CheckAIVisionConnectivity, Status: readinessapp.StatusFail},
			{Key: readinessapp.CheckAITextConnectivity, Status: readinessapp.StatusPass},
		},
	}
	// response 是转换后的深度检测响应。
	response := newReadinessCheckRunResponse(result)
	if response.RanAt != 1700000001 {
		t.Fatalf("执行时间被改写: ran_at=%d", response.RanAt)
	}
	if len(response.Checks) != 2 {
		t.Fatalf("结论数量应为 2，实际=%d", len(response.Checks))
	}
	if response.Checks[0].Key != readinessapp.CheckAIVisionConnectivity || response.Checks[1].Key != readinessapp.CheckAITextConnectivity {
		t.Fatalf("结论顺序被重排: %s, %s", response.Checks[0].Key, response.Checks[1].Key)
	}
	// decoded 是解码后的通用对象。
	decoded := decodeReadinessDTOJSON(t, response)
	// _, present 表示 ran_at 是否存在。
	if _, present := decoded["ran_at"]; !present {
		t.Fatal("深度检测响应缺少契约字段 ran_at")
	}
	// emptyResponse 是空执行结果转换后的响应；它的 checks 必须是空数组而不是 null。
	emptyResponse := newReadinessCheckRunResponse(readinessapp.RunResult{RanAtUnix: 1})
	// emptyDecoded 是空响应解码后的通用对象。
	emptyDecoded := decodeReadinessDTOJSON(t, emptyResponse)
	// emptyChecks 是空结论数组。
	emptyChecks := requireReadinessArray(t, emptyDecoded, "checks")
	if len(emptyChecks) != 0 {
		t.Fatalf("空结论应序列化为空数组，实际长度=%d", len(emptyChecks))
	}
}

// TestNewReadinessDraftResponseMapsContractFields 验证草拟响应逐字段对应契约并保持数组非 nil。
func TestNewReadinessDraftResponseMapsContractFields(t *testing.T) {
	// draft 是应用层草拟结果；刻意带上既有配置正文，确认它们进入响应而不是被丢弃。
	draft := readinessapp.Draft{
		Category:             readinessDTOTestCategory,
		Keywords:             []readinessapp.DraftKeyword{{Keyword: readinessDTOTestKeyword, Reply: readinessDTOTestReply}},
		DefaultReply:         "草拟默认回复",
		ExistingDefaultReply: "既有默认回复",
		DeliveryTemplates:    []readinessapp.DraftDeliveryTemplate{{Name: readinessDTOTestTemplateName, Messages: []string{readinessDTOTestTemplateMessage}}},
		ShopRules:            "草拟店铺规则",
		ExistingShopRules:    "既有店铺规则",
		Notices:              nil,
	}
	// response 是转换后的草拟响应。
	response := newReadinessDraftResponse(draft)
	if response.Category != readinessDTOTestCategory {
		t.Fatalf("主营品类被改写: %q", response.Category)
	}
	if response.ExistingDefaultReply != "既有默认回复" || response.ExistingShopRules != "既有店铺规则" {
		t.Fatalf("既有配置正文丢失: default=%q rules=%q", response.ExistingDefaultReply, response.ExistingShopRules)
	}
	// decoded 是解码后的通用对象；用它断言契约字段名与数组形状。
	decoded := decodeReadinessDTOJSON(t, response)
	// keywords 是关键词建议数组。
	keywords := requireReadinessArray(t, decoded, "keywords")
	if len(keywords) != 1 {
		t.Fatalf("关键词建议数量应为 1，实际=%d", len(keywords))
	}
	// keyword 是解码后的单条关键词建议；契约要求 keyword 与 reply 两个字段都必填。
	keyword, isObject := keywords[0].(map[string]any)
	if !isObject {
		t.Fatalf("关键词建议必须是对象而不是 %T", keywords[0])
	}
	if keyword["keyword"] != readinessDTOTestKeyword || keyword["reply"] != readinessDTOTestReply {
		t.Fatalf("关键词建议字段不符: %v", keyword)
	}
	// templates 是发货模板建议数组。
	templates := requireReadinessArray(t, decoded, "delivery_templates")
	if len(templates) != 1 {
		t.Fatalf("发货模板建议数量应为 1，实际=%d", len(templates))
	}
	// template 是解码后的单套模板建议。
	template, isTemplate := templates[0].(map[string]any)
	if !isTemplate {
		t.Fatalf("发货模板建议必须是对象而不是 %T", templates[0])
	}
	if template["name"] != readinessDTOTestTemplateName {
		t.Fatalf("发货模板名称不符: %v", template["name"])
	}
	// messages 是模板消息数组；它必须按发送顺序原样保留。
	messages, isMessages := template["messages"].([]any)
	if !isMessages || len(messages) != 1 || messages[0] != readinessDTOTestTemplateMessage {
		t.Fatalf("发货模板消息不符: %v", template["messages"])
	}
	// notices 是声明数组；应用层给 nil 时必须落空数组。
	notices := requireReadinessArray(t, decoded, "notices")
	if len(notices) != 0 {
		t.Fatalf("空声明应序列化为空数组，实际长度=%d", len(notices))
	}
	// requiredFields 是契约要求草拟响应必须存在的全部字段。
	requiredFields := []string{
		"category", "keywords", "default_reply", "existing_default_reply",
		"delivery_templates", "shop_rules", "existing_shop_rules", "notices",
	}
	// field 是当前校验的契约字段名。
	for _, field := range requiredFields {
		// _, present 表示该字段是否存在。
		if _, present := decoded[field]; !present {
			t.Fatalf("草拟响应缺少契约字段 %s", field)
		}
	}
}

// TestNewReadinessDraftResponseNormalizesNilSlices 验证三处数组在应用层给 nil 时都不输出 null。
func TestNewReadinessDraftResponseNormalizesNilSlices(t *testing.T) {
	// response 是全空草拟结果转换后的响应；它必须仍然满足契约的数组类型要求。
	response := newReadinessDraftResponse(readinessapp.Draft{Category: readinessDTOTestCategory})
	// decoded 是解码后的通用对象。
	decoded := decodeReadinessDTOJSON(t, response)
	// field 是当前校验的数组字段名。
	for _, field := range []string{"keywords", "delivery_templates", "notices"} {
		// items 是该字段解码后的数组。
		items := requireReadinessArray(t, decoded, field)
		if len(items) != 0 {
			t.Fatalf("字段 %s 应为空数组，实际长度=%d", field, len(items))
		}
	}
}

// TestNewReadinessDraftTemplatesNormalizesEmptyMessages 验证单套模板的消息为 nil 时也输出空数组。
func TestNewReadinessDraftTemplatesNormalizesEmptyMessages(t *testing.T) {
	// templates 是应用层给出的模板建议；Messages 刻意为 nil，用来确认传输层不会输出 null。
	templates := newReadinessDraftTemplates([]readinessapp.DraftDeliveryTemplate{{Name: readinessDTOTestTemplateName, Messages: nil}})
	if len(templates) != 1 {
		t.Fatalf("模板数量应为 1，实际=%d", len(templates))
	}
	if templates[0].Messages == nil {
		t.Fatal("模板消息切片为 nil，会序列化成 null")
	}
	// template 是单套模板解码后的通用对象；只解码第一套即可，数组长度已经单独断言过。
	template := decodeReadinessDTOJSON(t, templates[0])
	// messages 是解码后的消息数组；它必须是空数组而不是 null。
	messages := requireReadinessArray(t, template, "messages")
	if len(messages) != 0 {
		t.Fatalf("空模板消息应序列化为空数组，实际长度=%d", len(messages))
	}
}
