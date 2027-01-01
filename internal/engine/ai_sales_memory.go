// ai_sales_memory.go 负责 smart_sales 会话销售记忆的窗口裁剪、模型 JSON 解析与发送成功后的状态提交。
// 记忆只记录买家需求、顾虑、已确认公开事实与历史报价，不记录内部定价下界、密钥或 Cookie。
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"xianyu-go/internal/db"
)

const (
	// smartSalesHistoryMaxMessages 是 smart_sales 注入模型的最大历史消息条数（比 standard 的 10 条更宽）。
	smartSalesHistoryMaxMessages = 20
	// smartSalesHistoryMaxRunes 是 smart_sales 历史与当前消息合计的 rune 预算上限。
	smartSalesHistoryMaxRunes = 12000
	// smartSalesListMaxItems 是单个记忆列表允许保存的最大条目数，防止无限膨胀挤占提示词预算。
	smartSalesListMaxItems = 12
	// smartSalesListItemMaxRunes 是记忆列表单条条目的最大字符数。
	smartSalesListItemMaxRunes = 120
	// smartSalesJSONColumnMaxBytes 是四个 JSON 列表字段序列化后的字节安全上限（列宽 VARCHAR(2000)，留有余量）。
	smartSalesJSONColumnMaxBytes = 1900
	// smartSalesSummaryMaxRunes 是记忆摘要的最大字符数。
	smartSalesSummaryMaxRunes = 400
)

// salesModelPayload 是 smart_sales 模型按约定输出的结构化 JSON 载荷。
// Reply 是给买家看的完整回答；其余字段用于更新跨轮次会话记忆，绝不直接展示给买家。
type salesModelPayload struct {
	// Reply 是本轮发给买家的完整自然语言回复，必须包含所有问题的回答。
	Reply string `json:"reply"`
	// Stage 是模型归纳的销售阶段标签，入库前经白名单归一。
	Stage string `json:"stage"`
	// BuyerNeeds 是买家已明确表达的购买需求列表。
	BuyerNeeds []string `json:"buyer_needs"`
	// Concerns 是买家当前存在的顾虑或异议列表。
	Concerns []string `json:"concerns"`
	// UnresolvedQuestions 是本轮结束时仍未解答的买家问题列表。
	UnresolvedQuestions []string `json:"unresolved_questions"`
	// ConfirmedFacts 是双方已确认的客观商品或交易条件事实列表。
	ConfirmedFacts []string `json:"confirmed_facts"`
	// Summary 是对对话背景的一句话简短摘要。
	Summary string `json:"summary"`
}

// boundSmartSalesHistory 按最新优先、整条保留原则裁剪历史到条数与 rune 预算内，并恢复为时间正序。
// history 按时间正序排列；currentText 是本轮买家消息（预留其 rune 占用）；maxMessages、maxRunes 是上限；
// 返回值不修改入参切片中的字符串。
func boundSmartSalesHistory(history []db.AIConversationMessage, currentText string, maxMessages, maxRunes int) []db.AIConversationMessage {
	if maxMessages <= 0 || maxRunes <= 0 {
		return nil
	}
	if len(history) > maxMessages {
		history = history[len(history)-maxMessages:]
	}
	// remaining 保存扣除当前买家消息后剩余的历史 rune 预算。
	remaining := maxRunes - len([]rune(truncateAIContent(currentText)))
	if remaining <= 0 {
		return nil
	}
	// newestFirst 从最新历史向前收集完整消息，避免截断半句造成语义歧义。
	newestFirst := make([]db.AIConversationMessage, 0, len(history))
	// i 是从最新到最旧的历史索引。
	for i := len(history) - 1; i >= 0; i-- {
		// message 保存当前候选历史消息副本，单条长度受 truncateAIContent 限制。
		message := history[i]
		message.Content = truncateAIContent(message.Content)
		// messageRunes 是当前消息占用的字符预算。
		messageRunes := len([]rune(message.Content))
		if messageRunes > remaining {
			break
		}
		newestFirst = append(newestFirst, message)
		remaining -= messageRunes
	}
	// result 按原始时间正序存放选中的历史消息。
	result := make([]db.AIConversationMessage, len(newestFirst))
	// idx 遍历反向收集结果并写回正序位置。
	for idx := range newestFirst {
		result[len(newestFirst)-1-idx] = newestFirst[idx]
	}
	return result
}

// cleanSalesList 清洗模型输出的字符串列表：去首尾空白、去空、去重、单条截断并限制总条数。
// values 是原始列表；maxItems 是最大条数；maxItemRunes 是单条最大字符数；返回非 nil 切片。
func cleanSalesList(values []string, maxItems, maxItemRunes int) []string {
	// cleaned 保存清洗后的去重列表。
	cleaned := make([]string, 0, len(values))
	// seen 记录已出现的文本，避免同一顾虑或需求重复注入后续提示词。
	seen := make(map[string]bool, len(values))
	// item 是模型返回的一个原始列表项。
	for _, item := range values {
		// trimmed 去除首尾空白并按单条 rune 上限截断的文本。
		trimmed := strings.TrimSpace(item)
		if maxItemRunes > 0 {
			// runes 把当前列表项按 Unicode 字符切分，防止按字节截断产生乱码。
			runes := []rune(trimmed)
			if len(runes) > maxItemRunes {
				trimmed = string(runes[:maxItemRunes])
			}
		}
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		cleaned = append(cleaned, trimmed)
		if maxItems > 0 && len(cleaned) >= maxItems {
			break
		}
	}
	return cleaned
}

// boundedSalesListJSON 把记忆列表清洗并编码为不超过 smartSalesJSONColumnMaxBytes 的紧凑 JSON 数组文本。
// values 是模型归纳的原始列表；返回值可直接写入 VARCHAR(2000) 列。
func boundedSalesListJSON(values []string) string {
	// cleaned 先经通用条数与单条长度清洗。
	cleaned := cleanSalesList(values, smartSalesListMaxItems, smartSalesListItemMaxRunes)
	// encoded 保存当前列表的紧凑 JSON 文本。
	encoded := db.NormalizeAISalesStringList(cleaned)
	// 极端宽字符或转义字符场景下若仍超列宽，从最早条目开始逐个丢弃直到满足字节预算。
	for len(encoded) > smartSalesJSONColumnMaxBytes && len(cleaned) > 0 {
		cleaned = cleaned[1:]
		encoded = db.NormalizeAISalesStringList(cleaned)
	}
	return encoded
}

// normalizeSalesStage 把模型给出的销售阶段标签收敛到受控白名单，非法时回退到旧阶段或 inquiry。
// stage 是模型输出标签；fallback 是上一轮已存阶段；返回白名单内的小写标签。
func normalizeSalesStage(stage, fallback string) string {
	// normalizeOne 把单个候选标签去空白转小写后映射到白名单，未命中返回空串。
	normalizeOne := func(raw string) string {
		// value 是归一化后的候选标签。
		value := strings.ToLower(strings.TrimSpace(raw))
		switch value {
		case "inquiry", "negotiating", "closing", "aftercare", "chat":
			return value
		default:
			return ""
		}
	}
	// primaryStage 保存本轮模型输出标签归一后的白名单结果。
	primaryStage := normalizeOne(stage)
	if primaryStage != "" {
		return primaryStage
	}
	// fallbackStage 保存上一轮已存阶段标签归一后的白名单结果。
	fallbackStage := normalizeOne(fallback)
	if fallbackStage != "" {
		return fallbackStage
	}
	return "inquiry"
}

// truncateSalesSummary 去除摘要首尾空白并按最大 rune 数截断，防止摘要无限增长。
// summary 是模型输出的摘要；maxRunes 是最大字符数。
func truncateSalesSummary(summary string, maxRunes int) string {
	// trimmed 去除首尾空白后的摘要文本。
	trimmed := strings.TrimSpace(summary)
	if maxRunes <= 0 {
		return ""
	} // runes 把摘要按 Unicode 字符切分，确保 rune 上限不会切断多字节汉字。
	runes := []rune(trimmed)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes])
	}
	return trimmed
}

// parseSalesModelPayload 解析模型返回的 JSON 载荷，兼容 ```json 或 ``` 代码围栏。
// content 是模型原始文本输出；解析成功且 reply 非空白时返回载荷与 true，否则返回 false（调用方走保守回退）。
func parseSalesModelPayload(content string) (salesModelPayload, bool) {
	// trimmed 去除首尾空白与 Markdown 代码围栏后的候选 JSON 文本。
	trimmed := strings.TrimSpace(content)
	if strings.HasPrefix(trimmed, "```") {
		// inner 去掉首行 ```json 或 ``` 以及末尾 ```。
		inner := strings.TrimPrefix(trimmed, "```")
		// newlineIdx 是代码围栏首行结束换行符的字节下标；存在换行时才可能剥离语言标记行。
		newlineIdx := strings.IndexByte(inner, '\n')
		if newlineIdx >= 0 {
			// firstLine 是首行语言标记；仅当其不含 JSON 起始符时才剥离首行，避免误删内联 JSON。
			firstLine := strings.TrimSpace(inner[:newlineIdx])
			if !strings.HasPrefix(firstLine, "{") {
				inner = inner[newlineIdx+1:]
			}
		}
		inner = strings.TrimSpace(inner)
		inner = strings.TrimSpace(strings.TrimSuffix(inner, "```"))
		trimmed = inner
	}
	// payload 保存反序列化后的模型结构化字段。
	var payload salesModelPayload
	// unmarshalErr 保存模型 JSON 文本反序列化为结构化载荷的错误。
	unmarshalErr := json.Unmarshal([]byte(trimmed), &payload)
	if unmarshalErr != nil {
		return salesModelPayload{}, false
	}
	if strings.TrimSpace(payload.Reply) == "" {
		return salesModelPayload{}, false
	}
	return payload, true
}

// aiExchangeCommit 构造平台确认文字发送成功后执行的持久化闭包：先落库实际发出的对话交换，再执行可选的记忆更新。
// deliveredText 由投递层传入，必须与平台实际发出的文字一致；quote 为投递层最终确认的可执行报价（可能已被安全阀清空）。
// m 是本轮买家消息；defaultBargainCount 是模型调用前的议价轮次兜底值；defaultIsBargain 是默认议价标记；
// extra 是可选的销售记忆更新回调（为 nil 时只写对话历史）。
func (a *AIReplierImpl) aiExchangeCommit(m ChatMessage, defaultBargainCount int, defaultIsBargain bool, extra func(context.Context, string, *AIPriceQuoteProposal) error) func(context.Context, string, *AIPriceQuoteProposal) error {
	return func(ctx context.Context, deliveredText string, quote *AIPriceQuoteProposal) error {
		// exchangeErr 保存对话历史落库错误；即便失败也继续尝试更新销售记忆，避免两边状态不一致扩大。
		// deliveredText 由投递层在发送前安全阀改写并经平台确认后传入，这里必须原样落库以保证历史与买家所见一致；
		// 否则在「非价格承诺改写导致 sendQuote 被清空但保留报价句」的场景下，二次扫描会误把已发出的报价句改写掉。
		var exchangeErr error
		if m.ChatID != "" && m.ItemID != "" {
			exchangeErr = a.persistDeliveredAIExchange(ctx, m, deliveredText, defaultBargainCount, defaultIsBargain)
		}
		// extraErr 保存会话销售记忆更新错误；只记录日志、不触发上层重发。
		var extraErr error
		if extra != nil {
			extraErr = extra(ctx, deliveredText, quote)
		}
		return errors.Join(exchangeErr, extraErr)
	}
}

// salesStateStringsFrom 从已持久化的记忆行解析四个列表，供模型未返回合法 JSON 时原样保留旧记忆使用。
// state 是上一轮或数据库最新记忆行；返回的四个切片均可直接交给编码函数。
func salesStateStringsFrom(state db.AISalesSessionState) (needs, concerns, unresolved, facts []string) {
	// rawLists 按固定顺序对应四个 JSON 列文本。
	rawLists := []string{state.BuyerNeedsJSON, state.ConcernsJSON, state.UnresolvedQuestionsJSON, state.ConfirmedFactsJSON}
	// parsed 保存解析后的四个非 nil 切片。
	parsed := make([][]string, len(rawLists))
	// i 遍历四个列表列并逐一容错解析。
	for i := range rawLists {
		parsed[i] = db.ParseAISalesStringList(rawLists[i])
	}
	return parsed[0], parsed[1], parsed[2], parsed[3]
}
