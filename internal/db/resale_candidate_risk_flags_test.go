package db

import (
	"context"
	"testing"
)

// TestResaleCandidateRiskFlagsColumnExists 验证迁移 00077 已给选品池候选表补上红旗列。
// 列缺失会让 Create 的 INSERT 直接失败，因此这条断言守的是「迁移与 SQL 清单对齐」而不是业务行为。
func TestResaleCandidateRiskFlagsColumnExists(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	if !columnExists(t, s.DB, "resale_candidates", "risk_flags_json") {
		t.Fatal("列缺失: resale_candidates.risk_flags_json")
	}
}

// TestResaleCandidateRiskFlagsJSONRoundTrip 验证红旗文本按原样往返：空数组、含中文与转义的数组、非 JSON 文本都不被改写。
// 本层只原样读写文本，不解释也不校验 JSON 结构，因此损坏文本也必须原样读回，
// 由适配器层决定是报错还是归一。
func TestResaleCandidateRiskFlagsJSONRoundTrip(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是候选归属用户。
	userID := seedResaleUser(t, s, "candidate-risk-flags")

	// payloads 是本用例覆盖的红旗文本形态：零条红旗、含中文与转义引号的完整数组、非 JSON 的损坏文本、空串。
	payloads := []string{
		"[]",
		`[{"rule_id":"no_return","name":"不退不换","excerpt":"售出不退，\"介意勿拍\""}]`,
		"不是合法 JSON",
		"",
	}
	// payload 是当前待核对的红旗文本。
	for _, payload := range payloads {
		// want 是本次写入的候选，红旗文本由本用例显式指定。
		want := sampleResaleCandidate(userID, 100, "{}")
		want.RiskFlagsJSON = payload
		// id、createErr 保存新候选主键与写入失败原因。
		id, createErr := s.ResaleCandidates.Create(ctx, want)
		if createErr != nil {
			t.Fatalf("Create(riskFlags=%q): %v", payload, createErr)
		}
		// got、getErr 保存读回的候选与失败原因。
		got, getErr := s.ResaleCandidates.Get(ctx, userID, id)
		if getErr != nil {
			t.Fatalf("Get(riskFlags=%q): %v", payload, getErr)
		}
		if got.RiskFlagsJSON != payload {
			t.Fatalf("红旗文本必须原样往返: got=%q want=%q", got.RiskFlagsJSON, payload)
		}
	}
}

// TestResaleCandidateUpdateKeepsRiskFlags 锁定「Update 整结构覆盖写回不得清空红旗列」这条不可放宽的约定。
// 红旗由原文确定性计算且不可变，只由 Create 写入；一旦有人把该列加进 Update 的 SET 子句，
// 应用层三条「Get → 只改几个字段 → 整结构 Update」路径里任何一处漏字段都会把红旗静默清零。
func TestResaleCandidateUpdateKeepsRiskFlags(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是候选归属用户。
	userID := seedResaleUser(t, s, "candidate-risk-flags-update")
	// want 是带红旗的初始候选。
	want := sampleResaleCandidate(userID, 100, "{}")
	want.RiskFlagsJSON = `[{"rule_id":"shipping_trap","name":"高运费陷阱","excerpt":"运费 999 元"}]`
	// id、createErr 保存新候选主键与写入失败原因。
	id, createErr := s.ResaleCandidates.Create(ctx, want)
	if createErr != nil {
		t.Fatalf("Create: %v", createErr)
	}

	// updated 是整结构覆盖写回的候选，刻意把红旗列置为空串，模拟「调用方漏带该字段」。
	// 期望是 Update 完全不碰这一列，而不是把空串写进去。
	updated := want
	updated.ID = id
	updated.RawText = "卖家补充：可小刀"
	updated.Decision = "watch"
	updated.RiskFlagsJSON = ""
	updated.UpdatedAtUnix = 200
	// updateErr 保存覆盖写入的失败原因。
	if updateErr := s.ResaleCandidates.Update(ctx, updated); updateErr != nil {
		t.Fatalf("Update: %v", updateErr)
	}
	// after、afterErr 保存更新后读回的候选与失败原因。
	after, afterErr := s.ResaleCandidates.Get(ctx, userID, id)
	if afterErr != nil {
		t.Fatalf("更新后 Get: %v", afterErr)
	}
	if after.RawText != updated.RawText || after.Decision != "watch" {
		t.Fatalf("Update 未生效: %+v", *after)
	}
	if after.RiskFlagsJSON != want.RiskFlagsJSON {
		t.Fatalf("Update 不得改写红旗列: got=%q want=%q", after.RiskFlagsJSON, want.RiskFlagsJSON)
	}
}

// TestResaleCandidateRiskFlagsDefaultsForLegacyRows 验证迁移前写入的历史行读回红旗列为空串而不是报错。
// MySQL 方言的 ALTER 不带 DEFAULT，旧行会被隐式补成空串；本层必须能读回空串，适配器层负责归一为空数组。
func TestResaleCandidateRiskFlagsDefaultsForLegacyRows(t *testing.T) {
	// s、cleanup 是临时库与清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是候选归属用户。
	userID := seedResaleUser(t, s, "candidate-risk-flags-legacy")
	// legacy 是模拟历史行的候选，红旗列保持零值空串。
	legacy := sampleResaleCandidate(userID, 100, "{}")
	// id、createErr 保存新候选主键与写入失败原因。
	id, createErr := s.ResaleCandidates.Create(ctx, legacy)
	if createErr != nil {
		t.Fatalf("Create: %v", createErr)
	}
	// got、getErr 保存读回的候选与失败原因。
	got, getErr := s.ResaleCandidates.Get(ctx, userID, id)
	if getErr != nil {
		t.Fatalf("Get: %v", getErr)
	}
	if got.RiskFlagsJSON != "" {
		t.Fatalf("历史行红旗列应为空串: got=%q", got.RiskFlagsJSON)
	}
	// 列表读取走同一份列清单与扫描函数，历史行同样不得在列表里报错。
	// listed、listErr 保存列表结果与失败原因。
	listed, listErr := s.ResaleCandidates.List(ctx, userID)
	if listErr != nil {
		t.Fatalf("List: %v", listErr)
	}
	if len(listed) != 1 || listed[0].RiskFlagsJSON != "" {
		t.Fatalf("列表读取历史行红旗列异常: %+v", listed)
	}
}
