package adapter

import (
	"context"
	"errors"
	"strings"
	"testing"

	readinessapp "xianyu-go/internal/application/readiness"
	settingsapp "xianyu-go/internal/application/settings"
	"xianyu-go/internal/db"
)

// readinessLightPingModel 是轻量层深度检测用例写入的占位轻量模型名；它与重型层占位模型名不同，
// 因此能识别自检到底把哪一层的模型名交给了连接测试。
const readinessLightPingModel = "qwen-light-ping-test"

// readinessLightPingBrokenModel 是「轻量层模型名配错」用例写入的不存在模型名；替身只对它返回失败，
// 因此一旦自检退回重型层模型名，深度检测就会错误地通过，用例随即失败。
const readinessLightPingBrokenModel = "qwen-light-ping-missing"

// readinessLightPingPaddedModel 是带首尾空白的轻量层模型名，用来验证交给连接测试前已裁剪空白。
const readinessLightPingPaddedModel = "  light-ping-model  "

// readinessLightPingTrimmedModel 是 readinessLightPingPaddedModel 裁剪首尾空白后应得到的模型名。
const readinessLightPingTrimmedModel = "light-ping-model"

// readinessLightPingVisionModel 是视觉层深度检测用例写入的占位视觉模型名；它与轻量层模型名不同，
// 因此能识别视觉深度检测是否被轻量层设置串扰。
const readinessLightPingVisionModel = "qwen-vl-light-ping-test"

// readinessLightPingModelClient 是只对指定模型名失败的模型客户端替身，零网络完成轻量层深度检测。
// 它与 fakeReadinessModelClient 的区别是失败取决于收到的模型名：重型层模型名仍然成功，
// 因此「轻量层配错必须暴露」这一结论不会因为替身无条件失败而失去区分力。
type readinessLightPingModelClient struct {
	// failingModel 是触发失败结果的模型名；收到的模型名等于它时才返回 failErr。
	failingModel string
	// failErr 是模型名命中 failingModel 时返回的失败原因，模拟上游「模型不存在」原文。
	failErr error
	// testCalls 记录连接测试被调用的次数，用来确认自检是否真的发出了一次模型请求。
	testCalls int
	// gotModel 记录最近一次收到的模型名称，用来确认自检交给连接测试的是哪一层模型。
	gotModel string
	// gotBaseURL 记录最近一次收到的服务地址，用来确认自检没有覆写管理员保存的地址。
	gotBaseURL string
	// gotAPIKey 记录最近一次收到的访问密钥；它只允许参与相等比较，禁止进入任何失败输出。
	gotAPIKey string
}

// Fetch 返回空的模型目录；自检深度检测不读取模型列表，因此该方法永远不会被真正依赖。
func (c *readinessLightPingModelClient) Fetch(_ context.Context, _, _ string) ([]string, error) {
	return nil, nil
}

// TestConnection 记录三项入参，并在模型名命中失败名单时返回预置失败原因；不发出任何网络请求。
// ctx 是调用方取消信号；baseURL、apiKey、model 是连接测试收到的三项连接参数；
// 返回值是连接测试结果与失败原因，成功时结果里的模型名就是收到的模型名。
func (c *readinessLightPingModelClient) TestConnection(_ context.Context, baseURL, apiKey, model string) (settingsapp.AIConnectionTestResult, error) {
	c.testCalls++
	c.gotModel = model
	c.gotBaseURL = baseURL
	c.gotAPIKey = apiKey
	if model == c.failingModel {
		return settingsapp.AIConnectionTestResult{}, c.failErr
	}
	return settingsapp.AIConnectionTestResult{Model: model, LatencyMS: 1, Reply: "ok"}, nil
}

// seedReadinessLightPingConnection 写入管理员保存的三项 AI 连接配置并返回设置仓储适配器。
// t 是当前测试；store 是带预置 admin 账号的测试数据库入口；
// 返回值是写入配置用的设置适配器，供各用例继续追加轻量层或视觉层模型键。
// 三项写入值都取自既有占位常量，因此能区分「回退读到管理员配置」与「自检覆写连接参数」。
func seedReadinessLightPingConnection(t *testing.T, store *db.Store) *SettingsRepository {
	t.Helper()
	// ctx 是测试上下文。
	ctx := context.Background()
	// repository 是写入管理员连接配置用的设置适配器。
	repository := NewSettingsRepository(store)
	// urlErr 记录写入端点地址这一步的失败原因。
	if urlErr := repository.SetSystem(ctx, "ai_api_url", readinessAdapterTestBaseURL); urlErr != nil {
		t.Fatalf("写入 AI API 地址失败: %v", urlErr)
	}
	// modelErr 记录写入重型层模型名这一步的失败原因。
	if modelErr := repository.SetSystem(ctx, "ai_model", readinessAdapterTestTextModel); modelErr != nil {
		t.Fatalf("写入 AI 模型名称失败: %v", modelErr)
	}
	// keyErr 记录写入访问密钥这一步的失败原因；密钥按敏感设置加密存储，只有受控读取能拿到明文。
	if keyErr := repository.SetSystem(ctx, "ai_api_key", readinessAdapterTestSecret); keyErr != nil {
		t.Fatalf("写入 AI API 密钥失败: %v", keyErr)
	}
	return repository
}

// TestReadinessLightModelPingTextPassesConfiguredLightModel 验证已配置轻量层时自检显式把轻量模型名交给连接测试，
// 同时不覆写管理员保存的服务地址与访问密钥，也不写回任何连接参数。
func TestReadinessLightModelPingTextPassesConfiguredLightModel(t *testing.T) {
	// store、cleanup 是测试数据库入口及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// repository 是写入管理员连接配置用的设置适配器。
	repository := seedReadinessLightPingConnection(t, store)
	// lightErr 记录写入轻量层模型名这一步的失败原因。
	if lightErr := repository.SetSystem(ctx, "ai_light_model", readinessLightPingModel); lightErr != nil {
		t.Fatalf("写入 AI 轻量模型名称失败: %v", lightErr)
	}
	// client 是记录入参的模型客户端替身。
	client := &fakeReadinessModelClient{}
	// dependencies 是注入了该替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, client, &fakeReadinessChannelService{})
	// pingErr 记录深度检测失败原因；替身返回成功时自检必须通过。
	if pingErr := dependencies.NewAIConnectivity().PingText(ctx, userID); pingErr != nil {
		t.Fatalf("轻量层已配置时文本深度检测应通过: %v", pingErr)
	}
	if client.testCalls != 1 {
		t.Fatalf("连接测试应被调用一次，实际=%d", client.testCalls)
	}
	if client.gotModel != readinessLightPingModel {
		t.Fatalf("文本深度检测必须显式传轻量层模型名而不是退回重型层: got=%q want=%q", client.gotModel, readinessLightPingModel)
	}
	if client.gotBaseURL != readinessAdapterTestBaseURL {
		t.Fatalf("文本深度检测不得覆写服务地址: url=%q", client.gotBaseURL)
	}
	if client.gotAPIKey != readinessAdapterTestSecret {
		t.Fatalf("文本深度检测应回退读取管理员保存的密钥而不是覆写它: keyMatches=%t", client.gotAPIKey == readinessAdapterTestSecret)
	}
	// storedURL、storedURLErr 是深度检测之后的地址配置读回值与读取失败原因。
	storedURL, storedURLErr := repository.GetSystem(ctx, "ai_api_url")
	// storedModel、storedModelErr 是深度检测之后的重型层模型配置读回值与读取失败原因。
	storedModel, storedModelErr := repository.GetSystem(ctx, "ai_model")
	if storedURLErr != nil || storedModelErr != nil {
		t.Fatalf("深度检测后读取配置失败: urlErr=%v modelErr=%v", storedURLErr, storedModelErr)
	}
	if storedURL != readinessAdapterTestBaseURL || storedModel != readinessAdapterTestTextModel {
		t.Fatalf("深度检测不得写回连接参数: url=%q model=%q", storedURL, storedModel)
	}
}

// TestReadinessLightModelPingTextFallsBackWhenUnconfigured 验证轻量层未配置（键不存在、空串、纯空白）时
// 自检仍传空模型名，由既有连接测试回退读取管理员保存的重型层模型名，且深度检测不写回任何连接参数。
func TestReadinessLightModelPingTextFallsBackWhenUnconfigured(t *testing.T) {
	// cases 保存三种「轻量层未配置」形态：键不存在、写入空串、写入纯空白。
	cases := []struct {
		// name 是子测试名称。
		name string
		// writeKey 表示该形态是否需要先写入 ai_light_model 行；键不存在形态不写入。
		writeKey bool
		// lightValue 是该形态写入的 ai_light_model 原始文本；仅 writeKey 为真时使用。
		lightValue string
	}{
		{name: "键不存在", writeKey: false},
		{name: "空串", writeKey: true, lightValue: ""},
		{name: "纯空白", writeKey: true, lightValue: "   \t  "},
	}
	// testCase 是当前遍历的未配置形态。
	for _, testCase := range cases {
		// 匿名回调为该形态独立准备数据库、写入配置，并断言回退口径与零写回。
		t.Run(testCase.name, func(t *testing.T) {
			// store、cleanup 是该子测试独占的数据库入口及其关闭函数。
			store, cleanup := newAdapterTestStore(t)
			defer cleanup()
			// ctx 是测试上下文。
			ctx := context.Background()
			// userID 是预置 admin 用户主键。
			userID := seedReadinessAdminUserID(t, store)
			// repository 是写入管理员连接配置用的设置适配器。
			repository := seedReadinessLightPingConnection(t, store)
			if testCase.writeKey {
				// lightErr 记录写入该形态 ai_light_model 文本这一步的失败原因。
				if lightErr := repository.SetSystem(ctx, "ai_light_model", testCase.lightValue); lightErr != nil {
					t.Fatalf("写入 AI 轻量模型名称失败: %v", lightErr)
				}
			} else {
				// deleteErr 记录清除 ai_light_model 行这一步的失败原因；清除后该键在库中不存在，读取结果为空串。
				if _, deleteErr := store.DB.ExecContext(ctx, `DELETE FROM system_settings WHERE key='ai_light_model'`); deleteErr != nil {
					t.Fatalf("清除 AI 轻量模型名称失败: %v", deleteErr)
				}
			}
			// client 是记录入参的模型客户端替身。
			client := &fakeReadinessModelClient{}
			// dependencies 是注入了该替身的自检依赖。
			dependencies := newReadinessAdapterTestDeps(store, client, &fakeReadinessChannelService{})
			// pingErr 记录深度检测失败原因；未配置轻量层时自检必须仍然通过。
			if pingErr := dependencies.NewAIConnectivity().PingText(ctx, userID); pingErr != nil {
				t.Fatalf("轻量层未配置时文本深度检测应通过: %v", pingErr)
			}
			if client.testCalls != 1 {
				t.Fatalf("连接测试应被调用一次，实际=%d", client.testCalls)
			}
			if client.gotModel != readinessAdapterTestTextModel {
				t.Fatalf("轻量层未配置时必须回退到管理员保存的重型层模型名: got=%q want=%q", client.gotModel, readinessAdapterTestTextModel)
			}
			if client.gotBaseURL != readinessAdapterTestBaseURL {
				t.Fatalf("文本深度检测不得覆写服务地址: url=%q", client.gotBaseURL)
			}
			if client.gotAPIKey != readinessAdapterTestSecret {
				t.Fatalf("文本深度检测应回退读取管理员保存的密钥而不是覆写它: keyMatches=%t", client.gotAPIKey == readinessAdapterTestSecret)
			}
			// storedURL、storedURLErr 是深度检测之后的地址配置读回值与读取失败原因。
			storedURL, storedURLErr := repository.GetSystem(ctx, "ai_api_url")
			// storedModel、storedModelErr 是深度检测之后的重型层模型配置读回值与读取失败原因。
			storedModel, storedModelErr := repository.GetSystem(ctx, "ai_model")
			if storedURLErr != nil || storedModelErr != nil {
				t.Fatalf("深度检测后读取配置失败: urlErr=%v modelErr=%v", storedURLErr, storedModelErr)
			}
			if storedURL != readinessAdapterTestBaseURL || storedModel != readinessAdapterTestTextModel {
				t.Fatalf("深度检测不得写回连接参数: url=%q model=%q", storedURL, storedModel)
			}
		})
	}
}

// TestReadinessLightModelPingTextExposesMisconfiguredLightModel 验证轻量层模型名配错时深度检测必须失败，
// 且失败被改写为固定文案、不回显上游原文；替身只对配错的轻量模型名失败，因此自检一旦退回重型层就会错误通过。
func TestReadinessLightModelPingTextExposesMisconfiguredLightModel(t *testing.T) {
	// store、cleanup 是测试数据库入口及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// repository 是写入管理员连接配置用的设置适配器。
	repository := seedReadinessLightPingConnection(t, store)
	// lightErr 记录写入配错轻量层模型名这一步的失败原因。
	if lightErr := repository.SetSystem(ctx, "ai_light_model", readinessLightPingBrokenModel); lightErr != nil {
		t.Fatalf("写入 AI 轻量模型名称失败: %v", lightErr)
	}
	// upstreamErr 是替身对配错模型名返回的上游原文；它含模型名与端点片段，用来验证自检不回显原文。
	upstreamErr := errors.New("上游原文: model qwen-light-ping-missing not found at https://secret.example/v1")
	// client 是只对配错轻量模型名失败的模型客户端替身。
	client := &readinessLightPingModelClient{failingModel: readinessLightPingBrokenModel, failErr: upstreamErr}
	// dependencies 是注入了该替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, client, &fakeReadinessChannelService{})
	// pingErr 记录深度检测失败原因；轻量层配错时自检必须失败。
	pingErr := dependencies.NewAIConnectivity().PingText(ctx, userID)
	if pingErr == nil {
		t.Fatal("轻量层模型名配错时深度检测必须失败")
	}
	if client.testCalls != 1 || client.gotModel != readinessLightPingBrokenModel {
		t.Fatalf("深度检测必须以配错的轻量模型名发起一次连接测试: calls=%d model=%q", client.testCalls, client.gotModel)
	}
	if client.gotBaseURL != readinessAdapterTestBaseURL {
		t.Fatalf("轻量层配错路径不得覆写服务地址: url=%q", client.gotBaseURL)
	}
	if client.gotAPIKey != readinessAdapterTestSecret {
		t.Fatalf("轻量层配错路径应回退读取管理员保存的密钥而不是覆写它: keyMatches=%t", client.gotAPIKey == readinessAdapterTestSecret)
	}
	// message 是改写后的错误文本；它必须等于固定文案且不含上游原文里的任何片段。
	message := pingErr.Error()
	if message != "AI 模型深度检测未通过，请检查 AI 服务地址、访问密钥与模型名称后重试" {
		t.Fatalf("深度检测错误未改写为固定文案: %s", message)
	}
	if strings.Contains(message, "secret.example") || strings.Contains(message, "上游原文") || strings.Contains(message, readinessLightPingBrokenModel) {
		t.Fatalf("深度检测错误回显了上游原文: %s", message)
	}
}

// TestReadinessLightModelPingTextReportsSettingReadFailure 验证读取轻量层设置失败时自检返回固定文案且不发出任何模型请求。
func TestReadinessLightModelPingTextReportsSettingReadFailure(t *testing.T) {
	// store、cleanup 是测试数据库入口及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// lightRows 是重建设置表时要写入的行；ai_light_model 的值为 nil 表示写入空值，使读取在扫描阶段确定性失败。
	lightRows := map[string]*string{"ai_light_model": nil}
	seedResaleAISettingsShape(t, store, lightRows)
	// client 是记录入参的模型客户端替身；读取设置失败时绝不能发出模型请求。
	client := &fakeReadinessModelClient{}
	// dependencies 是注入了该替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, client, &fakeReadinessChannelService{})
	// pingErr 记录深度检测失败原因。
	pingErr := dependencies.NewAIConnectivity().PingText(ctx, userID)
	if pingErr == nil {
		t.Fatal("读取轻量层设置失败时深度检测必须失败")
	}
	if pingErr.Error() != "读取 AI 轻量模型名称失败" {
		t.Fatalf("读取失败文案不符: %s", pingErr.Error())
	}
	if client.testCalls != 0 {
		t.Fatalf("读取轻量层设置失败时不应发出模型请求，实际调用=%d", client.testCalls)
	}
	// message 是返回给使用者的错误文本；它不得带出数据库扫描的原始报错片段。
	message := pingErr.Error()
	if strings.Contains(message, "sql") || strings.Contains(message, "NULL") || strings.Contains(message, "Scan") || strings.Contains(message, "converting") {
		t.Fatalf("读取失败错误回显了数据库原始报错: %s", message)
	}
}

// TestReadinessLightModelPingTextTrimsLightModel 验证交给连接测试的轻量层模型名已裁剪首尾空白。
func TestReadinessLightModelPingTextTrimsLightModel(t *testing.T) {
	// store、cleanup 是测试数据库入口及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// repository 是写入管理员连接配置用的设置适配器。
	repository := seedReadinessLightPingConnection(t, store)
	// lightErr 记录写入带首尾空白的轻量层模型名这一步的失败原因。
	if lightErr := repository.SetSystem(ctx, "ai_light_model", readinessLightPingPaddedModel); lightErr != nil {
		t.Fatalf("写入 AI 轻量模型名称失败: %v", lightErr)
	}
	// client 是记录入参的模型客户端替身。
	client := &fakeReadinessModelClient{}
	// dependencies 是注入了该替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, client, &fakeReadinessChannelService{})
	// pingErr 记录深度检测失败原因；替身返回成功时自检必须通过。
	if pingErr := dependencies.NewAIConnectivity().PingText(ctx, userID); pingErr != nil {
		t.Fatalf("带空白的轻量模型名不应导致深度检测失败: %v", pingErr)
	}
	if client.testCalls != 1 || client.gotModel != readinessLightPingTrimmedModel {
		t.Fatalf("轻量层模型名必须裁剪首尾空白后再交给连接测试: calls=%d got=%q want=%q", client.testCalls, client.gotModel, readinessLightPingTrimmedModel)
	}
}

// TestReadinessLightModelPingTextRequiresSettingsRepository 验证设置应用服务已装配但设置仓储缺失时，
// 文本深度检测直接拒绝且不发出任何模型请求。
func TestReadinessLightModelPingTextRequiresSettingsRepository(t *testing.T) {
	// store、cleanup 是测试数据库入口及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// client 是记录入参的模型客户端替身；缺少设置仓储时绝不能发出模型请求。
	client := &fakeReadinessModelClient{}
	// settingsService 是已装配的设置应用服务，用来确认拒绝原因来自设置仓储缺失而不是服务未装配。
	settingsService := settingsapp.NewService(NewSettingsRepository(store), client)
	// connectivity 是缺少设置仓储的连通性适配器；settingsService 非 nil，settings 为 nil。
	connectivity := &ReadinessAIConnectivity{settings: nil, settingsService: settingsService}
	// pingErr 记录深度检测失败原因。
	pingErr := connectivity.PingText(ctx, userID)
	if pingErr == nil {
		t.Fatal("缺少设置仓储时文本深度检测必须拒绝")
	}
	if pingErr.Error() != "AI 文本模型深度检测未启用" {
		t.Fatalf("缺少设置仓储的拒绝文案不符: %s", pingErr.Error())
	}
	if client.testCalls != 0 {
		t.Fatalf("缺少设置仓储时不应发出模型请求，实际调用=%d", client.testCalls)
	}
}

// TestReadinessLightModelPingTextKeepsPermissionErrorsWithLightModel 验证已配置轻量层时身份类错误仍收敛为自检权限错误。
func TestReadinessLightModelPingTextKeepsPermissionErrorsWithLightModel(t *testing.T) {
	// store、cleanup 是测试数据库入口及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// repository 是写入管理员连接配置用的设置适配器。
	repository := seedReadinessLightPingConnection(t, store)
	// lightErr 记录写入轻量层模型名这一步的失败原因。
	if lightErr := repository.SetSystem(ctx, "ai_light_model", readinessLightPingModel); lightErr != nil {
		t.Fatalf("写入 AI 轻量模型名称失败: %v", lightErr)
	}
	// cases 保存模型客户端替身返回的身份类错误。
	cases := []struct {
		// name 是子测试名称。
		name string
		// clientErr 是模型客户端替身返回的身份类错误。
		clientErr error
	}{
		{name: "设置用例权限拒绝", clientErr: settingsapp.ErrForbidden},
		{name: "设置用例身份无效", clientErr: settingsapp.ErrInvalidUser},
	}
	// testCase 是当前遍历的身份类错误。
	for _, testCase := range cases {
		// 匿名回调为该身份类错误单独注入替身，并断言自检仍以轻量层模型名发起一次连接测试后收敛为权限错误。
		t.Run(testCase.name, func(t *testing.T) {
			// client 是预置了该身份类错误的模型客户端替身。
			client := &fakeReadinessModelClient{testErr: testCase.clientErr}
			// dependencies 是注入了该替身的自检依赖。
			dependencies := newReadinessAdapterTestDeps(store, client, &fakeReadinessChannelService{})
			// pingErr 记录深度检测失败原因。
			pingErr := dependencies.NewAIConnectivity().PingText(ctx, userID)
			if !errors.Is(pingErr, readinessapp.ErrForbidden) {
				t.Fatalf("身份类错误应收敛为自检权限错误: %v", pingErr)
			}
			if client.testCalls != 1 || client.gotModel != readinessLightPingModel {
				t.Fatalf("身份类错误路径必须仍以轻量层模型名发起一次连接测试: calls=%d model=%q", client.testCalls, client.gotModel)
			}
		})
	}
}

// TestReadinessLightModelPingTextWithZeroUserAndLightModel 验证已配置轻量层时零用户主键仍被设置用例拦下，
// 收敛为自检权限错误且不发出任何模型请求。
func TestReadinessLightModelPingTextWithZeroUserAndLightModel(t *testing.T) {
	// store、cleanup 是测试数据库入口及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// repository 是写入管理员连接配置用的设置适配器。
	repository := seedReadinessLightPingConnection(t, store)
	// lightErr 记录写入轻量层模型名这一步的失败原因。
	if lightErr := repository.SetSystem(ctx, "ai_light_model", readinessLightPingModel); lightErr != nil {
		t.Fatalf("写入 AI 轻量模型名称失败: %v", lightErr)
	}
	// client 是记录入参的模型客户端替身；零用户主键必须在到达它之前就被设置用例拦下。
	client := &fakeReadinessModelClient{}
	// dependencies 是注入了该替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, client, &fakeReadinessChannelService{})
	// pingErr 记录零用户主键下的深度检测失败原因。
	pingErr := dependencies.NewAIConnectivity().PingText(ctx, 0)
	if !errors.Is(pingErr, readinessapp.ErrForbidden) {
		t.Fatalf("零用户主键应收敛为权限错误: %v", pingErr)
	}
	if client.testCalls != 0 {
		t.Fatalf("零用户主键时不应发出模型请求，实际调用=%d", client.testCalls)
	}
}

// TestReadinessLightModelPingVisionIgnoresLightModel 验证视觉深度检测仍只读视觉模型名，不受轻量层设置影响。
func TestReadinessLightModelPingVisionIgnoresLightModel(t *testing.T) {
	// store、cleanup 是测试数据库入口及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是预置 admin 用户主键。
	userID := seedReadinessAdminUserID(t, store)
	// repository 是写入管理员连接配置用的设置适配器。
	repository := seedReadinessLightPingConnection(t, store)
	// visionErr 记录写入视觉模型名这一步的失败原因。
	if visionErr := repository.SetSystem(ctx, "ai_vision_model", readinessLightPingVisionModel); visionErr != nil {
		t.Fatalf("写入视觉模型名称失败: %v", visionErr)
	}
	// lightErr 记录写入轻量层模型名这一步的失败原因；它与视觉模型名不同，用来识别视觉检测是否误读了轻量层。
	if lightErr := repository.SetSystem(ctx, "ai_light_model", readinessLightPingModel); lightErr != nil {
		t.Fatalf("写入 AI 轻量模型名称失败: %v", lightErr)
	}
	// client 是记录入参的模型客户端替身。
	client := &fakeReadinessModelClient{}
	// dependencies 是注入了该替身的自检依赖。
	dependencies := newReadinessAdapterTestDeps(store, client, &fakeReadinessChannelService{})
	// pingErr 记录视觉深度检测失败原因；替身返回成功时视觉检测必须通过。
	if pingErr := dependencies.NewAIConnectivity().PingVision(ctx, userID); pingErr != nil {
		t.Fatalf("视觉深度检测应通过: %v", pingErr)
	}
	if client.testCalls != 1 || client.gotModel != readinessLightPingVisionModel {
		t.Fatalf("视觉深度检测必须使用视觉模型名且不受轻量层影响: calls=%d got=%q want=%q", client.testCalls, client.gotModel, readinessLightPingVisionModel)
	}
}
