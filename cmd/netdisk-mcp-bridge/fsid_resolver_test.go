package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeStreamableServer 是记录请求并按工具名生成响应的本地 Streamable HTTP 假服务。
type fakeStreamableServer struct {
	// server 只监听测试进程随机分配的回环端口，不接触真实百度账号。
	server *httptest.Server
	// mu 保护 requests，HTTP handler 与测试断言可能运行在不同 goroutine。
	mu sync.Mutex
	// requests 按到达顺序保存完整 JSON-RPC 请求，供检查工具参数和调用次数。
	requests []jsonRPCRequest
	// responder 根据当前请求构造协议响应，由每个测试定义列表、搜索或分享行为。
	responder func(request jsonRPCRequest) jsonRPCResponse
}

// newFakeStreamableServer 启动假 MCP 服务；responder 接收解码后的请求并返回不含 id 的响应模板。
func newFakeStreamableServer(t *testing.T, responder func(request jsonRPCRequest) jsonRPCResponse) *fakeStreamableServer {
	t.Helper()
	// fixture 先保存响应回调，再由 HTTP handler 在每次请求时调用，避免测试共享可变的响应正文。
	fixture := &fakeStreamableServer{responder: responder}
	fixture.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// request 保存当前 POST 的 JSON-RPC 信封，解码失败会让测试明确看到协议错误。
		var request jsonRPCRequest
		// decodeErr 保存假服务读取请求体的错误，响应使用 400 而不是伪造成功结果。
		if decodeErr := json.NewDecoder(r.Body).Decode(&request); decodeErr != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		fixture.mu.Lock()
		fixture.requests = append(fixture.requests, request)
		fixture.mu.Unlock()
		// response 是测试回调生成的响应，id 必须由服务端按请求重新写入以模拟真实 MCP。
		response := fixture.responder(request)
		response.ID = json.RawMessage(strconv.FormatInt(request.ID, 10))
		w.Header().Set("Content-Type", "application/json")
		// encodeErr 保存写入假响应时的错误，测试客户端会将其作为传输失败处理。
		if encodeErr := json.NewEncoder(w).Encode(response); encodeErr != nil {
			t.Errorf("写入假 MCP 响应失败: %v", encodeErr)
		}
	}))
	t.Cleanup(fixture.server.Close)
	return fixture
}

// snapshotRequests 返回当前已收到请求的切片副本，避免断言遍历与 handler 追加共享底层数组。
func (f *fakeStreamableServer) snapshotRequests() []jsonRPCRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	// requests 是复制出的请求头切片，请求参数映射在本测试中解码后不再修改。
	requests := append([]jsonRPCRequest(nil), f.requests...)
	return requests
}

// fakeToolResponse 把 MCP 工具结果编码为 JSON-RPC result，并保留结构化数字的原始精度。
func fakeToolResponse(t *testing.T, result mcpToolResult) jsonRPCResponse {
	t.Helper()
	// rawResult 是可直接嵌入 JSON-RPC 响应的工具结果字节。
	rawResult, marshalErr := json.Marshal(result)
	if marshalErr != nil {
		t.Fatalf("编码假工具结果失败: %v", marshalErr)
	}
	return jsonRPCResponse{Result: rawResult}
}

// fakeStructuredResult 构造只有 structuredContent 的成功工具结果，模拟官方 MCP 的结构化返回。
func fakeStructuredResult(content map[string]any) mcpToolResult {
	return mcpToolResult{StructuredContent: content}
}

// newFSIDTestConfig 返回使用 fsid_list、默认 pwd 和默认 period 的已校验测试配置。
func newFSIDTestConfig(t *testing.T, serverURL string) Config {
	t.Helper()
	// cfg 同时保留 mcp_path_arg，验证 fsid 模式启用后不会误发送旧路径参数。
	cfg := Config{
		MCPURL:           serverURL,
		MCPTool:          "share_create",
		MCPPathArg:       "path",
		MCPFSIDArg:       "fsid_list",
		SharePWD:         "ab12",
		SharePeriodDays:  7,
		RequestTimeoutMS: 2000,
		ItemPathMap:      map[string]string{"item": "/docs/a.zip"},
	}
	// normalizeErr 保存测试配置的默认值补齐与校验错误。
	if normalizeErr := cfg.normalizeAndValidate(); normalizeErr != nil {
		t.Fatal(normalizeErr)
	}
	return cfg
}

// TestFSIDListResolutionCacheAndShareArguments 验证父目录命中、大整数精度、缓存和百度分享参数组装。
func TestFSIDListResolutionCacheAndShareArguments(t *testing.T) {
	// fixture 的列表只返回目标文件，分享响应故意省略 pwd 以验证桥接层补全默认提取码。
	fixture := newFakeStreamableServer(t, func(request jsonRPCRequest) jsonRPCResponse {
		switch request.Params.Name {
		case "file_list":
			if request.Params.Arguments["dir"] != "/docs" {
				t.Errorf("file_list 父目录参数错误: %+v", request.Params.Arguments)
			}
			return fakeToolResponse(t, fakeStructuredResult(map[string]any{
				"list": []any{map[string]any{
					"fsid":            json.Number("9007199254740993"),
					"server_filename": "a.zip",
					"path":            "/docs/a.zip",
				}},
			}))
		case "share_create":
			return fakeToolResponse(t, fakeStructuredResult(map[string]any{
				"link": "https://pan.example.invalid/s/fsid-list",
			}))
		default:
			return jsonRPCResponse{Error: &jsonRPCError{Code: -32601, Message: "unexpected tool"}}
		}
	})
	// client 使用精确数字解码路径，第二次调用应只产生分享请求而不再列表查询。
	client := newMCPClient(newFSIDTestConfig(t, fixture.server.URL), "", fixture.server.Client())
	// callIndex 表示同一网盘路径的第几次分享，循环用于观察内存缓存效果。
	for callIndex := 0; callIndex < 2; callIndex++ {
		// result、err 保存当前分享调用的文本结果与错误。
		result, err := client.CreateShareLink(context.Background(), "/docs/a.zip")
		if err != nil {
			t.Fatalf("第 %d 次分享失败: %v", callIndex+1, err)
		}
		if result.ExtractCode != "ab12" || !strings.Contains(result.Content, "提取码：ab12") {
			t.Fatalf("默认提取码未补全到分享结果: %+v", result)
		}
	}
	// requests 应依次为 file_list、share_create、share_create。
	requests := fixture.snapshotRequests()
	if len(requests) != 3 || requests[0].Params.Name != "file_list" || requests[1].Params.Name != "share_create" || requests[2].Params.Name != "share_create" {
		t.Fatalf("缓存或工具调用顺序错误: %+v", requests)
	}
	// shareArgs 是第一次分享实际发送的参数，第二份请求也必须保持相同 fsid_list。
	shareArgs := requests[1].Params.Arguments
	if shareArgs["fsid_list"] != `["9007199254740993"]` {
		t.Fatalf("大整数 fsid 或 JSON 数组字符串格式错误: %#v", shareArgs["fsid_list"])
	}
	if shareArgs["pwd"] != "ab12" || shareArgs["period"] != float64(7) {
		t.Fatalf("pwd/period 未按百度参数传递: %+v", shareArgs)
	}
	// exists 表示旧 path 参数是否意外出现在 fsid 分享请求中。
	if _, exists := shareArgs["path"]; exists {
		t.Fatalf("fsid 模式不应继续发送旧 path 参数: %+v", shareArgs)
	}
	if requests[2].Params.Arguments["fsid_list"] != shareArgs["fsid_list"] {
		t.Fatalf("缓存命中后 fsid_list 发生变化: %+v", requests[2].Params.Arguments)
	}
}

// TestFSIDSearchFallbackAndExplicitOverride 验证列表未命中后的搜索兜底，以及显式 fsid 跳过全部查询并覆盖 pwd/period。
func TestFSIDSearchFallbackAndExplicitOverride(t *testing.T) {
	// fixture 让 file_list 返回空列表，搜索返回带完整路径的目标文件。
	fixture := newFakeStreamableServer(t, func(request jsonRPCRequest) jsonRPCResponse {
		switch request.Params.Name {
		case "file_list":
			return fakeToolResponse(t, fakeStructuredResult(map[string]any{"list": []any{}}))
		case "file_keyword_search":
			if request.Params.Arguments["keyword"] != "a.zip" {
				t.Errorf("搜索关键词不是目标文件名: %+v", request.Params.Arguments)
			}
			return fakeToolResponse(t, fakeStructuredResult(map[string]any{
				"files": []any{map[string]any{
					"fs_id":           "222",
					"server_filename": "a.zip",
					"path":            "/docs/a.zip",
				}},
			}))
		case "share_create":
			return fakeToolResponse(t, fakeStructuredResult(map[string]any{"link": "https://pan.example.invalid/s/search"}))
		default:
			return jsonRPCResponse{Error: &jsonRPCError{Code: -32601, Message: "unexpected tool"}}
		}
	})
	// client 复用同一实例，验证搜索解析结果可以被后续显式参数调用绕过。
	client := newMCPClient(newFSIDTestConfig(t, fixture.server.URL), "", fixture.server.Client())
	// firstErr 保存第一次需要列表与搜索两次解析调用的分享错误。
	if _, firstErr := client.CreateShareLink(context.Background(), "/docs/a.zip"); firstErr != nil {
		t.Fatalf("搜索兜底分享失败: %v", firstErr)
	}
	// period 是显式条目有效期，取地址后由 override 表达“覆盖而非继承”。
	period := 30
	// override 同时指定 fsid、pwd 与 period，调用不应再访问列表或搜索工具。
	override := ItemShareOverride{FSID: "333", PWD: "Zz99", Period: &period}
	// secondResult、secondErr 保存显式 fsid 分享的结果与错误。
	secondResult, secondErr := client.CreateShareLinkWithOptions(context.Background(), "/docs/a.zip", override)
	if secondErr != nil {
		t.Fatalf("显式 fsid 分享失败: %v", secondErr)
	}
	if secondResult.ExtractCode != "Zz99" {
		t.Fatalf("条目 pwd 未用于结果补全: %+v", secondResult)
	}
	// requests 应只有一次列表、一次搜索和两次分享。
	requests := fixture.snapshotRequests()
	if len(requests) != 4 || requests[0].Params.Name != "file_list" || requests[1].Params.Name != "file_keyword_search" {
		t.Fatalf("搜索兜底调用顺序错误: %+v", requests)
	}
	// explicitArgs 是第二次分享请求的参数，必须完全采用条目覆盖值。
	explicitArgs := requests[3].Params.Arguments
	if explicitArgs["fsid_list"] != `["333"]` || explicitArgs["pwd"] != "Zz99" || explicitArgs["period"] != float64(30) {
		t.Fatalf("显式 fsid/pwd/period 覆盖失败: %+v", explicitArgs)
	}
}

// TestConfiguredFSIDListDirectAndValidation 验证固定 fsid_list 直传不查询文件，并覆盖支持格式与非法输入。
func TestConfiguredFSIDListDirectAndValidation(t *testing.T) {
	// fixture 只允许分享工具，若固定 fsid_list 仍触发列表或搜索，测试会立即暴露错误调用。
	fixture := newFakeStreamableServer(t, func(request jsonRPCRequest) jsonRPCResponse {
		if request.Params.Name != "share_create" {
			t.Errorf("固定 fsid_list 不应调用文件解析工具: %s", request.Params.Name)
			return jsonRPCResponse{Error: &jsonRPCError{Code: -32601, Message: "unexpected resolver call"}}
		}
		return fakeToolResponse(t, fakeStructuredResult(map[string]any{"link": "https://pan.example.invalid/s/configured"}))
	})
	// cfg 通过固定参数给出两个显式 fsid，并保留一个普通补充参数验证合并行为。
	cfg := newFSIDTestConfig(t, fixture.server.URL)
	cfg.MCPExtraArgs = map[string]any{"fsid_list": `["111","222"]`, "fixed_flag": "kept"}
	// client 的分享必须直接发送固定 fsid_list，不需要访问文件列表或搜索。
	client := newMCPClient(cfg, "", fixture.server.Client())
	// shareErr 保存显式固定文件标识的完整分享调用结果。
	if _, shareErr := client.CreateShareLink(context.Background(), "/docs/a.zip"); shareErr != nil {
		t.Fatalf("固定 fsid_list 分享失败: %v", shareErr)
	}
	// requests 应只包含一条分享请求，且没有任何解析前置请求。
	requests := fixture.snapshotRequests()
	if len(requests) != 1 || requests[0].Params.Name != "share_create" {
		t.Fatalf("固定 fsid_list 触发了额外上游调用: %+v", requests)
	}
	// args 是固定配置经规范化后实际发送的分享参数。
	args := requests[0].Params.Arguments
	if args["fsid_list"] != `["111","222"]` || args["fixed_flag"] != "kept" {
		t.Fatalf("固定 fsid_list 或补充参数直传错误: %+v", args)
	}

	// missingList、missing、missingErr 验证缺少固定键时返回未配置而不是空数组错误。
	missingList, missing, missingErr := configuredFSIDList(nil, "fsid_list")
	if missingErr != nil || missing || missingList != "" {
		t.Fatalf("未配置 fsid_list 的返回异常: list=%q exists=%v err=%v", missingList, missing, missingErr)
	}
	// testCases 覆盖裸数字、JSON 文本、直接数组以及所有可确定性拒绝的配置格式。
	testCases := []struct {
		// name 是当前配置格式的子测试名称。
		name string
		// raw 是 mcp_extra_args 中可能出现的原始 JSON 值。
		raw any
		// want 是合法输入规范化后的 JSON 字符串数组文本。
		want string
		// wantErr 表示该格式必须在上游调用前被拒绝。
		wantErr bool
	}{
		{name: "裸数字字符串", raw: "111", want: `["111"]`},
		{name: "JSON 数字数组保留精度", raw: `["111",9007199254740993]`, want: `["111","9007199254740993"]`},
		{name: "直接字符串和数字数组", raw: []any{"111", json.Number("222"), float64(333)}, want: `["111","222","333"]`},
		{name: "非法 JSON 文本", raw: "not-json", wantErr: true},
		{name: "JSON 对象", raw: `{}`, wantErr: true},
		{name: "空数组", raw: []any{}, wantErr: true},
		{name: "非数字数组项", raw: []any{"abc"}, wantErr: true},
		{name: "不支持的标量类型", raw: true, wantErr: true},
	}
	// testCase 是当前待验证的固定 fsid_list 格式场景。
	for _, testCase := range testCases {
		// 子测试回调的 subtestT 只断言当前格式，不共享其他场景的请求或错误状态。
		t.Run(testCase.name, func(subtestT *testing.T) {
			// normalized、exists、normalizeErr 保存当前固定值的规范化结果、存在标记与校验错误。
			normalized, exists, normalizeErr := configuredFSIDList(map[string]any{"fsid_list": testCase.raw}, "fsid_list")
			if !exists {
				subtestT.Fatal("已提供的固定 fsid_list 被误判为未配置")
			}
			if testCase.wantErr {
				if normalizeErr == nil {
					subtestT.Fatalf("非法固定 fsid_list 被接受: %q", normalized)
				}
				return
			}
			if normalizeErr != nil || normalized != testCase.want {
				subtestT.Fatalf("固定 fsid_list 规范化错误: got=%q want=%q err=%v", normalized, testCase.want, normalizeErr)
			}
		})
	}
}

// TestLoadConfigPreservesConfiguredFSIDNumbers 验证真实配置加载不会把直接数组中的大 fsid 经 float64 舍入。
func TestLoadConfigPreservesConfiguredFSIDNumbers(t *testing.T) {
	// configPath 指向测试进程私有的临时配置，不读取或修改仓库中的示例文件。
	configPath := filepath.Join(t.TempDir(), "bridge.json")
	// configJSON 在 mcp_extra_args 中直接写入超过 2^53 的整数，覆盖最容易丢失精度的配置入口。
	configJSON := `{"mcp_url":"https://example.invalid/mcp","mcp_tool":"share_create","mcp_fsid_arg":"fsid_list","share_pwd":"ab12","mcp_extra_args":{"fsid_list":[9007199254740993]},"item_path_map":{"item":"/docs/a.zip"}}`
	// writeErr 保存临时配置写入失败，权限固定为仅当前测试用户可读写。
	if writeErr := os.WriteFile(configPath, []byte(configJSON), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	// cfg、loadErr 保存经生产 loadConfig 解码和校验后的配置与错误。
	cfg, loadErr := loadConfig(configPath)
	if loadErr != nil {
		t.Fatal(loadErr)
	}
	// client 使用固定 fsid_list，参数组装不会发起任何网络请求。
	client := newMCPClient(cfg, "", nil)
	// args、buildErr 保存由真实配置生成的分享参数与校验错误。
	args, _, buildErr := client.buildShareArguments(context.Background(), "/docs/a.zip", ItemShareOverride{})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	if args["fsid_list"] != `["9007199254740993"]` {
		t.Fatalf("配置加载导致大 fsid 精度变化: %#v", args["fsid_list"])
	}
}

// TestShareValidationPeriodDisableAndCacheBound 覆盖提取码校验、period 关闭/显式传零和缓存容量淘汰。
func TestShareValidationPeriodDisableAndCacheBound(t *testing.T) {
	// cfg 关闭全局 period，但保留 fsid 与 pwd 参数以测试条目显式覆盖的优先级。
	cfg := newFSIDTestConfig(t, "https://example.invalid/mcp")
	cfg.DisableSharePeriod = true
	// normalizeErr 保存修改关闭开关后的再次校验结果。
	if normalizeErr := cfg.normalizeAndValidate(); normalizeErr != nil {
		t.Fatal(normalizeErr)
	}
	// client 的所有调用都使用显式 fsid，不会因测试参数组装而访问外部服务。
	client := newMCPClient(cfg, "", nil)
	// args、pwd、err 保存全局 period 关闭时的参数、有效提取码和组装错误。
	args, pwd, err := client.buildShareArguments(context.Background(), "/docs/a.zip", ItemShareOverride{FSID: "111"})
	if err != nil || pwd != "ab12" {
		t.Fatalf("显式 fsid 参数组装失败: pwd=%q err=%v", pwd, err)
	}
	// exists 表示全局关闭 period 后参数中是否仍残留有效期字段。
	if _, exists := args["period"]; exists {
		t.Fatalf("关闭全局 period 后仍发送有效期: %+v", args)
	}
	// zeroPeriod 表示条目显式关闭 period，即使全局默认值存在也不得发送该字段。
	zeroPeriod := 0
	// zeroArgs、zeroErr 保存条目 period=0 的组装结果与错误。
	zeroArgs, _, zeroErr := client.buildShareArguments(context.Background(), "/docs/a.zip", ItemShareOverride{FSID: "111", Period: &zeroPeriod})
	if zeroErr != nil {
		t.Fatal(zeroErr)
	}
	// exists 表示条目 period=0 是否错误地产生了有效期字段。
	if _, exists := zeroArgs["period"]; exists {
		t.Fatalf("条目 period=0 应省略字段: %+v", zeroArgs)
	}
	// explicitPeriod 表示条目需要覆盖全局默认值的正整数天数。
	explicitPeriod := 14
	// explicitArgs、explicitErr 保存条目显式 period 的组装结果与错误。
	explicitArgs, _, explicitErr := client.buildShareArguments(context.Background(), "/docs/a.zip", ItemShareOverride{FSID: "111", Period: &explicitPeriod})
	if explicitErr != nil || explicitArgs["period"] != 14 {
		t.Fatalf("条目 period 未显式传递: args=%+v err=%v", explicitArgs, explicitErr)
	}
	// missingPWDConfig 没有默认 pwd，fsid 模式必须在任何上游查询前拒绝请求。
	missingPWDConfig := newFSIDTestConfig(t, "https://example.invalid/mcp")
	missingPWDConfig.SharePWD = ""
	// missingPWDClient 用于确认缺少必填 pwd 时不会发起 file_list。
	missingPWDClient := newMCPClient(missingPWDConfig, "", nil)
	// missingErr 保存缺少 pwd 的本地校验错误。
	if _, _, missingErr := missingPWDClient.buildShareArguments(context.Background(), "/docs/a.zip", ItemShareOverride{}); missingErr == nil || !strings.Contains(missingErr.Error(), "pwd") {
		t.Fatalf("缺少 pwd 必须失败: %v", missingErr)
	}
	// invalidPWDs 覆盖长度不足、特殊字符、非 ASCII 和过长四类非法提取码。
	invalidPWDs := []string{"abc", "ab!2", "提取12", "abcde"}
	// invalidPWD 是当前验证的非法提取码。
	for _, invalidPWD := range invalidPWDs {
		if validSharePWD(invalidPWD) {
			t.Errorf("非法 pwd 被接受: %q", invalidPWD)
		}
	}
	if !validSharePWD("a1B2") {
		t.Error("合法四位字母数字 pwd 被拒绝")
	}
	// boundedClient 将容量设为 1，验证第二条路径写入会淘汰最旧缓存。
	boundedClient := newMCPClient(cfg, "", nil)
	boundedClient.cfg.FSIDCacheSize = 1
	boundedClient.storeFSID("/docs/a.zip", "111")
	boundedClient.storeFSID("/docs/b.zip", "222")
	// hit 表示容量为 1 时最旧路径是否仍错误地命中缓存。
	if _, hit := boundedClient.cachedFSID("/docs/a.zip"); hit {
		t.Error("超出容量的旧 fsid 缓存未淘汰")
	}
	// cached、hit 保存容量淘汰后仍应存在的最新路径缓存。
	cached, hit := boundedClient.cachedFSID("/docs/b.zip")
	if !hit || cached != "222" {
		t.Fatalf("最新 fsid 缓存丢失: fsid=%q hit=%v", cached, hit)
	}
}

// TestFSIDAmbiguityIsRejected 验证搜索到同名但不同 fsid 时不会随机选择文件。
func TestFSIDAmbiguityIsRejected(t *testing.T) {
	// fixture 返回两个同名文件，故意制造无法安全判断目标的搜索结果。
	fixture := newFakeStreamableServer(t, func(request jsonRPCRequest) jsonRPCResponse {
		if request.Params.Name == "file_list" {
			return fakeToolResponse(t, fakeStructuredResult(map[string]any{"list": []any{}}))
		}
		if request.Params.Name == "file_keyword_search" {
			return fakeToolResponse(t, fakeStructuredResult(map[string]any{
				"list": []any{
					map[string]any{"fsid": "1", "server_filename": "a.zip"},
					map[string]any{"fsid": "2", "server_filename": "a.zip"},
				},
			}))
		}
		return fakeToolResponse(t, fakeStructuredResult(map[string]any{"link": "https://pan.example.invalid/s/should-not-run"}))
	})
	// client 使用只会返回歧义搜索结果的假服务，不应进入分享工具调用。
	client := newMCPClient(newFSIDTestConfig(t, fixture.server.URL), "", fixture.server.Client())
	// err 保存歧义文件匹配的拒绝原因。
	if _, err := client.CreateShareLink(context.Background(), "/docs/a.zip"); err == nil || !strings.Contains(err.Error(), "多个不同 fsid") {
		t.Fatalf("同名不同 fsid 必须拒绝: %v", err)
	}
	// requests 只应包含列表和搜索，不能因歧义结果继续创建分享。
	requests := fixture.snapshotRequests()
	if len(requests) != 2 {
		t.Fatalf("歧义解析后不应调用分享工具: %d", len(requests))
	}
}

// TestTokenExpiryUnixConfigAndLegacyTransport 补充 Unix 到期配置与旧传输模式兼容的边界断言。
func TestTokenExpiryUnixConfigAndLegacyTransport(t *testing.T) {
	// expiry 是 2030-01-01 00:00:00 UTC 的 Unix 秒数，使用字符串形式覆盖数字解析入口。
	expiry := int64(1893456000)
	// configJSON 通过未加引号的 JSON 数字模拟外部配置文件，而不是直接写入内部 time.Time。
	configJSON := fmt.Sprintf(`{"mcp_url":"https://example.invalid/sse","mcp_tool":"share_create","mcp_path_arg":"path","token_expires_at":%d,"item_path_map":{"item":"/docs/a.zip"}}`, expiry)
	// cfg 保存经过 tokenExpiryValue.UnmarshalJSON 解码的配置。
	var cfg Config
	// decodeErr 保存数字到期字段的 JSON 解码错误。
	if decodeErr := json.Unmarshal([]byte(configJSON), &cfg); decodeErr != nil {
		t.Fatal(decodeErr)
	}
	// normalizeErr 保存 Unix 到期时间与自动传输识别结果。
	if normalizeErr := cfg.normalizeAndValidate(); normalizeErr != nil {
		t.Fatal(normalizeErr)
	}
	if !cfg.tokenExpiresAt.Equal(time.Unix(expiry, 0).UTC()) || !cfg.useLegacySSE() {
		t.Fatalf("Unix 到期时间或 /sse 自动识别错误: expiry=%s legacy=%v", cfg.tokenExpiresAt, cfg.useLegacySSE())
	}
	cfg.Transport = transportStreamableHTTP
	if cfg.useLegacySSE() {
		t.Fatal("显式 streamable_http 不应被 /sse 地址覆盖")
	}
}
