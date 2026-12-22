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

// SoldOrdersStandardAPI 是个人号可用的通用已售订单列表端点。
const SoldOrdersStandardAPI = "https://h5api.m.goofish.com/h5/mtop.taobao.idle.trade.sold.get/5.0/"

// standardSoldOrdersReferer 是通用已售订单请求的来源页，不使用卖家工作台域名。
const standardSoldOrdersReferer = "https://h5.m.goofish.com/"

// standardSoldOrdersPageStep 是通用已售订单接口的平台固定页大小；调用方只请求第 1 页。
const standardSoldOrdersPageStep = 10

// StandardSoldOrderFetcher 是订单同步在无卖家工作台权限时使用的可选回退能力，不扩大基础 Client 契约。
type StandardSoldOrderFetcher interface {
	// FetchStandardSoldOrdersPage 读取通用已售订单列表的指定页（页码从 1 开始）。
	// cookies 只用于本次请求，禁止写入日志或错误；pageSize 会被限制在平台允许范围内。
	FetchStandardSoldOrdersPage(ctx context.Context, cookies string, pageNumber, pageSize int) (*SoldOrdersPage, error)
}

var _ StandardSoldOrderFetcher = (*ClientImpl)(nil)

// IsMerchantPermissionDeniedErr 判断 err 是否明确表示账号无卖家工作台接口权限。
// 只匹配系统或业务层的权限拒绝；风控、Session 过期、Token 过期、网络故障和未分类错误一律返回 false，禁止据此回退。
func IsMerchantPermissionDeniedErr(err error) bool {
	if err == nil || IsRiskVerificationErr(err) || IsSessionExpiredErr(err) || IsMTopTokenExpiredErr(err) {
		return false
	}
	// responseErr 是结构化的 MTOP 平台响应错误，未分类文本不能证明无权限。
	var responseErr *MTopResponseError
	if !errors.As(err, &responseErr) {
		return false
	}
	if responseErr.Kind != MTopErrorSystem && responseErr.Kind != MTopErrorBusiness {
		return false
	}
	// item 是平台返回码数组中的单条原始错误标记。
	for _, item := range responseErr.Ret {
		// upper 是大写化后的单条错误标记，用于匹配固定权限错误码。
		upper := strings.ToUpper(strings.TrimSpace(item))
		if strings.Contains(upper, "PERMISSION_EXCEPTION") || strings.Contains(upper, "NO_PERMISSION") {
			return true
		}
		if strings.Contains(item, "无权限访问") || strings.Contains(item, "无权访问") {
			return true
		}
	}
	return false
}

// FetchStandardSoldOrdersPage 用 c 的通用已售端点读取第 pageNumber 页。
// ctx 控制取消并可携带 Cookie 会话；cookies 是仅用于请求的明文兼容凭证。
// 仅 MTOP 签名 Token 过期时刷新后重试；风控、Session 过期和其他错误立即返回。
func (c *ClientImpl) FetchStandardSoldOrdersPage(ctx context.Context, cookies string, pageNumber, pageSize int) (*SoldOrdersPage, error) {
	// currentCookies 保存本轮请求实际使用的 Cookie，禁止写入日志或错误。
	currentCookies := cookies
	// session 用于吸收没有显式会话的调用方收到的 Set-Cookie。
	if session := cookieSessionFromContext(ctx); session != nil {
		currentCookies, _, _ = session.State()
	} else {
		ctx, _ = WithFlatCookieSession(ctx, currentCookies)
	}
	// lastFailure 保存 Token 重试耗尽时最后一次平台失败。
	var lastFailure error
	// attempt 是含首次请求在内的尝试序号，最多 4 次。
	for attempt := 0; attempt < 4; attempt++ {
		// page、err 保存一次通用订单列表请求的结果。
		page, err := c.fetchStandardSoldOrdersPageOnce(ctx, currentCookies, pageNumber, pageSize)
		if err == nil {
			return page, nil
		}
		if !IsMTopTokenExpiredErr(err) {
			return nil, err
		}
		lastFailure = err
		if attempt == 3 {
			break
		}
		// previousCookies 用于判断当前会话是否已经吸收响应下发的新签名 Cookie。
		previousCookies := currentCookies
		// updatedSession 用于读取响应刚吸收的最新 Cookie。
		if updatedSession := cookieSessionFromContext(ctx); updatedSession != nil {
			currentCookies, _, _ = updatedSession.State()
		}
		if !mtopTokenCookieChanged(previousCookies, currentCookies) {
			// refreshed、refreshErr 保存主动刷新 MTOP 签名 Token 的结果及错误。
			refreshed, refreshErr := c.RefreshTokenContext(ctx, currentCookies)
			if refreshErr != nil {
				return nil, fmt.Errorf("通用订单列表 Token 过期且刷新失败: %w", refreshErr)
			}
			currentCookies = refreshed.UpdatedCookies
		}
		// sleepErr 表示两次平台请求之间等待期间的取消错误。
		if sleepErr := sleepCtx(ctx, MTopRetryGap); sleepErr != nil {
			return nil, sleepErr
		}
	}
	return nil, fmt.Errorf("通用订单列表接口 Token 重试失败: %w", lastFailure)
}

// fetchStandardSoldOrdersPageOnce 执行一次通用已售订单请求；出站请求经过 c.httpClient 的账号级节流。
func (c *ClientImpl) fetchStandardSoldOrdersPageOnce(ctx context.Context, cookies string, pageNumber, pageSize int) (*SoldOrdersPage, error) {
	if pageNumber < 1 {
		pageNumber = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = standardSoldOrdersPageStep
	}
	// endpoint 优先使用测试覆盖地址，生产默认使用官方通用已售端点。
	endpoint := c.SoldOrdersStandardURL
	if endpoint == "" {
		endpoint = SoldOrdersStandardAPI
	}
	// signingCookies 用于签名，requestCookies 是按实际请求 URL 筛选的明文凭证；两者均禁止输出。
	signingCookies, requestCookies := mtopRequestCookies(ctx, cookies, standardSoldOrdersReferer, endpoint)
	// token 是仅在当前请求内参与签名的明文令牌，禁止记录。
	token := protocol.SignToken(signingCookies)
	if token == "" {
		return nil, &MTopResponseError{Kind: MTopErrorTokenExpired, API: "通用订单列表接口", Detail: "cookie 缺少 _m_h5_tk，无法获取订单列表"}
	}
	// payload 是通用已售订单接口的查询参数；个人号回退只请求第 1 页。
	payload := map[string]any{
		"pageNumber":  pageNumber,
		"orderStatus": "ALL",
		"offsetRow":   (pageNumber - 1) * pageSize,
		"rowsPerPage": pageSize,
	}
	// rawPayload、err 是分页参数序列化结果及错误，不包含凭证。
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	// dataVal 是参与签名并提交的平台查询参数文本。
	dataVal := string(rawPayload)
	// timestamp 是当前请求签名使用的 Unix 毫秒时间。
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	// sign 是请求签名，禁止在错误中回显请求 URL。
	sign := protocol.GenerateSign(timestamp, token, dataVal)
	// req、err 是带取消上下文的请求及构造错误；错误只暴露固定诊断。
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"?"+buildStandardSoldOrdersQuery(timestamp, sign), strings.NewReader("data="+url.QueryEscape(dataVal)))
	if err != nil {
		return nil, errors.New("通用订单列表请求地址无效")
	}
	setCommonHeaders(req, requestCookies)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", "https://h5.m.goofish.com")
	req.Header.Set("Referer", standardSoldOrdersReferer)

	// hc 复用客户端已配置的超时、传输和账号级节流。
	hc := c.httpClient()
	// resp、err 保存平台 HTTP 响应及传输错误，不向上层泄漏含签名的 URL。
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("通用订单列表请求失败")
	}
	defer resp.Body.Close()
	absorbMTopResponseCookies(ctx, cookies, resp)
	// raw、err 保存受大小上限保护的响应体和读取错误；正文仅用于解析，禁止回显。
	raw, err := readMTopBody(resp)
	if err != nil {
		return nil, c.mtopResponseFailureWithCause("通用订单列表接口", resp.StatusCode, nil, "读取响应失败", err)
	}
	// decoded 接收通用已售接口平铺在 data 下的订单数组和分页标志。
	var decoded struct {
		// Ret 用于平台成功或会话失效分类，原始文本禁止传播。
		Ret []string `json:"ret"`
		// Data 承载通用已售订单分页数据。
		Data struct {
			// Items 是平铺订单数组；成功且省略该字段按空列表处理，显式非法类型才报错。
			Items json.RawMessage `json:"items"`
			// NextPage 是平铺在 data 层的分页标志。
			NextPage json.RawMessage `json:"nextPage"`
			// TotalCount 是平台返回的总量提示，不参与分页完整性判断。
			TotalCount int `json:"totalCount"`
		} `json:"data"`
	}
	// decodeErr 保存 JSON 语法或结构错误，错误值可能含平台输入，不能直接传播。
	if decodeErr := json.Unmarshal(raw, &decoded); decodeErr != nil {
		return nil, c.mtopResponseFailureWithCause("通用订单列表接口", resp.StatusCode, nil, "JSON 解析失败", decodeErr)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, c.mtopResponseFailure("通用订单列表接口", resp.StatusCode, decoded.Ret, "HTTP 状态异常")
	}
	if !hasMTopSuccess(decoded.Ret) {
		return nil, c.mtopResponseFailure("通用订单列表接口", resp.StatusCode, decoded.Ret, "平台 ret 未包含 SUCCESS")
	}
	// rawItems 保存解码后的单条订单原始 JSON；成功且省略 items 视为空列表。
	var rawItems []json.RawMessage
	switch {
	case len(decoded.Data.Items) == 0 || strings.TrimSpace(string(decoded.Data.Items)) == "null":
		rawItems = nil
	default:
		// itemsErr 保存订单数组类型不合法时的解码错误。
		if itemsErr := json.Unmarshal(decoded.Data.Items, &rawItems); itemsErr != nil {
			return nil, fmt.Errorf("通用订单列表响应 items 非法: %w", c.mtopResponseFailure("通用订单列表接口", resp.StatusCode, decoded.Ret, "响应 data.items 非法"))
		}
	}
	// nextPage、nextPageValid 校验分页标志；字段省略按没有下一页处理，未知形状不得静默视为结束。
	nextPage, nextPageValid := standardSoldOrdersNextPage(decoded.Data.NextPage)
	if !nextPageValid {
		return nil, fmt.Errorf("通用订单列表响应 nextPage 类型非法: %w", c.mtopResponseFailure("通用订单列表接口", resp.StatusCode, decoded.Ret, "响应 data.nextPage 类型非法"))
	}
	if nextPage && len(rawItems) == 0 {
		return nil, fmt.Errorf("通用订单列表第 %d 页为空页但 nextPage 为真，分页不完整: %w", pageNumber, c.mtopResponseFailure("通用订单列表接口", resp.StatusCode, decoded.Ret, "空页仍要求继续分页"))
	}
	// items 保存本页解析成功的全部订单，任何条目丢失都使整页失败。
	items := make([]SoldOrder, 0, len(rawItems))
	// itemIndex 是从零开始的条目位置，rawItem 是当前待解析订单，错误仅报告位置。
	for itemIndex, rawItem := range rawItems {
		// item、ok 保存单条订单解析结果及订单号是否存在。
		item, ok := parseStandardSoldOrder(rawItem)
		if !ok {
			return nil, fmt.Errorf("通用订单列表第 %d 页第 %d 条订单解析失败，分页不完整: %w", pageNumber, itemIndex+1, c.mtopResponseFailure("通用订单列表接口", resp.StatusCode, decoded.Ret, fmt.Sprintf("第 %d 条订单结构不符合接口约定", itemIndex+1)))
		}
		items = append(items, item)
	}
	return &SoldOrdersPage{
		Items:      items,
		NextPage:   nextPage,
		TotalCount: decoded.Data.TotalCount,
	}, nil
}

// standardSoldOrdersNextPage 解析通用接口 data.nextPage 的已知布尔形状。
// 字段省略或 JSON null 表示没有下一页；其他未知形状返回不合法，避免把残缺响应当成完整快照。
func standardSoldOrdersNextPage(value json.RawMessage) (bool, bool) {
	// trimmed 是去除空白并转小写后的原始 JSON 文本。
	trimmed := strings.ToLower(strings.TrimSpace(string(value)))
	switch trimmed {
	case "", "null", "false", "0", `"false"`, `"0"`, `"no"`:
		return false, true
	case "true", "1", `"true"`, `"1"`, `"yes"`:
		return true, true
	default:
		return false, false
	}
}

// buildStandardSoldOrdersQuery 构造通用已售订单接口的查询参数串。
func buildStandardSoldOrdersQuery(timestamp, sign string) string {
	// values 是通用已售接口 5.0 协议必需的查询参数，不含凭证。
	values := url.Values{
		"jsv":           {"2.7.2"},
		"appKey":        {protocol.SignAppKey},
		"t":             {timestamp},
		"sign":          {sign},
		"v":             {"5.0"},
		"type":          {"originaljson"},
		"accountSite":   {"xianyu"},
		"dataType":      {"json"},
		"timeout":       {"20000"},
		"api":           {"mtop.taobao.idle.trade.sold.get"},
		"valueType":     {"original"},
		"sessionOption": {"AutoLoginOnly"},
	}
	return values.Encode()
}

// parseStandardSoldOrder 解析通用已售订单接口的单条平铺订单对象。
// 缺少订单号或条目不是对象时返回 false，调用方必须把整页视为不完整。
func parseStandardSoldOrder(raw json.RawMessage) (SoldOrder, bool) {
	// item 是解码后的平铺订单映射。
	var item map[string]any
	// unmarshalErr 表示订单条目不是合法 JSON 对象。
	if unmarshalErr := json.Unmarshal(raw, &item); unmarshalErr != nil || item == nil {
		return SoldOrder{}, false
	}
	// orderID 是通用接口中的订单主键 bizOrderId。
	orderID := strings.TrimSpace(mtopString(item["bizOrderId"]))
	if orderID == "" {
		return SoldOrder{}, false
	}
	// rawStatus 是平台数字状态码（1=待付款、2=待发货、3=已发货、4=交易成功、6=交易关闭）。
	rawStatus := strings.TrimSpace(mtopString(item["orderStatus"]))
	// statusMsg 是平台状态文案，用于数字码缺失时的兜底和退款识别。
	statusMsg := strings.TrimSpace(mtopString(item["orderStatusMsg"]))
	// inRefund 表示订单处于退款中，优先于普通交易状态。
	inRefund := mtopBool(item["fastRefund"]) || strings.Contains(statusMsg, "退款")
	// status 是归一化到本地订单状态机的状态。
	status := normalizeStandardSoldOrderStatus(rawStatus, statusMsg, inRefund)
	// amount 按实付金额优先提取订单金额。
	amount := firstMTopString(item, "totalFee", "amount", "auctionPrice")
	// createdAt 是归一化为 UTC 数据库文本的下单时间，与卖家工作台接口使用同一格式。
	createdAt := normalizeSoldOrderTime(mtopString(item["createTime"]))
	// quantity 是购买数量，缺省或 0 按 1 处理。
	quantity := strings.TrimSpace(mtopString(item["buyAmount"]))
	if quantity == "" || quantity == "0" {
		quantity = "1"
	}
	// receiverName、receiverPhone、receiverAddr、receiverCity 保存收货信息，物流对象缺失时均为空。
	receiverName, receiverPhone, receiverAddr, receiverCity := extractStandardReceiver(item["logisticsDO"])
	// isBargain 表示该订单是否为砍价单。
	isBargain := strings.EqualFold(strings.TrimSpace(mtopString(item["idleTradeType"])), "BARGAIN")
	if !isBargain {
		// attrs、attrsOK 是可选扩展属性映射及其是否为对象。
		if attrs, attrsOK := item["attributes"].(map[string]any); attrsOK {
			isBargain = mtopBool(attrs["isBargain"]) || strings.EqualFold(strings.TrimSpace(mtopString(attrs["priceType"])), "BARGAIN")
		}
	}
	return SoldOrder{
		OrderID:        orderID,
		ItemID:         strings.TrimSpace(mtopString(item["auctionId"])),
		BuyerID:        strings.TrimSpace(mtopString(item["buyerId"])),
		CreatedAt:      createdAt,
		OrderStatus:    status,
		Quantity:       quantity,
		Amount:         amount,
		ReceiverName:   receiverName,
		ReceiverPhone:  receiverPhone,
		ReceiverAddr:   receiverAddr,
		ReceiverCity:   receiverCity,
		IsBargain:      isBargain,
		PlatformStatus: rawStatus,
	}, true
}

// extractStandardReceiver 从通用接口的 logisticsDO 对象提取收货人、电话、完整地址和城市。
// 物流对象缺失或类型不符时四个返回值均为空，不把缺失收货信息当成解析失败。
func extractStandardReceiver(rawLogistics any) (name, phone, addr, city string) {
	// logistics、ok 是解码后的收货信息对象及其类型是否合法。
	logistics, ok := rawLogistics.(map[string]any)
	if !ok || logistics == nil {
		return "", "", "", ""
	}
	// prov 是收货省份文本。
	prov := strings.TrimSpace(mtopString(logistics["prov"]))
	city = strings.TrimSpace(mtopString(logistics["city"]))
	// area 是收货区县文本。
	area := strings.TrimSpace(mtopString(logistics["area"]))
	// detail 是街道与门牌详细地址文本。
	detail := strings.TrimSpace(mtopString(logistics["address"]))
	// addrParts 只收集非空地址片段并按省市区详细地址拼接。
	addrParts := make([]string, 0, 4)
	// part 是当前非空地址片段。
	for _, part := range []string{prov, city, area, detail} {
		if part != "" {
			addrParts = append(addrParts, part)
		}
	}
	return strings.TrimSpace(mtopString(logistics["fullName"])),
		strings.TrimSpace(mtopString(logistics["mobilePhone"])),
		strings.Join(addrParts, " "),
		city
}

// normalizeStandardSoldOrderStatus 将通用已售订单接口的数字状态码与文案归一到本地订单状态。
// inRefund 为真时直接返回退款中；无法识别的状态返回 unknown，不猜测成已完成或已取消。
func normalizeStandardSoldOrderStatus(raw, statusMsg string, inRefund bool) string {
	if inRefund {
		return "refunding"
	}
	switch strings.TrimSpace(raw) {
	case "1":
		return "processing"
	case "2":
		return "pending_ship"
	case "3":
		return "shipped"
	case "4":
		return "completed"
	case "5", "6", "7", "8":
		return "cancelled"
	}
	switch {
	case strings.Contains(statusMsg, "待发货"), strings.Contains(statusMsg, "已付款"), strings.Contains(statusMsg, "等待卖家发货"):
		return "pending_ship"
	case strings.Contains(statusMsg, "已发货"), strings.Contains(statusMsg, "发出"):
		return "shipped"
	case strings.Contains(statusMsg, "成功"), strings.Contains(statusMsg, "完成"):
		return "completed"
	case strings.Contains(statusMsg, "关闭"), strings.Contains(statusMsg, "退款成功"):
		return "cancelled"
	}
	return "unknown"
}
