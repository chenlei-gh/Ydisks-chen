package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
)

// decodeResaleDailyBriefBody 把响应体解码为通用 JSON 对象，供逐字段断言。
// t 是当前测试；recorder 是 handler 写出的响应记录器；返回值是解码后的对象。
func decodeResaleDailyBriefBody(t *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	// payload 是解码后的 JSON 对象。
	var payload map[string]any
	// decodeErr 保存解码失败原因。
	if decodeErr := json.Unmarshal(recorder.Body.Bytes(), &payload); decodeErr != nil {
		t.Fatalf("响应体无法解码: %v body=%s", decodeErr, recorder.Body.String())
	}
	return payload
}

// assertResaleDailyBriefYuan 断言指定 JSON 路径上的值等于元字符串 "12.34"。
// t 是当前测试；payload 是顶层 JSON 对象；path 是自顶向下的键序列，最后一个键之前的每个键都必须是对象。
func assertResaleDailyBriefYuan(t *testing.T, payload map[string]any, path ...string) {
	t.Helper()
	// current 是逐层下钻后的当前对象。
	current := payload
	// key 是当前下钻的键；最后一个键单独取出做值断言。
	for _, key := range path[:len(path)-1] {
		// next 是下钻后的子对象；类型不符直接失败。
		next, valid := current[key].(map[string]any)
		if !valid {
			t.Fatalf("路径 %s 不是对象: %v", strings.Join(path, "."), current[key])
		}
		current = next
	}
	// leaf 是路径末端的实际值。
	leaf := current[path[len(path)-1]]
	if leaf != "12.34" {
		t.Fatalf("金额字段 %s 应为元字符串 12.34，实际=%v", strings.Join(path, "."), leaf)
	}
}

// TestResaleDailyBriefHandlersContract 对 7 个端点的 200 响应逐一执行 OpenAPI 契约校验，
// 断言成功路径恰好调用对应端口一次、归属用户取自会话、金额为元字符串、空数组输出 [] 而非 null。
func TestResaleDailyBriefHandlersContract(t *testing.T) {
	// endpoint 是当前校验的端点用例。
	for _, endpoint := range resaleDailyBriefEndpointCases() {
		t.Run(endpoint.name, func(t *testing.T) {
			// brief、adv 是每个端点独立构造的成功替身，避免调用计数串扰。
			brief, adv := newResaleDailyBriefSuccessStubs()
			// server 是只注入两个替身的最小 Server。
			server := newResaleDailyBriefHandlerServer(brief, adv)
			// request 是带会话、真实方法与路径的请求。
			request := newResaleDailyBriefRequest(endpoint.method, endpoint.target, endpoint.body, true)
			// recorder 保存 handler 写出的完整响应。
			recorder := httptest.NewRecorder()
			endpoint.handler(server, recorder, request)
			assertOpenAPISuccessResponse(t, request, recorder)
			// briefCalls、advCalls 是成功路径后的端口调用计数。
			briefCalls, advCalls := brief.totalCalls(), adv.totalCalls()
			if endpoint.portKind == "brief" {
				if briefCalls != 1 || advCalls != 0 {
					t.Fatalf("简报端点应恰好调用简报端口 1 次，实际 brief=%d adv=%d", briefCalls, advCalls)
				}
				if brief.gotUserID != resaleAssistanceTestUserID {
					t.Fatalf("简报端口应收到会话用户 %d，实际=%d", resaleAssistanceTestUserID, brief.gotUserID)
				}
			} else {
				if advCalls != 1 || briefCalls != 0 {
					t.Fatalf("进阶端点应恰好调用进阶端口 1 次，实际 adv=%d brief=%d", advCalls, briefCalls)
				}
				if adv.gotUserID != resaleAssistanceTestUserID {
					t.Fatalf("进阶端口应收到会话用户 %d，实际=%d", resaleAssistanceTestUserID, adv.gotUserID)
				}
			}
			// 运行列表端点返回裸数组而非对象，逐字段断言不适用；其形状已由 OpenAPI 契约校验覆盖。
			if endpoint.name == "list_runs" {
				return
			}
			// payload 是解码后的响应 JSON 对象。
			payload := decodeResaleDailyBriefBody(t, recorder)
			switch endpoint.name {
			case "put_settings":
				if payload["time"] != "08:30" || payload["enabled"] != true {
					t.Fatalf("写入后应返回最新设置，实际=%s", recorder.Body.String())
				}
				if brief.gotSettings.Time != "08:30" || !brief.gotSettings.Enabled {
					t.Fatalf("端口应收到解析后的设置，实际=%+v", brief.gotSettings)
				}
			case "list_runs":
				if brief.gotLimit != 10 {
					t.Fatalf("端口应收到 limit=10，实际=%d", brief.gotLimit)
				}
			case "preview":
				if brief.gotUseAI {
					t.Fatalf("{} 请求体应解析为 useAI=false")
				}
				assertResaleDailyBriefYuan(t, payload, "metrics", "yesterday", "gross")
				// metrics 是嵌套的简报指标对象，供下钻断言压货明细数组首个元素的金额。
				metrics := payload["metrics"].(map[string]any)
				// pressureItems 是压货明细数组，首个元素的 expected_price 应为元字符串。
				pressureItems := metrics["pressure_items"].([]any)
				assertResaleDailyBriefYuan(t, pressureItems[0].(map[string]any), "expected_price")
			case "snapshot":
				assertResaleDailyBriefYuan(t, payload, "kelly", "hard_cap")
				assertResaleDailyBriefYuan(t, payload, "mvt", "switch_cost")
			case "bocpd":
				assertResaleDailyBriefYuan(t, payload, "reference_median")
				assertResaleDailyBriefYuan(t, payload, "latest_median")
				if adv.gotKeyword != "保温杯" || adv.gotMinDropBps != 1500 {
					t.Fatalf("端口应收到 keyword=保温杯 minDropBps=1500，实际=%q %d", adv.gotKeyword, adv.gotMinDropBps)
				}
			}
		})
	}
}

// TestResaleDailyBriefHandlersContractVariants 覆盖 preview/send 的空 body、{} 与 {"use_ai":true} 三种形态，
// 以及 limit 缺省、min_drop_bps 缺省与空数组输出 [] 的契约细节。
func TestResaleDailyBriefHandlersContractVariants(t *testing.T) {
	t.Run("preview_empty_body", func(t *testing.T) {
		// brief、adv 是本子测试独立构造的成功替身。
		brief, adv := newResaleDailyBriefSuccessStubs()
		// server 是只注入两个替身的最小 Server。
		server := newResaleDailyBriefHandlerServer(brief, adv)
		// request 是无请求体的预览请求。
		request := newResaleDailyBriefRequest(http.MethodPost, "/api/v1/resale/daily-brief/preview", "", true)
		// recorder 保存 handler 写出的完整响应。
		recorder := httptest.NewRecorder()
		server.previewResaleDailyBrief(recorder, request)
		assertOpenAPISuccessResponse(t, request, recorder)
		if brief.gotUseAI || brief.previewCalls != 1 {
			t.Fatalf("空 body 预览应以 useAI=false 调用端口 1 次，实际 useAI=%v calls=%d", brief.gotUseAI, brief.previewCalls)
		}
	})
	t.Run("preview_use_ai_true", func(t *testing.T) {
		// brief、adv 是本子测试独立构造的成功替身。
		brief, adv := newResaleDailyBriefSuccessStubs()
		// server 是只注入两个替身的最小 Server。
		server := newResaleDailyBriefHandlerServer(brief, adv)
		// request 是显式开启 AI 点评的预览请求。
		request := newResaleDailyBriefRequest(http.MethodPost, "/api/v1/resale/daily-brief/preview", `{"use_ai":true}`, true)
		// recorder 保存 handler 写出的完整响应。
		recorder := httptest.NewRecorder()
		server.previewResaleDailyBrief(recorder, request)
		assertOpenAPISuccessResponse(t, request, recorder)
		if !brief.gotUseAI || brief.previewCalls != 1 {
			t.Fatalf("use_ai=true 预览应以 useAI=true 调用端口 1 次，实际 useAI=%v calls=%d", brief.gotUseAI, brief.previewCalls)
		}
	})
	t.Run("send_empty_body", func(t *testing.T) {
		// brief、adv 是本子测试独立构造的成功替身。
		brief, adv := newResaleDailyBriefSuccessStubs()
		// server 是只注入两个替身的最小 Server。
		server := newResaleDailyBriefHandlerServer(brief, adv)
		// request 是无请求体的发送请求。
		request := newResaleDailyBriefRequest(http.MethodPost, "/api/v1/resale/daily-brief/send", "", true)
		// recorder 保存 handler 写出的完整响应。
		recorder := httptest.NewRecorder()
		server.sendResaleDailyBrief(recorder, request)
		assertOpenAPISuccessResponse(t, request, recorder)
		if brief.sendCalls != 1 {
			t.Fatalf("空 body 发送应调用端口 1 次，实际=%d", brief.sendCalls)
		}
	})
	t.Run("send_empty_object", func(t *testing.T) {
		// brief、adv 是本子测试独立构造的成功替身。
		brief, adv := newResaleDailyBriefSuccessStubs()
		// server 是只注入两个替身的最小 Server。
		server := newResaleDailyBriefHandlerServer(brief, adv)
		// request 是空对象请求体的发送请求。
		request := newResaleDailyBriefRequest(http.MethodPost, "/api/v1/resale/daily-brief/send", `{}`, true)
		// recorder 保存 handler 写出的完整响应。
		recorder := httptest.NewRecorder()
		server.sendResaleDailyBrief(recorder, request)
		assertOpenAPISuccessResponse(t, request, recorder)
		if brief.sendCalls != 1 {
			t.Fatalf("{} 发送应调用端口 1 次，实际=%d", brief.sendCalls)
		}
	})
	t.Run("runs_default_limit", func(t *testing.T) {
		// brief、adv 是本子测试独立构造的成功替身。
		brief, adv := newResaleDailyBriefSuccessStubs()
		// server 是只注入两个替身的最小 Server。
		server := newResaleDailyBriefHandlerServer(brief, adv)
		// request 是不带 limit 的运行列表请求。
		request := newResaleDailyBriefRequest(http.MethodGet, "/api/v1/resale/daily-brief/runs", "", true)
		// recorder 保存 handler 写出的完整响应。
		recorder := httptest.NewRecorder()
		server.listResaleDailyBriefRuns(recorder, request)
		assertOpenAPISuccessResponse(t, request, recorder)
		if brief.gotLimit != 20 {
			t.Fatalf("缺省 limit 应为 20，实际=%d", brief.gotLimit)
		}
	})
	t.Run("bocpd_default_min_drop", func(t *testing.T) {
		// brief、adv 是本子测试独立构造的成功替身。
		brief, adv := newResaleDailyBriefSuccessStubs()
		// server 是只注入两个替身的最小 Server。
		server := newResaleDailyBriefHandlerServer(brief, adv)
		// request 是不带 min_drop_bps 的 BOCPD 请求。
		request := newResaleDailyBriefRequest(http.MethodGet, "/api/v1/resale/advanced-models/bocpd?keyword=phone", "", true)
		// recorder 保存 handler 写出的完整响应。
		recorder := httptest.NewRecorder()
		server.getResaleAdvancedModelsBocpd(recorder, request)
		assertOpenAPISuccessResponse(t, request, recorder)
		if adv.gotMinDropBps != 1500 {
			t.Fatalf("缺省 min_drop_bps 应为 1500，实际=%d", adv.gotMinDropBps)
		}
	})
	t.Run("chi_router_binds_all_routes", func(t *testing.T) {
		// brief、adv 是本子测试独立构造的成功替身。
		brief, adv := newResaleDailyBriefSuccessStubs()
		// router 是注册了 7 条路由的 chi 测试路由。
		router := newResaleDailyBriefRouter(newResaleDailyBriefHandlerServer(brief, adv))
		// endpoint 是当前经路由分发的端点用例。
		for _, endpoint := range resaleDailyBriefEndpointCases() {
			// request 是带会话、真实方法与路径的请求。
			request := newResaleDailyBriefRequest(endpoint.method, endpoint.target, endpoint.body, true)
			// recorder 保存路由分发后的完整响应。
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)
			assertOpenAPISuccessResponse(t, request, recorder)
		}
	})
	t.Run("empty_arrays_serialize_as_brackets", func(t *testing.T) {
		// brief 预置空运行列表；adv 预置未解锁快照，三模型 Items 与 Warnings 均为 nil。
		brief := &stubDailyBriefPort{runs: nil}
		// adv 是 Warnings 与全部 Items 均为 nil 的进阶模型替身。
		adv := &stubAdvancedModelsPort{snapshot: resaleapp.AdvancedModelsSnapshot{UnreturnedSales: 29, RequiredSales: 30, JamesStein: resaleapp.JSModelResult{Status: "locked"}, MVT: resaleapp.MVTModelResult{Status: "locked"}, Kelly: resaleapp.KellyModelResult{Status: "locked"}}}
		// server 是只注入两个替身的最小 Server。
		server := newResaleDailyBriefHandlerServer(brief, adv)
		// runsRequest 是运行列表请求。
		runsRequest := newResaleDailyBriefRequest(http.MethodGet, "/api/v1/resale/daily-brief/runs", "", true)
		// runsRecorder 保存运行列表响应。
		runsRecorder := httptest.NewRecorder()
		server.listResaleDailyBriefRuns(runsRecorder, runsRequest)
		assertOpenAPISuccessResponse(t, runsRequest, runsRecorder)
		if strings.TrimSpace(runsRecorder.Body.String()) != "[]" {
			t.Fatalf("空运行列表应输出 []，实际=%s", runsRecorder.Body.String())
		}
		// snapshotRequest 是快照请求。
		snapshotRequest := newResaleDailyBriefRequest(http.MethodGet, "/api/v1/resale/advanced-models/snapshot", "", true)
		// snapshotRecorder 保存快照响应。
		snapshotRecorder := httptest.NewRecorder()
		server.getResaleAdvancedModelsSnapshot(snapshotRecorder, snapshotRequest)
		assertOpenAPISuccessResponse(t, snapshotRequest, snapshotRecorder)
		if strings.Contains(snapshotRecorder.Body.String(), "null") {
			t.Fatalf("快照响应不得含 null，实际=%s", snapshotRecorder.Body.String())
		}
	})
}
