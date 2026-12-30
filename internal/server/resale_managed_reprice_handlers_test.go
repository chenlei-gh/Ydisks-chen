package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	resaleapp "xianyu-go/internal/application/resale"
	"xianyu-go/internal/auth"
	"xianyu-go/internal/db"
)

// resaleManagedTestCookieID 是契约与行为用例统一使用的平台账号标识；
// 请求 URL 与注入的路径变量必须写同一个真实值，否则 OpenAPI 路由匹配不会命中任何 operation。
const resaleManagedTestCookieID = "acc1"

// resaleManagedTestPurchaseID 是契约与行为用例统一使用的采购单主键；路径参数与请求体保持同值。
const resaleManagedTestPurchaseID int64 = 12

// resaleManagedIsolationUserID 是跨用户隔离用例的会话用户主键；
// 它与请求里伪造的 user_id=99 不同，用来证明 handler 只信任认证会话。
const resaleManagedIsolationUserID int64 = 7

// resaleManagedLeakProbeText 是端口替身模拟的底层失败原文；它绝不能出现在任何对外响应里。
// 存储原始报错可能带出表名、连接串或凭证片段，错误映射必须改写成固定中文文案。
const resaleManagedLeakProbeText = "secret db token leaked"

// resaleManagedValidUpsertBody 是策略写入端点的合法请求体基准文本；
// 非法金额与非法主键用例在它基础上逐字段替换，保证每次只有一个变量不合法。
const resaleManagedValidUpsertBody = `{"purchase_id":12,"min_price":"120.00","max_single_drop_bps":300,"min_interval_days":3,"enabled":true}`

// stubManagedRepricePort 是托管降价窄端口的测试替身，显式实现全部六个方法，绝不内嵌 nil 接口。
// 每个方法各自带计数字段：处理顺序断言（401 / 400 / 端口缺失必须先于端口调用）完全依赖这些计数，
// 计数一旦非零就说明 handler 在应当提前返回的分支上继续触碰了应用层。
// 本替身零落库、零平台请求，只回传预置的应用层读模型。
type stubManagedRepricePort struct {
	// settings 是读取全局设置方法返回的应用层聚合视图。
	settings resaleapp.ManagedSettings
	// settingsErr 是读取全局设置方法模拟的应用错误；nil 表示调用成功。
	settingsErr error
	// settingsCalls 记录读取全局设置方法被调用的次数。
	settingsCalls int
	// setEnabledResult 是写入全局开关方法返回的最新设置视图。
	setEnabledResult resaleapp.ManagedSettings
	// setEnabledErr 是写入全局开关方法模拟的应用错误；nil 表示调用成功。
	setEnabledErr error
	// setEnabledCalls 记录写入全局开关方法被调用的次数。
	setEnabledCalls int
	// gotEnabled 记录最近一次收到的目标开关状态，用于证明显式 false 不被吞掉。
	gotEnabled bool
	// policies 是策略列表方法返回的应用层视图切片。
	policies []resaleapp.ManagedPolicyView
	// policiesErr 是策略列表方法模拟的应用错误；nil 表示调用成功。
	policiesErr error
	// policiesCalls 记录策略列表方法被调用的次数。
	policiesCalls int
	// upsertResult 是策略写入方法返回的最新策略视图。
	upsertResult resaleapp.ManagedPolicyView
	// upsertErr 是策略写入方法模拟的应用错误；nil 表示调用成功。
	upsertErr error
	// upsertCalls 记录策略写入方法被调用的次数。
	upsertCalls int
	// gotUpsertInput 记录最近一次收到的策略写入入参，用于证明金额换算与字段透传正确。
	gotUpsertInput resaleapp.ManagedPolicyUpsertInput
	// circuit 是熔断复位方法返回的复位后记录。
	circuit resaleapp.ManagedCircuit
	// circuitErr 是熔断复位方法模拟的应用错误；nil 表示调用成功。
	circuitErr error
	// circuitCalls 记录熔断复位方法被调用的次数。
	circuitCalls int
	// gotCookieID 记录最近一次收到的账号标识，用于证明 TrimSpace 后的值被原样传入端口。
	gotCookieID string
	// runResult 是单轮托管方法返回的结果。
	runResult resaleapp.ManagedRunResult
	// runErr 是单轮托管方法模拟的应用错误；nil 表示调用成功。
	runErr error
	// runCalls 记录单轮托管方法被调用的次数。
	runCalls int
	// gotUserID 记录最近一次收到的归属用户主键，用于证明 userID 来自会话而不是请求伪造字段。
	gotUserID int64
}

// GetManagedSettings 记录调用次数与归属用户后返回预置的全局设置视图。
// ctx 由 handler 原样传入；userID 是会话用户。返回值依次是预置视图与预置失败原因。
func (s *stubManagedRepricePort) GetManagedSettings(_ context.Context, userID int64) (resaleapp.ManagedSettings, error) {
	s.settingsCalls++
	s.gotUserID = userID
	return s.settings, s.settingsErr
}

// SetManagedEnabled 记录调用次数、归属用户与目标开关后返回预置的最新设置视图。
// ctx 由 handler 原样传入；userID 是会话用户；enabled 是请求体显式提交的目标开关。
// 返回值依次是预置视图与预置失败原因。
func (s *stubManagedRepricePort) SetManagedEnabled(_ context.Context, userID int64, enabled bool) (resaleapp.ManagedSettings, error) {
	s.setEnabledCalls++
	s.gotUserID = userID
	s.gotEnabled = enabled
	return s.setEnabledResult, s.setEnabledErr
}

// ListManagedPolicies 记录调用次数与归属用户后返回预置的策略视图切片。
// ctx 由 handler 原样传入；userID 是会话用户。返回值依次是预置切片与预置失败原因。
func (s *stubManagedRepricePort) ListManagedPolicies(_ context.Context, userID int64) ([]resaleapp.ManagedPolicyView, error) {
	s.policiesCalls++
	s.gotUserID = userID
	return s.policies, s.policiesErr
}

// UpsertManagedPolicy 记录调用次数、归属用户与完整写入入参后返回预置的策略视图。
// ctx 由 handler 原样传入；userID 是会话用户；input 是传输层换算后的策略入参（金额已为分）。
// 返回值依次是预置视图与预置失败原因。
func (s *stubManagedRepricePort) UpsertManagedPolicy(_ context.Context, userID int64, input resaleapp.ManagedPolicyUpsertInput) (resaleapp.ManagedPolicyView, error) {
	s.upsertCalls++
	s.gotUserID = userID
	s.gotUpsertInput = input
	return s.upsertResult, s.upsertErr
}

// ResetManagedCircuit 记录调用次数、归属用户与账号标识后返回预置的复位后熔断记录。
// ctx 由 handler 原样传入；userID 是会话用户；cookieID 是传输层 TrimSpace 后的账号标识。
// 返回值依次是预置记录与预置失败原因。
func (s *stubManagedRepricePort) ResetManagedCircuit(_ context.Context, userID int64, cookieID string) (resaleapp.ManagedCircuit, error) {
	s.circuitCalls++
	s.gotUserID = userID
	s.gotCookieID = cookieID
	return s.circuit, s.circuitErr
}

// RunManagedOnce 记录调用次数与归属用户后返回预置的单轮托管结果。
// ctx 由 handler 原样传入；userID 是会话用户。返回值依次是预置结果与预置失败原因。
func (s *stubManagedRepricePort) RunManagedOnce(_ context.Context, userID int64) (resaleapp.ManagedRunResult, error) {
	s.runCalls++
	s.gotUserID = userID
	return s.runResult, s.runErr
}

// totalCalls 返回六个方法被调用的总次数，供「提前返回分支端口零调用」断言使用。
// 返回值是全部方法计数之和；任何一个方法被触碰都会让它非零。
func (s *stubManagedRepricePort) totalCalls() int {
	return s.settingsCalls + s.setEnabledCalls + s.policiesCalls + s.upsertCalls + s.circuitCalls + s.runCalls
}

// stubStaleAdvicePort 是滞销参谋窄端口的测试替身，显式实现全部两个方法，绝不内嵌 nil 接口。
// 两个方法各自带计数字段，处理顺序断言依赖这些计数；本替身零改价、零 MTOP、零落库。
type stubStaleAdvicePort struct {
	// staleResult 是阶梯调价建议方法返回的应用层结果。
	staleResult resaleapp.StaleAdviceResult
	// staleErr 是阶梯调价建议方法模拟的应用错误；nil 表示调用成功。
	staleErr error
	// staleCalls 记录阶梯调价建议方法被调用的次数。
	staleCalls int
	// copyResult 是换题建议方法返回的应用层结果。
	copyResult resaleapp.CopyAdviceResult
	// copyErr 是换题建议方法模拟的应用错误；nil 表示调用成功。
	copyErr error
	// copyCalls 记录换题建议方法被调用的次数。
	copyCalls int
	// gotUserID 记录最近一次收到的归属用户主键，用于证明 userID 来自会话。
	gotUserID int64
	// gotPurchaseID 记录最近一次收到的采购单主键，用于证明路径参数被原样传入端口。
	gotPurchaseID int64
}

// StaleAdvice 记录调用次数与两个定位入参后返回预置的阶梯调价建议。
// ctx 由 handler 原样传入；userID 是会话用户；purchaseID 是路径里的采购单主键。
// 返回值依次是预置结果与预置失败原因。
func (s *stubStaleAdvicePort) StaleAdvice(_ context.Context, userID, purchaseID int64) (resaleapp.StaleAdviceResult, error) {
	s.staleCalls++
	s.gotUserID = userID
	s.gotPurchaseID = purchaseID
	return s.staleResult, s.staleErr
}

// CopyAdvice 记录调用次数与两个定位入参后返回预置的换题建议。
// ctx 由 handler 原样传入；userID 是会话用户；purchaseID 是路径里的采购单主键。
// 返回值依次是预置结果与预置失败原因。
func (s *stubStaleAdvicePort) CopyAdvice(_ context.Context, userID, purchaseID int64) (resaleapp.CopyAdviceResult, error) {
	s.copyCalls++
	s.gotUserID = userID
	s.gotPurchaseID = purchaseID
	return s.copyResult, s.copyErr
}

// totalCalls 返回两个方法被调用的总次数，供「提前返回分支端口零调用」断言使用。
// 返回值是全部方法计数之和。
func (s *stubStaleAdvicePort) totalCalls() int {
	return s.staleCalls + s.copyCalls
}

// 编译期断言：托管替身显式实现窄端口全部六个方法，内嵌 nil 接口的写法会在这里编译失败。
var _ ResaleManagedRepricePort = (*stubManagedRepricePort)(nil)

// 编译期断言：滞销参谋替身显式实现窄端口全部两个方法。
var _ ResaleStaleAdvicePort = (*stubStaleAdvicePort)(nil)

// resaleManagedTestCircuitFixture 返回一条已人工复位的账号熔断记录；金额与时间均为固定夹具值。
// 返回值只含账号标识与状态事实，记录主键与归属用户不参与响应序列化。
func resaleManagedTestCircuitFixture() resaleapp.ManagedCircuit {
	return resaleapp.ManagedCircuit{
		CookieID: resaleManagedTestCookieID, CircuitOpen: false, Reason: "人工复位完成",
		TriggerPurchaseID: resaleManagedTestPurchaseID, TrippedAtUnix: 1767000000,
		ResetAtUnix: 1767000100, UpdatedAtUnix: 1767000100,
	}
}

// resaleManagedTestSettingsFixture 返回全局开关开启且含一条熔断记录的设置聚合视图。
// 返回值供读取与写入两个设置端点共用，circuits 为非 nil 切片。
func resaleManagedTestSettingsFixture() resaleapp.ManagedSettings {
	return resaleapp.ManagedSettings{Enabled: true, Circuits: []resaleapp.ManagedCircuit{resaleManagedTestCircuitFixture()}}
}

// resaleManagedTestPolicyViewFixture 返回一条字段齐全的策略联表视图；金额单位为分。
// 参考价 15000、冻结底价 11000、最低托管价 12000，有效底价取两者较大者 12000，
// 供契约校验响应里四个元字符串字段（150.00 / 110.00 / 120.00 / 120.00）。
func resaleManagedTestPolicyViewFixture() resaleapp.ManagedPolicyView {
	return resaleapp.ManagedPolicyView{
		Policy: resaleapp.ManagedPolicy{
			ID: 1, PurchaseID: resaleManagedTestPurchaseID, CookieID: resaleManagedTestCookieID, ItemID: "item-100",
			MinPriceCents: 12000, MaxSingleDropBps: 300, MinIntervalDays: 3, Enabled: true,
			CreatedAtUnix: 1767000000, UpdatedAtUnix: 1767000100,
		},
		Title: "不锈钢保温杯", PurchaseStatus: "listed", ListedCookieID: resaleManagedTestCookieID, ListedItemID: "item-100",
		FloorPriceCents: 11000, ExpectedPriceCents: 15000, ReferencePriceCents: 15000, EffectiveFloorCents: 12000,
		CircuitOpen: false, PolishEnabled: true, LastPolishAt: 0, LastPolishDate: "",
	}
}

// resaleManagedTestRunResultFixture 返回一轮本地跳过的托管检查结果。
// status 必须落在契约 enum（applied/rejected/uncertain/skipped）内；未选中候选时标识与金额为零值。
func resaleManagedTestRunResultFixture() resaleapp.ManagedRunResult {
	return resaleapp.ManagedRunResult{
		StartedAt: 1767000000, FinishedAt: 1767000005, Attempted: false,
		ScannedPolicies: 1, SkippedLocal: 1, Status: "skipped", Reason: "托管全局开关未开启",
	}
}

// resaleManagedTestStaleResultFixture 返回一份鲁棒阶梯模式的完整调价建议；金额单位为分。
// mode 与 text_source 必须落在契约 enum 内；rungs 为非 nil 三档切片，末档触底有效底价。
func resaleManagedTestStaleResultFixture() resaleapp.StaleAdviceResult {
	return resaleapp.StaleAdviceResult{
		PurchaseID: resaleManagedTestPurchaseID, ReferencePriceCents: 15000, FloorPriceCents: 11000,
		EffectiveFloorCents: 11000, AnchorPriceCents: 14800, SampleCount: 12, BuyerMaxOfferCents: 14500,
		PressureDays: 10, Mode: resaleapp.StaleModeRobust, CanReprice: true,
		Rungs: []resaleapp.LadderRung{
			{Level: 1, AfterDays: 3, TargetPriceCents: 14500, DiscountBps: 300, FloorHit: false},
			{Level: 2, AfterDays: 7, TargetPriceCents: 13500, DiscountBps: 1000, FloorHit: false},
			{Level: 3, AfterDays: 14, TargetPriceCents: 11000, DiscountBps: 2666, FloorHit: true},
		},
		PolishEnabled: true, LastPolishAt: 0, LastPolishDate: "",
		Summary: "参考价 150.00 元，建议按三档阶梯小幅调价。", TextSource: resaleapp.AdviceTextSourceRule, AINote: "",
	}
}

// resaleManagedTestCopyResultFixture 返回一份规则来源的换题建议；瑕疵原文逐字保留在描述里。
// writeback_available 恒 false，与本批「零写回」的产品事实一致。
func resaleManagedTestCopyResultFixture() resaleapp.CopyAdviceResult {
	return resaleapp.CopyAdviceResult{
		PurchaseID: resaleManagedTestPurchaseID, Title: "九成新不锈钢保温杯 便携大容量",
		Description:   "不锈钢保温杯，日常通勤适用。\n【瑕疵说明】杯底有一处轻微划痕，不影响使用。",
		OriginalTitle: "保温杯 闲置出", OriginalFlaw: "杯底有一处轻微划痕，不影响使用。",
		FlawPreserved: true, TextSource: resaleapp.AdviceTextSourceRule, AINote: "",
		WritebackAvailable: false, BuyerTopicCount: 3,
	}
}

// newResaleManagedHandlerServer 构造只装配两个窄端口的最小 Server。
// managed 与 stale 任一为 nil 时模拟对应能力未接入；返回值不启动监听，仅供 handler 直接调用，
// 其余端口一律留空，八个 handler 不应触碰它们。
func newResaleManagedHandlerServer(managed ResaleManagedRepricePort, stale ResaleStaleAdvicePort) *Server {
	return &Server{applications: &ApplicationPorts{resaleManagedReprice: managed, resaleStaleAdvice: stale}}
}

// newResaleManagedSuccessStubs 构造预置全部成功返回值的两个端口替身。
// 返回值依次是托管替身与滞销参谋替身；每个子测试独立构造，避免调用计数与入参记录串扰。
func newResaleManagedSuccessStubs() (*stubManagedRepricePort, *stubStaleAdvicePort) {
	// managed 预置六个托管方法的成功返回值；策略列表默认含一条视图。
	managed := &stubManagedRepricePort{
		settings:         resaleManagedTestSettingsFixture(),
		setEnabledResult: resaleManagedTestSettingsFixture(),
		policies:         []resaleapp.ManagedPolicyView{resaleManagedTestPolicyViewFixture()},
		upsertResult:     resaleManagedTestPolicyViewFixture(),
		circuit:          resaleManagedTestCircuitFixture(),
		runResult:        resaleManagedTestRunResultFixture(),
	}
	// stale 预置两个参谋方法的成功返回值。
	stale := &stubStaleAdvicePort{staleResult: resaleManagedTestStaleResultFixture(), copyResult: resaleManagedTestCopyResultFixture()}
	return managed, stale
}

// resaleManagedEndpointCase 描述一个托管降价 / 滞销参谋端点的真实请求形态与错误注入点。
// 契约、401、400、错误映射、端口缺失与隔离用例共用这张表，保证八个端点被同一套口径覆盖。
type resaleManagedEndpointCase struct {
	// name 是子测试名，也是行为用例按名查找端点的键。
	name string
	// method 是 HTTP 方法。
	method string
	// target 是真实 URL；路径参数必须写真实值而不是模板字面量，否则 OpenAPI 路由匹配不到 operation。
	target string
	// params 是直接调用 handler 时注入的 chi 路径变量；nil 表示无路径参数。
	params map[string]string
	// body 是成功场景的合法请求体文本。
	body string
	// portKind 标记端点消费的端口类别：managed 表示托管降价端口，stale 表示滞销参谋端口。
	portKind string
	// handler 是端点 handler 的方法表达式，避免闭包捕获具体 server 实例。
	handler func(*Server, http.ResponseWriter, *http.Request)
	// setError 把应用错误注入该端点实际调用的端口方法，供错误映射与泄露探针用例复用。
	setError func(*stubManagedRepricePort, *stubStaleAdvicePort, error)
}

// resaleManagedRepriceEndpointCases 返回八个端点的完整用例表。
// 返回值顺序与路由登记顺序一致；每个端点的 setError 只触碰它真正消费的那个替身字段。
func resaleManagedRepriceEndpointCases() []resaleManagedEndpointCase {
	return []resaleManagedEndpointCase{
		{
			name: "get_settings", method: http.MethodGet, target: "/api/v1/resale/managed-reprice/settings",
			body: "", portKind: "managed", handler: (*Server).getResaleManagedRepriceSettings,
			// setError 把失败原因注入设置读取方法；managed 是托管替身，stale 替身不被本端点触碰，err 是待注入错误。
			setError: func(managed *stubManagedRepricePort, _ *stubStaleAdvicePort, err error) { managed.settingsErr = err },
		},
		{
			name: "put_settings", method: http.MethodPut, target: "/api/v1/resale/managed-reprice/settings",
			body: `{"enabled":true}`, portKind: "managed", handler: (*Server).putResaleManagedRepriceSettings,
			// setError 把失败原因注入开关写入方法；managed 是托管替身，stale 替身不被本端点触碰，err 是待注入错误。
			setError: func(managed *stubManagedRepricePort, _ *stubStaleAdvicePort, err error) { managed.setEnabledErr = err },
		},
		{
			name: "list_policies", method: http.MethodGet, target: "/api/v1/resale/managed-reprice/policies",
			body: "", portKind: "managed", handler: (*Server).listResaleManagedPolicies,
			// setError 把失败原因注入策略列表方法；managed 是托管替身，stale 替身不被本端点触碰，err 是待注入错误。
			setError: func(managed *stubManagedRepricePort, _ *stubStaleAdvicePort, err error) { managed.policiesErr = err },
		},
		{
			name: "upsert_policy", method: http.MethodPut, target: "/api/v1/resale/managed-reprice/policies",
			body: resaleManagedValidUpsertBody, portKind: "managed", handler: (*Server).upsertResaleManagedPolicy,
			// setError 把失败原因注入策略写入方法；managed 是托管替身，stale 替身不被本端点触碰，err 是待注入错误。
			setError: func(managed *stubManagedRepricePort, _ *stubStaleAdvicePort, err error) { managed.upsertErr = err },
		},
		{
			name: "reset_circuit", method: http.MethodPost, target: "/api/v1/resale/managed-reprice/circuits/acc1/reset",
			params: map[string]string{"cookie_id": resaleManagedTestCookieID}, body: `{"confirm":true}`,
			portKind: "managed", handler: (*Server).resetResaleManagedCircuit,
			// setError 把失败原因注入熔断复位方法；managed 是托管替身，stale 替身不被本端点触碰，err 是待注入错误。
			setError: func(managed *stubManagedRepricePort, _ *stubStaleAdvicePort, err error) { managed.circuitErr = err },
		},
		{
			name: "run", method: http.MethodPost, target: "/api/v1/resale/managed-reprice/run",
			body: `{}`, portKind: "managed", handler: (*Server).runResaleManagedReprice,
			// setError 把失败原因注入单轮托管方法；managed 是托管替身，stale 替身不被本端点触碰，err 是待注入错误。
			setError: func(managed *stubManagedRepricePort, _ *stubStaleAdvicePort, err error) { managed.runErr = err },
		},
		{
			name: "stale_advice", method: http.MethodPost, target: "/api/v1/resale/purchases/12/stale-advice",
			params: map[string]string{"purchase_id": "12"}, body: `{}`,
			portKind: "stale", handler: (*Server).adviseResaleStaleLadder,
			// setError 把失败原因注入阶梯建议方法；stale 是参谋替身，managed 替身不被本端点触碰，err 是待注入错误。
			setError: func(_ *stubManagedRepricePort, stale *stubStaleAdvicePort, err error) { stale.staleErr = err },
		},
		{
			name: "copy_advice", method: http.MethodPost, target: "/api/v1/resale/purchases/12/copy-advice",
			params: map[string]string{"purchase_id": "12"}, body: `{}`,
			portKind: "stale", handler: (*Server).adviseResaleCopy,
			// setError 把失败原因注入换题建议方法；stale 是参谋替身，managed 替身不被本端点触碰，err 是待注入错误。
			setError: func(_ *stubManagedRepricePort, stale *stubStaleAdvicePort, err error) { stale.copyErr = err },
		},
	}
}

// resaleManagedEndpointByName 按名称从端点表查找用例，找不到时直接让当前测试失败。
// t 是当前测试；name 是端点键；返回值是对应的端点用例。
func resaleManagedEndpointByName(t *testing.T, name string) resaleManagedEndpointCase {
	t.Helper()
	// endpoint 是当前遍历到的端点用例。
	for _, endpoint := range resaleManagedRepriceEndpointCases() {
		if endpoint.name == name {
			return endpoint
		}
	}
	t.Fatalf("未找到端点用例: %s", name)
	return resaleManagedEndpointCase{}
}

// newResaleManagedIsolationRequest 构造跨用户隔离用例请求：会话用户为 7，
// 同时在查询参数与请求头伪造 user_id=99，证明 handler 只信任认证会话、忽略任何请求侧身份字段。
// method 与 target 决定请求方法与真实 URL；body 是请求体文本；params 非空时注入路径变量。
func newResaleManagedIsolationRequest(method, target, body string, params map[string]string) *http.Request {
	// request 先复用既有构造模式注入路径变量与默认会话，随后覆盖会话用户。
	request := newResaleAssistanceRequest(method, target, body, params, true)
	request = request.WithContext(auth.WithSession(request.Context(), &db.Session{UserID: resaleManagedIsolationUserID, Username: "admin", IsAdmin: true}))
	// query 是原 URL 查询参数集合；追加伪造的 user_id 供 handler 忽略。
	query := request.URL.Query()
	query.Set("user_id", "99")
	request.URL.RawQuery = query.Encode()
	request.Header.Set("X-User-Id", "99")
	return request
}

// TestResaleManagedRepriceHandlersContract 对八个端点的 200 响应逐一执行 OpenAPI 契约校验，
// 并断言成功路径恰好调用对应端口一次、归属用户取自会话；空列表场景额外证明 [] 而不是 null。
func TestResaleManagedRepriceHandlersContract(t *testing.T) {
	// endpoint 是当前校验的端点用例。
	for _, endpoint := range resaleManagedRepriceEndpointCases() {
		t.Run(endpoint.name, func(t *testing.T) {
			// managed、stale 是每个端点独立构造的成功替身，避免调用计数串扰。
			managed, stale := newResaleManagedSuccessStubs()
			// server 是只装配两个窄端口的最小 Server。
			server := newResaleManagedHandlerServer(managed, stale)
			// request 携带真实 URL、合法请求体与登录会话。
			request := newResaleAssistanceRequest(endpoint.method, endpoint.target, endpoint.body, endpoint.params, true)
			// recorder 捕获 handler 的真实响应。
			recorder := httptest.NewRecorder()
			endpoint.handler(server, recorder, request)
			assertOpenAPISuccessResponse(t, request, recorder)
			if endpoint.portKind == "managed" {
				if managed.totalCalls() != 1 || stale.totalCalls() != 0 {
					t.Fatalf("托管端点应恰好调用托管端口一次: managed=%d stale=%d", managed.totalCalls(), stale.totalCalls())
				}
				if managed.gotUserID != resaleAssistanceTestUserID {
					t.Fatalf("端口收到的 userID 应为会话用户 %d，实际=%d", resaleAssistanceTestUserID, managed.gotUserID)
				}
			} else {
				if stale.totalCalls() != 1 || managed.totalCalls() != 0 {
					t.Fatalf("参谋端点应恰好调用参谋端口一次: stale=%d managed=%d", stale.totalCalls(), managed.totalCalls())
				}
				if stale.gotUserID != resaleAssistanceTestUserID {
					t.Fatalf("端口收到的 userID 应为会话用户 %d，实际=%d", resaleAssistanceTestUserID, stale.gotUserID)
				}
			}
		})
	}
	t.Run("policies_empty_non_null_array", func(t *testing.T) {
		// managed、stale 是成功替身；策略列表刻意置为空切片。
		managed, stale := newResaleManagedSuccessStubs()
		managed.policies = []resaleapp.ManagedPolicyView{}
		// server 是只装配两个窄端口的最小 Server。
		server := newResaleManagedHandlerServer(managed, stale)
		// request 是登录态的策略列表请求。
		request := newResaleAssistanceRequest(http.MethodGet, "/api/v1/resale/managed-reprice/policies", "", nil, true)
		// recorder 捕获列表响应。
		recorder := httptest.NewRecorder()
		server.listResaleManagedPolicies(recorder, request)
		assertOpenAPISuccessResponse(t, request, recorder)
		if strings.TrimSpace(recorder.Body.String()) != "[]" {
			t.Fatalf("空策略列表必须序列化为 [] 而不是 null: %s", recorder.Body.String())
		}
	})
	t.Run("settings_empty_circuits_non_null", func(t *testing.T) {
		// managed、stale 是成功替身；熔断列表刻意置为空切片。
		managed, stale := newResaleManagedSuccessStubs()
		managed.settings = resaleapp.ManagedSettings{Enabled: false, Circuits: []resaleapp.ManagedCircuit{}}
		// server 是只装配两个窄端口的最小 Server。
		server := newResaleManagedHandlerServer(managed, stale)
		// request 是登录态的设置读取请求。
		request := newResaleAssistanceRequest(http.MethodGet, "/api/v1/resale/managed-reprice/settings", "", nil, true)
		// recorder 捕获设置响应。
		recorder := httptest.NewRecorder()
		server.getResaleManagedRepriceSettings(recorder, request)
		assertOpenAPISuccessResponse(t, request, recorder)
		assertResaleAssistanceRawField(t, recorder.Body.Bytes(), "circuits", "[]")
	})
	t.Run("stale_empty_rungs_non_null", func(t *testing.T) {
		// managed、stale 是成功替身；阶梯刻意置为空切片模拟无降价空间。
		managed, stale := newResaleManagedSuccessStubs()
		stale.staleResult.Rungs = []resaleapp.LadderRung{}
		stale.staleResult.CanReprice = false
		// server 是只装配两个窄端口的最小 Server。
		server := newResaleManagedHandlerServer(managed, stale)
		// request 是登录态的调价参谋请求，路径参数写真实采购单主键。
		request := newResaleAssistanceRequest(http.MethodPost, "/api/v1/resale/purchases/12/stale-advice", `{}`, map[string]string{"purchase_id": "12"}, true)
		// recorder 捕获参谋响应。
		recorder := httptest.NewRecorder()
		server.adviseResaleStaleLadder(recorder, request)
		assertOpenAPISuccessResponse(t, request, recorder)
		assertResaleAssistanceRawField(t, recorder.Body.Bytes(), "rungs", "[]")
	})
}

// TestResaleManagedRepriceHandlersUnauthorized 证明八个端点在缺失会话时一律 401，
// 且两个端口替身的调用计数都为 0：认证分支必须先于任何端口调用。
func TestResaleManagedRepriceHandlersUnauthorized(t *testing.T) {
	// endpoint 是当前校验的端点用例。
	for _, endpoint := range resaleManagedRepriceEndpointCases() {
		t.Run(endpoint.name, func(t *testing.T) {
			// managed、stale 是全新替身，任何非零计数都说明认证分支失守。
			managed, stale := newResaleManagedSuccessStubs()
			// server 是只装配两个窄端口的最小 Server。
			server := newResaleManagedHandlerServer(managed, stale)
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			endpoint.handler(server, recorder, newResaleAssistanceRequest(endpoint.method, endpoint.target, endpoint.body, endpoint.params, false))
			// message 是从统一错误信封解出的对外文案，缺失会话时必须是固定的未授权提示。
			if message := assertResaleAssistanceErrorEnvelope(t, recorder, http.StatusUnauthorized); message != resaleAssistanceUnauthorizedMessage {
				t.Fatalf("401 文案不符: %s", message)
			}
			if managed.totalCalls() != 0 || stale.totalCalls() != 0 {
				t.Fatalf("未登录时端口必须零调用: managed=%d stale=%d", managed.totalCalls(), stale.totalCalls())
			}
		})
	}
}

// resaleManagedBadRequestCase 描述一个必须在本地被 400 拒绝、且端口零调用的请求。
type resaleManagedBadRequestCase struct {
	// name 是子测试名。
	name string
	// endpointName 是端点表里的查找键。
	endpointName string
	// body 是非法请求体文本。
	body string
	// params 非 nil 时覆盖路径变量，用于非法 cookie_id / purchase_id 用例。
	params map[string]string
	// target 非空时覆盖请求 URL，与覆盖后的路径变量保持自洽。
	target string
	// wantMessage 是期望的固定中文文案。
	wantMessage string
}

// TestResaleManagedRepriceHandlersBadRequest 覆盖 I.4 的全部本地 400 分支：
// 非法 JSON、未知字段、多段 JSON、超限体积、缺失 enabled / confirm、非法金额、
// 非法路径 purchase_id 与 cookie_id；每个分支都断言端口零调用。
func TestResaleManagedRepriceHandlersBadRequest(t *testing.T) {
	// oversizedBody 是超过 maxJSONRequestBytes 的请求体；体积闸门必须先于字段解析触发。
	oversizedBody := `{"enabled":true,"pad":"` + strings.Repeat("a", maxJSONRequestBytes) + `"}`
	// cases 是手工枚举的非法请求用例。
	cases := []resaleManagedBadRequestCase{
		{name: "settings_invalid_json", endpointName: "put_settings", body: `{invalid`, wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "settings_unknown_field", endpointName: "put_settings", body: `{"unknown_field":1}`, wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "settings_multi_json", endpointName: "put_settings", body: `{"enabled":true} {"enabled":false}`, wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "settings_oversized", endpointName: "put_settings", body: oversizedBody, wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "settings_empty_body", endpointName: "put_settings", body: "", wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "settings_missing_enabled", endpointName: "put_settings", body: `{}`, wantMessage: resaleManagedMissingEnabledMessage},
		{name: "settings_null_enabled", endpointName: "put_settings", body: `{"enabled":null}`, wantMessage: resaleManagedMissingEnabledMessage},
		{name: "upsert_invalid_json", endpointName: "upsert_policy", body: `{invalid`, wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "upsert_unknown_user_id", endpointName: "upsert_policy", body: `{"purchase_id":12,"min_price":"120.00","max_single_drop_bps":300,"min_interval_days":3,"enabled":true,"user_id":99}`, wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "upsert_multi_json", endpointName: "upsert_policy", body: resaleManagedValidUpsertBody + ` {}`, wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "upsert_oversized", endpointName: "upsert_policy", body: oversizedBody, wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "upsert_empty_body", endpointName: "upsert_policy", body: "", wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "upsert_missing_enabled", endpointName: "upsert_policy", body: `{"purchase_id":12,"min_price":"120.00","max_single_drop_bps":300,"min_interval_days":3}`, wantMessage: resaleManagedMissingEnabledMessage},
		{name: "upsert_zero_purchase_id", endpointName: "upsert_policy", body: `{"purchase_id":0,"min_price":"120.00","max_single_drop_bps":300,"min_interval_days":3,"enabled":true}`, wantMessage: resaleManagedInvalidPurchaseIDMessage},
		{name: "upsert_negative_purchase_id", endpointName: "upsert_policy", body: `{"purchase_id":-1,"min_price":"120.00","max_single_drop_bps":300,"min_interval_days":3,"enabled":true}`, wantMessage: resaleManagedInvalidPurchaseIDMessage},
		{name: "reset_empty_body", endpointName: "reset_circuit", body: "", wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "reset_missing_confirm", endpointName: "reset_circuit", body: `{}`, wantMessage: resaleManagedMissingConfirmMessage},
		{name: "reset_confirm_false", endpointName: "reset_circuit", body: `{"confirm":false}`, wantMessage: resaleManagedMissingConfirmMessage},
		{name: "reset_confirm_null", endpointName: "reset_circuit", body: `{"confirm":null}`, wantMessage: resaleManagedMissingConfirmMessage},
		{name: "reset_invalid_json", endpointName: "reset_circuit", body: `{invalid`, wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "reset_empty_cookie", endpointName: "reset_circuit", body: `{"confirm":true}`, params: map[string]string{"cookie_id": ""}, target: "/api/v1/resale/managed-reprice/circuits//reset", wantMessage: resaleManagedInvalidCookieIDMessage},
		{name: "reset_blank_cookie", endpointName: "reset_circuit", body: `{"confirm":true}`, params: map[string]string{"cookie_id": "   "}, target: "/api/v1/resale/managed-reprice/circuits/" + url.PathEscape("   ") + "/reset", wantMessage: resaleManagedInvalidCookieIDMessage},
		{name: "reset_cookie_129_ascii", endpointName: "reset_circuit", body: `{"confirm":true}`, params: map[string]string{"cookie_id": strings.Repeat("a", 129)}, target: "/api/v1/resale/managed-reprice/circuits/" + strings.Repeat("a", 129) + "/reset", wantMessage: resaleManagedInvalidCookieIDMessage},
		{name: "reset_cookie_129_runes", endpointName: "reset_circuit", body: `{"confirm":true}`, params: map[string]string{"cookie_id": strings.Repeat("账", 129)}, target: "/api/v1/resale/managed-reprice/circuits/" + url.PathEscape(strings.Repeat("账", 129)) + "/reset", wantMessage: resaleManagedInvalidCookieIDMessage},
		{name: "run_unknown_user_id", endpointName: "run", body: `{"user_id":99}`, wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "run_multi_json", endpointName: "run", body: `{} {}`, wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "run_invalid_json", endpointName: "run", body: `{invalid`, wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "run_oversized", endpointName: "run", body: oversizedBody, wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "stale_unknown_field", endpointName: "stale_advice", body: `{"unknown_field":1}`, wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "stale_multi_json", endpointName: "stale_advice", body: `{} {}`, wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "stale_oversized", endpointName: "stale_advice", body: oversizedBody, wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "copy_unknown_field", endpointName: "copy_advice", body: `{"unknown_field":1}`, wantMessage: resaleAssistanceMalformedBodyMessage},
		{name: "copy_invalid_json", endpointName: "copy_advice", body: `{invalid`, wantMessage: resaleAssistanceMalformedBodyMessage},
	}
	// invalidPrice 是当前遍历的非法最低托管价文本；每一个都必须单独触发 400。
	for _, invalidPrice := range []string{"", "0", "0.00", "-1", "12.345", "abc", "1e2", "999999999", "1000000.01"} {
		cases = append(cases, resaleManagedBadRequestCase{
			name: "upsert_invalid_min_price_" + invalidPrice, endpointName: "upsert_policy",
			body:        fmt.Sprintf(`{"purchase_id":12,"min_price":%q,"max_single_drop_bps":300,"min_interval_days":3,"enabled":true}`, invalidPrice),
			wantMessage: resaleManagedInvalidMinPriceMessage,
		})
	}
	// invalidPurchaseID 是当前遍历的非法路径采购单主键文本；两个参谋端点都必须拦截。
	for _, invalidPurchaseID := range []string{"abc", "0", "-1", "99999999999999999999"} {
		// endpointName 是当前遍历的参谋端点键；两个端点共用同一组非法主键。
		for _, endpointName := range []string{"stale_advice", "copy_advice"} {
			// suffix 是该参谋端点对应的 URL 后缀，与端点键一一对应。
			suffix := "stale-advice"
			if endpointName == "copy_advice" {
				suffix = "copy-advice"
			}
			cases = append(cases, resaleManagedBadRequestCase{
				name: endpointName + "_invalid_purchase_id_" + invalidPurchaseID, endpointName: endpointName,
				body: `{}`, params: map[string]string{"purchase_id": invalidPurchaseID},
				target: "/api/v1/resale/purchases/" + invalidPurchaseID + "/" + suffix, wantMessage: resaleManagedInvalidPurchaseIDMessage,
			})
		}
	}
	// badCase 是当前校验的非法请求用例。
	for _, badCase := range cases {
		t.Run(badCase.name, func(t *testing.T) {
			// endpoint 是按名查找到的端点用例。
			endpoint := resaleManagedEndpointByName(t, badCase.endpointName)
			// managed、stale 是全新替身，任何非零计数都说明本地校验失守。
			managed, stale := newResaleManagedSuccessStubs()
			// server 是只装配两个窄端口的最小 Server。
			server := newResaleManagedHandlerServer(managed, stale)
			// params 默认取端点表的路径变量，用例显式覆盖时改用覆盖值。
			params := endpoint.params
			if badCase.params != nil {
				params = badCase.params
			}
			// target 默认取端点表的真实 URL，用例显式覆盖时改用覆盖值。
			target := endpoint.target
			if badCase.target != "" {
				target = badCase.target
			}
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			endpoint.handler(server, recorder, newResaleAssistanceRequest(endpoint.method, target, badCase.body, params, true))
			// message 是从统一错误信封解出的对外文案，必须等于该分支声明的固定提示。
			if message := assertResaleAssistanceErrorEnvelope(t, recorder, http.StatusBadRequest); message != badCase.wantMessage {
				t.Fatalf("400 文案不符: 期望=%s 实际=%s", badCase.wantMessage, message)
			}
			if managed.totalCalls() != 0 || stale.totalCalls() != 0 {
				t.Fatalf("本地校验失败时端口必须零调用: managed=%d stale=%d", managed.totalCalls(), stale.totalCalls())
			}
		})
	}
}

// TestResaleManagedRepriceHandlersErrorMapping 覆盖应用层错误的状态码与文案映射：
// ValidationError 400 且透传校验文案，并发重入与业务状态不允许 409，四类不存在 404。
func TestResaleManagedRepriceHandlersErrorMapping(t *testing.T) {
	// cases 是错误映射用例表；err 经端点的 setError 注入它真正消费的端口方法。
	cases := []struct {
		// name 是子测试名。
		name string
		// endpointName 是端点表里的查找键。
		endpointName string
		// err 是注入的应用层错误。
		err error
		// wantStatus 是期望的 HTTP 状态码。
		wantStatus int
		// wantMessage 是期望的固定中文文案。
		wantMessage string
	}{
		{name: "upsert_validation_error", endpointName: "upsert_policy", err: &resaleapp.ValidationError{Message: "单次降幅必须在 1 到 500 基点之间"}, wantStatus: http.StatusBadRequest, wantMessage: "单次降幅必须在 1 到 500 基点之间"},
		{name: "stale_validation_error", endpointName: "stale_advice", err: &resaleapp.ValidationError{Message: "最小改价间隔必须在 1 到 30 天之间"}, wantStatus: http.StatusBadRequest, wantMessage: "最小改价间隔必须在 1 到 30 天之间"},
		{name: "run_in_progress", endpointName: "run", err: resaleapp.ErrManagedRunInProgress, wantStatus: http.StatusConflict, wantMessage: resaleManagedRunInProgressMessage},
		{name: "run_in_progress_wrapped", endpointName: "run", err: fmt.Errorf("外层包装: %w", resaleapp.ErrManagedRunInProgress), wantStatus: http.StatusConflict, wantMessage: resaleManagedRunInProgressMessage},
		{name: "stale_purchase_not_found", endpointName: "stale_advice", err: resaleapp.ErrPurchaseNotFound, wantStatus: http.StatusNotFound, wantMessage: resaleManagedPurchaseNotFoundMessage},
		{name: "copy_purchase_not_found", endpointName: "copy_advice", err: resaleapp.ErrPurchaseNotFound, wantStatus: http.StatusNotFound, wantMessage: resaleManagedPurchaseNotFoundMessage},
		{name: "reset_cookie_not_found", endpointName: "reset_circuit", err: resaleapp.ErrManagedCookieNotFound, wantStatus: http.StatusNotFound, wantMessage: resaleManagedCookieNotFoundMessage},
		{name: "reset_circuit_not_found", endpointName: "reset_circuit", err: resaleapp.ErrManagedCircuitNotFound, wantStatus: http.StatusNotFound, wantMessage: resaleManagedCircuitNotFoundMessage},
		{name: "upsert_policy_not_found", endpointName: "upsert_policy", err: resaleapp.ErrManagedPolicyNotFound, wantStatus: http.StatusNotFound, wantMessage: resaleManagedPolicyNotFoundMessage},
		{name: "stale_not_listed", endpointName: "stale_advice", err: resaleapp.ErrListedPurchaseNotListed, wantStatus: http.StatusConflict, wantMessage: resaleManagedNotListedMessage},
		{name: "copy_item_id_missing", endpointName: "copy_advice", err: resaleapp.ErrListedItemIDMissing, wantStatus: http.StatusConflict, wantMessage: resaleManagedItemIDMissingMessage},
		{name: "run_invalid_floor", endpointName: "run", err: resaleapp.ErrListedRepriceInvalidFloor, wantStatus: http.StatusConflict, wantMessage: resaleManagedInvalidFloorMessage},
		{name: "stale_no_floor", endpointName: "stale_advice", err: resaleapp.ErrNoFloor, wantStatus: http.StatusConflict, wantMessage: resaleManagedNoFloorMessage},
	}
	// mappingCase 是当前校验的错误映射用例。
	for _, mappingCase := range cases {
		t.Run(mappingCase.name, func(t *testing.T) {
			// endpoint 是按名查找到的端点用例。
			endpoint := resaleManagedEndpointByName(t, mappingCase.endpointName)
			// managed、stale 是成功替身，随后只注入当前用例的应用错误。
			managed, stale := newResaleManagedSuccessStubs()
			endpoint.setError(managed, stale, mappingCase.err)
			// server 是只装配两个窄端口的最小 Server。
			server := newResaleManagedHandlerServer(managed, stale)
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			endpoint.handler(server, recorder, newResaleAssistanceRequest(endpoint.method, endpoint.target, endpoint.body, endpoint.params, true))
			// message 是从统一错误信封解出的对外文案。
			if message := assertResaleAssistanceErrorEnvelope(t, recorder, mappingCase.wantStatus); message != mappingCase.wantMessage {
				t.Fatalf("错误文案不符: 期望=%s 实际=%s", mappingCase.wantMessage, message)
			}
			if managed.totalCalls()+stale.totalCalls() != 1 {
				t.Fatalf("错误映射用例应恰好调用端口一次: managed=%d stale=%d", managed.totalCalls(), stale.totalCalls())
			}
		})
	}
}

// TestResaleManagedRepriceHandlersGenericErrorNoLeak 证明八个端点在端口返回未识别错误时
// 一律 500 固定文案，且响应体绝不包含底层报错原文（泄露探针）。
func TestResaleManagedRepriceHandlersGenericErrorNoLeak(t *testing.T) {
	// endpoint 是当前校验的端点用例。
	for _, endpoint := range resaleManagedRepriceEndpointCases() {
		t.Run(endpoint.name, func(t *testing.T) {
			// managed、stale 是成功替身，随后注入携带敏感原文的未识别错误。
			managed, stale := newResaleManagedSuccessStubs()
			endpoint.setError(managed, stale, errors.New(resaleManagedLeakProbeText))
			// server 是只装配两个窄端口的最小 Server。
			server := newResaleManagedHandlerServer(managed, stale)
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			endpoint.handler(server, recorder, newResaleAssistanceRequest(endpoint.method, endpoint.target, endpoint.body, endpoint.params, true))
			// message 是从统一错误信封解出的对外文案，必须是固定兜底提示。
			if message := assertResaleAssistanceErrorEnvelope(t, recorder, http.StatusInternalServerError); message != resaleManagedGenericErrorMessage {
				t.Fatalf("500 文案不符: %s", message)
			}
			if strings.Contains(recorder.Body.String(), resaleManagedLeakProbeText) {
				t.Fatalf("响应体泄露了底层报错原文: %s", recorder.Body.String())
			}
			if managed.totalCalls()+stale.totalCalls() != 1 {
				t.Fatalf("泄露探针用例应恰好调用端口一次: managed=%d stale=%d", managed.totalCalls(), stale.totalCalls())
			}
		})
	}
}

// TestResaleManagedRepriceHandlersPortMissing 证明八个端点在对应端口未装配时
// 一律 500「滞销参谋或托管服务未装配」，不 panic；请求体与路径参数均合法，确保走到端口判空分支。
func TestResaleManagedRepriceHandlersPortMissing(t *testing.T) {
	// endpoint 是当前校验的端点用例。
	for _, endpoint := range resaleManagedRepriceEndpointCases() {
		t.Run(endpoint.name, func(t *testing.T) {
			// server 的两个端口都置 nil，模拟能力未接入。
			server := newResaleManagedHandlerServer(nil, nil)
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			endpoint.handler(server, recorder, newResaleAssistanceRequest(endpoint.method, endpoint.target, endpoint.body, endpoint.params, true))
			// message 是从统一错误信封解出的对外文案，必须等于端口缺失固定提示。
			if message := assertResaleAssistanceErrorEnvelope(t, recorder, http.StatusInternalServerError); message != resaleManagedPortMissingMessage {
				t.Fatalf("端口缺失文案不符: %s", message)
			}
		})
	}
}

// TestResaleManagedRepriceHandlersUserIsolation 证明八个端点传给端口的归属用户恒为会话用户 7，
// 查询参数与请求头伪造的 user_id=99 被完全忽略；请求体夹带 user_id 的拒绝分支由 400 用例覆盖。
func TestResaleManagedRepriceHandlersUserIsolation(t *testing.T) {
	// endpoint 是当前校验的端点用例。
	for _, endpoint := range resaleManagedRepriceEndpointCases() {
		t.Run(endpoint.name, func(t *testing.T) {
			// managed、stale 是全新成功替身，记录端口实际收到的归属用户。
			managed, stale := newResaleManagedSuccessStubs()
			// server 是只装配两个窄端口的最小 Server。
			server := newResaleManagedHandlerServer(managed, stale)
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			endpoint.handler(server, recorder, newResaleManagedIsolationRequest(endpoint.method, endpoint.target, endpoint.body, endpoint.params))
			if recorder.Code != http.StatusOK {
				t.Fatalf("隔离用例应成功: status=%d body=%s", recorder.Code, recorder.Body.String())
			}
			if endpoint.portKind == "managed" {
				if managed.gotUserID != resaleManagedIsolationUserID || managed.totalCalls() != 1 || stale.totalCalls() != 0 {
					t.Fatalf("托管端口应收到会话用户 %d 且恰调一次: userID=%d managed=%d stale=%d", resaleManagedIsolationUserID, managed.gotUserID, managed.totalCalls(), stale.totalCalls())
				}
			} else {
				if stale.gotUserID != resaleManagedIsolationUserID || stale.totalCalls() != 1 || managed.totalCalls() != 0 {
					t.Fatalf("参谋端口应收到会话用户 %d 且恰调一次: userID=%d stale=%d managed=%d", resaleManagedIsolationUserID, stale.gotUserID, stale.totalCalls(), managed.totalCalls())
				}
			}
		})
	}
}

// TestResaleManagedRepriceHandlersOptionalBody 证明三个无业务参数 POST 接受空 body、{} 与 http.NoBody，
// 三种形态都返回 200 且对应端口恰好被调用一次。
func TestResaleManagedRepriceHandlersOptionalBody(t *testing.T) {
	// variants 是三种合法空请求形态；noBody 为真时把请求体替换为 http.NoBody。
	variants := []struct {
		// name 是子测试名片段。
		name string
		// body 是请求体文本；noBody 为真时忽略。
		body string
		// noBody 表示使用 http.NoBody 而不是空字符串读取器。
		noBody bool
	}{
		{name: "empty_string", body: ""},
		{name: "empty_object", body: `{}`},
		{name: "no_body", noBody: true},
	}
	// endpointName 是当前遍历的无业务参数端点键。
	for _, endpointName := range []string{"run", "stale_advice", "copy_advice"} {
		// variant 是当前遍历的空请求形态。
		for _, variant := range variants {
			t.Run(endpointName+"_"+variant.name, func(t *testing.T) {
				// endpoint 是按名查找到的端点用例。
				endpoint := resaleManagedEndpointByName(t, endpointName)
				// managed、stale 是全新成功替身。
				managed, stale := newResaleManagedSuccessStubs()
				// server 是只装配两个窄端口的最小 Server。
				server := newResaleManagedHandlerServer(managed, stale)
				// request 先按文本构造，noBody 形态再替换请求体。
				request := newResaleAssistanceRequest(endpoint.method, endpoint.target, variant.body, endpoint.params, true)
				if variant.noBody {
					request.Body = http.NoBody
				}
				// recorder 捕获 handler 响应。
				recorder := httptest.NewRecorder()
				endpoint.handler(server, recorder, request)
				if recorder.Code != http.StatusOK {
					t.Fatalf("空请求形态应成功: status=%d body=%s", recorder.Code, recorder.Body.String())
				}
				if managed.totalCalls()+stale.totalCalls() != 1 {
					t.Fatalf("空请求形态应恰好调用端口一次: managed=%d stale=%d", managed.totalCalls(), stale.totalCalls())
				}
			})
		}
	}
}

// resaleManagedPriceBoundaryCase 描述一个合法最低托管价文本与其期望分值，供解析器与端到端边界用例共用。
type resaleManagedPriceBoundaryCase struct {
	// text 是调用方提交的元金额文本。
	text string
	// wantCents 是期望解析出的金额（分）。
	wantCents int64
}

// TestResaleManagedRepriceHandlersValidBoundaries 覆盖合法边界：金额上限与小数补位、
// 显式 false 开关、128 字符账号标识、账号标识 TrimSpace 透传与路径采购单主键透传。
func TestResaleManagedRepriceHandlersValidBoundaries(t *testing.T) {
	// priceCases 是合法金额文本与期望分值的边界表。
	priceCases := []resaleManagedPriceBoundaryCase{
		{text: "120", wantCents: 12000},
		{text: "120.5", wantCents: 12050},
		{text: "120.05", wantCents: 12005},
		{text: "1000000.00", wantCents: 100000000},
		{text: " 120.00 ", wantCents: 12000},
	}
	// priceCase 是当前校验的合法金额边界。
	for _, priceCase := range priceCases {
		t.Run("upsert_min_price_"+priceCase.text, func(t *testing.T) {
			// managed、stale 是全新成功替身。
			managed, stale := newResaleManagedSuccessStubs()
			// server 是只装配两个窄端口的最小 Server。
			server := newResaleManagedHandlerServer(managed, stale)
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			// body 只替换金额字段，其余字段保持合法基准。
			body := fmt.Sprintf(`{"purchase_id":12,"min_price":%q,"max_single_drop_bps":300,"min_interval_days":3,"enabled":true}`, priceCase.text)
			server.upsertResaleManagedPolicy(recorder, newResaleAssistanceRequest(http.MethodPut, "/api/v1/resale/managed-reprice/policies", body, nil, true))
			if recorder.Code != http.StatusOK {
				t.Fatalf("合法金额应成功: status=%d body=%s", recorder.Code, recorder.Body.String())
			}
			// got 是端口实际收到的策略入参，逐字段核对换算与透传。
			got := managed.gotUpsertInput
			if got.MinPriceCents != priceCase.wantCents || got.PurchaseID != resaleManagedTestPurchaseID || got.MaxSingleDropBps != 300 || got.MinIntervalDays != 3 || !got.Enabled {
				t.Fatalf("策略入参透传不符: %+v 期望分值=%d", got, priceCase.wantCents)
			}
		})
	}
	t.Run("upsert_enabled_false", func(t *testing.T) {
		// managed、stale 是全新成功替身。
		managed, stale := newResaleManagedSuccessStubs()
		// server 是只装配两个窄端口的最小 Server。
		server := newResaleManagedHandlerServer(managed, stale)
		// recorder 捕获 handler 响应。
		recorder := httptest.NewRecorder()
		server.upsertResaleManagedPolicy(recorder, newResaleAssistanceRequest(http.MethodPut, "/api/v1/resale/managed-reprice/policies", `{"purchase_id":12,"min_price":"120.00","max_single_drop_bps":300,"min_interval_days":3,"enabled":false}`, nil, true))
		if recorder.Code != http.StatusOK || managed.gotUpsertInput.Enabled {
			t.Fatalf("显式 false 必须原样透传: status=%d enabled=%v", recorder.Code, managed.gotUpsertInput.Enabled)
		}
	})
	t.Run("settings_enabled_false", func(t *testing.T) {
		// managed、stale 是全新成功替身。
		managed, stale := newResaleManagedSuccessStubs()
		// server 是只装配两个窄端口的最小 Server。
		server := newResaleManagedHandlerServer(managed, stale)
		// recorder 捕获 handler 响应。
		recorder := httptest.NewRecorder()
		server.putResaleManagedRepriceSettings(recorder, newResaleAssistanceRequest(http.MethodPut, "/api/v1/resale/managed-reprice/settings", `{"enabled":false}`, nil, true))
		if recorder.Code != http.StatusOK || managed.gotEnabled || managed.setEnabledCalls != 1 {
			t.Fatalf("显式 false 必须原样透传: status=%d enabled=%v calls=%d", recorder.Code, managed.gotEnabled, managed.setEnabledCalls)
		}
	})
	// cookieCases 是合法账号标识边界：恰好 128 个 ASCII、恰好 128 个汉字、首尾空白需 TrimSpace。
	cookieCases := []struct {
		// name 是子测试名。
		name string
		// raw 是路径里的原始账号标识文本。
		raw string
		// want 是期望传入端口的账号标识（TrimSpace 后）。
		want string
	}{
		{name: "cookie_128_ascii", raw: strings.Repeat("a", 128), want: strings.Repeat("a", 128)},
		{name: "cookie_128_runes", raw: strings.Repeat("账", 128), want: strings.Repeat("账", 128)},
		{name: "cookie_trim_space", raw: " acc1 ", want: resaleManagedTestCookieID},
	}
	// cookieCase 是当前校验的账号标识边界。
	for _, cookieCase := range cookieCases {
		t.Run(cookieCase.name, func(t *testing.T) {
			// managed、stale 是全新成功替身。
			managed, stale := newResaleManagedSuccessStubs()
			// server 是只装配两个窄端口的最小 Server。
			server := newResaleManagedHandlerServer(managed, stale)
			// recorder 捕获 handler 响应。
			recorder := httptest.NewRecorder()
			// target 与注入的路径变量写同一个原始值，保持请求自洽。
			target := "/api/v1/resale/managed-reprice/circuits/" + url.PathEscape(cookieCase.raw) + "/reset"
			server.resetResaleManagedCircuit(recorder, newResaleAssistanceRequest(http.MethodPost, target, `{"confirm":true}`, map[string]string{"cookie_id": cookieCase.raw}, true))
			if recorder.Code != http.StatusOK || managed.gotCookieID != cookieCase.want {
				t.Fatalf("账号标识边界不符: status=%d got=%q want=%q", recorder.Code, managed.gotCookieID, cookieCase.want)
			}
		})
	}
	t.Run("stale_purchase_id_passthrough", func(t *testing.T) {
		// managed、stale 是全新成功替身。
		managed, stale := newResaleManagedSuccessStubs()
		// server 是只装配两个窄端口的最小 Server。
		server := newResaleManagedHandlerServer(managed, stale)
		// recorder 捕获 handler 响应。
		recorder := httptest.NewRecorder()
		server.adviseResaleStaleLadder(recorder, newResaleAssistanceRequest(http.MethodPost, "/api/v1/resale/purchases/12/stale-advice", `{}`, map[string]string{"purchase_id": "12"}, true))
		if recorder.Code != http.StatusOK || stale.gotPurchaseID != resaleManagedTestPurchaseID {
			t.Fatalf("路径采购单主键必须原样透传: status=%d got=%d", recorder.Code, stale.gotPurchaseID)
		}
	})
}

// TestResaleManagedRepricePriceParser 单测最低托管价解析器：合法文本零浮点换算为分，
// 非法形状与超上限金额一律报错且返回 0。
func TestResaleManagedRepricePriceParser(t *testing.T) {
	// validCases 是合法金额文本与期望分值表。
	validCases := []resaleManagedPriceBoundaryCase{
		{text: "120", wantCents: 12000},
		{text: "120.5", wantCents: 12050},
		{text: "120.05", wantCents: 12005},
		{text: "0.01", wantCents: 1},
		{text: "0.10", wantCents: 10},
		{text: "1000000.00", wantCents: 100000000},
		{text: " 120.00 ", wantCents: 12000},
	}
	// validCase 是当前校验的合法金额文本。
	for _, validCase := range validCases {
		// cents、parseErr 保存解析出的分值与失败原因；合法文本必须零浮点精确换算。
		cents, parseErr := parseResaleManagedPriceCents(validCase.text)
		if parseErr != nil || cents != validCase.wantCents {
			t.Fatalf("合法金额解析不符: text=%q cents=%d err=%v 期望=%d", validCase.text, cents, parseErr, validCase.wantCents)
		}
	}
	// invalidText 是当前遍历的非法金额文本；每一个都必须报错且金额为 0。
	for _, invalidText := range []string{"", "0", "0.00", "-1", "12.345", "abc", "1e2", "999999999", "1000000.01", "1,200", "¥120", "12.", ".5", "1.2.3"} {
		// cents、parseErr 保存非法文本的解析结果；必须失败且不产生任何可用金额。
		cents, parseErr := parseResaleManagedPriceCents(invalidText)
		if parseErr == nil || cents != 0 {
			t.Fatalf("非法金额必须拒绝: text=%q cents=%d err=%v", invalidText, cents, parseErr)
		}
	}
}
