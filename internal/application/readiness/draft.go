package readiness

import (
	"context"
	"errors"
	"strings"
)

// draftNotices 是必须随草拟结果一起展示给使用者的固定中文声明。
// 这四条声明逐条对应写入语义红线：草拟只给建议、关键词只能追加、
// 默认回复与店铺规则是整行覆盖、发货模板按用户级归属。
var draftNotices = []string{
	"本次结果只是草拟建议，后端不会写入任何配置；写入必须由你逐条勾选后调用既有写入端点完成。",
	"关键词只能追加，追加不会影响已有规则；关键词表没有唯一约束，重复追加会产生重复规则。",
	"默认回复与店铺规则的写入是整行覆盖，会冲掉同行的其它字段，因此下方同时给出当前已配置内容，非空时必须显式确认后再写入。",
	"发货模板是用户级归属，会写入当前登录用户名下，而不是只属于本次草拟所选的账号。",
}

// DraftShopContent 按主营品类调用一次模型生成四类店铺话术建议。
// 本用例只返回建议，绝不写入任何配置；账号不属于当前用户时返回 ErrAccountNotFound 且零模型调用。
// ctx 绑定调用方取消信号；userID 是草拟发起用户；cookieID 定位账号级配置归属；category 是使用者输入的主营品类；
// 返回值是合并既有配置事实后的草拟结果；
// 参数无效返回 ErrInvalidRequest，账号不归属返回 ErrAccountNotFound，依赖未装配返回 ErrUnavailable，
// 模型不可用或结果未通过归一校验返回 ErrDraftUnavailable。
func (s *Service) DraftShopContent(ctx context.Context, userID int64, cookieID, category string) (Draft, error) {
	// normalizedCategory 是去除首尾空白后的主营品类文本；全仓不存在账号级主营品类字段，因此它必须由使用者输入。
	normalizedCategory := strings.TrimSpace(category)
	// normalizedCookieID 是去除首尾空白后的账号标识。
	normalizedCookieID := strings.TrimSpace(cookieID)
	if userID <= 0 || normalizedCookieID == "" || normalizedCategory == "" {
		return Draft{}, ErrInvalidRequest
	}
	if s == nil || s.draftContext == nil || s.drafter == nil {
		return Draft{}, ErrUnavailable
	}
	// owned 是账号是否属于当前用户的结论；归属校验必须先于任何模型调用完成。
	owned, ownedErr := s.draftContext.AccountOwned(ctx, userID, normalizedCookieID)
	if ownedErr != nil {
		if errors.Is(ownedErr, ErrForbidden) {
			return Draft{}, ownedErr
		}
		return Draft{}, ErrAccountNotFound
	}
	if !owned {
		return Draft{}, ErrAccountNotFound
	}
	// existingDefaultReply 是该账号当前已配置的默认回复正文；写入是覆盖语义，必须随建议一起给出。
	existingDefaultReply, replyErr := s.draftContext.ExistingDefaultReply(ctx, userID, normalizedCookieID)
	if replyErr != nil {
		return Draft{}, replyErr
	}
	// existingShopRules 是该账号当前已配置的店铺规则正文；写入是整行覆盖，必须随建议一起给出。
	existingShopRules, rulesErr := s.draftContext.ExistingShopRules(ctx, userID, normalizedCookieID)
	if rulesErr != nil {
		return Draft{}, rulesErr
	}
	// suggestion 是模型一次调用产出的四类原始建议，不含任何既有配置事实。
	suggestion, suggestErr := s.drafter.DraftShopContent(ctx, userID, normalizedCategory)
	if suggestErr != nil {
		return Draft{}, ErrDraftUnavailable
	}
	return Draft{
		Category:             normalizedCategory,
		Keywords:             normalizeDraftKeywords(suggestion.Keywords),
		DefaultReply:         strings.TrimSpace(suggestion.DefaultReply),
		ExistingDefaultReply: existingDefaultReply,
		DeliveryTemplates:    normalizeDraftTemplates(suggestion.DeliveryTemplates),
		ShopRules:            strings.TrimSpace(suggestion.ShopRules),
		ExistingShopRules:    existingShopRules,
		Notices:              append([]string(nil), draftNotices...),
	}, nil
}

// normalizeDraftKeywords 归一模型给出的关键词建议：丢弃关键词或回复为空白的条目，其余去除首尾空白。
// keywords 是模型返回的原始关键词建议切片；返回值是长度可能为零的归一结果，调用方不得假设它非空。
func normalizeDraftKeywords(keywords []DraftKeyword) []DraftKeyword {
	// normalized 保存通过归一校验的关键词建议。
	normalized := make([]DraftKeyword, 0, len(keywords))
	// keyword 是当前处理的模型关键词建议。
	for _, keyword := range keywords {
		// trigger 是去除首尾空白后的触发关键词。
		trigger := strings.TrimSpace(keyword.Keyword)
		// reply 是去除首尾空白后的建议回复内容。
		reply := strings.TrimSpace(keyword.Reply)
		if trigger == "" || reply == "" {
			continue
		}
		normalized = append(normalized, DraftKeyword{Keyword: trigger, Reply: reply})
	}
	return normalized
}

// normalizeDraftTemplates 归一模型给出的发货模板建议：丢弃名称为空或没有任何可用消息的模板。
// templates 是模型返回的原始发货模板建议切片；返回值是长度可能为零的归一结果，
// 每套模板的 Messages 都不含空白条目，调用方不得假设它非空。
func normalizeDraftTemplates(templates []DraftDeliveryTemplate) []DraftDeliveryTemplate {
	// normalized 保存通过归一校验的发货模板建议。
	normalized := make([]DraftDeliveryTemplate, 0, len(templates))
	// template 是当前处理的模型发货模板建议。
	for _, template := range templates {
		// name 是去除首尾空白后的模板名称。
		name := strings.TrimSpace(template.Name)
		if name == "" {
			continue
		}
		// messages 保存去除首尾空白后仍然非空的消息内容，保持模型给出的发送顺序。
		messages := make([]string, 0, len(template.Messages))
		// message 是当前处理的模板消息内容。
		for _, message := range template.Messages {
			// trimmed 是去除首尾空白后的消息内容。
			trimmed := strings.TrimSpace(message)
			if trimmed == "" {
				continue
			}
			messages = append(messages, trimmed)
		}
		if len(messages) == 0 {
			continue
		}
		normalized = append(normalized, DraftDeliveryTemplate{Name: name, Messages: messages})
	}
	return normalized
}
