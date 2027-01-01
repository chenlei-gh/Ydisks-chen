package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	recoveryapp "xianyu-go/internal/application/recovery"
	"xianyu-go/internal/auth"
	"xianyu-go/internal/db"
)

// fakeRecoveryPort 是 Server 恢复路由单测使用的内存桩端口。
type fakeRecoveryPort struct {
	// overview 控制概览返回数据。
	overview recoveryapp.OverviewResult
	// overviewErr 控制概览返回错误。
	overviewErr error
	// entries 控制账本明细返回数据。
	entries []recoveryapp.LedgerEntry
	// entriesErr 控制账本明细返回错误。
	entriesErr error
	// resolvedEntry 控制人工核对返回数据。
	resolvedEntry recoveryapp.LedgerEntry
	// resolveErr 控制人工核对返回错误。
	resolveErr error
	// triggerResult 控制手动触发返回数据。
	triggerResult recoveryapp.TriggerResult
	// triggerErr 控制手动触发返回错误。
	triggerErr error
	// lastCaller 记录最近一次调用方身份。
	lastCaller recoveryapp.Caller
	// lastFilter 记录最近一次账本筛选条件。
	lastFilter recoveryapp.LedgerFilter
	// lastEntryID 记录最近一次人工核对主键。
	lastEntryID int64
	// lastAction 记录最近一次人工核对动作。
	lastAction string
	// lastAccountID 记录最近一次触发的账号标识。
	lastAccountID string
}

// GetOverview 记录调用方并返回桩概览。
func (f *fakeRecoveryPort) GetOverview(_ context.Context, caller recoveryapp.Caller, _ string) (recoveryapp.OverviewResult, error) {
	f.lastCaller = caller
	if f.overviewErr != nil {
		return recoveryapp.OverviewResult{}, f.overviewErr
	}
	return f.overview, nil
}

// ListLedgerEntries 记录筛选条件并返回桩列表。
func (f *fakeRecoveryPort) ListLedgerEntries(_ context.Context, caller recoveryapp.Caller, filter recoveryapp.LedgerFilter) ([]recoveryapp.LedgerEntry, error) {
	f.lastCaller = caller
	f.lastFilter = filter
	if f.entriesErr != nil {
		return nil, f.entriesErr
	}
	return f.entries, nil
}

// ResolveLedgerEntry 记录核对参数并返回桩更新结果。
func (f *fakeRecoveryPort) ResolveLedgerEntry(_ context.Context, caller recoveryapp.Caller, entryID int64, action string) (recoveryapp.LedgerEntry, error) {
	f.lastCaller = caller
	f.lastEntryID = entryID
	f.lastAction = action
	if f.resolveErr != nil {
		return recoveryapp.LedgerEntry{}, f.resolveErr
	}
	return f.resolvedEntry, nil
}

// TriggerAccountRecovery 记录触发参数并返回桩调度反馈。
func (f *fakeRecoveryPort) TriggerAccountRecovery(_ context.Context, caller recoveryapp.Caller, accountID string) (recoveryapp.TriggerResult, error) {
	f.lastCaller = caller
	f.lastAccountID = accountID
	if f.triggerErr != nil {
		return recoveryapp.TriggerResult{}, f.triggerErr
	}
	return f.triggerResult, nil
}

// newRecoveryTestRequest 构造附带会话与可选 chi 路径变量的测试请求。
func newRecoveryTestRequest(method, target, body string, params map[string]string, withSession bool, isAdmin bool) *http.Request {
	// req 构造基础 HTTP 请求。
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	// ctx 暂存请求上下文。
	ctx := req.Context()
	if len(params) > 0 {
		// rc 构造路径参数上下文。
		rc := chi.NewRouteContext()
		// key、value 写入测试路由变量。
		for key, value := range params {
			rc.URLParams.Add(key, value)
		}
		ctx = context.WithValue(ctx, chi.RouteCtxKey, rc)
	}
	if withSession {
		ctx = auth.WithSession(ctx, &db.Session{UserID: 7, Username: "tester", IsAdmin: isAdmin})
	}
	return req.WithContext(ctx)
}

// TestRecoveryHandlersSuccessAndContracts 验证四个恢复接口的成功响应与参数透传。
func TestRecoveryHandlersSuccessAndContracts(t *testing.T) {
	// port 构造返回非敏感夹具数据的桩端口。
	port := &fakeRecoveryPort{
		overview: recoveryapp.OverviewResult{
			Accounts: []recoveryapp.AccountOverview{{
				AccountID:          "acc-1",
				Remark:             "测试账号",
				LastRecoveryStatus: "ok",
				NeedsReviewCount:   1,
				FailedCount:        2,
			}},
			Summary:          recoveryapp.LedgerSummary{Total: 5, Uncertain: 1, Failed: 2, Sent: 2},
			SchedulerEnabled: true,
		},
		entries: []recoveryapp.LedgerEntry{{
			ID:           11,
			AccountID:    "acc-1",
			ChatID:       "chat-1",
			MessageKey:   "msg-1",
			Status:       recoveryapp.LedgerStatusUncertain,
			AttemptCount: 1,
		}},
		resolvedEntry: recoveryapp.LedgerEntry{
			ID:        11,
			AccountID: "acc-1",
			Status:    recoveryapp.LedgerStatusSent,
			ErrorKind: "manual_sent",
		},
		triggerResult: recoveryapp.TriggerResult{
			AccountID:         "acc-1",
			Status:            recoveryapp.TriggerStatusCooldown,
			RetryAfterSeconds: 25,
		},
	}
	// srv 构造仅注入恢复端口的最小 Server。
	srv := &Server{applications: &ApplicationPorts{recovery: port}}

	// ovRec 验证概览响应。
	ovRec := httptest.NewRecorder()
	srv.getRecoveryOverview(ovRec, newRecoveryTestRequest(http.MethodGet, "/api/v1/recovery/overview?account_id=acc-1", "", nil, true, false))
	if ovRec.Code != http.StatusOK {
		t.Fatalf("期望概览返回 200，实际 %d body=%s", ovRec.Code, ovRec.Body.String())
	}
	// ovResp 解码概览响应体。
	var ovResp recoveryOverviewResponse
	// ovErr 保存解码错误。
	if ovErr := json.Unmarshal(ovRec.Body.Bytes(), &ovResp); ovErr != nil {
		t.Fatalf("解析概览响应失败: %v", ovErr)
	}
	if !ovResp.SchedulerEnabled || len(ovResp.Accounts) != 1 || ovResp.Summary.Total != 5 || port.lastCaller.UserID != 7 || port.lastCaller.IsAdmin {
		t.Fatalf("概览响应或调用方不匹配: resp=%+v caller=%+v", ovResp, port.lastCaller)
	}

	// listRec 验证账本查询参数透传。
	listRec := httptest.NewRecorder()
	srv.listRecoveryLedger(listRec, newRecoveryTestRequest(http.MethodGet, "/api/v1/recovery/ledger?account_id=acc-1&status=attention&limit=30", "", nil, true, true))
	if listRec.Code != http.StatusOK || port.lastFilter.Limit != 30 || port.lastFilter.Status != "attention" || !port.lastCaller.IsAdmin {
		t.Fatalf("账本查询响应异常: code=%d filter=%+v caller=%+v", listRec.Code, port.lastFilter, port.lastCaller)
	}

	// resRec 验证人工核对响应。
	resRec := httptest.NewRecorder()
	srv.resolveRecoveryLedgerEntry(resRec, newRecoveryTestRequest(http.MethodPost, "/api/v1/recovery/ledger/11/resolve", `{"action":"mark_sent"}`, map[string]string{"entry_id": "11"}, true, false))
	if resRec.Code != http.StatusOK || port.lastEntryID != 11 || port.lastAction != "mark_sent" {
		t.Fatalf("人工核对响应异常: code=%d body=%s entry=%d action=%s", resRec.Code, resRec.Body.String(), port.lastEntryID, port.lastAction)
	}

	// trigRec 验证手动触发响应。
	trigRec := httptest.NewRecorder()
	srv.triggerAccountRecovery(trigRec, newRecoveryTestRequest(http.MethodPost, "/api/v1/recovery/accounts/acc-1/trigger", "", map[string]string{"account_id": "acc-1"}, true, false))
	if trigRec.Code != http.StatusOK || port.lastAccountID != "acc-1" {
		t.Fatalf("手动触发响应异常: code=%d body=%s", trigRec.Code, trigRec.Body.String())
	}
	// trigResp 解码触发响应体。
	var trigResp recoveryTriggerResponse
	// trigErr 保存解码错误。
	if trigErr := json.Unmarshal(trigRec.Body.Bytes(), &trigResp); trigErr != nil {
		t.Fatalf("解析触发响应失败: %v", trigErr)
	}
	if trigResp.Status != "cooldown" || trigResp.RetryAfterSeconds != 25 {
		t.Fatalf("触发响应字段不匹配: %+v", trigResp)
	}
}

// TestRecoveryHandlersErrorsAndUnavailable 验证未装配、未认证、参数错误、404 与 409 错误映射。
func TestRecoveryHandlersErrorsAndUnavailable(t *testing.T) {
	// unavailSrv 模拟未装配恢复服务。
	unavailSrv := &Server{applications: &ApplicationPorts{}}
	// unavailRec 接收 503 响应。
	unavailRec := httptest.NewRecorder()
	unavailSrv.getRecoveryOverview(unavailRec, newRecoveryTestRequest(http.MethodGet, "/api/v1/recovery/overview", "", nil, true, false))
	if unavailRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("期望未装配返回 503，实际 %d", unavailRec.Code)
	}

	// port 构造错误映射桩端口。
	port := &fakeRecoveryPort{}
	// srv 构造测试 Server。
	srv := &Server{applications: &ApplicationPorts{recovery: port}}

	// unauthRec 验证未登录返回 401。
	unauthRec := httptest.NewRecorder()
	srv.getRecoveryOverview(unauthRec, newRecoveryTestRequest(http.MethodGet, "/api/v1/recovery/overview", "", nil, false, false))
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("期望未登录返回 401，实际 %d", unauthRec.Code)
	}

	// badLimitRec 验证非法 limit 返回 400。
	badLimitRec := httptest.NewRecorder()
	srv.listRecoveryLedger(badLimitRec, newRecoveryTestRequest(http.MethodGet, "/api/v1/recovery/ledger?limit=abc", "", nil, true, false))
	if badLimitRec.Code != http.StatusBadRequest {
		t.Fatalf("期望非法 limit 返回 400，实际 %d", badLimitRec.Code)
	}

	// badBodyRec 验证非法 JSON 返回 400。
	badBodyRec := httptest.NewRecorder()
	srv.resolveRecoveryLedgerEntry(badBodyRec, newRecoveryTestRequest(http.MethodPost, "/api/v1/recovery/ledger/1/resolve", `{invalid`, map[string]string{"entry_id": "1"}, true, false))
	if badBodyRec.Code != http.StatusBadRequest {
		t.Fatalf("期望非法请求体返回 400，实际 %d", badBodyRec.Code)
	}

	port.resolveErr = recoveryapp.ErrConflict
	// conflictRec 验证冲突错误返回 409。
	conflictRec := httptest.NewRecorder()
	srv.resolveRecoveryLedgerEntry(conflictRec, newRecoveryTestRequest(http.MethodPost, "/api/v1/recovery/ledger/1/resolve", `{"action":"mark_sent"}`, map[string]string{"entry_id": "1"}, true, false))
	if conflictRec.Code != http.StatusConflict {
		t.Fatalf("期望冲突返回 409，实际 %d", conflictRec.Code)
	}

	port.triggerErr = recoveryapp.ErrNotFound
	// notFoundRec 验证不存在或无权账号返回 404。
	notFoundRec := httptest.NewRecorder()
	srv.triggerAccountRecovery(notFoundRec, newRecoveryTestRequest(http.MethodPost, "/api/v1/recovery/accounts/missing/trigger", "", map[string]string{"account_id": "missing"}, true, false))
	if notFoundRec.Code != http.StatusNotFound {
		t.Fatalf("期望不存在账号返回 404，实际 %d", notFoundRec.Code)
	}
}
