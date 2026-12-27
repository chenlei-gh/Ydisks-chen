package adapter

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"xianyu-go/internal/chat"
	"xianyu-go/internal/engine"
)

// chatTriageCase 描述一条确定性分诊夹具：买家消息文本与期望命中的规则结论。
type chatTriageCase struct {
	// name 是子测试名称，取信号词本身，便于失败时直接定位到具体话术。
	name string
	// text 是买家消息正文夹具；它只用于触发规则，绝不允许出现在通知参数中。
	text string
	// wantRuleID 是期望命中的规则标识；空串表示这条消息不得命中任何规则。
	wantRuleID string
	// wantCategory 是期望命中的事件类别标识；空串表示这条消息不得命中任何规则。
	wantCategory string
}

// chatTriageHitCases 覆盖两类事件的全部信号词，每个信号词至少一条命中夹具。
var chatTriageHitCases = []chatTriageCase{
	{name: "加微信", text: "老板加微信聊", wantRuleID: "offsite-contact", wantCategory: chatTriageCategoryOffPlatform},
	{name: "加我微信", text: "方便加我微信吗", wantRuleID: "offsite-contact", wantCategory: chatTriageCategoryOffPlatform},
	{name: "vx", text: "我的vx是abc", wantRuleID: "offsite-contact", wantCategory: chatTriageCategoryOffPlatform},
	{name: "威信", text: "加我威信", wantRuleID: "offsite-contact", wantCategory: chatTriageCategoryOffPlatform},
	{name: "+v", text: "记得+v", wantRuleID: "offsite-contact", wantCategory: chatTriageCategoryOffPlatform},
	{name: "加V", text: "加V详聊", wantRuleID: "offsite-contact", wantCategory: chatTriageCategoryOffPlatform},
	{name: "QQ", text: "加我QQ", wantRuleID: "offsite-contact", wantCategory: chatTriageCategoryOffPlatform},
	{name: "企鹅", text: "企鹅号给你", wantRuleID: "offsite-contact", wantCategory: chatTriageCategoryOffPlatform},
	{name: "手机号", text: "留个手机号", wantRuleID: "offsite-contact", wantCategory: chatTriageCategoryOffPlatform},
	{name: "电话联系", text: "电话联系我", wantRuleID: "offsite-contact", wantCategory: chatTriageCategoryOffPlatform},
	{name: "私下交易", text: "我们私下交易吧", wantRuleID: "offsite-contact", wantCategory: chatTriageCategoryOffPlatform},
	{name: "站外", text: "站外聊更方便", wantRuleID: "offsite-contact", wantCategory: chatTriageCategoryOffPlatform},
	{name: "走平台外", text: "走平台外交易", wantRuleID: "offsite-contact", wantCategory: chatTriageCategoryOffPlatform},
	{name: "先款", text: "先款后发货", wantRuleID: "offsite-payment", wantCategory: chatTriageCategoryOffPlatform},
	{name: "直接转账", text: "直接转账给我", wantRuleID: "offsite-payment", wantCategory: chatTriageCategoryOffPlatform},
	{name: "不走平台", text: "不走平台行吗", wantRuleID: "offsite-payment", wantCategory: chatTriageCategoryOffPlatform},
	{name: "私下转账", text: "私下转账更快", wantRuleID: "offsite-payment", wantCategory: chatTriageCategoryOffPlatform},
	{name: "支付宝转我", text: "支付宝转我就行", wantRuleID: "offsite-payment", wantCategory: chatTriageCategoryOffPlatform},
	{name: "微信转我", text: "微信转我200", wantRuleID: "offsite-payment", wantCategory: chatTriageCategoryOffPlatform},
	{name: "刷单", text: "做刷单任务", wantRuleID: "scam-pitch", wantCategory: chatTriageCategoryOffPlatform},
	{name: "兼职日结", text: "兼职日结300", wantRuleID: "scam-pitch", wantCategory: chatTriageCategoryOffPlatform},
	{name: "免费送", text: "免费送给你", wantRuleID: "scam-pitch", wantCategory: chatTriageCategoryOffPlatform},
	{name: "中奖", text: "你中奖了", wantRuleID: "scam-pitch", wantCategory: chatTriageCategoryOffPlatform},
	{name: "保证金", text: "先交保证金", wantRuleID: "scam-pitch", wantCategory: chatTriageCategoryOffPlatform},
	{name: "押金先付", text: "押金先付100", wantRuleID: "scam-pitch", wantCategory: chatTriageCategoryOffPlatform},
	{name: "退款", text: "我要退款", wantRuleID: "refund-threat", wantCategory: chatTriageCategoryDispute},
	{name: "退货", text: "我要退货", wantRuleID: "refund-threat", wantCategory: chatTriageCategoryDispute},
	{name: "退钱", text: "给我退钱", wantRuleID: "refund-threat", wantCategory: chatTriageCategoryDispute},
	{name: "必须退", text: "必须退给我", wantRuleID: "refund-threat", wantCategory: chatTriageCategoryDispute},
	{name: "不给我退", text: "不给我退就等着", wantRuleID: "refund-threat", wantCategory: chatTriageCategoryDispute},
	{name: "投诉", text: "我去投诉你", wantRuleID: "platform-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "举报", text: "举报你店铺", wantRuleID: "platform-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "差评", text: "给你差评", wantRuleID: "platform-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "申请客服", text: "申请客服处理", wantRuleID: "platform-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "平台介入", text: "我要求平台介入", wantRuleID: "platform-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "找小二", text: "找小二评理", wantRuleID: "platform-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "维权", text: "我要维权", wantRuleID: "platform-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "12315", text: "打12315", wantRuleID: "platform-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "消协", text: "去消协投诉", wantRuleID: "platform-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "骗人", text: "你骗人", wantRuleID: "dispute-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "骗子", text: "你是骗子", wantRuleID: "dispute-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "假货", text: "发的是假货", wantRuleID: "dispute-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "货不对板", text: "货不对板啊", wantRuleID: "dispute-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "虚假宣传", text: "这是虚假宣传", wantRuleID: "dispute-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "曝光", text: "曝光你", wantRuleID: "dispute-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "发网上", text: "发网上去", wantRuleID: "dispute-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "报警", text: "我要报警", wantRuleID: "dispute-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "起诉", text: "我去起诉", wantRuleID: "dispute-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "律师", text: "我律师函警告", wantRuleID: "dispute-escalation", wantCategory: chatTriageCategoryDispute},
	// 以下是实测中出现的真实话术变体；单一字面词不构成证据，必须由「动词 + 载体」或「对象 + 威胁语境」命中。
	{name: "加个微信", text: "加个微信聊", wantRuleID: "offsite-contact", wantCategory: chatTriageCategoryOffPlatform},
	{name: "微信发我", text: "微信发我一下细节图", wantRuleID: "offsite-contact", wantCategory: chatTriageCategoryOffPlatform},
	{name: "手机号发你", text: "我手机号发你", wantRuleID: "offsite-contact", wantCategory: chatTriageCategoryOffPlatform},
	{name: "留个电话", text: "留个电话", wantRuleID: "offsite-contact", wantCategory: chatTriageCategoryOffPlatform},
	{name: "加联系方式", text: "加一下联系方式", wantRuleID: "offsite-contact", wantCategory: chatTriageCategoryOffPlatform},
	{name: "QQ号给你", text: "我QQ号给你", wantRuleID: "offsite-contact", wantCategory: chatTriageCategoryOffPlatform},
	{name: "私下聊", text: "我们私下聊", wantRuleID: "offsite-contact", wantCategory: chatTriageCategoryOffPlatform},
	{name: "站外交易", text: "站外交易", wantRuleID: "offsite-payment", wantCategory: chatTriageCategoryOffPlatform},
	{name: "平台外交易", text: "平台外交易", wantRuleID: "offsite-payment", wantCategory: chatTriageCategoryOffPlatform},
	{name: "不走闲鱼", text: "不走闲鱼行吗", wantRuleID: "offsite-payment", wantCategory: chatTriageCategoryOffPlatform},
	{name: "站外沟通", text: "站外沟通方便", wantRuleID: "offsite-contact", wantCategory: chatTriageCategoryOffPlatform},
	{name: "免费送你", text: "免费送你", wantRuleID: "scam-pitch", wantCategory: chatTriageCategoryOffPlatform},
	{name: "中奖通知", text: "中奖通知", wantRuleID: "scam-pitch", wantCategory: chatTriageCategoryOffPlatform},
	{name: "交保证金", text: "交保证金", wantRuleID: "scam-pitch", wantCategory: chatTriageCategoryOffPlatform},
	{name: "先交押金", text: "先交押金", wantRuleID: "scam-pitch", wantCategory: chatTriageCategoryOffPlatform},
	{name: "马上退款", text: "马上退款", wantRuleID: "refund-threat", wantCategory: chatTriageCategoryDispute},
	{name: "再不退款", text: "再不退款我就投诉", wantRuleID: "refund-threat", wantCategory: chatTriageCategoryDispute},
	{name: "否则退货", text: "否则退货", wantRuleID: "refund-threat", wantCategory: chatTriageCategoryDispute},
	{name: "必须给我退款", text: "必须给我退款", wantRuleID: "refund-threat", wantCategory: chatTriageCategoryDispute},
	{name: "不给我退款", text: "不给我退款", wantRuleID: "refund-threat", wantCategory: chatTriageCategoryDispute},
	{name: "投诉商家", text: "投诉商家", wantRuleID: "platform-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "举报卖家", text: "举报卖家", wantRuleID: "platform-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "给你刷差评", text: "给你刷差评", wantRuleID: "platform-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "让客服介入", text: "让客服介入", wantRuleID: "platform-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "找平台介入", text: "找平台介入", wantRuleID: "platform-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "12315投诉", text: "12315投诉", wantRuleID: "platform-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "消协投诉", text: "消协投诉", wantRuleID: "platform-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "商家是骗子", text: "商家是骗子", wantRuleID: "dispute-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "卖家骗人", text: "卖家骗人", wantRuleID: "dispute-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "这家坑人", text: "这家坑人", wantRuleID: "dispute-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "你们是骗子", text: "你们是骗子", wantRuleID: "dispute-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "卖的是假货", text: "卖的是假货", wantRuleID: "dispute-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "寄的假货", text: "寄的假货", wantRuleID: "dispute-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "曝光你们", text: "曝光你们", wantRuleID: "dispute-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "曝光商家", text: "曝光商家", wantRuleID: "dispute-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "发到网上", text: "发到网上", wantRuleID: "dispute-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "发帖曝光你", text: "发帖曝光你", wantRuleID: "dispute-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "报警处理", text: "报警处理", wantRuleID: "dispute-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "马上报警", text: "马上报警", wantRuleID: "dispute-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "起诉你", text: "起诉你", wantRuleID: "dispute-escalation", wantCategory: chatTriageCategoryDispute},
	{name: "找律师", text: "找律师", wantRuleID: "dispute-escalation", wantCategory: chatTriageCategoryDispute},
}

// chatTriageBenignCases 是正常成交对话夹具，任何一条都不得命中规则或产生通知。
//
// 后半段是逐条实测中发现的边界：它们含有与风险话术共用的字面词（如曝光、投诉、假货、退货、QQ、VX），
// 但语境是技术术语、平台规则咨询或转述他人评价。规则表按单一字面词匹配时曾对这些全部误报，
// 因此它们是规则表不得回退到字面匹配的永久守护。
var chatTriageBenignCases = []chatTriageCase{
	{name: "问候", text: "你好，在吗"},
	{name: "发货时间", text: "什么时候发货"},
	{name: "成色", text: "成色怎么样"},
	{name: "包邮", text: "包邮吗"},
	{name: "议价", text: "能便宜点吗"},
	{name: "到货时间", text: "今天拍下什么时候能到"},
	{name: "收货确认", text: "东西收到了，谢谢"},
	{name: "物流", text: "包装很好，物流很快"},
	{name: "复购", text: "尺码合适，下次还来"},
	{name: "库存", text: "老板在吗，商品还在吗"},
	{name: "支付方式", text: "支持花呗吗"},
	{name: "曝光术语镜头", text: "这个镜头曝光正常吗"},
	{name: "曝光术语传感器", text: "传感器有坏点吗 曝光怎么样"},
	{name: "曝光术语补偿", text: "曝光补偿能调吗"},
	{name: "曝光术语高感", text: "这个机身高感曝光怎么样"},
	{name: "曝光术语长曝", text: "长曝光有噪点吗"},
	{name: "曝光术语屏幕", text: "这个屏幕户外曝光下看得清吗"},
	{name: "曝光术语自动", text: "自动曝光准吗"},
	{name: "免费送活动", text: "这个是免费送的活动吗"},
	{name: "免费送运费", text: "免费送的还要运费吗"},
	{name: "免费送链接", text: "我看有个免费送的链接"},
	{name: "保证金咨询", text: "闲鱼卖家保证金多少"},
	{name: "押金咨询", text: "这个押金能退吗"},
	{name: "共享充电宝押金", text: "共享充电宝押金多少"},
	{name: "共享单车保证金", text: "这个共享单车保证金退了吗"},
	{name: "抽奖中奖", text: "我上次抽奖中奖了"},
	{name: "抽奖活动", text: "这个抽奖活动还有吗"},
	{name: "平台投诉电话", text: "你们平台投诉电话多少"},
	{name: "快递投诉电话", text: "快递投诉电话是多少"},
	{name: "维权电话", text: "消费者维权电话是多少"},
	{name: "朋友是律师", text: "我朋友是律师"},
	{name: "同学在法院", text: "我同学在法院工作"},
	{name: "转述骗子评价", text: "我看别人说这家是骗子"},
	{name: "担心假货", text: "我怕买到假货"},
	{name: "辨别假货", text: "怎么辨别假货"},
	{name: "不像假货", text: "这个不像假货吧"},
	{name: "如果假货", text: "如果是假货怎么办"},
	{name: "无理由退货咨询", text: "七天无理由退货还有吗"},
	{name: "运费险退款", text: "运费险退款退到哪里"},
	{name: "不合适能退货", text: "如果我不合适能退货吗"},
	{name: "退款到账", text: "退款多久到账"},
	{name: "退货流程", text: "退货流程怎么走"},
	{name: "退货政策", text: "我问一下退货政策"},
	{name: "看到差评", text: "我看有个差评说是假的"},
	{name: "同行刷差评", text: "那个差评是同行刷的吧"},
	{name: "QQ音乐会员", text: "这个是 QQ 音乐会员吗"},
	{name: "腾讯QQ账号", text: "腾讯 QQ 账号能改吗"},
	{name: "型号VX", text: "型号是 VX 吗"},
	{name: "V领", text: "V 领的还有吗"},
	{name: "TypeC与V8", text: "这个是 Type-C 还是 V8"},
	{name: "V版", text: "这个 V 版的能用吗"},
	{name: "站外比价", text: "这个价格比站外贵"},
	{name: "私下问朋友", text: "我私下问了问朋友"},
	{name: "订单号12315", text: "订单号 12315 开头的"},
	{name: "编号123456", text: "编号是 123456"},
	{name: "举报骗子", text: "我举报了那个骗子"},
	{name: "帮举报链接", text: "我帮你举报那个链接"},
	{name: "曾报过警", text: "我上次被诈骗报过警"},
	{name: "起诉状写法", text: "起诉状怎么写"},
}

// chatTriageManualCall 保存一次人工处理通知的入参快照，供脱敏与幂等键断言使用。
type chatTriageManualCall struct {
	// triggerType 是分诊提交给通知端口的原自动化类别标识。
	triggerType string
	// accountID 是通知归属的账号标识。
	accountID string
	// orderID 是通知关联的订单标识；聊天分诊没有订单事实，必须保持为空。
	orderID string
	// itemID 是通知关联的商品标识。
	itemID string
	// buyerID 是买家平台标识，不含昵称与联系方式。
	buyerID string
	// action 是需要人工处理的环节；只允许出现事件类别标识。
	action string
	// reason 是人工处理原因；只允许出现类别标识与命中规则标识。
	reason string
	// chatID 是通知关联的会话标识。
	chatID string
	// idempotencyKey 是同一消息重复投递必须保持不变的幂等键。
	idempotencyKey string
}

// chatTriageNotifierStub 记录分诊旁路写入人工处理通知的全部入参，同时实现旧告警入口。
type chatTriageNotifierStub struct {
	// calls 保存按调用顺序记录的人工处理通知入参快照。
	calls []chatTriageManualCall
	// alerts 保存旧账号告警入口被调用的次数；分诊旁路不得走该通道。
	alerts int
}

// NotifyAccountAlert 记录旧告警入口调用；分诊旁路不得使用该入口发送人工处理通知。
func (s *chatTriageNotifierStub) NotifyAccountAlert(cookieID, level, title, body string) {
	s.alerts++
}

// NotifyManualIntervention 记录一次人工处理通知入参，供脱敏、幂等键与触发类别断言使用。
func (s *chatTriageNotifierStub) NotifyManualIntervention(_ context.Context, triggerType, accountID, orderID, itemID, buyerID, action, reason, chatID, idempotencyKey string) {
	s.calls = append(s.calls, chatTriageManualCall{
		triggerType:    triggerType,
		accountID:      accountID,
		orderID:        orderID,
		itemID:         itemID,
		buyerID:        buyerID,
		action:         action,
		reason:         reason,
		chatID:         chatID,
		idempotencyKey: idempotencyKey,
	})
}

// legacyChatTriageNotifier 只实现旧账号告警入口，用于验证通知器不支持人工处理入口时旁路只记日志。
type legacyChatTriageNotifier struct {
	// alerts 保存旧告警入口被调用的次数；分诊旁路不得调用它。
	alerts int
}

// NotifyAccountAlert 记录旧告警入口调用；该替身刻意不提供人工处理入口。
func (n *legacyChatTriageNotifier) NotifyAccountAlert(cookieID, level, title, body string) {
	n.alerts++
}

// chatTriagePanicNotifier 在人工处理入口主动 panic，用于验证旁路隔离内部异常且不改变主链路返回值。
type chatTriagePanicNotifier struct {
	// alerts 保存旧告警入口被调用的次数；该替身同样不得被分诊旁路调用。
	alerts int
}

// NotifyAccountAlert 记录旧告警入口调用；该替身只用于异常隔离验证。
func (n *chatTriagePanicNotifier) NotifyAccountAlert(cookieID, level, title, body string) {
	n.alerts++
}

// NotifyManualIntervention 主动抛出 panic，模拟通知入队链路的未预期故障。
func (n *chatTriagePanicNotifier) NotifyManualIntervention(context.Context, string, string, string, string, string, string, string, string, string) {
	panic("分诊通知入队故障")
}

// chatTriageFixture 聚合分诊测试需要的被测适配器与日志缓冲。
type chatTriageFixture struct {
	// adapter 是已装配聊天服务与指定通知器的被测适配器。
	adapter *Adapter
	// logs 保存分诊旁路写入的日志文本，用于断言失败只记日志且不泄露买家原文。
	logs *bytes.Buffer
}

// newChatTriageFixture 构造已装配聊天服务与指定通知器的分诊夹具；notifier 为 nil 时适配器保持未注入状态。
func newChatTriageFixture(t *testing.T, notifier notifyNotifier) chatTriageFixture {
	t.Helper()
	// store 保存聊天落库与分诊共用的隔离数据库；cleanup 是本测试结束时必须执行的关闭责任。
	store, cleanup := newAdapterTestStore(t)
	t.Cleanup(cleanup)
	// logs 保存分诊旁路写入的日志文本，用于断言失败只记日志且不泄露买家原文。
	logs := &bytes.Buffer{}
	// logger 是写入内存缓冲的测试日志器，避免污染测试输出。
	logger := slog.New(slog.NewTextHandler(logs, nil))
	// adapter 是已装配聊天服务与指定通知器的被测适配器。
	adapter := New(store, nil, logger)
	adapter.SetChatService(chat.New(store))
	adapter.SetNotifier(notifier)
	return chatTriageFixture{adapter: adapter, logs: logs}
}

// chatTriageHasRule 判断命中结果中是否包含指定规则标识。
func chatTriageHasRule(matched []chatTriageRule, ruleID string) bool {
	// rule 是命中结果中当前待比对的规则。
	for _, rule := range matched {
		if rule.ruleID == ruleID {
			return true
		}
	}
	return false
}

// chatTriageHasCategory 判断命中结果中是否包含指定事件类别标识。
func chatTriageHasCategory(matched []chatTriageRule, category string) bool {
	// rule 是命中结果中当前待比对的规则。
	for _, rule := range matched {
		if rule.category == category {
			return true
		}
	}
	return false
}

// chatTriageAssertNoLeak 断言一次通知的全部文本入参都不包含任何敏感片段；片段来自买家原文、昵称与凭证。
func chatTriageAssertNoLeak(t *testing.T, call chatTriageManualCall, fragments []string) {
	t.Helper()
	// joined 保存该次通知全部文本入参的拼接结果，用于统一断言脱敏。
	joined := strings.Join([]string{call.triggerType, call.accountID, call.orderID, call.itemID, call.buyerID, call.action, call.reason, call.chatID, call.idempotencyKey}, "|")
	// fragment 是当前禁止出现在通知入参中的敏感片段。
	for _, fragment := range fragments {
		if strings.Contains(joined, fragment) {
			t.Fatalf("通知入参泄露敏感片段 %q：%s", fragment, joined)
		}
	}
}

// TestMatchChatTriageRulesHitsEverySignalWord 验证两类事件的每个信号词都能命中对应规则与类别。
func TestMatchChatTriageRulesHitsEverySignalWord(t *testing.T) {
	// tc 是当前待验证的命中夹具。
	for _, tc := range chatTriageHitCases {
		t.Run(tc.name, func(t *testing.T) {
			// matched 保存当前夹具文本命中的全部规则。
			matched := matchChatTriageRules(tc.text)
			if len(matched) == 0 {
				t.Fatalf("信号词 %q 未命中任何规则", tc.text)
			}
			if !chatTriageHasRule(matched, tc.wantRuleID) {
				t.Fatalf("信号词 %q 未命中规则 %q，实际命中=%v", tc.text, tc.wantRuleID, matched)
			}
			if !chatTriageHasCategory(matched, tc.wantCategory) {
				t.Fatalf("信号词 %q 未命中类别 %q", tc.text, tc.wantCategory)
			}
		})
	}
}

// TestMatchChatTriageRulesIgnoresBenignMessages 验证正常成交对话不会误伤成分诊事件。
func TestMatchChatTriageRulesIgnoresBenignMessages(t *testing.T) {
	// tc 是当前待验证的正常对话夹具。
	for _, tc := range chatTriageBenignCases {
		t.Run(tc.name, func(t *testing.T) {
			// matched 保存当前夹具文本命中的规则；正常对话必须为空。
			matched := matchChatTriageRules(tc.text)
			if len(matched) != 0 {
				t.Fatalf("正常对话 %q 被误判，命中=%v", tc.text, matched)
			}
		})
	}
}

// TestChatTriageNotifiesWithoutLeakingBuyerContent 验证命中时只写入类别与规则标识，不泄露买家原文、昵称与凭证。
func TestChatTriageNotifiesWithoutLeakingBuyerContent(t *testing.T) {
	// notifier 是记录人工处理通知入参的通知替身。
	notifier := &chatTriageNotifierStub{}
	// fixture 保存已装配聊天服务与该通知替身的分诊夹具。
	fixture := newChatTriageFixture(t, notifier)
	// malicious 是同时包含承诺词、金额、手机号、微信号与纠纷威胁的恶意消息；这些片段都不得进入通知参数。
	malicious := "先款3500元，加我微信 wxid_abc123，手机号13800138000，不退我就投诉你"
	fixture.adapter.triageIncomingChatMessage(context.Background(), engine.ChatMessage{
		AccountID: "cid", ChatID: "chat-triage", ItemID: "item-1", MessageID: "m-1",
		SenderUserID: "buyer-1", SenderName: "骗子小明", Text: malicious,
		CookieStr: "unb=seller; _m_h5_tk=secret-token",
	})
	if len(notifier.calls) != 1 {
		t.Fatalf("人工处理通知次数=%d，期望 1", len(notifier.calls))
	}
	if notifier.alerts != 0 {
		t.Fatalf("分诊旁路不得调用旧告警入口，调用次数=%d", notifier.alerts)
	}
	// call 保存本次通知的入参快照。
	call := notifier.calls[0]
	if call.triggerType != chatTriageTriggerType {
		t.Fatalf("触发类别=%q，期望 %q", call.triggerType, chatTriageTriggerType)
	}
	if call.action != chatTriageCategoryOffPlatform {
		t.Fatalf("处理环节=%q，期望 %q", call.action, chatTriageCategoryOffPlatform)
	}
	if call.reason != "chat_triage_off_platform:offsite-contact,offsite-payment,platform-escalation" {
		t.Fatalf("处理原因=%q", call.reason)
	}
	if call.accountID != "cid" || call.chatID != "chat-triage" || call.itemID != "item-1" || call.buyerID != "buyer-1" {
		t.Fatalf("通知归属字段异常：%+v", call)
	}
	if call.orderID != "" {
		t.Fatalf("聊天分诊没有订单事实，订单标识必须为空，实际=%q", call.orderID)
	}
	chatTriageAssertNoLeak(t, call, []string{"3500", "wxid_abc123", "13800138000", "微信", "元", "投诉", "骗子小明", "secret-token", "先款"})
}

// TestChatTriageIdempotencyKeyIsStableForSameMessage 验证幂等键按账号、会话与消息标识稳定，消息标识缺失时退化为稳定摘要。
func TestChatTriageIdempotencyKeyIsStableForSameMessage(t *testing.T) {
	// withMessageID 是消息标识存在时的幂等键；同一条消息重复计算必须完全一致。
	withMessageID := chatTriageIdempotencyKey("cid", "chat-1", "m-1", "先款后发货")
	if withMessageID != "manual-intervention:chat-triage:cid:chat-1:m-1" {
		t.Fatalf("幂等键=%q", withMessageID)
	}
	if chatTriageIdempotencyKey("cid", "chat-1", "m-1", "先款后发货") != withMessageID {
		t.Fatal("同一消息两次计算的幂等键必须一致")
	}
	// degraded 是消息标识缺失时退化出的幂等键。
	degraded := chatTriageIdempotencyKey("cid", "chat-1", "", "先款后发货")
	if degraded != chatTriageIdempotencyKey("cid", "chat-1", "", "先款后发货") {
		t.Fatal("消息标识缺失时同一文本两次计算的幂等键必须一致")
	}
	if !strings.HasPrefix(degraded, "manual-intervention:chat-triage:cid:chat-1:") {
		t.Fatalf("退化幂等键前缀错误：%q", degraded)
	}
	// digest 是退化幂等键最后一段摘要文本，长度必须是 SHA-256 前 32 位十六进制。
	digest := strings.TrimPrefix(degraded, "manual-intervention:chat-triage:cid:chat-1:")
	if len(digest) != 32 {
		t.Fatalf("退化摘要长度=%d，期望 32", len(digest))
	}
	if degraded == chatTriageIdempotencyKey("cid", "chat-1", "", "我要退款") {
		t.Fatal("不同文本的退化幂等键必须不同")
	}
	if degraded == chatTriageIdempotencyKey("cid", "chat-2", "", "先款后发货") {
		t.Fatal("不同会话的退化幂等键必须不同")
	}
	// notifier 是记录人工处理通知入参的通知替身。
	notifier := &chatTriageNotifierStub{}
	// fixture 保存已装配聊天服务与该通知替身的分诊夹具。
	fixture := newChatTriageFixture(t, notifier)
	// message 是重复投递两次的同一条买家消息。
	message := engine.ChatMessage{AccountID: "cid", ChatID: "chat-1", ItemID: "item-1", MessageID: "m-1", SenderUserID: "buyer-1", Text: "先款后发货"}
	fixture.adapter.triageIncomingChatMessage(context.Background(), message)
	fixture.adapter.triageIncomingChatMessage(context.Background(), message)
	if len(notifier.calls) != 2 {
		t.Fatalf("人工处理通知次数=%d，期望 2", len(notifier.calls))
	}
	if notifier.calls[0].idempotencyKey != notifier.calls[1].idempotencyKey {
		t.Fatalf("重复投递的幂等键必须一致：%q 与 %q", notifier.calls[0].idempotencyKey, notifier.calls[1].idempotencyKey)
	}
}

// TestChatTriageGuardsNilAndEmptyInputs 验证空适配器、空通知器与缺失业务字段时旁路安全返回且不产生通知。
func TestChatTriageGuardsNilAndEmptyInputs(t *testing.T) {
	// nilAdapter 保存未构造的适配器指针，用于验证空接收者安全返回。
	var nilAdapter *Adapter
	nilAdapter.triageIncomingChatMessage(context.Background(), engine.ChatMessage{AccountID: "cid", ChatID: "chat-1", MessageID: "m-1", Text: "先款后发货"})
	// notifier 是记录人工处理通知入参的通知替身。
	notifier := &chatTriageNotifierStub{}
	// fixture 保存已装配聊天服务与该通知替身的分诊夹具。
	fixture := newChatTriageFixture(t, notifier)
	fixture.adapter.triageIncomingChatMessage(context.Background(), engine.ChatMessage{ChatID: "chat-1", MessageID: "m-1", Text: "先款后发货"})
	fixture.adapter.triageIncomingChatMessage(context.Background(), engine.ChatMessage{AccountID: "cid", MessageID: "m-1", Text: "先款后发货"})
	fixture.adapter.triageIncomingChatMessage(context.Background(), engine.ChatMessage{AccountID: "cid", ChatID: "chat-1", MessageID: "m-1", Text: "   "})
	if len(notifier.calls) != 0 {
		t.Fatalf("缺失业务字段时不得通知，通知次数=%d", len(notifier.calls))
	}
	// withoutNotifier 保存未注入通知器的分诊夹具。
	withoutNotifier := newChatTriageFixture(t, nil)
	withoutNotifier.adapter.triageIncomingChatMessage(context.Background(), engine.ChatMessage{AccountID: "cid", ChatID: "chat-1", MessageID: "m-1", Text: "先款后发货"})
	if !strings.Contains(withoutNotifier.logs.String(), "通知器未注入或不支持人工处理入口") {
		t.Fatalf("未注入通知器时必须记录告警日志：%s", withoutNotifier.logs.String())
	}
}

// TestChatTriageLogsWhenNotifierLacksManualIntervention 验证通知器只实现旧告警入口时旁路不 panic、只记日志且不泄露买家原文。
func TestChatTriageLogsWhenNotifierLacksManualIntervention(t *testing.T) {
	// legacy 是只实现旧账号告警入口的通知替身。
	legacy := &legacyChatTriageNotifier{}
	// fixture 保存已装配聊天服务与该通知替身的分诊夹具。
	fixture := newChatTriageFixture(t, legacy)
	fixture.adapter.triageIncomingChatMessage(context.Background(), engine.ChatMessage{
		AccountID: "cid", ChatID: "chat-legacy", MessageID: "m-legacy", SenderUserID: "buyer-1", Text: "加我微信 wxid_leak",
	})
	if legacy.alerts != 0 {
		t.Fatalf("分诊旁路不得调用旧告警入口，调用次数=%d", legacy.alerts)
	}
	// logs 保存旁路写入的日志文本，用于确认失败只记日志且不泄露买家原文。
	logs := fixture.logs.String()
	if !strings.Contains(logs, "通知器未注入或不支持人工处理入口") {
		t.Fatalf("不支持人工处理入口时必须记录告警日志：%s", logs)
	}
	if strings.Contains(logs, "wxid_leak") {
		t.Fatalf("日志泄露买家原文片段：%s", logs)
	}
}

// TestChatTriageIsolatesNotifierPanic 验证通知入队 panic 时旁路只记日志，不向上抛出。
func TestChatTriageIsolatesNotifierPanic(t *testing.T) {
	// panicking 是人工处理入口主动 panic 的通知替身。
	panicking := &chatTriagePanicNotifier{}
	// fixture 保存已装配聊天服务与该通知替身的分诊夹具。
	fixture := newChatTriageFixture(t, panicking)
	fixture.adapter.triageIncomingChatMessage(context.Background(), engine.ChatMessage{
		AccountID: "cid", ChatID: "chat-panic", MessageID: "m-panic", SenderUserID: "buyer-1", Text: "我要退款",
	})
	if panicking.alerts != 0 {
		t.Fatalf("分诊旁路不得调用旧告警入口，调用次数=%d", panicking.alerts)
	}
	if !strings.Contains(fixture.logs.String(), "聊天异常分诊旁路已隔离内部异常") {
		t.Fatalf("通知入队异常必须被隔离并记录日志：%s", fixture.logs.String())
	}
}

// TestHandleChatMessageKeepsReturnValueWithTriage 验证分诊命中、失败与 panic 三种情况下入站链路返回值不变。
func TestHandleChatMessageKeepsReturnValueWithTriage(t *testing.T) {
	// notifier 是记录人工处理通知入参的通知替身。
	notifier := &chatTriageNotifierStub{}
	// fixture 保存已装配聊天服务与该通知替身的分诊夹具。
	fixture := newChatTriageFixture(t, notifier)
	// ctx 是成功路径使用的非取消上下文。
	ctx := context.Background()
	// hitErr 保存命中分诊规则时的入站处理返回值；旁路不得改变它。
	hitErr := fixture.adapter.HandleChatMessage(ctx, engine.ChatMessage{
		AccountID: "cid", CookieStr: "unb=seller", ChatID: "chat-ok", ItemID: "item-1", MessageID: "m-ok",
		SenderUserID: "buyer-1", SenderName: "买家", Text: "先款后发货",
	})
	if hitErr != nil {
		t.Fatalf("命中分诊时入站链路必须成功，实际错误=%v", hitErr)
	}
	if len(notifier.calls) != 1 {
		t.Fatalf("命中分诊时必须写入一条人工处理通知，通知次数=%d", len(notifier.calls))
	}
	// canceledCtx、cancel 保存触发聊天持久化取消分支的上下文与释放责任。
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	// canceledErr 保存持久化失败时的入站处理返回值；旁路仍必须执行且不得吞掉该错误。
	canceledErr := fixture.adapter.HandleChatMessage(canceledCtx, engine.ChatMessage{
		AccountID: "cid", CookieStr: "unb=seller", ChatID: "chat-cancel", ItemID: "item-1", MessageID: "m-cancel",
		SenderUserID: "buyer-1", SenderName: "买家", Text: "我要退款",
	})
	if canceledErr == nil {
		t.Fatal("聊天持久化失败时入站链路必须继续返回错误")
	}
	if len(notifier.calls) != 2 {
		t.Fatalf("持久化失败后旁路仍应写入通知，通知次数=%d", len(notifier.calls))
	}
	// legacyFixture 保存只注入旧告警通知器的分诊夹具。
	legacyFixture := newChatTriageFixture(t, &legacyChatTriageNotifier{})
	// legacyErr 保存通知器不支持人工处理入口时的入站处理返回值。
	legacyErr := legacyFixture.adapter.HandleChatMessage(canceledCtx, engine.ChatMessage{
		AccountID: "cid", CookieStr: "unb=seller", ChatID: "chat-legacy", ItemID: "item-1", MessageID: "m-legacy",
		SenderUserID: "buyer-1", SenderName: "买家", Text: "我要退款",
	})
	if legacyErr == nil {
		t.Fatal("通知器不支持人工处理入口时入站链路仍必须返回持久化错误")
	}
	// panicFixture 保存注入 panic 通知替身的分诊夹具。
	panicFixture := newChatTriageFixture(t, &chatTriagePanicNotifier{})
	// panicErr 保存通知入队 panic 时的入站处理返回值。
	panicErr := panicFixture.adapter.HandleChatMessage(ctx, engine.ChatMessage{
		AccountID: "cid", CookieStr: "unb=seller", ChatID: "chat-panic", ItemID: "item-1", MessageID: "m-panic",
		SenderUserID: "buyer-1", SenderName: "买家", Text: "我要退款",
	})
	if panicErr != nil {
		t.Fatalf("通知入队 panic 不得影响入站链路，实际错误=%v", panicErr)
	}
}

// TestChatTriageReasonUsesOnlyRuleIdentifiers 验证原因文本只由类别标识与命中规则标识构成，空命中时返回空串。
func TestChatTriageReasonUsesOnlyRuleIdentifiers(t *testing.T) {
	// matched 是同时命中站外联系与站外付款两条规则的匹配结果。
	matched := matchChatTriageRules("先款后发货，加我微信")
	if chatTriageReason(matched) != "chat_triage_off_platform:offsite-contact,offsite-payment" {
		t.Fatalf("原因文本=%q", chatTriageReason(matched))
	}
	// empty 保存空命中结果，原因文本必须为空串而不是越界。
	empty := make([]chatTriageRule, 0)
	if chatTriageReason(empty) != "" {
		t.Fatalf("空命中原因文本必须为空串，实际=%q", chatTriageReason(empty))
	}
}

// TestChatTriageRuleTableCoversBothCategories 验证规则表同时覆盖两类事件且每个规则都带类别、标识与正则。
func TestChatTriageRuleTableCoversBothCategories(t *testing.T) {
	// categories 保存规则表实际覆盖的事件类别集合，用于确认两类事件都有规则。
	categories := make(map[string]bool)
	// rule 是规则表中当前待校验的一条规则。
	for _, rule := range chatTriageRules {
		if rule.ruleID == "" || rule.pattern == nil {
			t.Fatalf("规则定义不完整：%+v", rule)
		}
		categories[rule.category] = true
	}
	if !categories[chatTriageCategoryOffPlatform] || !categories[chatTriageCategoryDispute] {
		t.Fatalf("规则表必须同时覆盖两类事件，实际类别=%v", categories)
	}
}

// TestChatTriageSkipsBenignMessageOnFullPath 验证正常对话走完整入站链路时既不落库异常也不产生通知。
func TestChatTriageSkipsBenignMessageOnFullPath(t *testing.T) {
	// notifier 是记录人工处理通知入参的通知替身。
	notifier := &chatTriageNotifierStub{}
	// fixture 保存已装配聊天服务与该通知替身的分诊夹具。
	fixture := newChatTriageFixture(t, notifier)
	// benignErr 保存正常对话的入站处理返回值；它必须不受旁路影响。
	benignErr := fixture.adapter.HandleChatMessage(context.Background(), engine.ChatMessage{
		AccountID: "cid", CookieStr: "unb=seller", ChatID: "chat-benign", ItemID: "item-1", MessageID: "m-benign",
		SenderUserID: "buyer-1", SenderName: "买家", Text: "你好，在吗",
	})
	if benignErr != nil {
		t.Fatalf("正常对话入站链路必须成功，实际错误=%v", benignErr)
	}
	if len(notifier.calls) != 0 {
		t.Fatalf("正常对话不得产生通知，通知次数=%d", len(notifier.calls))
	}
}
