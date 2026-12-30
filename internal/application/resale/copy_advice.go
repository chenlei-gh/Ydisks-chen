package resale

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"
)

// 换题文案违禁词闭集：六项淡化瑕疵表述与五项站外引流字面量统一按小写子串匹配，模型输出命中即整体回退。
var (
	// forbiddenCopyWords 是完整的十一项违禁词字面量；验货瑕疵原文不属于模型自由正文，仍须原样保留。
	forbiddenCopyWords = []string{"无瑕疵", "无任何瑕疵", "完美无瑕", "成色完美", "毫无划痕", "无任何问题", "http://", "https://", "微信", "vx", "qq"}
	// offsiteCopyWords 是规则回退时需要替换成色行的站外引流词子集，防止把采购备注里的联系方式继续扩散。
	offsiteCopyWords = []string{"http://", "https://", "微信", "vx", "qq"}
)

// CopyPrompt 是换题文案模型的输入事实集合；只包含真实商品事实与买家提问，绝不包含底价、成本、买入价或 item_context。
type CopyPrompt struct {
	// CurrentTitle 是当前商品标题（item_info 非空优先，否则采购标题）。
	CurrentTitle string
	// CurrentDescription 是当前商品描述，截断到不超过 600 rune。
	CurrentDescription string
	// SyncedFacts 是 item_ai_settings.synced_context 截断到不超过 800 rune 的已同步商品事实。
	SyncedFacts string
	// Category 是采购单类目文本。
	Category string
	// ConditionNote 是采购单成色备注。
	ConditionNote string
	// Accessories 是配件清单（采购单为空时回退最近验货的配件清单）。
	Accessories string
	// SerialNo 是最近验货记录的序列号文本（仅作型号事实参考，模型提示词要求不编造）。
	SerialNo string
	// Unboxed 表示是否已拆封。
	Unboxed bool
	// FlawNote 是验货瑕疵记录；提示模型不要重复或淡化它，最终瑕疵区块由 Go 原文固定拼接。
	FlawNote string
	// BuyerQuestions 是整理后的买家高频提问短句（非 nil，最多 20 条）。
	BuyerQuestions []string
}

// CopyDraftText 是模型返回的标题与自由描述草稿；自由描述段不包含瑕疵区块，由 Go 强制追加。
type CopyDraftText struct {
	// Title 是模型建议的新标题原文（未经 Go 校验与截断）。
	Title string
	// Description 是模型建议的自由描述正文（未经 Go 违禁词过滤与瑕疵拼接）。
	Description string
}

// CopyAdviceResult 是换题建议结果；写回能力在本批恒定关闭，只能复制后人工到闲鱼修改。
type CopyAdviceResult struct {
	// PurchaseID 是采购单主键。
	PurchaseID int64
	// Title 是最终建议标题（通过校验的模型标题或规则回退标题，≤255 rune）。
	Title string
	// Description 是最终建议描述（包含完整未截断的瑕疵原文区块）。
	Description string
	// OriginalTitle 是修改前的原始商品标题（CopyFacts.Title 为空时为采购标题）。
	OriginalTitle string
	// OriginalFlaw 是验货记录中的瑕疵原文（TrimSpace 后），无则为空串。
	OriginalFlaw string
	// FlawPreserved 表示 OriginalFlaw 是否逐字包含在 Description 中；OriginalFlaw 为空时恒为 true。
	FlawPreserved bool
	// TextSource 是文案来源：AdviceTextSourceAI 或 AdviceTextSourceRule。
	TextSource string
	// AINote 是降级或采用原因的安全中文说明，不含原始错误报文。
	AINote string
	// WritebackAvailable 是平台写回是否开放；本批恒为 false。
	WritebackAvailable bool
	// BuyerTopicCount 是整理后纳入参考的买家高频提问条数。
	BuyerTopicCount int
}

// CopyAdvice 生成指定在售采购单的换题标题与描述建议；只读本地事实并可选调用一次模型，0 MTOP、绝不写回平台。
// ctx 是调用上下文；userID 限定归属；purchaseID 是采购单主键。
// 状态错误语义与 StaleAdvice 一致（ErrPurchaseNotFound / ErrListedPurchaseNotListed / ErrListedItemIDMissing）；模型失败或违禁词命中恒降级为规则文案并返回 nil error。
func (s *StaleAdviceService) CopyAdvice(ctx context.Context, userID, purchaseID int64) (CopyAdviceResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	// purchase 是当前用户名下待换题的在售采购单；归属与状态错误必须原样透传。
	purchase, err := s.facts.GetPurchase(ctx, userID, purchaseID)
	if err != nil {
		return CopyAdviceResult{}, err
	}
	if purchase.Status != "listed" || strings.TrimSpace(purchase.ListedCookieID) == "" {
		return CopyAdviceResult{}, ErrListedPurchaseNotListed
	}
	if strings.TrimSpace(purchase.ListedItemID) == "" {
		return CopyAdviceResult{}, ErrListedItemIDMissing
	}
	// inspection 是最近一次验货事实；无验货记录是正常回退，其它存储失败不能忽略。
	inspection, inspectionErr := s.facts.LatestInspection(ctx, userID, purchaseID)
	if inspectionErr != nil && !errors.Is(inspectionErr, ErrInspectionNotFound) {
		return CopyAdviceResult{}, inspectionErr
	}
	if errors.Is(inspectionErr, ErrInspectionNotFound) {
		inspection = Inspection{}
	}
	// copyFacts 仅包含商品标题、描述与 synced_context，不包含 item_context 人工私有笔记。
	copyFacts, err := s.facts.GetCopyFacts(ctx, userID, purchase.ListedCookieID, purchase.ListedItemID)
	if err != nil {
		return CopyAdviceResult{}, err
	}
	// buyerMessages 是最近买家消息，读取失败不能静默丢失提问证据。
	buyerMessages, err := s.facts.ListBuyerMessages(ctx, userID, purchase.ListedCookieID, purchase.ListedItemID, 30)
	if err != nil {
		return CopyAdviceResult{}, err
	}
	// questions 是前 20 条内经长度与总预算整理后的非 nil 提问切片。
	questions := collectBuyerQuestions(buyerMessages)
	// accessories 优先使用采购单登记的配件，空时回退最近一次验货配件事实。
	accessories := strings.TrimSpace(purchase.Accessories)
	if accessories == "" {
		accessories = inspection.Accessories
	}
	// currentTitle 是当前文案标题，item_info 标题去空白后非空时优先于采购标题。
	currentTitle := strings.TrimSpace(copyFacts.Title)
	if currentTitle == "" {
		currentTitle = purchase.Title
	}
	// originalFlaw 是验货瑕疵原文；flawBlock 是固定追加且永不截断的瑕疵区块。
	originalFlaw := strings.TrimSpace(inspection.FlawNote)
	// flawBlock 是带固定标题的瑕疵区块，无论自身多长都完整拼到最终描述末尾。
	flawBlock := ""
	if originalFlaw != "" {
		flawBlock = "\n【瑕疵与成色如实说明】\n" + originalFlaw
	}
	// prompt 是模型可见的全部事实，字段刻意不包含任何底价、成本、买入价或 item_context。
	prompt := CopyPrompt{
		CurrentTitle:       clipVisionRunes(currentTitle, maxDraftTitleRunes),
		CurrentDescription: clipVisionRunes(copyFacts.Description, 600),
		SyncedFacts:        clipVisionRunes(copyFacts.SyncedContext, 800), Category: purchase.Category,
		ConditionNote: purchase.ConditionNote, Accessories: accessories, SerialNo: inspection.SerialNo,
		Unboxed: inspection.Unboxed, FlawNote: originalFlaw, BuyerQuestions: questions,
	}
	// originalTitle 是展示给使用者的原始标题，优先级与 CurrentTitle 一致但不做 255 字符截断。
	originalTitle := strings.TrimSpace(copyFacts.Title)
	if originalTitle == "" {
		originalTitle = strings.TrimSpace(purchase.Title)
	}
	// result 先填与模型无关的稳定事实，写回能力在本批始终关闭。
	result := CopyAdviceResult{
		PurchaseID: purchaseID, OriginalTitle: originalTitle, OriginalFlaw: originalFlaw,
		WritebackAvailable: false, BuyerTopicCount: len(questions), TextSource: AdviceTextSourceRule,
	}
	// fallbackNote 是规则回退的固定安全说明；模型原始错误文本不得拼入。
	fallbackNote := "未配置文本模型，已使用规则文案"
	if s.textAI != nil {
		// draft、aiErr 保存模型标题描述草稿与调用结果；一次用例最多调用一次模型。
		draft, aiErr := s.textAI.GenerateCopyAdvice(ctx, userID, prompt)
		if aiErr == nil {
			// aiTitle、aiDescription 是去空白后的模型自由文本，必须分别通过长度与违禁词校验。
			aiTitle, aiDescription := strings.TrimSpace(draft.Title), strings.TrimSpace(draft.Description)
			// titleOK 表示标题非空、长度合规且不含违禁词。
			titleOK := aiTitle != "" && utf8.RuneCountInString(aiTitle) <= maxDraftTitleRunes && !hasForbiddenCopyWord(aiTitle)
			// descriptionOK 表示自由描述正文非空、长度合规且不含违禁词，任一校验失败都整卡回退。
			descriptionOK := aiDescription != "" && utf8.RuneCountInString(aiDescription) <= 600 && !hasForbiddenCopyWord(aiDescription)
			if titleOK && descriptionOK {
				// bodyBudget 是自由正文可用字符预算，瑕疵区块自身不参与截断。
				bodyBudget := 500 - utf8.RuneCountInString(flawBlock)
				if bodyBudget < 0 {
					bodyBudget = 0
				}
				// aiBody 是按预算截断的自由正文；clipVisionRunes 的 0 表示不截断，因此预算为 0 时必须显式留空。
				aiBody := ""
				if bodyBudget > 0 {
					aiBody = clipVisionRunes(aiDescription, bodyBudget)
				}
				result.Title = aiTitle
				result.Description = strings.TrimRight(aiBody, "\n") + flawBlock
				result.TextSource = AdviceTextSourceAI
				result.AINote = "标题与描述已通过瑕疵与违禁词规则校验"
				result.FlawPreserved = originalFlaw == "" || strings.Contains(result.Description, originalFlaw)
				return result, nil
			}
			fallbackNote = "模型输出含违禁词、淡化瑕疵或超长，已使用规则文案"
		} else {
			fallbackNote = "模型调用失败，已使用规则文案"
		}
	}
	// ruleTitle、ruleDescription 是确定性的整卡回退文本，完整保留 originalFlaw。
	ruleTitle, ruleDescription := buildRuleCopyText(purchase, accessories, flawBlock)
	result.Title = ruleTitle
	result.Description = ruleDescription
	result.AINote = fallbackNote
	result.FlawPreserved = originalFlaw == "" || strings.Contains(result.Description, originalFlaw)
	return result, nil
}
