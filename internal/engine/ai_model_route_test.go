// ai_model_route_test.go 覆盖 AI 轻量层模型路由的层选择、失败边界与记账不变量。
//
// 验证口径：requestAICompletion 内部用 prepareAIUserMessage 得到的模型名写入请求体的 model 字段，
// 因此断言本地模型服务收到的请求体 model，就是验证层路由是否真实生效的唯一可靠方式。
package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"xianyu-go/internal/db"
)

// routedIntentResponseBody 是本地模型服务按意图提取契约返回的合法应答：判定为砍价、无明确出价、
// 无成交承诺。该组合与确定性正则复核结论一致，因此不会被回退成降级结果。
const routedIntentResponseBody = `{"choices":[{"message":{"role":"assistant","content":"{\"intent\":\"bargain\",\"offer_yuan\":0,\"commitment\":\"none\"}"}}]}`

// routedHeavyReplyResponseBody 是本地模型服务返回的普通议价话术：正文带一个合法的结构化报价标记，
// 使关闭三段式议价开关后的主回复路径能完整走完并产出非空回复。
const routedHeavyReplyResponseBody = `{"choices":[{"message":{"role":"assistant","content":"可以，95 元成交。 [[AUTO_PRICE:95.00]]"}}]}`

// routedSettingsTableSQL 重建不带非空约束的系统设置表；只有去掉非空约束才能写入用于触发读取失败的空值行。
const routedSettingsTableSQL = `CREATE TABLE system_settings (key TEXT PRIMARY KEY, value TEXT, description TEXT, updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP)`

// routedUsageCountSQL 统计该账号在用量账本中的记录行数。
const routedUsageCountSQL = `SELECT COUNT(*) FROM ai_usage_records WHERE cookie_id='cid'`

// routedUsageDetailSQL 读取该账号用量账本记录的任务类型、模型名与状态三列。
const routedUsageDetailSQL = `SELECT task_type, model, status FROM ai_usage_records WHERE cookie_id='cid'`

// routedProbe 记录本地模型服务收到的每个请求体与调用次数。
// 记录发生在模型服务的处理协程、断言发生在测试协程，因此所有字段一律由 mu 保护；
// 读取方必须经 record 之外的加锁快照方法取值，不允许直接读字段。
type routedProbe struct {
	// mu 保护 bodies 与 calls；本类型只以指针形式传递，不允许按值复制。
	mu sync.Mutex
	// bodies 按到达顺序保存每次请求解码后的正文；其中的模型名字段用于验证层路由是否生效。
	bodies []map[string]any
	// calls 记录模型服务实际收到的请求次数，用于证明重型层模型没有被额外调用。
	calls int
}

// record 记录一次到达模型服务的请求体与调用次数。
// body 是本次请求解码后的正文。
func (p *routedProbe) record(body map[string]any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.bodies = append(p.bodies, body)
	p.calls++
}

// snapshot 返回当前已收到的请求次数与每次请求实际生效的模型名。
// 返回值依次是调用次数与按到达顺序排列的模型名切片；切片是调用方独占的副本。
func (p *routedProbe) snapshot() (int, []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	// models 按到达顺序保存每次请求体里的模型名；缺失时为空串。
	models := make([]string, 0, len(p.bodies))
	// body 是当前遍历到的请求正文。
	for _, body := range p.bodies {
		// model 是该次请求实际生效的模型名；类型不符时按空串处理，由调用方断言失败。
		model, _ := body["model"].(string)
		models = append(models, model)
	}
	return p.calls, models
}

// lightRouteFixture 是一次层路由测试所需的回复器、上下文与探针。
type lightRouteFixture struct {
	// replier 是绑定测试数据库的 AI 回复器。
	replier *AIReplierImpl
	// ctx 是本次测试共用的取消边界。
	ctx context.Context
	// probe 记录本地模型服务收到的请求体与调用次数。
	probe *routedProbe
}

// newRoutedProbeServer 启动一个捕获请求体并按固定状态码与正文应答的本地模型服务。
// t 是当前测试；status 是应答的 HTTP 状态码；body 是应答正文；返回值是服务实例与探针。
func newRoutedProbeServer(t *testing.T, status int, body string) (*httptest.Server, *routedProbe) {
	t.Helper()
	// probe 是记录请求体与调用次数的探针实例。
	probe := &routedProbe{}
	// server 是捕获请求体的本地模型服务。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// captured 是本次请求解码后的正文。
		captured := map[string]any{}
		// decodeErr 保存解析本次请求正文失败的原因；解析失败必须显式报错，否则模型名断言会读到空值而假通过。
		if decodeErr := json.NewDecoder(r.Body).Decode(&captured); decodeErr != nil {
			t.Errorf("解析模型请求正文失败: %v", decodeErr)
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		probe.record(captured)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		// _, _ 忽略写入失败：固定正文必然可写。
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server, probe
}

// newLightRouteFixture 搭建开启三段式议价的测试账号，并把模型服务地址指向按给定形态应答的探针。
// t 是当前测试；status 与 body 分别是探针应答的 HTTP 状态码与正文；返回值是完整夹具。
// 夹具刻意不在此读取连接配置：测试需要先写入各自的轻/重型层设置，再读取真正生效的配置。
func newLightRouteFixture(t *testing.T, status int, body string) lightRouteFixture {
	t.Helper()
	// server、probe 是捕获请求体的本地模型服务及其探针。
	server, probe := newRoutedProbeServer(t, status, body)
	// replier、ctx 是已开启三段式议价且模型服务指向探针的回复器与上下文。
	replier, ctx := setupIntentReplier(t, server.URL, nil)
	return lightRouteFixture{replier: replier, ctx: ctx, probe: probe}
}

// load 读取当前生效的模型连接配置与账号 AI 议价配置；任一读取失败直接终止测试。
// t 是当前测试；返回值依次是模型连接配置与账号 AI 议价配置。
func (f lightRouteFixture) load(t *testing.T) (*globalAIConfig, *db.AIReplySettings) {
	t.Helper()
	// aiCfg、configErr 分别是模型连接配置与读取失败原因。
	aiCfg, configErr := f.replier.globalAIConfig(f.ctx)
	if configErr != nil {
		t.Fatalf("读取模型连接配置失败: %v", configErr)
	}
	// cfg、replyErr 分别是账号 AI 议价配置与读取失败原因。
	cfg, replyErr := f.replier.store.AIReply.Get(f.ctx, "cid")
	if replyErr != nil {
		t.Fatalf("读取账号 AI 议价配置失败: %v", replyErr)
	}
	return aiCfg, cfg
}

// requireSingleModel 断言探针恰好收到一次请求，且该请求体里的模型名等于期望值。
// t 是当前测试；probe 是本地模型服务探针；want 是期望生效的模型名；scene 是断言场景说明。
func requireSingleModel(t *testing.T, probe *routedProbe, want, scene string) {
	t.Helper()
	// calls、models 分别是探针快照里的调用次数与每次请求实际生效的模型名。
	calls, models := probe.snapshot()
	if calls != 1 || len(models) != 1 {
		t.Fatalf("%s：模型服务应恰好收到一次请求，实际 %d 次", scene, calls)
	}
	if models[0] != want {
		t.Fatalf("%s：请求模型名不符: got=%q want=%q", scene, models[0], want)
	}
}

// requireNoModelCall 断言探针一次请求都没有收到。
// t 是当前测试；probe 是本地模型服务探针；scene 是断言场景说明。
func requireNoModelCall(t *testing.T, probe *routedProbe, scene string) {
	t.Helper()
	// calls、models 分别是探针快照里的调用次数与每次请求实际生效的模型名。
	calls, models := probe.snapshot()
	if calls != 0 || len(models) != 0 {
		t.Fatalf("%s：不得发出任何模型请求: calls=%d models=%v", scene, calls, models)
	}
}

// breakLightModelSettingRead 把轻量层设置行改写为读取必然失败的空值形态。
// 原表 value 列带非空约束，无法直接写入空值，因此先删表再重建去掉约束，最后只写入一条空值行。
// t 是当前测试；fixture 提供数据库连接与上下文。
func breakLightModelSettingRead(t *testing.T, fixture lightRouteFixture) {
	t.Helper()
	// dropErr 保存删除原系统设置表的失败原因。
	if _, dropErr := fixture.replier.store.DB.ExecContext(fixture.ctx, `DROP TABLE system_settings`); dropErr != nil {
		t.Fatalf("删除原系统设置表失败: %v", dropErr)
	}
	// createErr 保存重建系统设置表的失败原因。
	if _, createErr := fixture.replier.store.DB.ExecContext(fixture.ctx, routedSettingsTableSQL); createErr != nil {
		t.Fatalf("重建系统设置表失败: %v", createErr)
	}
	// insertErr 保存写入空值轻量层设置行的失败原因。
	if _, insertErr := fixture.replier.store.DB.ExecContext(fixture.ctx, `INSERT INTO system_settings (key, value) VALUES (?, NULL)`, lightModelSettingKey); insertErr != nil {
		t.Fatalf("写入空值轻量层设置行失败: %v", insertErr)
	}
}

// TestLightModelRouteUsesConfiguredLightModel 验证轻量层命中：意图提取请求体里的模型名必须等于
// ai_light_model，而不是重型层 ai_model。
func TestLightModelRouteUsesConfiguredLightModel(t *testing.T) {
	// fixture 是开启三段式议价、探针返回合法意图应答的测试夹具。
	fixture := newLightRouteFixture(t, http.StatusOK, routedIntentResponseBody)
	// heavyErr 保存写入重型层模型名时的失败原因；重型层刻意取不同值以便识别误路由。
	if heavyErr := fixture.replier.store.Settings.Set(fixture.ctx, "ai_model", "qwen-max"); heavyErr != nil {
		t.Fatalf("写入重型层模型名失败: %v", heavyErr)
	}
	// lightErr 保存写入轻量层模型名时的失败原因。
	if lightErr := fixture.replier.store.Settings.Set(fixture.ctx, lightModelSettingKey, "qwen-turbo"); lightErr != nil {
		t.Fatalf("写入轻量层模型名失败: %v", lightErr)
	}
	// aiCfg、cfg 分别是当前生效的模型连接配置与账号 AI 议价配置。
	aiCfg, cfg := fixture.load(t)

	// result 是意图提取结果；模型解析成功且通过正则复核时不得标记为降级。
	result := fixture.replier.extractBuyerIntent(fixture.ctx, chatMsg("能便宜点吗", "item-i", "chat-light"), aiCfg, cfg, 0)
	if result.Degraded {
		t.Fatalf("轻量层调用成功不得标记为降级: %+v", result)
	}
	requireSingleModel(t, fixture.probe, "qwen-turbo", "轻量层命中")
}

// TestLightModelRouteFallsBackToHeavyModelWhenUnconfigured 验证读空即回退：ai_light_model 键不存在
// 或值为纯空白时，意图提取请求使用重型层模型名；重型层本身未配置时回退到默认模型名。
func TestLightModelRouteFallsBackToHeavyModelWhenUnconfigured(t *testing.T) {
	// cases 每项描述一种「轻量层未生效」的设置形态与期望生效的模型名。
	cases := []struct {
		// name 是子用例说明。
		name string
		// lightValue 是要写入 ai_light_model 的文本；空串表示不写入该键，使其表现为键不存在。
		lightValue string
		// dropHeavyModel 表示是否删除 ai_model 行，使重型层回退默认模型名。
		dropHeavyModel bool
		// wantModel 是期望请求体里的模型名。
		wantModel string
	}{
		{"轻量层键不存在", "", false, "qwen-max"},
		{"轻量层值为纯空白", "   ", false, "qwen-max"},
		{"重型层未配置时回退默认模型", "", true, defaultAIModel},
	}
	// tc 是当前遍历到的回退形态。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// fixture 是开启三段式议价、探针返回合法意图应答的测试夹具。
			fixture := newLightRouteFixture(t, http.StatusOK, routedIntentResponseBody)
			// heavyErr 保存写入重型层模型名时的失败原因。
			if heavyErr := fixture.replier.store.Settings.Set(fixture.ctx, "ai_model", "qwen-max"); heavyErr != nil {
				t.Fatalf("写入重型层模型名失败: %v", heavyErr)
			}
			if tc.dropHeavyModel {
				// dropErr 保存删除重型层模型名设置行的失败原因。
				if _, dropErr := fixture.replier.store.DB.ExecContext(fixture.ctx, `DELETE FROM system_settings WHERE key='ai_model'`); dropErr != nil {
					t.Fatalf("删除重型层模型名设置行失败: %v", dropErr)
				}
			}
			if tc.lightValue != "" {
				// lightErr 保存写入轻量层模型名时的失败原因。
				if lightErr := fixture.replier.store.Settings.Set(fixture.ctx, lightModelSettingKey, tc.lightValue); lightErr != nil {
					t.Fatalf("写入轻量层模型名失败: %v", lightErr)
				}
			}
			// aiCfg、cfg 分别是当前生效的模型连接配置与账号 AI 议价配置。
			aiCfg, cfg := fixture.load(t)

			// result 是回退重型层后的意图提取结果；调用成功时同样不得标记为降级。
			result := fixture.replier.extractBuyerIntent(fixture.ctx, chatMsg("能便宜点吗", "item-i", "chat-fallback"), aiCfg, cfg, 0)
			if result.Degraded {
				t.Fatalf("回退重型层后调用成功不得标记为降级: %+v", result)
			}
			requireSingleModel(t, fixture.probe, tc.wantModel, tc.name)
		})
	}
}

// TestLightModelRouteFailureNeverFallsBackToHeavyModel 验证轻量层已配置但不可用时确定性回退：
// 结果必须是降级结果，且重型层模型不得被调用——探针只收到一次轻量模型请求。
func TestLightModelRouteFailureNeverFallsBackToHeavyModel(t *testing.T) {
	// cases 每项描述一种轻量层不可用形态及其应答。
	cases := []struct {
		// name 是子用例说明。
		name string
		// status 是探针应答的 HTTP 状态码。
		status int
		// body 是探针应答正文。
		body string
	}{
		{"模型服务返回错误状态", http.StatusInternalServerError, `{"error":{"message":"light model unavailable"}}`},
		{"模型服务返回空 choices", http.StatusOK, `{"choices":[]}`},
	}
	// tc 是当前遍历到的不可用形态。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// fixture 是开启三段式议价、探针按当前形态应答的测试夹具。
			fixture := newLightRouteFixture(t, tc.status, tc.body)
			// heavyErr 保存写入重型层模型名时的失败原因；重型层刻意与轻量层不同以便识别误回退。
			if heavyErr := fixture.replier.store.Settings.Set(fixture.ctx, "ai_model", "qwen-max"); heavyErr != nil {
				t.Fatalf("写入重型层模型名失败: %v", heavyErr)
			}
			// lightErr 保存写入轻量层模型名时的失败原因。
			if lightErr := fixture.replier.store.Settings.Set(fixture.ctx, lightModelSettingKey, "qwen-turbo"); lightErr != nil {
				t.Fatalf("写入轻量层模型名失败: %v", lightErr)
			}
			// aiCfg、cfg 分别是当前生效的模型连接配置与账号 AI 议价配置。
			aiCfg, cfg := fixture.load(t)

			// result 是轻量层不可用时的意图提取结果；必须确定性回退而不是改用重型模型。
			result := fixture.replier.extractBuyerIntent(fixture.ctx, chatMsg("能便宜点吗", "item-i", "chat-light-fail"), aiCfg, cfg, 0)
			if !result.Degraded || result.Intent != intentBargain {
				t.Fatalf("轻量层不可用必须确定性回退: %+v", result)
			}
			requireSingleModel(t, fixture.probe, "qwen-turbo", tc.name)
		})
	}
}

// TestLightModelOverrideReadFailureDegradesWithoutModelCall 验证读取轻量层设置失败时直接确定性回退：
// 不得静默改用重型模型，探针必须零请求。
func TestLightModelOverrideReadFailureDegradesWithoutModelCall(t *testing.T) {
	// fixture 是开启三段式议价、探针返回合法意图应答的测试夹具。
	fixture := newLightRouteFixture(t, http.StatusOK, routedIntentResponseBody)
	// lightErr 保存写入轻量层模型名时的失败原因；先把配置写全，证明读取失败路径与「未配置」无关。
	if lightErr := fixture.replier.store.Settings.Set(fixture.ctx, lightModelSettingKey, "qwen-turbo"); lightErr != nil {
		t.Fatalf("写入轻量层模型名失败: %v", lightErr)
	}
	// aiCfg、cfg 分别是当前生效的模型连接配置与账号 AI 议价配置；必须先于破坏设置表之前读取。
	aiCfg, cfg := fixture.load(t)
	breakLightModelSettingRead(t, fixture)

	// result 是读取轻量层设置失败时的意图提取结果；必须是降级结果且零模型请求。
	result := fixture.replier.extractBuyerIntent(fixture.ctx, chatMsg("能便宜点吗", "item-i", "chat-read-fail"), aiCfg, cfg, 0)
	if !result.Degraded || result.Intent != intentBargain {
		t.Fatalf("读取轻量层设置失败必须确定性回退: %+v", result)
	}
	requireNoModelCall(t, fixture.probe, "读取轻量层设置失败")
}

// TestHeavyReplyPathKeepsHeavyModelWithLightModelConfigured 验证重型用途仍走原路径：三段式议价开关关闭时，
// 即使配置了轻量层模型，主回复请求的模型名仍必须是重型层 ai_model，且只有一次模型调用。
func TestHeavyReplyPathKeepsHeavyModelWithLightModelConfigured(t *testing.T) {
	// fixture 是开启三段式议价、探针返回普通议价话术的测试夹具。
	fixture := newLightRouteFixture(t, http.StatusOK, routedHeavyReplyResponseBody)
	// switchErr 保存关闭三段式议价开关时的失败原因；关闭后主回复不再执行意图提取。
	if switchErr := fixture.replier.store.Settings.Set(fixture.ctx, bargainStrategySettingKey, "0"); switchErr != nil {
		t.Fatalf("关闭三段式议价开关失败: %v", switchErr)
	}
	// heavyErr 保存写入重型层模型名时的失败原因。
	if heavyErr := fixture.replier.store.Settings.Set(fixture.ctx, "ai_model", "qwen-max"); heavyErr != nil {
		t.Fatalf("写入重型层模型名失败: %v", heavyErr)
	}
	// lightErr 保存写入轻量层模型名时的失败原因；重型用途不得被它带偏。
	if lightErr := fixture.replier.store.Settings.Set(fixture.ctx, lightModelSettingKey, "qwen-turbo"); lightErr != nil {
		t.Fatalf("写入轻量层模型名失败: %v", lightErr)
	}

	// result、replyErr 是关闭开关后的主回复结果与失败原因。
	result, replyErr := fixture.replier.Reply(fixture.ctx, chatMsg("能便宜点吗", "item-i", "chat-heavy"))
	if replyErr != nil || result == nil {
		t.Fatalf("重型用途主回复失败: result=%+v err=%v", result, replyErr)
	}
	requireSingleModel(t, fixture.probe, "qwen-max", "重型用途")
}

// TestRoutedIntentCallStillRecordsUsageAndConsumesBudget 验证路由调用不绕过记账与预算：意图提取经路由发出后，
// 用量账本恰好留下一条任务类型为 intent、模型名为轻量层的成功记录，且会话级预算恰好消耗一次并完成结算。
func TestRoutedIntentCallStillRecordsUsageAndConsumesBudget(t *testing.T) {
	// fixture 是开启三段式议价、探针返回合法意图应答的测试夹具。
	fixture := newLightRouteFixture(t, http.StatusOK, routedIntentResponseBody)
	// lightErr 保存写入轻量层模型名时的失败原因。
	if lightErr := fixture.replier.store.Settings.Set(fixture.ctx, lightModelSettingKey, "qwen-turbo"); lightErr != nil {
		t.Fatalf("写入轻量层模型名失败: %v", lightErr)
	}
	// budgetErr 保存写入会话级调用上限时的失败原因；只有设置上限后预算钩子才会生效。
	if _, budgetErr := fixture.replier.store.DB.ExecContext(fixture.ctx, `UPDATE ai_reply_settings SET max_calls_per_chat=1 WHERE cookie_id='cid'`); budgetErr != nil {
		t.Fatalf("写入会话级调用上限失败: %v", budgetErr)
	}
	// aiCfg、cfg 分别是当前生效的模型连接配置与账号 AI 议价配置；预算上限必须在此之前落库才会被钩子读到。
	aiCfg, cfg := fixture.load(t)

	// message 是本次意图提取使用的买家消息。
	message := chatMsg("能便宜点吗", "item-i", "chat-usage")
	// result 是意图提取结果；路由调用成功不得标记为降级。
	result := fixture.replier.extractBuyerIntent(fixture.ctx, message, aiCfg, cfg, 0)
	if result.Degraded {
		t.Fatalf("路由调用成功不得标记为降级: %+v", result)
	}
	requireSingleModel(t, fixture.probe, "qwen-turbo", "路由调用记账")

	// rowCount 是该账号在用量账本中的记录行数。
	var rowCount int
	// countErr 保存统计账本行数时的数据库错误。
	if countErr := fixture.replier.store.DB.QueryRowContext(fixture.ctx, routedUsageCountSQL).Scan(&rowCount); countErr != nil {
		t.Fatalf("统计用量账本行数失败: %v", countErr)
	}
	if rowCount != 1 {
		t.Fatalf("路由调用必须恰好留下一条用量记录: rows=%d", rowCount)
	}
	// taskType、modelName、status 是该条记录的任务类型、模型名与状态。
	var taskType, modelName, status string
	// detailErr 保存读取该条记录明细时的数据库错误。
	if detailErr := fixture.replier.store.DB.QueryRowContext(fixture.ctx, routedUsageDetailSQL).Scan(&taskType, &modelName, &status); detailErr != nil {
		t.Fatalf("读取用量账本明细失败: %v", detailErr)
	}
	if taskType != aiTaskTypeIntent || modelName != "qwen-turbo" || status != "success" {
		t.Fatalf("路由调用必须记为 intent 且模型名为轻量层: task=%q model=%q status=%q", taskType, modelName, status)
	}

	// chatScope、messageScope 是本次消息归属的会话与消息预算作用域。
	chatScope, messageScope := aiBudgetScopes("cid", message)
	// counters、counterErr 分别是预算计数快照与查询失败原因。
	counters, counterErr := fixture.replier.store.AIBudget.Counters(fixture.ctx, "cid", []db.AIBudgetScope{chatScope, messageScope})
	if counterErr != nil {
		t.Fatalf("查询预算计数失败: %v", counterErr)
	}
	// chatCounter 是会话作用域的预算计数；路由调用不得绕过预留与结算。
	chatCounter := counters[db.AIBudgetScopeChat]
	if chatCounter.Calls != 1 || chatCounter.ReservedMS != 0 {
		t.Fatalf("路由调用必须消耗一次会话预算并完成结算: %+v", chatCounter)
	}
}

// TestResolveLightModelRouteKeepsVisionLayer 验证层路由纯函数：轻量层为空时文本层逐字等于重型层模型名，
// 非空时覆盖为轻量层模型名；视觉层始终沿用连接配置里的视觉模型名，不受轻量层影响，且不得改写原配置。
func TestResolveLightModelRouteKeepsVisionLayer(t *testing.T) {
	// cases 每项描述一组重型层与视觉层配置、一个轻量层输入与期望的文本层模型名。
	cases := []struct {
		// name 是子用例说明。
		name string
		// heavyModel 是连接配置里的重型层模型名。
		heavyModel string
		// visionModel 是连接配置里的视觉层模型名。
		visionModel string
		// lightModel 是轻量层输入；空串表示未配置轻量层。
		lightModel string
		// wantText 是期望生效的文本层模型名。
		wantText string
	}{
		{"轻量层未配置且视觉层为空", "qwen-max", "", "", "qwen-max"},
		{"轻量层未配置且视觉层非空", "qwen-max", "qwen-vl-max", "", "qwen-max"},
		{"轻量层已配置且视觉层为空", "qwen-max", "", "qwen-turbo", "qwen-turbo"},
		{"轻量层已配置且视觉层非空", "qwen-max", "qwen-vl-max", "qwen-turbo", "qwen-turbo"},
	}
	// tc 是当前遍历到的层路由用例。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// aiCfg 是本次合成的模型连接配置；密钥与地址与层路由无关，取占位值即可。
			aiCfg := &globalAIConfig{APIKey: "sk-test", BaseURL: "https://ai.example.test/v1", Model: tc.heavyModel, VisionModel: tc.visionModel}
			// route 是按「读空即回退」合成出的本次调用路由。
			route := resolveLightModelRoute(aiCfg, tc.lightModel)
			if route.textModel != tc.wantText {
				t.Fatalf("文本层模型名不符: got=%q want=%q", route.textModel, tc.wantText)
			}
			// wantVision 是期望的视觉层模型名；它必须始终等于连接配置里的视觉层模型名。
			wantVision := tc.visionModel
			if route.visionModel != wantVision {
				t.Fatalf("视觉层模型名必须不受轻量层影响: got=%q want=%q", route.visionModel, wantVision)
			}
			// 原配置不得被纯函数改写，否则同一连接配置的后续调用会被上一次路由污染。
			if aiCfg.Model != tc.heavyModel || aiCfg.VisionModel != tc.visionModel {
				t.Fatalf("层路由不得改写调用方持有的连接配置: model=%q vision=%q", aiCfg.Model, aiCfg.VisionModel)
			}
		})
	}
}

// TestRequestAICompletionRoutedRejectsNilConfig 验证连接配置缺失时的守卫：aiCfg 为 nil 时必须立即返回
// 失败原因，且不得发出任何模型请求。
func TestRequestAICompletionRoutedRejectsNilConfig(t *testing.T) {
	// fixture 是开启三段式议价、探针返回合法意图应答的测试夹具。
	fixture := newLightRouteFixture(t, http.StatusOK, routedIntentResponseBody)
	// route 是本次调用的层选择；即使路由完整，连接配置缺失也必须先被守卫拦截。
	route := aiModelRoute{textModel: "qwen-turbo", visionModel: "qwen-vl-max"}
	// message 是本次调用使用的买家消息。
	message := chatMsg("能便宜点吗", "item-i", "chat-nil-config")

	// resp、callErr 是连接配置缺失时的模型调用结果与失败原因。
	resp, callErr := fixture.replier.requestAICompletionRouted(fixture.ctx, message, nil, route, nil, "", 0, nil, aiTaskTypeIntent, true)
	if callErr == nil {
		t.Fatalf("连接配置缺失必须返回失败原因: resp=%+v", resp)
	}
	if resp != nil {
		t.Fatalf("连接配置缺失时不得返回模型响应: %+v", resp)
	}
	requireNoModelCall(t, fixture.probe, "连接配置缺失")
}
