// 本文件实现闲鱼 PC 站全站行情搜索端点，供转卖工作台手动选品使用。
// 频率约束：一次用户操作只对应一次平台请求，不翻页、不并发、不扇出；
// 风控、登录会话失效与令牌重试耗尽立即返回错误，不自动重试、不定时重放。
package mtop

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"xianyu-go/internal/xianyu/protocol"
)

// MarketSearchAPI 是闲鱼 PC 站全站商品搜索端点。
const MarketSearchAPI = "https://h5api.m.goofish.com/h5/mtop.taobao.idlemtopsearch.pc.search/1.0/"

// marketSearchAPIName 是全站行情搜索在 MTOP 网关注册的接口名，作为查询参数 api 的取值。
const marketSearchAPIName = "mtop.taobao.idlemtopsearch.pc.search"

// marketSearchReferer 是行情搜索请求的来源页，同时作为签名文档地址；PC 站搜索页与官网同域。
const marketSearchReferer = "https://www.goofish.com/"

// MarketSearchPageSize 是单页固定条数；一次用户操作只取一页，不翻页。
const MarketSearchPageSize = 30

// MaxMarketSearchKeywordRunes 是关键词长度上限，防止超长输入放大请求。
const MaxMarketSearchKeywordRunes = 60

// marketSearchMaxAttempts 是含首次请求在内的签名令牌恢复轮次上限；耗尽后立即返回错误，绝不定时重放。
const marketSearchMaxAttempts = 4

// marketMaxPriceMajorDigits 是价格整数部分允许的最大位数，防止超长输入在换算成分时溢出 int64。
const marketMaxPriceMajorDigits = 12

// marketSearchEndpoint 是行情搜索端点；生产为官方地址，测试可替换为本地服务。
var marketSearchEndpoint = MarketSearchAPI

// MarketSearcher 是全站行情搜索能力；由 *ClientImpl 实现，adapter 通过类型断言按需使用。
type MarketSearcher interface {
	// SearchMarketItems 读取关键词命中的第 page 页在售商品行情，页码从 1 开始。
	// cookiesStr 只用于本次请求，禁止写入日志、错误或响应；返回页的 UpdatedCookies 只能由适配器持久化。
	SearchMarketItems(ctx context.Context, cookiesStr, keyword string, page int) (*MarketSearchPage, error)
}

// 编译期保证 *ClientImpl 实现行情搜索能力。
var _ MarketSearcher = (*ClientImpl)(nil)

// MarketSearchItem 是一条在售商品行情样本；只保留选品需要的非敏感字段。
type MarketSearchItem struct {
	// ItemID 是闲鱼商品稳定标识，缺失时该条目无法定位商品，解析阶段直接丢弃。
	ItemID string
	// Title 是商品标题；平台裁剪时允许为空，选品展示需容忍空标题。
	Title string
	// PriceCents 是在售价格，单位为分，由平台价格文本用整数算术解析得到。
	PriceCents int64
	// Shipping 是运费描述原始文本，例如「包邮」或「运费 12 元」；平台未返回时保持空值。
	Shipping string
	// FreeShipping 表示是否包邮；只依据平台显式标记或运费文本识别，不在运费缺失时推断。
	FreeShipping bool
	// ImageURL 是商品主图的公开地址，协议相对地址统一补全为 HTTPS。
	ImageURL string
	// DetailURL 是商品详情页地址；平台未返回时按商品标识构造官网地址。
	DetailURL string
	// SellerID 是卖家公开标识，不包含任何账号凭证或联系方式。
	SellerID string
	// WantCount 是「想要」人数，用于衡量商品热度；平台返回营销文案无法解析时为 0。
	WantCount int
	// SoldCount 是已售数量；仅在平台返回对应字段时才有值，否则为 0。
	SoldCount int
	// ConditionText 是平台成色或新旧描述，例如「全新」「95 新」；缺失时为空。
	ConditionText string
	// Category 是平台类目文本，例如「手机数码」；平台未返回时为空串。
	// 该字段只用于展示与人工筛选，不参与预期售价校准：类目粒度远粗于具体商品，
	// 用类目中位数当预期售价会给出自信的错误价格，校准一律按关键词进行。
	Category string
	// ShippingCents 是解析为分后的运费；包邮或运费文本无法解析时为 0。
	// 0 本身不代表包邮：是否包邮以 FreeShipping 为准，运费未知时两者可能同时为 0。
	ShippingCents int64
}

// MarketSearchPage 是单页行情搜索结果。
type MarketSearchPage struct {
	// Items 保存本页通过校验的行情样本；价格无法解析或缺少商品标识的条目已被丢弃。
	Items []MarketSearchItem
	// Page 是本次请求的页码，从 1 开始。
	Page int
	// HasMore 表示平台是否还有下一页；本工具永不自动翻页，仅供前端展示。
	HasMore bool
	// TotalCount 是平台返回的结果总量，0 表示平台未提供。
	TotalCount int
	// TotalCountProvided 表示平台是否真的给出了结果总量。
	// 必须与 TotalCount 同源：只有「候选字段存在且能解析成非负整数」才为 true，
	// 因此 totalCount=0 时 provided 为 true（平台确实说命中 0 条），
	// 而字段缺失或无法解析时 provided 为 false（平台未提供，不能读成「命中 0 条」）。
	TotalCountProvided bool
	// UpdatedCookies 是合并响应 Set-Cookie 后的凭证；只能由适配器持久化，禁止日志或序列化输出。
	UpdatedCookies string
}

// SearchMarketItems 查询全站行情中关键词命中的在售商品，只返回用户请求的那一页。
// keyword 去首尾空白后必须非空且不超过 MaxMarketSearchKeywordRunes；page 小于 1 归一化为 1。
// 参数无效时直接返回错误且不发出任何平台请求；正常路径一次调用只对应一次平台请求。
// 仅签名令牌过期时按既有流程恢复重试；风控、登录会话失效与其他平台失败立即返回，不重试、不定时重放。
func (c *ClientImpl) SearchMarketItems(ctx context.Context, cookiesStr, keyword string, page int) (*MarketSearchPage, error) {
	// normalizedKeyword 是去除首尾空白后的搜索词，它决定请求载荷与签名正文。
	normalizedKeyword := strings.TrimSpace(keyword)
	if normalizedKeyword == "" || utf8.RuneCountInString(normalizedKeyword) > MaxMarketSearchKeywordRunes {
		return nil, fmt.Errorf("行情搜索关键词无效：必须非空且不超过 %d 个字符", MaxMarketSearchKeywordRunes)
	}
	// normalizedPage 是归一化后的页码；平台页码从 1 开始，非法值按第一页处理。
	normalizedPage := page
	if normalizedPage < 1 {
		normalizedPage = 1
	}
	// currentCookies 保存本轮请求实际使用的凭证，只在内存中流转，禁止写入日志或错误。
	currentCookies := cookiesStr
	// session 是同一业务请求内共享 Cookie 更新的可选会话。
	if session := cookieSessionFromContext(ctx); session != nil {
		currentCookies, _, _ = session.State()
	}
	// lastRet 保存最后一次平台返回码，供令牌重试耗尽时分类。
	var lastRet []string
	// attempt 是与现有 MTOP 接口一致的签名令牌恢复轮次序号。
	for attempt := 0; attempt < marketSearchMaxAttempts; attempt++ {
		// result、ret、updatedCookies 和 requestErr 保存单次请求的解析结果、平台返回码、最新凭证和错误。
		result, ret, updatedCookies, requestErr := c.searchMarketItemsOnce(ctx, currentCookies, normalizedKeyword, normalizedPage)
		lastRet = ret
		if requestErr == nil && result != nil {
			return result, nil
		}
		// failure 是 HTTP 成功但 MTOP ret 失败时的统一错误分类；风控与会话失效在此分支立即返回。
		failure := requestErr
		if failure == nil {
			failure = c.mtopResponseFailure("行情搜索接口", http.StatusOK, ret, "")
		}
		if !IsMTopTokenExpiredErr(failure) {
			return nil, failure
		}
		if attempt == marketSearchMaxAttempts-1 {
			break
		}
		if updatedCookies != "" {
			// tokenChanged 表示响应 Cookie 是否真的轮换了签名令牌；普通 Cookie 变化仍需调用官方刷新接口。
			tokenChanged := mtopTokenCookieChanged(currentCookies, updatedCookies)
			currentCookies = updatedCookies
			if tokenChanged {
				// sleepErr 表示令牌新 Cookie 重试间隔是否被上下文取消。
				if sleepErr := sleepCtx(ctx, MTopRetryGap); sleepErr != nil {
					return nil, sleepErr
				}
				continue
			}
		}
		// refreshed 是官方令牌端点恢复后的凭证结果。
		refreshed, refreshErr := c.RefreshTokenContext(ctx, currentCookies)
		if refreshErr != nil {
			return nil, fmt.Errorf("刷新行情搜索 token 失败: %w", refreshErr)
		}
		currentCookies = refreshed.UpdatedCookies
		// sleepErr 表示令牌重试间隔是否被上下文取消。
		if sleepErr := sleepCtx(ctx, MTopRetryGap); sleepErr != nil {
			return nil, sleepErr
		}
	}
	return nil, fmt.Errorf("行情搜索 token 重试失败: %w", c.mtopResponseFailure("行情搜索接口", http.StatusOK, lastRet, "重试次数已耗尽"))
}

// searchMarketItemsOnce 执行一次已签名的行情搜索 MTOP 请求并归一化响应。
// 出站请求经过 c.httpClient 的账号级节拍器；返回值依次为解析结果、平台返回码、吸收 Set-Cookie 后的凭证和错误。
func (c *ClientImpl) searchMarketItemsOnce(ctx context.Context, cookiesStr, keyword string, page int) (*MarketSearchPage, []string, string, error) {
	// endpoint 是生产官方地址或测试注入的本地替身地址。
	endpoint := strings.TrimSpace(marketSearchEndpoint)
	if endpoint == "" {
		endpoint = MarketSearchAPI
	}
	// signingCookies 和 requestCookies 分别用于生成签名和构建完整 Cookie 请求头，两者均禁止输出。
	signingCookies, requestCookies := mtopRequestCookies(ctx, cookiesStr, marketSearchReferer, endpoint)
	// data 是官网 PC 站全站搜索载荷；价格筛选本批次固定留空，页大小固定为 MarketSearchPageSize。
	data := map[string]any{
		"keyword":      keyword,
		"pageNumber":   page,
		"rowsPerPage":  MarketSearchPageSize,
		"propValueStr": map[string]any{"searchFilter": ""},
	}
	// rawData 和 marshalErr 是参与签名的稳定 JSON 正文及序列化错误。
	rawData, marshalErr := json.Marshal(data)
	if marshalErr != nil {
		return nil, nil, cookiesStr, marshalErr
	}
	// dataValue 是参与签名并提交到 MTOP 表单的稳定 JSON 正文。
	dataValue := string(rawData)
	// timestamp 是平台签名使用的毫秒时间戳文本。
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	// signature 是根据账号签名令牌、时间戳和正文生成的请求签名，禁止回显。
	signature := protocol.GenerateSign(timestamp, protocol.SignToken(signingCookies), dataValue)
	// requestQuery 是 MTOP H5 网关要求的查询参数。
	requestQuery := url.Values{}
	requestQuery.Set("jsv", "2.7.2")
	requestQuery.Set("appKey", protocol.SignAppKey)
	requestQuery.Set("t", timestamp)
	requestQuery.Set("sign", signature)
	requestQuery.Set("v", "1.0")
	requestQuery.Set("type", "originaljson")
	requestQuery.Set("accountSite", "xianyu")
	requestQuery.Set("dataType", "json")
	requestQuery.Set("timeout", "20000")
	requestQuery.Set("api", marketSearchAPIName)
	requestQuery.Set("sessionOption", "AutoLoginOnly")
	// request 是带取消语义的表单 POST 请求。
	request, requestErr := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"?"+requestQuery.Encode(), strings.NewReader("data="+url.QueryEscape(dataValue)))
	if requestErr != nil {
		return nil, nil, cookiesStr, requestErr
	}
	setCommonHeaders(request, requestCookies)
	request.Header.Set("Referer", marketSearchReferer)
	// response 和 doErr 保存平台 HTTP 响应及传输错误。
	response, doErr := c.httpClient().Do(request)
	if doErr != nil {
		return nil, nil, cookiesStr, fmt.Errorf("行情搜索请求失败: %w", doErr)
	}
	defer response.Body.Close()
	// updatedCookies 是吸收平台 Set-Cookie 后的最新凭证。
	updatedCookies := absorbMTopResponseCookies(ctx, cookiesStr, response)
	// body 和 readErr 是受限长度的响应正文及读取错误。
	body, readErr := readMTopBody(response)
	if readErr != nil {
		return nil, nil, updatedCookies, c.mtopResponseFailureWithCause("行情搜索接口", response.StatusCode, nil, "读取响应失败", readErr)
	}
	// decoded 是行情搜索的最小 MTOP 响应结构。
	var decoded struct {
		// Ret 承载平台返回码，用于成功、风控、会话与令牌过期分类；原始文本禁止对外传播。
		Ret []string `json:"ret"`
		// Data 承载商品数组与分页信息；字段缺失或为空都按空结果处理。
		Data map[string]any `json:"data"`
	}
	// decodeErr 表示平台响应是否为预期 JSON 结构。
	if decodeErr := json.Unmarshal(body, &decoded); decodeErr != nil {
		return nil, nil, updatedCookies, c.mtopResponseFailureWithCause("行情搜索接口", response.StatusCode, nil, "JSON 解析失败", decodeErr)
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, decoded.Ret, updatedCookies, c.mtopResponseFailure("行情搜索接口", response.StatusCode, decoded.Ret, "HTTP 状态异常")
	}
	if !hasMTopSuccess(decoded.Ret) {
		return nil, decoded.Ret, updatedCookies, nil
	}
	return &MarketSearchPage{
		Items:              parseMarketSearchItems(decoded.Data),
		Page:               page,
		HasMore:            marketSearchHasMore(decoded.Data),
		TotalCount:         marketSearchTotalCount(decoded.Data),
		TotalCountProvided: marketSearchTotalCountProvided(decoded.Data),
		UpdatedCookies:     updatedCookies,
	}, decoded.Ret, updatedCookies, nil
}

// parseMarketSearchItems 把平台 data 中的商品数组归一化为选品需要的非敏感行情样本。
// 商品数组可能出现在 resultList、items 或 cardList；数组缺失、为空或元素不是对象都按空结果处理，不报错。
// 缺少稳定商品标识或价格无法解析为分的条目被丢弃，其余条目保留。
func parseMarketSearchItems(data map[string]any) []MarketSearchItem {
	// rawItems 是平台返回的未归一化商品集合；字段缺失时为 nil，对应空结果。
	rawItems := marketRawItems(data)
	// items 预分配平台本页容量，只保存通过校验的条目。
	items := make([]MarketSearchItem, 0, len(rawItems))
	// rawItem 是当前尚未归一化的平台元素。
	for _, rawItem := range rawItems {
		// entry 是当前平台商品对象；非对象元素被忽略。
		entry, ok := rawItem.(map[string]any)
		if !ok {
			continue
		}
		// item 是归一化后的行情样本；ok 表示该条目是否可用。
		if item, ok := normalizeMarketSearchItem(entry); ok {
			items = append(items, item)
		}
	}
	return items
}

// marketRawItems 按 resultList、items、cardList 的顺序取平台商品数组。
// 三个字段都缺失、为 null 或不是数组时返回 nil；平台在没有命中商品时可能省略整个数组，这不是异常。
func marketRawItems(data map[string]any) []any {
	// key 是平台可能使用的商品数组字段名，按命中概率从高到低排列。
	for _, key := range []string{"resultList", "items", "cardList"} {
		// raw、ok 是当前字段的原始值及其是否为数组。
		if raw, ok := data[key].([]any); ok {
			return raw
		}
	}
	return nil
}

// normalizeMarketSearchItem 把单条平台结果归一化为行情样本。
// 缺少稳定商品标识或价格无法解析为分时返回 false，由调用方丢弃该条而不影响整页。
func normalizeMarketSearchItem(entry map[string]any) (MarketSearchItem, bool) {
	// sources 是按平台结构展开的候选字段映射，越具体的来源越靠前。
	sources := marketItemSources(entry)
	// itemID 是闲鱼商品稳定标识；缺失时无法定位商品也无法生成详情页，按不可用处理。
	itemID := marketFirstString(sources, "itemId", "item_id", "id", "targetId")
	if itemID == "" {
		return MarketSearchItem{}, false
	}
	// priceCents 是解析为分后的在售价格；ok 为 false 表示平台未给出可解析价格，按不猜价格处理。
	priceCents, ok := marketFirstPriceCents(sources)
	if !ok {
		return MarketSearchItem{}, false
	}
	// shippingText 是运费描述原始文本；平台未返回时保持空值，不推断运费。
	shippingText := marketFirstString(sources, "freight", "shippingFee", "postage", "expressFee", "freightText", "shippingText", "transportFee")
	// freeShipping 是包邮判定；显式标记优先于运费文本，运费缺失时不推断为包邮。
	freeShipping := marketFreeShipping(sources, shippingText)
	// shippingCents 是运费解析为分的结果；包邮强制为 0，文本无法解析时保持 0 且不代表包邮。
	shippingCents := int64(0)
	if !freeShipping {
		// parsedCents、parsedOK 是运费文本解析出的金额与是否解析成功。
		if parsedCents, parsedOK := marketShippingCents(shippingText); parsedOK {
			shippingCents = parsedCents
		}
	}
	// category 是平台类目文本；只用于展示与人工筛选，不参与预期售价校准。
	category := marketFirstString(sources, "categoryName", "catName", "category", "itemCategoryName", "itemCategory", "catDesc")
	// detailURL 是商品详情页地址；平台未返回时按稳定标识构造官网地址。
	detailURL := marketFirstString(sources, "detailUrl", "itemUrl", "shareUrl")
	if detailURL == "" {
		detailURL = "https://www.goofish.com/item?id=" + itemID
	}
	// item 是归一化后的行情样本，不包含任何账号凭证。
	item := MarketSearchItem{
		ItemID:        itemID,
		Title:         marketFirstString(sources, "title", "itemTitle", "name"),
		PriceCents:    priceCents,
		Shipping:      shippingText,
		ShippingCents: shippingCents,
		FreeShipping:  freeShipping,
		Category:      category,
		ImageURL:      normalizeChatItemImageURL(marketFirstString(sources, "picUrl", "absoluteMajorPicture", "mainPicUrl", "pic", "imageUrl", "imgUrl")),
		DetailURL:     detailURL,
		SellerID:      marketFirstString(sources, "userId", "user_id", "sellerId", "seller_id", "uid", "accountId"),
		WantCount:     marketFirstInt(sources, "wantNum", "wantCount", "want", "wantNumText", "wantCnt"),
		SoldCount:     marketFirstInt(sources, "soldCount", "soldNum", "tradedCount", "salesDesc"),
		ConditionText: marketFirstString(sources, "condition", "stuffStatus", "conditionText", "qualityText"),
	}
	return item, true
}

// marketItemSources 把一条平台结果条目展开为候选字段映射序列。
// 顺序为点击参数、主展示区扩展内容、主展示区、商品主体、外层条目：越具体的来源越靠前，
// 因此扁平形状的条目会退化为只使用自身字段，嵌套形状优先使用平台点击参数里的稳定字段。
func marketItemSources(entry map[string]any) []map[string]any {
	// sources 按上述优先级收集非空对象映射，空映射不参与取值。
	sources := make([]map[string]any, 0, 10)
	// appendSource 把非空对象映射追加为候选来源。
	appendSource := func(candidate map[string]any) {
		if len(candidate) > 0 {
			sources = append(sources, candidate)
		}
	}
	// dataNode 是条目的 data 包装层，resultList 与 cardList 两种形状都可能使用它。
	dataNode := marketNestedMap(entry, "data")
	// itemNode 是商品主体；resultList 形状把它放在 data.item 下，扁平形状缺失时回退到条目自身。
	itemNode := marketNestedMap(dataNode, "item")
	if itemNode == nil {
		itemNode = marketNestedMap(entry, "item")
	}
	// mainNode 是商品主体的主展示区，携带点击参数与扩展内容。
	mainNode := marketNestedMap(itemNode, "main")
	// clickArgs 是点击参数对象，PC 站搜索用它携带商品标识、价格与热度等稳定字段。
	clickArgs := marketNestedMap(marketNestedMap(mainNode, "clickParam"), "args")
	appendSource(clickArgs)
	appendSource(marketNestedMap(mainNode, "exContent"))
	appendSource(marketNestedMap(itemNode, "exContent"))
	appendSource(mainNode)
	appendSource(marketNestedMap(mainNode, "detailParams"))
	appendSource(itemNode)
	appendSource(marketNestedMap(itemNode, "detailParams"))
	appendSource(dataNode)
	appendSource(marketNestedMap(entry, "cardData"))
	appendSource(entry)
	return sources
}

// marketNestedMap 返回 parent 中 key 对应的对象映射；parent 为 nil、键缺失或值不是对象时返回 nil。
func marketNestedMap(parent map[string]any, key string) map[string]any {
	// nested、ok 是键对应的原始值及其是否为对象映射。
	nested, ok := parent[key].(map[string]any)
	if !ok {
		return nil
	}
	return nested
}

// marketFirstString 按候选来源顺序返回第一个非空字符串；所有来源与候选键都缺失时返回空串。
func marketFirstString(sources []map[string]any, keys ...string) string {
	// source 是当前候选字段映射。
	for _, source := range sources {
		// key 是当前来源中待尝试的候选字段名。
		for _, key := range keys {
			// value 是候选字段去除首尾空白后的文本。
			if value := strings.TrimSpace(mtopString(source[key])); value != "" {
				return value
			}
		}
	}
	return ""
}

// marketFirstInt 按候选来源顺序返回第一个能解析为非负整数的值；全部缺失或无法解析时返回 0。
func marketFirstInt(sources []map[string]any, keys ...string) int {
	// source 是当前候选字段映射。
	for _, source := range sources {
		// key 是当前来源中待尝试的候选字段名。
		for _, key := range keys {
			// raw、exists 是候选字段的原始值及其是否存在。
			raw, exists := source[key]
			if !exists {
				continue
			}
			// count、ok 是把原始值解析为人数的结果；无法解析时继续尝试下一个候选。
			if count, ok := marketCount(raw); ok {
				return count
			}
		}
	}
	return 0
}

// marketFirstPriceCents 按候选来源与候选键顺序返回第一个可解析为分的价格。
// 只在平台明确给出可解析价格时返回 true；所有候选都缺失或无法解析时返回 false，由调用方丢弃该条而不猜测价格。
func marketFirstPriceCents(sources []map[string]any) (int64, bool) {
	// source 是当前候选字段映射，越具体的来源越靠前。
	for _, source := range sources {
		// key 是当前来源中待尝试的价格候选字段名。
		for _, key := range []string{"price", "displayPrice", "reservePrice", "priceText", "salePrice", "currentPrice"} {
			// raw、exists 是候选字段的原始值及其是否存在。
			raw, exists := source[key]
			if !exists {
				continue
			}
			// cents、ok 是把候选值解析为分的结果。
			if cents, ok := marketPriceCents(marketValueText(raw)); ok {
				return cents, true
			}
		}
	}
	return 0, false
}

// marketPriceCents 把平台在售价格解析为以分为单位的整数金额。
// 接受纯整数、一到两位小数以及带货币符号或千分位的元文本，全程使用整数算术，避免浮点误差。
// 空值、无法识别的文案、负数、三位及以上小数和超长整数都判定为无法解析，返回 false 由调用方丢弃该条。
func marketPriceCents(raw string) (int64, bool) {
	// cleaned 是去掉货币符号、千分位和空白后的价格文本。
	cleaned := strings.TrimSpace(raw)
	// symbol 是当前待剥离的货币符号、单位或分隔符。
	for _, symbol := range []string{"¥", "￥", "$", "元", ",", " ", "\u00a0"} {
		cleaned = strings.ReplaceAll(cleaned, symbol, "")
	}
	// major、minor 和 hasPoint 是小数点前后的文本及其是否存在小数点。
	major, minor, hasPoint := strings.Cut(cleaned, ".")
	if !marketDigitsOnly(major) || len(major) > marketMaxPriceMajorDigits {
		return 0, false
	}
	if hasPoint && (minor == "" || len(minor) > 2 || !marketDigitsOnly(minor)) {
		return 0, false
	}
	// majorYuan、parseErr 是整数部分解析为元的数值及解析错误。
	majorYuan, parseErr := strconv.ParseInt(major, 10, 64)
	if parseErr != nil {
		return 0, false
	}
	// minorCents 是小数部分补齐两位后换算出的分；没有小数部分时为 0。
	minorCents := int64(0)
	if hasPoint {
		// padded 是补齐到两位的小数文本，例如「5」补成「50」。
		padded := minor + strings.Repeat("0", 2-len(minor))
		// parsed、parseMinorErr 是小数部分解析为分的数值及解析错误。
		parsed, parseMinorErr := strconv.ParseInt(padded, 10, 64)
		if parseMinorErr != nil {
			return 0, false
		}
		minorCents = parsed
	}
	return majorYuan*100 + minorCents, true
}

// marketDigitsOnly 判断文本是否只由 ASCII 数字组成且非空；空串返回 false，避免把缺失价格当成 0 元。
func marketDigitsOnly(text string) bool {
	// index 是当前扫描的字节下标。
	for index := 0; index < len(text); index++ {
		if text[index] < '0' || text[index] > '9' {
			return false
		}
	}
	return len(text) > 0
}

// marketValueText 把平台原始值转成保留小数位的文本，供价格与热度解析使用。
// 它与 mtopString 的区别是不截断浮点数：mtopString 会把 199.5 转成「199」，直接用于价格会丢掉角分。
func marketValueText(value any) string {
	// typed 是原始值按具体类型分支后的值；未知类型统一返回空串。
	switch typed := value.(type) {
	case string:
		return typed
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case json.Number:
		return typed.String()
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	default:
		return ""
	}
}

// marketCount 把平台热度与总量字段解析为非负整数。
// 支持纯数字、数值类型与「1.2万」这类带万单位文本；营销文案、空值、负数与异常大数都返回 false，由调用方按 0 处理。
func marketCount(value any) (int, bool) {
	// text 是把平台原始值转成并去除首尾空白后的可解析文本。
	text := strings.TrimSpace(marketValueText(value))
	// multiplier 是万单位对应的放大倍数；平台未使用万单位时保持 1。
	multiplier := 1
	if strings.HasSuffix(text, "万") {
		multiplier = 10000
		text = strings.TrimSpace(strings.TrimSuffix(text, "万"))
	}
	// digits、parseErr 是数值文本解析为浮点数的结果；非数值文案直接判定为无法解析。
	digits, parseErr := strconv.ParseFloat(text, 64)
	if parseErr != nil || digits < 0 || math.IsNaN(digits) || math.IsInf(digits, 0) {
		return 0, false
	}
	// scaled 是按万单位放大后的数值；超过 int32 范围的热度不可能是真实数据。
	scaled := digits * float64(multiplier)
	if scaled > float64(math.MaxInt32) {
		return 0, false
	}
	// count 是放大后的整数人数，只用于展示，不参与任何金额计算。
	return int(scaled), true
}

// marketFreeShipping 判断条目是否包邮。
// 优先使用平台显式布尔字段，其次识别运费文本中的「包邮」；运费文本缺失时不推断为包邮。
func marketFreeShipping(sources []map[string]any, shippingText string) bool {
	// source 是当前候选字段映射。
	for _, source := range sources {
		// key 是当前来源中待尝试的包邮候选字段名。
		for _, key := range []string{"isFreeShipping", "freeShipping", "freePostage", "isFreePostage"} {
			// raw、exists 是候选字段的原始值及其是否存在。
			if raw, exists := source[key]; exists && mtopBool(raw) {
				return true
			}
		}
	}
	return strings.Contains(shippingText, "包邮")
}

// marketShippingCents 把运费描述文本解析为以分为单位的整数金额。
// 只接受「运费类前缀 + 纯金额」的窄形态：识别不出金额时返回 false，由调用方按「运费未知」处理，
// 绝不把文本里与金额无关的数字（例如「首重1kg 12元」）当成运费，避免凭空捏造成本。
// 文本含免运费文案时返回 0 与 true；空文本返回 false，不把缺失运费当成 0 元。
func marketShippingCents(text string) (int64, bool) {
	// normalized 是去除首尾空白后的运费文本。
	normalized := strings.TrimSpace(text)
	if normalized == "" {
		return 0, false
	}
	// freeKeyword 是当前待比对的免运费文案；命中即代表运费为 0。
	for _, freeKeyword := range []string{"包邮", "免运费", "免邮", "免快递费"} {
		if strings.Contains(normalized, freeKeyword) {
			return 0, true
		}
	}
	// amountText 是剥掉运费前缀后的金额文本；前缀至多剥一次，剥完必须整段都是金额。
	amountText := normalized
	// prefix 是当前待剥离的运费前缀。
	for _, prefix := range []string{"运费", "邮费", "快递费", "快递", "邮资"} {
		if strings.HasPrefix(amountText, prefix) {
			amountText = strings.TrimPrefix(amountText, prefix)
			break
		}
	}
	// cents、ok 是金额文本解析为分的结果；解析失败说明剩余文本不是纯金额，按运费未知处理。
	cents, ok := marketPriceCents(amountText)
	if !ok {
		return 0, false
	}
	return cents, true
}

// marketSearchHasMore 读取平台是否还有下一页的分页标志。
// 本工具永不自动翻页，该值只供前端展示「还有更多结果」；字段缺失或形状未知时按没有下一页处理。
func marketSearchHasMore(data map[string]any) bool {
	// key 是平台可能使用的分页标志字段名。
	for _, key := range []string{"nextPage", "hasMore", "hasNextPage", "hasNext"} {
		// raw、exists 是候选字段的原始值及其是否存在。
		if raw, exists := data[key]; exists && mtopBool(raw) {
			return true
		}
	}
	return false
}

// marketSearchTotalCountKeys 是平台可能使用的结果总量字段名，按优先级排列。
// marketSearchTotalCount 与 marketSearchTotalCountProvided 必须共用这一份列表：
// 两个函数对「平台是否提供了总量」的判据必须逐字一致，否则会出现
// 「provided=true 但 count=0」这种自相矛盾的状态，让调用方把「未提供」误读成「命中 0 条」。
var marketSearchTotalCountKeys = []string{"totalCount", "total", "totalNum", "resultCount"}

// marketSearchTotalCount 读取平台返回的结果总量；字段缺失或无法解析时返回 0，表示平台未提供。
func marketSearchTotalCount(data map[string]any) int {
	// key 是平台可能使用的总量字段名。
	for _, key := range marketSearchTotalCountKeys {
		// raw、exists 是候选字段的原始值及其是否存在。
		raw, exists := data[key]
		if !exists {
			continue
		}
		// count、ok 是把候选值解析为非负整数的结果。
		if count, ok := marketCount(raw); ok {
			return count
		}
	}
	return 0
}

// marketSearchTotalCountProvided 判断平台是否真的给出了结果总量。
// 判据与 marketSearchTotalCount 完全同源：至少一个候选字段存在且能被 marketCount 解析成非负整数。
// 本函数不单独改变 marketSearchTotalCount 的签名，是为了不破坏既有直接调用它的回归用例；
// 两个函数共用 marketSearchTotalCountKeys 与 marketCount，修改候选字段列表时必须同步演进。
func marketSearchTotalCountProvided(data map[string]any) bool {
	// key 是平台可能使用的总量字段名。
	for _, key := range marketSearchTotalCountKeys {
		// raw、exists 是候选字段的原始值及其是否存在。
		raw, exists := data[key]
		if !exists {
			continue
		}
		// _、ok 是把候选值解析为非负整数的结果与成功标记；此处只关心是否可解析。
		if _, ok := marketCount(raw); ok {
			return true
		}
	}
	return false
}
