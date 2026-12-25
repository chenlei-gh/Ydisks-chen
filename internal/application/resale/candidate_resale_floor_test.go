package resale

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestUpdateCandidateResaleFloorStoresFloor 验证录入回收底价后返回读回的完整候选，两列与更新时间均生效。
func TestUpdateCandidateResaleFloorStoresFloor(t *testing.T) {
	// f 是未配置 AI 的选品池夹具。
	f := newCandidateFixture(t, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidate(ctx, 1, "卖家标题：某品牌 X1 199 包邮")
	if err != nil {
		t.Fatalf("AddCandidate: %v", err)
	}
	// updated、floorErr 保存录入底价后读回的候选与失败原因。
	updated, floorErr := f.service.UpdateCandidateResaleFloor(ctx, 1, created.ID, 8800, "  转转询价  ")
	if floorErr != nil {
		t.Fatalf("UpdateCandidateResaleFloor: %v", floorErr)
	}
	if updated.ResaleFloorCents != 8800 || updated.ResaleFloorSource != "转转询价" {
		t.Fatalf("底价与来源必须落库且来源去除首尾空白: %+v", updated)
	}
	// 返回值必须是窄更新后重新读回的权威行，而不是本地拼装：更新时间与录入时同源。
	if updated.UpdatedAtUnix != fixedNowUnix || updated.RawText != created.RawText {
		t.Fatalf("返回值必须是读回的权威行: %+v", updated)
	}
}

// TestUpdateCandidateResaleFloorRejectsNegative 验证负底价被拒且不触碰持久化。
func TestUpdateCandidateResaleFloorRejectsNegative(t *testing.T) {
	// f 是未配置 AI 的选品池夹具。
	f := newCandidateFixture(t, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidate(ctx, 1, "卖家标题：某品牌 X1 199 包邮")
	if err != nil {
		t.Fatalf("AddCandidate: %v", err)
	}
	// _, floorErr 保存负底价请求的失败原因。
	_, floorErr := f.service.UpdateCandidateResaleFloor(ctx, 1, created.ID, -1, "转转询价")
	// validation 保存校验失败原因。
	var validation *ValidationError
	if !errors.As(floorErr, &validation) {
		t.Fatalf("负底价必须返回 ValidationError: %v", floorErr)
	}
	// 校验失败不得触碰持久化：窄更新一次都不能被调用。
	if f.repo.floorCalls != 0 {
		t.Fatalf("校验失败不得写库: floorCalls=%d", f.repo.floorCalls)
	}
	// stored、getErr 保存读回的候选与失败原因。
	stored, getErr := f.repo.Get(ctx, 1, created.ID)
	if getErr != nil {
		t.Fatalf("Get: %v", getErr)
	}
	if stored.ResaleFloorCents != 0 || stored.ResaleFloorSource != "" {
		t.Fatalf("校验失败不得改写底价: %+v", stored)
	}
}

// TestUpdateCandidateResaleFloorClipsSource 验证超长来源说明被裁剪到上限而不是拒绝。
func TestUpdateCandidateResaleFloorClipsSource(t *testing.T) {
	// f 是未配置 AI 的选品池夹具。
	f := newCandidateFixture(t, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidate(ctx, 1, "卖家标题：某品牌 X1 199 包邮")
	if err != nil {
		t.Fatalf("AddCandidate: %v", err)
	}
	// longSource 是超过上限的来源说明；按字符计而非按字节计，中文不得被切成半个字符。
	longSource := strings.Repeat("询", maxCandidateResaleFloorSourceRunes+20)
	// updated、floorErr 保存录入底价后读回的候选与失败原因。
	updated, floorErr := f.service.UpdateCandidateResaleFloor(ctx, 1, created.ID, 500, longSource)
	if floorErr != nil {
		t.Fatalf("超长来源说明只截断不拒绝: %v", floorErr)
	}
	if utf8.RuneCountInString(updated.ResaleFloorSource) != maxCandidateResaleFloorSourceRunes {
		t.Fatalf("来源说明必须裁剪到 %d 个字符: got=%d", maxCandidateResaleFloorSourceRunes, utf8.RuneCountInString(updated.ResaleFloorSource))
	}
	if !utf8.ValidString(updated.ResaleFloorSource) {
		t.Fatalf("裁剪不得切出半个多字节字符: %q", updated.ResaleFloorSource)
	}
}

// TestUpdateCandidateResaleFloorClearsSourceWhenFloorZero 验证清空底价时来源说明一并归零。
func TestUpdateCandidateResaleFloorClearsSourceWhenFloorZero(t *testing.T) {
	// f 是未配置 AI 的选品池夹具。
	f := newCandidateFixture(t, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidate(ctx, 1, "卖家标题：某品牌 X1 199 包邮")
	if err != nil {
		t.Fatalf("AddCandidate: %v", err)
	}
	// _, floorErr 保存首次录入底价的失败原因。
	if _, floorErr := f.service.UpdateCandidateResaleFloor(ctx, 1, created.ID, 8800, "转转询价"); floorErr != nil {
		t.Fatalf("录入底价: %v", floorErr)
	}
	// cleared、clearErr 保存清空后读回的候选与失败原因。
	cleared, clearErr := f.service.UpdateCandidateResaleFloor(ctx, 1, created.ID, 0, "仍带着来源说明")
	if clearErr != nil {
		t.Fatalf("清空底价: %v", clearErr)
	}
	// 库里不允许出现「没有底价却有来源说明」的自相矛盾记录。
	if cleared.ResaleFloorCents != 0 || cleared.ResaleFloorSource != "" {
		t.Fatalf("清空底价时来源说明必须一并归零: %+v", cleared)
	}
}

// TestUpdateCandidateResaleFloorNotFound 验证候选不存在或属于他人时返回 ErrCandidateNotFound。
func TestUpdateCandidateResaleFloorNotFound(t *testing.T) {
	// f 是未配置 AI 的选品池夹具。
	f := newCandidateFixture(t, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidate(ctx, 1, "卖家标题：某品牌 X1 199 包邮")
	if err != nil {
		t.Fatalf("AddCandidate: %v", err)
	}
	// cases 是「候选不存在」与「候选属于他人」两种必须同为 ErrCandidateNotFound 的情形。
	cases := []struct {
		// name 是子测试名称。
		name string
		// userID 是发起录入的用户。
		userID int64
		// id 是目标候选主键。
		id int64
	}{
		{name: "候选不存在", userID: 1, id: 999999},
		{name: "候选属于他人", userID: 2, id: created.ID},
	}
	// testCase 是当前遍历的情形。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// _, floorErr 保存录入底价的失败原因。
			_, floorErr := f.service.UpdateCandidateResaleFloor(ctx, testCase.userID, testCase.id, 500, "来源")
			if !errors.Is(floorErr, ErrCandidateNotFound) {
				t.Fatalf("必须返回 ErrCandidateNotFound: %v", floorErr)
			}
		})
	}
}

// TestUpdateCandidateResaleFloorPropagatesRepositoryError 验证仓储故障原样向上传递，不被吞掉。
func TestUpdateCandidateResaleFloorPropagatesRepositoryError(t *testing.T) {
	// f 是未配置 AI 的选品池夹具。
	f := newCandidateFixture(t, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidate(ctx, 1, "卖家标题：某品牌 X1 199 包邮")
	if err != nil {
		t.Fatalf("AddCandidate: %v", err)
	}
	// wantErr 是仓储窄更新故障。
	wantErr := errors.New("模拟底价写入失败")
	f.repo.floorErr = wantErr
	// _, floorErr 保存录入底价的失败原因。
	_, floorErr := f.service.UpdateCandidateResaleFloor(ctx, 1, created.ID, 500, "来源")
	if !errors.Is(floorErr, wantErr) {
		t.Fatalf("仓储故障必须原样传播: %v", floorErr)
	}
}

// TestResaleFloorDoesNotChangeScreening 验证回收底价不参与任何定价或筛选判定：
// 录入底价前后，同一候选的四层筛选结论必须逐字段完全一致。
func TestResaleFloorDoesNotChangeScreening(t *testing.T) {
	// f 是筛选服务夹具；成本参数为空表示不限制。
	f := newScreeningFixture(t, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// candidateService 是与筛选服务共用同一候选仓储的选品池服务，用于录入底价。
	candidateService, serviceErr := NewCandidateService(f.candidates, nil)
	if serviceErr != nil {
		t.Fatalf("NewCandidateService: %v", serviceErr)
	}
	candidateService.now = func() int64 { return fixedNowUnix }
	// id 是预置候选主键。
	id := seedScreeningCandidate(t, f.candidates, 1, "卖家标题：索尼 WH-1000XM4 50 包邮", parsedForScreening())

	// before、beforeErr 保存录入底价之前的筛选结论与失败原因。
	before, beforeErr := f.service.ScreenCandidate(ctx, 1, id)
	if beforeErr != nil {
		t.Fatalf("录入底价前筛选: %v", beforeErr)
	}
	// _, floorErr 保存录入底价的失败原因。
	if _, floorErr := candidateService.UpdateCandidateResaleFloor(ctx, 1, id, 1, "极低残值"); floorErr != nil {
		t.Fatalf("录入底价: %v", floorErr)
	}
	// after、afterErr 保存录入底价之后的筛选结论与失败原因。
	after, afterErr := f.service.ScreenCandidate(ctx, 1, id)
	if afterErr != nil {
		t.Fatalf("录入底价后筛选: %v", afterErr)
	}
	// 底价必须对筛选完全不可见：结论、四层留痕与全部金额逐字段一致。
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("回收底价不得改变筛选结论:\n before=%+v\n after=%+v", before, after)
	}
}

// TestScreeningPreservesResaleFloor 验证筛选的整结构覆盖写回不会清空已录入的回收底价。
func TestScreeningPreservesResaleFloor(t *testing.T) {
	// f 是筛选服务夹具；成本参数为空表示不限制。
	f := newScreeningFixture(t, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// candidateService 是与筛选服务共用同一候选仓储的选品池服务，用于录入底价。
	candidateService, serviceErr := NewCandidateService(f.candidates, nil)
	if serviceErr != nil {
		t.Fatalf("NewCandidateService: %v", serviceErr)
	}
	candidateService.now = func() int64 { return fixedNowUnix }
	// id 是预置候选主键。
	id := seedScreeningCandidate(t, f.candidates, 1, "卖家标题：索尼 WH-1000XM4 50 包邮", parsedForScreening())
	// _, floorErr 保存录入底价的失败原因。
	if _, floorErr := candidateService.UpdateCandidateResaleFloor(ctx, 1, id, 8800, "爱回收参考价"); floorErr != nil {
		t.Fatalf("录入底价: %v", floorErr)
	}
	// _, screenErr 保存筛选的失败原因。
	if _, screenErr := f.service.ScreenCandidate(ctx, 1, id); screenErr != nil {
		t.Fatalf("筛选: %v", screenErr)
	}
	// stored、getErr 保存筛选后读回的候选与失败原因。
	stored, getErr := f.candidates.Get(ctx, 1, id)
	if getErr != nil {
		t.Fatalf("Get: %v", getErr)
	}
	if stored.ResaleFloorCents != 8800 || stored.ResaleFloorSource != "爱回收参考价" {
		t.Fatalf("筛选的整结构覆盖写回不得清空回收底价: %+v", stored)
	}
}

// TestDecisionChangePreservesResaleFloor 验证人工改结论的整结构覆盖写回不会清空已录入的回收底价。
func TestDecisionChangePreservesResaleFloor(t *testing.T) {
	// f 是未配置 AI 的选品池夹具。
	f := newCandidateFixture(t, nil)
	// ctx 是测试上下文。
	ctx := context.Background()
	// created、err 保存录入结果与失败原因。
	created, err := f.service.AddCandidate(ctx, 1, "卖家标题：某品牌 X1 199 包邮")
	if err != nil {
		t.Fatalf("AddCandidate: %v", err)
	}
	// _, floorErr 保存录入底价的失败原因。
	if _, floorErr := f.service.UpdateCandidateResaleFloor(ctx, 1, created.ID, 8800, "爱回收参考价"); floorErr != nil {
		t.Fatalf("录入底价: %v", floorErr)
	}
	// decisionErr 保存人工改结论的失败原因。
	if decisionErr := f.service.UpdateCandidateDecision(ctx, 1, created.ID, "pass"); decisionErr != nil {
		t.Fatalf("改结论: %v", decisionErr)
	}
	// stored、getErr 保存改结论后读回的候选与失败原因。
	stored, getErr := f.repo.Get(ctx, 1, created.ID)
	if getErr != nil {
		t.Fatalf("Get: %v", getErr)
	}
	if stored.Decision != "pass" {
		t.Fatalf("结论必须生效: %+v", stored)
	}
	if stored.ResaleFloorCents != 8800 || stored.ResaleFloorSource != "爱回收参考价" {
		t.Fatalf("改结论的整结构覆盖写回不得清空回收底价: %+v", stored)
	}
}
