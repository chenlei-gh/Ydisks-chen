// 本文件实现闲鱼 PC 站商品详情（mtop.taobao.idle.pc.detail v1.0）的按需只读封装，
// 仅供采购/选品场景由使用者显式触发单次核验使用。
//
// 业务约束（不可放宽）：
//   - 仅限采购/选品按需单次只读调用，严禁接回自动回复或商品同步；本能力没有任何后台调用方，
//     新增调用方必须重新评估频率与风控影响。
//   - 一次用户操作/核验最多对应一次平台请求；禁止循环、批量、扇出或并发调用。
//   - 仅签名令牌过期时按既有模式在上限内恢复重试；风控（RGV587）、登录会话失效与参数无效立即返回，
//     绝不自动重放，也不得依赖定时冷却后重试。
//   - 出站请求必须经过 ClientImpl 的节流传输路径（账号级 pacer），禁止构造字面量或注入传输绕开。
//
// 字段解析说明：sellerId、多规格标记与 SKU 容器键名来自本仓历史实测；其余字段名候选属于容错推断，
// 真实平台响应形状未经真实账号实测，缺失字段一律保持零值，不得把零值当成平台事实。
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

// ItemDetailAPI 是闲鱼 PC 站商品详情只读端点；接口名与版本必须与查询参数 api、v 保持一致。
const ItemDetailAPI = "https://h5api.m.goofish.com/h5/mtop.taobao.idle.pc.detail/1.0/"

// itemDetailAPIName 是商品详情端点在 MTOP 网关注册的接口名，作为查询参数 api 的取值与失败诊断标识。
const itemDetailAPIName = "mtop.taobao.idle.pc.detail"

// itemDetailVersion 是商品详情端点的接口版本；端点路径段与查询参数 v 必须与它保持一致。
const itemDetailVersion = "1.0"

// itemDetailMaxAttempts 是含首次请求在内的签名令牌恢复轮次上限；耗尽后立即返回错误，绝不定时重放。
const itemDetailMaxAttempts = 4

// itemDetailTimeout 是单次商品详情往返超时，与账号任务接口保持同一取值。
const itemDetailTimeout = 25 * time.Second

// itemDetailPagePrefix 是商品详情请求来源页的前缀；Referer 必须是商品详情页，Origin 必须由它推导。
const itemDetailPagePrefix = "https://www.goofish.com/item?id="

// itemDetailSPMCnt 是商品详情请求的来源位点计数参数，取历史实测固定值。
const itemDetailSPMCnt = "a21ybx.item.0.0"

// itemDetailEndpoint 是商品详情端点；生产为官方地址，测试可替换为本地替身服务。
// 刻意用包级变量而不是 ClientImpl 字段：本任务禁止修改 client.go，端点注入沿用行情搜索的同款模式。
var itemDetailEndpoint = ItemDetailAPI

// itemDetailPriceKeys 是展示价候选字段名，按平台常见程度排序；主价与规格价共用同一候选序列。
// soldPrice 为历史实测键，其余为容错推断键。
var itemDetailPriceKeys = []string{"soldPrice", "price", "displayPrice", "priceText", "reservePrice", "salePrice", "currentPrice"}

// ErrItemDetailInvalidItemID 表示调用方传入的商品标识无效（空或全空白），请求在本地被拦下、平台零请求。
// 它与风控、登录失效、上游畸形响应严格区分：调用方据此可以安全地让使用者修正标识后再次显式触发。
var ErrItemDetailInvalidItemID = errors.New("商品详情商品标识无效")

// ItemDetailSKU 是商品单个规格的只读视图，供采购/选品核对规格、价格与库存。
type ItemDetailSKU struct {
	// SKUID 是平台规格标识；平台未给出时为空串。
	SKUID string
	// SpecText 是规格描述文本（如「颜色:黑色;尺码:M」）；平台未给出时为空串。
	SpecText string
	// PriceText 是该规格的展示价原文，保留平台给出的符号与小数；缺失时为空串。
	PriceText string
	// PriceCents 是该规格价格换算成分后的金额；无法解析时为 0，必须结合 PriceText 判断是否缺失。
	PriceCents int64
	// Quantity 是该规格的可售库存；平台未给出时为 0，表示未知而不是确定无货。
	Quantity int
}

// ItemDetailResult 是一次按需商品详情读取的只读结果，只服务采购/选品的人工核验。
// 它不是自动回复或商品同步的数据源；任何字段缺失都保持零值，调用方不得据零值推断平台事实。
type ItemDetailResult struct {
	// ItemID 是商品标识；平台未回传时回落为本次请求使用的标识。
	ItemID string
	// Title 是商品标题；缺失时为空串。
	Title string
	// Description 是商品描述说明原文；缺失时为空串。
	Description string
	// AfterSalesText 是售后/服务说明原文；缺失时为空串。
	AfterSalesText string
	// PriceText 是主展示价原文，保留符号与小数；缺失时为空串。
	PriceText string
	// PriceCents 是主展示价换算成分后的金额；无法解析时为 0。
	PriceCents int64
	// MinPriceCents 是价格区间下限：有可解析规格价时取规格最低价，否则等于主价。
	MinPriceCents int64
	// MaxPriceCents 是价格区间上限：有可解析规格价时取规格最高价，否则等于主价。
	MaxPriceCents int64
	// MultiSpec 表示平台事实是否支持多规格判定；无法确认时为 false。
	MultiSpec bool
	// SKUs 是规格列表；平台未给出 SKU 时为空切片。
	SKUs []ItemDetailSKU
	// Quantity 是商品级可售库存；平台未给出时为 0，表示未知。
	Quantity int
	// ItemStatus 是平台商品状态原文；缺失时为空串。
	ItemStatus string
	// OnSale 表示是否可确认在售；显式标记或状态 0 才为 true，缺失时为 false 表示无法确认。
	OnSale bool
	// SellerID 是卖家平台用户标识；缺失时为空串。
	SellerID string
	// SellerNick 是卖家昵称；缺失时为空串。
	SellerNick string
	// SellerGoodRate 是卖家好评率原文（如「98.5」或「98.5%」）；缺失时为空串。
	SellerGoodRate string
	// UpdatedCookies 是合并响应 Set-Cookie 后的凭证；只能由适配器持久化，禁止写入日志、错误或响应。
	UpdatedCookies string
}

// ItemDetailReader 是按需商品详情只读能力；由 *ClientImpl 实现，采购/选品调用方通过类型断言按需使用。
// 刻意不并入 Client 接口：详情读取是低频、显式的单次只读操作，既有测试替身不需要为它实现方法，
// 也防止自动回复或商品同步把它当成常规数据源接回。
type ItemDetailReader interface {
	// FetchItemDetail 按需读取一件商品的详情；cookiesStr 只用于本次请求，禁止写入日志、错误或响应。
	// 一次调用最多对应一次平台请求（仅签名令牌过期时在上限内恢复重试）；
	// 参数无效返回包装 ErrItemDetailInvalidItemID 的错误且零请求，风控/登录失效立即返回，绝不自动重放。
	FetchItemDetail(ctx context.Context, cookiesStr, itemID string) (*ItemDetailResult, error)
}

// 编译期保证 *ClientImpl 实现按需商品详情读取能力。
var _ ItemDetailReader = (*ClientImpl)(nil)

// FetchItemDetail 对一件商品发出受控的按需只读详情请求。
//
// itemID 去首尾空白后必须非空；参数无效时直接返回包装 ErrItemDetailInvalidItemID 的错误且不发出任何平台请求。
// 仅签名令牌过期时按既有流程恢复重试；风控、登录会话失效与其他平台失败立即返回，不重试、不定时重放。
// 成功结果的 UpdatedCookies 只能由适配器持久化，禁止写入日志、错误或响应。
func (c *ClientImpl) FetchItemDetail(ctx context.Context, cookiesStr, itemID string) (*ItemDetailResult, error) {
	// normalizedItemID 是去除首尾空白后的商品标识，它决定请求载荷、签名正文与来源页地址。
	normalizedItemID := strings.TrimSpace(itemID)
	if normalizedItemID == "" {
		return nil, fmt.Errorf("%w: 商品标识不能为空", ErrItemDetailInvalidItemID)
	}
	// currentCookies 保存本轮请求实际使用的凭证，只在内存中流转，禁止写入日志或错误。
	currentCookies := cookiesStr
	// session 是同一业务请求内共享 Cookie 更新的可选会话；存在时以其合并状态为准。
	if session := cookieSessionFromContext(ctx); session != nil {
		currentCookies, _, _ = session.State()
	}
	// lastFailure 保存最后一次失败原因，供令牌重试耗尽时回传调用方。
	var lastFailure error
	// attempt 是含首次在内的签名令牌恢复轮次序号。
	for attempt := 0; attempt < itemDetailMaxAttempts; attempt++ {
		// previousCookies 记录本次请求前的凭证，用于判断响应是否下发了新签名令牌。
		previousCookies := currentCookies
		// result、updatedCookies、requestErr 分别是单次请求的成功结果、吸收 Set-Cookie 后的凭证与失败原因。
		result, updatedCookies, requestErr := c.fetchItemDetailOnce(ctx, currentCookies, normalizedItemID)
		if updatedCookies != "" {
			currentCookies = updatedCookies
		}
		if requestErr == nil {
			result.UpdatedCookies = currentCookies
			return result, nil
		}
		lastFailure = requestErr
		// 详情是只读操作：除签名令牌过期外没有任何失败值得重试，
		// 风控、会话失效、参数无效与上游畸形响应都在这里立即返回，绝不自动重放。
		if !IsMTopTokenExpiredErr(requestErr) {
			return nil, requestErr
		}
		if attempt == itemDetailMaxAttempts-1 {
			break
		}
		// 响应未下发新令牌时主动刷新一次，避免用同一个过期签名重复请求。
		if !mtopTokenCookieChanged(previousCookies, currentCookies) {
			// refreshed、refreshErr 分别是令牌主动刷新结果与刷新失败原因。
			refreshed, refreshErr := c.RefreshTokenContext(ctx, currentCookies)
			if refreshErr != nil {
				return nil, fmt.Errorf("商品详情 token 过期且刷新失败: %w", refreshErr)
			}
			if refreshed != nil && refreshed.UpdatedCookies != "" {
				currentCookies = refreshed.UpdatedCookies
			}
		}
		// sleepErr 保存重试间隔等待被上下文取消的原因；取消后不得继续发起平台请求。
		if sleepErr := sleepCtx(ctx, MTopRetryGap); sleepErr != nil {
			return nil, fmt.Errorf("商品详情重试等待被取消: %w", sleepErr)
		}
	}
	return nil, fmt.Errorf("商品详情 token 重试失败: %w", lastFailure)
}

// fetchItemDetailOnce 执行一次已签名的商品详情请求并判定平台结果。
//
// 成功要求 MTOP ret 成功且 data 为对象；ret 成功但 data 缺失或为 null 属于上游畸形响应，按解析类失败处理。
// 返回值依次为成功结果、吸收 Set-Cookie 后的凭证与失败原因。
func (c *ClientImpl) fetchItemDetailOnce(ctx context.Context, cookiesStr, itemID string) (*ItemDetailResult, string, error) {
	// endpoint 是生产官方地址或测试注入的本地替身地址。
	endpoint := strings.TrimSpace(itemDetailEndpoint)
	if endpoint == "" {
		endpoint = ItemDetailAPI
	}
	// referer 是本次请求的来源页；详情由商品详情页触发，来源页与 Origin 必须同源，否则可能触发风控。
	referer := itemDetailPagePrefix + url.QueryEscape(itemID)
	// signingCookies、requestCookies 分别是参与签名的 Cookie 和随请求发送的 Cookie；两者都禁止输出。
	signingCookies, requestCookies := mtopRequestCookies(ctx, cookiesStr, referer, endpoint)
	// token 是从 Cookie 提取的 MTOP 签名令牌；为空说明凭证缺少 _m_h5_tk，无法签名。
	token := protocol.SignToken(signingCookies)
	if token == "" {
		// 令牌缺失时请求在本地就被拦下，平台收不到任何数据；给出令牌过期分类供外层恢复重试。
		return nil, cookiesStr, &MTopResponseError{Kind: MTopErrorTokenExpired, API: itemDetailAPIName, Detail: "cookie 缺少 _m_h5_tk"}
	}
	// rawData、marshalErr 分别是序列化后的请求原文与理论上仅可能由未来字段变更引入的错误。
	rawData, marshalErr := json.Marshal(map[string]any{"itemId": itemID})
	if marshalErr != nil {
		return nil, cookiesStr, fmt.Errorf("序列化商品详情请求: %w", marshalErr)
	}
	// dataValue 是同时参与签名与请求体拼接的 data 参数原文；两者必须逐字节一致，否则平台验签失败。
	dataValue := string(rawData)
	// timestamp 是签名使用的毫秒时间戳文本，必须与签名取自同一次取值。
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	// signature 是按时间戳、令牌与正文生成的请求签名，禁止回显。
	signature := protocol.GenerateSign(timestamp, token, dataValue)
	// query 是 MTOP H5 网关要求的查询参数；历史实测的 pc.detail 请求不携带 spm_pre 与 log_id。
	query := url.Values{}
	query.Set("jsv", "2.7.2")
	query.Set("appKey", protocol.SignAppKey)
	query.Set("t", timestamp)
	query.Set("sign", signature)
	query.Set("v", itemDetailVersion)
	query.Set("type", "originaljson")
	query.Set("accountSite", "xianyu")
	query.Set("dataType", "json")
	query.Set("timeout", "20000")
	query.Set("api", itemDetailAPIName)
	query.Set("sessionOption", "AutoLoginOnly")
	query.Set("spm_cnt", itemDetailSPMCnt)
	// request、requestErr 是带取消语义的表单 POST 请求与构造失败原因。
	request, requestErr := http.NewRequestWithContext(ctx, http.MethodPost,
		endpoint+"?"+query.Encode(),
		strings.NewReader("data="+url.QueryEscape(dataValue)))
	if requestErr != nil {
		return nil, cookiesStr, requestErr
	}
	setCommonHeaders(request, requestCookies)
	// setCommonHeaders 写死官网首页来源；详情必须覆盖为商品详情页，否则来源与真实触发页不一致。
	request.Header.Set("Referer", referer)
	// parsedReferer、parseErr 是来源页的解析结果与解析失败原因；解析失败时保留首页来源而不是伪造同源。
	if parsedReferer, parseErr := url.Parse(referer); parseErr == nil && parsedReferer.Scheme != "" && parsedReferer.Host != "" {
		request.Header.Set("Origin", parsedReferer.Scheme+"://"+parsedReferer.Host)
	}
	// response、doErr 是平台 HTTP 响应与传输错误；出站必须经过节流传输路径。
	response, doErr := c.httpClientWithTimeout(itemDetailTimeout).Do(request)
	if doErr != nil {
		return nil, cookiesStr, fmt.Errorf("商品详情请求失败: %w", doErr)
	}
	defer response.Body.Close()
	// updatedCookies 是吸收平台 Set-Cookie 后的最新凭证。
	updatedCookies := absorbMTopResponseCookies(ctx, cookiesStr, response)
	// body、readErr 是受限长度的响应正文与读取失败原因。
	body, readErr := readMTopBody(response)
	if readErr != nil {
		return nil, updatedCookies, c.mtopResponseFailureWithCause(itemDetailAPIName, response.StatusCode, nil, "读取响应失败", readErr)
	}
	// decoded 是商品详情响应的最小解析结构；Data 为 nil 表示平台未给出对象形态的详情事实。
	var decoded struct {
		// Ret 承载平台返回码，用于成功、风控、会话、令牌与业务拒绝分类；原始文本禁止对外传播。
		Ret []string `json:"ret"`
		// Data 承载平台商品详情事实；缺失或为 null 时按上游畸形响应处理。
		Data map[string]any `json:"data"`
	}
	// decodeErr 是响应 JSON 解析失败原因；非 JSON 正文属于上游畸形响应。
	if decodeErr := json.Unmarshal(body, &decoded); decodeErr != nil {
		return nil, updatedCookies, c.mtopResponseFailureWithCause(itemDetailAPIName, response.StatusCode, nil, "JSON 解析失败", decodeErr)
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, updatedCookies, c.mtopResponseFailure(itemDetailAPIName, response.StatusCode, decoded.Ret, "HTTP 状态异常")
	}
	if !hasMTopSuccess(decoded.Ret) {
		return nil, updatedCookies, c.mtopResponseFailure(itemDetailAPIName, http.StatusOK, decoded.Ret, "")
	}
	// ret 成功但 data 缺失或为 null：传 ret=nil 与非空诊断，使统一分类落到解析类（上游畸形）而不是业务拒绝。
	if decoded.Data == nil {
		return nil, updatedCookies, c.mtopResponseFailure(itemDetailAPIName, http.StatusOK, nil, "平台未返回商品详情 data 对象")
	}
	return parseItemDetailResult(decoded.Data, itemID), updatedCookies, nil
}

// parseItemDetailResult 把平台详情 data 对象解析成采购/选品可用的只读视图。
// 所有可选字段缺失时保持零值而不是报错；字段名候选覆盖历史实测键与容错推断键，
// 真实平台响应形状未经真实账号实测的部分以候选键容错，不得据此推断平台契约。
func parseItemDetailResult(data map[string]any, itemID string) *ItemDetailResult {
	// itemNode 是商品主体对象；缺失时按空对象容错。
	itemNode := marketNestedMap(data, "itemDO")
	// sellerNode 是卖家对象；缺失时按空对象容错。
	sellerNode := marketNestedMap(data, "sellerDO")
	// itemSources 是商品级字段的候选来源，itemDO 优先于 data 顶层。
	itemSources := []map[string]any{itemNode, data}
	// specSources 是多规格与规格属性判定的候选来源，覆盖商品主体、data 顶层与各级 SKU 容器。
	specSources := []map[string]any{itemNode, data,
		marketNestedMap(itemNode, "skuDO"), marketNestedMap(itemNode, "skuBase"), marketNestedMap(itemNode, "skuModel"),
		marketNestedMap(data, "skuDO"), marketNestedMap(data, "skuBase"), marketNestedMap(data, "skuModel")}
	// sellerSources 是卖家字段的候选来源；好评率可能挂在 sellerDO 的评分子对象下。
	sellerSources := []map[string]any{sellerNode, marketNestedMap(sellerNode, "sellerRateDO"), data}
	// priceText、priceCents 是主展示价原文与金额；第三个返回值（是否可解析）在区间回落时不需要区分，丢弃。
	priceText, priceCents, _ := itemDetailPriceFrom(itemSources)
	// skus、skuMin、skuMax、rangeFound 是规格视图与可解析规格价区间及其是否存在。
	skus, skuMin, skuMax, rangeFound := parseItemDetailSKUs(itemDetailRawSKUs(data))
	// minCents、maxCents 是最终价格区间；没有可解析规格价时回落到主价。
	minCents, maxCents := priceCents, priceCents
	if rangeFound {
		minCents, maxCents = skuMin, skuMax
	}
	// itemStatus 是平台商品状态原文；空串表示平台未给出状态。
	itemStatus := marketFirstString(itemSources, "itemStatus", "status", "auctionStatus")
	// afterSalesText 先取商品级售后专名字段；缺失时再取独立售后对象内的通用文本字段，
	// 避免把商品描述误当成售后说明。
	afterSalesText := marketFirstString(itemSources, "afterSalesText", "afterSales", "afterSale", "servicePromise", "guarantee")
	if afterSalesText == "" {
		afterSalesText = marketFirstString([]map[string]any{marketNestedMap(itemNode, "afterSalesDO"), marketNestedMap(data, "afterSalesDO")}, "text", "desc", "title", "content")
	}
	// result 是本次解析出的只读详情视图。
	result := &ItemDetailResult{
		ItemID:         itemDetailFirstText(itemSources, "itemId", "id"),
		Title:          marketFirstString(itemSources, "title", "itemTitle", "name"),
		Description:    marketFirstString(itemSources, "desc", "description", "itemDesc", "content"),
		AfterSalesText: afterSalesText,
		PriceText:      priceText,
		PriceCents:     priceCents,
		MinPriceCents:  minCents,
		MaxPriceCents:  maxCents,
		MultiSpec:      itemDetailMultiSpec(specSources, len(skus)),
		SKUs:           skus,
		Quantity:       marketFirstInt(itemSources, "quantity", "stock", "canBookCount", "sellableQuantity", "amountOnSale"),
		ItemStatus:     itemStatus,
		OnSale:         itemDetailOnSale(itemSources, itemStatus),
		SellerID:       itemDetailFirstText(sellerSources, "sellerId", "userId", "sellerUserId"),
		SellerNick:     marketFirstString(sellerSources, "nick", "sellerNick", "nickname", "snsNick"),
		SellerGoodRate: itemDetailFirstText(sellerSources, "goodRate", "goodRatePercent", "praiseRate", "positiveRate"),
	}
	if result.ItemID == "" {
		result.ItemID = itemID
	}
	return result
}

// itemDetailFirstText 按候选来源顺序返回第一个非空文本，保留浮点数的小数部分。
// 它与 marketFirstString 的区别是不经过 mtopString 的整数截断，卖家标识、价格与好评率等数值字段必须用它。
func itemDetailFirstText(sources []map[string]any, keys ...string) string {
	// source 是当前候选字段映射。
	for _, source := range sources {
		// key 是当前来源中待尝试的候选字段名。
		for _, key := range keys {
			// value 是候选字段保留小数并去除首尾空白后的文本。
			if value := strings.TrimSpace(marketValueText(source[key])); value != "" {
				return value
			}
		}
	}
	return ""
}

// itemDetailPriceFrom 从候选来源解析展示价格：返回首个非空价格原文、首个可解析为分的金额与是否找到可解析金额。
// 平台可能把价格放在不同字段或给出「面议」等不可解析文案，因此文本与金额分别取首个可用值；
// 第三个返回值区分「合法 0 元」与「没有可解析价格」，禁止用 0 当缺失哨兵。
func itemDetailPriceFrom(sources []map[string]any) (string, int64, bool) {
	// priceText 保存首个非空价格原文，可能是「面议」等不可解析文案。
	var priceText string
	// priceCents 保存首个可解析为分的金额，单位是分。
	var priceCents int64
	// priceParsed 标记是否找到可解析金额，用于区分合法 0 元与价格缺失。
	priceParsed := false
	// source 是当前候选字段映射，越具体的来源越靠前。
	for _, source := range sources {
		// key 是当前来源中待尝试的价格候选字段名。
		for _, key := range itemDetailPriceKeys {
			// raw、exists 是候选字段的原始值及其是否存在。
			raw, exists := source[key]
			if !exists {
				continue
			}
			// candidate 是候选值保留小数并去空白后的文本；非空且尚未取到原文时记录为展示价原文。
			if candidate := strings.TrimSpace(marketValueText(raw)); candidate != "" && priceText == "" {
				priceText = candidate
			}
			if !priceParsed {
				// value、ok 是把候选值解析为分的结果；无法解析时继续尝试下一个候选。
				if value, ok := marketPriceCents(marketValueText(raw)); ok {
					priceCents, priceParsed = value, true
				}
			}
			if priceText != "" && priceParsed {
				return priceText, priceCents, true
			}
		}
	}
	return priceText, priceCents, priceParsed
}

// itemDetailRawSKUs 返回平台详情中第一个出现的 SKU 数组原文；找不到任何 SKU 数组时返回 nil。
// 候选位置按 itemDO → SKU 容器（skuDO/skuBase/skuModel）→ data 顶层的顺序尝试，键名覆盖历史实测与容错推断。
func itemDetailRawSKUs(data map[string]any) []any {
	// itemNode 是商品主体对象；SKU 数组最常挂在它下面。
	itemNode := marketNestedMap(data, "itemDO")
	// containers 是可能承载 SKU 数组的对象来源，越具体越靠前。
	containers := []map[string]any{itemNode}
	// containerKey 遍历 SKU 容器的候选键名。
	for _, containerKey := range []string{"skuDO", "skuBase", "skuModel"} {
		containers = append(containers, marketNestedMap(itemNode, containerKey), marketNestedMap(data, containerKey))
	}
	containers = append(containers, data)
	// container 是当前候选对象。
	for _, container := range containers {
		// key 遍历 SKU 数组的候选键名。
		for _, key := range []string{"skuList", "skus", "skuInfoList"} {
			// list、ok 是候选 SKU 数组及其类型是否合法。
			if list, ok := container[key].([]any); ok {
				return list
			}
		}
	}
	return nil
}

// parseItemDetailSKUs 把 SKU 数组原文解析成规格视图，并给出可解析规格价的区间。
// 非对象元素直接跳过；第四个返回值区分「没有任何可解析规格价」与「区间恰好为 0」，缺失时区间由调用方回落到主价。
func parseItemDetailSKUs(raw []any) ([]ItemDetailSKU, int64, int64, bool) {
	// skus 保存解析成功的规格视图，按平台返回顺序排列。
	skus := make([]ItemDetailSKU, 0, len(raw))
	// minCents、maxCents 是可解析规格价的区间上下限，单位是分。
	var minCents, maxCents int64
	// rangeFound 标记是否存在可解析规格价，用于区分区间恰好为 0 与规格价缺失。
	rangeFound := false
	// entry 遍历平台返回的每个 SKU 原文。
	for _, entry := range raw {
		// skuNode、ok 是当前 SKU 的对象映射及其类型是否合法；非对象元素不携带可解析规格事实。
		skuNode, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		// priceText、priceCents、priceParsed 是该规格的展示价原文、金额与是否可解析。
		priceText, priceCents, priceParsed := itemDetailPriceFrom([]map[string]any{skuNode})
		// sku 是当前规格的解析结果。
		sku := ItemDetailSKU{
			SKUID:      marketFirstString([]map[string]any{skuNode}, "skuId", "id"),
			SpecText:   itemDetailSpecText(skuNode),
			PriceText:  priceText,
			PriceCents: priceCents,
			Quantity:   marketFirstInt([]map[string]any{skuNode}, "quantity", "stock", "canBookCount", "sellableQuantity"),
		}
		skus = append(skus, sku)
		if !priceParsed {
			continue
		}
		if !rangeFound || priceCents < minCents {
			minCents = priceCents
		}
		if !rangeFound || priceCents > maxCents {
			maxCents = priceCents
		}
		rangeFound = true
	}
	return skus, minCents, maxCents, rangeFound
}

// itemDetailSpecText 提取单个 SKU 的规格描述文本。
// 优先使用平台直接给出的规格文本字段；缺失时把 props/properties 等规格数组按「规格名:规格值」拼接，
// 数组元素可能是对象（name/value）或纯文本，全部缺失时返回空串而不是猜测规格。
func itemDetailSpecText(skuNode map[string]any) string {
	// direct 是平台直接给出的规格文本；存在时不再拼接数组。
	if direct := marketFirstString([]map[string]any{skuNode}, "specText", "skuText", "specName", "skuName", "propText", "title", "name"); direct != "" {
		return direct
	}
	// key 遍历规格数组的候选键名。
	for _, key := range []string{"props", "properties", "skuProps", "specProps"} {
		// list、ok 是候选规格数组及其类型是否合法。
		list, ok := skuNode[key].([]any)
		if !ok || len(list) == 0 {
			continue
		}
		// parts 保存每个规格项的「名:值」文本。
		parts := make([]string, 0, len(list))
		// element 遍历规格数组的每个元素。
		for _, element := range list {
			// part 是当前规格项的文本；空文本不进入拼接。
			if part := itemDetailSpecPartText(element); part != "" {
				parts = append(parts, part)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, ";")
		}
	}
	return ""
}

// itemDetailSpecPartText 把单个规格项转成文本：对象按「规格名:规格值」拼接，纯文本原样返回。
// 规格名与规格值都缺失时返回空串；只有值没有名时只返回值，避免输出「:值」这类残缺文本。
func itemDetailSpecPartText(element any) string {
	// node、ok 是规格项的对象映射及其类型是否合法。
	node, ok := element.(map[string]any)
	if !ok {
		// text 是非对象规格项的文本形态；平台偶尔直接下发字符串规格。
		return strings.TrimSpace(marketValueText(element))
	}
	// name 是规格维度名（如「颜色」），缺失时仅展示规格值。
	name := marketFirstString([]map[string]any{node}, "name", "propName", "key", "specName")
	// value 是规格值（如「黑色」），是规格展示文本的主体。
	value := marketFirstString([]map[string]any{node}, "value", "propValue", "valueName", "text", "specValue")
	switch {
	case name != "" && value != "":
		return name + ":" + value
	case value != "":
		return value
	default:
		return name
	}
}

// itemDetailMultiSpec 判定商品是否多规格：显式标记、解析出的 SKU 数量与规格属性数组任一成立即判定多规格。
// 全部事实缺失时按单规格处理（false），调用方不得把 false 当成平台明确否认多规格。
func itemDetailMultiSpec(sources []map[string]any, skuCount int) bool {
	// source 是当前候选对象。
	for _, source := range sources {
		// key 遍历多规格显式标记的候选键名（历史实测键）。
		for _, key := range []string{"multiSKU", "isMultiSKU", "isMultiSpec", "multipleSKU"} {
			// raw、exists 是候选标记的原始值及其是否存在；明确为真时直接采信。
			if raw, exists := source[key]; exists && mtopBool(raw) {
				return true
			}
		}
	}
	if skuCount > 1 {
		return true
	}
	// source 再次遍历候选对象，检查规格属性数组是否非空。
	for _, source := range sources {
		// key 遍历规格属性数组的候选键名。
		for _, key := range []string{"skuProps", "skuProperties", "specProps", "specifications"} {
			// list、ok 是候选规格属性数组及其类型是否合法。
			if list, ok := source[key].([]any); ok && len(list) > 0 {
				return true
			}
		}
	}
	return false
}

// itemDetailOnSale 判定商品是否在售：优先采用平台显式在售标记，其次按 itemStatus=="0" 推断。
// 两类事实都缺失时返回 false，表示「无法确认在售」，调用方不得把它当成确定下架。
func itemDetailOnSale(sources []map[string]any, itemStatus string) bool {
	// source 是当前候选对象。
	for _, source := range sources {
		// key 遍历显式在售标记的候选键名。
		for _, key := range []string{"onSale", "isOnSale", "online", "isOnline"} {
			// raw、exists 是候选标记的原始值及其是否存在；平台显式给出时以其为准。
			if raw, exists := source[key]; exists {
				return mtopBool(raw)
			}
		}
	}
	return itemStatus == "0"
}
