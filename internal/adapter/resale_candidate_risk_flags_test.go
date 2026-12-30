package adapter

import (
	"context"
	"reflect"
	"strings"
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// TestEncodeResaleRiskFlagsEmptyIsJSONArray 断言零条红旗编码为 '[]' 而不是空串或 "null"。
// 该列是 NOT NULL 且 MySQL 方言不带 DEFAULT，写入必须显式给值；"null" 会让解码得到 nil 切片。
func TestEncodeResaleRiskFlagsEmptyIsJSONArray(t *testing.T) {
	// cases 覆盖 nil 切片与空切片两种「零条红旗」入参形态。
	cases := []struct {
		// name 是子测试名称。
		name string
		// flags 是待编码的红旗列表。
		flags []resaleapp.CandidateRiskFlag
	}{
		{name: "nil 切片", flags: nil},
		{name: "空切片", flags: []resaleapp.CandidateRiskFlag{}},
	}
	// testCase 是当前核对的用例。
	for _, testCase := range cases {
		// encoded、encodeErr 保存编码结果与失败原因。
		encoded, encodeErr := encodeResaleRiskFlags(testCase.flags)
		if encodeErr != nil {
			t.Fatalf("%s: encodeResaleRiskFlags: %v", testCase.name, encodeErr)
		}
		if encoded != "[]" {
			t.Fatalf("%s: 零条红旗必须编码为 []，got %q", testCase.name, encoded)
		}
	}
}

// TestResaleRiskFlagsRoundTrip 断言编码后解码得到与入参逐字段一致的红旗列表。
// 含中文与转义引号的摘录必须原样往返：摘录是使用者反查原文的唯一依据，被改写就无法核对。
func TestResaleRiskFlagsRoundTrip(t *testing.T) {
	// want 是待往返的红旗列表，覆盖多字节字符、引号与多条红旗。
	want := []resaleapp.CandidateRiskFlag{
		{RuleID: "shipping_trap", Name: "高运费陷阱", Excerpt: "运费 999 元"},
		{RuleID: "no_return", Name: "不退不换", Excerpt: `售出不退，"介意勿拍"`},
	}
	// encoded、encodeErr 保存编码结果与失败原因。
	encoded, encodeErr := encodeResaleRiskFlags(want)
	if encodeErr != nil {
		t.Fatalf("encodeResaleRiskFlags: %v", encodeErr)
	}
	// got、decodeErr 保存解码结果与失败原因。
	got, decodeErr := decodeResaleRiskFlags(encoded)
	if decodeErr != nil {
		t.Fatalf("decodeResaleRiskFlags: %v", decodeErr)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("红旗往返不一致:\n got=%+v\nwant=%+v", got, want)
	}
}

// TestDecodeResaleRiskFlagsEmptyIsNonNil 断言空串与空数组都归一为非 nil 的空切片。
// 迁移前写入的历史行读回空串（MySQL 方言 ALTER 隐式补空串），响应契约要求 risk_flags 恒为数组，
// nil 会序列化成 null。
func TestDecodeResaleRiskFlagsEmptyIsNonNil(t *testing.T) {
	// payloads 是本用例覆盖的「零条红旗」文本形态：历史行空串与合法空数组。
	payloads := []string{"", "[]"}
	// payload 是当前待核对的文本。
	for _, payload := range payloads {
		// flags、decodeErr 保存解码结果与失败原因。
		flags, decodeErr := decodeResaleRiskFlags(payload)
		if decodeErr != nil {
			t.Fatalf("decodeResaleRiskFlags(%q): %v", payload, decodeErr)
		}
		if flags == nil || len(flags) != 0 {
			t.Fatalf("decodeResaleRiskFlags(%q) 必须得到非 nil 的空切片，got %+v", payload, flags)
		}
	}
}

// TestDecodeResaleRiskFlagsRejectsCorruptedText 断言损坏文本必须报错而不是静默降级为空切片。
// 静默降级会让使用者以为「这条候选没有风险信号」，而库里实际存着待复核的提醒，
// 这与红旗「宁可漏报也不误报」的口径相反。错误信息不得回显 JSON 正文，避免把卖家原文带进日志。
func TestDecodeResaleRiskFlagsRejectsCorruptedText(t *testing.T) {
	// raw 是损坏的红旗文本，正文含卖家原文片段用于确认错误信息不回显它。
	raw := `[{"rule_id":"no_return","name":"不退不换","excerpt":"卖家原文敏感片段`
	// flags、decodeErr 保存解码结果与失败原因。
	flags, decodeErr := decodeResaleRiskFlags(raw)
	if decodeErr == nil {
		t.Fatalf("损坏文本必须报错，got %+v", flags)
	}
	if flags != nil {
		t.Fatalf("解码失败时不得返回部分结果，got %+v", flags)
	}
	if strings.Contains(decodeErr.Error(), "卖家原文敏感片段") {
		t.Fatalf("错误信息不得回显 JSON 正文: %v", decodeErr)
	}
}

// TestResaleCandidateModelDecodesRiskFlags 断言数据库行转换时红旗列被还原为应用模型字段。
func TestResaleCandidateModelDecodesRiskFlags(t *testing.T) {
	// row 是带红旗列的数据库候选行。
	row := db.ResaleCandidate{
		ID: 7, UserID: 3, RawText: "运费 999 元，售出不退", ParsedJSON: "",
		RiskFlagsJSON: `[{"rule_id":"shipping_trap","name":"高运费陷阱","excerpt":"运费 999 元"}]`,
	}
	// candidate、convertErr 保存转换结果与失败原因。
	candidate, convertErr := resaleCandidateModel(row)
	if convertErr != nil {
		t.Fatalf("resaleCandidateModel: %v", convertErr)
	}
	if len(candidate.RiskFlags) != 1 || candidate.RiskFlags[0].RuleID != "shipping_trap" ||
		candidate.RiskFlags[0].Name != "高运费陷阱" || candidate.RiskFlags[0].Excerpt != "运费 999 元" {
		t.Fatalf("红旗未正确还原: %+v", candidate.RiskFlags)
	}
}

// TestResaleCandidateModelRejectsCorruptedRiskFlags 断言红旗列损坏时整行转换报错，
// 不得返回缺红旗的候选：调用方一旦拿到「红旗为空」的候选就会漏掉待复核提醒。
func TestResaleCandidateModelRejectsCorruptedRiskFlags(t *testing.T) {
	// row 是红旗列损坏的数据库候选行。
	row := db.ResaleCandidate{ID: 7, UserID: 3, RawText: "运费 999 元", RiskFlagsJSON: "{不是数组}"}
	// candidate、convertErr 保存转换结果与失败原因。
	candidate, convertErr := resaleCandidateModel(row)
	if convertErr == nil {
		t.Fatalf("红旗列损坏必须报错，got %+v", candidate)
	}
	if candidate.RiskFlags != nil {
		t.Fatalf("转换失败时不得返回候选，got %+v", candidate)
	}
}

// TestResaleCandidateRepositoryCreatePersistsRiskFlags 断言 Create 把红旗写入独立列，
// 且红旗不进 parsed_json：encodeResaleParsedCandidate 用零值判定「尚未解析」，
// 红旗混进 parsed_json 会破坏该判定，也会让两列的持久化边界互相污染。
func TestResaleCandidateRepositoryCreatePersistsRiskFlags(t *testing.T) {
	// store、cleanup 是已完成全量迁移的测试库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是候选归属用户。
	userID := seedResaleAdapterUser(t, store, "candidate-risk-flags")
	// repository 是待测选品池适配器。
	repository := NewResaleCandidateRepository(store)
	// candidate 是待写入的应用层候选，解析结果保持零值以确认红旗不依赖解析。
	candidate := resaleapp.Candidate{
		UserID: userID, RawText: "运费 999 元，售出不退",
		RiskFlags: []resaleapp.CandidateRiskFlag{
			{RuleID: "shipping_trap", Name: "高运费陷阱", Excerpt: "运费 999 元"},
			{RuleID: "no_return", Name: "不退不换", Excerpt: "售出不退"},
		},
		CreatedAtUnix: 100, UpdatedAtUnix: 100,
	}
	// id、createErr 保存新候选主键与写入失败原因。
	id, createErr := repository.Create(ctx, candidate)
	if createErr != nil {
		t.Fatalf("Create: %v", createErr)
	}

	// row、rowErr 保存直接读回的数据库行，用来确认列级事实而不是应用模型往返。
	row, rowErr := store.ResaleCandidates.Get(ctx, userID, id)
	if rowErr != nil {
		t.Fatalf("读取数据库行: %v", rowErr)
	}
	if !strings.Contains(row.RiskFlagsJSON, "shipping_trap") || !strings.Contains(row.RiskFlagsJSON, "高运费陷阱") {
		t.Fatalf("红旗未写入独立列: %q", row.RiskFlagsJSON)
	}
	if row.ParsedJSON != "" {
		t.Fatalf("解析结果为零值时 parsed_json 必须保持空串，红旗不得混入: %q", row.ParsedJSON)
	}

	// got、getErr 保存经适配器读回的应用模型。
	got, getErr := repository.Get(ctx, userID, id)
	if getErr != nil {
		t.Fatalf("Get: %v", getErr)
	}
	if !reflect.DeepEqual(got.RiskFlags, candidate.RiskFlags) {
		t.Fatalf("读回红旗与写入不一致:\n got=%+v\nwant=%+v", got.RiskFlags, candidate.RiskFlags)
	}
}

// TestResaleCandidateRepositoryUpdateKeepsRiskFlags 断言整结构覆盖写回不会清空红旗。
// 适配器 Update 刻意不把 RiskFlags 传给 db 层，与 db 层 Update 的 SET 子句保持同一口径。
func TestResaleCandidateRepositoryUpdateKeepsRiskFlags(t *testing.T) {
	// store、cleanup 是已完成全量迁移的测试库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是候选归属用户。
	userID := seedResaleAdapterUser(t, store, "candidate-risk-flags-update")
	// repository 是待测选品池适配器。
	repository := NewResaleCandidateRepository(store)
	// created 是带红旗的初始候选。
	created := resaleapp.Candidate{
		UserID: userID, RawText: "运费 999 元",
		RiskFlags:     []resaleapp.CandidateRiskFlag{{RuleID: "shipping_trap", Name: "高运费陷阱", Excerpt: "运费 999 元"}},
		CreatedAtUnix: 100, UpdatedAtUnix: 100,
	}
	// id、createErr 保存新候选主键与写入失败原因。
	id, createErr := repository.Create(ctx, created)
	if createErr != nil {
		t.Fatalf("Create: %v", createErr)
	}

	// updated 是整结构覆盖写回的候选，刻意清空红旗模拟调用方漏带该字段。
	updated := created
	updated.ID = id
	updated.RawText = "卖家补充：可小刀"
	updated.RiskFlags = nil
	updated.UpdatedAtUnix = 200
	// updateErr 保存覆盖写入的失败原因。
	if updateErr := repository.Update(ctx, updated); updateErr != nil {
		t.Fatalf("Update: %v", updateErr)
	}
	// got、getErr 保存更新后读回的候选与失败原因。
	got, getErr := repository.Get(ctx, userID, id)
	if getErr != nil {
		t.Fatalf("更新后 Get: %v", getErr)
	}
	if len(got.RiskFlags) != 1 || got.RiskFlags[0].RuleID != "shipping_trap" {
		t.Fatalf("Update 不得清空红旗: %+v", got.RiskFlags)
	}
}
