// 本文件实现闲鱼单件在售商品下架端点，供转卖工作台对已上架草稿做受控下架。
// 频率约束：一次用户显式操作只对应一次平台请求，不循环、不并发、不批量、不定时重放；
// 风控、登录会话失效与令牌重试耗尽立即返回错误，调用方必须把草稿标记为不确定而不是自动重试。
package mtop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"xianyu-go/internal/xianyu/protocol"
)

// ItemDownShelfAPI 是卖家下架单件在售商品的 MTOP 端点。
const ItemDownShelfAPI = "https://h5api.m.goofish.com/h5/mtop.taobao.idle.item.downshelf/2.0/"

// itemDownShelfAPIName 是下架端点在 MTOP 网关注册的接口名，作为查询参数 api 的取值。
const itemDownShelfAPIName = "mtop.taobao.idle.item.downshelf"

// itemDownShelfVersion 是下架端点的接口版本；端点路径段与查询参数 v 必须与它保持一致。
const itemDownShelfVersion = "2.0"

// itemDownShelfMaxAttempts 是含首次请求在内的签名令牌恢复轮次上限；耗尽后立即返回错误，绝不定时重放。
const itemDownShelfMaxAttempts = 4

// itemDownShelfTimeout 是单次下架往返超时，与账号任务接口保持同一取值。
const itemDownShelfTimeout = 25 * time.Second

// itemDownShelfDetailPagePrefix 是下架请求来源页的前缀；Referer 必须是商品详情页，Origin 必须由它推导。
const itemDownShelfDetailPagePrefix = "https://www.goofish.com/item?id="

// itemDownShelfSPMCnt 是下架请求的来源位点计数参数。
const itemDownShelfSPMCnt = "a21ybx.item.0.0"

// itemDownShelfSPMPre 是下架请求的来源位点参数；抓包显示真实取值与页面会话相关，
// 本地无法推导会话相关取值，因此按上游实现的硬编码值提交，能否过风控只有真实账号实测能回答。
const itemDownShelfSPMPre = "a21ybx.item.0.0"

// itemDownShelfLogID 是下架请求的日志追踪参数，用于在平台侧区分该接口的调用来源。
const itemDownShelfLogID = "xianyu_item_downshelf"

// ErrItemDownShelfRejected 表示平台明确拒绝了本次下架，商品仍然在售。
// 它与「无法证明平台是否已执行」必须严格区分：前者允许使用者修正条件后再次点击，
// 后者必须由调用方把草稿标记为不确定并永久禁止自动重放。
var ErrItemDownShelfRejected = errors.New("平台明确拒绝下架请求，商品仍在售")

// ErrItemDownShelfNotSent 表示下架失败且可以证明平台没有收到任何请求。
// 它只出现在参数无效与签名令牌始终缺失这两类零请求路径上，任何已发出请求的失败都不带这个标记。
// 调用方据此可以安全地保持草稿已上架并让使用者再次点击；若把它当成「无法证明是否已执行」，
// 缺少签名令牌的账号会永久锁死草稿，而平台侧其实什么都没发生。
var ErrItemDownShelfNotSent = errors.New("商品下架请求未发出")

// ItemDownShelfResult 是下架成功的结果。
type ItemDownShelfResult struct {
	// UpdatedCookies 是合并响应 Set-Cookie 后的凭证；只能由适配器持久化，禁止日志或序列化输出。
	UpdatedCookies string
}

// ItemDownShelfer 是单件在售商品下架能力；由 *ClientImpl 实现，适配器通过类型断言按需使用。
// 刻意不并入 Client 接口：下架是低频、显式的平台写操作，既有测试替身不需要为它实现方法。
type ItemDownShelfer interface {
	// DownShelfItem 下架一件在售商品；cookiesStr 只用于本次请求，禁止写入日志、错误或响应。
	// 成功时结果的 UpdatedCookies 只能由适配器持久化。
	// 平台明确拒绝时返回 ErrItemDownShelfRejected；可以证明平台未收到请求时返回包装 ErrItemDownShelfNotSent 的错误；
	// 其余失败都无法证明平台是否已执行，调用方必须标记为不确定并禁止自动重放。
	DownShelfItem(ctx context.Context, cookiesStr, itemID string) (*ItemDownShelfResult, error)
}

// 编译期保证 *ClientImpl 实现下架能力。
var _ ItemDownShelfer = (*ClientImpl)(nil)

// notSentAwareError 按「此前每一轮是否都没有发出请求」决定是否给失败套上零请求标记。
// 套上标记后调用方可以证明平台从未收到下架请求，从而允许使用者修正条件后再次点击；
// 不套标记时调用方必须按「无法证明是否已执行」处理并永久禁止自动重放。
// prefix 是失败原因的中文前缀；cause 是底层失败；notSent 表示到目前为止全部失败都属于零请求。
func notSentAwareError(prefix string, cause error, notSent bool) error {
	// wrapped 保存带前缀的底层失败；错误链保留底层类型，凭证不会进入错误文本。
	wrapped := fmt.Errorf("%s: %w", prefix, cause)
	if !notSent {
		return wrapped
	}
	return errors.Join(wrapped, ErrItemDownShelfNotSent)
}

// DownShelfItem 对一件在售商品发出受控下架请求。
//
// itemID 去首尾空白后必须非空；参数无效时直接返回带零请求标记的错误且不发出任何平台请求。
// 仅签名令牌过期时按既有流程恢复重试；风控、登录会话失效与其他平台失败立即返回，不重试、不定时重放。
// 成功要求 MTOP ret 成功且 data.success 明确为 true：仅有 ret 成功不足以证明商品已下架。
// 只有每一轮都因为签名令牌缺失而在本地被拦下时，最终失败才带零请求标记。
func (c *ClientImpl) DownShelfItem(ctx context.Context, cookiesStr, itemID string) (*ItemDownShelfResult, error) {
	// normalizedItemID 是去除首尾空白后的商品标识，它决定请求载荷、签名正文与来源页地址。
	normalizedItemID := strings.TrimSpace(itemID)
	if normalizedItemID == "" {
		return nil, fmt.Errorf("%w: 下架商品标识不能为空", ErrItemDownShelfNotSent)
	}
	// currentCookies 保存本轮请求实际使用的凭证，只在内存中流转，禁止写入日志或错误。
	currentCookies := cookiesStr
	// session 是同一业务请求内共享 Cookie 更新的可选会话；存在时以其合并状态为准。
	if session := cookieSessionFromContext(ctx); session != nil {
		currentCookies, _, _ = session.State()
	}
	// lastFailure 保存最后一次失败原因，供令牌重试耗尽时回传调用方。
	var lastFailure error
	// everyFailureNotSent 记录到目前为止的每一次失败是否都属于「平台未收到请求」；
	// 只有它始终为真时，最终失败才可以证明平台从未收到下架请求。
	everyFailureNotSent := true
	// attempt 是含首次在内的签名令牌恢复轮次序号。
	for attempt := 0; attempt < itemDownShelfMaxAttempts; attempt++ {
		// previousCookies 记录本次请求前的凭证，用于判断响应是否下发了新签名令牌。
		previousCookies := currentCookies
		// result、updatedCookies、requestErr 分别是单次请求的成功结果、吸收 Set-Cookie 后的凭证与失败原因。
		result, updatedCookies, requestErr := c.downShelfItemOnce(ctx, currentCookies, normalizedItemID)
		if updatedCookies != "" {
			currentCookies = updatedCookies
		}
		if requestErr == nil {
			result.UpdatedCookies = currentCookies
			return result, nil
		}
		lastFailure = requestErr
		if !errors.Is(requestErr, ErrItemDownShelfNotSent) {
			everyFailureNotSent = false
		}
		// 下架是平台写操作：除签名令牌过期外没有任何失败可以安全重试，
		// 风控、会话失效、平台明确拒绝与无法证明结果的失败都在这里立即返回。
		if !IsMTopTokenExpiredErr(requestErr) {
			return nil, requestErr
		}
		if attempt == itemDownShelfMaxAttempts-1 {
			break
		}
		// 响应未下发新令牌时主动刷新一次，避免用同一个过期签名重复请求。
		if !mtopTokenCookieChanged(previousCookies, currentCookies) {
			// refreshed、refreshErr 分别是令牌主动刷新结果与刷新失败原因。
			refreshed, refreshErr := c.RefreshTokenContext(ctx, currentCookies)
			if refreshErr != nil {
				// 令牌刷新本身不携带下架语义：只有此前每一轮都没有发出请求时，刷新失败才同样属于零请求。
				return nil, notSentAwareError("商品下架 token 过期且刷新失败", refreshErr, everyFailureNotSent)
			}
			if refreshed != nil && refreshed.UpdatedCookies != "" {
				currentCookies = refreshed.UpdatedCookies
			}
		}
		// sleepErr 保存重试间隔等待被上下文取消的原因；取消发生在发出请求之前，因此沿用同一零请求判定。
		if sleepErr := sleepCtx(ctx, MTopRetryGap); sleepErr != nil {
			return nil, notSentAwareError("商品下架重试等待被取消", sleepErr, everyFailureNotSent)
		}
	}
	return nil, notSentAwareError("商品下架 token 重试失败", lastFailure, everyFailureNotSent)
}

// downShelfItemOnce 执行一次已签名的下架请求并判定平台结果。
//
// 成功判定是双重的：MTOP ret 必须为成功且 data.success 必须明确为 true。
// data.success 明确为 false 属于平台拒绝；字段缺失或类型不是布尔属于无法证明，必须按不确定处理。
// 返回值依次为成功结果、吸收 Set-Cookie 后的凭证与失败原因。
func (c *ClientImpl) downShelfItemOnce(ctx context.Context, cookiesStr, itemID string) (*ItemDownShelfResult, string, error) {
	// endpoint 是生产官方地址或测试注入的本地替身地址。
	endpoint := strings.TrimSpace(c.DownShelfItemURL)
	if endpoint == "" {
		endpoint = ItemDownShelfAPI
	}
	// referer 是本次请求的来源页；下架由商品详情页触发，来源页与 Origin 必须同源，否则可能触发风控。
	referer := itemDownShelfDetailPagePrefix + url.QueryEscape(itemID)
	// signingCookies、requestCookies 分别是参与签名的 Cookie 和随请求发送的 Cookie；两者都禁止输出。
	signingCookies, requestCookies := mtopRequestCookies(ctx, cookiesStr, referer, endpoint)
	// token 是从 Cookie 提取的 MTOP 签名令牌；为空说明凭证缺少 _m_h5_tk，无法签名。
	token := protocol.SignToken(signingCookies)
	if token == "" {
		// 令牌缺失时请求在本地就被拦下，平台收不到任何数据；因此同时给出令牌过期分类（供外层恢复重试）
		// 与零请求标记（供调用方区分「确定没发出」与「无法证明是否已执行」）。
		return nil, cookiesStr, errors.Join(
			&MTopResponseError{Kind: MTopErrorTokenExpired, API: itemDownShelfAPIName, Detail: "cookie 缺少 _m_h5_tk"},
			ErrItemDownShelfNotSent,
		)
	}
	// rawData、marshalErr 分别是序列化后的请求原文与理论上仅可能由未来字段变更引入的错误。
	rawData, marshalErr := json.Marshal(map[string]any{"itemId": itemID})
	if marshalErr != nil {
		return nil, cookiesStr, fmt.Errorf("序列化商品下架请求: %w", marshalErr)
	}
	// dataValue 是同时参与签名与请求体拼接的 data 参数原文；两者必须逐字节一致，否则平台验签失败。
	dataValue := string(rawData)
	// timestamp 是签名使用的毫秒时间戳文本，必须与签名取自同一次取值。
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	// signature 是按时间戳、令牌与正文生成的请求签名，禁止回显。
	signature := protocol.GenerateSign(timestamp, token, dataValue)
	// query 是 MTOP H5 网关要求的查询参数。
	query := url.Values{}
	query.Set("jsv", "2.7.2")
	query.Set("appKey", protocol.SignAppKey)
	query.Set("t", timestamp)
	query.Set("sign", signature)
	query.Set("v", itemDownShelfVersion)
	query.Set("type", "originaljson")
	query.Set("accountSite", "xianyu")
	query.Set("dataType", "json")
	query.Set("timeout", "20000")
	query.Set("api", itemDownShelfAPIName)
	query.Set("sessionOption", "AutoLoginOnly")
	query.Set("spm_cnt", itemDownShelfSPMCnt)
	query.Set("spm_pre", itemDownShelfSPMPre)
	query.Set("log_id", itemDownShelfLogID)
	// request、requestErr 是带取消语义的表单 POST 请求与构造失败原因。
	request, requestErr := http.NewRequestWithContext(ctx, http.MethodPost,
		endpoint+"?"+query.Encode(),
		strings.NewReader("data="+url.QueryEscape(dataValue)))
	if requestErr != nil {
		return nil, cookiesStr, requestErr
	}
	setCommonHeaders(request, requestCookies)
	// setCommonHeaders 写死官网首页来源；下架必须覆盖为商品详情页，否则来源与真实触发页不一致。
	request.Header.Set("Referer", referer)
	// parsedReferer、parseErr 是来源页的解析结果与解析失败原因；解析失败时保留首页来源而不是伪造同源。
	if parsedReferer, parseErr := url.Parse(referer); parseErr == nil && parsedReferer.Scheme != "" && parsedReferer.Host != "" {
		request.Header.Set("Origin", parsedReferer.Scheme+"://"+parsedReferer.Host)
	}
	// response、doErr 是平台 HTTP 响应与传输错误；传输失败无法证明平台是否已执行。
	response, doErr := c.httpClientWithTimeout(itemDownShelfTimeout).Do(request)
	if doErr != nil {
		return nil, cookiesStr, fmt.Errorf("商品下架请求失败: %w", doErr)
	}
	defer response.Body.Close()
	// updatedCookies 是吸收平台 Set-Cookie 后的最新凭证。
	updatedCookies := absorbMTopResponseCookies(ctx, cookiesStr, response)
	// body、readErr 是受限长度的响应正文与读取失败原因。
	body, readErr := readMTopBody(response)
	if readErr != nil {
		return nil, updatedCookies, c.mtopResponseFailureWithCause(itemDownShelfAPIName, response.StatusCode, nil, "读取响应失败", readErr)
	}
	// decoded 是下架响应的最小解析结构；Success 用指针区分「字段缺失」与「明确为 false」。
	var decoded struct {
		// Ret 承载平台返回码，用于成功、风控、会话、令牌与业务拒绝分类；原始文本禁止对外传播。
		Ret []string `json:"ret"`
		// Data 承载平台业务结果；其 Success 为 nil 表示字段缺失或为 null。
		Data struct {
			// Success 是平台的业务成功标志；只有它明确为 true 才能认定商品已下架。
			Success *bool `json:"success"`
		} `json:"data"`
	}
	// decodeErr 是响应 JSON 解析失败原因；解析失败无法证明平台是否已执行。
	if decodeErr := json.Unmarshal(body, &decoded); decodeErr != nil {
		return nil, updatedCookies, c.mtopResponseFailureWithCause(itemDownShelfAPIName, response.StatusCode, nil, "JSON 解析失败", decodeErr)
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, updatedCookies, c.mtopResponseFailure(itemDownShelfAPIName, response.StatusCode, decoded.Ret, "HTTP 状态异常")
	}
	if !hasMTopSuccess(decoded.Ret) {
		return nil, updatedCookies, c.mtopResponseFailure(itemDownShelfAPIName, http.StatusOK, decoded.Ret, "")
	}
	// successAbsent 表示平台没有给出布尔型 data.success；此时无法证明商品是否已下架，必须按不确定处理。
	if decoded.Data.Success == nil {
		return nil, updatedCookies, c.mtopResponseFailure(itemDownShelfAPIName, http.StatusOK, decoded.Ret, "平台未返回布尔型 data.success，无法证明商品是否已下架")
	}
	// rejected 表示平台明确判定本次下架未生效；商品仍在售，允许使用者修正条件后再次点击。
	if !*decoded.Data.Success {
		return nil, updatedCookies, ErrItemDownShelfRejected
	}
	return &ItemDownShelfResult{}, updatedCookies, nil
}
