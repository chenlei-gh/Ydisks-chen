package readiness

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// draftTestCategory 是草拟用例统一使用的主营品类文本；全仓不存在账号级主营品类字段，因此它必须由使用者输入。
const draftTestCategory = "数码配件"

// draftTestCookieID 是草拟用例统一使用的账号标识；它只用于定位账号级配置归属。
const draftTestCookieID = "cid"

// newDraftTestService 用一组替身装配草拟用例，并要求装配成功。
// fakes 是替身集合；返回值是已装配的用例。
func newDraftTestService(t *testing.T, fakes *readinessFakes) *Service {
	t.Helper()
	// service、buildErr 保存装配结果与装配失败原因。
	service, buildErr := newReadinessService(fakes)
	if buildErr != nil {
		t.Fatalf("装配草拟用例失败: %v", buildErr)
	}
	return service
}

// TestDraftShopContentRejectsInvalidArguments 验证参数校验先于任何端口调用，非法参数下一律零模型调用。
func TestDraftShopContentRejectsInvalidArguments(t *testing.T) {
	// cases 是「名称、用户标识、账号标识、主营品类」组合；每一组都至少有一项不满足前置条件。
	cases := []struct {
		// name 是子测试名称。
		name string
		// userID 是草拟发起用户主键。
		userID int64
		// cookieID 是待定位的账号标识。
		cookieID string
		// category 是使用者输入的主营品类。
		category string
	}{
		{name: "用户标识为零", userID: 0, cookieID: draftTestCookieID, category: draftTestCategory},
		{name: "用户标识为负", userID: -1, cookieID: draftTestCookieID, category: draftTestCategory},
		{name: "账号标识为空", userID: readinessTestUserID, cookieID: "", category: draftTestCategory},
		{name: "账号标识全为空白", userID: readinessTestUserID, cookieID: "   \t ", category: draftTestCategory},
		{name: "主营品类为空", userID: readinessTestUserID, cookieID: draftTestCookieID, category: ""},
		{name: "主营品类全为空白", userID: readinessTestUserID, cookieID: draftTestCookieID, category: "  \n "},
	}
	// testCase 是当前遍历的参数组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// fakes 是默认全部健康的替身集合；参数非法时不得触碰任何端口。
			fakes := newReadinessFakes()
			// service 是已装配的草拟用例。
			service := newDraftTestService(t, fakes)
			// draft、draftErr 保存草拟结果与失败原因。
			draft, draftErr := service.DraftShopContent(context.Background(), testCase.userID, testCase.cookieID, testCase.category)
			if !errors.Is(draftErr, ErrInvalidRequest) {
				t.Fatalf("失败原因=%v want=%v", draftErr, ErrInvalidRequest)
			}
			if draft.Category != "" || draft.Keywords != nil || draft.Notices != nil {
				t.Fatalf("参数非法时不得返回任何草拟内容: %+v", draft)
			}
			if fakes.drafter.calls != 0 || fakes.draftContext.ownedCalls != 0 {
				t.Fatalf("参数非法时不得调用端口: drafter=%d owned=%d", fakes.drafter.calls, fakes.draftContext.ownedCalls)
			}
		})
	}
}

// TestDraftShopContentRejectsUnownedAccount 验证账号不归属或归属校验失败时返回账号不存在，且零模型调用。
func TestDraftShopContentRejectsUnownedAccount(t *testing.T) {
	// cases 是「名称、归属结论、归属错误」组合；两者都必须走账号不存在路径且不调用模型。
	cases := []struct {
		// name 是子测试名称。
		name string
		// owned 是归属端口预设返回的结论。
		owned bool
		// ownedErr 是归属端口预设返回的错误。
		ownedErr error
	}{
		{name: "账号不归属当前用户", owned: false, ownedErr: nil},
		{name: "归属校验读取失败", owned: false, ownedErr: errReadinessPortFailure},
	}
	// testCase 是当前遍历的归属组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// fakes 是把归属端口置为当前组合的替身集合。
			fakes := newReadinessFakes()
			fakes.draftContext.owned = testCase.owned
			fakes.draftContext.ownedErr = testCase.ownedErr
			// service 是已装配的草拟用例。
			service := newDraftTestService(t, fakes)
			// draft、draftErr 保存草拟结果与失败原因。
			draft, draftErr := service.DraftShopContent(context.Background(), readinessTestUserID, draftTestCookieID, draftTestCategory)
			if !errors.Is(draftErr, ErrAccountNotFound) {
				t.Fatalf("失败原因=%v want=%v", draftErr, ErrAccountNotFound)
			}
			if draft.Category != "" || draft.Notices != nil {
				t.Fatalf("账号不归属时不得返回任何草拟内容: %+v", draft)
			}
			if fakes.drafter.calls != 0 {
				t.Fatalf("账号不归属时不得调用模型: calls=%d", fakes.drafter.calls)
			}
			if fakes.draftContext.ownedCalls != 1 {
				t.Fatalf("归属校验次数=%d want=1", fakes.draftContext.ownedCalls)
			}
		})
	}
}

// TestDraftShopContentPropagatesForbidden 验证归属校验报告权限拒绝时原样透传，不改写成账号不存在。
func TestDraftShopContentPropagatesForbidden(t *testing.T) {
	// fakes 是把归属端口置为权限拒绝的替身集合。
	fakes := newReadinessFakes()
	fakes.draftContext.ownedErr = ErrForbidden
	// service 是已装配的草拟用例。
	service := newDraftTestService(t, fakes)
	// draft、draftErr 保存草拟结果与失败原因。
	draft, draftErr := service.DraftShopContent(context.Background(), readinessTestUserID, draftTestCookieID, draftTestCategory)
	if !errors.Is(draftErr, ErrForbidden) {
		t.Fatalf("失败原因=%v want=%v", draftErr, ErrForbidden)
	}
	if draft.Category != "" {
		t.Fatalf("权限拒绝时不得返回草拟内容: %+v", draft)
	}
	if fakes.drafter.calls != 0 {
		t.Fatalf("权限拒绝时不得调用模型: calls=%d", fakes.drafter.calls)
	}
}

// TestDraftShopContentRejectsUnassembledService 验证草拟依赖缺失时返回服务未启用，不留下半可用对象。
func TestDraftShopContentRejectsUnassembledService(t *testing.T) {
	// fakes 是默认全部健康的替身集合。
	fakes := newReadinessFakes()
	// cases 是「名称、草拟用例构造」组合；每个组合都缺一项草拟必需依赖。
	cases := []struct {
		// name 是子测试名称。
		name string
		// build 构造缺失依赖的草拟用例。
		build func() *Service
	}{
		{name: "草拟上下文端口缺失", build: func() *Service {
			return &Service{drafter: fakes.drafter}
		}},
		{name: "草拟端口缺失", build: func() *Service {
			return &Service{draftContext: fakes.draftContext}
		}},
		{name: "用例本身为 nil", build: func() *Service {
			return nil
		}},
	}
	// testCase 是当前遍历的依赖缺失组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// service 是缺失依赖的草拟用例。
			service := testCase.build()
			// draft、draftErr 保存草拟结果与失败原因。
			draft, draftErr := service.DraftShopContent(context.Background(), readinessTestUserID, draftTestCookieID, draftTestCategory)
			if !errors.Is(draftErr, ErrUnavailable) {
				t.Fatalf("失败原因=%v want=%v", draftErr, ErrUnavailable)
			}
			if draft.Category != "" {
				t.Fatalf("依赖缺失时不得返回草拟内容: %+v", draft)
			}
			if fakes.drafter.calls != 0 || fakes.draftContext.ownedCalls != 0 {
				t.Fatalf("依赖缺失时不得调用端口: drafter=%d owned=%d", fakes.drafter.calls, fakes.draftContext.ownedCalls)
			}
		})
	}
}

// TestDraftShopContentPropagatesExistingConfigFailure 验证既有配置读取失败时原样透传，且不调用模型。
func TestDraftShopContentPropagatesExistingConfigFailure(t *testing.T) {
	// cases 是「名称、把哪个既有配置读取置为失败」组合；两者都必须先于模型调用完成。
	cases := []struct {
		// name 是子测试名称。
		name string
		// breakRead 把指定既有配置读取置为失败。
		breakRead func(fakes *readinessFakes)
	}{
		{name: "既有默认回复读取失败", breakRead: func(fakes *readinessFakes) {
			fakes.draftContext.defaultReplyErr = errReadinessPortFailure
		}},
		{name: "既有店铺规则读取失败", breakRead: func(fakes *readinessFakes) {
			fakes.draftContext.shopRulesErr = errReadinessPortFailure
		}},
	}
	// testCase 是当前遍历的既有配置失败组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// fakes 是把指定既有配置读取置为失败的替身集合。
			fakes := newReadinessFakes()
			testCase.breakRead(fakes)
			// service 是已装配的草拟用例。
			service := newDraftTestService(t, fakes)
			// draft、draftErr 保存草拟结果与失败原因。
			draft, draftErr := service.DraftShopContent(context.Background(), readinessTestUserID, draftTestCookieID, draftTestCategory)
			if !errors.Is(draftErr, errReadinessPortFailure) {
				t.Fatalf("既有配置读取失败必须原样透传: %v", draftErr)
			}
			if draft.Category != "" {
				t.Fatalf("既有配置读取失败时不得返回草拟内容: %+v", draft)
			}
			if fakes.drafter.calls != 0 {
				t.Fatalf("既有配置读取失败时不得调用模型: calls=%d", fakes.drafter.calls)
			}
		})
	}
}

// TestDraftShopContentMapsDrafterFailure 验证模型调用失败一律收敛为草拟不可用，不回显上游报错。
func TestDraftShopContentMapsDrafterFailure(t *testing.T) {
	// fakes 是把草拟端口置为失败的替身集合。
	fakes := newReadinessFakes()
	fakes.drafter.err = errors.New("上游返回 500: sk-secret-do-not-echo")
	// service 是已装配的草拟用例。
	service := newDraftTestService(t, fakes)
	// draft、draftErr 保存草拟结果与失败原因。
	draft, draftErr := service.DraftShopContent(context.Background(), readinessTestUserID, draftTestCookieID, draftTestCategory)
	if !errors.Is(draftErr, ErrDraftUnavailable) {
		t.Fatalf("失败原因=%v want=%v", draftErr, ErrDraftUnavailable)
	}
	if strings.Contains(draftErr.Error(), "sk-secret-do-not-echo") {
		t.Fatalf("失败原因不得回显上游原始报错: %v", draftErr)
	}
	if draft.Category != "" || draft.Notices != nil {
		t.Fatalf("模型失败时不得返回草拟内容: %+v", draft)
	}
	if fakes.drafter.calls != 1 {
		t.Fatalf("模型调用次数=%d want=1", fakes.drafter.calls)
	}
}

// TestDraftShopContentMergesExistingConfig 验证草拟结果合并既有配置事实、归一品类并给出四条固定声明。
func TestDraftShopContentMergesExistingConfig(t *testing.T) {
	// fakes 是预设了既有配置与模型建议的替身集合。
	fakes := newReadinessFakes()
	fakes.draftContext.defaultReply = "当前默认回复正文"
	fakes.draftContext.shopRules = "当前店铺规则正文"
	fakes.drafter.suggestion = DraftSuggestion{
		Keywords:     []DraftKeyword{{Keyword: "  在吗  ", Reply: "  您好，请问需要什么  "}},
		DefaultReply: "  草拟默认回复  ",
		ShopRules:    "  草拟店铺规则  ",
		DeliveryTemplates: []DraftDeliveryTemplate{
			{Name: "  模板甲  ", Messages: []string{"  第一条  ", "   ", "第二条"}},
		},
	}
	// service 是已装配的草拟用例。
	service := newDraftTestService(t, fakes)
	// draft、draftErr 保存草拟结果与失败原因。
	draft, draftErr := service.DraftShopContent(context.Background(), readinessTestUserID, draftTestCookieID, "  数码配件  ")
	if draftErr != nil {
		t.Fatalf("草拟失败: %v", draftErr)
	}
	if fakes.drafter.gotCategory != draftTestCategory {
		t.Fatalf("传入模型的品类=%q want=%q", fakes.drafter.gotCategory, draftTestCategory)
	}
	if draft.Category != draftTestCategory {
		t.Fatalf("结果品类=%q want=%q", draft.Category, draftTestCategory)
	}
	if draft.DefaultReply != "草拟默认回复" || draft.ShopRules != "草拟店铺规则" {
		t.Fatalf("模型建议未去空白: %+v", draft)
	}
	if draft.ExistingDefaultReply != "当前默认回复正文" || draft.ExistingShopRules != "当前店铺规则正文" {
		t.Fatalf("既有配置未透传: %+v", draft)
	}
	if len(draft.Keywords) != 1 || draft.Keywords[0].Keyword != "在吗" || draft.Keywords[0].Reply != "您好，请问需要什么" {
		t.Fatalf("关键词未归一: %+v", draft.Keywords)
	}
	if len(draft.DeliveryTemplates) != 1 || draft.DeliveryTemplates[0].Name != "模板甲" {
		t.Fatalf("发货模板未归一: %+v", draft.DeliveryTemplates)
	}
	if len(draft.DeliveryTemplates[0].Messages) != 2 {
		t.Fatalf("发货模板消息未丢弃空条目: %+v", draft.DeliveryTemplates[0].Messages)
	}
	if len(draft.Notices) != len(draftNotices) {
		t.Fatalf("声明条数=%d want=%d", len(draft.Notices), len(draftNotices))
	}
	// index、notice 分别是当前比对的声明下标与期望文本。
	for index, notice := range draftNotices {
		if draft.Notices[index] != notice {
			t.Fatalf("第 %d 条声明=%q want=%q", index, draft.Notices[index], notice)
		}
	}
}

// TestDraftShopContentReturnsIndependentNotices 验证返回的声明切片与包级声明互不共享底层数组。
func TestDraftShopContentReturnsIndependentNotices(t *testing.T) {
	// original 是包级声明的首条文本，用于在篡改后比对是否被污染。
	original := draftNotices[0]
	// fakes 是默认全部健康的替身集合。
	fakes := newReadinessFakes()
	// service 是已装配的草拟用例。
	service := newDraftTestService(t, fakes)
	// draft、draftErr 保存草拟结果与失败原因。
	draft, draftErr := service.DraftShopContent(context.Background(), readinessTestUserID, draftTestCookieID, draftTestCategory)
	if draftErr != nil {
		t.Fatalf("草拟失败: %v", draftErr)
	}
	draft.Notices[0] = "篡改后的声明"
	if draftNotices[0] != original {
		t.Fatalf("返回的声明切片污染了包级声明: %q", draftNotices[0])
	}
}

// TestDraftShopContentKeepsEmptySlicesNotNil 验证模型给出空建议时结果切片仍为非 nil，避免序列化成 null。
func TestDraftShopContentKeepsEmptySlicesNotNil(t *testing.T) {
	// fakes 是模型建议全为空的替身集合。
	fakes := newReadinessFakes()
	fakes.drafter.suggestion = DraftSuggestion{}
	// service 是已装配的草拟用例。
	service := newDraftTestService(t, fakes)
	// draft、draftErr 保存草拟结果与失败原因。
	draft, draftErr := service.DraftShopContent(context.Background(), readinessTestUserID, draftTestCookieID, draftTestCategory)
	if draftErr != nil {
		t.Fatalf("草拟失败: %v", draftErr)
	}
	if draft.Keywords == nil || len(draft.Keywords) != 0 {
		t.Fatalf("关键词建议必须是非 nil 空切片: %+v", draft.Keywords)
	}
	if draft.DeliveryTemplates == nil || len(draft.DeliveryTemplates) != 0 {
		t.Fatalf("发货模板建议必须是非 nil 空切片: %+v", draft.DeliveryTemplates)
	}
	if draft.DefaultReply != "" || draft.ShopRules != "" {
		t.Fatalf("模型未给出正文时必须保持空串: %+v", draft)
	}
}

// TestNormalizeDraftKeywordsDropsBlankAndTrims 验证关键词归一：丢弃空白条目，其余去除首尾空白。
func TestNormalizeDraftKeywordsDropsBlankAndTrims(t *testing.T) {
	// cases 是「名称、原始建议、期望结果」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// keywords 是模型返回的原始关键词建议。
		keywords []DraftKeyword
		// want 是归一后应得到的关键词建议。
		want []DraftKeyword
	}{
		{name: "nil 输入返回空切片", keywords: nil, want: []DraftKeyword{}},
		{
			name:     "丢弃关键词为空的条目",
			keywords: []DraftKeyword{{Keyword: "  ", Reply: "回复"}, {Keyword: "在吗", Reply: "在的"}},
			want:     []DraftKeyword{{Keyword: "在吗", Reply: "在的"}},
		},
		{
			name:     "丢弃回复为空的条目",
			keywords: []DraftKeyword{{Keyword: "在吗", Reply: " \t "}, {Keyword: "包邮", Reply: "包邮的"}},
			want:     []DraftKeyword{{Keyword: "包邮", Reply: "包邮的"}},
		},
		{
			name:     "全部为空白时返回空切片",
			keywords: []DraftKeyword{{Keyword: "", Reply: ""}},
			want:     []DraftKeyword{},
		},
		{
			name:     "去首尾空白但保留内部空白",
			keywords: []DraftKeyword{{Keyword: "  发货 时间  ", Reply: "  24 小时内  "}},
			want:     []DraftKeyword{{Keyword: "发货 时间", Reply: "24 小时内"}},
		},
	}
	// testCase 是当前遍历的归一组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// got 是归一后的关键词建议。
			got := normalizeDraftKeywords(testCase.keywords)
			if got == nil {
				t.Fatal("归一结果必须是非 nil 切片")
			}
			if len(got) != len(testCase.want) {
				t.Fatalf("归一条数=%d want=%d", len(got), len(testCase.want))
			}
			// index、want 是当前比对的归一结果下标与期望条目。
			for index, want := range testCase.want {
				if got[index] != want {
					t.Fatalf("第 %d 条=%+v want=%+v", index, got[index], want)
				}
			}
		})
	}
}

// TestNormalizeDraftTemplatesDropsBlankAndTrims 验证发货模板归一：丢弃名称为空或无可用消息的模板。
func TestNormalizeDraftTemplatesDropsBlankAndTrims(t *testing.T) {
	// cases 是「名称、原始建议、期望结果」组合。
	cases := []struct {
		// name 是子测试名称。
		name string
		// templates 是模型返回的原始发货模板建议。
		templates []DraftDeliveryTemplate
		// want 是归一后应得到的发货模板建议。
		want []DraftDeliveryTemplate
	}{
		{name: "nil 输入返回空切片", templates: nil, want: []DraftDeliveryTemplate{}},
		{
			name:      "丢弃名称为空的模板",
			templates: []DraftDeliveryTemplate{{Name: "  ", Messages: []string{"消息"}}, {Name: "模板甲", Messages: []string{"消息"}}},
			want:      []DraftDeliveryTemplate{{Name: "模板甲", Messages: []string{"消息"}}},
		},
		{
			name:      "丢弃没有任何可用消息的模板",
			templates: []DraftDeliveryTemplate{{Name: "模板甲", Messages: []string{"", "  "}}, {Name: "模板乙", Messages: []string{"消息"}}},
			want:      []DraftDeliveryTemplate{{Name: "模板乙", Messages: []string{"消息"}}},
		},
		{
			name:      "消息列表为 nil 时整套丢弃",
			templates: []DraftDeliveryTemplate{{Name: "模板甲"}},
			want:      []DraftDeliveryTemplate{},
		},
		{
			name:      "保留发送顺序并丢弃空白消息",
			templates: []DraftDeliveryTemplate{{Name: "  模板甲  ", Messages: []string{"  第一条  ", "   ", "第二条"}}},
			want:      []DraftDeliveryTemplate{{Name: "模板甲", Messages: []string{"第一条", "第二条"}}},
		},
	}
	// testCase 是当前遍历的归一组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// got 是归一后的发货模板建议。
			got := normalizeDraftTemplates(testCase.templates)
			if got == nil {
				t.Fatal("归一结果必须是非 nil 切片")
			}
			if len(got) != len(testCase.want) {
				t.Fatalf("归一套数=%d want=%d", len(got), len(testCase.want))
			}
			// index、want 是当前比对的归一结果下标与期望模板。
			for index, want := range testCase.want {
				if got[index].Name != want.Name {
					t.Fatalf("第 %d 套名称=%q want=%q", index, got[index].Name, want.Name)
				}
				if len(got[index].Messages) != len(want.Messages) {
					t.Fatalf("第 %d 套消息数=%d want=%d", index, len(got[index].Messages), len(want.Messages))
				}
				// messageIndex、wantMessage 分别是当前比对的消息下标与期望文本。
				for messageIndex, wantMessage := range want.Messages {
					if got[index].Messages[messageIndex] != wantMessage {
						t.Fatalf("第 %d 套第 %d 条消息=%q want=%q", index, messageIndex, got[index].Messages[messageIndex], wantMessage)
					}
				}
			}
		})
	}
}

// TestDraftNoticesCarryWriteSemantics 验证固定声明恰好四条，并逐条交代写入语义红线。
func TestDraftNoticesCarryWriteSemantics(t *testing.T) {
	if len(draftNotices) != 4 {
		t.Fatalf("声明条数=%d want=4", len(draftNotices))
	}
	// joined 是把四条声明拼成一段文本，便于逐条核对必须交代的写入语义。
	joined := strings.Join(draftNotices, "\n")
	// required 是四条声明必须各自覆盖的写入语义关键词。
	required := []string{"不会写入任何配置", "关键词只能追加", "整行覆盖", "用户级归属"}
	// keyword 是当前核对的写入语义关键词。
	for _, keyword := range required {
		if !strings.Contains(joined, keyword) {
			t.Fatalf("声明缺少写入语义说明: %s", keyword)
		}
	}
}
