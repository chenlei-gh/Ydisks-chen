package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	resaleapp "xianyu-go/internal/application/resale"
)

// resaleDailyBriefTestCents 是契约用例统一使用的金额夹具（1234 分），对应响应里的元字符串 "12.34"。
const resaleDailyBriefTestCents int64 = 1234

// resaleDailyBriefForgedUserID 是伪造用户参数用例在 query 里塞入的他人主键；
// 它与会话用户不同，用来证明 7 个端点的 userID 恒取自认证会话。
const resaleDailyBriefForgedUserID = "999"

// resaleDailyBriefLeakProbeText 是端口替身模拟的底层失败原文；它绝不能出现在任何对外响应里。
const resaleDailyBriefLeakProbeText = "secret internal dsn"

// stubDailyBriefPort 是每日简报窄端口的测试替身，显式实现全部五个方法，绝不内嵌 nil 接口。
// 每个方法各自带计数字段：处理顺序断言（401 / 400 / 端口缺失必须先于端口调用）完全依赖这些计数。
// 本替身零落库、零平台请求、零通知，只回传预置的应用层读模型。
type stubDailyBriefPort struct {
	// settings 是读取设置方法返回的应用层设置。
	settings resaleapp.DailyBriefSettings
	// settingsErr 是读取设置方法模拟的应用错误；nil 表示调用成功。
	settingsErr error
	// settingsCalls 记录读取设置方法被调用的次数。
	settingsCalls int
	// updateResult 是写入设置方法返回的最新设置。
	updateResult resaleapp.DailyBriefSettings
	// updateErr 是写入设置方法模拟的应用错误；nil 表示调用成功。
	updateErr error
	// updateCalls 记录写入设置方法被调用的次数。
	updateCalls int
	// gotSettings 记录最近一次收到的设置入参，用于证明 Time 经 TrimSpace 后原样传入端口。
	gotSettings resaleapp.DailyBriefSettings
	// runs 是运行列表方法返回的应用层切片；nil 时用于证明响应输出 [] 而非 null。
	runs []resaleapp.DailyBriefRun
	// runsErr 是运行列表方法模拟的应用错误；nil 表示调用成功。
	runsErr error
	// runsCalls 记录运行列表方法被调用的次数。
	runsCalls int
	// gotLimit 记录最近一次收到的返回条数上限。
	gotLimit int
	// previewResult 是预览方法返回的应用层结果。
	previewResult resaleapp.DailyBriefResult
	// previewErr 是预览方法模拟的应用错误；nil 表示调用成功。
	previewErr error
	// previewCalls 记录预览方法被调用的次数。
	previewCalls int
	// gotUseAI 记录最近一次收到的是否尝试 AI 点评开关。
	gotUseAI bool
	// sendResult 是手动发送方法返回的应用层结果。
	sendResult resaleapp.DailyBriefResult
	// sendErr 是手动发送方法模拟的应用错误；nil 表示调用成功。
	sendErr error
	// sendCalls 记录手动发送方法被调用的次数。
	sendCalls int
	// gotUserID 记录最近一次收到的归属用户主键，用于证明 userID 来自会话而不是请求伪造字段。
	gotUserID int64
}

// GetDailyBriefSettings 记录调用次数与归属用户后返回预置的设置。
// ctx 由 handler 原样传入；userID 是会话用户。返回值依次是预置设置与预置失败原因。
func (s *stubDailyBriefPort) GetDailyBriefSettings(_ context.Context, userID int64) (resaleapp.DailyBriefSettings, error) {
	s.settingsCalls++
	s.gotUserID = userID
	return s.settings, s.settingsErr
}

// UpdateDailyBriefSettings 记录调用次数、归属用户与完整设置入参后返回预置的最新设置。
// ctx 由 handler 原样传入；userID 是会话用户；settings 是传输层预检后的目标设置。
// 返回值依次是预置设置与预置失败原因。
func (s *stubDailyBriefPort) UpdateDailyBriefSettings(_ context.Context, userID int64, settings resaleapp.DailyBriefSettings) (resaleapp.DailyBriefSettings, error) {
	s.updateCalls++
	s.gotUserID = userID
	s.gotSettings = settings
	return s.updateResult, s.updateErr
}

// ListDailyBriefRuns 记录调用次数、归属用户与返回条数后返回预置的运行记录切片。
// ctx 由 handler 原样传入；userID 是会话用户；limit 是解析后的返回条数上限。
// 返回值依次是预置切片与预置失败原因。
func (s *stubDailyBriefPort) ListDailyBriefRuns(_ context.Context, userID int64, limit int) ([]resaleapp.DailyBriefRun, error) {
	s.runsCalls++
	s.gotUserID = userID
	s.gotLimit = limit
	return s.runs, s.runsErr
}

// PreviewDailyBrief 记录调用次数、归属用户与 AI 开关后返回预置的预览结果。
// ctx 由 handler 原样传入；userID 是会话用户；useAI 是请求体里的 AI 点评开关。
// 返回值依次是预置结果与预置失败原因。
func (s *stubDailyBriefPort) PreviewDailyBrief(_ context.Context, userID int64, useAI bool) (resaleapp.DailyBriefResult, error) {
	s.previewCalls++
	s.gotUserID = userID
	s.gotUseAI = useAI
	return s.previewResult, s.previewErr
}

// SendDailyBrief 记录调用次数与归属用户后返回预置的生成结果。
// ctx 由 handler 原样传入；userID 是会话用户。返回值依次是预置结果与预置失败原因。
func (s *stubDailyBriefPort) SendDailyBrief(_ context.Context, userID int64) (resaleapp.DailyBriefResult, error) {
	s.sendCalls++
	s.gotUserID = userID
	return s.sendResult, s.sendErr
}

// totalCalls 返回五个方法被调用的总次数，供「提前返回分支端口零调用」断言使用。
// 返回值是全部方法计数之和；任何一个方法被触碰都会让它非零。
func (s *stubDailyBriefPort) totalCalls() int {
	return s.settingsCalls + s.updateCalls + s.runsCalls + s.previewCalls + s.sendCalls
}

// stubAdvancedModelsPort 是进阶模型窄端口的测试替身，显式实现全部两个方法，绝不内嵌 nil 接口。
// 本替身只读本地预置结果，零平台请求、零写入。
type stubAdvancedModelsPort struct {
	// snapshot 是快照方法返回的应用层结果。
	snapshot resaleapp.AdvancedModelsSnapshot
	// snapshotErr 是快照方法模拟的应用错误；nil 表示调用成功。
	snapshotErr error
	// snapshotCalls 记录快照方法被调用的次数。
	snapshotCalls int
	// bocpd 是 BOCPD 方法返回的应用层结果。
	bocpd resaleapp.BOCPDResult
	// bocpdErr 是 BOCPD 方法模拟的应用错误；nil 表示调用成功。
	bocpdErr error
	// bocpdCalls 记录 BOCPD 方法被调用的次数。
	bocpdCalls int
	// gotKeyword 记录最近一次收到的关键词，用于证明 TrimSpace 后的值被原样传入端口。
	gotKeyword string
	// gotMinDropBps 记录最近一次收到的最小跌幅门限。
	gotMinDropBps int
	// gotUserID 记录最近一次收到的归属用户主键。
	gotUserID int64
}

// GetAdvancedModelsSnapshot 记录调用次数与归属用户后返回预置的三模型快照。
// ctx 由 handler 原样传入；userID 是会话用户。返回值依次是预置快照与预置失败原因。
func (s *stubAdvancedModelsPort) GetAdvancedModelsSnapshot(_ context.Context, userID int64) (resaleapp.AdvancedModelsSnapshot, error) {
	s.snapshotCalls++
	s.gotUserID = userID
	return s.snapshot, s.snapshotErr
}

// GetBOCPDObservation 记录调用次数与三个入参后返回预置的 BOCPD 观察。
// ctx 由 handler 原样传入；userID 是会话用户；keyword 是 TrimSpace 后的关键词；minDropBps 是解析后的门限。
// 返回值依次是预置观察与预置失败原因。
func (s *stubAdvancedModelsPort) GetBOCPDObservation(_ context.Context, userID int64, keyword string, minDropBps int) (resaleapp.BOCPDResult, error) {
	s.bocpdCalls++
	s.gotUserID = userID
	s.gotKeyword = keyword
	s.gotMinDropBps = minDropBps
	return s.bocpd, s.bocpdErr
}

// totalCalls 返回两个方法被调用的总次数，供「提前返回分支端口零调用」断言使用。
// 返回值是全部方法计数之和。
func (s *stubAdvancedModelsPort) totalCalls() int {
	return s.snapshotCalls + s.bocpdCalls
}

// 编译期断言：简报替身显式实现窄端口全部五个方法，内嵌 nil 接口的写法会在这里编译失败。
var _ ResaleDailyBriefPort = (*stubDailyBriefPort)(nil)

// 编译期断言：进阶模型替身显式实现窄端口全部两个方法。
var _ ResaleAdvancedModelsPort = (*stubAdvancedModelsPort)(nil)

// resaleDailyBriefTestMetrics 返回一份字段齐全的简报指标夹具；全部金额均为 1234 分。
// 返回值供 preview 与 send 共用，并覆盖两个嵌套窗口、压货明细、待核对明细与账号健康。
func resaleDailyBriefTestMetrics() resaleapp.DailyBriefMetrics {
	// window 是窗口指标夹具；6 个金额字段全部设为 1234 分以校验元字符串转换。
	window := resaleapp.BriefWindowMetrics{
		SaleCount: 12, GrossCents: resaleDailyBriefTestCents, PlatformFeeCents: resaleDailyBriefTestCents,
		ExpectedReturnLossCents: resaleDailyBriefTestCents, EstimatedNetCents: resaleDailyBriefTestCents, WindowReturnCount: 1,
		WindowReturnLossCents: resaleDailyBriefTestCents, ActualNetCents: resaleDailyBriefTestCents, ReturnedSaleCount: 1,
		UnknownCostSales: 0, ResaleCalls: 5, ResaleFailedCalls: 0, ResaleTotalTokens: 3200,
		AccountCalls: 20, AccountFailedCalls: 1, AccountTotalTokens: 18000,
	}
	return resaleapp.DailyBriefMetrics{
		WindowStartUnix: 1767110400, WindowEndUnix: 1767196800, SevenDayStartUnix: 1766592000, SevenDayEndUnix: 1767196800,
		RunDate: "2026-12-31", StatDate: "2026-12-30", Yesterday: window, Last7Days: window,
		FloorIntentAvailable: false, FloorIntentNote: resaleapp.DailyBriefFloorIntentNote, TaggedConversationCount: 4,
		PressureEnabled: true, PressureThresholdDays: 10, PressureCount: 2,
		PressureItems: []resaleapp.BriefPressureItem{{
			PurchaseID: 42, Title: "iPhone 15 128G", PressureDays: 15, ThresholdDays: 10, OverDays: 5,
			ExpectedPriceCents: resaleDailyBriefTestCents, FloorPriceCents: resaleDailyBriefTestCents,
			SuggestedPriceCents: resaleDailyBriefTestCents, ActualDropCents: resaleDailyBriefTestCents, Reason: "压货超阈值",
		}},
		ReconcilePendingCount: 1,
		ReconcileItems: []resaleapp.BriefReconcileItem{{
			ID: 7, CaseType: "refund_mismatch", OrderID: "order-1", AmountCents: resaleDailyBriefTestCents, Reason: "退款不一致", UpdatedAtUnix: 1767148800,
		}},
		AutomationNeedsReviewCount: 0, AutomationDeadLetterCount: 0, DenoiseDegradedBatches7d: 1,
		Accounts:     resaleapp.BriefAccountHealth{AccountTotal: 3, AccountEnabled: 2, AccountDisabled: 1, AccountOnline: 1, AccountAuthExpired: 1, RuntimeAvailable: true},
		AIBudgetNote: resaleapp.DailyBriefAIBudgetNote,
	}
}

// resaleDailyBriefTestResult 返回一份预览语义的简报结果夹具。
// Run 的 ID 为 0、TriggerSource 与 Status 为 preview，与真实预览的应用层构造一致；Metrics 全部金额为 1234 分。
func resaleDailyBriefTestResult() resaleapp.DailyBriefResult {
	return resaleapp.DailyBriefResult{
		Run: resaleapp.DailyBriefRun{
			ID: 0, UserID: resaleAssistanceTestUserID, RunKey: "preview", RunDate: "2026-12-31",
			TriggerSource: resaleapp.BriefTriggerPreview, Status: resaleapp.BriefTriggerPreview,
			WindowStartUnix: 1767110400, WindowEndUnix: 1767196800, TextSource: resaleapp.BriefTextSourceRule,
			Title: "转卖每日简报 2026-12-30", Body: "昨日成交 12 单。", AINote: "", ChannelCount: 0,
			Notified: false, AttemptCount: 0, StartedAtUnix: 1767196800, FinishedAtUnix: 1767196800,
			CreatedAtUnix: 1767196800, UpdatedAtUnix: 1767196800,
		},
		Metrics: resaleDailyBriefTestMetrics(),
	}
}

// resaleDailyBriefTestSnapshot 返回一份已解锁且含一条明细的三模型快照夹具。
// 全部金额均为 1234 分；status 与 action 取契约 enum 内的值，供 OpenAPI 契约校验通过。
func resaleDailyBriefTestSnapshot() resaleapp.AdvancedModelsSnapshot {
	return resaleapp.AdvancedModelsSnapshot{
		UnreturnedSales: 35, RequiredSales: 30, GateReached: true, Truncated: false,
		Warnings: []string{"只读观察"},
		JamesStein: resaleapp.JSModelResult{
			Status: "ready", Reason: "", ShrinkWeightBps: 6500, PriorMeanConcessionBps: 260,
			Items: []resaleapp.JSCategoryItem{{
				Category: "手机", SampleCount: 20, TotalSales: 24, RawConcessionBps: 320, ShrunkConcessionBps: 280,
				ReturnRateBps: 1250, MedianDaysToSell: 9, MedianReached: true, SellProb30DaysBps: 6800,
			}},
		},
		MVT: resaleapp.MVTModelResult{
			Status: "ready", Reason: "", ShopDailyReturnBps: 180, AvgHoldSeconds: 432000,
			TurnoverSampleCount: 35, ProfitSampleCount: 35, SwitchCostCents: resaleDailyBriefTestCents,
			Items: []resaleapp.MVTSignalItem{{
				PurchaseID: 42, Title: "iPhone 15 128G", Category: "手机", PressureDays: 18, KM7DaySellProbBps: 2100,
				ClearPriceCents: resaleDailyBriefTestCents, ClearProceedsCents: resaleDailyBriefTestCents, ExpectedNetCents: resaleDailyBriefTestCents,
				ExpectedHold7dProfitCents: resaleDailyBriefTestCents, LiquidateReinvest7dGainCents: resaleDailyBriefTestCents,
				MarginalAdvantageCents: resaleDailyBriefTestCents, Action: "hold", Reason: "边际优势未达阈值",
			}},
		},
		Kelly: resaleapp.KellyModelResult{
			Status: "ready", Reason: "", HardCapConfigured: true, HardCapCents: resaleDailyBriefTestCents,
			Items: []resaleapp.KellyCategoryItem{{
				Category: "手机", Status: "ready", SampleCount: 15, MeanReturnBps: 1200, VolatilityBps: 800,
				FractionKellyBps: 1500, HardCapCents: resaleDailyBriefTestCents, SuggestedCapCents: resaleDailyBriefTestCents, Reason: "只读参考",
			}},
		},
	}
}

// resaleDailyBriefTestBOCPD 返回一份 normal 状态的 BOCPD 观察夹具；两个中位数均为 1234 分。
func resaleDailyBriefTestBOCPD() resaleapp.BOCPDResult {
	return resaleapp.BOCPDResult{
		Keyword: "保温杯", MinDropBps: 1500, TotalBatches: 18, ObservedBatches: 18, WindowBatchLimit: 60, RequiredBatches: 15,
		Status: "normal", ChangeProbBps: 1200, ReferenceMedianCents: resaleDailyBriefTestCents, LatestMedianCents: resaleDailyBriefTestCents,
		DropBps: 250, Alert: false, Reason: "未达到双门限",
	}
}

// newResaleDailyBriefHandlerServer 构造只装配两个窄端口的最小 Server。
// brief 与 adv 任一为 nil 时模拟对应能力未接入；返回值不启动监听，仅供 handler 直接调用或挂到 chi 测试路由。
func newResaleDailyBriefHandlerServer(brief ResaleDailyBriefPort, adv ResaleAdvancedModelsPort) *Server {
	return &Server{applications: &ApplicationPorts{resaleDailyBrief: brief, resaleAdvancedModels: adv}}
}

// newResaleDailyBriefSuccessStubs 构造预置全部成功返回值的两个端口替身。
// 返回值依次是简报替身与进阶模型替身；每个子测试独立构造，避免调用计数与入参记录串扰。
func newResaleDailyBriefSuccessStubs() (*stubDailyBriefPort, *stubAdvancedModelsPort) {
	// brief 预置五个简报方法的成功返回值；运行列表默认含一条记录。
	brief := &stubDailyBriefPort{
		settings:      resaleapp.DailyBriefSettings{Enabled: true, Time: "09:00"},
		updateResult:  resaleapp.DailyBriefSettings{Enabled: true, Time: "08:30"},
		runs:          []resaleapp.DailyBriefRun{resaleDailyBriefTestResult().Run},
		previewResult: resaleDailyBriefTestResult(),
		sendResult:    resaleDailyBriefTestResult(),
	}
	// adv 预置两个进阶模型方法的成功返回值。
	adv := &stubAdvancedModelsPort{snapshot: resaleDailyBriefTestSnapshot(), bocpd: resaleDailyBriefTestBOCPD()}
	return brief, adv
}

// newResaleDailyBriefRequest 构造带认证会话的简报端点请求。
// 直接调用 handler 时没有认证中间件，会话必须显式注入；本 helper 复用既有构造器，
// 会话用户固定为 resaleAssistanceTestUserID；method 与 target 决定请求方法与真实 URL；body 是请求体文本；
// authenticate 为假时模拟缺失会话。
func newResaleDailyBriefRequest(method, target, body string, authenticate bool) *http.Request {
	return newResaleAssistanceRequest(method, target, body, nil, authenticate)
}

// newResaleDailyBriefRouter 构造只注册 7 条简报路由的 chi 测试路由。
// 真实路由文件由主代理统一收口，这里在测试内独立注册以验证 handler 方法与路径绑定正确；
// server 是已注入端口的最小 Server。
func newResaleDailyBriefRouter(server *Server) http.Handler {
	// router 是未挂认证中间件的 chi 路由，会话由请求构造器直接注入。
	router := chi.NewRouter()
	router.Get("/api/v1/resale/daily-brief/settings", server.getResaleDailyBriefSettings)
	router.Put("/api/v1/resale/daily-brief/settings", server.putResaleDailyBriefSettings)
	router.Get("/api/v1/resale/daily-brief/runs", server.listResaleDailyBriefRuns)
	router.Post("/api/v1/resale/daily-brief/preview", server.previewResaleDailyBrief)
	router.Post("/api/v1/resale/daily-brief/send", server.sendResaleDailyBrief)
	router.Get("/api/v1/resale/advanced-models/snapshot", server.getResaleAdvancedModelsSnapshot)
	router.Get("/api/v1/resale/advanced-models/bocpd", server.getResaleAdvancedModelsBocpd)
	return router
}

// resaleDailyBriefEndpointCase 描述一个简报端点的真实请求形态与错误注入点。
// 契约、401、500、错误映射、端口缺失与隔离用例共用这张表，保证 7 个端点被同一套口径覆盖。
type resaleDailyBriefEndpointCase struct {
	// name 是子测试名。
	name string
	// method 是 HTTP 方法。
	method string
	// target 是真实 URL；OpenAPI 路由器按它匹配 operation。
	target string
	// body 是请求体文本；GET 与空 body 的 POST 为空串。
	body string
	// handler 是端点 handler 的方法表达式，供直接调用场景复用。
	handler func(*Server, http.ResponseWriter, *http.Request)
	// portKind 标记端点消费的端口类别：brief 表示简报端口，adv 表示进阶模型端口。
	portKind string
	// setError 把应用错误注入该端点实际调用的端口方法，供错误映射与泄露探针用例复用。
	setError func(*stubDailyBriefPort, *stubAdvancedModelsPort, error)
}

// resaleDailyBriefEndpointCases 返回 7 个端点的完整用例表。
// 返回值顺序与路由登记顺序一致；每个端点的 setError 只触碰它真正消费的那个替身字段。
func resaleDailyBriefEndpointCases() []resaleDailyBriefEndpointCase {
	return []resaleDailyBriefEndpointCase{
		{
			name: "get_settings", method: http.MethodGet, target: "/api/v1/resale/daily-brief/settings",
			portKind: "brief", handler: (*Server).getResaleDailyBriefSettings,
			// setError 把失败原因注入设置读取方法；brief 是简报替身，adv 替身不被本端点触碰，err 是待注入错误。
			setError: func(brief *stubDailyBriefPort, _ *stubAdvancedModelsPort, err error) { brief.settingsErr = err },
		},
		{
			name: "put_settings", method: http.MethodPut, target: "/api/v1/resale/daily-brief/settings",
			body: `{"enabled":true,"time":"08:30"}`, portKind: "brief", handler: (*Server).putResaleDailyBriefSettings,
			// setError 把失败原因注入设置写入方法；brief 是简报替身，adv 替身不被本端点触碰，err 是待注入错误。
			setError: func(brief *stubDailyBriefPort, _ *stubAdvancedModelsPort, err error) { brief.updateErr = err },
		},
		{
			name: "list_runs", method: http.MethodGet, target: "/api/v1/resale/daily-brief/runs?limit=10",
			portKind: "brief", handler: (*Server).listResaleDailyBriefRuns,
			// setError 把失败原因注入运行列表方法；brief 是简报替身，adv 替身不被本端点触碰，err 是待注入错误。
			setError: func(brief *stubDailyBriefPort, _ *stubAdvancedModelsPort, err error) { brief.runsErr = err },
		},
		{
			name: "preview", method: http.MethodPost, target: "/api/v1/resale/daily-brief/preview",
			body: `{}`, portKind: "brief", handler: (*Server).previewResaleDailyBrief,
			// setError 把失败原因注入预览方法；brief 是简报替身，adv 替身不被本端点触碰，err 是待注入错误。
			setError: func(brief *stubDailyBriefPort, _ *stubAdvancedModelsPort, err error) { brief.previewErr = err },
		},
		{
			name: "send", method: http.MethodPost, target: "/api/v1/resale/daily-brief/send",
			portKind: "brief", handler: (*Server).sendResaleDailyBrief,
			// setError 把失败原因注入发送方法；brief 是简报替身，adv 替身不被本端点触碰，err 是待注入错误。
			setError: func(brief *stubDailyBriefPort, _ *stubAdvancedModelsPort, err error) { brief.sendErr = err },
		},
		{
			name: "snapshot", method: http.MethodGet, target: "/api/v1/resale/advanced-models/snapshot",
			portKind: "adv", handler: (*Server).getResaleAdvancedModelsSnapshot,
			// setError 把失败原因注入快照方法；adv 是进阶模型替身，brief 替身不被本端点触碰，err 是待注入错误。
			setError: func(_ *stubDailyBriefPort, adv *stubAdvancedModelsPort, err error) { adv.snapshotErr = err },
		},
		{
			name: "bocpd", method: http.MethodGet, target: "/api/v1/resale/advanced-models/bocpd?keyword=%E4%BF%9D%E6%B8%A9%E6%9D%AF&min_drop_bps=1500",
			portKind: "adv", handler: (*Server).getResaleAdvancedModelsBocpd,
			// setError 把失败原因注入 BOCPD 方法；adv 是进阶模型替身，brief 替身不被本端点触碰，err 是待注入错误。
			setError: func(_ *stubDailyBriefPort, adv *stubAdvancedModelsPort, err error) { adv.bocpdErr = err },
		},
	}
}

// TestResaleDailyBriefHandlersErrorsAndBoundaries 覆盖 401、端口缺失、参数边界、请求体校验与错误映射。
func TestResaleDailyBriefHandlersErrorsAndBoundaries(t *testing.T) {
	t.Run("unauthenticated_returns_401_without_port_calls", func(t *testing.T) {
		// brief、adv 是本子测试独立构造的成功替身。
		brief, adv := newResaleDailyBriefSuccessStubs()
		// server 是只注入两个替身的最小 Server。
		server := newResaleDailyBriefHandlerServer(brief, adv)
		// endpoint 是当前校验的端点用例。
		for _, endpoint := range resaleDailyBriefEndpointCases() {
			// request 是不带会话的请求。
			request := newResaleDailyBriefRequest(endpoint.method, endpoint.target, endpoint.body, false)
			// recorder 保存 handler 写出的完整响应。
			recorder := httptest.NewRecorder()
			endpoint.handler(server, recorder, request)
			if recorder.Code != http.StatusUnauthorized {
				t.Fatalf("%s 未登录应 401，实际=%d body=%s", endpoint.name, recorder.Code, recorder.Body.String())
			}
		}
		if brief.totalCalls() != 0 || adv.totalCalls() != 0 {
			t.Fatalf("未登录时端口零调用，实际 brief=%d adv=%d", brief.totalCalls(), adv.totalCalls())
		}
	})
	t.Run("nil_ports_return_500_fixed_messages", func(t *testing.T) {
		// server 是两个端口均未装配的最小 Server。
		server := newResaleDailyBriefHandlerServer(nil, nil)
		// endpoint 是当前校验的端点用例。
		for _, endpoint := range resaleDailyBriefEndpointCases() {
			// request 是带会话的请求。
			request := newResaleDailyBriefRequest(endpoint.method, endpoint.target, endpoint.body, true)
			// recorder 保存 handler 写出的完整响应。
			recorder := httptest.NewRecorder()
			endpoint.handler(server, recorder, request)
			if recorder.Code != http.StatusInternalServerError {
				t.Fatalf("%s 端口缺失应 500，实际=%d body=%s", endpoint.name, recorder.Code, recorder.Body.String())
			}
			// wantMessage 是该端口类别对应的固定文案。
			wantMessage := resaleDailyBriefPortMissingMessage
			if endpoint.portKind == "adv" {
				wantMessage = resaleAdvancedModelsPortMissingMessage
			}
			if !strings.Contains(recorder.Body.String(), wantMessage) {
				t.Fatalf("%s 端口缺失文案应为 %q，实际=%s", endpoint.name, wantMessage, recorder.Body.String())
			}
		}
	})
	t.Run("put_settings_rejects_malformed_bodies", func(t *testing.T) {
		// bodies 是 6 种全部应 400 的请求体：空 body、缺 time、缺 enabled、未知字段、单位数小时、多段 JSON。
		bodies := []string{``, `{"enabled":true}`, `{"time":"09:00"}`, `{"enabled":true,"time":"09:00","extra":1}`, `{"enabled":true,"time":"9:00"}`, `{"enabled":true,"time":"09:00"}{}`}
		// body 是当前校验的请求体文本。
		for _, body := range bodies {
			// brief、adv 是每个请求体独立构造的成功替身。
			brief, adv := newResaleDailyBriefSuccessStubs()
			// server 是只注入两个替身的最小 Server。
			server := newResaleDailyBriefHandlerServer(brief, adv)
			// request 是带会话的设置写入请求。
			request := newResaleDailyBriefRequest(http.MethodPut, "/api/v1/resale/daily-brief/settings", body, true)
			// recorder 保存 handler 写出的完整响应。
			recorder := httptest.NewRecorder()
			server.putResaleDailyBriefSettings(recorder, request)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("请求体 %q 应 400，实际=%d body=%s", body, recorder.Code, recorder.Body.String())
			}
			if brief.updateCalls != 0 {
				t.Fatalf("请求体 %q 不应触碰端口，实际=%d", body, brief.updateCalls)
			}
		}
	})
	t.Run("limit_boundaries", func(t *testing.T) {
		// invalid 是 4 种应 400 的 limit 值。
		invalid := []string{"abc", "0", "-1", "51"}
		// raw 是当前校验的 limit 原值。
		for _, raw := range invalid {
			// brief、adv 是每个值独立构造的成功替身。
			brief, adv := newResaleDailyBriefSuccessStubs()
			// server 是只注入两个替身的最小 Server。
			server := newResaleDailyBriefHandlerServer(brief, adv)
			// request 是带非法 limit 的运行列表请求。
			request := newResaleDailyBriefRequest(http.MethodGet, "/api/v1/resale/daily-brief/runs?limit="+raw, "", true)
			// recorder 保存 handler 写出的完整响应。
			recorder := httptest.NewRecorder()
			server.listResaleDailyBriefRuns(recorder, request)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("limit=%s 应 400，实际=%d", raw, recorder.Code)
			}
			if brief.runsCalls != 0 {
				t.Fatalf("limit=%s 不应触碰端口，实际=%d", raw, brief.runsCalls)
			}
		}
		// valid 是 3 种合法 limit 及其期望传给端口的值；缺省用空串表示。
		valid := []struct {
			// raw 是查询串里的 limit 原值；空串表示不带该参数。
			raw string
			// want 是期望传给端口的条数。
			want int
		}{{raw: "1", want: 1}, {raw: "50", want: 50}, {raw: "", want: 20}}
		// testCase 是当前校验的合法值。
		for _, testCase := range valid {
			// brief、adv 是每个值独立构造的成功替身。
			brief, adv := newResaleDailyBriefSuccessStubs()
			// server 是只注入两个替身的最小 Server。
			server := newResaleDailyBriefHandlerServer(brief, adv)
			// target 是带 limit 的真实 URL；缺省时不带查询串。
			target := "/api/v1/resale/daily-brief/runs"
			if testCase.raw != "" {
				target += "?limit=" + testCase.raw
			}
			// request 是带会话的运行列表请求。
			request := newResaleDailyBriefRequest(http.MethodGet, target, "", true)
			// recorder 保存 handler 写出的完整响应。
			recorder := httptest.NewRecorder()
			server.listResaleDailyBriefRuns(recorder, request)
			if recorder.Code != http.StatusOK || brief.gotLimit != testCase.want {
				t.Fatalf("limit=%q 应 200 且端口收到 %d，实际 status=%d got=%d", testCase.raw, testCase.want, recorder.Code, brief.gotLimit)
			}
		}
	})
	t.Run("keyword_boundaries", func(t *testing.T) {
		// invalid 是两种应 400 的 keyword：缺省与 61 个中文字符。
		invalid := []string{"", strings.Repeat("保", 61)}
		// keyword 是当前校验的关键词原值。
		for _, keyword := range invalid {
			// brief、adv 是每个值独立构造的成功替身。
			brief, adv := newResaleDailyBriefSuccessStubs()
			// server 是只注入两个替身的最小 Server。
			server := newResaleDailyBriefHandlerServer(brief, adv)
			// request 是带当前关键词的 BOCPD 请求。
			request := newResaleDailyBriefRequest(http.MethodGet, "/api/v1/resale/advanced-models/bocpd?keyword="+keyword, "", true)
			// recorder 保存 handler 写出的完整响应。
			recorder := httptest.NewRecorder()
			server.getResaleAdvancedModelsBocpd(recorder, request)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("keyword 长度 %d 应 400，实际=%d", len([]rune(keyword)), recorder.Code)
			}
			if adv.bocpdCalls != 0 {
				t.Fatalf("非法 keyword 不应触碰端口，实际=%d", adv.bocpdCalls)
			}
		}
		// brief、adv 是 60 字符合法用例独立构造的成功替身。
		brief, adv := newResaleDailyBriefSuccessStubs()
		// server 是只注入两个替身的最小 Server。
		server := newResaleDailyBriefHandlerServer(brief, adv)
		// request 是带 60 个中文字符关键词的 BOCPD 请求。
		request := newResaleDailyBriefRequest(http.MethodGet, "/api/v1/resale/advanced-models/bocpd?keyword="+strings.Repeat("保", 60), "", true)
		// recorder 保存 handler 写出的完整响应。
		recorder := httptest.NewRecorder()
		server.getResaleAdvancedModelsBocpd(recorder, request)
		if recorder.Code != http.StatusOK || adv.bocpdCalls != 1 {
			t.Fatalf("60 字符 keyword 应 200，实际 status=%d calls=%d body=%s", recorder.Code, adv.bocpdCalls, recorder.Body.String())
		}
		_ = brief
	})
	t.Run("min_drop_bps_boundaries", func(t *testing.T) {
		// invalid 是 3 种应 400 的 min_drop_bps 值。
		invalid := []string{"499", "5001", "abc"}
		// raw 是当前校验的 min_drop_bps 原值。
		for _, raw := range invalid {
			// brief、adv 是每个值独立构造的成功替身。
			brief, adv := newResaleDailyBriefSuccessStubs()
			// server 是只注入两个替身的最小 Server。
			server := newResaleDailyBriefHandlerServer(brief, adv)
			// request 是带非法门限的 BOCPD 请求。
			request := newResaleDailyBriefRequest(http.MethodGet, "/api/v1/resale/advanced-models/bocpd?keyword=phone&min_drop_bps="+raw, "", true)
			// recorder 保存 handler 写出的完整响应。
			recorder := httptest.NewRecorder()
			server.getResaleAdvancedModelsBocpd(recorder, request)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("min_drop_bps=%s 应 400，实际=%d", raw, recorder.Code)
			}
			if adv.bocpdCalls != 0 {
				t.Fatalf("min_drop_bps=%s 不应触碰端口，实际=%d", raw, adv.bocpdCalls)
			}
		}
		// valid 是 3 种合法门限及其期望传给端口的值。
		valid := []struct {
			// raw 是查询串里的门限原值；空串表示不带该参数。
			raw string
			// want 是期望传给端口的门限。
			want int
		}{{raw: "", want: 1500}, {raw: "500", want: 500}, {raw: "5000", want: 5000}}
		// testCase 是当前校验的合法值。
		for _, testCase := range valid {
			// brief、adv 是每个值独立构造的成功替身。
			brief, adv := newResaleDailyBriefSuccessStubs()
			// server 是只注入两个替身的最小 Server。
			server := newResaleDailyBriefHandlerServer(brief, adv)
			// target 是带门限的真实 URL；缺省时不带 min_drop_bps 参数。
			target := "/api/v1/resale/advanced-models/bocpd?keyword=phone"
			if testCase.raw != "" {
				target += "&min_drop_bps=" + testCase.raw
			}
			// request 是带会话的 BOCPD 请求。
			request := newResaleDailyBriefRequest(http.MethodGet, target, "", true)
			// recorder 保存 handler 写出的完整响应。
			recorder := httptest.NewRecorder()
			server.getResaleAdvancedModelsBocpd(recorder, request)
			if recorder.Code != http.StatusOK || adv.gotMinDropBps != testCase.want {
				t.Fatalf("min_drop_bps=%q 应 200 且端口收到 %d，实际 status=%d got=%d", testCase.raw, testCase.want, recorder.Code, adv.gotMinDropBps)
			}
		}
	})
	t.Run("preview_send_reject_unknown_fields", func(t *testing.T) {
		// bodies 是 preview 与 send 都必须拒绝的两种夹带字段请求体。
		bodies := []string{`{"user_id":999}`, `{"hack":true}`}
		// body 是当前校验的请求体文本。
		for _, body := range bodies {
			// brief、adv 是每个请求体独立构造的成功替身。
			brief, adv := newResaleDailyBriefSuccessStubs()
			// server 是只注入两个替身的最小 Server。
			server := newResaleDailyBriefHandlerServer(brief, adv)
			// previewRequest 是带未知字段的预览请求。
			previewRequest := newResaleDailyBriefRequest(http.MethodPost, "/api/v1/resale/daily-brief/preview", body, true)
			// previewRecorder 保存预览响应。
			previewRecorder := httptest.NewRecorder()
			server.previewResaleDailyBrief(previewRecorder, previewRequest)
			// sendRequest 是带未知字段的发送请求。
			sendRequest := newResaleDailyBriefRequest(http.MethodPost, "/api/v1/resale/daily-brief/send", body, true)
			// sendRecorder 保存发送响应。
			sendRecorder := httptest.NewRecorder()
			server.sendResaleDailyBrief(sendRecorder, sendRequest)
			if previewRecorder.Code != http.StatusBadRequest || sendRecorder.Code != http.StatusBadRequest {
				t.Fatalf("请求体 %q 应让 preview/send 均 400，实际 preview=%d send=%d", body, previewRecorder.Code, sendRecorder.Code)
			}
			if brief.totalCalls() != 0 {
				t.Fatalf("请求体 %q 不应触碰端口，实际=%d", body, brief.totalCalls())
			}
		}
	})
	t.Run("preview_rejects_wrong_type", func(t *testing.T) {
		// brief、adv 是本子测试独立构造的成功替身。
		brief, adv := newResaleDailyBriefSuccessStubs()
		// server 是只注入两个替身的最小 Server。
		server := newResaleDailyBriefHandlerServer(brief, adv)
		// request 是 use_ai 为字符串的预览请求。
		request := newResaleDailyBriefRequest(http.MethodPost, "/api/v1/resale/daily-brief/preview", `{"use_ai":"yes"}`, true)
		// recorder 保存 handler 写出的完整响应。
		recorder := httptest.NewRecorder()
		server.previewResaleDailyBrief(recorder, request)
		if recorder.Code != http.StatusBadRequest || brief.totalCalls() != 0 {
			t.Fatalf("use_ai 类型错误应 400 且零端口调用，实际 status=%d calls=%d", recorder.Code, brief.totalCalls())
		}
	})
	t.Run("validation_error_maps_400_with_message", func(t *testing.T) {
		// brief、adv 是本子测试独立构造的成功替身。
		brief, adv := newResaleDailyBriefSuccessStubs()
		// server 是只注入两个替身的最小 Server。
		server := newResaleDailyBriefHandlerServer(brief, adv)
		// endpoint 是当前校验的端点用例。
		for _, endpoint := range resaleDailyBriefEndpointCases() {
			endpoint.setError(brief, adv, &resaleapp.ValidationError{Message: "自定义校验失败原因"})
			// request 是带会话的请求。
			request := newResaleDailyBriefRequest(endpoint.method, endpoint.target, endpoint.body, true)
			// recorder 保存 handler 写出的完整响应。
			recorder := httptest.NewRecorder()
			endpoint.handler(server, recorder, request)
			if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "自定义校验失败原因") {
				t.Fatalf("%s 校验错误应 400 且透传文案，实际 status=%d body=%s", endpoint.name, recorder.Code, recorder.Body.String())
			}
		}
	})
	t.Run("run_in_progress_maps_409", func(t *testing.T) {
		// brief、adv 是本子测试独立构造的成功替身。
		brief, adv := newResaleDailyBriefSuccessStubs()
		// server 是只注入两个替身的最小 Server。
		server := newResaleDailyBriefHandlerServer(brief, adv)
		// wrapped 是经 fmt.Errorf 包装的冲突哨兵，用于证明 errors.Is 穿透包装层。
		wrapped := fmt.Errorf("%w", resaleapp.ErrDailyBriefRunInProgress)
		brief.previewErr = wrapped
		brief.sendErr = wrapped
		// previewRequest 是预览请求。
		previewRequest := newResaleDailyBriefRequest(http.MethodPost, "/api/v1/resale/daily-brief/preview", `{}`, true)
		// previewRecorder 保存预览响应。
		previewRecorder := httptest.NewRecorder()
		server.previewResaleDailyBrief(previewRecorder, previewRequest)
		// sendRequest 是发送请求。
		sendRequest := newResaleDailyBriefRequest(http.MethodPost, "/api/v1/resale/daily-brief/send", "", true)
		// sendRecorder 保存发送响应。
		sendRecorder := httptest.NewRecorder()
		server.sendResaleDailyBrief(sendRecorder, sendRequest)
		// recorder 是当前检查的响应记录器。
		for _, recorder := range []*httptest.ResponseRecorder{previewRecorder, sendRecorder} {
			if recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), resaleDailyBriefRunInProgressMessage) {
				t.Fatalf("冲突应 409 且含固定文案，实际 status=%d body=%s", recorder.Code, recorder.Body.String())
			}
		}
	})
	t.Run("internal_error_maps_500_without_leak", func(t *testing.T) {
		// brief、adv 是本子测试独立构造的成功替身。
		brief, adv := newResaleDailyBriefSuccessStubs()
		// server 是只注入两个替身的最小 Server。
		server := newResaleDailyBriefHandlerServer(brief, adv)
		// endpoint 是当前校验的端点用例。
		for _, endpoint := range resaleDailyBriefEndpointCases() {
			endpoint.setError(brief, adv, errors.New(resaleDailyBriefLeakProbeText))
			// request 是带会话的请求。
			request := newResaleDailyBriefRequest(endpoint.method, endpoint.target, endpoint.body, true)
			// recorder 保存 handler 写出的完整响应。
			recorder := httptest.NewRecorder()
			endpoint.handler(server, recorder, request)
			if recorder.Code != http.StatusInternalServerError {
				t.Fatalf("%s 内部错误应 500，实际=%d", endpoint.name, recorder.Code)
			}
			if strings.Contains(recorder.Body.String(), resaleDailyBriefLeakProbeText) {
				t.Fatalf("%s 响应体泄露底层报错: %s", endpoint.name, recorder.Body.String())
			}
		}
	})
	t.Run("session_user_overrides_forged_params", func(t *testing.T) {
		// brief、adv 是本子测试独立构造的成功替身。
		brief, adv := newResaleDailyBriefSuccessStubs()
		// server 是只注入两个替身的最小 Server。
		server := newResaleDailyBriefHandlerServer(brief, adv)
		// endpoint 是当前校验的端点用例。
		for _, endpoint := range resaleDailyBriefEndpointCases() {
			// request 先构造带会话的合法请求，再在 query 里追加伪造的 user_id 与 userId。
			request := newResaleDailyBriefRequest(endpoint.method, endpoint.target, endpoint.body, true)
			// query 是原 URL 查询参数集合；追加两个伪造身份字段供 handler 忽略。
			query := request.URL.Query()
			query.Set("user_id", resaleDailyBriefForgedUserID)
			query.Set("userId", resaleDailyBriefForgedUserID)
			request.URL.RawQuery = query.Encode()
			// recorder 保存 handler 写出的完整响应。
			recorder := httptest.NewRecorder()
			endpoint.handler(server, recorder, request)
			if recorder.Code != http.StatusOK {
				t.Fatalf("%s 伪造 query 不应影响成功响应，实际=%d body=%s", endpoint.name, recorder.Code, recorder.Body.String())
			}
			if endpoint.portKind == "brief" && brief.gotUserID != resaleAssistanceTestUserID {
				t.Fatalf("%s 简报端口应收到会话用户 %d，实际=%d", endpoint.name, resaleAssistanceTestUserID, brief.gotUserID)
			}
			if endpoint.portKind == "adv" && adv.gotUserID != resaleAssistanceTestUserID {
				t.Fatalf("%s 进阶端口应收到会话用户 %d，实际=%d", endpoint.name, resaleAssistanceTestUserID, adv.gotUserID)
			}
		}
	})
}
