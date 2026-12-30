package resale

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestCopyAdviceAISuccessAndPromptPrivacy 验证模型草稿通过校验后只追加固定瑕疵区块，且提示词不携带私有笔记或成本字段。
func TestCopyAdviceAISuccessAndPromptPrivacy(t *testing.T) {
	// textAI 返回合法标题与正文，并捕获服务传入的全部模型事实。
	textAI := &fakeStaleTextAI{copyDraft: CopyDraftText{Title: "  新标题  ", Description: "  如实描述商品情况  "}}
	// fixture 提供完整的在售、验货与公开商品事实。
	fixture := newFakeStaleFixture(t, textAI)
	fixture.facts.privateItemContext = "PRIVATE_ITEM_CONTEXT_SECRET"
	fixture.facts.buyerMessages = []string{"  能否提供序列号？  ", "   ", "配件齐全吗？"}
	// result、err 保存换题建议与调用结果，nil 上下文用于验证防御性归一。
	// nilCtx 是刻意保持为 nil 的上下文变量，用于验证被测方法的空上下文兜底分支并避免字面量 nil 触发 SA1012。
	var nilCtx context.Context
	// result、err 保存空上下文下文案建议的结果与读取错误。
	result, err := fixture.service.CopyAdvice(nilCtx, 7, 11)
	if err != nil {
		t.Fatalf("合法换题建议失败: %v", err)
	}
	if result.TextSource != AdviceTextSourceAI || result.Title != "新标题" {
		t.Fatalf("模型标题或来源未被采用: %+v", result)
	}
	// wantDescription 是自由正文加完整固定瑕疵区块的精确拼接结果。
	wantDescription := "如实描述商品情况\n【瑕疵与成色如实说明】\n边框有一处划痕"
	if result.Description != wantDescription || !result.FlawPreserved {
		t.Fatalf("模型描述或瑕疵保留不符: %q", result.Description)
	}
	if result.OriginalTitle != "平台旧标题" || result.OriginalFlaw != "边框有一处划痕" || result.WritebackAvailable {
		t.Fatalf("原始事实或零写回契约不符: %+v", result)
	}
	if result.BuyerTopicCount != 2 || textAI.copyCalls != 1 || fixture.facts.buyerMessageLimit != 30 {
		t.Fatalf("买家提问或模型调用次数不符: topics=%d calls=%d limit=%d", result.BuyerTopicCount, textAI.copyCalls, fixture.facts.buyerMessageLimit)
	}
	// wantPrompt 精确描述模型可见的公开事实集合。
	wantPrompt := CopyPrompt{
		CurrentTitle: "平台旧标题", CurrentDescription: "平台旧描述", SyncedFacts: "已同步商品事实",
		Category: "手机", ConditionNote: "九成新", Accessories: "原装线", SerialNo: "SERIAL-1",
		Unboxed: true, FlawNote: "边框有一处划痕", BuyerQuestions: []string{"能否提供序列号？", "配件齐全吗？"},
	}
	if !reflect.DeepEqual(textAI.copyPrompt, wantPrompt) {
		t.Fatalf("换题提示词字段不符: got=%+v want=%+v", textAI.copyPrompt, wantPrompt)
	}
	// promptJSON 用于同时检查字段标签与私有哨兵数值，防止结构体后续意外扩字段泄密。
	promptJSON, marshalErr := json.Marshal(textAI.copyPrompt)
	if marshalErr != nil {
		t.Fatalf("序列化换题提示词失败: %v", marshalErr)
	}
	// promptText 是便于闭集子串检查的 JSON 文本。
	promptText := string(promptJSON)
	// forbidden 包含人工私有笔记哨兵、成本字段标签和不应进入提示词的底价数值。
	for _, forbidden := range []string{"PRIVATE_ITEM_CONTEXT_SECRET", "item_context", "floor", "buy_price", "cost", "6000", "10000"} {
		if strings.Contains(promptText, forbidden) {
			t.Fatalf("换题提示词包含敏感内容 %q: %s", forbidden, promptText)
		}
	}
}

// TestCopyAdviceRejectsForbiddenWordsAndMalformedDrafts 验证十一项违禁词、大小写变体及空或超长草稿均触发整卡规则回退。
func TestCopyAdviceRejectsForbiddenWordsAndMalformedDrafts(t *testing.T) {
	// tests 覆盖标题与描述独立违规时整卡都不采用模型内容。
	tests := []struct {
		// name 是子测试名称。
		name string
		// title 是模型返回的候选标题。
		title string
		// description 是模型返回的自由描述正文。
		description string
	}{
		{name: "无瑕疵", title: "无瑕疵手机", description: "合法描述"},
		{name: "无任何瑕疵", title: "合法标题", description: "无任何瑕疵"},
		{name: "完美无瑕", title: "完美无瑕", description: "合法描述"},
		{name: "成色完美", title: "合法标题", description: "成色完美"},
		{name: "毫无划痕", title: "毫无划痕", description: "合法描述"},
		{name: "无任何问题", title: "合法标题", description: "无任何问题"},
		{name: "http引流", title: "合法标题", description: "访问http://example.invalid"},
		{name: "https引流", title: "https://example.invalid", description: "合法描述"},
		{name: "微信引流", title: "合法标题", description: "请联系微信"},
		{name: "vx引流", title: "加vx详聊", description: "合法描述"},
		{name: "qq引流", title: "合法标题", description: "联系qq"},
		{name: "VX大写", title: "合法标题", description: "联系VX"},
		{name: "QQ大写", title: "联系QQ", description: "合法描述"},
		{name: "HTTP大写", title: "合法标题", description: "HTTP://EXAMPLE.INVALID"},
		{name: "HTTPS大写", title: "HTTPS://EXAMPLE.INVALID", description: "合法描述"},
		{name: "空标题", title: "  ", description: "合法描述"},
		{name: "空描述", title: "合法标题", description: "\n\t"},
		{name: "标题超长", title: strings.Repeat("题", maxDraftTitleRunes+1), description: "合法描述"},
		{name: "描述超长", title: "合法标题", description: strings.Repeat("述", 601)},
	}
	// testCase 是当前待拒绝的模型草稿场景。
	for _, testCase := range tests {
		// t.Run 以违规原因运行独立子测试。
		t.Run(testCase.name, func(t *testing.T) {
			// textAI 提供当前违规草稿，另一字段保持合法以验证整卡一致性。
			textAI := &fakeStaleTextAI{copyDraft: CopyDraftText{Title: testCase.title, Description: testCase.description}}
			// fixture 每次独立构造，避免模型捕获和事实修改串扰。
			fixture := newFakeStaleFixture(t, textAI)
			// result、err 保存整卡回退结果。
			result, err := fixture.service.CopyAdvice(context.Background(), 7, 11)
			if err != nil {
				t.Fatalf("违规模型草稿必须安全回退: %v", err)
			}
			if result.TextSource != AdviceTextSourceRule || result.Title != "智能手机" {
				t.Fatalf("任一字段违规必须整卡回退: %+v", result)
			}
			if strings.Contains(result.Description, "合法描述") || result.AINote != "模型输出含违禁词、淡化瑕疵或超长，已使用规则文案" {
				t.Fatalf("不得保留违规卡片的模型自由正文: %+v", result)
			}
			if !result.FlawPreserved || result.WritebackAvailable {
				t.Fatalf("规则回退仍须保留瑕疵且禁止写回: %+v", result)
			}
		})
	}
}

// TestCopyAdviceLongFlawNeverTruncated 验证瑕疵区块自身超过五百字符时自由正文让位且原文完全保留。
func TestCopyAdviceLongFlawNeverTruncated(t *testing.T) {
	// longFlaw 超过模型自由正文与瑕疵区块的常规五百字符预算。
	longFlaw := strings.Repeat("瑕", 600)
	// textAI 返回正常自由正文，预算不足时不得通过 clipVisionRunes 的零值语义意外保留。
	textAI := &fakeStaleTextAI{copyDraft: CopyDraftText{Title: "AI标题", Description: "这段自由正文必须全部让位"}}
	// fixture 注入长瑕疵原文。
	fixture := newFakeStaleFixture(t, textAI)
	fixture.facts.inspection.FlawNote = longFlaw
	// result、err 保存长瑕疵拼接结果。
	result, err := fixture.service.CopyAdvice(context.Background(), 7, 11)
	if err != nil {
		t.Fatalf("长瑕疵建议失败: %v", err)
	}
	// wantDescription 是零自由正文预算下的完整瑕疵区块。
	wantDescription := "\n【瑕疵与成色如实说明】\n" + longFlaw
	if result.Description != wantDescription || !result.FlawPreserved || result.TextSource != AdviceTextSourceAI {
		t.Fatalf("长瑕疵原文被截断或自由正文未让位: runes=%d source=%q", utf8.RuneCountInString(result.Description), result.TextSource)
	}
	if utf8.RuneCountInString(result.Description) <= 500 || strings.Contains(result.Description, "这段自由正文") {
		t.Fatalf("长瑕疵结果长度或内容不符: %q", result.Description)
	}
}

// TestCopyAdviceAIErrorUsesSafeRuleText 验证模型故障不回显敏感原文，规则描述完整保留事实并替换站外引流行。
func TestCopyAdviceAIErrorUsesSafeRuleText(t *testing.T) {
	// secretAIError 模拟包含内部地址或密钥的模型错误，绝不能进入结果。
	secretAIError := errors.New("SECRET_COPY_AI_TOKEN")
	// textAI 只返回错误，不应产生可采信草稿。
	textAI := &fakeStaleTextAI{copyErr: secretAIError}
	// fixture 使用采购标题、验货配件与含引流词的采购成色备注。
	fixture := newFakeStaleFixture(t, textAI)
	fixture.facts.purchase.Accessories = "  "
	fixture.facts.purchase.ConditionNote = "  九成新，联系微信  "
	// result、err 保存安全规则回退结果。
	result, err := fixture.service.CopyAdvice(context.Background(), 7, 11)
	if err != nil {
		t.Fatalf("模型失败必须回退而非失败: %v", err)
	}
	// wantDescription 依次包含替换后的成色行、验货配件行和完整瑕疵区块。
	wantDescription := "成色详见实物验货说明\n配件：验货配件\n【瑕疵与成色如实说明】\n边框有一处划痕"
	if result.TextSource != AdviceTextSourceRule || result.Description != wantDescription {
		t.Fatalf("规则描述拼接不符: %+v", result)
	}
	if result.AINote != "模型调用失败，已使用规则文案" || strings.Contains(result.AINote, secretAIError.Error()) || strings.Contains(result.Description, "微信") {
		t.Fatalf("模型故障或引流内容泄漏: %+v", result)
	}
}

// TestCopyAdviceRuleTitleAndEmptyBaseFallbacks 验证规则标题三级回退与空基础描述时瑕疵区块不保留前导换行。
func TestCopyAdviceRuleTitleAndEmptyBaseFallbacks(t *testing.T) {
	// tests 分别验证采购标题、类目和固定名称三个来源。
	tests := []struct {
		// name 是子测试名称。
		name string
		// purchaseTitle 是采购标题事实。
		purchaseTitle string
		// category 是采购类目事实。
		category string
		// wantTitle 是期望规则标题。
		wantTitle string
	}{
		{name: "采购标题优先", purchaseTitle: "  采购标题  ", category: "类目", wantTitle: "采购标题"},
		{name: "空标题回退类目", purchaseTitle: "  ", category: "  数码类目  ", wantTitle: "数码类目"},
		{name: "标题类目均空", purchaseTitle: "", category: "", wantTitle: "闲置实物商品"},
	}
	// testCase 是当前规则标题来源场景。
	for _, testCase := range tests {
		// t.Run 以来源级别运行独立子测试。
		t.Run(testCase.name, func(t *testing.T) {
			// fixture 不配置模型，并清空所有基础描述行使瑕疵独占描述。
			fixture := newFakeStaleFixture(t, nil)
			fixture.facts.purchase.Title = testCase.purchaseTitle
			fixture.facts.purchase.Category = testCase.category
			fixture.facts.purchase.ConditionNote = ""
			fixture.facts.purchase.Accessories = ""
			fixture.facts.inspection.Accessories = ""
			// result、err 保存规则标题与空基础描述结果。
			result, err := fixture.service.CopyAdvice(context.Background(), 7, 11)
			if err != nil {
				t.Fatalf("规则回退失败: %v", err)
			}
			if result.Title != testCase.wantTitle || result.Description != "【瑕疵与成色如实说明】\n边框有一处划痕" {
				t.Fatalf("标题回退或空基础描述不符: %+v", result)
			}
		})
	}
}

// TestCopyAdviceMissingInspectionAndPromptTruncation 验证无验货记录正常继续、原始标题回退与公开事实长度上限。
func TestCopyAdviceMissingInspectionAndPromptTruncation(t *testing.T) {
	// textAI 返回不含瑕疵重复内容的合法草稿，无验货记录时 FlawPreserved 仍应为 true。
	textAI := &fakeStaleTextAI{copyDraft: CopyDraftText{Title: "AI标题", Description: "AI描述"}}
	// fixture 模拟验货不存在和平台标题为空，采购配件也为空。
	fixture := newFakeStaleFixture(t, textAI)
	fixture.facts.inspectionErr = ErrInspectionNotFound
	fixture.facts.copyFacts.Title = "  "
	fixture.facts.copyFacts.Description = strings.Repeat("描", 650)
	fixture.facts.copyFacts.SyncedContext = strings.Repeat("同", 850) + "PRIVATE_ITEM_CONTEXT_SECRET"
	fixture.facts.purchase.Accessories = ""
	// result、err 保存无验货记录的建议。
	result, err := fixture.service.CopyAdvice(context.Background(), 7, 11)
	if err != nil {
		t.Fatalf("无验货记录不得阻断换题: %v", err)
	}
	if result.OriginalTitle != "智能手机" || result.OriginalFlaw != "" || !result.FlawPreserved || result.Description != "AI描述" {
		t.Fatalf("无验货记录的原始事实处理不符: %+v", result)
	}
	if utf8.RuneCountInString(textAI.copyPrompt.CurrentDescription) != 600 || utf8.RuneCountInString(textAI.copyPrompt.SyncedFacts) != 800 {
		t.Fatalf("公开事实截断长度不符: description=%d synced=%d", utf8.RuneCountInString(textAI.copyPrompt.CurrentDescription), utf8.RuneCountInString(textAI.copyPrompt.SyncedFacts))
	}
	if textAI.copyPrompt.Accessories != "" || textAI.copyPrompt.FlawNote != "" || textAI.copyPrompt.SerialNo != "" || textAI.copyPrompt.Unboxed || textAI.copyPrompt.BuyerQuestions == nil {
		t.Fatalf("验货零值或非 nil 提问契约不符: %+v", textAI.copyPrompt)
	}
}

// TestCopyAdvicePreflightErrors 验证采购身份与三个本地事实端口错误按约定原样透传且不调用模型。
func TestCopyAdvicePreflightErrors(t *testing.T) {
	// sentinel 是用于断言普通存储故障原样透传的固定错误。
	sentinel := errors.New("本地事实读取失败")
	// tests 每项只改变一个前置条件。
	tests := []struct {
		// name 是子测试名称。
		name string
		// prepare 在独立夹具上注入故障。
		prepare func(*fakeStaleFixture)
		// want 是必须返回的错误哨兵。
		want error
	}{
		{name: "采购单不存在", prepare: func(f *fakeStaleFixture) { f.facts.purchaseErr = ErrPurchaseNotFound }, want: ErrPurchaseNotFound},
		{name: "采购单非在售", prepare: func(f *fakeStaleFixture) { f.facts.purchase.Status = "sold" }, want: ErrListedPurchaseNotListed},
		{name: "上架账号为空", prepare: func(f *fakeStaleFixture) { f.facts.purchase.ListedCookieID = " " }, want: ErrListedPurchaseNotListed},
		{name: "商品标识为空", prepare: func(f *fakeStaleFixture) { f.facts.purchase.ListedItemID = " " }, want: ErrListedItemIDMissing},
		{name: "验货读取失败", prepare: func(f *fakeStaleFixture) { f.facts.inspectionErr = sentinel }, want: sentinel},
		{name: "文案事实读取失败", prepare: func(f *fakeStaleFixture) { f.facts.copyFactsErr = sentinel }, want: sentinel},
		{name: "买家消息读取失败", prepare: func(f *fakeStaleFixture) { f.facts.buyerMessagesErr = sentinel }, want: sentinel},
	}
	// testCase 是当前前置失败场景。
	for _, testCase := range tests {
		// t.Run 以失败位置运行独立子测试。
		t.Run(testCase.name, func(t *testing.T) {
			// textAI 记录前置失败时是否发生禁止的模型调用。
			textAI := &fakeStaleTextAI{copyDraft: CopyDraftText{Title: "AI标题", Description: "AI描述"}}
			// fixture 是本场景独占夹具。
			fixture := newFakeStaleFixture(t, textAI)
			testCase.prepare(fixture)
			// err 是服务应透传的前置错误。
			_, err := fixture.service.CopyAdvice(context.Background(), 7, 11)
			if !errors.Is(err, testCase.want) {
				t.Fatalf("前置错误不符: got=%v want=%v", err, testCase.want)
			}
			if textAI.copyCalls != 0 {
				t.Fatal("前置失败不得调用换题模型")
			}
		})
	}
}

// TestHasForbiddenCopyWordEmpty 验证空文本不命中闭集，避免把合法空值误判为违禁内容。
func TestHasForbiddenCopyWordEmpty(t *testing.T) {
	if hasForbiddenCopyWord("") {
		t.Fatal("空文本不得命中违禁词")
	}
}
