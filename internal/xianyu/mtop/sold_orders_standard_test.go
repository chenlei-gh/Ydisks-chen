package mtop

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

// TestIsMerchantPermissionDeniedErr 验证只有结构化的系统或业务无权限错误会触发个人号回退。
func TestIsMerchantPermissionDeniedErr(t *testing.T) {
	// cases 覆盖明确无权限、风控、会话、令牌和未分类文本；want 是是否允许回退。
	cases := []struct {
		// name 是当前权限分类场景的名称。
		name string
		// err 是待判断的平台错误或普通错误。
		err error
		// want 表示该错误是否应触发个人号回退。
		want bool
	}{
		{name: "permission system", err: &MTopResponseError{Kind: MTopErrorSystem, Ret: []string{"PERMISSION_EXCEPTION::无权限访问"}}, want: true},
		{name: "no permission business", err: &MTopResponseError{Kind: MTopErrorBusiness, Ret: []string{"NO_PERMISSION::无权访问"}}, want: true},
		{name: "chinese only", err: &MTopResponseError{Kind: MTopErrorSystem, Ret: []string{"FAIL_SYS_BIZ::无权限访问"}}, want: true},
		{name: "nil", err: nil, want: false},
		{name: "risk", err: &MTopResponseError{Kind: MTopErrorRiskVerification, Ret: []string{"FAIL_SYS_USER_VALIDATE::RGV587_ERROR"}}, want: false},
		{name: "session", err: &MTopResponseError{Kind: MTopErrorSessionExpired, Ret: []string{"FAIL_SYS_SESSION_EXPIRED::会话过期"}}, want: false},
		{name: "token", err: &MTopResponseError{Kind: MTopErrorTokenExpired, Ret: []string{"FAIL_SYS_TOKEN_EXPIRED::令牌过期"}}, want: false},
		{name: "plain text", err: errors.New("PERMISSION_EXCEPTION::无权限访问"), want: false},
		{name: "http", err: &MTopResponseError{Kind: MTopErrorHTTP, Ret: []string{"PERMISSION_EXCEPTION::无权限访问"}}, want: false},
	}
	// testCase 是当前权限分类场景。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// got 是该错误是否会被当成卖家工作台无权限。
			if got := IsMerchantPermissionDeniedErr(testCase.err); got != testCase.want {
				t.Fatalf("IsMerchantPermissionDeniedErr(%v)=%v, want %v", testCase.err, got, testCase.want)
			}
		})
	}
}

// TestFetchStandardSoldOrdersPageRequestAndParse 验证通用已售接口的查询参数、来源页和单条订单解析。
func TestFetchStandardSoldOrdersPageRequestAndParse(t *testing.T) {
	// server 返回一条砍价待发货订单，并核对请求不会打到卖家工作台协议。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// query 是通用已售接口的签名查询参数。
		query := r.URL.Query()
		if query.Get("api") != "mtop.taobao.idle.trade.sold.get" || query.Get("v") != "5.0" || query.Get("type") != "originaljson" || query.Get("sign") == "" {
			t.Errorf("query=%s", r.URL.RawQuery)
		}
		if r.Header.Get("Origin") != "https://h5.m.goofish.com" || r.Header.Get("Referer") != "https://h5.m.goofish.com/" {
			t.Errorf("origin=%q referer=%q", r.Header.Get("Origin"), r.Header.Get("Referer"))
		}
		// rawBody 是表单正文，只用于取出 data，不包含需要对外展示的凭证。
		rawBody, _ := io.ReadAll(r.Body)
		// form 是解码后的表单。
		form, _ := url.ParseQuery(string(rawBody))
		if !strings.Contains(form.Get("data"), `"pageNumber":2`) || !strings.Contains(form.Get("data"), `"orderStatus":"ALL"`) || !strings.Contains(form.Get("data"), `"offsetRow":10`) || !strings.Contains(form.Get("data"), `"rowsPerPage":10`) {
			t.Errorf("payload=%s", form.Get("data"))
		}
		_, _ = io.WriteString(w, `{"ret":["SUCCESS::调用成功"],"data":{"nextPage":true,"totalCount":11,"items":[{`+
			`"bizOrderId":"order-1","auctionId":"item-1","buyerId":"buyer-1","orderStatus":"2","totalFee":"29.90","buyAmount":"3",`+
			`"createTime":"2026-08-25 10:20:30","idleTradeType":"BARGAIN",`+
			`"logisticsDO":{"fullName":"李四","mobilePhone":"13900000000","prov":"浙江省","city":"杭州市","area":"西湖区","address":"文三路"}}]}}`)
	}))
	defer server.Close()
	// client 只访问本地通用已售替身。
	client := &ClientImpl{HTTPClient: server.Client(), SoldOrdersStandardURL: server.URL, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	// page、err 保存第 2 页解析结果，用来确认偏移量按每页 10 条计算。
	page, err := client.FetchStandardSoldOrdersPage(context.Background(), "unb=1; _m_h5_tk=token_1", 2, 10)
	if err != nil || page == nil || !page.NextPage || page.TotalCount != 11 || len(page.Items) != 1 {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	// item 是解析后的唯一订单。
	item := page.Items[0]
	if item.OrderID != "order-1" || item.ItemID != "item-1" || item.BuyerID != "buyer-1" || item.OrderStatus != "pending_ship" ||
		item.Quantity != "3" || item.Amount != "29.90" || item.CreatedAt != "2026-08-25 02:20:30" || !item.IsBargain ||
		item.ReceiverName != "李四" || item.ReceiverPhone != "13900000000" || item.ReceiverCity != "杭州市" || item.ReceiverAddr != "浙江省 杭州市 西湖区 文三路" {
		t.Fatalf("item=%+v", item)
	}
}

// TestFetchStandardSoldOrdersPageEmptyAndInvalidShapes 验证省略 items 是空列表，非法结构必须失败。
func TestFetchStandardSoldOrdersPageEmptyAndInvalidShapes(t *testing.T) {
	// cases 覆盖成功空列表和必须失败的残缺响应；wantError 为空表示应成功且没有订单。
	cases := []struct {
		// name 是当前响应形状的名称。
		name string
		// body 是本地服务返回的合成通用已售响应。
		body string
		// wantError 是失败时错误文本应包含的片段；空值表示应成功且订单为空。
		wantError string
	}{
		{name: "omitted items", body: `{"ret":["SUCCESS::调用成功"],"data":{"totalCount":0}}`},
		{name: "null items", body: `{"ret":["SUCCESS::调用成功"],"data":{"items":null,"nextPage":null}}`},
		{name: "invalid items", body: `{"ret":["SUCCESS::调用成功"],"data":{"items":{},"nextPage":false}}`, wantError: "items"},
		{name: "missing order id", body: `{"ret":["SUCCESS::调用成功"],"data":{"items":[{"auctionId":"x"}],"nextPage":false}}`, wantError: "解析失败"},
		{name: "empty next page", body: `{"ret":["SUCCESS::调用成功"],"data":{"items":[],"nextPage":true}}`, wantError: "分页不完整"},
		{name: "unknown next page", body: `{"ret":["SUCCESS::调用成功"],"data":{"items":[],"nextPage":"maybe"}}`, wantError: "nextPage"},
	}
	// testCase 是当前响应形状。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// server 原样返回当前合成响应。
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, testCase.body)
			}))
			defer server.Close()
			// client 使用丢弃日志的本地客户端，避免失败诊断进入测试输出。
			client := &ClientImpl{HTTPClient: server.Client(), SoldOrdersStandardURL: server.URL, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
			// page、err 保存本次通用接口读取结果。
			page, err := client.FetchStandardSoldOrdersPage(context.Background(), "_m_h5_tk=token_1", 1, 10)
			if testCase.wantError == "" {
				if err != nil || page == nil || len(page.Items) != 0 || page.NextPage {
					t.Fatalf("空列表应成功: page=%+v err=%v", page, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), testCase.wantError) || page != nil {
				t.Fatalf("应失败且不返回页: page=%+v err=%v", page, err)
			}
		})
	}
}

// TestFetchStandardSoldOrdersPageRetriesOnlyExpiredToken 验证只在签名令牌过期时重试，风控立即停止。
func TestFetchStandardSoldOrdersPageRetriesOnlyExpiredToken(t *testing.T) {
	t.Run("token retry", func(t *testing.T) {
		// requests 统计令牌过期后的重试次数。
		var requests atomic.Int32
		// server 第一次返回令牌过期并下发新 Cookie，第二次返回省略 items 的成功空列表。
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// attempt 是当前请求序号。
			attempt := requests.Add(1)
			if attempt == 1 {
				http.SetCookie(w, &http.Cookie{Name: "_m_h5_tk", Value: "fresh_token", Path: "/"})
				_, _ = io.WriteString(w, `{"ret":["FAIL_SYS_TOKEN_EXPIRED::令牌过期"]}`)
				return
			}
			if !strings.Contains(r.Header.Get("Cookie"), "_m_h5_tk=fresh_token") {
				t.Errorf("重试未携带新令牌")
			}
			_, _ = io.WriteString(w, `{"ret":["SUCCESS::调用成功"],"data":{}}`)
		}))
		defer server.Close()
		// client 只请求本地服务。
		client := &ClientImpl{HTTPClient: server.Client(), SoldOrdersStandardURL: server.URL, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
		// page、err 保存令牌恢复后的空列表。
		page, err := client.FetchStandardSoldOrdersPage(context.Background(), "_m_h5_tk=old_token", 1, 10)
		if err != nil || page == nil || len(page.Items) != 0 || requests.Load() != 2 {
			t.Fatalf("page=%+v err=%v requests=%d", page, err, requests.Load())
		}
	})
	t.Run("risk once", func(t *testing.T) {
		// requests 统计风控响应后的请求次数，必须停在第一次。
		var requests atomic.Int32
		// server 只返回风控，调用方不得继续重试。
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			requests.Add(1)
			_, _ = io.WriteString(w, `{"ret":["FAIL_SYS_USER_VALIDATE::RGV587_ERROR"]}`)
		}))
		defer server.Close()
		// client 只请求本地服务。
		client := &ClientImpl{HTTPClient: server.Client(), SoldOrdersStandardURL: server.URL, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
		// _, err 保存风控失败；成功页必须为空。
		_, err := client.FetchStandardSoldOrdersPage(context.Background(), "_m_h5_tk=token_1", 1, 10)
		if err == nil || !IsRiskVerificationErr(err) || requests.Load() != 1 {
			t.Fatalf("err=%v requests=%d", err, requests.Load())
		}
	})
}
