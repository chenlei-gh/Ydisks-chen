package adapter

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// briefTextAIHarnessOptions 控制简报点评测试环境写入哪些 AI 连接设置；用于构造「未配置」的各种缺项形态。
type briefTextAIHarnessOptions struct {
	// omitURL 为 true 时把 ai_api_url 显式写为空串；迁移已种子默认地址，省略写入不等于未配置。
	omitURL bool
	// omitKey 为 true 时不写入 ai_api_key，模拟密钥未配置。
	omitKey bool
	// model 是写入 ai_model 的重型层模型名；空串会显式清空种子默认值，模拟模型未配置。
	model string
	// lightModel 是写入 ai_light_model 的轻量层模型名；空串显式写入，保证回退分支确定性。
	lightModel string
}

// briefTextAIHarness 是简报点评文本模型的测试环境：临时库、用户、设置、替身服务器与注入客户端工厂的适配器。
type briefTextAIHarness struct {
	// ai 是待测的简报点评文本模型适配器，出站请求被导向替身服务器。
	ai *ResaleBriefTextAI
	// recorder 是内存记账替身，用于断言每次调用恰好记一次账及受控失败标签。
	recorder *fakeResaleAIUsageRecorder
	// requests 是替身服务器的请求记录器，用于断言请求次数与请求体。
	requests *staleTextAIRequests
	// userID 是发起请求的合法用户主键。
	userID int64
	// store 是临时数据库入口，供需要真实账本或额外造数的测试使用。
	store *db.Store
	// settings 是设置适配器，供测试在构造后追加或覆盖设置。
	settings *SettingsRepository
}

// newBriefTextAIHarness 构造简报点评测试环境：启动替身服务器、按选项写入连接设置、装配注入客户端工厂的适配器。
// handler 自定义替身服务器的响应；options 决定哪些连接项缺省。测试结束时替身服务器与数据库自动清理。
func newBriefTextAIHarness(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, request resaleAIChatRequest), options briefTextAIHarnessOptions) *briefTextAIHarness {
	t.Helper()
	// store、cleanup 是临时数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	t.Cleanup(cleanup)
	// ctx 是写入设置用的上下文。
	ctx := context.Background()
	// userID 是发起简报点评请求的合法用户主键。
	userID := seedResaleAdapterUser(t, store, "resale-brief-text-ai")
	// settings 是写入管理员连接设置用的设置适配器。
	settings := NewSettingsRepository(store)
	// server、requests 是替身服务器与请求记录器。
	server, requests := staleTextAIServer(t, handler)
	// apiURL 是实际写入的端点地址；缺地址形态显式写空串覆盖迁移种子默认值，确保配置读取在发请求前失败。
	apiURL := server.URL
	if options.omitURL {
		apiURL = ""
	}
	// urlErr 保存写入端点地址的失败原因。
	if urlErr := settings.SetSystem(ctx, "ai_api_url", apiURL); urlErr != nil {
		t.Fatalf("写入 AI API 地址失败: %v", urlErr)
	}
	if !options.omitKey {
		// keyErr 保存写入密钥的失败原因。
		if keyErr := settings.SetSystem(ctx, "ai_api_key", testResaleAIConfigSecret); keyErr != nil {
			t.Fatalf("写入 AI API 密钥失败: %v", keyErr)
		}
	}
	// modelErr 保存写入重型层模型名称的失败原因；空串显式清空迁移种子默认模型。
	if modelErr := settings.SetSystem(ctx, "ai_model", options.model); modelErr != nil {
		t.Fatalf("写入 AI 模型名称失败: %v", modelErr)
	}
	// lightErr 保存写入轻量层模型名称的失败原因；空串显式写入保证回退分支确定性。
	if lightErr := settings.SetSystem(ctx, "ai_light_model", options.lightModel); lightErr != nil {
		t.Fatalf("写入 AI 轻量模型名称失败: %v", lightErr)
	}
	// reader 是简报专用配置读取适配器。
	reader := NewResaleBriefAIConfigReader(settings)
	// recorder 是内存记账替身。
	recorder := &fakeResaleAIUsageRecorder{}
	// ai 是注入替身客户端工厂的待测适配器。
	ai := newResaleBriefTextAIWithClientFactory(reader, recorder, staleTextAIClientFactory(server))
	return &briefTextAIHarness{ai: ai, recorder: recorder, requests: requests, userID: userID, store: store, settings: settings}
}

// briefCommentaryFixture 是一份只含统计日与脱敏摘要行的点评输入。
func briefCommentaryFixture() resaleapp.BriefCommentaryPrompt {
	return resaleapp.BriefCommentaryPrompt{
		StatDate:     "2026-12-31",
		SummaryLines: []string{"成交 3 笔，毛利 151 元", "压货 2 件，关注流动性"},
	}
}

// TestResaleBriefTextAIRejectsInvalidIdentity 验证非法身份在发请求前被拒绝：零 HTTP、零记账。
func TestResaleBriefTextAIRejectsInvalidIdentity(t *testing.T) {
	// harness 是配置齐全、替身服务器就绪的测试环境。
	harness := newBriefTextAIHarness(t, func(w http.ResponseWriter, _ *http.Request, _ resaleAIChatRequest) {
		writeStaleTextAIContent(w, `{"commentary":"关注压货"}`, 10, 5)
	}, briefTextAIHarnessOptions{model: "heavy-m"})
	// ctx 是测试上下文。
	ctx := context.Background()

	// zeroText、zeroErr 是 userID 为 0 时的点评与失败原因。
	zeroText, zeroErr := harness.ai.GenerateBriefCommentary(ctx, 0, briefCommentaryFixture())
	if zeroErr == nil || zeroText != "" {
		t.Fatalf("userID 为 0 必须被拒绝且返回空文本: text=%q err=%v", zeroText, zeroErr)
	}
	// negativeText、negativeErr 是 userID 为负数时的点评与失败原因。
	negativeText, negativeErr := harness.ai.GenerateBriefCommentary(ctx, -1, briefCommentaryFixture())
	if negativeErr == nil || negativeText != "" {
		t.Fatalf("负数 userID 必须被拒绝: text=%q err=%v", negativeText, negativeErr)
	}
	// count、paths、authorizations、bodies 是请求记录快照；非法身份不得发起任何请求。
	count, paths, authorizations, bodies := harness.requests.snapshot()
	if count != 0 || len(paths) != 0 || len(authorizations) != 0 || len(bodies) != 0 {
		t.Fatalf("非法身份必须零 HTTP 请求，got %d", count)
	}
	// records 是记账替身的快照；非法身份不得产生任何记账。
	if records := harness.recorder.snapshot(); len(records) != 0 {
		t.Fatalf("非法身份必须零记账，got %d 条", len(records))
	}
}

// TestResaleBriefTextAIUnconfiguredFailsBeforeHTTP 验证地址、密钥、模型任一缺省时在发请求前失败：
// 零 HTTP 请求；记账替身收到一条 model 为空、error_kind 为 config 的 failed 记录（真实账本会因空模型拒收，见另一测试）。
// 迁移已为地址与模型种子默认值，缺项形态通过显式写空串构造，避免替身工厂之外的真实出站请求。
func TestResaleBriefTextAIUnconfiguredFailsBeforeHTTP(t *testing.T) {
	// cases 枚举三种缺项形态及其期望的受控失败标签。
	cases := []struct {
		// name 是子测试名称，标识缺省项。
		name string
		// options 控制缺省哪一项连接设置。
		options briefTextAIHarnessOptions
	}{
		{name: "缺地址", options: briefTextAIHarnessOptions{omitURL: true, model: "heavy-m"}},
		{name: "缺密钥", options: briefTextAIHarnessOptions{omitKey: true, model: "heavy-m"}},
		{name: "缺模型", options: briefTextAIHarnessOptions{model: ""}},
	}
	// tc 是当前待执行的缺项形态。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// harness 是按当前缺项形态构造的测试环境；替身处理器一旦被调用即说明未能在发请求前失败。
			harness := newBriefTextAIHarness(t, func(w http.ResponseWriter, _ *http.Request, _ resaleAIChatRequest) {
				writeStaleTextAIContent(w, `{"commentary":"不应到达"}`, 10, 5)
			}, tc.options)
			// text、generateErr 是点评与失败原因。
			text, generateErr := harness.ai.GenerateBriefCommentary(context.Background(), harness.userID, briefCommentaryFixture())
			if generateErr == nil || text != "" {
				t.Fatalf("未配置必须失败且返回空文本: text=%q err=%v", text, generateErr)
			}
			// count 是替身服务器收到的请求数；未配置必须零 HTTP。
			count, _, _, _ := harness.requests.snapshot()
			if count != 0 {
				t.Fatalf("未配置必须零 HTTP 请求，got %d", count)
			}
			// record 是唯一一条记账摘要；配置失败时模型名为空、状态 failed、标签 config。
			record := harness.recorder.only(t)
			if record.TaskType != db.ResaleAIUsageTaskBrief || record.Status != "failed" || record.ErrorKind != resaleAIErrorKindConfig {
				t.Fatalf("配置失败记账口径不符: %+v", record)
			}
			if record.Model != "" {
				t.Fatalf("配置失败时模型名必须为空，got %q", record.Model)
			}
			if !resaleAIErrorKindAllowlist[record.ErrorKind] {
				t.Fatalf("失败标签必须落在受控闭集: %q", record.ErrorKind)
			}
		})
	}
}

// TestResaleBriefTextAIUnconfiguredWritesNoRealLedgerRow 验证未配置时真实账本写入 0 行：
// 记账 helper 仍会组装一条 model 为空的摘要，但 db.ResaleAIUsage.Record 拒绝空模型，故账本无记录。
func TestResaleBriefTextAIUnconfiguredWritesNoRealLedgerRow(t *testing.T) {
	// store、cleanup 是临时数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是发起请求的合法用户主键。
	userID := seedResaleAdapterUser(t, store, "resale-brief-text-ai-real-ledger")
	// settings 是设置适配器；写地址与密钥并显式清空种子默认模型，模拟未配置。
	settings := NewSettingsRepository(store)
	// server、requests 是替身服务器与请求记录器。
	server, requests := staleTextAIServer(t, func(w http.ResponseWriter, _ *http.Request, _ resaleAIChatRequest) {
		writeStaleTextAIContent(w, `{"commentary":"不应到达"}`, 10, 5)
	})
	// urlErr 保存写入端点地址的失败原因。
	if urlErr := settings.SetSystem(ctx, "ai_api_url", server.URL); urlErr != nil {
		t.Fatalf("写入 AI API 地址失败: %v", urlErr)
	}
	// keyErr 保存写入密钥的失败原因。
	if keyErr := settings.SetSystem(ctx, "ai_api_key", testResaleAIConfigSecret); keyErr != nil {
		t.Fatalf("写入 AI API 密钥失败: %v", keyErr)
	}
	// modelErr 保存显式清空种子默认模型的失败原因；未配置形态必须让配置读取在发请求前失败。
	if modelErr := settings.SetSystem(ctx, "ai_model", ""); modelErr != nil {
		t.Fatalf("清空 AI 模型名称失败: %v", modelErr)
	}
	// reader 是简报专用配置读取适配器。
	reader := NewResaleBriefAIConfigReader(settings)
	// ai 是接入真实账本的待测适配器；未配置时应在发请求前失败。
	ai := newResaleBriefTextAIWithClientFactory(reader, store.ResaleAIUsage, staleTextAIClientFactory(server))

	// text、generateErr 是点评与失败原因。
	text, generateErr := ai.GenerateBriefCommentary(ctx, userID, briefCommentaryFixture())
	if generateErr == nil || text != "" {
		t.Fatalf("未配置必须失败: text=%q err=%v", text, generateErr)
	}
	// count 是替身服务器收到的请求数；未配置必须零 HTTP。
	count, _, _, _ := requests.snapshot()
	if count != 0 {
		t.Fatalf("未配置必须零 HTTP 请求，got %d", count)
	}
	// today 是当天 UTC 日期，用于查询真实账本当日聚合。
	today := time.Now().UTC().Format("2006-01-02")
	// summaries、summaryErr 是真实账本当日聚合与查询失败原因。
	summaries, summaryErr := store.ResaleAIUsage.DailySummaryForUser(ctx, userID, today, today)
	if summaryErr != nil {
		t.Fatalf("查询真实账本失败: %v", summaryErr)
	}
	if len(summaries) != 0 {
		t.Fatalf("未配置时真实账本必须写入 0 行，got %d 条聚合", len(summaries))
	}
}

// TestResaleBriefTextAISuccessUsesLightModel 验证成功路径：轻量层模型优先、恰好一次请求、温度为 0、生成上限 800、
// 只取 commentary 字段、按 resale_brief 任务类型记一条 success 账且 token 按上游原样取用。
func TestResaleBriefTextAISuccessUsesLightModel(t *testing.T) {
	// harness 是配置了重型层与轻量层模型的测试环境；响应带额外无关字段，验证只取 commentary。
	harness := newBriefTextAIHarness(t, func(w http.ResponseWriter, _ *http.Request, _ resaleAIChatRequest) {
		writeStaleTextAIContent(w, `{"commentary":"关注压货","extra":"忽略我"}`, 120, 40)
	}, briefTextAIHarnessOptions{model: "heavy-m", lightModel: "light-m"})

	// commentary、generateErr 是点评与失败原因。
	commentary, generateErr := harness.ai.GenerateBriefCommentary(context.Background(), harness.userID, briefCommentaryFixture())
	if generateErr != nil {
		t.Fatalf("GenerateBriefCommentary: %v", generateErr)
	}
	if commentary != "关注压货" {
		t.Fatalf("点评必须取自 commentary 字段并裁剪空白，got %q", commentary)
	}
	// count、paths、authorizations、bodies 是请求记录快照。
	count, paths, authorizations, bodies := harness.requests.snapshot()
	if count != 1 {
		t.Fatalf("成功路径必须恰好一次请求，got %d", count)
	}
	if paths[0] != "/chat/completions" {
		t.Fatalf("端点路径不符: %q", paths[0])
	}
	if authorizations[0] != "Bearer "+testResaleAIConfigSecret {
		t.Fatalf("密钥必须只出现在 Authorization 请求头")
	}
	// body 是唯一一次请求的请求体。
	body := bodies[0]
	if body.Model != "light-m" {
		t.Fatalf("轻量层模型必须优先，got %q", body.Model)
	}
	if resaleapp.DailyBriefTextAIMaxTokens != 800 {
		t.Fatalf("应用层生成上限常量必须是 800，got %d", resaleapp.DailyBriefTextAIMaxTokens)
	}
	if body.MaxTokens != resaleapp.DailyBriefTextAIMaxTokens {
		t.Fatalf("生成上限必须是 800，got %d", body.MaxTokens)
	}
	if body.Temperature != 0 {
		t.Fatalf("温度必须固定为 0，got %d", body.Temperature)
	}
	if len(body.Messages) != 2 || body.Messages[0].Role != "system" || body.Messages[1].Role != "user" {
		t.Fatalf("消息必须是 system 在前 user 在后: %+v", body.Messages)
	}
	if !strings.Contains(body.Messages[1].Content, "2026-12-31") {
		t.Fatalf("用户消息必须包含统计日: %q", body.Messages[1].Content)
	}
	// record 是唯一一条记账摘要。
	record := harness.recorder.only(t)
	if record.TaskType != db.ResaleAIUsageTaskBrief || record.Status != "success" || record.ErrorKind != "" {
		t.Fatalf("成功记账口径不符: %+v", record)
	}
	if record.UserID != harness.userID || record.Model != "light-m" || record.Provider != "127.0.0.1" {
		t.Fatalf("记账归属、模型与提供商不符: %+v", record)
	}
	if record.PromptTokens != 120 || record.CompletionTokens != 40 || record.TotalTokens != 160 {
		t.Fatalf("token 必须按上游原样记账: %+v", record)
	}
}

// TestResaleBriefTextAISuccessFallsBackToHeavyModel 验证未配置轻量层时成功路径使用重型层模型名。
func TestResaleBriefTextAISuccessFallsBackToHeavyModel(t *testing.T) {
	// harness 是只配置重型层模型的测试环境。
	harness := newBriefTextAIHarness(t, func(w http.ResponseWriter, _ *http.Request, _ resaleAIChatRequest) {
		writeStaleTextAIContent(w, `{"commentary":"稳健经营"}`, 30, 10)
	}, briefTextAIHarnessOptions{model: "heavy-m"})

	// commentary、generateErr 是点评与失败原因。
	commentary, generateErr := harness.ai.GenerateBriefCommentary(context.Background(), harness.userID, briefCommentaryFixture())
	if generateErr != nil || commentary != "稳健经营" {
		t.Fatalf("成功路径不符: text=%q err=%v", commentary, generateErr)
	}
	// count、paths、authorizations、bodies 是请求记录快照。
	count, _, _, bodies := harness.requests.snapshot()
	if count != 1 {
		t.Fatalf("必须恰好一次请求，got %d", count)
	}
	if bodies[0].Model != "heavy-m" {
		t.Fatalf("未配置轻量层必须回退重型层，got %q", bodies[0].Model)
	}
	// record 是唯一一条记账摘要；模型名必须是实际发出的重型层。
	record := harness.recorder.only(t)
	if record.Model != "heavy-m" || record.Status != "success" {
		t.Fatalf("记账模型与状态不符: %+v", record)
	}
}

// TestResaleBriefTextAIFailureKinds 验证五种失败路径各自恰好一次请求、恰好一条 failed 记账、受控失败标签正确，
// 且错误文本与记账都不回显上游响应里的秘密标记。
func TestResaleBriefTextAIFailureKinds(t *testing.T) {
	// secretMarker 是上游错误响应里植入的秘密标记；错误文本与记账都不得包含它。
	const secretMarker = "SECRET_UPSTREAM_BODY"
	// cases 枚举失败形态、替身响应处理器与期望的受控失败标签。
	cases := []struct {
		// name 是子测试名称。
		name string
		// handler 构造对应的失败响应。
		handler func(w http.ResponseWriter, r *http.Request, request resaleAIChatRequest)
		// wantKind 是期望的受控失败标签。
		wantKind string
	}{
		{
			name: "HTTP500",
			handler: func(w http.ResponseWriter, _ *http.Request, _ resaleAIChatRequest) {
				http.Error(w, secretMarker, http.StatusInternalServerError)
			},
			wantKind: resaleAIErrorKindHTTPStatus,
		},
		{
			name: "外层响应非JSON",
			handler: func(w http.ResponseWriter, _ *http.Request, _ resaleAIChatRequest) {
				_, _ = w.Write([]byte(secretMarker + " 这不是 JSON"))
			},
			wantKind: resaleAIErrorKindDecode,
		},
		{
			name: "正文无JSON对象",
			handler: func(w http.ResponseWriter, _ *http.Request, _ resaleAIChatRequest) {
				writeStaleTextAIContent(w, secretMarker+" 纯文本没有对象", 20, 5)
			},
			wantKind: resaleAIErrorKindDecode,
		},
		{
			name: "缺少commentary",
			handler: func(w http.ResponseWriter, _ *http.Request, _ resaleAIChatRequest) {
				writeStaleTextAIContent(w, `{"other":"`+secretMarker+`"}`, 20, 5)
			},
			wantKind: resaleAIErrorKindEmptyContent,
		},
		{
			name: "commentary全空白",
			handler: func(w http.ResponseWriter, _ *http.Request, _ resaleAIChatRequest) {
				writeStaleTextAIContent(w, `{"commentary":"   "}`, 20, 5)
			},
			wantKind: resaleAIErrorKindEmptyContent,
		},
	}
	// tc 是当前待执行的失败形态。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// harness 是按当前失败形态构造的测试环境。
			harness := newBriefTextAIHarness(t, tc.handler, briefTextAIHarnessOptions{model: "heavy-m"})
			// text、generateErr 是点评与失败原因。
			text, generateErr := harness.ai.GenerateBriefCommentary(context.Background(), harness.userID, briefCommentaryFixture())
			if generateErr == nil || text != "" {
				t.Fatalf("失败路径必须返回错误与空文本: text=%q err=%v", text, generateErr)
			}
			if strings.Contains(generateErr.Error(), secretMarker) {
				t.Fatalf("错误文本不得回显上游秘密标记: %v", generateErr)
			}
			// count 是替身服务器收到的请求数；失败不重试，必须恰好一次。
			count, _, _, _ := harness.requests.snapshot()
			if count != 1 {
				t.Fatalf("失败路径必须恰好一次请求（0 重试），got %d", count)
			}
			// record 是唯一一条记账摘要。
			record := harness.recorder.only(t)
			if record.TaskType != db.ResaleAIUsageTaskBrief || record.Status != "failed" || record.ErrorKind != tc.wantKind {
				t.Fatalf("失败记账口径不符: want kind=%q got %+v", tc.wantKind, record)
			}
			if !resaleAIErrorKindAllowlist[record.ErrorKind] {
				t.Fatalf("失败标签必须落在受控闭集: %q", record.ErrorKind)
			}
			if record.Model != "heavy-m" {
				t.Fatalf("失败记账仍须归属实际发出的模型，got %q", record.Model)
			}
		})
	}
}

// TestResaleBriefTextAIPromptPayload 验证用户消息只由统计日与摘要行拼装：空行跳过、超长行按 rune 截断、
// 不携带任何未传入的敏感串，且系统提示词明确禁止联系方式与外链。
func TestResaleBriefTextAIPromptPayload(t *testing.T) {
	// longLine 是超过 200 rune 的摘要行，用于验证按 rune 截断。
	longLine := strings.Repeat("数", resaleapp.DailyBriefPromptSummaryMaxRunes+50)
	// prompt 是含空白行、超长行与正常行的点评输入。
	prompt := resaleapp.BriefCommentaryPrompt{
		StatDate:     " 2026-12-31 ",
		SummaryLines: []string{"  成交 3 笔  ", "", "   ", longLine, "尾行"},
	}
	// harness 是配置齐全的测试环境；处理器返回合法点评。
	harness := newBriefTextAIHarness(t, func(w http.ResponseWriter, _ *http.Request, _ resaleAIChatRequest) {
		writeStaleTextAIContent(w, `{"commentary":"关注压货"}`, 10, 5)
	}, briefTextAIHarnessOptions{model: "heavy-m"})

	// commentary、generateErr 是点评与失败原因。
	commentary, generateErr := harness.ai.GenerateBriefCommentary(context.Background(), harness.userID, prompt)
	if generateErr != nil || commentary != "关注压货" {
		t.Fatalf("成功路径不符: text=%q err=%v", commentary, generateErr)
	}
	// count、paths、authorizations、bodies 是请求记录快照。
	count, _, _, bodies := harness.requests.snapshot()
	if count != 1 {
		t.Fatalf("必须恰好一次请求，got %d", count)
	}
	// userMsg 是用户消息正文。
	userMsg := bodies[0].Messages[1].Content
	if !strings.Contains(userMsg, "统计日: 2026-12-31") {
		t.Fatalf("统计日必须裁剪空白后拼入: %q", userMsg)
	}
	if !strings.Contains(userMsg, "成交 3 笔") || !strings.Contains(userMsg, "尾行") {
		t.Fatalf("正常摘要行必须拼入: %q", userMsg)
	}
	if strings.Contains(userMsg, "\n\n") {
		t.Fatalf("空白行必须跳过，不得产生空行噪声: %q", userMsg)
	}
	if !strings.Contains(userMsg, strings.Repeat("数", resaleapp.DailyBriefPromptSummaryMaxRunes)) {
		t.Fatalf("超长行必须保留前 200 rune: %q", userMsg)
	}
	if strings.Contains(userMsg, strings.Repeat("数", resaleapp.DailyBriefPromptSummaryMaxRunes+1)) {
		t.Fatalf("超长行必须按 200 rune 截断: %q", userMsg)
	}
	// forbidden 是用户消息绝不允许出现的敏感串；提示词只含统计日与摘要行，这些串都未传入。
	for _, forbidden := range []string{"SECRET", "订单号", "采购单", "买家", "Cookie", "unb=", testResaleAIConfigSecret} {
		if strings.Contains(userMsg, forbidden) {
			t.Fatalf("用户消息不得包含未传入的敏感串 %q: %q", forbidden, userMsg)
		}
	}
	// systemMsg 是系统提示词；必须要求 JSON 形状并禁止联系方式与外链。
	systemMsg := bodies[0].Messages[0].Content
	if !strings.Contains(systemMsg, "commentary") || !strings.Contains(systemMsg, "联系方式") {
		t.Fatalf("系统提示词必须要求 JSON 输出并禁止联系方式: %q", systemMsg)
	}
	if bodies[0].MaxTokens != 800 {
		t.Fatalf("生成上限必须是 800，got %d", bodies[0].MaxTokens)
	}
}

// TestResaleBriefTextAINilReaderAndNilReceiver 验证 reader 为 nil 时构造器仍返回非 nil 适配器且调用入口拒绝（零 HTTP），
// 空指针接收者调用也返回错误而不是 panic。
func TestResaleBriefTextAINilReaderAndNilReceiver(t *testing.T) {
	// ai 是未注入配置读取端口的适配器；构造器必须返回非 nil 指针。
	ai := NewResaleBriefTextAI(nil)
	if ai == nil {
		t.Fatalf("reader 为 nil 时构造器仍须返回非 nil 适配器")
	}
	// text、generateErr 是未装配时的点评与失败原因。
	text, generateErr := ai.GenerateBriefCommentary(context.Background(), 1, briefCommentaryFixture())
	if generateErr == nil || text != "" {
		t.Fatalf("未装配配置端口必须拒绝: text=%q err=%v", text, generateErr)
	}
	// nilAI 是空指针适配器。
	var nilAI *ResaleBriefTextAI
	// nilText、nilErr 是空指针接收者的点评与失败原因。
	nilText, nilErr := nilAI.GenerateBriefCommentary(context.Background(), 1, briefCommentaryFixture())
	if nilErr == nil || nilText != "" {
		t.Fatalf("空指针接收者必须拒绝: text=%q err=%v", nilText, nilErr)
	}
}

// TestBuildResaleBriefCommentaryPromptTruncatesAndSkipsEmpty 直接验证用户消息拼装：统计日裁剪、空行跳过、超长按 rune 截断。
func TestBuildResaleBriefCommentaryPromptTruncatesAndSkipsEmpty(t *testing.T) {
	// longLine 是超过上限 10 个 rune 的摘要行。
	longLine := strings.Repeat("甲", resaleapp.DailyBriefPromptSummaryMaxRunes+10)
	// prompt 是含空白行与超长行的输入。
	prompt := resaleapp.BriefCommentaryPrompt{
		StatDate:     "  2026-12-31  ",
		SummaryLines: []string{" 首行 ", "", "  ", longLine},
	}
	// got 是拼装后的用户消息。
	got := buildResaleBriefCommentaryPrompt(prompt)
	// want 是期望的精确文本：统计日裁剪、首行裁剪、空行跳过、超长行截断到 200 rune。
	want := "统计日: 2026-12-31\n首行\n" + strings.Repeat("甲", resaleapp.DailyBriefPromptSummaryMaxRunes)
	if got != want {
		t.Fatalf("用户消息拼装不符:\n got=%q\nwant=%q", got, want)
	}
}
