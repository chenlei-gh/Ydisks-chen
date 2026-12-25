package resale

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// screeningKeywordsOfLength 生成 count 条、每条 runes 个字符的关键词集合，用于构造筛选护栏的边界输入。
// count 是条目数；runes 是每条关键词的字符数；返回值可直接写入任意一张筛选关键词表。
func screeningKeywordsOfLength(count, runes int) []string {
	// out 保存生成的关键词集合。
	out := make([]string, 0, count)
	// index 是当前生成的条目序号。
	for index := 0; index < count; index++ {
		out = append(out, strings.Repeat("词", runes))
	}
	return out
}

// TestSaveCostSettingsScreeningRuleValidation 验证第五批新增的筛选护栏校验。
// 覆盖买入上限与最低毛利非负、压货天数非负、四张关键词表的条目数与单项长度上限；
// 校验失败必须不写库，恰好等于上限必须放行并逐字往返。
func TestSaveCostSettingsScreeningRuleValidation(t *testing.T) {
	// overCount 是比条目数上限多一条的条目数。
	overCount := maxScreeningKeywordCount + 1
	// overRunes 是比单项长度上限多一个字符的字符数。
	overRunes := maxScreeningKeywordRunes + 1
	// cases 是「名称、改写方式、期望错误片段」组合；wantMessage 为空表示该用例必须通过校验。
	cases := []struct {
		// name 是子测试名称。
		name string
		// mutate 按用例改写成本参数。
		mutate func(*CostSettings)
		// wantMessage 是期望的错误提示片段；空串表示必须通过校验。
		wantMessage string
	}{
		{
			name:        "买入上限为负",
			mutate:      func(settings *CostSettings) { settings.MaxBuyPriceCents = -1 },
			wantMessage: "买入上限与最低毛利不能为负数",
		},
		{
			name:        "最低毛利为负",
			mutate:      func(settings *CostSettings) { settings.MinProfitCents = -1 },
			wantMessage: "买入上限与最低毛利不能为负数",
		},
		{
			name:        "压货天数为负",
			mutate:      func(settings *CostSettings) { settings.PressureDays = -1 },
			wantMessage: "压货天数不能为负数",
		},
		{
			name: "类目白名单条目超上限",
			mutate: func(settings *CostSettings) {
				settings.AllowedCategories = screeningKeywordsOfLength(overCount, 1)
			},
			wantMessage: fmt.Sprintf("类目白名单最多 %d 条", maxScreeningKeywordCount),
		},
		{
			name: "品牌黑名单条目超上限",
			mutate: func(settings *CostSettings) {
				settings.BannedBrandKeywords = screeningKeywordsOfLength(overCount, 1)
			},
			wantMessage: fmt.Sprintf("品牌黑名单最多 %d 条", maxScreeningKeywordCount),
		},
		{
			name: "需资质关键词条目超上限",
			mutate: func(settings *CostSettings) {
				settings.RequireQualified = screeningKeywordsOfLength(overCount, 1)
			},
			wantMessage: fmt.Sprintf("需资质关键词最多 %d 条", maxScreeningKeywordCount),
		},
		{
			name: "虚拟商品关键词条目超上限",
			mutate: func(settings *CostSettings) {
				settings.VirtualKeywords = screeningKeywordsOfLength(overCount, 1)
			},
			wantMessage: fmt.Sprintf("虚拟商品关键词最多 %d 条", maxScreeningKeywordCount),
		},
		{
			name: "类目白名单单项超上限",
			mutate: func(settings *CostSettings) {
				settings.AllowedCategories = screeningKeywordsOfLength(1, overRunes)
			},
			wantMessage: fmt.Sprintf("类目白名单单项不超过 %d 个字符", maxScreeningKeywordRunes),
		},
		{
			name: "品牌黑名单单项超上限",
			mutate: func(settings *CostSettings) {
				settings.BannedBrandKeywords = screeningKeywordsOfLength(1, overRunes)
			},
			wantMessage: fmt.Sprintf("品牌黑名单单项不超过 %d 个字符", maxScreeningKeywordRunes),
		},
		{
			name: "需资质关键词单项超上限",
			mutate: func(settings *CostSettings) {
				settings.RequireQualified = screeningKeywordsOfLength(1, overRunes)
			},
			wantMessage: fmt.Sprintf("需资质关键词单项不超过 %d 个字符", maxScreeningKeywordRunes),
		},
		{
			name: "虚拟商品关键词单项超上限",
			mutate: func(settings *CostSettings) {
				settings.VirtualKeywords = screeningKeywordsOfLength(1, overRunes)
			},
			wantMessage: fmt.Sprintf("虚拟商品关键词单项不超过 %d 个字符", maxScreeningKeywordRunes),
		},
		{
			name: "四张表同时达到条目与单项上限",
			mutate: func(settings *CostSettings) {
				// keywords 是恰好等于条目数上限、每条恰好等于单项长度上限的关键词集合。
				keywords := screeningKeywordsOfLength(maxScreeningKeywordCount, maxScreeningKeywordRunes)
				settings.AllowedCategories = keywords
				settings.BannedBrandKeywords = keywords
				settings.RequireQualified = keywords
				settings.VirtualKeywords = keywords
			},
			wantMessage: "",
		},
		{
			name:        "零值护栏不限制",
			mutate:      func(settings *CostSettings) { settings.PressureDays = 0 },
			wantMessage: "",
		},
	}
	// testCase 是当前遍历的校验分支。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// f 保存本子测试独占的夹具。
			f := newLedgerFixture(t)
			// input 是待校验的成本参数；改写前是全零值，避免其他字段干扰当前分支。
			input := CostSettings{UserID: 1}
			testCase.mutate(&input)
			// saved、err 保存保存结果与失败原因。
			saved, err := f.service.SaveCostSettings(context.Background(), input)
			if testCase.wantMessage == "" {
				if err != nil {
					t.Fatalf("恰好等于上限必须放行: %v", err)
				}
				if f.costs.upsertCalls != 1 {
					t.Fatalf("通过校验必须写库一次，upsertCalls=%d", f.costs.upsertCalls)
				}
				if len(saved.AllowedCategories) != len(input.AllowedCategories) ||
					len(saved.BannedBrandKeywords) != len(input.BannedBrandKeywords) ||
					len(saved.RequireQualified) != len(input.RequireQualified) ||
					len(saved.VirtualKeywords) != len(input.VirtualKeywords) {
					t.Fatalf("四张表必须逐条往返: %+v", saved)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), testCase.wantMessage) {
				t.Fatalf("应拒绝并提示 %q，got %+v err=%v", testCase.wantMessage, saved, err)
			}
			// validationErr 保存按输入校验错误断言的结果；护栏校验失败必须是 400 而不是 500。
			var validationErr *ValidationError
			if !errors.As(err, &validationErr) {
				t.Fatalf("护栏校验失败必须返回输入校验错误: %v", err)
			}
			if f.costs.upsertCalls != 0 {
				t.Fatalf("校验失败不应写库，upsertCalls=%d", f.costs.upsertCalls)
			}
		})
	}
}
