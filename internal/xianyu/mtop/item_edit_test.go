package mtop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"xianyu-go/internal/xianyu/protocol"
)

const (
	// itemEditTestCookies 是改价单测使用的最小签名凭证：unb 供节拍器取账号键，_m_h5_tk 供本地签名。
	itemEditTestCookies = "unb=123; _m_h5_tk=token_1;"
	// itemEditTestCookiesWithoutToken 是刻意缺少签名令牌的凭证，用于验证请求在本地被拦下且平台零请求。
	itemEditTestCookiesWithoutToken = "unb=123;"
	// itemEditTestItemID 是成功用例使用的商品标识；含空格与 & 以验证来源页与载荷的转义。
	itemEditTestItemID = "item 1&2"
	// itemEditTestSuccessRet 是平台成功返回码；hasMTopSuccess 只认这一形态。
	itemEditTestSuccessRet = "SUCCESS::调用成功"
	// itemEditTestPriceText 是替身快照里的当前售价原文，单位为分；平台以字符串形态返回它。
	itemEditTestPriceText = "19800"
	// itemEditTestTargetText 是成功用例写入的目标售价原文，单位为分。
	itemEditTestTargetText = "15000"
	// itemEditTestTargetCents 是成功用例写入的目标售价，单位为分；它严格低于快照售价，属于合法降价。
	itemEditTestTargetCents = int64(15000)
	// itemEditTestRaiseCents 是高于快照售价的目标，单位为分；本链路只做降价，它必须在写请求发出前被本地拒绝。
	itemEditTestRaiseCents = int64(19900)
	// itemEditTestSameCents 是等于快照售价的目标，单位为分；同价重提不改变挂牌经济性，同样必须在本地被拒绝。
	itemEditTestSameCents = int64(19800)
	// itemEditTestSecondTargetCents 是连续两次降价时第二次使用的目标，单位为分。
	// 替身只有一份共享快照，第二次改价时平台售价已是第一次的目标，因此第二次必须用更低的目标才能通过只降不涨闸门。
	itemEditTestSecondTargetCents = int64(14000)
	// itemEditTestExpectedReferer 是改价链路必须携带的来源页；商品标识按查询参数转义。
	itemEditTestExpectedReferer = "https://www.goofish.com/publish?itemId=item+1%262"
	// itemEditTestExpectedOrigin 是由编辑页来源推导出的 Origin；它必须与来源页同源。
	itemEditTestExpectedOrigin = "https://www.goofish.com"
	// itemEditTestWriteSuccessBody 是写入端点的成功信封；它不是商品快照，只用于判定平台是否拒绝。
	itemEditTestWriteSuccessBody = `{"ret":["SUCCESS::调用成功"],"data":{"success":true}}`
	// itemEditTestRetFailureBody 是平台 ret 非成功的信封；此类失败无法证明是否已执行，必须不带任何哨兵。
	itemEditTestRetFailureBody = `{"ret":["FAIL_BIZ_USER_NOT_AUTH::用户非当前宝贝所有者"],"data":{}}`
	// itemEditTestTokenEmptyBody 是令牌端点返回的令牌为空信封，用于验证零请求标记与令牌过期分类同时成立。
	itemEditTestTokenEmptyBody = `{"ret":["FAIL_SYS_TOKEN_EMPTY::令牌为空"],"data":{}}`
)

// itemEditTestState 保存本地替身服务持有的商品快照、行为开关与请求观察记录。
type itemEditTestState struct {
	// mu 保护本结构体的全部字段：替身服务的处理协程与测试协程会并发读写它们。
	mu sync.Mutex
	// snapshot 是替身当前持有的可编辑详情快照；写入成功后按载荷更新其中的售价。
	snapshot map[string]any
	// applyWritePrice 为 true 时写入成功后把快照售价改成载荷售价；为 false 时故意不回写，用于验证回读不符。
	applyWritePrice bool
	// detailBodyOverride 非空时读取端点原样返回它，用于构造平台 ret 非成功等响应形态。
	detailBodyOverride string
	// detailBodyOverrideAfterFirst 非空时只有第一次读取返回正常快照，其后（含回读）原样返回它；
	// 用于在不改动写成功事实的前提下单独构造「写成功但回读失败」。
	detailBodyOverrideAfterFirst string
	// priceBodyOverride 非空时写入端点原样返回它，用于构造平台 ret 非成功等响应形态。
	priceBodyOverride string
	// detailRequests 是读取端点收到的请求次数。
	detailRequests int
	// priceRequests 是写入端点收到的请求次数。
	priceRequests int
	// apiSequence 按到达顺序记录每次请求命中的 MTOP 接口名，用于核对「读 → 写 → 读」的请求次数与顺序。
	apiSequence []string
	// detailQueries 保存读取请求的网关查询参数，按到达顺序排列。
	detailQueries []url.Values
	// priceQueries 保存写入请求的网关查询参数，按到达顺序排列。
	priceQueries []url.Values
	// pricePayloads 保存写入请求 data 参数的解析结果，按到达顺序排列。
	pricePayloads []map[string]any
	// detailMethods、priceMethods 分别保存读取与写入请求的 HTTP 方法。
	detailMethods, priceMethods []string
	// detailReferers、priceReferers 分别保存读取与写入请求的来源页。
	detailReferers, priceReferers []string
	// detailOrigins、priceOrigins 分别保存读取与写入请求的 Origin 头。
	detailOrigins, priceOrigins []string
}

// itemEditTestObservation 是一次断言所需的替身观察事实副本；用例只在锁外读取它。
type itemEditTestObservation struct {
	// DetailRequests 是读取端点收到的请求次数。
	DetailRequests int
	// PriceRequests 是写入端点收到的请求次数。
	PriceRequests int
	// APISequence 是按到达顺序排列的 MTOP 接口名。
	APISequence []string
	// FirstDetailQuery 是第一次读取请求的网关查询参数。
	FirstDetailQuery url.Values
	// FirstPriceQuery 是第一次写入请求的网关查询参数。
	FirstPriceQuery url.Values
	// FirstPricePayload 是第一次写入请求 data 参数的解析结果。
	FirstPricePayload map[string]any
	// DetailMethod、PriceMethod 分别是第一次读取与写入请求的 HTTP 方法。
	DetailMethod, PriceMethod string
	// DetailReferer、PriceReferer 分别是第一次读取与写入请求的来源页。
	DetailReferer, PriceReferer string
	// DetailOrigin、PriceOrigin 分别是第一次读取与写入请求的 Origin 头。
	DetailOrigin, PriceOrigin string
}

// itemEditTestSnapshot 返回贴近 2026-12-26 实测形态的可编辑详情快照：实物类目、单规格、在售。
// 字段集合刻意覆盖写载荷必须回填的各类节点（价格、标题描述、运费、服务承诺、图片、类目、转卖信息），
// 以及必须被排除回填的两个编辑页跳转地址与必须每次重新生成的提交唯一标识。
func itemEditTestSnapshot() map[string]any {
	// snapshot 是替身持有的可编辑详情快照。
	snapshot := map[string]any{
		"itemId":              itemEditTestItemID,
		"itemStatus":          "0",
		"quantity":            "1",
		"simpleItem":          "true",
		"itemTypeStr":         "b",
		"canBargain":          "true",
		"supportBargainPrice": "true",
		"itemPriceDTO": map[string]any{
			"priceInCent":     itemEditTestPriceText,
			"origPriceInCent": "0",
			"defaultPrice":    itemEditTestPriceText,
		},
		"itemTextDTO": map[string]any{
			"titleDescSeparate": "false",
			"title":             "占位标题",
			"desc":              "占位描述",
		},
		"itemPostFeeDTO": map[string]any{
			"canFreeShipping": "true",
			"supportFreight":  "false",
			"onlyTakeSelf":    "false",
		},
		"userRightsProtocols": []any{map[string]any{"enable": "true"}},
		"imageInfoDOList":     []any{map[string]any{"url": "https://example.invalid/a.jpg"}},
		"itemCatDTO":          map[string]any{"catId": "50025401", "channelCatId": "50025401", "catName": "懒人沙发"},
		"itemResellDO":        map[string]any{"resell": "false"},
		"categoryBarDTO":      map[string]any{"bar": "1"},
		"mtopTransformData":   map[string]any{"trace": "trace-1"},
		"redirectUrl":         "https://example.invalid/redirect",
		"jumpUrl":             "https://example.invalid/jump",
		"uniqueCode":          "1700000000000000",
	}
	return snapshot
}

// newItemEditTestState 构造替身状态：实物类目、单规格、在售，且写入成功后回写售价。
func newItemEditTestState() *itemEditTestState {
	// state 是刚构造、尚未收到任何请求的替身状态。
	return &itemEditTestState{snapshot: itemEditTestSnapshot(), applyWritePrice: true}
}

// handle 充当读取与写入两个端点的替身处理函数；它只记录事实并按当前状态返回响应。
func (s *itemEditTestState) handle(t *testing.T) http.HandlerFunc {
	// handler 是处理函数本体；它按查询参数 api 区分读取与写入端点。
	handler := func(responseWriter http.ResponseWriter, request *http.Request) {
		// query 是本次请求的网关查询参数。
		query := request.URL.Query()
		// parseErr 表示表单正文能否解析；解析失败时后续载荷断言没有意义。
		if parseErr := request.ParseForm(); parseErr != nil {
			t.Errorf("解析改价表单失败: %v", parseErr)
			return
		}
		// api 是本次请求命中的 MTOP 接口名；写入端点必须与读取端点严格区分。
		api := query.Get("api")
		s.mu.Lock()
		defer s.mu.Unlock()
		s.apiSequence = append(s.apiSequence, api)
		if api == itemEditPriceAPIName {
			s.priceRequests++
			s.priceQueries = append(s.priceQueries, query)
			s.priceMethods = append(s.priceMethods, request.Method)
			s.priceReferers = append(s.priceReferers, request.Referer())
			s.priceOrigins = append(s.priceOrigins, request.Header.Get("Origin"))
			// payload 是写入请求 data 参数的解析结果。
			var payload map[string]any
			// decodeErr 是 data 参数解析失败原因。
			if decodeErr := json.Unmarshal([]byte(request.PostForm.Get("data")), &payload); decodeErr != nil {
				t.Errorf("解析写入载荷失败: %v", decodeErr)
				return
			}
			s.pricePayloads = append(s.pricePayloads, payload)
			if s.priceBodyOverride != "" {
				_, _ = io.WriteString(responseWriter, s.priceBodyOverride)
				return
			}
			if s.applyWritePrice {
				// written 是载荷里的价格节点；替身据此把快照售价改成平台落库后的值。
				written := mapFromAny(payload["itemPriceDTO"])
				// current 是替身快照里的价格节点。
				current := mapFromAny(s.snapshot["itemPriceDTO"])
				if written != nil && current != nil {
					current["priceInCent"] = written["priceInCent"]
				}
			}
			_, _ = io.WriteString(responseWriter, itemEditTestWriteSuccessBody)
			return
		}
		s.detailRequests++
		s.detailQueries = append(s.detailQueries, query)
		s.detailMethods = append(s.detailMethods, request.Method)
		s.detailReferers = append(s.detailReferers, request.Referer())
		s.detailOrigins = append(s.detailOrigins, request.Header.Get("Origin"))
		if s.detailBodyOverride != "" {
			_, _ = io.WriteString(responseWriter, s.detailBodyOverride)
			return
		}
		if s.detailBodyOverrideAfterFirst != "" && s.detailRequests > 1 {
			_, _ = io.WriteString(responseWriter, s.detailBodyOverrideAfterFirst)
			return
		}
		// body、marshalErr 分别是读取响应正文与序列化失败原因。
		body, marshalErr := json.Marshal(map[string]any{"ret": []string{itemEditTestSuccessRet}, "data": s.snapshot})
		if marshalErr != nil {
			t.Errorf("序列化读取响应失败: %v", marshalErr)
			return
		}
		_, _ = responseWriter.Write(body)
	}
	return handler
}

// observe 返回替身观察事实的副本，供用例在锁外断言。
func (s *itemEditTestState) observe() itemEditTestObservation {
	s.mu.Lock()
	defer s.mu.Unlock()
	// observation 是本轮观察事实的副本；各切片只在非空时取首元素。
	observation := itemEditTestObservation{
		DetailRequests: s.detailRequests,
		PriceRequests:  s.priceRequests,
		APISequence:    append([]string(nil), s.apiSequence...),
	}
	if len(s.detailQueries) > 0 {
		observation.FirstDetailQuery = s.detailQueries[0]
		observation.DetailMethod = s.detailMethods[0]
		observation.DetailReferer = s.detailReferers[0]
		observation.DetailOrigin = s.detailOrigins[0]
	}
	if len(s.priceQueries) > 0 {
		observation.FirstPriceQuery = s.priceQueries[0]
		observation.FirstPricePayload = s.pricePayloads[0]
		observation.PriceMethod = s.priceMethods[0]
		observation.PriceReferer = s.priceReferers[0]
		observation.PriceOrigin = s.priceOrigins[0]
	}
	return observation
}

// currentPriceCents 在锁内读取替身快照当前的平台售价，单位为分。
// 返回值依次为售价与解析成功标记；用例只能通过它读快照，不得绕过锁直接读字段。
func (s *itemEditTestState) currentPriceCents() (int64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return itemEditSnapshotPriceCents(s.snapshot)
}

// startItemEditTestServer 启动同时充当读取与写入端点的本地替身服务，用例结束后由 t.Cleanup 关闭。
func startItemEditTestServer(t *testing.T, state *itemEditTestState) *httptest.Server {
	// server 是只服务本机回环地址的替身服务，不会触达真实平台。
	server := httptest.NewServer(state.handle(t))
	t.Cleanup(server.Close)
	return server
}

// newItemEditTestClient 构造读取与写入端点都指向替身服务的客户端。
// 刻意不注入 HTTPClient：出站请求必须经过账号级节拍器，注入 HTTPClient 会绕开节流。
func newItemEditTestClient(server *httptest.Server) *ClientImpl {
	// client 是只访问本地替身服务的改价客户端；日志丢弃，失败诊断不会进入测试输出。
	return &ClientImpl{
		EditItemDetailURL: server.URL,
		EditItemPriceURL:  server.URL,
		Logger:            slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

// startItemEditTestTokenServer 启动只返回令牌为空信封的本地替身服务，供令牌缺失用例验证刷新失败路径。
func startItemEditTestTokenServer(t *testing.T, requests *atomic.Int32) *httptest.Server {
	// server 是令牌端点替身；它统计请求次数并原样返回令牌为空的失败信封。
	server := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = io.WriteString(responseWriter, itemEditTestTokenEmptyBody)
	}))
	t.Cleanup(server.Close)
	return server
}

// itemEditTestAssertQueryContract 断言改价链路的网关参数、请求方法与来源页符合已实测契约。
func itemEditTestAssertQueryContract(t *testing.T, query url.Values, api, spm, logID, method, referer, origin string) {
	t.Helper()
	// expected 逐项列出该端点必须携带的网关参数及其取值。
	expected := map[string]string{
		"jsv":         "2.7.2",
		"appKey":      protocol.SignAppKey,
		"v":           itemEditVersion,
		"type":        "originaljson",
		"accountSite": "xianyu",
		"dataType":    "json",
		"timeout":     "20000",
		"api":         api,
		"spm_cnt":     spm,
		"spm_pre":     spm,
		"log_id":      logID,
	}
	// name、want 分别是参数名与期望取值。
	for name, want := range expected {
		// got 是替身实际收到的参数取值。
		if got := query.Get(name); got != want {
			t.Errorf("参数 %s 应为 %q，实际=%q", name, want, got)
		}
	}
	// 签名与时间戳只允许存在，不允许在任何断言输出里回显它们的取值。
	if query.Get("sign") == "" || query.Get("t") == "" {
		t.Error("签名与时间戳参数必须存在")
	}
	if query.Get("sessionOption") != "AutoLoginOnly" {
		t.Errorf("sessionOption 应为 AutoLoginOnly，实际=%q", query.Get("sessionOption"))
	}
	if method != http.MethodPost {
		t.Errorf("改价链路必须是 POST，实际=%q", method)
	}
	if referer != itemEditTestExpectedReferer {
		t.Errorf("来源页应为编辑页 %q，实际=%q", itemEditTestExpectedReferer, referer)
	}
	if origin != itemEditTestExpectedOrigin {
		t.Errorf("Origin 应由编辑页来源推导为 %q，实际=%q", itemEditTestExpectedOrigin, origin)
	}
}

// TestItemEditDetailParsesSnapshot 验证读取端点把 editDetail 快照解析成最小安全视图，并核对请求契约。
func TestItemEditDetailParsesSnapshot(t *testing.T) {
	// state 是替身状态。
	state := newItemEditTestState()
	// server 是替身服务。
	server := startItemEditTestServer(t, state)
	// client 是改价客户端。
	client := newItemEditTestClient(server)
	// detail、detailErr 分别是解析出的详情与失败原因。
	detail, detailErr := client.EditItemDetail(context.Background(), itemEditTestCookies, itemEditTestItemID)
	if detailErr != nil {
		t.Fatalf("读取可编辑详情不应报错: %v", detailErr)
	}
	if detail.ItemID != itemEditTestItemID {
		t.Errorf("ItemID 应为 %q，实际=%q", itemEditTestItemID, detail.ItemID)
	}
	if detail.ItemStatus != itemEditOnSaleStatus {
		t.Errorf("ItemStatus 应为在售 %q，实际=%q", itemEditOnSaleStatus, detail.ItemStatus)
	}
	if detail.PriceCents != 19800 {
		t.Errorf("PriceCents 应为 19800（单位：分），实际=%d", detail.PriceCents)
	}
	if detail.Quantity != 1 {
		t.Errorf("Quantity 应为 1，实际=%d", detail.Quantity)
	}
	if detail.HasSKU {
		t.Error("单规格快照的 HasSKU 必须为 false")
	}
	if detail.IsVirtual {
		t.Error("实物类目快照的 IsVirtual 必须为 false")
	}
	// price 是快照里的价格节点；快照必须原样保留供写载荷全量回填。
	if price := mapFromAny(detail.Snapshot["itemPriceDTO"]); price == nil {
		t.Fatal("Snapshot 必须保留 itemPriceDTO 供写载荷回填")
	}
	// summary 是安全摘要；它不得包含快照里的标题与描述正文。
	summary := detail.String()
	if strings.Contains(summary, "占位标题") || strings.Contains(summary, "占位描述") {
		t.Errorf("安全摘要泄露了快照正文: %s", summary)
	}
	// observation 是替身观察到的请求事实。
	observation := state.observe()
	if observation.DetailRequests != 1 || observation.PriceRequests != 0 {
		t.Fatalf("只读详情必须恰好一次读取请求且零写请求: 读=%d 写=%d", observation.DetailRequests, observation.PriceRequests)
	}
	itemEditTestAssertQueryContract(t, observation.FirstDetailQuery, itemEditDetailAPIName, itemEditDetailSPM,
		itemEditDetailLogID, observation.DetailMethod, observation.DetailReferer, observation.DetailOrigin)
}

// TestItemEditDetailParsesStringPrice 验证平台以字符串返回售价时仍解析成整数分，且快照保留原类型。
func TestItemEditDetailParsesStringPrice(t *testing.T) {
	// state 是替身状态；用最小成功信封覆盖读取响应，售价保持平台实测的字符串形态。
	state := newItemEditTestState()
	state.detailBodyOverride = `{"ret":["SUCCESS::调用成功"],"data":{"itemId":"item 1&2","itemStatus":"0",` +
		`"quantity":"3","itemTypeStr":"b","itemPriceDTO":{"priceInCent":"19800","origPriceInCent":"0"},` +
		`"itemCatDTO":{"catId":"50025401","catName":"懒人沙发"},"itemResellDO":{"resell":"false"}}}`
	// server 是替身服务。
	server := startItemEditTestServer(t, state)
	// client 是改价客户端。
	client := newItemEditTestClient(server)
	// detail、detailErr 分别是解析出的详情与失败原因。
	detail, detailErr := client.EditItemDetail(context.Background(), itemEditTestCookies, itemEditTestItemID)
	if detailErr != nil {
		t.Fatalf("读取可编辑详情不应报错: %v", detailErr)
	}
	if detail.PriceCents != 19800 {
		t.Errorf("字符串售价应解析为 19800（单位：分），实际=%d", detail.PriceCents)
	}
	if detail.Quantity != 3 {
		t.Errorf("字符串库存应解析为 3，实际=%d", detail.Quantity)
	}
	// price 是快照里的价格节点；快照原文必须保持字符串形态，写载荷据此保留原类型。
	price := mapFromAny(detail.Snapshot["itemPriceDTO"])
	// original、isText 分别是快照售价原文与「它确实是字符串」的标记。
	if original, isText := price["priceInCent"].(string); !isText || original != itemEditTestPriceText {
		t.Errorf("快照售价应保持字符串 %q，实际=%v（类型 %T）", itemEditTestPriceText, price["priceInCent"], price["priceInCent"])
	}
}

// TestItemEditIsVirtualCategoryRejectsUnconfirmedSnapshots 验证虚拟类目保守判定与具体拒绝原因：
// 只有同时满足类目节点完整、类目名不命中关键词、itemTypeStr 为实测取值时才认定实物；
// 每条不成立都必须给出对应的原因，而不是笼统的「无法确认为实物类目」。
// 快照缺少 itemResellDO 必须放行：普通自发实物商品实测不含该节点，误拒会拦死本仓库发布链路产出的全部实物草稿。
func TestItemEditIsVirtualCategoryRejectsUnconfirmedSnapshots(t *testing.T) {
	// cases 逐一给出快照改写方式与期望原因；改写为 nil 表示直接使用实测形态快照。
	cases := []struct {
		// name 是用例名称，用于失败信息。
		name string
		// mutate 改写快照；为 nil 时保持实测形态不变。
		mutate func(snapshot map[string]any)
		// wantReason 是期望的拒绝原因；空串表示应认定实物。
		wantReason itemEditVirtualCategoryReason
	}{
		{name: "实测实物形态放行", mutate: nil, wantReason: ""},
		{name: "缺少类目节点", mutate: func(snapshot map[string]any) { delete(snapshot, "itemCatDTO") }, wantReason: itemEditVirtualReasonNoCategory},
		{name: "类目名为空", mutate: func(snapshot map[string]any) {
			snapshot["itemCatDTO"] = map[string]any{"catId": "50025401", "catName": "  "}
		}, wantReason: itemEditVirtualReasonEmptyCategory},
		{name: "类目名命中关键词", mutate: func(snapshot map[string]any) {
			snapshot["itemCatDTO"] = map[string]any{"catId": "50025401", "catName": "游戏点卡"}
		}, wantReason: itemEditVirtualReasonKeyword},
		{name: "商品类型不是实测取值", mutate: func(snapshot map[string]any) { snapshot["itemTypeStr"] = "c" }, wantReason: itemEditVirtualReasonItemType},
		{name: "缺少转卖信息节点仍放行", mutate: func(snapshot map[string]any) { delete(snapshot, "itemResellDO") }, wantReason: ""},
	}
	// testCase 是当前遍历到的判定用例。
	for _, testCase := range cases {
		// snapshot 是本用例的快照副本。
		snapshot := itemEditTestSnapshot()
		if testCase.mutate != nil {
			testCase.mutate(snapshot)
		}
		// got 是保守判定的实际拒绝原因。
		if got := itemEditIsVirtualCategory(snapshot); got != testCase.wantReason {
			t.Errorf("%s：拒绝原因应=%q，实际=%q", testCase.name, testCase.wantReason, got)
		}
	}
}

// TestItemEditDetailExposesVirtualReason 验证读取结果同时给出是否虚拟与具体原因：
// 调用方需要靠原因区分「平台规则拒绝」与「快照类目事实缺失」，否则无法给出有用的人工处理建议。
func TestItemEditDetailExposesVirtualReason(t *testing.T) {
	// state 是替身状态；把类目改成命中虚拟关键词的形态，构造平台规则层面的拒绝。
	state := newItemEditTestState()
	state.snapshot["itemCatDTO"] = map[string]any{"catId": "50025401", "catName": "游戏点卡"}
	// server 是替身服务。
	server := startItemEditTestServer(t, state)
	// client 是改价客户端。
	client := newItemEditTestClient(server)
	// detail、err 分别是详情快照与失败原因。
	detail, err := client.EditItemDetail(context.Background(), itemEditTestCookies, itemEditTestItemID)
	if err != nil || detail == nil {
		t.Fatalf("读取详情必须成功: detail=%+v err=%v", detail, err)
	}
	if !detail.IsVirtual {
		t.Fatal("类目名命中虚拟关键词必须按无法确认实物处理")
	}
	if detail.VirtualReason != string(itemEditVirtualReasonKeyword) {
		t.Errorf("VirtualReason 应为 %q，实际=%q", itemEditVirtualReasonKeyword, detail.VirtualReason)
	}
}

// TestItemEditDetailTreatsSelfPublishedPhysicalAsPhysical 验证普通自发实物商品（快照缺少 itemResellDO）
// 在读取阶段被认定为实物：2026-12-27 使用者实测商品 1110490990576 的 editDetail 快照不含该节点，
// 而本仓库发布链路本身就不提交它，误拒会拦死全部自发实物草稿。
func TestItemEditDetailTreatsSelfPublishedPhysicalAsPhysical(t *testing.T) {
	// state 是替身状态；删掉转卖信息节点，构造普通自发实物的快照形态。
	state := newItemEditTestState()
	delete(state.snapshot, "itemResellDO")
	// server 是替身服务。
	server := startItemEditTestServer(t, state)
	// client 是改价客户端。
	client := newItemEditTestClient(server)
	// detail、err 分别是详情快照与失败原因。
	detail, err := client.EditItemDetail(context.Background(), itemEditTestCookies, itemEditTestItemID)
	if err != nil || detail == nil {
		t.Fatalf("读取详情必须成功: detail=%+v err=%v", detail, err)
	}
	if detail.IsVirtual {
		t.Fatalf("缺少转卖信息节点的实物商品必须认定实物，实际原因=%q", detail.VirtualReason)
	}
	if detail.VirtualReason != "" {
		t.Errorf("认定实物时 VirtualReason 必须为空，实际=%q", detail.VirtualReason)
	}
}

// TestItemEditPriceSucceedsWithoutResellNode 验证缺少 itemResellDO 的普通自发实物商品可以完成改价，
// 且写载荷不会凭空伪造该节点：全量覆盖语义下凭空补字段会改变平台侧商品形态。
func TestItemEditPriceSucceedsWithoutResellNode(t *testing.T) {
	// state 是替身状态；删掉转卖信息节点，构造普通自发实物的快照形态。
	state := newItemEditTestState()
	delete(state.snapshot, "itemResellDO")
	// server 是替身服务。
	server := startItemEditTestServer(t, state)
	// client 是改价客户端。
	client := newItemEditTestClient(server)
	// result、err 分别是改价结果与失败原因。
	result, err := client.EditItemPrice(context.Background(), itemEditTestCookies, itemEditTestItemID, itemEditTestTargetCents)
	if err != nil || result == nil {
		t.Fatalf("缺少转卖信息节点的实物改价必须成功: result=%+v err=%v", result, err)
	}
	if result.AppliedPriceCents != itemEditTestTargetCents {
		t.Errorf("生效价应为回读确认的 %d（单位：分），实际=%d", itemEditTestTargetCents, result.AppliedPriceCents)
	}
	// observation 是替身观察到的请求事实。
	observation := state.observe()
	if observation.PriceRequests != 1 {
		t.Fatalf("成功改价必须恰好一次写请求，实际=%d", observation.PriceRequests)
	}
	// payload 是替身收到的写载荷。
	payload := observation.FirstPricePayload
	if payload == nil {
		t.Fatal("必须捕获到写载荷")
	}
	// present 表示写载荷是否凭空补出了转卖信息节点；补出即违反「快照有什么就写什么」的全量回填约定。
	if _, present := payload["itemResellDO"]; present {
		t.Error("快照缺少 itemResellDO 时写载荷不得凭空伪造该节点")
	}
}

// TestItemEditPriceVirtualRejectionCarriesReason 验证改价被虚拟类目拒绝时错误文本带上具体原因：
// 使用者只看错误就能判断该去平台手工改价还是该补实测证据。
func TestItemEditPriceVirtualRejectionCarriesReason(t *testing.T) {
	// state 是替身状态；把类目改成命中关键词的虚拟类目。
	state := newItemEditTestState()
	state.snapshot["itemCatDTO"] = map[string]any{"catId": "50025401", "catName": "游戏点卡"}
	// server 是替身服务。
	server := startItemEditTestServer(t, state)
	// client 是改价客户端。
	client := newItemEditTestClient(server)
	// _, err 是改价失败原因。
	_, err := client.EditItemPrice(context.Background(), itemEditTestCookies, itemEditTestItemID, itemEditTestTargetCents)
	if !errors.Is(err, ErrItemEditVirtualCategory) {
		t.Fatalf("必须命中虚拟类目哨兵: %v", err)
	}
	if !strings.Contains(err.Error(), string(itemEditVirtualReasonKeyword)) {
		t.Errorf("错误文本应带上具体拒绝原因 %q: %v", itemEditVirtualReasonKeyword, err)
	}
}

// TestItemEditPriceRejectsVirtualCategory 验证虚拟类目在本地被拒绝：零写请求，错误同时带类目哨兵与零请求标记。
func TestItemEditPriceRejectsVirtualCategory(t *testing.T) {
	// state 是替身状态；把类目改成命中关键词的虚拟类目。
	state := newItemEditTestState()
	state.snapshot["itemCatDTO"] = map[string]any{"catId": "50025401", "catName": "游戏点卡"}
	// server 是替身服务。
	server := startItemEditTestServer(t, state)
	// client 是改价客户端。
	client := newItemEditTestClient(server)
	// result、err 分别是改价结果与失败原因。
	result, err := client.EditItemPrice(context.Background(), itemEditTestCookies, itemEditTestItemID, itemEditTestTargetCents)
	if result != nil || err == nil {
		t.Fatalf("虚拟类目必须被拒绝: result=%+v err=%v", result, err)
	}
	if !errors.Is(err, ErrItemEditVirtualCategory) {
		t.Errorf("必须命中虚拟类目哨兵: %v", err)
	}
	if !errors.Is(err, ErrItemEditNotSent) {
		t.Errorf("本地零请求拒绝必须同时带零请求标记: %v", err)
	}
	// observation 是替身观察到的请求事实。
	observation := state.observe()
	if observation.PriceRequests != 0 {
		t.Errorf("虚拟类目拒绝必须零写请求，实际=%d", observation.PriceRequests)
	}
	if observation.DetailRequests != 1 {
		t.Errorf("闸门判定前必须恰好一次读取请求，实际=%d", observation.DetailRequests)
	}
}

// TestItemEditPriceRejectsMultiSKU 验证多规格商品在本地被拒绝：零写请求，避免逐行改写损坏挂牌。
func TestItemEditPriceRejectsMultiSKU(t *testing.T) {
	// state 是替身状态；把规格列表改成非空，模拟多规格商品。
	state := newItemEditTestState()
	state.snapshot["itemSkuList"] = []any{map[string]any{"skuId": "1", "priceInCent": "19800"}}
	// server 是替身服务。
	server := startItemEditTestServer(t, state)
	// client 是改价客户端。
	client := newItemEditTestClient(server)
	// result、err 分别是改价结果与失败原因。
	result, err := client.EditItemPrice(context.Background(), itemEditTestCookies, itemEditTestItemID, itemEditTestTargetCents)
	if result != nil || err == nil {
		t.Fatalf("多规格商品必须被拒绝: result=%+v err=%v", result, err)
	}
	if !errors.Is(err, ErrItemEditMultiSKU) {
		t.Errorf("必须命中多规格哨兵: %v", err)
	}
	if !errors.Is(err, ErrItemEditNotSent) {
		t.Errorf("本地零请求拒绝必须同时带零请求标记: %v", err)
	}
	// observation 是替身观察到的请求事实。
	observation := state.observe()
	if observation.PriceRequests != 0 {
		t.Errorf("多规格拒绝必须零写请求，实际=%d", observation.PriceRequests)
	}
	if observation.DetailRequests != 1 {
		t.Errorf("闸门判定前必须恰好一次读取请求，实际=%d", observation.DetailRequests)
	}
}

// TestItemEditPriceRejectsNotOnSale 验证非在售商品在本地被拒绝：零写请求，避免把已下架商品重新上架。
func TestItemEditPriceRejectsNotOnSale(t *testing.T) {
	// state 是替身状态；把状态改成已下架。
	state := newItemEditTestState()
	state.snapshot["itemStatus"] = "1"
	// server 是替身服务。
	server := startItemEditTestServer(t, state)
	// client 是改价客户端。
	client := newItemEditTestClient(server)
	// result、err 分别是改价结果与失败原因。
	result, err := client.EditItemPrice(context.Background(), itemEditTestCookies, itemEditTestItemID, itemEditTestTargetCents)
	if result != nil || err == nil {
		t.Fatalf("非在售商品必须被拒绝: result=%+v err=%v", result, err)
	}
	if !errors.Is(err, ErrItemEditNotOnSale) {
		t.Errorf("必须命中非在售哨兵: %v", err)
	}
	if !errors.Is(err, ErrItemEditNotSent) {
		t.Errorf("本地零请求拒绝必须同时带零请求标记: %v", err)
	}
	// observation 是替身观察到的请求事实。
	observation := state.observe()
	if observation.PriceRequests != 0 {
		t.Errorf("非在售拒绝必须零写请求，实际=%d", observation.PriceRequests)
	}
	if observation.DetailRequests != 1 {
		t.Errorf("闸门判定前必须恰好一次读取请求，实际=%d", observation.DetailRequests)
	}
}

// TestItemEditPriceRejectsPriceRaiseWithoutWrite 验证「只降不涨」闸门在写请求发出之前生效：
// 本地价格已漂移、目标价高于平台快照售价时必须零写请求，绝不能先把价格改高再由调用方发现。
func TestItemEditPriceRejectsPriceRaiseWithoutWrite(t *testing.T) {
	// state 是替身状态。
	state := newItemEditTestState()
	// server 是替身服务。
	server := startItemEditTestServer(t, state)
	// client 是改价客户端。
	client := newItemEditTestClient(server)
	// result、err 分别是改价结果与失败原因。
	result, err := client.EditItemPrice(context.Background(), itemEditTestCookies, itemEditTestItemID, itemEditTestRaiseCents)
	if result != nil || err == nil {
		t.Fatalf("涨价目标必须被拒绝: result=%+v err=%v", result, err)
	}
	if !errors.Is(err, ErrItemEditNotDecrease) {
		t.Errorf("必须命中只降不涨哨兵: %v", err)
	}
	if !errors.Is(err, ErrItemEditNotSent) {
		t.Errorf("本地零请求拒绝必须同时带零请求标记: %v", err)
	}
	// observation 是替身观察到的请求事实。
	observation := state.observe()
	if observation.PriceRequests != 0 {
		t.Errorf("涨价拒绝必须零写请求（涨价绝不能真实发生），实际=%d", observation.PriceRequests)
	}
	if observation.DetailRequests != 1 {
		t.Errorf("闸门判定前必须恰好一次读取请求，实际=%d", observation.DetailRequests)
	}
	// afterPrice 是替身快照里的当前售价；断言它仍为原值，证明平台挂牌未被改动。
	afterPrice, priceOK := state.currentPriceCents()
	if !priceOK || afterPrice != itemEditTestSameCents {
		t.Errorf("涨价拒绝后平台售价必须保持 %d（单位：分），实际=%d ok=%t", itemEditTestSameCents, afterPrice, priceOK)
	}
}

// TestItemEditPriceRejectsSamePriceWithoutWrite 验证同价重提也在写请求发出之前被拒绝：
// 它不改变挂牌经济性，却会白用一次平台写额度并多一次全量覆盖风险。
func TestItemEditPriceRejectsSamePriceWithoutWrite(t *testing.T) {
	// state 是替身状态。
	state := newItemEditTestState()
	// server 是替身服务。
	server := startItemEditTestServer(t, state)
	// client 是改价客户端。
	client := newItemEditTestClient(server)
	// result、err 分别是改价结果与失败原因。
	result, err := client.EditItemPrice(context.Background(), itemEditTestCookies, itemEditTestItemID, itemEditTestSameCents)
	if result != nil || err == nil {
		t.Fatalf("同价目标必须被拒绝: result=%+v err=%v", result, err)
	}
	if !errors.Is(err, ErrItemEditNotDecrease) {
		t.Errorf("必须命中只降不涨哨兵: %v", err)
	}
	if !errors.Is(err, ErrItemEditNotSent) {
		t.Errorf("本地零请求拒绝必须同时带零请求标记: %v", err)
	}
	// observation 是替身观察到的请求事实。
	observation := state.observe()
	if observation.PriceRequests != 0 {
		t.Errorf("同价拒绝必须零写请求，实际=%d", observation.PriceRequests)
	}
}

// TestItemEditPriceReportsBeforePrice 验证成功结果同时给出写前平台快照售价：
// 调用方手里的本地价格可能已漂移，缺少这个值就无法核对「本次确实是降价」。
func TestItemEditPriceReportsBeforePrice(t *testing.T) {
	// state 是替身状态。
	state := newItemEditTestState()
	// server 是替身服务。
	server := startItemEditTestServer(t, state)
	// client 是改价客户端。
	client := newItemEditTestClient(server)
	// result、err 分别是改价结果与失败原因。
	result, err := client.EditItemPrice(context.Background(), itemEditTestCookies, itemEditTestItemID, itemEditTestTargetCents)
	if err != nil || result == nil {
		t.Fatalf("在售单规格降价必须成功: result=%+v err=%v", result, err)
	}
	if result.BeforePriceCents != itemEditTestSameCents {
		t.Errorf("BeforePriceCents 应为写前平台快照售价 %d（单位：分），实际=%d", itemEditTestSameCents, result.BeforePriceCents)
	}
	if result.AppliedPriceCents != itemEditTestTargetCents {
		t.Errorf("AppliedPriceCents 应为回读确认的 %d（单位：分），实际=%d", itemEditTestTargetCents, result.AppliedPriceCents)
	}
	if result.AppliedPriceCents >= result.BeforePriceCents {
		t.Errorf("成功结果必须是降价：写前=%d 生效=%d", result.BeforePriceCents, result.AppliedPriceCents)
	}
}

// TestItemEditPriceReportsBeforePriceWhenReadBackFails 验证回读失败时仍给出写前平台快照售价：
// 回读失败不得推翻写结果，但调用方仍需要写前价格才能人工核对方向。
func TestItemEditPriceReportsBeforePriceWhenReadBackFails(t *testing.T) {
	// state 是替身状态；读取端点先正常返回一次，第二次（回读）改成平台 ret 非成功。
	state := newItemEditTestState()
	state.detailBodyOverrideAfterFirst = itemEditTestRetFailureBody
	// server 是替身服务。
	server := startItemEditTestServer(t, state)
	// client 是改价客户端。
	client := newItemEditTestClient(server)
	// result、err 分别是改价结果与失败原因。
	result, err := client.EditItemPrice(context.Background(), itemEditTestCookies, itemEditTestItemID, itemEditTestTargetCents)
	if err != nil || result == nil {
		t.Fatalf("写成功后回读失败不得推翻写结果: result=%+v err=%v", result, err)
	}
	if result.BeforePriceCents != itemEditTestSameCents {
		t.Errorf("回读失败时 BeforePriceCents 仍应为写前平台快照售价 %d（单位：分），实际=%d", itemEditTestSameCents, result.BeforePriceCents)
	}
	if result.AppliedPriceCents != itemEditTestTargetCents {
		t.Errorf("回读失败时 AppliedPriceCents 应填入本次写入的目标 %d（单位：分），实际=%d", itemEditTestTargetCents, result.AppliedPriceCents)
	}
}

// TestItemEditPricePayloadBackfillsSnapshotExceptExcluded 验证写载荷是全量回填：
// 排除清单外的每个快照字段都必须进入载荷，redirectUrl 与 jumpUrl 不得进入，uniqueCode 必须重新生成。
func TestItemEditPricePayloadBackfillsSnapshotExceptExcluded(t *testing.T) {
	// state 是替身状态。
	state := newItemEditTestState()
	// server 是替身服务。
	server := startItemEditTestServer(t, state)
	// client 是改价客户端。
	client := newItemEditTestClient(server)
	// result、err 分别是改价结果与失败原因。
	result, err := client.EditItemPrice(context.Background(), itemEditTestCookies, itemEditTestItemID, itemEditTestTargetCents)
	if err != nil || result == nil {
		t.Fatalf("在售单规格改价必须成功: result=%+v err=%v", result, err)
	}
	// observation 是替身观察到的请求事实。
	observation := state.observe()
	// payload 是替身收到的写载荷。
	payload := observation.FirstPricePayload
	if payload == nil {
		t.Fatal("必须捕获到写载荷")
	}
	// expected 是实测形态快照的字段名全集。
	expected := itemEditTestSnapshot()
	// name 是快照中的字段名。
	for name := range expected {
		// reason 是该字段被排除回填的原因；非空表示本字段不得原样进入写载荷。
		if reason := itemEditExcludedBackfillKeys[name]; reason != "" {
			if name == "uniqueCode" {
				// regenerated 是载荷里重新生成的提交唯一标识；它不得沿用快照原值。
				regenerated := mtopString(payload["uniqueCode"])
				if regenerated == "" || regenerated == mtopString(expected["uniqueCode"]) {
					t.Errorf("uniqueCode 必须按提交时刻重新生成（%s），实际=%q", reason, regenerated)
				}
				continue
			}
			// present 表示该被排除字段是否仍出现在载荷中；出现即说明排除清单失效。
			if _, present := payload[name]; present {
				t.Errorf("字段 %s 应被排除回填（%s），但出现在载荷中", name, reason)
			}
			continue
		}
		// present 表示该字段是否已进入载荷；缺失即说明回填遗漏，全量覆盖下会被平台清空。
		if _, present := payload[name]; !present {
			t.Errorf("字段 %s 未回填；全量覆盖下可能被平台清空", name)
		}
	}
	// fixed 逐项列出写入端点必须固定携带的字段及其取值。
	fixed := map[string]string{
		"itemId":       itemEditTestItemID,
		"sourceId":     itemEditTestItemID,
		"bizcode":      itemEditBizCode,
		"publishScene": itemEditBizCode,
		"itemTypeStr":  itemEditPhysicalItemTypeStr,
	}
	// name、want 分别是固定字段名与期望取值。
	for name, want := range fixed {
		// got 是载荷里该字段的实际取值。
		if got := mtopString(payload[name]); got != want {
			t.Errorf("固定字段 %s 应为 %q，实际=%q", name, want, got)
		}
	}
	itemEditTestAssertQueryContract(t, observation.FirstPriceQuery, itemEditPriceAPIName, itemEditPriceSPM,
		itemEditPriceLogID, observation.PriceMethod, observation.PriceReferer, observation.PriceOrigin)
}

// TestItemEditPricePayloadNormalizesBooleans 验证快照以字符串返回的布尔字段在写前被归一为真 bool。
func TestItemEditPricePayloadNormalizesBooleans(t *testing.T) {
	// state 是替身状态。
	state := newItemEditTestState()
	// server 是替身服务。
	server := startItemEditTestServer(t, state)
	// client 是改价客户端。
	client := newItemEditTestClient(server)
	// result、err 分别是改价结果与失败原因。
	result, err := client.EditItemPrice(context.Background(), itemEditTestCookies, itemEditTestItemID, itemEditTestTargetCents)
	if err != nil || result == nil {
		t.Fatalf("在售单规格改价必须成功: result=%+v err=%v", result, err)
	}
	// payload 是替身收到的写载荷。
	payload := state.observe().FirstPricePayload
	// text 是载荷里的标题描述节点；titleDescSeparate 必须是真 bool，否则全量覆盖可能让描述顶替标题。
	text := mapFromAny(payload["itemTextDTO"])
	// separate、separateIsBool 分别是分离开关的归一结果与「它确实是 bool」的标记。
	if separate, separateIsBool := text["titleDescSeparate"].(bool); !separateIsBool || separate {
		t.Errorf("titleDescSeparate 应归一为 bool false，实际=%v（类型 %T）", text["titleDescSeparate"], text["titleDescSeparate"])
	}
	// fee 是载荷里的运费节点。
	fee := mapFromAny(payload["itemPostFeeDTO"])
	// free、freeIsBool 分别是包邮开关的归一结果与「它确实是 bool」的标记。
	if free, freeIsBool := fee["canFreeShipping"].(bool); !freeIsBool || !free {
		t.Errorf("canFreeShipping 应归一为 bool true，实际=%v（类型 %T）", fee["canFreeShipping"], fee["canFreeShipping"])
	}
	// freight、freightIsBool 分别是运费支持开关的归一结果与「它确实是 bool」的标记。
	if freight, freightIsBool := fee["supportFreight"].(bool); !freightIsBool || freight {
		t.Errorf("supportFreight 应归一为 bool false，实际=%v（类型 %T）", fee["supportFreight"], fee["supportFreight"])
	}
	// takeSelf、takeSelfIsBool 分别是自提开关的归一结果与「它确实是 bool」的标记。
	if takeSelf, takeSelfIsBool := fee["onlyTakeSelf"].(bool); !takeSelfIsBool || takeSelf {
		t.Errorf("onlyTakeSelf 应归一为 bool false，实际=%v（类型 %T）", fee["onlyTakeSelf"], fee["onlyTakeSelf"])
	}
	// protocols 是载荷里的服务承诺列表。
	protocols, isList := payload["userRightsProtocols"].([]any)
	if !isList || len(protocols) != 1 {
		t.Fatalf("服务承诺列表应保留 1 项，实际=%v", payload["userRightsProtocols"])
	}
	// firstProtocol 是第一项承诺的字段集合。
	firstProtocol := mapFromAny(protocols[0])
	// enabled、enabledIsBool 分别是启用标志的归一结果与「它确实是 bool」的标记。
	if enabled, enabledIsBool := firstProtocol["enable"].(bool); !enabledIsBool || !enabled {
		t.Errorf("enable 应归一为 bool true，实际=%v（类型 %T）", firstProtocol["enable"], firstProtocol["enable"])
	}
}

// TestItemEditBuildPayloadKeepsSnapshotIntact 验证载荷构造只改写深拷贝副本：
// 写入价保留快照原类型（string），且快照原文的售价与字符串布尔都不被污染。
func TestItemEditBuildPayloadKeepsSnapshotIntact(t *testing.T) {
	// snapshot 是贴近实测形态的快照原文。
	snapshot := itemEditTestSnapshot()
	// payload、buildErr 分别是构造出的写载荷与失败原因。
	payload, buildErr := itemEditBuildPayload(snapshot, itemEditTestItemID, itemEditTestTargetCents)
	if buildErr != nil {
		t.Fatalf("构造载荷失败: %v", buildErr)
	}
	// price 是载荷里的价格节点；写入值必须保留快照原类型（string）。
	price := mapFromAny(payload["itemPriceDTO"])
	// written、writtenIsText 分别是写入的售价原文与「它确实是字符串」的标记。
	if written, writtenIsText := price["priceInCent"].(string); !writtenIsText || written != itemEditTestTargetText {
		t.Errorf("priceInCent 应写为字符串 %q，实际=%v（类型 %T）", itemEditTestTargetText, price["priceInCent"], price["priceInCent"])
	}
	// snapshotPrice 是快照原文价格节点；深拷贝必须保证它不被改写。
	snapshotPrice := mapFromAny(snapshot["itemPriceDTO"])
	if snapshotPrice["priceInCent"] != itemEditTestPriceText {
		t.Errorf("快照原文被污染：priceInCent 应仍为 %q，实际=%v", itemEditTestPriceText, snapshotPrice["priceInCent"])
	}
	// snapshotText 是快照原文标题描述节点；布尔归一也不得回写快照。
	snapshotText := mapFromAny(snapshot["itemTextDTO"])
	if snapshotText["titleDescSeparate"] != "false" {
		t.Errorf("快照原文被污染：titleDescSeparate 应仍为字符串 \"false\"，实际=%v", snapshotText["titleDescSeparate"])
	}
	// snapshotFee 是快照原文运费节点；布尔归一同样不得回写快照。
	snapshotFee := mapFromAny(snapshot["itemPostFeeDTO"])
	if snapshotFee["canFreeShipping"] != "true" {
		t.Errorf("快照原文被污染：canFreeShipping 应仍为字符串 \"true\"，实际=%v", snapshotFee["canFreeShipping"])
	}
}

// TestItemEditPriceRejectsInvalidPriceWithoutRequest 验证参数无效时在本地被拒绝：
// 零平台请求，错误带零请求标记，调用方可以安全地再次尝试。
func TestItemEditPriceRejectsInvalidPriceWithoutRequest(t *testing.T) {
	// state 是替身状态。
	state := newItemEditTestState()
	// server 是替身服务。
	server := startItemEditTestServer(t, state)
	// client 是改价客户端。
	client := newItemEditTestClient(server)
	// invalidPrices 是必须被拒绝的目标售价（单位：分）：零与负数。
	invalidPrices := []int64{0, -100}
	// price 是当前遍历到的非法目标售价。
	for _, price := range invalidPrices {
		// result、err 分别是改价结果与失败原因。
		result, err := client.EditItemPrice(context.Background(), itemEditTestCookies, itemEditTestItemID, price)
		if result != nil || err == nil {
			t.Fatalf("目标售价 %d 必须被拒绝: result=%+v err=%v", price, result, err)
		}
		if !errors.Is(err, ErrItemEditNotSent) {
			t.Errorf("目标售价 %d 的拒绝必须带零请求标记: %v", price, err)
		}
	}
	// emptyResult、emptyErr 分别是空商品标识的改价结果与失败原因。
	emptyResult, emptyErr := client.EditItemPrice(context.Background(), itemEditTestCookies, "   ", itemEditTestTargetCents)
	if emptyResult != nil || emptyErr == nil {
		t.Fatalf("空商品标识必须被拒绝: result=%+v err=%v", emptyResult, emptyErr)
	}
	if !errors.Is(emptyErr, ErrItemEditNotSent) {
		t.Errorf("空商品标识的拒绝必须带零请求标记: %v", emptyErr)
	}
	// observation 是替身观察到的请求事实。
	observation := state.observe()
	if observation.DetailRequests != 0 || observation.PriceRequests != 0 {
		t.Fatalf("参数无效必须零平台请求: 读=%d 写=%d", observation.DetailRequests, observation.PriceRequests)
	}
}

// TestItemEditPricePlatformRetFailureIsUncertain 验证写入端点 ret 非成功时返回普通错误：
// 既不带零请求标记也不带平台拒绝哨兵，调用方必须按「无法证明是否已执行」永久禁止自动重放。
func TestItemEditPricePlatformRetFailureIsUncertain(t *testing.T) {
	// state 是替身状态；写入端点返回平台 ret 非成功信封。
	state := newItemEditTestState()
	state.priceBodyOverride = itemEditTestRetFailureBody
	// server 是替身服务。
	server := startItemEditTestServer(t, state)
	// client 是改价客户端。
	client := newItemEditTestClient(server)
	// result、err 分别是改价结果与失败原因。
	result, err := client.EditItemPrice(context.Background(), itemEditTestCookies, itemEditTestItemID, itemEditTestTargetCents)
	if result != nil || err == nil {
		t.Fatalf("平台 ret 非成功必须失败: result=%+v err=%v", result, err)
	}
	if errors.Is(err, ErrItemEditNotSent) {
		t.Errorf("已发出写请求的失败不得带零请求标记: %v", err)
	}
	if errors.Is(err, ErrItemEditRejected) {
		t.Errorf("平台 ret 非成功不得被当成明确拒绝: %v", err)
	}
	// observation 是替身观察到的请求事实。
	observation := state.observe()
	if observation.DetailRequests != 1 || observation.PriceRequests != 1 {
		t.Fatalf("ret 非成功必须立即返回且不得回读: 读=%d 写=%d", observation.DetailRequests, observation.PriceRequests)
	}
}

// TestItemEditPriceReadBackMismatchIsUncertain 验证写成功但回读售价与目标不符时返回普通错误：
// 无法证明是否生效，调用方必须禁止自动重放。
func TestItemEditPriceReadBackMismatchIsUncertain(t *testing.T) {
	// state 是替身状态；关闭售价回写，模拟平台未按目标落库。
	state := newItemEditTestState()
	state.applyWritePrice = false
	// server 是替身服务。
	server := startItemEditTestServer(t, state)
	// client 是改价客户端。
	client := newItemEditTestClient(server)
	// result、err 分别是改价结果与失败原因。
	result, err := client.EditItemPrice(context.Background(), itemEditTestCookies, itemEditTestItemID, itemEditTestTargetCents)
	if result != nil || err == nil {
		t.Fatalf("回读售价不符必须失败: result=%+v err=%v", result, err)
	}
	if errors.Is(err, ErrItemEditNotSent) || errors.Is(err, ErrItemEditRejected) {
		t.Errorf("回读不符必须是不带哨兵的普通错误: %v", err)
	}
	if !strings.Contains(err.Error(), "回读售价与目标不符") {
		t.Errorf("错误文本应说明回读不符: %v", err)
	}
	// observation 是替身观察到的请求事实。
	observation := state.observe()
	if observation.DetailRequests != 2 || observation.PriceRequests != 1 {
		t.Fatalf("回读不符必须恰好读两次写一次: 读=%d 写=%d", observation.DetailRequests, observation.PriceRequests)
	}
}

// TestItemEditPriceAppliesAndConfirmsTarget 验证写成功且回读一致时回报平台实际生效的售价。
func TestItemEditPriceAppliesAndConfirmsTarget(t *testing.T) {
	// state 是替身状态；写入成功后替身按载荷回写售价，模拟平台落库。
	state := newItemEditTestState()
	// server 是替身服务。
	server := startItemEditTestServer(t, state)
	// client 是改价客户端。
	client := newItemEditTestClient(server)
	// result、err 分别是改价结果与失败原因。
	result, err := client.EditItemPrice(context.Background(), itemEditTestCookies, itemEditTestItemID, itemEditTestTargetCents)
	if err != nil || result == nil {
		t.Fatalf("在售单规格改价必须成功: result=%+v err=%v", result, err)
	}
	if result.AppliedPriceCents != itemEditTestTargetCents {
		t.Errorf("AppliedPriceCents 应为回读确认的 %d（单位：分），实际=%d", itemEditTestTargetCents, result.AppliedPriceCents)
	}
	if result.UpdatedCookies == "" {
		t.Error("UpdatedCookies 必须给出合并后的凭证，供适配器持久化")
	}
	// observation 是替身观察到的请求事实。
	observation := state.observe()
	if observation.DetailRequests != 2 || observation.PriceRequests != 1 {
		t.Fatalf("成功改价必须恰好读两次写一次: 读=%d 写=%d", observation.DetailRequests, observation.PriceRequests)
	}
}

// TestItemEditBlocksLocallyWhenSigningTokenMissing 验证缺少签名令牌时单次请求在本地被拦下：
// 平台零请求，错误同时带零请求标记与令牌过期分类。
func TestItemEditBlocksLocallyWhenSigningTokenMissing(t *testing.T) {
	// state 是替身状态。
	state := newItemEditTestState()
	// server 是替身服务。
	server := startItemEditTestServer(t, state)
	// client 是改价客户端。
	client := newItemEditTestClient(server)
	// detail、updatedCookies、err 分别是单次读取的结果、吸收 Set-Cookie 后的凭证与失败原因。
	detail, updatedCookies, err := client.editItemDetailOnce(context.Background(), itemEditTestCookiesWithoutToken, "item-1")
	if detail != nil || err == nil {
		t.Fatalf("缺少签名令牌必须失败: detail=%+v err=%v", detail, err)
	}
	if !errors.Is(err, ErrItemEditNotSent) {
		t.Errorf("本地拦截必须带零请求标记: %v", err)
	}
	if !IsMTopTokenExpiredErr(err) {
		t.Errorf("本地拦截必须同时给出令牌过期分类，供外层恢复重试: %v", err)
	}
	if updatedCookies != itemEditTestCookiesWithoutToken {
		t.Error("本地拦截不得改动凭证")
	}
	// observation 是替身观察到的请求事实。
	observation := state.observe()
	if observation.DetailRequests != 0 || observation.PriceRequests != 0 {
		t.Fatalf("本地拦截必须零平台请求: 读=%d 写=%d", observation.DetailRequests, observation.PriceRequests)
	}
}

// TestItemEditPriceKeepsNotSentMarkWhenSigningTokenMissing 验证整条改价链路在令牌始终缺失时保留零请求标记：
// 平台确实什么都没收到，调用方可以安全地再次尝试。
func TestItemEditPriceKeepsNotSentMarkWhenSigningTokenMissing(t *testing.T) {
	// state 是替身状态。
	state := newItemEditTestState()
	// server 是读取与写入端点的替身服务。
	server := startItemEditTestServer(t, state)
	// tokenRequests 统计令牌端点收到的请求次数。
	var tokenRequests atomic.Int32
	// tokenServer 是令牌端点替身；它返回不可恢复的令牌为空信封。
	tokenServer := startItemEditTestTokenServer(t, &tokenRequests)
	// client 是改价客户端；令牌端点同样指向本地替身，测试全程不触网。
	client := newItemEditTestClient(server)
	client.TokenURL = tokenServer.URL
	// result、err 分别是改价结果与失败原因。
	result, err := client.EditItemPrice(context.Background(), itemEditTestCookiesWithoutToken, "item-1", itemEditTestTargetCents)
	if result != nil || err == nil {
		t.Fatalf("缺少签名令牌必须失败: result=%+v err=%v", result, err)
	}
	if !errors.Is(err, ErrItemEditNotSent) {
		t.Errorf("全部失败都是本地拦截时必须保留零请求标记: %v", err)
	}
	if !IsMTopTokenExpiredErr(err) {
		t.Errorf("令牌刷新失败后仍必须保留令牌过期分类: %v", err)
	}
	// observation 是替身观察到的请求事实。
	observation := state.observe()
	if observation.DetailRequests != 0 || observation.PriceRequests != 0 {
		t.Fatalf("缺少签名令牌时改价端点必须零请求: 读=%d 写=%d", observation.DetailRequests, observation.PriceRequests)
	}
	if tokenRequests.Load() != officialMTopMaxAttempts {
		t.Errorf("令牌刷新尝试次数应等于既有上限 %d，实际=%d", officialMTopMaxAttempts, tokenRequests.Load())
	}
}

// TestItemEditPriceIssuesExactlyThreeRequests 验证一次改价恰好发起「读快照 → 写编辑 → 回读确认」三次平台请求：
// 无循环、无并发、无批量、无定时重放。
func TestItemEditPriceIssuesExactlyThreeRequests(t *testing.T) {
	// state 是替身状态。
	state := newItemEditTestState()
	// server 是替身服务。
	server := startItemEditTestServer(t, state)
	// client 是改价客户端。
	client := newItemEditTestClient(server)
	// result、err 分别是改价结果与失败原因。
	result, err := client.EditItemPrice(context.Background(), itemEditTestCookies, itemEditTestItemID, itemEditTestTargetCents)
	if err != nil || result == nil {
		t.Fatalf("在售单规格改价必须成功: result=%+v err=%v", result, err)
	}
	// observation 是替身观察到的请求事实。
	observation := state.observe()
	if len(observation.APISequence) != 3 {
		t.Fatalf("一次改价必须恰好三次平台请求，实际=%d（顺序 %v）", len(observation.APISequence), observation.APISequence)
	}
	// expectedSequence 是契约规定的请求顺序：读快照、写编辑、回读确认。
	expectedSequence := strings.Join([]string{itemEditDetailAPIName, itemEditPriceAPIName, itemEditDetailAPIName}, ",")
	// actualSequence 是替身实际观察到的请求顺序文本。
	actualSequence := strings.Join(observation.APISequence, ",")
	if actualSequence != expectedSequence {
		t.Errorf("请求顺序应为 %s，实际=%s", expectedSequence, actualSequence)
	}
	if observation.DetailRequests != 2 || observation.PriceRequests != 1 {
		t.Errorf("必须读两次写一次: 读=%d 写=%d", observation.DetailRequests, observation.PriceRequests)
	}
}

// TestItemEditPriceQueuesThroughPacer 验证改价出站请求经过账号级节拍器：
// 未注入 HTTPClient 时使用进程默认节拍器，同账号的后续请求必须排队等待默认间隔。
func TestItemEditPriceQueuesThroughPacer(t *testing.T) {
	// state 是替身状态。
	state := newItemEditTestState()
	// server 是替身服务。
	server := startItemEditTestServer(t, state)
	// client 是改价客户端。
	client := newItemEditTestClient(server)
	// transport、isPaced 分别是客户端实际使用的传输层与「它确实是节流传输层」的标记。
	transport, isPaced := client.httpClientWithTimeout(itemEditTimeout).Transport.(pacingTransport)
	if !isPaced || transport.pacer != defaultPacer {
		t.Fatalf("未注入 HTTPClient 时出站请求必须经过默认节拍器: isPaced=%v", isPaced)
	}
	// now 是固定时钟，slept 记录节拍器要求等待的时长。
	now, slept := time.Unix(1000, 0), []time.Duration{}
	// pacedClient 是注入确定性节拍器的客户端；回环地址不跳过限速，否则本用例无法证明节流生效。
	pacedClient := newItemEditTestClient(server)
	pacedClient.Pacer = newTestPacer(&now, &slept)
	// itemIDs 是两次改价的商品标识；用不同标识避免把业务幂等误当成节流效果。
	itemIDs := []string{"item-a", "item-b"}
	// targetCents 是与 itemIDs 一一对应的目标售价，单位为分；第二次必须低于第一次，
	// 否则会被只降不涨闸门在写请求发出前拦下，用例就测不到节拍器排队了。
	targetCents := []int64{itemEditTestTargetCents, itemEditTestSecondTargetCents}
	// index 是当前遍历到的序号。
	for index, itemID := range itemIDs {
		// result、err 分别是改价结果与失败原因。
		result, err := pacedClient.EditItemPrice(context.Background(), itemEditTestCookies, itemID, targetCents[index])
		if err != nil || result == nil {
			t.Fatalf("改价 %s 必须成功: result=%+v err=%v", itemID, result, err)
		}
	}
	// observation 是替身观察到的请求事实。
	observation := state.observe()
	if len(observation.APISequence) != 6 {
		t.Fatalf("两次改价必须对应六次平台请求，实际=%d", len(observation.APISequence))
	}
	if len(slept) != 6 {
		t.Fatalf("每次出站请求都必须经过节拍器，实际排队记录=%d", len(slept))
	}
	// index 是排队记录中的序号；同账号的第 N 次请求必须等待 N 倍默认间隔。
	for index := range slept {
		// want 是该次请求期望的排队时长。
		if want := time.Duration(index) * DefaultPacerGap; slept[index] != want {
			t.Errorf("第 %d 次请求应等待 %v，实际=%v", index, want, slept[index])
		}
	}
}

// TestItemEditGateErrorCarriesBeforePrice 验证四道快照闸门拒绝改价时都带上写前平台快照售价。
// 这条事实是审计里唯一可信的「改价前平台实际售价」：闸门拦下时写请求确认未发出，
// 因此快照售价就是本次尝试之前平台上的实际售价；丢失它会让审计只能把改前价记成 0。
func TestItemEditGateErrorCarriesBeforePrice(t *testing.T) {
	// cases 覆盖四道快照闸门；mutate 把替身快照改成命中该闸门的形态，targetCents 是本次改价目标。
	cases := []struct {
		// name 是当前闸门的名称。
		name string
		// mutate 把替身快照改成命中当前闸门的形态。
		mutate func(snapshot map[string]any)
		// targetCents 是本次改价目标，单位为分。
		targetCents int64
		// wantSentinel 是当前闸门必须命中的哨兵。
		wantSentinel error
	}{
		{
			name: "虚拟类目",
			mutate: func(snapshot map[string]any) {
				snapshot["itemCatDTO"] = map[string]any{"catId": "50025401", "catName": "游戏点卡"}
			},
			targetCents:  itemEditTestTargetCents,
			wantSentinel: ErrItemEditVirtualCategory,
		},
		{
			name: "多规格",
			mutate: func(snapshot map[string]any) {
				snapshot["itemSkuList"] = []any{map[string]any{"skuId": "1", "priceInCent": "19800"}}
			},
			targetCents:  itemEditTestTargetCents,
			wantSentinel: ErrItemEditMultiSKU,
		},
		{
			name: "非在售",
			mutate: func(snapshot map[string]any) {
				snapshot["itemStatus"] = "1"
			},
			targetCents:  itemEditTestTargetCents,
			wantSentinel: ErrItemEditNotOnSale,
		},
		{
			name:         "只降不涨",
			mutate:       func(map[string]any) {},
			targetCents:  itemEditTestRaiseCents,
			wantSentinel: ErrItemEditNotDecrease,
		},
	}
	// testCase 是当前闸门形态。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// state 是替身状态；按当前闸门形态改写快照。
			state := newItemEditTestState()
			testCase.mutate(state.snapshot)
			// server 是替身服务。
			server := startItemEditTestServer(t, state)
			// client 是改价客户端。
			client := newItemEditTestClient(server)
			// result、err 分别是改价结果与失败原因。
			result, err := client.EditItemPrice(context.Background(), itemEditTestCookies, itemEditTestItemID, testCase.targetCents)
			if result != nil || err == nil {
				t.Fatalf("闸门必须拒绝改价: result=%+v err=%v", result, err)
			}
			if !errors.Is(err, testCase.wantSentinel) {
				t.Fatalf("必须命中对应闸门哨兵: %v", err)
			}
			if !errors.Is(err, ErrItemEditNotSent) {
				t.Fatalf("闸门拒绝必须同时带零请求标记: %v", err)
			}
			// gate 是错误链上的平台层闸门事实；缺失即说明快照售价没有过端口边界。
			var gate *ItemEditGateError
			if !errors.As(err, &gate) {
				t.Fatalf("闸门拒绝必须带类型化闸门错误: %v", err)
			}
			if gate.BeforePriceCents != itemEditTestSameCents {
				t.Errorf("BeforePriceCents 应为写前平台快照售价 %d（单位：分），实际=%d", itemEditTestSameCents, gate.BeforePriceCents)
			}
			if gate.Reason == "" {
				t.Errorf("Reason 必须给出具体闸门原因供诊断")
			}
			// observation 是替身观察到的请求事实；闸门拒绝必须零写请求。
			observation := state.observe()
			if observation.PriceRequests != 0 {
				t.Errorf("闸门拒绝必须零写请求，实际=%d", observation.PriceRequests)
			}
		})
	}
}

// TestItemEditGateErrorSafeDetailExcludesPlatformValues 验证对外安全的 SafeDetail 不含平台字段原值。
// 非在售闸门的 Reason 必须带 itemStatus 原值供诊断，但 SafeDetail 只能为空：
// 它会随错误链传到传输层并被回显给使用者，回显平台状态原值既可能泄露内部标识，也会让使用者误以为重试就能成功。
func TestItemEditGateErrorSafeDetailExcludesPlatformValues(t *testing.T) {
	// state 是替身状态；把状态改成平台自定义的已下架文本，验证原值不会被放进 SafeDetail。
	state := newItemEditTestState()
	state.snapshot["itemStatus"] = "PLATFORM_INTERNAL_STATUS_7"
	// server 是替身服务。
	server := startItemEditTestServer(t, state)
	// client 是改价客户端。
	client := newItemEditTestClient(server)
	// _, err 是改价失败原因。
	_, err := client.EditItemPrice(context.Background(), itemEditTestCookies, itemEditTestItemID, itemEditTestTargetCents)
	// gate 是错误链上的平台层闸门事实。
	var gate *ItemEditGateError
	if !errors.As(err, &gate) {
		t.Fatalf("非在售拒绝必须带类型化闸门错误: %v", err)
	}
	if gate.SafeDetail != "" {
		t.Errorf("非在售闸门的 SafeDetail 必须为空，实际=%q", gate.SafeDetail)
	}
	if !strings.Contains(gate.Reason, "PLATFORM_INTERNAL_STATUS_7") {
		t.Errorf("Reason 必须保留平台状态原值供诊断，实际=%q", gate.Reason)
	}
	if strings.Contains(gate.SafeDetail, "PLATFORM_INTERNAL_STATUS_7") {
		t.Errorf("SafeDetail 绝不允许含平台字段原值: %q", gate.SafeDetail)
	}
}

// TestItemEditGateErrorSafeDetailIsFixedConstant 验证虚拟类目闸门的 SafeDetail 只能取本文件内的固定常量。
// 判定函数只会返回四个固定常量之一，因此 SafeDetail 不可能带上平台返回的类目名等字段原值。
func TestItemEditGateErrorSafeDetailIsFixedConstant(t *testing.T) {
	// reasons 是虚拟类目闸门全部可能的固定常量文本。
	reasons := []string{
		string(itemEditVirtualReasonNoCategory),
		string(itemEditVirtualReasonEmptyCategory),
		string(itemEditVirtualReasonKeyword),
		string(itemEditVirtualReasonItemType),
	}
	// state 是替身状态；把类目改成命中关键词的虚拟类目，类目名带平台原值以验证它不会进 SafeDetail。
	state := newItemEditTestState()
	state.snapshot["itemCatDTO"] = map[string]any{"catId": "50025401", "catName": "游戏点卡"}
	// server 是替身服务。
	server := startItemEditTestServer(t, state)
	// client 是改价客户端。
	client := newItemEditTestClient(server)
	// _, err 是改价失败原因。
	_, err := client.EditItemPrice(context.Background(), itemEditTestCookies, itemEditTestItemID, itemEditTestTargetCents)
	// gate 是错误链上的平台层闸门事实。
	var gate *ItemEditGateError
	if !errors.As(err, &gate) {
		t.Fatalf("虚拟类目拒绝必须带类型化闸门错误: %v", err)
	}
	// matched 表示 SafeDetail 是否落在固定常量闭集内。
	matched := false
	// reason 是闭集中的单个固定常量文本。
	for _, reason := range reasons {
		if gate.SafeDetail == reason {
			matched = true
			break
		}
	}
	if !matched {
		t.Errorf("SafeDetail 必须取自固定常量闭集，实际=%q", gate.SafeDetail)
	}
	if strings.Contains(gate.SafeDetail, "游戏点卡") {
		t.Errorf("SafeDetail 绝不允许含平台类目名原值: %q", gate.SafeDetail)
	}
}

// TestItemEditNonGatePathsCarryNoGateError 验证非闸门零请求路径不带上类型化闸门错误。
// 参数无效与签名令牌始终缺失同样带零请求标记，但它们不是「平台快照已读到、平台层闸门拒绝」，
// 带上闸门错误会让适配器把凭证不可用与服务端缺陷误报成商品条件不成立。
func TestItemEditNonGatePathsCarryNoGateError(t *testing.T) {
	// state 是替身状态。
	state := newItemEditTestState()
	// server 是替身服务。
	server := startItemEditTestServer(t, state)
	// client 是改价客户端。
	client := newItemEditTestClient(server)
	// _, invalidErr 是参数无效时的失败原因。
	_, invalidErr := client.EditItemPrice(context.Background(), itemEditTestCookies, itemEditTestItemID, 0)
	// _, tokenErr 是签名令牌始终缺失时的失败原因。
	_, tokenErr := client.EditItemPrice(context.Background(), itemEditTestCookiesWithoutToken, itemEditTestItemID, itemEditTestTargetCents)
	// gate 保存可能存在的平台层闸门事实；两条路径都必须提取不到。
	for name, err := range map[string]error{"参数无效": invalidErr, "令牌缺失": tokenErr} {
		if err == nil {
			t.Fatalf("%s 必须失败", name)
		}
		if !errors.Is(err, ErrItemEditNotSent) {
			t.Errorf("%s 必须带零请求标记: %v", name, err)
		}
		// gate 是错误链上可能存在的闸门事实。
		var gate *ItemEditGateError
		if errors.As(err, &gate) {
			t.Errorf("%s 绝不允许带类型化闸门错误: %+v", name, gate)
		}
	}
}
