package server

import (
	readinessapp "xianyu-go/internal/application/readiness"
)

// readinessCheckItem 是一项开卖就绪自检结论的响应 DTO。
//
// 字段名与 api/openapi.yaml 的 ReadinessCheckItem 逐字对应；status 只会是应用层四个状态常量之一，
// 契约外取值在转换阶段被收敛成 not_run，因此前端按枚举渲染时不会读到未知状态。
// Detail 的唯一来源是应用层固定中文结论，本层不做加工，也不追加任何配置、渠道或凭证信息。
type readinessCheckItem struct {
	// Key 是稳定的检查项标识；显式动作端点与前端展示都靠它把结论对应回具体检查项。
	Key string `json:"key"`
	// Title 是可直接展示的中文检查项名称，本层不重新拼接任何展示文案。
	Title string `json:"title"`
	// Group 是中文分组名称，只影响展示归类，不参与就绪判定。
	Group string `json:"group"`
	// Status 是检查结论，取值只会是 pass、warn、fail 或 not_run 之一。
	Status string `json:"status"`
	// Blocking 为真且 Status 为 fail 时阻塞开卖；warn 与 not_run 永不阻塞。
	Blocking bool `json:"blocking"`
	// Detail 是中文结论说明；来源只有应用层固定文案，不含凭证、渠道配置与上游原始报错。
	Detail string `json:"detail"`
	// ActionKey 是触发该项深度检测的动作键；无需显式动作时为空串，前端据此决定是否展示触发按钮。
	ActionKey string `json:"action_key"`
}

// readinessSnapshotResponse 是开卖就绪自检快照的响应 DTO。
//
// 读取快照不重跑任何检查：零平台请求、零 AI token、零外部副作用，因此打开面板不会消耗预算，
// 也不会真实发出通知。三个计数与 checks 由应用层一次聚合给出，本层只做形状转换，绝不重算：
// 传输层重算会让快照读数与应用层判定在边界情况下分叉。
type readinessSnapshotResponse struct {
	// GeneratedAt 是快照生成时间，单位为 Unix 秒；前端展示时负责格式化为本地时间。
	GeneratedAt int64 `json:"generated_at"`
	// Ready 表示是否已具备开卖条件；只要存在 blocking 且 status 为 fail 的项就为假。
	Ready bool `json:"ready"`
	// BlockingCount 是阻塞开卖的检查项个数，即 blocking 且 status 为 fail 的项数。
	BlockingCount int `json:"blocking_count"`
	// WarningCount 是 status 为 warn 的检查项个数，即存在隐患但不阻塞开卖的项数。
	WarningCount int `json:"warning_count"`
	// NotRunCount 是 status 为 not_run 的检查项个数，即尚未执行且只能由显式动作触发的项数。
	NotRunCount int `json:"not_run_count"`
	// Checks 是按固定顺序排列的十七项结论；空值必须序列化为空数组而不是 null。
	Checks []readinessCheckItem `json:"checks"`
	// CategorySuggestions 是主营品类预填建议，只来自本地聚合，不得当作事实；空值必须序列化为空数组。
	CategorySuggestions []string `json:"category_suggestions"`
}

// readinessCheckRunRequest 是显式深度检测的请求 DTO。
//
// keys 只接受三个已登记的动作键；空数组或含未登记取值一律由应用层整体拒绝且不执行任何检查，
// 因为深度检测会真实消耗 AI token 或真实发出通知，不能因为参数错误就留下半程副作用。
type readinessCheckRunRequest struct {
	// Keys 是本次待执行的动作键；去重与合法性判定全部在应用层完成，本层原样透传。
	Keys []string `json:"keys"`
}

// readinessCheckRunResponse 是一次显式深度检测的结果响应 DTO。
//
// 单项失败只写进该项 status，不把已跑出的结果整体翻成错误状态：自检的价值就是把失败呈现出来，
// 丢掉已得结果会让使用者无从判断哪些项已经跑过。
type readinessCheckRunResponse struct {
	// RanAt 是本次执行时间，单位为 Unix 秒；它与快照的 generated_at 是两个独立时刻。
	RanAt int64 `json:"ran_at"`
	// Checks 是本次实际执行的检查项结论，顺序与请求去重后的动作键顺序一致；空值必须序列化为空数组。
	Checks []readinessCheckItem `json:"checks"`
}

// readinessDraftRequest 是按主营品类草拟店铺话术的请求 DTO。
//
// cookie_id 定位账号级配置归属（关键词、默认回复、店铺规则），发货模板是用户级，因此同样按该账号归属的用户写入。
// 两个字段都刻意不由本层填默认值：主营品类在全仓不存在账号级字段，必须由使用者输入。
type readinessDraftRequest struct {
	// CookieID 是账号标识；必须属于当前登录用户，归属校验在调用应用层之前完成。
	CookieID string `json:"cookie_id"`
	// Category 是主营品类文本；本地聚合只能作预填，空白值一律按参数无效处理且零模型调用。
	Category string `json:"category"`
}

// readinessDraftKeyword 是一条草拟关键词回复建议的响应 DTO。
//
// 关键词写入只能追加，因此本建议不会覆盖任何已有规则；重复追加会产生重复规则这一点由 notices 声明。
type readinessDraftKeyword struct {
	// Keyword 是触发关键词；应用层已丢弃空白条目，本层不再二次过滤。
	Keyword string `json:"keyword"`
	// Reply 是建议回复内容；它只是建议，写入与否由使用者逐条勾选决定。
	Reply string `json:"reply"`
}

// readinessDraftDeliveryTemplate 是一套草拟发货模板建议的响应 DTO。
//
// 发货模板是用户级归属，写入会落到当前登录用户名下而不是只属于本次草拟所选的账号，
// 因此前端必须把 notices 里的对应声明原样展示。
type readinessDraftDeliveryTemplate struct {
	// Name 是模板名称；应用层已丢弃名称为空的模板，本层不再二次过滤。
	Name string `json:"name"`
	// Messages 是按顺序发送的消息内容；顺序必须原样保留，空值必须序列化为空数组。
	Messages []string `json:"messages"`
}

// readinessDraftResponse 是草拟结果的响应 DTO。
//
// 本响应只返回建议，绝不写入任何配置。默认回复与店铺规则的写入语义是整行覆盖，会冲掉同行其它字段，
// 因此响应同时给出当前已配置内容，供前端展示对比并强制显式确认。
// 两个 existing_* 字段承载的是使用者自己账号上的既有话术正文，属于该用户的配置事实，
// 只允许出现在本响应体里，禁止进入日志、通知与任何错误文案。
type readinessDraftResponse struct {
	// Category 是本次草拟使用的主营品类；它是应用层归一后的文本，与请求里的原始输入可能只在首尾空白上不同。
	Category string `json:"category"`
	// Keywords 是草拟的关键词回复建议；空值必须序列化为空数组而不是 null。
	Keywords []readinessDraftKeyword `json:"keywords"`
	// DefaultReply 是草拟的默认回复内容；写入是覆盖语义，前端必须按 notices 要求显式确认。
	DefaultReply string `json:"default_reply"`
	// ExistingDefaultReply 是当前已配置的默认回复，未配置时为空串；非空时前端必须强制显式确认覆盖。
	ExistingDefaultReply string `json:"existing_default_reply"`
	// DeliveryTemplates 是草拟的发货模板建议；空值必须序列化为空数组。
	DeliveryTemplates []readinessDraftDeliveryTemplate `json:"delivery_templates"`
	// ShopRules 是草拟的店铺规则内容，对应 AI 回复设置里的自定义提示词。
	ShopRules string `json:"shop_rules"`
	// ExistingShopRules 是当前已配置的店铺规则，未配置时为空串；写入是整行覆盖，非空时前端必须强制显式确认。
	ExistingShopRules string `json:"existing_shop_rules"`
	// Notices 是必须展示给使用者的中文声明；空值必须序列化为空数组。
	Notices []string `json:"notices"`
}

// normalizeReadinessStatus 把应用层给出的检查状态收敛到契约枚举内。
// status 是应用层产出的原始状态文本；返回值一定是应用层四个状态常量之一。
// 应用层只会产出这四个取值，本函数是传输层的防御性收口：未登记取值既不能声称通过也不能声称阻塞开卖，
// not_run 是唯一既不谎报通过也不误判阻塞的取值。
func normalizeReadinessStatus(status string) string {
	switch status {
	case readinessapp.StatusPass, readinessapp.StatusWarn, readinessapp.StatusFail, readinessapp.StatusNotRun:
		return status
	default:
		return readinessapp.StatusNotRun
	}
}

// newReadinessCheckItem 把一项应用层自检结论转换为响应 DTO。
// check 是应用层结论；返回值是可直接序列化的单项 DTO，其中 status 已经过枚举收敛。
func newReadinessCheckItem(check readinessapp.CheckItem) readinessCheckItem {
	// item 是单项结论的响应 DTO；逐字段赋值而不做键值字面量聚合，是为了让每个字段的来源都能一眼对上应用层模型。
	var item readinessCheckItem
	item.Key = check.Key
	item.Title = check.Title
	item.Group = check.Group
	item.Status = normalizeReadinessStatus(check.Status)
	item.Blocking = check.Blocking
	item.Detail = check.Detail
	item.ActionKey = check.ActionKey
	return item
}

// newReadinessCheckItems 把应用层结论切片转换为响应 DTO 切片。
// checks 是应用层给出的结论，顺序必须原样保留；返回值一定是非 nil 切片，空结果序列化为空数组而不是 null。
func newReadinessCheckItems(checks []readinessapp.CheckItem) []readinessCheckItem {
	// items 保存转换后的结论，容量按输入长度预留，避免在固定十七项之外产生无谓扩容。
	items := make([]readinessCheckItem, 0, len(checks))
	// check 是当前正在转换的应用层结论。
	for _, check := range checks {
		items = append(items, newReadinessCheckItem(check))
	}
	return items
}

// newReadinessSnapshotResponse 把应用层自检快照转换为响应 DTO。
// snapshot 是应用层快照；返回值是可直接序列化的快照响应，其中两个数组字段一定非 nil。
func newReadinessSnapshotResponse(snapshot readinessapp.Snapshot) readinessSnapshotResponse {
	// response 是快照响应 DTO；三个计数直接取应用层聚合结果，本层不重新统计。
	var response readinessSnapshotResponse
	response.GeneratedAt = snapshot.GeneratedAtUnix
	response.Ready = snapshot.Ready
	response.BlockingCount = snapshot.BlockingCount
	response.WarningCount = snapshot.WarningCount
	response.NotRunCount = snapshot.NotRunCount
	response.Checks = newReadinessCheckItems(snapshot.Checks)
	response.CategorySuggestions = nonNilStrings(snapshot.CategorySuggestions)
	return response
}

// newReadinessCheckRunResponse 把一次显式深度检测结果转换为响应 DTO。
// result 是应用层执行结果；返回值是可直接序列化的响应，checks 一定非 nil 且顺序与执行顺序一致。
func newReadinessCheckRunResponse(result readinessapp.RunResult) readinessCheckRunResponse {
	// response 是深度检测响应 DTO；时间取应用层记录的执行时刻，本层不重新取当前时间。
	var response readinessCheckRunResponse
	response.RanAt = result.RanAtUnix
	response.Checks = newReadinessCheckItems(result.Checks)
	return response
}

// newReadinessDraftKeywords 把应用层关键词建议切片转换为响应 DTO 切片。
// keywords 是应用层归一后的建议；返回值一定是非 nil 切片，空结果序列化为空数组而不是 null。
func newReadinessDraftKeywords(keywords []readinessapp.DraftKeyword) []readinessDraftKeyword {
	// items 保存转换后的关键词建议，顺序与模型给出的顺序一致。
	items := make([]readinessDraftKeyword, 0, len(keywords))
	// keyword 是当前正在转换的应用层关键词建议。
	for _, keyword := range keywords {
		// item 是单条关键词建议的响应 DTO。
		var item readinessDraftKeyword
		item.Keyword = keyword.Keyword
		item.Reply = keyword.Reply
		items = append(items, item)
	}
	return items
}

// newReadinessDraftTemplates 把应用层发货模板建议切片转换为响应 DTO 切片。
// templates 是应用层归一后的建议；返回值一定是非 nil 切片，且每套模板的 messages 也一定非 nil。
func newReadinessDraftTemplates(templates []readinessapp.DraftDeliveryTemplate) []readinessDraftDeliveryTemplate {
	// items 保存转换后的发货模板建议，顺序与模型给出的顺序一致。
	items := make([]readinessDraftDeliveryTemplate, 0, len(templates))
	// template 是当前正在转换的应用层发货模板建议。
	for _, template := range templates {
		// item 是单套发货模板建议的响应 DTO。
		var item readinessDraftDeliveryTemplate
		item.Name = template.Name
		item.Messages = nonNilStrings(template.Messages)
		items = append(items, item)
	}
	return items
}

// newReadinessDraftResponse 把应用层草拟结果转换为响应 DTO。
// draft 是应用层合并既有配置事实后的结果；返回值是可直接序列化的草拟响应，三个数组字段一定非 nil。
func newReadinessDraftResponse(draft readinessapp.Draft) readinessDraftResponse {
	// response 是草拟响应 DTO；本层只做形状转换，不写入任何配置，也不改动任何既有话术事实。
	var response readinessDraftResponse
	response.Category = draft.Category
	response.Keywords = newReadinessDraftKeywords(draft.Keywords)
	response.DefaultReply = draft.DefaultReply
	response.ExistingDefaultReply = draft.ExistingDefaultReply
	response.DeliveryTemplates = newReadinessDraftTemplates(draft.DeliveryTemplates)
	response.ShopRules = draft.ShopRules
	response.ExistingShopRules = draft.ExistingShopRules
	response.Notices = nonNilStrings(draft.Notices)
	return response
}
