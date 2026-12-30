package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"xianyu-go/internal/db"
)

// resaleAIErrorKindAllowlist 是测试断言用的受控失败标签白名单；账本只允许收到这些短标签，
// 任何落在白名单之外的取值都说明记账把原始错误文本写进了 ErrorKind。
var resaleAIErrorKindAllowlist = map[string]bool{
	resaleAIErrorKindConfig:         true,
	resaleAIErrorKindCancelled:      true,
	resaleAIErrorKindTimeout:        true,
	resaleAIErrorKindHTTPStatus:     true,
	resaleAIErrorKindRequestError:   true,
	resaleAIErrorKindDecode:         true,
	resaleAIErrorKindEmptyContent:   true,
	resaleAIErrorKindInvalidContent: true,
	resaleAIErrorKindUnknown:        true,
}

// fakeResaleAIUsageRecorder 是内存版转卖 AI 用量记账端口，用于在不触碰数据库的情况下验证记账接线。
type fakeResaleAIUsageRecorder struct {
	// mu 保护全部字段；记账写入与测试断言可能来自不同协程。
	mu sync.Mutex
	// records 按到达顺序保存收到的用量摘要。
	records []db.ResaleAIUsageRecord
	// err 非空时 Record 返回该错误，用于验证记账失败不影响主流程结果。
	err error
}

// Record 保存收到的用量摘要并按需返回预设错误；返回值只用于模拟账本写入失败，主流程必须丢弃它。
func (f *fakeResaleAIUsageRecorder) Record(_ context.Context, record db.ResaleAIUsageRecord) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.records = append(f.records, record)
	return f.err
}

// snapshot 返回已收到的全部用量摘要副本；副本与内部切片解耦，避免断言期间被后续写入改写。
func (f *fakeResaleAIUsageRecorder) snapshot() []db.ResaleAIUsageRecord {
	f.mu.Lock()
	defer f.mu.Unlock()
	// copied 是与内部切片解耦的副本，长度与已收到的记录数一致。
	copied := make([]db.ResaleAIUsageRecord, len(f.records))
	copy(copied, f.records)
	return copied
}

// only 返回唯一一条用量摘要；记录条数不是 1 时直接终止测试，避免后续断言读到不确定的记录。
func (f *fakeResaleAIUsageRecorder) only(t *testing.T) db.ResaleAIUsageRecord {
	t.Helper()
	// records 是当前已收到的全部用量摘要。
	records := f.snapshot()
	if len(records) != 1 {
		t.Fatalf("必须恰好记账一次，got %d 条: %+v", len(records), records)
	}
	return records[0]
}

// resaleAIChatReplyWithUsage 把模型正文与上游 token 用量包成 OpenAI 兼容 chat completion 响应。
// 三个 token 参数的单位都是 token，直接写入上游字段名，用于验证记账按上游原样取用而不改名。
func resaleAIChatReplyWithUsage(content string, promptTokens, completionTokens, totalTokens int) string {
	// encoded、marshalErr 保存编码后的响应正文与编码失败原因。
	encoded, marshalErr := json.Marshal(map[string]any{
		"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": content}}},
		"usage": map[string]any{
			"prompt_tokens":     promptTokens,
			"completion_tokens": completionTokens,
			"total_tokens":      totalTokens,
		},
	})
	if marshalErr != nil {
		return "{}"
	}
	return string(encoded)
}

// newRecordedResaleAIParser 构造注入了测试端点客户端、内存配置与内存记账端口的选品解析器。
// fake 必须非空：零请求断言依赖替身的请求计数，地址也必须指向替身才能验证 Provider 只取主机名。
func newRecordedResaleAIParser(t *testing.T, fake *resaleAITestServer, config *fakeResaleAIConfig, recorder ResaleAIUsageRecorder) *ResaleAIParser {
	t.Helper()
	// parser、err 保存构造结果与失败原因。
	parser, err := NewResaleAIParserWithRecorder(config, recorder)
	if err != nil {
		t.Fatalf("NewResaleAIParserWithRecorder: %v", err)
	}
	// 客户端工厂是替换受信任端点策略的测试替身：它忽略传入地址，直接返回替身自己的客户端，
	// 这样记账测试只验证记账接线，不受生产地址校验影响。
	parser.newHTTPClient = func(string) (*http.Client, error) { return fake.server.Client(), nil }
	// 写入替身地址必须在锁内完成：配置端口可能被并发读取。
	config.mu.Lock()
	config.baseURL = fake.server.URL
	config.mu.Unlock()
	return parser
}

// newRecordedResaleAIDraftWriter 构造注入了测试端点客户端、内存配置与内存记账端口的上架写稿器。
// fake 必须非空：零请求断言依赖替身的请求计数，地址也必须指向替身才能验证 Provider 只取主机名。
func newRecordedResaleAIDraftWriter(t *testing.T, fake *resaleAITestServer, config *fakeResaleAIConfig, recorder ResaleAIUsageRecorder) *ResaleAIDraftWriter {
	t.Helper()
	// writer、err 保存构造结果与失败原因。
	writer, err := NewResaleAIDraftWriterWithRecorder(config, recorder)
	if err != nil {
		t.Fatalf("NewResaleAIDraftWriterWithRecorder: %v", err)
	}
	// 客户端工厂是替换受信任端点策略的测试替身：它忽略传入地址，直接返回替身自己的客户端，
	// 这样记账测试只验证记账接线，不受生产地址校验影响。
	writer.newHTTPClient = func(string) (*http.Client, error) { return fake.server.Client(), nil }
	// 写入替身地址必须在锁内完成：配置端口可能被并发读取。
	config.mu.Lock()
	config.baseURL = fake.server.URL
	config.mu.Unlock()
	return writer
}

// assertResaleAIUsageRecordLeaksNothing 断言用量摘要的文本字段不含任何禁止出现的内容。
// record 是待检查的落库摘要；forbidden 是禁止出现的片段集合，空串片段会被跳过以免误判。
func assertResaleAIUsageRecordLeaksNothing(t *testing.T, record db.ResaleAIUsageRecord, forbidden []string) {
	t.Helper()
	// fields 是用量摘要中全部可能承载文本的字段；数值字段没有泄露面，不参与断言。
	fields := map[string]string{
		"Provider":  record.Provider,
		"Model":     record.Model,
		"TaskType":  record.TaskType,
		"Status":    record.Status,
		"ErrorKind": record.ErrorKind,
	}
	// fieldName、fieldValue 分别是当前检查的字段名与字段取值。
	for fieldName, fieldValue := range fields {
		// needle 是当前禁止出现在该字段里的内容片段。
		for _, needle := range forbidden {
			if needle == "" || !strings.Contains(fieldValue, needle) {
				continue
			}
			t.Fatalf("用量记录字段 %s 泄露了禁止内容 %q: %q", fieldName, needle, fieldValue)
		}
	}
}

// assertResaleAIProviderHost 断言 Provider 等于替身地址的主机名，且不含端口、路径与查询串。
// baseURL 是替身地址；record 是待检查的用量摘要。
func assertResaleAIProviderHost(t *testing.T, baseURL string, record db.ResaleAIUsageRecord) {
	t.Helper()
	// parsed、parseErr 保存替身地址的解析结果与解析失败原因。
	parsed, parseErr := url.Parse(baseURL)
	if parseErr != nil {
		t.Fatalf("替身地址必须可解析: %v", parseErr)
	}
	if record.Provider != parsed.Hostname() {
		t.Fatalf("Provider 必须等于主机名且不含端口: got %q want %q", record.Provider, parsed.Hostname())
	}
	if parsed.Port() != "" && strings.Contains(record.Provider, parsed.Port()) {
		t.Fatalf("Provider 不得包含端口: %q", record.Provider)
	}
	if strings.Contains(record.Provider, baseURL) {
		t.Fatalf("Provider 不得保存完整地址: %q", record.Provider)
	}
}

// TestResaleAIUsageConstructorsRejectNilPorts 验证带记账的构造函数在任一端口缺失时立即失败，避免半构造对象被使用。
func TestResaleAIUsageConstructorsRejectNilPorts(t *testing.T) {
	// recorder 是可用的内存记账端口。
	recorder := &fakeResaleAIUsageRecorder{}
	// parser、parserErr 保存解析器构造结果与失败原因。
	parser, parserErr := NewResaleAIParserWithRecorder(nil, recorder)
	if parserErr == nil || parser != nil {
		t.Fatalf("配置端口缺失必须失败，got parser=%v err=%v", parser, parserErr)
	}
	// nilRecorderParser、nilRecorderErr 保存记账端口缺失时的解析器构造结果与失败原因。
	nilRecorderParser, nilRecorderErr := NewResaleAIParserWithRecorder(&fakeResaleAIConfig{}, nil)
	if nilRecorderErr == nil || nilRecorderParser != nil {
		t.Fatalf("记账端口缺失必须失败，got parser=%v err=%v", nilRecorderParser, nilRecorderErr)
	}
	// writer、writerErr 保存写稿器构造结果与失败原因。
	writer, writerErr := NewResaleAIDraftWriterWithRecorder(nil, recorder)
	if writerErr == nil || writer != nil {
		t.Fatalf("配置端口缺失必须失败，got writer=%v err=%v", writer, writerErr)
	}
	// nilRecorderWriter、nilRecorderWriterErr 保存记账端口缺失时的写稿器构造结果与失败原因。
	nilRecorderWriter, nilRecorderWriterErr := NewResaleAIDraftWriterWithRecorder(&fakeResaleAIConfig{}, nil)
	if nilRecorderWriterErr == nil || nilRecorderWriter != nil {
		t.Fatalf("记账端口缺失必须失败，got writer=%v err=%v", nilRecorderWriter, nilRecorderWriterErr)
	}
}

// TestResaleAIUsageNilRecorderKeepsBehavior 验证未装配记账端口时完全跳过记账，解析与写稿行为与接入前逐字一致。
func TestResaleAIUsageNilRecorderKeepsBehavior(t *testing.T) {
	// fake 是返回字段齐全响应的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(resaleAIFullCandidateJSON))
	// config 是指向该替身的内存配置。
	config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
	// parser 是走原构造函数、未装记账端口的解析器。
	parser := newTestResaleAIParser(t, fake, config)
	if parser.recorder != nil {
		t.Fatal("原构造函数不得装配记账端口")
	}

	// parsed、parseErr 保存解析结果与失败原因。
	parsed, parseErr := parser.Parse(context.Background(), testResaleUserID, "卖家标题：某品牌 X1 199.50 包邮")
	if parseErr != nil {
		t.Fatalf("未接入记账时解析必须成功: %v", parseErr)
	}
	if parsed.AskPriceCents != 19950 || parsed.Category != "数码" {
		t.Fatalf("解析结果必须与接入记账前一致: %+v", parsed)
	}

	// writerFake 是返回合法写稿的本地替身。
	writerFake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(resaleAIDraftReply("二手显示器", "自用一年")))
	// writerConfig 是指向该替身的内存配置。
	writerConfig := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
	// writer 是走原构造函数、未装记账端口的写稿器。
	writer := newTestResaleAIDraftWriter(t, writerFake, writerConfig, nil)
	if writer.recorder != nil {
		t.Fatal("原构造函数不得装配记账端口")
	}
	// result、writeErr 保存写稿结果与失败原因。
	result, writeErr := writer.WriteDraft(context.Background(), testResaleUserID, adapterSampleDraftWriteInput())
	if writeErr != nil {
		t.Fatalf("未接入记账时写稿必须成功: %v", writeErr)
	}
	if result.Title != "二手显示器" || result.Description != "自用一年" {
		t.Fatalf("写稿结果必须与接入记账前一致: %+v", result)
	}
}

// TestResaleAIUsageNilRecorderSkipsFailedCalls 验证未装配记账端口时失败路径也不记账，且错误文本与接入前逐字一致。
func TestResaleAIUsageNilRecorderSkipsFailedCalls(t *testing.T) {
	// fake 是返回非 2xx 的本地替身。
	fake := newResaleAITestServer(t, http.StatusInternalServerError, `{"error":{"message":"upstream boom"}}`)
	// config 是指向该替身的内存配置。
	config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
	// parser 是走原构造函数、未装记账端口的解析器。
	parser := newTestResaleAIParser(t, fake, config)

	// _, parseErr 保存失败原因；nil 记账端口不得让失败路径 panic。
	if _, parseErr := parser.Parse(context.Background(), testResaleUserID, "一坨粘贴文本"); parseErr == nil {
		t.Fatal("非 2xx 必须返回错误")
	}
	// parser.recorder 必须保持为 nil：失败路径既不得凭空装配记账端口，也不得触达任何记账调用。
	if parser.recorder != nil {
		t.Fatal("未装配记账端口时失败路径不得凭空产生记录器")
	}
	if fake.requestCount() != 1 {
		t.Fatalf("失败请求只允许发出一次，got %d", fake.requestCount())
	}
}

// TestResaleAIParserRecordsSuccessUsage 验证成功解析时记账内容正确：任务类型、模型名、主机名与上游 token 用量。
func TestResaleAIParserRecordsSuccessUsage(t *testing.T) {
	// fake 是返回带用量响应的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReplyWithUsage(resaleAIFullCandidateJSON, 120, 34, 154))
	// config 是指向该替身的内存配置。
	config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
	// recorder 是内存记账端口。
	recorder := &fakeResaleAIUsageRecorder{}
	// parser 是装了该记账端口的解析器。
	parser := newRecordedResaleAIParser(t, fake, config, recorder)

	// rawText 是本次解析使用的粘贴原文；它绝不能出现在用量记录里。
	rawText := "卖家标题：某品牌 X1 199.50 包邮"
	// parsed、parseErr 保存解析结果与失败原因。
	parsed, parseErr := parser.Parse(context.Background(), testResaleUserID, rawText)
	if parseErr != nil {
		t.Fatalf("Parse: %v", parseErr)
	}
	if parsed.AskPriceCents != 19950 {
		t.Fatalf("记账不得改变解析结果: %+v", parsed)
	}

	// record 是唯一一条落库摘要。
	record := recorder.only(t)
	if record.Status != resaleAIUsageStatusSuccess || record.ErrorKind != "" {
		t.Fatalf("成功记录必须 success 且无失败标签: %+v", record)
	}
	if record.UserID != testResaleUserID {
		t.Fatalf("必须按发起使用者归属: got %d want %d", record.UserID, testResaleUserID)
	}
	if record.TaskType != db.ResaleAIUsageTaskParse {
		t.Fatalf("任务类型必须是选品解析: %q", record.TaskType)
	}
	if record.Model != testResaleModel {
		t.Fatalf("必须记录实际发出的模型名: got %q want %q", record.Model, testResaleModel)
	}
	if record.PromptTokens != 120 || record.CompletionTokens != 34 || record.TotalTokens != 154 {
		t.Fatalf("token 用量必须取自上游 usage: %+v", record)
	}
	if record.DurationMS < 0 {
		t.Fatalf("耗时不得为负: %d", record.DurationMS)
	}
	assertResaleAIProviderHost(t, fake.server.URL, record)
	assertResaleAIUsageRecordLeaksNothing(t, record, []string{
		testResaleAPIKey, "sk-", rawText, "卖家标题",
		resaleAIChatReply(resaleAIFullCandidateJSON), "数码", "item-9",
		resaleParseSystemPrompt, "二手交易选品助手", fake.server.URL,
	})
}

// TestResaleAIParserRecordsZeroTokensWithoutUsage 验证上游不返回 usage 字段时三项 token 记 0，且仍记为成功。
func TestResaleAIParserRecordsZeroTokensWithoutUsage(t *testing.T) {
	// fake 是返回不含 usage 字段响应的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(resaleAIFullCandidateJSON))
	// config 是指向该替身的内存配置。
	config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
	// recorder 是内存记账端口。
	recorder := &fakeResaleAIUsageRecorder{}
	// parser 是装了该记账端口的解析器。
	parser := newRecordedResaleAIParser(t, fake, config, recorder)

	// _, parseErr 保存解析失败原因。
	if _, parseErr := parser.Parse(context.Background(), testResaleUserID, "一坨粘贴文本"); parseErr != nil {
		t.Fatalf("Parse: %v", parseErr)
	}
	// record 是唯一一条落库摘要。
	record := recorder.only(t)
	if record.Status != resaleAIUsageStatusSuccess || record.ErrorKind != "" {
		t.Fatalf("上游缺失 usage 仍必须记为成功: %+v", record)
	}
	if record.PromptTokens != 0 || record.CompletionTokens != 0 || record.TotalTokens != 0 {
		t.Fatalf("上游缺失 usage 时三项 token 必须记 0: %+v", record)
	}
}

// TestResaleAIParserRecordsHTTPStatusFailure 验证上游非 2xx 时记为失败、标签受控，且记录不含上游原始正文。
func TestResaleAIParserRecordsHTTPStatusFailure(t *testing.T) {
	// upstreamText 是上游返回的原始正文；它绝不能出现在用量记录里。
	upstreamText := `{"error":{"message":"invalid key sk-live-should-not-leak"}}`
	// fake 是返回该正文与 401 状态码的本地替身。
	fake := newResaleAITestServer(t, http.StatusUnauthorized, upstreamText)
	// config 是指向该替身的内存配置。
	config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
	// recorder 是内存记账端口。
	recorder := &fakeResaleAIUsageRecorder{}
	// parser 是装了该记账端口的解析器。
	parser := newRecordedResaleAIParser(t, fake, config, recorder)

	// _, parseErr 保存解析失败原因。
	if _, parseErr := parser.Parse(context.Background(), testResaleUserID, "一坨粘贴文本"); parseErr == nil {
		t.Fatal("非 2xx 必须返回错误")
	}
	// record 是唯一一条落库摘要。
	record := recorder.only(t)
	if record.Status != resaleAIUsageStatusFailed {
		t.Fatalf("非 2xx 必须记为失败: %+v", record)
	}
	if !resaleAIErrorKindAllowlist[record.ErrorKind] {
		t.Fatalf("失败标签必须受控: %q", record.ErrorKind)
	}
	if record.PromptTokens != 0 || record.CompletionTokens != 0 || record.TotalTokens != 0 {
		t.Fatalf("失败时三项 token 必须记 0: %+v", record)
	}
	assertResaleAIUsageRecordLeaksNothing(t, record, []string{
		testResaleAPIKey, "sk-", "sk-live", "should-not-leak", "invalid key", upstreamText, fake.server.URL,
	})
}

// TestResaleAIParserRecordsDecodeFailure 验证上游返回非法 JSON 时记为失败且标签受控。
func TestResaleAIParserRecordsDecodeFailure(t *testing.T) {
	// fake 是返回非法 JSON 的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, "<html>bad gateway</html>")
	// config 是指向该替身的内存配置。
	config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
	// recorder 是内存记账端口。
	recorder := &fakeResaleAIUsageRecorder{}
	// parser 是装了该记账端口的解析器。
	parser := newRecordedResaleAIParser(t, fake, config, recorder)

	// _, parseErr 保存解析失败原因。
	if _, parseErr := parser.Parse(context.Background(), testResaleUserID, "一坨粘贴文本"); parseErr == nil {
		t.Fatal("非法 JSON 必须返回错误")
	}
	// record 是唯一一条落库摘要。
	record := recorder.only(t)
	if record.Status != resaleAIUsageStatusFailed {
		t.Fatalf("非法 JSON 必须记为失败: %+v", record)
	}
	if record.ErrorKind != resaleAIErrorKindDecode {
		t.Fatalf("非法 JSON 必须归为解码失败: %q", record.ErrorKind)
	}
	assertResaleAIUsageRecordLeaksNothing(t, record, []string{
		testResaleAPIKey, "sk-", "bad gateway", "<html>", fake.server.URL,
	})
}

// TestResaleAIParserRecordsConfigFailureWithoutRequest 验证配置读取失败时按 config 分类记账、耗时为 0 且零请求。
func TestResaleAIParserRecordsConfigFailureWithoutRequest(t *testing.T) {
	// fake 是用于统计请求数的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(resaleAIFullCandidateJSON))
	// config 是读取失败的内存配置。
	config := &fakeResaleAIConfig{err: errors.New("系统设置不可用")}
	// recorder 是内存记账端口。
	recorder := &fakeResaleAIUsageRecorder{}
	// parser 是装了该记账端口的解析器。
	parser := newRecordedResaleAIParser(t, fake, config, recorder)

	// _, parseErr 保存解析失败原因。
	if _, parseErr := parser.Parse(context.Background(), testResaleUserID, "一坨粘贴文本"); parseErr == nil {
		t.Fatal("配置读取失败必须返回错误")
	}
	if fake.requestCount() != 0 {
		t.Fatalf("配置读取失败时不得发出请求，got %d", fake.requestCount())
	}
	// record 是唯一一条落库摘要。
	record := recorder.only(t)
	if record.Status != resaleAIUsageStatusFailed || record.ErrorKind != resaleAIErrorKindConfig {
		t.Fatalf("配置失败必须记为 failed/config: %+v", record)
	}
	if record.DurationMS != 0 {
		t.Fatalf("零请求失败耗时必须为 0: %d", record.DurationMS)
	}
	assertResaleAIUsageRecordLeaksNothing(t, record, []string{
		testResaleAPIKey, "sk-", "系统设置不可用", fake.server.URL,
	})
}

// TestResaleAIParserRecordsMissingModelWithoutRequest 验证模型名未配置时按 config 分类记账、耗时为 0 且零请求。
func TestResaleAIParserRecordsMissingModelWithoutRequest(t *testing.T) {
	// fake 是用于统计请求数的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(resaleAIFullCandidateJSON))
	// config 是模型名为空的内存配置。
	config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: "  "}
	// recorder 是内存记账端口。
	recorder := &fakeResaleAIUsageRecorder{}
	// parser 是装了该记账端口的解析器。
	parser := newRecordedResaleAIParser(t, fake, config, recorder)

	// _, parseErr 保存解析失败原因。
	if _, parseErr := parser.Parse(context.Background(), testResaleUserID, "一坨粘贴文本"); parseErr == nil {
		t.Fatal("模型未配置必须返回错误")
	}
	if fake.requestCount() != 0 {
		t.Fatalf("模型未配置时不得发出请求，got %d", fake.requestCount())
	}
	// record 是唯一一条落库摘要。
	record := recorder.only(t)
	if record.Status != resaleAIUsageStatusFailed || record.ErrorKind != resaleAIErrorKindConfig {
		t.Fatalf("配置不全必须记为 failed/config: %+v", record)
	}
	if record.DurationMS != 0 {
		t.Fatalf("零请求失败耗时必须为 0: %d", record.DurationMS)
	}
	if record.Model != "" {
		t.Fatalf("模型未配置时不得凭空写入模型名: %q", record.Model)
	}
}

// TestResaleAIParserKeepsResultWhenRecorderFails 验证记账写入失败时解析仍然成功返回，记账绝不改变主流程结果。
func TestResaleAIParserKeepsResultWhenRecorderFails(t *testing.T) {
	// fake 是返回带用量响应的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReplyWithUsage(resaleAIFullCandidateJSON, 7, 3, 10))
	// config 是指向该替身的内存配置。
	config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
	// recorder 是固定写入失败的内存记账端口。
	recorder := &fakeResaleAIUsageRecorder{err: errors.New("账本不可用")}
	// parser 是装了该记账端口的解析器。
	parser := newRecordedResaleAIParser(t, fake, config, recorder)

	// parsed、parseErr 保存解析结果与失败原因；记账失败不得把成功的解析翻成错误。
	parsed, parseErr := parser.Parse(context.Background(), testResaleUserID, "卖家标题：某品牌 X1 199.50 包邮")
	if parseErr != nil {
		t.Fatalf("记账失败不得影响主流程: %v", parseErr)
	}
	if parsed.AskPriceCents != 19950 || parsed.Category != "数码" {
		t.Fatalf("解析结果必须完整返回: %+v", parsed)
	}
	if len(recorder.snapshot()) != 1 {
		t.Fatalf("记账仍必须被尝试一次，got %d", len(recorder.snapshot()))
	}
}

// TestResaleAIDraftWriterRecordsSuccessUsage 验证成功写稿时记账内容正确：任务类型、模型名、主机名与上游 token 用量。
func TestResaleAIDraftWriterRecordsSuccessUsage(t *testing.T) {
	// fake 是返回带用量写稿响应的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReplyWithUsage(
		resaleAIDraftReply("某品牌 X1 二手显示器 九九新", "九九新，仅拆封。配件：原装盒、电源线。序列号：SN-0001。瑕疵：边框有一处磕碰。"),
		210, 88, 298))
	// config 是指向该替身的内存配置。
	config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
	// recorder 是内存记账端口。
	recorder := &fakeResaleAIUsageRecorder{}
	// writer 是装了该记账端口的写稿器。
	writer := newRecordedResaleAIDraftWriter(t, fake, config, recorder)

	// result、writeErr 保存写稿结果与失败原因。
	result, writeErr := writer.WriteDraft(context.Background(), testResaleUserID, adapterSampleDraftWriteInput())
	if writeErr != nil {
		t.Fatalf("WriteDraft: %v", writeErr)
	}
	if result.Title != "某品牌 X1 二手显示器 九九新" {
		t.Fatalf("记账不得改变写稿结果: %+v", result)
	}

	// record 是唯一一条落库摘要。
	record := recorder.only(t)
	if record.Status != resaleAIUsageStatusSuccess || record.ErrorKind != "" {
		t.Fatalf("成功记录必须 success 且无失败标签: %+v", record)
	}
	if record.UserID != testResaleUserID {
		t.Fatalf("必须按发起使用者归属: got %d want %d", record.UserID, testResaleUserID)
	}
	if record.TaskType != db.ResaleAIUsageTaskDraft {
		t.Fatalf("任务类型必须是上架写稿: %q", record.TaskType)
	}
	if record.Model != testResaleModel {
		t.Fatalf("必须记录实际发出的模型名: got %q want %q", record.Model, testResaleModel)
	}
	if record.PromptTokens != 210 || record.CompletionTokens != 88 || record.TotalTokens != 298 {
		t.Fatalf("token 用量必须取自上游 usage: %+v", record)
	}
	if record.DurationMS < 0 {
		t.Fatalf("耗时不得为负: %d", record.DurationMS)
	}
	assertResaleAIProviderHost(t, fake.server.URL, record)
	assertResaleAIUsageRecordLeaksNothing(t, record, []string{
		testResaleAPIKey, "sk-", "某品牌", "SN-0001", "边框有一处磕碰", "九九新",
		resaleDraftSystemPrompt, "二手交易上架文案助手", fake.server.URL,
	})
}

// TestResaleAIDraftWriterRecordsInvalidContentFailure 验证落地校验拒绝时记为失败且标签受控，记录不含模型原文。
func TestResaleAIDraftWriterRecordsInvalidContentFailure(t *testing.T) {
	// fake 是返回缺标题写稿响应的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReplyWithUsage(
		resaleAIDraftReply("   ", "自用一年"), 10, 2, 12))
	// config 是指向该替身的内存配置。
	config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
	// recorder 是内存记账端口。
	recorder := &fakeResaleAIUsageRecorder{}
	// writer 是装了该记账端口的写稿器。
	writer := newRecordedResaleAIDraftWriter(t, fake, config, recorder)

	// _, writeErr 保存写稿失败原因。
	if _, writeErr := writer.WriteDraft(context.Background(), testResaleUserID, adapterSampleDraftWriteInput()); writeErr == nil {
		t.Fatal("缺标题必须返回错误")
	}
	// record 是唯一一条落库摘要。
	record := recorder.only(t)
	if record.Status != resaleAIUsageStatusFailed || record.ErrorKind != resaleAIErrorKindInvalidContent {
		t.Fatalf("落地校验拒绝必须记为 failed/invalid_content: %+v", record)
	}
	if record.PromptTokens != 0 || record.CompletionTokens != 0 || record.TotalTokens != 0 {
		t.Fatalf("失败时三项 token 必须记 0: %+v", record)
	}
	assertResaleAIUsageRecordLeaksNothing(t, record, []string{
		testResaleAPIKey, "sk-", "自用一年", "某品牌", "SN-0001", fake.server.URL,
	})
}

// TestResaleAIDraftWriterRecordsConfigFailureWithoutRequest 验证写稿配置读取失败时按 config 分类记账、耗时为 0 且零请求。
func TestResaleAIDraftWriterRecordsConfigFailureWithoutRequest(t *testing.T) {
	// fake 是用于统计请求数的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReply(resaleAIDraftReply("二手显示器", "自用一年")))
	// config 是读取失败的内存配置。
	config := &fakeResaleAIConfig{err: errors.New("系统设置不可用")}
	// recorder 是内存记账端口。
	recorder := &fakeResaleAIUsageRecorder{}
	// writer 是装了该记账端口的写稿器。
	writer := newRecordedResaleAIDraftWriter(t, fake, config, recorder)

	// _, writeErr 保存写稿失败原因。
	if _, writeErr := writer.WriteDraft(context.Background(), testResaleUserID, adapterSampleDraftWriteInput()); writeErr == nil {
		t.Fatal("配置读取失败必须返回错误")
	}
	if fake.requestCount() != 0 {
		t.Fatalf("配置读取失败时不得发出请求，got %d", fake.requestCount())
	}
	// record 是唯一一条落库摘要。
	record := recorder.only(t)
	if record.Status != resaleAIUsageStatusFailed || record.ErrorKind != resaleAIErrorKindConfig {
		t.Fatalf("配置失败必须记为 failed/config: %+v", record)
	}
	if record.DurationMS != 0 {
		t.Fatalf("零请求失败耗时必须为 0: %d", record.DurationMS)
	}
}

// TestResaleAIDraftWriterKeepsResultWhenRecorderFails 验证记账写入失败时写稿仍然成功返回。
func TestResaleAIDraftWriterKeepsResultWhenRecorderFails(t *testing.T) {
	// fake 是返回合法写稿的本地替身。
	fake := newResaleAITestServer(t, http.StatusOK, resaleAIChatReplyWithUsage(
		resaleAIDraftReply("二手显示器", "自用一年"), 5, 6, 11))
	// config 是指向该替身的内存配置。
	config := &fakeResaleAIConfig{apiKey: testResaleAPIKey, model: testResaleModel}
	// recorder 是固定写入失败的内存记账端口。
	recorder := &fakeResaleAIUsageRecorder{err: errors.New("账本不可用")}
	// writer 是装了该记账端口的写稿器。
	writer := newRecordedResaleAIDraftWriter(t, fake, config, recorder)

	// result、writeErr 保存写稿结果与失败原因；记账失败不得把成功的写稿翻成错误。
	result, writeErr := writer.WriteDraft(context.Background(), testResaleUserID, adapterSampleDraftWriteInput())
	if writeErr != nil {
		t.Fatalf("记账失败不得影响主流程: %v", writeErr)
	}
	if result.Title != "二手显示器" || result.Description != "自用一年" {
		t.Fatalf("写稿结果必须完整返回: %+v", result)
	}
	if len(recorder.snapshot()) != 1 {
		t.Fatalf("记账仍必须被尝试一次，got %d", len(recorder.snapshot()))
	}
}

// TestResaleAIProviderHostOnlyKeepsHostname 验证 Provider 提取只保留主机名：不含端口、路径、查询串与凭证。
func TestResaleAIProviderHostOnlyKeepsHostname(t *testing.T) {
	// cases 是「端点地址、期望主机名」组合，覆盖带端口、带路径、带查询串、带凭证、大小写与无法解析的地址。
	cases := []struct {
		// baseURL 是待提取的端点地址。
		baseURL string
		// want 是期望得到的主机名；空串表示不得回退为完整地址。
		want string
	}{
		{baseURL: "https://api.example.test:8443/v1", want: "api.example.test"},
		{baseURL: "https://API.Example.TEST/v1/chat", want: "api.example.test"},
		{baseURL: "https://user:pass@api.example.test/v1?token=abc", want: "api.example.test"},
		{baseURL: "  https://api.example.test/v1  ", want: "api.example.test"},
		{baseURL: "://invalid", want: ""},
		{baseURL: "", want: ""},
	}
	// current 是当前子测试用例。
	for _, current := range cases {
		// current 保存当前子测试独占的用例副本。
		current := current
		// 子测试用当前端点地址作为名称；t 是该子测试自己的测试句柄，与父测试的断言失败隔离。
		t.Run(current.baseURL, func(t *testing.T) {
			// got 是实际提取到的主机名。
			got := resaleAIProviderHost(current.baseURL)
			if got != current.want {
				t.Fatalf("主机名提取不符: got %q want %q", got, current.want)
			}
			if current.want != "" && strings.Contains(got, "pass") {
				t.Fatalf("主机名不得包含凭证: %q", got)
			}
		})
	}
}

// TestResaleAIFailureKindPrefersContextState 验证失败归类优先看调用方上下文，再看传输层超时，最后才取阶段标签。
func TestResaleAIFailureKindPrefersContextState(t *testing.T) {
	// cancelledCtx 是已取消的上下文。
	cancelledCtx, cancelCancelled := context.WithCancel(context.Background())
	cancelCancelled()
	// stageErr 是带受控阶段标签的错误。
	stageErr := newResaleAIStageError(resaleAIErrorKindHTTPStatus, "AI 解析请求失败: HTTP 500")
	// cancelledKind 是上下文已取消时得到的归类结果。
	if cancelledKind := resaleAIFailureKind(cancelledCtx, stageErr, ""); cancelledKind != resaleAIErrorKindCancelled {
		t.Fatalf("上下文取消必须优先: %q", cancelledKind)
	}
	// chainedKind 是只靠错误链上的阶段标签得到的归类结果。
	if chainedKind := resaleAIFailureKind(context.Background(), stageErr, ""); chainedKind != resaleAIErrorKindHTTPStatus {
		t.Fatalf("错误链上的阶段标签必须被采用: %q", chainedKind)
	}
	// callerKind 是调用点已知阶段优先于错误链时得到的归类结果。
	if callerKind := resaleAIFailureKind(context.Background(), stageErr, resaleAIErrorKindRequestError); callerKind != resaleAIErrorKindRequestError {
		t.Fatalf("调用点已知阶段必须优先于错误链: %q", callerKind)
	}
	// unknownKind 是无法归类时得到的归类结果。
	if unknownKind := resaleAIFailureKind(context.Background(), errors.New("未知失败"), ""); unknownKind != resaleAIErrorKindUnknown {
		t.Fatalf("无法归类必须落到 unknown: %q", unknownKind)
	}
	// emptyKind 是没有错误时得到的归类结果。
	if emptyKind := resaleAIFailureKind(context.Background(), nil, ""); emptyKind != "" {
		t.Fatalf("无错误时不得产生失败标签: %q", emptyKind)
	}
	// timeoutErr 是声明 Timeout 的传输层错误。
	timeoutErr := &resaleAITimeoutStub{}
	// timeoutKind 是传输层超时优先于阶段标签时得到的归类结果。
	if timeoutKind := resaleAIFailureKind(context.Background(), timeoutErr, resaleAIErrorKindRequestError); timeoutKind != resaleAIErrorKindTimeout {
		t.Fatalf("传输层超时必须优先于阶段标签: %q", timeoutKind)
	}
}

// resaleAITimeoutStub 是声明 Timeout 的最小传输层错误替身，用于验证超时归类不依赖具体客户端实现。
type resaleAITimeoutStub struct{}

// Error 返回替身错误的固定文本；文本不承载任何凭证。
func (e *resaleAITimeoutStub) Error() string {
	return "模拟传输层超时"
}

// Timeout 恒返回 true，表示这是传输层超时而不是普通连接失败。
func (e *resaleAITimeoutStub) Timeout() bool {
	return true
}

// TestExtractResaleAIChatContentWithUsage 验证单次解码同时取回正文与用量，且旧签名行为逐字不变。
func TestExtractResaleAIChatContentWithUsage(t *testing.T) {
	// raw 是带 usage 的完整响应正文。
	raw := []byte(resaleAIChatReplyWithUsage(resaleAIFullCandidateJSON, 11, 22, 33))
	// content、usage、extractErr 分别是模型正文、上游用量与提取失败原因。
	content, usage, extractErr := extractResaleAIChatContentWithUsage(raw)
	if extractErr != nil {
		t.Fatalf("带 usage 的响应必须可提取: %v", extractErr)
	}
	if content != resaleAIFullCandidateJSON {
		t.Fatalf("正文必须与旧签名一致: %q", content)
	}
	if usage.PromptTokens != 11 || usage.CompletionTokens != 22 || usage.TotalTokens != 33 {
		t.Fatalf("用量必须取自上游 usage: %+v", usage)
	}

	// legacyContent、legacyErr 是旧签名的提取结果；它必须与新函数逐字一致。
	legacyContent, legacyErr := extractResaleAIChatContent(raw)
	if legacyErr != nil || legacyContent != content {
		t.Fatalf("旧签名行为必须不变: content=%q err=%v", legacyContent, legacyErr)
	}

	// _, brokenUsage、brokenErr 是非法 JSON 的提取结果与用量；失败时用量必须为零值。
	_, brokenUsage, brokenErr := extractResaleAIChatContentWithUsage([]byte("<html>bad gateway</html>"))
	if brokenErr == nil {
		t.Fatal("非法 JSON 必须返回错误")
	}
	if brokenUsage.PromptTokens != 0 || brokenUsage.CompletionTokens != 0 || brokenUsage.TotalTokens != 0 {
		t.Fatalf("提取失败时用量必须为零值: %+v", brokenUsage)
	}
	if !strings.Contains(brokenErr.Error(), "不是合法的 JSON") {
		t.Fatalf("失败文本必须与接入前逐字一致: %v", brokenErr)
	}
}

// TestResaleAIUsageTaskHelpersForwardToTaskType 验证视觉、OCR 与去噪三个记账辅助函数各自固定正确的任务类型，
// 并且成功/失败状态、宿主主机名、模型名、token、耗时与受控分类都被原样转发给账本端口。
func TestResaleAIUsageTaskHelpersForwardToTaskType(t *testing.T) {
	// sampleUsage 是上游 token 用量样例；三项取值互不相同，便于发现字段错位。
	sampleUsage := resaleAIChatUsage{PromptTokens: 11, CompletionTokens: 22, TotalTokens: 33}
	// cases 是「名称、记账辅助函数、期望任务类型」组合，覆盖本批新增的三个辅助函数。
	cases := []struct {
		// name 是子测试名称。
		name string
		// call 是被测的记账辅助函数；它只固定任务类型，其余参数原样转发。
		call func(ctx context.Context, recorder ResaleAIUsageRecorder, userID int64, baseURL, model string, usage resaleAIChatUsage, durationMS int64, errorKind string)
		// wantTaskType 是期望写入账本的任务类型常量。
		wantTaskType string
	}{
		{
			name:         "视觉链路",
			call:         recordResaleAIVisionUsage,
			wantTaskType: db.ResaleAIUsageTaskVision,
		},
		{
			name:         "面单 OCR",
			call:         recordResaleAIOcrUsage,
			wantTaskType: db.ResaleAIUsageTaskOcr,
		},
		{
			name:         "行情去噪",
			call:         recordResaleAIDenoiseUsage,
			wantTaskType: db.ResaleAIUsageTaskDenoise,
		},
	}
	// testCase 是当前遍历的记账辅助函数组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			// recorder 是内存记账端口。
			recorder := &fakeResaleAIUsageRecorder{}
			// baseURL 是带端口与路径的模拟端点地址；记录里只能保留主机名。
			baseURL := "https://api.example.test:8443/v1"
			// testCase.call 成功调用：errorKind 为空串即表示成功。
			testCase.call(context.Background(), recorder, testResaleUserID, baseURL, "  vision-model  ", sampleUsage, 250, "")
			// successRecord 是成功调用的唯一一条记录。
			successRecord := recorder.only(t)
			if successRecord.TaskType != testCase.wantTaskType {
				t.Fatalf("任务类型必须固定: got %q want %q", successRecord.TaskType, testCase.wantTaskType)
			}
			if successRecord.Status != resaleAIUsageStatusSuccess || successRecord.ErrorKind != "" {
				t.Fatalf("成功记录必须 success 且无失败标签: %+v", successRecord)
			}
			if successRecord.UserID != testResaleUserID || successRecord.Model != "vision-model" {
				t.Fatalf("使用者与模型名必须归一后转发: %+v", successRecord)
			}
			if successRecord.PromptTokens != 11 || successRecord.CompletionTokens != 22 || successRecord.TotalTokens != 33 || successRecord.DurationMS != 250 {
				t.Fatalf("用量与耗时必须原样转发: %+v", successRecord)
			}
			if successRecord.Provider != "api.example.test" {
				t.Fatalf("Provider 只能保留主机名: %q", successRecord.Provider)
			}

			// failedRecorder 是用于记录失败调用的内存记账端口。
			failedRecorder := &fakeResaleAIUsageRecorder{}
			// testCase.call 失败调用：受控失败标签必须原样保留。
			testCase.call(context.Background(), failedRecorder, testResaleUserID, baseURL, "vision-model", resaleAIChatUsage{}, -5, resaleAIErrorKindTimeout)
			// failedRecord 是失败调用的唯一一条记录。
			failedRecord := failedRecorder.only(t)
			if failedRecord.Status != resaleAIUsageStatusFailed || failedRecord.ErrorKind != resaleAIErrorKindTimeout {
				t.Fatalf("失败记录必须保留受控标签: %+v", failedRecord)
			}
			if failedRecord.DurationMS != 0 {
				t.Fatalf("负耗时必须钳制为 0: %d", failedRecord.DurationMS)
			}
			if failedRecord.TaskType != testCase.wantTaskType {
				t.Fatalf("失败记录也必须固定任务类型: got %q want %q", failedRecord.TaskType, testCase.wantTaskType)
			}
		})
	}
}

// TestResaleAIUsageTaskHelpersTolerateNilAndFailingRecorder 验证记账辅助函数在未装配记账端口时不 panic 且不产生记录，
// 在账本写入失败时也不 panic、不回传错误（函数无返回值，纯旁路）。
func TestResaleAIUsageTaskHelpersTolerateNilAndFailingRecorder(t *testing.T) {
	// helpers 是全部三个记账辅助函数，逐一验证空端口与失败端口的容错行为。
	helpers := []func(ctx context.Context, recorder ResaleAIUsageRecorder, userID int64, baseURL, model string, usage resaleAIChatUsage, durationMS int64, errorKind string){
		recordResaleAIVisionUsage,
		recordResaleAIOcrUsage,
		recordResaleAIDenoiseUsage,
	}
	// failingRecorder 是固定写入失败的内存记账端口，用来确认记账被尝试且错误被丢弃。
	failingRecorder := &fakeResaleAIUsageRecorder{err: errors.New("账本不可用")}
	// call 是当前遍历的记账辅助函数。
	for _, call := range helpers {
		// 未装配记账端口：不得 panic，也不得凭空产生记录。
		call(context.Background(), nil, testResaleUserID, "https://api.example.test/v1", testResaleModel, resaleAIChatUsage{}, 10, "")
		// 记账端口返回错误：不得 panic，且记账确实被尝试一次（错误被静默丢弃）。
		call(context.Background(), failingRecorder, testResaleUserID, "https://api.example.test/v1", testResaleModel, resaleAIChatUsage{}, 10, "")
	}
	// got 是失败账本实际收到的记账尝试次数，应等于辅助函数数量乘以一次失败调用。
	if got := len(failingRecorder.snapshot()); got != len(helpers) {
		t.Fatalf("失败账本仍必须被尝试调用 %d 次，got %d", len(helpers), got)
	}
}
