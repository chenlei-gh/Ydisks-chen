package adapter

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	notificationsapp "xianyu-go/internal/application/notifications"
	readinessapp "xianyu-go/internal/application/readiness"
	settingsapp "xianyu-go/internal/application/settings"
	"xianyu-go/internal/db"
)

// readinessAdapterTestCookieID 是自检适配器测试使用的账号标识；它与 newAdapterTestStore 预置的账号一致。
const readinessAdapterTestCookieID = "cid"

// readinessAdapterTestCategory 是自检适配器测试中同时写入草稿、采购单与候选的类目文本；三个来源都出现它，用于验证跨来源去重。
const readinessAdapterTestCategory = "笔记本电脑"

// readinessAdapterTestExistingReply 是自检适配器测试使用的占位既有默认回复正文。
const readinessAdapterTestExistingReply = "既有默认回复正文"

// readinessAdapterTestShopRules 是自检适配器测试使用的占位既有店铺规则正文。
const readinessAdapterTestShopRules = "既有店铺规则正文"

// readinessAdapterTestSecret 是连通性深度检测测试专用的占位密钥，不对应任何真实服务凭证；
// 它只用来确认自检回退读到的是管理员自己保存的密钥，而不是被自检用自己的值覆写。
const readinessAdapterTestSecret = "readiness-connectivity-test-secret"

// readinessAdapterTestBaseURL 是连通性深度检测测试写入的占位端点地址；它与迁移预置的默认地址不同，
// 因此能区分「回退读到管理员配置」与「自检写死或覆写连接参数」这两种行为。
const readinessAdapterTestBaseURL = "https://ai.example.test/v1"

// readinessAdapterTestTextModel 是连通性深度检测测试写入的占位文本模型名；它同样与迁移预置值不同。
const readinessAdapterTestTextModel = "qwen-text-connectivity-test"

// errReadinessAdapterFailure 是自检适配器测试用于模拟底层失败的固定错误；它不含任何凭证。
var errReadinessAdapterFailure = errors.New("readiness adapter 底层失败")

// fakeReadinessModelClient 是设置应用服务的模型客户端替身，零网络完成连通性深度检测。
// 它只实现设置用例真正需要的两个方法，因此不会意外带出真实出站请求。
type fakeReadinessModelClient struct {
	// testErr 非空时 TestConnection 返回该错误，用于验证上游报错被改写为固定中文。
	testErr error
	// testCalls 记录 TestConnection 被调用的次数。
	testCalls int
	// gotModel 记录最近一次收到的模型名称，用于验证视觉深度检测显式传了视觉模型。
	gotModel string
	// gotBaseURL 记录最近一次收到的服务地址，用于验证自检没有覆写管理员配置。
	gotBaseURL string
	// gotAPIKey 记录最近一次收到的访问密钥；断言只允许它出现在请求链路，不得进入返回值。
	gotAPIKey string
}

// Fetch 返回空的模型目录；自检不读取模型列表，因此该方法永远不会被真正依赖。
func (f *fakeReadinessModelClient) Fetch(_ context.Context, _, _ string) ([]string, error) {
	return nil, nil
}

// TestConnection 记录入参并返回预置结果；不发出任何网络请求。
func (f *fakeReadinessModelClient) TestConnection(_ context.Context, baseURL, apiKey, model string) (settingsapp.AIConnectionTestResult, error) {
	f.testCalls++
	f.gotModel = model
	f.gotBaseURL = baseURL
	f.gotAPIKey = apiKey
	if f.testErr != nil {
		return settingsapp.AIConnectionTestResult{}, f.testErr
	}
	return settingsapp.AIConnectionTestResult{Model: model, LatencyMS: 1, Reply: "ok"}, nil
}

// fakeReadinessChannelService 是通知渠道应用服务的窄投影替身，零网络、零真实发送。
type fakeReadinessChannelService struct {
	// summaries 是 ListChannels 返回的非敏感渠道摘要。
	summaries []notificationsapp.ChannelSummary
	// listErr 非空时 ListChannels 返回该错误。
	listErr error
	// testErr 非空时 TestChannel 返回该错误，用于验证上游报错被改写为固定中文。
	testErr error
	// listCalls 记录 ListChannels 被调用的次数。
	listCalls int
	// testCalls 记录 TestChannel 被调用的次数；真实发送只允许由显式动作触发。
	testCalls int
	// gotChannelID 记录最近一次被测试发送的渠道标识。
	gotChannelID int64
}

// ListChannels 返回预置的非敏感渠道摘要。
func (f *fakeReadinessChannelService) ListChannels(_ context.Context, _ int64) ([]notificationsapp.ChannelSummary, error) {
	f.listCalls++
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.summaries, nil
}

// TestChannel 记录被选中的渠道标识并返回预置结果；绝不真实发出通知。
func (f *fakeReadinessChannelService) TestChannel(_ context.Context, _, channelID int64, _ time.Time) error {
	f.testCalls++
	f.gotChannelID = channelID
	return f.testErr
}

// newReadinessAdapterTestDeps 构造只注入本文件替身的自检依赖；settingsService 可为 nil 以模拟未装配。
// store 是测试数据库入口；modelClient 是模型客户端替身，nil 表示设置用例没有模型客户端；
// channels 是通知渠道替身，nil 表示通知能力未装配；返回值是可直接构造各适配器的依赖容器。
func newReadinessAdapterTestDeps(store *db.Store, modelClient settingsapp.ModelClient, channels readinessChannelService) *ReadinessDependencies {
	// settings 是设置仓储适配器；它提供非敏感设置读取与敏感设置受控读取。
	settings := NewSettingsRepository(store)
	// settingsService 是既有设置应用服务；它只用于 AI 连通性深度检测，不新建任何 AI 客户端。
	settingsService := settingsapp.NewService(settings, modelClient)
	return &ReadinessDependencies{store: store, settings: settings, settingsService: settingsService, channels: channels}
}

// seedReadinessAdminUserID 返回 newAdapterTestStore 预置 admin 用户的主键。
// store 是测试数据库入口；返回值是该用户的主键。
func seedReadinessAdminUserID(t *testing.T, store *db.Store) int64 {
	t.Helper()
	// ctx 是测试上下文。
	ctx := context.Background()
	// admin、adminErr 保存按用户名读回的用户与失败原因。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil || admin == nil {
		t.Fatalf("读取 admin 用户失败: %v", adminErr)
	}
	return admin.ID
}

// TestNewReadinessDependenciesRejectsNilStore 验证缺少数据库入口时构造立即失败。
func TestNewReadinessDependenciesRejectsNilStore(t *testing.T) {
	// dependencies、err 保存构造结果与失败原因；缺少 Store 不得留下半构造对象。
	dependencies, err := NewReadinessDependencies(nil, nil, nil)
	if dependencies != nil || err == nil {
		t.Fatalf("缺少 Store 应构造失败: deps=%v err=%v", dependencies, err)
	}
}

// TestReadinessDependencyFactoriesReturnNilOnNilReceiver 验证七个工厂对 nil 接收者一律返回 nil 接口。
func TestReadinessDependencyFactoriesReturnNilOnNilReceiver(t *testing.T) {
	// dependencies 是 nil 接收者；组合根据此统一判空，避免把 nil 装进接口形成 typed-nil。
	var dependencies *ReadinessDependencies
	if dependencies.NewAccountFacts() != nil {
		t.Fatal("nil 接收者的账号事实工厂应返回 nil 接口")
	}
	if dependencies.NewAIConfigFacts() != nil {
		t.Fatal("nil 接收者的 AI 配置事实工厂应返回 nil 接口")
	}
	if dependencies.NewAIConnectivity() != nil {
		t.Fatal("nil 接收者的 AI 连通性工厂应返回 nil 接口")
	}
	if dependencies.NewBudgetFacts() != nil {
		t.Fatal("nil 接收者的预算事实工厂应返回 nil 接口")
	}
	if dependencies.NewNotificationFacts() != nil {
		t.Fatal("nil 接收者的通知事实工厂应返回 nil 接口")
	}
	if dependencies.NewReplyFacts() != nil {
		t.Fatal("nil 接收者的话术事实工厂应返回 nil 接口")
	}
	if dependencies.NewDraftContext() != nil {
		t.Fatal("nil 接收者的草拟上下文工厂应返回 nil 接口")
	}
}

// TestReadinessAccountFactsReadsNonSensitiveSummary 验证账号事实只读摘要与结构字段，不触碰任何凭证。
func TestReadinessAccountFactsReadsNonSensitiveSummary(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// enabled、enabledErr 保存账号启用状态与写入结果。
	if enabledErr := store.Cookies.SetStatus(ctx, readinessAdapterTestCookieID, true); enabledErr != nil {
		t.Fatalf("设置账号启用状态失败: %v", enabledErr)
	}
	// autoConfirm、autoConsign、autoBargain 是三个门禁开关的目标值。
	autoConfirm, autoConsign, autoBargain := true, true, false
	// _, updateErr 丢弃写入返回的账号主键，只保留账号设置写入的失败原因。
	if _, updateErr := store.Cookies.UpdateSettings(ctx, readinessAdapterTestCookieID, db.AccountSettingsUpdate{
		UserID: userID, AutoConfirm: &autoConfirm, AutoConsign: &autoConsign, AutoBargain: &autoBargain,
	}); updateErr != nil {
		t.Fatalf("写入账号设置失败: %v", updateErr)
	}
	// expireAt 是续期计划记录的到期时间（Unix 秒），取足够远的未来值避免被判定为临期。
	expireAt := time.Now().Add(30 * 24 * time.Hour).Unix()
	// scheduleErr 保存续期计划写入的失败原因。
	if scheduleErr := store.Renewal.UpsertCookieRefreshSchedule(ctx, db.CookieRefreshSchedule{
		CookieID: readinessAdapterTestCookieID, ExpireAt: expireAt, ConsecutiveFailures: 1,
	}); scheduleErr != nil {
		t.Fatalf("写入续期计划失败: %v", scheduleErr)
	}
	// taskErr 保存账号任务设置写入的失败原因。
	if taskErr := store.AccountTasks.Upsert(ctx, db.AccountTaskSettings{
		CookieID: readinessAdapterTestCookieID, AutoRateEnabled: true, AutoPolishEnabled: true,
		RateContent: "交易愉快", PolishTime: "03:00",
	}); taskErr != nil {
		t.Fatalf("写入账号任务设置失败: %v", taskErr)
	}
	// dependencies 是注入了测试替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, &fakeReadinessModelClient{}, &fakeReadinessChannelService{})
	// facts、factsErr 保存账号事实与读取失败原因。
	facts, factsErr := dependencies.NewAccountFacts().ListAccountFacts(ctx, userID)
	if factsErr != nil {
		t.Fatalf("读取账号事实失败: %v", factsErr)
	}
	if len(facts) != 1 {
		t.Fatalf("账号事实数量应为 1，实际=%d", len(facts))
	}
	// fact 是唯一一条账号事实。
	fact := facts[0]
	if fact.CookieID != readinessAdapterTestCookieID || !fact.Enabled {
		t.Fatalf("账号标识或启用状态不符: %+v", fact)
	}
	if !fact.AutoConfirm || !fact.AutoConsign || fact.AutoBargain {
		t.Fatalf("门禁开关读取不符: %+v", fact)
	}
	if !fact.SchedulePresent || fact.ScheduleDisabled || fact.ConsecutiveFailures != 1 || fact.ExpireAtUnix != expireAt {
		t.Fatalf("续期计划读取不符: %+v", fact)
	}
	if !fact.AutoRateEnabled || !fact.AutoPolishEnabled {
		t.Fatalf("账号任务设置读取不符: %+v", fact)
	}
}

// TestReadinessAccountFactsWithoutScheduleOrTasks 验证缺续期计划与任务记录时只标记缺失而不报错。
func TestReadinessAccountFactsWithoutScheduleOrTasks(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// dependencies 是注入了测试替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, &fakeReadinessModelClient{}, &fakeReadinessChannelService{})
	// facts、factsErr 保存账号事实与读取失败原因；缺记录不得被翻成读取失败。
	facts, factsErr := dependencies.NewAccountFacts().ListAccountFacts(ctx, userID)
	if factsErr != nil {
		t.Fatalf("缺少续期计划时不应失败: %v", factsErr)
	}
	if len(facts) != 1 {
		t.Fatalf("账号事实数量应为 1，实际=%d", len(facts))
	}
	if facts[0].SchedulePresent || facts[0].ExpireAtUnix != 0 || facts[0].AutoRateEnabled || facts[0].AutoPolishEnabled {
		t.Fatalf("缺记录时事实应保持默认: %+v", facts[0])
	}
}

// TestReadinessAccountFactsRejectsInvalidUser 验证用户身份无效时账号事实读取失败。
func TestReadinessAccountFactsRejectsInvalidUser(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// dependencies 是注入了测试替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, &fakeReadinessModelClient{}, &fakeReadinessChannelService{})
	// facts、factsErr 保存账号事实与读取失败原因；用户主键为零必须被数据库层拒绝。
	facts, factsErr := dependencies.NewAccountFacts().ListAccountFacts(context.Background(), 0)
	if factsErr == nil || facts != nil {
		t.Fatalf("用户身份无效应失败: facts=%v err=%v", facts, factsErr)
	}
}

// TestReadinessAIConfigFactsReadsConfiguredFlagsOnly 验证 AI 配置结论只读已配置标记，不读取密钥明文。
func TestReadinessAIConfigFactsReadsConfiguredFlagsOnly(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// dependencies 是注入了测试替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, &fakeReadinessModelClient{}, &fakeReadinessChannelService{})
	// fact、factErr 保存 AI 配置结论与读取失败原因；默认库只预置了地址与文本模型名，没有密钥也没有视觉模型。
	fact, factErr := dependencies.NewAIConfigFacts().AIConfigFacts(ctx, userID)
	if factErr != nil {
		t.Fatalf("读取 AI 配置结论失败: %v", factErr)
	}
	if !fact.TextEndpointConfigured || !fact.TextModelConfigured {
		t.Fatalf("默认库应已预置地址与文本模型: %+v", fact)
	}
	if fact.TextKeyConfigured {
		t.Fatalf("默认库未配置密钥，不应报告已配置: %+v", fact)
	}
	if fact.VisionModelConfigured {
		t.Fatalf("全仓迁移不存在视觉模型默认值，不应报告已配置: %+v", fact)
	}
	// setErr 保存写入视觉模型名称的失败原因。
	if setErr := store.Settings.Set(ctx, "ai_vision_model", "qwen-vl-plus"); setErr != nil {
		t.Fatalf("写入视觉模型名称失败: %v", setErr)
	}
	// visionFact、visionErr 保存写入视觉模型后的结论与失败原因。
	visionFact, visionErr := dependencies.NewAIConfigFacts().AIConfigFacts(ctx, userID)
	if visionErr != nil {
		t.Fatalf("读取视觉模型结论失败: %v", visionErr)
	}
	if !visionFact.VisionModelConfigured {
		t.Fatalf("写入视觉模型后应报告已配置: %+v", visionFact)
	}
}

// TestReadinessAIConfigFactsRejectsInvalidUser 验证用户身份无效时配置结论读取失败。
func TestReadinessAIConfigFactsRejectsInvalidUser(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// dependencies 是注入了测试替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, &fakeReadinessModelClient{}, &fakeReadinessChannelService{})
	// _, factErr 保存读取失败原因；配置结论必须按有效身份读取。
	if _, factErr := dependencies.NewAIConfigFacts().AIConfigFacts(context.Background(), 0); factErr == nil {
		t.Fatal("用户身份无效应失败")
	}
}

// TestReadinessAIConnectivityPingTextUsesConfiguredModel 验证文本深度检测复用既有连接测试且不改写管理员配置。
//
// 自检向既有连接测试传三个空参数，由它自己回退读取管理员保存的地址、密钥与模型名。
// 因此模型客户端收到的必须是管理员配置本身：自检一旦用自己的值覆写任何一项，
// 使用者点一次深度检测就会把已保存的连接参数改掉，而界面上的设置页仍显示旧值。
func TestReadinessAIConnectivityPingTextUsesConfiguredModel(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// repository 是写入管理员连接配置用的设置适配器。
	repository := NewSettingsRepository(store)
	// urlErr 保存写入端点地址的失败原因；写入值与迁移预置的默认地址不同，因此能识别出是否被覆写。
	if urlErr := repository.SetSystem(ctx, "ai_api_url", readinessAdapterTestBaseURL); urlErr != nil {
		t.Fatalf("写入 AI API 地址失败: %v", urlErr)
	}
	// modelErr 保存写入文本模型名的失败原因；写入值同样与迁移预置值不同。
	if modelErr := repository.SetSystem(ctx, "ai_model", readinessAdapterTestTextModel); modelErr != nil {
		t.Fatalf("写入 AI 模型名称失败: %v", modelErr)
	}
	// keyErr 保存写入密钥的失败原因；密钥按敏感设置加密存储，只有受控读取能拿到明文。
	if keyErr := repository.SetSystem(ctx, "ai_api_key", readinessAdapterTestSecret); keyErr != nil {
		t.Fatalf("写入 AI API 密钥失败: %v", keyErr)
	}
	// client 是记录入参的模型客户端替身。
	client := &fakeReadinessModelClient{}
	// dependencies 是注入了该替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, client, &fakeReadinessChannelService{})
	// pingErr 保存深度检测失败原因；替身返回成功时自检必须通过。
	if pingErr := dependencies.NewAIConnectivity().PingText(ctx, userID); pingErr != nil {
		t.Fatalf("文本深度检测应通过: %v", pingErr)
	}
	if client.testCalls != 1 {
		t.Fatalf("连接测试应被调用一次，实际=%d", client.testCalls)
	}
	// 三项必须逐字等于管理员保存的配置：自检传空参数由既有连接测试回退读取，
	// 任何一项不等于保存值都说明自检借深度检测之名覆写了连接参数。
	// 密钥只比较是否相等，失败输出不打印它的实际值。
	if client.gotBaseURL != readinessAdapterTestBaseURL || client.gotModel != readinessAdapterTestTextModel {
		t.Fatalf("文本深度检测不应覆写连接参数: url=%q model=%q", client.gotBaseURL, client.gotModel)
	}
	if client.gotAPIKey != readinessAdapterTestSecret {
		t.Fatalf("文本深度检测应回退读取管理员保存的密钥而不是覆写它: keyMatches=%t", client.gotAPIKey == readinessAdapterTestSecret)
	}
	// storedURL、storedURLErr 是深度检测之后的地址配置读回值与读取失败原因；
	// 深度检测是只读动作，不得把任何连接参数写回设置。
	storedURL, storedURLErr := repository.GetSystem(ctx, "ai_api_url")
	// storedModel、storedModelErr 是深度检测之后的模型配置读回值与读取失败原因，同样不得被自检写回。
	storedModel, storedModelErr := repository.GetSystem(ctx, "ai_model")
	if storedURLErr != nil || storedModelErr != nil {
		t.Fatalf("深度检测后读取配置失败: urlErr=%v modelErr=%v", storedURLErr, storedModelErr)
	}
	if storedURL != readinessAdapterTestBaseURL || storedModel != readinessAdapterTestTextModel {
		t.Fatalf("深度检测不得写回连接参数: url=%q model=%q", storedURL, storedModel)
	}
}

// TestReadinessAIConnectivityPingTextRewritesUpstreamError 验证上游报错被改写为固定中文且不回显原文。
func TestReadinessAIConnectivityPingTextRewritesUpstreamError(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// client 是预置了上游失败的模型客户端替身。
	client := &fakeReadinessModelClient{testErr: errors.New("上游原文: 服务地址 https://secret.example/v1 拒绝")}
	// dependencies 是注入了该替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, client, &fakeReadinessChannelService{})
	// pingErr 保存深度检测失败原因。
	pingErr := dependencies.NewAIConnectivity().PingText(ctx, userID)
	if pingErr == nil {
		t.Fatal("上游失败时深度检测应失败")
	}
	// message 是改写后的错误文本；它不得包含上游原文里的任何片段。
	message := pingErr.Error()
	if strings.Contains(message, "secret.example") || strings.Contains(message, "上游原文") {
		t.Fatalf("深度检测错误回显了上游原文: %s", message)
	}
	if message != "AI 模型深度检测未通过，请检查 AI 服务地址、访问密钥与模型名称后重试" {
		t.Fatalf("深度检测错误未改写为固定文案: %s", message)
	}
}

// TestReadinessAIConnectivityPingTextMapsPermissionErrors 验证身份类错误收敛为自检权限错误。
func TestReadinessAIConnectivityPingTextMapsPermissionErrors(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// cases 保存上游身份类错误与期望的自检错误。
	cases := []struct {
		// name 是子测试名称。
		name string
		// clientErr 是模型客户端替身返回的错误。
		clientErr error
		// wantErr 是期望的自检错误。
		wantErr error
	}{
		{"设置用例权限拒绝", settingsapp.ErrForbidden, readinessapp.ErrForbidden},
		{"设置用例身份无效", settingsapp.ErrInvalidUser, readinessapp.ErrForbidden},
	}
	// testCase 是当前子测试。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// client 是预置了该错误的模型客户端替身。
			client := &fakeReadinessModelClient{testErr: testCase.clientErr}
			// dependencies 是注入了该替身的自检依赖。
			dependencies := newReadinessAdapterTestDeps(store, client, &fakeReadinessChannelService{})
			// pingErr 保存深度检测失败原因。
			pingErr := dependencies.NewAIConnectivity().PingText(ctx, userID)
			if !errors.Is(pingErr, testCase.wantErr) {
				t.Fatalf("错误未收敛: 期望=%v 实际=%v", testCase.wantErr, pingErr)
			}
		})
	}
}

// TestReadinessAIConnectivityPingTextWithZeroUserIsForbidden 验证零用户主键被收敛为权限错误。
func TestReadinessAIConnectivityPingTextWithZeroUserIsForbidden(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// client 是模型客户端替身；零用户主键必须在到达它之前就被设置用例拦下。
	client := &fakeReadinessModelClient{}
	// dependencies 是注入了该替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, client, &fakeReadinessChannelService{})
	// pingErr 保存深度检测失败原因。
	pingErr := dependencies.NewAIConnectivity().PingText(context.Background(), 0)
	if !errors.Is(pingErr, readinessapp.ErrForbidden) {
		t.Fatalf("零用户主键应收敛为权限错误: %v", pingErr)
	}
	if client.testCalls != 0 {
		t.Fatalf("零用户主键时不应发出模型请求，实际调用=%d", client.testCalls)
	}
}

// TestReadinessAIConnectivityPingTextWithoutModelClient 验证模型客户端未装配时零网络并改写为固定中文。
func TestReadinessAIConnectivityPingTextWithoutModelClient(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// dependencies 是模型客户端为 nil 的自检依赖；设置用例会在调用模型客户端之前拒绝。
	dependencies := newReadinessAdapterTestDeps(store, nil, &fakeReadinessChannelService{})
	// pingErr 保存深度检测失败原因。
	pingErr := dependencies.NewAIConnectivity().PingText(ctx, userID)
	if pingErr == nil {
		t.Fatal("模型客户端未装配时深度检测应失败")
	}
	if pingErr.Error() != "AI 模型深度检测未通过，请检查 AI 服务地址、访问密钥与模型名称后重试" {
		t.Fatalf("未装配错误未改写为固定文案: %s", pingErr.Error())
	}
	if strings.Contains(pingErr.Error(), "未初始化") {
		t.Fatalf("改写后的错误泄露了内部装配细节: %s", pingErr.Error())
	}
}

// TestReadinessAIConnectivityPingVisionRequiresModel 验证未配置视觉模型时零模型调用并给出固定文案。
func TestReadinessAIConnectivityPingVisionRequiresModel(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// client 是模型客户端替身；未配置视觉模型时绝不能发出请求。
	client := &fakeReadinessModelClient{}
	// dependencies 是注入了该替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, client, &fakeReadinessChannelService{})
	// pingErr 保存深度检测失败原因。
	pingErr := dependencies.NewAIConnectivity().PingVision(ctx, userID)
	if pingErr == nil {
		t.Fatal("未配置视觉模型时深度检测应失败")
	}
	if pingErr.Error() != "尚未配置 AI 视觉模型名称，无法执行深度检测" {
		t.Fatalf("视觉模型缺失文案不符: %s", pingErr.Error())
	}
	if client.testCalls != 0 {
		t.Fatalf("未配置视觉模型时不应发出模型请求，实际调用=%d", client.testCalls)
	}
}

// TestReadinessAIConnectivityPingVisionPassesVisionModel 验证视觉深度检测显式传入视觉模型名称。
func TestReadinessAIConnectivityPingVisionPassesVisionModel(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// setErr 保存写入视觉模型名称的失败原因。
	if setErr := store.Settings.Set(ctx, "ai_vision_model", "qwen-vl-plus"); setErr != nil {
		t.Fatalf("写入视觉模型名称失败: %v", setErr)
	}
	// client 是记录入参的模型客户端替身。
	client := &fakeReadinessModelClient{}
	// dependencies 是注入了该替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, client, &fakeReadinessChannelService{})
	// pingErr 保存深度检测失败原因；替身返回成功时自检必须通过。
	if pingErr := dependencies.NewAIConnectivity().PingVision(ctx, userID); pingErr != nil {
		t.Fatalf("视觉深度检测应通过: %v", pingErr)
	}
	if client.testCalls != 1 || client.gotModel != "qwen-vl-plus" {
		t.Fatalf("视觉深度检测未显式传入视觉模型: calls=%d model=%q", client.testCalls, client.gotModel)
	}
}

// TestReadinessAIConnectivityRequiresSettingsService 验证设置应用服务未装配时深度检测直接拒绝。
func TestReadinessAIConnectivityRequiresSettingsService(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// dependencies 是只注入设置仓储、不注入设置应用服务的自检依赖。
	dependencies := &ReadinessDependencies{store: store, settings: NewSettingsRepository(store)}
	// textErr 保存文本深度检测的失败原因，用于断言未装配时必须拒绝。
	textErr := dependencies.NewAIConnectivity().PingText(context.Background(), 1)
	// visionErr 保存视觉深度检测的失败原因，与文本检测一样必须在未装配时拒绝。
	visionErr := dependencies.NewAIConnectivity().PingVision(context.Background(), 1)
	if textErr == nil || visionErr == nil {
		t.Fatalf("设置应用服务未装配时应拒绝: text=%v vision=%v", textErr, visionErr)
	}
}

// TestReadinessBudgetFactsListsGuardrails 验证预算护栏按账号返回且不含密钥与模型名。
func TestReadinessBudgetFactsListsGuardrails(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// upsertErr 保存账号 AI 设置写入的失败原因；写入时刻意带上密钥与模型名，确认读取路径不返回它们。
	if upsertErr := store.AIReply.UpsertSettings(ctx, readinessAdapterTestCookieID, db.AIReplySettings{
		CookieID: readinessAdapterTestCookieID, AIEnabled: true, ModelName: "qwen-plus", APIKey: "不应出现在护栏事实里",
		BaseURL: "https://secret.example/v1", MaxCallsPerChat: 5, MaxCallsPerMessage: 2,
		MaxDurationMSPerChat: 3000, MaxDurationMSPerMessage: 800, AIMode: "bargain_only",
	}); upsertErr != nil {
		t.Fatalf("写入账号 AI 设置失败: %v", upsertErr)
	}
	// dependencies 是注入了测试替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, &fakeReadinessModelClient{}, &fakeReadinessChannelService{})
	// facts、factsErr 保存预算护栏事实与读取失败原因。
	facts, factsErr := dependencies.NewBudgetFacts().ListBudgetGuardrails(ctx, userID)
	if factsErr != nil {
		t.Fatalf("读取预算护栏失败: %v", factsErr)
	}
	if len(facts) != 1 {
		t.Fatalf("护栏事实数量应为 1，实际=%d", len(facts))
	}
	// fact 是唯一一条护栏事实。
	fact := facts[0]
	if fact.CookieID != readinessAdapterTestCookieID || fact.MaxCallsPerChat != 5 || fact.MaxCallsPerMessage != 2 {
		t.Fatalf("护栏事实不符: %+v", fact)
	}
	if fact.MaxDurationMSPerChat != 3000 || fact.MaxDurationMSPerMessage != 800 {
		t.Fatalf("护栏耗时上限不符: %+v", fact)
	}
}

// TestReadinessBudgetFactsRecentUsageWindow 验证用量聚合窗口固定为含今日的最近七天。
func TestReadinessBudgetFactsRecentUsageWindow(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// recordErr 保存成功用量写入的失败原因；该条 status 为 success，用于累加调用数与 token 总量。
	if recordErr := store.AIUsage.Record(ctx, db.AIUsageRecord{
		CookieID: readinessAdapterTestCookieID, Provider: "example.test", Model: "qwen-plus", TaskType: "text",
		PromptTokens: 10, CompletionTokens: 20, TotalTokens: 30, DurationMS: 100, Status: "success",
	}); recordErr != nil {
		t.Fatalf("写入成功用量失败: %v", recordErr)
	}
	// recordErr 保存失败用量写入的失败原因；该条 status 为 failed，用于验证失败调用数被单独统计。
	if recordErr := store.AIUsage.Record(ctx, db.AIUsageRecord{
		CookieID: readinessAdapterTestCookieID, Provider: "example.test", Model: "qwen-plus", TaskType: "text",
		TotalTokens: 5, DurationMS: 50, Status: "failed", ErrorKind: "upstream",
	}); recordErr != nil {
		t.Fatalf("写入失败用量失败: %v", recordErr)
	}
	// dependencies 是注入了测试替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, &fakeReadinessModelClient{}, &fakeReadinessChannelService{})
	// usage、usageErr 保存用量聚合与读取失败原因。
	usage, usageErr := dependencies.NewBudgetFacts().RecentUsage(ctx, userID)
	if usageErr != nil {
		t.Fatalf("读取用量聚合失败: %v", usageErr)
	}
	// today 是本次窗口的结束日期，按 UTC 取整到自然日，避免跨时区断言漂移。
	today := time.Now().UTC()
	// expectedStart 是含今日在内的最近七天窗口起始日期，与聚合口径保持同一种日期布局。
	expectedStart := today.AddDate(0, 0, -(readinessRecentUsageDays - 1)).Format(readinessUsageDateLayout)
	if usage.StartDate != expectedStart || usage.EndDate != today.Format(readinessUsageDateLayout) {
		t.Fatalf("用量窗口不符: start=%s end=%s", usage.StartDate, usage.EndDate)
	}
	if usage.Calls != 2 || usage.FailedCalls != 1 || usage.TotalTokens != 35 {
		t.Fatalf("用量聚合不符: %+v", usage)
	}
}

// TestReadinessNotificationFactsListsSummariesOnly 验证渠道事实只携带非敏感摘要字段。
func TestReadinessNotificationFactsListsSummariesOnly(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// channels 是预置了两条渠道摘要的替身；摘要模型本身不含渠道配置 JSON。
	channels := &fakeReadinessChannelService{summaries: []notificationsapp.ChannelSummary{
		{ID: 11, Name: "邮件", Type: "email", EventTypes: "[]", Enabled: false, UserID: userID},
		{ID: 12, Name: "飞书", Type: "webhook", EventTypes: "[]", Enabled: true, UserID: userID},
	}}
	// dependencies 是注入了该替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, &fakeReadinessModelClient{}, channels)
	// facts、factsErr 保存渠道事实与读取失败原因。
	facts, factsErr := dependencies.NewNotificationFacts().ListChannelSummaries(ctx, userID)
	if factsErr != nil {
		t.Fatalf("读取渠道摘要失败: %v", factsErr)
	}
	if len(facts) != 2 || facts[0].ID != 11 || facts[1].ID != 12 || !facts[1].Enabled {
		t.Fatalf("渠道事实不符: %+v", facts)
	}
	if channels.testCalls != 0 {
		t.Fatalf("读取摘要不得触发真实发送，实际发送=%d", channels.testCalls)
	}
}

// TestReadinessNotificationFactsSendTestPicksFirstEnabled 验证测试发送只选中首个启用渠道。
func TestReadinessNotificationFactsSendTestPicksFirstEnabled(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// channels 是预置了禁用、启用、启用三条渠道的替身；只应选中第一条启用渠道。
	channels := &fakeReadinessChannelService{summaries: []notificationsapp.ChannelSummary{
		{ID: 11, Enabled: false}, {ID: 12, Enabled: true}, {ID: 13, Enabled: true},
	}}
	// dependencies 是注入了该替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, &fakeReadinessModelClient{}, channels)
	// sendErr 保存测试发送的失败原因；替身返回成功时深度检测必须通过。
	if sendErr := dependencies.NewNotificationFacts().SendTestNotification(ctx, userID); sendErr != nil {
		t.Fatalf("通知渠道深度检测应通过: %v", sendErr)
	}
	if channels.testCalls != 1 || channels.gotChannelID != 12 {
		t.Fatalf("测试发送选中的渠道不符: calls=%d channel=%d", channels.testCalls, channels.gotChannelID)
	}
}

// TestReadinessNotificationFactsSendTestFailureCases 验证无启用渠道、列表失败与发送失败都给出固定文案。
func TestReadinessNotificationFactsSendTestFailureCases(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// cases 保存渠道替身状态与期望的固定文案。
	cases := []struct {
		// name 是子测试名称。
		name string
		// channels 是本次注入的渠道替身。
		channels *fakeReadinessChannelService
		// wantMessage 是期望的固定中文文案。
		wantMessage string
		// wantSendCalls 是期望的真实发送次数；零表示必须在发送之前就失败。
		wantSendCalls int
	}{
		{"没有启用渠道", &fakeReadinessChannelService{summaries: []notificationsapp.ChannelSummary{{ID: 11, Enabled: false}}}, "没有处于启用状态的通知渠道，无法执行深度检测", 0},
		{"渠道列表为空", &fakeReadinessChannelService{}, "没有处于启用状态的通知渠道，无法执行深度检测", 0},
		{"渠道列表读取失败", &fakeReadinessChannelService{listErr: errReadinessAdapterFailure}, "读取通知渠道失败，无法执行深度检测", 0},
		{"真实发送失败", &fakeReadinessChannelService{summaries: []notificationsapp.ChannelSummary{{ID: 12, Enabled: true}}, testErr: errors.New("SMTP 原始报错含收件地址")}, "通知渠道深度检测未通过，请检查渠道配置后重试", 1},
	}
	// testCase 是当前子测试。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// dependencies 是注入了本次替身的自检依赖。
			dependencies := newReadinessAdapterTestDeps(store, &fakeReadinessModelClient{}, testCase.channels)
			// sendErr 保存测试发送的失败原因。
			sendErr := dependencies.NewNotificationFacts().SendTestNotification(ctx, userID)
			if sendErr == nil {
				t.Fatal("该分支必须失败")

			}
			if sendErr.Error() != testCase.wantMessage {
				t.Fatalf("文案应为 %s，实际=%s", testCase.wantMessage, sendErr.Error())
			}
			if testCase.channels.testCalls != testCase.wantSendCalls {
				t.Fatalf("发送次数应为 %d，实际=%d", testCase.wantSendCalls, testCase.channels.testCalls)
			}
			if strings.Contains(sendErr.Error(), "SMTP 原始报错") {
				t.Fatalf("错误回显了上游原文: %s", sendErr.Error())
			}
		})
	}
}

// TestReadinessNotificationFactsRequiresChannels 验证通知能力未装配时读取与发送都拒绝。
func TestReadinessNotificationFactsRequiresChannels(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// dependencies 是未注入通知渠道替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, &fakeReadinessModelClient{}, nil)
	// _, listErr 保存渠道摘要读取的失败原因。
	if _, listErr := dependencies.NewNotificationFacts().ListChannelSummaries(context.Background(), 1); listErr == nil {
		t.Fatal("通知能力未装配时读取应失败")
	}
	// sendErr 保存测试发送的失败原因。
	if sendErr := dependencies.NewNotificationFacts().SendTestNotification(context.Background(), 1); sendErr == nil {
		t.Fatal("通知能力未装配时发送应失败")
	}
}

// TestReadinessReplyFactsCountsConfiguration 验证话术现状只返回计数且不泄露任何话术正文。
func TestReadinessReplyFactsCountsConfiguration(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// _, addErr 保存第一条关键词写入的失败原因。
	if _, addErr := store.Keywords.Add(ctx, readinessAdapterTestCookieID, "包邮吗", "本店商品均包邮", "", "text", ""); addErr != nil {
		t.Fatalf("写入关键词失败: %v", addErr)
	}
	// _, addErr2 保存第二条关键词写入的失败原因。
	if _, addErr2 := store.Keywords.Add(ctx, readinessAdapterTestCookieID, "发货时间", "当天发货", "", "text", ""); addErr2 != nil {
		t.Fatalf("写入第二条关键词失败: %v", addErr2)
	}
	// upsertErr 保存默认回复写入的失败原因。
	if upsertErr := store.DefaultReps.Upsert(ctx, readinessAdapterTestCookieID, db.DefaultReply{Enabled: true, ReplyContent: readinessAdapterTestExistingReply}); upsertErr != nil {
		t.Fatalf("写入默认回复失败: %v", upsertErr)
	}
	// aiErr 保存店铺规则写入的失败原因；店铺规则就是账号 AI 设置里的自定义提示词。
	if aiErr := store.AIReply.UpsertSettings(ctx, readinessAdapterTestCookieID, db.AIReplySettings{
		CookieID: readinessAdapterTestCookieID, CustomPrompts: readinessAdapterTestShopRules, AIMode: "bargain_only",
	}); aiErr != nil {
		t.Fatalf("写入店铺规则失败: %v", aiErr)
	}
	// dependencies 是注入了测试替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, &fakeReadinessModelClient{}, &fakeReadinessChannelService{})
	// fact、factErr 保存话术现状计数与读取失败原因。
	fact, factErr := dependencies.NewReplyFacts().ReplyFacts(ctx, userID)
	if factErr != nil {
		t.Fatalf("读取话术现状失败: %v", factErr)
	}
	if fact.KeywordCount != 2 || fact.AccountsWithKeyword != 1 {
		t.Fatalf("关键词计数不符: %+v", fact)
	}
	if fact.AccountsWithDefaultReply != 1 || fact.AccountsWithShopRules != 1 {
		t.Fatalf("默认回复与店铺规则计数不符: %+v", fact)
	}
}

// TestReadinessReplyFactsWithoutConfiguration 验证未配置话术时计数为零且不报错。
func TestReadinessReplyFactsWithoutConfiguration(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// dependencies 是注入了测试替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, &fakeReadinessModelClient{}, &fakeReadinessChannelService{})
	// fact、factErr 保存话术现状计数与读取失败原因；没有任何配置不得被翻成失败。
	fact, factErr := dependencies.NewReplyFacts().ReplyFacts(ctx, userID)
	if factErr != nil {
		t.Fatalf("未配置话术时不应失败: %v", factErr)
	}
	if fact != (readinessapp.ReplyFact{}) {
		t.Fatalf("未配置话术时计数应全为零: %+v", fact)
	}
}

// TestReadinessReplyFactsBlankDefaultReplyIsNotCounted 验证空白默认回复正文不计入已配置。
func TestReadinessReplyFactsBlankDefaultReplyIsNotCounted(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// upsertErr 保存写入全空白默认回复的失败原因。
	if upsertErr := store.DefaultReps.Upsert(ctx, readinessAdapterTestCookieID, db.DefaultReply{Enabled: true, ReplyContent: "   "}); upsertErr != nil {
		t.Fatalf("写入空白默认回复失败: %v", upsertErr)
	}
	// dependencies 是注入了测试替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, &fakeReadinessModelClient{}, &fakeReadinessChannelService{})
	// fact、factErr 保存话术现状计数与读取失败原因。
	fact, factErr := dependencies.NewReplyFacts().ReplyFacts(ctx, userID)
	if factErr != nil {
		t.Fatalf("读取话术现状失败: %v", factErr)
	}
	if fact.AccountsWithDefaultReply != 0 {
		t.Fatalf("空白默认回复不应计入已配置: %+v", fact)
	}
}

// TestReadinessReplyFactsDeliveryTemplateCount 验证发货模板按用户级统计且只计未删除的模板。
func TestReadinessReplyFactsDeliveryTemplateCount(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// templateID、createErr 保存新建模板的主键与失败原因。
	templateID, createErr := store.DeliveryTemplates.Create(ctx, db.DeliveryTemplateInput{
		UserID: userID, Name: "常规发货说明", Enabled: true, Messages: []string{"感谢购买", "请注意查收"},
	})
	if createErr != nil {
		t.Fatalf("创建发货模板失败: %v", createErr)
	}
	// dependencies 是注入了测试替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, &fakeReadinessModelClient{}, &fakeReadinessChannelService{})
	// count、countErr 保存模板套数与读取失败原因。
	count, countErr := dependencies.NewReplyFacts().DeliveryTemplateCount(ctx, userID)
	if countErr != nil {
		t.Fatalf("读取发货模板套数失败: %v", countErr)
	}
	if count != 1 {
		t.Fatalf("模板套数应为 1，实际=%d", count)
	}
	// deleteErr 保存软删除模板的失败原因；软删除后统计必须把它排除。
	if deleteErr := store.DeliveryTemplates.Delete(ctx, userID, templateID); deleteErr != nil {
		t.Fatalf("删除发货模板失败: %v", deleteErr)
	}
	// afterCount、afterErr 保存删除后的模板套数与读取失败原因。
	afterCount, afterErr := dependencies.NewReplyFacts().DeliveryTemplateCount(ctx, userID)
	if afterErr != nil {
		t.Fatalf("删除后读取模板套数失败: %v", afterErr)
	}
	if afterCount != 0 {
		t.Fatalf("软删除后模板套数应为 0，实际=%d", afterCount)
	}
}

// seedReadinessPurchase 在自检测试库里写入一条采购单并返回主键。
// 状态列带 CHECK 约束，必须显式写入迁移允许的取值，写空串会被数据库拒绝。
// t 是测试句柄；store 是测试数据库入口；userID 是采购单归属用户；category 是采购单类目文本；
// boughtAtUnix 是买入时间（Unix 秒），决定列表按时间倒序时该行的相对次序；返回值是采购单主键。
func seedReadinessPurchase(t *testing.T, store *db.Store, userID int64, category string, boughtAtUnix int64) int64 {
	t.Helper()
	// purchaseID、createErr 保存新采购单主键与写入失败原因。
	purchaseID, createErr := store.ResalePurchases.Create(context.Background(), db.ResalePurchase{
		UserID: userID, Category: category, Status: "pending_inspect", BoughtAtUnix: boughtAtUnix,
	})
	if createErr != nil || purchaseID == 0 {
		t.Fatalf("写入采购单失败: id=%d err=%v", purchaseID, createErr)
	}
	return purchaseID
}

// seedReadinessDraft 在自检测试库里写入一条上架草稿。
// 草稿对采购单有外键约束且测试库开启了外键检查，purchaseID 必须指向真实存在的采购单，否则插入会被拒绝。
// t 是测试句柄；store 是测试数据库入口；userID 是草稿归属用户；purchaseID 是草稿对应的采购单主键；
// catName 是闲鱼类目名称；createdAtUnix 是创建时间（Unix 秒），决定列表按时间倒序时该行的相对次序。
func seedReadinessDraft(t *testing.T, store *db.Store, userID, purchaseID int64, catName string, createdAtUnix int64) {
	t.Helper()
	// draftID、createErr 保存新草稿主键与写入失败原因。
	draftID, createErr := store.ResaleDrafts.Create(context.Background(), db.ResaleDraft{
		UserID: userID, PurchaseID: purchaseID, CatName: catName, Quantity: 1,
		Status: "draft", CreatedAtUnix: createdAtUnix, UpdatedAtUnix: createdAtUnix,
	})
	if createErr != nil || draftID == 0 {
		t.Fatalf("写入上架草稿失败: id=%d err=%v", draftID, createErr)
	}
}

// seedReadinessCandidate 在自检测试库里写入一条选品候选。
// parsedJSON 是解析结果原文：空串表示尚未解析，非法 JSON 表示历史数据损坏，两者在类目聚合里的处理完全不同。
// t 是测试句柄；store 是测试数据库入口；userID 是候选归属用户；parsedJSON 是解析结果原文；
// createdAtUnix 是创建时间（Unix 秒），决定列表按时间倒序时该行的相对次序。
func seedReadinessCandidate(t *testing.T, store *db.Store, userID int64, parsedJSON string, createdAtUnix int64) {
	t.Helper()
	// candidateID、createErr 保存新候选主键与写入失败原因。
	candidateID, createErr := store.ResaleCandidates.Create(context.Background(), db.ResaleCandidate{
		UserID: userID, RawText: "卖家粘贴原文", ParsedJSON: parsedJSON,
		CreatedAtUnix: createdAtUnix, UpdatedAtUnix: createdAtUnix,
	})
	if createErr != nil || candidateID == 0 {
		t.Fatalf("写入选品候选失败: id=%d err=%v", candidateID, createErr)
	}
}

// TestReadinessReplyFactsCategorySuggestionsEmpty 验证三个本地来源都没有记录时返回空切片而不是错误。
func TestReadinessReplyFactsCategorySuggestionsEmpty(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// dependencies 是注入了测试替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, &fakeReadinessModelClient{}, &fakeReadinessChannelService{})
	// categories、categoriesErr 保存无记录时的类目预填建议与读取失败原因。
	categories, categoriesErr := dependencies.NewReplyFacts().CategorySuggestions(ctx, userID)
	if categoriesErr != nil {
		t.Fatalf("无记录时读取类目建议失败: %v", categoriesErr)
	}
	if len(categories) != 0 {
		t.Fatalf("无记录时类目建议应为空: %v", categories)
	}
}

// TestReadinessReplyFactsCategorySuggestionsAggregatesThreeSources 验证类目预填按可信度聚合三个本地来源：
// 草稿的闲鱼类目优先于采购单类目，采购单优先于候选的 AI 归类；跨来源重复只保留第一次出现，空白类目与尚未解析的候选被丢弃。
func TestReadinessReplyFactsCategorySuggestionsAggregatesThreeSources(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// purchaseID 是草稿外键指向的采购单主键；草稿对采购单有外键约束，必须先有真实采购单。
	purchaseID := seedReadinessPurchase(t, store, userID, "手机", 300)
	// 草稿类目：较新一条与更早一条同值，用于验证同一来源内去重；较早一条带首尾空白，用于验证预填前去除空白。
	seedReadinessDraft(t, store, userID, purchaseID, readinessAdapterTestCategory, 200)
	seedReadinessDraft(t, store, userID, purchaseID, "  数码相机  ", 100)
	seedReadinessDraft(t, store, userID, purchaseID, readinessAdapterTestCategory, 50)
	// 草稿类目为空的一条必须被丢弃，不得产生空串预填。
	seedReadinessDraft(t, store, userID, purchaseID, "", 10)
	// 采购单类目：与草稿重复的一条必须被去重，只含空白的类目必须被丢弃。
	seedReadinessPurchase(t, store, userID, readinessAdapterTestCategory, 200)
	seedReadinessPurchase(t, store, userID, "   ", 100)
	// 候选类目：与草稿重复的一条必须被去重；解析结果为空的候选表示尚未解析，贡献空文本并被丢弃。
	seedReadinessCandidate(t, store, userID, `{"category":"耳机"}`, 400)
	seedReadinessCandidate(t, store, userID, `{"category":"`+readinessAdapterTestCategory+`"}`, 300)
	seedReadinessCandidate(t, store, userID, "", 200)
	// dependencies 是注入了测试替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, &fakeReadinessModelClient{}, &fakeReadinessChannelService{})
	// categories、categoriesErr 保存聚合后的类目预填建议与读取失败原因。
	categories, categoriesErr := dependencies.NewReplyFacts().CategorySuggestions(ctx, userID)
	if categoriesErr != nil {
		t.Fatalf("读取类目建议失败: %v", categoriesErr)
	}
	// want 是按来源可信度保序去重后的期望结果：草稿在前，采购单与候选依次追加，重复与空白条目不出现。
	want := []string{readinessAdapterTestCategory, "数码相机", "手机", "耳机"}
	if len(categories) != len(want) {
		t.Fatalf("类目预填条数不符: got=%v want=%v", categories, want)
	}
	// index、expected 是当前比对的位置与该位置期望的类目文本；次序错乱会让预填在上限截断时丢掉更可信的来源。
	for index, expected := range want {
		if categories[index] != expected {
			t.Fatalf("第 %d 条类目预填不符: got=%q want=%q（全部=%v）", index, categories[index], expected, categories)
		}
	}
}

// TestReadinessReplyFactsCategorySuggestionsRejectsCorruptedCandidate 验证候选解析结果损坏时整体报错：
// 静默跳过损坏行会让预填建议在数据损坏时看起来仍然完整，使用者会误以为预填可信。
func TestReadinessReplyFactsCategorySuggestionsRejectsCorruptedCandidate(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// purchaseID 是草稿外键指向的采购单主键；草稿对采购单有外键约束，必须先有真实采购单。
	purchaseID := seedReadinessPurchase(t, store, userID, "手机", 300)
	// 一条正常草稿用于确认损坏候选不会让聚合退化成「跳过坏行后看起来仍然成功」。
	seedReadinessDraft(t, store, userID, purchaseID, readinessAdapterTestCategory, 200)
	// 解析结果被写成非法 JSON 的候选；该行必须让聚合整体失败。
	seedReadinessCandidate(t, store, userID, "{损坏", 100)
	// dependencies 是注入了测试替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, &fakeReadinessModelClient{}, &fakeReadinessChannelService{})
	// categories、categoriesErr 保存聚合结果与读取失败原因；损坏必须报错且不得返回任何部分建议。
	categories, categoriesErr := dependencies.NewReplyFacts().CategorySuggestions(ctx, userID)
	if categoriesErr == nil {
		t.Fatalf("候选解析结果损坏必须报错: categories=%v", categories)
	}
	if categories != nil {
		t.Fatalf("损坏时不得返回部分建议: %v", categories)
	}
}

// TestReadinessDraftContextAccountOwned 验证归属判断只返回存在性结论。
func TestReadinessDraftContextAccountOwned(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// otherUserID 是与预置账号无关的另一个用户主键。
	otherUserID := seedResaleAdapterUser(t, store, "readiness-other")
	// dependencies 是注入了测试替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, &fakeReadinessModelClient{}, &fakeReadinessChannelService{})
	// owned、ownedErr 保存归属结论与读取失败原因。
	owned, ownedErr := dependencies.NewDraftContext().AccountOwned(ctx, userID, readinessAdapterTestCookieID)
	if ownedErr != nil || !owned {
		t.Fatalf("自有账号应判定为归属: owned=%v err=%v", owned, ownedErr)
	}
	// denied、deniedErr 保存他人账号的归属结论与读取失败原因；不归属必须返回 false 而不是错误。
	denied, deniedErr := dependencies.NewDraftContext().AccountOwned(ctx, otherUserID, readinessAdapterTestCookieID)
	if deniedErr != nil || denied {
		t.Fatalf("他人账号应判定为不归属: owned=%v err=%v", denied, deniedErr)
	}
	// missing、missingErr 保存不存在账号的归属结论与读取失败原因。
	missing, missingErr := dependencies.NewDraftContext().AccountOwned(ctx, userID, "不存在的账号")
	if missingErr != nil || missing {
		t.Fatalf("不存在账号应判定为不归属: owned=%v err=%v", missing, missingErr)
	}
}

// TestReadinessDraftContextExistingDefaultReply 验证未配置默认回复时返回空串而不是错误。
func TestReadinessDraftContextExistingDefaultReply(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// dependencies 是注入了测试替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, &fakeReadinessModelClient{}, &fakeReadinessChannelService{})
	// blank、blankErr 保存未配置时的既有默认回复与读取失败原因；数据库返回 ErrNotFound 时必须按空串处理。
	blank, blankErr := dependencies.NewDraftContext().ExistingDefaultReply(ctx, userID, readinessAdapterTestCookieID)
	if blankErr != nil || blank != "" {
		t.Fatalf("未配置默认回复应返回空串: reply=%q err=%v", blank, blankErr)
	}
	// upsertErr 保存写入默认回复的失败原因。
	if upsertErr := store.DefaultReps.Upsert(ctx, readinessAdapterTestCookieID, db.DefaultReply{Enabled: true, ReplyContent: readinessAdapterTestExistingReply}); upsertErr != nil {
		t.Fatalf("写入默认回复失败: %v", upsertErr)
	}
	// existing、existingErr 保存已配置时的既有默认回复与读取失败原因。
	existing, existingErr := dependencies.NewDraftContext().ExistingDefaultReply(ctx, userID, readinessAdapterTestCookieID)
	if existingErr != nil || existing != readinessAdapterTestExistingReply {
		t.Fatalf("已配置默认回复读取不符: reply=%q err=%v", existing, existingErr)
	}
}

// TestReadinessDraftContextExistingShopRules 验证未配置店铺规则时返回空串而不是错误。
func TestReadinessDraftContextExistingShopRules(t *testing.T) {
	// store 是带预置 admin 账号的测试数据库入口。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// dependencies 是注入了测试替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, &fakeReadinessModelClient{}, &fakeReadinessChannelService{})
	// blank、blankErr 保存未配置时的既有店铺规则与读取失败原因；设置用例返回 ErrConfigNotFound 时必须按空串处理。
	blank, blankErr := dependencies.NewDraftContext().ExistingShopRules(ctx, userID, readinessAdapterTestCookieID)
	if blankErr != nil || blank != "" {
		t.Fatalf("未配置店铺规则应返回空串: rules=%q err=%v", blank, blankErr)
	}
	// upsertErr 保存写入店铺规则的失败原因；店铺规则就是账号 AI 设置里的自定义提示词。
	if upsertErr := store.AIReply.UpsertSettings(ctx, readinessAdapterTestCookieID, db.AIReplySettings{
		CookieID: readinessAdapterTestCookieID, CustomPrompts: readinessAdapterTestShopRules, AIMode: "bargain_only",
	}); upsertErr != nil {
		t.Fatalf("写入店铺规则失败: %v", upsertErr)
	}
	// existing、existingErr 保存已配置时的既有店铺规则与读取失败原因。
	existing, existingErr := dependencies.NewDraftContext().ExistingShopRules(ctx, userID, readinessAdapterTestCookieID)
	if existingErr != nil || existing != readinessAdapterTestShopRules {
		t.Fatalf("已配置店铺规则读取不符: rules=%q err=%v", existing, existingErr)
	}
}

// TestReadinessAdaptersRejectUnassembledDependencies 验证各适配器在依赖缺失时一律拒绝而不是触碰数据库。
func TestReadinessAdaptersRejectUnassembledDependencies(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// accountFacts 是没有数据库入口的账号事实适配器。
	accountFacts := &ReadinessAccountFacts{}
	// _, accountErr 保存账号事实读取的失败原因。
	if _, accountErr := accountFacts.ListAccountFacts(ctx, 1); accountErr == nil {
		t.Fatal("账号事实适配器未装配时应拒绝")
	}
	// aiConfig 是没有设置仓储的 AI 配置事实适配器。
	aiConfig := &ReadinessAIConfigFacts{}
	// _, configErr 保存 AI 配置结论读取的失败原因。
	if _, configErr := aiConfig.AIConfigFacts(ctx, 1); configErr == nil {
		t.Fatal("AI 配置事实适配器未装配时应拒绝")
	}
	// budget 是没有数据库入口的预算事实适配器。
	budget := &ReadinessBudgetFacts{}
	// _, guardrailErr 保存护栏读取的失败原因。
	if _, guardrailErr := budget.ListBudgetGuardrails(ctx, 1); guardrailErr == nil {
		t.Fatal("预算事实适配器未装配时应拒绝")
	}
	// _, usageErr 保存用量聚合读取的失败原因。
	if _, usageErr := budget.RecentUsage(ctx, 1); usageErr == nil {
		t.Fatal("用量聚合未装配时应拒绝")
	}
	// replies 是没有数据库入口的话术事实适配器。
	replies := &ReadinessReplyFacts{}
	// _, replyErr 保存话术现状读取的失败原因。
	if _, replyErr := replies.ReplyFacts(ctx, 1); replyErr == nil {
		t.Fatal("话术事实适配器未装配时应拒绝")
	}
	// _, templateErr 保存模板套数读取的失败原因。
	if _, templateErr := replies.DeliveryTemplateCount(ctx, 1); templateErr == nil {
		t.Fatal("模板套数未装配时应拒绝")
	}
	// _, categoryErr 保存类目建议读取的失败原因。
	if _, categoryErr := replies.CategorySuggestions(ctx, 1); categoryErr == nil {
		t.Fatal("类目建议未装配时应拒绝")
	}
	// draftContext 是没有数据库入口的草拟上下文适配器。
	draftContext := &ReadinessDraftContext{}
	// _, ownedErr 保存归属判断的失败原因。
	if _, ownedErr := draftContext.AccountOwned(ctx, 1, readinessAdapterTestCookieID); ownedErr == nil {
		t.Fatal("草拟上下文适配器未装配时应拒绝")
	}
	// _, existingReplyErr 保存既有默认回复读取的失败原因。
	if _, existingReplyErr := draftContext.ExistingDefaultReply(ctx, 1, readinessAdapterTestCookieID); existingReplyErr == nil {
		t.Fatal("既有默认回复未装配时应拒绝")
	}
	// _, existingRulesErr 保存既有店铺规则读取的失败原因。
	if _, existingRulesErr := draftContext.ExistingShopRules(ctx, 1, readinessAdapterTestCookieID); existingRulesErr == nil {
		t.Fatal("既有店铺规则未装配时应拒绝")
	}
}

// TestNormalizeReadinessErrorMapsForbidden 验证数据库所有权错误收敛为自检权限错误。
func TestNormalizeReadinessErrorMapsForbidden(t *testing.T) {
	// mapped 是所有权错误的收敛结果。
	mapped := normalizeReadinessError(db.ErrForbidden)
	if !errors.Is(mapped, readinessapp.ErrForbidden) {
		t.Fatalf("所有权错误未收敛为权限错误: %v", mapped)
	}
	// wrapped 是包装后的所有权错误；收敛必须穿透包装。
	wrapped := normalizeReadinessError(errors.Join(errors.New("外层包装"), db.ErrForbidden))
	if !errors.Is(wrapped, readinessapp.ErrForbidden) {
		t.Fatalf("包装后的所有权错误未收敛: %v", wrapped)
	}
	// passthrough 是与权限无关的错误；它必须原样返回。
	passthrough := normalizeReadinessError(errReadinessAdapterFailure)
	if !errors.Is(passthrough, errReadinessAdapterFailure) {
		t.Fatalf("无关错误被改写: %v", passthrough)
	}
	// nilErr 是空错误；收敛不得凭空造错。
	if nilErr := normalizeReadinessError(nil); nilErr != nil {
		t.Fatalf("空错误被改写: %v", nilErr)
	}
}

// TestNormalizeReadinessPingErrorKeepsFixedMessage 验证连通性错误只保留权限语义或固定中文文案。
func TestNormalizeReadinessPingErrorKeepsFixedMessage(t *testing.T) {
	// nilErr 是空错误；改写不得凭空造错。
	if nilErr := normalizeReadinessPingError(nil); nilErr != nil {
		t.Fatalf("空错误被改写: %v", nilErr)
	}
	// forbidden 是越权错误改写后的结果，必须收敛为自检专用的权限错误以便上层翻成 403。
	forbidden := normalizeReadinessPingError(settingsapp.ErrForbidden)
	// invalidUser 是非法用户错误改写后的结果，同样收敛为权限错误，避免对外暴露用户主键校验细节。
	invalidUser := normalizeReadinessPingError(settingsapp.ErrInvalidUser)
	if !errors.Is(forbidden, readinessapp.ErrForbidden) || !errors.Is(invalidUser, readinessapp.ErrForbidden) {
		t.Fatalf("身份类错误未收敛: forbidden=%v invalid=%v", forbidden, invalidUser)
	}
	// rewritten 是普通上游错误；它必须落固定文案且不回显原文。
	rewritten := normalizeReadinessPingError(errors.New("上游原文: 服务地址 https://secret.example/v1"))
	if rewritten.Error() != "AI 模型深度检测未通过，请检查 AI 服务地址、访问密钥与模型名称后重试" {
		t.Fatalf("普通上游错误未改写为固定文案: %s", rewritten.Error())
	}
	if strings.Contains(rewritten.Error(), "secret.example") {
		t.Fatalf("改写后的错误回显了上游原文: %s", rewritten.Error())
	}
}
