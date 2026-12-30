package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestResaleCandidateHandlersContract 覆盖选品池六个端点的真实成功响应契约与全部失败分支。
//
// 本测试不注入任何平台替身：选品池与四层筛选全程只读写本地数据，一个平台请求都不允许产生。
// 测试库没有配置 AI 密钥，因此录入必然走解析降级路径：候选仍然入库，原文保留，
// 结构化字段保持零值并在 notes 里标注失败原因——这正是「AI 不可用时选品池仍然可用」这一设计的事实。
func TestResaleCandidateHandlersContract(t *testing.T) {
	// srv、_、cleanup 分别是测试 HTTP 服务、数据库与资源释放函数。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// handler 是完整路由树；session 是管理员会话。
	handler := srv.Router()
	// session 保存 loginHelper 的返回结果。
	session := loginHelper(t, handler)

	// 没有任何候选时列表必须是空数组而不是 null：前端与 OpenAPI 的 array 类型都不接受 null。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/candidates", nil); rec.Code != http.StatusOK ||
		strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("空选品池必须返回空数组: status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 录入：服务端先落原文再解析，解析降级不影响录入成功。
	// created 保存 resaleRequest 的返回结果。
	created := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/candidates",
		[]byte(`{"raw_text":"  卖家标题：某品牌 X1 耳机 199 包邮，成色 95 新，配件齐全  "}`))
	// candidate 保存新建候选响应。
	var candidate resaleCandidateResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(created.Body.Bytes(), &candidate); err != nil || created.Code != http.StatusCreated || candidate.ID == 0 {
		t.Fatalf("create candidate status=%d body=%s", created.Code, created.Body.String())
	}
	// 原文是候选的唯一事实来源，必须去除首尾空白后原样入库。
	if candidate.RawText != "卖家标题：某品牌 X1 耳机 199 包邮，成色 95 新，配件齐全" {
		t.Fatalf("原文必须去除首尾空白后入库: %q", candidate.RawText)
	}
	// 未配置 AI 密钥时解析降级：notes 恰好一条且以固定前缀开头，结构化字段保持零值等人工补齐。
	// 不断言具体失败文案：失败原因取决于数据库里 AI 配置的缺失形态，只断言「降级且可识别」这一事实。
	if len(candidate.Parsed.Notes) != 1 || !strings.HasPrefix(candidate.Parsed.Notes[0], "AI 解析失败：") {
		t.Fatalf("未配置 AI 密钥时必须降级保留原文并给出提示: %+v", candidate.Parsed)
	}
	if candidate.Parsed.Brand != "" || candidate.Parsed.Model != "" || candidate.Parsed.AskPrice != "0.00" || candidate.Parsed.Confidence == nil {
		t.Fatalf("解析降级时结构化字段必须保持零值且置信度为空对象: %+v", candidate.Parsed)
	}
	if candidate.Decision != "" {
		t.Fatalf("新候选在筛选前不得带结论: %q", candidate.Decision)
	}
	// candidatePath 是目标候选路径。
	candidatePath := "/api/v1/resale/candidates/" + itoa(candidate.ID)

	// 录入回收底价：成功返回 200 与写入后读回的完整候选，来源说明必须去除首尾空白。
	// floored 保存录入回收底价的响应。
	floored := resaleRequest(t, handler, session, http.MethodPut, candidatePath+"/resale-floor",
		[]byte(`{"floor_cents":8800,"source":"  转转询价  "}`))
	// flooredCandidate 保存录入底价后读回的完整候选。
	var flooredCandidate resaleCandidateResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(floored.Body.Bytes(), &flooredCandidate); err != nil || floored.Code != http.StatusOK {
		t.Fatalf("录入回收底价 status=%d body=%s", floored.Code, floored.Body.String())
	}
	if flooredCandidate.ResaleFloorCents != 8800 || flooredCandidate.ResaleFloorSource != "转转询价" {
		t.Fatalf("回收底价与来源说明必须落库且来源去除首尾空白: %+v", flooredCandidate)
	}
	if flooredCandidate.RawText != candidate.RawText || flooredCandidate.ID != candidate.ID {
		t.Fatalf("录入底价不得改写原文与主键: %+v", flooredCandidate)
	}

	// 列表与单条读取。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/candidates", nil); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), "某品牌 X1 耳机") {
		t.Fatalf("list candidates status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodGet, candidatePath, nil); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"raw_text":"卖家标题：某品牌 X1 耳机 199 包邮，成色 95 新，配件齐全"`) {
		t.Fatalf("get candidate status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 四层筛选：无行情、要价未知、流动性数据缺失，三者都只能降级为观察，绝不能给出自信的买入建议。
	// screened 保存 resaleRequest 的返回结果。
	screened := resaleRequest(t, handler, session, http.MethodPost, candidatePath+"/screen", nil)
	// screening 保存筛选结论响应。
	var screening resaleScreeningResultResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(screened.Body.Bytes(), &screening); err != nil || screened.Code != http.StatusOK {
		t.Fatalf("screen candidate status=%d body=%s", screened.Code, screened.Body.String())
	}
	if screening.Decision != "watch" || len(screening.Layers) != 4 || screening.Calibrated {
		t.Fatalf("未校准候选必须判为观察并保留四层留痕: %+v", screening)
	}
	// 留痕顺序是筛选结论可复核的前提：使用者按固定顺序才能把结论和公式对上。
	if screening.Layers[0].Layer != "hard_filter" || screening.Layers[1].Layer != "expected_price" ||
		screening.Layers[2].Layer != "max_bid" || screening.Layers[3].Layer != "liquidity" {
		t.Fatalf("四层留痕顺序必须固定: %+v", screening.Layers)
	}
	// 未校准时不得产出任何金额：零值预期售价一旦被当成可信价格，就会反解出错误的高可出价。
	if screening.ExpectedPrice != "0.00" || screening.MaxBid != "0.00" || screening.EstimatedProfit != "0.00" ||
		screening.ProfitPerDay != "0.00" || screening.PressureDays != 0 {
		t.Fatalf("未校准候选不得产出金额: %+v", screening)
	}
	if len(screening.Warnings) == 0 {
		t.Fatalf("未校准候选必须给出可展示的中文警示: %+v", screening)
	}
	// 筛选结论必须写回候选，且只能改写结论：原文与解析结果不得被筛选改写。
	// afterScreen 保存筛选后读回的候选。
	var afterScreen resaleCandidateResponse
	// rec 保存 resaleRequest 的返回结果。
	rec := resaleRequest(t, handler, session, http.MethodGet, candidatePath, nil)
	// err 是读回候选响应体的反序列化结果，用于确认响应可被前端契约解析。
	if err := json.Unmarshal(rec.Body.Bytes(), &afterScreen); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("read screened candidate status=%d body=%s", rec.Code, rec.Body.String())
	}
	if afterScreen.Decision != "watch" || afterScreen.RawText != candidate.RawText || len(afterScreen.Parsed.Notes) != 1 {
		t.Fatalf("筛选必须写回结论且保留原文与解析结果: %+v", afterScreen)
	}
	// 筛选走的是整结构覆盖写回，回收底价必须不被清空：这是本批次最关键的回归点。
	if afterScreen.ResaleFloorCents != 8800 || afterScreen.ResaleFloorSource != "转转询价" {
		t.Fatalf("筛选不得清空回收底价: %+v", afterScreen)
	}

	// 批量筛选：空批量合法且返回空数组；带主键的结论才能在重排后对应回具体候选。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/candidates/screen-batch",
		[]byte(`{"candidate_ids":[]}`)); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("空批量筛选必须返回 200 与空数组: status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 省略 candidate_ids 字段同样合法：契约与 DTO 都把它声明为可选，因此必须返回 200 与空数组而不是 400。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/candidates/screen-batch",
		[]byte(`{}`)); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("省略主键列表的批量筛选必须返回 200 与空数组: status=%d body=%s", rec.Code, rec.Body.String())
	}
	// batched 保存批量筛选的响应。
	batched := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/candidates/screen-batch",
		[]byte(`{"candidate_ids":[`+itoa(candidate.ID)+`]}`))
	// batchEntries 保存带主键的批量筛选结论。
	var batchEntries []resaleCandidateScreeningEntryResponse
	// err 保存 Unmarshal 调用的失败原因。
	if err := json.Unmarshal(batched.Body.Bytes(), &batchEntries); err != nil || batched.Code != http.StatusOK {
		t.Fatalf("batch screen status=%d body=%s", batched.Code, batched.Body.String())
	}
	if len(batchEntries) != 1 || batchEntries[0].CandidateID != candidate.ID {
		t.Fatalf("批量筛选结论必须带候选主键: %+v", batchEntries)
	}
	// 批量结论与单条筛选同形状：调用方按同一套留痕展示，不为批量另开一套字段。
	if batchEntries[0].Result.Decision != "watch" || len(batchEntries[0].Result.Layers) != 4 || batchEntries[0].Result.Calibrated {
		t.Fatalf("批量结论必须与单条筛选同形状: %+v", batchEntries[0].Result)
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/candidates/screen-batch",
		[]byte(`{`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("批量筛选坏 JSON status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/candidates/screen-batch",
		[]byte(`{"candidate_ids":[999999]}`)); rec.Code != http.StatusNotFound {
		t.Fatalf("批量筛选不存在的候选 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 超过单批硬上限必须 400 且不触碰任何候选：批量是本地计算，但也不允许一次扫完整个选品池。
	// tooManyIDs 是 101 个主键的 JSON 数组字面量，比应用层硬上限多一个。
	tooManyIDs := strings.Repeat("1,", 100) + "1"
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/candidates/screen-batch",
		[]byte(`{"candidate_ids":[`+tooManyIDs+`]}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("超上限批量筛选 status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 人工覆盖结论：使用者可以推翻筛选建议，结论取值由应用层校验。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPut, candidatePath+"/decision",
		[]byte(`{"decision":"pass"}`)); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"success":true`) {
		t.Fatalf("update decision status=%d body=%s", rec.Code, rec.Body.String())
	}
	// overridden 保存覆盖结论后读回的候选。
	var overridden resaleCandidateResponse
	// rec 保存 resaleRequest 的返回结果。
	rec = resaleRequest(t, handler, session, http.MethodGet, candidatePath, nil)
	// err 是读回候选响应体的反序列化结果，用于确认响应可被前端契约解析。
	if err := json.Unmarshal(rec.Body.Bytes(), &overridden); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("read overridden candidate status=%d body=%s", rec.Code, rec.Body.String())
	}
	if overridden.Decision != "pass" {
		t.Fatalf("人工结论必须持久化: %+v", overridden)
	}
	if overridden.ResaleFloorCents != 8800 || overridden.ResaleFloorSource != "转转询价" {
		t.Fatalf("人工改结论不得清空回收底价: %+v", overridden)
	}

	// 校验失败与不存在：非法输入一律在触碰持久化之前被拒绝。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/candidates",
		[]byte(`{"raw_text":"   "}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("空白原文 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/candidates",
		[]byte(`{`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("坏 JSON status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPut, candidatePath+"/decision",
		[]byte(`{"decision":"maybe"}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("非法结论 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/candidates/999999", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("不存在的候选 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 回收底价：负值必须 400 且不触碰持久化；不存在的候选必须 404；坏 JSON 必须 400。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPut, candidatePath+"/resale-floor",
		[]byte(`{"floor_cents":-1,"source":"转转询价"}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("负回收底价 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPut, "/api/v1/resale/candidates/999999/resale-floor",
		[]byte(`{"floor_cents":100,"source":"转转询价"}`)); rec.Code != http.StatusNotFound {
		t.Fatalf("不存在的候选录入底价 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPut, candidatePath+"/resale-floor",
		[]byte(`{`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("回收底价坏 JSON status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodGet, "/api/v1/resale/candidates/abc", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("非法候选主键 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodPost, "/api/v1/resale/candidates/999999/screen", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("筛选不存在的候选 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 非法结论被拒后不得改写已持久化的结论。
	// unchanged 保存非法结论请求之后读回的候选。
	var unchanged resaleCandidateResponse
	// rec 保存 resaleRequest 的返回结果。
	rec = resaleRequest(t, handler, session, http.MethodGet, candidatePath, nil)
	// err 是读回候选响应体的反序列化结果，用于确认响应可被前端契约解析。
	if err := json.Unmarshal(rec.Body.Bytes(), &unchanged); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("read unchanged candidate status=%d body=%s", rec.Code, rec.Body.String())
	}
	if unchanged.Decision != "pass" {
		t.Fatalf("非法结论请求不得改写持久化结论: %+v", unchanged)
	}
	if unchanged.ResaleFloorCents != 8800 || unchanged.ResaleFloorSource != "转转询价" {
		t.Fatalf("非法请求不得改写回收底价: %+v", unchanged)
	}

	// 清空回收底价：floor_cents 为 0 时来源说明一并归零，库里不允许「没有底价却有来源说明」。
	// cleared 保存清空底价后读回的候选。
	var cleared resaleCandidateResponse
	// rec 保存 resaleRequest 的返回结果。
	rec = resaleRequest(t, handler, session, http.MethodPut, candidatePath+"/resale-floor",
		[]byte(`{"floor_cents":0,"source":"仍带着来源说明"}`))
	// err 是读回候选响应体的反序列化结果，用于确认响应可被前端契约解析。
	if err := json.Unmarshal(rec.Body.Bytes(), &cleared); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("清空回收底价 status=%d body=%s", rec.Code, rec.Body.String())
	}
	if cleared.ResaleFloorCents != 0 || cleared.ResaleFloorSource != "" {
		t.Fatalf("清空底价时来源说明必须一并归零: %+v", cleared)
	}

	// 删除后不再存在：重复删除必须返回 404 而不是静默成功。
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodDelete, candidatePath, nil); rec.Code != http.StatusOK {
		t.Fatalf("delete candidate status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodDelete, candidatePath, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("重复删除 status=%d body=%s", rec.Code, rec.Body.String())
	}
	// rec 保存 resaleRequest 的返回结果。
	if rec := resaleRequest(t, handler, session, http.MethodGet, candidatePath, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("删除后读取 status=%d body=%s", rec.Code, rec.Body.String())
	}
}

// TestResaleCandidateEndpointsRequireAuth 确认选品池端点未登录时返回 401 且不泄露任何候选。
// 候选原文可能包含卖家聊天记录等人工粘贴内容，未认证请求一个字节都不许拿到。
func TestResaleCandidateEndpointsRequireAuth(t *testing.T) {
	// srv、_、cleanup 分别是测试 HTTP 服务、数据库与资源释放函数。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// handler 是完整路由树；本用例故意不携带会话。
	handler := srv.Router()
	// cases 是需要鉴权的选品池端点；method 与 path 一起构成待验证的请求。
	cases := []struct {
		// method 是该端点的 HTTP 方法。
		method string
		// path 是该端点的路径。
		path string
	}{
		{http.MethodGet, "/api/v1/resale/candidates"},
		{http.MethodPost, "/api/v1/resale/candidates"},
		{http.MethodGet, "/api/v1/resale/candidates/1"},
		{http.MethodPut, "/api/v1/resale/candidates/1/decision"},
		// 回收底价：未登录必须先 401，不得落到 404 泄露「候选是否存在」。
		{http.MethodPut, "/api/v1/resale/candidates/1/resale-floor"},
		{http.MethodDelete, "/api/v1/resale/candidates/1"},
		{http.MethodPost, "/api/v1/resale/candidates/1/screen"},
		// 批量筛选：未登录必须先 401，不得落到 404 泄露「候选是否存在」。
		{http.MethodPost, "/api/v1/resale/candidates/screen-batch"},
		// 候选 → 采购单：未登录必须先 401，不得落到 404 泄露「候选是否存在」。
		{http.MethodPost, "/api/v1/resale/candidates/1/purchases"},
		// 转卖辅助四个端点：未登录必须先 401，不得触发任何图片读取、采购单读取或模型调用。
		{http.MethodPost, "/api/v1/resale/purchases/1/inspections/prefill-vision"},
		{http.MethodPost, "/api/v1/resale/shipping-labels/ocr"},
		{http.MethodPost, "/api/v1/resale/market/samples/denoise"},
		{http.MethodPost, "/api/v1/resale/purchases/1/pricing-advice"},
	}
	// current 是当前待验证的端点。
	for _, current := range cases {
		// request 是本次未登录请求。
		request := httptest.NewRequest(current.method, current.path, nil)
		// recorder 捕获响应。
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s 未登录必须返回 401: status=%d body=%s", current.method, current.path, recorder.Code, recorder.Body.String())
		}
	}
}
