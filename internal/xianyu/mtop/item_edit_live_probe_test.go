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

// 本文件是候选第八批「受控在售改价」的前置验证探针（路线图 §8.2「前置验证：小号双端点实测」）。
//
// 目的：用真实小号确认 mtop.idle.pc.idleitem.editDetail 的真实响应形态，以及
// mtop.idle.pc.idleitem.edit 在售改价的请求字段、响应码与类目限制，为是否立项提供实测依据。
// 本文件不是生产代码：不接入任何业务链路、不写业务表，结论未经实测前不得宣称可用。
//
// 2026-12-26 小号实测已确认的事实（商品 836143955627，懒人沙发，实物类目）：
//   - editDetail 成功返回 50 个字段；itemStatus="0" 表示在售；itemPriceDTO.priceInCent 单位是分。
//   - 布尔字段（如 itemTextDTO.titleDescSeparate）以字符串形态返回，写前必须归一为真 bool。
//   - 另一件虚拟类目商品（1104794589295）返回 FAIL_BIZ_USER_NOT_AUTH::用户非当前宝贝所有者，
//     属商品归属问题，非风控、未触发验证码。
//
// 安全边界（不可放宽）：
//   - 默认跳过，必须同时设置 TEST_XIANYU_LIVE=1 与账号、商品参数才会发出真实请求。
//   - 写阶段必须额外提供与 itemEditProbeWriteConfirm 完全一致的确认口令。
//   - 一次运行最多三次平台请求（读详情 → 写编辑 → 回读详情），无循环、无重试、无批量、无定时重放。
//   - 只对在售（itemStatus="0"）商品发起写请求：编辑请求带发布语义，对已下架商品提交会把它重新上架
//     （外部实测 itemStatus 1→0、quantity 0→1），因此非在售一律拒绝写入。
//   - 多规格商品（itemSkuList 非空）一律拒绝：探针不逐行改 SKU 价格，避免部分改写损坏挂牌。
//   - 写载荷默认回填快照中的全部字段（排除清单见 itemEditProbeExcludedKeys），因为 edit 是全量覆盖语义，
//     漏回填的字段可能被平台清空。
//   - 只输出字段名、类型、布尔值、业务码与白名单内的安全标量；绝不输出 Cookie、Token、sign、t，
//     也不输出商品标题与描述正文（只输出字符数）。

const (
	// itemEditProbeDetailAPI 是 PC 编辑页读取可编辑详情的接口名，作为查询参数 api 的取值。
	itemEditProbeDetailAPI = "mtop.idle.pc.idleitem.editDetail"
	// itemEditProbeEditAPI 是 PC 编辑页提交已有商品修改的接口名，作为查询参数 api 的取值。
	itemEditProbeEditAPI = "mtop.idle.pc.idleitem.edit"
	// itemEditProbeVersion 是两个接口的版本号；端点路径段与查询参数 v 必须与它一致。
	itemEditProbeVersion = "1.0"
	// itemEditProbeDetailEndpoint 是读取可编辑详情的端点地址；只用于本次实测，不作为生产常量。
	itemEditProbeDetailEndpoint = "https://h5api.m.goofish.com/h5/mtop.idle.pc.idleitem.editDetail/1.0/"
	// itemEditProbeEditEndpoint 是提交商品修改的端点地址；只用于本次实测，不作为生产常量。
	itemEditProbeEditEndpoint = "https://h5api.m.goofish.com/h5/mtop.idle.pc.idleitem.edit/1.0/"
	// itemEditProbePublishPagePrefix 是 PC 编辑页地址前缀；Referer 必须是编辑页，Origin 必须由它推导。
	itemEditProbePublishPagePrefix = "https://www.goofish.com/publish?itemId="
	// itemEditProbeOnSaleStatus 是 editDetail 返回的在售状态取值；已下架为 "1"。
	// 外部实测语义：编辑请求带发布语义，回传已下架商品的详情会把它重新上架，故写前必须校验本值。
	itemEditProbeOnSaleStatus = "0"
	// itemEditProbeWriteConfirm 是使用者必须显式给出的写确认口令，防止误改真实挂牌。
	itemEditProbeWriteConfirm = "我确认改写这件在售商品"
	// itemEditProbeTimeout 是单次往返超时，与下架探针保持同一取值。
	itemEditProbeTimeout = 25 * time.Second
	// itemEditProbeDataKeyFileEnv 是数据加密主密钥文件的路径环境变量；凭证在库内静态加密，读取前必须注入。
	itemEditProbeDataKeyFileEnv = "TEST_XIANYU_DATA_KEY_FILE"
	// itemEditProbeDataKeyEnvName 是 db 层读取的密钥环境变量名；探针只负责把文件内容注入它。
	itemEditProbeDataKeyEnvName = "XIANYU_DATA_KEY"
	// itemEditProbeNewPriceEnv 是可选的新价格（单位：分）环境变量；留空表示用当前价原值重提（no-op）。
	itemEditProbeNewPriceEnv = "TEST_XIANYU_EDIT_NEW_PRICE_CENTS"
	// itemEditProbeSourceIDEnv 是可选的 sourceId 覆盖环境变量。
	// 已知两种实现取值不一致：上游（真机验证过全流程）用 itemId，goofish-cli 用 pcMainPublish；实测时按需覆盖。
	itemEditProbeSourceIDEnv = "TEST_XIANYU_EDIT_SOURCE_ID"
	// itemEditProbeFingerprintMaxDepth 是形状指纹的最大递归深度；取值以覆盖两层嵌套对象（如运费与服务承诺）。
	itemEditProbeFingerprintMaxDepth = 3
	// itemEditProbeFingerprintMaxItems 是形状指纹对单个数组最多展开的元素数；超出部分只记长度。
	itemEditProbeFingerprintMaxItems = 3
)

// itemEditProbeExcludedKeys 是不允许回填到 edit 载荷的 editDetail 字段名。
//
// 2026-12-26 小号实测（商品 836143955627）证实 editDetail 返回 50 个字段，远多于早期调研的白名单（29 个）；
// 而 edit 是全量覆盖语义，漏回填的字段可能被平台清空（图片、属性、标签、发货信息等）。
// 因此改为「排除清单」模式：默认回填快照中的全部字段，只排除下列字段，避免平台新增字段时再次遗漏。
var itemEditProbeExcludedKeys = map[string]string{
	// redirectUrl 与 jumpUrl 是编辑页的跳转地址，属于运行时页面信息，不是商品属性。
	"redirectUrl": "编辑页跳转地址，非商品属性",
	"jumpUrl":     "编辑页跳转地址，非商品属性",
	// uniqueCode 由探针按提交时刻重新生成，回填快照值会与平台幂等校验冲突。
	"uniqueCode": "探针每次提交重新生成",
}

// itemEditProbeKnownUnbackedKeys 是本仓库调研过、但本次小号实测未出现在响应里的字段名。
// 它们不影响回填（快照里不存在就跳过），仅用于在输出里提示「白名单字段未命中」以便核对平台差异。
var itemEditProbeKnownUnbackedKeys = []string{"asyncSecurityInfo", "baseParams", "bizcode", "bucketId",
	"errorTipsMsg", "itemGroupDTO", "itemProperties", "itemSkuList", "propertyImageList", "scene", "topics",
	"yhbItemInfoDTO"}

// itemEditProbeSafeTopScalars 是允许原样输出的顶层标量字段名：它们是平台状态枚举、计数或场景标识，
// 不含凭证，也不含商品标题与描述正文。
var itemEditProbeSafeTopScalars = []string{"itemStatus", "quantity", "simpleItem", "canBargain",
	"supportBargainPrice", "itemTypeStr", "bizcode", "scene", "bucketId"}

// itemEditProbeSafePriceScalars 是 itemPriceDTO 内允许原样输出的字段名：价格是使用者自己的挂牌信息，
// 改价是否生效必须可见，因此不算敏感信息。
var itemEditProbeSafePriceScalars = []string{"priceInCent", "origPriceInCent", "defaultPrice"}

// itemEditProbeSafeCatScalars 是 itemCatDTO 内允许原样输出的字段名：类目用于判断平台是否支持网页端编辑。
var itemEditProbeSafeCatScalars = []string{"catId", "channelCatId", "catName"}

// itemEditProbeCallSpec 描述一次探针请求的端点、来源参数与载荷。
type itemEditProbeCallSpec struct {
	// endpoint 是本次请求的完整端点地址。
	endpoint string
	// api 是 MTOP 网关注册的接口名，作为查询参数 api 的取值。
	api string
	// spmCnt、spmPre 是来源位点参数；真实取值与页面会话相关，本探针按已知实现取值并实测其是否触发风控。
	spmCnt string
	spmPre string
	// logID 是日志追踪参数，用于在平台侧区分该接口的调用来源。
	logID string
	// referer 是触发该请求的页面地址；Origin 必须由它推导，否则来源与真实触发页不一致。
	referer string
	// payload 是本次请求的 data 参数对象；它同时参与签名与请求体拼接，必须逐字节一致。
	payload map[string]any
}

// itemEditProbeLoadDataKey 从密钥文件读取数据加密主密钥并写入当前进程环境。
//
// 刻意只接受文件路径、不接受明文值：命令行明文会进入 shell 历史与进程列表。
// 未配置该变量时本函数不做任何事，交由 db 层报错，再由调用处给出统一指引。
// 本函数绝不输出密钥值；任何错误信息都只含路径与环境变量名。
func itemEditProbeLoadDataKey() error {
	// keyPath 是使用者给出的密钥文件路径。
	keyPath := strings.TrimSpace(os.Getenv(itemEditProbeDataKeyFileEnv))
	if keyPath == "" {
		return nil
	}
	// raw 是密钥文件的原始字节；仅用于注入进程环境，不写入任何输出。
	raw, readErr := os.ReadFile(keyPath)
	if readErr != nil {
		return fmt.Errorf("读取 %s 失败: %w", itemEditProbeDataKeyFileEnv, readErr)
	}
	// key 是去掉首尾空白后的密钥值；不得出现在日志、错误信息或测试输出中。
	key := strings.TrimSpace(string(raw))
	if key == "" {
		return fmt.Errorf("%s 指向的文件为空", itemEditProbeDataKeyFileEnv)
	}
	// setErr 是把密钥写入进程环境失败的原因。
	if setErr := os.Setenv(itemEditProbeDataKeyEnvName, key); setErr != nil {
		return fmt.Errorf("注入 %s 失败: %w", itemEditProbeDataKeyEnvName, setErr)
	}
	return nil
}

// itemEditProbeOpenAccount 打开本机数据库并读取指定账号的明文凭证。
//
// 返回值依次为明文凭证、释放函数与失败原因；凭证只允许在本进程内存中使用，
// 禁止写入日志、错误信息或任何输出。释放函数负责关闭数据库句柄。
func itemEditProbeOpenAccount(ctx context.Context, dbURL, accountID string) (string, func(), error) {
	// keyErr 是准备数据加密主密钥失败的原因；必须在打开数据库读取凭证之前完成注入。
	if keyErr := itemEditProbeLoadDataKey(); keyErr != nil {
		return "", nil, fmt.Errorf("准备数据加密主密钥失败: %w", keyErr)
	}
	// database 是已打开的数据库句柄；dialect 是由 dbURL 推导出的方言；err 是打开失败原因。
	// 探针只读取该账号的凭证，不写入任何业务表；但 db.Open 会执行一次幂等迁移，与服务启动一致。
	database, dialect, err := db.Open(ctx, dbURL)
	if err != nil {
		return "", nil, fmt.Errorf("open test database: %w", err)
	}
	// release 关闭数据库句柄；探针不写业务表，因此无需回滚任何事务。
	release := func() { _ = database.Close() }
	// store 提供按账号读取凭证的最小仓储入口；探针只用到 Cookies.GetValue 一个方法。
	store := db.NewStore(database, dialect)
	// cookies 是该账号的明文凭证；只在本进程内存中使用，禁止写入日志、错误信息或任何输出。
	cookies, err := store.Cookies.GetValue(ctx, accountID)
	if err != nil {
		release()
		return "", nil, fmt.Errorf("读取账号凭证失败：%v；若提示 %s 未配置或解密失败，"+
			"请把 %s 指向数据库同目录下的 data-key 文件；不要把密钥明文写在命令行（会进入 shell 历史与进程列表）",
			err, itemEditProbeDataKeyEnvName, itemEditProbeDataKeyFileEnv)
	}
	return cookies, release, nil
}

// itemEditProbeKindOf 返回一个已解析 JSON 值的类型名；只暴露结构，不暴露取值。
func itemEditProbeKindOf(value any) string {
	// typed 是 value 断言到具体 JSON 类型后的值，仅用于判定类型名。
	switch typed := value.(type) {
	case bool:
		return "bool"
	case string:
		return "string"
	case float64:
		return "number"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	case nil:
		return "null"
	default:
		return fmt.Sprintf("%T", typed)
	}
}

// itemEditProbeBoolText 返回布尔取值的文本；非布尔值返回空串，避免把内容当类型输出。
func itemEditProbeBoolText(value any) string {
	// flag、ok 分别是该值的布尔取值与「该值确为 bool」的标记。
	flag, ok := value.(bool)
	if !ok {
		return ""
	}
	return fmt.Sprintf(" 值=%v", flag)
}

// itemEditProbeLikeType 按原值的 JSON 类型写入文本：原值是字符串（editDetail 的常见形态）就写字符串，
// 否则写整数。平台对同一字段的类型要求未实测，保留原类型可降低被拒绝的概率。
func itemEditProbeLikeType(original any, text string) any {
	// isText 表示原值是否为字符串类型。
	if _, isText := original.(string); isText {
		return text
	}
	// number、convErr 是把文本转成整数的结果与转换失败原因；转换失败时退回字符串，交由平台判定。
	number, convErr := strconv.ParseInt(text, 10, 64)
	if convErr != nil {
		return text
	}
	return number
}

// itemEditProbeClone 通过 JSON 往返深拷贝一个值，避免回填时改动 editDetail 快照原文。
func itemEditProbeClone(value any) (any, error) {
	// raw 是序列化后的字节；marshalErr 是序列化失败原因。
	raw, marshalErr := json.Marshal(value)
	if marshalErr != nil {
		return nil, marshalErr
	}
	// out 是反序列化得到的独立副本。
	var out any
	// unmarshalErr 是反序列化失败原因；失败时不得返回半成品副本。
	if unmarshalErr := json.Unmarshal(raw, &out); unmarshalErr != nil {
		return nil, unmarshalErr
	}
	return out, nil
}

// itemEditProbeBoolLike 把布尔或字符串形式的布尔值规范为 bool，其他类型原样返回。
// PC 编辑页提交时这些字段是真正的布尔值；原样回传字符串形态可能被平台拒绝或改变语义。
func itemEditProbeBoolLike(value any) any {
	// typed 是类型归一后的字段值。
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		return strings.EqualFold(strings.TrimSpace(typed), "true")
	default:
		return value
	}
}

// itemEditProbeNormalizeBooleans 把载荷中以字符串表示的布尔字段转为真正的布尔值，与 PC 编辑页提交一致。
// 其中 itemTextDTO.titleDescSeparate 必须保持布尔值：全量覆盖时若类型不对，已填标题可能被描述顶替。
func itemEditProbeNormalizeBooleans(payload map[string]any) {
	// fee 是运费相关的字段值。
	if fee := mapFromAny(payload["itemPostFeeDTO"]); fee != nil {
		// key 是需要标准化的运费布尔字段名。
		for _, key := range []string{"canFreeShipping", "supportFreight", "onlyTakeSelf"} {
			// value、exists 是该字段的原值与存在标记。
			if value, exists := fee[key]; exists {
				fee[key] = itemEditProbeBoolLike(value)
			}
		}
	}
	// text 是标题描述节点。
	if text := mapFromAny(payload["itemTextDTO"]); text != nil {
		// value、exists 是平台返回的分离标志及其存在标记；缺失时不凭空补值。
		if value, exists := text["titleDescSeparate"]; exists {
			text["titleDescSeparate"] = itemEditProbeBoolLike(value)
		}
	}
	// protocols 是服务承诺列表，每项的 enable 需要是布尔值。
	protocols, _ := payload["userRightsProtocols"].([]any)
	// protocol 是当前服务承诺项。
	for _, protocol := range protocols {
		// fields 是该承诺项的对象形式。
		if fields := mapFromAny(protocol); fields != nil {
			// value、exists 是该承诺项的启用标志及其存在标记。
			if value, exists := fields["enable"]; exists {
				fields["enable"] = itemEditProbeBoolLike(value)
			}
		}
	}
}

// itemEditProbeBuildPayload 以 editDetail 快照为底生成全量覆盖载荷，只改价格字段。
//
// 返回值依次为载荷、实际写入的价格文本（分）与失败原因。
// newPriceCents 为空表示用快照当前价原值重提（no-op），用于在不改变挂牌经济性的前提下验证写契约。
func itemEditProbeBuildPayload(detail map[string]any, itemID, newPriceCents, sourceID string) (map[string]any, string, error) {
	// payload 是回填后的载荷；深拷贝避免修改快照原文。
	payload := map[string]any{}
	// keys 保存排序后的快照字段名，保证回填顺序与日志输出稳定可复现。
	keys := make([]string, 0, len(detail))
	// name 是当前遍历到的快照字段名。
	for name := range detail {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	// key 是当前回填的字段名。
	for _, key := range keys {
		// reason 是该字段被排除回填的原因；非空表示本字段不得进入写载荷。
		if reason := itemEditProbeExcludedKeys[key]; reason != "" {
			continue
		}
		// value 是快照中该字段的原值。
		value := detail[key]
		// cloned 是深拷贝后的字段值；cloneErr 是拷贝失败原因。
		cloned, cloneErr := itemEditProbeClone(value)
		if cloneErr != nil {
			return nil, "", fmt.Errorf("深拷贝编辑详情字段 %s 失败: %w", key, cloneErr)
		}
		payload[key] = cloned
	}
	payload["itemId"] = itemID
	payload["sourceId"] = sourceID
	// uniqueCode 是每次提交的唯一标识；上游真机验证过原值重提仅该字段变化。
	payload["uniqueCode"] = strconv.FormatInt(time.Now().UnixMicro(), 10)
	payload["bizcode"] = "pcMainPublish"
	payload["publishScene"] = "pcMainPublish"
	// itemTypeStr 缺失时按上游实现补 "b"；已存在时不覆盖平台返回值。
	if _, exists := payload["itemTypeStr"]; !exists {
		payload["itemTypeStr"] = "b"
	}
	itemEditProbeNormalizeBooleans(payload)

	// price 是载荷里的价格节点；缺失说明该商品无法安全改价。
	price := mapFromAny(payload["itemPriceDTO"])
	if price == nil {
		return nil, "", errors.New("editDetail 未返回 itemPriceDTO，无法构造改价载荷")
	}
	// original 是平台返回的当前售价原文；missing 表示该字段缺失。
	original, exists := price["priceInCent"]
	if !exists {
		return nil, "", errors.New("editDetail 的 itemPriceDTO 缺少 priceInCent，无法确认改价基线")
	}
	// target 是本次要写入的价格文本：留空则沿用平台当前值做 no-op 重提。
	target := strings.TrimSpace(newPriceCents)
	if target == "" {
		target = mtopString(original)
	}
	// parsed 是把目标价格转成整数后的值；convErr 是转换失败原因。
	parsed, convErr := strconv.ParseInt(target, 10, 64)
	if convErr != nil || parsed <= 0 {
		return nil, "", fmt.Errorf("目标价格 %q 必须是不小于 1 的整数（单位：分）", target)
	}
	price["priceInCent"] = itemEditProbeLikeType(original, target)
	return payload, target, nil
}

// itemEditProbeCall 发出恰好一次已签名的 MTOP 请求并返回 HTTP 状态码与完整顶层解析结果。
//
// 本函数刻意不做成功判定与 Token 重试：探针的目的是观察原始响应形态（含 ret 业务码），
// 一旦 Token 过期或命中风控就立即中止，避免为一次实测发出多次请求。
// 返回值依次为 HTTP 状态码、顶层解析结果与失败原因；失败原因已由协议层脱敏，不含凭证。
func itemEditProbeCall(ctx context.Context, client *ClientImpl, cookiesStr string, spec itemEditProbeCallSpec) (int, map[string]any, error) {
	// signingCookies 是参与签名计算的 Cookie 子集；requestCookies 是随请求头发送的完整 Cookie。
	// 两者都由协议层按 referer 与端点推导，探针不自行拼装，避免与生产路径出现偏差。
	signingCookies, requestCookies := mtopRequestCookies(ctx, cookiesStr, spec.referer, spec.endpoint)
	// token 是由 signingCookies 推导出的签名令牌；为空说明 Cookie 缺 _m_h5_tk，无法签名。
	token := protocol.SignToken(signingCookies)
	if token == "" {
		return 0, nil, &MTopResponseError{Kind: MTopErrorTokenExpired, API: spec.api, Detail: "cookie 缺少 _m_h5_tk"}
	}
	// rawData 是请求体 data 参数的 JSON 文本；marshalErr 是序列化失败原因。
	rawData, marshalErr := json.Marshal(spec.payload)
	if marshalErr != nil {
		return 0, nil, marshalErr
	}
	// dataValue 是同时参与签名与请求体拼接的 data 参数原文；两者必须逐字节一致，否则平台验签失败。
	dataValue := string(rawData)
	// timestamp 是签名用的毫秒时间戳；必须与 sign 取自同一次取值，否则平台校验失败。
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	// signature 是按时间戳、令牌与正文计算出的请求签名，禁止回显。
	signature := protocol.GenerateSign(timestamp, token, dataValue)
	// query 是 MTOP H5 网关要求的查询参数。
	query := url.Values{}
	query.Set("jsv", "2.7.2")
	query.Set("appKey", protocol.SignAppKey)
	query.Set("t", timestamp)
	query.Set("sign", signature)
	query.Set("v", itemEditProbeVersion)
	query.Set("type", "originaljson")
	query.Set("accountSite", "xianyu")
	query.Set("dataType", "json")
	query.Set("timeout", "20000")
	query.Set("api", spec.api)
	query.Set("sessionOption", "AutoLoginOnly")
	query.Set("spm_cnt", spec.spmCnt)
	query.Set("spm_pre", spec.spmPre)
	query.Set("log_id", spec.logID)

	// request 是构造好的 POST 请求；requestErr 是构造失败原因。
	request, requestErr := http.NewRequestWithContext(ctx, http.MethodPost,
		spec.endpoint+"?"+query.Encode(), strings.NewReader("data="+url.QueryEscape(dataValue)))
	if requestErr != nil {
		return 0, nil, requestErr
	}
	setCommonHeaders(request, requestCookies)
	request.Header.Set("Referer", spec.referer)
	// parsedReferer 是 referer 的解析结果；parseErr 是解析失败原因。
	// Origin 必须与 referer 同源：抓包证实该请求由编辑页触发，错配可能触发风控。
	if parsedReferer, parseErr := url.Parse(spec.referer); parseErr == nil && parsedReferer.Scheme != "" && parsedReferer.Host != "" {
		request.Header.Set("Origin", parsedReferer.Scheme+"://"+parsedReferer.Host)
	}

	// response 是平台响应；doErr 是发送失败原因。
	// 刻意复用生产客户端的 HTTP 方法，使本次实测经过账号级节拍器，与未来生产路径同频。
	response, doErr := client.httpClientWithTimeout(itemEditProbeTimeout).Do(request)
	if doErr != nil {
		return 0, nil, doErr
	}
	defer response.Body.Close()

	// raw 是响应体原始字节；readErr 是读取失败原因。
	raw, readErr := readMTopBody(response)
	if readErr != nil {
		return response.StatusCode, nil, client.mtopResponseFailureWithCause(spec.api, response.StatusCode, nil, "读取响应失败", readErr)
	}
	// decoded 是完整顶层解析结果；探针需要字段全集，因此不做最小结构裁剪。
	var decoded map[string]any
	// unmarshalErr 是响应体 JSON 解析失败原因。
	if unmarshalErr := json.Unmarshal(raw, &decoded); unmarshalErr != nil {
		return response.StatusCode, nil, client.mtopResponseFailureWithCause(spec.api, response.StatusCode, nil, "JSON 解析失败", unmarshalErr)
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return response.StatusCode, decoded, client.mtopResponseFailure(spec.api, response.StatusCode, retFromDecoded(decoded), "HTTP 状态异常")
	}
	return response.StatusCode, decoded, nil
}

// itemEditProbePrintEnvelope 输出响应信封：HTTP 状态、顶层字段名与 ret 业务码列表。
// ret 是平台业务码而非凭证，按原样输出以便核对成功语义与类目限制。
func itemEditProbePrintEnvelope(t *testing.T, label string, statusCode int, decoded map[string]any) {
	t.Helper()
	// keys 保存排序后的顶层字段名，保证多次运行输出顺序稳定、便于与抓包逐项比对。
	keys := make([]string, 0, len(decoded))
	// name 是当前遍历到的顶层字段名。
	for name := range decoded {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	t.Logf("=== %s ===", label)
	t.Logf("HTTP 状态：%d", statusCode)
	t.Logf("顶层字段：%s", strings.Join(keys, ", "))
	// ret 是平台业务返回码列表；index、line 分别是元素下标与业务码文本。
	for index, line := range retFromDecoded(decoded) {
		t.Logf("  ret[%d]=%q", index, line)
	}
}

// itemEditProbePrintData 输出 data 对象的字段名、JSON 类型与布尔取值，并原样输出白名单内的安全标量。
func itemEditProbePrintData(t *testing.T, label string, data map[string]any) {
	t.Helper()
	// keys 保存排序后的字段名。
	keys := make([]string, 0, len(data))
	// name 是当前遍历到的字段名。
	for name := range data {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	t.Logf("%s data 字段数=%d：%s", label, len(keys), strings.Join(keys, ", "))
	// name 是当前遍历到的字段名。
	for _, name := range keys {
		// value 是该字段已解析的 JSON 值；只输出类型与布尔取值，不输出字段内容。
		value := data[name]
		t.Logf("  data.%s 类型=%s%s", name, itemEditProbeKindOf(value), itemEditProbeBoolText(value))
	}
	// field 是安全标量白名单中的字段名。
	for _, field := range itemEditProbeSafeTopScalars {
		// value、exists 分别是该字段在 data 里的取值与存在标记。
		if value, exists := data[field]; exists {
			t.Logf("  data.%s=%v", field, value)
		}
	}
	// skuRows 是规格行列表；只输出行数，用于判定单规格或多规格。
	if skuRows, isList := data["itemSkuList"].([]any); isList {
		t.Logf("  data.itemSkuList 行数=%d（>0 表示多规格，探针拒绝写入）", len(skuRows))
	}
}

// itemEditProbePrintNested 输出 itemPriceDTO 与 itemCatDTO 的字段名、类型与白名单标量取值。
// 价格与类目是判断「改价是否生效」「平台是否支持网页端编辑」的关键，必须可见。
func itemEditProbePrintNested(t *testing.T, data map[string]any) {
	t.Helper()
	// price 是价格节点，用于核对改价是否生效。
	price := mapFromAny(data["itemPriceDTO"])
	// cat 是类目节点，用于判断平台是否支持网页端编辑。
	cat := mapFromAny(data["itemCatDTO"])
	// text 是标题描述节点；探针只读取长度，不输出正文。
	text := mapFromAny(data["itemTextDTO"])
	if price != nil {
		// names 保存排序后的价格字段名。
		names := make([]string, 0, len(price))
		// name 是当前遍历到的价格字段名。
		for name := range price {
			names = append(names, name)
		}
		sort.Strings(names)
		t.Logf("  itemPriceDTO 字段：%s", strings.Join(names, ", "))
		// field 是价格白名单字段名。
		for _, field := range itemEditProbeSafePriceScalars {
			// value、exists 分别是该价格字段的取值与存在标记。
			if value, exists := price[field]; exists {
				t.Logf("    itemPriceDTO.%s=%v", field, value)
			}
		}
	}
	if cat != nil {
		// field 是类目白名单字段名。
		for _, field := range itemEditProbeSafeCatScalars {
			// value、exists 分别是该类目字段的取值与存在标记。
			if value, exists := cat[field]; exists {
				t.Logf("    itemCatDTO.%s=%v", field, value)
			}
		}
	}
	if text != nil {
		// separate 是平台返回的标题与描述分离标志原值。
		separate := text["titleDescSeparate"]
		// titleRunes 是标题字符数；只输出长度，绝不输出正文。
		titleRunes := len([]rune(mtopString(text["title"])))
		// descRunes 是描述字符数；只输出长度，绝不输出正文。
		descRunes := len([]rune(mtopString(text["desc"])))
		t.Logf("    itemTextDTO.titleDescSeparate=%v（类型=%s）", separate, itemEditProbeKindOf(separate))
		t.Logf("    itemTextDTO.title 字符数=%d；desc 字符数=%d（正文不输出）", titleRunes, descRunes)
	}
}

// itemEditProbeShapeFingerprint 把快照压成「字段路径→形状」的指纹，用于写前写后逐项比对。
//
// 形状只记录 JSON 类型与容器长度（数组元素数、对象字段数），不记录任何字段取值，
// 因此既能暴露图片被清空、发货信息字段丢失这类静默损毁，也不会泄露商品正文或凭证。
func itemEditProbeShapeFingerprint(data map[string]any) map[string]string {
	// shape 保存每个字段路径到形状描述的映射；key 是从根出发的点分路径。
	shape := map[string]string{}
	// walk 递归记录一个值的形状；path 是当前节点路径，depth 是剩余递归深度。
	var walk func(path string, value any, depth int)
	walk = func(path string, value any, depth int) {
		// typed 是当前值按 JSON 类型断言后的结果；仅用于分派形状记录方式，不向外透出取值。
		switch typed := value.(type) {
		case map[string]any:
			shape[path] = fmt.Sprintf("object(%d)", len(typed))
			// childName 是该对象的子字段名。
			for childName, childValue := range typed {
				walk(path+"."+childName, childValue, depth-1)
			}
		case []any:
			shape[path] = fmt.Sprintf("array(%d)", len(typed))
			// index 是数组元素下标；只记录前几个，避免大数组把日志撑爆。
			for index, childValue := range typed {
				if index >= itemEditProbeFingerprintMaxItems {
					break
				}
				walk(fmt.Sprintf("%s[%d]", path, index), childValue, depth-1)
			}
		default:
			shape[path] = itemEditProbeKindOf(value)
		}
	}
	// name 是快照顶层字段名。
	for name, value := range data {
		walk(name, value, itemEditProbeFingerprintMaxDepth)
	}
	return shape
}

// itemEditProbeDiffShapes 比对两份形状指纹，返回「路径→（写前形状，写后形状）」的差异表。
//
// 差异表按路径排序后逐行输出；返回值仅用于日志与断言，不参与任何平台请求。
func itemEditProbeDiffShapes(before, after map[string]string) []string {
	// paths 保存两份指纹中出现过的全部路径。
	paths := make([]string, 0, len(before)+len(after))
	// seen 用于去重，避免同一路径被记录两次。
	seen := map[string]bool{}
	// path 是当前遍历到的路径。
	for path := range before {
		if !seen[path] {
			seen[path] = true
			paths = append(paths, path)
		}
	}
	// path 是写后指纹中出现的路径；与写前重合的路径已由 seen 去重。
	for path := range after {
		if !seen[path] {
			seen[path] = true
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	// diffs 保存排序后的差异行。
	diffs := make([]string, 0, len(paths))
	// path 是当前比对的路径。
	for _, path := range paths {
		// beforeShape、hasBefore 分别是写前的形状与存在标记；缺失时用占位符标记。
		beforeShape, hasBefore := before[path]
		// afterShape、hasAfter 分别是写后的形状与存在标记；缺失时用占位符标记。
		afterShape, hasAfter := after[path]
		if hasBefore && hasAfter && beforeShape == afterShape {
			continue
		}
		diffs = append(diffs, fmt.Sprintf("%s：%s -> %s", path,
			itemEditProbeShapeLabel(beforeShape, hasBefore), itemEditProbeShapeLabel(afterShape, hasAfter)))
	}
	return diffs
}

// itemEditProbeShapeLabel 把形状与存在标记渲染成可读文本；缺失形状用「缺失」标记。
func itemEditProbeShapeLabel(shape string, exists bool) string {
	if !exists {
		return "缺失"
	}
	return shape
}

// itemEditProbeFetchDetail 读取一次商品编辑详情并输出脱敏结构。
//
// 返回值依次为 data 对象、失败原因；失败时调用方必须中止，不得继续写入。
func itemEditProbeFetchDetail(ctx context.Context, t *testing.T, client *ClientImpl, cookiesStr, itemID, label string) (map[string]any, error) {
	t.Helper()
	// referer 是触发该请求的编辑页地址。
	referer := itemEditProbePublishPagePrefix + url.QueryEscape(itemID)
	// statusCode、decoded、callErr 分别是 HTTP 状态码、顶层解析结果与失败原因。
	statusCode, decoded, callErr := itemEditProbeCall(ctx, client, cookiesStr, itemEditProbeCallSpec{
		endpoint: itemEditProbeDetailEndpoint,
		api:      itemEditProbeDetailAPI,
		spmCnt:   "a21ybx.item.0.0",
		spmPre:   "a21ybx.item.0.0",
		logID:    "xianyu_item_edit_detail",
		referer:  referer,
		payload:  map[string]any{"itemId": itemID},
	})
	if callErr != nil {
		itemEditProbeLogError(t, itemEditProbeDetailAPI, callErr)
		return nil, callErr
	}
	itemEditProbePrintEnvelope(t, label, statusCode, decoded)
	// data 是 editDetail 的业务数据。
	data := mapFromAny(decoded["data"])
	if data == nil {
		t.Errorf("%s 未返回 data 对象；不得据此编码", itemEditProbeDetailAPI)
		return nil, fmt.Errorf("%s 未返回 data 对象", itemEditProbeDetailAPI)
	}
	itemEditProbePrintData(t, label, data)
	itemEditProbePrintNested(t, data)
	// ret 是平台业务返回码列表；不含成功标记时按统一规则分类，风控与会话失效不能被吞掉。
	if ret := retFromDecoded(decoded); !hasMTopSuccess(ret) {
		// failure 是按统一规则分类后的失败原因，用于日志与返回值。
		failure := client.mtopResponseFailure(itemEditProbeDetailAPI, http.StatusOK, ret, "平台 ret 未包含 SUCCESS")
		itemEditProbeLogError(t, itemEditProbeDetailAPI, failure)
		return nil, failure
	}
	return data, nil
}

// itemEditProbeLogError 输出失败分类与错误文本；只输出种类与已脱敏文本，不含凭证。
func itemEditProbeLogError(t *testing.T, api string, err error) {
	t.Helper()
	t.Logf("=== %s 请求失败（分类）===", api)
	t.Logf("错误文本（已由协议层脱敏，不含凭证）：%v", err)
	t.Logf("IsRiskVerificationErr=%v IsSessionExpiredErr=%v IsMTopTokenExpiredErr=%v",
		IsRiskVerificationErr(err), IsSessionExpiredErr(err), IsMTopTokenExpiredErr(err))
	// respErr 在 err 属于 MTopResponseError 时给出平台错误分类；只输出种类，不含凭证。
	var respErr *MTopResponseError
	if errors.As(err, &respErr) {
		t.Logf("MTopResponseError.Kind=%s API=%s", respErr.Kind, respErr.API)
	}
}

// itemEditProbeRequireCommon 校验探针的公共参数并返回数据库地址、账号标识与商品标识。
// 校验失败时直接终止测试，不发出任何平台请求。
func itemEditProbeRequireCommon(t *testing.T) (string, string, string) {
	t.Helper()
	if os.Getenv("TEST_XIANYU_LIVE") != "1" {
		t.Skip("set TEST_XIANYU_LIVE=1 to run against a real account")
	}
	// dbURL 是本机数据库地址；探针只读取该账号的凭证，不写任何业务表。
	dbURL := strings.TrimSpace(os.Getenv("TEST_XIANYU_DB_URL"))
	// accountID 是已扫码登录的账号标识。
	accountID := strings.TrimSpace(os.Getenv("TEST_XIANYU_ACCOUNT_ID"))
	// itemID 是本次要探测的商品 ID；必须由使用者显式给出，探针绝不自动挑选商品。
	itemID := strings.TrimSpace(os.Getenv("TEST_XIANYU_ITEM_ID"))
	if dbURL == "" || accountID == "" || itemID == "" {
		t.Fatal("TEST_XIANYU_DB_URL、TEST_XIANYU_ACCOUNT_ID 与 TEST_XIANYU_ITEM_ID 均必须提供")
	}
	return dbURL, accountID, itemID
}

// TestLiveItemEditDetailProbe 是只读探针：对一件商品发出恰好一次 editDetail 请求，确认真实响应形态。
//
// 本测试不写任何平台数据，因此不需要写确认口令；它是写探针的前置步骤。
//
// 环境变量：TEST_XIANYU_LIVE=1、TEST_XIANYU_DB_URL、TEST_XIANYU_ACCOUNT_ID、
// TEST_XIANYU_ITEM_ID、TEST_XIANYU_DATA_KEY_FILE（凭证已加密时必须提供）。
func TestLiveItemEditDetailProbe(t *testing.T) {
	// dbURL、accountID、itemID 是经公共校验后的数据库地址、账号标识与商品标识。
	dbURL, accountID, itemID := itemEditProbeRequireCommon(t)
	// ctx 是本次实测的上下文；两分钟上限同时覆盖账号级节拍器排队与单次 HTTP 往返。
	// cancel 用于测试结束时释放 ctx，避免计时器与连接泄漏。
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	// cookies 是该账号的明文凭证；release 负责关闭数据库句柄；openErr 是读取失败原因。
	cookies, release, openErr := itemEditProbeOpenAccount(ctx, dbURL, accountID)
	if openErr != nil {
		t.Fatalf("%v", openErr)
	}
	defer release()
	// client 是走默认账号级节拍器的生产客户端，保证本次实测与未来生产路径同频。
	client := NewClient()
	t.Logf("只读探针开始：api=%s v=%s itemID=%s（商品 ID 由使用者指定，探针不自动挑选）",
		itemEditProbeDetailAPI, itemEditProbeVersion, itemID)
	// data 是 editDetail 的业务数据；detailErr 是失败原因。
	data, detailErr := itemEditProbeFetchDetail(ctx, t, client, cookies, itemID, "editDetail 响应结构（已脱敏）")
	if detailErr != nil {
		t.Fatalf("只读探针失败；未取得响应结构，请勿据此编码")
	}
	// status 是平台原样返回的商品状态文本；onSale 表示是否在售。
	status := mtopString(data["itemStatus"])
	t.Logf(">>> itemStatus=%q（在售=%v；已下架为 %q）", status, status == itemEditProbeOnSaleStatus, "1")
	t.Logf("=== 只读探针完成；请把以上「响应结构」整段贴回，不要贴 Cookie/Token ===")
}

// TestLiveItemEditWriteProbe 是写探针：读详情 → 校验在售与单规格 → 提交一次改价 → 回读确认。
//
// 一次运行最多三次平台请求（读详情 → 写编辑 → 回读详情），无循环、无重试、无批量。
// 默认用当前价原值重提（no-op），不改变挂牌经济性；设置 TEST_XIANYU_EDIT_NEW_PRICE_CENTS 才真正改价。
//
// 环境变量：只读探针的全部变量，外加
//   - TEST_XIANYU_EDIT_CONFIRM：必须等于 itemEditProbeWriteConfirm。
//   - TEST_XIANYU_EDIT_NEW_PRICE_CENTS：可选，新价格（分）；留空表示同价 no-op 重提。
//   - TEST_XIANYU_EDIT_SOURCE_ID：可选，覆盖 sourceId（itemId 或 pcMainPublish）。
func TestLiveItemEditWriteProbe(t *testing.T) {
	// dbURL、accountID、itemID 是经公共校验后的数据库地址、账号标识与商品标识。
	dbURL, accountID, itemID := itemEditProbeRequireCommon(t)
	// confirm 是使用者手打的写确认口令。
	confirm := os.Getenv("TEST_XIANYU_EDIT_CONFIRM")
	if confirm != itemEditProbeWriteConfirm {
		t.Fatalf("必须把 TEST_XIANYU_EDIT_CONFIRM 设为 %q 才会发出真实编辑请求", itemEditProbeWriteConfirm)
	}
	// ctx 是本次实测的上下文；两分钟上限覆盖节拍器排队与最多三次往返。
	// cancel 用于测试结束时释放 ctx，避免计时器与连接泄漏。
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	// cookies 是该账号的明文凭证；release 负责关闭数据库句柄；openErr 是读取失败原因。
	cookies, release, openErr := itemEditProbeOpenAccount(ctx, dbURL, accountID)
	if openErr != nil {
		t.Fatalf("%v", openErr)
	}
	defer release()
	// client 是走默认账号级节拍器的生产客户端，保证本次实测与未来生产路径同频。
	client := NewClient()

	// detail 是提交前读取的最新快照；detailErr 是读取失败原因。
	detail, detailErr := itemEditProbeFetchDetail(ctx, t, client, cookies, itemID, "提交前 editDetail 快照（已脱敏）")
	if detailErr != nil {
		t.Fatalf("提交前读取编辑详情失败；不发出任何写请求")
	}
	// beforeShape 是写前的形状指纹；写后与它逐项比对，用于暴露静默清空图片或发货信息。
	beforeShape := itemEditProbeShapeFingerprint(detail)
	// status 是平台原样返回的商品状态文本。
	status := mtopString(detail["itemStatus"])
	// 在售闸门：编辑请求带发布语义，对已下架商品提交会把它重新上架，因此非在售一律拒绝写入。
	if status != itemEditProbeOnSaleStatus {
		t.Fatalf("商品当前不是在售状态（itemStatus=%q），编辑会把它重新上架；探针拒绝写入", status)
	}
	// skuRows 是规格行列表；非空表示多规格，探针不逐行改价，直接拒绝。
	if skuRows, isList := detail["itemSkuList"].([]any); isList && len(skuRows) > 0 {
		t.Fatalf("该商品是多规格商品（itemSkuList 行数=%d）；探针只处理单规格，避免部分改写", len(skuRows))
	}

	// newPriceCents 是使用者指定的新价格文本（分）；留空表示同价 no-op 重提。
	newPriceCents := strings.TrimSpace(os.Getenv(itemEditProbeNewPriceEnv))
	// sourceID 是本次提交使用的 sourceId；默认沿用上游真机验证过的 itemId。
	sourceID := strings.TrimSpace(os.Getenv(itemEditProbeSourceIDEnv))
	if sourceID == "" {
		sourceID = itemID
	}
	// payload 是以快照为底、只改价格后的全量覆盖载荷；targetPrice 是实际写入的价格文本。
	payload, targetPrice, buildErr := itemEditProbeBuildPayload(detail, itemID, newPriceCents, sourceID)
	if buildErr != nil {
		t.Fatalf("构造改价载荷失败；不发出任何写请求：%v", buildErr)
	}
	// payloadKeys 保存排序后的载荷字段名；只输出字段名用于与抓包比对，不输出字段值。
	payloadKeys := make([]string, 0, len(payload))
	// name 是当前遍历到的载荷字段名。
	for name := range payload {
		payloadKeys = append(payloadKeys, name)
	}
	sort.Strings(payloadKeys)
	t.Logf("写探针开始：api=%s v=%s itemID=%s sourceId=%s 目标价（分）=%s（留空环境变量表示同价 no-op）",
		itemEditProbeEditAPI, itemEditProbeVersion, itemID, sourceID, targetPrice)
	t.Logf("提交载荷字段名（不含取值）：%s", strings.Join(payloadKeys, ", "))
	// excludedNames 保存本次被排除回填的字段名；写前必须可见，避免静默丢字段。
	excludedNames := make([]string, 0, len(itemEditProbeExcludedKeys))
	// excludedName 是当前遍历到的被排除字段名。
	for excludedName := range itemEditProbeExcludedKeys {
		// present 表示快照中确实存在该字段；只有存在时才有必要报告排除。
		if _, present := detail[excludedName]; present {
			excludedNames = append(excludedNames, excludedName)
		}
	}
	sort.Strings(excludedNames)
	t.Logf("快照中已排除回填的字段（%d 个）：%s", len(excludedNames), strings.Join(excludedNames, ", "))
	// unbackedNames 保存调研过但本次快照未返回的字段名；仅用于核对平台差异，不影响写入。
	unbackedNames := make([]string, 0, len(itemEditProbeKnownUnbackedKeys))
	// unbackedName 是当前遍历到的未命中字段名。
	for _, unbackedName := range itemEditProbeKnownUnbackedKeys {
		// present 表示快照中存在该字段；不存在时才计入未命中名单。
		if _, present := detail[unbackedName]; !present {
			unbackedNames = append(unbackedNames, unbackedName)
		}
	}
	t.Logf("调研过但本次快照未返回的字段（%d 个，不影响写入）：%s", len(unbackedNames), strings.Join(unbackedNames, ", "))

	// referer 是触发写请求的编辑页地址。
	referer := itemEditProbePublishPagePrefix + url.QueryEscape(itemID)
	// statusCode、decoded、writeErr 分别是写请求的 HTTP 状态码、顶层解析结果与失败原因。
	statusCode, decoded, writeErr := itemEditProbeCall(ctx, client, cookies, itemEditProbeCallSpec{
		endpoint: itemEditProbeEditEndpoint,
		api:      itemEditProbeEditAPI,
		spmCnt:   "a21ybx.publish.0.0",
		spmPre:   "a21ybx.publish.0.0",
		logID:    "xianyu_item_edit",
		referer:  referer,
		payload:  payload,
	})
	if writeErr != nil {
		itemEditProbeLogError(t, itemEditProbeEditAPI, writeErr)
		t.Fatalf("写探针请求失败；无法证明平台是否已执行，请到平台核对商品价格后再决定是否重跑")
	}
	itemEditProbePrintEnvelope(t, "edit 响应结构（已脱敏）", statusCode, decoded)
	// writeData 是 edit 响应的业务数据；可能为空，因此只打印不强制要求。
	writeData := mapFromAny(decoded["data"])
	if writeData != nil {
		itemEditProbePrintData(t, "edit", writeData)
	} else {
		t.Logf("edit 未返回 data 对象；成功判定必须以 ret 为准，不得凭空补 success 字段")
	}
	// ret 是写响应的业务返回码列表。
	ret := retFromDecoded(decoded)
	if !hasMTopSuccess(ret) {
		// failure 是按统一规则分类后的写失败原因；风控与类目限制都体现在这里。
		failure := client.mtopResponseFailure(itemEditProbeEditAPI, http.StatusOK, ret, "平台 ret 未包含 SUCCESS")
		itemEditProbeLogError(t, itemEditProbeEditAPI, failure)
		t.Fatalf("写探针未取得成功 ret；请按上方 ret 文本判断是类目限制、参数问题还是风控")
	}

	// after 是提交后的回读快照；回读失败只记录告警，不推翻已经成功的写结果。
	after, afterErr := itemEditProbeFetchDetail(ctx, t, client, cookies, itemID, "提交后回读 editDetail（已脱敏）")
	if afterErr != nil {
		t.Logf("回读失败（写请求已返回成功 ret）：%v；请到平台人工核对价格", afterErr)
		t.Logf("=== 写探针完成（回读未成功）；请把以上输出整段贴回，不要贴 Cookie/Token ===")
		return
	}
	// afterPrice 是回读到的售价原文，用于核对写入是否生效。
	afterPrice := mtopString(mapFromAny(after["itemPriceDTO"])["priceInCent"])
	// afterStatus 是回读到的商品状态；期望仍为在售，否则说明编辑请求带上了重新上架语义。
	afterStatus := mtopString(after["itemStatus"])
	t.Logf(">>> 回读核对：itemStatus=%q（期望仍为 %q）", afterStatus, itemEditProbeOnSaleStatus)
	t.Logf(">>> 回读核对：priceInCent=%q（本次写入目标=%s）", afterPrice, targetPrice)
	// afterShape 是写后的形状指纹。
	afterShape := itemEditProbeShapeFingerprint(after)
	// shapeDiffs 是写前写后的形状差异行；非空即说明全量覆盖改动了商品结构。
	shapeDiffs := itemEditProbeDiffShapes(beforeShape, afterShape)
	t.Logf(">>> 形状差异（共 %d 项；图片、属性、发货信息被清空会体现在这里）", len(shapeDiffs))
	// diffLine 是单条形状差异。
	for _, diffLine := range shapeDiffs {
		t.Logf("    %s", diffLine)
	}
	t.Logf("=== 写探针完成；请把以上输出整段贴回，不要贴 Cookie/Token ===")
}

// itemEditProbeFixtureDetail 构造一个贴近 2026-12-26 小号实测形态的 editDetail 快照，供确定性测试使用。
//
// 快照刻意包含：字符串形态的布尔字段、分/字符串价格、嵌套对象、数组、跳转地址与快照自带 uniqueCode，
// 以覆盖回填、排除、布尔归一与深拷贝隔离四条路径；不包含任何真实凭证或真实商品正文。
func itemEditProbeFixtureDetail() map[string]any {
	return map[string]any{
		"itemId":      "836143955627",
		"itemStatus":  "0",
		"quantity":    "1",
		"simpleItem":  "true",
		"itemTypeStr": "b",
		"canBargain":  "true",
		"itemPriceDTO": map[string]any{
			"priceInCent":     "19800",
			"origPriceInCent": "0",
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
		"userRightsProtocols": []any{
			map[string]any{"enable": "true"},
		},
		"imageInfoDOList": []any{map[string]any{"url": "https://example.invalid/a.jpg"}},
		"itemCatDTO":      map[string]any{"catId": "50025401", "catName": "懒人沙发"},
		"redirectUrl":     "https://example.invalid/redirect",
		"jumpUrl":         "https://example.invalid/jump",
		"uniqueCode":      "1700000000000000",
	}
}

// TestItemEditProbeBuildPayloadBackfillsAllExceptExcluded 验证全量回填与排除清单：除跳转地址与快照 uniqueCode 外，
// 快照中的每个字段都必须进入写载荷，否则全量覆盖语义会静默清空图片、属性与发货信息。
func TestItemEditProbeBuildPayloadBackfillsAllExceptExcluded(t *testing.T) {
	// detail 是贴近实测形态的快照。
	detail := itemEditProbeFixtureDetail()
	// payload 是同价 no-op 载荷；target 是实际写入的价格文本；buildErr 是失败原因。
	payload, target, buildErr := itemEditProbeBuildPayload(detail, "836143955627", "", "836143955627")
	if buildErr != nil {
		t.Fatalf("构造载荷失败: %v", buildErr)
	}
	if target != "19800" {
		t.Fatalf("no-op 目标价应沿用快照当前价 19800，实际=%q", target)
	}
	// name 是快照中的每个字段名。
	for name := range detail {
		// reason 是该字段被排除回填的原因。
		if reason := itemEditProbeExcludedKeys[name]; reason != "" {
			// uniqueCode 是唯一被排除后由探针重新生成的字段；其余被排除字段不得出现在载荷里。
			if name == "uniqueCode" {
				if payload["uniqueCode"] == detail["uniqueCode"] {
					t.Errorf("uniqueCode 必须重新生成，不得沿用快照原值 %v", detail["uniqueCode"])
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
	if payload["bizcode"] != "pcMainPublish" || payload["publishScene"] != "pcMainPublish" {
		t.Errorf("bizcode/publishScene 应固定为 pcMainPublish，实际=%v/%v", payload["bizcode"], payload["publishScene"])
	}
}

// TestItemEditProbeBuildPayloadNormalizesBooleans 验证字符串布尔被归一为真 bool，避免类型不符被平台拒绝或改变语义。
func TestItemEditProbeBuildPayloadNormalizesBooleans(t *testing.T) {
	// detail 是贴近实测形态的快照。
	detail := itemEditProbeFixtureDetail()
	// payload 是同价 no-op 载荷；buildErr 是失败原因。
	payload, _, buildErr := itemEditProbeBuildPayload(detail, "836143955627", "", "836143955627")
	if buildErr != nil {
		t.Fatalf("构造载荷失败: %v", buildErr)
	}
	// text 是载荷里的标题描述节点；titleDescSeparate 必须是真 bool。
	text := mapFromAny(payload["itemTextDTO"])
	// separate 是标题描述分离开关的归一结果；isBool 表示该字段是否已是真 bool 而非字符串。
	if separate, isBool := text["titleDescSeparate"].(bool); !isBool || separate {
		t.Errorf("titleDescSeparate 应归一为 bool false，实际=%v（类型 %T）", text["titleDescSeparate"], text["titleDescSeparate"])
	}
	// fee 是载荷里的运费节点。
	fee := mapFromAny(payload["itemPostFeeDTO"])
	// free 是包邮开关的归一结果；isBool 表示该字段是否已是真 bool 而非字符串。
	if free, isBool := fee["canFreeShipping"].(bool); !isBool || !free {
		t.Errorf("canFreeShipping 应归一为 bool true，实际=%v（类型 %T）", fee["canFreeShipping"], fee["canFreeShipping"])
	}
	// protocols 是载荷里的服务承诺列表。
	protocols, _ := payload["userRightsProtocols"].([]any)
	if len(protocols) != 1 {
		t.Fatalf("服务承诺列表应保留 1 项，实际=%d", len(protocols))
	}
	// firstProtocol 是第一项承诺的字段集合。
	firstProtocol := mapFromAny(protocols[0])
	// enabled 是该服务承诺是否启用的归一结果；isBool 表示该字段是否已是真 bool 而非字符串。
	if enabled, isBool := firstProtocol["enable"].(bool); !isBool || !enabled {
		t.Errorf("enable 应归一为 bool true，实际=%v（类型 %T）", firstProtocol["enable"], firstProtocol["enable"])
	}
}

// TestItemEditProbeBuildPayloadPriceAndIsolation 验证改价写入与深拷贝隔离：改价不得污染快照原文，
// 且目标价必须是不小于 1 的整数（分）。
func TestItemEditProbeBuildPayloadPriceAndIsolation(t *testing.T) {
	// detail 是贴近实测形态的快照。
	detail := itemEditProbeFixtureDetail()
	// payload 是改价后的载荷；target 是实际写入的价格文本；buildErr 是失败原因。
	payload, target, buildErr := itemEditProbeBuildPayload(detail, "836143955627", "15000", "836143955627")
	if buildErr != nil {
		t.Fatalf("构造载荷失败: %v", buildErr)
	}
	if target != "15000" {
		t.Fatalf("目标价应为 15000，实际=%q", target)
	}
	// price 是载荷里的价格节点；写入值必须保留快照原类型（string）。
	price := mapFromAny(payload["itemPriceDTO"])
	if price["priceInCent"] != "15000" {
		t.Errorf("priceInCent 应写为 \"15000\"（保留 string 类型），实际=%v（类型 %T）", price["priceInCent"], price["priceInCent"])
	}
	// snapshotPrice 是快照原文价格；深拷贝必须保证它不被改写。
	snapshotPrice := mapFromAny(detail["itemPriceDTO"])
	if snapshotPrice["priceInCent"] != "19800" {
		t.Errorf("快照原文被污染：priceInCent 应仍为 19800，实际=%v", snapshotPrice["priceInCent"])
	}
	// snapshotText 是快照原文标题描述节点；布尔归一也不得回写快照。
	snapshotText := mapFromAny(detail["itemTextDTO"])
	if snapshotText["titleDescSeparate"] != "false" {
		t.Errorf("快照原文被污染：titleDescSeparate 应仍为字符串 \"false\"，实际=%v", snapshotText["titleDescSeparate"])
	}
}

// TestItemEditProbeBuildPayloadRejectsUnsafePrice 验证非法目标价在任何写请求之前就被拒绝。
func TestItemEditProbeBuildPayloadRejectsUnsafePrice(t *testing.T) {
	// detail 是贴近实测形态的快照。
	detail := itemEditProbeFixtureDetail()
	// badPrices 是必须被拒绝的目标价文本（分）：非数字、零、负数、小数。
	for _, badPrice := range []string{"abc", "0", "-100", "12.5"} {
		// payload 是本次应为空的结果；buildErr 是拒绝原因。
		payload, _, buildErr := itemEditProbeBuildPayload(detail, "836143955627", badPrice, "836143955627")
		if buildErr == nil {
			t.Errorf("目标价 %q 应被拒绝，实际返回了载荷（字段数 %d）", badPrice, len(payload))
		}
	}
}

// TestItemEditProbeBuildPayloadRejectsMissingPriceNode 验证快照缺少价格节点或价格字段时拒绝构造，不凭空补值。
func TestItemEditProbeBuildPayloadRejectsMissingPriceNode(t *testing.T) {
	// withoutNode 是缺少 itemPriceDTO 的快照。
	withoutNode := itemEditProbeFixtureDetail()
	delete(withoutNode, "itemPriceDTO")
	// buildErr 是缺少价格节点时的构造结果；为空即说明探针凭空补值，属于不安全行为。
	if _, _, buildErr := itemEditProbeBuildPayload(withoutNode, "836143955627", "", "836143955627"); buildErr == nil {
		t.Error("缺少 itemPriceDTO 时应拒绝构造载荷")
	}
	// withoutField 是 itemPriceDTO 缺少 priceInCent 的快照。
	withoutField := itemEditProbeFixtureDetail()
	withoutField["itemPriceDTO"] = map[string]any{"origPriceInCent": "0"}
	// buildErr 是缺少价格字段时的构造结果；为空即说明探针凭空补值，属于不安全行为。
	if _, _, buildErr := itemEditProbeBuildPayload(withoutField, "836143955627", "", "836143955627"); buildErr == nil {
		t.Error("itemPriceDTO 缺少 priceInCent 时应拒绝构造载荷")
	}
}

// TestItemEditProbeBuildPayloadKeepsItemTypeStrFromSnapshot 验证快照已返回 itemTypeStr 时不覆盖平台取值。
func TestItemEditProbeBuildPayloadKeepsItemTypeStrFromSnapshot(t *testing.T) {
	// detail 是贴近实测形态的快照；把 itemTypeStr 改成平台返回的其他取值。
	detail := itemEditProbeFixtureDetail()
	detail["itemTypeStr"] = "c"
	// payload 是同价 no-op 载荷；buildErr 是失败原因。
	payload, _, buildErr := itemEditProbeBuildPayload(detail, "836143955627", "", "836143955627")
	if buildErr != nil {
		t.Fatalf("构造载荷失败: %v", buildErr)
	}
	if payload["itemTypeStr"] != "c" {
		t.Errorf("itemTypeStr 应保留平台返回值 \"c\"，实际=%v", payload["itemTypeStr"])
	}
	// missingType 是缺少 itemTypeStr 的快照；此时才按上游实现补 "b"。
	missingType := itemEditProbeFixtureDetail()
	delete(missingType, "itemTypeStr")
	// fallbackPayload 是补值后的载荷；fallbackErr 是失败原因。
	fallbackPayload, _, fallbackErr := itemEditProbeBuildPayload(missingType, "836143955627", "", "836143955627")
	if fallbackErr != nil {
		t.Fatalf("构造载荷失败: %v", fallbackErr)
	}
	if fallbackPayload["itemTypeStr"] != "b" {
		t.Errorf("itemTypeStr 缺失时应补 \"b\"，实际=%v", fallbackPayload["itemTypeStr"])
	}
}

// TestItemEditProbeShapeFingerprintRecordsTypesAndLengths 验证形状指纹只记录类型与容器长度，不记录取值。
func TestItemEditProbeShapeFingerprintRecordsTypesAndLengths(t *testing.T) {
	// detail 是贴近实测形态的快照。
	detail := itemEditProbeFixtureDetail()
	// shape 是该快照的形状指纹。
	shape := itemEditProbeShapeFingerprint(detail)
	// cases 是必须成立的形状断言：路径到期望形状。
	cases := map[string]string{
		"itemId":                         "string",
		"itemPriceDTO":                   "object(2)",
		"itemPriceDTO.priceInCent":       "string",
		"imageInfoDOList":                "array(1)",
		"imageInfoDOList[0]":             "object(1)",
		"imageInfoDOList[0].url":         "string",
		"userRightsProtocols":            "array(1)",
		"userRightsProtocols[0].enable":  "string",
		"itemPostFeeDTO.canFreeShipping": "string",
	}
	// path 是断言中的字段路径；want 是该路径的期望形状。
	for path, want := range cases {
		// got 是该路径的实际形状；与期望不符即说明指纹规则写错了。
		if got := shape[path]; got != want {
			t.Errorf("形状 %s 应为 %q，实际=%q", path, want, got)
		}
	}
	// 不存在的路径不得凭空出现在指纹里。
	if _, exists := shape["itemSkuList"]; exists {
		t.Error("快照未返回 itemSkuList，指纹不得包含该路径")
	}
}

// TestItemEditProbeShapeFingerprintNeverLeaksValues 验证形状指纹不包含任何字段取值。
func TestItemEditProbeShapeFingerprintNeverLeaksValues(t *testing.T) {
	// detail 是贴近实测形态的快照；给它一个人为的敏感取值。
	detail := itemEditProbeFixtureDetail()
	detail["itemTextDTO"] = map[string]any{"title": "机密标题不得出现", "desc": "机密描述不得出现"}
	// shape 是该快照的形状指纹；serialized 是把指纹平铺成单条文本后的结果。
	shape := itemEditProbeShapeFingerprint(detail)
	// parts 保存平铺后的「路径=形状」文本。
	parts := make([]string, 0, len(shape))
	// path 是指纹中的路径；shapeText 是该路径的形状描述。
	for path, shapeText := range shape {
		parts = append(parts, path+"="+shapeText)
	}
	sort.Strings(parts)
	// serialized 是排序后的完整指纹文本。
	serialized := strings.Join(parts, " ")
	// secret 是不得出现在指纹里的敏感取值样本；标题正文、价格与图片地址均在禁止之列。
	for _, secret := range []string{"机密标题不得出现", "机密描述不得出现", "占位标题", "19800", "example.invalid"} {
		if strings.Contains(serialized, secret) {
			t.Errorf("形状指纹泄露了字段取值 %q；实际指纹=%s", secret, serialized)
		}
	}
}

// TestItemEditProbeDiffShapesDetectsClearedImages 验证图片被清空、发货字段丢失与类型变化都能被差异表捕获。
func TestItemEditProbeDiffShapesDetectsClearedImages(t *testing.T) {
	// before 是写前的快照形状。
	before := itemEditProbeShapeFingerprint(itemEditProbeFixtureDetail())
	// afterDetail 是写后的快照：图片被清空、运费节点整个丢失、标题描述标志类型变了。
	afterDetail := itemEditProbeFixtureDetail()
	afterDetail["imageInfoDOList"] = []any{}
	delete(afterDetail, "itemPostFeeDTO")
	afterDetail["itemTextDTO"] = map[string]any{"titleDescSeparate": false}
	// after 是写后的快照形状。
	after := itemEditProbeShapeFingerprint(afterDetail)
	// diffs 是排序后的差异行。
	diffs := itemEditProbeDiffShapes(before, after)
	// joined 是把差异行连成单条文本，便于整体断言。
	joined := strings.Join(diffs, "\n")
	// mustContain 是必须出现在差异里的关键线索。
	for _, clue := range []string{
		"imageInfoDOList：array(1) -> array(0)",
		"itemPostFeeDTO：object(3) -> 缺失",
		"itemPostFeeDTO.canFreeShipping：string -> 缺失",
		"itemTextDTO.titleDescSeparate：string -> bool",
	} {
		if !strings.Contains(joined, clue) {
			t.Errorf("差异表应包含 %q，实际差异=\n%s", clue, joined)
		}
	}
}

// TestItemEditProbeDiffShapesEmptyForIdentical 验证结构完全一致时差异表为空，不产生噪声。
func TestItemEditProbeDiffShapesEmptyForIdentical(t *testing.T) {
	// before 是同一快照的第一次指纹。
	before := itemEditProbeShapeFingerprint(itemEditProbeFixtureDetail())
	// after 是同一快照的第二次指纹；两次取自独立对象，结构必须完全一致。
	after := itemEditProbeShapeFingerprint(itemEditProbeFixtureDetail())
	// diffs 是排序后的差异行；一致时必须为空。
	if diffs := itemEditProbeDiffShapes(before, after); len(diffs) != 0 {
		t.Errorf("结构一致时差异表应为空，实际=%v", diffs)
	}
}
