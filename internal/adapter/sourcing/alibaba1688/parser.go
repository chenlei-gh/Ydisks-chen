package alibaba1688

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"xianyu-go/internal/application/sourcing"
)

// maxPriceCents 限制单价换算为分后的合理上界，避免异常数字溢出 int64。
const maxPriceCents int64 = 1_000_000_000_00

// parseProductDetailResponse 解析 1688 商品详情 JSON 并归一化为 OfferDetail。
// 兼容 productInfo、result 与顶层商品对象三种包装格式；错误时绝不回显原始响应体。
func parseProductDetailResponse(body []byte, fallbackProductID string, fetchedAt time.Time) (OfferDetail, error) {
	// root 保存使用 json.Number 解码后的顶层响应对象。
	root, err := decodeJSONObject(body)
	if err != nil {
		return OfferDetail{}, &APIError{Kind: ErrKindContractMismatch, Message: "上游响应不是有效的 JSON 对象"}
	}
	// apiErr 保存从业务错误信封中识别出的脱敏错误。
	if apiErr := detectEnvelopeError(root, 0); apiErr != nil {
		return OfferDetail{}, apiErr
	}
	// product 保存提取出的商品核心对象。
	product := extractProductObject(root)
	if product == nil {
		return OfferDetail{}, &APIError{Kind: ErrKindContractMismatch, Message: "上游响应缺少商品详情对象"}
	}
	// itemID 保存优先来自上游响应的商品 ID。
	itemID := firstNonEmptyString(product, "productID", "productId", "offerId")
	if itemID == "" {
		itemID = fallbackProductID
	}
	// title 保存商品标题。
	title := firstNonEmptyString(product, "subject", "title")
	if title == "" {
		return OfferDetail{}, &APIError{Kind: ErrKindContractMismatch, Message: "上游商品详情缺少标题字段"}
	}
	// detail 初始化为包含必填基础信息的商品快照。
	detail := OfferDetail{
		Platform:     sourcing.Platform1688,
		SourceItemID: itemID,
		Title:        title,
		SourceURL:    fmt.Sprintf("https://detail.1688.com/offer/%s.html", itemID),
		Status:       firstNonEmptyString(product, "status"),
		Currency:     firstNonEmptyString(product, "currency"),
		FetchedAt:    fetchedAt,
		Images:       parseImages(product),
		SellerOpenID: firstNonEmptyString(product, "sellerOpenId", "sellerOpenID"),
	}
	if detail.Currency == "" {
		detail.Currency = "CNY"
	}
	// saleInfo 保存销售信息子对象（可能为空）。
	saleInfo := objectField(product, "saleInfo")
	detail.PriceTiers = parsePriceTiers(saleInfo)
	detail.SKUs = parseSKUOffers(product)
	detail.Shipping = parseShippingInfo(product)
	detail.MOQ = parseMOQ(product, saleInfo)
	detail.TotalStock = parseTotalStock(product, saleInfo, detail.SKUs)
	if detail.Shipping.ShippingFeeCents != nil && *detail.Shipping.ShippingFeeCents >= 0 {
		detail.ShippingCents = *detail.Shipping.ShippingFeeCents
	}
	populatePriceSummary(&detail, product, saleInfo)
	return detail, nil
}

// decodeJSONObject 使用 UseNumber 解析顶层 JSON 对象，防止大整数商品 ID 和价格丢失精度。
func decodeJSONObject(body []byte) (map[string]any, error) {
	// trimmed 保存去除空白字符后的响应体。
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("empty json")
	}
	// decoder 使用 json.Number 保留数字原始文本。
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.UseNumber()
	// out 保存解码后的顶层对象。
	var out map[string]any
	// err 保存 JSON 解码失败时的错误。
	if err := decoder.Decode(&out); err != nil {
		return nil, err
	}
	if out == nil {
		return nil, fmt.Errorf("null json")
	}
	return out, nil
}

// classifyHTTPError 根据 HTTP 状态码与可选的脱敏错误码分类上游错误，不保留原始响应正文。
func classifyHTTPError(statusCode int, body []byte) *APIError {
	// root 保存尽力解析后的错误对象（解析失败忽略，仅依赖 HTTP 状态码）。
	if root, err := decodeJSONObject(body); err == nil {
		// apiErr 保存从错误响应信封中识别出的脱敏业务错误。
		if apiErr := detectEnvelopeError(root, statusCode); apiErr != nil {
			return apiErr
		}
	}
	switch {
	case statusCode == http.StatusTooManyRequests:
		return &APIError{Kind: ErrKindRateLimited, StatusCode: statusCode, Code: strconv.Itoa(statusCode), Message: "上游接口触发限流，已停止后续请求"}
	case statusCode == http.StatusUnauthorized:
		return &APIError{Kind: ErrKindTokenInvalid, StatusCode: statusCode, Code: strconv.Itoa(statusCode), Message: "访问令牌无效或签名未通过校验"}
	case statusCode == http.StatusForbidden:
		return &APIError{Kind: ErrKindUnauthorized, StatusCode: statusCode, Code: strconv.Itoa(statusCode), Message: "无权访问目标商品或接口"}
	case statusCode == http.StatusNotFound:
		return &APIError{Kind: ErrKindNotFound, StatusCode: statusCode, Code: strconv.Itoa(statusCode), Message: "目标商品或接口不存在"}
	default:
		return &APIError{Kind: ErrKindUpstream, StatusCode: statusCode, Code: strconv.Itoa(statusCode), Message: "上游网关返回异常状态码"}
	}
}

// detectEnvelopeError 从 200 或非 200 的 JSON 响应信封中识别业务错误码并脱敏分类。
func detectEnvelopeError(root map[string]any, statusCode int) *APIError {
	// code 保存提取出的结构化错误码文本。
	code := firstNonEmptyString(root, "error_code", "errorCode", "errCode", "code")
	// rawMsg 仅在本地分类时使用，绝不原样写入返回错误信息或日志。
	rawMsg := strings.ToLower(firstNonEmptyString(root, "error_message", "errorMessage", "errMsg", "message", "error", "exception"))
	// success、hasSuccess 保存响应中显式 success 布尔字段。
	success, hasSuccess := parseBoolValue(root["success"])
	// isError 标记响应是否表达了业务失败。
	isError := (hasSuccess && !success) || (code != "" && code != "0" && code != "200")
	if !isError {
		// exceptionText 仅作为错误判定辅助，无错误码时亦需识别 1688 异常信封。
		if strings.TrimSpace(rawMsg) == "" {
			return nil
		}
		if hasSuccess && success {
			return nil
		}
	}
	if !isError && !strings.Contains(rawMsg, "error") && !strings.Contains(rawMsg, "fail") && !strings.Contains(rawMsg, "limit") && !strings.Contains(rawMsg, "invalid") && !strings.Contains(rawMsg, "denied") && !strings.Contains(rawMsg, "unauthor") && !strings.Contains(rawMsg, "not found") {
		return nil
	}
	return mapErrorCode(code, rawMsg, statusCode)
}

// mapErrorCode 把错误码与受控关键字映射为固定脱敏错误类型和中文消息。
func mapErrorCode(code, lowerMsg string, statusCode int) *APIError {
	// safeCode 仅保留简短安全字符组成的错误码，防止异常字段泄露长文本。
	safeCode := sanitizeErrorCode(code)
	// upperCode 用于大小写无关的错误码匹配。
	upperCode := strings.ToUpper(safeCode)
	switch {
	case statusCode == http.StatusTooManyRequests || containsAny(upperCode, "FLOW_LIMIT", "RATE_LIMIT", "LIMIT", "THROTTLE", "429") || containsAny(lowerMsg, "rate limit", "flow limit", "too many", "limit exceeded", "被挤爆", "限流"):
		return &APIError{Kind: ErrKindRateLimited, StatusCode: statusCode, Code: safeCode, Message: "上游接口触发限流或风控，已停止后续请求"}
	case statusCode == http.StatusUnauthorized || containsAny(upperCode, "TOKEN", "SIGN", "SIGNATURE", "401", "GW_INVALID_APP") || containsAny(lowerMsg, "invalid token", "token expired", "access_token", "signature", "invalid sign", "令牌", "签名"):
		return &APIError{Kind: ErrKindTokenInvalid, StatusCode: statusCode, Code: safeCode, Message: "访问令牌已失效或签名校验失败"}
	case statusCode == http.StatusForbidden || containsAny(upperCode, "NO_PERMISSION", "PERMISSION", "FORBID", "UNAUTH", "403", "ACL", "PRIVILEGE") || containsAny(lowerMsg, "permission", "forbidden", "unauthorized", "not allowed", "no auth", "无权限", "未授权"):
		return &APIError{Kind: ErrKindUnauthorized, StatusCode: statusCode, Code: safeCode, Message: "当前授权范围无权查询该商品"}
	case statusCode == http.StatusNotFound || containsAny(upperCode, "NOT_FOUND", "NOT_EXIST", "404") || containsAny(lowerMsg, "not found", "not exist", "does not exist", "不存在", "已下架"):
		return &APIError{Kind: ErrKindNotFound, StatusCode: statusCode, Code: safeCode, Message: "目标商品不存在或不可见"}
	default:
		return &APIError{Kind: ErrKindUpstream, StatusCode: statusCode, Code: safeCode, Message: "上游返回业务错误（详情已脱敏）"}
	}
}

// sanitizeErrorCode 仅允许安全标识符字符进入日志或错误文案，并限制长度。
func sanitizeErrorCode(code string) string {
	// trimmed 保存去空白后的候选错误码。
	trimmed := strings.TrimSpace(code)
	if trimmed == "" {
		return ""
	}
	if len(trimmed) > 48 {
		trimmed = trimmed[:48]
	}
	// out 用于保存筛选后的安全字符。
	var out strings.Builder
	// ch 表示当前检查的错误码字符。
	for _, ch := range trimmed {
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-' || ch == '.' || ch == ':' {
			out.WriteRune(ch)
		}
	}
	return out.String()
}

// extractProductObject 从响应信封中定位商品详情对象。
func extractProductObject(root map[string]any) map[string]any {
	// productInfo 是 1688 alibaba.product.get 的标准返回包装字段。
	if info := objectField(root, "productInfo"); info != nil {
		return info
	}
	// result 为部分兼容代理返回的嵌套包装字段。
	if result := objectField(root, "result"); result != nil {
		// info 保存嵌套在 result 内的标准 productInfo 对象。
		if info := objectField(result, "productInfo"); info != nil {
			return info
		}
		if hasProductIdentity(result) {
			return result
		}
	}
	if hasProductIdentity(root) {
		return root
	}
	return nil
}

// hasProductIdentity 判断对象是否至少具备商品标题或 ID 字段，防止将错误信封误认作商品。
func hasProductIdentity(obj map[string]any) bool {
	return firstNonEmptyString(obj, "subject", "title") != "" &&
		firstNonEmptyString(obj, "productID", "productId", "offerId") != ""
}

// parsePriceTiers 解析 saleInfo.priceRanges 阶梯价并按起批量升序排序。
func parsePriceTiers(saleInfo map[string]any) []PriceTier {
	if saleInfo == nil {
		return nil
	}
	// rawList 保存上游阶梯价数组。
	rawList, ok := saleInfo["priceRanges"].([]any)
	if !ok || len(rawList) == 0 {
		return nil
	}
	// tiers 保存有效解析出的阶梯价档位。
	tiers := make([]PriceTier, 0, len(rawList))
	// item 是数组中的单个阶梯价元素。
	for _, item := range rawList {
		// entry 保存断言后的阶梯价对象。
		entry, isObj := item.(map[string]any)
		if !isObj {
			continue
		}
		// startQty、qtyOK 保存起批数量及转换结果。
		startQty, qtyOK := parseInt64Value(firstPresent(entry, "startQuantity", "beginAmount"))
		// priceCents、priceOK 保存精确换算为分的阶梯单价。
		priceCents, priceOK := parsePriceToCents(firstPresent(entry, "price", "convertPrice"))
		if qtyOK && startQty > 0 && priceOK && priceCents >= 0 {
			tiers = append(tiers, PriceTier{StartQuantity: startQty, PriceCents: priceCents})
		}
	}
	sort.Slice(tiers, func(i, j int) bool {
		return tiers[i].StartQuantity < tiers[j].StartQuantity
	})
	return tiers
}

// parseSKUOffers 解析 skuInfos 规格明细，完整保留每个规格的独立价格、库存与货号。
func parseSKUOffers(product map[string]any) []SKUOffer {
	// rawList 保存上游规格数组。
	rawList, ok := product["skuInfos"].([]any)
	if !ok || len(rawList) == 0 {
		return nil
	}
	// skus 保存转换后的规格明细切片。
	skus := make([]SKUOffer, 0, len(rawList))
	// item 是当前解析的规格元素。
	for _, item := range rawList {
		// entry 保存断言后的规格对象。
		entry, isObj := item.(map[string]any)
		if !isObj {
			continue
		}
		// attrs 保存按顺序提取的规格属性值列表。
		attrs := parseSKUAttrs(entry["attributes"])
		// label 优先取规格属性拼接结果，其次回退 specId/skuId。
		label := strings.Join(attrs, " / ")
		// skuID 保存上游规格标识。
		skuID := firstNonEmptyString(entry, "skuId", "skuID", "specId")
		if label == "" {
			label = skuID
		}
		// sku 初始化单个规格摘要。
		sku := SKUOffer{
			SKUID:       skuID,
			SpecAttrs:   attrs,
			SpecLabel:   label,
			CargoNumber: firstNonEmptyString(entry, "cargoNumber"),
		}
		// priceCents、priceOK 优先取折扣/独立规格价，缺失时保留 PriceAvailable=false。
		if priceCents, priceOK := parsePriceToCents(firstPresent(entry, "discountPrice", "price", "skuPrice")); priceOK && priceCents >= 0 {
			sku.PriceCents = priceCents
			sku.PriceAvailable = true
		}
		// stock、stockOK 保存规格可售库存。
		if stock, stockOK := parseInt64Value(firstPresent(entry, "amountOnSale", "stock", "quantity")); stockOK && stock >= 0 {
			sku.Stock = stock
			sku.StockAvailable = true
		}
		skus = append(skus, sku)
	}
	return skus
}

// parseSKUAttrs 提取单个 SKU 的规格维度展示值列表。
func parseSKUAttrs(raw any) []string {
	// list 保存规格属性数组。
	list, ok := raw.([]any)
	if !ok || len(list) == 0 {
		return nil
	}
	// attrs 保存去空后的规格值文本。
	attrs := make([]string, 0, len(list))
	// item 是单个规格属性对象。
	for _, item := range list {
		// obj 保存断言后的属性字典。
		obj, isObj := item.(map[string]any)
		if !isObj {
			continue
		}
		// val 保存优先取 attributeValue 的展示值。
		val := firstNonEmptyString(obj, "attributeValue", "value")
		if val != "" {
			attrs = append(attrs, val)
		}
	}
	return attrs
}

// parseShippingInfo 解析运费、包邮标记、单重、发货期限与发货地摘要。
func parseShippingInfo(product map[string]any) ShippingInfo {
	// shipObj 保存上游 shippingInfo 子对象。
	shipObj := objectField(product, "shippingInfo")
	// info 保存归一化后的运费与发货信息。
	info := ShippingInfo{}
	if shipObj == nil {
		return info
	}
	// free、freeOK 保存包邮标记。
	if free, freeOK := parseBoolValue(firstPresent(shipObj, "freePostage", "isFreePostage")); freeOK {
		info.FreePostage = &free
		if free {
			// zero 显式标记包邮时默认运费为 0 分。
			var zero int64
			info.ShippingFeeCents = &zero
		}
	}
	// fee、feeOK 保存显式运费（单位：分）。
	if fee, feeOK := parsePriceToCents(firstPresent(shipObj, "freight", "shippingFee", "carriage")); feeOK && fee >= 0 {
		info.ShippingFeeCents = &fee
	}
	// weightKg、weightOK 保存上游重量（单位：千克）并换算为克。
	if weightKg, weightOK := parsePriceToCents(shipObj["unitWeight"]); weightOK && weightKg >= 0 {
		// grams 近似换算：两位小数千克 * 10 = 克。
		grams := weightKg * 10
		info.UnitWeightGrams = &grams
	}
	// days、daysOK 保存承诺发货天数上限。
	if days, daysOK := parseInt64Value(firstPresent(shipObj, "deliveryLimit", "sendGoodsTime")); daysOK && days >= 0 {
		info.DeliveryLimitDays = &days
	}
	info.SendArea = firstNonEmptyString(shipObj, "sendGoodsAddressText", "sendArea")
	return info
}

// parseImages 提取并清洗商品主图链接，仅保留有效 http/https 地址并自动升级到 https。
func parseImages(product map[string]any) []string {
	// imageObj 保存上游 image 子对象。
	imageObj := objectField(product, "image")
	if imageObj == nil {
		return nil
	}
	// rawList 保存图片 URL 数组。
	rawList, ok := imageObj["images"].([]any)
	if !ok || len(rawList) == 0 {
		return nil
	}
	// images 保存规范化后的主图 URL。
	images := make([]string, 0, len(rawList))
	// item 是数组中的单个图片元素。
	for _, item := range rawList {
		// rawURL 保存断言后的字符串地址。
		rawURL, isStr := item.(string)
		if !isStr {
			continue
		}
		// cleaned 保存清洗后的 HTTPS 图片 URL。
		cleaned := normalizeImageURL(rawURL)
		if cleaned != "" {
			images = append(images, cleaned)
		}
	}
	return images
}

// normalizeImageURL 规范化图片地址，将协议相对地址或 http 补齐为 https，拒绝非 http(s) 协议。
func normalizeImageURL(raw string) string {
	// trimmed 保存去空白后的地址。
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "//") {
		trimmed = "https:" + trimmed
	}
	// parsed、err 保存 URL 解析结果。
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return ""
	}
	if parsed.Scheme == "http" {
		parsed.Scheme = "https"
	}
	if parsed.Scheme != "https" {
		return ""
	}
	return parsed.String()
}

// parseMOQ 优先从顶层或 saleInfo 读取最小起批量，缺失时回退首档阶梯起批量。
func parseMOQ(product, saleInfo map[string]any) int64 {
	// moq、ok 保存从顶层商品对象读取的起批量。
	if moq, ok := parseInt64Value(firstPresent(product, "minOrderQuantity")); ok && moq > 0 {
		return moq
	}
	if saleInfo != nil {
		// saleMOQ、saleOK 保存从 saleInfo 读取的起批量。
		if saleMOQ, saleOK := parseInt64Value(firstPresent(saleInfo, "minOrderQuantity")); saleOK && saleMOQ > 0 {
			return saleMOQ
		}
	}
	return 0
}

// parseTotalStock 解析商品总可售库存；顶层缺失时仅当全部 SKU 都返回了库存才求和。
func parseTotalStock(product, saleInfo map[string]any, skus []SKUOffer) *int64 {
	// top、topOK 保存顶层库存字段。
	if top, topOK := parseInt64Value(firstPresent(product, "amountOnSale", "stock")); topOK && top >= 0 {
		return &top
	}
	if saleInfo != nil {
		// saleStock、saleOK 保存 saleInfo 中的库存字段。
		if saleStock, saleOK := parseInt64Value(firstPresent(saleInfo, "amountOnSale")); saleOK && saleStock >= 0 {
			return &saleStock
		}
	}
	if len(skus) == 0 {
		return nil
	}
	// sum 累加全部 SKU 库存。
	var sum int64
	// sku 是当前检查的规格对象。
	for _, sku := range skus {
		if !sku.StockAvailable {
			return nil
		}
		sum += sku.Stock
	}
	return &sum
}

// populatePriceSummary 汇总基准价、最低价与最高价，同时完整保留独立的 PriceTiers 与 SKUs。
func populatePriceSummary(detail *OfferDetail, product, saleInfo map[string]any) {
	// minPrice 与 maxPrice 记录所有有效价格候选的极值。
	var minPrice, maxPrice int64
	// hasPrice 标记是否至少找到一个有效价格。
	hasPrice := false
	// record 更新价格极值窗口。
	record := func(cents int64) {
		if !hasPrice {
			minPrice = cents
			maxPrice = cents
			hasPrice = true
			return
		}
		if cents < minPrice {
			minPrice = cents
		}
		if cents > maxPrice {
			maxPrice = cents
		}
	}
	// sku 是当前遍历的规格价格快照。
	for _, sku := range detail.SKUs {
		if sku.PriceAvailable {
			record(sku.PriceCents)
		}
	}
	// tier 是当前遍历的阶梯价档位。
	for _, tier := range detail.PriceTiers {
		record(tier.PriceCents)
	}
	// fallback、ok 保存顶层或 saleInfo 的参考单价。
	if fallback, ok := parsePriceToCents(firstPresent(product, "referencePrice", "price")); ok && fallback >= 0 {
		record(fallback)
	}
	if saleInfo != nil {
		// salePrice、saleOK 保存 saleInfo 的参考单价。
		if salePrice, saleOK := parsePriceToCents(firstPresent(saleInfo, "referencePrice", "price")); saleOK && salePrice >= 0 {
			record(salePrice)
		}
	}
	if detail.MOQ == 0 && len(detail.PriceTiers) > 0 {
		detail.MOQ = detail.PriceTiers[0].StartQuantity
	}
	if hasPrice {
		detail.MinPriceCents = minPrice
		detail.MaxPriceCents = maxPrice
		detail.PriceCents = minPrice
	}
}

// parsePriceToCents 使用纯十进制字符串解析价格（元）为分，避免浮点精度偏差。
func parsePriceToCents(raw any) (int64, bool) {
	// text 保存统一转换后的十进制价格文本。
	var text string
	// typed 根据实际 JSON 类型读取原始数值文本。
	switch typed := raw.(type) {
	case json.Number:
		text = strings.TrimSpace(typed.String())
	case string:
		text = strings.TrimSpace(typed)
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) {
			return 0, false
		}
		text = strconv.FormatFloat(typed, 'f', -1, 64)
	case int64:
		text = strconv.FormatInt(typed, 10)
	case int:
		text = strconv.Itoa(typed)
	default:
		return 0, false
	}
	if text == "" || strings.HasPrefix(text, "-") || strings.ContainsAny(text, "~eE") {
		return 0, false
	}
	text = strings.TrimPrefix(text, "+")
	// parts 按小数点拆分为整数和小数部分。
	parts := strings.Split(text, ".")
	if len(parts) > 2 {
		return 0, false
	}
	// yuanPart 保存元整数部分。
	yuanPart := parts[0]
	if yuanPart == "" {
		return 0, false
	}
	// yuan、err 保存元整数解析结果。
	yuan, err := strconv.ParseInt(yuanPart, 10, 64)
	if err != nil || yuan < 0 || yuan > maxPriceCents/100 {
		return 0, false
	}
	// cents 保存小数换算出的分值（超出两位小数时拒绝，避免静默丢精度或错误进位）。
	var cents int64
	if len(parts) == 2 {
		// frac 保存小数部分字符串。
		frac := parts[1]
		if len(frac) == 1 {
			frac += "0"
		} else if len(frac) > 2 {
			// 只允许尾随零超出两位（例如 12.500）。
			if strings.TrimRight(frac[2:], "0") != "" {
				return 0, false
			}
			frac = frac[:2]
		}
		if frac != "" {
			// parsedFrac、fracErr 保存两位分值的整数转换结果。
			parsedFrac, fracErr := strconv.ParseInt(frac, 10, 64)
			if fracErr != nil || parsedFrac < 0 {
				return 0, false
			}
			cents = parsedFrac
		}
	}
	return yuan*100 + cents, true
}

// parseInt64Value 将 json.Number、十进制字符串或精确整数浮点值转为 int64。
func parseInt64Value(raw any) (int64, bool) {
	// typed 根据输入类型选择精确整数转换方式。
	switch typed := raw.(type) {
	case json.Number:
		// n、err 保存数字文本转换结果。
		n, err := strconv.ParseInt(strings.TrimSpace(typed.String()), 10, 64)
		return n, err == nil
	case string:
		// n、err 保存字符串转换结果。
		n, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
		return n, err == nil
	case int64:
		return typed, true
	case int:
		return int64(typed), true
	case float64:
		// n 保存截断后的整数值，仅当与原浮点值完全相等时接受。
		n := int64(typed)
		return n, float64(n) == typed
	default:
		return 0, false
	}
}

// parseBoolValue 将 JSON 布尔值或常见字符串标记转为 bool。
func parseBoolValue(raw any) (bool, bool) {
	// typed 根据输入类型解析布尔语义。
	switch typed := raw.(type) {
	case bool:
		return typed, true
	case string:
		// lower 保存小写化后的布尔文本。
		lower := strings.ToLower(strings.TrimSpace(typed))
		if lower == "true" {
			return true, true
		}
		if lower == "false" {
			return false, true
		}
	}
	return false, false
}

// objectField 返回 obj 中指定键对应的 JSON 对象，缺失或类型不匹配时返回 nil。
func objectField(obj map[string]any, key string) map[string]any {
	if obj == nil {
		return nil
	}
	// child、ok 保存类型断言后的嵌套对象。
	child, ok := obj[key].(map[string]any)
	if !ok {
		return nil
	}
	return child
}

// firstPresent 返回 obj 中首个存在且非 nil 的候选字段值。
func firstPresent(obj map[string]any, keys ...string) any {
	if obj == nil {
		return nil
	}
	// key 是当前查找的字段名。
	for _, key := range keys {
		// val、exists 保存候选字段值及其存在标记。
		if val, exists := obj[key]; exists && val != nil {
			return val
		}
	}
	return nil
}

// firstNonEmptyString 从 obj 中按顺序返回首个非空字符串或 json.Number 文本。
func firstNonEmptyString(obj map[string]any, keys ...string) string {
	if obj == nil {
		return ""
	}
	// key 是当前尝试的字段名。
	for _, key := range keys {
		// raw、exists 保存候选字段值及其存在标记。
		raw, exists := obj[key]
		if !exists || raw == nil {
			continue
		}
		// text 保存转换并去空白后的字段文本。
		var text string
		// typed 根据字段值实际类型做文本转换。
		switch typed := raw.(type) {
		case string:
			text = strings.TrimSpace(typed)
		case json.Number:
			text = strings.TrimSpace(typed.String())
		case int64:
			text = strconv.FormatInt(typed, 10)
		case int:
			text = strconv.Itoa(typed)
		}
		if text != "" {
			return text
		}
	}
	return ""
}

// containsAny 判断 target 是否包含任一非空子串。
func containsAny(target string, needles ...string) bool {
	// needle 是当前匹配的候选关键词。
	for _, needle := range needles {
		if needle != "" && strings.Contains(target, needle) {
			return true
		}
	}
	return false
}
