// Package alibaba1688 实现 1688 官方开放平台只读商品查询适配器（P0 验证层）。
// 该包严格禁止下单、支付、改价、模拟登录、网页抓取或滑块绕过；所有错误和日志均做脱敏处理。
package alibaba1688

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"xianyu-go/internal/application/sourcing"
	"xianyu-go/internal/netguard"
)

const (
	// DefaultGatewayURL 是 1688 开放平台默认只读网关地址。
	DefaultGatewayURL = "https://gw.open.1688.com/openapi"
	// ProductGetPath 是 1688 官方商品详情只读接口路径（不含 AppKey 尾段）。
	ProductGetPath = "param2/1/com.alibaba.product/alibaba.product.get"
	// DefaultWebSite 是 1688 商品查询接口默认站点标识。
	DefaultWebSite = "1688"
	// DefaultTimeout 是单次 1688 只读查询 HTTP 超时时长。
	DefaultTimeout = 15 * time.Second
	// DefaultMinInterval 是同一客户端两次上游请求的最小启动间隔，防止触发频率风控。
	DefaultMinInterval = 2 * time.Second
	// maxProductIDLength 限制商品 ID 最大长度，避免异常输入进入签名和请求路径。
	maxProductIDLength = 32
	// maxResponseBytes 限制单次开放平台响应体读取上限（4 MiB）。
	maxResponseBytes int64 = 4 << 20
)

const (
	// ErrKindConfig 表示本地配置缺失或非法。
	ErrKindConfig = "config_invalid"
	// ErrKindNetwork 表示网络请求失败、超时或上下文取消。
	ErrKindNetwork = "network_error"
	// ErrKindUnauthorized 表示当前应用或授权范围无权访问目标商品或接口。
	ErrKindUnauthorized = "unauthorized"
	// ErrKindTokenInvalid 表示访问令牌缺失、过期或签名校验失败。
	ErrKindTokenInvalid = "token_invalid"
	// ErrKindRateLimited 表示触发上游限流或风控，批次探测必须立即终止。
	ErrKindRateLimited = "rate_limited"
	// ErrKindNotFound 表示目标商品不存在或已下架不可见。
	ErrKindNotFound = "not_found"
	// ErrKindContractMismatch 表示上游响应结构与预期契约不一致，无法安全解析。
	ErrKindContractMismatch = "contract_mismatch"
	// ErrKindUpstream 表示未归类的上游服务异常。
	ErrKindUpstream = "upstream_error"
)

// Config 定义 1688 只读开放平台客户端的构造配置。
// AppKey、AppSecret 和 AccessToken 只能来自受控环境变量或加密仓储，严禁写入仓库或日志。
type Config struct {
	// AppKey 是开放平台应用标识。
	AppKey string
	// AppSecret 是用于 HMAC-SHA1 请求签名的应用密钥，绝不进入错误或日志。
	AppSecret string
	// AccessToken 是已获授权的只读访问令牌，绝不进入错误或日志。
	AccessToken string
	// GatewayURL 是开放平台网关根地址；为空时使用 DefaultGatewayURL。
	GatewayURL string
	// WebSite 是接口请求的 webSite 参数；为空时使用 DefaultWebSite。
	WebSite string
	// Timeout 是单次请求超时；小于等于 0 时使用 DefaultTimeout。
	Timeout time.Duration
	// MinInterval 是相邻两次请求的最小起点间隔；小于等于 0 时使用 DefaultMinInterval。
	MinInterval time.Duration
	// HTTPClient 是可选的测试注入客户端；为空时默认使用 netguard.PublicHTTPClient。
	HTTPClient *http.Client
	// Now 是可选的时间来源，便于确定性测试抓取时间戳和节流计算。
	Now func() time.Time
	// Sleep 是可选的等待函数，便于确定性测试节流与上下文取消。
	Sleep func(ctx context.Context, d time.Duration) error
}

// APIError 表示脱敏后的 1688 只读接口错误，绝不携带密钥、令牌或上游原始响应体。
type APIError struct {
	// Kind 是稳定的机器可读错误分类常量。
	Kind string
	// StatusCode 是上游 HTTP 状态码；非 HTTP 层失败时为 0。
	StatusCode int
	// Code 是上游返回的结构化错误码（如 403、GW_FLOW_LIMIT），非敏感标识。
	Code string
	// Message 是不含凭据和原始正文的中文脱敏说明。
	Message string
}

// Error 返回仅包含脱敏分类与说明的错误文本。
func (e *APIError) Error() string {
	if e == nil {
		return ""
	}
	if e.Code != "" {
		return fmt.Sprintf("1688 只读接口错误 [%s/%s]: %s", e.Kind, e.Code, e.Message)
	}
	return fmt.Sprintf("1688 只读接口错误 [%s]: %s", e.Kind, e.Message)
}

// ShouldAbortBatch 判断该错误是否要求立即中止后续批量查询，防止继续触发风控或无效认证。
func (e *APIError) ShouldAbortBatch() bool {
	if e == nil {
		return false
	}
	return e.Kind == ErrKindRateLimited || e.Kind == ErrKindTokenInvalid || e.Kind == ErrKindUnauthorized
}

// SKUOffer 保存单个 1688 规格的独立价格与库存快照。
type SKUOffer struct {
	// SKUID 是上游规格标识。
	SKUID string `json:"sku_id,omitempty"`
	// SpecAttrs 是各维度规格值列表（如颜色、尺码）。
	SpecAttrs []string `json:"spec_attrs,omitempty"`
	// SpecLabel 是拼接后的规格展示文本。
	SpecLabel string `json:"spec_label"`
	// PriceCents 是该规格独立单价（单位：分）；仅 PriceAvailable 为 true 时有效。
	PriceCents int64 `json:"price_cents,omitempty"`
	// PriceAvailable 表示上游是否返回了可用的独立规格价。
	PriceAvailable bool `json:"price_available"`
	// Stock 是该规格可售库存；仅 StockAvailable 为 true 时有效。
	Stock int64 `json:"stock,omitempty"`
	// StockAvailable 表示上游是否返回了可用库存数字。
	StockAvailable bool `json:"stock_available"`
	// CargoNumber 是上游商家货号（如有）。
	CargoNumber string `json:"cargo_number,omitempty"`
}

// PriceTier 保存 1688 阶梯批发价的一档区间。
type PriceTier struct {
	// StartQuantity 是该档位起批数量。
	StartQuantity int64 `json:"start_quantity"`
	// PriceCents 是该档位单价（单位：分）。
	PriceCents int64 `json:"price_cents"`
}

// ShippingInfo 保存从开放平台详情中解析出的发货与运费条件摘要。
type ShippingInfo struct {
	// FreePostage 表示上游是否明确标注包邮；为 nil 表示上游未提供该字段。
	FreePostage *bool `json:"free_postage,omitempty"`
	// ShippingFeeCents 是上游明确返回的运费（单位：分）；为 nil 表示未提供。
	ShippingFeeCents *int64 `json:"shipping_fee_cents,omitempty"`
	// UnitWeightGrams 是上游标注的单件重量（单位：克）；为 nil 表示未提供。
	UnitWeightGrams *int64 `json:"unit_weight_grams,omitempty"`
	// DeliveryLimitDays 是上游承诺的发货天数上限；为 nil 表示未提供。
	DeliveryLimitDays *int64 `json:"delivery_limit_days,omitempty"`
	// SendArea 是上游发货地摘要文本（如省份或城市）。
	SendArea string `json:"send_area,omitempty"`
}

// OfferDetail 保存 1688 只读商品详情的结构化快照。
type OfferDetail struct {
	// Platform 恒为 sourcing.Platform1688。
	Platform string `json:"platform"`
	// SourceItemID 是 1688 商品数字 ID。
	SourceItemID string `json:"source_item_id"`
	// Title 是商品标题。
	Title string `json:"title"`
	// SourceURL 是规范化后的商品详情链接。
	SourceURL string `json:"source_url"`
	// Status 是上游商品状态文本（如 published）。
	Status string `json:"status,omitempty"`
	// Currency 是上游币种（缺省 CNY）。
	Currency string `json:"currency"`
	// PriceCents 是基准参考单价（单位：分），优先取最低有效价。
	PriceCents int64 `json:"price_cents"`
	// MinPriceCents 是所有有效价格来源（阶梯价/SKU 价/参考价）中的最低价（单位：分）。
	MinPriceCents int64 `json:"min_price_cents"`
	// MaxPriceCents 是所有有效价格来源中的最高价（单位：分）。
	MaxPriceCents int64 `json:"max_price_cents"`
	// ShippingCents 是默认运费估算（单位：分）；未明确提供时为 0。
	ShippingCents int64 `json:"shipping_cents"`
	// MOQ 是最小起批量；上游未提供时为 0。
	MOQ int64 `json:"moq"`
	// TotalStock 是商品总可售库存；为 nil 表示上游未返回库存数字。
	TotalStock *int64 `json:"total_stock,omitempty"`
	// FetchedAt 是本次只读快照的采集时间（UTC）。
	FetchedAt time.Time `json:"fetched_at"`
	// Images 是规范化为 HTTPS 的商品主图链接列表。
	Images []string `json:"images,omitempty"`
	// SKUs 是保留独立价格和库存的规格明细列表。
	SKUs []SKUOffer `json:"skus,omitempty"`
	// PriceTiers 是按起批量升序排列的阶梯价列表。
	PriceTiers []PriceTier `json:"price_tiers,omitempty"`
	// Shipping 是运费与发货条件摘要。
	Shipping ShippingInfo `json:"shipping"`
	// SellerOpenID 是上游返回的脱敏卖家开放标识（如有，非手机号或明文账号）。
	SellerOpenID string `json:"seller_open_id,omitempty"`
}

// ToProviderOffer 把完整商品详情投影为应用层 sourcing.ProviderOffer 摘要。
func (d OfferDetail) ToProviderOffer() sourcing.ProviderOffer {
	// costCents 优先采用最低有效单价，确保直发进价评估不低估也不丢失基准价。
	costCents := d.MinPriceCents
	if costCents <= 0 {
		costCents = d.PriceCents
	}
	// labels 保存面向现有摘要接口的规格文案列表。
	labels := make([]string, 0, len(d.SKUs))
	// sku 表示当前转换中的上游规格对象。
	for _, sku := range d.SKUs {
		if strings.TrimSpace(sku.SpecLabel) != "" {
			labels = append(labels, sku.SpecLabel)
		}
	}
	return sourcing.ProviderOffer{
		Platform:      sourcing.Platform1688,
		SourceItemID:  d.SourceItemID,
		Title:         d.Title,
		SourceURL:     d.SourceURL,
		CostCents:     costCents,
		ShippingCents: d.ShippingCents,
		MOQ:           d.MOQ,
		SKUs:          labels,
	}
}

// Client 是 1688 开放平台只读客户端。
// 并发安全：paceMu 仅保护 lastRequest 字段以串行化请求起点节流，绝不在持锁期间执行网络 I/O。
type Client struct {
	// appKey 保存开放平台应用标识。
	appKey string
	// appSecret 保存签名密钥，仅在计算 HMAC-SHA1 时使用。
	appSecret string
	// accessToken 保存授权访问令牌，仅在组装只读请求表单时使用。
	accessToken string
	// gatewayBase 保存去除尾斜杠后的网关根地址。
	gatewayBase string
	// webSite 保存请求参数中的站点名称。
	webSite string
	// minInterval 保存同一客户端两次请求之间的最小间隔。
	minInterval time.Duration
	// httpClient 是实际执行 HTTP 调用的受控客户端。
	httpClient *http.Client
	// now 返回当前时间，默认 time.Now。
	now func() time.Time
	// sleep 执行可取消的节流等待。
	sleep func(ctx context.Context, d time.Duration) error
	// paceMu 仅保护 lastRequest，锁内不执行任何外部 I/O。
	paceMu sync.Mutex
	// lastRequest 记录上一次向上游发出请求的起点时间。
	lastRequest time.Time
}

// NewClient 校验配置并创建 1688 只读开放平台客户端。
// 生产环境未显式注入 HTTPClient 时，默认使用 netguard.PublicHTTPClient 强制公网出站与防 DNS rebinding。
func NewClient(cfg Config) (*Client, error) {
	// appKey 保存去空白后的开放平台应用标识。
	appKey := strings.TrimSpace(cfg.AppKey)
	// appSecret 保存去空白后的应用签名密钥。
	appSecret := strings.TrimSpace(cfg.AppSecret)
	// accessToken 保存去空白后的只读授权令牌。
	accessToken := strings.TrimSpace(cfg.AccessToken)
	if appKey == "" || appSecret == "" || accessToken == "" {
		return nil, &APIError{Kind: ErrKindConfig, Message: "缺少 ALIBABA1688_APP_KEY、ALIBABA1688_APP_SECRET 或 ALIBABA1688_ACCESS_TOKEN"}
	}
	// gatewayBase、err 保存校验后的开放平台网关根地址。
	gatewayBase, err := normalizeGatewayURL(cfg.GatewayURL)
	if err != nil {
		return nil, err
	}
	// webSite 保存站点标识默认值。
	webSite := strings.TrimSpace(cfg.WebSite)
	if webSite == "" {
		webSite = DefaultWebSite
	}
	// timeout 保存单次 HTTP 超时时长。
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	// minInterval 保存请求节流最小间隔。
	minInterval := cfg.MinInterval
	if minInterval <= 0 {
		minInterval = DefaultMinInterval
	}
	// httpClient 默认启用严格公网出站限制，防止配置错误引发内网探测。
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = netguard.PublicHTTPClient(timeout)
	}
	// nowFn 提供可测试的时间来源。
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	// sleepFn 提供可测试的可取消等待函数。
	sleepFn := cfg.Sleep
	if sleepFn == nil {
		sleepFn = sleepWithContext
	}
	return &Client{
		appKey:      appKey,
		appSecret:   appSecret,
		accessToken: accessToken,
		gatewayBase: gatewayBase,
		webSite:     webSite,
		minInterval: minInterval,
		httpClient:  httpClient,
		now:         nowFn,
		sleep:       sleepFn,
	}, nil
}

// Platform 实现 sourcing.SourcingProvider，固定返回 Platform1688。
func (c *Client) Platform() string {
	return sourcing.Platform1688
}

// FetchOffer 实现 sourcing.SourcingProvider，按静态授权凭据只读拉取商品摘要。
func (c *Client) FetchOffer(ctx context.Context, _ int64, sourceItemID string) (sourcing.ProviderOffer, error) {
	// detail、err 保存完整商品只读快照及查询错误。
	detail, err := c.GetProductDetail(ctx, sourceItemID)
	if err != nil {
		return sourcing.ProviderOffer{}, err
	}
	return detail.ToProviderOffer(), nil
}

// GetProductDetail 调用 1688 官方 com.alibaba.product:alibaba.product.get-1 接口获取只读商品快照。
func (c *Client) GetProductDetail(ctx context.Context, productID string) (OfferDetail, error) {
	// cleanID、err 保存校验后的纯数字商品 ID。
	cleanID, err := validateProductID(productID)
	if err != nil {
		return OfferDetail{}, err
	}
	// paceErr 保存节流等待阶段的上下文取消错误。
	if paceErr := c.waitTurn(ctx); paceErr != nil {
		return OfferDetail{}, &APIError{Kind: ErrKindNetwork, Message: "等待请求节流时已取消"}
	}
	// apiPath 是参与 HMAC-SHA1 签名的开放平台接口路径（含 appKey 尾段）。
	apiPath := ProductGetPath + "/" + c.appKey
	// params 保存本次只读调用的签名参数集合。
	params := map[string]string{
		"productID":    cleanID,
		"webSite":      c.webSite,
		"access_token": c.accessToken,
	}
	// signature 是按 1688 规范生成的 uppercase hex HMAC-SHA1 签名。
	signature := SignRequest(apiPath, params, c.appSecret)
	// form 保存提交给开放平台的表单参数。
	form := url.Values{}
	// key、value 表示当前写入表单的参数键值对。
	for key, value := range params {
		form.Set(key, value)
	}
	form.Set("_aop_signature", signature)

	// endpoint 是目标网关完整请求 URL（不包含任何查询参数凭据）。
	endpoint := c.gatewayBase + "/" + apiPath
	// req、reqErr 保存构造的 POST 请求及构造错误。
	req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if reqErr != nil {
		return OfferDetail{}, &APIError{Kind: ErrKindConfig, Message: "构造 1688 只读请求失败"}
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
	req.Header.Set("Accept", "application/json")

	// resp、doErr 保存 HTTP 调用响应与传输层错误；不包装原始 doErr 避免 URL/表单信息泄露。
	resp, doErr := c.httpClient.Do(req)
	if doErr != nil {
		return OfferDetail{}, classifyNetworkError(ctx, doErr)
	}
	defer resp.Body.Close()

	// body、readErr 保存受大小限制约束的响应字节与读取错误。
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if readErr != nil {
		return OfferDetail{}, &APIError{Kind: ErrKindNetwork, StatusCode: resp.StatusCode, Message: "读取上游响应失败或超出限制"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return OfferDetail{}, classifyHTTPError(resp.StatusCode, body)
	}
	return parseProductDetailResponse(body, cleanID, c.now().UTC())
}

// SignRequest 按 1688 开放平台规范计算 _aop_signature（大写十六进制 HMAC-SHA1）。
// 规则：对参数键按字典序升序排序，拼接 key+value，前置 apiPath 后使用 appSecret 做 HMAC-SHA1。
func SignRequest(apiPath string, params map[string]string, appSecret string) string {
	// keys 保存参与签名的排序后参数名切片。
	keys := make([]string, 0, len(params))
	// key 是当前遍历到的参数名。
	for key := range params {
		if key == "_aop_signature" {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	// builder 用于拼接签名待摘要字符串。
	var builder strings.Builder
	builder.WriteString(strings.TrimPrefix(strings.TrimSpace(apiPath), "/"))
	// key 是排序后的当前参数名。
	for _, key := range keys {
		builder.WriteString(key)
		builder.WriteString(params[key])
	}
	// mac 是基于 appSecret 初始化的 HMAC-SHA1 摘要器。
	mac := hmac.New(sha1.New, []byte(appSecret))
	mac.Write([]byte(builder.String()))
	return strings.ToUpper(hex.EncodeToString(mac.Sum(nil)))
}

// waitTurn 在不持有互斥锁的情况下完成节流睡眠，并更新下一次请求起点。
func (c *Client) waitTurn(ctx context.Context) error {
	for {
		// wait 保存距离下一次允许发出请求还需等待的时长。
		var wait time.Duration
		c.paceMu.Lock()
		// now 保存当前判定时刻。
		now := c.now()
		if !c.lastRequest.IsZero() {
			// nextAllowed 保存满足最小间隔的最早发送时刻。
			nextAllowed := c.lastRequest.Add(c.minInterval)
			if now.Before(nextAllowed) {
				wait = nextAllowed.Sub(now)
			}
		}
		if wait <= 0 {
			c.lastRequest = now
			c.paceMu.Unlock()
			return nil
		}
		c.paceMu.Unlock()
		// err 保存等待期间可能触发的上下文取消错误。
		if err := c.sleep(ctx, wait); err != nil {
			return err
		}
	}
}

// sleepWithContext 执行支持 ctx 取消的阻塞等待。
func sleepWithContext(ctx context.Context, d time.Duration) error {
	// timer 用于控制本次节流等待时长。
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// normalizeGatewayURL 校验并规范化开放平台网关根地址，拒绝嵌入凭据、查询参数或非法协议。
func normalizeGatewayURL(raw string) (string, error) {
	// trimmed 保存去空白后的候选网关地址。
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return DefaultGatewayURL, nil
	}
	// parsed、err 保存 URL 解析结果和格式错误。
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return "", &APIError{Kind: ErrKindConfig, Message: "ALIBABA1688_GATEWAY_URL 格式无效"}
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", &APIError{Kind: ErrKindConfig, Message: "ALIBABA1688_GATEWAY_URL 仅支持 http 或 https"}
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", &APIError{Kind: ErrKindConfig, Message: "ALIBABA1688_GATEWAY_URL 不得包含用户凭据、查询参数或片段"}
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

// validateProductID 校验 1688 商品 ID 为非空且长度受限的纯数字字符串。
func validateProductID(productID string) (string, error) {
	// clean 保存去除空白后的商品 ID。
	clean := strings.TrimSpace(productID)
	if clean == "" || len(clean) > maxProductIDLength {
		return "", &APIError{Kind: ErrKindConfig, Message: "1688 商品 ID 为空或长度超限"}
	}
	// ch 表示当前校验的商品 ID 字符。
	for _, ch := range clean {
		if !unicode.IsDigit(ch) {
			return "", &APIError{Kind: ErrKindConfig, Message: "1688 商品 ID 必须为纯数字"}
		}
	}
	return clean, nil
}

// classifyNetworkError 将网络层错误收敛为脱敏分类，不暴露底层连接详情或潜在凭据。
func classifyNetworkError(ctx context.Context, err error) *APIError {
	if ctx != nil && ctx.Err() != nil {
		return &APIError{Kind: ErrKindNetwork, Message: "1688 只读查询被取消或超时"}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &APIError{Kind: ErrKindNetwork, Message: "1688 只读查询超时"}
	}
	return &APIError{Kind: ErrKindNetwork, Message: "1688 只读网关网络请求失败"}
}
