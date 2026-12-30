package mtop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/protocol"
)

// downshelfProbeAPI 是待实测的下架端点标识；本探针只测这一个接口，不测其他写接口。
const downshelfProbeAPI = "mtop.taobao.idle.item.downshelf"

// downshelfProbeVersion 是待实测的端点版本号，来自上游源码与第三方抓包文档。
const downshelfProbeVersion = "2.0"

// downshelfProbeEndpoint 是待实测的下架端点地址；只用于本次实测，不作为生产常量。
const downshelfProbeEndpoint = "https://h5api.m.goofish.com/h5/mtop.taobao.idle.item.downshelf/2.0/"

// downshelfProbeRequiredConfirm 是使用者必须显式给出的确认口令，防止误触发真实下架。
// 下架在本地系统内不可逆（本地没有「重新上架已下架商品」的端点），因此必须由使用者手打确认。
const downshelfProbeRequiredConfirm = "我确认下架这件商品"

// downshelfProbeDataKeyFileEnv 是数据加密主密钥文件的路径环境变量。
// 账号凭证在数据库里是静态加密的，db 层必须拿到 XIANYU_DATA_KEY 才能解密；
// 服务首次启动时会在数据库同目录自动生成名为 data-key 的密钥文件。
const downshelfProbeDataKeyFileEnv = "TEST_XIANYU_DATA_KEY_FILE"

// downshelfProbeDataKeyEnvName 是 db 层读取的密钥环境变量名；探针只负责把文件内容注入它。
const downshelfProbeDataKeyEnvName = "XIANYU_DATA_KEY"

// TestLiveDownShelfProbe 是第六批开工前的单次真实账号实测探针，默认跳过。
//
// 目的：确认 mtop.taobao.idle.item.downshelf/2.0/ 的真实响应形态与成功判定边界。
// 路线图 §3.6.1 九要求「编码前必须用真实账号做单次、低频实测」，本探针就是那次实测。
//
// 安全边界：
//   - 默认跳过，必须同时设置 TEST_XIANYU_LIVE=1 与三项参数才会发出真实请求。
//   - 一次运行只对一件商品发出恰好一次 downshelf 请求，无循环、无重试、无批量。
//   - 只输出响应的字段名、类型与布尔/枚举值，绝不输出 Cookie、Token、sign、t 或商品标题。
//
// 环境变量：
//   - TEST_XIANYU_LIVE=1：总开关。
//   - TEST_XIANYU_DB_URL：本机数据库地址（sqlite 路径或 mysql/postgres URL）。
//   - TEST_XIANYU_ACCOUNT_ID：已扫码登录的账号标识（cookies 表主键）。
//   - TEST_XIANYU_ITEM_ID：本次要下架的商品 ID；必须由使用者显式指定，探针不自动挑选。
//   - TEST_XIANYU_DOWNSHELF_CONFIRM：必须等于 downshelfProbeRequiredConfirm。
//   - TEST_XIANYU_DATA_KEY_FILE：数据库同目录 data-key 文件的路径；凭证已加密时必须提供。
//
// 副作用提示：db.Open 会像服务启动一样对数据库执行一次幂等迁移，探针自身不写任何业务表。
func TestLiveDownShelfProbe(t *testing.T) {
	if os.Getenv("TEST_XIANYU_LIVE") != "1" {
		t.Skip("set TEST_XIANYU_LIVE=1 to run against a real account")
	}
	// dbURL 是本机数据库地址；探针只读取该账号的凭证，不写任何业务表。
	dbURL := os.Getenv("TEST_XIANYU_DB_URL")
	// accountID 是已扫码登录的账号标识。
	accountID := os.Getenv("TEST_XIANYU_ACCOUNT_ID")
	// itemID 是本次要下架的商品 ID；必须由使用者显式给出，探针绝不自动挑选商品。
	itemID := strings.TrimSpace(os.Getenv("TEST_XIANYU_ITEM_ID"))
	// confirm 是使用者手打的确认口令。
	confirm := os.Getenv("TEST_XIANYU_DOWNSHELF_CONFIRM")
	if dbURL == "" || accountID == "" || itemID == "" {
		t.Fatal("TEST_XIANYU_DB_URL、TEST_XIANYU_ACCOUNT_ID 与 TEST_XIANYU_ITEM_ID 均必须提供")
	}
	if confirm != downshelfProbeRequiredConfirm {
		t.Fatalf("必须把 TEST_XIANYU_DOWNSHELF_CONFIRM 设为 %q 才会发出真实下架请求", downshelfProbeRequiredConfirm)
	}

	// ctx 是本次实测的上下文；两分钟上限同时覆盖账号级节拍器排队与单次 HTTP 往返。
	// cancel 用于测试结束时释放 ctx，避免计时器与连接泄漏。
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// keyErr 是准备数据加密主密钥失败的原因；必须在打开数据库读取凭证之前完成注入。
	if keyErr := downshelfProbeLoadDataKey(); keyErr != nil {
		t.Fatalf("准备数据加密主密钥失败：%v", keyErr)
	}

	// database 是已打开的数据库句柄；dialect 是由 dbURL 推导出的方言；err 是打开失败原因。
	// 探针只读取该账号的凭证，不写入任何业务表；但 db.Open 会执行一次幂等迁移，与服务启动一致。
	database, dialect, err := db.Open(ctx, dbURL)
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	defer database.Close()
	// store 提供按账号读取凭证的最小仓储入口；探针只用到 Cookies.GetValue 一个方法。
	store := db.NewStore(database, dialect)

	// cookies 是该账号的明文凭证；只在本进程内存中使用，禁止写入日志、错误信息或任何输出。
	cookies, err := store.Cookies.GetValue(ctx, accountID)
	if err != nil {
		t.Fatalf("读取账号凭证失败：%v；"+ //
			"若提示 XIANYU_DATA_KEY 未配置或解密失败，请把 %s 指向数据库同目录下的 data-key 文件；"+ //
			"不要把密钥明文写在命令行（会进入 shell 历史与进程列表）。", err, downshelfProbeDataKeyFileEnv)
	}

	// client 是走默认账号级节拍器的生产客户端，保证本次实测与未来生产路径同频。
	client := NewClient()

	t.Logf("探针开始：api=%s v=%s itemID=%s（商品 ID 由使用者指定，探针不自动挑选）",
		downshelfProbeAPI, downshelfProbeVersion, itemID)

	// referer 是商品详情页地址；上游实现据此推导 Origin，抓包文档亦证实请求由该页面触发。
	referer := "https://www.goofish.com/item?id=" + url.QueryEscape(itemID)

	// outcome、probeErr 保存本次单次请求的原始结果与失败原因。
	outcome, probeErr := downshelfProbeOnce(ctx, client, cookies, itemID, referer)
	if probeErr != nil {
		t.Logf("=== 请求失败（分类）===")
		t.Logf("错误文本（已由协议层脱敏，不含凭证）：%v", probeErr)
		t.Logf("IsRiskVerificationErr=%v IsSessionExpiredErr=%v IsMTopTokenExpiredErr=%v",
			IsRiskVerificationErr(probeErr), IsSessionExpiredErr(probeErr), IsMTopTokenExpiredErr(probeErr))
		// respErr 在 probeErr 属于 MTopResponseError 时给出平台错误分类；只输出种类，不含凭证。
		var respErr *MTopResponseError
		if errors.As(probeErr, &respErr) {
			t.Logf("MTopResponseError.Kind=%s API=%s", respErr.Kind, respErr.API)
		}
		t.Fatalf("探针请求失败；未取得响应结构，请勿据此编码")
	}

	t.Logf("=== 响应结构（已脱敏）===")
	t.Logf("HTTP 状态：%d", outcome.statusCode)
	t.Logf("顶层字段：%s", strings.Join(outcome.topLevelKeys, ", "))
	t.Logf("ret 元素个数：%d", len(outcome.ret))
	// i、r 分别是 ret 元素的下标与平台业务码文本；业务码不是凭证，按原样输出以便核对成功语义。
	for i, r := range outcome.ret {
		t.Logf("  ret[%d]=%q", i, r)
	}
	t.Logf("hasMTopSuccess(ret)=%v", hasMTopSuccess(outcome.ret))
	t.Logf("data 字段：%s", strings.Join(outcome.dataKeys, ", "))
	// key 是 data 对象内的字段名；输出该字段的 JSON 类型与（仅 bool 字段的）取值，用于判定成功边界。
	for _, key := range outcome.dataKeys {
		t.Logf("  data.%s 类型=%s%s", key, outcome.dataKinds[key], outcome.dataBoolText(key))
	}
	if outcome.hasSuccessField {
		t.Logf(">>> data.success 存在且为 bool：%v（这是成功判定的唯一权威字段）", outcome.successValue)
	} else {
		t.Logf(">>> data.success 缺失或非 bool；此时必须按「结果不确定」处理，不得判定成功")
	}
	t.Logf("=== 探针完成；请把以上「响应结构」整段贴回，不要贴 Cookie/Token ===")
}

// downshelfProbeLoadDataKey 从密钥文件读取数据加密主密钥并写入当前进程环境。
//
// 刻意只接受文件路径、不接受明文值：命令行明文会进入 shell 历史与进程列表。
// 未配置该变量时本函数不做任何事，交由 db 层报错，再由调用处给出统一指引。
// 本函数绝不输出密钥值；任何错误信息都只含路径与环境变量名。
func downshelfProbeLoadDataKey() error {
	// keyPath 是使用者给出的密钥文件路径。
	keyPath := strings.TrimSpace(os.Getenv(downshelfProbeDataKeyFileEnv))
	if keyPath == "" {
		return nil
	}
	// raw 是密钥文件的原始字节；仅用于注入进程环境，不写入任何输出。
	raw, readErr := os.ReadFile(keyPath)
	if readErr != nil {
		return fmt.Errorf("读取 %s 失败: %w", downshelfProbeDataKeyFileEnv, readErr)
	}
	// key 是去掉首尾空白后的密钥值；不得出现在日志、错误信息或测试输出中。
	key := strings.TrimSpace(string(raw))
	if key == "" {
		return fmt.Errorf("%s 指向的文件为空", downshelfProbeDataKeyFileEnv)
	}
	// setErr 是把密钥写入进程环境失败的原因。
	if setErr := os.Setenv(downshelfProbeDataKeyEnvName, key); setErr != nil {
		return fmt.Errorf("注入 %s 失败: %w", downshelfProbeDataKeyEnvName, setErr)
	}
	return nil
}

// downshelfProbeOutcome 保存一次下架请求的脱敏响应摘要。
type downshelfProbeOutcome struct {
	// statusCode 是平台返回的 HTTP 状态码。
	statusCode int
	// ret 是平台业务码列表；元素不是凭证，按原样保留以便核对成功语义。
	ret []string
	// topLevelKeys 是响应顶层字段名，按字典序排列。
	topLevelKeys []string
	// dataKeys 是 data 对象内的字段名，按字典序排列。
	dataKeys []string
	// dataKinds 保存 data 各字段的 JSON 类型名。
	dataKinds map[string]string
	// dataBools 保存 data 各 bool 字段的取值；非 bool 字段不记录。
	dataBools map[string]bool
	// hasSuccessField 标记 data.success 是否存在且类型为 bool。
	hasSuccessField bool
	// successValue 是 data.success 的取值；仅在 hasSuccessField 为真时有意义。
	successValue bool
}

// dataBoolText 返回 data 中某个 bool 字段的取值文本；非 bool 字段返回空串。
func (o downshelfProbeOutcome) dataBoolText(key string) string {
	// v、ok 分别是该字段的 bool 取值与「该字段确为 bool」的标记。
	v, ok := o.dataBools[key]
	if !ok {
		return ""
	}
	return fmt.Sprintf(" 值=%v", v)
}

// downshelfProbeOnce 对一件商品发出恰好一次下架请求并返回脱敏响应摘要。
//
// 本函数**刻意不复用 accountTaskRequest**：该函数会把响应包装成业务结果并吞掉原始结构，
// 而本次实测的目的正是确认原始响应形态（尤其是 data.success 是否存在）。
// 签名、请求头与 query 参数按上游实现与第三方抓包文档复刻，以便实测结论可直接用于编码。
//
// 探针不做 Token 重试：一旦 Token 过期或命中风控就立即中止，避免为一次实测发出多次请求。
func downshelfProbeOnce(ctx context.Context, client *ClientImpl, cookiesStr, itemID, referer string) (downshelfProbeOutcome, error) {
	// signingCookies 是参与签名计算的 Cookie 子集；requestCookies 是随请求头发送的完整 Cookie。
	// 两者都由协议层按 referer 与端点推导，探针不自行拼装，避免与生产路径出现偏差。
	signingCookies, requestCookies := mtopRequestCookies(ctx, cookiesStr, referer, downshelfProbeEndpoint)
	// token 是由 signingCookies 推导出的签名令牌；为空说明 Cookie 缺 _m_h5_tk，无法签名。
	token := protocol.SignToken(signingCookies)
	if token == "" {
		return downshelfProbeOutcome{}, &MTopResponseError{Kind: MTopErrorTokenExpired, API: downshelfProbeAPI, Detail: "cookie 缺少 _m_h5_tk"}
	}
	// rawData 是请求体 data 参数的 JSON 文本；marshalErr 是序列化失败原因。
	rawData, marshalErr := json.Marshal(map[string]any{"itemId": itemID})
	if marshalErr != nil {
		return downshelfProbeOutcome{}, marshalErr
	}
	// dataVal 是同时参与签名与请求体拼接的 data 参数原文；两者必须逐字节一致，否则平台验签失败。
	dataVal := string(rawData)
	// t 是签名用的毫秒时间戳；必须与 sign 取自同一次取值，否则平台校验失败。
	t := strconv.FormatInt(time.Now().UnixMilli(), 10)
	// sign 是按 t、token 与 dataVal 计算出的请求签名。
	sign := protocol.GenerateSign(t, token, dataVal)
	// query 是请求的查询参数集合；除 spm 与 log_id 外均按上游实现取值。
	query := url.Values{}
	query.Set("jsv", "2.7.2")
	query.Set("appKey", protocol.SignAppKey)
	query.Set("t", t)
	query.Set("sign", sign)
	query.Set("v", downshelfProbeVersion)
	query.Set("type", "originaljson")
	query.Set("accountSite", "xianyu")
	query.Set("dataType", "json")
	query.Set("timeout", "20000")
	query.Set("api", downshelfProbeAPI)
	query.Set("sessionOption", "AutoLoginOnly")
	// spm 与 log_id 取上游实现值；抓包文档显示真实值与页面会话相关，本探针实测该差异是否触发风控。
	query.Set("spm_cnt", "a21ybx.item.0.0")
	query.Set("spm_pre", "a21ybx.item.0.0")
	query.Set("log_id", "xianyu_item_downshelf")

	// req 是构造好的 POST 请求；reqErr 是构造失败原因。
	req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost,
		downshelfProbeEndpoint+"?"+query.Encode(),
		strings.NewReader("data="+url.QueryEscape(dataVal)))
	if reqErr != nil {
		return downshelfProbeOutcome{}, reqErr
	}
	setCommonHeaders(req, requestCookies)
	req.Header.Set("Referer", referer)
	// parsedReferer 是 referer 的解析结果；parseErr 是解析失败原因。
	// Origin 必须与 referer 同源：抓包文档证实该请求由商品详情页触发，错配可能触发风控。
	if parsedReferer, parseErr := url.Parse(referer); parseErr == nil && parsedReferer.Scheme != "" && parsedReferer.Host != "" {
		req.Header.Set("Origin", parsedReferer.Scheme+"://"+parsedReferer.Host)
	}

	// resp 是平台响应；doErr 是发送失败原因。
	// 刻意复用生产客户端的 HTTP 方法，使本次实测经过账号级节拍器，与未来生产路径同频。
	resp, doErr := client.httpClientWithTimeout(25 * time.Second).Do(req)
	if doErr != nil {
		return downshelfProbeOutcome{}, doErr
	}
	defer resp.Body.Close()

	// raw 是响应体原始字节；readErr 是读取失败原因。
	raw, readErr := readMTopBody(resp)
	if readErr != nil {
		return downshelfProbeOutcome{}, client.mtopResponseFailureWithCause(downshelfProbeAPI, resp.StatusCode, nil, "读取响应失败", readErr)
	}

	// decoded 是只取 ret 与 data 的顶层响应结构；data 故意保留为通用 map，以便输出字段全集。
	var decoded struct {
		Ret  []string       `json:"ret"`
		Data map[string]any `json:"data"`
	}
	// unmarshalErr 是响应体 JSON 解析失败原因。
	if unmarshalErr := json.Unmarshal(raw, &decoded); unmarshalErr != nil {
		return downshelfProbeOutcome{}, client.mtopResponseFailureWithCause(downshelfProbeAPI, resp.StatusCode, nil, "JSON 解析失败", unmarshalErr)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return downshelfProbeOutcome{}, client.mtopResponseFailure(downshelfProbeAPI, resp.StatusCode, decoded.Ret, "HTTP 状态异常")
	}

	// outcome 保存脱敏后的响应摘要。
	outcome := downshelfProbeOutcome{
		statusCode:   resp.StatusCode,
		ret:          decoded.Ret,
		topLevelKeys: downshelfProbeTopLevelKeys(raw),
		dataKeys:     []string{},
		dataKinds:    map[string]string{},
		dataBools:    map[string]bool{},
	}
	// k、v 分别是 data 对象的字段名与已解析的 JSON 值；只记录类型与 bool 取值，不输出字段内容。
	for k, v := range decoded.Data {
		outcome.dataKeys = append(outcome.dataKeys, k)
		// typed 是 v 断言到具体 JSON 类型后的值，仅用于判定类型名。
		switch typed := v.(type) {
		case bool:
			outcome.dataKinds[k] = "bool"
			outcome.dataBools[k] = typed
		case string:
			outcome.dataKinds[k] = "string"
		case float64:
			outcome.dataKinds[k] = "number"
		case []any:
			outcome.dataKinds[k] = "array"
		case map[string]any:
			outcome.dataKinds[k] = "object"
		case nil:
			outcome.dataKinds[k] = "null"
		default:
			outcome.dataKinds[k] = fmt.Sprintf("%T", v)
		}
	}
	sort.Strings(outcome.dataKeys)
	// success、ok 分别是 data.success 的 bool 取值与「该字段确为 bool」的标记；
	// 上游实现要求只有它明确为 true 才算下架成功，仅有 ret 成功不等于商品已下架。
	if success, ok := decoded.Data["success"].(bool); ok {
		outcome.hasSuccessField = true
		outcome.successValue = success
	}
	return outcome, nil
}

// downshelfProbeTopLevelKeys 解析响应体的顶层字段名并按字典序返回；解析失败时返回 nil。
// 只取字段名而不取字段值：字段名用于核对响应形态，字段值可能含商品或会话信息，不得输出。
func downshelfProbeTopLevelKeys(raw []byte) []string {
	// top 保存顶层字段名到原始 JSON 文本的映射；这里只读键，不读值。
	var top map[string]json.RawMessage
	if json.Unmarshal(raw, &top) != nil {
		return nil
	}
	// keys 保存顶层字段名。
	keys := make([]string, 0, len(top))
	// k 是顶层字段名。
	for k := range top {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
