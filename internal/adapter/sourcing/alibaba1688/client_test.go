package alibaba1688

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"xianyu-go/internal/application/sourcing"
)

// TestSignRequest 验证大写十六进制 HMAC-SHA1 签名符合 1688 开放平台规范。
func TestSignRequest(t *testing.T) {
	// apiPath 是含应用标识尾段的签名接口路径。
	apiPath := ProductGetPath + "/demo-key"
	// params 包含故意乱序的参数以及应被忽略的旧签名字段。
	params := map[string]string{
		"webSite":        "1688",
		"access_token":   "demo-token",
		"productID":      "1234567890",
		"_aop_signature": "should-be-ignored",
	}
	// secret 是仅用于离线单测的假签名密钥。
	secret := "demo-secret"
	// expectedRaw 按字典序拼接参数并前置接口路径。
	expectedRaw := apiPath + "access_tokendemo-tokenproductID1234567890webSite1688"
	// mac 计算标准 HMAC-SHA1 摘要。
	mac := hmac.New(sha1.New, []byte(secret))
	mac.Write([]byte(expectedRaw))
	// expected 是预期大写十六进制签名。
	expected := strings.ToUpper(hex.EncodeToString(mac.Sum(nil)))

	// got 是待测签名函数输出。
	got := SignRequest(apiPath, params, secret)
	if got != expected {
		t.Fatalf("签名不一致: got=%s want=%s", got, expected)
	}
}

// TestGetProductDetailMultiSKUAndTiers 验证独立 SKU 报价、阶梯价、起批量、库存及 ProviderOffer 投影。
func TestGetProductDetailMultiSKUAndTiers(t *testing.T) {
	// currentNow 固定采集时间以便断言 FetchedAt，并在节流等待时推进。
	currentNow := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	// fixedNow 保存首次采集的预期时间戳。
	fixedNow := currentNow
	// receivedPath 与 receivedSig 记录离线测试服务收到的路径和签名参数。
	var receivedPath, receivedSig, receivedProductID, receivedSite string
	// srv 模拟 1688 alibaba.product.get 的标准返回结构。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedPath = r.URL.Path
		// err 保存解析测试服务收到的表单请求时的错误。
		if err := r.ParseForm(); err != nil {
			t.Errorf("解析表单失败: %v", err)
		}
		receivedSig = r.Form.Get("_aop_signature")
		receivedProductID = r.Form.Get("productID")
		receivedSite = r.Form.Get("webSite")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"success": true,
			"productInfo": {
				"productID": 9876543210123,
				"subject": "纯棉基础款收纳盒",
				"status": "published",
				"currency": "CNY",
				"minOrderQuantity": 3,
				"amountOnSale": 500,
				"sellerOpenId": "open-seller-demo",
				"image": {"images": ["//img.example.test/a.jpg", "http://img.example.test/b.jpg", "javascript:alert(1)"]},
				"saleInfo": {
					"priceRanges": [
						{"startQuantity": 10, "price": "18.50"},
						{"startQuantity": 3, "price": "21.00"}
					]
				},
				"skuInfos": [
					{
						"skuId": "sku-1",
						"attributes": [{"attributeValue": "白色"}, {"attributeValue": "小号"}],
						"price": "21.50",
						"amountOnSale": 120,
						"cargoNumber": "SN-W-S"
					},
					{
						"skuId": "sku-2",
						"attributes": [{"attributeValue": "灰色"}, {"attributeValue": "大号"}],
						"discountPrice": "29.9",
						"amountOnSale": 80
					}
				],
				"shippingInfo": {
					"freePostage": false,
					"freight": "6.50",
					"unitWeight": "0.35",
					"deliveryLimit": 2,
					"sendGoodsAddressText": "浙江金华"
				}
			}
		}`))
	}))
	defer srv.Close()

	// client 使用离线测试网关和固定时钟。
	client, err := NewClient(Config{
		AppKey:      "test-app-key",
		AppSecret:   "test-app-secret",
		AccessToken: "test-access-token",
		GatewayURL:  srv.URL + "/openapi",
		HTTPClient:  srv.Client(),
		Now:         func() time.Time { return currentNow },
		Sleep: func(ctx context.Context, d time.Duration) error {
			currentNow = currentNow.Add(d)
			return ctx.Err()
		},
	})
	if err != nil {
		t.Fatalf("创建客户端失败: %v", err)
	}
	// detail 是解析出的完整只读商品快照。
	detail, err := client.GetProductDetail(context.Background(), "9876543210123")
	if err != nil {
		t.Fatalf("查询商品详情失败: %v", err)
	}
	if receivedPath != "/openapi/"+ProductGetPath+"/test-app-key" {
		t.Fatalf("请求路径不符: %s", receivedPath)
	}
	if receivedProductID != "9876543210123" || receivedSite != "1688" || receivedSig == "" {
		t.Fatalf("签名请求参数不完整")
	}
	if detail.Platform != sourcing.Platform1688 || detail.SourceItemID != "9876543210123" {
		t.Fatalf("商品标识异常: %+v", detail)
	}
	if detail.MOQ != 3 || detail.TotalStock == nil || *detail.TotalStock != 500 {
		t.Fatalf("起批量或库存异常: moq=%d stock=%v", detail.MOQ, detail.TotalStock)
	}
	if !detail.FetchedAt.Equal(fixedNow) {
		t.Fatalf("采集时间不匹配: got=%s want=%s", detail.FetchedAt, fixedNow)
	}
	if len(detail.PriceTiers) != 2 || detail.PriceTiers[0].StartQuantity != 3 || detail.PriceTiers[1].PriceCents != 1850 {
		t.Fatalf("阶梯价排序或换算异常: %+v", detail.PriceTiers)
	}
	if len(detail.SKUs) != 2 || detail.SKUs[0].PriceCents != 2150 || detail.SKUs[1].PriceCents != 2990 {
		t.Fatalf("独立 SKU 价格解析异常: %+v", detail.SKUs)
	}
	if detail.MinPriceCents != 1850 || detail.MaxPriceCents != 2990 || detail.ShippingCents != 650 {
		t.Fatalf("价格极值或运费异常: min=%d max=%d ship=%d", detail.MinPriceCents, detail.MaxPriceCents, detail.ShippingCents)
	}
	if detail.Shipping.UnitWeightGrams == nil || *detail.Shipping.UnitWeightGrams != 350 {
		t.Fatalf("重量换算异常: %v", detail.Shipping.UnitWeightGrams)
	}
	if len(detail.Images) != 2 || detail.Images[0] != "https://img.example.test/a.jpg" || detail.Images[1] != "https://img.example.test/b.jpg" {
		t.Fatalf("主图协议清洗异常: %+v", detail.Images)
	}
	// offer 验证向 sourcing.ProviderOffer 的投影映射。
	offer, err := client.FetchOffer(context.Background(), 42, "9876543210123")
	if err != nil {
		t.Fatalf("FetchOffer 调用失败: %v", err)
	}
	if offer.CostCents != 1850 || offer.ShippingCents != 650 || offer.MOQ != 3 || len(offer.SKUs) != 2 {
		t.Fatalf("ProviderOffer 投影异常: %+v", offer)
	}
}

// TestGetProductDetailErrorClassificationAndRedaction 验证错误分类、批量中止判定及不泄露密钥和响应原文。
func TestGetProductDetailErrorClassificationAndRedaction(t *testing.T) {
	// secretSentinel 与 bodySentinel 用于断言错误文本绝不泄露密钥和上游原始响应。
	const (
		secretSentinel = "ultra-secret-value-never-log"
		tokenSentinel  = "ultra-token-value-never-log"
		bodySentinel   = "raw-upstream-private-payload"
	)
	// cases 覆盖限流、令牌失效、无权限、商品不存在及契约异常。
	cases := []struct {
		name      string
		status    int
		body      string
		wantKind  string
		wantAbort bool
	}{
		{
			name:      "rate limited envelope",
			status:    http.StatusOK,
			body:      `{"error_code":"GW_FLOW_LIMIT","error_message":"flow limit ` + bodySentinel + `"}`,
			wantKind:  ErrKindRateLimited,
			wantAbort: true,
		},
		{
			name:      "http 429",
			status:    http.StatusTooManyRequests,
			body:      `{"error_message":"` + bodySentinel + `"}`,
			wantKind:  ErrKindRateLimited,
			wantAbort: true,
		},
		{
			name:      "token invalid",
			status:    http.StatusUnauthorized,
			body:      `{"error_code":"GW_INVALID_TOKEN","error_message":"invalid token ` + tokenSentinel + `"}`,
			wantKind:  ErrKindTokenInvalid,
			wantAbort: true,
		},
		{
			name:      "unauthorized item",
			status:    http.StatusForbidden,
			body:      `{"error_code":"NO_PERMISSION","error_message":"no permission ` + bodySentinel + `"}`,
			wantKind:  ErrKindUnauthorized,
			wantAbort: true,
		},
		{
			name:      "not found",
			status:    http.StatusOK,
			body:      `{"success":false,"error_code":"ITEM_NOT_EXIST","error_message":"does not exist ` + bodySentinel + `"}`,
			wantKind:  ErrKindNotFound,
			wantAbort: false,
		},
		{
			name:      "contract mismatch missing title",
			status:    http.StatusOK,
			body:      `{"success":true,"productInfo":{"productID":"123","extra":"` + bodySentinel + `"}}`,
			wantKind:  ErrKindContractMismatch,
			wantAbort: false,
		},
	}

	// tc 表示当前执行断言的错误分类用例。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// srv 返回本用例指定的模拟状态码与响应体。
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			// client 使用可控间隔避免单测耗时。
			client, err := NewClient(Config{
				AppKey:      "demo-key",
				AppSecret:   secretSentinel,
				AccessToken: tokenSentinel,
				GatewayURL:  srv.URL,
				MinInterval: time.Millisecond,
				HTTPClient:  srv.Client(),
			})
			if err != nil {
				t.Fatalf("初始化客户端失败: %v", err)
			}
			_, err = client.GetProductDetail(context.Background(), "123456")
			if err == nil {
				t.Fatal("预期返回错误，实际为 nil")
			}
			// apiErr 断言错误为脱敏 APIError 类型。
			var apiErr *APIError
			if !errors.As(err, &apiErr) {
				t.Fatalf("预期 *APIError，实际: %T", err)
			}
			if apiErr.Kind != tc.wantKind {
				t.Fatalf("错误分类不符: got=%s want=%s", apiErr.Kind, tc.wantKind)
			}
			if apiErr.ShouldAbortBatch() != tc.wantAbort {
				t.Fatalf("批量中止判定不符: got=%v want=%v", apiErr.ShouldAbortBatch(), tc.wantAbort)
			}
			// errText 检查输出错误文本未泄露任何哨兵值。
			errText := err.Error()
			// forbidden 是禁止出现在错误文本中的敏感哨兵字符串。
			for _, forbidden := range []string{secretSentinel, tokenSentinel, bodySentinel} {
				if strings.Contains(errText, forbidden) {
					t.Fatalf("错误文本泄露敏感内容 %q: %s", forbidden, errText)
				}
			}
		})
	}
}

// TestClientPacingAndCancel 验证连续请求遵守最小间隔并在等待期间响应上下文取消。
func TestClientPacingAndCancel(t *testing.T) {
	// srv 返回最小合法商品详情响应。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"productInfo":{"productID":"100","subject":"测试商品","referencePrice":"9.90"}}`))
	}))
	defer srv.Close()

	// mu 保护虚拟时钟与记录的等待时长。
	var mu sync.Mutex
	// currentNow 表示虚拟时钟当前时间。
	currentNow := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	// waits 记录节流器请求的等待区间。
	var waits []time.Duration

	// client 注入虚拟时钟与等待函数以确定性验证节流逻辑。
	client, err := NewClient(Config{
		AppKey:      "demo-key",
		AppSecret:   "demo-secret",
		AccessToken: "demo-token",
		GatewayURL:  srv.URL,
		MinInterval: 3 * time.Second,
		HTTPClient:  srv.Client(),
		Now: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return currentNow
		},
		Sleep: func(ctx context.Context, d time.Duration) error {
			mu.Lock()
			waits = append(waits, d)
			currentNow = currentNow.Add(d)
			mu.Unlock()
			return ctx.Err()
		},
	})
	if err != nil {
		t.Fatalf("创建客户端失败: %v", err)
	}
	// err 保存首次查询失败时的错误。
	if _, err := client.GetProductDetail(context.Background(), "100"); err != nil {
		t.Fatalf("首次请求失败: %v", err)
	}
	// err 保存第二次查询失败时的错误。
	if _, err := client.GetProductDetail(context.Background(), "100"); err != nil {
		t.Fatalf("第二次请求失败: %v", err)
	}
	if len(waits) != 1 || waits[0] != 3*time.Second {
		t.Fatalf("节流等待时长不符: %+v", waits)
	}
	// cancelledCtx 验证等待节流期间响应取消。
	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	// err 保存已取消上下文触发的节流错误。
	if _, err := client.GetProductDetail(cancelledCtx, "100"); err == nil {
		t.Fatal("已取消上下文应返回错误")
	}
}

// TestParsePriceToCentsAndConfigValidation 验证十进制价格解析精度与配置边界校验。
func TestParsePriceToCentsAndConfigValidation(t *testing.T) {
	// got 保存 19.99 换算为分后的结果；ok 标记换算是否成功。
	if got, ok := parsePriceToCents("19.99"); !ok || got != 1999 {
		t.Fatalf("19.99 解析错误: got=%d ok=%v", got, ok)
	}
	// got 保存 12.500 换算为分后的结果；ok 标记尾随零小数是否通过校验。
	if got, ok := parsePriceToCents("12.500"); !ok || got != 1250 {
		t.Fatalf("12.500 解析错误: got=%d ok=%v", got, ok)
	}
	// ok 标记超出两位有效小数的输入是否被拒绝。
	if _, ok := parsePriceToCents("12.345"); ok {
		t.Fatal("超出两位有效小数应被拒绝")
	}
	// ok 标记负数价格输入是否被拒绝。
	if _, ok := parsePriceToCents("-1.00"); ok {
		t.Fatal("负数价格应被拒绝")
	}
	// err 保存缺失三要素凭证时的配置校验错误。
	if _, err := NewClient(Config{}); err == nil {
		t.Fatal("缺失凭证应返回配置错误")
	}
	// err 保存网关地址携带查询参数时的配置校验错误。
	if _, err := NewClient(Config{AppKey: "k", AppSecret: "s", AccessToken: "t", GatewayURL: "https://example.com?token=x"}); err == nil {
		t.Fatal("含查询参数的网关地址应被拒绝")
	}
}
