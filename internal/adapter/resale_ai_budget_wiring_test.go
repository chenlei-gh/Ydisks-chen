package adapter

import (
	"context"
	"errors"
	"net/http"
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/db"
)

// newResaleBudgetWiringGate 构造会话调用上限为 1 的测试闸门，并返回可检查预留与结算次数的内存仓储。
func newResaleBudgetWiringGate() (*ResaleAIBudgetGate, *fakeResaleBudgetStore) {
	// budgetStore 在内存中模拟同一会话的次数扣减，第二次 Reserve 返回预算耗尽哨兵。
	budgetStore := &fakeResaleBudgetStore{}
	// settings 只开启会话次数上限，其余维度缺省表示不受限。
	settings := &fakeResaleSettingsReader{values: map[string]string{resaleAISettingMaxCallsPerSession: "1"}}
	// gate 是注入上述两个窄端口后的真实预算闸门实现。
	gate := newResaleAIBudgetGateWithPorts(budgetStore, settings, nil)
	return gate, budgetStore
}

// assertResaleBudgetWiringCounts 统一断言两次同会话调用只放行第一次：HTTP、用量与结算各一次，预留尝试两次。
func assertResaleBudgetWiringCounts(t *testing.T, httpRequests int, recorder *fakeResaleAIUsageRecorder, budgetStore *fakeResaleBudgetStore) {
	t.Helper()
	if httpRequests != 1 {
		t.Fatalf("预算拒绝第二次调用后 httptest 请求数必须为 1，got %d", httpRequests)
	}
	// records 是两次调用后的完整用量快照；第二次预算拒绝不得追加记录。
	records := recorder.snapshot()
	if len(records) != 1 {
		t.Fatalf("预算拒绝第二次调用后 Record 总次数必须为 1，got %d", len(records))
	}
	if records[0].ErrorKind != "" || records[0].Status != resaleAIUsageStatusSuccess {
		t.Fatalf("唯一用量记录必须属于第一次成功调用，got %+v", records[0])
	}
	if budgetStore.reserveCalls != 2 || budgetStore.settleCalls != 1 {
		t.Fatalf("两次调用应预留两次且只结算第一次，got reserve=%d settle=%d", budgetStore.reserveCalls, budgetStore.settleCalls)
	}
}

// TestResaleAIParserBudgetGateRejectsSecondCall 验证选品解析在同一预算会话内第二次调用零 HTTP、零记账。
func TestResaleAIParserBudgetGateRejectsSecondCall(t *testing.T) {
	// fake 是第一次调用返回合法候选的本地模型端点。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(resaleAIFullCandidateJSON))
	// config 提供完整的测试连接配置，密钥仅为占位值。
	config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
	// recorder 无条件保存每次 Record 调用，用于识别预算拒绝后的违规记账。
	recorder := &fakeResaleAIUsageRecorder{}
	// gate、budgetStore 分别是会话上限为 1 的闸门及其内存预算仓储。
	gate, budgetStore := newResaleBudgetWiringGate()
	// parser 是接入本地模型端点、用量 spy 与预算闸门的选品解析器。
	parser := newRecordedResaleAIParser(t, fake, config, recorder).WithResaleAIBudgetGate(gate)
	// ctx 在两次调用间复用同一个随机会话标识。
	ctx := resaleapp.WithAIBudgetSession(context.Background())

	// firstErr 是第一次解析的失败原因；合法响应应成功返回。
	_, firstErr := parser.Parse(ctx, testResaleUserID, "卖家标题：某品牌 X1 199 元")
	if firstErr != nil {
		t.Fatalf("第一次 Parse 应成功: %v", firstErr)
	}
	// secondErr 是同一会话第二次解析的失败原因，必须保留预算耗尽哨兵。
	_, secondErr := parser.Parse(ctx, testResaleUserID, "卖家标题：某品牌 X1 199 元")
	if !errors.Is(secondErr, ErrResaleAIBudgetExceeded) {
		t.Fatalf("第二次 Parse 必须返回预算耗尽哨兵，got %v", secondErr)
	}
	assertResaleBudgetWiringCounts(t, fake.requestCount(), recorder, budgetStore)
}

// TestResaleAIDraftWriterBudgetGateRejectsSecondCall 验证上架写稿在同一预算会话内第二次调用零 HTTP、零记账。
func TestResaleAIDraftWriterBudgetGateRejectsSecondCall(t *testing.T) {
	// fake 是第一次调用返回合法标题与描述的本地模型端点。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(resaleAIDraftReply("二手显示器", "自用一年")))
	// config 提供完整的测试连接配置，密钥仅为占位值。
	config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
	// recorder 无条件保存每次 Record 调用。
	recorder := &fakeResaleAIUsageRecorder{}
	// gate、budgetStore 分别是会话上限为 1 的闸门及其内存预算仓储。
	gate, budgetStore := newResaleBudgetWiringGate()
	// writer 是接入本地模型端点、用量 spy 与预算闸门的写稿器。
	writer := newRecordedResaleAIDraftWriter(t, fake, config, recorder).WithResaleAIBudgetGate(gate)
	// ctx 在两次写稿调用间复用同一个随机会话标识。
	ctx := resaleapp.WithAIBudgetSession(context.Background())

	// firstErr 是第一次写稿的失败原因；合法响应应成功返回。
	_, firstErr := writer.WriteDraft(ctx, testResaleUserID, adapterSampleDraftWriteInput())
	if firstErr != nil {
		t.Fatalf("第一次 WriteDraft 应成功: %v", firstErr)
	}
	// secondErr 是同一会话第二次写稿的失败原因，必须保留预算耗尽哨兵。
	_, secondErr := writer.WriteDraft(ctx, testResaleUserID, adapterSampleDraftWriteInput())
	if !errors.Is(secondErr, ErrResaleAIBudgetExceeded) {
		t.Fatalf("第二次 WriteDraft 必须返回预算耗尽哨兵，got %v", secondErr)
	}
	assertResaleBudgetWiringCounts(t, fake.requestCount(), recorder, budgetStore)
}

// TestExecuteResaleVisionCallBudgetGateRejectsSecondCall 直调视觉公共请求函数，验证第二次预算拒绝零 HTTP、零记账。
func TestExecuteResaleVisionCallBudgetGateRejectsSecondCall(t *testing.T) {
	// fake 是第一次视觉调用返回合法候选正文的本地模型端点。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(resaleAIFullCandidateJSON))
	// config 提供完整的视觉连接配置，地址指向本地替身。
	config := &fakeResaleAIConfig{baseURL: fake.server.URL, apiKey: testResaleAPIKey, model: testResaleModel}
	// recorder 无条件保存每次 Record 调用。
	recorder := &fakeResaleAIUsageRecorder{}
	// gate、budgetStore 分别是会话上限为 1 的闸门及其内存预算仓储。
	gate, budgetStore := newResaleBudgetWiringGate()
	// clientFactory 是忽略生产端点策略并返回本地替身客户端的测试闭包。
	clientFactory := func(string) (*http.Client, error) { return fake.server.Client(), nil }
	// input 是无图片的合法视觉调用输入，仅用于覆盖公共请求与预算路径。
	input := resaleVisionCallInput{systemPrompt: "只做结构化提取", userText: "某品牌 X1", maxTokens: 100}
	// ctx 在两次视觉调用间复用同一个随机会话标识。
	ctx := resaleapp.WithAIBudgetSession(context.Background())

	// outcome、firstErr 保存第一次调用的正文提取结果与失败原因。
	outcome, firstErr := executeResaleVisionCall(ctx, clientFactory, config, recorder, recordResaleAIVisionUsage, testResaleUserID, "视觉解析", input, gate)
	if firstErr != nil {
		t.Fatalf("第一次视觉调用应成功: %v", firstErr)
	}
	// 与真实 ParseCandidate 调用方一致，公共函数成功返回后由任务层写唯一成功用量。
	recordResaleAIVisionUsage(ctx, recorder, testResaleUserID, outcome.normalizedURL, outcome.normalizedModel, outcome.usage, outcome.durationMS, "")
	// secondErr 是同一会话第二次视觉调用的失败原因，必须在请求前返回预算耗尽哨兵。
	_, secondErr := executeResaleVisionCall(ctx, clientFactory, config, recorder, recordResaleAIVisionUsage, testResaleUserID, "视觉解析", input, gate)
	if !errors.Is(secondErr, ErrResaleAIBudgetExceeded) {
		t.Fatalf("第二次视觉调用必须返回预算耗尽哨兵，got %v", secondErr)
	}
	assertResaleBudgetWiringCounts(t, fake.requestCount(), recorder, budgetStore)
}

// TestResaleStaleTextAIBudgetGateRejectsSecondCall 验证滞销文本第二次预算拒绝零 HTTP，且公共入口保留哨兵错误。
func TestResaleStaleTextAIBudgetGateRejectsSecondCall(t *testing.T) {
	// server、requests 是本地模型端点及其请求记录器；处理器闭包只在第一次放行时被调用。
	server, requests := staleTextAIServer(t, func(w http.ResponseWriter, _ *http.Request, _ resaleAIChatRequest) {
		writeStaleTextAIContent(w, `{"summary":"已压货 9 天，建议调整价格。"}`, 10, 5)
	})
	// config 提供完整的滞销文本模型连接配置。
	config := &fakeResaleAIConfig{baseURL: server.URL, apiKey: testResaleAPIKey, model: testResaleModel}
	// recorder 无条件保存每次 Record 调用。
	recorder := &fakeResaleAIUsageRecorder{}
	// gate、budgetStore 分别是会话上限为 1 的闸门及其内存预算仓储。
	gate, budgetStore := newResaleBudgetWiringGate()
	// textAI 是接入本地端点、用量 spy 与预算闸门的滞销文本适配器。
	textAI := newStaleTextAI(server, config, recorder).WithResaleAIBudgetGate(gate)
	// ctx 在两次调价说明调用间复用同一个随机会话标识。
	ctx := resaleapp.WithAIBudgetSession(context.Background())

	// firstErr 是第一次生成调价说明的失败原因。
	_, firstErr := textAI.GenerateStaleSummary(ctx, testResaleUserID, resaleStaleSummaryFixture())
	if firstErr != nil {
		t.Fatalf("第一次 GenerateStaleSummary 应成功: %v", firstErr)
	}
	// secondErr 是第二次公共入口直接返回的错误；record 的 budgetRejected 守卫使其不追加账本。
	_, secondErr := textAI.GenerateStaleSummary(ctx, testResaleUserID, resaleStaleSummaryFixture())
	if !errors.Is(secondErr, ErrResaleAIBudgetExceeded) {
		t.Fatalf("第二次 GenerateStaleSummary 必须返回预算耗尽哨兵，got %v", secondErr)
	}
	// httpRequests 是本地端点实际收到的请求总数。
	httpRequests, _, _, _ := requests.snapshot()
	assertResaleBudgetWiringCounts(t, httpRequests, recorder, budgetStore)
}

// TestResaleBriefTextAIBudgetGateRejectsSecondCall 验证简报文本复用 inner 闸门，第二次零 HTTP、零记账。
func TestResaleBriefTextAIBudgetGateRejectsSecondCall(t *testing.T) {
	// server、requests 是本地模型端点及其请求记录器；处理器闭包只在第一次放行时被调用。
	server, requests := staleTextAIServer(t, func(w http.ResponseWriter, _ *http.Request, _ resaleAIChatRequest) {
		writeStaleTextAIContent(w, `{"commentary":"关注压货"}`, 10, 5)
	})
	// config 提供完整的简报文本模型连接配置。
	config := &fakeResaleAIConfig{baseURL: server.URL, apiKey: testResaleAPIKey, model: testResaleModel}
	// recorder 无条件保存每次 Record 调用。
	recorder := &fakeResaleAIUsageRecorder{}
	// gate、budgetStore 分别是会话上限为 1 的闸门及其内存预算仓储。
	gate, budgetStore := newResaleBudgetWiringGate()
	// briefAI 通过 inner 复用滞销文本请求实现，并验证闸门委托装配到同一内部实例。
	briefAI := (&ResaleBriefTextAI{inner: newStaleTextAI(server, config, recorder)}).WithResaleAIBudgetGate(gate)
	// ctx 在两次简报点评调用间复用同一个随机会话标识。
	ctx := resaleapp.WithAIBudgetSession(context.Background())

	// firstErr 是第一次生成经营点评的失败原因。
	_, firstErr := briefAI.GenerateBriefCommentary(ctx, testResaleUserID, briefCommentaryFixture())
	if firstErr != nil {
		t.Fatalf("第一次 GenerateBriefCommentary 应成功: %v", firstErr)
	}
	// secondErr 是第二次公共入口直接返回的错误；inner.record 的守卫使其不追加账本。
	_, secondErr := briefAI.GenerateBriefCommentary(ctx, testResaleUserID, briefCommentaryFixture())
	if !errors.Is(secondErr, ErrResaleAIBudgetExceeded) {
		t.Fatalf("第二次 GenerateBriefCommentary 必须返回预算耗尽哨兵，got %v", secondErr)
	}
	// httpRequests 是本地端点实际收到的请求总数。
	httpRequests, _, _, _ := requests.snapshot()
	assertResaleBudgetWiringCounts(t, httpRequests, recorder, budgetStore)
}

// TestResaleStaleTextAIBudgetSettlesClientFactoryFailure 验证预留成功后客户端构造失败也会恰好结算一次。
func TestResaleStaleTextAIBudgetSettlesClientFactoryFailure(t *testing.T) {
	// factoryErr 是测试注入的客户端构造失败原因，不包含任何连接凭证。
	factoryErr := errors.New("client factory unavailable")
	// clientFactory 是始终返回构造失败的测试闭包，用于覆盖 HTTP 前的预算释放路径。
	clientFactory := func(string) (*http.Client, error) { return nil, factoryErr }
	// config 提供非空模型名，确保客户端失败仍按既有口径写 request_error 用量。
	config := &fakeResaleAIConfig{baseURL: "https://ai.example.test", apiKey: testResaleAPIKey, model: testResaleModel}
	// recorder 记录客户端构造失败对应的一条用量。
	recorder := &fakeResaleAIUsageRecorder{}
	// gate、budgetStore 分别是会话上限为 1 的闸门及其内存预算仓储。
	gate, budgetStore := newResaleBudgetWiringGate()
	// textAI 是注入失败客户端工厂与预算闸门的滞销文本适配器。
	textAI := NewResaleStaleTextAIWithClientFactory(config, recorder, clientFactory).WithResaleAIBudgetGate(gate)
	// ctx 携带单次调用的预算会话标识。
	ctx := resaleapp.WithAIBudgetSession(context.Background())

	// generateErr 是客户端构造失败经公共入口返回的错误，不得误判为预算耗尽。
	_, generateErr := textAI.GenerateStaleSummary(ctx, testResaleUserID, resaleStaleSummaryFixture())
	if generateErr == nil || errors.Is(generateErr, ErrResaleAIBudgetExceeded) {
		t.Fatalf("客户端构造失败必须原路径降级而不是预算拒绝，got %v", generateErr)
	}
	if budgetStore.reserveCalls != 1 || budgetStore.settleCalls != 1 {
		t.Fatalf("客户端构造失败必须释放唯一预留，got reserve=%d settle=%d", budgetStore.reserveCalls, budgetStore.settleCalls)
	}
	// records 是客户端构造失败后的用量快照；该失败发生在预留之后，仍按原口径记一次。
	records := recorder.snapshot()
	if len(records) != 1 || records[0].ErrorKind != resaleAIErrorKindRequestError {
		t.Fatalf("客户端构造失败应记一次 request_error，got %+v", records)
	}
}

// resaleBlankModelSpy 是无条件记录每次 Record 调用的本地 spy，专门用于杀死移除空模型守卫的变异。
type resaleBlankModelSpy struct {
	// records 按调用顺序保存全部摘要，不过滤空模型或任何其他字段。
	records []db.ResaleAIUsageRecord
}

// Record 无条件追加收到的摘要；不过滤 Model=="" 是变异测试能够识别守卫缺失的关键。
func (s *resaleBlankModelSpy) Record(_ context.Context, record db.ResaleAIUsageRecord) error {
	s.records = append(s.records, record)
	return nil
}

// TestRecordResaleAIUsageSkipsBlankModel 验证空白模型在记账入口零 Record，是变异 #2 的专门守护测试。
func TestRecordResaleAIUsageSkipsBlankModel(t *testing.T) {
	// spy 不做任何内部过滤；若 TrimSpace 守卫被移除，第一次调用就会留下一条空模型记录。
	spy := &resaleBlankModelSpy{}
	recordResaleAIUsageFor(context.Background(), spy, testResaleUserID, "", " \t ", db.ResaleAIUsageTaskParse, resaleAIChatUsage{}, 0, resaleAIErrorKindConfig)
	if len(spy.records) != 0 {
		t.Fatalf("空白模型必须在 adapter 入口短路且 Record 为 0 次，got %d", len(spy.records))
	}
	// 非空模型正向对照证明 spy 确实会记录，排除 spy 自身吞掉全部调用造成的假阳性。
	recordResaleAIUsageFor(context.Background(), spy, testResaleUserID, "https://ai.example.test", testResaleModel, db.ResaleAIUsageTaskParse, resaleAIChatUsage{}, 1, "")
	if len(spy.records) != 1 || spy.records[0].Model != testResaleModel {
		t.Fatalf("非空模型必须被无条件 spy 记录一次，got %+v", spy.records)
	}
}

// TestResaleAIBudgetMountNilSafetyAndDelegation 验证七种挂载方法的 nil 安全、链式返回与简报 inner 委托。
func TestResaleAIBudgetMountNilSafetyAndDelegation(t *testing.T) {
	// gate 仅作为可比较的装配标识，本测试不触发预算读写。
	gate := &ResaleAIBudgetGate{}
	if (*ResaleAIParser)(nil).WithResaleAIBudgetGate(gate) != nil ||
		(*ResaleAIDraftWriter)(nil).WithResaleAIBudgetGate(gate) != nil ||
		(*ResaleAIVisionParser)(nil).WithResaleAIBudgetGate(gate) != nil ||
		(*ResaleAIOcrParser)(nil).WithResaleAIBudgetGate(gate) != nil ||
		(*ResaleAIDenoiseParser)(nil).WithResaleAIBudgetGate(gate) != nil ||
		(*ResaleStaleTextAI)(nil).WithResaleAIBudgetGate(gate) != nil ||
		(*ResaleBriefTextAI)(nil).WithResaleAIBudgetGate(gate) != nil {
		t.Fatal("所有 WithResaleAIBudgetGate 的 nil 接收者都必须返回 nil")
	}
	// emptyBrief 没有 inner，挂载必须原样返回且不得 panic。
	emptyBrief := &ResaleBriefTextAI{}
	if emptyBrief.WithResaleAIBudgetGate(gate) != emptyBrief {
		t.Fatal("缺 inner 的简报适配器必须原样返回")
	}
	// dependencies 是 nil 转卖依赖，预算工厂必须安全返回 nil。
	var dependencies *ResaleDependencies
	if dependencies.NewResaleAIBudgetGate() != nil {
		t.Fatal("nil ResaleDependencies 必须返回 nil 预算闸门")
	}

	// parser 验证选品解析器链式返回同一实例并保存闸门。
	parser := &ResaleAIParser{}
	if parser.WithResaleAIBudgetGate(gate) != parser || parser.budgetGate != gate {
		t.Fatal("选品解析器预算闸门未正确装配")
	}
	// writer 验证上架写稿器链式返回同一实例并保存闸门。
	writer := &ResaleAIDraftWriter{}
	if writer.WithResaleAIBudgetGate(gate) != writer || writer.budgetGate != gate {
		t.Fatal("上架写稿器预算闸门未正确装配")
	}
	// visionParser 验证视觉解析器链式返回同一实例并保存闸门。
	visionParser := &ResaleAIVisionParser{}
	if visionParser.WithResaleAIBudgetGate(gate) != visionParser || visionParser.budgetGate != gate {
		t.Fatal("视觉解析器预算闸门未正确装配")
	}
	// ocrParser 验证面单 OCR 解析器链式返回同一实例并保存闸门。
	ocrParser := &ResaleAIOcrParser{}
	if ocrParser.WithResaleAIBudgetGate(gate) != ocrParser || ocrParser.budgetGate != gate {
		t.Fatal("面单 OCR 解析器预算闸门未正确装配")
	}
	// denoiseParser 验证行情去噪解析器链式返回同一实例并保存闸门。
	denoiseParser := &ResaleAIDenoiseParser{}
	if denoiseParser.WithResaleAIBudgetGate(gate) != denoiseParser || denoiseParser.budgetGate != gate {
		t.Fatal("行情去噪解析器预算闸门未正确装配")
	}
	// staleAI 验证滞销文本适配器链式返回同一实例并保存闸门。
	staleAI := &ResaleStaleTextAI{}
	if staleAI.WithResaleAIBudgetGate(gate) != staleAI || staleAI.budgetGate != gate {
		t.Fatal("滞销文本预算闸门未正确装配")
	}
	// briefAI 验证简报适配器把同一闸门委托给 inner，而不是另存一份失效配置。
	briefAI := &ResaleBriefTextAI{inner: &ResaleStaleTextAI{}}
	if briefAI.WithResaleAIBudgetGate(gate) != briefAI || briefAI.inner.budgetGate != gate {
		t.Fatal("简报文本预算闸门必须委托给 inner")
	}
}
