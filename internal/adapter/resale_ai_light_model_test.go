package adapter

import (
	"context"
	"strings"
	"testing"

	"xianyu-go/internal/db"
)

// resaleAILightModelHeavyName 是重型层模型名裁剪首尾空白后的期望值，用于断言「轻量层未配置」时的回退结果。
const resaleAILightModelHeavyName = "qwen-heavy"

// resaleAILightModelLightName 是轻量层模型名裁剪首尾空白后的期望值，用于断言「轻量层命中」时的生效结果。
const resaleAILightModelLightName = "light-model"

// resaleAILightModelEndpoint 是端点地址裁剪首尾空白后的期望值，两个读取适配器都必须按此口径返回。
const resaleAILightModelEndpoint = "https://ai.example.test/v1"

// resaleAILightModelReaderCase 描述一个待验证的 AI 配置读取适配器及其业务用途。
type resaleAILightModelReaderCase struct {
	// name 是子测试名称，说明该适配器对应的业务用途。
	name string
	// username 是创建测试用户时使用的 ASCII 用户名，保证同一数据库内不与其他夹具用户冲突。
	username string
	// build 按已装配的设置仓储构造待测的 AI 配置读取端口。
	build func(settings *SettingsRepository) AIConfigReader
	// auditResource 是该适配器读取密钥时必须写入的审计资源名。
	auditResource string
}

// resaleAILightModelReaderCases 是本次必须逐一验证的两个 AI 配置读取适配器；
// 两者共用同一组系统设置与同一把密钥，但审计资源名必须彼此可区分。
var resaleAILightModelReaderCases = []resaleAILightModelReaderCase{
	{name: "选品解析", username: "resale-light-parse", build: newResaleAILightModelParseReader, auditResource: resaleAIAuditResource},
	{name: "上架写稿", username: "resale-light-draft", build: newResaleAILightModelDraftReader, auditResource: resaleAIDraftAuditResource},
}

// newResaleAILightModelParseReader 按已装配的设置仓储构造选品解析的 AI 配置读取端口。
// settings 是已经绑定测试数据库的设置适配器；返回的端口只用于本次断言，不被生产代码引用。
func newResaleAILightModelParseReader(settings *SettingsRepository) AIConfigReader {
	return NewResaleAIConfigReader(settings)
}

// newResaleAILightModelDraftReader 按已装配的设置仓储构造上架写稿的 AI 配置读取端口。
// settings 是已经绑定测试数据库的设置适配器；返回的端口只用于本次断言，不被生产代码引用。
func newResaleAILightModelDraftReader(settings *SettingsRepository) AIConfigReader {
	return NewResaleAIDraftConfigReader(settings)
}

// seedResaleAILightModelBaseSettings 把 AI 连接的三项基础设置写成确定值：端点地址、重型层模型名与密钥。
// 重型层模型名与端点地址都故意带首尾空白，调用方据此断言适配器裁剪后再返回；
// 密钥写入占位值供受控读取与审计断言使用。
// t 是当前测试；store 是测试数据库。返回已装配的设置适配器，供调用方继续写入轻量层设置或构造读取器。
func seedResaleAILightModelBaseSettings(t *testing.T, store *db.Store) *SettingsRepository {
	t.Helper()
	// ctx 是本次设置写入共用的测试上下文。
	ctx := context.Background()
	// repository 是写入管理员设置用的设置适配器。
	repository := NewSettingsRepository(store)
	// urlErr 保存写入端点地址的失败原因；地址故意带首尾空白，验证适配器裁剪后再交给调用方。
	if urlErr := repository.SetSystem(ctx, "ai_api_url", "  "+resaleAILightModelEndpoint+"  "); urlErr != nil {
		t.Fatalf("写入 AI API 地址失败: %v", urlErr)
	}
	// heavyErr 保存写入重型层模型名称的失败原因；模型名同样带首尾空白。
	if heavyErr := repository.SetSystem(ctx, "ai_model", "  "+resaleAILightModelHeavyName+"  "); heavyErr != nil {
		t.Fatalf("写入重型层 AI 模型名称失败: %v", heavyErr)
	}
	// keyErr 保存写入密钥的失败原因；密钥按敏感设置存储，只有受控读取能拿到明文。
	if keyErr := repository.SetSystem(ctx, "ai_api_key", testResaleAIConfigSecret); keyErr != nil {
		t.Fatalf("写入 AI API 密钥失败: %v", keyErr)
	}
	return repository
}

// removeResaleAILightModelRow 删除轻量层设置行，使 ai_light_model 表现为「键不存在」。
// t 是当前测试；repository 在本形态下无需使用；store 是测试数据库。
func removeResaleAILightModelRow(t *testing.T, _ *SettingsRepository, store *db.Store) {
	t.Helper()
	// ctx 是本次删除设置行使用的测试上下文。
	ctx := context.Background()
	// deleteErr 保存删除轻量层设置行的失败原因。
	if _, deleteErr := store.DB.ExecContext(ctx, `DELETE FROM system_settings WHERE key='ai_light_model'`); deleteErr != nil {
		t.Fatalf("删除轻量层设置行失败: %v", deleteErr)
	}
}

// writeEmptyResaleAILightModel 把轻量层设置写成空串，使 ai_light_model 表现为「已配置但值为空」。
// t 是当前测试；repository 是已装配的设置适配器；store 在本形态下无需使用。
func writeEmptyResaleAILightModel(t *testing.T, repository *SettingsRepository, _ *db.Store) {
	t.Helper()
	// ctx 是本次写入轻量层设置使用的测试上下文。
	ctx := context.Background()
	// lightErr 保存写入空串轻量层设置的失败原因。
	if lightErr := repository.SetSystem(ctx, "ai_light_model", ""); lightErr != nil {
		t.Fatalf("写入空串轻量层设置失败: %v", lightErr)
	}
}

// writeBlankResaleAILightModel 把轻量层设置写成纯空白，使裁剪后的 ai_light_model 为空。
// t 是当前测试；repository 是已装配的设置适配器；store 在本形态下无需使用。
func writeBlankResaleAILightModel(t *testing.T, repository *SettingsRepository, _ *db.Store) {
	t.Helper()
	// ctx 是本次写入轻量层设置使用的测试上下文。
	ctx := context.Background()
	// lightErr 保存写入纯空白轻量层设置的失败原因。
	if lightErr := repository.SetSystem(ctx, "ai_light_model", "   "); lightErr != nil {
		t.Fatalf("写入纯空白轻量层设置失败: %v", lightErr)
	}
}

// TestResaleAILightModelReaderPrefersConfiguredLightModel 验证轻量层已配置时返回的模型名是轻量模型，
// 而不是 ai_model 中的重型模型；地址与密钥口径不受影响。
func TestResaleAILightModelReaderPrefersConfiguredLightModel(t *testing.T) {
	// readerCase 是当前遍历的 AI 配置读取适配器及其用途语义。
	for _, readerCase := range resaleAILightModelReaderCases {
		// readerCase 保存当前子测试独占的用例副本。
		readerCase := readerCase
		// t.Run 按适配器用途拆分子测试；t 是该子测试独占的测试句柄。
		t.Run(readerCase.name, func(t *testing.T) {
			// store、cleanup 是测试数据库及其关闭函数。
			store, cleanup := newAdapterTestStore(t)
			defer cleanup()
			// ctx 是测试上下文。
			ctx := context.Background()
			// userID 是发起本次 AI 用例的用户主键，密钥必须按该身份留审计。
			userID := seedResaleAdapterUser(t, store, readerCase.username+"-light-hit")
			// repository 是写入管理员设置用的设置适配器。
			repository := seedResaleAILightModelBaseSettings(t, store)
			// lightErr 保存写入轻量层模型名称的失败原因。
			if lightErr := repository.SetSystem(ctx, "ai_light_model", resaleAILightModelLightName); lightErr != nil {
				t.Fatalf("写入轻量层 AI 模型名称失败: %v", lightErr)
			}
			// reader 是待测适配器。
			reader := readerCase.build(repository)

			// baseURL、apiKey、model、readErr 保存连接配置与失败原因。
			baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
			if readErr != nil {
				t.Fatalf("轻量层已配置时不得报错: %v", readErr)
			}
			if model != resaleAILightModelLightName {
				t.Fatalf("必须返回轻量层模型名: model=%q want=%q", model, resaleAILightModelLightName)
			}
			if model == resaleAILightModelHeavyName {
				t.Fatalf("轻量层已配置时不得返回重型层模型名")
			}
			if baseURL != resaleAILightModelEndpoint {
				t.Fatalf("端点地址必须裁剪首尾空白: baseURL=%q", baseURL)
			}
			// keyMatches 记录返回的密钥是否与写入的占位密钥逐字相等；失败信息只输出该布尔值，禁止打印密钥明文。
			keyMatches := apiKey == testResaleAIConfigSecret
			if !keyMatches {
				t.Fatalf("密钥必须按原值交给调用方构造请求头: keyMatches=%t", keyMatches)
			}
		})
	}
}

// TestResaleAILightModelReaderFallsBackWhenLightModelUnconfigured 验证轻量层三种「未配置」形态
// （键不存在、值为空串、值为纯空白）都回退到 ai_model 的值，且重型层模型名同样裁剪首尾空白。
func TestResaleAILightModelReaderFallsBackWhenLightModelUnconfigured(t *testing.T) {
	// unsetCase 描述一种轻量层「未配置」的形态。
	type unsetCase struct {
		// name 是子测试名称，说明该形态的业务含义。
		name string
		// prepare 在基础设置写入完成后把轻量层设置调整为该形态。
		prepare func(t *testing.T, repository *SettingsRepository, store *db.Store)
	}
	// cases 覆盖键不存在、值为空串与值为纯空白三种轻量层「未配置」形态。
	cases := []unsetCase{
		{name: "键不存在", prepare: removeResaleAILightModelRow},
		{name: "值为空串", prepare: writeEmptyResaleAILightModel},
		{name: "值为纯空白", prepare: writeBlankResaleAILightModel},
	}
	// readerCase 是当前遍历的 AI 配置读取适配器及其用途语义。
	for _, readerCase := range resaleAILightModelReaderCases {
		// readerCase 保存当前子测试独占的用例副本。
		readerCase := readerCase
		// unset 是当前遍历的轻量层未配置形态。
		for _, unset := range cases {
			// unset 保存当前子测试独占的形态副本。
			unset := unset
			// t.Run 按「用途+未配置形态」拆分子测试；t 是该子测试独占的测试句柄。
			t.Run(readerCase.name+"-"+unset.name, func(t *testing.T) {
				// store、cleanup 是测试数据库及其关闭函数。
				store, cleanup := newAdapterTestStore(t)
				defer cleanup()
				// ctx 是测试上下文。
				ctx := context.Background()
				// userID 是发起本次 AI 用例的用户主键，密钥必须按该身份留审计。
				userID := seedResaleAdapterUser(t, store, readerCase.username+"-fallback")
				// repository 是写入管理员设置用的设置适配器。
				repository := seedResaleAILightModelBaseSettings(t, store)
				unset.prepare(t, repository, store)
				// reader 是待测适配器。
				reader := readerCase.build(repository)

				// baseURL、apiKey、model、readErr 保存连接配置与失败原因。
				baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
				if readErr != nil {
					t.Fatalf("轻量层未配置时不得报错: %v", readErr)
				}
				if model != resaleAILightModelHeavyName {
					t.Fatalf("轻量层未配置时必须回退重型层模型名: model=%q want=%q", model, resaleAILightModelHeavyName)
				}
				if baseURL != resaleAILightModelEndpoint {
					t.Fatalf("端点地址必须裁剪首尾空白: baseURL=%q", baseURL)
				}
				// keyMatches 记录返回的密钥是否与写入的占位密钥逐字相等；失败信息只输出该布尔值，禁止打印密钥明文。
				keyMatches := apiKey == testResaleAIConfigSecret
				if !keyMatches {
					t.Fatalf("回退重型层时密钥仍必须按原值返回: keyMatches=%t", keyMatches)
				}
			})
		}
	}
}

// TestResaleAILightModelReaderReturnsEmptyWhenBothModelsUnconfigured 验证重型层与轻量层都未配置时
// 模型名返回空串，不回落任何默认值，也不报错；调用方据此判断「未配置」并给出面向用户的提示。
func TestResaleAILightModelReaderReturnsEmptyWhenBothModelsUnconfigured(t *testing.T) {
	// readerCase 是当前遍历的 AI 配置读取适配器及其用途语义。
	for _, readerCase := range resaleAILightModelReaderCases {
		// readerCase 保存当前子测试独占的用例副本。
		readerCase := readerCase
		// t.Run 按适配器用途拆分子测试；t 是该子测试独占的测试句柄。
		t.Run(readerCase.name, func(t *testing.T) {
			// store、cleanup 是测试数据库及其关闭函数。
			store, cleanup := newAdapterTestStore(t)
			defer cleanup()
			// ctx 是测试上下文。
			ctx := context.Background()
			// userID 是发起本次 AI 用例的用户主键。
			userID := seedResaleAdapterUser(t, store, readerCase.username+"-both-unset")
			// repository 是写入管理员设置用的设置适配器。
			repository := seedResaleAILightModelBaseSettings(t, store)
			// deleteErr 保存删除两层模型设置行的失败原因。
			if _, deleteErr := store.DB.ExecContext(ctx, `DELETE FROM system_settings WHERE key IN ('ai_model','ai_light_model')`); deleteErr != nil {
				t.Fatalf("删除两层模型设置失败: %v", deleteErr)
			}
			// reader 是待测适配器。
			reader := readerCase.build(repository)

			// baseURL、apiKey、model、readErr 保存连接配置与失败原因。
			baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
			if readErr != nil {
				t.Fatalf("两层模型都未配置时不得报错: %v", readErr)
			}
			if model != "" {
				t.Fatalf("两层模型都未配置时模型名必须为空串，不得回落任何默认值: model=%q", model)
			}
			if baseURL != resaleAILightModelEndpoint {
				t.Fatalf("端点地址必须裁剪首尾空白: baseURL=%q", baseURL)
			}
			// keyMatches 记录返回的密钥是否与写入的占位密钥逐字相等；失败信息只输出该布尔值，禁止打印密钥明文。
			keyMatches := apiKey == testResaleAIConfigSecret
			if !keyMatches {
				t.Fatalf("模型未配置不影响密钥按原值返回: keyMatches=%t", keyMatches)
			}
		})
	}
}

// TestResaleAILightModelReaderRejectsLightModelReadFailure 验证读取轻量层设置本身失败时必须返回错误，
// 且不得静默改用重型层模型；该路径同样不得触碰密钥、不留审计。
func TestResaleAILightModelReaderRejectsLightModelReadFailure(t *testing.T) {
	// readerCase 是当前遍历的 AI 配置读取适配器及其用途语义。
	for _, readerCase := range resaleAILightModelReaderCases {
		// readerCase 保存当前子测试独占的用例副本。
		readerCase := readerCase
		// t.Run 按适配器用途拆分子测试；t 是该子测试独占的测试句柄。
		t.Run(readerCase.name, func(t *testing.T) {
			// store、cleanup 是测试数据库及其关闭函数。
			store, cleanup := newAdapterTestStore(t)
			defer cleanup()
			// ctx 是测试上下文。
			ctx := context.Background()
			// userID 是发起本次 AI 用例的用户主键。
			userID := seedResaleAdapterUser(t, store, readerCase.username+"-light-failure")
			// values 是重建设置表后写入的三行设置；轻量层写成空值使该键读取在扫描阶段确定性失败，
			// 重型层模型行保持可读且有值，才能证明返回的是错误而不是静默回退。
			values := make(map[string]*string, 3)
			values["ai_api_url"] = resaleAISettingText(resaleAILightModelEndpoint)
			values["ai_model"] = resaleAISettingText(resaleAILightModelHeavyName)
			values["ai_light_model"] = nil
			seedResaleAISettingsShape(t, store, values)
			// reader 是待测适配器。
			reader := readerCase.build(NewSettingsRepository(store))

			// baseURL、apiKey、model、readErr 保存连接配置与失败原因。
			baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
			if readErr == nil || !strings.Contains(readErr.Error(), "读取 AI 轻量模型名称失败") {
				t.Fatalf("轻量层读取失败必须明确返回: err=%v", readErr)
			}
			if baseURL != "" || model != "" || apiKey != "" {
				t.Fatalf("失败时不得返回任何配置: baseURL=%q model=%q keyPresent=%t", baseURL, model, apiKey != "")
			}
			// returnedTexts 是失败路径上对外可见的全部文本：三项返回值与错误文本。
			returnedTexts := []string{baseURL, apiKey, model, readErr.Error()}
			// returnedText 是当前检查的一段对外可见文本；任何一段出现重型层模型名都算静默回退。
			for _, returnedText := range returnedTexts {
				if strings.Contains(returnedText, resaleAILightModelHeavyName) {
					t.Fatalf("读取轻量层失败时不得静默改用重型层模型")
				}
			}
			// auditCount 保存审计表中的记录总数；轻量层读取失败时不得触碰密钥，也就不该留下秘密访问痕迹。
			var auditCount int
			// countErr 保存统计审计记录数的失败原因。
			if countErr := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM security_audit_logs`).Scan(&auditCount); countErr != nil {
				t.Fatalf("统计审计记录失败: %v", countErr)
			}
			if auditCount != 0 {
				t.Fatalf("轻量层读取失败时不得读取密钥，got 审计 %d 条", auditCount)
			}
		})
	}
}

// TestResaleAILightModelReaderTrimsConfiguredLightModel 验证轻量层模型名裁剪首尾空白后再返回，
// 避免把管理员误输入的空格带进模型名而让端点拒绝请求。
func TestResaleAILightModelReaderTrimsConfiguredLightModel(t *testing.T) {
	// readerCase 是当前遍历的 AI 配置读取适配器及其用途语义。
	for _, readerCase := range resaleAILightModelReaderCases {
		// readerCase 保存当前子测试独占的用例副本。
		readerCase := readerCase
		// t.Run 按适配器用途拆分子测试；t 是该子测试独占的测试句柄。
		t.Run(readerCase.name, func(t *testing.T) {
			// store、cleanup 是测试数据库及其关闭函数。
			store, cleanup := newAdapterTestStore(t)
			defer cleanup()
			// ctx 是测试上下文。
			ctx := context.Background()
			// userID 是发起本次 AI 用例的用户主键。
			userID := seedResaleAdapterUser(t, store, readerCase.username+"-light-trim")
			// repository 是写入管理员设置用的设置适配器。
			repository := seedResaleAILightModelBaseSettings(t, store)
			// lightErr 保存写入带首尾空白的轻量层模型名称的失败原因。
			if lightErr := repository.SetSystem(ctx, "ai_light_model", "  "+resaleAILightModelLightName+"  "); lightErr != nil {
				t.Fatalf("写入带空白的轻量层 AI 模型名称失败: %v", lightErr)
			}
			// reader 是待测适配器。
			reader := readerCase.build(repository)

			// baseURL、apiKey、model、readErr 保存连接配置与失败原因。
			baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
			if readErr != nil {
				t.Fatalf("轻量层已配置时不得报错: %v", readErr)
			}
			if model != resaleAILightModelLightName {
				t.Fatalf("轻量层模型名必须裁剪首尾空白: model=%q want=%q", model, resaleAILightModelLightName)
			}
			if baseURL != resaleAILightModelEndpoint {
				t.Fatalf("端点地址必须裁剪首尾空白: baseURL=%q", baseURL)
			}
			// keyMatches 记录返回的密钥是否与写入的占位密钥逐字相等；失败信息只输出该布尔值，禁止打印密钥明文。
			keyMatches := apiKey == testResaleAIConfigSecret
			if !keyMatches {
				t.Fatalf("裁剪模型名不影响密钥按原值返回: keyMatches=%t", keyMatches)
			}
		})
	}
}

// TestResaleAILightModelReaderKeepsSecretAuditAfterFallback 验证轻量层未配置而回退重型层时，
// 密钥受控读取仍然只留一条用途审计，且审计只记录键名、不落任何秘密值。
func TestResaleAILightModelReaderKeepsSecretAuditAfterFallback(t *testing.T) {
	// readerCase 是当前遍历的 AI 配置读取适配器及其用途语义。
	for _, readerCase := range resaleAILightModelReaderCases {
		// readerCase 保存当前子测试独占的用例副本。
		readerCase := readerCase
		// t.Run 按适配器用途拆分子测试；t 是该子测试独占的测试句柄。
		t.Run(readerCase.name, func(t *testing.T) {
			// store、cleanup 是测试数据库及其关闭函数。
			store, cleanup := newAdapterTestStore(t)
			defer cleanup()
			// ctx 是测试上下文。
			ctx := context.Background()
			// userID 是发起本次 AI 用例的用户主键，密钥必须按该身份留审计。
			userID := seedResaleAdapterUser(t, store, readerCase.username+"-fallback-audit")
			// repository 是写入管理员设置用的设置适配器。
			repository := seedResaleAILightModelBaseSettings(t, store)
			// deleteErr 保存删除轻量层设置行的失败原因；删除后本次读取必然走重型层回退。
			if _, deleteErr := store.DB.ExecContext(ctx, `DELETE FROM system_settings WHERE key='ai_light_model'`); deleteErr != nil {
				t.Fatalf("删除轻量层设置行失败: %v", deleteErr)
			}
			// reader 是待测适配器。
			reader := readerCase.build(repository)

			// baseURL、apiKey、model、readErr 保存连接配置与失败原因。
			baseURL, apiKey, model, readErr := reader.AIConfig(ctx, userID)
			if readErr != nil {
				t.Fatalf("轻量层未配置时不得报错: %v", readErr)
			}
			if model != resaleAILightModelHeavyName {
				t.Fatalf("轻量层未配置时必须回退重型层模型名: model=%q want=%q", model, resaleAILightModelHeavyName)
			}
			// keyMatches 记录返回的密钥是否与写入的占位密钥逐字相等；失败信息只输出该布尔值，禁止打印密钥明文。
			keyMatches := apiKey == testResaleAIConfigSecret
			if !keyMatches {
				t.Fatalf("回退重型层时密钥仍必须按原值返回: keyMatches=%t", keyMatches)
			}
			// records、listErr 保存该用户的敏感访问审计记录与查询失败原因。
			records, listErr := store.SecurityAudit.ListByUser(ctx, userID, 10)
			if listErr != nil {
				t.Fatalf("读取访问审计失败: %v", listErr)
			}
			if len(records) != 1 {
				t.Fatalf("回退重型层时一次受控读取必须只留一条审计，got %d", len(records))
			}
			// audit 是本次密钥读取留下的审计记录。
			audit := records[0]
			if audit.Resource != readerCase.auditResource {
				t.Fatalf("审计资源名必须标识本次用途: resource=%q want=%q", audit.Resource, readerCase.auditResource)
			}
			if audit.Action != "settings.use" {
				t.Fatalf("审计动作必须是密钥使用: action=%q", audit.Action)
			}
			if len(audit.Keys) != 1 || audit.Keys[0] != "ai_api_key" {
				t.Fatalf("审计只允许记录被读取的敏感键名: keys=%v", audit.Keys)
			}
			// rawKeys 是审计表中保存的键名原始 JSON，用来确认密钥值没有落进审计存储。
			var rawKeys string
			// scanErr 保存读取审计键名 JSON 的失败原因。
			if scanErr := store.DB.QueryRowContext(ctx, `SELECT keys_json FROM security_audit_logs WHERE id=?`, audit.ID).Scan(&rawKeys); scanErr != nil {
				t.Fatalf("读取审计键名失败: %v", scanErr)
			}
			if strings.Contains(rawKeys, testResaleAIConfigSecret) {
				t.Fatalf("审计记录不得包含密钥值")
			}
			if baseURL != resaleAILightModelEndpoint {
				t.Fatalf("端点地址必须裁剪首尾空白: baseURL=%q", baseURL)
			}
		})
	}
}

// TestResaleAILightModelReaderRejectsInvalidUser 验证非法用户身份一律拒绝，既不回退其他用户配置也不留审计；
// 轻量层模型的引入不得放宽身份校验。
func TestResaleAILightModelReaderRejectsInvalidUser(t *testing.T) {
	// readerCase 是当前遍历的 AI 配置读取适配器及其用途语义。
	for _, readerCase := range resaleAILightModelReaderCases {
		// readerCase 保存当前子测试独占的用例副本。
		readerCase := readerCase
		// t.Run 按适配器用途拆分子测试；t 是该子测试独占的测试句柄。
		t.Run(readerCase.name, func(t *testing.T) {
			// store、cleanup 是测试数据库及其关闭函数。
			store, cleanup := newAdapterTestStore(t)
			defer cleanup()
			// ctx 是测试上下文。
			ctx := context.Background()
			// repository 是写入管理员设置用的设置适配器；轻量层也写成有值，
			// 才能证明拒绝发生在身份校验而不是「未配置」。
			repository := seedResaleAILightModelBaseSettings(t, store)
			// lightErr 保存写入轻量层模型名称的失败原因。
			if lightErr := repository.SetSystem(ctx, "ai_light_model", resaleAILightModelLightName); lightErr != nil {
				t.Fatalf("写入轻量层 AI 模型名称失败: %v", lightErr)
			}
			// reader 是待测适配器。
			reader := readerCase.build(repository)
			// invalidUserIDs 是必须被拒绝的非法用户身份，覆盖零值与负数。
			invalidUserIDs := []int64{0, -1}

			// invalidUserID 是当前待验证的非法用户身份。
			for _, invalidUserID := range invalidUserIDs {
				// baseURL、apiKey、model、readErr 保存调用结果与失败原因。
				baseURL, apiKey, model, readErr := reader.AIConfig(ctx, invalidUserID)
				if readErr == nil {
					t.Fatalf("非法用户身份必须拒绝: userID=%d got baseURL=%q model=%q keyPresent=%t", invalidUserID, baseURL, model, apiKey != "")
				}
				if baseURL != "" || apiKey != "" || model != "" {
					t.Fatalf("拒绝时不得返回任何配置: userID=%d", invalidUserID)
				}
			}
			// auditCount 保存审计表中的记录总数，用来确认非法身份没有留下任何秘密访问痕迹。
			var auditCount int
			// countErr 保存统计审计记录数的失败原因。
			if countErr := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM security_audit_logs`).Scan(&auditCount); countErr != nil {
				t.Fatalf("统计审计记录失败: %v", countErr)
			}
			if auditCount != 0 {
				t.Fatalf("非法身份不得留下审计记录，got %d", auditCount)
			}
		})
	}
}

// TestResaleAILightModelReadersUseDistinctAuditResources 验证两个读取适配器在同一组系统设置上
// 读取同一把密钥时写入的审计资源名彼此不同；共用资源名会让事后无法分辨密钥被哪个用途取用。
func TestResaleAILightModelReadersUseDistinctAuditResources(t *testing.T) {
	// store、cleanup 是测试数据库及其关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// userID 是两个适配器共用的用户主键；审计按用户查询，因此两条记录会出现在同一结果集中。
	userID := seedResaleAdapterUser(t, store, "resale-light-distinct-audit")
	// repository 是写入管理员设置用的设置适配器。
	repository := seedResaleAILightModelBaseSettings(t, store)
	// lightErr 保存写入轻量层模型名称的失败原因。
	if lightErr := repository.SetSystem(ctx, "ai_light_model", resaleAILightModelLightName); lightErr != nil {
		t.Fatalf("写入轻量层 AI 模型名称失败: %v", lightErr)
	}
	// parseReader 是选品解析的待测适配器，与上架写稿共用同一组设置与同一把密钥。
	parseReader := newResaleAILightModelParseReader(repository)
	// draftReader 是上架写稿的待测适配器；审计资源名必须与选品解析区分开。
	draftReader := newResaleAILightModelDraftReader(repository)

	// parseURL、parseKey、parseModel、parseErr 保存选品解析的调用结果与失败原因。
	parseURL, parseKey, parseModel, parseErr := parseReader.AIConfig(ctx, userID)
	if parseErr != nil {
		t.Fatalf("选品解析读取失败: %v", parseErr)
	}
	// draftURL、draftKey、draftModel、draftErr 保存上架写稿的调用结果与失败原因。
	draftURL, draftKey, draftModel, draftErr := draftReader.AIConfig(ctx, userID)
	if draftErr != nil {
		t.Fatalf("上架写稿读取失败: %v", draftErr)
	}
	if parseModel != resaleAILightModelLightName || draftModel != resaleAILightModelLightName {
		t.Fatalf("两个适配器都必须返回轻量层模型名: parse=%q draft=%q", parseModel, draftModel)
	}
	if parseURL != resaleAILightModelEndpoint || draftURL != resaleAILightModelEndpoint {
		t.Fatalf("两个适配器的端点地址口径必须一致: parse=%q draft=%q", parseURL, draftURL)
	}
	// parseKeyMatches 记录选品解析返回的密钥是否与写入的占位密钥逐字相等；失败信息只输出布尔值，禁止打印密钥明文。
	parseKeyMatches := parseKey == testResaleAIConfigSecret
	// draftKeyMatches 记录上架写稿返回的密钥是否与写入的占位密钥逐字相等；失败信息只输出布尔值，禁止打印密钥明文。
	draftKeyMatches := draftKey == testResaleAIConfigSecret
	if !parseKeyMatches || !draftKeyMatches {
		t.Fatalf("两个适配器都必须按原值返回密钥: parseKeyMatches=%t draftKeyMatches=%t", parseKeyMatches, draftKeyMatches)
	}
	// records、listErr 保存该用户的敏感访问审计记录与查询失败原因。
	records, listErr := store.SecurityAudit.ListByUser(ctx, userID, 10)
	if listErr != nil {
		t.Fatalf("读取访问审计失败: %v", listErr)
	}
	if len(records) != 2 {
		t.Fatalf("两次受控读取必须各留一条审计，got %d", len(records))
	}
	// parseResources 保存审计中归属选品解析用途的资源名。
	parseResources := make([]string, 0, len(records))
	// draftResources 保存审计中归属上架写稿用途的资源名。
	draftResources := make([]string, 0, len(records))
	// record 是当前遍历的一条审计记录。
	for _, record := range records {
		if record.Action != "settings.use" {
			t.Fatalf("审计动作必须是密钥使用: action=%q", record.Action)
		}
		if len(record.Keys) != 1 || record.Keys[0] != "ai_api_key" {
			t.Fatalf("审计只允许记录被读取的敏感键名: keys=%v", record.Keys)
		}
		switch record.Resource {
		case resaleAIAuditResource:
			parseResources = append(parseResources, record.Resource)
		case resaleAIDraftAuditResource:
			draftResources = append(draftResources, record.Resource)
		default:
			t.Fatalf("审计资源名必须是两个已知用途之一: resource=%q", record.Resource)
		}
	}
	if len(parseResources) != 1 || len(draftResources) != 1 {
		t.Fatalf("两个用途必须各留一条可区分的审计: parse=%v draft=%v", parseResources, draftResources)
	}
	if resaleAIAuditResource == resaleAIDraftAuditResource {
		t.Fatalf("两个用途的审计资源名不得相同")
	}
}

// TestResaleAILightModelReaderRejectsUnassembled 验证空指针、缺失设置仓储与未装配数据库四种状态都拒绝，
// 且不触碰数据库；轻量层读取不得给未装配实例开任何后门。
func TestResaleAILightModelReaderRejectsUnassembled(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// nilParseReader 是未构造的选品解析适配器，方法必须在空指针上安全拒绝。
	var nilParseReader *ResaleAIConfigReader
	// nilDraftReader 是未构造的上架写稿适配器，方法必须在空指针上安全拒绝。
	var nilDraftReader *ResaleAIDraftConfigReader
	// cases 是「名称、待测端口实例」组合；每个适配器都覆盖空指针、缺少设置仓储、缺少数据库入口
	// 与数据库入口未装配四种未装配状态。
	cases := []struct {
		// name 是子测试名称，说明该未装配状态的业务含义。
		name string
		// reader 是待测的 AI 配置读取端口实例。
		reader AIConfigReader
	}{
		{name: "空指针选品解析适配器", reader: nilParseReader},
		{name: "空指针上架写稿适配器", reader: nilDraftReader},
		{name: "选品解析缺少设置仓储", reader: NewResaleAIConfigReader(nil)},
		{name: "上架写稿缺少设置仓储", reader: NewResaleAIDraftConfigReader(nil)},
		{name: "选品解析缺少数据库入口", reader: NewResaleAIConfigReader(NewSettingsRepository(nil))},
		{name: "上架写稿缺少数据库入口", reader: NewResaleAIDraftConfigReader(NewSettingsRepository(nil))},
		{name: "选品解析数据库入口未装配", reader: NewResaleAIConfigReader(NewSettingsRepository(&db.Store{}))},
		{name: "上架写稿数据库入口未装配", reader: NewResaleAIDraftConfigReader(NewSettingsRepository(&db.Store{}))},
	}
	// testCase 是当前遍历的未装配组合。
	for _, testCase := range cases {
		// testCase 保存当前子测试独占的用例副本。
		testCase := testCase
		// t.Run 按未装配状态拆分子测试；t 是该子测试独占的测试句柄。
		t.Run(testCase.name, func(t *testing.T) {
			// baseURL、apiKey、model、readErr 保存调用结果与失败原因。
			baseURL, apiKey, model, readErr := testCase.reader.AIConfig(ctx, 1)
			if readErr == nil {
				t.Fatalf("未装配必须拒绝，got baseURL=%q model=%q keyPresent=%t", baseURL, model, apiKey != "")
			}
			if baseURL != "" || apiKey != "" || model != "" {
				t.Fatalf("拒绝时不得返回任何配置")
			}
		})
	}
}
