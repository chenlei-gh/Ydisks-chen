// 本文件实现路线图 G（v2.0 第十批）的 AI 会话异常分诊与主动通知旁路。
//
// 分诊只读入站买家消息文本，用确定性正则判定两类异常，并通过既有 notify 人工处理端口写入
// 一条「需要人工处理」通知：类别一是疑似诈骗或引导站外交易，类别二是明确售后纠纷、退货威胁
// 或平台介入。本文件不调用任何模型、不发起任何 MTOP 请求、不新增数据库表或迁移，也不改变
// 聊天入站主链路的返回值。
//
// 路线图 §9.3.1.1 G.2 的第 ③ 类「触及成本底价但高成交意向买家」与第 ④ 类「AI 置信度低或
// 连续多轮无法解答」在本批不实现。两者都依赖 engine 议价链路的内部事实：成本底价来自转卖
// 台账的只读端口，成交意向与置信度来自意图提取结果和连续未解答计数，而 adapter 旁路只能看到
// 入站消息本身。在 adapter 侧直接读数据库会把议价判定复制成第二份口径，并让底价与置信度出现
// 两处事实来源，后续必然漂移。因此这两类必须等议价链路通过窄端口向旁路暴露事实后，再由对应
// 批次实现，本文件不预留占位实现。

package adapter

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"regexp"
	"strings"

	"xianyu-go/internal/engine"
)

// 分诊通知使用的固定类别与触发标识；它们只描述规则来源，不携带任何买家数据。
const (
	// chatTriageTriggerType 是分诊通知提交给 notify 端口的原自动化类别标识；端口按它回退到既有订阅类别，不含任何买家数据。
	chatTriageTriggerType = "chat_triage"
	// chatTriageCategoryOffPlatform 是「疑似诈骗或引导站外交易」类别标识；它只出现在通知动作与原因中。
	chatTriageCategoryOffPlatform = "chat_triage_off_platform"
	// chatTriageCategoryDispute 是「明确售后纠纷、退货威胁或平台介入」类别标识；它只出现在通知动作与原因中。
	chatTriageCategoryDispute = "chat_triage_dispute"
)

// chatTriageRule 描述一条确定性分诊规则；规则表是分诊的唯一判定来源，禁止在旁路里再维护第二套关键词表。
type chatTriageRule struct {
	// category 是规则所属的事件类别标识；通知动作与原因只能使用它，禁止拼接买家消息原文。
	category string
	// ruleID 是规则的稳定标识，用于通知原因与问题排查；同一规则跨版本必须保持不变。
	ruleID string
	// pattern 是只在买家消息文本上执行的确定性正则；它不访问平台接口、不调用模型、不读数据库。
	pattern *regexp.Regexp
}

// chatTriageRules 是分诊规则表，表内顺序即优先级：同一条消息命中多个类别时，通知动作取最先命中的类别，
// 全部命中规则按表顺序聚合进同一条通知，避免同一消息按规则数重复写入人工处理告警。
//
// 规则只允许高置信度证据：每条都必须由「引导动词 + 载体」或「对象 + 威胁/强制语境」两部分构成，
// 任何单一字面词都不触发。分诊通知是 critical 级人工告警，误报会淹没真实风险并让使用者习惯性忽略告警，
// 因此宁可漏报可疑话术（AI 客服仍会正常回复买家）也不误报正常咨询。
// 「QQ 音乐会员」「型号是 VX」「曝光补偿」「我朋友是律师」「七天无理由退货还有吗」这类正常咨询
// 属于必须不命中的边界，由 TestMatchChatTriageRulesIgnoresBenignMessages 守护。
var chatTriageRules = []chatTriageRule{
	// offsite-contact 覆盖引导加微信、QQ、手机号或站外联系方式的买家话术；动词在前与载体在前两种语序都要覆盖。
	// 载体不包含裸「电话」二字：买家询问「投诉电话是多少」「维权电话是多少」是正常咨询，必须不命中。
	{category: chatTriageCategoryOffPlatform, ruleID: "offsite-contact", pattern: regexp.MustCompile(`(?i)` +
		`(加|留|发|给|扫|换|通过|要|问|私)\s*(一下|个|下)?\s*[我你他她]?\s*(微信|威信|薇信|微信号|vx|v|qq|企鹅|手机号|电话号|电话|联系方式)` +
		`|(微信|威信|薇信|微信号|vx|v|qq|企鹅|手机号|联系方式)\s*(发你|给你|发我|给我|发一下|联系你|联系|聊一下|号给你|号发你|发个|发张)` +
		`|(^|[^\x00-\x7F])(vx|qq|企鹅|微信号)\s*(号)?\s*是` +
		`|电话\s*联系` +
		`|(私下|站外|平台外|走平台外)\s*(聊|交易|联系|沟通|说)` +
		`|\+v\b`)},
	// offsite-payment 覆盖要求脱离平台担保、先款或直接转账的买家话术；全部是复合词，正常咨询不会命中。
	{category: chatTriageCategoryOffPlatform, ruleID: "offsite-payment", pattern: regexp.MustCompile(
		`先款|直接转账|私下转账|支付宝转我|微信转我|不走平台|不走闲鱼|站外交易|平台外交易`)},
	// scam-pitch 覆盖刷单、兼职日结、免费送、中奖与保证金押金等典型诈骗话术；
	// 免费送与中奖必须带指向买家的第二人称，否则「免费送的活动」「抽奖中奖了」这类正常话题会被误判。
	{category: chatTriageCategoryOffPlatform, ruleID: "scam-pitch", pattern: regexp.MustCompile(
		`刷单|兼职日结|日结兼职|免费送\s*(给)?\s*[你您他她]|你中奖|您中奖|中奖通知|中奖名单|先交保证金|交保证金|先交押金|押金先付|付押金`)},
	// refund-threat 覆盖以退款、退货或退钱相威胁或声明诉求的买家话术。
	// 必须带强制词、威胁词或第一人称诉求动词；「退货政策」「退款多久到账」「能退货吗」这类中性咨询不命中。
	// 买家声明「我要退款」虽然不是威胁，但 AI 客服一旦自行承诺退款就是资损风险，必须转人工。
	{category: chatTriageCategoryDispute, ruleID: "refund-threat", pattern: regexp.MustCompile(
		`(必须|马上|立刻|现在|立即|尽快|再不|否则|不然|要不然)\s*(给我|退我)?\s*(退款|退货|退钱|退全款|退给我|退我)` +
			`|不给我\s*(退款|退货|退钱|退全款|退)` +
			`|(退款|退货|退钱|退全款)\s*(不然|否则|要不然)` +
			`|我\s*(要|想|申请|要求)\s*(申请|要求)?\s*(退款|退货|退钱|退全款)` +
			`|给我\s*(退款|退货|退钱|退全款)`)},
	// platform-escalation 覆盖投诉、举报、差评、客服介入与外部维权渠道的买家话术；对象必须指向卖家。
	{category: chatTriageCategoryDispute, ruleID: "platform-escalation", pattern: regexp.MustCompile(
		`(投诉|举报)\s*(你|你们|商家|卖家|店铺|小店|这家)` +
			`|给你\s*(们)?\s*(店)?\s*(刷)?差评` +
			`|(申请|要求|让|叫|找)\s*(客服|平台|小二|闲鱼)\s*(介入|处理|评理)` +
			`|找小二|平台介入|(我|要|去|申请)\s*维权|打\s*12315|12315\s*(投诉|举报)|消协\s*投诉|去消协`)},
	// dispute-escalation 覆盖指责欺诈、货不对板、曝光、报警与起诉等纠纷升级话术；
	// 曝光必须指向卖家，「曝光补偿」「长曝光」「自动曝光」这类摄影器材术语不得命中。
	// 欺诈指控要求第二人称直接指控，或第三人称指控位于句首/句中分隔符之后：
	// 买家转述他人评价（如「我看别人说这家是骗子」）中「这家」紧跟在动词「说」之后，
	// 不满足锚点条件，因此不会被当成本次交易的指控。RE2 不支持反向引用，故用前缀锚点代替。
	{category: chatTriageCategoryDispute, ruleID: "dispute-escalation", pattern: regexp.MustCompile(
		`(你|你们)\s*(就是|是)?\s*(骗子|骗人|诈骗|坑人)` +
			`|(^|[，。！？；\s])(商家|卖家|店铺|这家)\s*(就是|是)?\s*(骗子|骗人|诈骗|坑人)` +
			`|(卖|发|寄|给|送)\s*的?\s*(是)?\s*(假货|假品|仿货|高仿)` +
			`|货不对板|虚假宣传|以次充好` +
			`|(曝光|发网上|发到网上|发朋友圈|发帖|发抖音|发小红书)\s*(你|你们|商家|卖家|店铺|这家|去|了|$)` +
			`|报警\s*(处理|立案)|(我|要|去|马上|立刻)\s*报警|(我|要|去|马上|立刻)\s*起诉|起诉\s*(你|你们|商家|卖家)|律师函|找律师|请律师`)},
}

// matchChatTriageRules 对单条买家消息文本执行确定性规则匹配，返回按规则表顺序命中的全部规则。
func matchChatTriageRules(
	// text 是去空白后的买家消息正文；匹配只读它，原文不会进入任何返回值。
	text string,
) []chatTriageRule {
	// matched 保存按规则表顺序命中的全部规则；未命中时保持为空切片。
	matched := make([]chatTriageRule, 0, len(chatTriageRules))
	// rule 是规则表中当前待匹配的一条确定性规则。
	for _, rule := range chatTriageRules {
		if rule.pattern.MatchString(text) {
			matched = append(matched, rule)
		}
	}
	return matched
}

// chatTriageIdempotencyKey 生成人工处理通知的稳定幂等键，同一消息重复投递必须得到同一取值。
func chatTriageIdempotencyKey(
	// accountID 是去空白后的账号标识；它是幂等键的第一段业务事实。
	accountID string,
	// chatID 是去空白后的会话标识；它同时参与固定格式与摘要退化两种形态。
	chatID string,
	// messageID 是去空白后的平台消息标识；为空时改用会话与文本摘要退化。
	messageID string,
	// text 是去空白后的买家消息正文；它只在消息标识缺失时参与摘要计算，不进入通知参数。
	text string,
) string {
	if messageID != "" {
		return "manual-intervention:chat-triage:" + accountID + ":" + chatID + ":" + messageID
	}
	// digest 是会话标识与消息正文按 NUL 分隔后的 SHA-256 摘要；NUL 保证不同会话不会拼出相同前缀。
	digest := sha256.Sum256([]byte(chatID + "\x00" + text))
	return "manual-intervention:chat-triage:" + accountID + ":" + chatID + ":" + hex.EncodeToString(digest[:16])
}

// chatTriageReason 生成人工处理通知的原因文本，取值只能由类别标识与命中规则标识构成。
func chatTriageReason(
	// matched 是按规则表顺序命中的规则；空切片时原因文本为空串，避免越界读取首个类别。
	matched []chatTriageRule,
) string {
	if len(matched) == 0 {
		return ""
	}
	// ruleIDs 保存按命中顺序排列的规则标识，用于拼出不含买家原文的原因文本。
	ruleIDs := make([]string, 0, len(matched))
	// rule 是当前待写入原因文本的一条命中规则。
	for _, rule := range matched {
		ruleIDs = append(ruleIDs, rule.ruleID)
	}
	return matched[0].category + ":" + strings.Join(ruleIDs, ",")
}

// chatTriageManualNotifier 从账号告警通知器中取出人工处理入口；通知器缺失或不支持该入口时返回 nil。
func chatTriageManualNotifier(
	// notifier 是适配器持有的账号告警通知器，可能为 nil 或只实现旧告警接口。
	notifier notifyNotifier,
) notifyManualInterventionNotifier {
	if notifier == nil {
		return nil
	}
	// capable 保存断言得到的人工处理窄端口；断言失败或通知器为空时它保持 nil 接口，调用方据此放弃本次通知。
	capable, _ := notifier.(notifyManualInterventionNotifier)
	return capable
}

// chatTriageLogger 返回分诊旁路可用的日志器；适配器未注入日志器时回退到进程默认日志器，
// 保证旁路在隔离测试或半装配状态下只降级日志，不会因空指针中断聊天主链路。
func (a *Adapter) chatTriageLogger() *slog.Logger {
	if a == nil || a.logger == nil {
		return slog.Default()
	}
	return a.logger
}

// triageIncomingChatMessage 是聊天入站链路末尾的只读分诊旁路：命中规则时通过既有 notify 人工处理端口
// 写入一条「需要人工处理」通知。本方法没有返回值，任何内部失败（含通知器不支持该入口、通知入队 panic）
// 都只写 Warn 日志，绝不改变聊天主链路的返回值；它也不回写消息、不访问平台接口与数据库。
func (a *Adapter) triageIncomingChatMessage(
	// ctx 复用入站消息的生命周期 Context；旁路不创建根 Context，通知入队随调用方取消而中止。
	ctx context.Context,
	// message 是已解码的入站买家消息；旁路只读账号、会话、商品、买家标识与正文，不读凭证也不回写。
	message engine.ChatMessage,
) {
	defer func() {
		// recovered 保存旁路捕获到的 panic 值；只记录它的类型，避免买家原文或凭证进入日志。
		if recovered := recover(); recovered != nil {
			a.chatTriageLogger().Warn("聊天异常分诊旁路已隔离内部异常",
				"account", message.AccountID, "chat_id", message.ChatID, "panic_type", fmt.Sprintf("%T", recovered))
		}
	}()
	if a == nil {
		return
	}
	// accountID 是去空白后的账号标识；它缺失时 notify 端口会静默放弃，旁路直接返回避免无意义匹配。
	accountID := strings.TrimSpace(message.AccountID)
	// chatID 是去空白后的会话标识；它是幂等键与摘要退化的必需组成部分。
	chatID := strings.TrimSpace(message.ChatID)
	// text 是去空白后的买家消息正文；空白消息不参与分诊，原文也不得进入通知参数。
	text := strings.TrimSpace(message.Text)
	if accountID == "" || chatID == "" || text == "" {
		return
	}
	// matched 是规则表对当前消息的命中结论；未命中时不得产生任何通知。
	matched := matchChatTriageRules(text)
	if len(matched) == 0 {
		return
	}
	// manualNotifier 是分诊旁路需要的窄人工处理通知端口；旧通知器不支持该入口时只记日志并放弃本次通知。
	manualNotifier := chatTriageManualNotifier(a.notifier)
	if manualNotifier == nil {
		a.chatTriageLogger().Warn("聊天异常分诊通知未发送：通知器未注入或不支持人工处理入口", "account", accountID, "chat_id", chatID)
		return
	}
	// messageID 是去空白后的平台消息标识；缺失时幂等键退化为会话与文本摘要。
	messageID := strings.TrimSpace(message.MessageID)
	// idempotencyKey 是同一消息重复投递时必须保持不变的幂等键。
	idempotencyKey := chatTriageIdempotencyKey(accountID, chatID, messageID, text)
	// itemID 是去空白后的商品标识；它只作为通知字段展示，不参与分诊判定。
	itemID := strings.TrimSpace(message.ItemID)
	// buyerID 是去空白后的买家平台标识；它不是买家昵称，也不包含任何凭证。
	buyerID := strings.TrimSpace(message.SenderUserID)
	// action 是需要人工处理的环节，分诊旁路只写入最先命中规则的事件类别标识。
	action := matched[0].category
	// reason 是人工处理原因，只写入类别标识与命中规则标识，不含买家原文、昵称、联系方式或凭证。
	reason := chatTriageReason(matched)
	manualNotifier.NotifyManualIntervention(ctx, chatTriageTriggerType, accountID, "", itemID, buyerID, action, reason, chatID, idempotencyKey)
}
