package adapter

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"xianyu-go/internal/adapter/sourcing/alibaba1688"
	settingsapp "xianyu-go/internal/application/settings"
)

// TestSourcing1688TesterSuccessAndErrorMapping 验证适配器通过本地 httptest 离线完成成功快照与脱敏错误映射。
func TestSourcing1688TesterSuccessAndErrorMapping(t *testing.T) {
	// 默认构造函数必须保持 httpClient 为空，确保生产强制走 netguard.PublicHTTPClient。
	defaultTester := NewSourcing1688Tester()
	if defaultTester.httpClient != nil {
		t.Fatal("生产默认 Sourcing1688Tester 不得注入自定义 httpClient")
	}

	// successServer 模拟 1688 开放平台返回单个标准商品详情 JSON。
	successServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "alibaba.product.get") {
			t.Errorf("意外请求路径: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"productInfo": {
				"productID": 5566778899,
				"subject": "离线测试1688商品",
				"minOrderQuantity": 3,
				"priceRangeList": [{"startQuantity": 3, "price": "12.50"}],
				"skuInfos": [
					{"skuId": 1, "specId": "a", "price": "12.50"},
					{"skuId": 2, "specId": "b", "price": "13.00"}
				]
			}
		}`))
	}))
	defer successServer.Close()

	// tester 仅在离线单测中注入测试服务器客户端。
	tester := &Sourcing1688Tester{httpClient: successServer.Client()}
	// creds 为纯合成测试凭据。
	creds := settingsapp.Sourcing1688Credentials{
		AppKey:      "test-app-key",
		AppSecret:   "test-app-secret",
		AccessToken: "test-access-token",
		GatewayURL:  successServer.URL,
	}
	// snapshot、err 保存只读查询快照与错误。
	snapshot, err := tester.TestProductDetail(context.Background(), creds, "5566778899")
	if err != nil {
		t.Fatalf("期望只读查询成功，实际错误: %v", err)
	}
	if snapshot.ProductID != "5566778899" || snapshot.Title != "离线测试1688商品" || snapshot.SKUCount != 2 || snapshot.MOQ != 3 || snapshot.PriceCents != 1250 {
		t.Fatalf("商品快照不符合预期: %+v", snapshot)
	}

	// authErrorServer 模拟上游返回 401/令牌无效错误，并携带敏感字符用于验证脱敏。
	authErrorServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error_code":"gw.invalid_token","error_message":"token invalid test-access-token"}`))
	}))
	defer authErrorServer.Close()

	// errTester 使用模拟鉴权失败的测试服务器客户端。
	errTester := &Sourcing1688Tester{httpClient: authErrorServer.Client()}
	creds.GatewayURL = authErrorServer.URL
	// callErr 保存上游鉴权失败时返回的结构化错误。
	_, callErr := errTester.TestProductDetail(context.Background(), creds, "5566778899")
	if callErr == nil {
		t.Fatal("期望鉴权失败时返回结构化错误")
	}
	// testErr 是应用层脱敏结构化错误。
	var testErr *settingsapp.Sourcing1688TestError
	if !errors.As(callErr, &testErr) {
		t.Fatalf("期望返回 *settingsapp.Sourcing1688TestError，实际: %T (%v)", callErr, callErr)
	}
	if testErr.Kind != alibaba1688.ErrKindTokenInvalid || !testErr.ShouldAbort {
		t.Fatalf("期望识别为需中止的 token_invalid 错误，实际: %+v", testErr)
	}
	if strings.Contains(testErr.Message, "test-access-token") || strings.Contains(testErr.Message, "test-app-secret") {
		t.Fatalf("脱敏错误消息泄露了测试凭据: %q", testErr.Message)
	}
}
