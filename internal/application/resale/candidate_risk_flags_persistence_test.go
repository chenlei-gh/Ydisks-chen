package resale

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestAddCandidateWritesRiskFlagsOnFirstCreate 断言红旗在首段落库时就已经写入，而不是等解析结果回写。
// 首段写入是红旗不丢失的唯一保障：解析结果回写走 Update，而 Update 在 SQL 层面就不碰红旗列，
// 因此红旗必须赶在 Create 之前算好，否则回写失败时使用者就永远看不到避坑提醒。
func TestAddCandidateWritesRiskFlagsOnFirstCreate(t *testing.T) {
	// parser 是返回样例解析结果的替身。
	parser := &fakeCandidateParser{parsed: parsedCandidateSample()}
	// f 是注入了该替身的夹具。
	f := newCandidateFixture(t, parser)
	// rawText 是命中多条红旗的原文。
	rawText := "iPhone 15 128G，运费 999 元，售出不退"
	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidate(context.Background(), 1, rawText)
	if err != nil {
		t.Fatalf("AddCandidate: %v", err)
	}
	// ids 是返回结果里的红旗规则 ID 顺序。
	ids := riskFlagIDsOf(created.RiskFlags)
	if len(ids) != 2 || ids[0] != riskFlagIDShippingTrap || ids[1] != riskFlagIDNoReturn {
		t.Fatalf("返回值红旗不符合预期: %v", ids)
	}
	// stored、getErr 保存仓储内的候选，确认红旗已持久化而不是只存在于返回值。
	stored, getErr := f.repo.Get(context.Background(), 1, created.ID)
	if getErr != nil {
		t.Fatalf("Get: %v", getErr)
	}
	if len(stored.RiskFlags) != 2 || stored.RiskFlags[0].RuleID != riskFlagIDShippingTrap {
		t.Fatalf("红旗未持久化: %+v", stored.RiskFlags)
	}
	// 摘录必须原样来自原文：使用者靠它在列表页反查原文做一致性核对。
	// flag 是当前核对的红旗。
	for _, flag := range stored.RiskFlags {
		if !strings.Contains(rawText, flag.Excerpt) {
			t.Fatalf("规则 %s 的摘录 %q 不是原文的连续子串", flag.RuleID, flag.Excerpt)
		}
	}
}

// TestAddCandidateRiskFlagsSurviveParsedUpdateFailure 断言解析结果回写失败时红旗仍然留在库里。
// 这是红旗独立于 AI 成败的最强场景：录入流程已经返回错误，原文已入库，
// 使用者刷新后仍必须看到这条候选的红旗而不是「看起来干净」的记录。
func TestAddCandidateRiskFlagsSurviveParsedUpdateFailure(t *testing.T) {
	// parser 是返回样例解析结果的替身。
	parser := &fakeCandidateParser{parsed: parsedCandidateSample()}
	// f 是注入了该替身的夹具。
	f := newCandidateFixture(t, parser)
	// updateErr 是模拟的解析结果回写故障。
	updateErr := errors.New("模拟解析结果回写失败")
	f.repo.updateErr = updateErr
	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidate(context.Background(), 1, "运费 999 元，售出不退")
	if !errors.Is(err, updateErr) {
		t.Fatalf("回写失败必须返回错误: %v", err)
	}
	// stored、getErr 保存仓储内的候选。
	stored, getErr := f.repo.Get(context.Background(), 1, 1)
	if getErr != nil {
		t.Fatalf("Get: %v", getErr)
	}
	if len(stored.RiskFlags) != 2 {
		t.Fatalf("回写失败不得丢失红旗: %+v", stored.RiskFlags)
	}
	// created 是零值（录入流程已失败），因此不额外断言它的红旗；红旗事实只以库内为准。
	_ = created
}

// TestAddCandidateRiskFlagsWithoutParser 断言未配置 AI 时红旗照常产生。
// 未配置模型时使用者同时失去解析与避坑两项能力是本批明确禁止的退化：
// 红旗是纯 Go 确定性规则，不经过任何端口。
func TestAddCandidateRiskFlagsWithoutParser(t *testing.T) {
	// f 是未注入解析端口的夹具。
	f := newCandidateFixture(t, nil)
	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidate(context.Background(), 1, "运费 999 元")
	if err != nil {
		t.Fatalf("未配置 AI 属于降级，不得返回错误: %v", err)
	}
	if len(created.RiskFlags) != 1 || created.RiskFlags[0].RuleID != riskFlagIDShippingTrap {
		t.Fatalf("未配置 AI 时必须仍有红旗: %+v", created.RiskFlags)
	}
}

// TestAddCandidateRiskFlagsWhenParserFails 断言解析失败降级时红旗照常产生。
func TestAddCandidateRiskFlagsWhenParserFails(t *testing.T) {
	// parser 是固定返回失败的解析替身。
	parser := &fakeCandidateParser{err: errors.New("AI 返回内容无法解析为结构化字段")}
	// f 是注入了该替身的夹具。
	f := newCandidateFixture(t, parser)
	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidate(context.Background(), 1, "运费 999 元")
	if err != nil {
		t.Fatalf("解析失败是降级不是错误: %v", err)
	}
	if len(created.RiskFlags) != 1 || created.RiskFlags[0].RuleID != riskFlagIDShippingTrap {
		t.Fatalf("解析降级时必须仍有红旗: %+v", created.RiskFlags)
	}
}

// TestAddCandidateRiskFlagsEmptyIsNonNilSlice 断言无红旗时返回与落库的都是非 nil 空切片。
// nil 会让传输层序列化成 null，违反「risk_flags 恒为数组」的响应契约。
func TestAddCandidateRiskFlagsEmptyIsNonNilSlice(t *testing.T) {
	// f 是未注入解析端口的夹具。
	f := newCandidateFixture(t, nil)
	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidate(context.Background(), 1, "无拆无修无进水，功能一切正常")
	if err != nil {
		t.Fatalf("AddCandidate: %v", err)
	}
	if created.RiskFlags == nil || len(created.RiskFlags) != 0 {
		t.Fatalf("无红旗时返回值必须是非 nil 空切片: %+v", created.RiskFlags)
	}
	// stored、getErr 保存仓储内的候选。
	stored, getErr := f.repo.Get(context.Background(), 1, created.ID)
	if getErr != nil {
		t.Fatalf("Get: %v", getErr)
	}
	if stored.RiskFlags == nil || len(stored.RiskFlags) != 0 {
		t.Fatalf("无红旗时落库值必须是非 nil 空切片: %+v", stored.RiskFlags)
	}
}

// TestAddCandidateRiskFlagsUseNormalizedRawText 断言红旗基于去除首尾空白后的原文计算。
// 传入解析端口的也是同一份归一化文本，两者口径必须一致，否则摘录可能带上前导空白导致反查失配。
func TestAddCandidateRiskFlagsUseNormalizedRawText(t *testing.T) {
	// parser 是记录入参的解析替身。
	parser := &fakeCandidateParser{parsed: parsedCandidateSample()}
	// f 是注入了该替身的夹具。
	f := newCandidateFixture(t, parser)
	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidate(context.Background(), 1, "   运费 999 元   ")
	if err != nil {
		t.Fatalf("AddCandidate: %v", err)
	}
	if created.RawText != "运费 999 元" {
		t.Fatalf("原文未归一化: %q", created.RawText)
	}
	if len(created.RiskFlags) != 1 {
		t.Fatalf("红旗条数异常: %+v", created.RiskFlags)
	}
	if !strings.Contains(created.RawText, created.RiskFlags[0].Excerpt) {
		t.Fatalf("摘录 %q 必须来自归一化后的原文 %q", created.RiskFlags[0].Excerpt, created.RawText)
	}
}

// TestUpdateCandidateDecisionKeepsRiskFlags 断言整结构覆盖写回路径不会清空红旗。
// 记录筛选结论走「Get → 只改结论 → 整结构 Update」，是三条覆盖写回路径里最典型的一条。
func TestUpdateCandidateDecisionKeepsRiskFlags(t *testing.T) {
	// f 是未注入解析端口的夹具。
	f := newCandidateFixture(t, nil)
	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidate(context.Background(), 1, "运费 999 元，售出不退")
	if err != nil {
		t.Fatalf("AddCandidate: %v", err)
	}
	// updateErr 保存记录结论的失败原因。
	if updateErr := f.service.UpdateCandidateDecision(context.Background(), 1, created.ID, "watch"); updateErr != nil {
		t.Fatalf("UpdateCandidateDecision: %v", updateErr)
	}
	// stored、getErr 保存记录结论后读回的候选。
	stored, getErr := f.repo.Get(context.Background(), 1, created.ID)
	if getErr != nil {
		t.Fatalf("Get: %v", getErr)
	}
	if stored.Decision != "watch" {
		t.Fatalf("结论未写回: %q", stored.Decision)
	}
	if len(stored.RiskFlags) != 2 {
		t.Fatalf("整结构覆盖写回不得清空红旗: %+v", stored.RiskFlags)
	}
}

// TestUpdateCandidateResaleFloorKeepsRiskFlags 断言录入回收底价后红旗仍然保留。
// 该路径经窄更新再重新读回，读回走同一份列清单，红旗不得在此过程中丢失。
func TestUpdateCandidateResaleFloorKeepsRiskFlags(t *testing.T) {
	// f 是未注入解析端口的夹具。
	f := newCandidateFixture(t, nil)
	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidate(context.Background(), 1, "运费 999 元")
	if err != nil {
		t.Fatalf("AddCandidate: %v", err)
	}
	// updated、updateErr 保存录入底价后读回的候选与失败原因。
	updated, updateErr := f.service.UpdateCandidateResaleFloor(context.Background(), 1, created.ID, 12000, "线下询价")
	if updateErr != nil {
		t.Fatalf("UpdateCandidateResaleFloor: %v", updateErr)
	}
	if updated.ResaleFloorCents != 12000 || updated.ResaleFloorSource != "线下询价" {
		t.Fatalf("底价未写回: %+v", updated)
	}
	if len(updated.RiskFlags) != 1 || updated.RiskFlags[0].RuleID != riskFlagIDShippingTrap {
		t.Fatalf("录入底价不得丢失红旗: %+v", updated.RiskFlags)
	}
}
